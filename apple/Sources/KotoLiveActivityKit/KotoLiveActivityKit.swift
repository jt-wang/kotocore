import Foundation

/// Minimal, zero-UI, zero-Go snapshot payload carried into iOS Live Activities
/// (Dynamic Island + Lock Screen) or macOS menu-bar status surfaces.
///
/// IMPORTANT: This module intentionally has ZERO dependency on the Go runtime
/// so Widget Extensions stay well under Apple's ~30 MB Jetsam memory ceiling.
public struct KotoLiveState: Codable, Hashable, Sendable {
    public var state: String          // "ready" | "active" | "paused" | "interrupted" | "finishing" | "done"
    public var stage: String          // optional substage, e.g. "transcribe:stream" | "transcribe:batch"
    public var controlMode: String    // "passive" | "live" | "ambient" | "agent_auto" | "human_translated"
    public var elapsedSeconds: Int
    /// Optional start timestamp enabling SwiftUI `Text(startedAt, style: .timer)`
    /// in Widget Extensions with 0 IPC updates while recording.
    public var startedAt: Date?
    public var primaryLine: String    // host-chosen headline (e.g. latest finalized caption)
    public var secondaryLine: String  // host-chosen subtitle (e.g. speaker badge / mic source)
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

    public static let maxLineBytes = 1024

    /// Returns a copy with `primaryLine` and `secondaryLine` clamped cleanly on UTF-8 boundaries
    /// so ActivityKit JSON payloads stay safely under Apple's 4 KB ceiling.
    public func clampedToBudget(maxPrimaryBytes: Int = KotoLiveState.maxLineBytes, maxSecondaryBytes: Int = 512) -> KotoLiveState {
        var copy = self
        copy.primaryLine = Self.clampUTF8(copy.primaryLine, maxBytes: maxPrimaryBytes)
        copy.secondaryLine = Self.clampUTF8(copy.secondaryLine, maxBytes: maxSecondaryBytes)
        return copy
    }

    private static func clampUTF8(_ value: String, maxBytes: Int) -> String {
        guard maxBytes > 0, value.utf8.count > maxBytes else { return value }
        var out = ""
        var used = 0
        for ch in value {
            let cost = String(ch).utf8.count
            if used + cost > maxBytes { break }
            out.append(ch)
            used += cost
        }
        return out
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

/// Deterministic leading+trailing rate-limiter for Live Activity pushes.
/// Apple throttles rapid ActivityKit updates; this coalesces rapid caption ticks,
/// lets discrete state transitions bypass immediately, and preserves the latest
/// suppressed snapshot so a trailing-edge flush never drops the final sentence.
public final class LiveActivityThrottle: @unchecked Sendable {
    public let minIntervalSeconds: TimeInterval
    private let lock = NSLock()
    private var lastSentAt: TimeInterval = -1e9
    private var lastState: KotoLiveState?
    private var pendingState: KotoLiveState?

    public init(minIntervalSeconds: TimeInterval = 1.5) {
        self.minIntervalSeconds = max(0, minIntervalSeconds)
    }

    /// Decision returned by `evaluate(_:nowSeconds:)`.
    public enum Decision: Equatable, Sendable {
        case emitNow
        case suppress
        case deferTrailing(delaySeconds: TimeInterval)
    }

    /// Evaluates whether [next] should emit immediately, be ignored as a duplicate,
    /// or be held for a trailing-edge flush after `delaySeconds`.
    public func evaluate(_ next: KotoLiveState, nowSeconds: TimeInterval, intervalOverride: TimeInterval? = nil) -> Decision {
        lock.lock()
        defer { lock.unlock() }
        let interval = max(0, intervalOverride ?? minIntervalSeconds)
        if let prev = lastState {
            if prev == next && pendingState == nil {
                return .suppress
            }
            let criticalChange =
                prev.state != next.state ||
                prev.stage != next.stage ||
                prev.controlMode != next.controlMode ||
                prev.startedAt != next.startedAt
            let elapsed = nowSeconds - lastSentAt
            if !criticalChange && elapsed < interval {
                if let pending = pendingState, pending == next {
                    return .suppress
                }
                pendingState = next
                return .deferTrailing(delaySeconds: max(0.05, interval - elapsed))
            }
        }
        lastState = next
        lastSentAt = nowSeconds
        pendingState = nil
        return .emitNow
    }

    /// Backward-compatible boolean helper.
    public func shouldEmit(_ next: KotoLiveState, nowSeconds: TimeInterval) -> Bool {
        evaluate(next, nowSeconds: nowSeconds) == .emitNow
    }

    /// Consumes any trailing-edge pending snapshot once the cooldown window elapses.
    public func consumePending(nowSeconds: TimeInterval) -> KotoLiveState? {
        lock.lock()
        defer { lock.unlock() }
        guard let pending = pendingState else { return nil }
        pendingState = nil
        if pending == lastState {
            return nil
        }
        lastState = pending
        lastSentAt = nowSeconds
        return pending
    }

    public func reset() {
        lock.lock()
        lastState = nil
        pendingState = nil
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

/// Headless ActivityKit controller (start / leading+trailing coalesced update / end / orphan sweep).
/// Serializes async ActivityKit operations on `@MainActor` so rapid updates and endings never reorder.
@available(iOS 16.2, *)
@MainActor
public final class KotoLiveActivityController {
    private let throttle: LiveActivityThrottle
    private var activity: Activity<KotoSessionAttributes>?
    private var trailingTask: Task<Void, Never>?
    private var operationTail: Task<Void, Never>?

    public init(minUpdateInterval: TimeInterval = 1.5) {
        self.throttle = LiveActivityThrottle(minIntervalSeconds: minUpdateInterval)
    }

    private func enqueue(_ work: @escaping @Sendable () async -> Void) {
        let prev = operationTail
        operationTail = Task {
            _ = await prev?.value
            await work()
        }
    }

    public var isSupported: Bool {
        ActivityAuthorizationInfo().areActivitiesEnabled
    }

    public var isActive: Bool {
        guard let activity else { return false }
        return activity.activityState == .active
    }

    /// Ends any orphaned `KotoSessionAttributes` Live Activities left behind by a prior crash/termination.
    public func endAllExisting(finalState: KotoLiveState? = nil) {
        trailingTask?.cancel()
        trailingTask = nil
        activity = nil
        throttle.reset()
        let content = finalState.map { ActivityContent(state: $0.clampedToBudget(), staleDate: nil) }
        let existingList = Activity<KotoSessionAttributes>.activities
        enqueue {
            for existing in existingList {
                await existing.end(content, dismissalPolicy: .immediate)
            }
        }
    }

    /// Re-attaches to an already-running `KotoSessionAttributes` Live Activity
    /// (e.g. after app relaunch) so the host never spawns duplicate Dynamic Islands.
    @discardableResult
    public func adoptExistingIfPresent(sessionId: String? = nil) -> Bool {
        if let current = activity {
            if current.activityState == .active {
                return true
            }
            activity = nil
            throttle.reset()
        }
        let existing = Activity<KotoSessionAttributes>.activities.first { act in
            guard act.activityState == .active else { return false }
            guard let sessionId, !sessionId.isEmpty else { return true }
            return act.attributes.sessionId == sessionId
        }
        guard let existing else { return false }
        activity = existing
        return true
    }

    @discardableResult
    public func start(sessionId: String, title: String, initial: KotoLiveState, staleAfter: TimeInterval? = 1800) throws -> Bool {
        guard isSupported else { return false }
        trailingTask?.cancel()
        trailingTask = nil
        if let previous = activity {
            activity = nil
            enqueue { await previous.end(nil, dismissalPolicy: .immediate) }
        }
        throttle.reset()
        let clamped = initial.clampedToBudget()
        let attrs = KotoSessionAttributes(sessionId: sessionId, title: title)
        let stale = staleAfter.map { Date().addingTimeInterval($0) }
        let content = ActivityContent(state: clamped, staleDate: stale)
        activity = try Activity.request(attributes: attrs, content: content, pushType: nil)
        _ = throttle.evaluate(clamped, nowSeconds: Date().timeIntervalSinceReferenceDate)
        return true
    }

    /// Updates an existing Live Activity (including adopted ones) or starts a new one when in foreground.
    @discardableResult
    public func startOrUpdate(
        sessionId: String,
        title: String,
        state: KotoLiveState,
        staleAfter: TimeInterval? = 1800,
        intervalOverride: TimeInterval? = nil
    ) throws -> Bool {
        if adoptExistingIfPresent(sessionId: sessionId) {
            update(state, staleAfter: staleAfter, intervalOverride: intervalOverride)
            return true
        }
        return try start(sessionId: sessionId, title: title, initial: state, staleAfter: staleAfter)
    }

    public func update(_ state: KotoLiveState, staleAfter: TimeInterval? = 1800, intervalOverride: TimeInterval? = nil) {
        guard let act = activity, act.activityState == .active else {
            activity = nil
            return
        }
        let clamped = state.clampedToBudget()
        let now = Date().timeIntervalSinceReferenceDate
        switch throttle.evaluate(clamped, nowSeconds: now, intervalOverride: intervalOverride) {
        case .emitNow:
            trailingTask?.cancel()
            trailingTask = nil
            let stale = staleAfter.map { Date().addingTimeInterval($0) }
            let content = ActivityContent(state: clamped, staleDate: stale)
            enqueue { await act.update(content) }
        case .suppress:
            break
        case .deferTrailing(let delay):
            trailingTask?.cancel()
            trailingTask = Task { @MainActor [weak self, weak act] in
                try? await Task.sleep(nanoseconds: UInt64(delay * 1_000_000_000))
                guard !Task.isCancelled, let self, let act, act.activityState == .active else { return }
                guard let flushed = self.throttle.consumePending(nowSeconds: Date().timeIntervalSinceReferenceDate) else {
                    return
                }
                let stale = staleAfter.map { Date().addingTimeInterval($0) }
                let content = ActivityContent(state: flushed.clampedToBudget(), staleDate: stale)
                self.enqueue { await act.update(content) }
            }
        }
    }

    public func end(finalState: KotoLiveState? = nil, dismissAfter: TimeInterval? = nil) {
        trailingTask?.cancel()
        trailingTask = nil
        guard let act = activity else { return }
        activity = nil
        throttle.reset()
        let content = finalState.map { ActivityContent(state: $0.clampedToBudget(), staleDate: nil) }
        let policy: ActivityUIDismissalPolicy = dismissAfter.map {
            .after(Date().addingTimeInterval($0))
        } ?? .immediate
        enqueue { await act.end(content, dismissalPolicy: policy) }
    }
}
#endif
