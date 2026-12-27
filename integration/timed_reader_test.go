package integration

import (
	"io"
	"testing"
	"time"
)

// streamWait bounds how long a streamed piece may take to reach the client.
// It is far above Traefik's flush interval, so only a stalled stream exceeds it.
const streamWait = 3 * time.Second

// readWithin reads exactly len(want) bytes and fails if they do not arrive
// within streamWait or differ from want.
func readWithin(t *testing.T, r io.Reader, want string) {
	t.Helper()
	type result struct {
		got string
		err error
	}
	done := make(chan result, 1)
	go func() {
		buf := make([]byte, len(want))
		n, err := io.ReadFull(r, buf)
		done <- result{string(buf[:n]), err}
	}()
	select {
	case res := <-done:
		if res.err != nil || res.got != want {
			t.Fatalf("read %q (%v), want %q", res.got, res.err, want)
		}
	case <-time.After(streamWait):
		t.Fatalf("%q did not arrive within %v while the stream was open", want, streamWait)
	}
}

// doWithin sends a request and fails if the response headers do not arrive
// within streamWait.
func doWithin(t *testing.T, do func() (any, error)) any {
	t.Helper()
	type result struct {
		v   any
		err error
	}
	done := make(chan result, 1)
	go func() {
		v, err := do()
		done <- result{v, err}
	}()
	select {
	case res := <-done:
		if res.err != nil {
			t.Fatal(res.err)
		}
		return res.v
	case <-time.After(streamWait):
		t.Fatalf("response headers did not arrive within %v while the stream was open", streamWait)
		return nil
	}
}
