import Foundation
import Testing
@testable import FarSightCore
@testable import FarSightFixtures

/// `farcast release`'s result, against the vectors Go writes of it.
@Suite("The CLI's release document")
struct CLIReleaseDocumentTests {
    /// Its vectors among install's (CLIInstallDocumentsTests lists the rest).
    static let vectors = ["release_result", "release_result_finish", "release_result_handoff", "release_result_no_teardown"]

    static func vector(_ name: String) throws -> Data { try Vectors.data("install/\(name).json") }

    static func edited(_ from: String, _ to: String) throws -> Data {
        try Vectors.data("install/release_result.json", replacing: from, with: to)
    }

    static let logs = ReleaseDocument.Logs(auditUntil: "2027-12-17", systemUntil: "2026-12-12", metricsUntil: "2028-11-12", mayHoldAppOutput: false)

    @Test("each vector whole: with its teardown, of a finish, and with none")
    func everyVector() throws {
        let whole = try CLIDocuments.release(Self.vector("release_result"), of: "atlas")
        #expect(whole.stamp == CLIStamp(version: "v0.0.0-vector", commit: "0e54eb1"))
        let teardown = try #require(whole.document.teardown)
        #expect(teardown.sha256 == InstallFixtures.sha256(teardown.text))
        #expect(teardown.text.hasSuffix("\nEND_OF_STEP\n"))
        #expect(whole.document == ReleaseDocument(
            name: "atlas", project: "proj-atlas", origin: .setup, deletedObjects: 2, keepersElsewhere: ["phone"], logs: Self.logs, teardown: teardown
        ))

        // A finish prints the same block, and deleted no object itself.
        #expect(try CLIDocuments.release(Self.vector("release_result_finish"), of: "atlas").document == ReleaseDocument(
            name: "atlas", project: "proj-atlas", origin: .setup, keepersElsewhere: ["phone"], logs: Self.logs, teardown: teardown
        ))

        let bare = try CLIDocuments.release(Self.vector("release_result_no_teardown"), of: "atlas").document
        #expect(bare.teardown == nil && bare.origin == .given && bare.readerCommands.count == 2)
        #expect(bare.readerCommands.allSatisfy { $0.hasPrefix("gcloud ") } && bare.readerUnprintable == nil)
        let unprintable = try CLIDocuments.release(Self.edited(#""teardown":{"#, #""reader":{"unprintable":"why"},"teardown":{"#), of: "atlas").document
        #expect(unprintable.readerCommands.isEmpty && unprintable.readerUnprintable == "why")
    }

    @Test("an install that stopped before it asked for its cluster says that nothing in the cloud was deleted")
    func neverAsked() throws {
        let document = try CLIDocuments.release(Self.vector("release_result_handoff"), of: "atlas").document
        let teardown = try #require(document.teardown)
        #expect(teardown.sha256 == InstallFixtures.sha256(teardown.text))
        // The provider logged nothing of a cluster that never was.
        let logs = ReleaseDocument.Logs(auditUntil: nil, systemUntil: nil, metricsUntil: nil, mayHoldAppOutput: false)
        #expect(document == ReleaseDocument(
            name: "atlas", project: "proj-atlas", origin: .given, clusterWasNeverAsked: true, logs: logs, teardown: teardown
        ))
        for name in Self.vectors where name != "release_result_handoff" {
            #expect(try !CLIDocuments.release(Self.vector(name), of: "atlas").document.clusterWasNeverAsked, "\(name)")
        }
    }

    @Test("a word this build does not know never loses the teardown")
    func unknownWords() throws {
        let origin = try CLIDocuments.release(Self.edited(#""project_origin":"setup""#, #""project_origin":"borrowed""#), of: "atlas").document
        #expect(origin.origin == nil && origin.teardown != nil)
        for (action, wiped) in [("wiped", true), ("kept", false), ("untouched", false), ("failed", false), ("a_new_one", false)] {
            let keeper = #""deleted_objects":2,"keeper":{"dir":"/d","action":"\#(action)","reason":"why"}"#
            let document = try CLIDocuments.release(Self.edited(#""deleted_objects":2"#, keeper), of: "atlas").document
            #expect(document.keeper == ReleaseDocument.Keeper(isWiped: wiped, reason: "why") && document.teardown != nil, "\(action)")
        }
    }

    @Test("a document about another instance, of another kind or schema, or that does not say released, is refused")
    func refused() throws {
        let whole = try Self.vector("release_result")
        #expect(failure { _ = try CLIDocuments.release(whole, of: "beacon") }?.kind == .internal)
        #expect(failure { _ = try CLIDocuments.release(Vectors.data("install/abandon.json"), of: "atlas") }?.kind == .internal)
        #expect(failure { _ = try CLIDocuments.release(Self.edited(#""status":"released""#, #""status":"deleting""#), of: "atlas") }?.kind == .internal)
        #expect(failure { _ = try CLIDocuments.release(Self.edited(#"{"schema":2,"#, #"{"schema":3,"#), of: "atlas") }?.kind == .versionSkew)
    }

    @Test("a bucket that holds data is refused under a kind of its own")
    func holdsData() throws {
        let data = try Self.vector("error_bucket_holds_data")
        #expect(CLIDocuments.failure(data)?.kind == .bucketHoldsData)
        #expect(failure { _ = try CLIDocuments.release(data, of: "atlas") }?.kind == .bucketHoldsData)
    }
}
