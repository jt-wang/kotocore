# KotoCore

**The interaction protocol between Human, Voice App, and AI.**

KotoCore abstracts how a voice or meeting app exposes context, sustains OS presence, and shares or revokes control with any AI agent—while keeping the human in unambiguous charge.

It is **not** an audio/DSP optimization engine (use WebRTC, Soniox, Whisper, or Sherpa for that) and **not** an AI inference or prompt framework (use Claude, OpenAI, LangGraph, or local models for that). Instead, it defines the **triad contract** between those three actors—along with the runtime guarantees that are **necessary and indispensable** for voice apps to stay uninterrupted, safe, and memory-predictable.

## Adopt Only What Your App Needs (L1 / L2 / L3)

You do not need to implement every capability end-to-end. Like LSP, a host app declares its **Capability Profile**, and KotoCore's protocol bus and built-in MCP server dynamically expose and enforce only what you enable:

| Profile | Use Case | What You Adopt | What You Skip |
|---|---|---|---|
| **L1 · Context** (`l1_context`) | Voice recorders, archives, multi-recording AI knowledge bases | `Session`, `Segment`, multi-recording `Scope`, format-agnostic `Artifact` + verified `ArtifactRef`, MCP tools | No live overlays, no real-time actions or control handoff |
| **L2 · Live Presence** (`l2_live`) | Desktop/mobile live meetings, Live Activities, floating windows | L1 + compact `Snapshot`, non-blocking `Event` stream, zero-UI continuity kits | No AI voice output or call takeover |
| **L3 · Co-Agency** (`l3_co_agency`) | Real-time call translation, steerable AI call assistants | L1 + L2 + control handoff (`agent_auto` / `human_direct`), private human steering, `needs_approval` gate, instant `action.interrupt` | Still never dictates ASR/TTS/LLM stack or UI |

## Try It in 30 Seconds

Run all evaluation gates (E1–E10: multi-recording provenance, BYOA safety, MCP server/client, crash-safe WAL, non-blocking pub/sub, capability negotiation, durable threads, commit horizon, 3-hour memory budget, and Swift→Go C-ABI tests):

```bash
./scripts/eval.sh
```

Expose a local meeting store over **MCP** with any capability profile (zero external dependencies):

```bash
go run ./cmd/kotocore-mcp --profile l1 --dir ./sessions             # L1 context-only stdio MCP
go run ./cmd/kotocore-mcp --profile l2 --dir ./sessions --http :8765 # L2 live Streamable-HTTP MCP
```

## Indispensable Protocol Guarantees

These are the performance and safety properties built into the protocol itself—not optional optimizations, because breaking them breaks the Human–App–AI interaction:

- **AI never blocks human speech or recording**: Non-blocking `Subscribe`/`SubscribeAll` with drop counters and O(1) bounded event rings prevent slow agents from stalling live capture.
- **Instant human override**: Takeover, private steering, and interrupt resolve deterministically in sub-millisecond memory state—never waiting on an LLM round-trip.
- **Private steering never leaks**: Human-to-AI private instructions stay isolated from public `session.get`, `session.query`, and MCP reads.
- **OS survival budgets**: Zero raw PCM crosses the C-ABI; Apple `KotoLiveActivityKit` links **zero Go runtime** (<1 MB RAM, safe for iOS's 30 MB Widget Extension ceiling) and coalesces rapid captions without dropping critical state changes; Android `FloatingWindowHost` is theme-free, non-focusable, and lifecycle-safe.
- **Crash-safe & bounded**: Append-only JSONL WAL survives torn trailing writes; cross-session AI queries enforce `max_bytes` limits so mobile hosts cannot OOM.

## Architecture & Integration

| Layer | Path | How You Use It |
|---|---|---|
| **Pure Go Protocol Runtime (0 deps)** | `pkg/kotocore` | Import directly in Go apps (zero CGo): `store.SetCapabilities(kotocore.ProfileL2Live())` + `mux.Handle("/mcp", store.MCPHTTPHandler())` |
| **3-Function C-ABI (Go/Rust swappable)** | `include/kotocore.h`, `core/cabi` | `kotocore_abi_version`, `kotocore_invoke`, `kotocore_free` — callable from Swift, Kotlin, Rust, Python, C, or Flutter |
| **Apple Continuity Kits (SwiftPM)** | `apple/` | `KotoCore` (C-ABI client), `KotoSessionKit` (pure-Swift interruption/route state machine), `KotoLiveActivityKit` (zero-Go Widget-safe Live Activity helpers) |
| **Android Surface Kit (Kotlin)** | `android/kotocore-surface` | 100% public Android APIs: foreground session service, unstyled `FloatingWindowHost`, pure-Kotlin `FloatingWindowGeometry` |
| **Standalone MCP CLI** | `cmd/kotocore-mcp` | Stdio or Streamable-HTTP MCP server backed by optional WAL directory and `--profile l1|l2|l3` |

Build all native binaries (macOS `.dylib`, Android 3-ABI 16 KB page-aligned `.so`, iOS `CKotoCore.xcframework`, and `kotocore-mcp`):

```bash
./scripts/build-go-all.sh
```

## Measured Benchmarks (Apple M4)

| Metric | Budget | Measured (`./scripts/eval.sh`) |
|---|---|---|
| Go third-party dependencies | 0 | **0** (stdlib only) |
| 3-hour meeting sim (5,000 segments + 10,000 events) | < 16 MiB heap | **0.38 MiB** `HeapAlloc` (1.28 MiB `HeapInuse`) |
| `Snapshot` live projection | < 1 µs | **52 ns/op** (1 alloc) |
| `SegmentUpsert` | < 50 µs | **269 ns/op** |
| `ResolveRefs(10)` cross-session provenance | < 50 µs | **306 ns/op** (1 alloc) |
| `QuerySessions(100)` full-text + scope filter | < 250 µs | **1.09 µs/op** |
| Stripped native libraries (macOS / Android 3-ABI) | < 8 MiB | **5.59 MiB** `.dylib` · **6.2–6.7 MiB** `.so` |

## Documentation

- [Protocol Specification (`kotocore/1`)](spec/PROTOCOL.md) — Triad model, L1/L2/L3 profiles, indispensable guarantees, and wire methods
- [Evaluation Goals (E1–E11)](spec/EVAL_GOALS.md) — Eval-first acceptance criteria
- [Changelog](CHANGELOG.md)

## License

MIT
