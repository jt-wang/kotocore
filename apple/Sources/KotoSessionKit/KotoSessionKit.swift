import Foundation

/// Headless continuity events emitted during long-running meetings/recordings
/// (interruption recovery, headset connect/disconnect, lifecycle transitions).
public enum KotoContinuityEvent: Equatable, Sendable {
    case started
    case paused(reason: String)
    case resumed
    case routeChanged(deviceName: String, isHeadset: Bool)
    case ended
}

/// Pure-Swift, theme-free continuity state machine shared across iOS & macOS.
/// Host apps plug in their own audio capture (AVAudioEngine, CoreAudio, BLE, etc.)
/// and react to deterministic pause/resume/route events.
public final class KotoSessionContinuity: @unchecked Sendable {
    public enum Phase: String, Equatable, Sendable {
        case idle
        case active
        case interrupted
        case paused
    }

    private let lock = NSLock()
    private var _phase: Phase = .idle
    private var _events: [KotoContinuityEvent] = []
    private var continuations: [UUID: AsyncStream<KotoContinuityEvent>.Continuation] = [:]

    public init() {}

    deinit {
        lock.lock()
        let targets = Array(continuations.values)
        continuations.removeAll()
        lock.unlock()
        for c in targets {
            c.finish()
        }
    }

    public var phase: Phase {
        lock.lock()
        defer { lock.unlock() }
        return _phase
    }

    public func events() -> AsyncStream<KotoContinuityEvent> {
        let id = UUID()
        return AsyncStream { continuation in
            lock.lock()
            continuations[id] = continuation
            lock.unlock()
            continuation.onTermination = { [weak self] _ in
                guard let self else { return }
                self.lock.lock()
                self.continuations.removeValue(forKey: id)
                self.lock.unlock()
            }
        }
    }

    public func beginSession() {
        transition(to: .active, emit: .started)
    }

    public func pauseSession(reason: String = "user_paused") {
        lock.lock()
        let wasActive = (_phase == .active)
        if wasActive { _phase = .paused }
        lock.unlock()
        if wasActive { broadcast(.paused(reason: reason)) }
    }

    public func resumeSession() {
        lock.lock()
        let canResume = (_phase == .paused || _phase == .interrupted)
        if canResume { _phase = .active }
        lock.unlock()
        if canResume { broadcast(.resumed) }
    }

    public func handleInterruptionBegan(reason: String = "system_interruption") {
        lock.lock()
        let wasActive = (_phase == .active)
        if wasActive { _phase = .interrupted }
        lock.unlock()
        if wasActive { broadcast(.paused(reason: reason)) }
    }

    public func handleInterruptionEnded(shouldResume: Bool) {
        lock.lock()
        let wasInterrupted = (_phase == .interrupted)
        var emitted: KotoContinuityEvent?
        if wasInterrupted {
            if shouldResume {
                _phase = .active
                emitted = .resumed
            } else {
                _phase = .paused
                emitted = .paused(reason: "interruption_ended")
            }
        }
        lock.unlock()
        if let emitted { broadcast(emitted) }
    }

    public func handleRouteChange(deviceName: String, isHeadset: Bool) {
        broadcast(.routeChanged(deviceName: deviceName, isHeadset: isHeadset))
    }

    public func endSession() {
        transition(to: .idle, emit: .ended)
    }

    private func transition(to next: Phase, emit event: KotoContinuityEvent) {
        lock.lock()
        _phase = next
        let targets = Array(continuations.values)
        lock.unlock()
        for c in targets {
            c.yield(event)
        }
    }

    private func broadcast(_ event: KotoContinuityEvent) {
        lock.lock()
        let targets = Array(continuations.values)
        lock.unlock()
        for c in targets {
            c.yield(event)
        }
    }
}
