package main

import (
	"context"
	"flag"
	"strings"

	"connectrpc.com/connect"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/say"
	"github.com/NickAwrist/music-hub/internal/wire"
)

var libraryCommands = map[string]command{
	"list":   libraryList,
	"search": librarySearch,
	"add":    libraryAdd,
	"remove": libraryRemove,
}

func library(ctx context.Context, a *app, args []string) error {
	if len(args) == 0 || libraryCommands[args[0]] == nil {
		return misuse("Specify a library subcommand.")
	}
	return libraryCommands[args[0]](ctx, a, args[1:])
}

type libraryPart struct {
	sort         string
	start, limit int
}

func (p *libraryPart) register(flags *flag.FlagSet) {
	flags.StringVar(&p.sort, "sort", "recent", "")
	flags.IntVar(&p.start, "start", 1, "")
	flags.IntVar(&p.limit, "limit", 50, "")
}

func libraryList(ctx context.Context, a *app, args []string) error {
	flags := flag.NewFlagSet("library list", flag.ContinueOnError)
	var part libraryPart
	part.register(flags)
	if _, err := a.wordsAnd(flags, args); err != nil {
		return err
	}
	return a.songs(ctx, part, "")
}

func librarySearch(ctx context.Context, a *app, args []string) error {
	flags := flag.NewFlagSet("library search", flag.ContinueOnError)
	var part libraryPart
	part.register(flags)
	words, err := a.parse(flags, args)
	if err != nil {
		return err
	}
	if len(words) == 0 {
		return misuse("Provide a search query.")
	}
	return a.songs(ctx, part, strings.Join(words, " "))
}

func (a *app) songs(ctx context.Context, part libraryPart, text string) error {
	sort, known := wire.LibrarySorts[part.sort]
	if !known {
		return misuse("--sort must be recent, title, or artist.")
	}
	if part.start < 1 || part.limit < 1 {
		return misuse("--start and --limit must be 1 or greater.")
	}
	answer, err := a.hub.ListSongs(ctx, connect.NewRequest(&hubv1.ListSongsRequest{
		View: &hubv1.LibraryView{Sort: sort, Text: text}, Offset: int32(part.start - 1), Limit: int32(part.limit),
	}))
	if err != nil {
		return err
	}
	found := answer.Msg
	if err := a.show(found, func() {
		a.line("%s", say.Library(found, part.start, text, "See others with --start and --limit."))
	}); err != nil {
		return err
	}
	if found.TotalCount == 0 && text != "" {
		return exitWith(exitNotFound)
	}
	return nil
}

func libraryAdd(ctx context.Context, a *app, args []string) error {
	flags := flag.NewFlagSet("library add", flag.ContinueOnError)
	var picked songPicks
	picked.register(flags)
	if _, err := a.wordsAnd(flags, args); err != nil {
		return err
	}
	songs, err := picked.requests()
	if err != nil {
		return err
	}
	answer, err := a.hub.AddToLibrary(ctx, connect.NewRequest(&hubv1.AddToLibraryRequest{Songs: songs, AddNowPlaying: picked.nowPlaying}))
	if err != nil {
		return err
	}
	code := 0
	for _, r := range answer.Msg.Results {
		if r.Song == nil {
			code = missedExit(code, r)
		}
	}
	if err := a.show(answer.Msg, func() { a.line("%s", say.AddedToLibrary(picked.asked, answer.Msg.Results)) }); err != nil {
		return err
	}
	return exitWith(code)
}

func libraryRemove(ctx context.Context, a *app, args []string) error {
	words, err := a.words("library remove", args, "SONG-ID")
	if err != nil {
		return err
	}
	answer, err := a.hub.RemoveFromLibrary(ctx, connect.NewRequest(&hubv1.RemoveFromLibraryRequest{SongId: words[0]}))
	if err != nil {
		return err
	}
	return a.show(answer.Msg, func() { a.line("Removed from the library.") })
}
