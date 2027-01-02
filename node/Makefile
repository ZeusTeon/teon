.PHONY: help init-dirs build build-server build-client build-operator build-trade-gateway build-consensus run-server run-client run-trade-gateway up down status test test-race test-bft-four-node web-test clean install-deps fmt lint release-check release release-current release-skip-tests docker-build docker-run-server

GO_VERSION ?= $(shell go env GOVERSION)
GOCACHE ?= $(CURDIR)/.cache/go-build/$(GO_VERSION)
VERSION ?= dev
SERVER_LDFLAGS ?= -X=teon.network/buildinfo.Version=$(VERSION)
RELEASE_TARGETS ?= linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64
export GOCACHE
.PHONY: testnet benchmark source-release test-hybrid

help:
	@echo "TEON Network - Blockchain in Go"
	@echo ""
	@echo "Available commands:"
	@echo "  make install-deps    - Install Go dependencies"
	@echo "  make init-dirs       - Create local runtime directories"
	@echo "  make build           - Build both server and client"
	@echo "  make build-server    - Build server binary"
	@echo "  make build-client    - Build client binary"
	@echo "  make build-operator  - Build teonctl network operator binary"
	@echo "  make build-trade-gateway - Build the optional crypto trade gateway"
	@echo "  make build-consensus - Build the pinned CometBFT binary"
	@echo "  make run-server      - Run server"
	@echo "  make run-client      - Run client"
	@echo "  make run-trade-gateway - Run the optional gateway using .env.trade"
	@echo "  make up              - Build and start server with generated .env if needed"
	@echo "  make down            - Stop server started by make up"
	@echo "  make status          - Show server process and health status"
	@echo "  make fmt             - Format code"
	@echo "  make lint            - Run linter"
	@echo "  make test            - Run tests"
	@echo "  make test-race       - Run tests with the Go race detector"
	@echo "  make test-bft-four-node - Run the local 4-validator failover smoke test"
	@echo "  make test-hybrid      - Test P-256 + ML-DSA-65 wallets on an isolated local chain"
	@echo "  make testnet         - Run a disposable local four-validator network (Ctrl+C to stop)"
	@echo "  make benchmark       - Measure finalized local transfers and stop"
	@echo "  make source-release VERSION=... - Package reviewed public source files"
	@echo "  make web-test        - Check bundled Web Wallet JavaScript"
	@echo "  make release-check   - Run the complete release gate for current OS/arch"
	@echo "  make release-current - Test and build release archive for current OS/arch"
	@echo "  make release         - Test and build release archives for common OS/arch"
	@echo "  make clean           - Clean build files"
	@echo "  make docker-build    - Build the development-only application image"
	@echo "  make docker-run-server - Run the development-only application image"

install-deps:
	@echo "Installing dependencies..."
	go mod download
	go mod tidy

init-dirs:
	@mkdir -p bin data/wallets data/tx_archive .cache/go-build

build: init-dirs build-server build-client build-operator build-trade-gateway build-consensus
	@echo "✓ Build complete!"

build-server: init-dirs
	@echo "Building server..."
	go build -ldflags "$(SERVER_LDFLAGS)" -o bin/teon-server ./cmd/server

build-client: init-dirs
	@echo "Building client..."
	go build -o bin/teon-client ./cmd/client

build-operator: init-dirs
	@echo "Building operator tool..."
	go build -o bin/teonctl ./cmd/teonctl

build-trade-gateway: init-dirs
	@echo "Building optional crypto trade gateway..."
	go build -o bin/teon-trade-gateway ./cmd/trade-gateway

build-consensus: init-dirs
	@echo "Building CometBFT consensus engine..."
	go build -o bin/cometbft github.com/cometbft/cometbft/cmd/cometbft

run-server: build-server
	@echo "Starting TEON Network Server..."
	./bin/teon-server

run-client: build-client
	@echo "Starting TEON Network Client..."
	./bin/teon-client

run-trade-gateway: build-trade-gateway
	@echo "Starting optional TEON Trade Gateway..."
	TEON_TRADE_ENV_FILE="$(CURDIR)/.env.trade" ./bin/teon-trade-gateway

up: build-server build-operator build-consensus
	@echo "Starting TEON Network Server with one-command setup..."
	sh scripts/teon-up.sh

down:
	sh scripts/teon-down.sh

status:
	sh scripts/teon-status.sh

run-server-dev:
	@echo "Starting TEON Network Server (development)..."
	go run ./cmd/server/main.go

run-client-dev:
	@echo "Starting TEON Network Client (development)..."
	go run ./cmd/client/main.go

fmt:
	@echo "Formatting code..."
	go fmt ./...

lint:
	@echo "Linting code..."
	go vet ./...

test:
	@echo "Running tests..."
	go test -v ./...

test-race:
	@echo "Running tests with the race detector..."
	go test -race ./...

test-bft-four-node: build
	sh scripts/test-bft-four-node.sh

test-hybrid: build
	sh scripts/test-bft-four-node.sh --hybrid

testnet: build
	sh scripts/test-bft-four-node.sh --serve

benchmark: build
	TEON_BFT_BENCH=1 sh scripts/test-bft-four-node.sh

source-release:
	@mkdir -p dist
	go run ./internal/releasepack -root .. -manifest scripts/public-files.txt -out "dist/teon-source_$(VERSION).tar.gz"

web-test:
	@if command -v node >/dev/null 2>&1; then node --check ../web/i18n.js && node --check ../web/app.js && node ../web/i18n-test.cjs && node ../web/smoke-test.cjs; else echo "Node.js not installed; skipped Web Wallet smoke test."; fi

release-check:
	VERSION="$(VERSION)" sh scripts/release-check.sh

release-current: test web-test
	@echo "Building current-platform release archive..."
	TARGETS="$$(go env GOOS)/$$(go env GOARCH)" VERSION="$(VERSION)" sh scripts/package_release.sh

release: test web-test
	@echo "Building multi-platform release archives..."
	TARGETS="$(RELEASE_TARGETS)" VERSION="$(VERSION)" sh scripts/package_release.sh

release-skip-tests:
	@echo "Building multi-platform release archives without running tests..."
	TARGETS="$(RELEASE_TARGETS)" VERSION="$(VERSION)" sh scripts/package_release.sh

clean:
	@echo "Cleaning..."
	rm -rf bin/ dist/
	go clean

docker-build:
	@echo "Building Docker image..."
	docker build -f Dockerfile -t teon-network:latest ..

docker-run-server:
	@echo "Running TEON Network Server in Docker..."
	docker run -p 8080:8080 -v "$$(pwd)/data:/app/data" teon-network:latest

.DEFAULT_GOAL := help
