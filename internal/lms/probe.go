package lms

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Probe reads pages of a signed-in LMS for the person who keeps an adapter
// working: what the school's real pages hold, which a test LMS cannot show.
// Each answer is written to a file of Dir (0600), with an index of what was
// asked; nothing is printed of a page but its path, status and size.
//
// It is the client's rules and a little more: a probe may POST to any
// address of the LMS whose path names only a read (a list, a view, a form, a
// pop-up), as a page's own scripts do; never to one naming an action, and
// never to a page that records study time (those the client refuses).
type Probe struct {
	c   *Client
	Dir string
	n   int
}

// NewProbe returns a probe of c writing to dir, which it makes (0700).
func NewProbe(c *Client, dir string) (*Probe, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	c.probe = true
	return &Probe{c: c, Dir: dir}, nil
}

// probeReads are the words of a path a probe may POST to.
var probeReads = map[string]bool{"list": true, "view": true, "form": true, "pop": true, "info": true, "plan": true}

// probePostable says whether a probe may POST to the path.
func probePostable(p string) bool {
	if !strings.HasSuffix(p, ".acl") && !strings.HasSuffix(p, ".do") && !strings.HasSuffix(p, ".jsp") {
		return false
	}
	for _, w := range words(strings.TrimSuffix(path.Base(p), path.Ext(p))) {
		if probeReads[w] {
			return true
		}
	}
	return false
}

// Get reads ref and keeps the answer.
func (p *Probe) Get(ctx context.Context, ref string) (*Page, error) {
	pg, err := p.c.Get(ctx, ref)
	return pg, p.keep("GET", ref, nil, pg, err)
}

// Post sends form to the path and keeps the answer.
func (p *Probe) Post(ctx context.Context, ref string, form url.Values) (*Page, error) {
	if form == nil {
		form = url.Values{}
	}
	pg, err := p.c.post(ctx, ref, form)
	return pg, p.keep("POST", ref, form, pg, err)
}

var probeName = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)

// keep writes the answer and a line of the index; it returns err.
func (p *Probe) keep(method, ref string, form url.Values, pg *Page, err error) error {
	p.n++
	u, _ := url.Parse(ref)
	base := "page"
	if u != nil && path.Base(u.Path) != "" {
		base = probeName.ReplaceAllString(strings.TrimSuffix(path.Base(u.Path), path.Ext(u.Path)), "_")
	}
	name := fmt.Sprintf("%03d-%s-%s", p.n, strings.ToLower(method), base)
	line := fmt.Sprintf("%s %s %s", time.Now().Format(time.TimeOnly), method, ref)
	if len(form) > 0 {
		line += " form=" + form.Encode()
	}
	if err != nil {
		line += " error=" + err.Error()
	} else {
		ext := ".html"
		switch {
		case strings.Contains(pg.Type, "json"):
			ext = ".json"
		case !strings.Contains(pg.Type, "html") && !strings.HasPrefix(pg.Type, "text/"):
			ext = ".bin"
		}
		name += ext
		if werr := os.WriteFile(filepath.Join(p.Dir, name), pg.Body, 0o600); werr != nil {
			return werr
		}
		line += fmt.Sprintf(" -> %s %s %d bytes (%s)", name, pg.Type, len(pg.Body), pg.URL.Path)
	}
	f, ferr := os.OpenFile(filepath.Join(p.Dir, "index.txt"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if ferr != nil {
		return ferr
	}
	defer f.Close()
	if _, werr := fmt.Fprintln(f, line); werr != nil {
		return werr
	}
	fmt.Println(line)
	return err
}

// ILOSSignedIn says whether an ILOS page was served to a signed-in session.
func ILOSSignedIn(p *Page) bool { return ilosSignedIn(p) }

// EnterILOS makes an ILOS course the session's current one, as a sync does,
// and keeps the classroom.
func (p *Probe) EnterILOS(ctx context.Context, kj string) (*Page, error) {
	q := url.Values{"KJKEY": {kj}, "returnData": {"json"}, "returnURI": {ilosRoom}, "encoding": {"utf-8"}}
	if _, err := p.Get(ctx, ilosEnter+"?"+q.Encode()); err != nil {
		return nil, err
	}
	return p.Get(ctx, ilosRoom)
}

// TourILOS reads, of one ILOS course, what a sync reads and the pages next
// to it: the classroom, its week list, the material board with two posts and
// their attachment lists, the notices with one, two lecture materials and an
// assignment of the weeks, and the deadline list. Online lectures are not
// opened.
func (p *Probe) TourILOS(ctx context.Context, kj string) error {
	room, err := p.EnterILOS(ctx, kj)
	if err != nil {
		return err
	}
	files := func(view *Page) {
		for _, call := range ilosCalls(view.Body) {
			if strings.HasSuffix(call.path, "/efile_list.acl") && call.form.Get("CONTENT_SEQ") != "" {
				call.form.Set("encoding", "utf-8")
				_, _ = p.Post(ctx, call.path, call.form)
			}
		}
	}
	for _, call := range ilosCalls(room.Body) {
		if call.path == ilosPlanPop {
			call.form.Set("encoding", "utf-8")
			if plan, err := p.Post(ctx, ilosPlan, call.form); err == nil {
				text, _ := ilosPlanText(plan.Body)
				fmt.Printf("syllabus: %d characters\n", len([]rune(text)))
			}
		}
	}
	if list, err := p.Post(ctx, ilosActivityList, url.Values{"MENU_ID": {""}, "ARTL_NUM": {""}, "encoding": {"utf-8"}}); err == nil {
		items, _ := ilosActivities(list.Body)
		fmt.Printf("weeks: %d items\n", len(items))
		materials, reports := 0, 0
		for _, it := range items {
			fmt.Printf("  week %d %s %s %q\n", it.week, it.kind, it.menu, it.title)
			switch {
			case it.kind == "material" && materials < 2:
				materials++
				if v, err := p.Get(ctx, ilosLectureItem+"?"+url.Values{"ARTL_NUM": {it.id}}.Encode()); err == nil {
					files(v)
				}
			case strings.Contains(strings.ToLower(it.menu), "report") && reports < 1:
				reports++
				if v, err := p.Get(ctx, ilosReportView+"?"+url.Values{"RT_SEQ": {it.id}}.Encode()); err == nil {
					files(v)
				}
			}
		}
	}
	if m := ilosMaterialGroup.FindStringSubmatch(string(room.Body)); m != nil {
		group := m[1]
		if list, err := p.Post(ctx, ilosMaterialList, url.Values{"start": {"1"}, "display": {"20"}, "ARTL_GRP_ID": {group}, "SCH_VALUE": {""}, "ODR": {""}, "encoding": {"utf-8"}}); err == nil {
			posts, _ := ilosPostsOf(list.Body)
			fmt.Printf("material board: %d posts\n", len(posts))
			for i, post := range posts {
				if i == 2 {
					break
				}
				if v, err := p.Post(ctx, ilosMaterialView, url.Values{"ARTL_NUM": {post.id}, "ARTL_GRP_ID": {group}, "encoding": {"utf-8"}}); err == nil {
					files(v)
				}
			}
		}
	} else {
		fmt.Println("material board: the classroom links none")
	}
	if list, err := p.Post(ctx, ilosNoticeList, url.Values{"start": {"1"}, "display": {"20"}, "SCH_VALUE": {""}, "ODR": {""}, "encoding": {"utf-8"}}); err == nil {
		posts, _ := ilosPostsOf(list.Body)
		fmt.Printf("notices: %d\n", len(posts))
		if len(posts) > 0 {
			if v, err := p.Post(ctx, ilosNoticeView, url.Values{"ARTL_NUM": {posts[0].id}, "encoding": {"utf-8"}}); err == nil {
				files(v)
			}
		}
	}
	if todo, err := p.Post(ctx, ilosTodoList, url.Values{"todoKjList": {""}, "chk_cate": {"ALL"}, "encoding": {"utf-8"}}); err == nil {
		t, _ := ilosTodos(todo.Body, time.Now())
		fmt.Printf("todo: %d deadlines of all courses\n", len(t))
	}
	return nil
}
