// Package mcpoauth issues tokens for the single BangumiBuddy MCP resource.
package mcpoauth

import (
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

	"github.com/MangataL/BangumiBuddy/internal/auth"
	_ "github.com/glebarez/go-sqlite"
	sqlitestore "github.com/glincker/theauth-go/storage/sqlite"
	"github.com/glincker/theauth-go/v2"
	"github.com/glincker/theauth-go/v2/kv"
	"github.com/glincker/theauth-go/v2/kv/sqlkv"
	"github.com/go-chi/chi/v5"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"github.com/oklog/ulid/v2"
)

const Scope = "subscriptions:read"

// BangumiBuddy has one account. Its OAuth subject stays stable across username changes.
var account = theauth.User{ID: ulid.MustParse("00000000000000000000000001")}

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
		BaseURL:       origin,
		Storage:       store,
		EncryptionKey: key,
		Stores:        kv.Stores{ReplayCache: kv.CacheReplay{Cache: cache}},
		AuthorizationServer: &theauth.AuthorizationServerConfig{
			Issuer:                     origin,
			Resources:                  []theauth.ProtectedResource{{Identifier: origin + "/mcp", Scopes: []string{Scope}}},
			CIMD:                       cimd,
			AllowAnonymousRegistration: true,
			AccessTokenRevocation:      true,
			ClientCompat:               theauth.ClientCompatConfig{LoopbackAnyPort: true, LoopbackAllowLocalhost: true},
			ConsentHandler:             requestConsent,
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
		path    string
		method  string
		handler http.Handler
	}{
		{"/.well-known/oauth-authorization-server", "GET", http.HandlerFunc(s.metadata)},
		{"/oauth/register", "POST", upstream},
		{"/oauth/token", "POST", s.token(upstream)},
		{"/oauth/revoke", "POST", upstream},
		{"/oauth/jwks", "GET", upstream},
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
			endpoint.handler.ServeHTTP(w, r)
		})
		mux.Handle(endpoint.method+" "+endpoint.path, handle)
		mux.Handle("OPTIONS "+endpoint.path, handle)
	}
	mux.HandleFunc("GET /oauth/authorize", s.authorize)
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
		ScopesSupported:                            []string{Scope},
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
