package service

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database/model"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/telemt"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/tgwebproxy"
)

var bridgeTelemtWeb = map[string]string{
	"telemtWebHostname": "proxy.example.com", "telemtWebPublicIP": "203.0.113.5",
	"telemtWebCertFile": "/root/cert/fullchain.pem", "telemtWebKeyFile": "/root/cert/privkey.pem",
	"telemtWebCarrier": "https", "telemtWebRouteOutbound": "node-fin", "telemtWebSocksPort": "50130",
}

// seedBridgeBeforeUpgrade builds what the first telemt dev build left on the bridge: settings keys and a telemt profile store.
func seedBridgeBeforeUpgrade(t *testing.T) (*tgwebproxy.Manager, model.ClientRecord) {
	t.Helper()
	setupBulkDB(t)
	dir := t.TempDir()
	prevDir, prevSource := tgwebproxy.TelemtStateDir, tgwebproxy.TelemtSettingsSource
	tgwebproxy.TelemtStateDir = filepath.Join(dir, "telemt")
	tgwebproxy.TelemtSettingsSource = func() tgwebproxy.TelemtSettings {
		return tgwebproxy.TelemtSettings{Enabled: true, Hostname: "proxy.example.com"}
	}
	restoreApply := tgwebproxy.UseTelemtWebApplier(func(telemt.WebInput, telemt.FrontendConfig) error { return nil })
	m := tgwebproxy.NewManager(tgwebproxy.Paths{
		ConfigFile: filepath.Join(dir, "legacy", "config.json"), ProfilesFile: filepath.Join(dir, "legacy", "profiles.json"),
		Binary: filepath.Join(dir, "no-tproxy-server"), JobDir: filepath.Join(dir, "jobs"),
	}, nil)
	restoreManager := UseTgWebProxyManager(m)
	t.Cleanup(func() {
		restoreManager()
		restoreApply()
		m.StopTelemt()
		tgwebproxy.TelemtStateDir, tgwebproxy.TelemtSettingsSource = prevDir, prevSource
		telemt.SetActive(false)
	})
	telemt.SetActive(true)
	if _, err := m.AddProfile(context.Background(), tgwebproxy.RelayProfile{Name: "main", Secret: bindingBaseSecret, Backend: "127.0.0.1:2398"}); err != nil {
		t.Fatal(err)
	}
	alice := createBindingClient(t, "alice", "sub-a", true)
	if _, err := (&TgWebProxyService{}).BindClient(TgWebProxyBindRequest{Email: "alice", ProfileName: "main", Dedicated: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := (&TgWebProxyService{}).SyncBindings(context.Background()); err != nil {
		t.Fatal(err)
	}
	telemt.SetActive(false)
	for k, v := range bridgeTelemtWeb {
		if err := database.GetDB().Create(&model.Setting{Key: k, Value: v}).Error; err != nil {
			t.Fatal(err)
		}
	}
	return m, alice
}

func TestTelemtWebSettingsBecomeInbound(t *testing.T) {
	m, alice := seedBridgeBeforeUpgrade(t)
	telemt.SetActive(true)
	before, _ := activeProfile(t, m, "fb:alice")
	telemt.SetActive(false)
	if err := MigrateTelemtWebSettings(); err != nil {
		t.Fatal(err)
	}
	db := database.GetDB()
	ib, err := localTgWebProxyInbound(db)
	if err != nil || ib == nil {
		t.Fatalf("no TG Web Proxy inbound after migration (%v)", err)
	}
	s, _ := parseTgWebProxySettings(ib.Settings)
	if ib.Port != 443 || !ib.Enable || s.Hostname != "proxy.example.com" || s.PublicIP != "203.0.113.5" ||
		s.CertFile != "/root/cert/fullchain.pem" || s.KeyFile != "/root/cert/privkey.pem" || s.Carrier != "https" ||
		!s.RouteThroughXray || s.OutboundTag != "node-fin" || s.RouteXrayPort != 50130 || s.BaseProfile != "main" {
		t.Fatalf("migrated inbound port=%d enable=%v settings=%+v", ib.Port, ib.Enable, s)
	}
	var linked int64
	db.Model(&model.ClientInbound{}).Where("client_id = ? AND inbound_id = ?", alice.Id, ib.Id).Count(&linked)
	row, _ := bindingOf(t, alice.Id)
	if linked != 1 || !row.ViaInbound {
		t.Fatalf("alice attached=%d binding=%+v, want attached and via the inbound", linked, row)
	}
	var leftover int64
	db.Model(&model.Setting{}).Where("key LIKE ?", "telemtWeb%").Count(&leftover)
	if leftover != 0 {
		t.Fatalf("%d telemtWeb* settings left behind", leftover)
	}
	telemt.SetActive(true)
	if after, _ := activeProfile(t, m, "fb:alice"); after.Secret != before.Secret || before.Secret == "" {
		t.Fatalf("fb:alice secret %q became %q", before.Secret, after.Secret)
	}
}

func TestMigrationRunsOnce(t *testing.T) {
	seedBridgeBeforeUpgrade(t)
	if err := MigrateTelemtWebSettings(); err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Create(&model.Setting{Key: "telemtWebHostname", Value: "again.example.com"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := MigrateTelemtWebSettings(); err != nil {
		t.Fatal(err)
	}
	var n int64
	database.GetDB().Model(&model.Inbound{}).Where("protocol = ?", model.TgWebProxy).Count(&n)
	if n != 1 {
		t.Fatalf("%d TG Web Proxy inbounds after a second run, want 1", n)
	}
}

func TestNoSettingsNoInbound(t *testing.T) {
	setupBulkDB(t)
	if err := MigrateTelemtWebSettings(); err != nil {
		t.Fatal(err)
	}
	if ib, _ := localTgWebProxyInbound(database.GetDB()); ib != nil {
		t.Fatalf("migration created %+v without any telemtWeb settings", ib)
	}
}

func firstUserID(t *testing.T) int {
	t.Helper()
	var u model.User
	if err := database.GetDB().Order("id ASC").First(&u).Error; err != nil {
		t.Fatal(err)
	}
	return u.Id
}

// The Inbounds list shows only the admin's rows, and Xray was already running when the inbound appeared.
func TestMigratedInboundIsListedAndRouted(t *testing.T) {
	seedBridgeBeforeUpgrade(t)
	(&XrayService{}).IsNeedRestartAndSetFalse()
	if err := MigrateTelemtWebSettings(); err != nil {
		t.Fatal(err)
	}
	listed, err := (&InboundService{}).GetInbounds(firstUserID(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Protocol != model.TgWebProxy {
		t.Fatalf("admin's inbound list = %d rows, want the migrated TG Web Proxy inbound", len(listed))
	}
	if !(&XrayService{}).IsNeedRestartAndSetFalse() {
		t.Fatal("migration did not ask Xray to restart for the new egress bridge")
	}
}

// 1.12.0 already created the inbound without an owner on upgraded panels; startup must hand it to the admin.
func TestOwnerlessWebProxyInboundIsRepaired(t *testing.T) {
	setupBulkDB(t)
	orphan := newTgWebInbound(443, tgWebSettingsJSON)
	if err := database.GetDB().Create(orphan).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Create(&model.HistoryOfSeeders{SeederName: telemtWebMigration}).Error; err != nil {
		t.Fatal(err)
	}
	if err := MigrateTelemtWebSettings(); err != nil {
		t.Fatal(err)
	}
	listed, _ := (&InboundService{}).GetInbounds(firstUserID(t))
	if len(listed) != 1 || listed[0].Id != orphan.Id {
		t.Fatalf("admin's inbound list = %+v, want the repaired web-proxy inbound", listed)
	}
}
