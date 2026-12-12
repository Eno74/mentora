package study

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"harness/internal/extract"
	"harness/internal/llm"
	"harness/internal/lms"
	"harness/internal/semester"
	"harness/internal/study/store"
)

// CreateCourse adds a course to the user's account, of the importance given
// (1 to 5; 0 for the default), in the semester the student chose (nil: the
// course is shown in the semester it is made in until something finds its
// own).
func (s *Service) CreateCourse(ctx context.Context, us *store.UserStore, name string, importance int, term *semester.Term) (store.Course, error) {
	if name = cleanName(name, 100); name == "" {
		return store.Course{}, problem(http.StatusBadRequest, "invalid_name", "A course needs a name.")
	}
	if importance != 0 && !validImportance(importance) {
		return store.Course{}, invalidSyllabus("Importance is 1 to 5.")
	}
	if term != nil && !validTerm(*term) {
		return store.Course{}, errInvalidTerm
	}
	c, err := us.CreateCourse(ctx, name)
	if err == nil && importance != 0 && importance != store.DefaultImportance {
		_, err = us.SetImportances(ctx, []store.CourseImportance{{CourseID: c.ID, Importance: importance}})
	}
	if err == nil && term != nil {
		c.Term, c.TermBy = *term, store.TermByUser
		err = us.SetCourseTerm(ctx, c.ID, *term, store.TermByUser)
	}
	return c, storeError(err)
}

// validTerm: a semester, or none (the zero Term).
func validTerm(t semester.Term) bool { return t == semester.Term{} || t.Valid() }

var errInvalidTerm = problem(http.StatusBadRequest, "invalid_term", "Unknown semester.")

// CourseTerm is the semester a course is shown in and what set it (a
// store.TermBy...). When nothing has, it is "estimate" and the semester the
// course was made in, which is shown but not stored.
func CourseTerm(c store.Course) (semester.Term, string) {
	if c.TermBy != "" {
		return c.Term, c.TermBy
	}
	return semester.OfDate(time.UnixMilli(c.CreatedAt).In(lms.Seoul)), "estimate"
}

// SetCourseTerm puts the user's course in a semester the student chose (the
// zero Term: none); nothing automatic changes it after.
func (s *Service) SetCourseTerm(ctx context.Context, us *store.UserStore, courseID int64, t semester.Term) error {
	if !validTerm(t) {
		return errInvalidTerm
	}
	return storeError(us.SetCourseTerm(ctx, courseID, t, store.TermByUser))
}

// DeleteCourse removes the user's course with its materials, their stored
// files and its jobs, stopping a job that is running.
func (s *Service) DeleteCourse(ctx context.Context, us *store.UserStore, id int64) error {
	if _, err := us.Course(ctx, id); err != nil {
		return storeError(err)
	}
	if err := s.Queue.ForUser(us.UserID()).DeleteSubject(ctx, CourseSubject(id)); err != nil {
		return err
	}
	files, err := us.DeleteCourse(ctx, id)
	if err != nil {
		return storeError(err)
	}
	s.Files.remove(files...)
	return nil
}

// AddMaterial stores an uploaded file in the user's course and extracts its
// text. The type is decided by the content; filename is kept only as a label.
// The file must be a PDF, an HWP document or a PowerPoint presentation with
// extractable text, or UTF-8 text.
func (s *Service) AddMaterial(ctx context.Context, us *store.UserStore, courseID int64, filename string, upload io.Reader) (store.Material, error) {
	// Checked before a byte of the upload is stored.
	if _, err := us.Course(ctx, courseID); err != nil {
		return store.Material{}, storeError(err)
	}
	temp, size, sum, err := s.Files.receive(upload, MaxUploadBytes)
	if errors.Is(err, errUpload) {
		return store.Material{}, problem(http.StatusBadRequest, "upload_failed", "The upload did not arrive completely.")
	}
	if err != nil {
		return store.Material{}, err
	}
	kept := false
	defer func() {
		if !kept {
			s.Files.remove(temp)
		}
	}()
	if size > MaxUploadBytes {
		return store.Material{}, problem(http.StatusRequestEntityTooLarge, "too_large", "The file is larger than %d MB.", MaxUploadBytes>>20)
	}
	// Read-only from here on: this handle is what the PDF worker inherits.
	file, err := s.Files.root.Open(temp)
	if err != nil {
		return store.Material{}, err
	}
	defer file.Close()
	head := make([]byte, 1024)
	n, _ := file.ReadAt(head, 0)
	kind, ok := sniffDocument(head[:n])
	if !ok {
		return store.Material{}, problem(http.StatusUnsupportedMediaType, "unsupported_type", "Only PDF, HWP, PPTX and plain text or Markdown files can be uploaded.")
	}
	doc, err := readDocument(ctx, file, kind, size)
	if err != nil {
		return store.Material{}, err
	}
	pdf := s.maybePDF(ctx, file, doc)
	files, err := s.keepFiles(temp, pdf)
	if err != nil {
		return store.Material{}, err
	}
	kept = true
	m := store.NewMaterial{
		Name:      displayName(filename),
		Kind:      materialKind(doc.Format),
		File:      files[0],
		Size:      size,
		Pages:     pdf.doc.Pages,
		TextPages: pdf.doc.TextPages,
		Chars:     pdf.doc.Chars,
		Tokens:    llm.EstimateTokens(pdf.doc.Text),
		Text:      pdf.doc.Text,
		SHA256:    sum,
		PDFState:  pdf.state,
		PDFReason: pdf.reason,
	}
	if len(files) == 2 {
		m.Kind, m.File, m.Size, m.SourceFile, m.SourceSize = "pdf", files[1], pdf.size, files[0], size
	}
	material, err := us.AddMaterial(ctx, courseID, m)
	if err != nil {
		s.Files.remove(files...)
		return store.Material{}, storeError(err)
	}
	if m.PDFState == store.PDFPending {
		s.pdfs.wake()
	}
	return material, nil
}

// maybePDF is how an upload read as doc is kept: converted to PDF when it is
// an HWP document or a presentation and there is a converter, else as it was
// read.
func (s *Service) maybePDF(ctx context.Context, file *os.File, doc extract.Document) keptPDF {
	if s.Converter == nil || (doc.Format != "hwp" && doc.Format != "pptx") {
		return keptPDF{doc: doc}
	}
	pdf, reason := s.toPDF(ctx, file, doc, uploadConvertWait)
	switch reason {
	case "":
		return keptPDF{doc: pdf.doc, temp: pdf.temp, size: pdf.size, state: store.PDFDone}
	case pdfUnavailable, pdfTimeout:
		// Converted later (RunConversions), when the converter answers
		// again or has the time.
		return keptPDF{doc: doc, state: store.PDFPending, reason: reason}
	}
	return keptPDF{doc: doc, state: store.PDFFailed, reason: reason}
}

// keptPDF is an upload as it is kept: doc is its text (in the PDF's pages
// when temp, the PDF, is not ""), state and reason its store.PDF... state.
type keptPDF struct {
	doc           extract.Document
	temp          string
	size          int64 // of the PDF
	state, reason string
}

// keepFiles keeps the upload temp and the PDF of pdf, if any: the stored
// names, the upload's first.
func (s *Service) keepFiles(temp string, pdf keptPDF) ([]string, error) {
	stored, err := s.Files.keep(temp)
	if err != nil {
		s.Files.remove(pdf.temp)
		return nil, err
	}
	if pdf.temp == "" {
		return []string{stored}, nil
	}
	converted, err := s.Files.keep(pdf.temp)
	if err != nil {
		s.Files.remove(stored, pdf.temp)
		return nil, err
	}
	return []string{stored, converted}, nil
}

// sniffDocument says what an upload is by its first bytes: a PDF, a text
// file or, by its container, maybe an HWP document or a presentation, which
// only reading it tells (extract.ErrOtherOffice).
func sniffDocument(head []byte) (extract.Kind, bool) {
	if extract.MaybeOffice(head) {
		return extract.KindOffice, true
	}
	return extract.Sniff(head)
}

// pagedFormat reports whether a file of the format ("pdf", "hwp", "pptx",
// "text", ...) is read in pages: a PDF, an HWP document, a presentation.
func pagedFormat(format string) bool {
	return format == "pdf" || format == "hwp" || format == "pptx"
}

// materialKind is how a material of a file of the format is kept: a PDF as
// a PDF, the rest as text. The text of an HWP document or a presentation has
// pages, like a PDF's, so lecture notes and transcripts go by its pages; a
// material has pages when Pages is not 0.
func materialKind(format string) string {
	if format == "pdf" {
		return "pdf"
	}
	return "text"
}

// readDocument takes the text out of an upload of the kind sniffDocument
// found, with the limits of a material, and words a refusal.
func readDocument(ctx context.Context, file *os.File, kind extract.Kind, size int64) (extract.Document, error) {
	var doc extract.Document
	var err error
	switch kind {
	case extract.KindPDF:
		doc, err = extract.PDF(ctx, file, extract.Limits{MaxPages: MaxPDFPages, MaxChars: MaxChars, Timeout: ExtractTimeout})
	case extract.KindOffice:
		doc, err = extract.Office(ctx, file, extract.Limits{MaxPages: MaxPDFPages, MaxChars: MaxChars, Timeout: ExtractTimeout})
	case extract.KindText:
		if size > MaxTextBytes {
			return doc, problem(http.StatusRequestEntityTooLarge, "too_large", "A text file may be at most %d MB.", MaxTextBytes>>20)
		}
		data := make([]byte, size)
		if _, err := file.ReadAt(data, 0); err != nil {
			return doc, err
		}
		doc, err = extract.Text(data, MaxChars)
	}
	if err != nil {
		return doc, extractError(err)
	}
	return doc, nil
}

// extractError words each way a file can be refused. A document without text
// is refused here, at upload, so no job can produce notes from nothing.
func extractError(err error) error {
	const status = http.StatusUnprocessableEntity
	switch {
	case errors.Is(err, extract.ErrNoText):
		return problem(status, "no_text", "No text could be taken from this file. A PDF of scanned pages or a document of only pictures has none.")
	case errors.Is(err, extract.ErrUnreadable):
		return problem(status, "unreadable", "The file could not be read. It may be damaged or password-protected.")
	case errors.Is(err, extract.ErrOtherOffice):
		return errOffice
	case errors.Is(err, extract.ErrPassword):
		return problem(status, "hwp_password", "The HWP document is locked with a password. Remove the password in Hangul, save it and upload it again.")
	case errors.Is(err, extract.ErrDistribution):
		return problem(status, "hwp_distribution", "This HWP document is a read-only distribution document; its text cannot be taken. Ask for the original document.")
	case errors.Is(err, extract.ErrOldHWP):
		return problem(http.StatusUnsupportedMediaType, "hwp_old", "This document is in the format of Hangul 97 (HWP 3). Save it in Hangul as .hwp or .hwpx and upload it again.")
	case errors.Is(err, extract.ErrOfficePassword):
		return problem(status, "office_password", "The file is locked with a password. Remove the password, save it and upload it again.")
	case errors.Is(err, extract.ErrOldPPT):
		return errOldPPT
	case errors.Is(err, extract.ErrTooManyPages):
		return problem(status, "too_many_pages", "The document has more than %d pages.", MaxPDFPages)
	case errors.Is(err, extract.ErrTooMuchText):
		return problem(status, "too_much_text", "The file holds more than %d characters of text.", MaxChars)
	case errors.Is(err, extract.ErrNotUTF8):
		return problem(status, "not_utf8", "The text file is not UTF-8. Save it as UTF-8 and upload it again.")
	}
	return err
}

// displayName keeps the last path element of the uploaded file name as a label.
func displayName(filename string) string {
	name := cleanName(path.Base(strings.ReplaceAll(filename, `\`, "/")), 200)
	if name == "" || name == "." || name == ".." || name == "/" {
		return "untitled"
	}
	return name
}

// DeleteMaterial removes the user's material and its stored file.
func (s *Service) DeleteMaterial(ctx context.Context, us *store.UserStore, id int64) error {
	files, err := us.DeleteMaterial(ctx, id)
	if err != nil {
		return storeError(err)
	}
	s.Files.remove(files...)
	return nil
}
