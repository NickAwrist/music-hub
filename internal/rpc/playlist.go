package rpc

import (
	"context"

	"connectrpc.com/connect"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/playback"
	"github.com/NickAwrist/music-hub/internal/playlist"
	"github.com/NickAwrist/music-hub/internal/wire"
)

type playlistServer struct {
	playlists *playlist.Service
	playback  *playback.Service
}

func (s playlistServer) CreatePlaylist(ctx context.Context, r *connect.Request[hubv1.CreatePlaylistRequest]) (*connect.Response[hubv1.CreatePlaylistResponse], error) {
	p, err := s.playlists.Create(ctx, r.Msg.Name)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&hubv1.CreatePlaylistResponse{Playlist: wire.Playlist(p)}), nil
}

func (s playlistServer) ListPlaylists(ctx context.Context, _ *connect.Request[hubv1.ListPlaylistsRequest]) (*connect.Response[hubv1.ListPlaylistsResponse], error) {
	all, err := s.playlists.List(ctx)
	if err != nil {
		return nil, err
	}
	out := &hubv1.ListPlaylistsResponse{}
	for _, p := range all {
		out.Playlists = append(out.Playlists, wire.Playlist(p))
	}
	return connect.NewResponse(out), nil
}

func (s playlistServer) GetPlaylist(ctx context.Context, r *connect.Request[hubv1.GetPlaylistRequest]) (*connect.Response[hubv1.GetPlaylistResponse], error) {
	p, err := s.playlists.Get(ctx, r.Msg.Playlist)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&hubv1.GetPlaylistResponse{Playlist: wire.Playlist(p)}), nil
}

func (s playlistServer) RenamePlaylist(ctx context.Context, r *connect.Request[hubv1.RenamePlaylistRequest]) (*connect.Response[hubv1.RenamePlaylistResponse], error) {
	p, err := s.playlists.Rename(ctx, r.Msg.Playlist, r.Msg.Name)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&hubv1.RenamePlaylistResponse{Playlist: wire.Playlist(p)}), nil
}

func (s playlistServer) DeletePlaylist(ctx context.Context, r *connect.Request[hubv1.DeletePlaylistRequest]) (*connect.Response[hubv1.DeletePlaylistResponse], error) {
	if err := s.playlists.Delete(ctx, r.Msg.Playlist); err != nil {
		return nil, err
	}
	return connect.NewResponse(&hubv1.DeletePlaylistResponse{}), nil
}

func (s playlistServer) AddSongs(ctx context.Context, r *connect.Request[hubv1.AddSongsRequest]) (*connect.Response[hubv1.AddSongsResponse], error) {
	requests, err := s.playback.Wanted(ctx, songRequests(r.Msg.Songs), r.Msg.AddNowPlaying)
	if err != nil {
		return nil, err
	}
	p, results, err := s.playlists.Add(ctx, r.Msg.Playlist, requests)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&hubv1.AddSongsResponse{Playlist: wire.Playlist(p), Results: wire.AddedToPlaylist(results)}), nil
}

func (s playlistServer) RemoveEntry(ctx context.Context, r *connect.Request[hubv1.RemoveEntryRequest]) (*connect.Response[hubv1.RemoveEntryResponse], error) {
	p, message, err := s.playlists.Remove(ctx, r.Msg.Playlist, r.Msg.EntryId)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&hubv1.RemoveEntryResponse{Playlist: wire.Playlist(p), Message: message}), nil
}

func (s playlistServer) MoveEntry(ctx context.Context, r *connect.Request[hubv1.MoveEntryRequest]) (*connect.Response[hubv1.MoveEntryResponse], error) {
	p, message, err := s.playlists.Move(ctx, r.Msg.Playlist, r.Msg.EntryId, int(r.Msg.ToIndex))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&hubv1.MoveEntryResponse{Playlist: wire.Playlist(p), Message: message}), nil
}

func (s playlistServer) ListLibraryPlaylists(ctx context.Context, _ *connect.Request[hubv1.ListLibraryPlaylistsRequest]) (*connect.Response[hubv1.ListLibraryPlaylistsResponse], error) {
	all, err := s.playlists.Library(ctx)
	if err != nil {
		return nil, err
	}
	out := &hubv1.ListLibraryPlaylistsResponse{}
	for _, p := range all {
		out.Playlists = append(out.Playlists, &hubv1.LibraryPlaylist{ExternalId: p.ExternalID, Name: p.Name, SongCount: int32(p.Songs)})
	}
	return connect.NewResponse(out), nil
}

func (s playlistServer) LinkPlaylist(ctx context.Context, r *connect.Request[hubv1.LinkPlaylistRequest]) (*connect.Response[hubv1.LinkPlaylistResponse], error) {
	p, message, err := s.playlists.Link(ctx, r.Msg.Playlist, r.Msg.ExternalId)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&hubv1.LinkPlaylistResponse{Playlist: wire.Playlist(p), Message: message}), nil
}

func (s playlistServer) SyncPlaylist(ctx context.Context, r *connect.Request[hubv1.SyncPlaylistRequest]) (*connect.Response[hubv1.SyncPlaylistResponse], error) {
	p, message, err := s.playlists.Sync(ctx, r.Msg.Playlist)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&hubv1.SyncPlaylistResponse{Playlist: wire.Playlist(p), Message: message}), nil
}

func (s playlistServer) SetPlaylistCover(ctx context.Context, r *connect.Request[hubv1.SetPlaylistCoverRequest]) (*connect.Response[hubv1.SetPlaylistCoverResponse], error) {
	var p playlist.Playlist
	var err error = fault.New(fault.InvalidRequest, "rpc.playlist", "Give an image, a song or automatic.")
	switch c := r.Msg.Cover.(type) {
	case *hubv1.SetPlaylistCoverRequest_Image:
		p, err = s.playlists.SetCoverImage(ctx, r.Msg.Playlist, c.Image)
	case *hubv1.SetPlaylistCoverRequest_SongId:
		p, err = s.playlists.SetCoverSong(ctx, r.Msg.Playlist, c.SongId)
	case *hubv1.SetPlaylistCoverRequest_Automatic:
		if c.Automatic {
			p, err = s.playlists.ClearCover(ctx, r.Msg.Playlist)
		}
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&hubv1.SetPlaylistCoverResponse{Playlist: wire.Playlist(p)}), nil
}
