package mcp

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strconv"

	"github.com/MangataL/BangumiBuddy/internal/downloader/adapter"
	"github.com/MangataL/BangumiBuddy/internal/downloader/qbittorrent"
	"github.com/MangataL/BangumiBuddy/internal/mcpoauth"
	"github.com/MangataL/BangumiBuddy/internal/repository/viper"
	"github.com/MangataL/BangumiBuddy/internal/web"
	"github.com/MangataL/BangumiBuddy/pkg/log"
)

func registerInstance(c *catalog, d Dependencies) {
	registerInstanceSettings(c, d.ConfigRepo)

	addTool(c, mcpoauth.InstanceAdmin, "get_logs", "读取实例日志，支持级别、关键词和分页。日志消息中的凭证及 URL 会被隐藏。", readOnly,
		func(ctx context.Context, in logInput) (logOutput, error) {
			entries, err := log.ReadEntries(ctx, log.Query{Level: in.Level, Keyword: in.Keyword, Limit: in.Limit, Offset: in.Offset})
			if err != nil {
				if errors.Is(err, log.ErrNoFileName) {
					return logOutput{Entries: []log.Entry{}}, nil
				}
				return logOutput{}, errors.New("读取日志失败")
			}
			for i := range entries {
				entries[i].Message = redactInstanceText(entries[i].Message)
			}
			return logOutput{Entries: entries}, nil
		})

	addTool(c, mcpoauth.InstanceAdmin, "list_directories", "列出服务器指定路径下的直接子目录和可用文件系统根目录。", readOnly,
		func(ctx context.Context, in directoryInput) (directoryOutput, error) {
			result, err := d.Web.ListDirs(ctx, in.Path)
			if err != nil {
				return directoryOutput{}, errors.New("无法列出该路径的子目录")
			}
			return directoryOutput{
				Dirs: result.Dirs, FileRoots: result.FileRoots, FilePathSplit: result.FilePathSplit,
			}, nil
		})

	addTool(c, mcpoauth.InstanceAdmin, "check_qbittorrent", "检查 qBittorrent 的连接。默认使用已保存的配置，也可传入一组独立的连接参数进行测试。", readOnly,
		func(ctx context.Context, in qbitCheckInput) (qbitCheckOutput, error) {
			var conn qbittorrent.Config
			if in.Connection != nil {
				conn = qbittorrent.Config{Host: in.Connection.Host, Username: in.Connection.Username, Password: in.Connection.Password}
			} else {
				var cfg adapter.Config
				if err := d.ConfigRepo.ReadComponentConfig(viper.ComponentNameDownloader, &cfg); err != nil {
					return qbitCheckOutput{}, errors.New("读取下载器配置失败")
				}
				conn = cfg.QBitTorrent
			}
			if parseInstanceHTTPAddress(conn.Host) == nil {
				return qbitCheckOutput{}, errors.New("请提供 qBittorrent 的 HTTP 或 HTTPS 地址")
			}
			if err := qbittorrent.CheckConnection(ctx, conn); err != nil {
				return qbitCheckOutput{}, errors.New("qBittorrent 连接失败，请检查地址和凭证")
			}
			return qbitCheckOutput{Connected: true}, nil
		})
}

type logInput struct {
	Level   string `json:"level,omitempty" jsonschema:"日志级别，例如 info 或 error。省略时返回所有级别"`
	Keyword string `json:"keyword,omitempty" jsonschema:"关键词，不区分大小写"`
	Limit   int    `json:"limit,omitempty" jsonschema:"每页条数，默认 50，最多 200"`
	Offset  int    `json:"offset,omitempty" jsonschema:"从最新的匹配日志开始跳过的条数，默认 0"`
}

type logOutput struct {
	Entries []log.Entry `json:"entries"`
}

type directoryInput struct {
	Path string `json:"path" jsonschema:"服务器文件系统路径，例如 /media"`
}

type directoryOutput struct {
	Dirs          []web.DirInfo `json:"dirs"`
	FileRoots     []string      `json:"fileRoots"`
	FilePathSplit string        `json:"filePathSplit"`
}

type qbitCheckInput struct {
	Connection *qbitConnection `json:"connection,omitempty" jsonschema:"待测试的独立配置，传入时只使用其中的地址和凭证"`
}

type qbitConnection struct {
	Host     string `json:"host" jsonschema:"qBittorrent Web UI 的 HTTP 或 HTTPS 地址"`
	Username string `json:"username,omitempty" jsonschema:"启用认证时使用的用户名"`
	Password string `json:"password,omitempty" jsonschema:"启用认证时使用的密码"`
}

type qbitCheckOutput struct {
	Connected bool `json:"connected"`
}

var (
	instanceURL        = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^\s"'<>]+`)
	instanceCredential = regexp.MustCompile(`(?i)(?:password|passwd|pwd|token|api[-_ ]?key|access[-_ ]?key|secret|cookie|authorization|credential|session(?:[-_ ]?id)?|sid|cf_clearance)["']?[[:space:]]*(?:[:=]|%3[ad])|\b(?:bearer|basic)\s+[a-z0-9+/_.=-]+|(?:密码|令牌|密钥)\s*[:：=]`)
)

func redactInstanceText(value string) string {
	if instanceCredential.MatchString(value) {
		return "[含凭证的内容已隐藏]"
	}
	return instanceURL.ReplaceAllString(value, "[URL 已隐藏]")
}

func parseInstanceHTTPAddress(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return nil
		}
	}
	return u
}
