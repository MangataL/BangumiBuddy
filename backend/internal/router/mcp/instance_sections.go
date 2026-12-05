package mcp

import (
	"math"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/MangataL/BangumiBuddy/internal/discovery"
	"github.com/MangataL/BangumiBuddy/internal/downloader"
	downloadadapter "github.com/MangataL/BangumiBuddy/internal/downloader/adapter"
	"github.com/MangataL/BangumiBuddy/internal/meta/tmdb"
	"github.com/MangataL/BangumiBuddy/internal/network"
	noticeadapter "github.com/MangataL/BangumiBuddy/internal/notice/adapter"
	"github.com/MangataL/BangumiBuddy/internal/repository/viper"
	"github.com/MangataL/BangumiBuddy/internal/scrape"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/subscriber/washer"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
	"github.com/MangataL/BangumiBuddy/pkg/cronexpr"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle/ass"
)

func instanceSections() []instanceSection {
	qbitHost := field("host", "host", "string", "qBittorrent Web UI 的 HTTP 或 HTTPS 地址。读取时仅显示协议、主机和端口")
	qbitHost.originOnly = true

	return []instanceSection{
		section(viper.ComponentNameDownloader, settingsFields{
			enumField("downloadType", "download_type", "下载器类型，空字符串表示停用", "", "qbittorrent"),
			settingsObject("qbittorrent", "qbittorrent",
				qbitHost,
				field("username", "username", "string", "qBittorrent 用户名"),
				secret("password", "password", "qBittorrent 密码")),
		}, nil, validateInstanceDownloader),
		section[downloader.Config](viper.ComponentNameDownloadManager, settingsFields{
			field("tvSavePath", "tv_save_path", "string", "下载器中的番剧保存路径"),
			field("movieSavePath", "movie_save_path", "string", "下载器中的剧场版保存路径"),
		}, nil, nil),
		section[tmdb.Config](viper.ComponentNameTMDB, settingsFields{
			secret("tmdbToken", "tmdb_token", "TMDB API 读取令牌"),
			field("alternateURL", "alternate_url", "boolean", "使用 TMDB 备用地址"),
		}, nil, nil),
		section(viper.ComponentNameSubscriber, settingsFields{
			field("rssCheckInterval", "rss_check_interval", "integer", "RSS 检查间隔，单位为分钟，必须大于 0"),
			field("includeRegs", "include_regs", "array", "全局包含规则，使用 Go 正则表达式"),
			field("excludeRegs", "exclude_regs", "array", "全局排除规则，使用 Go 正则表达式"),
			field("autoStop", "auto_stop", "boolean", "番剧完结后自动停止订阅"),
		}, nil, validateInstanceSubscriber),
		section(viper.ComponentNameWash, settingsFields{
			field("enablePriorityEpisodeWash", "enable_priority_episode_wash", "boolean", "启用优先字幕组的逐集洗版"),
			field("enableScheduledGroupWash", "enable_scheduled_group_wash", "boolean", "启用定时字幕组洗版"),
			field("scheduledWashCron", "scheduled_wash_cron", "string", "定时洗版的标准 5 段 Cron，例如 0 4 * * *"),
			field("enableSameGroupVersionWash", "enable_same_group_version_wash", "boolean", "启用同字幕组版本升级洗版"),
		}, func(c *washer.Config) { c.ScheduledWashCron = washer.NormalizeWashCron(c.ScheduledWashCron) },
			func(c *washer.Config) error {
				if err := c.Validate(); err != nil {
					return settingsValidationError("scheduledWashCron 必须是标准 5 段 Cron")
				}
				return nil
			}),
		section(viper.ComponentNameDiscovery, settingsFields{
			field("mikanHost", "mikan_host", "string", "蜜柑计划的域名，可包含端口"),
		}, nil, validateInstanceDiscovery),
		section(viper.ComponentNameNetwork, settingsFields{
			field("proxyEnabled", "proxy_enabled", "boolean", "启用网络代理"),
			enumField("proxyType", "proxy_type", "代理协议", "http", "socks5"),
			field("proxyHost", "proxy_host", "string", "代理主机名或 IP，不含协议和端口"),
			field("proxyPort", "proxy_port", "integer", "代理端口，启用时为 1 至 65535"),
		}, nil, func(c *network.Config) error {
			if c.ProxyPort < 0 || c.ProxyPort > 65535 {
				return settingsValidationError("proxyPort 必须在 0 至 65535 之间")
			}
			if err := network.Validate(*c); err != nil {
				return settingsValidationError("代理设置无效，请检查 proxyType、proxyHost 和 proxyPort")
			}
			return nil
		}),
		section(viper.ComponentNameTransfer, settingsFields{
			field("interval", "interval", "integer", "转移检查间隔，单位为分钟，必须大于 0"),
			field("tvPath", "tv_path", "string", "番剧媒体库路径"),
			field("tvFormat", "tv_format", "string", "番剧转移命名模板"),
			field("moviePath", "movie_path", "string", "剧场版媒体库路径"),
			field("movieFormat", "movie_format", "string", "剧场版转移命名模板"),
			enumField("transferType", "transfer_type", "文件链接方式", "hardlink", "softlink"),
			settingsObject("subtitleRename", "subtitle_rename",
				field("enabled", "enabled", "boolean", "启用字幕重命名"),
				field("simpleChineseExts", "simple_chinese_exts", "array", "简体中文字幕匹配后缀"),
				field("simpleChineseRenameExt", "simple_chinese_rename_ext", "string", "简体中文字幕目标后缀"),
				field("traditionalChineseExts", "traditional_chinese_exts", "array", "繁体中文字幕匹配后缀"),
				field("traditionalChineseRenameExt", "traditional_chinese_rename_ext", "string", "繁体中文字幕目标后缀")),
			field("enableSubtitleSubset", "enable_subtitle_subset", "boolean", "转移时对子集化支持的字幕进行字体子集化"),
			field("ignoreSubsetError", "ignore_subset_error", "boolean", "忽略字体子集化错误"),
		}, nil, func(c *transfer.Config) error { return validateInstanceInterval("interval", c.Interval) }),
		section[noticeadapter.Config](viper.ComponentNameNotice, settingsFields{
			field("enabled", "enabled", "boolean", "启用通知"),
			enumField("type", "type", "通知渠道，空字符串表示未选择", "", "telegram", "email", "bark"),
			settingsObject("telegram", "telegram",
				secret("token", "token", "Telegram 机器人令牌"),
				field("chatID", "chat_id", "integer", "Telegram 聊天 ID")),
			settingsObject("email", "email",
				field("host", "host", "string", "SMTP 主机名"),
				field("username", "username", "string", "SMTP 用户名"),
				secret("password", "password", "SMTP 密码"),
				field("from", "from", "string", "发件人地址"),
				field("to", "to", "array", "收件人地址列表"),
				field("ssl", "ssl", "boolean", "启用 SSL")),
			settingsObject("bark", "bark",
				secret("serverPath", "server_path", "包含设备密钥的 Bark 推送地址"),
				field("sound", "sound", "string", "Bark 通知铃声"),
				enumField("interruption", "interruption", "Bark 中断级别", "active", "timeSensitive", "passive", "critical"),
				field("autoSave", "auto_save", "boolean", "自动保存 Bark 通知")),
			settingsObject("noticePoints", "notice_points",
				field("subscriptionUpdated", "subscription_updated", "boolean", "订阅更新通知"),
				field("downloaded", "downloaded", "boolean", "下载完成通知"),
				field("transferred", "transferred", "boolean", "转移完成通知"),
				field("versionUpdated", "version_updated", "boolean", "版本升级通知"),
				field("washed", "washed", "boolean", "洗版完成通知"),
				field("error", "error", "boolean", "错误通知")),
		}, nil, nil),
		section[ass.FontSubsetterConfig](viper.ComponentNameSubtitleOperator, settingsFields{
			field("useOTF", "use_otf", "boolean", "使用 OTF 字体"),
			field("useSimilarFont", "use_similar_font", "boolean", "允许使用相似字体"),
			field("useSystemFontsDir", "use_system_fonts_dir", "boolean", "搜索系统字体目录"),
			field("coverExistSubFont", "cover_exist_sub_font", "boolean", "覆盖已有的子集字体"),
			field("generateNewFile", "generate_new_file", "boolean", "子集化时生成新字幕文件"),
			field("checkGlyphs", "check_glyphs", "boolean", "检查字体字形覆盖"),
		}, nil, nil),
		section(viper.ComponentNameScraper, settingsFields{
			field("enable", "enable", "boolean", "启用媒体库缺失元数据补全"),
			field("checkCron", "check_cron", "string", "元数据补全的标准 5 段 Cron，例如 0 1 * * *"),
		}, func(c *scrape.Config) {
			if strings.TrimSpace(c.CheckCron) == "" {
				c.CheckCron = scrape.DefaultCheckCron
			}
		}, func(c *scrape.Config) error {
			if _, err := cronexpr.Parse(c.CheckCron); err != nil {
				return settingsValidationError("checkCron 必须是标准 5 段 Cron")
			}
			return nil
		}),
	}
}

func validateInstanceDownloader(c *downloadadapter.Config) error {
	if (c.DownloadType == "qbittorrent" || c.QBitTorrent.Host != "") && parseInstanceHTTPAddress(c.QBitTorrent.Host) == nil {
		return settingsValidationError("qbittorrent.host 必须是有效的 HTTP 或 HTTPS 地址")
	}
	return nil
}

func validateInstanceSubscriber(c *subscriber.Config) error {
	if err := validateInstanceInterval("rssCheckInterval", c.RSSCheckInterval); err != nil {
		return err
	}
	for _, patterns := range [][]string{c.IncludeRegs, c.ExcludeRegs} {
		for _, pattern := range patterns {
			if _, err := regexp.Compile(pattern); err != nil {
				return settingsValidationError("includeRegs 和 excludeRegs 必须使用有效的 Go 正则表达式")
			}
		}
	}
	return nil
}

func validateInstanceDiscovery(c *discovery.Config) error {
	host := c.MikanHost
	parsed, err := url.Parse("https://" + host)
	if err != nil || parsed.Hostname() == "" || strings.ContainsAny(host, "/\\@?# \t\r\n") {
		return settingsValidationError("mikanHost 必须是域名，可以包含端口")
	}
	return nil
}

func validateInstanceInterval(field string, minutes int) error {
	if minutes <= 0 || int64(minutes) > math.MaxInt64/int64(time.Minute) {
		return settingsValidationError(field + " 必须是有效的正整数分钟数")
	}
	return nil
}
