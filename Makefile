# OmniGate — build, test, operations helpers.
#
# Notes:
#   - Binaries are built with -trimpath -ldflags "-s -w" to keep them small.
#   - CGO_ENABLED=1 is required for github.com/mattn/go-sqlite3 (gateway only).
#   - Build artifacts go to ./bin (git-ignored); dev data goes to ./.dev-data.
#   - The Go build cache lives outside the repo (default ~/.cache/go-build).
#     To constrain disk usage, e.g.: export GOCACHE=/tmp/go-build-cache

GO ?= go
GOFMT ?= gofmt
NODE ?= node
BIN_DIR ?= bin
VERSION ?= 1.0.0
LDFLAGS := -trimpath -ldflags "-s -w"

# Link the optional TDLib personal Telegram adapter automatically when the
# native library has been built locally (see scripts/build-tdlib.sh).
TDLIB_TAG :=
ifneq (,$(wildcard third_party/tdlib/lib/libtdjson.so))
TDLIB_TAG := -tags tdlib
endif

# Optional developer-local build extensions (for example private plugins).
# Makefile.local is intentionally untracked.
-include Makefile.local
EXTRA_TAGS ?=

DOC_FILES := \
	README.md SECURITY.md LICENSE THIRD_PARTY_LICENSES.md docs/README.md \
	docs/architecture.md docs/installation.md \
	docs/configuration.md docs/policies.md docs/mcp.md \
	docs/adapters.md docs/relay.md docs/security.md \
	docs/operations.md docs/troubleshooting.md docs/api.md \
	docs/public-access.md docs/oauth.md docs/chatgpt-connector.md docs/browser.md docs/drive.md docs/ai.md docs/vk.md docs/secretary.md docs/viber.md

.PHONY: all build build-all build-tdlib test test-race race cover vet fmt fmt-check tidy \
	lint-ish check check-config run-dev run run-relay run-companion cli \
	docker docker-build docker-build-relay docker-relay up down relay-up \
	clean size benchmark docs-check test-ui viber-local-helpers

all: build

# Build all four binaries into bin/ using minimal, stripped output.
build:
	@mkdir -p $(BIN_DIR)
	CGO_ENABLED=1 $(GO) build $(TDLIB_TAG) $(EXTRA_TAGS) $(LDFLAGS) -o $(BIN_DIR)/gateway ./cmd/gateway
	CGO_ENABLED=0 $(GO) build $(LDFLAGS) -o $(BIN_DIR)/relay ./cmd/relay
	CGO_ENABLED=0 $(GO) build $(LDFLAGS) -o $(BIN_DIR)/companion ./cmd/companion
	CGO_ENABLED=0 $(GO) build $(LDFLAGS) -o $(BIN_DIR)/gateway-cli ./cmd/cli
	@ls -lh $(BIN_DIR)

build-all: build

# Explicitly require TDLib support (fails if libtdjson is missing).
build-tdlib:
	@mkdir -p $(BIN_DIR)
	CGO_ENABLED=1 $(GO) build -tags tdlib $(LDFLAGS) -o $(BIN_DIR)/gateway ./cmd/gateway
	@ls -lh $(BIN_DIR)/gateway

test:
	$(GO) test $(EXTRA_TAGS) ./...

test-race:
	$(GO) test -race $(EXTRA_TAGS) ./...

race: test-race

cover:
	$(GO) test $(EXTRA_TAGS) -coverprofile=coverage.out ./...
	$(GO) tool cover -func=coverage.out

COVERAGE_MIN ?= 55
coverage-summary:
	$(GO) test -coverprofile=coverage.out ./...
	@total=$$($(GO) tool cover -func=coverage.out | awk '/^total:/ {gsub(/%/,"",$$3); print $$3}'); \
		echo "total coverage: $${total}% (minimum $(COVERAGE_MIN)%)"; \
		awk -v t="$${total}" -v min="$(COVERAGE_MIN)" 'BEGIN { if (t+0 < min+0) { print "coverage below minimum"; exit 1 } }'

vet:
	$(GO) vet $(EXTRA_TAGS) ./...

fmt:
	$(GO) fmt ./...

fmt-check:
	@test -z "$$($(GOFMT) -l .)" || (echo "gofmt needed:"; $(GOFMT) -l .; exit 1)

# Minimal local lint without external tooling: gofmt check + go vet.
lint-ish: fmt-check vet
	@echo "lint-ish: OK"

# Frontend unit/render smoke tests (Node built-in test runner, no npm deps).
test-ui:
	$(NODE) --test tests/ui/*.test.mjs

# Combined pre-commit style check: formatting, vet, backend and UI tests.
check: fmt-check vet test-ui test

tidy:
	$(GO) mod tidy

# Validate configuration with the gateway's own loader/validator.
check-config:
	$(GO) run $(EXTRA_TAGS) ./cmd/gateway -check-config -config configs/default.yaml

# Run the gateway against a local .dev-data directory with safe defaults.
run-dev:
	@mkdir -p .dev-data
	@chmod 700 .dev-data
	GATEWAY_DATA_DIR=./.dev-data $(GO) run $(EXTRA_TAGS) ./cmd/gateway -config configs/default.yaml

run:
	$(GO) run $(EXTRA_TAGS) ./cmd/gateway -config configs/default.yaml

run-relay:
	$(GO) run ./cmd/relay -public-listen :443 -tunnel-listen :4443 \
		-cert relay-data/relay.crt -key relay-data/relay.key

run-companion:
	$(GO) run ./cmd/companion -listen 127.0.0.1:8790

# Run a CLI subcommand, e.g. `make cli ARGS="health"`.
ARGS ?= health
cli:
	$(GO) run ./cmd/cli $(ARGS)

docker: docker-build
docker-build:
	docker compose build

docker-relay: docker-build-relay
docker-build-relay:
	docker compose -f compose.relay.yaml build

up: docker-build
	docker compose up -d

down:
	docker compose down

relay-up:
	docker compose -f compose.relay.yaml up -d --build

# Build native helpers for the personal Viber (viber-local) adapter into bin/viber-local/:
#   viber_query (Qt6 SQL wrapper for the encrypted Viber DB)
#   xsend2 / xclipset / xclipget (X11 injection and clipboard tools)
# Requires gcc, g++, pkg-config, Qt6 Sql/Core dev packages and libX11 dev headers.
VIBER_LOCAL_BIN ?= $(BIN_DIR)/viber-local
viber-local-helpers:
	@mkdir -p $(VIBER_LOCAL_BIN)
	$(CXX) -O2 -std=c++17 support/viberlocal/viber_query.cpp -o $(VIBER_LOCAL_BIN)/viber_query $$(pkg-config --cflags --libs Qt6Sql Qt6Core)
	$(CC) -O2 support/viberlocal/xsend2.c -o $(VIBER_LOCAL_BIN)/xsend2 -lX11
	$(CC) -O2 support/viberlocal/xclipset.c -o $(VIBER_LOCAL_BIN)/xclipset -lX11
	$(CC) -O2 support/viberlocal/xclipget.c -o $(VIBER_LOCAL_BIN)/xclipget -lX11
	@ls -lh $(VIBER_LOCAL_BIN)

clean:
	rm -rf $(BIN_DIR) coverage.out

# Print binary sizes after building.
size: build
	@ls -lh $(BIN_DIR)
	@du -sh $(BIN_DIR)

# Print binary sizes and run Go benchmarks/memory stats when tests define them.
benchmark: build
	@ls -lh $(BIN_DIR)
	@du -sh $(BIN_DIR)
	@$(GO) test -run='^$$' -bench=. -benchmem ./...

# Verify docs exist and scripts/connectors are syntactically valid.
docs-check:
	@for f in $(DOC_FILES); do \
		test -s "$$f" || { echo "missing or empty: $$f"; exit 1; }; \
	done
	@for f in scripts/*.sh; do \
		sh -n "$$f" || { echo "syntax error: $$f"; exit 1; }; \
	done
	@if command -v python3 >/dev/null 2>&1 && python3 -c 'import yaml' 2>/dev/null; then \
		python3 -c 'import sys, yaml; [list(yaml.safe_load_all(open(f))) for f in sys.argv[1:]]' \
			configs/default.yaml configs/policies.example.yaml \
			configs/relay.example.yaml configs/relay-gateway.yaml \
			compose.yaml compose.relay.yaml compose.home.yaml compose.bridge.yaml; \
		echo "docs-check: YAML OK"; \
	fi
	@echo "docs-check: OK"
