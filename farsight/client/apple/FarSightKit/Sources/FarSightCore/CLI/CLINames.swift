/// What each line of farcast's may name, held to what farcast itself last
/// said: the listing that the operator read just before the line, and its last
/// offer to an install. Whatever a screen asks for, a line that names anything
/// else is not run.
///
/// | The line | What it may name |
/// |---|---|
/// | `version`, `instances`, `install --check` alone | nothing |
/// | `install --check` with inputs, and a new setup | a name the operator chose, a region of the last offer, a limit, and a new project or an ID they typed |
/// | the setup again, the verification, an install's and an abandon's plan and confirm | a pending install's name, or an instance's |
/// | a release's plan and confirm | an instance's name |
/// | `world`, and the copy of the storage keys | an instance's name, with no pending entry beside it |
///
/// The name of a device add goes in none of them, also where it stands in the
/// place of one that the operator chose. Beside an instance of the same name
/// it is the instance that is meant.
struct CLINames: Sendable, Equatable {
    /// What a line names, by the table above.
    enum Rule: Sendable, Equatable {
        case nothing
        case chosen(InstallInputs, makesKeys: Bool)
        case held(String)
        case recorded(String)
        case readable(String)

        /// The name in it.
        var name: String? {
            switch self {
            case .nothing: nil
            case .chosen(let inputs, _): inputs.name
            case .held(let name), .recorded(let name), .readable(let name): name
            }
        }
    }

    /// The names of the records.
    private let instances: Set<String>
    /// The names of what is pending and an install's. What is left of one that
    /// says nothing of itself any more is among them, since only its removal
    /// is left; one that cannot be read is not, since it may be a device add.
    private let installs: Set<String>
    private let deviceAdds: Set<String>
    /// As the Connected view reads them (`CLIListing.readableNames`).
    private let readable: Set<String>
    private let offer: InstallOffer?

    init(_ listing: CLIListing, offer: InstallOffer?) {
        instances = Set(listing.instances.map(\.name))
        installs = Set(listing.pending.filter { $0.kind == .install || $0.problem?.kind == .pendingUnrecorded }.map(\.name))
        deviceAdds = Set(listing.pending.filter { $0.kind == .deviceAdd }.map(\.name)).subtracting(instances)
        readable = listing.readableNames
        self.offer = offer
    }

    /// Why `rule` is not met; nil where it is.
    func refusal(_ rule: Rule) -> InstallFailure? {
        switch rule {
        case .nothing: nil
        case .chosen(let inputs, let makesKeys): refusal(of: inputs, makesKeys: makesKeys)
        case .held(let name): instances.union(installs).contains(name) ? shape(name) : Self.unlisted(name)
        case .recorded(let name): instances.contains(name) ? shape(name) : Self.unlisted(name)
        case .readable(let name): readable.contains(name) ? shape(name) : Self.unlisted(name)
        }
    }

    private func refusal(of inputs: InstallInputs, makesKeys: Bool) -> InstallFailure? {
        if let why = shape(inputs.name) { return why }
        if deviceAdds.contains(inputs.name) {
            return InstallFailure(kind: .nameTaken, message: "\(inputs.name) is the name of a device add on this Mac")
        }
        guard let offer, offer.catalogue.region(inputs.region) != nil else {
            return Self.refused("\(inputs.region) is not one of the regions that farcast offered")
        }
        guard (1...World.maxCents).contains(inputs.costLimitCents) else { return Self.refused("the monthly limit is not a sum farcast could hold") }
        if case .existing(let id) = inputs.project, !SetupLines.matches(.project, id) { return Self.refused("the project is not one's ID") }
        // It makes keys for an install that this farcast could not finish.
        guard !makesKeys || offer.ability.canInstall else { return Self.refused("this farcast cannot install") }
        return nil
    }

    /// The one shape that farcast gives a name.
    private func shape(_ name: String) -> InstallFailure? {
        InstanceName.isReadable(name) ? nil : Self.refused("\(name) is not a name that farcast could have given")
    }

    private static func unlisted(_ name: String) -> InstallFailure {
        InstallFailure(kind: .notFound, message: "farcast lists nothing here by the name of \(name) that this could be done to, so nothing was run")
    }

    private static func refused(_ why: String) -> InstallFailure {
        InstallFailure(kind: .usage, message: "\(why), so nothing was run")
    }
}

extension CLICommand {
    /// Its row of the table (`CLINames`).
    var names: CLINames.Rule {
        switch self {
        case .version, .instances, .offer: .nothing
        case .check(let chosen): .chosen(chosen.inputs, makesKeys: false)
        case .setup(let chosen): .chosen(chosen.inputs, makesKeys: true)
        case .show(let name), .verify(let name, _): .held(name)
        case .plan(let planned), .confirm(let planned, _): planned.names
        case .world(let name), .exportKeys(let name, _): .readable(name)
        }
    }
}

extension CLIPlanned {
    fileprivate var names: CLINames.Rule {
        switch self {
        case .install(let name), .abandon(let name): .held(name)
        case .release(let name, _): .recorded(name)
        }
    }
}
