import XCTest
@testable import KotoSessionKit

final class KotoMCPKitTests: XCTestCase {
    func testBuiltInCatalogProvidesCuratedPresets() {
        let presets = KotoMCPBuiltInCatalog.presets
        XCTAssertEqual(presets.map(\.kind), [.notion, .feishu, .lark, .linear])
        XCTAssertEqual(presets.first(where: { $0.kind == .notion })?.endpoint, "https://mcp.notion.com/mcp")
        XCTAssertEqual(presets.first(where: { $0.kind == .feishu })?.endpoint, "https://mcp.feishu.cn/mcp")
        XCTAssertEqual(presets.first(where: { $0.kind == .lark })?.endpoint, "https://mcp.larksuite.com/mcp")
        XCTAssertEqual(presets.first(where: { $0.kind == .linear })?.endpoint, "https://mcp.linear.app/mcp")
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
}
