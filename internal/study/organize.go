package study

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"harness/internal/study/sorting"
	"harness/internal/study/store"
	"harness/internal/study/transcript"
)

// MaterialEdit is what the ⋯ menu of a material sends; nil leaves a value as
// it is. Week 0 is no week.
type MaterialEdit struct {
	Name     *string `json:"name"`
	Category *string `json:"category"`
	CourseID *int64  `json:"course_id"`
	Week     *int    `json:"week"`
}

// EditMaterial renames, recategorizes or moves the user's material. A course
// or week set here is the student's own: automatic sorting leaves it alone.
func (s *Service) EditMaterial(ctx context.Context, us *store.UserStore, id int64, in MaterialEdit) (store.Material, error) {
	c := store.MaterialChange{Category: in.Category, Course: in.CourseID, Week: in.Week}
	if in.Name != nil {
		name := cleanName(*in.Name, 200)
		if name == "" {
			return store.Material{}, problem(http.StatusBadRequest, "invalid_name", "Give the material a name.")
		}
		c.Name = &name
	}
	if in.Category != nil && !slices.Contains(store.Categories, *in.Category) {
		return store.Material{}, problem(http.StatusBadRequest, "invalid_request", "Unknown category.")
	}
	if in.Week != nil && (*in.Week < 0 || *in.Week > maxWeeks) {
		return store.Material{}, problem(http.StatusBadRequest, "invalid_request", "The week is 0 to %d.", maxWeeks)
	}
	before, _, err := us.MaterialFile(ctx, id)
	if err != nil {
		return store.Material{}, storeError(err)
	}
	m, err := us.UpdateMaterial(ctx, id, c)
	if err != nil {
		return store.Material{}, storeError(err)
	}
	// Another week, course or category: the pages of the weeks of both
	// courses are worked out again.
	if in.Week != nil || in.CourseID != nil || in.Category != nil {
		s.RefreshWeekPages(ctx, us, before.CourseID)
		if m.CourseID != before.CourseID {
			s.RefreshWeekPages(ctx, us, m.CourseID)
		}
	}
	return m, nil
}

// Proposal is where automatic sorting would put a material. Locked: the
// student placed it by hand, so it is shown but left out unless they tick
// it. Estimated: the course has no week table and the week is read off the
// file only.
type Proposal struct {
	MaterialID int64   `json:"material_id"`
	Name       string  `json:"name"`
	FromCourse int64   `json:"from_course"`
	FromWeek   int     `json:"from_week"`
	ToCourse   int64   `json:"to_course"`
	ToWeek     int     `json:"to_week"`
	Reason     string  `json:"reason"`
	Confidence float64 `json:"confidence"`
	Locked     bool    `json:"locked"`
	Estimated  bool    `json:"estimated"`
}

// Organizing is what the "자동 정리" screen shows.
type Organizing struct {
	Proposals []Proposal `json:"proposals"`
	// Transcripts are the transcripts that would cover the PDFs of their
	// week, least sure first.
	Transcripts []TranscriptProposal `json:"transcripts"`
	Courses     []InboxCourse        `json:"courses"`
	// UndoAt is when the sorting that can be undone ran; 0: none.
	UndoAt int64 `json:"undo_at"`
}

// OrganizeMaterials works out, without a model, where the materials already
// uploaded belong: those of the course, or with courseID 0 every material,
// which may then move to another course. Only materials that would move are
// listed, least sure first. The transcripts of those courses are listed
// with the PDFs of their week where they cover others.
func (s *Service) OrganizeMaterials(ctx context.Context, us *store.UserStore, courseID int64) (Organizing, error) {
	if courseID != 0 {
		if _, err := us.Course(ctx, courseID); err != nil {
			return Organizing{}, storeError(err)
		}
	}
	courses, err := inboxCourses(ctx, us)
	if err != nil {
		return Organizing{}, err
	}
	places, err := us.MaterialPlaces(ctx)
	if err != nil {
		return Organizing{}, err
	}
	placeOf := map[int64]store.MaterialPlace{}
	for _, p := range places {
		placeOf[p.ID] = p
	}
	plain := make([]sorting.Course, len(courses))
	byID := map[int64]*inboxCourse{}
	for i, c := range courses {
		plain[i], byID[c.ID] = c.Course, c
	}
	out := Organizing{Proposals: []Proposal{}, Transcripts: []TranscriptProposal{}, Courses: make([]InboxCourse, len(courses))}
	for i, c := range courses {
		out.Courses[i] = c.view
	}
	for _, c := range courses {
		if courseID != 0 && c.ID != courseID {
			continue
		}
		transcripts, err := s.organizeTranscripts(ctx, us, c, plain)
		if err != nil {
			return Organizing{}, err
		}
		out.Transcripts = append(out.Transcripts, transcripts...)
		materials, err := us.Materials(ctx, c.ID)
		if err != nil {
			return Organizing{}, err
		}
		if len(materials) == 0 {
			continue
		}
		ids := make([]int64, len(materials))
		for i, m := range materials {
			ids[i] = m.ID
		}
		texts, err := us.MaterialTexts(ctx, c.ID, ids)
		if err != nil {
			return Organizing{}, err
		}
		for _, m := range texts {
			if c.split[m.ID] {
				// It runs over several weeks: its pages say where it goes.
				continue
			}
			at := placeOf[m.ID]
			text := m.Text
			if m.Pages > 0 {
				pages := transcript.SplitPages(m.Text, m.Pages)
				text = strings.Join(pages[:min(len(pages), inboxPages)], "\n")
			}
			f := sorting.File{Name: m.Name, Kind: sorting.Material, Text: excerpt(text)}
			p := Proposal{MaterialID: m.ID, Name: m.Name, FromCourse: at.Course, FromWeek: at.Week, ToCourse: at.Course, ToWeek: at.Week, Confidence: 1}
			var reasons []string
			if courseID == 0 {
				if g := sorting.MatchCourse(plain, f); g.Course != 0 && g.Course != at.Course {
					p.ToCourse, p.Confidence = g.Course, g.Score
					p.Locked = at.CourseBy == "user"
					reasons = append(reasons, g.Reason)
				}
			}
			target := byID[p.ToCourse]
			var g sorting.Guess
			if len(target.Weeks) > 0 {
				g = sorting.MatchWeek(target.Course, f)
			} else {
				g = sorting.EstimateWeek(f)
				p.Estimated = g.Week > 0
			}
			switch {
			case g.Week != 0 && (g.Week != at.Week || p.ToCourse != at.Course):
				p.ToWeek = g.Week
				p.Confidence = min(p.Confidence, g.Score)
				p.Locked = p.Locked || (at.WeekBy == "user" && p.ToCourse == at.Course)
				reasons = append(reasons, g.Reason)
			case p.ToCourse != at.Course:
				// Another course: the week of this one means nothing there.
				p.ToWeek = 0
			}
			if p.ToCourse == at.Course && p.ToWeek == at.Week {
				continue
			}
			p.Reason = strings.Join(reasons, " · ")
			p.Confidence = round2(p.Confidence)
			out.Proposals = append(out.Proposals, p)
		}
	}
	slices.SortStableFunc(out.Proposals, func(a, b Proposal) int {
		switch {
		case a.Confidence < b.Confidence:
			return -1
		case a.Confidence > b.Confidence:
			return 1
		}
		return int(a.MaterialID - b.MaterialID)
	})
	slices.SortStableFunc(out.Transcripts, func(a, b TranscriptProposal) int {
		switch {
		case a.Confidence < b.Confidence:
			return -1
		case a.Confidence > b.Confidence:
			return 1
		}
		return int(a.TranscriptID - b.TranscriptID)
	})
	at, err := us.OrganizeUndoAt(ctx)
	out.UndoAt = at
	return out, err
}

// OrganizeMove is one change of "자동 정리" the student applies.
type OrganizeMove struct {
	MaterialID int64 `json:"material_id"`
	CourseID   int64 `json:"course_id"`
	Week       int   `json:"week"`
}

// ApplyOrganizing applies the moves and transcript links the student kept,
// all or none, and keeps how the materials and transcripts were so it can be
// undone once. A transcript linked anew is placed again by its words and
// order; what that leaves open waits for a job the student starts.
func (s *Service) ApplyOrganizing(ctx context.Context, us *store.UserStore, moves []OrganizeMove, relinks []TranscriptRelink) error {
	if len(moves)+len(relinks) == 0 || len(moves) > store.MaxMaterialsPerCourse*20 || len(relinks) > store.MaxMaterialsPerCourse*20 {
		return problem(http.StatusBadRequest, "invalid_request", "Name the materials to move.")
	}
	list := make([]store.MaterialPlace, len(moves))
	for i, m := range moves {
		if m.Week < 0 || m.Week > maxWeeks {
			return problem(http.StatusBadRequest, "invalid_request", "The week is 0 to %d.", maxWeeks)
		}
		list[i] = store.MaterialPlace{ID: m.MaterialID, Course: m.CourseID, Week: m.Week}
	}
	links := make([]store.TranscriptLink, len(relinks))
	for i, r := range relinks {
		l, err := s.relinkPlan(ctx, us, r)
		if err != nil {
			return err
		}
		links[i] = l
	}
	if err := us.ApplyOrganize(ctx, list, links, s.transcriptBusy(ctx, us)); err != nil {
		return organizeError(err)
	}
	s.refreshAllWeekPages(ctx, us)
	return nil
}

// UndoOrganizing puts back the materials and transcripts the last "자동 정리"
// changed.
func (s *Service) UndoOrganizing(ctx context.Context, us *store.UserStore) (int, error) {
	n, err := us.UndoOrganize(ctx, s.transcriptBusy(ctx, us))
	if err != nil {
		return 0, organizeError(err)
	}
	s.refreshAllWeekPages(ctx, us)
	return n, nil
}

// organizeError says that a transcript being placed holds it as it is.
func organizeError(err error) error {
	if errors.Is(err, store.ErrConflict) {
		return problem(http.StatusConflict, "transcript_busy", "A transcript is being placed. Wait until it is done.")
	}
	return storeError(err)
}

// MaterialDependents counts what deleting the user's material deletes with it.
func (s *Service) MaterialDependents(ctx context.Context, us *store.UserStore, id int64) (store.Dependents, error) {
	d, err := us.MaterialDependents(ctx, id)
	return d, storeError(err)
}
