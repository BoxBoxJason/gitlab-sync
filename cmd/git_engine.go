package cmd

import (
	"strings"

	"github.com/spf13/cobra"

	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

// addGitFlags registers the flags deciding how the repositories are copied,
// and returns the problems found in their environment variables.
func addGitFlags(rootCmd *cobra.Command, args *mirrorcfg.ParserArgs) []error {
	var envErrs []error

	importNew, err := helpers.EnvBool("GITLAB_SYNC_IMPORT_NEW_REPOSITORIES", false)
	if err != nil {
		envErrs = append(envErrs, err)
	}

	overwriteProtected, err := helpers.EnvBool("GITLAB_SYNC_OVERWRITE_PROTECTED_BRANCHES", false)
	if err != nil {
		envErrs = append(envErrs, err)
	}

	rootCmd.Flags().StringVar(&args.GitEngine, "git-engine", helpers.EnvString("GITLAB_SYNC_GIT_ENGINE", helpers.GitEngineAuto), "What clones, fetches and pushes the repositories: native (the git executable, 2.32 or later), go-git (embedded, slower on big repositories) or auto (native when available)")
	rootCmd.Flags().BoolVar(&args.ImportNewRepositories, "import-new-repositories", importNew, "Have the destination import the repository of each project it creates straight from the source, instead of copying it through gitlab-sync (freemium mirroring only; the source token is stored on the destination while the import runs)")
	rootCmd.Flags().BoolVar(&args.OverwriteProtectedBranches, "overwrite-protected-branches", overwriteProtected, "Allow force pushes on the protected destination branches whose history changed at the source, only while pushing, and delete the protected ones the source no longer has (freemium mirroring only)")

	return envErrs
}

// selectGitEngine applies --git-engine, and exits when it is unknown or asks
// for a git executable there is none of.
func selectGitEngine(engine string) {
	err := helpers.SetGitEngine(strings.TrimSpace(engine))
	if err != nil {
		zap.L().Fatal("Invalid --git-engine: " + err.Error())
	}

	zap.L().Debug("Git engine selected", zap.String("engine", helpers.CurrentGitEngine()))
}
