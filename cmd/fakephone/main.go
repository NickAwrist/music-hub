// Command fakephone simulates the iPhone app for tests with no audio output.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"connectrpc.com/connect"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/client"
)

var misbehaviours = []string{
	"twice",   // Handle every command twice and report twice.
	"late",    // Wait until each command expires before handling it.
	"drop",    // Drop the stream on the first command, then reconnect.
	"hold",    // Report waiting for audio.
	"fail",    // Fail every command.
	"mute",    // Execute commands but report results only for library reads.
	"partial", // Return only half of a library playlist.
}

func main() {
	stateDir := flag.String("state", "", "folder for this phone's key and library (required)")
	link := flag.String("pair", "", "musichub://pair link to pair with first")
	misbehave := flag.String("misbehave", "", "one of "+strings.Join(misbehaviours, ", "))
	songLength := flag.Duration("song-length", 0, "pretend every song is this long (default: its real length)")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *stateDir, *link, *misbehave, *songLength); err != nil && ctx.Err() == nil {
		slog.Error("stand-in phone stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, stateDir, link, misbehave string, songLength time.Duration) error {
	if stateDir == "" {
		return errors.New("--state is required")
	}
	if misbehave != "" && !slices.Contains(misbehaviours, misbehave) {
		return fmt.Errorf("unknown misbehaviour %q", misbehave)
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	keyPath := filepath.Join(stateDir, "phone.json")
	if link != "" {
		if err := pair(ctx, keyPath, link); err != nil {
			return err
		}
	}
	var id identity
	if err := load(keyPath, &id); err != nil {
		return fmt.Errorf("this phone isn't paired yet: %w", err)
	}
	lib, err := openLibrary(filepath.Join(stateDir, "library.json"))
	if err != nil {
		return err
	}
	p := &phone{id: id, hub: client.New(id.Address, id.Key), library: lib, misbehave: misbehave, songLength: songLength}
	for ctx.Err() == nil {
		err := p.connect(ctx)
		if connect.CodeOf(err) == connect.CodeUnauthenticated {
			return err
		}
		slog.Info("stream ended; connecting again", "reason", err)
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
	return ctx.Err()
}

type identity struct {
	Address string `json:"address"`
	ID      string `json:"id"`
	Key     string `json:"key"`
}

func pair(ctx context.Context, keyPath, link string) error {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "musichub" || u.Host != "pair" {
		return errors.New("that is not a musichub://pair link")
	}
	address := u.Query().Get("url")
	answer, err := client.New(address, "").Pair(ctx, connect.NewRequest(&hubv1.PairRequest{
		Code: u.Query().Get("code"), DeviceName: "Stand-in phone",
	}))
	if err != nil {
		return err
	}
	slog.Info("paired", "id", answer.Msg.DeviceId)
	return save(keyPath, identity{Address: address, ID: answer.Msg.DeviceId, Key: answer.Msg.DeviceKey})
}

func load(path string, into any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
}

func save(path string, value any) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o600)
}

func openLibrary(path string) (*library, error) {
	l := &library{path: path}
	err := load(path, &l.Playlists)
	if errors.Is(err, fs.ErrNotExist) {
		l.Playlists = startingLibrary()
		return l, l.save()
	}
	return l, err
}
