import Foundation
import Observation
import FarSightCore

/// The install wizard's state and its runs, one object for the whole app: a
/// closed window stops no run, and an opened one finds the wizard where it
/// was (§6, "Who owns a run").
///
/// The logic is `InstallFlow`'s. This holds it, starts the runs it asks for
/// and hands back what they say. A read that the flow lets go of is cancelled,
/// so no farcast works on for an answer nobody waits for. Any other run is
/// never cancelled, by a press, a closed window or a new wizard: it goes to
/// its end and is heard.
@Observable
public final class InstallModel {
    public private(set) var flow: InstallFlow {
        didSet {
            runs.hold(flow.onlyCopy)
            changed?()
            // Emptied by the operator, or by the wizard as it turned to
            // something else: that paste is over.
            if flow.pasted.isEmpty, !oldValue.pasted.isEmpty { watch.forget() }
            guard flow.screen != oldValue.screen else { return }
            copied = []
            opened = []
        }
    }
    /// When the run in progress began; nil while none is.
    private(set) var runningSince: Date?
    /// The texts copied on this screen, so a guide can move on.
    private(set) var copied: Set<String> = []
    /// The last of them, for two seconds: its button says "Copied" that
    /// long and no longer, since the clipboard may soon hold something else.
    private(set) var justCopied: String?
    /// The addresses handed to the opener on this screen.
    private(set) var opened: Set<ConsoleAddress> = []

    /// Told of every change, and of a new wizard: how the steps follow it,
    /// whether or not a window is open.
    @ObservationIgnored var changed: (() -> Void)?
    @ObservationIgnored var restarted: (() -> Void)?

    /// A run at work, told from another of the same command by its number.
    private struct Run {
        var number: Int
        var work: Task<InstallReply, Never>
    }

    @ObservationIgnored private var runner: any InstallRunner
    @ObservationIgnored private let runs: AppRuns
    @ObservationIgnored private let open: (ConsoleAddress) -> Void
    @ObservationIgnored private let pasteboard: any TextPasteboard
    @ObservationIgnored private var watch = PasteWatch()
    @ObservationIgnored private var forgetting: Task<Void, Never>?
    /// The one the flow waits for: what any other says is no longer heard.
    @ObservationIgnored private var live: Run?
    @ObservationIgnored private var started = 0

    /// `runs` is the app's ledger, where the runner runs a real farcast.
    public init(
        flow: InstallFlow, runner: any InstallRunner, runs: AppRuns = AppRuns(),
        open: @escaping (ConsoleAddress) -> Void, pasteboard: any TextPasteboard
    ) {
        self.flow = flow
        self.runner = runner
        self.runs = runs
        self.open = open
        self.pasteboard = pasteboard
    }

    /// Puts the wizard back at its first screen, over another runner: the
    /// prototype's way to another course of events. Refused, with nothing
    /// changed, while a run makes or sends something: nobody would hear what
    /// that one did.
    @discardableResult
    public func restart(flow: InstallFlow, runner: any InstallRunner) -> Bool {
        guard !self.flow.isBusy else { return false }
        live?.work.cancel()
        live = nil
        self.flow = flow
        self.runner = runner
        restarted?()
        send(.look)
        return true
    }

    public func send(_ action: InstallAction) { send(action, secret: nil) }

    private func send(_ action: InstallAction, secret: Passphrase?) {
        let before = flow.running, turn = flow.farcastTurn
        let next = flow.handle(action)
        if let before, !before.isWrite, next != nil || flow.running == nil { letGo(of: before, turn: turn) }
        start(next, secret: secret)
    }

    /// The flow went on without the read in progress. farcast is asked to
    /// end, and the flow, which is owed an answer to every run, has it at
    /// once: the same read may be under way anew, and an answer that came
    /// late would be taken for that one's.
    private func letGo(of read: InstallCommand, turn: Int) {
        live?.work.cancel()
        live = nil
        _ = flow.receive(.failed(InstallFailure(kind: .notStarted, message: "")), to: read, turn: turn)
    }

    /// Saves the copy of the storage keys that the flow has a place for.
    /// `passphrase` goes to the runner beside that one command and to no run
    /// after it, and nothing here keeps it.
    func saveCopy(lockedWith passphrase: Passphrase) {
        send(.saveCopy, secret: passphrase)
    }

    /// Changes what the operator typed, pasted or picked: the form, S5's box
    /// and the two confirmations.
    func edit(_ change: (inout InstallFlow) -> Void) {
        change(&flow)
    }

    /// The operator pasted `text` into S5's box, by the app's own button or
    /// its Paste command. The pasteboard still holds it, until the check
    /// that takes this line has succeeded.
    func paste(_ text: String) {
        edit { $0.pasted = text }
        guard !text.isEmpty else { return }
        watch.pasted(on: pasteboard)
    }

    func open(_ address: ConsoleAddress) {
        opened.insert(address)
        open(address)
    }

    func copy(_ text: String) {
        pasteboard.write(text)
        runs.copy(text)
        copied.insert(text)
        justCopied = text
        forgetting?.cancel()
        forgetting = Task {
            guard (try? await Task.sleep(for: .seconds(2))) != nil else { return }
            justCopied = nil
        }
    }

    private func start(_ command: InstallCommand?, secret: Passphrase? = nil) {
        guard let command else {
            if flow.running == nil { runningSince = nil }
            return
        }
        runningSince = .now
        // Which farcast this run is of: another may be picked before it answers.
        let kind = command.kind, turn = flow.farcastTurn
        guard runs.begin(kind) else { return start(flow.receive(.failed(Self.beside), to: command, turn: turn)) }
        let runner = runner, runs = runs
        let (events, sink) = AsyncStream<InstallProgress>.makeStream()
        let work = Task.detached {
            let reply = await runner.run(command, secret: secret) { said in
                // Here and not from the stream, which waits for the main actor:
                // farcast starts as this returns, and a quit has to know.
                if said == .begun { runs.begun() }
                sink.yield(said)
            }
            sink.finish()
            return reply
        }
        started += 1
        let number = started
        live = Run(number: number, work: work)
        Task {
            for await event in events where live?.number == number { flow.progress(event, of: command, turn: turn) }
            let reply = await work.value
            // Before the next one begins, and also for one let go of.
            runs.end(kind)
            guard live?.number == number else { return }
            live = nil
            // The line has done its work, so what is left of it goes.
            if reply == .verified { watch.checked(on: pasteboard) }
            start(flow.receive(reply, to: command, turn: turn))
        }
    }

    /// Something else in the app has farcast make or send something.
    private static let beside = InstallFailure(kind: .runInProgress, message: "FarCast has another farcast at work, so this one was not started")
}
