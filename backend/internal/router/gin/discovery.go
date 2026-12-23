package gin

import (
	"cmp"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/MangataL/BangumiBuddy/internal/discovery"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/pkg/errs"
)

func (r *Router) RegisterCatalogs(root *gin.RouterGroup) {
	for name, catalog := range r.catalogs {
		routes := catalogRoutes{
			Catalog:    catalog,
			subscriber: r.subscriber,
		}
		group := root.Group("/" + name)
		group.GET("/bangumis", routes.list)
		group.GET("/search", routes.search)
		group.GET("/bangumis/:id/preview", routes.preview)
		group.GET("/bangumis/:id/groups/:groupID/resources", routes.resources)
		group.POST("/rss/parse", routes.parseRSS)
	}
}

type catalogRoutes struct {
	discovery.Catalog
	subscriber subscriber.Interface
}

func (r catalogRoutes) list(c *gin.Context) {
	var req discovery.ListBangumiReq
	if err := c.ShouldBindQuery(&req); err != nil {
		writeError(c, err)
		return
	}
	bangumis, err := r.ListBangumis(c.Request.Context(), req)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, bangumis)
}

func (r catalogRoutes) search(c *gin.Context) {
	var req discovery.SearchReq
	if err := c.ShouldBindQuery(&req); err != nil {
		writeError(c, err)
		return
	}
	resp, err := r.Search(c.Request.Context(), req)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, resp)
}

func (r catalogRoutes) preview(c *gin.Context) {
	detail, err := r.GetBangumiPreview(c.Request.Context(), c.Param("id"))
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, detail)
}

func (r catalogRoutes) resources(c *gin.Context) {
	var req struct {
		Take int `form:"take" binding:"min=0,max=5000"`
	}
	if err := c.ShouldBindQuery(&req); err != nil {
		writeError(c, err)
		return
	}
	page, err := r.GetGroupResources(c.Request.Context(), c.Param("id"), c.Param("groupID"), req.Take)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, page)
}

func (r catalogRoutes) parseRSS(c *gin.Context) {
	var req struct {
		BangumiID       string `json:"bangumiID"`
		GroupID         string `json:"groupID"`
		MikanBangumiID  string `json:"mikanBangumiID"`
		MikanSubgroupID string `json:"mikanSubgroupID"`
		BgmID           string `json:"bgmID"`
		GroupSlug       string `json:"groupSlug"`
		TMDBID          int    `json:"tmdbID"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, err)
		return
	}
	bangumiID := cmp.Or(req.BangumiID, req.MikanBangumiID, req.BgmID)
	groupID := cmp.Or(req.GroupID, req.MikanSubgroupID, req.GroupSlug)
	if bangumiID == "" || groupID == "" {
		writeError(c, errs.NewBadRequest("缺少番剧或字幕组标识"))
		return
	}
	link, err := r.BuildRSSLink(bangumiID, groupID)
	if err != nil {
		writeError(c, err)
		return
	}
	resp, err := r.subscriber.ParseRSS(c.Request.Context(), subscriber.ParserRSSReq{
		RSSLink: link,
		TMDBID:  req.TMDBID,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, resp)
}

func (r *Router) BatchDiscoveryReleaseGroups(c *gin.Context) {
	var req discovery.BatchReleaseGroupsReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, err)
		return
	}
	resp, err := r.discovery.BatchReleaseGroups(c.Request.Context(), req)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, resp)
}

func (r *Router) GetDiscoveryBangumi(c *gin.Context) {
	detail, err := r.discovery.GetBangumiDetail(c.Request.Context(), c.Param("id"))
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, detail)
}

func (r *Router) ParseDiscoveryCandidateRSS(c *gin.Context) {
	var req discovery.CandidateRSSReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, err)
		return
	}
	resp, err := r.web.ParseDiscoveryCandidateRSS(c.Request.Context(), req)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, resp)
}
