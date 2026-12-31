/// What a run of farcast does, which decides how it may be stopped. Every
/// line the app runs is one of four kinds, and what follows from the kind is
/// asked here and written nowhere else.
public enum RunKind: Sendable, Equatable, Hashable, CaseIterable {
    /// Reads, and makes nothing: `version`, `instances`, `world`, every
    /// `install --check`, and a setup shown again. Stopping one loses
    /// nothing.
    case read
    /// A step on the way to a yes: a new setup, which makes this Mac's keys;
    /// the verification; and every plan.
    case step
    /// The copy of the storage keys, which writes one file on this Mac.
    case copy
    /// A confirm: it does what the operator agreed to, in the cloud and on
    /// this Mac, and records it as it goes.
    case confirm

    /// Whether a second one is refused while it runs, and the paths in
    /// Settings stay as they are: every kind but a read. What quitting says
    /// meanwhile is `RunRules.quitting`'s.
    public var isWrite: Bool { self != .read }
}

/// Why someone would stop a run.
public enum StopCause: Sendable, Equatable, Hashable, CaseIterable {
    /// It outlived its `Invocation.timeout`.
    case timeout
    /// It printed more on stdout than is kept.
    case outputTooLarge
    /// The task that waits for it was cancelled.
    case cancelled
    /// The app quits.
    case quit
}

/// What is done to a run's child for a cause.
public enum StopAction: Sendable, Equatable, Hashable, CaseIterable {
    /// Nothing is sent. The run ends when the child does, by itself.
    case letRun
    /// SIGTERM, and never SIGKILL: the child is asked, and may go on.
    case terminate
    /// SIGTERM, and SIGKILL once it has had its time to end.
    case terminateThenKill
}

/// What the app says before it quits while a run is at work, or while it has
/// the only copy of a text.
public enum QuitManner: Sendable, Equatable, Hashable, CaseIterable {
    /// Nothing: the quit loses nothing.
    case silent
    /// That farcast goes on without the app, which is all there is to say:
    /// the quit stops nothing.
    case tells
    /// It asks first, since the quit stops what is at work, or loses a text
    /// that no run of farcast prints again.
    case asks
}

/// The one table of what stops which run (docs/design/install-wizard-design.md
/// §6). Under `--events` farcast goes on when nobody reads it any more and
/// records what it did, so nothing stops a confirm, the app's quitting among
/// it (the operator's answer, 2026-12-30): ended half way, it could leave a
/// cluster that bills with a record that does not say so.
public enum RunRules {
    public static func action(for cause: StopCause, of kind: RunKind) -> StopAction {
        switch (kind, cause) {
        case (.read, _): .terminateThenKill
        case (.step, .timeout), (.step, .quit): .terminateThenKill
        case (.step, .outputTooLarge), (.step, .cancelled): .letRun
        // farcast ignores SIGTERM while it writes the copy, and a SIGKILL
        // half way would leave half a file.
        case (.copy, .quit): .terminate
        case (.copy, _): .letRun
        case (.confirm, _): .letRun
        }
    }

    /// What a quit says while a run of `kind` is at work, by what it does to
    /// that run: asking is for what it would stop, and a read is no loss.
    /// `losesText` is whether the app has a text that is nowhere else: farcast
    /// goes on without the app, and what it prints then nobody hears.
    public static func quitting(during kind: RunKind, losesText: Bool = false) -> QuitManner {
        if losesText { return .asks }
        guard kind.isWrite else { return .silent }
        return action(for: .quit, of: kind) == .letRun ? .tells : .asks
    }
}
