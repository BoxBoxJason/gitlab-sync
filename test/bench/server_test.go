//go:build bench

package bench

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/cgi"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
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
	readTimeout    = time.Minute
)

// server serves the bare repositories under root over smart HTTP.
type server struct {
	root   string
	url    string
	source string
}

var (
	setupOnce sync.Once
	shared    *server
	errSetup  error
)

// setup starts the HTTP server and prepares the source repository, once for
// every benchmark of the process. It skips the benchmark when git is missing.
func setup(b *testing.B) *server {
	b.Helper()

	setupOnce.Do(func() {
		shared, errSetup = start(context.Background())
	})

	if errSetup != nil {
		b.Skip(errSetup)
	}

	return shared
}

func start(ctx context.Context) (*server, error) {
	backend, err := httpBackend(ctx)
	if err != nil {
		return nil, err
	}

	root, err := os.MkdirTemp("", "gitlab-sync-bench-*")
	if err != nil {
		return nil, fmt.Errorf("create the server root: %w", err)
	}

	sourcePath := filepath.Join(root, "source.git")

	if existing := os.Getenv("GITLAB_SYNC_BENCH_REPO"); existing != "" {
		err = git(ctx, "", "clone", "--quiet", "--mirror", existing, sourcePath)
	} else {
		err = synthesize(ctx, sourcePath, commitCount())
	}

	if err != nil {
		return nil, err
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen: %w", err)
	}

	httpServer := &http.Server{
		Handler: &cgi.Handler{
			Path: backend,
			Env:  []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=bench"},
		},
		ReadHeaderTimeout: readTimeout,
	}

	go func() {
		serveErr := httpServer.Serve(listener)
		if !errors.Is(serveErr, http.ErrServerClosed) {
			log.Println("benchmark server stopped:", serveErr)
		}
	}()

	url := "http://" + listener.Addr().String()

	return &server{root: root, url: url, source: url + "/source.git"}, nil
}

// httpBackend locates git http-backend, which serves the repositories.
func httpBackend(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "git", "--exec-path").Output()
	if err != nil {
		return "", fmt.Errorf("git is required for the benchmarks: %w", err)
	}

	backend := filepath.Join(strings.TrimSpace(string(out)), "git-http-backend")

	_, err = os.Stat(backend)
	if err != nil {
		return "", fmt.Errorf("git http-backend is required for the benchmarks: %w", err)
	}

	return backend, nil
}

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

	importer := exec.CommandContext(ctx, "git", "fast-import", "--quiet")
	importer.Dir = path
	importer.Stdin = strings.NewReader(string(history(commits)))

	out, err := importer.CombinedOutput()
	if err != nil {
		return fmt.Errorf("fast-import: %w: %s", err, out)
	}

	return git(ctx, path, "repack", "-adq")
}

// history returns the fast-import stream of the synthetic repository.
func history(commits int) []byte {
	random := rand.New(rand.NewPCG(1, 2))
	contents := make([][]string, files)

	for file := range contents {
		contents[file] = make([]string, fileLines)
		for line := range contents[file] {
			contents[file][line] = randomLine(random)
		}
	}

	var stream []byte

	for commit := range commits {
		// Consecutive commits on the same branch chain up on their own.
		message := fmt.Sprintf("commit %d", commit)
		stream = fmt.Appendf(stream, "commit refs/heads/main\nmark :%d\ncommitter Bench <bench@example.com> %d +0000\ndata %d\n%s\n",
			commit+1, firstTimestamp+commit, len(message), message)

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
			stream = fmt.Appendf(stream, "M 644 inline src/file%03d.txt\ndata %d\n%s\n", file, len(body), body)
		}

		if commit%tagEvery == tagEvery-1 {
			stream = fmt.Appendf(stream, "\nreset refs/tags/v%d\nfrom :%d\n", commit/tagEvery, commit+1)
		}
	}

	return stream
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

// git runs the native git client in dir.
func git(ctx context.Context, dir string, args ...string) error {
	_, err := gitOutput(ctx, dir, args...)

	return err
}

// gitOutput runs the native git client in dir and returns its standard output.
func gitOutput(ctx context.Context, dir string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, "git", args...)
	command.Dir = dir

	var stderr strings.Builder

	command.Stderr = &stderr

	out, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, stderr.String())
	}

	return strings.TrimSpace(string(out)), nil
}

// destination creates an empty bare repository accepting pushes and returns its URL.
func (s *server) destination(b *testing.B) string {
	b.Helper()

	name := fmt.Sprintf("dst-%d.git", rand.Int64())
	path := filepath.Join(s.root, name)

	err := git(b.Context(), "", "init", "--quiet", "--bare", path)
	if err == nil {
		err = git(b.Context(), path, "config", "http.receivepack", "true")
	}

	if err != nil {
		b.Fatal(err)
	}

	b.Cleanup(func() {
		removeErr := os.RemoveAll(path)
		if removeErr != nil {
			b.Log(removeErr)
		}
	})

	return s.url + "/" + name
}

// sourceSize is the size of the source objects, reported as throughput.
func (s *server) sourceSize(b *testing.B) int64 {
	b.Helper()

	var size int64

	err := filepath.Walk(filepath.Join(s.root, "source.git", "objects"), func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return fmt.Errorf("walk %s: %w", path, err)
		}

		if !info.IsDir() {
			size += info.Size()
		}

		return nil
	})
	if err != nil {
		b.Fatal(err)
	}

	return size
}
