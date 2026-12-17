package kotocore

import (
	"fmt"
	"strings"
)

// Capabilities declares which slices of the Human <-> Voice App <-> AI protocol
// a host app chooses to implement. Apps do NOT have to adopt every layer:
//
//   - L1 Context (ProfileL1Context): recordings, transcripts, multi-recording scopes,
//     format-agnostic artifacts with provenance, and read/write MCP operability.
//   - L2 Live Presence (ProfileL2Live): adds live Snapshot + non-blocking Event stream
//     for uninterrupted meetings (Live Activity / Floating Window / desktop overlay).
//   - L3 Co-Agency (ProfileL3CoAgency): adds human <-> AI control handoff, private
//     steering, approval gates, and instant interrupt/barge-in.
type Capabilities struct {
	Profile      string `json:"profile"`
	Context      bool   `json:"context"`
	LivePresence bool   `json:"live_presence"`
	CoAgency     bool   `json:"co_agency"`
	ExternalMCP  bool   `json:"external_mcp"`
}

// ProfileL1Context is for voice recorders, archives, and multi-recording AI apps
// that operate on recordings without live surfaces or real-time agent speech/actions.
func ProfileL1Context() Capabilities {
	return Capabilities{
		Profile:      "l1_context",
		Context:      true,
		LivePresence: false,
		CoAgency:     false,
		ExternalMCP:  true,
	}
}

// ProfileL2Live is for live meeting & caption apps (e.g. desktop/mobile meeting
// overlays, Live Activities, floating windows) where AI observes and answers but
// does not take autonomous spoken/call actions.
func ProfileL2Live() Capabilities {
	return Capabilities{
		Profile:      "l2_live",
		Context:      true,
		LivePresence: true,
		CoAgency:     false,
		ExternalMCP:  true,
	}
}

// ProfileL3CoAgency is for full human-AI co-agency apps (e.g. live call translation
// or steerable AI call assistants) with control handoff, private steering, and
// deterministic approval/interrupt gates.
func ProfileL3CoAgency() Capabilities {
	return Capabilities{
		Profile:      "l3_co_agency",
		Context:      true,
		LivePresence: true,
		CoAgency:     true,
		ExternalMCP:  true,
	}
}

// ParseProfile resolves a short CLI/config name ("l1", "l2", "l3", or full profile
// name) into a Capabilities struct.
func ParseProfile(name string) (Capabilities, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "l3", "l3_co_agency", "co_agency", "full":
		return ProfileL3CoAgency(), nil
	case "l2", "l2_live", "live":
		return ProfileL2Live(), nil
	case "l1", "l1_context", "context":
		return ProfileL1Context(), nil
	default:
		return Capabilities{}, fmt.Errorf("unknown profile %q (want l1, l2, or l3)", name)
	}
}

// IndispensableGuarantees returns the non-negotiable runtime properties that
// belong to the Human <-> App <-> AI interaction protocol itself (independent of
// audio DSP or AI model optimization).
func IndispensableGuarantees() []string {
	return []string{
		"non_blocking_event_bus",
		"bounded_event_ring",
		"zero_raw_pcm_across_abi",
		"instant_human_override",
		"private_steering_isolation",
		"byte_bounded_ai_queries",
		"crash_safe_append_wal",
	}
}

// Capabilities returns the currently declared host capabilities.
func (st *Store) Capabilities() Capabilities {
	st.mu.RLock()
	c := st.caps
	st.mu.RUnlock()
	if c.Profile == "" && !c.Context && !c.LivePresence && !c.CoAgency && !c.ExternalMCP {
		return ProfileL3CoAgency()
	}
	return c
}

// SetCapabilities declares which protocol slices this host app exposes.
// MCP tools/list and Invoke immediately reflect and enforce this contract.
func (st *Store) SetCapabilities(c Capabilities) Capabilities {
	if c.Profile == "" {
		switch {
		case c.CoAgency:
			c.Profile = "l3_co_agency"
		case c.LivePresence:
			c.Profile = "l2_live"
		default:
			c.Profile = "l1_context"
		}
	}
	st.mu.Lock()
	st.caps = c
	st.mu.Unlock()
	return c
}

func (st *Store) hasLivePresence() bool {
	return st.Capabilities().LivePresence
}

func (st *Store) hasCoAgency() bool {
	return st.Capabilities().CoAgency
}

func (st *Store) hasExternalMCP() bool {
	return st.Capabilities().ExternalMCP
}

func capabilityError(capability, op string) error {
	return fmt.Errorf("capability_unsupported: host profile does not enable %q required for %s", capability, op)
}
