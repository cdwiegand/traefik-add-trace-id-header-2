package integration

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"testing"
	"time"
)

// traefikFlushInterval is Traefik's default responseForwarding.flushInterval.
const traefikFlushInterval = 100 * time.Millisecond

// newTraefikLikeProxy builds the reverse proxy Traefik places behind its
// middleware chain: httputil.ReverseProxy with Traefik's default flush interval.
func newTraefikLikeProxy(t *testing.T, backend *httptest.Server) http.Handler {
	t.Helper()
	target, err := url.Parse(backend.URL)
	if err != nil {
		t.Fatal(err)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	t.Cleanup(transport.CloseIdleConnections)
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.Transport = transport
	proxy.FlushInterval = traefikFlushInterval
	proxy.ErrorLog = log.New(io.Discard, "", 0)
	return proxy
}
