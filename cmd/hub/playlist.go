package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/cover"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/say"
)

var playlistCommands = map[string]command{
	"create":  playlistCreate,
	"list":    playlistList,
	"show":    playlistShow,
	"rename":  playlistRename,
	"delete":  playlistDelete,
	"add":     playlistAdd,
	"remove":  playlistRemove,
	"move":    playlistMove,
	"play":    playlistPlay,
	"library": playlistLibrary,
	"link":    playlistLink,
	"sync":    playlistSync,
	"cover":   playlistCover,
}

func playlist(ctx context.Context, a *app, args []string) error {
	if len(args) == 0 || playlistCommands[args[0]] == nil {
		return misuse("Specify a playlist subcommand.")
	}
	return playlistCommands[args[0]](ctx, a, args[1:])
}

func playlistCreate(ctx context.Context, a *app, args []string) error {
	words, err := a.words("playlist create", args, "NAME")
	if err != nil {
		return err
	}
	answer, err := a.hub.CreatePlaylist(ctx, connect.NewRequest(&hubv1.CreatePlaylistRequest{Name: words[0]}))
	if err != nil {
		return err
	}
	return a.show(answer.Msg, func() { a.line("Created %s.", say.Heading(answer.Msg.Playlist)) })
}

func playlistList(ctx context.Context, a *app, args []string) error {
	if _, err := a.words("playlist list", args); err != nil {
		return err
	}
	answer, err := a.hub.ListPlaylists(ctx, connect.NewRequest(&hubv1.ListPlaylistsRequest{}))
	if err != nil {
		return err
	}
	return a.show(answer.Msg, func() { a.line("%s", say.Playlists(answer.Msg.Playlists)) })
}

func playlistShow(ctx context.Context, a *app, args []string) error {
	words, err := a.words("playlist show", args, "NAME")
	if err != nil {
		return err
	}
	answer, err := a.hub.GetPlaylist(ctx, connect.NewRequest(&hubv1.GetPlaylistRequest{Playlist: words[0]}))
	if err != nil {
		return err
	}
	return a.show(answer.Msg, func() { a.line("%s", say.Playlist(answer.Msg.Playlist, answer.Msg.Playlist.Entries, 1)) })
}

func playlistRename(ctx context.Context, a *app, args []string) error {
	words, err := a.words("playlist rename", args, "NAME", "NEW-NAME")
	if err != nil {
		return err
	}
	answer, err := a.hub.RenamePlaylist(ctx, connect.NewRequest(&hubv1.RenamePlaylistRequest{Playlist: words[0], Name: words[1]}))
	if err != nil {
		return err
	}
	return a.show(answer.Msg, func() { a.line("Renamed to %s.", say.Heading(answer.Msg.Playlist)) })
}

func playlistDelete(ctx context.Context, a *app, args []string) error {
	words, err := a.words("playlist delete", args, "NAME")
	if err != nil {
		return err
	}
	answer, err := a.hub.DeletePlaylist(ctx, connect.NewRequest(&hubv1.DeletePlaylistRequest{Playlist: words[0]}))
	if err != nil {
		return err
	}
	return a.show(answer.Msg, func() { a.line("%s", say.Deleted(words[0])) })
}

func playlistAdd(ctx context.Context, a *app, args []string) error {
	flags := flag.NewFlagSet("playlist add", flag.ContinueOnError)
	var picked songPicks
	picked.register(flags)
	words, err := a.wordsAnd(flags, args, "NAME")
	if err != nil {
		return err
	}
	songs, err := picked.requests()
	if err != nil {
		return err
	}
	answer, err := a.hub.AddSongs(ctx, connect.NewRequest(&hubv1.AddSongsRequest{Playlist: words[0], Songs: songs, AddNowPlaying: picked.nowPlaying}))
	if err != nil {
		return err
	}
	code := 0
	for _, r := range answer.Msg.Results {
		if r.Entry == nil {
			code = missedExit(code, r)
		}
	}
	if err := a.show(answer.Msg, func() {
		a.line("%s", say.AddedToPlaylist(picked.asked, answer.Msg.Playlist, answer.Msg.Results))
	}); err != nil {
		return err
	}
	return exitWith(code)
}

func playlistRemove(ctx context.Context, a *app, args []string) error {
	words, err := a.words("playlist remove", args, "NAME", "ENTRY-ID")
	if err != nil {
		return err
	}
	answer, err := a.hub.RemoveEntry(ctx, connect.NewRequest(&hubv1.RemoveEntryRequest{Playlist: words[0], EntryId: words[1]}))
	if err != nil {
		return err
	}
	return a.show(answer.Msg, func() { a.line("%s", answer.Msg.Message) })
}

func playlistMove(ctx context.Context, a *app, args []string) error {
	words, err := a.words("playlist move", args, "NAME", "ENTRY-ID", "POSITION")
	if err != nil {
		return err
	}
	to, err := strconv.ParseInt(words[2], 10, 32)
	if err != nil || to < 1 {
		return misuse("Position must be 1 or greater.")
	}
	answer, err := a.hub.MoveEntry(ctx, connect.NewRequest(&hubv1.MoveEntryRequest{Playlist: words[0], EntryId: words[1], ToIndex: int32(to - 1)}))
	if err != nil {
		return err
	}
	return a.show(answer.Msg, func() { a.line("%s", answer.Msg.Message) })
}

func playlistPlay(ctx context.Context, a *app, args []string) error {
	flags := flag.NewFlagSet("playlist play", flag.ContinueOnError)
	start := flags.Int("start", 1, "")
	words, err := a.wordsAnd(flags, args, "NAME")
	if err != nil {
		return err
	}
	answer, err := a.hub.PlayPlaylist(ctx, connect.NewRequest(&hubv1.PlayPlaylistRequest{Playlist: words[0], StartIndex: int32(*start - 1)}))
	if err != nil {
		return err
	}
	return a.played(answer.Msg)
}

func playlistCover(ctx context.Context, a *app, args []string) error {
	flags := flag.NewFlagSet("playlist cover", flag.ContinueOnError)
	file := flags.String("image", "", "")
	id := flags.String("id", "", "")
	automatic := flags.Bool("automatic", false, "")
	words, err := a.wordsAnd(flags, args, "NAME")
	if err != nil {
		return err
	}
	request := &hubv1.SetPlaylistCoverRequest{Playlist: words[0]}
	switch {
	case *file != "" && *id == "" && !*automatic:
		raw, err := os.ReadFile(*file)
		if err != nil {
			return fault.Wrap(fault.InvalidRequest, "hub", err, "Cannot read image %s.", *file)
		}
		// Validate locally before sending so oversized files fail fast.
		if _, err := cover.Name(raw); err != nil {
			return err
		}
		request.Cover = &hubv1.SetPlaylistCoverRequest_Image{Image: raw}
	case *id != "" && *file == "" && !*automatic:
		request.Cover = &hubv1.SetPlaylistCoverRequest_SongId{SongId: *id}
	case *automatic && *file == "" && *id == "":
		request.Cover = &hubv1.SetPlaylistCoverRequest_Automatic{Automatic: true}
	default:
		return misuse("Pass one of --image FILE, --id SONG-ID, or --automatic.")
	}
	answer, err := a.hub.SetPlaylistCover(ctx, connect.NewRequest(request))
	if err != nil {
		return err
	}
	return a.show(answer.Msg, func() {
		if p := answer.Msg.Playlist; p.Cover == nil {
			a.line("%s has an automatic cover again.", p.Name)
		} else {
			a.line("%s has a new cover.", p.Name)
		}
	})
}

func playlistLibrary(ctx context.Context, a *app, args []string) error {
	if _, err := a.words("playlist library", args); err != nil {
		return err
	}
	answer, err := a.hub.ListLibraryPlaylists(ctx, connect.NewRequest(&hubv1.ListLibraryPlaylistsRequest{}))
	if err != nil {
		return err
	}
	return a.show(answer.Msg, func() {
		if len(answer.Msg.Playlists) == 0 {
			a.line("The phone's library has no playlists.")
		}
		for _, p := range answer.Msg.Playlists {
			a.line("%s", libraryLine(p))
		}
	})
}

func libraryLine(p *hubv1.LibraryPlaylist) string {
	return fmt.Sprintf("%s  %s, %d songs", p.ExternalId, p.Name, p.SongCount)
}

func playlistLink(ctx context.Context, a *app, args []string) error {
	flags := flag.NewFlagSet("playlist link", flag.ContinueOnError)
	library := flags.String("library", "", "")
	create := flags.Bool("create", false, "")
	words, err := a.parse(flags, args)
	if err != nil {
		return err
	}
	if len(words) > 1 || (*library != "") == *create || *create && len(words) == 0 {
		return misuse("Pass --library NAME-OR-ID, or a hub playlist name with --create.")
	}
	request := &hubv1.LinkPlaylistRequest{}
	if len(words) == 1 {
		request.Playlist = words[0]
	}
	if *library != "" {
		if request.ExternalId, err = a.libraryID(ctx, *library); err != nil {
			return err
		}
	}
	answer, err := a.hub.LinkPlaylist(ctx, connect.NewRequest(request))
	if err != nil {
		return err
	}
	return a.synced(answer.Msg)
}

func (a *app) libraryID(ctx context.Context, ref string) (string, error) {
	answer, err := a.hub.ListLibraryPlaylists(ctx, connect.NewRequest(&hubv1.ListLibraryPlaylistsRequest{}))
	if err != nil {
		return "", err
	}
	var named []*hubv1.LibraryPlaylist
	for _, p := range answer.Msg.Playlists {
		if p.ExternalId == ref {
			return ref, nil
		}
		if strings.EqualFold(strings.TrimSpace(p.Name), strings.TrimSpace(ref)) {
			named = append(named, p)
		}
	}
	switch len(named) {
	case 0:
		return "", fault.New(fault.NotFound, "hub", "The phone's library has no playlist %q. See: hub playlist library", ref)
	case 1:
		return named[0].ExternalId, nil
	}
	message := "The phone's library has several with that name; use an id:"
	for _, p := range named {
		message += "\n  " + libraryLine(p)
	}
	return "", fault.New(fault.Ambiguous, "hub", "%s", message)
}

func playlistSync(ctx context.Context, a *app, args []string) error {
	words, err := a.words("playlist sync", args, "NAME")
	if err != nil {
		return err
	}
	answer, err := a.hub.SyncPlaylist(ctx, connect.NewRequest(&hubv1.SyncPlaylistRequest{Playlist: words[0]}))
	if err != nil {
		return err
	}
	return a.synced(answer.Msg)
}

type syncResult interface {
	proto.Message
	GetPlaylist() *hubv1.Playlist
	GetMessage() string
}

// synced prints a link/sync response and exits unconfirmed if any entries remain pending.
func (a *app) synced(r syncResult) error {
	if err := a.show(r, func() {
		a.line("%s", say.Heading(r.GetPlaylist()))
		a.line("%s", r.GetMessage())
	}); err != nil {
		return err
	}
	for _, e := range r.GetPlaylist().GetEntries() {
		if e.State == hubv1.EntryState_ENTRY_STATE_PENDING {
			return exitWith(exitUnconfirmed)
		}
	}
	return nil
}
