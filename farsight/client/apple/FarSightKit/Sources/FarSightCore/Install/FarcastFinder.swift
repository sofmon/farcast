/// A copy of farcast on this Mac, and what is wrong with it.
public struct FarcastCandidate: Sendable, Equatable, Identifiable {
    public var path: String
    /// Why it cannot be run, in Settings' words; nil when it can.
    public var problem: String?
    public var id: String { path }

    public init(path: String, problem: String? = nil) {
        self.path = path
        self.problem = problem
    }
}

/// Looks for farcast in a fixed set of places, until the app carries it (7.1;
/// docs/design/install-wizard-design.md §6, Q12). It asks the file system
/// what is there and runs nothing. What it finds is offered, never chosen:
/// a path the app picked by itself would be a place to plant a tool (ADR
/// 0021 decision 6).
///
/// It looks in no folder macOS guards, Downloads among them, so a farcast a
/// browser just saved is not found. Settings would refuse that one anyway:
/// it is not executable yet.
public enum FarcastFinder {
    static let names = ["farcast", "farcast-darwin-arm64", "farcast-darwin-amd64"]

    static func directories(home: String) -> [String] {
        var home = home
        while home.hasSuffix("/") { home.removeLast() }
        return ["/opt/homebrew/bin", "/usr/local/bin"] + ["bin", ".local/bin", "go/bin"].map { "\(home)/\($0)" }
    }

    /// Every file of farcast's name in the fixed places, in their order,
    /// each held to Settings' own rules.
    public static func candidates(home: String, probe: any FileProbe, bundlePath: String) -> [FarcastCandidate] {
        directories(home: home).flatMap { directory in names.map { "\(directory)/\($0)" } }.compactMap { path in
            if probe.entry(at: path) == .missing { return nil }
            let problem = CLISettings(farcast: path).problems(probe: probe, bundlePath: bundlePath).first { $0.field == .farcast }
            return FarcastCandidate(path: path, problem: problem?.message)
        }
    }
}
