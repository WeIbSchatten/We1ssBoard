package runtime

import (
	"context"
	"testing"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database/model"
)

// The web-proxy is not an Xray inbound: its changes must reach the panel hook, never the Xray API.
func TestTgWebProxyChangesReachTheHook(t *testing.T) {
	calls := 0
	l := NewLocal(LocalDeps{APIPort: func() int { return 0 }, TgWebProxyChanged: func() { calls++ }})
	ib := &model.Inbound{Id: 7, Tag: "tgweb-443", Protocol: model.TgWebProxy, Enable: true, Port: 443}
	ctx := context.Background()
	steps := []func() error{
		func() error { return l.AddInbound(ctx, ib) },
		func() error { return l.UpdateInbound(ctx, ib, ib) },
		func() error { return l.AddClient(ctx, ib, model.Client{Email: "alice", Enable: false}) },
		func() error { return l.UpdateUser(ctx, ib, "alice", model.Client{Email: "alice", Enable: true}) },
		func() error { return l.DeleteUser(ctx, ib, "alice") },
		func() error { return l.DelInbound(ctx, ib) },
	}
	for i, step := range steps {
		if err := step(); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
	}
	if calls != len(steps) {
		t.Fatalf("hook called %d times, want %d", calls, len(steps))
	}
}
