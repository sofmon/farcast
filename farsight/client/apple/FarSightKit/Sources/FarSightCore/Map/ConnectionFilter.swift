/// Which connections the map draws.
public enum ConnectionFilter: String, CaseIterable, Sendable, Codable {
    case all
    /// Only what crosses an instance's wall: egress, the tunnel, keepers.
    case boundary
    /// Only what stays inside: app to app.
    case inside
    case off

    /// Whether `connection` is drawn with `focus` the focused app. Shrike's
    /// watch and the apps' storage lines are never drawn: Shrike's and
    /// DataSphere's cards say them. The answer does not depend on `focus`.
    public func shows(_ connection: Connection, focus: String?) -> Bool {
        switch self {
        case .off:
            return false
        case .boundary where !connection.crossesWall, .inside where connection.crossesWall:
            return false
        case .all, .boundary, .inside:
            return connection.kind != .storage && connection.kind != .watch
        }
    }
}

/// How strongly a drawn connection stands out.
public enum Emphasis: Sendable, Equatable {
    case normal
    /// It touches the focused app: drawn above everything.
    case lifted
    /// Something else is focused.
    case dimmed

    public init(_ connection: Connection, focus: String?) {
        guard let focus else { self = .normal; return }
        self = connection.from.appID == focus || connection.to.appID == focus ? .lifted : .dimmed
    }

    /// A FarCast card's emphasis, which replaces the focus's while its
    /// instance's menu is open: the lines in `lifting` are lifted and every
    /// other dims. A card that lifts no line, as TechnoCore's, leaves every
    /// line as it is.
    public init(_ connection: Connection, lifting: Set<String>) {
        guard !lifting.isEmpty else { self = .normal; return }
        self = lifting.contains(connection.id) ? .lifted : .dimmed
    }
}
