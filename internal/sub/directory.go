package sub

import (
	"github.com/gin-gonic/gin"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/web/service"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/web/service/portal"
)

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
