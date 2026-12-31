import Foundation

/// `farcast release <name> -o json`, of a run that exited 0: what went, and
/// what stays and where. The instance's record is gone by the time it is
/// read, so this is the one copy of its teardown.
public struct ReleaseDocument: Sendable, Equatable {
    /// A keeper on this Mac for the instance.
    public struct Keeper: Sendable, Equatable {
        /// Its bundle and leaf key are wiped. Anything else farcast says of
        /// it, a word this build does not know among them, leaves them there.
        public var isWiped: Bool
        /// Why it was not, in farcast's words.
        public var reason: String?

        public init(isWiped: Bool, reason: String? = nil) {
            self.isWiped = isWiped
            self.reason = reason
        }
    }

    /// Until when the provider keeps what it logged and measured, as
    /// `yyyy-MM-dd`; nil where farcast does not know.
    public struct Logs: Sendable, Equatable {
        public var auditUntil: String?
        public var systemUntil: String?
        public var metricsUntil: String?
        /// The applications' own output may be among them.
        public var mayHoldAppOutput: Bool

        public init(auditUntil: String?, systemUntil: String?, metricsUntil: String?, mayHoldAppOutput: Bool) {
            self.auditUntil = auditUntil
            self.systemUntil = systemUntil
            self.metricsUntil = metricsUntil
            self.mayHoldAppOutput = mayHoldAppOutput
        }
    }

    /// The commands that remove the setup from the provider, for a project
    /// Owner to paste into Cloud Shell, and the SHA-256 the plan named.
    public struct Block: Sendable, Equatable {
        public var text: String
        public var sha256: String

        public init(text: String, sha256: String) {
            self.text = text
            self.sha256 = sha256
        }
    }

    public var name: String
    /// The project stays, whoever made it.
    public var project: String
    /// Nil for a word this build does not know: nothing is said of it then.
    public var origin: ProjectOrigin?
    /// The instance's install stopped before it asked for its cluster:
    /// nothing was there to delete in the cloud, and nothing was deleted.
    public var clusterWasNeverAsked: Bool
    /// How many stored objects went with the instance, for good.
    public var deletedObjects: Int
    public var keeper: Keeper?
    /// The other devices that still hold the instance's bundle, as farcast
    /// names them.
    public var keepersElsewhere: [String]
    public var logs: Logs?
    /// The Cloud Shell commands that delete a reader's account made outside
    /// the setup, in their order; empty where there is none.
    public var readerCommands: [String]
    /// Why there are none for an account that is there, in farcast's words.
    public var readerUnprintable: String?
    /// What removes the setup from the provider; nil where the record named
    /// nothing a setup made.
    public var teardown: Block?

    public init(
        name: String, project: String, origin: ProjectOrigin?, clusterWasNeverAsked: Bool = false, deletedObjects: Int = 0,
        keeper: Keeper? = nil, keepersElsewhere: [String] = [], logs: Logs? = nil, readerCommands: [String] = [], readerUnprintable: String? = nil,
        teardown: Block? = nil
    ) {
        self.name = name
        self.project = project
        self.origin = origin
        self.clusterWasNeverAsked = clusterWasNeverAsked
        self.deletedObjects = deletedObjects
        self.keeper = keeper
        self.keepersElsewhere = keepersElsewhere
        self.logs = logs
        self.readerCommands = readerCommands
        self.readerUnprintable = readerUnprintable
        self.teardown = teardown
    }
}

extension CLIDocuments {
    /// Refuses a document about any other instance, or one that does not say
    /// the instance is released. Beyond that it refuses no word: a refusal
    /// here would lose the teardown, which farcast cannot print again.
    public static func release(_ stdout: Data, of name: String) throws(ReadFailure) -> CLIStamped<ReleaseDocument> {
        let wire = try document(WireRelease.self, stdout, "release", schema: installSchema, kind: "release_result")
        guard wire.name == name else { throw refusal("asked for \(name); farcast answered about \(wire.name)") }
        guard wire.status == "released" else { throw refusal("farcast's release does not say that it is done") }
        return CLIStamped(stamp: CLIStamp(wire.farcast), document: ReleaseDocument(
            name: wire.name, project: wire.project, origin: projectOrigin(wire.projectOrigin),
            clusterWasNeverAsked: wire.clusterNeverAsked ?? false, deletedObjects: wire.deletedObjects ?? 0,
            keeper: wire.keeper.map { ReleaseDocument.Keeper(isWiped: $0.action == "wiped", reason: $0.reason) },
            keepersElsewhere: wire.keepersElsewhere ?? [],
            logs: wire.cloudLogs.map {
                ReleaseDocument.Logs(
                    auditUntil: $0.auditLogUntil, systemUntil: $0.systemLogsUntil, metricsUntil: $0.metricsUntil,
                    mayHoldAppOutput: $0.workloadLogs
                )
            },
            readerCommands: wire.reader?.cloudShell ?? [], readerUnprintable: wire.reader?.unprintable,
            teardown: wire.teardown.map { ReleaseDocument.Block(text: $0.block, sha256: $0.sha256) }
        ))
    }
}

/// `releaseResult` in farsight/cli/internal/cli/release.go, by the rules of
/// WireDocuments.swift. The provider, the cluster, the registry and the
/// bucket it deleted, and the paths on this Mac, are not decoded: nothing
/// shows them.
struct WireRelease: Decodable {
    struct Keeper: Decodable {
        let action: String
        let reason: String?
    }

    struct CloudLogs: Decodable {
        let auditLogUntil: String?
        let systemLogsUntil: String?
        let metricsUntil: String?
        let workloadLogs: Bool

        enum CodingKeys: String, CodingKey {
            case auditLogUntil = "audit_log_until"
            case systemLogsUntil = "system_logs_until"
            case metricsUntil = "metrics_until"
            case workloadLogs = "workload_logs"
        }
    }

    struct Reader: Decodable {
        let cloudShell: [String]?
        let unprintable: String?

        enum CodingKeys: String, CodingKey {
            case cloudShell = "cloud_shell"
            case unprintable
        }
    }

    struct Teardown: Decodable {
        let block: String
        let sha256: String
    }

    let farcast: WireStamp
    let name: String
    let project: String
    let projectOrigin: String
    let clusterNeverAsked: Bool?
    let deletedObjects: Int?
    let keeper: Keeper?
    let keepersElsewhere: [String]?
    let cloudLogs: CloudLogs?
    let reader: Reader?
    let teardown: Teardown?
    let status: String

    enum CodingKeys: String, CodingKey {
        case farcast, name, project
        case projectOrigin = "project_origin"
        case clusterNeverAsked = "cluster_never_asked"
        case deletedObjects = "deleted_objects"
        case keeper
        case keepersElsewhere = "keepers_elsewhere"
        case cloudLogs = "cloud_logs"
        case reader, teardown, status
    }
}
