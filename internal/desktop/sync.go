package desktop

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	_ "modernc.org/sqlite" // the database copies are opened on their own

	"harness/internal/desktop/gdrive"
	"harness/internal/study"
)

// The app's folder in Drive:
//
//	Mentora/
//	  mentora-data.db   the synced data: courses, materials (with their text), finished jobs
//	  materials/        the uploaded originals, under their stored names
//	  notes/            the notes of each finished job as Markdown, for reading in Drive
//	  conflicts/        the side that lost a conflict, as a database like mentora-data.db
//
// The database copy is the truth; the notes are an export. API keys, sessions
// and widget tokens never leave the device.
const (
	appFolder       = "Mentora"
	dataFile        = "mentora-data.db"
	materialsFolder = "materials"
	notesFolder     = "notes"
	conflictsFolder = "conflicts"

	// maxDataFile bounds a downloaded database copy.
	maxDataFile = 4 << 30
	// keepUnreferenced is how long an original nothing refers to is kept, so a
	// sync never removes the file of an upload that is still being stored.
	keepUnreferenced = 10 * time.Minute
)

var (
	// ErrJobsActive: a job is queued or running; its row would be copied half done.
	ErrJobsActive = errors.New("desktop: jobs are queued or running")
	// ErrChanged: the data changed on this device while the sync ran.
	ErrChanged = errors.New("desktop: data changed during the sync")
)

// syncSchema keeps the sync's own state in the app's database: rev counts the
// changes of the synced tables (kept by triggers, so no code can forget it),
// and the base columns say what this device and Drive last agreed on.
const syncSchema = `
CREATE TABLE IF NOT EXISTS desktop_sync (
    id         INTEGER PRIMARY KEY CHECK (id = 1),
    rev        INTEGER NOT NULL DEFAULT 0, -- changes of courses, materials and jobs so far
    changed_at INTEGER NOT NULL DEFAULT 0, -- Unix ms of the last such change
    base_rev   INTEGER NOT NULL DEFAULT 0, -- rev when this device and Drive last held the same data
    base_md5   TEXT NOT NULL DEFAULT '',   -- MD5 of the Drive copy then; '' when never synced
    folder_id  TEXT NOT NULL DEFAULT '',   -- the app's folder in Drive
    synced_at  INTEGER NOT NULL DEFAULT 0
);
INSERT OR IGNORE INTO desktop_sync (id) VALUES (1);
`

// syncedTables are the tables whose rows the sync carries. The columns named
// in importData must follow store/schema.sql and queue/schema.sql.
var syncedTables = []string{"courses", "materials", "jobs",
	"course_info", "course_weeks", "course_events", "course_changes", "blocked_times", "planner_settings", "plan_items",
	"lecture_notes", "lecture_note_blocks", "transcripts", "transcript_materials", "transcript_paragraphs",
	"chat_sessions", "chat_messages", "chat_attachments", "memories"}

// migratedTables are the synced tables of store/migrations (002_planner.sql,
// 003_lecture_notes.sql, 005_transcripts.sql, 006_chat.sql, 007_memory.sql,
// 012_transcript_materials.sql, and the columns
// later migrations added to them) in the order a pull inserts them (a row
// before the rows that refer to it), with their columns besides user_id.
// Uploads waiting to be read (course_imports) or sorted (inbox_items), the undo of the last
// automatic sorting (organize_undo) and of the last importance change (plan_undo), and how the AI
// keeps the memory (memory_state, memory_log: what it has read is of this device's past exam
// answers, which do not travel), stay on the device.
var migratedTables = []struct{ name, columns string }{
	{"course_info", "course_id, code, professor, overview, textbook, importance, grading, meetings, updated_at"},
	{"course_weeks", "course_id, week, date, topic, question, material_ids"},
	{"course_events", "id, course_id, kind, title, date, time, scope_from, scope_to, scope_text, minutes, created_at"},
	{"course_changes", "id, course_id, event_id, week, title, old_date, old_time, new_date, new_time, source, status, created_at, decided_at"},
	{"plan_items", "id, course_id, event_id, task, kind, title, date, start_min, end_min, done, done_at"},
	{"blocked_times", "id, label, kind, days, start_min, end_min, created_at"},
	{"planner_settings", "day_start, day_end, daily_max, unplaced, built_on, updated_at"},
	{"lecture_notes", "id, material_id, version, job_id, pages, pages_done, title, provider, model, rules, input_tokens, output_tokens, created_at, finished_at, format, outline"},
	{"lecture_note_blocks", "note_id, seq, page_from, page_to, markdown, skipped, tag"},
	{"transcripts", "id, material_id, name, format, roll_calls, names, masked, job_id, provider, model, input_tokens, output_tokens, created_at, finished_at"},
	{"transcript_materials", "transcript_id, position, material_id, first_page, pages"},
	{"transcript_paragraphs", "transcript_id, seq, start_ms, end_ms, text, page, kind, decided, page_from, page_to"},
	{"chat_sessions", "id, course_id, material_id, page, title, named, parent_id, branch_message_id, collapsed, deleted_at, created_at, updated_at"},
	{"chat_messages", "id, session_id, role, text, page, status, error, read_pages, cites, provider, model, input_tokens, output_tokens, created_at"},
	{"chat_attachments", "id, message_id, kind, source, page, text, media_type, data, size"},
	{"memories", "id, course_id, kind, concept, level, text, evidence, source, locked, enabled, created_at, updated_at"},
}

// oldNoteSettings turns the course settings of a copy made before memories
// (the note rules and the note on off-material questions) into memories of
// their course, one per line, as 007_memory.sql does. %s is the settings, as
// rows of (course_id, kind, value, updated_at).
const oldNoteSettings = `WITH RECURSIVE lines (course_id, kind, line, rest, at) AS (
    SELECT course_id, kind, '', value || char(10), updated_at FROM (%s)
    UNION ALL
    SELECT course_id, kind, substr(rest, 1, instr(rest, char(10)) - 1), substr(rest, instr(rest, char(10)) + 1), at
    FROM lines WHERE rest != ''
)
INSERT INTO memories (user_id, course_id, kind, text, source, locked, created_at, updated_at)
SELECT ?1, course_id, kind,
       CASE WHEN substr(trim(line), 1, 2) IN ('- ', '* ', '• ') THEN trim(substr(trim(line), 3)) ELSE trim(line) END,
       'user', 1, at, at
FROM lines WHERE trim(line) NOT IN ('', '-', '*', '•')`

// PrepareSync adds the sync's state and triggers to the app's database. It
// runs after the store and the queue created their tables.
func PrepareSync(db *sql.DB) error {
	stmts := syncSchema
	for _, table := range syncedTables {
		for _, event := range []string{"INSERT", "UPDATE", "DELETE"} {
			stmts += fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS desktop_sync_%[1]s_%[2]s AFTER %[3]s ON %[1]s BEGIN
    UPDATE desktop_sync SET rev = rev + 1, changed_at = CAST(unixepoch('subsec') * 1000 AS INTEGER) WHERE id = 1;
END;
`, table, strings.ToLower(event), event)
		}
	}
	if _, err := db.Exec(stmts); err != nil {
		return fmt.Errorf("desktop: sync schema: %w", err)
	}
	return nil
}

// Outcome is what a sync did.
type Outcome string

const (
	Unchanged  Outcome = "unchanged"   // both sides held the same data
	Uploaded   Outcome = "uploaded"    // this device's data went to Drive
	Downloaded Outcome = "downloaded"  // Drive's data replaced this device's
	KeptLocal  Outcome = "kept_local"  // both changed; this device's was newer, Drive's went to conflicts/
	KeptRemote Outcome = "kept_remote" // both changed; Drive's was newer, this device's went to conflicts/
)

// Syncer copies the app's data between its database and its Drive folder.
// Runs must not overlap; DriveSync sees to that.
type Syncer struct {
	DB     *sql.DB
	UserID int64 // the app's one account
	// Materials is the directory of the uploaded originals.
	Materials string
	// Temp is where database copies are written; it must be on a local disk.
	Temp string
	// Device names this computer in Drive (conflict copies, properties).
	Device string
}

type syncState struct {
	Rev, ChangedAt, BaseRev int64
	BaseMD5, FolderID       string
	SyncedAt                int64
}

func (s *Syncer) state(ctx context.Context) (syncState, error) {
	var st syncState
	err := s.DB.QueryRowContext(ctx, `SELECT rev, changed_at, base_rev, base_md5, folder_id, synced_at FROM desktop_sync WHERE id = 1`).
		Scan(&st.Rev, &st.ChangedAt, &st.BaseRev, &st.BaseMD5, &st.FolderID, &st.SyncedAt)
	return st, err
}

// SyncedAt is when the last sync finished, or 0.
func (s *Syncer) SyncedAt(ctx context.Context) (int64, error) {
	st, err := s.state(ctx)
	return st.SyncedAt, err
}

// Forget drops what the device knew about a Drive copy. The next sync, with
// whatever account, starts as a first one.
func (s *Syncer) Forget(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE desktop_sync SET base_rev = 0, base_md5 = '', folder_id = '', synced_at = 0 WHERE id = 1`)
	return err
}

// ActiveJobs reports whether a job is queued or running.
func (s *Syncer) ActiveJobs(ctx context.Context) (bool, error) {
	var active bool
	err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM jobs WHERE status IN ('queued', 'running'))`).Scan(&active)
	return active, err
}

type plan int

const (
	planNothing plan = iota
	planPush
	planPull
	planKeepLocal
	planKeepRemote
)

// decide compares this device's data and the Drive copy with what they were
// at the last sync. A side that changed alone wins; when both changed, the
// later change wins and the other side is kept as a conflict copy.
func decide(st syncState, empty bool, remote *gdrive.File) plan {
	if remote == nil {
		return planPush
	}
	if st.BaseMD5 == "" {
		// Never synced with this copy: a new device takes it, a device with
		// data of its own has a conflict.
		if empty {
			return planPull
		}
		return conflict(st, remote)
	}
	localChanged := st.Rev != st.BaseRev
	remoteChanged := remote.MD5 != st.BaseMD5
	switch {
	case !localChanged && !remoteChanged:
		return planNothing
	case localChanged && !remoteChanged:
		return planPush
	case !localChanged && remoteChanged:
		return planPull
	}
	return conflict(st, remote)
}

func conflict(st syncState, remote *gdrive.File) plan {
	if st.ChangedAt >= changedAt(remote) {
		return planKeepLocal
	}
	return planKeepRemote
}

// changedAt is when the data in a Drive copy last changed on the device that
// uploaded it.
func changedAt(f *gdrive.File) int64 {
	n, _ := strconv.ParseInt(f.AppProperties["changedAt"], 10, 64)
	return n
}

type folders struct{ root, materials, notes, conflicts string }

// Run syncs once with the Drive behind d.
func (s *Syncer) Run(ctx context.Context, d *gdrive.Drive) (Outcome, error) {
	active, err := s.ActiveJobs(ctx)
	if err != nil {
		return "", err
	}
	if active {
		return "", ErrJobsActive
	}
	st, err := s.state(ctx)
	if err != nil {
		return "", err
	}
	dirs, err := s.folders(ctx, d, st.FolderID)
	if err != nil {
		return "", err
	}
	remote, err := remoteData(ctx, d, dirs.root)
	if err != nil {
		return "", err
	}
	var empty bool
	if err := s.DB.QueryRowContext(ctx, `SELECT NOT EXISTS (SELECT 1 FROM courses) AND NOT EXISTS (SELECT 1 FROM jobs)`).Scan(&empty); err != nil {
		return "", err
	}
	switch decide(st, empty, remote) {
	case planNothing:
		_, err := s.DB.ExecContext(ctx, `UPDATE desktop_sync SET synced_at = ? WHERE id = 1`, time.Now().UnixMilli())
		return Unchanged, err
	case planPush:
		return Uploaded, s.push(ctx, d, dirs, remote)
	case planPull:
		return Downloaded, s.pull(ctx, d, dirs, remote, st.Rev)
	case planKeepLocal:
		name := conflictName(changedAt(remote), remote.AppProperties["device"])
		if _, err := d.Copy(ctx, remote.ID, gdrive.File{Name: name, Parents: []string{dirs.conflicts}}); err != nil {
			return "", err
		}
		return KeptLocal, s.push(ctx, d, dirs, remote)
	default:
		if err := s.saveConflict(ctx, d, dirs, st); err != nil {
			return "", err
		}
		return KeptRemote, s.pull(ctx, d, dirs, remote, st.Rev)
	}
}

func conflictName(at int64, device string) string {
	return fmt.Sprintf("mentora-data conflict %s %s.db", time.UnixMilli(at).Format("2006-01-02 150405"), cleanName(device, 60))
}

// folders finds the app's folders, making the ones that are missing. The
// app sees only folders it made (drive.file), so a name is enough.
func (s *Syncer) folders(ctx context.Context, d *gdrive.Drive, saved string) (folders, error) {
	var dirs folders
	if saved != "" {
		f, err := d.Get(ctx, saved)
		var apiErr *gdrive.APIError
		switch {
		case err == nil && !f.Trashed && f.MimeType == gdrive.FolderType:
			dirs.root = f.ID
		case err == nil, errors.As(err, &apiErr) && apiErr.Status == 404:
		default:
			return folders{}, err
		}
	}
	if dirs.root == "" {
		root, err := folder(ctx, d, appFolder, "root")
		if err != nil {
			return folders{}, err
		}
		if _, err := s.DB.ExecContext(ctx, `UPDATE desktop_sync SET folder_id = ? WHERE id = 1`, root); err != nil {
			return folders{}, err
		}
		dirs.root = root
	}
	for name, id := range map[string]*string{materialsFolder: &dirs.materials, notesFolder: &dirs.notes, conflictsFolder: &dirs.conflicts} {
		var err error
		if *id, err = folder(ctx, d, name, dirs.root); err != nil {
			return folders{}, err
		}
	}
	return dirs, nil
}

// folder returns the folder called name in parent ("root": the top of My
// Drive), making it if there is none. Of several, every device takes the same.
func folder(ctx context.Context, d *gdrive.Drive, name, parent string) (string, error) {
	files, err := d.List(ctx, fmt.Sprintf("name = %s and mimeType = %s and %s in parents and trashed = false",
		gdrive.Quote(name), gdrive.Quote(gdrive.FolderType), gdrive.Quote(parent)))
	if err != nil {
		return "", err
	}
	if len(files) > 0 {
		return slices.MinFunc(files, func(a, b gdrive.File) int { return strings.Compare(a.ID, b.ID) }).ID, nil
	}
	if parent == "root" {
		parent = ""
	}
	f, err := d.CreateFolder(ctx, name, parent)
	return f.ID, err
}

// remoteData returns the database copy in the app's folder, or nil.
func remoteData(ctx context.Context, d *gdrive.Drive, root string) (*gdrive.File, error) {
	files, err := d.List(ctx, fmt.Sprintf("name = %s and %s in parents and trashed = false", gdrive.Quote(dataFile), gdrive.Quote(root)))
	if err != nil || len(files) == 0 {
		return nil, err
	}
	latest := slices.MaxFunc(files, func(a, b gdrive.File) int { return strings.Compare(a.ModifiedTime, b.ModifiedTime) })
	return &latest, nil
}

func randomHex() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("desktop: secure random source unavailable")
	}
	return hex.EncodeToString(b[:])
}

// snapshot writes the synced data to a new database file, without anything
// that stays on the device, and returns its path and the state it was taken
// at. A change made while it is taken shows up as a change at the next sync.
func (s *Syncer) snapshot(ctx context.Context) (string, syncState, error) {
	st, err := s.state(ctx)
	if err != nil {
		return "", syncState{}, err
	}
	path := filepath.Join(s.Temp, "sync-"+randomHex()+".db")
	if _, err := s.DB.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		return "", syncState{}, fmt.Errorf("desktop: copy database: %w", err)
	}
	err = withDB(path, func(db *sql.DB) error {
		stmts := []string{
			`DELETE FROM sessions`, `DELETE FROM api_tokens`, `DELETE FROM provider_keys`,
			`DELETE FROM jobs WHERE status NOT IN ('done', 'failed')`,
			`DELETE FROM course_imports`, `DELETE FROM inbox_items`, `DELETE FROM organize_undo`, `DELETE FROM plan_undo`,
		}
		for _, table := range syncedTables {
			for _, event := range []string{"insert", "update", "delete"} {
				stmts = append(stmts, fmt.Sprintf(`DROP TRIGGER IF EXISTS desktop_sync_%s_%s`, table, event))
			}
		}
		stmts = append(stmts, `DROP TABLE IF EXISTS desktop_sync`, `PRAGMA journal_mode = DELETE`, `VACUUM`)
		for _, stmt := range stmts {
			if _, err := db.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		os.Remove(path)
		return "", syncState{}, fmt.Errorf("desktop: clean database copy: %w", err)
	}
	return path, st, nil
}

// withDB opens the database file at path on its own for f.
func withDB(path string, f func(*sql.DB) error) error {
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(0)")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	return f(db)
}

// push uploads this device's data. remote is the copy it replaces, or nil.
func (s *Syncer) push(ctx context.Context, d *gdrive.Drive, dirs folders, remote *gdrive.File) error {
	path, st, err := s.snapshot(ctx)
	if err != nil {
		return err
	}
	defer os.Remove(path)
	refs, err := pushMaterials(ctx, d, dirs.materials, path, s.Materials)
	if err != nil {
		return err
	}
	if err := pushNotes(ctx, d, dirs.notes, path); err != nil {
		return err
	}
	props := map[string]string{"changedAt": strconv.FormatInt(st.ChangedAt, 10), "device": cleanName(s.Device, 60)}
	var sum string
	if remote == nil {
		sum, err = uploadFile(ctx, d, path, gdrive.File{Name: dataFile, Parents: []string{dirs.root}, AppProperties: props}, "")
	} else {
		sum, err = uploadFile(ctx, d, path, gdrive.File{AppProperties: props}, remote.ID)
	}
	if err != nil {
		return err
	}
	// Originals the uploaded data no longer refers to go to the Drive trash.
	for name, id := range refs.unreferenced {
		if err := d.Trash(ctx, id); err != nil {
			return err
		}
		log.Printf("desktop: sync: moved an unused original to the Drive trash (%s)", name)
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE desktop_sync SET base_rev = ?, base_md5 = ?, synced_at = ? WHERE id = 1`, st.Rev, sum, time.Now().UnixMilli())
	return err
}

// saveConflict uploads this device's data, with its originals, to the
// conflicts folder before Drive's data replaces it.
func (s *Syncer) saveConflict(ctx context.Context, d *gdrive.Drive, dirs folders, st syncState) error {
	path, _, err := s.snapshot(ctx)
	if err != nil {
		return err
	}
	defer os.Remove(path)
	if _, err := pushMaterials(ctx, d, dirs.materials, path, s.Materials); err != nil {
		return err
	}
	_, err = uploadFile(ctx, d, path, gdrive.File{Name: conflictName(st.ChangedAt, s.Device), Parents: []string{dirs.conflicts}}, "")
	return err
}

// uploadFile uploads the file at path as a new file (id empty) or as the new
// content of file id, and returns the MD5 of what it sent.
func uploadFile(ctx context.Context, d *gdrive.Drive, path string, meta gdrive.File, id string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	sum := md5.New()
	body := io.TeeReader(f, sum)
	if id == "" {
		_, err = d.Create(ctx, meta, body, info.Size())
	} else {
		_, err = d.Update(ctx, id, meta, body, info.Size())
	}
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

var storedName = regexp.MustCompile(`^[0-9a-f]{32}$`)

// materialFiles returns the stored names of the originals a database refers to.
func materialFiles(ctx context.Context, db *sql.DB) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT file FROM materials`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		if storedName.MatchString(name) {
			files[name] = true
		}
	}
	return files, rows.Err()
}

type materialRefs struct {
	// unreferenced are the originals in Drive the database does not refer to,
	// by name, with their file IDs.
	unreferenced map[string]string
}

// pushMaterials uploads the originals the database copy at path refers to and
// Drive does not have yet.
func pushMaterials(ctx context.Context, d *gdrive.Drive, dir, path, local string) (materialRefs, error) {
	var refs map[string]bool
	if err := withDB(path, func(db *sql.DB) (err error) { refs, err = materialFiles(ctx, db); return err }); err != nil {
		return materialRefs{}, err
	}
	remote, err := d.List(ctx, gdrive.Quote(dir)+" in parents and trashed = false")
	if err != nil {
		return materialRefs{}, err
	}
	out := materialRefs{unreferenced: map[string]string{}}
	have := map[string]bool{}
	for _, f := range remote {
		have[f.Name] = true
		if !refs[f.Name] {
			out.unreferenced[f.Name] = f.ID
		}
	}
	root, err := os.OpenRoot(local)
	if err != nil {
		return materialRefs{}, err
	}
	defer root.Close()
	for name := range refs {
		if have[name] {
			continue
		}
		if err := uploadMaterial(ctx, d, root, name, dir); err != nil {
			return materialRefs{}, err
		}
	}
	return out, nil
}

func uploadMaterial(ctx context.Context, d *gdrive.Drive, root *os.Root, name, dir string) error {
	f, err := root.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		// The text is in the database; only the original is gone.
		log.Printf("desktop: sync: original %s is missing on this device", name)
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	_, err = d.Create(ctx, gdrive.File{Name: name, Parents: []string{dir}}, f, info.Size())
	return err
}

// pushNotes keeps one Markdown file per finished job of the database copy at
// path in the notes folder. A job's notes never change, so a file is made once
// and trashed when its job is gone.
func pushNotes(ctx context.Context, d *gdrive.Drive, dir, path string) error {
	type note struct {
		name, body string
	}
	notes := map[string]note{}
	err := withDB(path, func(db *sql.DB) error {
		rows, err := db.QueryContext(ctx, `SELECT j.id, j.result, coalesce(c.name, '') FROM jobs j
			LEFT JOIN courses c ON c.user_id = j.user_id AND 'course:' || c.id = j.subject
			WHERE j.status = 'done' AND j.result IS NOT NULL`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var result, course string
			if err := rows.Scan(&id, &result, &course); err != nil {
				return err
			}
			var out study.JobOutput
			if json.Unmarshal([]byte(result), &out) != nil || out.NotesMD == "" {
				continue
			}
			name := fmt.Sprintf("%s (%d).md", cleanName(out.Title, 100), id)
			if course = cleanName(course, 60); course != "" {
				name = course + " - " + name
			}
			notes[strconv.FormatInt(id, 10)] = note{name, out.NotesMD}
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	remote, err := d.List(ctx, gdrive.Quote(dir)+" in parents and trashed = false")
	if err != nil {
		return err
	}
	for _, f := range remote {
		job := f.AppProperties["job"]
		if _, ok := notes[job]; ok {
			delete(notes, job)
			continue
		}
		if err := d.Trash(ctx, f.ID); err != nil {
			return err
		}
	}
	for job, n := range notes {
		meta := gdrive.File{Name: n.name, Parents: []string{dir}, MimeType: "text/markdown", AppProperties: map[string]string{"job": job}}
		if _, err := d.Create(ctx, meta, strings.NewReader(n.body), int64(len(n.body))); err != nil {
			return err
		}
	}
	return nil
}

// cleanName makes s usable in a file name on every system Drive syncs to.
func cleanName(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r):
			return -1
		case strings.ContainsRune(`/\:*?"<>|`, r):
			return '-'
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > limit {
		s = strings.TrimSpace(string(r[:limit]))
	}
	return s
}

// pull replaces this device's data with the Drive copy remote. expectRev is
// the rev the decision was made at; a change since then stops the pull.
func (s *Syncer) pull(ctx context.Context, d *gdrive.Drive, dirs folders, remote *gdrive.File, expectRev int64) error {
	path := filepath.Join(s.Temp, "sync-"+randomHex()+".db")
	defer os.Remove(path)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	sum := md5.New()
	err = d.Download(ctx, remote.ID, io.MultiWriter(f, sum), maxDataFile)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	var refs map[string]bool
	err = withDB(path, func(db *sql.DB) error {
		var check string
		if err := db.QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&check); err != nil || check != "ok" {
			return errors.Join(errors.New("desktop: the Drive copy is not a sound database"), err)
		}
		refs, err = materialFiles(ctx, db)
		return err
	})
	if err != nil {
		return err
	}
	if err := pullMaterials(ctx, d, dirs.materials, refs, s.Materials); err != nil {
		return err
	}
	if err := s.importData(ctx, path, expectRev, hex.EncodeToString(sum.Sum(nil)), changedAt(remote)); err != nil {
		return err
	}
	return s.pruneMaterials(ctx)
}

// pullMaterials downloads the originals in refs this device does not have.
func pullMaterials(ctx context.Context, d *gdrive.Drive, dir string, refs map[string]bool, local string) error {
	root, err := os.OpenRoot(local)
	if err != nil {
		return err
	}
	defer root.Close()
	var missing []string
	for name := range refs {
		if _, err := root.Stat(name); errors.Is(err, fs.ErrNotExist) {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	remote, err := d.List(ctx, gdrive.Quote(dir)+" in parents and trashed = false")
	if err != nil {
		return err
	}
	ids := map[string]string{}
	for _, f := range remote {
		ids[f.Name] = f.ID
	}
	for _, name := range missing {
		id, ok := ids[name]
		if !ok {
			log.Printf("desktop: sync: original %s is not in Drive", name)
			continue
		}
		// The same temporary prefix as an upload, so a crash leaves nothing
		// that study.OpenFiles does not clear.
		temp := "tmp-" + randomHex()
		f, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		err = d.Download(ctx, id, f, study.MaxUploadBytes)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err == nil {
			err = root.Rename(temp, name)
		}
		if err != nil {
			_ = root.Remove(temp)
			return err
		}
	}
	return nil
}

// remoteColumns returns those of columns (a list such as "a, b") that the
// copy's table has, in the same form; "" when it has no such table.
func remoteColumns(ctx context.Context, tx *sql.Tx, table, columns string) (string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT p.name FROM remote.sqlite_master m, pragma_table_info(m.name, 'remote') p
		WHERE m.type = 'table' AND m.name = ?`, table)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	have := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return "", err
		}
		have[name] = true
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	var out []string
	for _, c := range strings.Split(columns, ", ") {
		if have[c] {
			out = append(out, c)
		}
	}
	return strings.Join(out, ", "), nil
}

// importData replaces the synced tables with those of the database copy at
// path, in one transaction, and records the copy as the new base.
func (s *Syncer) importData(ctx context.Context, path string, expectRev int64, sum string, remoteChangedAt int64) error {
	conn, err := s.DB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// The copy comes from Drive and is read as data only: no function, view
	// or trigger of its schema may run with this connection's rights.
	var trusted int
	if err := conn.QueryRowContext(ctx, `PRAGMA trusted_schema`).Scan(&trusted); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA trusted_schema = OFF`); err != nil {
		return err
	}
	defer conn.ExecContext(context.Background(), fmt.Sprintf(`PRAGMA trusted_schema = %d`, trusted))
	if _, err := conn.ExecContext(ctx, `ATTACH DATABASE ? AS remote`, path); err != nil {
		return err
	}
	defer conn.ExecContext(context.Background(), `DETACH DATABASE remote`)
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var rev int64
	var active bool
	if err := tx.QueryRowContext(ctx, `SELECT rev, EXISTS (SELECT 1 FROM jobs WHERE status IN ('queued', 'running')) FROM desktop_sync WHERE id = 1`).Scan(&rev, &active); err != nil {
		return err
	}
	if active {
		return ErrJobsActive
	}
	if rev != expectRev {
		return ErrChanged
	}
	for _, stmt := range []string{
		`DELETE FROM jobs WHERE user_id = ?1`,
		`DELETE FROM materials WHERE user_id = ?1`,
		`DELETE FROM courses WHERE user_id = ?1`,
		`INSERT INTO courses (id, user_id, name, created_at) SELECT id, ?1, name, created_at FROM remote.courses`,
		`INSERT INTO materials (id, user_id, course_id, name, kind, file, size, pages, text_pages, chars, tokens, text, created_at)
			SELECT id, ?1, course_id, name, kind, file, size, pages, text_pages, chars, tokens, text, created_at FROM remote.materials
			WHERE length(file) = 32 AND file NOT GLOB '*[^0-9a-f]*'`, // storedName: never a path

		`INSERT INTO jobs (id, user_id, kind, subject, payload, status, attempts, error_code, error_message, result, created_at, started_at, finished_at)
			SELECT id, ?1, kind, subject, payload, status, attempts, error_code, error_message, result, created_at, started_at, finished_at
			FROM remote.jobs WHERE status IN ('done', 'failed')`,
	} {
		if _, err := tx.ExecContext(ctx, stmt, s.UserID); err != nil {
			return fmt.Errorf("desktop: import the Drive copy: %w", err)
		}
	}
	// The course information, the planner, the lecture notes and the chats. A copy from a version of the
	// app before them has none of these tables; the course rows above took
	// their course's information with them, and the user's own settings stay.
	// A copy from a version before a column was added lacks that column; it
	// keeps its default.
	for _, t := range migratedTables {
		columns, err := remoteColumns(ctx, tx, t.name, t.columns)
		if err != nil {
			return err
		}
		if columns == "" {
			switch t.name {
			case "memories":
				if err := s.importOldNoteSettings(ctx, tx); err != nil {
					return err
				}
			case "transcript_materials":
				// A copy from before transcripts covered several PDFs: each
				// covers its own, as 012_transcript_materials.sql makes it.
				if _, err := tx.ExecContext(ctx, `INSERT INTO transcript_materials (user_id, transcript_id, position, material_id, first_page, pages)
					SELECT t.user_id, t.id, 0, t.material_id, 0, m.pages
					FROM transcripts t JOIN materials m ON m.user_id = t.user_id AND m.id = t.material_id WHERE t.user_id = ?1`, s.UserID); err != nil {
					return fmt.Errorf("desktop: import the Drive copy: %w", err)
				}
			}
			continue
		}
		stmts := []string{
			`DELETE FROM ` + t.name + ` WHERE user_id = ?1`,
			`INSERT INTO ` + t.name + ` (user_id, ` + columns + `) SELECT ?1, ` + columns + ` FROM remote.` + t.name,
		}
		if t.name == "memories" && !strings.Contains(columns, "locked") {
			// A copy from before the AI kept the memory: the student wrote or
			// accepted every memory in it, which locks them, as 032_memory_auto.sql does.
			stmts = append(stmts, `UPDATE memories SET locked = 1 WHERE user_id = ?1`)
		}
		for _, stmt := range stmts {
			if _, err := tx.ExecContext(ctx, stmt, s.UserID); err != nil {
				return fmt.Errorf("desktop: import the Drive copy: %w", err)
			}
		}
	}
	// The conversations came from the copy: the AI keeping the memory goes on
	// from them, without reading them again.
	if _, err := tx.ExecContext(ctx, `INSERT INTO memory_state (user_id, chat_seen) VALUES (?1, (SELECT COALESCE(MAX(id), 0) FROM chat_messages WHERE user_id = ?1))
		ON CONFLICT (user_id) DO UPDATE SET chat_seen = excluded.chat_seen`, s.UserID); err != nil {
		return fmt.Errorf("desktop: import the Drive copy: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE desktop_sync SET base_rev = rev, base_md5 = ?, changed_at = ?, synced_at = ? WHERE id = 1`,
		sum, remoteChangedAt, time.Now().UnixMilli()); err != nil {
		return err
	}
	return tx.Commit()
}

// importOldNoteSettings makes memories of the course settings of a copy made
// before memories, which has course_settings in their place. The copy's
// courses replaced this device's, and the memories of the courses with them;
// those for every course stay.
func (s *Syncer) importOldNoteSettings(ctx context.Context, tx *sql.Tx) error {
	columns, err := remoteColumns(ctx, tx, "course_settings", "course_id, note_rules, off_material, updated_at")
	if err != nil || columns == "" {
		return err
	}
	settings := []string{`SELECT course_id, 'note_rule' AS kind, note_rules AS value, updated_at FROM remote.course_settings WHERE note_rules != ''`}
	if strings.Contains(columns, "off_material") { // a copy from before transcripts has none
		settings = append(settings, `SELECT course_id, 'exam', off_material, updated_at FROM remote.course_settings WHERE off_material != ''`)
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(oldNoteSettings, strings.Join(settings, " UNION ALL ")), s.UserID); err != nil {
		return fmt.Errorf("desktop: import the Drive copy: %w", err)
	}
	return nil
}

// pruneMaterials removes originals no material refers to any more.
func (s *Syncer) pruneMaterials(ctx context.Context) error {
	refs, err := materialFiles(ctx, s.DB)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(s.Materials)
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !storedName.MatchString(e.Name()) || refs[e.Name()] {
			continue
		}
		if info, err := e.Info(); err != nil || time.Since(info.ModTime()) < keepUnreferenced {
			continue
		}
		if err := root.Remove(e.Name()); err != nil {
			log.Printf("desktop: sync: remove unused original: %v", err)
		}
	}
	return nil
}
