#!/bin/sh
set -eu
mkdir -p bin
GOMAXPROCS=2 GOMEMLIMIT=1550MiB CGO_ENABLED=0 go build -p=1 \
  -gcflags="github.com/gotd/td/tg=-N -l" -trimpath -ldflags="-s -w" \
  -o bin/postbot ./cmd/postbot
