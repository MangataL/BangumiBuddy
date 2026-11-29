package gin

import (
	"net/http"

	"github.com/MangataL/BangumiBuddy/internal/scrape"
	"github.com/MangataL/BangumiBuddy/internal/upgrade"
	"github.com/MangataL/BangumiBuddy/pkg/errs"
	"github.com/gin-gonic/gin"
)

type scraperScheduleAction struct {
	Kind                  string `json:"kind"`
	PreviousIntervalHours int    `json:"previousIntervalHours"`
	CheckCron             string `json:"checkCron"`
}

func (r *Router) GetUpgrade(c *gin.Context) {
	status, err := r.upgrade.Status()
	if err != nil {
		writeError(c, err)
		return
	}
	actions := []scraperScheduleAction{}
	if hours := r.repo.LegacyScraperIntervalHours(); hours > 0 {
		actions = append(actions, scraperScheduleAction{"scraper-check-cron", hours, scrape.DefaultCheckCron})
	}
	c.JSON(http.StatusOK, struct {
		upgrade.Status
		PendingActions []scraperScheduleAction `json:"pendingActions"`
	}{status, actions})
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
