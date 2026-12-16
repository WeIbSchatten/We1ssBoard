package ldaputil

import (
	"maps"
	"testing"

	"github.com/go-ldap/ldap/v3"
)

func TestTLSConfig_InsecureSkipVerifyPropagates(t *testing.T) {
	cases := []struct {
		name string
		skip bool
		want bool
	}{
		{"default verifies", false, false},
		{"skip flows through", true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := tlsConfig(Config{InsecureSkipVerify: c.skip})
			if got.InsecureSkipVerify != c.want {
				t.Fatalf("InsecureSkipVerify = %v, want %v", got.InsecureSkipVerify, c.want)
			}
		})
	}
}

func TestUsersFromEntries(t *testing.T) {
	cfg := Config{UserAttr: "uid", MailAttr: "mail", FlagField: "vpn", TruthyVals: []string{"yes"}}
	got := usersFromEntries(cfg, []*ldap.Entry{
		ldap.NewEntry("cn=a", map[string][]string{"uid": {"ivanov"}, "mail": {"ivanov@corp.example"}, "vpn": {"yes"}}),
		ldap.NewEntry("cn=b", map[string][]string{"uid": {"petrov"}, "vpn": {"no"}}),
		ldap.NewEntry("cn=c", map[string][]string{"mail": {"nologin@corp.example"}, "vpn": {"yes"}}),
	})
	want := map[string]User{"ivanov": {Enabled: true, Mail: "ivanov@corp.example"}, "petrov": {}}
	if !maps.Equal(got, want) {
		t.Fatalf("users = %v, want %v", got, want)
	}
}
