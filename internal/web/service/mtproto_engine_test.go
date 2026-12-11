package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/mtproto"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/telemt"
)

type stubEngine struct {
	name       string
	reconciled int
	stopped    int
}

func (e *stubEngine) Ensure(mtproto.Instance) error                 { return nil }
func (e *stubEngine) Remove(int)                                    {}
func (e *stubEngine) Reconcile([]mtproto.Instance)                  { e.reconciled++ }
func (e *stubEngine) StopAll()                                      { e.stopped++ }
func (e *stubEngine) CollectTraffic() ([]mtproto.Traffic, []string) { return nil, nil }
func (e *stubEngine) HasRunning() bool                              { return false }
func (e *stubEngine) ResetQuota(string)                             {}

type engineRig struct {
	legacy, telemt *stubEngine
	systemctl      []string
	backups        string
	available      error
}

func newEngineRig(t *testing.T) *engineRig {
	t.Helper()
	setupConflictDB(t)
	r := &engineRig{legacy: &stubEngine{name: "mtg"}, telemt: &stubEngine{name: "telemt"}, backups: t.TempDir()}
	prev := engineHooks
	engineHooks = engineDeps{
		available: func() error { return r.available },
		version:   func() string { return "3.5.17" },
		legacy:    func() mtproto.Engine { return r.legacy },
		telemt:    func() mtproto.Engine { return r.telemt },
		backupDir: r.backups,
		stopWeb:   func() {},
		startWeb:  func() {},
		systemctl: func(_ context.Context, args ...string) (string, error) {
			r.systemctl = append(r.systemctl, strings.Join(args, " "))
			if args[0] != "is-active" {
				return "", nil
			}
			if args[1] == "tproxy-server" {
				return "active", nil
			}
			return "inactive", errors.New("inactive")
		},
	}
	mtproto.SetActive(r.legacy)
	telemt.SetActive(false)
	t.Cleanup(func() {
		engineHooks = prev
		mtproto.SetActive(mtproto.GetManager())
		telemt.SetActive(false)
	})
	return r
}

func (r *engineRig) backupFiles(t *testing.T) []string {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(r.backups, "telemt-switch-*.db"))
	return m
}

// A broken or missing telemt must leave everything on the legacy engines, untouched.
func TestSwitchToTelemtRefusesWhenUnavailable(t *testing.T) {
	r := newEngineRig(t)
	r.available = errors.New("telemt binary not found at bin/telemt-linux-amd64")
	_, err := (&MtprotoEngineService{}).Switch(EngineTelemt)
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("Switch error = %v, want the availability error", err)
	}
	if got, _ := (&SettingService{}).getString(mtprotoEngineKey); got != EngineLegacy {
		t.Fatalf("setting = %q, want legacy", got)
	}
	if mtproto.Active() != mtproto.Engine(r.legacy) || r.legacy.stopped != 0 || len(r.backupFiles(t)) != 0 {
		t.Fatal("a refused switch stopped the legacy engine or wrote a backup")
	}
}

func TestSwitchToTelemtBacksUpFirst(t *testing.T) {
	r := newEngineRig(t)
	status, err := (&MtprotoEngineService{}).Switch(EngineTelemt)
	if err != nil {
		t.Fatal(err)
	}
	files := r.backupFiles(t)
	if len(files) != 1 || status.LastBackup != files[0] {
		t.Fatalf("backups = %v, status.LastBackup = %q, want one telemt-switch backup reported", files, status.LastBackup)
	}
	head := make([]byte, 16)
	if f, err := os.Open(files[0]); err == nil {
		_, _ = f.Read(head)
		f.Close()
	}
	if string(head) != "SQLite format 3\x00" {
		t.Fatalf("backup is not a SQLite database: %q", head)
	}
	if got, _ := (&SettingService{}).getString(mtprotoEngineKey); got != EngineTelemt {
		t.Fatalf("setting = %q, want telemt", got)
	}
	if mtproto.Active() != mtproto.Engine(r.telemt) || !telemt.IsActive() {
		t.Fatal("telemt is not the active engine after the switch")
	}
	if r.legacy.stopped != 1 || r.telemt.reconciled != 1 {
		t.Fatalf("legacy stopped %d, telemt reconciled %d; want 1 and 1", r.legacy.stopped, r.telemt.reconciled)
	}
	if !slices.Contains(r.systemctl, "stop tproxy-server") {
		t.Fatalf("systemctl calls = %v, want the running tproxy-server stopped", r.systemctl)
	}
}

// Going back must bring the web-proxy units that were running before the switch back up.
func TestSwitchBackToLegacy(t *testing.T) {
	r := newEngineRig(t)
	if _, err := (&MtprotoEngineService{}).Switch(EngineTelemt); err != nil {
		t.Fatal(err)
	}
	r.systemctl = nil
	if _, err := (&MtprotoEngineService{}).Switch(EngineLegacy); err != nil {
		t.Fatal(err)
	}
	if mtproto.Active() != mtproto.Engine(r.legacy) || telemt.IsActive() {
		t.Fatal("legacy is not the active engine after switching back")
	}
	if r.telemt.stopped != 1 || r.legacy.reconciled != 1 {
		t.Fatalf("telemt stopped %d, legacy reconciled %d; want 1 and 1", r.telemt.stopped, r.legacy.reconciled)
	}
	if !slices.Equal(r.systemctl, []string{"start tproxy-server"}) {
		t.Fatalf("systemctl calls = %v, want only the unit that was running restarted", r.systemctl)
	}
}

// A panel restart with telemt selected must come back on telemt, never on mtg.
func TestStartupUsesStoredEngine(t *testing.T) {
	r := newEngineRig(t)
	if err := (&SettingService{}).setString(mtprotoEngineKey, EngineTelemt); err != nil {
		t.Fatal(err)
	}
	(&MtprotoEngineService{}).ApplyStored()
	if mtproto.Active() != mtproto.Engine(r.telemt) || !telemt.IsActive() {
		t.Fatal("startup did not restore the telemt engine")
	}
	if len(r.backupFiles(t)) != 0 || r.legacy.stopped != 0 {
		t.Fatal("startup made a backup or stopped engines; it should only select the engine")
	}
}

// Units stopped by the switch stay enabled, so after a reboot caddy holds :443 again unless startup stops it.
func TestStartupStopsLegacyUnitsAgainBeforeWeb(t *testing.T) {
	r := newEngineRig(t)
	if _, err := (&MtprotoEngineService{}).Switch(EngineTelemt); err != nil {
		t.Fatal(err)
	}
	r.systemctl = nil
	engineHooks.startWeb = func() { r.systemctl = append(r.systemctl, "startWeb") }
	(&MtprotoEngineService{}).ApplyStored()
	want := []string{"is-active tproxy-server", "stop tproxy-server", "startWeb"}
	if !slices.Equal(r.systemctl, want) {
		t.Fatalf("startup calls = %v, want %v", r.systemctl, want)
	}
}
