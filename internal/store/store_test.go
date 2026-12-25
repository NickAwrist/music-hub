package store

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/playlist"
	"github.com/NickAwrist/music-hub/internal/song"
)

func TestSongsAndPlaylistsSurviveARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	reprise := song.Song{Title: "Reprise", Artist: "Joe Hisaishi", Album: "Spirited Away", Duration: 293600 * time.Millisecond, ReleaseYear: 2001,
		Sources: []song.Source{{Provider: song.ProviderAppleMusic, ExternalID: "883501745", Album: "Spirited Away", ArtworkURL: "https://art"}}}
	saved, err := db.SaveSong(t.Context(), reprise)
	if err != nil || saved.ID == "" {
		t.Fatalf("%+v, %v", saved, err)
	}
	if again, err := db.SaveSong(t.Context(), reprise); err != nil || again.ID != saved.ID {
		t.Errorf("the same song got a new id: %v, %v", again.ID, err)
	}
	upload, err := db.SaveSong(t.Context(), song.Song{Title: "Upload"})
	if err != nil {
		t.Fatal(err)
	}
	want := playlist.Playlist{ID: "list_1", Name: "Focus", Revision: 3,
		Entries: []playlist.Entry{
			{ID: "e1", Song: saved, State: playlist.EntrySynced},
			{ID: "e2", Song: upload, State: playlist.EntryHubOnly, Note: "note"},
			{ID: "e3", Song: saved, State: playlist.EntryPending},
		},
		Link: &playlist.Link{Provider: song.ProviderAppleMusic, ExternalID: "p.1", ExternalName: "Mix", LastSynced: time.Unix(5, 0).UTC(),
			Agreed: []playlist.Agreed{{Song: song.LibrarySong{ExternalID: "883501745", Title: "Reprise"}, EntryID: "e1"}}},
	}
	kept, err := db.SavePlaylist(t.Context(), want)
	if err != nil {
		t.Fatal(err)
	}
	for i := range want.Entries { // Saving a playlist adds its songs to the library.
		if want.Entries[i].Song.LibrarySince = kept.Entries[i].Song.LibrarySince; want.Entries[i].Song.LibrarySince.IsZero() {
			t.Errorf("%s isn't in the library", want.Entries[i].Song.Title)
		}
	}
	saved = want.Entries[0].Song
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	if db, err = Open(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := db.Playlists(t.Context())
	if err != nil || len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("got %+v, %v\nwant %+v", got, err, want)
	}
	if found, err := db.SongBySource(t.Context(), song.ProviderAppleMusic, "883501745"); err != nil || !reflect.DeepEqual(found, saved) {
		t.Errorf("by source: %+v, %v", found, err)
	}
	if err := db.DeletePlaylist(t.Context(), "list_1"); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.Playlists(t.Context()); len(got) != 0 {
		t.Errorf("still there: %+v", got)
	}
	if _, err := db.Song(t.Context(), "nope"); !errors.Is(err, fault.NotFound) {
		t.Errorf("err = %v", err)
	}
}

func TestOldDatabaseIsKeptAndBroughtUpToDate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a ?#%hub.db")
	all := migrations
	defer func() { migrations = all }()
	migrations = all[:1]
	db, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO songs VALUES ('s1', 'Experience', 'Players', 'Album', 1000, 2013, '')`,
		`INSERT INTO song_sources VALUES ('s1', 0, 1, '11', 'Album', 'https://old')`,
		`INSERT INTO playlists VALUES ('p1', 'Mine', 4, NULL)`,
		`INSERT INTO playlist_entries VALUES ('e1', 'p1', 0, 's1', 1, '')`,
	} {
		if _, err := db.db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	migrations = all
	if db, err = Open(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	if got, err := db.Playlists(t.Context()); err != nil || len(got) != 1 || len(got[0].Entries) != 1 || got[0].Entries[0].Song.Title != "Experience" {
		t.Fatalf("%+v, %v", got, err)
	}
	if ids, err := db.Undetailed(t.Context(), song.ProviderAppleMusic, 10); err != nil || !slices.Equal(ids, []string{"11"}) {
		t.Errorf("older songs should be looked up once: %v, %v", ids, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if db, err = Open(t.Context(), path); err != nil { // nothing to do, so no other copy
		t.Fatal(err)
	}
	defer db.Close()

	files, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	var copies []string
	for _, f := range files {
		if strings.Contains(f.Name(), ".v1-") {
			copies = append(copies, filepath.Join(filepath.Dir(path), f.Name()))
		}
	}
	if len(copies) != 1 {
		t.Fatalf("copies: %v", copies)
	}
	migrations = all[:1]
	old, err := Open(t.Context(), copies[0])
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	var name string
	if err := old.db.QueryRowContext(t.Context(), `SELECT name FROM playlists`).Scan(&name); err != nil || name != "Mine" {
		t.Errorf("the copy holds %q, %v", name, err)
	}
}

func TestDetails(t *testing.T) {
	db, err := Open(t.Context(), filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	source := func(id string) []song.Source {
		return []song.Source{{Provider: song.ProviderAppleMusic, ExternalID: id}}
	}
	known, err := db.SaveSong(t.Context(), song.Song{Title: "Known here", Artist: "Players", Sources: source("1")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SaveSong(t.Context(), song.Song{Title: "Gone", Artist: "Someone", Sources: source("2")}); err != nil {
		t.Fatal(err)
	}
	complete := song.Song{Title: "Complete", Sources: []song.Source{{Provider: song.ProviderAppleMusic, ExternalID: "3", ArtworkURL: "https://art"}}}
	if _, err := db.SaveSong(t.Context(), complete); err != nil {
		t.Fatal(err)
	}
	p := playlist.Playlist{ID: "p1", Name: "Mine", Revision: 4, Entries: []playlist.Entry{{ID: "e1", Song: known}, {ID: "e2", Song: known}}}
	if _, err := db.SavePlaylist(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	ids, err := db.Undetailed(t.Context(), song.ProviderAppleMusic, 10)
	if err != nil || !slices.Equal(ids, []string{"1", "2"}) {
		t.Fatalf("%v, %v", ids, err)
	}
	found := song.Song{Title: "Known there", Artist: "Composer, Players", Album: "Album", ReleaseYear: 2013,
		Sources: []song.Source{{Provider: song.ProviderAppleMusic, ExternalID: "1", Album: "Album", ArtworkURL: "https://art"}}}
	if err := db.SaveDetails(t.Context(), song.ProviderAppleMusic, ids, []song.Song{found}); err != nil {
		t.Fatal(err)
	}
	if ids, err = db.Undetailed(t.Context(), song.ProviderAppleMusic, 10); err != nil || len(ids) != 0 {
		t.Errorf("would look up %v again, %v", ids, err)
	}
	all, err := db.Playlists(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	found.ID, found.Title, found.LibrarySince = known.ID, "Known here", all[0].Entries[1].Song.LibrarySince
	if all[0].Revision != 5 || !reflect.DeepEqual(all[0].Entries[1].Song, found) {
		t.Errorf("revision %d, %+v", all[0].Revision, all[0].Entries[1].Song)
	}
	p.Revision = 5 // Stale revision read before SaveDetails incremented it.
	if _, err := db.SavePlaylist(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if all, _ = db.Playlists(t.Context()); all[0].Revision != 6 {
		t.Errorf("revision %d, want 6", all[0].Revision)
	}
}

func TestEveryConnectionKeepsReferencesWhole(t *testing.T) {
	db, err := Open(t.Context(), filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.db.SetMaxIdleConns(0) // so the next query opens a new connection
	var on, wait int
	if err := db.db.QueryRowContext(t.Context(), "PRAGMA foreign_keys").Scan(&on); err != nil || on != 1 {
		t.Errorf("foreign keys: %d, %v", on, err)
	}
	if err := db.db.QueryRowContext(t.Context(), "PRAGMA busy_timeout").Scan(&wait); err != nil || wait != 5000 {
		t.Errorf("busy timeout: %d, %v", wait, err)
	}
}
