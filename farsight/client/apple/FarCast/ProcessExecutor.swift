#if os(macOS)
import Foundation
import Synchronization
import FarSightCore

/// Runs the operator's `farcast` (ADR 0021 decision 9, amended 2026-11-12 and
/// 2026-12-25): one Foundation `Process` per invocation, with no shell.
///
/// - The child gets exactly the invocation's executable, arguments and
///   environment, and `/` as its working directory (what a Finder launch
///   has). Its stdin is `/dev/null`, or, where the invocation has an input, a
///   pipe that holds all of it and is closed before the child starts.
/// - Its stdout and stderr are read as they arrive and always to their end,
///   since a child nobody reads stops at its next line. Stdout is kept up to
///   its limit. Stderr is handed on line by line, and its text kept up to
///   its limit; what is over is dropped, which is not a failure.
/// - What may stop a child is `RunRules`' to say, by the invocation's kind:
///   its timeout, too much on stdout, the task cancelled, or the app's
///   quitting. One that is to be stopped is asked with SIGTERM, on which
///   farcast cancels what it is doing, and is killed `grace` later if it has
///   not exited. One that is let run is sent nothing.
/// - `run` returns only once the child has exited, its output has ended (or a
///   second has passed since it exited, and then the result says that stdout
///   was cut), and it has left the live children that `terminateAll` goes
///   through when the app quits.
/// - A run that is over holds nothing: neither its invocation, whose input
///   may be a passphrase, nor its pipes.
nonisolated final class ProcessExecutor: Executor {
    /// How long a child asked to stop may take before it is killed.
    ///
    /// `grace + drain + lastLook` is the most a run takes past its timeout.
    /// FarSightKit's `ReaderDeadlineTests` holds the reader's timeouts plus
    /// 4 s under the feed's deadlines: change that test with these.
    static let grace: Duration = .seconds(3)
    /// How long `run` waits for the output to end once the child has exited:
    /// a grandchild that kept a pipe open does not hold the read up.
    static let drain: Duration = .milliseconds(750)
    /// And how long it waits once more after that, before it gives the output
    /// up. The time above passes too while the Mac sleeps or this app gets no
    /// turn. This wait begins when the app runs again, so what a child left
    /// in its pipe is read first.
    static let lastLook: Duration = .milliseconds(250)

    /// The children that have not exited yet, and those being started.
    private let live = Mutex(LiveRuns())

    func run(_ invocation: Invocation, line: @escaping @Sendable (String) -> Void) async -> ExecutionResult {
        let run = ProcessRun(invocation, line: line, executor: self)
        return await withTaskCancellationHandler {
            await run.start()
        } onCancel: {
            run.cancel()
        }
    }

    /// For the app's will-terminate, which returns straight into exit: SIGTERM
    /// every live child that quitting stops, wait up to 500 ms for them to
    /// exit, and SIGKILL the rest of those that may be killed. A copy of the
    /// storage keys is only asked, and is given the same half second to end
    /// by itself. A confirm is sent nothing and not waited for: farcast
    /// finishes without the app, and records what it did. A child that is
    /// being started just now is waited for, and gets the same once it is
    /// there. Nothing starts any more after this, or since `letStart(false)`.
    func terminateAll() {
        for pid in live.withLock({ $0.quit() }) { send(SIGTERM, to: pid) }
        let deadline = ContinuousClock.now.advanced(by: .milliseconds(500))
        while ContinuousClock.now < deadline, live.withLock({ $0.isAwaited }) {
            Thread.sleep(forTimeInterval: 0.01)
        }
        for pid in live.withLock({ $0.killable }) { send(SIGKILL, to: pid) }
    }

    /// Whether a run may start its child from now on, for a quit that is about
    /// to be: nothing starts between its last look and the app's end.
    func letStart(_ may: Bool) {
        live.withLock { live in
            if may { live.stay() } else { _ = live.quit() }
        }
    }

    /// `LiveRuns`' four, under its lock.
    fileprivate func begin() -> Bool {
        live.withLock { $0.begin() }
    }

    fileprivate func started(_ pid: Int32, _ kind: RunKind) -> StopCause? {
        live.withLock { $0.started(pid, kind) }
    }

    fileprivate func startedNothing() {
        live.withLock { $0.startedNothing() }
    }

    fileprivate func ended(_ pid: Int32) {
        live.withLock { $0.ended(pid) }
    }

    /// Sends `signal` to `pid` only while it is a live child of this
    /// executor. Darwin's kill takes no pointer.
    fileprivate func send(_ signal: Int32, to pid: Int32) {
        live.withLock { live in
            if live.isLive(pid) { _ = Darwin.kill(pid, signal) }
        }
    }
}

/// One invocation, from launch to its result. Every callback goes through a
/// lock: stderr's reads through `errors`, and each other one (stdout's reads,
/// the child's exit, the timeout, cancellation) through `state`. The first
/// time everything has ended it resumes `start`.
private nonisolated final class ProcessRun: Sendable {
    private let invocation: Invocation
    private let line: @Sendable (String) -> Void
    private let executor: ProcessExecutor
    private let state: Mutex<State>
    /// A lock of its own, since `line` is called under it: that keeps the
    /// lines in order and lets none out once the run has ended, and a `line`
    /// that cancels the run from inside does not wait for itself.
    private let errors: Mutex<Errors>

    private struct State {
        var stdout: CappedBuffer
        /// What came up while the child was live, and what is done about it.
        var watch: RunWatch
        var pid: Int32?
        var exit: ExecutionResult.Outcome?
        var stdoutEnded = false
        var stderrEnded = false
        var drained = false
        var cancelled = false
        var stopping = false
        var finished = false
        var continuation: CheckedContinuation<ExecutionResult, Never>?
        var timer: Task<Void, Never>?
        var handles: [FileHandle] = []
    }

    private struct Errors {
        var lines: ErrorLines
        var isOpen = true
    }

    /// What `finish` hands back once, outside the lock.
    private struct Ending {
        let continuation: CheckedContinuation<ExecutionResult, Never>
        let result: ExecutionResult
        let timer: Task<Void, Never>?
        let handles: [FileHandle]
    }

    init(_ invocation: Invocation, line: @escaping @Sendable (String) -> Void, executor: ProcessExecutor) {
        self.invocation = invocation
        self.line = line
        self.executor = executor
        state = Mutex(State(
            stdout: CappedBuffer(limit: invocation.outputLimit),
            watch: RunWatch(kind: invocation.kind)
        ))
        errors = Mutex(Errors(lines: ErrorLines(limit: invocation.errorLimit)))
    }

    func start() async -> ExecutionResult {
        await withCheckedContinuation { continuation in
            launch(continuation)
        }
    }

    func cancel() {
        stop(state.withLock { state in
            state.cancelled = true
            return state.watch.note(.cancelled)
        })
    }

    private func launch(_ continuation: CheckedContinuation<ExecutionResult, Never>) {
        let cancelledEarly = state.withLock { state in
            state.continuation = continuation
            return state.cancelled
        }
        if cancelledEarly {
            // Cancelled before anything ran: there is no child to wait for.
            finish { _ in ExecutionResult(outcome: .cancelled) }
            return
        }

        let stdin: FileHandle
        do {
            stdin = try Self.standardInput(invocation.input)
        } catch {
            let why = error.localizedDescription
            finish { _ in ExecutionResult(outcome: .launchFailed(why)) }
            return
        }
        let process = Process()
        process.executableURL = URL(fileURLWithPath: invocation.executable)
        process.arguments = invocation.arguments
        process.environment = invocation.environment
        process.currentDirectoryURL = URL(fileURLWithPath: "/")
        process.standardInput = stdin
        let stdout = Pipe()
        let stderr = Pipe()
        process.standardOutput = stdout
        process.standardError = stderr
        let readers = [stdout.fileHandleForReading, stderr.fileHandleForReading]
        state.withLock { $0.handles = readers }

        // At the end of its output a handle is called again and again with
        // nothing, until its handler is removed.
        stdout.fileHandleForReading.readabilityHandler = { [self] handle in
            let chunk = handle.availableData
            if chunk.isEmpty { handle.readabilityHandler = nil }
            readOutput(chunk)
        }
        stderr.fileHandleForReading.readabilityHandler = { [self] handle in
            let chunk = handle.availableData
            if chunk.isEmpty { handle.readabilityHandler = nil }
            readErrors(chunk)
        }
        process.terminationHandler = { [self] child in
            let outcome: ExecutionResult.Outcome = child.terminationReason == .uncaughtSignal
                ? .signalled(child.terminationStatus)
                : .exited(child.terminationStatus)
            exited(child.processIdentifier, outcome)
        }

        // Without a child nobody calls the termination handler, and it would
        // keep this run, its input among it, for as long as the app lives.
        func startNothing(_ outcome: ExecutionResult.Outcome) {
            process.terminationHandler = nil
            if invocation.input != nil { try? stdin.close() }
            finish { _ in ExecutionResult(outcome: outcome) }
        }
        // The app quits: what has not started is not started any more.
        guard executor.begin() else {
            startNothing(.cancelled)
            return
        }
        do {
            try process.run()
        } catch {
            executor.startedNothing()
            startNothing(.launchFailed(error.localizedDescription))
            return
        }
        // The child has its own end of the pipe now.
        if invocation.input != nil { try? stdin.close() }

        // The child may have exited already; then it is never among the live
        // ones, and nothing signals its pid. If the app began to quit while
        // it was being started, the quit's signal is this run's to send.
        let pid = process.processIdentifier
        let owed = state.withLock { state in
            state.pid = pid
            if state.exit != nil {
                executor.startedNothing()
            } else if let cause = executor.started(pid, invocation.kind) {
                _ = state.watch.note(cause)
            }
            return state.watch.action
        }
        stop(owed)

        guard let timeout = invocation.timeout else { return }
        let timer = Task { [self] in
            do {
                try await Task.sleep(for: timeout, clock: ContinuousClock())
            } catch {
                return
            }
            stop(state.withLock { state in
                guard !state.finished, state.exit == nil else { return .letRun }
                return state.watch.note(.timeout)
            })
        }
        let alreadyFinished = state.withLock { state in
            state.timer = timer
            return state.finished
        }
        if alreadyFinished { timer.cancel() }
    }

    /// What the child reads. A pipe is filled and its write end closed here,
    /// before there is a child: this process still holds the read end, so the
    /// write can raise no SIGPIPE in the app however soon the child exits,
    /// and at most 4 KiB of input (`StandardInput.maxBytes`) fit in a pipe
    /// that nobody reads yet, so it cannot wait either.
    private static func standardInput(_ input: StandardInput?) throws -> FileHandle {
        guard let input else { return .nullDevice }
        let pipe = Pipe()
        try pipe.fileHandleForWriting.write(contentsOf: input.bytes)
        try pipe.fileHandleForWriting.close()
        return pipe.fileHandleForReading
    }

    /// Does `action` to the child: nothing, or SIGTERM now, and, where it may
    /// be killed, SIGKILL after the grace period if it has not exited by
    /// then. Once per run, and only once it has a pid.
    private func stop(_ action: StopAction) {
        guard action != .letRun else { return }
        let pid: Int32? = state.withLock { state in
            guard let pid = state.pid, state.exit == nil, !state.stopping else { return nil }
            state.stopping = true
            return pid
        }
        guard let pid else { return }
        executor.send(SIGTERM, to: pid)
        guard action == .terminateThenKill else { return }
        let executor = self.executor
        Task {
            try? await Task.sleep(for: ProcessExecutor.grace, clock: ContinuousClock())
            executor.send(SIGKILL, to: pid)
        }
    }

    private func readOutput(_ chunk: Data) {
        guard !chunk.isEmpty else {
            state.withLock { $0.stdoutEnded = true }
            finishIfDone()
            return
        }
        stop(state.withLock { state in
            let wasOver = state.stdout.overflowed
            guard !state.stdout.append(chunk), !wasOver else { return .letRun }
            return state.watch.note(.outputTooLarge)
        })
    }

    private func readErrors(_ chunk: Data) {
        guard !chunk.isEmpty else {
            state.withLock { $0.stderrEnded = true }
            finishIfDone()
            return
        }
        errors.withLock { errors in
            guard errors.isOpen else { return }
            for said in errors.lines.append(chunk) { line(said) }
        }
    }

    private func exited(_ pid: Int32, _ outcome: ExecutionResult.Outcome) {
        state.withLock { state in
            state.exit = outcome
            executor.ended(pid)
        }
        finishIfDone()
        // Output still open a second after the exit is not waited for.
        Task { [self] in
            for wait in [ProcessExecutor.drain, ProcessExecutor.lastLook] {
                try? await Task.sleep(for: wait, clock: ContinuousClock())
                if state.withLock({ $0.finished }) { return }
            }
            state.withLock { $0.drained = true }
            finishIfDone()
        }
    }

    /// Once the child has exited and its output has ended, or a second has
    /// passed since. What the result says is `RunWatch`'s.
    private func finishIfDone() {
        finish { state in
            guard let exit = state.exit, state.drained || (state.stdoutEnded && state.stderrEnded) else { return nil }
            return state.watch.result(exit, stdout: state.stdout.data, hasEnded: state.stdoutEnded)
        }
    }

    /// Resumes `start` the first time `answer` has a result, and lets go of
    /// the pipes and the timer. The last of stderr goes before it, and no
    /// line after it.
    private func finish(_ answer: (State) -> ExecutionResult?) {
        let ending: Ending? = state.withLock { state in
            guard !state.finished, let continuation = state.continuation, let result = answer(state) else { return nil }
            state.finished = true
            state.continuation = nil
            let handles = state.handles
            state.handles = []
            return Ending(continuation: continuation, result: result, timer: state.timer, handles: handles)
        }
        guard let ending else { return }
        ending.timer?.cancel()
        for handle in ending.handles { handle.readabilityHandler = nil }
        var result = ending.result
        result.stderr = errors.withLock { errors in
            errors.isOpen = false
            if let last = errors.lines.end() { line(last) }
            return errors.lines.kept
        }
        ending.continuation.resume(returning: result)
    }
}
#endif
