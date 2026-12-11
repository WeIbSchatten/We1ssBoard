package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database/model"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/telemt"
)

const tgWebSettingsJSON = `{"hostname":"proxy.example.com","publicIp":"203.0.113.5","certFile":"/c.pem","keyFile":"/k.pem","carrier":"https","clients":[]}`

func newTgWebInbound(port int, settings string) *model.Inbound {
	return &model.Inbound{
		Tag: "tgweb-443", Enable: true, Listen: "", Port: port, Protocol: model.TgWebProxy, Settings: settings,
	}
}

func withTelemtActive(t *testing.T, on bool) {
	t.Helper()
	telemt.SetActive(on)
	t.Cleanup(func() { telemt.SetActive(false) })
}

func TestTgWebProxyInboundRules(t *testing.T) {
	node := 3
	cases := []struct {
		name    string
		telemt  bool
		seed    bool
		mutate  func(*model.Inbound)
		wantErr string
	}{
		{name: "legacy engine", telemt: false, wantErr: "TG Web Proxy inbounds need the telemt engine"},
		{name: "second inbound", telemt: true, seed: true, wantErr: "only one TG Web Proxy inbound is allowed"},
		{name: "on a node", telemt: true, mutate: func(ib *model.Inbound) { ib.NodeID = &node }, wantErr: "TG Web Proxy inbounds run only on this panel"},
		{name: "not 443", telemt: true, mutate: func(ib *model.Inbound) { ib.Port = 8443 }, wantErr: "TG Web Proxy listens on port 443"},
		{name: "bad hostname", telemt: true, mutate: func(ib *model.Inbound) {
			ib.Settings = strings.Replace(tgWebSettingsJSON, "proxy.example.com", "bad host", 1)
		}, wantErr: "hostname:"},
		{name: "no key file", telemt: true, mutate: func(ib *model.Inbound) {
			ib.Settings = strings.Replace(tgWebSettingsJSON, `"/k.pem"`, `""`, 1)
		}, wantErr: "certificate and key files are required"},
		{name: "valid", telemt: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setupConflictDB(t)
			withTelemtActive(t, c.telemt)
			if c.seed {
				seeded := newTgWebInbound(443, tgWebSettingsJSON)
				seeded.Tag = "tgweb-old"
				if err := database.GetDB().Create(seeded).Error; err != nil {
					t.Fatal(err)
				}
			}
			ib := newTgWebInbound(443, tgWebSettingsJSON)
			if c.mutate != nil {
				c.mutate(ib)
			}
			err := validateTgWebProxyInbound(database.GetDB(), ib)
			switch {
			case c.wantErr == "" && err != nil:
				t.Fatalf("valid inbound rejected: %v", err)
			case c.wantErr != "" && (err == nil || !strings.HasPrefix(err.Error(), c.wantErr)):
				t.Fatalf("err = %v, want prefix %q", err, c.wantErr)
			}
		})
	}
}

// Another inbound already serving TCP 443 must block the web-proxy, which needs that port.
func TestTgWebProxyPortConflict(t *testing.T) {
	setupConflictDB(t)
	withTelemtActive(t, true)
	seedInboundConflict(t, "vless-443", "", 443, model.VLESS, `{"network":"tcp"}`, `{"clients":[],"decryption":"none"}`)
	_, _, err := (&InboundService{}).AddInbound(newTgWebInbound(443, tgWebSettingsJSON))
	if err == nil || !strings.Contains(err.Error(), "443") {
		t.Fatalf("AddInbound on a taken 443 = %v, want a port conflict", err)
	}
}

// The web-proxy dials Telegram through the same per-inbound SOCKS bridge as a routed MTProto inbound.
func TestTgWebProxyRoutesThroughXrayLikeMTProto(t *testing.T) {
	setupSettingTestDB(t)
	withTelemtActive(t, true)
	settings := strings.Replace(tgWebSettingsJSON, `"clients":[]`, `"clients":[],"routeThroughXray":true,"routeXrayPort":50110,"outboundTag":"direct"`, 1)
	if err := database.GetDB().Create(newTgWebInbound(443, settings)).Error; err != nil {
		t.Fatal(err)
	}
	cfg, err := (&XrayService{}).GetXrayConfig()
	if err != nil {
		t.Fatal(err)
	}
	var bridges int
	for _, ib := range cfg.InboundConfigs {
		if ib.Tag == "tgweb-443" {
			bridges++
			if ib.Protocol != "socks" || ib.Port != 50110 {
				t.Fatalf("tgweb-443 in Xray = %s on %d, want only the socks bridge on 50110", ib.Protocol, ib.Port)
			}
		}
	}
	if bridges != 1 {
		t.Fatalf("found %d Xray inbounds tagged tgweb-443, want the one bridge", bridges)
	}
	var routing egressRouting
	if err := json.Unmarshal(cfg.RouterConfig, &routing); err != nil {
		t.Fatal(err)
	}
	for _, r := range routing.Rules {
		if len(r.InboundTag) == 1 && r.InboundTag[0] == "tgweb-443" && r.OutboundTag == "direct" {
			return
		}
	}
	t.Fatalf("no rule tgweb-443 → direct in %+v", routing.Rules)
}

// The form saves through AddInbound; a routed web-proxy must come out stored on 443 with its own Xray bridge port.
func TestAddTgWebProxyInbound(t *testing.T) {
	setupConflictDB(t)
	withTelemtActive(t, true)
	settings := strings.Replace(tgWebSettingsJSON, `"clients":[]`, `"clients":[],"routeThroughXray":true,"outboundTag":"direct"`, 1)
	saved, _, err := (&InboundService{}).AddInbound(newTgWebInbound(443, settings))
	if err != nil {
		t.Fatalf("AddInbound: %v", err)
	}
	var stored model.Inbound
	if err := database.GetDB().First(&stored, saved.Id).Error; err != nil {
		t.Fatal(err)
	}
	s, _ := parseTgWebProxySettings(stored.Settings)
	if stored.Port != 443 || stored.Protocol != model.TgWebProxy || s.Hostname != "proxy.example.com" || s.RouteXrayPort <= 0 {
		t.Fatalf("stored inbound port=%d protocol=%s settings=%+v", stored.Port, stored.Protocol, s)
	}
}
