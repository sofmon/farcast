import Foundation

/// One line of `farcast`'s stderr under `--events`
/// (docs/design/install-wizard-design.md §5.8), as this build reads it.
public enum ProgressLine: Sendable, Equatable {
    case event(ProgressEvent)
    case warning(ProgressWarning)
    /// A line of farcast's that says nothing to this build: of another
    /// schema, with a phase or a state it does not know, or cut short.
    /// farcast is at work either way, so it is passed over and fails nothing.
    case unknown
    /// Any other text, such as a Go panic's or a usage error's: shown as it
    /// is, through `Display.message`, and never parsed.
    case text(String)
}

/// Where a run is. It names no project, account, number or ID.
public struct ProgressEvent: Sendable, Equatable {
    public enum State: Sendable, Equatable {
        case began
        /// Still at it. Each figure is there where farcast knows it: which
        /// try did not pass, from 1; the seconds until the next; and when
        /// farcast gives up.
        case waiting(attempt: Int?, retryIn: Int?, until: Date?)
        /// A phase that failed never ends: the run's envelope says why.
        case ended
    }

    /// What a phase is about, where the phase does not say: a component of
    /// FarCast's, or the instance's reader. An install of a whole FarCast
    /// says it wherever more than one part has the phase.
    public enum Part: Sendable, Equatable, Hashable, CaseIterable { case fatLine, shrike, technoCore, dataSphere, reader }

    /// The command at work, as `reader grant`: `connect` and `kernel deploy`
    /// share phases.
    public var command: String
    public var phase: ProgressPhase
    public var state: State
    public var at: Date
    /// Nil where farcast does not say, or names one this build does not know.
    public var part: Part?

    public init(command: String, phase: ProgressPhase, state: State, at: Date, part: Part? = nil) {
        self.command = command
        self.phase = phase
        self.state = state
        self.at = at
        self.part = part
    }
}

/// The phases of §5.8, each in the commands that have it.
public enum ProgressPhase: Sendable, Equatable, Hashable, CaseIterable {
    case planCheck
    case verifyTokens, verifyReadBack
    case handOff, writerOpen, clusterCreate, clusterWait, registry, health
    case mint, push, deploy, rolloutWait, loadBalancerWait, warmUp
    case clusterReadWait, readOnlyCheck, grant, probeWait
    case storageWait, storageUnseal
    case clusterDelete, registryDelete, bucketDelete, localErase
}

/// Something farcast went on past.
public struct ProgressWarning: Sendable, Equatable {
    public enum Code: Sendable, Equatable {
        case belowFloor
        case regionNotInCatalogue, regionRestricted, regionNotShaped
        case registryNotCreated, clusterAdopted, rolloutUnfinished, storageNotOpened, notRecorded
        /// An abandon that could not remove all it was to: `left` says what.
        case filesLeft
        case anchorExpired, anchorExpiring, pendingStale
        /// The certificates of an instance's private tunnel.
        case tunnelExpired, tunnelExpiring
        /// farcast had words for stderr that it does not pass on.
        case other
        /// A warning farcast gave that this build has no words for.
        case unknown(String)
    }

    public var command: String
    public var code: Code
    public var at: Date
    /// The warnings about what this Mac holds, which every run gives, name
    /// an instance, which may be another than the run's, and where it is
    /// about one its role or its pending entry's kind. A name is raw text,
    /// drawn through `Display`.
    public var instance: String?
    public var role: String?
    public var entry: String?
    public var left: String?
    /// The part an install of a whole FarCast was at, nil everywhere else.
    public var part: ProgressEvent.Part?

    public init(
        command: String, code: Code, at: Date, instance: String? = nil, role: String? = nil, entry: String? = nil,
        left: String? = nil, part: ProgressEvent.Part? = nil
    ) {
        self.command = command
        self.code = code
        self.at = at
        self.instance = instance
        self.role = role
        self.entry = entry
        self.left = left
        self.part = part
    }
}

extension CLIDocuments {
    /// The schema of a line (Go: `eventsSchema`), on its own count.
    static let eventsSchema = 1

    /// One line of stderr, without its newline. It never fails: the run
    /// that wrote it is judged by its exit and its document alone.
    public static func progress(_ line: String) -> ProgressLine {
        guard line.hasPrefix("{") else { return .text(line) }
        let data = Data(line.utf8)
        guard let head = try? World.decoder().decode(WireProgressHead.self, from: data) else {
            // farcast writes each line whole, `schema` first, so one that
            // begins so and does not read was cut, by the cap on what is
            // kept of stderr or by the run's end.
            return line.hasPrefix(#"{"schema":"#) ? .unknown : .text(line)
        }
        guard head.schema == eventsSchema, let wire = try? World.decoder().decode(WireProgressLine.self, from: data) else {
            return .unknown
        }
        switch wire.kind {
        case "event":
            guard let phase = progressPhase(wire.phase), let state = progressState(wire) else { return .unknown }
            return .event(ProgressEvent(command: wire.command, phase: phase, state: state, at: wire.at, part: progressPart(wire.part)))
        case "warning":
            return .warning(ProgressWarning(
                command: wire.command, code: warningCode(wire.code ?? ""), at: wire.at,
                instance: wire.instance, role: wire.role, entry: wire.entry, left: wire.left, part: progressPart(wire.part)
            ))
        default:
            return .unknown
        }
    }

    private static func progressState(_ wire: WireProgressLine) -> ProgressEvent.State? {
        switch wire.state {
        case "begin": .began
        case "wait": .waiting(attempt: wire.attempt, retryIn: wire.retryInSeconds, until: wire.until)
        case "end": .ended
        default: nil
        }
    }

    private static func progressPhase(_ wire: String?) -> ProgressPhase? {
        switch wire {
        case "plan.check": .planCheck
        case "verify.tokens": .verifyTokens
        case "verify.read_back": .verifyReadBack
        case "hand_off": .handOff
        case "writer.open": .writerOpen
        case "cluster.create": .clusterCreate
        case "cluster.wait": .clusterWait
        case "registry": .registry
        case "health": .health
        case "mint": .mint
        case "push": .push
        case "deploy": .deploy
        case "rollout.wait": .rolloutWait
        case "lb.wait": .loadBalancerWait
        case "warm_up": .warmUp
        case "cluster_read.wait": .clusterReadWait
        case "read_only.check": .readOnlyCheck
        case "grant": .grant
        case "probe.wait": .probeWait
        case "storage.wait": .storageWait
        case "storage.unseal": .storageUnseal
        case "cluster.delete": .clusterDelete
        case "registry.delete": .registryDelete
        case "bucket.delete": .bucketDelete
        case "local.erase": .localErase
        default: nil
        }
    }

    private static func progressPart(_ wire: String?) -> ProgressEvent.Part? {
        switch wire {
        case "fatline": .fatLine
        case "shrike": .shrike
        case "technocore": .technoCore
        case "datasphered": .dataSphere
        case "reader": .reader
        default: nil
        }
    }

    private static func warningCode(_ wire: String) -> ProgressWarning.Code {
        switch wire {
        case "below_floor": .belowFloor
        case "not_in_catalogue": .regionNotInCatalogue
        case "restricted": .regionRestricted
        case "not_region_shaped": .regionNotShaped
        case "registry_not_created": .registryNotCreated
        case "cluster_adopted": .clusterAdopted
        case "rollout_unfinished": .rolloutUnfinished
        case "storage_not_opened": .storageNotOpened
        case "not_recorded": .notRecorded
        case "files_left": .filesLeft
        case "anchor_expired": .anchorExpired
        case "anchor_expiring": .anchorExpiring
        case "tunnel_expired": .tunnelExpired
        case "tunnel_expiring": .tunnelExpiring
        case "pending_stale": .pendingStale
        case "other": .other
        default: .unknown(wire)
        }
    }
}
