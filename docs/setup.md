# Setup

## Server

On a Linux server with systemd, Go 1.26.7 or newer, and `make`:

```sh
git clone https://github.com/NickAwrist/music-hub.git && cd music-hub
install -D -m 600 deploy/hub.env.example ~/.config/musichub/hub.env
```

Edit `~/.config/musichub/hub.env` and set `MUSICHUB_ADDRESS` to your server's Tailscale URL:

```sh
MUSICHUB_ADDRESS=https://YOUR-MACHINE.YOUR-TAILNET.ts.net:8210
```

Build and start `hubd`, then enable linger so user services keep running after you log out:

```sh
make install
loginctl enable-linger
```

`make install` puts `hub` and `hubd` in `~/.local/bin`. Add that folder to your `PATH` if the shell can't find `hub`.

`hubd` listens on loopback only (`127.0.0.1:8210`).

## Tailscale

Install Tailscale on both the server and the iPhone, and enable HTTPS certificates for your tailnet. On the server, run:

```sh
sudo tailscale set --operator=$USER
tailscale serve --bg --https=8210 http://127.0.0.1:8210
```

## iPhone app

Requirements:

- Mac: Xcode 27 or newer signed in to your Apple Account, `brew install xcodegen jq`, key-based SSH to the server
- iPhone: iOS 26 or newer, Apple Music, Developer Mode on under Settings, Privacy & Security, connected by cable and unlocked

Clone the repository on the Mac, then in `ios/`:

```sh
echo 'HUB_HOST = your-server' >> Signing.local.xcconfig
./install.sh
```

`./install.sh` asks for a bundle ID of your own, finds your Xcode signing team, builds and installs the app, and opens it with a pairing link from `HUB_HOST`. If iOS blocks launch as an untrusted developer, open Settings, General, VPN & Device Management on the iPhone, tap your account, tap Trust, and run `./install.sh` again.

Apps signed with a free Apple Account expire after 7 days. Re-run `./install.sh` to re-sign.

## Pairing and first song

When Music Hub opens on the iPhone, tap Connect and allow Apple Music access. To pair manually or add another phone, run `hub pair` on the server and scan the QR code (codes work once for 5 minutes and expire after 5 wrong tries). Manage phones with `hub devices` and `hub devices remove DEVICE-ID`.

Check the connection and play a song from the server:

```sh
hub status
hub play "Reprise" --by "Joe Hisaishi" --from "Spirited Away"
```

iOS suspends background apps soon after they leave the screen. With `Play When Locked` on (the default), Music Hub loops silent audio mixed with other audio so iOS keeps the stream open. The Music app handles playback by default. Swiping Music Hub away ends the stream until you open it again.

## Operations

- Updating: on the server, pull and run `make install` (`hubd` backs up `hub.db` before schema migrations). On the Mac, connect the iPhone and run `./install.sh`; existing pairings stay intact when the bundle ID matches.
- Logs: `journalctl --user -u hubd` on the server, `ios/build/install.log` on the Mac, and Settings, Advanced, Connection Log in the app.
- Data: config lives in `~/.config/musichub/`, state (`hub.db`, `covers/`, `local.key`) in `~/.local/share/musichub/` (override with `$MUSICHUB_STATE`). Override the CLI server URL with `$MUSICHUB_URL`.

## Limits

- Search queries Apple's US storefront (`country=US`) and caps calls at 20 per minute.
- Keeping the app alive with silent audio would likely fail App Store review, so you install it yourself with Xcode.
- The install targets and service units target Linux with systemd.
- Only Apple Music has a playback rail.
