package integration

import (
	"net/http"
	"strconv"
	"testing"
	"time"
)

// stepBackend writes pieces one at a time: the first right away, each next one
// when the test signals on step, and holds the response open until release.
type stepBackend struct {
	header  http.Header
	pieces  []string
	step    chan struct{}
	release chan struct{}
}

func newStepBackend(header http.Header, pieces ...string) *stepBackend {
	return &stepBackend{header: header, pieces: pieces, step: make(chan struct{}), release: make(chan struct{})}
}

func (b *stepBackend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	for k, v := range b.header {
		w.Header()[k] = v
	}
	rc := http.NewResponseController(w)
	for i, piece := range b.pieces {
		if i > 0 {
			select {
			case <-b.step:
			case <-b.release:
				return
			case <-r.Context().Done():
				return
			}
		}
		_, _ = w.Write([]byte(piece))
		_ = rc.Flush()
	}
	select {
	case <-b.release:
	case <-r.Context().Done():
	}
}

func TestStreamingResponses(t *testing.T) {
	tests := []struct {
		name   string
		header http.Header
		pieces []string
	}{
		{
			name:   "server-sent events",
			header: http.Header{"Content-Type": {"text/event-stream"}, "Cache-Control": {"no-cache"}},
			pieces: []string{"data: first\n\n", "event: update\ndata: second\n\n", "data: third\n\n"},
		},
		{
			name:   "chunked without length",
			header: http.Header{"Content-Type": {"application/x-ndjson"}},
			pieces: []string{`{"n":1}` + "\n", `{"n":2}` + "\n", `{"n":3}` + "\n"},
		},
		{
			// Traefik's proxy flushes fixed-length bodies every flushInterval, so a
			// slowly produced body still reaches the client piece by piece.
			name:   "slow fixed length",
			header: http.Header{"Content-Length": {strconv.Itoa(len("part one|part two|part three"))}},
			pieces: []string{"part one|", "part two|", "part three"},
		},
	}
	forEachStack(t, func(t *testing.T, mode pluginMode, fe frontend) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				backend := newStepBackend(tt.header, tt.pieces...)
				st := newStack(t, mode, fe, nil, backend)
				t.Cleanup(func() { close(backend.release) }) // Runs before the servers close.

				resp := doWithin(t, func() (any, error) { return st.client.Get(st.baseURL) }).(*http.Response)
				defer resp.Body.Close()
				mustProto(t, resp, fe)
				mustMatchTraceID(t, resp)
				for i, piece := range tt.pieces {
					if i > 0 {
						select {
						case backend.step <- struct{}{}:
						case <-time.After(streamWait):
							t.Fatal("backend stopped waiting for the next step")
						}
					}
					readWithin(t, resp.Body, piece)
				}
			})
		}
	})
}
