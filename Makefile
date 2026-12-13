.PHONY: all build build-ui build-go build-desktop build-android dev-desktop test test-desktop test-extensions clean

BIN_DIR := bin

all: build

build-ui:
	cd ui && (pnpm install --frozen-lockfile || pnpm install)
	cd ui && ./node_modules/.bin/vite build
	rm -rf internal/webui/dist
	mkdir -p internal/webui/dist
	cp -R ui/dist/. internal/webui/dist/
	touch internal/webui/dist/.gitkeep

build-go:
	mkdir -p $(BIN_DIR)
	go build -o $(BIN_DIR)/wzyrmd ./cmd/wzyrmd
	go build -o $(BIN_DIR)/wzyrm ./cmd/wzyrm

build: build-ui build-go

build-desktop: build-ui build-go
	cd desktop && (pnpm install --frozen-lockfile || pnpm install)
	cd desktop && pnpm run build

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

clean:
	rm -rf $(BIN_DIR) ui/dist internal/webui/dist/*
	touch internal/webui/dist/.gitkeep
