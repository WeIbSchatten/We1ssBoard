package service

import (
	"context"
	"encoding/json"
	"fmt"

	"gorm.io/gorm"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database/model"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/telemt"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/tgwebproxy"
)

const defaultBaseProfile = "default"

// reconcileInboundBindings makes every client attached to the TG Web Proxy inbound hold a dedicated binding on its base profile.
func reconcileInboundBindings(ctx context.Context, db *gorm.DB) error {
	ib, err := localTgWebProxyInbound(db)
	if err != nil {
		return err
	}
	if ib == nil {
		return db.Where("via_inbound = ?", true).Delete(&model.ClientTgWebProxy{}).Error
	}
	s, err := parseTgWebProxySettings(ib.Settings)
	if err != nil {
		return err
	}
	if s.BaseProfile == "" && telemt.IsActive() {
		if s.BaseProfile, err = ensureBaseProfile(ctx); err != nil {
			return err
		}
		if err := storeBaseProfile(db, ib, s.BaseProfile); err != nil {
			return err
		}
	}
	attached := db.Model(&model.ClientInbound{}).Select("client_id").Where("inbound_id = ?", ib.Id)
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("via_inbound = ? AND client_id NOT IN (?)", true, attached).Delete(&model.ClientTgWebProxy{}).Error; err != nil {
			return err
		}
		if s.BaseProfile == "" {
			return nil
		}
		var ids []int
		if err := tx.Model(&model.ClientInbound{}).Where("inbound_id = ?", ib.Id).Pluck("client_id", &ids).Error; err != nil {
			return err
		}
		for _, id := range ids {
			var row model.ClientTgWebProxy
			if err := tx.Where("client_id = ?", id).Limit(1).Find(&row).Error; err != nil {
				return err
			}
			row.ClientId, row.ProfileName, row.Dedicated, row.NodeId, row.ViaInbound = id, s.BaseProfile, true, nil, true
			if err := tx.Save(&row).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// ensureBaseProfile returns an ordinary profile to clone dedicated ones from, creating "default" on an empty store.
func ensureBaseProfile(ctx context.Context) (string, error) {
	snap, err := tgWebProxy().Snapshot(ctx)
	if err != nil {
		return "", err
	}
	for _, p := range snap.Profiles {
		if !tgwebproxy.IsManagedProfileName(p.Name) {
			return p.Name, nil
		}
	}
	secret, err := tgwebproxy.NewProfileSecret()
	if err != nil {
		return "", err
	}
	profile := tgwebproxy.RelayProfile{Name: defaultBaseProfile, Secret: secret, Backend: fmt.Sprintf("127.0.0.1:%d", tgwebproxy.StockBackendPort)}
	if _, err := tgWebProxy().AddProfile(ctx, profile); err != nil {
		return "", err
	}
	return defaultBaseProfile, nil
}

func storeBaseProfile(db *gorm.DB, ib *model.Inbound, name string) error {
	var raw map[string]any
	if err := json.Unmarshal([]byte(ib.Settings), &raw); err != nil {
		return err
	}
	raw["baseProfile"] = name
	bs, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	ib.Settings = string(bs)
	return db.Model(ib).Update("settings", ib.Settings).Error
}
