package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MangataL/BangumiBuddy/internal/auth"
	"github.com/MangataL/BangumiBuddy/internal/auth/crypto/pbkdf2"
	"github.com/MangataL/BangumiBuddy/internal/auth/token/jwt"
	"github.com/MangataL/BangumiBuddy/internal/repository/viper"
	ginrouter "github.com/MangataL/BangumiBuddy/internal/router/gin"
	"github.com/MangataL/BangumiBuddy/internal/upgrade"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestUpgradeEndpointsAndLegacySchedule(t *testing.T) {
	dir := t.TempDir()
	confPath := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(confPath, []byte("scraper: {enable: true, check_interval: 6}"), 0600))
	conf, err := viper.NewRepo(confPath)
	require.NoError(t, err)
	_, err = conf.GetScraperConfig() // startup reads the normalized schedule
	require.NoError(t, err)
	db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "data.db")))
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	require.NoError(t, db.Exec("CREATE TABLE torrents (id INTEGER PRIMARY KEY)").Error)
	upgrades, err := upgrade.Prepare(db)
	require.NoError(t, err)
	require.NoError(t, upgrades.RecordStartup(true))
	authenticator := auth.New(auth.Dependencies{Config: conf, Cipher: pbkdf2.NewCipher(), TokenOperator: jwt.NewTokenOperator()})
	engine := gin.New()
	registerRoutes(engine, ginrouter.New(ginrouter.Dependency{ConfigRepo: conf, Upgrade: upgrades, Authenticator: authenticator}))
	const endpoint = "/apis/v1/system/upgrade"
	const ack = endpoint + "/acknowledgement"
	var token string
	request := func(method, path, body string, code int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, req)
		require.Equal(t, code, response.Code, response.Body.String())
		return response.Body.String()
	}
	request("GET", endpoint, "", http.StatusUnauthorized)
	request("PUT", ack, "{}", http.StatusUnauthorized)
	credentials, err := authenticator.Authorize(t.Context(), "admin", "admin123")
	require.NoError(t, err)
	token = credentials.AccessToken

	status := struct {
		upgrade.Status
		PendingActions []struct {
			Kind                  string `json:"kind"`
			PreviousIntervalHours int    `json:"previousIntervalHours"`
			CheckCron             string `json:"checkCron"`
		} `json:"pendingActions"`
	}{}
	read := func() {
		t.Helper()
		require.NoError(t, json.Unmarshal([]byte(request("GET", endpoint, "", http.StatusOK)), &status))
	}
	read()
	require.Len(t, status.Releases, 1)
	require.True(t, status.Releases[0].Unread)
	require.Empty(t, status.PreviousVersion)
	require.Len(t, status.PendingActions, 1)
	require.Equal(t, "scraper-check-cron", status.PendingActions[0].Kind)
	require.Equal(t, 6, status.PendingActions[0].PreviousIntervalHours)
	require.Equal(t, "0 1 * * *", status.PendingActions[0].CheckCron)

	request("PUT", ack, "{}", http.StatusBadRequest)
	request("PUT", ack, `{"version":"v99.0.0"}`, http.StatusBadRequest)
	body, err := json.Marshal(map[string]string{"version": status.CurrentVersion})
	require.NoError(t, err)
	request("PUT", ack, string(body), http.StatusNoContent)
	read()
	require.False(t, status.Releases[0].Unread)
	require.Len(t, status.PendingActions, 1)
	request("PUT", "/apis/v1/config/scraper", `{"enable":true,"checkCron":"0 3 * * *"}`, http.StatusOK)
	read()
	require.Empty(t, status.PendingActions)
}
