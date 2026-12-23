//proof:target internal/mirrorcfg

package mirrorcfg

import (
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
)

// TestProofDestinationsAreInjective drops the collisions of random mappings whose configured entries, being
// validated, have distinct destinations. The destinations left are distinct whatever their case, every configured
// entry is left, and each dropped entry has its error and lost to an entry that is left.
func TestProofDestinationsAreInjective(t *testing.T) {
	t.Parallel()

	paths := []string{"a", "A", "a/b", "A/b", "a/B", "c", "C", "d"}
	random := rand.New(rand.NewPCG(11, 12))
	dropped := 0

	for run := range 50_000 {
		mapping := &MirrorMapping{Projects: map[string]*MirroringOptions{}, Groups: map[string]*MirroringOptions{}}
		entries := map[string]map[string]*MirroringOptions{ProjectType: mapping.Projects, GroupType: mapping.Groups}
		configured := map[string]map[string]struct{}{ProjectType: {}, GroupType: {}}
		all := map[string]string{}
		claimed := map[string]bool{}

		for index := range random.IntN(10) {
			entryType := []string{ProjectType, GroupType}[random.IntN(2)]
			source := strconv.Itoa(random.IntN(100)) + "-" + strconv.Itoa(index)
			destination := paths[random.IntN(len(paths))]

			if key := strings.ToLower(destination); random.IntN(2) == 0 && !claimed[key] {
				claimed[key] = true
				configured[entryType][source] = struct{}{}
			}

			entries[entryType][source] = &MirroringOptions{DestinationPath: destination}
			all[entryType+source] = strings.ToLower(destination)
		}

		errs := mapping.DropCollidingDestinations(configured[ProjectType], configured[GroupType])

		owners := map[string]string{}

		for entryType, left := range entries {
			for source, options := range left {
				key := strings.ToLower(options.DestinationPath)
				if owner, taken := owners[key]; taken {
					t.Fatalf("run %d: %s and %s are both mirrored to %s", run, owner, source, key)
				}

				owners[key] = source

				delete(all, entryType+source)
			}

			for source := range configured[entryType] {
				if _, kept := left[source]; !kept {
					t.Fatalf("run %d: the configured %s %s was dropped", run, entryType, source)
				}
			}
		}

		if len(errs) != len(all) {
			t.Fatalf("run %d: %d entries dropped, %d errors", run, len(all), len(errs))
		}

		for source, destination := range all {
			if _, taken := owners[destination]; !taken {
				t.Fatalf("run %d: %s was dropped although nothing is mirrored to %s", run, source, destination)
			}
		}

		dropped += len(all)
	}

	if dropped == 0 {
		t.Fatal("no entry was dropped")
	}
}
