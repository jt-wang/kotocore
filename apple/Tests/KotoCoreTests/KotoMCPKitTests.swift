import XCTest
@testable import KotoSessionKit

final class KotoMCPKitTests: XCTestCase {
    func testBuiltInCatalogProvidesCuratedPresets() {
        let presets = KotoMCPBuiltInCatalog.presets
        XCTAssertEqual(presets.count, 21)
        XCTAssertEqual(presets.first(where: { $0.id == "notion" })?.endpoint, "https://mcp.notion.com/mcp")
        XCTAssertEqual(presets.first(where: { $0.id == "feishu" })?.endpoint, "https://mcp.feishu.cn/mcp")
        XCTAssertEqual(presets.first(where: { $0.id == "lark" })?.endpoint, "https://mcp.larksuite.com/mcp")
        XCTAssertEqual(presets.first(where: { $0.id == "linear" })?.endpoint, "https://mcp.linear.app/mcp")
        for preset in presets {
            XCTAssertFalse(preset.websiteDomain.isEmpty, "Missing websiteDomain for \(preset.id)")
            XCTAssertNotNil(preset.faviconURL, "Missing faviconURL for \(preset.id)")
        }
    }

    func testDirectorySearchAndRegistryParserFilterRemoteServersWithIcons() throws {
        let docs = KotoMCPDirectorySearch.filter(query: "", category: .docs)
        XCTAssertTrue(docs.contains(where: { $0.id == "notion" }))
        XCTAssertTrue(docs.contains(where: { $0.id == "feishu" }))
        XCTAssertFalse(docs.contains(where: { $0.id == "github" }))

        let zhFeishu = KotoMCPDirectorySearch.filter(query: "飞书", category: .all)
        XCTAssertTrue(zhFeishu.contains(where: { $0.id == "feishu" }))

        XCTAssertTrue(KotoMCPDirectorySearch.isRemoteURL("https://mcp.example.com/mcp"))
        XCTAssertFalse(KotoMCPDirectorySearch.isRemoteURL("notion"))

        let registryJSON = """
        {
          "servers": [
            {
              "server": {
                "name": "io.example/local-only",
                "title": "Local Tool",
                "description": "Stdio only",
                "remotes": []
              }
            },
            {
              "server": {
                "name": "com.acme/notes-mcp",
                "title": "Acme Notes",
                "description": "Remote notes server",
                "websiteUrl": "https://acme.example.com",
                "icons": [{"src": "https://acme.example.com/icon.png"}],
                "remotes": [
                  {"type": "sse", "url": "https://mcp.acme.example.com/sse"},
                  {"type": "streamable-http", "url": "https://mcp.acme.example.com/mcp"}
                ]
              }
            }
          ]
        }
        """
        let entries = try KotoMCPRegistryParser.parse(data: Data(registryJSON.utf8))
        XCTAssertEqual(entries.count, 1)
        let entry = try XCTUnwrap(entries.first)
        XCTAssertEqual(entry.displayName, "Acme Notes")
        XCTAssertEqual(entry.endpoint, "https://mcp.acme.example.com/mcp")
        XCTAssertEqual(entry.transportType, "streamable-http")
        XCTAssertEqual(entry.faviconURL?.absoluteString, "https://acme.example.com/icon.png")

        let cfg = entry.toServerConfig()
        XCTAssertEqual(cfg.kind, .custom)
        XCTAssertEqual(cfg.iconURL, "https://acme.example.com/icon.png")
        XCTAssertEqual(cfg.faviconURL?.absoluteString, "https://acme.example.com/icon.png")

        // Legacy v0.3.0 config JSON without websiteDomain/iconURL must still decode cleanly.
        let legacyCfgJSON = #"{"id":"notion","kind":"notion","name":"Notion","endpoint":"https://mcp.notion.com/mcp","authMode":"oauth","customHeaderName":"Authorization","connected":true,"needsReconnect":false,"accountLabel":"","defaultTool":"","contentScope":"summary_and_transcript","discoveredTools":[]}"#
        let decodedLegacy = try JSONDecoder().decode(KotoMCPServerConfig.self, from: Data(legacyCfgJSON.utf8))
        XCTAssertEqual(decodedLegacy.id, "notion")
        XCTAssertNotNil(decodedLegacy.faviconURL)
    }

    func testNotionArgumentMappingUsesDraftWhenNoDestinationAndStripsDuplicateHeading() throws {
        let payload = KotoMCPPayload(
            title: "Weekly Sync",
            summary: "# Weekly Sync\n\nAligned on v0.3.0 timeline.",
            todos: ["Ship v0.3.0"],
            transcript: "Alice: Let's ship today.",
            scope: .summaryOnly
        )
        let tool = KotoMCPTool(name: "notion-create-pages", title: nil, description: "Create pages")
        let args = try KotoMCPArgumentMapper.buildArguments(
            kind: .notion,
            tool: tool,
            payload: payload,
            destination: nil
        )
        XCTAssertEqual(args["creation_mode"] as? String, "draft")
        XCTAssertEqual(args["allow_async"] as? Bool, false)
        XCTAssertNil(args["parent"])
        let pages = try XCTUnwrap(args["pages"] as? [[String: Any]])
        XCTAssertEqual(pages.count, 1)
        let props = try XCTUnwrap(pages[0]["properties"] as? [String: Any])
        XCTAssertEqual(props["title"] as? String, "Weekly Sync")
        let content = try XCTUnwrap(pages[0]["content"] as? String)
        XCTAssertFalse(content.hasPrefix("# Weekly Sync"))
        XCTAssertTrue(content.contains("Aligned on v0.3.0 timeline."))
        XCTAssertTrue(content.contains("- [ ] Ship v0.3.0"))
    }

    func testFeishuDestinationParserAndCreateDocMapping() throws {
        let folderDest = KotoMCPDestination.parse(kind: .feishu, input: "https://example.feishu.cn/drive/folder/fldcnAbc123456")
        XCTAssertEqual(folderDest?.id, "fldcnAbc123456")
        XCTAssertEqual(folderDest?.kind, "folder_token")

        let wikiDest = KotoMCPDestination.parse(kind: .feishu, input: "https://example.feishu.cn/wiki/wikcnZyx987654")
        XCTAssertEqual(wikiDest?.id, "wikcnZyx987654")
        XCTAssertEqual(wikiDest?.kind, "wiki_node")

        let tool = KotoMCPTool(
            name: "create-doc",
            title: nil,
            description: "Create Feishu cloud doc",
            inputSchemaJSON: #"{"type":"object","properties":{"title":{"type":"string"},"markdown":{"type":"string"},"folder_token":{"type":"string"}}}"#
        )
        let payload = KotoMCPPayload(title: "Design Review", summary: "Two key items.", todos: [], transcript: "", scope: .summaryOnly)
        let args = try KotoMCPArgumentMapper.buildArguments(kind: .feishu, tool: tool, payload: payload, destination: folderDest)
        XCTAssertEqual(args["title"] as? String, "Design Review")
        XCTAssertEqual(args["folder_token"] as? String, "fldcnAbc123456")
        XCTAssertNotNil(args["markdown"] as? String)
    }

    func testLinearIssueRequiresTeamDestinationWhileDocumentIsZeroConfig() throws {
        let payload = KotoMCPPayload(title: "Follow up", summary: "Fix bug.", todos: [], transcript: "", scope: .summaryOnly)
        let issueTool = KotoMCPTool(name: "save_issue", title: nil, description: "Create Linear issue")
        XCTAssertThrowsError(
            try KotoMCPArgumentMapper.buildArguments(kind: .linear, tool: issueTool, payload: payload, destination: nil)
        )

        let docTool = KotoMCPTool(name: "save_document", title: nil, description: "Save Linear doc")
        let docArgs = try KotoMCPArgumentMapper.buildArguments(kind: .linear, tool: docTool, payload: payload, destination: nil)
        XCTAssertEqual(docArgs["title"] as? String, "Follow up")
        XCTAssertEqual(docArgs["private"] as? Bool, true)
    }

    func testReceiptURLExtractionAndBackwardCompatibleSummaryDecoding() throws {
        let notionJSON = #"{"content":[{"type":"text","text":"{\"pages\":[{\"id\":\"123\",\"url\":\"https://www.notion.so/Weekly-Sync-123\"}]}"}]}"#
        XCTAssertEqual(KotoMCPSentReceipt.extractURL(fromToolResultJSON: notionJSON), "https://www.notion.so/Weekly-Sync-123")

        let feishuJSON = #"{"content":[{"type":"text","text":"Created doc: https://acme.feishu.cn/docx/doxcn1234567890"}]}"#
        XCTAssertEqual(KotoMCPSentReceipt.extractURL(fromToolResultJSON: feishuJSON), "https://acme.feishu.cn/docx/doxcn1234567890")

        // Old v0.2.0 JSON without sent_receipts must still decode cleanly
        let legacyJSON = #"{"title":"Old Meeting","body":"Summary","todos":["A"],"segments":[],"roster":{"bindings":{}}}"#
        let decoded = try JSONDecoder().decode(KotoMeetingSummary.self, from: Data(legacyJSON.utf8))
        XCTAssertEqual(decoded.title, "Old Meeting")
        XCTAssertTrue(decoded.sentReceipts.isEmpty)
    }

    func testCatalogFilterScopesDirectoryCategoriesAndRegistryAndPreferredToolsForCustomPresets() throws {
        let notesAndTasks = KotoMCPCatalogFilter(
            allowedUseCases: [.notesAndDocs, .tasksAndIssues],
            excludedIDs: ["canva", "box"],
            allowRegistrySearch: false,
            allowCustomURL: true
        )
        let scoped = KotoMCPDirectorySearch.filter(filter: notesAndTasks)
        let ids = Set(scoped.map(\.id))
        XCTAssertEqual(ids, ["notion", "feishu", "lark", "confluence", "linear", "jira", "asana"])
        XCTAssertFalse(ids.contains("stripe"))
        XCTAssertFalse(ids.contains("supabase"))
        XCTAssertFalse(ids.contains("github"))
        XCTAssertFalse(ids.contains("slack"))

        XCTAssertEqual(KotoMCPDirectorySearch.availableCategories(filter: notesAndTasks), [.all, .docs, .tasks])
        XCTAssertNil(KotoMCPRegistryParser.searchURL(query: "stripe", filter: notesAndTasks))
        XCTAssertTrue(notesAndTasks.allowsCustomEndpoint("https://mcp.internal.example.com/mcp"))

        let filteredWithRegistry = KotoMCPCatalogFilter(
            allowedUseCases: [.notesAndDocs],
            allowRegistrySearch: true
        )
        let stripeEntry = KotoMCPRegistryEntry(
            id: "stripe",
            name: "com.stripe/mcp",
            title: "Stripe",
            description: "Payments",
            endpoint: "https://mcp.stripe.com",
            transportType: "streamable-http",
            websiteDomain: "stripe.com"
        )
        let notesEntry = KotoMCPRegistryEntry(
            id: "notes",
            name: "com.acme/notes",
            title: "Acme Notes",
            description: "Notes",
            endpoint: "https://mcp.acme.example.com/mcp",
            transportType: "streamable-http",
            websiteDomain: "acme.example.com"
        )
        let regFiltered = KotoMCPDirectorySearch.filter(
            registryEntries: [stripeEntry, notesEntry],
            filter: filteredWithRegistry
        )
        XCTAssertEqual(regFiltered.map(\.id), ["notes"])

        let jiraTools = [
            KotoMCPTool(name: "list_projects", readOnlyHint: true),
            KotoMCPTool(name: "add_comment", readOnlyHint: false),
            KotoMCPTool(name: "createJiraIssue", readOnlyHint: false),
        ]
        let picked = KotoMCPBuiltInCatalog.recommendedWriteTool(forPresetID: "jira", kind: .custom, tools: jiraTools)
        XCTAssertEqual(picked?.name, "createJiraIssue")
    }
}
