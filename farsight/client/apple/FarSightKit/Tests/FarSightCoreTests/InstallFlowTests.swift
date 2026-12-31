import Testing
@testable import FarSightCore

/// What farcast would answer, made by hand. Every name, project and ID here
/// is invented.
enum InstallReplies {
    static let farcast = "/opt/homebrew/bin/farcast"

    /// The line an install waits for. Each install draws IDs of its own.
    static func want(_ name: String) -> SetupLines.SetupLine {
        let mark = String(name.prefix(1))
        func id(_ kind: String, _ length: Int) -> String { kind + String(repeating: mark, count: length - kind.count) }
        return SetupLines.SetupLine(
            project: "made-up-\(name)", pool: id("p", 32), readerProvider: id("r", 32), writerProvider: id("w", 32),
            readerAccount: id("ra", 30), writerAccount: id("wa", 30), nodeAccount: id("na", 30)
        )
    }

    /// The line the setup of `name` prints.
    static func line(_ name: String, number: String = "123456789012") -> String {
        let want = want(name)
        return [
            "s1", want.project, number, want.pool, want.readerProvider, want.writerProvider,
            want.readerAccount, want.writerAccount, want.nodeAccount,
        ].joined(separator: " ")
    }

    static let regions = RegionCatalogue(asOf: "2026-12-23", defaultID: "north-one1", regions: [
        Region(id: "north-one1", place: "Northtown", country: "Norland", continent: .europe, latitude: 60, longitude: 10),
        Region(id: "north-two1", place: "Eastport", country: "Norland", continent: .europe, latitude: 61, longitude: 20, timeZones: ["Test/East"]),
        Region(id: "south-one1", place: "Invoice Bay", country: "Southland", continent: .middleEast, latitude: 20, longitude: 50, access: .invoicedBillingOnly),
        Region(id: "south-two1", place: "Reseller Bay", country: "Southland", continent: .middleEast, latitude: 21, longitude: 51, access: .invoicedBillingOnly),
    ])

    static func offer(_ name: String? = "amber-birch") -> InstallOffer {
        InstallOffer(
            catalogue: regions,
            floor: InstallFloor(
                lines: [.init(name: "cluster", monthCents: 3_700, metered: false)], totalCents: 7_742, meteredCents: 4_042,
                pricing: PricingBasis(region: "north-one1", asOf: "2026-06")
            ),
            costChoicesCents: [10_000, 20_000, 40_000], suggestedName: name, ability: .carried
        )
    }

    static func setup(_ name: String) -> SetupDocument {
        SetupDocument(
            name: name, project: "made-up-\(name)", origin: .setup, region: "north-two1", costLimitCents: 20_000,
            block: "the setup of \(name)", blockSHA256: "setup-\(name)", readerCertificate: "reader", writerCertificate: "writer",
            expect: want(name)
        )
    }

    static func block(_ name: String) -> Teardown { .block(text: "the teardown of \(name)", sha256: "teardown-\(name)") }

    static func plan(
        _ command: PlanCommand, _ name: String, digest: String = "digest-1", teardown: Teardown? = nil, stored: StoredData? = nil,
        blocks: [InstallFailure] = []
    ) -> PlanDocument {
        let facts: [PlanFact] = switch command {
        case .abandon: [.teardown(teardown ?? block(name))]
        // farcast shows its text once the release is done.
        case .release: [.teardown(teardown ?? .hashOnly(sha256: "teardown-\(name)"))] + (stored.map { [.storedData(bucket: "a-bucket", $0)] } ?? [])
        case .install: []
        }
        return PlanDocument(
            command: command, instance: name, digest: digest, project: "made-up-\(name)", region: "north-two1",
            cluster: "farcast-\(name)", facts: facts, blocks: blocks
        )
    }

    /// An install that is done, with every part up but the storage as told.
    static func result(_ name: String, storage: ResultDocument.Part.State = .up, other: [String: ResultDocument.Part.State] = [:]) -> ResultDocument {
        ResultDocument(name: name, region: "north-two1", status: .running, parts: [
            "cluster", "carrier", "fatline", "reader", "technocore", "keyholder",
        ].map { .init(name: $0, state: other[$0] ?? ($0 == "keyholder" ? storage : .up)) }, missing: [])
    }

    static func released(_ name: String) -> ReleaseDocument {
        ReleaseDocument(name: name, project: "made-up-\(name)", origin: .setup, teardown: .init(text: "the teardown of \(name)", sha256: "teardown-\(name)"))
    }

    static func failure(_ kind: InstallFailure.Kind, field: SetupLineField? = nil) -> InstallFailure {
        InstallFailure(kind: kind, message: "farcast says \(kind)", field: field)
    }

    static func pending(_ name: String, _ state: PendingState, kind: PendingKind = .install, ageDays: Int = 0) -> PendingInstall {
        PendingInstall(name: name, kind: kind, state: state, ageDays: ageDays, stale: ageDays >= 7)
    }

    static func unread(_ name: String, _ kind: SectionProblem.Kind) -> PendingInstall {
        PendingInstall(name: name, problem: SectionProblem(section: .record, kind: kind, message: "its pending.yaml"))
    }

    /// Every component of FarCast, on an instance nothing is missing from.
    static let whole = Set(SystemRole.allCases)

    /// An instance's two routes, and the roles this Mac holds keys for: both
    /// by this Mac's own certificates unless a test says otherwise.
    static func identity(
        _ reader: IdentityRoute = .certificate, _ writer: IdentityRoute = .certificate, holds roles: Set<IdentityRole> = [.reader, .writer]
    ) -> InstanceIdentity {
        InstanceIdentity(readerRoute: reader, writerRoute: writer, roles: roles, anchor: .ok)
    }

    static func instance(
        _ name: String, _ status: Instance.Status, _ components: Set<SystemRole> = [], missing: [String]? = nil,
        reader: ReaderState = .notGranted, identity: InstanceIdentity? = identity(), asked: Bool = true
    ) -> InstanceListing {
        InstanceListing(
            name: name, status: status, recordedLimitCents: 20_000,
            components: Dictionary(uniqueKeysWithValues: SystemRole.allCases.map { ($0, components.contains($0)) }), missing: missing,
            reader: reader, identity: identity, clusterAsked: asked
        )
    }

    /// The straight answer to each run.
    static func answer(_ command: InstallCommand, listing: InstallListing = InstallListing()) -> InstallReply {
        switch command {
        case .listing: .listing(listing)
        case .offer: .offer(offer())
        case .check: .checked(InstallCheck())
        case .setup(let inputs): .setup(setup(inputs.name))
        case .show(let name): .setup(setup(name))
        case .verify: .verified
        case .plan(let command, let name): .plan(plan(command, name))
        case .confirm(.install, let name, _): .installed(result(name))
        case .confirm(.abandon, let name, _): .abandoned(AbandonDocument(name: name, teardown: block(name)))
        case .confirm(.release, let name, _): .released(released(name))
        case .storage: .storage(.open)
        case .copyKeys(_, let path): .copied(path: path)
        }
    }
}

extension InstallFlow {
    /// A wizard on its first screen, whose farcast was confirmed before and has
    /// said that it can install.
    static func listing(_ instances: [InstanceListing] = [], pending: [PendingInstall] = []) -> InstallFlow {
        var flow = InstallFlow(timeZone: "Test/East", farcast: InstallReplies.farcast)
        _ = flow.handle(.startNew)
        flow.reply(.offer(InstallReplies.offer()))
        _ = flow.handle(.home)
        flow.reply(.listing(InstallListing(instances: instances, pending: pending)))
        return flow
    }

    /// The form, filled in as far as Continue needs.
    static func basics() -> InstallFlow {
        var flow = listing()
        flow.answer(flow.handle(.startNew))
        _ = flow.handle(.goAhead)
        flow.draft.cloud = .google
        flow.draft.cost = .amount(20_000)
        return flow
    }

    /// The setup of birch on screen.
    static func google() -> InstallFlow {
        var flow = listing(pending: [InstallReplies.pending("birch", .setupShown)])
        flow.answer(flow.handle(.goOn("birch")))
        return flow
    }

    /// Checking birch's line with Google.
    static func checking() -> InstallFlow {
        var flow = google()
        flow.pasted = InstallReplies.line("birch")
        _ = flow.handle(.goAhead)
        return flow
    }

    /// The cost question about birch.
    static func cost() -> InstallFlow {
        var flow = listing(pending: [InstallReplies.pending("birch", .verified)])
        flow.answer(flow.handle(.goOn("birch")))
        return flow
    }

    /// Creating birch.
    static func creating() -> InstallFlow {
        var flow = cost()
        _ = flow.handle(.confirm)
        return flow
    }

    /// Birch stopped half way: its cluster and its tunnel are up, and are
    /// recorded.
    static func halfWay(_ kind: InstallFailure.Kind = .internal) -> InstallFlow {
        var flow = creating()
        flow.go(through: .warmUp, .fatLine)
        flow.fails(kind, held: [InstallReplies.instance("birch", .running, [.boundary, .monitor])])
        return flow
    }

    /// The plan of birch's removal.
    static func abandon() -> InstallFlow {
        var flow = listing(pending: [InstallReplies.pending("birch", .setupShown)])
        flow.answer(flow.handle(.remove("birch")))
        return flow
    }

    /// Releasing birch, its name typed and the yes given.
    static func releasing() -> InstallFlow {
        var flow = listing([InstallReplies.instance("birch", .running)])
        flow.answer(flow.handle(.release("birch")))
        flow.retypedName = "birch"
        _ = flow.handle(.confirm)
        return flow
    }

    /// Brings back what the run in progress came to.
    @discardableResult
    mutating func reply(_ reply: InstallReply) -> InstallCommand? {
        guard let running else {
            Issue.record("nothing runs to answer")
            return nil
        }
        return receive(reply, to: running)
    }

    /// The run in progress fails, and farcast is asked what this Mac holds
    /// now: these, or with nil the look fails too. What went wrong and how far
    /// it came stand on the screen all the while, and still do while a
    /// release that failed is planned again.
    @discardableResult
    mutating func fails(
        _ kind: InstallFailure.Kind, held instances: [InstanceListing]? = [], pending: [PendingInstall] = [],
        sourceLocation: SourceLocation = #_sourceLocation
    ) -> InstallCommand? {
        let steps = phases, word = lastWordAt
        #expect(reply(.failed(InstallReplies.failure(kind))) == .listing, "nothing looks", sourceLocation: sourceLocation)
        #expect(failure?.kind == kind && isLooking && phases == steps && lastWordAt == word, "it is not on the screen", sourceLocation: sourceLocation)
        let next = reply(instances.map { .listing(InstallListing(instances: $0, pending: pending)) } ?? .failed(InstallReplies.failure(.notStarted)))
        let isPlanned = if case .plan(.release(deletesData: false), _)? = next { true } else { false }
        #expect(isLooking == (isPlanned && failure != nil), sourceLocation: sourceLocation)
        return next
    }

    /// The install in progress goes through farcast's steps, in order, to the
    /// first end of `last`, said of `part`.
    mutating func go(through last: ProgressPhase, _ part: ProgressEvent.Part? = nil) {
        let steps = InstallFlowTests.steps
        guard let running, let at = steps.firstIndex(where: { $0 == (last, part) }) else {
            Issue.record("nothing runs that goes through \(last)")
            return
        }
        for (phase, part) in steps[...at] {
            progress(.began(phase, part), of: running)
            progress(.ended(phase, part), of: running)
        }
    }

    /// Answers `command`, and each run its answer starts.
    mutating func answer(_ command: InstallCommand?) {
        var next = command
        while let command = next { next = receive(InstallReplies.answer(command), to: command) }
    }
}

/// farcast's lines as the tests write them. Their time is one that no test
/// looks at.
extension InstallProgress {
    static func began(_ phase: ProgressPhase, _ part: ProgressEvent.Part? = nil) -> InstallProgress { event(.began, phase, part) }
    static func ended(_ phase: ProgressPhase, _ part: ProgressEvent.Part? = nil) -> InstallProgress { event(.ended, phase, part) }
    static func waiting(_ phase: ProgressPhase, _ part: ProgressEvent.Part? = nil, attempt: Int?, retryIn: Int?) -> InstallProgress {
        event(.waiting(attempt: attempt, retryIn: retryIn, until: nil), phase, part)
    }
    static func warned(_ code: ProgressWarning.Code, _ part: ProgressEvent.Part? = nil, left: String? = nil) -> InstallProgress {
        .warning(ProgressWarning(command: "install", code: code, at: .distantPast, left: left, part: part))
    }
    private static func event(_ state: ProgressEvent.State, _ phase: ProgressPhase, _ part: ProgressEvent.Part?) -> InstallProgress {
        .event(ProgressEvent(command: "install", phase: phase, state: state, at: .distantPast, part: part))
    }

    /// Without the times in it, for a test of what was said and in what order.
    var timeless: InstallProgress {
        switch self {
        case .begun: return self
        case .event(var event):
            event.at = .distantPast
            if case .waiting(let attempt, let retryIn, _) = event.state { event.state = .waiting(attempt: attempt, retryIn: retryIn, until: nil) }
            return .event(event)
        case .warning(var warning):
            warning.at = .distantPast
            return .warning(warning)
        }
    }
}

/// The wizard against replies made by hand: the straight path, every place
/// an install can have stopped (docs/design/install-wizard-design.md §9),
/// and what must hold whatever the operator does.
@Suite("The install wizard's flow")
struct InstallFlowTests {
    typealias R = InstallReplies

    static let everyPart = Set(InstallPart.allCases)
    /// Of an install that is done, while nobody knows whether it is open.
    static let allButStorage = everyPart.subtracting([.datasphere])
    /// farcast's steps of a whole install, each begun and ended before the
    /// next: a test holds them against its own lines.
    static let steps: [(ProgressPhase, ProgressEvent.Part?)] = [
        (.planCheck, nil), (.handOff, nil), (.writerOpen, nil), (.clusterCreate, nil), (.clusterWait, nil), (.registry, nil), (.health, nil),
        (.mint, .fatLine), (.registry, .fatLine), (.push, .fatLine), (.push, .shrike), (.deploy, .fatLine), (.rolloutWait, .fatLine),
        (.loadBalancerWait, .fatLine), (.warmUp, .fatLine),
        (.deploy, .reader), (.clusterReadWait, .reader), (.readOnlyCheck, .reader), (.grant, .reader), (.probeWait, .reader),
        (.registry, .technoCore), (.push, .technoCore), (.deploy, .technoCore), (.rolloutWait, .technoCore),
        (.mint, .dataSphere), (.grant, .dataSphere), (.registry, .dataSphere), (.push, .dataSphere), (.deploy, .dataSphere),
        (.grant, .reader), (.probeWait, .reader), (.storageWait, .dataSphere), (.storageUnseal, .dataSphere),
    ]

    // MARK: - The straight path

    @Test("from picking farcast to the map, one run at a time, each asked for by the operator")
    func straightPath() {
        var flow = InstallFlow(timeZone: "Test/East", farcast: nil, candidates: [FarcastCandidate(path: R.farcast)])
        #expect(flow.handle(.look) == nil)
        #expect(flow.handle(.pickFarcast(R.farcast)) == nil)
        #expect(flow.handle(.checkFarcast) == .listing)
        flow.reply(.listing(InstallListing()))
        #expect(flow.isFarcastConfirmed && flow.screen == .start)

        #expect(flow.handle(.startNew) == .offer)
        #expect(flow.screen == .before)
        // Nobody waits there for what it costs: the form is what needs it.
        #expect(flow.canGoAhead && flow.handle(.goAhead) == nil)
        #expect(flow.screen == .basics && flow.running == .offer)
        flow.reply(.offer(R.offer()))
        #expect(flow.draft.regionID == "north-two1" && flow.draft.name == "amber-birch")
        // Neither the cloud nor the limit has a default, so the form waits
        // for both.
        flow.draft.cost = .amount(20_000)
        #expect(!flow.canGoAhead && flow.draft.cloud == nil)
        flow.draft.cloud = .google
        flow.draft.cost = .notChosen
        #expect(!flow.canGoAhead)
        flow.draft.cost = .amount(20_000)
        let inputs = InstallInputs(cloud: .google, name: "amber-birch", project: .new, region: "north-two1", costLimitCents: 20_000)
        #expect(flow.handle(.goAhead) == .check(inputs))
        flow.reply(.checked(InstallCheck(pricedElsewhere: true)))
        #expect(flow.screen == .keys && flow.name == nil)

        #expect(flow.handle(.goAhead) == .setup(inputs))
        flow.reply(.setup(R.setup("amber-birch")))
        #expect(flow.screen == .google && flow.name == "amber-birch" && !flow.canGoAhead)
        flow.pasted = R.line("amber-birch")
        #expect(flow.handle(.goAhead) == .verify(name: "amber-birch", line: R.line("amber-birch")))
        #expect(flow.screen == .checking)
        #expect(flow.reply(.verified) == .plan(.install, name: "amber-birch"))
        #expect(flow.pasted.isEmpty, "the line is not kept once it was accepted")

        #expect(flow.screen == .cost && !flow.canConfirm)
        flow.reply(.plan(R.plan(.install, "amber-birch", digest: "all of it")))
        #expect(flow.handle(.confirm) == .confirm(.install, name: "amber-birch", digest: "all of it"))
        #expect(flow.screen == .creating && flow.up.isEmpty)
        #expect(flow.reply(.installed(R.result("amber-birch"))) == nil)
        #expect(flow.screen == .ready && flow.up == Self.everyPart && flow.running == nil && flow.plan == nil)
        #expect(flow.result == R.result("amber-birch"))
    }

    @Test("an install is agreed to exactly once: from the keys to the last screen farcast is asked for one confirm, over all of it")
    func agreedToOnce() {
        var flow = InstallFlow.basics()
        flow.answer(flow.handle(.goAhead))
        #expect(flow.screen == .keys)
        var runs: [InstallCommand] = []
        // All the operator does: the main button, and the line where it goes.
        for _ in 0..<10 {
            if flow.screen == .google { flow.pasted = R.line("amber-birch") }
            var next = flow.handle(.goAhead)
            while let run = next {
                runs.append(run)
                next = flow.receive(R.answer(run), to: run)
            }
        }
        #expect(flow.screen == .ready)
        #expect(runs == [
            .setup(InstallInputs(cloud: .google, name: "amber-birch", project: .new, region: "north-two1", costLimitCents: 20_000)),
            .verify(name: "amber-birch", line: R.line("amber-birch")),
            .plan(.install, name: "amber-birch"),
            .confirm(.install, name: "amber-birch", digest: "digest-1"),
        ])
    }

    // MARK: - The parts

    /// A run of farcast's own lines, as it wrote them for its tests.
    private static func vector(_ name: String) throws -> [InstallProgress] {
        try CLIProgressTests.lines(name).map { line in
            switch CLIDocuments.progress(line) {
            case .event(let event): return .event(event)
            case .warning(let warning): return .warning(warning)
            case .unknown, .text: throw ReadFailure(kind: .internal, message: "\(name) has a line this build does not know")
            }
        }
    }

    @Test("farcast's own install, line by line: each part is up at the end of its own last step and not before, and nothing closes a step but its own end")
    func farcastsInstall() throws {
        // The places in the run where a part comes up, by that step's end.
        let brings: [(ProgressPhase, ProgressEvent.Part?, Set<InstallPart>)] = [
            (.health, nil, [.cluster]), (.rolloutWait, .fatLine, [.fatline, .shrike]), (.warmUp, .fatLine, [.address]),
            (.rolloutWait, .technoCore, [.technocore]),
            // DataSphere answers before it is opened, and is up once it is.
            (.storageUnseal, .dataSphere, [.datasphere]),
        ]
        var flow = InstallFlow.creating(), up: Set<InstallPart> = [], open: [PhaseProgress.ID] = [], ended: [(ProgressPhase, ProgressEvent.Part?)] = []
        let run = try #require(flow.running)
        for said in try Self.vector("install.txt") {
            guard case .event(let event) = said else { throw ReadFailure(kind: .internal, message: "a warning") }
            flow.progress(said, of: run)
            let id = PhaseProgress.ID(phase: event.phase, part: event.part)
            switch event.state {
            case .began: open.append(id)
            case .waiting: break
            case .ended:
                open.removeAll { $0 == id }
                ended.append((event.phase, event.part))
                up.formUnion(brings.first { $0.0 == event.phase && $0.1 == event.part }?.2 ?? [])
            }
            #expect(flow.up == up, "\(event.phase) of \(event.part.map { "\($0)" } ?? "none"), \(event.state)")
            #expect(flow.phases.filter(\.isUnderWay).map(\.id) == open && flow.current?.id == open.last)
            #expect(flow.lastWordAt == event.at)
            if case .waiting(let attempt, let retryIn, let until) = event.state {
                #expect(flow.current?.state == .waiting(attempt: attempt, retryIn: retryIn, until: until) && until != nil)
            }
        }
        #expect(open.isEmpty && flow.up == Self.everyPart && flow.screen == .creating, "farcast has not said it is done")
        #expect(ended.count == Self.steps.count && zip(ended, Self.steps).allSatisfy { $0 == $1 }, "the steps the tests go through are not farcast's")
        // Each once, though farcast comes back to two of them.
        #expect(Set(flow.phases.map(\.id)).count == flow.phases.count && flow.phases.count == Self.steps.count - 2)
        #expect(flow.reply(.installed(R.result("birch"))) == nil)
        #expect(flow.screen == .ready && flow.up == Self.everyPart)
    }

    @Test("farcast's own release, line by line: its steps are listed as they come, and it brings nothing up")
    func farcastsRelease() throws {
        var flow = InstallFlow.releasing()
        let run = try #require(flow.running)
        #expect(flow.phases.isEmpty && flow.lastWordAt == nil)
        var seen: [ProgressPhase] = []
        for said in try Self.vector("release.txt") {
            guard case .event(let event) = said else { throw ReadFailure(kind: .internal, message: "a warning") }
            flow.progress(said, of: run)
            if event.state == .began { seen.append(event.phase) }
            #expect(flow.phases.map(\.phase) == seen && flow.up.isEmpty && flow.making == nil)
        }
        #expect(seen == [.planCheck, .clusterDelete, .registryDelete, .bucketDelete, .localErase])
        #expect(flow.phases.allSatisfy { $0.state == .done })
        flow.reply(.released(R.released("birch")))
        #expect(flow.leftover == nil && flow.screen == .removed(.release(deletesData: false)))
    }

    @Test("a step of one part closes, opens and brings nothing of another, whatever order they come in")
    func partsApart() throws {
        var flow = InstallFlow.creating()
        let run = try #require(flow.running)
        for said in [InstallProgress.began(.push, .fatLine), .began(.push, .shrike), .began(.rolloutWait, .technoCore)] { flow.progress(said, of: run) }
        #expect(flow.phases.map(\.state) == [.going, .going, .going] && flow.up.isEmpty, "one that begins says that others are over")
        flow.progress(.ended(.push, .shrike), of: run)
        #expect(flow.phases.map(\.state) == [.going, .done, .going])
        // TechnoCore's rollout is not FatLine's, and no part is up by a step
        // that farcast says of none.
        flow.progress(.ended(.rolloutWait, .technoCore), of: run)
        #expect(flow.up == [.technocore])
        for said in [InstallProgress.ended(.warmUp), .ended(.rolloutWait), .ended(.storageWait, .dataSphere), .ended(.health, .reader)] { flow.progress(said, of: run) }
        #expect(flow.up == [.technocore])
        // One that farcast comes back to is under way again, and what it
        // brought stays up.
        flow.progress(.began(.rolloutWait, .technoCore), of: run)
        #expect(flow.current?.id == .init(phase: .rolloutWait, part: .technoCore) && flow.up == [.technocore])
        #expect(flow.phases.count { $0.id == .init(phase: .rolloutWait, part: .technoCore) } == 1)
    }

    @Test("what is being made is the part farcast works on, and none while it only prepares or lets this Mac read")
    func making() throws {
        var flow = InstallFlow.creating()
        let run = try #require(flow.running)
        var made: [InstallPart?] = []
        for (phase, part) in Self.steps {
            flow.progress(.began(phase, part), of: run)
            if made.last != .some(flow.making) { made.append(flow.making) }
            flow.progress(.ended(phase, part), of: run)
        }
        #expect(made == [nil, .cluster, .fatline, .shrike, .fatline, .address, nil, .technocore, .datasphere, nil, .datasphere])
        // The address is on its way as soon as farcast waits for the load
        // balancer, and not only when something answers at it.
        for (phase, part) in [(ProgressPhase.loadBalancerWait, InstallPart.address), (.rolloutWait, .fatline)] {
            flow.progress(.began(phase, .fatLine), of: run)
            #expect(flow.making == part)
            flow.progress(.ended(phase, .fatLine), of: run)
        }
        // Of an install gone on with, farcast dials the tunnel that is there
        // and says it of no part. It is the address, and brings nothing.
        var again = InstallFlow.creating()
        again.progress(.began(.warmUp), of: try #require(again.running))
        #expect(again.making == .address)
        again.progress(.ended(.warmUp), of: try #require(again.running))
        #expect(again.up.isEmpty)
    }

    @Test("whether the storage is open is the result's to say, and no warning's: every pair of the two; and one that is not is looked at", arguments: [
        (ResultDocument.Part.State.up, StorageState.open), (.starting, .starting), (.sealed, .locked),
    ])
    func storageStands(_ state: ResultDocument.Part.State, _ stands: StorageState) throws {
        for warning in [ProgressWarning.Code.rolloutUnfinished, .storageNotOpened, nil] {
            var flow = InstallFlow.creating()
            let run = try #require(flow.running)
            flow.go(through: .storageUnseal, .dataSphere)
            if let warning { flow.progress(.warned(warning, .dataSphere), of: run) }
            #expect(flow.reply(.installed(R.result("birch", storage: state))) == (stands == .open ? nil : .storage("birch")))
            #expect(flow.screen == .ready && flow.failure == nil && !flow.clusterMayExist && flow.warnings.map(\.code) == [warning].compactMap(\.self))
            #expect(flow.up == (stands == .open ? Self.everyPart : Self.allButStorage) && flow.storage == stands)
            #expect(flow.lacking.isEmpty)
            guard stands != .open else {
                #expect(flow.handle(.tryAgain) == nil, "it is made and open, and there is nothing to go on with")
                continue
            }
            // It opened since, and what was met of it on the way is over.
            flow.reply(.storage(.open))
            #expect(flow.storage == .open && flow.up == Self.everyPart && flow.warnings.isEmpty && flow.running == nil)
        }
    }

    /// Birch, whole, gone on with from the first screen.
    private static func wholeAgain() -> InstallFlow {
        var flow = InstallFlow.listing([R.instance("birch", .running, missing: [])])
        #expect(flow.running == nil, "the list looked into a cluster by itself")
        #expect(flow.handle(.goOn("birch")) == .storage("birch"))
        return flow
    }

    @Test("what a look at the storage finds is what the last screen says, and it is looked at again only when the operator asks", arguments: StorageState.allCases)
    func storageLookedAt(_ found: StorageState) {
        var flow = Self.wholeAgain()
        #expect(flow.screen == .ready && flow.storage == .unknown && flow.up == Self.allButStorage && !flow.isBusy)
        // Pressed twice, it still looks once.
        #expect(flow.handle(.tryAgain) == nil && flow.running == .storage("birch"))
        #expect(flow.reply(.storage(found)) == nil)
        #expect(flow.screen == .ready && flow.storage == found && flow.up == (found == .open ? Self.everyPart : Self.allButStorage))
        #expect(flow.note == nil && flow.failure == nil && flow.running == nil)
        #expect(flow.handle(.tryAgain) == (found == .open ? nil : .storage("birch")))
    }

    @Test("a look that fails, or cannot tell, takes back nothing that was said before, and the operator can look again")
    func storageNotSeen() {
        for (state, knew) in [(ResultDocument.Part.State.starting, StorageState.starting), (.sealed, .locked)] {
            var flow = InstallFlow.creating()
            flow.reply(.installed(R.result("birch", storage: state)))
            var failed = flow
            #expect(flow.reply(.storage(.unknown)) == nil)
            #expect(flow.storage == knew && flow.note == .storageNotSeen)
            #expect(failed.reply(.failed(R.failure(.tunnelUnreachable))) == nil)
            #expect(failed.storage == knew && failed.failure?.kind == .tunnelUnreachable && failed.note == nil && failed.screen == .ready)
            for var after in [flow, failed] {
                #expect(after.handle(.tryAgain) == .storage("birch") && after.note == nil && after.failure == nil)
                after.reply(.storage(.locked))
                #expect(after.storage == .locked && after.up == Self.allButStorage)
            }
        }
        // Of one that nothing was known of, nothing is said to be known.
        var flow = Self.wholeAgain()
        flow.reply(.failed(R.failure(.timeout)))
        #expect(flow.storage == .unknown && flow.failure?.kind == .timeout)
    }

    @Test("an instance that is there no more when its storage is looked at leads back to the start")
    func storageGone() {
        var flow = Self.wholeAgain()
        flow.fails(.notFound)
        #expect(flow.screen == .ready && flow.isGone && flow.failure?.kind == .notFound)
        #expect(flow.handle(.tryAgain) == .listing && flow.screen == .start && flow.storage == nil)
        // One that is still listed is not gone, whatever the look said.
        var held = Self.wholeAgain()
        held.fails(.notFound, held: [R.instance("birch", .running, missing: [])])
        #expect(!held.isGone && held.handle(.tryAgain) == .storage("birch"))
    }

    @Test("a cluster is looked into only for an install the operator ran or went on with: never by the first screen, whatever it lists")
    func neverUnasked() {
        // Everything that ends in the list, and the list again.
        var flow = InstallFlow.listing([R.instance("birch", .running, missing: []), R.instance("cedar", .running, R.whole, reader: .granted)])
        #expect(flow.running == nil && flow.storage == nil)
        for action in [InstallAction.look, .home, .tryAgain] {
            #expect(flow.handle(action) == .listing)
            #expect(flow.reply(.listing(InstallListing(instances: [R.instance("birch", .running, missing: [])]))) == nil, "\(action)")
        }
        // Left meanwhile, the look is let go of, and its answer moves nothing.
        var left = Self.wholeAgain()
        #expect(left.handle(.home) == .listing)
        #expect(left.receive(.storage(.locked), to: .storage("birch")) == nil && left.storage == nil && left.screen == .start)
        // One that lacks a part is not done, and is planned instead.
        var lacks = InstallFlow.creating(), result = R.result("birch", storage: .sealed)
        result.missing = ["technocore"]
        #expect(lacks.reply(.installed(result)) == nil)
        #expect(lacks.storage == .locked && lacks.handle(.tryAgain) == .plan(.install, name: "birch"))
    }

    struct Lack: Sendable, CustomTestStringConvertible {
        var word: String
        var lacks: [InstallLack]
        var testDescription: String { word }
    }

    @Test("an install whose result names a part that is not there is not finished: it says which, and goes on by another plan", arguments: [
        Lack(word: "technocore", lacks: [.part(.technocore)]),
        // Shrike has no word of its own, and stands as FatLine does.
        Lack(word: "fatline", lacks: [.part(.fatline), .part(.shrike)]),
        Lack(word: "carrier", lacks: [.part(.address)]),
        Lack(word: "keyholder", lacks: [.part(.datasphere)]),
        Lack(word: "reader", lacks: [.reader]),
        Lack(word: "concourse", lacks: [.other]),
    ])
    func lacking(_ lack: Lack) {
        var missing = R.result("birch")
        missing.missing = [lack.word]
        var results = [missing]
        // Or by the part's own state: not there, or one this build does not
        // know, which is no word that it is.
        for state in [ResultDocument.Part.State.missing, .unknown] {
            var result = R.result("birch")
            result.parts.removeAll { $0.name == lack.word }
            result.parts.append(.init(name: lack.word, state: state))
            results.append(result)
        }
        for result in results {
            var flow = InstallFlow.creating()
            flow.reply(.installed(result))
            #expect(flow.screen == .ready && flow.lacking == lack.lacks)
            #expect(flow.handle(.tryAgain) == .plan(.install, name: "birch"))
            #expect(flow.screen == .cost && flow.lacking.isEmpty)
            // farcast finds nothing left to plan after all: then it is done.
            #expect(flow.fails(.nameTaken, held: [R.instance("birch", .running, R.whole, missing: [])]) == .storage("birch"))
            #expect(flow.screen == .ready && flow.lacking.isEmpty && flow.up == Self.allButStorage && flow.failure == nil)
            flow.reply(.storage(.open))
            #expect(flow.up == Self.everyPart)
        }
    }

    @Test("a part that farcast did not see up as the install ended is not called up, and Shrike stands as FatLine does")
    func partsByTheResult() {
        for (word, gone) in [("technocore", Set([InstallPart.technocore])), ("fatline", [.fatline, .shrike]), ("carrier", [.address]), ("reader", [])] {
            var flow = InstallFlow.creating()
            flow.go(through: .storageUnseal, .dataSphere)
            flow.reply(.installed(R.result("birch", other: [word: .starting])))
            #expect(flow.screen == .ready && flow.up == Self.everyPart.subtracting(gone), "\(word)")
        }
        // A farcast that says nothing of them leaves what its steps showed.
        var silent = InstallFlow.creating()
        silent.go(through: .rolloutWait, .technoCore)
        #expect(silent.reply(.installed(ResultDocument(name: "birch", region: "north-two1", status: .running))) == .storage("birch"))
        #expect(silent.screen == .ready && silent.up == Self.allButStorage && silent.storage == .unknown)
        var opened = InstallFlow.creating()
        opened.go(through: .storageUnseal, .dataSphere)
        #expect(opened.reply(.installed(ResultDocument(name: "birch", region: "north-two1", status: .running))) == nil)
        #expect(opened.up == Self.everyPart && opened.storage == .open)
    }

    @Test("a confirm answered with the result of another instance, or of another command, is not done")
    func anotherResult() {
        let removal = AbandonDocument(name: "birch", teardown: R.block("birch"))
        for reply in [InstallReply.installed(R.result("cedar")), .abandoned(removal), .released(R.released("birch")), .verified] {
            var flow = InstallFlow.creating()
            #expect(flow.reply(reply) == .listing)
            #expect(flow.screen == .creating && flow.failure?.kind == .internal && flow.clusterMayExist && flow.result == nil)
        }
        for reply in [InstallReply.abandoned(AbandonDocument(name: "cedar", teardown: R.block("cedar"))), .released(R.released("birch")), .installed(R.result("birch"))] {
            var flow = InstallFlow.abandon()
            _ = flow.handle(.confirm)
            flow.reply(reply)
            #expect(flow.screen == .abandon && flow.failure?.kind == .internal && flow.teardown == R.block("birch"))
        }
        for reply in [InstallReply.released(R.released("cedar")), .abandoned(removal), .installed(R.result("birch"))] {
            var flow = InstallFlow.releasing()
            flow.reply(reply)
            #expect(flow.screen == .release && flow.failure?.kind == .internal && flow.released == nil)
        }
    }

    @Test("another run's steps bring nothing and say nothing, and a verification's never bring a part")
    func anotherRunsSteps() throws {
        var flow = InstallFlow.creating()
        flow.progress(.ended(.storageUnseal, .dataSphere), of: .confirm(.install, name: "birch", digest: "another"))
        flow.progress(.warned(.registryNotCreated), of: .confirm(.install, name: "birch", digest: "another"))
        #expect(flow.up.isEmpty && flow.phases.isEmpty && flow.lastWordAt == nil && flow.warnings.isEmpty)

        var checking = InstallFlow.checking()
        let run = try #require(checking.running)
        #expect(checking.phases == [.init(phase: .verifyTokens), .init(phase: .verifyReadBack)], "both are listed before they begin")
        checking.progress(.ended(.verifyTokens), of: run)
        checking.progress(.ended(.health), of: run)
        #expect(checking.phases.map(\.state) == [.done, .toDo, .done] && checking.up.isEmpty)
    }

    struct Found: Sendable, CustomTestStringConvertible {
        var testDescription: String
        var instance: InstanceListing
        var up: Set<InstallPart>

        init(_ what: String, _ instance: InstanceListing, _ up: Set<InstallPart>) {
            testDescription = what
            self.instance = instance
            self.up = up
        }
    }

    @Test("a whole instance in farcast's own listing is whole here, though the record says nothing of Shrike by itself")
    func wholeByFarcast() throws {
        let listed = try CLIDocuments.instances(try Vectors.data("instances/certificate.json")).instances
        let atlas = try #require(listed.first { $0.name == "atlas" })
        #expect(atlas.components[.boundary] == true && atlas.components[.monitor] == nil)
        #expect(InstallPart.up(atlas) == Self.everyPart)
        #expect(InstallResume(atlas) == .done)
        // Of beacon's kernel the record says that it was deployed, before
        // its apply failed.
        var beacon = try #require(listed.first { $0.name == "beacon" })
        #expect(beacon.components[.kernel] == true && beacon.reader == .granted)
        #expect(InstallPart.up(beacon) == Self.everyPart.subtracting([.technocore]))
        // Another farcast is at work on it. Once that is done: what is
        // missing is made by a writer, and this Mac is none.
        #expect(InstallResume(beacon) == .atWork)
        beacon.busy = false
        #expect(InstallResume(beacon) == .explain(.anotherRoute))
    }

    @Test("each part has farcast's word for it, FatLine's for Shrike too, and farcast lists every one of an instance that has nothing yet")
    func partWords() throws {
        #expect(InstallPart.allCases.map(\.word) == ["cluster", "carrier", "fatline", "fatline", "technocore", "keyholder"])
        let listed = try CLIDocuments.instances(try Vectors.data("instances/unreadable.json")).instances
        let lab = try #require(listed.first { $0.name == "lab" })
        #expect(try Set(#require(lab.missing)) == Set(InstallPart.allCases.map(\.word) + ["reader"]))
        // A key that Google made signs it in, and farcast plans no whole
        // FarCast for that.
        #expect(InstallPart.up(lab).isEmpty && InstallResume(lab) == .explain(.anotherRoute))
        // Nothing is up before the cluster is there, whatever is listed.
        #expect(InstallPart.up(R.instance("birch", .provisioning, missing: ["cluster"])).isEmpty)
    }

    struct Missing: CustomTestStringConvertible, Sendable {
        var words: [String]
        var up: Set<InstallPart>
        var resume: InstallResume
        var testDescription: String { words.isEmpty ? "none" : words.joined(separator: ", ") }
    }

    @Test("what farcast lists as missing decides what is up and what is left, whatever the record says was deployed", arguments: [
        Missing(words: [], up: everyPart, resume: .done),
        Missing(words: ["technocore"], up: [.cluster, .address, .fatline, .shrike, .datasphere], resume: .finishParts),
        Missing(words: ["keyholder"], up: [.cluster, .address, .fatline, .shrike, .technocore], resume: .finishParts),
        Missing(words: ["carrier", "reader", "technocore", "keyholder"], up: [.cluster, .fatline, .shrike], resume: .finishParts),
        Missing(words: ["carrier", "fatline", "reader", "technocore", "keyholder"], up: [.cluster], resume: .finishParts),
        // The reader has no tile, and is left to be done all the same. So is
        // a part of a newer farcast.
        Missing(words: ["reader"], up: everyPart, resume: .finishParts),
        Missing(words: ["concourse"], up: everyPart, resume: .finishParts),
    ])
    func partsMissing(_ missing: Missing) {
        for components in [R.whole, []] {
            for reader in [ReaderState.granted, .notGranted] {
                for status in [Instance.Status.running, .unreachable] {
                    let instance = R.instance("birch", status, components, missing: missing.words, reader: reader)
                    #expect(InstallPart.up(instance) == missing.up && InstallResume(instance) == missing.resume, "\(components) \(reader) \(status)")
                }
            }
        }
        var flow = InstallFlow.listing([R.instance("birch", .running, R.whole, missing: missing.words, reader: .granted)])
        let run = flow.handle(.goOn("birch"))
        #expect(run == (missing.resume == .done ? .storage("birch") : .plan(.install, name: "birch")))
        // Its storage is there, and whether it is open is not known yet.
        #expect(flow.up == (missing.resume == .done ? Self.allButStorage : missing.up) && flow.clusterMayExist == (missing.resume != .done))
    }

    @Test("an instance gone on with starts with the parts its listing shows, and keeps them while the rest comes up", arguments: [
        Found("no cluster known", R.instance("birch", .provisioning), []),
        Found("a cluster that failed", R.instance("birch", .error), []),
        Found("the cluster alone", R.instance("birch", .running), [.cluster]),
        Found("the cluster, not reachable at its create", R.instance("birch", .unreachable), [.cluster]),
        Found("the tunnel, and no Shrike", R.instance("birch", .running, [.boundary]), [.cluster, .address, .fatline]),
        Found("the tunnel and Shrike", R.instance("birch", .running, [.boundary, .monitor], reader: .granted), [.cluster, .address, .fatline, .shrike]),
        Found("no tunnel", R.instance("birch", .running, [.kernel, .storage]), [.cluster, .technocore, .datasphere]),
        Found("all of it, and nothing this Mac may read", R.instance("birch", .running, R.whole), InstallFlowTests.everyPart),
    ])
    func partsFound(_ found: Found) {
        var flow = InstallFlow.listing([found.instance])
        flow.answer(flow.handle(.goOn("birch")))
        #expect(flow.screen == .cost && flow.up == found.up && flow.canConfirm)
        _ = flow.handle(.confirm)
        #expect(flow.up == found.up)
        flow.go(through: .health)
        #expect(flow.up == found.up.union([.cluster]))
        flow.go(through: .storageUnseal, .dataSphere)
        #expect(flow.up == Self.everyPart)
        #expect(flow.reply(.installed(R.result("birch"))) == nil)
        #expect(flow.screen == .ready && !flow.clusterMayExist)
    }

    @Test("what is up of one install is not said of another, nor kept on the way home")
    func partsForgotten() {
        var flow = InstallFlow.halfWay()
        #expect(!flow.up.isEmpty)
        #expect(flow.handle(.home) == .listing)
        #expect(flow.up.isEmpty && !flow.clusterMayExist)
        let listing = InstallListing(instances: [R.instance("birch", .running, [.boundary]), R.instance("cedar", .running)])
        flow.reply(.listing(listing))
        var fresh = flow
        _ = fresh.handle(.startNew)
        #expect(fresh.up.isEmpty && !fresh.clusterMayExist)

        flow.answer(flow.handle(.goOn("birch")))
        #expect(flow.up == [.cluster, .address, .fatline])
        // Straight from one to another, and by way of the first screen.
        var other = flow
        #expect(other.handle(.release("cedar")) == .plan(.release(deletesData: false), name: "cedar"))
        #expect(other.name == "cedar" && other.up.isEmpty && !other.clusterMayExist)
        #expect(flow.handle(.notNow) == .listing)
        #expect(flow.up.isEmpty && !flow.clusterMayExist)
        flow.reply(.listing(listing))
        _ = flow.handle(.goOn("cedar"))
        #expect(flow.up == [.cluster])
    }

    // MARK: - Where it stopped (§9)

    struct Stop: Sendable, CustomTestStringConvertible {
        var testDescription: String
        var instance: InstanceListing?
        var pending: PendingInstall?
        var screen: InstallScreen
        var run: InstallCommand?

        init(_ what: String, _ instance: InstanceListing? = nil, _ pending: PendingInstall? = nil, to screen: InstallScreen, _ run: InstallCommand?) {
            testDescription = what
            self.instance = instance
            self.pending = pending
            self.screen = screen
            self.run = run
        }

        var flow: InstallFlow { .listing([instance].compactMap(\.self), pending: [pending].compactMap(\.self)) }
    }

    static let stops: [Stop] = [
        Stop("keys made", nil, R.pending("birch", .keysMade), to: .google, .show("birch")),
        Stop("setup shown", nil, R.pending("birch", .setupShown), to: .google, .show("birch")),
        Stop("the line came back", nil, R.pending("birch", .coordinatesReceived), to: .checking, .verify(name: "birch", line: nil)),
        Stop("verified, or Not now", nil, R.pending("birch", .verified), to: .cost, .plan(.install, name: "birch")),
        Stop("verified and stale", nil, R.pending("birch", .verified, ageDays: 9), to: .cost, .plan(.install, name: "birch")),
        Stop("no pending.yaml", nil, R.unread("birch", .pendingUnrecorded), to: .abandon, .plan(.abandon, name: "birch")),
        Stop("pending.yaml unreadable", nil, R.unread("birch", .recordUnreadable), to: .explain(.unreadable), nil),
        Stop("a device add", nil, R.pending("birch", .setupShown, kind: .deviceAdd), to: .explain(.deviceAdd), nil),
        Stop("a hand-off unfinished", R.instance("birch", .provisioning, asked: false), R.pending("birch", .verified), to: .cost, .plan(.install, name: "birch")),
        Stop("a hand-off that left no pending.yaml", R.instance("birch", .provisioning, asked: false), R.unread("birch", .pendingUnrecorded), to: .cost, .plan(.install, name: "birch")),
        // A power cut can bring back an entry whose create had begun.
        Stop("a create whose entry is back", R.instance("birch", .provisioning), R.pending("birch", .verified), to: .cost, .plan(.install, name: "birch")),
        Stop("a create whose entry is back without its pending.yaml", R.instance("birch", .provisioning), R.unread("birch", .pendingUnrecorded), to: .cost, .plan(.install, name: "birch")),
        Stop("a device add beside its instance", R.instance("birch", .running), R.pending("birch", .setupShown, kind: .deviceAdd), to: .cost, .plan(.install, name: "birch")),
        Stop("a device add beside one with nothing left", R.instance("birch", .running, missing: []), R.pending("birch", .setupShown, kind: .deviceAdd), to: .ready, .storage("birch")),
        // An entry nobody can read hides no instance that runs and bills.
        Stop("an unreadable entry beside an instance that runs", R.instance("birch", .running), R.unread("birch", .recordUnreadable), to: .cost, .plan(.install, name: "birch")),
        Stop("an unreadable entry beside one with nothing left", R.instance("birch", .running, missing: []), R.unread("birch", .recordUnreadable), to: .ready, .storage("birch")),
        Stop("an unreadable entry beside a create that failed", R.instance("birch", .error), R.unread("birch", .recordUnreadable), to: .cost, .plan(.install, name: "birch")),
        Stop("an unreadable entry beside a release begun", R.instance("birch", .deleting), R.unread("birch", .recordUnreadable), to: .release, .plan(.release(deletesData: false), name: "birch")),
        Stop("an unreadable entry beside a record it may be the setup of", R.instance("birch", .provisioning), R.unread("birch", .recordUnreadable), to: .explain(.unreadable), nil),
        Stop("a create that failed", R.instance("birch", .error), to: .cost, .plan(.install, name: "birch")),
        Stop("a create not waited for", R.instance("birch", .provisioning), to: .cost, .plan(.install, name: "birch")),
        Stop("unreachable", R.instance("birch", .unreachable), to: .cost, .plan(.install, name: "birch")),
        Stop("unreachable at its create, connected since", R.instance("birch", .unreachable, [.boundary, .monitor]), to: .cost, .plan(.install, name: "birch")),
        Stop("running, not connected", R.instance("birch", .running), to: .cost, .plan(.install, name: "birch")),
        Stop("connected, no reader", R.instance("birch", .running, [.boundary, .monitor]), to: .cost, .plan(.install, name: "birch")),
        Stop("read, no kernel", R.instance("birch", .running, [.boundary, .monitor], reader: .granted), to: .cost, .plan(.install, name: "birch")),
        Stop("watched, no storage", R.instance("birch", .running, [.boundary, .monitor, .kernel], reader: .granted), to: .cost, .plan(.install, name: "birch")),
        Stop("all but its kernel", R.instance("birch", .running, [.boundary, .monitor, .storage], reader: .granted), to: .cost, .plan(.install, name: "birch")),
        Stop("every part, no reader", R.instance("birch", .running, R.whole), to: .cost, .plan(.install, name: "birch")),
        Stop("nothing left", R.instance("birch", .running, R.whole, reader: .granted), to: .ready, .storage("birch")),
        Stop("unreachable at its create, nothing left", R.instance("birch", .unreachable, R.whole, reader: .granted), to: .ready, .storage("birch")),
        Stop("a release begun", R.instance("birch", .deleting), to: .release, .plan(.release(deletesData: false), name: "birch")),
        // What farcast plans no rest of on this Mac, since a role goes another
        // way than its own certificate or its keys are not here, wherever it
        // stopped; and nothing is refused that asks for no plan of the rest.
        Stop("a reader with an uploaded key", R.instance("birch", .running, identity: R.identity(.uploadedKey, .googleMadeKey)), to: .explain(.anotherRoute), nil),
        Stop("a writer's key that Google made, and no reader", R.instance("birch", .running, identity: R.identity(.noRoute, .googleMadeKey, holds: [.writer])), to: .explain(.anotherRoute), nil),
        Stop("a create that failed, on another route", R.instance("birch", .error, identity: R.identity(.noRoute, .googleMadeKey, holds: [.writer])), to: .explain(.anotherRoute), nil),
        Stop("a route of a newer farcast's", R.instance("birch", .provisioning, identity: R.identity(.certificate, .unknown)), to: .explain(.anotherRoute), nil),
        Stop("the reader's keys alone", R.instance("birch", .unreachable, identity: R.identity(holds: [.reader])), to: .explain(.keysElsewhere), nil),
        Stop("no keys of this Mac's", R.instance("birch", .provisioning, identity: R.identity(holds: [])), to: .explain(.keysElsewhere), nil),
        Stop("a record that names no route", R.instance("birch", .running, identity: nil), to: .explain(.unknown), nil),
        Stop("a hand-off whose keys are its entry's still", R.instance("birch", .provisioning, identity: R.identity(holds: []), asked: false), R.pending("birch", .verified), to: .cost, .plan(.install, name: "birch")),
        Stop("a hand-off on another route", R.instance("birch", .provisioning, identity: R.identity(.noRoute, .googleMadeKey, holds: []), asked: false), R.pending("birch", .verified), to: .explain(.anotherRoute), nil),
        Stop("nothing left, and no key here", R.instance("birch", .running, missing: [], identity: R.identity(holds: [])), to: .ready, .storage("birch")),
        Stop("a release begun, on another route", R.instance("birch", .deleting, identity: R.identity(.noRoute, .googleMadeKey, holds: [])), to: .release, .plan(.release(deletesData: false), name: "birch")),
    ]

    @Test("Continue opens where the install stopped, and runs that step", arguments: stops)
    func goesOn(_ stop: Stop) {
        var flow = stop.flow
        #expect(flow.handle(.goOn("birch")) == stop.run)
        #expect(flow.screen == stop.screen && flow.running == stop.run)
        // An instance's own cluster may exist, and bill, until all of it is
        // up; one that asked for none says no more than its plan does.
        let waits = stop.screen == .cost && stop.instance?.clusterAsked == true
        #expect(flow.clusterMayExist == waits && flow.note == nil)
        #expect(flow.screen != .ready || (flow.up == Self.allButStorage && flow.storage == .unknown))
    }

    @Test("Remove is there for every pending install, and only explains the two farcast refuses", arguments: stops.filter { $0.instance == nil })
    func removes(_ stop: Stop) {
        var flow = stop.flow
        let run = flow.handle(.remove("birch"))
        if case .explain = stop.screen {
            #expect(run == nil && flow.screen == stop.screen)
        } else {
            #expect(run == .plan(.abandon, name: "birch") && flow.screen == .abandon)
        }
    }

    // MARK: - The setup and the line

    @Test("a setup that was never shown leaves only its removal, with farcast's reason")
    func neverShown() {
        var flow = InstallFlow.listing(pending: [R.pending("birch", .keysMade)])
        _ = flow.handle(.goOn("birch"))
        #expect(flow.reply(.failed(R.failure(.installState))) == .plan(.abandon, name: "birch"))
        flow.reply(.plan(R.plan(.abandon, "birch", teardown: .neverShown(reason: "never shown"))))
        #expect(flow.screen == .abandon && flow.failure?.kind == .installState && flow.canConfirm)
    }

    @Test("an entry that turned out to name no install leaves only its removal, whichever run found it so")
    func unrecorded() {
        for state in [PendingState.setupShown, .coordinatesReceived] {
            var flow = InstallFlow.listing(pending: [R.pending("birch", state)])
            _ = flow.handle(.goOn("birch"))
            #expect(flow.reply(.failed(R.failure(.pendingUnrecorded))) == .plan(.abandon, name: "birch"), "\(state)")
            flow.reply(.plan(R.plan(.abandon, "birch", teardown: .idsGone(reason: "gone"))))
            #expect(flow.screen == .abandon && flow.failure?.kind == .pendingUnrecorded && flow.canConfirm, "\(state)")
        }
    }

    @Test("a refused line goes back to its box, naming the field, with the setup shown again after a resume")
    func lineRefused() {
        var flow = InstallFlow.checking()
        #expect(flow.reply(.failed(R.failure(.lineRefused, field: .pool))) == nil)
        #expect(flow.screen == .google && flow.failure?.field == .pool && flow.setup != nil)
        // The same line is not sent again; another is another.
        #expect(!flow.canGoAhead)
        flow.pasted = R.line("birch", number: "210987654321")
        #expect(flow.canGoAhead && flow.failure == nil)

        flow = .listing(pending: [R.pending("birch", .coordinatesReceived)])
        _ = flow.handle(.goOn("birch"))
        #expect(flow.reply(.failed(R.failure(.lineRefused, field: .pool))) == .show("birch"))
        flow.reply(.setup(R.setup("birch")))
        #expect(flow.screen == .google && flow.failure?.field == .pool && flow.setup?.name == "birch")
    }

    @Test("not accepted yet: another try with what farcast kept, or the line again when it kept none")
    func notAcceptedYet() {
        var flow = InstallFlow.checking()
        flow.fails(.timeout, pending: [R.pending("birch", .coordinatesReceived)])
        #expect(flow.screen == .checking)
        #expect(flow.handle(.tryAgain) == .verify(name: "birch", line: nil))
        flow.fails(.timeout, pending: [R.pending("birch", .setupShown)])
        #expect(flow.handle(.tryAgain) == .verify(name: "birch", line: R.line("birch")))
        // Where farcast could not say, its own word for it decides.
        flow.fails(.timeout, held: nil)
        #expect(flow.handle(.tryAgain) == .verify(name: "birch", line: nil))
        flow.fails(.installState, held: nil)
        #expect(flow.handle(.tryAgain) == .verify(name: "birch", line: R.line("birch")))
        #expect(flow.reply(.verified) == .plan(.install, name: "birch"))
    }

    @Test("after a check that did not end well, the way on is where the listing says the install stands, whatever went wrong", arguments: [
        InstallFailure.Kind.timeout, .answerUnread, .notStarted, .installState, .internal,
    ])
    func checkedElsewhere(_ kind: InstallFailure.Kind) {
        // It was accepted, and only the word that it was is missing; or a
        // terminal went on with it.
        for (instances, pending) in [([], [R.pending("birch", .verified)]), ([R.instance("birch", .running)], [])] as [([InstanceListing], [PendingInstall])] {
            var flow = InstallFlow.checking()
            flow.fails(kind, held: instances, pending: pending)
            #expect(flow.screen == .checking && flow.failure?.kind == kind)
            #expect(flow.handle(.tryAgain) == .plan(.install, name: "birch") && flow.screen == .cost)
        }
        // It is there no more, and only the start is left.
        var gone = InstallFlow.checking()
        gone.fails(kind)
        #expect(gone.isGone && gone.handle(.tryAgain) == .listing && gone.screen == .start)
        // farcast has no line of it, and neither does the box.
        var resumed = InstallFlow.listing(pending: [R.pending("birch", .coordinatesReceived)])
        _ = resumed.handle(.goOn("birch"))
        resumed.fails(kind, pending: [R.pending("birch", .setupShown)])
        #expect(resumed.handle(.tryAgain) == .show("birch") && resumed.screen == .google)
    }

    @Test("a setup asked for again that is there no more leads back to the start")
    func shownNoMore() {
        var flow = InstallFlow.listing(pending: [R.pending("birch", .setupShown)])
        _ = flow.handle(.goOn("birch"))
        flow.fails(.notFound)
        #expect(flow.screen == .google && flow.isGone)
        #expect(flow.handle(.tryAgain) == .listing && flow.screen == .start)
    }

    @Test("another setup held at Google is final: no try, only the setup again or its removal")
    func setupMismatch() {
        var flow = InstallFlow.checking()
        flow.fails(.setupMismatch, pending: [R.pending("birch", .coordinatesReceived)])
        #expect(flow.handle(.tryAgain) == nil)
        #expect(flow.screen == .checking && flow.failure?.kind == .setupMismatch)
        var removed = flow
        #expect(removed.handle(.remove("birch")) == .plan(.abandon, name: "birch"))
        #expect(flow.handle(.back) == nil)
        #expect(flow.screen == .google && flow.pastedLine.line != nil)
    }

    @Test("back at the setup with an empty box, the line farcast kept is checked again, and pasted again only where it kept none", arguments: InstallFailure.Kind.allCases)
    func lineKept(_ kind: InstallFailure.Kind) {
        // Only what Google answers comes after farcast saved the line.
        let isKept = [InstallFailure.Kind.credentialRefused, .forbidden, .setupMismatch, .timeout].contains(kind)
        var flow = InstallFlow.checking()
        #expect(!flow.isLineKept)
        flow.answer(flow.reply(.failed(R.failure(kind))))
        guard flow.screen == .checking || flow.screen == .google else { return #expect(kind == .pendingUnrecorded) }
        // One refused is at its box already.
        if flow.screen == .checking { _ = flow.handle(.back) }
        #expect(flow.screen == .google && !flow.isLineKept, "the line pasted is still there")
        flow.pasted = ""
        #expect(flow.isLineKept == isKept && flow.canGoAhead == isKept)
        #expect(flow.handle(.goAhead) == (isKept ? .verify(name: "birch", line: nil) : nil))
        guard isKept else { return }
        #expect(flow.reply(.verified) == .plan(.install, name: "birch"))
    }

    @Test("an install whose line came back in an earlier sitting needs it no more, and what is in the box still counts first")
    func lineKeptBefore() {
        var flow = InstallFlow.listing(pending: [R.pending("birch", .coordinatesReceived), R.pending("cedar", .setupShown)])
        let listed = flow
        #expect(flow.handle(.goOn("birch")) == .verify(name: "birch", line: nil))
        flow.reply(.failed(R.failure(.timeout)))
        #expect(!flow.isLineKept, "there is no box yet")
        flow.answer(flow.handle(.back))
        #expect(flow.screen == .google && flow.isLineKept && flow.canGoAhead)
        // Another paste is read for itself, right or wrong.
        flow.pasted = R.line("dogwood")
        #expect(!flow.isLineKept && !flow.canGoAhead)
        flow.pasted = R.line("birch")
        #expect(!flow.isLineKept && flow.handle(.goAhead) == .verify(name: "birch", line: R.line("birch")))
        // One farcast refuses is said to be, and takes nothing it had.
        flow.reply(.failed(R.failure(.lineRefused, field: .pool)))
        #expect(!flow.canGoAhead)
        flow.pasted = ""
        #expect(flow.isLineKept && flow.canGoAhead)

        // farcast has none after all: the line is asked for again.
        #expect(flow.handle(.goAhead) == .verify(name: "birch", line: nil))
        flow.reply(.failed(R.failure(.installState)))
        _ = flow.handle(.back)
        #expect(flow.screen == .google && !flow.isLineKept && !flow.canGoAhead)

        // Nor is it said of another install.
        flow = listed
        _ = flow.handle(.goOn("birch"))
        #expect(flow.reply(.failed(R.failure(.timeout))) == .listing)
        flow.reply(.listing(InstallListing(pending: [R.pending("birch", .coordinatesReceived), R.pending("cedar", .setupShown)])))
        _ = flow.handle(.home)
        flow.reply(.listing(InstallListing(pending: [R.pending("cedar", .setupShown)])))
        flow.answer(flow.handle(.goOn("cedar")))
        #expect(flow.screen == .google && !flow.isLineKept && !flow.canGoAhead)
    }

    // MARK: - The plans

    @Test("Not now makes nothing, and leaves the install for another day")
    func notNow() {
        var flow = InstallFlow.cost()
        #expect(flow.handle(.notNow) == .listing)
        #expect(flow.screen == .start && flow.plan == nil)
    }

    @Test("a plan farcast cannot carry out is shown, and is only planned again")
    func blocked() {
        var flow = InstallFlow.listing(pending: [R.pending("birch", .verified)])
        _ = flow.handle(.goOn("birch"))
        flow.reply(.plan(R.plan(.install, "birch", blocks: [R.failure(.forbidden)])))
        #expect(flow.plan != nil && !flow.canGoAhead)
        #expect(flow.handle(.confirm) == nil)
        #expect(flow.handle(.tryAgain) == .plan(.install, name: "birch"))
    }

    @Test("a plan that failed or that farcast would not carry out is followed by a look, and until one succeeds no page says that nothing bills", arguments: InstallFailure.Kind.allCases)
    func planDoubted(_ kind: InstallFailure.Kind) {
        for isBlock in [false, true] {
            var asked = InstallFlow.listing(pending: [R.pending("birch", .verified)])
            _ = asked.handle(.goOn("birch"))
            #expect(asked.nothingBills && !asked.isUnseen)
            let refusal = InstallReply.plan(R.plan(.install, "birch", blocks: [R.failure(kind)]))
            #expect(asked.reply(isBlock ? refusal : .failed(R.failure(kind))) == .listing)
            #expect(asked.isLooking && asked.isUnseen && !asked.nothingBills && !asked.isOnlyRemovable(R.failure(kind)))

            // It is as it was.
            var same = asked
            #expect(same.reply(.listing(InstallListing(pending: [R.pending("birch", .verified)]))) == nil)
            #expect(same.nothingBills && !same.isUnseen && (same.plan?.blocks.first ?? same.failure)?.kind == kind)
            #expect(same.handle(.tryAgain) == .plan(.install, name: "birch"))
            // Another farcast made its cluster meanwhile, or is removing it.
            var made = asked, going = asked
            made.reply(.listing(InstallListing(instances: [R.instance("birch", .error)])))
            #expect(!made.nothingBills && made.clusterMayExist && made.removal(of: "birch") == .release("birch"))
            going.reply(.listing(InstallListing(instances: [R.instance("birch", .deleting)])))
            #expect(!going.nothingBills && going.isOnlyRemovable(R.failure(kind)) == !going.wouldDeleteAnothers && going.removal(of: "birch") == .release("birch"))
            // Or removed it: then no plan stands there any more, and why it
            // was refused does.
            var gone = asked
            gone.reply(.listing(InstallListing()))
            #expect(gone.isGone && !gone.isOnlyRemovable(R.failure(kind)), "there is nothing to remove")
            #expect(gone.plan == nil && gone.failure?.kind == kind && !gone.nothingBills && gone.handle(.tryAgain) == .listing)

            // Nobody could look. Another try plans it, and a good plan does
            // not say what is there either.
            var unknown = asked
            #expect(unknown.reply(.failed(R.failure(.timeout))) == nil)
            #expect(unknown.isUnseen && !unknown.isLooking && !unknown.nothingBills && !unknown.isOnlyRemovable(R.failure(kind)))
            guard kind != .runInProgress || isBlock else { continue }
            #expect(unknown.handle(.tryAgain) == .plan(.install, name: "birch"))
            unknown.reply(.plan(R.plan(.install, "birch")))
            #expect(unknown.isPlanOpen && !unknown.nothingBills)
        }
    }

    /// Birch, which asked for its own cluster and has none.
    private static let unmade = R.instance("birch", .provisioning, missing: ["cluster"])

    /// Going on with birch, of which farcast has just said that the cluster
    /// is another install's: by its plan, or by the create after a yes.
    private static func anothers(byTheCreate: Bool = false) -> InstallFlow {
        var flow = InstallFlow.listing([unmade])
        _ = flow.handle(.goOn("birch"))
        guard byTheCreate else {
            flow.reply(.plan(R.plan(.install, "birch", blocks: [R.failure(.clusterForeign)])))
            flow.reply(.listing(InstallListing(instances: [unmade])))
            return flow
        }
        flow.reply(.plan(R.plan(.install, "birch")))
        _ = flow.handle(.confirm)
        flow.fails(.clusterForeign, held: [unmade])
        return flow
    }

    /// The same, back on the start with a listing since.
    private static func anothersAtTheStart() -> InstallFlow {
        var flow = anothers()
        _ = flow.handle(.home)
        flow.reply(.listing(InstallListing(instances: [unmade])))
        return flow
    }

    @Test("that a cluster is another install's is known past the page that was told so, for as long as the wizard lives", arguments: [false, true])
    func anothersStays(byTheCreate: Bool) {
        var flow = Self.anothers(byTheCreate: byTheCreate)
        #expect(flow.wouldDeleteAnothers && flow.mayBeAnothers("birch") && !flow.mayBeAnothers("cedar"))
        #expect(flow.handle(byTheCreate ? .home : .notNow) == .listing && flow.mayBeAnothers("birch"), "Not now forgets it")
        flow.reply(.listing(InstallListing(instances: [Self.unmade])))
        #expect(flow.screen == .start && flow.name == nil && !flow.wouldDeleteAnothers && flow.mayBeAnothers("birch"))
        // A new one beside it, given up again.
        flow.answer(flow.handle(.startNew))
        _ = flow.handle(.home)
        flow.reply(.listing(InstallListing(instances: [Self.unmade])))
        #expect(flow.mayBeAnothers("birch"))
        // Its own release goes by the name, whoever asks for it.
        flow.answer(flow.handle(.release("birch")))
        #expect(flow.screen == .release && flow.isPlanOpen && flow.wouldDeleteAnothers)
    }

    @Test("whichever run of an install was told that the cluster is another's, it is known of that name, and of no other")
    func anothersOfAnyRun() {
        let refused = InstallReply.failed(R.failure(.clusterForeign)), whole = R.instance("birch", .running, R.whole, missing: [])
        var plan = InstallFlow.listing([Self.unmade]), planned = InstallFlow.listing([whole]), release = InstallFlow.releasing(), storage = planned, copy = planned
        _ = plan.handle(.goOn("birch"))
        plan.reply(refused)
        _ = planned.handle(.release("birch"))
        planned.reply(.plan(R.plan(.release(deletesData: false), "birch", blocks: [R.failure(.clusterForeign)])))
        release.reply(refused)
        _ = storage.handle(.goOn("birch"))
        #expect(storage.running == .storage("birch"))
        storage.reply(refused)
        for action in [InstallAction.copyKeys(of: "birch"), .placeCopy(KeyCopyPlace(path: "/a/copy", verdict: .free)), .saveCopy] { _ = copy.handle(action) }
        #expect(copy.isCopying)
        copy.reply(refused)
        for (what, flow) in [("a plan that failed", plan), ("a release's plan", planned), ("a release", release), ("a look at the storage", storage), ("a copy", copy)] {
            #expect(flow.anothers == ["birch"], "\(what)")
        }

        // A listing is of no name, and an answer about another one is none.
        var listing = InstallFlow.listing([Self.unmade]), other = listing
        _ = listing.handle(.look)
        listing.reply(refused)
        _ = other.handle(.goOn("birch"))
        other.reply(.plan(R.plan(.install, "cedar", blocks: [R.failure(.clusterForeign)])))
        #expect(listing.anothers.isEmpty && other.anothers.isEmpty)
    }

    @Test("it is no longer said once a plan of the install can be agreed to, it is installed or released, or nothing of it is listed any more")
    func anothersIsOver() {
        var flow = Self.anothers()
        #expect(flow.handle(.tryAgain) == .plan(.install, name: "birch") && flow.wouldDeleteAnothers, "nobody has looked yet")
        flow.reply(.plan(R.plan(.install, "birch")))
        #expect(!flow.mayBeAnothers("birch") && flow.anothers.isEmpty)
        var installed = Self.anothers()
        installed.answer(installed.handle(.tryAgain))
        installed.answer(installed.handle(.confirm))
        #expect(installed.screen == .ready && installed.anothers.isEmpty)
        // A terminal finished it: farcast has nothing left to plan.
        var elsewhere = Self.anothers()
        _ = elsewhere.handle(.tryAgain)
        elsewhere.reply(.failed(R.failure(.nameTaken)))
        #expect(elsewhere.mayBeAnothers("birch"))
        elsewhere.reply(.listing(InstallListing(instances: [Self.finished])))
        #expect(elsewhere.screen == .ready && elsewhere.anothers.isEmpty)

        var gone = Self.anothersAtTheStart()
        _ = gone.handle(.look)
        gone.reply(.listing(InstallListing(instances: [R.instance("cedar", .running)])))
        #expect(gone.anothers.isEmpty)
        // One of that name made later is another one.
        _ = gone.handle(.look)
        gone.reply(.listing(InstallListing(instances: [Self.unmade])))
        #expect(!gone.mayBeAnothers("birch"))

        var released = Self.anothersAtTheStart()
        released.answer(released.handle(.release("birch")))
        released.retypedName = "birch"
        _ = released.handle(.confirm)
        #expect(released.wouldDeleteAnothers)
        released.reply(.released(R.released("birch")))
        #expect(released.screen == .removed(.release(deletesData: false)) && released.anothers.isEmpty)
    }

    @Test("a setup that farcast makes under a name is a new install's, whatever it said of the last one of that name")
    func anothersMadeAnew() {
        var flow = Self.anothersAtTheStart()
        // Its release in a terminal is still at work at the last listing.
        _ = flow.handle(.look)
        var leaving = R.instance("birch", .deleting)
        leaving.busy = true
        flow.reply(.listing(InstallListing(instances: [leaving])))
        #expect(flow.mayBeAnothers("birch"))
        // It ends while the form is filled in, and the name is free again.
        flow.answer(flow.handle(.startNew))
        flow.answer(flow.handle(.goAhead))
        (flow.draft.cloud, flow.draft.cost, flow.draft.name) = (.google, .amount(20_000), "birch")
        flow.answer(flow.handle(.goAhead))
        #expect(flow.screen == .keys && flow.mayBeAnothers("birch"), "a check makes nothing")
        flow.answer(flow.handle(.goAhead))
        #expect(flow.setup?.name == "birch" && !flow.mayBeAnothers("birch") && flow.anothers.isEmpty)
    }

    @Test("the operator's word on the teardown does not reach a plan that is said to have changed")
    func seenBeforeAnother() {
        var flow = InstallFlow.listing([], pending: [R.pending("birch", .setupShown)])
        flow.answer(flow.handle(.remove("birch")))
        flow.teardownSeen = true
        #expect(flow.teardownSeen && flow.canConfirm)
        // Another farcast went on with it, and is done.
        _ = flow.handle(.confirm)
        flow.reply(.failed(R.failure(.runInProgress)))
        flow.reply(.listing(InstallListing(pending: [R.pending("birch", .verified)])))
        flow.reply(.plan(R.plan(.abandon, "birch")))
        #expect(flow.note == .planChanged && flow.teardown == R.block("birch") && !flow.teardownSeen)
    }

    /// Birch once all of it is up, on a cluster that read back as its own.
    private static let finished = R.instance("birch", .running, R.whole, missing: [])

    @Test("an install listed whole has a cluster of its own, whoever finished it, and is this one's FarCast from then on", arguments: [false, true])
    func anothersFinishedElsewhere(hasAnEntry: Bool) {
        // One left beside a record that runs stands in nothing's way.
        let entries = hasAnEntry ? [R.pending("birch", .verified)] : []
        var flow = Self.anothersAtTheStart()
        _ = flow.handle(.look)
        #expect(flow.mayBeAnothers("birch"))
        flow.reply(.listing(InstallListing(instances: [R.instance("birch", .running, missing: ["technocore"])], pending: entries)))
        #expect(flow.mayBeAnothers("birch"), "a part is missing")
        _ = flow.handle(.look)
        flow.reply(.listing(InstallListing(instances: [Self.finished], pending: entries)))
        #expect(flow.anothers.isEmpty && !flow.mayBeAnothers("birch"))
        // Its own release, begun in a terminal, is of its own cluster.
        _ = flow.handle(.look)
        flow.reply(.listing(InstallListing(instances: [R.instance("birch", .deleting)])))
        #expect(!flow.mayBeAnothers("birch"))
    }

    @Test("one found whole by the look after farcast said so is done, and no page of it says that its cluster is lost", arguments: [false, true])
    func anothersFoundWhole(isBlock: Bool) {
        var flow = Self.anothers()
        _ = flow.handle(.tryAgain)
        flow.reply(isBlock ? .plan(R.plan(.install, "birch", blocks: [R.failure(.clusterForeign)])) : .failed(R.failure(.clusterForeign)))
        #expect(flow.reply(.listing(InstallListing(instances: [Self.finished]))) == .storage("birch"))
        #expect(flow.screen == .ready && flow.failure == nil && flow.plan == nil && flow.anothers.isEmpty)
    }

    @Test("a release over a listing that says no cluster was asked for is of another install's as soon as its plan deletes one")
    func anothersAskedMeanwhile() {
        let handOff = R.instance("birch", .provisioning, missing: ["cluster"], asked: false), command = PlanCommand.release(deletesData: false)
        func planned(_ facts: [PlanFact], isTold: Bool = true) -> InstallFlow {
            var flow = InstallFlow.listing([handOff])
            _ = flow.handle(.goOn("birch"))
            flow.reply(.plan(R.plan(.install, "birch", blocks: isTold ? [R.failure(.clusterForeign)] : [R.failure(.forbidden)])))
            flow.reply(.listing(InstallListing(instances: [handOff])))
            _ = flow.handle(.release("birch"))
            #expect(!flow.wouldDeleteAnothers)
            var plan = R.plan(command, "birch")
            plan.facts = facts
            flow.reply(.plan(plan))
            #expect(flow.isPlanOpen)
            return flow
        }
        let deletes = PlanFact.cloud(service: "container", action: "delete_cluster", target: "farcast-birch")
        #expect(planned([deletes]).wouldDeleteAnothers)
        #expect(!planned([]).wouldDeleteAnothers && !planned([deletes], isTold: false).wouldDeleteAnothers)
    }

    @Test("once farcast has deleted that cluster what is left is this install's own, and nothing short of its word says so")
    func anothersDeleted() {
        for (events, isOver) in [([InstallProgress](), false), ([.began(.clusterDelete)], false), ([.began(.clusterDelete), .ended(.clusterDelete)], true)] {
            var flow = Self.anothersAtTheStart()
            flow.answer(flow.handle(.release("birch")))
            flow.retypedName = "birch"
            let confirm = flow.handle(.confirm)
            for event in events { if let confirm { flow.progress(event, of: confirm) } }
            flow.fails(.forbidden, held: [R.instance("birch", .deleting)])
            #expect(flow.mayBeAnothers("birch") != isOver && flow.anothers.isEmpty == isOver, "\(events)")
        }
    }

    @Test("a failure of another kind, a look, a release's plan, a copy of the keys or another farcast takes nothing of it back")
    func anothersIsNotOver() {
        for kind in InstallFailure.Kind.allCases where kind != .clusterForeign {
            var failed = Self.anothers(), asked = failed
            _ = failed.handle(.tryAgain)
            failed.fails(kind, held: [Self.unmade])
            #expect(failed.wouldDeleteAnothers && !failed.isOnlyRemovable(R.failure(kind)), "\(kind)")
            // Nor a plan that something stood in the way of: farcast says of
            // a cluster that failed that it cannot tell whose it is.
            _ = asked.handle(.tryAgain)
            asked.reply(.plan(R.plan(.install, "birch", blocks: [R.failure(kind)])))
            asked.reply(.listing(InstallListing(instances: [Self.unmade])))
            #expect(asked.wouldDeleteAnothers && !asked.isOnlyRemovable(R.failure(kind)), "\(kind), as a block")
        }

        var release = Self.anothersAtTheStart()
        _ = release.handle(.release("birch"))
        #expect(release.wouldDeleteAnothers, "nobody has looked yet")
        release.reply(.plan(R.plan(.release(deletesData: false), "birch")))
        #expect(release.wouldDeleteAnothers)
        release.retypedName = "birch"
        _ = release.handle(.confirm)
        #expect(release.listing == nil && release.wouldDeleteAnothers)
        release.fails(.timeout, held: [R.instance("birch", .deleting)])
        release.reply(.plan(R.plan(.release(deletesData: false), "birch")))
        #expect(release.wouldDeleteAnothers)

        // Its keys can be copied, and a part of it is missing.
        let part = R.instance("birch", .running, [.storage], missing: ["technocore"])
        var copy = InstallFlow.listing([part])
        _ = copy.handle(.goOn("birch"))
        copy.reply(.failed(R.failure(.clusterForeign)))
        copy.reply(.listing(InstallListing(instances: [part])))
        _ = copy.handle(.home)
        copy.reply(.listing(InstallListing(instances: [part])))
        for action in [InstallAction.copyKeys(of: "birch"), .placeCopy(KeyCopyPlace(path: "/a/copy", verdict: .free))] { _ = copy.handle(action) }
        copy.answer(copy.handle(.saveCopy))
        #expect(copy.mayBeAnothers("birch"))
    }

    @Test("another farcast picked in the place of the one that said it knows no more of it, so it stays")
    func anothersOverAnotherFarcast() {
        // Only in a sitting whose farcast cannot install is another picked.
        var flow = InstallFlow(timeZone: "Test/East", farcast: R.farcast)
        _ = flow.handle(.look)
        flow.reply(.listing(InstallListing(instances: [Self.unmade])))
        _ = flow.handle(.goOn("birch"))
        flow.reply(.failed(R.failure(.clusterForeign)))
        flow.reply(.listing(InstallListing(instances: [Self.unmade])))
        _ = flow.handle(.home)
        flow.reply(.listing(InstallListing(instances: [Self.unmade])))
        _ = flow.handle(.startNew)
        var bare = R.offer()
        bare.ability = .noSource
        flow.reply(.offer(bare))
        let other = FarcastCandidate(path: "/usr/local/bin/farcast")
        _ = flow.handle(.lookAgain([other]))
        _ = flow.handle(.pickFarcast(other.path))
        #expect(flow.farcast == other.path && flow.listing == nil && flow.mayBeAnothers("birch"), "nobody knows what is here, so a removal may delete it")
        #expect(flow.handle(.checkFarcast) == .listing)
        flow.reply(.listing(InstallListing(instances: [Self.unmade])))
        #expect(flow.isFarcastConfirmed && flow.mayBeAnothers("birch"))
    }

    @Test("an install that never asked for its own cluster is removed without deleting any, so nothing is to be warned of")
    func anothersNeverAsked() {
        let handOff = R.instance("birch", .provisioning, missing: ["cluster"], asked: false), pending = R.pending("birch", .verified)
        for (instances, entries) in [([], [pending]), ([handOff], [pending]), ([handOff], [])] {
            var flow = InstallFlow.listing(instances, pending: entries)
            _ = flow.handle(.goOn("birch"))
            flow.reply(.plan(R.plan(.install, "birch", blocks: [R.failure(.clusterForeign)])))
            #expect(flow.wouldDeleteAnothers, "nobody has looked, so it may have asked by now")
            flow.reply(.listing(InstallListing(instances: instances, pending: entries)))
            #expect(!flow.wouldDeleteAnothers && flow.isOnlyRemovable(R.failure(.clusterForeign)))
            _ = flow.handle(.home)
            flow.reply(.listing(InstallListing(instances: instances, pending: entries)))
            #expect(!flow.mayBeAnothers("birch"))
            // Another farcast went on with it, and its yes asked for one.
            _ = flow.handle(.look)
            flow.reply(.listing(InstallListing(instances: [Self.unmade])))
            #expect(flow.mayBeAnothers("birch"))
        }
    }

    @Test("a removal whose plan failed or was blocked goes on as what the look finds there, with farcast's reason over it", arguments: [false, true])
    func removalDoubted(_ isBlock: Bool) {
        func refused(_ command: PlanCommand) -> InstallReply {
            isBlock ? .plan(R.plan(command, "birch", blocks: [R.failure(.internal)])) : .failed(R.failure(.internal))
        }
        // It is no more than a pending install.
        var release = InstallFlow.listing([R.instance("birch", .running)])
        _ = release.handle(.release("birch"))
        #expect(release.reply(refused(.release(deletesData: false))) == .listing)
        #expect(release.reply(.listing(InstallListing(pending: [R.pending("birch", .verified)]))) == .plan(.abandon, name: "birch"))
        #expect(release.screen == .abandon && release.failure?.kind == .internal)
        // It is an instance by now, and nothing is planned for that here.
        var abandon = InstallFlow.listing(pending: [R.pending("birch", .verified)])
        _ = abandon.handle(.remove("birch"))
        #expect(abandon.reply(refused(.abandon)) == .listing)
        #expect(abandon.reply(.listing(InstallListing(instances: [R.instance("birch", .running)]))) == nil)
        #expect(abandon.screen == .abandon && abandon.plan == nil && abandon.failure?.kind == .internal)
    }

    @Test("a plan that changed is planned and shown again once FarCast has looked what is there, and only the new one can be agreed to")
    func planChanged() {
        var flow = InstallFlow.creating()
        #expect(flow.fails(.planChanged, pending: [R.pending("birch", .verified)]) == .plan(.install, name: "birch"))
        #expect(flow.screen == .cost && flow.plan == nil && !flow.canConfirm && flow.failure == nil && flow.note == .planChanged)
        // The first look at the new plan fails, and what was said stays said.
        flow.reply(.failed(R.failure(.timeout)))
        _ = flow.handle(.tryAgain)
        flow.reply(.plan(R.plan(.install, "birch", digest: "digest-2")))
        #expect(flow.note == .planChanged)
        #expect(flow.handle(.confirm) == .confirm(.install, name: "birch", digest: "digest-2"))
        #expect(flow.note == nil)
    }

    @Test("after a yes to a plan that had changed, whether a cluster may bill is never what was known before that yes")
    func billsAfterAChange() {
        let entry = R.pending("birch", .verified)
        /// The yes was refused, this is held here since, and the next plan
        /// cannot be made.
        func unplanned(_ held: [InstanceListing]?, _ pending: [PendingInstall] = []) -> InstallFlow {
            var flow = InstallFlow.creating()
            #expect(!flow.clusterMayExist)
            #expect(flow.reply(.failed(R.failure(.planChanged))) == .listing)
            #expect(flow.clusterMayExist && flow.screen == .cost && flow.isLooking && flow.plan == nil, "it is not known yet")
            flow.reply(held.map { .listing(InstallListing(instances: $0, pending: pending)) } ?? .failed(R.failure(.timeout)))
            if flow.running != nil { flow.reply(.failed(R.failure(.clusterUnreachable))) }
            return flow
        }
        // Another farcast on this Mac made it meanwhile, whole or in part.
        for instance in [R.instance("birch", .provisioning), R.instance("birch", .running, [.boundary])] {
            let made = unplanned([instance])
            #expect(made.clusterMayExist && made.failure?.kind == .clusterUnreachable && made.screen == .cost, "\(instance.status)")
        }
        #expect(unplanned([R.instance("birch", .running, [.boundary, .monitor])]).up == [.cluster, .address, .fatline, .shrike])
        // Nothing here says that a cluster was asked for.
        let still = unplanned([], [entry])
        #expect(!still.clusterMayExist && still.failure?.kind == .clusterUnreachable)
        // Nobody could say, and another try plans it.
        var unknown = unplanned(nil)
        #expect(unknown.clusterMayExist && unknown.failure?.kind == .planChanged && unknown.standing == nil)
        #expect(unknown.handle(.tryAgain) == .plan(.install, name: "birch"))
        // And one that is gone is not planned.
        var gone = unplanned([])
        #expect(gone.isGone && gone.clusterMayExist && gone.failure?.kind == .planChanged && gone.handle(.tryAgain) == .listing)
    }

    @Test("a plan of another instance or another command is no plan", arguments: [R.plan(.install, "cedar"), R.plan(.release(deletesData: false), "birch")])
    func anotherPlan(_ plan: PlanDocument) {
        var flow = InstallFlow.listing(pending: [R.pending("birch", .verified)])
        _ = flow.handle(.goOn("birch"))
        flow.reply(.plan(plan))
        #expect(flow.plan == nil && flow.failure?.kind == .internal)
        #expect(flow.handle(.confirm) == nil)
        #expect(flow.handle(.tryAgain) == .plan(.install, name: "birch"))
    }

    @Test("another install's setup is not taken for this one's")
    func anotherSetup() {
        var flow = InstallFlow.listing(pending: [R.pending("birch", .setupShown)])
        _ = flow.handle(.goOn("birch"))
        flow.reply(.setup(R.setup("cedar")))
        #expect(flow.name == "birch" && flow.setup == nil && flow.failure?.kind == .internal)
    }

    /// What the listing can hold of birch after its install failed.
    struct Left: Sendable, CustomTestStringConvertible {
        var testDescription: String
        var instance: InstanceListing?
        var pending: PendingInstall?
        var mayBill: Bool
        var up: Set<InstallPart> = []
        /// What Remove it asks farcast to plan.
        var removal: InstallCommand

        static let all: [Left] = [
            Left(testDescription: "a pending install alone", pending: R.pending("birch", .verified), mayBill: false, removal: .plan(.abandon, name: "birch")),
            Left(testDescription: "a hand-off that stopped", instance: R.instance("birch", .provisioning, asked: false), pending: R.pending("birch", .verified), mayBill: false, removal: release),
            Left(
                testDescription: "a hand-off that left no pending.yaml", instance: R.instance("birch", .provisioning, asked: false), pending: R.unread("birch", .pendingUnrecorded),
                mayBill: false, removal: release
            ),
            Left(testDescription: "a hand-off whose release began", instance: R.instance("birch", .deleting, asked: false), pending: R.pending("birch", .verified), mayBill: false, removal: release),
            Left(testDescription: "a create whose entry is back", instance: R.instance("birch", .provisioning), pending: R.pending("birch", .verified), mayBill: true, removal: release),
            Left(testDescription: "a release begun beside an entry nobody can read", instance: R.instance("birch", .deleting), pending: R.unread("birch", .recordUnreadable), mayBill: true, removal: release),
            Left(testDescription: "an instance being made", instance: R.instance("birch", .provisioning), mayBill: true, removal: release),
            Left(testDescription: "a cluster that failed", instance: R.instance("birch", .error), mayBill: true, removal: release),
            Left(testDescription: "a cluster that did not answer", instance: R.instance("birch", .unreachable), mayBill: true, up: [.cluster], removal: release),
            Left(
                testDescription: "the cluster and the tunnel", instance: R.instance("birch", .running, missing: ["reader", "technocore", "keyholder"]),
                mayBill: true, up: [.cluster, .address, .fatline, .shrike], removal: release
            ),
            Left(testDescription: "every part", instance: R.instance("birch", .running, missing: []), mayBill: true, up: InstallFlowTests.everyPart, removal: release),
        ]
        static let release = InstallCommand.plan(.release(deletesData: false), name: "birch")
    }

    @Test("after an install that failed, whether a cluster may bill, what is up and how it is removed are the listing's to say, never its steps'", arguments: Left.all)
    func whatIsLeft(_ left: Left) {
        // One refused beside another farcast is planned anew by itself
        // (`InstallAtWorkTests`), and one found whole has its own cluster
        // (`anothersFoundWhole`).
        for kind in InstallFailure.Kind.allCases where ![.nameTaken, .runInProgress].contains(kind) && (kind != .clusterForeign || left.up != Self.everyPart) {
            // One that got nowhere, and one whose steps all but ended. A plan
            // that changed is planned anew where the first is so, and ends an
            // install in the middle too.
            for last in [nil, (ProgressPhase.rolloutWait, ProgressEvent.Part.technoCore)] where last != nil || kind != .planChanged {
                var flow = InstallFlow.creating()
                if let last { flow.go(through: last.0, last.1) }
                #expect(flow.reply(.failed(R.failure(kind))) == .listing)
                #expect(flow.screen == .creating && flow.clusterMayExist, "nothing is taken back before farcast says so")
                #expect(flow.reply(.listing(InstallListing(instances: [left.instance].compactMap(\.self), pending: [left.pending].compactMap(\.self)))) == nil)
                #expect(flow.screen == .creating && flow.failure?.kind == kind)
                #expect(flow.clusterMayExist == left.mayBill && flow.up == left.up, "\(kind)")
                // Its screen cannot be backed out of, and must not lose what
                // it says.
                #expect(flow.handle(.back) == nil && flow.handle(.confirm) == nil)
                var removed = flow
                #expect(removed.handle(left.instance == nil ? .remove("birch") : .release("birch")) == left.removal)
                #expect(flow.handle(.tryAgain) == .plan(.install, name: "birch"))
                #expect(flow.screen == .cost && flow.clusterMayExist == left.mayBill && flow.up == left.up)
            }
        }
    }

    @Test("a plan that changed did nothing only where no step after the plan's own began: any other end stays on the page, with farcast's words, what is up, and a next plan of the rest")
    func planChangedHalfWay() {
        let entry = R.pending("birch", .verified), made = R.instance("birch", .provisioning)
        // The plan is made again, and says no.
        var refused = InstallFlow.creating()
        refused.progress(.began(.planCheck), of: .confirm(.install, name: "birch", digest: "digest-1"))
        #expect(refused.fails(.planChanged, pending: [entry]) == .plan(.install, name: "birch") && refused.note == .planChanged)
        // One step more was begun, or the cluster came up.
        for up in [Set<InstallPart>(), [.cluster]] {
            var flow = InstallFlow.creating()
            flow.go(through: up.isEmpty ? .planCheck : .health)
            if up.isEmpty { flow.progress(.began(.clusterCreate), of: .confirm(.install, name: "birch", digest: "digest-1")) }
            #expect(flow.reply(.failed(R.failure(.planChanged))) == .listing)
            #expect(flow.screen == .creating && flow.up == up && flow.clusterMayExist && flow.failure?.kind == .planChanged)
            var blind = flow
            #expect(flow.reply(.listing(InstallListing(instances: [made]))) == nil, "it is not planned by itself")
            #expect(flow.screen == .creating && flow.failure == R.failure(.planChanged) && flow.note == nil && flow.clusterMayExist && !flow.nothingBills)
            #expect(flow.handle(.tryAgain) == .plan(.install, name: "birch") && flow.screen == .cost)
            // Nor where nobody could look since.
            blind.reply(.failed(R.failure(.timeout)))
            #expect(blind.screen == .creating && blind.up == up && blind.clusterMayExist && !blind.nothingBills && blind.note == nil)
        }
    }

    @Test("an install that failed and is held here no more leads back to the start, and is not said to bill nothing")
    func nothingLeft() {
        var flow = InstallFlow.creating()
        flow.go(through: .health)
        flow.fails(.internal)
        #expect(flow.screen == .creating && flow.isGone && flow.clusterMayExist)
        #expect(flow.handle(.tryAgain) == .listing && flow.screen == .start && !flow.isGone)
    }

    @Test("where farcast cannot say what is left either, the first failure stays on the screen and the cluster may be there")
    func leftUnknown() {
        var flow = InstallFlow.creating()
        flow.go(through: .health)
        flow.fails(.timeout, held: nil)
        #expect(flow.screen == .creating && flow.failure?.kind == .timeout && flow.standing == nil)
        #expect(flow.clusterMayExist && flow.up == [.cluster])
        #expect(flow.handle(.tryAgain) == .plan(.install, name: "birch"))
    }

    @Test("an install that farcast finds nothing missing from is done, whichever run it says so of, and one it does not is not")
    func nothingMissing() {
        let whole = R.instance("birch", .running, missing: []), half = R.instance("birch", .running, missing: ["technocore"])
        for isConfirmed in [false, true] {
            var flow = isConfirmed ? InstallFlow.creating() : .listing(pending: [R.pending("birch", .verified)])
            if !isConfirmed { _ = flow.handle(.goOn("birch")) }
            var other = flow
            #expect(flow.fails(.nameTaken, held: [whole]) == .storage("birch"))
            #expect(flow.screen == .ready && flow.failure == nil && flow.up == Self.allButStorage && !flow.clusterMayExist && flow.plan == nil)
            other.fails(.nameTaken, held: [half])
            #expect(other.screen == (isConfirmed ? .creating : .cost) && other.failure?.kind == .nameTaken)
            #expect(other.clusterMayExist && other.up == Self.everyPart.subtracting([.technocore]))
        }
        // A failure is not made good by a listing alone: the operator looks
        // again, and farcast's own answer to the plan ends it.
        var unread = InstallFlow.creating()
        unread.fails(.answerUnread, held: [whole])
        #expect(unread.screen == .creating && unread.failure?.kind == .answerUnread)
        _ = unread.handle(.tryAgain)
        unread.fails(.nameTaken, held: [whole])
        #expect(unread.screen == .ready)
    }

    @Test("what this Mac holds under a name is told apart as farcast does, and one that asked for no cluster by farcast's word alone")
    func standings() {
        func standing(_ instance: InstanceListing? = nil, _ pending: PendingInstall? = nil) -> InstallStanding {
            InstallStanding("birch", in: InstallListing(instances: [instance, R.instance("cedar", .running)].compactMap(\.self), pending: [pending].compactMap(\.self)))
        }
        #expect(standing().isGone && !standing().clusterMayExist && !standing().isHandOff && !standing().isWhole)
        // Neither the status nor what stands beside the record tells one from
        // the other: an ordinary release says `deleting` too, and an entry can
        // be damaged, or be back after a power cut.
        let entries = [nil, R.pending("birch", .verified), R.unread("birch", .pendingUnrecorded), R.unread("birch", .recordUnreadable), R.pending("birch", .setupShown, kind: .deviceAdd)]
        for status in [Instance.Status.provisioning, .deleting] {
            for entry in entries {
                let none = standing(R.instance("birch", status, asked: false), entry), made = standing(R.instance("birch", status), entry)
                #expect(none.isHandOff && !none.clusterMayExist && !none.isGone, "\(status)")
                #expect(!made.isHandOff && made.clusterMayExist && made.isBeingReleased == (status == .deleting), "\(status)")
            }
        }
        let whole = R.instance("birch", .running, missing: [])
        #expect(standing(whole).isWhole && standing(whole, R.pending("birch", .setupShown, kind: .deviceAdd)).isWhole)
        #expect(!standing(whole, R.pending("birch", .verified)).isWhole, "an install stands beside it, and was not finished")
        #expect(!standing(R.instance("birch", .running, missing: ["reader"])).isWhole && !standing(R.instance("birch", .deleting, missing: [])).isWhole)
    }

    @Test("a release is offered only where farcast takes one: by the record, the entry beside it, and the key this Mac deletes with")
    func releasable() {
        let ran: [Instance.Status] = [.running, .unreachable, .error]
        func takes(_ status: Instance.Status, _ entry: PendingInstall? = nil, _ identity: InstanceIdentity? = R.identity(), asked: Bool = true) -> Bool {
            InstallStanding(entry: entry, record: R.instance("birch", status, identity: identity, asked: asked)).canBeReleased
        }
        #expect(!InstallStanding().canBeReleased && !InstallStanding(entry: R.pending("birch", .verified)).canBeReleased)
        for status in ran + [.provisioning, .deleting] {
            #expect(takes(status) && takes(status, R.pending("birch", .setupShown, kind: .deviceAdd)), "\(status)")
            // Without the writer's key only what deletes nothing goes on.
            for identity in [R.identity(holds: [.reader]), R.identity(.uploadedKey, .googleMadeKey, holds: [.reader]), R.identity(.certificate, .publicKey)] {
                #expect(takes(status, nil, identity) == (status == .deleting), "\(status)")
            }
            #expect(takes(status, nil, R.identity(.noRoute, .googleMadeKey, holds: [.writer])) && takes(status, nil, nil))
        }
        #expect(!takes(.unknown))
        // An entry that cannot be read hides nothing but a hand-off.
        for status in ran + [.deleting] { #expect(takes(status, R.unread("birch", .recordUnreadable)), "\(status)") }
        #expect(!takes(.provisioning, R.unread("birch", .recordUnreadable)))
        // farcast finishes a hand-off that stopped, whose keys may still be
        // the entry's, and releases it.
        for entry in [R.pending("birch", .verified), R.unread("birch", .pendingUnrecorded)] {
            #expect(takes(.provisioning, entry, R.identity(holds: []), asked: false), "\(entry)")
            // Where a cluster was asked for, the entry is one that is back, and
            // holds no key any more: farcast signs in with the instance's own.
            for status in ran + [.provisioning] {
                #expect(takes(status, entry) && !takes(status, entry, R.identity(holds: [.reader])), "\(entry) beside \(status)")
            }
        }
        // Neither a run of farcast nor a power cut leaves any other install
        // beside a record.
        for state in PendingState.allCases where state != .verified {
            for status in ran + [.provisioning, .deleting] { #expect(!takes(status, R.pending("birch", state)), "\(state) beside \(status)") }
        }
        #expect(!takes(.running, R.pending("birch", .verified, kind: .unknown)))
        var torn = R.instance("birch", .running)
        torn.problem = SectionProblem(section: .record, kind: .recordUnreadable, message: "it cannot be read")
        #expect(!InstallStanding(record: torn).canBeReleased)
    }

    @Test("an install that stops half way keeps what is up, and goes on only from a new plan", arguments: [
        InstallFailure.Kind.clusterUnreachable, .timeout, .forbidden, .internal,
    ])
    func stoppedHalfWay(_ kind: InstallFailure.Kind) {
        let up: Set<InstallPart> = [.cluster, .address, .fatline, .shrike]
        var flow = InstallFlow.halfWay(kind)
        #expect(flow.screen == .creating && flow.failure?.kind == kind && flow.clusterMayExist && flow.up == up)
        // Its digest was agreed to once, and nothing agrees to it again.
        for action in [InstallAction.confirm, .goAhead] { #expect(flow.handle(action) == nil) }
        #expect(flow.handle(.tryAgain) == .plan(.install, name: "birch"))
        #expect(flow.screen == .cost && flow.up == up && flow.plan == nil && flow.handle(.confirm) == nil)
        flow.reply(.plan(R.plan(.install, "birch", digest: "the rest")))
        #expect(flow.handle(.confirm) == .confirm(.install, name: "birch", digest: "the rest"))
        #expect(flow.up == up && flow.clusterMayExist)

        // Nothing was done by a plan that changed, nor undone.
        var changed = flow
        #expect(changed.fails(.planChanged, held: [R.instance("birch", .running, [.boundary, .monitor])]) == .plan(.install, name: "birch"))
        #expect(changed.screen == .cost && changed.up == up && changed.clusterMayExist)

        #expect(flow.reply(.installed(R.result("birch"))) == nil)
        #expect(flow.screen == .ready && flow.up == Self.everyPart && !flow.clusterMayExist)
    }

    @Test("a cluster made that does not answer is a stop like any other")
    func clusterUnreachable() throws {
        var flow = InstallFlow.creating()
        flow.go(through: .registry)
        flow.progress(.began(.health), of: try #require(flow.running))
        #expect(flow.up.isEmpty)
        flow.fails(.clusterUnreachable, held: [R.instance("birch", .unreachable)])
        #expect(flow.screen == .creating && flow.failure?.kind == .clusterUnreachable && flow.note == nil)
        // Its record says that the cluster is there: it is what bills.
        #expect(flow.up == [.cluster] && flow.clusterMayExist)
        #expect(flow.handle(.tryAgain) == .plan(.install, name: "birch"))
        #expect(flow.screen == .cost && flow.clusterMayExist)
    }

    @Test("what an install went on past is said until the next yes, or until the operator leaves it")
    func warnings() throws {
        var flow = InstallFlow.creating()
        let run = try #require(flow.running)
        for _ in 0..<2 { flow.progress(.warning(ProgressWarning(command: "install", code: .registryNotCreated, at: .now)), of: run) }
        #expect(flow.warnings.map(\.code) == [.registryNotCreated], "said once")
        // What this build has no words for stops nothing and is not kept.
        for code in [ProgressWarning.Code.unknown("later"), .other] { flow.progress(.warned(code), of: run) }
        #expect(flow.warnings.count == 1)
        var stopped = flow
        stopped.fails(.timeout, held: [R.instance("birch", .running)])
        stopped.answer(stopped.handle(.tryAgain))
        #expect(stopped.screen == .cost && stopped.warnings.map(\.code) == [.registryNotCreated])
        _ = stopped.handle(.confirm)
        #expect(stopped.warnings.isEmpty)

        flow.reply(.installed(R.result("birch")))
        #expect(flow.screen == .ready && flow.warnings.map(\.code) == [.registryNotCreated] && flow.up == Self.everyPart)
        _ = flow.handle(.home)
        #expect(flow.warnings.isEmpty && flow.result == nil)
    }

    // MARK: - Removing

    @Test("the setup is known to have run once its line came back, now or in an earlier sitting")
    func didSetupRun() {
        var flow = InstallFlow.google()
        #expect(!flow.didSetupRun)
        flow.pasted = R.line("birch")
        _ = flow.handle(.goAhead)
        // Only a finished setup prints the line, whatever farcast kept of it.
        flow.fails(.timeout, pending: [R.pending("birch", .setupShown)])
        _ = flow.handle(.remove("birch"))
        #expect(flow.didSetupRun && flow.screen == .abandon)
        for (state, ran) in [(PendingState.keysMade, false), (.setupShown, false), (.coordinatesReceived, true), (.verified, true), (.unknown, false)] {
            let listed = InstallFlow.listing(pending: [R.pending("birch", state), R.pending("cedar", .setupShown)])
            for action in [InstallAction.remove("birch"), .goOn("birch")] {
                var flow = listed
                _ = flow.handle(action)
                #expect(flow.didSetupRun == ran, "\(action) at \(state)")
            }
            var other = listed
            _ = other.handle(.remove("cedar"))
            #expect(!other.didSetupRun)
        }
    }

    @Test("a removal farcast refuses because the install is an instance now offers no teardown, which would delete that instance's accounts")
    func removalRaced() {
        for kind in [InstallFailure.Kind.installState, .nameTaken] {
            var refused = InstallFlow.abandon()
            _ = refused.handle(.confirm)
            // Not even while farcast looks, or where it cannot.
            #expect(refused.reply(.failed(R.failure(kind))) == .listing)
            #expect(refused.screen == .abandon && refused.failure?.kind == kind && refused.teardown == nil)
            refused.reply(.failed(R.failure(.timeout)))
            #expect(refused.failure?.kind == kind && refused.teardown == nil)
        }
        // Whatever it said, where its record is listed: a plan that changed
        // is not made again then.
        for kind in InstallFailure.Kind.allCases {
            var recorded = InstallFlow.abandon()
            _ = recorded.handle(.confirm)
            #expect(recorded.fails(kind, held: [R.instance("birch", .running)]) == nil, "\(kind)")
            #expect(recorded.screen == .abandon && recorded.teardown == nil && recorded.plan == nil && recorded.standing?.record != nil, "\(kind)")
        }
        // The text kept over a change goes too, once the next plan says so.
        var changed = InstallFlow.abandon()
        _ = changed.handle(.confirm)
        #expect(changed.fails(.planChanged, pending: [R.pending("birch", .setupShown)]) == .plan(.abandon, name: "birch"))
        #expect(changed.teardown == R.block("birch") && changed.isTeardownOlder)
        changed.fails(.installState, held: [R.instance("birch", .running)])
        #expect(changed.screen == .abandon && changed.teardown == nil)
    }

    @Test("the text kept from a removal that failed is dropped once a later plan says that the install is an instance now")
    func keptTeardownRaced() {
        var flow = InstallFlow.abandon()
        _ = flow.handle(.confirm)
        flow.fails(.internal, pending: [R.pending("birch", .setupShown)])
        #expect(flow.teardown == R.block("birch"))
        _ = flow.handle(.tryAgain)
        var finished = flow
        #expect(flow.reply(.failed(R.failure(.installState))) == .listing)
        #expect(flow.teardown == nil && flow.failure?.kind == .installState)
        flow.reply(.listing(InstallListing(instances: [R.instance("birch", .provisioning, asked: false)], pending: [R.pending("birch", .verified)])))
        #expect(flow.teardown == nil && flow.screen == .abandon)
        // Once the hand-over is whole farcast finds no pending install, as it
        // finds none of one that is gone: only the listing tells the two apart.
        finished.fails(.notFound, held: [R.instance("birch", .running)])
        #expect(finished.teardown == nil && finished.screen == .abandon && finished.standing?.record != nil)
    }

    @Test("an install that is gone was removed, though farcast could not say so: its teardown is shown the last time, with what went wrong")
    func removedUnheard() {
        for kind in [InstallFailure.Kind.answerUnread, .notFound, .internal] {
            var flow = InstallFlow.abandon()
            _ = flow.handle(.confirm)
            flow.fails(kind)
            #expect(flow.screen == .removed(.abandon) && flow.lastTeardown == R.block("birch") && flow.failure?.kind == kind && flow.plan == nil)
        }
        // The look failed too, and the next plan is what finds it gone.
        var later = InstallFlow.abandon()
        _ = later.handle(.confirm)
        later.fails(.answerUnread, held: nil)
        #expect(later.screen == .abandon && later.teardown == R.block("birch"))
        _ = later.handle(.tryAgain)
        later.fails(.notFound)
        #expect(later.screen == .removed(.abandon) && later.lastTeardown == R.block("birch"))
        // What its plan said that the teardown may leave is still said.
        var partial = InstallFlow.listing(pending: [R.pending("birch", .setupShown)])
        _ = partial.handle(.remove("birch"))
        var plan = R.plan(.abandon, "birch")
        plan.facts = [.teardown(R.block("birch"), isPartial: true)]
        partial.reply(.plan(plan))
        _ = partial.handle(.confirm)
        partial.fails(.answerUnread)
        #expect(partial.abandoned?.mayLeaveThePool == true && partial.lastTeardown == R.block("birch"))
        // One nobody said yes to here was removed by someone else: there is
        // no text of it, and nothing was done.
        var other = InstallFlow.listing(pending: [R.pending("birch", .setupShown)])
        _ = other.handle(.remove("birch"))
        other.fails(.notFound)
        #expect(other.screen == .abandon && other.isGone && other.teardown == nil)
    }

    @Test("a release that failed says from the record whether it began, and one whose record is gone is done, without the teardown its answer held")
    func releaseFailed() {
        let release = InstallScreen.removed(.release(deletesData: false))
        for kind in [InstallFailure.Kind.answerUnread, .notFound, .timeout] {
            var gone = InstallFlow.releasing()
            gone.fails(kind)
            #expect(gone.screen == release && gone.failure?.kind == kind && gone.released == nil && gone.plan == nil)
            #expect(gone.teardown == .hashOnly(sha256: "teardown-birch"), "there is no text of it")
        }
        for (status, began) in [(Instance.Status.running, false), (.deleting, true)] {
            var flow = InstallFlow.releasing()
            flow.go(through: .planCheck)
            #expect(flow.fails(.timeout, held: [R.instance("birch", status)]) == .plan(.release(deletesData: false), name: "birch"), "it is not planned again")
            #expect(flow.screen == .release && flow.plan == nil && flow.retypedName.isEmpty && flow.standing?.isBeingReleased == began)
            #expect(flow.failure?.kind == .timeout && flow.phases.last?.phase == .planCheck)
            // What went wrong stands over the new plan, which takes the name
            // typed anew, and is agreed to in its own right.
            var unread = flow
            flow.reply(.plan(R.plan(.release(deletesData: false), "birch", digest: "digest-2")))
            #expect(flow.failure?.kind == .timeout && flow.isPlanOpen && !flow.canConfirm && !flow.isLooking)
            flow.retypedName = "birch"
            #expect(flow.handle(.confirm) == .confirm(.release(deletesData: false), name: "birch", digest: "digest-2") && flow.failure == nil)
            // Without one nobody knows any more what is there, so that is
            // listed once more, and the rest is the operator's to try again.
            #expect(unread.reply(.failed(R.failure(.forbidden))) == .listing)
            #expect(unread.failure?.kind == .timeout && unread.isLooking && unread.standing == nil && !unread.nothingBills)
            var gone = unread
            #expect(unread.reply(.listing(InstallListing(instances: [R.instance("birch", status)]))) == nil)
            #expect(unread.failure?.kind == .timeout && unread.plan == nil && !unread.isLooking && unread.standing?.isBeingReleased == began)
            #expect(unread.handle(.tryAgain) == .plan(.release(deletesData: false), name: "birch"))
            // Another farcast removed it meanwhile.
            #expect(gone.reply(.listing(InstallListing())) == nil && gone.screen == release)
        }
        // The look failed too, and the next plan is what finds it gone.
        var later = InstallFlow.releasing()
        later.fails(.answerUnread, held: nil)
        #expect(later.screen == .release && later.standing == nil)
        _ = later.handle(.tryAgain)
        later.fails(.notFound)
        #expect(later.screen == release)
        // Its record is gone and a pending install of the name is not: that
        // is what there is to remove, and it is asked about anew.
        var entry = InstallFlow.releasing()
        #expect(entry.fails(.internal, pending: [R.pending("birch", .verified)]) == .plan(.abandon, name: "birch"))
        #expect(entry.screen == .abandon && entry.retypedName.isEmpty && entry.failure?.kind == .internal)
        // One nobody said yes to here is only gone.
        var other = InstallFlow.listing([R.instance("birch", .running)])
        _ = other.handle(.release("birch"))
        other.fails(.notFound)
        #expect(other.screen == .release && other.isGone)
    }

    @Test("a release planned again says what its own plan does of the teardown, and not what the one before it did")
    func releasePlannedAgain() {
        var flow = InstallFlow.releasing()
        flow.fails(.forbidden, held: [R.instance("birch", .running)])
        #expect(flow.teardown == .hashOnly(sha256: "teardown-birch"))
        flow.reply(.plan(R.plan(.release(deletesData: false), "birch", teardown: .notRecorded)))
        #expect(flow.teardown == .notRecorded)
    }

    @Test("the teardown outlives the removal until the operator leaves it")
    func lastTeardown() {
        var flow = InstallFlow.google()
        flow.answer(flow.handle(.remove("birch")))
        #expect(flow.handle(.confirm) == .confirm(.abandon, name: "birch", digest: "digest-1"))
        flow.reply(.abandoned(AbandonDocument(name: "birch", teardown: R.block("birch"), mayLeaveThePool: true)))
        #expect(flow.screen == .removed(.abandon) && flow.lastTeardown == R.block("birch") && flow.abandoned?.mayLeaveThePool == true)
        // A window opened again, or the install asked for again, loses nothing.
        for action in [InstallAction.look, .remove("birch"), .release("birch"), .tryAgain, .goAhead] { #expect(flow.handle(action) == nil) }
        #expect(flow.screen == .removed(.abandon) && flow.teardown == R.block("birch"))
        #expect(flow.handle(.home) == .listing)
        #expect(flow.lastTeardown == nil && flow.abandoned == nil)
    }

    @Test("what a removal could not take off this Mac is known once it is done, by farcast's word for it", arguments: [
        ("keys_and_entry", InstallLeftover.keysAndEntry), ("entry", .entry), ("record", .record), ("a_later_word", .other), (nil, .other),
    ] as [(String?, InstallLeftover)])
    func filesLeft(_ word: String?, _ leftover: InstallLeftover) throws {
        for isRelease in [false, true] {
            var flow = isRelease ? InstallFlow.releasing() : .abandon()
            if !isRelease { _ = flow.handle(.confirm) }
            flow.progress(.warned(.filesLeft, left: word), of: try #require(flow.running))
            #expect(flow.leftover == nil, "it is not done")
            flow.reply(isRelease ? .released(R.released("birch")) : .abandoned(AbandonDocument(name: "birch", teardown: R.block("birch"))))
            #expect(flow.leftover == leftover)
            _ = flow.handle(.home)
            #expect(flow.leftover == nil)
        }
    }

    @Test("a release's teardown is its result's alone: before it only its hash is known, and nothing is shown to paste")
    func releasesTeardown() {
        var flow = InstallFlow.releasing()
        #expect(flow.teardown == .hashOnly(sha256: "teardown-birch"))
        flow.reply(.released(R.released("birch")))
        #expect(flow.screen == .removed(.release(deletesData: false)) && flow.lastTeardown == R.block("birch") && flow.teardown == R.block("birch"))
        #expect(flow.released == R.released("birch") && flow.up.isEmpty && flow.plan == nil)
        _ = flow.handle(.home)
        #expect(flow.released == nil && flow.lastTeardown == nil)

        // One whose record named nothing a setup made has none.
        var bare = InstallFlow.releasing()
        bare.reply(.released(ReleaseDocument(name: "birch", project: "p", origin: nil)))
        #expect(bare.lastTeardown == .notRecorded && bare.screen == .removed(.release(deletesData: false)))
    }

    @Test("a removal that failed half way keeps its teardown, whatever farcast can still say, and takes a new plan")
    func teardownKept() {
        var flow = InstallFlow.abandon()
        _ = flow.handle(.confirm)
        flow.fails(.internal, pending: [R.pending("birch", .setupShown)])
        #expect(flow.plan != nil && !flow.canConfirm && flow.handle(.confirm) == nil)
        _ = flow.handle(.tryAgain)
        #expect(flow.fails(.recordUnreadable, pending: [R.pending("birch", .setupShown)]) == nil)
        #expect(flow.plan == nil && flow.teardown == R.block("birch"))
        _ = flow.handle(.tryAgain)
        flow.reply(.plan(R.plan(.abandon, "birch", teardown: .idsGone(reason: "its IDs are gone"))))
        #expect(flow.teardown == R.block("birch"))
        _ = flow.handle(.confirm)
        // farcast has lost the IDs by then, and the text it had still holds.
        flow.reply(.abandoned(AbandonDocument(name: "birch", teardown: .idsGone(reason: "its IDs are gone"))))
        #expect(flow.lastTeardown == R.block("birch"))
    }

    /// The shipped version of this let the text go with a plan that changed.
    /// But the next plan may have none: what changed can be that its IDs are
    /// gone, and then the app held the only copy. So it is kept, and said to be
    /// from before the change, until a plan brings a text of its own.
    @Test("the teardown on screen is kept when its plan changes, as one from before, until a plan has a text of its own")
    func teardownKeptOverAChange() {
        let gone = R.plan(.abandon, "birch", teardown: .idsGone(reason: "its IDs are gone")), entry = [R.pending("birch", .setupShown)]
        var flow = InstallFlow.abandon()
        _ = flow.handle(.confirm)
        flow.fails(.answerUnread, pending: [R.unread("birch", .pendingUnrecorded)])
        _ = flow.handle(.tryAgain)
        flow.reply(.plan(gone))
        _ = flow.handle(.confirm)
        #expect(!flow.isTeardownOlder && flow.fails(.planChanged, pending: [R.unread("birch", .pendingUnrecorded)]) == .plan(.abandon, name: "birch"))
        flow.reply(.plan(gone))
        #expect(flow.teardown == R.block("birch") && flow.isTeardownOlder, "it is the only copy there is")

        var other = InstallFlow.abandon()
        other.teardownSeen = true
        _ = other.handle(.confirm)
        #expect(other.reply(.failed(R.failure(.planChanged))) == .listing)
        #expect(other.teardown == R.block("birch") && other.isTeardownOlder && !other.teardownSeen && !other.canConfirm, "it is not what was seen to end")
        var unseen = other, lost = other, renewed = other, same = other
        #expect(other.reply(.listing(InstallListing(pending: entry))) == .plan(.abandon, name: "birch"))
        #expect(other.note == .planChanged && other.failure == nil && other.plan == nil && other.teardown == R.block("birch"))
        other.reply(.plan(gone))
        #expect(other.teardown == R.block("birch") && other.isTeardownOlder && other.canConfirm)
        _ = other.handle(.confirm)
        // farcast says at the end that it is what takes it out now.
        var said = other
        said.reply(.abandoned(AbandonDocument(name: "birch", teardown: R.block("birch"))))
        #expect(said.lastTeardown == R.block("birch") && !said.isTeardownOlder)
        // It has no text either, so the one kept is shown to the end.
        other.reply(.abandoned(AbandonDocument(name: "birch", teardown: .idsGone(reason: "its IDs are gone"))))
        #expect(other.screen == .removed(.abandon) && other.lastTeardown == R.block("birch") && other.isTeardownOlder)
        _ = other.handle(.home)
        #expect(!other.isTeardownOlder && other.lastTeardown == nil)
        // Nobody could look, and nothing is lost by another try.
        unseen.reply(.failed(R.failure(.timeout)))
        #expect(unseen.failure?.kind == .planChanged && unseen.teardown == R.block("birch"))
        #expect(unseen.handle(.tryAgain) == .plan(.abandon, name: "birch") && unseen.teardown == R.block("birch"))
        // What changed is that another run removed it.
        lost.reply(.listing(InstallListing()))
        #expect(lost.screen == .removed(.abandon) && lost.lastTeardown == R.block("birch") && lost.isTeardownOlder)
        // A plan with that same text says that it is what takes it out now.
        same.reply(.listing(InstallListing(pending: entry)))
        same.reply(.plan(R.plan(.abandon, "birch")))
        #expect(same.teardown == R.block("birch") && !same.isTeardownOlder)
        // A plan with a text of its own: that is the one from here on, over
        // another failure too.
        let own = Teardown.block(text: "the teardown of what is there now", sha256: "now")
        renewed.reply(.listing(InstallListing(pending: entry)))
        renewed.reply(.plan(R.plan(.abandon, "birch", teardown: own)))
        #expect(renewed.teardown == own && !renewed.isTeardownOlder)
        _ = renewed.handle(.tryAgain)
        renewed.reply(.failed(R.failure(.timeout)))
        #expect(renewed.teardown == own && !renewed.isTeardownOlder)
        // And a release has none to keep.
        var release = InstallFlow.releasing()
        release.reply(.failed(R.failure(.planChanged)))
        #expect(release.lastTeardown == nil)
    }

    @Test("a release takes the instance's own name typed again, and a new plan asks for it anew")
    func release() {
        var flow = InstallFlow.listing([R.instance("birch", .running), R.instance("cedar", .running)])
        flow.answer(flow.handle(.release("birch")))
        #expect(flow.handle(.confirm) == nil)
        flow.retypedName = "cedar"
        #expect(flow.handle(.confirm) == nil)
        flow.retypedName = "birch"
        var changed = flow
        _ = changed.handle(.confirm)
        // It is listed first, as after any release that failed.
        var gone = changed
        #expect(changed.fails(.planChanged, held: [R.instance("birch", .running)]) == .plan(.release(deletesData: false), name: "birch"))
        #expect(changed.failure == nil && changed.note == .planChanged)
        changed.reply(.plan(R.plan(.release(deletesData: false), "birch", digest: "digest-2")))
        #expect(changed.retypedName.isEmpty && !changed.canConfirm && changed.isPlanOpen && changed.note == .planChanged)
        // One that is not here any more has no plan to show.
        #expect(gone.fails(.planChanged) == nil)
        #expect(gone.screen == .release && gone.isGone && gone.plan == nil && gone.failure?.kind == .planChanged)
        // Nor does it carry over to another instance.
        flow.answer(flow.handle(.release("cedar")))
        #expect(flow.name == "cedar" && flow.retypedName.isEmpty && !flow.canConfirm)
    }

    // MARK: - The form

    @Test("a form changed while farcast read it is checked again before any key is made")
    func changedWhileChecked() {
        var flow = InstallFlow.basics()
        _ = flow.handle(.goAhead)
        flow.draft.name = "cedar"
        flow.reply(.checked(InstallCheck()))
        #expect(flow.screen == .basics && flow.currentCheck == nil)
        guard case .check(let inputs) = flow.handle(.goAhead) else { Issue.record("the changed form was not checked"); return }
        #expect(inputs.name == "cedar")
    }

    @Test("a warning is read once and then passed, and a refusal holds until the form changes")
    func verdicts() {
        var flow = InstallFlow.basics()
        _ = flow.handle(.goAhead)
        flow.reply(.checked(InstallCheck(belowFloor: true)))
        #expect(flow.screen == .basics && flow.currentCheck?.belowFloor == true)
        #expect(flow.handle(.goAhead) == nil)
        #expect(flow.screen == .keys)

        flow = .basics()
        _ = flow.handle(.goAhead)
        flow.reply(.checked(InstallCheck(name: .taken)))
        #expect(flow.screen == .basics && !flow.canGoAhead)
        flow.draft.name = "cedar"
        #expect(flow.canGoAhead)

        flow = .basics()
        _ = flow.handle(.goAhead)
        flow.reply(.checked(InstallCheck(limit: .notALimit)))
        #expect(flow.screen == .basics && !flow.canGoAhead)
        flow.draft.cost = .amount(10_000)
        #expect(flow.canGoAhead)
    }

    @Test("a name taken since farcast looked goes back to the form", arguments: [InstallFailure.Kind.nameTaken, .installPending, .pendingUnrecorded])
    func nameTaken(_ kind: InstallFailure.Kind) {
        var flow = InstallFlow.basics()
        flow.answer(flow.handle(.goAhead))
        _ = flow.handle(.goAhead)
        flow.reply(.failed(R.failure(kind)))
        #expect(flow.screen == .basics && flow.failure?.kind == kind)
        var renamed = flow
        renamed.draft.name = "cedar"
        #expect(renamed.failure == nil, "it was the other name's")
        guard case .check = flow.handle(.goAhead) else { Issue.record("the old verdict was believed"); return }
    }

    /// The keys of amber-birch being made.
    private static func makingKeys() -> InstallFlow {
        var flow = InstallFlow.basics()
        flow.answer(flow.handle(.goAhead))
        _ = flow.handle(.goAhead)
        return flow
    }

    @Test("a form farcast would not take is checked again, and what holds it now is said on the form")
    func formRefused() throws {
        let inputs = InstallInputs(cloud: .google, name: "amber-birch", project: .new, region: "north-two1", costLimitCents: 20_000)
        var flow = Self.makingKeys()
        #expect(flow.reply(.failed(R.failure(.usage))) == .check(inputs))
        #expect(flow.screen == .keys && flow.failure?.kind == .usage && flow.isLooking)
        var held = flow
        held.reply(.checked(InstallCheck(name: .taken)))
        #expect(held.screen == .basics && held.failure == nil && held.currentCheck?.name == .taken && !held.canGoAhead)
        held.draft.name = "cedar"
        #expect(held.canGoAhead)
        // Nothing holds it: what farcast said stands, and nothing goes round
        // by itself.
        var free = flow
        #expect(free.reply(.checked(InstallCheck())) == nil)
        #expect(free.screen == .keys && free.failure?.kind == .usage && free.running == nil)
        #expect(free.handle(.tryAgain) == .setup(inputs))
        // Nor is it another failure's turn to be said.
        #expect(flow.reply(.failed(R.failure(.timeout))) == nil)
        #expect(flow.screen == .keys && flow.failure?.kind == .usage && !flow.isLooking)
    }

    @Test("keys that were made though their run failed are gone on with: their setup is shown")
    func keysMadeAllTheSame() {
        for state in [PendingState.keysMade, .setupShown] {
            var flow = Self.makingKeys()
            #expect(flow.fails(.answerUnread, pending: [R.pending("amber-birch", state)]) == .show("amber-birch"))
            flow.reply(.setup(R.setup("amber-birch")))
            #expect(flow.screen == .google && flow.setup?.name == "amber-birch" && flow.failure == nil)
        }
        // None were, or farcast could not say: the keys are asked for again.
        for held in [[], nil] as [[InstanceListing]?] {
            var flow = Self.makingKeys()
            #expect(flow.fails(.answerUnread, held: held, pending: [R.pending("birch", .setupShown)]) == nil)
            #expect(flow.screen == .keys && flow.failure?.kind == .answerUnread && flow.name == nil)
            guard case .setup = flow.handle(.tryAgain) else { Issue.record("the keys are not asked for again"); return }
        }
    }

    @Test("an offer with no name leaves the name to the operator, and one typed as it is")
    func noNameToSuggest() {
        var flow = InstallFlow.listing()
        _ = flow.handle(.startNew)
        flow.reply(.offer(R.offer(nil)))
        _ = flow.handle(.goAhead)
        #expect(flow.draft.name.isEmpty && flow.draft.nameProblem == .empty)
        flow.draft.name = "cedar"
        _ = flow.handle(.anotherName)
        flow.reply(.offer(R.offer(nil)))
        #expect(flow.draft.name == "cedar" && flow.failure == nil)
    }

    @Test("another try on the form asks what went unanswered: the check, or another name")
    func formTriedAgain() {
        var flow = InstallFlow.basics()
        let check = flow.handle(.goAhead)
        flow.reply(.failed(R.failure(.timeout)))
        #expect(flow.handle(.tryAgain) == check && check != nil)
        flow.reply(.failed(R.failure(.timeout)))
        _ = flow.handle(.anotherName)
        flow.reply(.failed(R.failure(.timeout)))
        #expect(flow.handle(.tryAgain) == .offer)
    }

    @Test("an acknowledgement is for one region, and nothing of a form is left for the next install")
    func acknowledgement() {
        var flow = InstallFlow.basics()
        flow.draft.pick("south-one1")
        #expect(!flow.canGoAhead)
        flow.draft.restrictedAcknowledged = true
        #expect(flow.canGoAhead)
        flow.draft.pick("south-two1")
        #expect(!flow.draft.restrictedAcknowledged && !flow.canGoAhead)
        flow.answer(flow.handle(.home))
        _ = flow.handle(.startNew)
        #expect(flow.draft == InstallDraft())
    }

    // MARK: - One run at a time

    @Test("while a run makes or sends something, nothing the operator does moves the wizard", arguments: [
        InstallFlow.checking(), .creating(),
        { var flow = InstallFlow.basics(); flow.answer(flow.handle(.goAhead)); _ = flow.handle(.goAhead); return flow }(),
        { var flow = InstallFlow.listing(pending: [R.pending("birch", .verified)]); _ = flow.handle(.goOn("birch")); return flow }(),
        { var flow = InstallFlow.abandon(); _ = flow.handle(.confirm); return flow }(),
    ])
    func busy(_ flow: InstallFlow) {
        #expect(flow.isBusy)
        for action in Self.actions {
            var after = flow
            #expect(after.handle(action) == nil && after == flow, "\(action)")
        }
    }

    @Test("a read let go of is not heard, even with one like it begun since")
    func letGo() {
        let old = InstallListing(pending: [R.pending("birch", .setupShown)])
        var flow = InstallFlow.listing()
        _ = flow.handle(.look)
        #expect(flow.handle(.startNew) == .offer)
        #expect(flow.handle(.home) == .listing)
        #expect(flow.receive(.listing(old), to: .listing) == nil)
        #expect(flow.listing == InstallListing() && flow.running == .listing)
        flow.reply(.listing(InstallListing(instances: [R.instance("birch", .running)])))
        #expect(flow.listing?.instances.map(\.name) == ["birch"])
    }

    @Test("an action the screen does not take leaves its read running")
    func readKept() {
        var flow = InstallFlow.listing()
        _ = flow.handle(.startNew)
        _ = flow.handle(.goAhead)
        // Continue pressed twice, and what belongs to other screens.
        for action in [InstallAction.goAhead, .look, .notNow, .confirm, .startNew, .checkFarcast] { #expect(flow.handle(action) == nil) }
        #expect(flow.running == .offer)
        flow.reply(.offer(R.offer()))
        #expect(flow.offer != nil)
    }

    @Test("nothing runs before the operator picks a farcast, and only the picked one can confirm itself")
    func farcastFirst() {
        let other = "/usr/local/bin/farcast"
        var flow = InstallFlow(timeZone: "Test/East", farcast: nil, candidates: [
            FarcastCandidate(path: R.farcast), FarcastCandidate(path: other), FarcastCandidate(path: "/tmp/farcast", verdict: .refused(.notExecutable)),
        ])
        for action in Self.actions + [.pickFarcast("/tmp/farcast"), .pickFarcast("/elsewhere/farcast")] { #expect(flow.handle(action) == nil, "\(action)") }
        #expect(flow.screen == .start && flow.farcast == nil && !flow.canGoAhead)
        _ = flow.handle(.pickFarcast(R.farcast))
        _ = flow.handle(.checkFarcast)
        let first = flow.farcastTurn
        _ = flow.handle(.pickFarcast(other))
        #expect(flow.handle(.goAhead) == .listing)
        _ = flow.receive(.listing(InstallListing()), to: .listing, turn: first)
        #expect(!flow.isFarcastConfirmed, "the first copy answered, not the one now picked")
        flow.reply(.listing(InstallListing()))
        #expect(flow.isFarcastConfirmed && flow.farcast == other)
    }

    @Test("a list farcast made before the install changed is not shown again")
    func listingAged() {
        var flow = InstallFlow.abandon()
        _ = flow.handle(.confirm)
        // The look after it finds nothing out either.
        #expect(flow.reply(.installed(R.result("birch"))) == .listing)
        flow.reply(.failed(R.failure(.timeout)))
        _ = flow.handle(.home)
        flow.reply(.failed(R.failure(.timeout)))
        #expect(flow.listing == nil && flow.handle(.goOn("birch")) == nil)
        #expect(flow.handle(.tryAgain) == .listing)
    }

    // MARK: - Whatever the operator does

    static let actions: [InstallAction] = [
        .look, .checkFarcast, .startNew, .goOn("birch"), .goOn("cedar"), .remove("birch"), .release("cedar"), .deleteData, .anotherName,
        .back, .goAhead, .tryAgain, .notNow, .confirm, .home,
        .copyKeys(of: "birch"), .copyKeys(of: "cedar"), .saveCopy, .leaveCopy,
        .placeCopy(KeyCopyPlace(path: "/a/copy", verdict: .free)), .placeCopy(KeyCopyPlace(path: "/a/copy", verdict: .taken)),
    ]

    /// A thousand sittings of 60 presses, steps and answers each, the presses
    /// and what farcast says drawn from a fixed seed: no order of them breaks
    /// what the screens promise.
    @Test("no order of presses and answers confirms what is not on screen or was confirmed before, forgets a part that is up, or leaves a screen with nothing to press")
    func anyOrder() {
        for seed in 0..<1_000 {
            var random = Seeded(state: UInt64(seed))
            var flow = InstallFlow(timeZone: "Test/East", farcast: seed.isMultiple(of: 3) ? nil : R.farcast, candidates: [FarcastCandidate(path: R.farcast)])
            // As the window opens it.
            var unanswered = [flow.handle(.look)].compactMap(\.self)
            // Whether farcast planned anything since the last yes.
            var isPlanned = false
            for _ in 0..<60 {
                let before = flow
                // farcast said anew what is there, which may be less.
                var isListed = false, answered: InstallReply?
                let run: InstallCommand?
                if !unanswered.isEmpty, Bool.random(using: &random) {
                    let command = unanswered.removeFirst()
                    let answer = Self.anyAnswer(command, &random)
                    answered = answer
                    if case .plan = answer { isPlanned = true }
                    if case .listing = answer { isListed = true }
                    run = flow.receive(answer, to: command)
                } else if let running = flow.running, let (phase, part) = Self.steps.randomElement(using: &random), Bool.random(using: &random) {
                    flow.progress(Bool.random(using: &random) ? .began(phase, part) : .ended(phase, part), of: running)
                    run = nil
                } else {
                    let found = FarcastCandidate(path: R.farcast)
                    let action = (Self.actions + [.pickFarcast(R.farcast), .goAhead, .goAhead, .goAhead, .lookAgain([found]), .offer(found)]).randomElement(using: &random) ?? .look
                    run = flow.handle(action)
                    if action == .goAhead { #expect(before.canGoAhead == (flow != before), "the main button on \(before.screen)") }
                    if before.isBusy { #expect(flow == before, "\(action) while \(before.screen) was busy") }
                }
                if let run {
                    #expect(run == flow.running && before.farcast != nil)
                    unanswered.append(run)
                }
                if case .confirm(let command, let name, let digest) = run {
                    #expect(before.plan?.command == command && before.plan?.instance == name && before.plan?.digest == digest)
                    #expect(before.canConfirm && before.name == name)
                    #expect(isPlanned, "a second yes to one plan")
                    isPlanned = false
                }
                // Beside another farcast nothing is begun for the name it is at
                // work on, by the last that was said of it, but a look.
                let known: InstallListing? = if case .listing(let new)? = answered { new } else { before.listing }
                if let known, let name = run?.about { #expect(!InstallStanding(name, in: known).isAtWork, "\(String(describing: run)) beside another farcast") }
                // Nor does a plan wait for a yes then, or offer to delete data.
                if flow.isAnotherAtWork { #expect(!flow.isPlanOpen && flow.foundData == nil && !flow.canConfirm, "a plan is open beside another farcast on \(flow.screen)") }
                if flow.nothingBills, flow.name != nil {
                    // Over anything that went wrong it takes a listing, and
                    // over a listing what that has of the install.
                    let isWrong = (flow.failure != nil && flow.failure?.kind != .lineRefused) || flow.plan?.isConfirmable == false
                    #expect(flow.standing.map(\.neverAskedForACluster) ?? !isWrong, "nothing bills on \(flow.screen), and nobody knows")
                }
                if case .setup = run { #expect(before.offer?.ability.canInstall == true, "keys for an install that cannot be made") }
                if flow.cannotInstall != nil { #expect(flow.screen == .before && (flow.running == .offer || !flow.canGoAhead)) }
                if case .setup(let inputs) = run { #expect(before.currentCheck?.isAccepted == true && inputs == before.draft.inputs(in: R.regions)) }
                let isGone = if case .removed = flow.screen { true } else { flow.screen == .start }
                if isGone { #expect(flow.up.isEmpty && !flow.clusterMayExist) }
                // farcast's step says that the storage was opened, and its
                // result or a later look may still say that it is not.
                let down = before.up.subtracting(flow.storage == nil || flow.storage == .open ? [] : [.datasphere]).subtracting(flow.up)
                if flow.name == before.name, !isGone, !isListed { #expect(down.isEmpty, "a part went down on \(flow.screen)") }
                if flow.screen == .ready { #expect(flow.up == (flow.storage == .open ? Self.everyPart : Self.allButStorage) && flow.storage != nil && flow.clusterMayExist == flow.isAnotherAtWork) }
                // A cluster is looked into for the instance on screen, by the
                // operator's own act or right after their install.
                if case .storage(let name) = run { #expect(flow.screen == .ready && name == flow.name && flow.storage != .open) }
                if flow.running == nil { Self.expectAWayOn(flow) }
                // What went wrong stands until something is done about it.
                if case .failed(let failure)? = answered, flow.isLooking, !before.isLooking, !before.isCopying { #expect(flow.failure == failure) }
                // A copy is asked for on its page alone, at the place chosen
                // there, and says nothing on the screen under it.
                if case .copyKeys(let name, let path) = run {
                    #expect(before.canSaveCopy && before.keyCopy?.name == name && before.keyCopy?.place == KeyCopyPlace(path: path, verdict: .free))
                }
                if before.isCopying { #expect(flow.screen == before.screen && flow.failure == before.failure && flow.name == before.name && flow.up == before.up) }
                if flow.keyCopy != nil { #expect(flow.screen == .start || flow.screen == .ready) }
                Self.fillIn(&flow, &random)
            }
        }
    }

    /// With nothing running, a screen says something and can be left.
    static func expectAWayOn(_ flow: InstallFlow) {
        func does(_ action: InstallAction) -> Bool {
            var after = flow
            return after.handle(action) != nil || after != flow
        }
        let says = switch flow.screen {
        case .start: flow.listing != nil || flow.failure != nil || !flow.isFarcastConfirmed
        case .basics: flow.offer != nil || flow.failure != nil
        case .google: flow.setup != nil || flow.failure != nil
        case .checking, .creating: flow.failure != nil
        case .cost, .abandon, .release: flow.plan != nil || flow.failure != nil
        case .before, .keys, .ready, .removed, .explain: true
        }
        #expect(says, "\(flow.screen) stands empty")
        if flow.screen != .start { #expect(does(.home), "\(flow.screen) cannot be left") }
        // One that is removed has only the start left, whatever went wrong.
        if case .removed = flow.screen { return }
        if flow.failure != nil, flow.failure?.kind != .setupMismatch, flow.screen != .basics { #expect(does(.tryAgain), "no other try on \(flow.screen)") }
    }

    /// What the operator might have typed, pasted or picked meanwhile.
    static func fillIn(_ flow: inout InstallFlow, _ random: inout Seeded) {
        switch (flow.screen, Int.random(in: 0..<8, using: &random)) {
        case (.basics, 0...2):
            flow.draft.cloud = .google
            flow.draft.cost = .amount(20_000)
        case (.basics, 6): flow.draft.cloud = CloudProvider.allCases.randomElement(using: &random)
        case (.basics, 3): flow.draft.name = ["birch", "Not a name", "cedar"].randomElement(using: &random) ?? ""
        case (.basics, 4): flow.draft.pick(R.regions.regions.randomElement(using: &random)?.id ?? "")
        case (.basics, 5): flow.draft.restrictedAcknowledged.toggle()
        case (.google, 0...3): flow.pasted = R.line(flow.name ?? "birch")
        case (.google, 4): flow.pasted = R.line("dogwood")
        case (.release, 0...3): flow.retypedName = flow.name ?? ""
        default: break
        }
    }

    static func anyAnswer(_ command: InstallCommand, _ random: inout Seeded) -> InstallReply {
        guard Int.random(in: 0..<5, using: &random) > 0 else {
            return .failed(R.failure(InstallFailure.Kind.allCases.randomElement(using: &random) ?? .internal))
        }
        switch command {
        case .listing:
            let status: Instance.Status = [.provisioning, .running, .error, .unreachable, .deleting].randomElement(using: &random) ?? .running
            let components = Set(SystemRole.allCases.filter { _ in Int.random(in: 0..<6, using: &random) > 0 })
            var cedar = R.instance("cedar", status, components, reader: .granted), birch = R.pending("birch", PendingState.allCases.randomElement(using: &random) ?? .unknown)
            // Now and then another farcast is at work on one of them.
            cedar.busy = Int.random(in: 0..<5, using: &random) == 0
            birch.busy = Int.random(in: 0..<5, using: &random) == 0
            return .listing(InstallListing(instances: [cedar], pending: [birch]))
        case .check:
            return .checked(InstallCheck(name: Bool.random(using: &random) ? .free : .taken, belowFloor: Bool.random(using: &random)))
        case .offer:
            // Most can install: a sitting that cannot goes no further.
            var offer = R.offer()
            if Int.random(in: 0..<6, using: &random) == 0 { offer.ability = InstallOffer.Ability.allCases.randomElement(using: &random) ?? .unknown }
            return .offer(offer)
        case .plan(let command, let name):
            let digest = "digest-\(Int.random(in: 0..<9, using: &random))"
            // As farcast plans a release: one that would lose data is blocked.
            let stored = command.isRelease ? StoredData.allCases.randomElement(using: &random) : nil
            guard stored != .holdsData || command != .release(deletesData: false) else {
                return .plan(R.plan(command, name, digest: digest, blocks: [R.failure(.bucketHoldsData)]))
            }
            return .plan(R.plan(command, name, digest: digest, stored: stored))
        case .confirm(.install, let name, _):
            return .installed(R.result(name, storage: [.up, .starting, .sealed].randomElement(using: &random) ?? .up))
        case .storage: return .storage(StorageState.allCases.randomElement(using: &random) ?? .unknown)
        default: return R.answer(command)
        }
    }

    /// SplitMix64: the same sittings on every run.
    struct Seeded: RandomNumberGenerator {
        var state: UInt64

        mutating func next() -> UInt64 {
            state &+= 0x9E37_79B9_7F4A_7C15
            var z = state
            z = (z ^ (z >> 30)) &* 0xBF58_476D_1CE4_E5B9
            z = (z ^ (z >> 27)) &* 0x94D0_49BB_1331_11EB
            return z ^ (z >> 31)
        }
    }

    // MARK: - Beside the flow

    @Test("the finder offers what is in its fixed places, each with Settings' verdict, and picks none")
    func finder() {
        let probe = FakeProbe(entries: [
            "/opt/homebrew/bin": Fixture.directory, "/opt/homebrew/bin/farcast": Fixture.executable,
            "/Users/op/bin": Fixture.directory, "/Users/op/bin/farcast-darwin-arm64": .file(executable: false, worldWritable: false),
            "/Users/op/Downloads/farcast": Fixture.executable,
        ])
        let found = FarcastFinder.candidates(home: "/Users/op/", probe: probe, bundlePath: Fixture.bundlePath)
        #expect(found.map(\.path) == ["/opt/homebrew/bin/farcast", "/Users/op/bin/farcast-darwin-arm64"])
        #expect(found.map(\.verdict) == [.usable, .refused(.notExecutable)])
        #expect(InstallFlow(timeZone: "", farcast: nil, candidates: found).farcast == nil)
    }

    @Test("a project the operator already had cannot fail to be made or linked")
    func troubles() {
        #expect(BlockTrouble.possible(.setup) == BlockTrouble.allCases)
        #expect(BlockTrouble.possible(.given) == [.notAuthorized, .policy, .billing, .noPolicy, .usedID, .deletedPool, .numberNotRead, .other])
        // Each stands by the stage it can happen in, one after another.
        #expect(BlockTrouble.Stage.allCases.flatMap { stage in BlockTrouble.allCases.filter { $0.stage == stage } } == BlockTrouble.allCases)
    }
}
