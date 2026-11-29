package mcp

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/MangataL/BangumiBuddy/internal/subscriber"
)

const (
	Path                 = "/mcp"
	resourceMetadataPath = "/.well-known/oauth-protected-resource/mcp"
	readSubscriptions    = "subscriptions:read"
)

// PublicOrigin is the canonical browser and client-facing address behind the reverse proxy.
func PublicOrigin(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.EscapedPath() != "" && u.EscapedPath() != "/") || strings.ContainsAny(raw, "?#") {
		return nil, errors.New("MCP_PUBLIC_URL 必须是 HTTPS 站点地址，例如 https://buddy.example.com")
	}
	u.Path = ""
	u.Host = strings.TrimSuffix(u.Host, ":443")
	return u, nil
}

func Register(mux *http.ServeMux, origin *url.URL, version string, verifier auth.TokenVerifier, subscriptions subscriber.Interface) {
	server := mcp.NewServer(&mcp.Implementation{Name: "BangumiBuddy", Version: version}, nil)
	registerSubscriptions(server, subscriptions)
	metadata := &oauthex.ProtectedResourceMetadata{
		Resource: origin.String() + Path, ResourceName: "BangumiBuddy",
		AuthorizationServers: []string{origin.String()}, ScopesSupported: []string{readSubscriptions},
		BearerMethodsSupported: []string{"header"},
	}
	metadataHandler := auth.ProtectedResourceMetadataHandler(metadata)
	mux.Handle(resourceMetadataPath, metadataHandler)
	mux.Handle("/.well-known/oauth-protected-resource", metadataHandler)
	transport := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		Stateless: true, JSONResponse: true,
		// A reverse proxy can forward the public Host over loopback. Check it against the configured host below.
		DisableLocalhostProtection: true,
	})
	protected := auth.RequireBearerToken(verifier, &auth.RequireBearerTokenOptions{
		ResourceMetadataURL: origin.String() + resourceMetadataPath, Scopes: metadata.ScopesSupported,
	})(transport)
	mux.HandleFunc(Path, func(w http.ResponseWriter, r *http.Request) {
		requestOrigin := r.Header.Get("Origin")
		hostMatches := strings.EqualFold(strings.TrimSuffix(r.Host, ":443"), origin.Host)
		originMatches := requestOrigin == "" || strings.EqualFold(strings.TrimSuffix(requestOrigin, ":443"), origin.String())
		if !hostMatches || !originMatches {
			http.Error(w, "请求来源与 MCP_PUBLIC_URL 不一致", http.StatusForbidden)
			return
		}
		protected.ServeHTTP(w, r)
	})
}
