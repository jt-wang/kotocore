import XCTest
@testable import KotoSessionKit

final class KotoMCPKitTests: XCTestCase {
    func testServerConfigDecodesLegacyJSONAndRecommendsWriteToolWithCallerPreferences() throws {
        let legacyCfgJSON = #"{"id":"notion","kind":"notion","name":"Notion","endpoint":"https://mcp.notion.com/mcp","authMode":"oauth","customHeaderName":"Authorization","connected":true,"needsReconnect":false,"accountLabel":"","defaultTool":"","contentScope":"summary_and_transcript","discoveredTools":[]}"#
        let decodedLegacy = try JSONDecoder().decode(KotoMCPServerConfig.self, from: Data(legacyCfgJSON.utf8))
        XCTAssertEqual(decodedLegacy.id, "notion")
        XCTAssertEqual(decodedLegacy.kind, .notion)
        XCTAssertTrue(decodedLegacy.connected)

        let jiraTools = [
            KotoMCPTool(name: "list_projects", readOnlyHint: true),
            KotoMCPTool(name: "add_comment", readOnlyHint: false),
            KotoMCPTool(name: "createJiraIssue", readOnlyHint: false),
        ]
        let picked = KotoMCPTool.recommendedWriteTool(from: jiraTools, preferredTools: ["createJiraIssue", "create_issue"])
        XCTAssertEqual(picked?.name, "createJiraIssue")

        let cfg = KotoMCPServerConfig(
            id: "jira",
            kind: .custom,
            name: "Jira",
            endpoint: "https://mcp.atlassian.com/v1/mcp",
            discoveredTools: jiraTools
        )
        XCTAssertEqual(cfg.resolvedTool(preferredTools: ["createJiraIssue"])?.name, "createJiraIssue")
        XCTAssertEqual(cfg.resolvedTool?.name, "add_comment")
    }

    func testNotionArgumentMappingUsesDraftWhenNoDestinationAndStripsDuplicateHeading() throws {
        let payload = KotoMCPPayload(
            title: "Weekly Sync",
            summary: "# Weekly Sync\n\nAligned on v0.6.0 timeline.",
            todos: ["Ship v0.6.0"],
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
        XCTAssertTrue(content.contains("Aligned on v0.6.0 timeline."))
        XCTAssertTrue(content.contains("- [ ] Ship v0.6.0"))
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

    func testBuildArgumentsJSONAndInvalidArgumentsGuard() throws {
        let payload = KotoMCPPayload(
            title: "Quick Note",
            summary: "",
            todos: [],
            transcript: "Ship the defensive JSON check.",
            scope: .transcriptOnly
        )
        let tool = KotoMCPTool(name: "notion-create-pages", title: nil, description: "Create pages")
        let json = try KotoMCPArgumentMapper.buildArgumentsJSON(
            kind: .notion,
            tool: tool,
            payload: payload,
            destination: nil
        )
        XCTAssertTrue(json.contains("Quick Note"))
        XCTAssertTrue(json.contains("Ship the defensive JSON check."))

        XCTAssertThrowsError(try KotoMCPArgumentMapper.encodeArgumentsJSON(["when": Date()])) { error in
            guard case KotoMCPMappingError.invalidArguments = error else {
                return XCTFail("Expected KotoMCPMappingError.invalidArguments, got \(error)")
            }
        }
        XCTAssertThrowsError(try KotoMCPArgumentMapper.encodeArgumentsJSON(["score": Double.nan])) { error in
            guard case KotoMCPMappingError.invalidArguments = error else {
                return XCTFail("Expected KotoMCPMappingError.invalidArguments, got \(error)")
            }
        }
    }
}
