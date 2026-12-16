package job

import (
	"testing"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database/model"
	ldaputil "github.com/WeIbSchatten/We1ssBoard/v3/internal/util/ldap"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/web/service"
)

// seedDirectorySync creates one inbound and the client old.user attached to it.
func seedDirectorySync(t *testing.T, inboundTags string) (*LdapSyncJob, *model.Inbound) {
	t.Helper()
	initLdapJobDB(t)
	db := database.GetDB()
	ib := &model.Inbound{
		UserId: 1, Tag: "in-1", Enable: true, Port: 42180, Protocol: model.VLESS,
		Settings: `{"clients": []}`, StreamSettings: `{"network":"tcp","security":"none"}`,
	}
	if err := db.Create(ib).Error; err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"ldapEnable": "true", "ldapAutoCreate": "true", "ldapInboundTags": inboundTags} {
		if err := db.Create(&model.Setting{Key: key, Value: value}).Error; err != nil {
			t.Fatal(err)
		}
	}
	j := NewLdapSyncJob()
	j.createClients([]model.Client{j.buildClient("old.user", 0, 0, 0)}, []int{ib.Id}, []string{ib.Tag})
	j.FetchUsers = func(ldaputil.Config) (map[string]ldaputil.User, error) {
		return map[string]ldaputil.User{
			"old.user": {Enabled: true, Mail: "old@corp.example"},
			"new.user": {Enabled: true, Mail: "new@corp.example"},
		}, nil
	}
	return j, ib
}

func directoryClient(t *testing.T, email string) model.ClientRecord {
	t.Helper()
	var rec model.ClientRecord
	if err := database.GetDB().Where("email = ?", email).First(&rec).Error; err != nil {
		t.Fatalf("client %s: %v", email, err)
	}
	return rec
}

func TestLdapSync_MarksExistingAndCreatedClients(t *testing.T) {
	j, _ := seedDirectorySync(t, "in-1")
	j.Run()
	for email, mail := range map[string]string{"old.user": "old@corp.example", "new.user": "new@corp.example"} {
		if rec := directoryClient(t, email); !rec.DirectoryManaged || rec.DirectoryEmail != mail {
			t.Errorf("%s: managed=%v mail=%q, want true %q", email, rec.DirectoryManaged, rec.DirectoryEmail, mail)
		}
	}
}

func TestLdapSync_MarksWithoutInboundTags(t *testing.T) {
	j, _ := seedDirectorySync(t, "")
	j.Run()
	if rec := directoryClient(t, "old.user"); !rec.DirectoryManaged {
		t.Fatal("old.user is not marked when no LDAP inbound tags are set")
	}
}

func TestDirectoryMarkSurvivesClientEdit(t *testing.T) {
	j, _ := seedDirectorySync(t, "in-1")
	j.Run()
	rec := directoryClient(t, "old.user")
	edited := model.Client{Email: rec.Email, SubID: rec.SubID, ID: rec.UUID, Enable: true, LimitIP: 3}
	if _, err := (&service.ClientService{}).UpdateByEmail(&service.InboundService{}, rec.Email, edited, 0); err != nil {
		t.Fatal(err)
	}
	got := directoryClient(t, "old.user")
	if got.LimitIP != 3 || !got.DirectoryManaged || got.DirectoryEmail != "old@corp.example" {
		t.Fatalf("after an edit: limitIp=%d managed=%v mail=%q, want 3 true old@corp.example", got.LimitIP, got.DirectoryManaged, got.DirectoryEmail)
	}
}
