package kotocore

import (
	"fmt"
	"strconv"
	"strings"
)

// NormalizeSpeakerID canonicalizes cross-provider diarization labels ("S01",
// "SPEAKER_00", "speaker_2", "1", "A", "me") into "s1", "s2", ... or "me",
// matching Apple's KotoSessionKit.KotoSpeakerNormalizer 1:1.
func NormalizeSpeakerID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if lower == "me" {
		return "me"
	}
	if strings.HasPrefix(trimmed, "SPEAKER_") {
		if n, err := strconv.Atoi(trimmed[len("SPEAKER_"):]); err == nil && n >= 0 {
			return fmt.Sprintf("s%d", n+1)
		}
	}
	for _, prefix := range []string{"speaker_", "speaker-", "speaker "} {
		if strings.HasPrefix(lower, prefix) {
			if n, err := strconv.Atoi(lower[len(prefix):]); err == nil && n >= 0 {
				if n == 0 {
					n = 1
				}
				return fmt.Sprintf("s%d", n)
			}
		}
	}
	if strings.HasPrefix(lower, "s") && len(lower) > 1 {
		if n, err := strconv.Atoi(lower[1:]); err == nil && n >= 0 {
			if n == 0 {
				n = 1
			}
			return fmt.Sprintf("s%d", n)
		}
	}
	if n, err := strconv.Atoi(lower); err == nil && n >= 0 {
		if n == 0 {
			n = 1
		}
		return fmt.Sprintf("s%d", n)
	}
	if len(trimmed) == 1 {
		u := strings.ToUpper(trimmed)[0]
		if u >= 'A' && u <= 'Z' {
			return fmt.Sprintf("s%d", int(u-'A'+1))
		}
	}
	return lower
}

type SpeakerSuggestReq struct {
	SessionID     string       `json:"session_id"`
	SpeakerID     string       `json:"speaker_id"`
	SuggestedName string       `json:"suggested_name"`
	Confidence    float64      `json:"confidence,omitempty"`
	EvidenceRef   *ArtifactRef `json:"evidence_ref,omitempty"`
}

type SpeakerBindReq struct {
	SessionID   string `json:"session_id"`
	SpeakerID   string `json:"speaker_id"`
	DisplayName string `json:"display_name"`
	Confirmed   bool   `json:"confirmed"`
	Remember    bool   `json:"remember,omitempty"`
}

type AudioStatusReq struct {
	SessionID  string `json:"session_id"`
	Status     string `json:"status"` // recording | retained | pruned | none
	BytesFreed int64  `json:"bytes_freed,omitempty"`
}

func normalizeAudioStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case AudioStatusRecording:
		return AudioStatusRecording
	case AudioStatusRetained:
		return AudioStatusRetained
	case AudioStatusPruned:
		return AudioStatusPruned
	case AudioStatusNone:
		return AudioStatusNone
	default:
		return ""
	}
}

func resolveSpeakerNameLocked(ss *sessionState, speakerID string) string {
	norm := NormalizeSpeakerID(speakerID)
	if ss == nil || norm == "" || len(ss.speakers) == 0 {
		return speakerID
	}
	if b, ok := ss.speakers[norm]; ok && b.Confirmed && b.DisplayName != "" {
		return b.DisplayName
	}
	if b, ok := ss.speakers[speakerID]; ok && b.Confirmed && b.DisplayName != "" {
		return b.DisplayName
	}
	return speakerID
}

// SuggestSpeaker records an AI-inferred speaker identity suggestion with optional
// confidence and evidence ref. Invariant: NEVER overwrites a human-confirmed name.
func (st *Store) SuggestSpeaker(req SpeakerSuggestReq) (SpeakerBinding, error) {
	st.mu.Lock()
	ss, ok := st.sessions[req.SessionID]
	if !ok {
		st.mu.Unlock()
		return SpeakerBinding{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	spkID := NormalizeSpeakerID(req.SpeakerID)
	sugName := strings.TrimSpace(req.SuggestedName)
	if spkID == "" || sugName == "" {
		st.mu.Unlock()
		return SpeakerBinding{}, fmt.Errorf("speaker_id and suggested_name are required")
	}
	if ss.speakers == nil {
		ss.speakers = make(map[string]SpeakerBinding)
	}
	now := st.nowMs()
	existing := ss.speakers[spkID]
	if existing.Confirmed {
		// Human-confirmed identity is authoritative; do not overwrite.
		st.mu.Unlock()
		return existing, nil
	}
	b := SpeakerBinding{
		SpeakerID:     spkID,
		DisplayName:   existing.DisplayName,
		SuggestedName: sugName,
		Confidence:    req.Confidence,
		Confirmed:     false,
		UpdatedAtMs:   now,
	}
	if req.EvidenceRef != nil {
		refCopy := *req.EvidenceRef
		b.EvidenceRef = &refCopy
	}
	ss.speakers[spkID] = b
	ev := ss.events.push(ss.session.ID, "speaker.suggested", now, map[string]any{
		"speaker_id":     spkID,
		"suggested_name": sugName,
		"confidence":     req.Confidence,
	})
	st.mu.Unlock()

	st.persistOp("speaker.suggest", req)
	st.broadcastEvent(ev)
	return b, nil
}

// BindSpeaker records an authoritative human speaker binding (confirmation or manual
// rename). Hydrates all ResolveRefs and session/MCP reads in O(1) without mutating segments.
func (st *Store) BindSpeaker(req SpeakerBindReq) (SpeakerBinding, error) {
	st.mu.Lock()
	ss, ok := st.sessions[req.SessionID]
	if !ok {
		st.mu.Unlock()
		return SpeakerBinding{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	spkID := NormalizeSpeakerID(req.SpeakerID)
	name := strings.TrimSpace(req.DisplayName)
	if spkID == "" || name == "" {
		st.mu.Unlock()
		return SpeakerBinding{}, fmt.Errorf("speaker_id and display_name are required")
	}
	if ss.speakers == nil {
		ss.speakers = make(map[string]SpeakerBinding)
	}
	now := st.nowMs()
	prev := ss.speakers[spkID]
	b := SpeakerBinding{
		SpeakerID:     spkID,
		DisplayName:   name,
		SuggestedName: prev.SuggestedName,
		Confidence:    prev.Confidence,
		Confirmed:     req.Confirmed,
		Remember:      req.Remember,
		EvidenceRef:   prev.EvidenceRef,
		UpdatedAtMs:   now,
	}
	ss.speakers[spkID] = b
	ev := ss.events.push(ss.session.ID, "speaker.bound", now, map[string]any{
		"speaker_id":   spkID,
		"display_name": name,
		"confirmed":    b.Confirmed,
		"remember":     b.Remember,
	})
	st.mu.Unlock()

	st.persistOp("speaker.bind", req)
	st.broadcastEvent(ev)
	return b, nil
}

// ListSpeakers returns the current speaker roster map for a session.
func (st *Store) ListSpeakers(sessionID string) (map[string]SpeakerBinding, error) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	ss, ok := st.sessions[sessionID]
	if !ok {
		return nil, fmt.Errorf("session %q not found", sessionID)
	}
	out := make(map[string]SpeakerBinding, len(ss.speakers))
	for k, v := range ss.speakers {
		out[k] = v
	}
	return out, nil
}

// SetAudioStatus updates the media lifecycle status of a session (e.g., "pruned"
// after Delete Audio Only) while keeping all transcripts, speakers, artifacts,
// and threads 100% intact.
func (st *Store) SetAudioStatus(req AudioStatusReq) (Session, error) {
	st.mu.Lock()
	ss, ok := st.sessions[req.SessionID]
	if !ok {
		st.mu.Unlock()
		return Session{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	status := normalizeAudioStatus(req.Status)
	if status == "" {
		st.mu.Unlock()
		return Session{}, fmt.Errorf("invalid audio_status %q", req.Status)
	}
	ss.session.AudioStatus = status
	if req.BytesFreed > 0 {
		ss.session.AudioBytesFreed += req.BytesFreed
	}
	out := ss.session
	ev := ss.events.push(ss.session.ID, "session.audio_status", st.nowMs(), map[string]any{
		"audio_status":      status,
		"audio_bytes_freed": ss.session.AudioBytesFreed,
	})
	st.mu.Unlock()

	st.persistOp("session.audio_status", req)
	st.broadcastEvent(ev)
	return out, nil
}
