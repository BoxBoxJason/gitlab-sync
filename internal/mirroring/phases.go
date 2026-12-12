package mirroring

import (
	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/internal/telemetry"
)

// runMirroringPhases runs what follows the fetch: the dry run output, or the
// creation of the groups and then of the projects (groups must exist before
// the projects they hold).
func runMirroringPhases(instances mirroringInstances, gitlabMirrorArgs *mirrorcfg.ParserArgs) {
	source, destination := instances.source, instances.destination

	if gitlabMirrorArgs.DryRun {
		telemetry.RunPhase(telemetry.PhaseDryRun, func() {
			destination.DryRun(source, gitlabMirrorArgs.MirrorMapping)
		})

		return
	}

	telemetry.RunPhase(telemetry.PhaseGroups, func() {
		destination.CreateGroups(source, gitlabMirrorArgs.MirrorMapping)
	})

	telemetry.RunPhase(telemetry.PhaseProjects, func() {
		prefetchEntityKeys(source, destination, gitlabMirrorArgs.MirrorMapping)
		destination.CreateProjects(source, gitlabMirrorArgs.MirrorMapping)
	})
}
