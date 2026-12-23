#!/usr/bin/env bash
# Downloads the pinned Lean into _proofs/.tools (Linux x86_64, needs zstd).
set -euo pipefail

lean_version=4.36.0
lean_sha256=2b7ab1ed8b92d2e6abfaf41344823b510064dbc9c0260cac73eb496ab2dea6eb

tools=${PROOF_TOOLS:-$(cd "$(dirname "$0")" && pwd)/.tools}
mkdir -p "$tools"
download=$(mktemp -d)
trap 'rm -rf "$download"' EXIT

fetch() {
    curl -sSfL -o "$download/$1" "$2"
    echo "$3  $download/$1" | sha256sum -c --quiet
}

if [[ ! -x $tools/lean/bin/lean ]]; then
    fetch lean.tar.zst "https://github.com/leanprover/lean4/releases/download/v$lean_version/lean-$lean_version-linux.tar.zst" "$lean_sha256"
    mkdir -p "$tools/lean"
    tar --zstd -xf "$download/lean.tar.zst" -C "$tools/lean" --strip-components=1
fi
