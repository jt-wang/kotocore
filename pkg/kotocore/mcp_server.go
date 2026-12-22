package kotocore

import (
	"encoding/json"
	"fmt"
	"strings"
)

// RPCRequest is a standard JSON-RPC 2.0 MCP request.
type RPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// RPCError is a standard JSON-RPC 2.0 error object.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// RPCResponse is a standard JSON-RPC 2.0 MCP response.
type RPCResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id,omitempty"`
	Result  any       `json:"result,omitempty"`
	Error   *RPCError `json:"error,omitempty"`
}

var mcpToolsCatalog = []map[string]any{
	{
		"name":        "koto_list_sessions",
		"description": "List recent KotoCore voice/meeting sessions (newest first).",
		"inputSchema": map[string]any{
			"type":       "object",
			"properties": map[string]any{"limit": map[string]any{"type": "integer"}},
		},
	},
	{
		"name":        "koto_get_session",
		"description": "Read a session's metadata, public transcript segments, and attached artifacts.",
		"inputSchema": map[string]any{
			"type":       "object",
			"properties": map[string]any{"session_id": map[string]any{"type": "string"}},
			"required":   []string{"session_id"},
		},
	},
	{
		"name":        "koto_snapshot",
		"description": "Get compact live snapshot of a session (state, stage, progress, live draft by source, latest final segment).",
		"inputSchema": map[string]any{
			"type":       "object",
			"properties": map[string]any{"session_id": map[string]any{"type": "string"}},
			"required":   []string{"session_id"},
		},
	},
	{
		"name":        "koto_query_sessions",
		"description": "Search across sessions by keywords, tags, sources, or time range (byte-bounded).",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":       map[string]any{"type": "string"},
				"tags":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"sources":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"session_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"limit":       map[string]any{"type": "integer"},
				"max_bytes":   map[string]any{"type": "integer"},
			},
		},
	},
	{
		"name":        "koto_resolve_scope",
		"description": "Resolve a multi-recording scope (by session_ids, tags, exclude_tags, time range, or metadata) into matching session IDs.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_ids":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"tags":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"exclude_tags": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"after_ms":     map[string]any{"type": "integer"},
				"before_ms":    map[string]any{"type": "integer"},
				"metadata_eq":  map[string]any{"type": "object"},
			},
		},
	},
	{
		"name":        "koto_put_artifact",
		"description": "Attach any format-agnostic artifact (single-session, multi-session, or workspace-wide) with verified cross-session provenance refs.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id":  map[string]any{"type": "string"},
				"session_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"scope":       map[string]any{"type": "object"},
				"kind":        map[string]any{"type": "string"},
				"mime":        map[string]any{"type": "string"},
				"body":        map[string]any{"type": "string"},
				"refs":        map[string]any{"type": "array"},
			},
			"required": []string{"kind", "body"},
		},
	},
	{
		"name":        "koto_list_threads",
		"description": "List durable Human <-> AI conversation threads (global cross-recording and per-session threads).",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id": map[string]any{"type": "string"},
				"kind":       map[string]any{"type": "string"},
				"limit":      map[string]any{"type": "integer"},
			},
		},
	},
	{
		"name":        "koto_get_thread",
		"description": "Read a durable Human <-> AI thread's scope, turns, citations, draft input, and status.",
		"inputSchema": map[string]any{
			"type":       "object",
			"properties": map[string]any{"thread_id": map[string]any{"type": "string"}},
			"required":   []string{"thread_id"},
		},
	},
	{
		"name":        "koto_suggest_speaker",
		"description": "Propose an AI-inferred speaker display name with evidence (never overwrites a human-confirmed speaker binding).",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id":     map[string]any{"type": "string"},
				"speaker_id":     map[string]any{"type": "string"},
				"suggested_name": map[string]any{"type": "string"},
				"confidence":     map[string]any{"type": "number"},
				"evidence_ref":   map[string]any{"type": "object"},
			},
			"required": []string{"session_id", "speaker_id", "suggested_name"},
		},
	},
	{
		"name":        "koto_propose_action",
		"description": "Propose an action on a live session (e.g. speak, notify_user) gated by KotoCore's policy state machine.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id":     map[string]any{"type": "string"},
				"kind":           map[string]any{"type": "string"},
				"payload":        map[string]any{"type": "object"},
				"needs_approval": map[string]any{"type": "boolean"},
				"replaces_id":    map[string]any{"type": "string"},
			},
			"required": []string{"session_id", "kind"},
		},
	},
}

// HandleMcpRPC processes one JSON-RPC 2.0 MCP message against the store.
// Works identically over stdio, local HTTP, WebSocket, or C-ABI!
func (st *Store) HandleMcpRPC(raw []byte) RPCResponse {
	var req RPCRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return RPCResponse{
			JSONRPC: "2.0",
			Error:   &RPCError{Code: -32700, Message: "parse error: " + err.Error()},
		}
	}
	switch req.Method {
	case "initialize":
		caps := st.Capabilities()
		return RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": "2025-03-26",
				"capabilities": map[string]any{
					"tools":     map[string]any{},
					"resources": map[string]any{},
					"experimental": map[string]any{
						"kotocore": map[string]any{
							"profile":      caps.Profile,
							"capabilities": caps,
							"guarantees":   IndispensableGuarantees(),
						},
					},
				},
				"serverInfo": map[string]any{
					"name":    "kotocore",
					"version": PackageVersion,
				},
			},
		}
	case "ping":
		return RPCResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "tools/list":
		caps := st.Capabilities()
		st.mu.RLock()
		tools := make([]map[string]any, 0, len(mcpToolsCatalog)+len(st.toolOrder))
		for _, tool := range mcpToolsCatalog {
			name, _ := tool["name"].(string)
			if name == "koto_snapshot" && !caps.LivePresence {
				continue
			}
			if name == "koto_propose_action" && !caps.CoAgency {
				continue
			}
			tools = append(tools, tool)
		}
		for _, name := range st.toolOrder {
			ct := st.customTools[name]
			schema := ct.InputSchema
			if schema == nil {
				schema = map[string]any{"type": "object"}
			}
			tools = append(tools, map[string]any{
				"name":        ct.Name,
				"description": ct.Description,
				"inputSchema": schema,
			})
		}
		st.mu.RUnlock()
		return RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": tools},
		}
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return RPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &RPCError{Code: -32602, Message: "invalid params: " + err.Error()},
			}
		}
		data, err := st.callMcpTool(p.Name, p.Arguments)
		if err != nil {
			return RPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"isError": true,
					"content": []map[string]any{{"type": "text", "text": err.Error()}},
				},
			}
		}
		encoded, _ := json.Marshal(data)
		return RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"content": []map[string]any{{"type": "text", "text": string(encoded)}},
			},
		}
	case "resources/list":
		sessions := st.ListSessions(50)
		resources := make([]map[string]any, 0, len(sessions))
		for _, s := range sessions {
			name := s.Title
			if name == "" {
				name = s.ID
			}
			resources = append(resources, map[string]any{
				"uri":      "kotocore://session/" + s.ID,
				"name":     name,
				"mimeType": "application/json",
			})
		}
		return RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"resources": resources},
		}
	case "resources/read":
		var p struct {
			URI string `json:"uri"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return RPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &RPCError{Code: -32602, Message: "invalid params"},
			}
		}
		const prefix = "kotocore://session/"
		if !strings.HasPrefix(p.URI, prefix) {
			return RPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &RPCError{Code: -32602, Message: "unsupported resource URI"},
			}
		}
		id := strings.TrimPrefix(p.URI, prefix)
		got, err := st.GetSession(id, false)
		if err != nil {
			return RPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &RPCError{Code: -32004, Message: err.Error()},
			}
		}
		encoded, _ := json.Marshal(got)
		return RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"contents": []map[string]any{{
					"uri":      p.URI,
					"mimeType": "application/json",
					"text":     string(encoded),
				}},
			},
		}
	default:
		// Per JSON-RPC 2.0 / MCP spec, notifications omit `id` and expect no error response.
		if req.ID == nil || strings.HasPrefix(req.Method, "notifications/") {
			return RPCResponse{}
		}
		return RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &RPCError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)},
		}
	}
}

func (st *Store) callMcpTool(name string, rawArgs json.RawMessage) (any, error) {
	if len(rawArgs) == 0 {
		rawArgs = []byte("{}")
	}
	switch name {
	case "koto_list_sessions":
		var r struct {
			Limit int `json:"limit"`
		}
		_ = json.Unmarshal(rawArgs, &r)
		return map[string]any{"sessions": st.ListSessions(r.Limit)}, nil
	case "koto_get_session":
		var r struct {
			SessionID string `json:"session_id"`
		}
		if err := json.Unmarshal(rawArgs, &r); err != nil {
			return nil, err
		}
		// Private steering notes are NEVER exposed via MCP public reads.
		return st.GetSession(r.SessionID, false)
	case "koto_snapshot":
		if !st.hasLivePresence() {
			return nil, capabilityError("live_presence", name)
		}
		var r struct {
			SessionID string `json:"session_id"`
		}
		if err := json.Unmarshal(rawArgs, &r); err != nil {
			return nil, err
		}
		return st.Snapshot(r.SessionID)
	case "koto_query_sessions":
		var r SessionQueryReq
		if err := json.Unmarshal(rawArgs, &r); err != nil {
			return nil, err
		}
		return st.QuerySessions(r), nil
	case "koto_resolve_scope":
		var r Scope
		if err := json.Unmarshal(rawArgs, &r); err != nil {
			return nil, err
		}
		return map[string]any{"session_ids": st.ResolveScope(r)}, nil
	case "koto_put_artifact":
		var r ArtifactPutReq
		if err := json.Unmarshal(rawArgs, &r); err != nil {
			return nil, err
		}
		return st.PutArtifact(r)
	case "koto_list_threads":
		var r ThreadListReq
		_ = json.Unmarshal(rawArgs, &r)
		return map[string]any{"threads": st.ListThreadsFiltered(r)}, nil
	case "koto_get_thread":
		var r struct {
			ThreadID string `json:"thread_id"`
		}
		if err := json.Unmarshal(rawArgs, &r); err != nil {
			return nil, err
		}
		return st.GetThread(r.ThreadID)
	case "koto_suggest_speaker":
		var r SpeakerSuggestReq
		if err := json.Unmarshal(rawArgs, &r); err != nil {
			return nil, err
		}
		return st.SuggestSpeaker(r)
	case "koto_propose_action":
		if !st.hasCoAgency() {
			return nil, capabilityError("co_agency", name)
		}
		var r ProposeActionReq
		if err := json.Unmarshal(rawArgs, &r); err != nil {
			return nil, err
		}
		return st.ProposeAction(r)
	default:
		st.mu.RLock()
		ct, ok := st.customTools[name]
		st.mu.RUnlock()
		if ok {
			return ct.Handler(rawArgs)
		}
		return nil, fmt.Errorf("unknown tool %q", name)
	}
}
