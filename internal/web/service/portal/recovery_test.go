package portal

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xlzd/gotp"
	"gorm.io/gorm"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/crypto/nodetoken"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database/model"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/web/service"
)

const testSecret = "JBSWY3DPEHPK3PXP"

func codeAt(at time.Time) string { return gotp.NewDefaultTOTP(testSecret).AtTime(at) }

// enableTOTP turns the second factor on and returns the recovery codes.
func enableTOTP(t *testing.T, svc *Service, clientID int) []string {
	t.Helper()
	codes, err := svc.saveTwoFactor(clientID, TwoFactorTOTP, testSecret, 0)
	if err != nil {
		t.Fatal(err)
	}
	return codes
}

// race runs use from 8 goroutines at once and returns how many succeeded.
func race(t *testing.T, use func() (bool, error)) int {
	t.Helper()
	var wg sync.WaitGroup
	var mu sync.Mutex
	start, won := make(chan struct{}), 0
	for range 8 {
		wg.Go(func() {
			<-start
			ok, err := use()
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				t.Error(err)
			}
			if ok {
				won++
			}
		})
	}
	close(start)
	wg.Wait()
	return won
}

func TestTOTPCodeWorksOnce(t *testing.T) {
	initPortalDB(t)
	svc := New(&service.SettingService{})
	id := addClient(t, "a.smirnova", "pw-12345").Id
	enableTOTP(t, svc, id)
	now := time.Unix(1_800_000_015, 0)
	rec := storedClient(t, id)

	if won := race(t, func() (bool, error) { return svc.useTOTP(&rec, codeAt(now), now) }); won != 1 {
		t.Fatalf("one code was accepted %d times at once, want 1", won)
	}
	if ok, err := svc.useTOTP(&rec, codeAt(now.Add(-30*time.Second)), now); ok || err != nil {
		t.Fatalf("a code older than the last accepted one: %v, %v", ok, err)
	}
	later := now.Add(30 * time.Second)
	if ok, err := svc.useTOTP(&rec, codeAt(later), later); !ok || err != nil {
		t.Fatalf("the next code: %v, %v", ok, err)
	}
}

func TestRecoveryCodeWorksOnceAndOnlyForItsClient(t *testing.T) {
	initPortalDB(t)
	svc := New(&service.SettingService{})
	rec := storedClient(t, addClient(t, "a.smirnova", "").Id)
	other := storedClient(t, addClient(t, "d.volkov", "").Id)
	codes := enableTOTP(t, svc, rec.Id)
	enableTOTP(t, svc, other.Id)
	if len(codes) != 10 {
		t.Fatalf("%d recovery codes, want 10", len(codes))
	}
	for _, code := range codes {
		if !regexp.MustCompile(`^[a-z2-9]{4}-[a-z2-9]{4}-[a-z2-9]{4}$`).MatchString(code) {
			t.Fatalf("recovery code %q", code)
		}
	}
	if ok, err := svc.useRecoveryCode(&other, codes[0]); ok || err != nil {
		t.Fatalf("another client's code: %v, %v", ok, err)
	}
	if won := race(t, func() (bool, error) { return svc.useRecoveryCode(&rec, codes[0]) }); won != 1 {
		t.Fatalf("one recovery code was accepted %d times, want 1", won)
	}
	typed := strings.ToUpper(strings.ReplaceAll(codes[1], "-", " "))
	if ok, err := svc.useRecoveryCode(&rec, " "+typed+" "); !ok || err != nil {
		t.Fatalf("a code typed as %q: %v, %v", typed, ok, err)
	}
	if left, err := svc.recoveryCodesLeft(&rec); left != 8 || err != nil {
		t.Fatalf("%d codes left, %v; want 8", left, err)
	}
	var stored []model.ClientPortalRecoveryCode
	database.GetDB().Where("client_id = ?", rec.Id).Find(&stored)
	for _, row := range stored {
		if len(row.CodeHash) != 64 || strings.Contains(strings.Join(codes, ""), row.CodeHash) {
			t.Fatalf("stored %q, want only a SHA-256", row.CodeHash)
		}
	}
}

// A deleted client's id can be given to a new client; the old codes must not open it.
func TestRecoveryCodeOfADeletedClientDoesNotServeItsSuccessor(t *testing.T) {
	initPortalDB(t)
	svc := New(&service.SettingService{})
	rec := addClient(t, "gone", "")
	codes := enableTOTP(t, svc, rec.Id)
	db := database.GetDB()
	db.Model(&model.ClientPortalRecoveryCode{}).Where("1 = 1").Update("created_at", 1000)
	db.Model(&model.ClientRecord{}).Where("id = ?", rec.Id).Update("created_at", 2000)
	successor := storedClient(t, rec.Id)
	if ok, err := svc.useRecoveryCode(&successor, codes[0]); ok || err != nil {
		t.Fatalf("the old code opened the new client: %v, %v", ok, err)
	}
	if left, _ := svc.recoveryCodesLeft(&successor); left != 0 {
		t.Fatalf("%d codes left for the new client, want 0", left)
	}
}

func TestResetTwoFactorLeavesNothingBehind(t *testing.T) {
	initPortalDB(t)
	svc := New(&service.SettingService{})
	id := addClient(t, "a.smirnova", "pw-12345").Id
	codes := enableTOTP(t, svc, id)
	before := storedClient(t, id)
	if err := svc.ResetTwoFactor(id); err != nil {
		t.Fatal(err)
	}
	after := storedClient(t, id)
	if after.Portal2faMethod != "" || after.Portal2faSecret != "" || after.Portal2faLastStep != 0 {
		t.Fatalf("left after the reset: %q %q %d", after.Portal2faMethod, after.Portal2faSecret, after.Portal2faLastStep)
	}
	if ok, _ := svc.useRecoveryCode(&before, codes[0]); ok {
		t.Fatal("a recovery code survived the reset")
	}
	if err := svc.ResetTwoFactor(9999); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("resetting an unknown client: %v, want ErrRecordNotFound", err)
	}
}

func TestTwoFactorNeverLeavesInTheClientJSON(t *testing.T) {
	initPortalDB(t)
	svc := New(&service.SettingService{})
	id := addClient(t, "a.smirnova", "").Id
	enableTOTP(t, svc, id)
	rec := storedClient(t, id)
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), testSecret) || strings.Contains(strings.ToLower(string(raw)), "2fa") {
		t.Fatalf("client JSON shows the second factor: %s", raw)
	}
}

func TestSecretIsEncryptedAtRest(t *testing.T) {
	initPortalDB(t)
	codec, err := nodetoken.NewCodec(nodetoken.ModeRequired, &nodetoken.Keyring{ActiveID: "k1", Keys: map[string][32]byte{"k1": {1, 2, 3}}})
	if err != nil {
		t.Fatal(err)
	}
	nodetoken.Init(codec)
	t.Cleanup(func() { nodetoken.Init(nil) })
	svc := New(&service.SettingService{})
	id := addClient(t, "a.smirnova", "").Id
	enableTOTP(t, svc, id)
	rec := storedClient(t, id)
	if !nodetoken.IsEncrypted(rec.Portal2faSecret) || strings.Contains(rec.Portal2faSecret, testSecret) {
		t.Fatalf("stored secret = %q, want ciphertext", rec.Portal2faSecret)
	}
	now := time.Unix(1_800_000_015, 0)
	if ok, err := svc.useTOTP(&rec, codeAt(now), now); !ok || err != nil {
		t.Fatalf("a code against the encrypted secret: %v, %v", ok, err)
	}
	// A secret copied into another client's row must not work there.
	other := storedClient(t, addClient(t, "d.volkov", "").Id)
	other.Portal2faSecret = rec.Portal2faSecret
	if ok, err := svc.useTOTP(&other, codeAt(now), now); ok || err == nil {
		t.Fatalf("another client's secret: %v, %v; want an error", ok, err)
	}
}
