package sub

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database/model"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/web/service"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/web/service/portal"
)

func turnRestrictionOn(t *testing.T) {
	t.Helper()
	if err := database.GetDB().Create(&model.Setting{Key: "portalRestrictDirectory", Value: "true"}).Error; err != nil {
		t.Fatal(err)
	}
}

// restrictClient marks the client as a directory one and turns the restriction on.
func restrictClient(t *testing.T, email string) {
	t.Helper()
	if err := portal.New(&service.SettingService{}).MarkDirectory(map[string]string{email: ""}); err != nil {
		t.Fatal(err)
	}
	turnRestrictionOn(t)
}

// Every public route, with the selectors that branch off before the usual HWID gate.
func publicSubPaths(e portalEnv, subID string) []string {
	var out []string
	for _, base := range []string{e.ctrl.sub.subPath, e.ctrl.sub.subJsonPath, e.ctrl.sub.subClashPath, subMihomoPath, subClashLegacyPath} {
		for _, query := range []string{"", "?html=1", "?format=info", "?view=raw"} {
			out = append(out, base+subID+query)
		}
	}
	return append(out, e.ctrl.sub.subPath+subID+"/hwid-status")
}

func TestRestrictedClient_PublicRoutesLookUnknown(t *testing.T) {
	oldDistFS := distFS
	distFS = testDistFS
	t.Cleanup(func() { distFS = oldDistFS })
	env := newPortalEnv(t, true)
	paths, unknownPaths := publicSubPaths(env, "s1"), publicSubPaths(env, "no-such-sub")
	for _, path := range paths {
		if w := env.do(portalReq{method: "GET", path: path}); w.Code != http.StatusOK {
			t.Fatalf("before the restriction GET %s = %d, want 200", path, w.Code)
		}
	}
	restrictClient(t, "a.smirnova")
	for i, path := range paths {
		for _, method := range []string{"GET", "HEAD"} {
			got := env.do(portalReq{method: method, path: path})
			unknown := env.do(portalReq{method: method, path: unknownPaths[i]})
			if got.Code != unknown.Code || got.Body.String() != unknown.Body.String() || !reflect.DeepEqual(got.Header(), unknown.Header()) {
				t.Errorf("%s %s = %d %v %q, unknown subId = %d %v %q", method, path,
					got.Code, got.Header(), got.Body, unknown.Code, unknown.Header(), unknown.Body)
			}
		}
	}
}

func TestOrdinaryClient_KeepsLinkWhileRestrictionIsOn(t *testing.T) {
	env := newPortalEnv(t, true)
	before := env.do(portalReq{method: "GET", path: "/sub/s1"})
	turnRestrictionOn(t)
	after := env.do(portalReq{method: "GET", path: "/sub/s1"})
	if after.Code != http.StatusOK || after.Body.String() != before.Body.String() {
		t.Fatalf("ordinary client = %d %q, before %d %q", after.Code, after.Body, before.Code, before.Body)
	}
}

func TestRestrictedClient_SharedSubIDStaysClosed(t *testing.T) {
	env := newPortalEnv(t, true)
	if err := database.GetDB().Create(&model.ClientRecord{Email: "d.volkov", SubID: "s1", Enable: true}).Error; err != nil {
		t.Fatal(err)
	}
	restrictClient(t, "d.volkov")
	if w := env.do(portalReq{method: "GET", path: "/sub/s1"}); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "://") {
		t.Fatalf("shared subscription = %d %q, want an empty 404", w.Code, w.Body)
	}
}
