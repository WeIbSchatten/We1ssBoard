package service

import (
	"strings"
	"testing"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/tgwebproxy"
)

// The web-proxy is configured only by its inbound now; nothing may come from the old telemtWeb* keys.
func TestTelemtSettingsComeFromTheInbound(t *testing.T) {
	setupConflictDB(t)
	settings := strings.Replace(tgWebSettingsJSON, `"carrier":"https"`, `"carrier":"auto","routeThroughXray":true,"routeXrayPort":50120,"outboundTag":"direct"`, 1)
	if err := database.GetDB().Create(newTgWebInbound(443, settings)).Error; err != nil {
		t.Fatal(err)
	}
	got := telemtSettingsFromInbound()
	want := tgwebproxy.TelemtSettings{
		Enabled: true, Tag: "tgweb-443", Hostname: "proxy.example.com", PublicIP: "203.0.113.5",
		CertFile: "/c.pem", KeyFile: "/k.pem", Carrier: "auto", SocksPort: 50120,
	}
	if got.Enabled != want.Enabled || got.Tag != want.Tag || got.Hostname != want.Hostname || got.PublicIP != want.PublicIP ||
		got.CertFile != want.CertFile || got.KeyFile != want.KeyFile || got.Carrier != want.Carrier || got.SocksPort != want.SocksPort {
		t.Fatalf("settings = %+v, want %+v", got, want)
	}
}

func TestNoInboundNoWebProxy(t *testing.T) {
	setupConflictDB(t)
	if got := telemtSettingsFromInbound(); got.Enabled || got.Hostname != "" {
		t.Fatalf("settings without an inbound = %+v, want disabled and empty", got)
	}
}
