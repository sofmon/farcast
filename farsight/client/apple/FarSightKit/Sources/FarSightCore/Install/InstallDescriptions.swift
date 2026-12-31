/// What the wizard's values say of themselves where one is printed: into a
/// log, a crash's report or a failed test. None says a digest or a setup's
/// line, which Swift's own description of each would.

extension PlanDocument: CustomReflectable {
    /// All of it but its digest.
    public var customMirror: Mirror {
        Mirror(self, children: [
            "command": command, "instance": instance, "digest": "(not shown)", "project": project, "region": region,
            "cluster": cluster, "facts": facts, "blocks": blocks,
        ], displayStyle: .struct)
    }
}

extension PastedLine: CustomStringConvertible, CustomDebugStringConvertible, CustomReflectable {
    public var description: String {
        switch self {
        case .empty: "empty"
        case .whole: "a whole line (not shown)"
        case .joined: "a line put together again (not shown)"
        case .bareNumber: "a number alone"
        case .refused(let why): "refused: \(why)"
        }
    }
    public var debugDescription: String { description }
    public var customMirror: Mirror { Mirror(self, children: []) }
}

/// The box it holds may have the line in it, and its plan has a digest.
extension InstallFlow: CustomStringConvertible, CustomDebugStringConvertible, CustomReflectable {
    public var description: String { "the wizard at \(screen)" }
    public var debugDescription: String { description }
    public var customMirror: Mirror { Mirror(self, children: []) }
}
