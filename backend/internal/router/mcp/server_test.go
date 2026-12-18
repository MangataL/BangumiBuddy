package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glincker/theauth-go/v2"
	"github.com/golang/mock/gomock"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"

	webauth "github.com/MangataL/BangumiBuddy/internal/auth"
	"github.com/MangataL/BangumiBuddy/internal/mcpoauth"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle"
)

type testIssuer struct{}

func (testIssuer) VerifyToken(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
	info := &auth.TokenInfo{Expiration: time.Now().Add(time.Hour)}
	switch token {
	case "read-token":
		info.Scopes = []string{mcpoauth.LibraryRead}
	case "write-token":
		info.Scopes = []string{mcpoauth.LibraryWrite}
	case "admin-token":
		info.Scopes = []string{mcpoauth.InstanceAdmin}
	case "old-token":
		info.Scopes = []string{"subscriptions:read"}
	}
	return info, nil
}

func (testIssuer) BrowserOriginAllowed(_ context.Context, origin string) (bool, error) {
	return origin == "https://reader.example", nil
}

func TestSubscriptionsOverHTTP(t *testing.T) {
	mux := http.NewServeMux()
	host := httptest.NewTLSServer(mux)
	t.Cleanup(host.Close)
	origin, err := PublicOrigin(host.URL + "/")
	require.NoError(t, err)
	subscriptions := subscriber.NewMockInterface(gomock.NewController(t))
	Register(mux, origin, "test", testIssuer{}, Dependencies{Subscriber: subscriptions})

	response, err := host.Client().Post(host.URL+Path, "application/json", nil)
	require.NoError(t, err)
	response.Body.Close()
	require.Equal(t, http.StatusUnauthorized, response.StatusCode)
	require.Contains(t, response.Header.Get("WWW-Authenticate"), host.URL+resourceMetadataPath)
	metadata, err := oauthex.GetProtectedResourceMetadata(t.Context(), host.URL+resourceMetadataPath, host.URL+Path, host.Client())
	require.NoError(t, err)
	require.Equal(t, []string{host.URL}, metadata.AuthorizationServers)
	require.Equal(t, []string{"library:read", "library:write", "instance:admin"}, metadata.ScopesSupported)

	for _, token := range []string{"unscoped-token", "old-token"} {
		request, err := http.NewRequest(http.MethodPost, host.URL+Path, nil)
		require.NoError(t, err)
		request.Header.Set("Authorization", "Bearer "+token)
		response, err := host.Client().Do(request)
		require.NoError(t, err)
		response.Body.Close()
		require.Equal(t, http.StatusForbidden, response.StatusCode)
		require.Contains(t, response.Header.Get("WWW-Authenticate"), "insufficient_scope")
	}

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: host.URL + Path,
		HTTPClient: &http.Client{Transport: &oauth2.Transport{
			Source: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "read-token"}), Base: host.Client().Transport,
		}},
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	tools, err := session.ListTools(t.Context(), nil)
	require.NoError(t, err)
	require.NotEmpty(t, tools.Tools)
	for _, tool := range tools.Tools {
		require.True(t, tool.Annotations.ReadOnlyHint, tool.Name)
	}
	active := false
	subscriptions.EXPECT().List(gomock.Any(), subscriber.ListBangumiReq{FuzzName: "星", Name: "星", Season: 2, SubscriptionIDs: []string{"s1"}, Active: &active, SummaryOnly: true}).
		Return([]subscriber.Bangumi{{SubscriptionID: "s1", Name: "星", Season: 2, RSSLink: "private-feed"}}, nil)
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "list_subscriptions", Arguments: map[string]any{"name": "星", "exactName": "星", "season": 2, "subscriptionIDs": []string{"s1"}, "active": false}})
	require.NoError(t, err)
	require.False(t, result.IsError)
	data, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	require.JSONEq(t, `{"subscriptions":[{"subscriptionID":"s1","name":"星","season":2,"active":false,"releaseGroup":"","priority":0}]}`, string(data))
	_, err = session.CallTool(t.Context(), &mcp.CallToolParams{Name: "delete_subscription", Arguments: map[string]any{"subscriptionID": "s1"}})
	require.ErrorContains(t, err, "未获授权")
	bad, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "list_subscriptions", Arguments: map[string]any{"name": map[string]string{"private": "example-secret"}}})
	require.NoError(t, err)
	require.True(t, bad.IsError)
	text, err := json.Marshal(bad)
	require.NoError(t, err)
	require.NotContains(t, string(text), "example-secret")

}

func TestBrowserDiscoveryAndAccess(t *testing.T) {
	mux := http.NewServeMux()
	serverURL, err := PublicOrigin("https://buddy.example")
	require.NoError(t, err)
	Register(mux, serverURL, "test", testIssuer{}, Dependencies{})
	for _, tc := range []struct {
		method, origin, token string
		want                  int
	}{
		{"OPTIONS", "https://reader.example", "", 204},
		{"POST", "https://reader.example", "", 401},
		{"POST", "https://another.example", "read-token", 403},
		{"OPTIONS", "null", "", 403},
		{"DELETE", "https://reader.example", "read-token", 405}, // stateless transport reached
	} {
		req := httptest.NewRequest(tc.method, serverURL.String()+Path, nil)
		req.Header.Set("Origin", tc.origin)
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		resp := httptest.NewRecorder()
		mux.ServeHTTP(resp, req)
		require.Equal(t, tc.want, resp.Code, "%s %s", tc.method, tc.origin)
		if tc.origin == "https://reader.example" {
			require.Equal(t, tc.origin, resp.Header().Get("Access-Control-Allow-Origin"))
			require.Contains(t, resp.Header().Get("Access-Control-Expose-Headers"), "WWW-Authenticate")
		}
	}
}

func TestPublicOrigin(t *testing.T) {
	origin, err := PublicOrigin("https://buddy.example:9443/")
	require.NoError(t, err)
	require.Equal(t, "https://buddy.example:9443", origin.String())
	origin, err = PublicOrigin("https://BUDDY.EXAMPLE:443/")
	require.NoError(t, err)
	require.Equal(t, "https://buddy.example", origin.String())
	for _, raw := range []string{"", "http://buddy.example", "https:///path", "https://example.com/mcp", "https://user@example.com", "https://example.com?q=1", "https://example.com/#anchor"} {
		_, err := PublicOrigin(raw)
		require.Error(t, err, raw)
	}
}

func TestConsentedToolGroupsOverHTTP(t *testing.T) {
	mux := http.NewServeMux()
	host := httptest.NewTLSServer(mux)
	t.Cleanup(host.Close)
	origin, err := PublicOrigin(host.URL)
	require.NoError(t, err)
	admin := webauth.NewMockAuthenticator(gomock.NewController(t))
	admin.EXPECT().CheckAccessToken(gomock.Any(), "web-session").Return(nil).AnyTimes()
	issuer, err := mcpoauth.New(t.Context(), host.URL, filepath.Join(t.TempDir(), "app.db"), admin)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, issuer.Close()) })
	issuer.Register(mux)
	Register(mux, origin, "test", issuer, Dependencies{})

	const redirect = "https://client.example/callback"
	response, err := host.Client().Post(host.URL+"/oauth/register", "application/json", strings.NewReader(
		`{"redirect_uris":["https://client.example/callback"],"token_endpoint_auth_method":"none"}`))
	require.NoError(t, err)
	defer response.Body.Close()
	require.Equal(t, http.StatusCreated, response.StatusCode)
	var registration theauth.RegisteredClient
	require.NoError(t, json.NewDecoder(response.Body).Decode(&registration))
	config := oauth2.Config{
		ClientID: registration.ClientID, RedirectURL: redirect,
		Endpoint: oauth2.Endpoint{AuthURL: host.URL + "/oauth/authorize", TokenURL: host.URL + "/oauth/token", AuthStyle: oauth2.AuthStyleInParams},
	}
	// Drive the two authenticated requests the consent page makes.
	type consentResponse struct {
		Ticket      string `json:"ticket"`
		RedirectURI string `json:"redirect_uri"`
	}
	consent := func(t *testing.T, method, query, body string) consentResponse {
		t.Helper()
		req := httptest.NewRequest(method, "/apis/v1/mcp-oauth/consent"+query, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer web-session")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var out consentResponse
		require.NoError(t, json.NewDecoder(rec.Body).Decode(&out))
		return out
	}
	for _, tc := range []struct {
		scope, tools string
		forbidden    []string
	}{
		{mcpoauth.LibraryRead, `list_seasonal_anime search_mikan get_mikan_anime list_release_groups search_tmdb get_tmdb_details
			list_subscriptions list_subscription_groups get_subscription parse_subscription_rss preview_rss_matches
			list_rss_matches list_subscription_episodes list_subscription_torrents list_recent_torrents list_torrent_files
			list_magnet_tasks get_magnet_task find_similar_task_files preview_wash preview_subtitle_matches
			list_scrape_tasks list_fonts get_font_index_stats check_subtitle_missing_fonts`,
			[]string{"create_subscription", "delete_subscription", "apply_wash", "update_settings"}},
		{mcpoauth.LibraryWrite, `create_subscription update_subscription set_rss_processed run_subscription_download transfer_torrent
			create_magnet_task initialize_magnet_task update_magnet_task attach_subtitles upload_subtitles run_scrape_task
			run_all_scrape_tasks rebuild_font_index import_fonts delete_subscription delete_torrent delete_magnet_task apply_wash`,
			[]string{"get_settings", "update_settings", "list_subscriptions"}},
		{mcpoauth.InstanceAdmin, "get_settings update_settings get_logs list_directories check_qbittorrent",
			[]string{"delete_subscription", "apply_wash", "list_subscriptions"}},
	} {
		t.Run(tc.scope, func(t *testing.T) {
			verifier := oauth2.GenerateVerifier()
			start, err := url.Parse(config.AuthCodeURL("group-test", oauth2.S256ChallengeOption(verifier), oauth2.SetAuthURLParam("scope", tc.scope)))
			require.NoError(t, err)
			preview := consent(t, "GET", "?"+start.RawQuery, "")
			body, err := json.Marshal(map[string]any{"ticket": preview.Ticket, "decision": "allow", "scopes": []string{tc.scope}})
			require.NoError(t, err)
			allowed := consent(t, "POST", "", string(body))
			callback, err := url.Parse(allowed.RedirectURI)
			require.NoError(t, err)
			ctx := context.WithValue(t.Context(), oauth2.HTTPClient, host.Client())
			token, err := config.Exchange(ctx, callback.Query().Get("code"), oauth2.VerifierOption(verifier))
			require.NoError(t, err)
			client := mcp.NewClient(&mcp.Implementation{Name: "group-test", Version: "1"}, nil)
			session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
				Endpoint: host.URL + Path, HTTPClient: config.Client(ctx, token),
			}, nil)
			require.NoError(t, err)
			t.Cleanup(func() { _ = session.Close() })
			list, err := session.ListTools(ctx, nil)
			require.NoError(t, err)
			var names []string
			for _, tool := range list.Tools {
				names = append(names, tool.Name)
			}
			require.ElementsMatch(t, strings.Fields(tc.tools), names)
			for _, name := range tc.forbidden {
				_, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: map[string]any{}})
				require.ErrorContains(t, err, "未获授权", name)
			}
		})
	}
}

type stubImportSubtitleOperator struct {
	subtitle.Subsetter
	gotFileName string
	gotSize     int
}

func (s *stubImportSubtitleOperator) ImportFonts(_ context.Context, files []subtitle.UploadedFont) (subtitle.FontImportResult, error) {
	if len(files) == 0 {
		return subtitle.FontImportResult{}, nil
	}
	raw, err := io.ReadAll(files[0].Content)
	if err != nil {
		return subtitle.FontImportResult{}, err
	}
	s.gotFileName = files[0].FileName
	s.gotSize = len(raw)
	return subtitle.FontImportResult{ImportedFiles: 1, AddedFaces: 1, Total: 1}, nil
}

type countingReadCloser struct {
	r     io.Reader
	reads int
}

func (c *countingReadCloser) Read(p []byte) (int, error) {
	c.reads++
	return c.r.Read(p)
}

func (c *countingReadCloser) Close() error { return nil }

func TestMCPRequestBodyLimitsByScope(t *testing.T) {
	mux := http.NewServeMux()
	serverURL, err := PublicOrigin("https://buddy.example")
	require.NoError(t, err)
	Register(mux, serverURL, "test", testIssuer{}, Dependencies{})

	// 1. 未认证与无有效 scope 请求均在进入 transport 前拒绝，请求体读取次数严格为 0
	for _, tc := range []struct {
		name  string
		token string
		want  int
	}{
		{name: "unauthenticated", token: "", want: http.StatusUnauthorized},
		{name: "insufficient_scope", token: "old-token", want: http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &countingReadCloser{r: strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`)}
			req := httptest.NewRequest(http.MethodPost, serverURL.String()+Path, body)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			require.Equal(t, tc.want, rec.Code)
			require.Zero(t, body.reads, "鉴权或 scope 拒绝前不应读取请求体")
		})
	}

	// 2. instance:admin 保持 4MiB 默认上限：超过 4MiB 直接返回 413
	adminBody := bytes.NewReader(bytes.Repeat([]byte("a"), int(maxMCPDefaultRequestBodyBytes)+1024))
	adminReq := httptest.NewRequest(http.MethodPost, serverURL.String()+Path, adminBody)
	adminReq.Header.Set("Content-Type", "application/json")
	adminReq.Header.Set("Accept", "application/json, text/event-stream")
	adminReq.Header.Set("Authorization", "Bearer admin-token")
	adminRec := httptest.NewRecorder()
	mux.ServeHTTP(adminRec, adminReq)
	require.Equal(t, http.StatusRequestEntityTooLarge, adminRec.Code)
	require.Contains(t, adminRec.Body.String(), "request body exceeds")

	// 3. library:read 允许 10MB 内联字幕 Base64（约 15.3MiB 上限），超过该上限返回 413
	readOverBody := bytes.NewReader(bytes.Repeat([]byte("a"), int(maxMCPReadRequestBodyBytes)+1024))
	readOverReq := httptest.NewRequest(http.MethodPost, serverURL.String()+Path, readOverBody)
	readOverReq.Header.Set("Content-Type", "application/json")
	readOverReq.Header.Set("Accept", "application/json, text/event-stream")
	readOverReq.Header.Set("Authorization", "Bearer read-token")
	readOverRec := httptest.NewRecorder()
	mux.ServeHTTP(readOverRec, readOverReq)
	require.Equal(t, http.StatusRequestEntityTooLarge, readOverRec.Code)
	require.Contains(t, readOverRec.Body.String(), "request body exceeds")

	// 4. library:read 在 5MiB（>4MiB 且 <maxMCPReadRequestBodyBytes）不会被 413 拦截
	readWithinBody := bytes.NewReader(bytes.Repeat([]byte("a"), 5<<20))
	readWithinReq := httptest.NewRequest(http.MethodPost, serverURL.String()+Path, readWithinBody)
	readWithinReq.Header.Set("Content-Type", "application/json")
	readWithinReq.Header.Set("Accept", "application/json, text/event-stream")
	readWithinReq.Header.Set("Authorization", "Bearer read-token")
	readWithinRec := httptest.NewRecorder()
	mux.ServeHTTP(readWithinRec, readWithinReq)
	require.Equal(t, http.StatusBadRequest, readWithinRec.Code)
	require.Contains(t, readWithinRec.Body.String(), "malformed payload")
}

func TestImportFontsLargeBase64OverHTTP(t *testing.T) {
	mux := http.NewServeMux()
	host := httptest.NewTLSServer(mux)
	t.Cleanup(host.Close)
	origin, err := PublicOrigin(host.URL + "/")
	require.NoError(t, err)

	stub := &stubImportSubtitleOperator{}
	Register(mux, origin, "test", testIssuer{}, Dependencies{SubtitleOperator: stub})

	// 构造超过默认 4MiB 及 library:read 上限的 Base64 字体载荷（13.8MB 原始字节 ≈ 18.4MB Base64）
	rawFont := bytes.Repeat([]byte{0x00, 0x01, 0x00, 0x00}, (14*1024*1024)/4)
	encoded := base64.StdEncoding.EncodeToString(rawFont)
	require.Greater(t, int64(len(encoded)), maxMCPReadRequestBodyBytes)
	require.GreaterOrEqual(t, maxMCPWriteRequestBodyBytes, (subtitle.MaxFontUploadTotalSize*4)/3)

	client := mcp.NewClient(&mcp.Implementation{Name: "large-font-test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: host.URL + Path,
		HTTPClient: &http.Client{Transport: &oauth2.Transport{
			Source: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "write-token"}), Base: host.Client().Transport,
		}},
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "import_fonts",
		Arguments: map[string]any{
			"files": []map[string]any{
				{
					"fileName":      "large-cjk.ttf",
					"contentBase64": encoded,
				},
			},
		},
	})
	require.NoError(t, err)
	require.False(t, result.IsError)
	require.Equal(t, "large-cjk.ttf", stub.gotFileName)
	require.Equal(t, len(rawFont), stub.gotSize)
}
