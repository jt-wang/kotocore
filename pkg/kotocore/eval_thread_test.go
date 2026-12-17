package kotocore

import (
	"encoding/json"
	"strings"
	"testing"
)

// Eval E9 (Protocol Thread Durability): UI sheets/popovers are ephemeral,
// whereas Human <-> AI conversations (both global cross-recording threads and
// per-session threads) MUST be durable, isolated, survive UI dismiss while
// in-flight, survive process crash via WAL, and stay accessible over MCP.
func TestEvalE9_DurableGlobalAndPerSessionThreads(t *testing.T) {
	dir := t.TempDir()
	fs, err := NewFileStorage(dir)
	if err != nil {
		t.Fatalf("NewFileStorage: %v", err)
	}
	st, _, err := NewStoreWithStorage(fs)
	if err != nil {
		t.Fatalf("NewStoreWithStorage: %v", err)
	}
	// Threads are a first-class L1 Context capability (works even on L1 hosts!).
	st.SetCapabilities(ProfileL1Context())

	s1, _ := st.CreateSession(SessionCreateReq{ID: "call-a", Title: "Tokyo Dinner", Tags: []string{"dinner"}})
	s2, _ := st.CreateSession(SessionCreateReq{ID: "call-b", Title: "Q1 Planning", Tags: []string{"work"}})
	_, _, _ = st.UpsertSegment(SegmentUpsertReq{
		SessionID: s1.ID,
		Segment:   Segment{ID: "seg-1", Speaker: "them", StartMs: 45000, EndMs: 49000, Text: "Table for 2 confirmed", Final: true},
	})

	// 1. Open isolated global thread and per-session threads (idempotent open).
	globalThread, err := st.OpenThread(ThreadOpenReq{
		ID:    "global",
		Kind:  ThreadKindGlobal,
		Title: "全局 AI 对话",
		Scope: &Scope{SessionIDs: []string{s1.ID, s2.ID}},
	})
	if err != nil || globalThread.ID != "global" || globalThread.Kind != ThreadKindGlobal {
		t.Fatalf("OpenThread(global) failed: %+v err=%v", globalThread, err)
	}

	perA, err := st.OpenThread(ThreadOpenReq{
		ID:        "session:" + s1.ID,
		Kind:      ThreadKindSession,
		SessionID: s1.ID,
		Title:     s1.Title,
	})
	if err != nil || perA.SessionID != s1.ID {
		t.Fatalf("OpenThread(perA) failed: %+v err=%v", perA, err)
	}

	// 2. Simulate user sending a question, UI sheet dismissed while AI is still thinking,
	//    and AI finishing in the background + saving an unsent draft on global.
	if _, err := st.SetThreadStatus(ThreadStatusReq{ThreadID: perA.ID, Status: ThreadStatusThinking}); err != nil {
		t.Fatalf("SetThreadStatus: %v", err)
	}
	if _, err := st.AppendThreadTurn(ThreadAppendReq{
		ThreadID: perA.ID,
		Role:     "user",
		Text:     "预约确认了吗？",
	}); err != nil {
		t.Fatalf("AppendThreadTurn(user): %v", err)
	}
	// Background completion after sheet dismissed.
	turn, err := st.AppendThreadTurn(ThreadAppendReq{
		ThreadID:  perA.ID,
		Role:      "assistant",
		Text:      "已确认两人位。",
		Reasoning: "核对了 00:45 原文。",
		Refs:      []ArtifactRef{{SessionID: s1.ID, SegmentID: "seg-1", Label: "00:45"}},
	})
	if err != nil || turn.Role != "assistant" {
		t.Fatalf("AppendThreadTurn(assistant): %+v err=%v", turn, err)
	}
	if _, err := st.SetThreadStatus(ThreadStatusReq{ThreadID: perA.ID, Status: ThreadStatusIdle}); err != nil {
		t.Fatalf("SetThreadStatus(idle): %v", err)
	}

	// Save draft + user turn on global thread (must stay completely isolated from perA).
	if _, err := st.SetThreadDraft(ThreadDraftReq{
		ThreadID: globalThread.ID,
		Draft:    "帮我对比这两通通话的待办",
		Scope:    &Scope{SessionIDs: []string{s1.ID, s2.ID}, Tags: []string{"work"}},
	}); err != nil {
		t.Fatalf("SetThreadDraft: %v", err)
	}
	if _, err := st.AppendThreadTurn(ThreadAppendReq{
		ThreadID: globalThread.ID,
		Role:     "user",
		Text:     "汇总本周所有通话",
	}); err != nil {
		t.Fatalf("AppendThreadTurn(global): %v", err)
	}

	// Verify isolation via Invoke API.
	rawPerA := st.Invoke("thread.get", `{"thread_id":"session:call-a"}`)
	if !strings.Contains(rawPerA, "已确认两人位") || strings.Contains(rawPerA, "汇总本周所有通话") {
		t.Fatalf("thread isolation broken for perA: %s", rawPerA)
	}

	// Verify L1 MCP exposes koto_list_threads & koto_get_thread.
	listResp := st.HandleMcpRPC([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	l1Tools := extractToolNames(t, listResp)
	if !l1Tools["koto_list_threads"] || !l1Tools["koto_get_thread"] {
		t.Fatalf("L1 MCP must expose koto_list_threads and koto_get_thread, got %v", l1Tools)
	}
	getResp := st.HandleMcpRPC([]byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"koto_get_thread","arguments":{"thread_id":"session:call-a"}}}`))
	getJSON, _ := json.Marshal(getResp)
	if !strings.Contains(string(getJSON), "已确认两人位") {
		t.Fatalf("MCP koto_get_thread missing persisted turn: %s", string(getJSON))
	}

	// 3. Simulate app kill & WAL recovery: BOTH global + per-session threads, turns, and drafts survive!
	_ = fs.Close()
	fs2, err := NewFileStorage(dir)
	if err != nil {
		t.Fatalf("reopen storage: %v", err)
	}
	defer fs2.Close()
	recovered, _, err := NewStoreWithStorage(fs2)
	if err != nil {
		t.Fatalf("recover store: %v", err)
	}

	recPerA, err := recovered.GetThread(perA.ID)
	if err != nil || len(recPerA.Turns) != 2 || recPerA.Status != ThreadStatusIdle {
		t.Fatalf("recovered perA thread mismatch: %+v err=%v", recPerA, err)
	}
	recGlobal, err := recovered.GetThread(globalThread.ID)
	if err != nil || len(recGlobal.Turns) != 1 || recGlobal.DraftInput != "帮我对比这两通通话的待办" {
		t.Fatalf("recovered global thread mismatch: %+v err=%v", recGlobal, err)
	}

	// 4. Clearing perA ("新对话") resets only perA and leaves global untouched.
	if _, err := recovered.ClearThread(perA.ID); err != nil {
		t.Fatalf("ClearThread: %v", err)
	}
	afterClearA, _ := recovered.GetThread(perA.ID)
	afterClearGlobal, _ := recovered.GetThread(globalThread.ID)
	if len(afterClearA.Turns) != 0 {
		t.Fatalf("expected perA cleared, got %d turns", len(afterClearA.Turns))
	}
	if len(afterClearGlobal.Turns) != 1 {
		t.Fatalf("clearing perA must not affect global thread, got %d turns", len(afterClearGlobal.Turns))
	}
}
