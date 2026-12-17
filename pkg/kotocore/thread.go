package kotocore

import (
	"fmt"
	"strings"
)

const (
	ThreadKindGlobal  = "global"
	ThreadKindSession = "session"
	ThreadKindScope   = "scope"

	ThreadStatusIdle     = "idle"
	ThreadStatusThinking = "thinking"
)

// ThreadTurn is one persisted message in a durable Human <-> AI conversation.
type ThreadTurn struct {
	ID        string        `json:"id"`
	Role      string        `json:"role"` // "user" | "assistant" | "system"
	Text      string        `json:"text"`
	Reasoning string        `json:"reasoning,omitempty"`
	Refs      []ArtifactRef `json:"refs,omitempty"`
	IsError   bool          `json:"is_error,omitempty"`
	AtMs      int64         `json:"at_ms"`
}

// Thread is a first-class durable Human <-> AI conversation that outlives
// ephemeral UI surfaces (bottom sheets, popovers, overlays, or app restarts).
// Hosts can maintain both a global cross-recording thread ("global") and
// isolated per-session threads ("session:<session_id>").
type Thread struct {
	ID          string       `json:"id"`
	Kind        string       `json:"kind"` // global | session | scope
	Title       string       `json:"title,omitempty"`
	SessionID   string       `json:"session_id,omitempty"`
	Scope       *Scope       `json:"scope,omitempty"`
	Status      string       `json:"status"` // idle | thinking
	DraftInput  string       `json:"draft_input,omitempty"`
	Turns       []ThreadTurn `json:"turns"`
	CreatedAtMs int64        `json:"created_at_ms"`
	UpdatedAtMs int64        `json:"updated_at_ms"`
}

type ThreadOpenReq struct {
	ID        string `json:"id,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Title     string `json:"title,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	Scope     *Scope `json:"scope,omitempty"`
	ForceNew  bool   `json:"force_new,omitempty"`
}

type ThreadListReq struct {
	SessionID string `json:"session_id,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

type ThreadAppendReq struct {
	ThreadID  string        `json:"thread_id"`
	ID        string        `json:"id,omitempty"`
	Role      string        `json:"role"`
	Text      string        `json:"text"`
	Reasoning string        `json:"reasoning,omitempty"`
	Refs      []ArtifactRef `json:"refs,omitempty"`
	IsError   bool          `json:"is_error,omitempty"`
	AtMs      int64         `json:"at_ms,omitempty"`
}

type ThreadDraftReq struct {
	ThreadID string `json:"thread_id"`
	Draft    string `json:"draft"`
	Scope    *Scope `json:"scope,omitempty"`
}

type ThreadStatusReq struct {
	ThreadID string `json:"thread_id"`
	Status   string `json:"status"`
}

func cloneScope(src Scope) Scope {
	cp := src
	if len(src.SessionIDs) > 0 {
		cp.SessionIDs = append([]string(nil), src.SessionIDs...)
	}
	if len(src.Tags) > 0 {
		cp.Tags = append([]string(nil), src.Tags...)
	}
	if len(src.ExcludeTags) > 0 {
		cp.ExcludeTags = append([]string(nil), src.ExcludeTags...)
	}
	if len(src.Sources) > 0 {
		cp.Sources = append([]string(nil), src.Sources...)
	}
	if len(src.MetadataEq) > 0 {
		cp.MetadataEq = make(map[string]string, len(src.MetadataEq))
		for k, v := range src.MetadataEq {
			cp.MetadataEq[k] = v
		}
	}
	return cp
}

func cloneThread(src *Thread) Thread {
	cp := *src
	if src.Scope != nil {
		sc := cloneScope(*src.Scope)
		cp.Scope = &sc
	}
	cp.Turns = make([]ThreadTurn, len(src.Turns))
	for i, t := range src.Turns {
		tt := t
		if len(t.Refs) > 0 {
			tt.Refs = append([]ArtifactRef(nil), t.Refs...)
		}
		cp.Turns[i] = tt
	}
	return cp
}

// OpenThread idempotently gets or creates a durable Human <-> AI thread.
func (st *Store) OpenThread(req ThreadOpenReq) (Thread, error) {
	st.mu.Lock()
	if st.threads == nil {
		st.threads = make(map[string]*Thread)
	}
	id := strings.TrimSpace(req.ID)
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if req.ForceNew && id == "" {
		st.nextThreadID++
		if req.SessionID != "" {
			id = fmt.Sprintf("session:%s:th_%d", strings.TrimSpace(req.SessionID), st.nextThreadID)
			if kind == "" {
				kind = ThreadKindSession
			}
		} else {
			id = fmt.Sprintf("th_%d", st.nextThreadID)
			if kind == "" {
				kind = ThreadKindGlobal
			}
		}
	} else if id == "" {
		if req.SessionID != "" {
			id = "session:" + strings.TrimSpace(req.SessionID)
			if kind == "" {
				kind = ThreadKindSession
			}
		} else {
			id = ThreadKindGlobal
			if kind == "" {
				kind = ThreadKindGlobal
			}
		}
	}
	if kind == "" {
		if id == ThreadKindGlobal {
			kind = ThreadKindGlobal
		} else if req.SessionID != "" {
			kind = ThreadKindSession
		} else {
			kind = ThreadKindScope
		}
	}

	now := st.nowMs()
	existing, ok := st.threads[id]
	if ok {
		if req.Title != "" && existing.Title == "" {
			existing.Title = req.Title
		}
		if req.Scope != nil && existing.Scope == nil {
			sc := cloneScope(*req.Scope)
			existing.Scope = &sc
		}
		out := cloneThread(existing)
		st.mu.Unlock()
		return out, nil
	}

	th := &Thread{
		ID:          id,
		Kind:        kind,
		Title:       strings.TrimSpace(req.Title),
		SessionID:   strings.TrimSpace(req.SessionID),
		Status:      ThreadStatusIdle,
		Turns:       []ThreadTurn{},
		CreatedAtMs: now,
		UpdatedAtMs: now,
	}
	if req.Scope != nil {
		sc := cloneScope(*req.Scope)
		th.Scope = &sc
	}
	st.threads[id] = th
	st.threadOrder = append(st.threadOrder, id)
	out := cloneThread(th)
	st.mu.Unlock()

	st.persistOp("thread.open", ThreadOpenReq{
		ID:        out.ID,
		Kind:      out.Kind,
		Title:     out.Title,
		SessionID: out.SessionID,
		Scope:     out.Scope,
	})
	return out, nil
}

// GetThread returns a copy of the durable thread by ID.
func (st *Store) GetThread(threadID string) (Thread, error) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	th, ok := st.threads[threadID]
	if !ok {
		return Thread{}, fmt.Errorf("thread %q not found", threadID)
	}
	return cloneThread(th), nil
}

// ListThreads returns durable threads newest-updated first.
func (st *Store) ListThreads(limit int) []Thread {
	return st.ListThreadsFiltered(ThreadListReq{Limit: limit})
}

// ListThreadsFiltered returns durable threads filtered by optional session_id and/or kind.
func (st *Store) ListThreadsFiltered(req ThreadListReq) []Thread {
	st.mu.RLock()
	defer st.mu.RUnlock()
	limit := req.Limit
	if limit <= 0 {
		limit = 50
	}
	wantSess := strings.TrimSpace(req.SessionID)
	wantKind := strings.ToLower(strings.TrimSpace(req.Kind))
	out := make([]Thread, 0, len(st.threadOrder))
	for i := len(st.threadOrder) - 1; i >= 0 && len(out) < limit; i-- {
		th, ok := st.threads[st.threadOrder[i]]
		if !ok {
			continue
		}
		if wantSess != "" && th.SessionID != wantSess {
			continue
		}
		if wantKind != "" && th.Kind != wantKind {
			continue
		}
		out = append(out, cloneThread(th))
	}
	return out
}

// AppendThreadTurn appends a durable user/assistant turn to a thread (safe even
// when the originating UI sheet/popover has already been dismissed).
func (st *Store) AppendThreadTurn(req ThreadAppendReq) (ThreadTurn, error) {
	st.mu.Lock()
	th, ok := st.threads[req.ThreadID]
	if !ok {
		st.mu.Unlock()
		return ThreadTurn{}, fmt.Errorf("thread %q not found", req.ThreadID)
	}
	role := strings.ToLower(strings.TrimSpace(req.Role))
	if role == "" {
		role = "user"
	}
	at := req.AtMs
	if at <= 0 {
		at = st.nowMs()
	}
	turnID := strings.TrimSpace(req.ID)
	if turnID == "" {
		st.nextTurnID++
		turnID = fmt.Sprintf("turn_%d", st.nextTurnID)
	}
	turn := ThreadTurn{
		ID:        turnID,
		Role:      role,
		Text:      req.Text,
		Reasoning: req.Reasoning,
		Refs:      append([]ArtifactRef(nil), req.Refs...),
		IsError:   req.IsError,
		AtMs:      at,
	}
	th.Turns = append(th.Turns, turn)
	if role == "assistant" {
		th.Status = ThreadStatusIdle
	}
	th.UpdatedAtMs = at
	st.mu.Unlock()

	st.persistOp("thread.append", ThreadAppendReq{
		ThreadID:  req.ThreadID,
		ID:        turn.ID,
		Role:      turn.Role,
		Text:      turn.Text,
		Reasoning: turn.Reasoning,
		Refs:      turn.Refs,
		IsError:   turn.IsError,
		AtMs:      turn.AtMs,
	})
	st.broadcastEvent(Event{
		SessionID: th.SessionID,
		Type:      "thread.turn.appended",
		AtMs:      at,
		Payload: map[string]any{
			"thread_id": req.ThreadID,
			"turn_id":   turn.ID,
			"role":      turn.Role,
		},
	})
	return turn, nil
}

// SetThreadDraft persists unsent user draft text and/or scope selection across UI dismisses.
func (st *Store) SetThreadDraft(req ThreadDraftReq) (Thread, error) {
	st.mu.Lock()
	th, ok := st.threads[req.ThreadID]
	if !ok {
		st.mu.Unlock()
		return Thread{}, fmt.Errorf("thread %q not found", req.ThreadID)
	}
	th.DraftInput = req.Draft
	if req.Scope != nil {
		sc := cloneScope(*req.Scope)
		th.Scope = &sc
	}
	th.UpdatedAtMs = st.nowMs()
	out := cloneThread(th)
	st.mu.Unlock()

	st.persistOp("thread.set_draft", req)
	return out, nil
}

// SetThreadStatus updates whether a thread currently has an in-flight AI turn ("idle" | "thinking").
func (st *Store) SetThreadStatus(req ThreadStatusReq) (Thread, error) {
	st.mu.Lock()
	th, ok := st.threads[req.ThreadID]
	if !ok {
		st.mu.Unlock()
		return Thread{}, fmt.Errorf("thread %q not found", req.ThreadID)
	}
	status := strings.ToLower(strings.TrimSpace(req.Status))
	if status != ThreadStatusThinking {
		status = ThreadStatusIdle
	}
	th.Status = status
	th.UpdatedAtMs = st.nowMs()
	out := cloneThread(th)
	st.mu.Unlock()

	st.persistOp("thread.set_status", ThreadStatusReq{ThreadID: req.ThreadID, Status: status})
	return out, nil
}

// ClearThread wipes turns & draft for a single thread ("新对话") without touching other threads.
func (st *Store) ClearThread(threadID string) (Thread, error) {
	st.mu.Lock()
	th, ok := st.threads[threadID]
	if !ok {
		st.mu.Unlock()
		return Thread{}, fmt.Errorf("thread %q not found", threadID)
	}
	th.Turns = []ThreadTurn{}
	th.DraftInput = ""
	th.Status = ThreadStatusIdle
	th.UpdatedAtMs = st.nowMs()
	out := cloneThread(th)
	st.mu.Unlock()

	st.persistOp("thread.clear", map[string]string{"thread_id": threadID})
	return out, nil
}
