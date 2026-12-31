import Foundation

/// The Connected view's reader on macOS: it lists and reads the operator's
/// instances by running their own `farcast`, at the path they confirmed in
/// Settings, through an executor the app supplies (ADR 0021 decision 9,
/// amended 2026-11-12, and Verification 5).
///
/// - It runs three commands and no other, with flags fixed in code
///   (`CLICommand`): `version` and `instances`, which read only files on the
///   Mac, and `world <name>`, only for a name the latest successful listing
///   returned among its instances, never among its pending installs and
///   device adds, and that `farcast install` could have created
///   (`CLIListing.readableNames`).
/// - Each runs with an environment built from an allowlist
///   (`ChildEnvironment`), never the app's own.
/// - It reads nothing from a farcast built from another commit than this
///   app, and nothing at all when the app does not know its own commit. Every
///   document's stamp is checked, not only `version`'s, so a farcast of
///   another commit swapped in between a listing and a read is refused too.
///   A binary reports its own commit: one that reports this build's is not
///   caught (ADR 0021 decision 9, *What it gives up*).
/// - It never sleeps and never retries. Time belongs to the executor,
///   through each invocation's timeout, and to the feed, through its
///   deadline. Each timeout here, with the time the app's executor takes to
///   stop a child, is below the feed's matching deadline, so a hung farcast
///   comes back as this reader's own `.timeout`.
public actor CLIReader: WorldReader {
    public struct Timeouts: Sendable, Equatable {
        public var version: Duration = .seconds(5)
        /// version + instances, with the 4 s the app's executor may take to
        /// stop a timed-out child, < WorldFeed's 20 s listing deadline.
        public var instances: Duration = .seconds(10)
        /// The CLI's 60 s ceiling + start-up; with the same 4 s, < WorldFeed's
        /// 90 s read deadline.
        public var world: Duration = .seconds(75)

        public init() {}
    }

    public nonisolated let source: World.Source = .live

    private let gate: CLIGate
    private let timeouts: Timeouts
    /// The readable names from the latest successful listing, less its
    /// pending names; empty before one, and after any listing that failed:
    /// the reader fails closed.
    private var allowed: Set<String> = []

    /// `directoryMayBeNew` is for the install wizard's own list of what this
    /// Mac holds, which on a Mac that holds nothing yet has no configuration
    /// directory to read (`CLISettings.problems`): `version` and `instances`
    /// run without one, and make none.
    public init(
        settings: CLISettings,
        appCommit: String?,
        parentEnvironment: [String: String],
        executor: any Executor,
        probe: any FileProbe,
        bundlePath: String,
        directoryMayBeNew: Bool = false,
        timeouts: Timeouts = Timeouts()
    ) {
        gate = CLIGate(
            settings: settings, appCommit: appCommit, parentEnvironment: parentEnvironment, executor: executor,
            probe: probe, bundlePath: bundlePath, directoryMayBeNew: directoryMayBeNew
        )
        self.timeouts = timeouts
    }

    /// The listing with the stamp of the CLI that wrote it, for Settings' Check. It is the
    /// listing `listInstances()` makes, and it sets the names `readWorld` and
    /// `terminalCommand` accept, exactly as that does.
    public func listing() async throws(ReadFailure) -> CLIListing {
        do throws(CLIStop) {
            let listing = try await gate.listing(try gate.pass(), version: timeouts.version, instances: timeouts.instances)
            allowed = listing.readableNames
            return listing
        } catch {
            allowed = []
            throw error.failure
        }
    }

    /// `try await listing().instances`: the feed's view of the same call.
    public func listInstances() async throws(ReadFailure) -> [InstanceListing] {
        try await listing().instances
    }

    public func readWorld(_ instance: String) async throws(ReadFailure) -> World {
        try refuseUnlisted(instance)
        do throws(CLIStop) {
            let pass = try gate.pass()
            let said = try await gate.read(.world(instance), pass, timeout: timeouts.world)
            let document: CLIWorld
            do { document = try CLIDocuments.world(said, asReadOf: instance) } catch { throw .unread(error) }
            try gate.check(document.stamp, pass)
            return document.world
        } catch {
            throw error.failure
        }
    }

    /// The exact command a read of `instance` runs, for a terminal: `env -i 'K=V' … '<farcast>' '--config' … '--' '<instance>'`,
    /// each word single-quoted (' as '\''). Refuses, as readWorld does, a name the last listing did not return.
    public func terminalCommand(for instance: String) throws(ReadFailure) -> String {
        try refuseUnlisted(instance)
        let environment: [String: String]
        do { environment = try gate.pass().environment } catch { throw error.failure }
        let words = environment.keys.sorted().map { "\($0)=\(environment[$0] ?? "")" }
            + [gate.settings.farcast]
            + CLICommand.world(instance).arguments(configDirectory: gate.settings.configDirectory)
        return (["env", "-i"] + words.map(Self.quoted)).joined(separator: " ")
    }

    // MARK: - The steps

    private func refuseUnlisted(_ instance: String) throws(ReadFailure) {
        guard allowed.contains(instance), InstanceName.isReadable(instance) else {
            throw ReadFailure(
                kind: .notFound,
                message: "\(instance) was not in the last listing of this Mac's instances, so it is not read"
            )
        }
    }

    /// One word for a POSIX shell: single-quoted, each ' written '\''.
    static func quoted(_ word: String) -> String {
        "'" + word.replacingOccurrences(of: "'", with: "'\\''") + "'"
    }
}
