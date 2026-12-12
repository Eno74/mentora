package study

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"log"
	"os"
	"strings"
)

// Files keeps the uploaded originals in one directory outside the web root.
// A stored file's name is 128 random bits: it says nothing about the upload
// and cannot be guessed. Nothing serves this directory over HTTP.
type Files struct{ root *os.Root }

const tempPrefix = "tmp-"

// OpenFiles opens (and creates) the directory and clears uploads a previous
// process left half-written.
func OpenFiles(dir string) (*Files, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// os.Root keeps every later operation inside dir, whatever the name.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		root.Close()
		return nil, err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), tempPrefix) {
			_ = root.Remove(e.Name())
		}
	}
	return &Files{root: root}, nil
}

func randomName() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("study: secure random source unavailable")
	}
	return hex.EncodeToString(b[:])
}

// errUpload means the upload could not be written out completely.
var errUpload = errors.New("study: upload interrupted")

// receive writes an upload to a temporary file and returns its name, its size
// and the hex SHA-256 of what was written. It reads at most limit+1 bytes, so
// a caller can tell "too large" from "fits" without storing more than that.
func (f *Files) receive(upload io.Reader, limit int64) (string, int64, string, error) {
	name := tempPrefix + randomName()
	file, err := f.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", 0, "", err
	}
	sum := sha256.New()
	size, err := io.Copy(io.MultiWriter(file, sum), io.LimitReader(upload, limit+1))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		f.remove(name)
		log.Printf("study: receive upload: %v", err)
		return "", 0, "", errUpload
	}
	return name, size, hex.EncodeToString(sum.Sum(nil)), nil
}

// keep gives a finished upload its permanent name.
func (f *Files) keep(temp string) (string, error) {
	name := randomName()
	return name, f.root.Rename(temp, name)
}

// read returns a stored file whole; one larger than limit is an error.
func (f *Files) read(name string, limit int64) ([]byte, error) {
	file, err := f.root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = errors.New("study: stored file larger than expected")
	}
	return data, err
}

// Close releases the directory. Windows cannot remove a directory that is
// still open.
func (f *Files) Close() error { return f.root.Close() }

// remove deletes stored files. A failure leaves an orphan on disk and is
// logged; the database row is already gone and the user's request succeeded.
func (f *Files) remove(names ...string) {
	for _, name := range names {
		if err := f.root.Remove(name); err != nil {
			log.Printf("study: remove stored file: %v", err)
		}
	}
}
