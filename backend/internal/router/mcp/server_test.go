package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"

	"github.com/MangataL/BangumiBuddy/internal/subscriber"
)

func TestSubscriptionsOverHTTP(t *testing.T) {
	mux := http.NewServeMux()
	host := httptest.NewTLSServer(mux)
	t.Cleanup(host.Close)
	origin, err := PublicOrigin(host.URL + "/")
	require.NoError(t, err)
	subscriptions := subscriber.NewMockInterface(gomock.NewController(t))
	verify := func(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		if token == "read-token" {
			return &auth.TokenInfo{Scopes: []string{readSubscriptions}, Expiration: time.Now().Add(time.Hour)}, nil
		}
		return &auth.TokenInfo{Expiration: time.Now().Add(time.Hour)}, nil
	}
	Register(mux, origin, "test", verify, subscriptions)

	response, err := host.Client().Post(host.URL+Path, "application/json", nil)
	require.NoError(t, err)
	response.Body.Close()
	require.Equal(t, http.StatusUnauthorized, response.StatusCode)
	require.Contains(t, response.Header.Get("WWW-Authenticate"), host.URL+resourceMetadataPath)
	metadata, err := oauthex.GetProtectedResourceMetadata(t.Context(), host.URL+resourceMetadataPath, host.URL+Path, host.Client())
	require.NoError(t, err)
	require.Equal(t, []string{host.URL}, metadata.AuthorizationServers)
	require.Equal(t, []string{readSubscriptions}, metadata.ScopesSupported)

	request, err := http.NewRequest(http.MethodPost, host.URL+Path, nil)
	require.NoError(t, err)
	request.Header.Set("Authorization", "Bearer unscoped-token")
	response, err = host.Client().Do(request)
	require.NoError(t, err)
	response.Body.Close()
	require.Equal(t, http.StatusForbidden, response.StatusCode)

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
	require.Len(t, tools.Tools, 1)
	require.Equal(t, "list_subscriptions", tools.Tools[0].Name)
	require.True(t, tools.Tools[0].Annotations.ReadOnlyHint)
	active := false
	subscriptions.EXPECT().List(gomock.Any(), subscriber.ListBangumiReq{FuzzName: "星", Active: &active, SummaryOnly: true}).
		Return([]subscriber.Bangumi{{SubscriptionID: "s1", Name: "星", Season: 2, RSSLink: "private-feed"}}, nil)
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "list_subscriptions", Arguments: map[string]any{"name": "星", "active": false}})
	require.NoError(t, err)
	require.False(t, result.IsError)
	data, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	require.JSONEq(t, `{"subscriptions":[{"subscriptionID":"s1","name":"星","season":2,"active":false,"releaseGroup":"","priority":0}]}`, string(data))
}

func TestPublicOrigin(t *testing.T) {
	origin, err := PublicOrigin("https://buddy.example:9443/")
	require.NoError(t, err)
	require.Equal(t, "https://buddy.example:9443", origin.String())
	origin, err = PublicOrigin("https://buddy.example:443/")
	require.NoError(t, err)
	require.Equal(t, "https://buddy.example", origin.String())
	for _, raw := range []string{"", "http://buddy.example", "https:///path", "https://example.com/mcp", "https://user@example.com", "https://example.com?q=1", "https://example.com/#anchor"} {
		_, err := PublicOrigin(raw)
		require.Error(t, err, raw)
	}
}
