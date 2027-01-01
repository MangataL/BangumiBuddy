package gin

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/subscriber/washer"
	"github.com/MangataL/BangumiBuddy/internal/web"
)

const (
	boolTrue = "true"
)

// ParseRSS parses RSS link and returns bangumi info
// GET /apis/v1/bangumis/rss?rss_link=xxx&tmdb_id=xxx
func (r *Router) ParseRSS(c *gin.Context) {
	var req subscriber.ParserRSSReq
	if err := c.ShouldBindQuery(&req); err != nil {
		writeError(c, err)
		return
	}

	rsp, err := r.subscriber.ParseRSS(c.Request.Context(), req)
	if err != nil {
		writeError(c, err)
		return
	}

	c.JSON(http.StatusOK, rsp)
}

// Subscribe 处理订阅番剧请求
// POST /apis/v1/bangumis
func (r *Router) Subscribe(c *gin.Context) {
	var req subscriber.SubscribeReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, err)
		return
	}

	bangumi, err := r.subscriber.Subscribe(c.Request.Context(), req)
	if err != nil {
		writeError(c, err)
		return
	}

	c.JSON(http.StatusCreated, bangumi)
}

// GetBangumi 获取番剧信息
// GET /apis/v1/bangumis/:id
func (r *Router) GetBangumi(c *gin.Context) {
	id := c.Param("id")
	bangumi, err := r.subscriber.Get(c.Request.Context(), id)
	if err != nil {
		writeError(c, err)
		return
	}

	c.JSON(http.StatusOK, bangumi)
}

type bangumiCard struct {
	BangumiName   string                        `json:"bangumiName"`
	Season        int                           `json:"season"`
	PosterURL     string                        `json:"posterURL"`
	AirWeekday    time.Weekday                  `json:"airWeekday"`
	ReleaseGroups []web.ReleaseGroupSubsription `json:"releaseGroups"`
}

// ListBangumisBase 列出所有订阅
// GET /apis/v1/bangumis/base?fuzz_name=xxx&active=true&summary=true
func (r *Router) ListBangumisBase(c *gin.Context) {
	var req struct {
		subscriber.ListBangumiReq
		Summary bool `form:"summary"`
	}
	if err := c.ShouldBindQuery(&req); err != nil {
		writeError(c, err)
		return
	}
	req.CardsOnly = req.Summary
	bangumiList, err := r.web.ListBangumis(c.Request.Context(), req.ListBangumiReq)
	if err != nil {
		writeError(c, err)
		return
	}

	if !req.CardsOnly {
		c.JSON(http.StatusOK, bangumiList)
		return
	}
	cards := make([]bangumiCard, len(bangumiList))
	for i, b := range bangumiList {
		cards[i] = bangumiCard{BangumiName: b.BangumiName, Season: b.Season, PosterURL: b.PosterURL,
			AirWeekday: b.AirWeekday, ReleaseGroups: b.ReleaseGroups}
	}
	c.JSON(http.StatusOK, cards)
}

// ListCleanableSubscriptions GET /apis/v1/bangumis/cleanable?active=true
func (r *Router) ListCleanableSubscriptions(c *gin.Context) {
	var req subscriber.ListBangumiReq
	if err := c.ShouldBindQuery(&req); err != nil {
		writeError(c, err)
		return
	}
	ids, err := r.web.ListCleanableSubscriptionIDs(c.Request.Context(), req)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, ids)
}

// ListBangumis 列出所有订阅
// GET /apis/v1/bangumis?fuzz_name=xxx&active=true
func (r *Router) ListBangumis(c *gin.Context) {
	var req subscriber.ListBangumiReq
	if err := c.ShouldBindQuery(&req); err != nil {
		writeError(c, err)
		return
	}

	bangumiList, err := r.subscriber.List(c.Request.Context(), req)
	if err != nil {
		writeError(c, err)
		return
	}

	c.JSON(http.StatusOK, bangumiList)
}

// UpdateSubscription 更新订阅
// PUT /apis/v1/bangumis/:id
func (r *Router) UpdateSubscription(c *gin.Context) {
	id := c.Param("id")

	var req subscriber.UpdateSubscribeReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, err)
		return
	}
	req.SubscriptionID = id

	err := r.subscriber.UpdateSubscription(c.Request.Context(), req)
	if err != nil {
		writeError(c, err)
		return
	}

	c.Status(http.StatusOK)
}

// DeleteSubscription 删除订阅
// DELETE /apis/v1/bangumis/:id?delete_files=true
func (r *Router) DeleteSubscription(c *gin.Context) {
	id := c.Param("id")
	deleteFiles := c.Query("delete_files") == boolTrue
	err := r.web.DeleteSubscription(c.Request.Context(), id, deleteFiles)
	if err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusOK)
}

// GetRSSMatch 获取RSS匹配
// GET /apis/v1/bangumis/:id/rss_match
func (r *Router) GetRSSMatch(c *gin.Context) {
	id := c.Param("id")
	match, err := r.subscriber.GetRSSMatch(c.Request.Context(), id)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, match)
}

// PreviewRSSMatch 预览RSS匹配
// POST /apis/v1/bangumis/rss_match/preview
func (r *Router) PreviewRSSMatch(c *gin.Context) {
	var req subscriber.PreviewRSSMatchReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, err)
		return
	}
	matches, err := r.subscriber.PreviewRSSMatch(c.Request.Context(), req)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, matches)
}

type markRSSRecordReq struct {
	GUIDs     []string `json:"guids"`
	Processed bool     `json:"processed"`
}

// MarkRSSRecord 标记RSS记录
// POST /apis/v1/bangumis/:id/rss_match
func (r *Router) MarkRSSRecord(c *gin.Context) {
	id := c.Param("id")
	var req markRSSRecordReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, err)
		return
	}
	err := r.subscriber.MarkRSSRecord(c.Request.Context(), subscriber.MarkRSSRecordReq{
		SubscriptionID: id,
		GUIDs:          req.GUIDs,
		Processed:      req.Processed,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusOK)
}

// HandleBangumiSubscription 处理番剧订阅
// POST /apis/v1/bangumis/:id/download
func (r *Router) HandleBangumiSubscription(c *gin.Context) {
	id := c.Param("id")
	err := r.subscriber.HandleBangumiSubscription(c.Request.Context(), id)
	if err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusOK)
}

// GetBangumiTorrents 获取番剧的torrents
// GET /apis/v1/bangumis/:id/torrents
func (r *Router) GetBangumiTorrents(c *gin.Context) {
	id := c.Param("id")
	torrents, err := r.web.GetBangumiTorrents(c.Request.Context(), id)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, torrents)
}

// GetBangumiEpisodes 获取番剧全部本地单集及各字幕组状态总览
// GET /apis/v1/bangumis/:id/episodes
func (r *Router) GetBangumiEpisodes(c *gin.Context) {
	id := c.Param("id")
	resp, err := r.web.GetBangumiEpisodes(c.Request.Context(), id)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, resp)
}

// GetSubscriptionCalendar 获取订阅日历
// GET /apis/v1/bangumis/calendar
func (r *Router) GetSubscriptionCalendar(c *gin.Context) {
	calendar, err := r.subscriber.GetSubscriptionCalendar(c.Request.Context())
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, calendar)
}

// WashBangumis 手动预览或执行自动洗版
// POST /apis/v1/bangumis/wash
func (r *Router) WashBangumis(c *gin.Context) {
	var req washer.RunReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, err)
		return
	}
	resp, err := r.washer.RunManual(c.Request.Context(), req)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, resp)
}
