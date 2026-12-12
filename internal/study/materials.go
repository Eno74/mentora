package study

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strings"

	"harness/internal/extract"
	"harness/internal/llm"
	"harness/internal/study/store"
)

// CreateCourse adds a course to the user's account, of the importance given
// (1 to 5; 0 for the default).
func (s *Service) CreateCourse(ctx context.Context, us *store.UserStore, name string, importance int) (store.Course, error) {
	if name = cleanName(name, 100); name == "" {
		return store.Course{}, problem(http.StatusBadRequest, "invalid_name", "A course needs a name.")
	}
	if importance != 0 && !validImportance(importance) {
		return store.Course{}, invalidSyllabus("Importance is 1 to 5.")
	}
	c, err := us.CreateCourse(ctx, name)
	if err == nil && importance != 0 && importance != store.DefaultImportance {
		_, err = us.SetImportances(ctx, []store.CourseImportance{{CourseID: c.ID, Importance: importance}})
	}
	return c, storeError(err)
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
// The file must be a PDF with extractable text or UTF-8 text.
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
	kind, ok := extract.Sniff(head[:n])
	if !ok {
		return store.Material{}, problem(http.StatusUnsupportedMediaType, "unsupported_type", "Only PDF and plain text or Markdown files can be uploaded.")
	}
	doc, err := readDocument(ctx, file, kind, size)
	if err != nil {
		return store.Material{}, err
	}
	stored, err := s.Files.keep(temp)
	if err != nil {
		return store.Material{}, err
	}
	kept = true
	m, err := us.AddMaterial(ctx, courseID, store.NewMaterial{
		Name:      displayName(filename),
		Kind:      string(kind),
		File:      stored,
		Size:      size,
		Pages:     doc.Pages,
		TextPages: doc.TextPages,
		Chars:     doc.Chars,
		Tokens:    llm.EstimateTokens(doc.Text),
		Text:      doc.Text,
		SHA256:    sum,
	})
	if err != nil {
		s.Files.remove(stored)
		return store.Material{}, storeError(err)
	}
	return m, nil
}

// readDocument takes the text out of an upload of the kind Sniff found, with
// the limits of a material, and words a refusal.
func readDocument(ctx context.Context, file *os.File, kind extract.Kind, size int64) (extract.Document, error) {
	var doc extract.Document
	var err error
	switch kind {
	case extract.KindPDF:
		doc, err = extract.PDF(ctx, file, extract.Limits{MaxPages: MaxPDFPages, MaxChars: MaxChars, Timeout: ExtractTimeout})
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
		return problem(status, "no_text", "No text could be taken from this file. A PDF made of scanned pages has none.")
	case errors.Is(err, extract.ErrUnreadable):
		return problem(status, "unreadable", "The file could not be read. It may be damaged or password-protected.")
	case errors.Is(err, extract.ErrTooManyPages):
		return problem(status, "too_many_pages", "The PDF has more than %d pages.", MaxPDFPages)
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
	file, err := us.DeleteMaterial(ctx, id)
	if err != nil {
		return storeError(err)
	}
	s.Files.remove(file)
	return nil
}
