// Package song defines the song model and resolves queries to specific recordings.
package song

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/NickAwrist/music-hub/internal/fault"
)

// Provider identifies a playback provider.
type Provider int

const (
	ProviderUnspecified Provider = iota
	ProviderAppleMusic
	ProviderLocalFile
	ProviderSpotify
)

func (p Provider) String() string {
	switch p {
	case ProviderAppleMusic:
		return "Apple Music"
	case ProviderLocalFile:
		return "local file"
	case ProviderSpotify:
		return "Spotify"
	default:
		return "unknown"
	}
}

// Source identifies a song at a specific provider.
type Source struct {
	Provider   Provider
	ExternalID string
	Album      string
	ArtworkURL string
}

// Song represents a specific recording with a hub-assigned ID.
type Song struct {
	ID           string
	Title        string
	Artist       string
	Album        string
	Duration     time.Duration
	ReleaseYear  int
	Version      string
	Sources      []Source
	LibrarySince time.Time // Zero when outside the library.
	Cover        string    // Hub-stored cover filename when no source provides artwork.
}

// ArtworkURL returns the first non-empty source artwork URL, or "".
func (s Song) ArtworkURL() string {
	for _, source := range s.Sources {
		if source.ArtworkURL != "" {
			return source.ArtworkURL
		}
	}
	return ""
}

// LibrarySong holds track metadata exported from a phone library.
type LibrarySong struct {
	ExternalID string // Empty for user uploads.
	Title      string
	Artist     string
	Album      string
	Duration   time.Duration
	LibraryID  string    `json:",omitempty"`
	AddedAt    time.Time `json:",omitzero"`
}

// Song converts l to a Song under provider p.
func (l LibrarySong) Song(p Provider) Song {
	out := Song{Title: l.Title, Artist: l.Artist, Album: l.Album, Duration: l.Duration}
	if l.ExternalID != "" {
		out.Sources = []Source{{Provider: p, ExternalID: l.ExternalID, Album: l.Album}}
	}
	return out
}

// SameUpload reports whether l and o are matching user uploads. Exact strings are
// required so variants such as clean and explicit stay distinct.
func (l LibrarySong) SameUpload(o LibrarySong) bool {
	return l.ExternalID == "" && o.ExternalID == "" && l.Title == o.Title && l.Artist == o.Artist && l.Album == o.Album &&
		(l.Duration-o.Duration).Abs() <= SameRecordingSlack
}

// Recognizer maps phone library tracks to hub songs, inserting new ones as needed.
type Recognizer interface {
	// Recognize resolves each track by catalog ID, then phone library ID, then upload metadata.
	Recognize(ctx context.Context, p Provider, songs []LibrarySong) ([]Song, error)
}

// ExternalID returns s's external ID for provider p, or "".
func (s Song) ExternalID(p Provider) string {
	for _, source := range s.Sources {
		if source.Provider == p {
			return source.ExternalID
		}
	}
	return ""
}

// Query describes a song lookup. Text is used only when Title is empty.
type Query struct {
	Title   string
	Artist  string
	Album   string
	Version string
	Text    string
}

// Request identifies a song by hub ID or Query.
type Request struct {
	ID    string
	Query Query
}

func (r Request) check() error {
	if r.ID == "" && r.Query.Title == "" && r.Query.Text == "" {
		return fault.New(fault.InvalidRequest, "song.request", "A song needs a title, some words or an id.")
	}
	return nil
}

// String formats r on one line for logs and error summaries.
func (r Request) String() string {
	if r.ID != "" {
		return r.ID
	}
	words := []string{r.Query.Title, r.Query.Artist, r.Query.Album, r.Query.Version, r.Query.Text}
	return strings.Join(slices.DeleteFunc(words, func(w string) bool { return w == "" }), " | ")
}

// Match pairs a song with its query score in [0, 1].
type Match struct {
	Song  Song
	Score float64
}

// Candidate is a catalog search result prior to persistence.
type Candidate struct {
	Song
	AlbumArtist string
}

// credited prepends AlbumArtist when distinct from the track artist (for example composers on soundtracks).
func (c Candidate) credited() Song {
	s := c.Song
	if c.AlbumArtist != "" && scoreCredit("Various Artists", c.AlbumArtist) < 1 && scoreCredit(c.AlbumArtist, s.Artist) < 0.9 {
		s.Artist = c.AlbumArtist + ", " + s.Artist
	}
	return s
}

// Catalog searches an external music catalog.
type Catalog interface {
	Provider() Provider
	// Search returns candidates in the service's own order.
	Search(ctx context.Context, term string) ([]Candidate, error)
	// Lookup returns the candidate for externalID or fault.NotFound.
	Lookup(ctx context.Context, externalID string) (Candidate, error)
	// ArtistName resolves a non-Latin artist name to its catalog spelling, or "" if unknown.
	ArtistName(ctx context.Context, name string) (string, error)
}

// Repository persists songs. Song and SongBySource return fault.NotFound when absent.
type Repository interface {
	// SaveSong stores s and returns it with its hub ID, reusing any existing ID for a known source.
	SaveSong(ctx context.Context, s Song) (Song, error)
	Song(ctx context.Context, id string) (Song, error)
	SongBySource(ctx context.Context, p Provider, externalID string) (Song, error)
}
