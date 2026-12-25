# Command line

Run `hub` on the server running `hubd`. From scripts or over SSH, use `~/.local/bin/hub`. Every command takes `--json`, positions count from 1, and playlist `NAME` may be an ID. Run `hub help` for the full summary.

## Playback and search

```sh
hub play "Title" [--by ARTIST] [--from ALBUM-OR-FILM] [--version VERSION]
hub play --id SONG-ID
hub play --text "free words"
hub search WORDS... | "Title" --by ARTIST [--from ALBUM-OR-FILM] [--version VERSION] [--limit N]
hub now | pause | resume | next | previous | stop
hub status
```

Pass `--by` and `--from` whenever you have them, and `--version` (such as `live`, `remix`, `acoustic`) only when you want that version. `hub search` defaults to 5 matches (max 50) and exits 4 if none match. `hub now` starts with `Playing`, `Ready`, or `Asleep since ...`; `hub status` prints the hub URL first, then the same. `hub pause` and `hub stop` also clear a play waiting for a disconnected phone.

## Playlists

```sh
hub playlist create NAME
hub playlist list
hub playlist show NAME
hub playlist rename NAME NEW-NAME
hub playlist delete NAME
hub playlist add NAME --song "Title | Artist | Album" [--song ...] [--id SONG-ID] [--now-playing]
hub playlist remove NAME ENTRY-ID
hub playlist move NAME ENTRY-ID POSITION
hub playlist play NAME [--start POSITION]
hub playlist library
hub playlist link --library NAME-OR-ID
hub playlist link NAME --library NAME-OR-ID
hub playlist link NAME --create
hub playlist sync NAME
hub playlist cover NAME --image FILE | --id SONG-ID | --automatic
```

In `--song`, artist and album are optional; you can pass up to 100 songs per call. Ambiguous songs are skipped with choices so you can add them with `--id`. `show` lists each `ENTRY-ID`. `delete` removes only the hub playlist, keeping its songs in the library and any linked Apple Music playlist on the phone. `library`, `link`, and `sync` manage linked Apple Music playlists (`sync` exits 6 if entries remain pending). `cover` takes a JPEG or PNG up to 2 MiB and 3000 px per side, a `--id` from the playlist, or `--automatic`.

## Library

The library holds songs added explicitly, imported from the phone, or placed in a playlist.

```sh
hub library list [--sort recent|title|artist] [--start POSITION] [--limit N]
hub library search WORDS... [--sort recent|title|artist] [--start POSITION] [--limit N]
hub library add --song "Title | Artist | Album" [--song ...] [--id SONG-ID] [--now-playing]
hub library remove SONG-ID
```

Defaults are `--sort recent`, `--start 1`, and `--limit 50` (max 500). `library search` exits 4 if none match. `library remove` fails while any playlist still holds the song and lists those playlists.

## Pairing and devices

```sh
hub pair [--no-wait]
hub devices [remove DEVICE-ID]
```

## Exit codes

Treat music as playing only when `hub play` or `hub playlist play` exits 0. Mappings live in `cmd/hub/exit.go`.

| Code | Meaning | Next step |
| --- | --- | --- |
| 0 | Done; for plays, the iPhone reported that song playing | Done |
| 1 | Failed | Read error message |
| 2 | Wrong usage or invalid request | Check `hub help` |
| 3 | Ambiguous song or playlist | Pass `--id` or playlist ID |
| 4 | Not found | Do not substitute another song |
| 5 | Phone asleep | Open Music Hub (play kept 60s) |
| 6 | Sent or synced, unconfirmed | Check `hub now` or `playlist show` |
| 7 | Waiting for audio | Another app holds audio |
| 8 | Stand-in phone handled it | No real audio played |

## JSON output

With `--json`, commands print the response as JSON. `hub now --json` and `hub status --json` include `phoneConnected`, `state`, `asleepSince`, and `asleepReason`.

Errors print one JSON object to stdout:

```json
{"error":"There is no playlist \"Focus\".","reason":"ERROR_REASON_NOT_FOUND","retryable":false,"exit":4}
```

`reason` values are `ErrorReason` in `api/hub/v1/hub.proto`.

## Environment

- `MUSICHUB_URL`: server URL (default `http://127.0.0.1:8210`)
- `MUSICHUB_STATE`: directory containing `local.key` (default `~/.local/share/musichub`)
