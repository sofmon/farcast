import Foundation

/// Where a world comes from, one instance at a time (ADR 0021 decision 9,
/// amended 2026-11-12). The feed lists the instances, then reads each one,
/// only when the operator asks; nothing reads on a timer.
///
/// `readWorld(_:)` returns a world holding that one instance. Every host,
/// connection and alert id in it is prefixed `<instance>/`, a keeper's device
/// id is `<instance>/<keeper>`, and the operator's device is `operator`, so
/// worlds read from several instances compose without colliding
/// (`World.validate(asReadOf:source:)`).
///
/// A reader honours cancellation: the feed cancels a read that ran out of
/// time, or that was running when the app quit, and a reader that runs a
/// process ends it. The feed does not rely on that to get control back.
public protocol WorldReader: Sendable {
    var source: World.Source { get }
    func listInstances() async throws(ReadFailure) -> [InstanceListing]
    func readWorld(_ instance: String) async throws(ReadFailure) -> World
}

/// Why a listing or a read failed, as a stable kind and the CLI's message.
public struct ReadFailure: Error, Sendable, Equatable {
    public var kind: SectionProblem.Kind
    public var message: String

    public init(kind: SectionProblem.Kind, message: String) {
        self.kind = kind
        self.message = message
    }
}

/// One instance as this Mac's records list it, before anything is read
/// from it: what the instance list command reads from local files alone.
public struct InstanceListing: Sendable, Equatable, Identifiable {
    public var name: String
    public var status: Instance.Status
    public var cloudLogging: Instance.CloudLogging
    /// The local record's cost limit; nil when the record is unreadable.
    public var recordedLimitCents: Int?
    /// Which of FarCast's components the local record says were deployed.
    /// A role missing here is not known either way.
    public var components: [SystemRole: Bool]
    /// The parts of a whole FarCast that the local record does not show up,
    /// in farcast's own words, `reader` and any newer one among them, and
    /// none for a whole one: farcast's plan of the rest goes by the same
    /// list. Nil when the record could not be read, or farcast did not say.
    public var missing: [String]?
    /// Set when the record itself could not be read.
    public var problem: SectionProblem?
    /// The instance's reader identity, which `farcast world` reads the
    /// cluster as (ADR 0023 M2.4); nil when the record could not be read, or
    /// farcast did not say. `farcast world` reads no cluster section until
    /// it is `granted`.
    public var reader: ReaderState?
    /// The record's routes, the roles this Mac holds keys for and how near
    /// its anchor is to its end (ADR 0024 M3b.12); nil when the record
    /// could not be read, or farcast did not say.
    public var identity: InstanceIdentity?
    /// Whether its cluster may have been asked for, and so be there and bill.
    /// False only where farcast itself releases it as one whose install never
    /// asked for one: the status does not tell, since a release of one that
    /// runs says `deleting` as well. True where the record could not be read,
    /// or an older farcast did not say, since nobody knows then.
    public var clusterAsked: Bool
    /// Whether a farcast on this Mac was at work on it as it was listed: an
    /// install or a release that has its answer and has not ended. Another
    /// one of either would be refused (`runInProgress`). False where an older
    /// farcast did not say.
    public var busy: Bool

    public var id: String { name }

    /// The record's cost limit, when it is one the map can state: nil when
    /// the record holds none, or one that is not a positive sum in range.
    public var drawableLimitCents: Int? {
        recordedLimitCents.flatMap { (1...World.maxCents).contains($0) ? $0 : nil }
    }

    /// What is wrong with the record, said where the map shows the instance
    /// rather than refusing it: the listing's own problem; a limit that is
    /// not one (`drawableLimitCents`); and a record that was read, with a
    /// status, but holds no limit, when every instance has one set at
    /// creation (AGENTS.md). Each is a problem with the record, so one bad
    /// record never keeps the instance, or any other, off the map.
    public var recordProblems: [SectionProblem] {
        var problems = problem.map { [$0] } ?? []
        if let cents = recordedLimitCents, drawableLimitCents == nil {
            problems.append(SectionProblem(
                section: .record, kind: .internal,
                message: "the record's cost limit is not one: \(cents) cents"
            ))
        } else if recordedLimitCents == nil, status != .unknown, !problems.contains(where: { $0.section == .record }) {
            problems.append(SectionProblem(section: .record, kind: .internal, message: "the record holds no cost limit"))
        }
        return problems
    }

    public init(
        name: String,
        status: Instance.Status = .unknown,
        cloudLogging: Instance.CloudLogging = .unknown,
        recordedLimitCents: Int? = nil,
        components: [SystemRole: Bool] = [:],
        missing: [String]? = nil,
        problem: SectionProblem? = nil,
        reader: ReaderState? = nil,
        identity: InstanceIdentity? = nil,
        clusterAsked: Bool = true,
        busy: Bool = false
    ) {
        self.name = name
        self.status = status
        self.cloudLogging = cloudLogging
        self.recordedLimitCents = recordedLimitCents
        self.components = components
        self.missing = missing
        self.problem = problem
        self.reader = reader
        self.identity = identity
        self.clusterAsked = clusterAsked
        self.busy = busy
    }
}

/// An install or a device add this Mac began and has not finished, as
/// `farcast instances` lists it (`pending`): not yet an instance, so never
/// read, never drawn on the map, and never a name a read may use
/// (`CLIListing.readableNames`). Settings' Check says it.
public struct PendingInstall: Sendable, Equatable, Identifiable {
    public var name: String
    public var kind: PendingKind
    public var state: PendingState
    /// When it began; nil when farcast did not say.
    public var since: Date?
    /// Whole days from `since` to the listing's own time, never this Mac's
    /// clock, as farcast counts them; nil without `since`.
    public var ageDays: Int?
    /// farcast's own verdict, after 7 days, passed through and never
    /// worked out here.
    public var stale: Bool
    /// Set when its `pending.yaml` could not be read: the entry is then its
    /// name, this and `busy`.
    public var problem: SectionProblem?
    /// Whether a farcast on this Mac was at work on it as it was listed, as
    /// `InstanceListing.busy`: an install or an abandon that has its answer.
    public var busy: Bool

    public var id: String { name }

    public init(
        name: String,
        kind: PendingKind = .unknown,
        state: PendingState = .unknown,
        since: Date? = nil,
        ageDays: Int? = nil,
        stale: Bool = false,
        problem: SectionProblem? = nil,
        busy: Bool = false
    ) {
        self.name = name
        self.kind = kind
        self.state = state
        self.since = since
        self.ageDays = ageDays
        self.stale = stale
        self.problem = problem
        self.busy = busy
    }

    /// What Settings says after its name, with no command: its kind, its
    /// state, its age and whether it is stale, as
    /// "pending install · setup shown · 8 days · stale"; nil where it has a
    /// problem, which says itself.
    public var note: String? {
        guard problem == nil else { return nil }
        let kind = switch self.kind {
        case .install: "pending install"
        case .deviceAdd: "pending device add"
        case .unknown: "pending, of a kind this FarCast does not know"
        }
        let state = switch self.state {
        case .keysMade: "keys made"
        case .setupShown: "setup shown"
        case .coordinatesReceived: "coordinates received"
        case .verified: "verified"
        case .unknown: "in a state this FarCast does not know"
        }
        var parts = [kind, state]
        if let ageDays { parts.append(Plural.count(ageDays, "day", "days")) }
        if stale { parts.append("stale") }
        return parts.joined(separator: " · ")
    }
}

/// What a pending entry is the start of (`kind`). Mapped from the wire's
/// words by an explicit table (`CLIDocuments.pendingKind`).
public enum PendingKind: Sendable, Equatable, Hashable, CaseIterable {
    case install
    case deviceAdd
    /// A word this build does not know, or none.
    case unknown
}

/// How far a pending entry has come (`state`), in the order its steps are
/// taken. Mapped by an explicit table (`CLIDocuments.pendingState`).
public enum PendingState: Sendable, Equatable, Hashable, CaseIterable {
    case keysMade
    case setupShown
    case coordinatesReceived
    case verified
    /// A word this build does not know, or none.
    case unknown
}

/// An instance's identity as `farcast instances` tells it (ADR 0024
/// M3b.12): the routes its record names for its two roles, the roles this
/// Mac holds keys for, told by stats alone, and how near the anchor of a
/// role on the certificate route is to its end. No ID, account or number.
public struct InstanceIdentity: Sendable, Equatable, Hashable {
    public var readerRoute: IdentityRoute
    public var writerRoute: IdentityRoute
    public var roles: Set<IdentityRole>
    public var anchor: AnchorState

    public init(readerRoute: IdentityRoute, writerRoute: IdentityRoute, roles: Set<IdentityRole> = [], anchor: AnchorState) {
        self.readerRoute = readerRoute
        self.writerRoute = writerRoute
        self.roles = roles
        self.anchor = anchor
    }
}

/// How a role reaches the provider, as the record names it: this Mac's
/// certificate, or one of the three fallbacks, or none recorded. Mapped
/// from the wire's words by an explicit table (`CLIDocuments.identityRoute`);
/// the raw values are the cases' names, the model's encoding, never the
/// wire's.
public enum IdentityRoute: String, Codable, Sendable, Equatable, Hashable, CaseIterable, UnknownDecodable {
    case certificate
    /// Fallback 1.
    case publicKey
    /// Fallback 2: the instance's reader since ADR 0023 M2.4.
    case uploadedKey
    /// Fallback 3: the provider-made secret.
    case googleMadeKey
    /// None recorded for the role.
    case noRoute
    /// A word this build does not know.
    case unknown
}

/// A role this Mac may hold keys for. Mapped by an explicit table
/// (`CLIDocuments.identityRole`).
public enum IdentityRole: Sendable, Equatable, Hashable, CaseIterable {
    case reader
    case writer
    /// A word this build does not know.
    case unknown
}

/// How near this Mac's anchor is to its end, for the record's roles on the
/// certificate route, the worst of them. Mapped by an explicit table
/// (`CLIDocuments.anchorState`).
public enum AnchorState: Sendable, Equatable, Hashable, CaseIterable {
    case ok
    /// It ends within 45 days.
    case expiring
    /// It has ended; a human paste renews it.
    case expired
    /// No role is on the certificate route, so there is no anchor.
    case noAnchor
    /// A word this build does not know.
    case unknown
}

/// Where an instance's reader identity stands, as `farcast instances` says
/// it (`reader`), in the order its steps are taken: `farcast reader init`
/// makes the key, the printed Cloud Shell script uploads it, `farcast reader
/// record` records its id, and `farcast reader grant` checks that it only
/// reads. Mapped from the wire's words by an explicit table
/// (`CLIDocuments.readerState`), never carried raw.
public enum ReaderState: Sendable, Equatable, Hashable, CaseIterable {
    /// No reader is recorded.
    case none
    /// A reader is recorded, and its key is not on this Mac.
    case keyMissing
    /// No key id is recorded: the key was not uploaded, or not recorded.
    case notUploaded
    /// Not yet checked read-only by `farcast reader grant`.
    case notGranted
    /// The read commands read as it.
    case granted
    /// A word this build does not know.
    case unknown
}

extension Instance {
    /// The namespace FarCast's own components run in.
    public static let systemNamespace = "farcast-system"

    /// An instance listed but not read yet, or whose read never succeeded:
    /// its territory, its system group with FarCast's four components in an
    /// unknown state — or not deployed, where the record says so — and no
    /// figure that was not read. The group's and the apps' ids are the
    /// canonical ones a full read uses, so the room's place
    /// (`Arrangement.roomKey`) and whatever names a component carry over
    /// when it lands.
    ///
    /// It always validates: a record limit that is not one is left out and
    /// said as a problem with the record (`InstanceListing.recordProblems`).
    public static func notYetRead(_ listing: InstanceListing) -> Instance {
        let name = listing.name
        return Instance(
            id: name,
            spending: Spending(recordedLimitCents: listing.drawableLimitCents),
            groups: [AppGroup(
                id: "\(name)/\(systemNamespace)",
                namespace: systemNamespace,
                source: "FarCast",
                isSystem: true,
                apps: SystemComponent.all.map { component in
                    Application(
                        id: SystemComponent.appID(component.role, in: name),
                        name: component.name,
                        role: component.summary,
                        state: listing.components[component.role] == false ? .notDeployed : .unknown,
                        system: component.role
                    )
                }
            )],
            status: listing.status,
            readAt: nil,
            problems: listing.recordProblems,
            cloudLogging: listing.cloudLogging
        )
    }
}

/// FarCast's own four components, as every instance's system group holds
/// them: one table, so an instance listed and not read and one read from
/// `farcast world` name the same apps the same way, and what names one
/// carries over from one to the other.
public struct SystemComponent: Sendable, Equatable {
    public let role: SystemRole
    /// The last part of the app's id: technocore, shrike, fatline, datasphere.
    public let slug: String
    /// TechnoCore, Shrike, FatLine, DataSphere.
    public let name: String
    /// Its role, the line under its name on its card and in ⌘K.
    public let summary: String

    /// In the order the system group lists them.
    public static let all: [SystemComponent] = [
        SystemComponent(role: .kernel, slug: "technocore", name: "TechnoCore", summary: "kernel · cost and resources"),
        SystemComponent(role: .monitor, slug: "shrike", name: "Shrike", summary: "traffic monitor"),
        SystemComponent(role: .boundary, slug: "fatline", name: "FatLine", summary: "network boundary"),
        SystemComponent(role: .storage, slug: "datasphere", name: "DataSphere", summary: "storage and keys"),
    ]

    /// The id of the app that plays `role` in `instance`:
    /// `<instance>/farcast-system/<slug>`.
    public static func appID(_ role: SystemRole, in instance: String) -> String {
        let slug = all.first { $0.role == role }?.slug ?? role.rawValue
        return "\(instance)/\(Instance.systemNamespace)/\(slug)"
    }
}

extension World {
    /// The device id of the operator's own Mac in a world read from an
    /// instance.
    public static let operatorDeviceID = "operator"

    /// Checks a world a reader returned for `name`: it validates on its own,
    /// it came from `expected`, it holds that one instance and nothing else,
    /// and its ids carry the instance's prefix, so it composes with the
    /// worlds read from other instances without a collision.
    public func validate(asReadOf name: String, source expected: Source) throws(WorldError) {
        var problems: [String] = []
        do throws(WorldError) {
            try validate()
        } catch {
            problems = error.problems
        }
        let prefix = "\(name)/"
        if source != expected {
            problems.append("the read of \(name) is \(source.rawValue), not \(expected.rawValue)")
        }
        if instances.map(\.id) != [name] {
            problems.append("the read of \(name) holds \(instances.map(\.id)), not that one instance")
        }
        for host in hosts where !host.id.hasPrefix(prefix) {
            problems.append("host \(host.id) is not under \(prefix)")
        }
        for connection in connections where !connection.id.hasPrefix(prefix) {
            problems.append("connection \(connection.id) is not under \(prefix)")
        }
        for alert in alerts where !alert.id.hasPrefix(prefix) {
            problems.append("alert \(alert.id) is not under \(prefix)")
        }
        for device in devices {
            switch device.role {
            case .operator where device.id != Self.operatorDeviceID:
                problems.append("the operator's device is \(device.id), not \(Self.operatorDeviceID)")
            case .keeper where !device.id.hasPrefix(prefix):
                problems.append("keeper \(device.id) is not under \(prefix)")
            case .operator, .keeper:
                break
            }
        }
        if !problems.isEmpty { throw WorldError(problems: problems) }
    }
}

/// Runs `operation`, and gives up on it once `limit` has passed on `clock`,
/// whichever comes first. The loser is cancelled.
///
/// Control comes back by the deadline even when `operation` ignores
/// cancellation: the two race as separate tasks and the first to finish
/// answers, which a task group or `async let` would not do — each waits for
/// every child to finish. Returns nil when the calling task is cancelled.
public func withDeadline<T: Sendable>(
    _ limit: Duration,
    on clock: any Clock<Duration>,
    _ operation: @escaping @Sendable () async throws(ReadFailure) -> T
) async -> Result<T, ReadFailure>? {
    let (stream, continuation) = AsyncStream.makeStream(of: Result<T, ReadFailure>.self)
    let work = Task {
        do throws(ReadFailure) {
            continuation.yield(.success(try await operation()))
        } catch {
            continuation.yield(.failure(error))
        }
    }
    let timer = Task {
        do {
            try await clock.sleep(for: limit)
        } catch {
            return  // cancelled: the operation answered first
        }
        continuation.yield(.failure(ReadFailure(
            kind: .timeout,
            message: "no answer within \(limit.components.seconds) seconds"
        )))
    }
    defer {
        work.cancel()
        timer.cancel()
        continuation.finish()
    }
    var first = stream.makeAsyncIterator()
    return await first.next()
}
