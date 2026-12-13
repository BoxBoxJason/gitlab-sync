package helpers

import (
	"context"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
)

func TestGitVersionAtLeast(t *testing.T) {
	t.Parallel()

	tests := []struct {
		output string
		want   bool
	}{
		{"git version 2.56.1\n", true},
		{"git version 2.32.0", true},
		{"git version 2.31.8", false},
		{"git version 3.0.0", true},
		{"git version 1.99.0", false},
		{"git version 2.39.3 (Apple Git-146)", true},
		{"not git", false},
	}

	for _, test := range tests {
		if got := gitVersionAtLeast(test.output, nativeGitMinimum); got != test.want {
			t.Errorf("gitVersionAtLeast(%q) = %v, want %v", test.output, got, test.want)
		}
	}
}

func TestTransferredBytes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		progress string
		want     int64
	}{
		{"remote: Counting objects: 3\rReceiving objects: 100% (902/902), 25.50 MiB | 30.00 MiB/s, done.\n", 25.5 * (1 << 20)},
		{"Writing objects:  50% (1/2)\rWriting objects: 100% (2/2), 254 bytes | 254.00 KiB/s, done.\n", 254},
		{"Receiving objects: 100% (3/3), done.\n", 0},
		{"Everything up-to-date\n", 0},
	}

	for _, test := range tests {
		if got := transferredBytes(test.progress); got != test.want {
			t.Errorf("transferredBytes(%q) = %d, want %d", test.progress, got, test.want)
		}
	}
}

func TestSetGitEngineRejectsUnknownEngines(t *testing.T) {
	t.Parallel()

	if err := SetGitEngine("libgit2"); err == nil {
		t.Error("SetGitEngine(libgit2) succeeded, want an error")
	}
}

func TestHTTPAuthHeaders(t *testing.T) {
	t.Parallel()

	headers, err := httpAuthHeaders(WithUserAgent(BuildHTTPAuth("", "secret"), "gitlab-sync/test"))
	if err != nil {
		t.Fatalf("httpAuthHeaders: %v", err)
	}

	request := &http.Request{Header: http.Header{"Authorization": {headers.authorization}}}

	user, password, ok := request.BasicAuth()
	if !ok || user != DefaultGitUser || password != "secret" {
		t.Errorf("Authorization = %q, want the basic authentication of %s:secret", headers.authorization, DefaultGitUser)
	}

	if headers.userAgent != "gitlab-sync/test" {
		t.Errorf("User-Agent = %q, want gitlab-sync/test", headers.userAgent)
	}

	headers, err = httpAuthHeaders(nil)
	if err != nil || headers != (httpHeaders{}) {
		t.Errorf("httpAuthHeaders(nil) = %+v, %v, want nothing", headers, err)
	}
}

// TestNativeGitEnv checks that the environment of a native git command drops
// the GIT_* variables of the process, and isolates git from the configuration
// of the machine.
func TestNativeGitEnv(t *testing.T) {
	t.Setenv("GIT_DIR", "/elsewhere")
	t.Setenv("GIT_CONFIG_PARAMETERS", "'credential.helper=store'")

	env, err := nativeGitEnv(BuildHTTPAuth("", "secret"))
	if err != nil {
		t.Fatalf("nativeGitEnv: %v", err)
	}

	for _, unwanted := range []string{"GIT_DIR=/elsewhere", "GIT_CONFIG_PARAMETERS='credential.helper=store'"} {
		if slices.Contains(env, unwanted) {
			t.Errorf("the environment keeps %s", unwanted)
		}
	}

	for _, wanted := range []string{"LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_KEY_0=credential.helper", "GIT_CONFIG_VALUE_0="} {
		if !slices.Contains(env, wanted) {
			t.Errorf("the environment lacks %s", wanted)
		}
	}

	if !slices.ContainsFunc(env, func(variable string) bool {
		return strings.HasPrefix(variable, "GIT_CONFIG_VALUE_") && strings.HasPrefix(strings.SplitN(variable, "=", 2)[1], "Authorization: Basic ")
	}) {
		t.Error("the environment does not carry the credentials as an http.extraHeader")
	}
}

// TestNativeTransferAuthenticates fetches and pushes with the git executable
// through a server that requires the credentials, and checks that the
// credentials and the User-Agent reach it while they never appear in the
// arguments of the command.
func TestNativeTransferAuthenticates(t *testing.T) {
	t.Parallel()

	native := nativeGitForTest(t)

	root := t.TempDir()
	seedBareRepo(t, filepath.Join(root, "source.git"))

	if _, err := git.PlainInit(filepath.Join(root, "destination.git"), true); err != nil {
		t.Fatalf("failed to initialize the destination: %v", err)
	}

	var (
		mu         sync.Mutex
		userAgents []string
	)

	backendHandler := &cgi.Handler{Path: native.backend, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=test"}}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if user, password, ok := request.BasicAuth(); !ok || user != "mirror" || password != "secret" {
			writer.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			writer.WriteHeader(http.StatusUnauthorized)

			return
		}

		mu.Lock()
		userAgents = append(userAgents, request.UserAgent())
		mu.Unlock()

		backendHandler.ServeHTTP(writer, request)
	}))
	t.Cleanup(server.Close)

	auth := WithUserAgent(BuildHTTPAuth("mirror", "secret"), "gitlab-sync/test")
	local := filepath.Join(t.TempDir(), "local.git")

	if _, err := git.PlainInit(local, true); err != nil {
		t.Fatalf("failed to initialize the local repository: %v", err)
	}

	transfers := [][]string{
		{"fetch", "--force", "--no-tags", "--progress", server.URL + "/source.git", "+refs/heads/*:refs/heads/*"},
		{"push", "--force", "--progress", server.URL + "/destination.git", "+refs/heads/*:refs/heads/*"},
	}

	for _, args := range transfers {
		if slices.ContainsFunc(args, func(arg string) bool { return strings.Contains(arg, "secret") }) {
			t.Fatalf("the arguments carry the credentials: %v", args)
		}

		if _, err := (nativeTransfer{auth: auth, gitDir: local, args: args}).run(native.executable); err != nil {
			t.Fatalf("git %s: %v", args[0], err)
		}
	}

	assertRef(t, filepath.Join(root, "destination.git"), "refs/heads/master", true)

	mu.Lock()
	seen := slices.Clone(userAgents)
	mu.Unlock()

	for _, userAgent := range seen {
		if userAgent != "gitlab-sync/test" {
			t.Errorf("a request carried the User-Agent %q, want gitlab-sync/test", userAgent)
		}
	}

	if _, err := (nativeTransfer{auth: nil, gitDir: local, args: transfers[0]}).run(native.executable); err == nil {
		t.Error("an anonymous fetch succeeded, want the authentication failure")
	}
}

// nativeGitTools are the git executable and the http-backend serving test repositories.
type nativeGitTools struct {
	executable string
	backend    string
}

// nativeGitForTest returns the git executable and its http-backend, skipping
// the test when either is missing.
func nativeGitForTest(t *testing.T) nativeGitTools {
	t.Helper()

	executable, err := findNativeGit()
	if err != nil {
		t.Skipf("no usable git executable: %v", err)
	}

	execPath, err := exec.CommandContext(context.Background(), executable, "--exec-path").Output()
	if err != nil {
		t.Skipf("git --exec-path: %v", err)
	}

	backend := filepath.Join(strings.TrimSpace(string(execPath)), "git-http-backend")
	if _, err = os.Stat(backend); err != nil {
		t.Skipf("no git http-backend: %v", err)
	}

	return nativeGitTools{executable: executable, backend: backend}
}

func TestRefSpecBatches(t *testing.T) {
	t.Parallel()

	refSpecs := []config.RefSpec{"+refs/heads/*:refs/heads/*", ":refs/tags/a", ":refs/tags/b", ":refs/tags/c"}

	batches := refSpecBatches(refSpecs, 40)
	if len(batches) != 2 || len(batches[0]) != 2 || batches[0][0] != refSpecs[0] || len(batches[1]) != 2 {
		t.Errorf("refSpecBatches = %v, want the updates and the first deletion, then the other two", batches)
	}

	if got := refSpecBatches(refSpecs, 1); len(got) != len(refSpecs) {
		t.Errorf("refSpecBatches with a tiny limit = %v, want one refspec per batch", got)
	}
}
