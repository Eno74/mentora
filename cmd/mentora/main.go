// Command mentora is the backend of the Mentora desktop app (desktop/): the
// study service for one person, on this computer, with its data in the user's
// application data directory and its API keys in the credential store.
//
// The app starts it and writes a launch token to its standard input. It
// answers on standard output with one line, "MENTORA_READY <origin>", and the
// app opens <origin>/api/desktop/open?token=<token> in its window. When its
// standard input closes, because the app quit or died, it stops.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"time"

	"harness/internal/desktop"
	"harness/internal/desktop/gdrive"
	"harness/internal/desktop/localcli"
	"harness/internal/everytime"
	"harness/internal/llm"
	"harness/internal/llm/providers"
	"harness/internal/queue"
	"harness/internal/sqlitedb"
	"harness/internal/study"
	"harness/internal/study/store"
	"harness/internal/study/web"
)

// The OAuth client ("Desktop app") for the Google Drive copy, set when the app
// is built: go build -ldflags "-X main.googleClientID=... -X main.googleClientSecret=...".
// Google does not treat a desktop client's secret as confidential; it still
// stays out of the repository. MENTORA_GOOGLE_CLIENT_ID and
// MENTORA_GOOGLE_CLIENT_SECRET override both, for development.
var (
	googleClientID     string
	googleClientSecret string
)

// keyringService is the name the app's secrets carry in the credential store.
const keyringService = "Mentora"

// The one account. It never leaves this computer and nothing shows it.
const (
	accountSubject = "desktop"
	accountEmail   = "local@desktop"
)

func main() {
	if err := run(); err != nil {
		log.Fatalf("mentora: %v", err)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

var launchToken = regexp.MustCompile(`^[0-9a-f]{64}$`)

func run() error {
	webDir := flag.String("web", "", "directory of the built page (web/dist)")
	dataDir := flag.String("data", "", "data directory (default: Mentora in the user's application data directory)")
	flag.Parse()
	if *dataDir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		*dataDir = filepath.Join(base, "Mentora")
	}
	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		return err
	}
	logFile, err := openLog(filepath.Join(*dataDir, "logs"))
	if err != nil {
		return err
	}
	defer logFile.Close()
	log.SetOutput(logFile)
	// The app gives this process no console; a crash is written to the log.
	_ = debug.SetCrashOutput(logFile, debug.CrashOptions{})

	stdin := bufio.NewReader(io.LimitReader(os.Stdin, 1<<20))
	line, err := stdin.ReadString('\n')
	token := strings.TrimRight(line, "\r\n")
	if err != nil || !launchToken.MatchString(token) {
		return errors.New("expected a launch token (64 hex digits) on the first line of standard input")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	// The app holds standard input open for as long as it runs.
	go func() {
		_, _ = io.Copy(io.Discard, stdin)
		stop()
	}()

	db, err := sqlitedb.Open(filepath.Join(*dataDir, "mentora.db"))
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer db.Close()
	st, err := store.Open(db)
	if err != nil {
		return err
	}
	jobs, err := queue.New(db, queue.Options{
		Global:      2,
		PerUser:     2,
		MaxPending:  10,
		MaxAttempts: 2,
		// A local AI CLI is slower than an API call: a long lecture note is
		// many runs of a few minutes each.
		JobTimeout: 2 * time.Hour,
		Poll:       2 * time.Second,
	})
	if err != nil {
		return err
	}
	if err := desktop.PrepareSync(db); err != nil {
		return err
	}
	materials := filepath.Join(*dataDir, "materials")
	files, err := study.OpenFiles(materials)
	if err != nil {
		return fmt.Errorf("open materials directory: %w", err)
	}
	defer files.Close()
	user, err := st.SignIn(ctx, accountSubject, accountEmail)
	if err != nil {
		return err
	}
	vault := desktop.Keyring{Service: keyringService}
	// Each run of a local AI CLI works in a folder of its own under this one;
	// what a run that was cut off left behind goes now.
	cliWork := filepath.Join(*dataDir, "cli-work")
	_ = os.RemoveAll(cliWork)
	clis := &localcli.Runner{Work: cliWork}
	svc := &study.Service{
		Store: st, Queue: jobs, Vault: vault, Files: files,
		Providers:   append(providers.List(), localcli.Providers()...),
		NewProvider: func(name, apiKey string) (llm.Provider, error) { return providers.New(name, apiKey, nil) },
		NewCustom:   func(baseURL, apiKey string) llm.Provider { return providers.NewCustom(baseURL, apiKey, nil) },
		Everytime:   everytime.New(),
		Delegate:    clis.Delegate,
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	origin := "http://" + listener.Addr().String()
	device, _ := os.Hostname()
	drive := &desktop.DriveSync{
		OAuth:   gdrive.Google(envOr("MENTORA_GOOGLE_CLIENT_ID", googleClientID), envOr("MENTORA_GOOGLE_CLIENT_SECRET", googleClientSecret)),
		Secrets: vault,
		Sync:    &desktop.Syncer{DB: db, UserID: user.ID, Materials: materials, Temp: *dataDir, Device: device},
		Ctx:     ctx,
	}
	routes := drive.Routes()
	maps.Copy(routes, (&desktop.CLIs{Runner: clis}).Routes())
	server, err := web.New(web.Config{
		PublicURL: origin,
		WebDir:    *webDir,
		Desktop:   &web.Desktop{User: user, LaunchToken: token, Routes: routes},
	}, svc)
	if err != nil {
		return err
	}

	queueDone := make(chan error, 1)
	go func() { queueDone <- jobs.Run(ctx, svc.Handlers()) }()
	go svc.RunSearchIndex(ctx)
	go svc.RunPastExtracts(ctx)
	go svc.RunMemory(ctx)
	srv := &http.Server{
		Handler:           server.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       5 * time.Minute,
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(listener) }()
	log.Printf("listening on %s", origin)
	if _, err := fmt.Fprintf(os.Stdout, "MENTORA_READY %s\n", origin); err != nil {
		return err
	}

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
	// A running job is put back in the queue for the next start.
	<-queueDone
	log.Print("stopped")
	return nil
}

// openLog opens the log for appending. A log over 5 MB is moved aside first,
// so there are at most two.
func openLog(dir string) (*os.File, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "mentora.log")
	if info, err := os.Stat(path); err == nil && info.Size() > 5<<20 {
		_ = os.Rename(path, path+".1")
	}
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
}
