package mirroring

import (
	"fmt"

	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
)

// IsPullMirrorAvailable checks the destination GitLab instance for version and license compatibility.
func (g *GitlabInstance) IsPullMirrorAvailable(args *mirrorcfg.ParserArgs) (bool, error) {
	zap.L().Info("Checking destination GitLab instance")

	thresholdOk, err := g.IsVersionGreaterThanThreshold()
	if err != nil {
		return false, fmt.Errorf("destination GitLab instance version check failed: %w", err)
	}

	license, err := g.licenseStatus()
	if err != nil {
		if !args.ForcePremium && !args.ForceNonPremium {
			return false, fmt.Errorf("failed to check if destination GitLab instance is premium: %w", err)
		}
	}

	// A licensed destination can hold pull mirrors, even when it is driven without
	// them (--destination-force-freemium, a lapsed license or a legacy plan: the
	// leftover ones are turned off): their settings have to be read along with
	// the projects. So they are when the license could not be checked.
	g.discovery.pullMirrorDetails = license.licensed || args.ForcePremium || err != nil

	return !args.ForceNonPremium && (thresholdOk && (license.premium || args.ForcePremium)), nil
}
