# Changelog

## v0.1.0

- Initial public release of KotoCore (`kotocore/1`) — the Human ↔ Voice App ↔ AI interaction protocol:
  - Progressive Capability Profiles (`l1_context`, `l2_live`, `l3_co_agency`) with dynamic MCP tool filtering, `runtime.capabilities` / `runtime.set_capabilities`, and deterministic `capability_unsupported` enforcement
  - Zero-dependency Go protocol runtime (`pkg/kotocore`) and 3-function C-ABI (`include/kotocore.h`)
  - Format-agnostic `Session`, multi-track `Segment`, `Snapshot`, multi-recording `Scope`, and cross-session `Artifact` + `ArtifactRef` provenance verification
  - Durable global & per-session `Thread`s with citations, scopes, unsent drafts, and crash-safe recovery (E9)
  - Commit Horizon, Speaker Roster (`speaker.suggest` vs human-confirmed `speaker.bind`), and Media Lifecycle (`audio_status="pruned"`) with versioned WAL (`v=1`) (E10)
  - Indispensable protocol guarantees: non-blocking reactive event bus (`Subscribe` / `SubscribeAll` with drop counters), O(1) bounded event rings, sub-millisecond human takeover/interrupt, private steering isolation, byte-bounded AI queries, and crash-safe append-only JSONL WAL (`FileStorage`)
  - Built-in JSON-RPC 2.0 MCP Server (`HandleMcpRPC`, `MCPHTTPHandler`, `ServeMCPStdio`, custom `RegisterTool`), Streamable-HTTP/SSE MCP Client (`CallRemoteMcp`), and `kotocore-mcp` CLI (`--profile l1|l2|l3`)
  - Headless, zero-UI native continuity kits: root SwiftPM package (`KotoCore`, `KotoSessionKit`, zero-Go `KotoLiveActivityKit` with native timer `startedAt`, `"ready"` standby state, and Live Activity adoption) and Android Kotlin (`android/kotocore-surface`)
  - Eval-driven test & benchmark suite (`scripts/eval.sh`, E1–E10) and cross-platform native build script (`scripts/build-go-all.sh`, E11)
