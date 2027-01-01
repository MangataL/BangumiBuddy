package log

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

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
func ReadEntries(ctx context.Context, q Query) ([]Entry, error) {
	fileName := defaultLogger.fileName
	if fileName == "" {
		return nil, ErrNoFileName
	}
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

	return scanEntries(reverseLines(ctx, f, int(info.Size())), q)
}

func (q Query) lineMatcher() func([]byte) bool {
	if q.Level == "" && q.Keyword == "" {
		return func([]byte) bool { return true }
	}
	keyword := []byte(strings.ToLower(q.Keyword))
	// 纯中文、数字等没有大小写变体，不必逐行转换。无效 UTF-8 须保留替换字符语义。
	if q.Level == "" && strings.IndexFunc(q.Keyword, needsCaseMapping) < 0 {
		return func(line []byte) bool { return bytes.Contains(line, keyword) }
	}

	level := []byte(`"level":"` + strings.ToLower(q.Level) + `"`)
	var lower []byte
	return func(line []byte) bool {
		lower = appendLower(lower[:0], line)
		return (len(keyword) == 0 || bytes.Contains(lower, keyword)) &&
			(q.Level == "" || bytes.Contains(lower, level))
	}
}

func needsCaseMapping(r rune) bool {
	return r == utf8.RuneError || unicode.SimpleFold(r) != r || unicode.ToLower(r) != r
}

// 与 bytes.ToLower 使用同一套 Unicode 映射，在一次查询内复用缓冲区。
func appendLower(dst, line []byte) []byte {
	for len(line) > 0 {
		if b := line[0]; b < utf8.RuneSelf {
			if 'A' <= b && b <= 'Z' {
				b += 'a' - 'A'
			}
			dst = append(dst, b)
			line = line[1:]
			continue
		}
		r, size := utf8.DecodeRune(line)
		dst = utf8.AppendRune(dst, unicode.ToLower(r))
		line = line[size:]
	}
	return dst
}

// 大文件检索用较大的块减少系统调用。多留一个块，保证跨块的 1 MiB 行也能读全。
func reverseLines(ctx context.Context, r io.ReaderAt, end int) func() ([]byte, error) {
	const chunk = 16 << 10
	const maxLine = backscanner.DefaultMaxBufferSize
	options := &backscanner.Options{ChunkSize: chunk, MaxBufferSize: maxLine + chunk}
	scanner := backscanner.NewOptions(r, end, options)
	return func() ([]byte, error) {
		discard := false
		for {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			line, pos, err := scanner.LineBytes()
			if errors.Is(err, backscanner.ErrLongLine) {
				// 该错误无法在原扫描器上恢复。已确认至少 maxLine 字节没有换行，
				// 从中间重建扫描器，丢弃超长行剩下的前缀。
				end -= maxLine
				scanner = backscanner.NewOptions(r, end, options)
				discard = true
				continue
			}
			if err != nil {
				return nil, err
			}
			end = pos
			if discard || len(line) > maxLine {
				discard = false
				continue
			}
			return line, nil
		}
	}
}

func scanEntries(next func() ([]byte, error), q Query) ([]Entry, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 200)
	results := make([]Entry, 0, limit)
	matches := q.lineMatcher()
	skipped := 0

	for len(results) < limit {
		line, err := next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if !matches(line) {
			continue
		}
		if skipped < q.Offset {
			skipped++
			continue
		}

		var entry Entry
		if err := json.Unmarshal(line, &entry); err != nil {
			continue
		}

		results = append(results, entry)
	}

	slices.SortFunc(results, func(a, b Entry) int {
		return int(b.Ts - a.Ts)
	})
	return results, nil
}
