package telemt

import (
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/mtproto"
)

const (
	key1 = "0123456789abcdef0123456789abcdef"
	key2 = "fedcba9876543210fedcba9876543210"
)

func eeSecret(key, domain string) string { return "ee" + key + hex.EncodeToString([]byte(domain)) }

// telemt only accepts [A-Za-z0-9_.-] names; a client email must still map to one stable user.
func TestUserName(t *testing.T) {
	tests := []struct{ email, want string }{
		{"alice", "alice"},
		{"a@x", "a_x-bd39e6fe"},
		{"bob@example.com", "bob_example.com-5ff860bf"},
		{strings.Repeat("z", 70), strings.Repeat("z", 55) + "-de12288a"},
	}
	for _, tc := range tests {
		if got := UserName(tc.email); got != tc.want {
			t.Errorf("UserName(%q) = %q, want %q", tc.email, got, tc.want)
		}
		if len(UserName(tc.email)) > 64 {
			t.Errorf("UserName(%q) longer than 64", tc.email)
		}
	}
}

func TestSplitFakeTLSSecret(t *testing.T) {
	key, domain, err := SplitFakeTLSSecret(eeSecret(key1, "example.com"))
	if err != nil || key != key1 || domain != "example.com" {
		t.Fatalf("SplitFakeTLSSecret = %q, %q, %v; want %q, example.com, nil", key, domain, err, key1)
	}
	for _, bad := range []string{"dd" + key1, key1, "ee" + key1[:20], "ee" + key1 + "zz"} {
		if _, _, err := SplitFakeTLSSecret(bad); err == nil {
			t.Errorf("SplitFakeTLSSecret(%q) accepted a secret without a FakeTLS domain", bad)
		}
	}
}

func TestRenderMTProto(t *testing.T) {
	inst := mtproto.Instance{
		Id: 7, Tag: "in-mtp", Port: 8443,
		Secrets: []mtproto.SecretEntry{
			{Name: "bob@example.com", Secret: eeSecret(key2, "example.com")},
			{
				Name: "alice", Secret: eeSecret(key1, "example.com"), AdTag: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				QuotaBytes: 5368709120, ExpiresUnix: 1767225600, MaxIPs: 2,
			},
		},
		RouteThroughXray: true, XrayRoutePort: 31555,
	}
	got, err := RenderMTProto(inst, 41001, 41002, "secret-token", "/etc/we1ssboard/telemt")
	if err != nil {
		t.Fatalf("RenderMTProto: %v", err)
	}
	const want = `[general]
use_middle_proxy = true

[general.modes]
classic = false
secure = false
tls = true

[server]
port = 8443
metrics_listen = "127.0.0.1:41002"

[[server.listeners]]
ip = "0.0.0.0"

[server.api]
enabled = true
listen = "127.0.0.1:41001"
whitelist = ["127.0.0.1/32", "::1/128"]
auth_header = "secret-token"

[censorship]
tls_domain = "example.com"
mask = true
tls_front_dir = "/etc/we1ssboard/telemt/tlsfront"

[access.users]
"alice" = "0123456789abcdef0123456789abcdef"
"bob_example.com-5ff860bf" = "fedcba9876543210fedcba9876543210"

[access.user_ad_tags]
"alice" = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

[access.user_data_quota]
"alice" = 5368709120

[access.user_expirations]
"alice" = "2026-01-01T00:00:00Z"

[access.user_max_unique_ips]
"alice" = 2

[[upstreams]]
type = "socks5"
address = "127.0.0.1:31555"
`
	if got != want {
		t.Fatalf("rendered config\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestRenderMTProtoDirectWithoutAdTags(t *testing.T) {
	inst := mtproto.Instance{
		Id: 1, Listen: "10.0.0.5", Port: 443,
		Secrets: []mtproto.SecretEntry{{Name: "alice", Secret: eeSecret(key1, "example.com")}},
	}
	got, err := RenderMTProto(inst, 1, 2, "t", "/s")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"use_middle_proxy = false\n", "ip = \"10.0.0.5\"\n", "[[upstreams]]\ntype = \"direct\"\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered config lacks %q:\n%s", want, got)
		}
	}
	for _, absent := range []string{"[access.user_ad_tags]", "[access.user_data_quota]", "[access.user_expirations]"} {
		if strings.Contains(got, absent) {
			t.Errorf("rendered config has empty section %s", absent)
		}
	}
}

// Older inbounds can hold clients on different FakeTLS domains; every one must keep working.
func TestRenderMTProtoMixedDomains(t *testing.T) {
	inst := mtproto.Instance{Id: 1, Port: 443, Secrets: []mtproto.SecretEntry{
		{Name: "alice", Secret: eeSecret(key1, "a.com")},
		{Name: "bob", Secret: eeSecret(key2, "b.com")},
	}}
	got, err := RenderMTProto(inst, 1, 2, "t", "/s")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "tls_domain = \"a.com\"\ntls_domains = [\"b.com\"]\n") {
		t.Fatalf("rendered config does not serve both domains:\n%s", got)
	}
}

// Runs only with TELEMT_E2E_BINARY: the rendered config must be one the real telemt starts with.
func TestRenderedConfigStarts(t *testing.T) {
	bin := os.Getenv("TELEMT_E2E_BINARY")
	if bin == "" {
		t.Skip("TELEMT_E2E_BINARY not set")
	}
	ports := freePorts(t, 3)
	dir := t.TempDir()
	inst := mtproto.Instance{
		Id: 1, Listen: "127.0.0.1", Port: ports[0],
		Secrets: []mtproto.SecretEntry{{Name: "a@x", Secret: eeSecret(key1, "example.com")}},
	}
	cfg, err := RenderMTProto(inst, ports[1], ports[2], "e2e", dir)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "telemt.toml")
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, path)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/v1/health", ports[1]), nil)
		req.Header.Set("Authorization", "e2e")
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("telemt did not answer /v1/health within 5s")
}

func freePorts(t *testing.T, n int) []int {
	t.Helper()
	ports := make([]int, 0, n)
	for range n {
		p, err := mtproto.FreeLocalPort()
		if err != nil {
			t.Fatal(err)
		}
		ports = append(ports, p)
	}
	return ports
}
