package study

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"unicode/utf8"

	"harness/internal/extract"
	"harness/internal/llm"
	"harness/internal/semester"
	"harness/internal/study/store"
)

// Past exams of a course ("기출문제", docs/features.md): the student uploads exams of
// earlier years (a PDF, an HWP document, pictures of the pages, a text or
// Markdown file, or text pasted in), a model takes the questions out of them
// with the student's key (pastexam_extract.go), the student checks and
// corrects them, and then answers them (pastexam_solve.go).
//
// A set has one document, one text, or pictures of its pages. Nothing is read
// by a model at upload; that starts with StartPastExtract, when the student
// asks.

// Limits of a past exam.
const (
	MaxPastExamPages = 80      // pages of a document
	MaxPastExamChars = 300_000 // characters of its text, or of a text pasted in
	// MaxPastExamTokens is the estimated size of the text of one set: an exam
	// is a few pages, and this is what reading its questions may be given.
	MaxPastExamTokens = 120_000

	// MaxPastUploads is how many files of past exams an account may upload
	// in ten minutes: a few dozen exams uploaded at once, pictures included.
	MaxPastUploads = 60

	maxPastName   = 120
	maxPastCredit = 60
)

var pastKinds = []string{"midterm", "final", "quiz", "other"}

// Kinds of question. choice and ox are marked by comparing, short too when
// the source gives the answer; the others by a model.
var pastQuestionKinds = []string{"choice", "ox", "short", "blank", "essay", "code_output", "code"}

// PastMeta is what the student says of a set.
type PastMeta struct {
	Name   string
	Year   int
	Term   string
	Kind   string
	Credit string
}

func cleanPastMeta(m PastMeta, fallback string) (PastMeta, error) {
	bad := func(format string, args ...any) (PastMeta, error) {
		return PastMeta{}, problem(http.StatusBadRequest, "invalid_past_exam", format, args...)
	}
	m.Name, m.Credit = cleanName(m.Name, maxPastName), cleanName(m.Credit, maxPastCredit)
	if m.Name == "" {
		m.Name = cleanName(fallback, maxPastName)
	}
	if m.Name == "" {
		return bad("A past exam needs a name.")
	}
	if m.Year != 0 && (m.Year < 1990 || m.Year > 2100) {
		return bad("The year is between 1990 and 2100, or left out.")
	}
	if m.Term != "" && !(semester.Term{Year: 2000, Season: semester.Season(m.Term)}).Valid() {
		return bad("Unknown semester.")
	}
	if m.Kind == "" {
		m.Kind = "other"
	}
	if !containsString(pastKinds, m.Kind) {
		return bad("The kind is midterm, final, quiz or other.")
	}
	return m, nil
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// pastUpload is an upload read as a source of a past exam: what is kept of
// it in the database, and the temporary files to keep or remove.
type pastUpload struct {
	file  store.PastExamFile
	temps []string // the upload and, of a converted document, its PDF
}

// readPastUpload receives an upload and reads it as a source of a past exam:
// a picture as it is, a PDF with its text (one of scanned pages without), an
// HWP document or presentation with its text and, when it can be converted,
// its PDF, a text file as its text.
func (s *Service) readPastUpload(ctx context.Context, filename string, upload io.Reader) (pastUpload, error) {
	temp, size, sum, err := s.Files.receive(upload, MaxUploadBytes)
	if errors.Is(err, errUpload) {
		return pastUpload{}, problem(http.StatusBadRequest, "upload_failed", "The upload did not arrive completely.")
	}
	if err != nil {
		return pastUpload{}, err
	}
	out := pastUpload{temps: []string{temp}}
	fail := func(err error) (pastUpload, error) {
		s.Files.remove(out.temps...)
		return pastUpload{}, err
	}
	if size > MaxUploadBytes {
		return fail(problem(http.StatusRequestEntityTooLarge, "too_large", "The file is larger than %d MB.", MaxUploadBytes>>20))
	}
	file, err := s.Files.root.Open(temp)
	if err != nil {
		return fail(err)
	}
	defer file.Close()
	head := make([]byte, 1024)
	n, _ := file.ReadAt(head, 0)
	out.file = store.PastExamFile{Name: displayName(filename), Size: size, SHA256: sum}
	if media, ok := sniffImage(head[:n]); ok {
		if size > MaxImageBytes {
			return fail(problem(http.StatusRequestEntityTooLarge, "too_large", "A picture may be at most %d MB.", MaxImageBytes>>20))
		}
		out.file.Kind, out.file.MediaType, out.file.Pages = "image", media, 1
		return out, nil
	}
	kind, ok := sniffDocument(head[:n])
	if !ok {
		return fail(problem(http.StatusUnsupportedMediaType, "unsupported_type", "Only PDF, HWP, PPTX, plain text or Markdown and PNG, JPEG or WebP pictures can be uploaded here."))
	}
	limits := extract.Limits{MaxPages: MaxPastExamPages, MaxChars: MaxPastExamChars, Timeout: ExtractTimeout}
	switch kind {
	case extract.KindPDF:
		doc, err := extract.PDF(ctx, file, limits)
		switch {
		case errors.Is(err, extract.ErrNoText):
			// Scanned pages: read as pictures, by a model that reads them.
			pages, err := extract.PDFPages(ctx, file, limits)
			if err != nil {
				return fail(pastExtractError(err))
			}
			out.file.Kind, out.file.Pages = "pdf", pages
		case err != nil:
			return fail(pastExtractError(err))
		default:
			out.file.Kind, out.file.Pages, out.file.Text = "pdf", doc.Pages, doc.Text
		}
	case extract.KindOffice:
		doc, err := extract.Office(ctx, file, limits)
		if err != nil {
			return fail(pastExtractError(err))
		}
		pdf := s.maybePDF(ctx, file, doc)
		if pdf.temp == "" {
			// Not converted: kept as its text, with nothing to show the pages of.
			out.file.Kind, out.file.Text = "text", doc.Text
			break
		}
		if pdf.doc.Pages > MaxPastExamPages {
			s.Files.remove(pdf.temp)
			return fail(pastExtractError(extract.ErrTooManyPages))
		}
		out.temps = append(out.temps, pdf.temp)
		out.file.Kind, out.file.Pages, out.file.Text = "pdf", pdf.doc.Pages, pdf.doc.Text
		out.file.SourceSize, out.file.Size = size, pdf.size
	case extract.KindText:
		if size > MaxTextBytes {
			return fail(problem(http.StatusRequestEntityTooLarge, "too_large", "A text file may be at most %d MB.", MaxTextBytes>>20))
		}
		data := make([]byte, size)
		if _, err := file.ReadAt(data, 0); err != nil {
			return fail(err)
		}
		doc, err := extract.Text(data, MaxPastExamChars)
		if err != nil {
			return fail(pastExtractError(err))
		}
		out.file.Kind, out.file.Text = "text", doc.Text
	}
	if llm.EstimateTokens(out.file.Text) > MaxPastExamTokens {
		return fail(errPastTooLong)
	}
	return out, nil
}

var errPastTooLong = problem(http.StatusUnprocessableEntity, "past_exam_too_long", "This is too long for one past exam. Upload it in parts.")

// pastExtractError words a refusal of the reader with the limits of a past
// exam.
func pastExtractError(err error) error {
	switch {
	case errors.Is(err, extract.ErrTooManyPages):
		return problem(http.StatusUnprocessableEntity, "too_many_pages", "The document has more than %d pages.", MaxPastExamPages)
	case errors.Is(err, extract.ErrTooMuchText):
		return errPastTooLong
	}
	return extractError(err)
}

// keep gives the temporary files of an upload their permanent names: of a
// text nothing is kept on disk, its text is in the database.
func (s *Service) keepPastUpload(up *pastUpload) error {
	if up.file.Kind == "text" {
		s.Files.remove(up.temps...)
		up.temps = nil
		up.file.Size = int64(len(up.file.Text))
		return nil
	}
	names := make([]string, 0, len(up.temps))
	for i, temp := range up.temps {
		name, err := s.Files.keep(temp)
		if err != nil {
			s.Files.remove(names...)
			s.Files.remove(up.temps[i:]...)
			up.temps = nil
			return err
		}
		names = append(names, name)
	}
	up.temps = names
	if len(names) == 2 {
		// A converted document: the PDF is what is shown, the upload its original.
		up.file.SourceFile, up.file.File = names[0], names[1]
	} else {
		up.file.File = names[0]
	}
	return nil
}

// AddPastExam makes a set in the user's course from one uploaded file: a
// document, a text, or the first picture of its pages (AddPastExamPicture
// adds the others). The type is decided by the content.
func (s *Service) AddPastExam(ctx context.Context, us *store.UserStore, courseID int64, meta PastMeta, filename string, upload io.Reader) (store.PastExam, error) {
	// Checked before a byte of the upload is stored.
	if _, err := us.Course(ctx, courseID); err != nil {
		return store.PastExam{}, storeError(err)
	}
	meta, err := cleanPastMeta(meta, strings.TrimSuffix(displayName(filename), extOf(filename)))
	if err != nil {
		return store.PastExam{}, err
	}
	up, err := s.readPastUpload(ctx, filename, upload)
	if err != nil {
		return store.PastExam{}, err
	}
	if err := s.keepPastUpload(&up); err != nil {
		return store.PastExam{}, err
	}
	exam, err := us.CreatePastExam(ctx, courseID, store.PastExam{Name: meta.Name, Year: meta.Year, Term: meta.Term, Kind: meta.Kind,
		Origin: store.PastUpload, Credit: meta.Credit}, []store.PastExamFile{up.file})
	if err != nil {
		s.Files.remove(up.temps...)
		return store.PastExam{}, storeError(err)
	}
	return exam, nil
}

// extOf is the extension of a file name with its dot, "" when it has none.
func extOf(name string) string {
	name = displayName(name)
	if i := strings.LastIndexByte(name, '.'); i > 0 && len(name)-i <= 6 {
		return name[i:]
	}
	return ""
}

// AddPastExamPicture adds a picture of a further page to a set of pictures.
func (s *Service) AddPastExamPicture(ctx context.Context, us *store.UserStore, examID int64, filename string, upload io.Reader) (store.PastExam, error) {
	if _, err := us.PastExam(ctx, examID); err != nil {
		return store.PastExam{}, storeError(err)
	}
	up, err := s.readPastUpload(ctx, filename, upload)
	if err != nil {
		return store.PastExam{}, err
	}
	if up.file.Kind != "image" {
		s.Files.remove(up.temps...)
		return store.PastExam{}, errPastMixed
	}
	if err := s.keepPastUpload(&up); err != nil {
		return store.PastExam{}, err
	}
	exam, err := us.AddPastExamPictures(ctx, examID, []store.PastExamFile{up.file})
	if err != nil {
		s.Files.remove(up.temps...)
		if errors.Is(err, store.ErrConflict) {
			return store.PastExam{}, errPastMixed
		}
		return store.PastExam{}, storeError(err)
	}
	return exam, nil
}

var errPastMixed = problem(http.StatusBadRequest, "past_exam_mixed", "A past exam is one document, one text, or pictures of its pages.")

// PastePastExam makes a set in the user's course from text typed or pasted
// in: questions copied from somewhere, or Markdown the student put together.
func (s *Service) PastePastExam(ctx context.Context, us *store.UserStore, courseID int64, meta PastMeta, text string) (store.PastExam, error) {
	if _, err := us.Course(ctx, courseID); err != nil {
		return store.PastExam{}, storeError(err)
	}
	meta, err := cleanPastMeta(meta, "붙여넣은 기출")
	if err != nil {
		return store.PastExam{}, err
	}
	if utf8.RuneCountInString(text) > MaxPastExamChars {
		return store.PastExam{}, errPastTooLong
	}
	doc, err := extract.Text([]byte(text), MaxPastExamChars)
	if err != nil {
		return store.PastExam{}, pastExtractError(err)
	}
	if llm.EstimateTokens(doc.Text) > MaxPastExamTokens {
		return store.PastExam{}, errPastTooLong
	}
	exam, err := us.CreatePastExam(ctx, courseID, store.PastExam{Name: meta.Name, Year: meta.Year, Term: meta.Term, Kind: meta.Kind,
		Origin: store.PastPaste, Credit: meta.Credit},
		[]store.PastExamFile{{Name: meta.Name, Kind: "text", Text: doc.Text, Size: int64(len(doc.Text))}})
	return exam, storeError(err)
}

// SavePastMeta changes what the student says of one of their sets.
func (s *Service) SavePastMeta(ctx context.Context, us *store.UserStore, examID int64, meta PastMeta) (store.PastExam, error) {
	exam, err := us.PastExam(ctx, examID)
	if err != nil {
		return store.PastExam{}, storeError(err)
	}
	meta, err = cleanPastMeta(meta, exam.Name)
	if err != nil {
		return store.PastExam{}, err
	}
	exam.Name, exam.Year, exam.Term, exam.Kind, exam.Credit = meta.Name, meta.Year, meta.Term, meta.Kind, meta.Credit
	return exam, storeError(us.UpdatePastExam(ctx, exam))
}

// DeletePastExam removes one of the user's sets with its questions, the
// answers given to them and its stored files. A job reading it finds it gone.
func (s *Service) DeletePastExam(ctx context.Context, us *store.UserStore, examID int64) error {
	files, err := us.DeletePastExam(ctx, examID)
	if err != nil {
		return storeError(err)
	}
	s.Files.remove(files...)
	return nil
}

// OpenPastFile opens the stored file of a source of one of the user's sets:
// the PDF or the picture the page shows. A text has none.
func (s *Service) OpenPastFile(ctx context.Context, us *store.UserStore, examID, fileID int64) (store.PastExamFile, *os.File, error) {
	f, err := us.PastExamFile(ctx, examID, fileID)
	if err != nil {
		return store.PastExamFile{}, nil, storeError(err)
	}
	if f.File == "" {
		return store.PastExamFile{}, nil, errNotFound
	}
	file, err := s.Files.root.Open(f.File)
	if err != nil {
		return store.PastExamFile{}, nil, err
	}
	return f, file, nil
}

// Limits of a question as the student may write it.
const (
	maxPastBody    = 20_000
	maxPastChoice  = 2_000
	maxPastChoices = 12
	maxPastAnswer  = 8_000
	maxPastExplain = 12_000
	maxPastRegions = 8
	maxPastFigures = 8
)

// cleanPastQuestion checks a question the student wrote or changed, of a set
// whose sources have pages pages and, when it is a text, lines lines.
func cleanPastQuestion(q store.PastQuestion, pages, lines int) (store.PastQuestion, error) {
	bad := func(format string, args ...any) (store.PastQuestion, error) {
		return store.PastQuestion{}, problem(http.StatusBadRequest, "invalid_question", format, args...)
	}
	q.Number, q.Topic = cleanName(q.Number, 40), cleanName(q.Topic, 80)
	if !containsString(pastQuestionKinds, q.Kind) {
		return bad("Unknown kind of question.")
	}
	body := strings.ReplaceAll(q.Body, "\r\n", "\n")
	if utf8.RuneCountInString(body) > maxPastBody || utf8.RuneCountInString(q.Answer) > maxPastAnswer || utf8.RuneCountInString(q.Explanation) > maxPastExplain {
		return bad("The question, its answer or its explanation is too long.")
	}
	q.Body = cleanText(body, maxPastBody)
	q.Answer = cleanText(strings.ReplaceAll(q.Answer, "\r\n", "\n"), maxPastAnswer)
	q.Explanation = cleanText(strings.ReplaceAll(q.Explanation, "\r\n", "\n"), maxPastExplain)
	if q.Body == "" {
		return bad("A question needs its text.")
	}
	if q.Points < 0 || q.Points > 1000 {
		return bad("Points are between 0 and 1000.")
	}
	if len(q.Choices) > maxPastChoices {
		return bad("A question has at most %d choices.", maxPastChoices)
	}
	choices := []string{}
	for _, c := range q.Choices {
		if utf8.RuneCountInString(c) > maxPastChoice {
			return bad("A choice is too long.")
		}
		if c = cleanText(c, maxPastChoice); c != "" {
			choices = append(choices, c)
		}
	}
	q.Choices = choices
	if q.Kind != "choice" {
		q.Choices = []string{}
	}
	if len(q.Regions) > maxPastRegions {
		return bad("A question has at most %d areas.", maxPastRegions)
	}
	for _, r := range q.Regions {
		if r.Page < 1 || r.Page > pages || !(extract.Box{X: r.X, Y: r.Y, W: r.W, H: r.H}).Valid() {
			return bad("An area is outside the pages of the exam.")
		}
	}
	if q.Regions == nil {
		q.Regions = []store.PastRegion{}
	}
	if len(q.Figures) > maxPastFigures {
		return bad("A question has at most %d figures.", maxPastFigures)
	}
	for _, r := range q.Figures {
		if r.Page < 1 || r.Page > pages || !(extract.Box{X: r.X, Y: r.Y, W: r.W, H: r.H}).Valid() {
			return bad("A figure is outside the pages of the exam.")
		}
	}
	if q.Figures == nil {
		q.Figures = []store.PastRegion{}
	}
	if q.LineFrom != 0 || q.LineTo != 0 {
		if q.LineFrom < 1 || q.LineTo < q.LineFrom || q.LineTo > lines {
			return bad("The lines are outside the text of the exam.")
		}
	}
	return q, nil
}

// pastExtent is how far the sources of a set go: the pages of what the page
// shows, and the lines of its text when it is a text.
func pastExtent(exam store.PastExam) (pages, lines int) {
	for _, f := range exam.Files {
		pages += f.Pages
		if f.Kind == "text" {
			lines += strings.Count(f.Text, "\n") + 1
		}
	}
	return pages, lines
}

// AddPastQuestion adds a question the student wrote to one of their sets.
func (s *Service) AddPastQuestion(ctx context.Context, us *store.UserStore, examID int64, q store.PastQuestion) (store.PastQuestion, error) {
	exam, err := us.PastExamSources(ctx, examID)
	if err != nil {
		return store.PastQuestion{}, storeError(err)
	}
	pages, lines := pastExtent(exam)
	if q, err = cleanPastQuestion(q, pages, lines); err != nil {
		return store.PastQuestion{}, err
	}
	out, err := us.AddPastQuestion(ctx, examID, q)
	return out, storeError(err)
}

// UpdatePastQuestion keeps what the student changed of one of their
// questions.
func (s *Service) UpdatePastQuestion(ctx context.Context, us *store.UserStore, q store.PastQuestion) (store.PastQuestion, error) {
	_, owner, err := us.PastQuestion(ctx, q.ID)
	if err != nil {
		return store.PastQuestion{}, storeError(err)
	}
	exam, err := us.PastExamSources(ctx, owner.ID)
	if err != nil {
		return store.PastQuestion{}, storeError(err)
	}
	pages, lines := pastExtent(exam)
	id := q.ID
	if q, err = cleanPastQuestion(q, pages, lines); err != nil {
		return store.PastQuestion{}, err
	}
	q.ID = id
	out, err := us.UpdatePastQuestion(ctx, q)
	return out, storeError(err)
}

// DeletePastQuestion removes one of the user's questions.
func (s *Service) DeletePastQuestion(ctx context.Context, us *store.UserStore, id int64) error {
	return storeError(us.DeletePastQuestion(ctx, id))
}

// StartPastExtract puts one of the user's sets in their line of sets whose
// questions are to be read with their key (pastexam_wait.go), and starts its
// reading when its turn has come. The student asks for it; asked again, it
// reads the set anew and what it finds takes the place of the questions the
// set had, but for those the student changed or wrote (ReplacePastQuestions).
// With question (not 0), only that question of the set is read again, in its
// place. A generated set is written again as it was asked for
// (pastexam_predict.go), as a whole.
func (s *Service) StartPastExtract(ctx context.Context, us *store.UserStore, examID int64, provider string, question int64) (store.PastExam, error) {
	exam, err := us.PastExam(ctx, examID)
	if err != nil {
		return store.PastExam{}, storeError(err)
	}
	if exam.Origin == store.PastGenerated && question != 0 {
		return store.PastExam{}, problem(http.StatusBadRequest, "invalid_request", "A written question is not written again alone. Write the set again.")
	}
	if question != 0 {
		_, owner, err := us.PastQuestion(ctx, question)
		if err != nil {
			return store.PastExam{}, storeError(err)
		}
		if owner.ID != examID {
			return store.PastExam{}, storeError(store.ErrNotFound)
		}
	}
	if err := s.checkProvider(ctx, us, provider); err != nil {
		return store.PastExam{}, err
	}
	if PastNeedsPictures(exam) {
		info, _ := s.provider(provider)
		model, _, err := us.SealedKey(ctx, provider)
		if err != nil {
			return store.PastExam{}, storeError(err)
		}
		if !info.Images(model) {
			return store.PastExam{}, problem(http.StatusUnprocessableEntity, "no_vision",
				"The model %s does not read pictures, and this past exam is pictures. Pick a model that reads them.", model)
		}
	}
	_, err = us.WaitPastExam(ctx, examID, provider, question, jobRunning(ctx, s.Queue.ForUser(us.UserID())))
	if errors.Is(err, store.ErrConflict) {
		return store.PastExam{}, problem(http.StatusConflict, "past_exam_busy", "The questions of this past exam are being read, or wait to be.")
	}
	if err != nil {
		return store.PastExam{}, storeError(err)
	}
	if err := s.startPastWaits(ctx, us, 0); err != nil {
		return store.PastExam{}, err
	}
	exam, err = us.PastExam(ctx, examID)
	return exam, storeError(err)
}

// PastNeedsPictures reports whether a set can only be read as pictures: it
// is pictures, or a PDF without text.
func PastNeedsPictures(exam store.PastExam) bool {
	for _, f := range exam.Files {
		if f.Kind == "image" || (f.Kind == "pdf" && !f.HasText) {
			return true
		}
	}
	return false
}

// PastLabel is how a set is called where its name alone says too little:
// "2023 2학기 중간", with its name when it has no year or kind; a generated
// set is its name marked as expected: "예상 기말 · 3~7주".
func PastLabel(e store.PastExam) string {
	if e.Origin == store.PastGenerated {
		return "예상 " + e.Name
	}
	var parts []string
	if e.Year != 0 {
		parts = append(parts, fmt.Sprint(e.Year))
	}
	switch semester.Season(e.Term) {
	case semester.First:
		parts = append(parts, "1학기")
	case semester.Second:
		parts = append(parts, "2학기")
	case semester.Summer:
		parts = append(parts, "여름학기")
	case semester.Winter:
		parts = append(parts, "겨울학기")
	}
	switch e.Kind {
	case "midterm":
		parts = append(parts, "중간")
	case "final":
		parts = append(parts, "기말")
	case "quiz":
		parts = append(parts, "퀴즈")
	}
	if len(parts) == 0 || (e.Year == 0 && e.Kind == "other") {
		return e.Name
	}
	return strings.Join(parts, " ")
}
