# Claude connector

`hubd` includes an optional MCP server on `127.0.0.1:8211/mcp` for Claude over a Cloudflare Tunnel with Cloudflare Access in front. `hubd` checks the Access token itself on every request. The connector stays off until all four settings in `~/.config/musichub/connector.env` are valid.

## Setup

Create the Cloudflare Access application before adding the tunnel's public hostname so the hostname is never exposed without Access.

1. In Cloudflare Zero Trust, create an Access application for your hostname with managed OAuth enabled, allow the redirect URI `https://claude.ai/api/mcp/auth_callback`, and allow only your email address. Copy the 64-character AUD tag and note your team domain (`your-team.cloudflareaccess.com`).

2. Configure `~/.config/musichub/connector.env` and restart `hubd`:

```sh
install -D -m 600 deploy/connector.env.example ~/.config/musichub/connector.env
# fill in MUSICHUB_CONNECTOR_HOST, _TEAM_DOMAIN, _AUDIENCE, and _EMAIL
systemctl --user restart hubd.service
journalctl --user -u hubd -n 20
```

3. In Cloudflare Zero Trust, create a tunnel whose public hostname forwards to `http://127.0.0.1:8211`, and copy the tunnel token.

4. Install and start the tunnel service (x86-64 Linux), then paste the token when prompted:

```sh
make install-tunnel
deploy/connect-tunnel.sh
```

5. In Claude, add a custom connector with `https://YOUR-HOSTNAME/mcp` and sign in.

## Tools

The connector exposes 16 tools backed by the same services as `hub`:

- Playback: `now_playing`, `find_songs`, `play_song`, `control_playback`
- Library: `list_library`, `add_to_library`, `remove_from_library`
- Playlists: `list_playlists`, `show_playlist`, `play_playlist`, `create_playlist`, `rename_playlist`, `delete_playlist`, `add_to_playlist`, `remove_from_playlist`, `move_in_playlist`

Pairing and device management are not exposed.

## Updating `cloudflared`

`musichub-tunnel.service` disables auto-updates. To update `cloudflared`, bump `CLOUDFLARED_VERSION` and `CLOUDFLARED_SHA256` in `Makefile` and run `make install-tunnel`. View tunnel logs with `journalctl --user -u musichub-tunnel`.
