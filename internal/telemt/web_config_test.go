package telemt

import (
	"strings"
	"testing"
)

func TestRenderWeb(t *testing.T) {
	in := WebInput{
		Hostname: "proxy.example.com", PublicIP: "203.0.113.5",
		ListenPort: 42001, APIPort: 42002, MetricsPort: 42003, APIAuth: "tok",
		DecoyUpstream: "http://127.0.0.1:41000", StateDir: "/etc/we1ssboard/telemt", Carrier: "https",
		Profiles: []WebProfile{
			{Name: "default", Secret: key1},
			{Name: "fb:alice", Secret: "dd" + key2, MaxSessions: 8, MaxStreamsPerSession: 16},
		},
		SocksPort: 31777,
	}
	got, err := RenderWeb(in)
	if err != nil {
		t.Fatal(err)
	}
	const want = `[general]
use_middle_proxy = false

[general.modes]
classic = true
secure = true
tls = false

[server]
metrics_listen = "127.0.0.1:42003"

[[server.listeners]]
ip = "127.0.0.1"
port = 42001
transport = "web"
web_trusted_proxy_cidrs = ["127.0.0.1/32", "::1/128"]

[server.api]
enabled = true
listen = "127.0.0.1:42002"
whitelist = ["127.0.0.1/32", "::1/128"]
auth_header = "tok"

[censorship]
tls_front_dir = "/etc/we1ssboard/telemt/tlsfront"

[access.users]
"default" = "0123456789abcdef0123456789abcdef"
"fb_alice-6629959d" = "fedcba9876543210fedcba9876543210"

[web]
enabled = true
carrier = "https"

[[web.vhosts]]
host = "proxy.example.com"
public_addr = "203.0.113.5:443"

[web.vhosts.decoy]
mode = "http_upstream"
upstream = "http://127.0.0.1:41000"

[[web.vhosts.profiles]]
user = "default"
secret_mode = "plain"

[[web.vhosts.profiles]]
user = "fb_alice-6629959d"
secret_mode = "dd"
max_sessions = 8
max_streams_per_session = 16

[[upstreams]]
type = "socks5"
address = "127.0.0.1:31777"
`
	if got != want {
		t.Fatalf("rendered config\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

// WEB carries plain and dd secrets only; an ee profile would make telemt refuse the whole config.
func TestRenderWebRejectsEESecret(t *testing.T) {
	_, err := RenderWeb(WebInput{
		Hostname: "p.example.com", PublicIP: "203.0.113.5", DecoyUpstream: "http://127.0.0.1:41000", StateDir: "/s",
		Profiles: []WebProfile{{Name: "bad", Secret: eeSecret(key1, "example.com")}},
	})
	if err == nil || !strings.Contains(err.Error(), `"bad"`) {
		t.Fatalf("RenderWeb error = %v, want one naming profile \"bad\"", err)
	}
}
