package connector

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/door"
	"github.com/NickAwrist/music-hub/internal/library"
	"github.com/NickAwrist/music-hub/internal/playback"
	"github.com/NickAwrist/music-hub/internal/say"
	"github.com/NickAwrist/music-hub/internal/song"
	"github.com/NickAwrist/music-hub/internal/wire"
)

const instructions = `Music Hub finds exact songs and plays them on the person's own iPhone.
Say that music is playing only when a tool's outcome is "playing". "sent" means the phone hasn't confirmed it: look with now_playing.
"phone asleep" means the app isn't connected: ask to open Music Hub on the iPhone. A play is kept for 60 seconds.
When a tool returns choices, ask which recording is meant and call again with its song_id. Never pick something similar instead.`

type kind struct {
	readOnly    bool
	destructive bool
	repeatable  bool
	catalog     bool // Calls external Apple catalog search.
}

type tools struct{ Services }

func newServer(stop context.Context, services Services) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "music-hub", Title: "Music Hub", Version: "1"}, &mcp.ServerOptions{
		Instructions: instructions,
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
	})
	s.AddReceivingMiddleware(catchErrors, endWith(stop))
	t := tools{services}

	add(s, "now_playing", "What is playing", kind{readOnly: true},
		"See whether the iPhone is connected, what it is playing and how far in. Use it for any question about the current song or whether the phone is there.", t.nowPlaying)
	add(s, "find_songs", "Find songs", kind{readOnly: true, catalog: true},
		"Search Apple Music's catalog for recordings and get their song_id, without playing anything. Use it to compare versions or to answer whether a song exists. To play a song, call play_song directly.", t.findSongs)
	add(s, "play_song", "Play a song", kind{catalog: true},
		"Play one exact recording on the iPhone, in place of what is playing now. Give everything the person said: title, artist, and album or film. Give a version only if they asked for one. If it returns choices, nothing was played: ask which one, then call again with its song_id.", t.playSong)
	add(s, "control_playback", "Pause, resume or skip", kind{},
		"Press a button on the iPhone's player: pause, resume, next, previous or stop.", t.control)

	add(s, "list_library", "Songs in the library", kind{readOnly: true},
		"List or search the songs kept in the hub's own library. Use it for what is kept already, not for finding new songs.", t.listLibrary)
	add(s, "add_to_library", "Keep songs", kind{catalog: true},
		"Keep songs in the library without putting them in a playlist. Songs added to a playlist are kept already.", t.addToLibrary)
	add(s, "remove_from_library", "Remove a song from the library", kind{destructive: true, repeatable: true},
		"Take one song out of the library. It is refused while a playlist has the song, and names the playlists: ask before taking it out there.", t.removeFromLibrary)

	add(s, "list_playlists", "Playlists", kind{readOnly: true},
		"List the hub's playlists with their ids and number of songs.", t.listPlaylists)
	add(s, "show_playlist", "Songs in a playlist", kind{readOnly: true},
		"Show a playlist's songs in order, with the entry_id that removing, moving and playing from a song need.", t.showPlaylist)
	add(s, "play_playlist", "Play a playlist", kind{},
		"Play a playlist on the iPhone, in place of what is playing now, from the start or from one of its songs.", t.playPlaylist)
	add(s, "create_playlist", "Create a playlist", kind{repeatable: true},
		"Make a new, empty playlist. Add songs afterwards with add_to_playlist.", t.createPlaylist)
	add(s, "rename_playlist", "Rename a playlist", kind{repeatable: true},
		"Give a playlist another name.", t.renamePlaylist)
	add(s, "delete_playlist", "Delete a playlist", kind{destructive: true, repeatable: true},
		"Delete a playlist from the hub for good. Its songs stay in the library, and a linked Apple Music playlist stays too. Only when the person clearly asked for it.", t.deletePlaylist)
	add(s, "add_to_playlist", "Add songs to a playlist", kind{catalog: true},
		"Add songs to the end of a playlist. Name several at once. Any it isn't sure about come back with choices and are not added: ask, then add them by song_id. A playlist linked to Apple Music gets them there too.", t.addToPlaylist)
	add(s, "remove_from_playlist", "Remove a song from a playlist", kind{destructive: true, repeatable: true},
		"Take one entry out of a playlist, by its entry_id from show_playlist.", t.removeFromPlaylist)
	add(s, "move_in_playlist", "Reorder a playlist", kind{repeatable: true},
		"Move one entry of a playlist to another position, by its entry_id from show_playlist. Move entries one by one to reorder a playlist.", t.moveInPlaylist)
	return s
}

// endWith cancels running tool calls when stop closes; the MCP SDK detaches request cancellation.
func endWith(stop context.Context) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, r mcp.Request) (mcp.Result, error) {
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			defer context.AfterFunc(stop, cancel)()
			return next(ctx, method, r)
		}
	}
}

func add[In, Out any](s *mcp.Server, name, title string, k kind, description string, do func(context.Context, In) (string, Out, error)) {
	destructive, catalog := k.destructive, k.catalog
	mcp.AddTool(s, &mcp.Tool{
		Name:        name,
		Title:       title,
		Description: description,
		InputSchema: schema[In](),
		Annotations: &mcp.ToolAnnotations{Title: title, ReadOnlyHint: k.readOnly, DestructiveHint: &destructive,
			IdempotentHint: k.repeatable || k.readOnly, OpenWorldHint: &catalog},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		ctx, cancel := context.WithTimeout(ctx, toolLimit)
		defer cancel()
		var text string
		var out Out
		if f := door.Answer(ctx, "mcp."+name, func() (err error) {
			text, out, err = do(ctx, in)
			return err
		}); f != nil {
			var none Out
			return failed(f), none, nil
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, out, nil
	})
}

// schema builds the tool input JSON schema and applies bounds not expressible in Go struct tags.
func schema[In any]() *jsonschema.Schema {
	s, err := jsonschema.For[In](nil)
	if err != nil {
		panic(err)
	}
	for name, p := range s.Properties {
		switch name {
		case "start", "limit", "position":
			p.Minimum = new(float64)
			*p.Minimum = 1
		case "action":
			p.Enum = names(say.Buttons)
		case "sort":
			p.Enum = names(wire.LibrarySorts)
		case "songs":
			p.MaxItems = new(int)
			*p.MaxItems = song.MaxRequests
		}
	}
	return s
}

func names[V any](m map[string]V) []any {
	var out []any
	for name := range m {
		out = append(out, name)
	}
	slices.SortFunc(out, func(a, b any) int { return cmp.Compare(a.(string), b.(string)) })
	return out
}

type nothing struct{}

type words struct {
	Title   string `json:"title,omitempty"`
	Artist  string `json:"artist,omitempty"`
	Album   string `json:"album,omitempty" jsonschema:"Album or film"`
	Version string `json:"version,omitempty" jsonschema:"Such as live, remix or acoustic; only if the person asked for one"`
	Text    string `json:"text,omitempty" jsonschema:"Free words, when the title isn't known"`
}

type songWanted struct {
	SongID string `json:"song_id,omitempty" jsonschema:"An exact recording from an earlier result; then nothing else is needed"`
	words
}

func (w songWanted) request() song.Request {
	return song.Request{ID: w.SongID, Query: song.Query(w.words)}
}

type songsWanted struct {
	Songs      []songWanted `json:"songs,omitempty"`
	NowPlaying bool         `json:"now_playing,omitempty" jsonschema:"Also add the song that is playing now"`
}

func (t tools) requests(ctx context.Context, w songsWanted) (requests []song.Request, asked []string, err error) {
	for _, s := range w.Songs {
		requests = append(requests, s.request())
		asked = append(asked, s.request().String())
	}
	if w.NowPlaying {
		asked = append(asked, "what is playing now")
	}
	requests, err = t.Playback.Wanted(ctx, requests, w.NowPlaying)
	return requests, asked, err
}

func (t tools) nowPlaying(ctx context.Context, _ nothing) (string, nowResult, error) {
	now := wire.NowPlaying(t.Playback.Now(ctx))
	return say.NowPlaying(now), nowOf(now), nil
}

type findSongs struct {
	words
	Limit int `json:"limit,omitempty" jsonschema:"5 when absent, 50 at most"`
}

func (t tools) findSongs(ctx context.Context, in findSongs) (string, songsResult, error) {
	found, err := t.Finder.Search(ctx, song.Query(in.words), cmp.Or(in.Limit, 5))
	if err != nil {
		return "", songsResult{}, err
	}
	matches := wire.Matches(found)
	return say.Found(matches), songsResult{choicesOf(matches)}, nil
}

func played(asked string, r playback.Response, err error) (string, playResult, error) {
	if err != nil {
		return "", playResult{}, err
	}
	out := door.Played(asked, r)
	return say.Played(out, "Ask which one is meant, then play it by its song_id."), playOf(out), nil
}

func (t tools) playSong(ctx context.Context, in songWanted) (string, playResult, error) {
	r, err := t.Playback.PlaySong(ctx, in.request())
	return played(in.request().String(), r, err)
}

type playPlaylist struct {
	playlistWanted
	EntryID string `json:"entry_id,omitempty" jsonschema:"The entry to start from; the first one when absent"`
}

func (t tools) playPlaylist(ctx context.Context, in playPlaylist) (string, playResult, error) {
	p, songs, start, err := t.Playlists.From(ctx, in.Playlist, in.EntryID, 0)
	if err != nil {
		return "", playResult{}, err
	}
	r, err := t.Playback.PlaySongs(ctx, songs, start)
	return played(fmt.Sprintf("%s, from song %d", p.Name, start+1), r, err)
}

type control struct {
	Action string `json:"action"`
}

func (t tools) control(ctx context.Context, in control) (string, controlResult, error) {
	done, err := t.Playback.Control(ctx, playback.Action(say.Buttons[in.Action].Action))
	if err != nil {
		return "", controlResult{}, err
	}
	r := wire.Control(done)
	return say.Pressed(in.Action, r), controlResult{Outcome: outcome(r.Outcome), Message: r.Message, Now: nowOf(r.NowPlaying), StandIn: r.Simulated}, nil
}

type part struct {
	Start int `json:"start,omitempty" jsonschema:"Position of the first song to return, from 1"`
	Limit int `json:"limit,omitempty" jsonschema:"100 when absent, 500 at most"`
}

func (p part) bounds() (start, limit int) { return cmp.Or(p.Start, 1), min(cmp.Or(p.Limit, 100), 500) }

const more = "See others with start and limit."

type listLibrary struct {
	Search string `json:"search,omitempty" jsonschema:"Words that must all be in the title, artist or album"`
	Sort   string `json:"sort,omitempty" jsonschema:"recent (newest first) when absent"`
	part
}

func (t tools) listLibrary(ctx context.Context, in listLibrary) (string, libraryResult, error) {
	start, limit := in.bounds()
	page, err := t.Library.List(ctx, library.View{Sort: library.Sort(wire.LibrarySorts[in.Sort]), Text: in.Search}, start-1, limit)
	if err != nil {
		return "", libraryResult{}, err
	}
	found := &hubv1.ListSongsResponse{Songs: wire.Songs(page.Songs), TotalCount: int32(page.Total)}
	return say.Library(found, start, in.Search, more), libraryResult{songsOf(found.Songs), found.TotalCount}, nil
}

func (t tools) addToLibrary(ctx context.Context, in songsWanted) (string, addedToLibraryResult, error) {
	requests, asked, err := t.requests(ctx, in)
	if err != nil {
		return "", addedToLibraryResult{}, err
	}
	added, err := t.Library.Add(ctx, requests)
	if err != nil {
		return "", addedToLibraryResult{}, err
	}
	results := wire.AddedToLibrary(added)
	out := addedToLibraryResult{make([]addedResult, len(results))}
	for i, r := range results {
		out.Results[i] = missOf(asked[i], r)
		if r.Song != nil {
			out.Results[i] = addedResult{Asked: asked[i], Added: !r.AlreadyThere, Song: songOf(r.Song)}
			if r.AlreadyThere {
				out.Results[i].Note = "It was there already."
			}
		}
	}
	return say.AddedToLibrary(asked, results), out, nil
}

type songID struct {
	SongID string `json:"song_id"`
}

func (t tools) removeFromLibrary(ctx context.Context, in songID) (string, doneResult, error) {
	if err := t.Library.Remove(ctx, in.SongID); err != nil {
		return "", doneResult{}, err
	}
	message := "Removed from the library."
	return message, doneResult{message}, nil
}

type playlistWanted struct {
	Playlist string `json:"playlist" jsonschema:"Its name or playlist_id"`
}

func (t tools) listPlaylists(ctx context.Context, _ nothing) (string, playlistsResult, error) {
	all, err := t.Playlists.List(ctx)
	if err != nil {
		return "", playlistsResult{}, err
	}
	messages := make([]*hubv1.Playlist, len(all))
	out := playlistsResult{make([]playlistResult, len(all))}
	for i, p := range all {
		messages[i] = wire.Playlist(p)
		out.Playlists[i] = playlistOf(messages[i])
	}
	return say.Playlists(messages), out, nil
}

type showPlaylist struct {
	playlistWanted
	part
}

func (t tools) showPlaylist(ctx context.Context, in showPlaylist) (string, entriesResult, error) {
	found, err := t.Playlists.Get(ctx, in.Playlist)
	if err != nil {
		return "", entriesResult{}, err
	}
	p := wire.Playlist(found)
	start, limit := in.bounds()
	from := min(start-1, len(p.Entries))
	shown := p.Entries[from:min(from+limit, len(p.Entries))]
	out := entriesResult{playlistOf(p), make([]entryResult, len(shown))}
	for i, e := range shown {
		out.Entries[i] = entryResult{Position: start + i, ID: e.Id, Song: songOf(e.Song), Note: e.Note}
	}
	text := say.Playlist(p, shown, start)
	if len(shown) < len(p.Entries) {
		text += fmt.Sprintf("\n%d of %d songs. %s", len(shown), len(p.Entries), more)
	}
	return text, out, nil
}

func changed(p *hubv1.Playlist, message string) (string, changedResult, error) {
	return message, changedResult{playlistOf(p), message}, nil
}

type createPlaylist struct {
	Name string `json:"name"`
}

func (t tools) createPlaylist(ctx context.Context, in createPlaylist) (string, changedResult, error) {
	p, err := t.Playlists.Create(ctx, in.Name)
	if err != nil {
		return "", changedResult{}, err
	}
	message := wire.Playlist(p)
	return changed(message, "Created "+say.Heading(message)+".")
}

type renamePlaylist struct {
	playlistWanted
	NewName string `json:"new_name"`
}

func (t tools) renamePlaylist(ctx context.Context, in renamePlaylist) (string, changedResult, error) {
	p, err := t.Playlists.Rename(ctx, in.Playlist, in.NewName)
	if err != nil {
		return "", changedResult{}, err
	}
	message := wire.Playlist(p)
	return changed(message, "Renamed to "+say.Heading(message)+".")
}

func (t tools) deletePlaylist(ctx context.Context, in playlistWanted) (string, doneResult, error) {
	if err := t.Playlists.Delete(ctx, in.Playlist); err != nil {
		return "", doneResult{}, err
	}
	message := say.Deleted(in.Playlist)
	return message, doneResult{message}, nil
}

type addToPlaylist struct {
	playlistWanted
	songsWanted
}

func (t tools) addToPlaylist(ctx context.Context, in addToPlaylist) (string, addedToPlaylistResult, error) {
	requests, asked, err := t.requests(ctx, in.songsWanted)
	if err != nil {
		return "", addedToPlaylistResult{}, err
	}
	p, added, err := t.Playlists.Add(ctx, in.Playlist, requests)
	if err != nil {
		return "", addedToPlaylistResult{}, err
	}
	message, results := wire.Playlist(p), wire.AddedToPlaylist(added)
	out := addedToPlaylistResult{playlistOf(message), make([]addedResult, len(results))}
	for i, r := range results {
		out.Results[i] = missOf(asked[i], r)
		if e := r.Entry; e != nil {
			out.Results[i] = addedResult{Asked: asked[i], Added: true, EntryID: e.Id, Song: songOf(e.Song), Note: e.Note}
		}
	}
	return say.AddedToPlaylist(asked, message, results), out, nil
}

type entryWanted struct {
	playlistWanted
	EntryID string `json:"entry_id"`
}

func (t tools) removeFromPlaylist(ctx context.Context, in entryWanted) (string, changedResult, error) {
	p, message, err := t.Playlists.Remove(ctx, in.Playlist, in.EntryID)
	if err != nil {
		return "", changedResult{}, err
	}
	return changed(wire.Playlist(p), message)
}

type moveInPlaylist struct {
	entryWanted
	Position int `json:"position" jsonschema:"Its new position, from 1"`
}

func (t tools) moveInPlaylist(ctx context.Context, in moveInPlaylist) (string, changedResult, error) {
	p, message, err := t.Playlists.Move(ctx, in.Playlist, in.EntryID, in.Position-1)
	if err != nil {
		return "", changedResult{}, err
	}
	return changed(wire.Playlist(p), message)
}
