package rpc

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/client"
	"github.com/NickAwrist/music-hub/internal/cover"
	"github.com/NickAwrist/music-hub/internal/device"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/library"
	"github.com/NickAwrist/music-hub/internal/pairing"
	"github.com/NickAwrist/music-hub/internal/playlist"
	"github.com/NickAwrist/music-hub/internal/song"
)

func picture(t *testing.T, shade uint8) []byte {
	t.Helper()
	m := image.NewGray(image.Rect(0, 0, 4, 4))
	m.Set(0, 0, color.Gray{Y: shade})
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestImportListAndRemove(t *testing.T) {
	_, _, services := newServices(t)
	s := libraryServer{services.library, services.playback}
	added := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	send := func(songs ...*hubv1.LibrarySong) *hubv1.ImportSongsResponse {
		t.Helper()
		answer, err := s.ImportSongs(t.Context(), connect.NewRequest(&hubv1.ImportSongsRequest{Songs: songs}))
		if err != nil {
			t.Fatal(err)
		}
		return answer.Msg
	}
	var batch []*hubv1.LibrarySong
	for i := range 499 {
		batch = append(batch, &hubv1.LibrarySong{CatalogId: fmt.Sprint(1000 + i), LibraryId: fmt.Sprint("L", i), Title: fmt.Sprintf("Song %03d", i), AddedAt: timestamppb.New(added.AddDate(0, 0, i))})
	}
	batch = append(batch, batch[0])
	first := send(batch...)
	if first.AddedCount != 499 || len(first.Songs) != 500 || first.Songs[499].Id != first.Songs[0].Id || !first.Songs[0].InLibrarySince.AsTime().Equal(added) {
		t.Errorf("%d added, %d back, first %v", first.AddedCount, len(first.Songs), first.Songs[0])
	}
	if again := send(batch...); again.AddedCount != 0 {
		t.Errorf("%d added again", again.AddedCount)
	}
	late := send(&hubv1.LibrarySong{Title: "From the future", AddedAt: timestamppb.New(time.Now().AddDate(1, 0, 0))}).Songs[0]
	if late.InLibrarySince.AsTime().After(time.Now()) {
		t.Errorf("added at %v", late.InLibrarySince.AsTime())
	}
	if _, err := s.ImportSongs(t.Context(), connect.NewRequest(&hubv1.ImportSongsRequest{Songs: make([]*hubv1.LibrarySong, library.MaxImport+1)})); !errors.Is(err, fault.InvalidRequest) {
		t.Errorf("too many: %v", err)
	}

	var titles []string
	view := &hubv1.LibraryView{Sort: hubv1.LibrarySort_LIBRARY_SORT_TITLE, Text: "song"}
	for {
		page, err := s.ListSongs(t.Context(), connect.NewRequest(&hubv1.ListSongsRequest{View: view, Offset: int32(len(titles)), Limit: 200}))
		if err != nil || page.Msg.TotalCount != 499 {
			t.Fatalf("%v, %v", page, err)
		}
		if len(page.Msg.Songs) == 0 {
			break
		}
		for _, item := range page.Msg.Songs {
			titles = append(titles, item.Title)
		}
	}
	if len(titles) != 499 || !slices.IsSorted(titles) || len(slices.Compact(titles)) != 499 {
		t.Errorf("%d titles over the pages", len(titles))
	}

	for _, name := range []string{"One", "Two"} {
		if _, err := services.playlists.Create(t.Context(), name); err != nil {
			t.Fatal(err)
		}
		if _, _, err := services.playlists.Add(t.Context(), name, []song.Request{{ID: late.Id}}); err != nil {
			t.Fatal(err)
		}
	}
	remove := func() error {
		_, err := s.RemoveFromLibrary(t.Context(), connect.NewRequest(&hubv1.RemoveFromLibraryRequest{SongId: late.Id}))
		return err
	}
	err := remove()
	if f := fault.From("", err); f.Reason != fault.NotReady || !strings.HasSuffix(f.Message, ": One, Two.") {
		t.Errorf("removing a song in playlists: %v", err)
	}
	in, err := s.GetSong(t.Context(), connect.NewRequest(&hubv1.GetSongRequest{SongId: late.Id}))
	if err != nil || len(in.Msg.Playlists) != 2 || in.Msg.Playlists[1].Name != "Two" {
		t.Errorf("%v, %v", in, err)
	}
	for _, name := range []string{"One", "Two"} {
		if err := services.playlists.Delete(t.Context(), name); err != nil {
			t.Fatal(err)
		}
	}
	if err := remove(); err != nil {
		t.Error(err)
	}
}

// Verify PlayLibrary starts at the requested song and continues in view order.
func TestPlayLibrary(t *testing.T) {
	_, _, s := newServices(t)
	var songs []song.LibrarySong
	for _, title := range []string{"c", "a", "b"} {
		songs = append(songs, song.LibrarySong{ExternalID: title, Title: title})
	}
	songs = append(songs, song.LibrarySong{Title: "aa, an upload"}, song.LibrarySong{Title: "0, an upload"})
	kept, _, err := s.library.Import(t.Context(), song.ProviderAppleMusic, songs)
	if err != nil {
		t.Fatal(err)
	}
	view := &hubv1.LibraryView{Sort: hubv1.LibrarySort_LIBRARY_SORT_TITLE}
	play := func(songID string) (*hubv1.PlayResponse, error) {
		answer, err := s.PlayLibrary(t.Context(), connect.NewRequest(&hubv1.PlayLibraryRequest{View: view, StartSongId: songID}))
		if err != nil {
			return nil, err
		}
		return answer.Msg, nil
	}
	if got, err := play(kept[2].ID); err != nil || got.Song.Title != "b" || len(got.Skipped) != 0 {
		t.Errorf("from b: %v, %v", got, err)
	}
	if got, err := play(kept[3].ID); err != nil || got.Song.Title != "b" || len(got.Skipped) != 1 {
		t.Errorf("from an upload: %v, %v", got, err)
	}
	if got, err := play(""); err != nil || got.Song.Title != "a" {
		t.Errorf("from the first: %v, %v", got, err)
	}
	view.Text = "upload"
	if got, err := play(kept[4].ID); err != nil || got.Song != nil || got.Message == "" || len(got.Skipped) != 0 {
		t.Errorf("only uploads: %v, %v", got, err)
	}
	view.Text = "c"
	if _, err := play(kept[2].ID); !errors.Is(err, fault.NotFound) {
		t.Errorf("a song that isn't in the view: %v", err)
	}
}

func TestCoversOverHTTP(t *testing.T) {
	db, phones, s := newServices(t)
	log := capture(t)
	p := pairing.New(db, "https://hub.example")
	invitation, err := p.Start()
	if err != nil {
		t.Fatal(err)
	}
	_, key, err := p.Pair(t.Context(), invitation.Code, "")
	if err != nil {
		t.Fatal(err)
	}
	covers, err := cover.NewStore(t.TempDir(), db)
	if err != nil {
		t.Fatal(err)
	}
	finder := song.NewFinder(nil, db)
	server := httptest.NewServer(Handler(Services{
		Finder: finder, Playback: s.playback, Playlists: playlist.New(db, finder, db, device.NewLibrary(phones), song.NewDetails(nil, db), covers), Library: library.New(db, finder, covers, song.NewDetails(nil, db)),
		Covers: covers, Devices: phones, Pairing: p, LocalKey: "the-local-key",
	}))
	defer server.Close()
	hub := client.New(server.URL, key)
	get := func(path, key string) *http.Response {
		t.Helper()
		r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		w, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = w.Body.Close() })
		return w
	}
	if _, err := hub.CreatePlaylist(t.Context(), connect.NewRequest(&hubv1.CreatePlaylistRequest{Name: "Test list"})); err != nil {
		t.Fatal(err)
	}
	set := func(r *hubv1.SetPlaylistCoverRequest) *hubv1.PlaylistCover {
		t.Helper()
		r.Playlist = "Test list"
		answer, err := hub.SetPlaylistCover(t.Context(), connect.NewRequest(r))
		if err != nil {
			t.Fatal(err)
		}
		return answer.Msg.Playlist.Cover
	}
	first := set(&hubv1.SetPlaylistCoverRequest{Cover: &hubv1.SetPlaylistCoverRequest_Image{Image: picture(t, 1)}}).Url
	if w := get(first, key); w.StatusCode != http.StatusOK || w.Header.Get("Content-Type") != "image/png" || !strings.Contains(w.Header.Get("Cache-Control"), "private") {
		t.Errorf("%d, %v", w.StatusCode, w.Header)
	}
	for _, wrong := range []string{"", "a-wrong-key"} {
		if w := get(first, wrong); w.StatusCode != http.StatusUnauthorized {
			t.Errorf("with key %q: %d", wrong, w.StatusCode)
		}
	}
	second := set(&hubv1.SetPlaylistCoverRequest{Cover: &hubv1.SetPlaylistCoverRequest_Image{Image: picture(t, 2)}}).Url
	if _, err := hub.SetPlaylistCover(t.Context(), connect.NewRequest(&hubv1.SetPlaylistCoverRequest{Playlist: "Test list", Cover: &hubv1.SetPlaylistCoverRequest_Automatic{}})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("not automatic: %v", err)
	}
	if w := get(second, key); w.StatusCode != http.StatusOK {
		t.Errorf("not automatic took the cover away: %d", w.StatusCode)
	}
	log.Reset()
	if w := get(first, key); second == first || w.StatusCode != http.StatusNotFound {
		t.Errorf("the replaced image: %s, then %s, %d", first, second, w.StatusCode)
	}
	if n := strings.Count(log.String(), "msg=failed"); n != 1 || strings.Contains(log.String(), key) {
		t.Errorf("logged %d times", n)
	}

	// Upload a song cover, assign it as a playlist cover, and verify deleting the playlist keeps the song cover.
	sent, err := hub.ImportSongs(t.Context(), connect.NewRequest(&hubv1.ImportSongsRequest{Songs: []*hubv1.LibrarySong{{Title: "Upload", LibraryId: "L1"}}}))
	if err != nil {
		t.Fatal(err)
	}
	upload := sent.Msg.Songs[0].Id
	withCover, err := hub.SetSongCover(t.Context(), connect.NewRequest(&hubv1.SetSongCoverRequest{SongId: upload, Image: picture(t, 3)}))
	if err != nil || withCover.Msg.Song.CoverUrl == "" {
		t.Fatalf("%v, %v", withCover, err)
	}
	if _, err := hub.AddSongs(t.Context(), connect.NewRequest(&hubv1.AddSongsRequest{Playlist: "Test list", Songs: []*hubv1.PlaySongRequest{{Target: &hubv1.PlaySongRequest_SongId{SongId: upload}}}})); err != nil {
		t.Fatal(err)
	}
	if c := set(&hubv1.SetPlaylistCoverRequest{Cover: &hubv1.SetPlaylistCoverRequest_SongId{SongId: upload}}); c.SongId != upload || c.Url != withCover.Msg.Song.CoverUrl {
		t.Errorf("%v", c)
	}
	if w := get(second, key); w.StatusCode != http.StatusNotFound {
		t.Errorf("the playlist's old image is still there: %d", w.StatusCode)
	}
	if _, err := hub.DeletePlaylist(t.Context(), connect.NewRequest(&hubv1.DeletePlaylistRequest{Playlist: "Test list"})); err != nil {
		t.Fatal(err)
	}
	if w := get(withCover.Msg.Song.CoverUrl, key); w.StatusCode != http.StatusOK {
		t.Errorf("deleting the playlist took the song's cover: %d", w.StatusCode)
	}
}
