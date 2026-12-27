package integration

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

var rangeContent = strings.Repeat("0123456789", 100)

func TestResponses(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		reqHeader  http.Header
		backend    http.HandlerFunc
		wantStatus int
		wantBody   string
		check      func(t *testing.T, resp *http.Response, body []byte)
	}{
		{
			name: "fixed length body",
			backend: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", "5")
				_, _ = io.WriteString(w, "hello")
			},
			wantStatus: http.StatusOK, wantBody: "hello",
			check: func(t *testing.T, resp *http.Response, _ []byte) {
				if resp.ContentLength != 5 {
					t.Fatalf("content length %d, want 5", resp.ContentLength)
				}
			},
		},
		{
			name:       "empty body",
			backend:    func(w http.ResponseWriter, r *http.Request) {},
			wantStatus: http.StatusOK,
		},
		{
			name: "backend sets its own trace ID",
			backend: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set(traceHeader, "backend-id")
				_, _ = io.WriteString(w, "ok")
			},
			wantStatus: http.StatusOK, wantBody: "ok",
		},
		{
			name: "no content",
			backend: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name:      "not modified",
			reqHeader: http.Header{"If-None-Match": {`"v1"`}},
			backend: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"v1"`)
				http.ServeContent(w, r, "a.txt", time.Time{}, strings.NewReader(rangeContent))
			},
			wantStatus: http.StatusNotModified,
		},
		{
			name:   "head",
			method: http.MethodHead,
			backend: func(w http.ResponseWriter, r *http.Request) {
				http.ServeContent(w, r, "a.txt", time.Time{}, strings.NewReader(rangeContent))
			},
			wantStatus: http.StatusOK,
			check: func(t *testing.T, resp *http.Response, _ []byte) {
				if got := resp.Header.Get("Content-Length"); got != strconv.Itoa(len(rangeContent)) {
					t.Fatalf("HEAD content length %q, want %d", got, len(rangeContent))
				}
			},
		},
		{
			name:      "byte range",
			reqHeader: http.Header{"Range": {"bytes=10-19"}},
			backend: func(w http.ResponseWriter, r *http.Request) {
				http.ServeContent(w, r, "a.txt", time.Time{}, strings.NewReader(rangeContent))
			},
			wantStatus: http.StatusPartialContent, wantBody: rangeContent[10:20],
			check: func(t *testing.T, resp *http.Response, _ []byte) {
				if got := resp.Header.Get("Content-Range"); got != "bytes 10-19/1000" {
					t.Fatalf("content range %q", got)
				}
			},
		},
		{
			name: "error status",
			backend: func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "boom", http.StatusBadGateway)
			},
			wantStatus: http.StatusBadGateway, wantBody: "boom\n",
		},
		{
			name: "redirect",
			backend: func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "/elsewhere", http.StatusFound)
			},
			wantStatus: http.StatusFound,
			check: func(t *testing.T, resp *http.Response, _ []byte) {
				if resp.Header.Get("Location") != "/elsewhere" {
					t.Fatalf("location %q", resp.Header.Get("Location"))
				}
			},
		},
		{
			name:      "gzip encoded body passes through",
			reqHeader: http.Header{"Accept-Encoding": {"gzip"}},
			backend: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Encoding", "gzip")
				gz := gzip.NewWriter(w)
				_, _ = io.WriteString(gz, strings.Repeat("compressible ", 1000))
				_ = gz.Close()
			},
			wantStatus: http.StatusOK,
			check: func(t *testing.T, resp *http.Response, body []byte) {
				if resp.Header.Get("Content-Encoding") != "gzip" {
					t.Fatalf("content encoding %q, want gzip", resp.Header.Get("Content-Encoding"))
				}
				gz, err := gzip.NewReader(bytes.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				plain, err := io.ReadAll(gz)
				if err != nil || string(plain) != strings.Repeat("compressible ", 1000) {
					t.Fatalf("gzip body did not round-trip: %v", err)
				}
			},
		},
	}
	forEachStack(t, func(t *testing.T, mode pluginMode, fe frontend) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				st := newStack(t, mode, fe, nil, tt.backend)
				method := tt.method
				if method == "" {
					method = http.MethodGet
				}
				req, err := http.NewRequest(method, st.baseURL+"/", nil)
				if err != nil {
					t.Fatal(err)
				}
				for k, v := range tt.reqHeader {
					req.Header[k] = v
				}
				client := *st.client
				client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
				resp, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				body, err := io.ReadAll(resp.Body)
				if err != nil {
					t.Fatal(err)
				}
				mustProto(t, resp, fe)
				mustMatchTraceID(t, resp)
				if resp.StatusCode != tt.wantStatus {
					t.Fatalf("status %d, want %d", resp.StatusCode, tt.wantStatus)
				}
				// Cases with their own check may have bodies not worth spelling out.
				if (tt.check == nil || tt.wantBody != "") && string(body) != tt.wantBody {
					t.Fatalf("body %q, want %q", body, tt.wantBody)
				}
				if tt.check != nil {
					tt.check(t, resp, body)
				}
			})
		}
	})
}
