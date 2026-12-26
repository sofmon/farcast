import Foundation
import Testing
@testable import FarSightCore

/// farcast's stderr under `--events`, line by line, against the runs Go
/// writes as vectors; and what becomes of a line this build does not know.
@Suite("The CLI's progress lines")
struct CLIProgressTests {
    /// A run's lines, each without its newline.
    static func lines(_ name: String) throws -> [String] {
        let text = String(decoding: try Vectors.data("events/\(name)"), as: UTF8.self)
        #expect(text.hasSuffix("\n"), "\(name)")
        return text.dropLast().split(separator: "\n", omittingEmptySubsequences: false).map(String.init)
    }

    static func at(_ time: String) throws -> Date { try Date(time, strategy: .iso8601) }

    static func event(_ state: String, _ extra: String = "", phase: String = "push") -> String {
        #"{"schema":1,"kind":"event","command":"connect","phase":"\#(phase)","state":"\#(state)","at":"2026-12-24T21:00:00Z"\#(extra)}"#
    }

    @Test("every line of every run is one this build knows, but the text of a panic")
    func everyVector() throws {
        let names = try Vectors.names("events", ".txt")
        #expect(Set(names).isSuperset(of: ["not_json.txt", "verify.txt", "warnings.txt"]))
        for name in names where name != "not_json.txt" {
            for line in try Self.lines(name) {
                switch CLIDocuments.progress(line) {
                case .event: break
                case .warning(let warning):
                    if case .unknown(let word) = warning.code { Issue.record("\(name) warns of '\(word)', which this build does not know") }
                case .unknown, .text: Issue.record("\(name) has a line this build does not know")
                }
            }
        }
    }

    @Test("a verification: each phase begun, waited in and ended, with its tries and its bound")
    func verification() throws {
        let bound = try Self.at("2026-12-01T10:10:00Z")
        func event(_ phase: ProgressPhase, _ state: ProgressEvent.State, _ time: String) throws -> ProgressLine {
            .event(ProgressEvent(command: "install", phase: phase, state: state, at: try Self.at("2026-12-01T\(time)Z"), part: nil))
        }
        #expect(try Self.lines("verify.txt").map(CLIDocuments.progress) == [
            event(.verifyTokens, .began, "10:00:00"),
            event(.verifyTokens, .waiting(attempt: 1, retryIn: 5, until: bound), "10:00:00"),
            event(.verifyTokens, .waiting(attempt: 2, retryIn: 10, until: bound), "10:00:05"),
            event(.verifyTokens, .ended, "10:00:15"),
            event(.verifyReadBack, .began, "10:00:15"),
            event(.verifyReadBack, .waiting(attempt: 1, retryIn: 5, until: bound), "10:00:15"),
            event(.verifyReadBack, .waiting(attempt: 2, retryIn: 10, until: bound), "10:00:20"),
            event(.verifyReadBack, .ended, "10:00:30"),
        ])
    }

    @Test("a panic among the lines is text, as it is, and the lines around it are what they were")
    func panicAmongTheLines() throws {
        let read = try Self.lines("not_json.txt").map(CLIDocuments.progress)
        #expect(read.compactMap { if case .text(let text) = $0 { text } else { nil } } == [
            "panic: runtime error: invalid memory address or nil pointer dereference", "", "goroutine 1 [running]:", "main.main()",
        ])
        let rest = read.filter { if case .text = $0 { false } else { true } }
        #expect(try rest == Self.lines("verify.txt").map(CLIDocuments.progress))
    }

    @Test("a warning by its code, and whom it is about")
    func warnings() throws {
        let at = try Self.at("2026-11-12T10:00:00Z")
        func warning(_ code: ProgressWarning.Code, _ instance: String? = nil, role: String? = nil, entry: String? = nil) -> ProgressLine {
            .warning(ProgressWarning(command: "install", code: code, at: at, instance: instance, role: role, entry: entry, left: nil))
        }
        #expect(try Self.lines("warnings.txt").map(CLIDocuments.progress) == [
            warning(.anchorExpired, "beacon", role: "reader"),
            warning(.anchorExpiring, "beacon", role: "writer"),
            warning(.pendingStale, "comet", entry: "install"),
            warning(.pendingStale, "delta", entry: "device"),
            warning(.belowFloor), warning(.regionNotInCatalogue), warning(.regionNotShaped),
        ])
    }

    @Test("a wait says what farcast knew, a part is named where farcast names one, and what was left")
    func optionalFields() throws {
        func state(_ line: String) -> ProgressEvent.State? {
            if case .event(let event) = CLIDocuments.progress(line) { event.state } else { nil }
        }
        #expect(state(Self.event("wait")) == .waiting(attempt: nil, retryIn: nil, until: nil))
        #expect(state(Self.event("wait", #","attempt":3"#)) == .waiting(attempt: 3, retryIn: nil, until: nil))
        #expect(state(Self.event("wait", #","until":"2026-12-24T21:05:00Z""#))
            == .waiting(attempt: nil, retryIn: nil, until: try Self.at("2026-12-24T21:05:00Z")))
        let parts: [(String, ProgressEvent.Part?)] = [
            ("fatline", .fatLine), ("shrike", .shrike), ("technocore", .technoCore), ("datasphered", .dataSphere), ("reader", .reader), ("later", nil),
        ]
        for (word, part) in parts {
            guard case .event(let event) = CLIDocuments.progress(Self.event("begin", #","part":"\#(word)""#)) else {
                Issue.record("\(word)")
                continue
            }
            #expect(event.part == part && event.phase == .push && event.command == "connect", "\(word)")
        }
        let left = #"{"schema":1,"kind":"warning","command":"install","code":"files_left","at":"2026-12-24T21:00:00Z","left":"entry"}"#
        guard case .warning(let warning) = CLIDocuments.progress(left) else { throw ReadFailure(kind: .internal, message: "no warning") }
        #expect(warning.code == .filesLeft && warning.left == "entry" && warning.part == nil)
        let late = #"{"schema":1,"kind":"warning","command":"install","code":"rollout_unfinished","at":"2026-12-24T21:00:00Z","part":"datasphered"}"#
        #expect(try CLIDocuments.progress(late)
            == .warning(ProgressWarning(command: "install", code: .rolloutUnfinished, at: Self.at("2026-12-24T21:00:00Z"), part: .dataSphere)))
        let locked = late.replacing("rollout_unfinished", with: "storage_not_opened")
        #expect(try CLIDocuments.progress(locked)
            == .warning(ProgressWarning(command: "install", code: .storageNotOpened, at: Self.at("2026-12-24T21:00:00Z"), part: .dataSphere)))
    }

    @Test("a phase, a state or a schema this build does not know is passed over, and a code is still a warning")
    func unknownWords() throws {
        for line in [
            Self.event("begin", phase: "later.phase"), Self.event("paused"), Self.event("wait", #","attempt":"two""#),
            #"{"schema":2,"kind":"event","command":"connect","phase":"push","state":"begin","at":"2026-12-24T21:00:00Z"}"#,
            #"{"schema":1,"kind":"note","command":"connect","at":"2026-12-24T21:00:00Z"}"#,
            #"{"schema":1,"kind":"event","command":"connect","phase":"push","state":"begin","at":"yesterday"}"#,
            #"{"schema":1,"kind":"event","command":"connect","phase":"push""#, // cut short
        ] {
            #expect(CLIDocuments.progress(line) == .unknown, "\(line)")
        }
        let later = #"{"schema":1,"kind":"warning","command":"connect","code":"later","at":"2026-12-24T21:00:00Z","new":1}"#
        #expect(try CLIDocuments.progress(later) == .warning(ProgressWarning(command: "connect", code: .unknown("later"), at: Self.at("2026-12-24T21:00:00Z"))))
        // Text, JSON or not, that is no line of farcast's stays as it is.
        for text in ["", "panic: boom", #"{"level":"warn"}"#, "[1]", "{", " " + Self.event("begin")] {
            #expect(CLIDocuments.progress(text) == .text(text), "\(text)")
        }
    }

    @Test("every phase this build has a name for is one farcast's design has, once")
    func phases() {
        let words = [
            "plan.check", "verify.tokens", "verify.read_back", "hand_off", "writer.open", "cluster.create", "cluster.wait", "registry", "health",
            "mint", "push", "deploy", "rollout.wait", "lb.wait", "warm_up", "cluster_read.wait", "read_only.check", "grant", "probe.wait",
            "storage.wait", "storage.unseal", "cluster.delete", "registry.delete", "bucket.delete", "local.erase",
        ]
        let read = words.compactMap { word -> ProgressPhase? in
            if case .event(let event) = CLIDocuments.progress(Self.event("begin", phase: word)) { event.phase } else { nil }
        }
        #expect(read == ProgressPhase.allCases)
        // The wizard's own steps go by the same words.
        #expect(Set(words).isSuperset(of: InstallPhase.allCases.map(\.rawValue)))
    }
}
