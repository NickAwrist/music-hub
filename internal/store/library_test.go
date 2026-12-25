package store

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"modernc.org/sqlite"

	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/library"
	"github.com/NickAwrist/music-hub/internal/playlist"
	"github.com/NickAwrist/music-hub/internal/song"
)

func open(t *testing.T, path string) *Store {
	t.Helper()
	db, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func apple(id, title, artist string) song.Song {
	return song.Song{Title: title, Artist: artist, Sources: []song.Source{{Provider: song.ProviderAppleMusic, ExternalID: id}}}
}

func save(t *testing.T, db *Store, item song.Song) song.Song {
	t.Helper()
	saved, err := db.SaveSong(t.Context(), item)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func page(t *testing.T, db *Store, v library.View, offset, limit int) (titles string, p library.Page) {
	t.Helper()
	p, err := db.Library(t.Context(), v, offset, limit)
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, item := range p.Songs {
		all = append(all, item.Title)
	}
	return strings.Join(all, ", "), p
}

func TestLibraryMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	all := migrations
	defer func() { migrations = all }()
	migrations = all[:2]
	db := open(t, path)
	for _, q := range []string{
		`INSERT INTO songs VALUES ('own', 'In my own', '', '', 1, 1, ''), ('linked', 'In a linked one', '', '', 1, 1, ''),
			('both', 'In both', '', '', 1, 1, ''), ('fresh', 'Linked, not synced', '', '', 1, 1, ''), ('found', 'Only found', '', '', 1, 1, '')`,
		`INSERT INTO playlists VALUES ('p1', 'Own', 4, NULL, NULL), ('p2', 'Linked', 7, '{"LastSynced":"2026-01-02T03:04:05.123456789-08:00"}', NULL),
			('p3', 'Fresh', 1, '{"LastSynced":"0001-01-01T00:00:00Z"}', NULL)`,
		`INSERT INTO playlist_entries VALUES ('e1', 'p1', 0, 'own', 1, ''), ('e2', 'p1', 1, 'both', 1, 'kept'), ('e3', 'p1', 2, 'own', 1, ''),
			('e4', 'p2', 0, 'both', 2, ''), ('e5', 'p2', 1, 'linked', 2, ''), ('e6', 'p3', 0, 'fresh', 2, '')`,
	} {
		if _, err := db.db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	before := time.Now().Truncate(time.Millisecond)
	migrations = all
	db = open(t, path)

	synced := time.Date(2026, 1, 2, 11, 4, 5, 0, time.UTC)
	since := map[string]time.Time{}
	_, p := page(t, db, library.View{}, 0, 0)
	for _, item := range p.Songs {
		since[item.ID] = item.LibrarySince
	}
	if len(since) != 4 || p.Total != 4 {
		t.Fatalf("in the library: %v", since)
	}
	for _, songID := range []string{"linked", "both"} {
		if (since[songID].Sub(synced)).Abs() > time.Second {
			t.Errorf("%s since %v, want the sync", songID, since[songID])
		}
	}
	for _, songID := range []string{"own", "fresh"} {
		if since[songID].Before(before) || since[songID].After(time.Now()) {
			t.Errorf("%s since %v, want now", songID, since[songID])
		}
	}
	lists, err := db.Playlists(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, l := range lists {
		for _, e := range l.Entries {
			ids = append(ids, e.ID+e.Note)
		}
		if want := map[string]int64{"Own": 4, "Linked": 7, "Fresh": 1}[l.Name]; l.Revision != want || l.Cover != nil {
			t.Errorf("%s: revision %d, cover %v", l.Name, l.Revision, l.Cover)
		}
	}
	if !slices.Equal(ids, []string{"e6", "e4", "e5", "e1", "e2kept", "e3"}) {
		t.Errorf("entries: %v", ids)
	}
}

// Run it on a copy of a real database: MUSICHUB_DB_COPY=copy.db go test ./internal/store
func TestMigratingACopy(t *testing.T) {
	from := os.Getenv("MUSICHUB_DB_COPY")
	if from == "" {
		t.Skip("MUSICHUB_DB_COPY isn't set")
	}
	source, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	path := filepath.Join(t.TempDir(), "hub.db")
	copied, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(copied, source); err != nil {
		t.Fatal(err)
	}
	if err := copied.Close(); err != nil {
		t.Fatal(err)
	}

	dump := func(db *Store) map[string][]string {
		out := map[string][]string{}
		err := db.tx(t.Context(), func(tx *sql.Tx) error {
			for name, query := range map[string]string{
				"songs":     `SELECT json_array(id, title, artist, album, duration_ms, release_year, version) FROM songs ORDER BY rowid`,
				"sources":   `SELECT json_array(song_id, position, provider, external_id, album, artwork_url, detailed) FROM song_sources ORDER BY song_id, position`,
				"playlists": `SELECT json_array(id, name, revision, link, sending) FROM playlists ORDER BY id`,
				"entries":   `SELECT json_array(id, playlist_id, position, song_id, state, note) FROM playlist_entries ORDER BY playlist_id, position`,
				"devices":   `SELECT json_array(id, name, key_hash, paired_at) FROM devices ORDER BY id`,
			} {
				rows, err := texts(t.Context(), tx, query)
				if err != nil {
					return err
				}
				out[name] = rows
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	all := migrations
	defer func() { migrations = all }()
	migrations = all[:2]
	db := open(t, path)
	before := dump(db)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	migrations = all
	db = open(t, path)
	for name, rows := range dump(db) {
		if !slices.Equal(rows, before[name]) {
			t.Errorf("%s changed", name)
		}
		t.Logf("%d %s", len(rows), name)
	}
	lists, err := db.Playlists(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	in := map[string]bool{}
	for _, l := range lists {
		for _, e := range l.Entries {
			in[e.Song.ID] = true
			if e.Song.LibrarySince.IsZero() {
				t.Errorf("%s isn't in the library", e.Song.ID)
			}
		}
	}
	_, p := page(t, db, library.View{}, 0, 0)
	if p.Total != len(in) || len(p.Songs) != len(in) {
		t.Errorf("%d songs in the library, %d in playlists", p.Total, len(in))
	}
	t.Logf("%d in the library", p.Total)
}

func TestLibraryPages(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "hub.db"))
	save(t, db, apple("0", "Only found", "Nobody"))
	start := time.Now().Add(-time.Hour)
	var arrivals []library.Arrival
	for i, item := range []song.Song{
		apple("1", "élan", "Zed"), apple("2", "Zebra", "Émile"), apple("3", "Echo", "emile"), apple("4", "(Alpha)", "Bob"), apple("5", "50% off", "bob"),
	} {
		arrivals = append(arrivals, library.Arrival{SongID: save(t, db, item).ID, At: start.Add(time.Duration(i) * time.Minute)})
	}
	if _, err := db.AddToLibrary(t.Context(), arrivals); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		view          library.View
		offset, limit int
		want          string
		total         int
	}{
		{library.View{}, 0, 0, "50% off, (Alpha), Echo, Zebra, élan", 5},
		{library.View{Sort: library.SortTitle}, 0, 0, "50% off, (Alpha), Echo, élan, Zebra", 5},
		{library.View{Sort: library.SortArtist}, 0, 0, "50% off, (Alpha), Echo, Zebra, élan", 5},
		{library.View{Sort: library.SortTitle}, 0, 2, "50% off, (Alpha)", 5},
		{library.View{Sort: library.SortTitle}, 2, 2, "Echo, élan", 5},
		{library.View{Sort: library.SortTitle}, 4, 2, "Zebra", 5},
		{library.View{Sort: library.SortTitle}, 9, 2, "", 5},
		{library.View{Text: "ÉMILE z"}, 0, 0, "Zebra", 1}, // every word, in any order and field
		{library.View{Text: "emile", Sort: library.SortTitle}, 1, 1, "Zebra", 2},
		{library.View{Text: "found"}, 0, 0, "", 0},
		{library.View{Text: " % "}, 0, 0, "50% off", 1}, // nothing but punctuation is looked for as it is
		{library.View{Text: "???"}, 0, 0, "", 0},
		{library.View{Text: " "}, 0, 1, "50% off", 5},
	} {
		if got, p := page(t, db, tc.view, tc.offset, tc.limit); got != tc.want || p.Total != tc.total {
			t.Errorf("%+v from %d, %d: %q of %d, want %q of %d", tc.view, tc.offset, tc.limit, got, p.Total, tc.want, tc.total)
		}
	}
	if _, err := db.Library(t.Context(), library.View{Sort: 9}, 0, 0); !errors.Is(err, fault.InvalidRequest) {
		t.Errorf("an unknown order: %v", err)
	}
}

func TestLibraryRemoval(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "hub.db"))
	item := save(t, db, apple("1", "a", "b"))
	if _, err := db.RemoveFromLibrary(t.Context(), item.ID); !errors.Is(err, fault.NotFound) {
		t.Errorf("one that was only found: %v", err)
	}
	p := playlist.Playlist{ID: "p1", Name: "Mine", Revision: 1, Entries: []playlist.Entry{{ID: "e1", Song: item}, {ID: "e2", Song: item}}}
	kept, err := db.SavePlaylist(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	if in, err := db.RemoveFromLibrary(t.Context(), item.ID); err != nil || !slices.Equal(in, []library.Playlist{{ID: "p1", Name: "Mine"}}) {
		t.Errorf("one in a playlist: %v, %v", in, err)
	}
	if after, err := db.Playlists(t.Context()); err != nil || !reflect.DeepEqual(after, []playlist.Playlist{kept}) {
		t.Errorf("refusing changed the playlist: %+v, %v", after, err)
	}
	if err := db.DeletePlaylist(t.Context(), "p1"); err != nil {
		t.Fatal(err)
	}
	if got, _ := page(t, db, library.View{}, 0, 0); got != "a" {
		t.Errorf("deleting the playlist left %q in the library", got)
	}
	if in, err := db.RemoveFromLibrary(t.Context(), item.ID); err != nil || len(in) != 0 {
		t.Errorf("%v, %v", in, err)
	}
	if got, _ := page(t, db, library.View{}, 0, 0); got != "" {
		t.Errorf("%q is still there", got)
	}
}

// Verify library revision increments only on changes visible in library views.
func TestLibraryRevision(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "hub.db"))
	_, p := page(t, db, library.View{}, 0, 0)
	last := p.Revision
	moved := func(what string, want bool) {
		t.Helper()
		_, p := page(t, db, library.View{}, 0, 0)
		if (p.Revision > last) != want {
			t.Errorf("%s: revision %d after %d", what, p.Revision, last)
		}
		last = p.Revision
	}
	item := save(t, db, apple("1", "a", "b"))
	moved("finding a song", false)
	arrival := []library.Arrival{{SongID: item.ID, At: time.Now()}}
	if _, err := db.AddToLibrary(t.Context(), arrival); err != nil {
		t.Fatal(err)
	}
	moved("adding it", true)
	if _, err := db.AddToLibrary(t.Context(), arrival); err != nil {
		t.Fatal(err)
	}
	moved("adding it again", false)
	save(t, db, apple("1", "a", "b"))
	moved("finding it again", false)
	save(t, db, apple("1", "a", "b and c"))
	moved("another artist", true)
	if _, err := db.SetSongCover(t.Context(), item.ID, "x.jpg"); err != nil {
		t.Fatal(err)
	}
	moved("a cover", true)
	if err := db.SaveDetails(t.Context(), song.ProviderAppleMusic, []string{"1"}, []song.Song{{Artist: "b", Sources: []song.Source{
		{Provider: song.ProviderAppleMusic, ExternalID: "1", ArtworkURL: "https://art"}}}}); err != nil {
		t.Fatal(err)
	}
	moved("artwork", true)
	if _, err := db.RemoveFromLibrary(t.Context(), item.ID); err != nil {
		t.Fatal(err)
	}
	moved("removing it", true)
}

func TestRecognize(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "hub.db"))
	known := save(t, db, apple("1", "Known", "Someone"))
	memo := song.LibrarySong{Title: "Voice memo", Artist: "Me", Album: "Memos", Duration: time.Minute}
	old := save(t, db, memo.Song(song.ProviderAppleMusic)) // from a playlist read by an app that sent no ids

	read := func(songs ...song.LibrarySong) []string {
		t.Helper()
		all, err := db.Recognize(t.Context(), song.ProviderAppleMusic, songs)
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]string, len(all))
		for i, item := range all {
			ids[i] = item.ID
		}
		return ids
	}
	catalog := song.LibrarySong{ExternalID: "1", LibraryID: "L1", Title: "Known, by another name"}
	memo.LibraryID = "L2"
	elsewhere := memo
	elsewhere.LibraryID, elsewhere.Album = "L3", "Other memos"
	first := read(catalog, memo, elsewhere, catalog)
	if first[0] != known.ID || first[1] != old.ID || first[2] == old.ID || first[3] != known.ID {
		t.Errorf("%v, want %s and %s known, and a new one", first, known.ID, old.ID)
	}
	catalog.ExternalID = ""             // Catalog track removed from Apple Music.
	memo.Title = "Renamed on the phone" // Same upload matched by library_id.
	if again := read(catalog, memo, elsewhere); !slices.Equal(again, first[:3]) {
		t.Errorf("read again: %v, want %v", again, first[:3])
	}
	if s, err := db.Song(t.Context(), known.ID); err != nil || s.Title != "Known" {
		t.Errorf("the phone's words replaced the hub's: %+v, %v", s, err)
	}
	if other := read(song.LibrarySong{ExternalID: "2", LibraryID: "L4", Title: "Known", Artist: "Someone"}); other[0] == known.ID {
		t.Error("another recording in the catalog is another song")
	}
}

// Without library IDs, uploads match only when title, artist, album, and duration match.
func TestUploadsStayApart(t *testing.T) {
	tagged := song.LibrarySong{Title: "Track", Artist: "A & B", Album: "Mine", Duration: time.Minute}
	untagged := song.LibrarySong{Title: "Recording 1", Duration: time.Minute}
	with := func(l song.LibrarySong, change func(*song.LibrarySong)) song.LibrarySong { change(&l); return l }
	for name, tc := range map[string]struct {
		a, b song.LibrarySong
		same bool
	}{
		"itself":              {tagged, tagged, true},
		"without an artist":   {untagged, untagged, true},
		"by various artists":  {with(untagged, func(l *song.LibrarySong) { l.Artist = "Various Artists" }), with(untagged, func(l *song.LibrarySong) { l.Artist = "Various Artists" }), true},
		"remastered":          {tagged, with(tagged, func(l *song.LibrarySong) { l.Title = "Track (Remastered)" }), false},
		"clean and explicit":  {with(tagged, func(l *song.LibrarySong) { l.Title = "Track (Clean)" }), with(tagged, func(l *song.LibrarySong) { l.Title = "Track (Explicit)" }), false},
		"another guest":       {with(tagged, func(l *song.LibrarySong) { l.Title = "Track (feat. C)" }), with(tagged, func(l *song.LibrarySong) { l.Title = "Track (feat. D)" }), false},
		"one artist the same": {tagged, with(tagged, func(l *song.LibrarySong) { l.Artist = "A & C" }), false},
		"only symbols":        {with(untagged, func(l *song.LibrarySong) { l.Title = "???" }), with(untagged, func(l *song.LibrarySong) { l.Title = "!!!" }), false},
	} {
		t.Run(name, func(t *testing.T) {
			db := open(t, filepath.Join(t.TempDir(), "hub.db"))
			got, err := db.Recognize(t.Context(), song.ProviderAppleMusic, []song.LibrarySong{tc.a, tc.b})
			if err != nil || (got[0].ID == got[1].ID) != tc.same {
				t.Fatalf("without ids: %+v, %v", got, err)
			}
			// Distinct library IDs stay separate even with identical metadata; the first
			// claims the existing upload record that had no library_id.
			tc.a.LibraryID, tc.b.LibraryID = "L1", "L2"
			withIDs, err := db.Recognize(t.Context(), song.ProviderAppleMusic, []song.LibrarySong{tc.a, tc.b})
			if err != nil || withIDs[0].ID != got[0].ID || withIDs[1].ID == withIDs[0].ID {
				t.Errorf("with ids: %+v, %v, first known as %s", withIDs, err, got[0].ID)
			}
		})
	}
}

// A song that was an upload, or read before Apple had matched it, can be played
// once the phone knows its catalog id.
func TestCatalogIDComesLater(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "hub.db"))
	service := library.New(db, song.NewFinder(nil, db), nil, song.NewDetails(nil, db))
	l := song.LibrarySong{Title: "Track", Album: "Mine", LibraryID: "L1"}
	first, _, err := service.Import(t.Context(), song.ProviderAppleMusic, []song.LibrarySong{l})
	if err != nil {
		t.Fatal(err)
	}
	_, before := page(t, db, library.View{}, 0, 0)
	l.ExternalID = "1"
	for range 2 {
		got, added, err := service.Import(t.Context(), song.ProviderAppleMusic, []song.LibrarySong{l})
		if err != nil || added != 0 || got[0].ID != first[0].ID || got[0].ExternalID(song.ProviderAppleMusic) != "1" {
			t.Fatalf("%+v, %d added, %v", got, added, err)
		}
	}
	if _, after := page(t, db, library.View{}, 0, 0); after.Revision != before.Revision+1 {
		t.Errorf("revision %d after %d", after.Revision, before.Revision)
	}
	if ids, err := db.Undetailed(t.Context(), song.ProviderAppleMusic, 9); err != nil || !slices.Equal(ids, []string{"1"}) {
		t.Errorf("to look up: %v, %v", ids, err)
	}
}

func TestImportIsOneStep(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "hub.db"))
	service := library.New(db, song.NewFinder(nil, db), nil, song.NewDetails(nil, db))
	var songs []song.LibrarySong
	for i := range 20 {
		songs = append(songs, song.LibrarySong{ExternalID: strconv.Itoa(i), Title: "Song"})
	}

	if _, err := db.db.ExecContext(t.Context(), `CREATE TRIGGER stop BEFORE UPDATE OF library_since ON songs BEGIN SELECT RAISE(ABORT, 'stopped'); END`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.Import(t.Context(), song.ProviderAppleMusic, songs); err == nil {
		t.Fatal("the import wasn't stopped")
	}
	if _, err := db.SongBySource(t.Context(), song.ProviderAppleMusic, "0"); !errors.Is(err, fault.NotFound) {
		t.Errorf("a stopped import left a song behind: %v", err)
	}
	if _, err := db.db.ExecContext(t.Context(), `DROP TRIGGER stop`); err != nil {
		t.Fatal(err)
	}

	// The same songs sent many times at once are new once.
	var total atomic.Int64
	var wait sync.WaitGroup
	for range 20 {
		wait.Go(func() {
			_, added, err := service.Import(t.Context(), song.ProviderAppleMusic, songs)
			if err != nil {
				t.Error(err)
			}
			total.Add(int64(added))
		})
	}
	wait.Wait()
	if total.Load() != 20 {
		t.Errorf("%d songs were new, want 20", total.Load())
	}

	item := save(t, db, apple("x", "Asked for twice", ""))
	got, err := service.Add(t.Context(), []song.Request{{ID: item.ID}, {ID: item.ID}})
	if err != nil || got[0].AlreadyThere || !got[1].AlreadyThere {
		t.Errorf("%+v, %v", got, err)
	}
}

// Once online artwork arrives, clear the uploaded cover so Sweep can remove it.
func TestArtworkReplacesTheCover(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "hub.db"))
	artwork := []song.Source{{Provider: song.ProviderAppleMusic, ExternalID: "1", ArtworkURL: "https://art"}}
	for name, arrive := range map[string]func() error{
		"looked up": func() error {
			return db.SaveDetails(t.Context(), song.ProviderAppleMusic, []string{"1"}, []song.Song{{Sources: artwork}})
		},
		"found by a search": func() error {
			_, err := db.SaveSong(t.Context(), song.Song{Title: "a", Sources: artwork})
			return err
		},
	} {
		item := save(t, db, apple("1", "a", "")) // without artwork
		if _, err := db.SetSongCover(t.Context(), item.ID, "x.jpg"); err != nil {
			t.Fatal(err)
		}
		if err := arrive(); err != nil {
			t.Fatal(err)
		}
		if used, err := db.CoversInUse(t.Context()); err != nil || len(used) != 0 {
			t.Errorf("%s: still in use: %v, %v", name, used, err)
		}
		if _, err := db.db.ExecContext(t.Context(), `UPDATE songs SET cover = ''`); err != nil {
			t.Fatal(err)
		}
	}
}

var picked atomic.Int64

func init() {
	sqlite.MustRegisterScalarFunction("picked", 1, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
		picked.Add(1)
		return int64(1), nil
	})
}

// Choosing and sorting is the slow part with a big library.
func TestSongsAreChosenOnce(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "hub.db"))
	for i := range 5 {
		save(t, db, apple(strconv.Itoa(i), "a", ""))
	}
	picked.Store(0)
	if err := db.tx(t.Context(), func(tx *sql.Tx) error {
		all, err := songs(t.Context(), tx, "FROM songs WHERE picked(id)")
		if len(all) != 5 || len(all[4].Sources) != 1 {
			t.Errorf("%+v", all)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if picked.Load() != 5 {
		t.Errorf("looked at %d songs, want 5", picked.Load())
	}
}

func TestCoversInUse(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "hub.db"))
	upload := save(t, db, song.Song{Title: "Upload"})
	if s, err := db.SetSongCover(t.Context(), upload.ID, "song.jpg"); err != nil || s.Cover != "song.jpg" {
		t.Fatalf("%+v, %v", s, err)
	}
	if _, err := db.SetSongCover(t.Context(), upload.ID, "other.jpg"); !errors.Is(err, fault.AlreadyExists) {
		t.Errorf("a second cover: %v", err)
	}
	online := apple("1", "Online", "")
	online.Sources[0].ArtworkURL = "https://art"
	if _, err := db.SetSongCover(t.Context(), save(t, db, online).ID, "other.jpg"); !errors.Is(err, fault.AlreadyExists) {
		t.Errorf("a song with artwork: %v", err)
	}
	for _, p := range []playlist.Playlist{{ID: "p1", Name: "a", Cover: &playlist.Cover{Image: "list.jpg"}}, {ID: "p2", Name: "b", Cover: &playlist.Cover{Song: &upload}}} {
		if _, err := db.SavePlaylist(t.Context(), p); err != nil {
			t.Fatal(err)
		}
	}
	lists, err := db.Playlists(t.Context())
	if err != nil || lists[0].Cover.Image != "list.jpg" || lists[1].Cover.Song.Cover != "song.jpg" {
		t.Errorf("%+v, %v", lists, err)
	}
	if used, err := db.CoversInUse(t.Context()); err != nil || !slices.Equal(used, []string{"list.jpg", "song.jpg"}) {
		t.Errorf("%v, %v", used, err)
	}
}
