import Dispatch
import Foundation
import Synchronization

/// Whether the work a lane was given is still wanted. It is set when the task
/// that waits for the work is cancelled, and the work reads it at each of its
/// steps: on a dispatch queue there is no task to ask, so `Task.isCancelled`
/// says nothing there.
nonisolated final class WallpaperCancellation: Sendable {
    private struct State {
        var cancelled = false
        var looks = 0
    }

    private let state = Mutex(State())
    /// The look from which it reads as set, for tests; nil in the app.
    private let setAtLook: Int?

    init() {
        setAtLook = nil
    }

    /// For tests: set from its `look`-th look on, as if the waiter were
    /// cancelled just before it, so a test can stop the work at each place
    /// it looks.
    init(setAtLook look: Int) {
        setAtLook = look
    }

    var isCancelled: Bool {
        state.withLock { state in
            state.looks += 1
            if let setAtLook, state.looks >= setAtLook { state.cancelled = true }
            return state.cancelled
        }
    }

    /// How many times the work has looked, for tests.
    var looks: Int { state.withLock { $0.looks } }

    func cancel() {
        state.withLock { $0.cancelled = true }
    }
}

/// One serial dispatch queue that wallpaper work runs on: decoding with
/// ImageIO, drawing with CoreImage, the cap, the frost, the analysis and the
/// folder's scan.
///
/// It is never Swift's shared pool. A decoder can block its thread until its
/// own work is done, and where HEIC is decoded in software (an iOS simulator,
/// a device without hardware HEVC), decodes that held every thread of the
/// shared pool waited for work that could then never run. A serial queue
/// made with a label and a quality of service targets the overcommitting
/// root queue, so a decode blocked there holds only its own thread.
nonisolated final class WallpaperLane: Sendable {
    /// What a lane's queue holds under this key: its label, so a test can
    /// tell which queue a job ran on.
    static let key = DispatchSpecificKey<String>()

    let label: String
    let queue: DispatchQueue
    private let ran = Mutex(0)

    /// - Parameters:
    ///   - name: the end of its label, `com.sofmon.farcast.wallpaper.<name>`.
    ///   - qos: the quality of service its jobs run at.
    init(_ name: String, qos: DispatchQoS) {
        label = "com.sofmon.farcast.wallpaper.\(name)"
        // Each job drains its own autorelease pool, so what a decode leaves
        // is freed when it ends, not when the thread next goes idle.
        queue = DispatchQueue(label: label, qos: qos, autoreleaseFrequency: .workItem)
        queue.setSpecific(key: Self.key, value: label)
    }

    /// How many jobs have run on it, for tests.
    var jobs: Int { ran.withLock { $0 } }

    /// `body` run on this lane's queue, after the jobs before it, and awaited
    /// without holding a thread of Swift's pool. Cancelling the task that
    /// waits sets the cancellation `body` is given, at once if it already is
    /// cancelled; `body` then stops at its next step. Every job is run, and
    /// resumes its waiter once.
    func run<T: Sendable>(_ body: @escaping @Sendable (WallpaperCancellation) -> T) async -> T {
        let cancellation = WallpaperCancellation()
        return await withTaskCancellationHandler {
            await withCheckedContinuation { continuation in
                queue.async { [self] in
                    ran.withLock { $0 += 1 }
                    continuation.resume(returning: body(cancellation))
                }
            }
        } onCancel: {
            cancellation.cancel()
        }
    }
}

/// The lanes one library owns. The app has one library, so one set; each
/// test's library has its own, so tests do not wait on each other's work.
nonisolated struct WallpaperLanes: Sendable {
    /// The wallpaper about to be shown.
    let show = WallpaperLane("show", qos: .userInitiated)
    /// The one prepared ahead.
    let ahead = WallpaperLane("ahead", qos: .utility)
    /// The folder's scan, and FarCast's own wallpaper's registration.
    let folder = WallpaperLane("folder", qos: .utility)
    /// The folder's images being registered, `width` at once.
    let measure: [WallpaperLane] = (1...WallpaperLanes.width).map { WallpaperLane("measure.\($0)", qos: .utility) }

    /// How many images are registered at once: half the active cores, at
    /// least one and at most four.
    static var width: Int {
        min(max(ProcessInfo.processInfo.activeProcessorCount / 2, 1), 4)
    }
}
