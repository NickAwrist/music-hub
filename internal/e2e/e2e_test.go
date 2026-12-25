//go:build e2e

// Package e2e runs the real hubd, hub and fakephone against each other over
// HTTP. Songs are put in the database beforehand, so Apple isn't asked.
package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/NickAwrist/music-hub/internal/song"
	"github.com/NickAwrist/music-hub/internal/store"
)

const (
	failed      = 1
	usage       = 2
	notFound    = 4
	asleep      = 5
	unconfirmed = 6
	waiting     = 7
	standIn     = 8
)

type world struct {
	t       *testing.T
	bin     string
	state   string // the hub's
	phone   string // the stand-in phone's
	address string
	apple   string   // stands in for Apple's search
	songs   []string // hub ids
	hubd    *exec.Cmd
	env     []string // more of it, for every program
}

var binaries string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "musichub-e2e")
	if err != nil {
		log.Fatal(err)
	}
	binaries = dir
	out, err := exec.Command("go", "build", "-race", "-o", binaries+"/", "github.com/NickAwrist/music-hub/cmd/...").CombinedOutput()
	if err != nil {
		log.Fatalf("build: %v\n%s", err, out)
	}
	code := m.Run()
	_ = os.RemoveAll(binaries)
	os.Exit(code)
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, bin: binaries, state: filepath.Join(t.TempDir(), "hub"), phone: filepath.Join(t.TempDir(), "phone")}
	if err := os.MkdirAll(w.state, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), filepath.Join(w.state, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	for i := range 27 {
		saved, err := db.SaveSong(t.Context(), song.Song{Title: "Song " + strconv.Itoa(i+1), Artist: "Someone", Duration: 3 * time.Minute,
			Sources: []song.Source{{Provider: song.ProviderAppleMusic, ExternalID: strconv.Itoa(1000 + i)}}})
		if err != nil {
			t.Fatal(err)
		}
		w.songs = append(w.songs, saved.ID)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	apple := httptest.NewServer(http.HandlerFunc(appleAnswers))
	t.Cleanup(apple.Close)
	w.apple = apple.URL
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	w.address = l.Addr().String()
	l.Close()
	w.startHub()
	return w
}

// appleAnswers fails every search, and looks up the songs of the imported
// library, except those whose id ends in 7.
func appleAnswers(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/lookup" {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
	var results []map[string]any
	for _, id := range strings.Split(r.URL.Query().Get("id"), ",") {
		n, err := strconv.Atoi(id)
		if err != nil || n < 5000 || n%10 == 7 {
			continue
		}
		results = append(results, map[string]any{"kind": "song", "trackId": n, "trackName": "Song " + id,
			"artistName": "Players", "collectionArtistName": "Composer", "collectionName": "Album " + id, "artworkUrl100": "https://art/" + id})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
}

func (w *world) startHub() {
	w.hubd = w.start("hubd", "--listen", w.address)
	w.until("the hub answers", func() bool {
		resp, err := http.Get("http://" + w.address)
		if err == nil {
			resp.Body.Close()
		}
		return err == nil
	})
}

func (w *world) command(name string, args ...string) *exec.Cmd {
	c := exec.Command(filepath.Join(w.bin, name), args...)
	c.Env = append(os.Environ(), "MUSICHUB_STATE="+w.state, "MUSICHUB_URL=http://"+w.address, "MUSICHUB_ADDRESS=http://"+w.address,
		"MUSICHUB_CATALOG_URL="+w.apple,
		"GORACE=atexit_sleep_ms=0") // race builds otherwise sleep a second on exit
	c.Env = append(c.Env, w.env...)
	return c
}

// start runs a program until stop, or the end of the test.
func (w *world) start(name string, args ...string) *exec.Cmd {
	w.t.Helper()
	c := w.command(name, args...)
	said := &bytes.Buffer{}
	c.Stdout, c.Stderr = said, said
	if err := c.Start(); err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() {
		w.stop(c)
		if w.t.Failed() || strings.Contains(said.String(), "DATA RACE") {
			w.t.Errorf("%s %v said:\n%s", name, args, said)
		}
	})
	return c
}

func (w *world) stop(c *exec.Cmd) {
	if c.ProcessState == nil {
		_ = c.Process.Signal(syscall.SIGTERM)
		_ = c.Wait()
	}
}

// hub runs the command line and checks its exit code.
func (w *world) hub(code int, args ...string) string {
	w.t.Helper()
	out, err := w.command("hub", args...).CombinedOutput()
	got := 0
	var e *exec.ExitError
	if errors.As(err, &e) {
		got = e.ExitCode()
	} else if err != nil {
		w.t.Fatal(err)
	}
	if got != code {
		w.t.Fatalf("hub %v: exit %d, want %d\n%s", args, got, code, out)
	}
	return string(out)
}

func (w *world) says(text, want string) {
	w.t.Helper()
	if !strings.Contains(text, want) {
		w.t.Fatalf("missing %q in:\n%s", want, text)
	}
}

func (w *world) until(what string, done func() bool) {
	w.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if done() {
			return
		}
	}
	w.t.Fatalf("waited too long until %s", what)
}

func (w *world) invite() string {
	w.t.Helper()
	var invitation struct{ Link string }
	if err := json.Unmarshal([]byte(w.hub(0, "pair", "--no-wait", "--json")), &invitation); err != nil {
		w.t.Fatal(err)
	}
	return invitation.Link
}

func (w *world) connected() bool {
	return strings.Contains(w.hub(0, "status"), "Only the stand-in phone is connected")
}

// withPhone runs the paired stand-in phone while do runs.
func (w *world) withPhone(do func(), args ...string) {
	w.t.Helper()
	p := w.start("fakephone", append([]string{"--state", w.phone}, args...)...)
	w.until("the phone is connected", w.connected)
	do()
	w.stop(p)
	w.until("the phone is gone", func() bool { return !w.connected() })
}

func (w *world) pair() {
	w.t.Helper()
	w.withPhone(func() {}, "--pair", w.invite())
}

func TestNoPairingWithoutAnAddress(t *testing.T) {
	w := newWorld(t)
	w.stop(w.hubd)
	w.env = []string{"MUSICHUB_ADDRESS="}
	w.startHub()
	w.says(w.hub(failed, "pair"), "MUSICHUB_ADDRESS")
}

func TestPairing(t *testing.T) {
	w := newWorld(t)
	link := w.invite()
	bad := link[:len(link)-1] + string('0'+(link[len(link)-1]-'0'+1)%10)
	if out, err := w.command("fakephone", "--state", w.phone, "--pair", bad).CombinedOutput(); err == nil {
		t.Fatalf("a wrong code let the phone in:\n%s", out)
	}

	waiting := w.command("hub", "pair")
	var out bytes.Buffer
	waiting.Stdout = &out
	if err := waiting.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	p := w.start("fakephone", "--state", w.phone, "--pair", w.invite())
	if err := waiting.Wait(); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	w.says(out.String(), "Paired with Stand-in phone")
	w.says(out.String(), "▄")

	w.until("the phone is connected", w.connected)
	id := strings.Fields(w.hub(0, "devices"))[0]
	w.hub(0, "devices", "remove", id)
	if err := p.Wait(); err == nil {
		t.Error("the removed phone should stop with an error")
	}
	w.says(w.hub(0, "devices"), "No phone is paired")
	w.hub(notFound, "devices", "remove", id)
}

func TestPlaying(t *testing.T) {
	w := newWorld(t)
	w.pair()
	w.hub(notFound, "play", "--id", "song_nope")
	w.says(w.hub(asleep, "play", "--id", w.songs[0]), "No phone is connected")
	w.says(w.hub(0, "now"), ": The phone closed the connection.")
	w.withPhone(func() { // the kept request goes out now
		w.until("the kept song plays", func() bool { return strings.Contains(w.hub(0, "now"), "playing at 0:0") })
		w.says(w.hub(standIn, "play", "--id", w.songs[1]), "Only the stand-in phone took it")
		var answer struct {
			Outcome   string
			Simulated bool
		}
		if err := json.Unmarshal([]byte(w.hub(standIn, "play", "--json", "--id", w.songs[2])), &answer); err != nil || answer.Outcome != "PLAY_OUTCOME_PLAYING" || !answer.Simulated {
			t.Errorf("%+v, %v", answer, err)
		}
		w.says(w.hub(standIn, "pause"), "Paused.")
		w.says(w.hub(0, "now"), "paused at")
		w.says(w.hub(0, "status"), "Ready: a phone is connected and nothing is playing.")
		w.hub(standIn, "resume")
		w.says(w.hub(0, "now"), "Playing. ")
		w.hub(standIn, "stop")
		w.says(w.hub(0, "now"), "stopped at")
	})
	w.hub(asleep, "pause")
	w.says(w.hub(0, "status"), "Asleep since ")
}

func TestNextAndPrevious(t *testing.T) {
	w := newWorld(t)
	w.pair()
	w.hub(0, "playlist", "create", "Two")
	w.hub(0, "playlist", "add", "Two", "--id", w.songs[0], "--id", w.songs[1])
	w.withPhone(func() {
		playing := func(title string) {
			t.Helper()
			w.until(title+" plays", func() bool { return strings.Contains(w.hub(0, "now"), title+" by Someone") })
		}
		w.hub(standIn, "playlist", "play", "Two")
		playing("Song 1")
		w.says(w.hub(standIn, "next"), "Skipped to the next song.")
		playing("Song 2")
		w.says(w.hub(standIn, "previous"), "Went back a song.")
		playing("Song 1")
	})
	w.hub(asleep, "previous")
}

func TestImportingARealLibrary(t *testing.T) {
	w := newWorld(t)
	type librarySong struct {
		CatalogID  string `json:"catalog_id,omitempty"`
		Title      string `json:"title"`
		Artist     string `json:"artist"`
		DurationMS int64  `json:"duration_ms"`
	}
	var songs []librarySong
	for i := range 300 {
		songs = append(songs, librarySong{strconv.Itoa(5000 + i), "Song " + strconv.Itoa(5000+i), "Players", 200_000})
	}
	songs[1] = songs[0]                                                                             // the same song twice
	songs[2] = librarySong{"", "Voice memo", "Me", 61_000}                                          // an upload
	raw, err := json.Marshal([]map[string]any{{"id": "p.big", "name": "Big test", "songs": songs}}) // 5007 and others are gone from Apple
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(w.phone, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.phone, "library.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	w.pair()
	var shown struct {
		Playlist struct {
			Revision string
			Entries  []struct {
				ID   string
				Song struct {
					Title, Artist, Album string
					Sources              []struct{ ArtworkURL string }
				}
			}
		}
	}
	show := func() {
		t.Helper()
		if err := json.Unmarshal([]byte(w.hub(0, "playlist", "show", "Big test", "--json")), &shown); err != nil {
			t.Fatal(err)
		}
	}
	w.withPhone(func() {
		w.says(w.hub(0, "playlist", "link", "--library", "Big test"), "300 brought in")
		w.says(w.hub(standIn, "playlist", "play", "Big test", "--start", "30"), "Song 5029")
		w.says(w.hub(standIn, "playlist", "play", "Big test", "--start", "3"), "Skipped, no way to play it: Voice memo")
	})
	w.until("the first songs have artwork", func() bool {
		show()
		return len(shown.Playlist.Entries[0].Song.Sources) == 1 && shown.Playlist.Entries[0].Song.Sources[0].ArtworkURL != ""
	})
	entries := shown.Playlist.Entries
	if len(entries) != 300 || entries[0].ID == entries[1].ID || entries[1].Song.Title != "Song 5000" || entries[2].Song.Title != "Voice memo" {
		t.Errorf("%d entries, starting %+v", len(entries), entries[:3])
	}
	if entries[0].Song.Artist != "Composer, Players" || entries[0].Song.Album != "Album 5000" || entries[7].Song.Title != "Song 5007" || shown.Playlist.Revision == "1" {
		t.Errorf("revision %s, %+v, %+v", shown.Playlist.Revision, entries[0], entries[7])
	}
}

func TestErrors(t *testing.T) {
	w := newWorld(t)
	w.hub(0, "playlist", "create", "Focus")
	check := func(code int, reason string, args ...string) {
		t.Helper()
		var said struct {
			Error, Reason string
			Exit          int
		}
		out := w.hub(code, append(args, "--json")...)
		if err := json.Unmarshal([]byte(out), &said); err != nil || said.Error == "" || said.Reason != "ERROR_REASON_"+reason || said.Exit != code {
			t.Errorf("hub %v said %s (%v)", args, out, err)
		}
	}
	check(usage, "INVALID_REQUEST", "nonsense")
	check(usage, "INVALID_REQUEST", "playlist", "play", "Focus", "--strat", "1")
	check(usage, "INVALID_REQUEST", "playlist", "create", " ")
	check(notFound, "NOT_FOUND", "playlist", "show", "nope")
	check(failed, "ALREADY_EXISTS", "playlist", "create", "focus")
	check(failed, "NOT_READY", "playlist", "play", "Focus")
	check(asleep, "PHONE_ASLEEP", "playlist", "library")
	// Apple being down is not the same as the song not being there.
	w.says(w.hub(failed, "playlist", "add", "Focus", "--song", "Time | Hans Zimmer"), "Apple's search answered with error 503")
	check(failed, "NOT_READY", "playlist", "add", "Focus", "--now-playing")
	if out := w.hub(notFound, "playlist", "show", "nope"); out != "There is no playlist \"nope\".\n" {
		t.Errorf("said %q", out)
	}

	w.stop(w.hubd)
	check(failed, "HUB_UNREACHABLE", "now")
	if err := os.Remove(filepath.Join(w.state, "local.key")); err != nil {
		t.Fatal(err)
	}
	check(failed, "NOT_READY", "now")
}

func TestMisbehavingPhone(t *testing.T) {
	w := newWorld(t)
	w.pair()
	for _, tc := range []struct {
		misbehaviour string
		code         int
		says         string
	}{
		{"twice", standIn, "stand-in"},
		{"drop", standIn, "stand-in"}, // reconnects and gets it again
		{"mute", standIn, "stand-in"}, // still reports its player
		{"hold", waiting, "using audio"},
		{"fail", failed, "told to fail"},
		{"late", unconfirmed, "hasn't said"},
	} {
		w.withPhone(func() {
			w.says(w.hub(tc.code, "play", "--id", w.songs[0]), tc.says)
		}, "--misbehave", tc.misbehaviour)
	}
}

func TestPlaylists(t *testing.T) {
	w := newWorld(t)
	w.pair()
	w.hub(0, "playlist", "create", "Long one")
	add := []string{"playlist", "add", "long ONE"}
	for _, id := range w.songs {
		add = append(add, "--id", id)
	}
	w.says(w.hub(0, add...), "27 of 27 added")
	w.withPhone(func() {
		// Two seconds a song: starting at 24 crosses from the first run of 25
		// into the second and reaches the end.
		w.says(w.hub(standIn, "playlist", "play", "Long one", "--start", "24"), "Song 24 by Someone")
		w.until("song 27 plays", func() bool { return strings.Contains(w.hub(0, "now"), "Song 27 by Someone") })
		w.hub(0, "playlist", "create", "Kept")
		w.says(w.hub(0, "playlist", "add", "Kept", "--now-playing"), "Song 27")
	}, "--song-length", "2s")

	w.hub(0, "playlist", "rename", "Kept", "Renamed")
	w.stop(w.hubd)
	w.startHub()
	w.says(w.hub(0, "playlist", "show", "renamed"), "Song 27")
	w.hub(0, "playlist", "delete", "renamed")
	w.hub(notFound, "playlist", "show", "renamed")
}

func TestLibrary(t *testing.T) {
	w := newWorld(t)
	w.says(w.hub(0, "library", "list"), "The library is empty.")
	w.says(w.hub(0, "library", "add", "--id", w.songs[1], "--id", w.songs[0]), "Added: "+w.songs[1])
	w.says(w.hub(0, "library", "add", "--id", w.songs[1]), "Already there")
	w.hub(notFound, "library", "add", "--id", "nope")
	w.hub(0, "playlist", "create", "Test list")
	w.hub(0, "playlist", "add", "Test list", "--id", w.songs[2])
	w.says(w.hub(0, "library", "list", "--sort", "title", "--limit", "2", "--start", "2"), "2 of 3 songs")
	w.says(w.hub(0, "library", "search", "someone", "3"), w.songs[2])
	w.hub(notFound, "library", "search", "nobody")
	w.hub(usage, "library", "list", "--sort", "colour")

	w.says(w.hub(failed, "library", "remove", w.songs[2]), "first: Test list.")
	w.says(w.hub(0, "playlist", "show", "Test list"), "1 songs")
	w.hub(0, "playlist", "delete", "Test list")
	w.hub(0, "library", "remove", w.songs[2])
	w.hub(notFound, "library", "remove", w.songs[2])
}

func TestPlaylistCover(t *testing.T) {
	w := newWorld(t)
	w.pair()
	images := func() int {
		files, err := os.ReadDir(filepath.Join(w.state, "covers"))
		if err != nil {
			t.Fatal(err)
		}
		return len(files)
	}
	draw := func(side int) string {
		var b bytes.Buffer
		if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, side, side)), nil); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "cover.jpg")
		if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	cover := func() (url string) {
		var shown struct {
			Playlist struct{ Cover struct{ URL string } }
		}
		if err := json.Unmarshal([]byte(w.hub(0, "playlist", "show", "Quiet evening", "--json")), &shown); err != nil {
			t.Fatal(err)
		}
		return shown.Playlist.Cover.URL
	}
	w.withPhone(func() {
		w.hub(0, "playlist", "link", "--library", "Quiet evening")
		w.hub(0, "playlist", "cover", "Quiet evening", "--image", draw(1200))
		before := cover()
		w.hub(0, "playlist", "cover", "Quiet evening", "--image", draw(600))
		mine := cover()
		if before == "" || mine == before || images() != 1 {
			t.Errorf("%q, then %q, with %d images", before, mine, images())
		}
		w.hub(0, "playlist", "add", "Quiet evening", "--id", w.songs[0])
		w.hub(0, "playlist", "sync", "Quiet evening")
		if cover() != mine {
			t.Errorf("a sync changed %q to %q", mine, cover())
		}
	})
	w.stop(w.hubd)
	w.startHub()
	if cover() == "" || images() != 1 {
		t.Errorf("after a restart: %q with %d images", cover(), images())
	}
	w.hub(usage, "playlist", "cover", "Quiet evening", "--image", filepath.Join(w.state, "hub.db"))
	w.hub(usage, "playlist", "cover", "Quiet evening")
	w.says(w.hub(failed, "playlist", "cover", "Quiet evening", "--id", w.entrySong("Quiet evening")), "has no cover")
	w.hub(0, "playlist", "cover", "Quiet evening", "--automatic")
	if cover() != "" || images() != 0 {
		t.Errorf("automatic: %q with %d images", cover(), images())
	}
}

// entrySong is the id of a playlist's last song.
func (w *world) entrySong(name string) string {
	w.t.Helper()
	var shown struct {
		Playlist struct {
			Entries []struct{ Song struct{ ID string } }
		}
	}
	if err := json.Unmarshal([]byte(w.hub(0, "playlist", "show", name, "--json")), &shown); err != nil {
		w.t.Fatal(err)
	}
	return shown.Playlist.Entries[len(shown.Playlist.Entries)-1].Song.ID
}

func TestLinkedPlaylists(t *testing.T) {
	w := newWorld(t)
	w.pair()
	w.hub(asleep, "playlist", "library")
	w.withPhone(func() {
		w.says(w.hub(0, "playlist", "library"), "Quiet evening, 3 songs")
		w.says(w.hub(0, "playlist", "link", "--library", "quiet evening"), "3 brought in")
		w.says(w.hub(0, "playlist", "add", "Quiet evening", "--id", w.songs[0]), "1 of 1 added")
	})

	// The answer to an add gets lost; the next sync must not send it again.
	w.says(w.hub(0, "playlist", "add", "Quiet evening", "--id", w.songs[1]), "Waiting to reach Apple Music")
	w.hub(asleep, "playlist", "sync", "Quiet evening")
	w.withPhone(func() {
		w.until("the waiting song reached the library", func() bool { return w.library("Song 1001") == 1 })
	}, "--misbehave", "mute")
	w.withPhone(func() {
		w.until("nothing waits", func() bool { return !strings.Contains(w.hub(0, "playlist", "show", "Quiet evening"), "Waiting") })
		w.hub(0, "playlist", "sync", "Quiet evening")
	})
	if n := w.library("Song 1001"); n != 1 {
		t.Errorf("the library has it %d times", n)
	}

	w.withPhone(func() {
		w.says(w.hub(0, "playlist", "sync", "Quiet evening"), "only read part")
		w.says(w.hub(0, "playlist", "show", "Quiet evening"), "5 songs")
	}, "--misbehave", "partial")

	w.withPhone(func() {
		w.hub(0, "playlist", "create", "From the hub")
		w.hub(0, "playlist", "add", "From the hub", "--id", w.songs[2], "--id", w.songs[2])
		w.says(w.hub(0, "playlist", "link", "From the hub", "--create"), "2 sent")
	})
}

// library counts how often a song is in the stand-in phone's library file.
func (w *world) library(title string) int {
	raw, err := os.ReadFile(filepath.Join(w.phone, "library.json"))
	if err != nil {
		w.t.Fatal(err)
	}
	return strings.Count(string(raw), strconv.Quote(title))
}

func TestOnlyLoopbackAndPrivateFiles(t *testing.T) {
	w := newWorld(t)
	for _, listen := range []string{"0.0.0.0:0", ":0", "192.168.1.2:0"} {
		if out, err := w.command("hubd", "--listen", listen).CombinedOutput(); err == nil || !strings.Contains(string(out), "loopback") {
			t.Errorf("hubd --listen %s: %v\n%s", listen, err, out)
		}
	}
	info, err := os.Stat(filepath.Join(w.state, "local.key"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("key file: %v, %v", info.Mode(), err)
	}
}
