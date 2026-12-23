# Invariant proofs

Properties the code relies on without stating them, each proven and checked against the Go code.

## Layout

```
_proofs/<domain>/invariants.tsv        one line per invariant and function
_proofs/<domain>/<id>/Proof.lean       Lean 4 proof about a model of the code
_proofs/<domain>/<id>/README.md        written proof, when it depends on goroutines, processes or the system
_proofs/<domain>/<id>/*proof_test.go   Go check: runs the code, fails when it breaks the invariant
```

The `proof` column of the index is `lean` or `go`, for an invariant with a `Proof.lean` or a `README.md`. A proven function carries `//proof:<domain>/<id>`, which `go doc` does not show.

A Lean proof covers any input, but of a model: the file states it with its assumptions. The Go check covers the code itself, for the enumerated or random inputs it tries.

## Commands

```sh
make proofs                      # all of the below
make proofs/go                   # Go checks, needs Go and git
make proofs/lean                 # references and Lean proofs, downloads Lean on first use (Linux x86_64)
_proofs/check.sh refs            # references only
_proofs/run.sh _proofs/cache     # Go checks of a domain or an invariant
```

`run.sh` overlays the checks into the package their first line names (`//proof:target <package directory>`), so they reach unexported code. `go test ./...` and the linters do not see them.

## Changing a proven function

Run `make proofs/go`. When the behavior the proof describes changed, adapt the model or the written proof too: a Go check only covers the inputs it tries.

## Adding an invariant

1. Add a line per function to the `invariants.tsv` of the domain, and the `//proof:` line on each function.
2. Prove it in a directory named after its ID, in `Proof.lean`, or in `README.md` when a model would assume what matters.
3. Add a `*proof_test.go` there with a `TestProof*` test, and make sure it fails when the code is broken.

## Not covered

Checked by reading or by tests only:

- A dry run writes nothing.
- A failed GraphQL discovery stores nothing.
- A failed import only deletes the project the run created.
- Source tokens are redacted from import errors.
