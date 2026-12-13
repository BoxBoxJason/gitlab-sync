package helpers

import (
	"strings"
	"testing"
)

func TestURLWithCredentials(t *testing.T) {
	t.Parallel()

	withCredentials, err := URLWithCredentials("https://source.example/team/app.git", WithUserAgent(BuildHTTPAuth("mirror", "s3cr/t"), "agent"))
	if err != nil {
		t.Fatalf("URLWithCredentials: %v", err)
	}

	if got, want := withCredentials.URL(), "https://mirror:s3cr%2Ft@source.example/team/app.git"; got != want {
		t.Errorf("URL() = %q, want %q", got, want)
	}

	if got := withCredentials.Redact("cannot clone with s3cr/t"); strings.Contains(got, "s3cr/t") {
		t.Errorf("Redact left the secret in %q", got)
	}

	if got := withCredentials.Redact("cannot clone " + withCredentials.URL()); strings.Contains(got, "s3cr") {
		t.Errorf("Redact left the escaped secret in %q", got)
	}

	anonymous, err := URLWithCredentials("https://source.example/team/app.git", nil)
	if err != nil || anonymous.URL() != "https://source.example/team/app.git" {
		t.Errorf("URLWithCredentials without credentials = %q, %v, want the URL as is", anonymous.URL(), err)
	}

	if got := anonymous.Redact("text"); got != "text" {
		t.Errorf("Redact without secret = %q, want the text as is", got)
	}
}
