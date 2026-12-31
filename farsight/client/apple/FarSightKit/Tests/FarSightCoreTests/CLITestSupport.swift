import Foundation
import Synchronization
import Testing
@testable import FarSightCore

/// The CLI's golden vectors, copied byte for byte from
/// farsight/cli/internal/cli/testdata into this target's `Vectors` resource
/// (check.sh holds the copy to Go's).
enum Vectors {
    static func url(_ path: String) throws -> URL {
        let root = try #require(Bundle.module.url(forResource: "Vectors", withExtension: nil), "the Vectors resource is missing")
        return root.appending(path: path)
    }

    static func data(_ path: String) throws -> Data {
        try Data(contentsOf: url(path))
    }

    /// The `.json` files in one of the vector directories, or `events`'
    /// `.txt` ones, sorted. Anything else (a Finder `.DS_Store`) is not Go's
    /// and is not listed.
    static func names(_ directory: String, _ suffix: String = ".json") throws -> [String] {
        try FileManager.default.contentsOfDirectory(atPath: url(directory).path)
            .filter { $0.hasSuffix(suffix) }
            .sorted()
    }

    /// `app/argv.json`: every command line the app runs, its values left as
    /// placeholders to fill in.
    static func argv() throws -> [String: [String]] {
        try JSONDecoder().decode([String: [String]].self, from: data("app/argv.json"))
    }

    /// One of argv.json's command lines, filled in: `more` holds what goes in
    /// the placeholders that not every line has, by name.
    static func argv(_ command: String, config: String, instance: String = "", _ more: [String: String] = [:]) throws -> [String] {
        let words = try #require(argv()[command], "argv.json has no \(command)")
        let values = more.merging(["config": config, "instance": instance]) { _, given in given }
        return try words.map { word in
            guard word.hasPrefix("<"), word.hasSuffix(">") else { return word }
            return try #require(values[String(word.dropFirst().dropLast())], "\(command) has \(word), which the test gives no value")
        }
    }

    /// A vector with every `from` replaced by `to`, for a stamp that names
    /// another commit.
    static func data(_ path: String, replacing from: String, with to: String) throws -> Data {
        let text = String(decoding: try data(path), as: UTF8.self)
        #expect(text.contains(from), "\(path) has no \(from) to replace")
        return Data(text.replacingOccurrences(of: from, with: to).utf8)
    }
}

/// An executor that runs nothing: it records every invocation, its stdin
/// among it, and answers from a script keyed by the arguments.
final class ScriptedExecutor: Executor {
    /// One line of a run's stderr, `after` the one before it.
    struct Said: Sendable {
        var after: Duration = .zero
        var line: String

        init(_ line: String, after: Duration = .zero) {
            self.line = line
            self.after = after
        }
    }

    enum Step: Sendable {
        case result(ExecutionResult)
        /// Says each line in its time, then answers.
        case said([Said], then: ExecutionResult)
        /// Answers once the latch is open, whoever has stopped waiting by
        /// then, as an executor that lets its child run does.
        case held(Latch, then: ExecutionResult)
        /// Waits until the task running it is cancelled, then answers
        /// `.cancelled`, as an executor that stopped its child does.
        case hangUntilCancelled
    }

    private struct State {
        var script: [[String]: Step]
        var invocations: [Invocation] = []
        var hanging: CheckedContinuation<Void, Never>?
        var hangStarted = false
        var hangWaiters: [CheckedContinuation<Void, Never>] = []
        var cancelled = false
    }

    private let state: Mutex<State>

    init(_ script: [[String]: Step] = [:]) {
        state = Mutex(State(script: script))
    }

    /// Answers `arguments` with `step` from now on.
    func answer(_ arguments: [String], with step: Step) {
        state.withLock { $0.script[arguments] = step }
    }

    var invocations: [Invocation] {
        state.withLock { $0.invocations }
    }

    /// What each run was given on stdin, as text; nil for none.
    var inputs: [String?] {
        invocations.map { $0.input.map { String(decoding: $0.bytes, as: UTF8.self) } }
    }

    /// Whether a hanging step saw its task cancelled.
    var sawCancellation: Bool {
        state.withLock { $0.cancelled }
    }

    /// Returns once a hanging step has begun.
    func hanging() async {
        await withCheckedContinuation { (waiter: CheckedContinuation<Void, Never>) in
            let started = state.withLock { state in
                if !state.hangStarted { state.hangWaiters.append(waiter) }
                return state.hangStarted
            }
            if started { waiter.resume() }
        }
    }

    func run(_ invocation: Invocation, line: @escaping @Sendable (String) -> Void) async -> ExecutionResult {
        let step = state.withLock { state in
            state.invocations.append(invocation)
            return state.script[invocation.arguments]
        }
        switch step {
        case .result(let result)?:
            return result
        case .said(let lines, let result)?:
            for said in lines {
                if said.after > .zero { try? await Task.sleep(for: said.after) }
                line(said.line)
            }
            return result
        case .held(let latch, let result)?:
            await latch.pass()
            return result
        case .hangUntilCancelled?:
            await withTaskCancellationHandler {
                await withCheckedContinuation { (hang: CheckedContinuation<Void, Never>) in
                    let (cancelled, waiters) = state.withLock { state in
                        state.hangStarted = true
                        let waiters = state.hangWaiters
                        state.hangWaiters = []
                        if !state.cancelled { state.hanging = hang }
                        return (state.cancelled, waiters)
                    }
                    for waiter in waiters { waiter.resume() }
                    if cancelled { hang.resume() }
                }
            } onCancel: {
                let hang = state.withLock { state in
                    state.cancelled = true
                    let hang = state.hanging
                    state.hanging = nil
                    return hang
                }
                hang?.resume()
            }
            return ExecutionResult(outcome: .cancelled)
        case nil:
            return ExecutionResult(outcome: .launchFailed("the test scripted no answer to \(invocation.arguments)"))
        }
    }
}

/// Holds whoever comes to it until it is opened, and tells when someone has
/// come. A cancelled task waits like any other.
actor Latch {
    private var isOpen = false
    private var hasCome = false
    private var held: [CheckedContinuation<Void, Never>] = []
    private var watchers: [CheckedContinuation<Void, Never>] = []

    func pass() async {
        hasCome = true
        for watcher in watchers { watcher.resume() }
        watchers = []
        guard !isOpen else { return }
        await withCheckedContinuation { held.append($0) }
    }

    /// Returns once someone has come to it.
    func reached() async {
        guard !hasCome else { return }
        await withCheckedContinuation { watchers.append($0) }
    }

    func open() {
        isOpen = true
        for one in held { one.resume() }
        held = []
    }
}

/// The file system as a table: a path's entry, after following `links`.
struct FakeProbe: FileProbe {
    var entries: [String: FileEntry] = [:]
    /// A path and the path it resolves to.
    var links: [String: String] = [:]

    func entry(at path: String) -> FileEntry {
        entries[links[path] ?? path] ?? .missing
    }

    func resolved(_ path: String) -> String? {
        let target = links[path] ?? path
        return entries[target] == nil ? nil : target
    }
}

/// A Mac set up as Settings expects, as a table.
enum Fixture {
    static let appCommit = "0e54eb1"
    static let bundlePath = "/Applications/FarCast.app"
    static let home = "/Users/op"

    static let settings = CLISettings(
        farcast: "/Users/op/src/farcast/bin/farcast",
        configDirectory: "/Users/op/Library/Application Support/farcast"
    )

    static let executable = FileEntry.file(executable: true, worldWritable: false)
    static let directory = FileEntry.directory(worldWritable: false)

    /// Both paths in `settings` as they should be, and farcast's directory.
    static func probe(for settings: CLISettings = settings) -> FakeProbe {
        var entries: [String: FileEntry] = [:]
        if !settings.farcast.isEmpty {
            entries[settings.farcast] = executable
            if let parent = ChildEnvironment.directory(of: settings.farcast) { entries[parent] = directory }
        }
        if !settings.configDirectory.isEmpty {
            entries[settings.configDirectory] = directory
        }
        return FakeProbe(entries: entries)
    }

    /// The app's own environment, with what must never reach farcast in it:
    /// a gcloud configuration and a debug setting among them.
    static let parent: [String: String] = [
        "HOME": home,
        "PATH": "/usr/bin:/bin",
        "TMPDIR": "/var/folders/xy/T/",
        "LANG": "en_US.UTF-8",
        "KUBECONFIG": "/Users/op/.kube/config",
        "CLOUDSDK_CONFIG": "/elsewhere",
        "GODEBUG": "http2debug=2",
    ]

    static func reader(
        _ executor: ScriptedExecutor,
        settings: CLISettings = settings,
        appCommit: String? = appCommit,
        parent: [String: String] = parent,
        probe: FakeProbe? = nil,
        directoryMayBeNew: Bool = false
    ) -> CLIReader {
        CLIReader(
            settings: settings,
            appCommit: appCommit,
            parentEnvironment: parent,
            executor: executor,
            probe: probe ?? Self.probe(for: settings),
            bundlePath: bundlePath,
            directoryMayBeNew: directoryMayBeNew
        )
    }

    /// The one that runs the wizard's steps, on the same Mac.
    static func `operator`(
        _ executor: ScriptedExecutor,
        appCommit: String? = appCommit,
        probe: FakeProbe? = nil,
        deadlines: CLIDeadlines = CLIDeadlines()
    ) -> CLIOperator {
        CLIOperator(
            settings: settings, appCommit: appCommit, parentEnvironment: parent, executor: executor,
            probe: probe ?? Self.probe(), bundlePath: bundlePath, deadlines: deadlines
        )
    }

    /// An executor that answers `version` with the version vector,
    /// `instances` with `instances`, and `world` for each name in `worlds`.
    static func executor(
        settings: CLISettings = settings,
        instances: String = "instances/unreadable.json",
        worlds: [String: Step] = [:]
    ) throws -> ScriptedExecutor {
        let config = settings.configDirectory
        var script: [[String]: Step] = [
            try Vectors.argv("version", config: config): .result(exited(0, try Vectors.data("version/version.json"))),
            try Vectors.argv("instances", config: config): .result(exited(0, try Vectors.data(instances))),
        ]
        for (name, step) in worlds {
            script[try Vectors.argv("world", config: config, instance: name)] = step
        }
        return ScriptedExecutor(script)
    }

    typealias Step = ScriptedExecutor.Step

    static func exited(_ code: Int32, _ stdout: Data = Data(), stderr: String = "") -> ExecutionResult {
        ExecutionResult(outcome: .exited(code), stdout: stdout, stderr: Data(stderr.utf8))
    }
}

/// The failure `body` throws, or nil when it throws none. Anything thrown
/// that is not a `ReadFailure` is an issue: the CLI's documents and the
/// reader throw nothing else.
func failure(_ body: () throws -> Void) -> ReadFailure? {
    do {
        try body()
        return nil
    } catch let failure as ReadFailure {
        return failure
    } catch {
        Issue.record("threw \(error), not a ReadFailure")
        return nil
    }
}

/// The failure `body` throws, or nil when it throws none.
func awaitFailure(_ body: () async throws -> Void) async -> ReadFailure? {
    do {
        try await body()
        return nil
    } catch let failure as ReadFailure {
        return failure
    } catch {
        Issue.record("threw \(error), not a ReadFailure")
        return nil
    }
}
