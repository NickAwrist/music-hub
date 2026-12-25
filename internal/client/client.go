// Package client provides a Connect RPC client for hub and fakephone.
package client

import (
	"context"
	"net/http"

	"connectrpc.com/connect"

	"github.com/NickAwrist/music-hub/gen/hub/v1/hubv1connect"
)

type Client struct {
	hubv1connect.CatalogServiceClient
	hubv1connect.PlaybackServiceClient
	hubv1connect.PlaylistServiceClient
	hubv1connect.LibraryServiceClient
	hubv1connect.DeviceServiceClient
	hubv1connect.PairingServiceClient
}

// New returns a Client that attaches key as a Bearer token when non-empty.
func New(url, key string) Client {
	h := &http.Client{}
	options := connect.WithInterceptors(bearer(key))
	return Client{
		CatalogServiceClient:  hubv1connect.NewCatalogServiceClient(h, url, options),
		PlaybackServiceClient: hubv1connect.NewPlaybackServiceClient(h, url, options),
		PlaylistServiceClient: hubv1connect.NewPlaylistServiceClient(h, url, options),
		LibraryServiceClient:  hubv1connect.NewLibraryServiceClient(h, url, options),
		DeviceServiceClient:   hubv1connect.NewDeviceServiceClient(h, url, options),
		PairingServiceClient:  hubv1connect.NewPairingServiceClient(h, url, options),
	}
}

type bearer string

func (b bearer) sign(h http.Header) {
	if b != "" {
		h.Set("Authorization", "Bearer "+string(b))
	}
}

func (b bearer) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, r connect.AnyRequest) (connect.AnyResponse, error) {
		b.sign(r.Header())
		return next(ctx, r)
	}
}

func (b bearer) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		conn := next(ctx, spec)
		b.sign(conn.RequestHeader())
		return conn
	}
}

func (b bearer) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}
