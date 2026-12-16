package portal

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/crypto/nodetoken"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database/model"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/util/crypto"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/util/totp"
)

// How a client confirms a login; an empty method means the password is enough.
const (
	TwoFactorTOTP  = "totp"
	TwoFactorEmail = "email"
)

const (
	recoveryCodeCount    = 10
	recoveryCodeLength   = 12
	recoveryCodeAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"
)

// secretAAD ties a stored TOTP secret to its client: a row copied to another client does not decrypt.
func secretAAD(clientID int) []byte {
	return []byte("clients/portal_2fa_secret/" + strconv.Itoa(clientID))
}

func decryptSecret(rec *model.ClientRecord) (string, error) {
	if nodetoken.IsEncrypted(rec.Portal2faSecret) && !nodetoken.Enabled() {
		return "", errors.New("the TOTP secret is encrypted but NODE_TOKEN_ENCRYPTION is off")
	}
	return nodetoken.DecryptBound(secretAAD(rec.Id), rec.Portal2faSecret)
}

// saveTwoFactor turns a confirmed second factor on and returns its recovery codes, shown only once.
func (s *Service) saveTwoFactor(clientID int, method, secret string, lastStep int64) ([]string, error) {
	stored, err := nodetoken.EncryptBound(secretAAD(clientID), secret)
	if err != nil {
		return nil, err
	}
	var codes []string
	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := updateTwoFactor(tx, clientID, method, stored, lastStep); err != nil {
			return err
		}
		codes, err = replaceRecoveryCodes(tx, clientID)
		return err
	})
	return codes, err
}

// ResetTwoFactor turns the second factor off and drops its secret and recovery codes.
func (s *Service) ResetTwoFactor(clientID int) error {
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := updateTwoFactor(tx, clientID, "", "", 0); err != nil {
			return err
		}
		return tx.Where("client_id = ?", clientID).Delete(&model.ClientPortalRecoveryCode{}).Error
	})
}

func updateTwoFactor(tx *gorm.DB, clientID int, method, secret string, lastStep int64) error {
	res := tx.Model(&model.ClientRecord{}).Where("id = ?", clientID).Updates(map[string]any{
		"portal_2fa_method": method, "portal_2fa_secret": secret, "portal_2fa_last_step": lastStep,
	})
	if res.Error == nil && res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return res.Error
}

// useTOTP accepts a code of the client's authenticator app once.
func (s *Service) useTOTP(rec *model.ClientRecord, code string, now time.Time) (bool, error) {
	secret, err := decryptSecret(rec)
	if err != nil || secret == "" {
		return false, err
	}
	step, ok := totp.MatchStep(secret, code, now)
	if !ok {
		return false, nil
	}
	// The condition, not a read before it, is what lets only one of two equal requests through.
	res := database.GetDB().Model(&model.ClientRecord{}).
		Where("id = ? AND portal_2fa_method = ? AND portal_2fa_last_step < ?", rec.Id, TwoFactorTOTP, step).
		Update("portal_2fa_last_step", step)
	return res.RowsAffected == 1, res.Error
}

// replaceRecoveryCodes gives the client a new set; the old one stops working.
func replaceRecoveryCodes(tx *gorm.DB, clientID int) ([]string, error) {
	if err := tx.Where("client_id = ?", clientID).Delete(&model.ClientPortalRecoveryCode{}).Error; err != nil {
		return nil, err
	}
	codes := make([]string, recoveryCodeCount)
	rows := make([]model.ClientPortalRecoveryCode, recoveryCodeCount)
	for i := range codes {
		raw, err := randomText(recoveryCodeAlphabet, recoveryCodeLength)
		if err != nil {
			return nil, err
		}
		codes[i] = raw[:4] + "-" + raw[4:8] + "-" + raw[8:]
		rows[i] = model.ClientPortalRecoveryCode{ClientId: clientID, CodeHash: crypto.HashTokenSHA256(raw)}
	}
	return codes, tx.Create(&rows).Error
}

// recoveryCodes selects the client's own codes: older ones belonged to a deleted client with the same id.
func recoveryCodes(rec *model.ClientRecord) *gorm.DB {
	return database.GetDB().Model(&model.ClientPortalRecoveryCode{}).
		Where("client_id = ? AND created_at >= ?", rec.Id, rec.CreatedAt)
}

// useRecoveryCode accepts a recovery code once, however the client typed its case, spaces and dashes.
func (s *Service) useRecoveryCode(rec *model.ClientRecord, typed string) (bool, error) {
	code := strings.Map(func(r rune) rune {
		if strings.ContainsRune(recoveryCodeAlphabet, r) {
			return r
		}
		return -1
	}, strings.ToLower(typed))
	if len(code) != recoveryCodeLength {
		return false, nil
	}
	res := recoveryCodes(rec).Where("code_hash = ?", crypto.HashTokenSHA256(code)).Delete(&model.ClientPortalRecoveryCode{})
	return res.RowsAffected == 1, res.Error
}

func (s *Service) recoveryCodesLeft(rec *model.ClientRecord) (int64, error) {
	var left int64
	err := recoveryCodes(rec).Count(&left).Error
	return left, err
}

// randomText returns length random characters of the alphabet.
func randomText(alphabet string, length int) (string, error) {
	out := make([]byte, length)
	limit := big.NewInt(int64(len(alphabet)))
	for i := range out {
		n, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return "", err
		}
		out[i] = alphabet[n.Int64()]
	}
	return string(out), nil
}

// EncryptSecrets stores every TOTP secret under the active key and returns how many it changed.
func EncryptSecrets() (int, error) {
	codec, db := nodetoken.Active(), database.GetDB()
	var rows []model.ClientRecord
	if err := db.Select("id", "portal_2fa_secret").Where("portal_2fa_secret <> ''").Order("id").Find(&rows).Error; err != nil {
		return 0, err
	}
	changed := 0
	for i := range rows {
		id, old := rows[i].Id, rows[i].Portal2faSecret
		if codec.EncryptedWithActive(old) {
			continue
		}
		secret, err := decryptSecret(&rows[i])
		if err != nil {
			return changed, fmt.Errorf("client %d: %w", id, err)
		}
		stored, err := codec.EncryptBound(secretAAD(id), secret)
		if err != nil {
			return changed, fmt.Errorf("client %d: %w", id, err)
		}
		// Only over the value just read: the client may be changing its second factor right now.
		res := db.Model(&model.ClientRecord{}).Where("id = ? AND portal_2fa_secret = ?", id, old).
			UpdateColumn("portal_2fa_secret", stored)
		if res.Error != nil {
			return changed, res.Error
		}
		changed += int(res.RowsAffected)
	}
	return changed, nil
}
