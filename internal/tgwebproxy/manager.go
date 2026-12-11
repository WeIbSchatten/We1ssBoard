package tgwebproxy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/telemt"
)

var errUnsupported = errors.New("tg-web-proxy management requires Linux with systemd")

// Manager is the single entry point the web service uses; it pairs the file
// Store with systemd control and the admin probe.
type Manager struct {
	store *Store
	run   commandRunner
	jobs  *jobRunner
	// supported is swappable so tests can exercise the systemd paths off Linux.
	supported func() bool

	mtproxy               MTProxyPaths
	backendsMu            sync.Mutex
	backendFirewall       string
	backendFirewallErr    string
	legacyFirewallDropped bool
	lastBackends          RelayBackendsStatus

	telemtMu    sync.Mutex
	telemtStore *Store
	decoyMu     sync.Mutex
	decoy       *decoyServer
}

func NewManager(paths Paths, run commandRunner) *Manager {
	if run == nil {
		run = execRunner
	}
	return &Manager{
		store:     NewStore(paths, run),
		run:       run,
		jobs:      &jobRunner{dir: paths.JobDir, sourceDir: paths.SourceDir, run: run},
		supported: systemdAvailable,
		mtproxy:   DefaultMTProxyPaths,
	}
}

func (m *Manager) Store() *Store { return m.store }

type RelayStatus struct {
	Supported       bool                `json:"supported" example:"true"`
	Platform        string              `json:"platform" example:"linux/amd64"`
	BinaryInstalled bool                `json:"binaryInstalled" example:"true"`
	BinaryPath      string              `json:"binaryPath" example:"/usr/local/bin/tproxy-server"`
	ConfigPath      string              `json:"configPath" example:"/etc/tproxy-server/config.json"`
	ProfilesPath    string              `json:"profilesPath" example:"/etc/tproxy-server/profiles.json"`
	ConfigExists    bool                `json:"configExists" example:"true"`
	ProfilesExists  bool                `json:"profilesExists" example:"true"`
	ProfilesMode    string              `json:"profilesMode" example:"0400"`
	ProfilesModeOK  bool                `json:"profilesModeOk" example:"true"`
	ProfileCount    int                 `json:"profileCount" example:"1"`
	Hostname        string              `json:"hostname" example:"proxy.example.com"`
	BasePath        string              `json:"basePath" example:""`
	ConfigError     string              `json:"configError" example:""`
	Telemt          *RelayTelemtStatus  `json:"telemt,omitempty"`
	Units           []RelayUnitStatus   `json:"units"`
	Admin           *RelayAdminProbe    `json:"admin"`
	Job             RelayJobStatus      `json:"job"`
	CaddyEncode     CaddyH2WSStatus     `json:"caddyEncode"`
	UsesWebSocket   bool                `json:"usesWebSocket" example:"false"`
	Backends        RelayBackendsStatus `json:"backends"`
}

func (m *Manager) Status(ctx context.Context) RelayStatus {
	paths := m.store.Paths()
	st := RelayStatus{
		Supported:    m.supported(),
		Platform:     runtime.GOOS + "/" + runtime.GOARCH,
		BinaryPath:   paths.Binary,
		ConfigPath:   paths.ConfigFile,
		ProfilesPath: paths.ProfilesFile,
		ProfilesMode: FileMode(paths.ProfilesFile),
		Units:        []RelayUnitStatus{},
		Backends:     RelayBackendsStatus{Managed: []RelayManagedBackend{}},
	}
	if telemt.IsActive() {
		st.Telemt = m.telemtStatus()
	}
	if _, err := os.Stat(paths.Binary); err == nil {
		st.BinaryInstalled = true
	}
	st.ProfilesModeOK = profilesModeSafe(st.ProfilesMode)
	snap, err := m.store.Load()
	if err != nil {
		st.ConfigError = err.Error()
	} else {
		st.ConfigExists, st.ProfilesExists = snap.ConfigExists, snap.ProfilesExists
		st.ProfileCount = len(snap.Profiles)
		st.Hostname, st.BasePath = snap.Config.PublicHostname, snap.Config.BasePath
		st.UsesWebSocket = profilesUseWebSocket(snap.Profiles)
		if snap.ConfigExists {
			probe := ProbeAdmin(ctx, snap.Config.AdminListen)
			st.Admin = &probe
		}
	}
	if st.Supported {
		for _, unit := range statusUnits {
			st.Units = append(st.Units, m.unitStatus(ctx, unit))
		}
		st.CaddyEncode = inspectCaddyEncode(caddyfileForEncode)
		st.Backends = m.LastBackends()
	}
	st.Job = m.jobs.status(ctx)
	return st
}

func profilesUseWebSocket(profiles []RelayProfile) bool {
	for _, p := range profiles {
		switch p.CarrierMode {
		case "websocket", "websocket-lanes":
			return true
		}
	}
	return false
}

// profilesModeSafe matches the relay's rule: no group/other permission bits.
func profilesModeSafe(mode string) bool {
	var perm uint32
	if _, err := fmt.Sscanf(mode, "%o", &perm); err != nil {
		return false
	}
	return perm&0o077 == 0
}

type RelayApplyResult struct {
	Restarted       bool   `json:"restarted" example:"true"`
	RestartError    string `json:"restartError" example:""`
	CaddyWarning    string `json:"caddyWarning,omitempty" example:""`
	CaddyPatched    bool   `json:"caddyPatched,omitempty" example:"false"`
	CaddyPatchError string `json:"caddyPatchError,omitempty" example:""`
	BackendError    string `json:"backendError,omitempty" example:""`
}

// afterCommit restarts a running relay: it reads its config only at start-up.
func (m *Manager) afterCommit(ctx context.Context) RelayApplyResult {
	res := RelayApplyResult{}
	if telemt.IsActive() {
		if err := m.ApplyTelemt(ctx); err != nil {
			res.RestartError = err.Error()
		} else {
			res.Restarted = true
		}
		return res
	}
	res = m.maybeWarnOrPatchCaddy(ctx, res)
	res.BackendError = m.ReconcileBackends(ctx).Error
	if !m.supported() || !m.relayActive(ctx) {
		return res
	}
	if err := m.systemctl(ctx, "restart", RelayUnit+".service"); err != nil {
		res.RestartError = err.Error()
		return res
	}
	res.Restarted = true
	return res
}

// caddyfileForEncode is the stock Caddyfile path; tests swap it to a temp file.
var caddyfileForEncode = DefaultCaddyfile

func (m *Manager) maybeWarnOrPatchCaddy(ctx context.Context, res RelayApplyResult) RelayApplyResult {
	snap, err := m.store.Load()
	if err != nil || !profilesUseWebSocket(snap.Profiles) {
		return res
	}
	if st := inspectCaddyEncode(caddyfileForEncode); !st.Exists || !st.NeedsFix {
		return res
	}
	// Validated before the swap and written root:caddy 0640, so a websocket
	// profile works out of the box instead of waiting for a manual fix.
	patched, err := m.FixCaddyEncode(ctx)
	if err != nil {
		res.CaddyPatchError = err.Error()
		res.CaddyWarning = "Caddy encode still blocks HTTP/2 WebSocket upgrades; use Fix Caddy for WebSocket"
		return res
	}
	res.CaddyPatched = patched
	return res
}

// FixCaddyEncode patches encode for h2 WS (if needed), forces root:caddy 0640, then reloads caddy.
func (m *Manager) FixCaddyEncode(ctx context.Context) (bool, error) {
	changed, err := ApplyCaddyEncodeH2WSPatch(caddyfileForEncode, func(path string) error {
		return m.validateCaddyfile(ctx, path)
	})
	if err != nil {
		return false, err
	}
	// Always harden — operators may click Fix only to repair permissions.
	if herr := hardenCaddyfilePerms(caddyfileForEncode); herr != nil {
		return changed, wrapCaddyWriteError(herr)
	}
	if !m.supported() {
		return changed, nil
	}
	// Stock caddy.service often has no ExecReload; prefer restart over a
	// misleading "reload not applicable" failure when restart would succeed.
	if err := m.systemctl(ctx, "reload-or-restart", "caddy.service"); err != nil {
		if rerr := m.systemctl(ctx, "restart", "caddy.service"); rerr != nil {
			return changed, fmt.Errorf("Caddyfile updated but caddy restart failed: %w", rerr)
		}
	}
	return changed, nil
}

func (m *Manager) SaveConfig(ctx context.Context, cfg RelayConfig, initial *RelayProfile) (RelayApplyResult, error) {
	if err := m.store.SaveConfig(ctx, cfg, initial); err != nil {
		return RelayApplyResult{}, err
	}
	return m.afterCommit(ctx), nil
}

func errManagedProfile(name string) error {
	return fmt.Errorf("profile %q is managed by client bindings; unbind the client instead", name)
}

func (m *Manager) AddProfile(ctx context.Context, p RelayProfile) (RelayApplyResult, error) {
	p = NormalizeProfile(p)
	if IsManagedProfileName(p.Name) {
		return RelayApplyResult{}, fmt.Errorf("profile names starting with %q are reserved for client bindings", DedicatedPrefix)
	}
	store, err := m.activeStore(ctx)
	if err != nil {
		return RelayApplyResult{}, err
	}
	err = store.MutateProfiles(ctx, func(list []RelayProfile) ([]RelayProfile, error) {
		for _, existing := range list {
			if existing.Name == p.Name {
				return nil, fmt.Errorf("profile %q already exists", p.Name)
			}
		}
		return append(list, p), nil
	})
	if err != nil {
		return RelayApplyResult{}, err
	}
	return m.afterCommit(ctx), nil
}

func (m *Manager) UpdateProfile(ctx context.Context, name string, p RelayProfile) (RelayApplyResult, error) {
	p = NormalizeProfile(p)
	if IsManagedProfileName(name) {
		return RelayApplyResult{}, errManagedProfile(name)
	}
	if IsManagedProfileName(p.Name) {
		return RelayApplyResult{}, fmt.Errorf("profile names starting with %q are reserved for client bindings", DedicatedPrefix)
	}
	store, err := m.activeStore(ctx)
	if err != nil {
		return RelayApplyResult{}, err
	}
	err = store.MutateProfiles(ctx, func(list []RelayProfile) ([]RelayProfile, error) {
		for i := range list {
			if list[i].Name == name {
				list[i] = p
				return list, nil
			}
		}
		return nil, fmt.Errorf("profile %q not found", name)
	})
	if err != nil {
		return RelayApplyResult{}, err
	}
	return m.afterCommit(ctx), nil
}

func (m *Manager) DeleteProfile(ctx context.Context, name string) (RelayApplyResult, error) {
	if IsManagedProfileName(name) {
		return RelayApplyResult{}, errManagedProfile(name)
	}
	store, err := m.activeStore(ctx)
	if err != nil {
		return RelayApplyResult{}, err
	}
	err = store.MutateProfiles(ctx, func(list []RelayProfile) ([]RelayProfile, error) {
		for i := range list {
			if list[i].Name == name {
				return append(list[:i], list[i+1:]...), nil
			}
		}
		return nil, fmt.Errorf("profile %q not found", name)
	})
	if err != nil {
		return RelayApplyResult{}, err
	}
	return m.afterCommit(ctx), nil
}

func (m *Manager) Share(name string) (RelayShareInfo, error) {
	store, err := m.activeStore(context.Background())
	if err != nil {
		return RelayShareInfo{}, err
	}
	snap, err := store.Load()
	if err != nil {
		return RelayShareInfo{}, err
	}
	if !snap.ConfigExists {
		return RelayShareInfo{}, errors.New("config.json does not exist yet")
	}
	for _, p := range snap.Profiles {
		if p.Name == name {
			return BuildShareInfo(snap.Config.PublicHostname, snap.Config.BasePath, p)
		}
	}
	return RelayShareInfo{}, fmt.Errorf("profile %q not found", name)
}

// ShareProfiles builds share info for several profiles from one snapshot.
// Names the relay does not have, or a host with no usable config, are omitted.
func (m *Manager) ShareProfiles(names []string) (map[string]RelayShareInfo, error) {
	out := make(map[string]RelayShareInfo, len(names))
	store, err := m.activeStore(context.Background())
	if err != nil {
		return out, nil
	}
	snap, err := store.Load()
	if err != nil {
		return nil, err
	}
	if !snap.ConfigExists || snap.Config.PublicHostname == "" {
		return out, nil
	}
	wanted := make(map[string]struct{}, len(names))
	for _, name := range names {
		wanted[name] = struct{}{}
	}
	for _, p := range snap.Profiles {
		if _, ok := wanted[p.Name]; !ok {
			continue
		}
		info, err := BuildShareInfo(snap.Config.PublicHostname, snap.Config.BasePath, p)
		if err != nil {
			return nil, err
		}
		out[p.Name] = info
	}
	return out, nil
}

func (m *Manager) StartInstall(ctx context.Context, req RelayInstallRequest) (RelayJobStatus, error) {
	if telemt.IsActive() {
		return RelayJobStatus{}, ErrNotNeededWithTelemt
	}
	if !m.supported() {
		return RelayJobStatus{}, errUnsupported
	}
	return m.jobs.startInstall(ctx, req)
}

func (m *Manager) StartUpdate(ctx context.Context) (RelayJobStatus, error) {
	if telemt.IsActive() {
		return RelayJobStatus{}, ErrNotNeededWithTelemt
	}
	if !m.supported() {
		return RelayJobStatus{}, errUnsupported
	}
	if _, err := os.Stat(m.store.Paths().Binary); err != nil {
		return RelayJobStatus{}, ErrBinaryMissing
	}
	return m.jobs.startUpdate(ctx)
}

func (m *Manager) JobStatus(ctx context.Context) RelayJobStatus { return m.jobs.status(ctx) }
