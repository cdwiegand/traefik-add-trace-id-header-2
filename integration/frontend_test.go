package integration

import (
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/quic-go/quic-go/http3"
)

// frontend serves a handler the way one of Traefik's entry points would,
// over a single protocol, and returns a client that speaks that protocol.
type frontend struct {
	name       string
	protoMajor int
	start      func(t *testing.T, h http.Handler) (baseURL string, client *http.Client)
}

var frontends = []frontend{
	{name: "http1", protoMajor: 1, start: startHTTP1},
	{name: "http2-tls", protoMajor: 2, start: startHTTP2TLS},
	{name: "h2c", protoMajor: 2, start: startH2C},
	{name: "http3", protoMajor: 3, start: startHTTP3},
}

func startHTTP1(t *testing.T, h http.Handler) (string, *http.Client) {
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s.URL, s.Client()
}

func startHTTP2TLS(t *testing.T, h http.Handler) (string, *http.Client) {
	s := httptest.NewUnstartedServer(h)
	s.EnableHTTP2 = true
	s.StartTLS()
	t.Cleanup(s.Close)
	return s.URL, s.Client()
}

func startH2C(t *testing.T, h http.Handler) (string, *http.Client) {
	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)
	s := httptest.NewUnstartedServer(h)
	s.Config.Protocols = &protocols
	s.Start()
	t.Cleanup(s.Close)
	transport := &http.Transport{Protocols: &protocols}
	t.Cleanup(transport.CloseIdleConnections)
	return s.URL, &http.Client{Transport: transport}
}

func startHTTP3(t *testing.T, h http.Handler) (string, *http.Client) {
	cert := loadTestCertificate(t)
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http3.Server{
		Handler:   h,
		TLSConfig: http3.ConfigureTLSConfig(&tls.Config{Certificates: []tls.Certificate{cert.tls}}),
	}
	go func() { _ = server.Serve(conn) }()
	t.Cleanup(func() {
		_ = server.Close()
		_ = conn.Close()
	})
	transport := &http3.Transport{TLSClientConfig: &tls.Config{RootCAs: cert.pool}}
	t.Cleanup(func() { _ = transport.Close() })
	return "https://" + conn.LocalAddr().String(), &http.Client{Transport: transport}
}
