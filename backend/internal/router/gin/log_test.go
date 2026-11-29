package gin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/pkg/log"
)

func serveLogFile(t *testing.T, path string) *gin.Engine {
	t.Helper()
	logger, err := (&log.Config{Filename: path}).Build()
	require.NoError(t, err)
	log.SetLogger(logger)
	t.Cleanup(func() { log.SetLogger(log.NewDefaultZapLogger()) })
	router := gin.New()
	router.GET("/apis/v1/logs", GetLogContent)
	return router
}

func getLogs(router *gin.Engine, query string) *httptest.ResponseRecorder {
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/apis/v1/logs?"+query, nil))
	return resp
}

func TestLogPagination(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	var lines strings.Builder
	for i := 1; i <= 205; i++ {
		fmt.Fprintf(&lines, "{\"ts\":%d}\n", i)
	}
	require.NoError(t, os.WriteFile(path, []byte(lines.String()), 0600))
	router := serveLogFile(t, path)
	for _, tc := range []struct {
		query        string
		count, first int
	}{
		{"", 50, 205},
		{"limit=invalid&offset=invalid", 50, 205},
		{"limit=-1&offset=-2", 50, 205},
		{"limit=0", 50, 205},
		{"limit=999999999999999999999&offset=999999999999999999999", 50, 205},
		{"limit=201", 200, 205},
		// The trailing newline contributes one empty line to the offset.
		{"limit=2&offset=1", 2, 205},
		{"limit=2&offset=2", 2, 204},
		{"offset=206", 0, 0},
	} {
		t.Run(tc.query, func(t *testing.T) {
			resp := getLogs(router, tc.query)
			require.Equal(t, http.StatusOK, resp.Code)
			var entries []struct{ Ts int }
			require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &entries))
			require.NotNil(t, entries)
			require.Len(t, entries, tc.count)
			for i, entry := range entries {
				require.Equal(t, tc.first-i, entry.Ts)
			}
		})
	}
}

func TestLogFiltersAndSort(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	const data = `{"level":"info","ts":99,"msg":"needle outside page"}
{"level":"INFO","ts":8,"msg":"first by time","trace":"Needle"}
{"level":"info","ts":2.5,"msg":"needle earlier in file"}
{"level":"info","ts":2.1,"msg":"needle later in file"}
{"level":"INFO","trace":"needle" BROKEN
{"level": "info","ts":20,"msg":"needle with spaced level"}
{"level":"info","ts":15,"msg":"unrelated"}
{"level":"warn","ts":16,"msg":"needle"}`
	require.NoError(t, os.WriteFile(path, []byte(data), 0600))
	resp := getLogs(serveLogFile(t, path), "level=Info&keyword=NEEDLE&offset=1&limit=3")
	require.Equal(t, http.StatusOK, resp.Code)
	require.JSONEq(t, `[
		{"level":"INFO","ts":8,"msg":"first by time"},
		{"level":"info","ts":2.1,"msg":"needle later in file"},
		{"level":"info","ts":2.5,"msg":"needle earlier in file"}
	]`, resp.Body.String())
}

func TestLogFileResponses(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty")
	require.NoError(t, os.WriteFile(empty, nil, 0600))
	invalid := filepath.Join(empty, "child")
	_, openErr := os.Open(invalid)
	require.Error(t, openErr)
	for _, tc := range []struct {
		name, path string
		status     int
		body       string
	}{
		{"unconfigured", "", 200, `{"error":"日志文件名不存在"}`},
		{"missing", filepath.Join(dir, "missing"), 200, "[]"},
		{"empty", empty, 200, "[]"},
		{"open error", invalid, 500, fmt.Sprintf(`{"error":%q}`, openErr.Error())},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := getLogs(serveLogFile(t, tc.path), "")
			require.Equal(t, tc.status, resp.Code)
			require.JSONEq(t, tc.body, resp.Body.String())
		})
	}
}
