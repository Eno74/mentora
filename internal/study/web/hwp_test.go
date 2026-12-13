package web

import (
	"archive/zip"
	"bytes"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"harness/internal/lms/lmstest"
	"harness/internal/study"
)

// hwpFile is a made-up lecture handout of internal/extract/testdata: four
// pages, the third started by the saved layout, a table on the first.
func hwpFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "extract", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// withHWPProperties sets the FileHeader properties of an HWP 5 file.
func withHWPProperties(t *testing.T, data []byte, props byte) []byte {
	t.Helper()
	out := bytes.Clone(data)
	at := bytes.Index(out, []byte("HWP Document File"))
	if at < 0 {
		t.Fatal("no FileHeader")
	}
	out[at+36] = props
	return out
}

// officeZip is a Word file as far as its container goes.
func officeZip(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, name := range []string{"[Content_Types].xml", "word/document.xml"} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("<x/>"))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// An HWP handout becomes a material of text with pages: the lecture screen
// gets its pages' text, a lecture note is written page by page, and a
// transcript goes with it as with a PDF.
func TestHWPMaterialHasPagesForNotesAndTranscripts(t *testing.T) {
	model := &noteModel{}
	e := newEnv(t, func(o *options) { o.provider = model.provider })
	alice := e.signIn("alice@example.com")
	course := alice.course("운영체제")
	m := expect[materialView](t, alice.upload(course, "3주차 스케줄링.hwp", hwpFile(t, "lecture.hwp")), http.StatusCreated)
	if m.Kind != "text" || m.Pages != 4 || m.TextPages != 4 || m.Name != "3주차 스케줄링.hwp" {
		t.Fatalf("material: %+v", m)
	}
	type materialBody struct {
		PageTexts []string `json:"page_texts"`
	}
	pages := expect[materialBody](t, alice.do(http.MethodGet, fmt.Sprintf("/api/materials/%d", m.ID), nil), http.StatusOK).PageTexts
	if len(pages) != 4 || !strings.Contains(pages[0], "FCFS | 아니오 | 먼저 온 순서대로") || !strings.HasPrefix(pages[1], "문맥 교환\n") {
		t.Fatalf("pages: %q", pages)
	}
	// There is no PDF to draw.
	refused(t, "the original as a PDF", alice.do(http.MethodGet, fmt.Sprintf("/api/materials/%d/file", m.ID), nil), http.StatusNotFound, "not_found")

	alice.key("anthropic", testKey("alice"))
	note := alice.awaitNote(alice.startNote(m.ID, "anthropic").ID)
	if note.Status != "done" || note.Pages != 4 || len(note.Blocks) != 6 || !strings.Contains(note.Blocks[3].Markdown, "응답 시간과 처리량") {
		t.Fatalf("note: %+v", note)
	}
	if task := model.runs()[0]; !strings.Contains(task, "pages 1 to 4 of 4") || !strings.Contains(task, "RR | 예 | 시간 할당량마다 교대") {
		t.Errorf("the model was given:\n%s", task)
	}

	if tr := alice.uploadTranscript(m.ID, "class.srt", transcriptFile(t, "class.srt")); tr.ID == 0 {
		t.Fatalf("transcript: %+v", tr)
	}
	// A plain text material still has no pages to go with.
	text := alice.material(course, "notes.txt", lecture)
	refused(t, "a text material", alice.uploadTo(fmt.Sprintf("/api/materials/%d/transcripts", text), "class.srt", transcriptFile(t, "class.srt")), http.StatusBadRequest, "not_pdf")
}

// Each HWP that cannot be read says why, and leaves nothing behind.
func TestHWPRefusals(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	course := alice.course("OS")
	hwp := hwpFile(t, "lecture.hwp")
	cases := []struct {
		name   string
		data   []byte
		status int
		code   string
	}{
		{"locked with a password", withHWPProperties(t, hwp, 0x03), http.StatusUnprocessableEntity, "hwp_password"},
		{"a distribution document", withHWPProperties(t, hwp, 0x05), http.StatusUnprocessableEntity, "hwp_distribution"},
		{"pictures only", hwpFile(t, "blank.hwpx"), http.StatusUnprocessableEntity, "no_text"},
		{"Hangul 97", append([]byte("HWP Document File V3.00 \x1a\x01\x02\x03\x04\x05"), make([]byte, 300)...), http.StatusUnsupportedMediaType, "hwp_old"},
		{"a Word file", officeZip(t), http.StatusUnsupportedMediaType, "office_file"},
		{"damaged", hwp[:len(hwp)/2], http.StatusUnprocessableEntity, "unreadable"},
	}
	for _, c := range cases {
		refused(t, c.name, alice.upload(course, "문서.hwp", c.data), c.status, c.code)
		refused(t, c.name+" (dropped)", alice.drop("문서.hwp", c.data, course, ""), c.status, c.code)
	}
	if files := storedFiles(t, e); len(files) != 0 {
		t.Errorf("refused uploads left files: %v", files)
	}
}

// Dropped HWP files wait as "hwp" and become materials with pages; a
// transcript may be paired with one; an HWP syllabus is read as text.
func TestInboxTakesHWP(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	course := alice.course("운영체제")
	up := expect[study.InboxUpload](t, alice.drop("3주차.hwpx", hwpFile(t, "lecture.hwpx"), course, ""), http.StatusCreated)
	if up.Format != "hwp" || up.Kind != "material" {
		t.Fatalf("upload: %+v", up)
	}
	if v := item(t, alice.inbox(), up.ID); v.Pages != 4 || !slices.Equal(v.Kinds, []string{"material", "syllabus"}) {
		t.Fatalf("waiting: %+v", v)
	}
	apply := func(id int64) study.InboxResult {
		t.Helper()
		res := expect[struct {
			Results []study.InboxResult `json:"results"`
		}](t, alice.do(http.MethodPost, "/api/inbox/apply", map[string]any{"ids": []int64{id}, "provider": "", "today": "2026-03-20"}), http.StatusOK).Results
		if len(res) != 1 || !res[0].OK {
			t.Fatalf("apply: %+v", res)
		}
		return res[0]
	}
	material := apply(up.ID).MaterialID
	got := alice.contents(course).MaterialList
	if len(got) != 1 || got[0].ID != material || got[0].Kind != "text" || got[0].Pages != 4 {
		t.Fatalf("materials: %+v", got)
	}
	rec := alice.dropped("수업 녹음.srt", transcriptFile(t, "class.srt"))
	expect[any](t, alice.do(http.MethodPut, fmt.Sprintf("/api/inbox/%d/choice", rec.ID), study.InboxChoice{Kind: "transcript", CourseID: course, Week: -1, MaterialIDs: []int64{material}}), http.StatusOK)
	if r := apply(rec.ID); r.TranscriptID == 0 || r.MaterialID != material {
		t.Fatalf("transcript applied: %+v", r)
	}

	// An HWP syllabus uploaded where syllabi go is kept as text.
	im := expect[study.ImportView](t, alice.uploadTo(fmt.Sprintf("/api/courses/%d/imports", course), "강의계획서.hwp", hwpFile(t, "lecture.hwp")), http.StatusCreated)
	if im.Kind != "text" {
		t.Fatalf("import: %+v", im)
	}
}

// The LMS's HWP attachments are downloaded and read like its PDFs.
func TestLMSTakesHWPAttachments(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	site := lmstest.NewILOS([]lmstest.ILOSCourse{{KJ: "A20993100001022002", Name: "운영체제", Code: "100001-02", Posts: []lmstest.ILOSPost{
		{ID: "9000001", Title: "3주차", Files: []lmstest.ILOSFile{
			{Seq: "31", Name: "3주차 스케줄링.hwp", Data: hwpFile(t, "lecture.hwp")},
			{Seq: "32", Name: "강의 계획.hwpx", Data: hwpFile(t, "lecture.hwpx")},
			{Seq: "33", Name: "그림뿐.hwpx", Data: hwpFile(t, "blank.hwpx")},
		}},
	}}}, nil)
	defer site.Close()
	st := alice.lmsOK(http.MethodPost, "/api/lms/connect", map[string]any{"name": "학교", "url": site.URL + "/ilos/main/main_form.acl", "username": site.User, "password": site.Password})
	c := lmsCourseOf(t, st, "운영체제")
	alice.lmsOK(http.MethodPut, "/api/lms/courses", map[string]any{"courses": []map[string]any{{"id": c.ID, "selected": true, "course_id": -1}}})
	st = alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	c = lmsCourseOf(t, st, "운영체제")
	if got := alice.materialNames(c.CourseID); !slices.Equal(got, []string{"3주차 스케줄링.hwp", "강의 계획.hwpx"}) {
		t.Errorf("materials = %q", got)
	}
	var reasons []string
	for _, link := range st.Links {
		reasons = append(reasons, link.Title+":"+link.Reason)
	}
	if !slices.Equal(reasons, []string{"그림뿐.hwpx:no_text"}) {
		t.Errorf("links = %q", reasons)
	}
}
