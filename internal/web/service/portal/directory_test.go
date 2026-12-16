package portal

import (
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
