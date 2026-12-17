package mcpoauth

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MangataL/BangumiBuddy/internal/auth"
	"github.com/MangataL/BangumiBuddy/internal/auth/crypto/pbkdf2"
	webjwt "github.com/MangataL/BangumiBuddy/internal/auth/token/jwt"
	"github.com/MangataL/BangumiBuddy/internal/repository/viper"
	"github.com/glincker/theauth-go/v2"
	"github.com/glincker/theauth-go/v2/crypto"
	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"github.com/stretchr/testify/require"
)

const testOrigin = "https://buddy.example"

type flow struct {
	t      *testing.T
	issuer *Server
	mux    *http.ServeMux
	web    auth.Credentials
	reopen func()
}

func newFlow(t *testing.T, cimd *theauth.CIMDConfig) *flow {
	t.Helper()
	dir := t.TempDir()
	config := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(config, []byte("{}"), 0600))
	repo, err := viper.NewRepo(config)
	require.NoError(t, err)
	accounts := auth.New(auth.Dependencies{Config: repo, Cipher: pbkdf2.NewCipher(), TokenOperator: webjwt.NewTokenOperator()})
	require.NoError(t, accounts.UpdateUser(t.Context(), "viewer", "test-password"))
	web, err := accounts.Authorize(t.Context(), "viewer", "test-password")
	require.NoError(t, err)
	f := &flow{t: t, web: web}
	f.reopen = func() {
		if f.issuer != nil {
			require.NoError(t, f.issuer.Close())
		}
		f.issuer, err = newServer(t.Context(), testOrigin, filepath.Join(dir, "main.db"), accounts, cimd)
		require.NoError(t, err)
		f.mux = http.NewServeMux()
		f.issuer.Register(f.mux)
	}
	f.reopen()
	t.Cleanup(func() { require.NoError(t, f.issuer.Close()) })
	return f
}

func (f *flow) request(method, path, content, body, bearer string) *httptest.ResponseRecorder {
	f.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if content != "" {
		req.Header.Set("Content-Type", content)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, r *httptest.ResponseRecorder, status int) T {
	t.Helper()
	require.Equal(t, status, r.Code, r.Body.String())
	var data T
	require.NoError(t, json.NewDecoder(r.Body).Decode(&data))
	return data
}

func (f *flow) register(redirect string) string {
	f.t.Helper()
	response := f.request("POST", "/oauth/register", "application/json", `{"client_name":"Reader","redirect_uris":["`+redirect+`"],"token_endpoint_auth_method":"none"}`, "")
	client := decode[theauth.RegisteredClient](f.t, response, 201)
	require.Empty(f.t, client.ClientSecret)
	require.NotEmpty(f.t, client.ClientID)
	return client.ClientID
}

func (f *flow) preview(q url.Values) consentPreview {
	f.t.Helper()
	start := f.request("GET", "/oauth/authorize?"+q.Encode(), "", "", "")
	require.Equal(f.t, 302, start.Code, start.Body.String())
	page, err := url.Parse(start.Header().Get("Location"))
	require.NoError(f.t, err)
	require.Equal(f.t, "/mcp-consent", page.Path)
	endpoint := "/apis/v1/mcp-oauth/consent?" + page.RawQuery
	require.Equal(f.t, 401, f.request("GET", endpoint, "", "", "").Code)
	require.Equal(f.t, 401, f.request("GET", endpoint, "", "", f.web.RefreshToken).Code)
	return decode[consentPreview](f.t, f.request("GET", endpoint, "", "", f.web.AccessToken), 200)
}

func (f *flow) decide(ticket, decision string, scopes ...string) *httptest.ResponseRecorder {
	f.t.Helper()
	input := map[string]any{"ticket": ticket, "decision": decision}
	if scopes != nil {
		input["scopes"] = scopes
	}
	payload, err := json.Marshal(input)
	require.NoError(f.t, err)
	return f.request("POST", "/apis/v1/mcp-oauth/consent", "application/json", string(payload), f.web.AccessToken)
}

func callback(t *testing.T, r *httptest.ResponseRecorder) *url.URL {
	t.Helper()
	result := decode[map[string]string](t, r, 200)
	u, err := url.Parse(result["redirect_uri"])
	require.NoError(t, err)
	require.Equal(t, testOrigin, u.Query().Get("iss"))
	require.Equal(t, "client-state", u.Query().Get("state"))
	return u
}

func (f *flow) token(form url.Values) *httptest.ResponseRecorder {
	return f.request("POST", "/oauth/token", "application/x-www-form-urlencoded", form.Encode(), "")
}

func TestPublicClients(t *testing.T) {
	for _, kind := range []string{"DCR", "CIMD"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			const redirect = "https://client.example/oauth/callback"
			config := &theauth.CIMDConfig{TrustPolicy: theauth.AllowAnyHTTPS()}
			var clientID string
			if kind == "CIMD" {
				doc := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]any{"client_id": "https://" + r.Host + "/client.json", "client_name": "Reader", "redirect_uris": []string{redirect}})
				}))
				t.Cleanup(doc.Close)
				clientID = doc.URL + "/client.json"
				config.HTTPClient = doc.Client()
			}
			f := newFlow(t, config)
			meta := decode[oauthex.AuthServerMeta](t, f.request("GET", "/.well-known/oauth-authorization-server", "", "", ""), 200)
			require.True(t, meta.ClientIDMetadataDocumentSupported)
			require.Equal(t, []string{"S256"}, meta.CodeChallengeMethodsSupported)
			require.Equal(t, []string{"library:read", "library:write", "instance:admin"}, meta.ScopesSupported)
			if kind == "DCR" {
				clientID = f.register(redirect)
			}
			verifier, err := crypto.NewCodeVerifier()
			require.NoError(t, err)
			q := url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect}, "scope": {LibraryRead + " " + LibraryWrite}, "state": {"client-state"},
				"resource": {testOrigin + "/mcp"}, "code_challenge": {crypto.CodeChallenge(verifier)}, "code_challenge_method": {"S256"}}
			first := f.preview(q)
			require.Equal(t, "Reader", first.ClientName)
			require.Equal(t, redirect, first.RedirectURI)
			require.Len(t, first.Permissions, 2)
			require.Equal(t, LibraryRead, first.Permissions[0].Scope)
			require.Equal(t, LibraryWrite, first.Permissions[1].Scope)
			denied := callback(t, f.decide(first.Ticket, "deny"))
			require.Equal(t, "access_denied", denied.Query().Get("error"))
			require.Empty(t, denied.Query().Get("code"))
			allowed, err := f.issuer.BrowserOriginAllowed(ctx, "https://client.example")
			require.NoError(t, err)
			require.False(t, allowed)
			require.Equal(t, 400, f.decide(first.Ticket, "allow", LibraryRead).Code)
			preview := f.preview(q)
			code := callback(t, f.decide(preview.Ticket, "allow", LibraryRead, LibraryWrite)).Query().Get("code")
			require.NotEmpty(t, code)
			f.reopen()
			allowed, err = f.issuer.BrowserOriginAllowed(ctx, "https://client.example")
			require.NoError(t, err)
			require.True(t, allowed)
			require.Equal(t, 400, f.decide(preview.Ticket, "allow", LibraryRead, LibraryWrite).Code)
			exchange := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {clientID}, "code_verifier": {verifier}, "redirect_uri": {redirect}, "resource": {"https://another.example/mcp"}}
			require.Equal(t, "invalid_target", decode[map[string]string](t, f.token(exchange), 400)["error"])
			exchange.Set("resource", testOrigin+"/mcp")
			firstTokens := decode[theauth.TokenResponse](t, f.token(exchange), 200)
			require.ElementsMatch(t, []string{LibraryRead, LibraryWrite}, strings.Fields(firstTokens.Scope))
			require.NotEmpty(t, firstTokens.RefreshToken)
			f.reopen()
			info, err := f.issuer.VerifyToken(ctx, firstTokens.AccessToken, nil)
			require.NoError(t, err)
			require.True(t, info.Expiration.After(time.Now()))
			require.NotEmpty(t, info.UserID)
			require.ElementsMatch(t, []string{LibraryRead, LibraryWrite}, info.Scopes)
			for _, bad := range []string{firstTokens.RefreshToken, f.web.AccessToken} {
				_, err := f.issuer.VerifyToken(ctx, bad, nil)
				require.ErrorIs(t, err, mcpauth.ErrInvalidToken)
			}
			refresh := url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID}, "refresh_token": {firstTokens.RefreshToken}, "scope": {LibraryRead}}
			rotated := decode[theauth.TokenResponse](t, f.token(refresh), 200)
			require.NotEqual(t, firstTokens.RefreshToken, rotated.RefreshToken)
			info, err = f.issuer.VerifyToken(ctx, rotated.AccessToken, nil)
			require.NoError(t, err)
			require.Equal(t, []string{LibraryRead}, info.Scopes)
			require.Equal(t, 400, f.token(refresh).Code)
			refresh.Set("refresh_token", rotated.RefreshToken)
			require.Equal(t, 400, f.token(refresh).Code)
			revoke := url.Values{"client_id": {clientID}, "token": {firstTokens.AccessToken}}
			require.Equal(t, 200, f.request("POST", "/oauth/revoke", "application/x-www-form-urlencoded", revoke.Encode(), "").Code)
			_, err = f.issuer.VerifyToken(ctx, firstTokens.AccessToken, nil)
			require.ErrorIs(t, err, mcpauth.ErrInvalidToken)
		})
	}
}

func TestConsentAndPublicEndpointBoundaries(t *testing.T) {
	f := newFlow(t, &theauth.CIMDConfig{TrustPolicy: theauth.AllowAnyHTTPS()})
	for _, path := range []string{"/mcp", "/login", "/mcp-consent", "/oauth/introspect", "/auth/email-password/sign-in", "/.well-known/oauth-protected-resource/mcp"} {
		require.Equal(t, 404, f.request("GET", path, "", "", "").Code, path)
	}
	verifier, err := crypto.NewCodeVerifier()
	require.NoError(t, err)
	const callbackURI = "http://127.0.0.1:43210/callback"
	client := f.register(callbackURI)
	q := url.Values{"response_type": {"code"}, "client_id": {client}, "redirect_uri": {callbackURI}, "state": {"client-state"},
		"code_challenge": {crypto.CodeChallenge(verifier)}, "code_challenge_method": {"S256"}}
	q.Set("code_challenge_method", "plain")
	require.Equal(t, 400, f.request("GET", "/oauth/authorize?"+q.Encode(), "", "", "").Code)
	q.Set("code_challenge_method", "S256")
	q.Set("redirect_uri", "https://unregistered.example/callback")
	require.Equal(t, 400, f.request("GET", "/apis/v1/mcp-oauth/consent?"+q.Encode(), "", "", f.web.AccessToken).Code)
	q.Set("redirect_uri", callbackURI)
	for _, scopes := range [][]string{{"unknown:write"}, {LibraryRead + " unknown:write"}, {"subscriptions:read"}, {LibraryRead + " subscriptions:read"}, {""}, {"  "}, {"", LibraryWrite}} {
		q["scope"] = scopes
		for _, path := range []string{"/oauth/authorize?", "/apis/v1/mcp-oauth/consent?"} {
			resp := f.request("GET", path+q.Encode(), "", "", f.web.AccessToken)
			require.Equal(t, "invalid_scope", decode[map[string]string](t, resp, 400)["error"])
		}
	}
	q.Del("scope")
	preview := f.preview(q)
	body, err := json.Marshal(map[string]string{"ticket": preview.Ticket, "decision": "allow"})
	require.NoError(t, err)
	req := httptest.NewRequest("POST", "/apis/v1/mcp-oauth/consent", bytes.NewReader(body))
	req.Header.Set("Origin", "https://client.example")
	req.Header.Set("Authorization", "Bearer "+f.web.AccessToken)
	resp := httptest.NewRecorder()
	f.mux.ServeHTTP(resp, req)
	require.Equal(t, 403, resp.Code)
	code := callback(t, f.decide(preview.Ticket, "allow", LibraryRead)).Query().Get("code")
	other, err := crypto.NewCodeVerifier()
	require.NoError(t, err)
	require.Equal(t, 400, f.token(url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {client}, "code_verifier": {other}, "redirect_uri": {callbackURI}}).Code)
	require.Equal(t, 400, f.token(url.Values{"grant_type": {"client_credentials"}, "client_id": {client}}).Code)
}

func TestConsentGrantsOnlySelectedPermissions(t *testing.T) {
	f := newFlow(t, &theauth.CIMDConfig{TrustPolicy: theauth.AllowAnyHTTPS()})
	const redirect = "https://client.example/return"
	client := f.register(redirect)
	verifier, err := crypto.NewCodeVerifier()
	require.NoError(t, err)
	q := url.Values{"response_type": {"code"}, "client_id": {client}, "redirect_uri": {redirect}, "state": {"client-state"},
		"code_challenge": {crypto.CodeChallenge(verifier)}, "code_challenge_method": {"S256"}}
	// URL-only clients can omit the scope parameter and let the user choose.
	preview := f.preview(q)
	require.Equal(t, permissions, preview.Permissions)
	q.Set("scope", LibraryWrite+" "+InstanceAdmin)
	preview = f.preview(q)
	require.Len(t, preview.Permissions, 2)
	require.Equal(t, LibraryWrite, preview.Permissions[0].Scope)
	require.Equal(t, InstanceAdmin, preview.Permissions[1].Scope)
	require.Equal(t, 400, f.decide(preview.Ticket, "allow").Code)
	require.Equal(t, 400, f.decide(preview.Ticket, "allow", []string{}...).Code)
	for _, scope := range []string{LibraryRead, "unknown:write"} {
		require.Equal(t, 400, f.decide(preview.Ticket, "allow", scope).Code)
	}
	code := callback(t, f.decide(preview.Ticket, "allow", LibraryWrite)).Query().Get("code")
	token := decode[theauth.TokenResponse](t, f.token(url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {client},
		"redirect_uri": {redirect}, "code_verifier": {verifier}}), 200)
	require.Equal(t, LibraryWrite, token.Scope)
	f.reopen()
	refresh := url.Values{"grant_type": {"refresh_token"}, "client_id": {client}, "refresh_token": {token.RefreshToken}, "scope": {InstanceAdmin}}
	require.Equal(t, 400, f.token(refresh).Code)
	refresh.Del("scope")
	renewed := decode[theauth.TokenResponse](t, f.token(refresh), 200)
	info, err := f.issuer.VerifyToken(t.Context(), renewed.AccessToken, nil)
	require.NoError(t, err)
	require.Equal(t, []string{LibraryWrite}, info.Scopes)
}

func TestRegistrationRateLimitAllowsBurstAndCapsExcess(t *testing.T) {
	f := newFlow(t, &theauth.CIMDConfig{TrustPolicy: theauth.AllowAnyHTTPS()})
	body := `{"client_name":"Burst","redirect_uris":["https://client.example/cb"],"token_endpoint_auth_method":"none"}`
	for i := range registrationRateLimitPerMinute {
		resp := f.request("POST", "/oauth/register", "application/json", body, "")
		require.Equal(t, http.StatusCreated, resp.Code, "attempt %d: %s", i+1, resp.Body.String())
	}
	over := f.request("POST", "/oauth/register", "application/json", body, "")
	require.Equal(t, http.StatusTooManyRequests, over.Code, over.Body.String())
}

func TestDiscoveryAndOAuthFallbackBoundaries(t *testing.T) {
	f := newFlow(t, &theauth.CIMDConfig{TrustPolicy: theauth.AllowAnyHTTPS()})
	// Simulate main.go mounting the SPA fallback at "/".
	f.mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>spa</html>"))
	})

	oauthMeta := decode[oauthex.AuthServerMeta](t, f.request("GET", "/.well-known/oauth-authorization-server", "", "", ""), 200)
	oidcMeta := decode[oauthex.AuthServerMeta](t, f.request("GET", "/.well-known/openid-configuration", "", "", ""), 200)
	require.Equal(t, oauthMeta, oidcMeta)

	for _, tc := range []struct {
		method, path, allow string
	}{
		{"GET", "/oauth/register", "POST, OPTIONS"},
		{"POST", "/oauth/authorize", "GET"},
		{"POST", "/.well-known/openid-configuration", "GET, OPTIONS"},
		{"GET", "/oauth/token", "POST, OPTIONS"},
	} {
		resp := f.request(tc.method, tc.path, "", "", "")
		require.Equal(t, http.StatusMethodNotAllowed, resp.Code, "%s %s", tc.method, tc.path)
		require.Equal(t, tc.allow, resp.Header().Get("Allow"), "%s %s", tc.method, tc.path)
	}

	for _, path := range []string{
		"/.well-known/unknown",
		"/.well-known/oauth-authorization-server/mcp",
		"/.well-known/openid-configuration/mcp",
		"/oauth/unknown",
		"/oauth/introspect",
	} {
		resp := f.request("GET", path, "", "", "")
		require.Equal(t, http.StatusNotFound, resp.Code, path)
		require.NotContains(t, resp.Body.String(), "<html>")
	}

	// Non-OAuth paths still reach the SPA fallback.
	spa := f.request("GET", "/subscriptions", "", "", "")
	require.Equal(t, http.StatusOK, spa.Code)
	require.Contains(t, spa.Body.String(), "<html>spa</html>")
}

func TestOAuthErrorSummaryAndRecorderSafety(t *testing.T) {
	code, detail := parseOAuthErrorSummary([]byte(`{"error":"invalid_client_metadata","error_description":"anonymous clients must use token_endpoint_auth_method=none"}`))
	require.Equal(t, "invalid_client_metadata", code)
	require.Equal(t, "anonymous clients must use token_endpoint_auth_method=none", detail)

	code, detail = parseOAuthErrorSummary([]byte(`{"code":"RATE_LIMITED","message":"rate_limited"}`))
	require.Equal(t, "RATE_LIMITED", code)
	require.Equal(t, "rate_limited", detail)

	code, detail = parseOAuthErrorSummary([]byte(`{"error":"rate_limited","error_description":"rate_limited"}`))
	require.Equal(t, "rate_limited", code)
	require.Empty(t, detail)

	rec := &statusRecorder{ResponseWriter: httptest.NewRecorder()}
	rec.WriteHeader(http.StatusOK)
	_, err := rec.Write([]byte(`{"access_token":"secret-token"}`))
	require.NoError(t, err)
	require.Empty(t, rec.errBuf.Bytes())
}
