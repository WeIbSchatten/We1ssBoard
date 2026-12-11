package tgwebproxy

import (
	"context"
	"fmt"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/web/network"
)

// decoyServer serves the public site on loopback for telemt's http_upstream decoy, without telemt's fixed CSP.
type decoyServer struct {
	ln  net.Listener
	srv *http.Server
}

func startDecoyServer() (*decoyServer, error) {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	srv := &http.Server{Handler: http.HandlerFunc(serveDecoyFile), ReadHeaderTimeout: 10 * time.Second}
	go network.ServeHTTP(srv, ln, "tg web proxy decoy")
	return &decoyServer{ln: ln, srv: srv}, nil
}

func (d *decoyServer) URL() string { return fmt.Sprintf("http://%s", d.ln.Addr().String()) }

func (d *decoyServer) Stop() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = d.srv.Shutdown(ctx)
}

func serveDecoyFile(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	ext := strings.ToLower(filepath.Ext(name))
	if strings.Contains(r.URL.Path, "..") || !allowedPublicSiteExt[ext] {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(filepath.Join(publicSiteDir, filepath.FromSlash(name)))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	if ct := mime.TypeByExtension(ext); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	http.ServeContent(w, r, name, info.ModTime(), f)
}
