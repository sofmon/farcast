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
            costChoicesCents: [10_000, 20_000, 40_000], suggestedName: name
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
        _ command: PlanCommand, _ name: String, digest: String = "digest-1", teardown: Teardown? = nil, blocks: [InstallFailure] = []
    ) -> PlanDocument {
        let facts: [PlanFact] = switch command {
        case .abandon, .release: [.teardown(teardown ?? block(name))]
        case .install: []
        }
        return PlanDocument(
            command: command, instance: name, digest: digest, project: "made-up-\(name)", region: "north-two1",
            cluster: "farcast-\(name)", facts: facts, blocks: blocks
        )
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

    static func instance(
        _ name: String, _ status: Instance.Status, _ components: Set<SystemRole> = [], missing: [String]? = nil,
        reader: ReaderState = .notGranted
    ) -> InstanceListing {
        InstanceListing(
            name: name, status: status, recordedLimitCents: 20_000,
            components: Dictionary(uniqueKeysWithValues: SystemRole.allCases.map { ($0, components.contains($0)) }), missing: missing,
            reader: reader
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
        case .confirm: .done
        }
    }
}

extension InstallFlow {
    /// A wizard whose farcast was confirmed before, on its first screen.
    static func listing(_ instances: [InstanceListing] = [], pending: [PendingInstall] = []) -> InstallFlow {
        var flow = InstallFlow(timeZone: "Test/East", farcast: InstallReplies.farcast)
        _ = flow.handle(.look)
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

    /// Birch stopped half way: its cluster and its tunnel are up.
    static func halfWay(_ kind: InstallFailure.Kind = .internal) -> InstallFlow {
        var flow = creating()
        flow.go(through: .warmUp)
        flow.reply(.failed(InstallReplies.failure(kind)))
        return flow
    }

    /// The plan of birch's removal.
    static func abandon() -> InstallFlow {
        var flow = listing(pending: [InstallReplies.pending("birch", .setupShown)])
        flow.answer(flow.handle(.remove("birch")))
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

    /// The run in progress goes through its steps, in order, to the end of
    /// `last`.
    mutating func go(through last: InstallPhase) {
        guard let running, running.phases.contains(last) else {
            Issue.record("nothing runs that goes through \(last)")
            return
        }
        for phase in running.phases {
            progress(.began(phase), of: running)
            progress(.ended(phase), of: running)
            if phase == last { return }
        }
    }

    /// Answers `command`, and each run its answer starts.
    mutating func answer(_ command: InstallCommand?) {
        var next = command
        while let command = next { next = receive(InstallReplies.answer(command), to: command) }
    }
}

/// The wizard against replies made by hand: the straight path, every place
/// an install can have stopped (docs/design/install-wizard-design.md §9),
/// and what must hold whatever the operator does.
@Suite("The install wizard's flow")
struct InstallFlowTests {
    typealias R = InstallReplies

    static let everyPart = Set(InstallPart.allCases)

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
        #expect(flow.reply(.done) == nil)
        #expect(flow.screen == .ready && flow.up == Self.everyPart && flow.running == nil && flow.plan == nil)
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

    @Test("the parts come up one after another, each once its own step is over, and all six are up at the end")
    func partsComeUp() throws {
        var flow = InstallFlow.creating()
        let run = try #require(flow.running)
        let brings: [InstallPhase: Set<InstallPart>] = [
            .health: [.cluster], .loadBalancerWait: [.address], .warmUp: [.fatline, .shrike], .rolloutWait: [.technocore],
            // DataSphere answers before it is opened, and is up once it is.
            .storageUnseal: [.datasphere],
        ]
        var up: Set<InstallPart> = []
        for phase in run.phases {
            flow.progress(.began(phase), of: run)
            flow.progress(.waiting(phase, attempt: 1, retryIn: 3), of: run)
            #expect(flow.up == up, "\(phase) is not over yet")
            flow.progress(.ended(phase), of: run)
            up.formUnion(brings[phase] ?? [])
            #expect(flow.up == up, "after \(phase)")
            // In the order the plan listed them, so the next is the first not up.
            #expect(flow.up == Set(InstallPart.allCases.prefix(flow.up.count)), "after \(phase)")
        }
        #expect(flow.up == Self.everyPart && flow.screen == .creating, "farcast has not said it is done")
        #expect(flow.reply(.done) == nil)
        #expect(flow.screen == .ready && flow.up == Self.everyPart)
    }

    @Test("a storage that was not opened stops nothing: the install is done, and DataSphere alone is not called up", arguments: [InstallWarning.storageLate, .storageNotOpened])
    func storageLocked(_ warning: InstallWarning) throws {
        var flow = InstallFlow.creating()
        let run = try #require(flow.running)
        flow.go(through: warning == .storageLate ? .rolloutWait : .storageWait)
        flow.progress(.began(warning == .storageLate ? .storageWait : .storageUnseal), of: run)
        flow.progress(.warning(warning), of: run)
        #expect(flow.reply(.done) == nil)
        #expect(flow.screen == .ready && flow.failure == nil && !flow.clusterMayExist && flow.warnings == [warning])
        #expect(flow.up == Self.everyPart.subtracting([.datasphere]))
    }

    @Test("a part whose step farcast passed over is up once a later step begins, and another run's steps bring nothing")
    func partsPassedOver() throws {
        var flow = InstallFlow.creating()
        flow.progress(.ended(.storageUnseal), of: .confirm(.install, name: "birch", digest: "another"))
        #expect(flow.up.isEmpty)
        flow.progress(.began(.rolloutWait), of: try #require(flow.running))
        #expect(flow.up == [.cluster, .address, .fatline, .shrike])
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
        let beacon = try #require(listed.first { $0.name == "beacon" })
        #expect(beacon.components[.kernel] == true && beacon.reader == .granted)
        #expect(InstallPart.up(beacon) == Self.everyPart.subtracting([.technocore]))
        #expect(InstallResume(beacon) == .finishParts)
    }

    @Test("each part has farcast's word for it, FatLine's for Shrike too, and farcast lists every one of an instance that has nothing yet")
    func partWords() throws {
        #expect(InstallPart.allCases.map(\.word) == ["cluster", "carrier", "fatline", "fatline", "technocore", "keyholder"])
        let listed = try CLIDocuments.instances(try Vectors.data("instances/unreadable.json")).instances
        let lab = try #require(listed.first { $0.name == "lab" })
        #expect(try Set(#require(lab.missing)) == Set(InstallPart.allCases.map(\.word) + ["reader"]))
        #expect(InstallPart.up(lab).isEmpty && InstallResume(lab) == .finishCreate)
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
        #expect(run == (missing.resume == .done ? nil : .plan(.install, name: "birch")))
        #expect(flow.up == missing.up && flow.clusterMayExist == (missing.resume != .done))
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
        flow.go(through: .storageUnseal)
        #expect(flow.up == Self.everyPart)
        #expect(flow.reply(.done) == nil)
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
        #expect(other.handle(.release("cedar")) == .plan(.release, name: "cedar"))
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
        Stop("a hand-off unfinished", R.instance("birch", .provisioning), R.pending("birch", .verified), to: .cost, .plan(.install, name: "birch")),
        Stop("a hand-off that left no pending.yaml", R.instance("birch", .provisioning), R.unread("birch", .pendingUnrecorded), to: .cost, .plan(.install, name: "birch")),
        Stop("a device add beside its instance", R.instance("birch", .running), R.pending("birch", .setupShown, kind: .deviceAdd), to: .cost, .plan(.install, name: "birch")),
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
        Stop("nothing left", R.instance("birch", .running, R.whole, reader: .granted), to: .ready, nil),
        Stop("unreachable at its create, nothing left", R.instance("birch", .unreachable, R.whole, reader: .granted), to: .ready, nil),
        Stop("a release begun", R.instance("birch", .deleting), to: .release, .plan(.release, name: "birch")),
    ]

    @Test("Continue opens where the install stopped, and runs that step", arguments: stops)
    func goesOn(_ stop: Stop) {
        var flow = stop.flow
        #expect(flow.handle(.goOn("birch")) == stop.run)
        #expect(flow.screen == stop.screen && flow.running == stop.run)
        // An instance's own cluster may exist, and bill, until all of it is
        // up; one still being handed over says no more than its plan does.
        let waits = stop.screen == .cost && stop.instance != nil && (stop.pending == nil || stop.pending?.kind == .deviceAdd)
        #expect(flow.clusterMayExist == waits && flow.note == nil)
        #expect(flow.screen != .ready || flow.up == Self.everyPart)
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
        flow.reply(.failed(R.failure(.timeout)))
        #expect(flow.screen == .checking)
        #expect(flow.handle(.tryAgain) == .verify(name: "birch", line: nil))
        flow.reply(.failed(R.failure(.installState)))
        #expect(flow.handle(.tryAgain) == .verify(name: "birch", line: R.line("birch")))
        #expect(flow.reply(.verified) == .plan(.install, name: "birch"))
    }

    @Test("another setup held at Google is final: no try, only the setup again or its removal")
    func setupMismatch() {
        var flow = InstallFlow.checking()
        flow.reply(.failed(R.failure(.setupMismatch)))
        #expect(flow.handle(.tryAgain) == nil)
        #expect(flow.screen == .checking && flow.failure?.kind == .setupMismatch)
        var removed = flow
        #expect(removed.handle(.remove("birch")) == .plan(.abandon, name: "birch"))
        #expect(flow.handle(.back) == nil)
        #expect(flow.screen == .google && flow.pastedLine.line != nil)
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

    @Test("a plan that changed is planned and shown again, and only the new one can be agreed to")
    func planChanged() {
        var flow = InstallFlow.creating()
        #expect(flow.reply(.failed(R.failure(.planChanged))) == .plan(.install, name: "birch"))
        #expect(flow.screen == .cost && flow.plan == nil && !flow.canConfirm)
        // The first look at the new plan fails, and what was said stays said.
        flow.reply(.failed(R.failure(.timeout)))
        _ = flow.handle(.tryAgain)
        flow.reply(.plan(R.plan(.install, "birch", digest: "digest-2")))
        #expect(flow.note == .planChanged)
        #expect(flow.handle(.confirm) == .confirm(.install, name: "birch", digest: "digest-2"))
        #expect(flow.note == nil)
    }

    @Test("a plan of another instance or another command is no plan", arguments: [R.plan(.install, "cedar"), R.plan(.release, "birch")])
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

    @Test("an install that ends any other way may have made the cluster, one not reachable too: check again, or release", arguments: InstallFailure.Kind.allCases.filter { $0 != .planChanged })
    func createFailed(_ kind: InstallFailure.Kind) {
        var flow = InstallFlow.creating()
        #expect(flow.reply(.failed(R.failure(kind))) == nil)
        #expect(flow.screen == .creating && flow.clusterMayExist && flow.up.isEmpty)
        // Its screen cannot be backed out of, and must not lose what it says.
        #expect(flow.handle(.back) == nil)
        #expect(flow.failure?.kind == kind)
        var released = flow
        #expect(released.handle(.release("birch")) == .plan(.release, name: "birch"))
        #expect(flow.handle(.tryAgain) == .plan(.install, name: "birch"))
        #expect(flow.screen == .cost && flow.clusterMayExist)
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
        #expect(changed.reply(.failed(R.failure(.planChanged))) == .plan(.install, name: "birch"))
        #expect(changed.screen == .cost && changed.up == up && changed.clusterMayExist)

        #expect(flow.reply(.done) == nil)
        #expect(flow.screen == .ready && flow.up == Self.everyPart && !flow.clusterMayExist)
    }

    @Test("a cluster made that does not answer is a stop like any other, and is not called up")
    func clusterUnreachable() throws {
        var flow = InstallFlow.creating()
        flow.go(through: .registry)
        flow.progress(.began(.health), of: try #require(flow.running))
        #expect(flow.reply(.failed(R.failure(.clusterUnreachable))) == nil)
        #expect(flow.screen == .creating && flow.failure?.kind == .clusterUnreachable && flow.note == nil)
        #expect(flow.up.isEmpty && flow.clusterMayExist)
        #expect(flow.handle(.tryAgain) == .plan(.install, name: "birch"))
        #expect(flow.screen == .cost && flow.clusterMayExist)
    }

    @Test("what an install went on past is said until the next yes, or until the operator leaves it")
    func warnings() throws {
        var flow = InstallFlow.creating()
        let run = try #require(flow.running)
        for _ in 0..<2 { flow.progress(.warning(.registryNotCreated), of: run) }
        #expect(flow.warnings == [.registryNotCreated], "said once")
        var stopped = flow
        stopped.reply(.failed(R.failure(.timeout)))
        stopped.answer(stopped.handle(.tryAgain))
        #expect(stopped.screen == .cost && stopped.warnings == [.registryNotCreated])
        _ = stopped.handle(.confirm)
        #expect(stopped.warnings.isEmpty)

        flow.reply(.done)
        #expect(flow.screen == .ready && flow.warnings == [.registryNotCreated] && flow.up == Self.everyPart)
        _ = flow.handle(.home)
        #expect(flow.warnings.isEmpty)
    }

    // MARK: - Removing

    @Test("the setup is known to have run once its line came back, now or in an earlier sitting")
    func didSetupRun() {
        var flow = InstallFlow.google()
        #expect(!flow.didSetupRun)
        flow.pasted = R.line("birch")
        _ = flow.handle(.goAhead)
        flow.reply(.failed(R.failure(.timeout)))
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
            #expect(refused.reply(.failed(R.failure(kind))) == nil)
            #expect(refused.screen == .abandon && refused.failure?.kind == kind && refused.teardown == nil)
        }
        var changed = InstallFlow.abandon()
        _ = changed.handle(.confirm)
        #expect(changed.reply(.failed(R.failure(.planChanged))) == .plan(.abandon, name: "birch"))
        changed.reply(.failed(R.failure(.installState)))
        #expect(changed.screen == .abandon && changed.teardown == nil)
    }

    @Test("the teardown outlives the removal until the operator leaves it")
    func lastTeardown() {
        var flow = InstallFlow.google()
        flow.answer(flow.handle(.remove("birch")))
        #expect(flow.handle(.confirm) == .confirm(.abandon, name: "birch", digest: "digest-1"))
        flow.reply(.done)
        #expect(flow.screen == .removed(.abandon) && flow.lastTeardown == R.block("birch"))
        // A window opened again, or the install asked for again, loses nothing.
        for action in [InstallAction.look, .remove("birch"), .release("birch"), .tryAgain, .goAhead] { #expect(flow.handle(action) == nil) }
        #expect(flow.screen == .removed(.abandon) && flow.teardown == R.block("birch"))
        #expect(flow.handle(.home) == .listing)
        #expect(flow.lastTeardown == nil)
    }

    @Test("a removal that failed half way keeps its teardown, whatever farcast can still say, and takes a new plan")
    func teardownKept() {
        var flow = InstallFlow.abandon()
        _ = flow.handle(.confirm)
        flow.reply(.failed(R.failure(.internal)))
        #expect(flow.plan != nil && !flow.canConfirm && flow.handle(.confirm) == nil)
        _ = flow.handle(.tryAgain)
        flow.reply(.failed(R.failure(.installState)))
        #expect(flow.plan == nil && flow.teardown == R.block("birch"))
        _ = flow.handle(.tryAgain)
        flow.reply(.plan(R.plan(.abandon, "birch", teardown: .idsGone(reason: "its IDs are gone"))))
        #expect(flow.teardown == R.block("birch"))
        _ = flow.handle(.confirm)
        flow.reply(.done)
        #expect(flow.lastTeardown == R.block("birch"))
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
        changed.reply(.failed(R.failure(.planChanged)))
        changed.reply(.plan(R.plan(.release, "birch", digest: "digest-2")))
        #expect(changed.retypedName.isEmpty && !changed.canConfirm)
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
            FarcastCandidate(path: R.farcast), FarcastCandidate(path: other), FarcastCandidate(path: "/tmp/farcast", problem: "is not executable by you"),
        ])
        for action in Self.actions + [.pickFarcast("/tmp/farcast"), .pickFarcast("/elsewhere/farcast")] { #expect(flow.handle(action) == nil, "\(action)") }
        #expect(flow.screen == .start && flow.farcast == nil && !flow.canGoAhead)
        _ = flow.handle(.pickFarcast(R.farcast))
        _ = flow.handle(.checkFarcast)
        _ = flow.handle(.pickFarcast(other))
        #expect(flow.handle(.goAhead) == .listing)
        _ = flow.receive(.listing(InstallListing()), to: .listing)
        #expect(!flow.isFarcastConfirmed, "the first copy answered, not the one now picked")
        flow.reply(.listing(InstallListing()))
        #expect(flow.isFarcastConfirmed && flow.farcast == other)
    }

    @Test("a list farcast made before the install changed is not shown again")
    func listingAged() {
        var flow = InstallFlow.abandon()
        _ = flow.handle(.confirm)
        flow.reply(.done)
        _ = flow.handle(.home)
        flow.reply(.failed(R.failure(.timeout)))
        #expect(flow.listing == nil && flow.handle(.goOn("birch")) == nil)
        #expect(flow.handle(.tryAgain) == .listing)
    }

    // MARK: - Whatever the operator does

    static let actions: [InstallAction] = [
        .look, .checkFarcast, .startNew, .goOn("birch"), .goOn("cedar"), .remove("birch"), .release("cedar"), .anotherName,
        .back, .goAhead, .tryAgain, .notNow, .confirm, .home,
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
                let run: InstallCommand?
                if !unanswered.isEmpty, Bool.random(using: &random) {
                    let command = unanswered.removeFirst()
                    let answer = Self.anyAnswer(command, &random)
                    if case .plan = answer { isPlanned = true }
                    run = flow.receive(answer, to: command)
                } else if let running = flow.running, let phase = running.phases.randomElement(using: &random), Bool.random(using: &random) {
                    flow.progress(Bool.random(using: &random) ? .began(phase) : .ended(phase), of: running)
                    run = nil
                } else {
                    let action = (Self.actions + [.pickFarcast(R.farcast), .goAhead, .goAhead, .goAhead]).randomElement(using: &random) ?? .look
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
                if case .setup(let inputs) = run { #expect(before.currentCheck?.isAccepted == true && inputs == before.draft.inputs(in: R.regions)) }
                let isGone = if case .removed = flow.screen { true } else { flow.screen == .start }
                if isGone { #expect(flow.up.isEmpty && !flow.clusterMayExist) }
                if flow.name == before.name, !isGone { #expect(flow.up.isSuperset(of: before.up), "a part went down on \(flow.screen)") }
                if flow.screen == .ready { #expect(flow.up == Self.everyPart && !flow.clusterMayExist) }
                if flow.running == nil { Self.expectAWayOn(flow) }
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
            return .listing(InstallListing(
                instances: [R.instance("cedar", status, components, reader: .granted)],
                pending: [R.pending("birch", PendingState.allCases.randomElement(using: &random) ?? .unknown)]
            ))
        case .check:
            return .checked(InstallCheck(name: Bool.random(using: &random) ? .free : .taken, belowFloor: Bool.random(using: &random)))
        case .plan(let command, let name):
            return .plan(R.plan(command, name, digest: "digest-\(Int.random(in: 0..<9, using: &random))"))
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
        #expect(found.first?.problem == nil && found.last?.problem != nil)
        #expect(InstallFlow(timeZone: "", farcast: nil, candidates: found).farcast == nil)
    }

    @Test("a project the operator already had cannot fail to be made or linked")
    func troubles() {
        #expect(BlockTrouble.possible(.setup) == BlockTrouble.allCases)
        #expect(Set(BlockTrouble.allCases).subtracting(BlockTrouble.possible(.given)) == [.projectRefused, .billingLinkRefused])
    }
}
