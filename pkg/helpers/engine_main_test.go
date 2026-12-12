package helpers

import (
	"fmt"
	"os"
	"testing"
)

// TestMain runs the tests with the git engine GITLAB_SYNC_TEST_GIT_ENGINE
// names, go-git when it is unset: `make test` runs the package with both.
func TestMain(m *testing.M) {
	if engine := os.Getenv("GITLAB_SYNC_TEST_GIT_ENGINE"); engine != "" {
		err := SetGitEngine(engine)
		if err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)

			os.Exit(2)
		}
	}

	m.Run()
}
