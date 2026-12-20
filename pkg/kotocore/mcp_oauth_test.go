package kotocore

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestValidateMcpEndpointURL(t *testing.T) {
	valid := []string{
		"https://mcp.notion.com/mcp",
		"https://mcp.feishu.cn/mcp",
		"http://127.0.0.1:8787/mcp",
		"http://localhost:3000/mcp",
	}
	for _, u := range valid {
		if err := ValidateMcpEndpointURL(u); err != nil {
			t.Fatalf("expected valid URL %q, got error: %v", u, err)
		}
	}
	invalid := []string{
		"",
		"http://example.com/mcp",
		"https://u:p" + "@" + "localhost:8080/mcp",
		"ftp://example.com/mcp",
	}
	for _, u := range invalid {
		if err := ValidateMcpEndpointURL(u); err == nil {
			t.Fatalf("expected error for invalid URL %q", u)
		}
	}
}

func TestDiscoverMcpOAuthRFC8414PathInsertion(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mcp":
			w.Header().Set("WWW-Authenticate", `Bearer realm="mcp", resource_metadata="`+srv.URL+`/.well-known/oauth-protected-resource/mcp", scope="mcp-tool:docs:create-doc offline_access"`)
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":-32010,"message":"oauth required"}}`))
		case "/.well-known/oauth-protected-resource/mcp":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"resource":              srv.URL + "/mcp",
				"authorization_servers": []string{srv.URL + "/tenant/mcp"},
				"scopes_supported":      []string{"mcp-tool:docs:create-doc", "offline_access"},
			})
		case "/.well-known/oauth-authorization-server/tenant/mcp":
			// RFC 8414 Section 3.1 path-insertion (exact pattern used by Feishu & Lark!)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                                srv.URL + "/tenant/mcp",
				"authorization_endpoint":                srv.URL + "/oauth/v2/authorize",
				"token_endpoint":                        srv.URL + "/oauth/v3/token",
				"registration_endpoint":                 srv.URL + "/open-apis/app/v1/dcr",
				"response_types_supported":              []string{"code"},
				"code_challenge_methods_supported":      []string{"S256"},
				"token_endpoint_auth_methods_supported": []string{"none"},
			})
		case "/open-apis/app/v1/dcr":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"client_id": "cli_test_12345",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	meta, err := DiscoverMcpOAuth(context.Background(), srv.Client(), srv.URL+"/mcp")
	if err != nil {
		t.Fatalf("DiscoverMcpOAuth failed: %v", err)
	}
	if meta.AuthorizationEndpoint != srv.URL+"/oauth/v2/authorize" {
		t.Fatalf("unexpected authorize endpoint: %s", meta.AuthorizationEndpoint)
	}
	if meta.TokenEndpoint != srv.URL+"/oauth/v3/token" {
		t.Fatalf("unexpected token endpoint: %s", meta.TokenEndpoint)
	}
	if meta.RegistrationEndpoint != srv.URL+"/open-apis/app/v1/dcr" {
		t.Fatalf("unexpected registration endpoint: %s", meta.RegistrationEndpoint)
	}
	if !strings.Contains(meta.Scope, "mcp-tool:docs:create-doc") {
		t.Fatalf("expected scope from PRM/WWW-Authenticate, got %q", meta.Scope)
	}

	reg, err := RegisterMcpOAuthClient(context.Background(), srv.Client(), meta.RegistrationEndpoint, "KotoCore Test", "http://127.0.0.1:45678/oauth/callback")
	if err != nil {
		t.Fatalf("RegisterMcpOAuthClient failed: %v", err)
	}
	if reg.ClientID != "cli_test_12345" {
		t.Fatalf("unexpected client_id: %s", reg.ClientID)
	}
}

func TestCallRemoteMcpSendsInitializedAndParsesSSE(t *testing.T) {
	var seenInitialized bool
	var seenProtocolHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		method, _ := body["method"].(string)
		switch method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "sess-42")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      body["id"],
				"result": map[string]any{
					"protocolVersion": "2025-03-26",
					"capabilities":    map[string]any{"tools": map[string]any{}},
					"serverInfo":      map[string]any{"name": "mock-mcp", "version": "1.0.0"},
				},
			})
		case "notifications/initialized":
			seenInitialized = true
			seenProtocolHeader = r.Header.Get("MCP-Protocol-Version")
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			if r.Header.Get("Mcp-Session-Id") != "sess-42" {
				t.Errorf("missing Mcp-Session-Id")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			respPayload, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      body["id"],
				"result": map[string]any{
					"tools": []map[string]any{{"name": "create-doc", "description": "Create doc", "inputSchema": map[string]any{"type": "object"}}},
				},
			})
			_, _ = w.Write([]byte("event: message\ndata: " + string(respPayload) + "\n\n"))
		default:
			http.Error(w, "unknown method", http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	tools, sid, err := ListRemoteMcpTools(McpRemoteReq{Endpoint: srv.URL})
	if err != nil {
		t.Fatalf("ListRemoteMcpTools failed: %v", err)
	}
	if !seenInitialized {
		t.Fatalf("expected notifications/initialized handshake")
	}
	if seenProtocolHeader != "2025-03-26" {
		t.Fatalf("expected MCP-Protocol-Version header, got %q", seenProtocolHeader)
	}
	if sid != "sess-42" || len(tools) != 1 || tools[0].Name != "create-doc" {
		t.Fatalf("unexpected tools result: sid=%q tools=%+v", sid, tools)
	}
}

func TestParseOAuthCallbackInput(t *testing.T) {
	code, state, err := ParseOAuthCallbackInput("http://127.0.0.1:45678/oauth/callback?code=abc123&state=st9", "st9")
	if err != nil || code != "abc123" || state != "st9" {
		t.Fatalf("unexpected parse result: code=%q state=%q err=%v", code, state, err)
	}
	if _, _, err := ParseOAuthCallbackInput("http://127.0.0.1:45678/oauth/callback?code=abc123&state=wrong", "st9"); err == nil {
		t.Fatalf("expected state mismatch error")
	}
}
