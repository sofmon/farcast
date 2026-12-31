import Foundation

/// The install wizard's screens (docs/design/install-wizard-design.md §4).
public enum InstallScreen: Sendable, Equatable {
    /// S0.
    case start
    /// S1.
    case before
    /// S2.
    case basics
    /// S3.
    case keys
    /// S4 and S5: the setup to paste out, and the line back, on one screen.
    case google
    /// S6.
    case checking
    /// S7: the one yes, over all of it.
    case cost
    /// S8: all of it, coming up.
    case creating
    /// S10.
    case ready
    /// SA.
    case abandon
    case release
    /// An abandon or a release done, its teardown shown a last time.
    case removed(PlanCommand)
    case explain(InstallResume.Reason)
}

/// What the operator did.
public enum InstallAction: Sendable, Equatable {
    /// The window opened, or came back to its first screen.
    case look
    /// A copy of farcast from the finder's list.
    case pickFarcast(String)
    /// Ask that copy what this Mac holds, which confirms it.
    case checkFarcast
    /// The finder looked again, and this is its list now. Whoever holds the
    /// flow does the looking: the flow has no file system.
    case lookAgain([FarcastCandidate])
    /// A file the operator chose or dropped, as the finder found it. It joins
    /// the list, and is picked from there like any other.
    case offer(FarcastCandidate)
    case startNew
    /// Go on with a pending install or an instance, by name.
    case goOn(String)
    /// Remove a pending install.
    case remove(String)
    case release(String)
    /// Go on with a release though the storage holds data: see what one that
    /// deletes it too would do. Nothing is deleted by it.
    case deleteData
    /// Another suggested name.
    case anotherName
    case back
    case goAhead
    case tryAgain
    /// S7's no: nothing is made, and the install stays pending.
    case notNow
    /// The plan on screen, confirmed.
    case confirm
    case home
    /// Open the page that saves a copy of this instance's storage keys.
    case copyKeys(of: String)
    /// The place chosen for the copy, as it was found there. Whoever holds
    /// the flow does the looking.
    case placeCopy(KeyCopyPlace)
    /// Save it there. The passphrase is handed over beside the command that
    /// this returns, and is no part of the flow.
    case saveCopy
    /// Leave that page. It is never needed to go on.
    case leaveCopy
}

/// Something the wizard says once, over the screen it moved to.
public enum InstallNote: Sendable, Equatable {
    /// The plan changed between its review and its confirm, and is a new one.
    case planChanged
    /// FarCast looked whether the storage is open, and could not tell: what
    /// was said of it before stands.
    case storageNotSeen
}

/// One step of a run, as its checklist shows it: a phase of farcast's and
/// the part it says it of, together, since one yes goes through most phases
/// once for each part.
public struct PhaseProgress: Sendable, Equatable, Identifiable {
    public enum State: Sendable, Equatable {
        case toDo
        case going
        /// Still at it, each figure where farcast knows it.
        case waiting(attempt: Int?, retryIn: Int?, until: Date?)
        case done
    }

    public struct ID: Sendable, Equatable, Hashable {
        public var phase: ProgressPhase
        public var part: ProgressEvent.Part?
    }

    public var phase: ProgressPhase
    public var part: ProgressEvent.Part?
    public var state: State
    public var id: ID { ID(phase: phase, part: part) }
    /// Begun, and not over as far as farcast has said.
    public var isUnderWay: Bool {
        switch state {
        case .going, .waiting: true
        case .toDo, .done: false
        }
    }

    public init(phase: ProgressPhase, part: ProgressEvent.Part? = nil, state: State = .toDo) {
        self.phase = phase
        self.part = part
        self.state = state
    }
}

/// What a removal that is done could not take off this device, by farcast's
/// word for it. The next look still lists it, and it is removed once more.
public enum InstallLeftover: Sendable, Equatable, CaseIterable {
    case keysAndEntry, entry, record
    /// A word this build does not know: something is left.
    case other
}

/// The wizard as a value: which screen it is on, what it knows, and which
/// run of farcast comes next. It runs nothing itself: `handle` and `receive`
/// return the run to start, if any, and whoever holds the flow starts it and
/// brings back what came of it. One run at a time, always.
public struct InstallFlow: Sendable, Equatable {
    public private(set) var screen: InstallScreen = .start {
        // The page of the copy stands over one screen, and goes with it.
        didSet { if screen != oldValue { keyCopy = nil } }
    }
    /// The run in progress.
    public private(set) var running: InstallCommand?
    /// Its steps, as they began, each once.
    public private(set) var phases: [PhaseProgress] = []
    /// When farcast last said something of the run in progress, by its own
    /// clock, which is this device's; nil before its first word.
    public private(set) var lastWordAt: Date?
    /// Why the last run failed, while its screen stands.
    public private(set) var failure: InstallFailure?
    public private(set) var note: InstallNote?
    /// What farcast went on past, each once. None of them says how a part
    /// stands: that is the result's to say.
    public private(set) var warnings: [ProgressWarning] = []

    /// The copies of farcast found, for the operator to pick from.
    public private(set) var candidates: [FarcastCandidate]
    /// The copy picked, or the one confirmed before; nil for neither.
    public private(set) var farcast: String?
    /// How often another copy was picked. Whoever runs a command takes this as
    /// it starts, and brings it back with every line and with the answer: what
    /// one farcast says is never taken for what another does.
    public private(set) var farcastTurn = 0
    /// Whether that copy has answered. Until one has, nothing else runs.
    public private(set) var isFarcastConfirmed: Bool
    /// What that copy last said it can make, for as long as it is the one
    /// picked; nil before it has.
    private var ability: InstallOffer.Ability?

    public private(set) var listing: InstallListing?
    public private(set) var offer: InstallOffer?
    /// The instance the wizard is on; nil before its keys are made.
    public private(set) var name: String?
    /// The pending install the operator would go on with, while the farcast
    /// picked is asked whether it can finish one, and where it cannot.
    public private(set) var askedFor: String?
    /// farcast's verdict on the form, and the form it is on.
    public private(set) var check: InstallCheck?
    private var checkedInputs: InstallInputs?
    public private(set) var setup: SetupDocument?
    /// The setup ran to its end in Cloud Shell: only then does it print the
    /// line, which this Mac was given.
    public private(set) var didSetupRun = false
    /// farcast took this install's line and saved what the check needs of it,
    /// in this sitting or before: it checks again with no line.
    private var hasLine = false
    public private(set) var plan: PlanDocument?
    /// The plan was confirmed, and stays on screen only for what became of
    /// it: a digest is agreed to once.
    private var isPlanSpent = false
    /// The parts of it that are up, from this sitting or an earlier one.
    public private(set) var up: Set<InstallPart> = []
    /// How the install that was just done ended, in farcast's words; nil for
    /// one that was done before this sitting.
    public private(set) var result: ResultDocument?
    /// How the storage of an install that is done stands, by farcast's result
    /// and by each look since; nil before one is done, and where it has none.
    /// Only while it is `open` is DataSphere up.
    public private(set) var storage: StorageState?
    /// What a release that is done leaves at the provider, and on other
    /// devices. The instance's record is gone by then, so nothing else says
    /// it again.
    public private(set) var released: ReleaseDocument?
    /// What an abandon that is done may leave behind.
    public private(set) var abandoned: AbandonDocument?
    /// What removes the setup, kept from its removal's yes on: farcast may no
    /// longer have it, whatever that removal came back with. A release's plan
    /// states only its hash, and the release's own result has the text.
    public private(set) var lastTeardown: Teardown? {
        // Another text, or none, is not that old one.
        didSet { if lastTeardown != oldValue { isTeardownOlder = false } }
    }
    /// That text is from before something changed, and no plan since has one of
    /// its own: it may not name all that the setup made.
    public private(set) var isTeardownOlder = false
    /// What farcast printed as a removal ended that the app could not read,
    /// kept from there on: the text that takes the setup out may be in it and
    /// nowhere else. A whole answer takes its place. The page has it by
    /// `offeredAnswer`.
    public private(set) var unreadAnswer: UnreadAnswer?
    /// An install was agreed to and did not end well, or this Mac holds one
    /// that may have asked for its cluster.
    private var wasAskedFor = false
    /// The cluster may exist, and bill, whatever the operator answers next.
    /// So it may while another farcast is at work on the install: that one may
    /// ask for it at any moment, and no page says meanwhile that nothing bills.
    public var clusterMayExist: Bool { wasAskedFor || isAnotherAtWork }
    /// A run about the install on screen failed, or farcast would not carry
    /// out what it planned, and nobody has seen since what this Mac holds of
    /// it. Another farcast may be why, and may have made or deleted anything.
    /// So no page says again what was known before as if it were known now:
    /// it says that it is not known, and that another try looks.
    public var isUnseen: Bool { isInDoubt && listing == nil }
    /// What `isUnseen` goes by: from such a failure until farcast lists what
    /// is there, or says of the install itself that it still waits for Google.
    /// Another run begun meanwhile does not end it.
    private var isInDoubt = false
    /// Whether the page may say that nothing bills: of an install that never
    /// asked for a cluster, by what this Mac holds of it. No page says it
    /// where that is not known: where there is a listing, only by what it has
    /// of the install, and it is dropped wherever it may be older than what
    /// farcast said last (`doubtListing`); after a failure with none, not at
    /// all; a removal's only while the listing has what is being removed; and
    /// none of an entry that may be a device being added to a FarCast that
    /// runs.
    public var nothingBills: Bool {
        switch screen {
        case .before, .basics, .keys, .google, .checking, .cost, .creating:
            guard !clusterMayExist, !up.contains(.cluster) else { return false }
            return standing?.neverAskedForACluster ?? !isInDoubt
        case .abandon, .release, .explain: return standing?.neverAskedForACluster == true
        case .start, .ready, .removed: return false
        }
    }
    /// The names of which farcast said last that the cluster at the provider is
    /// another install's (`cluster_foreign`). A listing says nothing of that,
    /// and a release does not look: it goes by the name, and would delete that
    /// other one. So they are kept past the page that was told, for as long as
    /// this flow lives (`noteAnothers`).
    public private(set) var anothers: Set<String> = []
    /// A release that keeps the data was refused because the storage holds
    /// some: the instance on screen's, and in this sitting.
    public private(set) var wasRefusedForData = false

    /// The page that saves a copy of the storage keys, while it is open over
    /// the screen; nil while it is not.
    public private(set) var keyCopy: KeyCopy?
    /// The read that a copy took the place of, made again once it has ended.
    private var heldUp: InstallCommand?

    /// The form.
    public var draft = InstallDraft() {
        // A name refused as taken is that name's refusal, and not another's;
        // and once one is typed, a draw that failed is not missed.
        didSet {
            guard offer != nil, draft.name != oldValue.name, failure?.isOfTheName == true || failedRun == .offer else { return }
            failure = nil
        }
    }
    /// S5's box.
    public var pasted = "" {
        // Nor is one line's refusal the next one's.
        didSet { if setup != nil, pasted != oldValue, failure?.kind == .lineRefused { failure = nil } }
    }
    /// The operator says the teardown ended complete in Cloud Shell. That word
    /// is of the text it was said of: it stands for as long as that is the one
    /// here, whatever another try finds, and for no other.
    public var teardownSeen: Bool {
        get { seenTeardown != nil && seenTeardown == teardown }
        set { seenTeardown = newValue ? teardown : nil }
    }
    private var seenTeardown: Teardown?
    /// The instance's name, typed again before a release.
    public var retypedName = ""

    /// This Mac's time zone, read on the Mac and sent nowhere.
    private let timeZone: String
    /// Reads let go of that have not answered yet, in the order they began.
    private var unheard: [InstallCommand] = []
    /// The run that failed, for another try at it.
    private var failedRun: InstallCommand?

    /// `farcast` is the copy confirmed in Settings; with none, the operator
    /// picks from `candidates` first.
    public init(timeZone: String, farcast: String?, candidates: [FarcastCandidate] = []) {
        self.timeZone = timeZone
        self.farcast = farcast
        self.candidates = candidates
        isFarcastConfirmed = farcast != nil
    }

    // MARK: - What the screens ask

    /// S5's box, read against the line this install waits for.
    public var pastedLine: PastedLine {
        guard let setup else { return .empty }
        return PastedLine.read(pasted, want: setup.expect)
    }

    /// Nothing is in S5's box, and the check needs nothing there: farcast
    /// kept the line.
    public var isLineKept: Bool { hasLine && setup != nil && pastedLine == .empty }

    /// The form's verdict, while the form is still the one it is on.
    public var currentCheck: InstallCheck? {
        guard let offer, let checkedInputs, draft.inputs(in: offer.catalogue) == checkedInputs else { return nil }
        return check
    }

    /// The selected region is not the one farcast's prices are for: a
    /// comparison of two names farcast gave, and no arithmetic.
    public var pricedElsewhere: Bool {
        guard let offer, !draft.regionID.isEmpty else { return false }
        return draft.regionID != offer.floor.pricing.region
    }

    /// What removes the setup, for a removal's screen to show: the plan's,
    /// or the last block there was when a removal failed half way and no
    /// later plan has one. Only a text is kept over what a later plan says:
    /// another release's hash is no use to anyone.
    public var teardown: Teardown? {
        if case .block = plan?.teardown { return plan?.teardown }
        if case .block = lastTeardown { return lastTeardown }
        return plan?.teardown ?? lastTeardown
    }

    /// What this Mac holds of the install the wizard is on, as farcast last
    /// listed it. Nil from the start of a run that may change it until the
    /// next listing, and then nothing here guesses.
    public var standing: InstallStanding? {
        guard let name, let listing else { return nil }
        return InstallStanding(name, in: listing)
    }

    /// Why this farcast makes no new install and finishes no pending one, on
    /// the page that says so; nil on every other, and for one that can. What
    /// is on this Mac already it still reads, removes and releases.
    public var cannotInstall: InstallOffer.Ability? {
        guard screen == .before, let ability, !ability.canInstall else { return nil }
        return ability
    }

    /// farcast lists nothing of it any more: there is nothing to go on with,
    /// and only the start is left.
    public var isGone: Bool { standing?.isGone == true }

    /// Whether another farcast is at work on `name`, by the last listing; and
    /// where there is none since, by what the run that failed was told of the
    /// install on screen. Nothing is begun for it then but another look.
    public func isAtWork(on name: String) -> Bool {
        guard let listing else { return name == self.name && failure?.kind == .runInProgress }
        return InstallStanding(name, in: listing).isAtWork
    }

    /// The same, of the install the wizard is on.
    public var isAnotherAtWork: Bool { name.map(isAtWork) ?? false }

    /// No try gets past `failure`: only the removal is left. One that another
    /// farcast is at work on is not to be removed, and that one may be what
    /// removes it. Nor is that said before anybody has seen what is there:
    /// another try looks first.
    public func isOnlyRemovable(_ failure: InstallFailure) -> Bool {
        guard !isAnotherAtWork, !isUnseen, !isGone, !wouldDeleteAnothers else { return false }
        // Another install's cluster is in the way of one that made none, for
        // good. It is left as it is.
        return failure.kind == .clusterFailed || failure.kind == .clusterForeign || standing?.isBeingReleased == true
    }

    /// The cluster that the provider has under `name` is another install's, as
    /// far as farcast said last, and this one has asked for its own, or nobody
    /// has seen whether it did. A release goes by the name and would delete
    /// that other one, with everything on it: so neither the start nor a page
    /// of the install offers a removal. It stays as it is, and a new one takes
    /// another name. One that never asked for a cluster is removed without
    /// deleting any.
    public func mayBeAnothers(_ name: String) -> Bool {
        guard anothers.contains(name) else { return false }
        return listing.map { !InstallStanding(name, in: $0).neverAskedForACluster } ?? true
    }

    /// The same, of the install the wizard is on. A plan on screen that deletes
    /// at the provider outweighs an older listing that says that no cluster was
    /// asked for.
    public var wouldDeleteAnothers: Bool {
        guard let name else { return false }
        return mayBeAnothers(name) || (plan?.deletesAtTheProvider == true && anothers.contains(name))
    }

    /// What takes `name` away: a release where it may have a cluster or has a
    /// record, and what removes a pending install where it is no more than
    /// that. farcast abandons no instance, and releases nothing else.
    public func removal(of name: String) -> InstallAction {
        let isMade = clusterMayExist || !up.isEmpty || listing?.instances.contains { $0.name == name } == true
        return isMade ? .release(name) : .remove(name)
    }

    /// Whether the wizard is finding out where a run that failed left things,
    /// or what is there of an install that farcast would not go on with. What
    /// went wrong stands on the screen meanwhile.
    public var isLooking: Bool { running != nil && !isCopying && failedRun != nil }

    /// What the install that was just done did not get, by farcast's result:
    /// then it is not finished, whatever is up.
    public var lacking: [InstallLack] { screen == .ready ? result.map(InstallLack.all) ?? [] : [] }

    /// Whether the screen's main button acts.
    public var canGoAhead: Bool {
        // Before the form is filled in and any key is made.
        guard cannotInstall == nil else { return false }
        // What S1 asks farcast for is the form's too, and holds nobody up.
        if screen == .before { return true }
        guard running == nil, !isAnotherAtWork else { return false }
        switch screen {
        case .start: return farcast != nil
        case .before: return true
        case .keys: return currentCheck?.isAccepted == true
        case .basics:
            guard let offer, draft.inputs(in: offer.catalogue) != nil else { return false }
            return currentCheck?.isAccepted != false
        case .google: return (pastedLine.line != nil || isLineKept) && failure?.kind != .lineRefused
        case .checking, .creating, .ready, .removed, .explain: return false
        case .cost, .abandon, .release: return canConfirm
        }
    }

    /// Whether the plan on screen still waits for its one yes: nothing blocks
    /// it, and it was not agreed to before.
    public var isPlanOpen: Bool {
        running == nil && !isPlanSpent && plan.map { $0.isConfirmable && $0.instance == name } == true
    }

    /// Where farcast found data in the storage of the instance on screen,
    /// while the plan that says so stands there: only then may a release that
    /// deletes it be asked for, and never beside another farcast.
    public var foundData: FoundData? {
        guard screen == .release, running == nil || isLooking, !isAnotherAtWork, !isPlanSpent, let plan, plan.instance == name else { return nil }
        return FoundData(plan, wasRefused: wasRefusedForData)
    }

    /// Whether the plan on screen may be confirmed, which it is once. A
    /// release takes the name typed again as well.
    public var canConfirm: Bool {
        guard isPlanOpen, let plan else { return false }
        return switch screen {
        case .cost: plan.command == .install
        case .abandon: plan.command == .abandon
        case .release: plan.command.isRelease && retypedName == plan.instance
        default: false
        }
    }

    /// Whether another install may be gone on with, or begun: not while a
    /// run that makes or sends something is live (§4 S0).
    public var isBusy: Bool { running?.isWrite ?? false }

    // MARK: - The operator

    /// Takes what the operator did, and returns the run to start, if any.
    /// While a run is live, nothing starts another beside it, and nothing
    /// leaves a screen whose run makes or sends something.
    public mutating func handle(_ action: InstallAction) -> InstallCommand? {
        switch action {
        case .copyKeys, .placeCopy, .saveCopy, .leaveCopy: return copying(action)
        default: break
        }
        // The main button is out while anything runs, so a second press of
        // it does nothing; a window opened again finds the run it left.
        guard !isBusy, action != .goAhead || canGoAhead, running == nil || action != .look else { return nil }
        // One look into the cluster at a time.
        if action == .tryAgain, case .storage = running { return nil }
        // Nor is farcast asked twice whether it can finish one install.
        if running == .offer, let askedFor, action == .goOn(askedFor) { return nil }
        // The form waits for the offer S1 asked for, and asks for no other.
        if screen == .before, action == .goAhead, running == .offer {
            screen = .basics
            return nil
        }
        // A read of this Mac's own files is let go of, but only for
        // something: an action this screen does not take leaves it running.
        var next = self
        next.letGo()
        let idle = next
        let command = next.act(action)
        guard command != nil || next != idle else { return nil }
        self = next
        return command
    }

    private mutating func act(_ action: InstallAction) -> InstallCommand? {
        switch action {
        case .look:
            guard screen == .start, isFarcastConfirmed else { return nil }
            return start(.listing)
        case .pickFarcast(let path):
            guard screen == .start, !isFarcastConfirmed,
                  candidates.contains(where: { $0.path == path && $0.isUsable })
            else { return nil }
            pick(path)
            failure = nil
            return nil
        case .lookAgain(let found):
            choose { _ in found }
            return nil
        case .offer(let candidate):
            choose { FarcastFinder.adding(candidate, to: $0) }
            return nil
        case .checkFarcast:
            guard screen == .start, !isFarcastConfirmed, farcast != nil else { return nil }
            return start(.listing)
        case .home:
            return goHome()
        case .startNew:
            guard screen == .start, isFarcastConfirmed else { return nil }
            clear()
            screen = .before
            return start(.offer)
        case .goOn(let name): return goOn(name)
        case .remove(let name):
            let entry = listing?.pending.first { $0.name == name }
            guard take(name, listed: entry != nil) else { return nil }
            // One farcast cannot read, or another device's: there is nothing
            // to confirm.
            if let entry, case .explain(let reason) = InstallResume(entry), reason != .unknown {
                screen = .explain(reason)
                return nil
            }
            return show(.abandon, plan: .abandon)
        case .release(let name):
            guard take(name, listed: listing?.instances.contains { $0.name == name } == true) else { return nil }
            return show(.release, plan: .release(deletesData: false))
        case .deleteData:
            // The one place that asks for it. The name is typed again for it.
            guard foundData != nil else { return nil }
            return show(.release, plan: .release(deletesData: true))
        case .anotherName:
            guard screen == .basics else { return nil }
            return start(.offer)
        case .back: return back()
        case .goAhead: return goAhead()
        case .tryAgain: return tryAgain()
        case .notNow:
            guard screen == .cost else { return nil }
            return goHome()
        case .confirm: return confirm()
        case .copyKeys, .placeCopy, .saveCopy, .leaveCopy: return nil
        }
    }

    /// Changes the list of copies to pick from, while one may be picked:
    /// before any has answered, and once the one that did cannot install.
    /// That one is then picked no more, and the operator picks again.
    private mutating func choose(_ change: ([FarcastCandidate]) -> [FarcastCandidate]) {
        if screen == .before, cannotInstall != nil {
            clear()
            screen = .start
            listing = nil
            pick(nil)
            isFarcastConfirmed = false
        }
        guard screen == .start, !isFarcastConfirmed else { return }
        candidates = change(candidates)
        failure = nil
        // Never one that is gone from the list, or may not be run any more.
        if !candidates.contains(where: { $0.path == farcast && $0.isUsable }) { pick(nil) }
    }

    /// Takes `path` as the farcast to use. Of another than before, nothing the
    /// last one said counts any more: not what it can make, and none of the
    /// answers it still owes, which `receive` tells by their turn.
    private mutating func pick(_ path: String?) {
        guard path != farcast else { return }
        farcast = path
        farcastTurn += 1
        unheard = []
        ability = nil
    }

    /// Back to S1 with an offer from a farcast that cannot install, which
    /// says there why. The form stays as it is for another try.
    private mutating func refuseInstall() {
        if ability?.canInstall == false { screen = .before }
    }

    /// Goes on with the pending install `name` only once this farcast has said
    /// that it can finish one. Its plan would refuse too, but only after the
    /// operator has pasted the setup and waited for the check.
    private mutating func ask(for name: String) -> InstallCommand? {
        askedFor = name
        guard ability == nil else {
            failure = nil
            refuseInstall()
            return nil
        }
        return start(.offer)
    }

    /// farcast has said what it can make, for the pending install that waits
    /// for that. What it offers a new one is not this one's.
    private mutating func goOnAsked(_ name: String) -> InstallCommand? {
        refuseInstall()
        guard ability?.canInstall == true else { return nil }
        screen = .start
        return goOn(name)
    }

    private mutating func goAhead() -> InstallCommand? {
        guard canGoAhead else { return nil }
        failure = nil
        switch screen {
        case .start: return act(isFarcastConfirmed ? .startNew : .checkFarcast)
        case .before:
            screen = .basics
            return offer == nil ? start(.offer) : nil
        case .basics:
            guard let offer, let inputs = draft.inputs(in: offer.catalogue) else { return nil }
            // A warning is read once, and then Continue goes on.
            if let check = currentCheck, check.isAccepted {
                screen = .keys
                return nil
            }
            return start(.check(inputs))
        case .keys:
            guard let offer, let inputs = draft.inputs(in: offer.catalogue) else { return nil }
            return start(.setup(inputs))
        case .google:
            guard let name else { return nil }
            didSetupRun = true
            screen = .checking
            // With none in the box, the one farcast kept.
            return start(.verify(name: name, line: pastedLine.line))
        case .checking, .creating, .ready, .removed, .explain: return nil
        case .cost, .abandon, .release: return confirm()
        }
    }

    private mutating func confirm() -> InstallCommand? {
        guard canConfirm, let plan else { return nil }
        if screen == .cost { screen = .creating }
        // Both were read over the plan now agreed to.
        note = nil
        warnings = []
        lastTeardown = teardown
        isPlanSpent = true
        return start(.confirm(plan.command, name: plan.instance, digest: plan.digest))
    }

    private mutating func tryAgain() -> InstallCommand? {
        // The other farcast finishes by itself, and only a look says when it
        // has. What it was that failed stands meanwhile.
        if failure != nil || plan?.isConfirmable == false, isAnotherAtWork { return look(.listing) }
        switch screen {
        case .start: return farcast == nil ? nil : start(.listing)
        case .before: return offer == nil || cannotInstall != nil ? start(.offer) : nil
        case .basics:
            return offer == nil || failedRun == .offer ? start(.offer) : goAhead()
        case .keys: return goAhead()
        case .google:
            guard let name else { return nil }
            if isGone { return goHome() }
            // It is past its setup: another farcast made it an instance.
            return standing?.record == nil ? start(.show(name)) : show(.cost, plan: .install)
        case .checking: return checkAgain()
        case .cost, .creating: return isGone ? goHome() : show(.cost, plan: .install)
        case .abandon: return show(.abandon, plan: .abandon)
        case .release: return show(.release, plan: .release(deletesData: false))
        case .ready:
            if isGone { return goHome() }
            // farcast plans what is missing, and makes it after another yes.
            return lacking.isEmpty ? lookAtStorage() : show(.cost, plan: .install)
        case .removed, .explain: return nil
        }
    }

    /// Goes on after a check that did not end well, from where the listing
    /// says the install stands.
    private mutating func checkAgain() -> InstallCommand? {
        // Another setup is held there: no try changes it.
        guard let name, failure?.kind != .setupMismatch else { return nil }
        guard let standing else {
            // farcast kept the line, unless it says it is not that far.
            return start(.verify(name: name, line: failure?.kind == .installState ? pastedLine.line : nil))
        }
        if standing.isGone { return goHome() }
        // Google accepted it, though the run did not get to say so.
        if standing.record != nil || standing.entry?.state == .verified { return show(.cost, plan: .install) }
        if standing.entry?.state == .coordinatesReceived { return start(.verify(name: name, line: nil)) }
        // farcast has no line of it: the one in the box, or the setup and
        // the box again.
        if let line = pastedLine.line { return start(.verify(name: name, line: line)) }
        failure = nil
        screen = .google
        return setup == nil ? start(.show(name)) : nil
    }

    private mutating func back() -> InstallCommand? {
        // Neither is left this way, and what it says stands.
        if screen == .start || screen == .creating { return nil }
        if screen == .checking { noteLine() }
        // The start says so, and offers to look again.
        if isAnotherAtWork { return goHome() }
        failure = nil
        switch screen {
        case .basics: screen = .before
        case .keys: screen = .basics
        // The line refused, or not accepted yet: the setup and the box again.
        case .checking:
            guard let name else { return nil }
            screen = .google
            return setup == nil ? start(.show(name)) : nil
        case .before, .google, .cost, .abandon, .release, .explain, .ready, .removed: return goHome()
        case .start, .creating: break
        }
        return nil
    }

    /// Whether farcast kept the line, by how the check that failed ended. It
    /// saves the line before it asks Google anything, so whatever Google
    /// answered, it has it; and where it says that the install is not that
    /// far, it has none. Any other end says nothing about it.
    private mutating func noteLine() {
        switch failure?.kind {
        case .credentialRefused, .forbidden, .setupMismatch, .timeout: hasLine = true
        case .installState: hasLine = false
        default: break
        }
    }

    private mutating func goOn(_ name: String) -> InstallCommand? {
        guard screen == .start, let listing, let resume = InstallResume(name, in: listing), resume != .atWork else { return nil }
        if resume.needsInstaller, ability?.canInstall != true { return ask(for: name) }
        turn(to: name)
        switch resume {
        case .atWork: return nil
        case .showSetup:
            screen = .google
            return start(.show(name))
        case .verifyAgain:
            screen = .checking
            return start(.verify(name: name, line: nil))
        case .plan: return show(.cost, plan: .install)
        case .finishCreate, .finishParts:
            wasAskedFor = true
            up = listing.instances.first { $0.name == name }.map(InstallPart.up) ?? []
            return show(.cost, plan: .install)
        case .finishRelease: return show(.release, plan: .release(deletesData: false))
        case .removeOnly: return show(.abandon, plan: .abandon)
        case .done: return done()
        case .explain(let reason):
            screen = .explain(reason)
            return nil
        }
    }

    // MARK: - The runs

    /// Marks off a step of the run in progress. `turn` is `farcastTurn` as it
    /// was when the run was started; nil stands for the present one.
    public mutating func progress(_ said: InstallProgress, of command: InstallCommand, turn: Int? = nil) {
        guard turn == nil || turn == farcastTurn, command == running else { return }
        switch said {
        case .begun: break // The quit's to know (`RunLedger`).
        case .event(let event):
            lastWordAt = event.at
            mark(event)
            guard event.state == .ended else { return }
            switch command {
            case .confirm(.install, _, _): up.formUnion(InstallPart.up(after: event.phase, of: event.part))
            // Whosever it was, there is none of that name any more: what is
            // left is this install's own.
            case .confirm(let planned, let name, _) where planned.isRelease && event.phase == .clusterDelete: anothers.remove(name)
            default: break
            }
        case .warning(let warning):
            lastWordAt = warning.at
            keep(warning)
        }
    }

    /// Notes a warning, but not one that says nothing to this build, or that
    /// farcast has said before: a run that waits can repeat it.
    private mutating func keep(_ warning: ProgressWarning) {
        switch warning.code {
        case .unknown, .other: return
        default: break
        }
        var said = warning
        let isKnown = warnings.contains {
            said.at = $0.at
            return $0 == said
        }
        if !isKnown { warnings.append(warning) }
    }

    /// What is left on this device of a removal that is done; nil where
    /// nothing is, as far as farcast has said.
    public var leftover: InstallLeftover? {
        guard case .removed = screen, let warning = warnings.last(where: { $0.code == .filesLeft }) else { return nil }
        return switch warning.left {
        case "keys_and_entry": .keysAndEntry
        case "entry": .entry
        case "record": .record
        default: .other
        }
    }

    /// The step under way, the last begun where farcast left one open and
    /// went on.
    public var current: PhaseProgress? { phases.last(where: \.isUnderWay) }
    /// The part being made now; nil where farcast only prepares, or is about
    /// what this device may read.
    public var making: InstallPart? { current.flatMap { InstallPart.made(at: $0.phase, of: $0.part) } }

    /// Takes what a run came back with, and returns the next to start, if
    /// any. A reply to a run no longer in progress changes nothing, and must
    /// still be brought here: every run answers once. `turn` is `farcastTurn`
    /// as it was when the run was started; nil stands for the present one.
    public mutating func receive(_ reply: InstallReply, to command: InstallCommand, turn: Int? = nil) -> InstallCommand? {
        // Another farcast's: neither the run in progress nor a read let go of
        // since this one was picked.
        guard turn == nil || turn == farcastTurn else { return nil }
        // A read let go of and one like it begun since cannot be told apart
        // by their commands: the first to answer is taken for the first
        // that began.
        if let owed = unheard.firstIndex(of: command) {
            unheard.remove(at: owed)
            return nil
        }
        guard command == running else { return nil }
        stop()
        noteAnothers(reply, to: command)
        if case .copyKeys(_, let path) = command { return copyEnded(reply, at: path) }
        if case .failed(let failure) = reply { return failed(failure, command) }
        switch (command, reply) {
        case (.listing, .listing(let listing)):
            self.listing = listing
            isInDoubt = false
            isFarcastConfirmed = true
            if let failedRun { return settle(failedRun) }
        case (.offer, .offer(let offer)):
            ability = offer.ability
            if let askedFor { return goOnAsked(askedFor) }
            let first = self.offer == nil
            self.offer = offer
            // Another draw changes the name and nothing the operator chose;
            // one that found none leaves the name as it is.
            if let name = offer.suggestedName { draft.name = name }
            if first { draft.suggest(offer.catalogue.suggestion(timeZone: timeZone)) }
            refuseInstall()
        case (.check(let inputs), .checked(let check)):
            self.check = check
            checkedInputs = inputs
            if case .setup = failedRun {
                // Why farcast would not take the form: the form says it. One
                // it does take leaves its refusal standing.
                guard currentCheck?.isAccepted == false else { return nil }
                failure = nil
                failedRun = nil
                screen = .basics
                return nil
            }
            // The form may have changed while farcast read it: then it is
            // this one's verdict no more, and Continue asks again.
            if let check = currentCheck, check.isAccepted, !check.warns { screen = .keys }
        case (.setup(let inputs), .setup(let setup)):
            guard setup.name == inputs.name else { return failed(Self.unexpected, command) }
            return shown(setup)
        case (.show(let name), .setup(let setup)):
            guard setup.name == name else { return failed(Self.unexpected, command) }
            return shown(setup)
        case (.verify, .verified):
            // The line has done its work: it is not kept.
            pasted = ""
            isInDoubt = false
            return show(.cost, plan: .install)
        case (.plan(let planned, let name), .plan(let plan)):
            guard plan.command == planned, plan.instance == name else { return failed(Self.unexpected, command) }
            if FoundData.isOver(by: plan) {
                wasRefusedForData = false
                // Nothing is there to delete, so a release that would is not
                // the one to agree to.
                if plan.command == .release(deletesData: true) { return show(.release, plan: .release(deletesData: false)) }
            }
            self.plan = plan
            isPlanSpent = false
            // A name typed before it was here was not typed for it.
            retypedName = ""
            if plan.command == .abandon, case .block = plan.teardown, lastTeardown != nil {
                // Its own text is the one to keep from here on.
                lastTeardown = plan.teardown
                isTeardownOlder = false
            }
            // One that comes behind a look was made of what that look found.
            if !plan.isConfirmable, failedRun == nil {
                // farcast met something there that this wizard did not know
                // of, and what was listed is from before that.
                listing = nil
                isInDoubt = true
                failedRun = command
                return look(.listing)
            }
        case (.confirm(.install, let name, _), .installed(let result)):
            guard result.name == name else { return failed(Self.unexpected, command) }
            self.result = result
            wasAskedFor = false
            // A farcast that says nothing of the parts leaves what its steps
            // showed.
            if !result.parts.isEmpty { up = InstallPart.up(result) }
            // Without a word on the storage, its steps say only that it opened.
            storage = StorageState(result) ?? (result.parts.isEmpty ? up.contains(.datasphere) ? .open : .unknown : nil)
            plan = nil
            screen = .ready
            // It may have opened since, and what lacks a part is not done.
            return lacking.isEmpty ? lookAtStorage() : nil
        case (.storage, .storage(let state)):
            // One that cannot tell takes back nothing that was said before.
            guard state != .unknown else {
                if storage != .unknown { note = .storageNotSeen }
                return nil
            }
            storage = state
            guard state == .open else { return nil }
            up.insert(.datasphere)
            // What the install met of it on its way is over.
            warnings.removeAll { $0.part == .dataSphere && ($0.code == .storageNotOpened || $0.code == .rolloutUnfinished) }
        case (.confirm(.abandon, let name, _), .abandoned(let document)):
            guard document.name == name else { return failed(Self.unexpected, command) }
            abandoned = document
            unreadAnswer = nil
            // An earlier try may have lost the IDs. The text it had then is
            // still what removes the setup.
            if case .block = lastTeardown, document.teardown.reason != nil { return removed(.abandon) }
            lastTeardown = document.teardown
            isTeardownOlder = false
            return removed(.abandon)
        case (.confirm(let planned, let name, _), .released(let document)) where planned.isRelease:
            guard document.name == name else { return failed(Self.unexpected, command) }
            released = document
            unreadAnswer = nil
            lastTeardown = document.teardown.map { .block(text: $0.text, sha256: $0.sha256) } ?? .notRecorded
            return removed(planned)
        default: return failed(Self.unexpected, command)
        }
        return nil
    }

    /// Keeps whose the cluster of a name is, by what farcast has just said. A
    /// name goes in with its word that it is another install's, whichever run
    /// was told so. It goes out only with a word that says otherwise: a plan of
    /// the install that can be agreed to, as each one that is carried out was;
    /// its release done, or as far as the cluster (`progress`); or a listing
    /// that holds nothing of the name any more, or all of it. farcast writes
    /// that an instance runs only once the cluster read back as its own, and
    /// plans none that lacks nothing. What only failed for another reason, or
    /// did not look at the cluster, says nothing about it. Nor does a plan
    /// blocked because the cluster failed: farcast says there itself that it
    /// may be another's.
    private mutating func noteAnothers(_ reply: InstallReply, to command: InstallCommand) {
        switch (command, reply) {
        case (.listing, .listing(let listing)):
            // As the start shows it: nil is gone.
            anothers = anothers.filter { InstallResume($0, in: listing).map { $0 != .done } ?? false }
        case (_, .failed(let failure)) where failure.kind == .clusterForeign:
            if let name = command.about { anothers.insert(name) }
        case (.plan(let planned, let name), .plan(let plan)) where plan.command == planned && plan.instance == name:
            if plan.blocks.contains(where: { $0.kind == .clusterForeign }) {
                anothers.insert(name)
            } else if planned == .install, plan.isConfirmable {
                anothers.remove(name)
            }
        // farcast makes a setup only under a name it holds nothing of: this is
        // another install, which has asked for nothing yet.
        case (.setup(let inputs), .setup(let setup)) where setup.name == inputs.name:
            anothers.remove(setup.name)
        // Whatever it was, it is deleted: another go at what is left on this
        // device finds none.
        case (.confirm(let planned, let name, _), .released(let document)) where planned.isRelease && document.name == name:
            anothers.remove(name)
        default: break
        }
    }

    private mutating func shown(_ setup: SetupDocument) -> InstallCommand? {
        // farcast shows it of an install that waits for its paste, and of
        // nothing else.
        isInDoubt = false
        self.setup = setup
        name = setup.name
        screen = .google
        return nil
    }

    private mutating func removed(_ command: PlanCommand) -> InstallCommand? {
        plan = nil
        setup = nil
        pasted = ""
        up = []
        storage = nil
        wasAskedFor = false
        screen = .removed(command)
        return nil
    }

    private mutating func failed(_ failure: InstallFailure, _ command: InstallCommand) -> InstallCommand? {
        // The look after a failure failed too. What it was about still stands
        // and is said, and what this Mac holds of it stays unknown.
        if let run = failedRun {
            // Not so the plan that a look asks for by itself: that look found
            // something to plan, and farcast has just refused it, or did not
            // answer. So what is there is listed once more, and no plan comes
            // behind that by itself (`settle`).
            guard case .plan = command, case .confirm = run else { return nil }
            failedRun = command
            isInDoubt = true
            doubtListing(after: failure, of: command)
            return look(.listing)
        }
        self.failure = failure
        failedRun = command
        isInDoubt = name != nil
        keep(failure, of: command)
        doubtListing(after: failure, of: command)
        // Those with a way of their own come first: each starts another run or
        // has a screen that says it better.
        switch (command, failure.kind) {
        case (.offer, _) where screen == .start:
            // It did not say whether it can finish that one: the list again.
            askedFor = nil
        case (.setup, _) where failure.isOfTheName:
            // Taken since farcast looked: the name is the form's to change.
            check = nil
            checkedInputs = nil
            screen = .basics
            return nil
        case (.setup(let inputs), .usage):
            // Nothing was made. farcast says no more of it, and it is most
            // likely that a pending install took the name since the form was
            // checked: that check says what holds it.
            return look(.check(inputs))
        case (.show, .installState), (.show, .pendingUnrecorded), (.verify, .pendingUnrecorded):
            // Its setup was never shown, and cannot be, or nothing on this
            // Mac says what it was: only its removal is left, with farcast's
            // reason over it.
            let removal = show(.abandon, plan: .abandon)
            self.failure = failure
            return removal
        case (.verify(let name, _), .lineRefused):
            screen = .google
            // It still waits for its line, by farcast's own word.
            isInDoubt = false
            guard setup == nil else { return nil }
            let shown = start(.show(name))
            self.failure = failure
            return shown
        case (.confirm(.release(let deletesData), _, _), let kind):
            // Whatever it was, what is there is listed first, and then the
            // release that keeps the data is planned again (`settle`).
            if kind == .bucketHoldsData, !deletesData { wasRefusedForData = true }
            if kind == .planChanged, isRefusedAtOnce {
                // Nothing was done, and the new plan carries its own. But an
                // earlier try may have done it all, and what that one printed
                // goes by this.
                plan = nil
                if unreadAnswer == nil { lastTeardown = nil }
            }
        case (.confirm(let command, _, _), .planChanged) where isRefusedAtOnce:
            // This run did nothing. But another farcast on this Mac may have,
            // which is one thing that changes a plan: so what is there is
            // listed first, and then it is planned and shown again (`settle`).
            planIsOld(command)
        case (.confirm(.install, _, _), _):
            // Until the listing says otherwise: what may bill is not kept
            // back while farcast looks, or where it cannot.
            wasAskedFor = true
        case (.confirm(.abandon, _, _), .installState), (.confirm(.abandon, _, _), .nameTaken), (.plan(.abandon, _), .installState):
            // The entry is a pending install no more: an instance may hold
            // its accounts now, and the teardown would delete them.
            plan = nil
            lastTeardown = nil
        default: break
        }
        return Self.asksForLook(command, failure.kind) ? look(.listing) : nil
    }

    /// What was listed of the install on screen may be from before another
    /// farcast went to work on it, or made it an instance, or removed it. A
    /// run that changes nothing kept that listing, and this is where the flow
    /// stops believing it: what it says of the install, and that nothing
    /// bills, waits for the look that follows, or for one that succeeds.
    private mutating func doubtListing(after failure: InstallFailure, of command: InstallCommand) {
        switch (command, failure.kind) {
        // farcast says so of an instance, whose cluster somebody agreed to.
        // Of a check it may only mean that there is no line yet.
        case (.show, .nameTaken), (.plan(.install, _), .nameTaken), (.verify, .nameTaken), (.verify, .installState): (listing, wasAskedFor) = (nil, true)
        case (.plan, _), (.show, .runInProgress), (.storage, .runInProgress): listing = nil
        default: break
        }
    }

    /// The plan agreed to is no longer what is there. What was known before
    /// that yes is not said again as if it were known now.
    private mutating func planIsOld(_ command: PlanCommand) {
        teardownSeen = false
        if command == .install {
            screen = .cost
            plan = nil
            wasAskedFor = true
        } else if case .block = lastTeardown {
            // The next plan may have no text, and then this is the only copy.
            isTeardownOlder = true
        }
    }

    /// Keeps what a removal printed that nobody could read, beyond the run
    /// that failed and any try after it. The latest is what counts, and one
    /// that brought nothing takes nothing away.
    private mutating func keep(_ failure: InstallFailure, of command: InstallCommand) {
        guard case .confirm(let planned, _, _) = command, planned != .install else { return }
        // farcast printed a teardown and then said not to use it: the
        // instance that has the setup now would lose its accounts by it.
        if planned == .abandon, [.installState, .nameTaken].contains(failure.kind) {
            unreadAnswer = nil
        } else if let answer = failure.answer {
            unreadAnswer = answer
        }
    }

    /// Whether a run that failed so is followed by a look at what this Mac
    /// holds: one that may have changed it, or one that says that it is not
    /// what the wizard took it for.
    private static func asksForLook(_ command: InstallCommand, _ kind: InstallFailure.Kind) -> Bool {
        switch (command, kind) {
        case (.setup, _), (.verify, _), (.confirm, _): true
        // A plan changes nothing. But the page over it says what is there and
        // what bills, and nobody knows that now but by looking.
        case (.plan, _): true
        case (.show, .notFound), (.storage, .notFound), (.show, .nameTaken): true
        // Another farcast is at work on it: that one changes what is held,
        // and its end is seen only by looking again. The look itself is
        // refused by nobody, and no failure of it asks for another.
        case (.offer, .runInProgress), (.check, .runInProgress), (.show, .runInProgress), (.storage, .runInProgress): true
        case (.listing, _), (.offer, _), (.check, _), (.show, _), (.storage, _), (.copyKeys, _): false
        }
    }

    /// Reads something for a run that failed, which stands on the screen
    /// meanwhile with why it did and the steps it came to.
    private mutating func look(_ command: InstallCommand) -> InstallCommand? {
        let (why, run, steps, word) = (failure, failedRun, phases, lastWordAt)
        let next = start(command)
        (failure, failedRun, phases, lastWordAt) = (why, run, steps, word)
        return next
    }

    /// What the listing makes of `run`, which failed, or whose plan farcast
    /// would not carry out: what is there, what may bill, and the way out. Why
    /// it is so stays on the screen, unless there is nothing left that it
    /// stands in the way of.
    private mutating func settle(_ run: InstallCommand) -> InstallCommand? {
        guard let listing else { return nil }
        // Of one that is gone there is no plan to show, and what blocked it is
        // the last that farcast said of it.
        if isGone, failure == nil, let why = plan?.blocks.first { (plan, failure) = (nil, why) }
        switch run {
        case .setup(let inputs):
            // The keys were made all the same, and the setup can be shown.
            let held = InstallStanding(inputs.name, in: listing)
            // `showSetup` is no entry's that another farcast is at work on.
            guard held.record == nil, let entry = held.entry, InstallResume(entry) == .showSetup else { return nil }
            name = inputs.name
            screen = .google
            return start(.show(inputs.name))
        case .confirm(.install, let name, _), .plan(.install, let name):
            let held = InstallStanding(name, in: listing)
            // Nothing says what became of it, so what was said of it stands.
            guard !held.isGone else { return nil }
            wasAskedFor = held.clusterMayExist
            up = held.clusterMayExist ? held.record.map(InstallPart.up) ?? [] : []
            // farcast planned the rest, and there is none; or another one
            // made it meanwhile, on a cluster that is its own. It is done.
            if held.isWhole, let why = failure ?? plan?.blocks.first, [.nameTaken, .runInProgress, .clusterForeign].contains(why.kind) { return done() }
            if didNothing(run, held) { return planAnew(.cost, .install) }
        case .confirm(.abandon, let name, _), .plan(.abandon, let name):
            let held = InstallStanding(name, in: listing)
            if held.record != nil {
                // Whatever the run said: an instance holds its accounts now.
                // What blocked the plan is the reason that stands.
                failure = failure ?? plan?.blocks.first
                plan = nil
                lastTeardown = nil
                unreadAnswer = nil
            } else if held.isGone, lastTeardown != nil {
                // It was removed, and only the word that it was is missing.
                // What it may leave behind its plan said too.
                if let plan, let lastTeardown {
                    abandoned = AbandonDocument(name: name, teardown: lastTeardown, mayLeaveThePool: plan.mayLeaveThePool)
                }
                return removed(.abandon)
            } else if didNothing(run, held) {
                return planAnew(.abandon, .abandon)
            }
        case .confirm(let command, let name, _), .plan(let command, let name):
            let held = InstallStanding(name, in: listing)
            // farcast removes the record last, so all of it is gone. Its
            // teardown was in the result, which never came.
            if held.isGone { return lastTeardown == nil ? nil : removed(command) }
            // It may be the one that removes it.
            if held.isAtWork { return nil }
            // It never came to be an instance: the pending install is what
            // there is to remove, with what went wrong over it.
            if held.record == nil, held.entry != nil {
                let why = failure ?? plan?.blocks.first, removal = show(.abandon, plan: .abandon)
                failure = why
                return removal
            }
            guard case .confirm = run else { return nil }
            // One that is still there is planned again by itself, and never
            // with the deletion of its data. What was deleted by then
            // `standing.isBeingReleased` tells, and no step of the run.
            let next = PlanCommand.release(deletesData: false)
            if didNothing(run, held) { return planAnew(.release, next) }
            plan = nil
            retypedName = ""
            note = nil
            return look(.plan(next, name: name))
        // The way on from these hangs on what they were asked to do, and is
        // `tryAgain`'s.
        case .verify(let name, _), .show(let name):
            let held = InstallStanding(name, in: listing)
            if !held.isGone { wasAskedFor = held.clusterMayExist }
        case .listing, .offer, .check, .storage, .copyKeys: break
        }
        return nil
    }

    /// The run that failed was refused before it did anything: what it would
    /// do had changed by then, or another farcast was at work. farcast ends one
    /// for the first of these in the middle of its work too, with the cluster
    /// up perhaps. So it is told by the steps the run came to: none began but
    /// the first, in which the plan is made again. Any other end is a stop like
    /// the rest, with farcast's own words for it.
    private var isRefusedAtOnce: Bool {
        (failure?.kind == .planChanged || failure?.kind == .runInProgress) && phases.allSatisfy { $0.phase == .planCheck }
    }

    /// `run` was agreed to and did nothing, and nobody is at work on what it
    /// was about now. So that is planned and asked anew. A plan refused beside
    /// another farcast is not made again by itself: whatever refused it may
    /// refuse it still, without a word of it in the listing.
    private func didNothing(_ run: InstallCommand, _ held: InstallStanding) -> Bool {
        guard case .confirm = run, isRefusedAtOnce else { return false }
        return !held.isAtWork && !held.isGone
    }

    /// Asks by itself for another plan in the place of one that was agreed to
    /// and did nothing. So nothing that failed stands over it: the page says
    /// that it is a new one, and it waits for a yes of its own. What the
    /// operator said of the teardown was said before that.
    private mutating func planAnew(_ screen: InstallScreen, _ command: PlanCommand) -> InstallCommand? {
        let next = show(screen, plan: command)
        teardownSeen = false
        note = .planChanged
        return next
    }

    /// An install found whole: there is nothing left to agree to. Whether its
    /// storage is open no file of this Mac's says, and the operator asked to go
    /// on with it: so FarCast looks.
    private mutating func done() -> InstallCommand? {
        failure = nil
        failedRun = nil
        plan = nil
        result = nil
        wasAskedFor = false
        up = Set(InstallPart.allCases).subtracting([.datasphere])
        storage = .unknown
        screen = .ready
        return lookAtStorage()
    }

    /// Reads how the storage stands, where it is not known to be open.
    private mutating func lookAtStorage() -> InstallCommand? {
        guard let name, let storage, storage != .open else { return nil }
        note = nil
        return start(.storage(name))
    }

    // MARK: - The copy of the storage keys

    /// Whether the storage keys of `name` may be copied from this screen: of
    /// the FarCast that is ready on it, or of an instance the first screen
    /// lists, that has DataSphere and that no other farcast is at work on,
    /// which may be the one that erases them.
    public func mayCopyKeys(of name: String) -> Bool {
        switch screen {
        // `storage` is nil where there is no DataSphere, and so no keys.
        case .ready: name == self.name && storage != nil && lacking.isEmpty && !isGone && !isAtWork(on: name)
        case .start: isFarcastConfirmed && listing.map { KeyCopy.isOffered(name, in: $0) } == true
        default: false
        }
    }

    /// Whether the copy is being written now.
    public var isCopying: Bool { running?.kind == .copy }

    /// Whether the page's own button acts, as far as the flow knows: the
    /// passphrase is the screen's to look at.
    public var canSaveCopy: Bool {
        guard !isBusy, let keyCopy, keyCopy.place?.verdict == .free else { return false }
        return mayCopyKeys(of: keyCopy.name)
    }

    /// The page's own four actions. None of them touches what the screen
    /// under it says or waits for, but that a copy takes the turn of a read.
    private mutating func copying(_ action: InstallAction) -> InstallCommand? {
        guard !isBusy else { return nil }
        switch action {
        case .copyKeys(let name) where mayCopyKeys(of: name): keyCopy = KeyCopy(of: name)
        case .placeCopy(let place): keyCopy?.choose(place)
        case .leaveCopy: keyCopy = nil
        case .saveCopy where canSaveCopy: return saveCopy()
        default: break
        }
        return nil
    }

    private mutating func saveCopy() -> InstallCommand? {
        guard let keyCopy, let place = keyCopy.place else { return nil }
        heldUp = running
        letGo()
        running = .copyKeys(name: keyCopy.name, path: place.path)
        return running
    }

    /// Says on the page what became of the copy, and on no other: it changed
    /// nothing in the instance. The read it held up is made again.
    private mutating func copyEnded(_ reply: InstallReply, at path: String) -> InstallCommand? {
        keyCopy?.end(reply, at: path)
        guard let read = heldUp else { return nil }
        heldUp = nil
        return look(read)
    }

    /// A reply that answers another question: a bug in whoever ran it.
    private static let unexpected = InstallFailure(kind: .internal, message: "farcast answered another question")

    // MARK: - Moving

    /// Turns to `name`, to remove it: the install the wizard is on, or one the
    /// first screen lists, which nothing of another comes along to. One just
    /// removed is neither.
    private mutating func take(_ name: String, listed: Bool) -> Bool {
        if case .removed = screen { return false }
        // Nor is one removed that another farcast is at work on.
        guard !isAtWork(on: name) else { return false }
        guard self.name != name else { return true }
        guard listed else { return false }
        turn(to: name)
        return true
    }

    private mutating func turn(to name: String) {
        clear()
        self.name = name
        let state = listing?.pending.first { $0.name == name }?.state
        didSetupRun = state == .coordinatesReceived || state == .verified
        hasLine = didSetupRun
    }

    /// Moves to a screen that shows a plan, and asks for it.
    private mutating func show(_ screen: InstallScreen, plan command: PlanCommand) -> InstallCommand? {
        guard let name else { return nil }
        // Another try at the same plan keeps what was said over it.
        if self.screen != screen { note = nil }
        if screen != .release { wasRefusedForData = false }
        self.screen = screen
        plan = nil
        retypedName = ""
        return start(.plan(command, name: name))
    }

    private mutating func goHome() -> InstallCommand? {
        clear()
        screen = .start
        return isFarcastConfirmed ? start(.listing) : nil
    }

    /// Forgets the install the wizard was on, its offer too: the next one
    /// opens on a name of its own. What farcast said of the cluster of a name
    /// (`anothers`) stays, since the start leads to its removal.
    private mutating func clear() {
        name = nil
        askedFor = nil
        check = nil
        checkedInputs = nil
        setup = nil
        didSetupRun = false
        hasLine = false
        plan = nil
        up = []
        result = nil
        storage = nil
        released = nil
        abandoned = nil
        lastTeardown = nil
        unreadAnswer = nil
        wasAskedFor = false
        isInDoubt = false
        wasRefusedForData = false
        warnings = []
        failure = nil
        note = nil
        draft = InstallDraft()
        offer = nil
        pasted = ""
        teardownSeen = false
        retypedName = ""
        keyCopy = nil
    }

    private mutating func start(_ command: InstallCommand) -> InstallCommand? {
        running = command
        failure = nil
        failedRun = nil
        phases = command.phases.map { PhaseProgress(phase: $0) }
        lastWordAt = nil
        switch command {
        // What this Mac holds is no longer what farcast listed.
        case .setup, .verify, .confirm: listing = nil
        case .listing, .offer, .check, .show, .plan, .storage, .copyKeys: break
        }
        return command
    }

    private mutating func stop() {
        running = nil
    }

    /// Goes on without the read in progress, whose reply is still to come.
    private mutating func letGo() {
        guard let running else { return }
        unheard.append(running)
        stop()
    }

    /// Marks off one step and no other: one that begins says nothing of those
    /// before it. A step that farcast comes back to moves to the end, where
    /// it is now.
    private mutating func mark(_ event: ProgressEvent) {
        let state: PhaseProgress.State = switch event.state {
        case .began: .going
        case .waiting(let attempt, let retryIn, let until): .waiting(attempt: attempt, retryIn: retryIn, until: until)
        case .ended: .done
        }
        let step = PhaseProgress(phase: event.phase, part: event.part, state: state)
        guard let at = phases.firstIndex(where: { $0.id == step.id }) else { return phases.append(step) }
        if phases[at].state == .done, state != .done {
            phases.remove(at: at)
            phases.append(step)
        } else {
            phases[at].state = state
        }
    }
}
