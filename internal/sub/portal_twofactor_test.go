package sub

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xlzd/gotp"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database/model"
	ldaputil "github.com/WeIbSchatten/We1ssBoard/v3/internal/util/ldap"
)

// fakeMailer keeps what the portal mails; the code is the body's only six-digit number.
type fakeMailer struct {
	mu     sync.Mutex
	off    bool
	broken bool
	to     []string
	codes  []string
}

func (m *fakeMailer) Configured() bool { return !m.off }

func (m *fakeMailer) SendTo(to, _, body string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.broken {
		return errors.New("smtp is down")
	}
	m.to = append(m.to, to)
	m.codes = append(m.codes, regexp.MustCompile(`\d{6}`).FindString(body))
	return nil
}

func (m *fakeMailer) last() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.codes[len(m.codes)-1]
}

type heldLogin struct{ Error, Challenge, Method, EmailHint, Token string }

func decode[T any](t *testing.T, body []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return v
}

func (e portalEnv) post(path string, body any) (int, []byte, http.Header) {
	w := e.do(portalReq{method: "POST", path: "/portal/api" + path, body: body})
	return w.Code, w.Body.Bytes(), w.Header()
}

func (e portalEnv) tryLogin(client, password string) (int, []byte, http.Header) {
	return e.post("/login", map[string]string{"login": "a.smirnova", "password": password, "client": client, "device": "Pixel 8"})
}

// hold logs in with the right password and returns the challenge of the second step.
func (e portalEnv) hold(t *testing.T, client string) heldLogin {
	t.Helper()
	code, body, header := e.tryLogin(client, portalPassword)
	held := decode[heldLogin](t, body)
	if code != http.StatusForbidden || held.Error != "two_factor_required" || len(held.Challenge) < 43 {
		t.Fatalf("login = %d %s, want 403 two_factor_required with a challenge", code, body)
	}
	if held.Token != "" || len(header.Values("Set-Cookie")) != 0 {
		t.Fatalf("the password alone gave a token or a cookie: %s %v", body, header)
	}
	return held
}

func (e portalEnv) verify(challenge, code string) (int, string) {
	status, body, _ := e.post("/login/verify", map[string]string{"challenge": challenge, "code": code})
	return status, string(body)
}

func (e portalEnv) clientRow(t *testing.T) model.ClientRecord {
	t.Helper()
	var rec model.ClientRecord
	if err := database.GetDB().First(&rec, e.client.Id).Error; err != nil {
		t.Fatal(err)
	}
	return rec
}

type factorSetup struct{ Secret, OtpauthURL, EmailHint string }

// enableTOTP goes through the portal like a client does and returns the secret and recovery codes.
func (e portalEnv) enableTOTP(t *testing.T) (string, []string) {
	t.Helper()
	web := e.loginWeb(t, portalPassword)
	w := e.do(web.req("POST", "/portal/api/2fa/setup", map[string]string{"method": "totp", "password": portalPassword}))
	if w.Code != http.StatusOK {
		t.Fatalf("setup = %d %s", w.Code, w.Body)
	}
	setup := decode[factorSetup](t, w.Body.Bytes())
	if e.clientRow(t).Portal2faMethod != "" {
		t.Fatal("the second factor is on before its first code")
	}
	// The previous step, so that the current one is still free for a login.
	code := gotp.NewDefaultTOTP(setup.Secret).AtTime(e.clock.now().Add(-30 * time.Second))
	w = e.do(web.req("POST", "/portal/api/2fa/enable", map[string]string{"code": code}))
	if w.Code != http.StatusOK {
		t.Fatalf("enable = %d %s", w.Code, w.Body)
	}
	return setup.Secret, decode[struct{ RecoveryCodes []string }](t, w.Body.Bytes()).RecoveryCodes
}

func (e portalEnv) enableEmail(t *testing.T) []string {
	t.Helper()
	database.GetDB().Model(e.client).Update("directory_email", "ivanov@corp.example")
	web := e.loginWeb(t, portalPassword)
	w := e.do(web.req("POST", "/portal/api/2fa/setup", map[string]string{"method": "email", "password": portalPassword}))
	if w.Code != http.StatusOK {
		t.Fatalf("setup = %d %s", w.Code, w.Body)
	}
	if hint := decode[factorSetup](t, w.Body.Bytes()).EmailHint; hint != "i•••@corp.example" {
		t.Fatalf("emailHint = %q", hint)
	}
	w = e.do(web.req("POST", "/portal/api/2fa/enable", map[string]string{"code": e.mailer.last()}))
	if w.Code != http.StatusOK {
		t.Fatalf("enable = %d %s", w.Code, w.Body)
	}
	e.clock.add(2 * time.Minute) // past the pause between two messages
	return decode[struct{ RecoveryCodes []string }](t, w.Body.Bytes()).RecoveryCodes
}

func TestPortal2FA_TOTPLoginForAppAndWeb(t *testing.T) {
	e := newPortalEnv(t, true)
	secret, _ := e.enableTOTP(t)
	code := func(shift int) string {
		return gotp.NewDefaultTOTP(secret).AtTime(e.clock.now().Add(time.Duration(shift) * 30 * time.Second))
	}

	app := e.hold(t, "app")
	if app.Method != "totp" || app.EmailHint != "" {
		t.Fatalf("held login = %+v", app)
	}
	typed := code(0)[:3] + " " + code(0)[3:]
	status, body := e.verify(app.Challenge, typed)
	token := decode[heldLogin](t, []byte(body)).Token
	if status != http.StatusOK || token == "" {
		t.Fatalf("verify = %d %s, want a token", status, body)
	}
	if w := e.do(portalReq{method: "GET", path: "/portal/api/me", header: bearer(token)}); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"Pixel 8"`) {
		t.Fatalf("me with the token = %d %s", w.Code, w.Body)
	}
	if status, _ := e.verify(app.Challenge, code(1)); status != http.StatusBadRequest {
		t.Fatalf("a finished challenge answered %d, want 400", status)
	}

	web := e.hold(t, "web")
	if status, body := e.verify(web.Challenge, code(0)); status != http.StatusBadRequest || !strings.Contains(body, "wrong_code") {
		t.Fatalf("the code of the last login = %d %s, want 400 wrong_code", status, body)
	}
	w := e.do(portalReq{method: "POST", path: "/portal/api/login/verify", body: map[string]string{"challenge": web.Challenge, "code": code(1)}})
	if w.Code != http.StatusOK || len(w.Result().Cookies()) == 0 || !strings.Contains(w.Body.String(), "csrfToken") {
		t.Fatalf("web verify = %d %s", w.Code, w.Body)
	}
	me := e.do(portalReq{method: "GET", path: "/portal/api/me", cookies: w.Result().Cookies()})
	status2 := decode[PortalProfile](t, me.Body.Bytes()).TwoFactor
	if status2.Method != "totp" || status2.RecoveryLeft != 10 || strings.Contains(me.Body.String(), secret) {
		t.Fatalf("me = %s", me.Body)
	}
}

func TestPortal2FA_WrongCodesRunOut(t *testing.T) {
	e := newPortalEnv(t, true)
	_, recovery := e.enableTOTP(t)
	held := e.hold(t, "app")
	for i := range 5 {
		if status, body := e.verify(held.Challenge, "abcd-efgh-jkmn"); status != http.StatusBadRequest || !strings.Contains(body, "wrong_code") {
			t.Fatalf("try %d = %d %s", i, status, body)
		}
	}
	if status, body := e.verify(held.Challenge, recovery[0]); status != http.StatusBadRequest || !strings.Contains(body, "login_expired") {
		t.Fatalf("a right code after five wrong ones = %d %s, want login_expired", status, body)
	}
	// New challenges do not buy new tries: the client itself is limited.
	held = e.hold(t, "app")
	for range 5 {
		e.verify(held.Challenge, "abcd-efgh-jkmn")
	}
	held = e.hold(t, "app")
	status, _, header := e.post("/login/verify", map[string]string{"challenge": held.Challenge, "code": recovery[0]})
	if status != http.StatusTooManyRequests || header.Get("Retry-After") == "" {
		t.Fatalf("after ten wrong codes = %d, Retry-After %q; want 429 with a wait", status, header.Get("Retry-After"))
	}
}

// Someone who knows the password must not wipe the count of wrong passwords with it.
func TestPortal2FA_PasswordAloneKeepsTheFailureCount(t *testing.T) {
	e := newPortalEnv(t, true)
	_, recovery := e.enableTOTP(t)
	for range 4 {
		e.tryLogin("app", "wrong")
	}
	held := e.hold(t, "app")
	e.tryLogin("app", "wrong")
	if status, _, _ := e.tryLogin("app", portalPassword); status != http.StatusTooManyRequests {
		t.Fatalf("fifth wrong password after a held login = %d, want 429", status)
	}
	if status, body := e.verify(held.Challenge, strings.ToUpper(recovery[0])); status != http.StatusOK {
		t.Fatalf("recovery code = %d %s", status, body)
	}
	if status, _, _ := e.tryLogin("app", portalPassword); status != http.StatusForbidden {
		t.Fatalf("login after a finished one = %d, want a new second step", status)
	}
}

func TestPortal2FA_HeldLoginDiesWithWhatItWasGrantedFor(t *testing.T) {
	for name, change := range map[string]func(e portalEnv){
		"password changed": func(e portalEnv) { _, _ = e.svc.ChangePassword(e.client.Id, portalPassword, "another-pass") },
		"factor reset":     func(e portalEnv) { _ = e.svc.ResetTwoFactor(e.client.Id) },
		"access revoked":   func(e portalEnv) { _ = e.svc.RevokeAccess(e.client.Id) },
		"client deleted":   func(e portalEnv) { database.GetDB().Delete(&model.ClientRecord{}, e.client.Id) },
		"ten minutes":      func(e portalEnv) { e.clock.add(10 * time.Minute) },
	} {
		t.Run(name, func(t *testing.T) {
			e := newPortalEnv(t, true)
			_, recovery := e.enableTOTP(t)
			held := e.hold(t, "app")
			change(e)
			if status, body := e.verify(held.Challenge, recovery[0]); status != http.StatusBadRequest || !strings.Contains(body, "login_expired") {
				t.Fatalf("verify = %d %s, want login_expired", status, body)
			}
		})
	}
}

func TestPortal2FA_EmailLogin(t *testing.T) {
	e := newPortalEnv(t, true)
	e.enableEmail(t)
	held := e.hold(t, "web")
	if held.Method != "email" || held.EmailHint != "i•••@corp.example" {
		t.Fatalf("held = %+v", held)
	}
	first := e.mailer.last()
	if len(first) != 6 || e.mailer.to[len(e.mailer.to)-1] != "ivanov@corp.example" {
		t.Fatalf("mailed %q to %v", first, e.mailer.to)
	}
	// A reloaded page logs in again within the minute: no second message, the first code works.
	sent := len(e.mailer.codes)
	again := e.hold(t, "web")
	if len(e.mailer.codes) != sent {
		t.Fatal("a second login within a minute mailed again")
	}
	if status, _, header := e.post("/login/resend", map[string]string{"challenge": again.Challenge}); status != http.StatusTooManyRequests || header.Get("Retry-After") == "" {
		t.Fatalf("resend within a minute = %d", status)
	}
	e.clock.add(61 * time.Second)
	if status, body, _ := e.post("/login/resend", map[string]string{"challenge": again.Challenge}); status != http.StatusNoContent {
		t.Fatalf("resend = %d %s", status, body)
	}
	if status, _ := e.verify(again.Challenge, first); status != http.StatusBadRequest {
		t.Fatalf("the replaced code = %d, want 400", status)
	}
	second := e.mailer.last()
	if status, body := e.verify(again.Challenge, second); status != http.StatusOK {
		t.Fatalf("the new code = %d %s", status, body)
	}
	if status, _ := e.verify(held.Challenge, second); status != http.StatusBadRequest {
		t.Fatalf("one mailed code opened two logins: %d", status)
	}
}

func TestPortal2FA_MailboxIsNotFlooded(t *testing.T) {
	e := newPortalEnv(t, true)
	e.enableEmail(t) // the first message of the hour
	for range 4 {
		e.hold(t, "app")
		e.clock.add(61 * time.Second)
	}
	e.clock.add(8 * time.Minute) // the last code is still younger than ten minutes
	sent := len(e.mailer.codes)
	e.hold(t, "app")
	if len(e.mailer.codes) != sent || sent != 5 {
		t.Fatalf("%d messages within an hour, want 5", len(e.mailer.codes))
	}
	e.clock.add(50 * time.Minute)
	e.hold(t, "app")
	if len(e.mailer.codes) != sent+1 {
		t.Fatal("no message after the hour")
	}
}

func TestPortal2FA_LostMailboxLeavesTheRecoveryCodes(t *testing.T) {
	for name, lose := range map[string]func(e portalEnv){
		"the directory dropped the address": func(e portalEnv) { database.GetDB().Model(e.client).Update("directory_email", "") },
		"SMTP was turned off":               func(e portalEnv) { e.mailer.off = true },
		"SMTP fails":                        func(e portalEnv) { e.mailer.broken = true },
	} {
		t.Run(name, func(t *testing.T) {
			e := newPortalEnv(t, true)
			recovery := e.enableEmail(t)
			lose(e)
			status, body, _ := e.tryLogin("app", portalPassword)
			held := decode[heldLogin](t, body)
			if status != http.StatusServiceUnavailable || held.Error != "email_unavailable" || held.Challenge == "" {
				t.Fatalf("login = %d %s, want 503 with a challenge", status, body)
			}
			if status, body := e.verify(held.Challenge, recovery[3]); status != http.StatusOK {
				t.Fatalf("recovery code = %d %s", status, body)
			}
		})
	}
}

func TestPortal2FA_DirectoryMayProvideIt(t *testing.T) {
	e := newPortalEnv(t, true)
	db := database.GetDB()
	for _, key := range []string{"ldapEnable", "ldapHandlesMfa"} {
		if err := db.Create(&model.Setting{Key: key, Value: "true"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	e.svc.LdapAuth = func(_ ldaputil.Config, _, password string) (bool, error) { return password == "dir-pass", nil }
	e.enableTOTP(t) // with the client's own password: the directory was not asked
	db.Model(e.client).Update("portal_password_hash", "")

	if status, body, _ := e.tryLogin("app", "dir-pass"); status != http.StatusOK {
		t.Fatalf("directory login = %d %s, want no second step", status, body)
	}
	status, body, _ := e.tryLogin("web", "dir-pass")
	csrf := decode[struct{ CSRFToken string }](t, body).CSRFToken
	if status != http.StatusOK || csrf == "" {
		t.Fatalf("directory web login = %d %s", status, body)
	}
	if err := e.svc.ResetTwoFactor(e.client.Id); err != nil {
		t.Fatal(err)
	}
	token := e.loginAppWith(t, "dir-pass")
	w := e.do(portalReq{method: "POST", path: "/portal/api/2fa/setup", header: bearer(token), body: map[string]string{"method": "totp", "password": "dir-pass"}})
	if w.Code != http.StatusForbidden || errorCode(w) != "two_factor_by_directory" {
		t.Fatalf("setup = %d %s, want two_factor_by_directory", w.Code, w.Body)
	}
	me := e.do(portalReq{method: "GET", path: "/portal/api/me", header: bearer(token)})
	if !decode[PortalProfile](t, me.Body.Bytes()).TwoFactor.ByDirectory {
		t.Fatalf("me = %s, want byDirectory", me.Body)
	}

	// An admin's temporary password is not the directory's login, so the factor applies to it.
	temp, err := e.svc.IssueTemporaryPassword(e.client.Id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ChangePassword(e.client.Id, temp, portalPassword); err != nil {
		t.Fatal(err)
	}
	e.enableTOTP(t)
	e.hold(t, "app")
}

func TestPortal2FA_SetupNeedsThePassword(t *testing.T) {
	e := newPortalEnv(t, true)
	web := e.loginWeb(t, portalPassword)
	setup := func(method, password string) (int, string) {
		w := e.do(web.req("POST", "/portal/api/2fa/setup", map[string]string{"method": method, "password": password}))
		return w.Code, errorCode(w)
	}
	if status, code := setup("sms", portalPassword); status != http.StatusBadRequest || code != "bad_request" {
		t.Errorf("unknown method = %d %s", status, code)
	}
	if status, code := setup("email", portalPassword); status != http.StatusServiceUnavailable || code != "email_unavailable" {
		t.Errorf("email without an address = %d %s", status, code)
	}
	if w := e.do(web.req("POST", "/portal/api/2fa/enable", map[string]string{"code": "000000"})); errorCode(w) != "login_expired" {
		t.Errorf("enable without a setup = %d %s", w.Code, w.Body)
	}
	noCSRF := web.req("POST", "/portal/api/2fa/setup", map[string]string{"method": "totp", "password": portalPassword})
	noCSRF.header = nil
	if w := e.do(noCSRF); w.Code != http.StatusForbidden {
		t.Errorf("setup without a CSRF token = %d", w.Code)
	}
	for range 5 {
		if status, code := setup("totp", "stolen-session"); status != http.StatusBadRequest || code != "wrong_password" {
			t.Fatalf("wrong password = %d %s", status, code)
		}
	}
	if status, _ := setup("totp", portalPassword); status != http.StatusTooManyRequests {
		t.Errorf("guessing the password in the portal has no limit: %d", status)
	}
	if e.clientRow(t).Portal2faMethod != "" {
		t.Error("the second factor was turned on")
	}
}

func TestPortal2FA_DisableAndNewRecoveryCodes(t *testing.T) {
	e := newPortalEnv(t, true)
	web := e.loginWeb(t, portalPassword)
	_, recovery := e.enableTOTP(t)
	call := func(path, code string) (int, string, []string) {
		w := e.do(web.req("POST", "/portal/api/2fa/"+path, map[string]string{"code": code}))
		var answer struct{ RecoveryCodes []string }
		_ = json.Unmarshal(w.Body.Bytes(), &answer)
		return w.Code, errorCode(w), answer.RecoveryCodes
	}
	if status, code, _ := call("disable", "000000"); status != http.StatusBadRequest || code != "wrong_code" {
		t.Fatalf("disable with a wrong code = %d %s", status, code)
	}
	status, _, fresh := call("recovery", recovery[0])
	if status != http.StatusOK || len(fresh) != 10 || fresh[0] == recovery[0] {
		t.Fatalf("new codes = %d %v", status, fresh)
	}
	if status, _, _ := call("disable", recovery[1]); status != http.StatusBadRequest {
		t.Fatalf("an old recovery code still works: %d", status)
	}
	// A disabled client may get out of the second factor, but not into it.
	database.GetDB().Model(e.client).Update("enable", false)
	if status, code, _ := call("disable", fresh[1]); status != http.StatusNoContent {
		t.Fatalf("disable = %d %s", status, code)
	}
	if rec := e.clientRow(t); rec.Portal2faMethod != "" || rec.Portal2faSecret != "" {
		t.Fatalf("after disable: %q %q", rec.Portal2faMethod, rec.Portal2faSecret)
	}
	if status, code, _ := call("disable", fresh[2]); status != http.StatusConflict || code != "two_factor_off" {
		t.Fatalf("disable twice = %d %s", status, code)
	}
	w := e.do(web.req("POST", "/portal/api/2fa/setup", map[string]string{"method": "totp", "password": portalPassword}))
	if w.Code != http.StatusForbidden || errorCode(w) != "client_disabled" {
		t.Fatalf("setup for a disabled client = %d %s", w.Code, w.Body)
	}
}

func TestPortal2FA_MailedCodeTurnsItOff(t *testing.T) {
	e := newPortalEnv(t, true)
	e.enableEmail(t)
	web := e.loginWebHeld(t)
	e.clock.add(2 * time.Minute)
	if w := e.do(web.req("POST", "/portal/api/2fa/send", nil)); w.Code != http.StatusNoContent {
		t.Fatalf("send = %d %s", w.Code, w.Body)
	}
	if w := e.do(web.req("POST", "/portal/api/2fa/disable", map[string]string{"code": e.mailer.last()})); w.Code != http.StatusNoContent {
		t.Fatalf("disable with a mailed code = %d %s", w.Code, w.Body)
	}
}

func TestPortal2FA_AuthenticatorShowsTheRealNames(t *testing.T) {
	e := newPortalEnv(t, true)
	db := database.GetDB()
	db.Create(&model.Setting{Key: "subTitle", Value: "Мой VPN & Co"})
	db.Model(e.client).Update("email", "иван петров")
	w := e.do(portalReq{method: "POST", path: "/portal/api/login", body: map[string]string{"login": "иван петров", "password": portalPassword, "client": "app", "device": "d"}})
	token := decode[heldLogin](t, w.Body.Bytes()).Token
	w = e.do(portalReq{method: "POST", path: "/portal/api/2fa/setup", header: bearer(token), body: map[string]string{"method": "totp", "password": portalPassword}})
	setup := decode[factorSetup](t, w.Body.Bytes())
	uri, err := url.Parse(setup.OtpauthURL)
	if err != nil {
		t.Fatalf("%v: %s", err, w.Body)
	}
	if uri.Scheme != "otpauth" || uri.Host != "totp" || uri.Path != "/Мой VPN & Co:иван петров" {
		t.Errorf("label = %q in %s", uri.Path, setup.OtpauthURL)
	}
	if q := uri.Query(); q.Get("issuer") != "Мой VPN & Co" || q.Get("secret") != setup.Secret || strings.Contains(uri.RawQuery, "+") {
		t.Errorf("query = %q", uri.RawQuery)
	}
}

func TestPortal2FA_RequestsAreBounded(t *testing.T) {
	e := newPortalEnv(t, true)
	status, body, _ := e.post("/login", map[string]string{"login": "a.smirnova", "password": portalPassword, "client": "web", "device": strings.Repeat("x", 1<<20)})
	if status != http.StatusBadRequest {
		t.Fatalf("a login of one megabyte = %d %.80s, want 400", status, body)
	}
}

func TestPortal2FA_ClientHoldsFewLogins(t *testing.T) {
	e := newPortalEnv(t, true)
	_, recovery := e.enableTOTP(t)
	first := e.hold(t, "app")
	var last heldLogin
	for range 20 {
		e.clock.add(time.Second)
		last = e.hold(t, "app")
	}
	if status, body := e.verify(first.Challenge, recovery[0]); status != http.StatusBadRequest || !strings.Contains(body, "login_expired") {
		t.Fatalf("the oldest of 21 held logins = %d %s, want login_expired", status, body)
	}
	if status, body := e.verify(last.Challenge, recovery[0]); status != http.StatusOK {
		t.Fatalf("the newest = %d %s", status, body)
	}
}

func TestPortal2FA_PreparedSetupRunsOut(t *testing.T) {
	for name, change := range map[string]func(e portalEnv){
		"ten minutes":      func(e portalEnv) { e.clock.add(10 * time.Minute) },
		"password changed": func(e portalEnv) { _, _ = e.svc.ChangePassword(e.client.Id, portalPassword, "another-pass") },
	} {
		t.Run(name, func(t *testing.T) {
			e := newPortalEnv(t, true)
			web := e.loginWeb(t, portalPassword)
			w := e.do(web.req("POST", "/portal/api/2fa/setup", map[string]string{"method": "totp", "password": portalPassword}))
			secret := decode[factorSetup](t, w.Body.Bytes()).Secret
			change(e)
			rec := e.clientRow(t)
			if rec.PortalSessionEpoch != 0 {
				web = e.loginWeb(t, "another-pass")
			}
			code := gotp.NewDefaultTOTP(secret).AtTime(e.clock.now())
			w = e.do(web.req("POST", "/portal/api/2fa/enable", map[string]string{"code": code}))
			if w.Code != http.StatusBadRequest || errorCode(w) != "login_expired" {
				t.Fatalf("enable = %d %s, want login_expired", w.Code, w.Body)
			}
		})
	}
}
