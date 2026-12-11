package service

import (
	"encoding/json"
	"testing"
)

// On telemt the web-proxy dials Telegram through its own SOCKS bridge, routed like a routed MTProto inbound.
func TestTgWebEgressInjected(t *testing.T) {
	cfg := egressTestConfig()
	injectTgWebEgress(cfg, TgWebProxyTelemtSettings{RouteOutbound: "warp", SocksPort: 50100}, true)
	if len(cfg.InboundConfigs) != 2 {
		t.Fatalf("inbounds = %d, want the tgweb-egress bridge appended", len(cfg.InboundConfigs))
	}
	ib := cfg.InboundConfigs[1]
	if ib.Tag != tgWebEgressTag || ib.Protocol != "socks" || ib.Port != 50100 || string(ib.Listen) != `"127.0.0.1"` {
		t.Fatalf("bridge inbound = %+v", ib)
	}
	var routing egressRouting
	if err := json.Unmarshal(cfg.RouterConfig, &routing); err != nil {
		t.Fatal(err)
	}
	if first := routing.Rules[0]; first.OutboundTag != "warp" || len(first.InboundTag) != 1 || first.InboundTag[0] != tgWebEgressTag {
		t.Fatalf("first rule = %+v, want tgweb-egress → warp", first)
	}
}

func TestTgWebEgressAbsentWithoutRouteOrTelemt(t *testing.T) {
	for name, tc := range map[string]struct {
		s      TgWebProxyTelemtSettings
		active bool
	}{
		"no outbound": {TgWebProxyTelemtSettings{SocksPort: 50100}, true},
		"legacy":      {TgWebProxyTelemtSettings{RouteOutbound: "warp", SocksPort: 50100}, false},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := egressTestConfig()
			injectTgWebEgress(cfg, tc.s, tc.active)
			if len(cfg.InboundConfigs) != 1 {
				t.Fatalf("inbounds = %d, want no bridge", len(cfg.InboundConfigs))
			}
		})
	}
}
