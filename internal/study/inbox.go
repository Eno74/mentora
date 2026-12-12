package study

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"harness/internal/agent"
	"harness/internal/extract"
	"harness/internal/llm"
	"harness/internal/queue"
	"harness/internal/study/sorting"
	"harness/internal/study/store"
	"harness/internal/study/transcript"
)

// The inbox: files dropped in all at once, from anywhere in the app, wait in
// no course until the student confirms where each goes. What each file is,
// its course and its week are guessed by rules first (package sorting); only
// what the rules leave open goes to a model, in one job the student starts
// with their own key. Applying a file hands it to the ordinary flows: a
// material to the course (and the week of its table), a transcript to the
// lecture PDF it goes with, a syllabus or timetable picture to the course's
// syllabus reading.

const (
	// InboxSubject is the queue subject of the inbox's sorting jobs.
	InboxSubject = "inbox"
	// MaxInboxFiles is how many files one drop may hold, and how many an
	// account may drop in ten minutes.
	MaxInboxFiles = 50
	// MaxInboxBytes is the largest dropped file: a long transcript; other
	// kinds have their own smaller limits.
	MaxInboxBytes = max(MaxUploadBytes, MaxTranscriptBytes)
	// inboxKeep is how long an upload waits before it is dropped.
	inboxKeep = 30 * 24 * time.Hour
	// inboxExcerpt is how much of the first pages sorting reads.
	inboxExcerpt = 6000
	// inboxPages are the pages of a PDF in the excerpt.
	inboxPages = 4
	// inboxSortItems are the uploads one sorting job asks about at most, and
	// inboxSortChars what it shows of each.
	inboxSortItems = 30
	inboxSortChars = 1200
)

var (
	audioExts  = []string{".mp3", ".m4a", ".wav", ".aac", ".ogg", ".oga", ".opus", ".flac", ".wma", ".amr", ".3gp", ".webm", ".mp4", ".mov"}
	officeExts = []string{".doc", ".docx", ".key", ".xls", ".xlsx", ".odp", ".odt"}
)

// sniffAudio reports whether the first bytes are of a sound or video file.
func sniffAudio(head []byte) bool {
	switch {
	case bytes.HasPrefix(head, []byte("ID3")), bytes.HasPrefix(head, []byte("OggS")), bytes.HasPrefix(head, []byte("fLaC")), bytes.HasPrefix(head, []byte("#!AMR")):
		return true
	case len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WAVE":
		return true
	case len(head) >= 8 && string(head[4:8]) == "ftyp":
		return true
	case len(head) >= 2 && head[0] == 0xFF && head[1]&0xE0 == 0xE0: // an MPEG audio frame
		return true
	}
	return false
}

var (
	errAudio  = problem(http.StatusUnsupportedMediaType, "audio_not_supported", "Recordings are not transcribed here. Upload the transcript as txt, srt or vtt.")
	errOffice = problem(http.StatusUnsupportedMediaType, "office_file", "Save the document as PDF and upload that.")
	errOldPPT = problem(http.StatusUnsupportedMediaType, "ppt_old", "This presentation is in the format of PowerPoint 97-2003 (.ppt). Save it in PowerPoint as .pptx or PDF and upload it again.")
)

// InboxUpload is an upload as it was received.
type InboxUpload struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Format string `json:"format"`
	Kind   string `json:"kind"`
}

// excerpt is the start of a text, at most inboxExcerpt characters.
func excerpt(text string) string {
	if r := []rune(text); len(r) > inboxExcerpt {
		return string(r[:inboxExcerpt])
	}
	return text
}

// transcriptExcerpt is the start of a transcript with names masked, as
// sorting reads it.
func transcriptExcerpt(segments []transcript.Segment) string {
	masked, _ := transcript.HideNames(segments)
	var b strings.Builder
	for _, seg := range masked {
		if b.Len() > inboxExcerpt*3 {
			break
		}
		b.WriteString(seg.Text)
		b.WriteByte('\n')
	}
	return excerpt(b.String())
}

// AddInboxFile receives one dropped file and keeps it waiting to be sorted.
// modified is the file's time on the student's computer ("YYYY-MM-DDTHH:MM",
// their own time zone) or ""; courseID, when not 0, is the course the student
// dropped it on, taken as their choice. A file the user already has (a
// material, a transcript or a waiting upload with the same SHA-256) is
// refused as a duplicate. Sound files are refused with what to upload instead.
func (s *Service) AddInboxFile(ctx context.Context, us *store.UserStore, filename, modified string, courseID int64, upload io.Reader) (InboxUpload, error) {
	name := displayName(filename)
	ext := strings.ToLower(path.Ext(name))
	if slices.Contains(audioExts, ext) {
		return InboxUpload{}, errAudio
	}
	if slices.Contains(officeExts, ext) {
		return InboxUpload{}, errOffice
	}
	if ext == ".ppt" {
		return InboxUpload{}, errOldPPT
	}
	in := store.NewInboxItem{Name: name}
	if courseID != 0 {
		if _, err := us.Course(ctx, courseID); err != nil {
			return InboxUpload{}, storeError(err)
		}
		in.Choice.Course = &courseID
	}
	if _, err := time.Parse("2006-01-02T15:04", modified); err == nil {
		in.Modified = modified
	}
	temp, size, sum, err := s.Files.receive(upload, MaxInboxBytes)
	if errors.Is(err, errUpload) {
		return InboxUpload{}, problem(http.StatusBadRequest, "upload_failed", "The upload did not arrive completely.")
	}
	if err != nil {
		return InboxUpload{}, err
	}
	kept := false
	defer func() {
		if !kept {
			s.Files.remove(temp)
		}
	}()
	if size > MaxInboxBytes {
		return InboxUpload{}, problem(http.StatusRequestEntityTooLarge, "too_large", "The file is larger than %d MB.", MaxInboxBytes>>20)
	}
	if _, found, err := us.Duplicate(ctx, sum); err != nil {
		return InboxUpload{}, err
	} else if found {
		return InboxUpload{}, problem(http.StatusConflict, "duplicate", "This file was uploaded already.")
	}
	in.Size, in.SHA256 = size, sum
	file, err := s.Files.root.Open(temp)
	if err != nil {
		return InboxUpload{}, err
	}
	defer file.Close()
	head := make([]byte, 1024)
	n, _ := file.ReadAt(head, 0)
	head = head[:n]
	detectText := ""
	var pdf keptPDF
	switch media, image := sniffImage(head); {
	case image:
		if size > MaxImageBytes {
			return InboxUpload{}, problem(http.StatusRequestEntityTooLarge, "too_large", "A picture may be at most %d MB.", MaxImageBytes>>20)
		}
		in.Format, in.MediaType = "image", media
	case sniffAudio(head):
		return InboxUpload{}, errAudio
	default:
		// A zip or an OLE file that is neither an HWP document nor a
		// presentation (docx, doc, xlsx) is refused with errOffice when it is
		// read.
		kind, ok := sniffDocument(head)
		if !ok {
			return InboxUpload{}, problem(http.StatusUnsupportedMediaType, "unsupported_type", "Only PDF, HWP, PPTX, text, transcripts and timetable pictures can be uploaded.")
		}
		if kind == extract.KindPDF || kind == extract.KindOffice {
			if size > MaxUploadBytes {
				return InboxUpload{}, problem(http.StatusRequestEntityTooLarge, "too_large", "The file is larger than %d MB.", MaxUploadBytes>>20)
			}
			read, err := readDocument(ctx, file, kind, size)
			if err != nil {
				return InboxUpload{}, err
			}
			// An HWP document or a presentation waits as its PDF.
			pdf = s.maybePDF(ctx, file, read)
			doc := pdf.doc
			in.Format, in.Text, in.PDFReason = read.Format, doc.Text, pdf.reason
			in.Pages, in.TextPages, in.Chars, in.Tokens = doc.Pages, doc.TextPages, doc.Chars, llm.EstimateTokens(doc.Text)
			pages := transcript.SplitPages(doc.Text, doc.Pages)
			in.Excerpt = excerpt(strings.Join(pages[:min(len(pages), inboxPages)], "\n"))
			detectText = in.Excerpt
			break
		}
		if size > MaxTranscriptBytes {
			return InboxUpload{}, problem(http.StatusRequestEntityTooLarge, "too_large", "A transcript may be at most %d MB.", MaxTranscriptBytes>>20)
		}
		// The text itself is not kept: a transcript keeps only its paragraphs
		// with names masked, once it is applied. The excerpt has names masked.
		format, segments, terr := transcript.Parse(io.NewSectionReader(file, 0, size))
		switch {
		case terr == nil && format != transcript.TXT:
			in.Format = string(format)
		case size > MaxTextBytes:
			// Too long for a text material: only a transcript, read line by line.
			if terr != nil {
				return InboxUpload{}, problem(http.StatusUnprocessableEntity, "transcript_empty", "No transcript text could be read from this file.")
			}
			in.Format = "text"
		default:
			data := make([]byte, size)
			if _, err := file.ReadAt(data, 0); err != nil {
				return InboxUpload{}, err
			}
			doc, derr := extract.Text(data, MaxChars)
			if derr != nil {
				return InboxUpload{}, extractError(derr)
			}
			in.Format, in.Chars, in.Tokens = "text", doc.Chars, llm.EstimateTokens(doc.Text)
			detectText = excerpt(doc.Text)
		}
		if terr == nil {
			in.Excerpt = transcriptExcerpt(segments)
		} else {
			in.Excerpt = detectText
		}
	}
	files, err := s.keepFiles(temp, pdf)
	if err != nil {
		return InboxUpload{}, err
	}
	kept = true
	in.File = files[0]
	if len(files) == 2 {
		in.PDFFile, in.PDFSize = files[1], pdf.size
	}
	it, err := us.AddInboxItem(ctx, in)
	if err != nil {
		s.Files.remove(files...)
		return InboxUpload{}, storeError(err)
	}
	return InboxUpload{ID: it.ID, Name: it.Name, Format: it.Format, Kind: string(sorting.DetectKind(it.Name, it.Format, detectText))}, nil
}

// InboxItemView is a waiting upload with where it seems to go. Kind, course
// and week are the student's choice where they made one (…By "user"), else
// the rules' guess ("rule"), else a model's ("model"); a course or week of 0
// is not known. Confidence (0 to 1) is how sure the guess is as a whole;
// the list shows the least sure first.
type InboxItemView struct {
	ID       int64    `json:"id"`
	Name     string   `json:"name"`
	Format   string   `json:"format"`
	Size     int64    `json:"size"`
	Pages    int      `json:"pages"`
	Kinds    []string `json:"kinds"` // what the file may be
	Kind     string   `json:"kind"`
	KindBy   string   `json:"kind_by"`
	CourseID int64    `json:"course_id"`
	CourseBy string   `json:"course_by"`
	Week     int      `json:"week"`
	WeekBy   string   `json:"week_by"`
	// WeekReason is why a transcript's week (or SuggestedWeek) was guessed.
	WeekReason string `json:"week_reason"`
	// SuggestedWeek is the week a transcript's clues point at when they are
	// too weak or disagree: shown as an estimate, not chosen; 0 when none.
	SuggestedWeek int `json:"suggested_week"`
	// A transcript's lecture PDFs, in the order the class went through them:
	// materials of the course in the order of their week's row, then uploads
	// waiting here that will be ones (PairItemIDs).
	MaterialIDs []int64 `json:"material_ids"`
	PairItemIDs []int64 `json:"pair_item_ids"`
	MaterialBy  string  `json:"material_by"`
	Reason      string  `json:"reason"`
	Confidence  float64 `json:"confidence"`
	NoWeekTable bool    `json:"no_week_table"`
	TakenAt     string  `json:"taken_at"` // when a transcript was recorded, "YYYY-MM-DD HH:MM" or a date
	CreatedAt   int64   `json:"created_at"`
}

// InboxWeek is a week of a course as sorting used it.
type InboxWeek struct {
	Week  int    `json:"week"`
	Date  string `json:"date"`
	Topic string `json:"topic"`
}

// InboxMaterial is a PDF material of a course a transcript may go with.
type InboxMaterial struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Week int    `json:"week"`
}

// InboxCourse is a course a waiting upload may go to. FromSyllabus: its
// week table is not saved yet but read from a syllabus waiting here.
type InboxCourse struct {
	ID           int64           `json:"id"`
	Name         string          `json:"name"`
	Weeks        []InboxWeek     `json:"weeks"`
	FromSyllabus bool            `json:"from_syllabus"`
	Materials    []InboxMaterial `json:"materials"`
}

// Inbox is everything the sorting screen shows.
type Inbox struct {
	Items   []InboxItemView `json:"items"`
	Courses []InboxCourse   `json:"courses"`
}

type inboxCourse struct {
	sorting.Course
	view InboxCourse
	// weekOf is the week each material is linked to.
	weekOf map[int64]int
	// weekPDFs are the PDFs of each week, in the order of the week's row.
	weekPDFs map[int][]int64
	// lecture are the materials with pages the student calls lecture
	// material: the notes a class transcript may go with.
	lecture map[int64]bool
}

// noteLookBack is how many weeks before its own a class may still be going
// through a lecture note: a professor who hands out a note in week 3 may
// teach it in weeks 3, 4 and 5.
const noteLookBack = 3

// noteCandidates are the lecture notes a class of the week may have gone
// through, in the order of the course: those of the weeks before it (up to
// noteLookBack), then its own, each in the order of its week's row. Without
// a week, every note of the course in week order, the latest
// MaxTranscriptMaterials of them.
func (c *inboxCourse) noteCandidates(week int) []int64 {
	var out []int64
	for _, w := range c.Weeks {
		if week > 0 && (w.Week < week-noteLookBack || w.Week > week) {
			continue
		}
		for _, id := range c.weekPDFs[w.Week] {
			if c.lecture[id] && !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	if week == 0 && len(out) > MaxTranscriptMaterials {
		out = out[len(out)-MaxTranscriptMaterials:]
	}
	return out
}

// weekNotes are the PDFs a transcript of the week is shown with before its
// words are read: those of the week's row, or when the row has none, the
// last lecture note of the weeks before (a note taught over several weeks).
func (c *inboxCourse) weekNotes(week int) []int64 {
	if pdfs := c.weekPDFs[week]; len(pdfs) > 0 {
		return pdfs
	}
	if cands := c.noteCandidates(week); len(cands) > 0 {
		return cands[len(cands)-1:]
	}
	return nil
}

func (c *inboxCourse) hasWeek(n int) bool {
	return slices.ContainsFunc(c.Weeks, func(w sorting.Week) bool { return w.Week == n })
}

// inboxCourses reads what sorting needs of every course of the user.
func inboxCourses(ctx context.Context, us *store.UserStore) ([]*inboxCourse, error) {
	list, err := us.Courses(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*inboxCourse, 0, len(list))
	for _, c := range list {
		info, err := us.CourseInfo(ctx, c.ID)
		if err != nil {
			return nil, err
		}
		weeks, err := us.Weeks(ctx, c.ID)
		if err != nil {
			return nil, err
		}
		materials, err := us.Materials(ctx, c.ID)
		if err != nil {
			return nil, err
		}
		videos, err := us.LMSVideos(ctx, c.ID)
		if err != nil {
			return nil, err
		}
		ic := &inboxCourse{
			Course:   sorting.Course{ID: c.ID, Name: c.Name, Code: info.Code, Professor: info.Professor},
			view:     InboxCourse{ID: c.ID, Name: c.Name, Weeks: []InboxWeek{}, Materials: []InboxMaterial{}},
			weekOf:   map[int64]int{},
			weekPDFs: map[int][]int64{},
			lecture:  map[int64]bool{},
		}
		for _, m := range info.Meetings {
			start, _ := clockMinutes(m.Start)
			end, _ := clockMinutes(m.End)
			ic.Meetings = append(ic.Meetings, sorting.Meeting{Weekday: m.Weekday, Start: start, End: end})
		}
		for _, v := range videos {
			ic.Videos = append(ic.Videos, sorting.Video{Week: v.Week, Title: v.Title})
		}
		pdf := map[int64]bool{}
		for _, m := range materials {
			pdf[m.ID] = m.Pages > 0 // a PDF or an HWP document
			ic.lecture[m.ID] = pdf[m.ID] && m.Category == "lecture"
		}
		for _, w := range weeks {
			ic.Weeks = append(ic.Weeks, sorting.Week{Week: w.Week, Date: w.Date, Topic: w.Topic})
			for _, id := range w.MaterialIDs {
				if _, ok := ic.weekOf[id]; !ok {
					ic.weekOf[id] = w.Week
				}
				if pdf[id] && !slices.Contains(ic.weekPDFs[w.Week], id) {
					ic.weekPDFs[w.Week] = append(ic.weekPDFs[w.Week], id)
				}
			}
		}
		for _, m := range materials {
			if m.Pages > 0 {
				ic.view.Materials = append(ic.view.Materials, InboxMaterial{ID: m.ID, Name: m.Name, Week: ic.weekOf[m.ID]})
			}
		}
		out = append(out, ic)
	}
	return out, nil
}

// sortItems works out where each waiting upload goes, from the student's
// choices, the rules and a model's suggestions, in that order. A syllabus
// waiting here lends its week table to a course that has none yet, so the
// other files are sorted into its weeks before it is read for real.
func sortItems(items []store.InboxItem, courses []*inboxCourse) []InboxItemView {
	byID := map[int64]*inboxCourse{}
	plain := make([]sorting.Course, len(courses))
	for i, c := range courses {
		byID[c.ID] = c
		plain[i] = c.Course
	}
	views := make([]InboxItemView, len(items))
	files := make([]sorting.File, len(items))
	reasons := make([][]string, len(items))
	scores := make([]float64, len(items))
	year := time.Now().Year()
	// What each file is and its course.
	for i, it := range items {
		v := &views[i]
		*v = InboxItemView{ID: it.ID, Name: it.Name, Format: it.Format, Size: it.Size, Pages: it.Pages, CreatedAt: it.CreatedAt, Kinds: []string{},
			MaterialIDs: []int64{}, PairItemIDs: []int64{}}
		for _, k := range sorting.Kinds(it.Format) {
			v.Kinds = append(v.Kinds, string(k))
		}
		kind := sorting.DetectKind(it.Name, it.Format, it.Excerpt)
		v.KindBy = "rule"
		if it.Kind != "" && slices.Contains(v.Kinds, it.Kind) {
			kind, v.KindBy = sorting.Kind(it.Kind), "user"
		}
		v.Kind = string(kind)
		f := sorting.File{Name: it.Name, Kind: kind, Text: it.Excerpt}
		if kind == sorting.Transcript {
			f.Taken = sorting.TakenAt(it.Name, it.Excerpt, it.Modified, year)
			v.TakenAt = f.Taken.Date
			if f.Taken.Date != "" && f.Taken.Minute >= 0 {
				v.TakenAt += fmt.Sprintf(" %02d:%02d", f.Taken.Minute/60, f.Taken.Minute%60)
			}
		}
		files[i] = f
		switch {
		case it.Course != nil && byID[*it.Course] != nil:
			v.CourseID, v.CourseBy, scores[i] = *it.Course, "user", 1
		default:
			g := sorting.MatchCourse(plain, f)
			if g.Course != 0 {
				v.CourseID, v.CourseBy, scores[i] = g.Course, "rule", g.Score
				reasons[i] = append(reasons[i], g.Reason)
			} else if it.ModelCourse != 0 && byID[it.ModelCourse] != nil {
				v.CourseID, v.CourseBy, scores[i] = it.ModelCourse, "model", it.ModelConfidence
				reasons[i] = append(reasons[i], "AI: "+it.ModelReason)
			} else {
				reasons[i] = append(reasons[i], g.Reason)
			}
		}
	}
	// Syllabi first: their week tables, for courses without one.
	for i, it := range items {
		c := byID[views[i].CourseID]
		if views[i].Kind != string(sorting.Syllabus) || c == nil || len(c.Weeks) > 0 {
			continue
		}
		if weeks := sorting.ParseWeeks(it.Excerpt, year); weeks != nil {
			c.Weeks, c.view.FromSyllabus = weeks, true
		}
	}
	for i, c := range courses {
		plain[i] = c.Course
		for _, w := range c.Weeks {
			c.view.Weeks = append(c.view.Weeks, InboxWeek{Week: w.Week, Date: w.Date, Topic: w.Topic})
		}
	}
	// Weeks, and the lecture PDF of a transcript.
	for i, it := range items {
		v := &views[i]
		c := byID[v.CourseID]
		weekly := v.Kind == string(sorting.Material) || v.Kind == string(sorting.Transcript)
		if c == nil || !weekly {
			v.Confidence = scores[i]
			continue
		}
		v.NoWeekTable = len(c.Weeks) == 0
		weekScore := 0.0
		switch {
		case it.Week != nil:
			v.Week, v.WeekBy, weekScore = *it.Week, "user", 1
		case v.Kind == string(sorting.Transcript):
			if v.NoWeekTable {
				break
			}
			g := sorting.MatchTranscriptWeek(c.Course, files[i], sorting.TermOf(files[i].Taken.Date, plain))
			v.WeekReason = g.Reason
			switch {
			case g.Week != 0 && g.Score >= sorting.Sure:
				v.Week, v.WeekBy, weekScore = g.Week, "rule", g.Score
				reasons[i] = append(reasons[i], g.Reason)
			case it.ModelWeek != 0 && it.ModelCourse == v.CourseID && c.hasWeek(it.ModelWeek):
				v.Week, v.WeekBy, weekScore = it.ModelWeek, "model", it.ModelConfidence
				v.WeekReason = "AI: " + it.ModelReason
				if v.CourseBy != "model" {
					reasons[i] = append(reasons[i], v.WeekReason)
				}
			case g.Week != 0:
				// Too weak to take: shown as an estimate for the student to choose.
				v.SuggestedWeek = g.Week
				reasons[i] = append(reasons[i], g.Reason)
			default:
				reasons[i] = append(reasons[i], g.Reason)
			}
		default:
			g := sorting.MatchWeek(c.Course, files[i])
			switch {
			case g.Week != 0:
				v.Week, v.WeekBy, weekScore = g.Week, "rule", g.Score
				reasons[i] = append(reasons[i], g.Reason)
			case it.ModelWeek != 0 && it.ModelCourse == v.CourseID && c.hasWeek(it.ModelWeek):
				v.Week, v.WeekBy, weekScore = it.ModelWeek, "model", it.ModelConfidence
				if v.CourseBy != "model" {
					reasons[i] = append(reasons[i], "AI: "+it.ModelReason)
				}
			default:
				reasons[i] = append(reasons[i], g.Reason)
			}
		}
		switch {
		case v.NoWeekTable && v.WeekBy == "":
			v.Confidence = scores[i]
		case v.Week == 0 && v.WeekBy != "user":
			v.Confidence = min(scores[i], 0.3)
		default:
			v.Confidence = min(scores[i], weekScore)
		}
	}
	// A transcript goes with the PDFs (or HWP documents) of its week, in the
	// order of the week's row: those the course has, then those waiting here
	// for the same course and week.
	for i, it := range items {
		v := &views[i]
		c := byID[v.CourseID]
		if v.Kind != string(sorting.Transcript) || c == nil {
			continue
		}
		if it.Materials != nil {
			for _, id := range it.Materials {
				if slices.ContainsFunc(c.view.Materials, func(m InboxMaterial) bool { return m.ID == id }) && !slices.Contains(v.MaterialIDs, id) {
					v.MaterialIDs = append(v.MaterialIDs, id)
				}
			}
			v.MaterialBy = "user"
		} else if v.Week > 0 {
			// What its words cover is read when it is applied (AddTranscript);
			// until then, the notes of its week.
			v.MaterialIDs = append(v.MaterialIDs, c.weekNotes(v.Week)...)
			for j, other := range views {
				if other.Kind == string(sorting.Material) && pagedFormat(other.Format) && other.CourseID == v.CourseID && other.Week == v.Week &&
					len(v.MaterialIDs)+len(v.PairItemIDs) < MaxTranscriptMaterials {
					v.PairItemIDs = append(v.PairItemIDs, items[j].ID)
				}
			}
			v.MaterialIDs = v.MaterialIDs[:min(len(v.MaterialIDs), MaxTranscriptMaterials)]
			v.MaterialBy = v.WeekBy
		}
		if len(v.MaterialIDs) == 0 && len(v.PairItemIDs) == 0 {
			v.MaterialBy = ""
			if it.Materials == nil {
				reasons[i] = append(reasons[i], "같이 볼 강의 PDF 없음")
			}
			v.Confidence = min(v.Confidence, 0.3)
		}
	}
	for i := range views {
		v := &views[i]
		v.Confidence = round2(v.Confidence)
		weekly := v.Kind == string(sorting.Material) || v.Kind == string(sorting.Transcript)
		if v.CourseBy == "user" && (!weekly || v.WeekBy == "user" || v.NoWeekTable) && len(reasons[i]) == 0 {
			v.Reason = "직접 고름"
		} else {
			v.Reason = strings.Join(reasons[i], " · ")
		}
	}
	slices.SortStableFunc(views, func(a, b InboxItemView) int {
		switch {
		case a.Confidence < b.Confidence:
			return -1
		case a.Confidence > b.Confidence:
			return 1
		}
		return int(a.ID - b.ID)
	})
	return views
}

func round2(x float64) float64 { return float64(int(x*100+0.5)) / 100 }

// Inbox lists the uploads waiting to be sorted with where they seem to go.
// Uploads that waited longer than inboxKeep are dropped first.
func (s *Service) Inbox(ctx context.Context, us *store.UserStore) (Inbox, error) {
	old, err := us.DeleteInboxBefore(ctx, time.Now().Add(-inboxKeep).UnixMilli())
	if err != nil {
		return Inbox{}, err
	}
	s.Files.remove(old...)
	items, err := us.InboxItems(ctx)
	if err != nil {
		return Inbox{}, err
	}
	courses, err := inboxCourses(ctx, us)
	if err != nil {
		return Inbox{}, err
	}
	out := Inbox{Items: sortItems(items, courses), Courses: make([]InboxCourse, len(courses))}
	for i, c := range courses {
		out.Courses[i] = c.view
	}
	return out, nil
}

// InboxChoice is what the student set for a waiting upload: an empty kind, a
// course of 0, a week of -1 and no list of materials (null) leave that to the
// guess; week 0 is no week. MaterialIDs are a transcript's PDFs, in the order
// the class went through them.
type InboxChoice struct {
	Kind        string  `json:"kind"`
	CourseID    int64   `json:"course_id"`
	Week        int     `json:"week"`
	MaterialIDs []int64 `json:"material_ids"`
}

// SetInboxChoice records the student's correction of a waiting upload.
func (s *Service) SetInboxChoice(ctx context.Context, us *store.UserStore, id int64, in InboxChoice) error {
	it, err := us.InboxItem(ctx, id)
	if err != nil {
		return storeError(err)
	}
	invalid := problem(http.StatusBadRequest, "invalid_choice", "This choice is not possible for the file.")
	var c store.InboxChoice
	if in.Kind != "" {
		if !slices.Contains(sorting.Kinds(it.Format), sorting.Kind(in.Kind)) {
			return invalid
		}
		c.Kind = in.Kind
	}
	if in.CourseID != 0 {
		if _, err := us.Course(ctx, in.CourseID); err != nil {
			return storeError(err)
		}
		c.Course = &in.CourseID
	}
	if in.Week < -1 || in.Week > maxWeeks {
		return invalid
	}
	if in.Week >= 0 {
		c.Week = &in.Week
	}
	if in.MaterialIDs != nil {
		if len(in.MaterialIDs) > MaxTranscriptMaterials || len(compact(in.MaterialIDs)) != len(in.MaterialIDs) {
			return invalid
		}
		course := in.CourseID
		for _, mid := range in.MaterialIDs {
			m, _, err := us.MaterialFile(ctx, mid)
			if err != nil {
				return storeError(err)
			}
			if course == 0 {
				course = m.CourseID
			}
			if m.Pages == 0 || m.CourseID != course {
				return invalid
			}
		}
		c.Materials = in.MaterialIDs
	}
	return storeError(us.SetInboxChoice(ctx, id, c))
}

// DiscardInbox drops a waiting upload and its file.
func (s *Service) DiscardInbox(ctx context.Context, us *store.UserStore, id int64) error {
	files, err := us.DeleteInboxItem(ctx, id)
	if err != nil {
		return storeError(err)
	}
	s.Files.remove(files...)
	return nil
}

// InboxResult says what applying one upload did, or why it did not.
type InboxResult struct {
	ID           int64  `json:"id"`
	OK           bool   `json:"ok"`
	Code         string `json:"code,omitempty"`
	Kind         string `json:"kind"`
	CourseID     int64  `json:"course_id"`
	MaterialID   int64  `json:"material_id,omitempty"`
	TranscriptID int64  `json:"transcript_id,omitempty"`
	JobID        int64  `json:"job_id,omitempty"`
}

// applyOrder applies syllabi first, then materials, then the transcripts
// that may go with those materials.
func applyOrder(kind string) int {
	switch sorting.Kind(kind) {
	case sorting.Syllabus, sorting.Timetable:
		return 0
	case sorting.Material:
		return 1
	}
	return 2
}

// ApplyInbox moves the named uploads where the sorting screen says, each on
// its own: one that cannot go (no course chosen, a full course) stays
// waiting with its reason. A syllabus or timetable picture is read with
// provider's key, which starts the ordinary syllabus reading of its course;
// today is the student's date for that reading.
func (s *Service) ApplyInbox(ctx context.Context, us *store.UserStore, ids []int64, provider, today string) ([]InboxResult, error) {
	if len(ids) == 0 || len(ids) > store.MaxInboxItems {
		return nil, problem(http.StatusBadRequest, "invalid_request", "Name 1 to %d uploads.", store.MaxInboxItems)
	}
	inbox, err := s.Inbox(ctx, us)
	if err != nil {
		return nil, err
	}
	var todo []InboxItemView
	results := map[int64]*InboxResult{}
	out := make([]InboxResult, 0, len(ids))
	for _, id := range ids {
		if _, dup := results[id]; dup {
			continue
		}
		out = append(out, InboxResult{ID: id, Code: "not_found"})
		results[id] = nil
		if i := slices.IndexFunc(inbox.Items, func(v InboxItemView) bool { return v.ID == id }); i >= 0 {
			todo = append(todo, inbox.Items[i])
		}
	}
	for i := range out {
		results[out[i].ID] = &out[i]
	}
	slices.SortStableFunc(todo, func(a, b InboxItemView) int { return applyOrder(a.Kind) - applyOrder(b.Kind) })
	for _, v := range todo {
		r := results[v.ID]
		r.Kind, r.CourseID, r.Code = v.Kind, v.CourseID, ""
		if v.Kind == string(sorting.Transcript) {
			for _, p := range v.PairItemIDs {
				if pair := results[p]; pair != nil && pair.OK {
					v.MaterialIDs = append(v.MaterialIDs, pair.MaterialID)
				}
			}
		}
		err := s.applyOne(ctx, us, v, provider, today, r)
		var p *Problem
		switch {
		case err == nil:
			r.OK = true
		case errors.As(err, &p):
			r.Code = p.Code
		default:
			log.Printf("study: apply upload: %v", err)
			r.Code = "internal"
		}
	}
	return out, nil
}

func (s *Service) applyOne(ctx context.Context, us *store.UserStore, v InboxItemView, provider, today string, r *InboxResult) error {
	if v.CourseID == 0 {
		return problem(http.StatusConflict, "course_needed", "Choose the course first.")
	}
	it, err := us.InboxItem(ctx, v.ID)
	if err != nil {
		return storeError(err)
	}
	switch sorting.Kind(v.Kind) {
	case sorting.Material:
		m := store.NewMaterial{Name: it.Name, Size: it.Size, SHA256: it.SHA256}
		if v.CourseBy == "user" {
			m.CourseBy = "user"
		}
		if v.WeekBy == "user" {
			m.WeekBy = "user"
		}
		if pagedFormat(it.Format) {
			text, err := us.InboxText(ctx, it.ID)
			if err != nil {
				return storeError(err)
			}
			m.Kind, m.Text, m.Pages, m.TextPages, m.Chars, m.Tokens = materialKind(it.Format), text, it.Pages, it.TextPages, it.Chars, it.Tokens
			switch {
			case it.PDFFile != "":
				// The material is the PDF; the store keeps the original apart.
				m.Kind, m.PDFState = "pdf", store.PDFDone
			case it.PDFReason == pdfUnavailable || it.PDFReason == pdfTimeout:
				m.PDFState, m.PDFReason = store.PDFPending, it.PDFReason
			case it.PDFReason != "":
				m.PDFState, m.PDFReason = store.PDFFailed, it.PDFReason
			}
		} else {
			doc, err := s.inboxText(it)
			if err != nil {
				return err
			}
			m.Kind, m.Text, m.Chars, m.Tokens = "text", doc.Text, doc.Chars, llm.EstimateTokens(doc.Text)
		}
		material, err := us.MaterialFromInbox(ctx, it.ID, v.CourseID, v.Week, m)
		if err != nil {
			return storeError(err)
		}
		if m.PDFState == store.PDFPending {
			s.pdfs.wake()
		}
		r.MaterialID = material.ID
		return nil
	case sorting.Transcript:
		if len(v.MaterialIDs) == 0 {
			return problem(http.StatusConflict, "pair_needed", "Choose the lecture PDF the transcript goes with.")
		}
		file, err := s.Files.root.Open(it.File)
		if err != nil {
			return err
		}
		// Notes the student picked are theirs; those of a week (theirs or a
		// guess) give way to the notes the transcript's words cover.
		meta := TranscriptMeta{Modified: it.Modified, Week: max(v.Week, 0)}
		if v.MaterialBy == "user" && it.Materials != nil {
			meta.MaterialsBy = "user"
		}
		t, err := s.AddTranscript(ctx, us, v.MaterialIDs, it.Name, file, meta)
		file.Close()
		if err != nil {
			return err
		}
		r.MaterialID, r.TranscriptID = v.MaterialIDs[0], t.ID
		return s.DiscardInbox(ctx, us, it.ID)
	}
	// A syllabus or a timetable picture: read in its course, as if uploaded there.
	if err := s.checkProvider(ctx, us, provider); err != nil {
		return err
	}
	im := store.Import{Name: it.Name}
	switch it.Format {
	case "image":
		data, err := s.Files.read(it.File, MaxImageBytes)
		if err != nil {
			return err
		}
		im.Kind, im.MediaType, im.Data, im.Tokens = "image", it.MediaType, data, imageTokens
	case "pdf", "hwp", "pptx":
		text, err := us.InboxText(ctx, it.ID)
		if err != nil {
			return storeError(err)
		}
		im.Kind, im.Text = materialKind(it.Format), text
	default:
		doc, err := s.inboxText(it)
		if err != nil {
			return err
		}
		im.Kind, im.Text = "text", doc.Text
	}
	if im.Kind != "image" {
		if im.Tokens = llm.EstimateTokens(im.Text); im.Tokens > MaxImportTokens {
			return problem(http.StatusUnprocessableEntity, "syllabus_too_long", "This is too long for a syllabus. Upload it as course material instead.")
		}
	}
	saved, err := us.AddImport(ctx, v.CourseID, im)
	if err != nil {
		return storeError(err)
	}
	job, err := s.StartExtract(ctx, us, v.CourseID, saved.ID, provider, today)
	if err != nil {
		return err
	}
	r.JobID = job.ID
	return s.DiscardInbox(ctx, us, it.ID)
}

// inboxText reads the text of a waiting text file again; it is not kept
// while the file waits.
func (s *Service) inboxText(it store.InboxItem) (extract.Document, error) {
	if it.Size > MaxTextBytes {
		return extract.Document{}, problem(http.StatusRequestEntityTooLarge, "too_large", "A text file may be at most %d MB; this one can only be a transcript.", MaxTextBytes>>20)
	}
	data, err := s.Files.read(it.File, MaxTextBytes)
	if err != nil {
		return extract.Document{}, err
	}
	doc, err := extract.Text(data, MaxChars)
	if err != nil {
		return doc, extractError(err)
	}
	return doc, nil
}

// InboxSort asks a model where the uploads the rules could not place go. It
// has no tools: the courses and the first pages of each file are in the task.
// Its answer is only a suggestion the student sees and corrects.
var InboxSort = agent.Kind{
	Name: "inbox_sort",
	System: `You help a university student sort files they uploaded into their courses and into the weeks of each course. Call ` + agent.SubmitTool + ` once with a result for every file.

The task is JSON: "courses" are the student's courses, with their course number, professor, class times and week table (week, date of its first class, topic) where known; "files" are the files, each with its name, what it is (lecture material or a class transcript), when a transcript was recorded where known, the start of its text, and for a transcript the words said most often.

` + untrusted + `

For every file:
- course_id: the id of the course the file is for, or 0 when the file says too little to tell. Judge by subject matter, course names, course numbers and professors.
- week: for a course with a week table, the week whose topic the file is about, or whose dates the recording falls in; otherwise 0. Give 0 rather than a guess.
- confidence: "high", "medium" or "low".
- reason: one short sentence in Korean on what you went by.`,
	Result: agent.Schema{
		Type:     "object",
		Required: []string{"files"},
		Properties: map[string]agent.Schema{
			"files": {Type: "array", MaxItems: inboxSortItems, Items: &agent.Schema{
				Type:     "object",
				Required: []string{"file", "course_id", "week", "confidence", "reason"},
				Properties: map[string]agent.Schema{
					"file":       {Type: "integer", Description: "The file's number from the task."},
					"course_id":  {Type: "integer", Description: "The course's id, or 0."},
					"week":       {Type: "integer", Description: "The week, or 0."},
					"confidence": {Type: "string", Enum: []string{"high", "medium", "low"}},
					"reason":     {Type: "string", MaxLength: 300},
				},
			}},
		},
	},
	Limits: agent.Limits{MaxSteps: 4, MaxTokens: 200_000, MaxOutputTokens: 8_000, MaxToolOutput: 1 << 16},
}

// needsModel reports whether the rules left a waiting upload's course, or
// the week of a course that has a week table, open.
func needsModel(v InboxItemView) bool {
	if v.CourseBy == "user" && (v.WeekBy == "user" || v.NoWeekTable) {
		return false
	}
	if v.CourseID == 0 {
		return true
	}
	weekly := v.Kind == string(sorting.Material) || v.Kind == string(sorting.Transcript)
	return weekly && !v.NoWeekTable && v.Week == 0 && v.WeekBy != "user"
}

// StartInboxSort starts a job that asks the model with provider's key about
// the uploads the rules left open, at most inboxSortItems of them.
func (s *Service) StartInboxSort(ctx context.Context, us *store.UserStore, provider string) (queue.Job, error) {
	if err := s.checkProvider(ctx, us, provider); err != nil {
		return queue.Job{}, err
	}
	inbox, err := s.Inbox(ctx, us)
	if err != nil {
		return queue.Job{}, err
	}
	ids := []int64{}
	for _, v := range inbox.Items {
		if needsModel(v) && len(ids) < inboxSortItems {
			ids = append(ids, v.ID)
		}
	}
	if len(ids) == 0 {
		return queue.Job{}, problem(http.StatusConflict, "nothing_to_sort", "Every upload has its course and week.")
	}
	jobs := s.Queue.ForUser(us.UserID())
	running, err := jobs.List(ctx, InboxSubject, false, 1)
	if err != nil {
		return queue.Job{}, err
	}
	if len(running) > 0 && (running[0].Status == queue.Queued || running[0].Status == queue.Running) {
		return queue.Job{}, problem(http.StatusConflict, "sort_busy", "The uploads are being sorted already.")
	}
	job, err := jobs.Enqueue(ctx, InboxSort.Name, InboxSubject, JobInput{MaterialIDs: []int64{}, Provider: provider, InboxIDs: ids})
	if errors.Is(err, queue.ErrTooMany) {
		return queue.Job{}, problem(http.StatusTooManyRequests, "too_many_jobs", "Too many jobs are waiting. Wait for one to finish.")
	}
	return job, err
}

var confidences = map[string]float64{"high": 0.8, "medium": 0.6, "low": 0.35}

// runInboxSort asks the model in one run and keeps its suggestions on the
// uploads; nothing moves until the student applies them.
func (s *Service) runInboxSort(ctx context.Context, job queue.Job) (json.RawMessage, error) {
	var in JobInput
	if err := json.Unmarshal(job.Payload, &in); err != nil {
		return nil, fmt.Errorf("study: job payload: %w", err)
	}
	us := s.Store.ForUser(job.UserID)
	inbox, err := s.Inbox(ctx, us)
	if err != nil {
		return nil, err
	}
	type taskWeek struct {
		Week  int    `json:"week"`
		Date  string `json:"date,omitempty"`
		Topic string `json:"topic"`
	}
	type taskCourse struct {
		ID        int64      `json:"id"`
		Name      string     `json:"name"`
		Code      string     `json:"code,omitempty"`
		Professor string     `json:"professor,omitempty"`
		Classes   string     `json:"classes,omitempty"`
		Weeks     []taskWeek `json:"weeks"`
	}
	type taskFile struct {
		File     int      `json:"file"`
		Name     string   `json:"name"`
		Kind     string   `json:"kind"`
		Recorded string   `json:"recorded,omitempty"`
		Start    string   `json:"start_of_text"`
		Keywords []string `json:"keywords,omitempty"`
	}
	courses, err := inboxCourses(ctx, us)
	if err != nil {
		return nil, err
	}
	task := struct {
		Courses []taskCourse `json:"courses"`
		Files   []taskFile   `json:"files"`
	}{Courses: []taskCourse{}, Files: []taskFile{}}
	weeksOf := map[int64]map[int]bool{}
	for _, c := range inbox.Courses {
		tc := taskCourse{ID: c.ID, Name: c.Name, Weeks: []taskWeek{}}
		for _, ic := range courses {
			if ic.ID == c.ID {
				tc.Code, tc.Professor = ic.Code, ic.Professor
				for _, m := range ic.Meetings {
					tc.Classes += fmt.Sprintf("%s %02d:%02d–%02d:%02d; ", []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}[m.Weekday], m.Start/60, m.Start%60, m.End/60, m.End%60)
				}
			}
		}
		weeksOf[c.ID] = map[int]bool{}
		for _, w := range c.Weeks {
			tc.Weeks = append(tc.Weeks, taskWeek{Week: w.Week, Date: w.Date, Topic: w.Topic})
			weeksOf[c.ID][w.Week] = true
		}
		task.Courses = append(task.Courses, tc)
	}
	asked := map[int]InboxItemView{}
	for _, v := range inbox.Items {
		if !slices.Contains(in.InboxIDs, v.ID) || !needsModel(v) {
			continue
		}
		it, err := us.InboxItem(ctx, v.ID)
		if err != nil {
			continue // dropped meanwhile
		}
		n := len(task.Files) + 1
		kind := "lecture material"
		if v.Kind == string(sorting.Transcript) {
			kind = "class transcript"
		}
		start := []rune(it.Excerpt)
		f := taskFile{File: n, Name: it.Name, Kind: kind, Recorded: v.TakenAt, Start: string(start[:min(len(start), inboxSortChars)])}
		if v.Kind == string(sorting.Transcript) {
			f.Keywords = sorting.Keywords(it.Excerpt, transcriptKeywords)
		}
		task.Files = append(task.Files, f)
		asked[n] = v
	}
	out := JobOutput{Provider: in.Provider, Parts: 1}
	if len(task.Files) == 0 {
		out.Title = "정리할 파일 없음"
		return json.Marshal(out)
	}
	m, err := s.jobModel(ctx, us, fmt.Sprintf("job %d", job.ID), in.Provider)
	if err != nil {
		return nil, err
	}
	out.Model = m.model
	raw, _ := json.Marshal(task)
	res, err := agent.Run(ctx, m.input(agent.Input{Kind: InboxSort, Task: string(raw)}))
	if res != nil {
		out.InputTokens, out.OutputTokens = res.Usage.InputTokens, res.Usage.OutputTokens
	}
	if err != nil {
		return nil, failure(job, err)
	}
	var answer struct {
		Files []struct {
			File       int    `json:"file"`
			CourseID   int64  `json:"course_id"`
			Week       int    `json:"week"`
			Confidence string `json:"confidence"`
			Reason     string `json:"reason"`
		} `json:"files"`
	}
	if err := json.Unmarshal(res.Value, &answer); err != nil {
		return nil, fmt.Errorf("study: inbox sort result: %w", err)
	}
	placed := 0
	for _, a := range answer.Files {
		v, ok := asked[a.File]
		if !ok {
			continue
		}
		course, week := a.CourseID, a.Week
		if _, known := weeksOf[course]; !known {
			course, week = 0, 0
		}
		if v.CourseBy == "user" || v.CourseBy == "rule" {
			// The model is asked about the week only; a course it disagrees on is not taken.
			if course != v.CourseID {
				week = 0
			}
			course = v.CourseID
		}
		if !weeksOf[course][week] {
			week = 0
		}
		if err := us.SetInboxModel(ctx, v.ID, course, week, cleanName(a.Reason, 200), confidences[a.Confidence]); err != nil {
			return nil, err
		}
		if course != 0 {
			placed++
		}
	}
	out.Title = fmt.Sprintf("파일 %d개 중 %d개 정리", len(task.Files), placed)
	return json.Marshal(out)
}
