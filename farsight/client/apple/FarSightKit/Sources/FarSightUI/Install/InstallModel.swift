import Foundation
import Observation
import FarSightCore

/// The install wizard's state and its runs, one object for the whole app: a
/// closed window stops no run, and an opened one finds the wizard where it
/// was (§6, "Who owns a run").
///
/// The logic is `InstallFlow`'s. This holds it, starts the runs it asks for
/// and hands back what they say.
@Observable
public final class InstallModel {
    public private(set) var flow: InstallFlow {
        didSet {
            changed?()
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

    @ObservationIgnored private var runner: any InstallRunner
    @ObservationIgnored private let open: (ConsoleAddress) -> Void
    @ObservationIgnored private let copyOut: (String) -> Void
    @ObservationIgnored private var forgetting: Task<Void, Never>?
    /// Which wizard a run belongs to: `restart` makes a new one, and what an
    /// old one's run says is no longer heard.
    @ObservationIgnored private var generation = 0

    public init(
        flow: InstallFlow, runner: any InstallRunner,
        open: @escaping (ConsoleAddress) -> Void, copy: @escaping (String) -> Void
    ) {
        self.flow = flow
        self.runner = runner
        self.open = open
        copyOut = copy
    }

    /// Puts the wizard back at its first screen, over another runner: the
    /// prototype's way to another course of events.
    public func restart(flow: InstallFlow, runner: any InstallRunner) {
        generation += 1
        self.flow = flow
        self.runner = runner
        restarted?()
        send(.look)
    }

    public func send(_ action: InstallAction) {
        start(flow.handle(action))
    }

    /// Changes what the operator typed, pasted or picked: the form, S5's box
    /// and the two confirmations.
    func edit(_ change: (inout InstallFlow) -> Void) {
        change(&flow)
    }

    func open(_ address: ConsoleAddress) {
        opened.insert(address)
        open(address)
    }

    func copy(_ text: String) {
        copyOut(text)
        copied.insert(text)
        justCopied = text
        forgetting?.cancel()
        forgetting = Task {
            guard (try? await Task.sleep(for: .seconds(2))) != nil else { return }
            justCopied = nil
        }
    }

    private func start(_ command: InstallCommand?) {
        guard let command else {
            if flow.running == nil { runningSince = nil }
            return
        }
        runningSince = .now
        let runner = runner, generation = generation
        Task {
            let (events, sink) = AsyncStream<InstallEvent>.makeStream()
            let run = Task.detached {
                let reply = await runner.run(command) { sink.yield($0) }
                sink.finish()
                return reply
            }
            for await event in events where generation == self.generation {
                flow.progress(event, of: command)
            }
            let reply = await run.value
            guard generation == self.generation else { return }
            start(flow.receive(reply, to: command))
        }
    }
}
