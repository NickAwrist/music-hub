package rpc

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/cover"
	"github.com/NickAwrist/music-hub/internal/device"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/library"
	"github.com/NickAwrist/music-hub/internal/pairing"
	"github.com/NickAwrist/music-hub/internal/playback"
	"github.com/NickAwrist/music-hub/internal/playlist"
	"github.com/NickAwrist/music-hub/internal/rail"
	"github.com/NickAwrist/music-hub/internal/song"
	"github.com/NickAwrist/music-hub/internal/store"
)

func newServices(t *testing.T) (*store.Store, *device.Hub, playbackServer) {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	finder := song.NewFinder(nil, db)
	phones := device.NewHub(device.DefaultConfig())
	player := playback.New(finder, rail.All(phones), phones, 0)
	phones.Listen(player, func() error { return nil })
	covers, err := cover.NewStore(t.TempDir(), db)
	if err != nil {
		t.Fatal(err)
	}
	details := song.NewDetails(nil, db)
	return db, phones, playbackServer{player, playlist.New(db, finder, db, device.NewLibrary(phones), details, covers), library.New(db, finder, covers, details)}
}

// Verify StartEntryId plays the selected entry even after the playlist is reordered.
func TestPlayFromAnEntry(t *testing.T) {
	db, _, s := newServices(t)
	p := playlist.Playlist{ID: "p1", Name: "Test list"}
	for _, title := range []string{"a", "b", "c"} {
		saved, err := db.SaveSong(t.Context(), song.Song{Title: title, Sources: []song.Source{{Provider: song.ProviderAppleMusic, ExternalID: title}}})
		if err != nil {
			t.Fatal(err)
		}
		p.Entries = append(p.Entries, playlist.Entry{ID: "entry-" + title, Song: saved})
	}
	if _, err := db.SavePlaylist(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.playlists.Move(t.Context(), "p1", "entry-c", 0); err != nil {
		t.Fatal(err)
	}
	play := func(r *hubv1.PlayPlaylistRequest) (string, error) {
		r.Playlist = "p1"
		answer, err := s.PlayPlaylist(t.Context(), connect.NewRequest(r))
		if err != nil {
			return "", err
		}
		return answer.Msg.Song.Title, nil
	}
	if got, err := play(&hubv1.PlayPlaylistRequest{StartEntryId: "entry-c", StartIndex: 2}); err != nil || got != "c" {
		t.Errorf("by entry: %q, %v", got, err)
	}
	if got, err := play(&hubv1.PlayPlaylistRequest{StartIndex: 1}); err != nil || got != "a" {
		t.Errorf("by position: %q, %v", got, err)
	}
	if _, _, err := s.playlists.Remove(t.Context(), "p1", "entry-c"); err != nil {
		t.Fatal(err)
	}
	if _, err := play(&hubv1.PlayPlaylistRequest{StartEntryId: "entry-c"}); !errors.Is(err, fault.NotFound) {
		t.Errorf("a removed entry: %v", err)
	}
}

func TestOnlyWhatPlaysNowIsAdded(t *testing.T) {
	db, phones, s := newServices(t)
	if _, err := db.SaveSong(t.Context(), song.Song{Title: "a", Sources: []song.Source{{Provider: song.ProviderAppleMusic, ExternalID: "1"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.playlists.Create(t.Context(), "Test list"); err != nil {
		t.Fatal(err)
	}
	ctx, hangUp := context.WithCancel(t.Context())
	served, ready := make(chan error, 1), make(chan struct{}, 1)
	go func() {
		served <- phones.Serve(ctx, device.Info{DeviceID: "a"}, func(*hubv1.ConnectResponse) error { ready <- struct{}{}; return nil })
	}()
	<-ready
	add := func() error {
		_, err := playlistServer{s.playlists, s.playback}.AddSongs(t.Context(), connect.NewRequest(&hubv1.AddSongsRequest{Playlist: "Test list", AddNowPlaying: true}))
		return err
	}
	report := func(state hubv1.PlayerState) {
		t.Helper()
		if err := phones.ReportPlayback("a", &hubv1.ReportPlaybackRequest{State: state, Provider: hubv1.Provider_PROVIDER_APPLE_MUSIC, ExternalId: "1"}); err != nil {
			t.Fatal(err)
		}
	}
	report(hubv1.PlayerState_PLAYER_STATE_STOPPED)
	if err := add(); !errors.Is(err, fault.NotReady) {
		t.Errorf("stopped: %v", err)
	}
	report(hubv1.PlayerState_PLAYER_STATE_PAUSED)
	if err := add(); err != nil {
		t.Errorf("paused: %v", err)
	}
	hangUp()
	<-served
	if err := add(); !errors.Is(err, fault.NotReady) {
		t.Errorf("after the phone left: %v", err)
	}
}

// deadlines records write deadlines set by a streaming handler.
type deadlines struct {
	*httptest.ResponseRecorder
	set chan time.Duration
}

func (d deadlines) SetWriteDeadline(at time.Time) error { d.set <- time.Until(at); return nil }

func TestStreamWritesAreBounded(t *testing.T) {
	db, phones, _ := newServices(t)
	p := pairing.New(db, "https://hub.example")
	invitation, err := p.Start()
	if err != nil {
		t.Fatal(err)
	}
	_, key, err := p.Pair(t.Context(), invitation.Code, "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	body := "\x00\x00\x00\x00\x02{}"
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/hub.v1.DeviceService/Connect", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/connect+json")
	r.Header.Set("Authorization", "Bearer "+key)
	w := deadlines{httptest.NewRecorder(), make(chan time.Duration, 10)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		Handler(Services{Devices: phones, Pairing: p}).ServeHTTP(w, r)
	}()
	check := func(what string) {
		t.Helper()
		select {
		case left := <-w.set:
			if left <= 0 || left > writeLimit {
				t.Errorf("%s: %v left", what, left)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: no deadline", what)
		}
	}
	check("the first heartbeat")
	cancel()
	check("the end of the stream")
	<-done
}
