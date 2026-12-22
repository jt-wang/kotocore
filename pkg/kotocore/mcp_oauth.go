package kotocore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"
)

// McpOAuthMetadata describes the discovered OAuth 2.1 endpoints for an MCP server.
type McpOAuthMetadata struct {
	Resource              string `json:"resource"`
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	RegistrationEndpoint  string `json:"registration_endpoint,omitempty"`
	Scope                 string `json:"scope,omitempty"`
	SupportsPKCES256      bool   `json:"supports_pkce_s256"`
}

// McpOAuthClientRegistration holds the RFC 7591 dynamic client registration result.
type McpOAuthClientRegistration struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret,omitempty"`
	RedirectURI  string `json:"redirect_uri"`
}

// McpOAuthTokens holds the OAuth 2.1 token response from the MCP authorization server.
type McpOAuthTokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	TokenType    string `json:"token_type,omitempty"`
	ExpiresIn    int64  `json:"expires_in,omitempty"`
	Scope        string `json:"scope,omitempty"`
}

// McpPKCE holds a PKCE S256 verifier/challenge pair and anti-CSRF state.
type McpPKCE struct {
	Verifier  string `json:"verifier"`
	Challenge string `json:"challenge"`
	State     string `json:"state"`
}

// GeneratePKCE generates a cryptographically random PKCE S256 pair and state token
// using golang.org/x/oauth2.
func GeneratePKCE() (McpPKCE, error) {
	stateBytes := make([]byte, 16)
	if _, err := rand.Read(stateBytes); err != nil {
		return McpPKCE{}, err
	}
	verifier := oauth2.GenerateVerifier()
	return McpPKCE{
		Verifier:  verifier,
		Challenge: oauth2.S256ChallengeFromVerifier(verifier),
		State:     hex.EncodeToString(stateBytes),
	}, nil
}

// DiscoverMcpOAuth performs RFC 9728 Protected Resource Metadata discovery and
// RFC 8414 Authorization Server Metadata discovery (including Section 3.1
// path-insertion URLs required by path-scoped issuers such as Feishu and Lark)
// backed by the official MCP Go SDK's oauthex and auth packages.
func DiscoverMcpOAuth(ctx context.Context, client *http.Client, endpoint string) (McpOAuthMetadata, error) {
	if err := ValidateMcpEndpointURL(endpoint); err != nil {
		return McpOAuthMetadata{}, err
	}
	if client == nil {
		client = &http.Client{Timeout: DefaultMcpTimeoutMs * time.Millisecond}
	}
	endpoint = strings.TrimSpace(endpoint)
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return McpOAuthMetadata{}, err
	}
	origin := parsed.Scheme + "://" + parsed.Host

	var prmCandidates []string
	var scopeFromHeader string

	// Step 1: Probe endpoint to inspect 401 WWW-Authenticate via official oauthex.ParseWWWAuthenticate.
	if wwwAuth := probeWWWAuthenticate(ctx, client, endpoint); wwwAuth != "" {
		if challenges, err := oauthex.ParseWWWAuthenticate([]string{wwwAuth}); err == nil {
			for _, ch := range challenges {
				if rm := strings.TrimSpace(ch.Params["resource_metadata"]); rm != "" {
					prmCandidates = append(prmCandidates, rm)
				}
				if sc := strings.TrimSpace(ch.Params["scope"]); sc != "" && scopeFromHeader == "" {
					scopeFromHeader = sc
				}
			}
		}
	}

	// RFC 9728 well-known locations (path-inserted first, then root).
	cleanPath := strings.TrimSuffix(parsed.Path, "/")
	if cleanPath != "" {
		prmCandidates = append(prmCandidates, origin+"/.well-known/oauth-protected-resource"+cleanPath)
	}
	prmCandidates = append(prmCandidates, origin+"/.well-known/oauth-protected-resource")

	var prm *oauthex.ProtectedResourceMetadata
	for _, candidate := range dedupeStrings(prmCandidates) {
		if m, err := oauthex.GetProtectedResourceMetadata(ctx, candidate, endpoint, client); err == nil && m != nil && len(m.AuthorizationServers) > 0 {
			prm = m
			break
		}
	}

	var authServers []string
	if prm != nil && len(prm.AuthorizationServers) > 0 {
		authServers = prm.AuthorizationServers
	} else {
		authServers = []string{origin}
	}

	// Step 2: RFC 8414 / OIDC Authorization Server discovery via official auth.GetAuthServerMetadata.
	var asMeta *oauthex.AuthServerMeta
	for _, srv := range authServers {
		if m, err := auth.GetAuthServerMetadata(ctx, srv, client); err == nil && m != nil && m.AuthorizationEndpoint != "" && m.TokenEndpoint != "" {
			asMeta = m
			break
		}
	}
	if asMeta == nil {
		return McpOAuthMetadata{}, fmt.Errorf("OAuth authorization server metadata not found for %s", endpoint)
	}

	scope := scopeFromHeader
	if scope == "" && prm != nil && len(prm.ScopesSupported) > 0 {
		scope = strings.Join(prm.ScopesSupported, " ")
	}
	if scope == "" && len(asMeta.ScopesSupported) > 0 {
		scope = strings.Join(asMeta.ScopesSupported, " ")
	}
	supportsS256 := len(asMeta.CodeChallengeMethodsSupported) == 0
	for _, m := range asMeta.CodeChallengeMethodsSupported {
		if strings.EqualFold(m, "S256") {
			supportsS256 = true
			break
		}
	}
	resource := endpoint
	if prm != nil && strings.TrimSpace(prm.Resource) != "" {
		resource = prm.Resource
	}
	return McpOAuthMetadata{
		Resource:              resource,
		Issuer:                asMeta.Issuer,
		AuthorizationEndpoint: asMeta.AuthorizationEndpoint,
		TokenEndpoint:         asMeta.TokenEndpoint,
		RegistrationEndpoint:  asMeta.RegistrationEndpoint,
		Scope:                 scope,
		SupportsPKCES256:      supportsS256,
	}, nil
}

func probeWWWAuthenticate(ctx context.Context, client *http.Client, endpoint string) string {
	initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"` + McpProtocolVersion + `","capabilities":{},"clientInfo":{"name":"kotocore","version":"` + PackageVersion + `"}}}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(initBody))
	if err != nil {
		return ""
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", McpProtocolVersion)
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.Header.Get("WWW-Authenticate")
}

func dedupeStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// RegisterMcpOAuthClient performs RFC 7591 Dynamic Client Registration (public
// PKCE client) via the official MCP Go SDK's oauthex.RegisterClient.
func RegisterMcpOAuthClient(
	ctx context.Context,
	client *http.Client,
	registrationEndpoint string,
	clientName string,
	redirectURI string,
) (McpOAuthClientRegistration, error) {
	if strings.TrimSpace(registrationEndpoint) == "" {
		return McpOAuthClientRegistration{}, fmt.Errorf("registration_endpoint is empty")
	}
	if client == nil {
		client = &http.Client{Timeout: DefaultMcpTimeoutMs * time.Millisecond}
	}
	if strings.TrimSpace(clientName) == "" {
		clientName = "KotoCore"
	}
	res, err := oauthex.RegisterClient(ctx, registrationEndpoint, &oauthex.ClientRegistrationMetadata{
		ClientName:              clientName,
		RedirectURIs:            []string{redirectURI},
		GrantTypes:              []string{"authorization_code", "refresh_token"},
		ResponseTypes:           []string{"code"},
		TokenEndpointAuthMethod: "none",
	}, client)
	if err != nil {
		return McpOAuthClientRegistration{}, fmt.Errorf("dynamic client registration failed: %w", err)
	}
	if strings.TrimSpace(res.ClientID) == "" {
		return McpOAuthClientRegistration{}, fmt.Errorf("dynamic client registration returned empty client_id")
	}
	return McpOAuthClientRegistration{
		ClientID:     res.ClientID,
		ClientSecret: res.ClientSecret,
		RedirectURI:  redirectURI,
	}, nil
}

// BuildMcpAuthorizeURL builds the OAuth 2.1 PKCE S256 authorization URL via golang.org/x/oauth2.
func BuildMcpAuthorizeURL(meta McpOAuthMetadata, clientID, redirectURI string, pkce McpPKCE) (string, error) {
	if _, err := url.Parse(meta.AuthorizationEndpoint); err != nil {
		return "", err
	}
	cfg := oauth2.Config{
		ClientID:    clientID,
		RedirectURL: redirectURI,
		Endpoint: oauth2.Endpoint{
			AuthURL:  meta.AuthorizationEndpoint,
			TokenURL: meta.TokenEndpoint,
		},
	}
	if meta.Scope != "" {
		cfg.Scopes = strings.Fields(meta.Scope)
	}
	opts := []oauth2.AuthCodeOption{
		oauth2.SetAuthURLParam("code_challenge", pkce.Challenge),
		oauth2.SetAuthURLParam("code_challenge_method", "S256"),
	}
	if meta.Resource != "" {
		opts = append(opts, oauth2.SetAuthURLParam("resource", meta.Resource))
	}
	return cfg.AuthCodeURL(pkce.State, opts...), nil
}

// ExchangeMcpOAuthCode exchanges an authorization code + PKCE verifier for tokens.
func ExchangeMcpOAuthCode(
	ctx context.Context,
	client *http.Client,
	tokenEndpoint string,
	clientID string,
	clientSecret string,
	code string,
	redirectURI string,
	verifier string,
	resource string,
) (McpOAuthTokens, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
	}
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	if resource != "" {
		form.Set("resource", resource)
	}
	return postOAuthTokenForm(ctx, client, tokenEndpoint, form)
}

// RefreshMcpOAuthToken refreshes an expired OAuth 2.1 access token.
func RefreshMcpOAuthToken(
	ctx context.Context,
	client *http.Client,
	tokenEndpoint string,
	clientID string,
	clientSecret string,
	refreshToken string,
	resource string,
) (McpOAuthTokens, error) {
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {clientID},
		"refresh_token": {refreshToken},
	}
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	if resource != "" {
		form.Set("resource", resource)
	}
	tokens, err := postOAuthTokenForm(ctx, client, tokenEndpoint, form)
	if err != nil {
		return McpOAuthTokens{}, err
	}
	// Preserve existing refresh token if authorization server omits it in refresh response.
	if strings.TrimSpace(tokens.RefreshToken) == "" {
		tokens.RefreshToken = refreshToken
	}
	return tokens, nil
}

func postOAuthTokenForm(ctx context.Context, client *http.Client, tokenEndpoint string, form url.Values) (McpOAuthTokens, error) {
	if client == nil {
		client = &http.Client{Timeout: DefaultMcpTimeoutMs * time.Millisecond}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return McpOAuthTokens{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return McpOAuthTokens{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return McpOAuthTokens{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return McpOAuthTokens{}, fmt.Errorf("oauth token http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out McpOAuthTokens
	if err := json.Unmarshal(body, &out); err != nil {
		return McpOAuthTokens{}, err
	}
	if strings.TrimSpace(out.AccessToken) == "" {
		return McpOAuthTokens{}, fmt.Errorf("oauth token response missing access_token")
	}
	return out, nil
}

// ParseOAuthCallbackInput extracts code and state from a full redirect URL,
// query string, code#state pair, or bare authorization code.
func ParseOAuthCallbackInput(raw, expectedState string) (string, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", fmt.Errorf("empty authorization callback")
	}
	var code, state, errMsg string
	var isBareCode bool
	if strings.Contains(trimmed, "://") {
		u, err := url.Parse(trimmed)
		if err != nil {
			return "", "", fmt.Errorf("invalid callback URL: %w", err)
		}
		q := u.Query()
		code = q.Get("code")
		state = q.Get("state")
		errMsg = q.Get("error_description")
		if errMsg == "" {
			errMsg = q.Get("error")
		}
	} else if strings.Contains(trimmed, "code=") {
		q, err := url.ParseQuery(strings.TrimPrefix(trimmed, "?"))
		if err == nil {
			code = q.Get("code")
			state = q.Get("state")
			errMsg = q.Get("error_description")
			if errMsg == "" {
				errMsg = q.Get("error")
			}
		}
	} else if parts := strings.SplitN(trimmed, "#", 2); len(parts) == 2 {
		code = strings.TrimSpace(parts[0])
		state = strings.TrimSpace(parts[1])
	} else {
		code = trimmed
		isBareCode = true
	}

	if errMsg != "" {
		return "", "", fmt.Errorf("authorization failed: %s", errMsg)
	}
	if strings.TrimSpace(code) == "" {
		return "", "", fmt.Errorf("callback missing authorization code")
	}
	if expectedState != "" && state != expectedState {
		if isBareCode && state == "" {
			// Bare manually-pasted code carries no state parameter.
		} else {
			return "", "", fmt.Errorf("OAuth state mismatch")
		}
	}
	return code, state, nil
}

// McpLoopbackCallback runs an ephemeral RFC 8252 localhost OAuth callback server.
type McpLoopbackCallback struct {
	RedirectURI string
	server      *http.Server
	resultCh    chan loopbackResult
	closeOnce   sync.Once
}

type loopbackResult struct {
	code  string
	state string
	err   error
}

// StartMcpLoopbackServer starts a localhost callback server on 127.0.0.1:<ephemeral>.
func StartMcpLoopbackServer(callbackPath, expectedState string) (*McpLoopbackCallback, error) {
	if callbackPath == "" {
		callbackPath = "/oauth/callback"
	}
	if !strings.HasPrefix(callbackPath, "/") {
		callbackPath = "/" + callbackPath
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d%s", port, callbackPath)
	cb := &McpLoopbackCallback{
		RedirectURI: redirectURI,
		resultCh:    make(chan loopbackResult, 1),
	}
	mux := http.NewServeMux()
	mux.HandleFunc(callbackPath, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if errStr := q.Get("error"); errStr != "" {
			desc := q.Get("error_description")
			if desc == "" {
				desc = errStr
			}
			cb.deliver(loopbackResult{err: fmt.Errorf("authorization failed: %s", desc)})
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, loopbackHTML("Authorization was cancelled. You can close this page."))
			return
		}
		code := q.Get("code")
		state := q.Get("state")
		if code == "" {
			cb.deliver(loopbackResult{err: fmt.Errorf("missing code in callback")})
			http.Error(w, "Missing code", http.StatusBadRequest)
			return
		}
		if expectedState != "" && state != expectedState {
			cb.deliver(loopbackResult{err: fmt.Errorf("OAuth state mismatch")})
			http.Error(w, "State mismatch", http.StatusBadRequest)
			return
		}
		cb.deliver(loopbackResult{code: code, state: state})
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, loopbackHTML("Connected. Returning to app…"))
	})
	cb.server = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = cb.server.Serve(ln) }()
	return cb, nil
}

func (c *McpLoopbackCallback) deliver(res loopbackResult) {
	select {
	case c.resultCh <- res:
	default:
	}
}

// Wait blocks until the browser redirects to the loopback callback or ctx expires.
func (c *McpLoopbackCallback) Wait(ctx context.Context) (string, string, error) {
	defer c.Close()
	select {
	case res := <-c.resultCh:
		return res.code, res.state, res.err
	case <-ctx.Done():
		return "", "", ctx.Err()
	}
}

// Close shuts down the ephemeral loopback listener.
func (c *McpLoopbackCallback) Close() {
	c.closeOnce.Do(func() {
		if c.server != nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_ = c.server.Shutdown(ctx)
		}
	})
}

func loopbackHTML(msg string) string {
	return `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Connected</title><style>body{font-family:-apple-system,BlinkMacSystemFont,sans-serif;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;background:#f5f5f7;color:#111}p{font-size:16px;font-weight:500}@media(prefers-color-scheme:dark){body{background:#141416;color:#f2f2f4}}</style></head><body><p>` + msg + `</p></body></html>`
}
