#!/usr/bin/env bash
# Checks the invariant index and the Lean proofs. run.sh runs the Go checks.
#
# usage: check.sh refs     the index, the //proof: references and the files of each invariant
#        check.sh lean     the Lean proofs (needs tools.sh)
set -euo pipefail

cd "$(dirname "$0")/.."
tools=${PROOF_TOOLS:-_proofs/.tools}
failed=0

fail() {
    echo "FAIL: $*" >&2
    failed=1
}

# doc_of <file> <function>: the comment block and signature of a top-level function.
doc_of() {
    awk -v name="$2" '
        /^\/\// { doc = doc $0 "\n"; next }
        $0 ~ "^func (\\([^)]*\\) )?" name "[\\[(]" { printf "%s", doc; print; exit }
        { doc = "" }
    ' "$1"
}

rows() {
    for index in _proofs/*/invariants.tsv; do
        domain=$(basename "$(dirname "$index")")
        grep -v '^#' "$index" | awk -F'\t' -v domain="$domain" -v OFS='\t' '{ print domain, $1, $2, $3, $4 }'
    done
}

check_refs() {
    local domain id proof file func doc directory reference

    while IFS=$'\t' read -r domain id proof file func; do
        directory=_proofs/$domain/$id
        doc=$(doc_of "$file" "$func")

        if [[ -z $doc ]]; then
            fail "$domain/$id: $func is not in $file"
        elif ! grep -qx "//proof:$domain/$id" <<<"$doc"; then
            fail "$domain/$id: $func lacks //proof:$domain/$id"
        fi

        case $proof in
            lean) [[ -f $directory/Proof.lean ]] || fail "$domain/$id: no Proof.lean" ;;
            go) [[ -f $directory/README.md ]] || fail "$domain/$id: no README.md" ;;
            *) fail "$domain/$id: unknown proof $proof" ;;
        esac

        grep -qs '^func TestProof' "$directory"/*_test.go || fail "$domain/$id: no Go check"
    done < <(rows)

    for directory in _proofs/[a-z]*/*/; do
        reference=${directory#_proofs/}
        has_row "${reference%/}" || fail "$directory has no index entry"
    done

    while read -r reference; do
        has_row "$reference" || fail "//proof:$reference has no index entry"
    done < <(grep -rhoE '^//proof:\S+' --include='*.go' cmd internal pkg | sed 's|^//proof:||' | sort -u)
}

# has_row <domain>/<id>: whether the index holds the invariant.
has_row() {
    rows | awk -F'\t' -v ref="$1" '$1 "/" $2 == ref { found = 1 } END { exit !found }'
}

check_lean() {
    local lean=$tools/lean/bin/lean file output
    [[ -x $lean ]] || { echo "missing Lean, run _proofs/tools.sh" >&2; exit 2; }

    for file in _proofs/[a-z]*/*/Proof.lean; do
        echo "lean $file"
        output=$("$lean" -DwarningAsError=true "$file" 2>&1) || fail "$file: $output"
        ! grep -qE '\bsorry\b|^axiom ' "$file" || fail "$file: unfinished proof"
    done
}

case ${1:-} in
    refs) check_refs ;;
    lean) check_lean ;;
    *) echo "usage: $0 refs|lean" >&2; exit 2 ;;
esac

exit $failed
