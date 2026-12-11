package extract

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"

	"harness/internal/extract/pdftest"
)

var lectureLimits = LectureLimits{MaxPages: 10, MaxChars: 5000, MaxImages: 10, MaxImageBytes: 1 << 20, Timeout: 30 * time.Second}

func readLecture2(t *testing.T, data []byte, limits LectureLimits) Lecture {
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
	lecture, err := ReadLecture(context.Background(), f, limits)
	if err != nil {
		t.Fatal(err)
	}
	return lecture
}

// Bold in the handout is the lecturer's emphasis; it comes out marked, and
// only where the font is bold.
func TestLectureMarksTheBoldOfTheOriginal(t *testing.T) {
	lecture := readLecture2(t, pdftest.Pages(pdftest.Page{Content: "BT /F1 12 Tf 72 700 Td (A process is ) Tj /F3 12 Tf (a program in execution) Tj /F1 12 Tf (. Threads share it.) Tj " +
		"0 -20 Td /F3 12 Tf (Deadlock) Tj ET"}), lectureLimits)
	want := "A process is **a program in execution**. Threads share it.\n**Deadlock**"
	if got := lecture.Pages[0].Text; got != want {
		t.Fatalf("text:\n%q\nwant:\n%q", got, want)
	}
}

// A fill-in-the-blank handout hides its answers under white ink or white
// boxes. The answer is still in the page; it comes out marked as covered, and
// text that is merely near a cover, drawn over one, or circled in red is not.
func TestLectureFindsTextHiddenUnderAnnotationsAndShapes(t *testing.T) {
	content := "BT /F1 12 Tf 1 0 0 1 72 700 Tm (The earth is ) Tj 1 0 0 1 150 700 Tm (spherical) Tj 1 0 0 1 220 700 Tm (, said Aristotle.) Tj ET " +
		"BT /F1 12 Tf 1 0 0 1 72 650 Tm (Mitochondria make ) Tj 1 0 0 1 190 650 Tm (ATP) Tj ET " +
		// A white box painted after the second line, over "ATP".
		"1 1 1 rg 185 645 40 20 re f " +
		// A box painted before the third line does not hide it.
		"0.9 0.9 0.9 rg 70 595 200 20 re f BT /F1 12 Tf 1 0 0 1 72 600 Tm (Text on a shaded box) Tj ET " +
		"BT /F1 12 Tf 1 0 0 1 72 550 Tm (Circled in red: ) Tj 1 0 0 1 170 550 Tm (osmosis) Tj ET"
	annots := []string{
		"<< /Type /Annot /Subtype /Ink /Rect [145 695 215 715] /C [1 1 1] /InkList [[150 700 210 710]] >>",
		"<< /Type /Annot /Subtype /Ink /Rect [165 545 225 565] /C [1 0 0] /InkList [[170 550 220 560]] >>",
	}
	page := readLecture2(t, pdftest.Pages(pdftest.Page{Content: content, Annots: annots}), lectureLimits).Pages[0]
	want := "The earth is [[covered: spherical]], said Aristotle.\nMitochondria make [[covered: ATP]]\nText on a shaded box\nCircled in red: osmosis"
	if page.Text != want {
		t.Fatalf("text:\n%q\nwant:\n%q", page.Text, want)
	}
	if page.Covered != 2 {
		t.Fatalf("covered %d, want 2", page.Covered)
	}
}

func testJPEG(t *testing.T, size int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for i := range img.Pix {
		img.Pix[i] = byte(i)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// Pictures come out as files a model can read: a JPEG as it is, samples as
// PNG. A picture repeated on another page (a logo) comes once, and specks
// below the size of anything readable do not come at all.
func TestLecturePassesOnThePicturesOfEachPage(t *testing.T) {
	photo := testJPEG(t, 48)
	rgb := make([]byte, 40*40*3)
	for i := range rgb {
		rgb[i] = 200
	}
	images := map[string]string{"Im1": pdftest.JPEGImage(48, 48, photo), "Im2": pdftest.FlateImage(40, 40, rgb)}
	first := pdftest.Page{
		Content: "BT /F1 12 Tf 72 700 Td (Two pictures) Tj ET q 200 0 0 150 72 400 cm /Im1 Do Q q 100 0 0 100 300 400 cm /Im2 Do Q q 8 0 0 8 72 300 cm /Im2 Do Q",
		Images:  images,
	}
	second := pdftest.Page{Content: "BT /F1 12 Tf 72 700 Td (The same logo again) Tj ET q 100 0 0 100 300 400 cm /Im2 Do Q", Images: images}
	lecture := readLecture2(t, pdftest.Pages(first, second), lectureLimits)
	got := lecture.Pages[0].Images
	if len(got) != 2 || got[0].MediaType != "image/jpeg" || !bytes.Equal(got[0].Data, photo) || got[1].MediaType != "image/png" || got[1].Width != 40 {
		t.Fatalf("pictures of page 1: %+v", got)
	}
	decoded, _, err := image.Decode(bytes.NewReader(got[1].Data))
	if err != nil || color.RGBAModel.Convert(decoded.At(5, 5)).(color.RGBA) != (color.RGBA{200, 200, 200, 255}) {
		t.Fatalf("PNG: %v %v", err, decoded)
	}
	if len(lecture.Pages[1].Images) != 0 || lecture.Pages[1].ImagesLeft != 0 {
		t.Fatalf("page 2 repeats the logo: %+v", lecture.Pages[1])
	}

	// Past the limit, pictures are counted, not passed on.
	limits := lectureLimits
	limits.MaxImages = 1
	if p := readLecture2(t, pdftest.Pages(first), limits).Pages[0]; len(p.Images) != 1 || p.ImagesLeft != 1 {
		t.Fatalf("over the limit: %d pictures, %d left", len(p.Images), p.ImagesLeft)
	}
}

func TestLectureReadsEveryPageAndRefusesWhatPDFRefuses(t *testing.T) {
	lecture := readLecture2(t, pdftest.Text("Page one", "", "Page three"), lectureLimits)
	if len(lecture.Pages) != 3 || lecture.Pages[0].Text != "Page one" || lecture.Pages[1].Text != "" || lecture.Pages[2].Text != "Page three" {
		t.Fatalf("%+v", lecture.Pages)
	}
	path := filepath.Join(t.TempDir(), "upload")
	if err := os.WriteFile(path, []byte("%PDF-1.7 not really"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := ReadLecture(context.Background(), f, lectureLimits); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("err=%v", err)
	}
}
