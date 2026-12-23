import CoreGraphics
import CoreImage
import Foundation
import ImageIO
import Synchronization
import Testing
import UniformTypeIdentifiers
@testable import FarSightUI
import FarSightCore

/// The wallpaper library: where its images come from, how they are measured
/// and prepared, and when they change. Each test makes its own library, with
/// its own settings, seed and sleep, over images it writes to a folder of its
/// own under the temporary directory.
@Suite("The wallpaper library")
struct WallpaperLibraryTests {
    // MARK: - FarCast's own

    @Test("with no folder, FarCast's own wallpaper is shown with its palette, and nothing is scheduled")
    func builtIn() async throws {
        let log = SleepLog()
        let library = WallpaperLibrary(seed: 1, allowsFolders: true, sleep: log.sleep, hold: .zero)
        defer { library.stop() }
        #expect(library.shown == nil && library.palette == .standard)
        library.start()
        await library.settled()
        #expect(library.current == .builtIn)
        #expect(library.palette == .standard)
        #expect(library.status == .builtIn)
        #expect(library.wallpapers.map(\.source) == [.builtIn])
        #expect(library.wallpapers.first?.palette == .standard)
        #expect(library.previous == nil && library.held == 1)
        #expect(log.durations.isEmpty, "one wallpaper: nothing to schedule")
        library.showNext()
        await library.settled()
        #expect(library.current == .builtIn && log.durations.isEmpty)
    }

    @Test("a platform that reads no folder shows FarCast's own, whatever the settings say")
    func noFolders() async throws {
        let folder = try TestFolder()
        try folder.write("a.png", .crimson)
        try folder.write("b.png", .sky)
        let library = WallpaperLibrary(settings: WallpaperSettings(folder: folder.path), seed: 1, allowsFolders: false, hold: .zero)
        defer { library.stop() }
        library.start()
        await library.settled()
        #expect(library.current == .builtIn && library.status == .builtIn)
        library.setFolder(folder.path)
        #expect(library.settings.folder == folder.path, "kept as it was given")
        await library.settled()
        #expect(library.current == .builtIn && library.measured == 1)
    }

    // MARK: - A folder

    @Test("a folder's images are measured, shown in the rotation's order, and changed on the interval")
    func rotates() async throws {
        let folder = try TestFolder()
        try folder.write("a.png", .crimson)
        try folder.write("b.png", .leaf)
        try folder.write("c.png", .sky)
        let clock = ManualClock()
        let log = SleepLog(clock)
        let library = WallpaperLibrary(
            settings: WallpaperSettings(folder: folder.path, interval: .oneMinute),
            seed: 42, allowsFolders: true, sleep: log.sleep, hold: .zero
        )
        defer { library.stop() }
        library.start()
        await library.settled()

        #expect(library.status == .folder(images: 3, skipped: []))
        #expect(library.registering == nil)
        let sources = library.wallpapers.map(\.source)
        #expect(sources.map(\.name) == ["a.png", "b.png", "c.png"])
        #expect(library.wallpapers.allSatisfy { max($0.thumbnail.width, $0.thumbnail.height) <= WallpaperDecoder.gridSide })
        #expect(Set(library.wallpapers.map(\.palette.environment)).count == 3, "each image its own palette")

        // The same order the rotation gives for the same seed: the library
        // draws from its generator only for the order.
        var generator = SplitMix64(seed: 42)
        var expected = WallpaperRotation(items: sources, using: &generator)
        #expect(library.current == expected.current)
        #expect(library.palette == library.wallpapers.first { $0.source == library.current }?.palette)

        var shown = [library.current]
        for minute in 1...5 {
            await clock.sleeper(until: ManualClock.at(.seconds(60 * minute)))
            clock.advance(by: .seconds(60))
            expected.advance(using: &generator)
            guard await eventually("minute \(minute)'s wallpaper", { library.current == expected.current }) else { return }
            await library.settled()
            shown.append(library.current)
        }
        #expect(log.durations.prefix(5).allSatisfy { $0 == .seconds(60) })
        for i in 1..<shown.count {
            #expect(shown[i] != shown[i - 1], "never the same twice in a row")
        }
        #expect(Set(shown.prefix(3)).count == 3, "every image once before any repeats")
    }

    @Test("show next and show act at once, and a change of interval starts the schedule again")
    func showsAtOnce() async throws {
        let folder = try TestFolder()
        try folder.write("a.png", .crimson)
        try folder.write("b.png", .leaf)
        try folder.write("c.png", .sky)
        let clock = ManualClock()
        let log = SleepLog(clock)
        let library = WallpaperLibrary(
            settings: WallpaperSettings(folder: folder.path, interval: .fiveMinutes),
            seed: 7, allowsFolders: true, sleep: log.sleep, hold: .zero
        )
        defer { library.stop() }
        library.start()
        await library.settled()
        var generator = SplitMix64(seed: 7)
        var expected = WallpaperRotation(items: library.wallpapers.map(\.source), using: &generator)
        #expect(library.current == expected.current)
        await eventually("the first change scheduled") { log.durations == [.seconds(300)] }

        library.showNext()
        await library.settled()
        expected.advance(using: &generator)
        #expect(library.current == expected.current)
        await eventually("a change starts the schedule again") { log.durations.count == 2 }

        let other = try #require(library.wallpapers.map(\.source).first { $0 != library.current })
        library.show(other)
        await library.settled()
        #expect(library.current == other)
        #expect(library.palette == library.wallpapers.first { $0.source == other }?.palette)
        await eventually("and again") { log.durations.count == 3 }

        library.setInterval(.never)
        await library.settled()
        try await Task.sleep(for: .milliseconds(50))
        #expect(log.durations.count == 3, "never schedules nothing")
        #expect(library.settings.interval == .never)
        library.setInterval(.fifteenMinutes)
        await eventually("the schedule starts again") { log.durations.count == 4 }
        #expect(log.durations.last == .seconds(900))

        // One not among them is not shown.
        let current = library.current
        library.show(.file(WallpaperFile(path: folder.path + "/z.png", name: "z.png", size: 1, modified: nil)))
        await library.settled()
        #expect(library.current == current)
    }

    @Test("a rescan measures only what is new or changed, and a change of folder is saved")
    func rescans() async throws {
        let folder = try TestFolder()
        try folder.write("a.png", .crimson)
        try folder.write("b.png", .leaf)
        let defaults = try #require(UserDefaults(suiteName: "farsight.wallpaper.test.\(UUID().uuidString)"))
        let store = WallpaperSettingsStore(defaults: defaults)
        let library = WallpaperLibrary(store: store, seed: 3, allowsFolders: true, hold: .zero)
        defer { library.stop() }
        library.start()
        await library.settled()
        #expect(library.measured == 1, "FarCast's own, for the grid")

        library.setFolder(folder.path)
        await library.settled()
        #expect(store.load().folder == folder.path)
        #expect(library.measured == 3)
        #expect(library.status == .folder(images: 2, skipped: []))

        library.rescan()
        await library.settled()
        #expect(library.measured == 3, "nothing new")

        try folder.write("c.png", .sky)
        try folder.write("a.png", .sky, size: CGSize(width: 90, height: 40))
        library.rescan()
        await library.settled()
        #expect(library.measured == 5, "the new one and the changed one")
        #expect(library.wallpapers.map(\.source.name) == ["a.png", "b.png", "c.png"])

        library.useBuiltIn()
        await library.settled()
        #expect(store.load().folder == nil)
        #expect(library.current == .builtIn && library.status == .builtIn)
        #expect(library.wallpapers.map(\.source) == [.builtIn])
        #expect(library.measured == 5, "FarCast's own is measured once")
    }

    @Test("a folder with no usable image, or one that cannot be read, falls back to FarCast's own and says why")
    func fallsBack() async throws {
        let folder = try TestFolder()
        try Data("not an image".utf8).write(to: folder.url.appending(path: "bad.png"))
        try Data("not an image either".utf8).write(to: folder.url.appending(path: "notes.txt"))

        for (settings, status) in [
            (WallpaperSettings(folder: folder.path), WallpaperStatus.fallback(.noImage(skipped: [.init(name: "bad.png", reason: .unreadable)]))),
            (WallpaperSettings(folder: folder.path + "/missing"), .fallback(.missing)),
            (WallpaperSettings(folder: folder.path + "/bad.png"), .fallback(.notAFolder)),
            (WallpaperSettings(folder: "relative/path"), .fallback(.notAbsolute)),
        ] {
            let library = WallpaperLibrary(settings: settings, seed: 1, allowsFolders: true, hold: .zero)
            library.start()
            await library.settled()
            #expect(library.status == status, "\(settings.folder ?? "")")
            #expect(library.current == .builtIn)
            #expect(library.palette == .standard)
            #expect(library.wallpapers.map(\.source) == [.builtIn])
            library.stop()
        }

        // One good image among them: shown, and nothing scheduled.
        try folder.write("good.png", .crimson)
        let log = SleepLog()
        let library = WallpaperLibrary(settings: WallpaperSettings(folder: folder.path), seed: 1, allowsFolders: true, sleep: log.sleep, hold: .zero)
        defer { library.stop() }
        library.start()
        await library.settled()
        #expect(library.status == .folder(images: 1, skipped: [.init(name: "bad.png", reason: .unreadable)]))
        #expect(library.current?.name == "good.png")
        #expect(log.durations.isEmpty)
        #expect(library.status.text == "1 wallpaper · 1 skipped (1 unreadable)")
    }

    @Test("an image gone since it was measured is dropped when its turn comes, and counted")
    func dropsWhatIsGone() async throws {
        let folder = try TestFolder()
        try folder.write("a.png", .crimson)
        try folder.write("b.png", .leaf)
        try folder.write("c.png", .sky)
        let library = WallpaperLibrary(
            settings: WallpaperSettings(folder: folder.path, interval: .never),
            seed: 5, allowsFolders: true, hold: .seconds(3600)
        )
        defer { library.stop() }
        library.start()
        await library.settled(ahead: false)
        let gone = try #require(library.wallpapers.map(\.source).first { $0 != library.current })
        guard case .file(let file) = gone else { throw TestFolder.Unexpected() }
        try FileManager.default.removeItem(atPath: file.path)

        library.show(gone)
        await library.settled(ahead: false)
        #expect(library.current != gone && library.current != nil && library.current != .builtIn)
        #expect(library.status == .folder(images: 2, skipped: [.init(name: file.name, reason: .unreadable)]))
        #expect(!library.wallpapers.map(\.source).contains(gone))
    }

    // MARK: - Prepared

    @Test("at most two prepared wallpapers are held, each under the cap, at the size the largest window needs")
    func prepared() async throws {
        let folder = try TestFolder()
        try folder.write("a.png", .crimson, size: CGSize(width: 2000, height: 1000), accent: .snow)
        try folder.write("b.png", .leaf, size: CGSize(width: 2000, height: 1000), accent: .snow)
        try folder.write("c.png", .sky, size: CGSize(width: 2000, height: 1000), accent: .snow)
        let library = WallpaperLibrary(
            settings: WallpaperSettings(folder: folder.path, interval: .never),
            seed: 9, allowsFolders: true, hold: .zero
        )
        defer { library.stop() }
        let small = UUID(), large = UUID()
        library.need(CGSize(width: 600, height: 300), for: small)
        library.start()
        await library.settled()
        #expect(library.held == 2, "the one shown and the one coming")
        let shown = try #require(library.shown)
        #expect(max(shown.image.width, shown.image.height) == 600)
        #expect(shown.frosted.width == 150 && shown.frosted.height == 75)
        for form in [shown.image, shown.frosted] {
            let pixels = try #require(Pixels(form))
            var brightest = 0.0
            for y in 0..<form.height {
                for x in 0..<form.width {
                    brightest = max(brightest, Light.luminance(pixels.linear(x, y)))
                }
            }
            #expect(brightest <= WallpaperCap.luminance && brightest > 0.25, "brightest \(brightest)")
        }

        // A larger window: the one shown again, sharper, with no crossfade.
        let before = library.current
        library.need(CGSize(width: 1800, height: 900), for: large)
        await library.settled()
        #expect(library.current == before && library.previous == nil)
        #expect(library.shown.map { max($0.image.width, $0.image.height) } == 1800)
        // Never above 4096, and never larger than the image.
        library.need(CGSize(width: 9000, height: 4500), for: large)
        await library.settled()
        #expect(library.shown.map { max($0.image.width, $0.image.height) } == 2000)
        library.release(large)
        #expect(library.held <= 2)

        // While one crossfades in, the one going is held, and nothing else.
        let holding = WallpaperLibrary(
            settings: WallpaperSettings(folder: folder.path, interval: .never),
            seed: 9, allowsFolders: true, hold: .seconds(3600)
        )
        defer { holding.stop() }
        holding.start()
        await holding.settled(ahead: false)
        holding.showNext()
        await holding.settled(ahead: false)
        #expect(holding.previous != nil && holding.shown != nil)
        #expect(holding.held == 2)
        #expect(holding.layers.map(\.source) == [holding.previous?.source, holding.shown?.source].compactMap { $0 })
    }

    @Test("a wallpaper's palette is taken from its colours, and the meaning colours stay")
    func paletteFromColors() async throws {
        let folder = try TestFolder()
        let red = SRGBColor(hex: 0xB03A2E)
        try folder.write("red.png", red, accent: .snow)
        let library = WallpaperLibrary(settings: WallpaperSettings(folder: folder.path), seed: 1, allowsFolders: true, hold: .zero)
        defer { library.stop() }
        library.start()
        await library.settled()
        let palette = library.palette
        #expect(palette != .standard)
        let hue = red.oklch.h
        #expect(OKLCh.hueDistance(palette.environment.ground.oklch.h, hue) < 6, "the ground takes the image's shadow hue")
        #expect(palette.environment.ground.oklch.c > 0.02)
        #expect(abs(palette.environment.ground.oklch.l - EnvironmentToken.ground.lightness) < 0.01)
        #expect(palette.running == Palette.standard.running && palette.denied == Palette.standard.denied)
    }

    @Test("an image whose proportions differ from the window's is prepared at the size it is drawn, so it is not enlarged on screen")
    func preparedAsDrawn() async throws {
        let folder = try TestFolder()
        try folder.write("tall.png", .sky, size: CGSize(width: 1500, height: 3000), accent: .snow)
        let library = WallpaperLibrary(
            settings: WallpaperSettings(folder: folder.path, interval: .never),
            seed: 1, allowsFolders: true, hold: .zero
        )
        defer { library.stop() }
        let window = CGSize(width: 1200, height: 800)
        library.need(window, for: UUID())
        library.start()
        await library.settled()
        let shown = try #require(library.shown)
        #expect(shown.source.name == "tall.png")
        // Aspect-filled in 1200 × 800 it is drawn 1200 × 2400: prepared at
        // that, not at the window's long side, 1200.
        #expect(shown.image.width == 1200 && shown.image.height == 2400)
        let fill = WallpaperLayers.fill(shown.image, in: window)
        #expect(fill.width <= CGFloat(shown.image.width) && fill.height <= CGFloat(shown.image.height))
        #expect(shown.size == CGSize(width: 1500, height: 3000))
    }

    @Test("a change asked for while the one shown fades in keeps the one going under it until the fade ends")
    func changeDuringFade() async throws {
        let folder = try TestFolder()
        for (name, color) in [("a.png", SRGBColor.crimson), ("b.png", .leaf), ("c.png", .sky)] {
            try folder.write(name, color, size: CGSize(width: 2000, height: 1000), accent: .snow)
        }
        // A hold longer than the test, so nothing is prepared ahead and the
        // change has to be prepared while the first one still fades in.
        let library = WallpaperLibrary(
            settings: WallpaperSettings(folder: folder.path, interval: .never),
            seed: 4, allowsFolders: true, hold: .seconds(3600)
        )
        defer { library.stop() }
        library.start()
        await library.settled(ahead: false)
        // The folder's first fades in over FarCast's own.
        let fadeEnds = try #require(library.fadeEnds)
        #expect(library.previous?.source == .builtIn)
        let before = library.current
        // When either of the two first changes, taken as it does: other
        // suites share the main actor, and a look at the clock from here can
        // come after the fade.
        let changed = Mutex<ContinuousClock.Instant?>(nil)
        withObservationTracking {
            _ = (library.previous, library.current)
        } onChange: {
            changed.withLock { $0 = ContinuousClock.now }
        }
        library.showNext()
        await library.settled(ahead: false)
        let changedAt = try #require(changed.withLock { $0 })
        #expect(changedAt >= fadeEnds, "the one going let go while the one shown still fades in")
        #expect(library.current != before && library.previous?.source == before)
        #expect(library.held == 2)
    }

    @Test("while a folder is measured, a click on an image already measured shows it at once, and Show next steps through those")
    func showsWhileMeasuring() async throws {
        let folder = try TestFolder()
        for (name, color) in [("a.png", SRGBColor.crimson), ("b.png", .leaf), ("c.png", .sky), ("d.png", .snow)] {
            try folder.write(name, color)
        }
        let gate = Gate()
        let log = SleepLog()
        let library = WallpaperLibrary(
            settings: WallpaperSettings(folder: folder.path, interval: .oneMinute),
            seed: 3, allowsFolders: true, sleep: log.sleep, hold: .zero,
            measure: { url, source, lane in
                // c and d are held back until the gate opens.
                if !["a.png", "b.png"].contains(source.name) { await gate.wait() }
                return await WallpaperLibrary.defaultMeasure(url, source, lane)
            }
        )
        defer {
            gate.open()
            library.stop()
        }
        library.start()
        await eventually("a and b measured") { library.wallpapers.map(\.source.name) == ["a.png", "b.png"] }
        #expect(library.registering == WallpaperLibrary.Registering(done: 2, total: 4))
        let a = try #require(library.wallpapers.first).source
        library.show(a)
        guard await eventually("a shown while c and d are measured", { library.current == a }) else { return }
        #expect(library.registering != nil && library.status == .builtIn)
        library.showNext()
        guard await eventually("then b, in the folder's order", { library.current?.name == "b.png" }) else { return }
        library.showNext()
        guard await eventually("then a again", { library.current == a }) else { return }
        // Nothing not yet measured is shown, and nothing is scheduled.
        library.show(.file(WallpaperFile(path: folder.path + "/c.png", name: "c.png", size: 1, modified: nil)))
        try await Task.sleep(for: .milliseconds(50))
        #expect(library.current == a && log.durations.isEmpty)

        gate.open()
        await library.settled()
        #expect(library.registering == nil)
        #expect(library.status == .folder(images: 4, skipped: []))
        #expect(library.current == a, "the order, made once all are measured, starts at the one shown")
        await eventually("the schedule starts") { log.durations == [.seconds(60)] }
    }

    @Test("after a rescan, the wallpaper prepared ahead is the next of the order made again")
    func aheadAfterRescan() async throws {
        let folder = try TestFolder()
        for (name, color) in [("a.png", SRGBColor.crimson), ("b.png", .leaf), ("c.png", .sky), ("d.png", .snow)] {
            try folder.write(name, color)
        }
        let items = try WallpaperFolder.scan(folder.path).get().files.map(WallpaperSource.file)
        // A seed whose order, made again from the one shown, has another
        // next: the library draws from its generator only for its orders.
        var chosen: (seed: UInt64, first: WallpaperSource?, again: WallpaperSource?)?
        for seed in UInt64(1)...500 {
            var generator = SplitMix64(seed: seed)
            let first = WallpaperRotation(items: items, using: &generator)
            let again = WallpaperRotation(items: items, start: first.current, using: &generator)
            if first.next != again.next {
                chosen = (seed, first.next, again.next)
                break
            }
        }
        let seed = try #require(chosen)
        let library = WallpaperLibrary(
            settings: WallpaperSettings(folder: folder.path, interval: .never),
            seed: seed.seed, allowsFolders: true, hold: .zero
        )
        defer { library.stop() }
        library.start()
        await library.settled()
        #expect(library.preparedAhead == seed.first)
        library.rescan()
        await library.settled()
        #expect(library.preparedAhead == seed.again)
        #expect(library.held == 2)
    }

    // MARK: - Reading the files

    @Test("a file is decoded only as JPEG, PNG, HEIC, HEIF, WebP or TIFF, whatever its name; one of another format is unreadable")
    func formatsByContent() async throws {
        let folder = try TestFolder()
        try folder.write("photo.jpg", .crimson, type: .jpeg)
        try folder.write("scan.tiff", .leaf, type: .tiff)
        try folder.write("really-png.jpg", .sky)
        try folder.write("really-gif.jpg", .sky, type: .gif)
        try folder.write("really-bmp.png", .sky, type: .bmp)
        for name in ["really-gif.jpg", "really-bmp.png"] {
            #expect(WallpaperDecoder.imageSource(folder.url.appending(path: name)) == nil, "\(name)")
        }
        #expect(WallpaperDecoder.imageSource(folder.url.appending(path: "photo.jpg")) != nil)
        let library = WallpaperLibrary(settings: WallpaperSettings(folder: folder.path, interval: .never), seed: 1, allowsFolders: true, hold: .zero)
        defer { library.stop() }
        library.start()
        await library.settled()
        #expect(library.status == .folder(images: 3, skipped: [
            .init(name: "really-bmp.png", reason: .unreadable), .init(name: "really-gif.jpg", reason: .unreadable),
        ]))
        #expect(library.wallpapers.map(\.source.name) == ["photo.jpg", "really-png.jpg", "scan.tiff"])
    }

    @Test("an image is decoded upright, its EXIF orientation applied, for the grid and for the map")
    func upright() async throws {
        let folder = try TestFolder()
        try folder.write("turned.jpg", .crimson, size: CGSize(width: 64, height: 40), type: .jpeg, orientation: 6)
        let file = try #require(try WallpaperFolder.scan(folder.path).get().files.first)
        let url = URL(fileURLWithPath: file.path)
        let registered = try #require(await onLane { WallpaperDecoder.register(url, as: .file(file), cancellation: $0) })
        #expect(registered.thumbnail.width == 40 && registered.thumbnail.height == 64)
        let prepared = try #require(await onLane { WallpaperDecoder.prepare(url, as: .file(file), palette: .standard, longSide: 600, cancellation: $0) })
        #expect(prepared.image.width == 40 && prepared.image.height == 64)
        #expect(prepared.size == CGSize(width: 40, height: 64))
    }

    @Test("a file swapped for a link, or grown, after it was measured is not decoded, and is counted unreadable")
    func refusesWhatChanged() async throws {
        let folder = try TestFolder(), outside = try TestFolder()
        try folder.write("a.png", .crimson)
        try folder.write("b.png", .leaf)
        try folder.write("c.png", .sky)
        try outside.write("x.png", .snow, size: CGSize(width: 90, height: 60))
        // Nothing prepared ahead, so each is decoded after it changed.
        let library = WallpaperLibrary(
            settings: WallpaperSettings(folder: folder.path, interval: .never),
            seed: 8, allowsFolders: true, hold: .seconds(3600)
        )
        defer { library.stop() }
        library.start()
        await library.settled(ahead: false)
        let kept = try #require(library.current)
        let others = library.wallpapers.map(\.source).filter { $0 != kept }
        guard others.count == 2, case .file(let linked) = others[0], case .file(let grown) = others[1] else { throw TestFolder.Unexpected() }

        try FileManager.default.removeItem(atPath: linked.path)
        try FileManager.default.createSymbolicLink(atPath: linked.path, withDestinationPath: outside.url.appending(path: "x.png").path)
        let linkedURL = URL(fileURLWithPath: linked.path), grownURL = URL(fileURLWithPath: grown.path)
        let linkedRegistered = await onLane { WallpaperDecoder.register(linkedURL, as: .file(linked), cancellation: $0) != nil }
        let linkedPrepared = await onLane { WallpaperDecoder.prepare(linkedURL, as: .file(linked), palette: .standard, longSide: 600, cancellation: $0) != nil }
        #expect(!linkedRegistered && !linkedPrepared)
        let handle = try FileHandle(forWritingTo: grownURL)
        try handle.seekToEnd()
        try handle.write(contentsOf: Data(count: 4096))
        try handle.close()
        let grownPrepared = await onLane { WallpaperDecoder.prepare(grownURL, as: .file(grown), palette: .standard, longSide: 600, cancellation: $0) != nil }
        #expect(!grownPrepared)

        library.show(others[0])
        await library.settled(ahead: false)
        library.show(others[1])
        await library.settled(ahead: false)
        #expect(library.current == kept)
        let skipped = [linked, grown]
            .sorted { WallpaperFolder.precedes($0.name, $1.name) }
            .map { WallpaperFolder.Skipped(name: $0.name, reason: .unreadable) }
        #expect(library.status == .folder(images: 1, skipped: skipped))
    }

    // MARK: - Where the work runs

    @Test("many libraries showing FarCast's own HEIC at once all show it: no decode waits on a pool its own work needs")
    func manyAtOnce() async throws {
        // Twice as many as the shared pool has threads. Where HEIC is decoded
        // in software (an iOS simulator), a decode blocks its thread until
        // the decoder's own work is done; decodes on Swift's shared pool held
        // every one of its threads, and that work never ran.
        let count = 2 * ProcessInfo.processInfo.activeProcessorCount
        let libraries = (0..<count).map { WallpaperLibrary(seed: UInt64($0), allowsFolders: false, hold: .zero) }
        defer {
            for library in libraries { library.stop() }
        }
        for library in libraries { library.start() }
        await eventually("all \(count) libraries show FarCast's own and have registered it") {
            libraries.allSatisfy { $0.current == .builtIn && $0.wallpapers.map(\.source) == [.builtIn] }
        }
        // Nothing is awaited here: after a deadlock, it never would return.
        // Each library is stopped, and the test ends.
    }

    @Test("a lane runs its work on its own queue, not on its caller, and the library's work runs on its lanes")
    func runsOnLanes() async throws {
        let lane = WallpaperLane("probe", qos: .utility)
        #expect(lane.label == "com.sofmon.farcast.wallpaper.probe")
        #expect(DispatchQueue.getSpecific(key: WallpaperLane.key) == nil, "the caller is on no lane")
        let (on, onMain) = await lane.run { _ in (DispatchQueue.getSpecific(key: WallpaperLane.key), Thread.isMainThread) }
        #expect(on == lane.label && !onMain)
        #expect(lane.jobs == 1)

        // The library's own, each at its quality of service.
        let folder = try TestFolder()
        for (name, color) in [("a.png", SRGBColor.crimson), ("b.png", .leaf), ("c.png", .sky)] {
            try folder.write(name, color)
        }
        let library = WallpaperLibrary(
            settings: WallpaperSettings(folder: folder.path, interval: .never),
            seed: 2, allowsFolders: true, hold: .zero
        )
        defer { library.stop() }
        let lanes = library.lanes
        #expect(lanes.measure.count == min(max(ProcessInfo.processInfo.activeProcessorCount / 2, 1), 4))
        #expect(lanes.show.queue.qos.qosClass == .userInitiated)
        #expect(([lanes.ahead, lanes.folder] + lanes.measure).allSatisfy { $0.queue.qos.qosClass == .utility })
        let labels = ([lanes.show, lanes.ahead, lanes.folder] + lanes.measure).map(\.label)
        #expect(Set(labels).count == labels.count && labels.allSatisfy { $0.hasPrefix("com.sofmon.farcast.wallpaper.") })
        library.start()
        await library.settled()
        #expect(library.status == .folder(images: 3, skipped: []))
        // FarCast's own and then the folder's first on the show lane, the
        // next on the ahead lane, the scan alone on the folder lane, and each
        // image registered once, on a measure lane.
        #expect(lanes.show.jobs >= 2 && lanes.ahead.jobs >= 1 && lanes.folder.jobs == 1)
        #expect(lanes.measure.map(\.jobs).reduce(0, +) == 3)
        #expect(library.preparedAhead != nil)

        // FarCast's own alone: shown on the show lane, and registered for the
        // grid on the folder lane, with no scan there before it.
        let own = WallpaperLibrary(seed: 2, allowsFolders: false, hold: .zero)
        defer { own.stop() }
        own.start()
        await own.settled()
        #expect(own.current == .builtIn && own.wallpapers.map(\.source) == [.builtIn])
        #expect(own.lanes.show.jobs == 1 && own.lanes.folder.jobs == 1)
        #expect(own.lanes.measure.map(\.jobs).reduce(0, +) == 0)
    }

    @Test("work on a lane learns that its waiter was cancelled, before it starts or while it runs; work that starts after returns nil")
    func laneCancelled() async throws {
        let url = try #require(WallpaperLibrary.builtInURL)
        let lane = WallpaperLane("probe", qos: .utility)
        // Cancelled before it runs: the cancellation is set before the work
        // starts, and FarCast's own, which would be prepared, is not.
        let early = Task { await lane.run { WallpaperDecoder.prepare(url, as: .builtIn, palette: .standard, longSide: 600, cancellation: $0) == nil } }
        early.cancel()
        #expect(await early.value)
        let registeredEarly = Task { await lane.run { WallpaperDecoder.register(url, as: .builtIn, cancellation: $0) == nil } }
        registeredEarly.cancel()
        #expect(await registeredEarly.value)
        let made = await lane.run { WallpaperDecoder.prepare(url, as: .builtIn, palette: .standard, longSide: 600, cancellation: $0) != nil }
        #expect(made, "not cancelled, it is prepared")

        // Cancelled while it runs: the work sees it, at its next look.
        let started = Gate()
        let running = Task {
            await lane.run { cancellation -> Bool in
                started.open()
                let deadline = ContinuousClock.now + .seconds(60)
                while !cancellation.isCancelled, ContinuousClock.now < deadline {
                    Thread.sleep(forTimeInterval: 0.002)
                }
                return cancellation.isCancelled
            }
        }
        guard await eventually("the work started", { started.isOpen }) else { return }
        running.cancel()
        #expect(await running.value)
    }

    @Test("the decoder stops at every place it looks whether it is still wanted, and none of its looks is taken away")
    func decoderStops() async throws {
        let url = try #require(WallpaperLibrary.builtInURL)
        // How many times each looks when it is not stopped: once before the
        // file is opened, and after each step that decodes or draws. A look
        // taken away is a count that falls. That the first comes before the
        // file is opened is read from the decoder, not seen here.
        let kinds: [(name: String, looks: Int, run: @Sendable (WallpaperCancellation) -> Bool)] = [
            ("prepare", 4, { WallpaperDecoder.prepare(url, as: .builtIn, palette: .standard, longSide: 600, cancellation: $0) != nil }),
            ("register", 5, { WallpaperDecoder.register(url, as: .builtIn, cancellation: $0) != nil }),
        ]
        for kind in kinds {
            let whole = WallpaperCancellation()
            let done = await onLane { _ in kind.run(whole) }
            #expect(done && whole.looks == kind.looks, "\(kind.name), not stopped: done, after \(whole.looks) looks")
            // Set at any look, it returns nil there and looks no more; set
            // at the first, before the file is opened.
            for look in 1...kind.looks {
                let stopping = WallpaperCancellation(setAtLook: look)
                let made = await onLane { _ in kind.run(stopping) }
                #expect(!made && stopping.looks == look, "\(kind.name), set at look \(look): stopped after \(stopping.looks)")
            }
        }
    }

    @Test("after stop(), nothing asked before it is shown, prepared, scheduled or measured")
    func stopsEverything() async throws {
        let folder = try TestFolder()
        for (name, color) in [("a.png", SRGBColor.crimson), ("b.png", .leaf), ("c.png", .sky)] {
            try folder.write(name, color)
        }
        let log = SleepLog()
        let library = WallpaperLibrary(
            settings: WallpaperSettings(folder: folder.path, interval: .oneMinute),
            seed: 6, allowsFolders: true, sleep: log.sleep, hold: .zero
        )
        let gate = Gate()
        defer {
            gate.open()
            library.stop()
        }
        library.start()
        await library.settled()
        let shown = try #require(library.current)
        let other = try #require(library.wallpapers.map(\.source).first { $0 != shown && $0 != library.preparedAhead })
        guard await eventually("the first change scheduled", { log.durations.count == 1 }) else { return }

        // A change under way when stop() lands: its prepare waits on the show
        // lane behind a job that holds it, and another change waits behind
        // that one. stop() cancels only the last.
        let before = library.lanes.show.jobs
        let holding = Task {
            await library.lanes.show.run { _ in
                let deadline = ContinuousClock.now + .seconds(60)
                while !gate.isOpen, ContinuousClock.now < deadline {
                    Thread.sleep(forTimeInterval: 0.002)
                }
            }
        }
        guard await eventually("the show lane held", { library.lanes.show.jobs == before + 1 }) else { return }
        let prepared = library.prepared
        library.show(other)
        guard await eventually("its prepare under way", { library.prepared == prepared + 1 }) else { return }
        library.showNext()
        library.stop()
        gate.open()
        await holding.value
        await library.settled()
        #expect(library.current == shown, "the change under way is not shown")
        #expect(library.prepared == prepared + 1, "and nothing more is prepared, ahead or not")
        #expect(library.preparedAhead == nil)
        #expect(log.durations.count == 1, "nor scheduled")

        // A rescan asked just before stop() lists and measures nothing.
        let rescanning = WallpaperLibrary(settings: WallpaperSettings(folder: folder.path, interval: .never), seed: 6, allowsFolders: true, hold: .zero)
        defer { rescanning.stop() }
        rescanning.start()
        await rescanning.settled()
        try folder.write("d.png", .snow)
        let measured = rescanning.measured
        rescanning.rescan()
        rescanning.stop()
        await rescanning.settled()
        #expect(rescanning.measured == measured)
        #expect(rescanning.lanes.folder.jobs == 1, "the first scan, and no other")
    }
}

// MARK: - Support

/// Holds back what waits on it until it is opened.
nonisolated final class Gate: Sendable {
    private let opened = Mutex(false)

    func open() {
        opened.withLock { $0 = true }
    }

    var isOpen: Bool { opened.withLock { $0 } }

    func wait() async {
        while !isOpen, !Task.isCancelled {
            try? await Task.sleep(for: .milliseconds(5))
        }
    }
}

/// `body` run on a serial queue of its own, as the library runs its image
/// work, never on Swift's shared pool: a decoder can block its thread until
/// its own work is done, and decodes holding every thread of that pool
/// deadlocked where HEIC is decoded in software.
func onLane<T: Sendable>(_ body: @escaping @Sendable (WallpaperCancellation) -> T) async -> T {
    await WallpaperLane("test", qos: .userInitiated).run(body)
}

/// A folder of its own under the temporary directory, removed when the test
/// is done with it.
final class TestFolder {
    let url: URL
    var path: String { url.path }

    struct Unexpected: Error {}

    init() throws {
        url = FileManager.default.temporaryDirectory.appending(path: "farsight-wallpapers-\(UUID().uuidString)", directoryHint: .isDirectory)
        try FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
    }

    deinit {
        try? FileManager.default.removeItem(at: url)
    }

    /// An image of one colour, with a band of `accent` across its top tenth,
    /// as a PNG or as `type`, and with `orientation` (EXIF) when given.
    func write(
        _ name: String, _ color: SRGBColor, size: CGSize = CGSize(width: 64, height: 40), accent: SRGBColor? = nil,
        type: UTType = .png, orientation: Int? = nil
    ) throws {
        guard let space = CGColorSpace(name: CGColorSpace.sRGB),
              let base = CIColor(red: color.red, green: color.green, blue: color.blue, alpha: 1, colorSpace: space) else { throw Unexpected() }
        let extent = CGRect(origin: .zero, size: size)
        var image = CIImage(color: base).cropped(to: extent)
        if let accent, let top = CIColor(red: accent.red, green: accent.green, blue: accent.blue, alpha: 1, colorSpace: space) {
            image = CIImage(color: top).cropped(to: CGRect(x: 0, y: size.height * 0.9, width: size.width, height: size.height * 0.1)).composited(over: image)
        }
        guard let drawn = CIContext().createCGImage(image, from: extent, format: .RGBA8, colorSpace: space),
              let destination = CGImageDestinationCreateWithURL(url.appending(path: name) as CFURL, type.identifier as CFString, 1, nil)
        else { throw Unexpected() }
        CGImageDestinationAddImage(destination, drawn, orientation.map { [kCGImagePropertyOrientation: $0] as CFDictionary })
        guard CGImageDestinationFinalize(destination) else { throw Unexpected() }
    }
}

extension SRGBColor {
    static let crimson = SRGBColor(hex: 0xC0392B)
    static let leaf = SRGBColor(hex: 0x27AE60)
    static let sky = SRGBColor(hex: 0x2E86DE)
    static let snow = SRGBColor(hex: 0xFFFFFF)
}

/// Every sleep a library asked for, and, given a clock, the sleep itself on
/// that clock; without one, a sleep that never ends until it is cancelled.
nonisolated final class SleepLog: Sendable {
    private let log = Mutex<[Duration]>([])
    private let clock: ManualClock?

    init(_ clock: ManualClock? = nil) {
        self.clock = clock
    }

    var durations: [Duration] { log.withLock { $0 } }

    var sleep: @Sendable (Duration) async throws -> Void {
        { [self] duration in
            log.withLock { $0.append(duration) }
            if let clock {
                try await clock.sleep(for: duration)
            } else {
                try await Task.sleep(for: .seconds(86_400))
            }
        }
    }
}

/// Waits, in real time, up to a minute, for `condition`: on a simulator
/// running every suite at once, preparing a wallpaper can take seconds.
/// False, with an issue recorded, when it never holds: a test then awaits
/// nothing more of the work it waited for, which may never end.
@MainActor
@discardableResult
func eventually(_ what: String, _ condition: () -> Bool) async -> Bool {
    for _ in 0..<6_000 {
        if condition() { return true }
        try? await Task.sleep(for: .milliseconds(10))
    }
    Issue.record("never: \(what)")
    return false
}
