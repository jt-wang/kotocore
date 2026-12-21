import Foundation

/// Connector protocol hint for well-known MCP tool shapes; host apps may use `.custom`
/// for any generic MCP server without modifying KotoCore.
public enum KotoMCPConnectorKind: String, Codable, CaseIterable, Hashable, Sendable {
    case notion
    case feishu
    case lark
    case linear
    case custom
}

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

/// Target location inside a remote MCP server (e.g. page ID, folder token, wiki node, team ID).
public struct KotoMCPDestination: Codable, Hashable, Sendable {
    public var id: String
    public var label: String
    /// Placement kind understood by the target tool (e.g. `"page_id"`, `"folder_token"`, `"wiki_node"`, `"team"`, `"target"`).
    public var kind: String

    public init(id: String, label: String, kind: String) {
        self.id = id
        self.label = label
        self.kind = kind
    }

    /// Parses user-pasted URLs or raw identifiers into structured destinations.
    public static func parse(kind: KotoMCPConnectorKind, input: String) -> KotoMCPDestination? {
        let trimmed = input.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        switch kind {
        case .feishu, .lark:
            if let token = firstMatch(in: trimmed, pattern: #"fldcn[A-Za-z0-9]+"#) {
                return KotoMCPDestination(id: token, label: token, kind: "folder_token")
            }
            if let token = firstMatch(in: trimmed, pattern: #"wikcn[A-Za-z0-9]+"#) {
                return KotoMCPDestination(id: token, label: token, kind: "wiki_node")
            }
            if trimmed.lowercased() == "my_library" {
                return nil
            }
            return KotoMCPDestination(id: trimmed, label: trimmed, kind: "folder_token")
        case .notion:
            if let id = extractNotionUUID(from: trimmed) {
                return KotoMCPDestination(id: id, label: shortLabel(from: trimmed, fallback: id), kind: "page_id")
            }
            return KotoMCPDestination(id: trimmed, label: trimmed, kind: "page_id")
        case .linear:
            return KotoMCPDestination(id: trimmed, label: trimmed, kind: "team")
        case .custom:
            return KotoMCPDestination(id: trimmed, label: trimmed, kind: "target")
        }
    }

    private static func extractNotionUUID(from text: String) -> String? {
        if let dashed = firstMatch(
            in: text,
            pattern: #"[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}"#
        ) {
            return dashed.lowercased()
        }
        if let hex32 = firstMatch(in: text, pattern: #"[0-9a-fA-F]{32}"#) {
            let s = hex32.lowercased()
            let i0 = s.startIndex
            let i8 = s.index(i0, offsetBy: 8)
            let i12 = s.index(i8, offsetBy: 4)
            let i16 = s.index(i12, offsetBy: 4)
            let i20 = s.index(i16, offsetBy: 4)
            return "\(s[i0..<i8])-\(s[i8..<i12])-\(s[i12..<i16])-\(s[i16..<i20])-\(s[i20...])"
        }
        return nil
    }

    private static func shortLabel(from raw: String, fallback: String) -> String {
        if let url = URL(string: raw), let slug = url.pathComponents.last, !slug.isEmpty, slug != "/" {
            let cleaned = slug.replacingOccurrences(of: #"-[0-9a-fA-F]{32}$"#, with: "", options: .regularExpression)
                .replacingOccurrences(of: "-", with: " ")
                .trimmingCharacters(in: .whitespacesAndNewlines)
            if !cleaned.isEmpty { return cleaned }
        }
        return fallback
    }

    private static func firstMatch(in text: String, pattern: String) -> String? {
        guard let regex = try? NSRegularExpression(pattern: pattern) else { return nil }
        let range = NSRange(text.startIndex..<text.endIndex, in: text)
        guard let match = regex.firstMatch(in: text, range: range),
              let swiftRange = Range(match.range, in: text)
        else { return nil }
        return String(text[swiftRange])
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

    /// Human-readable English action key derived from raw MCP tool slugs so consumer
    /// surfaces never leak protocol identifiers like `notion-create-pages` or `create-doc`.
    public var friendlyActionKey: String {
        let lower = name.lowercased()
        switch lower {
        case "notion-create-pages", "create-pages":
            return "Create page"
        case "notion-create-meeting-note":
            return "Create meeting note"
        case "create-doc", "docx-create", "create_doc":
            return "Create cloud doc"
        case "update-doc", "update_doc":
            return "Update cloud doc"
        case "save_issue", "create_issue":
            return "Create issue"
        case "save_document", "create_document":
            return "Create document"
        default:
            if let title, !title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                return title
            }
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
/// Secrets (OAuth tokens, Bearer tokens, custom header tokens) MUST live in Keychain.
public struct KotoMCPServerConfig: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var kind: KotoMCPConnectorKind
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
        kind: KotoMCPConnectorKind = .custom,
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
        kind = try c.decodeIfPresent(KotoMCPConnectorKind.self, forKey: .kind) ?? .custom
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
    public var todos: [String]
    public var transcript: String
    public var recordedAt: Date
    public var scope: KotoMCPContentScope

    public init(
        title: String,
        summary: String,
        todos: [String] = [],
        transcript: String = "",
        recordedAt: Date = Date(),
        scope: KotoMCPContentScope = .summaryAndTranscript
    ) {
        self.title = title
        self.summary = summary
        self.todos = todos
        self.transcript = transcript
        self.recordedAt = recordedAt
        self.scope = scope
    }

    /// Renders target-aware Markdown. Strips leading `# Title` when the target platform
    /// accepts a dedicated title field so documents never render duplicate H1 headings.
    public func renderMarkdown(stripLeadingHeading: Bool = true) -> String {
        var sections: [String] = []
        let cleanTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanSummary = stripLeadingHeading
            ? Self.stripLeadingHeading(summary, matching: cleanTitle)
            : summary.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanTodos = todos
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        let cleanTranscript = transcript.trimmingCharacters(in: .whitespacesAndNewlines)

        if scope != .transcriptOnly {
            if !cleanSummary.isEmpty {
                sections.append(cleanSummary)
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

/// JSON-Schema-driven + well-known-tool argument builder for MCP `tools/call`.
public enum KotoMCPArgumentMapper {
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

    /// Builds MCP `tools/call` arguments and safely serializes them directly to a JSON string.
    public static func buildArgumentsJSON(
        kind: KotoMCPConnectorKind,
        tool: KotoMCPTool,
        payload: KotoMCPPayload,
        destination: KotoMCPDestination?
    ) throws -> String {
        let args = try buildArguments(kind: kind, tool: tool, payload: payload, destination: destination)
        return try encodeArgumentsJSON(args)
    }

    public static func buildArguments(
        kind: KotoMCPConnectorKind,
        tool: KotoMCPTool,
        payload: KotoMCPPayload,
        destination: KotoMCPDestination?
    ) throws -> [String: Any] {
        let title = effectiveTitle(for: payload)
        let body = payload.renderMarkdown(stripLeadingHeading: true)
        let lowerTool = tool.name.lowercased()

        // 1. Official Notion MCP tool shapes
        if kind == .notion || lowerTool == "notion-create-pages" || lowerTool == "notion-create-meeting-note" {
            if lowerTool == "notion-create-meeting-note" {
                var args: [String: Any] = [
                    "title": title,
                    "content": body,
                ]
                if let destination, !destination.id.isEmpty {
                    let key = destination.kind.isEmpty ? "page_id" : destination.kind
                    args["parent"] = [key: destination.id]
                }
                return args
            }
            var args: [String: Any] = [
                "pages": [
                    [
                        "properties": ["title": title],
                        "content": body,
                    ]
                ],
                "allow_async": false,
            ]
            if let destination, !destination.id.isEmpty {
                let key = destination.kind.isEmpty ? "page_id" : destination.kind
                args["parent"] = [key: destination.id]
            } else {
                args["creation_mode"] = "draft"
            }
            return args
        }

        // 2. Official Linear MCP tool shapes
        if kind == .linear || lowerTool == "save_issue" || lowerTool == "save_document" {
            if lowerTool == "save_issue" {
                guard let destination, !destination.id.isEmpty else {
                    throw KotoMCPMappingError.missingDestination("Select a Linear team in connector settings before creating an issue.")
                }
                return [
                    "title": title,
                    "description": body,
                    "team": destination.id,
                ]
            }
            var args: [String: Any] = [
                "title": title,
                "content": body,
            ]
            if let destination, !destination.id.isEmpty {
                args["project"] = destination.id
            } else {
                args["private"] = true
            }
            return args
        }

        // 3. Official Feishu / Lark MCP tool shapes (schema-verified)
        let schemaProps = parseSchemaProperties(tool.inputSchemaJSON)
        if kind == .feishu || kind == .lark {
            var args: [String: Any] = [:]
            let titleKey = firstMatchingKey(in: schemaProps, candidates: ["title", "name", "doc_title"]) ?? "title"
            let bodyKey = firstMatchingKey(in: schemaProps, candidates: ["markdown", "content", "body", "text"]) ?? "markdown"
            args[titleKey] = title
            args[bodyKey] = body
            if let destination, !destination.id.isEmpty {
                let locKey = destination.kind.isEmpty ? "folder_token" : destination.kind
                if schemaProps.isEmpty || schemaProps[locKey] != nil {
                    args[locKey] = destination.id
                }
            }
            return args
        }

        // 4. Generic MCP flat-schema mapper
        return buildGenericArguments(
            title: title,
            body: body,
            payload: payload,
            destination: destination,
            schemaProps: schemaProps,
            required: parseSchemaRequired(tool.inputSchemaJSON)
        )
    }

    private static func buildGenericArguments(
        title: String,
        body: String,
        payload: KotoMCPPayload,
        destination: KotoMCPDestination?,
        schemaProps: [String: [String: Any]],
        required: [String]
    ) -> [String: Any] {
        if schemaProps.isEmpty {
            return ["title": title, "content": body]
        }
        var args: [String: Any] = [:]
        let iso = ISO8601DateFormatter().string(from: payload.recordedAt)
        for (key, prop) in schemaProps {
            let lower = key.lowercased()
            let typeName = (prop["type"] as? String)?.lowercased() ?? "string"
            switch lower {
            case "title", "name", "subject", "heading":
                args[key] = title
            case "markdown", "content", "body", "text", "description", "note":
                args[key] = body
            case "summary":
                args[key] = payload.summary.isEmpty ? body : payload.summary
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
            case "folder_token", "parent_id", "page_id", "team", "project", "target":
                if let destination, !destination.id.isEmpty {
                    args[key] = destination.id
                }
            default:
                break
            }
        }
        for reqKey in required where args[reqKey] == nil {
            let typeName = (schemaProps[reqKey]?["type"] as? String)?.lowercased() ?? "string"
            if typeName == "string" {
                args[reqKey] = body
            }
        }
        if args.isEmpty {
            args["title"] = title
            args["content"] = body
        }
        return args
    }

    private static func effectiveTitle(for payload: KotoMCPPayload) -> String {
        let trimmed = payload.title.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty { return trimmed }
        let df = DateFormatter()
        df.dateFormat = "yyyy-MM-dd HH:mm"
        return "Voice Note \(df.string(from: payload.recordedAt))"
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

    private static func firstMatchingKey(in props: [String: [String: Any]], candidates: [String]) -> String? {
        for c in candidates {
            if props[c] != nil { return c }
        }
        return nil
    }
}

/// Persistent provenance receipt stored on a recording/meeting once exported to an MCP server.
public struct KotoMCPSentReceipt: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var connectorID: String
    public var connectorName: String
    public var targetLabel: String
    public var url: String?
    public var sentAt: Date

    public init(
        id: String = UUID().uuidString,
        connectorID: String,
        connectorName: String,
        targetLabel: String = "",
        url: String? = nil,
        sentAt: Date = Date()
    ) {
        self.id = id
        self.connectorID = connectorID
        self.connectorName = connectorName
        self.targetLabel = targetLabel
        self.url = url
        self.sentAt = sentAt
    }

    /// Extracts a clickable document/page/issue URL from an MCP `tools/call` JSON result.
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
