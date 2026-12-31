import Foundation

/// What stands before every run of the operator's `farcast`: the settings and
/// the environment as they should be, a farcast of this app's own commit, and
/// what it lists on this Mac. The Connected view's reader and the wizard's
/// operator both go through it, so neither can leave a check out that the
/// other makes.
///
/// It holds no state and decides nothing about names: whoever goes through it
/// does.
struct CLIGate: Sendable {
    let settings: CLISettings
    /// Nil where this app was built without one: then nothing runs.
    let appCommit: String?
    let parentEnvironment: [String: String]
    let executor: any Executor
    let probe: any FileProbe
    let bundlePath: String
    /// For the install wizard alone, which begins on a Mac that has no
    /// configuration directory yet (`CLISettings.problems`).
    let directoryMayBeNew: Bool

    /// What a run is made with, once nothing stands against one.
    struct Pass: Sendable, Equatable {
        let environment: [String: String]
        let commit: String
    }

    /// Runs nothing: the settings are checked, the environment built, and
    /// the app's own commit known, or it stops here.
    func pass() throws(CLIStop) -> Pass {
        if let problem = settings.problems(probe: probe, bundlePath: bundlePath, directoryMayBeNew: directoryMayBeNew).first {
            throw .settings(ReadFailure(kind: .internal, message: "Settings need attention: \(problem.field.title): \(problem.message)"))
        }
        let environment: [String: String]
        do { environment = try ChildEnvironment.build(parent: parentEnvironment) } catch { throw .settings(error) }
        guard let appCommit else {
            throw .commit(ReadFailure(
                kind: .versionSkew,
                message: "This FarCast was built without its commit (a build from Xcode's Run button), so it cannot check "
                    + "that the farcast at \(settings.farcast) is the same commit, and reads nothing. "
                    + "Build it as the README says: FARCAST_COMMIT=<commit> on the xcodebuild line."
            ))
        }
        return Pass(environment: environment, commit: appCommit)
    }

    /// Holds the farcast that wrote a document to this app's commit.
    func check(_ stamp: CLIStamp, _ pass: Pass) throws(CLIStop) {
        guard let theirs = BuildCommit.parse(stamp.commit) else {
            throw .commit(ReadFailure(
                kind: .versionSkew,
                message: "farcast at \(settings.farcast) reports no commit ('\(stamp.commit)') and this FarCast is "
                    + "commit \(pass.commit); build both from the same commit"
            ))
        }
        guard theirs == pass.commit else {
            throw .commit(ReadFailure(
                kind: .versionSkew,
                message: "farcast at \(settings.farcast) is commit \(theirs) (\(stamp.version)) and this FarCast is "
                    + "commit \(pass.commit); build both from the same commit"
            ))
        }
    }

    /// `version` and then `instances`, each by a farcast of this commit: what
    /// this Mac holds now, by whom.
    func listing(_ pass: Pass, version: Duration, instances: Duration) async throws(CLIStop) -> CLIListing {
        let said = try await read(.version, pass, timeout: version)
        let stamp: CLIStamp
        do { stamp = try CLIDocuments.version(said) } catch { throw .unread(error) }
        try check(stamp, pass)
        let listed = try await read(.instances, pass, timeout: instances)
        let listing: CLIListing
        do { listing = try CLIDocuments.instances(listed) } catch { throw .unread(error) }
        try check(listing.stamp, pass)
        return listing
    }

    /// Runs one command to its end and hands back all that is known of it.
    func execute(
        _ command: CLICommand, _ pass: Pass, timeout: Duration?, input: StandardInput? = nil,
        line: @escaping @Sendable (String) -> Void = { _ in }
    ) async -> ExecutionResult {
        await executor.run(Invocation(
            executable: settings.farcast,
            arguments: command.arguments(configDirectory: settings.configDirectory),
            environment: pass.environment,
            kind: command.kind,
            input: input,
            timeout: timeout,
            outputLimit: CLILimits.output,
            errorLimit: CLILimits.error
        ), line: line)
    }

    /// Runs one command that reads, and returns what it printed on stdout
    /// when it exited 0; every other ending is a failure with a kind. What
    /// was cut is handed on: the documents that are read are one JSON object
    /// each, and half of one does not decode.
    func read(_ command: CLICommand, _ pass: Pass, timeout: Duration) async throws(CLIStop) -> Data {
        let result = await execute(command, pass, timeout: timeout)
        guard let ending = ending(result, of: command, timeout) else { return result.stdout }
        if case .exited = result.outcome, !result.isOutputTooLarge, let told = CLIDocuments.failure(result.stdout) {
            throw .answer(told, CLIDocuments.installFailureKind(told.kind))
        }
        throw .answer(ReadFailure(kind: ending.kind == .timeout ? .timeout : .internal, message: ending.message), ending.kind)
    }

    /// How a run ended that has no document to read, for a screen.
    struct Ending: Sendable, Equatable {
        let kind: InstallFailure.Kind
        let message: String
    }

    /// Nil for a run that exited 0 with no more output than is kept: that one
    /// has its document. farcast's own refusal is not looked for here: whoever
    /// reads the document looks for one first.
    ///
    /// `hasBegun` is whether farcast told a step of the run, and `quoting`
    /// passes on what it wrote on stderr, or something else in its place.
    func ending(
        _ result: ExecutionResult, of command: CLICommand, _ timeout: Duration?,
        hasBegun: Bool = false, quoting: (String) -> String = { $0 }
    ) -> Ending? {
        let label = command.label
        // One that does things may have done them, whatever became of it.
        let broken: InstallFailure.Kind = command.kind == .confirm || command.kind == .copy ? .answerUnread : .internal
        switch result.outcome {
        case _ where result.isOutputTooLarge, .outputTooLarge:
            return Ending(
                kind: .answerUnread, message: "farcast \(label) printed more than \(CLILimits.output >> 20) MiB, so nothing it printed was read"
            )
        case .exited(0):
            return nil
        case .exited(let code):
            let text = Self.text(result.stderr), stderr = String(quoting(text).prefix(Self.mostQuoted))
            // A Go program that crashes exits with 2 as well. That is no
            // refusal, and neither is one that came after a step. Of a read,
            // which does nothing, the two are not told apart.
            let isRefusal = command.kind == .read || (!hasBegun && !text.contains("goroutine "))
            if code == 2, isRefusal {
                return Ending(kind: .usage, message: "farcast refused the command line FarCast gave it (exit 2)" + (stderr.isEmpty ? "" : ": \(stderr)"))
            }
            return Ending(kind: broken, message: "farcast \(label) exited \(code)" + (stderr.isEmpty ? " and printed nothing" : ": \(stderr)"))
        case .signalled(let signal):
            return Ending(kind: broken, message: "farcast \(label) was stopped by signal \(signal)")
        case .timedOut:
            let within = timeout.map { " within \($0.components.seconds) seconds" } ?? ""
            return Ending(kind: .timeout, message: "farcast \(label) did not finish\(within) and was stopped")
        case .cancelled where command.kind.isWrite:
            // Nothing stops one of these for a task that was cancelled
            // (`RunRules`), so it never began.
            return Ending(kind: .notStarted, message: "farcast \(label) was not started, so nothing was done")
        case .cancelled:
            return Ending(kind: .timeout, message: "farcast \(label) was stopped before it finished")
        case .launchFailed(let why):
            return Ending(kind: .notStarted, message: "farcast at \(settings.farcast) could not be started: \(quoting(why))")
        }
    }

    /// The most of stderr that a message quotes, in characters.
    private static let mostQuoted = 1000

    /// What farcast wrote on stderr, as text, less its progress lines
    /// (`--events`), which no one is to read as they are, and trimmed. Drawn
    /// through `Display.message` where it is shown.
    static func text(_ stderr: Data) -> String {
        String(decoding: stderr, as: UTF8.self)
            .split(separator: "\n", omittingEmptySubsequences: false)
            .filter { if case .text = CLIDocuments.progress(String($0)) { true } else { false } }
            .joined(separator: "\n")
            .trimmingCharacters(in: .whitespacesAndNewlines)
    }
}

/// Where the gate stopped, with the words for it. The app's own refusal of a
/// farcast of another build stands apart: farcast has a `version_skew` of its
/// own, over a farcast older or newer than what the instance holds, and that
/// is another thing to put right.
enum CLIStop: Error, Sendable, Equatable {
    /// The paths in Settings, or the environment: nothing was started.
    case settings(ReadFailure)
    /// This farcast is of another commit than the app, or one of the two does
    /// not say.
    case commit(ReadFailure)
    /// farcast ran, or could not, and what it was asked for did not come.
    case answer(ReadFailure, InstallFailure.Kind)
    /// Its document was not one this app reads.
    case unread(ReadFailure)

    var failure: ReadFailure {
        switch self {
        case .settings(let failure), .commit(let failure), .answer(let failure, _), .unread(let failure): failure
        }
    }

    /// The same for the wizard. `isOfTheLine` is whether it was the very run
    /// that was asked for; what stops the ones made before it leaves it not
    /// begun, whatever the reason was, and only a farcast of another commit is
    /// said as itself.
    func installFailure(isOfTheLine: Bool) -> InstallFailure {
        let kind: InstallFailure.Kind = switch self {
        case .commit: .otherCommit
        // A document of another schema is another build's.
        case .unread(let failure) where failure.kind == .versionSkew: .otherCommit
        case .settings: .notStarted
        case .answer(_, let kind) where isOfTheLine: kind
        case .unread where isOfTheLine: .answerUnread
        case .answer, .unread: .notStarted
        }
        // What it was asked for is said to be left undone, since the reason is
        // another run's.
        let isBefore = if case .settings = self { false } else { kind == .notStarted && !isOfTheLine }
        return InstallFailure(kind: kind, message: isBefore ? "Nothing was begun: \(failure.message)" : failure.message)
    }
}
