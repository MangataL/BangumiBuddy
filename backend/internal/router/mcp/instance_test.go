package mcp

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/mcpoauth"
	"github.com/MangataL/BangumiBuddy/internal/repository/viper"
	"github.com/MangataL/BangumiBuddy/internal/web"
	"github.com/MangataL/BangumiBuddy/pkg/log"
)

func instanceTestSession(t *testing.T, initial string) (*mcp.ClientSession, *viper.Repo, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(initial), 0600))
	repo, err := viper.NewRepo(path)
	require.NoError(t, err)

	implementation := &mcp.Implementation{Name: "instance-test", Version: "1"}
	server := mcp.NewServer(implementation, nil)
	c := &catalog{server: server, scopes: make(map[string]string)}
	registerInstance(c, Dependencies{ConfigRepo: repo, Web: web.New(web.Dependency{})})
	require.Equal(t, map[string]string{
		"get_settings": mcpoauth.InstanceAdmin, "update_settings": mcpoauth.InstanceAdmin,
		"get_logs": mcpoauth.InstanceAdmin, "list_directories": mcpoauth.InstanceAdmin, "check_qbittorrent": mcpoauth.InstanceAdmin,
	}, c.scopes)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), serverTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ss.Close() })
	client, err := mcp.NewClient(implementation, nil).Connect(t.Context(), clientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return client, repo, path
}

func callInstanceTool(t *testing.T, client *mcp.ClientSession, name string, args any) *mcp.CallToolResult {
	t.Helper()
	result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	require.NotNil(t, result)
	return result
}

func TestInstanceSettingsMCP(t *testing.T) {
	const initial = `download:
  downloader:
    download_type: qbittorrent
    qbittorrent:
      host: https://uri-user:uri-secret@qb.example:8080/path-secret?key=query-secret
      username: qb-user
      password: qb-secret
      vendor_setting: legacy-field
tmdb:
  tmdb_token: tmdb-secret
notice:
  telegram: {token: telegram-secret, chat_id: 12}
  email: {password: smtp-secret, host: smtp.example}
  bark: {server_path: "https://bark.example/bark-secret"}
scraper:
  enable: true
  check_interval: 12
`
	client, repo, path := instanceTestSession(t, initial)
	listed, err := client.ListTools(t.Context(), nil)
	require.NoError(t, err)
	require.Len(t, listed.Tools, 5)
	for _, tool := range listed.Tools {
		require.Equal(t, tool.Name != "update_settings", tool.Annotations.ReadOnlyHint)
		if tool.Name == "update_settings" {
			schema := tool.InputSchema.(map[string]any)
			properties := schema["properties"].(map[string]any)
			settings := properties["settings"].(map[string]any)
			require.Len(t, settings["anyOf"], 11)
			data, err := json.Marshal(schema)
			require.NoError(t, err)
			require.Contains(t, string(data), `"writeOnly":true`)
			require.Contains(t, string(data), `"additionalProperties":false`)
		}
	}

	sections := []string{"download.downloader", "download.manager", "tmdb", "subscriber", "wash", "discovery", "network", "transfer", "notice", "subtitle", "scraper"}
	for _, section := range sections {
		result := callInstanceTool(t, client, "get_settings", map[string]string{"section": section})
		require.False(t, result.IsError, "%s: %v", section, result.Content)
		envelope := result.StructuredContent.(map[string]any)
		require.Equal(t, section, envelope["section"])
		require.NotEmpty(t, envelope["settings"])
		payload, err := json.Marshal(result)
		require.NoError(t, err)
		for _, sensitive := range []string{"secret", "legacy-field", "vendor_setting", "tmdbToken", "serverPath", "password"} {
			require.NotContains(t, string(payload), sensitive)
		}
		switch section {
		case "notice":
			points := envelope["settings"].(map[string]any)["noticePoints"].(map[string]any)
			require.Equal(t, true, points["versionUpdated"])
		case "download.downloader":
			got := envelope["settings"].(map[string]any)["qbittorrent"]
			require.Equal(t, map[string]any{"host": "https://qb.example:8080", "username": "qb-user"}, got)
		case "scraper":
			require.Equal(t, map[string]any{"enable": true, "checkCron": "0 1 * * *"}, envelope["settings"])
		}
	}
	before, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, initial, string(before))

	requests := []struct {
		section  string
		settings map[string]any
	}{
		{"notice", map[string]any{"noticePoints": map[string]any{"versionUpdated": false}}},
		{"notice", map[string]any{"bark": map[string]any{"autoSave": false}}},
		{"notice", map[string]any{"telegram": map[string]any{"chatID": int64(9007199254740993)}}},
		{"tmdb", map[string]any{"alternateURL": true}},
		{"download.downloader", map[string]any{"qbittorrent": map[string]any{"username": "new-qb-user"}}},
		{"scraper", map[string]any{"enable": false}},
	}
	var group sync.WaitGroup
	for _, req := range requests {
		group.Go(func() {
			result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "update_settings", Arguments: map[string]any{
				"section": req.section, "settings": req.settings,
			}})
			if assert.NoError(t, err) && assert.False(t, result.IsError, "%s: %v", req.section, result.Content) {
				assert.Equal(t, map[string]any{"section": req.section}, result.StructuredContent)
			}
		})
	}
	group.Wait()

	disk, err := viper.NewRepo(path)
	require.NoError(t, err)
	d, err := disk.GetDownloaderConfig()
	require.NoError(t, err)
	require.Equal(t, "qb-secret", d.QBitTorrent.Password)
	require.Equal(t, "new-qb-user", d.QBitTorrent.Username)
	require.Contains(t, d.QBitTorrent.Host, "path-secret?key=query-secret")
	n, err := disk.GetNoticeConfig()
	require.NoError(t, err)
	require.EqualValues(t, 9007199254740993, n.Telegram.ChatID)
	require.Equal(t, "telegram-secret", n.Telegram.Token)
	require.Equal(t, "smtp-secret", n.Email.Password)
	require.Equal(t, "https://bark.example/bark-secret", n.Bark.ServerPath)
	require.NotNil(t, n.NoticePoints.VersionUpdated)
	require.False(t, *n.NoticePoints.VersionUpdated)
	require.NotNil(t, n.Bark.AutoSave)
	require.False(t, *n.Bark.AutoSave)
	tmdbConfig, err := disk.GetTMDBConfig()
	require.NoError(t, err)
	require.Equal(t, "tmdb-secret", tmdbConfig.TMDBToken)
	require.True(t, tmdbConfig.AlternateURL)
	scraper, err := disk.GetScraperConfig()
	require.NoError(t, err)
	require.False(t, scraper.Enable)

	before, err = os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(before), "vendor_setting: legacy-field")
	require.Contains(t, string(before), "check_interval: 12")
	for _, req := range []struct {
		section string
		patch   any
	}{
		{"accounts", map[string]any{"password": "invalid-secret"}},
		{"notice", map[string]any{"telegram": map[string]any{"invalid-secret": "secret-value"}}},
		{"notice", map[string]any{"enabled": "invalid-secret"}},
		{"notice", map[string]any{"enabled": nil}},
		{"subscriber", map[string]any{"rssCheckInterval": 0}},
		{"subscriber", map[string]any{"includeRegs": []any{nil}}},
		{"network", map[string]any{"proxyEnabled": true, "proxyPort": 70000}},
		{"wash", map[string]any{"scheduledWashCron": "invalid-secret"}},
		{"scraper", map[string]any{"checkCron": "invalid-secret"}},
	} {
		rejected := callInstanceTool(t, client, "update_settings", map[string]any{"section": req.section, "settings": req.patch})
		require.True(t, rejected.IsError, "%v", req)
		payload, err := json.Marshal(rejected)
		require.NoError(t, err)
		require.NotContains(t, string(payload), "invalid-secret")
		require.NotContains(t, string(payload), "secret-value")
	}

	repo.RegisterReloadable(viper.ComponentNameTMDB, failedInstanceReload{})
	rejected := callInstanceTool(t, client, "update_settings", map[string]any{
		"section": "tmdb", "settings": map[string]any{"tmdbToken": "attempted-secret"},
	})
	require.True(t, rejected.IsError)
	require.NotContains(t, rejected.Content[0].(*mcp.TextContent).Text, "reload-secret")
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, string(before), string(after))

	result := callInstanceTool(t, client, "update_settings", map[string]any{
		"section": "subscriber", "settings": map[string]any{"includeRegs": []string{"episode"}, "excludeRegs": []string{}},
	})
	require.False(t, result.IsError)
	got := callInstanceTool(t, client, "get_settings", map[string]string{"section": "subscriber"})
	require.False(t, got.IsError)
	s := got.StructuredContent.(map[string]any)["settings"].(map[string]any)
	require.Equal(t, []any{"episode"}, s["includeRegs"])
	require.Equal(t, []any{}, s["excludeRegs"])
}

type failedInstanceReload struct{}

func (failedInstanceReload) Reload(any) error {
	return errors.New("backend leaked reload-secret")
}

func TestInstanceSystemMCP(t *testing.T) {
	qbit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v2/auth/login", r.URL.Path)
		assert.Equal(t, "qbit-user", r.FormValue("username"))
		if r.FormValue("password") != "qbit-secret" {
			_, _ = w.Write([]byte("Fails."))
			return
		}
		_, _ = w.Write([]byte("Ok."))
	}))
	t.Cleanup(qbit.Close)

	client, _, _ := instanceTestSession(t, `download:
  downloader:
    download_type: qbittorrent
    qbittorrent: {host: "`+qbit.URL+`", username: qbit-user, password: qbit-secret}
`)
	result := callInstanceTool(t, client, "check_qbittorrent", nil)
	require.False(t, result.IsError, "%v", result.Content)
	require.Equal(t, map[string]any{"connected": true}, result.StructuredContent)
	anonymous := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v2/app/version", r.URL.Path)
		assert.Empty(t, r.Header.Get("Authorization"))
		_, _ = w.Write([]byte("v5.0.5"))
	}))
	t.Cleanup(anonymous.Close)
	result = callInstanceTool(t, client, "check_qbittorrent", map[string]any{"connection": map[string]string{"host": anonymous.URL}})
	require.False(t, result.IsError)

	result = callInstanceTool(t, client, "update_settings", map[string]any{
		"section":  "download.downloader",
		"settings": map[string]any{"qbittorrent": map[string]string{"password": "failed-secret"}},
	})
	require.False(t, result.IsError)
	result = callInstanceTool(t, client, "check_qbittorrent", nil)
	require.True(t, result.IsError)
	text := result.Content[0].(*mcp.TextContent).Text
	require.NotContains(t, text, qbit.URL)
	require.NotContains(t, text, "failed-secret")

	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "library"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "private.ass"), nil, 0600))
	result = callInstanceTool(t, client, "list_directories", map[string]string{"path": dir})
	require.False(t, result.IsError)
	body, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	require.Contains(t, string(body), "library")
	require.NotContains(t, string(body), "private.ass")
	require.NotContains(t, string(body), `"files"`)

	logFile := filepath.Join(dir, "instance.log")
	const entries = `{"level":"info","ts":1,"msg":"test started"}
{"level":"info","ts":2,"msg":"test client password: secret-password"}
{"level":"info","ts":3,"msg":"test failed at https://private.example/path-key"}
{"level":"info","ts":4,"msg":"test Cookie: session=private-cookie"}
{"level":"warn","ts":5,"msg":"test unrelated"}
{"level":"info","ts":6,"msg":"unrelated"}
{"level":"info","ts":7,"msg":"test finished"}`
	require.NoError(t, os.WriteFile(logFile, []byte(entries), 0600))
	logger, err := (&log.Config{Filename: logFile}).Build()
	require.NoError(t, err)
	log.SetLogger(logger)
	t.Cleanup(func() { log.SetLogger(log.NewDefaultZapLogger()) })

	result = callInstanceTool(t, client, "get_logs", map[string]any{"keyword": "TEST", "level": "info", "offset": 1, "limit": 3})
	require.False(t, result.IsError)
	body, err = json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	require.JSONEq(t, `{"entries":[
		{"level":"info","ts":4,"msg":"[含凭证的内容已隐藏]"},
		{"level":"info","ts":3,"msg":"test failed at [URL 已隐藏]"},
		{"level":"info","ts":2,"msg":"[含凭证的内容已隐藏]"}
	]}`, string(body))
}
