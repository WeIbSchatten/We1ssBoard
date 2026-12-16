package service

import (
	"path/filepath"
	"testing"

	"gorm.io/gorm"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database/dbtest"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database/model"
)

// On PostgreSQL the client can change its access between the sync's read and its write.
func TestSyncInbound_KeepsPortalAccessChangedMeanwhile(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "we1ssboard.db"))
	db := database.GetDB()
	ib := &model.Inbound{Tag: "vless-portal", Enable: true, Port: 20003, Protocol: model.VLESS}
	if err := db.Create(ib).Error; err != nil {
		t.Fatal(err)
	}
	svc := ClientService{}
	client := model.Client{Email: "a.smirnova", ID: "ce8d33df-3a64-4f10-8f9b-91c3a8e0c005", Enable: true}
	if err := svc.SyncInbound(nil, ib.Id, []model.Client{client}); err != nil {
		t.Fatal(err)
	}

	changed := false
	const hook = "test:portal_write"
	err := db.Callback().Update().Before("gorm:update").Register(hook, func(tx *gorm.DB) {
		if changed || tx.Statement.Table != "clients" {
			return
		}
		changed = true
		tx.AddError(tx.Session(&gorm.Session{NewDB: true}).Exec(
			"UPDATE clients SET portal_2fa_method = 'totp', portal_2fa_secret = 's', portal_2fa_last_step = 7, portal_session_epoch = 5, portal_password_hash = 'h', directory_email = 'a@corp.example'").Error)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Callback().Update().Remove(hook) })

	client.TotalGB = 1 << 30
	if err := svc.SyncInbound(nil, ib.Id, []model.Client{client}); err != nil {
		t.Fatal(err)
	}
	var row model.ClientRecord
	if err := db.Where("email = ?", client.Email).First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if !changed || row.TotalGB != 1<<30 {
		t.Fatalf("the sync wrote nothing: changed %v, totalGB %d", changed, row.TotalGB)
	}
	if row.Portal2faMethod != "totp" || row.Portal2faSecret != "s" || row.Portal2faLastStep != 7 ||
		row.PortalSessionEpoch != 5 || row.PortalPasswordHash != "h" || row.DirectoryEmail != "a@corp.example" {
		t.Fatalf("the sync put old portal access back: %+v", row)
	}
}
