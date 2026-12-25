package rpc

import (
	"net/http"

	"connectrpc.com/connect"

	"github.com/NickAwrist/music-hub/internal/door"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/wire"
)

// catchRefusals normalizes HTTP errors written by Connect or net/http outside handlers.
func catchRefusals(next http.Handler) http.Handler {
	return door.Refusals{
		MaxBytes: maxRequestBytes,
		// Pass through 404 on Connect POSTs so newer clients observe CodeUnimplemented
		// for procedures absent on older servers and hide unsupported features.
		Keep: func(r *http.Request, status int, _ http.Header) bool {
			return status == http.StatusNotFound && r.Method == http.MethodPost && connect.NewErrorWriter().IsSupported(r)
		},
		Write: func(w http.ResponseWriter, r *http.Request, _ int, f *fault.Error) { writeError(w, r, wire.Error(f)) },
	}.Catch(next)
}

// writeError sends an error that answer returned to a request outside Connect.
func writeError(w http.ResponseWriter, r *http.Request, err error) {
	if err := connect.NewErrorWriter().Write(w, r, err); err != nil {
		fault.Handle(r.URL.Path, err)
	}
}
