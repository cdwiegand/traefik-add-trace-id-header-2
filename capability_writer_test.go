package traefik_add_trace_id_header_2

import (
	"bufio"
	"net"
	"net/http"
	"net/http/httptest"
)

// capabilityWriter is a ResponseWriter that supports flushing, hijacking and
// server push, and records how each was used.
type capabilityWriter struct {
	*httptest.ResponseRecorder
	flushes    int
	hijacked   bool
	pushTarget string
}

func newCapabilityWriter() *capabilityWriter {
	return &capabilityWriter{ResponseRecorder: httptest.NewRecorder()}
}

func (w *capabilityWriter) Flush() {
	w.flushes++
	w.ResponseRecorder.Flush()
}

func (w *capabilityWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.hijacked = true
	return nil, nil, nil
}

func (w *capabilityWriter) Push(target string, _ *http.PushOptions) error {
	w.pushTarget = target
	return nil
}
