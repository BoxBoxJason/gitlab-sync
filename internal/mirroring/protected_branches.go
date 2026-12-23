package mirroring

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

const protectedBranchesPerPage = 100

// branchGate has a destination project accept a push that rewrites protected branches. It implements helpers.BranchGate.
type branchGate struct {
	destination *GitlabInstance
	project     *gitlab.Project
}

// Open allows force pushes on the protected branches the push overwrites, then deletes the protected branches that
// block it. It returns the other protected branches to delete: GitLab refuses a push that deletes one. Nothing is
// deleted when a branch could not be opened.
func (b *branchGate) Open(rewrites helpers.BranchRewrites) ([]string, error) {
	rules, err := b.destination.fetchProtectedBranches(b.project)
	if err != nil {
		return nil, err
	}

	withheld := protectedAmong(rules, rewrites.Deleted)

	err = openRules(rules, rewrites.Overwritten, func(rule *gitlab.ProtectedBranch) error {
		return b.destination.protections.open(b.project, rule.Name)
	})
	if err != nil {
		return withheld, err
	}

	blocking := protectedAmong(rules, rewrites.Blocking)

	err = b.Delete(blocking)
	if err != nil {
		return withheld, err
	}

	return slices.DeleteFunc(withheld, func(branch string) bool { return slices.Contains(blocking, branch) }), nil
}

// Restore disallows force pushes again on the branches Open allowed them on. It fails with a blocking error.
func (b *branchGate) Restore() error {
	return b.destination.protections.restoreProject(b.project)
}

// Delete deletes protected branches through the API. The rules protecting them are left in place.
func (b *branchGate) Delete(branches []string) error {
	var errs []error

	for _, branch := range branches {
		zap.L().Info("Deleting a protected branch the source no longer has", zap.String("project", b.project.PathWithNamespace), zap.String("branch", branch))

		_, err := b.destination.Gitlab.Branches.DeleteBranch(b.project.ID, branch)
		if err != nil {
			errs = append(errs, fmt.Errorf("failed to delete the protected branch %s of %s: %w", branch, b.project.PathWithNamespace, err))
		}
	}

	return errors.Join(errs...)
}

// protectedAmong returns the branches that rules protect.
//
//proof:protections/push-is-accepted
func protectedAmong(rules []*gitlab.ProtectedBranch, branches []string) []string {
	var protected []string

	for _, branch := range branches {
		if len(matchingRules(rules, branch)) > 0 {
			protected = append(protected, branch)
		}
	}

	return protected
}

// fetchProtectedBranches lists the branch protection rules of a project.
//
//proof:listings/every-page-is-read
func (g *GitlabInstance) fetchProtectedBranches(project *gitlab.Project) ([]*gitlab.ProtectedBranch, error) {
	fetchOpts := &gitlab.ListProtectedBranchesOptions{ListOptions: gitlab.ListOptions{PerPage: protectedBranchesPerPage, Page: 1}}

	var rules []*gitlab.ProtectedBranch

	for {
		fetchedRules, resp, err := g.Gitlab.ProtectedBranches.ListProtectedBranches(project.ID, fetchOpts)
		if err != nil {
			return nil, fmt.Errorf("failed to list the protected branches of %s: %w", project.PathWithNamespace, err)
		}

		rules = append(rules, fetchedRules...)

		if resp.NextPage == 0 {
			return rules, nil
		}

		fetchOpts.Page = resp.NextPage
	}
}

// openRules calls open on the rules to change for GitLab to accept a forced push of branches, and records in rules
// the ones it opened. A branch needs one matching rule that allows force pushes: when there is none, its rules are
// tried from the longest pattern to the shortest until one opens. It fails when a branch is left with none.
//
//proof:protections/push-is-accepted
func openRules(rules []*gitlab.ProtectedBranch, branches []string, open func(*gitlab.ProtectedBranch) error) error {
	var errs []error

	for _, branch := range branches {
		matching := matchingRules(rules, branch)
		if len(matching) == 0 || slices.ContainsFunc(matching, allowsForcePush) {
			continue
		}

		var refusals []error

		for _, rule := range matching {
			err := open(rule)
			if err == nil {
				rule.AllowForcePush = true

				break
			}

			refusals = append(refusals, err)
		}

		if !slices.ContainsFunc(matching, allowsForcePush) {
			errs = append(errs, refusals...)
		}
	}

	return errors.Join(errs...)
}

func allowsForcePush(rule *gitlab.ProtectedBranch) bool {
	return rule.AllowForcePush
}

// matchingRules returns the rules protecting branch, the longest pattern first.
func matchingRules(rules []*gitlab.ProtectedBranch, branch string) []*gitlab.ProtectedBranch {
	var matching []*gitlab.ProtectedBranch

	for _, rule := range rules {
		if ruleMatches(rule.Name, branch) {
			matching = append(matching, rule)
		}
	}

	slices.SortStableFunc(matching, func(first, second *gitlab.ProtectedBranch) int {
		return cmp.Compare(len(second.Name), len(first.Name))
	})

	return matching
}

// ruleMatches tells whether the name of a protection rule covers branch: a "*" stands for any characters, "/"
// included, and the case matters.
func ruleMatches(rule, branch string) bool {
	pattern := strings.ReplaceAll(regexp.QuoteMeta(rule), `\*`, ".*")

	return regexp.MustCompile(`(?s)\A` + pattern + `\z`).MatchString(branch)
}
