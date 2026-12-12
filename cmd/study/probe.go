package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"harness/internal/lms"
	"harness/internal/secretbox"
	"harness/internal/study"
)

// lmsProbe is `study lms-probe`: it reads pages of a student's LMS with the
// session the server keeps, for the person who keeps the adapter working,
// and writes them under the data directory's lms-probe/ (0600), never to the
// output. The database is opened read-only and nothing in it changes.
//
//	study lms-probe --user 1                          the main page
//	study lms-probe --user 1 --course A20262...       and what a sync reads of the course
//	study lms-probe --user 1 --course A2026... --only \
//	    --get '/ilos/cls/st/...acl?A=1' --post '/ilos/...list.acl?A=1&B=2'
//
// --course makes the course the session's current one first; --get and
// --post (repeatable, in order) then read more of it. Requests are two
// seconds apart.
func lmsProbe(args []string) error {
	fs := flag.NewFlagSet("lms-probe", flag.ContinueOnError)
	user := fs.Int64("user", 0, "the user whose LMS session is read")
	course := fs.String("course", "", "the LMS course key (KJKEY) to enter")
	only := fs.Bool("only", false, "with --course: enter it, then only the --get and --post requests")
	readAll := fs.Bool("read", false, "with --course: read it as a sync does (nothing read before) and print what was found")
	var reqs []string
	fs.Func("get", "a GET request of the LMS (path?query)", func(s string) error { reqs = append(reqs, "GET "+s); return nil })
	fs.Func("post", "a POST request of the LMS (path?form)", func(s string) error { reqs = append(reqs, "POST "+s); return nil })
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *user <= 0 {
		return errors.New("--user is required")
	}
	box, err := secretbox.Load(os.Getenv("STUDY_MASTER_KEY"), os.Getenv("STUDY_MASTER_KEY_FILE"))
	if err != nil {
		return fmt.Errorf("STUDY_MASTER_KEY / STUDY_MASTER_KEY_FILE: %w", err)
	}
	dataDir := envOr("STUDY_DATA_DIR", "data")
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dataDir, "study.db")+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	client, kind, err := study.LMSProbeClient(ctx, db, box, *user, lms.Options{Interval: 2 * time.Second})
	if errors.Is(err, lms.ErrSession) {
		return errors.New("the LMS session is gone: the student signs in again in Settings → School LMS")
	}
	if err != nil {
		return err
	}
	dir := filepath.Join(dataDir, "lms-probe", time.Now().Format("20060102-150405"))
	p, err := lms.NewProbe(client, dir)
	if err != nil {
		return err
	}
	fmt.Println("writing to", dir)
	home, err := p.Get(ctx, "/ilos/main/main_form.acl")
	if err != nil {
		return err
	}
	if kind == "ilos" && !lms.ILOSSignedIn(home) {
		return errors.New("the LMS session ended: the student signs in again in Settings → School LMS")
	}
	if *course != "" && *readAll {
		content, err := lms.NewILOS(client).Content(ctx, lms.Course{ID: *course, Name: *course}, func(string) bool { return false })
		for _, st := range content.Steps {
			fmt.Printf("step %s %d\n", st.What, st.N)
		}
		weeks := map[int]int{}
		for _, f := range content.Files {
			weeks[f.Week]++
		}
		fmt.Printf("files %d (by week %v), deadlines %d, notices %d, videos %d, syllabus %d characters\n",
			len(content.Files), weeks, len(content.Deadlines), len(content.Notices), len(content.Videos), len([]rune(content.Syllabus)))
		for _, d := range content.Deadlines {
			fmt.Printf("deadline %s %s\n", d.Kind, d.Due.Format("2006-01-02 15:04"))
		}
		return err
	}
	if *course != "" {
		if *only {
			_, err = p.EnterILOS(ctx, *course)
		} else {
			err = p.TourILOS(ctx, *course)
		}
		if err != nil {
			return err
		}
	}
	for _, r := range reqs {
		method, ref, _ := strings.Cut(r, " ")
		if method == "GET" {
			_, _ = p.Get(ctx, ref)
			continue
		}
		path, query, _ := strings.Cut(ref, "?")
		form, err := url.ParseQuery(query)
		if err != nil {
			return fmt.Errorf("--post %s: %w", path, err)
		}
		_, _ = p.Post(ctx, path, form)
	}
	return nil
}
