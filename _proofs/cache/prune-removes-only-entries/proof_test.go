//proof:target pkg/helpers

package helpers

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// prunedDirectory is a directory of a generated cache.
type prunedDirectory struct {
	path                      string
	marker, lockFile, expired bool
}

// isExpiredEntry tells whether Prune must remove the directory.
func (d *prunedDirectory) isExpiredEntry() bool {
	return strings.HasSuffix(d.path, cacheRepoSuffix) && (d.marker || d.lockFile) && d.expired
}

// TestProofPruneRemovesOnlyEntries prunes random trees. A directory goes exactly when it, or a directory above it, is
// an expired entry that is not itself inside an entry.
func TestProofPruneRemovesOnlyEntries(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(3, 4))
	removed, kept := 0, 0

	for run := range 300 {
		root := t.TempDir()

		cache, err := NewGitCache(root, time.Hour)
		if err != nil {
			t.Fatal(err)
		}

		directories := prunedTree(t, random, root)

		cache.Prune()

		for _, directory := range directories {
			_, err := os.Stat(directory.path)
			gone := os.IsNotExist(err)

			if want := prunedWith(directories, directory.path); gone != want {
				t.Fatalf("run %d: %+v removed: %t, want %t", run, directory, gone, want)
			}

			if gone {
				removed++
			} else {
				kept++
			}
		}
	}

	if removed == 0 || kept == 0 {
		t.Fatalf("%d directories removed, %d kept: both cases must occur", removed, kept)
	}
}

// prunedTree creates up to 8 directories below root, listed parents first.
func prunedTree(t *testing.T, random *rand.Rand, root string) []*prunedDirectory {
	t.Helper()

	var directories []*prunedDirectory

	for index := range 1 + random.IntN(8) {
		parent := root
		if len(directories) > 0 && random.IntN(2) == 0 {
			parent = directories[random.IntN(len(directories))].path
		}

		directory := &prunedDirectory{
			path:     filepath.Join(parent, fmt.Sprintf("d%d%s", index, []string{"", cacheRepoSuffix}[random.IntN(2)])),
			marker:   random.IntN(2) == 0,
			lockFile: random.IntN(3) == 0,
			expired:  random.IntN(3) > 0,
		}
		directories = append(directories, directory)

		if err := os.Mkdir(directory.path, 0o700); err != nil {
			t.Fatal(err)
		}

		marks := map[string]bool{filepath.Join(directory.path, lastUsedFileName): directory.marker, directory.path + cacheLockSuffix: directory.lockFile}
		for mark, wanted := range marks {
			if !wanted {
				continue
			}

			if err := os.WriteFile(mark, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Creating a child changes the time of its parent, so the times are set last.
	for _, directory := range directories {
		used := time.Now()
		if directory.expired {
			used = used.Add(-2 * time.Hour)
		}

		aged := directory.path
		if directory.marker {
			aged = filepath.Join(directory.path, lastUsedFileName)
		}

		if err := os.Chtimes(aged, used, used); err != nil {
			t.Fatal(err)
		}
	}

	return directories
}

// prunedWith tells whether the outermost entry holding path, or path itself, is expired.
func prunedWith(directories []*prunedDirectory, path string) bool {
	for _, directory := range directories {
		inside := path == directory.path || strings.HasPrefix(path, directory.path+string(filepath.Separator))
		if inside && strings.HasSuffix(directory.path, cacheRepoSuffix) && (directory.marker || directory.lockFile) {
			return directory.isExpiredEntry()
		}
	}

	return false
}
