package lms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"
)

// ILOS is the LMS of Xinics (자이닉스) that many Korean universities run as
// "e-Class" (서울과학기술대학교 eclass.seoultech.ac.kr among them), in the
// classroom layout of its current version (/ilos/cls/st/...), which ASTRA,
// Xinics' newer platform, keeps.
//
// The way through it, as a browser takes it:
//
//	/ilos/main/main_form.acl                      the courses, each with its key (KJKEY)
//	/ilos/cls/st/co/eclass_room2.acl?KJKEY=...    makes the course the session's current one (JSON)
//	/ilos/cls/st/submain/submain_form.acl         the classroom; links the material board (ARTL_GRP_ID)
//	/ilos/cls/st/board/open_material_list.acl     the posts of the material board (POST)
//	/ilos/cls/st/board/open_material_view_pop.acl one post (POST), naming its attachment group
//	/ilos/co/efile_list.acl                       the attachments of a post (POST), with download links
//	/ilos/cls/st/notice/notice_list.acl           the notices (POST)
//	/ilos/mp/todo_list.acl                        the student's open deadlines of all courses (POST)
//
// The lists are only served to a POST, as the page's own script sends it;
// those five paths are the client's readPosts and nothing else is posted.
// Online lecture pages are never opened: opening one counts as study time.
type ILOS struct {
	c *Client

	todoOnce sync.Once
	todo     []ilosTodo
	todoErr  error
}

const (
	ilosMain         = "/ilos/main/main_form.acl"
	ilosEnter        = "/ilos/cls/st/co/eclass_room2.acl"
	ilosRoom         = "/ilos/cls/st/submain/submain_form.acl"
	ilosMaterialList = "/ilos/cls/st/board/open_material_list.acl"
	ilosMaterialView = "/ilos/cls/st/board/open_material_view_pop.acl"
	ilosFileList     = "/ilos/co/efile_list.acl"
	ilosNoticeList   = "/ilos/cls/st/notice/notice_list.acl"
	ilosTodoList     = "/ilos/mp/todo_list.acl"

	// ilosPosts bounds the posts of a board read in one go.
	ilosPosts = 100
)

// NewILOS returns the ILOS adapter on c, and lets c post to the lists ILOS
// serves only that way.
func NewILOS(c *Client) *ILOS {
	c.readPosts = map[string]bool{
		ilosMaterialList: true, ilosMaterialView: true, ilosFileList: true, ilosNoticeList: true, ilosTodoList: true,
	}
	return &ILOS{c: c}
}

// IsILOS says whether an address is of an ILOS site.
func IsILOS(u *url.URL) bool { return strings.HasPrefix(u.Path, "/ilos/") }

// ilosSignedIn says whether an ILOS page was served to a signed-in session:
// such a page has the sign-out link, and the session-end page is a short
// script that sends the browser to the sign-in.
func ilosSignedIn(p *Page) bool {
	if strings.Contains(p.URL.Path, "login") {
		return false
	}
	body := string(p.Body)
	if len(body) < 4000 && (strings.Contains(body, "다시 로그인") || strings.Contains(body, "로그인 하세요") || strings.Contains(body, "접속이 종료")) {
		return false
	}
	return strings.Contains(body, "logout") || strings.Contains(body, "eclassRoom(")
}

func (a *ILOS) get(ctx context.Context, ref string) (*Page, error) {
	p, err := a.c.Get(ctx, ref)
	if err != nil {
		return nil, err
	}
	if !ilosSignedIn(p) && strings.Contains(p.Type, "html") && (strings.Contains(p.URL.Path, "login") || len(p.Body) < 4000) {
		return nil, ErrSession
	}
	return p, nil
}

func (a *ILOS) post(ctx context.Context, path string, form url.Values) (*Page, error) {
	form.Set("encoding", "utf-8")
	p, err := a.c.post(ctx, path, form)
	if err != nil {
		return nil, err
	}
	if strings.Contains(p.URL.Path, "login") {
		return nil, ErrSession
	}
	body := string(p.Body)
	if len(body) < 4000 && (strings.Contains(body, "다시 로그인") || strings.Contains(body, "로그인 하세요") || strings.Contains(body, "E_NOSESSION")) {
		return nil, ErrSession
	}
	return p, nil
}

func (a *ILOS) Check(ctx context.Context) error {
	p, err := a.c.Get(ctx, ilosMain)
	if err != nil {
		return err
	}
	if !ilosSignedIn(p) {
		return ErrSession
	}
	return nil
}

var (
	ilosRoomCall = regexp.MustCompile(`eclassRoom\(\s*['"]([^'"]+)['"]`)
	ilosCodeLike = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{2,29}$`)
)

func (a *ILOS) Courses(ctx context.Context) ([]Course, error) {
	p, err := a.c.Get(ctx, ilosMain)
	if err != nil {
		return nil, err
	}
	if !ilosSignedIn(p) {
		return nil, ErrSession
	}
	doc, err := parseHTML(p.Body)
	if err != nil {
		return nil, err
	}
	return ilosCourses(doc), nil
}

// ilosCourses reads the course entries of the main page: an element with a
// kj attribute (<em class="sub_open" kj="A2026...">), or one whose onclick
// calls eclassRoom('A2026...'), holding the name and the course number.
func ilosCourses(doc *html.Node) []Course {
	var out []Course
	seen := map[string]bool{}
	for _, n := range findAll(doc, func(n *html.Node) bool {
		return hasAttr(n, "kj") || ilosRoomCall.MatchString(attr(n, "onclick"))
	}) {
		id := attr(n, "kj")
		if id == "" {
			id = ilosRoomCall.FindStringSubmatch(attr(n, "onclick"))[1]
		}
		if id == "" || seen[id] {
			continue
		}
		c := Course{ID: id}
		// A card (newer main page) holds the name, number and professor in
		// classes of its own; the older list writes them as lines.
		card := n
		for card.Parent != nil && card.Parent.Type == html.ElementNode && childText(card, "card_title") == "" && card.Data != "li" && card.Data != "body" {
			card = card.Parent
		}
		if name := childText(card, "card_title"); name != "" {
			c.Name = name
			c.Code = childText(card, "card_info")
			c.Professor = childText(card, "card_text")
		} else {
			title := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(attr(n, "title")), "강의실 들어가기"))
			lines := linesOf(n)
			switch {
			case len(lines) > 0:
				c.Name = lines[0]
				for _, l := range lines[1:] {
					code := strings.Trim(strings.ReplaceAll(l, " ", ""), "()[]")
					if ilosCodeLike.MatchString(code) {
						c.Code = code
						break
					}
				}
			case title != "":
				c.Name = title
			}
		}
		c.Name = clip(c.Name, 200)
		if c.Name == "" {
			continue
		}
		seen[id] = true
		out = append(out, c)
	}
	return out
}

// enter makes the course the session's current one and returns the
// classroom page.
func (a *ILOS) enter(ctx context.Context, kj string) (*Page, error) {
	q := url.Values{"KJKEY": {kj}, "returnData": {"json"}, "returnURI": {ilosRoom}, "encoding": {"utf-8"}}
	p, err := a.c.Get(ctx, ilosEnter+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	var res struct {
		IsError     bool   `json:"isError"`
		MessageCode string `json:"messageCode"`
		ReturnURL   string `json:"returnURL"`
	}
	if err := json.Unmarshal(trimJSONPrefix(p.Body), &res); err != nil {
		if !ilosSignedIn(p) {
			return nil, ErrSession
		}
		return nil, fmt.Errorf("%w: the classroom did not open", ErrBroken)
	}
	if res.IsError {
		if res.MessageCode == "E_NOSESSION" {
			return nil, ErrSession
		}
		return nil, fmt.Errorf("%w: the classroom did not open", ErrBroken)
	}
	room := ilosRoom
	if res.ReturnURL != "" {
		room = res.ReturnURL
	}
	return a.get(ctx, room)
}

var (
	ilosMaterialGroup = regexp.MustCompile(`open_material_list_form\.acl\?[^"'\s]*ARTL_GRP_ID=(\d+)`)
	ilosViewPop       = regexp.MustCompile(`(?:material|notice)ViewPop\(\s*['"]?(\d+)`)
	ilosFileParams    = regexp.MustCompile(`(?s)url\s*:\s*["']/ilos/co/efile_list\.acl["'].*?data\s*:\s*\{(.*?)\}`)
	ilosJSPair        = regexp.MustCompile(`(\w+)\s*:\s*["']([^"']*)["']`)
)

func (a *ILOS) Content(ctx context.Context, course Course, read func(string) bool) (Content, error) {
	var out Content
	room, err := a.enter(ctx, course.ID)
	if err != nil {
		return out, err
	}
	home := a.c.Base().ResolveReference(&url.URL{Path: ilosMain}).String()

	if m := ilosMaterialGroup.FindStringSubmatch(string(room.Body)); m != nil {
		group := m[1]
		list, err := a.post(ctx, ilosMaterialList, url.Values{
			"start": {"1"}, "display": {fmt.Sprint(ilosPosts)}, "ARTL_GRP_ID": {group}, "SCH_VALUE": {""}, "ODR": {""},
		})
		if err != nil {
			return out, err
		}
		posts, err := ilosPostsOf(list.Body)
		if err != nil {
			return out, err
		}
		failed := 0
		for _, post := range posts {
			key := "post:" + post.id
			if read(key) {
				continue
			}
			files, err := a.postFiles(ctx, group, post.id)
			if fatal(ctx, err) {
				return out, err
			}
			if err != nil {
				// This post is tried again next time; the others go on.
				failed++
				continue
			}
			for _, f := range files {
				f.ViewURL = home
				out.Files = append(out.Files, f)
			}
			out.Read = append(out.Read, key)
		}
		if failed > 0 && failed == len(posts) {
			return out, fmt.Errorf("%w: no post of the material board opened", ErrBroken)
		}
	}

	// Notices and deadlines are extras: a course without them, or a list
	// that fails, leaves the files as they are.
	notices, err := a.post(ctx, ilosNoticeList, url.Values{"start": {"1"}, "display": {"20"}, "SCH_VALUE": {""}, "ODR": {""}})
	if fatal(ctx, err) {
		return out, err
	}
	if err == nil {
		posts, _ := ilosPostsOf(notices.Body)
		for _, p := range posts {
			out.Notices = append(out.Notices, Notice{ID: p.id, Title: p.title, Posted: p.date, URL: home})
		}
	}

	todo, err := a.todos(ctx)
	if fatal(ctx, err) {
		return out, err
	}
	for _, t := range todo {
		if t.kj != course.ID && (t.kj != "" || cleanText(t.course) != cleanText(course.Name)) {
			continue
		}
		out.Deadlines = append(out.Deadlines, Deadline{ID: t.id, Kind: t.kind, Title: t.title, Due: t.due, URL: home})
	}
	return out, nil
}

// fatal says whether an error ends the read of a course: the session ended,
// a request was refused, or the read was cancelled.
func fatal(ctx context.Context, err error) bool {
	return err != nil && (errors.Is(err, ErrSession) || errors.Is(err, ErrBlocked) || ctx.Err() != nil)
}

type ilosPost struct {
	id, title string
	date      time.Time
}

// ilosPostsOf reads the posts of a board list: elements carrying the post's
// number in data-num, or calling materialViewPop(N) / noticeViewPop(N).
func ilosPostsOf(body []byte) ([]ilosPost, error) {
	doc, err := parseHTML(body)
	if err != nil {
		return nil, err
	}
	var out []ilosPost
	seen := map[string]bool{}
	for _, n := range findAll(doc, func(n *html.Node) bool {
		return hasClass(n, "board_list_wrap") || ilosViewPop.MatchString(attr(n, "onclick"))
	}) {
		id := attr(n, "data-num")
		if id == "" {
			if m := ilosViewPop.FindStringSubmatch(attr(n, "onclick")); m != nil {
				id = m[1]
			}
		}
		if id == "" || seen[id] {
			continue
		}
		title := childText(n, "board_title")
		if title == "" {
			title = childText(n, "subjt_top")
		}
		if title == "" {
			continue
		}
		seen[id] = true
		post := ilosPost{id: id, title: clip(title, 300)}
		for _, line := range linesOf(n) {
			if t, ok := ParseTime(line); ok {
				post.date = t
				break
			}
		}
		out = append(out, post)
	}
	return out, nil
}

// postFiles reads the attachments of a post of the material board.
func (a *ILOS) postFiles(ctx context.Context, group, post string) ([]File, error) {
	view, err := a.post(ctx, ilosMaterialView, url.Values{"ARTL_NUM": {post}, "ARTL_GRP_ID": {group}})
	if err != nil {
		return nil, err
	}
	var files []File
	for _, m := range ilosFileParams.FindAllStringSubmatch(string(view.Body), -1) {
		form := url.Values{}
		for _, pair := range ilosJSPair.FindAllStringSubmatch(m[1], -1) {
			if pair[1] != "encoding" {
				form.Set(pair[1], pair[2])
			}
		}
		if form.Get("CONTENT_SEQ") == "" {
			continue
		}
		list, err := a.post(ctx, ilosFileList, form)
		if err != nil {
			return nil, err
		}
		found, err := ilosAttachments(list, post)
		if err != nil {
			return nil, err
		}
		files = append(files, found...)
	}
	return files, nil
}

// ilosAttachments reads an attachment list: <ul class="attach_list"><li>
// with a.file_down (the download) and a.icon_preview (a viewer).
func ilosAttachments(p *Page, post string) ([]File, error) {
	doc, err := parseHTML(p.Body)
	if err != nil {
		return nil, err
	}
	var out []File
	for _, li := range findAll(doc, func(n *html.Node) bool {
		return n.Data == "li" && n.Parent != nil && hasClass(n.Parent, "attach_list")
	}) {
		down := findFirst(li, byClass("file_down"))
		preview := findFirst(li, byClass("icon_preview"))
		var f File
		if down != nil {
			f.Name = textOf(down)
			f.URL = absolute(p.URL, attr(down, "href"))
		}
		if preview != nil {
			if f.Name == "" {
				f.Name = textOf(preview)
			}
			f.ViewURL = absolute(p.URL, attr(preview, "href"))
		}
		f.Name = clip(f.Name, 200)
		if f.Name == "" || f.URL == "" && f.ViewURL == "" {
			continue
		}
		ref := f.URL
		if ref == "" {
			ref = f.ViewURL
		}
		f.ID = post + ":" + fileKey(ref, f.Name)
		out = append(out, f)
	}
	return out, nil
}

// fileKey is what tells one attachment of a post from another: the query of
// its address (FILE_SEQ and the like), else its name.
func fileKey(ref, name string) string {
	if u, err := url.Parse(ref); err == nil && u.RawQuery != "" {
		q := u.Query()
		for _, k := range []string{"ud", "ky", "encoding"} {
			q.Del(k) // the student and course are the same for every file
		}
		if s := q.Encode(); s != "" {
			return s
		}
	}
	return name
}

type ilosTodo struct {
	id, kj, course, title, kind string
	due                         time.Time
}

var ilosGoLecture = regexp.MustCompile(`goLecture\(\s*['"]([^'"]*)['"]\s*,\s*['"]([^'"]*)['"]\s*,\s*['"]([^'"]*)['"]`)

// todos reads the student's open deadlines once per adapter.
func (a *ILOS) todos(ctx context.Context) ([]ilosTodo, error) {
	a.todoOnce.Do(func() {
		p, err := a.post(ctx, ilosTodoList, url.Values{"todoKjList": {""}, "chk_cate": {"ALL"}})
		if err != nil {
			a.todoErr = err
			return
		}
		a.todo, a.todoErr = ilosTodos(p.Body)
	})
	if errors.Is(a.todoErr, context.Canceled) {
		return nil, a.todoErr
	}
	return a.todo, a.todoErr
}

// ilosTodos reads the deadline list: div.todo_wrap with .todo_title,
// .todo_subjt (the course), .todo_date, and goLecture('KJKEY', 'SEQ',
// 'CATEGORY') naming the course and what it is. Online lectures to watch are
// left out: they are not dates to plan for.
func ilosTodos(body []byte) ([]ilosTodo, error) {
	doc, err := parseHTML(body)
	if err != nil {
		return nil, err
	}
	var out []ilosTodo
	for _, n := range findAll(doc, byClass("todo_wrap")) {
		t := ilosTodo{title: childText(n, "todo_title"), course: childText(n, "todo_subjt")}
		call := attr(n, "onclick")
		if call == "" {
			if m := findFirst(n, func(m *html.Node) bool { return strings.Contains(attr(m, "onclick"), "goLecture") }); m != nil {
				call = attr(m, "onclick")
			}
		}
		category := ""
		if m := ilosGoLecture.FindStringSubmatch(call); m != nil {
			t.kj, t.id, category = m[1], m[2], m[3]
		}
		if g := findFirst(n, func(m *html.Node) bool { return strings.HasPrefix(attr(m, "id"), "gubun_") }); g != nil && category == "" {
			category = attr(g, "value")
		}
		if k := findFirst(n, func(m *html.Node) bool { return strings.HasPrefix(attr(m, "id"), "kj_") }); k != nil && t.kj == "" {
			t.kj = attr(k, "value")
		}
		category = strings.ToLower(category)
		switch {
		case strings.Contains(category, "report"), strings.Contains(category, "project"):
			t.kind = KindAssignment
		case strings.Contains(category, "test"), strings.Contains(category, "exam"), strings.Contains(category, "quiz"):
			t.kind = KindExam
			if strings.Contains(category, "quiz") || strings.Contains(t.title, "퀴즈") {
				t.kind = KindQuiz
			}
		default:
			continue
		}
		dates := findAll(n, byClass("todo_date"))
		for i := len(dates) - 1; i >= 0; i-- {
			if due, ok := ParseTime(textOf(dates[i])); ok {
				t.due = due
				break
			}
		}
		if t.title == "" || t.due.IsZero() {
			continue
		}
		if t.id == "" {
			t.id = t.title
		}
		t.id = category + ":" + t.id
		out = append(out, t)
	}
	return out, nil
}
