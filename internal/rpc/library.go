package rpc

import (
	"cmp"
	"context"

	"connectrpc.com/connect"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/library"
	"github.com/NickAwrist/music-hub/internal/playback"
	"github.com/NickAwrist/music-hub/internal/song"
	"github.com/NickAwrist/music-hub/internal/wire"
)

const defaultPage = 100

type libraryServer struct {
	library  *library.Service
	playback *playback.Service
}

func view(v *hubv1.LibraryView) library.View {
	return library.View{Sort: library.Sort(v.GetSort()), Text: v.GetText()}
}

func (s libraryServer) ListSongs(ctx context.Context, r *connect.Request[hubv1.ListSongsRequest]) (*connect.Response[hubv1.ListSongsResponse], error) {
	page, err := s.library.List(ctx, view(r.Msg.View), int(r.Msg.Offset), cmp.Or(int(r.Msg.Limit), defaultPage))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&hubv1.ListSongsResponse{Songs: wire.Songs(page.Songs), TotalCount: int32(page.Total), Revision: page.Revision}), nil
}

func (s libraryServer) GetSong(ctx context.Context, r *connect.Request[hubv1.GetSongRequest]) (*connect.Response[hubv1.GetSongResponse], error) {
	item, in, err := s.library.Song(ctx, r.Msg.SongId)
	if err != nil {
		return nil, err
	}
	out := &hubv1.GetSongResponse{Song: wire.Song(item)}
	for _, p := range in {
		out.Playlists = append(out.Playlists, &hubv1.PlaylistRef{Id: p.ID, Name: p.Name})
	}
	return connect.NewResponse(out), nil
}

func (s libraryServer) AddToLibrary(ctx context.Context, r *connect.Request[hubv1.AddToLibraryRequest]) (*connect.Response[hubv1.AddToLibraryResponse], error) {
	requests, err := s.playback.Wanted(ctx, songRequests(r.Msg.Songs), r.Msg.AddNowPlaying)
	if err != nil {
		return nil, err
	}
	results, err := s.library.Add(ctx, requests)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&hubv1.AddToLibraryResponse{Results: wire.AddedToLibrary(results)}), nil
}

func (s libraryServer) RemoveFromLibrary(ctx context.Context, r *connect.Request[hubv1.RemoveFromLibraryRequest]) (*connect.Response[hubv1.RemoveFromLibraryResponse], error) {
	if err := s.library.Remove(ctx, r.Msg.SongId); err != nil {
		return nil, err
	}
	return connect.NewResponse(&hubv1.RemoveFromLibraryResponse{}), nil
}

// ImportSongs imports tracks from Apple Music (the only provider the iOS app reads).
func (s libraryServer) ImportSongs(ctx context.Context, r *connect.Request[hubv1.ImportSongsRequest]) (*connect.Response[hubv1.ImportSongsResponse], error) {
	songs := make([]song.LibrarySong, len(r.Msg.Songs))
	for i, l := range r.Msg.Songs {
		songs[i] = wire.LibrarySong(l)
	}
	kept, added, err := s.library.Import(ctx, song.ProviderAppleMusic, songs)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&hubv1.ImportSongsResponse{Songs: wire.Songs(kept), AddedCount: int32(added)}), nil
}

func (s libraryServer) SetSongCover(ctx context.Context, r *connect.Request[hubv1.SetSongCoverRequest]) (*connect.Response[hubv1.SetSongCoverResponse], error) {
	item, err := s.library.SetCover(ctx, r.Msg.SongId, r.Msg.Image)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&hubv1.SetSongCoverResponse{Song: wire.Song(item)}), nil
}
