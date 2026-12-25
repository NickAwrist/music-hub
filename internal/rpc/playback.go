package rpc

import (
	"context"
	"fmt"

	"connectrpc.com/connect"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/door"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/library"
	"github.com/NickAwrist/music-hub/internal/playback"
	"github.com/NickAwrist/music-hub/internal/playlist"
	"github.com/NickAwrist/music-hub/internal/wire"
)

type playbackServer struct {
	playback  *playback.Service
	playlists *playlist.Service
	library   *library.Service
}

func (s playbackServer) PlaySong(ctx context.Context, r *connect.Request[hubv1.PlaySongRequest]) (*connect.Response[hubv1.PlayResponse], error) {
	wanted := songRequest(r.Msg)
	answer, err := s.playback.PlaySong(ctx, wanted)
	return played(wanted.String(), answer, err)
}

func (s playbackServer) PlayPlaylist(ctx context.Context, r *connect.Request[hubv1.PlayPlaylistRequest]) (*connect.Response[hubv1.PlayResponse], error) {
	list, songs, start, err := s.playlists.From(ctx, r.Msg.Playlist, r.Msg.StartEntryId, int(r.Msg.StartIndex))
	if err != nil {
		return nil, err
	}
	answer, err := s.playback.PlaySongs(ctx, songs, start)
	return played(fmt.Sprintf("%s, from song %d", list.Name, start+1), answer, err)
}

func (s playbackServer) PlayLibrary(ctx context.Context, r *connect.Request[hubv1.PlayLibraryRequest]) (*connect.Response[hubv1.PlayResponse], error) {
	songs, start, err := s.library.From(ctx, view(r.Msg.View), r.Msg.StartSongId)
	if err != nil {
		return nil, err
	}
	answer, err := s.playback.PlayLong(ctx, songs, start)
	return played(fmt.Sprintf("the library, from song %d", start+1), answer, err)
}

func (s playbackServer) Control(ctx context.Context, r *connect.Request[hubv1.ControlRequest]) (*connect.Response[hubv1.ControlResponse], error) {
	if _, known := hubv1.TransportAction_name[int32(r.Msg.Action)]; !known || r.Msg.Action == 0 {
		return nil, fault.New(fault.InvalidRequest, "rpc.playback", "Say which button to press.")
	}
	done, err := s.playback.Control(ctx, playback.Action(r.Msg.Action))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(wire.Control(done)), nil
}

func (s playbackServer) GetNowPlaying(ctx context.Context, _ *connect.Request[hubv1.GetNowPlayingRequest]) (*connect.Response[hubv1.GetNowPlayingResponse], error) {
	return connect.NewResponse(&hubv1.GetNowPlayingResponse{NowPlaying: wire.NowPlaying(s.playback.Now(ctx))}), nil
}

func played(asked string, r playback.Response, err error) (*connect.Response[hubv1.PlayResponse], error) {
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(door.Played(asked, r)), nil
}
