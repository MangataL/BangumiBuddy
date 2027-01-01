package gin

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/MangataL/BangumiBuddy/pkg/log"
	"github.com/gin-gonic/gin"
)

// GetLogContent 获取日志文件内容
// GET /apis/v1/logs?level=debug&keyword=error
func GetLogContent(c *gin.Context) {
	entries, err := log.ReadEntries(c.Request.Context(), log.Query{
		Level:   c.Query("level"),
		Keyword: c.Query("keyword"),
		Limit:   parseLogQueryInt(c.Query("limit")),
		Offset:  parseLogQueryInt(c.Query("offset")),
	})
	if c.Request.Context().Err() != nil {
		return
	}
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, log.ErrNoFileName) {
			status = http.StatusOK
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, entries)
}

func parseLogQueryInt(raw string) int {
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0
	}
	return value
}
