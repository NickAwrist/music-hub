<p align="center"><img src="docs/icon.svg" width="96" alt=""></p>

<h1 align="center">Music Hub</h1>

Play songs on your iPhone from a terminal or from Claude. Give it a title and artist. A Go server (`hubd`) finds that recording in Apple Music, and an iPhone app plays it.

```sh
hub play "Reprise" --by "Joe Hisaishi" --from "Spirited Away"
hub playlist create Focus
hub playlist add Focus --song "Divenire | Ludovico Einaudi"
hub playlist play Focus
```

![Music Hub on iPhone](docs/screens.png)

## How it works

`hubd` searches Apple's public catalog and drops unrequested versions like live or remix recordings. It plays only when one recording clearly matches. Otherwise it returns up to five choices. The iPhone app keeps an open stream to `hubd` over Tailscale to receive commands and send back player state. `hub play` exits 0 once the iPhone reports that it's playing.

## Requirements

- Linux server with systemd, Go 1.26.7 or newer, and `make`
- Tailscale on the server and iPhone, with HTTPS certificates enabled
- Mac with Xcode 27 or newer, `xcodegen`, `jq`, and key-based SSH to the server
- iPhone on iOS 26 or newer with an Apple Music subscription

## Server

```sh
git clone https://github.com/NickAwrist/music-hub.git && cd music-hub
install -D -m 600 deploy/hub.env.example ~/.config/musichub/hub.env
# set MUSICHUB_ADDRESS in ~/.config/musichub/hub.env
make install
loginctl enable-linger
```

Continue with [docs/setup.md](docs/setup.md) for Tailscale, the iPhone app, and pairing.

## Documentation

- [docs/setup.md](docs/setup.md): server, Tailscale, iPhone app, and pairing
- [docs/cli.md](docs/cli.md): `hub` commands, exit codes, and `--json`
- [docs/claude.md](docs/claude.md): optional MCP connector for Claude
- [docs/development.md](docs/development.md): repository layout, `make` targets, simulator flags, and errors

## License

MIT. The Apple Music icon belongs to Apple and isn't covered.
