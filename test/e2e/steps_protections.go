//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/cucumber/godog"
	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

func (s *steps) registerProtectionSteps(scenario *godog.ScenarioContext) {
	scenario.Step(`^the destination project "([^"]+)" protects "([^"]+)", where (developers|maintainers|no one) can push$`, s.protect)
	scenario.Step(`^the branch protections of the destination project "([^"]+)" are known$`, s.recordProtections)
	scenario.Step(`^the branch protections of the destination project "([^"]+)" have not changed$`, s.sameProtections)
}

// protect adds a branch protection rule that refuses force pushes. The rule GitLab
// may have added by itself for the default branch is kept as it is.
func (s *steps) protect(name, rule, pushers string) error {
	levels := map[string]gitlab.AccessLevelValue{
		"developers":  gitlab.DeveloperPermissions,
		"maintainers": gitlab.MaintainerPermissions,
		"no one":      gitlab.NoPermissions,
	}
	fullPath := s.w.fullPath(roleDestination, name)

	_, response, err := s.w.env.client.ProtectedBranches.ProtectRepositoryBranches(fullPath, &gitlab.ProtectRepositoryBranchesOptions{
		Name:             &rule,
		PushAccessLevel:  new(levels[pushers]),
		MergeAccessLevel: new(gitlab.DeveloperPermissions),
	})
	if err != nil {
		if response != nil && alreadyProtected(response.StatusCode, err) {
			return nil
		}

		return fmt.Errorf("protect %s of %s: %w", rule, fullPath, err)
	}

	return nil
}

// alreadyProtected tells whether GitLab refused a rule because it exists: 409 when
// it was there before the request, 422 when it was added during the request.
func alreadyProtected(status int, err error) bool {
	return status == http.StatusConflict ||
		(status == http.StatusUnprocessableEntity && strings.Contains(err.Error(), "has already been taken"))
}

// protections describes every branch protection rule of a destination project, identifiers included.
func (s *steps) protections(name string) (string, error) {
	fullPath := s.w.fullPath(roleDestination, name)

	rules, _, err := s.w.env.client.ProtectedBranches.ListProtectedBranches(fullPath, nil)
	if err != nil {
		return "", fmt.Errorf("list the protected branches of %s: %w", fullPath, err)
	}

	if len(rules) == 0 {
		return "", fmt.Errorf("the destination project %s protects no branch", name)
	}

	described, err := json.Marshal(rules)
	if err != nil {
		return "", fmt.Errorf("describe the protected branches of %s: %w", fullPath, err)
	}

	return string(described), nil
}

func (s *steps) recordProtections(name string) error {
	described, err := s.protections(name)
	if err != nil {
		return err
	}

	if s.w.protections == nil {
		s.w.protections = make(map[string]string)
	}

	s.w.protections[name] = described

	return nil
}

func (s *steps) sameProtections(name string) error {
	want, known := s.w.protections[name]
	if !known {
		return fmt.Errorf("the branch protections of %s were not recorded", name)
	}

	got, err := s.protections(name)
	if err != nil {
		return err
	}

	if got != want {
		return fmt.Errorf("the branch protections of %s are %s, want %s%s", name, got, want, s.w.describe())
	}

	return nil
}
