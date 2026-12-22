import Foundation

/// Cross-provider speaker identifier normalizer aligned with `kotocore/1`.
/// Unifies Soniox (`"1"`, `"2"`), MOSS-TD (`"S01"`, `"S02"`), OpenAI/AssemblyAI
/// (`"A"`, `"B"`), and pyannote (`"SPEAKER_00"`, `"SPEAKER_01"`) into canonical
/// `"s1"`, `"s2"`, … identifiers while preserving `"me"`.
public enum KotoSpeakerNormalizer {
    public static func normalize(_ raw: String) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return "" }

        let lower = trimmed.lowercased()
        if lower == "me" { return "me" }

        // Pyannote uppercase zero-based convention: "SPEAKER_00" -> "s1", "SPEAKER_01" -> "s2".
        if trimmed.hasPrefix("SPEAKER_") {
            let suffix = trimmed.dropFirst("SPEAKER_".count)
            if !suffix.isEmpty, suffix.allSatisfy(\.isNumber), let n = Int(suffix) {
                return "s\(n + 1)"
            }
        }

        // Generic "speaker_N" / "speaker N" (1-based; 0 maps to s1).
        for prefix in ["speaker_", "speaker-", "speaker "] {
            if lower.hasPrefix(prefix) {
                let suffix = lower.dropFirst(prefix.count)
                if !suffix.isEmpty, suffix.allSatisfy(\.isNumber), let n = Int(suffix) {
                    return "s\(max(1, n))"
                }
            }
        }

        // MOSS-TD / canonical "S01", "S1", "s1" (1-based; 0 maps to s1).
        if lower.hasPrefix("s"), lower.count > 1 {
            let suffix = lower.dropFirst()
            if suffix.allSatisfy(\.isNumber), let n = Int(suffix) {
                return "s\(max(1, n))"
            }
        }

        // Pure integer "1", "2" (Soniox; 0 maps to s1).
        if lower.allSatisfy(\.isNumber), let n = Int(lower) {
            return "s\(max(1, n))"
        }

        // Single ASCII letter "A".."Z" (OpenAI diarized_json / AssemblyAI).
        if trimmed.count == 1, let scalar = trimmed.uppercased().unicodeScalars.first,
           scalar.value >= 65 && scalar.value <= 90 {
            return "s\(Int(scalar.value - 64))"
        }

        return lower
    }

    /// Compact display badge for an unbound speaker ID (`"s1"` -> `"S1"`, `"me"` -> `"Me"`).
    public static func shortBadge(_ speakerID: String) -> String {
        let norm = normalize(speakerID)
        guard !norm.isEmpty else { return "" }
        if norm == "me" { return "Me" }
        if norm.hasPrefix("s"), norm.dropFirst().allSatisfy(\.isNumber) {
            return "S" + norm.dropFirst()
        }
        return speakerID.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// Deterministic visual rank for theme-free contrast hierarchy (`"me"` -> 0, `"s1"` -> 1, `"s2"` -> 2).
    public static func rank(_ speakerID: String) -> Int {
        let norm = normalize(speakerID)
        if norm == "me" { return 0 }
        if norm.hasPrefix("s"), let n = Int(norm.dropFirst()), n > 0 {
            return n
        }
        return 1
    }
}

/// Formatting helpers for meeting timelines.
public enum KotoTimelineFormat {
    public static func timestamp(ms: Int64) -> String {
        let total = max(0, Int(ms / 1000))
        let h = total / 3600
        let m = (total % 3600) / 60
        let s = total % 60
        if h > 0 {
            return String(format: "%d:%02d:%02d", h, m, s)
        }
        return String(format: "%02d:%02d", m, s)
    }
}

/// One timed, speaker-attributed unit on a session timeline (`kotocore/1` Segment wire-compatible).
public struct KotoSpeakerSegment: Codable, Hashable, Sendable, Identifiable {
    public var id: String
    public var speaker: String
    public var startMs: Int64
    public var endMs: Int64
    public var text: String
    public var revisedText: String?
    public var isFinal: Bool
    public var committed: Bool

    public init(
        id: String = UUID().uuidString,
        speaker: String = "",
        startMs: Int64 = 0,
        endMs: Int64 = 0,
        text: String,
        revisedText: String? = nil,
        isFinal: Bool = true,
        committed: Bool = false
    ) {
        self.id = id
        self.speaker = KotoSpeakerNormalizer.normalize(speaker)
        self.startMs = max(0, startMs)
        self.endMs = max(self.startMs, endMs)
        self.text = text
        self.revisedText = revisedText
        self.isFinal = isFinal
        self.committed = committed
    }

    public var displayText: String {
        if let revised = revisedText, !revised.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return revised
        }
        return text
    }

    public var formattedTimestamp: String {
        KotoTimelineFormat.timestamp(ms: startMs)
    }

    enum CodingKeys: String, CodingKey {
        case id
        case speaker
        case startMs = "start_ms"
        case endMs = "end_ms"
        case text
        case revisedText = "revised_text"
        case isFinal = "final"
        case committed
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        self.id = try c.decodeIfPresent(String.self, forKey: .id) ?? UUID().uuidString
        let rawSpeaker = try c.decodeIfPresent(String.self, forKey: .speaker) ?? ""
        self.speaker = KotoSpeakerNormalizer.normalize(rawSpeaker)
        self.startMs = max(0, try c.decodeIfPresent(Int64.self, forKey: .startMs) ?? 0)
        self.endMs = max(self.startMs, try c.decodeIfPresent(Int64.self, forKey: .endMs) ?? self.startMs)
        self.text = try c.decodeIfPresent(String.self, forKey: .text) ?? ""
        self.revisedText = try c.decodeIfPresent(String.self, forKey: .revisedText)
        self.isFinal = try c.decodeIfPresent(Bool.self, forKey: .isFinal) ?? true
        self.committed = try c.decodeIfPresent(Bool.self, forKey: .committed) ?? false
    }
}

/// Decouples opaque diarization IDs (`"s1"`, `"s2"`) from human-confirmed display names.
/// Invariant (mirrored from `pkg/kotocore/speaker.go`): AI suggestions NEVER overwrite
/// a human-confirmed binding.
public struct KotoSpeakerBinding: Codable, Hashable, Sendable {
    public var speakerID: String
    public var displayName: String
    public var suggestedName: String
    public var confidence: Double
    public var confirmed: Bool
    public var remember: Bool
    public var updatedAtMs: Int64

    public init(
        speakerID: String,
        displayName: String = "",
        suggestedName: String = "",
        confidence: Double = 0,
        confirmed: Bool = false,
        remember: Bool = false,
        updatedAtMs: Int64 = Int64(Date().timeIntervalSince1970 * 1000)
    ) {
        self.speakerID = KotoSpeakerNormalizer.normalize(speakerID)
        self.displayName = displayName
        self.suggestedName = suggestedName
        self.confidence = confidence
        self.confirmed = confirmed
        self.remember = remember
        self.updatedAtMs = updatedAtMs
    }

    enum CodingKeys: String, CodingKey {
        case speakerID = "speaker_id"
        case displayName = "display_name"
        case suggestedName = "suggested_name"
        case confidence
        case confirmed
        case remember
        case updatedAtMs = "updated_at_ms"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        self.speakerID = KotoSpeakerNormalizer.normalize(try c.decodeIfPresent(String.self, forKey: .speakerID) ?? "")
        self.displayName = try c.decodeIfPresent(String.self, forKey: .displayName) ?? ""
        self.suggestedName = try c.decodeIfPresent(String.self, forKey: .suggestedName) ?? ""
        self.confidence = try c.decodeIfPresent(Double.self, forKey: .confidence) ?? 0
        self.confirmed = try c.decodeIfPresent(Bool.self, forKey: .confirmed) ?? false
        self.remember = try c.decodeIfPresent(Bool.self, forKey: .remember) ?? false
        self.updatedAtMs = try c.decodeIfPresent(Int64.self, forKey: .updatedAtMs) ?? 0
    }
}

/// Pure-Swift session speaker roster enforcing `kotocore/1` speaker binding invariants.
public struct KotoSpeakerRoster: Codable, Hashable, Sendable {
    public private(set) var bindings: [String: KotoSpeakerBinding]

    public init(bindings: [String: KotoSpeakerBinding] = [:]) {
        var normalized: [String: KotoSpeakerBinding] = [:]
        for (k, v) in bindings {
            let key = KotoSpeakerNormalizer.normalize(k)
            guard !key.isEmpty else { continue }
            var copy = v
            copy.speakerID = key
            normalized[key] = copy
        }
        self.bindings = normalized
    }

    public mutating func suggest(speakerID: String, name: String, confidence: Double = 0) {
        let key = KotoSpeakerNormalizer.normalize(speakerID)
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !key.isEmpty, !trimmed.isEmpty else { return }
        if let existing = bindings[key], existing.confirmed {
            // Human-confirmed identity is authoritative; never overwrite.
            return
        }
        let existingDisplay = bindings[key]?.displayName ?? ""
        bindings[key] = KotoSpeakerBinding(
            speakerID: key,
            displayName: existingDisplay,
            suggestedName: trimmed,
            confidence: confidence,
            confirmed: false
        )
    }

    public mutating func bind(speakerID: String, displayName: String, confirmed: Bool = true, remember: Bool = false) {
        let key = KotoSpeakerNormalizer.normalize(speakerID)
        let trimmed = displayName.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !key.isEmpty, !trimmed.isEmpty else { return }
        let prev = bindings[key]
        bindings[key] = KotoSpeakerBinding(
            speakerID: key,
            displayName: trimmed,
            suggestedName: prev?.suggestedName ?? "",
            confidence: prev?.confidence ?? 0,
            confirmed: confirmed,
            remember: remember
        )
    }

    public func binding(for speakerID: String) -> KotoSpeakerBinding? {
        bindings[KotoSpeakerNormalizer.normalize(speakerID)]
    }

    public func displayLabel(for speakerID: String) -> String {
        let key = KotoSpeakerNormalizer.normalize(speakerID)
        guard !key.isEmpty else { return "" }
        if let b = bindings[key], b.confirmed, !b.displayName.isEmpty {
            return b.displayName
        }
        return KotoSpeakerNormalizer.shortBadge(key)
    }

    /// Plain dictionary of confirmed speaker display names keyed by canonical speaker ID.
    public var confirmedNames: [String: String] {
        var out: [String: String] = [:]
        for (k, v) in bindings where v.confirmed && !v.displayName.isEmpty {
            out[k] = v.displayName
        }
        return out
    }
}

/// Thresholds for single-entry voice apps that seamlessly handle both short notes
/// and multi-speaker meetings without forcing a pre-recording mode switch.
public struct KotoAdaptiveTimelinePolicy: Equatable, Sendable {
    public var multiSpeakerThreshold: Int
    public var livePrePolishMaxSeconds: Double
    public var autoSummaryMinSeconds: Double

    public init(
        multiSpeakerThreshold: Int = 2,
        livePrePolishMaxSeconds: Double = 60,
        autoSummaryMinSeconds: Double = 120
    ) {
        self.multiSpeakerThreshold = max(2, multiSpeakerThreshold)
        self.livePrePolishMaxSeconds = max(0, livePrePolishMaxSeconds)
        self.autoSummaryMinSeconds = max(0, autoSummaryMinSeconds)
    }

    public static let `default` = KotoAdaptiveTimelinePolicy()
}

/// Pure-Swift adaptive timeline & turn-coalescing helpers shared across Apple hosts.
public enum KotoAdaptiveTimeline {
    /// Returns distinct canonical speaker IDs in order of first appearance.
    public static func distinctSpeakerIDs(in segments: [KotoSpeakerSegment]) -> [String] {
        var seen = Set<String>()
        var ordered: [String] = []
        for seg in segments {
            let norm = KotoSpeakerNormalizer.normalize(seg.speaker)
            guard !norm.isEmpty else { continue }
            if seen.insert(norm).inserted {
                ordered.append(norm)
            }
        }
        return ordered
    }

    /// Hides speaker badges during single-speaker dictation; reveals automatically
    /// once `policy.multiSpeakerThreshold` (default 2) distinct speakers are present.
    public static func shouldShowSpeakerBadges(
        for segments: [KotoSpeakerSegment],
        policy: KotoAdaptiveTimelinePolicy = .default
    ) -> Bool {
        distinctSpeakerIDs(in: segments).count >= policy.multiSpeakerThreshold
    }

    /// Disables high-frequency speculative pre-polish on long or multi-speaker sessions
    /// to avoid burning LLM tokens before meeting finalization.
    public static func shouldDisableLivePrePolish(
        elapsedSeconds: Double,
        speakerCount: Int,
        policy: KotoAdaptiveTimelinePolicy = .default
    ) -> Bool {
        elapsedSeconds > policy.livePrePolishMaxSeconds || speakerCount >= policy.multiSpeakerThreshold
    }

    /// Determines whether a completed recording should automatically generate a meeting summary.
    public static func shouldAutoSummarize(
        durationSeconds: Double,
        speakerCount: Int,
        policy: KotoAdaptiveTimelinePolicy = .default
    ) -> Bool {
        durationSeconds >= policy.autoSummaryMinSeconds || speakerCount >= policy.multiSpeakerThreshold
    }

    /// Multi-signal auto-summary policy that avoids short background-noise false positives
    /// while catching sustained solo/non-diarized sessions and explicitly bookmarked recordings.
    public static func shouldAutoSummarize(
        durationSeconds: Double,
        segments: [KotoSpeakerSegment],
        transcript: String = "",
        noteCount: Int = 0,
        policy: KotoAdaptiveTimelinePolicy = .default
    ) -> Bool {
        let combinedText: String
        if !segments.isEmpty {
            combinedText = segments.map(\.displayText).joined(separator: " ")
        } else {
            combinedText = transcript
        }
        let totalUnits = textUnitCount(combinedText)

        // Explicit user bookmark/note lowers the threshold to 30 units.
        if noteCount > 0 && totalUnits >= 30 {
            return true
        }
        // Noise/pocket-silence guard.
        guard totalUnits >= 40 else { return false }

        // Qualified multi-speaker exchange: >= 30s and >= 2 speakers with >= 2 turns or >= 12 units each.
        if durationSeconds >= 30.0 {
            var turnsBySpeaker: [String: Int] = [:]
            var unitsBySpeaker: [String: Int] = [:]
            for seg in segments {
                let spk = KotoSpeakerNormalizer.normalize(seg.speaker)
                guard !spk.isEmpty else { continue }
                let u = textUnitCount(seg.displayText)
                guard u > 0 else { continue }
                turnsBySpeaker[spk, default: 0] += 1
                unitsBySpeaker[spk, default: 0] += u
            }
            let qualified = turnsBySpeaker.keys.filter { spk in
                (turnsBySpeaker[spk] ?? 0) >= 2 || (unitsBySpeaker[spk] ?? 0) >= 12
            }.count
            if qualified >= policy.multiSpeakerThreshold {
                return true
            }
        }

        // Sustained session (including non-diarized local ASR): >= 90s and >= 120 units.
        if durationSeconds >= 90.0 && totalUnits >= 120 {
            return true
        }
        return false
    }

    /// Counts mixed CJK characters (1 unit each) + non-CJK whitespace-delimited words (1 unit each).
    public static func textUnitCount(_ text: String) -> Int {
        var units = 0
        var inWord = false
        for scalar in text.unicodeScalars {
            if isCJK(scalar) {
                if inWord {
                    units += 1
                    inWord = false
                }
                units += 1
            } else if CharacterSet.alphanumerics.contains(scalar) {
                inWord = true
            } else if inWord {
                units += 1
                inWord = false
            }
        }
        if inWord {
            units += 1
        }
        return units
    }

    /// Merges adjacent segments spoken by the same canonical speaker into clean turns.
    public static func coalesce(_ segments: [KotoSpeakerSegment]) -> [KotoSpeakerSegment] {
        var out: [KotoSpeakerSegment] = []
        for raw in segments {
            let trimmed = raw.displayText.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty else { continue }
            let speaker = KotoSpeakerNormalizer.normalize(raw.speaker)
            if var last = out.last, last.speaker == speaker {
                last.endMs = max(last.endMs, raw.endMs)
                last.text = joinTurnText(last.text, trimmed)
                last.revisedText = nil
                last.isFinal = last.isFinal && raw.isFinal
                last.committed = last.committed && raw.committed
                out[out.count - 1] = last
            } else {
                out.append(KotoSpeakerSegment(
                    id: raw.id,
                    speaker: speaker,
                    startMs: raw.startMs,
                    endMs: raw.endMs,
                    text: trimmed,
                    revisedText: nil,
                    isFinal: raw.isFinal,
                    committed: raw.committed
                ))
            }
        }
        return out
    }

    /// Formats segments into readable plain text for copy/share/export.
    public static func plainTranscript(
        _ segments: [KotoSpeakerSegment],
        roster: KotoSpeakerRoster = KotoSpeakerRoster(),
        includeSpeakers: Bool? = nil
    ) -> String {
        let merged = coalesce(segments)
        guard !merged.isEmpty else { return "" }
        let showSpeakers = includeSpeakers ?? shouldShowSpeakerBadges(for: merged)
        if !showSpeakers {
            return merged.map(\.displayText).joined(separator: "\n")
        }
        return merged.map { seg in
            let label = roster.displayLabel(for: seg.speaker)
            let prefix = label.isEmpty ? "(\(seg.formattedTimestamp))" : "\(label) (\(seg.formattedTimestamp))"
            return "\(prefix): \(seg.displayText)"
        }.joined(separator: "\n")
    }

    private static func joinTurnText(_ left: String, _ right: String) -> String {
        guard !left.isEmpty else { return right }
        guard !right.isEmpty else { return left }
        let lastScalar = left.unicodeScalars.last!
        let firstScalar = right.unicodeScalars.first!
        if isCJK(lastScalar) || isCJK(firstScalar) || isLeadingPunct(firstScalar) {
            return left + right
        }
        return left + " " + right
    }

    private static func isCJK(_ s: UnicodeScalar) -> Bool {
        switch s.value {
        case 0x3000...0x303F, // CJK punctuation
             0x3040...0x30FF, // Hiragana / Katakana
             0x3400...0x4DBF, // CJK Ext A
             0x4E00...0x9FFF, // CJK Unified
             0xAC00...0xD7AF, // Hangul
             0xFF00...0xFFEF: // Fullwidth forms
            return true
        default:
            return false
        }
    }

    private static func isLeadingPunct(_ s: UnicodeScalar) -> Bool {
        switch s {
        case ".", ",", "!", "?", ";", ":", ")", "]", "}", "%":
            return true
        default:
            return false
        }
    }
}

/// A timestamped bookmark or quick note captured during a recording to anchor summaries.
public struct KotoSessionNote: Codable, Hashable, Sendable, Identifiable {
    public enum Kind: String, Codable, Sendable {
        case bookmark
        case note
    }

    public var id: String
    public var timestampMs: Int64
    public var kind: Kind
    public var text: String
    public var anchorSegmentID: String?

    public init(
        id: String = UUID().uuidString,
        timestampMs: Int64,
        kind: Kind = .bookmark,
        text: String = "",
        anchorSegmentID: String? = nil
    ) {
        self.id = id
        self.timestampMs = max(0, timestampMs)
        self.kind = kind
        self.text = text
        self.anchorSegmentID = anchorSegmentID
    }

    public var formattedTimestamp: String {
        KotoTimelineFormat.timestamp(ms: timestampMs)
    }

    enum CodingKeys: String, CodingKey {
        case id
        case timestampMs = "timestamp_ms"
        case kind
        case text
        case anchorSegmentID = "anchor_segment_id"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        self.id = try c.decodeIfPresent(String.self, forKey: .id) ?? UUID().uuidString
        self.timestampMs = max(0, try c.decodeIfPresent(Int64.self, forKey: .timestampMs) ?? 0)
        self.kind = try c.decodeIfPresent(Kind.self, forKey: .kind) ?? .bookmark
        self.text = try c.decodeIfPresent(String.self, forKey: .text) ?? ""
        self.anchorSegmentID = try c.decodeIfPresent(String.self, forKey: .anchorSegmentID)
    }
}

/// Immutable version snapshot of a generated summary so users can regenerate with a different
/// template, model, or steering instruction and compare or roll back losslessly.
public struct KotoSummaryVersion: Codable, Hashable, Sendable, Identifiable {
    public var id: String
    public var version: Int
    public var title: String
    public var body: String
    public var takeaways: [String]
    public var todos: [String]
    public var templateID: String
    public var modelLabel: String
    public var instruction: String
    public var createdAt: Date

    public init(
        id: String = UUID().uuidString,
        version: Int = 1,
        title: String = "",
        body: String = "",
        takeaways: [String] = [],
        todos: [String] = [],
        templateID: String = "default",
        modelLabel: String = "",
        instruction: String = "",
        createdAt: Date = Date()
    ) {
        self.id = id
        self.version = max(1, version)
        self.title = title
        self.body = body
        self.takeaways = takeaways
        self.todos = todos
        self.templateID = templateID
        self.modelLabel = modelLabel
        self.instruction = instruction
        self.createdAt = createdAt
    }

    enum CodingKeys: String, CodingKey {
        case id
        case version
        case title
        case body
        case takeaways
        case todos
        case templateID = "template_id"
        case modelLabel = "model_label"
        case instruction
        case createdAt = "created_at"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        self.id = try c.decodeIfPresent(String.self, forKey: .id) ?? UUID().uuidString
        self.version = try c.decodeIfPresent(Int.self, forKey: .version) ?? 1
        self.title = try c.decodeIfPresent(String.self, forKey: .title) ?? ""
        self.body = try c.decodeIfPresent(String.self, forKey: .body) ?? ""
        self.takeaways = try c.decodeIfPresent([String].self, forKey: .takeaways) ?? []
        self.todos = try c.decodeIfPresent([String].self, forKey: .todos) ?? []
        self.templateID = try c.decodeIfPresent(String.self, forKey: .templateID) ?? "default"
        self.modelLabel = try c.decodeIfPresent(String.self, forKey: .modelLabel) ?? ""
        self.instruction = try c.decodeIfPresent(String.self, forKey: .instruction) ?? ""
        self.createdAt = try c.decodeIfPresent(Date.self, forKey: .createdAt) ?? Date()
    }
}

/// Structured meeting summary & diarized timeline artifact (`kotocore/1`-compatible).
public struct KotoMeetingSummary: Codable, Hashable, Sendable {
    public var title: String
    public var body: String
    public var takeaways: [String]
    public var todos: [String]
    public var generatedAt: Date?
    /// Optional diarization provenance label (e.g. `"moss-td"`, `"soniox"`).
    public var refinedBy: String?
    public var segments: [KotoSpeakerSegment]
    public var roster: KotoSpeakerRoster
    public var sentReceipts: [KotoMCPSentReceipt]
    public var notes: [KotoSessionNote]
    public var versions: [KotoSummaryVersion]
    public var activeVersionID: String?

    public init(
        title: String = "",
        body: String = "",
        takeaways: [String] = [],
        todos: [String] = [],
        generatedAt: Date? = nil,
        refinedBy: String? = nil,
        segments: [KotoSpeakerSegment] = [],
        roster: KotoSpeakerRoster = KotoSpeakerRoster(),
        sentReceipts: [KotoMCPSentReceipt] = [],
        notes: [KotoSessionNote] = [],
        versions: [KotoSummaryVersion] = [],
        activeVersionID: String? = nil
    ) {
        self.title = title
        self.body = body
        self.takeaways = takeaways
        self.todos = todos
        self.generatedAt = generatedAt
        self.refinedBy = refinedBy
        self.segments = segments
        self.roster = roster
        self.sentReceipts = sentReceipts
        self.notes = notes
        self.versions = versions
        self.activeVersionID = activeVersionID
    }

    /// True when the host UI should present the dual-tab Summary | Transcript view.
    public var hasMeetingView: Bool {
        !body.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            || !takeaways.isEmpty
            || !todos.isEmpty
            || KotoAdaptiveTimeline.shouldShowSpeakerBadges(for: segments)
    }

    public var speakerCount: Int {
        KotoAdaptiveTimeline.distinctSpeakerIDs(in: segments).count
    }

    /// Appends a new immutable summary version, makes it active, and updates top-level fields.
    @discardableResult
    public mutating func recordVersion(
        title: String,
        body: String,
        takeaways: [String] = [],
        todos: [String] = [],
        templateID: String = "default",
        modelLabel: String = "",
        instruction: String = "",
        createdAt: Date = Date(),
        maxVersions: Int = 5
    ) -> KotoSummaryVersion {
        // Preserve legacy unversioned summary text as v1 before recording a new version.
        if versions.isEmpty {
            let legacyHasContent = !self.body.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                || !self.takeaways.isEmpty
                || !self.todos.isEmpty
            if legacyHasContent {
                versions.append(
                    KotoSummaryVersion(
                        version: 1,
                        title: self.title,
                        body: self.body,
                        takeaways: self.takeaways,
                        todos: self.todos,
                        createdAt: self.generatedAt ?? createdAt
                    )
                )
            }
        }
        let nextNum = (versions.map(\.version).max() ?? 0) + 1
        let snap = KotoSummaryVersion(
            version: nextNum,
            title: title,
            body: body,
            takeaways: takeaways,
            todos: todos,
            templateID: templateID,
            modelLabel: modelLabel,
            instruction: instruction,
            createdAt: createdAt
        )
        versions.append(snap)
        if maxVersions > 0 && versions.count > maxVersions {
            versions.removeFirst(versions.count - maxVersions)
        }
        self.title = snap.title
        self.body = snap.body
        self.takeaways = snap.takeaways
        self.todos = snap.todos
        self.generatedAt = snap.createdAt
        self.activeVersionID = snap.id
        return snap
    }

    /// Switches the active displayed summary to an earlier saved version without deleting newer ones.
    @discardableResult
    public mutating func selectVersion(id: String) -> Bool {
        guard let snap = versions.first(where: { $0.id == id }) else { return false }
        self.title = snap.title
        self.body = snap.body
        self.takeaways = snap.takeaways
        self.todos = snap.todos
        self.generatedAt = snap.createdAt
        self.activeVersionID = snap.id
        return true
    }

    /// Upserts a sent receipt keyed by `(connectorID, targetID, toolName)` so sending to
    /// multiple pages/tools on the same connector preserves distinct provenance chips.
    public mutating func upsertReceipt(_ receipt: KotoMCPSentReceipt) {
        let targetKey = receipt.targetID ?? ""
        let toolKey = receipt.toolName ?? ""
        sentReceipts.removeAll { existing in
            existing.connectorID == receipt.connectorID
                && (existing.targetID ?? "") == targetKey
                && (existing.toolName ?? "") == toolKey
        }
        sentReceipts.append(receipt)
    }

    public func markdownSummary() -> String {
        var parts: [String] = []
        let cleanTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanTitle.isEmpty {
            parts.append("# \(cleanTitle)")
        }
        let cleanBody = body.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanBody.isEmpty {
            parts.append(cleanBody)
        }
        let cleanTakeaways = takeaways
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        if !cleanTakeaways.isEmpty {
            parts.append(cleanTakeaways.map { "- \($0)" }.joined(separator: "\n"))
        }
        let cleanTodos = todos
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        if !cleanTodos.isEmpty {
            let bullets = cleanTodos.map { "- [ ] \($0)" }.joined(separator: "\n")
            parts.append(bullets)
        }
        return parts.joined(separator: "\n\n")
    }

    enum CodingKeys: String, CodingKey {
        case title
        case body
        case takeaways
        case todos
        case generatedAt = "generated_at"
        case refinedBy = "refined_by"
        case segments
        case roster
        case sentReceipts = "sent_receipts"
        case notes
        case versions
        case activeVersionID = "active_version_id"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        self.title = try c.decodeIfPresent(String.self, forKey: .title) ?? ""
        self.body = try c.decodeIfPresent(String.self, forKey: .body) ?? ""
        self.takeaways = try c.decodeIfPresent([String].self, forKey: .takeaways) ?? []
        self.todos = try c.decodeIfPresent([String].self, forKey: .todos) ?? []
        self.generatedAt = try c.decodeIfPresent(Date.self, forKey: .generatedAt)
        self.refinedBy = try c.decodeIfPresent(String.self, forKey: .refinedBy)
        self.segments = try c.decodeIfPresent([KotoSpeakerSegment].self, forKey: .segments) ?? []
        self.roster = try c.decodeIfPresent(KotoSpeakerRoster.self, forKey: .roster) ?? KotoSpeakerRoster()
        self.sentReceipts = try c.decodeIfPresent([KotoMCPSentReceipt].self, forKey: .sentReceipts) ?? []
        self.notes = try c.decodeIfPresent([KotoSessionNote].self, forKey: .notes) ?? []
        self.versions = try c.decodeIfPresent([KotoSummaryVersion].self, forKey: .versions) ?? []
        self.activeVersionID = try c.decodeIfPresent(String.self, forKey: .activeVersionID)
    }
}
