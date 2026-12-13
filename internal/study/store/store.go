// Package store is the study service's database.
//
// It has two faces. Store is what the server uses before it knows who is
// asking: accounts, sessions, and finding the owner of a widget token.
// UserStore is everything a signed-in user owns; it is built on tenant.DB, so
// each of its statements is bound to that one user.
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"harness/internal/semester"
	"harness/internal/tenant"
)

//go:embed schema.sql
var schema string

var (
	// ErrNotFound: no such row for this user. Another user's row looks the same.
	ErrNotFound = errors.New("store: not found")
	// ErrLimit: the user already has as many of these as allowed.
	ErrLimit = errors.New("store: limit reached")
	// ErrFull: the user's uploads would take more space than one account may.
	ErrFull = errors.New("store: account storage full")
)

// How much one account may keep.
const (
	MaxCourses            = 100
	MaxMaterialsPerCourse = 50
	MaxTokens             = 10
	// MaxAccountBytes caps the uploaded originals of one account, so one
	// account cannot fill the disk for the others.
	MaxAccountBytes = 1 << 30
)

type Store struct{ db *sql.DB }

// migrations are the schema changes after schema.sql, applied once each in
// the order of their file names (NNN_what.sql). A change is a new file with
// the next number; an applied file is never edited.
//
//go:embed migrations/*.sql
var migrations embed.FS

// Open applies the schema and the migrations not yet applied to db.
func Open(db *sql.DB) (*Store, error) {
	if _, err := db.Exec(schema); err != nil {
		return nil, fmt.Errorf("store: schema: %w", err)
	}
	if err := migrate(db); err != nil {
		return nil, err
	}
	return &Store{db: db}, nil
}

func migrate(db *sql.DB) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (name TEXT PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		return fmt.Errorf("store: migrations: %w", err)
	}
	// Sorted by name.
	entries, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		var done bool
		if err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE name = ?)`, name).Scan(&done); err != nil {
			return err
		}
		if done {
			continue
		}
		body, err := migrations.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("store: migration %s: %w", name, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations (name, applied_at) VALUES (?, ?)`, name, now()); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func now() int64 { return time.Now().UnixMilli() }

// newSecret returns a random value for a cookie or a token: 256 bits, URL-safe.
func newSecret() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("store: secure random source unavailable")
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func hash(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

type User struct {
	ID    int64
	Email string
}

// SignIn returns the account of a Google subject, creating it at the first
// sign-in and keeping its email current.
func (s *Store) SignIn(ctx context.Context, subject, email string) (User, error) {
	u := User{Email: email}
	err := s.db.QueryRowContext(ctx, `INSERT INTO users (google_sub, email, created_at) VALUES (?, ?, ?)
		ON CONFLICT (google_sub) DO UPDATE SET email = excluded.email RETURNING id`, subject, email, now()).Scan(&u.ID)
	return u, err
}

// Session is a signed-in browser.
type Session struct {
	User      User
	ExpiresAt int64
	CreatedAt int64
}

// NewSession starts a session for the user and returns the cookie value. It
// also drops sessions that have expired.
func (s *Store) NewSession(ctx context.Context, userID int64, ttl time.Duration) (string, error) {
	t := now()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, t); err != nil {
		return "", err
	}
	token := newSecret()
	_, err := s.db.ExecContext(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at, created_at) VALUES (?, ?, ?, ?)`,
		hash(token), userID, t+ttl.Milliseconds(), t)
	return token, err
}

// Session returns the session of a cookie value, or ErrNotFound when there is
// none or it has expired.
func (s *Store) Session(ctx context.Context, token string) (Session, error) {
	var out Session
	err := s.db.QueryRowContext(ctx, `SELECT u.id, u.email, s.expires_at, s.created_at
		FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.token_hash = ?`, hash(token)).
		Scan(&out.User.ID, &out.User.Email, &out.ExpiresAt, &out.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, err
	}
	if out.ExpiresAt <= now() {
		_ = s.EndSession(ctx, token)
		return Session{}, ErrNotFound
	}
	return out, nil
}

// ExtendSession moves the expiry of a session.
func (s *Store) ExtendSession(ctx context.Context, token string, expiresAt int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sessions SET expires_at = ? WHERE token_hash = ?`, expiresAt, hash(token))
	return err
}

// EndSession deletes a session; an unknown one is not an error.
func (s *Store) EndSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hash(token))
	return err
}

// TokenOwner returns the user a widget token belongs to and notes its use, or
// ErrNotFound for an unknown or revoked token.
func (s *Store) TokenOwner(ctx context.Context, token string) (User, error) {
	var u User
	key := hash(token)
	err := s.db.QueryRowContext(ctx, `SELECT u.id, u.email FROM api_tokens t JOIN users u ON u.id = t.user_id WHERE t.token_hash = ?`, key).Scan(&u.ID, &u.Email)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE token_hash = ?`, now(), key)
	return u, err
}

// UserStore is the data of one user.
type UserStore struct{ db tenant.DB }

// ForUser returns the store scoped to userID.
func (s *Store) ForUser(userID int64) *UserStore {
	return &UserStore{db: tenant.Scope(s.db, userID)}
}

func (u *UserStore) UserID() int64 { return u.db.UserID() }

// Tx runs fn in a transaction of the user. With In (here and in the job
// queue) a caller reads or changes the user's rows and jobs as one step.
func (u *UserStore) Tx(ctx context.Context, fn func(tx tenant.DB) error) error {
	return u.db.Tx(ctx, fn)
}

// In returns the store inside tx, a transaction of the same user.
func (u *UserStore) In(tx tenant.DB) *UserStore { return &UserStore{db: tx} }

type Course struct {
	ID        int64
	Name      string
	CreatedAt int64
	Materials int
	// Term is the course's semester and TermBy what set it (TermBy...);
	// the zero Term with TermBy "" when nothing has.
	Term   semester.Term
	TermBy string
}

// What set a course's semester, weakest first. A stronger one is not
// replaced by a weaker; nothing automatic replaces the student's.
const (
	TermBySyllabus  = "syllabus"
	TermByLMS       = "lms"
	TermByEverytime = "everytime"
	TermByUser      = "user"
)

var termRank = map[string]int{TermBySyllabus: 1, TermByLMS: 2, TermByEverytime: 3, TermByUser: 4}

// SetCourseTerm records the semester of the user's course as by found it
// (the zero Term: none), unless something stronger set it before.
// ErrNotFound when the course is not the user's.
func (u *UserStore) SetCourseTerm(ctx context.Context, courseID int64, t semester.Term, by string) error {
	return setCourseTerm(ctx, u.db, courseID, t, by)
}

func setCourseTerm(ctx context.Context, db tenant.DB, courseID int64, t semester.Term, by string) error {
	rank, ok := termRank[by]
	if !ok {
		return fmt.Errorf("store: unknown source of a semester %q", by)
	}
	if !t.Valid() {
		t = semester.Term{}
	}
	res, err := db.Exec(ctx, `UPDATE courses SET term_year = ?3, term_season = ?4, term_by = ?5 WHERE user_id = ?1 AND id = ?2
		AND CASE term_by WHEN '' THEN 0 WHEN 'syllabus' THEN 1 WHEN 'lms' THEN 2 WHEN 'everytime' THEN 3 ELSE 4 END <= ?6`,
		courseID, t.Year, string(t.Season), by, rank)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	return courseExists(ctx, db, courseID)
}

func (u *UserStore) CreateCourse(ctx context.Context, name string) (Course, error) {
	return insertCourse(ctx, u.db, name)
}

// insertCourse adds a course; ErrLimit when the user has MaxCourses.
func insertCourse(ctx context.Context, db tenant.DB, name string) (Course, error) {
	c := Course{Name: name}
	// One statement, so two requests at once cannot both slip under the limit.
	err := db.QueryRow(ctx, `INSERT INTO courses (user_id, name, created_at)
		SELECT ?1, ?2, ?3 WHERE (SELECT COUNT(*) FROM courses WHERE user_id = ?1) < ?4
		RETURNING id, created_at`, name, now(), MaxCourses).Scan(&c.ID, &c.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Course{}, ErrLimit
	}
	return c, err
}

const courseColumns = `c.id, c.name, c.created_at, (SELECT COUNT(*) FROM materials m WHERE m.user_id = c.user_id AND m.course_id = c.id),
	c.term_year, c.term_season, c.term_by`

func (c *Course) scan(row interface{ Scan(...any) error }) error {
	return row.Scan(&c.ID, &c.Name, &c.CreatedAt, &c.Materials, &c.Term.Year, &c.Term.Season, &c.TermBy)
}

// Courses lists the user's courses, newest first.
func (u *UserStore) Courses(ctx context.Context) ([]Course, error) {
	rows, err := u.db.Query(ctx, `SELECT `+courseColumns+` FROM courses c WHERE c.user_id = ?1 ORDER BY c.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Course
	for rows.Next() {
		var c Course
		if err := c.scan(rows); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (u *UserStore) Course(ctx context.Context, id int64) (Course, error) {
	var c Course
	err := c.scan(u.db.QueryRow(ctx, `SELECT `+courseColumns+` FROM courses c WHERE c.user_id = ?1 AND c.id = ?2`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Course{}, ErrNotFound
	}
	return c, err
}

// DeleteCourse removes a course with its materials and past exams and
// returns the stored files of those, which the caller deletes from disk.
func (u *UserStore) DeleteCourse(ctx context.Context, id int64) ([]string, error) {
	var files []string
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		rows, err := tx.Query(ctx, `SELECT file, source_file FROM materials WHERE user_id = ?1 AND course_id = ?2`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var file, source string
			if err := rows.Scan(&file, &source); err != nil {
				rows.Close()
				return err
			}
			files = append(files, materialFiles(file, source)...)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		past, err := coursePastFiles(ctx, tx, id)
		if err != nil {
			return err
		}
		files = append(files, past...)
		res, err := tx.Exec(ctx, `DELETE FROM courses WHERE user_id = ?1 AND id = ?2`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

// Material is an uploaded file as listed; its text is read separately.
type Material struct {
	ID        int64
	CourseID  int64
	Name      string
	Kind      string
	Size      int64
	Pages     int
	TextPages int
	Chars     int
	Tokens    int
	CreatedAt int64
	// Category is what the student says the file is: "lecture",
	// "transcript", "syllabus" or "other".
	Category string
	// CourseBy and WeekBy are "user" when the student placed the material in
	// its course or week by hand, "" otherwise.
	CourseBy, WeekBy string
	// EventID is the course's assignment, exam or project the material
	// belongs to (0: none); EventBy is "user" when the student said so.
	EventID int64
	EventBy string
	// PDFState is how an HWP document or a presentation is with its PDF:
	// PDFPending, PDFDone or PDFFailed (PDFReason says why); "" for the
	// other materials.
	PDFState, PDFReason string
}

// PDF states of a material made of an HWP document or a presentation.
const (
	PDFPending = "pending" // to be converted; text with pages until then
	PDFDone    = "done"    // a PDF (kind "pdf") with the original kept apart
	PDFFailed  = "failed"  // not converted: text with pages
)

// materialFiles are the stored files of a material: its file and, when it
// was converted to PDF, its original.
func materialFiles(file, source string) []string {
	if source == "" {
		return []string{file}
	}
	return []string{file, source}
}

// NewMaterial is a file that has been stored on disk and turned into text.
type NewMaterial struct {
	Name string
	Kind string
	// File is the stored file the material is read from, of Size bytes: the
	// PDF of a converted document, whose original is SourceFile.
	File       string
	SourceFile string
	SourceSize int64
	// PDFState and PDFReason: see Material.
	PDFState, PDFReason string
	Size                int64
	Pages               int
	TextPages           int
	Chars               int
	Tokens              int
	Text                string
	SHA256              string // hex, of the original
	// CourseBy and WeekBy: "user" when the student chose the course or the week.
	CourseBy, WeekBy string
}

const materialColumns = `id, course_id, name, kind, size, pages, text_pages, chars, tokens, created_at, category, course_by, week_by, event_id, event_by, pdf_state, pdf_reason`

func scanMaterial(row interface{ Scan(...any) error }, extra ...any) (Material, error) {
	var m Material
	dest := append([]any{&m.ID, &m.CourseID, &m.Name, &m.Kind, &m.Size, &m.Pages, &m.TextPages, &m.Chars, &m.Tokens, &m.CreatedAt,
		&m.Category, &m.CourseBy, &m.WeekBy, &m.EventID, &m.EventBy, &m.PDFState, &m.PDFReason}, extra...)
	return m, row.Scan(dest...)
}

// AddMaterial records a material in the user's course. ErrNotFound when the
// course is not the user's, ErrLimit when the course is full, ErrFull when the
// account's uploads would pass MaxAccountBytes.
func (u *UserStore) AddMaterial(ctx context.Context, courseID int64, m NewMaterial) (Material, error) {
	var out Material
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		var err error
		out, err = insertMaterial(ctx, tx, courseID, m)
		return err
	})
	return out, err
}

// storedBytes is what the user's uploads take on disk: materials, files
// waiting to be sorted and past exams.
const storedBytes = `(SELECT COALESCE(SUM(size + source_size), 0) FROM materials WHERE user_id = ?1) + (SELECT COALESCE(SUM(size + pdf_size), 0) FROM inbox_items WHERE user_id = ?1) + ` + pastStored

// insertMaterial adds a material to the course inside tx.
func insertMaterial(ctx context.Context, tx tenant.DB, courseID int64, m NewMaterial) (Material, error) {
	var count int
	var stored int64
	// Read off the course's own row: no row at all means the course is not this user's.
	err := tx.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM materials m WHERE m.user_id = c.user_id AND m.course_id = c.id), `+storedBytes+`
		FROM courses c WHERE c.user_id = ?1 AND c.id = ?2`, courseID).Scan(&count, &stored)
	if errors.Is(err, sql.ErrNoRows) {
		return Material{}, ErrNotFound
	}
	if err != nil {
		return Material{}, err
	}
	if count >= MaxMaterialsPerCourse {
		return Material{}, ErrLimit
	}
	if stored+m.Size+m.SourceSize > MaxAccountBytes {
		return Material{}, ErrFull
	}
	return scanMaterial(tx.QueryRow(ctx, `INSERT INTO materials (user_id, course_id, name, kind, file, size, pages, text_pages, chars, tokens, text, sha256, course_by, week_by,
		source_file, source_size, pdf_state, pdf_reason, created_at)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16, ?17, ?18, ?19) RETURNING `+materialColumns,
		courseID, m.Name, m.Kind, m.File, m.Size, m.Pages, m.TextPages, m.Chars, m.Tokens, m.Text, m.SHA256, m.CourseBy, m.WeekBy,
		m.SourceFile, m.SourceSize, m.PDFState, m.PDFReason, now()))
}

// Materials lists the materials of the user's course, oldest first.
func (u *UserStore) Materials(ctx context.Context, courseID int64) ([]Material, error) {
	rows, err := u.db.Query(ctx, `SELECT `+materialColumns+` FROM materials WHERE user_id = ?1 AND course_id = ?2 ORDER BY id`, courseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Material
	for rows.Next() {
		m, err := scanMaterial(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// MaterialText is a material with the text a job reads.
type MaterialText struct {
	Material
	Text string
}

// MaterialTexts returns the named materials of the user's course in the order
// of ids. ErrNotFound when any of them is not in that course, which covers
// another user's material and one of the user's own from a different course.
func (u *UserStore) MaterialTexts(ctx context.Context, courseID int64, ids []int64) ([]MaterialText, error) {
	if len(ids) == 0 {
		return nil, ErrNotFound
	}
	marks := make([]string, len(ids))
	args := []any{courseID}
	for i, id := range ids {
		marks[i] = fmt.Sprintf("?%d", i+3)
		args = append(args, id)
	}
	rows, err := u.db.Query(ctx, `SELECT `+materialColumns+`, text FROM materials
		WHERE user_id = ?1 AND course_id = ?2 AND id IN (`+strings.Join(marks, ", ")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byID := map[int64]MaterialText{}
	for rows.Next() {
		var text string
		m, err := scanMaterial(rows, &text)
		if err != nil {
			return nil, err
		}
		byID[m.ID] = MaterialText{Material: m, Text: text}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]MaterialText, 0, len(ids))
	for _, id := range ids {
		m, ok := byID[id]
		if !ok {
			return nil, ErrNotFound
		}
		out = append(out, m)
	}
	return out, nil
}

// DeleteMaterial removes a material, and the transcripts that cover it, and
// returns its stored files, which the caller deletes from disk.
func (u *UserStore) DeleteMaterial(ctx context.Context, id int64) ([]string, error) {
	var file, source string
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		// A transcript is placed on all its PDFs together; without one of them
		// its pages no longer add up.
		if _, err := tx.Exec(ctx, `DELETE FROM transcripts WHERE user_id = ?1
			AND id IN (SELECT transcript_id FROM transcript_materials WHERE user_id = ?1 AND material_id = ?2)`, id); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `DELETE FROM materials WHERE user_id = ?1 AND id = ?2 RETURNING file, source_file`, id).Scan(&file, &source)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return materialFiles(file, source), nil
}

// Key describes a stored API key without the key.
type Key struct {
	Provider string
	Model    string
	Last4    string
	// BaseURL is the address of the OpenAI-compatible provider; "" for the others.
	BaseURL   string
	UpdatedAt int64
	// CheckedAt is when the provider last answered the key; 0 when never.
	CheckedAt int64
	// Problem is why the provider last refused the key (KeyAuth, ...), "" when it did not.
	Problem string
}

// Why a provider refused a key, as Key.Problem keeps it.
const (
	KeyAuth       = "auth"            // the key is wrong, revoked or expired
	KeyBilling    = "billing"         // the account is out of credit
	KeyPermission = "permission"      // the key may not use the model
	KeyNoModel    = "model_not_found" // the provider does not know the model
)

const keyColumns = `provider, model, last4, base_url, updated_at, checked_at, problem`

func (k *Key) scan(row interface{ Scan(...any) error }, extra ...any) error {
	return row.Scan(append([]any{&k.Provider, &k.Model, &k.Last4, &k.BaseURL, &k.UpdatedAt, &k.CheckedAt, &k.Problem}, extra...)...)
}

// PutKey stores or replaces the user's key for k.Provider, with k's model,
// last four characters, address and check time; any problem is forgotten.
// sealed is the encrypted key; the store never sees the plain one.
func (u *UserStore) PutKey(ctx context.Context, k Key, sealed []byte) (Key, error) {
	k.UpdatedAt, k.Problem = now(), ""
	_, err := u.db.Exec(ctx, `INSERT INTO provider_keys (user_id, provider, model, sealed, last4, base_url, updated_at, checked_at, problem) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, '')
		ON CONFLICT (user_id, provider) DO UPDATE SET model = excluded.model, sealed = excluded.sealed, last4 = excluded.last4,
			base_url = excluded.base_url, updated_at = excluded.updated_at, checked_at = excluded.checked_at, problem = ''`,
		k.Provider, k.Model, sealed, k.Last4, k.BaseURL, k.UpdatedAt, k.CheckedAt)
	return k, err
}

// SetKeyModel changes the model of the user's key for a provider. A refusal
// that was about the model is forgotten.
func (u *UserStore) SetKeyModel(ctx context.Context, provider, model string) (Key, error) {
	var k Key
	err := k.scan(u.db.QueryRow(ctx, `UPDATE provider_keys SET model = ?3, updated_at = ?4,
			problem = CASE WHEN problem IN ('`+KeyPermission+`', '`+KeyNoModel+`') THEN '' ELSE problem END
		WHERE user_id = ?1 AND provider = ?2 RETURNING `+keyColumns, provider, model, now()))
	if errors.Is(err, sql.ErrNoRows) {
		return Key{}, ErrNotFound
	}
	return k, err
}

// KeyChecked records that the provider answered the user's key at the
// time at: a refusal of the key itself is forgotten.
func (u *UserStore) KeyChecked(ctx context.Context, provider string, at int64) error {
	_, err := u.db.Exec(ctx, `UPDATE provider_keys SET checked_at = ?3, problem = CASE WHEN problem = '`+KeyAuth+`' THEN '' ELSE problem END
		WHERE user_id = ?1 AND provider = ?2`, provider, at)
	return err
}

// SetKeyProblem records why the provider refused the user's key ("" when
// a call went through). No key is not an error.
func (u *UserStore) SetKeyProblem(ctx context.Context, provider, problem string) error {
	_, err := u.db.Exec(ctx, `UPDATE provider_keys SET problem = ?3 WHERE user_id = ?1 AND provider = ?2 AND problem != ?3`, provider, problem)
	return err
}

func (u *UserStore) Keys(ctx context.Context) ([]Key, error) {
	rows, err := u.db.Query(ctx, `SELECT `+keyColumns+` FROM provider_keys WHERE user_id = ?1 ORDER BY provider`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Key
	for rows.Next() {
		var k Key
		if err := k.scan(rows); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// Key returns the user's key for a provider: what is shown of it, and the
// encrypted key.
func (u *UserStore) Key(ctx context.Context, provider string) (Key, []byte, error) {
	var k Key
	var sealed []byte
	err := k.scan(u.db.QueryRow(ctx, `SELECT `+keyColumns+`, sealed FROM provider_keys WHERE user_id = ?1 AND provider = ?2`, provider), &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return Key{}, nil, ErrNotFound
	}
	return k, sealed, err
}

// SealedKey returns the user's encrypted key for a provider and the model to
// use with it.
func (u *UserStore) SealedKey(ctx context.Context, provider string) (model string, sealed []byte, err error) {
	err = u.db.QueryRow(ctx, `SELECT model, sealed FROM provider_keys WHERE user_id = ?1 AND provider = ?2`, provider).Scan(&model, &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, ErrNotFound
	}
	return model, sealed, err
}

func (u *UserStore) DeleteKey(ctx context.Context, provider string) error {
	res, err := u.db.Exec(ctx, `DELETE FROM provider_keys WHERE user_id = ?1 AND provider = ?2`, provider)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Token describes a widget token without the token.
type Token struct {
	ID         int64
	Name       string
	Last4      string
	CreatedAt  int64
	LastUsedAt int64
}

// TokenPrefix marks a widget token so it is recognizable where it is pasted.
const TokenPrefix = "study_"

// CreateToken makes a widget token and returns it once; only its hash is kept.
func (u *UserStore) CreateToken(ctx context.Context, name string) (Token, string, error) {
	secret := TokenPrefix + newSecret()
	t := Token{Name: name, Last4: secret[len(secret)-4:]}
	err := u.db.QueryRow(ctx, `INSERT INTO api_tokens (user_id, name, token_hash, last4, created_at)
		SELECT ?1, ?2, ?3, ?4, ?5 WHERE (SELECT COUNT(*) FROM api_tokens WHERE user_id = ?1) < ?6
		RETURNING id, created_at`, name, hash(secret), t.Last4, now(), MaxTokens).Scan(&t.ID, &t.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Token{}, "", ErrLimit
	}
	if err != nil {
		return Token{}, "", err
	}
	return t, secret, nil
}

func (u *UserStore) Tokens(ctx context.Context) ([]Token, error) {
	rows, err := u.db.Query(ctx, `SELECT id, name, last4, created_at, COALESCE(last_used_at, 0) FROM api_tokens WHERE user_id = ?1 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Token
	for rows.Next() {
		var t Token
		if err := rows.Scan(&t.ID, &t.Name, &t.Last4, &t.CreatedAt, &t.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteToken revokes a widget token.
func (u *UserStore) DeleteToken(ctx context.Context, id int64) error {
	res, err := u.db.Exec(ctx, `DELETE FROM api_tokens WHERE user_id = ?1 AND id = ?2`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
