import CoreGraphics
import Foundation
import Observation
import FarSightCore

/// The wallpapers the map shows, the one shown now, and the palette it gives:
/// the one thing the operator customises on the map.
///
/// One per process (`shared`), so every window shows the same wallpaper and
/// decodes it once. Tests make their own, with settings, a seed and a sleep
/// of their choosing.
///
/// - **Sources.** FarCast's own wallpaper, or, when a folder is set (macOS
///   only), the images in it (`WallpaperFolder`'s rules). A folder with no
///   usable image, or one that cannot be read, falls back to FarCast's own,
///   and `status` says why.
/// - **Registration.** Each image is measured once when it is found, off the
///   main actor, on one of the library's measure lanes, a few at once
///   (`WallpaperLanes`): a thumbnail for Settings' grid, its clusters and its
///   palette, kept in memory by path, size and modification date, so a
///   rescan measures only new or changed files. Measuring runs beside the
///   other work, not before it: while a folder is measured, a click on an
///   image already measured shows it, and "Show next" steps through those
///   in the folder's order. The shuffled order is made once all are
///   measured, starting at the one shown.
/// - **Display.** The wallpaper shown is prepared off the main actor, on the
///   show lane, at the largest size the largest window draws it
///   (`WallpaperNeed`: aspect-filled, the reserve it moves in and its growth
///   at the closest zoom included, never above 4096 on its long side),
///   brought under the cap, with its frosted form. The next one is prepared
///   ahead, on the ahead lane, so a change is instant. At most two prepared
///   wallpapers are held at once: the one shown and the one coming, or,
///   while they crossfade, the one going and the one shown. So a change
///   asked for while the one shown is still fading in, and not prepared
///   ahead, starts when that fade ends: the one going is let go only then,
///   or the ground would show through.
/// - **Rotation.** Every `settings.interval`, in a shuffled order that shows
///   every image once before any repeats and never the same one twice in a
///   row (`WallpaperRotation`). `showNext()` and `show(_:)` act at once. A
///   change of folder or interval restarts the schedule. It is one task that
///   sleeps, cancelled and started again on a change; nothing is scheduled
///   while there is one image or the interval is never.
///
/// The images are read on this Mac only, and nothing is written into the
/// folder. Each change is serialised: a folder change, a rescan and a change
/// of wallpaper run one after another, in the order asked.
///
/// No image work runs on Swift's shared pool, where a decode that blocks on
/// the decoder's own work can hold every thread that work needs: it runs on
/// the library's lanes, serial dispatch queues of its own.
@Observable
public final class WallpaperLibrary {
    /// The process's library: settings from UserDefaults, a random order.
    public static let shared: WallpaperLibrary = {
        let store = WallpaperSettingsStore()
        return WallpaperLibrary(settings: store.load(), store: store)
    }()

    /// FarCast's own wallpaper, as the package ships it.
    public static var builtInURL: URL? {
        Bundle.module.url(forResource: "default", withExtension: "heic")
    }

    /// Whether this platform reads a folder of wallpapers: only macOS. On
    /// iPhone, iPad and Vision Pro the map shows FarCast's own.
    public static var foldersAllowed: Bool {
        #if os(macOS)
        true
        #else
        false
        #endif
    }

    /// How long a change takes on screen: the image and the palette
    /// crossfade together, eased in and out.
    public static let crossfade: Duration = .milliseconds(1200)

    /// What measures an image of the folder: `WallpaperDecoder.register` on
    /// the measure lane it is given, or what a test puts in its place, which
    /// does its image work on that lane too.
    typealias Measure = @Sendable (URL, WallpaperSource, WallpaperLane) async -> RegisteredWallpaper?

    /// Registration as the app does it: `WallpaperDecoder.register`, on the
    /// lane given.
    static let defaultMeasure: Measure = { url, source, lane in
        await lane.run { WallpaperDecoder.register(url, as: source, cancellation: $0) }
    }

    // MARK: - What Settings and the map read

    public private(set) var settings: WallpaperSettings
    /// Where the wallpapers come from, as Settings says it.
    public private(set) var status: WallpaperStatus = .builtIn
    /// Every registered wallpaper of the source in use, in the folder's
    /// order: the folder's images, or FarCast's own.
    public private(set) var wallpapers: [RegisteredWallpaper] = []
    /// The wallpaper shown. Nil until the first is prepared, and the
    /// palette's ground shows.
    public private(set) var shown: PreparedWallpaper?
    /// The one going, while the one shown crossfades in over it.
    public private(set) var previous: PreparedWallpaper?
    /// The palette of the wallpaper shown; `Palette.standard` until one is.
    public private(set) var palette: Palette = .standard
    /// How far registration has got, while a folder's images are measured.
    public private(set) var registering: Registering?

    public struct Registering: Sendable, Equatable {
        public var done: Int
        public var total: Int
    }

    /// The wallpaper shown, to mark in Settings' grid.
    public var current: WallpaperSource? { shown?.source }

    /// What the map draws, bottom first: the one going, then the one shown.
    var layers: [PreparedWallpaper] { [previous, shown].compactMap { $0 } }

    // MARK: - Internals

    /// The order, and the one the order is at. Nil while a folder is
    /// measured, until its order is made.
    @ObservationIgnored private var rotation: WallpaperRotation<WallpaperSource>?
    @ObservationIgnored private let store: WallpaperSettingsStore?
    @ObservationIgnored private let builtIn: URL?
    @ObservationIgnored let allowsFolders: Bool
    @ObservationIgnored private let sleep: @Sendable (Duration) async throws -> Void
    @ObservationIgnored private let hold: Duration
    @ObservationIgnored private let measure: Measure
    /// Where the library's image work runs.
    @ObservationIgnored let lanes = WallpaperLanes()
    @ObservationIgnored private var generator: SplitMix64
    @ObservationIgnored private var registry: [WallpaperFile: Registration] = [:]
    @ObservationIgnored private var builtInRegistration: RegisteredWallpaper?
    @ObservationIgnored private var listing: WallpaperFolder.Listing?
    /// The folder's listing while its images are measured, before its order
    /// is made.
    @ObservationIgnored private var loading: WallpaperFolder.Listing?
    @ObservationIgnored private var sources: [WallpaperSource] = []
    /// The one coming, prepared ahead.
    @ObservationIgnored private var upcoming: PreparedWallpaper?
    /// Each window's width and height in pixels.
    @ObservationIgnored private var windows: [UUID: CGSize] = [:]
    @ObservationIgnored private var started = false
    /// Set by `stop()`, for good.
    @ObservationIgnored private var stopped = false
    /// Raised by every reload, so work for an older one stops.
    @ObservationIgnored private var generation = 0
    @ObservationIgnored private var work: Task<Void, Never>?
    @ObservationIgnored private var pending = 0
    @ObservationIgnored private var timer: Task<Void, Never>?
    @ObservationIgnored private var ahead: Task<Void, Never>?
    /// The folder's images being measured, beside the work.
    @ObservationIgnored private var measuring: Task<Void, Never>?
    /// When the one shown has faded in over the one going, while one is.
    @ObservationIgnored private(set) var fadeEnds: ContinuousClock.Instant?
    /// How many images have been measured, for tests of the cache.
    @ObservationIgnored private(set) var measured = 0
    /// How many wallpapers have been prepared, for tests of the hold.
    @ObservationIgnored private(set) var prepared = 0

    private enum Registration {
        case registered(RegisteredWallpaper)
        case unreadable
    }

    /// - Parameters:
    ///   - settings: the folder and the interval to start with.
    ///   - store: where a change of them is saved; nil saves nothing.
    ///   - seed: the shuffle's seed.
    ///   - allowsFolders: whether `settings.folder` is read at all.
    ///   - builtIn: FarCast's own wallpaper; nil shows only the ground.
    ///   - sleep: how the rotation waits for its interval.
    ///   - hold: how long the wallpaper going is kept under the one coming,
    ///     a little longer than the crossfade.
    public convenience init(
        settings: WallpaperSettings = WallpaperSettings(),
        store: WallpaperSettingsStore? = nil,
        seed: UInt64 = UInt64.random(in: .min ... .max),
        allowsFolders: Bool = WallpaperLibrary.foldersAllowed,
        builtIn: URL? = WallpaperLibrary.builtInURL,
        sleep: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) },
        hold: Duration = WallpaperLibrary.crossfade + .milliseconds(300)
    ) {
        self.init(
            settings: settings, store: store, seed: seed, allowsFolders: allowsFolders, builtIn: builtIn,
            sleep: sleep, hold: hold, measure: WallpaperLibrary.defaultMeasure
        )
    }

    /// The same, with `measure` measuring each image of the folder, as a
    /// test that holds some back gives it.
    init(
        settings: WallpaperSettings = WallpaperSettings(),
        store: WallpaperSettingsStore? = nil,
        seed: UInt64 = UInt64.random(in: .min ... .max),
        allowsFolders: Bool = WallpaperLibrary.foldersAllowed,
        builtIn: URL? = WallpaperLibrary.builtInURL,
        sleep: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) },
        hold: Duration = WallpaperLibrary.crossfade + .milliseconds(300),
        measure: @escaping Measure
    ) {
        self.settings = settings
        self.store = store
        self.allowsFolders = allowsFolders
        self.builtIn = builtIn
        self.sleep = sleep
        self.hold = hold
        self.measure = measure
        generator = SplitMix64(seed: seed)
    }

    // MARK: - Asking

    /// Reads the sources and shows the first wallpaper, once; later calls do
    /// nothing. Every window calls it.
    public func start() {
        guard !started else { return }
        started = true
        reload()
    }

    /// Reads wallpapers from `folder`, an absolute directory path, or, with
    /// nil, shows FarCast's own. Saved. A platform that reads no folder
    /// ignores it.
    public func setFolder(_ folder: String?) {
        guard allowsFolders || folder == nil else { return }
        settings.folder = folder
        store?.save(settings)
        if started { reload() }
    }

    /// FarCast's own wallpaper, and no folder.
    public func useBuiltIn() {
        setFolder(nil)
    }

    /// How often the wallpaper changes. Saved; the schedule starts again.
    public func setInterval(_ interval: WallpaperSettings.Interval) {
        settings.interval = interval
        store?.save(settings)
        schedule()
    }

    /// Lists the folder again; only new or changed images are measured.
    public func rescan() {
        if started { reload() }
    }

    /// The next wallpaper in the order, now.
    public func showNext() {
        enqueue { [weak self] in await self?.step() }
    }

    /// `source`, now, when it is one of the wallpapers.
    public func show(_ source: WallpaperSource) {
        enqueue { [weak self] in await self?.jump(to: source) }
    }

    /// A window says how many pixels wide and high the wallpaper covers in
    /// it, at most: itself, grown by the reserve the wallpaper moves in and
    /// its growth at the closest zoom (`WallpaperParallax.largest`). The
    /// wallpaper is prepared for the largest it is drawn in any window, and
    /// again, sharper, when a window grows.
    public func need(_ size: CGSize, for window: UUID) {
        guard size.width.isFinite, size.height.isFinite else { return }
        let size = CGSize(
            width: min(max(size.width.rounded(.up), 1), 100_000),
            height: min(max(size.height.rounded(.up), 1), 100_000)
        )
        guard windows[window] != size else { return }
        windows[window] = size
        if started, let shown, !shown.serves(need) {
            enqueue { [weak self] in await self?.sharpen() }
        }
    }

    /// A window closed.
    public func release(_ window: UUID) {
        windows[window] = nil
    }

    /// Stops everything the library runs: its schedule, what it prepares and
    /// what it reads. A change asked for before it and not yet started is not
    /// done, and one under way is not shown. For tests, and an app that quits.
    public func stop() {
        stopped = true
        generation += 1
        timer?.cancel()
        ahead?.cancel()
        work?.cancel()
        measuring?.cancel()
        measuring = nil
    }

    /// Returns once everything asked so far has been done, a folder's images
    /// measured among it, and, unless `ahead` is false, the next wallpaper
    /// prepared ahead.
    func settled(ahead waitsAhead: Bool = true) async {
        while true {
            if pending > 0, let work {
                await work.value
            } else if let measuring {
                await measuring.value
            } else {
                break
            }
        }
        if waitsAhead { await ahead?.value }
    }

    /// How many prepared wallpapers are held: the one going, the one shown
    /// and the one coming. Never more than two.
    var held: Int {
        [previous, shown, upcoming].compactMap { $0 }.count
    }

    /// The wallpaper prepared ahead, for tests.
    var preparedAhead: WallpaperSource? { upcoming?.source }

    // MARK: - Work, one after another

    private var need: WallpaperNeed {
        WallpaperNeed(windows: Array(windows.values))
    }

    private func enqueue(_ operation: @escaping @MainActor () async -> Void) {
        let prior = work
        pending += 1
        work = Task { [weak self] in
            await prior?.value
            if self?.stopped == false { await operation() }
            self?.pending -= 1
        }
    }

    private func reload() {
        generation += 1
        timer?.cancel()
        timer = nil
        measuring?.cancel()
        measuring = nil
        registering = nil
        enqueue { [weak self] in await self?.load() }
    }

    /// Reads the sources. With nothing new to measure, shows the wallpaper
    /// the order starts at; otherwise measures what is new beside the work,
    /// and then does.
    private func load() async {
        let generation = self.generation
        // FarCast's own shows while a folder is read and measured.
        if shown == nil, builtIn != nil {
            await present(.builtIn)
            guard generation == self.generation else { return }
        }
        guard allowsFolders, let folder = settings.folder else {
            await finish(nil, generation: generation)
            return
        }
        if let problem = settings.folderProblem {
            await finish(nil, status: .fallback(problem), generation: generation)
            return
        }
        let scanned = await lanes.folder.run { _ in WallpaperFolder.scan(folder) }
        guard generation == self.generation else { return }
        let listing: WallpaperFolder.Listing
        switch scanned {
        case .failure(let failure):
            await finish(nil, status: .fallback(failure), generation: generation)
            return
        case .success(let found):
            listing = found
        }
        let todo = listing.files.filter { registry[$0] == nil }
        guard !todo.isEmpty else {
            await finish(listing, generation: generation)
            return
        }
        // Measured beside the work, so a click on one already measured, or
        // "Show next", is not held behind the rest. The old order is let go:
        // until the new one is made, "Show next" steps through the images
        // measured so far.
        loading = listing
        rotation = nil
        measuring = Task { [weak self] in
            await self?.register(todo, of: listing, generation: generation)
            guard let self, generation == self.generation else { return }
            measuring = nil
            enqueue { [weak self] in await self?.finish(listing, generation: generation) }
        }
    }

    /// Takes what a load found: the status, the sources and their order,
    /// starting at the wallpaper shown if it is one of them; then shows the
    /// order's wallpaper.
    private func finish(_ listing: WallpaperFolder.Listing?, status fallback: WallpaperStatus = .builtIn, generation: Int) async {
        guard generation == self.generation else { return }
        loading = nil
        var status = fallback
        var sources: [WallpaperSource] = []
        if let listing {
            status = WallpaperStatus(listing: listing, undecodable: unreadable(in: listing))
            if case .folder = status {
                sources = listing.files.filter { registration(of: $0) != nil }.map(WallpaperSource.file)
            }
        }
        self.listing = listing
        // Only the folder in use is kept.
        let kept = Set(listing?.files ?? [])
        registry = registry.filter { kept.contains($0.key) }
        if sources.isEmpty, builtIn != nil {
            sources = [.builtIn]
        }
        self.status = status
        self.sources = sources
        wallpapers = sources.compactMap(registered)
        rotation = WallpaperRotation(items: sources, start: shown?.source, using: &generator)
        await showCurrent()
    }

    /// Measures `todo`, a few at a time, off the main actor, each on a
    /// measure lane of its own, and each taken as soon as it is measured:
    /// the grid fills as they come, and one measured can be shown while the
    /// rest are not. Stops when a reload or `stop()` overtakes it; what is
    /// still queued then returns without opening its file.
    private func register(_ todo: [WallpaperFile], of listing: WallpaperFolder.Listing, generation: Int) async {
        registering = Registering(done: 0, total: todo.count)
        let lanes = self.lanes.measure
        let measure = self.measure
        let overtaken = await withTaskGroup(of: (Int, WallpaperFile, RegisteredWallpaper?).self) { group -> Bool in
            var files = todo.makeIterator()
            // One task a lane; a lane's next file waits for its last.
            for slot in lanes.indices {
                guard let file = files.next() else { break }
                group.addTask(priority: .utility) { (slot, file, await measure(URL(fileURLWithPath: file.path), .file(file), lanes[slot])) }
            }
            while let (slot, file, registered) = await group.next() {
                // A newer load owns the progress and the grid now.
                guard !Task.isCancelled, generation == self.generation else {
                    group.cancelAll()
                    return true
                }
                registry[file] = registered.map(Registration.registered) ?? .unreadable
                measured += 1
                registering?.done += 1
                wallpapers = listing.files.compactMap { registration(of: $0) }
                if let next = files.next() {
                    group.addTask(priority: .utility) { (slot, next, await measure(URL(fileURLWithPath: next.path), .file(next), lanes[slot])) }
                }
            }
            return false
        }
        guard !overtaken, generation == self.generation else { return }
        registering = nil
    }

    private func registerBuiltIn() async {
        guard builtInRegistration == nil, let builtIn else { return }
        builtInRegistration = await lanes.folder.run {
            WallpaperDecoder.register(builtIn, as: .builtIn, palette: .standard, cancellation: $0)
        }
        measured += 1
    }

    private func registration(of file: WallpaperFile) -> RegisteredWallpaper? {
        if case .registered(let registered) = registry[file] { return registered }
        return nil
    }

    private func registered(_ source: WallpaperSource) -> RegisteredWallpaper? {
        switch source {
        case .builtIn: builtInRegistration
        case .file(let file): registration(of: file)
        }
    }

    private func unreadable(in listing: WallpaperFolder.Listing) -> Set<String> {
        Set(listing.files.filter { registration(of: $0) == nil }.map(\.name))
    }

    // MARK: - Showing

    /// The next in the order; while a folder is measured, the next image
    /// measured so far, in the folder's order.
    private func step() async {
        if let loading {
            let measured = loading.files.filter { registration(of: $0) != nil }.map(WallpaperSource.file)
            guard !measured.isEmpty else { return }
            let next = measured.firstIndex { $0 == shown?.source }.map { measured[($0 + 1) % measured.count] } ?? measured[0]
            guard next != shown?.source else { return }
            await showWhileMeasuring(next)
            return
        }
        guard var rotation, rotation.items.count > 1 else { return }
        rotation.advance(using: &generator)
        self.rotation = rotation
        await showCurrent()
    }

    /// `source`, now, counted as shown in this round; while a folder is
    /// measured, when it is one of its images measured so far.
    private func jump(to source: WallpaperSource) async {
        if let loading {
            guard case .file(let file) = source, loading.files.contains(file), registration(of: file) != nil else { return }
            await showWhileMeasuring(source)
            return
        }
        guard var rotation, rotation.show(source, using: &generator) else { return }
        self.rotation = rotation
        await showCurrent()
    }

    /// `source` shown while its folder is measured. The order made once all
    /// are measured starts at it. One that can no longer be prepared is
    /// counted as unreadable.
    private func showWhileMeasuring(_ source: WallpaperSource) async {
        let generation = self.generation
        if await present(source) { return }
        guard generation == self.generation, !Task.isCancelled, case .file(let file) = source else { return }
        registry[file] = .unreadable
        if let loading {
            wallpapers = loading.files.compactMap { registration(of: $0) }
        }
    }

    /// The order's wallpaper, shown; one that can no longer be prepared is
    /// dropped, counted as unreadable, and the next one tried. Then the
    /// schedule starts again.
    private func showCurrent() async {
        let generation = self.generation
        while let current = rotation?.current {
            if await present(current) { break }
            guard generation == self.generation, !Task.isCancelled else { return }
            drop(current)
        }
        schedule()
        // FarCast's own, for the grid, once it is the one source.
        if sources == [.builtIn], builtInRegistration == nil {
            await registerBuiltIn()
            guard generation == self.generation else { return }
            wallpapers = sources.compactMap(registered)
        }
    }

    /// A window grew: the wallpaper shown again, sharper, with no
    /// crossfade.
    private func sharpen() async {
        guard let shown, !shown.serves(need) else { return }
        await present(shown.source)
    }

    /// Shows `source` at the size the windows need. False when it cannot be
    /// prepared.
    @discardableResult
    private func present(_ source: WallpaperSource) async -> Bool {
        if let shown, shown.source == source, shown.serves(need) {
            // The order may have been made again since (a rescan): what
            // comes next is prepared ahead again if it is another.
            if upcoming?.source != rotation?.next { prepareAhead() }
            return true
        }
        let ready: PreparedWallpaper
        if let upcoming, upcoming.source == source, upcoming.serves(need) {
            ready = upcoming
            self.upcoming = nil
        } else {
            // Two at most: the one shown, and this one.
            ahead?.cancel()
            ahead = nil
            upcoming = nil
            // The one shown may still be fading in over the one going; let
            // the one going go only once it has, or the ground shows through.
            if previous != nil, let fadeEnds {
                try? await Task.sleep(until: fadeEnds, clock: .continuous)
            }
            previous = nil
            // stop() cancels only the last change asked; one before it may
            // be under way here, and is not shown.
            guard !stopped, let made = await prepare(source, need: need, on: lanes.show), !stopped else { return false }
            ready = made
        }
        ahead?.cancel()
        let going = shown?.source == source ? nil : shown
        previous = going
        fadeEnds = going == nil ? nil : ContinuousClock.now + min(hold, Self.crossfade)
        shown = ready
        palette = ready.palette
        prepareAhead()
        return true
    }

    /// After the crossfade, lets the one going go, then prepares the one
    /// coming.
    private func prepareAhead() {
        ahead?.cancel()
        let hold = self.hold
        ahead = Task { [weak self] in
            try? await Task.sleep(for: hold)
            guard !Task.isCancelled, let self else { return }
            previous = nil
            guard let next = rotation?.next, upcoming?.source != next else { return }
            upcoming = nil
            let made = await prepare(next, need: need, on: lanes.ahead)
            guard !Task.isCancelled, rotation?.next == next else { return }
            upcoming = made
        }
    }

    /// The wallpaper made ready on `lane`. Cancelling the task that waits for
    /// it sets the work's cancellation, and the work stops at its next step,
    /// so a wallpaper no longer wanted is not finished beside the one that
    /// is.
    private func prepare(_ source: WallpaperSource, need: WallpaperNeed, on lane: WallpaperLane) async -> PreparedWallpaper? {
        let url: URL?
        let palette: Palette?
        switch source {
        case .builtIn:
            (url, palette) = (builtIn, .standard)
        case .file(let file):
            (url, palette) = (URL(fileURLWithPath: file.path), registration(of: file)?.palette)
        }
        guard let url, let palette else { return nil }
        prepared += 1
        return await lane.run { WallpaperDecoder.prepare(url, as: source, palette: palette, for: need, cancellation: $0) }
    }

    /// A wallpaper that could be registered and no longer be prepared: gone
    /// or changed since. Counted as unreadable; with none left, FarCast's own.
    private func drop(_ source: WallpaperSource) {
        if case .file(let file) = source {
            registry[file] = .unreadable
        }
        sources.removeAll { $0 == source }
        if let listing {
            status = WallpaperStatus(listing: listing, undecodable: unreadable(in: listing))
        }
        if sources.isEmpty, source != .builtIn, builtIn != nil {
            sources = [.builtIn]
        }
        wallpapers = sources.compactMap(registered)
        rotation = WallpaperRotation(items: sources, start: nil, using: &generator)
    }

    /// The next change, after the interval; nothing while there is one
    /// wallpaper or the interval is never.
    private func schedule() {
        timer?.cancel()
        timer = nil
        guard let delay = rotation?.delay(every: settings.interval) else { return }
        let sleep = self.sleep
        timer = Task { [weak self] in
            do {
                try await sleep(delay)
            } catch {
                return
            }
            guard !Task.isCancelled else { return }
            self?.showNext()
        }
    }
}
