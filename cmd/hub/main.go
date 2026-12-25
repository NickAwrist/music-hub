// Command hub is the Music Hub CLI.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/NickAwrist/music-hub/internal/client"
	"github.com/NickAwrist/music-hub/internal/config"
	"github.com/NickAwrist/music-hub/internal/fault"
)

const usage = `hub finds recordings in Apple Music and plays them on your iPhone.

  hub play "Title" [--by ARTIST] [--from ALBUM-OR-FILM] [--version "live"]
  hub play --id SONG-ID
  hub play --text "free words"
  hub search WORDS... | "Title" --by ARTIST [--from ...] [--limit N]
  hub now | pause | resume | next | previous | stop

  hub playlist create NAME
  hub playlist list
  hub playlist show NAME
  hub playlist rename NAME NEW-NAME
  hub playlist delete NAME
  hub playlist add NAME --song "Title | Artist | Album" [--song ...] [--id SONG-ID] [--now-playing]
  hub playlist remove NAME ENTRY-ID
  hub playlist move NAME ENTRY-ID POSITION
  hub playlist play NAME [--start POSITION]
  hub playlist library                      playlists in the phone library
  hub playlist link --library NAME-OR-ID    import one as a new hub playlist
  hub playlist link NAME --library NAME-OR-ID
  hub playlist link NAME --create           create it in the phone library
  hub playlist sync NAME
  hub playlist cover NAME --image FILE | --id SONG-ID | --automatic

  hub library list [--sort recent|title|artist] [--start POSITION] [--limit N]
  hub library search WORDS... [--sort ...]
  hub library add --song "Title | Artist | Album" [--song ...] [--id SONG-ID] [--now-playing]
  hub library remove SONG-ID                requires removing from playlists first

  hub status
  hub pair [--no-wait]
  hub devices [remove DEVICE-ID]

Every command takes --json. Positions count from 1. NAME may be an ID.
` + exitCodesHelpText

type app struct {
	hub  client.Client
	out  io.Writer
	json bool
}

type command func(ctx context.Context, a *app, args []string) error

var commands = map[string]command{
	"play":     play,
	"search":   search,
	"now":      now,
	"pause":    control("pause"),
	"resume":   control("resume"),
	"next":     control("next"),
	"previous": control("previous"),
	"stop":     control("stop"),
	"playlist": playlist,
	"library":  library,
	"status":   status,
	"pair":     pair,
	"devices":  devices,
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	args := os.Args[1:]
	// Detect --json before flag parsing so usage errors also emit JSON.
	a := &app{out: os.Stdout, json: slices.Contains(args, "--json")}
	code := a.finish(ctx, a.run(ctx, args), os.Stderr)
	stop()
	os.Exit(code)
}

func (a *app) run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return fault.New(fault.InvalidRequest, "hub", "%s", usage)
	}
	switch args[0] {
	case "help", "-h", "--help":
		_, err := fmt.Fprintln(a.out, usage)
		return err
	}
	run := commands[args[0]]
	if run == nil {
		return misuse("Unknown command %q.", args[0])
	}
	return run(ctx, a, args[1:])
}

func (a *app) connect() error {
	stateDir, err := config.StateDir()
	if err != nil {
		return err
	}
	key, err := config.LocalKey(stateDir)
	if err != nil {
		return err
	}
	a.hub = client.New(config.HubURL(), key)
	return nil
}

// parse accepts flags in any position relative to positional arguments, then connects.
func (a *app) parse(flags *flag.FlagSet, args []string) ([]string, error) {
	flags.SetOutput(io.Discard)
	flags.BoolVar(&a.json, "json", a.json, "")
	var words []string
	for {
		if err := flags.Parse(args); err != nil {
			return nil, misuse("%s", err)
		}
		if flags.NArg() == 0 {
			return words, a.connect()
		}
		words, args = append(words, flags.Arg(0)), flags.Args()[1:]
	}
}

func (a *app) words(name string, args []string, wanted ...string) ([]string, error) {
	return a.wordsAnd(flag.NewFlagSet(name, flag.ContinueOnError), args, wanted...)
}

func (a *app) wordsAnd(flags *flag.FlagSet, args []string, wanted ...string) ([]string, error) {
	words, err := a.parse(flags, args)
	if err == nil && len(words) != len(wanted) {
		if len(wanted) == 0 {
			return nil, misuse("hub %s takes only flags.", flags.Name())
		}
		return nil, misuse("hub %s needs: %s. Put quotes around names with spaces.", flags.Name(), strings.Join(wanted, ", "))
	}
	return words, err
}

func (a *app) show(m proto.Message, text func()) error {
	if !a.json {
		text()
		return nil
	}
	raw, err := protojson.MarshalOptions{EmitUnpopulated: true}.Marshal(m)
	if err != nil {
		return err
	}
	// Normalize protojson's intentionally randomized whitespace.
	encoder := json.NewEncoder(a.out)
	encoder.SetEscapeHTML(false) // Keep '&' unescaped in pairing links.
	return encoder.Encode(json.RawMessage(raw))
}

func (a *app) line(format string, args ...any) { fmt.Fprintf(a.out, format+"\n", args...) }
