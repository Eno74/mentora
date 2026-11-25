package contest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"harness/internal/agent"
	"harness/internal/extract"
	"harness/internal/llm"
	"harness/internal/safefetch"
)

// Bounds of what is read for one contest.
const (
	maxFetches         = 30 // every request of one contest: page, pictures, attachments, pages the model asks for
	fetchTimeout       = 30 * time.Second
	maxPageBytes       = 3 << 20
	maxPageChars       = 60_000
	maxAttachments     = 5
	maxAttachmentBytes = 20 << 20
	maxAttachmentChars = 40_000
	maxImages          = 6
	maxImageTries      = 12
	maxImageBytes      = 3_500_000 // under what the model takes per picture
	minImageBytes      = 8 << 10   // smaller pictures are icons and buttons
	maxLinksListed     = 80
	extraPageChars     = 30_000
	parseTimeout       = 45 * time.Second
)

const toolFetch = "fetch_page"

// reading is everything read for one contest before the model starts.
type reading struct {
	text      string // announcement and attachments, labelled
	images    []llm.Image
	imageURLs []string
	// notes say, in Korean for the owner, what could not be read. They are
	// written by this code and appended to the brief as they are.
	notes []string
}

// resource is one fetched address, read as far as this code can.
type resource struct {
	url   string
	text  string
	page  *extract.Page // set for HTML
	image *llm.Image
	cut   bool
}

var errNotReadable = errors.New("contest: not a readable document")

// load fetches one address and turns it into text or a picture. All fetching
// goes through f, which refuses anything that is not a public web address.
func load(ctx context.Context, f *safefetch.Fetcher, rawURL string, maxBytes int64, maxChars int) (*resource, error) {
	resp, err := f.Get(ctx, rawURL, maxBytes)
	if err != nil {
		return nil, err
	}
	if resp.Status < 200 || resp.Status > 299 {
		return nil, fmt.Errorf("contest: HTTP status %d", resp.Status)
	}
	res := &resource{url: resp.URL}
	kind, mediaType, ok := extract.SniffWeb(resp.Body[:min(len(resp.Body), 2048)])
	if !ok {
		return nil, errNotReadable
	}
	var text string
	switch kind {
	case extract.KindImage:
		if resp.Truncated {
			return nil, errNotReadable
		}
		res.image = &llm.Image{MediaType: mediaType, Data: resp.Body}
		return res, nil
	case extract.KindHTML:
		base, err := url.Parse(resp.URL)
		if err != nil {
			return nil, errNotReadable
		}
		page, err := extract.HTML(resp.Body, resp.ContentType, base, maxChars)
		if err != nil {
			return nil, err
		}
		res.page, res.text, res.cut = &page, page.Text, page.Truncated || resp.Truncated
		return res, nil
	case extract.KindText:
		doc, err := extract.Text(resp.Body, 4*maxPageBytes)
		if err != nil {
			return nil, err
		}
		text, res.cut = doc.Text, resp.Truncated
	default: // PDF, HWP, HWPX: parsed in a separate, limited process
		if resp.Truncated {
			return nil, extract.ErrUnreadable // half a document is not parsed
		}
		doc, err := extract.Bytes(ctx, kind, resp.Body, extract.Limits{MaxPages: 500, MaxChars: 2_000_000, Timeout: parseTimeout})
		if err != nil {
			return nil, err
		}
		text = doc.Text
	}
	if r := []rune(text); len(r) > maxChars {
		text, res.cut = string(r[:maxChars]), true
	}
	res.text = text
	return res, nil
}

// attachment reports whether a link of the announcement looks like a document
// to read: by the address or by what the link says. What the file really is
// is decided by its content after fetching.
func attachment(l extract.Link) bool {
	s := strings.ToLower(l.URL + " " + l.Text)
	return strings.Contains(s, ".pdf") || strings.Contains(s, ".hwp")
}

// read fetches the announcement, the pictures it shows and the documents it
// links to.
func read(ctx context.Context, f *safefetch.Fetcher, c Contest) (*reading, error) {
	main, err := load(ctx, f, c.URL, maxPageBytes, maxPageChars)
	if err != nil {
		return nil, err
	}
	out := &reading{}
	var b strings.Builder
	end := "unknown"
	if c.End != nil {
		end = *c.End
	}
	fmt.Fprintf(&b, "Contest title as listed: %s\nDeadline as listed: %s\nAnnouncement address: %s\n", c.Title, end, c.URL)
	if main.image != nil {
		out.images, out.imageURLs = append(out.images, *main.image), append(out.imageURLs, main.url)
		b.WriteString("\nThe announcement address is a picture.\n")
	} else {
		fmt.Fprintf(&b, "\n=== Announcement (%s) ===\n%s\n", main.url, main.text)
		if main.cut {
			out.notes = append(out.notes, fmt.Sprintf("공고 본문이 길어 앞 %d자만 읽었습니다.", maxPageChars))
		}
	}
	if main.page == nil {
		out.text = b.String()
		return out, nil
	}
	tries := 0
	for _, src := range main.page.Images {
		if len(out.images) >= maxImages || tries >= maxImageTries {
			out.notes = append(out.notes, fmt.Sprintf("공고의 그림이 많아 앞의 %d개까지만 가져왔습니다.", len(out.images)))
			break
		}
		tries++
		img, err := load(ctx, f, src, maxImageBytes, 0)
		if err != nil || img.image == nil || len(img.image.Data) < minImageBytes {
			continue // icons, tracking pixels, dead links
		}
		out.images, out.imageURLs = append(out.images, *img.image), append(out.imageURLs, img.url)
	}
	attached := 0
	for _, l := range main.page.Links {
		if !attachment(l) {
			continue
		}
		if attached >= maxAttachments {
			out.notes = append(out.notes, fmt.Sprintf("첨부 문서가 많아 앞의 %d개만 읽었습니다.", maxAttachments))
			break
		}
		attached++
		name := l.Text
		if name == "" {
			name = l.URL
		}
		doc, err := load(ctx, f, l.URL, maxAttachmentBytes, maxAttachmentChars)
		switch {
		case err != nil || doc.image != nil:
			out.notes = append(out.notes, fmt.Sprintf("첨부 문서 「%s」를 읽지 못했습니다(%s).", clipRunes(name, 80), why(err)))
			continue
		case doc.cut:
			out.notes = append(out.notes, fmt.Sprintf("첨부 문서 「%s」가 길어 앞 %d자만 읽었습니다.", clipRunes(name, 80), maxAttachmentChars))
		}
		fmt.Fprintf(&b, "\n=== Attached document: %s (%s) ===\n%s\n", name, doc.url, doc.text)
	}
	b.WriteString("\n=== Links on the announcement page ===\n")
	for i, l := range main.page.Links {
		if i >= maxLinksListed {
			break
		}
		fmt.Fprintf(&b, "- %s: %s\n", l.Text, l.URL)
	}
	out.text = b.String()
	return out, nil
}

// why says in Korean why a document was not read.
func why(err error) string {
	switch {
	case errors.Is(err, safefetch.ErrBlocked):
		return "허용되지 않는 주소"
	case errors.Is(err, safefetch.ErrBudget):
		return "요청 횟수 한도"
	case errors.Is(err, extract.ErrNoText):
		return "글자를 추출할 수 없는 문서(스캔본 등)"
	case errors.Is(err, extract.ErrUnreadable), errors.Is(err, errNotReadable), err == nil:
		return "지원하지 않거나 손상된 형식"
	case errors.Is(err, extract.ErrTooMuchText), errors.Is(err, extract.ErrTooManyPages):
		return "너무 큰 문서"
	}
	return "가져오기 실패"
}

func clipRunes(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		return string(r[:limit])
	}
	return s
}

// fetchTool lets the model ask the runner for one more page. The model never
// fetches anything itself; the address goes through the same guarded fetcher
// and the same per-contest budget, and only text comes back.
func fetchTool(f *safefetch.Fetcher) agent.Tool {
	return agent.Tool{
		Name:        toolFetch,
		Description: "Ask for the text of one more public web page or document (HTML, PDF, HWP, HWPX) that the announcement links to, when it holds rules, eligibility, judging criteria or submission details you need. Returns text only. Use it sparingly: a few pages per contest.",
		Input: agent.Schema{
			Type:       "object",
			Required:   []string{"url"},
			Properties: map[string]agent.Schema{"url": {Type: "string", Description: "Absolute http(s) address, taken from what you were given.", MaxLength: 2000}},
		},
		Run: func(ctx context.Context, input json.RawMessage) (string, error) {
			var in struct {
				URL string `json:"url"`
			}
			if err := json.Unmarshal(input, &in); err != nil {
				return "", errors.New("input must be {\"url\": \"...\"}")
			}
			res, err := load(ctx, f, in.URL, maxAttachmentBytes, extraPageChars)
			switch {
			case errors.Is(err, safefetch.ErrBlocked):
				return "", errors.New("this address is not a public web address and is not fetched")
			case errors.Is(err, safefetch.ErrBudget):
				return "", errors.New("no more pages can be fetched for this contest; write the brief from what you have")
			case err != nil:
				return "", errors.New("the page could not be fetched or read")
			case res.image != nil:
				return "", errors.New("this address is a picture; only text can be fetched")
			}
			text := fmt.Sprintf("Text of %s", res.url)
			if res.cut {
				text += fmt.Sprintf(" (first %d characters)", extraPageChars)
			}
			return text + ":\n" + res.text, nil
		},
	}
}
