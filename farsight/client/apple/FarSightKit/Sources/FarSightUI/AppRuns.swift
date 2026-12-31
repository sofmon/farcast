import Observation
import Synchronization
import FarSightCore

/// The app's own runs of farcast, one ledger for the whole app: whoever runs
/// farcast for the operator says so here, and Settings and the quit ask it.
/// The wizard's prototype runs no farcast, and so has a ledger of its own.
///
/// The Connected view's reads are not in it. Nothing hangs on them: a quit
/// stops one without a word, and new paths start a new feed.
@Observable
public final class AppRuns {
    /// The ledger, but for whether farcast was started on its confirm.
    private var kept = RunLedger()
    /// That is kept here, where any thread may say it: farcast starts on one of
    /// its own, and the main actor may be in the middle of a quit.
    private nonisolated let hasBegun = Mutex(false)

    public init() {}

    public var ledger: RunLedger {
        var ledger = kept
        if hasBegun.withLock({ $0 }) { ledger.begun() }
        return ledger
    }

    func begin(_ kind: RunKind) -> Bool {
        guard kept.begin(kind) else { return false }
        if kind.isWrite { hasBegun.withLock { $0 = false } }
        return true
    }
    /// It is known as this returns, whatever the main actor does meanwhile.
    nonisolated func begun() { hasBegun.withLock { $0 = true } }
    func end(_ kind: RunKind) { kept.end(kind) }
    func hold(_ only: OnlyCopy?) { if kept.held != only { kept.hold(only) } }
    func copy(_ text: String) { kept.copy(text) }

    /// Whether the app may quit now: at once where there is nothing to say of
    /// it, and else as the operator answers `asks`.
    ///
    /// What is at work can change while they read, as a confirm that was still
    /// to begin begins. So it is looked at again after their yes, and asked
    /// about anew where other words hold by then. `mayStart` lets farcast be
    /// started or not. It is off for that last look and stays off after a yes,
    /// so nothing begins that they were not told of.
    public func mayQuit(asks: (QuitWords) -> Bool, mayStart: (Bool) -> Void) -> Bool {
        while true {
            let words = QuitWords(ledger)
            if let words, !asks(words) { return false }
            mayStart(false)
            if QuitWords(ledger) == words { return true }
            mayStart(true)
        }
    }
}

/// What the app says as it quits while a run is at work, in the operator's
/// words. farcast goes on by itself with a confirm that it has begun; anything
/// else a quit stops, so it asks. So it does over a text that would be gone
/// with the app, whatever is at work.
public struct QuitWords: Sendable, Equatable {
    public var title: String
    public var text: String
    /// The two buttons, the one Return presses first.
    public var quit: String { "Quit FarCast" }
    public var stay: String { "Keep FarCast open" }
    /// Whether Return quits: only where the quit stops and loses nothing.
    public var isQuitFirst: Bool

    /// Nil where there is nothing to say, and the app just quits.
    public init?(_ ledger: RunLedger) {
        guard ledger.quitting != .silent else { return nil }
        isQuitFirst = ledger.quitting == .tells
        if let text = ledger.atStake {
            if text.isUnread {
                title = "Quit without copying what farcast said?"
                self.text = "This app could not read what farcast said as it ended. The text that takes the setup out of Google may be in it, and is gone once you quit. Copy it first."
                return
            }
            if text.isKeptBack {
                title = "Quit before you can copy the text for Google?"
                self.text = "It takes out what the setup made in Google, and this may be the only copy. FarCast shows it again once the other farcast is done. Wait for that, and copy it."
                return
            }
            (title, self.text) = text.isComing ? (
                "Quit before the removal is done?",
                "If you quit FarCast now, farcast goes on and finishes. But it says only once, as it ends, what takes the setup out of Google, and nobody would hear it. Wait for it, and copy it."
            ) : (
                "Quit without copying the text for Google?",
                "It takes out what the setup made in Google, and this may be the only copy: farcast does not print it again. Copy it first, or quit and remove what is there by hand."
            )
            return
        }
        if ledger.isStillToBegin {
            title = "Quit before farcast begins?"
            text = "FarCast still checks what this Mac holds, and farcast has not begun what you said yes to. If you quit now, nothing of it is done, and you can say yes again when you open FarCast."
            return
        }
        switch ledger.write ?? .read {
        case .read: return nil
        case .confirm:
            title = "farcast is still at work"
            text = "If you quit FarCast now, farcast goes on, finishes, and writes down what it did, and FarCast finds that when you open it again."
        case .step:
            title = "Stop what farcast is doing, and quit?"
            text = "farcast is in the middle of a step, and quitting stops it. The step makes nothing in your cloud, and you can do it again when you open FarCast."
        case .copy:
            title = "Quit while your keys are being copied?"
            text = "farcast may not have written the copy of your storage keys yet, and quitting may stop it. Look for the file, and make the copy again if it is not there."
        }
    }
}
