package traefik_add_trace_id_header_2

import (
	"crypto/rand"
	"sync"

	"github.com/cdwiegand/traefik-add-trace-id-header-2/ulid"
)

// ulidEntropy is a concurrency-safe monotonic entropy source for ULIDs.
//
// It replaces ulid.DefaultEntropy, whose Read method is promoted through an
// embedded interface inside an embedded interface: Yaegi, which runs this
// plugin in Traefik, cannot resolve that method and panics on every ULID.
// Both methods are defined directly here, and Read uses an explicit field.
type ulidEntropy struct {
	mu        sync.Mutex
	monotonic *ulid.MonotonicEntropy
}

func newULIDEntropy() *ulidEntropy {
	return &ulidEntropy{monotonic: ulid.Monotonic(rand.Reader, 0)}
}

// Read implements io.Reader, which ulid.MonotonicReader requires.
func (e *ulidEntropy) Read(p []byte) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.monotonic.Reader.Read(p)
}

// MonotonicRead implements ulid.MonotonicReader.
func (e *ulidEntropy) MonotonicRead(ms uint64, p []byte) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.monotonic.MonotonicRead(ms, p)
}
