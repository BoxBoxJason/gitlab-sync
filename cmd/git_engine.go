package cmd

import (
	"strings"

	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

// selectGitEngine applies --git-engine, and exits when it is unknown or asks
// for a git executable there is none of.
func selectGitEngine(engine string) {
	err := helpers.SetGitEngine(strings.TrimSpace(engine))
	if err != nil {
		zap.L().Fatal("Invalid --git-engine: " + err.Error())
	}

	zap.L().Debug("Git engine selected", zap.String("engine", helpers.CurrentGitEngine()))
}
