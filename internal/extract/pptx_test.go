package extract

import (
	"bytes"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updatePPTX = flag.Bool("update-pptx", false, "write testdata/lecture.pptx again from lecturePPTX")

// A presentation is made here part by part, as PowerPoint writes it.

const (
	pmlNS = `xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" ` +
		`xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" ` +
		`xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"`
	relsNS   = `xmlns="http://schemas.openxmlformats.org/package/2006/relationships"`
	relTypes = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
)

// shape is a text box; ph, when not "", its placeholder type.
func shape(ph string, paras ...string) string {
	nv := `<p:nvPr/>`
	if ph != "" {
		nv = `<p:nvPr><p:ph type="` + ph + `"/></p:nvPr>`
	}
	var body strings.Builder
	for _, p := range paras {
		body.WriteString(`<a:p>`)
		for i, line := range strings.Split(p, "\n") {
			if i > 0 {
				body.WriteString(`<a:br><a:rPr lang="ko-KR"/></a:br>`)
			}
			fmt.Fprintf(&body, `<a:r><a:rPr lang="ko-KR"/><a:t>%s</a:t></a:r>`, line)
		}
		body.WriteString(`</a:p>`)
	}
	return `<p:sp><p:nvSpPr><p:cNvPr id="2" name="s"/><p:cNvSpPr/>` + nv + `</p:nvSpPr><p:spPr/>` +
		`<p:txBody><a:bodyPr/><a:lstStyle/>` + body.String() + `</p:txBody></p:sp>`
}

func slideXML(shapes ...string) string {
	return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><p:sld ` + pmlNS +
		` xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006"><p:cSld><p:spTree>` +
		`<p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/>` +
		strings.Join(shapes, "") + `</p:spTree></p:cSld></p:sld>`
}

func cell(text string, attrs string) string {
	return `<a:tc` + attrs + `><a:txBody><a:bodyPr/><a:p><a:r><a:t>` + text + `</a:t></a:r></a:p></a:txBody><a:tcPr/></a:tc>`
}

func rels(targets ...string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><Relationships ` + relsNS + `>`)
	for i := 0; i+1 < len(targets); i += 2 {
		fmt.Fprintf(&b, `<Relationship Id="rId%d" Type="%s" Target="%s"/>`, i/2+1, targets[i], targets[i+1])
	}
	b.WriteString(`</Relationships>`)
	return b.String()
}

// presentation lists the slides by the relationships rId1, rId2, … of its
// relationships part, in the order given.
func presentation(slideTargets ...string) map[string]string {
	var ids strings.Builder
	var targets []string
	for i, t := range slideTargets {
		fmt.Fprintf(&ids, `<p:sldId id="%d" r:id="rId%d"/>`, 256+i, i+1)
		targets = append(targets, relTypes+"slide", t)
	}
	return map[string]string{
		"[Content_Types].xml": `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`,
		"ppt/presentation.xml": `<?xml version="1.0" encoding="UTF-8"?><p:presentation ` + pmlNS + `><p:sldIdLst>` + ids.String() +
			`</p:sldIdLst><p:sldSz cx="12192000" cy="6858000"/></p:presentation>`,
		"ppt/_rels/presentation.xml.rels": rels(targets...),
	}
}

func pptxFile(t *testing.T, parts map[string]string) []byte {
	t.Helper()
	return zipFile(t, parts)
}

// lecturePPTX: the slides in the presentation's order (slide3 first, the
// file names do not say it), a slide of only a picture, a table with a
// merged cell, a group, an equation with its fallback picture, a SmartArt
// diagram and speaker notes.
func lecturePPTX(t *testing.T) []byte {
	parts := presentation("slides/slide3.xml", "slides/slide1.xml", "slides/slide2.xml")
	table := `<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="4" name="t"/><p:cNvGraphicFramePr/><p:nvPr/></p:nvGraphicFramePr><p:xfrm/>` +
		`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/table"><a:tbl><a:tblGrid/>` +
		`<a:tr h="1">` + cell("기법", "") + cell("단편화", "") + cell("", "") + `</a:tr>` +
		`<a:tr h="1">` + cell("페이징", ` gridSpan="2"`) + cell("", ` hMerge="1"`) + cell("내부", "") + `</a:tr>` +
		`<a:tr h="1">` + cell("", "") + cell("", "") + cell("", "") + `</a:tr>` +
		`</a:tbl></a:graphicData></a:graphic></p:graphicFrame>`
	group := `<p:grpSp><p:nvGrpSpPr><p:cNvPr id="5" name="g"/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/>` +
		shape("", "TLB는 주소 변환을 캐시한다") + `</p:grpSp>`
	equation := `<mc:AlternateContent><mc:Choice Requires="a14">` + shape("", "유효 접근 시간 = 0.8 × 100") +
		`</mc:Choice><mc:Fallback>` + shape("", "유효 접근 시간 = 0.8 × 100") + `</mc:Fallback></mc:AlternateContent>`
	parts["ppt/slides/slide3.xml"] = slideXML(
		shape("title", "운영체제 4주차: 메모리 관리"),
		shape("body", "논리 주소와 물리 주소", "페이지 테이블은\n페이지 번호를 프레임 번호로 바꾼다"),
		shape("sldNum", "1"),
		shape("ftr", "운영체제 2026"),
		table, group, equation,
	)
	parts["ppt/slides/slide1.xml"] = slideXML(`<p:pic><p:nvPicPr><p:cNvPr id="3" name="그림"/><p:cNvPicPr/><p:nvPr/></p:nvPicPr>` +
		`<p:blipFill><a:blip r:embed="rId2"/></p:blipFill><p:spPr/></p:pic>`)
	parts["ppt/slides/_rels/slide1.xml.rels"] = rels(relTypes+"slideLayout", "../slideLayouts/slideLayout1.xml", relTypes+"image", "../media/image1.png")
	parts["ppt/slides/slide2.xml"] = slideXML(shape("title", "페이지 교체"), shape("dt", "2026-12-12"))
	parts["ppt/slides/_rels/slide2.xml.rels"] = rels(
		relTypes+"notesSlide", "../notesSlides/notesSlide2.xml",
		"http://schemas.microsoft.com/office/2007/relationships/diagramDrawing", "/ppt/diagrams/drawing1.xml",
		relTypes+"hyperlink", "https://example.com/", // External in PowerPoint; a target outside the package anyway
	)
	parts["ppt/diagrams/drawing1.xml"] = `<dsp:drawing xmlns:dsp="http://schemas.microsoft.com/office/drawing/2008/diagram" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">` +
		`<dsp:spTree><dsp:sp><dsp:txBody><a:p><a:r><a:t>FIFO</a:t></a:r></a:p></dsp:txBody></dsp:sp>` +
		`<dsp:sp><dsp:txBody><a:p><a:r><a:t>LRU</a:t></a:r></a:p></dsp:txBody></dsp:sp></dsp:spTree></dsp:drawing>`
	parts["ppt/notesSlides/notesSlide2.xml"] = `<p:notes ` + pmlNS + `><p:cSld><p:spTree>` +
		shape("sldImg") + shape("body", "LRU는 가장 오래 쓰이지 않은 페이지를 내보낸다고 설명할 것") + shape("sldNum", "3") +
		`</p:spTree></p:cSld></p:notes>`
	parts["ppt/media/image1.png"] = "\x89PNG"
	return pptxFile(t, parts)
}

const lecturePPTXText = "--- page 1 ---\n" +
	"운영체제 4주차: 메모리 관리\n" +
	"논리 주소와 물리 주소\n" +
	"페이지 테이블은\n" +
	"페이지 번호를 프레임 번호로 바꾼다\n" +
	"기법 | 단편화 | \n" +
	"페이징 | 내부\n" +
	"TLB는 주소 변환을 캐시한다\n" +
	"유효 접근 시간 = 0.8 × 100\n" +
	"\n--- page 2 ---\n" +
	"\n--- page 3 ---\n" +
	"페이지 교체\n" +
	"FIFO\n" +
	"LRU\n" +
	"[발표자 노트]\n" +
	"LRU는 가장 오래 쓰이지 않은 페이지를 내보낸다고 설명할 것"

// testdata/lecture.pptx is what lecturePPTX makes, for the tests of other
// packages: go test ./internal/extract -run TestPPTXTestdata -update-pptx.
func TestPPTXTestdata(t *testing.T) {
	data := lecturePPTX(t)
	path := filepath.Join("testdata", "lecture.pptx")
	if *updatePPTX {
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(testdata(t, "lecture.pptx"), data) {
		t.Error("testdata/lecture.pptx is not what lecturePPTX makes; run the test with -update-pptx")
	}
}

func TestPPTXIsReadSlideBySlide(t *testing.T) {
	doc, err := readOfficeFile(t, testdata(t, "lecture.pptx"), testLimits)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Text != lecturePPTXText {
		t.Errorf("text:\n%q\nwant:\n%q", doc.Text, lecturePPTXText)
	}
	if doc.Format != "pptx" || doc.Pages != 3 || doc.TextPages != 2 || doc.Chars != len([]rune(lecturePPTXText)) {
		t.Errorf("format=%q pages=%d with text=%d chars=%d", doc.Format, doc.Pages, doc.TextPages, doc.Chars)
	}
}

func TestPPTXOfPicturesHasNoText(t *testing.T) {
	parts := presentation("slides/slide1.xml", "slides/slide2.xml")
	pic := `<p:pic><p:nvPicPr><p:cNvPr id="3" name="그림"/><p:cNvPicPr/><p:nvPr/></p:nvPicPr><p:blipFill/><p:spPr/></p:pic>`
	parts["ppt/slides/slide1.xml"] = slideXML(pic)
	parts["ppt/slides/slide2.xml"] = slideXML(pic, shape("sldNum", "2"))
	if _, err := readOfficeFile(t, pptxFile(t, parts), testLimits); !errors.Is(err, ErrNoText) {
		t.Fatalf("err=%v, want ErrNoText", err)
	}
}

func TestPPTXLimits(t *testing.T) {
	var targets []string
	parts := map[string]string{}
	for i := range 11 {
		name := fmt.Sprintf("slides/slide%d.xml", i+1)
		targets = append(targets, name)
		parts["ppt/"+name] = slideXML(shape("title", fmt.Sprintf("슬라이드 %d: 프로세스와 스레드의 차이", i+1)))
	}
	for k, v := range presentation(targets...) {
		parts[k] = v
	}
	data := pptxFile(t, parts)
	if _, err := readOfficeFile(t, data, testLimits); !errors.Is(err, ErrTooManyPages) {
		t.Errorf("11 slides, at most 10 pages: err=%v", err)
	}
	if _, err := readOfficeFile(t, data, Limits{MaxPages: 20, MaxChars: 100, Timeout: testLimits.Timeout}); !errors.Is(err, ErrTooMuchText) {
		t.Errorf("at most 100 characters: err=%v", err)
	}
	if doc, err := readOfficeFile(t, data, Limits{MaxPages: 11, MaxChars: 5000, Timeout: testLimits.Timeout}); err != nil || doc.Pages != 11 {
		t.Errorf("11 slides allowed: pages=%d err=%v", doc.Pages, err)
	}
}

func TestDamagedPPTXIsUnreadable(t *testing.T) {
	missing := presentation("slides/slide1.xml")
	cut := presentation("slides/slide1.xml")
	cut["ppt/slides/slide1.xml"] = slideXML(shape("title", "끝나지 않는"))[:200]
	notSlide := presentation("slides/slide1.xml")
	notSlide["ppt/_rels/presentation.xml.rels"] = rels(relTypes+"theme", "theme/theme1.xml")
	for name, parts := range map[string]map[string]string{"missing slide": missing, "cut XML": cut, "relationship not to a slide": notSlide} {
		if _, err := readOfficeFile(t, pptxFile(t, parts), testLimits); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: err=%v, want ErrUnreadable", name, err)
		}
	}
}

// renameEntry gives the compound file entry FileHeader of an HWP 5 file
// another name, as if the file were another kind of compound file.
func renameEntry(t *testing.T, hwp []byte, name string) []byte {
	t.Helper()
	at := bytes.Index(hwp, utf16le("FileHeader"))
	if at < 0 {
		t.Fatal("no FileHeader entry")
	}
	out := bytes.Clone(hwp)
	field := append(utf16le(name), 0, 0)
	copy(out[at:at+64], make([]byte, 64))
	copy(out[at:], field)
	binary.LittleEndian.PutUint16(out[at+64:], uint16(len(field)))
	return out
}

func TestOldAndLockedPresentationsAreRefusedWithTheirReason(t *testing.T) {
	hwp := testdata(t, "lecture.hwp")
	for name, c := range map[string]struct {
		data []byte
		want error
	}{
		"PowerPoint 97-2003":            {renameEntry(t, hwp, "PowerPoint Document"), ErrOldPPT},
		"PPTX locked with a password":   {renameEntry(t, hwp, "EncryptedPackage"), ErrOfficePassword},
		"another compound file (Excel)": {renameEntry(t, hwp, "Workbook"), ErrOtherOffice},
	} {
		if _, err := readOfficeFile(t, c.data, testLimits); !errors.Is(err, c.want) {
			t.Errorf("%s: err=%v, want %v", name, err, c.want)
		}
	}
}
