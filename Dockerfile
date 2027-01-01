# syntax=docker/dockerfile:1

# ---- Build stage -----------------------------------------------------------
# CGO is required for github.com/mattn/go-sqlite3 (SQLite amalgamation is
# compiled into the binary). Alpine's musl toolchain is used for both build and
# runtime so the resulting image stays tiny.
# The web admin UI is embedded in the gateway binary via web/embed.go, so no
# web assets are copied separately into the runtime image.
FROM golang:1.26-alpine AS build

WORKDIR /src

# build-base provides gcc, musl-dev and headers for cgo.
RUN apk add --no-cache build-base

# Fetch modules first for better layer caching.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# Optional Go build tags for local/private extensions. Empty by default so
# public builds match the source tree.
ARG GO_TAGS=""

# Small, stripped binaries with reproducible paths.
RUN CGO_ENABLED=1 go build ${GO_TAGS} -trimpath -ldflags "-s -w" -o /out/gateway ./cmd/gateway \
 && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/gateway-cli ./cmd/cli \
 && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/egressproxy ./cmd/egressproxy

# ---- Runtime stage ---------------------------------------------------------
FROM alpine:3.22

# Only CA certificates are needed at runtime (outbound HTTPS to Telegram/Viber).
# SQLite and musl are linked into the gateway binary.
RUN apk add --no-cache ca-certificates \
 && addgroup -g 10001 -S gateway \
 && adduser -S -D -u 10001 -G gateway -h /data -s /sbin/nologin gateway \
 && mkdir -p /data /app/configs \
 && chmod 0700 /data \
 && chown -R 10001:10001 /data /app

COPY --from=build /out/gateway /usr/local/bin/gateway
COPY --from=build /out/gateway-cli /usr/local/bin/gateway-cli
COPY --from=build /out/egressproxy /usr/local/bin/egressproxy
COPY --chown=10001:10001 configs/ /app/configs/
COPY --chown=10001:10001 docs/ /app/docs/

WORKDIR /app
USER 10001:10001

# Encrypted database, master key, exports, and optional TLS material live here.
VOLUME ["/data"]

# Admin UI/API and local MCP HTTP.
EXPOSE 8787 8788

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD /usr/local/bin/gateway-cli health -url http://127.0.0.1:8787 >/dev/null 2>&1 || exit 1

ENTRYPOINT ["/usr/local/bin/gateway"]
CMD ["-config", "/app/configs/default.yaml"]
