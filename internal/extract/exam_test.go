package extract

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"strings"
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

// Question 10 of a past exam as its PDF draws it (a word processor's): each
// line of the code on a white background, the box of the blank (A) inside
// the for loop drawn as four lines with its label shown after all of the
// code, and the output under "Result" as a picture. The label comes back in
// its place in the code as a blank, the backgrounds as nothing, and the
// picture as a figure the question may show, with the picture itself.
func TestExamBlankInCodeAndOutputPicture(t *testing.T) {
	code := []string{"#include <map>", "void count(vector<int> &v) {", "    for (int i = 0; i < v.size(); i++) {", "    }", "}"}
	ys := []float64{700, 686, 672, 620, 606}
	content := "BT /F1 11 Tf 72 740 Td (10. Fill in \\(A\\) so that the program prints Result.) Tj ET "
	for i, line := range code {
		content += fmt.Sprintf("1 1 1 rg 76 %.0f 443 13 re f 0 0 0 rg BT /F1 10 Tf 78 %.0f Td (%s) Tj ET ", ys[i]-3, ys[i], line)
	}
	// The box of the blank: x 100..280, y 630..665, side by side.
	content += "0 0 0 RG 100 665 m 280 665 l S 100 630 m 100 665 l S 100 630 m 280 630 l S 280 630 m 280 665 l S "
	// The frame around the code.
	content += "72 600 m 523 600 l S 72 715 m 523 715 l S 72 600 m 72 715 l S 523 600 m 523 715 l S "
	content += "BT /F1 10 Tf 181 644 Td (\\(A\\)) Tj ET "
	content += "BT /F1 11 Tf 72 560 Td (Result) Tj ET "
	content += "q 46 0 0 50 72 500 cm /Out Do Q"
	rgb := bytes.Repeat([]byte{250, 250, 250}, 40*40)
	exam, err := readExam2(t, pdftest.Pages(pdftest.Page{Content: content, Images: map[string]string{"Out": pdftest.FlateImage(40, 40, rgb)}}), examLimits)
	if err != nil {
		t.Fatal(err)
	}
	page := exam.Pages[0]
	var got []string
	for _, l := range page.Lines {
		got = append(got, l.Kind+":"+l.Text)
	}
	want := []string{
		":10. Fill in (A) so that the program prints Result.",
		":#include <map>", ":void count(vector<int> &v) {", ":for (int i = 0; i < v.size(); i++) {",
		"blank:(A)",
		":}", ":}",
		":Result",
		"figure:",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("lines:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	blank := page.Lines[4].Box
	if !near(blank.X, 100.0/612) || !near(blank.W, 180.0/612) || !near(blank.Y, 1-665.0/792) {
		t.Errorf("the blank is at %+v", blank)
	}
	if len(page.Shown) != 1 || !page.Shown[0].Picture || page.Shown[0].Image == nil || page.Lines[8].Figure != 1 {
		t.Fatalf("figures shown: %+v", page.Shown)
	}
	if f := page.Shown[0].Box; !near(f.X, 72.0/612) || !near(f.Y, 1-550.0/792) || !near(f.H, 50.0/792) {
		t.Errorf("the picture is at %+v", f)
	}
}

// A drawing that is not a box or a table of text is a figure of its own; a
// table drawn with lines is text, and so is a box around text.
func TestExamDrawingsThatAreFigures(t *testing.T) {
	content := "BT /F1 11 Tf 72 740 Td (3. Name the parts of the diagram.) Tj ET " +
		// A diagram: a curve and a slanted line, x 100..300, y 500..650.
		"100 500 m 200 650 l 300 500 c S " +
		// A table of two rows drawn with lines, x 72..400, y 300..340.
		"72 300 m 400 300 l S 72 320 m 400 320 l S 72 340 m 400 340 l S 72 300 m 72 340 l S 400 300 m 400 340 l S " +
		"BT /F1 10 Tf 80 326 Td (process) Tj ET BT /F1 10 Tf 80 306 Td (thread) Tj ET " +
		// A box around a sentence.
		"72 200 m 500 200 l S 72 230 m 500 230 l S 72 200 m 72 230 l S 500 200 m 500 230 l S " +
		"BT /F1 10 Tf 80 210 Td (Explain why a context switch costs time.) Tj ET"
	exam, err := readExam2(t, pdftest.Pages(pdftest.Page{Content: content}), examLimits)
	if err != nil {
		t.Fatal(err)
	}
	page := exam.Pages[0]
	if len(page.Shown) != 1 || page.Shown[0].Picture {
		t.Fatalf("figures shown: %+v", page.Shown)
	}
	if f := page.Shown[0].Box; !near(f.X, 100.0/612) || !near(f.W, 200.0/612) || !near(f.Y, 1-650.0/792) {
		t.Errorf("the diagram is at %+v", f)
	}
	for _, l := range page.Lines {
		if l.Kind == LineBlank {
			t.Errorf("a blank: %+v", l)
		}
	}
}

// Text under white ink, or under a white box painted over it, is the answer
// of a blank the file still holds: it is marked.
func TestExamCoveredTextIsMarked(t *testing.T) {
	content := "BT /F1 11 Tf 72 700 Td (A process becomes a zombie when) Tj ( its parent has not waited) Tj ET " +
		"BT /F1 11 Tf 72 680 Td (The call that waits is wait.) Tj ET " +
		"1 1 1 rg 155 676 30 14 re f"
	ink := "<< /Type /Annot /Subtype /Ink /Rect [240 695 420 712] /C [1 1 1] /InkList [[240 700 420 700]] >>"
	exam, err := readExam2(t, pdftest.Pages(pdftest.Page{Content: content, Annots: []string{ink}}), examLimits)
	if err != nil {
		t.Fatal(err)
	}
	lines := exam.Pages[0].Lines
	if len(lines) != 2 || !strings.Contains(lines[0].Text, CoveredOpen) || !strings.HasPrefix(lines[0].Text, "A process") ||
		!strings.Contains(lines[1].Text, CoveredOpen) || !strings.HasPrefix(lines[1].Text, "The call") {
		t.Fatalf("lines: %+v", lines)
	}
}
