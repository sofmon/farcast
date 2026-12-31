import Foundation
import Testing
@testable import FarSightCore
import FarSightFixtures

/// The copy of the storage keys (ADR 0021 decision 9): never made over a file
/// that is there, never without a passphrase typed twice, said to be saved
/// only where farcast says it was asked to put it, and never asked for by
/// itself.
@Suite("The copy of the storage keys")
struct KeyCopyTests {
    typealias R = InstallReplies
    typealias Operator = CLIOperatorTests
    static let path = "/Users/op/Documents/birch-storage-keys.yaml"

    static func place(_ verdict: KeyCopyPlace.Verdict = .free, _ path: String = path) -> KeyCopyPlace { KeyCopyPlace(path: path, verdict: verdict) }

    /// Birch, whole and listed on the first screen.
    static func listed() -> InstallFlow { .listing([R.instance("birch", .running, R.whole, reader: .granted)]) }

    /// Birch, just installed, and nothing running.
    static func ready(_ result: ResultDocument = R.result("birch")) -> InstallFlow {
        var flow = InstallFlow.creating()
        flow.reply(.installed(result))
        while flow.running != nil { flow.reply(.storage(.locked)) }
        return flow
    }

    /// The page open on birch, at a place where nothing is.
    static func placed(_ flow: InstallFlow = listed()) -> InstallFlow {
        var flow = flow
        _ = flow.handle(.copyKeys(of: "birch"))
        _ = flow.handle(.placeCopy(place()))
        return flow
    }

    // MARK: - The place

    @Test("a place is free only where nothing is and its folder is there, and any other is said to be what it is", arguments: [
        ("/Users/op/Documents/new.yaml", KeyCopyPlace.Verdict.free), ("/new.yaml", .free), ("/Users/op/Documents/two words é.yaml", .free),
        ("/Users/op/Documents/a file", .taken), ("/Users/op/Documents", .taken), ("/Users/op/Documents/a pipe", .taken),
        ("/Users/op/Nowhere/new.yaml", .noFolder), ("/Users/op/Documents/a file/new.yaml", .noFolder),
        ("new.yaml", .notAPath), ("~/new.yaml", .notAPath), ("", .notAPath), ("/", .notAPath), ("/Users/op/Documents/", .notAPath),
        ("/Users/op/Documents/a\nb", .notAPath), ("/Users/op/Documents/a\0b", .notAPath),
    ])
    func places(_ path: String, _ verdict: KeyCopyPlace.Verdict) {
        let disk = FakeProbe(entries: [
            "/": Fixture.directory, "/Users/op/Documents": Fixture.directory, "/Users/op/Documents/a pipe": .other,
            "/Users/op/Documents/a file": .file(executable: false, worldWritable: false),
        ])
        #expect(KeyCopyPlace(lookingAt: path, probe: disk) == KeyCopyPlace(path: path, verdict: verdict))
        #expect((KeyCopyWords.refusal(verdict) == nil) == (verdict == .free))
    }

    @Test("looking at a place on a real disk makes nothing, and leaves what is there as it is")
    func looksOnly() throws {
        try FileProbeTests.inTemporaryDirectory { root in
            let there = "\(root)/there.yaml", other = "\(root)/\(KeyCopyPlace.suggestedName(for: "birch"))"
            try FileProbeTests.file(there, mode: 0o600)
            let before = try Data(contentsOf: URL(fileURLWithPath: there))
            #expect(KeyCopyPlace(lookingAt: there, probe: LocalFileProbe()).verdict == .taken)
            #expect(KeyCopyPlace(lookingAt: other, probe: LocalFileProbe()).verdict == .free)
            #expect(try FileManager.default.contentsOfDirectory(atPath: root) == ["there.yaml"])
            #expect(try Data(contentsOf: URL(fileURLWithPath: there)) == before)
        }
        #expect(KeyCopyPlace.suggestedName(for: "atlas") == URL(fileURLWithPath: Operator.copy).lastPathComponent)
    }

    // MARK: - The passphrase

    @Test("the two boxes make a passphrase only once both hold the same one that farcast takes, by every byte of it")
    func boxes() throws {
        func entry(_ typed: String, _ again: String) -> PassphraseEntry {
            var entry = PassphraseEntry()
            (entry.typed, entry.again) = (typed, again)
            return entry
        }
        let good = "correct horse battery"
        for (typed, again, state) in [
            ("", "", PassphraseEntry.State.empty), ("", good, .empty), ("four", "four", .tooShort(by: 8)), ("elevenchars", "elevenchars", .tooShort(by: 1)),
            (good, "", .notRepeated), (good, "correct ho", .notRepeated), (good, "correct hose", .different), (good, good + "s", .different), (good, good, .ready),
            (String(repeating: "a", count: 4097), String(repeating: "a", count: 4097), .tooLong),
            // One accent spelled in two ways: the same to Swift, and not to
            // the lock.
            ("caf\u{E9} at the corner", "cafe\u{301} at the corner", .different),
        ] {
            #expect(entry(typed, again).state == state, "\(typed.count), \(again.count)")
            #expect((entry(typed, again).passphrase == nil) == (state != .ready))
        }
        #expect(try #require(entry(good, good).passphrase).withBytes(\.self) == Array(good.utf8))
    }

    @Test("what may keep somebody from typing it again is said, and stops nothing")
    func cautions() {
        for (typed, want) in [
            ("four plain words here", []), (" four plain words", [PassphraseEntry.Caution.edgeSpace]), ("four plain words ", [.edgeSpace]),
            ("vier schöne Wörter", [.unusual]), ("~`!\u{40}#$%^&*()_+ AZaz09", []), ("\u{A0}clés à garder", [.edgeSpace, .unusual]), ("", []),
        ] {
            var entry = PassphraseEntry()
            (entry.typed, entry.again) = (typed, typed)
            #expect(entry.cautions == want, "\(typed.count) characters")
            #expect(entry.state == (typed.isEmpty ? .empty : .ready))
        }
    }

    @Test("no description, no mirror and no dump of the boxes shows what is in them")
    func boxesNeverShown() {
        var entry = PassphraseEntry(), dumped = ""
        (entry.typed, entry.again) = ("correct horse battery", "correct horse")
        dump(entry, to: &dumped)
        for text in [dumped, "\(entry)", String(reflecting: entry), "\([entry])", "\(Optional(entry) as Any)"] { #expect(!text.contains("horse"), "\(text)") }
        #expect(Mirror(reflecting: entry).children.isEmpty && !(entry as Any is any Equatable))
    }

    // MARK: - Whose

    @Test("it is offered for a listed instance with DataSphere, and for none that is removed, unreadable, half handed over or at work")
    func offered() {
        func offers(_ instance: InstanceListing, beside pending: [PendingInstall] = []) -> Bool {
            var flow = InstallFlow.listing([instance], pending: pending)
            let before = flow
            #expect(flow.handle(.copyKeys(of: instance.name)) == nil && (flow == before) == (flow.keyCopy == nil))
            #expect((flow.keyCopy?.name == instance.name) == before.mayCopyKeys(of: instance.name))
            return flow.keyCopy != nil
        }
        let whole = R.instance("birch", .running, R.whole)
        #expect(offers(whole) && offers(R.instance("birch", .unreachable, R.whole)))
        // It is no business of a copy who may read the cluster, or that a part
        // beside DataSphere is missing.
        #expect(offers(R.instance("birch", .running, [.storage], identity: nil)))
        #expect(!offers(R.instance("birch", .running, R.whole.subtracting([.storage]))))
        #expect(!offers(R.instance("birch", .deleting, R.whole)))
        #expect(!offers(whole, beside: [R.pending("birch", .verified)]) && !offers(whole, beside: [R.unread("birch", .recordUnreadable)]))
        #expect(offers(whole, beside: [R.pending("cedar", .verified)]))
        #expect(!offers(R.instance("Birch", .running, R.whole)))
        var busy = whole, broken = whole
        busy.busy = true
        broken.problem = SectionProblem(section: .record, kind: .internal, message: "torn")
        #expect(!offers(busy) && !offers(broken))
        var flow = Self.listed()
        _ = flow.handle(.copyKeys(of: "cedar"))
        #expect(flow.keyCopy == nil, "farcast lists no such instance")
    }

    @Test("at the end of an install it is offered for that one alone, once all of it is made, and nowhere on the way there")
    func atTheEnd() {
        var flow = Self.ready()
        #expect(flow.mayCopyKeys(of: "birch") && !flow.mayCopyKeys(of: "cedar"))
        _ = flow.handle(.copyKeys(of: "birch"))
        #expect(flow.screen == .ready && flow.keyCopy == KeyCopy(of: "birch") && flow.running == nil, "a page that asks for nothing by itself")
        var lacking = R.result("birch")
        lacking.missing = ["reader"]
        #expect(!Self.ready(lacking).mayCopyKeys(of: "birch"))
        for flow in [InstallFlow.cost(), .creating(), .halfWay(), .google(), .abandon(), .releasing(), .basics()] {
            var flow = flow
            let before = flow
            _ = flow.handle(.copyKeys(of: "birch"))
            #expect(flow == before, "\(flow.screen)")
        }
        // The last look found that it is there no more.
        var gone = InstallFlow.creating()
        gone.reply(.installed(R.result("birch", storage: .sealed)))
        gone.fails(.notFound)
        #expect(gone.screen == .ready && gone.isGone && !gone.mayCopyKeys(of: "birch"))
        // Another farcast on this Mac is at work on it.
        var busy = InstallFlow.creating(), record = R.instance("birch", .running, R.whole, reader: .granted)
        busy.reply(.installed(R.result("birch", storage: .sealed)))
        busy.fails(.notFound, held: [record])
        #expect(busy.screen == .ready && busy.mayCopyKeys(of: "birch"))
        record.busy = true
        _ = busy.handle(.tryAgain)
        busy.fails(.notFound, held: [record])
        #expect(busy.screen == .ready && !busy.mayCopyKeys(of: "birch"))
    }

    // MARK: - The page

    @Test("nothing is saved before a place is chosen, or at one where something is, and another place mends it")
    func anotherPlace() {
        var flow = Self.listed()
        _ = flow.handle(.saveCopy)
        #expect(flow == Self.listed(), "there is no page")
        _ = flow.handle(.placeCopy(Self.place()))
        #expect(flow.keyCopy == nil)
        _ = flow.handle(.copyKeys(of: "birch"))
        #expect(!flow.canSaveCopy && flow.handle(.saveCopy) == nil, "no place was chosen")
        for verdict in KeyCopyPlace.Verdict.allCases where verdict != .free {
            _ = flow.handle(.placeCopy(Self.place(verdict)))
            #expect(flow.keyCopy?.place == Self.place(verdict) && !flow.canSaveCopy && flow.handle(.saveCopy) == nil && flow.running == nil, "\(verdict)")
        }
        _ = flow.handle(.placeCopy(Self.place()))
        #expect(flow.canSaveCopy && flow.handle(.saveCopy) == .copyKeys(name: "birch", path: Self.path))
        #expect(flow.running == .copyKeys(name: "birch", path: Self.path) && flow.isCopying)
    }

    @Test("a page can be left with nothing saved, and it goes with the screen it stands over")
    func left() {
        var flow = Self.placed()
        #expect(flow.handle(.leaveCopy) == nil && flow == Self.listed())
        for (flow, action) in [(Self.placed(), InstallAction.goOn("birch")), (Self.placed(), .startNew), (Self.placed(), .home), (Self.placed(Self.ready()), .home), (Self.placed(Self.ready()), .release("birch"))] {
            var flow = flow
            #expect(flow.keyCopy != nil)
            _ = flow.handle(action)
            #expect(flow.keyCopy == nil, "\(action)")
        }
    }

    @Test("while the copy is written the page stays, and nothing else is begun or left")
    func alone() {
        var flow = Self.placed()
        _ = flow.handle(.saveCopy)
        let saving = flow
        for action in InstallFlowTests.actions {
            #expect(flow.handle(action) == nil && flow == saving, "\(action)")
        }
    }

    @Test("a copy that farcast says is where it was asked for is saved, one it could not make is none, and one it cannot tell of is said so")
    func ends() {
        let elsewhere = "/Users/op/Desktop/birch-storage-keys.yaml"
        for (reply, outcome) in [
            (InstallReply.copied(path: Self.path), KeyCopy.Outcome.saved(at: Self.path)),
            (.copied(path: elsewhere), .unknown(KeyCopy.elsewhere(elsewhere, than: Self.path), at: Self.path)),
            (.failed(R.failure(.internal)), .notMade(R.failure(.internal))),
            (.failed(R.failure(.notStarted)), .notMade(R.failure(.notStarted))),
            (.failed(R.failure(.otherCommit)), .notMade(R.failure(.otherCommit))),
            (.failed(R.failure(.answerUnread)), .unknown(R.failure(.answerUnread), at: Self.path)),
        ] {
            for under in [Self.listed(), Self.ready()] {
                var flow = Self.placed(under)
                _ = flow.handle(.saveCopy)
                #expect(flow.reply(reply) == nil, "a copy starts nothing after it")
                #expect(flow.keyCopy?.outcome == outcome && flow.keyCopy?.name == "birch")
                // Another place goes on, and only that; what was said of the
                // last one is over then.
                #expect(flow.keyCopy?.place == nil && !flow.canSaveCopy && flow.handle(.saveCopy) == nil)
                _ = flow.handle(.placeCopy(Self.place(.free, elsewhere)))
                #expect(flow.keyCopy?.outcome == nil && flow.handle(.saveCopy) == .copyKeys(name: "birch", path: elsewhere))
                // On the screen under it nothing changed.
                flow.reply(.copied(path: elsewhere))
                _ = flow.handle(.leaveCopy)
                #expect(flow == under)
            }
        }
        var flow = Self.placed()
        _ = flow.handle(.saveCopy)
        flow.reply(.verified)
        guard case .unknown? = flow.keyCopy?.outcome else { Issue.record("an answer to another question is a copy"); return }
        #expect(KeyCopy.elsewhere(elsewhere, than: Self.path).message.contains(elsewhere) && KeyCopy.elsewhere(elsewhere, than: Self.path).message.contains(Self.path))
    }

    @Test("a copy takes the turn of a read, which is made again after it with what the screen said")
    func afterARead() {
        // The look at the storage that follows an install.
        var flow = InstallFlow.creating()
        flow.reply(.installed(R.result("birch", storage: .starting)))
        #expect(flow.running == .storage("birch"))
        flow = Self.placed(flow)
        #expect(flow.running == .storage("birch") && flow.canSaveCopy, "to open the page is no reason to stop a look")
        #expect(flow.handle(.saveCopy)?.kind == .copy && !flow.isLooking)
        // The look let go of answers late, and is not the one that counts.
        #expect(flow.receive(.storage(.locked), to: .storage("birch")) == nil && flow.storage == .starting && flow.isCopying)
        #expect(flow.reply(.copied(path: Self.path)) == .storage("birch"))
        #expect(flow.keyCopy?.outcome == .saved(at: Self.path))
        flow.reply(.storage(.open))
        #expect(flow.storage == .open && flow.keyCopy?.outcome == .saved(at: Self.path))
        // Nothing of the copy is left once its page is.
        _ = flow.handle(.leaveCopy)
        var without = InstallFlow.creating()
        without.reply(.installed(R.result("birch", storage: .starting)))
        without.reply(.storage(.open))
        #expect(flow == without)

        // The one after a look that failed: why it did still stands.
        var failed = Self.ready(R.result("birch", storage: .sealed))
        _ = failed.handle(.tryAgain)
        failed.reply(.failed(R.failure(.notFound)))
        failed = Self.placed(failed)
        #expect(failed.isLooking && failed.running == .listing && failed.failure?.kind == .notFound)
        _ = failed.handle(.saveCopy)
        #expect(!failed.isLooking && failed.failure?.kind == .notFound)
        #expect(failed.reply(.failed(R.failure(.internal))) == .listing)
        #expect(failed.isLooking && failed.failure?.kind == .notFound && failed.keyCopy?.outcome == .notMade(R.failure(.internal)))
    }

    // MARK: - The operator that runs farcast

    @Test("the passphrase of a copy is on farcast's stdin, and in no argument, environment, description or answer")
    func onStdinAlone() async throws {
        let farcast = try Operator.Farcast(), copy = InstallCommand.copyKeys(name: "atlas", path: Operator.copy)
        let reply = await farcast.run(copy)
        #expect(reply == .copied(path: Operator.copy))
        #expect(farcast.executor.inputs == [nil, nil, Operator.passphrase], "it is given to its own line alone")
        let run = try #require(farcast.executor.invocations.last)
        #expect(run.kind == .copy && run.timeout == nil, "nothing may stop it half way")
        func texts(_ value: some Any) -> [String] {
            var dumped = ""
            dump(value, to: &dumped)
            return ["\(value)", String(reflecting: value), dumped]
        }
        let entry = { var entry = PassphraseEntry(); (entry.typed, entry.again) = (Operator.passphrase, Operator.passphrase); return entry }()
        var said = farcast.executor.invocations.flatMap { $0.arguments + $0.environment.map { "\($0)=\($1)" } + texts($0) }
        said += texts(copy) + texts(try #require(CLICommand(copy))) + texts(reply) + texts(try #require(entry.passphrase)) + texts(entry)
        for word in Operator.passphrase.split(separator: " ") { for text in said { #expect(!text.contains(word), "\(text)") } }
        #expect("\(copy)" == "copy of the keys of atlas")
    }

    @Test("no copy is begun without a passphrase, and one given beside another command goes nowhere")
    func onlyForTheCopy() async throws {
        let farcast = try Operator.Farcast()
        guard case .failed(let failure) = await farcast.cli.run(.copyKeys(name: "atlas", path: Operator.copy), progress: { _ in }) else { throw Operator.Lost() }
        #expect(failure.kind == .usage && farcast.executor.invocations.isEmpty)
        for (command, _) in try Operator.steps() where command.kind != .copy {
            let farcast = try Operator.Farcast()
            try await farcast.prepare(for: command)
            #expect(await farcast.failure(command) == nil)
            #expect(!farcast.executor.inputs.contains(Operator.passphrase), "\(command)")
        }
    }

    @Test("a place that is taken by the time of the run is not given to farcast, nor one whose folder is gone", arguments: [
        ("/Users/you/Documents/atlas-storage-keys.yaml", FileEntry.file(executable: false, worldWritable: false)), ("/Users/you/Documents/atlas-storage-keys.yaml", .other),
        ("/Users/you/Documents", .missing), ("/Users/you/Documents", .other),
    ])
    func takenMeanwhile(_ path: String, _ entry: FileEntry) async throws {
        var disk = Fixture.probe()
        disk.entries["/Users/you/Documents"] = Fixture.directory
        disk.entries[path] = entry == .missing ? nil : entry
        let farcast = try Operator.Farcast(probe: disk), copy = InstallCommand.copyKeys(name: "atlas", path: Operator.copy)
        let failure = try #require(await farcast.failure(copy))
        #expect(failure.kind == .notStarted && failure.message.hasSuffix("so farcast was not begun"))
        #expect(try farcast.lines() == ["version", "instances"])
        // The next write has its turn.
        #expect(await farcast.failure(.verify(name: "atlas", line: nil)) == nil)
    }

    @Test("a copy that farcast says is at another place is not said to be saved, and two spellings of one name are one place")
    func comparesThePlace() async throws {
        let command = InstallCommand.copyKeys(name: "atlas", path: Operator.copy)
        let farcast = try Operator.Farcast(), elsewhere = "/Users/you/Desktop/atlas-storage-keys.yaml"
        try farcast.answer(command, .result(Fixture.exited(0, try Vectors.data("storage/key_export.json", replacing: Operator.copy, with: elsewhere))))
        let failure = try #require(await farcast.failure(command))
        #expect(failure.kind == .answerUnread && failure.message.contains(elsewhere) && failure.message.contains(Operator.copy))

        var disk = Fixture.probe()
        disk.entries["/Users/you/Clés"] = Fixture.directory
        let asked = "/Users/you/Cl\u{E9}s/keys", answered = "/Users/you/Cle\u{301}s/keys"
        let accents = try Operator.Farcast(probe: disk), copy = InstallCommand.copyKeys(name: "atlas", path: asked)
        try accents.answer(copy, .result(Fixture.exited(0, try Vectors.data("storage/key_export.json", replacing: Operator.copy, with: answered))))
        #expect(await accents.failure(copy) == nil)
    }

    @Test("farcast's refusal to write over a file is told in its own words, less the passphrase wherever something says it")
    func farcastsWords() async throws {
        let command = InstallCommand.copyKeys(name: "atlas", path: Operator.copy)
        func refusal(_ message: String) -> ExecutionResult {
            Fixture.exited(1, Data("{\"error\":{\"message\":\"\(message)\",\"code\":1,\"kind\":\"internal\"}}\n".utf8))
        }
        let taken = "\(Operator.copy) already exists; refusing to overwrite it"
        let farcast = try Operator.Farcast()
        try farcast.answer(command, .result(refusal(taken)))
        #expect(await farcast.failure(command) == InstallFailure(kind: .internal, message: taken))
        let said = "panic: \(Operator.passphrase)"
        for end in [refusal(said), Fixture.exited(3, stderr: said), Fixture.exited(2, stderr: said), ExecutionResult(outcome: .launchFailed(said)),
                    Fixture.exited(0, try Vectors.data("storage/key_export.json", replacing: Operator.copy, with: "/\(Operator.passphrase)"))] {
            let farcast = try Operator.Farcast()
            try farcast.answer(command, .result(end))
            let failure = try #require(await farcast.failure(command))
            #expect(!failure.message.contains("horse") && failure.message.contains("not shown"), "\(failure.message)")
        }
        // Blanks at its ends do not hide it from the search.
        let padded = try Passphrase("  correct horse battery  ")
        #expect(!CLIWithheld(.exportKeys("atlas", path: "/p"), secret: padded).from("panic: correct horse battery").contains("horse"))
        #expect(CLIWithheld(.exportKeys("atlas", path: "/p"), secret: try Passphrase(String(repeating: " ", count: 12))).from("two words") == "two words")
    }

    // MARK: - What the operator is told

    @Test("the page says what is lost without a copy, who can read with one, what nobody can bring back, and what the file does not hold")
    func words() {
        let page = (KeyCopyWords.why("birch") + KeyCopyWords.about("birch")).joined(separator: "\n")
        for said in [
            "everything birch has stored is lost for good", "Whoever has both the file and the passphrase can read everything birch has stored.",
            "Nobody can recover the passphrase.", "does not replace the other keys this Mac has for birch", "gets keys of its own: save another copy after that",
        ] { #expect(page.contains(said), "\(said)") }
        #expect(KeyCopyWords.passphraseAdvice.contains("At least 12 characters") && KeyCopyWords.placeAdvice.contains("Not on this Mac alone"))
        #expect(KeyCopyWords.optional.contains("another day"), "it is forced")
        let why = R.failure(.internal)
        let ends: [(KeyCopy.Outcome, String, [String])] = [
            (.saved(at: Self.path), "The copy is saved", [Self.path, "does not keep the passphrase"]),
            (.notMade(why), "No copy was made", [why.message, "Choose another place"]),
            (.unknown(why, at: Self.path), "FarCast cannot tell whether a copy was made", [why.message, "Do not count on a file at \(Self.path)", "Choose another place"]),
        ]
        for (outcome, title, says) in ends {
            #expect(KeyCopyWords.title(outcome) == title)
            for said in says { #expect(KeyCopyWords.text(outcome).joined(separator: "\n").contains(said), "\(said)") }
        }
        // A name of farcast's and a path of the operator's go through Display.
        #expect(!KeyCopyWords.text(.saved(at: "/a\u{202E}b")).joined().unicodeScalars.contains("\u{202E}"))
        #expect(!KeyCopyWords.text(.notMade(InstallFailure(kind: .internal, message: "a\u{202E}b"))).joined().unicodeScalars.contains("\u{202E}"))
        #expect(KeyCopyWords.state(.empty) == nil && KeyCopyWords.state(.tooShort(by: 1)) == "It needs one more character.")
    }

    // MARK: - The prototype

    @Test("the prototype plays a copy that is made, one whose place is taken and one that fails, and each ends saved at another place", arguments: [
        InstallCourse.dataFoundLate, .copyPlaceTaken, .copyFails,
    ])
    func played(_ course: InstallCourse) async throws {
        let runner = InstallFixtureRunner(course: course, pace: 0), name = "steady-anchor", secret = try Passphrase("correct horse battery")
        var flow = InstallFixtures.flow(farcastConfirmed: true)
        func act(_ action: InstallAction) async {
            var next = flow.handle(action)
            while let command = next { next = flow.receive(await runner.run(command, secret: command.kind == .copy ? secret : nil) { _ in }, to: command) }
        }
        await act(.look)
        await act(.copyKeys(of: name))
        #expect(flow.keyCopy?.name == name)
        let first = await runner.choosePlace(KeyCopyPlace.suggestedName(for: name))
        #expect(first.verdict == (course == .copyPlaceTaken ? .taken : .free) && first.path.hasSuffix("/steady-anchor-storage-keys.yaml"))
        await act(.placeCopy(first))
        await act(.saveCopy)
        switch course {
        case .copyPlaceTaken: #expect(flow.keyCopy?.outcome == nil && flow.keyCopy?.place == first)
        case .copyFails:
            guard case .notMade(let failure)? = flow.keyCopy?.outcome else { Issue.record("it did not fail"); return }
            #expect(failure.message.contains("could not be written whole"))
        default: #expect(flow.keyCopy?.outcome == .saved(at: first.path))
        }
        let second = await runner.choosePlace(KeyCopyPlace.suggestedName(for: name))
        #expect(second.verdict == .free && second.path != first.path)
        await act(.placeCopy(second))
        await act(.saveCopy)
        #expect(flow.keyCopy?.outcome == .saved(at: second.path))
        // It refuses what farcast would: no passphrase, a file that is there,
        // and an instance that has no keys.
        for (command, secret) in [(InstallCommand.copyKeys(name: name, path: "/x"), nil), (.copyKeys(name: name, path: second.path), secret), (.copyKeys(name: "nobody", path: "/x"), secret)] {
            guard case .failed = await runner.run(command, secret: secret, progress: { _ in }) else { Issue.record("\(command)"); return }
        }
    }
}
