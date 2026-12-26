import Foundation
import Observation
import SwiftUI
import FarSightCore

/// Which step of the install is on screen, and what on it the help is about.
/// `InstallFlow` stays the truth of what was done and asks for every run:
/// this follows it, and lets the operator look back without undoing it.
///
/// It is kept beside the model and not by a window, so a closed window finds
/// the step it left.
@Observable
public final class InstallJourney {
    struct Flight: Equatable {
        static let duration: TimeInterval = 0.8
        var from: InstallStep
        var start: Date
    }

    /// Where the Install step stands.
    enum State: Equatable {
        /// farcast is finding out what is there already.
        case asking
        case question
        /// There is nothing to agree to: Google or farcast refused.
        case held(InstallFailure)
        case working
        case stopped(InstallFailure)
        case ready
    }

    /// What was chosen for an install, kept while the wizard is not on it.
    private struct Kept {
        var name: String
        var offer: InstallOffer
        var draft: InstallDraft
    }

    /// What the first step has picked.
    enum Pick: Equatable {
        case new
        /// Something this device holds, by its line's id.
        case held(String)
    }

    let model: InstallModel
    private(set) var step: InstallStep = .welcome
    /// The furthest step been to.
    private(set) var reached: InstallStep = .welcome
    private(set) var flight: Flight?
    /// What the help is about, a step.
    var picked: [InstallStep: String] = [:]
    /// Whether a narrow window's help is open.
    var isHelpOpen = false
    /// What is open to read over the step.
    var reading: InstallReading?
    /// Whether the places are listed instead of drawn.
    var listsPlaces = false
    /// Where in Google's five steps the operator says they are, or in the
    /// four of a teardown.
    var at = 1
    /// The text for Cloud Shell was copied, and is on its way there.
    var isCopied = false
    /// Which way on of the first step's was picked; nil for its first.
    var pick: Pick?
    /// The operator says there is nothing at the provider to take down, or
    /// no way to: the removal goes on without the teardown.
    var removesAnyway = false
    /// The copy of the storage keys was asked for.
    var asksForCopy = false
    /// FarSight's own map, once the operator goes in.
    private(set) var world: WorldModel?
    var reduceMotion = false
    /// How much higher a step's panes are than the room they have: what the
    /// tests look at, since a pane that does not fit is cut off.
    @ObservationIgnored var overflow: [InstallStep: CGFloat] = [:]
    /// The place the wizard opened on.
    private(set) var home: String?
    /// The teardown was done before the removal, and is shown only in case.
    private(set) var wasTornDown = false
    private var kept: Kept?
    @ObservationIgnored private var wantsKeys = false
    @ObservationIgnored private var last: InstallScreen = .start
    @ObservationIgnored private var said: InstallFailure?
    @ObservationIgnored private var saidChanged = false
    /// What VoiceOver was last told.
    @ObservationIgnored private(set) var spoken = ""
    /// The limit of the plan last agreed to: all there is of it for an
    /// install gone on with later, once its plan is done.
    @ObservationIgnored private var agreedLimitCents: Int?
    /// The project of the removal last begun, which its teardown still names
    /// once its plan is done.
    var leftProject: String?
    @ObservationIgnored private var flights = 0
    @ObservationIgnored private var isComing = false

    public init(model: InstallModel) {
        self.model = model
        model.changed = { [weak self] in self?.soon() }
        model.restarted = { [weak self] in self?.reset() }
    }

    /// As new, for another go.
    private func reset() {
        flights += 1
        flight = nil
        step = .welcome
        reached = .welcome
        home = nil
        kept = nil
        world = nil
        last = .start
        forget()
    }

    /// Nothing of the install last looked at.
    private func forget() {
        picked = [:]
        isHelpOpen = false
        reading = nil
        pick = nil
        asksForCopy = false
        wantsKeys = false
        said = nil
        saidChanged = false
        agreedLimitCents = nil
        leftProject = nil
        beginPaste()
    }

    /// A guide to Cloud Shell from its first step.
    func beginPaste() {
        at = 1
        isCopied = false
        removesAnyway = false
    }

    // MARK: - What is known

    var flow: InstallFlow { model.flow }
    private var mine: Kept? { kept?.name == flow.name ? kept : nil }
    var offer: InstallOffer? { flow.offer ?? mine?.offer }
    var draft: InstallDraft { flow.offer == nil ? mine?.draft ?? flow.draft : flow.draft }
    /// Its keys are made: the choices before them stay as they are.
    var isFixed: Bool { flow.name != nil }
    var isReady: Bool { flow.screen == .ready }
    /// The install is done, and its storage was not opened.
    var isLocked: Bool { isReady && !flow.up.contains(.datasphere) }
    /// An install began for it before, and may have made its cluster.
    var isGoingOn: Bool { flow.clusterMayExist || flow.up.contains(.cluster) }
    /// Whether a removal is on screen instead of a step.
    var isRemoving: Bool { InstallStep.of(flow.screen).isEmpty }

    var state: State {
        if isReady { return .ready }
        let trouble = flow.failure ?? flow.plan?.blocks.first
        if flow.screen == .creating { return trouble.map { .stopped($0) } ?? .working }
        if let trouble { return .held(trouble) }
        return flow.canConfirm ? .question : .asking
    }

    var building: InstallPart? { state == .working ? InstallPart.allCases.first { !flow.up.contains($0) } : nil }

    /// What this device holds already, each with its way on.
    var held: [StartEntry] {
        guard flow.screen == .start, flow.isFarcastConfirmed else { return [] }
        return flow.listing.map(StartEntry.all) ?? []
    }

    /// The one of them picked: the first, until another is, or a new install.
    var entry: StartEntry? {
        switch pick {
        case .new: nil
        case .held(let id): held.first { $0.id == id }
        case nil: held.first
        }
    }

    /// Why a step before Google cannot go on, where the step itself has no
    /// place to say it: a read that failed, and nothing the form can mend.
    var trouble: InstallFailure? {
        guard flow.running == nil, let failure = flow.failure, !failure.isOfTheName, InstallStep.of(flow.screen).contains(step) else { return nil }
        return switch flow.screen {
        case .start, .before, .keys: failure
        case .basics: flow.offer == nil || step == .name ? failure : nil
        case .google: flow.setup == nil ? failure : nil
        default: nil
        }
    }

    func isDone(_ step: InstallStep) -> Bool {
        switch step {
        case .install: isReady
        case .google: InstallStep.of(flow.screen).contains(.install)
        case .keys: isFixed
        case .removal: false
        case .name: isFixed || (step < reached && wants(step) == nil && flow.failure?.isOfTheName != true && flow.currentCheck?.isAccepted != false)
        case .welcome, .cloud, .place, .limit: isFixed || (step < reached && wants(step) == nil)
        }
    }

    /// What a step's own choice still needs, before the keys are made.
    private func wants(_ step: InstallStep) -> InstallDraft.Need? {
        guard let offer = flow.offer else { return nil }
        let mine: [InstallDraft.Need] = switch step {
        case .cloud: [.cloud]
        case .place: [.region, .acknowledgement]
        case .limit: [.cost]
        case .name: [.name, .project]
        default: []
        }
        return flow.draft.needs(in: offer.catalogue).first(where: mine.contains)
    }

    /// Whether a step has anything to show: what was chosen for an install
    /// gone on with later is not known here.
    private func isKnown(_ step: InstallStep) -> Bool {
        step <= .welcome || step >= .google || !isFixed || offer != nil
    }

    /// While the keys are being made, nothing they are made for can be
    /// chosen again.
    func canShow(_ step: InstallStep) -> Bool {
        step == self.step || (step <= reached && isKnown(step) && (isFixed || !flow.isBusy))
    }

    private func beside(_ step: InstallStep, _ by: Int) -> InstallStep? {
        var at = step.rawValue + by
        while InstallStep.path.indices.contains(at) {
            if isKnown(InstallStep.path[at]) { return InstallStep.path[at] }
            at += by
        }
        return nil
    }

    // MARK: - Moving

    /// Back, and a press on the bar. Before the keys are made, going back
    /// takes the wizard back with it; after, it only shows.
    func go(to next: InstallStep) {
        guard next != step, canShow(next) || (!flow.isBusy && next.rawValue == step.rawValue + 1) else { return }
        if !isFixed, !flow.isBusy {
            // Whoever goes elsewhere meanwhile asks for the keys no more.
            wantsKeys = false
            switch next {
            case .welcome:
                if flow.screen == .keys { model.send(.back) }
                if flow.screen == .basics { model.send(.back) }
            case .cloud, .place, .limit, .name:
                if flow.screen == .keys { model.send(.back) }
                if flow.screen == .before { model.send(.goAhead) }
                guard flow.screen == .basics else { return }
            case .keys:
                last = flow.screen
                wantsKeys = true
                model.send(.goAhead)
                follow()
                return
            case .google, .install, .removal: return
            }
        }
        fly(to: next)
    }

    /// A new install was begun beside something this device holds.
    private var beganBeside: Bool { flow.screen == .before && flow.listing.map(StartEntry.all)?.isEmpty == false }

    var canGoBack: Bool { step == .welcome ? beganBeside : isFixed || !flow.isBusy }

    func back() {
        guard canGoBack else { return }
        if step == .welcome { return model.send(.home) }
        if let before = beside(step, -1) { go(to: before) }
    }

    /// The bar's one forward button, on the step it is on.
    func next() {
        guard canGoOn else { return }
        if trouble != nil {
            // What the check says is answered as it is after Next.
            if step == .name { wantsKeys = true }
            return model.send(.tryAgain)
        }
        // A step looked back at: on to the one after it.
        if step < reached, isFixed, let after = beside(step, 1) { return fly(to: after) }
        switch step {
        case .welcome:
            guard flow.isFarcastConfirmed else { return model.send(.checkFarcast) }
            if let entry { return model.send(.goOn(entry.name)) }
            if flow.screen == .start { model.send(.startNew) }
            go(to: .cloud)
        case .cloud: go(to: .place)
        case .place: go(to: .limit)
        case .limit: go(to: .name)
        case .name: go(to: .keys)
        case .keys: model.send(.goAhead)
        case .google: model.send(flow.screen == .checking ? .tryAgain : .goAhead)
        case .install, .removal: break
        }
    }

    var canGoOn: Bool {
        if trouble != nil { return step != .name || flow.offer == nil || flow.canGoAhead }
        if step < reached, isFixed { return true }
        // The offer holds nobody up before the step that shows it.
        guard flow.running == nil || step <= .cloud else { return false }
        let needs = flow.offer.map { flow.draft.needs(in: $0.catalogue) } ?? InstallDraft.Need.allCases
        return switch step {
        case .welcome: !flow.isFarcastConfirmed ? flow.farcast != nil && flow.running == nil : flow.screen == .before || !held.isEmpty
        case .cloud: flow.draft.cloud?.isReady == true
        case .place: !needs.contains(.region) && !needs.contains(.acknowledgement)
        case .limit: !needs.contains(.cost)
        case .name, .keys: flow.canGoAhead
        case .google: flow.screen == .checking ? flow.failure != nil && flow.failure?.kind != .setupMismatch : flow.canGoAhead
        case .install, .removal: false
        }
    }

    /// The forward button's name; nil where the step has a yes of its own,
    /// or no way forward.
    var nextName: String? {
        if trouble != nil { return "Try again" }
        if step < reached, isFixed { return "Next" }
        return switch step {
        case .welcome: !flow.isFarcastConfirmed ? "Check it" : entry?.action ?? "Start"
        case .cloud, .place, .limit, .name: "Next"
        case .keys: "Make the keys"
        case .google: flow.failure?.kind == .setupMismatch ? nil : flow.screen == .checking && flow.failure != nil ? "Try again" : "Check it"
        case .install, .removal: nil
        }
    }

    /// Why the way on is closed, or what is under way.
    var hint: (text: String, isWorking: Bool)? {
        if let news { return (news, false) }
        if step < reached, isFixed { return nil }
        if flow.running != nil {
            switch step {
            case .welcome where !flow.isFarcastConfirmed: return ("Asking it what this \(InstallWords.device) holds…", true)
            case .name: return ("Checking the name…", true)
            case .keys: return ("Making the keys on this \(InstallWords.device)…", true)
            case .google where flow.screen == .checking: return ("Asking Google…", true)
            case .install where state == .asking: return ("Asking Google what is there already…", true)
            case .cloud: break
            default: return nil
            }
        }
        guard !canGoOn else { return nil }
        switch step {
        case .welcome: return flow.isFarcastConfirmed || flow.candidates.isEmpty ? nil : ("Pick a copy to go on", false)
        case .cloud: return ("Pick a cloud to go on", false)
        case .place: return flow.draft.regionID.isEmpty ? ("Pick a place to go on", false) : ("Say that your billing qualifies, or pick another place", false)
        case .limit:
            if case .other(let typed) = flow.draft.cost, !typed.isEmpty { return ("Type dollars, such as 150 or 149.50", false) }
            return ("Pick a limit to go on", false)
        case .name:
            for before in [InstallStep.cloud, .place, .limit] where wants(before) != nil { return ("\(before.label) is not settled yet", false) }
            // What is wrong with either is said beside it.
            return wants(.name) == nil ? nil : ("It needs a name and a project", false)
        case .google: return flow.screen == .google && flow.setup != nil ? ("It needs the line Cloud Shell prints", false) : nil
        default: return nil
        }
    }

    /// What came of a run while another step is looked at.
    private var news: String? {
        if step != .google, flow.screen == .checking, flow.failure != nil { return "The check with Google stopped. Go to Connect" }
        guard step != .install else { return nil }
        if case .stopped = state { return "The install stopped. Go to Install" }
        if flow.screen == .cost, flow.note == .planChanged, flow.plan != nil { return "The plan changed, and nothing was done. Go to Install" }
        return flow.screen == .ready ? "It is ready. Go to Install" : nil
    }

    private func fly(to next: InstallStep) {
        guard next != step else { return }
        flight = reduceMotion ? nil : Flight(from: step, start: .now)
        flights += 1
        let mine = flights
        step = next
        // What was only read about there is not what was chosen.
        if next == .cloud { picked[.cloud] = nil }
        reached = max(reached, next)
        isHelpOpen = false
        reading = nil
        say("\(title(next)). \(about(next))")
        guard flight != nil else { return }
        Task {
            try? await Task.sleep(for: .seconds(Flight.duration))
            if mine == flights { flight = nil }
        }
    }

    private func say(_ text: String) {
        spoken = text
        AccessibilityNotification.Announcement(text).post()
    }

    /// Where the flight is at `date`: 0 at the step left, 1 at the one come to.
    func progress(at date: Date) -> CGFloat {
        guard let flight else { return 1 }
        let x = min(max(date.timeIntervalSince(flight.start) / Flight.duration, 0), 1)
        return x < 0.5 ? 4 * x * x * x : 1 - pow(-2 * x + 2, 3) / 2
    }

    // MARK: - Acts

    /// The one yes, which only a plan on screen takes.
    func agree() {
        guard flow.screen == .cost, flow.canConfirm else { return }
        picked[.install] = nil
        agreedLimitCents = flow.plan?.cost?.limitCents
        model.send(.confirm)
    }

    func notNow() { model.send(flow.screen == .cost ? .notNow : .home) }

    /// Starts taking the install out again: farcast says what goes, and the
    /// operator is asked, before anything does.
    func remove() {
        guard let name = flow.name ?? entry?.name else { return }
        let isMade = flow.clusterMayExist || !flow.up.isEmpty || flow.listing?.instances.contains { $0.name == name } == true
        model.send(isMade ? .release(name) : .remove(name))
    }

    func enter() {
        world = WorldModel(world: Self.world(flow, limitCents: agreedLimitCents ?? draft.costLimitCents))
    }

    // MARK: - The help

    /// Says what a thing is. In a narrow window it opens over the choices.
    func explain(_ id: String, on step: InstallStep, opens: Bool) {
        let isSame = picked[step] == id
        picked[step] = isSame && (isHelpOpen || !opens) ? nil : id
        if opens { isHelpOpen = picked[step] != nil }
    }

    /// The step's own help, from its (?).
    func explainStep() {
        if !isHelpOpen { picked[isRemoving ? .removal : step] = nil }
        isHelpOpen.toggle()
    }

    // MARK: - Following the wizard

    /// Follows once what is happening now has happened: a change may come
    /// from the middle of one of the wizard's own moves.
    private func soon() {
        guard !isComing else { return }
        isComing = true
        Task {
            isComing = false
            follow()
        }
    }

    func follow() {
        if home == nil, flow.offer != nil { home = flow.draft.regionID }
        if let name = flow.name, let offer = flow.offer { kept = Kept(name: name, offer: offer, draft: flow.draft) }
        if wantsKeys, flow.running == nil {
            wantsKeys = false
            // The limit's own warnings were read on its step.
            if flow.screen == .basics, flow.failure == nil, let check = flow.currentCheck, check.isAccepted {
                if check.projectInUse {
                    // To the warning, which the next press goes past.
                    picked[.name] = "own"
                    fly(to: .name)
                } else {
                    model.send(.goAhead)
                }
            } else if flow.screen == .basics {
                // To what farcast refuses, wherever the press was made.
                fly(to: .name)
            }
        }
        if flow.screen != last { turn(from: last) }
        // Nothing here yet: a new install, whose offer comes meanwhile.
        if flow.screen == .start, flow.running == nil, flow.listing != nil, held.isEmpty { model.send(.startNew) }
        if let failure = flow.failure ?? flow.plan?.blocks.first, failure != said { say(Display.message(failure.message)) }
        said = flow.failure ?? flow.plan?.blocks.first
        let isChanged = flow.note == .planChanged && flow.plan != nil
        if isChanged, !saidChanged { say(InstallWords.planChanged) }
        saidChanged = isChanged
    }

    private func turn(from left: InstallScreen) {
        // Whoever looks back at another step is left there.
        let wasHere = InstallStep.of(left).contains(step)
        last = flow.screen
        if flow.screen == .start {
            forget()
            reached = .welcome
            // From a removal begun on the first step there is nowhere to fly.
            if step == .welcome { say("\(title(.welcome)). \(about(.welcome))") } else { fly(to: .welcome) }
            return
        }
        if isRemoving {
            if case .removed = flow.screen { wasTornDown = flow.teardownSeen }
            isHelpOpen = false
            reading = nil
            picked[.removal] = nil
            beginPaste()
            say("\(title(.removal)). \(about(.removal))")
            return
        }
        if flow.screen == .google, InstallStep.of(left) != [.google] { beginPaste() }
        if flow.screen == .cost || flow.screen == .creating || flow.screen == .ready { reading = nil }
        if let to = InstallStep.of(flow.screen).last, !InstallStep.of(flow.screen).contains(step) {
            if wasHere { return fly(to: to) }
            reached = max(reached, to)
        }
        if flow.screen == .ready { say("\(title(.install)). \(about(.install))") }
    }

    // MARK: - FarSight's world, at the end

    /// The map as it would stand once an install is done, made up from the
    /// parts installed and marked illustrative by its source.
    static func world(_ flow: InstallFlow, limitCents: Int?) -> World {
        let id = flow.name ?? "your-farcast"
        let space = Instance.systemNamespace
        let system = AppGroup(id: "\(id)/\(space)", namespace: space, source: "", isSystem: true, apps: InstallPart.allCases.compactMap { part in
            part.role.map { role in
                // One that is locked is not ready.
                let isUp = flow.up.contains(part)
                return Application(
                    id: SystemComponent.appID(role, in: id), name: part.name, role: part.brief, state: isUp ? .running : .starting, system: role,
                    ready: isUp ? 1 : 0, desired: 1
                )
            }
        })
        let limit = limitCents ?? flow.listing?.instances.first { $0.name == id }?.drawableLimitCents
        return World(
            instances: [Instance(
                id: id,
                spending: Spending(expectedCents: 12, totalCents: 12, limitCents: limit, recordedLimitCents: limit, level: .ok, atFloor: false),
                groups: [system], status: .running, readAt: .now, cloudLogging: .unknown
            )],
            devices: [Device(id: World.operatorDeviceID, name: "This \(InstallWords.device)", role: .operator, note: "holds the keys", health: .healthy)],
            hosts: [],
            connections: [
                Connection(
                    id: "tunnel", from: .device(World.operatorDeviceID), to: .app(SystemComponent.appID(.boundary, in: id)), kind: .tunnel,
                    evidence: .observed, label: "encrypted tunnel"
                ),
                Connection(
                    id: "watch", from: .app(SystemComponent.appID(.monitor, in: id)), to: .app(SystemComponent.appID(.boundary, in: id)), kind: .watch,
                    evidence: .observed, label: ""
                ),
            ],
            alerts: flow.up.contains(.datasphere) ? [] : [WorldAlert(
                id: "sealed", kind: .sealed, severity: .critical, title: "Storage is sealed", subject: .app(SystemComponent.appID(.storage, in: id))
            )],
            source: .fixture
        )
    }
}
