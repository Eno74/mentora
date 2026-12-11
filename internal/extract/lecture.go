package extract

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg" // DecodeConfig of the worker's JPEG answers
	_ "image/png"  // and of its PNG answers
	"io"
	"log"
	"os"
	"strconv"
	"time"
	"unicode/utf8"

	"harness/internal/child"
)

// A lecture note is written from a PDF page by page, so it needs more of each
// page than the plain text a summary reads:
//
//   - Bold text is marked: **like this**. Bold in a lecture handout is the
//     lecturer's emphasis, and the note keeps it and adds none of its own.
//   - Text that something drawn later hides is marked: [[covered: like this]].
//     A fill-in-the-blank handout often has the answer in the page with a white
//     ink annotation or a white box over it. The text is still in the content
//     stream; the marker tells the note that this is a restored answer, not a
//     guess. Pages are never rendered, so nothing has to be removed to read it.
//   - The pictures a page shows, so a model that takes image input can read
//     the text baked into them.

// Marks put into LecturePage.Text.
const (
	BoldOpen     = "**"
	BoldClose    = "**"
	CoveredOpen  = "[[covered: "
	CoveredClose = "]]"
)

// LectureLimits bound the reading of one PDF for a lecture note.
type LectureLimits struct {
	MaxPages int
	MaxChars int // text of all pages together
	// MaxImages and MaxImageBytes bound the pictures over all pages. Pictures
	// past them are counted in ImagesLeft, not returned.
	MaxImages     int
	MaxImageBytes int
	Timeout       time.Duration
}

// Lecture is a PDF read for a lecture note: one entry per page, in order.
type Lecture struct {
	Pages []LecturePage
}

// LecturePage is one page.
type LecturePage struct {
	// Text is the page's text with the marks above.
	Text string `json:"text"`
	// Covered counts stretches of text that were hidden on the page.
	Covered int `json:"covered"`
	// Covers counts the annotations and shapes that hide text on the page.
	Covers int `json:"covers"`
	// Images are the page's pictures, each at most once in the document (a
	// logo on every slide comes with the first page that shows it).
	Images []Image `json:"images"`
	// ImagesLeft counts pictures the page shows that are not in Images: in a
	// format this code does not convert, too large, or past the limits.
	ImagesLeft int `json:"images_left"`
}

// Image is a picture as a JPEG or PNG file.
type Image struct {
	MediaType string `json:"media_type"` // image/jpeg or image/png
	Data      []byte `json:"data"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
}

// MaxImageSide is the longest side of a picture passed on. Larger pictures are
// scaled down or, when that cannot be done here, left out.
const MaxImageSide = 2000

// lectureMode is the first worker argument that asks for a Lecture.
const lectureMode = "lecture"

type lectureOutput struct {
	Error string        `json:"error,omitempty"`
	Pages []LecturePage `json:"pages"`
}

// ReadLecture reads a PDF for a lecture note in a bounded child process of
// this executable, the way PDF does.
func ReadLecture(ctx context.Context, f *os.File, limits LectureLimits) (Lecture, error) {
	if os.Getenv(workerEnv) != "" {
		return Lecture{}, errInsideWorker
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return Lecture{}, fmt.Errorf("extract: rewind: %w", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return Lecture{}, fmt.Errorf("extract: locate executable: %w", err)
	}
	stdout, err := child.Output(ctx, child.Spec{
		Path: exe,
		Args: []string{lectureMode, strconv.Itoa(limits.MaxPages), strconv.Itoa(limits.MaxChars),
			strconv.Itoa(limits.MaxImages), strconv.Itoa(limits.MaxImageBytes)},
		Env:       []string{workerEnv + "=1"},
		StdinFile: f,
		// Text, base64 pictures, and the JSON around them.
		MaxStdout: int64(limits.MaxChars)*utf8.UTFMax*2 + int64(limits.MaxImageBytes)*4/3 + int64(limits.MaxPages)*256 + 4096,
		Timeout:   limits.Timeout,
	})
	if err != nil {
		log.Printf("extract: lecture worker failed: %v", err)
		return Lecture{}, ErrUnreadable
	}
	var out lectureOutput
	if err := json.Unmarshal(stdout, &out); err != nil {
		log.Printf("extract: lecture worker output not understood")
		return Lecture{}, ErrUnreadable
	}
	switch out.Error {
	case "":
	case "too_many_pages":
		return Lecture{}, ErrTooManyPages
	case "too_much_text":
		return Lecture{}, ErrTooMuchText
	default:
		return Lecture{}, ErrUnreadable
	}
	if err := checkLecture(out.Pages, limits); err != nil {
		log.Printf("extract: lecture worker answer refused: %v", err)
		return Lecture{}, ErrUnreadable
	}
	return Lecture{Pages: out.Pages}, nil
}

// checkLecture checks the worker's answer, which came from reading hostile
// input, against the limits it was given.
func checkLecture(pages []LecturePage, limits LectureLimits) error {
	if len(pages) < 1 || len(pages) > limits.MaxPages {
		return fmt.Errorf("%d pages", len(pages))
	}
	chars, images, size := 0, 0, 0
	for _, p := range pages {
		if !utf8.ValidString(p.Text) || p.Covered < 0 || p.Covers < 0 || p.ImagesLeft < 0 {
			return fmt.Errorf("page fields")
		}
		chars += utf8.RuneCountInString(p.Text)
		for _, img := range p.Images {
			images++
			size += len(img.Data)
			cfg, format, err := image.DecodeConfig(bytes.NewReader(img.Data))
			if err != nil || "image/"+format != img.MediaType || cfg.Width != img.Width || cfg.Height != img.Height ||
				img.Width < 1 || img.Height < 1 || img.Width > MaxImageSide || img.Height > MaxImageSide {
				return fmt.Errorf("image")
			}
		}
	}
	if chars > limits.MaxChars || images > limits.MaxImages || size > limits.MaxImageBytes {
		return fmt.Errorf("over the limits")
	}
	return nil
}
