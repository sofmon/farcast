/// The clouds FarCast is made for. It belongs to none of them: it runs in the
/// operator's own account at the one they choose, and which one that is is
/// the first thing the wizard asks (the operator's decision, 2026-12-23).
public enum CloudProvider: String, Sendable, Equatable, Hashable, CaseIterable, Identifiable {
    case google, amazon, microsoft

    public var id: String { rawValue }

    /// Who runs it, and what they call it.
    public var words: (owner: String, service: String) {
        switch self {
        case .google: ("Google", "Cloud")
        case .amazon: ("Amazon", "Web Services")
        case .microsoft: ("Microsoft", "Azure")
        }
    }

    /// As its owner writes it, always in full.
    public var name: String { "\(words.owner) \(words.service)" }

    /// Whether FarCast can be installed there: Planck, DataSphere and the
    /// installer each have an adapter for it. The others are in development.
    public var isReady: Bool { self == .google }

    /// What `farcast --provider` calls it, where farcast has an adapter for
    /// it. A cloud without one can be shown, and no command is made for it.
    public var farcastID: String? {
        switch self {
        case .google: "gke"
        case .amazon, .microsoft: nil
        }
    }
}
