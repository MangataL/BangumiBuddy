package gin

import (
	"net/http"

	"github.com/MangataL/BangumiBuddy/pkg/errs"
	"github.com/gin-gonic/gin"
)

func (r *Router) GetUpgrade(c *gin.Context) {
	status, err := r.upgrade.Status(r.repo)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, status)
}

func (r *Router) AcknowledgeUpgrade(c *gin.Context) {
	var request struct {
		Version string `json:"version" binding:"required"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		writeError(c, errs.NewBadRequest("请提供已展示的版本号"))
		return
	}
	if err := r.upgrade.Acknowledge(request.Version); err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
