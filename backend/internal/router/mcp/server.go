package mcp

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/MangataL/BangumiBuddy/internal/mcpoauth"
)

const (
	Path                 = "/mcp"
	resourceMetadataPath = "/.well-known/oauth-protected-resource/mcp"
)

// PublicOrigin is the canonical browser and client-facing address behind the reverse proxy.
func PublicOrigin(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.EscapedPath() != "" && u.EscapedPath() != "/") || strings.ContainsAny(raw, "?#") {
		return nil, errors.New("MCP_PUBLIC_URL 必须是 HTTPS 站点地址，例如 https://buddy.example.com")
	}
	u.Path = ""
	u.Host = strings.ToLower(strings.TrimSuffix(u.Host, ":443"))
	return u, nil
}

type authorization interface {
	VerifyToken(context.Context, string, *http.Request) (*auth.TokenInfo, error)
	BrowserOriginAllowed(context.Context, string) (bool, error)
}

func Register(mux *http.ServeMux, origin *url.URL, version string, issuer authorization, dep Dependencies) {
	server := mcp.NewServer(&mcp.Implementation{Name: "BangumiBuddy", Version: version}, nil)
	c := &catalog{server: server, scopes: make(map[string]string)}
	registerSubscriptions(c, dep.Subscriber)
	registerLibrary(c, dep)
	registerMedia(c, dep)
	registerInstance(c, dep)
	server.AddReceivingMiddleware(c.authorize)
	metadata := &oauthex.ProtectedResourceMetadata{
		Resource: origin.String() + Path, ResourceName: "BangumiBuddy",
		AuthorizationServers: []string{origin.String()}, ScopesSupported: mcpoauth.SupportedScopes(),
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
	grantScopes := mcpoauth.GrantScopes()
	protected := auth.RequireBearerToken(issuer.VerifyToken, &auth.RequireBearerTokenOptions{
		ResourceMetadataURL: origin.String() + resourceMetadataPath,
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info := auth.TokenInfoFromContext(r.Context())
		if !slices.ContainsFunc(info.Scopes, func(s string) bool { return slices.Contains(grantScopes, s) }) {
			w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope", resource_metadata="`+origin.String()+resourceMetadataPath+`"`)
			http.Error(w, "缺少 MCP 权限", http.StatusForbidden)
			return
		}
		transport.ServeHTTP(w, r)
	}))
	mux.HandleFunc(Path, func(w http.ResponseWriter, r *http.Request) {
		hostMatches := strings.EqualFold(r.Host, origin.Host) ||
			(origin.Port() == "" && strings.EqualFold(r.Host, origin.Host+":443"))
		if !hostMatches {
			http.Error(w, "请求来源与 MCP_PUBLIC_URL 不一致", http.StatusForbidden)
			return
		}
		w.Header().Add("Vary", "Origin")
		requestOrigin := r.Header.Get("Origin")
		sameOrigin := strings.EqualFold(requestOrigin, origin.String()) ||
			(origin.Port() == "" && strings.EqualFold(requestOrigin, origin.String()+":443"))
		if requestOrigin != "" && !sameOrigin && !allowBrowserRequest(w, r, requestOrigin, issuer) {
			return
		}
		protected.ServeHTTP(w, r)
	})
}

func allowBrowserRequest(w http.ResponseWriter, r *http.Request, origin string, issuer authorization) bool {
	if !validBrowserOrigin(origin) {
		http.Error(w, "无效的浏览器来源", http.StatusForbidden)
		return false
	}
	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Set("Access-Control-Expose-Headers", "WWW-Authenticate, MCP-Protocol-Version, Mcp-Session-Id")
	// Preflight and the unauthenticated discovery challenge contain no private data.
	if r.Method == http.MethodOptions {
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, MCP-Protocol-Version, Mcp-Session-Id, Mcp-Method, Mcp-Name, Last-Event-ID")
		w.WriteHeader(http.StatusNoContent)
		return false
	}
	if r.Header.Get("Authorization") != "" {
		allowed, err := issuer.BrowserOriginAllowed(r.Context(), origin)
		if err != nil {
			http.Error(w, "无法检查浏览器来源", http.StatusInternalServerError)
			return false
		}
		if !allowed {
			http.Error(w, "此浏览器来源未经授权", http.StatusForbidden)
			return false
		}
	}
	return true
}

func validBrowserOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || origin != u.Scheme+"://"+u.Host {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()))
}
