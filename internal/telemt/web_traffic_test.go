package telemt

import (
	"slices"
	"strings"
	"testing"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/mtproto"
)

type webTrafficRig struct {
	w   *WebEngine
	api *fakeAPIClient
}

func newWebTrafficRig(t *testing.T, profiles ...WebProfile) *webTrafficRig {
	t.Helper()
	r := &webTrafficRig{api: &fakeAPIClient{}}
	r.w = newWebEngine(t.TempDir(), func(string, string) (sidecar, error) { return &fakeProc{running: true}, nil },
		func(int, string) apiClient { return r.api })
	certFile, keyFile := writeCert(t, t.TempDir(), 1)
	in := WebInput{
		Hostname: "proxy.example.com", PublicIP: "203.0.113.5", DecoyUpstream: "http://127.0.0.1:41000",
		Tag: "tgweb-443", Profiles: profiles,
	}
	if err := r.w.Apply(in, FrontendConfig{Addr: "127.0.0.1:0", CertFile: certFile, KeyFile: keyFile}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.w.Stop)
	return r
}

func (r *webTrafficRig) scrape(octets map[string]Octets) ([]mtproto.Traffic, []string) {
	r.api.mu.Lock()
	r.api.octets = octets
	r.api.mu.Unlock()
	return r.w.CollectTraffic()
}

func TestWebTrafficDeltas(t *testing.T) {
	r := newWebTrafficRig(t, WebProfile{Name: "fb:alice", Secret: key1, Email: "alice"})
	user := UserName("fb:alice")
	r.scrape(map[string]Octets{user: {Up: 100, Down: 200}})
	deltas, online := r.scrape(map[string]Octets{user: {Up: 150, Down: 260, Connections: 1}})
	want := []mtproto.Traffic{{Tag: "tgweb-443", Email: "alice", Up: 50, Down: 60}}
	if !slices.Equal(deltas, want) || !slices.Equal(online, []string{"alice"}) {
		t.Fatalf("deltas %+v online %v, want %+v and [alice]", deltas, online, want)
	}
}

// A long email gets a hashed profile name; its traffic must still land on that client.
func TestWebTrafficForHashedProfileName(t *testing.T) {
	email := strings.Repeat("a", 60) + "@example.com"
	name := "fb:" + strings.Repeat("0", 32)
	r := newWebTrafficRig(t, WebProfile{Name: name, Secret: key1, Email: email})
	r.scrape(map[string]Octets{UserName(name): {Up: 1, Down: 1}})
	deltas, _ := r.scrape(map[string]Octets{UserName(name): {Up: 11, Down: 1}})
	if len(deltas) != 1 || deltas[0].Email != email || deltas[0].Up != 10 {
		t.Fatalf("deltas %+v, want 10 bytes up for %s", deltas, email)
	}
}

func TestSharedProfileTrafficHasNoClient(t *testing.T) {
	r := newWebTrafficRig(t, WebProfile{Name: "default", Secret: key1})
	r.scrape(map[string]Octets{UserName("default"): {Up: 1}})
	if deltas, online := r.scrape(map[string]Octets{UserName("default"): {Up: 99, Connections: 2}}); len(deltas) != 0 || len(online) != 0 {
		t.Fatalf("shared profile produced client deltas %+v / online %v", deltas, online)
	}
}

// A reset in the panel must also zero telemt's own counter, or the client stays blocked.
func TestWebResetQuotaReachesTelemt(t *testing.T) {
	r := newWebTrafficRig(t, WebProfile{Name: "fb:alice", Secret: key1, Email: "alice"})
	r.w.ResetQuota("alice")
	r.w.ResetQuota("nobody")
	if !slices.Equal(r.api.calls, []string{"reset " + UserName("fb:alice")}) {
		t.Fatalf("API calls %v, want one reset for alice's profile", r.api.calls)
	}
}

func TestRenderWebWritesClientLimits(t *testing.T) {
	got, err := RenderWeb(WebInput{
		Hostname: "proxy.example.com", PublicIP: "203.0.113.5", DecoyUpstream: "http://127.0.0.1:41000",
		Profiles: []WebProfile{{Name: "fb:alice", Secret: key1, Email: "alice", QuotaBytes: 5368709120, ExpiresUnix: 1767225600}},
	})
	if err != nil {
		t.Fatal(err)
	}
	user := `"` + UserName("fb:alice") + `"`
	for _, want := range []string{
		"[access.user_data_quota]\n" + user + " = 5368709120\n",
		"[access.user_expirations]\n" + user + ` = "2026-01-01T00:00:00Z"` + "\n",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("config lacks %q:\n%s", want, got)
		}
	}
}
