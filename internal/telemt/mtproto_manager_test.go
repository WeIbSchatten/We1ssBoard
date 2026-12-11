package telemt

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/mtproto"
)

type fakeProc struct{ running bool }

func (p *fakeProc) Start() error     { p.running = true; return nil }
func (p *fakeProc) Stop() error      { p.running = false; return nil }
func (p *fakeProc) IsRunning() bool  { return p.running }
func (p *fakeProc) LastLine() string { return "" }

type fakeAPIClient struct {
	mu      sync.Mutex
	calls   []string
	octets  map[string]Octets
	failAll bool
}

func (f *fakeAPIClient) record(c string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c)
	if f.failAll {
		return &apiError{status: 500, Code: "internal"}
	}
	return nil
}

func (f *fakeAPIClient) UpsertUser(_ context.Context, u User) error {
	state := "on"
	if !u.Enabled {
		state = "off"
	}
	return f.record("upsert " + u.Name + " " + state)
}

func (f *fakeAPIClient) DeleteUser(_ context.Context, name string) error {
	return f.record("delete " + name)
}

func (f *fakeAPIClient) ResetQuota(_ context.Context, name string) error {
	return f.record("reset " + name)
}

func (f *fakeAPIClient) UserOctets(context.Context, string) (map[string]Octets, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.octets, nil
}

type rig struct {
	m       *MTProtoEngine
	started []string
	procs   []*fakeProc
	api     *fakeAPIClient
	dir     string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{api: &fakeAPIClient{}, dir: t.TempDir()}
	r.m = newMTProtoEngine(r.dir,
		func(cfgPath, _ string) (sidecar, error) {
			r.started = append(r.started, filepath.Base(cfgPath))
			p := &fakeProc{}
			r.procs = append(r.procs, p)
			return p, p.Start()
		},
		func(int, string) apiClient { return r.api })
	return r
}

func inbound(id, port int, clients ...mtproto.SecretEntry) mtproto.Instance {
	return mtproto.Instance{Id: id, Tag: "in-" + string(rune('a'+id)), Port: port, Secrets: clients}
}

func client(name, key string) mtproto.SecretEntry {
	return mtproto.SecretEntry{Name: name, Secret: eeSecret(key, "example.com")}
}

func TestEnsureStartsOneProcessPerInbound(t *testing.T) {
	r := newRig(t)
	r.m.Reconcile([]mtproto.Instance{inbound(1, 443, client("alice", key1)), inbound(2, 8443, client("bob", key2))})
	slices.Sort(r.started)
	if !slices.Equal(r.started, []string{"mtproto-1.toml", "mtproto-2.toml"}) {
		t.Fatalf("started = %v, want one config per inbound", r.started)
	}
	if _, err := os.Stat(filepath.Join(r.dir, "mtproto-1.toml")); err != nil {
		t.Fatalf("config for inbound 1 not written: %v", err)
	}
	if !r.m.HasRunning() {
		t.Fatal("HasRunning() = false after starting two inbounds")
	}
}

// A client disabled, expired or over quota in the panel must leave telemt without dropping the others.
func TestSecretsOnlyChangeUsesTheAPI(t *testing.T) {
	r := newRig(t)
	if err := r.m.Ensure(inbound(1, 443, client("alice", key1), client("bob", key2))); err != nil {
		t.Fatal(err)
	}
	if err := r.m.Ensure(inbound(1, 443, client("alice", key1))); err != nil {
		t.Fatal(err)
	}
	if len(r.started) != 1 {
		t.Fatalf("started %d processes, want the first one kept running", len(r.started))
	}
	if !slices.Contains(r.api.calls, "delete bob") || !slices.Contains(r.api.calls, "upsert alice on") {
		t.Fatalf("API calls = %v, want bob deleted and alice upserted", r.api.calls)
	}
}

func TestFailedLiveUpdateRestarts(t *testing.T) {
	r := newRig(t)
	_ = r.m.Ensure(inbound(1, 443, client("alice", key1), client("bob", key2)))
	r.api.failAll = true
	_ = r.m.Ensure(inbound(1, 443, client("alice", key1)))
	if len(r.started) != 2 || r.procs[0].running {
		t.Fatalf("after a failed live update: started=%d first running=%v, want a restart", len(r.started), r.procs[0].running)
	}
}

func TestStructuralChangeRestarts(t *testing.T) {
	r := newRig(t)
	_ = r.m.Ensure(inbound(1, 443, client("alice", key1)))
	_ = r.m.Ensure(inbound(1, 8443, client("alice", key1)))
	if len(r.started) != 2 || r.procs[0].running || !r.procs[1].running {
		t.Fatalf("port change: started=%d, want the old process stopped and a new one running", len(r.started))
	}
}

func TestCollectTrafficReturnsDeltas(t *testing.T) {
	r := newRig(t)
	_ = r.m.Ensure(inbound(1, 443, client("a@x", key1)))
	r.api.octets = map[string]Octets{"a_x-bd39e6fe": {Up: 100, Down: 200, Connections: 1}}
	if deltas, _ := r.m.CollectTraffic(); len(deltas) != 0 {
		t.Fatalf("first scrape returned deltas %+v, want only a baseline", deltas)
	}
	r.api.octets = map[string]Octets{"a_x-bd39e6fe": {Up: 150, Down: 260, Connections: 1}}
	deltas, online := r.m.CollectTraffic()
	want := mtproto.Traffic{Tag: "in-b", Email: "a@x", Up: 50, Down: 60}
	if len(deltas) != 1 || deltas[0] != want {
		t.Fatalf("deltas = %+v, want [%+v]", deltas, want)
	}
	if !slices.Equal(online, []string{"a@x"}) {
		t.Fatalf("online = %v, want [a@x]", online)
	}
}

func TestResetQuotaCallsTheAPI(t *testing.T) {
	r := newRig(t)
	_ = r.m.Ensure(inbound(1, 443, client("a@x", key1)))
	r.m.ResetQuota("a@x")
	if !slices.Contains(r.api.calls, "reset a_x-bd39e6fe") {
		t.Fatalf("API calls = %v, want a quota reset for a_x-bd39e6fe", r.api.calls)
	}
}

func TestRemoveStopsAndDeletesConfig(t *testing.T) {
	r := newRig(t)
	_ = r.m.Ensure(inbound(1, 443, client("alice", key1)))
	r.m.Remove(1)
	if r.procs[0].running || r.m.HasRunning() {
		t.Fatal("process still running after Remove")
	}
	if _, err := os.Stat(filepath.Join(r.dir, "mtproto-1.toml")); !os.IsNotExist(err) {
		t.Fatalf("config left behind after Remove: %v", err)
	}
}
