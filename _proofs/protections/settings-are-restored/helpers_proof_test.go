//proof:target pkg/helpers

package helpers

import (
	"errors"
	"slices"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
)

// tracedGate records the order of the calls a push makes, and fails those it holds an error for.
type tracedGate struct {
	failures map[string]error
	calls    []string
}

func (g *tracedGate) call(name string) error {
	g.calls = append(g.calls, name)

	return g.failures[name]
}

func (g *tracedGate) Open(BranchRewrites) ([]string, error) {
	return []string{"withheld"}, g.call("open")
}

func (g *tracedGate) Restore() error { return g.call("restore") }

func (g *tracedGate) Delete([]string) error { return g.call("delete") }

// TestProofGateIsRestored runs pushThroughGate with every combination of failing steps, and with a push that panics.
// The gate is restored once, right after the push, and the failure of the restoration is returned.
func TestProofGateIsRestored(t *testing.T) {
	t.Parallel()

	sourceDir, destinationDir := t.TempDir(), t.TempDir()
	divergeRepos(t, sourceDir, destinationDir)

	source, err := git.PlainOpen(sourceDir)
	if err != nil {
		t.Fatal(err)
	}

	remote := git.NewRemote(source.Storer, &config.RemoteConfig{Name: destinationRemoteName, URLs: []string{fileScheme + destinationDir}})
	steps := []string{"open", "push", "restore", "delete"}

	for failing := range 1 << len(steps) {
		for _, panics := range []bool{false, true} {
			gate := &tracedGate{failures: map[string]error{}}

			for index, step := range steps {
				if failing&(1<<index) != 0 {
					gate.failures[step] = errors.New(step)
				}
			}

			err := func() error {
				defer func() {
					if recovered := recover(); recovered != nil && !panics {
						panic(recovered)
					}
				}()

				return MirrorPushOptions{Gate: gate}.pushThroughGate(source, remote, nil, func([]string) error {
					if panics {
						_ = gate.call("push")

						panic("push")
					}

					return gate.call("push")
				})
			}()

			want := []string{"open", "push", "restore"}
			if !panics && gate.failures["push"] == nil {
				want = append(want, "delete")
			}

			if !slices.Equal(gate.calls, want) {
				t.Fatalf("failing %04b, panic %t: calls %v, want %v", failing, panics, gate.calls, want)
			}

			if failure := gate.failures["restore"]; !panics && failure != nil && !errors.Is(err, failure) {
				t.Fatalf("failing %04b: the failed restoration is not in %v", failing, err)
			}
		}
	}
}
