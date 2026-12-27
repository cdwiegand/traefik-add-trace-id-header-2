package integration

import (
	"io"
	"net/http"
	"net/http/httptrace"
	"net/textproto"
	"sync"
	"testing"
)

// gRPC and similar protocols send status in trailers after a streamed body.
func TestTrailers(t *testing.T) {
	forEachStack(t, func(t *testing.T, mode pluginMode, fe frontend) {
		st := newStack(t, mode, fe, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Trailer", "X-Checksum")
			w.Header().Set("Content-Type", "application/grpc")
			_, _ = io.WriteString(w, "message one|")
			_, _ = io.WriteString(w, "message two")
			w.Header().Set("X-Checksum", "abc123")
		}))
		resp, err := st.client.Get(st.baseURL)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		mustMatchTraceID(t, resp)
		if string(body) != "message one|message two" {
			t.Fatalf("body %q", body)
		}
		if got := resp.Trailer.Get("X-Checksum"); got != "abc123" {
			t.Fatalf("trailer X-Checksum %q, want %q (trailers %v)", got, "abc123", resp.Trailer)
		}
	})
}

func TestEarlyHints(t *testing.T) {
	forEachStack(t, func(t *testing.T, mode pluginMode, fe frontend) {
		st := newStack(t, mode, fe, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Link", "</style.css>; rel=preload; as=style")
			w.WriteHeader(http.StatusEarlyHints)
			w.Header().Del("Link")
			_, _ = io.WriteString(w, "page")
		}))
		var mu sync.Mutex
		var hints []int
		trace := &httptrace.ClientTrace{
			Got1xxResponse: func(code int, header textproto.MIMEHeader) error {
				mu.Lock()
				defer mu.Unlock()
				if header.Get("Link") != "" {
					hints = append(hints, code)
				}
				return nil
			},
		}
		req, err := http.NewRequestWithContext(httptrace.WithClientTrace(t.Context(), trace), http.MethodGet, st.baseURL, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := st.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		mustMatchTraceID(t, resp)
		if resp.StatusCode != http.StatusOK || string(body) != "page" {
			t.Fatalf("final response %d %q", resp.StatusCode, body)
		}
		mu.Lock()
		defer mu.Unlock()
		if fe.protoMajor == 3 {
			// quic-go's HTTP/3 client does not report 1xx responses to httptrace.
			return
		}
		if len(hints) != 1 || hints[0] != http.StatusEarlyHints {
			t.Fatalf("early hints seen %v, want one 103 with its Link header", hints)
		}
	})
}
