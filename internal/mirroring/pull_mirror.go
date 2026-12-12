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

	isPremium, err := g.IsLicensePremium()
	if err != nil {
		if !args.ForcePremium && !args.ForceNonPremium {
			return false, fmt.Errorf("failed to check if destination GitLab instance is premium: %w", err)
		}
	}

	// A licensed destination can hold pull mirrors, even when it is driven without
	// them (--destination-force-freemium turns the leftover ones off): their
	// settings have to be read along with the projects. So they are when the
	// license could not be checked.
	g.discovery.pullMirrorDetails = isPremium || args.ForcePremium || err != nil

	return !args.ForceNonPremium && (thresholdOk && (isPremium || args.ForcePremium)), nil
}
