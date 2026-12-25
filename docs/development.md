# Development

## Layout

| Path | Contents |
| --- | --- |
| `api/hub/v1/hub.proto`, `gen/` | Protobuf/Connect contract and generated Go code |
| `cmd/hub`, `cmd/hubd`, `cmd/fakephone` | CLI, server, and stand-in test phone (no audio) |
| `internal/song` | Song model and catalog matching |
| `internal/playback`, `internal/playlist` | Playback and playlist services (interfaces only) |
| `internal/library`, `internal/cover` | Song library and cover image store |
| `internal/rail`, `internal/device` | Playback rails and phone streams |
| `internal/catalog`, `internal/store` | Apple iTunes search client and SQLite store |
| `internal/pairing`, `internal/rpc` | Pairing, auth middleware, and Connect handlers |
| `internal/connector` | Claude MCP server and Cloudflare Access checks |
| `internal/door`, `internal/say`, `internal/wire` | Request boundary, shared text, and wire mapping |
| `internal/fault` | Fault type, `fault.Go`/`fault.Handle`, and AST rule test |
| `ios/` | XcodeGen project, Swift app (`MusicHub/`), tests, and scripts |
| `deploy/` | Env examples, systemd units, and `connect-tunnel.sh` |

## Make targets

- `build`: build `hub`, `hubd`, `fakephone` into `bin/`
- `generate`: regenerate Go code from `hub.proto` (`go tool buf generate`)
- `lint`, `test`, `e2e`: `buf lint` + `go vet` + `gofmt`, race unit tests, and end-to-end binary tests
- `check`: runs `lint`, `test`, `e2e`
- `live`: runs catalog tests against Apple's live search (`RECORD=1` updates offline fixtures)
- `check-ios`, `check-all`: runs `ios/check-errors.py` and simulator tests on a Mac (override target with `IOS_DESTINATION`)
- `install`, `install-tunnel`: install `hub`/`hubd` or `cloudflared` and systemd user units

## Code generation

`api/hub/v1/hub.proto` is shared with the iPhone app: add fields, never renumber or rename existing ones. Run `make generate` for Go and `ios/generate.sh` on a Mac for Swift (`ios/MusicHub/Generated/`). Add every new RPC procedure to `allowed` in `internal/rpc/auth.go`.

## Simulator demo flags

Debug simulator builds accept these launch arguments. All others need `-demo` as well:

| Flag | Effect |
| --- | --- |
| `-demo` | Stand-in player (no sound) and mock library; server calls stay real |
| `-tour`, `-resume-tour`, `-deny` | Start unpaired onboarding, reuse the pairing from a tour, or deny Music access (with `-tour`) |
| `-slow`, `-fail`, `-fail-resume` | 8s play delay, fail first play, or fail resume as audio-busy |
| `-long`, `-missing` | Long track title in reports; hide artwork |
| `-slow-import`, `-no-covers`, `-three-covers` | 1s delay per import batch; 0 or 3 sample covers |

## Error handling

Return `*fault.Error` (`fault.New` or `fault.Wrap`) with a `fault.Reason`, operation name, and caller sentence. Pass other errors up unchanged. Never log, print, or build Connect errors inside services, and never put keys or pairing codes in messages or causes.

Boundary handlers (`internal/rpc/errors.go`, `internal/connector/errors.go` via `internal/door`, and `finish` in `cmd/hub/exit.go`) log and convert errors once; non-fault errors become `fault.Internal`. Start background work with `fault.Go` and log non-fatal background errors with `fault.Handle`. Actionable play results use `PlayOutcome` instead of `fault.Error`.

Adding a `fault.Reason` requires updating `api/hub/v1/hub.proto`, `internal/fault/fault.go`, `internal/wire/fault.go`, and `cmd/hub/exit.go`. `internal/fault/rule_test.go` enforces Go error rules via AST; `ios/check-errors.py` enforces `HubError`/`ErrorHandler` usage in Swift.

## Adding a rail or a tool

- Rail: add or reuse a `Provider` in `hub.proto` and `internal/song/song.go`, implement `playback.Rail` in `internal/rail/`, and register it in `rail.All` (`internal/rail/rail.go`). Keep `song`, `playback`, and `playlist` free of `rail`, `store`, and `gen/` imports.
- Claude tool: register it with `add(...)` in `internal/connector/tools.go`, calling the same services as `internal/rpc` and formatting text via `internal/say`.
