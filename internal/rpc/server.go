// Package rpc authenticates requests and exposes Music Hub services over Connect RPC.
package rpc

import (
	"net/http"

	"connectrpc.com/connect"

	"github.com/NickAwrist/music-hub/gen/hub/v1/hubv1connect"
	"github.com/NickAwrist/music-hub/internal/cover"
	"github.com/NickAwrist/music-hub/internal/device"
	"github.com/NickAwrist/music-hub/internal/library"
	"github.com/NickAwrist/music-hub/internal/pairing"
	"github.com/NickAwrist/music-hub/internal/playback"
	"github.com/NickAwrist/music-hub/internal/playlist"
	"github.com/NickAwrist/music-hub/internal/song"
)

const maxRequestBytes = 4 << 20

// Services holds the dependencies served by Handler.
type Services struct {
	Finder    *song.Finder
	Playback  *playback.Service
	Playlists *playlist.Service
	Library   *library.Service
	Covers    *cover.Store
	Devices   *device.Hub
	Pairing   *pairing.Service
	LocalKey  string
}

// Handler returns an http.Handler serving all Connect RPC procedures and cover images.
func Handler(s Services) http.Handler {
	keys := guard{localKey: s.LocalKey, pairing: s.Pairing}
	options := connect.WithHandlerOptions(
		connect.WithInterceptors(handleErrors{}, keys),
		connect.WithReadMaxBytes(maxRequestBytes),
	)
	mux := http.NewServeMux()
	mux.Handle(hubv1connect.NewCatalogServiceHandler(catalogServer{s.Finder}, options))
	mux.Handle(hubv1connect.NewPlaybackServiceHandler(playbackServer{s.Playback, s.Playlists, s.Library}, options))
	mux.Handle(hubv1connect.NewPlaylistServiceHandler(playlistServer{s.Playlists, s.Playback}, options))
	mux.Handle(hubv1connect.NewLibraryServiceHandler(libraryServer{s.Library, s.Playback}, options))
	mux.Handle("GET "+cover.Path+"{name}", coverServer{s.Covers, keys})
	path, devices := hubv1connect.NewDeviceServiceHandler(deviceServer{s.Devices}, options)
	mux.Handle(path, withWriter(devices))
	mux.Handle(hubv1connect.NewPairingServiceHandler(pairingServer{s.Pairing, s.Devices}, options))
	return catchRefusals(mux)
}
