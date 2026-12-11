package controller

import (
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/web/middleware"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/web/service"

	"github.com/gin-gonic/gin"
)

// MtprotoEngineController exposes the switch between mtg/tproxy-server and telemt.
type MtprotoEngineController struct {
	svc *service.MtprotoEngineService
}

func NewMtprotoEngineController(g *gin.RouterGroup, svc *service.MtprotoEngineService) *MtprotoEngineController {
	a := &MtprotoEngineController{svc: svc}
	g.GET("/status", a.status)
	g.POST("/switch", a.switchEngine)
	return a
}

func (a *MtprotoEngineController) status(c *gin.Context) {
	jsonObj(c, a.svc.Status(), nil)
}

func (a *MtprotoEngineController) switchEngine(c *gin.Context) {
	req, ok := middleware.BindJSONAndValidate[service.MtprotoEngineSwitchRequest](c)
	if !ok {
		return
	}
	status, err := a.svc.Switch(req.Engine)
	jsonObj(c, status, err)
}
