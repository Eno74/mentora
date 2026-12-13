// Command study is the study web service: sign-in, per-user keys, courses and
// materials, and the queue that turns materials into notes.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	// The LMS sync runs at the time of day in each student's time zone; the
	// image may have no zone files of its own.
	_ "time/tzdata"

	"harness/internal/llm"
	"harness/internal/llm/providers"
	"harness/internal/queue"
	"harness/internal/secretbox"
	"harness/internal/sqlitedb"
	"harness/internal/study"
	"harness/internal/study/store"
	"harness/internal/study/web"
)

func main() {
	// A process started to parse one PDF never gets here: it does that and
	// exits while internal/extract is initialized, before any configuration or
	// secret is read.
	if len(os.Args) > 1 && os.Args[1] == "lms-probe" {
		if err := lmsProbe(os.Args[2:]); err != nil {
			log.Fatalf("study lms-probe: %v", err)
		}
		return
	}
	if err := run(); err != nil {
		log.Fatalf("study: %v", err)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func run() error {
	addr := envOr("STUDY_ADDR", "127.0.0.1:8091")
	dataDir := envOr("STUDY_DATA_DIR", "data")
	google := web.DefaultGoogle(os.Getenv("GOOGLE_CLIENT_ID"), os.Getenv("GOOGLE_CLIENT_SECRET"))
	allowed := web.ParseAllowlist(os.Getenv("STUDY_ALLOWED_EMAILS"))
	if err := checkBuild(addr, google); err != nil {
		return err
	}
	if allowed.Empty() {
		log.Print("STUDY_ALLOWED_EMAILS is empty: nobody can sign in")
	}
	// Errors from here name the variable, never its value.
	box, err := secretbox.Load(os.Getenv("STUDY_MASTER_KEY"), os.Getenv("STUDY_MASTER_KEY_FILE"))
	if err != nil {
		return fmt.Errorf("STUDY_MASTER_KEY / STUDY_MASTER_KEY_FILE: %w", err)
	}

	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	db, err := sqlitedb.Open(filepath.Join(dataDir, "study.db"))
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer db.Close()
	st, err := store.Open(db)
	if err != nil {
		return err
	}
	jobs, err := queue.New(db, queue.Options{
		Global:      3,
		PerUser:     1,
		MaxPending:  5,
		MaxAttempts: 2,
		JobTimeout:  30 * time.Minute,
		Poll:        2 * time.Second,
	})
	if err != nil {
		return err
	}
	files, err := study.OpenFiles(filepath.Join(dataDir, "materials"))
	if err != nil {
		return fmt.Errorf("open materials directory: %w", err)
	}
	list, build := providerSet()
	svc := &study.Service{Store: st, Queue: jobs, Box: box, Files: files, Providers: list, NewProvider: build, NewCustom: newCustom, Everytime: everytimeClient(), LMS: lmsConfig()}
	// HWP documents and presentations are converted to PDF by the converter
	// service (deploy/podman/study-convert); without it they stay text.
	if socket := os.Getenv("STUDY_CONVERT_SOCKET"); socket != "" {
		svc.Converter = study.NewConverter(socket)
	}
	server, err := web.New(web.Config{
		PublicURL: os.Getenv("STUDY_PUBLIC_URL"),
		Google:    google,
		Allowed:   allowed,
		WebDir:    envOr("STUDY_WEB_DIR", "web/dist"),
	}, svc)
	if err != nil {
		return fmt.Errorf("STUDY_PUBLIC_URL: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	queueDone := make(chan error, 1)
	go func() { queueDone <- jobs.Run(ctx, svc.Handlers()) }()
	go svc.RunLMSSchedule(ctx)
	go svc.RunConversions(ctx)
	go svc.RunSearchIndex(ctx)
	go svc.RunPastExtracts(ctx)
	go svc.RunMemory(ctx)

	// An upload may take minutes on a slow link, and its answer waits for the
	// text extraction; the header timeout still stops idle connections.
	srv := &http.Server{
		Handler:           server.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       5 * time.Minute,
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	log.Printf("listening on %s", listener.Addr())
	served := make(chan error, 1)
	go func() { served <- srv.Serve(listener) }()

	select {
	case err := <-served:
		return err
	case err := <-queueDone:
		return fmt.Errorf("queue stopped: %w", err)
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		log.Printf("shutdown: %v", err)
	}
	// Running jobs are interrupted and put back in the queue for the next start.
	<-queueDone
	return nil
}

// newCustom builds the OpenAI-compatible provider at the address a user gave,
// reached only at public addresses.
func newCustom(baseURL, apiKey string) llm.Provider { return providers.NewCustom(baseURL, apiKey, nil) }
