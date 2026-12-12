package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"harness/internal/agent"
	"harness/internal/extract/pdftest"
	"harness/internal/llm"
	"harness/internal/llm/fake"
	"harness/internal/study"
	"harness/internal/study/store"
)

// longNotes is one lecture PDF for weeks 2 to 4 of 자료구조: arrays, then
// stacks and queues, then trees.
func longNotes() []byte {
	return pdftest.Text(
		"배열\n배열은 같은 자료형의 원소를 연속된 메모리에 저장한다 인덱스로 접근",
		"연결 리스트\n노드마다 다음 노드를 가리키는 포인터를 둔다 삽입과 삭제가 빠르다",
		"배열과 리스트 비교\n임의 접근은 배열이 빠르고 중간 삽입은 연결 리스트가 빠르다",
		"스택\n스택은 나중에 넣은 것을 먼저 꺼내는 후입선출 구조 push pop",
		"스택 응용\n괄호 짝 맞추기와 후위 표기식 계산에 스택을 쓴다",
		"큐\n큐는 먼저 넣은 것을 먼저 꺼내는 선입선출 구조 enqueue dequeue",
		"원형 큐\n배열로 만든 원형 큐는 front rear 인덱스를 나머지 연산으로 돌린다",
		"트리\n트리는 루트에서 시작하는 계층 구조 부모 자식 노드",
		"이진 트리\n자식이 최대 둘인 트리 전위 중위 후위 순회",
		"이진 탐색 트리\n왼쪽은 작고 오른쪽은 큰 키 찾기와 넣기",
		"균형\n한쪽으로 치우친 트리는 찾기가 느려진다 회전으로 균형을 잡는다",
		"정리\n트리 순회와 탐색 복습 문제",
	)
}

// classOf is a plain-text transcript of a class that said these lines.
func classOf(lines ...string) []byte {
	return []byte(strings.Join(lines, "\n\n") + "\n")
}

func rangesOf(p study.Progress, material int64) string {
	out := ""
	for _, m := range p.Materials {
		if m.ID != material {
			continue
		}
		for _, r := range m.Ranges {
			out += fmt.Sprintf("%d:%d-%d %s; ", r.Week, r.From, r.To, r.Basis)
		}
	}
	return out
}

// A lecture PDF that runs over several weeks gets the pages each week's class
// went through: from the class transcripts, then the topics of the weeks
// after; what the student sets by hand stays, and the planner follows it.
func TestWeekPagesFollowTheClasses(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	ds, _ := twoCourses(t, alice)
	notes := alice.pdf(ds, "강의노트 나머지 전체.pdf", longNotes())
	two := 2
	expect[materialView](t, alice.do(http.MethodPatch, fmt.Sprintf("/api/materials/%d", notes), study.MaterialEdit{Week: &two}), http.StatusOK)

	progressOf := func() study.Progress {
		return expect[study.Progress](t, alice.do(http.MethodGet, fmt.Sprintf("/api/courses/%d/progress", ds), nil), http.StatusOK)
	}
	// One week known only: the PDF is whole in week 2.
	if got := rangesOf(progressOf(), notes); got != "" {
		t.Fatalf("before any transcript: %s", got)
	}

	// Tuesday 10 March is week 2, Tuesday 17 March week 3.
	alice.uploadTranscript(notes, "자료구조_0310.txt", classOf(
		"오늘은 배열부터 봅니다 배열은 같은 자료형의 원소를 연속된 메모리에 저장하고 인덱스로 접근해요",
		"연결 리스트는 노드마다 다음 노드를 가리키는 포인터를 둡니다 그래서 삽입과 삭제가 빠르죠",
		"배열과 리스트를 비교하면 임의 접근은 배열이 빠르고 중간 삽입은 연결 리스트가 빠릅니다",
	))
	alice.uploadTranscript(notes, "자료구조_0317.txt", classOf(
		"스택은 나중에 넣은 것을 먼저 꺼내는 후입선출 구조예요 push pop 두 연산",
		"스택 응용으로 괄호 짝 맞추기와 후위 표기식 계산을 봅니다",
		"큐는 먼저 넣은 것을 먼저 꺼내는 선입선출 구조 enqueue dequeue",
		"원형 큐는 배열로 만들고 front rear 인덱스를 나머지 연산으로 돌립니다",
	))
	p := progressOf()
	if got, want := rangesOf(p, notes), "2:1-3 transcript; 3:4-7 transcript; 4:8-12 topic; "; got != want {
		t.Fatalf("from the transcripts: got %s, want %s", got, want)
	}
	for _, tr := range p.Transcripts {
		if tr.Status != "used" || (tr.Week != 2 && tr.Week != 3) {
			t.Errorf("transcript %+v", tr)
		}
	}
	for _, m := range p.Materials {
		for _, r := range m.Ranges {
			if r.Week == 3 && r.Reason != "3주차 녹취 기준" {
				t.Errorf("reason of week 3: %q", r.Reason)
			}
		}
	}

	// The student says week 3 went on to page 9: week 4 follows.
	p = expect[study.Progress](t, alice.do(http.MethodPut, fmt.Sprintf("/api/materials/%d/weeks/3", notes), map[string]int{"from": 4, "to": 9}), http.StatusOK)
	if got, want := rangesOf(p, notes), "2:1-3 transcript; 3:4-9 user; 4:10-12 even; "; got != want {
		t.Fatalf("after setting week 3: got %s, want %s", got, want)
	}
	// Worked out again (a new transcript, the LMS): what was set by hand stays.
	p = expect[study.Progress](t, alice.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/progress/redo", ds), nil), http.StatusOK)
	if got := rangesOf(p, notes); !strings.Contains(got, "3:4-9 user") {
		t.Errorf("redo lost the hand-set week: %s", got)
	}
	refused(t, "pages past the end", alice.do(http.MethodPut, fmt.Sprintf("/api/materials/%d/weeks/3", notes), map[string]int{"from": 4, "to": 13}), http.StatusBadRequest, "invalid_pages")
	refused(t, "a week the table lacks", alice.do(http.MethodPut, fmt.Sprintf("/api/materials/%d/weeks/9", notes), map[string]int{"from": 1, "to": 2}), http.StatusNotFound, "not_found")

	// The course's home shows each week its pages.
	home := expect[struct {
		WeekPages []store.WeekPages `json:"week_pages"`
	}](t, alice.do(http.MethodGet, fmt.Sprintf("/api/courses/%d", ds), nil), http.StatusOK)
	if len(home.WeekPages) != 3 || home.WeekPages[1].By != "user" {
		t.Errorf("home: %+v", home.WeekPages)
	}

	// The planner studies week by week, by those pages.
	expect[any](t, alice.do(http.MethodPut, fmt.Sprintf("/api/courses/%d/info", ds), store.Syllabus{
		CourseInfo: store.CourseInfo{Importance: store.DefaultImportance, Code: "CSE2010-01", Grading: []store.Grade{},
			Meetings: []store.Meeting{{Weekday: 2, Start: "10:30", End: "11:45"}}},
		Weeks: []store.Week{
			{Week: 1, Date: "2026-03-03", Topic: "강의 소개와 복잡도"},
			{Week: 2, Date: "2026-03-10", Topic: "배열과 연결 리스트", MaterialIDs: []int64{notes}},
			{Week: 3, Date: "2026-03-17", Topic: "스택과 큐"},
			{Week: 4, Date: "2026-03-24", Topic: "트리와 이진 탐색 트리"},
		},
		Events: []store.Event{{Kind: "exam", Title: "중간고사", Date: "2026-04-21", ScopeFrom: 2, ScopeTo: 4}},
	}), http.StatusNoContent)
	plan := expect[study.PlanProposal](t, alice.do(http.MethodPost, "/api/planner/propose", map[string]any{"today": "2026-04-01", "now": 600}), http.StatusOK)
	minutes := func(title string) int {
		n := 0
		for _, item := range plan.Items {
			if strings.Contains(item.Title, title) {
				n += item.End - item.Start
			}
		}
		return n
	}
	// Week 3 went through 6 pages, week 4 through 3: twice the time.
	week3, week4 := minutes("3주차 · 스택과 큐 · 강의노트 나머지 전체 p.4–9"), minutes("4주차 · 트리와 이진 탐색 트리 · 강의노트 나머지 전체 p.10–12")
	if week3 == 0 || week4 == 0 || week3 <= week4 {
		t.Errorf("plan by pages: week 3 %d minutes, week 4 %d: %+v", week3, week4, plan.Items)
	}

	// Kept whole: no pages; back to the clues: the pages come back.
	p = expect[study.Progress](t, alice.do(http.MethodPut, fmt.Sprintf("/api/materials/%d/split", notes), map[string]int{"until": -1}), http.StatusOK)
	if got := rangesOf(p, notes); got != "" {
		t.Errorf("kept whole: %s", got)
	}
	p = expect[study.Progress](t, alice.do(http.MethodPut, fmt.Sprintf("/api/materials/%d/split", notes), map[string]int{"until": 0}), http.StatusOK)
	if got := rangesOf(p, notes); !strings.HasPrefix(got, "2:1-3 transcript; 3:4-7 transcript;") {
		t.Errorf("back to the clues: %s", got)
	}

	bob := e.signIn("bob@example.com")
	refused(t, "bob reads", bob.do(http.MethodGet, fmt.Sprintf("/api/courses/%d/progress", ds), nil), http.StatusNotFound, "not_found")
	refused(t, "bob sets", bob.do(http.MethodPut, fmt.Sprintf("/api/materials/%d/weeks/3", notes), map[string]int{"from": 1, "to": 2}), http.StatusNotFound, "not_found")
	refused(t, "bob splits", bob.do(http.MethodPut, fmt.Sprintf("/api/materials/%d/split", notes), map[string]int{"until": -1}), http.StatusNotFound, "not_found")
	refused(t, "bob places", bob.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/transcripts/place", ds), map[string]string{"provider": "deepseek"}), http.StatusNotFound, "not_found")
}

// Transcripts uploaded together are placed by the model one after another:
// at most one is being placed at a time, the others wait their turn, and all
// end placed.
func TestTranscriptsArePlacedOneAfterAnother(t *testing.T) {
	model := &placer{}
	e := newEnv(t, func(o *options) { o.provider = model.provider })
	alice := e.signIn("alice@example.com")
	course := alice.course("Operating Systems")
	material := alice.pdf(course, "week1.pdf", osSlides())
	for _, name := range []string{"class.srt", "class.vtt", "class.txt"} {
		alice.uploadTranscript(material, name, transcriptFile(t, name))
	}
	refused(t, "no key", alice.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/transcripts/place", course), map[string]string{"provider": "anthropic"}), http.StatusConflict, "key_missing")
	alice.key("anthropic", testKey("alice"))
	got := expect[map[string]int](t, alice.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/transcripts/place", course), map[string]string{"provider": "anthropic"}), http.StatusOK)
	if got["waiting"] != 3 {
		t.Fatalf("waiting: %v", got)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		busy, done := 0, 0
		for _, v := range alice.contents(course).Transcripts {
			switch v.Status {
			case "queued", "running":
				busy++
			case "done":
				done++
			case "waiting":
			default:
				t.Fatalf("transcript %s: %s", v.Name, v.Status)
			}
		}
		if busy > 1 {
			t.Fatalf("%d transcripts placed at once", busy)
		}
		if done == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d placed", done)
		}
		time.Sleep(5 * time.Millisecond)
	}
	for _, v := range alice.contents(course).Transcripts {
		if v.Pending != 0 {
			t.Errorf("%s: %d paragraphs left", v.Name, v.Pending)
		}
	}
}

// Split by hand over weeks without transcripts, the pages are an even
// estimate until the student asks the model, whose first pages then count.
func TestAskTheModelWhereWeeksStart(t *testing.T) {
	var asked string
	model := func(string, string) (llm.Provider, error) {
		return fake.Func(func(ctx context.Context, req llm.Request) (*llm.Response, error) {
			asked = req.Messages[0].Text
			return fake.Reply("", fake.Call("s", agent.SubmitTool, map[string]any{"weeks": []map[string]any{
				{"week": 3, "first_page": 4, "reason": "스택 시작"},
				{"week": 4, "first_page": 8, "reason": "트리 시작"},
				{"week": 9, "first_page": 2, "reason": "없는 주"},
			}})), nil
		}), nil
	}
	e := newEnv(t, func(o *options) { o.provider = model })
	alice := e.signIn("alice@example.com")
	ds, _ := twoCourses(t, alice)
	notes := alice.pdf(ds, "notes.pdf", longNotes())
	two := 2
	expect[materialView](t, alice.do(http.MethodPatch, fmt.Sprintf("/api/materials/%d", notes), study.MaterialEdit{Week: &two}), http.StatusOK)
	p := expect[study.Progress](t, alice.do(http.MethodPut, fmt.Sprintf("/api/materials/%d/split", notes), map[string]int{"until": 4}), http.StatusOK)
	if got := rangesOf(p, notes); !strings.HasPrefix(got, "2:1-") || !strings.Contains(got, "4:") {
		t.Fatalf("split until week 4: %s", got)
	}
	alice.key("anthropic", testKey("alice"))
	p = expect[study.Progress](t, alice.do(http.MethodPost, fmt.Sprintf("/api/materials/%d/weeks/ask", notes), map[string]string{"provider": "anthropic"}), http.StatusOK)
	if got, want := rangesOf(p, notes), "2:1-3 topic; 3:4-7 model; 4:8-12 model; "; got != want {
		t.Errorf("after asking: got %s, want %s", got, want)
	}
	if !strings.Contains(asked, "스택과 큐") || !strings.Contains(asked, "이진 탐색 트리") {
		t.Errorf("the model was not shown the topics and pages:\n%s", asked)
	}
}
