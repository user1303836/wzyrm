# syntax=docker/dockerfile:1.7

FROM --platform=$BUILDPLATFORM node:22-alpine AS ui-builder
WORKDIR /src/ui
RUN corepack enable && corepack prepare pnpm@10 --activate
COPY ui/package.json ui/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile || pnpm install
COPY ui/ ./
RUN pnpm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS go-builder
WORKDIR /src
ENV CGO_ENABLED=0 \
    GOTOOLCHAIN=auto
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
RUN rm -rf internal/webui/dist && mkdir -p internal/webui/dist
COPY --from=ui-builder /src/ui/dist/ ./internal/webui/dist/
RUN touch internal/webui/dist/.gitkeep

ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=none
ARG DATE=unknown

RUN LDFLAGS="-s -w -X github.com/user1303836/wzyrm/internal/version.Version=${VERSION} -X github.com/user1303836/wzyrm/internal/version.Commit=${COMMIT} -X github.com/user1303836/wzyrm/internal/version.Date=${DATE}" && \
    GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" go build -trimpath -ldflags "${LDFLAGS}" -o /out/wzyrmd ./cmd/wzyrmd && \
    GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" go build -trimpath -ldflags "${LDFLAGS}" -o /out/wzyrm ./cmd/wzyrm

FROM alpine:3.21
RUN apk add --no-cache ca-certificates ffmpeg tzdata && \
    addgroup -S -g 1000 wzyrm && \
    adduser -S -u 1000 -G wzyrm -h /data wzyrm && \
    mkdir -p /data && \
    chown -R wzyrm:wzyrm /data

COPY --from=go-builder /out/wzyrmd /usr/local/bin/wzyrmd
COPY --from=go-builder /out/wzyrm /usr/local/bin/wzyrm

USER wzyrm
WORKDIR /data

ENV WZYRM_DATA_DIR=/data \
    WZYRM_LISTEN=0.0.0.0:7433 \
    WZYRM_SERVER_ROLE=nas \
    WZYRM_LAN_DISCOVERY=true

EXPOSE 7433
VOLUME ["/data"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:7433/api/v1/health >/dev/null || exit 1

ENTRYPOINT ["wzyrmd"]
