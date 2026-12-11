package service

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database/model"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/mtproto"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/telemt"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/tgwebproxy"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/xray"
)

const tgWebEgressTag = "tgweb-egress"

// TgWebProxyTelemtSettings is the web-proxy configuration that only the telemt engine uses.
type TgWebProxyTelemtSettings struct {
	Hostname      string `json:"hostname" example:"proxy.example.com"`
	PublicIP      string `json:"publicIp" example:"203.0.113.5"`
	CertFile      string `json:"certFile" example:"/root/cert/proxy.example.com/fullchain.pem"`
	KeyFile       string `json:"keyFile" example:"/root/cert/proxy.example.com/privkey.pem"`
	Carrier       string `json:"carrier" example:"https"`
	RouteOutbound string `json:"routeOutbound" example:"warp"`
	SocksPort     int    `json:"socksPort" example:"31777"`
}

var telemtWebKeys = []string{
	"telemtWebHostname", "telemtWebPublicIP", "telemtWebCertFile", "telemtWebKeyFile",
	"telemtWebCarrier", "telemtWebRouteOutbound", "telemtWebSocksPort",
}

func init() {
	for _, k := range telemtWebKeys {
		if _, ok := defaultValueMap[k]; !ok {
			defaultValueMap[k] = ""
		}
	}
	defaultValueMap["telemtWebCarrier"] = "https"
	tgwebproxy.TelemtSettingsSource = func() tgwebproxy.TelemtSettings {
		s := LoadTgWebProxyTelemtSettings()
		port := 0
		if s.RouteOutbound != "" {
			port = s.SocksPort
		}
		return tgwebproxy.TelemtSettings{
			Hostname: s.Hostname, PublicIP: s.PublicIP, CertFile: s.CertFile,
			KeyFile: s.KeyFile, Carrier: s.Carrier, SocksPort: port,
		}
	}
	engineHooks.stopWeb = func() { telemt.WebManager().Stop() }
	engineHooks.startWeb = func() {
		if LoadTgWebProxyTelemtSettings().Hostname != "" {
			_ = tgWebProxy().ApplyTelemt(context.Background())
		}
	}
}

func LoadTgWebProxyTelemtSettings() TgWebProxyTelemtSettings {
	s := &SettingService{}
	get := func(k string) string { v, _ := s.getString(k); return strings.TrimSpace(v) }
	port, _ := strconv.Atoi(get("telemtWebSocksPort"))
	return TgWebProxyTelemtSettings{
		Hostname: get("telemtWebHostname"), PublicIP: get("telemtWebPublicIP"),
		CertFile: get("telemtWebCertFile"), KeyFile: get("telemtWebKeyFile"), Carrier: get("telemtWebCarrier"),
		RouteOutbound: get("telemtWebRouteOutbound"), SocksPort: port,
	}
}

// SaveTgWebProxyTelemtSettings stores the settings, keeps a SOCKS port for routing and reapplies telemt.
func SaveTgWebProxyTelemtSettings(in TgWebProxyTelemtSettings) (TgWebProxyTelemtSettings, error) {
	in.Hostname = strings.ToLower(strings.TrimSpace(in.Hostname))
	if in.Hostname != "" {
		if err := tgwebproxy.ValidateHostname(in.Hostname); err != nil {
			return in, err
		}
	}
	if in.Carrier == "" {
		in.Carrier = "https"
	}
	prev := LoadTgWebProxyTelemtSettings()
	in.SocksPort = prev.SocksPort
	if in.RouteOutbound != "" && in.SocksPort == 0 {
		port, err := mtproto.FreeLocalPort()
		if err != nil {
			return in, err
		}
		in.SocksPort = port
	}
	s := &SettingService{}
	values := []string{
		in.Hostname, strings.TrimSpace(in.PublicIP), strings.TrimSpace(in.CertFile), strings.TrimSpace(in.KeyFile),
		in.Carrier, strings.TrimSpace(in.RouteOutbound), strconv.Itoa(in.SocksPort),
	}
	for i, k := range telemtWebKeys {
		if err := s.setString(k, values[i]); err != nil {
			return in, err
		}
	}
	if prev.RouteOutbound != in.RouteOutbound {
		(&XrayService{}).SetToNeedRestart()
	}
	if telemt.IsActive() && in.Hostname != "" {
		if err := tgWebProxy().ApplyTelemt(context.Background()); err != nil {
			return in, err
		}
	}
	return in, nil
}

// injectTgWebEgress adds the web-proxy's SOCKS bridge into Xray, reusing the routed-MTProto wiring.
func injectTgWebEgress(cfg *xray.Config, s TgWebProxyTelemtSettings, active bool) {
	if !active || s.RouteOutbound == "" || s.SocksPort <= 0 {
		return
	}
	settings, _ := json.Marshal(map[string]any{"routeThroughXray": true, "routeXrayPort": s.SocksPort, "outboundTag": s.RouteOutbound})
	injectMtprotoEgress(cfg, &model.Inbound{Tag: tgWebEgressTag, Protocol: model.MTProto, Settings: string(settings)})
}
