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
	"github.com/MangataL/BangumiBuddy/pkg/log"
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

	t.Run("空文件返回400", func(t *testing.T) {
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		_, err := w.CreateFormFile("files", "empty.ass")
		require.NoError(t, err)
		require.NoError(t, w.WriteField("targetRelPaths", "Season 1/Show - 01.ass"))
		require.NoError(t, w.Close())

		req := httptest.NewRequest(http.MethodPost, "/apis/v1/magnets/task-99/subtitles/upload", &body)
		req.Header.Set("Content-Type", w.FormDataContentType())
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		require.Equal(t, http.StatusBadRequest, rec.Code)
	})

	t.Run("单文件超过10MB返回413、总量超过50MB返回413，且开发日志不提前消费上传正文", func(t *testing.T) {
		var readBeforeHandler int64
		devEngine := gin.New()
		devEngine.Use(log.GinLogger())
		devEngine.POST("/apis/v1/magnets/:id/subtitles/upload", func(c *gin.Context) {
			if cr, ok := c.Request.Body.(*countingReadCloser); ok {
				readBeforeHandler = cr.n
			}
			r.UploadSubtitles(c)
		})

		// 1. 单文件超 10MB 返回 413 且中间件进入 handler 前零读取
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		part, err := w.CreateFormFile("files", "huge.ass")
		require.NoError(t, err)
		_, err = part.Write(bytes.Repeat([]byte("a"), int(magnet.MaxSubtitleFileSize)+1))
		require.NoError(t, err)
		require.NoError(t, w.WriteField("targetRelPaths", "Season 1/huge.ass"))
		require.NoError(t, w.Close())

		cr := &countingReadCloser{r: bytes.NewReader(body.Bytes())}
		req := httptest.NewRequest(http.MethodPost, "/apis/v1/magnets/task-99/subtitles/upload", cr)
		req.Header.Set("Content-Type", w.FormDataContentType())
		rec := httptest.NewRecorder()
		devEngine.ServeHTTP(rec, req)
		require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
		require.Zero(t, readBeforeHandler)

		// 2. 错误 Content-Type 的超大请求（70MB）同样不被中间件预读，且在 55MB 处即由 MaxBytesReader 截断
		readBeforeHandler = -1
		bigStream := &countingReadCloser{r: io.LimitReader(zeroReader{}, 70<<20)}
		reqBadCT := httptest.NewRequest(http.MethodPost, "/apis/v1/magnets/task-99/subtitles/upload", bigStream)
		reqBadCT.Header.Set("Content-Type", "application/octet-stream")
		recBadCT := httptest.NewRecorder()
		devEngine.ServeHTTP(recBadCT, reqBadCT)
		require.Zero(t, readBeforeHandler)
		require.Less(t, bigStream.n, int64(60<<20))

		// 3. 多文件总大小超过 50MB（6 × 9MB = 54MB）返回 413
		var totalBody bytes.Buffer
		tw := multipart.NewWriter(&totalBody)
		chunk := bytes.Repeat([]byte("b"), 9<<20)
		for i := range 6 {
			p, err := tw.CreateFormFile("files", "ep"+string(rune('1'+i))+".ass")
			require.NoError(t, err)
			_, err = p.Write(chunk)
			require.NoError(t, err)
			require.NoError(t, tw.WriteField("targetRelPaths", "Season 1/ep"+string(rune('1'+i))+".ass"))
		}
		require.NoError(t, tw.Close())
		reqTotal := httptest.NewRequest(http.MethodPost, "/apis/v1/magnets/task-99/subtitles/upload", &totalBody)
		reqTotal.Header.Set("Content-Type", tw.FormDataContentType())
		recTotal := httptest.NewRecorder()
		devEngine.ServeHTTP(recTotal, reqTotal)
		require.Equal(t, http.StatusRequestEntityTooLarge, recTotal.Code)

		// 4. 请求体本身超过 55MB 硬上限返回 413 且提前终止读取
		var overBody bytes.Buffer
		ow := multipart.NewWriter(&overBody)
		op, err := ow.CreateFormFile("files", "giant.ass")
		require.NoError(t, err)
		_, err = op.Write(bytes.Repeat([]byte("c"), 56<<20))
		require.NoError(t, err)
		require.NoError(t, ow.WriteField("targetRelPaths", "Season 1/giant.ass"))
		require.NoError(t, ow.Close())
		overCounter := &countingReadCloser{r: bytes.NewReader(overBody.Bytes())}
		reqOver := httptest.NewRequest(http.MethodPost, "/apis/v1/magnets/task-99/subtitles/upload", overCounter)
		reqOver.Header.Set("Content-Type", ow.FormDataContentType())
		recOver := httptest.NewRecorder()
		devEngine.ServeHTTP(recOver, reqOver)
		require.Equal(t, http.StatusRequestEntityTooLarge, recOver.Code)
		require.Less(t, overCounter.n, int64(56<<20))
	})
}

type countingReadCloser struct {
	r io.Reader
	n int64
}

func (c *countingReadCloser) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func (c *countingReadCloser) Close() error { return nil }

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	return len(p), nil
}
