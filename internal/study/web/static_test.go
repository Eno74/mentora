package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// The icons and the app manifest are served with their own types: the
// responses carry nosniff, so a browser would not guess them.
func TestAppIconsAndManifestHaveTheirTypes(t *testing.T) {
	e := newEnv(t)
	for name, want := range map[string]string{
		"favicon.svg":          "image/svg+xml",
		"favicon-32.png":       "image/png",
		"apple-touch-icon.png": "image/png",
		"manifest.webmanifest": "application/manifest+json",
	} {
		if err := os.WriteFile(filepath.Join(e.webDir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		rec := newRecorder(e, httptest.NewRequest(http.MethodGet, "/"+name, nil))
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != want {
			t.Errorf("%s: %d %q, want %q", name, rec.Code, rec.Header().Get("Content-Type"), want)
		}
	}
}
