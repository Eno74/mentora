package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"harness/internal/desktop/gdrive"
	"harness/internal/desktop/gdrive/gdrivetest"
	"harness/internal/llm/providers"
	"harness/internal/queue"
	"harness/internal/sqlitedb"
	"harness/internal/study"
	"harness/internal/study/store"
	"harness/internal/tenant"
)

type memVault struct {
	mu      sync.Mutex
	secrets map[string]string
}

func newVault() *memVault { return &memVault{secrets: map[string]string{}} }

func (v *memVault) Put(name, secret string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.secrets[name] = secret
	return nil
}

func (v *memVault) Get(name string) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if s, ok := v.secrets[name]; ok {
		return s, nil
	}
	return "", study.ErrNoSecret
}

func (v *memVault) Delete(name string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.secrets, name)
	return nil
}

// device is one installation of the app: its database, originals and account.
type device struct {
	t    *testing.T
	dir  string
	db   *sql.DB
	svc  *study.Service
	us   *store.UserStore
	user store.User
	sync *Syncer
}

func newDevice(t *testing.T, name string) *device {
	t.Helper()
	d := &device{t: t, dir: t.TempDir()}
	db, err := sqlitedb.Open(filepath.Join(d.dir, "mentora.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	d.db = db
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	q, err := queue.New(db, queue.Options{Global: 1, PerUser: 1, MaxPending: 5, MaxAttempts: 2, JobTimeout: time.Minute, Poll: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if err := PrepareSync(db); err != nil {
		t.Fatal(err)
	}
	files, err := study.OpenFiles(filepath.Join(d.dir, "materials"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { files.Close() })
	ctx := context.Background()
	if d.user, err = st.SignIn(ctx, "desktop", "local@desktop"); err != nil {
		t.Fatal(err)
	}
	d.us = st.ForUser(d.user.ID)
	d.svc = &study.Service{Store: st, Queue: q, Vault: newVault(), Files: files, Providers: providers.List()}
	d.sync = &Syncer{DB: db, UserID: d.user.ID, Materials: filepath.Join(d.dir, "materials"), Temp: d.dir, Device: name}
	return d
}

func (d *device) course(name string) int64 {
	d.t.Helper()
	c, err := d.svc.CreateCourse(context.Background(), d.us, name, 0, nil)
	if err != nil {
		d.t.Fatal(err)
	}
	return c.ID
}

func (d *device) material(course int64, name, text string) store.Material {
	d.t.Helper()
	m, err := d.svc.AddMaterial(context.Background(), d.us, course, name, strings.NewReader(text))
	if err != nil {
		d.t.Fatal(err)
	}
	return m
}

// job stores a job the way the queue leaves it.
func (d *device) job(course int64, status, title, notes string, materials ...int64) int64 {
	d.t.Helper()
	payload, _ := json.Marshal(study.JobInput{CourseID: course, MaterialIDs: materials, Provider: "deepseek"})
	var result any
	if status == "done" {
		out, _ := json.Marshal(study.JobOutput{Title: title, NotesMD: notes, Provider: "deepseek", Model: "deepseek-chat", Parts: 1})
		result = string(out)
	}
	now := time.Now().UnixMilli()
	res, err := d.db.Exec(`INSERT INTO jobs (user_id, kind, subject, payload, status, result, created_at, finished_at) VALUES (?, 'summary', ?, ?, ?, ?, ?, ?)`,
		d.user.ID, study.CourseSubject(course), string(payload), status, result, now, now)
	if err != nil {
		d.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func (d *device) courses() []string {
	d.t.Helper()
	list, err := d.us.Courses(context.Background())
	if err != nil {
		d.t.Fatal(err)
	}
	var names []string
	for _, c := range list {
		names = append(names, c.Name)
	}
	slices.Sort(names)
	return names
}

// changedAt pretends the last change on the device happened at ms.
func (d *device) changedAt(ms int64) {
	d.t.Helper()
	if _, err := d.db.Exec(`UPDATE desktop_sync SET changed_at = ? WHERE id = 1`, ms); err != nil {
		d.t.Fatal(err)
	}
}

func (d *device) run(g *gdrivetest.Server, token func(context.Context) (string, error)) Outcome {
	d.t.Helper()
	out, err := d.sync.Run(context.Background(), g.NewDrive(token))
	if err != nil {
		d.t.Fatalf("%s: sync: %v\n%s", d.sync.Device, err, g)
	}
	return out
}

// connect signs in at the fake and returns an access-token source.
func connect(t *testing.T, g *gdrivetest.Server) func(context.Context) (string, error) {
	t.Helper()
	login, err := g.OAuth().StartLogin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(g.Consent(login.URL))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	refresh, err := login.Wait()
	if err != nil {
		t.Fatal(err)
	}
	return func(ctx context.Context) (string, error) {
		access, _, err := g.OAuth().AccessToken(ctx, refresh)
		return access, err
	}
}

// remoteDB opens a database file of the fake's for f.
func remoteDB(t *testing.T, g *gdrivetest.Server, id string, f func(*sql.DB)) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "copy.db")
	if err := os.WriteFile(path, g.Content(id), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := withDB(path, func(db *sql.DB) error { f(db); return nil }); err != nil {
		t.Fatal(err)
	}
}

func count(t *testing.T, db *sql.DB, query string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func mustFile(t *testing.T, g *gdrivetest.Server, path string) gdrive.File {
	t.Helper()
	f, ok := g.Path(path)
	if !ok {
		t.Fatalf("no %s in Drive:\n%s", path, g)
	}
	return f
}

func TestSyncCarriesDataBetweenDevices(t *testing.T) {
	g := gdrivetest.New(t)
	token := connect(t, g)
	ctx := context.Background()

	a := newDevice(t, "desk-a")
	course := a.course("운영체제")
	paging := a.material(course, "paging.txt", "Paging maps virtual pages to physical frames.")
	a.job(course, "done", "페이징", "# 페이징\n\n가상 페이지를 프레임에 대응시킨다.", paging.ID)
	a.job(course, "failed", "", "", paging.ID)
	var stored string
	if err := a.db.QueryRow(`SELECT file FROM materials WHERE id = ?`, paging.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	// What stays on the device: a key, a session.
	if _, err := a.svc.SaveKey(ctx, a.us, "deepseek", "", "sk-desk-a-0123456789abcdef", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.Store.NewSession(ctx, a.user.ID, time.Hour); err != nil {
		t.Fatal(err)
	}

	if out := a.run(g, token); out != Uploaded {
		t.Fatalf("first sync of a: %s", out)
	}
	data := mustFile(t, g, "Mentora/mentora-data.db")
	if data.AppProperties["device"] != "desk-a" || data.AppProperties["changedAt"] == "" {
		t.Fatalf("data properties: %v", data.AppProperties)
	}
	remoteDB(t, g, data.ID, func(db *sql.DB) {
		for query, want := range map[string]int{
			`SELECT count(*) FROM courses`:                                       1,
			`SELECT count(*) FROM materials`:                                     1,
			`SELECT count(*) FROM jobs`:                                          2,
			`SELECT count(*) FROM provider_keys`:                                 0,
			`SELECT count(*) FROM sessions`:                                      0,
			`SELECT count(*) FROM sqlite_master WHERE name LIKE 'desktop_sync%'`: 0,
		} {
			if got := count(t, db, query); got != want {
				t.Errorf("Drive copy: %s = %d, want %d", query, got, want)
			}
		}
	})
	original := mustFile(t, g, "Mentora/materials/"+stored)
	if string(g.Content(original.ID)) != "Paging maps virtual pages to physical frames." {
		t.Fatal("the original in Drive differs")
	}
	notes := g.Files(mustFile(t, g, "Mentora/notes").ID)
	note, ok := notes["운영체제 - 페이징 (1).md"]
	if len(notes) != 1 || !ok || !strings.Contains(string(g.Content(note.ID)), "프레임에 대응") {
		t.Fatalf("notes in Drive: %v", notes)
	}
	if out := a.run(g, token); out != Unchanged {
		t.Fatalf("second sync of a: %s", out)
	}

	b := newDevice(t, "desk-b")
	if out := b.run(g, token); out != Downloaded {
		t.Fatalf("first sync of b: %s", out)
	}
	if got := b.courses(); !slices.Equal(got, []string{"운영체제"}) {
		t.Fatalf("b's courses: %v", got)
	}
	if data, err := os.ReadFile(filepath.Join(b.dir, "materials", stored)); err != nil || string(data) != "Paging maps virtual pages to physical frames." {
		t.Fatalf("b's copy of the original: %q %v", data, err)
	}
	texts, err := b.us.MaterialTexts(ctx, course, []int64{paging.ID})
	if err != nil || len(texts) != 1 {
		t.Fatalf("b reads the material's text: %v %v", texts, err)
	}
	if out := b.run(g, token); out != Unchanged {
		t.Fatalf("second sync of b: %s", out)
	}

	// A change on one side travels to the other.
	b.course("자료구조")
	if out := b.run(g, token); out != Uploaded {
		t.Fatalf("b after a change: %s", out)
	}
	if out := a.run(g, token); out != Downloaded {
		t.Fatalf("a after b's change: %s", out)
	}
	if got := a.courses(); !slices.Equal(got, []string{"운영체제", "자료구조"}) {
		t.Fatalf("a's courses: %v", got)
	}
	// The pulled data shows up as a change of nothing: the next sync is idle.
	if out := a.run(g, token); out != Unchanged {
		t.Fatalf("a after pulling: %s", out)
	}

	// A deleted material's original leaves Drive (for the trash) and, once
	// old enough, the other device.
	if err := a.svc.DeleteMaterial(ctx, a.us, paging.ID); err != nil {
		t.Fatal(err)
	}
	if out := a.run(g, token); out != Uploaded {
		t.Fatalf("a after deleting: %s", out)
	}
	if _, ok := g.Path("Mentora/materials/" + stored); ok {
		t.Fatal("the deleted material's original is still in Drive")
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(b.dir, "materials", stored), old, old); err != nil {
		t.Fatal(err)
	}
	if out := b.run(g, token); out != Downloaded {
		t.Fatalf("b after a's delete: %s", out)
	}
	if _, err := os.Stat(filepath.Join(b.dir, "materials", stored)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("b kept the deleted original: %v", err)
	}
	// The key stayed where it was saved.
	if keys, _ := b.us.Keys(ctx); len(keys) != 0 {
		t.Fatalf("b got a's keys: %v", keys)
	}
}

func TestSyncConflictKeepsTheLaterSideAndACopyOfTheOther(t *testing.T) {
	g := gdrivetest.New(t)
	token := connect(t, g)
	a, b := newDevice(t, "desk-a"), newDevice(t, "desk-b")
	a.course("base")
	a.run(g, token)
	b.run(g, token)

	// Both change; b's change is the later one.
	a.course("from-a")
	a.changedAt(1_000_000)
	b.course("from-b")
	b.changedAt(2_000_000)
	if out := a.run(g, token); out != Uploaded {
		t.Fatalf("a: %s", out)
	}
	if out := b.run(g, token); out != KeptLocal {
		t.Fatalf("b: %s", out)
	}
	conflicts := g.Files(mustFile(t, g, "Mentora/conflicts").ID)
	if len(conflicts) != 1 {
		t.Fatalf("conflicts: %v", conflicts)
	}
	for name, f := range conflicts {
		if !strings.Contains(name, "desk-a") {
			t.Errorf("conflict copy %q does not name a", name)
		}
		remoteDB(t, g, f.ID, func(db *sql.DB) {
			if count(t, db, `SELECT count(*) FROM courses WHERE name = 'from-a'`) != 1 {
				t.Error("the conflict copy lacks a's change")
			}
		})
	}
	if out := a.run(g, token); out != Downloaded {
		t.Fatalf("a after the conflict: %s", out)
	}
	if got := a.courses(); !slices.Equal(got, []string{"base", "from-b"}) {
		t.Fatalf("a's courses: %v", got)
	}

	// Now the Drive copy is the later one: b's own change is kept as a copy.
	a.course("a-late")
	a.changedAt(3_000_000)
	b.course("b-early")
	b.changedAt(2_500_000)
	a.run(g, token)
	if out := b.run(g, token); out != KeptRemote {
		t.Fatalf("b: %s", out)
	}
	if got := b.courses(); !slices.Equal(got, []string{"a-late", "base", "from-b"}) {
		t.Fatalf("b's courses: %v", got)
	}
	conflicts = g.Files(mustFile(t, g, "Mentora/conflicts").ID)
	found := false
	for name, f := range conflicts {
		if strings.Contains(name, "desk-b") {
			found = true
			remoteDB(t, g, f.ID, func(db *sql.DB) {
				if count(t, db, `SELECT count(*) FROM courses WHERE name = 'b-early'`) != 1 {
					t.Error("the conflict copy lacks b's change")
				}
			})
		}
	}
	if !found {
		t.Fatalf("no conflict copy of b: %v", conflicts)
	}
}

func TestSyncOfANewDeviceWithItsOwnData(t *testing.T) {
	g := gdrivetest.New(t)
	token := connect(t, g)
	a := newDevice(t, "desk-a")
	a.course("from-a")
	a.changedAt(1_000_000)
	a.run(g, token)

	c := newDevice(t, "desk-c")
	c.course("from-c")
	c.changedAt(2_000_000)
	if out := c.run(g, token); out != KeptLocal {
		t.Fatalf("c: %s", out)
	}
	if len(g.Files(mustFile(t, g, "Mentora/conflicts").ID)) != 1 {
		t.Fatal("a's data was replaced without a copy")
	}
}

func TestSyncWaitsForRunningJobs(t *testing.T) {
	g := gdrivetest.New(t)
	token := connect(t, g)
	a := newDevice(t, "desk-a")
	course := a.course("OS")
	a.job(course, "queued", "", "")
	if _, err := a.sync.Run(context.Background(), g.NewDrive(token)); !errors.Is(err, ErrJobsActive) {
		t.Fatalf("Run with a queued job: %v", err)
	}
	if _, ok := g.Path("Mentora"); ok {
		t.Fatal("the sync touched Drive")
	}
}

func TestPullStopsWhenTheDeviceChangedMeanwhile(t *testing.T) {
	g := gdrivetest.New(t)
	token := connect(t, g)
	a, b := newDevice(t, "desk-a"), newDevice(t, "desk-b")
	a.course("from-a")
	a.run(g, token)
	st, err := b.sync.state(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b.course("typed during the sync")
	path := filepath.Join(t.TempDir(), "copy.db")
	data := mustFile(t, g, "Mentora/mentora-data.db")
	if err := os.WriteFile(path, g.Content(data.ID), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := b.sync.importData(context.Background(), path, st.Rev, data.MD5, 0); !errors.Is(err, ErrChanged) {
		t.Fatalf("importData: %v", err)
	}
	if got := b.courses(); !slices.Equal(got, []string{"typed during the sync"}) {
		t.Fatalf("b's courses: %v", got)
	}
}

func TestPullTakesOnlyStoredNamesFromTheCopy(t *testing.T) {
	g := gdrivetest.New(t)
	token := connect(t, g)
	a, b := newDevice(t, "desk-a"), newDevice(t, "desk-b")
	course := a.course("OS")
	a.material(course, "a.txt", "Paging maps virtual pages to frames.")
	// A copy someone edited: a material whose original is a path.
	if _, err := a.db.Exec(`INSERT INTO materials (user_id, course_id, name, kind, file, size, pages, text_pages, chars, tokens, text, created_at)
		VALUES (?, ?, 'evil', 'text', '../../outside.txt', 1, 0, 0, 1, 1, 'x', 0)`, a.user.ID, course); err != nil {
		t.Fatal(err)
	}
	a.run(g, token)
	if out := b.run(g, token); out != Downloaded {
		t.Fatalf("b: %s", out)
	}
	var files []string
	rows, err := b.db.Query(`SELECT file FROM materials`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	if len(files) != 1 || !storedName.MatchString(files[0]) {
		t.Fatalf("b's materials: %q", files)
	}
	var trusted int
	if err := b.db.QueryRow(`PRAGMA trusted_schema`).Scan(&trusted); err != nil || trusted != 1 {
		t.Fatalf("trusted_schema after the import: %d %v", trusted, err)
	}
}

// The course information and the plan travel with the course; a pending
// syllabus upload and its picture stay on the device that has it.
func TestSyncCarriesCourseInformationAndThePlan(t *testing.T) {
	g := gdrivetest.New(t)
	token := connect(t, g)
	ctx := context.Background()
	a := newDevice(t, "desk-a")
	course := a.course("운영체제")
	info := store.Syllabus{
		CourseInfo: store.CourseInfo{Code: "SMP2010-01", Professor: "김표본", Importance: 5, Overview: "개요", Grading: []store.Grade{{Name: "중간", Weight: 40}}, Meetings: []store.Meeting{{Weekday: 2, Start: "10:30", End: "11:45"}}},
		Weeks:      []store.Week{{Week: 1, Topic: "프로세스"}},
		Events:     []store.Event{{Kind: "exam", Title: "중간고사", Date: "2030-04-20", ScopeFrom: 1, ScopeTo: 1}},
	}
	if err := a.svc.SaveCourse(ctx, a.us, course, info); err != nil {
		t.Fatal(err)
	}
	if err := a.svc.SaveTime(ctx, a.us, store.PlannerSettings{DayStart: 600, DayEnd: 1200, DailyMax: 90}, []store.Block{{Label: "잠", Kind: "sleep", Days: 127, Start: 1380, End: 420}}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.ApplyPlan(ctx, a.us, "2030-04-01", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := a.us.AddImport(ctx, course, store.Import{Name: "timetable.png", Kind: "image", MediaType: "image/png", Data: []byte("picture"), Tokens: 1}); err != nil {
		t.Fatal(err)
	}
	if out := a.run(g, token); out != Uploaded {
		t.Fatalf("a: %s", out)
	}
	remoteDB(t, g, mustFile(t, g, "Mentora/mentora-data.db").ID, func(db *sql.DB) {
		if got := count(t, db, `SELECT count(*) FROM course_imports`); got != 0 {
			t.Errorf("an upload waiting to be read went to Drive: %d", got)
		}
	})

	b := newDevice(t, "desk-b")
	if out := b.run(g, token); out != Downloaded {
		t.Fatalf("b: %s", out)
	}
	home, err := b.svc.CourseHome(ctx, b.us, course)
	if err != nil || home.Info.Importance != 5 || home.Info.Code != "SMP2010-01" || home.Info.Professor != "김표본" ||
		len(home.Weeks) != 1 || len(home.Events) != 1 || home.Events[0].Date != "2030-04-20" {
		t.Fatalf("b's course: %+v %v", home, err)
	}
	blocks, _ := b.us.Blocks(ctx)
	settings, _ := b.us.PlannerSettings(ctx)
	items, _ := b.us.PlanItems(ctx, "2030-04-01", "2030-04-30")
	if len(blocks) != 1 || settings.DailyMax != 90 || len(items) == 0 {
		t.Fatalf("b's planner: %+v %+v %d items", blocks, settings, len(items))
	}
	// A change to the plan on b is a change to sync.
	if err := b.us.SetDone(ctx, items[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if out := b.run(g, token); out != Uploaded {
		t.Fatalf("b after checking off: %s", out)
	}
}

// Lecture notes, their versions and page-mapped blocks, and the memories of
// the course and of every course travel, with what the AI keeps of them.
func TestSyncCarriesLectureNotes(t *testing.T) {
	g := gdrivetest.New(t)
	token := connect(t, g)
	ctx := context.Background()
	a := newDevice(t, "desk-a")
	course := a.course("통계학")
	pdf := a.material(course, "week6.txt", "Standard error and sampling, week 6 of the lecture.")
	for _, m := range []store.Memory{
		{CourseID: course, Kind: "note_rule", Text: "용어는 영어 병기", Source: "user", Enabled: true, Locked: true},
		{Kind: "other", Text: "답은 짧게", Source: "chat", Enabled: false},
		{CourseID: course, Kind: "concept", Concept: "표준오차", Level: "confused", Text: "표본분포와 헷갈림", Source: "exam", Enabled: true,
			Evidence: []store.MemoryRef{{Kind: "exam", ID: 3, Exam: 2, Label: "2024 기말 3번", At: 9}}},
	} {
		if _, err := a.us.AddMemory(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	note, err := a.us.CreateLectureNote(ctx, pdf.ID, 2, "anthropic", "용어는 영어 병기", store.NoteFormatPages, func(tenant.DB, int64) (int64, error) { return 0, nil })
	if err != nil {
		t.Fatal(err)
	}
	blocks := []store.NoteBlock{{PageFrom: 1, PageTo: 1, Skipped: "표지"}, {PageFrom: 2, PageTo: 2, Markdown: "## 표준오차\n\n**표본 크기**가 커지면 줄어든다."}}
	if _, err := a.us.AddNotePart(ctx, note.ID, 1, store.NotePart{Title: "표본 오차", Blocks: blocks, PagesDone: 2}); err != nil {
		t.Fatal(err)
	}
	if out := a.run(g, token); out != Uploaded {
		t.Fatalf("a: %s", out)
	}

	b := newDevice(t, "desk-b")
	if out := b.run(g, token); out != Downloaded {
		t.Fatalf("b: %s", out)
	}
	notes, err := b.us.LectureNotes(ctx, pdf.ID)
	if err != nil || len(notes) != 1 || notes[0].Title != "표본 오차" || notes[0].PagesDone != 2 || notes[0].FinishedAt == 0 {
		t.Fatalf("b's notes: %+v %v", notes, err)
	}
	got, err := b.us.NoteBlocks(ctx, notes[0].ID)
	if err != nil || fmt.Sprint(got) != fmt.Sprint(blocks) {
		t.Fatalf("b's blocks: %+v %v", got, err)
	}
	list, err := b.us.Memories(ctx, course)
	if err != nil || len(list) != 2 || list[0].Text != "용어는 영어 병기" || list[0].Kind != "note_rule" || !list[0].Enabled || !list[0].Locked {
		t.Fatalf("b's course memories: %+v %v", list, err)
	}
	if c := list[1]; c.Concept != "표준오차" || c.Level != "confused" || c.Source != "exam" || c.Locked || len(c.Evidence) != 1 || c.Evidence[0].Label != "2024 기말 3번" || c.Evidence[0].Exam != 2 {
		t.Fatalf("b's concept: %+v", c)
	}
	if list, err := b.us.Memories(ctx, 0); err != nil || len(list) != 1 || list[0].Text != "답은 짧게" || list[0].Source != "chat" || list[0].Enabled || list[0].Locked {
		t.Fatalf("b's memories for every course: %+v %v", list, err)
	}
}

// A copy from before the AI kept the memory brings memories the student
// wrote or accepted: they come locked. The AI keeping the memory goes on
// from the conversations that came, without reading them.
func TestPullOfACopyBeforeTheAIKeptTheMemory(t *testing.T) {
	g := gdrivetest.New(t)
	token := connect(t, g)
	ctx := context.Background()
	a := newDevice(t, "desk-a")
	course := a.course("통계학")
	pdf := a.material(course, "week6.txt", "Standard error and sampling, week 6 of the lecture.")
	if _, err := a.us.AddMemory(ctx, store.Memory{CourseID: course, Kind: "exam", Text: "자료 밖도 출제", Source: "transcript", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	session, err := a.us.CreateChatSession(ctx, pdf.ID, 1, "s")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.us.AddChatMessage(ctx, session.ID, store.ChatMessage{Role: "user", Text: "q"}, "q"); err != nil {
		t.Fatal(err)
	}
	answer, err := a.us.AddChatMessage(ctx, session.ID, store.ChatMessage{Role: "assistant", Text: "a"}, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, column := range []string{"locked", "evidence", "level", "concept"} {
		if _, err := a.db.Exec(`ALTER TABLE memories DROP COLUMN ` + column); err != nil {
			t.Fatal(err)
		}
	}
	if out := a.run(g, token); out != Uploaded {
		t.Fatalf("a: %s", out)
	}
	b := newDevice(t, "desk-b")
	if out := b.run(g, token); out != Downloaded {
		t.Fatalf("b: %s", out)
	}
	if list, err := b.us.Memories(ctx, course); err != nil || len(list) != 1 || !list[0].Locked || list[0].Source != "transcript" {
		t.Fatalf("b's memories: %+v %v", list, err)
	}
	if st, err := b.us.MemoryState(ctx); err != nil || !st.Auto || st.ChatSeen != answer.ID {
		t.Fatalf("b's memory state: %+v %v", st, err)
	}
}

// A copy from a version of the app before course numbers still brings the
// course information it has.
func TestPullOfACopyWithoutCourseNumbers(t *testing.T) {
	g := gdrivetest.New(t)
	token := connect(t, g)
	ctx := context.Background()
	a := newDevice(t, "desk-a")
	course := a.course("운영체제")
	if err := a.svc.SaveCourse(ctx, a.us, course, store.Syllabus{CourseInfo: store.CourseInfo{Code: "SMP2010-01", Overview: "개요", Importance: 3}}); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{`ALTER TABLE course_info DROP COLUMN code`, `ALTER TABLE course_info DROP COLUMN professor`} {
		if _, err := a.db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	if out := a.run(g, token); out != Uploaded {
		t.Fatalf("a: %s", out)
	}
	b := newDevice(t, "desk-b")
	if out := b.run(g, token); out != Downloaded {
		t.Fatalf("b: %s", out)
	}
	home, err := b.svc.CourseHome(ctx, b.us, course)
	if err != nil || home.Info.Overview != "개요" || home.Info.Code != "" {
		t.Fatalf("b's course: %+v %v", home.Info, err)
	}
}

// Class transcripts and their placed paragraphs travel with the course.
func TestSyncCarriesTranscripts(t *testing.T) {
	g := gdrivetest.New(t)
	token := connect(t, g)
	ctx := context.Background()
	a := newDevice(t, "desk-a")
	course := a.course("운영체제")
	m := a.material(course, "week1.txt", "Processes and threads, week 1 of the lecture.")
	paragraphs := []store.TranscriptParagraph{
		{Seq: 1, Start: 1000, End: 9000, Text: "PCB 구성은 시험에 나옵니다", Page: 1, Kind: "exam", Decided: "text", From: 1, To: 1},
		{Seq: 2, Start: -1, End: -1, Text: "리눅스를 처음 깔았을 때 이야기", Page: 1, Kind: "extra", Decided: "pending", From: 1, To: 2},
	}
	tr, err := a.us.AddTranscript(ctx, store.NewTranscript{Materials: []int64{m.ID}, Name: "1주차.srt", Format: "srt", RollCalls: 1, Names: 5, Masked: 1, Paragraphs: paragraphs})
	if err != nil {
		t.Fatal(err)
	}
	if out := a.run(g, token); out != Uploaded {
		t.Fatalf("a: %s", out)
	}

	b := newDevice(t, "desk-b")
	if out := b.run(g, token); out != Downloaded {
		t.Fatalf("b: %s", out)
	}
	got, err := b.us.Transcript(ctx, tr.ID)
	if err != nil || got.Name != "1주차.srt" || got.Names != 5 || got.Paragraphs != 2 || got.Pending != 1 || len(got.Materials) != 1 || got.Materials[0].ID != m.ID {
		t.Fatalf("b's transcript: %+v %v", got, err)
	}
	// The paragraph kept as 'exam' (a kind since removed) travels as it is
	// and reads as what its page explains.
	paragraphs[0].Kind = "explain"
	items, err := b.us.TranscriptParagraphs(ctx, tr.ID, false)
	if err != nil || fmt.Sprint(items) != fmt.Sprint(paragraphs) {
		t.Fatalf("b's paragraphs: %+v %v", items, err)
	}
}

// A copy from a version of the app before memories brings the note rules and
// the note on off-material questions of its courses as memories, one a line.
func TestPullOfACopyWithCourseSettings(t *testing.T) {
	g := gdrivetest.New(t)
	token := connect(t, g)
	ctx := context.Background()
	a := newDevice(t, "desk-a")
	course := a.course("통계학")
	other := a.course("운영체제")
	for _, stmt := range []string{
		`DROP TABLE memories`,
		`CREATE TABLE course_settings (user_id INTEGER NOT NULL, course_id INTEGER NOT NULL, note_rules TEXT NOT NULL DEFAULT '',
			updated_at INTEGER NOT NULL, off_material TEXT NOT NULL DEFAULT '', PRIMARY KEY (user_id, course_id))`,
	} {
		if _, err := a.db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.db.Exec(`INSERT INTO course_settings VALUES (?, ?, ?, 5, ?), (?, ?, '', 6, '')`,
		a.user.ID, course, "- 용어는 영어 병기\n\n시험에 나온다고 한 곳 표시", "자료 밖 내용도 출제됨", a.user.ID, other); err != nil {
		t.Fatal(err)
	}
	if out := a.run(g, token); out != Uploaded {
		t.Fatalf("a: %s", out)
	}

	b := newDevice(t, "desk-b")
	if out := b.run(g, token); out != Downloaded {
		t.Fatalf("b: %s", out)
	}
	list, err := b.us.Memories(ctx, course)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range list {
		got = append(got, m.Kind+": "+m.Text)
		if m.Source != "user" || !m.Enabled || !m.Locked || m.UpdatedAt != 5 {
			t.Errorf("memory: %+v", m)
		}
	}
	slices.Sort(got)
	if want := []string{"exam: 자료 밖 내용도 출제됨", "note_rule: 시험에 나온다고 한 곳 표시", "note_rule: 용어는 영어 병기"}; !slices.Equal(got, want) {
		t.Fatalf("b's memories: %q, want %q", got, want)
	}
	if list, err := b.us.Memories(ctx, other); err != nil || len(list) != 0 {
		t.Fatalf("the other course: %+v %v", list, err)
	}
}

// The chats travel with their lecture: a branch whose parent was deleted
// still reads the parent's kept messages on the other device, and pictures
// come along.
func TestSyncCarriesChatsWithTheirBranches(t *testing.T) {
	g := gdrivetest.New(t)
	token := connect(t, g)
	ctx := context.Background()
	a := newDevice(t, "desk-a")
	course := a.course("통계")
	m := a.material(course, "week6.txt", "Standard error shrinks with the square root of n.")
	root, err := a.us.CreateChatSession(ctx, m.ID, 1, "root")
	if err != nil {
		t.Fatal(err)
	}
	say := func(session int64, role, text string, attachments ...store.ChatAttachment) store.ChatMessage {
		msg, err := a.us.AddChatMessage(ctx, session, store.ChatMessage{Role: role, Text: text, Attachments: attachments}, text)
		if err != nil {
			t.Fatal(err)
		}
		return msg
	}
	say(root.ID, "user", "q1", store.ChatAttachment{Kind: "image", Source: "pdf", Page: 1, MediaType: "image/png", Data: []byte("\x89PNG\r\n\x1a\npicture")})
	a1 := say(root.ID, "assistant", "a1")
	branch, err := a.us.BranchChatSession(ctx, root.ID, a1.ID, "branch")
	if err != nil {
		t.Fatal(err)
	}
	say(branch.ID, "user", "q2")
	if err := a.us.DeleteChatSession(ctx, root.ID); err != nil {
		t.Fatal(err)
	}
	if out := a.run(g, token); out != Uploaded {
		t.Fatalf("a: %s", out)
	}

	b := newDevice(t, "desk-b")
	if out := b.run(g, token); out != Downloaded {
		t.Fatalf("b: %s", out)
	}
	list, err := b.us.ChatSessions(ctx, m.ID)
	if err != nil || len(list) != 1 || list[0].ID != branch.ID || list[0].ParentID != 0 {
		t.Fatalf("b's sessions: %+v %v", list, err)
	}
	_, inherited, own, err := b.us.ChatContext(ctx, branch.ID, true)
	if err != nil || len(inherited) != 2 || inherited[1].Text != "a1" || len(own) != 1 || own[0].Text != "q2" {
		t.Fatalf("b's branch: %+v %+v %v", inherited, own, err)
	}
	if pics := inherited[0].Attachments; len(pics) != 1 || string(pics[0].Data) != "\x89PNG\r\n\x1a\npicture" {
		t.Fatalf("b's picture: %+v", pics)
	}
}
