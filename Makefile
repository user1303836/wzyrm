.PHONY: all build build-ui build-go test dev clean

BIN_DIR := bin

all: build

build-ui:
	cd ui && pnpm install --frozen-lockfile || pnpm install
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

test:
	go test -v -race ./...

clean:
	rm -rf $(BIN_DIR) ui/dist internal/webui/dist/*
	touch internal/webui/dist/.gitkeep
