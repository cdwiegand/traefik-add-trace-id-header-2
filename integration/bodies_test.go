package integration

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"strconv"
	"testing"
)

const largeBodySize = 8 << 20

func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestLargeBodies(t *testing.T) {
	payload := randomBytes(t, largeBodySize)
	tests := []struct {
		name    string
		backend http.HandlerFunc
		length  int64
	}{
		{
			name: "fixed length download",
			backend: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
				_, _ = w.Write(payload)
			},
			length: largeBodySize,
		},
		{
			name: "streamed download without length",
			backend: func(w http.ResponseWriter, r *http.Request) {
				for off := 0; off < len(payload); off += 1000 {
					_, _ = w.Write(payload[off:min(off+1000, len(payload))])
				}
			},
			length: -1,
		},
	}
	forEachStack(t, func(t *testing.T, mode pluginMode, fe frontend) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				st := newStack(t, mode, fe, nil, tt.backend)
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
				if resp.ContentLength != tt.length {
					t.Fatalf("content length %d, want %d", resp.ContentLength, tt.length)
				}
				if sha256Hex(body) != sha256Hex(payload) {
					t.Fatalf("body of %d bytes does not match the %d byte payload", len(body), len(payload))
				}
			})
		}

		t.Run("upload", func(t *testing.T) {
			st := newStack(t, mode, fe, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				_, _ = io.WriteString(w, sha256Hex(body))
			}))
			resp, err := st.client.Post(st.baseURL, "application/octet-stream", bytes.NewReader(payload))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			got, _ := io.ReadAll(resp.Body)
			mustMatchTraceID(t, resp)
			if string(got) != sha256Hex(payload) {
				t.Fatalf("backend received a body with hash %s, want %s", got, sha256Hex(payload))
			}
		})
	})
}
