package kotocore

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	DefaultMcpTimeoutMs = 15000
	MaxMcpResponseBytes = 2 << 20 // 2 MiB response ceiling for mobile memory safety
)

// McpRemoteReq invokes a remote Streamable-HTTP MCP server (e.g. Notion,
// Linear, Obsidian bridge, or any user-configured MCP endpoint).
type McpRemoteReq struct {
	Endpoint  string            `json:"endpoint"`
	Headers   map[string]string `json:"headers,omitempty"`
	Method    string            `json:"method"`
	Params    map[string]any    `json:"params,omitempty"`
	TimeoutMs int               `json:"timeout_ms,omitempty"`
}

// CallRemoteMcp performs Streamable-HTTP MCP handshake + JSON-RPC call (JSON or SSE).
func CallRemoteMcp(req McpRemoteReq) (map[string]any, error) {
	endpoint := strings.TrimSpace(req.Endpoint)
	if endpoint == "" {
		return nil, fmt.Errorf("endpoint is required")
	}
	if !strings.HasPrefix(endpoint, "https://") && !strings.HasPrefix(endpoint, "http://") {
		return nil, fmt.Errorf("endpoint must be http:// or https://")
	}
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
				"protocolVersion": "2025-03-26",
				"capabilities":    map[string]any{},
				"clientInfo": map[string]any{
					"name":    "kotocore",
					"version": PackageVersion,
				},
			},
		}
		_, sid, err := postMcpJSON(ctx, client, endpoint, req.Headers, "", initBody)
		if err != nil {
			return nil, fmt.Errorf("mcp initialize failed: %w", err)
		}
		sessionID = sid
	}

	callBody := map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  method,
		"params":  req.Params,
	}
	rpcResp, _, err := postMcpJSON(ctx, client, endpoint, req.Headers, sessionID, callBody)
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

func postMcpJSON(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	headers map[string]string,
	sessionID string,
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
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		return nil, "", fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(snippet))
	}
	newSid := resp.Header.Get("Mcp-Session-Id")
	if newSid == "" {
		newSid = sessionID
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
