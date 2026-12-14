package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"harness/internal/tenant"
)

// Past exams of a course (migrations/027_past_exams.sql): the sets a student
// uploads, the questions read out of them, and the answers given to those.

// How many of these one account may keep.
const (
	MaxPastExamsPerCourse = 200
	MaxPastExamFiles      = 20  // pictures of one set
	MaxPastQuestions      = 300 // questions of one set
	MaxPastRunQuestions   = 200 // questions of one sitting
)

// How a past exam came (PastExam.Origin).
const (
	PastUpload    = "upload"
	PastPaste     = "paste"
	PastGenerated = "generated"
)

// PastExam is one set of past exam questions.
type PastExam struct {
	ID       int64
	CourseID int64
	Name     string
	Year     int    // 0: not said
	Term     string // a semester.Season, or ""
	Kind     string // midterm, final, quiz or other
	Origin   string // PastUpload, PastPaste or PastGenerated
	Credit   string // where the student says it is from
	// JobID is the job that last read its questions; 0 when none has.
	JobID int64
	// WaitAt is when the student asked for its questions to be read, while
	// it waits for its turn (0: it does not wait), and WaitProvider the
	// provider whose key is to read them. Waiting is its place in the user's
	// line, 1 for the next (PastExam and PastExams only).
	WaitAt       int64
	WaitProvider string
	// WaitQuestion is the question whose lines alone are to be read again
	// (0: the whole set).
	WaitQuestion int64
	Waiting      int
	// Plan is what the student asked of a generated set, as JSON (study
	// reads it); "" for one uploaded or pasted.
	Plan      string
	CreatedAt int64
	Files     []PastExamFile
	// Questions counts its questions (PastExams only).
	Questions int
}

// PastExamFile is a source of a set: a document, a text or a picture.
type PastExamFile struct {
	ID        int64
	Position  int
	Name      string
	Kind      string // pdf, image or text
	MediaType string // of a picture
	Size      int64
	Pages     int
	// File is the stored file ("" for a text) and SourceFile the original of
	// a converted document; Text what a model reads of it. Where Text is
	// left out, HasText still says whether there is any.
	File, SourceFile string
	SourceSize       int64
	Text             string
	HasText          bool
	SHA256           string
}

// PastRegion is where a question is on a page of its source: fractions of
// the page's width and height from its top left corner.
type PastRegion struct {
	Page int     `json:"page"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	W    float64 `json:"w"`
	H    float64 `json:"h"`
}

// PastQuestion is one question of a set.
type PastQuestion struct {
	ID          int64
	ExamID      int64
	Position    int
	Number      string
	Kind        string
	Topic       string
	Points      float64
	Body        string
	Choices     []string
	Answer      string
	Explanation string
	// EstAnswer is a model answer a model wrote when the source gave none.
	EstAnswer string
	Regions   []PastRegion
	// Figures are the figures it shows by itself, cut out of its source; its
	// body names them ⟦그림 1⟧, ⟦그림 2⟧, ... in this order.
	Figures []PastRegion
	// LineFrom to LineTo are its lines in a text source; 0 when it has none.
	LineFrom, LineTo int
	// Refs are the pages of the course's materials a written question is
	// based on, and Similar the past questions it is most like; empty for a
	// question read out of an exam.
	Refs      []ChatRef
	Similar   []PastSimilar
	Edited    bool
	CreatedAt int64
	UpdatedAt int64
}

// PastSimilar is a past question a written question is most like, as it was
// called when the question was written.
type PastSimilar struct {
	ExamID     int64  `json:"exam_id"`
	QuestionID int64  `json:"question_id"`
	Label      string `json:"label"` // of its set: "2023 2학기 기말"
	Number     string `json:"number"`
}

const pastExamColumns = `id, course_id, name, year, term, kind, origin, credit, job_id, wait_at, wait_provider, wait_question, plan, created_at`

func scanPastExam(row interface{ Scan(...any) error }, extra ...any) (PastExam, error) {
	var e PastExam
	err := row.Scan(append([]any{&e.ID, &e.CourseID, &e.Name, &e.Year, &e.Term, &e.Kind, &e.Origin, &e.Credit, &e.JobID, &e.WaitAt, &e.WaitProvider,
		&e.WaitQuestion, &e.Plan, &e.CreatedAt}, extra...)...)
	return e, err
}

// pastStored is what the user's past exams take of the account's room.
const pastStored = `(SELECT COALESCE(SUM(size + source_size), 0) FROM past_exam_files WHERE user_id = ?1)`

// CreatePastExam adds a set with its sources to the user's course.
// ErrNotFound when the course is not the user's, ErrLimit when the course
// has MaxPastExamsPerCourse, ErrFull when the account's uploads would pass
// MaxAccountBytes.
func (u *UserStore) CreatePastExam(ctx context.Context, courseID int64, e PastExam, files []PastExamFile) (PastExam, error) {
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		var count int
		var stored int64
		err := tx.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM past_exams p WHERE p.user_id = c.user_id AND p.course_id = c.id), `+storedBytes+`
			FROM courses c WHERE c.user_id = ?1 AND c.id = ?2`, courseID).Scan(&count, &stored)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if count >= MaxPastExamsPerCourse || len(files) > MaxPastExamFiles {
			return ErrLimit
		}
		for _, f := range files {
			stored += f.Size + f.SourceSize
		}
		if stored > MaxAccountBytes {
			return ErrFull
		}
		e, err = scanPastExam(tx.QueryRow(ctx, `INSERT INTO past_exams (user_id, course_id, name, year, term, kind, origin, credit, plan, created_at)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10) RETURNING `+pastExamColumns,
			courseID, e.Name, e.Year, e.Term, e.Kind, e.Origin, e.Credit, e.Plan, now()))
		if err != nil {
			return err
		}
		e.Files, err = insertPastFiles(ctx, tx, e.ID, 0, files)
		return err
	})
	if err != nil {
		return PastExam{}, err
	}
	return e, nil
}

func insertPastFiles(ctx context.Context, tx tenant.DB, examID int64, after int, files []PastExamFile) ([]PastExamFile, error) {
	out := make([]PastExamFile, 0, len(files))
	for i, f := range files {
		f.Position = after + i + 1
		if err := tx.QueryRow(ctx, `INSERT INTO past_exam_files (user_id, exam_id, position, name, kind, media_type, file, size, source_file, source_size, pages, text, sha256, created_at)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14) RETURNING id`,
			examID, f.Position, f.Name, f.Kind, f.MediaType, f.File, f.Size, f.SourceFile, f.SourceSize, f.Pages, f.Text, f.SHA256, now()).Scan(&f.ID); err != nil {
			return nil, err
		}
		f.HasText, f.Text = f.Text != "", ""
		out = append(out, f)
	}
	return out, nil
}

// AddPastExamPictures adds pictures to a set of pictures, after those it
// has. ErrNotFound when the set is not the user's, ErrConflict when it is
// not a set of pictures, ErrLimit past MaxPastExamFiles, ErrFull as
// CreatePastExam.
func (u *UserStore) AddPastExamPictures(ctx context.Context, examID int64, files []PastExamFile) (PastExam, error) {
	var out PastExam
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		e, err := pastExam(ctx, tx, examID)
		if err != nil {
			return err
		}
		var stored int64
		if err := tx.QueryRow(ctx, `SELECT `+storedBytes).Scan(&stored); err != nil {
			return err
		}
		for _, f := range e.Files {
			if f.Kind != "image" {
				return ErrConflict
			}
		}
		if len(e.Files)+len(files) > MaxPastExamFiles {
			return ErrLimit
		}
		for _, f := range files {
			stored += f.Size
		}
		if stored > MaxAccountBytes {
			return ErrFull
		}
		added, err := insertPastFiles(ctx, tx, examID, len(e.Files), files)
		if err != nil {
			return err
		}
		e.Files = append(e.Files, added...)
		out = e
		return nil
	})
	return out, err
}

func pastFiles(ctx context.Context, db tenant.DB, examID int64, text bool) ([]PastExamFile, error) {
	// Without the text, an empty string in its place.
	column := `''`
	if text {
		column = `text`
	}
	rows, err := db.Query(ctx, `SELECT id, position, name, kind, media_type, file, size, source_file, source_size, pages, sha256, text != '', `+column+`
		FROM past_exam_files WHERE user_id = ?1 AND exam_id = ?2 ORDER BY position`, examID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PastExamFile{}
	for rows.Next() {
		var f PastExamFile
		if err := rows.Scan(&f.ID, &f.Position, &f.Name, &f.Kind, &f.MediaType, &f.File, &f.Size, &f.SourceFile, &f.SourceSize, &f.Pages, &f.SHA256, &f.HasText, &f.Text); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func pastExam(ctx context.Context, db tenant.DB, id int64) (PastExam, error) {
	e, err := scanPastExam(db.QueryRow(ctx, `SELECT `+pastExamColumns+` FROM past_exams WHERE user_id = ?1 AND id = ?2`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return PastExam{}, ErrNotFound
	}
	if err != nil {
		return PastExam{}, err
	}
	if e.WaitAt != 0 {
		if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM past_exams WHERE user_id = ?1 AND wait_at != 0 AND (wait_at < ?2 OR (wait_at = ?2 AND id <= ?3))`,
			e.WaitAt, e.ID).Scan(&e.Waiting); err != nil {
			return PastExam{}, err
		}
	}
	e.Files, err = pastFiles(ctx, db, id, false)
	return e, err
}

// pastWaitLine is the user's line of sets waiting for their questions to be
// read: the place of each, 1 for the next.
func pastWaitLine(ctx context.Context, db tenant.DB) (map[int64]int, error) {
	rows, err := db.Query(ctx, `SELECT id FROM past_exams WHERE user_id = ?1 AND wait_at != 0 ORDER BY wait_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	line := map[int64]int{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		line[id] = len(line) + 1
	}
	return line, rows.Err()
}

// PastExam returns one of the user's sets with its sources, without their text.
func (u *UserStore) PastExam(ctx context.Context, id int64) (PastExam, error) {
	return pastExam(ctx, u.db, id)
}

// PastExamSources returns one of the user's sets with its sources and
// their text, as a job reads them.
func (u *UserStore) PastExamSources(ctx context.Context, id int64) (PastExam, error) {
	e, err := pastExam(ctx, u.db, id)
	if err != nil {
		return PastExam{}, err
	}
	e.Files, err = pastFiles(ctx, u.db, id, true)
	return e, err
}

// PastExams lists the sets of the user's course, the newest exam first and
// the generated ones after them, newest first, with their sources (without
// text) and how many questions each has.
func (u *UserStore) PastExams(ctx context.Context, courseID int64) ([]PastExam, error) {
	rows, err := u.db.Query(ctx, `SELECT `+pastExamColumns+`, (SELECT COUNT(*) FROM past_questions q WHERE q.user_id = past_exams.user_id AND q.exam_id = past_exams.id)
		FROM past_exams WHERE user_id = ?1 AND course_id = ?2 ORDER BY origin = 'generated', year DESC, id DESC`, courseID)
	if err != nil {
		return nil, err
	}
	out := []PastExam{}
	for rows.Next() {
		var n int
		e, err := scanPastExam(rows, &n)
		if err != nil {
			rows.Close()
			return nil, err
		}
		e.Questions = n
		out = append(out, e)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	line, err := pastWaitLine(ctx, u.db)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Waiting = line[out[i].ID]
		if out[i].Files, err = pastFiles(ctx, u.db, out[i].ID, false); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// UpdatePastExam changes what the student says of one of their sets: its
// name, year, semester, kind and where it is from.
func (u *UserStore) UpdatePastExam(ctx context.Context, e PastExam) error {
	res, err := u.db.Exec(ctx, `UPDATE past_exams SET name = ?3, year = ?4, term = ?5, kind = ?6, credit = ?7 WHERE user_id = ?1 AND id = ?2`,
		e.ID, e.Name, e.Year, e.Term, e.Kind, e.Credit)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// WaitPastExam puts one of the user's sets at the end of their line of sets
// whose questions are to be read, with the key of provider: question alone
// when it is not 0. running tells whether the job that last read it still
// runs; ErrConflict when it does or when the set waits already.
func (u *UserStore) WaitPastExam(ctx context.Context, id int64, provider string, question int64, running func(tx tenant.DB, jobID int64) (bool, error)) (PastExam, error) {
	var out PastExam
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		e, err := pastExam(ctx, tx, id)
		if err != nil {
			return err
		}
		if e.WaitAt != 0 {
			return ErrConflict
		}
		if e.JobID != 0 {
			busy, err := running(tx, e.JobID)
			if err != nil {
				return err
			}
			if busy {
				return ErrConflict
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE past_exams SET wait_at = ?3, wait_provider = ?4, wait_question = ?5 WHERE user_id = ?1 AND id = ?2`,
			id, now(), provider, question); err != nil {
			return err
		}
		out, err = pastExam(ctx, tx, id)
		return err
	})
	return out, err
}

// StopPastWait takes one of the user's sets out of their line, and returns
// it as it was: its WaitAt says whether it waited.
func (u *UserStore) StopPastWait(ctx context.Context, id int64) (PastExam, error) {
	var out PastExam
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		var err error
		if out, err = pastExam(ctx, tx, id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE past_exams SET wait_at = 0, wait_provider = '', wait_question = 0 WHERE user_id = ?1 AND id = ?2`, id)
		return err
	})
	return out, err
}

// NextPastWait returns the user's set that has waited longest for its
// questions to be read; ErrNotFound when none waits.
func (u *UserStore) NextPastWait(ctx context.Context) (PastExam, error) {
	var id int64
	err := u.db.QueryRow(ctx, `SELECT id FROM past_exams WHERE user_id = ?1 AND wait_at != 0 ORDER BY wait_at, id LIMIT 1`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return PastExam{}, ErrNotFound
	}
	if err != nil {
		return PastExam{}, err
	}
	return pastExam(ctx, u.db, id)
}

// PastWaiters returns the users who have sets waiting for their questions
// to be read.
func (s *Store) PastWaiters(ctx context.Context) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT user_id FROM past_exams WHERE wait_at != 0 ORDER BY user_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// StartPastExamJob records the job that reads the questions of one of the
// user's sets, and takes the set out of the line if it waited: enqueue adds
// the job in the same transaction and returns its id. running tells whether
// the job recorded before still holds the work; ErrConflict when it does.
func (u *UserStore) StartPastExamJob(ctx context.Context, id int64, running func(tx tenant.DB, jobID int64) (bool, error),
	enqueue func(tx tenant.DB) (int64, error)) (PastExam, error) {
	var out PastExam
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		e, err := pastExam(ctx, tx, id)
		if err != nil {
			return err
		}
		if e.JobID != 0 {
			busy, err := running(tx, e.JobID)
			if err != nil {
				return err
			}
			if busy {
				return ErrConflict
			}
		}
		if e.JobID, err = enqueue(tx); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE past_exams SET job_id = ?3, wait_at = 0, wait_provider = '', wait_question = 0 WHERE user_id = ?1 AND id = ?2`, id, e.JobID)
		e.WaitAt, e.WaitProvider, e.WaitQuestion, e.Waiting = 0, "", 0, 0
		out = e
		return err
	})
	return out, err
}

// DeletePastExam removes one of the user's sets with its questions and the
// answers given to them, and returns its stored files, which the caller
// deletes from disk.
func (u *UserStore) DeletePastExam(ctx context.Context, id int64) ([]string, error) {
	var files []string
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		e, err := pastExam(ctx, tx, id)
		if err != nil {
			return err
		}
		files = pastStoredFiles(e.Files)
		_, err = tx.Exec(ctx, `DELETE FROM past_exams WHERE user_id = ?1 AND id = ?2`, id)
		return err
	})
	return files, err
}

func pastStoredFiles(list []PastExamFile) []string {
	var files []string
	for _, f := range list {
		for _, name := range []string{f.File, f.SourceFile} {
			if name != "" {
				files = append(files, name)
			}
		}
	}
	return files
}

// coursePastFiles are the stored files of every set of a course.
func coursePastFiles(ctx context.Context, tx tenant.DB, courseID int64) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT f.file, f.source_file FROM past_exam_files f
		JOIN past_exams e ON e.user_id = f.user_id AND e.id = f.exam_id WHERE f.user_id = ?1 AND e.course_id = ?2`, courseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var files []string
	for rows.Next() {
		var f PastExamFile
		if err := rows.Scan(&f.File, &f.SourceFile); err != nil {
			return nil, err
		}
		files = append(files, pastStoredFiles([]PastExamFile{f})...)
	}
	return files, rows.Err()
}

// PastExamFile returns a source of one of the user's sets, with its text.
func (u *UserStore) PastExamFile(ctx context.Context, examID, fileID int64) (PastExamFile, error) {
	var f PastExamFile
	err := u.db.QueryRow(ctx, `SELECT id, position, name, kind, media_type, file, size, source_file, source_size, pages, sha256, text
		FROM past_exam_files WHERE user_id = ?1 AND exam_id = ?2 AND id = ?3`, examID, fileID).
		Scan(&f.ID, &f.Position, &f.Name, &f.Kind, &f.MediaType, &f.File, &f.Size, &f.SourceFile, &f.SourceSize, &f.Pages, &f.SHA256, &f.Text)
	if errors.Is(err, sql.ErrNoRows) {
		return PastExamFile{}, ErrNotFound
	}
	f.HasText = f.Text != ""
	return f, err
}

const pastQuestionColumns = `q.id, q.exam_id, q.position, q.number, q.kind, q.topic, q.points, q.body, q.choices, q.answer, q.explanation, q.est_answer,
	q.regions, q.figures, q.line_from, q.line_to, q.refs, q.similar, q.edited, q.created_at, q.updated_at`

func scanPastQuestion(row interface{ Scan(...any) error }, extra ...any) (PastQuestion, error) {
	var q PastQuestion
	var choices, regions, figures, refs, similar string
	err := row.Scan(append([]any{&q.ID, &q.ExamID, &q.Position, &q.Number, &q.Kind, &q.Topic, &q.Points, &q.Body, &choices, &q.Answer, &q.Explanation, &q.EstAnswer,
		&regions, &figures, &q.LineFrom, &q.LineTo, &refs, &similar, &q.Edited, &q.CreatedAt, &q.UpdatedAt}, extra...)...)
	if err != nil {
		return PastQuestion{}, err
	}
	q.Choices, q.Regions, q.Figures = jsonList[string](choices), jsonList[PastRegion](regions), jsonList[PastRegion](figures)
	q.Refs, q.Similar = jsonList[ChatRef](refs), jsonList[PastSimilar](similar)
	return q, nil
}

// pastQuestionReturned is pastQuestionColumns for a statement that changes
// the table, which has no alias.
var pastQuestionReturned = strings.ReplaceAll(pastQuestionColumns, "q.", "")

func toJSON(v any) string {
	raw, err := json.Marshal(v)
	if err != nil || string(raw) == "null" {
		return "[]"
	}
	return string(raw)
}

func insertPastQuestion(ctx context.Context, tx tenant.DB, examID int64, q PastQuestion) (PastQuestion, error) {
	t := now()
	return scanPastQuestion(tx.QueryRow(ctx, `INSERT INTO past_questions (user_id, exam_id, position, number, kind, topic, points, body, choices, answer, explanation,
			est_answer, regions, figures, line_from, line_to, refs, similar, edited, created_at, updated_at)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16, ?17, ?18, ?19, ?20, ?20) RETURNING `+pastQuestionReturned,
		examID, q.Position, q.Number, q.Kind, q.Topic, q.Points, q.Body, toJSON(q.Choices), q.Answer, q.Explanation,
		q.EstAnswer, toJSON(q.Regions), toJSON(q.Figures), q.LineFrom, q.LineTo, toJSON(q.Refs), toJSON(q.Similar), q.Edited, t))
}

// rereadPastQuestion puts what a job read again in the place of what a
// question said, keeping the question (and the answers given to it): all
// but its place, as the job read it, not changed by the student.
func rereadPastQuestion(ctx context.Context, tx tenant.DB, id int64, q PastQuestion) error {
	_, err := tx.Exec(ctx, `UPDATE past_questions SET number = ?3, kind = ?4, topic = ?5, points = ?6, body = ?7, choices = ?8, answer = ?9,
			explanation = ?10, est_answer = '', regions = ?11, figures = ?12, line_from = ?13, line_to = ?14, edited = 0, updated_at = ?15
		WHERE user_id = ?1 AND id = ?2`,
		id, q.Number, q.Kind, q.Topic, q.Points, q.Body, toJSON(q.Choices), q.Answer, q.Explanation,
		toJSON(q.Regions), toJSON(q.Figures), q.LineFrom, q.LineTo, now())
	return err
}

// ReplacePastQuestions puts list, what a job read of one of the user's sets,
// in the place of its questions, in list's order. A question the student
// changed or wrote stays as it is, and list's question of the same number
// is left out. A question of the same number the student did not change
// takes what list says and keeps the answers given to it; the others go
// with their answers. same tells numbers that are the same; a number two
// questions of the set share matches neither. ErrNotFound when the set is
// gone.
func (u *UserStore) ReplacePastQuestions(ctx context.Context, examID int64, list []PastQuestion, same func(a, b string) bool) error {
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		if _, err := pastExam(ctx, tx, examID); err != nil {
			return err
		}
		had, err := pastQuestions(ctx, tx, examID)
		if err != nil {
			return err
		}
		match := func(number string) int {
			at := -1
			for i, q := range had {
				if same(q.Number, number) {
					if at >= 0 {
						return -1
					}
					at = i
				}
			}
			return at
		}
		used := make([]bool, len(had))
		var order []int64 // the questions in their new order; 0 for one of list to add
		var added []PastQuestion
		for _, q := range list {
			at := match(q.Number)
			if at >= 0 && used[at] {
				at = -1
			}
			switch {
			case at >= 0 && had[at].Edited:
				used[at] = true
				order = append(order, had[at].ID)
			case at >= 0:
				used[at] = true
				if err := rereadPastQuestion(ctx, tx, had[at].ID, q); err != nil {
					return err
				}
				order = append(order, had[at].ID)
			default:
				order = append(order, 0)
				added = append(added, q)
			}
		}
		for i, q := range had {
			switch {
			case used[i]:
			case q.Edited:
				order = append(order, q.ID)
			default:
				if _, err := tx.Exec(ctx, `DELETE FROM past_questions WHERE user_id = ?1 AND id = ?2`, q.ID); err != nil {
					return err
				}
			}
		}
		// Places past any the set has, so that none is taken twice on the way.
		base := len(had) + len(list) + 1
		for i, id := range order {
			if id == 0 {
				q := added[0]
				added = added[1:]
				q.Position = base + i
				if _, err := insertPastQuestion(ctx, tx, examID, q); err != nil {
					return err
				}
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE past_questions SET position = ?3 WHERE user_id = ?1 AND id = ?2`, id, base+i); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE past_questions SET position = position - ?3 WHERE user_id = ?1 AND exam_id = ?2`, examID, base-1)
		return err
	})
}

// RereadPastQuestion puts what a job read again of one of the user's
// questions in its place, keeping its place in its set and the answers given
// to it. ErrNotFound when it is gone.
func (u *UserStore) RereadPastQuestion(ctx context.Context, id int64, q PastQuestion) error {
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM past_questions WHERE user_id = ?1 AND id = ?2)`, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
		return rereadPastQuestion(ctx, tx, id, q)
	})
}

// AddPastQuestion adds a question the student wrote at the end of one of
// their sets. ErrLimit when the set has MaxPastQuestions.
func (u *UserStore) AddPastQuestion(ctx context.Context, examID int64, q PastQuestion) (PastQuestion, error) {
	var out PastQuestion
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		if _, err := pastExam(ctx, tx, examID); err != nil {
			return err
		}
		var count, last int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*), COALESCE(MAX(position), 0) FROM past_questions WHERE user_id = ?1 AND exam_id = ?2`, examID).Scan(&count, &last); err != nil {
			return err
		}
		if count >= MaxPastQuestions {
			return ErrLimit
		}
		q.Position, q.Edited = last+1, true
		var err error
		out, err = insertPastQuestion(ctx, tx, examID, q)
		return err
	})
	return out, err
}

// PastQuestions lists the questions of one of the user's sets in order.
func (u *UserStore) PastQuestions(ctx context.Context, examID int64) ([]PastQuestion, error) {
	return pastQuestions(ctx, u.db, examID)
}

func pastQuestions(ctx context.Context, db tenant.DB, examID int64) ([]PastQuestion, error) {
	rows, err := db.Query(ctx, `SELECT `+pastQuestionColumns+` FROM past_questions q WHERE q.user_id = ?1 AND q.exam_id = ?2 ORDER BY q.position, q.id`, examID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PastQuestion{}
	for rows.Next() {
		q, err := scanPastQuestion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// PastQuestion returns one of the user's questions and the set it is of
// (without its sources).
func (u *UserStore) PastQuestion(ctx context.Context, id int64) (PastQuestion, PastExam, error) {
	var e PastExam
	q, err := scanPastQuestion(u.db.QueryRow(ctx, `SELECT `+pastQuestionColumns+`, e.id, e.course_id, e.name, e.year, e.term, e.kind, e.origin, e.credit, e.job_id, e.created_at
		FROM past_questions q JOIN past_exams e ON e.user_id = q.user_id AND e.id = q.exam_id WHERE q.user_id = ?1 AND q.id = ?2`, id),
		&e.ID, &e.CourseID, &e.Name, &e.Year, &e.Term, &e.Kind, &e.Origin, &e.Credit, &e.JobID, &e.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return PastQuestion{}, PastExam{}, ErrNotFound
	}
	return q, e, err
}

// UpdatePastQuestion keeps what the student changed of one of their
// questions: everything but its place in the set and its estimated answer,
// which is dropped when the answer changes.
func (u *UserStore) UpdatePastQuestion(ctx context.Context, q PastQuestion) (PastQuestion, error) {
	out, err := scanPastQuestion(u.db.QueryRow(ctx, `UPDATE past_questions SET number = ?3, kind = ?4, topic = ?5, points = ?6,
			est_answer = CASE WHEN answer = ?9 AND body = ?7 THEN est_answer ELSE '' END, body = ?7, choices = ?8, answer = ?9, explanation = ?10,
			regions = ?11, figures = ?15, line_from = ?12, line_to = ?13, edited = 1, updated_at = ?14
		WHERE user_id = ?1 AND id = ?2 RETURNING `+pastQuestionReturned,
		q.ID, q.Number, q.Kind, q.Topic, q.Points, q.Body, toJSON(q.Choices), q.Answer, q.Explanation, toJSON(q.Regions), q.LineFrom, q.LineTo, now(),
		toJSON(q.Figures)))
	if errors.Is(err, sql.ErrNoRows) {
		return PastQuestion{}, ErrNotFound
	}
	return out, err
}

// SetPastEstimate keeps the model answer a model wrote for one of the user's
// questions that has no answer of its own.
func (u *UserStore) SetPastEstimate(ctx context.Context, id int64, answer string) error {
	_, err := u.db.Exec(ctx, `UPDATE past_questions SET est_answer = ?3 WHERE user_id = ?1 AND id = ?2 AND answer = ''`, id, answer)
	return err
}

// DeletePastQuestion removes one of the user's questions and the answers
// given to it.
func (u *UserStore) DeletePastQuestion(ctx context.Context, id int64) error {
	res, err := u.db.Exec(ctx, `DELETE FROM past_questions WHERE user_id = ?1 AND id = ?2`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// PastStanding is a question of a course with the set it is of and how the
// student stands with it: how often they answered it and how the last time
// went.
type PastStanding struct {
	PastQuestion
	Exam PastExam
	// Tries counts the answers given; Last is the result of the last one
	// ("" when Tries is 0) and LastAt when it was given.
	Tries  int
	Last   string
	LastAt int64
}

// PastStandings lists every question of the user's course, the newest exam
// first and each set in its order, with how the student stands with it.
func (u *UserStore) PastStandings(ctx context.Context, courseID int64) ([]PastStanding, error) {
	rows, err := u.db.Query(ctx, `SELECT `+pastQuestionColumns+`, e.id, e.course_id, e.name, e.year, e.term, e.kind, e.origin, e.credit, e.job_id, e.created_at,
			(SELECT COUNT(*) FROM past_attempts a WHERE a.user_id = q.user_id AND a.question_id = q.id),
			COALESCE((SELECT a.result FROM past_attempts a WHERE a.user_id = q.user_id AND a.question_id = q.id ORDER BY a.id DESC LIMIT 1), ''),
			COALESCE((SELECT a.created_at FROM past_attempts a WHERE a.user_id = q.user_id AND a.question_id = q.id ORDER BY a.id DESC LIMIT 1), 0)
		FROM past_questions q JOIN past_exams e ON e.user_id = q.user_id AND e.id = q.exam_id
		WHERE q.user_id = ?1 AND e.course_id = ?2 ORDER BY e.year DESC, e.id DESC, q.position, q.id`, courseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PastStanding{}
	for rows.Next() {
		var s PastStanding
		e := &s.Exam
		if s.PastQuestion, err = scanPastQuestion(rows, &e.ID, &e.CourseID, &e.Name, &e.Year, &e.Term, &e.Kind, &e.Origin, &e.Credit, &e.JobID, &e.CreatedAt,
			&s.Tries, &s.Last, &s.LastAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// PastRun is one sitting: questions asked in an order.
type PastRun struct {
	ID        int64
	CourseID  int64
	Mode      string // set, mix or wrong
	ExamID    int64  // of a "set" sitting
	Title     string
	Questions []int64
	CreatedAt int64
	// Answered, Correct and Partial count the questions of the sitting by
	// the last answer given to each in it (PastRuns and PastRun).
	Answered, Correct, Partial int
}

const pastRunColumns = `r.id, r.course_id, r.mode, r.exam_id, r.title, r.questions, r.created_at,
	(SELECT COUNT(DISTINCT a.question_id) FROM past_attempts a WHERE a.user_id = r.user_id AND a.run_id = r.id),
	(SELECT COUNT(*) FROM past_attempts a WHERE a.user_id = r.user_id AND a.run_id = r.id AND a.result = 'correct'
		AND a.id = (SELECT MAX(b.id) FROM past_attempts b WHERE b.user_id = a.user_id AND b.run_id = a.run_id AND b.question_id = a.question_id)),
	(SELECT COUNT(*) FROM past_attempts a WHERE a.user_id = r.user_id AND a.run_id = r.id AND a.result = 'partial'
		AND a.id = (SELECT MAX(b.id) FROM past_attempts b WHERE b.user_id = a.user_id AND b.run_id = a.run_id AND b.question_id = a.question_id))`

func scanPastRun(row interface{ Scan(...any) error }) (PastRun, error) {
	var r PastRun
	var questions string
	if err := row.Scan(&r.ID, &r.CourseID, &r.Mode, &r.ExamID, &r.Title, &questions, &r.CreatedAt, &r.Answered, &r.Correct, &r.Partial); err != nil {
		return PastRun{}, err
	}
	r.Questions = jsonList[int64](questions)
	return r, nil
}

// CreatePastRun starts a sitting in the user's course. ErrNotFound when the
// course is not the user's.
func (u *UserStore) CreatePastRun(ctx context.Context, courseID int64, r PastRun) (PastRun, error) {
	var out PastRun
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		if err := courseExists(ctx, tx, courseID); err != nil {
			return err
		}
		var err error
		out, err = scanPastRun(tx.QueryRow(ctx, `INSERT INTO past_runs (user_id, course_id, mode, exam_id, title, questions, created_at)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7) RETURNING id, course_id, mode, exam_id, title, questions, created_at, 0, 0, 0`,
			courseID, r.Mode, r.ExamID, r.Title, toJSON(r.Questions), now()))
		return err
	})
	return out, err
}

// PastRun returns one of the user's sittings.
func (u *UserStore) PastRun(ctx context.Context, id int64) (PastRun, error) {
	r, err := scanPastRun(u.db.QueryRow(ctx, `SELECT `+pastRunColumns+` FROM past_runs r WHERE r.user_id = ?1 AND r.id = ?2`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return PastRun{}, ErrNotFound
	}
	return r, err
}

// PastRuns lists the sittings of the user's course in which something was
// answered, the newest first, at most limit.
func (u *UserStore) PastRuns(ctx context.Context, courseID int64, limit int) ([]PastRun, error) {
	rows, err := u.db.Query(ctx, `SELECT `+pastRunColumns+` FROM past_runs r WHERE r.user_id = ?1 AND r.course_id = ?2
		AND EXISTS (SELECT 1 FROM past_attempts a WHERE a.user_id = r.user_id AND a.run_id = r.id) ORDER BY r.id DESC LIMIT ?3`, courseID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PastRun{}
	for rows.Next() {
		r, err := scanPastRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PastAttempt is an answer given to a question in a sitting, as marked.
type PastAttempt struct {
	ID          int64
	RunID       int64
	QuestionID  int64
	Answer      string
	Result      string // correct, partial or wrong
	Score       int    // 0 to 100
	GradedBy    string // exact, model or self
	Estimated   bool
	Feedback    string
	ModelAnswer string
	Refs        []ChatRef
	Provider    string
	Model       string
	// InputTokens and OutputTokens are what marking it by a model took.
	InputTokens, OutputTokens int
	CreatedAt                 int64
	// Appeals are the student's appeals of its marking, the oldest first,
	// where it is read with them (PastAppeals); nil elsewhere.
	Appeals []PastAppeal
	// Solved and Tries say how it stands among the answers given to its
	// question, where it is read with them (study's pastSolved): right at the
	// first try ("first"), right on try Tries after answers that were not
	// ("retry"), made right by an appeal ("appeal"); "" when it is not right.
	Solved string
	Tries  int
}

// PastTry is one answer given to a question: which, in which sitting, what
// it says and how it is marked now.
type PastTry struct {
	ID     int64
	RunID  int64
	Answer string
	Result string
}

// PastTries lists every answer given to the user's questions named, by
// question, in the order they were given, whatever sitting it was in.
func (u *UserStore) PastTries(ctx context.Context, questionIDs []int64) (map[int64][]PastTry, error) {
	out := map[int64][]PastTry{}
	if len(questionIDs) == 0 {
		return out, nil
	}
	rows, err := u.db.Query(ctx, `SELECT id, run_id, question_id, answer, result FROM past_attempts
		WHERE user_id = ?1 AND question_id IN (SELECT value FROM json_each(?2)) ORDER BY id`, toJSON(questionIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t PastTry
		var question int64
		if err := rows.Scan(&t.ID, &t.RunID, &question, &t.Answer, &t.Result); err != nil {
			return nil, err
		}
		out[question] = append(out[question], t)
	}
	return out, rows.Err()
}

const pastAttemptColumns = `id, run_id, question_id, answer, result, score, graded_by, estimated, feedback, model_answer, refs, provider, model, input_tokens, output_tokens, created_at`

func scanPastAttempt(row interface{ Scan(...any) error }) (PastAttempt, error) {
	var a PastAttempt
	var refs string
	if err := row.Scan(&a.ID, &a.RunID, &a.QuestionID, &a.Answer, &a.Result, &a.Score, &a.GradedBy, &a.Estimated, &a.Feedback, &a.ModelAnswer, &refs,
		&a.Provider, &a.Model, &a.InputTokens, &a.OutputTokens, &a.CreatedAt); err != nil {
		return PastAttempt{}, err
	}
	a.Refs = jsonList[ChatRef](refs)
	return a, nil
}

// AddPastAttempt keeps an answer as marked. The database refuses a sitting
// or a question that is not the user's.
func (u *UserStore) AddPastAttempt(ctx context.Context, a PastAttempt) (PastAttempt, error) {
	return scanPastAttempt(u.db.QueryRow(ctx, `INSERT INTO past_attempts (user_id, run_id, question_id, answer, result, score, graded_by, estimated, feedback, model_answer,
			refs, provider, model, input_tokens, output_tokens, created_at)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16) RETURNING `+pastAttemptColumns,
		a.RunID, a.QuestionID, a.Answer, a.Result, a.Score, a.GradedBy, a.Estimated, a.Feedback, a.ModelAnswer,
		toJSON(a.Refs), a.Provider, a.Model, a.InputTokens, a.OutputTokens, now()))
}

// LastPastAttemptIn returns the last answer given to the user's question in
// one of their sittings; ErrNotFound when there is none.
func (u *UserStore) LastPastAttemptIn(ctx context.Context, runID, questionID int64) (PastAttempt, error) {
	a, err := scanPastAttempt(u.db.QueryRow(ctx, `SELECT `+pastAttemptColumns+` FROM past_attempts WHERE user_id = ?1 AND run_id = ?2 AND question_id = ?3
		ORDER BY id DESC LIMIT 1`, runID, questionID))
	if errors.Is(err, sql.ErrNoRows) {
		return PastAttempt{}, ErrNotFound
	}
	return a, err
}

// MarkPastAttemptAgain keeps a's marking (its result, score, grader, model
// answer, feedback and what the model took) in place of the one the user's
// answer a.ID had: the same answer marked again, not another one given. The
// tokens add to those its earlier marking took.
func (u *UserStore) MarkPastAttemptAgain(ctx context.Context, a PastAttempt) (PastAttempt, error) {
	out, err := scanPastAttempt(u.db.QueryRow(ctx, `UPDATE past_attempts SET result = ?3, score = ?4, graded_by = ?5, estimated = ?6, feedback = ?7,
			model_answer = ?8, refs = ?9, provider = ?10, model = ?11, input_tokens = input_tokens + ?12, output_tokens = output_tokens + ?13
		WHERE user_id = ?1 AND id = ?2 RETURNING `+pastAttemptColumns,
		a.ID, a.Result, a.Score, a.GradedBy, a.Estimated, a.Feedback, a.ModelAnswer, toJSON(a.Refs), a.Provider, a.Model, a.InputTokens, a.OutputTokens))
	if errors.Is(err, sql.ErrNoRows) {
		return PastAttempt{}, ErrNotFound
	}
	return out, err
}

// RemarkPastAttempt changes how one of the user's answers is marked to what
// the student says it is: an answer the comparison or the model got wrong.
func (u *UserStore) RemarkPastAttempt(ctx context.Context, id int64, result string, score int) (PastAttempt, error) {
	a, err := scanPastAttempt(u.db.QueryRow(ctx, `UPDATE past_attempts SET result = ?3, score = ?4, graded_by = 'self' WHERE user_id = ?1 AND id = ?2 RETURNING `+pastAttemptColumns,
		id, result, score))
	if errors.Is(err, sql.ErrNoRows) {
		return PastAttempt{}, ErrNotFound
	}
	return a, err
}

// PastAttempts lists the answers given in one of the user's sittings, in
// the order they were given.
func (u *UserStore) PastAttempts(ctx context.Context, runID int64) ([]PastAttempt, error) {
	return u.pastAttempts(ctx, `SELECT `+pastAttemptColumns+` FROM past_attempts WHERE user_id = ?1 AND run_id = ?2 ORDER BY id`, runID)
}

// LastPastAttempts returns the last answer given to each question of the
// user's course that has one, by question.
func (u *UserStore) LastPastAttempts(ctx context.Context, courseID int64) (map[int64]PastAttempt, error) {
	list, err := u.pastAttempts(ctx, `SELECT `+pastAttemptColumns+` FROM past_attempts WHERE user_id = ?1
		AND id IN (SELECT MAX(a.id) FROM past_attempts a JOIN past_runs r ON r.user_id = a.user_id AND r.id = a.run_id
			WHERE a.user_id = ?1 AND r.course_id = ?2 GROUP BY a.question_id)`, courseID)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]PastAttempt, len(list))
	for _, a := range list {
		out[a.QuestionID] = a
	}
	return out, nil
}

func (u *UserStore) pastAttempts(ctx context.Context, query string, arg int64) ([]PastAttempt, error) {
	rows, err := u.db.Query(ctx, query, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PastAttempt{}
	for rows.Next() {
		a, err := scanPastAttempt(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
