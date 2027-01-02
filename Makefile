.PHONY: help install-deps init-dirs build build-server build-client build-trade-gateway test test-race test-bft-four-node web-test fmt lint run-server run-client run-trade-gateway up down status run-server-dev run-client-dev release-check release release-current release-skip-tests clean docker-build docker-run-server

NODE_DIR := node
.PHONY: testnet benchmark source-release test-hybrid

help:
	@echo "TEON workspace"
	@echo ""
	@echo "Node commands:"
	@echo "  make build           - Build TEON node server and client"
	@echo "  make build-server    - Build TEON node server"
	@echo "  make build-client    - Build TEON CLI client"
	@echo "  make build-trade-gateway - Build the optional crypto trade gateway"
	@echo "  make test            - Run TEON node tests"
	@echo "  make test-race       - Run TEON node tests with the Go race detector"
	@echo "  make test-bft-four-node - Run the local four-validator failover test"
	@echo "  make test-hybrid      - Test P-256 + ML-DSA-65 wallets on an isolated local chain"
	@echo "  make testnet         - Start a disposable local four-validator network (Ctrl+C to stop)"
	@echo "  make benchmark       - Measure finalized local transfers and stop"
	@echo "  make source-release VERSION=... - Package reviewed public source files"
	@echo "  make web-test        - Run Web Wallet crypto smoke test"
	@echo "  make fmt             - Format TEON node code"
	@echo "  make lint            - Run TEON node linter"
	@echo "  make release-check   - Run the complete current-platform release gate"
	@echo "  make release-current - Build TEON node release archive for current OS/arch"
	@echo "  make release         - Test and build TEON node release archives"
	@echo "  make run-server      - Run TEON node server"
	@echo "  make run-client      - Run TEON CLI client"
	@echo "  make run-trade-gateway - Run the optional gateway using node/.env.trade"
	@echo "  make up              - Build and start TEON node with generated .env if needed"
	@echo "  make down            - Stop TEON node started by make up"
	@echo "  make status          - Show TEON node process and health status"
	@echo "  make run-server-dev  - Run TEON node server via go run"
	@echo "  make run-client-dev  - Run TEON CLI client via go run"
	@echo "  make clean           - Clean TEON node build files"
	@echo "  make docker-build    - Build the development-only application image"
	@echo "  make docker-run-server - Run the development-only application image"
	@echo ""
	@echo "Web wallet lives in ./web/index.html"

install-deps:
	$(MAKE) -C $(NODE_DIR) install-deps

init-dirs:
	$(MAKE) -C $(NODE_DIR) init-dirs

build:
	$(MAKE) -C $(NODE_DIR) build

build-server:
	$(MAKE) -C $(NODE_DIR) build-server

build-client:
	$(MAKE) -C $(NODE_DIR) build-client

build-trade-gateway:
	$(MAKE) -C $(NODE_DIR) build-trade-gateway

test:
	$(MAKE) -C $(NODE_DIR) test
	$(MAKE) web-test

test-race:
	$(MAKE) -C $(NODE_DIR) test-race

test-bft-four-node:
	$(MAKE) -C $(NODE_DIR) test-bft-four-node

testnet benchmark test-hybrid:
	$(MAKE) -C $(NODE_DIR) $@

source-release:
	$(MAKE) -C $(NODE_DIR) source-release

web-test:
	node --check web/i18n.js
	node --check web/app.js
	node web/i18n-test.cjs
	node web/smoke-test.cjs

fmt:
	$(MAKE) -C $(NODE_DIR) fmt

lint:
	$(MAKE) -C $(NODE_DIR) lint

release-check:
	$(MAKE) -C $(NODE_DIR) release-check

run-server:
	$(MAKE) -C $(NODE_DIR) run-server

run-client:
	$(MAKE) -C $(NODE_DIR) run-client

run-trade-gateway:
	$(MAKE) -C $(NODE_DIR) run-trade-gateway

up:
	$(MAKE) -C $(NODE_DIR) up

down:
	$(MAKE) -C $(NODE_DIR) down

status:
	$(MAKE) -C $(NODE_DIR) status

run-server-dev:
	$(MAKE) -C $(NODE_DIR) run-server-dev

run-client-dev:
	$(MAKE) -C $(NODE_DIR) run-client-dev

release-current:
	$(MAKE) -C $(NODE_DIR) release-current

release:
	$(MAKE) -C $(NODE_DIR) release

release-skip-tests:
	$(MAKE) -C $(NODE_DIR) release-skip-tests

clean:
	$(MAKE) -C $(NODE_DIR) clean

docker-build:
	$(MAKE) -C $(NODE_DIR) docker-build

docker-run-server:
	$(MAKE) -C $(NODE_DIR) docker-run-server

.DEFAULT_GOAL := help
