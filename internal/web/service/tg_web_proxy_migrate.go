package service

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"gorm.io/gorm"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database/model"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/mtproto"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/tgwebproxy"
)

const telemtWebMigration = "TelemtWebSettingsToInbound"

// MigrateTelemtWebSettings turns the first telemt build's telemtWeb* settings into the TG Web Proxy inbound, once.
func MigrateTelemtWebSettings() error {
	db := database.GetDB()
	admin, err := adminUserID(db)
	if err != nil {
		return err
	}
	// 1.12.0 created the inbound without an owner, which hid it from the admin's Inbounds list.
	if err := db.Model(&model.Inbound{}).Where("protocol = ? AND user_id = ?", model.TgWebProxy, 0).
		Update("user_id", admin).Error; err != nil {
		return err
	}
	var done int64
	if err := db.Model(&model.HistoryOfSeeders{}).Where("seeder_name = ?", telemtWebMigration).Count(&done).Error; err != nil {
		return err
	}
	if done > 0 {
		return nil
	}
	var rows []model.Setting
	if err := db.Where("key LIKE ?", "telemtWeb%").Find(&rows).Error; err != nil {
		return err
	}
	old := make(map[string]string, len(rows))
	for _, r := range rows {
		old[r.Key] = strings.TrimSpace(r.Value)
	}
	existing, err := localTgWebProxyInbound(db)
	if err != nil {
		return err
	}
	var inbound *model.Inbound
	var attach []tgBindingRow
	if old["telemtWebHostname"] != "" && existing == nil {
		if inbound, err = inboundFromTelemtWeb(db, old); err != nil {
			return err
		}
		inbound.UserId = admin
		if err := tgBindingRows(db).Where("b.dedicated = ? AND b.node_id IS NULL", true).Scan(&attach).Error; err != nil {
			return err
		}
		if err := attachMigratedClients(inbound, attach); err != nil {
			return err
		}
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if inbound != nil {
			if err := tx.Create(inbound).Error; err != nil {
				return err
			}
			s, _ := parseTgWebProxySettings(inbound.Settings)
			for _, r := range attach {
				if err := tx.Create(&model.ClientInbound{ClientId: r.ClientId, InboundId: inbound.Id}).Error; err != nil {
					return err
				}
				if err := tx.Model(&model.ClientTgWebProxy{}).Where("client_id = ?", r.ClientId).
					Updates(map[string]any{"via_inbound": true, "profile_name": s.BaseProfile}).Error; err != nil {
					return err
				}
			}
		}
		if err := tx.Where("key LIKE ?", "telemtWeb%").Delete(&model.Setting{}).Error; err != nil {
			return err
		}
		return tx.Create(&model.HistoryOfSeeders{SeederName: telemtWebMigration}).Error
	}); err != nil {
		return err
	}
	if inbound != nil {
		// Xray may already run without this inbound's egress bridge.
		(&XrayService{}).SetToNeedRestart()
	}
	return nil
}

func adminUserID(db *gorm.DB) (int, error) {
	var u model.User
	if err := db.Order("id ASC").Limit(1).Find(&u).Error; err != nil {
		return 0, err
	}
	return u.Id, nil
}

func inboundFromTelemtWeb(db *gorm.DB, old map[string]string) (*model.Inbound, error) {
	s := TgWebProxyInboundSettings{
		Hostname: old["telemtWebHostname"], PublicIP: old["telemtWebPublicIP"], CertFile: old["telemtWebCertFile"],
		KeyFile: old["telemtWebKeyFile"], Carrier: old["telemtWebCarrier"], OutboundTag: old["telemtWebRouteOutbound"],
		Clients: []TgWebProxyInboundClient{},
	}
	if s.Carrier == "" {
		s.Carrier = "https"
	}
	if s.OutboundTag != "" {
		s.RouteThroughXray = true
		s.RouteXrayPort, _ = strconv.Atoi(old["telemtWebSocksPort"])
		if s.RouteXrayPort <= 0 {
			port, err := mtproto.FreeLocalPort()
			if err != nil {
				return nil, err
			}
			s.RouteXrayPort = port
		}
	}
	profiles, err := tgWebProxy().TelemtProfiles()
	if err != nil {
		return nil, err
	}
	for _, p := range profiles {
		if !tgwebproxy.IsManagedProfileName(p.Name) {
			s.BaseProfile = p.Name
			break
		}
	}
	tag := "tgweb-443"
	for i := 2; ; i++ {
		var taken int64
		if err := db.Model(&model.Inbound{}).Where("tag = ?", tag).Count(&taken).Error; err != nil {
			return nil, err
		}
		if taken == 0 {
			break
		}
		tag = fmt.Sprintf("tgweb-443-%d", i)
	}
	bs, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return &model.Inbound{
		Tag: tag, Remark: "TG Web Proxy", Enable: true, Port: TgWebProxyPort,
		Protocol: model.TgWebProxy, Settings: string(bs),
	}, nil
}

func attachMigratedClients(ib *model.Inbound, rows []tgBindingRow) error {
	s, err := parseTgWebProxySettings(ib.Settings)
	if err != nil {
		return err
	}
	for _, r := range rows {
		s.Clients = append(s.Clients, TgWebProxyInboundClient{Email: r.Email, Enable: r.Enable})
	}
	bs, err := json.Marshal(s)
	if err != nil {
		return err
	}
	ib.Settings = string(bs)
	return nil
}
