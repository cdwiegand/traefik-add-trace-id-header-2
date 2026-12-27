package integration

import (
	"io"
	"net/http"
	"testing"
)

func TestSmoke(t *testing.T) {
	forEachStack(t, func(t *testing.T, mode pluginMode, fe frontend) {
		st := newStack(t, mode, fe, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "hello")
		}))
		resp, err := st.client.Get(st.baseURL)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		mustProto(t, resp, fe)
		mustMatchTraceID(t, resp)
		if string(body) != "hello" {
			t.Fatalf("body %q", body)
		}
	})
}
