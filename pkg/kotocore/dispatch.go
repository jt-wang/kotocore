package kotocore

import (
	"encoding/json"
	"fmt"
	"runtime"
	"runtime/debug"
	"sync"
)

var initMemOnce sync.Once

// InitMobileMemoryBudget applies a 24 MiB soft heap cap when no external
// GOMEMLIMIT is set, keeping multi-hour mobile sessions predictable.
func InitMobileMemoryBudget() {
	initMemOnce.Do(func() {
		prev := debug.SetMemoryLimit(-1)
		if prev == (1<<63 - 1) {
			debug.SetMemoryLimit(24 << 20)
		}
		debug.SetGCPercent(75)
	})
}

type envelopeError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type envelope struct {
	OK    bool           `json:"ok"`
	Data  any            `json:"data,omitempty"`
	Error *envelopeError `json:"error,omitempty"`
}

// ABIInfoJSON returns {"abi":"kotocore/1","backend":"go","version":"0.2.0"}.
func ABIInfoJSON() string {
	b, _ := json.Marshal(map[string]string{
		"abi":     ABIVersion,
		"backend": BackendName,
		"version": PackageVersion,
	})
	return string(b)
}

func marshalOK(data any) string {
	b, err := json.Marshal(envelope{OK: true, Data: data})
	if err != nil {
		return marshalErr("marshal_error", err.Error())
	}
	return string(b)
}

func marshalErr(code, msg string) string {
	b, _ := json.Marshal(envelope{
		OK:    false,
		Error: &envelopeError{Code: code, Message: msg},
	})
	return string(b)
}

// RuntimeStats reports Go heap footprint, GC count, and memory cap.
func (st *Store) RuntimeStats() map[string]any {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return map[string]any{
		"abi":             ABIVersion,
		"backend":         BackendName,
		"version":         PackageVersion,
		"sessions":        st.SessionCount(),
		"heap_alloc_kb":   ms.HeapAlloc / 1024,
		"heap_inuse_kb":   ms.HeapInuse / 1024,
		"sys_kb":          ms.Sys / 1024,
		"num_gc":          ms.NumGC,
		"memory_limit_kb": debug.SetMemoryLimit(-1) / 1024,
	}
}

// Invoke dispatches a versioned protocol method against DefaultStore.
func Invoke(method string, reqJSON string) string {
	return DefaultStore.Invoke(method, reqJSON)
}

// Invoke dispatches a versioned protocol method against this Store.
func (st *Store) Invoke(method string, reqJSON string) string {
	if reqJSON == "" {
		reqJSON = "{}"
	}
	switch method {
	case "runtime.stats":
		return marshalOK(st.RuntimeStats())

	case "runtime.capabilities":
		return marshalOK(map[string]any{
			"capabilities": st.Capabilities(),
			"guarantees":   IndispensableGuarantees(),
		})

	case "runtime.set_capabilities":
		var req struct {
			Profile      string `json:"profile,omitempty"`
			Context      *bool  `json:"context,omitempty"`
			LivePresence *bool  `json:"live_presence,omitempty"`
			CoAgency     *bool  `json:"co_agency,omitempty"`
			ExternalMCP  *bool  `json:"external_mcp,omitempty"`
		}
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		caps := st.Capabilities()
		if req.Profile != "" {
			parsed, err := ParseProfile(req.Profile)
			if err != nil {
				return marshalErr("invalid_profile", err.Error())
			}
			caps = parsed
		}
		if req.Context != nil {
			caps.Context = *req.Context
		}
		if req.LivePresence != nil {
			caps.LivePresence = *req.LivePresence
		}
		if req.CoAgency != nil {
			caps.CoAgency = *req.CoAgency
		}
		if req.ExternalMCP != nil {
			caps.ExternalMCP = *req.ExternalMCP
		}
		updated := st.SetCapabilities(caps)
		return marshalOK(map[string]any{
			"capabilities": updated,
			"guarantees":   IndispensableGuarantees(),
		})

	case "runtime.reset":
		st.Reset()
		return marshalOK(map[string]any{"reset": true})

	case "session.create":
		var req SessionCreateReq
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		s, err := st.CreateSession(req)
		if err != nil {
			return marshalErr("session_error", err.Error())
		}
		return marshalOK(map[string]any{"session": s})

	case "session.state":
		var req SessionStateUpdateReq
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		s, err := st.UpdateSessionState(req)
		if err != nil {
			return marshalErr("not_found", err.Error())
		}
		return marshalOK(map[string]any{"session": s})

	case "session.end":
		var req struct {
			SessionID string `json:"session_id"`
			EndedAtMs int64  `json:"ended_at_ms,omitempty"`
		}
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		s, err := st.EndSession(req.SessionID, req.EndedAtMs)
		if err != nil {
			return marshalErr("not_found", err.Error())
		}
		return marshalOK(map[string]any{"session": s})

	case "session.get":
		var req struct {
			SessionID      string `json:"session_id"`
			IncludePrivate bool   `json:"include_private,omitempty"`
		}
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		resp, err := st.GetSession(req.SessionID, req.IncludePrivate)
		if err != nil {
			return marshalErr("not_found", err.Error())
		}
		return marshalOK(resp)

	case "session.list":
		var req struct {
			Limit int `json:"limit,omitempty"`
		}
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		return marshalOK(map[string]any{"sessions": st.ListSessions(req.Limit)})

	case "session.snapshot":
		if !st.Capabilities().LivePresence {
			return marshalErr("capability_disabled", "live presence capability is disabled")
		}
		var req struct {
			SessionID string `json:"session_id"`
		}
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		snap, err := st.Snapshot(req.SessionID)
		if err != nil {
			return marshalErr("not_found", err.Error())
		}
		return marshalOK(map[string]any{"snapshot": snap})

	case "session.query":
		var req SessionQueryReq
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		return marshalOK(st.QuerySessions(req))

	case "segment.upsert":
		var req SegmentUpsertReq
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		seg, ev, err := st.UpsertSegment(req)
		if err != nil {
			return marshalErr("not_found", err.Error())
		}
		return marshalOK(map[string]any{"segment": seg, "event": ev})

	case "event.emit":
		if !st.Capabilities().LivePresence {
			return marshalErr("capability_disabled", "live presence capability is disabled")
		}
		var req EventEmitReq
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		ev, err := st.EmitEvent(req)
		if err != nil {
			return marshalErr("event_error", err.Error())
		}
		return marshalOK(map[string]any{"event": ev})

	case "event.poll":
		if !st.Capabilities().LivePresence {
			return marshalErr("capability_disabled", "live presence capability is disabled")
		}
		var req EventPollReq
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		resp, err := st.PollEvents(req)
		if err != nil {
			return marshalErr("not_found", err.Error())
		}
		return marshalOK(resp)

	case "scope.resolve":
		var req Scope
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		return marshalOK(map[string]any{"session_ids": st.ResolveScope(req)})

	case "artifact.put":
		var req ArtifactPutReq
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		resp, err := st.PutArtifact(req)
		if err != nil {
			return marshalErr("artifact_error", err.Error())
		}
		return marshalOK(resp)

	case "artifact.list":
		var req struct {
			SessionID string `json:"session_id,omitempty"`
			Kind      string `json:"kind,omitempty"`
			Scope     *Scope `json:"scope,omitempty"`
		}
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		return marshalOK(map[string]any{"artifacts": st.ListArtifacts(req.SessionID, req.Kind, req.Scope)})

	case "artifact.resolve_refs":
		var req ResolveRefsReq
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		refs, err := st.ResolveRefs(req)
		if err != nil {
			return marshalErr("not_found", err.Error())
		}
		return marshalOK(map[string]any{"resolved_refs": refs})

	case "tags.normalize":
		var req struct {
			Tags []string `json:"tags"`
		}
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		return marshalOK(map[string]any{"tags": NormalizeTags(req.Tags)})

	case "thread.open":
		var req ThreadOpenReq
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		th, err := st.OpenThread(req)
		if err != nil {
			return marshalErr("thread_error", err.Error())
		}
		return marshalOK(map[string]any{"thread": th})

	case "thread.get":
		var req struct {
			ThreadID string `json:"thread_id"`
		}
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		th, err := st.GetThread(req.ThreadID)
		if err != nil {
			return marshalErr("not_found", err.Error())
		}
		return marshalOK(map[string]any{"thread": th})

	case "session.audio_status":
		var req AudioStatusReq
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		s, err := st.SetAudioStatus(req)
		if err != nil {
			return marshalErr("session_error", err.Error())
		}
		return marshalOK(map[string]any{"session": s})

	case "speaker.suggest":
		var req SpeakerSuggestReq
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		b, err := st.SuggestSpeaker(req)
		if err != nil {
			return marshalErr("speaker_error", err.Error())
		}
		return marshalOK(map[string]any{"speaker": b})

	case "speaker.bind":
		var req SpeakerBindReq
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		b, err := st.BindSpeaker(req)
		if err != nil {
			return marshalErr("speaker_error", err.Error())
		}
		return marshalOK(map[string]any{"speaker": b})

	case "speaker.list":
		var req struct {
			SessionID string `json:"session_id"`
		}
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		spks, err := st.ListSpeakers(req.SessionID)
		if err != nil {
			return marshalErr("not_found", err.Error())
		}
		return marshalOK(map[string]any{"speakers": spks})

	case "thread.list":
		var req ThreadListReq
		_ = json.Unmarshal([]byte(reqJSON), &req)
		return marshalOK(map[string]any{"threads": st.ListThreadsFiltered(req)})

	case "thread.append":
		var req ThreadAppendReq
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		turn, err := st.AppendThreadTurn(req)
		if err != nil {
			return marshalErr("not_found", err.Error())
		}
		return marshalOK(map[string]any{"turn": turn})

	case "thread.set_draft":
		var req ThreadDraftReq
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		th, err := st.SetThreadDraft(req)
		if err != nil {
			return marshalErr("not_found", err.Error())
		}
		return marshalOK(map[string]any{"thread": th})

	case "thread.set_status":
		var req ThreadStatusReq
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		th, err := st.SetThreadStatus(req)
		if err != nil {
			return marshalErr("not_found", err.Error())
		}
		return marshalOK(map[string]any{"thread": th})

	case "thread.clear":
		var req struct {
			ThreadID string `json:"thread_id"`
		}
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		th, err := st.ClearThread(req.ThreadID)
		if err != nil {
			return marshalErr("not_found", err.Error())
		}
		return marshalOK(map[string]any{"thread": th})

	case "policy.set_control_mode":
		if !st.hasCoAgency() {
			return marshalErr("capability_unsupported", capabilityError("co_agency", method).Error())
		}
		var req SetControlModeReq
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		resp, err := st.SetControlMode(req)
		if err != nil {
			return marshalErr("not_found", err.Error())
		}
		return marshalOK(resp)

	case "policy.steer":
		if !st.hasCoAgency() {
			return marshalErr("capability_unsupported", capabilityError("co_agency", method).Error())
		}
		var req SteerReq
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		resp, err := st.Steer(req)
		if err != nil {
			return marshalErr("policy_error", err.Error())
		}
		return marshalOK(resp)

	case "policy.propose_action":
		if !st.hasCoAgency() {
			return marshalErr("capability_unsupported", capabilityError("co_agency", method).Error())
		}
		var req ProposeActionReq
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		act, err := st.ProposeAction(req)
		if err != nil {
			return marshalErr("policy_error", err.Error())
		}
		return marshalOK(map[string]any{"action": act})

	case "policy.decide_action":
		if !st.hasCoAgency() {
			return marshalErr("capability_unsupported", capabilityError("co_agency", method).Error())
		}
		var req DecideActionReq
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		act, err := st.DecideAction(req)
		if err != nil {
			return marshalErr("policy_error", err.Error())
		}
		return marshalOK(map[string]any{"action": act})

	case "policy.interrupt":
		if !st.hasCoAgency() {
			return marshalErr("capability_unsupported", capabilityError("co_agency", method).Error())
		}
		var req InterruptReq
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		ev, err := st.Interrupt(req)
		if err != nil {
			return marshalErr("not_found", err.Error())
		}
		return marshalOK(map[string]any{"event": ev})

	case "mcp.handle_rpc":
		rpcResp := st.HandleMcpRPC([]byte(reqJSON))
		return marshalOK(map[string]any{"rpc": rpcResp})

	case "mcp.call_remote":
		if !st.hasExternalMCP() {
			return marshalErr("capability_unsupported", capabilityError("external_mcp", method).Error())
		}
		var req McpRemoteReq
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return marshalErr("invalid_json", err.Error())
		}
		resp, err := CallRemoteMcp(req)
		if err != nil {
			return marshalErr("mcp_remote_error", err.Error())
		}
		return marshalOK(resp)

	default:
		return marshalErr("unknown_method", fmt.Sprintf("unsupported method %q", method))
	}
}
