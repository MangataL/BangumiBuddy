package log

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/icza/backscanner"
)

var ErrNoFileName = errors.New("日志文件名不存在")

// Query 控制日志筛选与分页。Limit 默认为 50，上限为 200。
type Query struct {
	Level   string
	Keyword string
	Limit   int
	Offset  int
}

// Entry 表示日志文件的单行 JSON 结构
type Entry struct {
	Level   string  `json:"level"`
	Ts      float64 `json:"ts"`
	Message string  `json:"msg"`
}

// ReadEntries 查询当前日志文件，从文件尾部取一页匹配结果后按时间戳排序。
func ReadEntries(q Query) ([]Entry, error) {
	fileName := defaultLogger.fileName
	if fileName == "" {
		return nil, ErrNoFileName
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 200)
	f, err := os.Open(fileName)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []Entry{}, nil
		}
		return nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() == 0 {
		return []Entry{}, nil
	}

	scanner := backscanner.New(f, int(info.Size()))
	results := make([]Entry, 0, limit)
	keywordLower := strings.ToLower(q.Keyword)
	levelPattern := `"level":"` + strings.ToLower(q.Level) + `"`

	skipped := 0

	for len(results) < limit {
		line, _, err := scanner.Line()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			if errors.Is(err, backscanner.ErrLongLine) {
				// 行内容过长，跳过这一条
				continue
			}
			return nil, err
		}
		if q.Level != "" || q.Keyword != "" {
			lineLower := strings.ToLower(line)
			if q.Keyword != "" && !strings.Contains(lineLower, keywordLower) {
				continue
			}
			if q.Level != "" && !strings.Contains(lineLower, levelPattern) {
				continue
			}
		}

		if skipped < q.Offset {
			skipped++
			continue
		}

		var entry Entry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			continue
		}

		results = append(results, entry)
	}

	slices.SortFunc(results, func(a, b Entry) int {
		return int(b.Ts - a.Ts)
	})
	return results, nil
}
