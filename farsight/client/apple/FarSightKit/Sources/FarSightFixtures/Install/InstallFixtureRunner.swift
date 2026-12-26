import Foundation
import FarSightCore

/// Plays farcast for the wizard's prototype: it keeps the installs a course
/// of events needs, moves them as farcast would, refuses what farcast would
/// refuse, and answers in the documents §5 proposes. It runs nothing, reads
/// nothing of this Mac and reaches nothing; what it holds is gone with it.
public actor InstallFixtureRunner: InstallRunner {
    /// A pending install or device add. Without a setup it is one farcast
    /// lists and can do nothing more with.
    private struct Pending {
        var listing: PendingInstall
        var setup: SetupDocument?
    }

    /// An instance's record.
    private struct Record {
        var listing: InstanceListing
        var setup: SetupDocument
        var hasRegistry = false

        var extent: InstallFixtures.Extent {
            let cluster: InstallFixtures.Extent.Cluster = switch listing.status {
            case .provisioning: .asAsked
            case .running, .unreachable, .deleting: .running
            case .error: .failed
            case .unknown: .absent
            }
            return InstallFixtures.Extent(
                cluster: cluster, hasRegistry: hasRegistry,
                isConnected: listing.components[.boundary] == true, mayRead: listing.reader == .granted,
                hasKernel: listing.components[.kernel] == true, hasStorage: listing.components[.storage] == true
            )
        }
    }

    private struct Planned: Hashable {
        var command: PlanCommand
        var name: String
    }

    private typealias Say = @Sendable (InstallEvent) -> Void

    private let course: InstallCourse
    private let pace: Double
    private let now: Date
    private var pending: [String: Pending] = [:]
    private var records: [String: Record] = [:]
    /// The digest of the plan last given for each, which is the one a
    /// confirm takes.
    private var planned: [Planned: String] = [:]
    /// The install the course's trouble met, and whether it has passed.
    private var troubled: String?
    private var isTroubleOver = false
    private var drawnNames = 0
    private var drawnSetups = 0

    /// `pace` scales every wait: 1 is a pace to watch, 0 does not wait.
    public init(course: InstallCourse = .smooth, pace: Double = 1, now: Date = .now) {
        self.course = course
        self.pace = pace
        self.now = now
        if course == .unfinishedInstalls {
            for entry in Self.unfinishedPending(now) { pending[entry.listing.name] = entry }
            for record in Self.unfinishedRecords() { records[record.listing.name] = record }
        }
    }

    public func run(_ command: InstallCommand, progress: @escaping @Sendable (InstallEvent) -> Void) async -> InstallReply {
        do throws(InstallFailure) {
            switch command {
            case .listing:
                await pause(0.3)
                return .listing(listing)
            case .offer:
                await pause(0.3)
                return .offer(offer())
            case .check(let inputs):
                await pause(0.4)
                return .checked(check(inputs))
            case .setup(let inputs):
                await pause(1)
                return .setup(try makeSetup(inputs))
            case .show(let name):
                await pause(0.3)
                return .setup(try show(name))
            case .verify(let name, let line):
                try await verify(name, line, progress)
                return .verified
            case .plan(let command, let name):
                await pause(command == .abandon ? 0.4 : 1.5)
                return .plan(try plan(command, name))
            case .confirm(let command, let name, let digest):
                try await confirm(command, name, digest, progress)
                return .done
            }
        } catch {
            return .failed(error)
        }
    }

    // MARK: - This Mac's files

    private var listing: InstallListing {
        InstallListing(
            instances: records.values.map(\.listing).sorted { $0.name < $1.name },
            pending: pending.values.map(\.listing).sorted { $0.name < $1.name }
        )
    }

    /// The offer, with the next name free on this Mac.
    private func offer() -> InstallOffer {
        let names = InstallFixtures.suggestedNames
        var name = names[drawnNames % names.count]
        for _ in names {
            name = names[drawnNames % names.count]
            drawnNames += 1
            if !isTaken(name) { break }
        }
        return InstallFixtures.offer(name: name)
    }

    private func isTaken(_ name: String) -> Bool {
        pending[name] != nil || records[name] != nil
    }

    private func check(_ inputs: InstallInputs) -> InstallCheck {
        var form = InstallDraft()
        form.name = inputs.name
        var check = InstallCheck(
            belowFloor: inputs.costLimitCents < InstallFixtures.floor.totalCents,
            pricedElsewhere: inputs.region != InstallFixtures.pricing.region
        )
        check.name = switch form.nameProblem {
        case .reservedPrefix: .reservedPrefix
        case .empty, .shape: .notAName
        case nil: isTaken(inputs.name) ? .taken : .free
        }
        if case .existing(let project) = inputs.project {
            form.project = .existing(project)
            check.project = form.projectProblem == nil ? .fine : .notAProject
            check.projectInUse = pending.values.contains { $0.setup?.project == project } || records.values.contains { $0.setup.project == project }
        }
        return check
    }

    private func makeSetup(_ inputs: InstallInputs) throws(InstallFailure) -> SetupDocument {
        let check = check(inputs)
        if pending[inputs.name]?.listing.kind == .install {
            throw InstallFailure(kind: .installPending, message: "An install named \(inputs.name) is already begun on this Mac.")
        }
        if check.name == .taken {
            throw InstallFailure(kind: .nameTaken, message: "The name \(inputs.name) is already taken on this Mac.")
        }
        // The app checks its form first, so farcast refuses this as a use
        // it was not made for.
        guard check.isAccepted, inputs.costLimitCents > 0 else {
            throw InstallFailure(kind: .internal, message: "The install's inputs are not ones farcast takes.")
        }
        drawnSetups += 1
        let setup = InstallFixtures.setup(for: inputs, number: drawnSetups)
        pending[inputs.name] = Pending(
            listing: PendingInstall(name: inputs.name, kind: .install, state: .setupShown, since: now, ageDays: 0), setup: setup
        )
        return setup
    }

    private func show(_ name: String) throws(InstallFailure) -> SetupDocument {
        let (entry, setup) = try pendingInstall(name)
        if entry.state == .keysMade { pending[name]?.listing.state = .setupShown }
        return setup
    }

    private func pendingInstall(_ name: String) throws(InstallFailure) -> (PendingInstall, SetupDocument) {
        guard let entry = pending[name], entry.listing.kind == .install, let setup = entry.setup else {
            throw InstallFailure(kind: .installState, message: "No install named \(name) can go on from here.")
        }
        return (entry.listing, setup)
    }

    // MARK: - The provider

    private func verify(_ name: String, _ line: String?, _ say: Say) async throws(InstallFailure) {
        let (entry, setup) = try pendingInstall(name)
        if let line {
            do throws(SetupLineFailure) {
                _ = try SetupLines.checkSetupLine(line, want: setup.expect)
            } catch {
                let field: SetupLineField = if case .line(let refused) = error { refused.field } else { .line }
                throw InstallFailure(kind: .lineRefused, message: "The line is not this install's.", field: field)
            }
            pending[name]?.listing.state = .coordinatesReceived
        } else if entry.state != .coordinatesReceived, entry.state != .verified {
            throw InstallFailure(kind: .installState, message: "The setup's line has not come back yet.")
        }

        say(.began(.verifyTokens))
        await pause(1.5)
        if meets(.slowCertificates, name) { await wait(.verifyTokens, [2, 2, 3, 3], say) }
        if meets(.neverSettles, name), !isTroubleOver {
            await wait(.verifyTokens, [2, 2, 3, 3, 3], say)
            isTroubleOver = true
            throw InstallFailure(kind: .timeout, message: "Google still refused this Mac's certificates after 10 minutes.")
        }
        say(.ended(.verifyTokens))
        say(.began(.verifyReadBack))
        await pause(1.5)
        if meets(.slowCertificates, name) { await wait(.verifyReadBack, [2, 3], say) }
        if meets(.anotherSetup, name) {
            throw InstallFailure(kind: .setupMismatch, message: "Google holds another setup under this install's IDs than the one this Mac made.")
        }
        say(.ended(.verifyReadBack))
        pending[name]?.listing.state = .verified
    }

    // MARK: - Plans

    private func plan(_ command: PlanCommand, _ name: String) throws(InstallFailure) -> PlanDocument {
        let plan = try facts(command, name)
        planned[Planned(command: command, name: name)] = plan.digest
        // Refused once: what the operator sees by trying again.
        if command == .install, meets(.readerRefused, name) { isTroubleOver = true }
        return plan
    }

    /// The plan as things stand now.
    private func facts(_ command: PlanCommand, _ name: String) throws(InstallFailure) -> PlanDocument {
        switch command {
        case .abandon:
            guard let entry = pending[name], entry.listing.kind == .install || entry.listing.problem?.kind == .pendingUnrecorded else {
                throw InstallFailure(kind: .installState, message: "No pending install named \(name) can be removed.")
            }
            guard let setup = entry.setup else { return InstallFixtures.abandonWithoutIDs(name) }
            return InstallFixtures.plan(.abandon, for: setup, extent: .init(wasShown: entry.listing.state != .keysMade))
        case .install:
            if let record = records[name] { return try resumePlan(record) }
            let (entry, setup) = try pendingInstall(name)
            if entry.state != .verified {
                let block = InstallFailure(kind: .installState, message: "Google has not accepted this install's setup yet.")
                return InstallFixtures.plan(.install, for: setup, blocks: [block])
            }
            if meets(.readerRefused, name), !isTroubleOver {
                let block = InstallFailure(kind: .credentialRefused, message: "Google refused this Mac's reader, so the project's clusters could not be read.")
                return InstallFixtures.plan(.install, for: setup, blocks: [block])
            }
            return InstallFixtures.plan(.install, for: setup, extent: .init(hasRegistry: meets(.planChanges, name) && isTroubleOver))
        case .release:
            let record = try record(name)
            return InstallFixtures.plan(.release, for: record.setup, extent: record.extent)
        }
    }

    /// An install that did not finish: the cluster it left becomes this
    /// instance's once it is ready, and never when it failed; and the parts
    /// one that runs has not got yet are put on it.
    private func resumePlan(_ record: Record) throws(InstallFailure) -> PlanDocument {
        guard record.listing.status != .deleting, InstallResume(record.listing) != .done else {
            throw InstallFailure(kind: .installState, message: "Nothing of \(record.listing.name) is left to install.")
        }
        let blocks = record.listing.status == .error
            ? [InstallFailure(kind: .clusterFailed, message: "The cluster reads in an error state at Google. It cannot be finished, only released.")]
            : []
        return InstallFixtures.plan(.install, for: record.setup, extent: record.extent, blocks: blocks)
    }

    private func record(_ name: String) throws(InstallFailure) -> Record {
        guard let record = records[name] else {
            throw InstallFailure(kind: .installState, message: "No instance named \(name) is on this Mac.")
        }
        return record
    }

    // MARK: - Confirms

    private func confirm(_ command: PlanCommand, _ name: String, _ digest: String, _ say: Say) async throws(InstallFailure) {
        await pause(0.8)
        if command == .install, meets(.planChanges, name) { isTroubleOver = true }
        let plan = try facts(command, name)
        guard planned[Planned(command: command, name: name)] == digest, plan.digest == digest else {
            throw InstallFailure(kind: .planChanged, message: "Something this plan is about has changed since it was made. Nothing was done.")
        }
        if let block = plan.blocks.first { throw block }
        planned = planned.filter { $0.key.name != name }
        switch command {
        case .install: try await install(name, say)
        case .abandon: pending[name] = nil
        case .release:
            records[name]?.listing.status = .deleting
            await pause(4)
            records[name] = nil
        }
    }

    /// What one yes does: the cluster, unless it runs already, and then
    /// each part the instance has not got.
    private func install(_ name: String, _ say: Say) async throws(InstallFailure) {
        switch records[name]?.listing.status {
        case .running: await step(.writerOpen, 1.2, say)
        case .unreachable:
            await step(.writerOpen, 1.2, say)
            await step(.health, 1.2, say)
        case nil, .provisioning, .error, .deleting, .unknown: try await create(name, say)
        }
        await step(.mint, 0.8, say)
        await step(.push, 3.5, say)
        await step(.deploy, 2.5, say)
        if records[name]?.listing.components[.boundary] != true { await connect(name, say) }
        if records[name]?.listing.reader != .granted { await grant(name, say) }
        if records[name]?.listing.components[.kernel] != true { await startKernel(name, say) }
        if records[name]?.listing.components[.storage] != true { await startStorage(name, say) }
    }

    private func create(_ name: String, _ say: Say) async throws(InstallFailure) {
        // A create gone on with was handed off before.
        let isResumed = records[name] != nil
        if let setup = pending[name]?.setup {
            say(.began(.handOff))
            await pause(0.8)
            pending[name] = nil
            records[name] = Self.record(setup, .provisioning)
            say(.ended(.handOff))
        }
        await step(.writerOpen, 1.2, say)
        await step(.clusterCreate, 1.5, say)
        say(.began(.clusterWait))
        if isResumed {
            say(.warning(.clusterAdopted))
            await wait(.clusterWait, [3], say)
        } else {
            let isUnfinished = meets(.createUnfinished, name)
            await wait(.clusterWait, Array(repeating: 3, count: isUnfinished ? 5 : 3), say)
            if isUnfinished {
                throw InstallFailure(
                    kind: .createUnfinished,
                    message: "The cluster was not ready after 30 minutes. Google may still finish it, and bills it from the moment it was created."
                )
            }
            if meets(.createFails, name) {
                records[name]?.listing.status = .error
                throw InstallFailure(kind: .clusterFailed, message: "Google could not finish the cluster: it reads in an error state.")
            }
        }
        say(.ended(.clusterWait))
        await step(.registry, 1.2, say)
        records[name]?.hasRegistry = true
        say(.began(.health))
        await pause(1.2)
        if meets(.clusterUnreachable, name) {
            records[name]?.listing.status = .unreachable
            throw InstallFailure(kind: .clusterUnreachable, message: "The cluster is made and bills, and did not answer yet.")
        }
        records[name]?.listing.status = .running
        say(.ended(.health))
    }

    private func connect(_ name: String, _ say: Say) async {
        say(.began(.loadBalancerWait))
        await wait(.loadBalancerWait, [2, 3], say)
        say(.ended(.loadBalancerWait))
        await step(.warmUp, 1.5, say)
        records[name]?.listing.components[.boundary] = true
        records[name]?.listing.components[.monitor] = true
    }

    private func grant(_ name: String, _ say: Say) async {
        say(.began(.clusterReadWait))
        await wait(.clusterReadWait, [2, 3], say)
        say(.ended(.clusterReadWait))
        await step(.grant, 1.5, say)
        say(.began(.probeWait))
        await wait(.probeWait, [2], say)
        say(.ended(.probeWait))
        records[name]?.listing.reader = .granted
    }

    private func startKernel(_ name: String, _ say: Say) async {
        say(.began(.rolloutWait))
        await wait(.rolloutWait, [2, 2], say)
        say(.ended(.rolloutWait))
        records[name]?.listing.components[.kernel] = true
    }

    /// The last part, and the opening of what it stores. One that is late is
    /// made all the same: it stays locked, and the install is done.
    private func startStorage(_ name: String, _ say: Say) async {
        records[name]?.listing.components[.storage] = true
        let isLate = meets(.storageLate, name)
        say(.began(.storageWait))
        await wait(.storageWait, Array(repeating: 2, count: isLate ? 5 : 2), say)
        if isLate { return say(.warning(.storageLate)) }
        say(.ended(.storageWait))
        await step(.storageUnseal, 1.2, say)
    }

    // MARK: - The course

    /// Whether `trouble` is this course's and `name` is the install it met.
    private func meets(_ trouble: InstallCourse, _ name: String) -> Bool {
        guard course == trouble else { return false }
        if troubled == nil { troubled = name }
        return troubled == name
    }

    private func pause(_ seconds: Double) async {
        guard pace > 0 else { return }
        try? await Task.sleep(for: .seconds(seconds * pace))
    }

    private func step(_ phase: InstallPhase, _ seconds: Double, _ say: Say) async {
        say(.began(phase))
        await pause(seconds)
        say(.ended(phase))
    }

    /// One try for each of `seconds`, and then that long until the next.
    private func wait(_ phase: InstallPhase, _ seconds: [Int], _ say: Say) async {
        for (index, retryIn) in seconds.enumerated() {
            say(.waiting(phase, attempt: index + 1, retryIn: retryIn))
            await pause(Double(retryIn))
        }
    }

    // MARK: - Installs already begun

    private static func record(
        _ setup: SetupDocument, _ status: Instance.Status, components: Set<SystemRole> = [], reader: ReaderState = .notGranted
    ) -> Record {
        Record(
            listing: InstanceListing(
                name: setup.name, status: status, cloudLogging: .systemOnly, recordedLimitCents: setup.costLimitCents,
                components: Dictionary(uniqueKeysWithValues: SystemRole.allCases.map { ($0, components.contains($0)) }),
                reader: reader,
                identity: InstanceIdentity(readerRoute: .certificate, writerRoute: .certificate, roles: [.reader, .writer], anchor: .ok)
            ),
            setup: setup,
            hasRegistry: status == .running
        )
    }

    /// One in each state an install can stop in, a week-old one, one whose
    /// file cannot be read, one whose file is gone, and a device add.
    private static func unfinishedPending(_ now: Date) -> [Pending] {
        func install(_ name: String, _ number: Int, _ state: PendingState, days: Int, stale: Bool = false) -> Pending {
            Pending(
                listing: PendingInstall(
                    name: name, kind: .install, state: state,
                    since: now.addingTimeInterval(TimeInterval(-86_400 * days)), ageDays: days, stale: stale
                ),
                setup: InstallFixtures.setup(
                    for: InstallInputs(cloud: .google, name: name, project: .new, region: "europe-west4", costLimitCents: 20_000), number: number
                )
            )
        }
        func broken(_ name: String, _ kind: SectionProblem.Kind, _ message: String) -> Pending {
            Pending(listing: PendingInstall(name: name, problem: SectionProblem(section: .record, kind: kind, message: message)))
        }
        return [
            install("copper-kettle", 101, .keysMade, days: 0),
            install("misty-garden", 102, .setupShown, days: 1),
            install("velvet-canyon", 103, .coordinatesReceived, days: 2),
            install("tidy-compass", 104, .verified, days: 3),
            install("wooden-spoon", 105, .setupShown, days: 9, stale: true),
            broken("hollow-pine", .recordUnreadable, "its pending.yaml could not be read"),
            broken("lost-button", .pendingUnrecorded, "it has no pending.yaml"),
            Pending(listing: PendingInstall(
                name: "second-window", kind: .deviceAdd, state: .setupShown, since: now.addingTimeInterval(-86_400 * 2), ageDays: 2
            )),
        ]
    }

    /// One the create left unfinished, one whose cluster failed, one with
    /// half its parts, and one with nothing left to do.
    private static func unfinishedRecords() -> [Record] {
        func setup(_ name: String, _ number: Int, limit: Int) -> SetupDocument {
            InstallFixtures.setup(for: InstallInputs(cloud: .google, name: name, project: .new, region: "us-east4", costLimitCents: limit), number: number)
        }
        return [
            record(setup("patient-otter", 201, limit: 20_000), .provisioning),
            record(setup("broken-wheel", 202, limit: 10_000), .error),
            record(setup("half-moon", 203, limit: 20_000), .running, components: [.boundary, .monitor]),
            record(setup("steady-anchor", 204, limit: 40_000), .running, components: Set(SystemRole.allCases), reader: .granted),
        ]
    }
}
