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
}
