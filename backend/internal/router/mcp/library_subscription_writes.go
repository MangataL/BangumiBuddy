package mcp

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/MangataL/BangumiBuddy/internal/mcpoauth"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
)

type libraryCreateSubscriptionInput struct {
	libraryRSSSource
	Season          int          `json:"season" jsonschema:"TMDB 季数，必须大于 0"`
	TMDBID          int          `json:"tmdbID" jsonschema:"TMDB 剧集 ID，必须大于 0"`
	ReleaseGroup    string       `json:"releaseGroup" jsonschema:"发布组名称"`
	EpisodeTotalNum int          `json:"episodeTotalNum" jsonschema:"本季总集数，必须大于 0"`
	IncludeRegs     []string     `json:"includeRegs,omitempty" jsonschema:"资源标题必须匹配的正则表达式"`
	ExcludeRegs     []string     `json:"excludeRegs,omitempty" jsonschema:"匹配任意一条就排除资源的正则表达式"`
	EpisodeOffset   int          `json:"episodeOffset,omitempty" jsonschema:"应用于原标题集数的偏移"`
	Priority        int          `json:"priority,omitempty" jsonschema:"同一季内数值越大优先级越高"`
	EpisodeLocation string       `json:"episodeLocation,omitempty" jsonschema:"标题中用于定位集数的规则"`
	AirWeekday      time.Weekday `json:"airWeekday,omitempty" jsonschema:"播出日，0 为周日，6 为周六。省略时用 0"`
}

type libraryUpdateSubscriptionInput struct {
	librarySubscriptionID
	Active          bool         `json:"active" jsonschema:"true 启用，false 停用"`
	IncludeRegs     []string     `json:"includeRegs" jsonschema:"替换原有包含规则，用空数组清除"`
	ExcludeRegs     []string     `json:"excludeRegs" jsonschema:"替换原有排除规则，用空数组清除"`
	EpisodeOffset   int          `json:"episodeOffset" jsonschema:"替换集数偏移，变更时同步调整已记录的最新集数"`
	Priority        int          `json:"priority" jsonschema:"同一季内数值越大优先级越高"`
	EpisodeLocation string       `json:"episodeLocation" jsonschema:"替换定位集数的规则，用空字符串清除"`
	EpisodeTotalNum int          `json:"episodeTotalNum" jsonschema:"替换总集数"`
	AirWeekday      time.Weekday `json:"airWeekday" jsonschema:"播出日，0 为周日，6 为周六"`
}

type librarySetRSSProcessedInput struct {
	librarySubscriptionID
	GUIDs     []string `json:"guids,omitempty" jsonschema:"RSS 匹配条目返回的 guid，可与 itemIDs 一起使用"`
	ItemIDs   []string `json:"itemIDs,omitempty" jsonschema:"当前 RSS 匹配条目返回的 itemID，可与 guids 一起使用"`
	Processed bool     `json:"processed" jsonschema:"true 标记为已处理，false 清除标记"`
}

type libraryDeleteSubscriptionInput struct {
	librarySubscriptionID
	DeleteFiles bool `json:"deleteFiles,omitempty" jsonschema:"true 同时删除下载文件和已转移文件。省略或 false 保留文件"`
}

func registerLibrarySubscriptionWrites(c *catalog, d Dependencies) {
	const scope = mcpoauth.SubscriptionWrite
	addTool(c, scope, "create_subscription", "创建并启用订阅。必须提供 RSS 地址或蜜柑候选项、TMDB 剧集 ID、季数、发布组和总集数。已启用的订阅会被定时下载任务处理。", write,
		func(ctx context.Context, in libraryCreateSubscriptionInput) (librarySubscription, error) {
			if in.Season <= 0 || in.TMDBID <= 0 || in.EpisodeTotalNum <= 0 || strings.TrimSpace(in.ReleaseGroup) == "" {
				return librarySubscription{}, errors.New("季数、TMDB 剧集 ID 和总集数必须为正整数，发布组不能为空")
			}
			link, err := in.rssLink(d.Discovery)
			if err != nil {
				return librarySubscription{}, err
			}
			item, err := d.Subscriber.Subscribe(ctx, subscriber.SubscribeReq{
				RSSLink: link, Season: in.Season, TMDBID: in.TMDBID, ReleaseGroup: in.ReleaseGroup,
				EpisodeTotalNum: in.EpisodeTotalNum, IncludeRegs: in.IncludeRegs, ExcludeRegs: in.ExcludeRegs,
				EpisodeOffset: in.EpisodeOffset, Priority: in.Priority, EpisodeLocation: in.EpisodeLocation,
				AirWeekday: in.AirWeekday,
			})
			return librarySubscriptionView(item), libraryServiceError(err, "创建订阅失败")
		})
	addTool(c, scope, "update_subscription", "整体替换订阅的可编辑配置。提交启用状态、两组匹配规则、集数偏移、优先级、集数定位规则、总集数和播出日。可先读取当前订阅。", write,
		func(ctx context.Context, in libraryUpdateSubscriptionInput) (empty, error) {
			if err := in.validate(); err != nil {
				return empty{}, err
			}
			err := d.Subscriber.UpdateSubscription(ctx, subscriber.UpdateSubscribeReq{
				SubscriptionID: in.SubscriptionID, Active: in.Active, IncludeRegs: in.IncludeRegs, ExcludeRegs: in.ExcludeRegs,
				EpisodeOffset: in.EpisodeOffset, Priority: in.Priority, EpisodeLocation: in.EpisodeLocation,
				EpisodeTotalNum: in.EpisodeTotalNum, AirWeekday: in.AirWeekday,
			})
			return empty{}, libraryServiceError(err, "更新订阅失败")
		})
	addTool(c, scope, "set_rss_processed", "设置或清除指定 RSS 条目的已处理标记，影响后续订阅下载。用 list_rss_matches 获取条目标识，至少提供一个 guid 或 itemID。", write,
		func(ctx context.Context, in librarySetRSSProcessedInput) (empty, error) {
			if err := in.validate(); err != nil {
				return empty{}, err
			}
			guids, err := in.resolveGUIDs(ctx, d.Subscriber)
			if err != nil {
				return empty{}, err
			}
			err = d.Subscriber.MarkRSSRecord(ctx, subscriber.MarkRSSRecordReq{
				SubscriptionID: in.SubscriptionID, GUIDs: guids, Processed: in.Processed,
			})
			return empty{}, libraryServiceError(err, "设置 RSS 处理状态失败")
		})
	addTool(c, mcpoauth.DownloadWrite, "run_subscription_download", "立即执行一次订阅下载。符合规则且未处理的条目可能加入下载器，也可能更新 RSS 处理记录。", write,
		func(ctx context.Context, in librarySubscriptionID) (empty, error) {
			if err := in.validate(); err != nil {
				return empty{}, err
			}
			return empty{}, libraryServiceError(d.Subscriber.HandleBangumiSubscription(ctx, in.SubscriptionID), "运行订阅下载失败")
		})
	addTool(c, mcpoauth.DeleteFiles, "delete_subscription", "删除订阅、种子记录和转移记录。设置 deleteFiles 为 true 会同时删除下载文件和已转移文件。默认保留文件。", destructive,
		func(ctx context.Context, in libraryDeleteSubscriptionInput) (empty, error) {
			if err := in.validate(); err != nil {
				return empty{}, err
			}
			return empty{}, libraryServiceError(d.Web.DeleteSubscription(ctx, in.SubscriptionID, in.DeleteFiles), "删除订阅失败")
		})
}

func (in librarySetRSSProcessedInput) resolveGUIDs(ctx context.Context, service subscriber.Interface) ([]string, error) {
	if len(in.GUIDs)+len(in.ItemIDs) == 0 {
		return nil, errors.New("请至少提供一个 guid 或 itemID")
	}
	for _, guid := range in.GUIDs {
		if strings.TrimSpace(guid) == "" {
			return nil, errors.New("RSS 条目 guid 不能为空")
		}
	}
	if len(in.ItemIDs) == 0 {
		return in.GUIDs, nil
	}
	items, err := service.GetRSSMatch(ctx, in.SubscriptionID)
	if err != nil {
		return nil, errors.New("读取当前 RSS 条目失败")
	}
	byID := make(map[string]string, len(items))
	for _, item := range items {
		byID[libraryRSSItemID(item.GUID)] = item.GUID
	}
	guids := make([]string, 0, len(in.GUIDs)+len(in.ItemIDs))
	guids = append(guids, in.GUIDs...)
	for _, id := range in.ItemIDs {
		guid, ok := byID[id]
		if !ok {
			return nil, errors.New("找不到 RSS 条目，请重新运行 list_rss_matches")
		}
		guids = append(guids, guid)
	}
	return guids, nil
}
