package web

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"harness/internal/extract/pdftest"
	"harness/internal/study"
)

// form posts multipart fields in order, then the file.
func (c *client) form(path string, fields [][2]string, filename string, data []byte) *httptest.ResponseRecorder {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for _, f := range fields {
		_ = form.WriteField(f[0], f[1])
	}
	part, err := form.CreateFormFile("file", filename)
	if err != nil {
		c.e.t.Fatal(err)
	}
	_, _ = part.Write(data)
	_ = form.Close()
	return c.send(http.MethodPost, path, form.FormDataContentType(), &body)
}

// weekThree gives 자료구조 two PDFs in week 3, b before a in the week's row,
// and one in week 1.
func weekThree(t *testing.T, c *client, ds int64) (intro, a, b int64) {
	t.Helper()
	intro = c.pdf(ds, "intro.pdf", dsSlides("1주차", "강의 소개와 복잡도"))
	a = c.pdf(ds, "stack.pdf", dsSlides("스택", "스택: push와 pop"))
	b = c.pdf(ds, "queue.pdf", dsSlides("큐", "큐: enqueue와 dequeue"))
	for _, x := range []struct {
		id   int64
		week int
	}{{intro, 1}, {b, 3}, {a, 3}} {
		expect[materialView](t, c.do(http.MethodPatch, fmt.Sprintf("/api/materials/%d", x.id), study.MaterialEdit{Week: &x.week}), http.StatusOK)
	}
	return intro, a, b
}

func transcriptOf(h courseContents, name string) transcriptView {
	for _, t := range h.Transcripts {
		if t.Name == name {
			return t
		}
	}
	return transcriptView{}
}

func materialIDs(t transcriptView) []int64 {
	out := make([]int64, len(t.Materials))
	for i, m := range t.Materials {
		out[i] = m.ID
	}
	return out
}

// A dropped transcript goes with the PDFs of the week its name's day falls
// in, in the order of the week's row; one whose clues are weak is shown as an
// estimate and goes with nothing until the student chooses.
func TestInboxLinksATranscriptToTheWeeksPDFs(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	ds, _ := twoCourses(t, alice)
	_, a, b := weekThree(t, alice, ds)

	// Tuesday 17 March, in week 3 of the table.
	sure := expect[study.InboxUpload](t, alice.drop("자료구조_0317.srt", transcriptFile(t, "class.srt"), 0, "2026-03-17T12:00"), http.StatusCreated)
	// Friday 20 March: no class of 자료구조 that day.
	weak := expect[study.InboxUpload](t, alice.drop("녹음_0320.vtt", transcriptFile(t, "class.vtt"), ds, "2026-03-20T12:00"), http.StatusCreated)

	in := alice.inbox()
	v := item(t, in, sure.ID)
	if v.CourseID != ds || v.Week != 3 || v.WeekBy != "rule" || !slices.Equal(v.MaterialIDs, []int64{b, a}) || v.MaterialBy != "rule" ||
		!strings.Contains(v.WeekReason, "파일 이름 날짜 3/17(화) 수업 → 3주차") {
		t.Errorf("sure transcript: %+v", v)
	}
	w := item(t, in, weak.ID)
	if w.Week != 0 || w.SuggestedWeek != 3 || len(w.MaterialIDs) != 0 || !strings.Contains(w.Reason, "추정") || w.Confidence >= 0.5 {
		t.Errorf("weak transcript: %+v", w)
	}

	// The student picks the PDF of the weak one by hand.
	refused(t, "a PDF twice", alice.do(http.MethodPut, fmt.Sprintf("/api/inbox/%d/choice", weak.ID), study.InboxChoice{Week: -1, MaterialIDs: []int64{a, a}}), http.StatusBadRequest, "invalid_choice")
	in = expect[inboxView](t, alice.do(http.MethodPut, fmt.Sprintf("/api/inbox/%d/choice", weak.ID), study.InboxChoice{CourseID: ds, Week: -1, MaterialIDs: []int64{a}}), http.StatusOK)
	if w := item(t, in, weak.ID); !slices.Equal(w.MaterialIDs, []int64{a}) || w.MaterialBy != "user" {
		t.Fatalf("after choosing: %+v", w)
	}

	res := expect[struct {
		Results []study.InboxResult `json:"results"`
	}](t, alice.do(http.MethodPost, "/api/inbox/apply", map[string]any{"ids": []int64{sure.ID, weak.ID}, "provider": "", "today": "2026-03-20"}), http.StatusOK).Results
	for _, r := range res {
		if !r.OK {
			t.Fatalf("apply: %+v", res)
		}
	}
	h := alice.contents(ds)
	if got := materialIDs(transcriptOf(h, "자료구조_0317.srt")); !slices.Equal(got, []int64{b, a}) {
		t.Errorf("sure transcript covers %v", got)
	}
	if got := materialIDs(transcriptOf(h, "녹음_0320.vtt")); !slices.Equal(got, []int64{a}) {
		t.Errorf("weak transcript covers %v", got)
	}
	// What the guess chose may be sorted again; what the student chose is theirs.
	org := expect[study.Organizing](t, alice.do(http.MethodGet, fmt.Sprintf("/api/organize?course=%d", ds), nil), http.StatusOK)
	for _, p := range org.Transcripts {
		t.Errorf("transcripts in their week proposed again: %+v", p)
	}
}

// The upload form asks for the week of a transcript before uploading it, and
// uploads it with the PDFs of that week, marked as the guess's choice.
func TestGuessTranscriptWeek(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	ds, _ := twoCourses(t, alice)
	_, a, b := weekThree(t, alice, ds)
	path := fmt.Sprintf("/api/courses/%d/transcripts/guess", ds)

	g := expect[study.TranscriptGuess](t, alice.form(path, [][2]string{{"modified", "2026-03-17T12:00"}}, "자료구조 3주차.srt", transcriptFile(t, "class.srt")), http.StatusOK)
	if g.Week != 3 || g.Estimated || g.By != "rule" || !slices.Equal(g.MaterialIDs, []int64{b, a}) || !strings.Contains(g.Reason, "파일 이름의 '3주차'") {
		t.Errorf("guess: %+v", g)
	}
	// Only what was said: the class mentions 스택 once, week 3's topic. An
	// estimate, which the form does not choose for the student.
	g = expect[study.TranscriptGuess](t, alice.form(path, nil, "녹음.srt", transcriptFile(t, "class.srt")), http.StatusOK)
	if g.Week != 3 || !g.Estimated || !strings.Contains(g.Reason, "추정") {
		t.Errorf("weak clue: %+v", g)
	}
	// Asking a model needs a key.
	refused(t, "a model without a key", alice.form(path, [][2]string{{"provider", "deepseek"}}, "녹음.srt", transcriptFile(t, "class.srt")), http.StatusConflict, "key_missing")
	bob := e.signIn("bob@example.com")
	refused(t, "bob guesses in alice's course", bob.form(path, nil, "녹음.srt", transcriptFile(t, "class.srt")), http.StatusNotFound, "not_found")
}

// "자동 정리" links transcripts already uploaded to the notes their words
// cover: one picked by hand is shown but left alone; applying places the
// paragraphs again, and undo puts it back. One whose PDFs a guess chose goes
// with the notes its words cover as soon as it is uploaded.
func TestOrganizeLinksTranscriptsToTheirNotes(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	ds, _ := twoCourses(t, alice)
	intro := alice.pdf(ds, "intro.pdf", dsSlides("1주차", "강의 소개와 복잡도"))
	a := alice.pdf(ds, "stack.pdf", pdftest.Text("스택", "스택은 나중에 넣은 것을 먼저 꺼내는 후입선출 구조 push pop"))
	b := alice.pdf(ds, "queue.pdf", pdftest.Text("큐", "큐는 먼저 넣은 것을 먼저 꺼내는 선입선출 구조 enqueue dequeue"))
	for _, x := range []struct {
		id   int64
		week int
	}{{intro, 1}, {b, 3}, {a, 3}} {
		expect[materialView](t, alice.do(http.MethodPatch, fmt.Sprintf("/api/materials/%d", x.id), study.MaterialEdit{Week: &x.week}), http.StatusOK)
	}
	// The class went through the queue slides (b), then the stack slides (a).
	class := classOf(
		"오늘은 큐입니다 큐는 먼저 넣은 것을 먼저 꺼내는 선입선출 구조 enqueue dequeue",
		"다시 말해 큐는 먼저 넣은 것을 먼저 꺼내는 선입선출 구조예요",
		"이제 스택 스택은 나중에 넣은 것을 먼저 꺼내는 후입선출 구조 push pop",
		"다시 말해 스택은 나중에 넣은 것을 먼저 꺼내는 후입선출 구조예요",
	)

	byHand := alice.uploadTranscript(intro, "자료구조_0317.txt", class)
	auto := expect[transcriptView](t, alice.form(fmt.Sprintf("/api/materials/%d/transcripts", intro), [][2]string{{"auto", "1"}, {"modified", "2026-03-19T13:00"}},
		"녹음.txt", class), http.StatusCreated)
	if !slices.Equal(materialIDs(auto), []int64{b, a}) {
		t.Errorf("the guess's PDF did not give way to the notes the words cover: %v", materialIDs(auto))
	}

	org := expect[study.Organizing](t, alice.do(http.MethodGet, "/api/organize", nil), http.StatusOK)
	got := map[int64]study.TranscriptProposal{}
	for _, p := range org.Transcripts {
		got[p.TranscriptID] = p
	}
	if p := got[byHand.ID]; p.Week != 3 || !p.Locked || !slices.Equal(p.MaterialIDs, []int64{b, a}) || len(p.FromMaterials) != 1 || p.FromMaterials[0].ID != intro ||
		!strings.Contains(p.Reason, "낱말이 맞는 문단") {
		t.Errorf("by hand: %+v", p)
	}
	if p, ok := got[auto.ID]; ok {
		t.Errorf("a transcript on its notes proposed again: %+v", p)
	}

	expect[any](t, alice.do(http.MethodPost, "/api/organize/apply", map[string]any{"transcripts": []study.TranscriptRelink{{TranscriptID: byHand.ID, MaterialIDs: []int64{b, a}}}}), http.StatusNoContent)
	h := alice.contents(ds)
	moved := transcriptOf(h, "자료구조_0317.txt")
	if !slices.Equal(materialIDs(moved), []int64{b, a}) || moved.Paragraphs != byHand.Paragraphs || moved.Status != "done" && moved.Status != "ready" {
		t.Errorf("after applying: %+v", moved)
	}
	// Every paragraph is on a page of the new PDFs.
	full := expect[transcriptView](t, alice.do(http.MethodGet, fmt.Sprintf("/api/transcripts/%d", byHand.ID), nil), http.StatusOK)
	for _, p := range full.Items {
		if p.MaterialID != a && p.MaterialID != b {
			t.Fatalf("paragraph %d on material %d", p.Seq, p.MaterialID)
		}
	}

	bob := e.signIn("bob@example.com")
	refused(t, "bob links alice's", bob.do(http.MethodPost, "/api/organize/apply", map[string]any{"transcripts": []study.TranscriptRelink{{TranscriptID: byHand.ID, MaterialIDs: []int64{a}}}}), http.StatusNotFound, "not_found")
	other := bob.course("Bob's")
	bobPDF := bob.pdf(other, "b.pdf", pdftest.Text("Bob slides", "Some lecture about nothing in particular"))
	refused(t, "alice links bob's PDF", alice.do(http.MethodPost, "/api/organize/apply", map[string]any{"transcripts": []study.TranscriptRelink{{TranscriptID: byHand.ID, MaterialIDs: []int64{bobPDF}}}}), http.StatusNotFound, "not_found")

	undone := expect[struct {
		Restored int `json:"restored"`
	}](t, alice.do(http.MethodPost, "/api/organize/undo", nil), http.StatusOK)
	back := expect[transcriptView](t, alice.do(http.MethodGet, fmt.Sprintf("/api/transcripts/%d", byHand.ID), nil), http.StatusOK)
	if undone.Restored != 1 || !slices.Equal(materialIDs(back), []int64{intro}) || back.Pending != byHand.Pending {
		t.Errorf("after undo (%d): %+v", undone.Restored, back)
	}
	for _, p := range back.Items {
		if p.MaterialID != intro {
			t.Fatalf("paragraph %d on material %d after undo", p.Seq, p.MaterialID)
		}
	}
}
