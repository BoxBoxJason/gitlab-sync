package helpers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	nethttp "net/http"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/http"
)

// Git engines, the values of --git-engine.
const (
	// GitEngineAuto transfers with the git executable when there is a recent
	// enough one, and with go-git otherwise.
	GitEngineAuto = "auto"
	// GitEngineNative always transfers with the git executable.
	GitEngineNative = "native"
	// GitEngineGoGit always transfers with go-git, the embedded implementation.
	GitEngineGoGit = "go-git"
)

// nativeGitMinimum is the oldest git executable the native engine runs: 2.32
// is the first to honor GIT_CONFIG_COUNT and GIT_CONFIG_GLOBAL, which carry
// the credentials and isolate the run from the user's configuration.
//
//nolint:gochecknoglobals // read-only
var nativeGitMinimum = [2]int{2, 32}

var (
	errUnknownGitEngine = errors.New("unknown git engine")
	errGitTooOld        = errors.New("git executable too old")
	errNativeGit        = errors.New("git command failed")
)

// nativeGitPath is the git executable the clones, fetches and pushes run, or
// nil when go-git transfers them (see SetGitEngine).
//
//nolint:gochecknoglobals // process-wide setting, chosen once at startup like the git protocols of go-git
var nativeGitPath atomic.Pointer[string]

// SetGitEngine chooses what transfers the repositories: one of the GitEngine
// constants, "" meaning GitEngineAuto (see CurrentGitEngine for the outcome).
//
// The native engine runs the git executable found in PATH for the clones,
// fetches and pushes, about ten times faster than go-git on a big repository:
// go-git compresses and decompresses the packs in Go, on a single core. go-git
// still reads the refs and decides what to transfer, whatever the engine.
func SetGitEngine(engine string) error {
	switch engine {
	case GitEngineGoGit:
		nativeGitPath.Store(nil)

		return nil
	case GitEngineNative, GitEngineAuto, "":
	default:
		return fmt.Errorf("%w %q, want %s, %s or %s", errUnknownGitEngine, engine, GitEngineAuto, GitEngineNative, GitEngineGoGit)
	}

	path, err := findNativeGit()
	if err != nil {
		if engine == GitEngineNative {
			return err
		}

		nativeGitPath.Store(nil)

		return nil
	}

	nativeGitPath.Store(&path)

	return nil
}

// CurrentGitEngine returns what transfers the repositories, GitEngineNative or
// GitEngineGoGit.
func CurrentGitEngine() string {
	if nativeGit() == "" {
		return GitEngineGoGit
	}

	return GitEngineNative
}

// findNativeGit returns the path of a git executable recent enough for the
// native engine.
func findNativeGit() (string, error) {
	path, err := exec.LookPath("git")
	if err != nil {
		return "", fmt.Errorf("no git executable: %w", err)
	}

	output, err := exec.CommandContext(context.Background(), path, "version").Output() //nolint:gosec // path is the git found in PATH
	if err != nil {
		return "", fmt.Errorf("failed to run %s version: %w", path, err)
	}

	if !gitVersionAtLeast(string(output), nativeGitMinimum) {
		return "", fmt.Errorf("%w: %s is %q, the native engine needs %d.%d or later", errGitTooOld, path, strings.TrimSpace(string(output)), nativeGitMinimum[0], nativeGitMinimum[1])
	}

	return path, nil
}

var gitVersionPattern = regexp.MustCompile(`git version (\d+)\.(\d+)`)

// gitVersionAtLeast tells whether the output of git version is minimum or later.
func gitVersionAtLeast(output string, minimum [2]int) bool {
	match := gitVersionPattern.FindStringSubmatch(output)
	if match == nil {
		return false
	}

	major, majorErr := strconv.Atoi(match[1])
	minor, minorErr := strconv.Atoi(match[2])

	if majorErr != nil || minorErr != nil {
		return false
	}

	return major > minimum[0] || (major == minimum[0] && minor >= minimum[1])
}

// nativeGit returns the git executable of the native engine, "" when go-git
// transfers the repositories.
func nativeGit() string {
	path := nativeGitPath.Load()
	if path == nil {
		return ""
	}

	return *path
}

// nativeTransfer is a clone, fetch or push run by the git executable.
type nativeTransfer struct {
	// auth authenticates the requests, nil for anonymous access.
	auth transport.AuthMethod
	// gitDir is the bare repository the command runs in.
	gitDir string
	args   []string
}

// run runs the transfer and returns its error output: the progress, which
// tells how much was transferred, and the reason of a failure.
func (t nativeTransfer) run(executable string) (string, error) {
	env, err := nativeGitEnv(t.auth)
	if err != nil {
		return "", err
	}

	// The transfer is bounded by http.lowSpeedTime rather than by a deadline,
	// like the go-git transfers are by their idle timeout.
	cmd := exec.CommandContext(context.Background(), executable, append([]string{"--git-dir", t.gitDir}, t.args...)...) //nolint:gosec // the executable is the git found in PATH, the arguments are refspecs and URLs
	cmd.Env = env

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	err = cmd.Run()
	if err != nil {
		return stderr.String(), fmt.Errorf("%w: git %s: %w: %s", errNativeGit, t.args[0], err, lastLines(stderr.String()))
	}

	return stderr.String(), nil
}

// nativeGitEnv is the environment of a native git command: the process one,
// without what could change what git does (its GIT_* variables), and with a
// configuration of its own passed through GIT_CONFIG_COUNT.
//
// The credentials are passed as an http.extraHeader in that configuration,
// never on the command line, which any user of the machine can read. The
// system and user configurations, credential helpers and prompts are all off:
// a run must not depend on the machine it runs on, nor ever wait for an input.
func nativeGitEnv(auth transport.AuthMethod) ([]string, error) {
	headers, err := httpAuthHeaders(auth)
	if err != nil {
		return nil, err
	}

	config := [][2]string{
		{"credential.helper", ""},
		// Abort a transfer that moves less than a byte per second for as long as
		// a go-git connection may stay silent (see gitIdleTimeout).
		{"http.lowSpeedLimit", "1"},
		{"http.lowSpeedTime", strconv.Itoa(int(gitIdleTimeout.Seconds()))},
		// A run must not stop to repack a repository: the cache entries are
		// repacked by nothing, as with go-git.
		{"gc.auto", "0"},
		{"maintenance.auto", "false"},
	}

	if headers.authorization != "" {
		config = append(config, [2]string{"http.extraHeader", "Authorization: " + headers.authorization})
	}

	if headers.userAgent != "" {
		config = append(config, [2]string{"http.userAgent", headers.userAgent})
	}

	config = append(config, goTrustConfig()...)

	isolation := []string{
		// The push options fallback and the transferred bytes read the
		// messages of git, which must not be translated.
		"LC_ALL=C",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_CONFIG_COUNT=" + strconv.Itoa(len(config)),
	}

	env := make([]string, 0, len(os.Environ())+len(isolation)+2*len(config))

	for _, variable := range os.Environ() {
		if !strings.HasPrefix(variable, "GIT_") && !strings.HasPrefix(variable, "SSH_ASKPASS=") {
			env = append(env, variable)
		}
	}

	env = append(env, goProxyEnv()...)
	env = append(env, isolation...)

	for index, entry := range config {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", index, entry[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", index, entry[1]))
	}

	return env, nil
}

var errNotHTTPAuth = errors.New("the native git engine only supports HTTP authentication")

// httpHeaders are the headers an authentication sets on the git requests.
type httpHeaders struct {
	authorization string
	userAgent     string
}

// httpAuthHeaders returns the headers auth sets on a go-git request, whatever
// the authentication (see BuildHTTPAuth and WithUserAgent).
func httpAuthHeaders(auth transport.AuthMethod) (httpHeaders, error) {
	if auth == nil {
		return httpHeaders{}, nil
	}

	httpAuth, ok := auth.(http.AuthMethod)
	if !ok {
		return httpHeaders{}, fmt.Errorf("%w, not %s", errNotHTTPAuth, auth.Name())
	}

	request := &nethttp.Request{Header: nethttp.Header{}}
	httpAuth.SetAuth(request)

	return httpHeaders{authorization: request.Header.Get("Authorization"), userAgent: request.Header.Get("User-Agent")}, nil
}

// lastLines returns the end of a git error output, which holds the reason of a
// failure, on one line.
func lastLines(output string) string {
	const kept = 5

	lines := strings.FieldsFunc(output, func(r rune) bool { return r == '\n' || r == '\r' })
	if len(lines) > kept {
		lines = lines[len(lines)-kept:]
	}

	return strings.Join(lines, " | ")
}
