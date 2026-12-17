package kotocore

import (
	"fmt"
	"strings"
)

func normalizeControlMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ControlModeAgentAuto:
		return ControlModeAgentAuto
	case ControlModeHumanTranslated:
		return ControlModeHumanTranslated
	case ControlModeHumanDirect:
		return ControlModeHumanDirect
	default:
		return ControlModePassive
	}
}

type SetControlModeReq struct {
	SessionID string `json:"session_id"`
	Mode      string `json:"mode"`
}

type SetControlModeResp struct {
	ControlMode string `json:"control_mode"`
	Interrupted bool   `json:"interrupted"`
}

// SetControlMode switches human vs. BYOA agent control. Taking over from
// agent_auto deterministically emits an action.interrupt event (human priority).
func (st *Store) SetControlMode(req SetControlModeReq) (SetControlModeResp, error) {
	st.mu.Lock()
	ss, ok := st.sessions[req.SessionID]
	if !ok {
		st.mu.Unlock()
		return SetControlModeResp{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	next := normalizeControlMode(req.Mode)
	prev := ss.session.ControlMode
	interrupted := prev == ControlModeAgentAuto && next != ControlModeAgentAuto
	ss.session.ControlMode = next
	var emitted []Event
	if interrupted {
		emitted = append(emitted, ss.events.push(ss.session.ID, "action.interrupt", st.nowMs(), map[string]any{
			"reason": "human_takeover",
		}))
	}
	if prev != next {
		emitted = append(emitted, ss.events.push(ss.session.ID, "control_mode.changed", st.nowMs(), map[string]any{
			"from": prev,
			"to":   next,
		}))
	}
	st.mu.Unlock()

	if prev != next {
		st.persistOp("policy.set_control_mode", SetControlModeReq{SessionID: req.SessionID, Mode: next})
	}
	for _, ev := range emitted {
		st.broadcastEvent(ev)
	}
	return SetControlModeResp{ControlMode: next, Interrupted: interrupted}, nil
}

type SteerReq struct {
	SessionID string `json:"session_id"`
	Text      string `json:"text"`
	AtMs      int64  `json:"at_ms,omitempty"`
}

type SteerResp struct {
	Note        PrivateNote `json:"note"`
	Interrupted bool        `json:"interrupted"`
}

// Steer records a private human instruction isolated from public segments.
// When control_mode == agent_auto, it also emits action.interrupt immediately.
func (st *Store) Steer(req SteerReq) (SteerResp, error) {
	st.mu.Lock()
	ss, ok := st.sessions[req.SessionID]
	if !ok {
		st.mu.Unlock()
		return SteerResp{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		st.mu.Unlock()
		return SteerResp{}, fmt.Errorf("steer text is required")
	}
	at := req.AtMs
	if at <= 0 {
		at = st.nowMs()
	}
	ss.nextNoteID++
	note := PrivateNote{
		ID:   fmt.Sprintf("note_%d", ss.nextNoteID),
		AtMs: at,
		Text: text,
	}
	ss.privateNotes = append(ss.privateNotes, note)
	interrupted := false
	var emitted []Event
	if ss.session.ControlMode == ControlModeAgentAuto {
		interrupted = true
		emitted = append(emitted, ss.events.push(ss.session.ID, "action.interrupt", at, map[string]any{
			"reason":  "human_steer",
			"note_id": note.ID,
		}))
	}
	emitted = append(emitted, ss.events.push(ss.session.ID, "input.private", at, map[string]any{
		"note_id": note.ID,
		"text":    note.Text,
	}))
	st.mu.Unlock()

	st.persistOp("policy.steer", SteerReq{SessionID: req.SessionID, Text: text, AtMs: at})
	for _, ev := range emitted {
		st.broadcastEvent(ev)
	}
	return SteerResp{Note: note, Interrupted: interrupted}, nil
}

type ProposeActionReq struct {
	SessionID     string         `json:"session_id"`
	Kind          string         `json:"kind"`
	Payload       map[string]any `json:"payload,omitempty"`
	NeedsApproval bool           `json:"needs_approval,omitempty"`
	ReplacesID    string         `json:"replaces_id,omitempty"`
}

// ProposeAction enforces KotoCore's protocol-level approval gate so no BYOA agent
// can bypass human approval or auto-execute outside agent_auto mode.
func (st *Store) ProposeAction(req ProposeActionReq) (ProposedAction, error) {
	st.mu.Lock()
	ss, ok := st.sessions[req.SessionID]
	if !ok {
		st.mu.Unlock()
		return ProposedAction{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	kind := strings.TrimSpace(req.Kind)
	if kind == "" {
		st.mu.Unlock()
		return ProposedAction{}, fmt.Errorf("action kind is required")
	}
	if req.ReplacesID != "" {
		for i := range ss.actions {
			if ss.actions[i].ID == req.ReplacesID && ss.actions[i].Status == "pending_approval" {
				ss.actions[i].Status = "dismissed"
			}
		}
	}
	ss.nextActionID++
	autoApproved := ss.session.ControlMode == ControlModeAgentAuto && !req.NeedsApproval
	status := "pending_approval"
	if autoApproved {
		status = "approved"
	}
	act := ProposedAction{
		ID:            fmt.Sprintf("act_%d", ss.nextActionID),
		Kind:          kind,
		Payload:       req.Payload,
		NeedsApproval: req.NeedsApproval,
		Status:        status,
		CreatedAtMs:   st.nowMs(),
	}
	ss.actions = append(ss.actions, act)
	evType := "action.pending"
	if autoApproved {
		evType = "action.approved"
	}
	ev := ss.events.push(ss.session.ID, evType, act.CreatedAtMs, map[string]any{
		"action_id": act.ID,
		"kind":      act.Kind,
		"status":    act.Status,
	})
	st.mu.Unlock()

	st.persistOp("policy.propose_action", req)
	st.broadcastEvent(ev)
	return act, nil
}

type DecideActionReq struct {
	SessionID string `json:"session_id"`
	ActionID  string `json:"action_id"`
	Approve   bool   `json:"approve"`
}

func (st *Store) DecideAction(req DecideActionReq) (ProposedAction, error) {
	st.mu.Lock()
	ss, ok := st.sessions[req.SessionID]
	if !ok {
		st.mu.Unlock()
		return ProposedAction{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	for i := range ss.actions {
		if ss.actions[i].ID != req.ActionID {
			continue
		}
		if ss.actions[i].Status != "pending_approval" {
			act := ss.actions[i]
			st.mu.Unlock()
			return act, fmt.Errorf("action %q already %s", req.ActionID, act.Status)
		}
		var ev Event
		if req.Approve {
			ss.actions[i].Status = "approved"
			ev = ss.events.push(ss.session.ID, "action.approved", st.nowMs(), map[string]any{
				"action_id": ss.actions[i].ID,
				"kind":      ss.actions[i].Kind,
			})
		} else {
			ss.actions[i].Status = "dismissed"
			ev = ss.events.push(ss.session.ID, "action.dismissed", st.nowMs(), map[string]any{
				"action_id": ss.actions[i].ID,
				"kind":      ss.actions[i].Kind,
			})
		}
		act := ss.actions[i]
		st.mu.Unlock()

		st.persistOp("policy.decide_action", req)
		st.broadcastEvent(ev)
		return act, nil
	}
	st.mu.Unlock()
	return ProposedAction{}, fmt.Errorf("action %q not found", req.ActionID)
}

type InterruptReq struct {
	SessionID  string `json:"session_id"`
	Reason     string `json:"reason,omitempty"`
	ActionID   string `json:"action_id,omitempty"`
	SpokenMs   int64  `json:"spoken_ms,omitempty"`
	SpokenText string `json:"spoken_text,omitempty"`
}

func (st *Store) Interrupt(req InterruptReq) (Event, error) {
	st.mu.Lock()
	ss, ok := st.sessions[req.SessionID]
	if !ok {
		st.mu.Unlock()
		return Event{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "user_interrupt"
	}
	actionID := strings.TrimSpace(req.ActionID)
	if actionID != "" {
		for i := range ss.actions {
			if ss.actions[i].ID == actionID {
				ss.actions[i].Status = "interrupted"
				if req.SpokenMs > 0 {
					ss.actions[i].SpokenMs = req.SpokenMs
				}
				if req.SpokenText != "" {
					ss.actions[i].SpokenText = req.SpokenText
				}
				break
			}
		}
	}
	payload := map[string]any{"reason": reason}
	if actionID != "" {
		payload["action_id"] = actionID
	}
	if req.SpokenMs > 0 {
		payload["spoken_ms"] = req.SpokenMs
	}
	if req.SpokenText != "" {
		payload["spoken_text"] = req.SpokenText
	}
	ev := ss.events.push(ss.session.ID, "action.interrupt", st.nowMs(), payload)
	st.mu.Unlock()

	if actionID != "" {
		st.persistOp("policy.interrupt", req)
	}
	st.broadcastEvent(ev)
	return ev, nil
}
