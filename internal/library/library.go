// Package library manages the hub's kept-song library.
package library

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/song"
)

// MaxImport is the maximum number of songs accepted per Import call.
const MaxImport = 500

const maxPage = 500

// Sort selects the library listing order.
type Sort int

const (
	SortUnspecified Sort = iota // Defaults to SortRecent.
	SortRecent
	SortTitle
	SortArtist
)

// View defines the sort order and optional search filter for listing or playing the library.
type View struct {
	Sort Sort
	Text string // Space-separated terms that must all match; empty matches all songs.
}

// Page holds a slice of a library View along with total count and library revision.
type Page struct {
	Songs    []song.Song
	Total    int
	Revision int64
}

// Arrival records a song added to the library at timestamp At.
type Arrival struct {
	SongID string
	At     time.Time
}

// Kept pairs a library song with whether it was newly added.
type Kept struct {
	song.Song
	New bool
}

// Playlist identifies a playlist containing a song.
type Playlist struct{ ID, Name string }

// Repository persists library membership. ID-based lookups return fault.NotFound when absent.
type Repository interface {
	Song(ctx context.Context, id string) (song.Song, error)
	// Library returns a page of v, or all matching songs when limit is 0.
	Library(ctx context.Context, v View, offset, limit int) (Page, error)
	// AddToLibrary adds arrivals in order, preserving existing library timestamps.
	AddToLibrary(ctx context.Context, arrivals []Arrival) ([]Kept, error)
	// ImportSongs resolves and atomically imports songs using their AddedAt timestamps.
	ImportSongs(ctx context.Context, p song.Provider, songs []song.LibrarySong) ([]Kept, error)
	// RemoveFromLibrary removes songID unless playlists reference it, in which case it returns those playlists.
	RemoveFromLibrary(ctx context.Context, songID string) ([]Playlist, error)
	PlaylistsWith(ctx context.Context, songID string) ([]Playlist, error)
	// SetSongCover sets a cover on a song without one, or returns fault.AlreadyExists.
	SetSongCover(ctx context.Context, songID, image string) (song.Song, error)
}

// Covers stores cover image bytes.
type Covers interface {
	Keep(image []byte, use func(name string) error) error
}

// Details triggers background metadata enrichment for imported songs.
type Details interface{ Wake() }

type Service struct {
	repo    Repository
	finder  song.Resolver
	covers  Covers
	details Details
}

func New(repo Repository, finder song.Resolver, covers Covers, details Details) *Service {
	return &Service{repo: repo, finder: finder, covers: covers, details: details}
}

// List returns up to maxPage songs from v starting at offset.
func (s *Service) List(ctx context.Context, v View, offset, limit int) (Page, error) {
	if offset < 0 || limit < 1 {
		return Page{}, fault.New(fault.InvalidRequest, "library.list", "A part of the library starts at 0 or later and has at least one song.")
	}
	return s.repo.Library(ctx, v, offset, min(limit, maxPage))
}

// From returns all songs in v and the starting index for songID (0 when songID is empty).
func (s *Service) From(ctx context.Context, v View, songID string) ([]song.Song, int, error) {
	all, err := s.repo.Library(ctx, v, 0, 0)
	if err != nil || songID == "" {
		return all.Songs, 0, err
	}
	at := slices.IndexFunc(all.Songs, func(item song.Song) bool { return item.ID == songID })
	if at < 0 {
		return nil, 0, fault.New(fault.NotFound, "library.play", "That song is no longer in this list.")
	}
	return all.Songs, at, nil
}

// Song returns a known song and the playlists referencing it.
func (s *Service) Song(ctx context.Context, songID string) (song.Song, []Playlist, error) {
	item, err := s.repo.Song(ctx, songID)
	if err != nil {
		return song.Song{}, nil, err
	}
	in, err := s.repo.PlaylistsWith(ctx, songID)
	return item, in, err
}

// AddResult holds the per-request result of Add.
type AddResult struct {
	song.Answer
	AlreadyThere bool
}

// Add resolves requests and adds unambiguous matches to the library.
func (s *Service) Add(ctx context.Context, requests []song.Request) ([]AddResult, error) {
	answers, err := song.ResolveAll(ctx, s.finder, requests)
	if err != nil {
		return nil, err
	}
	results := make([]AddResult, len(answers))
	var arrivals []Arrival
	now := time.Now()
	for i, a := range answers {
		results[i].Answer = a
		if a.Song != nil {
			arrivals = append(arrivals, Arrival{a.Song.ID, now})
		}
	}
	added, err := s.repo.AddToLibrary(ctx, arrivals)
	if err != nil {
		return nil, err
	}
	for i := range results {
		if results[i].Song != nil {
			results[i].Song, results[i].AlreadyThere = &added[0].Song, !added[0].New
			added = added[1:]
		}
	}
	return results, nil
}

// Remove deletes songID from the library if no playlist references it.
func (s *Service) Remove(ctx context.Context, songID string) error {
	in, err := s.repo.RemoveFromLibrary(ctx, songID)
	if err != nil || len(in) == 0 {
		return err
	}
	names := make([]string, len(in))
	for i, p := range in {
		names[i] = p.Name
	}
	return fault.New(fault.NotReady, "library.remove", "That song is still in a playlist. Take it out there first: %s.", strings.Join(names, ", "))
}

// Import adds up to MaxImport songs from a phone library and triggers metadata enrichment.
func (s *Service) Import(ctx context.Context, p song.Provider, songs []song.LibrarySong) ([]song.Song, int, error) {
	if len(songs) == 0 || len(songs) > MaxImport {
		return nil, 0, fault.New(fault.InvalidRequest, "library.import", "Send between 1 and %d songs at a time.", MaxImport)
	}
	now := time.Now()
	dated := slices.Clone(songs)
	for i, item := range dated {
		if item.AddedAt.IsZero() || item.AddedAt.After(now) {
			dated[i].AddedAt = now
		}
	}
	kept, err := s.repo.ImportSongs(ctx, p, dated)
	if err != nil {
		return nil, 0, err
	}
	s.details.Wake()
	all, added := make([]song.Song, len(kept)), 0
	for i, k := range kept {
		all[i] = k.Song
		if k.New {
			added++
		}
	}
	return all, added, nil
}

// SetCover stores a cover image for a song with no existing artwork.
func (s *Service) SetCover(ctx context.Context, songID string, image []byte) (song.Song, error) {
	var item song.Song
	err := s.covers.Keep(image, func(name string) (err error) {
		item, err = s.repo.SetSongCover(ctx, songID, name)
		return err
	})
	return item, err
}
