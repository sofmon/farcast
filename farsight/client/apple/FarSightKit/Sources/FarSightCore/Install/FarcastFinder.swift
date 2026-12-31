/// A copy of farcast on this Mac, and what the file system says of it. What
/// it is good for only the copy itself can say, once the operator has picked
/// it and had it run (`InstallOffer.Ability`).
public struct FarcastCandidate: Sendable, Equatable, Identifiable {
    public enum Verdict: Sendable, Equatable {
        /// It may be picked, and run once the operator asks for it.
        case usable
        /// Settings' rules refuse it.
        case refused(SettingsProblem.Reason)
    }

    /// Where it was found or chosen, which is how it is run.
    public var path: String
    /// The file at the end of its links: two paths to one are one copy.
    public var file: String
    public var verdict: Verdict
    public var id: String { path }
    public var isUsable: Bool { verdict == .usable }

    public init(path: String, file: String? = nil, verdict: Verdict = .usable) {
        self.path = path
        self.file = file ?? path
        self.verdict = verdict
    }
}

/// Looks for farcast in a fixed set of places, until the app carries it (7.1;
/// docs/design/install-wizard-design.md §6, Q12), and at a file the operator
/// chose. It asks the file system what is there and runs nothing. What it
/// finds is offered, never chosen: a path the app picked by itself would be a
/// place to plant a tool (ADR 0021 decision 6).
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

    /// Every file of farcast's name in the fixed places, in their order, and
    /// then those the operator chose before, each held to Settings' own rules.
    public static func candidates(home: String, probe: any FileProbe, bundlePath: String, chosen: [String] = []) -> [FarcastCandidate] {
        let found = directories(home: home).flatMap { directory in names.map { "\(directory)/\($0)" } }
            .filter { probe.entry(at: $0) != .missing }
        return (found + chosen).reduce(into: []) { list, path in
            list = adding(candidate(at: path, probe: probe, bundlePath: bundlePath), to: list)
        }
    }

    /// The file at `path`, which the operator chose: whatever it is, with
    /// what is wrong with it.
    public static func candidate(at path: String, probe: any FileProbe, bundlePath: String) -> FarcastCandidate {
        let problem = CLISettings(farcast: path).problems(probe: probe, bundlePath: bundlePath).first { $0.field == .farcast }
        return FarcastCandidate(path: path, file: probe.resolved(path), verdict: problem.map { .refused($0.reason) } ?? .usable)
    }

    /// `list` with `candidate` in it. Of two paths to one file the first
    /// stays, unless only the other may be picked.
    static func adding(_ candidate: FarcastCandidate, to list: [FarcastCandidate]) -> [FarcastCandidate] {
        guard let same = list.firstIndex(where: { $0.file == candidate.file }) else { return list + [candidate] }
        guard !list[same].isUsable, candidate.isUsable else { return list }
        var list = list
        list[same] = candidate
        return list
    }
}
