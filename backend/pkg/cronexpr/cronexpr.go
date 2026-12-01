package cronexpr

import (
	"strings"

	"github.com/robfig/cron/v3"
)

var parser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

// Parse 解析标准 5 段 Cron 表达式（分 时 日 月 周）
func Parse(spec string) (cron.Schedule, error) {
	return parser.Parse(strings.TrimSpace(spec))
}
