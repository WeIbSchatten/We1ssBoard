package job

import (
	"testing"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/mtproto"
)

// Client deltas always count; an inbound total only when Xray's bridge did not already count it.
func TestFoldSidecarTraffic(t *testing.T) {
	deltas := []mtproto.Traffic{
		{Tag: "mtp-8443", Email: "bob", Up: 5, Down: 7},
		{Tag: "tgweb-443", Email: "alice", Up: 50, Down: 60},
	}
	for name, c := range map[string]struct {
		routed   map[string]bool
		wantTags map[string][2]int64
	}{
		"direct": {map[string]bool{}, map[string][2]int64{"mtp-8443": {5, 7}, "tgweb-443": {50, 60}}},
		"routed": {map[string]bool{"tgweb-443": true}, map[string][2]int64{"mtp-8443": {5, 7}}},
	} {
		t.Run(name, func(t *testing.T) {
			inbounds, clients := foldSidecarTraffic(deltas, c.routed)
			if len(clients) != 2 || clients[1].Email != "alice" || clients[1].Up != 50 || clients[1].Down != 60 {
				t.Fatalf("client traffic = %+v, want bob and alice", clients)
			}
			got := map[string][2]int64{}
			for _, tr := range inbounds {
				if !tr.IsInbound {
					t.Fatalf("inbound total %+v not marked IsInbound", tr)
				}
				got[tr.Tag] = [2]int64{tr.Up, tr.Down}
			}
			if len(got) != len(c.wantTags) {
				t.Fatalf("inbound totals %v, want %v", got, c.wantTags)
			}
			for tag, v := range c.wantTags {
				if got[tag] != v {
					t.Fatalf("inbound totals %v, want %v", got, c.wantTags)
				}
			}
		})
	}
}
