package store

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

// talk adds a question and its answer to a session and returns the answer.
func talk(t *testing.T, u *UserStore, sessionID int64, question, answer string) ChatMessage {
	t.Helper()
	ctx := context.Background()
	if _, err := u.AddChatMessage(ctx, sessionID, ChatMessage{Role: "user", Text: question}, question); err != nil {
		t.Fatal(err)
	}
	a, err := u.AddChatMessage(ctx, sessionID, ChatMessage{Role: "assistant", Text: answer, ReadPages: []int{5}, Cites: []int{5}}, "")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// nextMilli waits for the store's clock to move on, so what happens next is
// later than what happened before.
func nextMilli() {
	for start := now(); now() == start; {
	}
}

func texts(list []ChatMessage) []string {
	out := []string{}
	for _, m := range list {
		out = append(out, m.Text)
	}
	return out
}

func sameTexts(t *testing.T, what string, got []ChatMessage, want ...string) {
	t.Helper()
	g := texts(got)
	if len(g) != len(want) {
		t.Fatalf("%s: %q, want %q", what, g, want)
	}
	for i := range g {
		if g[i] != want[i] {
			t.Fatalf("%s: %q, want %q", what, g, want)
		}
	}
}

func chatFixture(t *testing.T) (*UserStore, Material) {
	t.Helper()
	s := open(t)
	u := account(t, s, "alice@example.com")
	c, err := u.CreateCourse(context.Background(), "Statistics")
	if err != nil {
		t.Fatal(err)
	}
	return u, add(t, u, c.ID, "f1", "week 6")
}

// A branch reads the conversation it goes on from up to the answer it was
// made at, through the reference: what the parent says later is not in it,
// and it sees an answer of the parent that was there when it was made even
// if it is not copied anywhere.
func TestBranchContextIsTheParentUpToTheAnswer(t *testing.T) {
	u, m := chatFixture(t)
	ctx := context.Background()
	root, err := u.CreateChatSession(ctx, m.ID, 5, "새 대화")
	if err != nil {
		t.Fatal(err)
	}
	a1 := talk(t, u, root.ID, "q1", "a1")
	talk(t, u, root.ID, "q2", "a2")

	branch, err := u.BranchChatSession(ctx, root.ID, a1.ID, "갈래")
	if err != nil {
		t.Fatal(err)
	}
	if branch.ParentID != root.ID || branch.BranchMessageID != a1.ID || branch.StartPage != 5 || branch.MaterialID != m.ID {
		t.Fatalf("branch: %+v", branch)
	}
	b1 := talk(t, u, branch.ID, "b-q1", "b-a1")
	// A branch of the branch inherits both levels.
	leaf, err := u.BranchChatSession(ctx, branch.ID, b1.ID, "갈래")
	if err != nil {
		t.Fatal(err)
	}
	talk(t, u, leaf.ID, "c-q1", "c-a1")
	// The parent goes on after the branches were made; they do not see it.
	talk(t, u, root.ID, "q3", "a3")

	_, inherited, own, err := u.ChatContext(ctx, leaf.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	sameTexts(t, "leaf inherits", inherited, "q1", "a1", "b-q1", "b-a1")
	sameTexts(t, "leaf's own", own, "c-q1", "c-a1")
	_, inherited, _, err = u.ChatContext(ctx, branch.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	sameTexts(t, "branch inherits", inherited, "q1", "a1")

	// Not copied: the branch holds only its own messages.
	b, err := u.ChatSession(ctx, branch.ID)
	if err != nil || b.Messages != 2 {
		t.Fatalf("branch messages %d, %v", b.Messages, err)
	}
	// The first question names a branch that was not named.
	if b.Title != "b-q1" {
		t.Errorf("branch title %q", b.Title)
	}

	// Only an answer that exists can be branched from.
	q, err := u.AddChatMessage(ctx, root.ID, ChatMessage{Role: "user", Text: "q4"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := u.BranchChatSession(ctx, root.ID, q.ID, "x"); !errors.Is(err, ErrConflict) {
		t.Errorf("branch from a question: %v", err)
	}
	if _, err := u.BranchChatSession(ctx, branch.ID, a1.ID, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("branch from a message of another session: %v", err)
	}
}

// The owner's rule: deleting a session keeps its branches and hangs them on
// the deleted session's parent. Their context still runs through the deleted
// session up to where they branched; the deleted session's later messages
// are gone, and it is gone for good once nothing reads it.
func TestDeletingAParentKeepsItsBranchesAndTheirContext(t *testing.T) {
	u, m := chatFixture(t)
	ctx := context.Background()
	root, _ := u.CreateChatSession(ctx, m.ID, 5, "root")
	a1 := talk(t, u, root.ID, "q1", "a1")
	middle, err := u.BranchChatSession(ctx, root.ID, a1.ID, "middle")
	if err != nil {
		t.Fatal(err)
	}
	b1 := talk(t, u, middle.ID, "b-q1", "b-a1")
	talk(t, u, middle.ID, "b-q2", "b-a2") // after the branch point: not read by anyone
	leaf, _ := u.BranchChatSession(ctx, middle.ID, b1.ID, "leaf")
	sibling, _ := u.BranchChatSession(ctx, middle.ID, b1.ID, "sibling")
	talk(t, u, leaf.ID, "c-q1", "c-a1")

	if err := u.DeleteChatSession(ctx, middle.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := u.ChatSession(ctx, middle.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the deleted session is still listed: %v", err)
	}
	for _, id := range []int64{leaf.ID, sibling.ID} {
		s, err := u.ChatSession(ctx, id)
		if err != nil || s.ParentID != root.ID {
			t.Fatalf("branch %d after the delete: %+v %v", id, s, err)
		}
	}
	list, _ := u.ChatSessions(ctx, m.ID)
	if len(list) != 3 {
		t.Errorf("listed sessions after the delete: %d, want root and the two branches", len(list))
	}
	_, inherited, own, err := u.ChatContext(ctx, leaf.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	sameTexts(t, "leaf inherits after the delete", inherited, "q1", "a1", "b-q1", "b-a1")
	sameTexts(t, "leaf's own after the delete", own, "c-q1", "c-a1")
	var kept int
	if err := u.db.QueryRow(ctx, `SELECT COUNT(*) FROM chat_messages WHERE user_id = ?1 AND session_id = ?2`, middle.ID).Scan(&kept); err != nil || kept != 2 {
		t.Errorf("messages of the deleted session kept: %d (%v), want the 2 up to the branch point", kept, err)
	}

	// Deleting the root moves its branches to the top; their context is unchanged.
	if err := u.DeleteChatSession(ctx, root.ID); err != nil {
		t.Fatal(err)
	}
	if s, _ := u.ChatSession(ctx, leaf.ID); s.ParentID != 0 {
		t.Errorf("leaf parent after deleting the root: %d", s.ParentID)
	}
	_, inherited, _, err = u.ChatContext(ctx, sibling.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	sameTexts(t, "sibling inherits after both deletes", inherited, "q1", "a1", "b-q1", "b-a1")

	// When the last branch reading them goes, so do the hidden sessions.
	if err := u.DeleteChatSession(ctx, leaf.ID); err != nil {
		t.Fatal(err)
	}
	if err := u.DeleteChatSession(ctx, sibling.ID); err != nil {
		t.Fatal(err)
	}
	var sessions, messages int
	_ = u.db.QueryRow(ctx, `SELECT COUNT(*) FROM chat_sessions WHERE user_id = ?1`).Scan(&sessions)
	_ = u.db.QueryRow(ctx, `SELECT COUNT(*) FROM chat_messages WHERE user_id = ?1`).Scan(&messages)
	if sessions != 0 || messages != 0 {
		t.Errorf("left after deleting everything: %d sessions, %d messages", sessions, messages)
	}
}

func TestAttachmentsAreStoredWithTheQuestion(t *testing.T) {
	u, m := chatFixture(t)
	ctx := context.Background()
	s, _ := u.CreateChatSession(ctx, m.ID, 5, "새 대화")
	picture := []byte("\x89PNG\r\n\x1a\nnot really a picture")
	q, err := u.AddChatMessage(ctx, s.ID, ChatMessage{Role: "user", Text: "두 표본 크기를 비교해 줘.", Page: 5, Attachments: []ChatAttachment{
		{Kind: "text", Source: "pdf", Page: 5, Text: "표준오차 = 표준편차 / √표본 크기"},
		{Kind: "image", Source: "pdf", Page: 5, MediaType: "image/png", Data: picture},
	}}, "q")
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Attachments) != 2 || q.Attachments[0].Data != nil || q.Attachments[1].Size != len(picture) {
		t.Fatalf("returned attachments: %+v", q.Attachments)
	}
	_, _, own, err := u.ChatContext(ctx, s.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	got := own[0].Attachments
	if len(got) != 2 || got[0].Kind != "text" || got[0].Text != "표준오차 = 표준편차 / √표본 크기" || got[0].Page != 5 ||
		got[1].Kind != "image" || got[1].MediaType != "image/png" || !bytes.Equal(got[1].Data, picture) {
		t.Fatalf("stored attachments: %+v", got)
	}
	a, err := u.ChatAttachmentData(ctx, got[1].ID)
	if err != nil || !bytes.Equal(a.Data, picture) {
		t.Fatalf("picture by id: %v", err)
	}
	if _, err := u.ChatAttachmentData(ctx, got[0].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a text attachment read as a picture: %v", err)
	}
	// A branch sees the attachments of what it inherits.
	answer := talk(t, u, s.ID, "more", "answer")
	b, _ := u.BranchChatSession(ctx, s.ID, answer.ID, "갈래")
	_, inherited, _, _ := u.ChatContext(ctx, b.ID, false)
	if len(inherited[0].Attachments) != 2 {
		t.Errorf("inherited attachments: %+v", inherited[0].Attachments)
	}
}

// The sessions of a material are one list whatever page they were started on,
// the one talked in last first: that is the conversation that opens when the
// material is opened again. Asking on another page keeps the start page.
func TestSessionsOfAMaterialLastTalkedFirst(t *testing.T) {
	u, m := chatFixture(t)
	ctx := context.Background()
	first, _ := u.CreateChatSession(ctx, m.ID, 5, "first")
	second, _ := u.CreateChatSession(ctx, m.ID, 5, "second")
	other, _ := u.CreateChatSession(ctx, m.ID, 6, "other page")
	talk(t, u, second.ID, "q", "a")
	nextMilli()
	talk(t, u, other.ID, "q", "a")
	nextMilli()
	if _, err := u.AddChatMessage(ctx, first.ID, ChatMessage{Role: "user", Text: "on page 9", Page: 9}, ""); err != nil {
		t.Fatal(err)
	}

	list, err := u.ChatSessions(ctx, m.ID)
	if err != nil || len(list) != 3 {
		t.Fatalf("sessions of the material: %+v %v", list, err)
	}
	for i, want := range []struct {
		id   int64
		page int
	}{{first.ID, 5}, {other.ID, 6}, {second.ID, 5}} {
		if list[i].ID != want.id || list[i].StartPage != want.page {
			t.Errorf("session %d: id %d start page %d, want %d on %d", i, list[i].ID, list[i].StartPage, want.id, want.page)
		}
	}
	// Renaming or folding is not talking: the order stays.
	if err := u.RenameChatSession(ctx, second.ID, "renamed"); err != nil {
		t.Fatal(err)
	}
	if err := u.CollapseChatSession(ctx, second.ID, true); err != nil {
		t.Fatal(err)
	}
	list, _ = u.ChatSessions(ctx, m.ID)
	if list[0].ID != first.ID || list[2].Title != "renamed" || !list[2].Named || !list[2].Collapsed {
		t.Fatalf("after rename and fold: %+v", list)
	}
	// Another material has a tree of its own.
	c, _ := u.CreateCourse(ctx, "Biology")
	if list, _ := u.ChatSessions(ctx, add(t, u, c.ID, "f2", "cells").ID); len(list) != 0 {
		t.Errorf("another material lists %d sessions", len(list))
	}
	// A named session keeps its name when asked a first question.
	third, _ := u.CreateChatSession(ctx, m.ID, 5, "새 대화")
	_ = u.RenameChatSession(ctx, third.ID, "mine")
	talk(t, u, third.ID, "question", "answer")
	if s, _ := u.ChatSession(ctx, third.ID); s.Title != "mine" {
		t.Errorf("named session renamed to %q", s.Title)
	}
}

func TestChatIsTheUsersOwn(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	alice, bob := account(t, s, "alice@example.com"), account(t, s, "bob@example.com")
	c, _ := alice.CreateCourse(ctx, "Statistics")
	m := add(t, alice, c.ID, "f1", "week 6")
	session, _ := alice.CreateChatSession(ctx, m.ID, 1, "새 대화")
	answer := talk(t, alice, session.ID, "q", "a")

	if _, err := bob.CreateChatSession(ctx, m.ID, 1, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob starts a chat on alice's material: %v", err)
	}
	if _, err := bob.BranchChatSession(ctx, session.ID, answer.ID, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob branches alice's chat: %v", err)
	}
	if _, _, _, err := bob.ChatContext(ctx, session.ID, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob reads alice's chat: %v", err)
	}
	if _, err := bob.AddChatMessage(ctx, session.ID, ChatMessage{Role: "user", Text: "x"}, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob writes into alice's chat: %v", err)
	}
	if err := bob.DeleteChatSession(ctx, session.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob deletes alice's chat: %v", err)
	}
	if _, _, own, err := alice.ChatContext(ctx, session.ID, false); err != nil || len(own) != 2 {
		t.Errorf("alice's chat after bob: %d %v", len(own), err)
	}
}

// The sessions a material had page by page become its one tree: every page's
// conversations are listed together, the one talked in last first, each with
// the page it was started on and its branches where they were.
func TestMigrationPutsTheSessionsOfEveryPageInOneTree(t *testing.T) {
	ctx := context.Background()
	db := databaseBefore(t, "011")
	old := &Store{db: db}
	alice := account(t, old, "alice@example.com")
	c, _ := alice.CreateCourse(ctx, "Statistics")
	m := add(t, alice, c.ID, "f1", "week 6")
	other := add(t, alice, c.ID, "f2", "week 7")
	onThree, _ := alice.CreateChatSession(ctx, m.ID, 3, "page 3")
	a := talk(t, alice, onThree.ID, "q", "a")
	branch, err := alice.BranchChatSession(ctx, onThree.ID, a.ID, "branch")
	if err != nil {
		t.Fatal(err)
	}
	onSeven, _ := alice.CreateChatSession(ctx, m.ID, 7, "page 7")
	elsewhere, _ := alice.CreateChatSession(ctx, other.ID, 1, "other material")
	for id, at := range map[int64]int64{onThree.ID: 100, branch.ID: 300, onSeven.ID: 200, elsewhere.ID: 400} {
		if _, err := db.Exec(`UPDATE chat_sessions SET updated_at = ? WHERE id = ?`, at, id); err != nil {
			t.Fatal(err)
		}
	}

	s, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	alice = s.ForUser(alice.UserID())
	list, err := alice.ChatSessions(ctx, m.ID)
	if err != nil || len(list) != 3 {
		t.Fatalf("the material's tree: %+v %v", list, err)
	}
	for i, want := range []struct {
		id, parent int64
		page       int
	}{{branch.ID, onThree.ID, 3}, {onSeven.ID, 0, 7}, {onThree.ID, 0, 3}} {
		if got := list[i]; got.ID != want.id || got.ParentID != want.parent || got.StartPage != want.page {
			t.Errorf("session %d: %+v, want id %d under %d started on %d", i, got, want.id, want.parent, want.page)
		}
	}
	if list, _ := alice.ChatSessions(ctx, other.ID); len(list) != 1 || list[0].ID != elsewhere.ID {
		t.Errorf("the other material's tree: %+v", list)
	}
}
