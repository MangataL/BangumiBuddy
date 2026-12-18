package gin

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/MangataL/BangumiBuddy/pkg/subtitle"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle/ass"
	assrepo "github.com/MangataL/BangumiBuddy/pkg/subtitle/ass/repository"
)

func TestRouter_SubtitleFontSyncAndUpload(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fontDir := t.TempDir()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "fonts.db")))
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	repo, err := assrepo.New(db)
	require.NoError(t, err)

	subsetter := ass.NewSubsetter(ass.NewFontMetaSet(fontDir, repo), ass.FontSubsetterConfig{})
	r := New(Dependency{SubtitleOperator: subsetter})
	engine := gin.New()
	engine.POST("/apis/v1/subtitle/meta-sets", r.InitSubtitleMetaSet)
	engine.POST("/apis/v1/subtitle/meta-sets/fonts", r.UploadFonts)
	engine.GET("/apis/v1/subtitle/meta-sets/stats", r.GetSubtitleMetaSetStats)

	// 1. 空上传返回 400
	req := httptest.NewRequest(http.MethodPost, "/apis/v1/subtitle/meta-sets/fonts", nil)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code)

	// 2. 正常 multipart 上传字体文件并增量写入索引
	fontData, err := os.ReadFile("../../../pkg/subtitle/ass/testdata/方正隶变_GBK.ttf")
	require.NoError(t, err)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("files", "方正隶变_GBK.ttf")
	require.NoError(t, err)
	_, err = part.Write(fontData)
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	req = httptest.NewRequest(http.MethodPost, "/apis/v1/subtitle/meta-sets/fonts", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var importRes subtitle.FontImportResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &importRes))
	require.Equal(t, 1, importRes.ImportedFiles)
	require.Equal(t, 1, importRes.AddedFaces)
	require.EqualValues(t, 1, importRes.Total)

	// 3. 增量同步接口应识别刚上传的字体为未变化
	req = httptest.NewRequest(http.MethodPost, "/apis/v1/subtitle/meta-sets", nil)
	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var syncRes subtitle.FontSyncResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &syncRes))
	require.Zero(t, syncRes.Added)
	require.Zero(t, syncRes.Removed)
	require.Equal(t, 1, syncRes.Unchanged)
	require.EqualValues(t, 1, syncRes.Total)

	// 4. force=true 强制全量重建
	req = httptest.NewRequest(http.MethodPost, "/apis/v1/subtitle/meta-sets?force=true", nil)
	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var rebuildRes subtitle.FontSyncResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &rebuildRes))
	require.Equal(t, 1, rebuildRes.Added)
	require.EqualValues(t, 1, rebuildRes.Total)
}
