/// The children the app has at work, for the moment it quits: which there
/// are, what each one does, and so which are asked to end, which may be
/// killed, and for whom the quit waits. The executor keeps it under one lock
/// and does the signalling; nothing here signals anybody.
///
/// A child has no pid until its start has returned, and a quit that comes in
/// those few milliseconds must not miss it. So a run says that it begins
/// before it starts its child, and hears afterwards whether the app has begun
/// to quit since.
public struct LiveRuns: Sendable, Equatable {
    /// A pid is signalled only while it is here, so one that the system has
    /// since given to another process never is.
    private var kinds: [Int32: RunKind] = [:]
    /// Runs that began and have neither a pid nor an end yet.
    private var starting = 0
    /// The app quits: nothing starts any more, unless it stays after all.
    public private(set) var isQuitting = false

    public init() {}

    /// Whether a run may start its child now. Once the app quits it may not,
    /// whatever its kind: what never started leaves nothing behind.
    public mutating func begin() -> Bool {
        guard !isQuitting else { return false }
        starting += 1
        return true
    }

    /// The child of a run that began has its pid. Returns `.quit` where the
    /// app has begun to quit since: that quit could not find this child, so
    /// the run has to do to it what `RunRules` says.
    public mutating func started(_ pid: Int32, _ kind: RunKind) -> StopCause? {
        starting -= 1
        kinds[pid] = kind
        return isQuitting ? .quit : nil
    }

    /// A run that began has no child to signal: it could not be started, or
    /// it has exited already.
    public mutating func startedNothing() {
        starting -= 1
    }

    /// The child has exited.
    public mutating func ended(_ pid: Int32) {
        kinds[pid] = nil
    }

    public func isLive(_ pid: Int32) -> Bool {
        kinds[pid] != nil
    }

    /// The app quits: nothing starts from now on. Returns the children that
    /// are to be asked to end.
    public mutating func quit() -> [Int32] {
        isQuitting = true
        return pids { $0 != .letRun }
    }

    /// The app does not quit after all, so runs may start their children again.
    public mutating func stay() {
        isQuitting = false
    }

    /// Whether a quit has something to wait for: a child that was asked, or a
    /// run whose child is being started. A confirm is not waited for.
    public var isAwaited: Bool {
        starting > 0 || !pids { $0 != .letRun }.isEmpty
    }

    /// The children a quit may kill once their time to end has passed.
    public var killable: [Int32] {
        pids { $0 == .terminateThenKill }
    }

    private func pids(where isMeant: (StopAction) -> Bool) -> [Int32] {
        kinds.filter { isMeant(RunRules.action(for: .quit, of: $0.value)) }.keys.sorted()
    }
}
