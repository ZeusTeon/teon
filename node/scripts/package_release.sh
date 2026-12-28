#!/bin/sh
set -eu

ROOT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$ROOT_DIR"

VERSION=${VERSION:-dev}
DIST_DIR=${DIST_DIR:-dist}
TARGETS=${TARGETS:-"linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64"}
CHECKSUMS="$DIST_DIR/checksums.txt"
LDFLAGS="-s -w"
SERVER_LDFLAGS="$LDFLAGS -X=teon.network/buildinfo.Version=$VERSION"
export GOFLAGS="${GOFLAGS:-} -buildvcs=false"

case "$VERSION" in
	*[!A-Za-z0-9._-]*) echo "Invalid release version" >&2; exit 1 ;;
esac

mkdir -p "$DIST_DIR"
: > "$CHECKSUMS"

checksum_file() {
	if command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1"
		return
	fi
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1"
		return
	fi
	echo "No SHA-256 checksum tool found. Install shasum or sha256sum." >&2
	exit 1
}

copy_release_files() {
	pkg_dir=$1

	mkdir -p "$pkg_dir/bin" "$pkg_dir/scripts" "$pkg_dir/data/trade"
	cp .env.example "$pkg_dir/env.example"
	cp .env.trade.example "$pkg_dir/env.trade.example"
	cp README.md "$pkg_dir/README.md"
	cp QUICKSTART.md "$pkg_dir/QUICKSTART.md"
	cp RELEASE.md "$pkg_dir/RELEASE.md"
	cp TRADE_GATEWAY.md "$pkg_dir/TRADE_GATEWAY.md"
	cp EXCHANGE_INTEGRATION.md "$pkg_dir/EXCHANGE_INTEGRATION.md"
	cp VALIDATORS.md "$pkg_dir/VALIDATORS.md"
	cp exchangeapi/openapi.yaml "$pkg_dir/exchange-openapi.yaml"
	printf '%s\n' "$VERSION" > "$pkg_dir/VERSION"
	go list -m all > "$pkg_dir/GO-MODULES.txt"
	if [ -f "../WHITEPAPER.md" ]; then
		cp ../WHITEPAPER.md "$pkg_dir/WHITEPAPER.md"
	fi
	if [ -d "../web" ]; then
		mkdir -p "$pkg_dir/web"
		cp ../web/index.html ../web/styles.css ../web/i18n.js ../web/app.js ../web/README.md "$pkg_dir/web/"
	fi
	mkdir -p "$pkg_dir/deploy"
	mkdir -p "$pkg_dir/deploy/systemd" "$pkg_dir/deploy/caddy"
	cp deploy/systemd/teon-node.service deploy/systemd/teon-consensus.service deploy/systemd/teon-trade-gateway.service "$pkg_dir/deploy/systemd/"
	cp deploy/caddy/Caddyfile.example "$pkg_dir/deploy/caddy/"
	cp scripts/start-server.sh "$pkg_dir/scripts/start-server.sh"
	cp scripts/start-consensus.sh "$pkg_dir/scripts/start-consensus.sh"
	cp scripts/start-client.sh "$pkg_dir/scripts/start-client.sh"
	cp scripts/install-systemd.sh "$pkg_dir/scripts/install-systemd.sh"
	mkdir -p "$pkg_dir/networks/teon-mainnet"
	cp networks/teon-mainnet/genesis.json networks/teon-mainnet/network.json "$pkg_dir/networks/teon-mainnet/"
	cp scripts/teon-up.sh "$pkg_dir/scripts/teon-up.sh"
	cp scripts/teon-down.sh "$pkg_dir/scripts/teon-down.sh"
	cp scripts/teon-status.sh "$pkg_dir/scripts/teon-status.sh"
	cp scripts/start-server.cmd "$pkg_dir/scripts/start-server.cmd"
	cp scripts/start-consensus.cmd "$pkg_dir/scripts/start-consensus.cmd"
	cp scripts/start-client.cmd "$pkg_dir/scripts/start-client.cmd"
	cp scripts/teon-up.cmd "$pkg_dir/scripts/teon-up.cmd"
	cp scripts/teon-down.cmd "$pkg_dir/scripts/teon-down.cmd"
	cp scripts/teon-status.cmd "$pkg_dir/scripts/teon-status.cmd"
	cp scripts/teon-up.ps1 "$pkg_dir/scripts/teon-up.ps1"
	cp scripts/teon-down.ps1 "$pkg_dir/scripts/teon-down.ps1"
	cp scripts/teon-status.ps1 "$pkg_dir/scripts/teon-status.ps1"
	chmod +x "$pkg_dir/scripts/start-server.sh" "$pkg_dir/scripts/start-consensus.sh" "$pkg_dir/scripts/start-client.sh" "$pkg_dir/scripts/teon-up.sh" "$pkg_dir/scripts/teon-down.sh" "$pkg_dir/scripts/teon-status.sh"
}

for target in $TARGETS; do
	case "$target" in
		linux/amd64|linux/arm64|darwin/amd64|darwin/arm64|windows/amd64|windows/arm64) ;;
		*) echo "Unsupported release target: $target" >&2; exit 1 ;;
	esac
	os_name=${target%/*}
	arch_name=${target#*/}
	binary_ext=""
	if [ "$os_name" = "windows" ]; then
		binary_ext=".exe"
	fi

	package_name="teon-node_${VERSION}_${os_name}_${arch_name}"
	package_dir="$DIST_DIR/$package_name"
	archive_path="$DIST_DIR/$package_name.tar.gz"

	echo "==> Building $package_name"
	rm -rf "$package_dir" "$archive_path"
	copy_release_files "$package_dir"

	CGO_ENABLED=0 GOOS="$os_name" GOARCH="$arch_name" go build -trimpath -ldflags "$SERVER_LDFLAGS" -o "$package_dir/bin/teon-server$binary_ext" ./cmd/server
	CGO_ENABLED=0 GOOS="$os_name" GOARCH="$arch_name" go build -trimpath -ldflags "$LDFLAGS" -o "$package_dir/bin/teon-client$binary_ext" ./cmd/client
	CGO_ENABLED=0 GOOS="$os_name" GOARCH="$arch_name" go build -trimpath -ldflags "$LDFLAGS" -o "$package_dir/bin/teonctl$binary_ext" ./cmd/teonctl
	CGO_ENABLED=0 GOOS="$os_name" GOARCH="$arch_name" go build -trimpath -ldflags "$LDFLAGS" -o "$package_dir/bin/teon-trade-gateway$binary_ext" ./cmd/trade-gateway
	CGO_ENABLED=0 GOOS="$os_name" GOARCH="$arch_name" go build -trimpath -ldflags "$LDFLAGS" -o "$package_dir/bin/cometbft$binary_ext" github.com/cometbft/cometbft/cmd/cometbft

	go run ./internal/releasepack -root "$package_dir" -out "$archive_path"
	(
		cd "$DIST_DIR"
		checksum_file "$package_name.tar.gz"
	) >> "$CHECKSUMS"
	rm -rf "$package_dir"
done

chmod 0644 "$CHECKSUMS"
echo "Release archives are in $DIST_DIR"
echo "Checksums: $CHECKSUMS"
