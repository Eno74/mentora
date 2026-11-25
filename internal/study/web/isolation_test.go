package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Two accounts on one server. Alice owns a course with a material, a finished
// job, a key and a widget token. Bob owns a course of his own and knows (or
// guesses) every one of Alice's IDs. Each test checks one kind of thing from
// Bob's side, and then that Alice's data is exactly as she left it.

type world struct {
	e          *env
	alice, bob *client

	aliceCourse, aliceMaterial, aliceJob, aliceToken int64
	aliceTokenSecret                                 string
	bobCourse, bobMaterial                           int64
}

const aliceText = "Alice's private lecture notes.\nThe exam covers chapters four to six only.\n"

func newWorld(t *testing.T) *world {
	t.Helper()
	e := newEnv(t)
	w := &world{e: e, alice: e.signIn("alice@example.com"), bob: e.signIn("bob@example.com")}

	w.aliceCourse = w.alice.course("Alice: Operating Systems")
	w.aliceMaterial = w.alice.material(w.aliceCourse, "alice-week1.txt", aliceText)
	w.alice.key("deepseek", testKey("alice"))
	w.aliceJob = w.alice.job(w.aliceCourse, "deepseek", w.aliceMaterial)
	if job := w.alice.await(w.aliceJob); job.Status != "done" {
		t.Fatalf("alice's job: %+v", job)
	}
	token := expect[tokenView](t, w.alice.do(http.MethodPost, "/api/tokens", map[string]string{"name": "dashboard"}), http.StatusCreated)
	w.aliceToken, w.aliceTokenSecret = token.ID, token.Token

	w.bobCourse = w.bob.course("Bob: Databases")
	w.bobMaterial = w.bob.material(w.bobCourse, "bob-week1.txt", lecture)
	return w
}

// aliceUnchanged fails the test if anything Bob did altered what Alice has.
func (w *world) aliceUnchanged(t *testing.T) {
	t.Helper()
	type course struct {
		courseView
		MaterialList []materialView `json:"material_list"`
		Jobs         []jobView      `json:"jobs"`
	}
	c := expect[course](t, w.alice.do(http.MethodGet, fmt.Sprintf("/api/courses/%d", w.aliceCourse), nil), http.StatusOK)
	if c.Name != "Alice: Operating Systems" || len(c.MaterialList) != 1 || c.MaterialList[0].ID != w.aliceMaterial || len(c.Jobs) != 1 || c.Jobs[0].Status != "done" {
		t.Errorf("alice's course changed: %+v", c)
	}
	keys := expect[[]keyView](t, w.alice.do(http.MethodGet, "/api/keys", nil), http.StatusOK)
	aliceKey := testKey("alice")
	if len(keys) != 1 || keys[0].Provider != "deepseek" || keys[0].Last4 != aliceKey[len(aliceKey)-4:] {
		t.Errorf("alice's keys changed: %+v", keys)
	}
	tokens := expect[[]tokenView](t, w.alice.do(http.MethodGet, "/api/tokens", nil), http.StatusOK)
	if len(tokens) != 1 || tokens[0].ID != w.aliceToken {
		t.Errorf("alice's tokens changed: %+v", tokens)
	}
}

func widget(e *env, token string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/widget/recent", nil)
	req.RemoteAddr = "203.0.113.9:40000"
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

func TestIsolationCourses(t *testing.T) {
	w := newWorld(t)
	courses := expect[[]courseView](t, w.bob.do(http.MethodGet, "/api/courses", nil), http.StatusOK)
	if len(courses) != 1 || courses[0].ID != w.bobCourse {
		t.Errorf("bob lists courses %+v", courses)
	}
	path := fmt.Sprintf("/api/courses/%d", w.aliceCourse)
	refused(t, "read alice's course", w.bob.do(http.MethodGet, path, nil), http.StatusNotFound, "not_found")
	refused(t, "delete alice's course", w.bob.do(http.MethodDelete, path, nil), http.StatusNotFound, "not_found")
	w.aliceUnchanged(t)
}

func TestIsolationMaterials(t *testing.T) {
	w := newWorld(t)
	stored := func() int {
		entries, err := os.ReadDir(filepath.Join(w.e.dataDir, "materials"))
		if err != nil {
			t.Fatal(err)
		}
		return len(entries)
	}
	before := stored()
	refused(t, "upload into alice's course", w.bob.upload(w.aliceCourse, "planted.txt", []byte(lecture)), http.StatusNotFound, "not_found")
	if stored() != before {
		t.Errorf("an upload into another user's course left a file on disk")
	}
	refused(t, "delete alice's material", w.bob.do(http.MethodDelete, fmt.Sprintf("/api/materials/%d", w.aliceMaterial), nil), http.StatusNotFound, "not_found")
	if stored() != before {
		t.Errorf("a refused delete removed a stored file")
	}
	w.aliceUnchanged(t)
}

func TestIsolationJobs(t *testing.T) {
	w := newWorld(t)
	w.bob.key("deepseek", testKey("bob"))
	start := func(courseID int64, ids ...int64) *httptest.ResponseRecorder {
		return w.bob.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/jobs", courseID), map[string]any{"kind": "summary", "provider": "deepseek", "material_ids": ids})
	}
	refused(t, "run a job on alice's course", start(w.aliceCourse, w.aliceMaterial), http.StatusNotFound, "not_found")
	// His own course, her material: the selection is checked against the course.
	refused(t, "run a job over alice's material", start(w.bobCourse, w.aliceMaterial), http.StatusNotFound, "not_found")
	refused(t, "mix alice's material into his own", start(w.bobCourse, w.bobMaterial, w.aliceMaterial), http.StatusNotFound, "not_found")

	path := fmt.Sprintf("/api/jobs/%d", w.aliceJob)
	refused(t, "read alice's job", w.bob.do(http.MethodGet, path, nil), http.StatusNotFound, "not_found")
	refused(t, "cancel alice's job", w.bob.do(http.MethodPost, path+"/cancel", nil), http.StatusNotFound, "not_found")

	// What Bob can run reads only what Bob selected.
	job := w.bob.await(w.bob.job(w.bobCourse, "deepseek", w.bobMaterial))
	if job.Status != "done" || strings.Contains(job.Result.NotesMD, "Alice") {
		t.Errorf("bob's job: %+v", job)
	}
	w.aliceUnchanged(t)
}

func TestIsolationKeys(t *testing.T) {
	w := newWorld(t)
	if keys := expect[[]keyView](t, w.bob.do(http.MethodGet, "/api/keys", nil), http.StatusOK); len(keys) != 0 {
		t.Errorf("bob lists keys %+v", keys)
	}
	// A key is addressed by provider, so "alice's deepseek key" has no address
	// Bob could use: the same path is his own, empty, slot.
	refused(t, "delete a key bob does not have", w.bob.do(http.MethodDelete, "/api/keys/deepseek", nil), http.StatusNotFound, "not_found")
	refused(t, "run on a key bob does not have", w.bob.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/jobs", w.bobCourse),
		map[string]any{"kind": "summary", "provider": "deepseek", "material_ids": []int64{w.bobMaterial}}), http.StatusConflict, "key_missing")
	// Saving his own key for the same provider must not touch hers.
	w.bob.key("deepseek", testKey("bob"))
	w.bob.do(http.MethodDelete, "/api/keys/deepseek", nil)
	w.aliceUnchanged(t)
	// And her key still works for her.
	if job := w.alice.await(w.alice.job(w.aliceCourse, "deepseek", w.aliceMaterial)); job.Status != "done" {
		t.Errorf("alice's key no longer runs her job: %+v", job)
	}
}

func TestIsolationWidgetTokens(t *testing.T) {
	w := newWorld(t)
	if tokens := expect[[]tokenView](t, w.bob.do(http.MethodGet, "/api/tokens", nil), http.StatusOK); len(tokens) != 0 {
		t.Errorf("bob lists tokens %+v", tokens)
	}
	refused(t, "revoke alice's token", w.bob.do(http.MethodDelete, fmt.Sprintf("/api/tokens/%d", w.aliceToken), nil), http.StatusNotFound, "not_found")

	type results struct {
		Results []struct {
			ID     int64  `json:"id"`
			Course string `json:"course"`
			Title  string `json:"title"`
			URL    string `json:"url"`
		} `json:"results"`
	}
	read := func(token string) (int, results) {
		rec := newRecorder(w.e, widget(w.e, token))
		var out results
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	// A token shows its owner's results and no one else's.
	bobToken := expect[tokenView](t, w.bob.do(http.MethodPost, "/api/tokens", map[string]string{"name": "mine"}), http.StatusCreated).Token
	if code, out := read(bobToken); code != http.StatusOK || len(out.Results) != 0 {
		t.Errorf("bob's token: %d %+v", code, out)
	}
	code, out := read(w.aliceTokenSecret)
	if code != http.StatusOK || len(out.Results) != 1 || out.Results[0].ID != w.aliceJob || out.Results[0].Course != "Alice: Operating Systems" ||
		out.Results[0].URL != fmt.Sprintf("%s/#/jobs/%d", testOrigin, w.aliceJob) {
		t.Errorf("alice's token: %d %+v", code, out)
	}
	// A token opens nothing but the widget endpoint.
	for _, path := range []string{"/api/courses", "/api/keys", "/api/auth/me", fmt.Sprintf("/api/jobs/%d", w.aliceJob)} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+w.aliceTokenSecret)
		if rec := newRecorder(w.e, req); rec.Code != http.StatusUnauthorized {
			t.Errorf("a widget token opened %s: %d", path, rec.Code)
		}
	}
	// Revoked means dead at once.
	expect[struct{}](t, w.alice.do(http.MethodDelete, fmt.Sprintf("/api/tokens/%d", w.aliceToken), nil), http.StatusNoContent)
	if code, _ := read(w.aliceTokenSecret); code != http.StatusUnauthorized {
		t.Errorf("a revoked token still answers: %d", code)
	}
	for _, bad := range []string{"", "study_", "study_guess", strings.Replace(bobToken, "study_", "", 1)} {
		if code, _ := read(bad); code != http.StatusUnauthorized {
			t.Errorf("token %q: %d", bad, code)
		}
	}
}

// IDs are small integers, so Bob can simply try them all. Every ID that is not
// his own must look exactly like one that does not exist.
func TestIsolationGuessingIDs(t *testing.T) {
	w := newWorld(t)
	w.bob.key("deepseek", testKey("bob"))
	bobJob := w.bob.job(w.bobCourse, "deepseek", w.bobMaterial)
	w.bob.await(bobJob)
	own := map[string]bool{
		fmt.Sprintf("GET /api/courses/%d", w.bobCourse): true,
		fmt.Sprintf("GET /api/jobs/%d", bobJob):         true,
	}
	leaks := []string{"Alice", "alice", "chapters four"}
	for id := int64(0); id <= 30; id++ {
		for _, probe := range []struct {
			method, path string
			body         any
		}{
			{http.MethodGet, fmt.Sprintf("/api/courses/%d", id), nil},
			{http.MethodGet, fmt.Sprintf("/api/jobs/%d", id), nil},
			{http.MethodPost, fmt.Sprintf("/api/courses/%d/jobs", w.bobCourse), map[string]any{"kind": "summary", "provider": "deepseek", "material_ids": []int64{id}}},
		} {
			rec := w.bob.do(probe.method, probe.path, probe.body)
			body := rec.Body.String()
			for _, leak := range leaks {
				if strings.Contains(body, leak) {
					t.Errorf("%s %s (id %d) shows alice's data: %s", probe.method, probe.path, id, body)
				}
			}
			switch {
			case probe.method == http.MethodPost && rec.Code == http.StatusCreated:
				// Selecting his own material started a job of his own.
				if id != w.bobMaterial {
					t.Errorf("a job started over material %d, which is not bob's", id)
				}
				started := expect[jobView](t, rec, http.StatusCreated)
				own[fmt.Sprintf("GET /api/jobs/%d", started.ID)] = true
				w.bob.await(started.ID)
			case probe.method == http.MethodPost && rec.Code != http.StatusNotFound && rec.Code != http.StatusBadRequest:
				t.Errorf("%s %s with material %d: %d", probe.method, probe.path, id, rec.Code)
			case probe.method == http.MethodGet && !own[probe.method+" "+probe.path] && rec.Code != http.StatusNotFound:
				t.Errorf("%s %s: %d, want 404", probe.method, probe.path, rec.Code)
			}
		}
	}
	// Not-a-number and out-of-range IDs get the same answer.
	for _, id := range []string{"abc", "-1", "1e3", "99999999999999999999", "1%20OR%201=1"} {
		if rec := w.bob.do(http.MethodGet, "/api/courses/"+id, nil); rec.Code != http.StatusNotFound {
			t.Errorf("course id %q: %d", id, rec.Code)
		}
	}
	w.aliceUnchanged(t)
}

// Without a session nothing user-owned is readable or writable at all.
func TestIsolationSignedOut(t *testing.T) {
	w := newWorld(t)
	anonymous := &client{e: w.e}
	for _, probe := range []struct{ method, path string }{
		{http.MethodGet, "/api/courses"},
		{http.MethodGet, fmt.Sprintf("/api/courses/%d", w.aliceCourse)},
		{http.MethodPost, "/api/courses"},
		{http.MethodDelete, fmt.Sprintf("/api/courses/%d", w.aliceCourse)},
		{http.MethodPost, fmt.Sprintf("/api/courses/%d/materials", w.aliceCourse)},
		{http.MethodDelete, fmt.Sprintf("/api/materials/%d", w.aliceMaterial)},
		{http.MethodPost, fmt.Sprintf("/api/courses/%d/jobs", w.aliceCourse)},
		{http.MethodGet, fmt.Sprintf("/api/jobs/%d", w.aliceJob)},
		{http.MethodPost, fmt.Sprintf("/api/jobs/%d/cancel", w.aliceJob)},
		{http.MethodGet, "/api/keys"},
		{http.MethodPut, "/api/keys/deepseek"},
		{http.MethodDelete, "/api/keys/deepseek"},
		{http.MethodGet, "/api/tokens"},
		{http.MethodPost, "/api/tokens"},
		{http.MethodDelete, fmt.Sprintf("/api/tokens/%d", w.aliceToken)},
		{http.MethodGet, "/api/auth/me"},
	} {
		refused(t, probe.method+" "+probe.path, anonymous.do(probe.method, probe.path, nil), http.StatusUnauthorized, "login_required")
	}
	w.aliceUnchanged(t)
}
