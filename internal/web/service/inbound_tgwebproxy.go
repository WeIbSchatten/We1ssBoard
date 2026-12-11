package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database/model"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/telemt"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/tgwebproxy"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/util/common"
)

// TgWebProxyPort is fixed: Telegram Desktop reaches a web-proxy only on 443.
const TgWebProxyPort = 443

// TgWebProxyInboundSettings is the settings JSON of the TG Web Proxy inbound.
type TgWebProxyInboundSettings struct {
	Hostname         string                    `json:"hostname"`
	PublicIP         string                    `json:"publicIp"`
	CertFile         string                    `json:"certFile"`
	KeyFile          string                    `json:"keyFile"`
	Carrier          string                    `json:"carrier"`
	RouteThroughXray bool                      `json:"routeThroughXray"`
	RouteXrayPort    int                       `json:"routeXrayPort,omitempty"`
	OutboundTag      string                    `json:"outboundTag,omitempty"`
	BaseProfile      string                    `json:"baseProfile"`
	Clients          []TgWebProxyInboundClient `json:"clients"`
}

// TgWebProxyInboundClient is an attached client; its profile and secret live in the telemt profile store.
type TgWebProxyInboundClient struct {
	Email  string `json:"email"`
	Enable bool   `json:"enable"`
}

func parseTgWebProxySettings(raw string) (TgWebProxyInboundSettings, error) {
	var s TgWebProxyInboundSettings
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return s, fmt.Errorf("TG Web Proxy settings: %w", err)
	}
	return s, nil
}

func validateTgWebProxyInbound(db *gorm.DB, ib *model.Inbound) error {
	if !telemt.IsActive() {
		return common.NewError("TG Web Proxy inbounds need the telemt engine")
	}
	if ib.NodeID != nil {
		return common.NewError("TG Web Proxy inbounds run only on this panel")
	}
	if ib.Port != TgWebProxyPort {
		return common.NewError("TG Web Proxy listens on port 443")
	}
	var others int64
	if err := db.Model(&model.Inbound{}).Where("protocol = ? AND id <> ?", model.TgWebProxy, ib.Id).Count(&others).Error; err != nil {
		return err
	}
	if others > 0 {
		return common.NewError("only one TG Web Proxy inbound is allowed")
	}
	s, err := parseTgWebProxySettings(ib.Settings)
	if err != nil {
		return err
	}
	if err := tgwebproxy.ValidateHostname(strings.TrimSpace(s.Hostname)); err != nil {
		return fmt.Errorf("hostname: %w", err)
	}
	if strings.TrimSpace(s.CertFile) == "" || strings.TrimSpace(s.KeyFile) == "" {
		return common.NewError("certificate and key files are required")
	}
	return nil
}

// localTgWebProxyInbound returns this panel's TG Web Proxy inbound, or nil when there is none.
func localTgWebProxyInbound(db *gorm.DB) (*model.Inbound, error) {
	var ib model.Inbound
	err := db.Where("protocol = ? AND node_id IS NULL", model.TgWebProxy).First(&ib).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ib, nil
}
