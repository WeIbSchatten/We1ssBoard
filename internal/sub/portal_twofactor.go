package sub

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database/model"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/logger"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/web/clientip"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/web/service/portal"
)

// holdLogin answers a right password with a challenge; apps that know no second step show the error.
func (a *PortalController) holdLogin(c *gin.Context, rec *model.ClientRecord, login portal.Login) {
	pending, err := a.factor.Begin(rec, login)
	status, code := http.StatusForbidden, "two_factor_required"
	if err != nil {
		if pending.Challenge == "" {
			factorError(c, err)
			return
		}
		// The code did not go out, but a recovery code still ends this login.
		status, code = factorStatus(c, err)
	}
	c.AbortWithStatusJSON(status, gin.H{
		"error": code, "challenge": pending.Challenge, "method": pending.Method, "emailHint": pending.EmailHint,
	})
}

func (a *PortalController) verifyLogin(c *gin.Context) {
	var req struct {
		Challenge string `json:"challenge"`
		Code      string `json:"code"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		portalError(c, http.StatusBadRequest, "bad_request")
		return
	}
	rec, login, err := a.factor.Finish(req.Challenge, req.Code)
	if err != nil {
		factorError(c, err)
		return
	}
	a.grantLogin(c, rec, login)
}

func (a *PortalController) resendLoginCode(c *gin.Context) {
	var req struct {
		Challenge string `json:"challenge"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		portalError(c, http.StatusBadRequest, "bad_request")
		return
	}
	a.answerFactor(c, a.factor.Resend(req.Challenge))
}

func (a *PortalController) setupFactor(c *gin.Context) {
	var req struct {
		Method   string `json:"method"`
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || (req.Method != portal.TwoFactorTOTP && req.Method != portal.TwoFactorEmail) {
		portalError(c, http.StatusBadRequest, "bad_request")
		return
	}
	rec, ip := portalClient(c), clientip.RemoteIP(c)
	if until, ok := a.limiter.Allow(ip, rec.Email); !ok {
		factorError(c, &portal.WaitError{Until: until})
		return
	}
	setup, err := a.factor.StartSetup(rec, req.Password, req.Method, c.GetHeader("Accept-Language"))
	if errors.Is(err, portal.ErrInvalidCredentials) {
		a.limiter.RegisterFailure(ip, rec.Email)
		portalError(c, http.StatusBadRequest, "wrong_password")
		return
	}
	if err != nil {
		factorError(c, err)
		return
	}
	setNoCacheHeaders(c)
	c.JSON(http.StatusOK, setup)
}

func (a *PortalController) enableFactor(c *gin.Context) {
	a.withCode(c, func(rec *model.ClientRecord, code string) {
		answerRecoveryCodes(c)(a.factor.Enable(rec, code))
	})
}

func (a *PortalController) newRecoveryCodes(c *gin.Context) {
	a.withCode(c, func(rec *model.ClientRecord, code string) {
		answerRecoveryCodes(c)(a.factor.NewRecoveryCodes(rec, code))
	})
}

func (a *PortalController) disableFactor(c *gin.Context) {
	a.withCode(c, func(rec *model.ClientRecord, code string) { a.answerFactor(c, a.factor.Disable(rec, code)) })
}

func (a *PortalController) sendFactorCode(c *gin.Context) {
	a.answerFactor(c, a.factor.MailCode(portalClient(c), c.GetHeader("Accept-Language")))
}

func (a *PortalController) withCode(c *gin.Context, do func(rec *model.ClientRecord, code string)) {
	var req struct {
		Code string `json:"code"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		portalError(c, http.StatusBadRequest, "bad_request")
		return
	}
	do(portalClient(c), req.Code)
}

func answerRecoveryCodes(c *gin.Context) func([]string, error) {
	return func(codes []string, err error) {
		if err != nil {
			factorError(c, err)
			return
		}
		setNoCacheHeaders(c)
		c.JSON(http.StatusOK, gin.H{"recoveryCodes": codes})
	}
}

func (a *PortalController) answerFactor(c *gin.Context, err error) {
	if err != nil {
		factorError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func factorError(c *gin.Context, err error) {
	status, code := factorStatus(c, err)
	portalError(c, status, code)
}

// factorStatus turns an error of the second step into an answer; a wait also sets Retry-After.
func factorStatus(c *gin.Context, err error) (int, string) {
	var wait *portal.WaitError
	switch {
	case errors.As(err, &wait):
		c.Header("Retry-After", strconv.Itoa(int(math.Ceil(time.Until(wait.Until).Seconds()))))
		return http.StatusTooManyRequests, "too_many_attempts"
	case errors.Is(err, portal.ErrBadCode):
		return http.StatusBadRequest, "wrong_code"
	case errors.Is(err, portal.ErrLoginGone):
		return http.StatusBadRequest, "login_expired"
	case errors.Is(err, portal.ErrMail):
		return http.StatusServiceUnavailable, "email_unavailable"
	case errors.Is(err, portal.ErrByDirectory):
		return http.StatusForbidden, "two_factor_by_directory"
	case errors.Is(err, portal.ErrFactorOn):
		return http.StatusConflict, "two_factor_on"
	case errors.Is(err, portal.ErrFactorOff):
		return http.StatusConflict, "two_factor_off"
	default:
		logger.Warning("portal: second factor:", err)
		return http.StatusInternalServerError, "internal"
	}
}
