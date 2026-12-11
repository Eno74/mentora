package gdrive

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// FolderType is the MIME type Drive gives folders.
const FolderType = "application/vnd.google-apps.folder"

// File is the part of a Drive file the app reads and writes.
type File struct {
	ID            string            `json:"id,omitempty"`
	Name          string            `json:"name,omitempty"`
	MimeType      string            `json:"mimeType,omitempty"`
	Parents       []string          `json:"parents,omitempty"`
	AppProperties map[string]string `json:"appProperties,omitempty"`
	MD5           string            `json:"md5Checksum,omitempty"`
	ModifiedTime  string            `json:"modifiedTime,omitempty"`
	Trashed       bool              `json:"trashed,omitempty"`
}

const fileFields = "id,name,mimeType,parents,appProperties,md5Checksum,modifiedTime,trashed"

// Drive calls the Drive v3 API with access tokens from Token.
type Drive struct {
	HTTP   *http.Client
	API    string // https://www.googleapis.com/drive/v3
	Upload string // https://www.googleapis.com/upload/drive/v3
	Token  func(ctx context.Context) (string, error)
}

// NewDrive returns a client of Google's Drive API.
func NewDrive(token func(ctx context.Context) (string, error)) *Drive {
	return &Drive{
		// Long enough for the largest upload on a slow link; each call still
		// ends with the sync's context.
		HTTP:   &http.Client{Timeout: 30 * time.Minute},
		API:    "https://www.googleapis.com/drive/v3",
		Upload: "https://www.googleapis.com/upload/drive/v3",
		Token:  token,
	}
}

// APIError is a call Drive refused. Status 401 means the access token is no
// longer good; 404 that the file is gone or was never the app's.
type APIError struct {
	Status int
	Reason string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("gdrive: drive answered %d %s", e.Status, e.Reason)
}

// Quote makes s a string literal of the Drive query language.
func Quote(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

// send adds the access token, sends req and returns the answer when its status
// is one of ok. Any other answer becomes an *APIError.
func (d *Drive) send(req *http.Request, ok ...int) (*http.Response, error) {
	token, err := d.Token(req.Context())
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := d.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gdrive: %s request: %w", req.Method, err)
	}
	for _, status := range ok {
		if resp.StatusCode == status {
			return resp, nil
		}
	}
	defer resp.Body.Close()
	var body struct {
		Error struct {
			Errors []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
			Status string `json:"status"`
		} `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body)
	reason := body.Error.Status
	if len(body.Error.Errors) > 0 {
		reason = body.Error.Errors[0].Reason
	}
	return nil, &APIError{Status: resp.StatusCode, Reason: reason}
}

func (d *Drive) call(ctx context.Context, method, target string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	}
	resp, err := d.send(req, http.StatusOK, http.StatusNoContent)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out)
}

// List returns every file matching the query q, across pages.
func (d *Drive) List(ctx context.Context, q string) ([]File, error) {
	var files []File
	page := ""
	for {
		params := url.Values{"q": {q}, "spaces": {"drive"}, "pageSize": {"1000"}, "fields": {"nextPageToken,files(" + fileFields + ")"}}
		if page != "" {
			params.Set("pageToken", page)
		}
		var out struct {
			Files         []File `json:"files"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := d.call(ctx, http.MethodGet, d.API+"/files?"+params.Encode(), nil, &out); err != nil {
			return nil, err
		}
		files = append(files, out.Files...)
		if out.NextPageToken == "" {
			return files, nil
		}
		page = out.NextPageToken
	}
}

// Get returns one file's metadata.
func (d *Drive) Get(ctx context.Context, id string) (File, error) {
	var f File
	err := d.call(ctx, http.MethodGet, d.API+"/files/"+url.PathEscape(id)+"?fields="+fileFields, nil, &f)
	return f, err
}

// CreateFolder makes a folder in parent, or at the top of My Drive when
// parent is empty.
func (d *Drive) CreateFolder(ctx context.Context, name, parent string) (File, error) {
	meta := File{Name: name, MimeType: FolderType}
	if parent != "" {
		meta.Parents = []string{parent}
	}
	var f File
	err := d.call(ctx, http.MethodPost, d.API+"/files?fields="+fileFields, meta, &f)
	return f, err
}

// Create uploads a new file of size bytes read from r. meta names it and its
// parent folder.
func (d *Drive) Create(ctx context.Context, meta File, r io.Reader, size int64) (File, error) {
	return d.upload(ctx, http.MethodPost, d.Upload+"/files?uploadType=resumable&fields="+fileFields, meta, r, size)
}

// Update replaces the content of file id and sets what meta sets (name,
// properties; not the parents).
func (d *Drive) Update(ctx context.Context, id string, meta File, r io.Reader, size int64) (File, error) {
	return d.upload(ctx, http.MethodPatch, d.Upload+"/files/"+url.PathEscape(id)+"?uploadType=resumable&fields="+fileFields, meta, r, size)
}

// upload is a resumable upload sent in one piece: the first request carries
// the metadata and returns the session's address, the second the content.
func (d *Drive) upload(ctx context.Context, method, target string, meta File, r io.Reader, size int64) (File, error) {
	data, err := json.Marshal(meta)
	if err != nil {
		return File{}, err
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(data))
	if err != nil {
		return File{}, err
	}
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	req.Header.Set("X-Upload-Content-Type", "application/octet-stream")
	req.Header.Set("X-Upload-Content-Length", strconv.FormatInt(size, 10))
	resp, err := d.send(req, http.StatusOK)
	if err != nil {
		return File{}, err
	}
	resp.Body.Close()
	session := resp.Header.Get("Location")
	if !strings.HasPrefix(session, d.Upload+"/") {
		return File{}, fmt.Errorf("gdrive: upload session at an unexpected address")
	}
	req, err = http.NewRequestWithContext(ctx, http.MethodPut, session, r)
	if err != nil {
		return File{}, err
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err = d.send(req, http.StatusOK, http.StatusCreated)
	if err != nil {
		return File{}, err
	}
	defer resp.Body.Close()
	var f File
	return f, json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&f)
}

// Download writes the content of file id to w. A file larger than limit is
// an error.
func (d *Drive) Download(ctx context.Context, id string, w io.Writer, limit int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.API+"/files/"+url.PathEscape(id)+"?alt=media", nil)
	if err != nil {
		return err
	}
	resp, err := d.send(req, http.StatusOK)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	n, err := io.Copy(w, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return fmt.Errorf("gdrive: download: %w", err)
	}
	if n > limit {
		return fmt.Errorf("gdrive: download larger than %d bytes", limit)
	}
	return nil
}

// Copy copies file id; meta names the copy and its folder.
func (d *Drive) Copy(ctx context.Context, id string, meta File) (File, error) {
	var f File
	err := d.call(ctx, http.MethodPost, d.API+"/files/"+url.PathEscape(id)+"/copy?fields="+fileFields, meta, &f)
	return f, err
}

// Trash moves file id to the Drive trash, where the user can still restore it
// for 30 days.
func (d *Drive) Trash(ctx context.Context, id string) error {
	return d.call(ctx, http.MethodPatch, d.API+"/files/"+url.PathEscape(id)+"?fields=id", map[string]bool{"trashed": true}, nil)
}
