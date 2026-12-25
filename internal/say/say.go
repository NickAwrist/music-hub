// Package say formats hub responses as plain text shared by the CLI and MCP connector.
// Multi-line strings omit a trailing newline.
package say

import (
	"fmt"
	"strings"
	"time"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
)

// Song formats a song on one line.
func Song(s *hubv1.Song) string {
	var b strings.Builder
	b.WriteString(s.Title)
	if s.Artist != "" {
		b.WriteString(" by " + s.Artist)
	}
	if s.Album != "" {
		b.WriteString(", from " + s.Album)
	}
	if s.ReleaseYear > 1 {
		fmt.Fprintf(&b, " (%d)", s.ReleaseYear)
	}
	if s.DurationMs > 0 {
		b.WriteString(" " + Clock(s.DurationMs))
	}
	if s.Version != "" {
		b.WriteString(" [" + s.Version + "]")
	}
	return b.String()
}

// Clock formats milliseconds as m:ss.
func Clock(milliseconds int64) string {
	seconds := milliseconds / 1000
	return fmt.Sprintf("%d:%02d", seconds/60, seconds%60)
}

// Choices formats candidate song matches, one per line.
func Choices(found []*hubv1.SongMatch) string {
	lines := make([]string, len(found))
	for i, m := range found {
		lines[i] = fmt.Sprintf("  %s  %s  (%.2f)", m.Song.Id, Song(m.Song), m.Score)
	}
	return strings.Join(lines, "\n")
}

// Found formats song search results.
func Found(found []*hubv1.SongMatch) string {
	if len(found) == 0 {
		return "No song fits that."
	}
	return Choices(found)
}

// Played formats a play response. pick explains how to select from choices.
func Played(r *hubv1.PlayResponse, pick string) string {
	what := "the song"
	if r.Song != nil {
		what = Song(r.Song)
	}
	var lines []string
	switch r.Outcome {
	case hubv1.PlayOutcome_PLAY_OUTCOME_PLAYING:
		if r.Simulated {
			lines = append(lines, "Only the stand-in phone took it, so there is no real sound: "+what)
		} else {
			lines = append(lines, "Playing: "+what)
		}
	case hubv1.PlayOutcome_PLAY_OUTCOME_NEEDS_CHOICE:
		lines = append(lines, r.Message, Choices(r.Choices), pick)
	case hubv1.PlayOutcome_PLAY_OUTCOME_NOT_FOUND:
		lines = append(lines, r.Message)
	default:
		lines = append(lines, what+": "+r.Message)
		if r.Simulated {
			lines = append(lines, standIn)
		}
	}
	for _, s := range r.Skipped {
		lines = append(lines, "Skipped, no way to play it: "+Song(s))
	}
	return strings.Join(lines, "\n")
}

const standIn = "This was the stand-in phone, not a real one."

// Buttons maps CLI/MCP transport action names to proto actions and confirmation text.
var Buttons = map[string]struct {
	Action hubv1.TransportAction
	Done   string
}{
	"pause":    {hubv1.TransportAction_TRANSPORT_ACTION_PAUSE, "Paused."},
	"resume":   {hubv1.TransportAction_TRANSPORT_ACTION_RESUME, "Resumed."},
	"next":     {hubv1.TransportAction_TRANSPORT_ACTION_NEXT, "Skipped to the next song."},
	"previous": {hubv1.TransportAction_TRANSPORT_ACTION_PREVIOUS, "Went back a song."},
	"stop":     {hubv1.TransportAction_TRANSPORT_ACTION_STOP, "Stopped."},
}

// Pressed formats the result of a transport control action.
func Pressed(button string, r *hubv1.ControlResponse) string {
	line := r.Message
	if r.Outcome == hubv1.PlayOutcome_PLAY_OUTCOME_DONE {
		line = Buttons[button].Done
	}
	if r.Simulated {
		line += "\n" + standIn
	}
	return line
}

// Standing returns Playing, Ready, or Asleep for n.
func Standing(n *hubv1.NowPlaying) string {
	switch {
	case !n.PhoneConnected:
		return "Asleep"
	// Ignore a stand-in phone's last report when a real phone is now connected (and vice versa).
	case n.State == hubv1.PlayerState_PLAYER_STATE_PLAYING && n.Simulated == n.PhoneSimulated:
		return "Playing"
	default:
		return "Ready"
	}
}

// NowPlaying formats phone connection state and the last playback report.
func NowPlaying(n *hubv1.NowPlaying) string {
	last := lastReport(n)
	var lines []string
	switch Standing(n) {
	case "Asleep":
		since := n.AsleepSince.AsTime().Local()
		layout := "15:04"
		if time.Since(since) > 12*time.Hour {
			layout = "2 January 15:04"
		}
		lines = append(lines, fmt.Sprintf("Asleep since %s: %s", since.Format(layout), n.AsleepReason))
	case "Playing":
		lines = append(lines, "Playing. "+last)
		last = ""
	default:
		lines = append(lines, "Ready: a phone is connected and nothing is playing.")
	}
	if n.PhoneSimulated {
		lines = append(lines, "Only the stand-in phone is connected; nothing it says is real sound.")
	}
	if last != "" {
		lines = append(lines, last)
	}
	return strings.Join(lines, "\n")
}

func lastReport(n *hubv1.NowPlaying) string {
	if n.ReportedAt == nil {
		return "Nothing has been reported since the hub started."
	}
	if n.State == hubv1.PlayerState_PLAYER_STATE_UNSPECIFIED {
		return ""
	}
	who := "Last report"
	if n.Simulated {
		who = "Last report, from the stand-in phone"
	}
	line := fmt.Sprintf("%s, %s ago: %s", who, time.Since(n.ReportedAt.AsTime()).Round(time.Second), Name(n.State.String(), "PLAYER_STATE_"))
	if n.Song == nil {
		return line + "."
	}
	return fmt.Sprintf("%s at %s, %s", line, Clock(n.PositionMs), Song(n.Song))
}

// Name strips prefix from a proto enum string and formats it in lowercase words.
func Name(value, prefix string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(value, prefix)), "_", " ")
}

// Library formats a page of library songs starting at 1-based position start.
func Library(found *hubv1.ListSongsResponse, start int, text, more string) string {
	var lines []string
	for i, s := range found.Songs {
		lines = append(lines, fmt.Sprintf("%3d. %s  %s", start+i, s.Id, Song(s)))
	}
	switch {
	case found.TotalCount == 0 && text == "":
		lines = append(lines, "The library is empty.")
	case found.TotalCount == 0:
		lines = append(lines, "No song in the library fits that.")
	case int(found.TotalCount) > len(found.Songs):
		lines = append(lines, fmt.Sprintf("%d of %d songs. %s", len(found.Songs), found.TotalCount, more))
	default:
		lines = append(lines, fmt.Sprintf("%d songs.", found.TotalCount))
	}
	return strings.Join(lines, "\n")
}

// AddedToLibrary formats batch library-add results in request order.
func AddedToLibrary(asked []string, results []*hubv1.AddToLibraryResult) string {
	lines := make([]string, len(results))
	for i, r := range results {
		switch {
		case r.Song == nil:
			lines[i] = missed(asked[i], r)
		case r.AlreadyThere:
			lines[i] = fmt.Sprintf("Already there: %s  %s", r.Song.Id, Song(r.Song))
		default:
			lines[i] = fmt.Sprintf("Added: %s  %s", r.Song.Id, Song(r.Song))
		}
	}
	return strings.Join(lines, "\n")
}

// AddedToPlaylist formats batch playlist-add results in request order.
func AddedToPlaylist(asked []string, p *hubv1.Playlist, results []*hubv1.AddSongResult) string {
	var lines []string
	added := 0
	for i, r := range results {
		if r.Entry == nil {
			lines = append(lines, missed(asked[i], r))
			continue
		}
		added++
		lines = append(lines, "Added: "+Song(r.Entry.Song)+note(r.Entry))
	}
	return strings.Join(append(lines, fmt.Sprintf("%d of %d added to %s.", added, len(asked), Heading(p))), "\n")
}

// Miss is implemented by add results that did not match a single song.
type Miss interface {
	GetChoices() []*hubv1.SongMatch
	GetMessage() string
	GetError() *hubv1.ErrorInfo
}

func missed(asked string, m Miss) string {
	line := fmt.Sprintf("Not added, %s: %s", asked, m.GetMessage())
	if choices := m.GetChoices(); len(choices) > 0 {
		line += "\n" + Choices(choices)
	}
	return line
}

// Heading formats a playlist summary line without entries.
func Heading(p *hubv1.Playlist) string {
	line := fmt.Sprintf("%s  %s, %d songs", p.Id, p.Name, len(p.Entries))
	if p.Link != nil {
		line += fmt.Sprintf(", linked to %q in Apple Music", p.Link.ExternalName)
	}
	return line
}

// Playlists formats playlist summaries, one per line.
func Playlists(all []*hubv1.Playlist) string {
	if len(all) == 0 {
		return "There are no playlists."
	}
	lines := make([]string, len(all))
	for i, p := range all {
		lines[i] = Heading(p)
	}
	return strings.Join(lines, "\n")
}

// Playlist formats a playlist heading and entries starting at 1-based position start.
func Playlist(p *hubv1.Playlist, shown []*hubv1.PlaylistEntry, start int) string {
	lines := []string{Heading(p)}
	for i, e := range shown {
		lines = append(lines, fmt.Sprintf("%3d. %s  %s%s", start+i, e.Id, Song(e.Song), note(e)))
	}
	return strings.Join(lines, "\n")
}

func note(e *hubv1.PlaylistEntry) string {
	if e.Note == "" {
		return ""
	}
	return " - " + e.Note
}

// Deleted formats the confirmation message after deleting a playlist.
func Deleted(name string) string {
	return fmt.Sprintf("Deleted %s from the hub. A linked playlist in Apple Music stays.", name)
}
