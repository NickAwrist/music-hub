// Package cover stores content-addressed playlist and song cover images on disk.
package cover

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	_ "image/jpeg" // the kinds of image a cover can be
	_ "image/png"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sync"

	"github.com/NickAwrist/music-hub/internal/fault"
)

const (
	// Path is the HTTP prefix for serving stored covers.
	Path = "/covers/"

	maxBytes = 2 << 20
	maxSide  = 3000
)

var (
	extensions = map[string]string{"jpeg": ".jpg", "png": ".png"}
	names      = regexp.MustCompile(`^[0-9a-f]{64}\.(jpg|png)$`)
)

// Uses lists cover filenames currently referenced in the database.
type Uses interface {
	CoversInUse(ctx context.Context) ([]string, error)
}

// Store manages a directory of content-addressed cover images. Keep no other files
// in it: Sweep deletes every file that Uses does not list.
type Store struct {
	dir  string
	uses Uses
	// Serializes writes and sweeps so newly saved covers are not deleted before use() commits.
	mu sync.Mutex
}

func NewStore(dir string, uses Uses) (*Store, error) {
	return &Store{dir: dir, uses: uses}, os.MkdirAll(dir, 0o700)
}

// Name validates raw as a JPEG or PNG within size limits and returns its SHA-256 filename.
func Name(raw []byte) (string, error) {
	refuse := func(cause error, why string) (string, error) {
		return "", fault.Wrap(fault.InvalidRequest, "cover.check", cause, "%s", why)
	}
	if len(raw) > maxBytes {
		return refuse(nil, "A cover can be 2 MB at most.")
	}
	size, kind, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || extensions[kind] == "" { // Reject other formats registered by third-party imports.
		return refuse(err, "A cover has to be a JPEG or PNG image.")
	}
	if size.Width > maxSide || size.Height > maxSide {
		return refuse(nil, "A cover can be 3000 pixels wide and high at most.")
	}
	if _, _, err := image.Decode(bytes.NewReader(raw)); err != nil {
		return refuse(err, "That image is damaged.")
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]) + extensions[kind], nil
}

// Keep validates and stores raw atomically, then invokes use under lock before any Sweep can run.
// If use fails, a newly created file is removed.
func (s *Store) Keep(raw []byte, use func(name string) error) error {
	name, err := Name(raw)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(s.dir, name)
	if _, err := os.Stat(path); err == nil {
		return use(name)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := s.write(path, raw); err != nil {
		return err
	}
	if err := use(name); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

// write creates a temp file, fsyncs it, renames it into place, and fsyncs the directory.
func (s *Store) write(path string, raw []byte) error {
	f, err := os.CreateTemp(s.dir, "new-*")
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		return errors.Join(err, os.Remove(f.Name()))
	}
	dir, err := os.Open(s.dir)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

// Sweep deletes unreferenced cover files.
func (s *Store) Sweep(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	used, err := s.uses.CoversInUse(ctx)
	if err != nil {
		return err
	}
	keep := make(map[string]bool, len(used))
	for _, name := range used {
		keep[name] = true
	}
	files, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	var failed []error
	for _, f := range files {
		if f.Type().IsRegular() && !keep[f.Name()] {
			failed = append(failed, os.Remove(filepath.Join(s.dir, f.Name())))
		}
	}
	return errors.Join(failed...)
}

// Open opens the cover file named by name, or returns fault.NotFound.
func (s *Store) Open(name string) (*os.File, error) {
	missing := fault.New(fault.NotFound, "cover.open", "There is no such cover.")
	if !names.MatchString(name) {
		return nil, missing
	}
	f, err := os.Open(filepath.Join(s.dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, missing
	}
	return f, err
}
