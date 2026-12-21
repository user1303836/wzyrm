.PHONY: all build build-ui build-go build-hub build-cli build-desktop build-android dev-desktop test test-desktop test-extensions bump release-check clean

BIN_DIR := bin
VERSION ?= $(shell sed -n 's/.*Version = "\([^"]*\)".*/\1/p' internal/version/version.go | head -n 1)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
GO_LDFLAGS := -s -w -X github.com/user1303836/wzyrm/internal/version.Version=$(VERSION) -X github.com/user1303836/wzyrm/internal/version.Commit=$(COMMIT) -X github.com/user1303836/wzyrm/internal/version.Date=$(BUILD_DATE)

all: build

build-ui:
	cd ui && pnpm install --frozen-lockfile
	cd ui && ./node_modules/.bin/vite build
	rm -rf internal/webui/dist
	mkdir -p internal/webui/dist
	cp -R ui/dist/. internal/webui/dist/
	touch internal/webui/dist/.gitkeep

build-hub:
	mkdir -p $(BIN_DIR)
	go build -trimpath -ldflags "$(GO_LDFLAGS)" -o $(BIN_DIR)/wzyrmd ./cmd/wzyrmd

build-cli:
	mkdir -p $(BIN_DIR)
	go build -trimpath -ldflags "$(GO_LDFLAGS)" -o $(BIN_DIR)/wzyrm ./cmd/wzyrm

build-go: build-hub build-cli

build: build-ui build-go

build-desktop: export CGO_ENABLED := 0
build-desktop: build-ui build-go
	cd desktop && pnpm install --frozen-lockfile
ifeq ($(shell uname -s),Darwin)
	@set -e; \
	target=$$(rustc -vV | sed -n 's/^host: //p'); \
	install -m 755 "$(BIN_DIR)/wzyrmd" "desktop/src-tauri/binaries/wzyrmd-$$target"; \
	if [ -z "$${APPLE_CERTIFICATE:-}" ] && [ -z "$${APPLE_SIGNING_IDENTITY:-}" ]; then export APPLE_SIGNING_IDENTITY=-; fi; \
	config=$$(./scripts/prepare-macos-sidecar.sh "$$target"); \
	cd desktop && CI=true pnpm exec tauri build --ci --bundles app,dmg --config "$$config" -- --locked
else
	cd desktop && pnpm run build
endif

build-android:
	cd mobile/android && ./gradlew testDebugUnitTest assembleDebug

dev-desktop: build-go
	cd ui && (pnpm install --frozen-lockfile || pnpm install)
	@set -e; \
	(cd ui && ./node_modules/.bin/vite --host 127.0.0.1 --port 5173 --strictPort) & \
	VITE_PID=$$!; \
	trap 'kill $$VITE_PID 2>/dev/null || true' EXIT INT TERM; \
	for i in $$(seq 1 30); do \
		curl -sf http://127.0.0.1:5173 >/dev/null && break; \
		sleep 0.5; \
	done; \
	if [ -x desktop/node_modules/.bin/tauri ]; then \
		cd desktop && pnpm run dev; \
	else \
		cd desktop/src-tauri && cargo run --no-default-features; \
	fi

test:
	go test -v -race ./...

test-desktop:
	cd desktop/src-tauri && cargo check && cargo test

test-extensions:
	cd extensions/browser && node test/manifest.test.mjs

bump:
	@if [ -z "$(V)" ]; then echo "Usage: make bump V=0.2.0" >&2; exit 1; fi
	./scripts/bump-version.sh "$(V)"

release-check: build-ui test test-extensions
	node --test scripts/test-updater-manifest.mjs scripts/test-homebrew-cask.mjs site/test/install.test.mjs
	cd ui && pnpm run check
	cd desktop/src-tauri && cargo check --no-default-features && cargo clippy --all-targets -- -D warnings && cargo test

clean:
	rm -rf $(BIN_DIR) ui/dist internal/webui/dist/*
	touch internal/webui/dist/.gitkeep
