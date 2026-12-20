package kotocore

const (
	ABIVersion     = "kotocore/1"
	BackendName    = "go"
	PackageVersion = "0.6.0"

	// DefaultEventRingCap bounds per-session event memory to O(1) over multi-hour meetings.
	DefaultEventRingCap  = 512
	DefaultQueryLimit    = 20
	DefaultMaxQueryBytes = 16384
)

// Lifecycle states compatible with desktop/mobile continuous meeting capture (e.g. Voxt 2.x).
const (
	StateIdle        = "idle"
	StateStarting    = "starting"
	StateActive      = "active"
	StatePaused      = "paused"
	StateFinishing   = "finishing"
	StateDone        = "done"
	StateFailed      = "failed"
	StateInterrupted = "interrupted"
)

// Control modes for BYOA (Bring Your Own Agent) policy enforcement.
const (
	ControlModePassive         = "passive"
	ControlModeAgentAuto       = "agent_auto"
	ControlModeHumanTranslated = "human_translated"
	ControlModeHumanDirect     = "human_direct"
)

// Media retention status for a session ("Delete Audio Only" -> AudioStatusPruned
// frees disk space while keeping transcripts, speakers, artifacts, and threads intact).
const (
	AudioStatusRecording = "recording"
	AudioStatusRetained  = "retained"
	AudioStatusPruned    = "pruned"
	AudioStatusNone      = "none"
)

// Session is an open, format-agnostic voice/meeting session primitive.
type Session struct {
	ID              string         `json:"id"`
	Title           string         `json:"title,omitempty"`
	State           string         `json:"state"`
	Stage           string         `json:"stage,omitempty"`
	Progress        float64        `json:"progress,omitempty"`
	Problem         string         `json:"problem,omitempty"`
	StartedAtMs     int64          `json:"started_at_ms"`
	EndedAtMs       int64          `json:"ended_at_ms,omitempty"`
	Tags            []string       `json:"tags,omitempty"`
	Metadata        map[string]any `json:"metadata,omitempty"`
	ControlMode     string         `json:"control_mode"`
	AudioStatus     string         `json:"audio_status,omitempty"`
	AudioBytesFreed int64          `json:"audio_bytes_freed,omitempty"`
}

// SpeakerBinding decouples opaque diarization IDs ("S1", "S2") from human display
// names. AI can suggest a name with evidence, but NEVER silently overwrites a
// human-confirmed binding.
type SpeakerBinding struct {
	SpeakerID     string       `json:"speaker_id"`
	DisplayName   string       `json:"display_name,omitempty"`
	SuggestedName string       `json:"suggested_name,omitempty"`
	Confidence    float64      `json:"confidence,omitempty"`
	Confirmed     bool         `json:"confirmed"`
	Remember      bool         `json:"remember,omitempty"`
	EvidenceRef   *ArtifactRef `json:"evidence_ref,omitempty"`
	UpdatedAtMs   int64        `json:"updated_at_ms,omitempty"`
}

// Segment is one timeline unit in a session. Source is open-ended ("mic", "system", "far", etc.).
// Once Committed is true (past the commit horizon), raw Text is frozen against silent
// destructive rewrites; LLM polish writes RevisedText and Translations with monotonic Revision.
type Segment struct {
	ID           string            `json:"id"`
	Source       string            `json:"source,omitempty"`
	Speaker      string            `json:"speaker,omitempty"`
	StartMs      int64             `json:"start_ms"`
	EndMs        int64             `json:"end_ms"`
	Text         string            `json:"text"`
	RevisedText  string            `json:"revised_text,omitempty"`
	Translations map[string]string `json:"translations,omitempty"`
	Lang         string            `json:"lang,omitempty"`
	Final        bool              `json:"final"`
	Committed    bool              `json:"committed,omitempty"`
	Revision     int               `json:"revision,omitempty"`
	Annotations  map[string]any    `json:"annotations,omitempty"`
}

// Snapshot is the compact, zero-UI live state emitted to drive iOS Live Activities,
// Android floating windows, desktop subtitle overlays, or Meetup web mirrors.
type Snapshot struct {
	SessionID      string            `json:"session_id"`
	Title          string            `json:"title,omitempty"`
	State          string            `json:"state"`
	Stage          string            `json:"stage,omitempty"`
	Progress       float64           `json:"progress,omitempty"`
	ControlMode    string            `json:"control_mode"`
	ElapsedMs      int64             `json:"elapsed_ms"`
	SegmentCnt     int               `json:"segment_count"`
	CommittedCount int               `json:"committed_count"`
	ActiveTail     []Segment         `json:"active_tail,omitempty"`
	LiveBySrc      map[string]string `json:"live_by_source,omitempty"`
	LatestFinal    *Segment          `json:"latest_final,omitempty"`
	Problem        string            `json:"problem,omitempty"`
}

// Scope selects one, many, or all sessions by explicit IDs, tags, time window,
// or arbitrary metadata key-value match. Powers multi-recording AI operations.
type Scope struct {
	SessionIDs  []string          `json:"session_ids,omitempty"`
	Tags        []string          `json:"tags,omitempty"`
	ExcludeTags []string          `json:"exclude_tags,omitempty"`
	Sources     []string          `json:"sources,omitempty"`
	AfterMs     int64             `json:"after_ms,omitempty"`
	BeforeMs    int64             `json:"before_ms,omitempty"`
	MetadataEq  map[string]string `json:"metadata_eq,omitempty"`
}

// ArtifactRef links an artifact claim/span to a concrete Segment and/or audio
// timestamp in any session (multi-session provenance native).
type ArtifactRef struct {
	SessionID string `json:"session_id,omitempty"`
	SegmentID string `json:"segment_id,omitempty"`
	StartMs   *int64 `json:"start_ms,omitempty"`
	EndMs     *int64 `json:"end_ms,omitempty"`
	Label     string `json:"label,omitempty"`
}

// ResolvedRef is the deterministically verified/hydrated version of an ArtifactRef.
type ResolvedRef struct {
	SessionID string `json:"session_id,omitempty"`
	SegmentID string `json:"segment_id,omitempty"`
	Source    string `json:"source,omitempty"`
	Valid     bool   `json:"valid"`
	StartMs   int64  `json:"start_ms"`
	EndMs     int64  `json:"end_ms"`
	Speaker   string `json:"speaker,omitempty"`
	Excerpt   string `json:"excerpt,omitempty"`
	Label     string `json:"label,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// Artifact is a format-agnostic envelope for single-session, multi-session, or
// workspace-wide outputs (summaries, weekly digests, cross-call Q&A, tasks, JSON,
// Notion blocks, etc.) with optional cross-session provenance refs.
type Artifact struct {
	ID          string         `json:"id"`
	SessionID   string         `json:"session_id,omitempty"`
	SessionIDs  []string       `json:"session_ids,omitempty"`
	Kind        string         `json:"kind"`
	Mime        string         `json:"mime"`
	Body        string         `json:"body"`
	Metadata    map[string]any `json:"metadata,omitempty"`
	CreatedAtMs int64          `json:"created_at_ms"`
	Refs        []ArtifactRef  `json:"refs,omitempty"`
}

// Event is an immutable record stored in a session's bounded O(1) ring buffer.
type Event struct {
	Seq       uint64         `json:"seq"`
	SessionID string         `json:"session_id"`
	Type      string         `json:"type"`
	AtMs      int64          `json:"at_ms"`
	Payload   map[string]any `json:"payload,omitempty"`
}

// PrivateNote is an isolated human-to-agent instruction that NEVER leaks to public queries or MCP reads.
type PrivateNote struct {
	ID   string `json:"id"`
	AtMs int64  `json:"at_ms"`
	Text string `json:"text"`
}

// ProposedAction is an agent action gated by KotoCore's policy engine.
type ProposedAction struct {
	ID            string         `json:"id"`
	Kind          string         `json:"kind"`
	Payload       map[string]any `json:"payload,omitempty"`
	NeedsApproval bool           `json:"needs_approval"`
	Status        string         `json:"status"` // "approved" | "pending_approval" | "dismissed" | "interrupted"
	SpokenMs      int64          `json:"spoken_ms,omitempty"`
	SpokenText    string         `json:"spoken_text,omitempty"`
	CreatedAtMs   int64          `json:"created_at_ms"`
}
