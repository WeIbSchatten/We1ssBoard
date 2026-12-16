package sub

import (
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/web/service"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/web/service/portal"
)

// A We1ssConnect that sends featuresHeader with autoOnlyFeature shows no servers when told policyAutoOnly.
const (
	featuresHeader  = "X-We1ssConnect-Features"
	autoOnlyFeature = "auto-only"
	policyHeader    = "X-We1ssBoard-Policy"
	policyAutoOnly  = "auto-only"
)

var telegramLinkPrefixes = []string{"tg://", "https://t.me/proxy?", "https://t.me/socks?", "https://t.me/webproxy?"}

// denyRestricted answers a restricted client's subscription link exactly like an unknown subId.
func (a *SUBController) denyRestricted(c *gin.Context) {
	restricted, err := portal.New(&service.SettingService{}).RestrictedSubID(c.Param("subid"))
	if err != nil || restricted {
		writeSubError(c, err)
		c.Abort()
		return
	}
	c.Next()
}

// requireUnrestricted refuses key management to a client who may not see its keys.
func (a *PortalController) requireUnrestricted(c *gin.Context) {
	restricted, err := a.svc.Restricted(portalClient(c))
	if err != nil {
		portalError(c, http.StatusInternalServerError, "internal")
		return
	}
	if restricted {
		portalError(c, http.StatusForbidden, "directory_restricted")
		return
	}
	c.Next()
}

func appHidesServers(c *gin.Context) bool {
	for feature := range strings.SplitSeq(c.GetHeader(featuresHeader), ",") {
		if strings.EqualFold(strings.TrimSpace(feature), autoOnlyFeature) {
			return true
		}
	}
	return false
}

// dropTelegramLinks removes Telegram proxy links, which carry secrets, from a subscription entry.
func dropTelegramLinks(entry string) string {
	var kept []string
	for line := range strings.SplitSeq(entry, "\n") {
		isTelegram := slices.ContainsFunc(telegramLinkPrefixes, func(prefix string) bool { return strings.HasPrefix(line, prefix) })
		if !isTelegram {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}
