//go:build bench

package bench

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

const (
	defaultCommits = 1500
	// The synthetic history: every commit rewrites a few lines of a few files,
	// which gives git deltas to compute, and every hundredth commit is tagged.
	filesPerCommit = 4
	linesPerChange = 3
	files          = 200
	fileLines      = 400
	tagEvery       = 100
	firstTimestamp = 1700000000
)

func commitCount() int {
	value, err := strconv.Atoi(os.Getenv("GITLAB_SYNC_BENCH_COMMITS"))
	if err == nil && value > 0 {
		return value
	}

	return defaultCommits
}

// synthesize writes a bare repository holding the given number of commits with
// git fast-import. The content is pseudo-random but deterministic, so every run
// measures the same repository.
func synthesize(ctx context.Context, path string, commits int) error {
	err := git(ctx, "", "init", "--quiet", "--bare", path)
	if err != nil {
		return err
	}

	// The stream runs to hundreds of megabytes: generate it as fast-import reads it.
	stream, streamWriter := io.Pipe()

	go func() {
		// Always nil: CloseWithError only reports the error it is given.
		_ = streamWriter.CloseWithError(history(streamWriter, commits))
	}()

	importer := exec.CommandContext(ctx, "git", "fast-import", "--quiet")
	importer.Dir = path
	importer.Stdin = stream

	out, err := importer.CombinedOutput()
	// Unblock the generator if fast-import stopped reading early.
	_ = stream.CloseWithError(errors.New("fast-import exited"))

	if err != nil {
		return fmt.Errorf("fast-import: %w: %s", err, out)
	}

	return git(ctx, path, "repack", "-adq")
}

// history writes the fast-import stream of the synthetic repository to w.
func history(w io.Writer, commits int) error {
	random := rand.New(rand.NewPCG(1, 2))
	contents := make([][]string, files)

	for file := range contents {
		contents[file] = make([]string, fileLines)
		for line := range contents[file] {
			contents[file][line] = randomLine(random)
		}
	}

	stream := bufio.NewWriter(w)

	for commit := range commits {
		// Consecutive commits on the same branch chain up on their own.
		message := fmt.Sprintf("commit %d", commit)
		_, err := fmt.Fprintf(stream, "commit refs/heads/main\nmark :%d\ncommitter Bench <bench@example.com> %d +0000\ndata %d\n%s\n",
			commit+1, firstTimestamp+commit, len(message), message)
		if err != nil {
			return fmt.Errorf("write commit %d: %w", commit, err)
		}

		changed := make([]int, 0, files)
		if commit == 0 {
			for file := range files {
				changed = append(changed, file)
			}
		} else {
			for range filesPerCommit {
				changed = append(changed, random.IntN(files))
			}
		}

		for _, file := range changed {
			for range linesPerChange {
				contents[file][random.IntN(fileLines)] = randomLine(random)
			}

			body := strings.Join(contents[file], "\n")
			_, err = fmt.Fprintf(stream, "M 644 inline src/file%03d.txt\ndata %d\n%s\n", file, len(body), body)
			if err != nil {
				return fmt.Errorf("write commit %d: %w", commit, err)
			}
		}

		if commit%tagEvery == tagEvery-1 {
			_, err = fmt.Fprintf(stream, "\nreset refs/tags/v%d\nfrom :%d\n", commit/tagEvery, commit+1)
			if err != nil {
				return fmt.Errorf("write tag %d: %w", commit/tagEvery, err)
			}
		}
	}

	err := stream.Flush()
	if err != nil {
		return fmt.Errorf("flush: %w", err)
	}

	return nil
}

func randomLine(random *rand.Rand) string {
	const (
		alphabet  = "abcdefghijklmnopqrstuvwxyz     "
		minLength = 60
		spread    = 40
	)

	line := make([]byte, minLength+random.IntN(spread))
	for i := range line {
		line[i] = alphabet[random.IntN(len(alphabet))]
	}

	return string(line)
}
