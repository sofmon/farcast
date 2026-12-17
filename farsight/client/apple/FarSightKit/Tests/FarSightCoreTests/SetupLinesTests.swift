import Foundation
import Testing
@testable import FarSightCore

/// The Swift parser of the three lines against Go's own vectors
/// (`coordinates/lines.json`, which check.sh holds byte for byte to Go's):
/// every entry, read as its kind, gives Go's values or Go's refusal.
@Suite("The setup lines")
struct SetupLinesTests {
    struct File: Decodable {
        let tags: [String: String]
        let absent: String
        let parse: [Entry]
        let check: [Entry]
    }

    struct Entry: Decodable {
        let name: String
        let kind: String
        let text: String
        let want: [String: String]?
        let values: [String: String]?
        let refused: Refusal?
    }

    struct Refusal: Decodable, Equatable {
        let line: String
        let field: String
        let reason: String
    }

    static func file() throws -> File {
        try JSONDecoder().decode(File.self, from: try Vectors.data("coordinates/lines.json"))
    }

    static func values(_ s: SetupLines.SetupLine) -> [String: String] {
        [
            "project": s.project, "number": s.number, "pool": s.pool,
            "reader_provider": s.readerProvider, "writer_provider": s.writerProvider,
            "reader_account": s.readerAccount, "writer_account": s.writerAccount, "node_account": s.nodeAccount,
        ]
    }

    static func values(_ c: SetupLines.DeviceCoordinates) -> [String: String] {
        [
            "project": c.project, "number": c.number, "pool": c.pool,
            "reader_account": c.readerAccount, "writer_account": c.writerAccount, "node_account": c.nodeAccount,
            "region": c.region, "cluster": c.cluster,
        ]
    }

    static func values(_ d: SetupLines.DeviceLine) -> [String: String] {
        ["pool": d.pool, "reader_provider": d.readerProvider, "writer_provider": d.writerProvider]
    }

    /// The setup line a check's `want` names, every field by its code.
    static func setup(_ want: [String: String]) -> SetupLines.SetupLine {
        SetupLines.SetupLine(
            project: want["project"] ?? "", number: want["number"] ?? "", pool: want["pool"] ?? "",
            readerProvider: want["reader_provider"] ?? "", writerProvider: want["writer_provider"] ?? "",
            readerAccount: want["reader_account"] ?? "", writerAccount: want["writer_account"] ?? "",
            nodeAccount: want["node_account"] ?? ""
        )
    }

    /// What an entry reads as: its values by field code, or its refusal.
    static func outcome(_ entry: Entry, checking: Bool) throws -> Result<[String: String], SetupLineFailure> {
        let kind = try #require(SetupLineKind(rawValue: entry.kind), "\(entry.name): a kind of line this build does not know: \(entry.kind)")
        let want: [String: String] = if checking { try #require(entry.want, "\(entry.name) is a check with no want") } else { [:] }
        do throws(SetupLineFailure) {
            switch (kind, checking) {
            case (.setup, false):
                return .success(values(try SetupLines.parseSetupLine(entry.text)))
            case (.deviceCoordinates, false):
                return .success(values(try SetupLines.parseDeviceCoordinates(entry.text)))
            case (.device, false):
                return .success(values(try SetupLines.parseDeviceLine(entry.text)))
            case (.setup, true):
                return .success(values(try SetupLines.checkSetupLine(entry.text, want: setup(want))))
            case (.device, true):
                #expect(Set(want.keys) == ["pool"], "\(entry.name): a device check is held to its pool alone")
                return .success(values(try SetupLines.checkDeviceLine(entry.text, pool: want["pool"] ?? "")))
            case (.deviceCoordinates, true):
                Issue.record("\(entry.name): no check reads a device-coordinates line")
                return .failure(.input)
            }
        } catch {
            return .failure(error)
        }
    }

    /// Holds `entry`'s outcome to the vector's: its values, or its refusal's
    /// three codes.
    static func hold(_ entry: Entry, checking: Bool) throws {
        let got = try outcome(entry, checking: checking)
        switch (got, entry.values, entry.refused) {
        case (.success(let values), let want?, nil):
            #expect(values == want, "\(entry.name)")
        case (.failure(.line(let error)), nil, let want?):
            #expect(Refusal(line: error.line.rawValue, field: error.field.rawValue, reason: error.reason.rawValue) == want, "\(entry.name)")
        default:
            Issue.record("\(entry.name): read as \(got), and Go's vector says values \(String(describing: entry.values)), refused \(String(describing: entry.refused))")
        }
    }

    @Test("the file's tags and absent value are Swift's")
    func tags() throws {
        let file = try Self.file()
        #expect(file.tags == Dictionary(uniqueKeysWithValues: SetupLineKind.allCases.map { ($0.rawValue, $0.tag) }))
        #expect(file.absent == SetupLines.absentField)
        #expect(SetupLineKind.allCases.map(\.fieldCount) == [9, 9, 4])
    }

    @Test("every parse entry, 120 of them, gives Go's values or Go's refusal")
    func everyParseEntry() throws {
        let file = try Self.file()
        #expect(file.parse.count == 120)
        var kinds: [String: Int] = [:]
        for entry in file.parse {
            kinds[entry.kind, default: 0] += 1
            try Self.hold(entry, checking: false)
        }
        #expect(kinds == ["setup": 48, "device-coordinates": 48, "device": 24])
    }

    @Test("every check entry, 16 of them, gives Go's values or Go's refusal")
    func everyCheckEntry() throws {
        let file = try Self.file()
        #expect(file.check.count == 16)
        for entry in file.check {
            try Self.hold(entry, checking: true)
        }
        #expect(file.parse.count + file.check.count == 136)
    }

    @Test("an entry of a kind this build does not know fails the run, even one whose line another kind would read")
    func unknownKindFails() throws {
        let setup = try #require(try Self.file().parse.first { $0.name == "setup" })
        let entry = Entry(name: "teleport", kind: "teleport", text: setup.text, want: nil, values: setup.values, refused: nil)
        withKnownIssue("a kind of line this build does not know") {
            try Self.hold(entry, checking: false)
        }
    }

    @Test("the three closed sets are exactly the codes the file's refusals use")
    func closedSets() throws {
        let file = try Self.file()
        let refusals = (file.parse + file.check).compactMap(\.refused)
        #expect(Set(refusals.map(\.line)) == Set(SetupLineKind.allCases.map(\.rawValue)))
        #expect(Set(refusals.map(\.field)) == Set(SetupLineField.allCases.map(\.rawValue)))
        #expect(Set(refusals.map(\.reason)) == Set(SetupLineReason.allCases.map(\.rawValue)))
        #expect(SetupLineField.allCases.count == 13 && SetupLineReason.allCases.count == 7)
    }

    @Test("a check's own bad input is the caller's, never read as the line's")
    func checkInput() throws {
        let file = try Self.file()
        let good = try #require(file.check.first { $0.name == "check_setup" })
        var want = Self.setup(try #require(good.want))
        #expect(throws: Never.self) { try SetupLines.checkSetupLine(good.text, want: want) }
        want.number = "123456789012"
        #expect(throws: SetupLineFailure.input) { try SetupLines.checkSetupLine(good.text, want: want) }
        want.number = ""
        want.pool = "not a pool"
        #expect(throws: SetupLineFailure.input) { try SetupLines.checkSetupLine(good.text, want: want) }
        want = Self.setup(try #require(good.want))
        want.writerAccount = want.readerAccount
        #expect(throws: SetupLineFailure.input) { try SetupLines.checkSetupLine(good.text, want: want) }
        // The line is not read: even an empty one is the input's refusal.
        #expect(throws: SetupLineFailure.input) { try SetupLines.checkSetupLine("", want: want) }

        let device = try #require(file.check.first { $0.kind == "device" && $0.refused == nil })
        let pool = try #require(device.want?["pool"])
        #expect(throws: Never.self) { try SetupLines.checkDeviceLine(device.text, pool: pool) }
        for bad in ["", "Pool0000000000000000000000000000", String(pool.dropLast()), pool + "0", "0" + pool.dropFirst()] {
            #expect(throws: SetupLineFailure.input, "\(bad)") { try SetupLines.checkDeviceLine(device.text, pool: bad) }
            #expect(throws: SetupLineFailure.input, "\(bad)") { try SetupLines.checkDeviceLine("", pool: bad) }
        }
    }

    @Test("the bytes, never the characters: CR LF, a lone CR and a trailing LF read as Go reads them")
    func bytes() throws {
        let file = try Self.file()
        let line = try #require(file.parse.first { $0.name == "setup" }?.text)
        #expect(throws: Never.self) { try SetupLines.parseSetupLine(line + "\n") }
        #expect(throws: SetupLineFailure.line(SetupLineError(line: .setup, field: .line, reason: .shape))) {
            try SetupLines.parseSetupLine(line + "\r\n")
        }
        #expect(throws: SetupLineFailure.line(SetupLineError(line: .setup, field: .line, reason: .shape))) {
            try SetupLines.parseSetupLine(line + "\n\n")
        }
        #expect(throws: SetupLineFailure.line(SetupLineError(line: .setup, field: .line, reason: .absent))) {
            try SetupLines.parseSetupLine("\n")
        }
        // "e" and "é" are not one byte, whatever Swift's string equality says.
        let accented = line.replacingOccurrences(of: "vector-project-1", with: "vector-proje\u{301}ct-1")
        #expect(throws: SetupLineFailure.line(SetupLineError(line: .setup, field: .line, reason: .shape))) {
            try SetupLines.parseSetupLine(accented)
        }
    }

    @Test("each shape at its edges", arguments: [
        (SetupLines.Shape.project, "abcde1", true), (.project, "abcd1", false), (.project, "a" + String(repeating: "b", count: 29), true),
        (.project, "a" + String(repeating: "b", count: 30), false), (.project, "abcde-", false), (.project, "1bcdef", false),
        (.project, "ab-de1", true), (.project, "abCde1", false),
        (.longID, "a" + String(repeating: "0", count: 31), true), (.longID, "a" + String(repeating: "0", count: 30), false),
        (.longID, "a" + String(repeating: "0", count: 32), false), (.longID, "0" + String(repeating: "a", count: 31), false),
        (.longID, "a" + String(repeating: "-", count: 31), false),
        (.shortID, "a" + String(repeating: "0", count: 29), true), (.shortID, "a" + String(repeating: "0", count: 31), false),
        (.number, "0", true), (.number, String(repeating: "9", count: 20), true), (.number, String(repeating: "9", count: 21), false),
        (.number, "", false), (.number, "1a", false),
        (.region, "us-central1", true), (.region, "europe-west10", true), (.region, "northamerica-northeast1", true),
        (.region, "us-central", false), (.region, "us-central123", false), (.region, "us-central1-a", false),
        (.region, "-central1", false), (.region, "us-1", false), (.region, "uscentral1", false), (.region, "us--central1", false),
        (.region, "Us-central1", false),
        (.cluster, "a", true), (.cluster, "farcast-atlas", true), (.cluster, "a" + String(repeating: "b", count: 39), true),
        (.cluster, "a" + String(repeating: "b", count: 40), false), (.cluster, "a-", false), (.cluster, "1a", false),
        (.cluster, "", false), (.cluster, "ab", true), (.cluster, "a1", true),
    ] as [(SetupLines.Shape, String, Bool)])
    func shapes(shape: SetupLines.Shape, value: String, matches: Bool) {
        #expect(SetupLines.matches(shape, value) == matches)
    }

    @Test("a region of more than 40 bytes is out of its shape, though the expression alone would take it")
    func longRegion() throws {
        let region = String(repeating: "a", count: 20) + "-" + String(repeating: "b", count: 19) + "1"
        #expect(region.utf8.count == 41)
        #expect(SetupLines.matches(.region, region))
        let file = try Self.file()
        let line = try #require(file.parse.first { $0.kind == "device-coordinates" && $0.refused == nil }?.text)
        let long = line.replacingOccurrences(of: "europe-west4", with: region)
        #expect(throws: SetupLineFailure.line(SetupLineError(line: .deviceCoordinates, field: .region, reason: .shape))) {
            try SetupLines.parseDeviceCoordinates(long)
        }
        let forty = String(region.dropFirst())
        #expect(throws: Never.self) { try SetupLines.parseDeviceCoordinates(line.replacingOccurrences(of: "europe-west4", with: forty)) }
    }
}
