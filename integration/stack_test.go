package integration

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

const (
	traceHeader = "X-Trace-Id"
	// seenHeader echoes the trace ID the backend received on the request.
	seenHeader = "X-Seen-Trace-Id"
)

// stack is a frontend serving the plugin, in front of a Traefik-like proxy to a backend.
type stack struct {
	baseURL  string
	client   *http.Client
	frontend frontend
}

func newStack(t *testing.T, mode pluginMode, fe frontend, s settings, backend http.Handler) *stack {
	t.Helper()
	backendServer := httptest.NewServer(echoTraceID(backend))
	t.Cleanup(backendServer.Close)
	handler := mode.build(t, s, newTraefikLikeProxy(t, backendServer))
	baseURL, client := fe.start(t, handler)
	return &stack{baseURL: baseURL, client: client, frontend: fe}
}

func echoTraceID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set(seenHeader, req.Header.Get(traceHeader))
		next.ServeHTTP(w, req)
	})
}

// forEachStack runs fn for every plugin mode and frontend protocol.
func forEachStack(t *testing.T, fn func(t *testing.T, mode pluginMode, fe frontend)) {
	t.Helper()
	for _, mode := range pluginModes {
		for _, fe := range frontends {
			t.Run(mode.name+"/"+fe.name, func(t *testing.T) { fn(t, mode, fe) })
		}
	}
}

// mustMatchTraceID checks the response carries exactly one trace ID, the one
// the backend saw on the request.
func mustMatchTraceID(t *testing.T, resp *http.Response) string {
	t.Helper()
	values := resp.Header.Values(traceHeader)
	seen := resp.Header.Get(seenHeader)
	if len(values) != 1 || values[0] == "" || values[0] != seen {
		t.Fatalf("response trace IDs %q, want exactly the request's %q", values, seen)
	}
	return seen
}

func mustProto(t *testing.T, resp *http.Response, fe frontend) {
	t.Helper()
	if resp.ProtoMajor != fe.protoMajor {
		t.Fatalf("response protocol %s, want HTTP/%d", resp.Proto, fe.protoMajor)
	}
}
