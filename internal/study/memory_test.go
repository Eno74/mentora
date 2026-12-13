package study

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"harness/internal/study/store"
)

// Over the budget, memories are left out from the end of memoryRank's order
// and the model is told some are missing; the course's own and those for
// every course stay apart.
func TestMemoryBlockKeepsTheCourseFirst(t *testing.T) {
	long := strings.Repeat("가", MaxMemoryText)
	var list []store.Memory
	// Each line is a little longer than the text: as many as fit, nearly to the budget.
	for range memoryPromptChars/MaxMemoryText - 1 {
		list = append(list, store.Memory{CourseID: 3, Kind: "note_rule", Text: long})
	}
	list = append(list, store.Memory{Kind: "other", Text: "every course " + long}, store.Memory{CourseID: 3, Kind: "exam", Text: "not asked for"})

	block := memoryBlock(list, []string{"note_rule", "other"}, "", memoryPromptChars)
	if !strings.HasPrefix(block, "=== memory ===\nThis course:\n- [note rule] 가") || !strings.HasSuffix(block, "(1 more memories are not given here.)\n=== end of memory ===") {
		t.Fatalf("block:\n%s", block)
	}
	if strings.Contains(block, "every course") || strings.Contains(block, "not asked for") {
		t.Fatalf("left in:\n%s", block)
	}
	if got := memoryBlock(list[len(list)-1:], []string{"note_rule"}, "", memoryPromptChars); got != "" {
		t.Fatalf("no memory of the kinds asked: %q", got)
	}
}

// With a small budget, what the focus names comes first among the concepts
// and mistakes, after the course's own rules; a concept that is known comes
// last of all.
func TestMemoryBlockPutsWhatTheQuestionNamesFirst(t *testing.T) {
	list := []store.Memory{
		{ID: 1, CourseID: 3, Kind: "concept", Concept: "가상 함수 (virtual function)", Level: "confused", Text: "오버로딩과 헷갈림", UpdatedAt: 1},
		{ID: 2, CourseID: 3, Kind: "concept", Concept: "포인터", Level: "known", Text: "잘 앎", UpdatedAt: 9},
		{ID: 3, CourseID: 3, Kind: "mistake", Concept: "참조", Text: "참조를 다시 묶으려 함", UpdatedAt: 5},
		{ID: 4, CourseID: 3, Kind: "exam", Text: "기말은 코드 출력", UpdatedAt: 1},
		{ID: 5, Kind: "profile", Text: "컴공 2학년", UpdatedAt: 1},
		{ID: 6, CourseID: 3, Kind: "concept", Concept: "템플릿", Level: "unknown", Text: "처음 봄", UpdatedAt: 7},
	}
	block := memoryBlock(list, memoryKinds, "What does this VIRTUAL FUNCTION call print?", 10_000)
	want := "=== memory ===\nThis course:\n" +
		"- [exam] 기말은 코드 출력\n" +
		"- [concept: 가상 함수 (virtual function) — confused] 오버로딩과 헷갈림\n" +
		"- [concept: 템플릿 — unknown] 처음 봄\n" +
		"- [mistake: 참조] 참조를 다시 묶으려 함\n" +
		"- [concept: 포인터 — known] 잘 앎\n" +
		"Every course:\n- [profile] 컴공 2학년\n=== end of memory ==="
	if block != want {
		t.Fatalf("block:\n%s\nwant\n%s", block, want)
	}
	// Room for three lines: the rule, the concept asked about, the profile.
	small := memoryBlock(list, memoryKinds, "가상 함수가 뭐야", 120)
	if !strings.Contains(small, "가상 함수") || !strings.Contains(small, "컴공 2학년") || strings.Contains(small, "템플릿") ||
		!strings.Contains(small, "(3 more memories are not given here.)") {
		t.Fatalf("small:\n%s", small)
	}
}

func TestMemoryRequest(t *testing.T) {
	for _, c := range []struct {
		question, want string
	}{
		{"표준오차가 뭐야? 앞으로 답은 표로 정리해 줘.", "앞으로 답은 표로 정리해 줘."},
		{"이건 기억해 둬: 시험은 서술형이야", "이건 기억해 둬: 시험은 서술형이야"},
		{"항상 영어 용어도 같이 써 주세요!", "항상 영어 용어도 같이 써 주세요!"},
		{"From now on, answer in English.", "From now on, answer in English."},
		{"아까 표로 정리해 달라고 한 건 잊어 줘", "아까 표로 정리해 달라고 한 건 잊어 줘"},
		{"그건 메모리에서 지워.", "그건 메모리에서 지워."},
		{"Please forget that I am a sophomore.", "Please forget that I am a sophomore."},
		{"앞으로 배울 내용은 뭐야?", ""},
		{"항상 이런 식으로 나와?", ""},
		{"왜 줄어들어?", ""},
	} {
		got, ok := memoryRequest(c.question)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%q: %q %v, want %q", c.question, got, ok, c.want)
		}
	}
}

func TestOffMaterialRemarks(t *testing.T) {
	long := strings.Repeat("그리고 ", 100)
	paragraphs := []string{
		"오늘은 프로세스를 봅니다. 자료에 없는 그림이지만 잘 보세요.",  // not about the exam
		"PCB 구성은 시험에 꼭 나옵니다.",                 // not about the material
		"이건 자료에 없는 내용인데 시험에 낼 거예요. 잘 들어 두세요.", // both
		long + "수업 시간에 말한 것도 시험에 나와요 " + long, // one long stretch without sentences
		"이건 자료에 없는 내용인데 시험에 낼 거예요.",           // said again
		"교재에 안 나오는 것도 출제합니다.",                 // over the limit
	}
	got := offMaterialRemarks(paragraphs, 2)
	if len(got) != 2 || got[0] != "이건 자료에 없는 내용인데 시험에 낼 거예요." {
		t.Fatalf("remarks: %q", got)
	}
	if !strings.HasPrefix(got[1], "… ") || !strings.HasSuffix(got[1], " …") || !strings.Contains(got[1], "수업 시간에 말한 것도 시험에 나와요") ||
		len([]rune(got[1])) > maxRemarkText {
		t.Errorf("the long one: %q", got[1])
	}
	if all := offMaterialRemarks(paragraphs, 5); !slices.Contains(all, "교재에 안 나오는 것도 출제합니다.") || len(all) != 3 {
		t.Errorf("without the limit: %q", all)
	}
}

// What the AI gives is checked before the store sees it: a course's kinds
// stay with the course, an update fills in what it leaves out, a memory it
// was not shown cannot be named, and evidence is only what the task named.
func TestMemoryOpsCheckWhatTheAIGives(t *testing.T) {
	memories := []store.Memory{
		{ID: 10, CourseID: 3, Kind: "concept", Concept: "포인터", Level: "unknown", Text: "모름"},
		{ID: 11, Kind: "style", Text: "표로"},
	}
	chatRef := store.MemoryRef{Kind: "chat", ID: 5, Label: "w6 · 포인터"}
	examRef := store.MemoryRef{Kind: "exam", ID: 8, Label: "2024 기말 3번"}
	refs := map[string]memoryRefFrom{
		"chat:5": {chatRef, store.MemoryFrom{Source: "chat", SessionID: 5, MessageID: 50}},
		"exam:2": {examRef, store.MemoryFrom{Source: "exam"}},
	}
	ops := memoryOps([]memoryChange{
		{Op: "add", Scope: "common", Kind: "mistake", Concept: "참조", Text: "참조를 다시 묶음", Evidence: []string{"exam:2", "chat:99"}},
		{Op: "update", ID: 10, Kind: "concept", Level: "confused", Evidence: []string{" Chat:5 "}},
		{Op: "update", ID: 12, Kind: "other", Text: "not shown"},
		{Op: "delete", ID: 11},
		{Op: "add", Scope: "common", Kind: "profile", Level: "known", Text: "컴공 2학년"},
		{Op: "add", Scope: "common", Kind: "style", Text: "   "},
		{Op: "add", Scope: "course", Kind: "mood", Text: "x"},
		{Op: "rename", ID: 10},
	}, 3, memories, refs, store.MemoryFrom{Source: "chat"})
	var got []string
	for _, op := range ops {
		m := op.Memory
		got = append(got, fmt.Sprintf("%s %d c%d %s %q %q %q %s %d %s/%d/%d", op.Op, op.ID, m.CourseID, m.Kind, m.Concept, m.Level, m.Text, m.Source, len(m.Evidence), op.From.Source, op.From.SessionID, op.From.MessageID))
	}
	want := []string{
		`add 0 c3 mistake "참조" "" "참조를 다시 묶음" exam 1 exam/0/0`,
		`update 10 c3 concept "포인터" "confused" "모름" chat 1 chat/5/50`,
		`delete 11 c0  "" "" ""  0 chat/0/0`,
		`add 0 c0 profile "" "" "컴공 2학년" chat 0 chat/0/0`,
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("ops:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
