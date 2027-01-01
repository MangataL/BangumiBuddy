package log

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestReadEntriesSkipsOversizeLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	previous := defaultLogger
	SetLogger(&ZapLogger{fileName: path})
	t.Cleanup(func() { SetLogger(previous) })
	line := func(n, length int) string {
		return fmt.Sprintf(`{"level":"INFO","ts":%d,"msg":"测试 %d","extra":"%s"}`, n, n, strings.Repeat("x", length))
	}
	const maxLine = 1 << 20
	for _, test := range []struct {
		name string
		data string
		want []float64
	}{
		{"middle", strings.Join([]string{line(1, 0), line(2, maxLine), line(3, 0)}, "\r\n"), []float64{3, 1}},
		{"ends", strings.Join([]string{line(4, maxLine*2), line(5, maxLine-256), line(6, maxLine)}, "\n") + "\n", []float64{5}},
		{"adjacent", strings.Join([]string{line(7, 1), line(8, maxLine*2), line(9, maxLine)}, "\n"), []float64{7}},
	} {
		t.Run(test.name, func(t *testing.T) {
			require.NoError(t, os.WriteFile(path, []byte(test.data), 0600))
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			got, err := ReadEntries(ctx, Query{Keyword: "测试", Level: "info"})
			require.NoError(t, err)
			var times []float64
			for _, entry := range got {
				times = append(times, entry.Ts)
			}
			require.Equal(t, test.want, times)
		})
	}
}

func TestLineMatcherKeepsUnicodeAndRawFilters(t *testing.T) {
	lines := [][]byte{
		[]byte(`{"level":"İNFO","msg":"İstanbul 在 300K 更新","name":"CAFÉ ẞ Σ"}`),
		[]byte(`{"level":"INFO","msg":"进度 2"}`),
		[]byte(`{"level": "info","msg":"中文 K Kelvin"}`),
		[]byte("BROKEN \xff\xfe \"level\":\"info\""),
		[]byte("Ψγμα Привет 世界"),
		[]byte("x"), nil,
	}
	for _, kw := range []string{"", "更新", "300k", "CAFÉ", "ß", "K", "istanbul", "进度 2", "世界", "Привет", "Σ", "ψΓ", "�", "\xff", "\xfe"} {
		for _, level := range []string{"", "info", "İNFO", "debug"} {
			q := Query{Keyword: kw, Level: level}
			matches := q.lineMatcher()
			for _, raw := range lines {
				lower := bytes.ToLower(raw)
				want := bytes.Contains(lower, []byte(strings.ToLower(kw))) && (level == "" || bytes.Contains(lower, []byte(`"level":"`+strings.ToLower(level)+`"`)))
				require.Equal(t, want, matches(raw), "keyword %q, level %q, line %q", kw, level, raw)
			}
		}
	}
}
