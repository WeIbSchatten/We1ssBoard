package service

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/logger"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/mtproto"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/telemt"
)

const (
	mtprotoEngineKey      = "mtprotoEngine"
	mtprotoEngineUnitsKey = "mtprotoEngineStoppedUnits"
	EngineLegacy          = "legacy"
	EngineTelemt          = "telemt"
	EngineAuto            = "auto"
)

// legacyWebUnits are the TG Web Proxy services telemt replaces; they are stopped, never removed.
var legacyWebUnits = []string{"tproxy-server", "mtproxy", "caddy"}

// EngineStatus is what the settings page shows about the MTProto and TG Web Proxy engine.
type EngineStatus struct {
	Engine          string `json:"engine" example:"telemt"`
	TelemtAvailable bool   `json:"telemtAvailable" example:"true"`
	TelemtError     string `json:"telemtError" example:""`
	TelemtVersion   string `json:"telemtVersion" example:"3.5.17"`
	LastBackup      string `json:"lastBackup" example:"/etc/we1ssboard/backups/telemt-switch-20261211-120000.db"`
}

type engineDeps struct {
	available func() error
	version   func() string
	legacy    func() mtproto.Engine
	telemt    func() mtproto.Engine
	backupDir string
	stopWeb   func()
	startWeb  func()
	systemctl func(ctx context.Context, args ...string) (string, error)
}

func runSystemctl(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "systemctl", args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// Swappable in tests; production wiring is fixed here.
var engineHooks = engineDeps{
	available: telemt.Available,
	version:   telemt.Version,
	legacy:    func() mtproto.Engine { return mtproto.GetManager() },
	telemt:    func() mtproto.Engine { return telemt.MTProtoManager() },
	backupDir: "/etc/we1ssboard/backups",
	stopWeb:   func() {},
	startWeb:  func() {},
	systemctl: runSystemctl,
}

// MtprotoEngineService switches MTProto inbounds and TG Web Proxy between mtg/tproxy-server and telemt.
type MtprotoEngineService struct {
	settingService SettingService
	inboundService InboundService
	lastBackup     string
}

// resolveEngine turns the stored choice into the engine that runs; only "auto" depends on telemt being usable.
func resolveEngine(stored string, availErr error) string {
	switch stored {
	case EngineTelemt, EngineLegacy:
		return stored
	}
	if availErr != nil {
		return EngineLegacy
	}
	return EngineTelemt
}

func (s *MtprotoEngineService) stored() string {
	v, _ := s.settingService.getString(mtprotoEngineKey)
	return resolveEngine(v, engineHooks.available())
}

func (s *MtprotoEngineService) Status() EngineStatus {
	st := EngineStatus{Engine: s.stored(), LastBackup: s.lastBackup}
	if err := engineHooks.available(); err != nil {
		st.TelemtError = err.Error()
	} else {
		st.TelemtAvailable = true
		st.TelemtVersion = engineHooks.version()
	}
	return st
}

func activate(engine string) {
	if engine == EngineTelemt {
		mtproto.SetActive(engineHooks.telemt())
		telemt.SetActive(true)
		return
	}
	mtproto.SetActive(engineHooks.legacy())
	telemt.SetActive(false)
}

// ApplyStored selects the saved engine at panel start, before the first MTProto reconcile.
func (s *MtprotoEngineService) ApplyStored() {
	engine := s.stored()
	if engine == EngineTelemt {
		if err := engineHooks.available(); err != nil {
			logger.Errorf("mtproto engine: telemt is selected but cannot run (%v); MTProto stays down until it is fixed or switched back", err)
		}
	}
	activate(engine)
	if engine == EngineTelemt {
		s.stopRecordedUnits()
		engineHooks.startWeb()
	}
}

// stopRecordedUnits keeps the legacy web units the switch stopped down after a reboot; they stay enabled for rollback.
func (s *MtprotoEngineService) stopRecordedUnits() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	units, _ := s.settingService.getString(mtprotoEngineUnitsKey)
	for _, unit := range strings.Split(units, ",") {
		if unit == "" {
			continue
		}
		if out, err := engineHooks.systemctl(ctx, "is-active", unit); err == nil && out == "active" {
			if _, err := engineHooks.systemctl(ctx, "stop", unit); err != nil {
				logger.Warningf("mtproto engine: could not stop %s: %v", unit, err)
			}
		}
	}
}

// Switch moves every MTProto inbound and TG Web Proxy to target; switching to telemt backs the DB up first.
func (s *MtprotoEngineService) Switch(target string) (EngineStatus, error) {
	if target != EngineTelemt && target != EngineLegacy {
		return s.Status(), fmt.Errorf("unknown engine %q", target)
	}
	if target == s.stored() {
		return s.Status(), nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if target == EngineTelemt {
		if err := engineHooks.available(); err != nil {
			return s.Status(), err
		}
		backup, err := s.writeBackup(time.Now().UTC())
		if err != nil {
			return s.Status(), fmt.Errorf("database backup before switching failed: %w", err)
		}
		s.lastBackup = backup
		engineHooks.legacy().StopAll()
		var stopped []string
		for _, unit := range legacyWebUnits {
			if out, err := engineHooks.systemctl(ctx, "is-active", unit); err == nil && out == "active" {
				if _, err := engineHooks.systemctl(ctx, "stop", unit); err == nil {
					stopped = append(stopped, unit)
				}
			}
		}
		if err := s.settingService.setString(mtprotoEngineUnitsKey, strings.Join(stopped, ",")); err != nil {
			return s.Status(), err
		}
	} else {
		engineHooks.telemt().StopAll()
		engineHooks.stopWeb()
		units, _ := s.settingService.getString(mtprotoEngineUnitsKey)
		for _, unit := range strings.Split(units, ",") {
			if unit != "" {
				if _, err := engineHooks.systemctl(ctx, "start", unit); err != nil {
					logger.Warningf("mtproto engine: could not start %s again: %v", unit, err)
				}
			}
		}
		_ = s.settingService.setString(mtprotoEngineUnitsKey, "")
	}
	if err := s.settingService.setString(mtprotoEngineKey, target); err != nil {
		return s.Status(), err
	}
	activate(target)
	if desired, err := s.inboundService.DesiredMtprotoInstances(); err == nil {
		mtproto.Active().Reconcile(desired)
	}
	if target == EngineTelemt {
		engineHooks.startWeb()
	}
	(&XrayService{}).SetToNeedRestart()
	return s.Status(), nil
}

func (s *MtprotoEngineService) writeBackup(now time.Time) (string, error) {
	data, err := (&ServerService{}).GetDb()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(engineHooks.backupDir, 0o700); err != nil {
		return "", err
	}
	ext := ".db"
	if database.IsPostgres() {
		ext = ".dump"
	}
	path := filepath.Join(engineHooks.backupDir, "telemt-switch-"+now.Format("20060102-150405")+ext)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// MtprotoEngineSwitchRequest selects the MTProto and TG Web Proxy engine.
type MtprotoEngineSwitchRequest struct {
	Engine string `json:"engine" binding:"required,oneof=legacy telemt" example:"telemt"`
}

var mtprotoEngineService = &MtprotoEngineService{}

// MtprotoEngine is the shared switch, so the last backup path survives between requests.
func MtprotoEngine() *MtprotoEngineService { return mtprotoEngineService }
