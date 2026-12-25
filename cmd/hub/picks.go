package main

import (
	"flag"
	"strings"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/say"
)

type repeated []string

func (r *repeated) String() string     { return strings.Join(*r, ", ") }
func (r *repeated) Set(s string) error { *r = append(*r, s); return nil }

type songPicks struct {
	songs, ids repeated
	nowPlaying bool
	asked      []string // Request labels in response order.
}

func (p *songPicks) register(flags *flag.FlagSet) {
	flags.Var(&p.songs, "song", "")
	flags.Var(&p.ids, "id", "")
	flags.BoolVar(&p.nowPlaying, "now-playing", false, "")
}

func (p *songPicks) requests() ([]*hubv1.PlaySongRequest, error) {
	var requests []*hubv1.PlaySongRequest
	for _, s := range p.songs {
		q, err := describe(s)
		if err != nil {
			return nil, err
		}
		requests = append(requests, &hubv1.PlaySongRequest{Target: &hubv1.PlaySongRequest_Query{Query: q}})
		p.asked = append(p.asked, s)
	}
	for _, id := range p.ids {
		requests = append(requests, &hubv1.PlaySongRequest{Target: &hubv1.PlaySongRequest_SongId{SongId: id}})
		p.asked = append(p.asked, id)
	}
	if p.nowPlaying {
		p.asked = append(p.asked, "what is playing now")
	}
	if len(p.asked) == 0 {
		return nil, misuse(`Specify songs with --song "Title | Artist", --id SONG-ID, or --now-playing.`)
	}
	return requests, nil
}

// describe parses "Title | Artist | Album" with optional artist and album.
func describe(s string) (*hubv1.SongQuery, error) {
	parts := strings.Split(s, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	if len(parts) > 3 || parts[0] == "" {
		return nil, misuse(`Invalid --song value %q; expected "Title | Artist" or "Title | Artist | Album".`, s)
	}
	parts = append(parts, "", "")
	return &hubv1.SongQuery{Title: parts[0], Artist: parts[1], Album: parts[2]}, nil
}

// missedExit merges exit codes across batch add misses; ambiguous choices take precedence.
func missedExit(code int, m say.Miss) int {
	switch {
	case len(m.GetChoices()) > 0:
		return exitNeedsChoice
	case code != 0:
		return code
	case m.GetError() != nil:
		return reasonExit(fault.Reason(m.GetError().Reason))
	default:
		return exitNotFound
	}
}
