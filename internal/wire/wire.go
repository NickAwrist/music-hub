// Package wire converts internal domain types to and from protobuf wire messages.
// Domain enums match protobuf enum numbering so conversions cast directly.
package wire

import (
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/cover"
	"github.com/NickAwrist/music-hub/internal/song"
)

func Song(s song.Song) *hubv1.Song {
	out := &hubv1.Song{
		Id:          s.ID,
		Title:       s.Title,
		Artist:      s.Artist,
		Album:       s.Album,
		DurationMs:  s.Duration.Milliseconds(),
		ReleaseYear: int32(s.ReleaseYear),
		Version:     s.Version,
	}
	out.InLibrarySince = Time(s.LibrarySince)
	if s.ArtworkURL() == "" {
		out.CoverUrl = ImageURL(s.Cover)
	}
	for _, source := range s.Sources {
		out.Sources = append(out.Sources, Source(source))
	}
	return out
}

// CoverURL returns s's online artwork URL or hub-hosted cover path, or "".
func CoverURL(s song.Song) string {
	if online := s.ArtworkURL(); online != "" {
		return online
	}
	return ImageURL(s.Cover)
}

// ImageURL returns the hub HTTP path for a stored cover filename, or "".
func ImageURL(name string) string {
	if name == "" {
		return ""
	}
	return cover.Path + name
}

// LibrarySong converts a protobuf LibrarySong into song.LibrarySong.
func LibrarySong(l *hubv1.LibrarySong) song.LibrarySong {
	out := song.LibrarySong{
		ExternalID: l.GetCatalogId(),
		Title:      l.GetTitle(),
		Artist:     l.GetArtist(),
		Album:      l.GetAlbum(),
		Duration:   time.Duration(l.GetDurationMs()) * time.Millisecond,
		LibraryID:  l.GetLibraryId(),
	}
	if l.GetAddedAt().IsValid() {
		out.AddedAt = l.AddedAt.AsTime()
	}
	return out
}

func Source(s song.Source) *hubv1.SongSource {
	return &hubv1.SongSource{
		Provider:   hubv1.Provider(s.Provider),
		ExternalId: s.ExternalID,
		Album:      s.Album,
		ArtworkUrl: s.ArtworkURL,
	}
}

// Time converts t to a protobuf Timestamp, returning nil for the zero time.
func Time(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}
