package kotocore

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	DefaultMcpTimeoutMs = 15000
	MaxMcpResponseBytes = 2 << 20 // 2 MiB response ceiling for mobile memory safety
	McpProtocolVersion  = "2025-03-26"
)

// McpHTTPError captures non-2xx responses from an MCP endpoint, including
// WWW-Authenticate headers needed for RFC 9728 OAuth discovery and 401 refresh.
type McpHTTPError struct {
	StatusCode      int
	WWWAuthenticate string
	Body            string
}

func (e *McpHTTPError) Error() string {
	return fmt.Sprintf("http %d: %s", e.StatusCode, strings.TrimSpace(e.Body))
}

// ValidateMcpEndpointURL enforces HTTPS for remote endpoints (allowing plain
// HTTP only on localhost/127.0.0.1/::1) and rejects embedded userinfo secrets.
func ValidateMcpEndpointURL(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fmt.Errorf("endpoint is required")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("invalid endpoint URL: %w", err)
	}
	if parsed.User != nil {
		return fmt.Errorf("endpoint URL must not contain embedded credentials")
	}
	scheme := strings.ToLower(parsed.Scheme)
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return fmt.Errorf("endpoint host is required")
	}
	switch scheme {
	case "https":
		return nil
	case "http":
		if host == "localhost" || host == "127.0.0.1" || host == "::1" {
			return nil
		}
		return fmt.Errorf("remote MCP endpoint must use https://")
	default:
		return fmt.Errorf("endpoint must be https:// (or http://localhost)")
	}
}

// McpRemoteReq invokes a remote Streamable-HTTP MCP server (e.g. Notion,
// Feishu, Lark, Linear, or any user-configured MCP endpoint).
type McpRemoteReq struct {
	Endpoint  string            `json:"endpoint"`
	Headers   map[string]string `json:"headers,omitempty"`
	Method    string            `json:"method"`
	Params    map[string]any    `json:"params,omitempty"`
	TimeoutMs int               `json:"timeout_ms,omitempty"`
}

// McpRemoteTool describes a tool advertised by a remote MCP server via tools/list.
type McpRemoteTool struct {
	Name            string          `json:"name"`
	Title           string          `json:"title,omitempty"`
	Description     string          `json:"description,omitempty"`
	InputSchema     json.RawMessage `json:"inputSchema,omitempty"`
	ReadOnlyHint    bool            `json:"readOnlyHint,omitempty"`
	DestructiveHint bool            `json:"destructiveHint,omitempty"`
}

// CallRemoteMcp performs Streamable-HTTP MCP handshake (initialize +
// notifications/initialized) + JSON-RPC call (supporting JSON and SSE replies).
func CallRemoteMcp(req McpRemoteReq) (map[string]any, error) {
	if err := ValidateMcpEndpointURL(req.Endpoint); err != nil {
		return nil, err
	}
	endpoint := strings.TrimSpace(req.Endpoint)
	method := strings.TrimSpace(req.Method)
	if method == "" {
		return nil, fmt.Errorf("method is required")
	}
	timeout := time.Duration(req.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = DefaultMcpTimeoutMs * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	client := &http.Client{Timeout: timeout}

	sessionID := ""
	if method != "initialize" {
		initBody := map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "initialize",
			"params": map[string]any{
				"protocolVersion": McpProtocolVersion,
				"capabilities":    map[string]any{},
				"clientInfo": map[string]any{
					"name":    "kotocore",
					"version": PackageVersion,
				},
			},
		}
		_, sid, err := postMcpJSON(ctx, client, endpoint, req.Headers, "", false, initBody)
		if err != nil {
			return nil, fmt.Errorf("mcp initialize failed: %w", err)
		}
		sessionID = sid

		// Send MCP notifications/initialized; ignore 202/204/empty body per spec.
		notifyBody := map[string]any{
			"jsonrpc": "2.0",
			"method":  "notifications/initialized",
		}
		_, sidAfterNotify, _ := postMcpJSON(ctx, client, endpoint, req.Headers, sessionID, true, notifyBody)
		if sidAfterNotify != "" {
			sessionID = sidAfterNotify
		}
	}

	callBody := map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  method,
		"params":  req.Params,
	}
	rpcResp, _, err := postMcpJSON(ctx, client, endpoint, req.Headers, sessionID, false, callBody)
	if err != nil {
		return nil, err
	}
	if errObj, ok := rpcResp["error"].(map[string]any); ok {
		return nil, fmt.Errorf("mcp error %v: %v", errObj["code"], errObj["message"])
	}
	return map[string]any{
		"session_id": sessionID,
		"result":     rpcResp["result"],
	}, nil
}

// ListRemoteMcpTools connects to a remote MCP endpoint and parses its tools/list response.
func ListRemoteMcpTools(req McpRemoteReq) ([]McpRemoteTool, string, error) {
	req.Method = "tools/list"
	if req.Params == nil {
		req.Params = map[string]any{}
	}
	resp, err := CallRemoteMcp(req)
	if err != nil {
		return nil, "", err
	}
	sessionID, _ := resp["session_id"].(string)
	resultMap, _ := resp["result"].(map[string]any)
	rawTools, _ := resultMap["tools"].([]any)
	tools := make([]McpRemoteTool, 0, len(rawTools))
	for _, entry := range rawTools {
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		name, _ := m["name"].(string)
		if strings.TrimSpace(name) == "" {
			continue
		}
		tool := McpRemoteTool{
			Name:        name,
			Title:       stringField(m, "title"),
			Description: stringField(m, "description"),
		}
		if schema, ok := m["inputSchema"]; ok && schema != nil {
			if b, err := json.Marshal(schema); err == nil {
				tool.InputSchema = b
			}
		}
		if ann, ok := m["annotations"].(map[string]any); ok {
			if tool.Title == "" {
				tool.Title = stringField(ann, "title")
			}
			tool.ReadOnlyHint, _ = ann["readOnlyHint"].(bool)
			tool.DestructiveHint, _ = ann["destructiveHint"].(bool)
		}
		tools = append(tools, tool)
	}
	return tools, sessionID, nil
}

// CallRemoteMcpTool invokes tools/call on a remote MCP server.
func CallRemoteMcpTool(req McpRemoteReq, toolName string, arguments map[string]any) (map[string]any, error) {
	if strings.TrimSpace(toolName) == "" {
		return nil, fmt.Errorf("tool name is required")
	}
	if arguments == nil {
		arguments = map[string]any{}
	}
	req.Method = "tools/call"
	req.Params = map[string]any{
		"name":      toolName,
		"arguments": arguments,
	}
	return CallRemoteMcp(req)
}

func stringField(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return strings.TrimSpace(v)
}

func postMcpJSON(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	headers map[string]string,
	sessionID string,
	allowEmptyBody bool,
	payload map[string]any,
) (map[string]any, string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, "", err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, "", err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json, text/event-stream")
	httpReq.Header.Set("MCP-Protocol-Version", McpProtocolVersion)
	if sessionID != "" {
		httpReq.Header.Set("Mcp-Session-Id", sessionID)
	}
	for k, v := range headers {
		httpReq.Header.Set(k, v)
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	limited := io.LimitReader(resp.Body, MaxMcpResponseBytes)
	bodyBytes, err := io.ReadAll(limited)
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := string(bodyBytes)
		if len(snippet) > 400 {
			snippet = snippet[:400]
		}
		return nil, "", &McpHTTPError{
			StatusCode:      resp.StatusCode,
			WWWAuthenticate: resp.Header.Get("WWW-Authenticate"),
			Body:            snippet,
		}
	}
	newSid := resp.Header.Get("Mcp-Session-Id")
	if newSid == "" {
		newSid = sessionID
	}
	if allowEmptyBody && len(bytes.TrimSpace(bodyBytes)) == 0 {
		return map[string]any{}, newSid, nil
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/event-stream") {
		parsed, err := parseSSEDataJSON(bodyBytes)
		if err != nil {
			return nil, newSid, err
		}
		return parsed, newSid, nil
	}
	var out map[string]any
	if err := json.Unmarshal(bodyBytes, &out); err != nil {
		return nil, newSid, fmt.Errorf("invalid mcp json: %w", err)
	}
	return out, newSid, nil
}

func parseSSEDataJSON(body []byte) (map[string]any, error) {
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 4096), 1<<20)
	var dataBuf strings.Builder
	var last map[string]any
	flush := func() {
		if dataBuf.Len() == 0 {
			return
		}
		var m map[string]any
		if json.Unmarshal([]byte(dataBuf.String()), &m) == nil {
			last = m
		}
		dataBuf.Reset()
	}
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			flush()
			continue
		}
		if strings.HasPrefix(line, "data:") {
			if dataBuf.Len() > 0 {
				dataBuf.WriteByte('\n')
			}
			dataBuf.WriteString(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	flush()
	if last == nil {
		return nil, fmt.Errorf("no JSON payload found in SSE stream")
	}
	return last, nil
}
