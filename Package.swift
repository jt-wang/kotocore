// swift-tools-version: 5.9
import PackageDescription

let package = Package(
    name: "KotoCore",
    platforms: [
        .iOS(.v16),
        .macOS(.v13),
    ],
    products: [
        // Pure-Swift, ZERO Go runtime (<1 MB RAM): safe for iOS Widget Extensions & Dynamic Island.
        .library(name: "KotoLiveActivityKit", targets: ["KotoLiveActivityKit"]),
        // Pure-Swift headless background session continuity & interruption state machine.
        .library(name: "KotoSessionKit", targets: ["KotoSessionKit"]),
        // Thin Swift binding over KotoCore's C-ABI (main app process only, never link into Extensions).
        .library(name: "KotoCore", targets: ["KotoCore"]),
    ],
    targets: [
        .target(
            name: "KotoLiveActivityKit",
            dependencies: [],
            path: "apple/Sources/KotoLiveActivityKit"
        ),
        .target(
            name: "KotoSessionKit",
            dependencies: [],
            path: "apple/Sources/KotoSessionKit"
        ),
        .target(
            name: "KotoCore",
            dependencies: ["KotoLiveActivityKit"],
            path: "apple/Sources/KotoCore"
        ),
        .testTarget(
            name: "KotoCoreTests",
            dependencies: ["KotoCore", "KotoSessionKit", "KotoLiveActivityKit"],
            path: "apple/Tests/KotoCoreTests"
        ),
    ]
)
