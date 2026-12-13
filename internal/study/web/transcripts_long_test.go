package web

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"harness/internal/extract/pdftest"
)

// A made-up class of four hours over three lecture PDFs of eight pages each:
// a roll call, then every page in turn, a break of fifteen minutes halfway.
const (
	longMaterials = 3
	longPages     = 8
	longClass     = 4 * time.Hour
	longBreak     = 15 * time.Minute
	longCue       = 500 * time.Millisecond // automatic captions: a few words a cue
)

// pageWords are made-up terms of page p of material m: three-syllable Hangul
// words that no other page has.
func pageWords(m, p int) []string {
	r := rand.New(rand.NewPCG(uint64(m+1), uint64(p+1)))
	words := make([]string, 10)
	for i := range words {
		w := make([]rune, 3)
		for k := range w {
			w[k] = rune(0xAC00 + r.IntN(11172))
		}
		words[i] = string(w)
	}
	return words
}

func longSlides(m int) []byte {
	pages := make([]string, longPages)
	for p := range pages {
		pages[p] = fmt.Sprintf("Lecture %d page %d\n%s", m+1, p+1, strings.Join(pageWords(m, p), " "))
	}
	return pdftest.Text(pages...)
}

// longCues are the cues of the class: when each starts, its text, and the
// page (material*longPages + page, from 0) on screen; -1 for the roll call.
type longCueText struct {
	at   time.Duration
	text string
	page int
}

var (
	filler  = []string{"자 그러면", "여기 보시면", "그래서 이게", "한번 생각해 보면", "잠깐 물 좀 마시고", "질문 있으면 하세요", "다음으로 넘어가서", "그렇죠"}
	stories = []string{"예전에 회사 다닐 때", "서버가 새벽에 멈춰서", "다들 밤을 새웠는데", "결국 원인은 전원이었어요"}
)

func longCues() []longCueText {
	var out []longCueText
	at := time.Duration(0)
	for _, name := range fakeStudents {
		out = append(out, longCueText{at, name, -1}, longCueText{at + longCue, "네", -1})
		at += 2 * longCue
	}
	r := rand.New(rand.NewPCG(7, 7))
	total := longMaterials * longPages
	lecture := longClass - longBreak - at
	for page := range total {
		words := pageWords(page/longPages, page%longPages)
		at += 5 * time.Second // a pause after the story of the page before
		end := at + lecture/time.Duration(total)
		// The page ends with a story the slides do not have, after a pause:
		// which page was on screen is for a model to say.
		story := end - 40*longCue
		for n := 0; at < end; n++ {
			var text string
			switch {
			case at >= story:
				if story > 0 {
					at += 5 * time.Second
					story = 0
				}
				text = stories[n%len(stories)]
			case n%3 == 2: // talk with none of the page's words
				text = filler[r.IntN(len(filler))] + " " + filler[r.IntN(len(filler))]
			default:
				text = fmt.Sprintf("%s %s %s %s", filler[r.IntN(len(filler))], words[r.IntN(len(words))], words[r.IntN(len(words))], words[r.IntN(len(words))])
			}
			out = append(out, longCueText{at, text, page})
			at += longCue
		}
		if page == total/2-1 {
			at += longBreak
		}
	}
	return out
}

func srtTime(d time.Duration) string {
	ms := d.Milliseconds()
	return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3_600_000, ms/60_000%60, ms/1000%60, ms%1000)
}

func longSRT(cues []longCueText) []byte {
	var b bytes.Buffer
	for i, c := range cues {
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s\n\n", i+1, srtTime(c.at), srtTime(c.at+longCue), c.text)
	}
	return b.Bytes()
}

// longTXT is the class as plain text: a line a cue, a blank line between pages.
func longTXT(cues []longCueText) []byte {
	var b bytes.Buffer
	last := -1
	for _, c := range cues {
		if c.page != last {
			b.WriteString("\n")
			last = c.page
		}
		b.WriteString(c.text + "\n")
	}
	return b.Bytes()
}

// transcriptForm is an upload of a transcript covering the materials after
// the one of the path, in order.
func transcriptForm(t *testing.T, also []int64, filename string, data []byte) (*bytes.Buffer, string) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for _, id := range also {
		if err := form.WriteField("material", fmt.Sprint(id)); err != nil {
			t.Fatal(err)
		}
	}
	part, err := form.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(data)
	_ = form.Close()
	return &body, form.FormDataContentType()
}

// peakHeap runs f and returns how far the heap grew above where it was
// before, at most, sampled every millisecond.
func peakHeap(f func()) uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	base, peak := m.HeapAlloc, m.HeapAlloc
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		var m runtime.MemStats
		for {
			runtime.ReadMemStats(&m)
			peak = max(peak, m.HeapAlloc)
			select {
			case <-done:
				return
			case <-time.After(time.Millisecond):
			}
		}
	})
	f()
	close(done)
	wg.Wait()
	return peak - base
}

// A class of four hours over three PDFs, larger than the old 2 MB bound, is
// read, has its roll call taken out, is placed page by page across the PDFs,
// shows what placing the rest will cost, and is placed to the end by jobs
// that hand over to each other, all within a bounded amount of memory.
func TestLongTranscriptOverSeveralMaterials(t *testing.T) {
	model := &placer{}
	e := newEnv(t, func(o *options) { o.provider = model.provider })
	alice := e.signIn("alice@example.com")
	course := alice.course("Operating Systems")
	materials := make([]int64, longMaterials)
	for m := range materials {
		materials[m] = alice.pdf(course, fmt.Sprintf("week%d.pdf", m+1), longSlides(m))
	}
	cues := longCues()
	srt := longSRT(cues)
	if len(srt) <= 2<<20 {
		t.Fatalf("the srt is %d bytes, not beyond the old bound of 2 MB", len(srt))
	}

	body, contentType := transcriptForm(t, materials[1:], "class.srt", srt)
	var rec *httptest.ResponseRecorder
	grew := peakHeap(func() {
		rec = alice.send(http.MethodPost, fmt.Sprintf("/api/materials/%d/transcripts", materials[0]), contentType, body)
	})
	v := expect[transcriptView](t, rec, http.StatusCreated)
	t.Logf("%d bytes of srt, %d cues: %d paragraphs, %d pending; the heap grew by %d MB at most", len(srt), len(cues), v.Paragraphs, v.Pending, grew>>20)
	if grew > 200<<20 {
		t.Errorf("reading the transcript took %d MB", grew>>20)
	}
	if len(v.Materials) != longMaterials || v.Materials[0].ID != materials[0] || v.Materials[2].ID != materials[2] || v.Materials[1].Name != "week2.pdf" {
		t.Fatalf("materials: %+v", v.Materials)
	}
	if v.RollCalls != 1 || v.Names != len(fakeStudents) || v.Paragraphs < 1000 || v.Pending == 0 {
		t.Fatalf("transcript: %+v", v)
	}

	// Paragraphs placed by their words are on the page they were said at, in
	// the right PDF.
	got := expect[transcriptView](t, alice.do(http.MethodGet, fmt.Sprintf("/api/transcripts/%d", v.ID), nil), http.StatusOK)
	byText, right := 0, 0
	seen := map[int64]bool{}
	for _, p := range got.Items {
		for _, name := range fakeStudents {
			if strings.Contains(p.Text, name) {
				t.Fatalf("%s kept in %q", name, p.Text)
			}
		}
		seen[p.MaterialID] = true
		if p.Page < 1 || p.Page > longPages {
			t.Fatalf("paragraph %d on page %d of material %d", p.Seq, p.Page, p.MaterialID)
		}
		if p.Decided != "text" {
			continue
		}
		byText++
		// The page on screen when the paragraph started.
		at := time.Duration(p.Start) * time.Millisecond
		page := 0
		for _, c := range cues {
			if c.at > at {
				break
			}
			page = c.page
		}
		if p.MaterialID == materials[page/longPages] && p.Page == page%longPages+1 {
			right++
		}
	}
	if len(seen) != longMaterials || byText < v.Paragraphs/2 || right < byText*9/10 {
		t.Fatalf("materials %v; %d of %d paragraphs placed by their text, %d of them on the right page", seen, byText, v.Paragraphs, right)
	}

	// What placing the rest is expected to take, before it starts.
	alice.key("anthropic", testKey("alice"))
	type estimate struct {
		Paragraphs   int `json:"paragraphs"`
		Runs         int `json:"runs"`
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	}
	est := expect[estimate](t, alice.do(http.MethodGet, fmt.Sprintf("/api/transcripts/%d/estimate?provider=anthropic", v.ID), nil), http.StatusOK)
	t.Logf("estimate: %+v", est)
	if est.Paragraphs != v.Pending || est.Runs < 2 || est.InputTokens < est.Runs*1000 || est.OutputTokens < v.Pending*10 {
		t.Fatalf("estimate: %+v for %d pending", est, v.Pending)
	}
	refused(t, "estimate with an unknown provider", alice.do(http.MethodGet, fmt.Sprintf("/api/transcripts/%d/estimate?provider=nope", v.ID), nil), http.StatusBadRequest, "unknown_provider")

	// The jobs of this test have a minute: less than a job keeps in hand, so
	// each one places one part and hands the rest to the next.
	expect[transcriptView](t, alice.do(http.MethodPost, fmt.Sprintf("/api/transcripts/%d/place", v.ID), map[string]string{"provider": "anthropic"}), http.StatusOK)
	done := alice.awaitTranscript(v.ID)
	if done.Status != "done" || done.Pending != 0 {
		t.Fatalf("done: %+v", done)
	}
	var jobs int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM jobs WHERE kind = 'transcript_map' AND status = 'done'`).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	model.mu.Lock()
	runs := len(model.tasks)
	model.mu.Unlock()
	if runs != est.Runs || jobs != est.Runs {
		t.Fatalf("%d runs in %d jobs, estimated %d runs", runs, jobs, est.Runs)
	}

	// The course's collection names the PDF and its own page.
	type remarks struct {
		Extra []struct {
			MaterialID   int64  `json:"material_id"`
			MaterialName string `json:"material_name"`
			Page         int    `json:"page"`
		} `json:"extra"`
	}
	r := expect[remarks](t, alice.do(http.MethodGet, fmt.Sprintf("/api/courses/%d/remarks", course), nil), http.StatusOK)
	inSecond := 0
	for _, x := range r.Extra {
		m := slices.Index(materials, x.MaterialID)
		if m < 0 || x.MaterialName != fmt.Sprintf("week%d.pdf", m+1) || x.Page < 1 || x.Page > longPages {
			t.Fatalf("remark: %+v", x)
		}
		if m == 1 {
			inSecond++
		}
	}
	if inSecond == 0 {
		t.Fatalf("no remark on week2.pdf among %d", len(r.Extra))
	}

	// The same class as text, without times.
	txt := longTXT(cues)
	body, contentType = transcriptForm(t, materials[1:], "class.txt", txt)
	vt := expect[transcriptView](t, alice.send(http.MethodPost, fmt.Sprintf("/api/materials/%d/transcripts", materials[0]), contentType, body), http.StatusCreated)
	if vt.Format != "txt" || vt.RollCalls != 1 || vt.Paragraphs < 1000 || len(vt.Materials) != longMaterials {
		t.Fatalf("%d bytes of text: %+v", len(txt), vt)
	}

	// Every PDF of a transcript lists it; deleting one deletes the transcript.
	type materialBody struct {
		Transcripts []transcriptView `json:"transcripts"`
	}
	if listed := expect[materialBody](t, alice.do(http.MethodGet, fmt.Sprintf("/api/materials/%d", materials[2]), nil), http.StatusOK).Transcripts; len(listed) != 2 {
		t.Fatalf("the third PDF lists %d transcripts", len(listed))
	}
	expect[struct{}](t, alice.do(http.MethodDelete, fmt.Sprintf("/api/materials/%d", materials[1]), nil), http.StatusNoContent)
	refused(t, "a transcript of a deleted PDF", alice.do(http.MethodGet, fmt.Sprintf("/api/transcripts/%d", v.ID), nil), http.StatusNotFound, "not_found")
}

// The PDFs of a transcript are the user's, of one course, each once.
func TestTranscriptMaterialsRefused(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@example.com"), e.signIn("bob@example.com")
	course, other := alice.course("OS"), alice.course("Networks")
	first := alice.pdf(course, "week1.pdf", osSlides())
	second := alice.pdf(course, "week2.pdf", osSlides())
	elsewhere := alice.pdf(other, "week1.pdf", osSlides())
	bobs := bob.pdf(bob.course("OS"), "week1.pdf", osSlides())
	srt := transcriptFile(t, "class.srt")
	upload := func(also ...int64) *httptest.ResponseRecorder {
		body, contentType := transcriptForm(t, also, "class.srt", srt)
		return alice.send(http.MethodPost, fmt.Sprintf("/api/materials/%d/transcripts", first), contentType, body)
	}
	refused(t, "the same PDF twice", upload(second, first), http.StatusBadRequest, "invalid_transcript_materials")
	refused(t, "a PDF of another course", upload(elsewhere), http.StatusNotFound, "not_found")
	refused(t, "bob's PDF", upload(bobs), http.StatusNotFound, "not_found")
	many := make([]int64, 10)
	for i := range many {
		many[i] = second
	}
	refused(t, "too many PDFs", upload(many...), http.StatusBadRequest, "invalid_transcript_materials")
	if v := expect[transcriptView](t, upload(second), http.StatusCreated); len(v.Materials) != 2 {
		t.Fatalf("two PDFs: %+v", v)
	}
}
