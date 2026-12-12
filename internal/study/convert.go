package study

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"harness/internal/extract"
	"harness/internal/llm"
	"harness/internal/study/store"
)

// HWP documents and presentations are shown as they look: each is converted
// to PDF by the converter service (cmd/study-convert, a container of its own
// without a network) when it arrives, and the material is that PDF, read in
// its pages like an uploaded one; the original is kept apart. The text of the
// pages is the converter's for an HWP document (laid out by the same engine
// as the PDF, so the pages agree) and the presentation's own slides for a
// PPTX (a slide is a page of the PDF). A document that is not converted stays
// text with pages, as before, with the reason.

// How long a conversion is waited for, the converter's queue included. An
// upload waits a short while: a document that takes longer is converted after
// it is stored, by RunConversions, which waits long.
const (
	uploadConvertWait = 60 * time.Second
	laterConvertWait  = 10 * time.Minute
)

// maxConvertedPDF is the largest PDF taken from the converter.
const maxConvertedPDF = 200 << 20

// Converter reaches the converter service on its Unix socket.
type Converter struct {
	client *http.Client
}

// NewConverter talks to the converter service listening on socket.
func NewConverter(socket string) *Converter {
	return &Converter{client: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
	}}}
}

// converted is the converter's answer.
type converted struct {
	PDF   []byte   `json:"pdf"`
	Pages []string `json:"pages"`
}

// Why a document was not converted, as pdf_reason keeps it.
const (
	pdfUnavailable = "unavailable"    // the converter did not answer
	pdfTimeout     = "timeout"        // it took too long
	pdfFailed      = "failed"         // the converter could not draw it
	pdfPages       = "pages"          // the PDF's pages and the text's do not agree
	pdfTooMany     = "too_many_pages" // the PDF has more pages than a material may
	pdfStorage     = "storage_full"   // the PDF does not fit the account
	pdfPagesUsed   = "pages_used"     // notes or transcripts go by the text's pages, which the PDF's are not
)

// convert sends a document of the format ("hwp", "pptx") to the converter.
func (c *Converter) convert(ctx context.Context, format string, file *os.File, wait time.Duration) (converted, string) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return converted{}, pdfFailed
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://convert/convert?format="+url.QueryEscape(format), file)
	if err != nil {
		return converted{}, pdfFailed
	}
	res, err := c.client.Do(req)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return converted{}, pdfTimeout
	case err != nil:
		log.Printf("study: converter: %v", err)
		return converted{}, pdfUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		var failure struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&failure)
		if failure.Error == "timeout" {
			return converted{}, pdfTimeout
		}
		return converted{}, pdfFailed
	}
	var out converted
	// Base64 makes four bytes of three.
	if err := json.NewDecoder(io.LimitReader(res.Body, maxConvertedPDF/3*4+MaxChars*utf8.UTFMax*2)).Decode(&out); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return converted{}, pdfTimeout
		}
		return converted{}, pdfFailed
	}
	if !bytes.HasPrefix(out.PDF, []byte("%PDF-")) {
		return converted{}, pdfFailed
	}
	return out, ""
}

// officePDF is a document converted to PDF: its stored PDF (a temporary
// file until kept) and the document's text in the PDF's pages.
type officePDF struct {
	temp string
	size int64
	doc  extract.Document
}

// toPDF converts the office document file, read as doc, to PDF, waiting for
// it up to wait. On failure it returns the reason, and nothing is left on
// disk.
func (s *Service) toPDF(ctx context.Context, file *os.File, doc extract.Document, wait time.Duration) (officePDF, string) {
	res, reason := s.Converter.convert(ctx, doc.Format, file, wait)
	if reason != "" {
		return officePDF{}, reason
	}
	temp, size, _, err := s.Files.receive(bytes.NewReader(res.PDF), maxConvertedPDF)
	if err != nil {
		return officePDF{}, pdfFailed
	}
	pdf, reason := s.pdfText(ctx, temp, doc, res.Pages)
	if reason != "" {
		s.Files.remove(temp)
		return officePDF{}, reason
	}
	return officePDF{temp: temp, size: size, doc: pdf}, ""
}

// pdfText is the text of the document doc in the pages of its PDF, stored
// as temp: pages, the converter's text of each page of an HWP document, or
// the slides of a presentation.
func (s *Service) pdfText(ctx context.Context, temp string, doc extract.Document, pages []string) (extract.Document, string) {
	f, err := s.Files.root.Open(temp)
	if err != nil {
		return doc, pdfFailed
	}
	defer f.Close()
	n, err := extract.PDFPages(ctx, f, extract.Limits{MaxPages: MaxPDFPages, MaxChars: MaxChars, Timeout: ExtractTimeout})
	switch {
	case errors.Is(err, extract.ErrTooManyPages):
		return doc, pdfTooMany
	case err != nil:
		return doc, pdfFailed
	}
	if doc.Format == "pptx" {
		if doc.Pages != n {
			return doc, pdfPages
		}
		return doc, ""
	}
	if len(pages) != n {
		return doc, pdfPages
	}
	out := pagedDocument(doc.Format, pages)
	// The converter's text has to hold what the document does.
	if out.Chars > MaxChars || out.TextPages == 0 {
		return doc, pdfPages
	}
	return out, ""
}

// pagedDocument is the text of pages as an extracted PDF's: "--- page N ---"
// before each.
func pagedDocument(format string, pages []string) extract.Document {
	var b strings.Builder
	doc := extract.Document{Format: format, Pages: len(pages)}
	for i, p := range pages {
		if i > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "--- page %d ---\n", i+1)
		p = strings.TrimSpace(p)
		b.WriteString(p)
		if strings.IndexFunc(p, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) >= 0 {
			doc.TextPages++
		}
	}
	doc.Text = b.String()
	doc.Chars = utf8.RuneCountInString(doc.Text)
	return doc
}

// pdfQueue wakes RunConversions when a material is marked to wait for its
// PDF.
type pdfQueue struct {
	once sync.Once
	c    chan struct{}
}

func (q *pdfQueue) ready() chan struct{} {
	q.once.Do(func() { q.c = make(chan struct{}, 1) })
	return q.c
}

func (q *pdfQueue) wake() {
	select {
	case q.ready() <- struct{}{}:
	default:
	}
}

// RunConversions converts the materials that wait for their PDF, oldest
// first, now, every minute and whenever one is marked to wait, until ctx
// ends. Without a converter it does nothing: they stay text with pages.
func (s *Service) RunConversions(ctx context.Context) {
	if s.Converter == nil {
		return
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-s.pdfs.ready():
		}
		pending, err := s.Store.PendingPDFs(ctx)
		if err != nil {
			log.Printf("study: conversions: %v", err)
		}
		for _, p := range pending {
			if ctx.Err() != nil {
				return
			}
			reason, err := s.convertMaterial(ctx, s.Store.ForUser(p.UserID), p.MaterialID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				log.Printf("study: conversion of a material: %v", err)
			}
			if reason == pdfUnavailable {
				// Tried again on the next round; the rest wait with it.
				break
			}
		}
		timer.Reset(time.Minute)
	}
}

// ConvertMaterial has the user's HWP or PPTX material that failed to
// convert converted to PDF again, after this answer (RunConversions), and
// returns it waiting for that.
func (s *Service) ConvertMaterial(ctx context.Context, us *store.UserStore, id int64) (store.Material, error) {
	m, _, err := us.MaterialFile(ctx, id)
	if err != nil {
		return store.Material{}, storeError(err)
	}
	if s.Converter == nil || m.Kind != "text" || m.Pages == 0 || m.PDFState != store.PDFFailed {
		return store.Material{}, problem(http.StatusBadRequest, "not_convertible", "Only an HWP document or a presentation that was not converted can be converted to PDF.")
	}
	if err := us.SetMaterialPDFState(ctx, id, store.PDFPending, ""); err != nil {
		return store.Material{}, storeError(err)
	}
	s.pdfs.wake()
	m.PDFState, m.PDFReason = store.PDFPending, ""
	return m, nil
}

// convertMaterial converts a material kept as text with pages to PDF and
// returns why it did not, if it did not. A PDF whose pages are not the
// text's is not taken while anything goes by the text's pages.
func (s *Service) convertMaterial(ctx context.Context, us *store.UserStore, id int64) (string, error) {
	m, file, err := us.MaterialFile(ctx, id)
	if err != nil {
		return "", err
	}
	if m.Kind != "text" || m.Pages == 0 {
		return "", store.ErrNotFound
	}
	original, err := s.Files.root.Open(file)
	if err != nil {
		return "", err
	}
	defer original.Close()
	// The document is read again, for its format and, of a presentation,
	// its slides.
	info, err := original.Stat()
	if err != nil {
		return "", err
	}
	doc, err := readDocument(ctx, original, extract.KindOffice, info.Size())
	if err != nil {
		var p *Problem
		if errors.As(err, &p) {
			return p.Code, us.SetMaterialPDFState(ctx, id, store.PDFFailed, p.Code)
		}
		return "", err
	}
	pdf, reason := s.toPDF(ctx, original, doc, laterConvertWait)
	if reason == "" && pdf.doc.Pages != m.Pages {
		used, err := us.MaterialPagesUsed(ctx, id)
		if err != nil {
			s.Files.remove(pdf.temp)
			return "", err
		}
		if used {
			s.Files.remove(pdf.temp)
			reason = pdfPagesUsed
		}
	}
	if reason == pdfUnavailable {
		return reason, nil // still waiting
	}
	if reason != "" {
		return reason, us.SetMaterialPDFState(ctx, id, store.PDFFailed, reason)
	}
	stored, err := s.Files.keep(pdf.temp)
	if err != nil {
		s.Files.remove(pdf.temp)
		return "", err
	}
	err = us.SetMaterialPDF(ctx, id, file, store.MaterialPDF{File: stored, Size: pdf.size, Pages: pdf.doc.Pages, TextPages: pdf.doc.TextPages,
		Chars: pdf.doc.Chars, Tokens: llm.EstimateTokens(pdf.doc.Text), Text: pdf.doc.Text})
	if errors.Is(err, store.ErrFull) {
		s.Files.remove(stored)
		return pdfStorage, us.SetMaterialPDFState(ctx, id, store.PDFFailed, pdfStorage)
	}
	if err != nil {
		s.Files.remove(stored)
		return "", err
	}
	return "", nil
}
