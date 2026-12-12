//go:build e2e

package e2e

import (
	"fmt"
	"slices"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// acceptLocalImports lets the instance import repositories by URL from its own
// network, where the source of the tests is. Only ever turned on, the
// scenarios running at the same time are not affected. The background jobs
// running the imports may see the change a minute late, which is why
// bootstrap.sh turns it on before the suite runs.
func (s *steps) acceptLocalImports() error {
	settings, _, err := s.w.env.client.Settings.GetSettings()
	if err != nil {
		return fmt.Errorf("get the application settings: %w", err)
	}

	sources := settings.ImportSources
	if !slices.Contains(sources, "git") {
		sources = append(sources, "git")
	}

	_, _, err = s.w.env.client.Settings.UpdateSettings(&gitlab.UpdateSettingsOptions{
		AllowLocalRequestsFromWebHooksAndServices: new(true),
		ImportSources: &sources,
	})
	if err != nil {
		return fmt.Errorf("accept the repository imports from the local network: %w", err)
	}

	return nil
}
