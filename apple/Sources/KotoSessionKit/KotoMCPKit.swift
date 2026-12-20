import Foundation

/// Curated + custom MCP connector categories supported by KotoSessionKit.
public enum KotoMCPConnectorKind: String, Codable, CaseIterable, Hashable, Sendable {
    case notion
    case feishu
    case lark
    case linear
    case custom
}

/// Content scope selected when sending a note or meeting to an external connector.
public enum KotoMCPContentScope: String, Codable, CaseIterable, Hashable, Sendable {
    case summaryOnly = "summary_only"
    case summaryAndTranscript = "summary_and_transcript"
    case transcriptOnly = "transcript_only"
}

/// Authentication mechanism for a remote MCP connector.
public enum KotoMCPAuthMode: String, Codable, CaseIterable, Hashable, Sendable {
    case oauth
    case bearerToken = "bearer_token"
    case customHeader = "custom_header"
    case none
}

/// Target location inside a connector (e.g. Notion page/database, Feishu folder/wiki, Linear team).
public struct KotoMCPDestination: Codable, Hashable, Sendable {
    public var id: String
    public var label: String
    /// Provider-specific placement kind: e.g. `"page_id"`, `"data_source_id"`, `"folder_token"`, `"wiki_node"`, `"team"`.
    public var kind: String

    public init(id: String, label: String, kind: String) {
        self.id = id
        self.label = label
        self.kind = kind
    }

    /// Parses user-pasted URLs or raw tokens into structured destinations for Notion, Feishu, Lark, and Linear.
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

/// Tool discovered via MCP `tools/list`.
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
}

/// Directory category for browsing remote MCP connectors.
public enum KotoMCPCategory: String, Codable, CaseIterable, Hashable, Sendable {
    case all
    case docs
    case tasks
    case collaboration
    case dev
}

/// Semantic workflow/intent tags enabling host apps to declaratively filter the
/// built-in directory without coupling KotoCore to any specific host application.
public enum KotoMCPUseCase: String, Codable, CaseIterable, Hashable, Sendable {
    case notesAndDocs = "notes_and_docs"
    case tasksAndIssues = "tasks_and_issues"
    case teamMessaging = "team_messaging"
    case automation
    case crmAndSupport = "crm_and_support"
    case developerTools = "developer_tools"
    case businessAndPayments = "business_and_payments"
}

/// Declarative host policy controlling which built-in presets, Official MCP Registry
/// entries, and custom remote MCP endpoints are exposed by a client app.
public struct KotoMCPCatalogFilter: Codable, Hashable, Sendable {
    public var allowedUseCases: Set<KotoMCPUseCase>?
    public var allowedIDs: Set<String>?
    public var excludedIDs: Set<String>
    public var allowRegistrySearch: Bool
    public var allowCustomURL: Bool
    public var suppressExcludedPresetEndpointsInRegistry: Bool
    public var allowedDomains: Set<String>?
    public var excludedDomains: Set<String>
    public var excludedRegistryKeywords: [String]

    public init(
        allowedUseCases: Set<KotoMCPUseCase>? = nil,
        allowedIDs: Set<String>? = nil,
        excludedIDs: Set<String> = [],
        allowRegistrySearch: Bool = true,
        allowCustomURL: Bool = true,
        suppressExcludedPresetEndpointsInRegistry: Bool = true,
        allowedDomains: Set<String>? = nil,
        excludedDomains: Set<String> = [],
        excludedRegistryKeywords: [String] = []
    ) {
        self.allowedUseCases = allowedUseCases
        self.allowedIDs = allowedIDs
        self.excludedIDs = excludedIDs
        self.allowRegistrySearch = allowRegistrySearch
        self.allowCustomURL = allowCustomURL
        self.suppressExcludedPresetEndpointsInRegistry = suppressExcludedPresetEndpointsInRegistry
        self.allowedDomains = allowedDomains
        self.excludedDomains = excludedDomains
        self.excludedRegistryKeywords = excludedRegistryKeywords
    }

    /// Unrestricted default matching v0.4.0 behavior.
    public static let unrestricted = KotoMCPCatalogFilter()

    /// Generic preset for note-taking & task-capture apps (docs + tasks only).
    public static let knowledgeAndTasks = KotoMCPCatalogFilter(
        allowedUseCases: [.notesAndDocs, .tasksAndIssues]
    )

    /// Generic preset for developer-focused clients.
    public static let developer = KotoMCPCatalogFilter(
        allowedUseCases: [.developerTools, .tasksAndIssues, .notesAndDocs, .automation]
    )

    public func matches(_ preset: KotoMCPBuiltInPreset) -> Bool {
        let lowerID = preset.id.lowercased()
        if excludedIDs.contains(where: { $0.lowercased() == lowerID }) {
            return false
        }
        if let allowedIDs, !allowedIDs.contains(where: { $0.lowercased() == lowerID }) {
            return false
        }
        if let allowedUseCases, preset.useCases.isDisjoint(with: allowedUseCases) {
            return false
        }
        return true
    }

    public func allowsCustomEndpoint(_ rawURL: String) -> Bool {
        guard allowCustomURL, KotoMCPDirectorySearch.isRemoteURL(rawURL) else {
            return false
        }
        return allowsDomain(KotoMCPDirectorySearch.extractDomain(from: rawURL))
    }

    internal func allowsDomain(_ domain: String?) -> Bool {
        let normalized = domain?.lowercased()
        if let normalized, excludedDomains.contains(where: { $0.lowercased() == normalized }) {
            return false
        }
        if let allowedDomains {
            guard let normalized else { return false }
            return allowedDomains.contains(where: { $0.lowercased() == normalized })
        }
        return true
    }
}

/// Curated preset template for mainstream remote MCP connectors.
public struct KotoMCPBuiltInPreset: Hashable, Identifiable, Sendable {
    public var id: String
    public var kind: KotoMCPConnectorKind
    public var displayName: String
    public var endpoint: String
    public var glyph: String
    public var category: KotoMCPCategory
    public var websiteDomain: String
    public var iconURL: String?
    public var summary: String
    public var keywords: [String]
    public var defaultHeaderName: String
    public var defaultScope: KotoMCPContentScope
    public var preferredTools: [String]
    public var useCases: Set<KotoMCPUseCase>

    public init(
        id: String? = nil,
        kind: KotoMCPConnectorKind,
        displayName: String,
        endpoint: String,
        glyph: String,
        category: KotoMCPCategory = .docs,
        websiteDomain: String = "",
        iconURL: String? = nil,
        summary: String = "",
        keywords: [String] = [],
        defaultHeaderName: String = "Authorization",
        defaultScope: KotoMCPContentScope = .summaryAndTranscript,
        preferredTools: [String],
        useCases: Set<KotoMCPUseCase>? = nil
    ) {
        self.id = id ?? kind.rawValue
        self.kind = kind
        self.displayName = displayName
        self.endpoint = endpoint
        self.glyph = glyph
        self.category = category
        self.websiteDomain = websiteDomain
        self.iconURL = iconURL
        self.summary = summary
        self.keywords = keywords
        self.defaultHeaderName = defaultHeaderName
        self.defaultScope = defaultScope
        self.preferredTools = preferredTools
        self.useCases = useCases ?? Self.defaultUseCases(for: category)
    }

    private static func defaultUseCases(for category: KotoMCPCategory) -> Set<KotoMCPUseCase> {
        switch category {
        case .all: return []
        case .docs: return [.notesAndDocs]
        case .tasks: return [.tasksAndIssues]
        case .collaboration: return [.teamMessaging]
        case .dev: return [.developerTools]
        }
    }

    /// Deterministic favicon URL preferring an explicit icon URL, falling back to
    /// the preset's verified domain or endpoint host.
    public var faviconURL: URL? {
        KotoMCPDirectorySearch.faviconURL(
            iconURL: iconURL,
            websiteDomain: websiteDomain,
            endpoint: endpoint
        )
    }
}

/// Built-in connector directory of 21 verified remote MCP endpoints across Docs,
/// Tasks, Collaboration, and Dev workflows.
public enum KotoMCPBuiltInCatalog {
    public static let presets: [KotoMCPBuiltInPreset] = [
        // Docs & Knowledge
        KotoMCPBuiltInPreset(
            id: "notion",
            kind: .notion,
            displayName: "Notion",
            endpoint: "https://mcp.notion.com/mcp",
            glyph: "N",
            category: .docs,
            websiteDomain: "notion.so",
            summary: "Pages, databases & meeting notes",
            keywords: ["notes", "wiki", "docs", "database", "笔记", "文档"],
            defaultScope: .summaryAndTranscript,
            preferredTools: ["notion-create-pages", "notion-create-meeting-note"]
        ),
        KotoMCPBuiltInPreset(
            id: "feishu",
            kind: .feishu,
            displayName: "Feishu",
            endpoint: "https://mcp.feishu.cn/mcp",
            glyph: "飞",
            category: .docs,
            websiteDomain: "feishu.cn",
            summary: "Cloud docs, wiki & meeting minutes",
            keywords: ["飞书", "云文档", "知识库", "docs", "wiki"],
            defaultHeaderName: "X-Lark-MCP-UAT",
            defaultScope: .summaryAndTranscript,
            preferredTools: ["create-doc", "docx-create", "create_doc"],
            useCases: [.notesAndDocs, .teamMessaging]
        ),
        KotoMCPBuiltInPreset(
            id: "lark",
            kind: .lark,
            displayName: "Lark",
            endpoint: "https://mcp.larksuite.com/mcp",
            glyph: "L",
            category: .docs,
            websiteDomain: "larksuite.com",
            summary: "Cloud docs & global workspace",
            keywords: ["larksuite", "飞书国际版", "docs", "wiki"],
            defaultHeaderName: "X-Lark-MCP-UAT",
            defaultScope: .summaryAndTranscript,
            preferredTools: ["create-doc", "docx-create", "create_doc"],
            useCases: [.notesAndDocs, .teamMessaging]
        ),
        KotoMCPBuiltInPreset(
            id: "confluence",
            kind: .custom,
            displayName: "Confluence",
            endpoint: "https://mcp.atlassian.com/v1/mcp",
            glyph: "Co",
            category: .docs,
            websiteDomain: "atlassian.com",
            summary: "Team wiki & spaces",
            keywords: ["atlassian", "wiki", "docs", "知识库", "文档"],
            defaultScope: .summaryAndTranscript,
            preferredTools: ["createConfluencePage", "create_page", "create-page"]
        ),
        KotoMCPBuiltInPreset(
            id: "box",
            kind: .custom,
            displayName: "Box",
            endpoint: "https://mcp.box.com",
            glyph: "Bx",
            category: .docs,
            websiteDomain: "box.com",
            summary: "Cloud files & content management",
            keywords: ["files", "storage", "drive", "网盘", "文件"],
            defaultScope: .summaryAndTranscript,
            preferredTools: ["upload_file", "create_file"]
        ),
        KotoMCPBuiltInPreset(
            id: "canva",
            kind: .custom,
            displayName: "Canva",
            endpoint: "https://mcp.canva.com/mcp",
            glyph: "Ca",
            category: .docs,
            websiteDomain: "canva.com",
            summary: "Presentations & visual docs",
            keywords: ["design", "slides", "deck", "设计", "幻灯片"],
            defaultScope: .summaryOnly,
            preferredTools: ["create_design", "create_document"]
        ),

        // Tasks & CRM
        KotoMCPBuiltInPreset(
            id: "linear",
            kind: .linear,
            displayName: "Linear",
            endpoint: "https://mcp.linear.app/mcp",
            glyph: "Li",
            category: .tasks,
            websiteDomain: "linear.app",
            summary: "Issues, projects & documents",
            keywords: ["issues", "tasks", "tracker", "工单", "任务"],
            defaultScope: .summaryOnly,
            preferredTools: ["save_document", "save_issue"]
        ),
        KotoMCPBuiltInPreset(
            id: "jira",
            kind: .custom,
            displayName: "Jira",
            endpoint: "https://mcp.atlassian.com/v1/mcp",
            glyph: "Ji",
            category: .tasks,
            websiteDomain: "atlassian.com",
            summary: "Issues, sprints & boards",
            keywords: ["atlassian", "tickets", "sprint", "工单", "任务"],
            defaultScope: .summaryOnly,
            preferredTools: ["createJiraIssue", "create_issue"]
        ),
        KotoMCPBuiltInPreset(
            id: "asana",
            kind: .custom,
            displayName: "Asana",
            endpoint: "https://mcp.asana.com/sse",
            glyph: "As",
            category: .tasks,
            websiteDomain: "asana.com",
            summary: "Tasks, goals & project tracking",
            keywords: ["tasks", "project", "todo", "待办", "项目"],
            defaultScope: .summaryOnly,
            preferredTools: ["create_task", "asana_create_task"]
        ),
        KotoMCPBuiltInPreset(
            id: "hubspot",
            kind: .custom,
            displayName: "HubSpot",
            endpoint: "https://mcp.hubspot.com",
            glyph: "Hs",
            category: .tasks,
            websiteDomain: "hubspot.com",
            summary: "CRM contacts, deals & call notes",
            keywords: ["crm", "sales", "deals", "客户", "销售"],
            defaultScope: .summaryOnly,
            preferredTools: ["create_note", "create_engagement"],
            useCases: [.crmAndSupport]
        ),
        KotoMCPBuiltInPreset(
            id: "intercom",
            kind: .custom,
            displayName: "Intercom",
            endpoint: "https://mcp.intercom.com/mcp",
            glyph: "Ic",
            category: .tasks,
            websiteDomain: "intercom.com",
            summary: "Customer conversations & tickets",
            keywords: ["support", "helpdesk", "tickets", "客服"],
            defaultScope: .summaryOnly,
            preferredTools: ["create_note", "reply_conversation"],
            useCases: [.crmAndSupport, .teamMessaging]
        ),

        // Collaboration & Automation
        KotoMCPBuiltInPreset(
            id: "slack",
            kind: .custom,
            displayName: "Slack",
            endpoint: "https://mcp.slack.com/mcp",
            glyph: "Sl",
            category: .collaboration,
            websiteDomain: "slack.com",
            summary: "Channels, threads & team updates",
            keywords: ["chat", "messaging", "channels", "消息", "群聊"],
            defaultScope: .summaryOnly,
            preferredTools: ["post_message", "slack_post_message", "send_message"],
            useCases: [.teamMessaging]
        ),
        KotoMCPBuiltInPreset(
            id: "zapier",
            kind: .custom,
            displayName: "Zapier",
            endpoint: "https://mcp.zapier.com/api/mcp/mcp",
            glyph: "Za",
            category: .collaboration,
            websiteDomain: "zapier.com",
            summary: "Automate workflows across 7,000+ apps",
            keywords: ["automation", "workflow", "webhook", "自动化"],
            defaultScope: .summaryAndTranscript,
            preferredTools: ["run_action", "trigger_zap"],
            useCases: [.automation]
        ),

        // Dev & Product
        KotoMCPBuiltInPreset(
            id: "github",
            kind: .custom,
            displayName: "GitHub",
            endpoint: "https://api.githubcopilot.com/mcp/",
            glyph: "GH",
            category: .dev,
            websiteDomain: "github.com",
            summary: "Repositories, issues & pull requests",
            keywords: ["git", "code", "pr", "issues", "代码", "仓库"],
            defaultScope: .summaryOnly,
            preferredTools: ["create_issue", "add_issue_comment"]
        ),
        KotoMCPBuiltInPreset(
            id: "figma",
            kind: .custom,
            displayName: "Figma",
            endpoint: "https://mcp.figma.com/mcp",
            glyph: "Fg",
            category: .dev,
            websiteDomain: "figma.com",
            summary: "Design files, specs & comments",
            keywords: ["design", "ui", "ux", "prototype", "设计稿"],
            defaultScope: .summaryOnly,
            preferredTools: ["post_comment", "create_comment"]
        ),
        KotoMCPBuiltInPreset(
            id: "sentry",
            kind: .custom,
            displayName: "Sentry",
            endpoint: "https://mcp.sentry.dev/mcp",
            glyph: "Se",
            category: .dev,
            websiteDomain: "sentry.io",
            summary: "Error monitoring & issue triage",
            keywords: ["errors", "bugs", "monitoring", "crash", "报错"],
            defaultScope: .summaryOnly,
            preferredTools: ["update_issue", "add_comment"]
        ),
        KotoMCPBuiltInPreset(
            id: "cloudflare",
            kind: .custom,
            displayName: "Cloudflare",
            endpoint: "https://docs.mcp.cloudflare.com/mcp",
            glyph: "Cf",
            category: .dev,
            websiteDomain: "cloudflare.com",
            summary: "Workers, docs & edge platform",
            keywords: ["workers", "cdn", "dns", "edge", "云"],
            defaultScope: .summaryOnly,
            preferredTools: ["search_cloudflare_documentation"]
        ),
        KotoMCPBuiltInPreset(
            id: "supabase",
            kind: .custom,
            displayName: "Supabase",
            endpoint: "https://mcp.supabase.com/mcp",
            glyph: "Sb",
            category: .dev,
            websiteDomain: "supabase.com",
            summary: "Postgres database & project ops",
            keywords: ["postgres", "sql", "database", "数据库"],
            defaultScope: .summaryOnly,
            preferredTools: ["execute_sql"]
        ),
        KotoMCPBuiltInPreset(
            id: "vercel",
            kind: .custom,
            displayName: "Vercel",
            endpoint: "https://mcp.vercel.com",
            glyph: "Vc",
            category: .dev,
            websiteDomain: "vercel.com",
            summary: "Deployments, projects & logs",
            keywords: ["deploy", "frontend", "nextjs", "部署"],
            defaultScope: .summaryOnly,
            preferredTools: ["list_deployments"]
        ),
        KotoMCPBuiltInPreset(
            id: "posthog",
            kind: .custom,
            displayName: "PostHog",
            endpoint: "https://mcp.posthog.com/mcp",
            glyph: "Ph",
            category: .dev,
            websiteDomain: "posthog.com",
            summary: "Product analytics & experiments",
            keywords: ["analytics", "metrics", "flags", "数据", "分析"],
            defaultScope: .summaryOnly,
            preferredTools: ["create_insight"]
        ),
        KotoMCPBuiltInPreset(
            id: "stripe",
            kind: .custom,
            displayName: "Stripe",
            endpoint: "https://mcp.stripe.com",
            glyph: "St",
            category: .dev,
            websiteDomain: "stripe.com",
            summary: "Payments, invoices & subscriptions",
            keywords: ["payments", "billing", "invoice", "支付", "账单"],
            defaultScope: .summaryOnly,
            preferredTools: ["create_invoice"],
            useCases: [.businessAndPayments]
        ),
    ]

    public static func preset(for kind: KotoMCPConnectorKind) -> KotoMCPBuiltInPreset? {
        guard kind != .custom else { return nil }
        return presets.first { $0.kind == kind }
    }

    public static func preset(id: String) -> KotoMCPBuiltInPreset? {
        presets.first { $0.id.caseInsensitiveCompare(id) == .orderedSame }
    }

    public static func presets(matching filter: KotoMCPCatalogFilter) -> [KotoMCPBuiltInPreset] {
        presets.filter { filter.matches($0) }
    }

    public static func presets(useCases: Set<KotoMCPUseCase>) -> [KotoMCPBuiltInPreset] {
        presets.filter { !$0.useCases.isDisjoint(with: useCases) }
    }

    /// Selects the safest default write tool from discovered `tools/list` results.
    public static func recommendedWriteTool(
        for kind: KotoMCPConnectorKind,
        tools: [KotoMCPTool],
        hasDestination: Bool = false
    ) -> KotoMCPTool? {
        recommendedWriteTool(forPresetID: nil, kind: kind, tools: tools, hasDestination: hasDestination)
    }

    /// Preset-ID-aware overload so curated directory presets using `kind == .custom`
    /// (e.g. Confluence, Jira, Asana) also honor their `preferredTools`.
    public static func recommendedWriteTool(
        forPresetID presetID: String?,
        kind: KotoMCPConnectorKind,
        tools: [KotoMCPTool],
        hasDestination: Bool = false
    ) -> KotoMCPTool? {
        guard !tools.isEmpty else { return nil }
        if kind == .linear && hasDestination,
           let issue = tools.first(where: { $0.name.lowercased() == "save_issue" })
        {
            return issue
        }
        let resolvedPreset = presetID.flatMap { preset(id: $0) } ?? preset(for: kind)
        if let resolvedPreset {
            for preferred in resolvedPreset.preferredTools {
                if let match = tools.first(where: { $0.name.lowercased() == preferred.lowercased() }) {
                    return match
                }
            }
        }
        // Heuristic fallback for custom or versioned MCP servers.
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
        kind: KotoMCPConnectorKind,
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
        kind = try c.decode(KotoMCPConnectorKind.self, forKey: .kind)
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

    public static func fromPreset(_ preset: KotoMCPBuiltInPreset) -> KotoMCPServerConfig {
        KotoMCPServerConfig(
            id: preset.id,
            kind: preset.kind,
            name: preset.displayName,
            endpoint: preset.endpoint,
            authMode: .oauth,
            customHeaderName: preset.defaultHeaderName,
            contentScope: preset.defaultScope,
            websiteDomain: preset.websiteDomain.isEmpty ? nil : preset.websiteDomain,
            iconURL: preset.iconURL
        )
    }

    /// Resolved favicon URL preferring explicit `iconURL`, `websiteDomain`, matching built-in preset,
    /// or registrable domain derived from `endpoint`.
    public var faviconURL: URL? {
        let matched = KotoMCPBuiltInCatalog.preset(id: id) ?? KotoMCPBuiltInCatalog.preset(for: kind)
        return KotoMCPDirectorySearch.faviconURL(
            iconURL: iconURL ?? matched?.iconURL,
            websiteDomain: websiteDomain ?? matched?.websiteDomain,
            endpoint: endpoint
        )
    }

    public var resolvedTool: KotoMCPTool? {
        if !defaultTool.isEmpty,
           let match = discoveredTools.first(where: { $0.name == defaultTool })
        {
            return match
        }
        return KotoMCPBuiltInCatalog.recommendedWriteTool(
            forPresetID: id,
            kind: kind,
            tools: discoveredTools,
            hasDestination: destination != nil
        )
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

    public var errorDescription: String? {
        switch self {
        case let .missingDestination(detail):
            return detail
        }
    }
}

/// Provider-aware + JSON-Schema-aware argument builder for official and custom MCP tools.
public enum KotoMCPArgumentMapper {
    public static func buildArguments(
        kind: KotoMCPConnectorKind,
        tool: KotoMCPTool,
        payload: KotoMCPPayload,
        destination: KotoMCPDestination?
    ) throws -> [String: Any] {
        let title = effectiveTitle(for: payload)
        let body = payload.renderMarkdown(stripLeadingHeading: true)
        let lowerTool = tool.name.lowercased()

        // 1. Official Notion MCP adapters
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

        // 2. Official Linear MCP adapters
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

        // 3. Official Feishu / Lark MCP adapters (schema-verified so evolving field names stay resilient)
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

        // 4. Generic Custom MCP flat-schema mapper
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

/// Persistent provenance receipt stored on a recording/meeting once exported to a connector.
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

/// Remote MCP server discovered from the Official MCP Registry
/// (`https://registry.modelcontextprotocol.io/v0.1/servers`).
public struct KotoMCPRegistryEntry: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var title: String
    public var description: String
    public var endpoint: String
    public var transportType: String
    public var websiteDomain: String?
    public var iconURL: String?

    public init(
        id: String,
        name: String,
        title: String,
        description: String,
        endpoint: String,
        transportType: String,
        websiteDomain: String? = nil,
        iconURL: String? = nil
    ) {
        self.id = id
        self.name = name
        self.title = title
        self.description = description
        self.endpoint = endpoint
        self.transportType = transportType
        self.websiteDomain = websiteDomain
        self.iconURL = iconURL
    }

    public var displayName: String {
        let trimmed = title.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty { return trimmed }
        if let tail = name.split(separator: "/").last {
            return String(tail)
        }
        return name
    }

    public var glyph: String {
        let letters = displayName.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !letters.isEmpty else { return "M" }
        return String(letters.prefix(2))
    }

    public var faviconURL: URL? {
        KotoMCPDirectorySearch.faviconURL(
            iconURL: iconURL,
            websiteDomain: websiteDomain,
            endpoint: endpoint
        )
    }

    public func toServerConfig() -> KotoMCPServerConfig {
        let slug = name
            .lowercased()
            .replacingOccurrences(of: #"[^a-z0-9]+"#, with: "-", options: .regularExpression)
            .trimmingCharacters(in: CharacterSet(charactersIn: "-"))
        let cfgID = slug.isEmpty ? "registry-\(UUID().uuidString.prefix(8))" : "reg-\(slug)"
        return KotoMCPServerConfig(
            id: cfgID,
            kind: .custom,
            name: displayName,
            endpoint: endpoint,
            authMode: .oauth,
            contentScope: .summaryAndTranscript,
            websiteDomain: websiteDomain,
            iconURL: iconURL
        )
    }
}

/// Pure-Swift parser for the Official MCP Registry v0.1 JSON API, filtering strictly
/// for remote Streamable-HTTP / SSE HTTPS endpoints usable on mobile & desktop clients.
public enum KotoMCPRegistryParser {
    public static let defaultBaseURL = "https://registry.modelcontextprotocol.io/v0.1/servers"

    public static func searchURL(query: String, limit: Int = 15) -> URL? {
        var comps = URLComponents(string: defaultBaseURL)
        var items: [URLQueryItem] = [URLQueryItem(name: "limit", value: "\(max(1, min(limit, 50)))")]
        let trimmed = query.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty {
            items.append(URLQueryItem(name: "search", value: trimmed))
        }
        comps?.queryItems = items
        return comps?.url
    }

    public static func searchURL(query: String, limit: Int = 15, filter: KotoMCPCatalogFilter) -> URL? {
        guard filter.allowRegistrySearch else { return nil }
        return searchURL(query: query, limit: limit)
    }

    public static func parse(data: Data, filter: KotoMCPCatalogFilter) throws -> [KotoMCPRegistryEntry] {
        guard filter.allowRegistrySearch else { return [] }
        let entries = try parse(data: data)
        return KotoMCPDirectorySearch.filter(registryEntries: entries, filter: filter)
    }

    private struct Envelope: Decodable {
        struct Wrapper: Decodable {
            struct Icon: Decodable { var src: String? }
            struct Remote: Decodable { var type: String?; var url: String? }
            struct Server: Decodable {
                var name: String?
                var title: String?
                var description: String?
                var websiteUrl: String?
                var icons: [Icon]?
                var remotes: [Remote]?
            }
            var server: Server?
        }
        var servers: [Wrapper]?
    }

    public static func parse(data: Data) throws -> [KotoMCPRegistryEntry] {
        let envelope = try JSONDecoder().decode(Envelope.self, from: data)
        var results: [KotoMCPRegistryEntry] = []
        var seenEndpoints: Set<String> = []

        for wrapper in envelope.servers ?? [] {
            guard let server = wrapper.server,
                  let rawName = server.name?.trimmingCharacters(in: .whitespacesAndNewlines),
                  !rawName.isEmpty,
                  let remotes = server.remotes, !remotes.isEmpty else {
                continue
            }
            // Prefer streamable-http over sse, and require an explicit https:// URL without template placeholders.
            let sortedRemotes = remotes.sorted { lhs, rhs in
                remoteRank(lhs.type) < remoteRank(rhs.type)
            }
            guard let chosen = sortedRemotes.first(where: { remote in
                guard let u = remote.url?.trimmingCharacters(in: .whitespacesAndNewlines),
                      u.lowercased().hasPrefix("https://"),
                      !u.contains("{"), !u.contains("}"),
                      URL(string: u)?.host != nil else { return false }
                let t = (remote.type ?? "").lowercased()
                return t == "streamable-http" || t == "sse" || t.isEmpty
            }), let endpoint = chosen.url?.trimmingCharacters(in: .whitespacesAndNewlines) else {
                continue
            }

            let normalizedEP = endpoint.lowercased().trimmingCharacters(in: CharacterSet(charactersIn: "/"))
            guard seenEndpoints.insert(normalizedEP).inserted else { continue }

            let iconURL = server.icons?
                .compactMap { $0.src?.trimmingCharacters(in: .whitespacesAndNewlines) }
                .first { $0.lowercased().hasPrefix("https://") }
            let websiteDomain = KotoMCPDirectorySearch.extractDomain(from: server.websiteUrl)
                ?? KotoMCPDirectorySearch.extractDomain(from: endpoint)

            results.append(
                KotoMCPRegistryEntry(
                    id: "\(rawName)|\(normalizedEP)",
                    name: rawName,
                    title: server.title?.trimmingCharacters(in: .whitespacesAndNewlines) ?? "",
                    description: server.description?.trimmingCharacters(in: .whitespacesAndNewlines) ?? "",
                    endpoint: endpoint,
                    transportType: chosen.type ?? "streamable-http",
                    websiteDomain: websiteDomain,
                    iconURL: iconURL
                )
            )
        }
        return results
    }

    private static func remoteRank(_ type: String?) -> Int {
        switch (type ?? "").lowercased() {
        case "streamable-http": return 0
        case "sse": return 1
        default: return 2
        }
    }
}

/// Pure-Swift directory filtering, URL detection, and favicon URL resolution.
public enum KotoMCPDirectorySearch {
    public static func filter(
        presets: [KotoMCPBuiltInPreset] = KotoMCPBuiltInCatalog.presets,
        query: String,
        category: KotoMCPCategory = .all
    ) -> [KotoMCPBuiltInPreset] {
        let byCategory = category == .all ? presets : presets.filter { $0.category == category }
        let q = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !q.isEmpty else { return byCategory }
        return byCategory.filter { preset in
            preset.displayName.lowercased().contains(q)
                || preset.id.lowercased().contains(q)
                || preset.summary.lowercased().contains(q)
                || preset.endpoint.lowercased().contains(q)
                || preset.websiteDomain.lowercased().contains(q)
                || preset.keywords.contains(where: { $0.lowercased().contains(q) })
        }
    }

    public static func isRemoteURL(_ query: String) -> Bool {
        let trimmed = query.trimmingCharacters(in: .whitespacesAndNewlines)
        let lower = trimmed.lowercased()
        guard lower.hasPrefix("https://") || lower.hasPrefix("http://"),
              let url = URL(string: trimmed),
              let host = url.host, !host.isEmpty else {
            return false
        }
        return true
    }

    public static func extractDomain(from rawURL: String?) -> String? {
        guard let raw = rawURL?.trimmingCharacters(in: .whitespacesAndNewlines),
              !raw.isEmpty else { return nil }
        let candidate = raw.contains("://") ? raw : "https://\(raw)"
        guard let host = URL(string: candidate)?.host?.lowercased(), !host.isEmpty else {
            return nil
        }
        let stripped = host
            .replacingOccurrences(of: #"^(www|mcp|api|docs)\."#, with: "", options: .regularExpression)
        return stripped.isEmpty ? host : stripped
    }

    public static func faviconURL(
        iconURL: String?,
        websiteDomain: String?,
        endpoint: String?
    ) -> URL? {
        if let rawIcon = iconURL?.trimmingCharacters(in: .whitespacesAndNewlines),
           rawIcon.lowercased().hasPrefix("https://"),
           let url = URL(string: rawIcon) {
            return url
        }
        let domain = extractDomain(from: websiteDomain) ?? extractDomain(from: endpoint)
        guard let domain, !domain.isEmpty,
              let encoded = domain.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) else {
            return nil
        }
        return URL(string: "https://www.google.com/s2/favicons?domain=\(encoded)&sz=64")
    }

    public static func filter(
        presets: [KotoMCPBuiltInPreset] = KotoMCPBuiltInCatalog.presets,
        filter: KotoMCPCatalogFilter,
        query: String = "",
        category: KotoMCPCategory = .all
    ) -> [KotoMCPBuiltInPreset] {
        let allowed = presets.filter { filter.matches($0) }
        return Self.filter(presets: allowed, query: query, category: category)
    }

    public static func availableCategories(
        in presets: [KotoMCPBuiltInPreset] = KotoMCPBuiltInCatalog.presets,
        filter: KotoMCPCatalogFilter = .unrestricted
    ) -> [KotoMCPCategory] {
        let present = Set(presets.filter { filter.matches($0) }.map(\.category))
        let ordered = KotoMCPCategory.allCases.filter { $0 != .all && present.contains($0) }
        return ordered.count > 1 ? [.all] + ordered : ordered
    }

    public static func filter(
        registryEntries: [KotoMCPRegistryEntry],
        filter: KotoMCPCatalogFilter,
        existingEndpoints: Set<String> = [],
        catalogPresets: [KotoMCPBuiltInPreset] = KotoMCPBuiltInCatalog.presets,
        where extraPredicate: ((KotoMCPRegistryEntry) -> Bool)? = nil
    ) -> [KotoMCPRegistryEntry] {
        guard filter.allowRegistrySearch else { return [] }
        let normalizedExisting = Set(existingEndpoints.map(normalizeEndpoint))
        let suppressedPresetEndpoints: Set<String> = filter.suppressExcludedPresetEndpointsInRegistry
            ? Set(catalogPresets.filter { !filter.matches($0) }.map { normalizeEndpoint($0.endpoint) })
            : []
        let loweredExcludedKeywords = filter.excludedRegistryKeywords
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() }
            .filter { !$0.isEmpty }

        return registryEntries.filter { entry in
            let ep = normalizeEndpoint(entry.endpoint)
            if normalizedExisting.contains(ep) || suppressedPresetEndpoints.contains(ep) {
                return false
            }
            let domain = extractDomain(from: entry.websiteDomain) ?? extractDomain(from: entry.endpoint)
            guard filter.allowsDomain(domain) else { return false }
            if !loweredExcludedKeywords.isEmpty {
                let haystack = "\(entry.name) \(entry.title) \(entry.description) \(entry.endpoint)".lowercased()
                if loweredExcludedKeywords.contains(where: { haystack.contains($0) }) {
                    return false
                }
            }
            if let extraPredicate, !extraPredicate(entry) {
                return false
            }
            return true
        }
    }

    public static func normalizeEndpoint(_ raw: String) -> String {
        raw.trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased()
            .trimmingCharacters(in: CharacterSet(charactersIn: "/"))
    }
}
