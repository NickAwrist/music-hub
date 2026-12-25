package rpc

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"slices"
	"strings"

	"connectrpc.com/connect"

	"github.com/NickAwrist/music-hub/gen/hub/v1/hubv1connect"
	"github.com/NickAwrist/music-hub/internal/cover"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/pairing"
)

type caller int

const (
	stranger caller = iota
	commandLine
	phone
)

// allowed maps each RPC procedure to authorized caller roles; unlisted procedures are denied.
var allowed = map[string][]caller{
	hubv1connect.CatalogServiceSearchSongsProcedure: {commandLine, phone},

	hubv1connect.PlaybackServicePlaySongProcedure:      {commandLine, phone},
	hubv1connect.PlaybackServicePlayPlaylistProcedure:  {commandLine, phone},
	hubv1connect.PlaybackServicePlayLibraryProcedure:   {commandLine, phone},
	hubv1connect.PlaybackServiceControlProcedure:       {commandLine, phone},
	hubv1connect.PlaybackServiceGetNowPlayingProcedure: {commandLine, phone},

	hubv1connect.PlaylistServiceListPlaylistsProcedure:        {commandLine, phone},
	hubv1connect.PlaylistServiceGetPlaylistProcedure:          {commandLine, phone},
	hubv1connect.PlaylistServiceCreatePlaylistProcedure:       {commandLine, phone},
	hubv1connect.PlaylistServiceRenamePlaylistProcedure:       {commandLine, phone},
	hubv1connect.PlaylistServiceDeletePlaylistProcedure:       {commandLine, phone},
	hubv1connect.PlaylistServiceAddSongsProcedure:             {commandLine, phone},
	hubv1connect.PlaylistServiceRemoveEntryProcedure:          {commandLine, phone},
	hubv1connect.PlaylistServiceMoveEntryProcedure:            {commandLine, phone},
	hubv1connect.PlaylistServiceListLibraryPlaylistsProcedure: {commandLine, phone},
	hubv1connect.PlaylistServiceLinkPlaylistProcedure:         {commandLine, phone},
	hubv1connect.PlaylistServiceSyncPlaylistProcedure:         {commandLine, phone},
	hubv1connect.PlaylistServiceSetPlaylistCoverProcedure:     {commandLine, phone},

	hubv1connect.LibraryServiceListSongsProcedure:         {commandLine, phone},
	hubv1connect.LibraryServiceGetSongProcedure:           {commandLine, phone},
	hubv1connect.LibraryServiceAddToLibraryProcedure:      {commandLine, phone},
	hubv1connect.LibraryServiceRemoveFromLibraryProcedure: {commandLine, phone},
	hubv1connect.LibraryServiceImportSongsProcedure:       {commandLine, phone},
	hubv1connect.LibraryServiceSetSongCoverProcedure:      {commandLine, phone},
	cover.Path: {commandLine, phone},

	hubv1connect.DeviceServiceConnectProcedure:        {phone},
	hubv1connect.DeviceServiceReportPlaybackProcedure: {phone},
	hubv1connect.DeviceServiceReportResultProcedure:   {phone},

	hubv1connect.PairingServiceStartPairingProcedure: {commandLine},
	hubv1connect.PairingServicePairProcedure:         {stranger, commandLine, phone},
	hubv1connect.PairingServiceListDevicesProcedure:  {commandLine},
	hubv1connect.PairingServiceRemoveDeviceProcedure: {commandLine},
}

type deviceKey struct{}

func deviceID(ctx context.Context) string {
	id, _ := ctx.Value(deviceKey{}).(string)
	return id
}

type guard struct {
	localKey string
	pairing  *pairing.Service
}

func (g guard) admit(ctx context.Context, procedure string, header http.Header) (context.Context, error) {
	who := stranger
	if key, ok := strings.CutPrefix(header.Get("Authorization"), "Bearer "); ok {
		if subtle.ConstantTimeCompare([]byte(key), []byte(g.localKey)) == 1 {
			who = commandLine
		} else {
			d, err := g.pairing.Authenticate(ctx, key)
			switch {
			case err == nil:
				who, ctx = phone, context.WithValue(ctx, deviceKey{}, d.ID)
			case !errors.Is(err, fault.Unauthenticated):
				return nil, err
			}
		}
	}
	if slices.Contains(allowed[procedure], who) {
		return ctx, nil
	}
	if who == stranger {
		return nil, fault.New(fault.Unauthenticated, "rpc.auth", "A valid key is needed.")
	}
	return nil, fault.New(fault.Forbidden, "rpc.auth", "This key can't do that.")
}

func (g guard) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, r connect.AnyRequest) (connect.AnyResponse, error) {
		ctx, err := g.admit(ctx, r.Spec().Procedure, r.Header())
		if err != nil {
			return nil, err
		}
		return next(ctx, r)
	}
}

func (g guard) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		ctx, err := g.admit(ctx, conn.Spec().Procedure, conn.RequestHeader())
		if err != nil {
			return err
		}
		return next(ctx, conn)
	}
}

func (g guard) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}
