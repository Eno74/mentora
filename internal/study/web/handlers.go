package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"harness/internal/queue"
	"harness/internal/semester"
	"harness/internal/study"
	"harness/internal/study/store"
	"harness/internal/tenant"
)

func (s *Server) getConfig(w http.ResponseWriter, _ *http.Request) {
	type provider struct {
		Name         string `json:"name"`
		Label        string `json:"label"`
		DefaultModel string `json:"default_model"`
		// Local is an AI CLI on the user's computer (the desktop app only).
		Local bool `json:"local,omitempty"`
	}
	out := struct {
		Providers   []provider `json:"providers"`
		GoogleLogin bool       `json:"google_login"`
		// DevLogin is true only in a build with the "dev" tag.
		DevLogin bool `json:"dev_login"`
		// Desktop is true when this is the desktop app's own backend.
		Desktop  bool `json:"desktop"`
		UploadMB int  `json:"upload_mb"`
		TextMB   int  `json:"text_mb"`
		PDFPages int  `json:"pdf_pages"`
		// InboxFiles is how many files one drop may hold.
		InboxFiles      int `json:"inbox_files"`
		MaterialsPerJob int `json:"materials_per_job"`
		// TranscriptMB and TranscriptMaterials bound a class transcript: its
		// file, and the PDFs it may be paired with.
		TranscriptMB        int `json:"transcript_mb"`
		TranscriptMaterials int `json:"transcript_materials"`
	}{
		GoogleLogin:     s.cfg.Google.configured(),
		DevLogin:        devRoutes != nil,
		Desktop:         s.cfg.Desktop != nil,
		UploadMB:        study.MaxUploadBytes >> 20,
		TextMB:          study.MaxTextBytes >> 20,
		PDFPages:        study.MaxPDFPages,
		InboxFiles:      study.MaxInboxFiles,
		MaterialsPerJob: study.MaxMaterialsPerJob,

		TranscriptMB:        study.MaxTranscriptBytes >> 20,
		TranscriptMaterials: study.MaxTranscriptMaterials,
	}
	for _, p := range s.svc.Providers {
		out.Providers = append(out.Providers, provider{p.Name, p.Label, p.DefaultModel, p.Local})
	}
	writeJSON(w, http.StatusOK, out)
}

// keyView is everything about a stored key that ever leaves the server.
type keyView struct {
	Provider  string `json:"provider"`
	Model     string `json:"model"`
	Last4     string `json:"last4"`
	UpdatedAt int64  `json:"updated_at"`
	// BaseURL is the address of the OpenAI-compatible provider.
	BaseURL string `json:"base_url,omitempty"`
	// CheckedAt is when the provider last answered the key; 0 when never.
	CheckedAt int64 `json:"checked_at"`
	// Problem is why the provider last refused the key; "" when it did not.
	Problem string `json:"problem,omitempty"`
	// Images: the model reads pictures, so a question may carry one.
	Images bool `json:"images"`
}

func (s *Server) viewKey(k store.Key) keyView {
	v := keyView{Provider: k.Provider, Model: k.Model, Last4: k.Last4, UpdatedAt: k.UpdatedAt, BaseURL: k.BaseURL, CheckedAt: k.CheckedAt, Problem: k.Problem}
	for _, p := range s.svc.Providers {
		if p.Name == k.Provider {
			v.Images = p.Images(k.Model)
		}
	}
	return v
}

func (s *Server) listKeys(w http.ResponseWriter, r *http.Request, a account) {
	keys, err := a.us.Keys(r.Context())
	if err != nil {
		fail(w, "list keys", err)
		return
	}
	out := make([]keyView, len(keys))
	for i, k := range keys {
		out[i] = s.viewKey(k)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) putKey(w http.ResponseWriter, r *http.Request, a account) {
	var in struct {
		Key     string `json:"key"`
		Model   string `json:"model"`
		BaseURL string `json:"base_url"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	k, err := s.svc.SaveKey(r.Context(), a.us, r.PathValue("provider"), in.Model, in.Key, in.BaseURL)
	if err != nil {
		fail(w, "save key", err)
		return
	}
	writeJSON(w, http.StatusOK, s.viewKey(k))
}

// listModels asks the provider for the models a key may use: the key in the
// body (about to be saved), or the stored one when the body has none.
func (s *Server) listModels(w http.ResponseWriter, r *http.Request, a account) {
	if ok, wait := s.modelsLimit.allow(strconv.FormatInt(a.user.ID, 10)); !ok {
		tooMany(w, wait)
		return
	}
	var in struct {
		Key     string `json:"key"`
		BaseURL string `json:"base_url"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	list, err := s.svc.ListModels(r.Context(), a.us, r.PathValue("provider"), in.Key, in.BaseURL)
	if err != nil {
		fail(w, "list models", err)
		return
	}
	type model struct {
		ID   string `json:"id"`
		Name string `json:"name,omitempty"`
	}
	out := struct {
		Models      []model `json:"models"`
		Recommended string  `json:"recommended,omitempty"`
	}{Models: make([]model, len(list.Models)), Recommended: list.Recommended}
	for i, m := range list.Models {
		out.Models[i] = model{m.ID, m.Name}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteKey(w http.ResponseWriter, r *http.Request, a account) {
	if err := s.svc.DeleteKey(r.Context(), a.us, r.PathValue("provider")); err != nil {
		fail(w, "delete key", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// courseView is a course as listed. Its semester is term_year and
// term_season (0 and "" for none), set by term_by: "user", "everytime",
// "lms", "syllabus", or "estimate" for the semester it was made in.
type courseView struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	CreatedAt  int64  `json:"created_at"`
	Materials  int    `json:"materials"`
	TermYear   int    `json:"term_year"`
	TermSeason string `json:"term_season"`
	TermBy     string `json:"term_by"`
}

func viewCourse(c store.Course) courseView {
	t, by := study.CourseTerm(c)
	return courseView{c.ID, c.Name, c.CreatedAt, c.Materials, t.Year, string(t.Season), by}
}

// termInput is a semester the student chose: year 0 and season "" for none.
type termInput struct {
	Year   int             `json:"year"`
	Season semester.Season `json:"season"`
}

type materialView struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Size      int64  `json:"size"`
	Pages     int    `json:"pages"`
	TextPages int    `json:"text_pages"`
	Chars     int    `json:"chars"`
	CreatedAt int64  `json:"created_at"`
	// Category is what the student says it is; CourseBy and WeekBy are "user"
	// when they placed it by hand.
	Category string `json:"category"`
	CourseBy string `json:"course_by"`
	WeekBy   string `json:"week_by"`
	// EventID is the course's assignment, exam or project it goes with (0:
	// none); EventBy is "user" when the student said so.
	EventID int64  `json:"event_id"`
	EventBy string `json:"event_by"`
	// PDFState is how an HWP document or a presentation is with its PDF:
	// pending, done (kind "pdf") or failed with PDFReason; "" for the others.
	PDFState  string `json:"pdf_state"`
	PDFReason string `json:"pdf_reason,omitempty"`
}

func viewMaterial(m store.Material) materialView {
	return materialView{m.ID, m.Name, m.Kind, m.Size, m.Pages, m.TextPages, m.Chars, m.CreatedAt, m.Category, m.CourseBy, m.WeekBy, m.EventID, m.EventBy, m.PDFState, m.PDFReason}
}

type jobError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type jobResult struct {
	Title        string          `json:"title"`
	NotesMD      string          `json:"notes_md,omitempty"` // only when one job is read
	Syllabus     *store.Syllabus `json:"syllabus,omitempty"` // only when one job is read
	Model        string          `json:"model"`
	Parts        int             `json:"parts"`
	InputTokens  int             `json:"input_tokens"`
	OutputTokens int             `json:"output_tokens"`
}

type jobView struct {
	ID          int64      `json:"id"`
	Kind        string     `json:"kind"`
	CourseID    int64      `json:"course_id"`
	Provider    string     `json:"provider"`
	MaterialIDs []int64    `json:"material_ids"`
	ImportID    int64      `json:"import_id,omitempty"`
	Status      string     `json:"status"`
	Error       *jobError  `json:"error,omitempty"`
	Result      *jobResult `json:"result,omitempty"`
	CreatedAt   int64      `json:"created_at"`
	StartedAt   int64      `json:"started_at"`
	FinishedAt  int64      `json:"finished_at"`
}

// snapshot runs fn with the user's store and job queue in one transaction, so
// that rows and the jobs writing them are read as of one moment. Read one
// after the other, a job could finish in between: the row read before it
// would be missing what the job wrote last, next to a job that says it is
// over.
func (s *Server) snapshot(ctx context.Context, a account, fn func(us *store.UserStore, jobs *queue.UserQueue) error) error {
	return a.us.Tx(ctx, func(tx tenant.DB) error {
		return fn(a.us.In(tx), s.svc.Queue.ForUser(a.user.ID).In(tx))
	})
}

// viewJob shapes a queue row for the page. notes says whether to include the
// notes themselves, which a list leaves out.
func viewJob(j queue.Job, notes bool) jobView {
	var in study.JobInput
	_ = json.Unmarshal(j.Payload, &in)
	v := jobView{
		ID: j.ID, Kind: j.Kind, CourseID: in.CourseID, Provider: in.Provider, MaterialIDs: in.MaterialIDs, ImportID: in.ImportID,
		Status: string(j.Status), CreatedAt: j.CreatedAt, StartedAt: j.StartedAt, FinishedAt: j.FinishedAt,
	}
	if j.Status == queue.Failed {
		v.Error = &jobError{j.ErrorCode, j.ErrorMessage}
	}
	if j.Status == queue.Done {
		var out study.JobOutput
		_ = json.Unmarshal(j.Result, &out)
		v.Result = &jobResult{Title: out.Title, Model: out.Model, Parts: out.Parts, InputTokens: out.InputTokens, OutputTokens: out.OutputTokens}
		if notes {
			v.Result.NotesMD = out.NotesMD
			v.Result.Syllabus = out.Syllabus
		}
	}
	return v
}

func (s *Server) listCourses(w http.ResponseWriter, r *http.Request, a account) {
	courses, err := a.us.Courses(r.Context())
	if err != nil {
		fail(w, "list courses", err)
		return
	}
	out := make([]courseView, len(courses))
	for i, c := range courses {
		out[i] = viewCourse(c)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createCourse(w http.ResponseWriter, r *http.Request, a account) {
	var in struct {
		Name       string `json:"name"`
		Importance int    `json:"importance"`
		// The semester the student chose; left out, the course is in the
		// semester it is made in until something finds its own.
		Term *termInput `json:"term"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	var term *semester.Term
	if in.Term != nil {
		term = (*semester.Term)(in.Term)
	}
	c, err := s.svc.CreateCourse(r.Context(), a.us, in.Name, in.Importance, term)
	if err != nil {
		fail(w, "create course", err)
		return
	}
	writeJSON(w, http.StatusCreated, viewCourse(c))
}

// setCourseTerm puts a course in the semester the student chose.
func (s *Server) setCourseTerm(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in termInput
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.svc.SetCourseTerm(r.Context(), a.us, id, semester.Term(in)); err != nil {
		fail(w, "set course term", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// getCourse returns a course with its materials and its jobs, which is what
// the course screen shows and polls.
func (s *Server) getCourse(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	c, err := a.us.Course(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such item.")
		return
	}
	if err != nil {
		fail(w, "read course", err)
		return
	}
	materials, err := a.us.Materials(r.Context(), id)
	if err != nil {
		fail(w, "list materials", err)
		return
	}
	jobs, err := s.svc.Queue.ForUser(a.user.ID).List(r.Context(), study.CourseSubject(id), false, 50)
	if err != nil {
		fail(w, "list jobs", err)
		return
	}
	home, err := s.svc.CourseHome(r.Context(), a.us, id)
	if err != nil {
		fail(w, "read course information", err)
		return
	}
	out := struct {
		courseView
		MaterialList []materialView   `json:"material_list"`
		Transcripts  []transcriptView `json:"transcripts"`
		Jobs         []jobView        `json:"jobs"`
		study.CourseHome
	}{courseView: viewCourse(c), CourseHome: home, MaterialList: make([]materialView, len(materials)), Jobs: make([]jobView, len(jobs))}
	err = s.snapshot(r.Context(), a, func(us *store.UserStore, q *queue.UserQueue) error {
		transcripts, err := us.CourseTranscripts(r.Context(), id)
		if err != nil {
			return fmt.Errorf("list transcripts: %w", err)
		}
		if out.Transcripts, err = viewTranscripts(r.Context(), q, transcripts); err != nil {
			return fmt.Errorf("read transcript job: %w", err)
		}
		return nil
	})
	if err != nil {
		fail(w, "read transcripts", err)
		return
	}
	for i, m := range materials {
		out.MaterialList[i] = viewMaterial(m)
	}
	for i, j := range jobs {
		out.Jobs[i] = viewJob(j, false)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteCourse(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.svc.DeleteCourse(r.Context(), a.us, id); err != nil {
		fail(w, "delete course", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// uploadMaterial takes one file as multipart/form-data, field "file". The body
// is streamed to disk and never held in memory whole.
func (s *Server) uploadMaterial(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if ok, wait := s.uploadLimit.allow(strconv.FormatInt(a.user.ID, 10)); !ok {
		tooMany(w, wait)
		return
	}
	// A little above the file limit for the multipart framing; the service
	// enforces the limit itself and words the refusal.
	r.Body = http.MaxBytesReader(w, r.Body, study.MaxUploadBytes+1<<20)
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "multipart/form-data" {
		writeError(w, http.StatusBadRequest, "invalid_request", "Send the file as multipart/form-data.")
		return
	}
	reader, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Send the file as multipart/form-data.")
		return
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" {
		writeError(w, http.StatusBadRequest, "invalid_request", "The form needs one field named file.")
		return
	}
	m, err := s.svc.AddMaterial(r.Context(), a.us, id, part.FileName(), part)
	if err != nil {
		fail(w, "add material", err)
		return
	}
	writeJSON(w, http.StatusCreated, viewMaterial(m))
}

// convertMaterial converts an HWP or PPTX material that was not converted
// to PDF again, and answers with the material as it is then.
func (s *Server) convertMaterial(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	m, err := s.svc.ConvertMaterial(r.Context(), a.us, id)
	if err != nil {
		fail(w, "convert material", err)
		return
	}
	writeJSON(w, http.StatusOK, viewMaterial(m))
}

func (s *Server) deleteMaterial(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.svc.DeleteMaterial(r.Context(), a.us, id); err != nil {
		fail(w, "delete material", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) startJob(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Kind        string  `json:"kind"`
		Provider    string  `json:"provider"`
		MaterialIDs []int64 `json:"material_ids"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	job, err := s.svc.StartJob(r.Context(), a.us, id, in.Kind, in.Provider, in.MaterialIDs)
	if err != nil {
		fail(w, "start job", err)
		return
	}
	writeJSON(w, http.StatusCreated, viewJob(job, false))
}

func (s *Server) getJob(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	job, err := s.svc.Queue.ForUser(a.user.ID).Get(r.Context(), id)
	if errors.Is(err, queue.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such item.")
		return
	}
	if err != nil {
		fail(w, "read job", err)
		return
	}
	writeJSON(w, http.StatusOK, viewJob(job, true))
}

func (s *Server) cancelJob(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	err := s.svc.Queue.ForUser(a.user.ID).Cancel(r.Context(), id)
	if errors.Is(err, queue.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such item.")
		return
	}
	if err != nil {
		fail(w, "cancel job", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type tokenView struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Last4      string `json:"last4"`
	CreatedAt  int64  `json:"created_at"`
	LastUsedAt int64  `json:"last_used_at"`
	// Token is set once, in the answer to the request that created it.
	Token string `json:"token,omitempty"`
}

func (s *Server) listTokens(w http.ResponseWriter, r *http.Request, a account) {
	tokens, err := a.us.Tokens(r.Context())
	if err != nil {
		fail(w, "list tokens", err)
		return
	}
	out := make([]tokenView, len(tokens))
	for i, t := range tokens {
		out[i] = tokenView{ID: t.ID, Name: t.Name, Last4: t.Last4, CreatedAt: t.CreatedAt, LastUsedAt: t.LastUsedAt}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request, a account) {
	var in struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	t, secret, err := s.svc.CreateToken(r.Context(), a.us, in.Name)
	if err != nil {
		fail(w, "create token", err)
		return
	}
	writeJSON(w, http.StatusCreated, tokenView{ID: t.ID, Name: t.Name, Last4: t.Last4, CreatedAt: t.CreatedAt, Token: secret})
}

func (s *Server) deleteToken(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.svc.DeleteToken(r.Context(), a.us, id); err != nil {
		fail(w, "delete token", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// widgetRecent lists the newest finished results of the token's owner. It is
// the only endpoint a token opens, it only reads, and it returns titles, not
// notes. See docs/widget-api.md.
func (s *Server) widgetRecent(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") || !strings.HasPrefix(token, store.TokenPrefix) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeError(w, http.StatusUnauthorized, "token_required", "A widget token is required.")
		return
	}
	user, err := s.svc.Store.TokenOwner(r.Context(), token)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !s.cfg.Allowed.Permits(user.Email)) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeError(w, http.StatusUnauthorized, "token_required", "A widget token is required.")
		return
	}
	if err != nil {
		fail(w, "read token", err)
		return
	}
	limit := 5
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 20 {
			writeError(w, http.StatusBadRequest, "invalid_request", "limit must be between 1 and 20.")
			return
		}
		limit = n
	}
	us := s.svc.Store.ForUser(user.ID)
	// Room for sorting jobs among the last results, which are left out below.
	jobs, err := s.svc.Queue.ForUser(user.ID).List(r.Context(), "", true, limit+20)
	if err != nil {
		fail(w, "list results", err)
		return
	}
	// Sorting uploads is no result to show, nor is reading a past exam's
	// questions: its result is on the course's exam page, not a job's.
	jobs = slices.DeleteFunc(jobs, func(j queue.Job) bool { return j.Kind == study.InboxSort.Name || j.Kind == study.PastExam.Name })
	jobs = jobs[:min(len(jobs), limit)]
	courses, err := us.Courses(r.Context())
	if err != nil {
		fail(w, "list courses", err)
		return
	}
	names := map[int64]string{}
	for _, c := range courses {
		names[c.ID] = c.Name
	}
	type result struct {
		ID         int64  `json:"id"`
		Kind       string `json:"kind"`
		Course     string `json:"course"`
		Title      string `json:"title"`
		FinishedAt int64  `json:"finished_at"`
		URL        string `json:"url"`
	}
	out := struct {
		Results []result `json:"results"`
	}{Results: make([]result, len(jobs))}
	for i, j := range jobs {
		v := viewJob(j, false)
		out.Results[i] = result{
			ID: j.ID, Kind: j.Kind, Course: names[v.CourseID], Title: v.Result.Title, FinishedAt: j.FinishedAt,
			URL: s.origin + "/#/jobs/" + strconv.FormatInt(j.ID, 10),
		}
	}
	writeJSON(w, http.StatusOK, out)
}
