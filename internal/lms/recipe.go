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

	"golang.org/x/net/html"
)

// Recipe reads an LMS that has no adapter: where its course list and each
// course's files (and, if found, deadlines, notices and captions) are, and
// how to take them out of those pages. A model writes one while it browses
// the signed-in LMS (Learn); afterwards syncs replay it without a model.
//
// A recipe only ever makes GET requests to the LMS's host; it cannot name a
// method, a header or another host.
type Recipe struct {
	Courses   Rule  `json:"courses"`
	Files     Rule  `json:"files"`
	Deadlines *Rule `json:"deadlines,omitempty"`
	Notices   *Rule `json:"notices,omitempty"`
	Captions  *Rule `json:"captions,omitempty"`
}

// Rule reads items from one page.
//
// URL is the page: an address on the LMS or a path; in the rules of a course
// "{course}" stands for the course's id (URL-escaped).
//
// Format is "html" or "json". An HTML page's items are the elements Select
// matches; a JSON page's items are the array at the dot path Items ("" is the
// document itself, "data.items" a nested one).
//
// Fields says where each field of an item comes from:
//
//	text           the element's text
//	child:CLASS    the text of the first element inside it with the class
//	attr:NAME      an attribute of the element
//	link           the href of the element, or of the first link inside it
//	group:NAME     a named group of Select.Pattern
//	json:PATH      a value of the JSON item at the dot path
//
// Fields named url, page and view are made absolute against the page.
//
// Then, in the files rule only, is a rule run on each item's "page" field
// (a post that holds the files); its items are the files.
type Rule struct {
	URL    string            `json:"url"`
	Format string            `json:"format"`
	Select Select            `json:"select,omitzero"`
	Items  string            `json:"items,omitempty"`
	Fields map[string]string `json:"fields"`
	Then   *Rule             `json:"then,omitempty"`
}

// Select picks the elements of an HTML page that are items: those with the
// tag ("" for any) and the class ("" for any), whose attribute Attr ("text"
// for the element's text) matches Pattern (RE2; "" matches all). Named groups
// of Pattern are fields.
type Select struct {
	Tag     string `json:"tag,omitempty"`
	Class   string `json:"class,omitempty"`
	Attr    string `json:"attr,omitempty"`
	Pattern string `json:"pattern,omitempty"`
}

// Bounds of a recipe and of one replay.
const (
	recipeItems    = 500 // items of one rule
	recipeFollowed = 60  // pages a files rule's Then reads in one course read
	maxRecipe      = 32 << 10
)

// The fields each rule must give.
var requiredFields = map[string][]string{
	"courses":   {"id", "name"},
	"files":     {"id", "name"},
	"deadlines": {"id", "title", "due"},
	"notices":   {"id", "title"},
	"captions":  {"id", "title", "url"},
}

var fieldSource = regexp.MustCompile(`^(text|link|child:[\w-]+|attr:[\w:-]+|group:\w+|json:[\w.\-\[\]]+)$`)

// ParseRecipe reads a recipe and checks it is one this package can replay
// against the LMS at base.
func ParseRecipe(raw []byte, base *url.URL) (Recipe, error) {
	var r Recipe
	if len(raw) > maxRecipe {
		return r, errors.New("the recipe is longer than 32 KB")
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return r, fmt.Errorf("the recipe is not valid JSON of the recipe format: %v", err)
	}
	return r, r.Validate(base)
}

// Validate checks every rule; the error says what to fix.
func (r Recipe) Validate(base *url.URL) error {
	check := func(name string, rule *Rule, course bool) error {
		if rule == nil {
			return nil
		}
		if err := rule.validate(base, course, false); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		fields := rule.Fields
		if name == "files" && rule.Then != nil {
			if rule.Fields["page"] == "" {
				return fmt.Errorf("files: a rule with \"then\" needs a \"page\" field")
			}
			if err := rule.Then.validate(base, true, true); err != nil {
				return fmt.Errorf("files.then: %w", err)
			}
			if rule.Then.Then != nil {
				return fmt.Errorf("files.then: only one level of \"then\"")
			}
			fields = rule.Then.Fields
		}
		for _, f := range requiredFields[name] {
			if fields[f] == "" {
				return fmt.Errorf("%s: the field %q is required", name, f)
			}
		}
		if name == "files" && fields["url"] == "" && fields["view"] == "" {
			return fmt.Errorf("files: give the download address as \"url\" (or, for a file that can only be viewed, \"view\")")
		}
		return nil
	}
	if err := check("courses", &r.Courses, false); err != nil {
		return err
	}
	if r.Courses.Then != nil {
		return errors.New("courses: \"then\" is for the files rule only")
	}
	for _, rule := range []struct {
		name string
		rule *Rule
	}{{"files", &r.Files}, {"deadlines", r.Deadlines}, {"notices", r.Notices}, {"captions", r.Captions}} {
		if rule.rule != nil && rule.name != "files" && rule.rule.Then != nil {
			return fmt.Errorf("%s: \"then\" is for the files rule only", rule.name)
		}
		if err := check(rule.name, rule.rule, true); err != nil {
			return err
		}
	}
	return nil
}

// validate checks one rule. A then rule reads the page its item names and
// has no url of its own.
func (rule *Rule) validate(base *url.URL, course, then bool) error {
	if rule.URL == "" && rule.Fields == nil {
		return errors.New("the rule is missing")
	}
	if !then {
		if strings.Contains(rule.URL, "{course}") && !course {
			return errors.New("{course} is only known in the rules of a course")
		}
		u, err := url.Parse(strings.ReplaceAll(rule.URL, "{course}", "1"))
		if err != nil || rule.URL == "" {
			return errors.New("url is not an address")
		}
		abs := base.ResolveReference(u)
		if !strings.EqualFold(abs.Hostname(), base.Hostname()) || abs.Port() != base.Port() {
			return fmt.Errorf("url must be on the LMS's host %s", base.Hostname())
		}
	}
	switch rule.Format {
	case "html":
		if rule.Items != "" {
			return errors.New("items is for the json format; html uses select")
		}
		if _, err := regexp.Compile(rule.Select.Pattern); err != nil {
			return fmt.Errorf("select.pattern is not a valid RE2 regular expression: %v", err)
		}
		if rule.Select.Tag == "" && rule.Select.Class == "" && rule.Select.Pattern == "" {
			return errors.New("select must name a tag, a class or a pattern")
		}
		if rule.Select.Pattern != "" && rule.Select.Attr == "" {
			return errors.New("select.attr must say what the pattern is matched against (an attribute name, or \"text\")")
		}
	case "json":
		if rule.Select != (Select{}) {
			return errors.New("select is for the html format; json uses items")
		}
	default:
		return errors.New(`format must be "html" or "json"`)
	}
	groups := map[string]bool{}
	if rule.Format == "html" {
		re := regexp.MustCompile(rule.Select.Pattern)
		for _, name := range re.SubexpNames() {
			groups[name] = name != ""
		}
	}
	if len(rule.Fields) == 0 {
		return errors.New("fields are missing")
	}
	for name, source := range rule.Fields {
		if !fieldSource.MatchString(source) {
			return fmt.Errorf("fields.%s: %q is not a field source (text, link, child:CLASS, attr:NAME, group:NAME, json:PATH)", name, source)
		}
		kind, arg, _ := strings.Cut(source, ":")
		switch {
		case rule.Format == "json" && kind != "json":
			return fmt.Errorf("fields.%s: a json rule takes fields from json:PATH", name)
		case rule.Format == "html" && kind == "json":
			return fmt.Errorf("fields.%s: json:PATH is for the json format", name)
		case kind == "group" && !groups[arg]:
			return fmt.Errorf("fields.%s: select.pattern has no group named %q", name, arg)
		}
	}
	return nil
}

// item is one item a rule read: its fields by name.
type item map[string]string

// run reads the items of rule from its page. course is the id of the course
// the rule is about, or "".
func (rule *Rule) run(ctx context.Context, c Getter, course string) ([]item, error) {
	ref := strings.ReplaceAll(rule.URL, "{course}", url.PathEscape(course))
	p, err := c.Get(ctx, ref)
	if err != nil {
		return nil, err
	}
	return rule.read(p)
}

// read takes the rule's items out of a page.
func (rule *Rule) read(p *Page) ([]item, error) {
	if rule.Format == "json" {
		if strings.Contains(p.Type, "html") && SignedOut(p) {
			return nil, ErrSession
		}
		var doc any
		if err := json.Unmarshal(trimJSONPrefix(p.Body), &doc); err != nil {
			return nil, fmt.Errorf("%w: %s is not JSON", ErrBroken, p.URL.Path)
		}
		list, ok := jsonPath(doc, rule.Items).([]any)
		if !ok {
			return nil, fmt.Errorf("%w: %s has no array at %q", ErrBroken, p.URL.Path, rule.Items)
		}
		var out []item
		for _, v := range list {
			it := item{}
			for name, source := range rule.Fields {
				it[name] = jsonString(jsonPath(v, strings.TrimPrefix(source, "json:")))
			}
			out = append(out, absoluteFields(p.URL, it))
			if len(out) == recipeItems {
				break
			}
		}
		return out, nil
	}
	doc, err := parseHTML(p.Body)
	if err != nil {
		return nil, err
	}
	re := regexp.MustCompile(rule.Select.Pattern) // checked by validate
	var out []item
	for _, n := range findAll(doc, func(n *html.Node) bool {
		return (rule.Select.Tag == "" || strings.EqualFold(n.Data, rule.Select.Tag)) && (rule.Select.Class == "" || hasClass(n, rule.Select.Class))
	}) {
		var m []string
		if rule.Select.Pattern != "" {
			subject := textOf(n)
			if rule.Select.Attr != "text" {
				if !hasAttr(n, rule.Select.Attr) {
					continue
				}
				subject = attr(n, rule.Select.Attr)
			}
			if m = re.FindStringSubmatch(subject); m == nil {
				continue
			}
		}
		it := item{}
		for name, source := range rule.Fields {
			kind, arg, _ := strings.Cut(source, ":")
			switch kind {
			case "text":
				it[name] = textOf(n)
			case "child":
				it[name] = childText(n, arg)
			case "attr":
				it[name] = strings.TrimSpace(attr(n, arg))
			case "link":
				href := attr(n, "href")
				if href == "" {
					if a := findFirst(n, func(a *html.Node) bool { return a.Data == "a" && attr(a, "href") != "" }); a != nil {
						href = attr(a, "href")
					}
				}
				it[name] = absolute(p.URL, href)
			case "group":
				if i := re.SubexpIndex(arg); i >= 0 && m != nil {
					it[name] = m[i]
				}
			}
		}
		out = append(out, absoluteFields(p.URL, it))
		if len(out) == recipeItems {
			break
		}
	}
	return out, nil
}

func absoluteFields(base *url.URL, it item) item {
	for _, name := range []string{"url", "page", "view"} {
		if v := it[name]; v != "" {
			it[name] = absolute(base, v)
		}
	}
	for name, v := range it {
		it[name] = clip(cleanText(v), 2000)
	}
	return it
}

// jsonPath follows a dot path ("data.items", "files.0.url") into a decoded
// JSON value; nil when it leads nowhere.
func jsonPath(v any, path string) any {
	if path == "" {
		return v
	}
	for _, part := range strings.Split(path, ".") {
		switch t := v.(type) {
		case map[string]any:
			v = t[part]
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(t) {
				return nil
			}
			v = t[i]
		default:
			return nil
		}
	}
	return v
}

func jsonString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// RecipeAdapter replays a recipe.
type RecipeAdapter struct {
	c Getter
	r Recipe
}

// NewRecipeAdapter returns an adapter that reads the LMS by the recipe.
func NewRecipeAdapter(c Getter, r Recipe) *RecipeAdapter { return &RecipeAdapter{c: c, r: r} }

// Check reads the course list: a session that is signed in sees at least
// one course there.
func (a *RecipeAdapter) Check(ctx context.Context) error {
	_, err := a.Courses(ctx)
	return err
}

func (a *RecipeAdapter) Courses(ctx context.Context) ([]Course, error) {
	ref := a.r.Courses.URL
	p, err := a.c.Get(ctx, ref)
	if err != nil {
		return nil, err
	}
	if SignedOut(p) {
		return nil, ErrSession
	}
	items, err := a.r.Courses.read(p)
	if err != nil {
		return nil, err
	}
	var out []Course
	seen := map[string]bool{}
	for _, it := range items {
		if it["id"] == "" || it["name"] == "" || seen[it["id"]] {
			continue
		}
		seen[it["id"]] = true
		out = append(out, Course{ID: clip(it["id"], 200), Name: clip(it["name"], 200), Code: clip(it["code"], 60), Professor: clip(it["professor"], 100)})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: the recipe found no course", ErrBroken)
	}
	return out, nil
}

func (a *RecipeAdapter) Content(ctx context.Context, course Course, read func(string) bool) (Content, error) {
	var out Content
	items, err := a.r.Files.run(ctx, a.c, course.ID)
	if err != nil {
		return out, err
	}
	followed := 0
	for _, it := range items {
		if a.r.Files.Then == nil {
			if f, ok := recipeFile(it, ""); ok {
				out.Files = append(out.Files, f)
			}
			continue
		}
		page := it["page"]
		if page == "" {
			continue
		}
		key := "page:" + page
		if read(key) || followed == recipeFollowed {
			continue
		}
		followed++
		p, err := a.c.Get(ctx, page)
		if err != nil {
			if errors.Is(err, ErrBlocked) || IsStatus(err, 403, 404) {
				continue
			}
			return out, err
		}
		inner, err := a.r.Files.Then.read(p)
		if err != nil {
			return out, err
		}
		for _, in := range inner {
			if in["week"] == "" {
				in["week"] = it["week"]
			}
			if f, ok := recipeFile(in, it["id"]); ok {
				out.Files = append(out.Files, f)
			}
		}
		out.Read = append(out.Read, key)
	}

	if a.r.Deadlines != nil {
		items, err := a.r.Deadlines.run(ctx, a.c, course.ID)
		if err != nil {
			return out, err
		}
		for _, it := range items {
			due, ok := ParseTime(it["due"])
			if !ok || it["id"] == "" || it["title"] == "" {
				continue
			}
			kind := strings.ToLower(it["kind"])
			if !slices.Contains([]string{KindAssignment, KindExam, KindQuiz, KindOther}, kind) {
				kind = guessKind(it["title"])
			}
			out.Deadlines = append(out.Deadlines, Deadline{ID: it["id"], Kind: kind, Title: clip(it["title"], 300), Due: due, URL: it["url"]})
		}
	}
	if a.r.Notices != nil {
		items, err := a.r.Notices.run(ctx, a.c, course.ID)
		if err != nil {
			return out, err
		}
		for _, it := range items {
			if it["id"] == "" || it["title"] == "" {
				continue
			}
			posted, _ := ParseTime(it["date"])
			out.Notices = append(out.Notices, Notice{ID: it["id"], Title: clip(it["title"], 300), Posted: posted, URL: it["url"]})
		}
	}
	if a.r.Captions != nil {
		items, err := a.r.Captions.run(ctx, a.c, course.ID)
		if err != nil {
			return out, err
		}
		for _, it := range items {
			if it["id"] == "" || it["url"] == "" {
				continue
			}
			week, _ := strconv.Atoi(it["week"])
			out.Captions = append(out.Captions, Caption{ID: it["id"], Title: clip(it["title"], 300), URL: it["url"], Week: week})
		}
	}
	return out, nil
}

func recipeFile(it item, parent string) (File, bool) {
	if it["id"] == "" || it["name"] == "" || it["url"] == "" && it["view"] == "" {
		return File{}, false
	}
	id := it["id"]
	if parent != "" {
		id = parent + ":" + id
	}
	week, _ := strconv.Atoi(it["week"])
	size, _ := strconv.ParseInt(it["size"], 10, 64)
	return File{ID: clip(id, 300), Name: clip(it["name"], 200), URL: it["url"], ViewURL: it["view"], Week: week, Size: size}, true
}

// guessKind tells an exam or quiz from an assignment by its title.
func guessKind(title string) string {
	lower := strings.ToLower(title)
	switch {
	case strings.Contains(lower, "퀴즈") || strings.Contains(lower, "quiz"):
		return KindQuiz
	case strings.Contains(lower, "시험") || strings.Contains(lower, "고사") || strings.Contains(lower, "exam") || strings.Contains(lower, "midterm") || strings.Contains(lower, "final") || strings.Contains(lower, "test"):
		return KindExam
	case strings.Contains(lower, "과제") || strings.Contains(lower, "assignment") || strings.Contains(lower, "report") || strings.Contains(lower, "레포트") || strings.Contains(lower, "리포트"):
		return KindAssignment
	}
	return KindOther
}
