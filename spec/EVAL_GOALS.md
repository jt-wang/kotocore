# KotoCore Evaluation Goals (Eval-Driven Development)

Every change to `KotoCore` MUST pass these measurable, machine-checked eval gates via `./scripts/eval.sh`.
New capabilities are added strictly **Eval-First (Red -> Green)**.

| Gate | Requirement | Measurable Target |
| :--- | :--- | :--- |
| **E1: Protocol & Provenance Parity** | All `spec/eval_vectors.json` cases pass identically, including multi-track `Source`, `Snapshot`, multi-recording `Scope`, cross-session `Artifact`/`Refs`, and host `RegisterTool` extensibility | 100% pass (0 mismatches) |
| **E2: BYOA Safety & Privacy Gates** | Human takeover interrupts; private steering never leaks to public queries/MCP; `needs_approval` never auto-approves | 0 policy violations |
| **E3: MCP Interoperability** | Built-in MCP Server (JSON-RPC 2.0) + Streamable-HTTP/SSE MCP Client pass real loopback tests | 100% pass (JSON + SSE + session header + cap) |
| **E4: Indispensable Performance & Memory Budgets** | Zero external Go deps; bounded O(1) event ring; 3-hour meeting sim (5,000 segments / 10,000 events) | `upsert` < 50 us/op; `resolve_refs` < 50 us/op; `query` < 250 us/op; 3h sim heap < 16 MiB; `GOMEMLIMIT` = 24 MiB; stripped dylib < 8 MiB |
| **E5: Native Surface & Hygiene** | `KotoLiveActivityKit` has 0 Go dependency (Widget <30 MB safe); Android surface has 0 private/hidden APIs; 0 theme/UI code; public export hygiene clean | `swift test` PASS; hygiene scan 0 hits |
| **E6: Pluggable Persistence & Crash Recovery** | Host can plug custom `Storage` (SQLite/encrypted/cloud) or built-in zero-dep JSONL WAL; recovers 100% across restart & survives partial/corrupt trailing WAL lines | 100% state recovery; 0 crashes on torn write |
| **E7: Reactive Event Bus & Embeddable MCP Transports** | Non-blocking `Subscribe`/`SubscribeAll` with slow-consumer drop counter (never blocks recording); 1-line `MCPHTTPHandler()` & `ServeMCPStdio()` interoperate end-to-end with `CallRemoteMcp` | 0 deadlocks on 200+ burst; HTTP & Stdio MCP 100% pass |
| **E8: Capability Negotiation & Indispensable Invariants** | Hosts declare progressive profiles (`l1_context`, `l2_live`, `l3_co_agency`); MCP `initialize` & `tools/list` dynamically filter tools; disabled ops fail with `capability_unsupported`; human takeover stays sub-10ms under stalled subscribers | 100% profile enforcement; 0 backpressure on human takeover |
| **E9: Durable Global & Per-Session Threads** | Ephemeral UI sheets never lose AI chats; global and per-session `Thread`s preserve turns, citations, scopes, unsent drafts, and in-flight background completions across dismiss & WAL crash recovery; exposed on L1+ MCP | 100% thread isolation & WAL recovery |
| **E10: Commit Horizon, Speaker Roster & Media Lifecycle** | Committed segments freeze raw `text` against silent churn while merging `revised_text`/`translations` monotonically; `Snapshot` splits `committed_count` + `active_tail`; AI `speaker.suggest` never overwrites human-confirmed `speaker.bind`; `audio_status="pruned"` preserves transcripts/refs/threads | 0 silent rewrites; 0 AI speaker overwrites; 100% WAL survival |
| **E11: Cross-Platform Native Artifacts** | `build-go-all.sh` produces verified macOS `.dylib`, Android 3-ABI `.so` (16KB aligned), iOS `CKotoCore.xcframework`, and `kotocore-mcp` CLI | All 3 C-ABI symbols verified; all targets build cleanly |
