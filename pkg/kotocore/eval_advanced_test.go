package kotocore

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// E6 (Eval-First): Pluggable Storage + Crash-Safe JSONL WAL recovery across restart & torn write.
func TestEvalE6_PluggableStorageAndCrashRecovery(t *testing.T) {
	dir := t.TempDir()
	fs, err := NewFileStorage(dir)
	if err != nil {
		t.Fatalf("NewFileStorage: %v", err)
	}

	st1, stats1, err := NewStoreWithStorage(fs)
	if err != nil {
		t.Fatalf("NewStoreWithStorage initial: %v", err)
	}
	if stats1.RecoveredRecords != 0 || stats1.CorruptLinesSkipped != 0 {
		t.Fatalf("expected clean initial stats, got %+v", stats1)
	}

	_, err = st1.CreateSession(SessionCreateReq{
		ID:          "rec_1",
		Title:       "Board Prep",
		StartedAtMs: 10000,
		Tags:        []string{"board", "q4"},
		ControlMode: ControlModeAgentAuto,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st1.CreateSession(SessionCreateReq{
		ID:          "rec_2",
		Title:       "Finance Sync",
		StartedAtMs: 20000,
		Tags:        []string{"board", "q4"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = st1.UpsertSegment(SegmentUpsertReq{
		SessionID: "rec_1",
		Segment:   Segment{ID: "s1", Source: "mic", Speaker: "CEO", StartMs: 500, EndMs: 2500, Text: "Revenue grew 3x.", Final: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = st1.UpsertSegment(SegmentUpsertReq{
		SessionID: "rec_2",
		Segment:   Segment{ID: "s2", Source: "system", Speaker: "CFO", StartMs: 1200, EndMs: 4100, Text: "Runway is 28 months.", Final: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st1.PutArtifact(ArtifactPutReq{
		SessionIDs: []string{"rec_1", "rec_2"},
		Kind:       "board.brief",
		Mime:       "text/markdown",
		Body:       "3x growth, 28mo runway.",
		Refs: []ArtifactRef{
			{SessionID: "rec_1", SegmentID: "s1", Label: "growth"},
			{SessionID: "rec_2", SegmentID: "s2", Label: "runway"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st1.Steer(SteerReq{SessionID: "rec_1", Text: "Keep valuation private"})
	if err != nil {
		t.Fatal(err)
	}
	if err := fs.Close(); err != nil {
		t.Fatal(err)
	}

	// Simulate mid-write crash: append a corrupt truncated JSON line to the WAL.
	walPath := filepath.Join(dir, "kotocore.wal.jsonl")
	f, err := os.OpenFile(walPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("open wal for torn-write sim: %v", err)
	}
	_, _ = f.WriteString(`{"op":"segment.upsert","payload":{"broken_mid_crash` + "\n")
	_ = f.Close()

	// Reopen store from disk -> must recover 100% of committed state and skip 1 corrupt line!
	fs2, err := NewFileStorage(dir)
	if err != nil {
		t.Fatalf("reopen FileStorage: %v", err)
	}
	defer fs2.Close()

	st2, stats2, err := NewStoreWithStorage(fs2)
	if err != nil {
		t.Fatalf("recover store: %v", err)
	}
	if stats2.CorruptLinesSkipped != 1 {
		t.Fatalf("expected 1 corrupt line skipped, got %+v", stats2)
	}
	if st2.SessionCount() != 2 {
		t.Fatalf("expected 2 recovered sessions, got %d", st2.SessionCount())
	}
	got1, err := st2.GetSession("rec_1", true)
	if err != nil {
		t.Fatal(err)
	}
	if got1.Session.ControlMode != ControlModeAgentAuto || len(got1.Segments) != 1 || len(got1.PrivateNotes) != 1 {
		t.Fatalf("incomplete rec_1 recovery: %+v", got1)
	}
	arts := st2.ListArtifacts("", "board.brief", nil)
	if len(arts) != 1 || len(arts[0].SessionIDs) != 2 {
		t.Fatalf("expected multi-session artifact recovered, got %+v", arts)
	}
	resolved, err := st2.ResolveRefs(ResolveRefsReq{Refs: arts[0].Refs})
	if err != nil || len(resolved) != 2 || !resolved[0].Valid || !resolved[1].Valid {
		t.Fatalf("cross-session refs failed after recovery: %+v err=%v", resolved, err)
	}
}

// E7 (Eval-First): Non-blocking reactive event bus + 1-line HTTP & Stdio MCP servers.
func TestEvalE7_ReactiveBusAndMcpTransports(t *testing.T) {
	st := NewStore()
	_, _ = st.CreateSession(SessionCreateReq{ID: "live_1", Title: "Live Demo", Tags: []string{"demo"}})

	// 1. Slow subscriber with tiny buffer (4) must NEVER block 150 burst events and must count drops.
	slowSub := st.Subscribe("live_1", 4)
	defer slowSub.Close()
	allSub := st.SubscribeAll(16)
	defer allSub.Close()

	for i := 0; i < 150; i++ {
		if _, err := st.EmitEvent(EventEmitReq{SessionID: "live_1", Type: "silence.boundary"}); err != nil {
			t.Fatal(err)
		}
	}
	if slowSub.Dropped() == 0 {
		t.Fatalf("expected slow subscriber drop counter > 0 after 150 burst into cap-4 channel")
	}
	// Drain at least 1 event from allSub to verify delivery.
	select {
	case ev := <-allSub.C():
		if ev.SessionID != "live_1" || ev.Type != "silence.boundary" {
			t.Fatalf("unexpected subscribed event: %+v", ev)
		}
	default:
		t.Fatalf("expected buffered events on SubscribeAll channel")
	}

	// 2. Embeddable 1-line HTTP MCP Server tested end-to-end with CallRemoteMcp!
	srv := httptest.NewServer(st.MCPHTTPHandler())
	defer srv.Close()

	res, err := CallRemoteMcp(McpRemoteReq{
		Endpoint: srv.URL,
		Method:   "tools/call",
		Params: map[string]any{
			"name": "koto_list_sessions",
			"arguments": map[string]any{
				"limit": 5,
			},
		},
		TimeoutMs: 3000,
	})
	if err != nil {
		t.Fatalf("CallRemoteMcp against MCPHTTPHandler failed: %v", err)
	}
	rawHTTP, _ := json.Marshal(res)
	if !strings.Contains(string(rawHTTP), "live_1") {
		t.Fatalf("expected live_1 in MCP HTTP response, got %s", string(rawHTTP))
	}

	// 3. Embeddable 1-line Stdio MCP Server (newline-delimited JSON-RPC 2.0).
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"koto_snapshot","arguments":{"session_id":"live_1"}}}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	if err := st.ServeMCPStdio(strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeMCPStdio failed: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 JSON-RPC responses from stdio server, got %d: %s", len(lines), out.String())
	}
	if !strings.Contains(lines[2], "live_1") {
		t.Fatalf("expected live_1 snapshot in stdio response 3, got %s", lines[2])
	}
}
