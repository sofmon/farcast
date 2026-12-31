/// Whether an instance's storage is open: what `farcast instances` does not
/// say, since it reads this Mac's files alone. farcast says it once as an
/// install ends, and `farcast world` says it of an instance that runs. An
/// application can store nothing until all of its storage is open.
public enum StorageState: Sendable, Equatable, CaseIterable {
    /// All of it answers, and none of it is locked.
    case open
    /// Not seen ready yet, or open on a part of it alone.
    case starting
    /// It answers, and no part of it is open: that stays so until it is
    /// opened from a terminal. The app has no line that opens it (ADR 0021
    /// decision 9).
    case locked
    /// Nothing says how it stands.
    case unknown

    /// How it stood as an install ended; nil where farcast does not say that
    /// there is one.
    init?(_ result: ResultDocument) {
        switch result.parts.first(where: { $0.name == InstallPart.datasphere.word })?.state {
        case .up: self = .open
        case .starting: self = .starting
        case .sealed: self = .locked
        case .missing, .unknown, nil: return nil
        }
    }

    /// How `world`, read from `instance` alone, has it. `farcast world` says
    /// it in three places: whether its workload runs, whether every copy of
    /// it answered, and an alert that counts those that answered locked. It
    /// is open only where all three were read and say so: a section that was
    /// not read is no word that nothing is wrong.
    public init(_ world: World, of instance: String) {
        let id = SystemComponent.appID(.storage, in: instance), read = world.instances.first { $0.id == instance }
        if let alert = world.alerts.first(where: { $0.kind == .sealed && $0.subject == .app(id) }) {
            // farcast raises it for a single copy too. A count this build
            // cannot read is taken for all of them.
            let isPart = SystemGlance.sealScope(alert.title).map { $0.n < $0.of } ?? false
            self = isPart ? .starting : .locked
            return
        }
        self = switch read?.groups.lazy.flatMap(\.apps).first(where: { $0.id == id })?.state {
        case .starting: .starting
        case .running: read?.problem(in: .seal) == nil ? .open : .unknown
        case .stopped, .notDeployed, .unknown, nil: .unknown
        }
    }
}
