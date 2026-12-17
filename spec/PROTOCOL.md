# KotoCore Protocol v1 (`kotocore/1`)

**The interaction protocol between Human, Voice App, and AI.**

KotoCore defines a clean, minimal contract governing how a **Voice App** exposes audio context, maintains OS presence, and shares or revokes authority with any **AI Agent**—while keeping the **Human** in unambiguous control.

## Scope & Explicit Non-Goals

KotoCore is **not** an audio/DSP engine and **not** an AI inference or agent framework:

- **Out of scope (owned by your stack):** acoustic capture, echo cancellation, VAD, ASR/STT, TTS synthesis, LLM routing, prompt engineering, and app UI/themes.
- **In scope (owned by KotoCore):** the structured interaction contract between **Human ↔ Voice App ↔ AI**, plus the runtime performance and OS-survival guarantees that are **necessary and indispensable** for that contract to hold in real apps.

## The Triad Model

| Actor | Owns | Protocol Contract |
|---|---|---|
| **Human** | Intent, attention, private steering, approval, override | Always has top priority; private instructions never leak to public transcripts or MCP reads; takeover/interrupt flips authority immediately |
| **Voice App (Host)** | Audio I/O, native OS surfaces, UI/UX, execution | Declares supported `Capabilities` (`L1`/`L2`/`L3`), feeds structured segments/events (never raw PCM), renders its own UI on top of headless kits |
| **AI (BYOA / MCP)** | Analysis, artifacts, Q&A, proposed actions | Observes only what the host's profile permits (single or multi-recording `Scope`), attaches verifiable `ArtifactRef` provenance, and acts only through policy/approval gates |

## Progressive Capability Profiles (Adopt Only What You Need)

Like LSP, apps do **not** need to implement every part of the protocol. Hosts declare their profile via `SetCapabilities` / `runtime.set_capabilities` (or `--profile l1|l2|l3`), and both `Invoke` and MCP `tools/list` dynamically expose and enforce only the enabled slices:

| Profile | Typical Apps | Enabled Slices | Excluded Slices |
|---|---|---|---|
| **`l1_context`** | Voice recorders, meeting archives, multi-recording AI knowledge bases | `Session`, `Segment`, `Scope`, `Artifact` + `ArtifactRef`, MCP read/query/artifact, custom host tools | No live `Snapshot`, no `CoAgency` actions/takeover |
| **`l2_live`** | Desktop/mobile live meeting overlays, captions, Live Activities / floating windows | Everything in `L1` + live `Snapshot`, non-blocking `Event` pub/sub, continuity kits | No autonomous AI actions or control-mode handoff |
| **`l3_co_agency`** | Live call translation, steerable AI call assistants, voice copilots | Everything in `L1` + `L2` + `ControlMode` handoff, private steering, `needs_approval` gate, instant `action.interrupt` | Still never dictates ASR/TTS/LLM vendors or UI |

Calling a disabled capability returns a deterministic `capability_unsupported` error, and MCP `initialize` advertises the active profile under `capabilities.experimental.kotocore`.

## Necessary & Indispensable Protocol Guarantees

These runtime properties are not micro-optimizations—they are hard requirements of the Human–App–AI interaction contract:

1. **Zero Backpressure on Voice & Human Paths (`non_blocking_event_bus`, `bounded_event_ring`)**: A stalled AI subscriber or slow MCP client drops overflow with an atomic counter instead of blocking live recording or human controls; per-session event history is O(1) bounded.
2. **Instant Human Override (`instant_human_override`)**: Human takeover, steering, or interrupt resolves deterministically in protocol memory (sub-millisecond) and emits `action.interrupt` without waiting for any LLM round-trip.
3. **Private Steering Isolation (`private_steering_isolation`)**: Human-to-AI private instructions never appear in public `session.get`, `session.query`, or MCP reads.
4. **OS Survival Budgets (`zero_raw_pcm_across_abi`)**: Raw audio stays on native real-time threads; Apple `KotoLiveActivityKit` links **zero Go runtime** (<1 MB RAM, safe for iOS's 30 MB Widget Extension Jetsam limit) and throttles rapid caption updates without dropping critical state changes; Android `FloatingWindowHost` is unstyled, non-focusable, and lifecycle-safe.
5. **Crash-Safe Long Sessions & Bounded AI Reads (`crash_safe_append_wal`, `byte_bounded_ai_queries`)**: Multi-hour sessions survive crashes via append-only JSONL WAL (tolerating torn trailing writes), and cross-session queries enforce `max_bytes` caps so an Agent cannot OOM a mobile host.

## Core Primitives

- `Session`: `{id, title, state, stage, progress, started_at_ms, ended_at_ms?, tags[], metadata{}, control_mode, audio_status?, audio_bytes_freed?}`
  - `audio_status`: `"recording" | "retained" | "pruned" | "none"` — supports "Delete Audio Only" without breaking transcripts, speaker bindings, citations, or threads.
- `Segment`: `{id, source?, speaker?, start_ms, end_ms, text, revised_text?, translations{}, lang?, final, committed?, revision?, annotations{}}`
  - **Commit Horizon Invariant**: once `committed: true`, raw `text` and timing are frozen against silent destructive churn; LLM polish writes `revised_text` and additive `translations` with monotonic `revision` (preventing live-subtitle flicker/reflow).
- `SpeakerBinding`: `{speaker_id, display_name?, suggested_name?, confidence?, confirmed, remember?, evidence_ref?}`
  - Decouples diarization IDs (`S1`, `S2`) from human names. AI may call `speaker.suggest` with evidence, but **never** silently overwrites a human-confirmed `speaker.bind`. Hydrates `ResolveRefs` & MCP reads in O(1) without mutating segments.
- `Thread`: `{id, kind: "global" | "session" | "scope", title?, session_id?, scope?, status: "idle" | "thinking", draft_input?, turns[], created_at_ms, updated_at_ms}`
  - **Ephemeral UI vs. Durable Conversation**: UI sheets/popovers are transient; `Thread`s are WAL-persisted, isolated per session or global, retain unsent drafts & scopes across dismiss, and accept background assistant completions while closed.
- `Snapshot`: `{session_id, state, stage, progress, control_mode, elapsed_ms, segment_count, committed_count, active_tail[], live_by_source{}, latest_final?}`
- `Scope`: `{session_ids[], tags[], exclude_tags[], sources[], after_ms?, before_ms?, metadata_eq{}}`
- `Artifact`: `{id, session_id?, session_ids[], scope?, kind, mime, body, created_at_ms, refs: [{session_id?, segment_id?, start_ms?, end_ms?, label?}]}`
- `Event`: `{seq, session_id, type, at_ms, payload{}}` (bounded per-session ring buffer)

## Methods (`kotocore_invoke(method, req_json)`)

- **Runtime & Capabilities**: `runtime.stats`, `runtime.capabilities`, `runtime.set_capabilities`, `runtime.reset`
- **L1 Context, Multi-Recording, Threads & Speakers**:
  - Sessions & Media: `session.create`, `session.state`, `session.audio_status`, `session.get`, `session.list`, `session.end`, `session.query`, `scope.resolve`, `tags.normalize`
  - Segments & Revisions: `segment.upsert` (enforcing Commit Horizon when `committed: true`)
  - Speaker Roster: `speaker.suggest` (AI proposal), `speaker.bind` (human confirmation/rename), `speaker.list`
  - Durable Threads: `thread.open` (idempotent or `force_new`), `thread.get`, `thread.list` (filterable by `session_id`/`kind`), `thread.append`, `thread.set_draft`, `thread.set_status`, `thread.clear`
  - Artifacts & Provenance: `artifact.put`, `artifact.list`, `artifact.resolve_refs`
- **L2 Live Presence**: `session.snapshot` (with `committed_count` + `active_tail`), `event.emit`, `event.poll` (plus in-process `Subscribe` / `SubscribeAll`)
- **L3 Co-Agency Policy**: `policy.set_control_mode`, `policy.steer`, `policy.propose_action`, `policy.decide_action`, `policy.interrupt`
- **MCP Operability**: `mcp.handle_rpc` (embedded JSON-RPC 2.0 MCP Server), `mcp.call_remote` (Streamable-HTTP/SSE MCP Client)
