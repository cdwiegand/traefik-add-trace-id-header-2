package integration

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// upgradeBackend accepts an HTTP/1.1 Upgrade and then echoes raw bytes, which
// is all the proxy sees of a WebSocket after the handshake.
func upgradeBackend(w http.ResponseWriter, r *http.Request) {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		http.Error(w, "upgrade required", http.StatusUpgradeRequired)
		return
	}
	conn, brw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	_, _ = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=\r\n" + seenHeader + ": " + r.Header.Get(traceHeader) + "\r\n\r\n")
	_ = brw.Flush()
	_, _ = io.Copy(conn, brw)
}

// WebSockets are HTTP/1.1 upgrades: the proxy must hijack the client
// connection through the plugin's writer, which under Yaegi only works because
// Yaegi keeps Hijack visible on ResponseWriter wrappers.
func TestWebSocketUpgrade(t *testing.T) {
	for _, mode := range pluginModes {
		t.Run(mode.name, func(t *testing.T) {
			st := newStack(t, mode, frontends[0], nil, http.HandlerFunc(upgradeBackend))
			conn, err := net.DialTimeout("tcp", strings.TrimPrefix(st.baseURL, "http://"), streamWait)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(streamWait))
			req, _ := http.NewRequest(http.MethodGet, st.baseURL+"/ws", nil)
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
				body, _ := io.ReadAll(resp.Body)
				t.Fatalf("status %d (%q), want 101", resp.StatusCode, body)
			}
			mustMatchTraceID(t, resp)
			for _, msg := range []string{"ping", "second frame"} {
				if _, err := io.WriteString(conn, msg); err != nil {
					t.Fatal(err)
				}
				buf := make([]byte, len(msg))
				if _, err := io.ReadFull(br, buf); err != nil || string(buf) != msg {
					t.Fatalf("echo %q (%v), want %q", buf, err, msg)
				}
			}
		})
	}
}
