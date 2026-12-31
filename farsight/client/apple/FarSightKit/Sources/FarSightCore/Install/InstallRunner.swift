import Foundation

/// One run of farcast the wizard asks for: a step of one install, and never
/// an argv. The wizard's core knows no command line; whoever runs these
/// does: `CLIOperator`, which runs the operator's own farcast, or a fixture,
/// which runs nothing. Until W11 the window has the fixture alone.
///
/// Its description names what it is and whose, and never the line or the
/// digest it carries.
public enum InstallCommand: Sendable, Equatable, CustomStringConvertible, CustomDebugStringConvertible, CustomReflectable {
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
    /// `world`, of one instance, for how its storage stands. It is the one
    /// run that reads the cluster and changes nothing, so it follows only
    /// what the operator asked for: their install, or going on with one
    /// (ADR 0021 decision 9). The first screen never starts it by itself.
    case storage(String)
    /// `storage key export`: one new file at `path` with the instance's storage
    /// keys, locked with a passphrase. That stands beside this command and
    /// never in it, since the flow keeps its commands and compares them.
    case copyKeys(name: String, path: String)

    /// What farcast does for it: the kind of the one line that it becomes. All
    /// that hangs on it is `RunKind`'s to say: whether another may run beside
    /// it, and what stops it (`RunRules`).
    public var kind: RunKind {
        switch self {
        case .listing, .offer, .check, .show, .storage: .read
        case .setup, .verify, .plan: .step
        case .confirm: .confirm
        case .copyKeys: .copy
        }
    }

    /// The install or FarCast it is about, by a name that this device may hold;
    /// nil for one that is about none, or none yet.
    public var about: String? {
        switch self {
        case .listing, .offer, .check, .setup: nil
        case .show(let name), .verify(let name, _), .plan(_, let name), .confirm(_, let name, _), .storage(let name), .copyKeys(let name, _): name
        }
    }

    /// Whether it makes keys or sends anything, so that no second one may
    /// run beside it (§6): all but the reads of this Mac's own files, and
    /// the look at how the storage stands.
    public var isWrite: Bool { kind.isWrite }

    public var description: String {
        switch self {
        case .listing: "listing"
        case .offer: "offer"
        case .check(let inputs): "check \(inputs.name)"
        case .setup(let inputs): "setup \(inputs.name)"
        case .show(let name): "show \(name)"
        case .verify(let name, let line): "verify \(name)\(line == nil ? " again" : "")"
        case .plan(let planned, let name): "plan \(planned) of \(name)"
        case .confirm(let planned, let name, _): "confirm \(planned) of \(name)"
        case .storage(let name): "storage of \(name)"
        case .copyKeys(let name, _): "copy of the keys of \(name)"
        }
    }
    public var debugDescription: String { description }
    public var customMirror: Mirror { Mirror(self, children: []) }

    /// The steps known before it has begun, which its list shows from the
    /// start. What an install or a removal goes through hangs on what is
    /// there already, so theirs are listed as farcast comes to them.
    public var phases: [ProgressPhase] {
        switch self {
        case .verify: [.verifyTokens, .verifyReadBack]
        case .listing, .offer, .check, .setup, .show, .plan, .confirm, .storage, .copyKeys: []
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
    /// A confirm that did what its plan said, by what it was a plan of. Each
    /// brings farcast's own result: how the parts of a FarCast stand, and
    /// what a removal leaves at the provider.
    case installed(ResultDocument)
    case abandoned(AbandonDocument)
    case released(ReleaseDocument)
    /// How the storage stands, read in the instance itself.
    case storage(StorageState)
    /// The copy of the storage keys is whole, and where farcast says it is.
    case copied(path: String)
    case failed(InstallFailure)
}

/// One thing that is said while a run goes on: by farcast, but for `begun`. It
/// names no project, account, number or ID. A line this build does not know is
/// no part of it: whoever runs farcast passes that over.
public enum InstallProgress: Sendable, Equatable {
    /// farcast is started on a confirm now, and a quit leaves it at work from
    /// here on. Until then a confirm is only looked into, and a quit ends it
    /// with nothing done. Whoever runs farcast says it, of no other kind of
    /// run, once, and just before the start: so no confirm is ever at work that
    /// this was not said of.
    case begun
    case event(ProgressEvent)
    case warning(ProgressWarning)
}

/// Runs the wizard's steps, one at a time. `progress` is called in order,
/// from any thread, and never after `run` returns. `secret` is what a run
/// needs that must be nowhere else: it stands beside the command, which the
/// flow keeps and compares.
public protocol InstallRunner: Sendable {
    func run(_ command: InstallCommand, secret: Passphrase?, progress: @escaping @Sendable (InstallProgress) -> Void) async -> InstallReply
}

extension InstallRunner {
    /// A run that needs no secret, as all but the copy of the keys.
    public func run(_ command: InstallCommand, progress: @escaping @Sendable (InstallProgress) -> Void) async -> InstallReply {
        await run(command, secret: nil, progress: progress)
    }
}
