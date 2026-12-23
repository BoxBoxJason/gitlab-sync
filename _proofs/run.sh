#!/usr/bin/env bash
# Runs the Go checks of the invariants, or those under the given directories.
#
# The first line of a check names the package it runs in:
#
#   //proof:target pkg/helpers
#
# `go test -overlay` places it in that package, where it reaches unexported
# identifiers. Every check is compiled, so checks of one package can share helpers.
#
# usage: run.sh [directory...]
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
[[ $# -gt 0 ]] || set -- "$root/_proofs"

overlay=$(mktemp)
trap 'rm -f "$overlay"' EXIT

selected=()
for directory in "$@"; do
    selected+=("$(realpath "$directory")")
done

declare -A packages=()
entries=()
tests=()

for file in "$root"/_proofs/[a-z]*/*/*_test.go; do
    target=$(sed -n '1s|^//proof:target ||p' "$file")
    [[ -n $target && -d $root/$target ]] || { echo "$file: the first line must be //proof:target <package directory>" >&2; exit 1; }

    name=${file#"$root/_proofs/"}
    entries+=("\"$root/$target/zz_proof_${name//[\/-]/_}\": \"$file\"")

    for directory in "${selected[@]}"; do
        [[ $file == "$directory"/* ]] || continue
        packages["./$target"]=1
        while read -r test; do tests+=("$test"); done < <(sed -nE 's/^func (TestProof[A-Za-z0-9_]*)\(.*/\1/p' "$file")
        break
    done
done

[[ ${#tests[@]} -gt 0 ]] || { echo "no checks found" >&2; exit 1; }

(IFS=,; printf '{"Replace": {%s}}\n' "${entries[*]}") >"$overlay"

cd "$root"
"${GO:-go}" test -count=1 -overlay "$overlay" -run "^($(IFS='|'; echo "${tests[*]}"))\$" "${!packages[@]}"
