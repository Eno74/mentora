package extract

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"harness/internal/extract/pdftest"
)

var examLimits = ExamLimits{MaxPages: 10, MaxChars: 5000, MaxImages: 4, MaxImageBytes: 1 << 20, Timeout: 30 * time.Second}

func readExam2(t *testing.T, data []byte, limits ExamLimits) (Exam, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "upload")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	return ReadExam(context.Background(), f, limits)
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.012 }

// A question is shown again as the part of the page it stands on, so each
// line comes with where it is: fractions of the shown page from its top left.
// The test pages are 612 x 792 points, said only by the page tree's root.
func TestExamLinesComeWithTheirPlaceOnThePage(t *testing.T) {
	exam, err := readExam2(t, pdftest.Pages(
		pdftest.Page{Content: "BT /F1 12 Tf 72 720 Td (1. What does this print?) Tj 0 -14 Td (int main\\(\\) { return 0; }) Tj ET " +
			"BT /F1 12 Tf 1 0 0 1 72 396 Tm (2. True or false) Tj ET"},
		pdftest.Page{Content: "BT /F1 12 Tf 306 100 Td (3. Last one) Tj ET"},
	), examLimits)
	if err != nil {
		t.Fatal(err)
	}
	if len(exam.Pages) != 2 || len(exam.Pages[0].Lines) != 3 || len(exam.Pages[1].Lines) != 1 {
		t.Fatalf("pages and lines: %+v", exam)
	}
	first, second, third := exam.Pages[0].Lines[0], exam.Pages[0].Lines[1], exam.Pages[0].Lines[2]
	if first.Text != "1. What does this print?" || second.Text != "int main() { return 0; }" || third.Text != "2. True or false" {
		t.Errorf("texts: %q, %q, %q", first.Text, second.Text, third.Text)
	}
	// The baseline at 720 of 792 points is 9% down the page; 12-point type is
	// about 1.5% of the page tall.
	if !near(first.Box.X, 72.0/612) || !near(first.Box.Y+first.Box.H, 1-720.0/792+0.004) || first.Box.H < 0.01 || first.Box.H > 0.025 {
		t.Errorf("first line at %+v", first.Box)
	}
	if !(second.Box.Y > first.Box.Y) || !near(second.Box.Y-first.Box.Y, 14.0/792) {
		t.Errorf("the second line is %v under the first", second.Box.Y-first.Box.Y)
	}
	if !near(third.Box.Y+third.Box.H/2, 0.5) {
		t.Errorf("a line in the middle of the page is at %+v", third.Box)
	}
	if last := exam.Pages[1].Lines[0]; !near(last.Box.X, 0.5) || last.Box.Y < 0.8 {
		t.Errorf("a line at the foot of the second page is at %+v", last.Box)
	}
	for _, p := range exam.Pages {
		for _, l := range p.Lines {
			if !l.Box.Valid() {
				t.Errorf("box outside the page: %+v", l)
			}
		}
	}
}

// What a page draws besides text is told with its place, so the area of a
// question can take in the figure under its last line. A rule or an underline
// is not a figure.
func TestExamTellsWhereFiguresAre(t *testing.T) {
	rgb := bytes.Repeat([]byte{200, 30, 30}, 40*40)
	exam, err := readExam2(t, pdftest.Pages(pdftest.Page{
		Content: "BT /F1 12 Tf 72 720 Td (4. Name the parts of the figure.) Tj ET " +
			"q 153 0 0 99 306 396 cm /Im1 Do Q " + // a picture: x 306..459, y 396..495
			"72 200 100 60 re S " + // a drawn box
			"72 650 400 0.5 re f", // a rule
		Images: map[string]string{"Im1": pdftest.FlateImage(40, 40, rgb)},
	}), examLimits)
	if err != nil {
		t.Fatal(err)
	}
	figures := exam.Pages[0].Figures
	if len(figures) != 2 {
		t.Fatalf("figures: %+v", figures)
	}
	if f := figures[0]; !near(f.X, 0.5) || !near(f.W, 0.25) || !near(f.Y, 1-495.0/792) || !near(f.H, 99.0/792) {
		t.Errorf("picture at %+v", f)
	}
	if f := figures[1]; !near(f.X, 72.0/612) || !near(f.W, 100.0/612) || !near(f.Y, 1-260.0/792) || !near(f.H, 60.0/792) {
		t.Errorf("drawing at %+v", f)
	}
	if exam.Pages[0].Scan != nil {
		t.Errorf("a page with text came with a scan")
	}
}

// A scanned exam has no text: each page is one picture. It comes with that
// picture, for a model that reads pictures, and where the picture is.
func TestExamScannedPageComesAsItsPicture(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 120, 160))
	for y := range 160 {
		for x := range 120 {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 90, 255})
		}
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, img, nil); err != nil {
		t.Fatal(err)
	}
	exam, err := readExam2(t, pdftest.Pages(pdftest.Page{
		Content: "q 612 0 0 792 0 0 cm /Scan Do Q",
		Images:  map[string]string{"Scan": pdftest.JPEGImage(120, 160, encoded.Bytes())},
	}), examLimits)
	if err != nil {
		t.Fatal(err)
	}
	page := exam.Pages[0]
	if page.Scan == nil || page.Scan.MediaType != "image/jpeg" || page.Scan.Width != 120 || page.Scan.Height != 160 || len(page.Lines) != 0 {
		t.Fatalf("scan: %+v", page)
	}
	if b := page.ScanBox; !near(b.X, 0) || !near(b.Y, 0) || !near(b.W, 1) || !near(b.H, 1) {
		t.Errorf("the scan is at %+v", b)
	}
}

func TestExamLimits(t *testing.T) {
	two := pdftest.Text("first page of the exam", "second page of the exam")
	limits := examLimits
	limits.MaxPages = 1
	if _, err := readExam2(t, two, limits); err != ErrTooManyPages {
		t.Errorf("two pages with a limit of one: %v", err)
	}
	limits = examLimits
	limits.MaxChars = 10
	if _, err := readExam2(t, two, limits); err != ErrTooMuchText {
		t.Errorf("more text than the limit: %v", err)
	}
	if _, err := readExam2(t, []byte("%PDF-1.4\nnot a pdf at all"), examLimits); err != ErrUnreadable {
		t.Errorf("a broken file: %v", err)
	}
}
