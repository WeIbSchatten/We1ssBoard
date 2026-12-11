package service

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database/model"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/telemt"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/tgwebproxy"
)

type inboundBindingRig struct {
	m       *tgwebproxy.Manager
	inbound *model.Inbound
	applied []telemt.WebInput
}

func newInboundBindingRig(t *testing.T, baseProfile string) *inboundBindingRig {
	t.Helper()
	setupBulkDB(t)
	dir := t.TempDir()
	r := &inboundBindingRig{}
	telemt.SetActive(true)
	prevDir := tgwebproxy.TelemtStateDir
	tgwebproxy.TelemtStateDir = filepath.Join(dir, "telemt")
	restoreApply := tgwebproxy.UseTelemtWebApplier(func(in telemt.WebInput, _ telemt.FrontendConfig) error {
		r.applied = append(r.applied, in)
		return nil
	})
	r.m = tgwebproxy.NewManager(tgwebproxy.Paths{
		ConfigFile: filepath.Join(dir, "legacy", "config.json"), ProfilesFile: filepath.Join(dir, "legacy", "profiles.json"),
		Binary: filepath.Join(dir, "no-tproxy-server"), JobDir: filepath.Join(dir, "jobs"),
	}, nil)
	restoreManager := UseTgWebProxyManager(r.m)
	t.Cleanup(func() {
		restoreManager()
		restoreApply()
		r.m.StopTelemt()
		tgwebproxy.TelemtStateDir = prevDir
		telemt.SetActive(false)
	})
	settings := strings.Replace(tgWebSettingsJSON, `"clients":[]`, `"clients":[],"baseProfile":"`+baseProfile+`"`, 1)
	r.inbound = newTgWebInbound(443, settings)
	if err := database.GetDB().Create(r.inbound).Error; err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *inboundBindingRig) addProfile(t *testing.T, name, secret string, maxSessions int) {
	t.Helper()
	p := tgwebproxy.RelayProfile{Name: name, Secret: secret, Backend: "127.0.0.1:2398"}
	if maxSessions > 0 {
		p.Limits = &tgwebproxy.RelayProfileLimits{MaxSessions: maxSessions}
	}
	if _, err := r.m.AddProfile(context.Background(), p); err != nil {
		t.Fatal(err)
	}
}

func (r *inboundBindingRig) attach(t *testing.T, rec model.ClientRecord) {
	t.Helper()
	if err := database.GetDB().Create(&model.ClientInbound{ClientId: rec.Id, InboundId: r.inbound.Id}).Error; err != nil {
		t.Fatal(err)
	}
}

func (r *inboundBindingRig) detach(t *testing.T, rec model.ClientRecord) {
	t.Helper()
	if err := database.GetDB().Where("client_id = ? AND inbound_id = ?", rec.Id, r.inbound.Id).Delete(&model.ClientInbound{}).Error; err != nil {
		t.Fatal(err)
	}
}

func (r *inboundBindingRig) sync(t *testing.T) {
	t.Helper()
	if _, err := (&TgWebProxyService{}).SyncBindings(context.Background()); err != nil {
		t.Fatalf("sync: %v", err)
	}
}

func (r *inboundBindingRig) lastAppliedHas(name string) bool {
	if len(r.applied) == 0 {
		return false
	}
	for _, p := range r.applied[len(r.applied)-1].Profiles {
		if p.Name == name {
			return true
		}
	}
	return false
}

func bindingOf(t *testing.T, clientID int) (model.ClientTgWebProxy, bool) {
	t.Helper()
	var row model.ClientTgWebProxy
	err := database.GetDB().Where("client_id = ?", clientID).Limit(1).Find(&row).Error
	if err != nil {
		t.Fatal(err)
	}
	return row, row.Id != 0
}

func TestAttachingClientCreatesItsProfile(t *testing.T) {
	r := newInboundBindingRig(t, "default")
	r.addProfile(t, "default", bindingBaseSecret, 4)
	alice := createBindingClient(t, "alice", "sub-a", true)
	r.attach(t, alice)
	r.sync(t)
	p, ok := activeProfile(t, r.m, "fb:alice")
	if !ok || len(p.Secret) != 32 || p.Secret == bindingBaseSecret || p.Limits == nil || p.Limits.MaxSessions != 4 {
		t.Fatalf("fb:alice = %+v (found %v), want its own secret cloned from default", p, ok)
	}
	links, err := (&TgWebProxyService{}).ClientLinksBySubId("sub-a")
	if err != nil || len(links) != 1 || !strings.Contains(links[0].Link, p.Secret) {
		t.Fatalf("subscription links = %+v, %v; want alice's own link", links, err)
	}
}

func TestDetachingClientRemovesItsProfile(t *testing.T) {
	r := newInboundBindingRig(t, "default")
	r.addProfile(t, "default", bindingBaseSecret, 0)
	alice := createBindingClient(t, "alice", "sub-a", true)
	createBindingClient(t, "bob", "sub-b", true)
	if _, err := (&TgWebProxyService{}).BindClient(TgWebProxyBindRequest{Email: "bob", ProfileName: "default", Dedicated: true}); err != nil {
		t.Fatal(err)
	}
	r.attach(t, alice)
	r.sync(t)
	r.detach(t, alice)
	r.sync(t)
	if _, ok := activeProfile(t, r.m, "fb:alice"); ok {
		t.Fatal("fb:alice survived detaching alice from the inbound")
	}
	if _, ok := activeProfile(t, r.m, "fb:bob"); !ok {
		t.Fatal("bob's manual dedicated binding lost its profile")
	}
}

func TestAttachReplacesManualBinding(t *testing.T) {
	r := newInboundBindingRig(t, "default")
	r.addProfile(t, "default", bindingBaseSecret, 0)
	alice := createBindingClient(t, "alice", "sub-a", true)
	if _, err := (&TgWebProxyService{}).BindClient(TgWebProxyBindRequest{Email: "alice", ProfileName: "default", Dedicated: false}); err != nil {
		t.Fatal(err)
	}
	r.attach(t, alice)
	r.sync(t)
	row, _ := bindingOf(t, alice.Id)
	if !row.Dedicated || !row.ViaInbound || row.ProfileName != "default" {
		t.Fatalf("alice's binding = %+v, want dedicated via the inbound on default", row)
	}
}

func TestChangingBaseProfileKeepsSecrets(t *testing.T) {
	r := newInboundBindingRig(t, "default")
	r.addProfile(t, "default", bindingBaseSecret, 2)
	r.addProfile(t, "wide", "101112131415161718191a1b1c1d1e1f", 9)
	alice := createBindingClient(t, "alice", "sub-a", true)
	r.attach(t, alice)
	r.sync(t)
	before, _ := activeProfile(t, r.m, "fb:alice")
	r.inbound.Settings = strings.Replace(r.inbound.Settings, `"baseProfile":"default"`, `"baseProfile":"wide"`, 1)
	if err := database.GetDB().Save(r.inbound).Error; err != nil {
		t.Fatal(err)
	}
	r.sync(t)
	after, _ := activeProfile(t, r.m, "fb:alice")
	if after.Secret != before.Secret || after.Limits == nil || after.Limits.MaxSessions != 9 {
		t.Fatalf("after base change fb:alice = %+v (secret before %s), want same secret, limits from wide", after, before.Secret)
	}
}

// A client the quota or expiry job switches off must lose web-proxy access on the next sync.
func TestDisabledClientLeavesTelemtConfig(t *testing.T) {
	r := newInboundBindingRig(t, "default")
	r.addProfile(t, "default", bindingBaseSecret, 0)
	alice := createBindingClient(t, "alice", "sub-a", true)
	r.attach(t, alice)
	r.sync(t)
	secret := func() string { p, _ := activeProfile(t, r.m, "fb:alice"); return p.Secret }
	first := secret()
	disableClients(t, "alice")
	r.sync(t)
	if r.lastAppliedHas("fb:alice") {
		t.Fatal("disabled alice is still in the telemt config")
	}
	if err := database.GetDB().Model(&model.ClientRecord{}).Where("email = ?", "alice").Update("enable", true).Error; err != nil {
		t.Fatal(err)
	}
	r.sync(t)
	if !r.lastAppliedHas("fb:alice") || secret() != first {
		t.Fatal("re-enabled alice did not come back with the same secret")
	}
}

// On mtg + tproxy-server the inbound is inert: its clients must not appear in the legacy relay.
func TestLegacyEngineIgnoresInboundBindings(t *testing.T) {
	r := newInboundBindingRig(t, "default")
	r.addProfile(t, "default", bindingBaseSecret, 0)
	alice := createBindingClient(t, "alice", "sub-a", true)
	r.attach(t, alice)
	telemt.SetActive(false)
	r.sync(t)
	if _, ok := activeProfile(t, r.m, "fb:alice"); ok {
		t.Fatal("an inbound client reached the legacy relay store")
	}
}

func TestNewInboundGetsDefaultProfile(t *testing.T) {
	r := newInboundBindingRig(t, "")
	r.sync(t)
	var ib model.Inbound
	if err := database.GetDB().First(&ib, r.inbound.Id).Error; err != nil {
		t.Fatal(err)
	}
	if s, _ := parseTgWebProxySettings(ib.Settings); s.BaseProfile != "default" {
		t.Fatalf("baseProfile = %q, want default", s.BaseProfile)
	}
	if p, ok := activeProfile(t, r.m, "default"); !ok || len(p.Secret) != 32 {
		t.Fatalf("default profile = %+v (found %v), want one with a fresh secret", p, ok)
	}
}

func activeProfile(t *testing.T, m *tgwebproxy.Manager, name string) (tgwebproxy.RelayProfile, bool) {
	t.Helper()
	snap, err := m.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range snap.Profiles {
		if p.Name == name {
			return p, true
		}
	}
	return tgwebproxy.RelayProfile{}, false
}

// telemt enforces the client's own quota and expiry and reports its traffic under its email.
func TestApplyTelemtCarriesClientLimits(t *testing.T) {
	r := newInboundBindingRig(t, "default")
	r.addProfile(t, "default", bindingBaseSecret, 0)
	alice := createBindingClient(t, "alice", "sub-a", true)
	if err := database.GetDB().Model(&alice).Updates(map[string]any{"total_gb": 5368709120, "expiry_time": 1767225600000}).Error; err != nil {
		t.Fatal(err)
	}
	r.attach(t, alice)
	r.sync(t)
	in := r.applied[len(r.applied)-1]
	if in.Tag != "tgweb-443" {
		t.Fatalf("WebInput.Tag = %q, want the inbound tag", in.Tag)
	}
	for _, p := range in.Profiles {
		if p.Name == "fb:alice" {
			if p.Email != "alice" || p.QuotaBytes != 5368709120 || p.ExpiresUnix != 1767225600 {
				t.Fatalf("fb:alice = %+v, want alice's email, quota and expiry", p)
			}
			return
		}
	}
	t.Fatal("fb:alice missing from the telemt config")
}
