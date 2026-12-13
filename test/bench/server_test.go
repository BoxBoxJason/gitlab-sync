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
	"strings"
	"sync"
	"testing"
	"time"
)

const readTimeout = time.Minute

// errMissingTool is a missing git or git http-backend: the benchmarks are
// skipped instead of failed, as they cannot run on that machine at all.
var errMissingTool = errors.New("missing tool")

// server serves the bare repositories under root over smart HTTP.
type server struct {
	http   *http.Server
	root   string
	url    string
	source string
}

var (
	setupOnce sync.Once
	shared    *server
	errSetup  error
)

// TestMain stops the server and removes its repositories once every benchmark ran.
func TestMain(m *testing.M) {
	m.Run()

	if shared != nil {
		shared.close()
	}
}

// setup starts the HTTP server and prepares the source repository, once for
// every benchmark of the process. It skips the benchmark when git is missing,
// and fails it on any other setup error.
func setup(b *testing.B) *server {
	b.Helper()

	setupOnce.Do(func() {
		shared, errSetup = start(context.Background())
	})

	switch {
	case errors.Is(errSetup, errMissingTool):
		b.Skip(errSetup)
	case errSetup != nil:
		b.Fatal(errSetup)
	default:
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

	srv, err := serve(ctx, root, backend)
	if err != nil {
		removeRoot(root)

		return nil, err
	}

	return srv, nil
}

// serve prepares the source repository under root and serves root with backend.
func serve(ctx context.Context, root, backend string) (*server, error) {
	var err error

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

	return &server{http: httpServer, root: root, url: url, source: url + "/source.git"}, nil
}

// close stops the server and removes the repositories it served.
func (s *server) close() {
	err := s.http.Close()
	if err != nil {
		log.Println("stop the benchmark server:", err)
	}

	removeRoot(s.root)
}

func removeRoot(root string) {
	err := os.RemoveAll(root)
	if err != nil {
		log.Println("remove the benchmark repositories:", err)
	}
}

// httpBackend locates git http-backend, which serves the repositories.
func httpBackend(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "git", "--exec-path").Output()
	if err != nil {
		return "", fmt.Errorf("%w: git is required for the benchmarks: %w", errMissingTool, err)
	}

	backend := filepath.Join(strings.TrimSpace(string(out)), "git-http-backend")

	_, err = os.Stat(backend)
	if err != nil {
		return "", fmt.Errorf("%w: git http-backend is required for the benchmarks: %w", errMissingTool, err)
	}

	return backend, nil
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

// repository is a bare repository the server serves.
type repository struct {
	url  string
	path string
}

// remove deletes the repository. A benchmark removes each copy once done with
// it: holding every copy until it ends could run out of disk space.
func (r repository) remove(b *testing.B) {
	b.Helper()

	err := os.RemoveAll(r.path)
	if err != nil {
		b.Log(err)
	}
}

// destination creates an empty bare repository accepting pushes.
func (s *server) destination(b *testing.B) repository {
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

	return repository{url: s.url + "/" + name, path: path}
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
