package rpc

import (
	"context"

	"connectrpc.com/connect"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/song"
	"github.com/NickAwrist/music-hub/internal/wire"
)

const defaultMatches = 10

type catalogServer struct{ finder *song.Finder }

func (s catalogServer) SearchSongs(ctx context.Context, r *connect.Request[hubv1.SearchSongsRequest]) (*connect.Response[hubv1.SearchSongsResponse], error) {
	limit := int(r.Msg.Limit)
	if limit <= 0 {
		limit = defaultMatches
	}
	found, err := s.finder.Search(ctx, query(r.Msg.Query), limit)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&hubv1.SearchSongsResponse{Matches: wire.Matches(found)}), nil
}

func songRequests(rs []*hubv1.PlaySongRequest) []song.Request {
	var out []song.Request
	for _, r := range rs {
		out = append(out, songRequest(r))
	}
	return out
}

func songRequest(r *hubv1.PlaySongRequest) song.Request {
	return song.Request{ID: r.GetSongId(), Query: query(r.GetQuery())}
}

func query(q *hubv1.SongQuery) song.Query {
	return song.Query{Title: q.GetTitle(), Artist: q.GetArtist(), Album: q.GetAlbum(), Version: q.GetVersion(), Text: q.GetText()}
}
