import Foundation
#if canImport(Darwin)
import Darwin
#endif
import KotoLiveActivityKit

public enum KotoCoreError: Error, LocalizedError, Equatable {
    case libraryNotFound(String)
    case missingSymbol(String)
    case protocolError(code: String, message: String)
    case invalidRequest(String)
    case invalidEnvelope

    public var errorDescription: String? {
        switch self {
        case .libraryNotFound(let p): return "KotoCore native library not found: \(p)"
        case .missingSymbol(let s): return "KotoCore symbol missing: \(s)"
        case .protocolError(let c, let m): return "KotoCore(\(c)): \(m)"
        case .invalidRequest(let detail): return "KotoCore invalid JSON request: \(detail)"
        case .invalidEnvelope: return "KotoCore returned invalid JSON envelope"
        }
    }
}

/// Thin, zero-UI Swift client dynamically loading `libkotocore.dylib` (macOS/tests)
/// or statically linked `CKotoCore.xcframework` (iOS).
public final class KotoCoreClient: @unchecked Sendable {
    private typealias AbiFn = @convention(c) () -> UnsafeMutablePointer<CChar>?
    private typealias InvokeFn = @convention(c) (UnsafePointer<CChar>?, UnsafePointer<CChar>?) -> UnsafeMutablePointer<CChar>?
    private typealias FreeFn = @convention(c) (UnsafeMutablePointer<CChar>?) -> Void

    private let handle: UnsafeMutableRawPointer?
    private let abiFn: AbiFn
    private let invokeFn: InvokeFn
    private let freeFn: FreeFn

    /// Opens the KotoCore native C-ABI library from [dylibPath] (or current process when nil).
    public init(dylibPath: String? = nil) throws {
        let h: UnsafeMutableRawPointer?
        if let path = dylibPath {
            guard let loaded = dlopen(path, RTLD_NOW | RTLD_LOCAL) else {
                let msg = dlerror().map { String(cString: $0) } ?? path
                throw KotoCoreError.libraryNotFound(msg)
            }
            h = loaded
        } else {
            h = dlopen(nil, RTLD_NOW)
        }
        guard let symAbi = dlsym(h, "kotocore_abi_version") else {
            throw KotoCoreError.missingSymbol("kotocore_abi_version")
        }
        guard let symInvoke = dlsym(h, "kotocore_invoke") else {
            throw KotoCoreError.missingSymbol("kotocore_invoke")
        }
        guard let symFree = dlsym(h, "kotocore_free") else {
            throw KotoCoreError.missingSymbol("kotocore_free")
        }
        self.handle = dylibPath != nil ? h : nil
        self.abiFn = unsafeBitCast(symAbi, to: AbiFn.self)
        self.invokeFn = unsafeBitCast(symInvoke, to: InvokeFn.self)
        self.freeFn = unsafeBitCast(symFree, to: FreeFn.self)
    }

    deinit {
        if let h = handle {
            dlclose(h)
        }
    }

    public func abiVersion() -> String {
        guard let ptr = abiFn() else { return "{}" }
        defer { freeFn(ptr) }
        return String(cString: ptr)
    }

    /// Safely encodes a JSON-serializable dictionary into a UTF-8 JSON string.
    /// Guards against Objective-C `NSInvalidArgumentException` when callers pass non-JSON types
    /// (such as `Date`, `URL`, or `NaN`/`Infinity`).
    public static func encodeRequestJSON(_ request: [String: Any]) throws -> String {
        guard JSONSerialization.isValidJSONObject(request) else {
            throw KotoCoreError.invalidRequest("Request contains non-JSON-serializable values.")
        }
        let reqData = try JSONSerialization.data(withJSONObject: request, options: [])
        guard let reqStr = String(data: reqData, encoding: .utf8) else {
            throw KotoCoreError.invalidRequest("Encoded request is not valid UTF-8.")
        }
        return reqStr
    }

    /// Invokes a versioned `kotocore/1` protocol method with JSON-serializable arguments.
    public func invoke(_ method: String, request: [String: Any] = [:]) throws -> [String: Any] {
        let reqStr = try Self.encodeRequestJSON(request)
        let rawOut: String = method.withCString { mPtr in
            reqStr.withCString { rPtr in
                guard let outPtr = invokeFn(mPtr, rPtr) else { return "" }
                defer { freeFn(outPtr) }
                return String(cString: outPtr)
            }
        }
        guard
            let data = rawOut.data(using: .utf8),
            let obj = try JSONSerialization.jsonObject(with: data) as? [String: Any]
        else {
            throw KotoCoreError.invalidEnvelope
        }
        if (obj["ok"] as? Bool) == true {
            return (obj["data"] as? [String: Any]) ?? [:]
        }
        let errObj = obj["error"] as? [String: Any]
        throw KotoCoreError.protocolError(
            code: (errObj?["code"] as? String) ?? "unknown",
            message: (errObj?["message"] as? String) ?? "unknown error"
        )
    }

    /// Projects a KotoCore session snapshot into a zero-UI `KotoLiveState` ready for ActivityKit.
    public func liveState(forSession sessionId: String) throws -> KotoLiveState {
        let data = try invoke("session.snapshot", request: ["session_id": sessionId])
        let snap = (data["snapshot"] as? [String: Any]) ?? [:]
        let latest = snap["latest_final"] as? [String: Any]
        let liveBySrc = snap["live_by_source"] as? [String: String]
        let primary = (latest?["text"] as? String) ?? liveBySrc?.values.first ?? ""
        let secondary = (latest?["speaker"] as? String) ?? ""
        let elapsedMs = (snap["elapsed_ms"] as? NSNumber)?.intValue ?? 0
        let progress = (snap["progress"] as? NSNumber)?.doubleValue ?? 0
        return KotoLiveState(
            state: (snap["state"] as? String) ?? "active",
            stage: (snap["stage"] as? String) ?? "",
            controlMode: (snap["control_mode"] as? String) ?? "passive",
            elapsedSeconds: max(0, elapsedMs / 1000),
            primaryLine: primary,
            secondaryLine: secondary,
            progress: progress
        )
    }
}
