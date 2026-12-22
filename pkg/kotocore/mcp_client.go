package kotocore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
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

// McpRemoteReq invokes a remote Streamable-HTTP MCP server using the official
// Model Context Protocol Go SDK (github.com/modelcontextprotocol/go-sdk/mcp).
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

// mcpHeaderRecorder injects custom headers, enforces MaxMcpResponseBytes on
// mobile, and captures non-2xx WWW-Authenticate details so callers receive
// structured *McpHTTPError values for 401 refresh and RFC 9728 discovery.
type mcpHeaderRecorder struct {
	base    http.RoundTripper
	headers map[string]string

	mu      sync.Mutex
	lastErr *McpHTTPError
}

func (r *mcpHeaderRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	for k, v := range r.headers {
		clone.Header.Set(k, v)
	}
	base := r.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(clone)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if req.Method != http.MethodDelete {
			snippet := clipUTF8Runes(string(body), 400)
			r.mu.Lock()
			r.lastErr = &McpHTTPError{
				StatusCode:      resp.StatusCode,
				WWWAuthenticate: resp.Header.Get("WWW-Authenticate"),
				Body:            snippet,
			}
			r.mu.Unlock()
		}
		resp.Body = io.NopCloser(bytes.NewReader(body))
	} else if resp.Body != nil {
		resp.Body = &limitedReadCloser{
			Reader: io.LimitReader(resp.Body, MaxMcpResponseBytes),
			Closer: resp.Body,
		}
	}
	return resp, nil
}

func (r *mcpHeaderRecorder) recordedError() *McpHTTPError {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastErr
}

type limitedReadCloser struct {
	io.Reader
	io.Closer
}

func clipUTF8Runes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	var out strings.Builder
	out.Grow(maxBytes)
	for _, r := range s {
		if out.Len()+len(string(r)) > maxBytes {
			break
		}
		out.WriteRune(r)
	}
	return out.String()
}

type pooledMcpEntry struct {
	session  *mcp.ClientSession
	recorder *mcpHeaderRecorder
	lastUsed time.Time
}

var (
	mcpPoolMu      sync.Mutex
	mcpSessionPool = map[string]*pooledMcpEntry{}
)

const (
	mcpSessionIdleTTL = 5 * time.Minute
	mcpSessionMaxPool = 16
)

func mcpPoolKey(endpoint string, headers map[string]string) string {
	h := sha256.New()
	_, _ = io.WriteString(h, strings.TrimSpace(endpoint))
	_, _ = io.WriteString(h, "\x00")
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		_, _ = io.WriteString(h, strings.ToLower(k))
		_, _ = io.WriteString(h, "=")
		_, _ = io.WriteString(h, headers[k])
		_, _ = io.WriteString(h, "\x00")
	}
	return hex.EncodeToString(h.Sum(nil))
}

func acquireMcpSession(ctx context.Context, req McpRemoteReq) (*mcp.ClientSession, *mcpHeaderRecorder, string, bool, error) {
	key := mcpPoolKey(req.Endpoint, req.Headers)
	now := time.Now()
	mcpPoolMu.Lock()
	for k, e := range mcpSessionPool {
		if now.Sub(e.lastUsed) > mcpSessionIdleTTL {
			_ = e.session.Close()
			delete(mcpSessionPool, k)
		}
	}
	if existing, ok := mcpSessionPool[key]; ok {
		existing.lastUsed = now
		existing.recorder.mu.Lock()
		existing.recorder.lastErr = nil
		existing.recorder.mu.Unlock()
		mcpPoolMu.Unlock()
		return existing.session, existing.recorder, key, true, nil
	}
	mcpPoolMu.Unlock()

	session, recorder, err := connectOfficialMcp(ctx, req)
	if err != nil {
		return nil, nil, key, false, err
	}
	mcpPoolMu.Lock()
	if len(mcpSessionPool) >= mcpSessionMaxPool {
		var oldestKey string
		var oldestTime time.Time
		for k, e := range mcpSessionPool {
			if oldestKey == "" || e.lastUsed.Before(oldestTime) {
				oldestKey = k
				oldestTime = e.lastUsed
			}
		}
		if oldestKey != "" {
			_ = mcpSessionPool[oldestKey].session.Close()
			delete(mcpSessionPool, oldestKey)
		}
	}
	mcpSessionPool[key] = &pooledMcpEntry{session: session, recorder: recorder, lastUsed: time.Now()}
	mcpPoolMu.Unlock()
	return session, recorder, key, false, nil
}

func evictMcpSession(key string, target *mcp.ClientSession) {
	mcpPoolMu.Lock()
	if existing, ok := mcpSessionPool[key]; ok && existing.session == target {
		delete(mcpSessionPool, key)
	}
	mcpPoolMu.Unlock()
	if target != nil {
		_ = target.Close()
	}
}

func connectOfficialMcp(ctx context.Context, req McpRemoteReq) (*mcp.ClientSession, *mcpHeaderRecorder, error) {
	if err := ValidateMcpEndpointURL(req.Endpoint); err != nil {
		return nil, nil, err
	}
	timeout := time.Duration(req.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = DefaultMcpTimeoutMs * time.Millisecond
	}
	recorder := &mcpHeaderRecorder{
		base:    http.DefaultTransport,
		headers: req.Headers,
	}
	httpClient := &http.Client{
		Timeout:   timeout,
		Transport: recorder,
	}
	transport := &mcp.StreamableClientTransport{
		Endpoint:             strings.TrimSpace(req.Endpoint),
		HTTPClient:           httpClient,
		MaxRetries:           -1,   // bounded single-shot mobile calls
		DisableStandaloneSSE: true, // mobile-friendly request-response only
		MaxEventSize:         MaxMcpResponseBytes,
	}
	client := mcp.NewClient(&mcp.Implementation{
		Name:    "kotocore",
		Version: PackageVersion,
	}, nil)
	session, err := client.Connect(ctx, transport, &mcp.ClientSessionOptions{
		ProtocolVersion: McpProtocolVersion,
	})
	if err != nil {
		if httpErr := recorder.recordedError(); httpErr != nil {
			return nil, recorder, fmt.Errorf("mcp initialize failed: %w", httpErr)
		}
		return nil, recorder, fmt.Errorf("mcp initialize failed: %w", err)
	}
	return session, recorder, nil
}

func wrapRecordedError(recorder *mcpHeaderRecorder, err error) error {
	if err == nil {
		return nil
	}
	if recorder != nil {
		if httpErr := recorder.recordedError(); httpErr != nil {
			var existing *McpHTTPError
			if !errors.As(err, &existing) {
				return fmt.Errorf("%w: %v", httpErr, err)
			}
		}
	}
	return err
}

func toMap(v any) (map[string]any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// CallRemoteMcp connects via the official MCP Go SDK Streamable-HTTP transport
// and executes standard MCP methods ("initialize", "tools/list", "tools/call",
// "resources/list", "prompts/list", "ping").
func CallRemoteMcp(req McpRemoteReq) (map[string]any, error) {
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

	// Retry once on a fresh handshake if a pooled session expired on the server side.
	for attempt := 0; attempt < 2; attempt++ {
		session, recorder, poolKey, reused, err := acquireMcpSession(ctx, req)
		if err != nil {
			return nil, err
		}
		res, callErr := invokeRemoteMcpOnSession(ctx, session, recorder, method, req.Params)
		if callErr == nil {
			return res, nil
		}
		evictMcpSession(poolKey, session)
		var httpErr *McpHTTPError
		isAuthErr := errors.As(callErr, &httpErr) && httpErr.StatusCode == http.StatusUnauthorized
		if !reused || isAuthErr || attempt == 1 {
			return nil, callErr
		}
	}
	return nil, fmt.Errorf("mcp call failed")
}

func invokeRemoteMcpOnSession(ctx context.Context, session *mcp.ClientSession, recorder *mcpHeaderRecorder, method string, params map[string]any) (map[string]any, error) {
	sid := session.ID()
	switch method {
	case "initialize":
		resMap, err := toMap(session.InitializeResult())
		if err != nil {
			return nil, err
		}
		return map[string]any{"session_id": sid, "result": resMap}, nil
	case "ping":
		if err := session.Ping(ctx, &mcp.PingParams{}); err != nil {
			return nil, wrapRecordedError(recorder, err)
		}
		return map[string]any{"session_id": sid, "result": map[string]any{}}, nil
	case "tools/list":
		var all []*mcp.Tool
		for tool, iterErr := range session.Tools(ctx, &mcp.ListToolsParams{}) {
			if iterErr != nil {
				return nil, wrapRecordedError(recorder, iterErr)
			}
			all = append(all, tool)
		}
		resMap, err := toMap(&mcp.ListToolsResult{Tools: all})
		if err != nil {
			return nil, err
		}
		return map[string]any{"session_id": sid, "result": resMap}, nil
	case "tools/call":
		name, _ := params["name"].(string)
		if strings.TrimSpace(name) == "" {
			return nil, fmt.Errorf("tool name is required")
		}
		args := params["arguments"]
		if args == nil {
			args = map[string]any{}
		}
		callRes, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name:      name,
			Arguments: args,
		})
		if err != nil {
			return nil, wrapRecordedError(recorder, err)
		}
		resMap, err := toMap(callRes)
		if err != nil {
			return nil, err
		}
		return map[string]any{"session_id": sid, "result": resMap}, nil
	case "resources/list":
		res, err := session.ListResources(ctx, &mcp.ListResourcesParams{})
		if err != nil {
			return nil, wrapRecordedError(recorder, err)
		}
		resMap, err := toMap(res)
		if err != nil {
			return nil, err
		}
		return map[string]any{"session_id": sid, "result": resMap}, nil
	case "prompts/list":
		res, err := session.ListPrompts(ctx, &mcp.ListPromptsParams{})
		if err != nil {
			return nil, wrapRecordedError(recorder, err)
		}
		resMap, err := toMap(res)
		if err != nil {
			return nil, err
		}
		return map[string]any{"session_id": sid, "result": resMap}, nil
	default:
		return nil, fmt.Errorf("unsupported mcp method %q", method)
	}
}

// ListRemoteMcpTools connects to a remote MCP endpoint via the official MCP Go
// SDK, automatically following tools/list pagination.
func ListRemoteMcpTools(req McpRemoteReq) ([]McpRemoteTool, string, error) {
	timeout := time.Duration(req.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = DefaultMcpTimeoutMs * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	for attempt := 0; attempt < 2; attempt++ {
		session, recorder, poolKey, reused, err := acquireMcpSession(ctx, req)
		if err != nil {
			return nil, "", err
		}
		tools := make([]McpRemoteTool, 0, 16)
		var iterFail error
		for t, iterErr := range session.Tools(ctx, &mcp.ListToolsParams{}) {
			if iterErr != nil {
				iterFail = wrapRecordedError(recorder, iterErr)
				break
			}
			if t == nil || strings.TrimSpace(t.Name) == "" {
				continue
			}
			item := McpRemoteTool{
				Name:        strings.TrimSpace(t.Name),
				Title:       strings.TrimSpace(t.Title),
				Description: strings.TrimSpace(t.Description),
			}
			if t.InputSchema != nil {
				if raw, err := json.Marshal(t.InputSchema); err == nil {
					item.InputSchema = raw
				}
			}
			if t.Annotations != nil {
				if item.Title == "" {
					item.Title = strings.TrimSpace(t.Annotations.Title)
				}
				item.ReadOnlyHint = t.Annotations.ReadOnlyHint
				if t.Annotations.DestructiveHint != nil {
					item.DestructiveHint = *t.Annotations.DestructiveHint
				}
			}
			tools = append(tools, item)
		}
		if iterFail == nil {
			return tools, session.ID(), nil
		}
		evictMcpSession(poolKey, session)
		var httpErr *McpHTTPError
		isAuthErr := errors.As(iterFail, &httpErr) && httpErr.StatusCode == http.StatusUnauthorized
		if !reused || isAuthErr || attempt == 1 {
			return nil, "", iterFail
		}
	}
	return nil, "", fmt.Errorf("mcp tools/list failed")
}

// CallRemoteMcpTool invokes tools/call on a remote MCP server via the official SDK.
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
