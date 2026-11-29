package gin

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckQBittorrentConnectionOnlyLogsIn(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v2/auth/login", r.URL.Path)
		assert.Equal(t, "tester", r.FormValue("username"))
		if r.FormValue("password") == "correct" {
			_, _ = w.Write([]byte("Ok."))
			return
		}
		_, _ = w.Write([]byte("Fails."))
	}))
	t.Cleanup(server.Close)

	for _, tc := range []struct {
		password string
		status   int
	}{{"correct", http.StatusOK}, {"incorrect", http.StatusInternalServerError}} {
		body, err := json.Marshal(map[string]string{"host": server.URL, "username": "tester", "password": tc.password})
		require.NoError(t, err)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/apis/v1/downloader/qbittorrent/check", bytes.NewReader(body))
		New(Dependency{}).CheckQBittorrentConnection(c)
		require.Equal(t, tc.status, w.Code, w.Body.String())
		if tc.status == http.StatusOK {
			require.Empty(t, w.Body.String())
		} else {
			require.Contains(t, w.Body.String(), "qbittorrent 登录失败，请检查配置的账号密码是否正确")
		}
	}
}
