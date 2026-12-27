// Package integration runs the plugin, compiled and interpreted by Yaegi the
// way Traefik loads it, behind a Traefik-like reverse proxy and in front of
// HTTP/1.1, HTTP/2 (TLS and h2c) and HTTP/3 servers.
package integration

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	code := m.Run()
	cleanupYaegiGoPath()
	os.Exit(code)
}
