import Synchronization
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures

/// A pasteboard of a test's own, which hands on what the app writes to it.
final class TestPasteboard: TextPasteboard {
    private let copy: (String) -> Void
    private(set) var changeCount = 7
    private(set) var text: String?

    init(_ copy: @escaping (String) -> Void = { _ in }) { self.copy = copy }

    func write(_ text: String) {
        copied(text)
        copy(text)
    }

    func clear() {
        changeCount += 1
        text = nil
    }

    /// The operator copies `text` in another app.
    func copied(_ text: String) {
        changeCount += 1
        self.text = text
    }
}

extension InstallModel {
    /// For a test that looks at what was copied, and at no paste.
    convenience init(
        flow: InstallFlow, runner: any InstallRunner, open: @escaping (ConsoleAddress) -> Void, copy: @escaping (String) -> Void
    ) {
        self.init(flow: flow, runner: runner, open: open, pasteboard: TestPasteboard(copy))
    }
}

/// Who owns a run (docs/design/install-wizard-design.md §6): what the model
/// does with one the wizard waits for no more, with a second wizard, with the
/// app's ledger, and with the line it was given.
@Suite("Install: who owns a run")
struct InstallModelTests {
    /// Answers a run when the test says so. A read that is cancelled answers
    /// by itself, as one does whose child was ended, but only once the test
    /// lets it: a child may take its time.
    private nonisolated final class Late: InstallRunner {
        struct Call: Sendable {
            var command: InstallCommand
            var isCancelled = false
            var reply: InstallReply?
            var said: [InstallProgress] = []
        }

        private let calls = Mutex<[Call]>([])

        var asked: [InstallCommand] { calls.withLock { $0.map(\.command) } }
        func isCancelled(_ at: Int) -> Bool { calls.withLock { $0.indices.contains(at) && $0[at].isCancelled } }
        func answer(_ at: Int, _ reply: InstallReply) { calls.withLock { $0[at].reply = reply } }
        func say(_ at: Int, _ said: InstallProgress) { calls.withLock { $0[at].said.append(said) } }

        func run(_ command: InstallCommand, secret: Passphrase?, progress: @escaping @Sendable (InstallProgress) -> Void) async -> InstallReply {
            let at = calls.withLock {
                $0.append(Call(command: command))
                return $0.count - 1
            }
            // Until it is answered, however long that takes: beside the other
            // hosted suites a test gets its next turn on the main actor
            // minutes later, and a farcast that gave up by the clock would
            // have answered for it. One that a test never answers ends with
            // the tests, and looks more seldom after its first seconds.
            var looks = 0
            while true {
                looks += 1
                let pause = Duration.milliseconds(looks < 2_000 ? 2 : 20)
                // A cancelled sleep returns at once, which this must not spin
                // on.
                await Task.detached { try? await Task.sleep(for: pause) }.value
                let (said, reply) = calls.withLock {
                    if Task.isCancelled { $0[at].isCancelled = true }
                    defer { $0[at].said = [] }
                    return ($0[at].said, $0[at].reply)
                }
                said.forEach(progress)
                if let reply { return reply }
            }
        }
    }

    private struct Bench {
        let farcast = Late()
        let board = TestPasteboard()
        let runs = AppRuns()
        let model: InstallModel
        var flow: InstallFlow { model.flow }

        init(_ flow: InstallFlow = InstallFixtures.flow(farcastConfirmed: true, timeZone: "Europe/Amsterdam")) {
            model = InstallModel(flow: flow, runner: farcast, runs: runs, open: { _ in }, pasteboard: board)
        }

        /// The limit is for what never comes, and counts turns on the main
        /// actor, as `InstallHosted.settle` does and for its reason.
        func until(_ what: String, _ isDone: () -> Bool) async throws {
            for _ in 0..<4_000 {
                if isDone() { return }
                try await Task.sleep(for: .milliseconds(2))
            }
            try #require(Bool(false), "never: \(what)")
        }

        /// The next run answers with what the fixtures' farcast would.
        @discardableResult
        func answer(_ reply: InstallReply? = nil, from fixtures: InstallFixtureRunner) async throws -> InstallReply {
            let command = try #require(flow.running, "nothing runs")
            let at = farcast.asked.count - 1
            try await until("\(command) asked for") { farcast.asked.count > at && farcast.asked.last == command }
            var said = reply
            if said == nil { said = await fixtures.run(command) { _ in } }
            let answer = try #require(said)
            let count = farcast.asked.count
            farcast.answer(count - 1, answer)
            try await until("the answer to \(command)") { flow.running != command || farcast.asked.count > count }
            return answer
        }

        /// A pending install's setup on screen, whose line may be pasted. It
        /// takes three runs: the listing, whether this farcast can install,
        /// and the setup.
        func atGoogle(_ fixtures: InstallFixtureRunner) async throws {
            model.send(.look)
            try await start(1)
            try await answer(from: fixtures)
            model.send(.goOn("copper-kettle"))
            for run in 2...3 {
                try await start(run)
                try await answer(from: fixtures)
            }
            try #require(flow.screen == .google && flow.setup != nil, "\(flow.screen)")
        }

        func start(_ count: Int) async throws {
            try await until("run \(count)") { farcast.asked.count == count }
        }
    }

    private static let listing = InstallListing(pending: [PendingInstall(name: "copper-kettle", kind: .install, state: .setupShown, ageDays: 0, stale: false)])

    // MARK: - A run let go of

    @Test("a read the wizard lets go of is cancelled, and one it goes on waiting for is not")
    func readLetGo() async throws {
        let bench = Bench()
        bench.model.send(.look)
        try await bench.start(1)
        // Nothing this screen takes.
        bench.model.send(.confirm)
        #expect(bench.flow.running == .listing)
        try await Task.sleep(for: .milliseconds(20))
        #expect(!bench.farcast.isCancelled(0))
        bench.model.send(.startNew)
        try await bench.start(2)
        try await bench.until("the listing cancelled") { bench.farcast.isCancelled(0) }
        #expect(bench.flow.running == .offer && !bench.farcast.isCancelled(1))
        // Back on the first step with no run in its place.
        bench.model.send(.goAhead)
        try #require(bench.flow.screen == .basics && bench.flow.running == .offer)
        bench.model.send(.back)
        #expect(bench.flow.running == nil && bench.flow.screen == .before)
        try await bench.until("the offer cancelled") { bench.farcast.isCancelled(1) }
    }

    /// The same read again is told from the first only by whoever started
    /// both: the first one's end, however late, must not be taken for it.
    @Test("a read asked for anew has its own answer, whichever of the two comes first", arguments: [true, false])
    func sameReadAgain(_ isLateLast: Bool) async throws {
        let bench = Bench()
        bench.model.send(.look)
        try await bench.start(1)
        bench.model.send(.home)
        try await bench.start(2)
        #expect(bench.farcast.asked == [.listing, .listing] && bench.flow.running == .listing)
        let ended = InstallReply.failed(InstallFailure(kind: .timeout, message: "it was ended"))
        if !isLateLast {
            bench.farcast.answer(0, ended)
            try await Task.sleep(for: .milliseconds(30))
            #expect(bench.flow.running == .listing && bench.flow.failure == nil, "the first one's end is taken for the second's")
        }
        bench.farcast.answer(1, .listing(Self.listing))
        try await bench.until("the listing") { bench.flow.running == nil }
        #expect(bench.flow.listing == Self.listing && bench.flow.failure == nil)
        if isLateLast {
            bench.farcast.answer(0, ended)
            try await Task.sleep(for: .milliseconds(30))
            #expect(bench.flow.listing == Self.listing && bench.flow.failure == nil)
        }
    }

    // MARK: - A run that makes or sends something

    @Test("a run that makes or sends something is never cancelled, whatever is pressed, and no other wizard takes its place meanwhile")
    func writeKept() async throws {
        let bench = Bench(), fixtures = InstallFixtureRunner(course: .unfinishedInstalls, pace: 0)
        try await bench.atGoogle(fixtures)
        let setup = try #require(bench.flow.setup)
        bench.model.paste(InstallFixtures.cloudShellLines(setup)[0].text)
        bench.model.send(.goAhead)
        try await bench.start(4)
        #expect(bench.runs.ledger.write == .step && !bench.runs.ledger.mayChangePaths)
        for action in [InstallAction.home, .back, .startNew, .goOn("misty-garden"), .notNow, .look, .remove("copper-kettle")] { bench.model.send(action) }
        let before = bench.flow, other = Late()
        #expect(!bench.model.restart(flow: InstallFixtures.flow(farcastConfirmed: true), runner: other))
        #expect(bench.flow == before && other.asked.isEmpty, "a new wizard came while a run was at work")
        try await Task.sleep(for: .milliseconds(30))
        #expect(!bench.farcast.isCancelled(3) && bench.farcast.asked.count == 4)

        try await bench.answer(from: fixtures)
        try await bench.start(5)
        #expect(bench.flow.running == .plan(.install, name: "copper-kettle") && bench.runs.ledger.write == .step)
        try await bench.answer(from: fixtures)
        #expect(bench.runs.ledger == RunLedger() && bench.flow.canConfirm)
        bench.model.send(.confirm)
        try await bench.start(6)
        #expect(bench.runs.ledger.write == .confirm && !bench.model.restart(flow: InstallFixtures.flow(farcastConfirmed: true), runner: other))
        try await Task.sleep(for: .milliseconds(30))
        #expect(!bench.farcast.isCancelled(5))
        bench.farcast.answer(5, .failed(InstallFailure(kind: .internal, message: "it stopped")))
        try await bench.start(7)
        #expect(bench.flow.failure?.message == "it stopped" && bench.runs.ledger.mayChangePaths, "the look that follows is a read")
    }

    @Test("over a read the wizard starts anew, and what the old one's run says is not heard")
    func restarts() async throws {
        let bench = Bench()
        bench.model.send(.look)
        try await bench.start(1)
        let other = Late()
        #expect(bench.model.restart(flow: InstallFixtures.flow(farcastConfirmed: true), runner: other))
        try await bench.until("the old read cancelled") { bench.farcast.isCancelled(0) }
        try await bench.until("the new one") { other.asked == [.listing] }
        bench.farcast.answer(0, .listing(Self.listing))
        try await Task.sleep(for: .milliseconds(30))
        #expect(bench.flow.listing == nil && bench.flow.running == .listing)
        other.answer(0, .listing(InstallListing()))
        try await bench.until("the new listing") { bench.flow.running == nil }
        #expect(bench.flow.listing == InstallListing())
    }

    @Test("while something else in the app has farcast make or send something, a run of the wizard's that would is not started, and says why")
    func besideAnother() async throws {
        let bench = Bench(), fixtures = InstallFixtureRunner(course: .unfinishedInstalls, pace: 0)
        try await bench.atGoogle(fixtures)
        #expect(bench.runs.begin(.copy))
        let setup = try #require(bench.flow.setup)
        bench.model.paste(InstallFixtures.cloudShellLines(setup)[0].text)
        bench.model.send(.goAhead)
        // It looks what is held now, which a read may.
        try await bench.start(4)
        #expect(bench.farcast.asked.last == .listing && bench.flow.failure?.kind == .runInProgress)
        #expect(bench.runs.ledger.write == .copy, "a run that never began ended the other's")
        bench.runs.end(.copy)
        #expect(bench.runs.begin(.step))
    }

    // MARK: - The line that was pasted

    /// What became of the line between its paste and the check's end.
    enum Fate: String, CaseIterable, Sendable {
        case checked, copiedSince, refused, cleared, typed
    }

    @Test("the pasteboard is cleared of the line once its check succeeded, and of nothing else", arguments: Fate.allCases)
    func clearsThePaste(_ fate: Fate) async throws {
        let bench = Bench(), fixtures = InstallFixtureRunner(course: .unfinishedInstalls, pace: 0)
        try await bench.atGoogle(fixtures)
        let line = InstallFixtures.cloudShellLines(try #require(bench.flow.setup))[0].text
        bench.board.copied(line)
        if fate == .typed { bench.model.edit { $0.pasted = line } } else { bench.model.paste(line) }
        #expect(bench.flow.pastedLine.line != nil && bench.board.text == line)
        if fate == .cleared {
            // Emptied, and the same text put back by another way.
            bench.model.edit { $0.pasted = "" }
            bench.model.edit { $0.pasted = line }
        }
        if fate == .copiedSince { bench.board.copied("something of the operator's") }
        bench.model.send(.goAhead)
        try await bench.start(4)
        #expect(bench.board.text != nil, "cleared before the check answered")
        guard fate != .refused else {
            bench.farcast.answer(3, .failed(InstallFailure(kind: .timeout, message: "not in yet")))
            try await bench.start(5)
            try await bench.answer(from: fixtures)
            #expect(bench.board.text == line, "a line that is still to be checked is gone")
            // Another try at the same line.
            bench.model.send(.tryAgain)
            try await bench.start(6)
            bench.farcast.answer(5, .verified)
            try await bench.start(7)
            #expect(bench.board.text == nil)
            return
        }
        bench.farcast.answer(3, .verified)
        try await bench.start(5)
        #expect(bench.board.text == [.checked: nil, .copiedSince: "something of the operator's", .cleared: line, .typed: line][fate] ?? nil)
    }

    // MARK: - Quitting

    @Test("a quit says in words what it does to the run at work, and nothing where there is none")
    func quitWords() throws {
        func words(_ kind: RunKind?) -> QuitWords? {
            var ledger = RunLedger()
            if let kind { _ = ledger.begin(kind) }
            ledger.begun()
            return QuitWords(ledger)
        }
        #expect(words(nil) == nil && words(.read) == nil)
        let goesOn = try #require(words(.confirm))
        #expect(goesOn.isQuitFirst && goesOn.text.contains("goes on, finishes, and writes down what it did"))
        #expect(goesOn.text.contains("FarCast finds that when you open it again") && goesOn.text.filter { $0 == "." }.count == 1, "one sentence")
        for kind in [RunKind.step, .copy] {
            let asks = try #require(words(kind))
            #expect(!asks.isQuitFirst && asks.title.hasSuffix("?") && !asks.text.contains("goes on"), "\(kind)")
        }
        #expect(Set([RunKind.step, .copy, .confirm].compactMap { words($0)?.title }).count == 3)
        // The checks before a confirm, which a quit ends with the confirm.
        for held in [nil, OnlyCopy(nil, isComing: true)] {
            var ledger = RunLedger()
            _ = ledger.begin(.confirm)
            ledger.hold(held)
            let before = try #require(QuitWords(ledger))
            #expect(!before.isQuitFirst && before.title == "Quit before farcast begins?" && !before.text.contains("goes on"))
            #expect(before.text.contains("farcast has not begun what you said yes to") && before.text.contains("nothing of it is done"))
        }
    }

    /// What a quit asks, answers and does to farcast's starts, as the app's
    /// own `quit` hands them over.
    private final class Quit {
        var asked: [String] = []
        var starts: [Bool] = []
        /// What happens as each question is read, and as starts are shut off.
        var whileAsking: () -> Void = {}
        var asItShuts: () -> Void = {}
        var answers: [Bool] = []

        func ask(_ runs: AppRuns) -> Bool {
            runs.mayQuit(asks: {
                asked.append($0.title)
                whileAsking()
                whileAsking = {}
                return answers.isEmpty || answers.removeFirst()
            }, mayStart: {
                starts.append($0)
                guard !$0 else { return }
                asItShuts()
                asItShuts = {}
            })
        }
    }

    private static let before = "Quit before farcast begins?", atWork = "farcast is still at work"

    @Test("a confirm that begins while the quit asks is asked about anew, up to the last moment, and nothing starts after that")
    func quitWhileItBegins() {
        func confirming() -> AppRuns {
            let runs = AppRuns()
            #expect(runs.begin(.confirm))
            return runs
        }
        // It does not begin.
        var quit = Quit(), runs = confirming()
        #expect(quit.ask(runs) && quit.asked == [Self.before] && quit.starts == [false])
        // While they read, and between their yes and the end of all starts.
        for isLast in [false, true] {
            (quit, runs) = (Quit(), confirming())
            let begins = { [runs] in runs.begun() }
            if isLast { quit.asItShuts = begins } else { quit.whileAsking = begins }
            #expect(quit.ask(runs) && quit.asked == [Self.before, Self.atWork] && quit.starts == [false, true, false], "\(isLast)")
            // They stay, now that they know: and farcast can be started.
            (quit, runs) = (Quit(), confirming())
            let again = { [runs] in runs.begun() }
            if isLast { quit.asItShuts = again } else { quit.whileAsking = again }
            quit.answers = [true, false]
            #expect(!quit.ask(runs) && quit.starts == [false, true], "\(isLast)")
        }
        // They stay at once.
        (quit, runs) = (Quit(), confirming())
        quit.answers = [false]
        #expect(!quit.ask(runs) && quit.starts.isEmpty)
        // It has begun, and it ends while they read: there is nothing to say.
        (quit, runs) = (Quit(), confirming())
        runs.begun()
        quit.whileAsking = { [runs] in runs.end(.confirm) }
        #expect(quit.ask(runs) && quit.asked == [Self.atWork] && quit.starts.last == false)
        // Nothing is at work.
        quit = Quit()
        #expect(quit.ask(AppRuns()) && quit.asked.isEmpty && quit.starts == [false])
    }

    @Test("a run that is refused beside a confirm, and a read that is not, take nothing back of its having begun, and the next one is still to begin")
    func staysBegun() {
        let runs = AppRuns()
        #expect(runs.begin(.confirm) && runs.ledger.isStillToBegin)
        runs.begun()
        #expect(!runs.begin(.step) && !runs.begin(.confirm) && runs.begin(.read))
        runs.end(.read)
        #expect(runs.ledger.quitting == .tells)
        runs.end(.confirm)
        #expect(runs.ledger == RunLedger() && runs.begin(.confirm) && runs.ledger.isStillToBegin)
    }

    @Test("a confirm that begins is known to the quit at once, though the main actor has had no turn since, and the next one is still to begin")
    func begunIsKnownAtOnce() async throws {
        let bench = Bench(), fixtures = InstallFixtureRunner(course: .unfinishedInstalls, pace: 0)
        bench.model.send(.look)
        try await bench.start(1)
        try await bench.answer(from: fixtures)
        for round in [2, 5] {
            bench.model.send(.remove("copper-kettle"))
            try await bench.start(round)
            try await bench.answer(from: fixtures)
            bench.model.send(.confirm)
            #expect(bench.runs.ledger.isStillToBegin, "\(round)")
            try await bench.start(round + 1)
            bench.farcast.say(round, .begun)
            // Nothing here awaits, so nothing on the main actor runs meanwhile.
            let end = ContinuousClock.now + .seconds(20)
            while bench.runs.ledger.isStillToBegin, ContinuousClock.now < end {}
            #expect(!bench.runs.ledger.isStillToBegin, "\(round)")
            bench.farcast.answer(round, .failed(InstallFailure(kind: .timeout, message: "it stopped")))
            try await bench.start(round + 2)
            try await bench.answer(from: fixtures)
        }
    }

    @Test("over a text that would be gone with the app a quit asks, in words of its own, and staying is what Return presses")
    func quitWordsOfAText() throws {
        var ledger = RunLedger()
        ledger.hold(OnlyCopy("a teardown"))
        let here = try #require(QuitWords(ledger))
        #expect(!here.isQuitFirst && here.title.hasSuffix("?") && here.text.contains("Copy it first") && !here.text.contains("a teardown"))
        _ = ledger.begin(.confirm)
        ledger.begun()
        ledger.hold(OnlyCopy(nil, isComing: true))
        let coming = try #require(QuitWords(ledger))
        #expect(!coming.isQuitFirst && coming.title.hasSuffix("?") && coming.text.contains("goes on and finishes") && coming.text.contains("Wait for it"))
        #expect(here.title != coming.title)
        // What is in an answer that nobody could read is not known.
        ledger.end(.confirm)
        ledger.hold(OnlyCopy("an answer", isUnread: true))
        let unread = try #require(QuitWords(ledger))
        #expect(!unread.isQuitFirst && unread.title.hasSuffix("?") && unread.text.contains("may be in it") && unread.text.contains("Copy it first"))
        #expect(!unread.text.contains("an answer") && !unread.text.contains("It takes out") && !unread.text.contains("print it again"))
        // What no page shows now nobody can copy first.
        ledger.hold(OnlyCopy("a teardown", isKeptBack: true))
        let kept = try #require(QuitWords(ledger))
        #expect(!kept.isQuitFirst && kept.title.hasSuffix("?") && kept.text.contains("may be the only copy") && kept.text.contains("once the other farcast is done"))
        #expect(!kept.text.contains("Copy it first") && !kept.text.contains("a teardown") && kept.title != here.title)
    }

    @Test("the app's ledger follows the text that a removal leaves with the app alone, from the wizard itself, until it is copied or the page is left")
    func ledgerKnowsTheText() async throws {
        let bench = Bench()
        bench.model.send(.look)
        try await bench.start(1)
        bench.farcast.answer(0, .listing(Self.listing))
        try await bench.until("the listing") { bench.flow.listing != nil }
        bench.model.send(.remove("copper-kettle"))
        try await bench.start(2)
        let text = "a teardown", teardown = Teardown.block(text: text, sha256: "its-sum")
        bench.farcast.answer(1, .plan(PlanDocument(
            command: .abandon, instance: "copper-kettle", digest: "d", project: "made-up", region: "north-one1", cluster: "farcast-copper-kettle", facts: [.teardown(teardown)]
        )))
        try await bench.until("the plan") { bench.flow.canConfirm }
        #expect(bench.runs.ledger.atStake == nil, "farcast prints it again")
        bench.model.send(.confirm)
        #expect(bench.runs.ledger.quitting == .asks && bench.runs.ledger.atStake == nil && bench.runs.ledger.isStillToBegin)
        try await bench.start(3)
        bench.farcast.say(2, .begun)
        try await bench.until("the removal at work") { !bench.runs.ledger.isStillToBegin }
        #expect(bench.runs.ledger.quitting == .asks && bench.runs.ledger.atStake?.isComing == true)
        let journey = InstallJourney(model: bench.model)
        #expect(journey.whileErasing.contains("Keep FarCast itself open"), "the page asks for no less than the quit does")
        bench.model.edit { $0.teardownSeen = true }
        #expect(journey.whileErasing.contains(InstallWords.whileInstalling) && bench.runs.ledger.quitting == .tells, "it has run already")
        bench.model.edit { $0.teardownSeen = false }
        bench.farcast.answer(2, .abandoned(AbandonDocument(name: "copper-kettle", teardown: teardown)))
        try await bench.until("the removal") { bench.flow.screen == .removed(.abandon) }
        #expect(bench.runs.ledger.quitting == .asks && bench.runs.ledger.atStake?.isComing == false)
        bench.model.copy("another text")
        #expect(bench.runs.ledger.quitting == .asks)
        bench.model.copy(text)
        #expect(bench.runs.ledger.quitting == .silent)
        bench.model.copy("another text")
        bench.model.send(.home)
        #expect(bench.runs.ledger.quitting != .asks && bench.runs.ledger.atStake == nil)
    }

    @Test("a quit asks about the old text of a removal that lost its IDs half way, over the plan made since and once that is agreed to, before farcast begins too")
    func quitOverTheOldText() async throws {
        let bench = Bench(), name = "copper-kettle", title = "Quit without copying the text for Google?"
        func plan(_ teardown: Teardown, _ digest: String) -> InstallReply {
            .plan(PlanDocument(command: .abandon, instance: name, digest: digest, project: "made-up", region: "north-one1", cluster: "farcast-copper-kettle", facts: [.teardown(teardown)]))
        }
        bench.model.send(.look)
        try await bench.start(1)
        bench.farcast.answer(0, .listing(Self.listing))
        try await bench.until("the listing") { bench.flow.listing != nil }
        bench.model.send(.remove(name))
        try await bench.start(2)
        bench.farcast.answer(1, plan(.block(text: "a teardown", sha256: "its-sum"), "first"))
        try await bench.until("the plan") { bench.flow.canConfirm }
        bench.model.send(.confirm)
        try await bench.start(3)
        bench.farcast.say(2, .begun)
        bench.farcast.answer(2, .failed(InstallFailure(kind: .internal, message: "farcast's words")))
        try await bench.start(4)
        bench.farcast.answer(3, .listing(Self.listing))
        try await bench.until("the look") { bench.flow.running == nil }
        #expect(QuitWords(bench.runs.ledger)?.title == title)
        // Another try finds that the IDs are gone, and has no text.
        bench.model.send(.tryAgain)
        try await bench.start(5)
        bench.farcast.answer(4, plan(.idsGone(reason: "its IDs are gone"), "second"))
        try await bench.until("the new plan") { bench.flow.canConfirm }
        let journey = InstallJourney(model: bench.model)
        #expect(QuitWords(bench.runs.ledger)?.title == title && journey.leaveName == "Leave anyway")
        bench.model.send(.confirm)
        #expect(bench.runs.ledger.isStillToBegin && QuitWords(bench.runs.ledger)?.title == title, "farcast has not begun, and prints no other")
        try await bench.start(6)
        bench.farcast.say(5, .begun)
        try await bench.until("the removal at work") { !bench.runs.ledger.isStillToBegin }
        #expect(QuitWords(bench.runs.ledger)?.title == title)
        // Copied, it is lost no more.
        bench.model.copy("a teardown")
        #expect(QuitWords(bench.runs.ledger)?.title == "farcast is still at work")
        bench.farcast.answer(5, .abandoned(AbandonDocument(name: name, teardown: .idsGone(reason: "its IDs are gone"))))
        try await bench.until("the removal") { bench.flow.screen == .removed(.abandon) }
        bench.model.send(.home)
        #expect(bench.flow.screen == .start && bench.flow.lastTeardown == nil && bench.runs.ledger.atStake == nil)
    }
}
