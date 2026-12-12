package lms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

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
//	/ilos/cls/st/submain/submain_form.acl         the classroom; names its course, links the material board (ARTL_GRP_ID)
//	/ilos/cls/st/board/open_material_list.acl     the posts of the material board, 자료실 (POST)
//	/ilos/cls/st/board/open_material_view_pop.acl one post (POST), naming its attachment group
//	/ilos/cls/st/activity/activity_list.acl       the classroom's weeks ("N주") and what each holds (POST)
//	/ilos/cls/st/material/lecture_material_view_form.acl  a lecture material of a week, naming its attachments
//	/ilos/cls/st/report/report_view_form.acl      an assignment: its due date, naming its attachments
//	/ilos/co/efile_list.acl                       the attachments of a post (POST), with download links
//	/ilos/cls/st/notice/notice_list.acl           the notices (POST)
//	/ilos/cls/st/notice/notice_view_pop.acl       one notice (POST), naming its attachments
//	/ilos/mp/todo_list.acl                        the student's open deadlines of all courses (POST)
//
// Every page after eclass_room2 is of the session's current course, and a
// session has one. So the courses are read one after another, never two at
// once, and the classroom is checked to show the course asked for before
// anything of it is read.
//
// The lists are only served to a POST, as the page's own script sends it;
// those seven paths are the client's readPosts and nothing else is posted.
// Online lecture pages are never opened: opening one counts as study time.
// Of a week's videos only the title in the week's list is read.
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
	ilosNoticeView   = "/ilos/cls/st/notice/notice_view_pop.acl"
	ilosTodoList     = "/ilos/mp/todo_list.acl"
	ilosActivityList = "/ilos/cls/st/activity/activity_list.acl"
	ilosLectureItem  = "/ilos/cls/st/material/lecture_material_view_form.acl"
	ilosReportView   = "/ilos/cls/st/report/report_view_form.acl"

	// ilosPosts bounds the posts of a board read in one go.
	ilosPosts = 100
)

// NewILOS returns the ILOS adapter on c, and lets c post to the lists ILOS
// serves only that way.
func NewILOS(c *Client) *ILOS {
	c.readPosts = map[string]bool{
		ilosMaterialList: true, ilosMaterialView: true, ilosFileList: true, ilosNoticeList: true, ilosTodoList: true,
		ilosActivityList: true, ilosNoticeView: true,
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
	return ilosPart(p)
}

// view gets a page of a post in the classroom (a lecture material, an
// assignment), which is not a whole page with the sign-out link.
func (a *ILOS) view(ctx context.Context, path string, query url.Values) (*Page, error) {
	p, err := a.c.Get(ctx, path+"?"+query.Encode())
	if err != nil {
		return nil, err
	}
	return ilosPart(p)
}

// ilosPart returns a part of a page (a list, a post) unless it is the
// sign-in or the message that the session ended.
func ilosPart(p *Page) (*Page, error) {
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

var (
	ilosRoomKeyJS = regexp.MustCompile(`\b(?:_?KJKEY|ky)\s*[:=]\s*["']([A-Za-z0-9_-]+)["']`)
	// ilosTitleWeek is the week a post's title names ("3주차 강의자료").
	ilosTitleWeek = regexp.MustCompile(`(\d{1,2})\s*주차`)
	// ilosWeekText is the week a heading of the classroom names ("3주", "3주차").
	ilosWeekText = regexp.MustCompile(`(\d{1,2})\s*주`)
)

// ilosCheckRoom says whether the classroom is of the course: the course key
// the page holds (a hidden KJKEY field or a script's KJKEY / ky), else the
// course name of its title (.lecture_title). Two sections of one course have
// one name, so a key, where the page has one, decides.
func ilosCheckRoom(p *Page, c Course) error {
	doc, err := parseHTML(p.Body)
	if err != nil {
		return err
	}
	var keys []string
	for _, n := range findAll(doc, func(n *html.Node) bool {
		return n.Data == "input" && (strings.EqualFold(attr(n, "name"), "KJKEY") || strings.EqualFold(attr(n, "name"), "_KJKEY"))
	}) {
		keys = append(keys, attr(n, "value"))
	}
	for _, m := range ilosRoomKeyJS.FindAllSubmatch(p.Body, -1) {
		keys = append(keys, string(m[1]))
	}
	if len(keys) > 0 {
		if slices.Contains(keys, c.ID) {
			return nil
		}
		return ErrWrongCourse
	}
	if title := childText(doc, "lecture_title"); title != "" {
		if sameCourseName(title, c.Name) {
			return nil
		}
		return ErrWrongCourse
	}
	return fmt.Errorf("%w: the classroom does not name its course", ErrBroken)
}

// sameCourseName says whether a classroom's title names the course: one
// holds the other, compared without spaces, punctuation and case (a title
// may add the section, "자료구조 (01)").
func sameCourseName(title, name string) bool {
	key := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				return unicode.ToLower(r)
			}
			return -1
		}, s)
	}
	t, n := key(title), key(name)
	return t != "" && n != "" && (strings.Contains(t, n) || strings.Contains(n, t))
}

// weekOf is the week a text names by its pattern, 0 when none (or out of
// the semester's 1 to 30).
func weekOf(re *regexp.Regexp, s string) int {
	if m := re.FindStringSubmatch(s); m != nil {
		if w, _ := strconv.Atoi(m[1]); w >= 1 && w <= 30 {
			return w
		}
	}
	return 0
}

func (a *ILOS) Content(ctx context.Context, course Course, read func(string) bool) (Content, error) {
	var out Content
	room, err := a.enter(ctx, course.ID)
	if err != nil {
		return out, err
	}
	if err := ilosCheckRoom(room, course); err != nil {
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
			week := weekOf(ilosTitleWeek, post.title)
			for _, f := range files {
				f.ViewURL, f.Week = home, week
				out.Files = append(out.Files, f)
			}
			out.Read = append(out.Read, key)
		}
		if failed > 0 && failed == len(posts) {
			return out, fmt.Errorf("%w: no post of the material board opened", ErrBroken)
		}
	}

	// The weeks, notices and deadlines are extras: a course without them,
	// or a list that fails, leaves the files as they are.
	if err := a.weeks(ctx, &out, read, home); err != nil {
		return out, err
	}

	notices, err := a.post(ctx, ilosNoticeList, url.Values{"start": {"1"}, "display": {"20"}, "SCH_VALUE": {""}, "ODR": {""}})
	if fatal(ctx, err) {
		return out, err
	}
	if err == nil {
		posts, _ := ilosPostsOf(notices.Body)
		for _, p := range posts {
			out.Notices = append(out.Notices, Notice{ID: p.id, Title: p.title, Posted: p.date, URL: home})
			// A notice is opened once, for its attachments.
			key := "notice:" + p.id
			if read(key) {
				continue
			}
			view, err := a.post(ctx, ilosNoticeView, url.Values{"ARTL_NUM": {p.id}})
			var files []File
			if err == nil {
				files, err = a.attachmentsOf(ctx, view, key, 0)
			}
			if fatal(ctx, err) {
				return out, err
			}
			if err != nil {
				continue // tried again next time
			}
			out.Files = append(out.Files, withView(files, home)...)
			out.Read = append(out.Read, key)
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
		// The weeks list most of them too.
		if slices.ContainsFunc(out.Deadlines, func(d Deadline) bool {
			return d.ID == t.id || d.Title == t.title && d.Due.Equal(t.due)
		}) {
			continue
		}
		out.Deadlines = append(out.Deadlines, Deadline{ID: t.id, Kind: t.kind, Title: t.title, Due: t.due, URL: home})
	}
	return out, nil
}

// withView sets the address where a person opens each file: the LMS's
// home, as the classroom needs the course chosen first.
func withView(files []File, home string) []File {
	for i := range files {
		files[i].ViewURL = home
	}
	return files
}

// ilosActivity is an item of a week of the classroom.
type ilosActivity struct {
	menu, id, title string
	info            string // the dates and states the list shows of it
	week            int    // 0 when the list names none
	kind            string // a deadline kind, "material", "video" or "" (not read)
}

var (
	ilosMenuID   = regexp.MustCompile(`^class_menu_([A-Za-z_]+)_(\d+)$`)
	ilosMenuCall = regexp.MustCompile(`,\s*['"]([A-Za-z_]+)['"]\s*,\s*['"](\d+)['"]`)
)

// ilosActivities reads the classroom's week list: a heading
// .activity_week (data-week="3", or text "3주") followed by the week's items,
// a.activity with id="class_menu_<menu>_<number>" (or an onclick naming the
// menu and the number), an .activity_title and .activity_info_text (dates).
func ilosActivities(body []byte) ([]ilosActivity, error) {
	doc, err := parseHTML(body)
	if err != nil {
		return nil, err
	}
	var out []ilosActivity
	week := 0
	for _, n := range findAll(doc, func(n *html.Node) bool { return hasClass(n, "activity_week") || hasClass(n, "activity") }) {
		if hasClass(n, "activity_week") {
			week = 0
			if w, err := strconv.Atoi(attr(n, "data-week")); err == nil && w >= 1 && w <= 30 {
				week = w
			} else {
				week = weekOf(ilosWeekText, textOf(n))
			}
			continue
		}
		var it ilosActivity
		if m := ilosMenuID.FindStringSubmatch(attr(n, "id")); m != nil {
			it.menu, it.id = m[1], m[2]
		} else if m := ilosMenuCall.FindStringSubmatch(attr(n, "onclick")); m != nil {
			it.menu, it.id = m[1], m[2]
		}
		it.title = clip(childText(n, "activity_title"), 300)
		if it.menu == "" || it.title == "" {
			continue
		}
		var info []string
		for _, t := range findAll(n, byClass("activity_info_text")) {
			info = append(info, textOf(t))
		}
		it.info, it.week, it.kind = strings.Join(info, " "), week, ilosActivityKind(it.menu, it.title)
		out = append(out, it)
	}
	return out, nil
}

// ilosActivityKind is what an item of a week is, by its menu.
func ilosActivityKind(menu, title string) string {
	m := strings.ToLower(menu)
	switch {
	case strings.Contains(m, "material"):
		return "material"
	case strings.Contains(m, "report"), strings.Contains(m, "project"):
		return KindAssignment
	case strings.Contains(m, "quiz"):
		return KindQuiz
	case strings.Contains(m, "test"), strings.Contains(m, "exam"):
		if strings.Contains(title, "퀴즈") || strings.Contains(strings.ToLower(title), "quiz") {
			return KindQuiz
		}
		return KindExam
	case strings.Contains(m, "survey"), strings.Contains(m, "research"), strings.Contains(m, "poll"):
		return KindOther
	case strings.Contains(m, "lecture_weeks"), strings.Contains(m, "online"), strings.Contains(m, "movie"),
		strings.Contains(m, "video"), strings.Contains(m, "vod"):
		return "video"
	}
	return ""
}

// weeks reads the classroom's weeks: the attachments of each week's lecture
// materials and assignments, the due dates of its assignments, exams,
// quizzes and surveys, and the titles of its videos (whose pages are never
// opened). A lecture material or an assignment is opened once; one that
// fails is tried again next time.
func (a *ILOS) weeks(ctx context.Context, out *Content, read func(string) bool, home string) error {
	list, err := a.post(ctx, ilosActivityList, url.Values{"MENU_ID": {""}, "ARTL_NUM": {""}})
	if fatal(ctx, err) {
		return err
	}
	if err != nil {
		return nil
	}
	items, err := ilosActivities(list.Body)
	if err != nil {
		return nil
	}
	for _, it := range items {
		key := it.menu + ":" + it.id
		var view *Page
		switch it.kind {
		case "video":
			out.Videos = append(out.Videos, Video{ID: key, Title: it.title, Week: it.week})
			continue
		case "material":
			if read(key) {
				continue
			}
			view, err = a.view(ctx, ilosLectureItem, url.Values{"ARTL_NUM": {it.id}})
		case KindAssignment, KindExam, KindQuiz, KindOther:
			due, dated := lastTime(it.info)
			if dated {
				out.Deadlines = append(out.Deadlines, Deadline{ID: key, Kind: it.kind, Title: it.title, Due: due, URL: home})
			}
			if !strings.Contains(strings.ToLower(it.menu), "report") || read(key) {
				continue
			}
			view, err = a.view(ctx, ilosReportView, url.Values{"RT_SEQ": {it.id}})
			if err == nil && !dated {
				if due, ok := ilosViewDue(view.Body); ok {
					out.Deadlines = append(out.Deadlines, Deadline{ID: key, Kind: it.kind, Title: it.title, Due: due, URL: home})
				}
			}
		default:
			continue
		}
		var files []File
		if err == nil {
			files, err = a.attachmentsOf(ctx, view, key, it.week)
		}
		if fatal(ctx, err) {
			return err
		}
		if err != nil {
			continue
		}
		out.Files = append(out.Files, withView(files, home)...)
		out.Read = append(out.Read, key)
	}
	return nil
}

// ilosViewDue reads the due date of an assignment's page: the row whose
// heading says 마감 (마감일, 제출 마감).
func ilosViewDue(body []byte) (time.Time, bool) {
	doc, err := parseHTML(body)
	if err != nil {
		return time.Time{}, false
	}
	for _, th := range findAll(doc, func(n *html.Node) bool { return n.Data == "th" && strings.Contains(textOf(n), "마감") }) {
		for td := th.NextSibling; td != nil; td = td.NextSibling {
			if td.Type == html.ElementNode && td.Data == "td" {
				return lastTime(textOf(td))
			}
		}
	}
	return time.Time{}, false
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
	return a.attachmentsOf(ctx, view, post, 0)
}

// attachmentsOf reads the attachments a post's page names: its script asks
// efile_list.acl for them by the post's CONTENT_SEQ. A script naming
// CONTENT_SEQ by a variable (an assignment's own submission) is left out.
// Each file's ID starts with prefix.
func (a *ILOS) attachmentsOf(ctx context.Context, view *Page, prefix string, week int) ([]File, error) {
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
		found, err := ilosAttachments(list, prefix)
		if err != nil {
			return nil, err
		}
		for i := range found {
			found[i].Week = week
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
