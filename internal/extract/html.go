package extract

import (
	"bytes"
	"errors"
	"io"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

// Link is a hyperlink of a page: where it goes and what it says.
type Link struct {
	URL  string
	Text string
}

// Page is what a reader takes from an HTML page: its visible text, and the
// absolute http(s) addresses it links to and shows pictures from, in document
// order and without repeats.
type Page struct {
	Title  string
	Text   string
	Links  []Link
	Images []string
	// Truncated is set when the text was longer than the limit and was cut.
	Truncated bool
}

const (
	maxLinks  = 300
	maxImages = 60
)

// skipped elements hold no text a reader sees.
var skipped = map[string]bool{"script": true, "style": true, "noscript": true, "template": true, "svg": true, "iframe": true, "object": true, "select": true, "textarea": true}

// breaking elements start on a new line.
var breaking = map[string]bool{
	"p": true, "div": true, "br": true, "li": true, "tr": true, "table": true, "ul": true, "ol": true, "dl": true, "dt": true, "dd": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "section": true, "article": true, "header": true, "footer": true,
	"blockquote": true, "pre": true, "hr": true, "form": true, "nav": true, "aside": true, "main": true, "figure": true, "figcaption": true,
}

// HTML reads a page. contentType is the Content-Type header, which together
// with the page's own declaration decides the character encoding (many Korean
// pages are EUC-KR). base is the page's address; relative links resolve
// against it. The text is cut at maxChars characters.
func HTML(body []byte, contentType string, base *url.URL, maxChars int) (Page, error) {
	decoded, err := charset.NewReader(bytes.NewReader(body), contentType)
	if err != nil {
		return Page{}, ErrUnreadable
	}
	z := html.NewTokenizer(decoded)
	z.SetMaxBuf(1 << 20) // one token (a tag, a run of text) larger than this is not a page
	var (
		page      Page
		text      = &htmlText{left: maxChars}
		skipDepth int
		skipTag   string
		inTitle   bool
		anchor    *Link
		seenLink  = map[string]bool{}
		seenImage = map[string]bool{}
	)
	resolve := func(ref string) (string, bool) {
		u, err := base.Parse(strings.TrimSpace(ref))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return "", false
		}
		u.Fragment = ""
		return u.String(), true
	}
	addImage := func(ref string) {
		if abs, ok := resolve(ref); ok && !seenImage[abs] && len(page.Images) < maxImages {
			seenImage[abs] = true
			page.Images = append(page.Images, abs)
		}
	}
	for {
		switch z.Next() {
		case html.ErrorToken:
			if err := z.Err(); !errors.Is(err, io.EOF) && text.b.Len() == 0 {
				return Page{}, ErrUnreadable
			}
			page.Text, page.Truncated = text.String(), text.cut
			page.Title = clean(page.Title, 300)
			return page, nil
		case html.TextToken:
			if skipDepth > 0 {
				continue
			}
			s := string(z.Text())
			if inTitle {
				page.Title += s
				continue
			}
			text.write(s)
			if anchor != nil && utf8.RuneCountInString(anchor.Text) < 300 {
				anchor.Text += s
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			token := z.Token()
			name := token.Data
			if skipDepth > 0 {
				if name == skipTag {
					skipDepth++
				}
				continue
			}
			attr := func(key string) string {
				for _, a := range token.Attr {
					if a.Key == key {
						return a.Val
					}
				}
				return ""
			}
			switch {
			case skipped[name]:
				if token.Type == html.StartTagToken {
					skipDepth, skipTag = 1, name
				}
			case name == "title":
				inTitle = true
			case name == "base":
				if u, err := base.Parse(attr("href")); err == nil && attr("href") != "" {
					base = u
				}
			case name == "meta":
				if p := strings.ToLower(attr("property")); p == "og:image" || p == "og:image:url" {
					addImage(attr("content"))
				}
			case name == "img":
				// Lazy-loading pages keep the real address in data-src.
				for _, key := range []string{"data-src", "data-original", "src"} {
					if v := attr(key); v != "" && !strings.HasPrefix(v, "data:") {
						addImage(v)
						break
					}
				}
				if alt := strings.TrimSpace(attr("alt")); alt != "" {
					text.write(" [image: " + alt + "] ")
				}
			case name == "a":
				if abs, ok := resolve(attr("href")); ok && attr("href") != "" {
					anchor = &Link{URL: abs}
				}
			case name == "td" || name == "th":
				text.write(" | ")
			}
			if breaking[name] {
				text.newline()
			}
		case html.EndTagToken:
			nameBytes, _ := z.TagName()
			name := string(nameBytes)
			if skipDepth > 0 {
				if name == skipTag {
					skipDepth--
				}
				continue
			}
			switch name {
			case "title":
				inTitle = false
			case "a":
				if anchor != nil {
					anchor.Text = clean(anchor.Text, 200)
					if !seenLink[anchor.URL] && len(page.Links) < maxLinks {
						seenLink[anchor.URL] = true
						page.Links = append(page.Links, *anchor)
					}
					anchor = nil
				}
			}
			if breaking[name] {
				text.newline()
			}
		}
	}
}

// clean collapses white space and bounds a short label.
func clean(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > limit {
		s = string([]rune(s)[:limit])
	}
	return s
}

// htmlText collects visible text with white space collapsed: single spaces
// inside a line, no blank lines in a row.
type htmlText struct {
	b     strings.Builder
	left  int
	cut   bool
	last  rune // last rune written; 0 at the start, '\n' after a line break
	space bool // a space is owed before the next visible rune
}

func (t *htmlText) put(r rune) {
	if t.left <= 0 {
		t.cut = true
		return
	}
	t.left--
	t.b.WriteRune(r)
	t.last = r
}

func (t *htmlText) write(s string) {
	for _, r := range s {
		switch {
		case unicode.IsSpace(r) || r == '\u00a0':
			t.space = true
		case unicode.IsControl(r) || r == utf8.RuneError:
		default:
			if t.space && t.last != 0 && t.last != '\n' {
				t.put(' ')
			}
			t.space = false
			t.put(r)
		}
	}
}

func (t *htmlText) newline() {
	t.space = false
	if t.last != 0 && t.last != '\n' {
		t.put('\n')
	}
}

func (t *htmlText) String() string { return strings.TrimSpace(t.b.String()) }
