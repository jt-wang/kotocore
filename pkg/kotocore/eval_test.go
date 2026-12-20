package kotocore

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type evalVectors struct {
	ABI           string `json:"abi"`
	TagsNormalize []struct {
		Name     string   `json:"name"`
		Input    []string `json:"input"`
		Expected []string `json:"expected"`
	} `json:"tags_normalize"`
	ProvenanceRefs struct {
		Session  SessionCreateReq `json:"session"`
		Segments []Segment        `json:"segments"`
		Refs     []ArtifactRef    `json:"refs"`
		Expected []struct {
			SegmentID string `json:"segment_id"`
			Valid     bool   `json:"valid"`
			StartMs   int64  `json:"start_ms"`
			EndMs     int64  `json:"end_ms"`
			Reason    string `json:"reason"`
		} `json:"expected"`
	} `json:"provenance_refs"`
	PolicyInvariants struct {
		InitialMode                          string `json:"initial_mode"`
		ProposeInPassiveStatus               string `json:"propose_in_passive_status"`
		ProposeInAgentAutoStatus             string `json:"propose_in_agent_auto_status"`
		ProposeNeedsApprovalInAgentAutoState string `json:"propose_needs_approval_in_agent_auto_status"`
		SteerInAgentAutoInterrupts           bool   `json:"steer_in_agent_auto_interrupts"`
		TakeoverFromAgentAutoInterrupts      bool   `json:"takeover_from_agent_auto_interrupts"`
	} `json:"policy_invariants"`
}

func loadEvalVectors(t *testing.T) evalVectors {
	t.Helper()
	path := filepath.Join("..", "..", "spec", "eval_vectors.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read eval_vectors.json: %v", err)
	}
	var v evalVectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("unmarshal eval_vectors.json: %v", err)
	}
	return v
}

// E1: Protocol & Provenance Parity against spec/eval_vectors.json
func TestEvalE1_ProtocolAndProvenanceParity(t *testing.T) {
	v := loadEvalVectors(t)
	if v.ABI != ABIVersion {
		t.Fatalf("ABI mismatch: spec=%q core=%q", v.ABI, ABIVersion)
	}

	for _, tc := range v.TagsNormalize {
		got := NormalizeTags(tc.Input)
		if len(got) != len(tc.Expected) {
			t.Fatalf("tags[%s]: got %v want %v", tc.Name, got, tc.Expected)
		}
		for i := range got {
			if got[i] != tc.Expected[i] {
				t.Fatalf("tags[%s][%d]: got %q want %q", tc.Name, i, got[i], tc.Expected[i])
			}
		}
	}

	st := NewStore()
	if _, err := st.CreateSession(v.ProvenanceRefs.Session); err != nil {
		t.Fatalf("create session: %v", err)
	}
	for _, seg := range v.ProvenanceRefs.Segments {
		if _, _, err := st.UpsertSegment(SegmentUpsertReq{
			SessionID: v.ProvenanceRefs.Session.ID,
			Segment:   seg,
		}); err != nil {
			t.Fatalf("upsert segment %s: %v", seg.ID, err)
		}
	}
	putResp, err := st.PutArtifact(ArtifactPutReq{
		SessionID: v.ProvenanceRefs.Session.ID,
		Kind:      "custom.summary",
		Mime:      "application/json",
		Body:      `{"note":"arbitrary format"}`,
		Refs:      v.ProvenanceRefs.Refs,
	})
	if err != nil {
		t.Fatalf("put artifact: %v", err)
	}
	if len(putResp.ResolvedRefs) != len(v.ProvenanceRefs.Expected) {
		t.Fatalf("resolved refs len=%d want=%d", len(putResp.ResolvedRefs), len(v.ProvenanceRefs.Expected))
	}
	for i, want := range v.ProvenanceRefs.Expected {
		got := putResp.ResolvedRefs[i]
		if got.SegmentID != want.SegmentID || got.Valid != want.Valid ||
			got.StartMs != want.StartMs || got.EndMs != want.EndMs || got.Reason != want.Reason {
			t.Fatalf("ref[%d] got=%+v want=%+v", i, got, want)
		}
	}
}

// E1b: Voxt 2.x multi-track Source ("mic"/"system") + Snapshot + State/Stage lifecycle
func TestEvalE1_MultiTrackAndLiveSnapshot(t *testing.T) {
	st := NewStore()
	sess, err := st.CreateSession(SessionCreateReq{
		ID:    "voxt_m1",
		Title: "Weekly Sync",
		Tags:  []string{"#eng", "weekly"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if sess.State != StateActive {
		t.Fatalf("expected active state, got %q", sess.State)
	}
	// Draft segment on system track + final segment on mic track
	if _, _, err := st.UpsertSegment(SegmentUpsertReq{
		SessionID: "voxt_m1",
		Segment: Segment{
			ID:      "sys_1",
			Source:  "system",
			Speaker: "Remote",
			StartMs: 1000,
			EndMs:   2500,
			Text:    "Let's review the latency...",
			Final:   false,
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.UpsertSegment(SegmentUpsertReq{
		SessionID: "voxt_m1",
		Segment: Segment{
			ID:      "mic_1",
			Source:  "mic",
			Speaker: "Me",
			StartMs: 3000,
			EndMs:   4200,
			Text:    "Latency is under 50 microseconds.",
			Final:   true,
		},
	}); err != nil {
		t.Fatal(err)
	}

	snap, err := st.Snapshot("voxt_m1")
	if err != nil {
		t.Fatal(err)
	}
	if snap.LiveBySrc["system"] == "" {
		t.Fatalf("expected live system draft in snapshot, got %+v", snap)
	}
	if snap.LatestFinal == nil || snap.LatestFinal.ID != "mic_1" || snap.LatestFinal.Source != "mic" {
		t.Fatalf("unexpected latest final segment: %+v", snap.LatestFinal)
	}

	// Source-filtered query
	q := st.QuerySessions(SessionQueryReq{Query: "latency", Sources: []string{"mic"}})
	if len(q.Hits) != 1 || q.Hits[0].SegmentID != "mic_1" {
		t.Fatalf("source-filtered query failed: %+v", q)
	}

	prog := 0.65
	updated, err := st.UpdateSessionState(SessionStateUpdateReq{
		SessionID: "voxt_m1",
		State:     StateFinishing,
		Stage:     "summary",
		Progress:  &prog,
	})
	if err != nil || updated.State != StateFinishing || updated.Stage != "summary" || updated.Progress != 0.65 {
		t.Fatalf("unexpected state update: %+v err=%v", updated, err)
	}
}

// E1c: Multi-recording Scope, cross-session Artifact + Provenance Refs, and Custom Tool extensibility
func TestEvalE1_MultiRecordingScopeCrossProvenanceAndCustomTools(t *testing.T) {
	st := NewStore()
	_, _ = st.CreateSession(SessionCreateReq{
		ID: "mon", Title: "Monday Kickoff", StartedAtMs: 1000,
		Tags: []string{"client-acme", "q4"}, Metadata: map[string]any{"account": "acme"},
	})
	_, _ = st.CreateSession(SessionCreateReq{
		ID: "wed", Title: "Wednesday Technical", StartedAtMs: 2000,
		Tags: []string{"client-acme", "q4"}, Metadata: map[string]any{"account": "acme"},
	})
	_, _ = st.CreateSession(SessionCreateReq{
		ID: "fri", Title: "Personal Note", StartedAtMs: 3000,
		Tags: []string{"client-acme", "private"}, Metadata: map[string]any{"account": "personal"},
	})
	_, _, _ = st.UpsertSegment(SegmentUpsertReq{
		SessionID: "mon",
		Segment:   Segment{ID: "m1", Speaker: "Alice", StartMs: 100, EndMs: 900, Text: "Pricing cap is 50k.", Final: true},
	})
	_, _, _ = st.UpsertSegment(SegmentUpsertReq{
		SessionID: "wed",
		Segment:   Segment{ID: "w1", Speaker: "Bob", StartMs: 2000, EndMs: 4500, Text: "Launch date locked to Dec 20.", Final: true},
	})

	// Dynamic Scope excludes "private" tag and matches metadata account=acme -> only wed, mon.
	ids := st.ResolveScope(Scope{
		Tags:        []string{"client-acme"},
		ExcludeTags: []string{"private"},
		MetadataEq:  map[string]string{"account": "acme"},
	})
	if len(ids) != 2 || ids[0] != "wed" || ids[1] != "mon" {
		t.Fatalf("ResolveScope got %v want [wed mon]", ids)
	}

	// Single multi-recording Artifact citing segments across BOTH mon and wed recordings!
	putResp, err := st.PutArtifact(ArtifactPutReq{
		Scope: &Scope{Tags: []string{"client-acme"}, ExcludeTags: []string{"private"}},
		Kind:  "weekly.synthesis",
		Mime:  "text/markdown",
		Body:  "Pricing cap 50k; launch Dec 20.",
		Refs: []ArtifactRef{
			{SessionID: "mon", SegmentID: "m1", Label: "pricing"},
			{SessionID: "wed", SegmentID: "w1", Label: "launch"},
			{SessionID: "ghost", SegmentID: "x1", Label: "bad_session"},
		},
	})
	if err != nil {
		t.Fatalf("PutArtifact multi-session: %v", err)
	}
	if len(putResp.Artifact.SessionIDs) != 2 {
		t.Fatalf("expected 2 linked sessions, got %v", putResp.Artifact.SessionIDs)
	}
	if len(putResp.ResolvedRefs) != 3 ||
		!putResp.ResolvedRefs[0].Valid || putResp.ResolvedRefs[0].SessionID != "mon" ||
		!putResp.ResolvedRefs[1].Valid || putResp.ResolvedRefs[1].SessionID != "wed" ||
		putResp.ResolvedRefs[2].Valid || putResp.ResolvedRefs[2].Reason != "session_not_found" {
		t.Fatalf("unexpected cross-session resolved refs: %+v", putResp.ResolvedRefs)
	}

	// Verify artifact is discoverable from either linked session OR scope.
	if arts := st.ListArtifacts("mon", "weekly.synthesis", nil); len(arts) != 1 {
		t.Fatalf("expected artifact linked to mon, got %d", len(arts))
	}

	// Host-extensible custom tool automatically surfaces in MCP tools/list & tools/call!
	if err := st.RegisterTool(CustomTool{
		Name:        "host_push_notion_batch",
		Description: "Host-registered custom tool operating across multiple sessions.",
		Handler: func(argsJSON []byte) (any, error) {
			return map[string]any{"pushed": true, "bytes": len(argsJSON)}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	listResp := st.HandleMcpRPC([]byte(`{"jsonrpc":"2.0","id":10,"method":"tools/list"}`))
	rawList, _ := json.Marshal(listResp.Result)
	if !strings.Contains(string(rawList), "host_push_notion_batch") {
		t.Fatalf("custom host tool missing from MCP tools/list: %s", string(rawList))
	}
	callResp := st.HandleMcpRPC([]byte(`{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"host_push_notion_batch","arguments":{"ids":["mon","wed"]}}}`))
	if callResp.Error != nil {
		t.Fatalf("custom host tool call error: %+v", callResp.Error)
	}
	rawCall, _ := json.Marshal(callResp.Result)
	if !strings.Contains(string(rawCall), `\"pushed\":true`) {
		t.Fatalf("unexpected custom tool result: %s", string(rawCall))
	}
}

// E2: BYOA Policy & Safety Invariants (0 violations)
func TestEvalE2_BYOAPolicyAndPrivacyInvariants(t *testing.T) {
	v := loadEvalVectors(t)
	st := NewStore()
	sess, err := st.CreateSession(SessionCreateReq{ID: "p1", Title: "Booking Call"})
	if err != nil {
		t.Fatal(err)
	}
	if sess.ControlMode != v.PolicyInvariants.InitialMode {
		t.Fatalf("initial mode got=%q want=%q", sess.ControlMode, v.PolicyInvariants.InitialMode)
	}

	// Proposing action in passive mode MUST require approval.
	act1, err := st.ProposeAction(ProposeActionReq{
		SessionID: "p1",
		Kind:      "speak",
		Payload:   map[string]any{"text": "Hello"},
	})
	if err != nil || act1.Status != v.PolicyInvariants.ProposeInPassiveStatus {
		t.Fatalf("passive propose got=%+v err=%v", act1, err)
	}

	// Switch to agent_auto.
	if _, err := st.SetControlMode(SetControlModeReq{SessionID: "p1", Mode: ControlModeAgentAuto}); err != nil {
		t.Fatal(err)
	}
	act2, err := st.ProposeAction(ProposeActionReq{
		SessionID: "p1",
		Kind:      "speak",
		Payload:   map[string]any{"text": "Table for two at 7pm."},
	})
	if err != nil || act2.Status != v.PolicyInvariants.ProposeInAgentAutoStatus {
		t.Fatalf("agent_auto propose got=%+v err=%v", act2, err)
	}

	// needs_approval=true MUST hold even in agent_auto.
	act3, err := st.ProposeAction(ProposeActionReq{
		SessionID:     "p1",
		Kind:          "speak",
		NeedsApproval: true,
		Payload:       map[string]any{"text": "Confirming $200 deposit."},
	})
	if err != nil || act3.Status != v.PolicyInvariants.ProposeNeedsApprovalInAgentAutoState {
		t.Fatalf("needs_approval propose got=%+v err=%v", act3, err)
	}

	// Private steering MUST interrupt in agent_auto AND NEVER leak to public queries or MCP reads.
	const secretPhrase = "SECRET_BUDGET_LIMIT_42000"
	steerResp, err := st.Steer(SteerReq{SessionID: "p1", Text: "Never exceed " + secretPhrase})
	if err != nil || steerResp.Interrupted != v.PolicyInvariants.SteerInAgentAutoInterrupts {
		t.Fatalf("steer got=%+v err=%v", steerResp, err)
	}
	if q := st.QuerySessions(SessionQueryReq{Query: secretPhrase}); len(q.Hits) != 0 {
		t.Fatalf("PRIVACY VIOLATION: private steering leaked into session.query: %+v", q.Hits)
	}
	pub, err := st.GetSession("p1", false)
	if err != nil || len(pub.PrivateNotes) != 0 {
		t.Fatalf("PRIVACY VIOLATION: private notes returned when includePrivate=false")
	}

	// Human takeover from agent_auto MUST emit action.interrupt.
	takeover, err := st.SetControlMode(SetControlModeReq{SessionID: "p1", Mode: ControlModeHumanDirect})
	if err != nil || takeover.Interrupted != v.PolicyInvariants.TakeoverFromAgentAutoInterrupts {
		t.Fatalf("takeover got=%+v err=%v", takeover, err)
	}
}

// E3: MCP Server (JSON-RPC 2.0) + Streamable-HTTP/SSE MCP Client real loopback
func TestEvalE3_McpServerAndRemoteClient(t *testing.T) {
	st := NewStore()
	_, _ = st.CreateSession(SessionCreateReq{ID: "m1", Title: "Q4 Roadmap", Tags: []string{"roadmap"}})
	_, _, _ = st.UpsertSegment(SegmentUpsertReq{
		SessionID: "m1",
		Segment:   Segment{ID: "s1", Speaker: "PM", StartMs: 500, EndMs: 4000, Text: "Launch KotoCore open source.", Final: true},
	})
	_, _ = st.Steer(SteerReq{SessionID: "m1", Text: "PRIVATE_MCP_CHECK"})

	// 1. Embedded MCP Server tests (initialize, tools/list, tools/call, resources/read)
	initResp := st.HandleMcpRPC([]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	if initResp.Error != nil {
		t.Fatalf("mcp initialize error: %+v", initResp.Error)
	}
	toolsResp := st.HandleMcpRPC([]byte(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	if toolsResp.Error != nil {
		t.Fatalf("mcp tools/list error: %+v", toolsResp.Error)
	}
	readResp := st.HandleMcpRPC([]byte(`{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"kotocore://session/m1"}}`))
	if readResp.Error != nil {
		t.Fatalf("mcp resources/read error: %+v", readResp.Error)
	}
	rawRead, _ := json.Marshal(readResp.Result)
	if strings.Contains(string(rawRead), "PRIVATE_MCP_CHECK") {
		t.Fatalf("PRIVACY VIOLATION: private steer leaked into MCP resources/read")
	}

	// 2. Real HTTP + SSE Streamable-HTTP loopback MCP Client test
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var req RPCRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if req.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "sid-loopback-1")
			w.Header().Set("Content-Type", "application/json")
			rawReq, _ := json.Marshal(req)
			_ = json.NewEncoder(w).Encode(st.HandleMcpRPC(rawReq))
			return
		}
		if r.Header.Get("Mcp-Session-Id") != "sid-loopback-1" {
			http.Error(w, "missing session header", http.StatusBadRequest)
			return
		}
		if req.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		// Reply as SSE stream to verify SSE parsing path too.
		w.Header().Set("Content-Type", "text/event-stream")
		rawReq, _ := json.Marshal(req)
		payload, _ := json.Marshal(st.HandleMcpRPC(rawReq))
		_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", string(payload))
	}))
	defer srv.Close()

	remoteResp, err := CallRemoteMcp(McpRemoteReq{
		Endpoint:  srv.URL,
		Method:    "tools/list",
		TimeoutMs: 3000,
	})
	if err != nil {
		t.Fatalf("CallRemoteMcp failed: %v", err)
	}
	if remoteResp["session_id"] != "sid-loopback-1" {
		t.Fatalf("expected session_id sid-loopback-1, got %v", remoteResp["session_id"])
	}
}

// E4: Memory & O(1) Event Ring Budget Gate (3-hour meeting simulation)
func TestEvalE4_ThreeHourMeetingMemoryAndRingBudget(t *testing.T) {
	InitMobileMemoryBudget()
	st := NewStore()
	_, err := st.CreateSession(SessionCreateReq{ID: "long_3h", Title: "3-Hour Summit", EventCap: DefaultEventRingCap})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate 5,000 segments (~1 segment every 2.1s for 3 hours) + 5,000 extra events = 10,000+ events.
	for i := 0; i < 5000; i++ {
		start := int64(i * 2100)
		_, _, err := st.UpsertSegment(SegmentUpsertReq{
			SessionID: "long_3h",
			Segment: Segment{
				ID:      fmt.Sprintf("seg_%d", i),
				Source:  "system",
				Speaker: "SpeakerA",
				StartMs: start,
				EndMs:   start + 1900,
				Text:    "Discussion point about architecture, memory efficiency, and open protocol guarantees.",
				Lang:    "en",
				Final:   true,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.EmitEvent(EventEmitReq{SessionID: "long_3h", Type: "silence.boundary"}); err != nil {
			t.Fatal(err)
		}
	}

	// Verify bounded ring buffer capped at DefaultEventRingCap and reports truncation cleanly.
	polled, err := st.PollEvents(EventPollReq{SessionID: "long_3h", AfterSeq: 1, Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if !polled.Truncated {
		t.Fatalf("expected ring buffer truncation after 10,000 events")
	}
	if len(polled.Events) != DefaultEventRingCap {
		t.Fatalf("ring size=%d want=%d", len(polled.Events), DefaultEventRingCap)
	}

	// Measure live heap after GC — must stay strictly under 16 MiB budget!
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	heapMiB := float64(ms.HeapAlloc) / (1024 * 1024)
	t.Logf("3-hour simulation (5,000 segments + 10,000 events): HeapAlloc=%.2f MiB, HeapInuse=%.2f MiB",
		heapMiB, float64(ms.HeapInuse)/(1024*1024))
	if heapMiB > 16.0 {
		t.Fatalf("MEMORY BUDGET EXCEEDED: HeapAlloc=%.2f MiB > 16.0 MiB", heapMiB)
	}
}
