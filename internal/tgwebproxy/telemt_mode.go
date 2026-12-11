package tgwebproxy

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/telemt"
)

// ErrNotNeededWithTelemt: telemt is bundled with the panel, there is no relay to install or update.
var ErrNotNeededWithTelemt = errors.New("TG Web Proxy runs on the bundled telemt; nothing to install or update")

// TelemtSettings are the panel settings the telemt web-proxy needs beyond its profiles.
type TelemtSettings struct {
	Enabled   bool
	Tag       string
	Hostname  string
	PublicIP  string
	CertFile  string
	KeyFile   string
	Carrier   string
	SocksPort int
	// Clients maps a dedicated profile name to the client it belongs to.
	Clients map[string]TelemtClient
}

// TelemtClient is what telemt needs about a dedicated profile's client: who it is and its limits.
type TelemtClient struct {
	Email       string
	QuotaBytes  int64
	ExpiresUnix int64
}

// Set by the service layer, which owns settings; tgwebproxy cannot import it.
var (
	TelemtSettingsSource = func() TelemtSettings { return TelemtSettings{} }
	TelemtStateDir       = telemt.StateDir
	TelemtFrontendAddr   = ":443"
	applyTelemtWeb       = func(in telemt.WebInput, fc telemt.FrontendConfig) error {
		return telemt.WebManager().Apply(in, fc)
	}
	stopTelemtWeb = func() { telemt.WebManager().Stop() }
)

// RelayTelemtStatus is the telemt web-proxy state shown instead of the systemd units.
type RelayTelemtStatus struct {
	Active      bool   `json:"active" example:"true"`
	Running     bool   `json:"running" example:"true"`
	Error       string `json:"error" example:""`
	Hostname    string `json:"hostname" example:"proxy.example.com"`
	Port443Busy bool   `json:"port443Busy" example:"false"`
	NoProfiles  bool   `json:"noProfiles" example:"false"`
	LastLog     string `json:"lastLog" example:""`
}

func telemtStorePaths() Paths {
	return Paths{
		ConfigFile:   filepath.Join(TelemtStateDir, "web-relay.json"),
		ProfilesFile: filepath.Join(TelemtStateDir, "web-profiles.json"),
	}
}

// activeStore is the legacy relay's store, or the telemt one seeded from it on first use.
func (m *Manager) activeStore(ctx context.Context) (*Store, error) {
	if !telemt.IsActive() {
		return m.store, nil
	}
	m.telemtMu.Lock()
	defer m.telemtMu.Unlock()
	if m.telemtStore == nil || m.telemtStore.paths != telemtStorePaths() {
		s := NewStore(telemtStorePaths(), m.run)
		s.skipCheck = true
		m.telemtStore = s
	}
	snap, err := m.telemtStore.Load()
	if err != nil {
		return nil, err
	}
	if snap.ConfigExists {
		return m.telemtStore, nil
	}
	settings := TelemtSettingsSource()
	if settings.Hostname == "" {
		return nil, errors.New("create the TG Web Proxy inbound first")
	}
	cfg := NewRelayConfig()
	cfg.PublicHostname = settings.Hostname
	var seed *RelayProfile
	if legacy, err := m.store.Load(); err == nil && len(legacy.Profiles) > 0 {
		seed = &legacy.Profiles[0]
	}
	if err := m.telemtStore.SaveConfig(ctx, cfg, seed); err != nil {
		return nil, fmt.Errorf("prepare telemt web-proxy profiles: %w", err)
	}
	if legacy, err := m.store.Load(); err == nil && len(legacy.Profiles) > 1 {
		if err := m.telemtStore.MutateProfiles(ctx, func([]RelayProfile) ([]RelayProfile, error) {
			return legacy.Profiles, nil
		}); err != nil {
			return nil, err
		}
	}
	return m.telemtStore, nil
}

// ApplyTelemt (re)starts the telemt web-proxy from the current profiles and settings.
func (m *Manager) ApplyTelemt(ctx context.Context) error {
	if !TelemtSettingsSource().Enabled {
		m.StopTelemt()
		return nil
	}
	store, err := m.activeStore(ctx)
	if err != nil {
		return err
	}
	snap, err := store.Load()
	if err != nil {
		return err
	}
	decoyURL, err := m.ensureDecoy()
	if err != nil {
		return fmt.Errorf("start the public-site server: %w", err)
	}
	settings := TelemtSettingsSource()
	in := telemt.WebInput{
		Hostname: settings.Hostname, PublicIP: settings.PublicIP, Carrier: settings.Carrier,
		DecoyUpstream: decoyURL, SocksPort: settings.SocksPort, Tag: settings.Tag,
	}
	for _, p := range snap.Profiles {
		if p.Backend == SuspendedBackend {
			continue
		}
		wp := telemt.WebProfile{Name: p.Name, Secret: p.Secret}
		if c, ok := settings.Clients[p.Name]; ok {
			wp.Email, wp.QuotaBytes, wp.ExpiresUnix = c.Email, c.QuotaBytes, c.ExpiresUnix
		}
		if p.Limits != nil {
			wp.MaxSessions, wp.MaxStreams, wp.MaxStreamsPerSession = p.Limits.MaxSessions, p.Limits.MaxStreams, p.Limits.MaxStreamsPerSession
		}
		in.Profiles = append(in.Profiles, wp)
	}
	return applyTelemtWeb(in, telemt.FrontendConfig{Addr: TelemtFrontendAddr, CertFile: settings.CertFile, KeyFile: settings.KeyFile})
}

func (m *Manager) telemtStatus() *RelayTelemtStatus {
	st := telemt.WebManager().Status()
	return &RelayTelemtStatus{
		Active: true, Running: st.Running, Error: st.Error, Hostname: st.Hostname,
		Port443Busy: st.Port443Busy, NoProfiles: st.NoProfiles, LastLog: st.LastLog,
	}
}

// Snapshot is the profile view of whichever engine is active.
func (m *Manager) Snapshot(ctx context.Context) (RelaySnapshot, error) {
	store, err := m.activeStore(ctx)
	if err != nil {
		return RelaySnapshot{}, err
	}
	return store.Load()
}

func (m *Manager) ensureDecoy() (string, error) {
	m.decoyMu.Lock()
	defer m.decoyMu.Unlock()
	if m.decoy == nil {
		d, err := startDecoyServer()
		if err != nil {
			return "", err
		}
		m.decoy = d
	}
	return m.decoy.URL(), nil
}

// StopTelemt stops the telemt web-proxy and the public-site server behind it.
func (m *Manager) StopTelemt() {
	stopTelemtWeb()
	m.decoyMu.Lock()
	defer m.decoyMu.Unlock()
	if m.decoy != nil {
		m.decoy.Stop()
		m.decoy = nil
	}
}

// UseTelemtWebApplier swaps what ApplyTelemt hands its config to, so other packages' tests can read it.
func UseTelemtWebApplier(fn func(telemt.WebInput, telemt.FrontendConfig) error) (restore func()) {
	prev := applyTelemtWeb
	applyTelemtWeb = fn
	return func() { applyTelemtWeb = prev }
}

// TelemtProfiles reads the telemt profile store whichever engine is active, for migrations.
func (m *Manager) TelemtProfiles() ([]RelayProfile, error) {
	snap, err := NewStore(telemtStorePaths(), m.run).Load()
	return snap.Profiles, err
}
