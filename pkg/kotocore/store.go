package kotocore

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

type eventRing struct {
	buf     []Event
	cap     int
	nextSeq uint64
}

func newEventRing(capacity int) *eventRing {
	if capacity <= 0 {
		capacity = DefaultEventRingCap
	}
	return &eventRing{buf: make([]Event, 0, capacity), cap: capacity}
}

func (r *eventRing) push(sessionID, typ string, atMs int64, payload map[string]any) Event {
	r.nextSeq++
	ev := Event{
		Seq:       r.nextSeq,
		SessionID: sessionID,
		Type:      typ,
		AtMs:      atMs,
		Payload:   payload,
	}
	if len(r.buf) < r.cap {
		r.buf = append(r.buf, ev)
	} else {
		r.buf[int((r.nextSeq-1)%uint64(r.cap))] = ev
	}
	return ev
}

func (r *eventRing) poll(afterSeq uint64, limit int) ([]Event, uint64, bool) {
	if limit <= 0 || limit > r.cap {
		limit = r.cap
	}
	if r.nextSeq == 0 || afterSeq >= r.nextSeq {
		return []Event{}, r.nextSeq, false
	}
	oldestSeq := uint64(1)
	if r.nextSeq > uint64(r.cap) {
		oldestSeq = r.nextSeq - uint64(r.cap) + 1
	}
	truncated := afterSeq > 0 && afterSeq+1 < oldestSeq
	start := afterSeq + 1
	if start < oldestSeq {
		start = oldestSeq
	}
	want := int(r.nextSeq - start + 1)
	if want > limit {
		want = limit
	}
	out := make([]Event, 0, want)
	for seq := start; seq <= r.nextSeq && len(out) < limit; seq++ {
		out = append(out, r.buf[int((seq-1)%uint64(r.cap))])
	}
	cursor := afterSeq
	if len(out) > 0 {
		cursor = out[len(out)-1].Seq
	}
	return out, cursor, truncated
}

type sessionState struct {
	session      Session
	segments     []Segment
	segIndex     map[string]int
	speakers     map[string]SpeakerBinding
	liveBySrc    map[string]string
	lastFinalIdx int
	committedCnt int
	artifacts    []Artifact
	privateNotes []PrivateNote
	actions      []ProposedAction
	events       *eventRing
	nextActionID int
	nextNoteID   int
}

// CustomTool lets host apps (voice apps, meeting recorders, call assistants, or 3rd-party plugins)
// register arbitrary domain tools directly onto KotoCore's MCP & operability bus.
type CustomTool struct {
	Name        string
	Description string
	InputSchema map[string]any
	Handler     func(argsJSON []byte) (any, error)
}

// Store holds active and indexed sessions for a KotoCore runtime instance.
// Go apps (like Voxt 2.x Desktop) can instantiate Store directly with zero CGo overhead.
type Store struct {
	mu          sync.RWMutex
	sessions    map[string]*sessionState
	order       []string
	artifacts   []Artifact // workspace-level & multi-session artifacts
	threads     map[string]*Thread
	threadOrder []string
	customTools map[string]CustomTool
	toolOrder   []string
	storage     Storage
	caps        Capabilities
	nextID       uint64
	nextArtID    uint64
	nextTurnID   uint64
	nextThreadID uint64
	clock       func() int64

	subMu     sync.RWMutex
	subs      map[uint64]*Subscription
	nextSubID uint64
}

// NewStore creates an isolated KotoCore runtime store.
func NewStore() *Store {
	return &Store{
		sessions:    make(map[string]*sessionState),
		threads:     make(map[string]*Thread),
		customTools: make(map[string]CustomTool),
		subs:        make(map[uint64]*Subscription),
		caps:        ProfileL3CoAgency(),
		clock:       func() int64 { return time.Now().UnixMilli() },
	}
}

// RegisterTool adds a host-defined tool to KotoCore's MCP server & operability surface.
func (st *Store) RegisterTool(tool CustomTool) error {
	name := strings.TrimSpace(tool.Name)
	if name == "" || tool.Handler == nil {
		return fmt.Errorf("custom tool requires name and handler")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, exists := st.customTools[name]; !exists {
		st.toolOrder = append(st.toolOrder, name)
	}
	tool.Name = name
	st.customTools[name] = tool
	return nil
}

// DefaultStore is the process-wide store used by the C-ABI Invoke entrypoint.
var DefaultStore = NewStore()

func (st *Store) nowMs() int64 {
	if st.clock != nil {
		return st.clock()
	}
	return time.Now().UnixMilli()
}

// Reset clears all sessions and artifacts (primarily for tests/eval runs).
func (st *Store) Reset() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.sessions = make(map[string]*sessionState)
	st.order = nil
	st.artifacts = nil
	st.threads = make(map[string]*Thread)
	st.threadOrder = nil
	st.nextID = 0
	st.nextArtID = 0
	st.nextTurnID = 0
	st.nextThreadID = 0
}

// SessionCount returns the number of loaded sessions.
func (st *Store) SessionCount() int {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return len(st.sessions)
}

// NormalizeTags cleans, strips leading '#', and deduplicates tags case-insensitively.
func NormalizeTags(raw []string) []string {
	if len(raw) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, t := range raw {
		s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(t), "#"))
		if s == "" {
			continue
		}
		key := strings.ToLower(s)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, s)
	}
	return out
}

// --- Session Lifecycle ---

type SessionCreateReq struct {
	ID          string         `json:"id,omitempty"`
	Title       string         `json:"title,omitempty"`
	State       string         `json:"state,omitempty"`
	StartedAtMs int64          `json:"started_at_ms,omitempty"`
	Tags        []string       `json:"tags,omitempty"`
	Metadata    map[string]any `json:"metadata,omitempty"`
	ControlMode string         `json:"control_mode,omitempty"`
	AudioStatus string         `json:"audio_status,omitempty"`
	EventCap    int            `json:"event_cap,omitempty"`
}

func (st *Store) CreateSession(req SessionCreateReq) (Session, error) {
	st.mu.Lock()

	id := strings.TrimSpace(req.ID)
	if id == "" {
		st.nextID++
		id = fmt.Sprintf("sess_%d", st.nextID)
	}
	if _, exists := st.sessions[id]; exists {
		st.mu.Unlock()
		return Session{}, fmt.Errorf("session %q already exists", id)
	}
	mode := normalizeControlMode(req.ControlMode)
	state := strings.TrimSpace(req.State)
	if state == "" {
		state = StateActive
	}
	started := req.StartedAtMs
	if started <= 0 {
		started = st.nowMs()
	}
	s := Session{
		ID:          id,
		Title:       strings.TrimSpace(req.Title),
		State:       state,
		StartedAtMs: started,
		Tags:        NormalizeTags(req.Tags),
		Metadata:    req.Metadata,
		ControlMode: mode,
		AudioStatus: normalizeAudioStatus(req.AudioStatus),
	}
	ss := &sessionState{
		session:      s,
		segIndex:     make(map[string]int),
		liveBySrc:    make(map[string]string),
		lastFinalIdx: -1,
		events:       newEventRing(req.EventCap),
	}
	ev := ss.events.push(id, "session.started", started, map[string]any{
		"state":        state,
		"control_mode": mode,
		"title":        s.Title,
	})
	st.sessions[id] = ss
	st.order = append(st.order, id)
	persisted := req
	persisted.ID = s.ID
	persisted.StartedAtMs = s.StartedAtMs
	persisted.State = s.State
	persisted.ControlMode = s.ControlMode
	st.mu.Unlock()

	st.persistOp("session.create", persisted)
	st.broadcastEvent(ev)
	return s, nil
}

type SessionStateUpdateReq struct {
	SessionID string   `json:"session_id"`
	State     string   `json:"state,omitempty"`
	Stage     string   `json:"stage,omitempty"`
	Progress  *float64 `json:"progress,omitempty"`
	Problem   *string  `json:"problem,omitempty"`
	EndedAtMs int64    `json:"ended_at_ms,omitempty"`
}

func (st *Store) UpdateSessionState(req SessionStateUpdateReq) (Session, error) {
	st.mu.Lock()
	ss, ok := st.sessions[req.SessionID]
	if !ok {
		st.mu.Unlock()
		return Session{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	if s := strings.TrimSpace(req.State); s != "" {
		ss.session.State = s
	}
	if req.Stage != "" {
		ss.session.Stage = strings.TrimSpace(req.Stage)
	}
	if req.Progress != nil {
		p := *req.Progress
		if p < 0 {
			p = 0
		} else if p > 1 {
			p = 1
		}
		ss.session.Progress = p
	}
	if req.Problem != nil {
		ss.session.Problem = *req.Problem
	}
	if req.EndedAtMs > 0 {
		ss.session.EndedAtMs = req.EndedAtMs
	} else if ss.session.State == StateDone && ss.session.EndedAtMs == 0 {
		ss.session.EndedAtMs = st.nowMs()
	}
	out := ss.session
	ev := ss.events.push(ss.session.ID, "session.state", st.nowMs(), map[string]any{
		"state":    ss.session.State,
		"stage":    ss.session.Stage,
		"progress": ss.session.Progress,
		"problem":  ss.session.Problem,
	})
	st.mu.Unlock()

	st.persistOp("session.state", req)
	st.broadcastEvent(ev)
	return out, nil
}

func (st *Store) EndSession(sessionID string, endedAtMs int64) (Session, error) {
	if endedAtMs <= 0 {
		endedAtMs = st.nowMs()
	}
	return st.UpdateSessionState(SessionStateUpdateReq{
		SessionID: sessionID,
		State:     StateDone,
		EndedAtMs: endedAtMs,
	})
}

type SessionGetResp struct {
	Session      Session                   `json:"session"`
	Segments     []Segment                 `json:"segments"`
	Speakers     map[string]SpeakerBinding `json:"speakers,omitempty"`
	Artifacts    []Artifact                `json:"artifacts"`
	PrivateNotes []PrivateNote             `json:"private_notes,omitempty"`
	Actions      []ProposedAction          `json:"actions,omitempty"`
}

func (st *Store) GetSession(id string, includePrivate bool) (SessionGetResp, error) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	ss, ok := st.sessions[id]
	if !ok {
		return SessionGetResp{}, fmt.Errorf("session %q not found", id)
	}
	segs := make([]Segment, len(ss.segments))
	copy(segs, ss.segments)
	arts := make([]Artifact, len(ss.artifacts))
	copy(arts, ss.artifacts)
	var speakers map[string]SpeakerBinding
	if len(ss.speakers) > 0 {
		speakers = make(map[string]SpeakerBinding, len(ss.speakers))
		for k, v := range ss.speakers {
			speakers[k] = v
		}
	}
	resp := SessionGetResp{
		Session:   ss.session,
		Segments:  segs,
		Speakers:  speakers,
		Artifacts: arts,
	}
	if includePrivate {
		notes := make([]PrivateNote, len(ss.privateNotes))
		copy(notes, ss.privateNotes)
		resp.PrivateNotes = notes
		acts := make([]ProposedAction, len(ss.actions))
		copy(acts, ss.actions)
		resp.Actions = acts
	}
	return resp, nil
}

func (st *Store) ListSessions(limit int) []Session {
	st.mu.RLock()
	defer st.mu.RUnlock()
	n := len(st.order)
	if limit <= 0 || limit > n {
		limit = n
	}
	out := make([]Session, 0, limit)
	for i := n - 1; i >= 0 && len(out) < limit; i-- {
		if ss, ok := st.sessions[st.order[i]]; ok {
			out = append(out, ss.session)
		}
	}
	return out
}

// Snapshot returns a compact, zero-UI state snapshot for driving Live Activities,
// Android floating overlays, or desktop overlays (e.g. Voxt 2.x).
func (st *Store) Snapshot(sessionID string) (Snapshot, error) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	ss, ok := st.sessions[sessionID]
	if !ok {
		return Snapshot{}, fmt.Errorf("session %q not found", sessionID)
	}
	endRef := ss.session.EndedAtMs
	if endRef <= 0 {
		endRef = st.nowMs()
	}
	elapsed := endRef - ss.session.StartedAtMs
	if elapsed < 0 {
		elapsed = 0
	}
	var live map[string]string
	if len(ss.liveBySrc) > 0 {
		live = make(map[string]string, len(ss.liveBySrc))
		for k, v := range ss.liveBySrc {
			live[k] = v
		}
	}
	var latest *Segment
	if ss.lastFinalIdx >= 0 && ss.lastFinalIdx < len(ss.segments) {
		cp := ss.segments[ss.lastFinalIdx]
		latest = &cp
	}
	var activeTail []Segment
	if ss.committedCnt < len(ss.segments) {
		// Scan from tail to collect up to 4 uncommitted segments (preserves O(1) snapshot budget).
		for i := len(ss.segments) - 1; i >= 0 && len(activeTail) < 4; i-- {
			if !ss.segments[i].Committed && !ss.segments[i].Final {
				activeTail = append(activeTail, ss.segments[i])
			}
		}
		for i, j := 0, len(activeTail)-1; i < j; i, j = i+1, j-1 {
			activeTail[i], activeTail[j] = activeTail[j], activeTail[i]
		}
	}
	return Snapshot{
		SessionID:      ss.session.ID,
		Title:          ss.session.Title,
		State:          ss.session.State,
		Stage:          ss.session.Stage,
		Progress:       ss.session.Progress,
		ControlMode:    ss.session.ControlMode,
		ElapsedMs:      elapsed,
		SegmentCnt:     len(ss.segments),
		CommittedCount: ss.committedCnt,
		ActiveTail:     activeTail,
		LiveBySrc:      live,
		LatestFinal:    latest,
		Problem:        ss.session.Problem,
	}, nil
}

// --- Segments ---

type SegmentUpsertReq struct {
	SessionID    string  `json:"session_id"`
	Segment      Segment `json:"segment"`
	ForceRewrite bool    `json:"force_rewrite,omitempty"`
}

func (st *Store) UpsertSegment(req SegmentUpsertReq) (Segment, Event, error) {
	st.mu.Lock()
	ss, ok := st.sessions[req.SessionID]
	if !ok {
		st.mu.Unlock()
		return Segment{}, Event{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	seg := req.Segment
	seg.ID = strings.TrimSpace(seg.ID)
	if seg.ID == "" {
		seg.ID = fmt.Sprintf("seg_%d", len(ss.segments)+1)
	}
	if seg.EndMs < seg.StartMs {
		seg.EndMs = seg.StartMs
	}
	var idx int
	if existing, exists := ss.segIndex[seg.ID]; exists {
		prev := ss.segments[existing]
		// Commit Horizon invariant: once committed, raw Text & timing never silently churn.
		if prev.Committed && !req.ForceRewrite {
			seg.Text = prev.Text
			seg.StartMs = prev.StartMs
			seg.EndMs = prev.EndMs
			seg.Committed = true
			seg.Final = true
		}
		if seg.Source == "" {
			seg.Source = prev.Source
		}
		if seg.Speaker == "" {
			seg.Speaker = prev.Speaker
		}
		if seg.Lang == "" {
			seg.Lang = prev.Lang
		}
		if seg.RevisedText == "" {
			seg.RevisedText = prev.RevisedText
		}
		if len(prev.Translations) > 0 || len(seg.Translations) > 0 {
			merged := make(map[string]string, len(prev.Translations)+len(seg.Translations))
			for k, v := range prev.Translations {
				merged[k] = v
			}
			for k, v := range seg.Translations {
				merged[k] = v
			}
			seg.Translations = merged
		}
		if len(prev.Annotations) > 0 && len(seg.Annotations) == 0 {
			seg.Annotations = prev.Annotations
		}
		if seg.Committed && !prev.Committed {
			ss.committedCnt++
		}
		seg.Revision = prev.Revision + 1
		ss.segments[existing] = seg
		idx = existing
	} else {
		if seg.Revision <= 0 {
			seg.Revision = 1
		}
		if seg.Committed {
			seg.Final = true
			ss.committedCnt++
		}
		idx = len(ss.segments)
		ss.segIndex[seg.ID] = idx
		ss.segments = append(ss.segments, seg)
	}
	srcKey := seg.Source
	if srcKey == "" {
		srcKey = "default"
	}
	if seg.Final {
		delete(ss.liveBySrc, srcKey)
		ss.lastFinalIdx = idx
	} else {
		ss.liveBySrc[srcKey] = seg.Text
	}
	evType := "segment.updated"
	if seg.Committed {
		evType = "segment.committed"
	} else if seg.Final {
		evType = "segment.final"
	}
	ev := ss.events.push(ss.session.ID, evType, st.nowMs(), map[string]any{
		"segment_id": seg.ID,
		"source":     seg.Source,
		"speaker":    resolveSpeakerNameLocked(ss, seg.Speaker),
		"start_ms":   seg.StartMs,
		"end_ms":     seg.EndMs,
		"final":      seg.Final,
		"committed":  seg.Committed,
		"revision":   seg.Revision,
	})
	st.mu.Unlock()

	if seg.Final || seg.Committed {
		st.persistOp("segment.upsert", SegmentUpsertReq{SessionID: req.SessionID, Segment: seg, ForceRewrite: req.ForceRewrite})
	}
	st.broadcastEvent(ev)
	return seg, ev, nil
}

// --- Events ---

type EventEmitReq struct {
	SessionID string         `json:"session_id"`
	Type      string         `json:"type"`
	AtMs      int64          `json:"at_ms,omitempty"`
	Payload   map[string]any `json:"payload,omitempty"`
}

func (st *Store) EmitEvent(req EventEmitReq) (Event, error) {
	st.mu.Lock()
	ss, ok := st.sessions[req.SessionID]
	if !ok {
		st.mu.Unlock()
		return Event{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	typ := strings.TrimSpace(req.Type)
	if typ == "" {
		st.mu.Unlock()
		return Event{}, fmt.Errorf("event type is required")
	}
	at := req.AtMs
	if at <= 0 {
		at = st.nowMs()
	}
	ev := ss.events.push(ss.session.ID, typ, at, req.Payload)
	st.mu.Unlock()

	st.broadcastEvent(ev)
	return ev, nil
}

type EventPollReq struct {
	SessionID string `json:"session_id"`
	AfterSeq  uint64 `json:"after_seq,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

type EventPollResp struct {
	Events    []Event `json:"events"`
	Cursor    uint64  `json:"cursor"`
	Truncated bool    `json:"truncated"`
}

func (st *Store) PollEvents(req EventPollReq) (EventPollResp, error) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	ss, ok := st.sessions[req.SessionID]
	if !ok {
		return EventPollResp{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	evs, cursor, trunc := ss.events.poll(req.AfterSeq, req.Limit)
	return EventPollResp{Events: evs, Cursor: cursor, Truncated: trunc}, nil
}

// --- Artifacts & Cross-Session Provenance Refs ---

type ArtifactPutReq struct {
	SessionID  string         `json:"session_id,omitempty"`
	SessionIDs []string       `json:"session_ids,omitempty"`
	Scope      *Scope         `json:"scope,omitempty"`
	ID         string         `json:"id,omitempty"`
	Kind       string         `json:"kind"`
	Mime       string         `json:"mime,omitempty"`
	Body       string         `json:"body"`
	Metadata   map[string]any `json:"metadata,omitempty"`
	Refs       []ArtifactRef  `json:"refs,omitempty"`
}

type ArtifactPutResp struct {
	Artifact     Artifact      `json:"artifact"`
	ResolvedRefs []ResolvedRef `json:"resolved_refs,omitempty"`
}

func (st *Store) PutArtifact(req ArtifactPutReq) (ArtifactPutResp, error) {
	st.mu.Lock()

	kind := strings.TrimSpace(req.Kind)
	if kind == "" {
		st.mu.Unlock()
		return ArtifactPutResp{}, fmt.Errorf("artifact kind is required")
	}
	mime := strings.TrimSpace(req.Mime)
	if mime == "" {
		mime = "text/plain"
	}

	// Resolve target session IDs from explicit session_id, session_ids, or dynamic Scope.
	targetIDs := make([]string, 0, len(req.SessionIDs)+1)
	seen := make(map[string]struct{})
	addID := func(raw string) error {
		id := strings.TrimSpace(raw)
		if id == "" {
			return nil
		}
		if _, ok := st.sessions[id]; !ok {
			return fmt.Errorf("session %q not found", id)
		}
		if _, dup := seen[id]; !dup {
			seen[id] = struct{}{}
			targetIDs = append(targetIDs, id)
		}
		return nil
	}
	if err := addID(req.SessionID); err != nil {
		st.mu.Unlock()
		return ArtifactPutResp{}, err
	}
	for _, id := range req.SessionIDs {
		if err := addID(id); err != nil {
			st.mu.Unlock()
			return ArtifactPutResp{}, err
		}
	}
	if req.Scope != nil {
		for _, id := range st.resolveScopeLocked(*req.Scope) {
			_ = addID(id)
		}
	}

	id := strings.TrimSpace(req.ID)
	if id == "" {
		st.nextArtID++
		id = fmt.Sprintf("art_%d", st.nextArtID)
	}
	defaultSess := ""
	if len(targetIDs) == 1 {
		defaultSess = targetIDs[0]
	}
	art := Artifact{
		ID:          id,
		SessionID:   defaultSess,
		SessionIDs:  targetIDs,
		Kind:        kind,
		Mime:        mime,
		Body:        req.Body,
		Metadata:    req.Metadata,
		CreatedAtMs: st.nowMs(),
		Refs:        req.Refs,
	}
	st.artifacts = append(st.artifacts, art)
	emitted := make([]Event, 0, len(targetIDs))
	for _, sid := range targetIDs {
		if ss, ok := st.sessions[sid]; ok {
			ss.artifacts = append(ss.artifacts, art)
			ev := ss.events.push(sid, "artifact.put", art.CreatedAtMs, map[string]any{
				"artifact_id": art.ID,
				"kind":        art.Kind,
				"mime":        art.Mime,
				"ref_count":   len(art.Refs),
				"multi_count": len(targetIDs),
			})
			emitted = append(emitted, ev)
		}
	}
	resolved := st.resolveRefsLocked(defaultSess, req.Refs)
	persisted := ArtifactPutReq{
		SessionID:  defaultSess,
		SessionIDs: targetIDs,
		ID:         art.ID,
		Kind:       art.Kind,
		Mime:       art.Mime,
		Body:       art.Body,
		Metadata:   art.Metadata,
		Refs:       art.Refs,
	}
	st.mu.Unlock()

	st.persistOp("artifact.put", persisted)
	for _, ev := range emitted {
		st.broadcastEvent(ev)
	}
	return ArtifactPutResp{Artifact: art, ResolvedRefs: resolved}, nil
}

// ListArtifacts returns artifacts matching an optional session_id, kind, or Scope.
func (st *Store) ListArtifacts(sessionID, kind string, scope *Scope) []Artifact {
	st.mu.RLock()
	defer st.mu.RUnlock()

	var scopeSet map[string]struct{}
	if scope != nil {
		ids := st.resolveScopeLocked(*scope)
		scopeSet = make(map[string]struct{}, len(ids))
		for _, id := range ids {
			scopeSet[id] = struct{}{}
		}
	}
	out := make([]Artifact, 0)
	for _, art := range st.artifacts {
		if kind != "" && art.Kind != kind {
			continue
		}
		if sessionID != "" && !artifactTouchesSession(art, sessionID) {
			continue
		}
		if scopeSet != nil {
			hit := false
			for _, sid := range art.SessionIDs {
				if _, ok := scopeSet[sid]; ok {
					hit = true
					break
				}
			}
			if !hit {
				continue
			}
		}
		out = append(out, art)
	}
	return out
}

func artifactTouchesSession(art Artifact, sid string) bool {
	if art.SessionID == sid {
		return true
	}
	for _, s := range art.SessionIDs {
		if s == sid {
			return true
		}
	}
	return false
}

type ResolveRefsReq struct {
	SessionID string        `json:"session_id,omitempty"`
	Refs      []ArtifactRef `json:"refs"`
}

func (st *Store) ResolveRefs(req ResolveRefsReq) ([]ResolvedRef, error) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	if req.SessionID != "" {
		if _, ok := st.sessions[req.SessionID]; !ok {
			return nil, fmt.Errorf("session %q not found", req.SessionID)
		}
	}
	return st.resolveRefsLocked(req.SessionID, req.Refs), nil
}

func (st *Store) resolveRefsLocked(defaultSessionID string, refs []ArtifactRef) []ResolvedRef {
	if len(refs) == 0 {
		return nil
	}
	out := make([]ResolvedRef, 0, len(refs))
	for _, ref := range refs {
		sid := strings.TrimSpace(ref.SessionID)
		if sid == "" {
			sid = defaultSessionID
		}
		ss, ok := st.sessions[sid]
		if !ok {
			out = append(out, ResolvedRef{
				SessionID: sid,
				SegmentID: ref.SegmentID,
				Valid:     false,
				Label:     ref.Label,
				Reason:    "session_not_found",
			})
			continue
		}
		if ref.SegmentID != "" {
			idx, ok := ss.segIndex[ref.SegmentID]
			if !ok {
				out = append(out, ResolvedRef{
					SessionID: sid,
					SegmentID: ref.SegmentID,
					Valid:     false,
					Label:     ref.Label,
					Reason:    "segment_not_found",
				})
				continue
			}
			seg := ss.segments[idx]
			start := seg.StartMs
			end := seg.EndMs
			if ref.StartMs != nil && *ref.StartMs >= seg.StartMs && *ref.StartMs <= seg.EndMs {
				start = *ref.StartMs
			}
			if ref.EndMs != nil && *ref.EndMs >= start && *ref.EndMs <= seg.EndMs {
				end = *ref.EndMs
			}
			excerptText := seg.Text
			if seg.RevisedText != "" {
				excerptText = seg.RevisedText
			}
			out = append(out, ResolvedRef{
				SessionID: sid,
				SegmentID: seg.ID,
				Source:    seg.Source,
				Valid:     true,
				StartMs:   start,
				EndMs:     end,
				Speaker:   resolveSpeakerNameLocked(ss, seg.Speaker),
				Excerpt:   clipExcerpt(excerptText, 160),
				Label:     ref.Label,
			})
			continue
		}
		if ref.StartMs != nil {
			start := *ref.StartMs
			end := start
			if ref.EndMs != nil && *ref.EndMs >= start {
				end = *ref.EndMs
			}
			matchedIdx := -1
			for i, seg := range ss.segments {
				if seg.StartMs <= end && seg.EndMs >= start {
					matchedIdx = i
					break
				}
			}
			if matchedIdx >= 0 {
				seg := ss.segments[matchedIdx]
				displayText := seg.RevisedText
				if strings.TrimSpace(displayText) == "" {
					displayText = seg.Text
				}
				out = append(out, ResolvedRef{
					SessionID: sid,
					SegmentID: seg.ID,
					Source:    seg.Source,
					Valid:     true,
					StartMs:   start,
					EndMs:     end,
					Speaker:   resolveSpeakerNameLocked(ss, seg.Speaker),
					Excerpt:   clipExcerpt(displayText, 160),
					Label:     ref.Label,
				})
			} else {
				out = append(out, ResolvedRef{
					SessionID: sid,
					Valid:     start >= 0,
					StartMs:   start,
					EndMs:     end,
					Label:     ref.Label,
					Reason:    "timestamp_only",
				})
			}
			continue
		}
		out = append(out, ResolvedRef{
			SessionID: sid,
			Valid:     false,
			Label:     ref.Label,
			Reason:    "missing_segment_or_timestamp",
		})
	}
	return out
}

// ResolveScope returns matching session IDs (newest first) for any Scope filter.
func (st *Store) ResolveScope(scope Scope) []string {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.resolveScopeLocked(scope)
}

func (st *Store) resolveScopeLocked(scope Scope) []string {
	var allowIDs map[string]struct{}
	if len(scope.SessionIDs) > 0 {
		allowIDs = make(map[string]struct{}, len(scope.SessionIDs))
		for _, id := range scope.SessionIDs {
			allowIDs[id] = struct{}{}
		}
	}
	wantTags := NormalizeTags(scope.Tags)
	for i := range wantTags {
		wantTags[i] = strings.ToLower(wantTags[i])
	}
	exclTags := NormalizeTags(scope.ExcludeTags)
	for i := range exclTags {
		exclTags[i] = strings.ToLower(exclTags[i])
	}

	matched := make([]string, 0, len(st.order))
	for i := len(st.order) - 1; i >= 0; i-- {
		ss := st.sessions[st.order[i]]
		if ss == nil {
			continue
		}
		if allowIDs != nil {
			if _, ok := allowIDs[ss.session.ID]; !ok {
				continue
			}
		}
		if scope.AfterMs > 0 && ss.session.StartedAtMs < scope.AfterMs {
			continue
		}
		if scope.BeforeMs > 0 && ss.session.StartedAtMs >= scope.BeforeMs {
			continue
		}
		if len(wantTags) > 0 && !sessionHasAllTags(ss.session.Tags, wantTags) {
			continue
		}
		if len(exclTags) > 0 && sessionHasAnyTag(ss.session.Tags, exclTags) {
			continue
		}
		if len(scope.MetadataEq) > 0 && !metadataMatches(ss.session.Metadata, scope.MetadataEq) {
			continue
		}
		matched = append(matched, ss.session.ID)
	}
	return matched
}

func sessionHasAnyTag(have []string, blockedLower []string) bool {
	if len(have) == 0 {
		return false
	}
	set := make(map[string]struct{}, len(have))
	for _, t := range have {
		set[strings.ToLower(t)] = struct{}{}
	}
	for _, b := range blockedLower {
		if _, ok := set[b]; ok {
			return true
		}
	}
	return false
}

func metadataMatches(meta map[string]any, want map[string]string) bool {
	for k, v := range want {
		got, ok := meta[k]
		if !ok || fmt.Sprintf("%v", got) != v {
			return false
		}
	}
	return true
}

func clipExcerpt(s string, maxRunes int) string {
	if len(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}

// --- Cross-Session Query (Byte-Bounded & Private-Safe) ---

type SessionQueryReq struct {
	Query      string   `json:"query,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	SessionIDs []string `json:"session_ids,omitempty"`
	Sources    []string `json:"sources,omitempty"`
	AfterMs    int64    `json:"after_ms,omitempty"`
	BeforeMs   int64    `json:"before_ms,omitempty"`
	Limit      int      `json:"limit,omitempty"`
	MaxBytes   int      `json:"max_bytes,omitempty"`
}

type QueryHit struct {
	SessionID string `json:"session_id"`
	Title     string `json:"title,omitempty"`
	SegmentID string `json:"segment_id,omitempty"`
	Source    string `json:"source,omitempty"`
	StartMs   int64  `json:"start_ms,omitempty"`
	EndMs     int64  `json:"end_ms,omitempty"`
	Speaker   string `json:"speaker,omitempty"`
	Text      string `json:"text"`
}

type SessionQueryResp struct {
	Hits      []QueryHit `json:"hits"`
	Truncated bool       `json:"truncated"`
}

func (st *Store) QuerySessions(req SessionQueryReq) SessionQueryResp {
	st.mu.RLock()
	defer st.mu.RUnlock()

	limit := req.Limit
	if limit <= 0 {
		limit = DefaultQueryLimit
	}
	maxBytes := req.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxQueryBytes
	}

	var allowIDs map[string]struct{}
	if len(req.SessionIDs) > 0 {
		allowIDs = make(map[string]struct{}, len(req.SessionIDs))
		for _, id := range req.SessionIDs {
			allowIDs[id] = struct{}{}
		}
	}
	var allowSrc map[string]struct{}
	if len(req.Sources) > 0 {
		allowSrc = make(map[string]struct{}, len(req.Sources))
		for _, s := range req.Sources {
			allowSrc[strings.ToLower(strings.TrimSpace(s))] = struct{}{}
		}
	}
	reqTags := NormalizeTags(req.Tags)
	for i := range reqTags {
		reqTags[i] = strings.ToLower(reqTags[i])
	}
	words := strings.Fields(strings.ToLower(strings.TrimSpace(req.Query)))

	capHint := limit
	if capHint > 16 {
		capHint = 16
	}
	hits := make([]QueryHit, 0, capHint)
	usedBytes := 0
	truncated := false

	for i := len(st.order) - 1; i >= 0; i-- {
		ss := st.sessions[st.order[i]]
		if ss == nil {
			continue
		}
		if allowIDs != nil {
			if _, ok := allowIDs[ss.session.ID]; !ok {
				continue
			}
		}
		if req.AfterMs > 0 && ss.session.StartedAtMs < req.AfterMs {
			continue
		}
		if req.BeforeMs > 0 && ss.session.StartedAtMs >= req.BeforeMs {
			continue
		}
		if len(reqTags) > 0 && !sessionHasAllTags(ss.session.Tags, reqTags) {
			continue
		}
		// Queries strictly search public segments — private steering notes NEVER leak.
		for _, seg := range ss.segments {
			if allowSrc != nil {
				if _, ok := allowSrc[strings.ToLower(seg.Source)]; !ok {
					continue
				}
			}
			effectiveText := seg.RevisedText
			if strings.TrimSpace(effectiveText) == "" {
				effectiveText = seg.Text
			}
			if len(words) > 0 && !containsAllWords(effectiveText, words) && !containsAllWords(seg.Text, words) {
				continue
			}
			hit := QueryHit{
				SessionID: ss.session.ID,
				Title:     ss.session.Title,
				SegmentID: seg.ID,
				Source:    seg.Source,
				StartMs:   seg.StartMs,
				EndMs:     seg.EndMs,
				Speaker:   resolveSpeakerNameLocked(ss, seg.Speaker),
				Text:      effectiveText,
			}
			cost := len(hit.Text) + len(hit.Title) + 64
			if len(hits) >= limit || usedBytes+cost > maxBytes {
				truncated = true
				break
			}
			hits = append(hits, hit)
			usedBytes += cost
		}
		if truncated {
			break
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].SessionID == hits[j].SessionID {
			return hits[i].StartMs < hits[j].StartMs
		}
		return false
	})
	return SessionQueryResp{Hits: hits, Truncated: truncated}
}

func sessionHasAllTags(have []string, wantLower []string) bool {
	if len(have) < len(wantLower) {
		return false
	}
	set := make(map[string]struct{}, len(have))
	for _, t := range have {
		set[strings.ToLower(t)] = struct{}{}
	}
	for _, w := range wantLower {
		if _, ok := set[w]; !ok {
			return false
		}
	}
	return true
}

func containsAllWords(text string, words []string) bool {
	lower := strings.ToLower(text)
	for _, w := range words {
		if !strings.Contains(lower, w) {
			return false
		}
	}
	return true
}
