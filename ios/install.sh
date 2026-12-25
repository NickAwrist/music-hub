#!/bin/bash
# Builds and installs Music Hub on the connected iPhone, pairing on first install
# and preserving existing pairings on updates.
#
#   ./install.sh            run on an unlocked Mac with an unlocked iPhone connected
#   ./install.sh --pair     force re-pairing (creates a new device on the server)
#   ./install.sh --dry-run  print steps without building, installing, or pairing
#
# Signing team, bundle ID, and server SSH host are stored in Signing.local.xcconfig.
# HUB_HOST and HUB_PAIR override the SSH host and remote pairing command.
set -euo pipefail
cd "$(dirname "$0")"

hub_pair=${HUB_PAIR:-'~/.local/bin/hub pair --no-wait --json'}
signing=Signing.local.xcconfig
app=build/device/Build/Products/Debug-iphoneos/MusicHub.app
log=build/install.log

dry=no
pair=no
for option in "$@"; do
  case $option in
    --dry-run) dry=yes ;;
    --pair) pair=yes ;;
    *) echo "Usage: ./install.sh [--pair] [--dry-run]" >&2; exit 2 ;;
  esac
done

say() { printf '%s\n' "$*"; }
stop() { printf '\n%s\n' "$*" >&2; exit 1; }

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
if [[ $dry == no ]]; then
  mkdir -p build
  : >"$log"
fi

# Runs a step quietly, keeping its output in the log. In a dry run it only names the step.
step() { # description, command...
  local what=$1
  shift
  say "$what"
  if [[ $dry == yes ]]; then
    say "    would run: $1 ${2:-} ${3:-} ..."
    return 0
  fi
  "$@" >"$work/step" 2>&1 && local status=0 || local status=$?
  sed -E 's#musichub://[^" ]*#<pairing link>#g' "$work/step" >>"$log"
  return "$status"
}
failed_with() { grep -qiE "$1" "$work/step"; }

# ---------- Bundle ID and signing team ----------

# Prints a value from the local settings, or nothing.
setting() { # name
  if [[ -f $signing ]]; then
    sed -nE "s/^[[:space:]]*$1[[:space:]]*=[[:space:]]*([^[:space:]]+).*/\\1/p" "$signing" | tail -n 1
  fi
}
keep() { # name, value
  [[ $dry == yes ]] || printf '%s = %s\n' "$1" "$2" >>"$signing"
}

find_team() {
  local team
  team=$(defaults read com.apple.dt.Xcode IDEProvisioningTeamManagerLastSelectedTeamID 2>/dev/null || true)
  if [[ ! $team =~ ^[A-Z0-9]{10}$ ]]; then
    # Otherwise the team of the only Apple Development certificate, if there is just one.
    team=$(security find-certificate -a -c "Apple Development" -p 2>/dev/null |
      awk -v dir="$work" '/BEGIN CERT/ { n++ } { print > (dir "/cert" n) }' &&
      for cert in "$work"/cert*; do
        openssl x509 -in "$cert" -noout -subject 2>/dev/null
      done | sed -nE 's/.*OU ?= ?([A-Z0-9]{10}).*/\1/p' | sort -u)
  fi
  [[ $team =~ ^[A-Z0-9]{10}$ ]] && printf '%s' "$team"
}

for tool in xcodegen xcodebuild jq ssh; do
  command -v "$tool" >/dev/null || stop "The Mac is missing $tool."
done

app_id=$(setting HUB_BUNDLE_ID)
known_id=$app_id
if [[ -z $app_id && -t 0 ]]; then
  say "The app needs a bundle ID of your own, such as net.yourname.musichub."
  say "If Music Hub is on the iPhone already, give the ID it has: another one makes a second app."
  read -r -p "Bundle ID: " app_id
fi
if [[ ! $app_id =~ ^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$ || $app_id == com.example.* ]]; then
  stop "The app needs a bundle ID of your own: put HUB_BUNDLE_ID = net.yourname.musichub in ios/$signing, then run this again."
fi
[[ -n $known_id ]] || keep HUB_BUNDLE_ID "$app_id"

if [[ -z $(setting DEVELOPMENT_TEAM) ]]; then
  team=$(find_team) ||
    stop "Xcode has no signing team: open Xcode, go to Settings, Accounts, add your Apple Account, then run this again."
  keep DEVELOPMENT_TEAM "$team"
fi
say "Signing team found."
server=${HUB_HOST:-$(setting HUB_HOST)}

# ---------- Connected iPhone ----------

find_phone() {
  xcrun devicectl list devices --json-output "$work/devices.json" >/dev/null 2>&1 || return 1
  jq -c '[.result.devices[]
    | select(.hardwareProperties.platform == "iOS" and .hardwareProperties.reality == "physical")
    | select(.hardwareProperties.productType // "" | startswith("iPhone"))]
    | sort_by(.connectionProperties.tunnelState | if . == "connected" then 0 elif . == "unavailable" then 2 else 1 end)
    | first // empty' "$work/devices.json"
}

phone=$(find_phone) || stop "The Mac could not look for the iPhone."
problem=
if [[ -z $phone ]]; then
  problem="No iPhone found: connect it with the cable, unlock it, tap Trust if it asks, then run this again."
elif [[ $(jq -r .connectionProperties.pairingState <<<"$phone") != paired ]]; then
  problem="The iPhone does not trust this Mac yet: unlock it, tap Trust, then run this again."
elif [[ $(jq -r .connectionProperties.tunnelState <<<"$phone") == unavailable ]]; then
  problem="The iPhone is not connected: plug it in with the cable, unlock it, then run this again."
elif [[ $(jq -r .deviceProperties.developerModeStatus <<<"$phone") == disabled ]]; then
  problem="Developer Mode is off: on the iPhone open Settings, Privacy & Security, Developer Mode, turn it on, let it restart, then run this again."
fi
if [[ -n $problem ]]; then
  [[ $dry == yes ]] || stop "$problem"
  say "A real run would stop here: $problem"
else
  say "iPhone found."
fi
phone_id=$(jq -r '.identifier // empty' <<<"${phone:-null}")
phone_udid=$(jq -r '.hardwareProperties.udid // empty' <<<"${phone:-null}")

# Whether the app is on the phone already, in which case it keeps its pairing.
if [[ -n $phone_id && $pair == no ]]; then
  if ! xcrun devicectl device info apps --device "$phone_id" --bundle-id "$app_id" \
    --json-output "$work/apps.json" >/dev/null 2>&1; then
    [[ $dry == yes ]] || stop "The Mac could not ask the iPhone about its apps: unlock it, then run this again."
  elif jq -e '.result.apps | length == 0' "$work/apps.json" >/dev/null; then
    pair=yes
  fi
fi

if [[ $pair == yes && -z $server ]]; then
  stop "Pairing needs the hub's name for ssh: put HUB_HOST = NAME in ios/$signing, then run this again."
fi

# ---------- Build and install ----------

step "Preparing the project..." xcodegen generate --quiet ||
  stop "The project could not be prepared; see ios/$log."

step "Building (the first time takes a few minutes)..." \
  xcodebuild build -project MusicHub.xcodeproj -scheme MusicHub \
  -destination "id=$phone_udid" -derivedDataPath build/device -clonedSourcePackagesDirPath build/packages \
  -allowProvisioningUpdates -allowProvisioningDeviceRegistration || {
  if failed_with 'no accounts?|not signed in|session has expired|unable to log in|invalid credentials'; then
    stop "Xcode needs your Apple Account: open Xcode, go to Settings, Accounts, sign in, then run this again."
  elif failed_with 'errSecInternalComponent|user interaction is not allowed'; then
    stop "The Mac would not use the signing key: run this in Terminal at the Mac itself and choose Always Allow if it asks."
  elif failed_with 'license agreement|PLA Update'; then
    stop "Apple has a new agreement to accept at developer.apple.com/account; accept it, then run this again."
  elif failed_with 'is locked|unlock .*(iphone|device)|passcode'; then
    stop "The iPhone is locked: unlock it, then run this again."
  fi
  stop "The build failed; the reason is near the end of ios/$log."
}

# Another ID would be a second app, without the pairing.
if [[ $dry == no ]]; then
  built_id=$(plutil -extract CFBundleIdentifier raw "$app/Info.plist") || built_id=
  [[ $built_id == "$app_id" ]] || stop "The built app's ID is \"$built_id\" and not $app_id, so it wasn't installed."
fi

step "Installing on the iPhone..." \
  xcrun devicectl device install app --device "$phone_id" "$app" || {
  if failed_with 'locked|passcode'; then
    stop "The iPhone is locked: unlock it, then run this again."
  elif failed_with 'developer mode'; then
    stop "Developer Mode is off: on the iPhone open Settings, Privacy & Security, Developer Mode, turn it on, let it restart, then run this again."
  fi
  stop "The app could not be installed; the reason is near the end of ios/$log."
}

# ---------- Open and pair ----------

# The link holds a short-lived code. It is passed on, never shown or logged.
link=
problem=
if [[ $pair == no ]]; then
  say "The app keeps its pairing."
elif [[ $dry == yes ]]; then
  say "Asking $server for a pairing code..."
  say "    would run: ssh $server $hub_pair"
else
  answer=$(ssh -o BatchMode=yes -o ConnectTimeout=10 "$server" "$hub_pair" 2>/dev/null) || true
  link=$(jq -r '.link // empty' <<<"$answer" 2>/dev/null) || link=
  problem=$(jq -r '.error // empty' <<<"$answer" 2>/dev/null) || problem=
  [[ $link == musichub://pair\?* ]] || link=
fi

open_app() {
  step "Opening Music Hub..." \
    xcrun devicectl device process launch --terminate-existing --device "$phone_id" "$@" "$app_id"
}
if [[ -n $link ]]; then opened() { open_app --payload-url "$link"; }; else opened() { open_app; }; fi
opened || {
  if failed_with 'locked'; then
    stop "The app is installed, but the iPhone is locked: unlock it, then run this again."
  elif failed_with 'not been explicitly trusted|untrusted|invalid code signature'; then
    stop "The app is installed, but not trusted yet: on the iPhone open Settings, General, VPN & Device Management, tap your developer name, tap Trust, then run this again."
  fi
  stop "The app is installed but could not be opened; the reason is near the end of ios/$log."
}

if [[ $dry == yes ]]; then
  say "Dry run done. Nothing was built, installed or paired."
elif [[ $pair == no ]]; then
  say "Done. Music Hub is updated and open."
elif [[ -n $link ]]; then
  say "Done. On the iPhone, tap Connect, then allow access to Apple Music when it asks."
else
  say "The app is open, but $server gave no pairing code. ${problem:+$problem }Run \"hub pair\" there, then scan the code in the app."
fi
