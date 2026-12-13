#!/usr/bin/env bash
# Checks the invariant index and the proofs.
#
# usage: check.sh refs     the //proof: references and the hashes of the proven functions
#        check.sh proofs   the Lean proofs and TLA+ specs (needs tools.sh)
#        check.sh update   record the current hashes, after re-reading the proofs concerned
set -euo pipefail

cd "$(dirname "$0")/.."
tools=${PROOF_TOOLS:-_proofs/.tools}
failed=0

fail() {
    echo "FAIL: $*" >&2
    failed=1
}

# source_of <file> <function>: the comment block and body of a top-level function.
source_of() {
    awk -v name="$2" '
        inside { print; if ($0 == "}") exit; next }
        /^\/\// { doc = doc $0 "\n"; next }
        $0 ~ "^func (\\([^)]*\\) )?" name "[\\[(]" { printf "%s", doc; print; inside = 1; next }
        { doc = "" }
    ' "$1"
}

rows() {
    for index in _proofs/*/invariants.tsv; do
        domain=$(basename "$(dirname "$index")")
        grep -v '^#' "$index" | awk -F'\t' -v domain="$domain" -v OFS='\t' '{ print domain, $1, $2, $3, $4, $5 }'
    done
}

check_refs() {
    local mode=$1 domain id status file func hash source current

    while IFS=$'\t' read -r domain id status file func hash; do
        source=$(source_of "$file" "$func")
        if [[ -z $source ]]; then
            fail "$domain/$id: $func is not in $file"
            continue
        fi

        [[ -d _proofs/$domain/$id ]] || fail "$domain/$id: no proof directory"
        grep -qx "//proof:$domain/$id" <<<"$source" || fail "$domain/$id: $func lacks //proof:$domain/$id"

        # Comments are left out, so only a code change makes a proof stale.
        current=$(grep -v '^[[:space:]]*//' <<<"$source" | sha256sum | cut -c1-16)
        if [[ $mode == update ]]; then
            awk -F'\t' -v OFS='\t' -v id="$id" -v file="$file" -v func_="$func" -v hash="$current" \
                '$1 == id && $3 == file && $4 == func_ { $5 = hash } { print }' "_proofs/$domain/invariants.tsv" >"_proofs/$domain/.index"
            mv "_proofs/$domain/.index" "_proofs/$domain/invariants.tsv"
        elif [[ $hash != "$current" ]]; then
            fail "$domain/$id: $func changed since its proof was checked (re-read it, then: check.sh update)"
        fi
    done < <(rows)

    while read -r reference; do
        rows | awk -F'\t' -v ref="$reference" '$1 "/" $2 == ref { found = 1 } END { exit !found }' ||
            fail "//proof:$reference has no index entry"
    done < <(grep -rhoE '^//proof:\S+' --include='*.go' cmd internal pkg | sed 's|^//proof:||' | sort -u)
}

check_proofs() {
    local lean=$tools/lean/bin/lean jar=$PWD/$tools/tla2tools.jar file config directory module output states
    [[ -x $lean && -f $jar ]] || { echo "missing tools, run _proofs/tools.sh" >&2; exit 2; }

    for file in _proofs/*/*/Proof.lean; do
        echo "lean $file"
        output=$("$lean" -DwarningAsError=true "$file" 2>&1) || fail "$file: $output"
        ! grep -qE '\bsorry\b|^axiom ' "$file" || fail "$file: unfinished proof"
    done

    for config in _proofs/*/*/*.cfg; do
        directory=$(dirname "$config")
        module=Spec
        [[ -f $directory/MC.tla ]] && module=MC
        states=$(mktemp -d)
        echo "tlc $config"
        output=$(cd "$directory" && java -XX:+UseParallelGC -cp "$jar" tlc2.TLC \
            -metadir "$states" -config "$(basename "$config")" "$module" 2>&1) || true
        rm -rf "$states"

        grep -q 'No error has been found' <<<"$output" || fail "$config: $output"
    done
}

case ${1:-} in
    refs) check_refs check ;;
    update) check_refs update ;;
    proofs) check_proofs ;;
    *) echo "usage: $0 refs|proofs|update" >&2; exit 2 ;;
esac

exit $failed
