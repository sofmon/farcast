import Foundation
import Testing
@testable import FarSightCore

/// Who owns a run (docs/design/install-wizard-design.md §6): what may begin
/// beside what, when the paths may change, and what a quit says. All of it
/// follows from `RunKind`.
@Suite("Runs at work")
struct RunLedgerTests {
    @Test("a read may always begin, and beside a run that is more than a read there is no other")
    func oneAtATime() {
        for kind in RunKind.allCases {
            for other in RunKind.allCases {
                var ledger = RunLedger()
                let first = ledger.begin(kind), second = ledger.begin(other)
                #expect(first && second == (kind == .read || other == .read), "\(other) beside \(kind)")
            }
        }
    }

    @Test("a run that is over makes way for the next, and the end of another ends nothing")
    func ends() {
        var ledger = RunLedger()
        let began = ledger.begin(.confirm)
        ledger.end(.read)
        ledger.end(.step)
        let beside = ledger.begin(.step)
        #expect(began && !beside && ledger.write == .confirm)
        ledger.end(.confirm)
        let after = ledger.begin(.step)
        #expect(after && ledger.write == .step)
    }

    @Test("while a run makes or sends something the paths stay, and a quit says what it does to that run: the whole table", arguments: [
        (RunKind.read, true, QuitManner.silent), (.step, false, .asks), (.copy, false, .asks), (.confirm, false, .tells),
    ])
    func table(_ kind: RunKind, _ mayChangePaths: Bool, _ quitting: QuitManner) {
        var ledger = RunLedger()
        #expect(ledger.mayChangePaths && ledger.quitting == .silent && !ledger.asksBeforeQuit)
        _ = ledger.begin(kind)
        ledger.begun()
        #expect(ledger.mayChangePaths == mayChangePaths && ledger.quitting == quitting && ledger.asksBeforeQuit == (quitting == .asks))
        ledger.end(kind)
        #expect(ledger == RunLedger())
    }

    @Test("until farcast is started on a confirm a quit asks, since it ends that one, and what is said of the one before it counts for no other")
    func stillToBegin() {
        var ledger = RunLedger()
        // Of no run at all, and of one that a quit stops anyway.
        ledger.begun()
        #expect(ledger == RunLedger())
        for kind in RunKind.allCases where kind != .confirm {
            _ = ledger.begin(kind)
            let before = ledger
            ledger.begun()
            #expect(ledger == before && !ledger.isStillToBegin, "\(kind)")
            ledger.end(kind)
        }
        for _ in 0..<2 {
            _ = ledger.begin(.confirm)
            // Its text is not lost with a confirm that never begins.
            ledger.hold(OnlyCopy(nil, isComing: true))
            #expect(ledger.isStillToBegin && ledger.quitting == .asks && ledger.asksBeforeQuit && ledger.atStake == nil && !ledger.mayChangePaths)
            ledger.hold(OnlyCopy("a teardown"))
            #expect(ledger.atStake != nil, "one that is here is lost whatever runs")
            ledger.hold(nil)
            // A read beside it is not what was started.
            _ = ledger.begin(.read)
            ledger.end(.read)
            #expect(ledger.isStillToBegin)
            ledger.begun()
            #expect(!ledger.isStillToBegin && ledger.quitting == .tells)
            ledger.end(.confirm)
        }
        #expect(ledger == RunLedger())
    }

    // MARK: - A text that only the app has

    private typealias R = InstallReplies

    /// The wizard with birch's teardown in it at each point of a removal, and
    /// what of it a quit would lose.
    private static let texts: [(String, InstallFlow, OnlyCopy?)] = {
        let block = "the teardown of birch"
        func with(_ flow: InstallFlow, _ change: (inout InstallFlow) -> Void) -> InstallFlow {
            var flow = flow
            change(&flow)
            return flow
        }
        var busy = R.pending("birch", .setupShown)
        busy.busy = true
        let removing = with(.abandon()) { _ = $0.handle(.confirm) }
        let halfWay = with(removing) { $0.fails(.timeout, pending: [R.pending("birch", .setupShown)]) }
        let replanned = with(halfWay) {
            _ = $0.handle(.tryAgain)
            $0.reply(.plan(R.plan(.abandon, "birch", teardown: .idsGone(reason: "its IDs are gone"))))
        }
        let released = with(.releasing()) { $0.reply(.released(R.released("birch"))) }
        let unread = InstallFailure(kind: .answerUnread, message: "half", answer: UnreadAnswer(Data("half a teardown".utf8)))
        return [
            ("no removal at all", .google(), nil),
            ("an install under way", .creating(), nil),
            // farcast plans the same removal again, with the same text.
            ("the plan of an abandon", .abandon(), nil),
            ("an abandon under way", removing, OnlyCopy(block, isComing: true)),
            ("the same, once the text has run", with(.abandon()) { $0.teardownSeen = true; _ = $0.handle(.confirm) }, nil),
            ("an abandon that stopped half way", halfWay, OnlyCopy(block)),
            ("the same, planned again", with(halfWay) { $0.answer($0.handle(.tryAgain)) }, nil),
            // Whatever that one does, it prints this text nowhere here.
            ("the same, its next plan refused beside another farcast", with(halfWay) {
                _ = $0.handle(.tryAgain)
                $0.fails(.runInProgress, pending: [busy])
            }, OnlyCopy(block, isKeptBack: true)),
            ("the same, once that one is done and it is still here", with(halfWay) {
                _ = $0.handle(.tryAgain)
                $0.fails(.runInProgress, pending: [busy])
                _ = $0.handle(.tryAgain)
                $0.reply(.listing(InstallListing(pending: [R.pending("birch", .setupShown)])))
            }, OnlyCopy(block)),
            ("the same, agreed to again", with(halfWay) { $0.answer($0.handle(.tryAgain)); _ = $0.handle(.confirm) }, OnlyCopy(block, isComing: true)),
            // Its IDs went with the first try: that plan has no text, and what
            // is agreed to with it prints none.
            ("an abandon that lost its IDs half way, planned again", replanned, OnlyCopy(block)),
            ("the same, once the text has run", with(replanned) { $0.teardownSeen = true }, nil),
            ("the same, once the text has run, planned once more", with(replanned) {
                $0.teardownSeen = true
                _ = $0.handle(.confirm)
                $0.fails(.timeout, pending: [R.pending("birch", .setupShown)])
                _ = $0.handle(.tryAgain)
                $0.reply(.plan(R.plan(.abandon, "birch", teardown: .idsGone(reason: "its IDs are gone"))))
            }, nil),
            ("the same, agreed to again", with(replanned) { _ = $0.handle(.confirm) }, OnlyCopy(block)),
            ("the same, done", with(replanned) { _ = $0.handle(.confirm); $0.reply(.abandoned(AbandonDocument(name: "birch", teardown: .idsGone(reason: "its IDs are gone")))) }, OnlyCopy(block)),
            ("an abandon done", with(removing) { $0.reply(.abandoned(AbandonDocument(name: "birch", teardown: R.block("birch")))) }, OnlyCopy(block)),
            ("an abandon done, with nothing to paste", with(removing) { $0.reply(.abandoned(AbandonDocument(name: "birch", teardown: .neverShown(reason: "never shown")))) }, OnlyCopy(block)),
            ("the plan of a release", with(.listing([R.instance("birch", .running)])) { $0.answer($0.handle(.release("birch"))) }, nil),
            ("a release under way", .releasing(), OnlyCopy(nil, isComing: true)),
            ("a release that stopped, whose record is here", with(.releasing()) { $0.fails(.timeout, held: [R.instance("birch", .deleting)]) }, nil),
            ("a release whose answer nobody could read, its record still here", with(.releasing()) {
                $0.reply(.failed(unread))
                $0.reply(.listing(InstallListing(instances: [R.instance("birch", .deleting)])))
            }, OnlyCopy("half a teardown", isUnread: true)),
            ("the same, and nobody knows what is here", with(.releasing()) {
                $0.reply(.failed(unread))
                $0.reply(.failed(R.failure(.timeout)))
            }, OnlyCopy("half a teardown", isUnread: true)),
            // Then it deleted nothing, and the next one prints the text.
            ("the same, and no release has begun on it", with(.releasing()) {
                $0.reply(.failed(unread))
                $0.reply(.listing(InstallListing(instances: [R.instance("birch", .running)])))
            }, nil),
            ("a release done", released, OnlyCopy(block)),
            ("the same, once the text has run", with(released) { $0.teardownSeen = true }, nil),
            ("the start again", with(released) { _ = $0.handle(.home) }, nil),
            ("a release done, whose answer nobody could read", with(.releasing()) {
                $0.reply(.failed(unread))
                $0.reply(.listing(InstallListing()))
            }, OnlyCopy("half a teardown", isUnread: true)),
        ]
    }()

    @Test("a quit loses the text that takes a setup out only where no run of farcast prints it again: the whole table")
    func onlyCopies() {
        for (what, flow, only) in Self.texts { #expect(flow.onlyCopy == only, "\(what)") }
    }

    @Test("a quit asks while the app has the only copy of a text, whatever farcast does meanwhile, until that very text is copied")
    func asksForTheText() {
        var ledger = RunLedger()
        ledger.hold(OnlyCopy("the teardown"))
        #expect(ledger.quitting == .asks && ledger.asksBeforeQuit && ledger.atStake != nil)
        // It is no run: another may begin, and the paths may change.
        #expect(ledger.mayChangePaths)
        for kind in RunKind.allCases {
            _ = ledger.begin(kind)
            ledger.begun()
            #expect(ledger.quitting == .asks, "\(kind)")
            ledger.end(kind)
        }
        ledger.copy("another text")
        #expect(ledger.quitting == .asks)
        ledger.copy("the teardown")
        #expect(ledger.quitting == .silent && ledger.atStake == nil)
        // The clipboard holds one text at a time.
        ledger.copy("another text")
        #expect(ledger.quitting == .asks)
        ledger.hold(nil)
        #expect(ledger.quitting == .silent)

        // One that is still to come nobody can have copied.
        let began = ledger.begin(.confirm)
        ledger.begun()
        #expect(began && ledger.quitting == .tells)
        ledger.hold(OnlyCopy(nil, isComing: true))
        #expect(ledger.quitting == .asks && ledger.atStake?.isComing == true)
    }

    @Test("before farcast has begun, a quit loses a text that it will not print, and none that it will")
    func atStakeBeforeItBegins() {
        var ledger = RunLedger()
        _ = ledger.begin(.confirm)
        ledger.hold(OnlyCopy("the teardown", isComing: true))
        #expect(ledger.isStillToBegin && ledger.atStake == nil)
        ledger.hold(OnlyCopy("the teardown"))
        #expect(ledger.isStillToBegin && ledger.atStake == OnlyCopy("the teardown"))
    }

    @Test("nothing that describes the text, or the ledger that holds it, shows it")
    func textNotShown() {
        var ledger = RunLedger()
        ledger.hold(OnlyCopy("the teardown"))
        ledger.copy("the teardown")
        var dumped = ""
        dump(ledger, to: &dumped)
        for said in ["\(ledger)", String(reflecting: ledger), dumped, "\(OnlyCopy("the teardown"))"] { #expect(!said.contains("the teardown"), "\(said)") }
    }

    /// The words must not promise that a run goes on which the quit stops, nor
    /// ask about one it does not touch.
    @Test("a quit is told of only where it stops nothing of the run, and asks only where it does")
    func sameTable() {
        for kind in RunKind.allCases where kind.isWrite {
            #expect((RunRules.quitting(during: kind) == .tells) == (RunRules.action(for: .quit, of: kind) == .letRun), "\(kind)")
        }
        #expect(RunRules.quitting(during: .read) == .silent && RunKind.allCases.count == 4)
    }

    /// The wizard's steps, each beside the line that will run it.
    private static let steps: [(InstallCommand, CLICommand)] = {
        guard let google = CLIProvider(.google) else { return [] }
        let new = InstallInputs(cloud: .google, name: "atlas", project: .new, region: "europe-west1", costLimitCents: 11_050)
        guard let inputs = CLIInstallInputs(new) else { return [] }
        return [
            (.listing, .instances), (.offer, .offer(google)), (.check(new), .check(inputs)), (.setup(new), .setup(inputs)), (.show("atlas"), .show("atlas")),
            (.verify(name: "atlas", line: "a line"), .verify("atlas", lineOnInput: true)),
            (.verify(name: "atlas", line: nil), .verify("atlas", lineOnInput: false)),
            (.plan(.install, name: "atlas"), .plan(.install("atlas"))),
            (.plan(.abandon, name: "atlas"), .plan(.abandon("atlas"))),
            (.plan(.release(deletesData: true), name: "atlas"), .plan(.release("atlas", deletesData: true))),
            (.confirm(.install, name: "atlas", digest: "d"), .confirm(.install("atlas"), digest: "d")),
            (.confirm(.abandon, name: "atlas", digest: "d"), .confirm(.abandon("atlas"), digest: "d")),
            (.confirm(.release(deletesData: false), name: "atlas", digest: "d"), .confirm(.release("atlas", deletesData: false), digest: "d")),
            (.storage("atlas"), .world("atlas")),
        ]
    }()

    @Test("a step of the wizard is of the kind its line of farcast is, and the wizard is busy by that kind alone")
    func sameKind() {
        #expect(Self.steps.count == 14)
        for (step, line) in Self.steps {
            #expect(step.kind == line.kind && step.isWrite == line.kind.isWrite, "\(line.key)")
        }
    }
}
