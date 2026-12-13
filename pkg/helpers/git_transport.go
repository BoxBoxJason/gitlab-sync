package helpers

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	nethttp "net/http"
	"os"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing/transport/client"
	"github.com/go-git/go-git/v5/plumbing/transport/http"
	"go.uber.org/zap"
)

// go-git stops reading the answer of a push at the status report, which the
// server sends before running its post-receive hooks. Exiting then drops the
// connection and GitLab kills the hooks: no pipeline, no push event.
//
//nolint:gochecknoinits // the protocols must be installed before any concurrent git operation
func init() {
	gitClient := http.NewClient(&nethttp.Client{Transport: &drainPushTransport{base: newIdleTimeoutTransport(gitIdleTimeout)}})

	client.InstallProtocol("http", gitClient)
	client.InstallProtocol("https", gitClient)
}

// gitIdleTimeout is how long a git connection may go without sending or
// receiving a byte before it is dropped. A clone or push of a big repository can
// last for hours, so the whole transfer is not bounded, only its silences: a hung
// server or a half-open connection would otherwise hold a git slot forever and,
// with every slot taken, stop the mirroring of all the other repositories. GitLab
// sends keep-alive packets while it prepares or processes a pack, so a healthy
// transfer is never silent for that long.
const gitIdleTimeout = 10 * time.Minute

// gitDialTimeout bounds the connection to the git server.
const gitDialTimeout = 30 * time.Second

// newIdleTimeoutTransport returns a copy of the default transport whose
// connections fail once idle for timeout (see idleTimeoutConn).
func newIdleTimeoutTransport(timeout time.Duration) *nethttp.Transport {
	defaultTransport, ok := nethttp.DefaultTransport.(*nethttp.Transport)
	if !ok {
		defaultTransport = &nethttp.Transport{Proxy: nethttp.ProxyFromEnvironment}
	}

	transport := defaultTransport.Clone()
	dialer := &net.Dialer{Timeout: gitDialTimeout, KeepAlive: gitDialTimeout}

	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dialer.DialContext(ctx, network, address)
		if err != nil {
			return nil, fmt.Errorf("dial %s: %w", address, err)
		}

		return &idleTimeoutConn{Conn: conn, timeout: timeout}, nil
	}

	return transport
}

// idleTimeoutConn fails the reads and writes of a connection that saw no
// traffic for timeout. Any read or write pushes back both deadlines: the HTTP
// transport keeps a read pending while it uploads a pack, and that read must not
// time out as long as the upload makes progress.
type idleTimeoutConn struct {
	net.Conn

	timeout time.Duration
}

func (c *idleTimeoutConn) Read(buffer []byte) (int, error) {
	c.extendDeadline()

	read, err := c.Conn.Read(buffer)
	gitStats.bytesReceived.Add(int64(read))

	return read, err //nolint:wrapcheck // transparent wrapper, the error is the connection's own
}

func (c *idleTimeoutConn) Write(buffer []byte) (int, error) {
	c.extendDeadline()

	written, err := c.Conn.Write(buffer)
	gitStats.bytesSent.Add(int64(written))

	return written, err //nolint:wrapcheck // transparent wrapper, the error is the connection's own
}

func (c *idleTimeoutConn) extendDeadline() {
	// Failing to set it only loses the bound, the transfer itself is unaffected.
	_ = c.SetDeadline(time.Now().Add(c.timeout)) //nolint:errcheck // see above
}

// drainPushTransport only hands the answer of a push back once the server is
// done with it.
type drainPushTransport struct {
	base nethttp.RoundTripper
}

// RoundTrip implements http.RoundTripper.
func (t *drainPushTransport) RoundTrip(request *nethttp.Request) (*nethttp.Response, error) {
	response, err := t.base.RoundTrip(request)
	if err != nil {
		return nil, fmt.Errorf("git request failed: %w", err)
	}

	if request.Method != nethttp.MethodPost || !strings.HasSuffix(request.URL.Path, "/git-receive-pack") {
		return response, nil
	}

	// A truncated answer is left for go-git to judge from the status report.
	body, readErr := io.ReadAll(response.Body)
	closeErr := response.Body.Close()

	if readErr != nil || closeErr != nil {
		zap.L().Warn("Failed to read the whole answer of a git push", zap.NamedError("read", readErr), zap.NamedError("close", closeErr))
	}

	response.Body = io.NopCloser(bytes.NewReader(body))

	return response, nil
}

// goTrustConfig is the git configuration trusting the certificates go-git
// trusts through SSL_CERT_FILE and SSL_CERT_DIR, which git, through libcurl,
// ignores.
func goTrustConfig() [][2]string {
	var config [][2]string

	if file := os.Getenv("SSL_CERT_FILE"); file != "" {
		config = append(config, [2]string{"http.sslCAInfo", file})
	}

	if dirs := os.Getenv("SSL_CERT_DIR"); dirs != "" {
		dir, _, _ := strings.Cut(dirs, string(os.PathListSeparator))
		config = append(config, [2]string{"http.sslCAPath", dir})
	}

	return config
}

// goProxyEnv passes HTTP_PROXY, which go-git honors, on as http_proxy:
// libcurl ignores the upper case variable for plain HTTP URLs.
func goProxyEnv() []string {
	proxy := os.Getenv("HTTP_PROXY")
	if proxy == "" || os.Getenv("http_proxy") != "" {
		return nil
	}

	return []string{"http_proxy=" + proxy}
}
