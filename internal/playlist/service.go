package playlist

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/id"
	"github.com/NickAwrist/music-hub/internal/song"
)

var errUnnamed = fault.New(fault.PhoneRefused, "playlist.link", "The phone did not say which library playlist it answered about.")

const (
	// lag waits for the phone's library to reflect a completed mutation.
	lag = 2 * time.Minute
	// giveUp treats an unanswered library mutation as finished after this duration.
	giveUp = 30 * time.Minute
	// addWait bounds how long Add waits for an immediate linked-playlist sync.
	addWait = 45 * time.Second
	// batchSize limits songs per phone add command to keep uncertain mutations small.
	batchSize = 15
)

type Service struct {
	repo    Repository
	finder  song.Resolver
	songs   song.Recognizer
	library Library
	details Details
	covers  Covers

	// mu serializes read-modify-write playlist updates; never held during phone RPCs.
	mu sync.Mutex
	// syncing serializes phone syncs. Lock ordering: acquire syncing before mu.
	syncing chan struct{}
	// pushing bounds SendPending to one active run and one queued retry.
	pushing chan struct{}
}

func New(repo Repository, finder song.Resolver, songs song.Recognizer, library Library, details Details, covers Covers) *Service {
	return &Service{
		repo: repo, finder: finder, songs: songs, library: library, details: details, covers: covers,
		syncing: make(chan struct{}, 1), pushing: make(chan struct{}, 2),
	}
}

func (s *Service) startSync(ctx context.Context) (done func(), err error) {
	select {
	case s.syncing <- struct{}{}:
		return func() { <-s.syncing }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Service) List(ctx context.Context) ([]Playlist, error) {
	return s.repo.Playlists(ctx)
}

// Get resolves a playlist by ID or case-insensitive name.
func (s *Service) Get(ctx context.Context, ref string) (Playlist, error) {
	all, err := s.repo.Playlists(ctx)
	if err != nil {
		return Playlist{}, err
	}
	var named []Playlist
	for _, p := range all {
		if p.ID == ref {
			return p, nil
		}
		if sameName(p.Name, ref) {
			named = append(named, p)
		}
	}
	switch len(named) {
	case 0:
		return Playlist{}, fault.New(fault.NotFound, "playlist.get", "There is no playlist %q.", ref)
	case 1:
		return named[0], nil
	}
	var list []string
	for _, p := range named {
		list = append(list, fmt.Sprintf("%s (%s, %d songs)", p.Name, p.ID, len(p.Entries)))
	}
	return Playlist{}, fault.New(fault.Ambiguous, "playlist.get", "More than one playlist is called %q. Use an id: %s.", ref, strings.Join(list, ", "))
}

// From returns a playlist's songs and the starting index for entryID (or start if entryID is empty).
func (s *Service) From(ctx context.Context, ref, entryID string, start int) (Playlist, []song.Song, int, error) {
	p, err := s.Get(ctx, ref)
	if err != nil {
		return Playlist{}, nil, 0, err
	}
	if entryID != "" {
		if start = p.index(entryID); start < 0 {
			return Playlist{}, nil, 0, fault.New(fault.NotFound, "playlist.play", "That song is no longer in %s.", p.Name)
		}
	}
	songs := make([]song.Song, len(p.Entries))
	for i, e := range p.Entries {
		songs[i] = e.Song
	}
	return p, songs, start, nil
}

func notLinked(name string) error {
	return fault.New(fault.NotReady, "playlist.sync", "%s is not linked to a library playlist.", name)
}

func sameName(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

func (s *Service) free(ctx context.Context, name, playlistID string) error {
	if name == "" {
		return fault.New(fault.InvalidRequest, "playlist.name", "A playlist needs a name.")
	}
	all, err := s.repo.Playlists(ctx)
	if err != nil {
		return err
	}
	for _, p := range all {
		if p.ID != playlistID && sameName(p.Name, name) {
			return fault.New(fault.AlreadyExists, "playlist.name", "There is already a playlist called %s.", p.Name)
		}
	}
	return nil
}

func (s *Service) Create(ctx context.Context, name string) (Playlist, error) {
	name = strings.TrimSpace(name)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.free(ctx, name, ""); err != nil {
		return Playlist{}, err
	}
	p := Playlist{ID: id.New("list"), Name: name, Revision: 1}
	return s.repo.SavePlaylist(ctx, p)
}

func (s *Service) Rename(ctx context.Context, ref, name string) (Playlist, error) {
	name = strings.TrimSpace(name)
	return s.change(ctx, ref, func(p *Playlist) error {
		if err := s.free(ctx, name, p.ID); err != nil {
			return err
		}
		p.Name = name
		return nil
	})
}

// Delete deletes the hub playlist while leaving any linked phone playlist intact.
func (s *Service) Delete(ctx context.Context, ref string) error {
	if err := s.delete(ctx, ref); err != nil {
		return err
	}
	s.sweep(ctx)
	return nil
}

func (s *Service) delete(ctx context.Context, ref string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.Get(ctx, ref)
	if err != nil {
		return err
	}
	return s.repo.DeletePlaylist(ctx, p.ID)
}

// SetCoverImage sets an uploaded cover image on a playlist.
func (s *Service) SetCoverImage(ctx context.Context, ref string, image []byte) (Playlist, error) {
	var p Playlist
	err := s.covers.Keep(image, func(name string) (err error) {
		p, err = s.change(ctx, ref, func(p *Playlist) error { p.Cover = &Cover{Image: name}; return nil })
		return err
	})
	s.sweep(ctx)
	return p, err
}

// SetCoverSong sets a playlist's cover to the artwork of one of its songs.
func (s *Service) SetCoverSong(ctx context.Context, ref, songID string) (Playlist, error) {
	p, err := s.change(ctx, ref, func(p *Playlist) error {
		i := slices.IndexFunc(p.Entries, func(e Entry) bool { return e.Song.ID == songID })
		if i < 0 {
			return fault.New(fault.NotFound, "playlist.cover", "That song isn't in %s.", p.Name)
		}
		item := p.Entries[i].Song
		if item.ArtworkURL() == "" && item.Cover == "" {
			return fault.New(fault.NotReady, "playlist.cover", "%s has no cover.", item.Title)
		}
		p.Cover = &Cover{Song: &item}
		return nil
	})
	s.sweep(ctx)
	return p, err
}

// ClearCover reverts a playlist to automatic cover generation.
func (s *Service) ClearCover(ctx context.Context, ref string) (Playlist, error) {
	p, err := s.change(ctx, ref, func(p *Playlist) error { p.Cover = nil; return nil })
	s.sweep(ctx)
	return p, err
}

// sweep deletes unreferenced covers. Caller must not hold mu because Keep acquires mu under the cover store lock.
func (s *Service) sweep(ctx context.Context) {
	if err := s.covers.Sweep(context.WithoutCancel(ctx)); err != nil {
		fault.Handle("playlist.cover", err)
	}
}

func (s *Service) change(ctx context.Context, ref string, alter func(*Playlist) error) (Playlist, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.Get(ctx, ref)
	if err != nil {
		return Playlist{}, err
	}
	if err := alter(&p); err != nil {
		return Playlist{}, err
	}
	p.Revision++
	return s.repo.SavePlaylist(ctx, p)
}

// AddResult holds the per-request result of Add; Entry is non-nil when added.
type AddResult struct {
	song.Answer
	Entry *Entry
}

// Add appends unambiguous matches to a playlist and attempts an immediate sync if linked.
func (s *Service) Add(ctx context.Context, ref string, requests []song.Request) (Playlist, []AddResult, error) {
	p, err := s.Get(ctx, ref)
	if err != nil {
		return Playlist{}, nil, err
	}
	answers, err := song.ResolveAll(ctx, s.finder, requests)
	if err != nil {
		return Playlist{}, nil, err
	}
	results := make([]AddResult, len(answers))
	for i, a := range answers {
		results[i].Answer = a
		if a.Song != nil {
			results[i].Entry = &Entry{ID: id.New("entry"), Song: *a.Song}
		}
	}
	p, err = s.change(ctx, p.ID, func(p *Playlist) error {
		for _, r := range results {
			if r.Entry != nil {
				p.place(r.Entry)
				p.Entries = append(p.Entries, *r.Entry)
			}
		}
		return nil
	})
	if err != nil {
		return Playlist{}, nil, err
	}
	if p.Link != nil && len(p.pending()) > 0 {
		// Entries that can't go out now stay pending, which the results show.
		waiting, cancel := context.WithTimeout(ctx, addWait)
		_, _, err := s.Sync(waiting, p.ID)
		cancel()
		if ctx.Err() != nil {
			return Playlist{}, nil, ctx.Err()
		}
		if err != nil {
			fault.Handle("playlist.add", err)
		}
		// Even a sync that failed may have changed the list.
		if p, err = s.Get(ctx, p.ID); err != nil {
			return Playlist{}, nil, err
		}
	}
	for _, r := range results {
		if r.Entry == nil {
			continue
		}
		if i := p.index(r.Entry.ID); i >= 0 {
			*r.Entry = p.Entries[i]
		}
	}
	return p, results, nil
}

// Remove deletes an entry from the hub playlist.
func (s *Service) Remove(ctx context.Context, ref, entryID string) (Playlist, string, error) {
	message := "Removed."
	p, err := s.change(ctx, ref, func(p *Playlist) error {
		i := p.index(entryID)
		if i < 0 {
			return fault.New(fault.NotFound, "playlist.entry", "This playlist has no entry %q.", entryID)
		}
		if p.Entries[i].State == EntrySynced {
			message = "Removed from the hub's list only. " + s.library.WhyNot("removing songs from", *p.Link)
		}
		p.Entries = slices.Delete(p.Entries, i, i+1)
		return nil
	})
	return p, message, err
}

// Move reorders an entry to 0-based index to.
func (s *Service) Move(ctx context.Context, ref, entryID string, to int) (Playlist, string, error) {
	message := "Moved."
	p, err := s.change(ctx, ref, func(p *Playlist) error {
		from := p.index(entryID)
		if from < 0 {
			return fault.New(fault.NotFound, "playlist.entry", "This playlist has no entry %q.", entryID)
		}
		if to < 0 || to >= len(p.Entries) {
			return fault.New(fault.InvalidRequest, "playlist.move", "Position %d is outside the list of %d.", to+1, len(p.Entries))
		}
		moved := p.Entries[from]
		if moved.State == EntrySynced {
			message = "Moved in the hub's list only. " + s.library.WhyNot("reordering", *p.Link)
		}
		p.Entries = slices.Insert(slices.Delete(p.Entries, from, from+1), to, moved)
		return nil
	})
	return p, message, err
}

// Library lists playlists in the connected phone's music library.
func (s *Service) Library(ctx context.Context) ([]LibraryPlaylist, error) {
	return s.library.Playlists(ctx)
}

// Link connects a hub playlist to a phone library playlist. Empty ref imports externalID;
// empty externalID creates a new playlist on the phone.
func (s *Service) Link(ctx context.Context, ref, externalID string) (Playlist, string, error) {
	if ref == "" && externalID == "" {
		return Playlist{}, "", fault.New(fault.InvalidRequest, "playlist.link", "Name a hub playlist, a library playlist or both.")
	}
	done, err := s.startSync(ctx)
	if err != nil {
		return Playlist{}, "", err
	}
	defer done()
	all, err := s.repo.Playlists(ctx)
	if err != nil {
		return Playlist{}, "", err
	}
	for _, p := range all {
		if externalID != "" && p.Link != nil && p.Link.ExternalID == externalID {
			return Playlist{}, "", fault.New(fault.AlreadyExists, "playlist.link", "%s is already linked to that library playlist.", p.Name)
		}
	}
	var p Playlist
	if ref != "" {
		if p, err = s.Get(ctx, ref); err != nil {
			return Playlist{}, "", err
		}
		if p.Link != nil {
			return Playlist{}, "", fault.New(fault.AlreadyExists, "playlist.link", "%s is already linked to %q.", p.Name, p.Link.ExternalName)
		}
	}
	if externalID == "" {
		return s.export(ctx, p)
	}

	contents, err := s.library.Read(ctx, externalID)
	if err != nil {
		return Playlist{}, "", err
	}
	if contents.Playlist.ExternalID != externalID {
		return Playlist{}, "", errUnnamed
	}
	if ref == "" {
		return s.bringIn(ctx, contents)
	}
	if err := s.attach(ctx, p.ID, contents, false); err != nil {
		return Playlist{}, "", err
	}
	return s.exchange(ctx, p.ID, contents, false)
}

func (s *Service) bringIn(ctx context.Context, c Contents) (Playlist, string, error) {
	p := Playlist{ID: id.New("list"), Name: c.Playlist.Name, Revision: 1, Link: s.link(c, false)}
	did, err := s.merge(ctx, &p, c)
	if err != nil {
		return Playlist{}, "", err
	}
	if p, err = s.repo.SavePlaylist(ctx, p); err != nil {
		return Playlist{}, "", err
	}
	s.details.Wake()
	return p, summary(p, c, did), nil
}

func (s *Service) export(ctx context.Context, p Playlist) (Playlist, string, error) {
	p, err := s.settle(ctx, p)
	if err != nil {
		return Playlist{}, "", err
	}
	if p.Link != nil { // Previous export attempt succeeded.
		return s.sync(ctx, p, false)
	}
	existing, err := s.library.Playlists(ctx)
	if err != nil {
		return Playlist{}, "", err
	}
	for _, l := range existing {
		if sameName(l.Name, p.Name) {
			return Playlist{}, "", fault.New(fault.AlreadyExists, "playlist.link", "The phone's library already has %q. Link to it by its id %s, or rename one.", l.Name, l.ExternalID)
		}
	}
	if !p.Sending.clear() {
		return Playlist{}, "", fault.New(fault.NotReady, "playlist.link", "The phone stopped while making %q. Try again in %d seconds, when its library has settled.",
			p.Name, int(time.Until(p.Sending.ClearFrom).Seconds())+1)
	}
	// Create an empty playlist first so the link is persisted before pushing entries.
	contents, err := s.send(ctx, p, nil, false, func(commandID string) (Contents, error) {
		return s.library.Create(ctx, commandID, p.Name)
	})
	if err != nil {
		return Playlist{}, "", err
	}
	if contents.Playlist.ExternalID == "" {
		return Playlist{}, "", errUnnamed
	}
	if err := s.attach(ctx, p.ID, contents, true); err != nil {
		return Playlist{}, "", err
	}
	if p, _, err = s.apply(ctx, p.ID, contents, true); err != nil {
		return Playlist{}, "", err
	}
	return s.exchange(ctx, p.ID, contents, false)
}

func (s *Service) link(c Contents, created bool) *Link {
	return &Link{
		Provider:     s.library.Provider(),
		ExternalID:   c.Playlist.ExternalID,
		ExternalName: c.Playlist.Name,
		CreatedByApp: created,
	}
}

func (s *Service) attach(ctx context.Context, playlistID string, c Contents, created bool) error {
	_, err := s.change(ctx, playlistID, func(p *Playlist) error {
		p.Link = s.link(c, created)
		for i := range p.Entries {
			p.place(&p.Entries[i])
		}
		return nil
	})
	return err
}

// Sync reconciles a linked playlist with its phone library copy.
func (s *Service) Sync(ctx context.Context, ref string) (Playlist, string, error) {
	done, err := s.startSync(ctx)
	if err != nil {
		return Playlist{}, "", err
	}
	defer done()
	p, err := s.Get(ctx, ref)
	if err != nil {
		return Playlist{}, "", err
	}
	if p.Link == nil {
		return Playlist{}, "", notLinked(p.Name)
	}
	return s.sync(ctx, p, false)
}

// sync settles any in-flight mutation before reading the phone library (a read during an active add
// can appear complete while missing added songs), then merges and pushes pending entries.
func (s *Service) sync(ctx context.Context, p Playlist, again bool) (Playlist, string, error) {
	p, err := s.settle(ctx, p)
	if err != nil {
		return Playlist{}, "", err
	}
	contents, err := s.library.Read(ctx, p.Link.ExternalID)
	if err != nil {
		return Playlist{}, "", err
	}
	return s.exchange(ctx, p.ID, contents, again)
}

// settle probes an unanswered library command. An error indicates the command may still be in flight.
func (s *Service) settle(ctx context.Context, p Playlist) (Playlist, error) {
	if p.Sending == nil || p.Sending.ended() {
		return p, nil
	}
	contents, err := s.library.Outcome(ctx, p.Sending.CommandID)
	switch {
	case err == nil && p.Link == nil && contents.Playlist.ExternalID != "":
		if err := s.attach(ctx, p.ID, contents, true); err != nil {
			return p, err
		}
	case err == nil, errors.Is(err, fault.PhoneRefused):
	case errors.Is(err, fault.PhoneNoAnswer) && time.Since(p.Sending.At) > giveUp:
	default:
		return p, err
	}
	// Do not merge stale Outcome contents; a fresh Read follows.
	return s.change(ctx, p.ID, func(p *Playlist) error {
		p.end(err == nil && contents.Complete)
		return nil
	})
}

// end marks an in-flight command finished, delaying ClearFrom by lag unless all changes were observed.
func (p *Playlist) end(seen bool) {
	if p.Sending == nil {
		return
	}
	p.Sending.ClearFrom = time.Now()
	if !seen {
		p.Sending.ClearFrom = p.Sending.ClearFrom.Add(lag)
	}
}

func (s *Service) send(ctx context.Context, p Playlist, songs []Agreed, again bool, do func(commandID string) (Contents, error)) (Contents, error) {
	sending := &Sending{CommandID: id.New("cmd"), At: time.Now(), Songs: songs, Tries: 1}
	if again && p.Sending != nil {
		sending.Tries += p.Sending.Tries
	}
	if _, err := s.change(ctx, p.ID, func(p *Playlist) error { p.Sending = sending; return nil }); err != nil {
		return Contents{}, err
	}
	contents, err := do(sending.CommandID)
	asleep, refused := errors.Is(err, fault.PhoneAsleep), errors.Is(err, fault.PhoneRefused)
	if asleep || refused {
		// Persist the outcome even if the caller context was canceled.
		_, noted := s.change(context.WithoutCancel(ctx), p.ID, func(p *Playlist) error {
			if p.end(false); asleep {
				p.Sending = nil
			}
			return nil
		})
		err = errors.Join(err, noted)
	}
	return contents, err
}

// exchange merges c and pushes pending entries in batches of batchSize, stopping on the first batch with no progress.
func (s *Service) exchange(ctx context.Context, playlistID string, c Contents, again bool) (Playlist, string, error) {
	before, err := s.Get(ctx, playlistID)
	if err != nil {
		return Playlist{}, "", err
	}
	p, did, err := s.apply(ctx, playlistID, c, false)
	if err != nil {
		return Playlist{}, "", err
	}
	waiting := p.pending()
	if len(waiting) == 0 || !c.Complete || !p.Sending.clear() {
		return p, summary(p, c, did), nil
	}
	if stuck := len(waiting) >= len(before.pending()); again && stuck && p.Sending != nil && p.Sending.Tries > 1 {
		// Stop automatic retries after two failed attempts; wait for reconnect or manual sync.
		p, err = s.change(ctx, playlistID, func(p *Playlist) error { p.Sending = nil; return nil })
		return p, summary(p, c, did), err
	} else if !stuck {
		again = false
	}
	for batch := range slices.Chunk(waiting, batchSize) {
		still := len(p.pending())
		c, err = s.send(ctx, p, batch, again, func(commandID string) (Contents, error) {
			return s.library.Add(ctx, commandID, p.Link.ExternalID, externalIDs(batch))
		})
		if err != nil {
			return Playlist{}, "", err
		}
		var more changes
		if p, more, err = s.apply(ctx, playlistID, c, true); err != nil {
			return Playlist{}, "", err
		}
		did.sent += still - len(p.pending())
		did.added += more.added
		did.removed += more.removed
		if !c.Complete || len(p.pending()) >= still {
			break
		}
	}
	return p, summary(p, c, did), nil
}

// apply merges phone contents into the stored playlist; answer is true when c came from a completed mutation.
func (s *Service) apply(ctx context.Context, playlistID string, c Contents, answer bool) (Playlist, changes, error) {
	var did changes
	p, err := s.change(ctx, playlistID, func(p *Playlist) error {
		if p.Link == nil {
			return notLinked(p.Name)
		}
		var err error
		if did, err = s.merge(ctx, p, c); err != nil {
			return err
		}
		if answer {
			p.end(c.Complete)
		}
		if p.Sending.ended() && len(p.pending()) == 0 || answer && c.Complete {
			p.Sending = nil
		}
		return nil
	})
	if err == nil && did.added > 0 {
		s.details.Wake()
	}
	return p, did, err
}

func (s *Service) merge(ctx context.Context, p *Playlist, c Contents) (changes, error) {
	return merge(p, c, func(l song.LibrarySong) (Entry, error) {
		known, err := s.songs.Recognize(ctx, p.Link.Provider, []song.LibrarySong{l})
		if err != nil {
			return Entry{}, err
		}
		return Entry{ID: id.New("entry"), Song: known[0], State: EntrySynced}, nil
	})
}

func summary(p Playlist, c Contents, did changes) string {
	waiting := len(p.pending())
	lead, tail := "In step", ""
	if waiting > 0 || !c.Complete {
		lead = "Not fully in step"
	}
	if !c.Complete {
		tail = " The phone could only read part of it, so nothing was taken out."
	}
	if c.Simulated {
		tail += " This was the stand-in phone, not a real library."
	}
	return fmt.Sprintf("%s with %q: %d brought in, %d removed, %d sent, %d waiting.%s",
		lead, p.Link.ExternalName, did.added, did.removed, did.sent, waiting, tail)
}

// SendPending syncs linked playlists with pending entries on phone connect, coalescing rapid reconnects.
func (s *Service) SendPending(ctx context.Context) error {
	select {
	case s.pushing <- struct{}{}:
		defer func() { <-s.pushing }()
	default:
		return nil
	}
	return s.each(ctx, func(p Playlist) error {
		if p.Link == nil || len(p.pending()) == 0 {
			return nil
		}
		_, _, err := s.Sync(ctx, p.ID)
		return err
	})
}

// Settle periodically reconciles playlists with unanswered library mutations.
func (s *Service) Settle(ctx context.Context) error {
	return s.each(ctx, func(p Playlist) error {
		if p.Sending == nil {
			return nil
		}
		done, err := s.startSync(ctx)
		if err != nil {
			return err
		}
		defer done()
		if p, err = s.Get(ctx, p.ID); err != nil || p.Sending == nil {
			return err
		}
		if p.Link == nil {
			p, err = s.settle(ctx, p)
		}
		if err == nil && p.Link != nil {
			_, _, err = s.sync(ctx, p, true)
		}
		if errors.Is(err, fault.PhoneAsleep) || errors.Is(err, fault.PhoneNoAnswer) {
			return nil // Retry on the next tick.
		}
		return err
	})
}

func (s *Service) each(ctx context.Context, do func(Playlist) error) error {
	all, err := s.repo.Playlists(ctx)
	if err != nil {
		return err
	}
	var failed []error
	for _, p := range all {
		if err := do(p); err != nil {
			failed = append(failed, fmt.Errorf("playlist %s: %w", p.ID, err))
		}
	}
	return errors.Join(failed...)
}
