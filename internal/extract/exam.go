package extract

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"log"
	"math"
	"os"
	"strconv"
	"time"
	"unicode/utf8"

	"harness/internal/child"
)

// A past exam is read for its questions, and each question is shown again as
// the part of the page it stands on. So an exam PDF is read line by line with
// where each line is on its page, and what the page draws besides text (its
// pictures and figures) with where that is. Pages are never rendered here:
// the browser draws the page and cuts the area out.
//
// A page without text that is one picture (a scan) comes with that picture,
// for a model that reads pictures.

// Box is an area of a page as it is shown: fractions of its width and height,
// from its top left corner.
type Box struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Valid reports whether b is an area inside the page.
func (b Box) Valid() bool {
	ok := func(v float64) bool { return !math.IsNaN(v) && v >= 0 && v <= 1 }
	return ok(b.X) && ok(b.Y) && ok(b.W) && ok(b.H) && b.W > 0 && b.H > 0 && b.X+b.W <= 1.0001 && b.Y+b.H <= 1.0001
}

// ExamLimits bound the reading of one PDF as a past exam.
type ExamLimits struct {
	MaxPages int
	MaxChars int // text of all pages together
	// MaxImages and MaxImageBytes bound the scans over all pages.
	MaxImages     int
	MaxImageBytes int
	Timeout       time.Duration
}

// Exam is a PDF read as a past exam: one entry per page, in order.
type Exam struct {
	Pages []ExamPage
}

// ExamPage is one page.
type ExamPage struct {
	// Lines are the page's lines of text in reading order.
	Lines []ExamLine `json:"lines"`
	// Figures are where the page shows pictures and drawings.
	Figures []Box `json:"figures"`
	// Scan is the picture of a page that has no text and shows one picture
	// over most of itself, and ScanBox where that picture is on the page.
	Scan    *Image `json:"scan,omitempty"`
	ScanBox Box    `json:"scan_box"`
	// Shown are the figures a question may show by itself, cut out of the
	// page: its pictures and its drawings that are not boxes or tables of
	// text. A line of kind LineFigure stands for each where it is read.
	Shown []ExamFigure `json:"shown"`
}

// ExamFigure is a figure of a page: where it is and, of a picture, the
// picture when it could be taken out of the file.
type ExamFigure struct {
	Box     Box    `json:"box"`
	Picture bool   `json:"picture"`
	Image   *Image `json:"image,omitempty"`
}

// Kinds of line besides text.
const (
	// LineBlank is a box drawn around nothing or a short label (its Text,
	// "(A)"): a blank of the exam, where it stands.
	LineBlank = "blank"
	// LineFigure is a figure of the page (Shown[Figure-1]), where it is read.
	LineFigure = "figure"
)

// ExamLine is a line of text and where it is on its page. Text something
// drawn over it hides (a blank whose answer is still in the file) is marked
// as a lecture's is: [[covered: like this]].
type ExamLine struct {
	Text   string `json:"text"`
	Box    Box    `json:"box"`
	Kind   string `json:"kind,omitempty"`
	Figure int    `json:"figure,omitempty"`
}

// examMode is the first worker argument that asks for an Exam.
const examMode = "exam"

type examOutput struct {
	Error string     `json:"error,omitempty"`
	Pages []ExamPage `json:"pages"`
}

// ReadExam reads a PDF as a past exam in a bounded child process of this
// executable, the way PDF does.
func ReadExam(ctx context.Context, f *os.File, limits ExamLimits) (Exam, error) {
	if os.Getenv(workerEnv) != "" {
		return Exam{}, errInsideWorker
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return Exam{}, fmt.Errorf("extract: rewind: %w", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return Exam{}, fmt.Errorf("extract: locate executable: %w", err)
	}
	stdout, err := child.Output(ctx, child.Spec{
		Path: exe,
		Args: []string{examMode, strconv.Itoa(limits.MaxPages), strconv.Itoa(limits.MaxChars),
			strconv.Itoa(limits.MaxImages), strconv.Itoa(limits.MaxImageBytes)},
		Env:       []string{workerEnv + "=1"},
		StdinFile: f,
		// Text with a box per line, base64 scans, and the JSON around them.
		MaxStdout: int64(limits.MaxChars)*(utf8.UTFMax*2+96) + int64(limits.MaxImageBytes)*4/3 + int64(limits.MaxPages)*(1<<16) + 4096,
		Timeout:   limits.Timeout,
	})
	if err != nil {
		log.Printf("extract: exam worker failed: %v", err)
		return Exam{}, ErrUnreadable
	}
	var out examOutput
	if err := json.Unmarshal(stdout, &out); err != nil {
		log.Printf("extract: exam worker output not understood")
		return Exam{}, ErrUnreadable
	}
	switch out.Error {
	case "":
	case "too_many_pages":
		return Exam{}, ErrTooManyPages
	case "too_much_text":
		return Exam{}, ErrTooMuchText
	default:
		return Exam{}, ErrUnreadable
	}
	if err := checkExam(out.Pages, limits); err != nil {
		log.Printf("extract: exam worker answer refused: %v", err)
		return Exam{}, ErrUnreadable
	}
	return Exam{Pages: out.Pages}, nil
}

// checkExam checks the worker's answer, which came from reading hostile
// input, against the limits it was given.
func checkExam(pages []ExamPage, limits ExamLimits) error {
	if len(pages) < 1 || len(pages) > limits.MaxPages {
		return fmt.Errorf("%d pages", len(pages))
	}
	chars, images, size := 0, 0, 0
	for _, p := range pages {
		if len(p.Shown) > maxShown {
			return fmt.Errorf("shown")
		}
		for _, l := range p.Lines {
			if !utf8.ValidString(l.Text) || !l.Box.Valid() {
				return fmt.Errorf("line")
			}
			switch l.Kind {
			case "", LineBlank:
				if l.Figure != 0 {
					return fmt.Errorf("line")
				}
			case LineFigure:
				if l.Figure < 1 || l.Figure > len(p.Shown) || l.Text != "" {
					return fmt.Errorf("line")
				}
			default:
				return fmt.Errorf("line")
			}
			chars += utf8.RuneCountInString(l.Text)
		}
		for _, f := range p.Shown {
			if !f.Box.Valid() || (f.Image != nil && !f.Picture) {
				return fmt.Errorf("shown")
			}
			if f.Image != nil {
				images++
				size += len(f.Image.Data)
				if err := checkImage(f.Image); err != nil {
					return err
				}
			}
		}
		if len(p.Figures) > maxFigures {
			return fmt.Errorf("figures")
		}
		for _, f := range p.Figures {
			if !f.Valid() {
				return fmt.Errorf("figure")
			}
		}
		if p.Scan == nil {
			continue
		}
		images++
		size += len(p.Scan.Data)
		if err := checkImage(p.Scan); err != nil || !p.ScanBox.Valid() {
			return fmt.Errorf("scan")
		}
	}
	if chars > limits.MaxChars || images > limits.MaxImages || size > limits.MaxImageBytes {
		return fmt.Errorf("over the limits")
	}
	return nil
}

// checkImage checks that a picture from the worker is the file it says.
func checkImage(img *Image) error {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(img.Data))
	if err != nil || "image/"+format != img.MediaType || cfg.Width != img.Width || cfg.Height != img.Height ||
		cfg.Width < 1 || cfg.Height < 1 || cfg.Width > MaxImageSide || cfg.Height > MaxImageSide {
		return fmt.Errorf("picture")
	}
	return nil
}
