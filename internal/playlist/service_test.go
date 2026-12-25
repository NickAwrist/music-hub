package playlist

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/song"
)

// shelf is an in-memory song/playlist store and stub Resolver where query.Title is the Apple ID.
type shelf struct {
	mu        sync.Mutex
	songs     map[string]song.Song
	playlists map[string]Playlist
}

func (s *shelf) SaveSong(_ context.Context, item song.Song) (song.Song, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item.ID = "song-" + item.Title
	s.songs[item.ID] = item
	return item, nil
}

func (s *shelf) SongBySource(_ context.Context, p song.Provider, externalID string) (song.Song, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range s.songs {
		if item.ExternalID(p) == externalID {
			return item, nil
		}
	}
	return song.Song{}, fault.NotFound
}

func (s *shelf) Resolve(ctx context.Context, r song.Request) (song.Resolution, error) {
	switch r.Query.Title {
	case "unsure":
		return song.Resolution{Choices: []song.Match{{Song: song.Song{Title: "a"}}, {Song: song.Song{Title: "b"}}}}, nil
	case "missing":
		return song.Resolution{}, nil
	case "file":
		found, err := s.SaveSong(ctx, song.Song{Title: "file", Sources: []song.Source{{Provider: song.ProviderLocalFile, ExternalID: "f1"}}})
		return song.Resolution{Song: &found}, err
	}
	found, err := s.SaveSong(ctx, item(r.Query.Title).Song(song.ProviderAppleMusic))
	return song.Resolution{Song: &found}, err
}

func (s *shelf) Playlists(context.Context) ([]Playlist, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var all []Playlist
	for _, p := range s.playlists {
		p.Entries = slices.Clone(p.Entries)
		if p.Link != nil {
			link := *p.Link
			p.Link = &link
		}
		all = append(all, p)
	}
	return all, nil
}

func (s *shelf) SavePlaylist(_ context.Context, p Playlist) (Playlist, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.playlists[p.ID] = p
	return p, nil
}

func (s *shelf) Recognize(ctx context.Context, p song.Provider, songs []song.LibrarySong) ([]song.Song, error) {
	var all []song.Song
	for _, l := range songs {
		item, err := s.SongBySource(ctx, p, l.ExternalID)
		if l.ExternalID == "" || err != nil {
			item, err = s.SaveSong(ctx, l.Song(p))
		}
		if err != nil {
			return nil, err
		}
		all = append(all, item)
	}
	return all, nil
}

func (s *shelf) Keep(image []byte, use func(string) error) error { return use(string(image)) }

func (s *shelf) Sweep(context.Context) error { return nil }

func (s *shelf) DeletePlaylist(_ context.Context, id string) error {
	delete(s.playlists, id)
	return nil
}

var errLost = fault.New(fault.PhoneNoAnswer, "test", "No answer.")

// phoneLibrary simulates a single phone library playlist ("lib") and tracks per-command outcomes.
type phoneLibrary struct {
	songs     []song.LibrarySong
	made      int
	adds      int
	partial   bool // reads return only the first song
	partialTo int  // reads return only this many songs, if set
	mute      bool // changes are made but the answer is lost
	asleep    bool
	slow      time.Duration   // how long each song takes to add
	wait      time.Duration   // how long the hub waits for an answer
	refused   map[string]bool // ids that Apple won't add
	renames   bool            // stores added songs under a different external ID and title
	coming    []arrival
	outcomes  map[string]*outcome
	woken     int
}

type outcome struct{ at time.Time }

// arrival represents a track scheduled to appear in the library at timestamp at.
type arrival struct {
	song song.LibrarySong
	at   time.Time
}

func (l *phoneLibrary) catchUp() {
	for len(l.coming) > 0 && !time.Now().Before(l.coming[0].at) {
		l.songs = append(l.songs, l.coming[0].song)
		l.coming = l.coming[1:]
	}
}

func (l *phoneLibrary) Wake() { l.woken++ }

func (l *phoneLibrary) Provider() song.Provider { return song.ProviderAppleMusic }

func (l *phoneLibrary) WhyNot(doing string, _ Link) string {
	return "Apple doesn't allow " + doing + " it."
}

func (l *phoneLibrary) Outcome(_ context.Context, commandID string) (Contents, error) {
	switch o := l.outcomes[commandID]; {
	case l.asleep:
		return Contents{}, fault.New(fault.PhoneAsleep, "test", "Asleep.")
	case o == nil:
		return Contents{}, fault.New(fault.PhoneRefused, "test", "Too late.")
	case time.Now().Before(o.at) || l.mute:
		return Contents{}, errLost
	default:
		return l.Read(context.Background(), "lib")
	}
}

func item(id string) song.LibrarySong {
	return song.LibrarySong{ExternalID: id, Title: id, Artist: "Artist " + id, Duration: time.Minute}
}

func (l *phoneLibrary) Playlists(context.Context) ([]LibraryPlaylist, error) {
	if l.made == 0 {
		return nil, nil
	}
	return []LibraryPlaylist{{ExternalID: "lib", Name: "Mix"}}, nil
}

func (l *phoneLibrary) Read(context.Context, string) (Contents, error) {
	if l.asleep {
		return Contents{}, fault.New(fault.PhoneAsleep, "test", "Asleep.")
	}
	l.catchUp()
	c := Contents{Playlist: LibraryPlaylist{ExternalID: "lib", Name: "Mix"}, Songs: slices.Clone(l.songs), Complete: !l.partial}
	if l.partial {
		c.Songs = c.Songs[:1]
	}
	if l.partialTo > 0 {
		c.Songs, c.Complete = c.Songs[:l.partialTo], false
	}
	return c, nil
}

func (l *phoneLibrary) Create(ctx context.Context, commandID, _ string) (Contents, error) {
	l.made++
	return l.Add(ctx, commandID, "lib", nil)
}

func (l *phoneLibrary) Add(ctx context.Context, commandID, _ string, ids []string) (Contents, error) {
	if len(ids) > 0 {
		l.adds++
	}
	l.catchUp()
	at := time.Now()
	for _, id := range ids {
		at = at.Add(l.slow)
		added := item(id)
		if l.renames {
			added.ExternalID, added.Title = "other-"+id, "Other "+id
		}
		if !l.refused[id] {
			l.coming = append(l.coming, arrival{added, at})
		}
	}
	l.outcomes[commandID] = &outcome{at: at}
	if left := time.Until(at); left > l.wait {
		time.Sleep(l.wait)
		return Contents{}, errLost
	} else if left > 0 {
		time.Sleep(left)
	}
	l.catchUp()
	if l.mute {
		return Contents{}, errLost
	}
	return l.Read(ctx, "lib")
}

func (l *phoneLibrary) ids() string {
	l.catchUp()
	var ids []string
	for _, s := range l.songs {
		ids = append(ids, s.ExternalID)
	}
	return strings.Join(ids, " ")
}

func setup(librarySongs ...string) (*Service, *phoneLibrary) {
	store := &shelf{songs: map[string]song.Song{}, playlists: map[string]Playlist{}}
	l := &phoneLibrary{outcomes: map[string]*outcome{}, refused: map[string]bool{}}
	for _, id := range librarySongs {
		l.songs = append(l.songs, item(id))
	}
	return New(store, store, store, l, l, store), l
}

func want(t *testing.T, s *Service, ref, titles string) Playlist {
	t.Helper()
	p, err := s.Get(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range p.Entries {
		got = append(got, e.Song.Title+map[EntryState]string{EntryPending: "?", EntryHubOnly: "!"}[e.State])
	}
	if strings.Join(got, " ") != titles {
		t.Fatalf("hub list is %q, want %q", strings.Join(got, " "), titles)
	}
	return p
}

func requests(titles ...string) []song.Request {
	var out []song.Request
	for _, title := range titles {
		out = append(out, song.Request{Query: song.Query{Title: title}})
	}
	return out
}

func add(t *testing.T, s *Service, ref string, titles ...string) {
	t.Helper()
	if _, _, err := s.Add(t.Context(), ref, requests(titles...)); err != nil {
		t.Fatal(err)
	}
}

func imported(t *testing.T, librarySongs ...string) (*Service, *phoneLibrary) {
	t.Helper()
	s, l := setup(librarySongs...)
	if _, _, err := s.Link(t.Context(), "", "lib"); err != nil {
		t.Fatal(err)
	}
	want(t, s, "mix", strings.Join(librarySongs, " "))
	return s, l
}

func syncMix(t *testing.T, s *Service) {
	t.Helper()
	if _, _, err := s.Sync(t.Context(), "mix"); err != nil {
		t.Fatal(err)
	}
}

func TestEditing(t *testing.T) {
	s, _ := setup()
	ctx := t.Context()
	if _, err := s.Create(ctx, "Focus"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, "focus "); !errors.Is(err, fault.AlreadyExists) {
		t.Errorf("a second Focus: %v", err)
	}
	p, results, err := s.Add(ctx, "FOCUS", requests("a", "unsure", "b", "missing", "a"))
	if err != nil {
		t.Fatal(err)
	}
	want(t, s, "Focus", "a b a")
	if results[1].Entry != nil || len(results[1].Choices) != 2 || results[3].Entry != nil || results[3].Message == "" {
		t.Errorf("unsure and missing songs: %+v", results)
	}
	if p.Entries[0].ID == p.Entries[2].ID {
		t.Error("the same song twice needs two entry ids")
	}
	if _, _, err := s.Move(ctx, "Focus", p.Entries[1].ID, 2); err != nil {
		t.Fatal(err)
	}
	want(t, s, "Focus", "a a b")
	if _, _, err := s.Move(ctx, "Focus", p.Entries[1].ID, 3); !errors.Is(err, fault.InvalidRequest) {
		t.Errorf("move past the end: %v", err)
	}
	if _, _, err := s.Remove(ctx, "Focus", p.Entries[0].ID); err != nil {
		t.Fatal(err)
	}
	if left := want(t, s, "Focus", "a b"); left.Entries[0].ID != p.Entries[2].ID {
		t.Error("removed the wrong copy")
	}
}

func TestAmbiguousNameListsBoth(t *testing.T) {
	s, _ := setup("a")
	if _, err := s.Create(t.Context(), "mix"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Link(t.Context(), "", "lib"); err != nil { // imports "Mix"
		t.Fatal(err)
	}
	_, err := s.Get(t.Context(), "MIX")
	if !errors.Is(err, fault.Ambiguous) || !strings.Contains(err.Error(), "mix (") || !strings.Contains(err.Error(), "Mix (") {
		t.Errorf("err = %v", err)
	}
}

func TestSyncTakesChangesFromBothSides(t *testing.T) {
	s, l := imported(t, "a", "b", "c", "d")
	l.songs = []song.LibrarySong{item("d"), item("a"), item("new"), item("c")} // b removed, d moved, one added
	add(t, s, "mix", "mine")
	want(t, s, "mix", "d a new c mine")
	if l.ids() != "d a new c mine" {
		t.Errorf("library is %q", l.ids())
	}
	syncMix(t, s)
	want(t, s, "mix", "d a new c mine")
	if l.adds != 1 {
		t.Errorf("%d adds, want 1", l.adds)
	}
}

func TestHubOrderStaysWhenLibraryOrderDoes(t *testing.T) {
	s, _ := imported(t, "a", "b", "c")
	p := want(t, s, "mix", "a b c")
	_, message, err := s.Move(t.Context(), "mix", p.Entries[2].ID, 0)
	if err != nil || !strings.Contains(message, "Apple doesn't allow") {
		t.Errorf("message %q, err %v", message, err)
	}
	syncMix(t, s)
	want(t, s, "mix", "c a b")
}

func TestRemovedOnTheHubDoesNotComeBack(t *testing.T) {
	s, l := imported(t, "a", "b", "c")
	p := want(t, s, "mix", "a b c")
	_, message, err := s.Remove(t.Context(), "mix", p.Entries[1].ID)
	if err != nil || !strings.Contains(message, "Apple doesn't allow") {
		t.Errorf("message %q, err %v", message, err)
	}
	syncMix(t, s)
	want(t, s, "mix", "a c")
	// Adding it again finds the copy that never left the library.
	add(t, s, "mix", "b")
	want(t, s, "mix", "a c b")
	if l.ids() != "a b c" {
		t.Errorf("library is %q", l.ids())
	}
}

func TestPartialReadRemovesNothingAndSendsNothing(t *testing.T) {
	s, l := imported(t, "a", "b", "c")
	l.partial = true
	add(t, s, "mix", "mine")
	want(t, s, "mix", "a b c mine?")
	if l.adds != 0 {
		t.Error("sent songs after a partial read")
	}
	// Partial read must not drop unseen entries from the agreed baseline.
	p := want(t, s, "mix", "a b c mine?")
	if _, _, err := s.Move(t.Context(), "mix", p.Entries[2].ID, 0); err != nil {
		t.Fatal(err)
	}
	l.partial = false
	syncMix(t, s)
	want(t, s, "mix", "c a b mine")
	if l.ids() != "a b c mine" {
		t.Errorf("library is %q", l.ids())
	}
}

func TestLostAnswerDoesNotDouble(t *testing.T) {
	s, l := imported(t, "a")
	l.mute = true
	add(t, s, "mix", "x", "x")
	want(t, s, "mix", "a x? x?") // Added on the phone, but the response was lost.
	l.mute = false
	syncMix(t, s)
	want(t, s, "mix", "a x x")
	if l.ids() != "a x x" {
		t.Errorf("library is %q", l.ids())
	}
}

func TestPendingEntriesGoOutWhenThePhoneConnects(t *testing.T) {
	s, l := imported(t, "a")
	l.asleep = true
	add(t, s, "mix", "x", "file")
	want(t, s, "mix", "a x? file!")
	l.asleep = false
	if err := s.SendPending(t.Context()); err != nil {
		t.Fatal(err)
	}
	want(t, s, "mix", "a x file!")
	if l.ids() != "a x" {
		t.Errorf("library is %q", l.ids())
	}
}

func TestCreatingInTheLibraryHappensOnce(t *testing.T) {
	s, l := setup()
	if _, err := s.Create(t.Context(), "Mix"); err != nil {
		t.Fatal(err)
	}
	add(t, s, "Mix", "a", "b")
	l.mute = true
	for range 2 {
		if _, _, err := s.Link(t.Context(), "Mix", ""); !errors.Is(err, errLost) {
			t.Fatalf("err = %v", err)
		}
	}
	l.mute = false
	if _, _, err := s.Link(t.Context(), "Mix", ""); err != nil {
		t.Fatal(err)
	}
	want(t, s, "Mix", "a b")
	if l.made != 1 || l.ids() != "a b" {
		t.Errorf("made %d, library %q", l.made, l.ids())
	}
}

// Verify a slow add still in progress on the phone is not re-sent after timeout,
// even though an intermediate read looks complete without the pending tracks.
func TestSlowAddIsNotSentTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, l := imported(t, "a")
		l.slow, l.wait = 20*time.Second, 50*time.Second
		add(t, s, "mix", "x", "y", "x", "z")
		if l.ids() != "a x y" {
			t.Fatalf("the phone should be half way, and has %q", l.ids())
		}
		if _, _, err := s.Sync(t.Context(), "mix"); !errors.Is(err, errLost) {
			t.Errorf("synced while the add was under way: %v", err)
		}
		add(t, s, "mix", "later") // must wait as well
		for range 20 {
			if err := s.Settle(t.Context()); err != nil {
				t.Fatal(err)
			}
			time.Sleep(20 * time.Second)
		}
		want(t, s, "mix", "a x y x z later")
		if l.ids() != "a x y x z later" || l.adds != 2 {
			t.Errorf("library is %q after %d adds", l.ids(), l.adds)
		}
	})
}

// Verify an add with an unknown outcome waits for lag before retrying, and caps automatic retries.
func TestAFailedAddIsTriedAgainOnceAndLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, l := imported(t, "a")
		l.refused["x"] = true
		l.mute = true
		add(t, s, "mix", "x")
		l.mute = false
		clear(l.outcomes) // Simulate app reinstall clearing command history.
		syncMix(t, s)
		if l.adds != 1 {
			t.Fatal("sent again at once")
		}
		for range 100 {
			time.Sleep(20 * time.Second)
			if err := s.Settle(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		if l.adds != 2 {
			t.Errorf("%d adds, want 2", l.adds)
		}
		want(t, s, "mix", "a x?")
	})
}

func TestPhoneThatNeverAnswersIsGivenUpOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, l := imported(t, "a")
		l.slow, l.wait = 100*time.Hour, time.Second
		sent := time.Now()
		add(t, s, "mix", "x")
		l.slow, l.coming = 0, nil // Simulate permanent loss of the in-flight add.
		for range 40 {
			time.Sleep(time.Minute)
			if err := s.Settle(t.Context()); err != nil {
				t.Fatal(err)
			}
			if time.Since(sent) < giveUp && l.adds != 1 {
				t.Fatalf("%d adds before giving up", l.adds)
			}
		}
		want(t, s, "mix", "a x")
	})
}

func TestLongAddsGoInBatches(t *testing.T) {
	s, l := imported(t, "a")
	var titles []string
	for i := range 40 {
		titles = append(titles, "s"+strconv.Itoa(i))
	}
	l.refused["s3"] = true
	_, results, err := s.Add(t.Context(), "mix", requests(titles...))
	if err != nil {
		t.Fatal(err)
	}
	if l.adds != 3 || len(l.songs) != 40 {
		t.Errorf("%d adds, %d songs", l.adds, len(l.songs))
	}
	if results[3].Entry.State != EntryPending || results[39].Entry.State != EntrySynced {
		t.Errorf("states %v and %v", results[3].Entry.State, results[39].Entry.State)
	}
	for _, title := range titles {
		l.refused[title+"b"] = true
		titles = append(titles, title+"b")
	}
	l.adds = 0
	add(t, s, "mix", titles[40:]...)
	if l.adds != 1 {
		t.Errorf("%d adds although nothing arrived", l.adds)
	}
}

func TestAddedSongUnderAnotherNameIsRecognised(t *testing.T) {
	s, l := imported(t, "a")
	l.renames = true
	add(t, s, "mix", "x")
	want(t, s, "mix", "a x")
	syncMix(t, s)
	want(t, s, "mix", "a x")
	if l.adds != 1 {
		t.Errorf("%d adds", l.adds)
	}
}

func TestRemovedWhileBeingSentStaysRemoved(t *testing.T) {
	s, l := imported(t, "a")
	l.mute = true
	add(t, s, "mix", "x")
	p := want(t, s, "mix", "a x?")
	if _, _, err := s.Remove(t.Context(), "mix", p.Entries[1].ID); err != nil {
		t.Fatal(err)
	}
	l.mute = false
	syncMix(t, s)
	want(t, s, "mix", "a")
}

func TestSameSongTwiceWithOneRemovedOnEachSide(t *testing.T) {
	s, l := imported(t, "x", "a", "x")
	p := want(t, s, "mix", "x a x")
	if _, _, err := s.Remove(t.Context(), "mix", p.Entries[0].ID); err != nil {
		t.Fatal(err)
	}
	syncMix(t, s)
	want(t, s, "mix", "a x") // the order stays while both copies are there
	l.songs = []song.LibrarySong{item("x"), item("a")}
	syncMix(t, s)
	want(t, s, "mix", "x a")
}

func TestReorderSeenInAPartialReadIsTakenOverLater(t *testing.T) {
	s, l := imported(t, "a", "b", "c")
	l.songs = []song.LibrarySong{item("c"), item("new"), item("b"), item("a")}
	l.partialTo = 3
	syncMix(t, s)
	want(t, s, "mix", "a b c new")
	l.partialTo = 0
	syncMix(t, s)
	want(t, s, "mix", "c new b a")
}

func TestImportOfARealLibrary(t *testing.T) {
	s, l := setup()
	for i := range 400 {
		l.songs = append(l.songs, item(strconv.Itoa(i)))
	}
	l.songs[10] = song.LibrarySong{Title: "Voice memo", Artist: "Me", Duration: time.Minute}
	l.songs[11] = l.songs[10]
	l.songs[200] = l.songs[100] // the same song twice
	started := time.Now()
	p, message, err := s.Link(t.Context(), "", "lib")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Entries) != 400 || l.adds != 0 || l.woken != 1 || !strings.Contains(message, "400 brought in") {
		t.Errorf("%d entries, %d adds, woken %d: %s", len(p.Entries), l.adds, l.woken, message)
	}
	if p.Entries[100].Song.ID != p.Entries[200].Song.ID || p.Entries[100].ID == p.Entries[200].ID {
		t.Error("two copies should be one song in two entries")
	}
	for i := range l.songs { // a new release changes every id
		if l.songs[i].ExternalID != "" {
			l.songs[i].ExternalID = "new-" + l.songs[i].ExternalID
		}
	}
	if p, _, err = s.Sync(t.Context(), p.ID); err != nil || len(p.Entries) != 400 || l.adds != 0 {
		t.Errorf("after the ids changed: %d entries, %d adds, %v", len(p.Entries), l.adds, err)
	}
	t.Logf("took %v", time.Since(started))
}

// Older app versions send no library_id for uploads; match by metadata.
func TestUploadsKeepTheirEntries(t *testing.T) {
	s, l := setup()
	upload := func(title string) song.LibrarySong { return song.LibrarySong{Title: title, Duration: time.Minute} }
	clean, explicit := upload("Track (Clean)"), upload("Track (Explicit)")
	clean.Artist, explicit.Artist = "Someone", "Someone"
	l.songs = []song.LibrarySong{upload("Memo"), clean, explicit}
	p, _, err := s.Link(t.Context(), "", "lib")
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, e := range p.Entries {
		ids[e.Song.Title] = e.ID
	}
	check := func(titles ...string) {
		t.Helper()
		p, _, err := s.Sync(t.Context(), p.ID)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, e := range p.Entries {
			got = append(got, e.Song.Title)
			if e.ID != ids[e.Song.Title] {
				t.Errorf("%s has another entry", e.Song.Title)
			}
		}
		if !slices.Equal(got, titles) {
			t.Errorf("%v, want %v", got, titles)
		}
	}
	check("Memo", "Track (Clean)", "Track (Explicit)")
	l.songs = []song.LibrarySong{explicit, clean, upload("Memo")}
	check("Track (Explicit)", "Track (Clean)", "Memo")
	l.songs = l.songs[1:]
	check("Track (Clean)", "Memo")
}

func TestReconnectingDoesNotPileUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, l := imported(t, "a")
		l.asleep = true
		add(t, s, "mix", "x")
		l.asleep, l.slow, l.wait = false, time.Minute, 50*time.Second
		var returned atomic.Int32
		for range 10 {
			go func() { _ = s.SendPending(t.Context()); returned.Add(1) }()
		}
		synctest.Wait()
		if n := returned.Load(); n != 8 {
			t.Errorf("%d of 10 let go at once, want 8", n)
		}
		time.Sleep(10 * time.Minute)
	})
}

func TestLinkMergesTwoLists(t *testing.T) {
	s, l := setup("a", "b")
	if _, err := s.Create(t.Context(), "Own"); err != nil {
		t.Fatal(err)
	}
	add(t, s, "Own", "b", "c")
	if _, _, err := s.Link(t.Context(), "Own", "lib"); err != nil {
		t.Fatal(err)
	}
	want(t, s, "Own", "a b c")
	if l.ids() != "a b c" {
		t.Errorf("library is %q", l.ids())
	}
	if _, _, err := s.Link(t.Context(), "", "lib"); !errors.Is(err, fault.AlreadyExists) {
		t.Errorf("linked the same library playlist twice: %v", err)
	}
}

func TestCovers(t *testing.T) {
	s, l := imported(t, "a", "b")
	ctx := t.Context()
	p, err := s.SetCoverImage(ctx, "mix", []byte("mine"))
	if err != nil || p.Cover == nil || p.Cover.Image != "mine" {
		t.Fatalf("%+v, %v", p.Cover, err)
	}
	// Mutate both sides and sync to verify the custom cover is preserved.
	l.songs = append(l.songs[1:], item("c"))
	add(t, s, "mix", "d")
	syncMix(t, s)
	if p := want(t, s, "mix", "b c d"); p.Cover == nil || p.Cover.Image != "mine" {
		t.Errorf("a sync changed the cover to %+v", p.Cover)
	}

	if _, err := s.SetCoverSong(ctx, "mix", "song-a"); !errors.Is(err, fault.NotFound) {
		t.Errorf("a song that isn't in it: %v", err)
	}
	if _, err := s.SetCoverSong(ctx, "mix", "song-b"); !errors.Is(err, fault.NotReady) {
		t.Errorf("a song without a cover: %v", err)
	}
	if p := want(t, s, "mix", "b c d"); p.Cover == nil || p.Cover.Image != "mine" {
		t.Errorf("a refused cover left %+v", p.Cover)
	}
	if p, err := s.ClearCover(ctx, "mix"); err != nil || p.Cover != nil {
		t.Errorf("%+v, %v", p.Cover, err)
	}
}
