package telemt

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeCert(t *testing.T, dir string, serial int64) (certFile, keyFile string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: "proxy.example.com"},
		DNSNames: []string{"proxy.example.com"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalECPrivateKey(key)
	certFile, keyFile = filepath.Join(dir, "fullchain.pem"), filepath.Join(dir, "privkey.pem")
	_ = os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	_ = os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600)
	future := time.Now().Add(time.Duration(serial) * time.Second)
	_ = os.Chtimes(certFile, future, future)
	return certFile, keyFile
}

func startFront(t *testing.T, backend http.Handler) (*Frontend, string) {
	t.Helper()
	srv := httptest.NewServer(backend)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	certFile, keyFile := writeCert(t, t.TempDir(), 1)
	f, err := NewFrontend("127.0.0.1:0", certFile, keyFile, u)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Stop)
	return f, f.Addr()
}

func dialTLS(t *testing.T, addr string) *tls.Conn {
	t.Helper()
	conn, err := tls.Dial("tcp", addr, &tls.Config{ServerName: "proxy.example.com", InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

// telemt trusts exactly one X-Forwarded-For hop from the frontend; a client-supplied one must not survive.
func TestFrontendForwardsCanonicalHeaders(t *testing.T) {
	seen := make(chan *http.Request, 1)
	_, addr := startFront(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen <- r; w.WriteHeader(http.StatusNoContent) }))
	conn := dialTLS(t, addr)
	defer conn.Close()
	_, _ = io.WriteString(conn, "GET /api/v1/session HTTP/1.1\r\nHost: PROXY.example.com:443\r\nX-Forwarded-For: 6.6.6.6\r\nConnection: close\r\n\r\n")
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("response = %v, %v; want 204", resp, err)
	}
	r := <-seen
	if r.Host != "proxy.example.com" {
		t.Errorf("backend Host = %q, want proxy.example.com", r.Host)
	}
	if xff := r.Header.Values("X-Forwarded-For"); len(xff) != 1 || xff[0] != "127.0.0.1" {
		t.Errorf("backend X-Forwarded-For = %v, want exactly [127.0.0.1]", xff)
	}
}

func TestFrontendPassesWebSocketUpgrade(t *testing.T) {
	_, addr := startFront(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "websocket" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		conn, buf, _ := w.(http.Hijacker).Hijack()
		defer conn.Close()
		_, _ = buf.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		_ = buf.Flush()
		line := make([]byte, 4)
		if _, err := io.ReadFull(buf, line); err == nil {
			_, _ = conn.Write(line)
		}
	}))
	conn := dialTLS(t, addr)
	defer conn.Close()
	_, _ = io.WriteString(conn, "GET /api/v1/ws HTTP/1.1\r\nHost: proxy.example.com\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n")
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade response = %v, %v; want 101", resp, err)
	}
	_, _ = io.WriteString(conn, "ping")
	echo := make([]byte, 4)
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.ReadFull(br, echo); err != nil || string(echo) != "ping" {
		t.Fatalf("echo = %q, %v; want ping through the upgraded connection", echo, err)
	}
}

// acme.sh renews the files in place; the next handshake must present the new certificate.
func TestFrontendReloadsCertificate(t *testing.T) {
	f, addr := startFront(t, http.NotFoundHandler())
	serial := func() int64 {
		c := dialTLS(t, addr)
		defer c.Close()
		return c.ConnectionState().PeerCertificates[0].SerialNumber.Int64()
	}
	if got := serial(); got != 1 {
		t.Fatalf("first serial = %d, want 1", got)
	}
	writeCert(t, filepath.Dir(f.certFile), 2)
	if got := serial(); got != 2 {
		t.Fatalf("serial after renewal = %d, want 2", got)
	}
}

func TestWebManagerReportsBusyPort(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	certFile, keyFile := writeCert(t, t.TempDir(), 1)
	var procs []*fakeProc
	m := newWebEngine(t.TempDir(), func(string, string) (sidecar, error) {
		p := &fakeProc{running: true}
		procs = append(procs, p)
		return p, nil
	}, func(int, string) apiClient { return &fakeAPIClient{} })
	err = m.Apply(WebInput{
		Hostname: "proxy.example.com", PublicIP: "203.0.113.5", DecoyUpstream: "http://127.0.0.1:41000",
		Profiles: []WebProfile{{Name: "default", Secret: key1}},
	},
		FrontendConfig{Addr: busy.Addr().String(), CertFile: certFile, KeyFile: keyFile})
	if err == nil {
		t.Fatal("Apply succeeded on a busy port")
	}
	st := m.Status()
	if !st.Port443Busy || st.Running || !strings.Contains(st.Error, busy.Addr().String()) {
		t.Fatalf("status = %+v, want Port443Busy, not running, error naming the address", st)
	}
	if len(procs) != 1 || procs[0].running {
		t.Fatal("the telemt WEB process was left running behind a frontend that could not bind")
	}
}

// telemt refuses a WEB vhost without profiles, so the first switch (no profiles yet) must not launch it.
func TestWebManagerWaitsForAProfile(t *testing.T) {
	certFile, keyFile := writeCert(t, t.TempDir(), 1)
	var procs []*fakeProc
	m := newWebEngine(t.TempDir(), func(string, string) (sidecar, error) {
		p := &fakeProc{running: true}
		procs = append(procs, p)
		return p, nil
	}, func(int, string) apiClient { return &fakeAPIClient{} })
	in := WebInput{Hostname: "proxy.example.com", PublicIP: "203.0.113.5", DecoyUpstream: "http://127.0.0.1:41000"}
	fc := FrontendConfig{Addr: "127.0.0.1:0", CertFile: certFile, KeyFile: keyFile}
	if err := m.Apply(in, fc); err != nil {
		t.Fatalf("Apply with no profiles = %v, want nil", err)
	}
	if st := m.Status(); len(procs) != 0 || st.Running || !st.NoProfiles || st.Error != "" {
		t.Fatalf("launched %d, status %+v; want nothing launched and NoProfiles", len(procs), st)
	}
	in.Profiles = []WebProfile{{Name: "default", Secret: key1}}
	if err := m.Apply(in, fc); err != nil {
		t.Fatal(err)
	}
	defer m.Stop()
	if st := m.Status(); len(procs) != 1 || !st.Running || st.NoProfiles {
		t.Fatalf("after adding a profile: launched %d, status %+v; want it running", len(procs), st)
	}
}
