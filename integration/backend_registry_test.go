package integration

import (
	"io"
	"net/http"
	"sync"
)

// backendRegistry is one live backend whose handler per request path is set
// by each test, so a single Traefik configuration can serve every scenario.
type backendRegistry struct {
	mu       sync.Mutex
	handlers map[string]http.Handler
}

func newBackendRegistry() *backendRegistry {
	return &backendRegistry{handlers: map[string]http.Handler{}}
}

func (b *backendRegistry) handle(path string, h http.Handler) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.handlers[path] = h
}

func (b *backendRegistry) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(seenHeader, r.Header.Get(traceHeader))
	b.mu.Lock()
	h, ok := b.handlers[r.URL.Path]
	b.mu.Unlock()
	if !ok {
		_, _ = io.WriteString(w, "ok")
		return
	}
	h.ServeHTTP(w, r)
}
