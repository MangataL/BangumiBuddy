package main

import (
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestPrecompressedWebAssets(t *testing.T) {
	engine := gin.New()
	engine.Use(serverStatic("web", html))
	get := func(path, encoding string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Accept-Encoding", encoding)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		return rec
	}
	require.Empty(t, get("/", "gzip").Header().Get("Cache-Control"))
	for _, icon := range []string{"/favicon.ico", "/placeholder.svg"} {
		if _, err := fs.Stat(html, "web"+icon); err == nil {
			asset := get(icon+"?v=1", "gzip")
			require.Equal(t, "public, max-age=3600", asset.Header().Get("Cache-Control"))
			require.Empty(t, asset.Header().Get("Content-Encoding"))
		}
	}

	assets, err := fs.Glob(html, "web/assets/*.gz")
	require.NoError(t, err)
	scripts, err := fs.Glob(html, "web/assets/*.js")
	require.NoError(t, err)
	if len(scripts) > 0 {
		require.NotEmpty(t, assets, "前端生产构建缺少预压缩文件")
	}
	for _, file := range assets {
		name := strings.TrimSuffix(strings.TrimPrefix(file, "web"), ".gz")
		t.Run(name, func(t *testing.T) {
			plain := get(name, "gzip;q=0, identity")
			require.Empty(t, plain.Header().Get("Content-Encoding"))
			compressed := get(name, "gzip, deflate, br")
			require.Equal(t, "gzip", compressed.Header().Get("Content-Encoding"))
			require.Equal(t, "Accept-Encoding", compressed.Header().Get("Vary"))
			require.Contains(t, compressed.Header().Get("Cache-Control"), "immutable")
			require.Equal(t, plain.Header().Get("Content-Type"), compressed.Header().Get("Content-Type"))
			reader, err := gzip.NewReader(compressed.Body)
			require.NoError(t, err)
			defer reader.Close()
			body, err := io.ReadAll(reader)
			require.NoError(t, err)
			require.Equal(t, plain.Body.Bytes(), body)
		})
	}
}
