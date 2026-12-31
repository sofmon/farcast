import Testing
@testable import FarSightCore

/// The design's table of failures and where each leads
/// (docs/design/install-wizard-design.md §9), a row here for each row there
/// and for each rule dated after it: the screen it leaves the wizard on, what
/// that runs, what the operator can press, and whether the page may say that
/// nothing bills.
@Suite("Where each failure leads")
struct InstallFailuresTests {
    private typealias R = InstallReplies

    /// One thing the operator can press, what it runs, and where it leads.
    struct Way: Equatable, CustomStringConvertible {
        var press: InstallAction
        var runs: InstallCommand?
        var to: InstallScreen

        init(_ press: InstallAction, _ runs: InstallCommand?, _ to: InstallScreen) {
            self.press = press
            self.runs = runs
            self.to = to
        }

        var description: String { "\(press): \(runs.map { "\($0)" } ?? "nothing"), \(to)" }
    }

    struct Row: Sendable, CustomTestStringConvertible {
        var testDescription: String
        var flow: InstallFlow
        var screen: InstallScreen
        /// What the wizard runs of itself as it comes there.
        var runs: InstallCommand?
        /// What there is to press then: once that run has answered, where it
        /// is one that nothing is pressed beside.
        var ways: [Way]
        var nothingBills: Bool

        init(_ what: String, _ flow: InstallFlow, _ screen: InstallScreen, runs: InstallCommand? = nil, nothingBills: Bool, _ ways: Way...) {
            testDescription = what
            self.flow = flow
            self.screen = screen
            self.runs = runs
            self.ways = ways
            self.nothingBills = nothingBills
        }
    }

    /// What the page of `flow` has to press, but for the ways that leave it
    /// for the start. A press that does nothing there is none.
    static func ways(_ flow: InstallFlow) -> [Way] {
        var presses: [InstallAction] = []
        let trouble = flow.failure ?? flow.plan?.blocks.first
        switch flow.screen {
        case .start: presses = [.checkFarcast, .goOn("birch")]
        case .before, .basics, .keys: presses = [.goAhead]
        // With its setup on screen, the main button is the check's.
        case .google: presses = flow.setup == nil ? [.tryAgain] : [.goAhead]
        case .checking: presses = [.tryAgain, .back]
        case .cost: presses = [.confirm, .tryAgain]
        case .creating, .ready, .removed: presses = [.tryAgain]
        // A FarCast is not abandoned.
        case .abandon where flow.standing?.record != nil: presses = []
        // farcast's reason may stand over a plan that is good.
        case .abandon, .release: presses = [flow.isPlanOpen ? .confirm : .tryAgain, .deleteData]
        case .explain: presses = []
        }
        // Another try is offered for what failed, and only while nothing runs.
        let isRemoval = flow.screen == .abandon || flow.screen == .release
        if flow.running != nil || (!isRemoval && trouble.map(flow.isOnlyRemovable) == true) || (trouble == nil && flow.screen != .ready) {
            presses.removeAll { $0 == .tryAgain }
        }
        switch flow.screen {
        // Whatever farcast would not release from here is not offered so.
        case .start, .explain:
            let held = flow.listing.map { InstallStanding("birch", in: $0) }
            // Nor where that would delete another install's cluster.
            if held?.canBeReleased == true, !flow.mayBeAnothers("birch") { presses.append(.release("birch")) } else if held?.record == nil, held?.entry != nil { presses.append(.remove("birch")) }
        // Of one that farcast lists no more there is nothing to remove.
        // Nor is what a removal would delete always the install's own.
        case .google, .checking, .cost, .creating: if flow.name != nil, !flow.isGone, !flow.wouldDeleteAnothers { presses.append(flow.removal(of: "birch")) }
        case .before, .basics, .keys, .ready, .abandon, .release, .removed: break
        }
        return presses.compactMap { press in
            var next = flow
            // A release takes the name typed again.
            if press == .confirm { next.retypedName = "birch" }
            let before = next, runs = next.handle(press)
            return runs == nil && next == before ? nil : Way(press, runs, next.screen)
        }
    }

    // MARK: - The table

    /// The wizard on its first screen, and gone on with birch from there.
    private static func goneOn(_ instance: InstanceListing? = nil, pending entry: PendingInstall? = nil) -> InstallFlow {
        var flow = InstallFlow.listing([instance].compactMap(\.self), pending: [entry].compactMap(\.self))
        _ = flow.handle(.goOn("birch"))
        return flow
    }

    /// `flow`, whose run fails so and is followed by a look that finds these.
    private static func failed(_ flow: InstallFlow, _ kind: InstallFailure.Kind, field: SetupLineField? = nil, held instance: InstanceListing? = nil, pending entry: PendingInstall? = nil) -> InstallFlow {
        var flow = flow
        if flow.reply(.failed(R.failure(kind, field: field))) == .listing {
            flow.reply(.listing(InstallListing(instances: [instance].compactMap(\.self), pending: [entry].compactMap(\.self))))
        }
        return flow
    }

    private static func answered(_ flow: InstallFlow) -> InstallFlow {
        var flow = flow
        flow.answer(flow.running)
        return flow
    }

    private static func with(_ flow: InstallFlow, _ reply: InstallReply) -> InstallFlow {
        var flow = flow
        flow.reply(reply)
        return flow
    }

    /// `flow` after a press, and after the look it asks for where that is to
    /// find this.
    private static func pressed(_ flow: InstallFlow, _ action: InstallAction, lists instance: InstanceListing? = nil) -> InstallFlow {
        var flow = flow
        _ = flow.handle(action)
        if let instance { flow.reply(.listing(InstallListing(instances: [instance]))) }
        return flow
    }

    private static let plan = InstallCommand.plan(.install, name: "birch")
    private static let planRemoval = InstallCommand.plan(.abandon, name: "birch")
    private static let planRelease = InstallCommand.plan(.release(deletesData: false), name: "birch")
    private static let verify = InstallCommand.verify(name: "birch", line: nil)
    private static func confirm(_ command: PlanCommand) -> InstallCommand { .confirm(command, name: "birch", digest: "digest-1") }

    private static let yes = Way(.confirm, confirm(.install), .creating)
    private static let again = Way(.tryAgain, plan, .cost)
    private static let erase = Way(.confirm, confirm(.abandon), .abandon)
    private static let remove = Way(.remove("birch"), planRemoval, .abandon)
    private static let delete = Way(.confirm, confirm(.release(deletesData: false)), .release)
    private static let release = Way(.release("birch"), planRelease, .release)

    private static let otherRoute = R.instance("birch", .running, [.boundary], identity: R.identity(.uploadedKey, .googleMadeKey))

    /// The rows of the design's table, in its order. The rows for how the
    /// setup ends in Cloud Shell are `blockRows`.
    static let rows: [Row] = [
        Row("no farcast confirmed", pressed(InstallFlow(timeZone: "Test/East", farcast: nil, candidates: [FarcastCandidate(path: R.farcast)]), .pickFarcast(R.farcast)),
            .start, nothingBills: false, Way(.checkFarcast, .listing, .start)),
        Row("free", pressed(.listing(), .startNew), .before, runs: .offer, nothingBills: true, Way(.goAhead, nil, .basics)),
        Row("free, with its form filled in", .basics(), .basics, nothingBills: true,
            Way(.goAhead, InstallFlow.basics().draft.inputs(in: R.regions).map(InstallCommand.check), .basics)),
        // What it was nobody can say, so no page says what it costs either.
        Row("an entry with no pending.yaml", goneOn(pending: R.unread("birch", .pendingUnrecorded)), .abandon, runs: planRemoval, nothingBills: false, erase),
        Row("the same, its removal planned with no block", with(goneOn(pending: R.unread("birch", .pendingUnrecorded)), .plan(R.plan(.abandon, "birch", teardown: .neverShown(reason: "never shown")))),
            .abandon, nothingBills: false, erase),
        Row("keys_made with no whole keys", failed(goneOn(pending: R.pending("birch", .keysMade)), .installState), .abandon, runs: planRemoval, nothingBills: true, erase),
        Row("keys_made", goneOn(pending: R.pending("birch", .keysMade)), .google, runs: .show("birch"), nothingBills: true, remove),
        Row("setup_shown", goneOn(pending: R.pending("birch", .setupShown)), .google, runs: .show("birch"), nothingBills: true, remove),
        Row("coordinates_received", goneOn(pending: R.pending("birch", .coordinatesReceived)), .checking, runs: verify, nothingBills: true, yes, remove),
        Row("the settle bound reached", failed(.checking(), .timeout, pending: R.pending("birch", .coordinatesReceived)), .checking, nothingBills: true,
            Way(.tryAgain, verify, .checking), Way(.back, nil, .google), remove),
        // Its own line is refused, so another one is what goes on.
        Row("line_refused", failed(.checking(), .lineRefused, field: .number), .google, nothingBills: true, remove),
        Row("setup_mismatch", failed(.checking(), .setupMismatch, pending: R.pending("birch", .coordinatesReceived)), .checking, nothingBills: true,
            Way(.back, nil, .google), remove),
        Row("verified", goneOn(pending: R.pending("birch", .verified)), .cost, runs: plan, nothingBills: true, yes, remove),
        Row("verified, its plan on screen", .cost(), .cost, nothingBills: true, yes, remove),
        Row("the reader's read refused", refused(.forbidden, pending: R.pending("birch", .verified)), .cost, nothingBills: true, again, remove),
        Row("a hand-off unfinished", goneOn(handedOff, pending: R.pending("birch", .verified)), .cost, runs: plan, nothingBills: true, yes, release),
        Row("plan_changed at the confirm", failed(.creating(), .planChanged, pending: R.pending("birch", .verified)), .cost, runs: plan, nothingBills: true, yes, remove),
        Row("the create reached its bound", failed(.creating(), .createUnfinished, held: R.instance("birch", .provisioning)), .creating, nothingBills: false, again, release),
        Row("the create failed, the app opened again", goneOn(R.instance("birch", .error)), .cost, runs: plan, nothingBills: false, yes, release),
        Row("the create was quit, the app opened again", goneOn(R.instance("birch", .provisioning)), .cost, runs: plan, nothingBills: false, yes, release),
        Row("a cluster read in an error state", failed(.creating(), .clusterFailed, held: R.instance("birch", .error)), .creating, nothingBills: false, release),
        Row("unreachable", goneOn(R.instance("birch", .unreachable)), .cost, runs: plan, nothingBills: false, yes, release),
        Row("running, not connected", goneOn(R.instance("birch", .running)), .cost, runs: plan, nothingBills: false, yes, release),
        Row("connected, the reader not granted", goneOn(R.instance("birch", .running, [.boundary, .monitor])), .cost, runs: plan, nothingBills: false, yes, release),
        Row("the reader granted, no kernel", goneOn(R.instance("birch", .running, [.boundary, .monitor], reader: .granted)), .cost, runs: plan, nothingBills: false, yes, release),
        Row("pending.yaml unreadable", goneOn(pending: R.unread("birch", .recordUnreadable)), .explain(.unreadable), nothingBills: false),
        // The FarCast it is added to bills.
        Row("a device add", goneOn(pending: R.pending("birch", .verified, kind: .deviceAdd)), .explain(.deviceAdd), nothingBills: false),
        Row("stale, 7 days or more", .listing(pending: [R.pending("birch", .setupShown, ageDays: 7)]), .start, nothingBills: false,
            Way(.goOn("birch"), .show("birch"), .google), remove),
    ]

    /// An install handed over to its record, which stopped before it asked
    /// for a cluster.
    private static let handedOff = R.instance("birch", .provisioning, asked: false)

    /// The rules dated after the table: what the listing after a failure
    /// makes of it.
    static let laterRows: [Row] = [
        Row("a setup refused over its name", failed(pressed(answered(pressed(.basics(), .goAhead)), .goAhead), .nameTaken), .basics, nothingBills: true,
            Way(.goAhead, InstallFlow.basics().draft.inputs(in: R.regions).map(InstallCommand.check), .basics)),
        Row("a hand-off that stopped as it was agreed to", failed(.creating(), .timeout, held: handedOff, pending: R.pending("birch", .verified)), .creating, nothingBills: true, again, release),
        Row("a setup asked for again that is an instance by now", failed(goneOn(pending: R.pending("birch", .setupShown)), .nameTaken, held: R.instance("birch", .provisioning)),
            .google, nothingBills: false, again, release),
        Row("a check of one that is an instance by now", failed(.checking(), .installState, held: R.instance("birch", .provisioning)), .checking, nothingBills: false,
            again, Way(.back, nil, .google), release),
        // It may have meant an instance: the look says that it is none.
        Row("a check that has no line yet", failed(.checking(), .installState, pending: R.pending("birch", .setupShown)), .checking, nothingBills: true,
            Way(.tryAgain, .verify(name: "birch", line: R.line("birch")), .checking), Way(.back, nil, .google), remove),
        Row("nothing listed of an install agreed to", failed(.creating(), .timeout), .creating, nothingBills: false, Way(.tryAgain, .listing, .start)),
        // Who removed it may have made it first.
        Row("nothing listed of a setup asked for again", failed(goneOn(pending: R.pending("birch", .setupShown)), .notFound), .google, nothingBills: false,
            Way(.tryAgain, .listing, .start)),
        Row("nothing listed of an abandon whose answer was lost", failed(abandoning, .answerUnread), .removed(.abandon), nothingBills: false),
        Row("nothing listed of a release whose answer was lost", failed(.releasing(), .answerUnread), .removed(.release(deletesData: false)), nothingBills: false),
        Row("an abandon of what is an instance by now", failed(abandoning, .installState, held: R.instance("birch", .provisioning)), .abandon, nothingBills: false),
        Row("the same, by the plan that farcast blocks",
            with(
                with(goneOn(pending: R.unread("birch", .pendingUnrecorded)), .plan(R.plan(.abandon, "birch", blocks: [R.failure(.installState)]))),
                .listing(InstallListing(instances: [R.instance("birch", .provisioning)]))
            ),
            .abandon, nothingBills: false),
        Row("a release that stopped after it began", failed(.releasing(), .timeout, held: R.instance("birch", .deleting)), .release, runs: planRelease, nothingBills: false, delete),
        Row("a release that stopped before it began", failed(.releasing(), .timeout, held: R.instance("birch", .running)), .release, runs: planRelease, nothingBills: false, delete),
        Row("a release gone on with", goneOn(R.instance("birch", .deleting)), .release, runs: planRelease, nothingBills: false, delete),
        Row("the storage holds data, by the plan", releasePlan(blocks: .bucketHoldsData), .release, nothingBills: false,
            Way(.tryAgain, planRelease, .release), Way(.deleteData, .plan(.release(deletesData: true), name: "birch"), .release)),
        Row("the storage holds data, found after the yes",
            with(failed(.releasing(), .bucketHoldsData, held: R.instance("birch", .running)), .plan(R.plan(.release(deletesData: false), "birch", stored: .notCounted(.readerFailed)))),
            // It may be gone since, so the release that keeps it is there too.
            .release, nothingBills: false, delete, Way(.deleteData, .plan(.release(deletesData: true), name: "birch"), .release)),
        Row("a part that was not made", with(.creating(), .installed(R.result("birch", other: ["technocore": .missing]))), .ready, nothingBills: false, again),
        Row("one made another way", goneOn(otherRoute), .explain(.anotherRoute), nothingBills: false, release),
        Row("a hand-off that another way made", goneOn(R.instance("birch", .provisioning, identity: R.identity(.certificate, .googleMadeKey), asked: false), pending: R.pending("birch", .verified)),
            .explain(.anotherRoute), nothingBills: true, release),
        Row("one whose keys are elsewhere", goneOn(R.instance("birch", .running, [.boundary], identity: R.identity(holds: []))), .explain(.keysElsewhere), nothingBills: false),
        Row("a storage that is locked", with(with(.creating(), .installed(R.result("birch", storage: .sealed))), .storage(.locked)), .ready, nothingBills: false,
            Way(.tryAgain, .storage("birch"), .ready)),
        Row("an install beside another farcast", failed(.creating(), .runInProgress, pending: atWork), .creating, nothingBills: false, Way(.tryAgain, .listing, .creating)),
        // What is listed since farcast refused a plan says what is there, and
        // where nothing is, nobody knows.
        Row("a plan refused, and nobody could look since", unseen(planOf(blocks: .clusterUnreachable)), .cost, nothingBills: false, again, remove),
        Row("a plan that failed, and nobody could look since", unseen(with(goneOn(pending: R.pending("birch", .verified)), .failed(R.failure(.timeout)))), .cost, nothingBills: false, again, remove),
        Row("a plan refused over a cluster that failed, which it asked for", refused(.clusterFailed, held: R.instance("birch", .error)), .cost, nothingBills: false, release),
        Row("the same, and nobody could look since", unseen(planOf(blocks: .clusterFailed)), .cost, nothingBills: false, again, remove),
        // Another install's, which a release of this one would delete.
        Row("a plan refused over another install's cluster, where it asked for its own", refused(.clusterForeign, held: R.instance("birch", .error)), .cost, nothingBills: false, again),
        Row("the same, met by its create", failed(clusterAsked, .clusterForeign, held: R.instance("birch", .provisioning)), .creating, nothingBills: false, again),
        Row("the start after either, which takes no release of it", pressed(refused(.clusterForeign, held: R.instance("birch", .error)), .notNow, lists: R.instance("birch", .error)),
            .start, nothingBills: false, Way(.goOn("birch"), plan, .cost)),
        Row("the same, where only a terminal can finish it by now", pressed(pressed(refused(.clusterForeign, held: R.instance("birch", .error)), .notNow, lists: otherRoute), .goOn("birch")),
            .explain(.anotherRoute), nothingBills: false),
        Row("a plan refused over another install's cluster, where it asked for none", refused(.clusterForeign, pending: R.pending("birch", .verified)), .cost, nothingBills: true, remove),
        Row("the same of a hand-off that stopped", refused(.clusterForeign, held: handedOff), .cost, nothingBills: true, release),
        Row("the same, and nobody could look since", unseen(planOf(blocks: .clusterForeign)), .cost, nothingBills: false, again),
        Row("a plan refused of one that is being released", refused(.installState, held: R.instance("birch", .deleting)), .cost, nothingBills: false, release),
        Row("a plan refused of one that is gone", refused(.installState), .cost, nothingBills: false, Way(.tryAgain, .listing, .start)),
        Row("a check that ended, and nobody could look since", unseen(with(.checking(), .failed(R.failure(.timeout)))), .checking, nothingBills: false,
            Way(.tryAgain, .verify(name: "birch", line: nil), .checking), Way(.back, nil, .google), remove),
        // farcast ends an install so too when what it rests on changes in the
        // middle.
        Row("plan_changed once the cluster is up", failed(clusterUp, .planChanged, held: R.instance("birch", .provisioning)), .creating, nothingBills: false, again, release),
        Row("a removal's plan refused, and nobody could look since", unseen(with(goneOn(pending: R.unread("birch", .pendingUnrecorded)), .plan(R.plan(.abandon, "birch", blocks: [R.failure(.internal)])))),
            .abandon, nothingBills: false, Way(.tryAgain, planRemoval, .abandon)),
        Row("a release refused, and nobody could look since", unseen(releaseAsked(blocks: .clusterUnreachable)), .release, nothingBills: false, Way(.tryAgain, planRelease, .release)),
        Row("a plan beside another farcast", failed(goneOn(pending: R.pending("birch", .verified)), .runInProgress, pending: atWork), .cost, nothingBills: false,
            Way(.tryAgain, .listing, .cost)),
    ]

    private static var atWork: PendingInstall {
        var entry = R.pending("birch", .verified)
        entry.busy = true
        return entry
    }

    private static var abandoning: InstallFlow { pressed(.abandon(), .confirm) }

    /// The plan of an install of birch's, which farcast would not carry out.
    /// What is there is not listed yet.
    private static func planOf(blocks kind: InstallFailure.Kind) -> InstallFlow {
        with(goneOn(pending: R.pending("birch", .verified)), .plan(R.plan(.install, "birch", blocks: [R.failure(kind)])))
    }

    /// The same, and the look finds these.
    private static func refused(_ kind: InstallFailure.Kind, held instance: InstanceListing? = nil, pending entry: PendingInstall? = nil) -> InstallFlow {
        with(planOf(blocks: kind), .listing(InstallListing(instances: [instance].compactMap(\.self), pending: [entry].compactMap(\.self))))
    }

    /// `flow`, whose look fails too.
    private static func unseen(_ flow: InstallFlow) -> InstallFlow { with(flow, .failed(R.failure(.internal))) }

    /// An install whose cluster was asked for.
    private static var clusterAsked: InstallFlow {
        var flow = InstallFlow.creating()
        flow.go(through: .planCheck)
        return flow
    }

    /// An install whose cluster has come up.
    private static var clusterUp: InstallFlow {
        var flow = InstallFlow.creating()
        flow.go(through: .health)
        return flow
    }

    private static func releaseAsked(blocks kind: InstallFailure.Kind) -> InstallFlow {
        with(pressed(.listing([R.instance("birch", .running)]), .release("birch")), .plan(R.plan(.release(deletesData: false), "birch", stored: .holdsData, blocks: [R.failure(kind)])))
    }

    private static func releasePlan(blocks kind: InstallFailure.Kind) -> InstallFlow {
        with(releaseAsked(blocks: kind), .listing(InstallListing(instances: [R.instance("birch", .running)])))
    }

    @Test("leaves its own screen, runs what the design says, and offers that and no more", arguments: rows + laterRows)
    func leads(_ row: Row) {
        #expect(row.flow.screen == row.screen && row.flow.running == row.runs)
        #expect(row.flow.nothingBills == row.nothingBills)
        var there = row.flow
        // Nothing is begun beside a run that sends something, and nothing
        // leaves it.
        if there.isBusy {
            #expect(Self.ways(there).isEmpty && there.handle(.home) == nil && there == row.flow)
            there.answer(there.running)
        }
        // A check that Google has said yes to goes on to the plan.
        #expect(there.screen == row.screen || (row.screen == .checking && there.screen == .cost))
        #expect(Self.ways(there) == row.ways)
        // What a plan or a check said does not change what is there.
        #expect(there.nothingBills == row.nothingBills)
        // Whatever it is, the start is always a way out of it.
        if row.screen != .start { #expect(there.handle(.home) == .listing && there.screen == .start) }
    }

    @Test("a refusal is said for as long as it stands, and the start says it of a line by the part that is wrong")
    func said() {
        let refused = Self.failed(.checking(), .lineRefused, field: .number)
        #expect(refused.failure?.field == .number && refused.setup != nil && refused.pastedLine.line != nil && !refused.canGoAhead)
        #expect(Self.failed(.checking(), .setupMismatch).failure?.kind == .setupMismatch)
        #expect(Self.failed(.creating(), .planChanged, pending: R.pending("birch", .verified)).note == .planChanged)
        #expect(InstallFlow.listing(pending: [R.pending("birch", .setupShown, ageDays: 7)]).listing?.pending.first?.stale == true)
    }

    // MARK: - How the setup ends in Cloud Shell

    /// The design's four rows for how the setup's block stops, by what the
    /// block prints, and what the page offers for each: FarCast itself runs
    /// nothing, since it cannot read Cloud Shell.
    @Test("a setup that stops in Cloud Shell is pasted again, or once its cause is seen to, and is started over only where no paste can help")
    func blocks() {
        // Stopped before the project was made: an answer that was none, no
        // billing account, and a create refused or not seen to end.
        #expect(BlockTrouble.other.remedy == .pasteAgain && BlockTrouble.notAuthorized.remedy == .pasteAgain)
        #expect(BlockTrouble.noBillingAccount.remedy == .fixBilling)
        let create: [BlockTrouble] = [.projectShutDown, .projectPolicy, .projectIDTaken, .projectLimit, .termsNotAccepted, .projectIDRefused, .projectNotAllowed, .projectNotSeen]
        #expect(create == BlockTrouble.allCases.filter { $0.stage == .project })
        #expect(create.map(\.remedy) == [.seeConsole, .askFirst, .pasteAgain, .askFirst, .seeConsole, .startOver, .askFirst, .pasteAgain])
        // The billing link refused, after the project was made: the same setup
        // keeps it, and asks for the billing account again.
        #expect(BlockTrouble.billingLinkNotAllowed.remedy == .pasteAgain && BlockTrouble.billingLinkNotSeen.remedy == .pasteAgain)
        #expect(BlockTrouble.billingLinkLimit.remedy == .fixBilling && BlockTrouble.billingLinkPolicy.remedy == .askFirst)
        // Stopped after the project was made and linked.
        #expect([BlockTrouble.noPolicy, .numberNotRead].map(\.remedy) == [.pasteAgain, .pasteAgain])
        // A policy refused it: its teardown first.
        #expect(BlockTrouble.policy.remedy == .startOver)

        // Each of them leaves the setup on screen, to paste it again or to
        // remove what it made. There is no cluster before the one yes.
        let flow = InstallFlow.google()
        #expect(flow.setup != nil && flow.nothingBills && Self.ways(flow) == [Self.remove])
    }
}
