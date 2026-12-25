// Package connector serves the optional Claude MCP endpoint behind Cloudflare Access on /mcp.
package connector

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/NickAwrist/music-hub/internal/config"
	"github.com/NickAwrist/music-hub/internal/door"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/library"
	"github.com/NickAwrist/music-hub/internal/playback"
	"github.com/NickAwrist/music-hub/internal/playlist"
	"github.com/NickAwrist/music-hub/internal/song"
	"github.com/NickAwrist/music-hub/internal/wire"
)

const (
	path            = "/mcp"
	claudeSite      = "https://claude.ai"
	maxRequestBytes = 1 << 20
	// End tool calls well before Claude's 240s client timeout (longest phone wait is 45s).
	toolLimit = 90 * time.Second
)

// Services holds the hub services exposed over MCP. Pairing is excluded.
type Services struct {
	Finder    *song.Finder
	Playback  *playback.Service
	Playlists *playlist.Service
	Library   *library.Service
}

// Server returns an HTTP server configured for the connector listener.
func Server(stop context.Context, c config.Connector, s Services) *http.Server {
	return &http.Server{
		Handler:           handler(stop, c, newAccess(c, "https://"+c.TeamDomain+"/cdn-cgi/access/certs", time.Now), s),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      toolLimit + 30*time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}
}

func handler(stop context.Context, c config.Connector, who *access, s Services) http.Handler {
	server := newServer(stop, s)
	tools := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		Stateless:           true,
		JSONResponse:        true,
		MaxRequestBodyBytes: maxRequestBytes,
		// Disable default loopback host check; fromHost enforces the exact configured hostname.
		DisableLocalhostProtection: true,
	})
	return door.Refusals{
		MaxBytes: maxRequestBytes,
		// Pass through JSON MCP error responses unchanged; clients rely on their error codes.
		Keep: func(_ *http.Request, _ int, header http.Header) bool {
			return strings.HasPrefix(header.Get("Content-Type"), "application/json")
		},
		Write: func(w http.ResponseWriter, r *http.Request, status int, f *fault.Error) { refuse(w, r, status, f) },
	}.Catch(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path || r.URL.RawPath != "" { // Reject encoded path variants such as /%6dcp.
			w.WriteHeader(http.StatusNotFound)
			return
		}
		f := door.Answer(r.Context(), "connector.access", func() error {
			if err := fromHost(c.Host, r); err != nil {
				return err
			}
			return who.admit(r)
		})
		switch {
		case f == nil:
			tools.ServeHTTP(w, r)
		case f.Reason == fault.Forbidden:
			refuse(w, r, http.StatusForbidden, f)
		default:
			refuse(w, r, http.StatusUnauthorized, f)
		}
	}))
}

// fromHost verifies Host matches the configured hostname and any Origin is claude.ai or that host.
func fromHost(host string, r *http.Request) error {
	if !strings.EqualFold(r.Host, host) {
		return forbidden(fault.New(fault.Forbidden, "connector.host", "The request is for the host %q.", r.Host))
	}
	for _, origin := range r.Header.Values("Origin") {
		if origin != claudeSite && !strings.EqualFold(origin, "https://"+host) {
			return forbidden(fault.New(fault.Forbidden, "connector.origin", "The request is from the site %q.", origin))
		}
	}
	return nil
}

func refuse(w http.ResponseWriter, r *http.Request, status int, f *fault.Error) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(wire.NewFailure(f)); err != nil {
		fault.Handle(r.URL.Path, err)
	}
}
