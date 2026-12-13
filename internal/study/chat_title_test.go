package study

import (
	"strings"
	"testing"
	"unicode/utf8"

	"harness/internal/study/store"
)

func TestChatTitleCleansTheReply(t *testing.T) {
	for _, c := range []struct{ reply, want string }{
		{"표준오차가 줄어드는 이유", "표준오차가 줄어드는 이유"},
		{"\"표준오차가 줄어드는 이유\".", "표준오차가 줄어드는 이유"},
		{"“컴파일 에러 원인”", "컴파일 에러 원인"},
		{"'포인터와 배열'。", "포인터와 배열"},
		{"「재귀 함수 디버깅」", "재귀 함수 디버깅"},
		{"제목: 극한의 정의", "극한의 정의"},
		{"Title: 극한의 정의", "극한의 정의"},
		{"## **극한의 정의**", "극한의 정의"},
		{"\n\n  극한의   정의  \n두 번째 줄", "극한의 정의"},
		// A model thinking aloud first (claude-haiku-5-5 did).
		{"경극한 vs 좌극한 — the title needs to be Korean, 2–6 words, ≤20 characters. \"함수의 좌극한\" is 7 characters.\n\n함수의 좌극한", "함수의 좌극한"},
		{"다음은 제목입니다:\n극한의 정의", "극한의 정의"},
		{"극한의 정의?!", "극한의 정의"},
		{"극한의 정의…", "극한의 정의"},
		{"📘 극한의 정의", "극한의 정의"},
		{"A* 탐색과 max_len 변수", "A* 탐색과 max_len 변수"},
		{"C++ 템플릿 특수화", "C++ 템플릿 특수화"},
		// Over 20 characters: cut at a space.
		{"표준오차와 표본크기의 관계와 신뢰구간 해석", "표준오차와 표본크기의 관계와 신뢰구간"},
		{"표준오차와 표본크기의 관계와 신뢰구간의 해석", "표준오차와 표본크기의 관계와"},
		// No space late enough: cut at 20.
		{"가나다라마바사아자차카타파하가나다라마바사아", "가나다라마바사아자차카타파하가나다라마바"},
	} {
		got, ok := chatTitle(c.reply)
		if !ok || got != c.want {
			t.Errorf("chatTitle(%q) = %q, %v; want %q", c.reply, got, ok, c.want)
		}
		if utf8.RuneCountInString(got) > maxChatTitleRunes {
			t.Errorf("chatTitle(%q) is %d characters", c.reply, utf8.RuneCountInString(got))
		}
	}
	for _, reply := range []string{"", "  \n ", "\"\"", "…", "**", strings.Repeat("이 대화는 표준오차에 관한 설명입니다 ", 3)} {
		if got, ok := chatTitle(reply); ok {
			t.Errorf("chatTitle(%q) = %q; want no title", reply, got)
		}
	}
}

func TestTitlePromptCutsWhatItGives(t *testing.T) {
	q := store.ChatMessage{Role: "user", Text: strings.Repeat("가", titleQuestion+50), Attachments: []store.ChatAttachment{
		{Kind: "text", Source: "pdf", Page: 2, Text: strings.Repeat("나", titleQuote+50)},
		{Kind: "image", Source: "pdf", Page: 3},
	}}
	a := store.ChatMessage{Role: "assistant", Text: strings.Repeat("다", titleAnswer+50)}
	p := titlePrompt(q, a)
	for r, n := range map[string]int{"가": titleQuestion, "나": titleQuote, "다": titleAnswer} {
		if got := strings.Count(p, r); got != n {
			t.Errorf("%d of %q given, want %d", got, r, n)
		}
	}
	if !strings.Contains(p, "[a picture cut out of the material]") {
		t.Errorf("the picture is not named:\n%s", p)
	}
}
