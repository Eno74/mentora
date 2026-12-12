package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"harness/internal/agent"
	"harness/internal/extract/pdftest"
	"harness/internal/llm"
	"harness/internal/llm/fake"
	"harness/internal/study"
	"harness/internal/study/store"
)

// drop sends one file the way the page's drop zone does: the course it was
// dropped on (0: none) and the file's time first, then the file.
func (c *client) drop(name string, data []byte, courseID int64, modified string) *httptest.ResponseRecorder {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if courseID != 0 {
		_ = form.WriteField("course_id", strconv.FormatInt(courseID, 10))
	}
	if modified != "" {
		_ = form.WriteField("modified", modified)
	}
	part, err := form.CreateFormFile("file", name)
	if err != nil {
		c.e.t.Fatal(err)
	}
	_, _ = part.Write(data)
	_ = form.Close()
	return c.send(http.MethodPost, "/api/inbox", form.FormDataContentType(), &body)
}

func (c *client) dropped(name string, data []byte) study.InboxUpload {
	c.e.t.Helper()
	return expect[study.InboxUpload](c.e.t, c.drop(name, data, 0, ""), http.StatusCreated)
}

func (c *client) inbox() inboxView {
	c.e.t.Helper()
	return expect[inboxView](c.e.t, c.do(http.MethodGet, "/api/inbox", nil), http.StatusOK)
}

func item(t *testing.T, in inboxView, id int64) study.InboxItemView {
	t.Helper()
	for _, v := range in.Items {
		if v.ID == id {
			return v
		}
	}
	t.Fatalf("upload %d is not in the inbox: %+v", id, in.Items)
	return study.InboxItemView{}
}

type courseContents struct {
	MaterialList []materialView   `json:"material_list"`
	Transcripts  []transcriptView `json:"transcripts"`
	Jobs         []jobView        `json:"jobs"`
	Weeks        []store.Week     `json:"weeks"`
	Info         store.CourseInfo `json:"info"`
}

func (c *client) contents(course int64) courseContents {
	c.e.t.Helper()
	return expect[courseContents](c.e.t, c.do(http.MethodGet, fmt.Sprintf("/api/courses/%d", course), nil), http.StatusOK)
}

// twoCourses gives the student two courses: 자료구조 with its number,
// professor, class times and week table, and 운영체제 with class times only.
func twoCourses(t *testing.T, c *client) (ds, os int64) {
	t.Helper()
	ds, os = c.course("자료구조"), c.course("운영체제")
	expect[any](t, c.do(http.MethodPut, fmt.Sprintf("/api/courses/%d/info", ds), store.Syllabus{
		CourseInfo: store.CourseInfo{Importance: store.DefaultImportance, Code: "CSE2010-01", Professor: "김교수", Grading: []store.Grade{},
			Meetings: []store.Meeting{{Weekday: 2, Start: "10:30", End: "11:45"}, {Weekday: 4, Start: "10:30", End: "11:45"}}},
		Weeks: []store.Week{
			{Week: 1, Date: "2026-03-03", Topic: "강의 소개와 복잡도"},
			{Week: 2, Date: "2026-03-10", Topic: "배열과 연결 리스트"},
			{Week: 3, Date: "2026-03-17", Topic: "스택과 큐"},
			{Week: 4, Date: "2026-03-24", Topic: "트리와 이진 탐색 트리"},
		},
		Events: []store.Event{},
	}), http.StatusNoContent)
	expect[any](t, c.do(http.MethodPut, fmt.Sprintf("/api/courses/%d/info", os), store.Syllabus{
		CourseInfo: store.CourseInfo{Importance: store.DefaultImportance, Grading: []store.Grade{}, Meetings: []store.Meeting{{Weekday: 1, Start: "09:00", End: "10:15"}}},
		Weeks:      []store.Week{}, Events: []store.Event{},
	}), http.StatusNoContent)
	return ds, os
}

const osSyllabus = `운영체제 강의계획서
성적 평가: 중간고사 30%, 기말고사 40%, 과제 30%
교재: Operating System Concepts
1주차 3/2 운영체제 소개
2주차 3/9 프로세스와 스레드
3주차 3/16 CPU 스케줄링
4주차 3/23 동기화
5주차 3/30 교착 상태
`

func dsSlides(title, body string) []byte {
	return pdftest.Text("자료구조 "+title, body+"\n자세한 설명과 예제를 함께 본다.")
}

// Several files of different kinds and courses dropped at once wait in no
// course, each with its kind, course, week and reason; nothing reaches a
// course before it is applied, and applying puts each where it was shown.
func TestInboxSortsAMixedDropAndAppliesIt(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	ds, os := twoCourses(t, alice)

	slides := alice.dropped("자료구조_3주차.pdf", dsSlides("3주차", "스택과 큐: push와 pop"))
	byTopic := alice.dropped("lecture.pdf", pdftest.Text("자료구조 - 트리와 이진 탐색 트리", "이진 탐색 트리에서 찾기와 넣기"))
	byCode := alice.dropped("notes.pdf", pdftest.Text("CSE2010 보충 자료", "배열의 복잡도 정리와 예제 풀이를 함께 본다."))
	// Recorded Tuesday 10:30, which is 자료구조, in week 3 of its table.
	recording := alice.dropped("음성 260317_103015.srt", transcriptFile(t, "class.srt"))
	syllabus := alice.dropped("운영체제 강의계획서.txt", []byte(osSyllabus))
	unknown := alice.dropped("slides.pdf", pdftest.Text("Introduction", "Some lecture about nothing in particular"))
	// The same file again is skipped.
	refused(t, "the same file again", alice.drop("다른 이름.pdf", dsSlides("3주차", "스택과 큐: push와 pop"), 0, ""), http.StatusConflict, "duplicate")

	if recording.Format != "srt" || recording.Kind != "transcript" || syllabus.Kind != "syllabus" || slides.Kind != "material" {
		t.Fatalf("kinds at upload: %+v %+v %+v", recording, syllabus, slides)
	}
	in := alice.inbox()
	if len(in.Items) != 6 {
		t.Fatalf("inbox: %+v", in.Items)
	}
	for _, c := range []struct {
		id         int64
		kind       string
		course     int64
		week       int
		reasonPart string
	}{
		{slides.ID, "material", ds, 3, "파일 이름"},
		{byTopic.ID, "material", ds, 4, "주제"},
		{byCode.ID, "material", ds, 0, "학수번호"},
		{recording.ID, "transcript", ds, 3, "10:30"},
		{syllabus.ID, "syllabus", os, 0, "운영체제"},
		{unknown.ID, "material", 0, 0, "단서 없음"},
	} {
		v := item(t, in, c.id)
		if v.Kind != c.kind || v.CourseID != c.course || v.Week != c.week || !strings.Contains(v.Reason, c.reasonPart) {
			t.Errorf("%s: %s course %d week %d (%s), want %s course %d week %d with %q", v.Name, v.Kind, v.CourseID, v.Week, v.Reason, c.kind, c.course, c.week, c.reasonPart)
		}
	}
	// The least sure first: the file with no course at all leads.
	if in.Items[0].ID != unknown.ID || in.Items[0].Confidence != 0 {
		t.Errorf("first row: %+v", in.Items[0])
	}
	for i := 1; i < len(in.Items); i++ {
		if in.Items[i].Confidence < in.Items[i-1].Confidence {
			t.Errorf("rows out of order at %d: %+v", i, in.Items)
		}
	}
	// The transcript goes with the slides of its week, waiting beside it.
	if v := item(t, in, recording.ID); len(v.PairItemIDs) != 1 || v.PairItemIDs[0] != slides.ID || len(v.MaterialIDs) != 0 {
		t.Errorf("transcript pair: %+v", v)
	}
	// The syllabus lends 운영체제 its week table before it is read.
	for _, c := range in.Courses {
		if c.ID == os && (!c.FromSyllabus || len(c.Weeks) != 5 || c.Weeks[2].Topic != "CPU 스케줄링") {
			t.Errorf("운영체제 weeks from the waiting syllabus: %+v", c)
		}
	}
	// Nothing is in a course yet.
	if h := alice.contents(ds); len(h.MaterialList) != 0 {
		t.Fatalf("a course has materials before applying: %+v", h.MaterialList)
	}

	// A material of 운영체제 now goes into the syllabus's weeks.
	sched := alice.dropped("운영체제 3주차 스케줄링.pdf", pdftest.Text("CPU 스케줄링", "FCFS, SJF, 라운드 로빈을 차례로 비교한다."))
	if v := item(t, alice.inbox(), sched.ID); v.CourseID != os || v.Week != 3 {
		t.Errorf("운영체제 slides: %+v", v)
	}

	// Apply all but the syllabus (no key) and the unknown one.
	res := expect[struct {
		Results []study.InboxResult `json:"results"`
	}](t, alice.do(http.MethodPost, "/api/inbox/apply", map[string]any{"ids": []int64{recording.ID, slides.ID, byTopic.ID, byCode.ID, unknown.ID, syllabus.ID}, "provider": "", "today": "2026-03-20"}), http.StatusOK).Results
	codes := map[int64]string{}
	for _, r := range res {
		codes[r.ID] = r.Code
	}
	if codes[slides.ID] != "" || codes[byTopic.ID] != "" || codes[byCode.ID] != "" || codes[recording.ID] != "" || codes[unknown.ID] != "course_needed" || codes[syllabus.ID] != "unknown_provider" {
		t.Fatalf("apply results: %+v", res)
	}
	h := alice.contents(ds)
	if len(h.MaterialList) != 3 || len(h.Transcripts) != 1 {
		t.Fatalf("자료구조 after applying: %+v / %+v", h.MaterialList, h.Transcripts)
	}
	idOf := map[string]int64{}
	for _, m := range h.MaterialList {
		idOf[m.Name] = m.ID
	}
	weekOf := map[int64]int{}
	for _, w := range h.Weeks {
		for _, id := range w.MaterialIDs {
			weekOf[id] = w.Week
		}
	}
	if weekOf[idOf["자료구조_3주차.pdf"]] != 3 || weekOf[idOf["lecture.pdf"]] != 4 || weekOf[idOf["notes.pdf"]] != 0 {
		t.Errorf("weeks of the materials: %+v", h.Weeks)
	}
	if tr := h.Transcripts[0]; len(tr.Materials) != 1 || tr.Materials[0].ID != idOf["자료구조_3주차.pdf"] {
		t.Errorf("the transcript went with materials %+v", tr.Materials)
	}
	// The placing of the transcript is the student's to start.
	for _, j := range h.Jobs {
		t.Errorf("a job started by applying: %+v", j)
	}
	left := alice.inbox()
	if len(left.Items) != 3 {
		t.Errorf("left waiting: %+v", left.Items)
	}
	// A file applied is no longer waiting, and dropping it again is skipped.
	refused(t, "an applied file again", alice.drop("again.pdf", dsSlides("3주차", "스택과 큐: push와 pop"), 0, ""), http.StatusConflict, "duplicate")
	refused(t, "an applied transcript again", alice.drop("again.srt", transcriptFile(t, "class.srt"), 0, ""), http.StatusConflict, "duplicate")
}

// Without a key nothing is sent anywhere: what the rules could not place
// stays unknown for the student to choose, and their choice is applied.
func TestInboxWithoutAKeyLeavesTheUnknownToTheStudent(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	ds, _ := twoCourses(t, alice)
	unknown := alice.dropped("slides.pdf", pdftest.Text("Introduction", "Some lecture about nothing in particular"))
	refused(t, "sorting without a key", alice.do(http.MethodPost, "/api/inbox/sort", map[string]string{"provider": "deepseek"}), http.StatusConflict, "key_missing")
	if v := item(t, alice.inbox(), unknown.ID); v.CourseID != 0 || v.Week != 0 {
		t.Fatalf("unknown upload: %+v", v)
	}
	refused(t, "a week out of range", alice.do(http.MethodPut, fmt.Sprintf("/api/inbox/%d/choice", unknown.ID), study.InboxChoice{CourseID: ds, Week: 31}), http.StatusBadRequest, "invalid_choice")
	refused(t, "a transcript of a PDF", alice.do(http.MethodPut, fmt.Sprintf("/api/inbox/%d/choice", unknown.ID), study.InboxChoice{Kind: "transcript", Week: -1}), http.StatusBadRequest, "invalid_choice")
	in := expect[inboxView](t, alice.do(http.MethodPut, fmt.Sprintf("/api/inbox/%d/choice", unknown.ID), study.InboxChoice{CourseID: ds, Week: 2}), http.StatusOK)
	if v := item(t, in, unknown.ID); v.CourseID != ds || v.CourseBy != "user" || v.Week != 2 || v.WeekBy != "user" || v.Confidence != 1 || v.Reason != "직접 고름" {
		t.Fatalf("after choosing: %+v", v)
	}
	expect[any](t, alice.do(http.MethodPost, "/api/inbox/apply", map[string]any{"ids": []int64{unknown.ID}, "provider": "", "today": "2026-03-20"}), http.StatusOK)
	h := alice.contents(ds)
	if len(h.MaterialList) != 1 || h.Weeks[1].MaterialIDs[0] != h.MaterialList[0].ID {
		t.Fatalf("after applying: %+v %+v", h.MaterialList, h.Weeks)
	}
	if len(alice.inbox().Items) != 0 {
		t.Error("the applied upload still waits")
	}
}

// sorter plays the model sorting uploads: every file it is asked about goes
// to course in week 2.
type sorter struct {
	mu     sync.Mutex
	course int64
	tasks  []string
}

func (m *sorter) provider(string, string) (llm.Provider, error) {
	return fake.Func(func(ctx context.Context, req llm.Request) (*llm.Response, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		task := req.Messages[0].Text
		m.tasks = append(m.tasks, task)
		var in struct {
			Files []struct {
				File int `json:"file"`
			} `json:"files"`
		}
		if err := json.Unmarshal([]byte(task), &in); err != nil {
			return nil, err
		}
		var out []map[string]any
		for _, f := range in.Files {
			out = append(out, map[string]any{"file": f.File, "course_id": m.course, "week": 2, "confidence": "medium", "reason": "배열 이야기"})
		}
		return fake.Reply("", fake.Call("s", agent.SubmitTool, map[string]any{"files": out})), nil
	}), nil
}

// With a key, only what the rules left open goes to the model, in one job the
// student starts, and its answer is a suggestion on the screen.
func TestInboxAsksTheModelOnlyAboutTheRest(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	ds, _ := twoCourses(t, alice)
	model := &sorter{course: ds}
	e.svc.NewProvider = model.provider
	alice.key("deepseek", testKey("alice"))
	known := alice.dropped("자료구조_3주차.pdf", dsSlides("3주차", "스택과 큐"))
	unknown := alice.dropped("handout.pdf", pdftest.Text("Linked lists", "Each node points to the next one"))
	job := expect[jobView](t, alice.do(http.MethodPost, "/api/inbox/sort", map[string]string{"provider": "deepseek"}), http.StatusCreated)
	if done := alice.await(job.ID); done.Status != "done" {
		t.Fatalf("sorting job: %+v", done)
	}
	if len(model.tasks) != 1 || !strings.Contains(model.tasks[0], "handout.pdf") || strings.Contains(model.tasks[0], "자료구조_3주차.pdf") || !strings.Contains(model.tasks[0], "배열과 연결 리스트") {
		t.Fatalf("the model was asked: %v", model.tasks)
	}
	in := alice.inbox()
	if v := item(t, in, unknown.ID); v.CourseID != ds || v.CourseBy != "model" || v.Week != 2 || v.WeekBy != "model" || !strings.Contains(v.Reason, "AI: 배열 이야기") {
		t.Errorf("model's suggestion: %+v", v)
	}
	if v := item(t, in, known.ID); v.CourseBy != "rule" || v.Week != 3 {
		t.Errorf("the rules' guess changed: %+v", v)
	}
	if in.Job == nil || in.Job.Kind != "inbox_sort" {
		t.Errorf("inbox job: %+v", in.Job)
	}
	refused(t, "nothing left to sort", alice.do(http.MethodPost, "/api/inbox/sort", map[string]string{"provider": "deepseek"}), http.StatusConflict, "nothing_to_sort")
}

// A syllabus dropped in is read in its course the ordinary way once applied
// with a key; dropping a file on a course takes that course as chosen.
func TestInboxSyllabusAndDroppedOnACourse(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	_, os := twoCourses(t, alice)
	alice.key("deepseek", testKey("alice"))
	syllabus := alice.dropped("운영체제 강의계획서.txt", []byte(osSyllabus))
	onCourse := expect[study.InboxUpload](t, alice.drop("week.pdf", pdftest.Text("Something", "With no course name at all"), os, "2026-03-10T09:30"), http.StatusCreated)
	in := alice.inbox()
	if v := item(t, in, onCourse.ID); v.CourseID != os || v.CourseBy != "user" {
		t.Errorf("dropped on a course: %+v", v)
	}
	res := expect[struct {
		Results []study.InboxResult `json:"results"`
	}](t, alice.do(http.MethodPost, "/api/inbox/apply", map[string]any{"ids": []int64{syllabus.ID}, "provider": "deepseek", "today": "2026-03-01"}), http.StatusOK).Results
	if len(res) != 1 || !res[0].OK || res[0].JobID == 0 || res[0].CourseID != os {
		t.Fatalf("syllabus applied: %+v", res)
	}
	job := alice.await(res[0].JobID)
	if job.Kind != "syllabus" || job.CourseID != os {
		t.Errorf("reading job: %+v", job)
	}
}

// Sound and office files are refused with what to upload instead.
func TestInboxRefusesRecordingsAndOfficeFiles(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	refused(t, "an mp3 by name", alice.drop("수업.mp3", []byte("ID3 not really"), 0, ""), http.StatusUnsupportedMediaType, "audio_not_supported")
	refused(t, "an m4a by content", alice.drop("수업", append([]byte("\x00\x00\x00\x20ftypM4A "), make([]byte, 64)...), 0, ""), http.StatusUnsupportedMediaType, "audio_not_supported")
	refused(t, "a ppt by name", alice.drop("slides.ppt", []byte("\xD0\xCF\x11\xE0 not really"), 0, ""), http.StatusUnsupportedMediaType, "ppt_old")
	refused(t, "a docx by name", alice.drop("report.docx", []byte("PK\x03\x04rest"), 0, ""), http.StatusUnsupportedMediaType, "office_file")
	refused(t, "a renamed docx", alice.drop("slides.pdf", officeZip(t), 0, ""), http.StatusUnsupportedMediaType, "office_file")
	if files := storedFiles(t, e); len(files) != 0 {
		t.Errorf("refused uploads left files: %v", files)
	}
}

// Another account's waiting uploads cannot be seen, chosen for, applied or
// discarded, and its courses cannot be chosen.
func TestIsolationInbox(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@example.com"), e.signIn("bob@example.com")
	ds, _ := twoCourses(t, alice)
	bobCourse := bob.course("Bob's course")
	up := alice.dropped("자료구조_3주차.pdf", dsSlides("3주차", "스택과 큐"))
	if len(bob.inbox().Items) != 0 {
		t.Fatal("bob sees alice's uploads")
	}
	refused(t, "bob chooses", bob.do(http.MethodPut, fmt.Sprintf("/api/inbox/%d/choice", up.ID), study.InboxChoice{Week: -1}), http.StatusNotFound, "not_found")
	refused(t, "bob discards", bob.do(http.MethodDelete, fmt.Sprintf("/api/inbox/%d", up.ID), nil), http.StatusNotFound, "not_found")
	res := expect[struct {
		Results []study.InboxResult `json:"results"`
	}](t, bob.do(http.MethodPost, "/api/inbox/apply", map[string]any{"ids": []int64{up.ID}, "provider": "", "today": "2026-03-01"}), http.StatusOK).Results
	if len(res) != 1 || res[0].OK || res[0].Code != "not_found" {
		t.Errorf("bob applies: %+v", res)
	}
	refused(t, "alice chooses bob's course", alice.do(http.MethodPut, fmt.Sprintf("/api/inbox/%d/choice", up.ID), study.InboxChoice{CourseID: bobCourse, Week: -1}), http.StatusNotFound, "not_found")
	refused(t, "bob drops on alice's course", bob.drop("x.pdf", dsSlides("x", "y"), ds, ""), http.StatusNotFound, "not_found")
	// Bob has the same file: that is not a duplicate of alice's.
	expect[study.InboxUpload](t, bob.drop("same.pdf", dsSlides("3주차", "스택과 큐"), 0, ""), http.StatusCreated)
	anonymous := &client{e: e}
	for _, probe := range []struct{ method, path string }{
		{http.MethodGet, "/api/inbox"},
		{http.MethodPost, "/api/inbox"},
		{http.MethodPut, fmt.Sprintf("/api/inbox/%d/choice", up.ID)},
		{http.MethodDelete, fmt.Sprintf("/api/inbox/%d", up.ID)},
		{http.MethodPost, "/api/inbox/apply"},
		{http.MethodPost, "/api/inbox/sort"},
	} {
		refused(t, probe.method+" "+probe.path, anonymous.do(probe.method, probe.path, nil), http.StatusUnauthorized, "login_required")
	}
	if v := item(t, alice.inbox(), up.ID); v.CourseID != ds || v.Week != 3 {
		t.Errorf("alice's upload changed: %+v", v)
	}
	expect[any](t, alice.do(http.MethodDelete, fmt.Sprintf("/api/inbox/%d", up.ID), nil), http.StatusNoContent)
}
