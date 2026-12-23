package mirroring

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestTokenHeader checks that the token is sent when there is one, and that no
// token header is sent otherwise.
func TestTokenHeader(t *testing.T) {
	t.Parallel()

	for _, token := range []string{"", "secret"} {
		var received []string

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			received = r.Header.Values("Private-Token")

			writeJSONResponse(w, http.StatusOK, `{"id": 1}`)
		}))
		t.Cleanup(server.Close)

		instance, err := buildGitlabInstance(&GitlabInstanceOpts{GitlabURL: server.URL, GitlabToken: token, Role: RoleSource})
		if err != nil {
			t.Fatal(err)
		}

		_, _, err = instance.Gitlab.Users.CurrentUser()
		if err != nil {
			t.Fatal(err)
		}

		if token == "" && len(received) != 0 {
			t.Errorf("without a token, the token header was sent: %q", received)
		}

		if token != "" && (len(received) != 1 || received[0] != token) {
			t.Errorf("token header = %q, want %q", received, token)
		}
	}
}
