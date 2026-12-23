//proof:target internal/mirroring

package mirroring

import (
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"net/http"
	"strings"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// redirectChain answers each request with a redirect to the next URL, and records the requests.
type redirectChain struct {
	next []string
	sent []*http.Request
}

func (c *redirectChain) RoundTrip(request *http.Request) (*http.Response, error) {
	c.sent = append(c.sent, request)

	response := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: request}
	if len(c.sent) <= len(c.next) {
		response.StatusCode = http.StatusFound
		response.Header.Set("Location", c.next[len(c.sent)-1])
	}

	return response, nil
}

// tokenHeaders are the headers that may carry the token of an instance.
var tokenHeaders = []string{gitlab.AccessTokenHeaderName, "Authorization", "Job-Token"}

// followRedirects has the HTTP client of an instance request urls[0] with a token, be redirected along the others, and
// returns the requests it sent.
func followRedirects(ctx context.Context, t *testing.T, urls []string) []*http.Request {
	t.Helper()

	instance, err := buildGitlabInstance(&GitlabInstanceOpts{GitlabURL: "https://gitlab.example.com", GitlabToken: "token"})
	if err != nil {
		t.Fatal(err)
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, urls[0], nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, header := range tokenHeaders {
		request.Header.Set(header, "token")
	}

	chain := &redirectChain{next: urls[1:]}
	client := instance.Gitlab.HTTPClient()
	client.Transport = chain

	response, err := client.Do(request)
	if err != nil {
		t.Fatal(errors.Join(err, ctx.Err()))
	}

	_ = response.Body.Close()

	if len(chain.sent) != len(urls) {
		t.Fatalf("%d requests sent along %v", len(chain.sent), urls)
	}

	return chain.sent
}

func holdsToken(request *http.Request) bool {
	for _, header := range tokenHeaders {
		if request.Header.Get(header) != "" {
			return true
		}
	}

	return false
}

// TestProofTokenStaysOnChannel follows random redirects. A request only holds the token on the host of the first one,
// and over https when the first one was.
func TestProofTokenStaysOnChannel(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(41, 42))
	hosts := []string{"gitlab.example.com", "GitLab.Example.com", "gitlab.example.com:8443", "sub.gitlab.example.com", "example.com", "evil.example"}
	kept, dropped := 0, 0

	for range 20_000 {
		urls := make([]string, 2+random.IntN(5))
		for i := range urls {
			urls[i] = []string{"http", "https"}[random.IntN(2)] + "://" + hosts[random.IntN(len(hosts))] + "/file"
		}

		sent := followRedirects(t.Context(), t, urls)
		first := sent[0].URL

		for _, request := range sent[1:] {
			if !holdsToken(request) {
				dropped++

				continue
			}

			kept++

			if !strings.EqualFold(request.URL.Host, first.Host) || (first.Scheme == "https" && request.URL.Scheme != "https") {
				t.Fatalf("%v: the token was sent to %s", urls, request.URL)
			}
		}
	}

	if kept == 0 || dropped == 0 {
		t.Fatalf("token kept %d times, dropped %d times: both cases must occur", kept, dropped)
	}
}
