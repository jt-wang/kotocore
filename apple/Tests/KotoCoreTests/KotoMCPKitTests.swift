import XCTest
@testable import KotoSessionKit

final class KotoMCPKitTests: XCTestCase {
    func testServerConfigDecodesOpaqueKindStringAndRecommendsWriteTool() throws {
        let legacyCfgJSON = #"{"id":"docs","kind":"workspace-doc","name":"Docs","endpoint":"https://mcp.example.com/mcp","authMode":"oauth","customHeaderName":"Authorization","connected":true,"needsReconnect":false,"accountLabel":"","defaultTool":"","contentScope":"summary_and_transcript","discoveredTools":[]}"#
        let decodedLegacy = try JSONDecoder().decode(KotoMCPServerConfig.self, from: Data(legacyCfgJSON.utf8))
        XCTAssertEqual(decodedLegacy.id, "docs")
        XCTAssertEqual(decodedLegacy.kind, "workspace-doc")
        XCTAssertTrue(decodedLegacy.connected)

        let tools = [
            KotoMCPTool(name: "list_projects", readOnlyHint: true),
            KotoMCPTool(name: "add_comment", readOnlyHint: false),
            KotoMCPTool(name: "create_entry", readOnlyHint: false),
        ]
        let picked = KotoMCPTool.recommendedWriteTool(from: tools, preferredTools: ["create_entry"])
        XCTAssertEqual(picked?.name, "create_entry")

        let cfg = KotoMCPServerConfig(
            id: "tracker",
            kind: "custom",
            name: "Tracker",
            endpoint: "https://mcp.example.com/v1",
            discoveredTools: tools
        )
        XCTAssertEqual(cfg.resolvedTool(preferredTools: ["create_entry"])?.name, "create_entry")
        XCTAssertEqual(cfg.resolvedTool?.name, "add_comment")
    }

    func testPayloadRendersSummaryTakeawaysTodosAndStripsDuplicateHeading() {
        let payload = KotoMCPPayload(
            title: "Weekly Sync",
            summary: "# Weekly Sync\n\nAligned on v0.7.0 scope.",
            takeaways: ["Keep KotoCore strictly protocol-only"],
            todos: ["Ship v0.7.0"],
            transcript: "Alice: Let's keep it clean.",
            scope: .summaryOnly
        )
        let md = payload.renderMarkdown(stripLeadingHeading: true)
        XCTAssertFalse(md.hasPrefix("# Weekly Sync"))
        XCTAssertTrue(md.contains("Aligned on v0.7.0 scope."))
        XCTAssertTrue(md.contains("- Keep KotoCore strictly protocol-only"))
        XCTAssertTrue(md.contains("- [ ] Ship v0.7.0"))
        XCTAssertFalse(md.contains("Alice: Let's keep it clean."))
    }

    func testGenericSchemaMapperHandlesFieldsDestinationAndRequiredErrors() throws {
        let dest = KotoMCPDestination.generic(input: "  folder_123  ", kind: "folder_token")
        XCTAssertEqual(dest?.id, "folder_123")
        XCTAssertEqual(dest?.kind, "folder_token")
        XCTAssertNil(KotoMCPDestination.generic(input: "   "))

        let tool = KotoMCPTool(
            name: "create-doc",
            title: "Create Doc",
            description: "Create a generic document",
            inputSchemaJSON: #"{"type":"object","properties":{"title":{"type":"string"},"markdown":{"type":"string"},"takeaways":{"type":"array"},"todos":{"type":"string"},"folder_token":{"type":"string"}},"required":["title","markdown"]}"#
        )
        XCTAssertEqual(tool.friendlyActionKey, "Create Doc")

        let payload = KotoMCPPayload(
            title: "Design Review",
            summary: "Two key items.",
            takeaways: ["Drop vendor rules"],
            todos: ["Update docs"],
            scope: .summaryOnly
        )
        let args = try KotoMCPArgumentMapper.buildArguments(tool: tool, payload: payload, destination: dest)
        XCTAssertEqual(args["title"] as? String, "Design Review")
        XCTAssertEqual(args["folder_token"] as? String, "folder_123")
        XCTAssertEqual(args["takeaways"] as? [String], ["Drop vendor rules"])
        XCTAssertEqual(args["todos"] as? String, "- [ ] Update docs")
        XCTAssertNotNil(args["markdown"] as? String)

        // Required non-body argument without a matching field must throw instead of silently filling body text.
        let strictTool = KotoMCPTool(
            name: "create_item",
            inputSchemaJSON: #"{"type":"object","properties":{"title":{"type":"string"},"workspace_id":{"type":"string"}},"required":["title","workspace_id"]}"#
        )
        XCTAssertThrowsError(try KotoMCPArgumentMapper.buildArguments(tool: strictTool, payload: payload, destination: nil)) { error in
            guard case KotoMCPMappingError.invalidArguments = error else {
                return XCTFail("Expected KotoMCPMappingError.invalidArguments, got \(error)")
            }
        }
    }

    func testGenericEmptySchemaFallbackAndJSONValidationGuard() throws {
        let payload = KotoMCPPayload(
            title: "Quick Note",
            summary: "",
            todos: [],
            transcript: "Ship the defensive JSON check.",
            scope: .transcriptOnly
        )
        let tool = KotoMCPTool(name: "write_note", description: "Write note")
        let json = try KotoMCPArgumentMapper.buildArgumentsJSON(tool: tool, payload: payload)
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

    func testReceiptURLExtractionAndBackwardCompatibleDecoding() throws {
        let nestedJSON = #"{"content":[{"type":"text","text":"{\"items\":[{\"id\":\"123\",\"url\":\"https://app.example.com/pages/Weekly-Sync-123\"}]}"}]}"#
        XCTAssertEqual(KotoMCPSentReceipt.extractURL(fromToolResultJSON: nestedJSON), "https://app.example.com/pages/Weekly-Sync-123")

        let plainTextJSON = #"{"content":[{"type":"text","text":"Created doc: https://docs.example.com/d/abc123"}]}"#
        XCTAssertEqual(KotoMCPSentReceipt.extractURL(fromToolResultJSON: plainTextJSON), "https://docs.example.com/d/abc123")

        // Old summary JSON without sent_receipts must decode cleanly.
        let legacyJSON = #"{"title":"Old Meeting","body":"Summary","todos":["A"],"segments":[],"roster":{"bindings":{}}}"#
        let decoded = try JSONDecoder().decode(KotoMeetingSummary.self, from: Data(legacyJSON.utf8))
        XCTAssertEqual(decoded.title, "Old Meeting")
        XCTAssertTrue(decoded.sentReceipts.isEmpty)
    }
}
