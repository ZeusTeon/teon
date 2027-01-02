#!/bin/sh
set -eu

ROOT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
VERSION=${VERSION:-}

case "$VERSION" in
	[0-9]*.[0-9]*.[0-9]*) ;;
	*)
		echo "Set VERSION to a semantic release number, for example VERSION=0.6.0." >&2
		exit 1
		;;
esac

for command in go node tar rg; do
	if ! command -v "$command" >/dev/null 2>&1; then
		echo "$command is required for the release check." >&2
		exit 1
	fi
done

cd "$ROOT_DIR"
export GOCACHE=${GOCACHE:-"$ROOT_DIR/.cache/go-build/$(go env GOVERSION)"}

unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then
	echo "Go files require gofmt:" >&2
	printf '%s\n' "$unformatted" >&2
	exit 1
fi

echo "==> Go tests"
go test ./...

echo "==> Go vet"
go vet ./...

echo "==> Known-vulnerability scan"
mkdir -p "$ROOT_DIR/.cache/bin"
GOTOOLCHAIN="$(go env GOVERSION)" GOBIN="$ROOT_DIR/.cache/bin" \
	go install golang.org/x/vuln/cmd/govulncheck@v1.1.4
"$ROOT_DIR/.cache/bin/govulncheck" ./...
"$ROOT_DIR/.cache/bin/govulncheck" github.com/cometbft/cometbft/cmd/cometbft

echo "==> Race detector"
go test -race ./...

echo "==> Web Wallet tests"
node --check ../web/i18n.js
node --check ../web/app.js
node ../web/i18n-test.cjs
node ../web/smoke-test.cjs

echo "==> Four-validator failover"
make build VERSION="$VERSION"
sh scripts/test-bft-four-node.sh
echo "==> Hybrid wallet failover (isolated test network)"
sh scripts/test-bft-four-node.sh --hybrid

echo "==> Current-platform release"
target="$(go env GOOS)/$(go env GOARCH)"
TARGETS="$target" VERSION="$VERSION" sh scripts/package_release.sh

archive="dist/teon-node_${VERSION}_$(go env GOOS)_$(go env GOARCH).tar.gz"
if [ ! -f "$archive" ]; then
	echo "Expected release archive was not created: $archive" >&2
	exit 1
fi

tmp_dir=$(mktemp -d "${TMPDIR:-/tmp}/teon-release-check.XXXXXX")
trap 'rm -rf "$tmp_dir"' EXIT INT TERM
tar -tzf "$archive" > "$tmp_dir/archive-files.txt"
if grep -E '(^|/)(\.env|node_key\.json|priv_validator_key\.json|priv_validator_state\.json|wallet\.tmp-[^/]*|[^/]*\.wallet\.json|[^/]*\.teon-vault\.json)$' "$tmp_dir/archive-files.txt" >/dev/null 2>&1; then
	echo "Release archive contains a forbidden secret-bearing filename:" >&2
	grep -E '(^|/)(\.env|node_key\.json|priv_validator_key\.json|priv_validator_state\.json|[^/]*\.wallet\.json|[^/]*\.teon-vault\.json)$' "$tmp_dir/archive-files.txt" >&2
	exit 1
fi

tar -xzf "$archive" -C "$tmp_dir"
if rg -n --hidden -- '-----BEGIN ([A-Z ]+ )?PRIVATE KEY-----|"(private_key|mldsa65_seed)"[[:space:]]*:[[:space:]]*"[0-9a-fA-F]{32,}"' "$tmp_dir/teon-node_${VERSION}_$(go env GOOS)_$(go env GOARCH)" >/dev/null 2>&1; then
	echo "Release archive appears to contain private key material." >&2
	exit 1
fi

if command -v shasum >/dev/null 2>&1; then
	(cd dist && shasum -a 256 -c checksums.txt)
else
	(cd dist && sha256sum -c checksums.txt)
fi

echo "Release check passed for TEON $VERSION ($target)."
