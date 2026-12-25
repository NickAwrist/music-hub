package rpc

import (
	"net/http"
	"time"

	"github.com/NickAwrist/music-hub/internal/cover"
)

type coverServer struct {
	covers *cover.Store
	keys   guard
}

func (s coverServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	err := answer(r.Context(), cover.Path, func() error { return s.serve(w, r) })
	if err != nil {
		writeError(w, r, err)
	}
}

func (s coverServer) serve(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.keys.admit(r.Context(), cover.Path, r.Header); err != nil {
		return err
	}
	name := r.PathValue("name")
	f, err := s.covers.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	// Filenames are content-addressed SHA-256 digests, so responses are immutable.
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("ETag", `"`+name+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, name, time.Time{}, f)
	return nil
}
