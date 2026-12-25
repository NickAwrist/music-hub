// Command hubd runs the Music Hub server.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/NickAwrist/music-hub/internal/catalog"
	"github.com/NickAwrist/music-hub/internal/config"
	"github.com/NickAwrist/music-hub/internal/connector"
	"github.com/NickAwrist/music-hub/internal/cover"
	"github.com/NickAwrist/music-hub/internal/device"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/library"
	"github.com/NickAwrist/music-hub/internal/pairing"
	"github.com/NickAwrist/music-hub/internal/playback"
	"github.com/NickAwrist/music-hub/internal/playlist"
	"github.com/NickAwrist/music-hub/internal/rail"
	"github.com/NickAwrist/music-hub/internal/rpc"
	"github.com/NickAwrist/music-hub/internal/song"
	"github.com/NickAwrist/music-hub/internal/store"
)

func main() {
	listen := flag.String("listen", config.DefaultListen, "loopback address to listen on")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *listen); err != nil {
		fault.Handle("hubd", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, listen string) error {
	if err := requireLoopback(listen); err != nil {
		return err
	}
	address, err := config.Address()
	if err != nil {
		return err
	}
	stateDir, err := config.StateDir()
	if err != nil {
		return err
	}
	localKey, err := config.EnsureLocalKey(stateDir)
	if err != nil {
		return err
	}
	db, err := store.Open(ctx, filepath.Join(stateDir, "hub.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}

	apple := catalog.NewITunes(&http.Client{}, config.CatalogURL())
	finder := song.NewFinder(apple, db)
	details := song.NewDetails(apple, db)
	phones := device.NewHub(device.DefaultConfig())
	player := playback.New(finder, rail.All(phones), phones, playback.ReportWait)
	covers, err := cover.NewStore(filepath.Join(stateDir, "covers"), db)
	if err != nil {
		return err
	}
	playlists := playlist.New(db, finder, db, device.NewLibrary(phones), details, covers)
	phones.Listen(player, func() error { return playlists.SendPending(ctx) })
	fault.Go("song details", func() error { return details.Run(ctx) })
	fault.Go("clear old covers", func() error { return covers.Sweep(ctx) })
	fault.Go("settle playlists", func() error { return settle(ctx, playlists) })

	lib := library.New(db, finder, covers, details)
	connected := make(chan struct{})
	fault.Go("connector", func() error {
		defer close(connected)
		return connect(ctx, connector.Services{Finder: finder, Playback: player, Playlists: playlists, Library: lib})
	})
	defer func() { cancel(); <-connected }()

	server := &http.Server{
		Handler: rpc.Handler(rpc.Services{
			Finder:    finder,
			Playback:  player,
			Playlists: playlists,
			Library:   lib,
			Covers:    covers,
			Devices:   phones,
			Pairing:   pairing.New(db, address),
			LocalKey:  localKey,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	slog.Info("hubd is listening", "on", listener.Addr().String(), "address", cmp.Or(address, "not set"))
	return serve(ctx, server, listener)
}

// connect runs the optional Claude MCP connector on its own loopback listener.
// hubd keeps running if the connector is unset or fails to start.
func connect(ctx context.Context, services connector.Services) error {
	settings, err := config.LoadConnector()
	if err != nil || settings == nil {
		return err
	}
	if err := requireLoopback(settings.Listen); err != nil {
		return err
	}
	listener, err := net.Listen("tcp", settings.Listen)
	if err != nil {
		return err
	}
	slog.Info("the connector is listening", "on", listener.Addr().String(), "host", settings.Host)
	return serve(ctx, connector.Server(ctx, *settings, services), listener)
}

// serve runs server until ctx is canceled, propagating cancellation to open streams.
func serve(ctx context.Context, server *http.Server, listener net.Listener) error {
	server.BaseContext = func(net.Listener) context.Context { return ctx }
	stopped := make(chan error, 1)
	go func() {
		<-ctx.Done()
		grace, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		stopped <- server.Shutdown(grace)
	}()
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return <-stopped
}

// settle periodically reconciles unconfirmed phone library changes.
func settle(ctx context.Context, playlists *playlist.Service) error {
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			if err := playlists.Settle(ctx); err != nil && ctx.Err() == nil {
				fault.Handle("playlist.settle", err)
			}
		}
	}
}

// requireLoopback restricts hubd to loopback; phones connect through Tailscale.
func requireLoopback(listen string) error {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return fault.New(fault.InvalidRequest, "hubd", "hubd only listens on loopback, not on %q.", host)
	}
	return nil
}
