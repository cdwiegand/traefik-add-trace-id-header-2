package integration

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quic-go/quic-go/http3"
)

const localPluginName = "traceid"

// traefikInstance is a real Traefik process with this plugin installed as a
// local plugin (loaded by Traefik's own Yaegi), in front of a live backend.
type traefikInstance struct {
	webURL    string // HTTP/1.1 and h2c
	secureURL string // HTTPS: HTTP/1.1, HTTP/2 and HTTP/3
	backend   *backendRegistry
	logs      *lockedBuffer
	cert      *testCertificate
}

// findTraefik returns the Traefik binary from TRAEFIK_BIN, the copy that
// scripts/fetch-traefik.sh downloads, or PATH.
func findTraefik() string {
	if bin := os.Getenv("TRAEFIK_BIN"); bin != "" {
		if abs, err := filepath.Abs(bin); err == nil && strings.ContainsRune(bin, os.PathSeparator) {
			return abs // Traefik runs from a temporary directory
		}
		return bin
	}
	if matches, _ := filepath.Glob(filepath.Join(".bin", "traefik-*", "traefik")); len(matches) > 0 {
		abs, err := filepath.Abs(matches[len(matches)-1])
		if err == nil {
			return abs
		}
	}
	if bin, err := exec.LookPath("traefik"); err == nil {
		return bin
	}
	return ""
}

// freePort returns a loopback port free for TCP and, when udp is set, also UDP
// (Traefik serves HTTP/3 on the same port number as HTTPS).
func freePort(t *testing.T, udp bool) int {
	t.Helper()
	for i := 0; i < 50; i++ {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := l.Addr().(*net.TCPAddr).Port
		if !udp {
			_ = l.Close()
			return port
		}
		pc, err := net.ListenPacket("udp", fmt.Sprintf("127.0.0.1:%d", port))
		_ = l.Close()
		if err == nil {
			_ = pc.Close()
			return port
		}
	}
	t.Fatal("no free port")
	return 0
}

// traefikRuntimes returns the Yaegi runtimes the binary can run plugins on:
// Traefik 3.8 added Yaegi v2 beside v1, chosen by experimental.defaultRuntimeVersion.
func traefikRuntimes(bin string) []string {
	out, _ := exec.Command(bin, "--help").CombinedOutput()
	if strings.Contains(strings.ToLower(string(out)), "defaultruntimeversion") {
		return []string{"v1", "v2"}
	}
	return []string{""} // only Yaegi v1, with no option to choose
}

func startTraefik(t *testing.T, bin, runtime string) *traefikInstance {
	t.Helper()
	pluginSrc := os.Getenv("TRACE_ID_PLUGIN_DIR") // lets a run test another checkout of the plugin
	if pluginSrc == "" {
		pluginSrc = ".."
	}

	dir := t.TempDir()
	pluginDir := filepath.Join(dir, "plugins-local", "src", filepath.FromSlash(pluginImport))
	if err := copyCheckout(pluginSrc, pluginDir); err != nil {
		t.Fatal(err)
	}

	cert := loadTestCertificate(t)
	certFile, keyFile := writeCertificateFiles(t, dir, cert)

	registry := newBackendRegistry()
	backend := httptest.NewServer(registry)
	t.Cleanup(backend.Close)

	webPort, securePort, pingPort := freePort(t, false), freePort(t, true), freePort(t, false)
	dynamic := filepath.Join(dir, "dynamic.yml")
	if err := os.WriteFile(dynamic, []byte(dynamicConfig(backend.URL, certFile, keyFile)), 0o644); err != nil {
		t.Fatal(err)
	}

	logs := &lockedBuffer{}
	args := []string{
		"--global.checkNewVersion=false",
		"--global.sendAnonymousUsage=false",
		"--log.level=DEBUG",
		fmt.Sprintf("--entryPoints.web.address=127.0.0.1:%d", webPort),
		fmt.Sprintf("--entryPoints.websecure.address=127.0.0.1:%d", securePort),
		"--entryPoints.websecure.http3=true",
		fmt.Sprintf("--entryPoints.ping.address=127.0.0.1:%d", pingPort),
		"--ping=true",
		"--ping.entryPoint=ping",
		"--providers.file.filename=" + dynamic,
		"--experimental.localPlugins." + localPluginName + ".moduleName=" + pluginImport,
	}
	if runtime != "" {
		args = append(args, "--experimental.defaultRuntimeVersion="+runtime)
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir // Traefik loads local plugins from ./plugins-local
	cmd.Stdout, cmd.Stderr = logs, logs
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting Traefik: %v", err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		select {
		case <-exited:
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
			<-exited
		}
		if t.Failed() {
			t.Logf("Traefik log:\n%s", logs.String())
		} else if testing.Verbose() {
			for _, line := range strings.Split(logs.String(), "\n") {
				if strings.Contains(strings.ToLower(line), "plugin") {
					t.Log(line)
				}
			}
		}
	})

	inst := &traefikInstance{
		webURL:    fmt.Sprintf("http://127.0.0.1:%d", webPort),
		secureURL: fmt.Sprintf("https://127.0.0.1:%d", securePort),
		backend:   registry,
		logs:      logs,
		cert:      cert,
	}
	inst.waitReady(t, exited)
	return inst
}

// waitReady waits until every router answers through the plugin, over both
// entry points, so the file provider and the plugin are loaded.
func (inst *traefikInstance) waitReady(t *testing.T, exited <-chan struct{}) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	clients := []traefikClient{inst.client(t, "http1"), inst.client(t, "http2-tls"), inst.client(t, "http3")}
	for time.Now().Before(deadline) {
		select {
		case <-exited:
			t.Fatalf("Traefik exited during startup:\n%s", inst.logs.String())
		default:
		}
		ready := true
		for _, c := range clients {
			// The ULID route is left out so its tests see its very first requests.
			for _, prefix := range []string{"/", "/trusted/", "/noresp/", "/v7/"} {
				resp, err := c.client.Get(c.baseURL + prefix + "ready")
				if err != nil {
					ready = false
					break
				}
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusOK || resp.Header.Get(seenHeader) == "" {
					ready = false
				}
			}
		}
		if ready {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("Traefik routes were not ready within 60s:\n%s", inst.logs.String())
}

// traefikClient is a client for one protocol against one entry point.
type traefikClient struct {
	name       string
	protoMajor int
	baseURL    string
	client     *http.Client
}

var traefikProtocols = []string{"http1", "h2c", "http2-tls", "http3"}

func (inst *traefikInstance) client(t *testing.T, name string) traefikClient {
	t.Helper()
	tlsConfig := &tls.Config{RootCAs: inst.cert.pool}
	switch name {
	case "http1":
		tr := &http.Transport{}
		t.Cleanup(tr.CloseIdleConnections)
		return traefikClient{name, 1, inst.webURL, &http.Client{Transport: tr}}
	case "h2c":
		var p http.Protocols
		p.SetUnencryptedHTTP2(true)
		tr := &http.Transport{Protocols: &p}
		t.Cleanup(tr.CloseIdleConnections)
		return traefikClient{name, 2, inst.webURL, &http.Client{Transport: tr}}
	case "http2-tls":
		tr := &http.Transport{TLSClientConfig: tlsConfig, ForceAttemptHTTP2: true}
		t.Cleanup(tr.CloseIdleConnections)
		return traefikClient{name, 2, inst.secureURL, &http.Client{Transport: tr}}
	case "http3":
		tr := &http3.Transport{TLSClientConfig: tlsConfig}
		t.Cleanup(func() { _ = tr.Close() })
		return traefikClient{name, 3, inst.secureURL, &http.Client{Transport: tr}}
	}
	t.Fatalf("unknown protocol %q", name)
	return traefikClient{}
}

// copyCheckout copies a plugin checkout the way a user mounts it or a plugin
// download provides it: every file, including the integration module, except
// hidden files (other than the .traefik.yml manifest) and downloaded binaries.
func copyCheckout(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		hidden := rel != "." && strings.HasPrefix(d.Name(), ".") && d.Name() != ".traefik.yml"
		if d.IsDir() {
			if hidden {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if hidden || !d.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), data, 0o644)
	})
}

func writeCertificateFiles(t *testing.T, dir string, cert *testCertificate) (string, string) {
	t.Helper()
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	keyDER, err := x509.MarshalPKCS8PrivateKey(cert.tls.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.tls.Certificate[0]})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(certFile, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	return certFile, keyFile
}

// dynamicConfig routes every path prefix, on both entry points, through a
// differently configured instance of the plugin to the backend.
func dynamicConfig(backendURL, certFile, keyFile string) string {
	middlewares := map[string]string{
		"trace-default": "addToResponse: true",
		"trace-ulid":    "addToResponse: true\n          uuidGen: \"L\"",
		"trace-trusted": "addToResponse: true\n          trustedIPs:\n            - \"127.0.0.1\"\n            - \"::1\"",
		"trace-noresp":  "addToResponse: false",
		"trace-v7":      "addToResponse: true\n          uuidGen: \"7\"",
	}
	routes := []struct{ name, rule, middleware string }{
		{"default", "PathPrefix(`/`)", "trace-default"},
		{"ulid", "PathPrefix(`/ulid/`)", "trace-ulid"},
		{"trusted", "PathPrefix(`/trusted/`)", "trace-trusted"},
		{"noresp", "PathPrefix(`/noresp/`)", "trace-noresp"},
		{"v7", "PathPrefix(`/v7/`)", "trace-v7"},
	}
	var b strings.Builder
	b.WriteString("http:\n  middlewares:\n")
	for name, cfg := range middlewares {
		fmt.Fprintf(&b, "    %s:\n      plugin:\n        %s:\n          %s\n", name, localPluginName, cfg)
	}
	b.WriteString("  routers:\n")
	for _, r := range routes {
		for _, ep := range []string{"web", "websecure"} {
			fmt.Fprintf(&b, "    %s-%s:\n      rule: %q\n      entryPoints: [%s]\n      middlewares: [%s]\n      service: backend\n",
				r.name, ep, r.rule, ep, r.middleware)
			if ep == "websecure" {
				b.WriteString("      tls: {}\n")
			}
		}
	}
	fmt.Fprintf(&b, "  services:\n    backend:\n      loadBalancer:\n        servers:\n          - url: %q\n", backendURL)
	fmt.Fprintf(&b, "tls:\n  stores:\n    default:\n      defaultCertificate:\n        certFile: %q\n        keyFile: %q\n", certFile, keyFile)
	return b.String()
}
