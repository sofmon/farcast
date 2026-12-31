/// What this Mac holds under one name, as farcast listed it: a pending
/// install, an instance's record, or the two side by side. After a run that
/// failed it is this, and never how far the run's steps came, that says what
/// is there and may bill: a step farcast did not get to say would hide a
/// cluster.
public struct InstallStanding: Sendable, Equatable {
    public var entry: PendingInstall?
    public var record: InstanceListing?

    public init(entry: PendingInstall? = nil, record: InstanceListing? = nil) {
        self.entry = entry
        self.record = record
    }

    public init(_ name: String, in listing: InstallListing) {
        self.init(entry: listing.pending.first { $0.name == name }, record: listing.instances.first { $0.name == name })
    }

    /// farcast holds nothing of the name on this Mac.
    public var isGone: Bool { entry == nil && record == nil }

    /// Another farcast is at work on it now: one in a terminal, or one that
    /// went on after this app was quit. It finishes by itself, and records
    /// what it did. Until then what is listed here is passing, and nothing is
    /// begun beside it: farcast would refuse that (`run_in_progress`).
    public var isAtWork: Bool { entry?.busy == true || record?.busy == true }

    /// An install handed over to its record that never asked for a cluster:
    /// one that stopped there, or whose release is not done on this Mac yet.
    /// farcast alone says so. The entry beside a record does not: it can be
    /// damaged, or be back after a power cut, and an ordinary release marks a
    /// record as this one's does. One that is still at work has not stopped,
    /// and may ask at any moment. Of nothing else that has a record may it be
    /// said that nothing bills.
    public var isHandOff: Bool { record?.clusterAsked == false && !isAtWork }

    /// A cluster may be there under the name, and bill. A pending install
    /// alone has none: farcast records an instance before it asks for one.
    /// While another farcast is at work on it, it may be doing just that.
    public var clusterMayExist: Bool { (record != nil && !isHandOff) || isAtWork }

    /// It is an install that did not get as far as a cluster, by farcast's own
    /// word: a pending one that nobody has agreed to, or a hand-off that
    /// stopped. An entry that cannot be read may be neither.
    var neverAskedForACluster: Bool {
        isHandOff || (record == nil && !isAtWork && entry?.kind == .install && entry?.problem == nil)
    }

    /// A release began. farcast marks the record so before it deletes
    /// anything, and deletes nothing where it could not.
    public var isBeingReleased: Bool { record?.status == .deleting }

    /// An instance that lacks no part, by farcast's own word, and that nobody
    /// is at work on.
    public var isWhole: Bool {
        guard let record, !isAtWork, entry == nil || entry?.kind == .deviceAdd else { return false }
        return InstallResume(record) == .done
    }

    /// farcast takes a release of it from here: one it would refuse is no way
    /// out, and is not offered. It reads the record for it, and signs in with
    /// the writer's key of this Mac, but for a hand-off that stopped, whose
    /// key may still be the entry's and which deletes nothing at the
    /// provider.
    public var canBeReleased: Bool {
        guard let record, record.problem == nil, record.status != .unknown, !isAtWork else { return false }
        guard let entry else { return canDelete }
        switch entry.problem?.kind {
        // The last step of a hand-off, which a release finishes; or what is
        // back of an entry that was removed.
        case .pendingUnrecorded: return isHandOff || canDelete
        // farcast cannot tell whose an entry is that it cannot read. Beside
        // a record that is past its install it stands in nothing's way.
        case .some: return record.status != .provisioning && canDelete
        case nil: break
        }
        switch entry.kind {
        case .deviceAdd: return canDelete
        // An entry that was removed and is back holds no key any more, and
        // the record its own. Any other beside a record is one that no run of
        // farcast leaves, and it releases none.
        case .install: return entry.state == .verified && (isHandOff || canDelete)
        case .unknown: return false
        }
    }

    /// This Mac can sign in as the one who deletes it. A release that stopped
    /// may have erased the key already, once nothing was left to sign in for,
    /// and is finished without one.
    private var canDelete: Bool {
        guard record?.status != .deleting, let identity = record?.identity else { return true }
        return identity.roles.contains(.writer) && [.certificate, .googleMadeKey].contains(identity.writerRoute)
    }
}
