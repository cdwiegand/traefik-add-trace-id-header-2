package traefik_add_trace_id_header_2

import (
	"errors"
	"net/http"
	"testing"
)

func newTestTraceWriter(rw http.ResponseWriter) *traceResponseWriter {
	return &traceResponseWriter{ResponseWriter: rw, headerName: defaultHeaderName, traceValue: "trace-1"}
}

func TestIsStreamingResponse(t *testing.T) {
	tests := []struct {
		name   string
		header http.Header
		want   bool
	}{
		{name: "no content length", header: http.Header{}, want: true},
		{name: "fixed length", header: http.Header{"Content-Length": {"10"}}},
		{name: "sse without length", header: http.Header{"Content-Type": {"text/event-stream"}}, want: true},
		{name: "sse with parameters and length", header: http.Header{"Content-Type": {"Text/Event-Stream; charset=utf-8"}, "Content-Length": {"10"}}, want: true},
		{name: "json with length", header: http.Header{"Content-Type": {"application/json"}, "Content-Length": {"2"}}},
		{name: "malformed content type with length", header: http.Header{"Content-Type": {";;"}, "Content-Length": {"2"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isStreamingResponse(tt.header); got != tt.want {
				t.Fatalf("isStreamingResponse(%v) = %v, want %v", tt.header, got, tt.want)
			}
		})
	}
}

func TestTraceWriterFlushesStreamingResponses(t *testing.T) {
	under := newCapabilityWriter()
	w := newTestTraceWriter(under)
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	if under.flushes != 1 {
		t.Fatalf("flushes after headers = %d, want 1", under.flushes)
	}
	for i := 0; i < 3; i++ {
		if _, err := w.Write([]byte("data: x\n\n")); err != nil {
			t.Fatal(err)
		}
	}
	if under.flushes != 4 {
		t.Fatalf("flushes after 3 writes = %d, want 4", under.flushes)
	}
	if got := under.Header().Get(defaultHeaderName); got != "trace-1" {
		t.Fatalf("trace header %q, want %q", got, "trace-1")
	}
}

func TestTraceWriterImplicitWriteHeaderStreams(t *testing.T) {
	under := newCapabilityWriter()
	w := newTestTraceWriter(under)
	if _, err := w.Write([]byte("chunk")); err != nil {
		t.Fatal(err)
	}
	if under.Code != http.StatusOK || under.flushes != 2 {
		t.Fatalf("status %d flushes %d, want 200 and 2 (headers, write)", under.Code, under.flushes)
	}
}

// Fixed-length bodies are flushed after each write, so slowly produced bodies
// still reach the client when the proxy's periodic flushes cannot, but their
// headers are not flushed on their own.
func TestTraceWriterFlushesFixedLengthWritesOnly(t *testing.T) {
	under := newCapabilityWriter()
	w := newTestTraceWriter(under)
	w.Header().Set("Content-Length", "10")
	w.WriteHeader(http.StatusOK)
	if under.flushes != 0 {
		t.Fatalf("fixed-length headers were flushed %d times, want 0", under.flushes)
	}
	for _, part := range []string{"hello", "world"} {
		if _, err := w.Write([]byte(part)); err != nil {
			t.Fatal(err)
		}
	}
	if under.flushes != 2 {
		t.Fatalf("flushes after 2 writes = %d, want 2", under.flushes)
	}
}

func TestTraceWriterInformationalThenFinal(t *testing.T) {
	under := newCapabilityWriter()
	w := newTestTraceWriter(under)
	w.WriteHeader(http.StatusEarlyHints)
	if w.wroteHeader || w.streaming || under.flushes != 0 {
		t.Fatalf("1xx committed the response: wroteHeader=%v streaming=%v flushes=%d", w.wroteHeader, w.streaming, under.flushes)
	}
	// A downstream handler replacing the header after 1xx still gets the selected ID.
	w.Header().Set(defaultHeaderName, "backend-id")
	w.WriteHeader(http.StatusOK)
	if !w.wroteHeader || under.Header().Get(defaultHeaderName) != "trace-1" {
		t.Fatalf("final response header %q, want %q", under.Header().Get(defaultHeaderName), "trace-1")
	}
}

func TestTraceWriterDoesNotFlushUpgrades(t *testing.T) {
	under := newCapabilityWriter()
	w := newTestTraceWriter(under)
	w.WriteHeader(http.StatusSwitchingProtocols)
	if !w.wroteHeader || w.streaming || under.flushes != 0 {
		t.Fatalf("101: wroteHeader=%v streaming=%v flushes=%d, want true false 0", w.wroteHeader, w.streaming, under.flushes)
	}
}

func TestTraceWriterSuperfluousWriteHeaderPassesThrough(t *testing.T) {
	under := newCapabilityWriter()
	w := newTestTraceWriter(under)
	w.Header().Set("Content-Length", "0")
	w.WriteHeader(http.StatusNotFound)
	w.WriteHeader(http.StatusInternalServerError)
	if under.Code != http.StatusNotFound {
		t.Fatalf("status %d, want the first status 404", under.Code)
	}
}

func TestTraceWriterStreamingWithoutFlushSupport(t *testing.T) {
	under := newMinimalWriter()
	w := newTestTraceWriter(under)
	if _, err := w.Write([]byte("chunk")); err != nil {
		t.Fatalf("write failed when the underlying writer cannot flush: %v", err)
	}
	if string(under.body) != "chunk" || under.header.Get(defaultHeaderName) != "trace-1" {
		t.Fatalf("body %q header %q", under.body, under.header.Get(defaultHeaderName))
	}
	if err := w.FlushError(); !errors.Is(err, http.ErrNotSupported) {
		t.Fatalf("FlushError = %v, want http.ErrNotSupported", err)
	}
}

func TestTraceWriterPassesThroughCapabilities(t *testing.T) {
	under := newCapabilityWriter()
	w := newTestTraceWriter(under)
	if _, _, err := w.Hijack(); err != nil || !under.hijacked {
		t.Fatalf("Hijack did not reach the underlying writer: %v", err)
	}
	if err := w.Push("/style.css", nil); err != nil || under.pushTarget != "/style.css" {
		t.Fatalf("Push did not reach the underlying writer: %v", err)
	}
	if w.Unwrap() != http.ResponseWriter(under) {
		t.Fatal("Unwrap did not return the underlying writer")
	}
	w.Flush()
	if under.flushes == 0 {
		t.Fatal("Flush did not reach the underlying writer")
	}
}

func TestTraceWriterReportsMissingCapabilities(t *testing.T) {
	w := newTestTraceWriter(newMinimalWriter())
	if _, _, err := w.Hijack(); !errors.Is(err, http.ErrNotSupported) {
		t.Fatalf("Hijack = %v, want http.ErrNotSupported", err)
	}
	if err := w.Push("/style.css", nil); !errors.Is(err, http.ErrNotSupported) {
		t.Fatalf("Push = %v, want http.ErrNotSupported", err)
	}
}
