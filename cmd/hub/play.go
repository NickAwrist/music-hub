package main

import (
	"context"
	"flag"
	"strings"

	"connectrpc.com/connect"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/config"
	"github.com/NickAwrist/music-hub/internal/say"
)

type songFlags struct{ by, from, version, text string }

func (s *songFlags) register(flags *flag.FlagSet) {
	flags.StringVar(&s.by, "by", "", "")
	flags.StringVar(&s.from, "from", "", "")
	flags.StringVar(&s.version, "version", "", "")
	flags.StringVar(&s.text, "text", "", "")
}

func (s songFlags) query(title string) *hubv1.SongQuery {
	return &hubv1.SongQuery{Title: title, Artist: s.by, Album: s.from, Version: s.version, Text: s.text}
}

func play(ctx context.Context, a *app, args []string) error {
	flags := flag.NewFlagSet("play", flag.ContinueOnError)
	var described songFlags
	described.register(flags)
	id := flags.String("id", "", "")
	words, err := a.parse(flags, args)
	if err != nil {
		return err
	}
	title := strings.Join(words, " ")
	request := &hubv1.PlaySongRequest{}
	switch {
	case *id != "" && title == "":
		request.Target = &hubv1.PlaySongRequest_SongId{SongId: *id}
	case *id == "" && (title != "") != (described.text != ""):
		request.Target = &hubv1.PlaySongRequest_Query{Query: described.query(title)}
	default:
		return misuse("Pass exactly one of a title, --text, or --id.")
	}
	answer, err := a.hub.PlaySong(ctx, connect.NewRequest(request))
	if err != nil {
		return err
	}
	return a.played(answer.Msg)
}

func (a *app) played(r *hubv1.PlayResponse) error {
	if err := a.show(r, func() { a.line("%s", say.Played(r, "Play one with: hub play --id SONG-ID")) }); err != nil {
		return err
	}
	return outcomeExit(r.Outcome, r.Simulated)
}

func search(ctx context.Context, a *app, args []string) error {
	flags := flag.NewFlagSet("search", flag.ContinueOnError)
	var described songFlags
	described.register(flags)
	limit := flags.Int("limit", 5, "")
	words, err := a.parse(flags, args)
	if err != nil {
		return err
	}
	title := strings.Join(words, " ")
	if described == (songFlags{}) {
		described.text, title = title, ""
	}
	if title == "" && described.text == "" {
		return misuse("Provide a search query.")
	}
	answer, err := a.hub.SearchSongs(ctx, connect.NewRequest(&hubv1.SearchSongsRequest{Query: described.query(title), Limit: int32(*limit)}))
	if err != nil {
		return err
	}
	found := answer.Msg.Matches
	if err := a.show(answer.Msg, func() { a.line("%s", say.Found(found)) }); err != nil {
		return err
	}
	if len(found) == 0 {
		return exitWith(exitNotFound)
	}
	return nil
}

func control(name string) command {
	return func(ctx context.Context, a *app, args []string) error {
		words, err := a.parse(flag.NewFlagSet(name, flag.ContinueOnError), args)
		if err != nil {
			return err
		}
		if len(words) > 0 {
			return misuse("hub %s takes no positional arguments.", name)
		}
		answer, err := a.hub.Control(ctx, connect.NewRequest(&hubv1.ControlRequest{Action: say.Buttons[name].Action}))
		if err != nil {
			return err
		}
		r := answer.Msg
		if err := a.show(r, func() { a.line("%s", say.Pressed(name, r)) }); err != nil {
			return err
		}
		return outcomeExit(r.Outcome, r.Simulated)
	}
}

func now(ctx context.Context, a *app, args []string) error {
	if _, err := a.parse(flag.NewFlagSet("now", flag.ContinueOnError), args); err != nil {
		return err
	}
	answer, err := a.hub.GetNowPlaying(ctx, connect.NewRequest(&hubv1.GetNowPlayingRequest{}))
	if err != nil {
		return err
	}
	return a.show(answer.Msg, func() { a.line("%s", say.NowPlaying(answer.Msg.NowPlaying)) })
}

func status(ctx context.Context, a *app, args []string) error {
	if _, err := a.parse(flag.NewFlagSet("status", flag.ContinueOnError), args); err != nil {
		return err
	}
	answer, err := a.hub.GetNowPlaying(ctx, connect.NewRequest(&hubv1.GetNowPlayingRequest{}))
	if err != nil {
		return err
	}
	return a.show(answer.Msg, func() {
		a.line("Hub URL: %s", config.HubURL())
		a.line("%s", say.NowPlaying(answer.Msg.NowPlaying))
	})
}
