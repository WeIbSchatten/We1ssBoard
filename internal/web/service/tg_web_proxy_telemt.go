package service

import (
	"context"
	"sync"
	"time"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/logger"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/telemt"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/tgwebproxy"
)

func init() {
	tgwebproxy.TelemtSettingsSource = telemtSettingsFromInbound
	engineHooks.stopWeb = func() { tgWebProxy().StopTelemt() }
	engineHooks.startWeb = func() { applyTelemtWebNow() }
}

// telemtSettingsFromInbound reads the TG Web Proxy inbound; without one the web-proxy stays down.
func telemtSettingsFromInbound() tgwebproxy.TelemtSettings {
	ib, err := localTgWebProxyInbound(database.GetDB())
	if err != nil || ib == nil {
		return tgwebproxy.TelemtSettings{}
	}
	s, err := parseTgWebProxySettings(ib.Settings)
	if err != nil {
		logger.Warning("tg web proxy inbound:", err)
		return tgwebproxy.TelemtSettings{}
	}
	socks := 0
	if s.RouteThroughXray {
		socks = s.RouteXrayPort
	}
	carrier := s.Carrier
	if carrier == "" {
		carrier = "https"
	}
	return tgwebproxy.TelemtSettings{
		Enabled: ib.Enable, Tag: ib.Tag, Hostname: s.Hostname, PublicIP: s.PublicIP,
		CertFile: s.CertFile, KeyFile: s.KeyFile, Carrier: carrier, SocksPort: socks,
	}
}

func applyTelemtWebNow() {
	if !telemt.IsActive() {
		return
	}
	if err := tgWebProxy().ApplyTelemt(context.Background()); err != nil {
		logger.Warning("tg web proxy: apply telemt:", err)
	}
}

var telemtApply struct {
	sync.Mutex
	timer *time.Timer
}

// TgWebProxyInboundChanged coalesces inbound and client edits into one telemt reapply and one profile sync.
func TgWebProxyInboundChanged() {
	telemtApply.Lock()
	defer telemtApply.Unlock()
	if telemtApply.timer != nil {
		telemtApply.timer.Stop()
	}
	telemtApply.timer = time.AfterFunc(time.Second, applyTelemtWebNow)
	scheduleTgWebProxySync()
}
