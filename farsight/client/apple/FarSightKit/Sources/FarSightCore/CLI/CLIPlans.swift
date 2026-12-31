/// What may be confirmed, and which release may delete data: the operator's
/// own memory of the plans that farcast printed to it in this sitting, held
/// beside whatever the screens remember.
///
/// - Of the plans of one command for one instance only the newest counts, and
///   only while nothing blocks it: the older one goes as the newer one is
///   asked for. The two releases, with the stored data and without, are one
///   command in this, since only one of them can be the operator's last word.
/// - A digest is spent as its confirm begins, before anything is awaited, and
///   with it every other plan of that instance. So it is confirmed once at
///   most, whatever became of the first try.
/// - A plan is gone once farcast no longer lists what it is about.
/// - A release that deletes the stored data is planned only after farcast
///   found some there, by the one rule for it (`FoundData`; ADR 0021 decision
///   9). A turn to another instance ends that.
struct CLIPlans: Sendable, Equatable {
    private struct Kept: Sendable, Equatable {
        let command: PlanCommand
        let name: String
        let digest: String
    }

    /// The release of one instance, as far as it has gone in this sitting.
    private struct Release: Sendable, Equatable {
        let name: String
        /// The newest plan of the release that keeps the data.
        var plan: PlanDocument?
        /// Such a release was refused because the storage holds some.
        var wasRefused = false
    }

    private var kept: [Kept] = []
    private var release: Release?

    init() {}

    /// A run that names `name` begins.
    mutating func turn(to name: String) {
        if release?.name != name { release = nil }
    }

    /// Notes that a plan is about to be asked for; refuses one of a release
    /// that deletes data nobody was told of.
    mutating func begin(_ command: PlanCommand, _ name: String) throws(InstallFailure) {
        turn(to: name)
        kept.removeAll { $0.name == name && ($0.command == command || $0.command.isRelease && command.isRelease) }
        switch command {
        case .install, .abandon: break
        case .release(deletesData: false):
            release = Release(name: name, plan: nil, wasRefused: release?.wasRefused ?? false)
        case .release(deletesData: true):
            guard let release, let plan = release.plan, FoundData(plan, wasRefused: release.wasRefused) != nil else {
                throw InstallFailure(
                    kind: .usage,
                    message: "farcast has not found data in the storage of \(name), so a release that deletes it was not asked for"
                )
            }
        }
    }

    /// Takes the plan that came back.
    mutating func take(_ plan: PlanDocument) {
        let isOver = FoundData.isOver(by: plan)
        if plan.command.isRelease, release?.name == plan.instance {
            if isOver { release?.wasRefused = false }
            // One that keeps the data is what the next is judged by. One that
            // would delete it, and found none, ends what was found.
            if plan.command == .release(deletesData: false) { release?.plan = plan } else if isOver { release?.plan = nil }
        }
        // There is nothing it could delete, so nobody is to agree to that.
        guard plan.isConfirmable, !(isOver && plan.command == .release(deletesData: true)) else { return }
        kept.append(Kept(command: plan.command, name: plan.instance, digest: plan.digest))
    }

    /// Spends the digest a confirm is asked for with.
    mutating func spend(_ digest: String, of command: PlanCommand, _ name: String) throws(InstallFailure) {
        turn(to: name)
        guard kept.contains(Kept(command: command, name: name, digest: digest)) else {
            throw InstallFailure(
                kind: .planChanged,
                message: "This is not the newest plan that farcast made of it, or it was agreed to before, so nothing was done"
            )
        }
        kept.removeAll { $0.name == name }
        // Whatever comes of it, a release is planned again before it may ask
        // for the data.
        release?.plan = nil
    }

    /// Notes how a confirm was refused.
    mutating func refuse(_ command: PlanCommand, _ name: String, _ kind: InstallFailure.Kind) {
        guard command == .release(deletesData: false), kind == .bucketHoldsData else { return }
        release = Release(name: name, wasRefused: true)
    }

    /// Forgets every plan of what `names` has no more.
    mutating func hold(to names: CLINames) {
        kept.removeAll { names.refusal(CLINames.rule(for: $0.command, $0.name)) != nil }
        if let release, names.refusal(.recorded(release.name)) != nil { self.release = nil }
    }

    /// Forgets everything: this farcast is not the one that planned.
    mutating func clear() { self = CLIPlans() }
}

extension CLINames {
    /// The row a plan of `command` for `name` has in the table.
    static func rule(for command: PlanCommand, _ name: String) -> Rule { CLICommand.plan(CLIPlanned(command, name)).names }
}

extension CLIPlanned {
    init(_ command: PlanCommand, _ name: String) {
        self = switch command {
        case .install: .install(name)
        case .abandon: .abandon(name)
        case .release(let deletesData): .release(name, deletesData: deletesData)
        }
    }
}
