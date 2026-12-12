// Command study-convert turns office documents into PDF for the study
// server: HWP and HWPX with rhwp, PPTX with LibreOffice. It runs in a
// container of its own without a network (deploy/podman/study-convert) and
// answers on a Unix socket in a directory it shares with the study server,
// nothing else. The study server shows the PDF as it shows an uploaded one.
//
//	POST /convert?format=hwp|pptx   body: the document; answer: JSON, the PDF
//	                                and, for an HWP document, the text of
//	                                each of its pages
//	GET  /health                    200 when the service is up
//
// study-convert -health asks a running service for /health (the deploy's
// health check). One document is converted at a time; the others wait.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"time"

	"harness/internal/child"
)

const (
	// maxInput is the largest document taken; the study server sends at most
	// its upload limit.
	maxInput = 64 << 20
	// maxOutput is the largest PDF given back.
	maxOutput = 256 << 20
)

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	health := flag.Bool("health", false, "ask the running service whether it is up, and exit")
	flag.Parse()
	socket := envOr("CONVERT_SOCKET", "/run/convert/convert.sock")
	if *health {
		if err := checkHealth(socket); err != nil {
			fmt.Fprintln(os.Stderr, "study-convert:", err)
			os.Exit(1)
		}
		return
	}
	seconds, err := strconv.Atoi(envOr("CONVERT_SECONDS", "180"))
	if err != nil || seconds <= 0 {
		log.Fatal("study-convert: CONVERT_SECONDS must be a positive whole number")
	}
	c := &converter{
		rhwp:    envOr("CONVERT_RHWP", "/usr/local/bin/rhwp"),
		soffice: envOr("CONVERT_SOFFICE", "/usr/bin/soffice"),
		tmp:     envOr("CONVERT_TMP", os.TempDir()),
		timeout: time.Duration(seconds) * time.Second,
		one:     make(chan struct{}, 1),
	}
	if err := serve(socket, c); err != nil {
		log.Fatalf("study-convert: %v", err)
	}
}

func serve(socket string, c *converter) error {
	_ = os.Remove(socket) // what a stopped service left
	l, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		return err
	}
	srv := &http.Server{Handler: c.handler(), ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shut)
	}()
	log.Printf("study-convert: listening on %s", socket)
	if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func checkHealth(socket string) error {
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
	}}
	res, err := client.Get("http://convert/health")
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("health: %s", res.Status)
	}
	return nil
}

type converter struct {
	rhwp, soffice string
	tmp           string
	timeout       time.Duration
	// one holds a token while a document is being converted.
	one chan struct{}
}

// failure is the answer to a document that was not converted.
type failure struct {
	Error string `json:"error"` // too_large, unsupported, timeout, failed
}

func reply(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(failure{Error: code})
}

func (c *converter) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("POST /convert", c.convert)
	return mux
}

var (
	errTimeout = errors.New("the conversion ran out of time")
	errNoPDF   = errors.New("no PDF came out")
	errNoText  = errors.New("no text of the pages came out")
)

func (c *converter) convert(w http.ResponseWriter, r *http.Request) {
	format := r.URL.Query().Get("format")
	if format != "hwp" && format != "pptx" {
		reply(w, http.StatusBadRequest, "unsupported")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxInput))
	if err != nil {
		reply(w, http.StatusRequestEntityTooLarge, "too_large")
		return
	}
	select {
	case c.one <- struct{}{}:
	case <-r.Context().Done():
		return
	}
	defer func() { <-c.one }()
	start := time.Now()
	res, err := c.run(r.Context(), format, data)
	switch {
	case errors.Is(err, errTimeout):
		log.Printf("study-convert: %s of %d bytes: %v", format, len(data), err)
		reply(w, http.StatusUnprocessableEntity, "timeout")
		return
	case err != nil:
		log.Printf("study-convert: %s of %d bytes: %v", format, len(data), err)
		reply(w, http.StatusUnprocessableEntity, "failed")
		return
	}
	log.Printf("study-convert: %s of %d bytes: a PDF of %d bytes in %.1fs", format, len(data), len(res.PDF), time.Since(start).Seconds())
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(res)
}

// result is the answer to a converted document.
type result struct {
	PDF []byte `json:"pdf"`
	// Pages is the text of each page of the PDF, as Markdown (a table as a
	// Markdown table), for an HWP document; none for a presentation, whose
	// pages are its slides.
	Pages []string `json:"pages,omitempty"`
}

// run converts one document in a directory of its own, which it removes.
func (c *converter) run(ctx context.Context, format string, data []byte) (result, error) {
	dir, err := os.MkdirTemp(c.tmp, "convert-")
	if err != nil {
		return result{}, err
	}
	defer os.RemoveAll(dir)
	home := filepath.Join(dir, "home")
	out := filepath.Join(dir, "out")
	text := filepath.Join(dir, "text")
	for _, d := range []string{home, out, text} {
		if err := os.Mkdir(d, 0o700); err != nil {
			return result{}, err
		}
	}
	// The converters go by the name: an HWPX is a zip, an HWP an OLE file.
	name := "document." + format
	if format == "hwp" && bytes.HasPrefix(data, []byte("PK\x03\x04")) {
		name = "document.hwpx"
	}
	in := filepath.Join(dir, name)
	if err := os.WriteFile(in, data, 0o600); err != nil {
		return result{}, err
	}
	pdf := filepath.Join(out, "document.pdf")
	spec := child.Spec{
		Env: []string{
			"PATH=/usr/local/bin:/usr/bin:/bin",
			"HOME=" + home,
			"LANG=C.UTF-8",
			"TMPDIR=" + dir,
			// rhwp draws with the installed fonts and never fetches any.
			"RHWP_WEBFONT_OFFLINE=1",
			// LibreOffice without a display.
			"SAL_USE_VCLPLUGIN=svp",
		},
		MaxStdout: 1 << 20,
		Timeout:   c.timeout,
	}
	if format == "hwp" {
		spec.Path, spec.Args = c.rhwp, []string{"export-pdf", in, "-o", pdf}
	} else {
		// Hidden slides too: a page is a slide, as the study server reads
		// the presentation.
		spec.Path = c.soffice
		spec.Args = []string{"-env:UserInstallation=file://" + filepath.Join(dir, "profile"),
			"--headless", "--norestore", "--nolockcheck", "--nodefault", "--nologo",
			"--convert-to", `pdf:impress_pdf_Export:{"ExportHiddenSlides":{"type":"boolean","value":"true"}}`,
			"--outdir", out, in}
	}
	if err := runConverter(ctx, spec); err != nil {
		return result{}, err
	}
	var res result
	if res.PDF, err = readPDF(pdf); err != nil {
		return result{}, err
	}
	if format == "hwp" {
		// The text of the same pages, laid out by the same engine: a file
		// per page, document_001.md, document_002.md, ...
		spec.Args = []string{"export-markdown", in, "-o", text}
		if err := runConverter(ctx, spec); err != nil {
			return result{}, err
		}
		if res.Pages, err = readPages(text); err != nil {
			return result{}, err
		}
	}
	return res, nil
}

func runConverter(ctx context.Context, spec child.Spec) error {
	printed, err := child.Output(ctx, spec)
	if errors.Is(err, context.DeadlineExceeded) {
		return errTimeout
	}
	if err != nil {
		return fmt.Errorf("%s %s: %w: %s", filepath.Base(spec.Path), spec.Args[0], err, tail(printed))
	}
	return nil
}

func readPDF(name string) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, errNoPDF
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxOutput+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxOutput || !bytes.HasPrefix(data, []byte("%PDF-")) {
		return nil, errNoPDF
	}
	return data, nil
}

// readPages reads the Markdown files of the pages, in the order of their
// names, which number them.
func readPages(dir string) ([]string, error) {
	names, err := filepath.Glob(filepath.Join(dir, "*.md"))
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, errNoText
	}
	slices.Sort(names)
	pages := make([]string, len(names))
	total := 0
	for i, name := range names {
		data, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		if total += len(data); total > maxOutput {
			return nil, errNoText
		}
		pages[i] = string(data)
	}
	return pages, nil
}

// tail is the end of a converter's output, for the log.
func tail(out []byte) string {
	if len(out) > 400 {
		out = out[len(out)-400:]
	}
	return string(bytes.TrimSpace(out))
}
