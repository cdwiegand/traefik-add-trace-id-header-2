package integration

import (
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

func TestSettingsThroughProtocols(t *testing.T) {
	tests := []struct {
		name     string
		settings settings
		incoming string
		header   string
		check    func(t *testing.T, resp *http.Response, requestID string)
	}{
		{
			name:     "trusted loopback peer keeps incoming ID",
			settings: settings{"TrustedIPs": []string{"127.0.0.1", "::1"}},
			incoming: "upstream-id",
			header:   traceHeader,
			check: func(t *testing.T, resp *http.Response, requestID string) {
				if requestID != "upstream-id" || resp.Header.Get(traceHeader) != "upstream-id" {
					t.Fatalf("request ID %q response ID %q, want upstream-id for both", requestID, resp.Header.Get(traceHeader))
				}
			},
		},
		{
			name:     "untrusted peer gets a new ID",
			settings: settings{"TrustedIPs": []string{"10.0.0.0/8"}},
			incoming: "spoofed-id",
			header:   traceHeader,
			check: func(t *testing.T, resp *http.Response, requestID string) {
				if requestID == "spoofed-id" || len(requestID) != 36 || resp.Header.Get(traceHeader) != requestID {
					t.Fatalf("request ID %q response ID %q, want one new UUID", requestID, resp.Header.Get(traceHeader))
				}
			},
		},
		{
			name:     "addToResponse disabled",
			settings: settings{"AddToResponse": false},
			header:   traceHeader,
			check: func(t *testing.T, resp *http.Response, requestID string) {
				if len(requestID) != 36 || resp.Header.Get(traceHeader) != "" {
					t.Fatalf("request ID %q response ID %q, want a UUID upstream and none in the response", requestID, resp.Header.Get(traceHeader))
				}
			},
		},
		{
			name:     "custom header, prefix, suffix and ULID",
			settings: settings{"HeaderName": "X-Request-Id", "ValuePrefix": "edge-", "ValueSuffix": "-1", "UUIDGen": "L"},
			header:   "X-Request-Id",
			check: func(t *testing.T, resp *http.Response, requestID string) {
				if !regexp.MustCompile(`^edge-[0-7][0-9A-HJKMNP-TV-Z]{25}-1$`).MatchString(requestID) ||
					resp.Header.Get("X-Request-Id") != requestID || resp.Header.Get(traceHeader) != "" {
					t.Fatalf("request ID %q response ID %q", requestID, resp.Header.Get("X-Request-Id"))
				}
			},
		},
		{
			name:     "UUIDv7",
			settings: settings{"UUIDGen": "7"},
			header:   traceHeader,
			check: func(t *testing.T, resp *http.Response, requestID string) {
				if len(requestID) != 36 || requestID[14] != '7' || resp.Header.Get(traceHeader) != requestID {
					t.Fatalf("request ID %q response ID %q, want one UUIDv7", requestID, resp.Header.Get(traceHeader))
				}
			},
		},
	}
	forEachStack(t, func(t *testing.T, mode pluginMode, fe frontend) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				st := newStack(t, mode, fe, tt.settings, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("X-Seen-Request-Id", strings.Join(r.Header.Values(tt.header), ","))
					_, _ = io.WriteString(w, "ok")
				}))
				req, _ := http.NewRequest(http.MethodGet, st.baseURL, nil)
				if tt.incoming != "" {
					req.Header.Set(tt.header, tt.incoming)
				}
				resp, err := st.client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				_, _ = io.ReadAll(resp.Body)
				tt.check(t, resp, resp.Header.Get("X-Seen-Request-Id"))
			})
		}
	})
}
