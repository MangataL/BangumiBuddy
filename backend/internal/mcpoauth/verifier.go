package mcpoauth

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/glincker/theauth-go/v2"
	"github.com/golang-jwt/jwt/v5"
	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
)

// VerifyToken checks the issuer's local public key and revocation state, so
// validating an MCP request does not depend on reaching our own public URL.
func (s *Server) VerifyToken(ctx context.Context, raw string, _ *http.Request) (*mcpauth.TokenInfo, error) {
	var claims struct {
		jwt.RegisteredClaims
		Scope string `json:"scope"`
	}
	_, err := jwt.ParseWithClaims(raw, &claims, func(token *jwt.Token) (any, error) {
		kid, ok := token.Header["kid"].(string)
		if !ok || kid == "" || token.Header["typ"] != "at+jwt" {
			return nil, mcpauth.ErrInvalidToken
		}
		key, err := s.store.JWKSKeyByKID(ctx, kid)
		if err != nil || (key.State != theauth.JWKSStateCurrent && key.State != theauth.JWKSStatePrevious) {
			return nil, mcpauth.ErrInvalidToken
		}
		var jwk struct {
			X string `json:"x"`
		}
		if err := json.Unmarshal(key.PublicJWK, &jwk); err != nil {
			return nil, err
		}
		public, err := base64.RawURLEncoding.DecodeString(jwk.X)
		if err != nil || len(public) != ed25519.PublicKeySize {
			return nil, mcpauth.ErrInvalidToken
		}
		return ed25519.PublicKey(public), nil
	},
		jwt.WithValidMethods([]string{"EdDSA"}),
		jwt.WithExpirationRequired(),
		jwt.WithIssuer(s.origin),
		jwt.WithAudience(s.origin+"/mcp"),
		jwt.WithSubject(account.ID.String()),
	)
	if err != nil || claims.ID == "" {
		return nil, mcpauth.ErrInvalidToken
	}
	denied, err := s.store.IsAccessTokenDenied(ctx, claims.ID)
	if err != nil {
		return nil, err
	}
	if denied {
		return nil, mcpauth.ErrInvalidToken
	}
	return &mcpauth.TokenInfo{UserID: claims.Subject, Expiration: claims.ExpiresAt.Time, Scopes: strings.Fields(claims.Scope)}, nil
}
