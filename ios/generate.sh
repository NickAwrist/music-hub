#!/bin/bash
# Regenerates MusicHub/Generated from ../api/hub/v1/hub.proto.
# The two generator plugins are built from the package versions pinned in project.yml.
set -euo pipefail
cd "$(dirname "$0")"

xcodegen generate --quiet
xcodebuild -resolvePackageDependencies -project MusicHub.xcodeproj -scheme MusicHub \
  -clonedSourcePackagesDirPath build/packages >/dev/null

build_plugin() { # package, product
  swift build -c release --package-path "build/packages/checkouts/$1" \
    --scratch-path ".tools/$1" --product "$2" >&2
  echo "$(swift build -c release --package-path "build/packages/checkouts/$1" \
    --scratch-path ".tools/$1" --show-bin-path)/$2"
}
swift_plugin=$(build_plugin swift-protobuf protoc-gen-swift)
connect_plugin=$(build_plugin connect-swift protoc-gen-connect-swift)

out=MusicHub/Generated
rm -rf "$out" && mkdir -p "$out"
protoc -I ../api ../api/hub/v1/hub.proto \
  --plugin="protoc-gen-swift=$swift_plugin" \
  --swift_out="$out" --swift_opt=FileNaming=DropPath \
  --plugin="protoc-gen-connect-swift=$connect_plugin" \
  --connect-swift_out="$out" \
  --connect-swift_opt=GenerateAsyncMethods=true,GenerateCallbackMethods=false,FileNaming=DropPath
