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
		Clients: dedicatedTelemtClients(),
	}
}

// dedicatedTelemtClients lists this panel's dedicated profiles with their client's quota and expiry.
func dedicatedTelemtClients() map[string]tgwebproxy.TelemtClient {
	var rows []struct {
		Email      string
		TotalGB    int64
		ExpiryTime int64
	}
	err := database.GetDB().Table("client_tg_web_proxy AS b").
		Select("c.email AS email, c.total_gb AS total_gb, c.expiry_time AS expiry_time").
		Joins("JOIN clients c ON c.id = b.client_id").
		Where("b.dedicated = ? AND b.node_id IS NULL", true).Scan(&rows).Error
	if err != nil {
		logger.Warning("tg web proxy: list dedicated clients:", err)
		return nil
	}
	out := make(map[string]tgwebproxy.TelemtClient, len(rows))
	for _, r := range rows {
		c := tgwebproxy.TelemtClient{Email: r.Email, QuotaBytes: max(r.TotalGB, 0)}
		if r.ExpiryTime > 0 {
			c.ExpiresUnix = r.ExpiryTime / 1000
		}
		out[tgwebproxy.DedicatedProfileName(r.Email)] = c
	}
	return out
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
