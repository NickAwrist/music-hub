package wire

import (
	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/library"
	"github.com/NickAwrist/music-hub/internal/playback"
	"github.com/NickAwrist/music-hub/internal/playlist"
	"github.com/NickAwrist/music-hub/internal/song"
)

// LibrarySorts maps CLI/MCP sort names to proto LibrarySort values.
var LibrarySorts = map[string]hubv1.LibrarySort{
	"recent": hubv1.LibrarySort_LIBRARY_SORT_RECENTLY_ADDED,
	"title":  hubv1.LibrarySort_LIBRARY_SORT_TITLE,
	"artist": hubv1.LibrarySort_LIBRARY_SORT_ARTIST,
}

func Songs(songs []song.Song) []*hubv1.Song {
	var out []*hubv1.Song
	for _, item := range songs {
		out = append(out, Song(item))
	}
	return out
}

func Matches(found []song.Match) []*hubv1.SongMatch {
	var out []*hubv1.SongMatch
	for _, m := range found {
		out = append(out, &hubv1.SongMatch{Song: Song(m.Song), Score: m.Score})
	}
	return out
}

func Play(r playback.Response) *hubv1.PlayResponse {
	out := &hubv1.PlayResponse{
		Outcome:   hubv1.PlayOutcome(r.Outcome),
		Choices:   Matches(r.Choices),
		Message:   r.Message,
		Skipped:   Songs(r.Skipped),
		Simulated: r.Simulated,
	}
	if r.Song != nil {
		out.Song = Song(*r.Song)
	}
	return out
}

func Control(r playback.ControlResponse) *hubv1.ControlResponse {
	return &hubv1.ControlResponse{
		Outcome:    hubv1.PlayOutcome(r.Outcome),
		NowPlaying: NowPlaying(r.Now),
		Message:    r.Message,
		Simulated:  r.Simulated,
	}
}

func NowPlaying(n playback.NowPlaying) *hubv1.NowPlaying {
	out := &hubv1.NowPlaying{
		State:          hubv1.PlayerState(n.State),
		Provider:       hubv1.Provider(n.Provider),
		PositionMs:     n.Position.Milliseconds(),
		ReportedAt:     Time(n.At),
		PhoneConnected: n.Phone.Connected,
		Simulated:      n.Simulated,
		PhoneSimulated: n.Phone.Simulated,
		AsleepSince:    Time(n.Phone.AsleepSince),
		AsleepReason:   n.Phone.AsleepReason,
	}
	if n.Song.Title != "" {
		out.Song = Song(n.Song)
	}
	return out
}

func Playlist(p playlist.Playlist) *hubv1.Playlist {
	out := &hubv1.Playlist{Id: p.ID, Name: p.Name, Revision: p.Revision}
	for _, e := range p.Entries {
		out.Entries = append(out.Entries, Entry(e))
	}
	switch {
	case p.Cover == nil:
	case p.Cover.Song != nil:
		out.Cover = &hubv1.PlaylistCover{Url: CoverURL(*p.Cover.Song), SongId: p.Cover.Song.ID}
	default:
		out.Cover = &hubv1.PlaylistCover{Url: ImageURL(p.Cover.Image)}
	}
	if p.Link != nil {
		out.Link = &hubv1.PlaylistLink{
			Provider:     hubv1.Provider(p.Link.Provider),
			ExternalId:   p.Link.ExternalID,
			ExternalName: p.Link.ExternalName,
			CreatedByApp: p.Link.CreatedByApp,
			LastSyncedAt: Time(p.Link.LastSynced),
		}
	}
	return out
}

func Entry(e playlist.Entry) *hubv1.PlaylistEntry {
	return &hubv1.PlaylistEntry{Id: e.ID, Song: Song(e.Song), State: hubv1.EntryState(e.State), Note: e.Note}
}

// AddedToPlaylist converts playlist add results to protobuf wire messages.
func AddedToPlaylist(results []playlist.AddResult) []*hubv1.AddSongResult {
	var out []*hubv1.AddSongResult
	for _, r := range results {
		added := &hubv1.AddSongResult{Choices: Matches(r.Choices), Message: r.Message}
		if r.Err != nil {
			added.Error = ErrorInfo(r.Err)
		}
		if r.Entry != nil {
			added.Entry = Entry(*r.Entry)
		}
		out = append(out, added)
	}
	return out
}

// AddedToLibrary converts library add results to protobuf wire messages.
func AddedToLibrary(results []library.AddResult) []*hubv1.AddToLibraryResult {
	var out []*hubv1.AddToLibraryResult
	for _, r := range results {
		added := &hubv1.AddToLibraryResult{AlreadyThere: r.AlreadyThere, Choices: Matches(r.Choices), Message: r.Message}
		if r.Err != nil {
			added.Error = ErrorInfo(r.Err)
		}
		if r.Song != nil {
			added.Song = Song(*r.Song)
		}
		out = append(out, added)
	}
	return out
}
