package main

import (
	"fmt"
	"slices"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
)

// library persists mock playlists to JSON so tests can mutate them externally.
type library struct {
	path      string
	Playlists []libraryPlaylist
}

type libraryPlaylist struct {
	ID    string        `json:"id"`
	Name  string        `json:"name"`
	Songs []librarySong `json:"songs"`
}

type librarySong struct {
	CatalogID  string `json:"catalog_id,omitempty"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	Album      string `json:"album,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
}

func startingLibrary() []libraryPlaylist {
	return []libraryPlaylist{{ID: "p.quiet", Name: "Quiet evening", Songs: []librarySong{
		{CatalogID: "1452504877", Title: "Divenire", Artist: "Ludovico Einaudi", Album: "Divenire", DurationMS: 402240},
		{CatalogID: "883501723", Title: "One Summer's Day", Artist: "Joe Hisaishi", Album: "Spirited Away (Original Soundtrack)", DurationMS: 189800},
		{Title: "Voice memo", Artist: "Me", DurationMS: 61000},
	}}}
}

func (l *library) save() error { return save(l.path, l.Playlists) }

func (l *library) reload() error { return load(l.path, &l.Playlists) }

func (l *library) find(id string) *libraryPlaylist {
	i := slices.IndexFunc(l.Playlists, func(p libraryPlaylist) bool { return p.ID == id })
	if i < 0 {
		return nil
	}
	return &l.Playlists[i]
}

func (l *library) create(name string) *libraryPlaylist {
	l.Playlists = append(l.Playlists, libraryPlaylist{ID: fmt.Sprintf("p.made%d", len(l.Playlists)), Name: name})
	return &l.Playlists[len(l.Playlists)-1]
}

func (p *libraryPlaylist) add(catalogIDs []string) {
	for _, id := range catalogIDs {
		p.Songs = append(p.Songs, librarySong{CatalogID: id, Title: "Song " + id, Artist: "Stand-in"})
	}
}

func (p *libraryPlaylist) message() *hubv1.LibraryPlaylist {
	return &hubv1.LibraryPlaylist{ExternalId: p.ID, Name: p.Name, SongCount: int32(len(p.Songs))}
}

// contents builds the playlist payload, truncating to half when partial is true.
func (p *libraryPlaylist) contents(partial bool) *hubv1.LibraryPlaylistContents {
	songs := p.Songs
	if partial {
		songs = songs[:len(songs)/2]
	}
	out := &hubv1.LibraryPlaylistContents{Playlist: p.message(), Complete: !partial}
	for _, s := range songs {
		out.Songs = append(out.Songs, &hubv1.LibrarySong{
			CatalogId: s.CatalogID, Title: s.Title, Artist: s.Artist, Album: s.Album, DurationMs: s.DurationMS,
		})
	}
	return out
}
