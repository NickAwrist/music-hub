# Music Hub

See `docs/cli.md` to use `hub` (treat music as playing only on exit 0) and `docs/development.md` for codebase details.

- Return `*fault.Error`; never log, print, or build Connect errors inside services.
- Keep `internal/song`, `internal/playback`, and `internal/playlist` dependent on interfaces only.
- Never renumber or rename fields in `api/hub/v1/hub.proto`; only add fields.
- List every new RPC call in `allowed` inside `internal/rpc/auth.go`.
- Run `make check` for Go, `make check-ios` for Swift on a Mac, or `make check-all` for both.
