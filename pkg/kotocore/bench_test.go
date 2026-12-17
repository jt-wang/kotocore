package kotocore

import (
	"fmt"
	"testing"
)

func BenchmarkSegmentUpsert(b *testing.B) {
	st := NewStore()
	_, _ = st.CreateSession(SessionCreateReq{ID: "bench"})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, _ = st.UpsertSegment(SegmentUpsertReq{
			SessionID: "bench",
			Segment: Segment{
				ID:      fmt.Sprintf("s_%d", i%256),
				Source:  "mic",
				Speaker: "User",
				StartMs: int64(i * 100),
				EndMs:   int64(i*100 + 80),
				Text:    "Checking protocol latency and memory allocations.",
				Final:   true,
			},
		})
	}
}

func BenchmarkResolveRefs10(b *testing.B) {
	st := NewStore()
	_, _ = st.CreateSession(SessionCreateReq{ID: "bench"})
	refs := make([]ArtifactRef, 10)
	for i := 0; i < 100; i++ {
		id := fmt.Sprintf("seg_%d", i)
		_, _, _ = st.UpsertSegment(SegmentUpsertReq{
			SessionID: "bench",
			Segment:   Segment{ID: id, StartMs: int64(i * 1000), EndMs: int64(i*1000 + 800), Text: "Sample utterance", Final: true},
		})
		if i < 10 {
			refs[i] = ArtifactRef{SegmentID: id}
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = st.ResolveRefs(ResolveRefsReq{SessionID: "bench", Refs: refs})
	}
}

func BenchmarkQuerySessions100(b *testing.B) {
	st := NewStore()
	_, _ = st.CreateSession(SessionCreateReq{ID: "bench", Tags: []string{"eng", "q4"}})
	for i := 0; i < 100; i++ {
		_, _, _ = st.UpsertSegment(SegmentUpsertReq{
			SessionID: "bench",
			Segment:   Segment{ID: fmt.Sprintf("seg_%d", i), StartMs: int64(i * 1000), EndMs: int64(i*1000 + 500), Text: "Protocol latency target is under 50 microseconds.", Final: true},
		})
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = st.QuerySessions(SessionQueryReq{Query: "latency protocol", Tags: []string{"eng"}, Limit: 10})
	}
}

func BenchmarkSnapshot(b *testing.B) {
	st := NewStore()
	_, _ = st.CreateSession(SessionCreateReq{ID: "bench", Title: "Standup"})
	_, _, _ = st.UpsertSegment(SegmentUpsertReq{
		SessionID: "bench",
		Segment:   Segment{ID: "s1", Source: "mic", Text: "Ready for release", Final: true},
	})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = st.Snapshot("bench")
	}
}
