import XCTest
@testable import KotoCore
@testable import KotoLiveActivityKit
@testable import KotoSessionKit

final class KotoCoreTests: XCTestCase {
    func testLiveActivityThrottleCoalescesRapidCaptionsButPassesCriticalStateChanges() {
        let throttle = LiveActivityThrottle(minIntervalSeconds: 0.75)
        let s1 = KotoLiveState(state: "active", primaryLine: "Hello")
        let s2 = KotoLiveState(state: "active", primaryLine: "Hello world")
        let s3 = KotoLiveState(state: "paused", primaryLine: "Hello world")

        XCTAssertTrue(throttle.shouldEmit(s1, nowSeconds: 10.0))
        // Duplicate dropped
        XCTAssertFalse(throttle.shouldEmit(s1, nowSeconds: 10.1))
        // Too soon for non-critical caption update
        XCTAssertFalse(throttle.shouldEmit(s2, nowSeconds: 10.3))
        // Allowed after minIntervalSeconds
        XCTAssertTrue(throttle.shouldEmit(s2, nowSeconds: 10.8))
        // Critical state change passes immediately even 0.05s later
        XCTAssertTrue(throttle.shouldEmit(s3, nowSeconds: 10.85))
    }

    func testLiveStateBackwardsCompatibleCodableAndReadyActiveStartedAtTransitions() throws {
        // Legacy payload without `startedAt` must decode cleanly with startedAt == nil.
        let legacyJSON = """
        {"state":"ready","stage":"","controlMode":"passive","elapsedSeconds":0,"primaryLine":"Ready","secondaryLine":"","progress":0}
        """.data(using: .utf8)!
        let decodedLegacy = try JSONDecoder().decode(KotoLiveState.self, from: legacyJSON)
        XCTAssertEqual(decodedLegacy.state, "ready")
        XCTAssertNil(decodedLegacy.startedAt)

        // New payload with `startedAt` round-trips and passes throttle immediately on take restart.
        let t1 = Date(timeIntervalSince1970: 1_700_000_000)
        let t2 = Date(timeIntervalSince1970: 1_700_000_010)
        let active1 = KotoLiveState(state: "active", startedAt: t1, primaryLine: "Hi")
        let encoded = try JSONEncoder().encode(active1)
        let roundTripped = try JSONDecoder().decode(KotoLiveState.self, from: encoded)
        XCTAssertEqual(roundTripped, active1)

        let throttle = LiveActivityThrottle(minIntervalSeconds: 0.75)
        XCTAssertTrue(throttle.shouldEmit(decodedLegacy, nowSeconds: 100.0))
        // ready -> active passes immediately
        XCTAssertTrue(throttle.shouldEmit(active1, nowSeconds: 100.1))
        // New take startedAt passes immediately even within minIntervalSeconds
        let active2 = KotoLiveState(state: "active", startedAt: t2, primaryLine: "")
        XCTAssertTrue(throttle.shouldEmit(active2, nowSeconds: 100.2))
    }

    func testSessionContinuityInterruptionAndResumeLifecycle() async {
        let continuity = KotoSessionContinuity()
        let stream = continuity.events()
        var received: [KotoContinuityEvent] = []
        let collector = Task {
            for await ev in stream {
                received.append(ev)
                if received.count == 5 { break }
            }
        }
        // Yield once so the collector attaches its continuation.
        await Task.yield()

        continuity.beginSession()
        XCTAssertEqual(continuity.phase, .active)
        continuity.handleRouteChange(deviceName: "AirPods Pro", isHeadset: true)
        continuity.handleInterruptionBegan(reason: "phone_call")
        XCTAssertEqual(continuity.phase, .interrupted)
        continuity.handleInterruptionEnded(shouldResume: true)
        XCTAssertEqual(continuity.phase, .active)
        continuity.endSession()
        XCTAssertEqual(continuity.phase, .idle)

        await collector.value
        XCTAssertEqual(received, [
            .started,
            .routeChanged(deviceName: "AirPods Pro", isHeadset: true),
            .paused(reason: "phone_call"),
            .resumed,
            .ended,
        ])
    }

    func testNativeGoCAbiEndToEndFromSwift() throws {
        // Locate built host dylib relative to apple/Package.swift
        let pkgDir = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
        let dylib = pkgDir
            .deletingLastPathComponent()
            .appendingPathComponent("build/native/macos/libkotocore.dylib")
            .path
        try XCTSkipUnless(
            FileManager.default.fileExists(atPath: dylib),
            "Run ./scripts/build-go-native.sh before swift test to exercise native C-ABI"
        )

        let client = try KotoCoreClient(dylibPath: dylib)
        XCTAssertTrue(client.abiVersion().contains("kotocore/1"))
        _ = try client.invoke("runtime.reset")

        _ = try client.invoke("session.create", request: [
            "id": "swift_s1",
            "title": "Swift Integration",
            "tags": ["#ios", "IOS"],
        ])
        _ = try client.invoke("segment.upsert", request: [
            "session_id": "swift_s1",
            "segment": [
                "id": "seg_1",
                "source": "mic",
                "speaker": "Host",
                "start_ms": 0,
                "end_ms": 1500,
                "text": "KotoCore runs natively from Swift without Flutter.",
                "final": true,
            ],
        ])
        let live = try client.liveState(forSession: "swift_s1")
        XCTAssertEqual(live.state, "active")
        XCTAssertEqual(live.primaryLine, "KotoCore runs natively from Swift without Flutter.")
        XCTAssertEqual(live.secondaryLine, "Host")
    }
}
