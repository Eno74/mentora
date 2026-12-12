package web

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"harness/internal/lms/lmstest"
	"harness/internal/study"
)

// withEntryName renames the FileHeader entry of an HWP 5 file, as if the
// compound file were a PowerPoint 97-2003 file or an encrypted PPTX.
func withEntryName(t *testing.T, hwp []byte, name string) []byte {
	t.Helper()
	var field []byte
	for _, r := range name + "\x00" {
		field = append(field, byte(r), 0)
	}
	at := bytes.Index(hwp, []byte("F\x00i\x00l\x00e\x00H\x00e\x00a\x00d\x00e\x00r\x00"))
	if at < 0 {
		t.Fatal("no FileHeader entry")
	}
	out := bytes.Clone(hwp)
	copy(out[at:at+64], make([]byte, 64))
	copy(out[at:], field)
	binary.LittleEndian.PutUint16(out[at+64:], uint16(len(field)))
	return out
}

// A presentation (internal/extract/testdata/lecture.pptx: three slides, the
// second only a picture, notes on the third) becomes a material of text with
// a page per slide, uploaded, dropped or taken from the LMS.
func TestPPTXMaterialHasAPagePerSlide(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	course := alice.course("운영체제")
	pptx := hwpFile(t, "lecture.pptx")
	// Dropped, it waits as "pptx".
	up := expect[study.InboxUpload](t, alice.drop("4주차 메모리.pptx", pptx, course, ""), http.StatusCreated)
	if up.Format != "pptx" || up.Kind != "material" {
		t.Fatalf("upload: %+v", up)
	}
	if v := item(t, alice.inbox(), up.ID); v.Pages != 3 || !slices.Equal(v.Kinds, []string{"material", "syllabus"}) {
		t.Fatalf("waiting: %+v", v)
	}
	res := expect[struct {
		Results []study.InboxResult `json:"results"`
	}](t, alice.do(http.MethodPost, "/api/inbox/apply", map[string]any{"ids": []int64{up.ID}, "provider": "", "today": "2026-03-20"}), http.StatusOK).Results
	if len(res) != 1 || !res[0].OK || res[0].MaterialID == 0 {
		t.Fatalf("apply: %+v", res)
	}

	// Uploaded to the course, it is the same: a page per slide.
	m := expect[materialView](t, alice.upload(course, "4주차 메모리.pptx", pptx), http.StatusCreated)
	if m.Kind != "text" || m.Pages != 3 || m.TextPages != 2 {
		t.Fatalf("material: %+v", m)
	}
	type materialBody struct {
		PageTexts []string `json:"page_texts"`
	}
	for _, id := range []int64{res[0].MaterialID, m.ID} {
		pages := expect[materialBody](t, alice.do(http.MethodGet, fmt.Sprintf("/api/materials/%d", id), nil), http.StatusOK).PageTexts
		if len(pages) != 3 || !strings.HasPrefix(pages[0], "운영체제 4주차: 메모리 관리\n") || pages[1] != "" ||
			!strings.Contains(pages[2], "[발표자 노트]\nLRU는 가장 오래") {
			t.Fatalf("material %d pages: %q", id, pages)
		}
	}
}

// Old and locked presentations are refused with their reason, and leave
// nothing behind.
func TestPPTXRefusals(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	course := alice.course("OS")
	hwp := hwpFile(t, "lecture.hwp")
	for _, c := range []struct {
		name   string
		data   []byte
		status int
		code   string
	}{
		{"PowerPoint 97-2003", withEntryName(t, hwp, "PowerPoint Document"), http.StatusUnsupportedMediaType, "ppt_old"},
		{"locked with a password", withEntryName(t, hwp, "EncryptedPackage"), http.StatusUnprocessableEntity, "office_password"},
	} {
		refused(t, c.name, alice.upload(course, "슬라이드.pptx", c.data), c.status, c.code)
		refused(t, c.name+" (dropped)", alice.drop("슬라이드.pptx", c.data, course, ""), c.status, c.code)
	}
	if files := storedFiles(t, e); len(files) != 0 {
		t.Errorf("refused uploads left files: %v", files)
	}
}

// The LMS's presentations are downloaded and read; an old .ppt stays a link
// without being downloaded.
func TestLMSTakesPPTXAttachments(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	site := lmstest.NewILOS([]lmstest.ILOSCourse{{KJ: "A20993100001022002", Name: "운영체제", Code: "100001-02", Posts: []lmstest.ILOSPost{
		{ID: "9000001", Title: "4주차", Files: []lmstest.ILOSFile{
			{Seq: "41", Name: "4주차 메모리.pptx", Data: hwpFile(t, "lecture.pptx")},
			{Seq: "42", Name: "옛 슬라이드.ppt", Data: withEntryName(t, hwpFile(t, "lecture.hwp"), "PowerPoint Document")},
		}},
	}}}, nil)
	defer site.Close()
	st := alice.lmsOK(http.MethodPost, "/api/lms/connect", map[string]any{"name": "학교", "url": site.URL + "/ilos/main/main_form.acl", "username": site.User, "password": site.Password})
	c := lmsCourseOf(t, st, "운영체제")
	alice.lmsOK(http.MethodPut, "/api/lms/courses", map[string]any{"courses": []map[string]any{{"id": c.ID, "selected": true, "course_id": -1}}})
	st = alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	c = lmsCourseOf(t, st, "운영체제")
	if got := alice.materialNames(c.CourseID); !slices.Equal(got, []string{"4주차 메모리.pptx"}) {
		t.Errorf("materials = %q", got)
	}
	var reasons []string
	for _, link := range st.Links {
		reasons = append(reasons, link.Title+":"+link.Reason)
	}
	if !slices.Equal(reasons, []string{"옛 슬라이드.ppt:ppt_old"}) {
		t.Errorf("links = %q", reasons)
	}
	if n := site.Count(http.MethodGet, "/ilos/co/efile_download.acl"); n != 1 {
		t.Errorf("%d downloads, want 1 (the ppt is not downloaded)", n)
	}
}
