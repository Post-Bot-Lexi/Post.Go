#!/bin/sh
# Supply a disposable copy of the pinned Python tree.
set -eu
env -i PATH="$PATH" python3 -I scripts/reference.py "$1" > docs/python.txt
go version > docs/go.txt
GOMAXPROCS=1 go test -count=1 -run 'TestParserTiming|TestDrain' -v ./internal/auto >> docs/go.txt
