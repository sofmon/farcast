/// Where an install that stopped goes on from, read from farcast's listing
/// and never from the app's memory of a past run (§9).
public enum InstallResume: Sendable, Equatable {
    /// The setup was made or shown: show it again (S4).
    case showSetup
    /// The line came back and was not accepted yet (S6).
    case verifyAgain
    /// Verified: the cost question (S7).
    case plan
    /// The create did not finish: farcast finishes it by plan, or it is
    /// released. The cluster may exist, and bill, either way.
    case finishCreate
    /// The cluster runs, and not every part of FarCast is on it: farcast
    /// finishes it by plan (S7).
    case finishParts
    /// A release began and did not finish.
    case finishRelease
    /// Nothing left to do.
    case done
    /// Only removing it is left.
    case removeOnly
    /// Nothing the wizard can do.
    case explain(Reason)

    public enum Reason: Sendable, Equatable {
        /// Its `pending.yaml` cannot be read (docs/backlog.md B83).
        case unreadable
        /// A device being added, not an install.
        case deviceAdd
        /// A state this FarCast does not know.
        case unknown
    }

    /// Where `name` goes on from, as `listing` has it; nil when it has not.
    public init?(_ name: String, in listing: InstallListing) {
        let instance = listing.instances.first { $0.name == name }
        guard let pending = listing.pending.first(where: { $0.name == name }) else {
            guard let instance else { return nil }
            self.init(instance)
            return
        }
        let entry = InstallResume(pending)
        guard let instance, entry != .explain(.unreadable) else {
            self = entry
            return
        }
        // A record beside its entry is an install handed over and stopped
        // there, whatever is left of the entry: the plan finishes it from
        // the record, and farcast refuses to abandon it.
        self = instance.status == .provisioning && entry != .explain(.deviceAdd) ? .plan : InstallResume(instance)
    }

    public init(_ pending: PendingInstall) {
        if let problem = pending.problem {
            self = problem.kind == .pendingUnrecorded ? .removeOnly : .explain(.unreadable)
            return
        }
        switch pending.kind {
        case .deviceAdd: self = .explain(.deviceAdd)
        case .unknown: self = .explain(.unknown)
        case .install:
            switch pending.state {
            case .keysMade, .setupShown: self = .showSetup
            case .coordinatesReceived: self = .verifyAgain
            case .verified: self = .plan
            case .unknown: self = .explain(.unknown)
            }
        }
    }

    public init(_ instance: InstanceListing) {
        if instance.problem != nil {
            self = .explain(.unreadable)
            return
        }
        switch instance.status {
        case .provisioning, .error: self = .finishCreate
        case .deleting: self = .finishRelease
        case .unknown: self = .explain(.unknown)
        // Only an install writes either word, so an instance not reachable
        // at its create says so for good: what was deployed since decides.
        case .running, .unreachable:
            // farcast plans the rest by its `missing`, and none where that is
            // empty, so a word this build has no part for counts too. An
            // older farcast is gone by its components and its reader.
            let isWhole = instance.missing?.isEmpty
                ?? (InstallPart.up(instance).count == InstallPart.allCases.count && instance.reader == .granted)
            self = isWhole ? .done : .finishParts
        }
    }
}
