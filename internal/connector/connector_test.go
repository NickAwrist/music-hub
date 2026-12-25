package connector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/NickAwrist/music-hub/internal/config"
	"github.com/NickAwrist/music-hub/internal/connector/accesstest"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/library"
	"github.com/NickAwrist/music-hub/internal/playlist"
	"github.com/NickAwrist/music-hub/internal/song"
	"github.com/NickAwrist/music-hub/internal/store"
	"github.com/NickAwrist/music-hub/internal/wire"
)

var settings = config.Connector{Host: accesstest.Host, TeamDomain: accesstest.TeamDomain, Audience: accesstest.Audience, Email: accesstest.Email}

const ping = `{"jsonrpc":"2.0","id":1,"method":"ping"}`

// front wraps the connector handler with a test JWKS server.
type front struct {
	t       *testing.T
	key     accesstest.Key
	fetched atomic.Int32 // JWKS fetch count
	down    atomic.Bool
	later   time.Duration // simulated clock offset
	access  *access
	http.Handler
}

func newFront(t *testing.T) *front {
	t.Helper()
	f := &front{t: t, key: accesstest.NewKey(t, "key-1")}
	keys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		f.fetched.Add(1)
		if f.down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		accesstest.ServeKeys(w, f.key)
	}))
	t.Cleanup(keys.Close)
	now := func() time.Time { return time.Now().Add(f.later) }
	f.access = newAccess(settings, keys.URL, now)
	f.Handler = handler(t.Context(), settings, f.access, Services{})
	return f
}

func request(body string, tokens ...string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "https://"+accesstest.Host+"/mcp", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	for _, token := range tokens {
		r.Header.Add(tokenHeader, token)
	}
	return r
}

// send returns the status, and what was logged and answered.
func (f *front) send(r *http.Request) (status int, log, body string) {
	f.t.Helper()
	var out bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	defer slog.SetDefault(before)
	w := httptest.NewRecorder()
	f.ServeHTTP(w, r)
	return w.Code, out.String(), w.Body.String()
}

func TestAccess(t *testing.T) {
	now := time.Now()
	stranger := accesstest.NewKey(t, "key-1") // the same name, another key
	other := accesstest.NewKey(t, "key-2")
	with := func(name string, value any) map[string]any { return accesstest.Claims(map[string]any{name: value}) }
	good := accesstest.Claims(nil)
	for name, tc := range map[string]struct {
		tokens func(k accesstest.Key) []string
		status int
		logs   string
	}{
		"good":              {func(k accesstest.Key) []string { return []string{k.Sign(t, good)} }, 200, ""},
		"email in capitals": {func(k accesstest.Key) []string { return []string{k.Sign(t, with("email", "SomeOne@Example.com"))} }, 200, ""},
		"just expired": {func(k accesstest.Key) []string {
			return []string{k.Sign(t, with("exp", now.Add(-10*time.Second).Unix()))}
		}, 200, ""},
		"clock behind": {func(k accesstest.Key) []string {
			return []string{k.Sign(t, with("nbf", now.Add(10*time.Second).Unix()))}
		}, 200, ""},
		"none":                {func(accesstest.Key) []string { return nil }, 401, "0 Access tokens"},
		"two":                 {func(k accesstest.Key) []string { s := k.Sign(t, good); return []string{s, s} }, 401, "2 Access tokens"},
		"malformed":           {func(accesstest.Key) []string { return []string{"not-a-token"} }, 401, "malformed"},
		"wrong signature":     {func(accesstest.Key) []string { return []string{stranger.Sign(t, good)} }, 401, "signature"},
		"alg none":            {func(k accesstest.Key) []string { return []string{k.Unsigned(t, good)} }, 401, "algorithm"},
		"public key as HS256": {func(k accesstest.Key) []string { return []string{k.Confused(t, good)} }, 401, "algorithm"},
		"unknown key":         {func(accesstest.Key) []string { return []string{other.Sign(t, good)} }, 401, "signature"},
		"wrong issuer": {func(k accesstest.Key) []string {
			return []string{k.Sign(t, with("iss", "https://other.cloudflareaccess.com"))}
		}, 401, "issued by a different provider"},
		"wrong audience": {func(k accesstest.Key) []string { return []string{k.Sign(t, with("aud", []string{"another"}))} }, 401, "audience"},
		"expired":        {func(k accesstest.Key) []string { return []string{k.Sign(t, with("exp", now.Add(-time.Minute).Unix()))} }, 401, "has expired"},
		"no expiry":      {func(k accesstest.Key) []string { return []string{k.Sign(t, with("exp", nil))} }, 401, "has expired"},
		"not yet valid":  {func(k accesstest.Key) []string { return []string{k.Sign(t, with("nbf", now.Add(time.Minute).Unix()))} }, 401, "isn't valid yet"},
		"someone else":   {func(k accesstest.Key) []string { return []string{k.Sign(t, with("email", "other@example.com"))} }, 403, "someone else"},
		"no email":       {func(k accesstest.Key) []string { return []string{k.Sign(t, with("email", nil))} }, 403, "someone else"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFront(t)
			tokens := tc.tokens(f.key)
			r := request(ping, tokens...)
			r.Header.Set("Cf-Access-Authenticated-User-Email", accesstest.Email) // unsigned header; must not bypass JWT verification
			status, log, body := f.send(r)
			if status != tc.status {
				t.Fatalf("status %d, said %s, logged %s", status, body, log)
			}
			if status == 200 {
				if log != "" {
					t.Errorf("logged %s", log)
				}
				return
			}
			if strings.Count(log, "msg=failed") != 1 || !strings.Contains(log, tc.logs) {
				t.Errorf("logged %s", log)
			}
			for _, token := range tokens {
				if strings.Contains(log+body, token) {
					t.Error("the token got out")
				}
			}
			var said wire.Failure
			if err := json.Unmarshal([]byte(body), &said); err != nil || said.Error != "Not signed in." && said.Error != "Not allowed." {
				t.Errorf("said %s (%v)", body, err)
			}
		})
	}
}

func TestAccessKeys(t *testing.T) {
	f := newFront(t)
	good := f.key.Sign(t, accesstest.Claims(nil))
	want := func(status, fetched int, token string) {
		t.Helper()
		got, log, _ := f.send(request(ping, token))
		if got != status || int(f.fetched.Load()) != fetched {
			t.Errorf("status %d after asking %d times for the keys; logged %s", got, f.fetched.Load(), log)
		}
	}
	want(200, 1, good)
	f.down.Store(true)
	want(200, 1, good) // served from cached JWKS
	unknown := accesstest.NewKey(t, "key-2").Sign(t, accesstest.Claims(nil))
	for range 5 {
		want(401, 1, unknown) // not asked for again so soon
	}

	f = newFront(t)
	old := f.key.Sign(t, accesstest.Claims(nil))
	want(200, 1, old)
	f.key = accesstest.NewKey(t, "key-2") // Cloudflare changed its key
	changed := f.key.Sign(t, accesstest.Claims(nil))
	want(401, 1, changed)
	f.later = keysPause
	want(200, 2, changed)
	want(401, 2, old)

	f = newFront(t)
	f.down.Store(true)
	want(401, 1, f.key.Sign(t, accesstest.Claims(nil)))
}

func TestOnlyMCP(t *testing.T) {
	f := newFront(t)
	token := f.key.Sign(t, accesstest.Claims(nil))
	for name, tc := range map[string]struct {
		change func(r *http.Request)
		body   string
		status int
		reason string
	}{
		"other host":         {func(r *http.Request) { r.Host = "127.0.0.1:8211" }, ping, 403, "FORBIDDEN"},
		"other site":         {func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, ping, 403, "FORBIDDEN"},
		"no site":            {func(r *http.Request) { r.Header.Set("Origin", "null") }, ping, 403, "FORBIDDEN"},
		"own site":           {func(r *http.Request) { r.Header.Set("Origin", "https://"+accesstest.Host) }, ping, 200, ""},
		"Claude":             {func(r *http.Request) { r.Header.Set("Origin", "https://claude.ai") }, ping, 200, ""},
		"Claude without TLS": {func(r *http.Request) { r.Header.Set("Origin", "http://claude.ai") }, ping, 403, "FORBIDDEN"},
		"below Claude":       {func(r *http.Request) { r.Header.Set("Origin", "https://x.claude.ai") }, ping, 403, "FORBIDDEN"},
		"like Claude":        {func(r *http.Request) { r.Header.Set("Origin", "https://claude.ai.evil.example") }, ping, 403, "FORBIDDEN"},
		"Claude and another": {func(r *http.Request) { r.Header["Origin"] = []string{"https://claude.ai", "https://evil.example"} }, ping, 403, "FORBIDDEN"},
		"root":               {func(r *http.Request) { r.URL.Path = "/" }, ping, 404, "NOT_FOUND"},
		"spelled oddly":      {func(r *http.Request) { r.URL, _ = url.Parse("https://" + accesstest.Host + "/%6dcp") }, ping, 404, "NOT_FOUND"},
		"below":              {func(r *http.Request) { r.URL.Path = "/mcp/" }, ping, 404, "NOT_FOUND"},
		"a call":             {func(r *http.Request) { r.URL.Path = "/hub.v1.PlaybackService/GetNowPlaying" }, "{}", 404, "NOT_FOUND"},
		"pairing":            {func(r *http.Request) { r.URL.Path = "/hub.v1.PairingService/Pair" }, "{}", 404, "NOT_FOUND"},
		"a cover":            {func(r *http.Request) { r.URL.Path = "/covers/a.jpg" }, "", 404, "NOT_FOUND"},
		"GET":                {func(r *http.Request) { r.Method = http.MethodGet }, "", 405, "INVALID_REQUEST"},
		"not JSON":           {func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, ping, 415, "INVALID_REQUEST"},
		"garbled":            {func(*http.Request) {}, "{", 400, "INVALID_REQUEST"},
		"too big":            {func(*http.Request) {}, ping + strings.Repeat(" ", maxRequestBytes), 413, "INVALID_REQUEST"},
		"no such tool":       {func(*http.Request) {}, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"pair_phone"}}`, 200, "INVALID_REQUEST"},
		"wrong argument":     {func(*http.Request) {}, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"control_playback","arguments":{"action":"explode"}}}`, 200, "INVALID_REQUEST"},
	} {
		t.Run(name, func(t *testing.T) {
			r := request(tc.body, token)
			tc.change(r)
			status, log, body := f.send(r)
			if status != tc.status {
				t.Fatalf("status %d, said %s, logged %s", status, body, log)
			}
			if tc.reason == "" {
				return
			}
			if strings.Count(log, "msg=failed") != 1 || !strings.Contains(log, "reason="+tc.reason) {
				t.Errorf("logged %s", log)
			}
			if status != 200 && !strings.Contains(body, `"reason":"ERROR_REASON_`+tc.reason) {
				t.Errorf("said %s", body)
			}
		})
	}
}

// stuck blocks catalog searches until ctx is canceled.
type stuck struct {
	song.Catalog
	asked, ended chan struct{}
}

func (s stuck) Search(ctx context.Context, _ string) ([]song.Candidate, error) {
	close(s.asked)
	<-ctx.Done()
	close(s.ended)
	return nil, ctx.Err()
}

// The hub closes its database once the connector's requests are over.
func TestToolsEndWithTheHub(t *testing.T) {
	stop, cancel := context.WithCancel(t.Context())
	defer cancel()
	catalog := stuck{asked: make(chan struct{}), ended: make(chan struct{})}
	f := newFront(t)
	f.Handler = handler(stop, settings, f.access, Services{Finder: song.NewFinder(catalog, nil)})
	r := request(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"find_songs","arguments":{"title":"a"}}}`,
		f.key.Sign(t, accesstest.Claims(nil))).WithContext(stop)
	over := make(chan struct{})
	go func() {
		defer close(over)
		f.ServeHTTP(httptest.NewRecorder(), r)
	}()
	<-catalog.asked
	cancel()
	select {
	case <-over:
	case <-time.After(5 * time.Second):
		t.Fatal("the request goes on")
	}
	select {
	case <-catalog.ended:
	default:
		t.Error("the tool outlived its request")
	}
}

func TestFailedRemovalsSayNothingElse(t *testing.T) {
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	tools := tools{Services{Playlists: playlist.New(db, nil, db, nil, nil, nil), Library: library.New(db, nil, nil, nil)}}
	if text, out, err := tools.deletePlaylist(t.Context(), playlistWanted{"nope"}); !errors.Is(err, fault.NotFound) || text != "" || out != (doneResult{}) {
		t.Errorf("delete said %q, %+v, %v", text, out, err)
	}
	if text, out, err := tools.removeFromLibrary(t.Context(), songID{"nope"}); !errors.Is(err, fault.NotFound) || text != "" || out != (doneResult{}) {
		t.Errorf("remove said %q, %+v, %v", text, out, err)
	}
}

func TestInternalErrorsStayInternal(t *testing.T) {
	for _, tc := range []struct {
		code    int64
		message string
	}{
		{jsonrpc.CodeInternalError, "Something went wrong in the hub; its log says what."},
		{jsonrpc.CodeInvalidParams, "The hub can't do that: secret."},
	} {
		_, err := catchErrors(func(context.Context, string, mcp.Request) (mcp.Result, error) {
			return nil, &jsonrpc.Error{Code: tc.code, Message: "secret"}
		})(t.Context(), "tools/call", nil)
		var said *jsonrpc.Error
		if !errors.As(err, &said) || said.Code != tc.code || said.Message != tc.message {
			t.Errorf("code %d: %v", tc.code, err)
		}
	}
}
