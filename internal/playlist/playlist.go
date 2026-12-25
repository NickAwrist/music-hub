// Package playlist manages hub playlists and linked phone-library sync.
package playlist

import (
	"context"
	"slices"
	"time"

	"github.com/NickAwrist/music-hub/internal/song"
)

// EntryState tracks a playlist entry's sync status with any linked library playlist.
type EntryState int

const (
	EntryUnspecified EntryState = iota
	EntryLocal
	EntrySynced
	EntryPending
	EntryHubOnly
)

// Entry is one slot in a playlist. The same song may appear in multiple entries.
type Entry struct {
	ID    string
	Song  song.Song
	State EntryState
	Note  string
}

type Playlist struct {
	ID       string
	Name     string
	Revision int64
	Entries  []Entry
	Link     *Link
	Sending  *Sending
	Cover    *Cover // Nil when automatic cover generation is active.
}

// Cover specifies a playlist's custom cover: either a stored image filename or a song's artwork.
type Cover struct {
	Image string
	Song  *song.Song
}

// Covers stores and garbage-collects cover images.
type Covers interface {
	Keep(image []byte, use func(name string) error) error
	Sweep(ctx context.Context) error
}

// Link binds a hub playlist to a playlist in the phone's music library.
type Link struct {
	Provider     song.Provider
	ExternalID   string
	ExternalName string
	CreatedByApp bool
	LastSynced   time.Time
	Agreed       []Agreed // Last reconciled snapshot of the library playlist.
}

// Agreed pairs a library playlist song with its hub entry ID (empty if removed on the hub only).
type Agreed struct {
	Song    song.LibrarySong
	EntryID string
}

// Sending records an in-flight phone library mutation persisted before dispatch.
// No further mutations are sent until the outcome is settled and the library is re-read.
type Sending struct {
	CommandID string
	At        time.Time
	ClearFrom time.Time // Earliest time the library reflects the mutation; zero while in flight.
	Songs     []Agreed
	Tries     int // Automatic retry count.
}

func (s *Sending) ended() bool { return s != nil && !s.ClearFrom.IsZero() }

func (s *Sending) clear() bool {
	return s == nil || s.ended() && !time.Now().Before(s.ClearFrom)
}

func (p Playlist) index(entryID string) int {
	return slices.IndexFunc(p.Entries, func(e Entry) bool { return e.ID == entryID })
}

func (p Playlist) pending() []Agreed {
	var waiting []Agreed
	for _, e := range p.Entries {
		if e.State == EntryPending {
			waiting = append(waiting, Agreed{Song: library(e.Song, p.Link.Provider), EntryID: e.ID})
		}
	}
	return waiting
}

func externalIDs(songs []Agreed) []string {
	ids := make([]string, len(songs))
	for i, s := range songs {
		ids[i] = s.Song.ExternalID
	}
	return ids
}

func (p Playlist) place(e *Entry) {
	switch {
	case p.Link == nil:
		e.State, e.Note = EntryLocal, ""
	case e.Song.ExternalID(p.Link.Provider) == "":
		e.State, e.Note = EntryHubOnly, "Not on "+p.Link.Provider.String()+", so it stays in the hub's list only."
	default:
		e.State, e.Note = EntryPending, "Waiting to reach "+p.Link.Provider.String()+"."
	}
}

// Repository persists playlists.
type Repository interface {
	Playlists(ctx context.Context) ([]Playlist, error)
	// SavePlaylist upserts p, ensures its songs are in the library, and returns the saved playlist.
	SavePlaylist(ctx context.Context, p Playlist) (Playlist, error)
	DeletePlaylist(ctx context.Context, id string) error
}

// LibraryPlaylist summarizes a playlist in the phone's music library.
type LibraryPlaylist struct {
	ExternalID string
	Name       string
	Songs      int
}

// Contents holds a playlist read back from the phone's music library.
type Contents struct {
	Playlist  LibraryPlaylist
	Songs     []song.LibrarySong
	Complete  bool // False when the read may be partial; partial reads never remove entries.
	Simulated bool
}

// Library accesses playlists on the connected phone.
// Create and Add return the updated playlist; fault.PhoneAsleep means nothing was sent,
// fault.PhoneRefused means the phone stopped, and other errors leave execution uncertain.
type Library interface {
	Provider() song.Provider
	// WhyNot explains why an action (such as "reordering") cannot modify a linked playlist.
	WhyNot(doing string, l Link) string
	Playlists(ctx context.Context) ([]LibraryPlaylist, error)
	Read(ctx context.Context, externalID string) (Contents, error)
	Create(ctx context.Context, commandID, name string) (Contents, error)
	Add(ctx context.Context, commandID, externalID string, externalIDs []string) (Contents, error)
	// Outcome queries the result of a previous Create or Add without starting a new mutation.
	Outcome(ctx context.Context, commandID string) (Contents, error)
}

// Details triggers background metadata backfill for imported songs.
type Details interface {
	Wake()
}
