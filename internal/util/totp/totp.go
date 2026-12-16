package totp

import (
	"crypto/subtle"
	"time"

	"github.com/xlzd/gotp"
)

// SkewWindows is how many 30s steps around now VerifyWithSkew accepts.
// Standard TOTP clock-drift tolerance, see upstream issue #6535.
const SkewWindows = 1

// MatchStep reports which 30s step within SkewWindows of now the code belongs to, so a caller can
// refuse a step it has already accepted.
func MatchStep(secret, code string, now time.Time) (int64, bool) {
	generator := gotp.NewDefaultTOTP(secret)
	current := now.Unix() / 30
	for step := current - SkewWindows; step <= current+SkewWindows; step++ {
		if subtle.ConstantTimeCompare([]byte(generator.At(step*30)), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

// VerifyWithSkew accepts the code for the current step plus/minus SkewWindows.
func VerifyWithSkew(secret, code string, now time.Time) bool {
	totp := gotp.NewDefaultTOTP(secret)
	for i := -SkewWindows; i <= SkewWindows; i++ {
		if totp.AtTime(now.Add(time.Duration(i*30)*time.Second)) == code {
			return true
		}
	}
	return false
}
