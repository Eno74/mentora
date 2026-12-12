package extract

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"unicode/utf8"
)

// Office documents: Hangul word processor files (HWP 5, HWPX; hwp.go) and
// PowerPoint presentations (PPTX; pptx.go). They come in two containers, an
// OLE compound file or a zip, which Word and Excel files use too; what is
// inside tells them apart.

// officeMode is the first worker argument that asks for an office document.
const officeMode = "office"

var (
	// ErrOtherOffice: a zip or an OLE compound file that is none of the
	// documents read here (a Word or Excel file, an OpenDocument).
	ErrOtherOffice = errors.New("extract: not an HWP document or a PowerPoint presentation")
	// ErrPassword: an HWP document locked with a password.
	ErrPassword = errors.New("extract: the document is locked with a password")
	// ErrDistribution: a distribution document (배포용 문서) or one under DRM:
	// its author made it read-only and its text is not for copying.
	ErrDistribution = errors.New("extract: the document is a read-only distribution document")
	// ErrOldHWP: a file of Hangul 3.0 or older (HWP 3), a format of its own.
	ErrOldHWP = errors.New("extract: an HWP 3 document")
	// ErrOfficePassword: a PowerPoint (or Word, Excel) file locked with a
	// password: its zip is encrypted inside an OLE compound file.
	ErrOfficePassword = errors.New("extract: the office file is locked with a password")
	// ErrOldPPT: a presentation of PowerPoint 97-2003 (.ppt).
	ErrOldPPT = errors.New("extract: a PowerPoint 97-2003 presentation")

	errOtherOffice    = errors.New("not an HWP document or a presentation")
	errPassword       = errors.New("password")
	errDistribution   = errors.New("distribution document")
	errOldHWP         = errors.New("HWP 3 document")
	errOfficePassword = errors.New("encrypted office file")
	errOldPPT         = errors.New("PowerPoint 97-2003 presentation")
	errDamaged        = errors.New("damaged document")
)

var (
	oleMagic  = []byte("\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1")
	zipMagic  = []byte("PK\x03\x04")
	hwp3Magic = []byte("HWP Document File V3")
)

// MaybeOffice reports whether the first bytes can be an office document read
// here: an OLE compound file, a zip or an HWP 3 file. Only Office can tell;
// it answers ErrOtherOffice for the others.
func MaybeOffice(head []byte) bool {
	return bytes.HasPrefix(head, oleMagic) || bytes.HasPrefix(head, zipMagic) || bytes.HasPrefix(head, hwp3Magic)
}

// Office extracts the text of an HWP 5, HWPX or PPTX file in a bounded child
// process of this executable, the way PDF does. The pages of an HWP
// document are as hwp.go says; a presentation has a page per slide.
// Document.Format is "hwp" or "pptx".
func Office(ctx context.Context, f *os.File, limits Limits) (Document, error) {
	out, err := runWorker(ctx, "office", f, []string{officeMode}, limits)
	if err != nil {
		return Document{}, err
	}
	if out.Format != "hwp" && out.Format != "pptx" {
		return Document{}, ErrUnreadable
	}
	if out.Pages == 0 || !usable(withoutPageMarkers(out.Text)) {
		return Document{}, ErrNoText
	}
	return Document{Format: out.Format, Text: out.Text, Pages: out.Pages, TextPages: out.TextPages, Chars: utf8.RuneCountInString(out.Text)}, nil
}

// readOffice is the worker's side of Office.
func readOffice(data []byte, maxPages int, text *textWriter) workerOutput {
	out, err := readOfficeData(data, maxPages, text)
	if err != nil {
		return failure(err)
	}
	out.Text = strings.TrimSpace(text.b.String())
	return out
}

func readOfficeData(data []byte, maxPages int, text *textWriter) (workerOutput, error) {
	switch {
	case bytes.HasPrefix(data, oleMagic):
		c, err := openCFB(data)
		if err != nil {
			return workerOutput{}, err
		}
		if _, ok := c.find("FileHeader"); ok {
			return readHWPWith(text, maxPages, func(d *hwpDoc) error { return d.readHWP5(c, len(data)) })
		}
		// An encrypted PPTX, DOCX or XLSX: the zip is a stream of its own.
		if _, ok := c.find("EncryptedPackage"); ok {
			return workerOutput{}, errOfficePassword
		}
		if _, ok := c.find("PowerPoint Document"); ok {
			return workerOutput{}, errOldPPT
		}
		return workerOutput{}, errOtherOffice
	case bytes.HasPrefix(data, zipMagic):
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return workerOutput{}, errDamaged
		}
		files := make(map[string]*zip.File, len(z.File))
		for _, f := range z.File {
			files[f.Name] = f
		}
		hwpx, err := isHWPX(files)
		switch {
		case err != nil:
			return workerOutput{}, err
		case hwpx:
			return readHWPWith(text, maxPages, func(d *hwpDoc) error { return d.readHWPX(files) })
		case files[pptxPresentation] != nil:
			return readPPTX(files, maxPages, text)
		}
		return workerOutput{}, errOtherOffice
	case bytes.HasPrefix(data, hwp3Magic):
		return workerOutput{}, errOldHWP
	}
	return workerOutput{}, errOtherOffice
}

// readHWPWith writes an HWP document with read.
func readHWPWith(text *textWriter, maxPages int, read func(*hwpDoc) error) (workerOutput, error) {
	d := &hwpDoc{text: text, maxPages: maxPages}
	if err := read(d); err != nil {
		return workerOutput{}, err
	}
	d.endPage()
	return workerOutput{Format: "hwp", Pages: d.pages, TextPages: d.textPages}, nil
}
