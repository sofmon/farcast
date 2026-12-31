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
    /// Nowhere yet: another farcast is at work on it, and finishes by itself.
    /// There is only to look again.
    case atWork
    /// Nothing the wizard can do.
    case explain(Reason)

    public enum Reason: Sendable, Equatable {
        /// Its `pending.yaml` cannot be read: farcast neither goes on with
        /// such an entry nor abandons it.
        case unreadable
        /// A device being added, not an install.
        case deviceAdd
        /// A state this FarCast does not know.
        case unknown
        /// What is missing of it is made in a terminal: a role of its goes
        /// another way than by this Mac's own certificate, and farcast plans
        /// the rest for that way alone.
        case anotherRoute
        /// This Mac does not hold a key for each of its roles, so it can
        /// finish nothing of it.
        case keysElsewhere
    }

    /// Whether it goes on through steps that only a farcast that can install
    /// gets to the end of, with nothing made yet. What may bill already is
    /// gone on with at once, and its plan says what this farcast cannot do.
    var needsInstaller: Bool {
        switch self {
        case .showSetup, .verifyAgain, .plan: true
        case .finishCreate, .finishParts, .finishRelease, .done, .removeOnly, .explain, .atWork: false
        }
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
        // farcast says it of the name, so of either.
        guard entry != .atWork, instance?.busy != true else {
            self = .atWork
            return
        }
        guard let instance else {
            self = entry
            return
        }
        // Beside a record that is past its install, an entry says nothing of
        // how the instance stands, whatever is wrong with the entry.
        guard instance.status == .provisioning, entry != .explain(.deviceAdd) else {
            self.init(instance)
            return
        }
        // An install handed over to its record and stopped there, whatever is
        // left of the entry: the plan finishes it from the record, and
        // farcast refuses to abandon it. Its keys may still be the entry's,
        // which farcast must read for that, so only its routes are asked for.
        // Where a cluster was asked for all the same, the entry is one that is
        // back, and the create is what did not finish.
        self = if entry == .explain(.unreadable) { entry } else if instance.identity?.isCertified == false {
            .explain(.anotherRoute)
        } else {
            instance.clusterAsked ? .finishCreate : .plan
        }
    }

    public init(_ pending: PendingInstall) {
        // Before what is wrong with it, which may be only that it is being
        // written.
        guard !pending.busy else {
            self = .atWork
            return
        }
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
        guard !instance.busy else {
            self = .atWork
            return
        }
        if instance.problem != nil {
            self = .explain(.unreadable)
            return
        }
        switch instance.status {
        // One handed over that stopped before it asked for a cluster has its
        // whole install before it, as it has with its entry still beside it.
        case .provisioning, .error: self = Self.hindrance(instance) ?? (instance.clusterAsked ? .finishCreate : .plan)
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
            self = isWhole ? .done : Self.hindrance(instance) ?? .finishParts
        }
    }

    /// Why farcast would plan no rest of `instance` on this Mac, by what its
    /// record says; nil where nothing says so. A plan that is sure to be
    /// refused is not offered.
    private static func hindrance(_ instance: InstanceListing) -> InstallResume? {
        guard let identity = instance.identity else { return .explain(.unknown) }
        if !identity.isCertified { return .explain(.anotherRoute) }
        return Set(identity.roles).isSuperset(of: [.reader, .writer]) ? nil : .explain(.keysElsewhere)
    }
}

extension InstanceIdentity {
    /// Both roles go by a certificate of the instance's own, the one way that
    /// farcast plans a whole FarCast for.
    var isCertified: Bool { readerRoute == .certificate && writerRoute == .certificate }
}
