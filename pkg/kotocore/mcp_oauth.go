package kotocore

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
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

// GeneratePKCE generates a cryptographically random PKCE S256 pair and state token.
func GeneratePKCE() (McpPKCE, error) {
	verifierBytes := make([]byte, 32)
	if _, err := rand.Read(verifierBytes); err != nil {
		return McpPKCE{}, err
	}
	stateBytes := make([]byte, 16)
	if _, err := rand.Read(stateBytes); err != nil {
		return McpPKCE{}, err
	}
	verifier := base64.RawURLEncoding.EncodeToString(verifierBytes)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	return McpPKCE{
		Verifier:  verifier,
		Challenge: challenge,
		State:     hex.EncodeToString(stateBytes),
	}, nil
}

var wwwAuthParamRE = regexp.MustCompile(`([a-zA-Z0-9_]+)="([^"]*)"`)

func parseWWWAuthenticate(header string) map[string]string {
	out := map[string]string{}
	for _, m := range wwwAuthParamRE.FindAllStringSubmatch(header, -1) {
		if len(m) == 3 {
			out[strings.ToLower(m[1])] = m[2]
		}
	}
	return out
}

// DiscoverMcpOAuth performs RFC 9728 Protected Resource Metadata discovery followed
// by RFC 8414 Authorization Server Metadata discovery (including Section 3.1
// path-insertion URLs required by path-scoped issuers such as Feishu and Lark).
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

	// Step 1: Probe endpoint with initialize to capture 401 WWW-Authenticate resource_metadata.
	initBody := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": McpProtocolVersion,
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "kotocore", "version": PackageVersion},
		},
	}
	_, _, probeErr := postMcpJSON(ctx, client, endpoint, nil, "", false, initBody)
	var httpErr *McpHTTPError
	if errors.As(probeErr, &httpErr) && httpErr.WWWAuthenticate != "" {
		params := parseWWWAuthenticate(httpErr.WWWAuthenticate)
		if rm := strings.TrimSpace(params["resource_metadata"]); rm != "" {
			prmCandidates = append(prmCandidates, rm)
		}
		scopeFromHeader = strings.TrimSpace(params["scope"])
	}

	// Fallback RFC 9728 well-known locations (path-inserted first, then root).
	cleanPath := strings.TrimSuffix(parsed.Path, "/")
	if cleanPath != "" {
		prmCandidates = append(prmCandidates, origin+"/.well-known/oauth-protected-resource"+cleanPath)
	}
	prmCandidates = append(prmCandidates, origin+"/.well-known/oauth-protected-resource")

	var prm struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
		ScopesSupported      []string `json:"scopes_supported"`
	}
	for _, candidate := range dedupeStrings(prmCandidates) {
		if fetchJSON(ctx, client, candidate, &prm) == nil && len(prm.AuthorizationServers) > 0 {
			break
		}
	}

	authServers := prm.AuthorizationServers
	if len(authServers) == 0 {
		authServers = []string{origin}
	}

	// Step 2: RFC 8414 Section 3.1 path-insertion FIRST, then OpenID / suffix fallback.
	var asCandidates []string
	for _, srv := range authServers {
		asCandidates = append(asCandidates, rfc8414MetadataURLs(srv)...)
	}

	var asMeta struct {
		Issuer                        string   `json:"issuer"`
		AuthorizationEndpoint         string   `json:"authorization_endpoint"`
		TokenEndpoint                 string   `json:"token_endpoint"`
		RegistrationEndpoint          string   `json:"registration_endpoint"`
		ScopesSupported               []string `json:"scopes_supported"`
		CodeChallengeMethodsSupported []string `json:"code_challenge_methods_supported"`
	}
	foundAS := false
	for _, candidate := range dedupeStrings(asCandidates) {
		if fetchJSON(ctx, client, candidate, &asMeta) == nil && asMeta.AuthorizationEndpoint != "" && asMeta.TokenEndpoint != "" {
			foundAS = true
			break
		}
	}
	if !foundAS {
		return McpOAuthMetadata{}, fmt.Errorf("OAuth authorization server metadata not found for %s", endpoint)
	}

	scope := scopeFromHeader
	if scope == "" && len(prm.ScopesSupported) > 0 {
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
	resource := prm.Resource
	if resource == "" {
		resource = endpoint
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

func rfc8414MetadataURLs(issuer string) []string {
	parsed, err := url.Parse(strings.TrimSpace(issuer))
	if err != nil || parsed.Host == "" {
		return nil
	}
	origin := parsed.Scheme + "://" + parsed.Host
	p := strings.TrimSuffix(parsed.Path, "/")
	if p == "" {
		return []string{
			origin + "/.well-known/oauth-authorization-server",
			origin + "/.well-known/openid-configuration",
		}
	}
	// RFC 8414 Section 3.1: insert well-known segment BEFORE the issuer path.
	return []string{
		origin + "/.well-known/oauth-authorization-server" + p,
		origin + "/.well-known/openid-configuration" + p,
		origin + p + "/.well-known/openid-configuration",
		origin + p + "/.well-known/oauth-authorization-server",
	}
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

func fetchJSON(ctx context.Context, client *http.Client, targetURL string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

// RegisterMcpOAuthClient performs RFC 7591 Dynamic Client Registration (public PKCE client).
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
	payload := map[string]any{
		"client_name":                clientName,
		"redirect_uris":              []string{redirectURI},
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return McpOAuthClientRegistration{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, registrationEndpoint, bytes.NewReader(raw))
	if err != nil {
		return McpOAuthClientRegistration{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return McpOAuthClientRegistration{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return McpOAuthClientRegistration{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return McpOAuthClientRegistration{}, fmt.Errorf("dynamic client registration http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return McpOAuthClientRegistration{}, err
	}
	if strings.TrimSpace(out.ClientID) == "" {
		return McpOAuthClientRegistration{}, fmt.Errorf("dynamic client registration returned empty client_id")
	}
	return McpOAuthClientRegistration{
		ClientID:     out.ClientID,
		ClientSecret: out.ClientSecret,
		RedirectURI:  redirectURI,
	}, nil
}

// BuildMcpAuthorizeURL builds the OAuth 2.1 PKCE S256 authorization URL.
func BuildMcpAuthorizeURL(meta McpOAuthMetadata, clientID, redirectURI string, pkce McpPKCE) (string, error) {
	u, err := url.Parse(meta.AuthorizationEndpoint)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("code_challenge", pkce.Challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("state", pkce.State)
	if meta.Scope != "" {
		q.Set("scope", meta.Scope)
	}
	if meta.Resource != "" {
		q.Set("resource", meta.Resource)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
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
	return postOAuthTokenForm(ctx, client, tokenEndpoint, form)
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
	}

	if errMsg != "" {
		return "", "", fmt.Errorf("authorization failed: %s", errMsg)
	}
	if strings.TrimSpace(code) == "" {
		return "", "", fmt.Errorf("callback missing authorization code")
	}
	if expectedState != "" && state != "" && state != expectedState {
		return "", "", fmt.Errorf("OAuth state mismatch")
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
	cb.server = &http.Server{Handler: mux}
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
