GO ?= go
BIN_DIR ?= bin
IOS_DESTINATION ?= platform=iOS Simulator,name=iPhone 17e

.PHONY: build generate lint test e2e live check check-ios check-all install install-tunnel

build:
	mkdir -p $(BIN_DIR)
	$(GO) build -o $(BIN_DIR)/ ./cmd/...

generate:
	$(GO) tool buf generate

lint:
	$(GO) tool buf lint
	$(GO) vet ./...
	test -z "$$(gofmt -l cmd deploy internal ios)"

test:
	$(GO) test -race ./...

# Run compiled binaries against each other over loopback HTTP.
e2e:
	$(GO) test -race -count=1 -tags e2e ./internal/e2e/

# Query Apple's live search API for every entry in the catalog test table.
live:
	$(GO) test -count=1 -tags live -run Live -v ./internal/catalog/

check: lint test e2e

# Run iOS error checks and simulator tests (macOS only).
check-ios:
	python3 ios/check-errors.py
	cd ios && xcodegen generate --quiet && xcodebuild test -project MusicHub.xcodeproj -scheme MusicHub \
		-destination '$(IOS_DESTINATION)' -derivedDataPath build/sim -clonedSourcePackagesDirPath build/packages -skipPackageUpdates

check-all: check check-ios

# Install hub, hubd, and hubd.service, then restart hubd.
install: build
	mkdir -p $(HOME)/.local/bin
	install -m 755 $(BIN_DIR)/hub $(BIN_DIR)/hubd $(HOME)/.local/bin/
	install -D -m 644 deploy/hubd.service $(HOME)/.config/systemd/user/hubd.service
	systemctl --user daemon-reload
	systemctl --user enable hubd.service
	systemctl --user restart hubd.service

# Update version and SHA-256 together from:
# https://github.com/cloudflare/cloudflared/releases
CLOUDFLARED_VERSION = 2026.12.2
CLOUDFLARED_SHA256 = 758796d8fdea3c095a6899865e50a7a80b99d12d63a6e0e881ac14dcb1da51c2

# Install cloudflared and musichub-tunnel.service without enabling it; restart if active.
install-tunnel:
	mkdir -p $(BIN_DIR)
	curl -fsSL -o $(BIN_DIR)/cloudflared https://github.com/cloudflare/cloudflared/releases/download/$(CLOUDFLARED_VERSION)/cloudflared-linux-amd64
	echo "$(CLOUDFLARED_SHA256)  $(BIN_DIR)/cloudflared" | sha256sum --check
	install -D -m 755 $(BIN_DIR)/cloudflared $(HOME)/.local/bin/cloudflared
	install -D -m 644 deploy/musichub-tunnel.service $(HOME)/.config/systemd/user/musichub-tunnel.service
	systemctl --user daemon-reload
	systemctl --user try-restart musichub-tunnel.service
