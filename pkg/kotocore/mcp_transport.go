package kotocore

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
)

var mcpHTTPSessionSeq atomic.Uint64

// MCPHTTPHandler returns a ready-to-mount Streamable-HTTP MCP Server handler.
// Any Go host (e.g. desktop app, CLI daemon, or local gateway) can expose
// KotoCore sessions to external MCP agents in a single line of code.
func (st *Store) MCPHTTPHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, MaxMcpResponseBytes))
		if err != nil {
			http.Error(w, "read error", http.StatusBadRequest)
			return
		}
		resp := st.HandleMcpRPC(body)
		sid := r.Header.Get("Mcp-Session-Id")
		if sid == "" {
			sid = fmt.Sprintf("koto-mcp-%d", mcpHTTPSessionSeq.Add(1))
		}
		w.Header().Set("Mcp-Session-Id", sid)
		if resp.JSONRPC == "" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})
}

// ServeMCPStdio serves newline-delimited JSON-RPC 2.0 MCP requests from [r]
// and writes responses to [w] until EOF (standard Claude Desktop / Cursor stdio transport).
func (st *Store) ServeMCPStdio(r io.Reader, w io.Writer) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 8192), MaxMcpResponseBytes)
	enc := json.NewEncoder(w)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		resp := st.HandleMcpRPC([]byte(line))
		if resp.JSONRPC == "" {
			continue
		}
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}
