package portal

import (
	"fmt"
	"testing"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database/model"
	ldaputil "github.com/WeIbSchatten/We1ssBoard/v3/internal/util/ldap"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/web/service"
)

func storedClient(t *testing.T, id int) model.ClientRecord {
	t.Helper()
	var rec model.ClientRecord
	if err := database.GetDB().First(&rec, id).Error; err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestMarkDirectory(t *testing.T) {
	initPortalDB(t)
	svc := New(&service.SettingService{})
	dir := addClient(t, "Ivanov", "")
	plain := addClient(t, "plain", "own-pass-1")
	mark := func(users map[string]string) {
		t.Helper()
		if err := svc.MarkDirectory(users); err != nil {
			t.Fatal(err)
		}
	}
	check := func(step string, id int, managed bool, mail string) {
		t.Helper()
		rec := storedClient(t, id)
		if rec.DirectoryManaged != managed || rec.DirectoryEmail != mail {
			t.Fatalf("%s: %s managed=%v mail=%q, want %v %q", step, rec.Email, rec.DirectoryManaged, rec.DirectoryEmail, managed, mail)
		}
	}

	mark(map[string]string{"ivanov": "ivanov@corp.example"})
	check("first sync", dir.Id, true, "ivanov@corp.example")
	check("first sync", plain.Id, false, "")

	mark(map[string]string{"someone": "x@corp.example"})
	check("left the directory", dir.Id, true, "ivanov@corp.example")

	if _, err := svc.IssueTemporaryPassword(dir.Id); err != nil {
		t.Fatal(err)
	}
	check("temporary password", dir.Id, true, "ivanov@corp.example")

	mark(map[string]string{"ivanov": ""})
	check("address removed", dir.Id, true, "")

	mark(map[string]string{"ivanov": "ivanov@corp.example"})
	if err := svc.ClearDirectory(dir.Id); err != nil {
		t.Fatal(err)
	}
	check("cleared by the admin", dir.Id, false, "")
}

func TestAuthenticate_LDAPMarksDirectory(t *testing.T) {
	initPortalDB(t)
	dir := addClient(t, "dir.user", "")
	own := addClient(t, "own.user", "own-pass-1")
	setSetting(t, "ldapEnable", "true")
	svc := New(&service.SettingService{})
	svc.LdapAuth = func(ldaputil.Config, string, string) (bool, error) { return true, nil }

	rec, _, err := svc.Authenticate("dir.user", "dir-pass")
	if err != nil || !rec.DirectoryManaged {
		t.Fatalf("directory login: rec=%+v err=%v, want a marked client", rec, err)
	}
	if !storedClient(t, dir.Id).DirectoryManaged {
		t.Fatal("the mark of a directory login was not stored")
	}
	if _, _, err := svc.Authenticate("own.user", "own-pass-1"); err != nil {
		t.Fatal(err)
	}
	if storedClient(t, own.Id).DirectoryManaged {
		t.Fatal("a login with the client's own password marked it as a directory client")
	}
}

func restrict(t *testing.T, svc *Service, login string) {
	t.Helper()
	if err := svc.MarkDirectory(map[string]string{login: ""}); err != nil {
		t.Fatal(err)
	}
	setSetting(t, "portalRestrictDirectory", "true")
}

func TestRestricted(t *testing.T) {
	for _, tc := range []struct {
		name                string
		directory, switchOn bool
		want                bool
	}{
		{"directory client, switch on", true, true, true},
		{"directory client, switch off", true, false, false},
		{"ordinary client, switch on", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			initPortalDB(t)
			svc := New(&service.SettingService{})
			rec := addClient(t, "user", "")
			if tc.directory {
				if err := svc.MarkDirectory(map[string]string{"user": ""}); err != nil {
					t.Fatal(err)
				}
			}
			setSetting(t, "portalRestrictDirectory", fmt.Sprint(tc.switchOn))
			stored := storedClient(t, rec.Id)
			if got, err := svc.Restricted(&stored); err != nil || got != tc.want {
				t.Fatalf("Restricted = %v, %v; want %v", got, err, tc.want)
			}
			if got, err := svc.RestrictedSubID(rec.SubID); err != nil || got != tc.want {
				t.Fatalf("RestrictedSubID = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func TestHiddenBySubID_RestrictedClient(t *testing.T) {
	f := newKeysFixture(t)
	neighbour := &model.ClientRecord{Email: "d.volkov", SubID: f.client.SubID, Enable: true}
	if err := database.GetDB().Create(neighbour).Error; err != nil {
		t.Fatal(err)
	}
	for _, ib := range []*model.Inbound{f.a, f.b} {
		attach(t, neighbour.Id, ib.Id, 0)
	}
	key := Key{f.a.Id, 0}
	for _, id := range []int{f.client.Id, neighbour.Id} {
		if err := f.svc.ReplaceHidden(id, []Key{key}); err != nil {
			t.Fatal(err)
		}
	}
	restrict(t, f.svc, "a.smirnova")

	set, err := f.svc.HiddenBySubID(f.client.SubID)
	if err != nil {
		t.Fatal(err)
	}
	if len(set) != 0 {
		t.Fatalf("set = %v: nobody on a restricted subscription can manage keys, so none stay hidden", set)
	}

	if err := f.svc.ClearDirectory(f.client.Id); err != nil {
		t.Fatal(err)
	}
	if set, _ = f.svc.HiddenBySubID(f.client.SubID); !set.Has("a.smirnova", key) || !set.Has("d.volkov", key) {
		t.Fatalf("set = %v: the hidden keys did not return once the restriction was lifted", set)
	}
}
