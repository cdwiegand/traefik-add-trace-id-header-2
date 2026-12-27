package integration

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestYaegiHidesWriterMethods records which optional ResponseWriter methods a
// compiled handler (like Traefik's proxy) can see on the plugin's writer. The
// plugin's self-flushing exists because Flush is hidden under Yaegi; if a
// Yaegi upgrade changes this, revisit traceResponseWriter.
func TestYaegiHidesWriterMethods(t *testing.T) {
	want := map[string]map[string]bool{
		"compiled": {"Flusher": true, "Hijacker": true, "Unwrap": true},
		"yaegi":    {"Flusher": false, "Hijacker": true, "Unwrap": false},
	}
	for _, mode := range pluginModes {
		t.Run(mode.name, func(t *testing.T) {
			got := map[string]bool{}
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, got["Flusher"] = w.(http.Flusher)
				_, got["Hijacker"] = w.(http.Hijacker)
				_, got["Unwrap"] = w.(interface{ Unwrap() http.ResponseWriter })
			})
			handler := mode.build(t, nil, next)
			server := httptest.NewServer(handler)
			defer server.Close()
			resp, err := server.Client().Get(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			for name, visible := range want[mode.name] {
				if got[name] != visible {
					t.Errorf("%s visible = %v, want %v", name, got[name], visible)
				}
			}
		})
	}
}
