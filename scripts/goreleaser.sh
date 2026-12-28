#!/usr/bin/env bash
# goreleaser.sh <arguments>: run the GoReleaser version that publish.yaml
# releases with, built with the Go version named there. Our own binaries are
# still built with the Go version in go.mod.
set -euo pipefail

cd "$(dirname "$0")/.."

pin() {
  local value
  value=$(sed -nE "s/^ *$1: *v?([0-9]+\.[0-9]+\.[0-9]+) *$/\1/p" .github/workflows/publish.yaml)
  if ! grep -qxE '[0-9]+\.[0-9]+\.[0-9]+' <<<"$value"; then
    echo "error: cannot read $1 from .github/workflows/publish.yaml" >&2
    exit 1
  fi
  echo "$value"
}

version=$(pin GORELEASER_VERSION)
go_version=$(pin GORELEASER_GO_VERSION)
dir="$PWD/.tmp/goreleaser/$version-go$go_version"

if [ ! -x "$dir/goreleaser" ]; then
  # Keep this command the same as the install step in publish.yaml.
  GOFLAGS='' GOWORK=off GOTOOLCHAIN="go$go_version" GOBIN="$dir" \
    go install "github.com/goreleaser/goreleaser/v2@v$version"
fi

exec "$dir/goreleaser" "$@"
