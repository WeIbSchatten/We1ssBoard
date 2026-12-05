package service

import (
	"testing"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/util/json_util"
)

// A core pinned below 26.9.9 refuses a config holding a udphop mask ("unknown config id:
// udphop") and Xray does not start at all; it hops on quicParams.udpHop instead.
func TestUDPHopHealsFollowTheCoreVersion(t *testing.T) {
	const template = `[{"protocol":"hysteria","tag":"cascade","streamSettings":{"network":"hysteria","finalmask":{"udp":[{"type":"salamander","settings":{"password":"p"}},{"type":"udphop","settings":{"mode":"intervalLocal,intervalRemote","interval":"25-35","remotePorts":"20000-30000"}}]}}}]`
	const legacy = `[{"protocol":"hysteria","streamSettings":{"finalmask":{"quicParams":{"udpHop":{"interval":"25-35","ports":"20000-30000"}},"udp":[{"settings":{"password":"p"},"type":"salamander"}]},"network":"hysteria"},"tag":"cascade"}]`
	const legacyKey = `[{"protocol":"hysteria","tag":"cascade","streamSettings":{"network":"hysteria","finalmask":{"quicParams":{"udpHop":{"ports":"20000-30000","interval":"25-35"}}}}}]`
	const upgraded = `[{"protocol":"hysteria","streamSettings":{"finalmask":{"udp":[{"settings":{"interval":"25-35","mode":"intervalLocal,intervalRemote","remotePorts":"20000-30000"},"type":"udphop"}]},"network":"hysteria"},"tag":"cascade"}]`

	tests := []struct {
		name    string
		version string
		in      string
		want    string
	}{
		{"an old core gets the mask back as the legacy key", "26.7.28", template, legacy},
		{"an old core keeps a legacy key as it is", "26.7.28", legacyKey, legacyKey},
		{"the first core with the mask keeps it", "26.9.9", template, template},
		{"a newer core keeps it", "26.10.21", template, template},
		{"an unknown core is treated as current", "Unknown", template, template},
		{"a current core still upgrades the legacy key", "26.10.21", legacyKey, upgraded},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := healOutboundStreams(json_util.RawMessage(tc.in), udpHopHealsFor(tc.version)...)
			if string(got) != tc.want {
				t.Fatalf("core %s outbounds\n got: %s\nwant: %s", tc.version, got, tc.want)
			}
		})
	}
}
