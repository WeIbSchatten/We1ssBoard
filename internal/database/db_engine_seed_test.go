package database

import (
	"path/filepath"
	"testing"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database/model"
)

func engineSetting(t *testing.T) (string, bool) {
	t.Helper()
	var s model.Setting
	if err := db.Where("key = ?", "mtprotoEngine").Limit(1).Find(&s).Error; err != nil {
		t.Fatal(err)
	}
	return s.Value, s.Id != 0
}

func reopen(t *testing.T, path string, before func()) {
	t.Helper()
	if err := InitDB(path); err != nil {
		t.Fatal(err)
	}
	if before != nil {
		before()
		if err := CloseDB(); err != nil {
			t.Fatal(err)
		}
		if err := InitDB(path); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = CloseDB() })
}

// An upgrade must never move an existing panel from mtg to telemt behind the owner's back.
func TestSeedKeepsExistingInstallsOnLegacy(t *testing.T) {
	t.Run("fresh install stays on auto", func(t *testing.T) {
		reopen(t, filepath.Join(t.TempDir(), "we1ssboard.db"), nil)
		if v, ok := engineSetting(t); ok {
			t.Fatalf("fresh install stored mtprotoEngine=%q, want nothing (auto)", v)
		}
	})
	t.Run("existing install gets legacy", func(t *testing.T) {
		reopen(t, filepath.Join(t.TempDir(), "we1ssboard.db"), func() {
			db.Where("seeder_name = ?", "MtprotoEngineExplicitLegacy").Delete(&model.HistoryOfSeeders{})
		})
		if v, _ := engineSetting(t); v != "legacy" {
			t.Fatalf("existing install mtprotoEngine=%q, want legacy", v)
		}
	})
	t.Run("an explicit choice is kept", func(t *testing.T) {
		reopen(t, filepath.Join(t.TempDir(), "we1ssboard.db"), func() {
			db.Where("seeder_name = ?", "MtprotoEngineExplicitLegacy").Delete(&model.HistoryOfSeeders{})
			db.Create(&model.Setting{Key: "mtprotoEngine", Value: "telemt"})
		})
		if v, _ := engineSetting(t); v != "telemt" {
			t.Fatalf("mtprotoEngine=%q, want the stored telemt kept", v)
		}
	})
}
