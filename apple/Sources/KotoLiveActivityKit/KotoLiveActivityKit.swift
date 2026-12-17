import Foundation

/// Minimal, zero-UI, zero-Go snapshot payload carried into iOS Live Activities
/// (Dynamic Island + Lock Screen) or macOS menu-bar status surfaces.
///
/// IMPORTANT: This module intentionally has ZERO dependency on the Go runtime
/// so Widget Extensions stay well under Apple's ~30 MB Jetsam memory ceiling.
public struct KotoLiveState: Codable, Hashable, Sendable {
    public var state: String          // "ready" | "active" | "paused" | "finishing" | "done"
    public var stage: String          // optional substage, e.g. "summary"
    public var controlMode: String    // "passive" | "agent_auto" | "human_translated" | "human_direct"
    public var elapsedSeconds: Int
    /// Optional start timestamp enabling SwiftUI `Text(startedAt, style: .timer)`
    /// in Widget Extensions with 0 IPC updates while recording.
    public var startedAt: Date?
    public var primaryLine: String    // host-chosen headline (e.g. latest transcript / translation)
    public var secondaryLine: String  // host-chosen subtitle (e.g. original text / speaker)
    public var progress: Double       // 0.0 ... 1.0

    public init(
        state: String = "active",
        stage: String = "",
        controlMode: String = "passive",
        elapsedSeconds: Int = 0,
        startedAt: Date? = nil,
        primaryLine: String = "",
        secondaryLine: String = "",
        progress: Double = 0
    ) {
        self.state = state
        self.stage = stage
        self.controlMode = controlMode
        self.elapsedSeconds = elapsedSeconds
        self.startedAt = startedAt
        self.primaryLine = primaryLine
        self.secondaryLine = secondaryLine
        self.progress = progress
    }

    enum CodingKeys: String, CodingKey {
        case state, stage, controlMode, elapsedSeconds, startedAt, primaryLine, secondaryLine, progress
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        self.state = try c.decodeIfPresent(String.self, forKey: .state) ?? "active"
        self.stage = try c.decodeIfPresent(String.self, forKey: .stage) ?? ""
        self.controlMode = try c.decodeIfPresent(String.self, forKey: .controlMode) ?? "passive"
        self.elapsedSeconds = try c.decodeIfPresent(Int.self, forKey: .elapsedSeconds) ?? 0
        self.startedAt = try c.decodeIfPresent(Date.self, forKey: .startedAt)
        self.primaryLine = try c.decodeIfPresent(String.self, forKey: .primaryLine) ?? ""
        self.secondaryLine = try c.decodeIfPresent(String.self, forKey: .secondaryLine) ?? ""
        self.progress = try c.decodeIfPresent(Double.self, forKey: .progress) ?? 0
    }
}

/// Deterministic rate-limiter for Live Activity pushes.
/// Apple throttles rapid ActivityKit updates; this coalesces rapid caption ticks
/// while always letting state transitions (pause/finish/mode change) pass immediately.
public final class LiveActivityThrottle: @unchecked Sendable {
    public let minIntervalSeconds: TimeInterval
    private let lock = NSLock()
    private var lastSentAt: TimeInterval = -1e9
    private var lastState: KotoLiveState?

    public init(minIntervalSeconds: TimeInterval = 0.75) {
        self.minIntervalSeconds = max(0, minIntervalSeconds)
    }

    /// Returns true if [next] should be pushed to ActivityKit at [nowSeconds].
    public func shouldEmit(_ next: KotoLiveState, nowSeconds: TimeInterval) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        if let prev = lastState {
            if prev == next {
                return false
            }
            let criticalChange =
                prev.state != next.state ||
                prev.stage != next.stage ||
                prev.controlMode != next.controlMode ||
                prev.startedAt != next.startedAt
            if !criticalChange && (nowSeconds - lastSentAt) < minIntervalSeconds {
                return false
            }
        }
        lastState = next
        lastSentAt = nowSeconds
        return true
    }

    public func reset() {
        lock.lock()
        lastState = nil
        lastSentAt = -1e9
        lock.unlock()
    }
}

#if canImport(ActivityKit) && os(iOS)
import ActivityKit

/// Generic, unstyled ActivityAttributes contract.
/// Host apps define their own SwiftUI Widget view using these attributes with
/// 100% control over typography, colors, and layout.
@available(iOS 16.2, *)
public struct KotoSessionAttributes: ActivityAttributes {
    public typealias ContentState = KotoLiveState

    public var sessionId: String
    public var title: String

    public init(sessionId: String, title: String) {
        self.sessionId = sessionId
        self.title = title
    }
}

/// Headless ActivityKit controller (start / throttled update / end).
@available(iOS 16.2, *)
public final class KotoLiveActivityController {
    private let throttle: LiveActivityThrottle
    private var activity: Activity<KotoSessionAttributes>?

    public init(minUpdateInterval: TimeInterval = 0.75) {
        self.throttle = LiveActivityThrottle(minIntervalSeconds: minUpdateInterval)
    }

    public var isSupported: Bool {
        ActivityAuthorizationInfo().areActivitiesEnabled
    }

    public var isActive: Bool {
        activity != nil
    }

    /// Re-attaches to an already-running `KotoSessionAttributes` Live Activity
    /// (e.g. after app relaunch) so the host never spawns duplicate Dynamic Islands.
    @discardableResult
    public func adoptExistingIfPresent(sessionId: String? = nil) -> Bool {
        if activity != nil { return true }
        let existing = Activity<KotoSessionAttributes>.activities.first { act in
            guard let sessionId, !sessionId.isEmpty else { return true }
            return act.attributes.sessionId == sessionId
        }
        guard let existing else { return false }
        activity = existing
        return true
    }

    @discardableResult
    public func start(sessionId: String, title: String, initial: KotoLiveState, staleAfter: TimeInterval? = 300) throws -> Bool {
        guard isSupported else { return false }
        throttle.reset()
        let attrs = KotoSessionAttributes(sessionId: sessionId, title: title)
        let stale = staleAfter.map { Date().addingTimeInterval($0) }
        let content = ActivityContent(state: initial, staleDate: stale)
        activity = try Activity.request(attributes: attrs, content: content, pushType: nil)
        _ = throttle.shouldEmit(initial, nowSeconds: Date().timeIntervalSinceReferenceDate)
        return true
    }

    /// Updates an existing Live Activity (including adopted ones) or starts a new one when in foreground.
    @discardableResult
    public func startOrUpdate(sessionId: String, title: String, state: KotoLiveState, staleAfter: TimeInterval? = 300) throws -> Bool {
        if adoptExistingIfPresent(sessionId: sessionId) {
            update(state, staleAfter: staleAfter)
            return true
        }
        return try start(sessionId: sessionId, title: title, initial: state, staleAfter: staleAfter)
    }

    public func update(_ state: KotoLiveState, staleAfter: TimeInterval? = 300) {
        guard let act = activity else { return }
        let now = Date().timeIntervalSinceReferenceDate
        guard throttle.shouldEmit(state, nowSeconds: now) else { return }
        let stale = staleAfter.map { Date().addingTimeInterval($0) }
        let content = ActivityContent(state: state, staleDate: stale)
        Task { await act.update(content) }
    }

    public func end(finalState: KotoLiveState? = nil) {
        guard let act = activity else { return }
        activity = nil
        throttle.reset()
        let content = finalState.map { ActivityContent(state: $0, staleDate: nil) }
        Task { await act.end(content, dismissalPolicy: .immediate) }
    }
}
#endif
