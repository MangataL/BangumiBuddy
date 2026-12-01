package gin

import (
	"net/http"

	"github.com/MangataL/BangumiBuddy/internal/downloader/qbittorrent"
	"github.com/gin-gonic/gin"
)

// CheckQBittorrentConnection 检查qBittorrent连通性
// POST /apis/v1/downloader/qbittorrent/check
func (r *Router) CheckQBittorrentConnection(c *gin.Context) {
	var req qbittorrent.Config
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, err)
		return
	}

	if err := qbittorrent.CheckConnection(c.Request.Context(), req); err != nil {
		writeError(c, err)
		return
	}

	c.Status(http.StatusOK)
}
