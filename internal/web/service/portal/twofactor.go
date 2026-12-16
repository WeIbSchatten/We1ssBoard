package portal

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"html"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database/model"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/logger"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/util/crypto"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/util/loginlimit"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/util/totp"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/web/locale"
)

const (
	pendingLifetime   = 10 * time.Minute
	maxTriesPerLogin  = 5
	maxPendingLogins  = 10000
	maxPerClient      = 20
	maxLangLength     = 64
	codeFailures      = 10
	codeFailureWindow = 15 * time.Minute
	mailPause         = time.Minute
	mailsPerHour      = 5
	mailCodeLength    = 6
)

var (
	ErrBadCode     = errors.New("wrong code")
	ErrLoginGone   = errors.New("the login has expired, start again")
	ErrMail        = errors.New("the code could not be mailed")
	ErrByDirectory = errors.New("the company directory provides the second factor")
	ErrFactorOn    = errors.New("the second factor is already on")
	ErrFactorOff   = errors.New("the second factor is off")
)

// WaitError refuses a request until a moment.
type WaitError struct{ Until time.Time }

func (e *WaitError) Error() string { return "too many attempts" }

// Mailer sends portal codes.
type Mailer interface {
	Configured() bool
	SendTo(to, subject, body string) error
}

// Login is what a client asked for with its password; it is granted after the second step.
type Login struct {
	App    bool
	Device string
	Lang   string
}

// Pending is a login that waits for its second step.
type Pending struct {
	Challenge string
	Method    string
	EmailHint string
}

// Setup is a second factor a client has to confirm with its first code.
type Setup struct {
	Secret     string `json:"secret,omitempty"`
	OtpauthURL string `json:"otpauthUrl,omitempty"`
	EmailHint  string `json:"emailHint,omitempty"`
}

// TwoFactorStatus is what the portal shows about the second factor.
type TwoFactorStatus struct {
	Method       string   `json:"method"`
	Available    []string `json:"available"`
	ByDirectory  bool     `json:"byDirectory"`
	EmailHint    string   `json:"emailHint"`
	RecoveryLeft int64    `json:"recoveryLeft"`
}

type pendingLogin struct {
	clientID, tries int
	epoch, created  int64
	login           Login
	until           time.Time
}

type pendingSetup struct {
	method, secret string
	epoch          int64
	until          time.Time
}

type mailedCode struct {
	hash, to string
	until    time.Time
}

// TwoFactor runs the second step. Unfinished steps live in memory: a restart only asks for the password again.
type TwoFactor struct {
	svc     *Service
	mailer  Mailer
	now     func() time.Time
	limiter *loginlimit.Limiter

	mu     sync.Mutex
	logins map[string]*pendingLogin
	setups map[int]*pendingSetup
	mails  map[int]mailedCode
	sent   map[int][]time.Time
}

func NewTwoFactor(svc *Service, mailer Mailer) *TwoFactor {
	return &TwoFactor{
		svc: svc, mailer: mailer, now: time.Now,
		limiter: loginlimit.New(codeFailures, codeFailureWindow, codeFailureWindow),
		logins:  map[string]*pendingLogin{}, setups: map[int]*pendingSetup{},
		mails: map[int]mailedCode{}, sent: map[int][]time.Time{},
	}
}

// SetClock replaces the time source in tests.
func (t *TwoFactor) SetClock(now func() time.Time) { t.now = now }

// Required tells whether this login needs a second step.
func (t *TwoFactor) Required(rec *model.ClientRecord, method Method) (bool, error) {
	if rec.Portal2faMethod == "" {
		return false, nil
	}
	byDirectory, err := t.byDirectory(method)
	return !byDirectory, err
}

// byDirectory tells whether the directory itself asks for a second factor at such a login.
func (t *TwoFactor) byDirectory(method Method) (bool, error) {
	if method != MethodLDAP {
		return false, nil
	}
	return t.svc.Settings.GetLdapHandlesMfa()
}

// Begin holds a login whose password was right. With ErrMail the challenge still takes a recovery code.
func (t *TwoFactor) Begin(rec *model.ClientRecord, login Login) (Pending, error) {
	login.Lang = login.Lang[:min(len(login.Lang), maxLangLength)]
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return Pending{}, err
	}
	pending := Pending{Challenge: base64.RawURLEncoding.EncodeToString(raw), Method: rec.Portal2faMethod}
	now := t.now()
	t.mu.Lock()
	own, oldest := 0, ""
	for key, p := range t.logins {
		if !now.Before(p.until) || len(t.logins) >= maxPendingLogins {
			delete(t.logins, key)
			continue
		}
		if p.clientID == rec.Id {
			own++
			if oldest == "" || p.until.Before(t.logins[oldest].until) {
				oldest = key
			}
		}
	}
	if own >= maxPerClient {
		delete(t.logins, oldest)
	}
	t.logins[crypto.HashTokenSHA256(pending.Challenge)] = &pendingLogin{
		clientID: rec.Id, epoch: rec.PortalSessionEpoch, created: rec.CreatedAt, login: login, until: now.Add(pendingLifetime),
	}
	t.mu.Unlock()
	if pending.Method != TwoFactorEmail {
		return pending, nil
	}
	pending.EmailHint = maskEmail(rec.DirectoryEmail)
	err := t.mail(rec, login.Lang)
	var wait *WaitError
	if errors.As(err, &wait) && t.hasMail(rec) {
		// A second try within a minute: the code already in the mailbox works.
		return pending, nil
	}
	return pending, err
}

// Resend mails a new code for a held login.
func (t *TwoFactor) Resend(challenge string) error {
	pending, rec, err := t.held(challenge, false)
	if err != nil {
		return err
	}
	if rec.Portal2faMethod != TwoFactorEmail {
		return ErrMail
	}
	return t.mail(rec, pending.login.Lang)
}

// Finish ends a held login; each challenge grants one.
func (t *TwoFactor) Finish(challenge, code string) (*model.ClientRecord, Login, error) {
	pending, rec, err := t.held(challenge, true)
	if err != nil {
		return nil, Login{}, err
	}
	if err := t.confirm(rec, code); err != nil {
		return nil, Login{}, err
	}
	key := crypto.HashTokenSHA256(challenge)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.logins[key] != pending {
		return nil, Login{}, ErrLoginGone
	}
	delete(t.logins, key)
	return rec, pending.login, nil
}

// held finds a login that may still finish: its client exists, and neither its password nor its
// second factor was reset meanwhile. A try is counted before the code is looked at.
func (t *TwoFactor) held(challenge string, try bool) (*pendingLogin, *model.ClientRecord, error) {
	key := crypto.HashTokenSHA256(challenge)
	t.mu.Lock()
	pending := t.logins[key]
	if pending != nil && (!t.now().Before(pending.until) || pending.tries >= maxTriesPerLogin) {
		delete(t.logins, key)
		pending = nil
	}
	if pending != nil && try {
		pending.tries++
	}
	t.mu.Unlock()
	if pending == nil {
		return nil, nil, ErrLoginGone
	}
	var rec model.ClientRecord
	if err := database.GetDB().Where("id = ?", pending.clientID).Limit(1).Find(&rec).Error; err != nil {
		return nil, nil, err
	}
	if rec.Id == 0 || rec.CreatedAt != pending.created || rec.PortalSessionEpoch != pending.epoch || rec.Portal2faMethod == "" {
		return nil, nil, ErrLoginGone
	}
	return pending, &rec, nil
}

// limited runs a code check against the client's own limit, whatever address it comes from. The
// failure is counted first, so parallel guesses cannot slip past the limit.
func (t *TwoFactor) limited(clientID int, check func() (bool, error)) error {
	who := strconv.Itoa(clientID)
	if until, ok := t.limiter.Allow("", who); !ok {
		return &WaitError{Until: until}
	}
	t.limiter.RegisterFailure("", who)
	ok, err := check()
	if err != nil {
		return err
	}
	if !ok {
		return ErrBadCode
	}
	t.limiter.RegisterSuccess("", who)
	return nil
}

// confirm accepts a code of the client's method or a recovery code, each of them once.
func (t *TwoFactor) confirm(rec *model.ClientRecord, typed string) error {
	return t.limited(rec.Id, func() (bool, error) {
		code, isShort := shortCode(typed)
		switch {
		case !isShort:
			return t.svc.useRecoveryCode(rec, typed)
		case rec.Portal2faMethod == TwoFactorTOTP:
			return t.svc.useTOTP(rec, code, t.now())
		case rec.Portal2faMethod == TwoFactorEmail:
			return t.useMail(rec, code), nil
		}
		return false, nil
	})
}

// shortCode reads a six-digit code typed with spaces or a dash; anything else may be a recovery code.
func shortCode(typed string) (string, bool) {
	code := strings.NewReplacer(" ", "", "-", "", " ", "").Replace(strings.TrimSpace(typed))
	if len(code) != mailCodeLength || strings.Trim(code, "0123456789") != "" {
		return "", false
	}
	return code, true
}

// StartSetup prepares a second factor; nothing changes until Enable gets its first code.
func (t *TwoFactor) StartSetup(rec *model.ClientRecord, password, method, lang string) (Setup, error) {
	_, proved, err := t.svc.Authenticate(rec.Email, password)
	if err != nil {
		return Setup{}, err
	}
	if byDirectory, err := t.byDirectory(proved); err != nil || byDirectory {
		return Setup{}, errors.Join(err, ErrByDirectory)
	}
	if rec.Portal2faMethod != "" {
		return Setup{}, ErrFactorOn
	}
	setup, pending := Setup{}, &pendingSetup{method: method, epoch: rec.PortalSessionEpoch, until: t.now().Add(pendingLifetime)}
	switch method {
	case TwoFactorTOTP:
		raw := make([]byte, 20)
		if _, err := rand.Read(raw); err != nil {
			return Setup{}, err
		}
		pending.secret = base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
		issuer, _ := t.svc.Settings.GetSubTitle()
		if issuer == "" {
			issuer = "We1ssBoard"
		}
		setup = Setup{Secret: pending.secret, OtpauthURL: otpauthURL(issuer, rec.Email, pending.secret)}
	case TwoFactorEmail:
		if err := t.mail(rec, lang); err != nil {
			return Setup{}, err
		}
		setup.EmailHint = maskEmail(rec.DirectoryEmail)
	default:
		return Setup{}, ErrBadCode
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.setups[rec.Id] = pending
	return setup, nil
}

// otpauthURL is what an authenticator app scans. Spaces must be %20: apps show a plus sign as it is.
func otpauthURL(issuer, account, secret string) string {
	issuer = strings.ReplaceAll(issuer, ":", " ")
	query := "secret=" + secret + "&issuer=" + strings.ReplaceAll(url.QueryEscape(issuer), "+", "%20")
	return (&url.URL{Scheme: "otpauth", Host: "totp", Path: "/" + issuer + ":" + account, RawQuery: query}).String()
}

// Enable turns the prepared second factor on and returns the recovery codes, shown only now.
func (t *TwoFactor) Enable(rec *model.ClientRecord, typed string) ([]string, error) {
	if rec.Portal2faMethod != "" {
		return nil, ErrFactorOn
	}
	t.mu.Lock()
	pending := t.setups[rec.Id]
	t.mu.Unlock()
	if pending == nil || !t.now().Before(pending.until) || pending.epoch != rec.PortalSessionEpoch {
		return nil, ErrLoginGone
	}
	var step int64
	err := t.limited(rec.Id, func() (bool, error) {
		code, ok := shortCode(typed)
		if !ok {
			return false, nil
		}
		if pending.method == TwoFactorEmail {
			return t.useMail(rec, code), nil
		}
		step, ok = totp.MatchStep(pending.secret, code, t.now())
		return ok, nil
	})
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	current := t.setups[rec.Id] == pending
	delete(t.setups, rec.Id)
	t.mu.Unlock()
	if !current {
		return nil, ErrLoginGone
	}
	// The step is spent: the code that turned the factor on does not log in as well.
	return t.svc.saveTwoFactor(rec.Id, pending.method, pending.secret, step)
}

func (t *TwoFactor) Disable(rec *model.ClientRecord, code string) error {
	if rec.Portal2faMethod == "" {
		return ErrFactorOff
	}
	if err := t.confirm(rec, code); err != nil {
		return err
	}
	return t.svc.ResetTwoFactor(rec.Id)
}

// NewRecoveryCodes replaces the client's recovery codes.
func (t *TwoFactor) NewRecoveryCodes(rec *model.ClientRecord, code string) ([]string, error) {
	if rec.Portal2faMethod == "" {
		return nil, ErrFactorOff
	}
	if err := t.confirm(rec, code); err != nil {
		return nil, err
	}
	var codes []string
	err := database.GetDB().Transaction(func(tx *gorm.DB) (err error) {
		codes, err = replaceRecoveryCodes(tx, rec.Id)
		return err
	})
	return codes, err
}

// MailCode sends a code for Disable and NewRecoveryCodes.
func (t *TwoFactor) MailCode(rec *model.ClientRecord, lang string) error {
	if rec.Portal2faMethod != TwoFactorEmail {
		return ErrMail
	}
	return t.mail(rec, lang)
}

func (t *TwoFactor) Status(rec *model.ClientRecord) (TwoFactorStatus, error) {
	status := TwoFactorStatus{Method: rec.Portal2faMethod, Available: []string{TwoFactorTOTP}}
	if rec.DirectoryEmail != "" {
		status.EmailHint = maskEmail(rec.DirectoryEmail)
		if t.mailer.Configured() {
			status.Available = append(status.Available, TwoFactorEmail)
		}
	}
	var err error
	if rec.PortalPasswordHash == "" {
		if status.ByDirectory, err = t.byDirectory(MethodLDAP); err != nil {
			return status, err
		}
	}
	if status.Method != "" {
		status.RecoveryLeft, err = t.svc.recoveryCodesLeft(rec)
	}
	return status, err
}

// mail sends a new code to the client's directory address, which replaces the one before.
func (t *TwoFactor) mail(rec *model.ClientRecord, lang string) error {
	if rec.DirectoryEmail == "" || !t.mailer.Configured() {
		return ErrMail
	}
	code, err := randomText("0123456789", mailCodeLength)
	if err != nil {
		return err
	}
	now := t.now()
	mailed := mailedCode{hash: crypto.HashTokenSHA256(code), to: rec.DirectoryEmail, until: now.Add(pendingLifetime)}
	if err := t.reserveMail(rec.Id, mailed, now); err != nil {
		return err
	}
	subject := locale.I18nForLang(lang, "portal.twoFactor.mailSubject")
	text := locale.I18nForLang(lang, "portal.twoFactor.mailText", "Minutes=="+strconv.Itoa(int(pendingLifetime.Minutes())))
	// The code stays out of the translated text: a missing translation must not lose it.
	body := `<p>` + html.EscapeString(text) + `</p><p style="font-size:28px;letter-spacing:4px"><b>` + code + `</b></p>`
	if err := t.mailer.SendTo(rec.DirectoryEmail, subject, body); err != nil {
		logger.Warning("portal: mailing a code failed:", err)
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.mails[rec.Id] == mailed {
			delete(t.mails, rec.Id)
		}
		return ErrMail
	}
	return nil
}

// reserveMail books a message before it is sent, so parallel requests cannot flood a mailbox.
func (t *TwoFactor) reserveMail(clientID int, mailed mailedCode, now time.Time) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	for other, m := range t.mails {
		if !now.Before(m.until) {
			delete(t.mails, other)
		}
	}
	recent := t.sent[clientID]
	for len(recent) > 0 && now.Sub(recent[0]) >= time.Hour {
		recent = recent[1:]
	}
	if n := len(recent); n > 0 && now.Sub(recent[n-1]) < mailPause {
		return &WaitError{Until: recent[n-1].Add(mailPause)}
	}
	if len(recent) >= mailsPerHour {
		return &WaitError{Until: recent[0].Add(time.Hour)}
	}
	t.sent[clientID] = append(recent, now)
	t.mails[clientID] = mailed
	return nil
}

func (t *TwoFactor) hasMail(rec *model.ClientRecord) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	m, ok := t.mails[rec.Id]
	return ok && m.to == rec.DirectoryEmail && t.now().Before(m.until)
}

// useMail accepts the last mailed code once, and not after the directory changed the address.
func (t *TwoFactor) useMail(rec *model.ClientRecord, code string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	m, ok := t.mails[rec.Id]
	if !ok || m.to != rec.DirectoryEmail || !t.now().Before(m.until) ||
		subtle.ConstantTimeCompare([]byte(m.hash), []byte(crypto.HashTokenSHA256(code))) != 1 {
		return false
	}
	delete(t.mails, rec.Id)
	return true
}

// maskEmail shows enough of an address to recognise it: "i•••@example.com".
func maskEmail(address string) string {
	parsed, err := mail.ParseAddress(address)
	if err != nil {
		return ""
	}
	at := strings.LastIndex(parsed.Address, "@")
	_, size := utf8.DecodeRuneInString(parsed.Address)
	return parsed.Address[:size] + "•••" + parsed.Address[at:]
}
