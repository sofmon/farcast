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
        /// The install stopped before its setup could be shown, and it never
        /// can be.
        var isUnshowable = false
    }

    /// An instance's record.
    private struct Record {
        var listing: InstanceListing
        var setup: SetupDocument
        var hasRegistry = false
        /// What a plan finds in its storage.
        var stored: StoredData = .empty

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
                hasKernel: listing.components[.kernel] == true, hasStorage: listing.components[.storage] == true, stored: stored
            )
        }
    }

    /// A run of another farcast, which this one knows from the listing alone.
    private struct Other {
        var command: PlanCommand
        var looks: Int
    }

    private struct Planned: Hashable {
        var command: PlanCommand
        var name: String
    }

    private let course: InstallCourse
    private let pace: Double
    private let now: Date
    private var pending: [String: Pending] = [:]
    private var records: [String: Record] = [:]
    /// Where the storage of an instance stands, where it is not simply open.
    private var storage: [String: StorageState] = [:]
    /// The digest of the plan last given for each, which is the one a
    /// confirm takes.
    private var planned: [Planned: String] = [:]
    /// The install the course's trouble met, and whether it has passed.
    private var troubled: String?
    private var isTroubleOver = false
    /// What another farcast is doing, by name, and how many looks find it at
    /// work still.
    private var others: [String: Other] = [:]
    /// Those it was met on once: the next yes under the name is taken.
    private var metAnother: Set<String> = []
    private var drawnNames = 0
    private var drawnSetups = 0
    private var drawnPlaces = 0
    /// The copies of storage keys that it says it made, by their paths. It
    /// makes no file.
    private var copies: Set<String> = []

    /// `pace` scales every wait: 1 is a pace to watch, 0 does not wait.
    public init(course: InstallCourse = .smooth, pace: Double = 1, now: Date = .now) {
        self.course = course
        self.pace = pace
        self.now = now
        let begun: ([Pending], [Record]) = switch course {
        case .unfinishedInstalls: (Self.unfinishedPending(now), Self.unfinishedRecords())
        case .madeElsewhere: (Self.besideRecords(now), Self.recordsMadeElsewhere())
        case .copyPlaceTaken, .copyFails: ([], [Self.storing(.empty)])
        case .dataStored: ([], [Self.storing(.holdsData)])
        case .dataUncounted: ([], [Self.storing(.notCounted(.readerFailed))])
        case .dataFoundLate: ([], [Self.storing(.empty)])
        case .anotherAtWork: ([Self.verified(Self.busy, now)], [Self.storing(.empty)])
        default: ([], [])
        }
        for entry in begun.0 { pending[entry.listing.name] = entry }
        for record in begun.1 { records[record.listing.name] = record }
        // As a FarCast finds it that is opened again while the install it
        // began goes on.
        if course == .anotherAtWork {
            others[Self.busy] = Other(command: .install, looks: 2)
            metAnother = [Self.busy]
        }
    }

    /// Of `secret` it looks only whether there is one: nothing here locks
    /// anything with it.
    public func run(_ command: InstallCommand, secret: Passphrase?, progress: @escaping @Sendable (InstallProgress) -> Void) async -> InstallReply {
        do throws(InstallFailure) {
            switch command {
            case .listing:
                await pause(0.3)
                return .listing(look())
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
                try await verify(name, line, voice("install", progress))
                return .verified
            case .plan(let command, let name):
                await pause(command == .abandon ? 0.4 : 1.5)
                return .plan(try plan(command, name))
            case .confirm(let command, let name, let digest):
                return try await confirm(command, name, digest, voice(command.isRelease ? "release" : "install", progress))
            case .storage(let name):
                await pause(1.5)
                return .storage(try lookAtStorage(of: name))
            case .copyKeys(let name, let path):
                await pause(1)
                try copyKeys(of: name, to: path, isLocked: secret != nil)
                return .copied(path: path)
            }
        } catch {
            return .failed(error)
        }
    }

    private func voice(_ command: String, _ say: @escaping @Sendable (InstallProgress) -> Void) -> ScriptedVoice {
        ScriptedVoice(command: command, pace: pace, say: say)
    }

    // MARK: - This Mac's files

    private func look() -> InstallListing {
        for (name, other) in others where other.looks == 0 {
            others[name] = nil
            finish(other.command, name)
        }
        for name in others.keys { others[name]?.looks -= 1 }
        return InstallListing(
            instances: records.values.map(\.listing).sorted { $0.name < $1.name }.map { listed in
                var listed = listed
                listed.busy = others[listed.name] != nil
                return listed
            },
            pending: pending.values.map(\.listing).sorted { $0.name < $1.name }.map { listed in
                var listed = listed
                listed.busy = others[listed.name] != nil
                return listed
            }
        )
    }

    /// What another farcast came to, which it did without this one.
    private func finish(_ command: PlanCommand, _ name: String) {
        switch command {
        case .install:
            guard let setup = pending[name]?.setup ?? records[name]?.setup else { return }
            pending[name] = nil
            records[name] = Self.record(setup, .running, components: Set(SystemRole.allCases), reader: .granted)
        case .abandon: pending[name] = nil
        case .release: (pending[name], records[name], storage[name]) = (nil, nil, nil)
        }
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
        if let begun = pending[inputs.name], begun.listing.kind == .install {
            // It keeps its own values, and is shown again for the same ones.
            // For any other farcast calls it a use it was not made for.
            guard let setup = begun.setup, Self.isFor(inputs, setup) else {
                throw InstallFailure(kind: .usage, message: "The install named \(inputs.name) was begun with other choices.")
            }
            return try show(inputs.name)
        }
        if check.name == .taken {
            throw InstallFailure(kind: .nameTaken, message: "The name \(inputs.name) is already taken on this Mac.")
        }
        // The app checks its form first, so farcast refuses this as a use
        // it was not made for.
        guard check.isAccepted, inputs.costLimitCents > 0 else {
            throw InstallFailure(kind: .usage, message: "The install's inputs are not ones farcast takes.")
        }
        drawnSetups += 1
        let setup = InstallFixtures.setup(for: inputs, number: drawnSetups)
        pending[inputs.name] = Pending(
            listing: PendingInstall(name: inputs.name, kind: .install, state: .setupShown, since: now, ageDays: 0), setup: setup
        )
        return setup
    }

    /// Whether `setup` is of the choices `inputs` makes.
    private static func isFor(_ inputs: InstallInputs, _ setup: SetupDocument) -> Bool {
        let isItsProject = switch inputs.project {
        case .new: setup.origin == .setup
        case .existing(let project): setup.origin == .given && setup.project == project
        }
        return isItsProject && setup.region == inputs.region && setup.costLimitCents == inputs.costLimitCents
    }

    private func show(_ name: String) throws(InstallFailure) -> SetupDocument {
        let (entry, setup) = try pendingInstall(name)
        if pending[name]?.isUnshowable == true {
            throw InstallFailure(kind: .installState, message: "The setup of \(name) was never finished, so it cannot be shown. Only removing it is left.")
        }
        if entry.state == .keysMade { pending[name]?.listing.state = .setupShown }
        return setup
    }

    private func pendingInstall(_ name: String) throws(InstallFailure) -> (PendingInstall, SetupDocument) {
        guard let entry = pending[name] else {
            throw InstallFailure(kind: .notFound, message: "No install named \(name) is on this Mac.")
        }
        guard entry.listing.kind == .install, let setup = entry.setup else {
            throw InstallFailure(kind: .installState, message: "No install named \(name) can go on from here.")
        }
        return (entry.listing, setup)
    }

    // MARK: - The provider

    private func verify(_ name: String, _ line: String?, _ voice: ScriptedVoice) async throws(InstallFailure) {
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

        let isSlow = meets(.slowCertificates, name), neverSettles = meets(.neverSettles, name) && !isTroubleOver
        let tokens = ScriptedStep(.verifyTokens, nil, isSlow || neverSettles ? 10 : 1.5, tries: neverSettles ? 5 : isSlow ? 4 : 0, retryIn: 5, bound: 600)
        await voice.play(tokens, stops: neverSettles)
        if neverSettles {
            isTroubleOver = true
            throw InstallFailure(kind: .timeout, message: "Google still refused this Mac's certificates after 10 minutes.")
        }
        let isAnother = meets(.anotherSetup, name)
        await voice.play(ScriptedStep(.verifyReadBack, nil, isSlow ? 5 : 1.5, tries: isSlow ? 2 : 0, retryIn: 5, bound: 600), stops: isAnother)
        if isAnother {
            throw InstallFailure(kind: .setupMismatch, message: "Google holds another setup under this install's IDs than the one this Mac made.")
        }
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
            // As farcast tells them apart: an install that became an instance
            // is no pending install any more, and one half way there is both.
            guard let entry = pending[name] else {
                throw InstallFailure(kind: .notFound, message: "No pending install named \(name) is on this Mac. Nothing was removed.")
            }
            guard records[name] == nil else {
                throw InstallFailure(kind: .installState, message: "\(name) is recorded on this Mac as an instance, which is released and not abandoned. Nothing was removed.")
            }
            guard entry.listing.kind == .install || entry.listing.problem?.kind == .pendingUnrecorded else {
                throw InstallFailure(kind: .installState, message: "\(name) is a device being added, and no pending install. Nothing was removed.")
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
            return InstallFixtures.plan(command, for: record.setup, extent: isHandOff(name) ? .init(cluster: .neverAsked) : record.extent)
        }
    }

    /// An install that stopped as it was handed over to its record: it asked
    /// for no cluster yet.
    private func isHandOff(_ name: String) -> Bool {
        InstallStanding(entry: pending[name]?.listing, record: records[name]?.listing).isHandOff
    }

    /// An install that did not finish: the cluster it left becomes this
    /// instance's once it is ready, and never when it failed; and the parts
    /// one that runs has not got yet are put on it.
    private func resumePlan(_ record: Record) throws(InstallFailure) -> PlanDocument {
        let name = record.listing.name
        if isHandOff(name) { return InstallFixtures.plan(.install, for: record.setup) }
        guard record.listing.status != .deleting else {
            throw InstallFailure(kind: .nameTaken, message: "\(name) exists already, and is being removed.")
        }
        guard InstallResume(record.listing) != .done else {
            throw InstallFailure(kind: .nameTaken, message: "\(name) exists already, and no part of it is missing.")
        }
        let block: InstallFailure? = switch InstallResume(record.listing) {
        case .explain(.anotherRoute):
            InstallFailure(kind: .installState, message: "\(name) was made with a key that Google made, and is finished by farcast's own commands.")
        case .explain(.keysElsewhere):
            InstallFailure(kind: .credentialMissing, message: "The keys of \(name) are not on this Mac.")
        case _ where record.listing.status == .error:
            InstallFailure(kind: .clusterFailed, message: "The cluster reads in an error state at Google. It cannot be finished, only released.")
        default: nil
        }
        return InstallFixtures.plan(.install, for: record.setup, extent: record.extent, blocks: [block].compactMap(\.self))
    }

    /// What `farcast world` would have of the storage of `name`. A storage
    /// that was late is up by the second look and locked, since no run opened
    /// it; and one that is locked is open by the next, as if the operator had
    /// opened it in a terminal meanwhile.
    private func lookAtStorage(of name: String) throws(InstallFailure) -> StorageState {
        _ = try record(name)
        guard has(.storage, name) else { return .unknown }
        let found = storage[name] ?? .open
        storage[name] = found == .starting ? .locked : .open
        return found
    }

    private func record(_ name: String) throws(InstallFailure) -> Record {
        guard let record = records[name] else {
            throw InstallFailure(kind: .notFound, message: "No instance named \(name) is on this Mac.")
        }
        return record
    }

    // MARK: - The copy of the storage keys

    /// Where the operator would put a copy, since no panel asks here: in one
    /// folder and then in another, as this made-up Mac has them.
    public func choosePlace(_ suggested: String) -> KeyCopyPlace {
        let folder = drawnPlaces.isMultiple(of: 2) ? "Documents" : "Desktop", path = "\(InstallFixtureProbe.home)/\(folder)/\(suggested)"
        drawnPlaces += 1
        if course == .copyPlaceTaken, drawnPlaces == 1 { copies.insert(path) }
        return KeyCopyPlace(lookingAt: path, probe: InstallFixtureProbe(files: copies))
    }

    private func copyKeys(of name: String, to path: String, isLocked: Bool) throws(InstallFailure) {
        guard isLocked else { throw InstallFailure(kind: .usage, message: "A copy of the storage keys needs a passphrase.") }
        guard has(.storage, name) else { throw InstallFailure(kind: .notFound, message: "This Mac holds no storage keys of \(name).") }
        guard !copies.contains(path) else { throw InstallFailure(kind: .internal, message: "\(path) already exists; refusing to overwrite it") }
        if passes(.copyFails, name) {
            throw InstallFailure(
                kind: .internal,
                message: "the copy of the storage keys could not be written whole to \(path) (no space left on device), and what was written of it is removed: "
                    + "make room there, or choose another place, and export again"
            )
        }
        copies.insert(path)
    }

    // MARK: - Confirms

    private func confirm(_ command: PlanCommand, _ name: String, _ digest: String, _ voice: ScriptedVoice) async throws(InstallFailure) -> InstallReply {
        // Before it reads anything, as farcast does.
        if course == .anotherAtWork, metAnother.insert(name).inserted { others[name] = Other(command: command, looks: 1) }
        if others[name] != nil {
            throw InstallFailure(kind: .runInProgress, message: "Another farcast is still working on \(name), so this one did nothing for it.")
        }
        // An abandon checks its plan too, and says nothing of it.
        if command != .abandon { voice.begin(InstallFixtures.planCheck) }
        await voice.pause(InstallFixtures.planCheck.seconds)
        if command == .install, meets(.planChanges, name) { isTroubleOver = true }
        // It plans once more before it does anything, and reads Google for
        // that. The step has no end then.
        if command == .install, passes(.refusedAtOnce, name) {
            throw InstallFailure(kind: .clusterUnreachable, message: "Google could not be reached, so the plan could not be made again. Nothing was done.")
        }
        let plan = try facts(command, name)
        guard planned[Planned(command: command, name: name)] == digest, plan.digest == digest else {
            throw InstallFailure(kind: .planChanged, message: "Something this plan is about has changed since it was made. Nothing was done.")
        }
        if let block = plan.blocks.first { throw block }
        if command != .abandon { voice.end(InstallFixtures.planCheck) }
        planned = planned.filter { $0.key.name != name }
        switch command {
        case .install:
            try await install(name, voice)
            let stands: ResultDocument.Part.State = switch storage[name] {
            case .starting: .starting
            case .locked: .sealed
            case .open, .unknown, nil: .up
            }
            return .installed(InstallFixtures.result(try record(name).setup, storage: stands))
        case .abandon:
            if passes(.removalStops, name) {
                throw InstallFailure(kind: .internal, message: "Not every key of \(name) could be erased, so what this Mac holds of it stays.")
            }
            pending[name] = nil
            if passes(.removalUnheard, name) { throw Self.unheard }
            return .abandoned(AbandonDocument(name: name, teardown: plan.teardown ?? .notRecorded, mayLeaveThePool: plan.mayLeaveThePool))
        case .release(let deletesData):
            let record = try record(name), isHandOff = isHandOff(name)
            // Counted once more before anything is deleted, by the one who
            // may: a release that keeps the data ends there.
            if !deletesData, case .notCounted = record.stored { throw Self.holdsData(name) }
            records[name]?.listing.status = .deleting
            let steps = isHandOff ? InstallFixtures.releasingHandOff : InstallFixtures.releasing(hasBucket: record.extent.hasStorage)
            // And again just before the storage itself would go.
            if !deletesData, record.extent.hasStorage, meets(.dataFoundLate, name) {
                await voice.play(Array(steps.prefix(2)))
                records[name]?.stored = .holdsData
                throw Self.holdsData(name)
            }
            if !isHandOff, passes(.removalStops, name) {
                await voice.play(steps[0])
                await voice.play(steps[1], stops: true)
                throw InstallFailure(kind: .timeout, message: "The cluster is deleted. The image registry did not answer in time, and is still there.")
            }
            await voice.play(steps)
            records[name] = nil
            storage[name] = nil
            if isHandOff { pending[name] = nil }
            if passes(.removalUnheard, name) { throw Self.unheard }
            let hadData = deletesData && record.stored != .empty
            return .released(InstallFixtures.released(record.setup, hadCluster: !isHandOff, deletedObjects: hadData ? 12 : 0, now: now))
        }
    }

    /// A release that keeps the data met some.
    private static func holdsData(_ name: String) -> InstallFailure {
        InstallFailure(kind: .bucketHoldsData, message: "The storage of \(name) holds data, and nobody said that it may be deleted.")
    }

    /// What the app says itself where farcast's answer does not arrive whole.
    private static let unheard = InstallFailure(kind: .answerUnread, message: "farcast ended, and its answer could not be read.")

    /// What one yes does: the cluster, unless it runs already, and then each
    /// part the instance has not got, the storage's opening last.
    private func install(_ name: String, _ voice: ScriptedVoice) async throws(InstallFailure) {
        switch records[name]?.listing.status {
        case .running, .unreachable:
            await voice.play([InstallFixtures.writerOpen, InstallFixtures.health])
            if has(.boundary, name) { await voice.play(InstallFixtures.tunnelAnswers) }
        case nil, .provisioning, .error, .deleting, .unknown: try await create(name, voice)
        }
        if !has(.boundary, name) {
            await voice.play(InstallFixtures.fatline)
            records[name]?.listing.components[.boundary] = true
            records[name]?.listing.components[.monitor] = true
        }
        if records[name]?.listing.reader != .granted {
            await voice.play(InstallFixtures.reader)
            records[name]?.listing.reader = .granted
        }
        if !has(.kernel, name) {
            if passes(.kernelStalls, name) {
                await voice.play(Array(InstallFixtures.kernel.dropLast()))
                await voice.play(InstallFixtures.kernel[InstallFixtures.kernel.count - 1], stops: true)
                throw InstallFailure(kind: .rolloutStalled, message: "TechnoCore was put on the cluster and was not ready in time. The run went no further.")
            }
            await voice.play(InstallFixtures.kernel)
            records[name]?.listing.components[.kernel] = true
        }
        if !has(.storage, name) { try await startStorage(name, voice) }
    }

    private func has(_ part: SystemRole, _ name: String) -> Bool { records[name]?.listing.components[part] == true }

    private func create(_ name: String, _ voice: ScriptedVoice) async throws(InstallFailure) {
        // A create gone on with was handed off before, and its cluster is
        // this instance's own: farcast says nothing of having found it.
        let isResumed = records[name] != nil
        if let setup = pending[name]?.setup {
            await voice.play(InstallFixtures.handOff)
            pending[name] = nil
            records[name] = Self.record(setup, .provisioning)
        }
        await voice.play([InstallFixtures.writerOpen, InstallFixtures.clusterCreate])
        let isUnfinished = !isResumed && meets(.createUnfinished, name), fails = !isResumed && meets(.createFails, name)
        await voice.play(InstallFixtures.clusterWait, stops: isUnfinished || fails)
        if isUnfinished {
            throw InstallFailure(
                kind: .createUnfinished,
                message: "The cluster was not ready after 30 minutes. Google may still finish it, and bills it from the moment it was created."
            )
        }
        if fails {
            records[name]?.listing.status = .error
            // farcast has no kind for a create that Google fails. The next
            // plan finds the cluster as it is, and is blocked by it.
            throw InstallFailure(kind: .internal, message: "Google could not finish the cluster. It may be there all the same, and bill.")
        }
        await voice.play(InstallFixtures.registry)
        records[name]?.hasRegistry = true
        let isUnreachable = meets(.clusterUnreachable, name)
        await voice.play(InstallFixtures.health, stops: isUnreachable)
        if isUnreachable {
            records[name]?.listing.status = .unreachable
            throw InstallFailure(kind: .clusterUnreachable, message: "The cluster is made and bills, and did not answer yet.")
        }
        records[name]?.listing.status = .running
    }

    /// The last part, and the opening of what it stores. One that is late is
    /// made all the same: farcast opens nothing that it did not see answer,
    /// and the install is done.
    private func startStorage(_ name: String, _ voice: ScriptedVoice) async throws(InstallFailure) {
        await voice.play(InstallFixtures.storage)
        records[name]?.listing.components[.storage] = true
        await voice.play(InstallFixtures.readersStorage)
        if meets(.storageLate, name) {
            await voice.play(ScriptedStep(.storageWait, .dataSphere, 10, tries: 5, retryIn: 10, bound: 900), stops: true)
            voice.warn(.rolloutUnfinished, .dataSphere)
            storage[name] = .starting
            return
        }
        await voice.play(InstallFixtures.storageWait)
        let isLocked = meets(.storageLocked, name), isUnheard = passes(.openingStops, name)
        await voice.play(InstallFixtures.storageUnseal, stops: isLocked || isUnheard)
        guard isLocked || isUnheard else { return }
        storage[name] = .locked
        if isUnheard { throw Self.unheard }
        voice.warn(.storageNotOpened, .dataSphere)
    }

    // MARK: - The course

    /// Whether `trouble` is this course's and `name` is the install it met.
    private func meets(_ trouble: InstallCourse, _ name: String) -> Bool {
        guard course == trouble else { return false }
        if troubled == nil { troubled = name }
        return troubled == name
    }

    /// Whether `trouble` meets `name` now, which it does once.
    private func passes(_ trouble: InstallCourse, _ name: String) -> Bool {
        guard meets(trouble, name), !isTroubleOver else { return false }
        isTroubleOver = true
        return true
    }

    private func pause(_ seconds: Double) async {
        guard pace > 0 else { return }
        try? await Task.sleep(for: .seconds(seconds * pace))
    }

    // MARK: - Installs already begun

    private static func record(
        _ setup: SetupDocument, _ status: Instance.Status, components: Set<SystemRole> = [], reader: ReaderState = .notGranted,
        identity: InstanceIdentity = InstanceIdentity(readerRoute: .certificate, writerRoute: .certificate, roles: [.reader, .writer], anchor: .ok),
        clusterAsked: Bool = true
    ) -> Record {
        Record(
            listing: InstanceListing(
                name: setup.name, status: status, cloudLogging: .systemOnly, recordedLimitCents: setup.costLimitCents,
                components: Dictionary(uniqueKeysWithValues: SystemRole.allCases.map { ($0, components.contains($0)) }),
                reader: reader,
                identity: identity,
                clusterAsked: clusterAsked
            ),
            setup: setup,
            hasRegistry: status == .running
        )
    }

    /// One in each state an install can stop in, one of them handed over to
    /// its record already, one whose setup cannot be shown, a week-old one,
    /// one whose file cannot be read, one whose file is gone, and a device
    /// add.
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
        var unshowable = install("early-robin", 106, .keysMade, days: 4)
        unshowable.isUnshowable = true
        return [
            install("copper-kettle", 101, .keysMade, days: 0),
            unshowable,
            install(handedOver, 107, .verified, days: 5),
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

    /// The install that another farcast is at work on from the start.
    private static let busy = "quiet-harvest"

    /// One that Google accepted, and that waits for its yes.
    private static func verified(_ name: String, _ now: Date) -> Pending {
        let inputs = InstallInputs(cloud: .google, name: name, project: .new, region: "europe-west4", costLimitCents: 20_000)
        return Pending(
            listing: PendingInstall(name: name, kind: .install, state: .verified, since: now, ageDays: 0), setup: InstallFixtures.setup(for: inputs, number: 108)
        )
    }

    private static func broken(_ name: String, _ kind: SectionProblem.Kind, _ message: String) -> Pending {
        Pending(listing: PendingInstall(name: name, problem: SectionProblem(section: .record, kind: kind, message: message)))
    }

    /// A FarCast with nothing left to install, whose storage a plan finds so.
    private static func storing(_ stored: StoredData) -> Record {
        let inputs = InstallInputs(cloud: .google, name: "steady-anchor", project: .new, region: "us-east4", costLimitCents: 40_000)
        var record = record(InstallFixtures.setup(for: inputs, number: 204), .running, components: Set(SystemRole.allCases), reader: .granted)
        record.stored = stored
        return record
    }

    /// The one held both ways: farcast stopped between its record and the
    /// end of its pending install.
    private static let handedOver = "tin-lantern"

    /// One the create left unfinished, one whose cluster failed, one with
    /// half its parts, one with nothing left to do, and the one handed over.
    private static func unfinishedRecords() -> [Record] {
        func setup(_ name: String, _ number: Int, limit: Int) -> SetupDocument {
            InstallFixtures.setup(for: InstallInputs(cloud: .google, name: name, project: .new, region: "us-east4", costLimitCents: limit), number: number)
        }
        return [
            record(setup("patient-otter", 201, limit: 20_000), .provisioning),
            record(setup("broken-wheel", 202, limit: 10_000), .error),
            record(setup("half-moon", 203, limit: 20_000), .running, components: [.boundary, .monitor]),
            record(setup("steady-anchor", 204, limit: 40_000), .running, components: Set(SystemRole.allCases), reader: .granted),
            record(InstallFixtures.setup(
                for: InstallInputs(cloud: .google, name: handedOver, project: .new, region: "europe-west4", costLimitCents: 20_000), number: 107
            ), .provisioning, clusterAsked: false),
        ]
    }

    /// A device being added to a FarCast that lacks parts, and an entry that
    /// nobody can read beside one that is whole. Neither hides the FarCast.
    private static func besideRecords(_ now: Date) -> [Pending] {
        [
            Pending(listing: PendingInstall(
                name: "north-window", kind: .deviceAdd, state: .setupShown, since: now.addingTimeInterval(-86_400), ageDays: 1
            )),
            broken("paper-boat", .recordUnreadable, "its pending.yaml could not be read"),
        ]
    }

    /// One whose changes are made with a key that Google made, one whose keys
    /// are on another Mac, and the two of `besideRecords`.
    private static func recordsMadeElsewhere() -> [Record] {
        func setup(_ name: String, _ number: Int) -> SetupDocument {
            InstallFixtures.setup(for: InstallInputs(cloud: .google, name: name, project: .new, region: "europe-west4", costLimitCents: 20_000), number: number)
        }
        return [
            record(
                setup("amber-mill", 301), .running, components: [.boundary, .monitor],
                identity: InstanceIdentity(readerRoute: .noRoute, writerRoute: .googleMadeKey, roles: [.writer], anchor: .noAnchor)
            ),
            record(
                setup("silent-harbor", 302), .running, components: [.boundary, .monitor],
                identity: InstanceIdentity(readerRoute: .certificate, writerRoute: .certificate, anchor: .noAnchor)
            ),
            record(setup("north-window", 303), .running, components: [.boundary, .monitor]),
            record(setup("paper-boat", 304), .running, components: Set(SystemRole.allCases), reader: .granted),
        ]
    }
}
