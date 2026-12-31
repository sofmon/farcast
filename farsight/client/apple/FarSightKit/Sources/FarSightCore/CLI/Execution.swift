import Foundation

/// Runs one `farcast` invocation to its end. Never throws: a launch failure is
/// an outcome.
///
/// What may stop the child before that is `RunRules`' to say, by the
/// invocation's kind. A read whose task is cancelled is asked to stop
/// (SIGTERM), killed after a grace period, and comes back `.cancelled` once
/// the child has exited. A confirm is let run: `run` returns when the child
/// has ended by itself, and says how, whoever stopped waiting. A run whose
/// task was cancelled before anything started starts nothing and is
/// `.cancelled`, whatever its kind.
///
/// The macOS app supplies the one that starts a process; this package runs
/// none.
public protocol Executor: Sendable {
    /// `line` is called with each line the child writes on stderr, without
    /// its newline: in order, as it arrives, from any thread, and never once
    /// `run` has returned. It is to come back at once, since a child whose
    /// stderr nobody reads stops at its next line.
    func run(_ invocation: Invocation, line: @escaping @Sendable (String) -> Void) async -> ExecutionResult
}

extension Executor {
    /// A run whose lines nobody waits for: what is kept of them is in the
    /// result.
    public func run(_ invocation: Invocation) async -> ExecutionResult {
        await run(invocation) { _ in }
    }
}

/// One invocation. Only this module can make one (`CLICommand`), so nothing the
/// app holds can ask an executor to run anything else (ADR 0021 Verification 5).
///
/// Its description names its program and its kind alone: a plan's digest is
/// among its arguments, and so is the project of an install.
public struct Invocation: Sendable, Equatable, CustomStringConvertible, CustomDebugStringConvertible, CustomReflectable {
    /// The confirmed absolute path to farcast.
    public let executable: String
    /// argv[1...].
    public let arguments: [String]
    /// The whole environment; nothing is inherited.
    public let environment: [String: String]
    /// What may stop it (`RunRules`).
    public let kind: RunKind
    /// What the child reads on stdin; nil is `/dev/null`.
    public let input: StandardInput?
    /// Nil sets no limit: farcast bounds a confirm itself.
    public let timeout: Duration?
    /// Stdout bytes kept; more is `isOutputTooLarge`.
    public let outputLimit: Int
    /// Bytes kept of stderr's text; more is dropped.
    public let errorLimit: Int

    init(
        executable: String,
        arguments: [String],
        environment: [String: String],
        kind: RunKind,
        input: StandardInput? = nil,
        timeout: Duration?,
        outputLimit: Int,
        errorLimit: Int
    ) {
        self.executable = executable
        self.arguments = arguments
        self.environment = environment
        self.kind = kind
        self.input = input
        self.timeout = timeout
        self.outputLimit = outputLimit
        self.errorLimit = errorLimit
    }

    public var description: String { "a run of \(executable) that is a \(kind); its words are not shown" }
    public var debugDescription: String { description }
    public var customMirror: Mirror { Mirror(self, children: []) }
}

/// What a run is handed on its stdin: the line the setup's block printed, or
/// the passphrase of a copy of the storage keys. It is written whole into a
/// pipe that is closed before farcast starts, so farcast reads it to its end
/// and nothing here ever waits on it.
///
/// It never prints its bytes: not in a description, a debugger's, a dump or
/// a failed test's.
public struct StandardInput: Sendable, Equatable, CustomStringConvertible, CustomDebugStringConvertible, CustomReflectable {
    /// farcast reads no more than this for either, and a pipe holds it
    /// without a reader.
    public static let maxBytes = 4 << 10

    /// For the executor alone.
    public let bytes: Data

    /// Nil for more than `maxBytes`: nothing is cut, and nothing runs.
    init?(_ text: String) {
        guard text.utf8.count <= Self.maxBytes else { return nil }
        bytes = Data(text.utf8)
    }

    /// A passphrase is never longer than `maxBytes` (`Passphrase.mostBytes`).
    init(_ passphrase: Passphrase) { bytes = passphrase.withBytes { Data($0) } }

    public var description: String { "StandardInput (not shown)" }
    public var debugDescription: String { description }
    public var customMirror: Mirror { Mirror(self, children: []) }
}

/// How an invocation ended, and what it printed.
public struct ExecutionResult: Sendable, Equatable {
    public enum Outcome: Sendable, Equatable {
        case exited(Int32)
        case signalled(Int32)
        /// Stopped at `Invocation.timeout`.
        case timedOut
        /// Stopped because stdout passed `Invocation.outputLimit`.
        case outputTooLarge
        /// Stopped because its task was cancelled, or never started.
        case cancelled
        case launchFailed(String)
    }

    public var outcome: Outcome
    /// Empty where `isOutputTooLarge`, and only what came of it where
    /// `isOutputCut`: a document cut short is none.
    public var stdout: Data
    /// What farcast said on stderr but its progress lines, up to
    /// `Invocation.errorLimit`.
    public var stderr: Data
    /// Whether stdout passed `Invocation.outputLimit`. It stands beside the
    /// outcome, since a run that is let run to its end still says how it
    /// ended.
    public var isOutputTooLarge: Bool
    /// Whether the run was given up before stdout had ended, so that some of
    /// what farcast printed may be missing. That is not farcast printing
    /// nonsense: the outcome is farcast's own, and it did what it says. A
    /// release's text for the setup is nowhere but in that document, so what
    /// came of it is kept.
    public var isOutputCut: Bool

    public init(
        outcome: Outcome, stdout: Data = Data(), stderr: Data = Data(), isOutputTooLarge: Bool = false, isOutputCut: Bool = false
    ) {
        self.outcome = outcome
        self.stdout = stdout
        self.stderr = stderr
        self.isOutputTooLarge = isOutputTooLarge || outcome == .outputTooLarge
        self.isOutputCut = isOutputCut
    }
}

/// What happened to one run while its child was live, and so what its result
/// says. The executor asks it what to do; it does nothing itself.
public struct RunWatch: Sendable, Equatable {
    public let kind: RunKind
    /// What is to be done to the child by now, for all that was noted: a kind
    /// is stopped in one way or let run, and a cause that lets it run takes
    /// nothing back.
    public private(set) var action: StopAction = .letRun
    private var isOutputTooLarge = false
    /// What it was stopped for. A cause that lets it run is none.
    private var stoppedFor: Set<StopCause> = []

    public init(kind: RunKind) {
        self.kind = kind
    }

    /// Notes that `cause` came, and says what to do to the child for it.
    public mutating func note(_ cause: StopCause) -> StopAction {
        if cause == .outputTooLarge { isOutputTooLarge = true }
        let action = RunRules.action(for: cause, of: kind)
        guard action != .letRun else { return action }
        stoppedFor.insert(cause)
        self.action = action
        return action
    }

    /// The run's result once its child has ended with `exit`: what it was
    /// stopped for, too much output first, then its timeout, then a cancelled
    /// task; else how the child ended. `hasEnded` says whether stdout was read
    /// to its end, or given up before it. That is said only of an output that
    /// is handed on: one that was dropped is no cut one.
    public func result(_ exit: ExecutionResult.Outcome, stdout: Data, hasEnded: Bool) -> ExecutionResult {
        let causes: [(StopCause, ExecutionResult.Outcome)] = [
            (.outputTooLarge, .outputTooLarge), (.timeout, .timedOut), (.cancelled, .cancelled),
        ]
        let stopped = causes.first { stoppedFor.contains($0.0) }?.1
        let isKept = stopped == nil && !isOutputTooLarge
        return ExecutionResult(
            outcome: stopped ?? exit,
            stdout: isKept ? stdout : Data(),
            isOutputTooLarge: isOutputTooLarge,
            isOutputCut: isKept && !hasEnded
        )
    }
}

/// Bytes kept up to a limit. `append` returns false once the total would pass it,
/// keeping only the first `limit` bytes.
public struct CappedBuffer: Sendable, Equatable {
    public let limit: Int
    public private(set) var data: Data
    public private(set) var overflowed: Bool

    public init(limit: Int) {
        self.limit = max(limit, 0)
        data = Data()
        overflowed = false
    }

    public mutating func append(_ chunk: Data) -> Bool {
        let room = limit - data.count
        guard chunk.count <= room else {
            data.append(chunk.prefix(max(room, 0)))
            overflowed = true
            return false
        }
        data.append(chunk)
        return !overflowed
    }
}

/// A child's stderr as it arrives. Every line is handed on, and of the text
/// what is no progress line of farcast's (`--events`) is kept up to a limit:
/// a long run beats every 15 seconds, and the beats would fill the room that
/// the words which say why it failed are to have.
public struct ErrorLines: Sendable, Equatable {
    private var splitter = LineSplitter(limit: CLILimits.line)
    private var text: CappedBuffer

    public init(limit: Int) {
        text = CappedBuffer(limit: limit)
    }

    /// Every line `chunk` ends.
    public mutating func append(_ chunk: Data) -> [String] {
        let lines = splitter.append(chunk)
        for line in lines { keep(line, "\n") }
        return lines
    }

    /// The last line, where the child ended without a newline.
    public mutating func end() -> String? {
        guard let line = splitter.end() else { return nil }
        keep(line, "")
        return line
    }

    /// The text kept so far.
    public var kept: Data { text.data }

    private mutating func keep(_ line: String, _ ending: String) {
        guard case .text = CLIDocuments.progress(line) else { return }
        _ = text.append(Data((line + ending).utf8))
    }
}

/// How much of `farcast`'s output is kept.
public enum CLILimits {
    /// 8 MiB of stdout: the 200-host vector is 68 KB.
    public static let output = 8 << 20
    /// 64 KiB of stderr's text.
    public static let error = 64 << 10
    /// 16 KiB of one line of stderr: farcast's own lines are far shorter.
    public static let line = 16 << 10
}
