package traefik_add_trace_id_header_2

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCreateConfigDefaults(t *testing.T) {
	config := CreateConfig()
	if config.HeaderName != defaultHeaderName || config.UUIDGen != "4" || !config.AddToResponse ||
		config.Verbose || config.ValuePrefix != "" || config.ValueSuffix != "" || len(config.TrustedIPs) != 0 {
		t.Fatalf("unexpected defaults: %+v", config)
	}
}

func TestNewRejectsNilConfig(t *testing.T) {
	if _, err := New(context.Background(), http.NotFoundHandler(), nil, "trace-id-test"); err == nil {
		t.Fatal("expected an error for a nil config")
	}
}

// Traefik decodes only the keys the admin set into a zero Config, so empty
// values must fall back to the defaults rather than produce broken headers.
func TestNewFillsEmptyValuesWithDefaults(t *testing.T) {
	var gotHeader string
	next := http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		gotHeader = req.Header.Get(defaultHeaderName)
	})
	handler, err := New(context.Background(), next, &Config{}, "trace-id-test")
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://example.com", nil))
	mustBeUUID(t, gotHeader, '4')
	if rec.Header().Get(defaultHeaderName) != "" {
		t.Fatal("a zero Config must not add the header to the response")
	}
}

func TestUntrustedMultipleIncomingValuesAreReplaced(t *testing.T) {
	var got []string
	next := http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		got = req.Header.Values(defaultHeaderName)
	})
	handler, err := New(context.Background(), next, CreateConfig(), "trace-id-test")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://example.com", nil)
	req.Header.Add(defaultHeaderName, "spoofed-1")
	req.Header.Add(defaultHeaderName, "spoofed-2")
	handler.ServeHTTP(httptest.NewRecorder(), req)
	if len(got) != 1 || strings.HasPrefix(got[0], "spoofed") {
		t.Fatalf("incoming values %q were not replaced by one generated ID", got)
	}
}

func TestTrustedPeerKeepsFirstIncomingValue(t *testing.T) {
	var got []string
	next := http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		got = req.Header.Values(defaultHeaderName)
	})
	config := CreateConfig()
	config.TrustedIPs = []string{"192.0.2.0/24"}
	handler, err := New(context.Background(), next, config, "trace-id-test")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://example.com", nil) // RemoteAddr is 192.0.2.1:1234
	req.Header.Add(defaultHeaderName, "upstream-1")
	req.Header.Add(defaultHeaderName, "upstream-2")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if len(got) != 1 || got[0] != "upstream-1" {
		t.Fatalf("request values %q, want only %q", got, "upstream-1")
	}
	if values := rec.Header().Values(defaultHeaderName); len(values) != 1 || values[0] != "upstream-1" {
		t.Fatalf("response values %q, want only %q", values, "upstream-1")
	}
}

func TestVerboseLogsTraceID(t *testing.T) {
	var buf bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(previous) })
	config := CreateConfig()
	config.Verbose = true
	handler, err := New(context.Background(), http.NotFoundHandler(), config, "trace-id-test")
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://example.com", nil))
	want := defaultHeaderName + ": " + rec.Header().Get(defaultHeaderName)
	if !strings.Contains(buf.String(), want) {
		t.Fatalf("log %q does not contain %q", buf.String(), want)
	}
}
