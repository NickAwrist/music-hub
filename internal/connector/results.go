package connector

import (
	"strings"
	"time"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/say"
)

// Structured MCP tool results omitting app-only fields such as sources and cover URLs.

type songResult struct {
	ID        string `json:"song_id" jsonschema:"The hub's id for this exact recording"`
	Title     string `json:"title"`
	Artist    string `json:"artist,omitempty"`
	Album     string `json:"album,omitempty"`
	Year      int32  `json:"year,omitempty"`
	Length    string `json:"length,omitempty" jsonschema:"Minutes and seconds, such as 4:05"`
	Version   string `json:"version,omitempty" jsonschema:"Such as live or remix; absent for the ordinary version"`
	InLibrary bool   `json:"in_library"`
}

func songOf(s *hubv1.Song) *songResult {
	if s == nil {
		return nil
	}
	out := &songResult{ID: s.Id, Title: s.Title, Artist: s.Artist, Album: s.Album, Version: s.Version, InLibrary: s.InLibrarySince != nil}
	if s.ReleaseYear > 1 {
		out.Year = s.ReleaseYear
	}
	if s.DurationMs > 0 {
		out.Length = say.Clock(s.DurationMs)
	}
	return out
}

func songsOf(songs []*hubv1.Song) []songResult {
	out := make([]songResult, len(songs))
	for i, s := range songs {
		out[i] = *songOf(s)
	}
	return out
}

func choicesOf(found []*hubv1.SongMatch) []songResult {
	out := make([]songResult, len(found))
	for i, m := range found {
		out[i] = *songOf(m.Song)
	}
	return out
}

type songsResult struct {
	Songs []songResult `json:"songs" jsonschema:"Best match first"`
}

type playResult struct {
	Outcome string       `json:"outcome" jsonschema:"playing only when the phone itself reported this song playing; else sent, needs choice, not found, phone asleep, waiting for audio or failed"`
	Message string       `json:"message"`
	Song    *songResult  `json:"song,omitempty"`
	Choices []songResult `json:"choices,omitempty" jsonschema:"Recordings to ask the person about when the outcome is needs choice"`
	Skipped []songResult `json:"skipped,omitempty" jsonschema:"Songs that can't be played"`
	StandIn bool         `json:"stand_in,omitempty" jsonschema:"A test phone did it, so there is no real sound"`
}

func outcome(o hubv1.PlayOutcome) string { return say.Name(o.String(), "PLAY_OUTCOME_") }

func playOf(r *hubv1.PlayResponse) playResult {
	return playResult{Outcome: outcome(r.Outcome), Message: r.Message, Song: songOf(r.Song), Choices: choicesOf(r.Choices),
		Skipped: songsOf(r.Skipped), StandIn: r.Simulated}
}

type nowResult struct {
	Phone        string      `json:"phone" jsonschema:"playing, ready (connected, nothing playing) or asleep (not connected)"`
	AsleepSince  string      `json:"asleep_since,omitempty"`
	AsleepReason string      `json:"asleep_reason,omitempty"`
	StandIn      bool        `json:"stand_in,omitempty" jsonschema:"The connected phone is a test phone without sound"`
	LastReport   *lastReport `json:"last_report,omitempty" jsonschema:"The last thing a phone said about its player; old news while the phone is asleep"`
}

type lastReport struct {
	State    string      `json:"state"`
	Song     *songResult `json:"song,omitempty"`
	Position string      `json:"position,omitempty"`
	At       string      `json:"at"`
}

func nowOf(n *hubv1.NowPlaying) nowResult {
	out := nowResult{Phone: strings.ToLower(say.Standing(n)), StandIn: n.PhoneSimulated, AsleepReason: n.AsleepReason}
	if n.AsleepSince != nil {
		out.AsleepSince = n.AsleepSince.AsTime().Local().Format(time.RFC3339)
	}
	if n.ReportedAt != nil && n.State != hubv1.PlayerState_PLAYER_STATE_UNSPECIFIED {
		out.LastReport = &lastReport{State: say.Name(n.State.String(), "PLAYER_STATE_"), Song: songOf(n.Song),
			At: n.ReportedAt.AsTime().Local().Format(time.RFC3339)}
		if n.Song != nil {
			out.LastReport.Position = say.Clock(n.PositionMs)
		}
	}
	return out
}

type controlResult struct {
	Outcome string    `json:"outcome" jsonschema:"done only when the phone said it did it; else sent, phone asleep, waiting for audio or failed"`
	Message string    `json:"message"`
	Now     nowResult `json:"now"`
	StandIn bool      `json:"stand_in,omitempty" jsonschema:"A test phone did it"`
}

type libraryResult struct {
	Songs []songResult `json:"songs"`
	Total int32        `json:"total" jsonschema:"How many songs fit in all"`
}

type addedResult struct {
	Asked   string       `json:"asked"`
	Added   bool         `json:"added"`
	EntryID string       `json:"entry_id,omitempty" jsonschema:"Its place in the playlist"`
	Song    *songResult  `json:"song,omitempty"`
	Note    string       `json:"note,omitempty"`
	Choices []songResult `json:"choices,omitempty" jsonschema:"Recordings to ask the person about; nothing was added for this one"`
	Reason  string       `json:"reason,omitempty" jsonschema:"Why looking for it failed, which isn't the same as not finding it"`
}

func missOf(asked string, m say.Miss) addedResult {
	out := addedResult{Asked: asked, Note: m.GetMessage(), Choices: choicesOf(m.GetChoices())}
	if failed := m.GetError(); failed != nil {
		out.Reason = failed.Reason.String()
	}
	return out
}

type addedToLibraryResult struct {
	Results []addedResult `json:"results" jsonschema:"One for each song asked for, in that order; what is playing now comes last"`
}

type addedToPlaylistResult struct {
	Playlist playlistResult `json:"playlist"`
	Results  []addedResult  `json:"results" jsonschema:"One for each song asked for, in that order; what is playing now comes last"`
}

type playlistResult struct {
	ID       string `json:"playlist_id"`
	Name     string `json:"name"`
	Songs    int    `json:"song_count"`
	Revision int64  `json:"revision" jsonschema:"Grows with every change to the playlist"`
	LinkedTo string `json:"linked_to,omitempty" jsonschema:"The Apple Music playlist it is kept in step with"`
}

func playlistOf(p *hubv1.Playlist) playlistResult {
	return playlistResult{ID: p.Id, Name: p.Name, Songs: len(p.Entries), Revision: p.Revision, LinkedTo: p.GetLink().GetExternalName()}
}

type playlistsResult struct {
	Playlists []playlistResult `json:"playlists"`
}

type entryResult struct {
	Position int         `json:"position"`
	ID       string      `json:"entry_id" jsonschema:"What remove_from_playlist, move_in_playlist and play_playlist take"`
	Song     *songResult `json:"song"`
	Note     string      `json:"note,omitempty"`
}

type entriesResult struct {
	Playlist playlistResult `json:"playlist"`
	Entries  []entryResult  `json:"entries"`
}

type changedResult struct {
	Playlist playlistResult `json:"playlist"`
	Message  string         `json:"message"`
}

type doneResult struct {
	Message string `json:"message"`
}
