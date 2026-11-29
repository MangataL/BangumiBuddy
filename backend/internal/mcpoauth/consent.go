package mcpoauth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/glincker/theauth-go/v2"
)

const consentPage = "/mcp-consent"

var validVerifier = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)

type consentPreview struct {
	ClientID    string       `json:"client_id"`
	ClientName  string       `json:"client_name"`
	RedirectURI string       `json:"redirect_uri"`
	Scopes      []string     `json:"scopes"`
	Permissions []permission `json:"permissions"`
	Ticket      string       `json:"ticket"`
}

type previewKey struct{}

func requestConsent(ctx context.Context, req theauth.ConsentRequest) (theauth.ConsentDecision, error) {
	preview, ok := ctx.Value(previewKey{}).(*consentPreview)
	if !ok {
		return theauth.ConsentDecision{}, errors.New("missing consent preview")
	}
	preview.ClientID = req.Client.ID
	preview.ClientName = req.Client.Name
	preview.RedirectURI = req.Client.RedirectURI
	preview.Scopes = req.RequestedScopes
	for _, p := range permissions {
		if slices.Contains(req.RequestedScopes, p.Scope) {
			preview.Permissions = append(preview.Permissions, p)
		}
	}
	return theauth.ConsentDecision{Action: theauth.ConsentInteract, RedirectToConsentURL: consentPage}, nil
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	// Top-level browser navigation cannot send the WebUI's bearer. Pass the
	// request to our own page, which loads its validated details after login.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if _, err := s.authorizationRequest(r.URL.RawQuery); err != nil {
		oauthError(w, http.StatusBadRequest, err.Error())
		return
	}
	next := url.URL{Path: consentPage, RawQuery: r.URL.RawQuery}
	http.Redirect(w, r, next.String(), http.StatusFound)
}

func (s *Server) authorizationRequest(rawQuery string) (theauth.AuthorizeRequest, error) {
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return theauth.AuthorizeRequest{}, errors.New("invalid_request")
	}
	if !s.validResource(q) {
		return theauth.AuthorizeRequest{}, errors.New("invalid_target")
	}
	if q.Get("response_type") != "code" {
		return theauth.AuthorizeRequest{}, errors.New("unsupported_response_type")
	}
	challenge, err := base64.RawURLEncoding.Strict().DecodeString(q.Get("code_challenge"))
	if q.Get("client_id") == "" || q.Get("redirect_uri") == "" || q.Get("code_challenge_method") != "S256" || err != nil || len(challenge) != 32 {
		return theauth.AuthorizeRequest{}, errors.New("invalid_request")
	}
	// URL-only clients may omit scope. Let the account choose from the catalog
	// in that case. An explicit client request is an upper bound on consent.
	supported := SupportedScopes()
	requested := supported
	if q.Has("scope") {
		requested = nil
		// Reconnecting clients may include earlier grants alongside newly
		// requested scopes. Only the explicit public scopes go on the ticket.
		for _, scope := range strings.Fields(q.Get("scope")) {
			if slices.Contains(supported, scope) {
				requested = append(requested, scope)
			} else if ScopeForCapability(scope) == "" {
				return theauth.AuthorizeRequest{}, errors.New("invalid_scope")
			}
		}
		if len(q["scope"]) != 1 || len(requested) == 0 {
			return theauth.AuthorizeRequest{}, errors.New("invalid_scope")
		}
	}
	return theauth.AuthorizeRequest{
		ClientID:            q.Get("client_id"),
		RedirectURI:         q.Get("redirect_uri"),
		ResponseType:        "code",
		Scope:               requested,
		State:               q.Get("state"),
		Resource:            s.origin + "/mcp",
		CodeChallenge:       q.Get("code_challenge"),
		CodeChallengeMethod: "S256",
	}, nil
}

func (s *Server) webSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" && origin != s.origin {
			oauthError(w, http.StatusForbidden, "access_denied")
			return
		}
		fields := strings.Fields(r.Header.Get("Authorization"))
		if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") || s.authenticator.CheckAccessToken(r.Context(), fields[1]) != nil {
			oauthError(w, http.StatusUnauthorized, "invalid_token")
			return
		}
		next(w, r)
	}
}

func (s *Server) previewConsent(w http.ResponseWriter, r *http.Request) {
	req, err := s.authorizationRequest(r.URL.RawQuery)
	if err != nil {
		oauthError(w, 400, err.Error())
		return
	}
	var preview consentPreview
	res, err := s.issuer.StartAuthorize(context.WithValue(r.Context(), previewKey{}, &preview), req, &account)
	if err != nil {
		oauthError(w, 400, "invalid_request")
		return
	}
	u, err := url.Parse(res.RedirectURL)
	if err != nil || u.Path != consentPage || u.Query().Get("consent_ticket") == "" {
		oauthError(w, 500, "server_error")
		return
	}
	preview.Ticket = u.Query().Get("consent_ticket")
	writeJSON(w, 200, preview)
}

func (s *Server) completeConsent(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Ticket   string   `json:"ticket"`
		Decision string   `json:"decision"`
		Scopes   []string `json:"scopes"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&input); err != nil || input.Ticket == "" {
		oauthError(w, 400, "invalid_request")
		return
	}
	var decision theauth.ConsentDecision
	switch input.Decision {
	case "allow":
		if len(input.Scopes) == 0 {
			oauthError(w, 400, "invalid_scope")
			return
		}
		// CompleteConsent checks every granted scope against the signed ticket.
		decision = theauth.ConsentDecision{Action: theauth.ConsentApprove, GrantedScopes: input.Scopes}
	case "deny":
		decision = theauth.ConsentDecision{Action: theauth.ConsentDeny}
	default:
		oauthError(w, 400, "invalid_request")
		return
	}
	res, err := s.issuer.CompleteConsent(r.Context(), input.Ticket, decision, &account)
	if err != nil {
		oauthError(w, 400, "invalid_request")
		return
	}
	if decision.Action == theauth.ConsentApprove {
		callback, err := url.Parse(res.RedirectURL)
		if err != nil {
			oauthError(w, 500, "server_error")
			return
		}
		if callback.Scheme == "https" || callback.Scheme == "http" {
			origin := callback.Scheme + "://" + callback.Host
			if _, err := s.cache.SetNX(r.Context(), browserOriginKey(origin), []byte{1}, 0); err != nil {
				oauthError(w, 500, "server_error")
				return
			}
		}
	}
	writeJSON(w, 200, map[string]string{"redirect_uri": res.RedirectURL})
}

func browserOriginKey(origin string) string {
	origin = strings.ToLower(origin)
	if strings.HasPrefix(origin, "https://") {
		origin = strings.TrimSuffix(origin, ":443")
	} else {
		origin = strings.TrimSuffix(origin, ":80")
	}
	return "mcp-browser-origin:" + origin
}

// BrowserOriginAllowed bounds cross-origin browser access to approved callback sites.
// Every tool request still requires its own scoped bearer token.
func (s *Server) BrowserOriginAllowed(ctx context.Context, origin string) (bool, error) {
	_, found, err := s.cache.Get(ctx, browserOriginKey(origin))
	return found, err
}
