package kotocore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Eval E10: Deep Human <-> Voice App <-> AI Protocol Semantics:
//  1. Commit Horizon & Revision stability (frozen segments never silently mutate raw text;
//     LLM polish writes revised_text + translations with monotonic revision; Snapshot exposes active_tail)
//  2. Decoupled Speaker Roster (AI can suggest with evidence, NEVER silently overwrite human-confirmed names;
//     bindings hydrate ResolveRefs & MCP reads in O(1) without mutating segments)
//  3. Multi-Thread History & Filtering (multiple threads per session + global, WAL-recovered)
//  4. Media Lifecycle ("Delete Audio Only" -> audio_status="pruned" preserves all transcripts/refs/threads)
func TestEvalE10_CommitHorizonSpeakerRosterMultiThreadAndMediaLifecycle(t *testing.T) {
	dir := t.TempDir()
	fs, err := NewFileStorage(dir)
	if err != nil {
		t.Fatalf("NewFileStorage: %v", err)
	}
	st, _, err := NewStoreWithStorage(fs)
	if err != nil {
		t.Fatalf("NewStoreWithStorage: %v", err)
	}
	st.SetCapabilities(ProfileL2Live())

	sess, err := st.CreateSession(SessionCreateReq{
		ID:          "meetup-panel",
		Title:       "SGLang Omni Panel",
		AudioStatus: AudioStatusRecording,
	})
	if err != nil || sess.AudioStatus != AudioStatusRecording {
		t.Fatalf("CreateSession audio_status: %+v err=%v", sess, err)
	}

	// --- 1. Commit Horizon & Revised Text / Translations ---
	// Emit a streaming draft segment first.
	seg1, _, err := st.UpsertSegment(SegmentUpsertReq{
		SessionID: sess.ID,
		Segment: Segment{
			ID: "seg-1", Source: "mic", Speaker: "S1",
			StartMs: 1000, EndMs: 3200,
			Text: "uh we ship omni friday", Lang: "en",
			Final: false, Committed: false,
		},
	})
	if err != nil || seg1.Revision != 1 || seg1.Committed {
		t.Fatalf("initial draft segment unexpected: %+v err=%v", seg1, err)
	}

	// Snapshot should include seg-1 in active_tail while uncommitted.
	snap1, err := st.Snapshot(sess.ID)
	if err != nil || snap1.CommittedCount != 0 || len(snap1.ActiveTail) != 1 {
		t.Fatalf("expected 0 committed & 1 active_tail, got %+v err=%v", snap1, err)
	}

	// Commit seg-1 with LLM polish + multi-language translation (single-pass).
	seg1c, _, err := st.UpsertSegment(SegmentUpsertReq{
		SessionID: sess.ID,
		Segment: Segment{
			ID: "seg-1", Source: "mic", Speaker: "S1",
			StartMs: 1000, EndMs: 3500,
			Text:         "uh we ship omni friday",
			RevisedText:  "We are shipping SGLang Omni on Friday.",
			Translations: map[string]string{"zh": "我们将在周五发布 SGLang Omni。"},
			Lang:         "en",
			Final:        true,
			Committed:    true,
		},
	})
	if err != nil || !seg1c.Committed || seg1c.Revision != 2 {
		t.Fatalf("committed segment unexpected: %+v err=%v", seg1c, err)
	}

	// Add a new live draft seg-2 below the freeze line.
	_, _, err = st.UpsertSegment(SegmentUpsertReq{
		SessionID: sess.ID,
		Segment: Segment{
			ID: "seg-2", Source: "mic", Speaker: "S2",
			StartMs: 4000, EndMs: 5200,
			Text: "thanks richard let me add", Lang: "en",
			Final: false, Committed: false,
		},
	})
	if err != nil {
		t.Fatalf("seg-2 upsert: %v", err)
	}

	// COMMIT HORIZON INVARIANT: attempting to silently overwrite raw Text of a committed
	// segment (without ForceRewrite) MUST NOT mutate raw Text, while still allowing
	// additive translation/revised_text refinement!
	seg1Refined, _, err := st.UpsertSegment(SegmentUpsertReq{
		SessionID: sess.ID,
		Segment: Segment{
			ID:           "seg-1",
			Text:         "COMPLETELY DIFFERENT DESTRUCTIVE REWRITE",
			Translations: map[string]string{"ja": "金曜日にSGLang Omniをリリースします。"},
		},
	})
	if err != nil {
		t.Fatalf("refinement upsert failed: %v", err)
	}
	if seg1Refined.Text != "uh we ship omni friday" {
		t.Fatalf("commit horizon violated! committed raw text mutated to %q", seg1Refined.Text)
	}
	if seg1Refined.Translations["zh"] == "" || seg1Refined.Translations["ja"] == "" {
		t.Fatalf("expected merged translations on committed segment, got %+v", seg1Refined.Translations)
	}
	if seg1Refined.Revision != 3 {
		t.Fatalf("expected monotonic revision 3, got %d", seg1Refined.Revision)
	}

	// Snapshot now shows CommittedCount=1 and ActiveTail=[seg-2] only (frozen seg-1 excluded from active_tail).
	snap2, err := st.Snapshot(sess.ID)
	if err != nil || snap2.CommittedCount != 1 || len(snap2.ActiveTail) != 1 || snap2.ActiveTail[0].ID != "seg-2" {
		t.Fatalf("snapshot commit horizon mismatch: %+v err=%v", snap2, err)
	}

	// --- 2. Speaker Roster (AI Suggest vs Human Confirm) ---
	// AI suggests S1 -> "Richard" with evidence ref.
	s1Sug, err := st.SuggestSpeaker(SpeakerSuggestReq{
		SessionID:     sess.ID,
		SpeakerID:     "S1",
		SuggestedName: "Richard",
		Confidence:    0.93,
		EvidenceRef:   &ArtifactRef{SessionID: sess.ID, SegmentID: "seg-2", Label: "thanks richard"},
	})
	if err != nil || s1Sug.Confirmed || s1Sug.SuggestedName != "Richard" || s1Sug.DisplayName != "" {
		t.Fatalf("AI suggestion should remain unconfirmed: %+v err=%v", s1Sug, err)
	}

	// Human confirms S1 -> "Richard (Host)".
	s1Bound, err := st.BindSpeaker(SpeakerBindReq{
		SessionID:   sess.ID,
		SpeakerID:   "S1",
		DisplayName: "Richard (Host)",
		Confirmed:   true,
	})
	if err != nil || !s1Bound.Confirmed || s1Bound.DisplayName != "Richard (Host)" {
		t.Fatalf("BindSpeaker failed: %+v err=%v", s1Bound, err)
	}

	// INVARIANT: subsequent AI suggestion MUST NOT overwrite human-confirmed name!
	s1AfterAI, err := st.SuggestSpeaker(SpeakerSuggestReq{
		SessionID:     sess.ID,
		SpeakerID:     "S1",
		SuggestedName: "Wrong Guess",
		Confidence:    0.99,
	})
	if err != nil {
		t.Fatalf("SuggestSpeaker after human confirm failed: %v", err)
	}
	if s1AfterAI.DisplayName != "Richard (Host)" || !s1AfterAI.Confirmed {
		t.Fatalf("AI overwrote human-confirmed speaker! got %+v", s1AfterAI)
	}

	// ResolveRefs automatically hydrates confirmed speaker DisplayName without mutating segment!
	resolved, err := st.ResolveRefs(ResolveRefsReq{
		SessionID: sess.ID,
		Refs:      []ArtifactRef{{SegmentID: "seg-1"}},
	})
	if err != nil || len(resolved) != 1 || !resolved[0].Valid {
		t.Fatalf("ResolveRefs failed: %+v err=%v", resolved, err)
	}
	if resolved[0].Speaker != "Richard (Host)" {
		t.Fatalf("expected ResolveRefs to hydrate speaker display name 'Richard (Host)', got %q", resolved[0].Speaker)
	}

	// --- 3. Multi-Thread History & Filtered Listing ---
	th1, err := st.OpenThread(ThreadOpenReq{
		Kind:      ThreadKindSession,
		SessionID: sess.ID,
		Title:     "Q&A Thread 1",
		ForceNew:  true,
	})
	if err != nil || th1.ID == "" {
		t.Fatalf("OpenThread ForceNew 1: %+v err=%v", th1, err)
	}
	th2, err := st.OpenThread(ThreadOpenReq{
		Kind:      ThreadKindSession,
		SessionID: sess.ID,
		Title:     "Q&A Thread 2",
		ForceNew:  true,
	})
	if err != nil || th2.ID == th1.ID {
		t.Fatalf("OpenThread ForceNew must create distinct thread IDs: %q vs %q", th1.ID, th2.ID)
	}
	_, _ = st.OpenThread(ThreadOpenReq{ID: "global", Kind: ThreadKindGlobal, Title: "Global"})

	// Appending assistant turn automatically clears thinking status back to idle.
	_, _ = st.SetThreadStatus(ThreadStatusReq{ThreadID: th1.ID, Status: ThreadStatusThinking})
	_, err = st.AppendThreadTurn(ThreadAppendReq{
		ThreadID: th1.ID,
		Role:     "assistant",
		Text:     "Release is locked for Friday.",
	})
	if err != nil {
		t.Fatalf("AppendThreadTurn: %v", err)
	}
	th1After, _ := st.GetThread(th1.ID)
	if th1After.Status != ThreadStatusIdle {
		t.Fatalf("expected assistant append to transition status to idle, got %q", th1After.Status)
	}

	// Filter threads strictly by session_id (excludes global).
	sessThreads := st.ListThreadsFiltered(ThreadListReq{SessionID: sess.ID})
	if len(sessThreads) != 2 {
		t.Fatalf("expected 2 session threads for %s, got %d", sess.ID, len(sessThreads))
	}

	// --- 4. Media Lifecycle ("Delete Audio Only" -> audio_status = pruned) ---
	prunedSess, err := st.SetAudioStatus(AudioStatusReq{
		SessionID:  sess.ID,
		Status:     AudioStatusPruned,
		BytesFreed: 42 * 1024 * 1024,
	})
	if err != nil || prunedSess.AudioStatus != AudioStatusPruned {
		t.Fatalf("SetAudioStatus(pruned) failed: %+v err=%v", prunedSess, err)
	}

	// --- 5. Crash Recovery via WAL: Commit Horizon, Speakers, Multi-Threads, and AudioStatus ALL survive! ---
	_ = fs.Close()
	fs2, err := NewFileStorage(dir)
	if err != nil {
		t.Fatalf("reopen storage: %v", err)
	}
	defer fs2.Close()
	rec, _, err := NewStoreWithStorage(fs2)
	if err != nil {
		t.Fatalf("recover store: %v", err)
	}

	recGet, err := rec.GetSession(sess.ID, false)
	if err != nil {
		t.Fatalf("recovered GetSession: %v", err)
	}
	if recGet.Session.AudioStatus != AudioStatusPruned {
		t.Fatalf("recovered audio_status mismatch: %q", recGet.Session.AudioStatus)
	}
	if len(recGet.Speakers) != 1 || recGet.Speakers["s1"].DisplayName != "Richard (Host)" {
		t.Fatalf("recovered speakers mismatch: %+v", recGet.Speakers)
	}
	// Only finalized/committed segments are flushed to WAL (never thrashing disk on ephemeral ASR drafts).
	if len(recGet.Segments) != 1 || !recGet.Segments[0].Committed || recGet.Segments[0].RevisedText != "We are shipping SGLang Omni on Friday." {
		t.Fatalf("recovered segments mismatch: %+v", recGet.Segments)
	}
	if len(rec.ListThreadsFiltered(ThreadListReq{SessionID: sess.ID})) != 2 {
		t.Fatalf("recovered multi-thread history count mismatch")
	}

	// Verify MCP koto_get_session includes speakers map & revised_text cleanly.
	mcpGet := rec.HandleMcpRPC([]byte(`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"koto_get_session","arguments":{"session_id":"meetup-panel"}}}`))
	mcpJSON, _ := json.Marshal(mcpGet)
	if !strings.Contains(string(mcpJSON), "Richard (Host)") || !strings.Contains(string(mcpJSON), "We are shipping SGLang Omni on Friday.") {
		t.Fatalf("MCP koto_get_session missing speaker roster or revised_text: %s", string(mcpJSON))
	}
}

func TestEvalE10_WALSchemaVersionAndInterruptTruncation(t *testing.T) {
	// 1. WAL schema versioning: v=1 stamped on write, legacy missing-v accepted, unknown future v skipped safely.
	dir := t.TempDir()
	fs, err := NewFileStorage(dir)
	if err != nil {
		t.Fatalf("NewFileStorage: %v", err)
	}
	st, _, err := NewStoreWithStorage(fs)
	if err != nil {
		t.Fatalf("NewStoreWithStorage: %v", err)
	}
	s, _ := st.CreateSession(SessionCreateReq{ID: "call-trunc", ControlMode: ControlModeAgentAuto})
	act, err := st.ProposeAction(ProposeActionReq{
		SessionID: s.ID, Kind: "speak",
		Payload: map[string]any{"text": "Hello, I would like to book a table for two at 7pm tonight."},
	})
	if err != nil || act.Status != "approved" {
		t.Fatalf("ProposeAction: %+v err=%v", act, err)
	}

	// 2. L3 Interrupt truncation: human barges in after 900ms ("Hello, I would like to").
	ev, err := st.Interrupt(InterruptReq{
		SessionID:  s.ID,
		Reason:     "human_barge_in",
		ActionID:   act.ID,
		SpokenMs:   900,
		SpokenText: "Hello, I would like to",
	})
	if err != nil {
		t.Fatalf("Interrupt: %v", err)
	}
	if ev.Payload["action_id"] != act.ID || ev.Payload["spoken_text"] != "Hello, I would like to" {
		t.Fatalf("expected truncation metadata on action.interrupt event, got %+v", ev.Payload)
	}
	got, _ := st.GetSession(s.ID, true)
	if len(got.Actions) != 1 || got.Actions[0].Status != "interrupted" || got.Actions[0].SpokenMs != 900 || got.Actions[0].SpokenText != "Hello, I would like to" {
		t.Fatalf("expected interrupted action with spoken truncation, got %+v", got.Actions)
	}
	_ = fs.Close()

	// Inspect raw WAL file: must stamp "v":1, and appending a future "v":99 record must be skipped cleanly.
	walPath := filepath.Join(dir, "kotocore.wal.jsonl")
	rawBytes, err := os.ReadFile(walPath)
	if err != nil {
		t.Fatalf("read wal: %v", err)
	}
	if !strings.Contains(string(rawBytes), `"v":1`) {
		t.Fatalf("expected WAL records to stamp \"v\":1, got:\n%s", string(rawBytes))
	}
	f, err := os.OpenFile(walPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("append future record: %v", err)
	}
	_, _ = f.WriteString(`{"v":99,"op":"future.op","payload":{}}` + "\n")
	_ = f.Close()

	fs2, err := NewFileStorage(dir)
	if err != nil {
		t.Fatalf("reopen wal: %v", err)
	}
	defer fs2.Close()
	rec, stats, err := NewStoreWithStorage(fs2)
	if err != nil {
		t.Fatalf("recover wal with future v=99: %v", err)
	}
	if stats.UnsupportedVersionSkipped != 1 {
		t.Fatalf("expected 1 unsupported future-version record skipped, got %+v", stats)
	}
	recGot, err := rec.GetSession(s.ID, true)
	if err != nil || len(recGot.Actions) != 1 || recGot.Actions[0].Status != "interrupted" || recGot.Actions[0].SpokenMs != 900 {
		t.Fatalf("recovered interrupted action mismatch: %+v err=%v", recGot.Actions, err)
	}
}
