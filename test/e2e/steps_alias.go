//go:build e2e

package e2e

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

// alias gives a role a URL of the instance on another host name than the one it
// builds its own URLs on: 127.0.0.1 for localhost, and the other way around.
func (s *steps) alias(role string) error {
	instance, err := url.Parse(s.w.env.url)
	if err != nil {
		return fmt.Errorf("parse the instance URL: %w", err)
	}

	alias := map[string]string{"localhost": "127.0.0.1", "127.0.0.1": "localhost"}[instance.Hostname()]
	if alias == "" {
		return fmt.Errorf("the instance URL %s has no other host name to reach it on", s.w.env.url)
	}

	instance.Host = net.JoinHostPort(alias, instance.Port())
	s.w.urls[role] = strings.TrimSuffix(instance.String(), "/")

	return nil
}
