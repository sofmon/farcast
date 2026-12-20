import CoreGraphics
import CoreImage
#if os(macOS)
import AppKit
#else
import UIKit
#endif
import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures

/// The wallpaper, and what it asks of everything drawn over it.
///
/// Readability is held to one contract. A wallpaper may be any image, but it
/// is shown no brighter than WallpaperCap.luminance (0.32), one curve on
/// luminance bringing it under; and its palette may be any the derivation can
/// make (`PaletteSeed`'s whole space). Over every colour under the cap,
/// however a surface is blended over it, and for every such palette, the
/// palette's surfaces must keep WCAG contrast — 4.5:1 for text, 3:1 for
/// lines — for what `readable()` lists:
/// - every connection line's colour, the keeper line's by health among them,
///   against its casing, the opaque ground under it, inside walls and out;
/// - labels on chips over the wallpaper: every line's, the gates', the
///   instances' spending and read state;
/// - the app strip's repo names on chips over anything the map shows, an
///   app's light page included;
/// - a group's text on its surface, over the instance's surface, over the
///   frosted wallpaper;
/// - a host's or device's card border against its card, by health and by
///   alert, and an app's state colour on its card;
/// - the text on a panel: in what the instance chip's disclosure opens, and
///   an app's cost and pill on its glance card;
/// - the text on a FarCast card, on its panel bar, its pill's words
///   included, against the bar, not the pill's or an alert banner's tint;
///   and the sheet's title row where it lies on its own ground, on its
///   panel;
/// - the FarCast button's glyphs on its chip, its chevron and its gear, at
///   3:1, as a glyph.
/// So the contract is checked against every colour under the cap and every
/// palette, not only today's wallpaper's, and the wallpaper is checked
/// against the cap on its own.
///
/// Not held to it, on purpose:
/// - outlines — an instance's wall and a group's frame, whose surface's own
///   edge, frosted and tinted against the open wallpaper, also marks them,
///   and an app card's plain border;
/// - faded lines and labels: stale ones (0.45 and 0.6), lines dimmed by
///   another app's focus (0.16);
/// - a stopped app's faded marker (0.35) and glance card (0.75);
/// - the dot grid, which is decorative and kept outside the walls;
/// - the map's lines and label chips where they cross a panel's light page;
/// - the expected part of the spending bar, lighter than the confirmed part
///   on purpose (`Theme.expectedShare`), whose figure is also written out;
/// - the HUD's Liquid Glass, which adapts to what is under it and was
///   checked by eye on the iPad simulator, not here, and FarCast's menu's
///   ground, the same glass tinted dark, with the sheet's title row on it
///   in the title band, not yet checked by eye;
/// - the casing itself, against the wallpaper: it is what a line is held
///   against, and it is no brighter than the ground.
@Suite("The wallpaper")
struct WallpaperTests {
    // MARK: - The cap

    @Test("the curve is below the cap and rising for every input, and near the identity in the dark")
    func curve() {
        let cap = WallpaperCap.luminance
        var above: [Double] = [], falling: [Double] = []
        var last = WallpaperCap.curve(0)
        #expect(last == 0)
        for i in 1...200_000 {
            let l = Double(i) / 100_000
            let c = WallpaperCap.curve(l)
            if c >= cap || c > l { above.append(l) }
            if c <= last { falling.append(l) }
            last = c
        }
        #expect(above.isEmpty, "at or over the cap, or brighter than it came, at \(above.prefix(5))")
        #expect(falling.isEmpty, "not rising at \(falling.prefix(5))")
        #expect(WallpaperCap.curve(1) > 0.3 && WallpaperCap.curve(1) < cap)
        #expect(WallpaperCap.curve(0.01) > 0.0098)
    }

    // MARK: - FarCast's own wallpaper

    @Test("FarCast's own wallpaper, prepared, is under the cap in both forms, and never enlarged")
    func builtInUnderCap() async throws {
        let url = try #require(WallpaperLibrary.builtInURL)
        let prepared = try #require(await onLane { WallpaperDecoder.prepare(url, as: .builtIn, palette: .standard, longSide: 4096, cancellation: $0) })
        #expect(prepared.image.width == 1536 && prepared.image.height == 1024)
        #expect(prepared.frosted.width == 384 && prepared.frosted.height == 256)
        #expect(prepared.size == CGSize(width: 1536, height: 1024))
        #expect(prepared.serves(WallpaperNeed(windows: [CGSize(width: 9000, height: 2000)])), "the whole of a smaller image serves any window")
        for (name, form) in [("open", prepared.image), ("frosted", prepared.frosted)] {
            let pixels = try #require(Pixels(form))
            var brightest = 0.0
            for y in 0..<form.height {
                for x in 0..<form.width {
                    brightest = max(brightest, Light.luminance(pixels.linear(x, y)))
                }
            }
            #expect(brightest <= WallpaperCap.luminance, "\(name): brightest pixel \(brightest)")
            #expect(brightest > WallpaperCap.luminance * 0.6, "\(name): compressed, not crushed (\(brightest))")
        }

        // A window that needs less gets less.
        let small = try #require(await onLane { WallpaperDecoder.prepare(url, as: .builtIn, palette: .standard, longSide: 600, cancellation: $0) })
        #expect(max(small.image.width, small.image.height) == 600)
        #expect(small.serves(WallpaperNeed(windows: [CGSize(width: 600, height: 400)])))
        #expect(!small.serves(WallpaperNeed(windows: [CGSize(width: 601, height: 400)])))
        #expect(!small.serves(WallpaperNeed(windows: [CGSize(width: 400, height: 401)])), "a tall window draws it larger than its long side")

        // Never above 4096, whatever the window asks.
        #expect(WallpaperDecoder.maximumSide == 4096)
        let asked = await onLane { WallpaperDecoder.prepare(url, as: .builtIn, palette: .standard, longSide: 9000, cancellation: $0)?.target }
        #expect(asked == 4096)
        let huge = WallpaperNeed(windows: [CGSize(width: 9000, height: 6000)])
        let needed = await onLane { WallpaperDecoder.prepare(url, as: .builtIn, palette: .standard, for: huge, cancellation: $0)?.target }
        #expect(needed == 4096)
    }

    @Test("a wallpaper is prepared at the long side it is drawn at, aspect-filled, in the largest window")
    func need() {
        let landscape = CGSize(width: 1440, height: 900)
        #expect(WallpaperNeed().longSide(for: CGSize(width: 3000, height: 2000)) == 2048, "before any window has said")
        #expect(WallpaperDecoder.defaultSide == 2048)
        // The same proportions: the window's long side.
        #expect(WallpaperNeed(windows: [landscape]).longSide(for: CGSize(width: 1600, height: 1000)) == 1440)
        // A hair under a pixel is that pixel: 1536 × 1024 in 600 × 400.
        #expect(WallpaperNeed(windows: [CGSize(width: 600, height: 400)]).longSide(for: CGSize(width: 1536, height: 1024)) == 600)
        // 16:9 in 16:10 is drawn wider than the window.
        #expect(WallpaperNeed(windows: [landscape]).longSide(for: CGSize(width: 1920, height: 1080)) == 1600)
        // A portrait photo in a landscape window, at twice its height.
        #expect(WallpaperNeed(windows: [landscape]).longSide(for: CGSize(width: 3000, height: 4500)) == 2160)
        #expect(WallpaperNeed(windows: [CGSize(width: 2880, height: 1800)]).longSide(for: CGSize(width: 3000, height: 4500)) == 4096)
        // Its size not known: the window's long side.
        #expect(WallpaperNeed(windows: [landscape]).longSide(for: nil) == 1440)
        // The largest of the windows.
        let two = WallpaperNeed(windows: [landscape, CGSize(width: 800, height: 1200)])
        #expect(two.longSide(for: CGSize(width: 1600, height: 1000)) == 1920)
    }

    @Test("a window asks for the wallpaper at the largest size it is drawn, the reserve it moves in and its growth at the closest zoom included, so it is never enlarged")
    func needIncludesReserve() throws {
        let window = CGSize(width: 1440, height: 900)
        let pixels = try #require(WorldScreen.wallpaperPixels(window, displayScale: 2))
        let grown = 2 * 1.06 * 1.03
        #expect(abs(pixels.width - 1440 * grown) < 1e-9 && abs(pixels.height - 900 * grown) < 1e-9)
        #expect(WorldScreen.wallpaperPixels(.zero, displayScale: 2) == nil)
        #expect(WorldScreen.wallpaperPixels(window, displayScale: .nan) == nil)
        for image in [CGSize(width: 1536, height: 1024), CGSize(width: 3000, height: 4500), CGSize(width: 1920, height: 1080), CGSize(width: 6000, height: 4000)] {
            let side = WallpaperNeed(windows: [pixels]).longSide(for: image)
            // However the camera moves it — still at the zoom-out limit, at
            // a pan limit, at the closest zoom — in points, twice as many
            // pixels, up to the most ever prepared.
            for parallax in [CGVector.zero, CGVector(dx: 1, dy: -1), CGVector(dx: -0.4, dy: 0.7)] {
                for depth: CGFloat in [0, 0.5, 1] {
                    let drawn = WallpaperParallax.rect(
                        fill: WallpaperLayers.fill(image, in: window), viewport: window, parallax: parallax, depth: depth, reduceMotion: false
                    )
                    let wanted = min(max(drawn.width, drawn.height) * 2, CGFloat(WallpaperDecoder.maximumSide))
                    #expect(CGFloat(side) >= wanted - 1e-6, "\(image) at \(parallax) × \(depth): \(side) for \(drawn.size)")
                }
            }
        }
    }

    @Test("a change of wallpaper crossfades over 1.2 s, eased in and out, and with Reduce Motion is swapped at once")
    func changeAnimation() {
        #expect(WorldScreen.changeAnimation(reduceMotion: true) == nil)
        #expect(WorldScreen.changeAnimation(reduceMotion: false) == WorldScreen.crossfade)
        #expect(WorldScreen.crossfade == Animation.easeInOut(duration: 1.2))
        #expect(WallpaperLibrary.crossfade == .milliseconds(1200))
    }

    @Test("Palette.standard is what the derivation makes of FarCast's own wallpaper")
    func standardPinned() async throws {
        let url = try #require(WallpaperLibrary.builtInURL)
        let registered = try #require(await onLane { WallpaperDecoder.register(url, as: .builtIn, cancellation: $0) })
        let derived = Palette(registered.analysis).environment
        #expect(WallpaperDecoder.gridSide == 192)
        #expect(max(registered.thumbnail.width, registered.thumbnail.height) == 192)
        // One 8-bit level of room per channel: a platform's HEIC decoder may
        // move a cluster's centre by that much.
        for token in EnvironmentToken.allCases {
            let want = Palette.standard.environment[token], have = derived[token]
            let worst = [(want.red, have.red), (want.green, have.green), (want.blue, have.blue)]
                .map { abs($0.0 - $0.1) * 255 }.max() ?? 0
            #expect(worst <= 1.0001, "\(token): standard \(String(want.hex, radix: 16)), derived \(String(have.hex, radix: 16))")
        }
    }

    @Test("a palette draws the colours its numbers hold, and its surfaces at their opacities")
    func paletteColors() {
        let palette = Palette.standard
        for token in EnvironmentToken.allCases {
            let color: Color = switch token {
            case .ground: palette.ground
            case .territory: palette.territory
            case .groupFill: palette.groupFill
            case .panel: palette.panel
            case .panelBar: palette.panelBar
            case .panelStroke: palette.panelStroke
            case .wall: palette.wall
            case .groupStroke: palette.groupStroke
            case .systemGroupStroke: palette.systemGroupStroke
            case .text: palette.text
            case .secondaryText: palette.secondaryText
            case .tertiaryText: palette.tertiaryText
            }
            let paint = Paint(color), want = palette.environment[token].linearP3
            #expect(abs(paint.rgb.0 - want.0) < 1e-4 && abs(paint.rgb.1 - want.1) < 1e-4 && abs(paint.rgb.2 - want.2) < 1e-4, "\(token)")
            #expect(paint.opacity == 1)
        }
        #expect(abs(Paint(palette.chip).opacity - Palette.chipOpacity) < 1e-6)
        #expect(abs(Paint(palette.territorySurface).opacity - Palette.territorySurfaceOpacity) < 1e-6)
        #expect(abs(Paint(palette.groupSurface).opacity - Palette.groupSurfaceOpacity) < 1e-6)
        #expect(palette.casing == palette.ground)
        #expect(Paint(palette.casing).opacity == 1)
        #expect(ConnectionLayer.casingWidth == 3)
        #expect(palette.level(.unknown) == palette.secondaryText)
        #expect(palette.level(.warn90) == palette.warning && palette.level(.reached) == palette.critical && palette.level(.ok) == palette.running)
    }

    @Test("the meaning colours are the ones decided, the same on every palette")
    func meaningColors() {
        let palettes = [
            Palette.standard,
            Palette(PaletteSeed(shadowHue: 30, shadowChroma: 0.03, lightHue: 200, lightChroma: 0.1)),
            Palette(PaletteSeed(shadowHue: 250, shadowChroma: 0, lightHue: 80, lightChroma: 0.05)),
            Palette(PaletteSeed.neutral),
        ]
        for palette in palettes {
            let decided: [(String, Color, UInt32)] = [
                ("running", palette.running, 0x5ED3B2), ("stopped", palette.stopped, 0x8A93A0),
                ("focus", palette.focus, 0x7FB8F2), ("warning", palette.warning, 0xFF9F43),
                ("critical", palette.critical, 0xFF6A55), ("illustrative", palette.illustrative, 0xB7A4FF),
                ("money", palette.money, 0xE8C98A), ("observed", palette.observed, 0x7FB8F2),
                ("declared", palette.declared, 0xB4B9BF), ("denied", palette.denied, 0xFF6A55),
                ("storage", palette.storage, 0x5ED3B2), ("keeper", palette.keeper, 0xC9CFD6),
                ("planned", palette.planned, 0xB7A4FF), ("watch", palette.watch, 0x8A93A0),
                ("page", palette.page, 0xF3F1EC), ("pageInk", palette.pageInk, 0xD9D4CA),
                ("pageInkStrong", palette.pageInkStrong, 0xBEB6A8),
            ]
            for (name, color, hex) in decided {
                #expect(color == Color(SRGBColor(hex: hex)), "\(name) on \(palette.environment.ground.hex)")
            }
            #expect(palette.gridDot == Color.white.opacity(0.06))
        }
    }

    // MARK: - The wallpaper's move, as drawn

    /// A wallpaper of three bands across, a quarter, a half and a quarter of
    /// its width: red, blue and green in its open form; cyan, yellow and
    /// magenta in its frosted form, a quarter of its side. So where a band
    /// ends can be found on screen, inside a wall and out.
    static func bandedWallpaper() throws -> PreparedWallpaper {
        func bands(_ colours: [Color], width: CGFloat, height: CGFloat) throws -> CGImage {
            let renderer = ImageRenderer(content: HStack(spacing: 0) {
                colours[0].frame(width: width / 4)
                colours[1].frame(width: width / 2)
                colours[2].frame(width: width / 4)
            }.frame(width: width, height: height))
            renderer.scale = 1
            return try #require(renderer.cgImage)
        }
        let image = try bands([Color(red: 0.9, green: 0.1, blue: 0.1), Color(red: 0.1, green: 0.1, blue: 0.9), Color(red: 0.1, green: 0.9, blue: 0.1)], width: 640, height: 400)
        let frosted = try bands([Color(red: 0.1, green: 0.9, blue: 0.9), Color(red: 0.9, green: 0.9, blue: 0.1), Color(red: 0.9, green: 0.1, blue: 0.9)], width: 160, height: 100)
        return PreparedWallpaper(source: .builtIn, image: image, frosted: frosted, palette: .standard, target: 640, size: CGSize(width: 640, height: 400))
    }

    /// Where a band of `bandedWallpaper` ends on screen, in points, near `x`:
    /// the median, over `rows`, of where `channel` (0 red, 1 green) crosses
    /// halfway between its levels 30 points either side.
    static func bandEdge(_ drawn: (pixels: Pixels, width: Int, height: Int), near x: CGFloat, channel: Int, rows: [CGFloat]) -> CGFloat? {
        let found = rows.compactMap { y -> CGFloat? in
            let py = Int(y * 2)
            let level = { (px: Int) -> Double in
                let rgb = drawn.pixels.rgb(px, py)
                return channel == 0 ? rgb.0 : rgb.1
            }
            let lo = Int((x - 30) * 2), hi = Int((x + 30) * 2)
            guard lo >= 0, hi < drawn.width, py >= 0, py < drawn.height else { return nil }
            let middle = (level(lo) + level(hi)) / 2
            guard abs(level(lo) - level(hi)) > 0.3 else { return nil }
            for px in lo..<hi {
                let u = level(px), v = level(px + 1)
                if u != v, (u - middle) * (v - middle) <= 0 {
                    return (CGFloat(px) + 0.5 + CGFloat((middle - u) / (v - u))) / 2
                }
            }
            return nil
        }.sorted()
        return found.count == rows.count ? found[found.count / 2] : nil
    }

    @Test("the map's wallpaper moves with the frame's camera: across, against it, at either pan limit; larger at the closest zoom; not at all under Reduce Motion, which is off unless the map is given it")
    func wallpaperFollowsCamera() throws {
        let viewport = CGSize(width: 1440, height: 900)
        let wallpaper = try Self.bandedWallpaper()
        let model = WorldModel(world: try Fixtures.world())
        model.viewportChanged(to: viewport)
        let world = model.geometry.bounds
        let fill = WallpaperLayers.fill(wallpaper.image, in: viewport)
        for closest in [false, true] {
            for side: CGFloat in [-1, 1] {
                model.show(.world)
                // As close as the camera goes, one to one, where an active
                // app covers the wallpaper; or as far out.
                model.magnifyChanged(closest ? 100 : 0.01, at: CGPoint(x: 720, y: 450))
                model.magnifyEnded()
                model.look(at: CGPoint(x: world.midX + side * 1e7, y: world.midY), animated: false)
                let parallax = model.bounds.parallax(for: model.camera), depth = model.bounds.depth(for: model.camera)
                #expect(abs(parallax.dx - side) < 1e-9)
                #expect(depth == (closest ? 1 : 0))
                // At a pan limit the map lies on the other side, and only the
                // ground's dots lie over the wallpaper here: where its first
                // band ends at the left limit, its second at the right.
                let (share, channel): (CGFloat, Int) = side < 0 ? (0.25, 0) : (0.75, 1)
                let moving = WallpaperParallax.rect(fill: fill, viewport: viewport, parallax: parallax, depth: depth, reduceMotion: false)
                let still = WallpaperParallax.rect(fill: fill, viewport: viewport, parallax: parallax, depth: depth, reduceMotion: true)
                // Moved the way the map is, by the reserve, and grown about
                // its own centre.
                #expect(abs(moving.midX - still.midX + side * WallpaperParallax.reserve * fill.width) < 1e-6)
                let cases: [(reduceMotion: Bool?, rect: CGRect)] = [(false, moving), (true, still), (nil, moving)]
                for (reduceMotion, rect) in cases {
                    let map = if let reduceMotion {
                        WorldViewport(model: model, wallpapers: [wallpaper], reduceMotion: reduceMotion)
                    } else {
                        WorldViewport(model: model, wallpapers: [wallpaper])
                    }
                    let drawn = try Self.render(map, size: viewport)
                    let expected = rect.minX + rect.width * share
                    let edge = try #require(Self.bandEdge(drawn, near: expected, channel: channel, rows: [150, 300, 450, 600, 750]))
                    let given = reduceMotion.map { "Reduce Motion \($0)" } ?? "Reduce Motion not given"
                    #expect(abs(edge - expected) < 1, "closest \(closest), side \(side), \(given): the band ends at \(edge), not \(expected)")
                }
            }
        }
    }

    @Test("the screen gives the map the Reduce Motion setting it is drawn with: its wallpaper lies where the map given that setting draws it, not where the map given the other does")
    func screenPassesReduceMotion() async throws {
        let library = WallpaperLibrary(seed: 1, allowsFolders: false, hold: .zero)
        library.start()
        await library.settled()
        defer { library.stop() }
        let viewport = CGSize(width: 1440, height: 900)
        let model = WorldModel(world: try Fixtures.world())
        model.viewportChanged(to: viewport)
        // As far out as the camera goes, at the right pan limit: the wallpaper
        // is moved by the whole reserve, and the middle of the screen shows it.
        model.magnifyChanged(0.01, at: CGPoint(x: 720, y: 450))
        model.magnifyEnded()
        let world = model.geometry.bounds
        model.look(at: CGPoint(x: world.midX + 1e7, y: world.midY), animated: false)
        #expect(abs(model.bounds.parallax(for: model.camera).dx - 1) < 1e-9)
        // The setting as the renderer gives it, which is this Mac's. With it
        // off, a screen that gave the map `false` whatever the setting would
        // pass here too; with it on, one that gave `true` would.
        let setting = try Self.render(ReduceMotionSwatch(), size: CGSize(width: 2, height: 2)).pixels.rgb(1, 1).0 < 0.5
        let screen = try Self.render(WorldScreen(model: model, library: library), size: viewport)
        let given = try Self.render(WorldViewport(model: model, wallpapers: library.layers, reduceMotion: setting), size: viewport)
        let other = try Self.render(WorldViewport(model: model, wallpapers: library.layers, reduceMotion: !setting), size: viewport)
        // Summed over the middle of the screen, clear of the HUD.
        func distance(_ a: (pixels: Pixels, width: Int, height: Int), _ b: (pixels: Pixels, width: Int, height: Int)) -> Double {
            var total = 0.0
            for y in stride(from: 600, to: 1200, by: 4) {
                for x in stride(from: 1000, to: 1880, by: 4) {
                    let p = a.pixels.rgb(x, y), q = b.pixels.rgb(x, y)
                    total += abs(p.0 - q.0) + abs(p.1 - q.1) + abs(p.2 - q.2)
                }
            }
            return total
        }
        let near = distance(screen, given), far = distance(screen, other)
        #expect(near * 4 < far, "Reduce Motion \(setting): \(near) from the map given it, \(far) from the map given the other")
    }

    @Test("inside a wall the frosted form is drawn in the open image's rectangle, however the camera has moved it, and under Reduce Motion both stay centred")
    func frostedFollowsImage() throws {
        let viewport = CGSize(width: 1440, height: 900)
        let wallpaper = try Self.bandedWallpaper()
        let fill = WallpaperLayers.fill(wallpaper.image, in: viewport)
        // One wall over the top of the screen; open ground below it.
        let wall = CGRect(x: -100, y: -100, width: viewport.width + 200, height: 500)
        let unit = try WorldModel.fixtureMetrics().unit
        for (parallax, depth, reduceMotion) in [(CGVector(dx: 1, dy: 0.5), CGFloat(1), false), (CGVector(dx: -1, dy: -1), 0.4, false), (CGVector(dx: 1, dy: -1), 1, true)] {
            let layers = WallpaperLayers(
                wallpapers: [wallpaper], viewport: viewport, walls: [wall], scale: 0.1, unit: unit, parallax: parallax, depth: depth,
                reduceMotion: reduceMotion
            )
            let drawn = try Self.render(layers, size: viewport)
            let rect = WallpaperParallax.rect(fill: fill, viewport: viewport, parallax: parallax, depth: depth, reduceMotion: reduceMotion)
            // The frosted form has a quarter of the pixels, each drawn about
            // 10 points wide here: its band's end is found to within a
            // quarter of one.
            let frostedPixel = rect.width / CGFloat(wallpaper.frosted.width)
            for (share, channel): (CGFloat, Int) in [(0.25, 0), (0.75, 1)] {
                let expected = rect.minX + rect.width * share
                let open = try #require(Self.bandEdge(drawn, near: expected, channel: channel, rows: [550, 650, 750, 850]))
                let frosted = try #require(Self.bandEdge(drawn, near: expected, channel: channel, rows: [50, 150, 250, 350]))
                #expect(abs(open - expected) < 1, "at \(parallax) × \(depth), Reduce Motion \(reduceMotion): open band ends at \(open), not \(expected)")
                #expect(abs(frosted - open) < frostedPixel / 4, "at \(parallax) × \(depth), Reduce Motion \(reduceMotion): frosted band ends at \(frosted), the open one at \(open)")
            }
        }
    }

    // MARK: - The casing, as drawn

    /// `content` drawn over white at twice its size, as Display P3 pixels,
    /// by Core Graphics (`ImageRenderer.render(rasterizationScale:renderer:)`)
    /// rather than by the renderer `render` draws with. The latter keeps
    /// what it has drawn from one image to the next in the process, and the
    /// first time it draws a shape its smoothed edge can come out a level
    /// off in a channel from every later time: two drawings that should be
    /// the same pixel for pixel then are or are not, by whether another
    /// suite drew the same shape first. Drawn this way they are the same
    /// whatever was drawn before.
    static func renderByCoreGraphics(_ content: some View, size: CGSize) throws -> (pixels: Pixels, width: Int, height: Int) {
        let renderer = ImageRenderer(content: content.frame(width: size.width, height: size.height).background(Color.white))
        renderer.proposedSize = ProposedViewSize(size)
        let space = try #require(CGColorSpace(name: CGColorSpace.displayP3))
        let extent = CGRect(x: 0, y: 0, width: (size.width * 2).rounded(.up), height: (size.height * 2).rounded(.up))
        let converter = CIContext(options: [.useSoftwareRenderer: true])
        #if os(macOS)
        // A white bitmap in the format `Pixels` reads, drawn into at twice
        // the size; its context runs up from the foot, as the renderer's
        // drawing expects.
        let white = try #require(converter.createCGImage(CIImage(color: .white).cropped(to: extent), from: extent, format: .RGBA8, colorSpace: space))
        let bitmap = NSBitmapImageRep(cgImage: white)
        let context = try #require(NSGraphicsContext(bitmapImageRep: bitmap)).cgContext
        context.scaleBy(x: 2, y: 2)
        renderer.render { _, draw in draw(context) }
        let image = try #require(bitmap.cgImage)
        #else
        let format = UIGraphicsImageRendererFormat()
        format.scale = 2
        format.preferredRange = .standard
        let drawn = UIGraphicsImageRenderer(size: size, format: format).image { canvas in
            // UIKit's context runs down from the top: turned to run up from
            // the foot, as the renderer's drawing expects.
            canvas.cgContext.translateBy(x: 0, y: size.height)
            canvas.cgContext.scaleBy(x: 1, y: -1)
            renderer.render { _, draw in draw(canvas.cgContext) }
        }
        let raw = try #require(drawn.cgImage)
        let image = try #require(converter.createCGImage(CIImage(cgImage: raw), from: extent, format: .RGBA8, colorSpace: space))
        #endif
        return (try #require(Pixels(image)), image.width, image.height)
    }

    /// `content` drawn over white at twice its size, as Display P3 pixels.
    static func render(_ content: some View, size: CGSize) throws -> (pixels: Pixels, width: Int, height: Int) {
        let renderer = ImageRenderer(content: content.frame(width: size.width, height: size.height).background(Color.white))
        renderer.proposedSize = ProposedViewSize(size)
        renderer.scale = 2
        let raw = try #require(renderer.cgImage)
        let space = try #require(CGColorSpace(name: CGColorSpace.displayP3))
        let extent = CGRect(x: 0, y: 0, width: raw.width, height: raw.height)
        let image = try #require(CIContext().createCGImage(CIImage(cgImage: raw), from: extent, format: .RGBA8, colorSpace: space))
        return (try #require(Pixels(image)), image.width, image.height)
    }

    /// Beside isolated stretches of the fixture's solid observed lines,
    /// drawn over white: the brightest channel 0.8 points past the line's
    /// edge, inside its casing, where the line's middle is its colour, as
    /// drawn over white (faded to 0.16 where `dimmed`), and 4 points past
    /// the edge is the open white.
    static func besideLines(_ model: WorldModel, dimmed: Bool, viewport: CGSize) throws -> [Double] {
        var near: [Double] = []
        let observed = Palette.standard.observed
        let colour = try render(Rectangle().fill(dimmed ? observed.opacity(0.16) : observed), size: CGSize(width: 4, height: 4)).pixels.rgb(4, 4)
        let isColour = { (c: (Double, Double, Double)) in
            max(abs(c.0 - colour.0), abs(c.1 - colour.1), abs(c.2 - colour.2)) <= 3.0 / 255
        }
        for tier in [ConnectionLayer.Tier.under, .over] {
            let drawn = try render(ConnectionLayer(model: model, camera: model.camera, viewport: viewport, tier: tier), size: viewport)
            let at = { (p: CGPoint) -> (Double, Double, Double)? in
                let x = Int(p.x * 2), y = Int(p.y * 2)
                guard x >= 0, y >= 0, x < drawn.width, y < drawn.height else { return nil }
                return drawn.pixels.rgb(x, y)
            }
            for connection in model.world.connections where connection.evidence == .observed && connection.kind == .egress && !connection.isStale {
                let lifted = !dimmed && connection.crossesWall
                guard (tier == .over) == lifted, let route = model.routes[connection.id] else { continue }
                for segment in route.segments {
                    for t in stride(from: 0.15, through: 0.85, by: 0.05) {
                        let a = model.camera.screen(segment.point(at: t - 0.01), in: viewport)
                        let b = model.camera.screen(segment.point(at: t + 0.01), in: viewport)
                        let p = model.camera.screen(segment.point(at: t), in: viewport)
                        let length = max(hypot(b.x - a.x, b.y - a.y), 1e-6)
                        let n = CGPoint(x: -(b.y - a.y) / length, y: (b.x - a.x) / length)
                        // The egress line is 2 points wide.
                        let half = 1.0
                        guard let middle = at(p),
                              let inside = at(CGPoint(x: p.x + n.x * (half + 0.8), y: p.y + n.y * (half + 0.8))),
                              let outside = at(CGPoint(x: p.x + n.x * (half + 4), y: p.y + n.y * (half + 4))) else { continue }
                        guard min(outside.0, outside.1, outside.2) > 0.97, isColour(middle) else { continue }
                        near.append(max(inside.0, inside.1, inside.2))
                    }
                }
            }
        }
        return near
    }

    @Test("every line is drawn over its casing, and a dimmed line's casing fades with it")
    func linesCased() throws {
        let viewport = CGSize(width: 1200, height: 800)
        let model = WorldModel(world: try Fixtures.world())
        model.viewportChanged(to: viewport)
        let full = try Self.besideLines(model, dimmed: false, viewport: viewport)
        #expect(full.count >= 5)
        // The ground, #0D1519: well under 0.2 in every channel.
        #expect(full.filter { $0 < 0.2 }.count * 10 >= full.count * 9, "beside a line: \(full.sorted().suffix(10))")

        // An app no egress line touches, focused: every egress line dimmed.
        let touched = Set(model.world.connections.flatMap { [$0.from, $0.to] }.compactMap { end -> String? in
            if case .app(let id) = end { id } else { nil }
        })
        let apps = model.world.instances.flatMap { $0.groups.flatMap { $0.apps.map(\.id) } }
        model.focus = apps.first { !touched.contains($0) } ?? apps.first
        let faded = try Self.besideLines(model, dimmed: true, viewport: viewport)
        #expect(faded.count >= 5)
        // 0.16 of the ground over white: bright, never the ground itself.
        #expect(faded.allSatisfy { $0 > 0.5 }, "beside a dimmed line: \(faded.sorted().prefix(10))")
    }

    @Test("an arrowhead's casing lies under the line it ends, and the line's cap never shows past the tip")
    func arrowCased() throws {
        let palette = Palette.standard
        let style = EdgeStyle(Connection(id: "c", from: .app("a"), to: .app("b"), kind: .egress, evidence: .observed, label: ""), palette: palette)
        var path = Path()
        path.move(to: CGPoint(x: 10, y: 20))
        path.addLine(to: CGPoint(x: 100, y: 20))
        let end = ConnectionLayer.LineEnd(kind: .arrow, tip: CGPoint(x: 100, y: 20), from: CGPoint(x: 90, y: 20))
        let drawn = try Self.render(Canvas { context, _ in
            ConnectionLayer.drawCased(path, end: end, style: style, width: style.width, casing: palette.casing, in: context)
        }, size: CGSize(width: 120, height: 40))
        // Along the line's middle, from the shaft into the head: the line's
        // colour all the way, never a band of casing at the head's base.
        var cut: [Double] = []
        for x in stride(from: 20.0, through: 98.5, by: 0.5) {
            let rgb = drawn.pixels.rgb(Int(x * 2), 40)
            if max(rgb.0, rgb.1, rgb.2) < 0.5 { cut.append(x) }
        }
        #expect(cut.isEmpty, "the line is cut at \(cut)")
        // Just past the tip: the head's casing, not the line's round cap.
        for px in [200, 201] {
            let rgb = drawn.pixels.rgb(px, 40)
            #expect(max(rgb.0, rgb.1, rgb.2) < 0.35, "past the tip at \(px): \(rgb)")
        }
    }

    @Test("a gate's band lies over the lines that cross its wall, its outline unbroken where they cross, and under their ends")
    func bandsOverLines() throws {
        var world = try Fixtures.world()
        // A line refused at an OUT wall and one at an IN wall, each cross
        // on its band: wiki's, alone in borealis's strip, and This Mac's
        // tunnel into atlas. (notes's crosses atlas's OUT wall in the bundle
        // between atlas's rows, a point from its neighbours at this scale.)
        for id in ["b1", "e10"] {
            let i = try #require(world.connections.firstIndex { $0.id == id })
            world.connections[i].evidence = .denied
        }
        // The whole world on a screen small enough that the lines' labels,
        // drawn over everything, are not drawn: at or below 0.1 times the
        // map's unit (`ConnectionLayer`). On 700 × 1100, its panels the
        // window's size, the unit 700 / 740, the world is framed at 0.103,
        // 0.0975 times the unit; the lines stand apart there as on the
        // reference size's 800 × 1200 at 0.1.
        let viewport = CGSize(width: 700, height: 1100)
        let model = WorldModel(world: world)
        model.layoutChanged(compact: false)
        model.viewportChanged(to: viewport)
        let camera = model.camera
        try #require(camera.scale * model.metrics.unit <= 0.1, "scale \(camera.scale)")
        let drawn = try Self.render(WorldViewport(model: model, wallpapers: []), size: viewport)
        let palette = Palette.standard
        let colour = { (c: Color) in try Self.render(Rectangle().fill(c), size: CGSize(width: 4, height: 4)).pixels.rgb(4, 4) }
        let observed = try colour(palette.observed), denied = try colour(palette.denied)
        let near = { (a: (Double, Double, Double), b: (Double, Double, Double)) in
            max(abs(a.0 - b.0), abs(a.1 - b.1), abs(a.2 - b.2)) <= 3.0 / 255
        }
        // The pixel wholly inside the band's 1.5-point outline at its left
        // or right edge, at a height in points.
        let outline = { (x: CGFloat, y: CGFloat) in drawn.pixels.rgb(Int((2 * x - 0.5).rounded(.down)), Int((2 * y).rounded(.down))) }
        // Where the lines end, on screen, as the map draws them
        // (`ConnectionLayer.drawn`). An end drawn over a band, as an
        // arrowhead into an app beside the wall is at this scale, hides it.
        var tips: [String: CGPoint] = [:]
        for connection in world.connections {
            guard let route = model.routes[connection.id] else { continue }
            tips[connection.id] = ConnectionLayer.drawn(
                route,
                plan: model.geometry.plans[connection.id],
                territory: model.index.instanceID(of: connection).flatMap { model.geometry.territories[$0] },
                width: EdgeStyle(connection, palette: Palette.standard).width,
                camera: camera,
                viewport: viewport,
                inset: model.metrics.territoryInset.side,
                unit: model.metrics.unit
            ).end?.tip
        }

        var checked: Set<String> = [], ends = 0
        for connection in world.connections {
            guard let plan = model.geometry.plans[connection.id], let id = model.index.instanceID(of: connection),
                  let territory = model.geometry.territories[id] else { continue }
            let gate = plan.isEgress ? territory.outGate : territory.inGate
            let band = TerritoryLayer.band(gate, camera: camera, viewport: viewport, unit: model.metrics.unit)
            let p = camera.screen(plan.crossing, in: viewport)
            guard band.insetBy(dx: -4, dy: -4).intersects(CGRect(origin: .zero, size: viewport)) else { continue }
            if connection.evidence == .denied {
                // The cross over the band, whole at its middle.
                #expect(near(drawn.pixels.rgb(Int((2 * p.x).rounded(.down)), Int((2 * p.y).rounded(.down))), denied), "\(connection.id)'s cross")
                ends += 1
                continue
            }
            // The line's casing, 2.5 points either side of a 2-point line,
            // would cut the outline where it crosses, 1.75 points off its
            // middle. Only where no other line crosses this wall within 6
            // points, and no other line's end lies within 20.
            let others = world.connections.compactMap { other -> CGFloat? in
                guard other.id != connection.id, let q = model.geometry.plans[other.id], q.crossing.x == plan.crossing.x else { return nil }
                return camera.screen(q.crossing, in: viewport).y
            }
            let otherTips = tips.filter { $0.key != connection.id }.values
            guard others.allSatisfy({ abs($0 - p.y) > 6 }), otherTips.allSatisfy({ hypot($0.x - p.x, $0.y - p.y) > 20 }) else { continue }
            // A line into an instance ends just past its wall, its own head
            // over the band's inner outline: only the outer one is checked.
            let arrival = !plan.isEgress && model.routes[connection.id]?.end == .arrow
            for x in arrival ? [band.minX] : [band.minX, band.maxX] {
                for dy in [-1.75, 1.75] as [CGFloat] {
                    #expect(near(outline(x, p.y + dy), observed), "\(connection.id): the band's outline at \(x), \(p.y + dy) is \(outline(x, p.y + dy))")
                }
            }
            checked.insert(connection.id)
        }
        // Every line that crosses a wall: the three refused ones by their
        // crosses, wiki's, This Mac's tunnel and forge's to the tracker,
        // and the rest by the outline, but notes's, photos's two and api's,
        // which cross atlas's OUT wall as one bundle between its rows, a
        // point apart at this scale.
        let crossing = Set(world.connections.filter { model.geometry.plans[$0.id] != nil }.map(\.id))
        let refused = Set(world.connections.filter { $0.evidence == .denied && model.geometry.plans[$0.id] != nil }.map(\.id))
        #expect(refused == ["b1", "e10", "e5"] && ends == 3, "\(ends) crosses checked")
        #expect(checked == crossing.subtracting(refused).subtracting(["e1", "e2", "e3", "e8"]), "\(checked.sorted()) checked")
    }

    @Test("the walls and the groups' frames are drawn the same from two equal geometries whose dictionaries keep the groups in other orders, at scales where two rows' frames come within a stroke of each other")
    func framesInOneOrder() throws {
        let world = try Fixtures.world()
        let index = WorldIndex(world)
        let arrangement = Arrangement.standard(for: world)
        func built() -> WorldGeometry {
            WorldGeometry(world: world, index: index, arrangement: arrangement, metrics: .reference)
        }
        // Whether shop's frame, which stands 0.06u under home's, comes before
        // home's in a geometry's dictionary of frames.
        func shopFirst(_ geometry: WorldGeometry) -> Bool {
            let keys = Array(geometry.groups.keys)
            return (keys.firstIndex(of: "atlas/shop") ?? 0) < (keys.firstIndex(of: "atlas/home") ?? 0)
        }
        // A dictionary's order is seeded by its storage, so of a few equal
        // geometries, all kept alive, some keep the frames in the other
        // order; with SWIFT_DETERMINISTIC_HASHING set none does, and this
        // checks only that the drawings agree.
        let one = built()
        var kept = [one]
        while kept.count < 200, shopFirst(kept[kept.count - 1]) == shopFirst(one) { kept.append(built()) }
        let other = kept[kept.count - 1]
        #expect(other.groups == one.groups && other.territories == one.territories)
        if ProcessInfo.processInfo.environment["SWIFT_DETERMINISTIC_HASHING"] == nil {
            #expect(shopFirst(other) != shopFirst(one), "none of \(kept.count) geometries kept the frames in the other order")
        }
        // At the reference size the frames of home and shop stand 44.4 units
        // apart: 0.78 points at 0.0175 and 1.33 at 0.03, under the 1.5 points
        // of their two strokes' outer halves together.
        let viewport = CGSize(width: 667, height: 460)
        for scale in [CGFloat(0.0175), 0.025, 0.03] {
            let camera = Camera(center: CGPoint(x: one.bounds.midX, y: one.bounds.midY), scale: scale)
            let first = try Self.render(TerritoryLayer(geometry: one, index: index, camera: camera, viewport: viewport), size: viewport)
            let second = try Self.render(TerritoryLayer(geometry: other, index: index, camera: camera, viewport: viewport), size: viewport)
            var differing = 0
            for y in 0..<first.height {
                for x in 0..<first.width where NameKnockoutTests.differs(first.pixels.rgb(x, y), second.pixels.rgb(x, y)) {
                    differing += 1
                }
            }
            #expect(differing == 0, "\(differing) pixels differ at \(scale)")
        }
    }

    @Test("a palette interpolates through its numbers, and lands on the next one")
    func paletteInterpolates() {
        let from = Palette.standard
        let to = Palette(PaletteSeed(shadowHue: 30, shadowChroma: 0.03, lightHue: 200, lightChroma: 0.1))
        let a = PaletteVector(from.environment), b = PaletteVector(to.environment)
        #expect(Palette((a + (b - a)).colors) == to)
        var half = b - a
        half.scale(by: 0.5)
        let middle = Palette((a + half).colors).environment.ground
        #expect(abs(middle.red - (from.environment.ground.red + to.environment.ground.red) / 2) < 1e-9)
        #expect(PaletteVector.zero + a == a)
        #expect(Palette(PaletteVector.zero.colors).environment.ground == SRGBColor(red: 0, green: 0, blue: 0))
    }

    @Test("the derivation's output, for any clusters, lies in its space")
    func derivationSpace() {
        var generator = SplitMix64(seed: 0x5EED)
        var outside: [String] = []
        for round in 0..<400 {
            let n = Int.random(in: 1...6, using: &generator)
            let clusters = (0..<n).map { _ in
                WallpaperCluster(
                    share: Double.random(in: 0.01...1, using: &generator),
                    lab: OKLab(
                        l: Double.random(in: 0...1, using: &generator),
                        a: Double.random(in: -0.4...0.4, using: &generator),
                        b: Double.random(in: -0.4...0.4, using: &generator)
                    )
                )
            }.sorted { $0.lightness < $1.lightness }
            guard let roles = WallpaperRoles.choose(from: clusters) else {
                outside.append("round \(round): no roles")
                continue
            }
            let seed = PaletteSeed(roles)
            if !PaletteSeed.shadowChromaRange.contains(seed.shadowChroma) || !PaletteSeed.lightChromaRange.contains(seed.lightChroma) {
                outside.append("round \(round): seed \(seed)")
            }
            let palette = Palette(seed)
            for token in EnvironmentToken.allCases {
                // Rounded to 8 bits, a colour moves a little in OKLCh.
                let lch = palette.environment[token].oklch
                if abs(lch.l - token.lightness) > 0.01 || lch.c > token.chromaRule.ceiling + 0.012 || lch.c > 0.112 {
                    outside.append("round \(round): \(token) at L \(lch.l), C \(lch.c)")
                }
            }
        }
        #expect(outside.isEmpty, "\(outside.prefix(10))")
    }

    // MARK: - Readability over any wallpaper under the cap, for any palette

    /// The brightest each surface can be, for one shadow side of the
    /// derivation: the surfaces depend on nothing else.
    nonisolated struct Surfaces: Sendable {
        var casing = 0.0, chip = 0.0, stripChip = 0.0, group = 0.0, panel = 0.0, panelBar = 0.0
    }

    /// One shadow side's surfaces, as SwiftUI resolves them.
    nonisolated struct ShadowPaints: Sendable {
        let territory, group, chip, panel, panelBar, casing: Paint
        /// What the app strip's chips may float over besides the wallpaper:
        /// an app's light page and its ink, and a panel.
        let pages: [Paint]

        init(_ palette: Palette) {
            territory = Paint(palette.territorySurface)
            group = Paint(palette.groupSurface)
            chip = Paint(palette.chip)
            panel = Paint(palette.panel)
            panelBar = Paint(palette.panelBar)
            casing = Paint(palette.casing)
            pages = [palette.page, palette.pageInk, palette.pageInkStrong, palette.panel].map { Paint($0) }
        }
    }

    /// One shadow side's surfaces, over every colour in `wallpapers`, blended
    /// each way a renderer might blend them.
    nonisolated static func surfaces(_ paints: ShadowPaints, over wallpapers: [Light.Under]) -> Surfaces {
        var surfaces = Surfaces()
        for wallpaper in wallpapers {
            for blend in Light.Blend.allCases {
                surfaces.chip = max(surfaces.chip, Light.luminance(paints.chip.over(wallpaper, in: blend)))
                let inside = paints.territory.over(wallpaper, in: blend)
                surfaces.group = max(surfaces.group, Light.luminance(paints.group.over(inside, in: blend)))
            }
        }
        // The app strip floats over whatever the map shows, a panel's light
        // page included, so its chips are taken over that too.
        surfaces.stripChip = surfaces.chip
        for page in paints.pages {
            for blend in Light.Blend.allCases {
                surfaces.stripChip = max(surfaces.stripChip, Light.luminance(paints.chip.over(page.rgb, in: blend)))
            }
        }
        surfaces.panel = Light.luminance(paints.panel.rgb)
        surfaces.panelBar = Light.luminance(paints.panelBar.rgb)
        surfaces.casing = Light.luminance(paints.casing.rgb)
        return surfaces
    }

    /// What is held on each surface, by name, for one palette: the
    /// foregrounds come from the light side and the meaning colours alone.
    static func foregrounds(_ palette: Palette) -> [(surface: String, ratio: Double, at: KeyPath<Surfaces, Double>, colors: [(String, Color)])] {
        // Every line, by kind, evidence and, for a keeper's, the health of
        // the device it starts at.
        var lines: [(String, Color)] = []
        for kind in Connection.Kind.allCases {
            for evidence in Connection.Evidence.allCases {
                for health in Device.Health.allCases {
                    let connection = Connection(id: "c", from: .device("d"), to: .app("a"), kind: kind, evidence: evidence, label: "")
                    lines.append(("\(kind) \(evidence) line, \(health) device", EdgeStyle(connection, health: health, palette: palette).color))
                }
            }
        }
        let levels = Spending.Level.allCases.map { ("spending, \($0.rawValue)", palette.level($0)) }
        // On a chip: every line's label, in its line's colour; the gates' in
        // the observed colour; a stack's count; an instance's name, its
        // spending in its level's colour, and when it was read or what failed.
        let labels = lines + [
            ("text", palette.text), ("secondary text", palette.secondaryText),
            ("running", palette.running), ("warning", palette.warning), ("critical", palette.critical),
        ] + levels
        // A group's header: its name, its source, "illustrative", and what
        // could not be read of it, on its header and where its panels would be.
        let groupText: [(String, Color)] = [
            ("text", palette.text), ("secondary text", palette.secondaryText), ("illustrative", palette.illustrative),
            ("not read", palette.warning),
        ]
        // A device's border by its health, an alert's colour on it, and an
        // app's state on its card: the dot, the pill and the marker.
        let devices = Device.Health.allCases.flatMap { health in
            DeviceRole.allCases.map { role in
                ("\(role.rawValue) device, \(health.rawValue)", palette.device(Device(id: "d", name: "d", role: role, note: "", health: health)))
            }
        }
        let cardBorders: [(String, Color)] = [
            ("used", palette.observed), ("refused", palette.denied), ("planned", palette.planned),
            ("declared", palette.declared), ("unconnected", palette.tertiaryText),
            ("operator device", palette.focus), ("keeper device", palette.keeper), ("unhealthy device", palette.warning),
            ("warning alert", palette.severity(.warning)), ("critical alert", palette.severity(.critical)),
        ] + devices + AppState.allCases.map { ("app \($0.label)", palette.state($0)) }
        // Text on a panel: the sheet's title row where it lies on its own
        // ground, its phrase in its severity's colour; what the instance
        // chip's disclosure opens, what the read could not say in the
        // warning colour; and an app's cost and pill on its glance card,
        // "would be live" in focus blue.
        let panelText: [(String, Color)] = [
            ("text", palette.text), ("secondary text", palette.secondaryText), ("problem", palette.warning),
            ("would be live", palette.focus), ("critical", palette.critical), ("observed", palette.observed), ("declared", palette.declared),
            ("refused", palette.denied), ("storage", palette.storage), ("money", palette.money),
        ] + levels
        // An app panel's title bar: its name, its group and its cost.
        let titleBar: [(String, Color)] = [
            ("text", palette.text), ("secondary text", palette.secondaryText), ("money", palette.money),
        ]
        // A FarCast card, on its panel bar: its name, notes and headline;
        // its role, its title bar's state, its where line, its figures'
        // labels and its state and version line in the secondary colour
        // (the tertiary one falls to 4.25:1 here); its problems, alerts and
        // figures in their tones, its links, its spending level and its
        // pill's words in its problem's tone; and a glance's line in its
        // worst problem's colour, the stopped one too.
        let cardText: [(String, Color)] = [
            ("text", palette.text), ("secondary text", palette.secondaryText),
            ("warning", palette.warning), ("critical", palette.critical), ("observed", palette.observed),
            ("declared", palette.declared), ("refused", palette.denied), ("storage", palette.storage), ("a link", palette.focus),
            ("stopped and not deployed", palette.state(.stopped)), ("starting", palette.state(.starting)),
            ("state not read", palette.state(.unknown)),
        ] + levels
        return [
            ("its casing", 3.0, \Surfaces.casing, lines),
            ("a chip", 4.5, \Surfaces.chip, labels),
            ("a chip in the app strip", 4.5, \Surfaces.stripChip, [("repo name", palette.text)]),
            ("a group's surface", 4.5, \Surfaces.group, groupText),
            ("a card", 3.0, \Surfaces.panel, cardBorders),
            ("a panel", 4.5, \Surfaces.panel, panelText),
            ("a panel's title bar", 4.5, \Surfaces.panelBar, titleBar),
            ("a FarCast card", 4.5, \Surfaces.panelBar, cardText),
            ("a chip's glyphs", 3.0, \Surfaces.chip, [
                ("the FarCast button's chevron", palette.tertiaryText), ("its glyph", palette.secondaryText),
            ]),
        ]
    }

    @Test("every palette keeps the listed text and lines readable on every surface over any wallpaper under the cap")
    func readable() async {
        let wallpapers = Light.colorsUnderCap(WallpaperCap.luminance).map(Light.Under.init)
        #expect(wallpapers.count > 2_000)
        // Every hue, a degree apart, at the chromas decided, on each side.
        let hues = (0..<360).map(Double.init)

        // The shadow side sets every surface and the light side every
        // foreground, each alone: so the lowest contrast any palette gives
        // a foreground on a surface is its darkest over the light side
        // against the surface's brightest over the shadow side, and the two
        // sides are walked one after the other, not every pairing.
        //
        // The shadow side: each distinct one once (with no chroma, every hue
        // is the same grey), worked out in parallel.
        var shadows: [(seed: String, paints: ShadowPaints)] = []
        var seen = Set<EnvironmentColors>()
        for hue in hues {
            for chroma in [0, 0.015, 0.03] {
                let palette = Palette(PaletteSeed(shadowHue: hue, shadowChroma: chroma, lightHue: 0, lightChroma: 0))
                if seen.insert(palette.environment).inserted {
                    shadows.append(("shadow h \(hue) C \(chroma)", ShadowPaints(palette)))
                }
            }
        }
        let chunk = max(shadows.count / (ProcessInfo.processInfo.activeProcessorCount * 2), 1)
        let measured = await withTaskGroup(of: [(String, Surfaces)].self) { group in
            for start in stride(from: 0, to: shadows.count, by: chunk) {
                let slice = Array(shadows[start..<min(start + chunk, shadows.count)])
                group.addTask {
                    slice.map { ($0.seed, Self.surfaces($0.paints, over: wallpapers)) }
                }
            }
            var all: [(String, Surfaces)] = []
            for await part in group { all += part }
            return all
        }
        #expect(measured.count == shadows.count)
        let fields: [KeyPath<Surfaces, Double>] = [\.casing, \.chip, \.stripChip, \.group, \.panel, \.panelBar]
        var brightest: [KeyPath<Surfaces, Double>: (luminance: Double, seed: String)] = [:]
        for (seed, surfaces) in measured {
            for field in fields where surfaces[keyPath: field] > brightest[field]?.luminance ?? -1 {
                brightest[field] = (surfaces[keyPath: field], seed)
            }
        }

        // The light side: each foreground at its darkest.
        var darkest: [String: (luminance: Double, seed: String)] = [:]
        var rules: [String: (ratio: Double, at: KeyPath<Surfaces, Double>)] = [:]
        var luminances: [Color: Double] = [:]
        for hue in hues {
            for chroma in [0, 0.05, 0.10] {
                let palette = Palette(PaletteSeed(shadowHue: 0, shadowChroma: 0, lightHue: hue, lightChroma: chroma))
                for (surface, ratio, at, colors) in Self.foregrounds(palette) {
                    for (name, color) in colors {
                        let y = luminances[color] ?? Light.luminance(Paint(color).rgb)
                        luminances[color] = y
                        let key = "\(name) on \(surface)"
                        rules[key] = (ratio, at)
                        if y < darkest[key]?.luminance ?? .infinity {
                            darkest[key] = (y, "light h \(hue) C \(chroma)")
                        }
                    }
                }
            }
        }
        #expect(rules.count > 60)
        var failing: [String] = []
        for (key, rule) in rules.sorted(by: { $0.key < $1.key }) {
            guard let foreground = darkest[key], let surface = brightest[rule.at] else {
                failing.append("\(key): not measured")
                continue
            }
            let contrast = (foreground.luminance + 0.05) / (surface.luminance + 0.05)
            if contrast < rule.ratio {
                failing.append("\(key): \(contrast) against \(rule.ratio) (\(surface.seed), \(foreground.seed))")
            }
        }
        #expect(failing.isEmpty, "\(failing.joined(separator: "\n"))")
    }
}

// MARK: - Colour arithmetic

/// Relative luminance and blending, by the book, from FarSightCore's one
/// copy of the colour maths (`ColorMath`): sRGB and Display P3 share a
/// transfer curve and a white point and differ in primaries.
nonisolated enum Light {
    /// Where a surface's colour is mixed with the wallpaper under it.
    enum Blend: CaseIterable, Sendable {
        /// Gamma-encoded Display P3, as a P3 display composites.
        case p3
        /// Gamma-encoded extended sRGB, as wide-colour UIKit composites.
        case sRGB
        /// Linear light: the most generous to a bright wallpaper.
        case linear
    }

    static func linear(_ v: Double) -> Double { ColorMath.linear(v) }

    static func gamma(_ v: Double) -> Double { ColorMath.gamma(v) }

    static func luminanceP3(_ r: Double, _ g: Double, _ b: Double) -> Double { ColorMath.luminanceP3(r, g, b) }

    static func p3(fromLinearSRGB c: (Double, Double, Double)) -> (Double, Double, Double) { ColorMath.p3(fromLinearSRGB: c) }

    static func sRGB(fromLinearP3 c: (Double, Double, Double)) -> (Double, Double, Double) { ColorMath.sRGB(fromLinearP3: c) }

    /// Luminance of a colour held as linear Display P3, the form every
    /// colour here is kept in whatever blend produced it.
    static func luminance(_ c: (Double, Double, Double)) -> Double {
        luminanceP3(c.0, c.1, c.2)
    }

    /// Every gamma-encoded Display P3 colour on a 1/20 grid no brighter than
    /// `cap`, as linear Display P3.
    static func colorsUnderCap(_ cap: Double) -> [(Double, Double, Double)] {
        var colors: [(Double, Double, Double)] = []
        for r in 0...20 {
            for g in 0...20 {
                for b in 0...20 {
                    let c = (linear(Double(r) / 20), linear(Double(g) / 20), linear(Double(b) / 20))
                    if luminanceP3(c.0, c.1, c.2) <= cap { colors.append(c) }
                }
            }
        }
        return colors
    }

    /// A colour a surface is laid over, linear Display P3, with the encoded
    /// forms each blend mixes in, worked out once.
    struct Under: Sendable {
        let linear: (Double, Double, Double)
        /// Gamma-encoded Display P3.
        let p3: (Double, Double, Double)
        /// Gamma-encoded extended sRGB.
        let sRGB: (Double, Double, Double)

        init(_ linear: (Double, Double, Double)) {
            self.linear = linear
            p3 = (Light.gamma(linear.0), Light.gamma(linear.1), Light.gamma(linear.2))
            let s = Light.sRGB(fromLinearP3: linear)
            sRGB = (Light.gamma(s.0), Light.gamma(s.1), Light.gamma(s.2))
        }
    }
}

/// A palette's colour, resolved as SwiftUI draws it, as linear Display P3
/// with its opacity.
nonisolated struct Paint: Sendable {
    let rgb: (Double, Double, Double)
    let opacity: Double
    /// The same, as `Light.Under` holds a colour, for laying it over one.
    private let encoded: Light.Under

    init(_ color: Color) {
        let resolved = color.resolve(in: EnvironmentValues())
        rgb = Light.p3(fromLinearSRGB: (
            Light.linear(Double(resolved.red)),
            Light.linear(Double(resolved.green)),
            Light.linear(Double(resolved.blue))
        ))
        opacity = Double(resolved.opacity)
        encoded = Light.Under(rgb)
    }

    /// This paint laid over `under`, both linear Display P3, mixed in `blend`.
    func over(_ under: (Double, Double, Double), in blend: Light.Blend) -> (Double, Double, Double) {
        over(Light.Under(under), in: blend)
    }

    /// The same, over a colour whose encoded forms are worked out already.
    func over(_ under: Light.Under, in blend: Light.Blend) -> (Double, Double, Double) {
        let a = opacity
        switch blend {
        case .linear:
            let (top, bottom) = (rgb, under.linear)
            return (a * top.0 + (1 - a) * bottom.0, a * top.1 + (1 - a) * bottom.1, a * top.2 + (1 - a) * bottom.2)
        case .p3:
            let mix = { (top: Double, bottom: Double) in Light.linear(a * top + (1 - a) * bottom) }
            let (top, bottom) = (encoded.p3, under.p3)
            return (mix(top.0, bottom.0), mix(top.1, bottom.1), mix(top.2, bottom.2))
        case .sRGB:
            let mix = { (top: Double, bottom: Double) in Light.linear(a * top + (1 - a) * bottom) }
            let (top, bottom) = (encoded.sRGB, under.sRGB)
            return Light.p3(fromLinearSRGB: (mix(top.0, bottom.0), mix(top.1, bottom.1), mix(top.2, bottom.2)))
        }
    }
}

/// Black where the environment it is drawn in has Reduce Motion on, white
/// where it is off.
private struct ReduceMotionSwatch: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        reduceMotion ? Color.black : Color.white
    }
}

/// An 8-bit RGBA image's pixels, read without touching memory directly.
struct Pixels {
    let bytes: [UInt8]
    let bytesPerRow: Int

    init?(_ image: CGImage) {
        guard image.bitsPerPixel == 32, image.bitsPerComponent == 8,
              image.alphaInfo == .premultipliedLast || image.alphaInfo == .last || image.alphaInfo == .noneSkipLast,
              image.colorSpace?.name == CGColorSpace.displayP3,
              let data = image.dataProvider?.data else { return nil }
        bytes = [UInt8](data as Data)
        bytesPerRow = image.bytesPerRow
    }

    /// One channel's 8-bit level, 0 to 255.
    func level(_ x: Int, _ y: Int, _ channel: Int) -> Double {
        Double(bytes[y * bytesPerRow + x * 4 + channel])
    }

    /// Gamma-encoded Display P3, each channel in [0, 1].
    func rgb(_ x: Int, _ y: Int) -> (Double, Double, Double) {
        let i = y * bytesPerRow + x * 4
        return (Double(bytes[i]) / 255, Double(bytes[i + 1]) / 255, Double(bytes[i + 2]) / 255)
    }

    /// Linear Display P3.
    func linear(_ x: Int, _ y: Int) -> (Double, Double, Double) {
        let i = y * bytesPerRow + x * 4
        return (ColorMath.linearLevels[Int(bytes[i])], ColorMath.linearLevels[Int(bytes[i + 1])], ColorMath.linearLevels[Int(bytes[i + 2])])
    }
}
