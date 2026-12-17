// Package mcpoauth issues tokens for the single BangumiBuddy MCP resource.
package mcpoauth

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MangataL/BangumiBuddy/internal/auth"
	"github.com/MangataL/BangumiBuddy/pkg/log"
	_ "github.com/glebarez/go-sqlite"
	sqlitestore "github.com/glincker/theauth-go/storage/sqlite"
	"github.com/glincker/theauth-go/v2"
	"github.com/glincker/theauth-go/v2/kv"
	"github.com/glincker/theauth-go/v2/kv/sqlkv"
	"github.com/go-chi/chi/v5"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"github.com/oklog/ulid/v2"
)

// BangumiBuddy has one account. Its OAuth subject stays stable across username changes.
var account = theauth.User{ID: ulid.MustParse("00000000000000000000000001")}

// registrationRateLimitPerMinute caps anonymous DCR per minute. Behind a reverse
// proxy without TrustedProxies all clients share one bucket, so the library's
// 1/min default causes immediate 429s on retries or concurrent connects.
const registrationRateLimitPerMinute = 20

type Server struct {
	origin        string
	authenticator auth.Authenticator
	issuer        *theauth.TheAuth
	store         *sqlitestore.Store
	cache         kv.Cache
	db            *sql.DB
}

func New(ctx context.Context, origin, databasePath string, authenticator auth.Authenticator) (*Server, error) {
	return newServer(ctx, origin, databasePath, authenticator, &theauth.CIMDConfig{
		TrustPolicy:       theauth.AllowAnyHTTPS(),
		HonorCacheControl: true,
	})
}

func newServer(ctx context.Context, origin, databasePath string, authenticator auth.Authenticator, cimd *theauth.CIMDConfig) (*Server, error) {
	if authenticator == nil || databasePath == "" {
		return nil, errors.New("MCP OAuth requires the WebUI authenticator and a database path")
	}
	filename, err := filepath.Abs(databasePath + ".oauth.sqlite")
	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filename, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	dsn := url.URL{
		Scheme:   "file",
		Path:     filename,
		RawQuery: "_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_txlock=immediate",
	}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	s, err := openIssuer(ctx, db, strings.TrimRight(origin, "/"), authenticator, cimd)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize MCP OAuth issuer: %w", err)
	}
	return s, nil
}

func openIssuer(ctx context.Context, db *sql.DB, origin string, authenticator auth.Authenticator, cimd *theauth.CIMDConfig) (*Server, error) {
	if err := sqlitestore.Migrate(ctx, db); err != nil {
		return nil, err
	}
	store, err := sqlitestore.New(db)
	if err != nil {
		return nil, err
	}
	cache, err := sqlkv.New(db, sqlkv.SQLite)
	if err != nil {
		return nil, err
	}
	if err := cache.EnsureSchema(ctx); err != nil {
		return nil, err
	}
	// Keep the wrapping key with the private, per-instance SQLite file. SetNX also
	// preserves the winner if two initializations race.
	candidate := make([]byte, 32)
	rand.Read(candidate)
	if _, err := cache.SetNX(ctx, "issuer-key", candidate, 0); err != nil {
		return nil, err
	}
	key, found, err := cache.Get(ctx, "issuer-key")
	if err != nil {
		return nil, err
	}
	if !found || len(key) != 32 {
		return nil, errors.New("invalid stored OAuth encryption key")
	}
	cimd.Cache = cache
	issuer, err := theauth.New(theauth.Config{
		BaseURL:                       origin,
		Storage:                       store,
		EncryptionKey:                 key,
		Stores:                        kv.Stores{ReplayCache: kv.CacheReplay{Cache: cache}},
		SuppressTrustedProxiesWarning: true,
		AuthorizationServer: &theauth.AuthorizationServerConfig{
			Issuer:                         origin,
			Resources:                      []theauth.ProtectedResource{{Identifier: origin + "/mcp", Scopes: SupportedScopes()}},
			CIMD:                           cimd,
			AllowAnonymousRegistration:     true,
			RegistrationRateLimitPerMinute: registrationRateLimitPerMinute,
			AccessTokenRevocation:          true,
			ClientCompat:                   theauth.ClientCompatConfig{LoopbackAnyPort: true, LoopbackAllowLocalhost: true},
			ConsentHandler:                 requestConsent,
		},
	})
	if err != nil {
		return nil, err
	}
	return &Server{origin: origin, authenticator: authenticator, issuer: issuer, store: store, cache: cache, db: db}, nil
}

func (s *Server) Close() error {
	s.issuer.Close()
	return s.db.Close()
}

// Register publishes only the MCP issuer's endpoints. The library also provides
// account and admin handlers, which belong to the host application.
func (s *Server) Register(mux *http.ServeMux) {
	upstream := chi.NewRouter()
	s.issuer.Mount(upstream)
	for _, endpoint := range []struct {
		path       string
		method     string
		logSuccess bool
		handler    http.Handler
	}{
		{"/.well-known/oauth-authorization-server", "GET", false, http.HandlerFunc(s.metadata)},
		{"/.well-known/openid-configuration", "GET", false, http.HandlerFunc(s.metadata)},
		{"/oauth/register", "POST", true, upstream},
		{"/oauth/token", "POST", true, s.token(upstream)},
		{"/oauth/revoke", "POST", true, upstream},
		{"/oauth/jwks", "GET", false, upstream},
	} {
		// Browser-based public clients use CORS on machine endpoints. Consent
		// and the WebUI bearer stay same-origin.
		handle := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Access-Control-Allow-Origin", "*")
			if r.Method == http.MethodOptions {
				w.Header().Set("Access-Control-Allow-Methods", endpoint.method+", OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
				w.WriteHeader(http.StatusNoContent)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
			logOAuth(endpoint.logSuccess, endpoint.handler).ServeHTTP(w, r)
		})
		mux.Handle(endpoint.method+" "+endpoint.path, handle)
		mux.Handle("OPTIONS "+endpoint.path, handle)
		mux.Handle(endpoint.path, methodNotAllowed(endpoint.method+", OPTIONS"))
	}
	mux.Handle("GET /oauth/authorize", logOAuth(true, http.HandlerFunc(s.authorize)))
	mux.Handle("/oauth/authorize", methodNotAllowed("GET"))
	// Prevent unknown OAuth / discovery paths from falling through to the SPA
	// catch-all and returning 200 HTML instead of a proper 404.
	mux.Handle("/oauth/", http.NotFoundHandler())
	mux.Handle("/.well-known/", http.NotFoundHandler())
	mux.HandleFunc("GET /apis/v1/mcp-oauth/consent", s.webSession(s.previewConsent))
	mux.HandleFunc("POST /apis/v1/mcp-oauth/consent", s.webSession(s.completeConsent))
}

func (s *Server) metadata(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, oauthex.AuthServerMeta{
		Issuer:                                     s.origin,
		AuthorizationEndpoint:                      s.origin + "/oauth/authorize",
		TokenEndpoint:                              s.origin + "/oauth/token",
		JWKSURI:                                    s.origin + "/oauth/jwks",
		RegistrationEndpoint:                       s.origin + "/oauth/register",
		RevocationEndpoint:                         s.origin + "/oauth/revoke",
		ResponseTypesSupported:                     []string{"code"},
		GrantTypesSupported:                        []string{"authorization_code", "refresh_token"},
		CodeChallengeMethodsSupported:              []string{"S256"},
		TokenEndpointAuthMethodsSupported:          []string{"none"},
		ScopesSupported:                            SupportedScopes(),
		ClientIDMetadataDocumentSupported:          true,
		AuthorizationResponseIssParameterSupported: true,
	})
}

func (s *Server) token(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			oauthError(w, 400, "invalid_request")
			return
		}
		grant := r.PostForm.Get("grant_type")
		if grant != "authorization_code" && grant != "refresh_token" {
			oauthError(w, 400, "unsupported_grant_type")
			return
		}
		// v2.13.0 checks the code's saved audience, but ignores the token
		// request's resource parameter during the authorization_code exchange.
		if !s.validResource(r.PostForm) {
			oauthError(w, 400, "invalid_target")
			return
		}
		if grant == "authorization_code" && !validVerifier.MatchString(r.PostForm.Get("code_verifier")) {
			oauthError(w, 400, "invalid_grant")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) validResource(q url.Values) bool {
	resources, given := q["resource"]
	return !given || len(resources) == 1 && resources[0] == s.origin+"/mcp"
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func oauthError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func methodNotAllowed(allow string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Allow", allow)
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	errBuf bytes.Buffer
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	// Only capture error bodies so tokens, secrets, and codes are never buffered.
	if r.status >= http.StatusBadRequest && r.errBuf.Len() < 4096 {
		remain := 4096 - r.errBuf.Len()
		if len(p) > remain {
			r.errBuf.Write(p[:remain])
		} else {
			r.errBuf.Write(p)
		}
	}
	return r.ResponseWriter.Write(p)
}

func parseOAuthErrorSummary(body []byte) (code, detail string) {
	var payload struct {
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
		Code             string `json:"code"`
		Message          string `json:"message"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", ""
	}
	code = payload.Error
	if code == "" {
		code = payload.Code
	}
	detail = payload.ErrorDescription
	if detail == "" {
		detail = payload.Message
	}
	if detail == code {
		detail = ""
	}
	return code, detail
}

func logOAuth(logSuccess bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		elapsed := time.Since(start).Round(time.Microsecond)
		if status >= http.StatusBadRequest {
			code, detail := parseOAuthErrorSummary(rec.errBuf.Bytes())
			switch {
			case code != "" && detail != "":
				log.Warnf(r.Context(), "MCP OAuth %s %s -> %d (%s) error=%s detail=%q", r.Method, r.URL.Path, status, elapsed, code, detail)
			case code != "":
				log.Warnf(r.Context(), "MCP OAuth %s %s -> %d (%s) error=%s", r.Method, r.URL.Path, status, elapsed, code)
			default:
				log.Warnf(r.Context(), "MCP OAuth %s %s -> %d (%s)", r.Method, r.URL.Path, status, elapsed)
			}
			return
		}
		if logSuccess {
			log.Infof(r.Context(), "MCP OAuth %s %s -> %d (%s)", r.Method, r.URL.Path, status, elapsed)
		}
	})
}
