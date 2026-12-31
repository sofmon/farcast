/// The run of farcast the app has at work that is more than a read: whether
/// another such may begin, whether the paths in Settings may change, and what
/// a quit says (docs/design/install-wizard-design.md §6, "Who owns a run").
/// `RunKind` decides all of it, and nothing here knows one command from
/// another. Reads are not kept: nothing hangs on one.
///
/// It also knows of a text that would be gone with the app, since a quit asks
/// about that as it does about a run it would stop.
///
/// It holds what the app itself has begun. Which children there are to signal
/// is `LiveRuns`', and another farcast on this device, or one that goes on
/// after the app has quit, is farcast's own to tell (`run_in_progress`).
public struct RunLedger: Sendable, Equatable {
    /// The one at work; nil where none is.
    public private(set) var write: RunKind?
    /// Whether farcast was started on it, as far as anyone has said.
    private var hasBegun = false
    /// A text that only the app has, or is about to have.
    public private(set) var held: OnlyCopy?
    /// The last text copied here: any other is on the pasteboard no more.
    private var copied: OnlyCopy?

    public init() {}

    /// Whether a run of `kind` may begin, and if so it has. A read always
    /// may; of the others there is one at a time.
    public mutating func begin(_ kind: RunKind) -> Bool {
        guard kind.isWrite else { return true }
        guard write == nil else { return false }
        write = kind
        return true
    }

    /// farcast is started on the confirm at work (`InstallProgress.begun`).
    public mutating func begun() {
        if write == .confirm { hasBegun = true }
    }

    /// A run that began is over, whatever came of it. One that was refused
    /// never comes here.
    public mutating func end(_ kind: RunKind) {
        if write == kind { (write, hasBegun) = (nil, false) }
    }

    /// Whether the run at work is a confirm that farcast was not started on
    /// yet: the app still looks at what this device holds. A quit ends it
    /// there, with nothing done, where it would leave farcast at work later.
    public var isStillToBegin: Bool { write == .confirm && !hasBegun }

    /// What only the app has from here on; nil where that is nothing.
    public mutating func hold(_ only: OnlyCopy?) {
        held = only
    }

    /// The operator copied `text`, so a quit loses that one no more.
    public mutating func copy(_ text: String) {
        copied = OnlyCopy(text)
    }

    /// The text a quit would lose now: one that nobody has copied. One that a
    /// confirm is to print is not lost before that has begun: it is printed
    /// whenever that is done.
    public var atStake: OnlyCopy? {
        guard let held, held.text == nil || held.text != copied?.text, !(held.isComing && isStillToBegin) else { return nil }
        return held
    }

    /// Whether the paths farcast runs with may change. Not under a run that
    /// makes or sends something: what it does belongs to the farcast and the
    /// directory it began with, and the next look has to ask those.
    public var mayChangePaths: Bool { write == nil }

    /// What a quit says now. It asks before a confirm has begun: that is one
    /// that it stops.
    public var quitting: QuitManner {
        isStillToBegin ? .asks : RunRules.quitting(during: write ?? .read, losesText: atStake != nil)
    }

    /// Whether a quit waits for the operator's word, since it stops a run or
    /// loses a text.
    public var asksBeforeQuit: Bool { quitting == .asks }
}
