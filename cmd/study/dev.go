//go:build dev

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"harness/internal/agent"
	"harness/internal/everytime"
	"harness/internal/llm"
	"harness/internal/llm/fake"
	"harness/internal/llm/providers"
	"harness/internal/lms"
	"harness/internal/study"
	"harness/internal/study/web"
)

// This file exists only in a build made with -tags dev (see also
// internal/study/web/dev.go). It adds a provider that needs no key and no
// network, so the whole flow can be driven on a developer's machine.

// checkBuild keeps a dev build on the loopback interface. Google sign-in is
// optional here; the test login replaces it.
func checkBuild(addr string, _ web.Google) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("STUDY_ADDR: %w", err)
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return errors.New("a dev build listens on loopback only; set STUDY_ADDR to 127.0.0.1:<port>")
	}
	log.Print("DEV BUILD: the fake provider is enabled. Never deploy this binary.")
	return nil
}

func providerSet() ([]providers.Info, func(name, apiKey string) (llm.Provider, error)) {
	// The fake "reads" pictures: it counts them, so the chat's picture questions can be tried.
	list := append(providers.List(), providers.Info{Name: "fake", Label: "Fake (dev build)", DefaultModel: "fake-1"}.WithImages("fake-1"))
	return list, func(name, apiKey string) (llm.Provider, error) {
		if name == "fake" {
			return fakeProvider(apiKey), nil
		}
		return providers.New(name, apiKey, nil)
	}
}

// fakeProvider plays a model that follows the summary instructions literally:
// list, read, submit. Its notes are lines copied from what it read, so what the
// page shows comes through the real tools and the real queue. The key picks a
// behaviour: one containing "invalid" is rejected, "ratelimit" is throttled,
// "slow" takes a few seconds per call.
func fakeProvider(key string) llm.Provider {
	return devStreamer{fake.Func(func(ctx context.Context, req llm.Request) (*llm.Response, error) {
		switch {
		case strings.Contains(key, "invalid"):
			return nil, &llm.Error{Provider: "fake", Kind: llm.KindAuth, Status: 401, Code: "authentication_error"}
		case strings.Contains(key, "ratelimit"):
			return nil, &llm.Error{Provider: "fake", Kind: llm.KindRateLimit, Status: 429, Code: "rate_limit_error"}
		case strings.Contains(key, "slow"):
			select {
			case <-time.After(4 * time.Second):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if len(req.Tools) == 0 && strings.HasPrefix(req.System, "You are Mentora") {
			return chatAnswer(req), nil
		}
		if len(req.Tools) == 1 && strings.Contains(string(req.Tools[0].Schema), `"weeks"`) {
			return fake.Reply("", fake.Call("submit", agent.SubmitTool, syllabusFrom(req.Messages[0].Text))), nil
		}
		if len(req.Tools) == 1 && strings.Contains(string(req.Tools[0].Schema), `"explain"`) {
			return lectureNote(req.Messages[0].Text), nil
		}
		if len(req.Tools) == 1 && strings.Contains(string(req.Tools[0].Schema), `"bridge"`) {
			return lectureStory(req.Messages[0].Text), nil
		}
		if len(req.Tools) == 1 && strings.Contains(string(req.Tools[0].Schema), `"material_ids"`) {
			return notesOfClass(req.Messages[0].Text)
		}
		if len(req.Tools) == 1 && strings.Contains(string(req.Tools[0].Schema), `"placed"`) {
			return placeParagraphs(req.Messages[0].Text), nil
		}
		if len(req.Tools) == 1 && strings.Contains(string(req.Tools[0].Schema), `"confidence"`) {
			return sortFiles(req.Messages[0].Text)
		}
		if len(req.Tools) == 1 && strings.Contains(string(req.Tools[0].Schema), `"from_line"`) {
			return pastQuestions(req.Messages[0].Text), nil
		}
		if len(req.Tools) == 1 && strings.Contains(string(req.Tools[0].Schema), `"similar"`) {
			return predictQuestions(req.Messages[0].Text), nil
		}
		if len(req.Tools) == 1 && strings.Contains(string(req.Tools[0].Schema), `"decision"`) {
			return pastAppeal(req.Messages[0].Text), nil
		}
		if len(req.Tools) == 1 && strings.Contains(string(req.Tools[0].Schema), `"model_answer"`) {
			return pastMark(req.Messages[0].Text), nil
		}
		if len(req.Tools) == 1 && strings.Contains(string(req.Tools[0].Schema), `"changes"`) {
			return fake.Reply("", fake.Call("submit", agent.SubmitTool, map[string]any{"changes": devMemory(req.Messages[0].Text)})), nil
		}
		if len(req.Tools) == 1 {
			// Only the submit tool is offered: this is a merge call.
			return submit("합친 노트", mergedNotes(req.Messages[0].Text)), nil
		}
		last := req.Messages[len(req.Messages)-1]
		if len(last.ToolResults) == 0 {
			return fake.Reply("", fake.Call("list", "list_materials", struct{}{})), nil
		}
		asked := req.Messages[len(req.Messages)-2].ToolCalls[0].Name
		text := last.ToolResults[0].Content
		if asked == "list_materials" {
			var listing struct {
				Materials []struct {
					ID int64 `json:"id"`
				} `json:"materials"`
			}
			if err := json.Unmarshal([]byte(text), &listing); err != nil {
				return nil, fmt.Errorf("fake: listing: %w", err)
			}
			ids := make([]int64, len(listing.Materials))
			for i, m := range listing.Materials {
				ids[i] = m.ID
			}
			return fake.Reply("", fake.Call("read", "read_materials", map[string]any{"ids": ids})), nil
		}
		title, notes := notesFrom(text)
		return submit(title, notes), nil
	}), key}
}

var (
	devAsked      = regexp.MustCompile(`(?s)\(chat:(\d+)\), the student just asked:\n<<<\n(.*?)\n>>>`)
	devMemoryLine = regexp.MustCompile(`(?m)^#(\d+) \[[^\]]*\] (.*?)(?: \((?:locked|off)(?:, off)?\))?$`)
	devStudent    = regexp.MustCompile(`(?m)^student \(on page \d+\): (.*)$`)
	devChat       = regexp.MustCompile(`(?m)^=== conversation chat:(\d+):`)
	devAttempt    = regexp.MustCompile(`(?m)^=== past exam answer exam:(\d+): (.*?) \(([a-z_]+)(?:; topic (.*?))?\) ===$`)
	devMarked     = regexp.MustCompile(`(?m)^marked .*?: (correct|partial|wrong),`)
)

// devMemory keeps the memory as a careless model would, from the words of
// the task: a request to remember becomes a style memory and one to forget
// deletes the last memory that is not locked; a student who says they do not
// get something makes a confused concept of the first word they asked
// about; a wrong past exam answer a mistake about its topic, a right one a
// known concept.
func devMemory(task string) []map[string]any {
	change := func(op string, id int64, scope, kind, concept, level, text string, evidence ...string) map[string]any {
		return map[string]any{"op": op, "id": id, "scope": scope, "kind": kind, "concept": concept, "level": level, "text": text, "evidence": append([]string{}, evidence...)}
	}
	if m := devAsked.FindStringSubmatch(task); m != nil {
		ref := "chat:" + m[1]
		if strings.Contains(m[2], "잊어") || strings.Contains(strings.ToLower(m[2]), "forget") {
			var last int64
			for _, line := range devMemoryLine.FindAllStringSubmatch(task, -1) {
				if !strings.Contains(line[0], "locked") {
					last, _ = strconv.ParseInt(line[1], 10, 64)
				}
			}
			if last == 0 {
				return []map[string]any{}
			}
			return []map[string]any{change("delete", last, "common", "style", "", "", "", ref)}
		}
		return []map[string]any{change("add", 0, "common", "style", "", "", "가짜 모델: "+strings.TrimSpace(m[2]), ref)}
	}
	var out []map[string]any
	if chat := devChat.FindStringSubmatch(task); chat != nil {
		for _, said := range devStudent.FindAllStringSubmatch(task, -1) {
			if !strings.Contains(said[1], "모르겠") && !strings.Contains(said[1], "헷갈") {
				continue
			}
			concept := strings.Trim(strings.Fields(said[1])[0], "?.,!가이은는을를도")
			out = append(out, change("add", 0, "course", "concept", concept, "confused", concept+"을(를) 헷갈려 함 (가짜 모델)", "chat:"+chat[1]))
			break
		}
	}
	attempts := devAttempt.FindAllStringSubmatchIndex(task, -1)
	for i, at := range attempts {
		end := len(task)
		if i+1 < len(attempts) {
			end = attempts[i+1][0]
		}
		piece := task[at[0]:end]
		head := devAttempt.FindStringSubmatch(piece)
		marked := devMarked.FindStringSubmatch(piece)
		topic := head[4]
		if topic == "" || marked == nil {
			continue
		}
		if marked[1] == "correct" {
			out = append(out, change("add", 0, "course", "concept", topic, "known", topic+" 문제를 맞힘 (가짜 모델)", "exam:"+head[1]))
		} else {
			out = append(out, change("add", 0, "course", "mistake", topic, "", head[2]+"에서 "+topic+" 문제를 틀림 (가짜 모델)", "exam:"+head[1]))
		}
		if len(out) == 8 {
			break
		}
	}
	if out == nil {
		out = []map[string]any{}
	}
	return out
}

// notesOfClass answers which notes a class went through: those whose start
// shares the most words with the start and end of the class, else the first.
func notesOfClass(task string) (*llm.Response, error) {
	var in struct {
		Notes []struct {
			ID    int64  `json:"id"`
			Start string `json:"start_of_text"`
		} `json:"notes"`
		Class struct {
			Start string `json:"start_of_text"`
			End   string `json:"end_of_text"`
		} `json:"class"`
	}
	if err := json.Unmarshal([]byte(task), &in); err != nil {
		return nil, fmt.Errorf("fake: transcript notes: %w", err)
	}
	said := map[string]bool{}
	for _, w := range strings.Fields(in.Class.Start + " " + in.Class.End) {
		said[w] = true
	}
	ids, best := []int64{}, 0
	for _, n := range in.Notes {
		shared := 0
		for _, w := range strings.Fields(n.Start) {
			if said[w] {
				shared++
			}
		}
		if shared > best {
			ids, best = []int64{n.ID}, shared
		}
	}
	if len(ids) == 0 && len(in.Notes) > 0 {
		ids = []int64{in.Notes[0].ID}
	}
	return fake.Reply("", fake.Call("submit", agent.SubmitTool, map[string]any{"material_ids": ids, "reason": "가짜 모델: 노트 앞부분과 겹치는 낱말"})), nil
}

// devStreamer streams the fake's answers a few characters at a time, slowly
// enough to watch (and stop) in the page; with a "slow" key, slower still.
type devStreamer struct {
	fake.Func
	key string
}

func (p devStreamer) Stream(ctx context.Context, req llm.Request, text func(string)) (*llm.Response, error) {
	resp, err := p.Complete(ctx, req)
	if err != nil {
		return nil, err
	}
	pause := 30 * time.Millisecond
	if strings.Contains(p.key, "slow") {
		pause = 300 * time.Millisecond
	}
	runes := []rune(resp.Message.Text)
	for i := 0; i < len(runes); i += 6 {
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		text(string(runes[i:min(i+6, len(runes))]))
	}
	return resp, nil
}

var devStudentPage = regexp.MustCompile(`The student is on page (\d+)\.`)

// chatAnswer answers a chat question out of the pages it was given: the first
// line of the page the student is on, cited, and what came with the question.
func chatAnswer(req llm.Request) *llm.Response {
	pages := map[string]string{}
	first := ""
	for _, m := range devChatPage.FindAllStringSubmatch(req.System, -1) {
		pages[m[1]] = m[2]
		if first == "" {
			first = m[1]
		}
	}
	page := first
	if m := devStudentPage.FindStringSubmatch(req.System); m != nil && pages[m[1]] != "" {
		page = m[1]
	}
	last := req.Messages[len(req.Messages)-1]
	var b strings.Builder
	b.WriteString("> 개발용 가짜 제공자의 답입니다. 실제 모델이 아닙니다.\n\n")
	question := strings.TrimSpace(last.Text)
	if r := []rune(question); len(r) > 200 {
		question = string(r[:200]) + "…"
	}
	fmt.Fprintf(&b, "**받은 질문**\n\n%s\n\n", question)
	if page != "" {
		line, _, _ := strings.Cut(strings.TrimSpace(pages[page]), "\n")
		fmt.Fprintf(&b, "%s쪽 첫 줄: %s [p.%s]\n\n", page, line, page)
	}
	// "과목 전체 참고": the first line of each excerpt of another material, cited.
	if excerpts := devExcerpt.FindAllStringSubmatch(req.System, -1); excerpts != nil {
		for _, m := range excerpts {
			line, _, _ := strings.Cut(strings.TrimLeft(strings.TrimSpace(m[2]), "…\n"), "\n")
			fmt.Fprintf(&b, "- 다른 자료: %s %s\n", line, m[1])
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "앞선 대화 %d개, 그림 %d개를 받았습니다. 받지 않은 쪽 인용은 버튼이 되지 않습니다 [p.9999].", len(req.Messages)-1, len(last.Images))
	return fake.Reply(b.String())
}

var (
	devPastLine    = regexp.MustCompile(`(?m)^L(\d+): (.*)$`)
	devPastStart   = regexp.MustCompile(`^(?:#{1,6}\s*)?(?:문제\s*)?\(?(\d{1,3})(?:[.)]|\s*번)`)
	devPastAnswer  = regexp.MustCompile(`^(?:정답|답|Answer)\s*[:：]\s*(.+)$`)
	devPastChoice  = regexp.MustCompile(`^(?:[①-⑳]|\(\d\)|[a-e]\))\s*(.+)$`)
	devPastHeading = regexp.MustCompile(`^#{1,6}\s`)
	devPastCovers  = regexp.MustCompile(`This run covers lines L(\d+) to L(\d+)`)
	devPastMark    = regexp.MustCompile(`^(⟦[^⟧]*⟧) \(.*\)$`)
	devPastPicture = regexp.MustCompile(`=== page (\d+) \(a picture: `)
	devPastOwn     = regexp.MustCompile(`(?s)=== (?:the exam's own answer|the model answer written with the question[^\n]*) ===\n(.*?)\n=== end of (?:the exam's own answer|the model answer) ===`)
	devPastGiven   = regexp.MustCompile(`(?s)=== student's answer ===\n(.*?)\n=== end of student's answer ===`)
)

// pastQuestions reads a past exam by rule, the way the instructions ask a
// model to: a line that starts with a number starts a question, which goes
// on to the line before the next; "정답:" in it is its answer, lines marked
// ①, (1) or a) its choices; a figure or a blank stays where it stands, as its
// mark. A picture page gives one question each.
func pastQuestions(task string) *llm.Response {
	type question struct {
		Number   string   `json:"number"`
		Kind     string   `json:"kind"`
		Body     string   `json:"body"`
		Choices  []string `json:"choices"`
		Answer   string   `json:"answer"`
		FromLine int      `json:"from_line"`
		ToLine   int      `json:"to_line"`
		Page     int      `json:"page,omitempty"`
		Box      []int    `json:"box,omitempty"`
	}
	questions := []question{}
	from, to := 0, 0
	if m := devPastCovers.FindStringSubmatch(task); m != nil {
		from, _ = strconv.Atoi(m[1])
		to, _ = strconv.Atoi(m[2])
	}
	var open *question
	var body []string
	closeQuestion := func() {
		if open == nil {
			return
		}
		open.Body = strings.TrimSpace(strings.Join(body, "\n"))
		switch {
		case len(open.Choices) > 0:
			open.Kind = "choice"
		case strings.Contains(open.Body, "참") && strings.Contains(open.Body, "거짓"), strings.Contains(strings.ToLower(open.Body), "true or false"):
			open.Kind = "ox"
		case strings.Contains(open.Body, "출력"), strings.Contains(open.Body, "print"):
			open.Kind = "code_output"
		case strings.Contains(open.Body, "설명하"), strings.Contains(open.Body, "서술"), strings.Contains(strings.ToLower(open.Body), "explain"):
			open.Kind = "essay"
		}
		if open.Body != "" {
			questions = append(questions, *open)
		}
		open, body = nil, nil
	}
	for _, m := range devPastLine.FindAllStringSubmatch(task, -1) {
		n, _ := strconv.Atoi(m[1])
		line := strings.TrimRight(m[2], " \r")
		if mark := devPastMark.FindStringSubmatch(line); mark != nil {
			line = mark[1]
		}
		trimmed := strings.TrimSpace(line)
		if start := devPastStart.FindStringSubmatch(trimmed); start != nil {
			closeQuestion()
			if n < from || n > to {
				// It starts in the context: the next run takes it.
				break
			}
			open = &question{Number: start[1], Kind: "short", Choices: []string{}, FromLine: n, ToLine: n}
			body = []string{strings.TrimSpace(trimmed[len(start[0]):])}
			continue
		}
		if open == nil {
			continue
		}
		if devPastHeading.MatchString(trimmed) {
			// A heading that is no question ends the one before it.
			closeQuestion()
			continue
		}
		open.ToLine = n
		switch {
		case devPastAnswer.MatchString(trimmed):
			open.Answer = devPastAnswer.FindStringSubmatch(trimmed)[1]
		case devPastChoice.MatchString(trimmed):
			open.Choices = append(open.Choices, devPastChoice.FindStringSubmatch(trimmed)[1])
		default:
			body = append(body, line)
		}
	}
	closeQuestion()
	for i, m := range devPastPicture.FindAllStringSubmatch(task, -1) {
		page, _ := strconv.Atoi(m[1])
		questions = append(questions, question{Number: strconv.Itoa(i + 1), Kind: "essay", Choices: []string{},
			Body: "개발용 가짜 제공자는 그림을 읽지 못해, 그림 쪽마다 문항 하나로 둡니다.", Page: page, Box: []int{60, 80, 940, 520}})
	}
	return fake.Reply("", fake.Call("submit", agent.SubmitTool, map[string]any{"questions": questions}))
}

var (
	devPredictAsk  = regexp.MustCompile(`(\d+) (choice|ox|short|essay|code_output)`)
	devPredictPast = regexp.MustCompile(`\[(P\d+)\]`)
)

// predictQuestions writes the questions a plan asks for by rule, each from
// the first line of an excerpt in turn, citing that excerpt and the first
// past question given: enough to try the set, its basis and its marking
// without a model.
func predictQuestions(task string) *llm.Response {
	ask, _, _ := strings.Cut(task[strings.LastIndex(task, "Write exactly"):], "\n")
	type excerpt struct{ mark, line string }
	var excerpts []excerpt
	for _, m := range devExcerpt.FindAllStringSubmatch(task, -1) {
		line := ""
		for _, l := range strings.Split(m[2], "\n") {
			if l = strings.Trim(strings.TrimSpace(l), "#*-…"); utf8.RuneCountInString(l) >= 8 {
				line = l
				break
			}
		}
		if line != "" {
			if r := []rune(line); len(r) > 60 {
				line = string(r[:60])
			}
			excerpts = append(excerpts, excerpt{m[1], line})
		}
	}
	if len(excerpts) == 0 {
		excerpts = []excerpt{{"", "수업자료의 핵심 개념"}}
	}
	similar := []string{}
	if m := devPredictPast.FindStringSubmatch(task); m != nil {
		similar = []string{m[1]}
	}
	questions := []map[string]any{}
	n := 0
	for _, m := range devPredictAsk.FindAllStringSubmatch(ask, -1) {
		count, _ := strconv.Atoi(m[1])
		for range count {
			e := excerpts[n%len(excerpts)]
			n++
			q := map[string]any{"kind": m[2], "topic": fmt.Sprintf("개발용 주제 %d", n), "points": 0, "choices": []string{},
				"explanation": "개발용 가짜 제공자의 해설: " + e.mark + "에 나온 내용입니다.", "refs": []string{e.mark}, "similar": similar}
			switch m[2] {
			case "choice":
				q["body"], q["answer"] = "다음 중 수업자료의 설명과 맞는 것은?", "1"
				q["choices"] = []string{e.line, "자료와 다른 설명 하나", "자료와 다른 설명 둘", "자료와 다른 설명 셋"}
			case "ox":
				q["body"], q["answer"] = "다음 설명이 맞으면 O, 틀리면 X를 쓰시오.\n\n> "+e.line, "O"
			case "short":
				words := strings.Fields(e.line)
				q["body"], q["answer"] = "다음 문장의 마지막 낱말을 쓰시오.\n\n> "+strings.Join(words[:len(words)-1], " ")+" ___", words[len(words)-1]
			case "essay":
				q["body"] = "다음을 수업자료에 비추어 설명하시오.\n\n> " + e.line
				q["answer"] = "(개발용 가짜 제공자의 모범 답안) " + e.line + " — 정의와 예를 한두 문장으로 씁니다."
			default:
				q["kind"], q["body"], q["answer"] = "code_output", "다음 프로그램의 출력을 쓰시오.\n\n```c\n#include <stdio.h>\nint main(void) {\n    printf(\"%d\\n\", 2 + 3);\n    return 0;\n}\n```", "5"
			}
			questions = append(questions, q)
		}
	}
	return fake.Reply("", fake.Call("submit", agent.SubmitTool, map[string]any{"questions": questions}))
}

var (
	devAppealMarking = regexp.MustCompile(`=== the marking, [^:]*: (correct|partial|wrong), (\d+)/100 ===`)
	devAppealReason  = regexp.MustCompile(`(?s)=== the student's appeal ===\n(.*?)\n=== end of the student's appeal ===`)
)

// pastAppeal looks again at a marking the way a model that gives in to a
// reason would: an appeal with a reason makes the answer right, one without
// keeps the marking, citing the first excerpt it was given.
func pastAppeal(task string) *llm.Response {
	result, score := "wrong", 0
	if m := devAppealMarking.FindStringSubmatch(task); m != nil {
		result = m[1]
		score, _ = strconv.Atoi(m[2])
	}
	cite := ""
	if m := devExcerpt.FindStringSubmatch(task); m != nil {
		cite = " " + m[1]
	}
	out := map[string]any{"decision": "keep", "result": result, "score": score, "feedback": "", "model_answer": "",
		"reply": "개발용 가짜 제공자의 재검토입니다. 이유가 없어 처음 채점을 유지합니다. 실제 모델은 수업자료의 해당 쪽을 근거로 왜 유지하는지 설명합니다" + cite + "."}
	if m := devAppealReason.FindStringSubmatch(task); m != nil && m[1] != "(nothing written)" {
		out = map[string]any{"decision": "revise", "result": "correct", "score": 100, "model_answer": "",
			"reply":    "개발용 가짜 제공자의 재검토입니다. 이의 내용을 받아들여 정답으로 고칩니다" + cite + ".",
			"feedback": "개발용 가짜 제공자가 이의 제기 뒤 다시 쓴 피드백입니다. 실제 모델은 무엇이 맞았는지 다시 설명합니다."}
	}
	return fake.Reply("", fake.Call("submit", agent.SubmitTool, out))
}

// pastMark marks an answer by comparing it with the exam's own, word for
// word; where the exam gives none, it calls the answer partly right and says
// that a real model would have worked the answer out.
func pastMark(task string) *llm.Response {
	plain := func(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }
	given := ""
	if m := devPastGiven.FindStringSubmatch(task); m != nil {
		given = m[1]
	}
	out := map[string]any{"result": "partial", "score": 50, "model_answer": "(개발용 가짜 제공자의 모범 답안) 수업자료의 정의를 한두 문장으로 쓰고 예를 하나 듭니다.",
		"feedback": "개발용 가짜 제공자의 채점입니다. 실제 모델은 문제와 수업자료를 읽고 무엇이 맞고 빠졌는지 설명합니다."}
	if m := devPastOwn.FindStringSubmatch(task); m != nil {
		out["model_answer"] = m[1]
		if plain(m[1]) == plain(given) {
			out["result"], out["score"] = "correct", 100
		} else if !strings.Contains(plain(m[1]), plain(given)) {
			out["result"], out["score"] = "wrong", 0
		}
	}
	return fake.Reply("", fake.Call("submit", agent.SubmitTool, out))
}

var (
	devChatPage = regexp.MustCompile(`(?s)=== page (\d+) ===\n(.*?)\n=== end of page \d+ ===`)
	devExcerpt  = regexp.MustCompile(`(?s)=== excerpt (\[#\d+(?: p\.\d+)?\]): [^\n]*===\n(.*?)\n=== end of excerpt ===`)
	devPage     = regexp.MustCompile(`(?s)=== page (\d+) ===\n(.*?)\n=== end of page \d+ ===`)
	devCovered  = regexp.MustCompile(`\[\[covered: ([^\]]*)\]\]`)
)

// lectureStory tells a handout's story the way the instructions ask: up to
// three beats over its pages, and a last page naming its first page.
func lectureStory(task string) *llm.Response {
	n := len(devPage.FindAllStringSubmatch(task, -1))
	beats := []any{}
	for i, from := 0, 1; i < min(3, n); i++ {
		to := from + (n-from+1)/(min(3, n)-i) - 1
		beats = append(beats, map[string]any{"from": from, "to": to, "title": fmt.Sprintf("개발용 단계 %d", i+1),
			"problem": "앞 방식으로는 부족했다.", "answer": "이 쪽들이 그 답이다.", "tradeoff": "", "bridge": ""})
		from = to + 1
	}
	return fake.Reply("", fake.Call("submit", agent.SubmitTool, map[string]any{"title": "개발용 강의 노트", "question": "이 자료는 무엇을 말하나?",
		"story": beats, "closing": "#### 핵심 정리\n\n1. 개발용 가짜 제공자가 쓴 정리. [p.1]"}))
}

// lectureNote explains every page the way the instructions ask, out of the
// pages' own lines: bold stays, covered text is put back and listed. The
// first page is a cover (meta), the second background, the rest core.
func lectureNote(task string) *llm.Response {
	var pages []map[string]any
	for _, m := range devPage.FindAllStringSubmatch(task, -1) {
		page, _ := strconv.Atoi(m[1])
		var b strings.Builder
		var restored []string
		b.WriteString("개발용 가짜 제공자가 이 쪽의 줄을 그대로 옮긴 해설이야.\n\n")
		for _, line := range strings.Split(m[2], "\n") {
			line = strings.TrimSpace(line)
			if line == "" || (strings.HasPrefix(line, "[") && !strings.HasPrefix(line, "[[")) {
				continue
			}
			line = devCovered.ReplaceAllStringFunc(line, func(s string) string {
				text := devCovered.FindStringSubmatch(s)[1]
				restored = append(restored, text)
				return text
			})
			fmt.Fprintf(&b, "- %s\n", line)
		}
		if len(restored) > 0 {
			fmt.Fprintf(&b, "\n> 가려진 칸 복원: %s\n", strings.Join(restored, ", "))
		}
		tag := "core"
		switch page {
		case 1:
			tag = "meta"
		case 2:
			tag = "background"
		}
		// Within the length the page's tag may take.
		explain := b.String()
		if r := []rune(explain); tag != "core" {
			explain = "개발용 가짜 제공자의 짧은 해설이야."
		} else if len(r) > 600 {
			explain = string(r[:600])
		}
		pages = append(pages, map[string]any{"page": page, "tag": tag, "title": fmt.Sprintf("%d쪽 해설", page), "explain": explain,
			"remarks": []string{}, "untaught": false, "extra": ""})
	}
	return fake.Reply("", fake.Call("submit", agent.SubmitTool, map[string]any{"title": "개발용 강의 노트", "pages": pages}))
}

var devParagraph = regexp.MustCompile(`--- paragraph (\d+)[^\n]*?(?:, page (\d+)|, one of pages (\d+) to (\d+)) ---\n(?:\[[^\n]*\]\n)?([^\n]*)`)

// placeParagraphs places each open paragraph of a transcript on the first page
// it may go to: about the exam when it says 시험, otherwise not in the
// material.
func placeParagraphs(task string) *llm.Response {
	var placed []map[string]any
	for _, m := range devParagraph.FindAllStringSubmatch(task, -1) {
		seq, _ := strconv.Atoi(m[1])
		page, _ := strconv.Atoi(m[2] + m[3])
		kind := "extra"
		if strings.Contains(m[5], "시험") {
			kind = "exam"
		}
		placed = append(placed, map[string]any{"paragraph": seq, "page": page, "kind": kind})
	}
	return fake.Reply("", fake.Call("submit", agent.SubmitTool, map[string]any{"placed": placed}))
}

// sortFiles plays the model sorting dropped files: each goes to the course
// whose topics share the most words with its first page, in that week.
func sortFiles(task string) (*llm.Response, error) {
	var in struct {
		Courses []struct {
			ID    int64 `json:"id"`
			Weeks []struct {
				Week  int    `json:"week"`
				Topic string `json:"topic"`
			} `json:"weeks"`
		} `json:"courses"`
		Files []struct {
			File  int    `json:"file"`
			Start string `json:"start_of_text"`
		} `json:"files"`
	}
	if err := json.Unmarshal([]byte(task), &in); err != nil {
		return nil, fmt.Errorf("fake: sorting task: %w", err)
	}
	out := []map[string]any{}
	for _, f := range in.Files {
		var course int64
		week, best := 0, 0
		for _, c := range in.Courses {
			for _, w := range c.Weeks {
				shared := 0
				for _, word := range strings.Fields(w.Topic) {
					if len([]rune(word)) > 1 && strings.Contains(f.Start, word) {
						shared++
					}
				}
				if shared > best {
					course, week, best = c.ID, w.Week, shared
				}
			}
		}
		out = append(out, map[string]any{"file": f.File, "course_id": course, "week": week, "confidence": "medium", "reason": "가짜 제공자: 주차 주제와 겹치는 낱말"})
	}
	return fake.Reply("", fake.Call("submit", agent.SubmitTool, map[string]any{"files": out})), nil
}

func submit(title, notes string) *llm.Response {
	return fake.Reply("", fake.Call("submit", agent.SubmitTool, map[string]string{"title": title, "notes_md": notes}))
}

// notesFrom builds notes out of the text read: its first line as the title,
// then its lines as a list. Lines are copied as they are, so markup inside a
// material reaches the page the way a careless model would pass it on.
func notesFrom(text string) (title, notes string) {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "===") || strings.HasPrefix(line, "--- page") {
			continue
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return "빈 자료", "읽은 내용이 없습니다."
	}
	title = strings.TrimLeft(lines[0], "# ")
	if r := []rune(title); len(r) > 80 {
		title = string(r[:80])
	}
	var b strings.Builder
	fmt.Fprintf(&b, "> 개발용 가짜 제공자가 자료의 줄을 그대로 옮긴 노트입니다. 실제 모델의 요약이 아닙니다.\n\n## 개요\n\n%s\n\n## 자료에서 옮긴 줄\n\n", lines[0])
	shown := lines[1:min(len(lines), 16)]
	for _, line := range shown {
		fmt.Fprintf(&b, "- %s\n", line)
	}
	fmt.Fprintf(&b, "\n## 분량\n\n| 항목 | 값 |\n|---|---|\n| 읽은 줄 | %d |\n| 읽은 글자 | %d |\n", len(lines), len([]rune(text)))
	return title, b.String()
}

// mergedNotes joins the partial notes it was given, in order.
func mergedNotes(task string) string {
	var b strings.Builder
	b.WriteString("> 개발용 가짜 제공자가 부분 노트를 순서대로 이은 결과입니다.\n\n")
	for i, chunk := range strings.Split(task, "\n--- partial result ")[1:] {
		header, body, _ := strings.Cut(chunk, "\n")
		var part struct {
			Title string `json:"title"`
			Notes string `json:"notes_md"`
		}
		if err := json.Unmarshal([]byte(strings.TrimSpace(body)), &part); err != nil {
			continue
		}
		fmt.Fprintf(&b, "## 부분 %d: %s\n\n_%s_\n\n%s\n\n", i+1, part.Title, strings.TrimSuffix(strings.TrimSpace(header), " ---"), demote(part.Notes))
	}
	return b.String()
}

// demote pushes headings one level down so each part nests under its own.
func demote(notes string) string {
	lines := strings.Split(notes, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "#") {
			lines[i] = "#" + line
		}
	}
	return strings.Join(lines, "\n")
}

var (
	devDate = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)
	devWeek = regexp.MustCompile(`^(\d{1,2})\s*주차?\s*[:.]?\s*(.+)$`)
)

// syllabusFrom plays the syllabus reader on a text: lines like "3주 스레드"
// become the week table, and a line with a date and 시험, 퀴즈 or 과제 an event
// (a picture gives an empty course). Enough to drive the confirm screen.
func syllabusFrom(text string) map[string]any {
	weeks, events := []map[string]any{}, []map[string]any{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if m := devWeek.FindStringSubmatch(line); m != nil {
			var n int
			fmt.Sscan(m[1], &n)
			weeks = append(weeks, map[string]any{"week": n, "date": "", "topic": m[2], "question": ""})
			continue
		}
		date := devDate.FindString(line)
		if date == "" {
			continue
		}
		kind := ""
		switch {
		case strings.Contains(line, "시험"):
			kind = "exam"
		case strings.Contains(line, "퀴즈"):
			kind = "quiz"
		case strings.Contains(line, "과제"):
			kind = "assignment"
		default:
			continue
		}
		title := strings.Trim(strings.Replace(line, date, "", 1), " :-")
		events = append(events, map[string]any{"kind": kind, "title": title, "date": date, "time": "", "scope_from": 0, "scope_to": 0, "scope_text": ""})
	}
	return map[string]any{
		"title": "개발용 과목", "overview": "개발용 가짜 제공자가 읽은 강의계획서입니다.", "textbook": "",
		"grading":  []map[string]any{{"name": "중간고사", "weight": 40}, {"name": "기말고사", "weight": 60}},
		"meetings": []map[string]any{{"weekday": 2, "start": "10:30", "end": "11:45", "place": ""}},
		"weeks":    weeks, "events": events,
	}
}

// lmsConfig lets the dev build connect a stand-in LMS on this computer
// (internal/lms/lmstest) at an http address.
func lmsConfig() study.LMSConfig {
	return study.LMSConfig{AllowPrivate: true, Client: lms.Options{Transport: http.DefaultTransport}}
}

// everytimeClient answers every Everytime link with a made-up timetable,
// without the network. The identifier picks another answer: "private" is a
// timetable for friends only, "missing" one that does not exist, "broken" an
// endpoint that changed.
func everytimeClient() *everytime.Client {
	c := everytime.New()
	c.HTTP.Transport = devEverytime{}
	return c
}

type devEverytime struct{}

const devTimetable = `<?xml version="1.0" encoding="UTF-8"?>
<response><table year="2026" semester="2">
<subject><internal value="DEV2010-01"/><name value="자료구조"/><professor value="김개발"/>
<time value="월(1 ~ 3), 수(1 ~ 3)"><data day="0" starttime="108" endtime="126" place="개발관 101"/><data day="2" starttime="108" endtime="126" place="개발관 101"/></time></subject>
<subject><internal value="DEV1001-03"/><name value="글쓰기와 소통"/><professor value="이개발"/>
<time value="화(5 ~ 6)"><data day="1" starttime="156" endtime="174" place="개발관 B1"/></time></subject>
<subject><internal value="DEV3001-01"/><name value="원격 강좌"/><professor value=""/><time value=""/></subject>
</table></response>`

func (devEverytime) RoundTrip(r *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(r.Body)
	r.Body.Close()
	if err != nil {
		return nil, err
	}
	form, _ := url.ParseQuery(string(body))
	status, answer := http.StatusOK, devTimetable
	switch form.Get("identifier") {
	case "private":
		answer = "<response>-2</response>"
	case "missing":
		answer = "<response>-1</response>"
	case "broken":
		status, answer = http.StatusServiceUnavailable, "<html>점검 중</html>"
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"text/xml"}}, Body: io.NopCloser(strings.NewReader(answer)), Request: r}, nil
}
