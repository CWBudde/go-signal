#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

export CGO_LDFLAGS="-L$PWD/third_party/lib ${CGO_LDFLAGS:-}"
pkg=./internal/signal/registration
CGO_ENABLED=1 go test -c -o "$tmp/native" "$pkg"
CGO_ENABLED=0 go test -tags libsignal_go -c -o "$tmp/pure" "$pkg"

for pair in 'native pure' 'pure native'; do
    read -r first second <<<"$pair"
    echo "$first -> $second"
    RESTART_BINARY="$tmp/$second" "$tmp/$first" -test.run '^TestRegistrationRestart$' -test.v -test.parallel=3 -test.timeout=5m
done

CGO_ENABLED=1 go test -count=1 -run '^TestRegistrationPublication$' ./internal/store
CGO_ENABLED=0 go test -tags libsignal_go -count=1 -run '^TestRegistrationPublication$' ./internal/store
CGO_ENABLED=0 go test -count=1 -run '^TestRegistration(Command|Setup)Unsupported$' ./cmd "$pkg"
