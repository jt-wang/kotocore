import Foundation

/// Content scope selected when exporting a note or meeting to an external MCP tool.
public enum KotoMCPContentScope: String, Codable, CaseIterable, Hashable, Sendable {
    case summaryOnly = "summary_only"
    case summaryAndTranscript = "summary_and_transcript"
    case transcriptOnly = "transcript_only"
}

/// Authentication mechanism for a remote MCP server.
public enum KotoMCPAuthMode: String, Codable, CaseIterable, Hashable, Sendable {
    case oauth
    case bearerToken = "bearer_token"
    case customHeader = "custom_header"
    case none
}

/// Target location inside a remote MCP server (e.g. parent ID, folder token, channel, project).
/// Vendor-specific URL parsing belongs in the host app, not in KotoCore.
public struct KotoMCPDestination: Codable, Hashable, Sendable {
    public var id: String
    public var label: String
    /// Placement kind understood by the target tool (e.g. `"parent_id"`, `"folder_token"`, `"target"`).
    public var kind: String

    public init(id: String, label: String, kind: String) {
        self.id = id
        self.label = label
        self.kind = kind
    }

    /// Creates a plain generic destination from a trimmed raw identifier.
    public static func generic(input: String, kind: String = "target") -> KotoMCPDestination? {
        let trimmed = input.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        return KotoMCPDestination(id: trimmed, label: trimmed, kind: kind)
    }
}

/// Tool schema discovered via MCP `tools/list`.
public struct KotoMCPTool: Codable, Hashable, Identifiable, Sendable {
    public var id: String { name }
    public var name: String
    public var title: String?
    public var description: String?
    public var inputSchemaJSON: String?
    public var readOnlyHint: Bool
    public var destructiveHint: Bool

    public init(
        name: String,
        title: String? = nil,
        description: String? = nil,
        inputSchemaJSON: String? = nil,
        readOnlyHint: Bool = false,
        destructiveHint: Bool = false
    ) {
        self.name = name
        self.title = title
        self.description = description
        self.inputSchemaJSON = inputSchemaJSON
        self.readOnlyHint = readOnlyHint
        self.destructiveHint = destructiveHint
    }

    /// Human-readable English action key derived from generic MCP tool names or titles
    /// so consumer surfaces avoid leaking raw tool slugs when a clearer label applies.
    public var friendlyActionKey: String {
        if let title, !title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return title.trimmingCharacters(in: .whitespacesAndNewlines)
        }
        let lower = name.lowercased()
        switch lower {
        case "create-doc", "docx-create", "create_doc":
            return "Create cloud doc"
        case "update-doc", "update_doc":
            return "Update cloud doc"
        case "save_issue", "create_issue":
            return "Create issue"
        case "save_document", "create_document":
            return "Create document"
        case "create-pages", "create_page", "create-page":
            return "Create page"
        default:
            if lower.contains("create") && lower.contains("doc") { return "Create cloud doc" }
            if lower.contains("create") && lower.contains("page") { return "Create page" }
            if lower.contains("create") && lower.contains("issue") { return "Create issue" }
            if lower.contains("create") && lower.contains("note") { return "Create note" }
            return name
        }
    }

    /// Selects the safest default write tool from discovered `tools/list` results.
    /// Host apps may pass their own `preferredTools` list without coupling a catalog into KotoCore.
    public static func recommendedWriteTool(
        from tools: [KotoMCPTool],
        preferredTools: [String] = []
    ) -> KotoMCPTool? {
        guard !tools.isEmpty else { return nil }
        for preferred in preferredTools {
            if let match = tools.first(where: { $0.name.lowercased() == preferred.lowercased() }) {
                return match
            }
        }
        let writeKeywords = ["create", "save", "append", "add", "write", "post", "note", "doc", "page", "issue"]
        if let writeTool = tools.first(where: { tool in
            !tool.readOnlyHint && writeKeywords.contains(where: { tool.name.lowercased().contains($0) })
        }) {
            return writeTool
        }
        return tools.first(where: { !$0.readOnlyHint }) ?? tools.first
    }
}

/// Persisted (non-secret) configuration for one connected or custom MCP server.
/// `kind` is an opaque host-defined string (defaults to `"custom"`) so KotoCore stays
/// vendor-neutral while preserving wire compatibility with existing saved configs.
/// Secrets (OAuth tokens, Bearer tokens, custom header tokens) MUST live in Keychain.
public struct KotoMCPServerConfig: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var kind: String
    public var name: String
    public var endpoint: String
    public var authMode: KotoMCPAuthMode
    public var customHeaderName: String
    public var connected: Bool
    public var needsReconnect: Bool
    public var accountLabel: String
    public var defaultTool: String
    public var destination: KotoMCPDestination?
    public var contentScope: KotoMCPContentScope
    public var discoveredTools: [KotoMCPTool]
    public var websiteDomain: String?
    public var iconURL: String?

    public init(
        id: String,
        kind: String = "custom",
        name: String,
        endpoint: String,
        authMode: KotoMCPAuthMode = .oauth,
        customHeaderName: String = "Authorization",
        connected: Bool = false,
        needsReconnect: Bool = false,
        accountLabel: String = "",
        defaultTool: String = "",
        destination: KotoMCPDestination? = nil,
        contentScope: KotoMCPContentScope = .summaryAndTranscript,
        discoveredTools: [KotoMCPTool] = [],
        websiteDomain: String? = nil,
        iconURL: String? = nil
    ) {
        self.id = id
        self.kind = kind
        self.name = name
        self.endpoint = endpoint
        self.authMode = authMode
        self.customHeaderName = customHeaderName
        self.connected = connected
        self.needsReconnect = needsReconnect
        self.accountLabel = accountLabel
        self.defaultTool = defaultTool
        self.destination = destination
        self.contentScope = contentScope
        self.discoveredTools = discoveredTools
        self.websiteDomain = websiteDomain
        self.iconURL = iconURL
    }

    private enum CodingKeys: String, CodingKey {
        case id, kind, name, endpoint, authMode, customHeaderName, connected, needsReconnect
        case accountLabel, defaultTool, destination, contentScope, discoveredTools
        case websiteDomain, iconURL
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        kind = try c.decodeIfPresent(String.self, forKey: .kind) ?? "custom"
        name = try c.decode(String.self, forKey: .name)
        endpoint = try c.decode(String.self, forKey: .endpoint)
        authMode = try c.decodeIfPresent(KotoMCPAuthMode.self, forKey: .authMode) ?? .oauth
        customHeaderName = try c.decodeIfPresent(String.self, forKey: .customHeaderName) ?? "Authorization"
        connected = try c.decodeIfPresent(Bool.self, forKey: .connected) ?? false
        needsReconnect = try c.decodeIfPresent(Bool.self, forKey: .needsReconnect) ?? false
        accountLabel = try c.decodeIfPresent(String.self, forKey: .accountLabel) ?? ""
        defaultTool = try c.decodeIfPresent(String.self, forKey: .defaultTool) ?? ""
        destination = try c.decodeIfPresent(KotoMCPDestination.self, forKey: .destination)
        contentScope = try c.decodeIfPresent(KotoMCPContentScope.self, forKey: .contentScope) ?? .summaryAndTranscript
        discoveredTools = try c.decodeIfPresent([KotoMCPTool].self, forKey: .discoveredTools) ?? []
        websiteDomain = try c.decodeIfPresent(String.self, forKey: .websiteDomain)
        iconURL = try c.decodeIfPresent(String.self, forKey: .iconURL)
    }

    /// Resolves the active write tool, honoring `defaultTool`, caller-supplied `preferredTools`,
    /// or safe write-tool heuristics.
    public func resolvedTool(preferredTools: [String] = []) -> KotoMCPTool? {
        if !defaultTool.isEmpty,
           let match = discoveredTools.first(where: { $0.name == defaultTool })
        {
            return match
        }
        return KotoMCPTool.recommendedWriteTool(from: discoveredTools, preferredTools: preferredTools)
    }

    public var resolvedTool: KotoMCPTool? {
        resolvedTool(preferredTools: [])
    }
}

/// Content payload exported from a recording or meeting to an external MCP tool.
public struct KotoMCPPayload: Hashable, Sendable {
    public var title: String
    public var summary: String
    public var takeaways: [String]
    public var todos: [String]
    public var transcript: String
    public var recordedAt: Date
    public var scope: KotoMCPContentScope

    public init(
        title: String,
        summary: String,
        takeaways: [String] = [],
        todos: [String] = [],
        transcript: String = "",
        recordedAt: Date = Date(),
        scope: KotoMCPContentScope = .summaryAndTranscript
    ) {
        self.title = title
        self.summary = summary
        self.takeaways = takeaways
        self.todos = todos
        self.transcript = transcript
        self.recordedAt = recordedAt
        self.scope = scope
    }

    /// Renders Markdown from the payload. Strips a matching leading `# Title` when the
    /// target tool accepts a dedicated title field to avoid duplicate H1 headings.
    public func renderMarkdown(stripLeadingHeading: Bool = true) -> String {
        var sections: [String] = []
        let cleanTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanSummary = stripLeadingHeading
            ? Self.stripLeadingHeading(summary, matching: cleanTitle)
            : summary.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanTakeaways = takeaways
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        let cleanTodos = todos
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        let cleanTranscript = transcript.trimmingCharacters(in: .whitespacesAndNewlines)

        if scope != .transcriptOnly {
            if !cleanSummary.isEmpty {
                sections.append(cleanSummary)
            }
            if !cleanTakeaways.isEmpty {
                let bulletBlock = cleanTakeaways.map { "- \($0)" }.joined(separator: "\n")
                sections.append(bulletBlock)
            }
            if !cleanTodos.isEmpty {
                let todoBlock = cleanTodos.map { "- [ ] \($0)" }.joined(separator: "\n")
                sections.append(todoBlock)
            }
        }
        if scope != .summaryOnly && !cleanTranscript.isEmpty {
            if scope == .summaryAndTranscript && !sections.isEmpty {
                sections.append("---\n\n" + cleanTranscript)
            } else {
                sections.append(cleanTranscript)
            }
        }
        if sections.isEmpty && !cleanTranscript.isEmpty {
            sections.append(cleanTranscript)
        }
        return sections.joined(separator: "\n\n")
    }

    /// Returns a display title, falling back to a timestamped generic label when empty.
    public func effectiveTitle() -> String {
        let trimmed = title.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty { return trimmed }
        let df = DateFormatter()
        df.dateFormat = "yyyy-MM-dd HH:mm"
        return "Voice Note \(df.string(from: recordedAt))"
    }

    private static func stripLeadingHeading(_ text: String, matching title: String) -> String {
        var trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.hasPrefix("---") {
            let lines = trimmed.components(separatedBy: .newlines)
            if let endIdx = lines.dropFirst().firstIndex(where: { $0.trimmingCharacters(in: .whitespaces) == "---" }) {
                trimmed = lines[(endIdx + 1)...].joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
            }
        }
        let lines = trimmed.components(separatedBy: .newlines)
        guard let first = lines.first?.trimmingCharacters(in: .whitespaces), first.hasPrefix("#") else {
            return trimmed
        }
        let headingText = first.drop(while: { $0 == "#" || $0 == " " })
        if title.isEmpty || headingText.caseInsensitiveCompare(title) == .orderedSame {
            return lines.dropFirst().joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
        }
        return trimmed
    }
}

public enum KotoMCPMappingError: Error, LocalizedError, Equatable {
    case missingDestination(String)
    case invalidArguments(String)

    public var errorDescription: String? {
        switch self {
        case let .missingDestination(detail):
            return detail
        case let .invalidArguments(detail):
            return detail
        }
    }
}

/// Strictly JSON-Schema-driven generic argument builder for MCP `tools/call`.
/// Host apps handle any vendor-specific nested tool shapes outside KotoCore.
public enum KotoMCPArgumentMapper {
    private static let genericDestinationKeys: Set<String> = [
        "folder_token", "parent_id", "page_id", "team", "project",
        "target", "destination", "destination_id", "parent",
    ]
    private static let bodyFallbackKeys: Set<String> = [
        "markdown", "content", "body", "text", "description", "note", "message", "input", "prompt",
    ]

    /// Safely encodes an MCP tool arguments dictionary into a UTF-8 JSON string without
    /// risking an uncatchable Objective-C `NSInvalidArgumentException`.
    public static func encodeArgumentsJSON(_ args: [String: Any]) throws -> String {
        guard JSONSerialization.isValidJSONObject(args) else {
            throw KotoMCPMappingError.invalidArguments("MCP tool arguments contain non-JSON-serializable values.")
        }
        let data = try JSONSerialization.data(withJSONObject: args, options: [])
        guard let json = String(data: data, encoding: .utf8) else {
            throw KotoMCPMappingError.invalidArguments("Encoded MCP tool arguments are not valid UTF-8.")
        }
        return json
    }

    /// Builds MCP `tools/call` arguments from the tool's JSON Schema and safely serializes them to JSON.
    public static func buildArgumentsJSON(
        tool: KotoMCPTool,
        payload: KotoMCPPayload,
        destination: KotoMCPDestination? = nil
    ) throws -> String {
        let args = try buildArguments(tool: tool, payload: payload, destination: destination)
        return try encodeArgumentsJSON(args)
    }

    /// Maps `payload` and optional `destination` onto a flat JSON Schema described by `tool.inputSchemaJSON`.
    public static func buildArguments(
        tool: KotoMCPTool,
        payload: KotoMCPPayload,
        destination: KotoMCPDestination? = nil
    ) throws -> [String: Any] {
        let title = payload.effectiveTitle()
        let body = payload.renderMarkdown(stripLeadingHeading: true)
        let schemaProps = parseSchemaProperties(tool.inputSchemaJSON)
        let required = parseSchemaRequired(tool.inputSchemaJSON)

        if schemaProps.isEmpty {
            return ["title": title, "content": body]
        }

        var args: [String: Any] = [:]
        let iso = ISO8601DateFormatter().string(from: payload.recordedAt)
        let destKind = destination?.kind.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() ?? ""

        for (key, prop) in schemaProps {
            let lower = key.lowercased()
            let rawType = (prop["type"] as? String)?.lowercased()
            let typeName = rawType ?? "string"
            switch lower {
            case "title", "name", "subject", "heading":
                args[key] = title
            case "markdown", "content", "body", "text", "description", "note":
                args[key] = body
            case "summary":
                args[key] = payload.summary.isEmpty ? body : payload.summary
            case "takeaways", "highlights", "key_points":
                if typeName == "array" {
                    args[key] = payload.takeaways
                } else {
                    args[key] = payload.takeaways.map { "- \($0)" }.joined(separator: "\n")
                }
            case "transcript":
                args[key] = payload.transcript
            case "date", "created_at", "timestamp":
                args[key] = iso
            case "action_items", "todos", "tasks":
                if typeName == "array" {
                    args[key] = payload.todos
                } else {
                    args[key] = payload.todos.map { "- [ ] \($0)" }.joined(separator: "\n")
                }
            default:
                if let destination, !destination.id.isEmpty,
                   rawType == nil || typeName == "string",
                   ((!destKind.isEmpty && lower == destKind) || genericDestinationKeys.contains(lower))
                {
                    args[key] = destination.id
                }
            }
        }

        for reqKey in required where args[reqKey] == nil {
            let lowerReq = reqKey.lowercased()
            let typeName = (schemaProps[reqKey]?["type"] as? String)?.lowercased() ?? "string"
            if typeName == "string" && bodyFallbackKeys.contains(lowerReq) {
                args[reqKey] = body
            } else {
                throw KotoMCPMappingError.invalidArguments("Missing required MCP tool argument '\(reqKey)'.")
            }
        }

        if args.isEmpty {
            args["title"] = title
            args["content"] = body
        }
        return args
    }

    private static func parseSchemaProperties(_ json: String?) -> [String: [String: Any]] {
        guard let json, let data = json.data(using: .utf8),
              let root = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let props = root["properties"] as? [String: [String: Any]]
        else { return [:] }
        return props
    }

    private static func parseSchemaRequired(_ json: String?) -> [String] {
        guard let json, let data = json.data(using: .utf8),
              let root = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let req = root["required"] as? [String]
        else { return [] }
        return req
    }
}

/// Persistent provenance receipt stored on a recording/meeting once exported to an MCP server.
public struct KotoMCPSentReceipt: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var connectorID: String
    public var connectorName: String
    public var targetID: String?
    public var toolName: String?
    public var targetLabel: String
    public var url: String?
    public var sentAt: Date

    public init(
        id: String = UUID().uuidString,
        connectorID: String,
        connectorName: String,
        targetID: String? = nil,
        toolName: String? = nil,
        targetLabel: String = "",
        url: String? = nil,
        sentAt: Date = Date()
    ) {
        self.id = id
        self.connectorID = connectorID
        self.connectorName = connectorName
        self.targetID = targetID
        self.toolName = toolName
        self.targetLabel = targetLabel
        self.url = url
        self.sentAt = sentAt
    }

    enum CodingKeys: String, CodingKey {
        case id, connectorID, connectorName, targetID, toolName, targetLabel, url, sentAt
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        self.id = try c.decodeIfPresent(String.self, forKey: .id) ?? UUID().uuidString
        self.connectorID = try c.decodeIfPresent(String.self, forKey: .connectorID) ?? ""
        self.connectorName = try c.decodeIfPresent(String.self, forKey: .connectorName) ?? ""
        self.targetID = try c.decodeIfPresent(String.self, forKey: .targetID)
        self.toolName = try c.decodeIfPresent(String.self, forKey: .toolName)
        self.targetLabel = try c.decodeIfPresent(String.self, forKey: .targetLabel) ?? ""
        self.url = try c.decodeIfPresent(String.self, forKey: .url)
        self.sentAt = try c.decodeIfPresent(Date.self, forKey: .sentAt) ?? Date()
    }

    /// Extracts a clickable HTTPS URL from an MCP `tools/call` JSON result.
    public static func extractURL(fromToolResultJSON json: String) -> String? {
        if let data = json.data(using: .utf8),
           let obj = try? JSONSerialization.jsonObject(with: data)
        {
            if let direct = findURL(in: obj) {
                return direct
            }
        }
        return firstHTTPSURL(in: json)
    }

    private static func findURL(in value: Any) -> String? {
        if let dict = value as? [String: Any] {
            for key in ["url", "doc_url", "page_url", "html_url", "web_url"] {
                if let s = dict[key] as? String, s.hasPrefix("https://") {
                    return s
                }
            }
            if let text = dict["text"] as? String {
                if let nestedData = text.data(using: .utf8),
                   let nestedObj = try? JSONSerialization.jsonObject(with: nestedData),
                   let nestedURL = findURL(in: nestedObj)
                {
                    return nestedURL
                }
                if let regexURL = firstHTTPSURL(in: text) {
                    return regexURL
                }
            }
            for (_, v) in dict {
                if let found = findURL(in: v) { return found }
            }
        } else if let arr = value as? [Any] {
            for item in arr {
                if let found = findURL(in: item) { return found }
            }
        }
        return nil
    }

    private static func firstHTTPSURL(in text: String) -> String? {
        guard let regex = try? NSRegularExpression(pattern: #"https://[^\s"'<>\]\)]+"#) else { return nil }
        let range = NSRange(text.startIndex..<text.endIndex, in: text)
        guard let match = regex.firstMatch(in: text, range: range),
              let swiftRange = Range(match.range, in: text)
        else { return nil }
        return String(text[swiftRange]).trimmingCharacters(in: CharacterSet(charactersIn: ".,;:}"))
    }
}
