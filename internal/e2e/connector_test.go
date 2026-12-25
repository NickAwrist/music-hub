//go:build e2e

package e2e

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/NickAwrist/music-hub/internal/connector/accesstest"
	"github.com/NickAwrist/music-hub/internal/song"
)

// signedIn sets the public Host header and Cf-Access-Jwt-Assertion header like Cloudflare Tunnel.
type signedIn struct{ token string }

func (s signedIn) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = accesstest.Host
	r.Header.Set("Cf-Access-Jwt-Assertion", s.token)
	return http.DefaultTransport.RoundTrip(r)
}

// certificateFor generates a self-signed TLS certificate for name.
func certificateFor(t *testing.T, name string) (*tls.Config, []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	about := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	raw, err := x509.CreateCertificate(rand.Reader, about, about, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{raw}, PrivateKey: key}}}, raw
}

func freeAddress(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

// withConnector restarts hubd with the MCP connector enabled and returns its address and a signed token.
// An HTTPS CONNECT proxy redirects hubd's real JWKS URL to a local test server with no hubd test hooks.
func (w *world) withConnector() (address, token string) {
	w.t.Helper()
	key := accesstest.NewKey(w.t, "key-1")
	keys := httptest.NewUnstartedServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		if r.Host != accesstest.TeamDomain || r.URL.Path != "/cdn-cgi/access/certs" {
			w.t.Errorf("the hub asked %s%s", r.Host, r.URL.Path)
		}
		accesstest.ServeKeys(out, key)
	}))
	certificate, authority := certificateFor(w.t, accesstest.TeamDomain)
	keys.TLS = certificate
	keys.StartTLS()
	w.t.Cleanup(keys.Close)
	proxy := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != accesstest.TeamDomain+":443" {
			w.t.Errorf("the hub asked the proxy for %s %s", r.Method, r.Host)
			out.WriteHeader(http.StatusForbidden)
			return
		}
		there, err := net.Dial("tcp", keys.Listener.Addr().String())
		if err != nil {
			w.t.Error(err)
			return
		}
		defer there.Close()
		out.WriteHeader(http.StatusOK)
		here, _, err := http.NewResponseController(out).Hijack()
		if err != nil {
			w.t.Error(err)
			return
		}
		defer here.Close()
		go func() { _, _ = io.Copy(there, here) }()
		_, _ = io.Copy(here, there)
	}))
	w.t.Cleanup(proxy.Close)
	trusted := filepath.Join(w.t.TempDir(), "ca.pem")
	if err := os.WriteFile(trusted, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: authority}), 0o600); err != nil {
		w.t.Fatal(err)
	}
	address = freeAddress(w.t)
	w.env = []string{
		"MUSICHUB_CONNECTOR_LISTEN=" + address, "MUSICHUB_CONNECTOR_HOST=" + accesstest.Host,
		"MUSICHUB_CONNECTOR_TEAM_DOMAIN=" + accesstest.TeamDomain, "MUSICHUB_CONNECTOR_AUDIENCE=" + accesstest.Audience,
		"MUSICHUB_CONNECTOR_EMAIL=" + accesstest.Email, "HTTPS_PROXY=" + proxy.URL, "SSL_CERT_FILE=" + trusted,
	}
	w.stop(w.hubd)
	w.startHub()
	w.until("the connector answers", func() bool { return listens(address) })
	return address, key.Sign(w.t, accesstest.Claims(nil))
}

func listens(address string) bool {
	c, err := net.Dial("tcp", address)
	if err == nil {
		c.Close()
	}
	return err == nil
}

// claude is a real MCP client.
type claude struct {
	*testing.T
	session *mcp.ClientSession
	used    map[string]bool
}

func (c claude) use(tool string, arguments map[string]any) *mcp.CallToolResult {
	c.Helper()
	c.used[tool] = true
	r, err := c.session.CallTool(c.Context(), &mcp.CallToolParams{Name: tool, Arguments: arguments})
	if err != nil {
		c.Fatalf("%s %v: %v", tool, arguments, err)
	}
	return r
}

// call returns a tool's text, and reads its data.
func (c claude) call(into any, tool string, arguments map[string]any) string {
	c.Helper()
	r := c.use(tool, arguments)
	text := r.Content[0].(*mcp.TextContent).Text
	if r.IsError {
		c.Fatalf("%s %v failed: %s", tool, arguments, text)
	}
	raw, err := json.Marshal(r.StructuredContent)
	if err != nil {
		c.Fatal(err)
	}
	for _, secret := range []string{"127.0.0.1", "://", "/covers/", accesstest.Host} {
		if strings.Contains(string(raw)+text, secret) {
			c.Errorf("%s gave away %q: %s", tool, secret, raw)
		}
	}
	if into != nil {
		if err := json.Unmarshal(raw, into); err != nil {
			c.Fatal(err)
		}
	}
	return text
}

type args = map[string]any

type someSong struct {
	ID    string `json:"song_id"`
	Title string
}

type somePlay struct {
	Outcome string
	StandIn bool `json:"stand_in"`
	Song    someSong
	Choices []someSong
}

func TestEveryTool(t *testing.T) {
	w := newWorld(t)
	w.pair()
	// "Twin" returns two equally matching tracks; all other searches return one track.
	apple := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" {
			appleAnswers(out, r)
			return
		}
		found := []map[string]any{{"wrapperType": "track", "kind": "song", "isStreamable": true, "trackId": 9001, "trackName": "Lone", "artistName": "Somebody", "collectionName": "One", "trackTimeMillis": 200000}}
		if strings.Contains(strings.ToLower(r.URL.Query().Get("term")), "twin") {
			found = nil
			for i, artist := range []string{"First Band", "Second Band"} {
				found = append(found, map[string]any{"wrapperType": "track", "kind": "song", "isStreamable": true, "trackId": 9100 + i, "trackName": "Twin", "artistName": artist, "collectionName": artist, "trackTimeMillis": 200000 + 60000*i})
			}
		}
		_ = json.NewEncoder(out).Encode(map[string]any{"results": found})
	}))
	t.Cleanup(apple.Close)
	w.apple = apple.URL
	address, token := w.withConnector()

	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(),
		&mcp.StreamableClientTransport{Endpoint: "http://" + address + "/mcp", HTTPClient: &http.Client{Transport: signedIn{token}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	c := claude{t, session, map[string]bool{}}
	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var readOnly, destructive []string
	for _, tool := range listed.Tools {
		if tool.Title == "" || tool.Description == "" || tool.OutputSchema == nil {
			t.Errorf("%s isn't described", tool.Name)
		}
		if tool.Annotations.ReadOnlyHint {
			readOnly = append(readOnly, tool.Name)
		}
		if *tool.Annotations.DestructiveHint {
			destructive = append(destructive, tool.Name)
		}
	}
	if want := []string{"find_songs", "list_library", "list_playlists", "now_playing", "show_playlist"}; !slices.Equal(readOnly, want) {
		t.Errorf("read only: %v", readOnly)
	}
	if want := []string{"delete_playlist", "remove_from_library", "remove_from_playlist"}; !slices.Equal(destructive, want) {
		t.Errorf("destructive: %v", destructive)
	}

	var play somePlay
	var now struct {
		Phone      string
		LastReport struct {
			State string
			Song  someSong
		} `json:"last_report"`
	}
	w.says(c.call(&now, "now_playing", nil), "Asleep since")
	if now.Phone != "asleep" {
		t.Errorf("%+v", now)
	}
	w.says(c.call(&play, "play_song", args{"song_id": w.songs[0]}), "No phone is connected")
	if play.Outcome != "phone asleep" {
		t.Errorf("%+v", play)
	}

	w.withPhone(func() {
		w.until("the kept song plays", func() bool { return strings.Contains(w.hub(0, "now"), "Playing. ") })
		w.says(c.call(&play, "play_song", args{"title": "Lone", "artist": "Somebody"}), "Only the stand-in phone took it")
		if play.Outcome != "playing" || !play.StandIn || play.Song.Title != "Lone" {
			t.Errorf("%+v", play)
		}
		c.call(&now, "now_playing", nil)
		if now.Phone != "playing" || now.LastReport.Song.Title != "Lone" {
			t.Errorf("%+v", now)
		}
		w.says(c.call(&play, "play_song", args{"title": "Twin"}), "Not sure which song is meant")
		if play.Outcome != "needs choice" || len(play.Choices) != 2 {
			t.Errorf("%+v", play)
		}
		c.call(&play, "play_song", args{"song_id": play.Choices[1].ID})
		if play.Outcome != "playing" || play.Song.Title != "Twin" {
			t.Errorf("%+v", play)
		}
		play = somePlay{}
		c.call(&play, "play_song", args{"song_id": "song_nope"})
		if play.Outcome != "not found" {
			t.Errorf("%+v", play)
		}
		var pressed struct{ Outcome string }
		w.says(c.call(&pressed, "control_playback", args{"action": "pause"}), "Paused.")
		if pressed.Outcome != "done" {
			t.Errorf("%+v", pressed)
		}
	})

	var found struct {
		Songs []someSong
		Total int
	}
	c.call(&found, "find_songs", args{"title": "Twin", "limit": 1})
	if len(found.Songs) != 1 {
		t.Errorf("%+v", found)
	}
	w.says(c.call(nil, "add_to_library", args{"songs": []args{{"song_id": w.songs[1]}, {"title": "Twin"}}}), "Added: "+w.songs[1])
	c.call(&found, "list_library", args{"search": "song 2", "sort": "title"})
	if found.Total != 1 || found.Songs[0].ID != w.songs[1] {
		t.Errorf("%+v", found)
	}

	c.call(nil, "create_playlist", args{"name": "Focus"})
	var added struct {
		Results []struct {
			Added   bool
			EntryID string `json:"entry_id"`
			Choices []someSong
		}
	}
	text := c.call(&added, "add_to_playlist", args{"playlist": "focus", "songs": []args{{"song_id": w.songs[2]}, {"title": "Twin"}, {"song_id": w.songs[3]}}})
	w.says(text, "2 of 3 added")
	if r := added.Results; len(r) != 3 || !r[0].Added || r[1].Added || len(r[1].Choices) != 2 || r[2].EntryID == "" {
		t.Fatalf("%+v", r)
	}
	last := added.Results[2].EntryID
	c.call(nil, "move_in_playlist", args{"playlist": "Focus", "entry_id": last, "position": 1})
	c.call(nil, "rename_playlist", args{"playlist": "Focus", "new_name": "Deep focus"})
	w.says(c.call(nil, "list_playlists", nil), "Deep focus, 2 songs")
	var shown struct {
		Playlist struct{ Revision int }
		Entries  []struct {
			ID string `json:"entry_id"`
		}
	}
	// The same words as on the command line.
	if text := c.call(&shown, "show_playlist", args{"playlist": "Deep focus"}); text+"\n" != w.hub(0, "playlist", "show", "Deep focus") {
		t.Errorf("shown as %s", text)
	}
	if len(shown.Entries) != 2 || shown.Entries[0].ID != last || shown.Playlist.Revision != 4 {
		t.Errorf("%+v", shown)
	}
	w.says(c.call(nil, "show_playlist", args{"playlist": "Deep focus", "start": 2, "limit": 5}), "  2. ")
	c.call(nil, "show_playlist", args{"playlist": "Deep focus", "start": 9})
	w.withPhone(func() {
		c.call(&play, "play_playlist", args{"playlist": "Deep focus", "entry_id": shown.Entries[1].ID})
		if play.Outcome != "playing" || play.Song.ID != w.songs[2] {
			t.Errorf("%+v", play)
		}
	})

	// The same message and reason as on the command line.
	fails := func(tool string, arguments args, code int, command ...string) {
		t.Helper()
		type failure struct {
			Error, Reason string
			Retryable     bool
		}
		var here, there failure
		r := c.use(tool, arguments)
		if err := json.Unmarshal([]byte(r.Content[0].(*mcp.TextContent).Text), &here); err != nil || !r.IsError || r.StructuredContent != nil {
			t.Fatalf("%s: %+v, %v", tool, r, err)
		}
		if err := json.Unmarshal([]byte(w.hub(code, append(command, "--json")...)), &there); err != nil || here != there || here.Error == "" {
			t.Errorf("%s said %+v, and the command line %+v (%v)", tool, here, there, err)
		}
	}
	fails("remove_from_library", args{"song_id": w.songs[2]}, failed, "library", "remove", w.songs[2])
	fails("show_playlist", args{"playlist": "nope"}, notFound, "playlist", "show", "nope")
	fails("delete_playlist", args{"playlist": "nope"}, notFound, "playlist", "delete", "nope")
	many, ids := make([]args, song.MaxRequests), []string{"library", "add"}
	for i := range many {
		many[i] = args{"song_id": w.songs[0]}
		ids = append(ids, "--id", w.songs[0])
	}
	c.call(nil, "add_to_library", args{"songs": many})
	w.hub(usage, append(ids, "--id", w.songs[0])...)
	if r := c.use("add_to_playlist", args{"playlist": "Deep focus", "songs": append(many, many[0])}); !r.IsError {
		t.Errorf("too many songs: %+v", r)
	}
	fails("create_playlist", args{"name": "deep focus"}, failed, "playlist", "create", "deep focus")
	fails("add_to_playlist", args{"playlist": "Deep focus", "now_playing": true}, failed, "playlist", "add", "Deep focus", "--now-playing")
	fails("move_in_playlist", args{"playlist": "Deep focus", "entry_id": last, "position": 3}, usage, "playlist", "move", "Deep focus", last, "3")

	c.call(nil, "remove_from_playlist", args{"playlist": "Deep focus", "entry_id": last})
	c.call(nil, "remove_from_library", args{"song_id": w.songs[3]})
	c.call(nil, "delete_playlist", args{"playlist": "Deep focus"})
	w.hub(notFound, "playlist", "show", "Deep focus")
	for _, tool := range listed.Tools {
		if !c.used[tool.Name] {
			t.Errorf("%s wasn't tried", tool.Name)
		}
	}
	if len(listed.Tools) != len(c.used) {
		t.Errorf("%d tools, tried %d", len(listed.Tools), len(c.used))
	}

	// Requests without a valid Access JWT are rejected, and non-/mcp endpoints return 404.
	for _, tc := range []struct {
		path   string
		client *http.Client
		status int
	}{
		{"/mcp", http.DefaultClient, http.StatusForbidden}, // Wrong Host header.
		{"/mcp", &http.Client{Transport: signedIn{"made-up"}}, http.StatusUnauthorized},
		{"/", &http.Client{Transport: signedIn{token}}, http.StatusNotFound},
		{"/hub.v1.PairingService/Pair", &http.Client{Transport: signedIn{token}}, http.StatusNotFound},
		{"/hub.v1.PlaybackService/GetNowPlaying", &http.Client{Transport: signedIn{token}}, http.StatusNotFound},
	} {
		r, err := tc.client.Post("http://"+address+tc.path, "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != tc.status {
			t.Errorf("%s: status %d, want %d", tc.path, r.StatusCode, tc.status)
		}
	}
}

func TestConnectorOffOrBroken(t *testing.T) {
	w := newWorld(t)
	address := freeAddress(t)
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	all := []string{"MUSICHUB_CONNECTOR_HOST=" + accesstest.Host, "MUSICHUB_CONNECTOR_TEAM_DOMAIN=" + accesstest.TeamDomain,
		"MUSICHUB_CONNECTOR_AUDIENCE=" + accesstest.Audience, "MUSICHUB_CONNECTOR_EMAIL=" + accesstest.Email}
	for name, tc := range map[string]struct {
		env  []string
		logs string
	}{
		"off":     {[]string{"MUSICHUB_CONNECTOR_LISTEN=" + address}, ""},
		"partial": {append([]string{"MUSICHUB_CONNECTOR_LISTEN=" + address}, all[:3]...), "It also needs MUSICHUB_CONNECTOR_EMAIL"},
		"invalid": {append([]string{"MUSICHUB_CONNECTOR_LISTEN=" + address, "MUSICHUB_CONNECTOR_AUDIENCE=short"}, all[0], all[1], all[3]), "look right: MUSICHUB_CONNECTOR_AUDIENCE"},
		"public":  {append([]string{"MUSICHUB_CONNECTOR_LISTEN=0.0.0.0:0"}, all...), "only listens on loopback"},
		"taken":   {append([]string{"MUSICHUB_CONNECTOR_LISTEN=" + taken.Addr().String()}, all...), "address already in use"},
	} {
		w.stop(w.hubd)
		w.env = tc.env
		w.startHub()
		w.hub(0, "status")
		w.hub(0, "playlist", "list")
		log := w.hubd.Stdout.(interface{ String() string })
		w.stop(w.hubd) // which also makes the log safe to read
		if got := log.String(); !strings.Contains(got, tc.logs) || strings.Contains(got, "the connector is listening") || strings.Contains(got, "during=connector") != (tc.logs != "") {
			t.Errorf("%s: logged\n%s", name, got)
		}
		if listens(address) {
			t.Errorf("%s: something listens", name)
		}
	}
}
