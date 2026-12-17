package gin

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/magnet"
)

type uploadMagnetStub struct {
	magnet.Interface
	gotTaskID string
	gotFiles  map[string]string
	gotTarget map[string]string
	resp      magnet.AddSubtitlesResp
	err       error
}

func (s *uploadMagnetStub) UploadSubtitles(_ context.Context, req magnet.UploadSubtitlesReq) (magnet.AddSubtitlesResp, error) {
	s.gotTaskID = req.TaskID
	s.gotFiles = make(map[string]string, len(req.Subtitles))
	s.gotTarget = make(map[string]string, len(req.Subtitles))
	for _, item := range req.Subtitles {
		data, err := io.ReadAll(item.Content)
		if err != nil {
			return magnet.AddSubtitlesResp{}, err
		}
		s.gotFiles[item.SourceName] = string(data)
		s.gotTarget[item.SourceName] = item.TargetRelPath
	}
	return s.resp, s.err
}

func TestRouter_UploadSubtitles(t *testing.T) {
	gin.SetMode(gin.TestMode)

	stub := &uploadMagnetStub{
		resp: magnet.AddSubtitlesResp{
			SuccessCount:     2,
			SucceededSources: []string{"ep01.sc.ass", "ep02.sc.ass"},
			FailedDetails:    map[string]string{},
		},
	}
	r := New(Dependency{Magnet: stub})
	engine := gin.New()
	engine.POST("/apis/v1/magnets/:id/subtitles/upload", r.UploadSubtitles)

	t.Run("正常上传多个字幕文件", func(t *testing.T) {
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		for _, pair := range []struct {
			name, content, target string
		}{
			{"ep01.sc.ass", "[Script Info]\nTitle: 01", "Season 1/Show - 01.sc.ass"},
			{"ep02.sc.ass", "[Script Info]\nTitle: 02", "Season 1/Show - 02.sc.ass"},
		} {
			part, err := w.CreateFormFile("files", pair.name)
			require.NoError(t, err)
			_, err = part.Write([]byte(pair.content))
			require.NoError(t, err)
			require.NoError(t, w.WriteField("targetRelPaths", pair.target))
		}
		require.NoError(t, w.Close())

		req := httptest.NewRequest(http.MethodPost, "/apis/v1/magnets/task-99/subtitles/upload", &body)
		req.Header.Set("Content-Type", w.FormDataContentType())
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var got magnet.AddSubtitlesResp
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
		require.Equal(t, 2, got.SuccessCount)
		require.Equal(t, "task-99", stub.gotTaskID)
		require.Equal(t, "[Script Info]\nTitle: 01", stub.gotFiles["ep01.sc.ass"])
		require.Equal(t, "Season 1/Show - 02.sc.ass", stub.gotTarget["ep02.sc.ass"])
	})

	t.Run("文件数与目标数不匹配返回400", func(t *testing.T) {
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		part, err := w.CreateFormFile("files", "ep01.ass")
		require.NoError(t, err)
		_, err = part.Write([]byte("hello"))
		require.NoError(t, err)
		require.NoError(t, w.Close())

		req := httptest.NewRequest(http.MethodPost, "/apis/v1/magnets/task-99/subtitles/upload", &body)
		req.Header.Set("Content-Type", w.FormDataContentType())
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		require.Equal(t, http.StatusBadRequest, rec.Code)
	})
}
