package kotocore

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Eval E8: Human <-> Voice App <-> AI Capability Negotiation & Indispensable Invariants.
// A voice app should NEVER be forced to implement every layer of the protocol.
// Hosts declare which capability slices they support (L1 Context, L2 Live Presence,
// L3 Co-Agency), and both Invoke and MCP dynamically advertise and enforce that contract.
func TestEvalE8_CapabilityNegotiationAndIndispensableInvariants(t *testing.T) {
	// --- 1. L1 Context-only host (e.g., voice recorder archive + multi-recording AI) ---
	l1 := NewStore()
	l1.SetCapabilities(ProfileL1Context())

	sess, err := l1.CreateSession(SessionCreateReq{Title: "Field Note", Tags: []string{"research"}})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, _, err := l1.UpsertSegment(SegmentUpsertReq{
		SessionID: sess.ID,
		Segment:   Segment{Speaker: "me", Text: "Key insight from interview", Final: true},
	}); err != nil {
		t.Fatalf("UpsertSegment: %v", err)
	}

	// runtime.capabilities reports the declared profile and indispensable protocol guarantees.
	rawCap := l1.Invoke("runtime.capabilities", "{}")
	var capEnv struct {
		OK   bool `json:"ok"`
		Data struct {
			Capabilities Capabilities `json:"capabilities"`
			Guarantees   []string     `json:"guarantees"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(rawCap), &capEnv); err != nil || !capEnv.OK {
		t.Fatalf("runtime.capabilities failed: %s", rawCap)
	}
	if capEnv.Data.Capabilities.Profile != "l1_context" ||
		!capEnv.Data.Capabilities.Context ||
		capEnv.Data.Capabilities.LivePresence ||
		capEnv.Data.Capabilities.CoAgency {
		t.Fatalf("unexpected L1 capabilities: %+v", capEnv.Data.Capabilities)
	}
	if len(capEnv.Data.Guarantees) < 4 {
		t.Fatalf("expected indispensable protocol guarantees to be advertised, got %v", capEnv.Data.Guarantees)
	}

	// MCP initialize advertises host capabilities to connecting AI agents.
	initResp := l1.HandleMcpRPC([]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	initJSON, _ := json.Marshal(initResp)
	if !strings.Contains(string(initJSON), `"l1_context"`) {
		t.Fatalf("MCP initialize must advertise kotocore capability profile: %s", string(initJSON))
	}

	// MCP tools/list on L1 MUST expose context/artifact tools and HIDE live snapshot & co-agency actions.
	listResp := l1.HandleMcpRPC([]byte(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	l1Tools := extractToolNames(t, listResp)
	for _, want := range []string{"koto_list_sessions", "koto_get_session", "koto_query_sessions", "koto_resolve_scope", "koto_put_artifact"} {
		if !l1Tools[want] {
			t.Fatalf("L1 host missing expected tool %q (got %v)", want, l1Tools)
		}
	}
	for _, forbid := range []string{"koto_snapshot", "koto_propose_action"} {
		if l1Tools[forbid] {
			t.Fatalf("L1 host must NOT advertise %q (got %v)", forbid, l1Tools)
		}
	}

	// Direct invocation or MCP call to an unsupported Co-Agency method must fail deterministically.
	denied := l1.Invoke("policy.propose_action", `{"session_id":"`+sess.ID+`","kind":"speak"}`)
	if !strings.Contains(denied, `"capability_unsupported"`) {
		t.Fatalf("expected capability_unsupported on L1 policy.propose_action, got: %s", denied)
	}
	mcpDenied := l1.HandleMcpRPC([]byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"koto_propose_action","arguments":{"session_id":"` + sess.ID + `","kind":"speak"}}}`))
	mcpDeniedJSON, _ := json.Marshal(mcpDenied)
	if !strings.Contains(string(mcpDeniedJSON), `"isError":true`) || !strings.Contains(string(mcpDeniedJSON), "capability_unsupported") {
		t.Fatalf("expected MCP error capability_unsupported on L1, got: %s", string(mcpDeniedJSON))
	}

	// --- 2. L2 Live Presence host (e.g., live meeting transcription + Live Activity / Floating Window) ---
	l2 := NewStore()
	l2.SetCapabilities(ProfileL2Live())
	l2Sess, _ := l2.CreateSession(SessionCreateReq{Title: "Weekly Standup"})
	l2Tools := extractToolNames(t, l2.HandleMcpRPC([]byte(`{"jsonrpc":"2.0","id":4,"method":"tools/list"}`)))
	if !l2Tools["koto_snapshot"] {
		t.Fatalf("L2 host must advertise koto_snapshot")
	}
	if l2Tools["koto_propose_action"] {
		t.Fatalf("L2 host must NOT advertise koto_propose_action")
	}
	snapResp := l2.HandleMcpRPC([]byte(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"koto_snapshot","arguments":{"session_id":"` + l2Sess.ID + `"}}}`))
	snapJSON, _ := json.Marshal(snapResp)
	if strings.Contains(string(snapJSON), `"isError":true`) {
		t.Fatalf("L2 koto_snapshot should succeed: %s", string(snapJSON))
	}
	if !strings.Contains(l2.Invoke("policy.set_control_mode", `{"session_id":"`+l2Sess.ID+`","mode":"agent_auto"}`), `"capability_unsupported"`) {
		t.Fatalf("L2 host must reject policy.set_control_mode")
	}

	// --- 3. L3 Co-Agency host (default): full capabilities + indispensable zero-backpressure takeover ---
	l3 := NewStore()
	l3Tools := extractToolNames(t, l3.HandleMcpRPC([]byte(`{"jsonrpc":"2.0","id":6,"method":"tools/list"}`)))
	if !l3Tools["koto_snapshot"] || !l3Tools["koto_propose_action"] {
		t.Fatalf("L3 default host must advertise all 7 tools, got %v", l3Tools)
	}
	callSess, _ := l3.CreateSession(SessionCreateReq{Title: "Booking Call", ControlMode: ControlModeAgentAuto})
	pending, err := l3.ProposeAction(ProposeActionReq{
		SessionID: callSess.ID, Kind: "speak", NeedsApproval: true,
		Payload: map[string]any{"text": "Confirming credit card"},
	})
	if err != nil || pending.Status != "pending_approval" {
		t.Fatalf("expected pending_approval action, got %+v err=%v", pending, err)
	}

	// Attach a completely stalled AI subscriber and flood 500 events.
	stalled := l3.Subscribe(callSess.ID, 2)
	defer stalled.Close()
	for i := 0; i < 500; i++ {
		_, _ = l3.EmitEvent(EventEmitReq{SessionID: callSess.ID, Type: "transcript.delta", Payload: map[string]any{"i": i}})
	}

	// Indispensable protocol guarantee: human takeover & interrupt must never stall on slow AI consumers.
	start := time.Now()
	resp, err := l3.SetControlMode(SetControlModeReq{
		SessionID: callSess.ID, Mode: ControlModeHumanDirect,
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("human takeover failed: %v", err)
	}
	if !resp.Interrupted {
		t.Fatalf("expected Interrupted=true on human takeover from agent_auto, got %+v", resp)
	}
	if elapsed > 10*time.Millisecond {
		t.Fatalf("indispensable latency breach: human takeover took %v under stalled subscriber", elapsed)
	}
	if stalled.Dropped() == 0 {
		t.Fatalf("expected non-blocking drops on stalled subscriber")
	}
}

func extractToolNames(t *testing.T, resp RPCResponse) map[string]bool {
	t.Helper()
	b, _ := json.Marshal(resp.Result)
	var parsed struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(b, &parsed); err != nil {
		t.Fatalf("decode tools/list: %v (%s)", err, string(b))
	}
	out := make(map[string]bool, len(parsed.Tools))
	for _, tool := range parsed.Tools {
		out[tool.Name] = true
	}
	return out
}
