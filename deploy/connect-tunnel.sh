#!/usr/bin/env bash
# Reads a Cloudflare Tunnel token from stdin, stores it with mode 0600, and
# enables musichub-tunnel.service. Run interactively after `make install-tunnel`.
set +x # Prevent token output in trace logs.
set -euo pipefail

service=musichub-tunnel.service
folder=$HOME/.config/musichub
new=

fail() {
	printf '%s\n' "$1" >&2
	exit 1
}

# Drain any remaining pasted lines so the shell does not execute them.
finish() {
	if [[ -t 0 ]]; then
		while read -r -t 0.3; do :; done
		stty echo
	fi
	if [[ -n $new ]]; then rm -f "$new"; fi
}

# Verify that the base64 token decodes to JSON with account, tunnel, and secret keys.
is_token() {
	local inside
	inside=$(printf %s "$1" | base64 -d 2>/dev/null) || return 1
	[[ $inside == \{*\} && $inside == *'"a":"'* && $inside == *'"t":"'* && $inside == *'"s":"'* ]]
}

if (($#)); then
	fail "Run it without arguments. A token on the command line stays in the shell's history: if that was one, refresh it in Cloudflare's dashboard."
fi
if [[ ! -x $HOME/.local/bin/cloudflared || ! -e $HOME/.config/systemd/user/$service ]]; then
	fail "Run \`make install-tunnel\` first."
fi

trap finish EXIT
if [[ -t 0 ]]; then stty -echo; fi
echo "Paste the tunnel's token, or the whole install command from Cloudflare's dashboard, and press Enter."
echo "It won't be shown. Ctrl-C stops."
token=
while [[ -z $token ]] && { read -r line || [[ -n $line ]]; }; do
	if [[ $line =~ eyJ[A-Za-z0-9+/]+=* ]] && is_token "${BASH_REMATCH[0]}"; then
		token=${BASH_REMATCH[0]}
	elif [[ $line == *eyJ* ]]; then
		echo "Incomplete or invalid tunnel token. Copy it again."
	fi
done
if [[ -z $token ]]; then fail "No token provided. Nothing changed."; fi

umask 077
mkdir -p "$folder"
new=$(mktemp "$folder/tunnel-token.XXXXXX")
printf %s "$token" >"$new"
chmod 600 "$new"
mv "$new" "$folder/tunnel-token"
new=
echo "The token is saved. Connecting..."

systemctl --user enable "$service"
if ! systemctl --user restart "$service"; then
	fail "The tunnel isn't connected; systemd keeps trying. See why: journalctl --user -u $service"
fi
echo "The tunnel is connected."
