# Changelog

## v0.7.0

- **Made `KotoSessionKit` MCP strictly vendor-neutral and JSON-Schema-driven (`KotoMCPKit.swift`)**:
  - Removed `KotoMCPConnectorKind` and all vendor-specific destination URL parsers and argument mappers so KotoCore carries zero product/vendor coupling; host apps own vendor presets and nested schemas
  - Changed `KotoMCPServerConfig.kind` to an opaque `String` (default `"custom"`) preserving JSON wire compatibility with existing saved configs
  - Added generic `KotoMCPDestination.generic(input:kind:)`, `KotoMCPPayload.takeaways` (with Markdown bullet rendering) and `effectiveTitle()`, and strict `KotoMCPMappingError.invalidArguments` errors when a required non-body tool parameter is missing
  - Added defensive `decodeIfPresent` decoders and optional `targetID`/`toolName` fields to `KotoMCPSentReceipt`, plus `KotoMeetingSummary.upsertReceipt(_:)` keyed by `(connectorID, targetID, toolName)`
- **Hardened `KotoLiveActivityKit` lifecycle and ActivityKit payload budgets (`KotoLiveActivityKit.swift`)**:
  - Isolated `KotoLiveActivityController` to `@MainActor` with serialized async task chaining so rapid updates and endings never reorder
  - Verified `activityState == .active` before adopting or updating existing Live Activities and ended prior active instances on `start(...)`
  - Added UTF-8-safe `KotoLiveState.clampedToBudget(...)` to stay safely within Apple's 4 KB ActivityKit ceiling
- **Fixed `KotoSessionKit` speaker confirmation, summary versioning, and continuity (`KotoMeetingTimeline.swift`, `KotoSessionKit.swift`)**:
  - Added defensive decoders to `KotoSpeakerBinding` and `KotoSessionNote`, fixed `confirmed || true` in speaker binding, and preserved legacy unversioned summary text as v1 in `recordVersion(...)`
  - Wired `pauseSession`/`resumeSession`, `.paused` transition on `handleInterruptionEnded(shouldResume: false)`, and stream cleanup in `KotoSessionContinuity.deinit`
- **Hardened Go MCP runtime, OAuth security, speaker normalization, and WAL durability (`pkg/kotocore`)**:
  - Pooled official MCP client sessions by `(endpoint, headers)` with idle TTL and single retry on expired sessions; fixed UTF-8 rune-safe HTTP error clipping
  - Accepted JSON-RPC notifications (`id == nil`, `notifications/*`) per spec with HTTP `202` / stdio no-op instead of `-32601`
  - Rejected missing OAuth `state` on URL/query callbacks when `expectedState` is set, preserved prior `refreshToken` when omitted in refresh responses, and set `ReadHeaderTimeout: 10s` on the loopback callback server
  - Normalized speaker IDs across write/lookup paths, removed `confirmed || true`, hydrated `RevisedText` and confirmed speaker names in `ResolveRefs` and `QuerySessions`, froze committed segment timestamps, enforced `LivePresence` capability checks in `dispatch.go`, and added `File.Sync()` in `FileStorage.Append`

## v0.6.2

- **Added orthogonal session note, summary versioning, and multi-signal auto-summary primitives to `KotoSessionKit` (`KotoMeetingTimeline.swift`)**:
  - Added `KotoSessionNote` (timestamped live bookmarks & quick notes) and `KotoSummaryVersion` (immutable summary snapshots with `templateID`, `modelLabel`, and steering `instruction`)
  - Extended `KotoMeetingSummary` backward-compatibly with `takeaways`, `notes`, `versions`, `activeVersionID`, `recordVersion(...)`, and `selectVersion(id:)` for non-destructive summary iteration and rollback
  - Added `KotoAdaptiveTimeline.shouldAutoSummarize(durationSeconds:segments:transcript:noteCount:policy:)` and `textUnitCount(_:)` to separate real conversations from brief background-noise bleed
  - Fixed `KotoSpeakerNormalizer.rank("me")` to return `0` (distinct from `"s1"` rank `1`) for clear monochrome visual separation between the local user and remote speakers

## v0.6.1

- **Hardened Swift JSON serialization against Objective-C exceptions**:
  - Added `KotoCoreError.invalidRequest` and `KotoCoreClient.encodeRequestJSON(_:)` with `JSONSerialization.isValidJSONObject` validation inside `KotoCoreClient.invoke(_:request:)`, so invalid request values (`Date`, `URL`, `NaN`) throw a catchable Swift error instead of an uncatchable `NSInvalidArgumentException`
  - Added `KotoMCPMappingError.invalidArguments`, `KotoMCPArgumentMapper.encodeArgumentsJSON(_:)`, and `KotoMCPArgumentMapper.buildArgumentsJSON(kind:tool:payload:destination:)` in `KotoSessionKit` so MCP callers serialize tool arguments safely without duplicating JSON validity guards

## v0.6.0

- **Adopted official Model Context Protocol Go SDK (`github.com/modelcontextprotocol/go-sdk v1.9.1`)** in `pkg/kotocore` (`mcp_client.go`, `mcp_oauth.go`):
  - Replaced hand-rolled Streamable-HTTP JSON-RPC/SSE client with `mcp.StreamableClientTransport` (`DisableStandaloneSSE: true`, automatic `tools/list` pagination, `CallTool`, bounded mobile response limits, structured `McpHTTPError` preservation)
  - Backed OAuth 2.1 discovery & dynamic registration with official `oauthex.ParseWWWAuthenticate`, `oauthex.GetProtectedResourceMetadata`, `auth.GetAuthServerMetadata` (RFC 8414 Section 3.1 path insertion), `oauthex.RegisterClient`, and `golang.org/x/oauth2` PKCE
  - Stripped native dylib measured at **7.71 MiB** (< 8 MiB budget)
- **Removed product-specific MCP gallery/catalog from `KotoSessionKit` (`KotoMCPKit.swift`)**:
  - Removed `KotoMCPBuiltInCatalog`, `KotoMCPBuiltInPreset`, `KotoMCPCategory`, `KotoMCPUseCase`, `KotoMCPCatalogFilter`, `KotoMCPDirectorySearch`, `KotoMCPRegistryEntry`, and `KotoMCPRegistryParser` (1,456 → 490 lines); host apps own their own connector curation
  - Kept pure MCP protocol primitives (`KotoMCPServerConfig`, `KotoMCPTool`, `KotoMCPTool.recommendedWriteTool(from:preferredTools:)`, `KotoMCPArgumentMapper`, `KotoMCPDestinationParser`, `KotoMCPSentReceipt`)
- **Upgraded `KotoLiveActivityKit` (`KotoLiveActivityKit.swift`, zero-Go)**:
  - Upgraded `LiveActivityThrottle` & `KotoLiveActivityController` to leading + trailing-edge coalescing (default 1.5s, optional per-call `intervalOverride`) so rapid captions never drop the final spoken sentence
  - Added `endAllExisting(finalState:)` for startup orphan cleanup and `dismissAfter` support on `end(finalState:dismissAfter:)`

## v0.5.0

- Added orthogonal, host-configurable MCP directory filtering to `KotoSessionKit` (`apple/Sources/KotoSessionKit/KotoMCPKit.swift`):
  - Added `KotoMCPUseCase` semantic workflow tags (`notesAndDocs`, `tasksAndIssues`, `teamMessaging`, `automation`, `crmAndSupport`, `developerTools`, `businessAndPayments`) across all 21 built-in presets
  - Added `KotoMCPCatalogFilter` (`allowedUseCases`, `allowedIDs`, `excludedIDs`, `allowRegistrySearch`, `allowCustomURL`, domain/keyword guards, and automatic suppression of excluded preset endpoints in Registry results)
  - Added `KotoMCPDirectorySearch.filter(presets:filter:query:category:)`, `availableCategories(in:filter:)`, `filter(registryEntries:filter:existingEndpoints:)`, and filter-aware `KotoMCPRegistryParser` overloads
  - Added preset-ID-aware `KotoMCPBuiltInCatalog.recommendedWriteTool(forPresetID:kind:tools:hasDestination:)` so curated directory presets using `kind == .custom` honor their `preferredTools`

## v0.4.0

- Expanded `KotoSessionKit` MCP connector directory (`apple/Sources/KotoSessionKit/KotoMCPKit.swift`):
  - Added `KotoMCPCategory` (`all`, `docs`, `tasks`, `collaboration`, `dev`), `websiteDomain`, `iconURL`, `summary`, `keywords`, and `faviconURL` metadata on `KotoMCPBuiltInPreset` and `KotoMCPServerConfig` (100% backward-compatible Codable decoding)
  - Expanded `KotoMCPBuiltInCatalog.presets` to 21 verified remote MCP connectors across Docs, Tasks, Collaboration, and Dev workflows (Notion, Feishu, Lark, Confluence, Box, Canva, Linear, Jira, Asana, HubSpot, Intercom, Slack, Zapier, GitHub, Figma, Sentry, Cloudflare, Supabase, Vercel, PostHog, Stripe)
  - Added `KotoMCPRegistryEntry` and `KotoMCPRegistryParser` for searching and parsing live remote Streamable-HTTP / SSE servers (with icons and website domains) from the Official MCP Registry (`registry.modelcontextprotocol.io/v0.1/servers`)
  - Added `KotoMCPDirectorySearch` (`filter`, `isRemoteURL`, `extractDomain`, `faviconURL`)

## v0.3.0

- Added universal remote MCP OAuth 2.1 + Streamable-HTTP/SSE primitives to Go `pkg/kotocore` (`mcp_client.go`, `mcp_oauth.go`):
  - Full Streamable-HTTP handshake (`initialize` → `notifications/initialized`, `MCP-Protocol-Version: 2025-03-26`, `Mcp-Session-Id`, JSON & SSE parsing, typed `McpHTTPError`, `ValidateMcpEndpointURL`)
  - `ListRemoteMcpTools` and `CallRemoteMcpTool` helpers with tool annotation parsing (`readOnlyHint`, `destructiveHint`)
  - RFC 9728 Protected Resource Metadata discovery → RFC 8414 Section 3.1 path-insertion Authorization Server Metadata discovery → RFC 7591 Dynamic Client Registration (DCR) → RFC 8252 ephemeral localhost loopback callback + PKCE S256 (`DiscoverMcpOAuth`, `RegisterMcpOAuthClient`, `GeneratePKCE`, `BuildMcpAuthorizeURL`, `ExchangeMcpOAuthCode`, `RefreshMcpOAuthToken`, `ParseOAuthCallbackInput`, `StartMcpLoopbackServer`)
- Added pure-Swift, zero-Go MCP connector primitives to `KotoSessionKit` (`apple/Sources/KotoSessionKit/KotoMCPKit.swift`):
  - `KotoMCPBuiltInCatalog` (Notion, Feishu, Lark, Linear) + `KotoMCPServerConfig`, `KotoMCPTool`, human-friendly `friendlyActionKey`, and `recommendedWriteTool`
  - `KotoMCPDestination` URL/token parser (Notion UUIDs, Feishu/Lark `fldcn`/`wikcn` tokens, Linear teams)
  - Provider-aware + JSON-Schema-aware `KotoMCPArgumentMapper` (Notion `pages[]` + `creation_mode: "draft"`, Feishu/Lark dynamic schema `create-doc`, Linear `save_issue`/`save_document`, generic flat-schema Custom MCP, target-aware Markdown stripping)
  - `KotoMCPSentReceipt` with deep-link URL extraction, persisted backward-compatibly in `KotoMeetingSummary.sentReceipts`

## v0.2.0

- Added pure-Swift, zero-Go, zero-UI meeting timeline & speaker primitives to `KotoSessionKit` (`apple/Sources/KotoSessionKit/KotoMeetingTimeline.swift`), wire-aligned with `kotocore/1`:
  - `KotoSpeakerNormalizer` (1:1 parity with Go `kotocore.NormalizeSpeakerID`) unifying cross-provider diarization labels (`S01`, `SPEAKER_00`, `speaker_2`, `1`, `A`, `me`) into canonical `s1`/`s2`/`me`
  - `KotoSpeakerSegment` (`kotocore/1` `Segment` Codable), `KotoSpeakerRoster` (`suggest` vs human-confirmed `bind` invariant mirroring `pkg/kotocore/speaker.go`), and `KotoTimelineFormat`
  - `KotoAdaptiveTimeline` & `KotoAdaptiveTimelinePolicy`: single-entry adaptive meeting rules (hide speaker badges on solo dictation, reveal on ≥2 speakers, disable high-frequency live pre-polish past 60s or ≥2 speakers, auto-summarize past 120s or ≥2 speakers, adjacent turn coalescing, and plain-text transcript export)
  - `KotoMeetingSummary` structured summary + action items + diarized timeline artifact with Markdown export
- Exported Go `kotocore.NormalizeSpeakerID` in `pkg/kotocore/speaker.go` with cross-language parity tests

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
