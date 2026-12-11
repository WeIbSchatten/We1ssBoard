package telemt

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/logger"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/mtproto"
)

// FrontendConfig is where the panel accepts web-proxy TLS and with which certificate.
type FrontendConfig struct {
	Addr     string
	CertFile string
	KeyFile  string
}

// WebStatus is what the TG Web Proxy page shows in telemt mode.
type WebStatus struct {
	Running     bool   `json:"running" example:"true"`
	Error       string `json:"error" example:""`
	Hostname    string `json:"hostname" example:"proxy.example.com"`
	Port443Busy bool   `json:"port443Busy" example:"false"`
	NoProfiles  bool   `json:"noProfiles" example:"false"`
	LastLog     string `json:"lastLog" example:""`
}

// WebEngine runs the single telemt WEB process and the TLS frontend in front of it.
type WebEngine struct {
	mu     sync.Mutex
	dir    string
	launch launcher
	proc   sidecar
	front  *Frontend
	status WebStatus
}

var (
	webOnce   sync.Once
	webEngine *WebEngine
)

// WebManager returns the process-wide telemt TG Web Proxy engine.
func WebManager() *WebEngine {
	webOnce.Do(func() { webEngine = newWebEngine(StateDir, startSidecar) })
	return webEngine
}

func newWebEngine(dir string, launch launcher) *WebEngine {
	return &WebEngine{dir: dir, launch: launch}
}

func isAddrInUse(err error) bool {
	msg := strings.ToLower(err.Error())
	return errors.Is(err, syscall.EADDRINUSE) || strings.Contains(msg, "address already in use") ||
		strings.Contains(msg, "only one usage of each socket address")
}

// Apply (re)starts the WEB process and frontend; with no profiles it leaves both down, as telemt would refuse.
func (w *WebEngine) Apply(in WebInput, fc FrontendConfig) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stopLocked()
	w.status = WebStatus{Hostname: in.Hostname}
	if len(in.Profiles) == 0 {
		w.status.NoProfiles = true
		return nil
	}
	err := w.startLocked(in, fc)
	if err != nil {
		w.stopLocked()
		w.status.Error = err.Error()
		w.status.Port443Busy = isAddrInUse(err)
		logger.Warningf("telemt web: %v", err)
	}
	return err
}

func (w *WebEngine) startLocked(in WebInput, fc FrontendConfig) error {
	ports := make([]int, 3)
	for i := range ports {
		p, err := mtproto.FreeLocalPort()
		if err != nil {
			return err
		}
		ports[i] = p
	}
	in.ListenPort, in.APIPort, in.MetricsPort = ports[0], ports[1], ports[2]
	auth, err := newAuthToken()
	if err != nil {
		return err
	}
	in.APIAuth, in.StateDir = auth, w.dir
	cfg, err := RenderWeb(in)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(w.dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(w.dir, "web.toml")
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		return err
	}
	proc, err := w.launch(path, "telemt web")
	if err != nil {
		return err
	}
	w.proc = proc
	backend, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", in.ListenPort))
	front, err := NewFrontend(fc.Addr, fc.CertFile, fc.KeyFile, backend)
	if err != nil {
		return fmt.Errorf("web-proxy certificate: %w", err)
	}
	if err := front.Start(); err != nil {
		return fmt.Errorf("web-proxy cannot listen on %s: %w", fc.Addr, err)
	}
	w.front = front
	w.status.Running = true
	return nil
}

func (w *WebEngine) stopLocked() {
	if w.front != nil {
		w.front.Stop()
		w.front = nil
	}
	if w.proc != nil {
		_ = w.proc.Stop()
		w.proc = nil
	}
	w.status.Running = false
}

func (w *WebEngine) Stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stopLocked()
}

func (w *WebEngine) Status() WebStatus {
	w.mu.Lock()
	defer w.mu.Unlock()
	st := w.status
	if w.proc != nil {
		st.Running = st.Running && w.proc.IsRunning()
		st.LastLog = w.proc.LastLine()
	}
	return st
}
