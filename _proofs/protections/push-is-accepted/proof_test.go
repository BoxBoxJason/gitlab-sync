//proof:target internal/mirroring

package mirroring

import (
	"errors"
	"math/rand/v2"
	"slices"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// wildcardCovers tells whether a rule covers a branch, "*" standing for any characters.
func wildcardCovers(rule, branch string) bool {
	if rule == "" {
		return branch == ""
	}

	if rule[0] == '*' {
		return wildcardCovers(rule[1:], branch) || (branch != "" && wildcardCovers(rule, branch[1:]))
	}

	return branch != "" && rule[0] == branch[0] && wildcardCovers(rule[1:], branch[1:])
}

// TestProofPushIsAccepted opens random rules, some of which GitLab refuses to change, for random overwritten branches.
// A branch ends up accepted unless every rule covering it is refused, which is reported. The rules opened covered a
// branch GitLab refused, and did not allow force pushes. protectedAmong returns the covered branches.
func TestProofPushIsAccepted(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(45, 46))
	names := []string{"main", "ma*", "*", "release/*", "release/1", "*/1", "Main", "m.in", "*a*n*", "release/*/x"}
	branches := []string{"main", "Main", "release/1", "release/1/x", "dev", "mxin", "ma"}

	for run := range 50_000 {
		var rules []*gitlab.ProtectedBranch

		initial, openable := map[string]bool{}, map[string]bool{}

		for _, index := range random.Perm(len(names))[:random.IntN(6)] {
			rule := &gitlab.ProtectedBranch{Name: names[index], AllowForcePush: random.IntN(4) == 0}
			rules = append(rules, rule)
			initial[rule.Name], openable[rule.Name] = rule.AllowForcePush, random.IntN(3) > 0
		}

		current := func(rule *gitlab.ProtectedBranch) bool { return rule.AllowForcePush }
		before := func(rule *gitlab.ProtectedBranch) bool { return initial[rule.Name] }
		// refusedBy tells whether GitLab refuses to overwrite a branch, given the setting of each rule.
		refusedBy := func(allows func(*gitlab.ProtectedBranch) bool, branch string) bool {
			covering := slices.DeleteFunc(slices.Clone(rules), func(rule *gitlab.ProtectedBranch) bool { return !wildcardCovers(rule.Name, branch) })

			return len(covering) > 0 && !slices.ContainsFunc(covering, allows)
		}

		var overwritten []string
		for _, index := range random.Perm(len(branches))[:random.IntN(4)] {
			overwritten = append(overwritten, branches[index])
		}

		var opened []string

		err := openRules(rules, overwritten, func(rule *gitlab.ProtectedBranch) error {
			if !openable[rule.Name] {
				return errors.New("refused")
			}

			opened = append(opened, rule.Name)

			return nil
		})

		left := false

		for _, branch := range overwritten {
			if !refusedBy(current, branch) {
				continue
			}

			left = true

			for _, rule := range rules {
				if openable[rule.Name] && wildcardCovers(rule.Name, branch) {
					t.Fatalf("run %d: %s is left refused although %s could be opened", run, branch, rule.Name)
				}
			}
		}

		if left != (err != nil) {
			t.Fatalf("run %d: a branch is left refused: %t, error: %v", run, left, err)
		}

		refusedBefore := slices.DeleteFunc(slices.Clone(overwritten), func(branch string) bool { return !refusedBy(before, branch) })
		if len(opened) > len(refusedBefore) {
			t.Fatalf("run %d: %v were opened for the refused branches %v", run, opened, refusedBefore)
		}

		for _, name := range opened {
			relevant := slices.ContainsFunc(overwritten, func(branch string) bool { return wildcardCovers(name, branch) && refusedBy(before, branch) })
			if initial[name] || !relevant {
				t.Fatalf("run %d: %s was opened for %v, allowing force pushes before: %t", run, name, overwritten, initial[name])
			}
		}

		for _, rule := range rules {
			if rule.AllowForcePush != (initial[rule.Name] || slices.Contains(opened, rule.Name)) {
				t.Fatalf("run %d: %s is recorded as allowing force pushes: %t, opened: %v", run, rule.Name, rule.AllowForcePush, opened)
			}
		}

		unprotected := func(branch string) bool {
			return !slices.ContainsFunc(rules, func(rule *gitlab.ProtectedBranch) bool { return wildcardCovers(rule.Name, branch) })
		}
		if got, want := protectedAmong(rules, branches), slices.DeleteFunc(slices.Clone(branches), unprotected); !slices.Equal(got, want) {
			t.Fatalf("run %d: protected branches %v, want %v", run, got, want)
		}
	}
}
