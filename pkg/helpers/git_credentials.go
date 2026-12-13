package helpers

import (
	"errors"
	"fmt"
	nethttp "net/http"
	"net/url"
	"strings"

	"github.com/go-git/go-git/v5/plumbing/transport"
)

var errNotBasicAuth = errors.New("only a username and password (or token) can be put in a URL")

// CredentialURL is a URL carrying the credentials of a git authentication, for
// a server to clone it with. It must never be logged: Redact removes the secret
// from what is.
type CredentialURL struct {
	url    string
	secret string
	// escapedSecret is secret as the URL carries it, percent-encoded.
	escapedSecret string
}

// URLWithCredentials returns rawURL carrying the credentials auth would send
// (see BuildHTTPAuth). Without credentials, the URL is returned as is.
func URLWithCredentials(rawURL string, auth transport.AuthMethod) (CredentialURL, error) {
	headers, err := httpAuthHeaders(auth)
	if err != nil {
		return CredentialURL{}, err
	}

	if headers.authorization == "" {
		return CredentialURL{url: rawURL}, nil
	}

	request := &nethttp.Request{Header: nethttp.Header{"Authorization": {headers.authorization}}}

	user, password, ok := request.BasicAuth()
	if !ok {
		return CredentialURL{}, errNotBasicAuth
	}

	parsed, err := url.Parse(rawURL)
	if err != nil {
		return CredentialURL{}, fmt.Errorf("failed to parse %s: %w", rawURL, err)
	}

	parsed.User = url.UserPassword(user, password)

	_, escapedSecret, _ := strings.Cut(parsed.User.String(), ":")

	return CredentialURL{url: parsed.String(), secret: password, escapedSecret: escapedSecret}, nil
}

// URL returns the URL with its credentials.
func (c CredentialURL) URL() string {
	return c.url
}

// Redact returns text without the secret of the URL.
func (c CredentialURL) Redact(text string) string {
	if c.secret == "" {
		return text
	}

	text = strings.ReplaceAll(text, c.secret, "REDACTED")
	if c.escapedSecret != "" {
		text = strings.ReplaceAll(text, c.escapedSecret, "REDACTED")
	}

	return text
}
