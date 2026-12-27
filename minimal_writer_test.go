package traefik_add_trace_id_header_2

import "net/http"

// minimalWriter implements only http.ResponseWriter: no flushing, hijacking or push.
type minimalWriter struct {
	header http.Header
	status int
	body   []byte
}

func newMinimalWriter() *minimalWriter {
	return &minimalWriter{header: http.Header{}}
}

func (w *minimalWriter) Header() http.Header { return w.header }

func (w *minimalWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *minimalWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	w.body = append(w.body, p...)
	return len(p), nil
}
