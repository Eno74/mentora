package extract

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

// The documents in testdata are made by testdata/make-hwp.py; lecture.hwp is
// lecture.hwpx saved as HWP 5 by another program (rhwp).

func readOfficeFile(t *testing.T, data []byte, limits Limits) (Document, error) {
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
	return Office(t.Context(), f, limits)
}

func testdata(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The handout's pages: the saved layout starts the third, a page break the
// second, the second section the fourth. The page header is left out, the
// table is a line per row.
const lectureText = "--- page 1 ---\n" +
	"운영체제 3주차: CPU 스케줄링\n" +
	"스케줄러는 준비 큐에서 다음에 실행할 프로세스를 고른다.\n" +
	"선점 실행 중인 프로세스를 멈추고 CPU를 빼앗는 것\n" +
	"알고리즘 | 선점 | 특징\n" +
	"FCFS | 아니오 | 먼저 온 순서대로\n" +
	"RR | 예 | 시간 할당량마다 교대\n" +
	"\n--- page 2 ---\n" +
	"문맥 교환\n" +
	"문맥 교환은 실행 중인 프로세스의 상태를 저장하고 다음 프로세스의 상태를 불러오는 일이다.\n" +
	"\n--- page 3 ---\n" +
	"응답 시간과 처리량은 서로 맞바꾸는 관계다.\n" +
	"\n--- page 4 ---\n" +
	"부록: 용어 정리"

func TestHWPAndHWPXReadTheSame(t *testing.T) {
	for _, name := range []string{"lecture.hwpx", "lecture.hwp"} {
		doc, err := readOfficeFile(t, testdata(t, name), testLimits)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if doc.Text != lectureText {
			t.Errorf("%s: text:\n%s\nwant:\n%s", name, doc.Text, lectureText)
		}
		if doc.Format != "hwp" || doc.Pages != 4 || doc.TextPages != 4 || doc.Chars != len([]rune(lectureText)) {
			t.Errorf("%s: format=%q pages=%d with text=%d chars=%d", name, doc.Format, doc.Pages, doc.TextPages, doc.Chars)
		}
	}
}

func TestHWPXWithoutTextSaysSo(t *testing.T) {
	if _, err := readOfficeFile(t, testdata(t, "blank.hwpx"), testLimits); !errors.Is(err, ErrNoText) {
		t.Fatalf("err=%v, want ErrNoText", err)
	}
}

// setHWPProperties sets the properties of an HWP 5 file's FileHeader, which
// the compound file keeps as it is (it is not compressed).
func setHWPProperties(t *testing.T, data []byte, props uint32) []byte {
	t.Helper()
	out := bytes.Clone(data)
	at := bytes.Index(out, []byte("HWP Document File"))
	if at < 0 {
		t.Fatal("no FileHeader")
	}
	out[at+36], out[at+37], out[at+38] = byte(props), byte(props>>8), byte(props>>16)
	return out
}

func TestLockedHWPIsRefusedWithItsReason(t *testing.T) {
	hwp := testdata(t, "lecture.hwp")
	for name, c := range map[string]struct {
		props uint32
		want  error
	}{
		"password":                {hwpCompressed | hwpPassword, ErrPassword},
		"distribution (배포용)":      {hwpCompressed | hwpDistribution, ErrDistribution},
		"DRM":                     {hwpCompressed | hwpDRM, ErrDistribution},
		"certificate encryption":  {hwpCompressed | hwpCertCrypt, ErrPassword},
		"plain, as saved (check)": {hwpCompressed, nil},
	} {
		if _, err := readOfficeFile(t, setHWPProperties(t, hwp, c.props), testLimits); !errors.Is(err, c.want) {
			t.Errorf("%s: err=%v, want %v", name, err, c.want)
		}
	}
	encrypted := hwpxFile(t, map[string]string{
		"Contents/section0.xml": section(para("보이지 않는 글")),
		"META-INF/manifest.xml": `<odf:manifest xmlns:odf="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0"><odf:file-entry odf:full-path="Contents/section0.xml"><odf:encryption-data/></odf:file-entry></odf:manifest>`,
	})
	if _, err := readOfficeFile(t, encrypted, testLimits); !errors.Is(err, ErrPassword) {
		t.Errorf("encrypted HWPX: err=%v", err)
	}
}

func TestOtherOfficeFilesAreNotHWP(t *testing.T) {
	// A Word or PowerPoint file in the same containers.
	hwp := testdata(t, "lecture.hwp")
	name := utf16le("FileHeader")
	at := bytes.Index(hwp, name)
	if at < 0 {
		t.Fatal("no FileHeader entry")
	}
	ole := bytes.Clone(hwp)
	copy(ole[at:], utf16le("WordDocum0"))
	docx := zipFile(t, map[string]string{"[Content_Types].xml": "<Types/>", "word/document.xml": "<w:document/>"})
	odt := zipFile(t, map[string]string{"mimetype": "application/vnd.oasis.opendocument.text", "content.xml": "<office:document-content/>"})
	for name, data := range map[string][]byte{"OLE without FileHeader": ole, "docx": docx, "odt": odt, "text": []byte("운영체제 강의 노트입니다. 프로세스와 스레드.")} {
		if _, err := readOfficeFile(t, data, testLimits); !errors.Is(err, ErrOtherOffice) {
			t.Errorf("%s: err=%v, want ErrOtherOffice", name, err)
		}
	}
	// Hangul 3.0 and older wrote a format of their own.
	hwp3 := append([]byte("HWP Document File V3.00 \x1a\x01\x02\x03\x04\x05"), make([]byte, 200)...)
	if !MaybeOffice(hwp3) {
		t.Error("an HWP 3 file is not taken for an HWP file")
	}
	if _, err := readOfficeFile(t, hwp3, testLimits); !errors.Is(err, ErrOldHWP) {
		t.Errorf("HWP 3: err=%v, want ErrOldHWP", err)
	}
}

func TestDamagedHWPIsUnreadable(t *testing.T) {
	hwp := testdata(t, "lecture.hwp")
	hwpx := testdata(t, "lecture.hwpx")
	broken := hwpxFile(t, map[string]string{"Contents/section0.xml": `<hs:sec xmlns:hs="s" xmlns:hp="p"><hp:p><hp:run><hp:t>끝나지 않는 문단`})
	for name, data := range map[string][]byte{
		"truncated HWP":  hwp[:len(hwp)/2],
		"truncated HWPX": hwpx[:len(hwpx)-200],
		"HWPX cut XML":   broken,
		"OLE header only": func() []byte {
			b := bytes.Clone(hwp[:512])
			return b
		}(),
	} {
		if _, err := readOfficeFile(t, data, testLimits); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: err=%v, want ErrUnreadable", name, err)
		}
	}
}

// A document saved without a layout, by a program other than the word
// processor, is cut into pages of about pageChars characters at paragraphs.
func TestHWPXWithoutLayoutGetsPagesOfParagraphs(t *testing.T) {
	line := strings.Repeat("가", 99)
	var body strings.Builder
	for range 70 {
		body.WriteString(para(line))
	}
	limits := testLimits
	limits.MaxChars = 20000
	doc, err := readOfficeFile(t, hwpxFile(t, map[string]string{"Contents/section0.xml": section(body.String())}), limits)
	if err != nil {
		t.Fatal(err)
	}
	// 30 paragraphs of 99 characters reach 2970; the 31st passes 3000.
	if doc.Pages != 3 || !strings.Contains(doc.Text, "--- page 3 ---") {
		t.Fatalf("pages=%d", doc.Pages)
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(doc.Text, "--- page 1 ---\n"), "\n\n--- page 2 ---")
	if n := strings.Count(first, "\n") + 1; n != 31 {
		t.Fatalf("the first page has %d paragraphs", n)
	}
}

func TestHWPLimits(t *testing.T) {
	limits := testLimits
	limits.MaxPages = 3
	if _, err := readOfficeFile(t, testdata(t, "lecture.hwp"), limits); !errors.Is(err, ErrTooManyPages) {
		t.Errorf("4 pages with a limit of 3: err=%v", err)
	}
	limits = testLimits
	limits.MaxChars = 100
	if _, err := readOfficeFile(t, testdata(t, "lecture.hwpx"), limits); !errors.Is(err, ErrTooMuchText) {
		t.Errorf("a limit of 100 characters: err=%v", err)
	}
}

// A document that inflates past the budget is refused, not read in part.
func TestHWPInflationIsBounded(t *testing.T) {
	defer func(was int64) { hwpMaxInflated = was }(hwpMaxInflated)
	hwpMaxInflated = 1 << 20
	body := strings.Repeat(para(strings.Repeat("가", 99)), 3000) // about 1.3 MB of XML
	out := read(hwpxFile(t, map[string]string{"Contents/section0.xml": section(body)}), 100, 1<<20, readOffice)
	if out.Error != "unreadable" {
		t.Fatalf("past the budget: %+v", out.Error)
	}
	hwpMaxInflated = 4 << 20
	if out := read(hwpxFile(t, map[string]string{"Contents/section0.xml": section(body)}), 1000, 1<<20, readOffice); out.Error != "" || out.Pages == 0 {
		t.Fatalf("within the budget: %q, %d pages", out.Error, out.Pages)
	}
}

// A compound file whose directory links make a cycle comes back as a refusal
// or as text, in bounded time.
func TestHWPWithACyclicDirectoryIsContained(t *testing.T) {
	hwp := testdata(t, "lecture.hwp")
	c, err := openCFB(hwp)
	if err != nil {
		t.Fatal(err)
	}
	cycle := bytes.Clone(hwp)
	at := bytes.Index(cycle, utf16le("BodyText"))
	if at < 0 {
		t.Fatal("no BodyText entry")
	}
	// BodyText's siblings: the root's first child, which leads back to it.
	first := c.dir[0].child
	for _, off := range []int{68, 72} {
		cycle[at+off], cycle[at+off+1], cycle[at+off+2], cycle[at+off+3] = byte(first), byte(first>>8), 0, 0
	}
	limits := testLimits
	limits.Timeout = 10 * time.Second
	if _, err := readOfficeFile(t, cycle, limits); err != nil && !errors.Is(err, ErrUnreadable) {
		t.Errorf("err=%v, want a refusal or the text", err)
	}
}

func utf16le(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u), byte(u>>8))
	}
	return b
}

func para(text string) string {
	return fmt.Sprintf(`<hp:p pageBreak="0"><hp:run><hp:t>%s</hp:t></hp:run></hp:p>`, text)
}

func section(body string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><hs:sec xmlns:hs="http://www.hancom.co.kr/hwpml/2011/section" xmlns:hp="http://www.hancom.co.kr/hwpml/2011/paragraph">` +
		body + `</hs:sec>`
}

// hwpxFile is an HWPX package of the given parts.
func hwpxFile(t *testing.T, parts map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	addZip(t, z, "mimetype", []byte("application/hwp+zip"), zip.Store)
	for name, text := range parts {
		addZip(t, z, name, []byte(text), zip.Deflate)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func zipFile(t *testing.T, parts map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	// In the order of the names, so that the same parts make the same file.
	for _, name := range slices.Sorted(maps.Keys(parts)) {
		addZip(t, z, name, []byte(parts[name]), zip.Deflate)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func addZip(t *testing.T, z *zip.Writer, name string, data []byte, method uint16) {
	t.Helper()
	w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: method})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
}
