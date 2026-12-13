# Invariant proofs

Properties the code relies on without stating them, each proven or model-checked.

## Layout

```
_proofs/<domain>/invariants.tsv      one line per invariant and function
_proofs/<domain>/<id>/Proof.lean     Lean 4 proof, any input
_proofs/<domain>/<id>/Spec.tla       TLA+ spec, checked by TLC for the sizes in its .cfg
```

A proven function carries `//proof:<domain>/<id>`, which `go doc` does not show.

| Status | Meaning |
|---|---|
| `proven` | Lean proof |
| `model-checked` | TLC found no violation within the bounds of the `.cfg` |

Proofs are about models of the code, not the Go source. Each file states its model and assumptions.

## Commands

```sh
make proofs              # references, hashes, proofs and specs
_proofs/check.sh refs    # references and hashes only
```

## Changing a proven function

`check.sh` fails when the code of a proven function changes. Re-read the proof against the new code, adapt it, then run `_proofs/check.sh update`.

## Adding an invariant

Add a line to the domain's `invariants.tsv`, a directory named after its ID, the `//proof:` line on the function, then run `check.sh update`.

## Not covered

Checked by reading or by tests only:

- A dry run writes nothing.
- A failed GraphQL discovery stores nothing.
- A failed import only deletes the project the run created.
- Source tokens are redacted from import errors.
