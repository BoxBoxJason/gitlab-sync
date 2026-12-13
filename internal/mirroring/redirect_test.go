package mirroring

import (
	"net/http"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

func TestRedirectKeepsTheTokenOnASecureChannelOnly(t *testing.T) {
	t.Parallel()

	tests := []struct {
		first, next string
		kept        bool
	}{
		{"https://gitlab.example/a", "https://gitlab.example/b", true},
		{"http://gitlab.example/a", "http://gitlab.example/b", true},
		{"http://gitlab.example/a", "https://gitlab.example/b", true},
		{"https://gitlab.example/a", "http://gitlab.example/b", false},
		{"https://gitlab.example/a", "https://storage.example/b", false},
	}

	for _, test := range tests {
		first := mustParseURL(t, test.first)
		next := mustParseURL(t, test.next)
		request := &http.Request{URL: next, Header: http.Header{}}
		request.Header.Set(gitlab.AccessTokenHeaderName, "secret")

		err := stripTokenOnCrossHostRedirect(request, []*http.Request{{URL: first}})
		if err != nil {
			t.Fatal(err)
		}

		if kept := request.Header.Get(gitlab.AccessTokenHeaderName) != ""; kept != test.kept {
			t.Errorf("%s -> %s: token kept = %v, want %v", test.first, test.next, kept, test.kept)
		}
	}
}
