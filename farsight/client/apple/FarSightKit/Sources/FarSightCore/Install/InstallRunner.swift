import Foundation

/// One run of farcast the wizard asks for: a step of one install, and never
/// an argv. The wizard's core knows no command line; whoever runs these
/// does, and until farcast has the forms §5 proposes that is a fixture,
/// which runs nothing (§11, W1 and W10).
public enum InstallCommand: Sendable, Equatable {
    /// `instances`.
    case listing
    /// `install --check` alone.
    case offer
    /// `install --check` with inputs.
    case check(InstallInputs)
    /// `install --setup-only`: makes this Mac's keys.
    case setup(InstallInputs)
    /// The setup shown again: makes nothing.
    case show(String)
    /// `install --verify-only`, with the line, or again from what farcast
    /// kept of it.
    case verify(name: String, line: String?)
    /// `--plan`.
    case plan(PlanCommand, name: String)
    /// `--confirm <digest>`.
    case confirm(PlanCommand, name: String, digest: String)

    /// Whether it makes keys or sends anything, so that no second one may
    /// run beside it (§6): all but the reads of this Mac's own files.
    public var isWrite: Bool {
        switch self {
        case .listing, .offer, .check, .show: false
        case .setup, .verify, .plan, .confirm: true
        }
    }

    /// The steps it goes through, in order, which its progress marks off.
    public var phases: [InstallPhase] {
        switch self {
        case .verify: [.verifyTokens, .verifyReadBack]
        case .confirm(.install, _, _): [
            .handOff, .writerOpen, .clusterCreate, .clusterWait, .registry, .health,
            .mint, .push, .deploy, .loadBalancerWait, .warmUp, .clusterReadWait, .grant, .probeWait, .rolloutWait, .storageWait,
            .storageUnseal,
        ]
        case .listing, .offer, .check, .setup, .show, .plan, .confirm: []
        }
    }
}

/// What a run came back with.
public enum InstallReply: Sendable, Equatable {
    case listing(InstallListing)
    case offer(InstallOffer)
    case checked(InstallCheck)
    case setup(SetupDocument)
    case verified
    case plan(PlanDocument)
    /// A confirm that did what its plan said.
    case done
    case failed(InstallFailure)
}

/// The steps farcast says it is at, by the names §5.8 gives them.
public enum InstallPhase: String, Sendable, Equatable, Hashable, CaseIterable {
    case verifyTokens = "verify.tokens"
    case verifyReadBack = "verify.read_back"
    case handOff = "hand_off"
    case writerOpen = "writer.open"
    case clusterCreate = "cluster.create"
    case clusterWait = "cluster.wait"
    case registry
    case health
    case mint
    case push
    case deploy
    case loadBalancerWait = "lb.wait"
    case warmUp = "warm_up"
    case clusterReadWait = "cluster_read.wait"
    case grant
    case probeWait = "probe.wait"
    case rolloutWait = "rollout.wait"
    case storageWait = "storage.wait"
    case storageUnseal = "storage.unseal"
}

/// One line of farcast's progress (§5.8). None names a project, an account,
/// a number or an ID.
public enum InstallEvent: Sendable, Equatable {
    case began(InstallPhase)
    /// Still at it: which try this was, and how long until the next.
    case waiting(InstallPhase, attempt: Int, retryIn: Int)
    case ended(InstallPhase)
    case warning(InstallWarning)
}

/// What a run went on past, by farcast's code.
public enum InstallWarning: Sendable, Equatable, Hashable, CaseIterable {
    /// The instance's image registry was not made; a later command makes it.
    case registryNotCreated
    /// The cluster was already there, and is the one asked for.
    case clusterAdopted
    /// DataSphere did not answer in time, so nothing opened its storage.
    case storageLate
    /// DataSphere answered, and its storage was not opened.
    case storageNotOpened

    /// The part that is there and not open when a run that said so is done.
    /// farcast made every part by then, and calls the run no failure.
    var leavesLocked: InstallPart? {
        switch self {
        case .storageLate, .storageNotOpened: .datasphere
        case .registryNotCreated, .clusterAdopted: nil
        }
    }
}

/// Runs the wizard's steps, one at a time. `progress` is called in order,
/// from any thread, and never after `run` returns.
public protocol InstallRunner: Sendable {
    func run(_ command: InstallCommand, progress: @escaping @Sendable (InstallEvent) -> Void) async -> InstallReply
}
