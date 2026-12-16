package sub

import (
	"encoding/json"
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

// newRestrictablePortal adds an MTProto key to the fixture client and serves the raw body as plain text.
func newRestrictablePortal(t *testing.T) portalEnv {
	t.Helper()
	env := newPortalEnv(t, true)
	env.ctrl.sub.subEncrypt = false
	env.ctrl.sub.subProfileMode = service.SubProfileModeCustom
	env.ctrl.sub.subProfileUrl = "https://vpn.example.com/sub/{{SUB_ID}}"
	db := database.GetDB()
	ib := &model.Inbound{
		UserId: 1, Tag: "tg", Enable: true, Listen: "203.0.113.5", Port: 4603, Protocol: model.MTProto, Remark: "tg",
		Settings:       `{"clients":[{"email":"a.smirnova","subId":"s1","enable":true,"secret":"` + mtprotoTestSecret + `"}]}`,
		StreamSettings: "{}",
	}
	if err := db.Create(ib).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ClientInbound{ClientId: env.client.Id, InboundId: ib.Id}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(env.client).Update("secret", mtprotoTestSecret).Error; err != nil {
		t.Fatal(err)
	}
	return env
}

func appRequest(token, format, features string) portalReq {
	header := bearer(token)
	if features != "" {
		header["X-We1ssConnect-Features"] = features
	}
	return portalReq{method: "GET", path: "/portal/api/sub?format=" + format, header: header}
}

func TestPortalSub_Restricted(t *testing.T) {
	env := newRestrictablePortal(t)
	token := env.loginApp(t)

	ordinary := env.do(appRequest(token, "raw", "auto-only"))
	if ordinary.Code != http.StatusOK || ordinary.Header().Get("X-We1ssBoard-Policy") != "" ||
		!strings.Contains(ordinary.Body.String(), "tg://") || !strings.Contains(ordinary.Header().Get("Profile-Web-Page-Url"), "/sub/s1") {
		t.Fatalf("ordinary client = %d %v %q", ordinary.Code, ordinary.Header(), ordinary.Body)
	}

	restrictClient(t, "a.smirnova")
	for _, tc := range []struct{ format, features, code string }{
		{"raw", "", "app_update_required"},
		{"json", "", "app_update_required"},
		{"json", "auto-only", "directory_restricted"},
		{"clash", "auto-only", "directory_restricted"},
	} {
		if w := env.do(appRequest(token, tc.format, tc.features)); w.Code != http.StatusForbidden || errorCode(w) != tc.code {
			t.Errorf("%s with features %q = %d %s, want 403 %s", tc.format, tc.features, w.Code, w.Body, tc.code)
		}
	}

	w := env.do(appRequest(token, "raw", "other, Auto-Only"))
	body := w.Body.String()
	if w.Code != http.StatusOK || w.Header().Get("X-We1ssBoard-Policy") != "auto-only" {
		t.Fatalf("restricted app = %d %v", w.Code, w.Header())
	}
	if !strings.Contains(body, "vless://") || !strings.Contains(body, "trojan://") || strings.Contains(body, "tg://") {
		t.Fatalf("restricted body = %q, want the servers without Telegram proxies", body)
	}
	for name, values := range w.Header() {
		if strings.Contains(strings.Join(values, " "), "/sub/s1") {
			t.Errorf("header %s = %q reveals the subscription link", name, values)
		}
	}
}

func TestPortalMe_Restricted(t *testing.T) {
	env := newPortalEnv(t, true)
	env.loginApp(t)
	restrictClient(t, "a.smirnova")
	web := env.loginWeb(t, portalPassword)

	w := env.do(web.req("GET", "/portal/api/me", nil))
	var me PortalProfile
	if err := json.Unmarshal(w.Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	if !me.Restricted || me.SubURL != "" || len(me.Keys) != 0 || strings.Contains(w.Body.String(), "/sub/s1") {
		t.Fatalf("restricted profile = %s", w.Body)
	}
	if len(me.Devices) != 1 || me.Devices[0].Name != "Pixel 8" {
		t.Fatalf("devices = %+v, want the signed-in Pixel 8", me.Devices)
	}

	w = env.do(web.req("PUT", "/portal/api/hidden", map[string]any{"keys": []portal.Key{{InboundID: env.trojan.Id}}}))
	if w.Code != http.StatusForbidden || errorCode(w) != "directory_restricted" {
		t.Fatalf("hiding a key = %d %s, want 403 directory_restricted", w.Code, w.Body)
	}
	var rows int64
	database.GetDB().Model(&model.ClientSubHidden{}).Count(&rows)
	if rows != 0 {
		t.Fatalf("the refused request stored %d hidden keys", rows)
	}
}

func TestDropTelegramLinks(t *testing.T) {
	in := "vless://a\ntg://proxy?server=x\nhttps://t.me/webproxy?server=y\nhttps://t.me/proxy?server=z\ntrojan://b"
	if got := dropTelegramLinks(in); got != "vless://a\ntrojan://b" {
		t.Fatalf("dropTelegramLinks = %q", got)
	}
}

// The unmarked client's subscription carries the directory client's keys, so the portal must close it too.
func TestPortal_SharedSubIDIsRestricted(t *testing.T) {
	env := newPortalEnv(t, true)
	if err := database.GetDB().Create(&model.ClientRecord{Email: "d.volkov", SubID: "s1", Enable: true}).Error; err != nil {
		t.Fatal(err)
	}
	restrictClient(t, "d.volkov")
	token := env.loginApp(t)
	if w := env.do(appRequest(token, "raw", "")); w.Code != http.StatusForbidden || errorCode(w) != "app_update_required" {
		t.Errorf("shared subscription for an old app = %d %s, want 403 app_update_required", w.Code, w.Body)
	}
	w := env.do(portalReq{method: "GET", path: "/portal/api/me", header: bearer(token)})
	var me PortalProfile
	if err := json.Unmarshal(w.Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	if !me.Restricted || me.SubURL != "" || len(me.Keys) != 0 {
		t.Errorf("profile on a shared subscription = %s, want it restricted", w.Body)
	}
}
