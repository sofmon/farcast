import Foundation

/// Runs the install wizard's steps with the operator's own `farcast`, at the
/// path they confirmed in Settings, through an executor the app supplies (ADR
/// 0021 decision 9, amended 2026-12-25;
/// docs/design/install-wizard-design.md §6).
///
/// It is the last to look before a line runs that may cost money or destroy
/// data, so it holds its rules whatever a screen or the flow asks for:
///
/// - It runs the lines of `CLICommand` and no other, and each `InstallCommand`
///   becomes exactly one of them.
/// - Before a line that names something or writes it runs `version` and
///   `instances`, and the line names only what that listing or the last offer
///   has for it (`CLINames`).
/// - It goes by nothing that a farcast of another commit than the app's says:
///   not before the line, and not in the document that the line prints.
/// - It confirms only the newest plan that farcast printed to it, and once
///   (`CLIPlans`), and asks for a release that deletes data only where farcast
///   found some.
/// - It gives a passphrase to the copy of the storage keys alone, on stdin, and
///   begins no copy without one, or at a place where something is.
/// - One write at a time. A second is refused at once. A read waits until the
///   write is over, and a write until the reads before it are, so that nothing
///   is read while it changes.
/// - A read is stopped when its task is cancelled, and a write is not
///   (`RunRules`).
/// - No message and no description of its repeats a digest, a setup's line or a
///   passphrase (`CLIWithheld`).
///
/// It never retries, and keeps nothing on disk.
public actor CLIOperator: InstallRunner {
    private let gate: CLIGate
    private let deadlines: CLIDeadlines

    /// farcast's last offer: the regions an install may be in, and whether it
    /// can install at all.
    private var offer: InstallOffer?
    private var plans = CLIPlans()

    /// A write is under way, or waits for the reads before it. It is set
    /// before anything is awaited, since every `await` lets the next call in.
    private var isWriting = false
    private var reads = 0
    private var writer: CheckedContinuation<Void, Never>?
    /// The reads that wait for the write to end.
    private var readers: [Int: CheckedContinuation<Bool, Never>] = [:]
    private var tickets = 0

    /// This Mac may hold nothing yet, so the configuration directory may be
    /// one that farcast is still to make. That is so for the wizard alone.
    public init(
        settings: CLISettings,
        appCommit: String?,
        parentEnvironment: [String: String],
        executor: any Executor,
        probe: any FileProbe,
        bundlePath: String,
        deadlines: CLIDeadlines = CLIDeadlines()
    ) {
        gate = CLIGate(
            settings: settings, appCommit: appCommit, parentEnvironment: parentEnvironment, executor: executor,
            probe: probe, bundlePath: bundlePath, directoryMayBeNew: true
        )
        self.deadlines = deadlines
    }

    /// `secret` is for the copy of the storage keys, and is looked at for no
    /// other run. It is kept nowhere.
    public func run(
        _ command: InstallCommand, secret: Passphrase?, progress: @escaping @Sendable (InstallProgress) -> Void
    ) async -> InstallReply {
        do throws(InstallFailure) {
            guard let line = CLICommand(command) else {
                throw InstallFailure(kind: .usage, message: "farcast has no way to install on that cloud, so nothing was run")
            }
            let input = try Self.input(of: command, secret)
            let withheld = CLIWithheld(line, handedTo: command, secret)
            guard line.kind.isWrite else {
                guard await beginRead() else { throw Self.letGo }
                defer { endRead() }
                return try await answer(command, line, input, withheld, progress)
            }
            guard !isWriting else { throw Self.busy }
            isWriting = true
            defer { endWrite() }
            // Before the first await, so that no second try finds it.
            try remember(command)
            await readsToEnd()
            return try await answer(command, line, input, withheld, progress)
        } catch {
            return .failed(error)
        }
    }

    /// What a write changes of the plans before it begins.
    private func remember(_ command: InstallCommand) throws(InstallFailure) {
        switch command {
        case .plan(let planned, let name): try plans.begin(planned, name)
        case .confirm(let planned, let name, let digest): try plans.spend(digest, of: planned, name)
        case .listing, .offer, .check, .setup, .show, .verify, .storage, .copyKeys: break
        }
    }

    // MARK: - A run

    /// What goes on farcast's stdin and into no argument: the line of a setup,
    /// or the passphrase of a copy of the storage keys.
    private static func input(of command: InstallCommand, _ secret: Passphrase?) throws(InstallFailure) -> StandardInput? {
        switch command {
        case .verify(_, let line?):
            guard let input = StandardInput(line) else {
                throw InstallFailure(kind: .lineRefused, message: "That is longer than any line a setup prints, so farcast was not given it")
            }
            return input
        case .copyKeys:
            guard let secret else {
                throw InstallFailure(kind: .usage, message: "A copy of the storage keys takes a passphrase, and none was given, so nothing was run")
            }
            return StandardInput(secret)
        case .verify, .listing, .offer, .check, .setup, .show, .plan, .confirm, .storage: return nil
        }
    }

    /// The place of a copy as it is just before the line: something may have
    /// come there since it was chosen. farcast's own refusal to write over a
    /// file stands behind this one, and is the one that holds.
    private func look(at path: String) throws(InstallFailure) {
        let why = switch KeyCopyPlace(lookingAt: path, probe: gate.probe).verdict {
        case .free: ""
        case .taken: "Something is at that place by now, and FarCast writes over nothing"
        case .noFolder: "The folder of that place is not there any more"
        case .notAPath: "That is no place for a file"
        }
        guard why.isEmpty else { throw InstallFailure(kind: .notStarted, message: "\(why), so farcast was not begun") }
    }

    private func answer(
        _ command: InstallCommand, _ line: CLICommand, _ input: StandardInput?, _ withheld: CLIWithheld,
        _ progress: @escaping @Sendable (InstallProgress) -> Void
    ) async throws(InstallFailure) -> InstallReply {
        let pass: CLIGate.Pass
        do { pass = try gate.pass() } catch { throw stopped(error, isOfTheLine: false) }
        if case .listing = command {
            let listing = try await list(pass, isOfTheLine: true)
            return .listing(InstallListing(instances: listing.instances, pending: listing.pending))
        }
        // An offer names nothing and writes nothing: its own document says
        // which farcast it is of.
        if line.names != .nothing {
            let listing = try await list(pass, isOfTheLine: false)
            if let refusal = CLINames(listing, offer: offer).refusal(line.names) { throw refusal }
        }
        if case .copyKeys(_, let path) = command { try look(at: path) }
        if let name = line.names.name { plans.turn(to: name) }

        // Before the start and never after it: a quit between the two takes
        // farcast for begun that is not, and never the other way round.
        if line.kind == .confirm { progress(.begun) }

        // Whether farcast told a step of the run. Its lines come from any
        // thread, so the word of it goes through a stream.
        let (steps, begun) = AsyncStream.makeStream(of: Void.self, bufferingPolicy: .bufferingNewest(1))
        let deadline = deadlines.deadline(of: line)
        let result = await gate.execute(line, pass, timeout: deadline, input: input) { said in
            switch CLIDocuments.progress(said) {
            case .event(let event):
                begun.yield()
                progress(.event(event))
            case .warning(let warning): progress(.warning(warning))
            case .unknown, .text: break
            }
        }
        begun.finish()
        // It has ended, so nothing is waited for here, and what it holds comes
        // out also in a task that was cancelled.
        var hasBegun = false
        for await _ in steps { hasBegun = true }

        do throws(InstallFailure) {
            try refuse(result, of: command, line, deadline, hasBegun, withheld)
            let reply = try read(result.stdout, of: command, pass, withheld)
            keep(reply)
            return reply
        } catch {
            if case .confirm(let planned, let name, _) = command { plans.refuse(planned, name, error.kind) }
            throw error
        }
    }

    /// What this Mac holds now, and with it an end to every plan of what is
    /// there no more.
    private func list(_ pass: CLIGate.Pass, isOfTheLine: Bool) async throws(InstallFailure) -> CLIListing {
        do {
            let listing = try await gate.listing(pass, version: deadlines.version, instances: deadlines.instances)
            plans.hold(to: CLINames(listing, offer: offer))
            return listing
        } catch {
            throw stopped(error, isOfTheLine: isOfTheLine)
        }
    }

    /// What a farcast of another commit offered and planned is nothing to go
    /// by any more.
    private func stopped(_ stop: CLIStop, isOfTheLine: Bool) -> InstallFailure {
        let failure = stop.installFailure(isOfTheLine: isOfTheLine)
        if failure.kind == .otherCommit {
            offer = nil
            plans.clear()
        }
        return failure
    }

    // MARK: - What came of it

    /// Every end of a run that has no document to read. farcast's own refusal
    /// is looked for first, whatever else came: it stands on the last line,
    /// also behind a document (`CLIDocuments.installFailure`).
    private func refuse(
        _ result: ExecutionResult, of command: InstallCommand, _ line: CLICommand, _ deadline: Duration?, _ hasBegun: Bool, _ withheld: CLIWithheld
    ) throws(InstallFailure) {
        if var refusal = CLIDocuments.installFailure(result.stdout) {
            refusal.message = withheld.from(refusal.message)
            if !CLIDocuments.isRefusalAlone(result.stdout) { refusal.answer = Self.unread(result.stdout, of: command) }
            throw refusal
        }
        if let ending = gate.ending(result, of: line, deadline, hasBegun: hasBegun, quoting: withheld.from) {
            throw InstallFailure(kind: ending.kind, message: ending.message, answer: Self.unread(result.stdout, of: command))
        }
        guard !result.isOutputCut else {
            throw InstallFailure(
                kind: .answerUnread, message: "farcast \(line.label) ended well, and not all that it printed arrived",
                answer: Self.unread(result.stdout, of: command)
            )
        }
    }

    /// Only what a confirm printed is worth keeping where it cannot be read:
    /// farcast prints anything else again.
    private static func unread(_ stdout: Data, of command: InstallCommand) -> UnreadAnswer? {
        guard case .confirm = command else { return nil }
        return UnreadAnswer(stdout)
    }

    /// The document of a run that ended well, by the farcast that is to have
    /// written it.
    private func read(_ stdout: Data, of command: InstallCommand, _ pass: CLIGate.Pass, _ withheld: CLIWithheld) throws(InstallFailure) -> InstallReply {
        do {
            let (reply, stamp) = try Self.document(stdout, of: command)
            try gate.check(stamp, pass)
            return reply
        } catch {
            var failure = stopped(error, isOfTheLine: true)
            failure.answer = Self.unread(stdout, of: command)
            if case .confirm = command, failure.kind == .otherCommit { failure.message += ". It may have done what was asked all the same" }
            if case .copyKeys = command {
                // It ended well, by its own word, so a file may be there: what
                // is not known is whether it is the copy.
                failure = InstallFailure(kind: .answerUnread, message: withheld.from(failure.message))
            }
            throw failure
        }
    }

    private static func document(_ stdout: Data, of command: InstallCommand) throws(CLIStop) -> (InstallReply, CLIStamp) {
        func of<Document>(_ read: CLIStamped<Document>, _ reply: (Document) -> InstallReply) -> (InstallReply, CLIStamp) {
            (reply(read.document), read.stamp)
        }
        do throws(ReadFailure) {
            switch command {
            case .listing:
                let listing = try CLIDocuments.instances(stdout)
                return (.listing(InstallListing(instances: listing.instances, pending: listing.pending)), listing.stamp)
            case .offer: return of(try CLIDocuments.offer(stdout), InstallReply.offer)
            case .check(let inputs): return of(try CLIDocuments.check(stdout, of: inputs), InstallReply.checked)
            case .setup(let inputs): return of(try CLIDocuments.setup(stdout, for: inputs.name), InstallReply.setup)
            case .show(let name): return of(try CLIDocuments.setup(stdout, for: name), InstallReply.setup)
            case .verify(let name, _): return (.verified, try CLIDocuments.verified(stdout, of: name))
            case .plan(let planned, let name): return of(try CLIDocuments.plan(stdout, of: planned, for: name), InstallReply.plan)
            case .confirm(.install, let name, _): return of(try CLIDocuments.result(stdout, of: name), InstallReply.installed)
            case .confirm(.abandon, let name, _): return of(try CLIDocuments.abandon(stdout, of: name), InstallReply.abandoned)
            case .confirm(.release, let name, _): return of(try CLIDocuments.release(stdout, of: name), InstallReply.released)
            case .storage(let name):
                let read = try CLIDocuments.world(stdout, asReadOf: name)
                return (.storage(StorageState(read.world, of: name)), read.stamp)
            case .copyKeys(let name, let path):
                let copy = try CLIDocuments.keyCopy(stdout, of: name)
                guard copy.document == path else { throw ReadFailure(kind: .internal, message: KeyCopy.elsewhere(copy.document, than: path).message) }
                return (.copied(path: path), copy.stamp)
            }
        } catch {
            throw .unread(error)
        }
    }

    /// What the next lines are held to.
    private func keep(_ reply: InstallReply) {
        switch reply {
        case .offer(let offer): self.offer = offer
        case .plan(let plan): plans.take(plan)
        case .listing, .checked, .setup, .verified, .installed, .abandoned, .released, .storage, .copied, .failed: break
        }
    }

    // MARK: - One at a time

    private static let busy = InstallFailure(
        kind: .runInProgress, message: "FarCast has another run of farcast under way that changes something, so this one was not begun"
    )
    private static let letGo = InstallFailure(kind: .timeout, message: "It was let go of before it began, so nothing was run")

    /// False for a read that was let go of while it waited.
    private func beginRead() async -> Bool {
        guard isWriting else {
            reads += 1
            return true
        }
        tickets += 1
        let ticket = tickets
        // Nothing here lets another call in before the read stands in the row,
        // so `giveUp` finds it there also where it was cancelled long before.
        return await withTaskCancellationHandler {
            await withCheckedContinuation { readers[ticket] = $0 }
        } onCancel: {
            Task { await self.giveUp(ticket) }
        }
    }

    private func giveUp(_ ticket: Int) {
        readers.removeValue(forKey: ticket)?.resume(returning: false)
    }

    private func endRead() {
        reads -= 1
        guard reads == 0 else { return }
        writer?.resume()
        writer = nil
    }

    /// There is one write at most, so one that waits.
    private func readsToEnd() async {
        guard reads > 0 else { return }
        await withCheckedContinuation { writer = $0 }
    }

    /// The reads that waited are counted here, before any of them goes on, so
    /// that the next write waits for them.
    private func endWrite() {
        isWriting = false
        let waiting = readers
        readers = [:]
        reads += waiting.count
        for ticket in waiting.keys.sorted() { waiting[ticket]?.resume(returning: true) }
    }
}

private extension CLIWithheld {
    /// What `command` hands farcast in the line it becomes. A secret given to a
    /// run that takes none is not farcast's to repeat.
    init(_ line: CLICommand, handedTo command: InstallCommand, _ secret: Passphrase?) {
        switch command {
        case .verify(_, let text): self.init(line, line: text)
        case .copyKeys: self.init(line, secret: secret)
        case .listing, .offer, .check, .setup, .show, .plan, .confirm, .storage: self.init(line)
        }
    }
}

extension CLICommand {
    /// The one line that `command` becomes; nil for a cloud that farcast has
    /// no adapter for. A listing is `version` and then this.
    init?(_ command: InstallCommand) {
        switch command {
        case .listing: self = .instances
        case .offer:
            // The first screen asks before a cloud is chosen, and there is one
            // that farcast installs on.
            guard let provider = CloudProvider.allCases.lazy.compactMap(CLIProvider.init).first else { return nil }
            self = .offer(provider)
        case .check(let inputs):
            guard let inputs = CLIInstallInputs(inputs) else { return nil }
            self = .check(inputs)
        case .setup(let inputs):
            guard let inputs = CLIInstallInputs(inputs) else { return nil }
            self = .setup(inputs)
        case .show(let name): self = .show(name)
        case .verify(let name, let line): self = .verify(name, lineOnInput: line != nil)
        case .plan(let planned, let name): self = .plan(CLIPlanned(planned, name))
        case .confirm(let planned, let name, let digest): self = .confirm(CLIPlanned(planned, name), digest: digest)
        case .storage(let name): self = .world(name)
        case .copyKeys(let name, let path): self = .exportKeys(name, path: path)
        }
    }
}
