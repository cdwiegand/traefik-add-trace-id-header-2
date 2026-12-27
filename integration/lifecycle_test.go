package integration

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"
)

// A client hanging up must cancel the backend request through the plugin.
func TestClientDisconnectCancelsBackend(t *testing.T) {
	forEachStack(t, func(t *testing.T, mode pluginMode, fe frontend) {
		canceled := make(chan struct{})
		st := newStack(t, mode, fe, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: hello\n\n")
			_ = http.NewResponseController(w).Flush()
			select {
			case <-r.Context().Done():
				close(canceled)
			case <-time.After(10 * time.Second):
			}
		}))
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, st.baseURL, nil)
		resp := doWithin(t, func() (any, error) { return st.client.Do(req) }).(*http.Response)
		readWithin(t, resp.Body, "data: hello\n\n")
		cancel()
		_ = resp.Body.Close()
		select {
		case <-canceled:
		case <-time.After(streamWait):
			t.Fatal("backend request was not canceled after the client disconnected")
		}
	})
}

// A backend dying mid-body makes the proxy abort the response with
// http.ErrAbortHandler; that must reach the client as an error without
// breaking the server for later requests.
func TestBackendAbortMidBody(t *testing.T) {
	forEachStack(t, func(t *testing.T, mode pluginMode, fe frontend) {
		st := newStack(t, mode, fe, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/ok" {
				_, _ = io.WriteString(w, "fine")
				return
			}
			w.Header().Set("Content-Length", "1000")
			_, _ = io.WriteString(w, "partial")
			_ = http.NewResponseController(w).Flush()
			panic(http.ErrAbortHandler)
		}))
		resp, err := st.client.Get(st.baseURL + "/abort")
		if err == nil {
			body, readErr := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if readErr == nil {
				t.Fatalf("aborted response read cleanly as %d bytes", len(body))
			}
		}
		resp, err = st.client.Get(st.baseURL + "/ok")
		if err != nil {
			t.Fatalf("request after an aborted response failed: %v", err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		mustMatchTraceID(t, resp)
		if string(body) != "fine" {
			t.Fatalf("body %q", body)
		}
	})
}

// Concurrent requests (multiplexed on one connection for HTTP/2 and HTTP/3)
// must each get their own ID, consistent between request and response.
func TestConcurrentRequests(t *testing.T) {
	forEachStack(t, func(t *testing.T, mode pluginMode, fe frontend) {
		st := newStack(t, mode, fe, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(5 * time.Millisecond)
			_, _ = io.WriteString(w, r.URL.Path)
		}))
		const n = 64
		var wg sync.WaitGroup
		ids := make(chan string, n)
		errs := make(chan error, n)
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				path := fmt.Sprintf("/req-%d", i)
				resp, err := st.client.Get(st.baseURL + path)
				if err != nil {
					errs <- err
					return
				}
				defer resp.Body.Close()
				body, _ := io.ReadAll(resp.Body)
				id, seen := resp.Header.Get(traceHeader), resp.Header.Get(seenHeader)
				if string(body) != path || id == "" || id != seen || len(resp.Header.Values(traceHeader)) != 1 {
					errs <- fmt.Errorf("%s: body %q, response ID %q, request ID %q", path, body, id, seen)
					return
				}
				ids <- id
			}(i)
		}
		wg.Wait()
		close(ids)
		close(errs)
		for err := range errs {
			t.Error(err)
		}
		unique := map[string]bool{}
		for id := range ids {
			if unique[id] {
				t.Errorf("trace ID %q was given to two requests", id)
			}
			unique[id] = true
		}
	})
}
