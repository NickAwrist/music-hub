// Package door shares request error handling and HTTP refusal normalization between rpc and connector.
package door

import (
	"context"
	"errors"
	"net/http"

	"github.com/NickAwrist/music-hub/internal/fault"
)

type replyKey struct{}

// Answer executes call, recovers panics, and logs any error through fault.Handle.
func Answer(ctx context.Context, op string, call func() error) (f *fault.Error) {
	if p, ok := ctx.Value(replyKey{}).(*reply); ok {
		p.entered = true
		defer func() { p.answered = f != nil }()
	}
	defer func() {
		if p := recover(); p != nil {
			if p == http.ErrAbortHandler {
				panic(p) // Preserve net/http's connection abort sentinel.
			}
			f = fault.Handle(op, fault.Recovered(op, p))
		}
	}()
	err := call()
	if err == nil {
		return nil
	}
	var known *fault.Error
	if !errors.As(err, &known) && ctx.Err() != nil && !errors.Is(err, ctx.Err()) {
		err = errors.Join(ctx.Err(), err) // Preserve context cancellation when a downstream call fails because ctx ended.
	}
	return fault.Handle(op, err)
}

// Refusals intercepts HTTP 4xx/5xx responses written outside Answer so they are logged and formatted consistently.
type Refusals struct {
	MaxBytes int64
	// Keep reports whether to pass the original response body through unchanged (still logging it).
	Keep  func(r *http.Request, status int, header http.Header) bool
	Write func(w http.ResponseWriter, r *http.Request, status int, f *fault.Error)
}

// reply intercepts non-Answer error statuses so Catch can replace them.
type reply struct {
	http.ResponseWriter
	keep     func(status int, header http.Header) bool
	entered  bool
	answered bool
	refused  int
	held     bool
}

func (p *reply) WriteHeader(status int) {
	if status >= http.StatusBadRequest && !p.answered {
		p.refused = status
		if p.held = !p.keep(status, p.Header()); p.held {
			allow := p.Header().Get("Allow") // Preserve Allow header for 405 responses.
			clear(p.Header())
			if allow != "" {
				p.Header().Set("Allow", allow)
			}
			return
		}
	}
	p.ResponseWriter.WriteHeader(status)
}

func (p *reply) Write(b []byte) (int, error) {
	if p.held {
		return len(b), nil
	}
	return p.ResponseWriter.Write(b)
}

// Flush and Unwrap preserve streaming support through the wrapper.
func (p *reply) Flush() { _ = http.NewResponseController(p.ResponseWriter).Flush() }

func (p *reply) Unwrap() http.ResponseWriter { return p.ResponseWriter }

// Catch wraps an http.Handler to intercept unhandled HTTP error responses.
func (s Refusals) Catch(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := &reply{ResponseWriter: w, keep: func(status int, header http.Header) bool { return s.Keep(r, status, header) }}
		next.ServeHTTP(p, r.WithContext(context.WithValue(r.Context(), replyKey{}, p)))
		if p.refused == 0 {
			return
		}
		f := Answer(r.Context(), r.URL.Path, func() error { return p.refusal(r.URL.Path, s.MaxBytes) })
		if p.held {
			s.Write(w, r, p.refused, f)
		}
	})
}

// refusal omits raw library messages so request contents (such as pairing codes) are never echoed.
func (p *reply) refusal(path string, maxBytes int64) error {
	switch {
	case p.refused == http.StatusNotFound:
		return fault.New(fault.NotFound, path, "The hub has nothing at this address.")
	case p.refused == http.StatusMethodNotAllowed, p.refused == http.StatusUnsupportedMediaType:
		return fault.New(fault.InvalidRequest, path, "The hub doesn't take that kind of request here.")
	case p.refused == http.StatusRequestedRangeNotSatisfiable:
		return fault.New(fault.InvalidRequest, path, "The image doesn't have that part.")
	case p.refused == http.StatusTooManyRequests, // Connect uses 429 for oversized requests.
		p.refused == http.StatusRequestEntityTooLarge:
		return TooBig(path, nil, maxBytes)
	case p.entered && p.refused >= http.StatusInternalServerError:
		return fault.New(fault.Internal, path, "The hub's answer could not be sent.")
	default:
		return Unreadable(path, nil)
	}
}

func TooBig(op string, cause error, maxBytes int64) error {
	return fault.Wrap(fault.InvalidRequest, op, cause, "A request can be %d MB at most.", maxBytes>>20)
}

func Unreadable(op string, cause error) error {
	return fault.Wrap(fault.InvalidRequest, op, cause, "The request could not be read.")
}
