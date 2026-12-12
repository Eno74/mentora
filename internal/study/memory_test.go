package study

import (
	"slices"
	"strings"
	"testing"

	"harness/internal/study/store"
)

// Over the budget, memories for every course are left out before the
// course's own, and the model is told some are missing.
func TestMemoryBlockKeepsTheCourseFirst(t *testing.T) {
	long := strings.Repeat("가", MaxMemoryText)
	var list []store.Memory
	// Each line is a little longer than the text: as many as fit, nearly to the budget.
	for range memoryPromptChars/MaxMemoryText - 1 {
		list = append(list, store.Memory{CourseID: 3, Kind: "note_rule", Text: long})
	}
	list = append(list, store.Memory{Kind: "other", Text: "every course " + long}, store.Memory{CourseID: 3, Kind: "exam", Text: "not asked for"})

	block := memoryBlock(list, []string{"note_rule", "other"})
	if !strings.HasPrefix(block, "=== memory ===\nThis course:\n- [note rule] 가") || !strings.HasSuffix(block, "(1 more memories are not given here.)\n=== end of memory ===") {
		t.Fatalf("block:\n%s", block)
	}
	if strings.Contains(block, "every course") || strings.Contains(block, "not asked for") {
		t.Fatalf("left in:\n%s", block)
	}
	if got := memoryBlock(list[len(list)-1:], []string{"note_rule"}); got != "" {
		t.Fatalf("no memory of the kinds asked: %q", got)
	}
}

func TestChatRemember(t *testing.T) {
	for _, c := range []struct {
		question, want string
	}{
		{"표준오차가 뭐야? 앞으로 답은 표로 정리해 줘.", "앞으로 답은 표로 정리해 줘."},
		{"이건 기억해 둬: 시험은 서술형이야", "이건 기억해 둬: 시험은 서술형이야"},
		{"항상 영어 용어도 같이 써 주세요!", "항상 영어 용어도 같이 써 주세요!"},
		{"From now on, answer in English.", "From now on, answer in English."},
		{"앞으로 배울 내용은 뭐야?", ""},
		{"항상 이런 식으로 나와?", ""},
		{"왜 줄어들어?", ""},
	} {
		got, ok := chatRemember(c.question)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%q: %q %v, want %q", c.question, got, ok, c.want)
		}
	}
	for text, want := range map[string]string{
		"앞으로 노트에 용어 원어를 병기해 줘": "note_rule",
		"시험은 서술형이라는 걸 기억해 줘":   "exam",
		"앞으로 답은 짧게 해 줘":        "other",
	} {
		if got := memoryKind(text); got != want {
			t.Errorf("%q: %s, want %s", text, got, want)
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
		len([]rune(got[1])) > maxSuggestionText {
		t.Errorf("the long one: %q", got[1])
	}
	if all := offMaterialRemarks(paragraphs, 5); !slices.Contains(all, "교재에 안 나오는 것도 출제합니다.") || len(all) != 3 {
		t.Errorf("without the limit: %q", all)
	}
}
