package tgwebproxy

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/telemt"
)

type telemtRig struct {
	m       *Manager
	applied []telemt.WebInput
}

func newTelemtRig(t *testing.T) *telemtRig {
	t.Helper()
	dir := t.TempDir()
	r := &telemtRig{}
	prevDir, prevSettings, prevApply, prevStop := TelemtStateDir, TelemtSettingsSource, applyTelemtWeb, stopTelemtWeb
	stopTelemtWeb = func() {}
	TelemtStateDir = filepath.Join(dir, "telemt")
	TelemtSettingsSource = func() TelemtSettings {
		return TelemtSettings{Enabled: true, Hostname: "proxy.example.com", PublicIP: "203.0.113.5", CertFile: "/c", KeyFile: "/k", Carrier: "https", SocksPort: 31777}
	}
	applyTelemtWeb = func(in telemt.WebInput, _ telemt.FrontendConfig) error {
		r.applied = append(r.applied, in)
		return nil
	}
	paths := Paths{
		ConfigFile: filepath.Join(dir, "legacy", "config.json"), ProfilesFile: filepath.Join(dir, "legacy", "profiles.json"),
		Binary: filepath.Join(dir, "missing-tproxy-server"), JobDir: filepath.Join(dir, "jobs"),
	}
	r.m = NewManager(paths, func(context.Context, string, ...string) ([]byte, error) { return nil, nil })
	r.m.supported = func() bool { return true }
	telemt.SetActive(true)
	t.Cleanup(func() {
		r.m.StopTelemt()
		TelemtStateDir, TelemtSettingsSource, applyTelemtWeb, stopTelemtWeb = prevDir, prevSettings, prevApply, prevStop
		telemt.SetActive(false)
	})
	return r
}

const plainSecret = "000102030405060708090a0b0c0d0e0f"

// On telemt there is no tproxy-server binary; adding a profile must still work and reach telemt.
func TestProfileAddAppliesTelemtConfig(t *testing.T) {
	r := newTelemtRig(t)
	if _, err := r.m.AddProfile(context.Background(), RelayProfile{Name: "default", Secret: plainSecret, Backend: "127.0.0.1:2398"}); err != nil {
		t.Fatalf("AddProfile on telemt: %v", err)
	}
	if len(r.applied) != 1 {
		t.Fatalf("telemt applied %d times, want 1", len(r.applied))
	}
	in := r.applied[0]
	if in.Hostname != "proxy.example.com" || in.PublicIP != "203.0.113.5" || in.SocksPort != 31777 || in.Carrier != "https" {
		t.Fatalf("WebInput settings = %+v", in)
	}
	if len(in.Profiles) != 1 || in.Profiles[0].Name != "default" || in.Profiles[0].Secret != plainSecret {
		t.Fatalf("WebInput profiles = %+v, want the new profile", in.Profiles)
	}
	resp, err := http.Get(in.DecoyUpstream + "/") //nolint:noctx // loopback probe in a test
	if err != nil {
		t.Fatalf("decoy upstream %q is not serving: %v", in.DecoyUpstream, err)
	}
	resp.Body.Close()
	r.m.StopTelemt()
	if _, err := http.Get(in.DecoyUpstream + "/"); err == nil { //nolint:noctx // loopback probe in a test
		t.Fatal("decoy server still answers after StopTelemt")
	}
}

func TestShareUsesTelemtLinkFormat(t *testing.T) {
	r := newTelemtRig(t)
	if _, err := r.m.AddProfile(context.Background(), RelayProfile{Name: "default", Secret: plainSecret, Backend: "127.0.0.1:2398"}); err != nil {
		t.Fatal(err)
	}
	info, err := r.m.Share("default")
	if err != nil {
		t.Fatal(err)
	}
	if want := "tg://webproxy?server=proxy.example.com&secret=" + plainSecret; info.DeepLink != want {
		t.Fatalf("deep link = %q, want %q", info.DeepLink, want)
	}
}

func TestInstallRefusedOnTelemt(t *testing.T) {
	r := newTelemtRig(t)
	if _, err := r.m.StartInstall(context.Background(), RelayInstallRequest{}); !errors.Is(err, ErrNotNeededWithTelemt) {
		t.Fatalf("StartInstall error = %v, want ErrNotNeededWithTelemt", err)
	}
	if _, err := r.m.StartUpdate(context.Background()); !errors.Is(err, ErrNotNeededWithTelemt) {
		t.Fatalf("StartUpdate error = %v, want ErrNotNeededWithTelemt", err)
	}
}

// The legacy relay's files stay untouched so switching back finds them as they were.
func TestTelemtProfilesLeaveLegacyFilesAlone(t *testing.T) {
	r := newTelemtRig(t)
	if _, err := r.m.AddProfile(context.Background(), RelayProfile{Name: "default", Secret: plainSecret, Backend: "127.0.0.1:2398"}); err != nil {
		t.Fatal(err)
	}
	telemt.SetActive(false)
	snap, err := r.m.Store().Load()
	if err != nil || snap.ConfigExists || len(snap.Profiles) != 0 {
		t.Fatalf("legacy store after a telemt edit = %+v, %v; want it untouched", snap, err)
	}
}

// The profiles page reads the snapshot; on telemt it must show the telemt profiles.
func TestSnapshotFollowsTheActiveEngine(t *testing.T) {
	r := newTelemtRig(t)
	if _, err := r.m.AddProfile(context.Background(), RelayProfile{Name: "default", Secret: plainSecret, Backend: "127.0.0.1:2398"}); err != nil {
		t.Fatal(err)
	}
	snap, err := r.m.Snapshot(context.Background())
	if err != nil || len(snap.Profiles) != 1 || snap.Profiles[0].Name != "default" {
		t.Fatalf("telemt snapshot = %+v, %v; want the telemt profile", snap, err)
	}
	telemt.SetActive(false)
	snap, err = r.m.Snapshot(context.Background())
	if err != nil || len(snap.Profiles) != 0 {
		t.Fatalf("legacy snapshot = %+v, %v; want the untouched legacy store", snap, err)
	}
}

// Switching the inbound off in the list must take the web-proxy and its public site down.
func TestDisabledInboundStopsWebProxy(t *testing.T) {
	r := newTelemtRig(t)
	if _, err := r.m.AddProfile(context.Background(), RelayProfile{Name: "default", Secret: plainSecret, Backend: "127.0.0.1:2398"}); err != nil {
		t.Fatal(err)
	}
	stops := 0
	stopTelemtWeb = func() { stops++ }
	TelemtSettingsSource = func() TelemtSettings { return TelemtSettings{Enabled: false, Hostname: "proxy.example.com"} }
	if err := r.m.ApplyTelemt(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(r.applied) != 1 || stops != 1 {
		t.Fatalf("after disabling: applied %d (want still 1), stopped %d (want 1)", len(r.applied), stops)
	}
}
