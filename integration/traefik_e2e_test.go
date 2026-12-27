package integration

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestTraefikEndToEnd sends real requests through a real Traefik process
// running this plugin, to a live backend, over HTTP/1.1, h2c, HTTP/2 and HTTP/3.
func TestTraefikEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a Traefik process")
	}
	bin := findTraefik()
	if bin == "" {
		t.Skip("no Traefik binary: run integration/scripts/fetch-traefik.sh or set TRAEFIK_BIN")
	}
	for _, runtime := range traefikRuntimes(bin) {
		name := "yaegi-" + runtime
		if runtime == "" {
			name = "yaegi-v1"
		}
		t.Run(name, func(t *testing.T) { runTraefikEndToEnd(t, startTraefik(t, bin, runtime)) })
	}
}

func runTraefikEndToEnd(t *testing.T, inst *traefikInstance) {
	payload := randomBytes(t, 4<<20)
	payloadHash := sha256Hex(payload)
	counter := 0
	uniquePath := func(prefix string) string {
		counter++
		return fmt.Sprintf("%s/case-%d", prefix, counter)
	}

	for _, proto := range traefikProtocols {
		t.Run(proto, func(t *testing.T) {
			c := inst.client(t, proto)

			t.Run("basic request", func(t *testing.T) {
				resp, body := e2eGet(t, c, "/hello", nil)
				if resp.ProtoMajor != c.protoMajor {
					t.Fatalf("protocol %s, want HTTP/%d", resp.Proto, c.protoMajor)
				}
				id := mustMatchTraceID(t, resp)
				if body != "ok" || len(id) != 36 {
					t.Fatalf("body %q, trace ID %q", body, id)
				}
			})

			t.Run("spoofed incoming ID is replaced", func(t *testing.T) {
				resp, _ := e2eGet(t, c, "/spoof", http.Header{traceHeader: {"spoofed"}})
				if id := mustMatchTraceID(t, resp); id == "spoofed" {
					t.Fatal("untrusted incoming trace ID was kept")
				}
			})

			t.Run("trusted peer keeps incoming ID", func(t *testing.T) {
				resp, _ := e2eGet(t, c, "/trusted/x", http.Header{traceHeader: {"upstream-id"}})
				if id := mustMatchTraceID(t, resp); id != "upstream-id" {
					t.Fatalf("trace ID %q, want the trusted incoming upstream-id", id)
				}
			})

			t.Run("ULID", func(t *testing.T) {
				// Back-to-back requests share milliseconds, so IDs only differ by
				// their 80 random bits: those must be present and unique.
				seen := map[string]bool{}
				for i := 0; i < 50; i++ {
					resp, _ := e2eGet(t, c, "/ulid/x", nil)
					if resp.StatusCode != http.StatusOK {
						t.Fatalf("ULID request %d: status %d", i, resp.StatusCode)
					}
					id := mustMatchTraceID(t, resp)
					if !regexp.MustCompile(`^[0-7][0-9A-HJKMNP-TV-Z]{25}$`).MatchString(id) {
						t.Fatalf("trace ID %q is not a ULID", id)
					}
					if id[10:] == strings.Repeat("0", 16) {
						t.Fatalf("ULID %q has no random part", id)
					}
					if seen[id] {
						t.Fatalf("ULID %q was given to two requests", id)
					}
					seen[id] = true
				}
			})

			t.Run("UUIDv7", func(t *testing.T) {
				// Sequential requests must get strictly increasing UUIDv7 IDs.
				prev := ""
				for i := 0; i < 50; i++ {
					resp, _ := e2eGet(t, c, "/v7/x", nil)
					id := mustMatchTraceID(t, resp)
					if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(id) {
						t.Fatalf("trace ID %q is not a UUIDv7", id)
					}
					if id <= prev {
						t.Fatalf("UUIDv7 %q does not sort after the previous %q", id, prev)
					}
					prev = id
				}
			})

			t.Run("addToResponse disabled", func(t *testing.T) {
				resp, _ := e2eGet(t, c, "/noresp/x", nil)
				if resp.Header.Get(traceHeader) != "" || len(resp.Header.Get(seenHeader)) != 36 {
					t.Fatalf("response ID %q, backend saw %q", resp.Header.Get(traceHeader), resp.Header.Get(seenHeader))
				}
			})

			t.Run("backend trace header is overridden", func(t *testing.T) {
				path := uniquePath("")
				inst.backend.handle(path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set(traceHeader, "backend-id")
					_, _ = io.WriteString(w, "x")
				}))
				resp, _ := e2eGet(t, c, path, nil)
				mustMatchTraceID(t, resp)
			})

			streams := []struct {
				name   string
				header http.Header
				pieces []string
			}{
				{"server-sent events", http.Header{"Content-Type": {"text/event-stream"}}, []string{"data: one\n\n", "data: two\n\n", "data: three\n\n"}},
				{"chunked without length", http.Header{"Content-Type": {"application/x-ndjson"}}, []string{"{\"n\":1}\n", "{\"n\":2}\n"}},
				{"slow fixed length", http.Header{"Content-Length": {strconv.Itoa(len("first|second"))}}, []string{"first|", "second"}},
			}
			for _, s := range streams {
				t.Run(s.name, func(t *testing.T) {
					path := uniquePath("")
					backend := newStepBackend(s.header, s.pieces...)
					inst.backend.handle(path, backend)
					t.Cleanup(func() { close(backend.release) })
					resp := doWithin(t, func() (any, error) { return c.client.Get(c.baseURL + path) }).(*http.Response)
					defer resp.Body.Close()
					mustMatchTraceID(t, resp)
					for i, piece := range s.pieces {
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

			t.Run("trailers", func(t *testing.T) {
				path := uniquePath("")
				inst.backend.handle(path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Trailer", "X-Checksum")
					_, _ = io.WriteString(w, "body")
					w.Header().Set("X-Checksum", "abc123")
				}))
				resp, body := e2eGet(t, c, path, nil)
				mustMatchTraceID(t, resp)
				if body != "body" || resp.Trailer.Get("X-Checksum") != "abc123" {
					t.Fatalf("body %q trailers %v", body, resp.Trailer)
				}
			})

			t.Run("large download", func(t *testing.T) {
				path := uniquePath("")
				inst.backend.handle(path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
					_, _ = w.Write(payload)
				}))
				resp, body := e2eGet(t, c, path, nil)
				mustMatchTraceID(t, resp)
				if sha256Hex([]byte(body)) != payloadHash {
					t.Fatalf("downloaded %d bytes that do not match the payload", len(body))
				}
			})

			t.Run("large upload", func(t *testing.T) {
				path := uniquePath("")
				inst.backend.handle(path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					h := sha256.New()
					_, _ = io.Copy(h, r.Body)
					_, _ = io.WriteString(w, hex.EncodeToString(h.Sum(nil)))
				}))
				resp, err := c.client.Post(c.baseURL+path, "application/octet-stream", strings.NewReader(string(payload)))
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				got, _ := io.ReadAll(resp.Body)
				mustMatchTraceID(t, resp)
				if string(got) != payloadHash {
					t.Fatal("backend received a different upload")
				}
			})

			t.Run("concurrent requests", func(t *testing.T) {
				const n = 32
				var wg sync.WaitGroup
				var mu sync.Mutex
				seen := map[string]bool{}
				for i := 0; i < n; i++ {
					wg.Add(1)
					go func() {
						defer wg.Done()
						resp, err := c.client.Get(c.baseURL + "/concurrent")
						if err != nil {
							t.Error(err)
							return
						}
						_, _ = io.Copy(io.Discard, resp.Body)
						_ = resp.Body.Close()
						id := resp.Header.Get(traceHeader)
						mu.Lock()
						defer mu.Unlock()
						if id == "" || id != resp.Header.Get(seenHeader) || seen[id] {
							t.Errorf("trace ID %q (backend saw %q, duplicate %v)", id, resp.Header.Get(seenHeader), seen[id])
						}
						seen[id] = true
					}()
				}
				wg.Wait()
			})

			if proto == "http1" {
				t.Run("websocket upgrade", func(t *testing.T) {
					inst.backend.handle("/ws", http.HandlerFunc(upgradeBackend))
					e2eWebSocket(t, strings.TrimPrefix(c.baseURL, "http://"))
				})
			}
		})
	}
}

func e2eGet(t *testing.T, c traefikClient, path string, header http.Header) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := c.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(body)
}

func e2eWebSocket(t *testing.T, addr string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, streamWait)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(streamWait))
	req, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/ws", nil)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	req.Header.Set("Sec-WebSocket-Version", "13")
	if err := req.Write(conn); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status %d, want 101", resp.StatusCode)
	}
	mustMatchTraceID(t, resp)
	if _, err := io.WriteString(conn, "ping"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(br, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("echo %q (%v), want ping", buf, err)
	}
}
