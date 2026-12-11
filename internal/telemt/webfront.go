package telemt

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/logger"
)

// Frontend terminates TLS on :443 for the web-proxy host and hands every request to telemt's WEB listener.
type Frontend struct {
	certFile, keyFile string
	backend           *url.URL
	addr              string

	mu       sync.Mutex
	cert     *tls.Certificate
	certMod  time.Time
	listener net.Listener
	server   *http.Server
}

func NewFrontend(addr, certFile, keyFile string, backend *url.URL) (*Frontend, error) {
	f := &Frontend{certFile: certFile, keyFile: keyFile, backend: backend, addr: addr}
	if _, err := f.certificate(nil); err != nil {
		return nil, err
	}
	return f, nil
}

// certificate reloads the key pair whenever the certificate file changes, so renewals need no restart.
func (f *Frontend) certificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	info, err := os.Stat(f.certFile)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cert != nil && info.ModTime().Equal(f.certMod) {
		return f.cert, nil
	}
	pair, err := tls.LoadX509KeyPair(f.certFile, f.keyFile)
	if err != nil {
		if f.cert != nil {
			return f.cert, nil
		}
		return nil, err
	}
	f.cert, f.certMod = &pair, info.ModTime()
	return f.cert, nil
}

func canonicalHost(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

func (f *Frontend) proxy() *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(f.backend)
			r.Out.Host = canonicalHost(r.In.Host)
			r.Out.Header.Del("X-Forwarded-For")
			if ip, _, err := net.SplitHostPort(r.In.RemoteAddr); err == nil {
				r.Out.Header.Set("X-Forwarded-For", ip)
			}
		},
		FlushInterval: -1,
	}
}

func (f *Frontend) Start() error {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", f.addr)
	if err != nil {
		return err
	}
	tlsCfg := &tls.Config{GetCertificate: f.certificate, MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}}
	srv := &http.Server{Handler: f.proxy(), ReadHeaderTimeout: 15 * time.Second, TLSConfig: tlsCfg}
	f.mu.Lock()
	f.listener, f.server = ln, srv
	f.mu.Unlock()
	go func() {
		if err := srv.Serve(tls.NewListener(ln, tlsCfg)); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Warningf("telemt web frontend stopped: %v", err)
		}
	}()
	return nil
}

func (f *Frontend) Addr() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listener != nil {
		return f.listener.Addr().String()
	}
	return f.addr
}

func (f *Frontend) Stop() {
	f.mu.Lock()
	srv := f.server
	f.server, f.listener = nil, nil
	f.mu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}
