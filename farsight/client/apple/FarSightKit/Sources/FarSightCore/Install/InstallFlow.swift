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
    case startNew
    /// Go on with a pending install or an instance, by name.
    case goOn(String)
    /// Remove a pending install.
    case remove(String)
    case release(String)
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
}

/// Something the wizard says once, over the screen it moved to.
public enum InstallNote: Sendable, Equatable {
    /// The plan changed between its review and its confirm, and is a new one.
    case planChanged
}

/// One step of a run, as its checklist shows it.
public struct PhaseProgress: Sendable, Equatable, Identifiable {
    public enum State: Sendable, Equatable {
        case toDo
        case going
        case waiting(attempt: Int, retryIn: Int)
        case done
    }

    public var phase: InstallPhase
    public var state: State
    public var id: InstallPhase { phase }

    public init(phase: InstallPhase, state: State = .toDo) {
        self.phase = phase
        self.state = state
    }
}

/// The wizard as a value: which screen it is on, what it knows, and which
/// run of farcast comes next. It runs nothing itself: `handle` and `receive`
/// return the run to start, if any, and whoever holds the flow starts it and
/// brings back what came of it. One run at a time, always.
public struct InstallFlow: Sendable, Equatable {
    public private(set) var screen: InstallScreen = .start
    /// The run in progress.
    public private(set) var running: InstallCommand?
    /// Its steps.
    public private(set) var phases: [PhaseProgress] = []
    /// Why the last run failed, while its screen stands.
    public private(set) var failure: InstallFailure?
    public private(set) var note: InstallNote?
    public private(set) var warnings: [InstallWarning] = []

    /// The copies of farcast found, for the operator to pick from.
    public let candidates: [FarcastCandidate]
    /// The copy picked, or the one confirmed before; nil for neither.
    public private(set) var farcast: String?
    /// Whether that copy has answered. Until one has, nothing else runs.
    public private(set) var isFarcastConfirmed: Bool

    public private(set) var listing: InstallListing?
    public private(set) var offer: InstallOffer?
    /// The instance the wizard is on; nil before its keys are made.
    public private(set) var name: String?
    /// farcast's verdict on the form, and the form it is on.
    public private(set) var check: InstallCheck?
    private var checkedInputs: InstallInputs?
    public private(set) var setup: SetupDocument?
    /// The setup ran to its end in Cloud Shell: only then does it print the
    /// line, which this Mac was given.
    public private(set) var didSetupRun = false
    public private(set) var plan: PlanDocument?
    /// The plan was confirmed, and stays on screen only for what became of
    /// it: a digest is agreed to once.
    private var isPlanSpent = false
    /// The parts of it that are up, from this sitting or an earlier one.
    public private(set) var up: Set<InstallPart> = []
    /// What removes the setup, kept from its removal's yes on: farcast may no
    /// longer have it, whatever that removal came back with.
    public private(set) var lastTeardown: Teardown?
    /// An install was agreed to and did not end well: the cluster may exist,
    /// and bill, whatever the operator answers next.
    public private(set) var clusterMayExist = false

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
    /// The operator says the teardown ended complete in Cloud Shell.
    public var teardownSeen = false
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
    /// later plan has one.
    public var teardown: Teardown? {
        if case .block = plan?.teardown { return plan?.teardown }
        return lastTeardown ?? plan?.teardown
    }

    /// Whether the screen's main button acts.
    public var canGoAhead: Bool {
        // What S1 asks farcast for is the form's too, and holds nobody up.
        if screen == .before { return true }
        guard running == nil else { return false }
        switch screen {
        case .start: return farcast != nil
        case .before: return true
        case .keys: return currentCheck?.isAccepted == true
        case .basics:
            guard let offer, draft.inputs(in: offer.catalogue) != nil else { return false }
            return currentCheck?.isAccepted != false
        case .google: return pastedLine.line != nil && failure?.kind != .lineRefused
        case .checking, .creating, .ready, .removed, .explain: return false
        case .cost, .abandon, .release: return canConfirm
        }
    }

    /// Whether the plan on screen may be confirmed, which it is once. A
    /// release takes the name typed again as well.
    public var canConfirm: Bool {
        guard running == nil, !isPlanSpent, let plan, plan.isConfirmable, plan.instance == name else { return false }
        return switch screen {
        case .cost: plan.command == .install
        case .abandon: plan.command == .abandon
        case .release: plan.command == .release && retypedName == plan.instance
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
        // The main button is out while anything runs, so a second press of
        // it does nothing; a window opened again finds the run it left.
        guard !isBusy, action != .goAhead || canGoAhead, running == nil || action != .look else { return nil }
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
                  candidates.contains(where: { $0.path == path && $0.problem == nil })
            else { return nil }
            farcast = path
            failure = nil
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
            return show(.release, plan: .release)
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
        }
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
            guard let name, let line = pastedLine.line else { return nil }
            didSetupRun = true
            screen = .checking
            return start(.verify(name: name, line: line))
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
        switch screen {
        case .start: return farcast == nil ? nil : start(.listing)
        case .before: return offer == nil ? start(.offer) : nil
        case .basics:
            return offer == nil || failedRun == .offer ? start(.offer) : goAhead()
        case .keys: return goAhead()
        case .google: return name.map { InstallCommand.show($0) }.flatMap { start($0) }
        case .checking:
            // Another setup is held there: no try changes it.
            guard let name, failure?.kind != .setupMismatch else { return nil }
            // farcast kept the line, unless it says it is not that far.
            return start(.verify(name: name, line: failure?.kind == .installState ? pastedLine.line : nil))
        case .cost, .creating: return show(.cost, plan: .install)
        case .abandon: return show(.abandon, plan: .abandon)
        case .release: return show(.release, plan: .release)
        case .ready, .removed, .explain: return nil
        }
    }

    private mutating func back() -> InstallCommand? {
        // Neither is left this way, and what it says stands.
        if screen == .start || screen == .creating { return nil }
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

    private mutating func goOn(_ name: String) -> InstallCommand? {
        guard screen == .start, let listing, let resume = InstallResume(name, in: listing) else { return nil }
        turn(to: name)
        switch resume {
        case .showSetup:
            screen = .google
            return start(.show(name))
        case .verifyAgain:
            screen = .checking
            return start(.verify(name: name, line: nil))
        case .plan: return show(.cost, plan: .install)
        case .finishCreate, .finishParts:
            clusterMayExist = true
            up = listing.instances.first { $0.name == name }.map(InstallPart.up) ?? []
            return show(.cost, plan: .install)
        case .finishRelease: return show(.release, plan: .release)
        case .removeOnly: return show(.abandon, plan: .abandon)
        case .done:
            up = Set(InstallPart.allCases)
            screen = .ready
            return nil
        case .explain(let reason):
            screen = .explain(reason)
            return nil
        }
    }

    // MARK: - The runs

    /// Marks off a step of the run in progress.
    public mutating func progress(_ event: InstallEvent, of command: InstallCommand) {
        guard command == running else { return }
        switch event {
        case .began(let phase): mark(phase, .going)
        case .waiting(let phase, let attempt, let retryIn): mark(phase, .waiting(attempt: attempt, retryIn: retryIn))
        case .ended(let phase): mark(phase, .done)
        case .warning(let warning): if !warnings.contains(warning) { warnings.append(warning) }
        }
        up.formUnion(phases.filter { $0.state == .done }.flatMap(\.phase.brings))
    }

    /// Takes what a run came back with, and returns the next to start, if
    /// any. A reply to a run no longer in progress changes nothing, and must
    /// still be brought here: every run answers once.
    public mutating func receive(_ reply: InstallReply, to command: InstallCommand) -> InstallCommand? {
        // A read let go of and one like it begun since cannot be told apart
        // by their commands: the first to answer is taken for the first
        // that began.
        if let owed = unheard.firstIndex(of: command) {
            unheard.remove(at: owed)
            return nil
        }
        guard command == running else { return nil }
        stop()
        if case .failed(let failure) = reply { return failed(failure, command) }
        switch (command, reply) {
        case (.listing, .listing(let listing)):
            self.listing = listing
            isFarcastConfirmed = true
        case (.offer, .offer(let offer)):
            let first = self.offer == nil
            self.offer = offer
            // Another draw changes the name and nothing the operator chose;
            // one that found none leaves the name as it is.
            if let name = offer.suggestedName { draft.name = name }
            if first { draft.suggest(offer.catalogue.suggestion(timeZone: timeZone)) }
        case (.check(let inputs), .checked(let check)):
            self.check = check
            checkedInputs = inputs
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
            return show(.cost, plan: .install)
        case (.plan(let planned, let name), .plan(let plan)):
            guard plan.command == planned, plan.instance == name else { return failed(Self.unexpected, command) }
            self.plan = plan
            isPlanSpent = false
        case (.confirm(let confirmed, _, _), .done): return done(confirmed)
        default: return failed(Self.unexpected, command)
        }
        return nil
    }

    private mutating func shown(_ setup: SetupDocument) -> InstallCommand? {
        self.setup = setup
        name = setup.name
        screen = .google
        return nil
    }

    private mutating func done(_ command: PlanCommand) -> InstallCommand? {
        switch command {
        case .install:
            clusterMayExist = false
            up = Set(InstallPart.allCases).subtracting(warnings.compactMap(\.leavesLocked))
            plan = nil
            screen = .ready
            return nil
        case .abandon, .release:
            plan = nil
            setup = nil
            pasted = ""
            up = []
            clusterMayExist = false
            screen = .removed(command)
            return nil
        }
    }

    private mutating func failed(_ failure: InstallFailure, _ command: InstallCommand) -> InstallCommand? {
        self.failure = failure
        failedRun = command
        switch (command, failure.kind) {
        case (.setup, _) where failure.isOfTheName:
            // Taken since farcast looked: the name is the form's to change.
            check = nil
            checkedInputs = nil
            screen = .basics
            return nil
        case (.show, .installState), (.show, .pendingUnrecorded), (.verify, .pendingUnrecorded):
            // Its setup was never shown, and cannot be, or nothing on this
            // Mac says what it was: only its removal is left, with farcast's
            // reason over it.
            let removal = show(.abandon, plan: .abandon)
            self.failure = failure
            return removal
        case (.verify(let name, _), .lineRefused):
            screen = .google
            guard setup == nil else { return nil }
            let shown = start(.show(name))
            self.failure = failure
            return shown
        case (.confirm(let command, let name, _), .planChanged):
            // Planned again, and shown again, before anything is done.
            if command == .install { screen = .cost }
            // Nothing was done: the new plan carries its own teardown, and
            // the old one may no longer be true.
            self.failure = nil
            plan = nil
            lastTeardown = nil
            teardownSeen = false
            retypedName = ""
            note = .planChanged
            return start(.plan(command, name: name))
        case (.confirm(.install, _, _), _):
            clusterMayExist = true
            return nil
        case (.confirm(.abandon, _, _), .installState), (.confirm(.abandon, _, _), .nameTaken):
            // The entry is a pending install no more: an instance may hold
            // its accounts now, and the teardown would delete them.
            plan = nil
            lastTeardown = nil
            return nil
        default: return nil
        }
    }

    /// A reply that answers another question: a bug in whoever ran it.
    private static let unexpected = InstallFailure(kind: .internal, message: "farcast answered another question")

    // MARK: - Moving

    /// Turns to `name`: the install the wizard is on, or one the first
    /// screen lists, which nothing of another comes along to. One just
    /// removed is neither.
    private mutating func take(_ name: String, listed: Bool) -> Bool {
        if case .removed = screen { return false }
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
    }

    /// Moves to a screen that shows a plan, and asks for it.
    private mutating func show(_ screen: InstallScreen, plan command: PlanCommand) -> InstallCommand? {
        guard let name else { return nil }
        // Another try at the same plan keeps what was said over it.
        if self.screen != screen { note = nil }
        self.screen = screen
        plan = nil
        teardownSeen = false
        retypedName = ""
        return start(.plan(command, name: name))
    }

    private mutating func goHome() -> InstallCommand? {
        clear()
        screen = .start
        return isFarcastConfirmed ? start(.listing) : nil
    }

    /// Forgets the install the wizard was on, its offer too: the next one
    /// opens on a name of its own.
    private mutating func clear() {
        name = nil
        check = nil
        checkedInputs = nil
        setup = nil
        didSetupRun = false
        plan = nil
        up = []
        lastTeardown = nil
        clusterMayExist = false
        warnings = []
        failure = nil
        note = nil
        draft = InstallDraft()
        offer = nil
        pasted = ""
        teardownSeen = false
        retypedName = ""
    }

    private mutating func start(_ command: InstallCommand) -> InstallCommand? {
        running = command
        failure = nil
        failedRun = nil
        phases = command.phases.map { PhaseProgress(phase: $0) }
        switch command {
        // What this Mac holds is no longer what farcast listed.
        case .setup, .verify, .confirm: listing = nil
        case .listing, .offer, .check, .show, .plan: break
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

    /// A step under way says the ones before it are over, so a step farcast
    /// passes over in silence never stays open behind one that began.
    private mutating func mark(_ phase: InstallPhase, _ state: PhaseProgress.State) {
        guard let at = phases.firstIndex(where: { $0.phase == phase }) else { return }
        for i in phases.indices where i < at { phases[i].state = .done }
        phases[at].state = state
    }
}
