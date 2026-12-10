#!/bin/sh
# Rebuild the binary and run every example (writes into results/).
# Run from anywhere; the examples are executed from the repository root.
set -eu
cd "$(dirname "$0")/.."
mkdir -p bin
go build -o bin/zipftrace ./cmd/zipftrace
PATH="$PWD/bin:$PATH"
export PATH
for d in examples/*/; do
  echo "==> $d"
  sh "${d}cmd.sh"
done
