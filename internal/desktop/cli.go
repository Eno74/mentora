package desktop

import (
	"errors"
	"log"
	"net/http"

	"harness/internal/desktop/localcli"
)

// CLIs shows the settings screen the AI CLIs on this computer and opens
// their own sign-in. It never touches a CLI's credentials: whether one is
// signed in is the CLI's own answer.
type CLIs struct {
	Runner *localcli.Runner
}

// Routes are the app's endpoints for web.Desktop.Routes.
func (c *CLIs) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/desktop/cli":               c.status,
		"POST /api/desktop/cli/{name}/login": c.login,
	}
}

func (c *CLIs) status(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, c.Runner.Statuses(r.Context()))
}

func (c *CLIs) login(w http.ResponseWriter, r *http.Request) {
	err := c.Runner.OpenLogin(r.PathValue("name"))
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, struct {
			Opened bool `json:"opened"`
		}{true})
	case errors.Is(err, localcli.ErrNoWindow):
		writeJSON(w, http.StatusOK, struct {
			Opened bool `json:"opened"`
		}{false})
	case errors.Is(err, localcli.ErrUnknown):
		writeError(w, http.StatusNotFound, "not_found", "No such CLI.")
	case localcli.IsMissing(err):
		writeError(w, http.StatusConflict, "cli_missing", "The CLI is not installed on this computer.")
	default:
		log.Printf("desktop: open the sign-in window of %s: %v", r.PathValue("name"), err)
		writeError(w, http.StatusInternalServerError, "internal", "The sign-in window could not be opened.")
	}
}
