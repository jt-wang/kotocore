import XCTest
@testable import KotoSessionKit

final class KotoMeetingTimelineTests: XCTestCase {
    func testSpeakerNormalizerUnifiesCrossProviderIDs() {
        XCTAssertEqual(KotoSpeakerNormalizer.normalize("S01"), "s1")
        XCTAssertEqual(KotoSpeakerNormalizer.normalize("s2"), "s2")
        XCTAssertEqual(KotoSpeakerNormalizer.normalize("SPEAKER_00"), "s1")
        XCTAssertEqual(KotoSpeakerNormalizer.normalize("SPEAKER_01"), "s2")
        XCTAssertEqual(KotoSpeakerNormalizer.normalize("speaker_2"), "s2")
        XCTAssertEqual(KotoSpeakerNormalizer.normalize("1"), "s1")
        XCTAssertEqual(KotoSpeakerNormalizer.normalize("2"), "s2")
        XCTAssertEqual(KotoSpeakerNormalizer.normalize("A"), "s1")
        XCTAssertEqual(KotoSpeakerNormalizer.normalize("B"), "s2")
        XCTAssertEqual(KotoSpeakerNormalizer.normalize("me"), "me")
        XCTAssertEqual(KotoSpeakerNormalizer.normalize("   "), "")

        XCTAssertEqual(KotoSpeakerNormalizer.shortBadge("s1"), "S1")
        XCTAssertEqual(KotoSpeakerNormalizer.shortBadge("SPEAKER_01"), "S2")
        XCTAssertEqual(KotoSpeakerNormalizer.shortBadge("me"), "Me")
        XCTAssertEqual(KotoSpeakerNormalizer.rank("me"), 0)
        XCTAssertEqual(KotoSpeakerNormalizer.rank("s1"), 1)
        XCTAssertEqual(KotoSpeakerNormalizer.rank("s2"), 2)
        XCTAssertEqual(KotoSpeakerNormalizer.rank("s3"), 3)
    }

    func testSpeakerRosterPreservesHumanConfirmedNamesAgainstAISuggestions() {
        var roster = KotoSpeakerRoster()
        roster.suggest(speakerID: "S01", name: "Alice", confidence: 0.85)
        // Unconfirmed suggestion does not silently replace badge until confirmed.
        XCTAssertEqual(roster.displayLabel(for: "s1"), "S1")
        XCTAssertEqual(roster.binding(for: "s1")?.suggestedName, "Alice")

        roster.bind(speakerID: "S01", displayName: "Bob", confirmed: true, remember: true)
        XCTAssertEqual(roster.displayLabel(for: "s1"), "Bob")

        // Subsequent AI suggestion must NEVER overwrite human-confirmed binding.
        roster.suggest(speakerID: "s1", name: "SomeoneElse", confidence: 0.99)
        XCTAssertEqual(roster.displayLabel(for: "s1"), "Bob")
        XCTAssertTrue(roster.binding(for: "s1")?.confirmed == true)
    }

    func testAdaptiveTimelineHidesSingleSpeakerAndTriggersOnMultiSpeakerOrDuration() {
        let solo = [
            KotoSpeakerSegment(id: "1", speaker: "S01", startMs: 0, endMs: 4000, text: "Quick note."),
            KotoSpeakerSegment(id: "2", speaker: "1", startMs: 4500, endMs: 9000, text: "Second sentence."),
        ]
        XCTAssertEqual(KotoAdaptiveTimeline.distinctSpeakerIDs(in: solo), ["s1"])
        XCTAssertFalse(KotoAdaptiveTimeline.shouldShowSpeakerBadges(for: solo))
        XCTAssertFalse(KotoAdaptiveTimeline.shouldDisableLivePrePolish(elapsedSeconds: 30, speakerCount: 1))
        XCTAssertTrue(KotoAdaptiveTimeline.shouldDisableLivePrePolish(elapsedSeconds: 61, speakerCount: 1))
        XCTAssertFalse(KotoAdaptiveTimeline.shouldAutoSummarize(durationSeconds: 45, speakerCount: 1))
        XCTAssertTrue(KotoAdaptiveTimeline.shouldAutoSummarize(durationSeconds: 120, speakerCount: 1))

        let meeting = [
            KotoSpeakerSegment(id: "1", speaker: "1", startMs: 0, endMs: 4000, text: "Hello"),
            KotoSpeakerSegment(id: "2", speaker: "2", startMs: 4200, endMs: 8000, text: "Hi there"),
        ]
        XCTAssertEqual(KotoAdaptiveTimeline.distinctSpeakerIDs(in: meeting), ["s1", "s2"])
        XCTAssertTrue(KotoAdaptiveTimeline.shouldShowSpeakerBadges(for: meeting))
        XCTAssertTrue(KotoAdaptiveTimeline.shouldDisableLivePrePolish(elapsedSeconds: 15, speakerCount: 2))
        XCTAssertTrue(KotoAdaptiveTimeline.shouldAutoSummarize(durationSeconds: 20, speakerCount: 2))
    }

    func testCoalesceAdjacentTurnsAndFormatting() {
        let raw = [
            KotoSpeakerSegment(id: "1", speaker: "S01", startMs: 12_000, endMs: 15_000, text: "Hello"),
            KotoSpeakerSegment(id: "2", speaker: "1", startMs: 15_100, endMs: 18_000, text: "world."),
            KotoSpeakerSegment(id: "3", speaker: "SPEAKER_01", startMs: 48_000, endMs: 52_000, text: "你好"),
            KotoSpeakerSegment(id: "4", speaker: "2", startMs: 52_100, endMs: 55_000, text: "世界。"),
        ]
        let merged = KotoAdaptiveTimeline.coalesce(raw)
        XCTAssertEqual(merged.count, 2)
        XCTAssertEqual(merged[0].speaker, "s1")
        XCTAssertEqual(merged[0].startMs, 12_000)
        XCTAssertEqual(merged[0].endMs, 18_000)
        XCTAssertEqual(merged[0].text, "Hello world.")
        XCTAssertEqual(merged[0].formattedTimestamp, "00:12")
        XCTAssertEqual(merged[1].speaker, "s2")
        XCTAssertEqual(merged[1].text, "你好世界。")
        XCTAssertEqual(merged[1].formattedTimestamp, "00:48")
        XCTAssertEqual(KotoTimelineFormat.timestamp(ms: 3_665_000), "1:01:05")
    }

    func testMeetingSummaryCodableAndMarkdownExport() throws {
        var roster = KotoSpeakerRoster()
        roster.bind(speakerID: "s1", displayName: "Host", confirmed: true)
        let summary = KotoMeetingSummary(
            title: "Phase 2 Sync",
            body: "Aligned on KotoCore-first meeting primitives.",
            todos: ["Ship KotoCore 0.2.0", "Run Zoom acoustic eval"],
            refinedBy: "moss-td",
            segments: [
                KotoSpeakerSegment(id: "1", speaker: "s1", startMs: 1000, endMs: 5000, text: "Let's start."),
                KotoSpeakerSegment(id: "2", speaker: "s2", startMs: 6000, endMs: 9000, text: "Sounds good."),
            ],
            roster: roster
        )
        XCTAssertTrue(summary.hasMeetingView)
        let data = try JSONEncoder().encode(summary)
        let decoded = try JSONDecoder().decode(KotoMeetingSummary.self, from: data)
        XCTAssertEqual(decoded.title, "Phase 2 Sync")
        XCTAssertEqual(decoded.todos.count, 2)
        XCTAssertEqual(decoded.roster.displayLabel(for: "s1"), "Host")
        let md = decoded.markdownSummary()
        XCTAssertTrue(md.contains("Phase 2 Sync"))
        XCTAssertTrue(md.contains("- [ ] Ship KotoCore 0.2.0"))
        let transcript = KotoAdaptiveTimeline.plainTranscript(decoded.segments, roster: decoded.roster)
        XCTAssertTrue(transcript.contains("Host (00:01): Let's start."))
        XCTAssertTrue(transcript.contains("S2 (00:06): Sounds good."))
    }

    func testMultiSignalAutoSummaryPolicyRejectsNoiseBleedAndAcceptsRealSessions() {
        // 1. 15s cafe dictation where a background voice adds a single 1-word "s2" bleed -> MUST NOT auto-summarize.
        let cafeBleed = [
            KotoSpeakerSegment(id: "1", speaker: "s1", startMs: 0, endMs: 12_000, text: "Remember to ship the build before dinner tonight and verify all tests pass cleanly."),
            KotoSpeakerSegment(id: "2", speaker: "s2", startMs: 12_500, endMs: 13_000, text: "Thanks"),
        ]
        XCTAssertFalse(KotoAdaptiveTimeline.shouldAutoSummarize(durationSeconds: 15, segments: cafeBleed))

        // 2. 120s pocket silence with almost no words (<40 units) -> MUST NOT auto-summarize.
        XCTAssertFalse(KotoAdaptiveTimeline.shouldAutoSummarize(durationSeconds: 120, segments: [], transcript: "uh okay"))

        // 3. 35s real two-speaker exchange (both speakers qualified) -> MUST auto-summarize.
        let quickSync = [
            KotoSpeakerSegment(id: "1", speaker: "s1", startMs: 0, endMs: 15_000, text: "Let's finalize the model routing slots before we cut the release candidate today."),
            KotoSpeakerSegment(id: "2", speaker: "s2", startMs: 15_500, endMs: 32_000, text: "Sounds great, let's keep dictation on the fast model and summaries on the reasoning model so latency stays crisp."),
            KotoSpeakerSegment(id: "3", speaker: "s1", startMs: 32_500, endMs: 35_000, text: "Agreed, I will wire that up now and share the build."),
        ]
        XCTAssertTrue(KotoAdaptiveTimeline.shouldAutoSummarize(durationSeconds: 35, segments: quickSync))

        // 4. 95s single-speaker / non-diarized session with >=120 CJK/word units -> MUST auto-summarize.
        let longChinese = String(repeating: "今天我们复盘了多端同步协议和会议纪要流式生成的落地细节。", count: 6)
        XCTAssertTrue(KotoAdaptiveTimeline.shouldAutoSummarize(durationSeconds: 95, segments: [], transcript: longChinese))

        // 5. Shorter session where user explicitly added a live bookmark/note (>=30 units) -> MUST auto-summarize.
        let marked = String(repeating: "决定把日常润色和深度纪要拆成两个模型角色。", count: 3)
        XCTAssertTrue(KotoAdaptiveTimeline.shouldAutoSummarize(durationSeconds: 22, segments: [], transcript: marked, noteCount: 1))
    }

    func testSummaryVersionsNotesAndBackwardCompatibleDecoding() throws {
        var summary = KotoMeetingSummary(
            notes: [
                KotoSessionNote(id: "n1", timestampMs: 12_000, kind: .bookmark, text: ""),
                KotoSessionNote(id: "n2", timestampMs: 45_000, kind: .note, text: "Confirm release checklist"),
            ]
        )
        let v1 = summary.recordVersion(
            title: "Sync v1",
            body: "Initial summary.",
            takeaways: ["Keep one record button"],
            todos: ["Cut release tag"],
            templateID: "default",
            modelLabel: "fast-model"
        )
        XCTAssertEqual(v1.version, 1)
        XCTAssertEqual(summary.activeVersionID, v1.id)
        XCTAssertEqual(summary.versions.count, 1)
        XCTAssertTrue(summary.hasMeetingView)

        let v2 = summary.recordVersion(
            title: "Sync v2",
            body: "Deeper reasoning summary.",
            takeaways: ["Keep one record button", "Split fast vs reasoning LLM"],
            todos: ["Cut release tag", "Run eval suite"],
            templateID: "executive",
            modelLabel: "reasoning-model",
            instruction: "Focus on architecture decisions"
        )
        XCTAssertEqual(v2.version, 2)
        XCTAssertEqual(summary.activeVersionID, v2.id)
        XCTAssertEqual(summary.title, "Sync v2")
        XCTAssertEqual(summary.takeaways.count, 2)
        XCTAssertTrue(summary.markdownSummary().contains("- Split fast vs reasoning LLM"))

        // Non-destructive rollback to v1 restores v1 fields cleanly.
        XCTAssertTrue(summary.selectVersion(id: v1.id))
        XCTAssertEqual(summary.activeVersionID, v1.id)
        XCTAssertEqual(summary.title, "Sync v1")
        XCTAssertEqual(summary.takeaways, ["Keep one record button"])

        // Round-trip Codable preserves notes & versions.
        let encoded = try JSONEncoder().encode(summary)
        let decoded = try JSONDecoder().decode(KotoMeetingSummary.self, from: encoded)
        XCTAssertEqual(decoded.notes.count, 2)
        XCTAssertEqual(decoded.versions.count, 2)
        XCTAssertEqual(decoded.activeVersionID, v1.id)

        // Legacy v0.6.0 JSON without takeaways/notes/versions still decodes cleanly.
        let legacyJSON = #"{"title":"Legacy","body":"Old body","todos":["A"],"segments":[],"roster":{"bindings":{}},"sent_receipts":[]}"#
        let legacy = try JSONDecoder().decode(KotoMeetingSummary.self, from: Data(legacyJSON.utf8))
        XCTAssertEqual(legacy.title, "Legacy")
        XCTAssertTrue(legacy.takeaways.isEmpty)
        XCTAssertTrue(legacy.notes.isEmpty)
        XCTAssertTrue(legacy.versions.isEmpty)

        // Recording a new version on a legacy unversioned summary snapshots v1 cleanly.
        var migrated = legacy
        let vNew = migrated.recordVersion(title: "Legacy v2", body: "Updated body")
        XCTAssertEqual(vNew.version, 2)
        XCTAssertEqual(migrated.versions.count, 2)
        XCTAssertEqual(migrated.versions[0].body, "Old body")

        // Confirmed=false is respected and multi-target receipts do not clobber each other.
        var roster = KotoSpeakerRoster()
        roster.bind(speakerID: "S01", displayName: "Draft", confirmed: false)
        XCTAssertEqual(roster.binding(for: "s1")?.confirmed, false)
        migrated.upsertReceipt(KotoMCPSentReceipt(connectorID: "notion", connectorName: "Notion", targetID: "p1", targetLabel: "Page 1"))
        migrated.upsertReceipt(KotoMCPSentReceipt(connectorID: "notion", connectorName: "Notion", targetID: "p2", targetLabel: "Page 2"))
        XCTAssertEqual(migrated.sentReceipts.count, 2)
        migrated.upsertReceipt(KotoMCPSentReceipt(connectorID: "notion", connectorName: "Notion", targetID: "p1", targetLabel: "Page 1 updated"))
        XCTAssertEqual(migrated.sentReceipts.count, 2)
        XCTAssertNil(legacy.activeVersionID)
    }
}
