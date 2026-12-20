import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures

/// FarCast's cameras at the reference size, a 1120 × 740 viewport, where an
/// app's panel and a card are as wide as the screen, with the Mac's HUD's
/// pieces recorded: a framed card (`WorldModel.cardView`), the sheet's
/// camera (`WorldModel.sheetView`), taps on cards and on the header's
/// FarCast button through the taps' guard, and the settle window in which a
/// report of the HUD's pieces frames a resting card again.
@Suite("FarCast's cameras at the reference size")
struct FarCastCameraTests {
    typealias Menu = FarCastMenuTests

    static let viewport = CGSize(width: 1120, height: 740)

    /// The Mac's HUD's pieces in a 1120 × 740 window: the instances' row
    /// and the alerts' row where the Mac lays them out at 1440 × 900
    /// (`HUDClearanceTests.topFoot`), the alerts' row centred; the legend
    /// and the minimap 160 points higher, as the window's foot is, the
    /// minimap 320 points further left, as its right edge is. So the top
    /// HUD's foot is the alerts' row's, 111, and the bottom HUD's top the
    /// legend's, 523.
    static let macRegions: [String: CGRect] = [
        "instances": CGRect(x: 86, y: 48, width: 368, height: 24),
        "alerts": CGRect(x: 238, y: 82, width: 644, height: 29),
        "legend": CGRect(x: 16, y: 523, width: 358, height: 201),
        "minimap": CGRect(x: 854, y: 544, width: 250, height: 180),
    ]

    /// Card pages 293 points tall, so atlas's four cards, each its page
    /// under its 32-point title bar, are 4 × 325 = 1300 units tall.
    static let tall: [String: CGFloat] = {
        var heights = Menu.heights
        for role in ["technocore", "datasphere", "fatline", "shrike"] { heights["atlas/farcast-system/\(role)"] = 293 }
        return heights
    }()

    /// A model at the reference size with the Mac's HUD's pieces, its
    /// cards' pages `heights` tall, its clock `clock`.
    static func model(heights: [String: CGFloat] = Menu.heights, clock: WorldModelTests.Clock = .init()) throws -> WorldModel {
        let model = try Menu.model(viewport, heights: heights)
        model.now = { clock.time }
        model.hudRegions = macRegions
        try #require(model.metrics == .reference && model.metrics.panel == viewport)
        try #require(model.topHUDFoot == 111 && model.bottomHUDTop == 523, "\(model.topHUDFoot), \(model.bottomHUDTop)")
        return model
    }

    @Test("framing atlas's TechnoCore card lands at one to one, the card drawn from x 0, as wide as the screen, 1120, lowered from its top 8 points under the top HUD's foot, 119, until its header row's top is 12 under that foot, 123")
    func cardFramed() throws {
        let model = try Self.model()
        model.toggleFarCast("atlas")
        model.frameCard(.kernel)
        let drawn = try FarCastDepthTests.drawnCard(model, .kernel, at: model.camera)
        #expect(model.camera.scale == 1)
        #expect(abs(drawn.minX) < 1e-6 && abs(drawn.width - 1120) < 1e-6, "\(drawn)")
        // Placed with its top at 119, the card has its header row's foot 52
        // points over it (the title band's 44 and the hang's 8), less the
        // sheet's depth, at most 48: at least 19 points down, on screen and
        // behind the HUD. So the camera is lowered, the row's top at 123,
        // the card under it.
        let row = try #require(model.farcastHeaderRow(at: model.camera))
        #expect(abs(row.lowerBound - (model.topHUDFoot + 12)) <= 0.5 && abs(row.lowerBound - 123) <= 0.5, "\(row)")
        #expect(drawn.minY > row.upperBound + 8 && drawn.minY > 119, "\(drawn)")
        #expect(model.restingLevel() == .card("atlas/farcast-system/technocore"))
    }

    @Test("opening atlas's sheet: with its cards 1300 units tall it fits the measured free area only under 0.4, so it is drawn at 0.4, its header row's top 32 points under the top HUD's foot; with short cards it fits above 0.4, and is drawn at the fit, never closer than 0.6, wholly inside the measured free area, its header row too")
    func sheetFramed() throws {
        // The measured free area: from 8 under the top HUD's foot to 8 over
        // the bottom HUD's top, 119 to 515; across, the insets' 24 points a
        // side, as they are more than the safe area's 0 and 8.
        let tall = try Self.model(heights: Self.tall)
        #expect(tall.hudFree == CGRect(x: 24, y: 119, width: 1072, height: 396))
        tall.toggleFarCast("atlas")
        // The sheet, 44 + 1300 + 3 × 20 + 20 = 1424 units tall, and its
        // header band, 251.6: 1675.6 units, which fits 396 − 48 points only
        // at 0.208.
        let sheet = try #require(tall.farcastSheet)
        #expect(abs(sheet.frame.height - 1424) < 1e-9)
        #expect(tall.camera.scale == MapLevels.full && tall.flight?.path.to == tall.camera)
        let (row, drawn) = try FarCastDepthTests.drawnSheet(tall, at: tall.camera)
        #expect(abs(row.minY - (tall.topHUDFoot + 32)) <= 0.5 && abs(row.minY - 143) <= 0.5, "\(row)")
        #expect(abs(drawn.midX - tall.hudFree.midX) <= 0.5 && drawn.maxY > tall.hudFree.maxY, "\(drawn)")

        // Short cards: pages of 60 points, cards of 92, and the sheet with
        // its band 251.6 + 44 + 368 + 80 = 743.6 units tall, which fits at
        // 348 / 743.6, about 0.468 (its width at 1024 / 1160, 0.883); bare
        // cards, their title bars alone, 503.6 units, which fit at 0.691,
        // held at 0.6.
        for (page, fit) in [(CGFloat(60), 348 / 743.6), (0, 0.6)] {
            var heights = Menu.heights
            for role in ["technocore", "datasphere", "fatline", "shrike"] { heights["atlas/farcast-system/\(role)"] = page }
            let model = try Self.model(heights: heights)
            model.toggleFarCast("atlas")
            let free = model.hudFree
            #expect(abs(model.camera.scale - fit) < 1e-9 && model.camera.scale <= CameraBounds.fitMaxScale, "\(page): \(model.camera.scale)")
            let (row, drawn) = try FarCastDepthTests.drawnSheet(model, at: model.camera)
            #expect(free.contains(drawn) && free.contains(row), "\(page): \(row), \(drawn) in \(free)")
            // Centred there.
            #expect(abs(drawn.midX - free.midX) <= 0.5 && abs((row.minY + drawn.maxY) / 2 - free.midY) <= 0.5, "\(page)")
        }
    }

    @Test("a tap on a card at the sheet's view, 0.4, frames it at one to one; one on another card 0.1 s later is held by the taps' guard; one 0.5 s later on the card framed does nothing and is not counted, so one on another card 0.1 s after that frames it")
    func tappingCards() throws {
        let clock = WorldModelTests.Clock()
        let model = try Self.model(heights: Self.tall, clock: clock)
        model.toggleFarCast("atlas")
        #expect(model.camera.scale == MapLevels.full)
        let technocore = "atlas/farcast-system/technocore", datasphere = "atlas/farcast-system/datasphere"

        model.tapCard(.kernel)
        let framed = model.camera
        let flight = try #require(model.flight)
        let drawn = try FarCastDepthTests.drawnCard(model, .kernel, at: framed)
        #expect(framed.scale == 1 && model.restingLevel() == .card(technocore) && model.farcastSurface?.target == .kernel)
        // Lowered, as in `cardFramed`: its header row's top 12 under the
        // foot, 123, the card under it.
        let row = try #require(model.farcastHeaderRow(at: framed))
        #expect(abs(drawn.minX) < 1e-6 && abs(drawn.width - 1120) < 1e-6 && abs(row.lowerBound - 123) <= 0.5 && drawn.minY > 119, "\(drawn), \(row)")
        let requests = model.farcastFocusRequests

        // 0.1 s later, as a double tap's second tap, on DataSphere's card:
        // held.
        clock.time += .milliseconds(100)
        model.tapCard(.storage)
        #expect(model.camera == framed && model.flight?.id == flight.id && model.farcastSurface?.target == .kernel)

        // 0.5 s after the first, on the card framed: nothing, its links
        // left to their own taps.
        clock.time += .milliseconds(400)
        model.tapCard(.kernel)
        #expect(model.camera == framed && model.flight?.id == flight.id && model.farcastFocusRequests == requests)

        // 0.1 s after that, on DataSphere's: the tap that did nothing was
        // not counted, so it acts, 0.6 s after the one that acted.
        clock.time += .milliseconds(100)
        model.tapCard(.storage)
        #expect(model.restingLevel() == .card(datasphere) && model.farcastSurface?.target == .storage && model.camera != framed)
    }

    @Test(
        "on the Mac, a click on a full card that is not framed frames it; on the card framed, a click on a link in its notes follows the link: the menu closes and the app it names is focused",
        .enabled(if: LegendFilterTests.onTheMac, "a window ordered in takes the clicks; an iOS test run has no window scene")
    )
    func clicksOnFullCards() throws {
        #if os(macOS)
        // At the sheet's view, its cards full: a click on TechnoCore's card,
        // clear of its text, frames it.
        let sheet = try Self.model()
        sheet.toggleFarCast("atlas")
        sheet.show(.farcast("atlas"))
        let layout = try FarCastDepthTests.layout(sheet, at: sheet.camera, viewport: Self.viewport)
        let kernel = try #require(layout.cards[.kernel])
        try #require(layout.levels[.kernel] == .full && sheet.farcastSurface?.target == nil)
        let open = HUDTargetTests.Clicks(WorldScreen(model: sheet, library: WallpaperLibrary(seed: 1, builtIn: nil)), size: Self.viewport)
        defer { open.close() }
        open.settle()
        try open.click(CGPoint(x: kernel.minX + 0.9 * kernel.width, y: kernel.midY))
        open.wait { sheet.farcastSurface?.target != nil }
        #expect(sheet.farcastSurface?.target == .kernel && sheet.restingLevel() == .card("atlas/farcast-system/technocore"))

        // DataSphere's card framed: its notes' links are drawn in the focus
        // colour (`FarCastCard.note`). Inside the card, clear of its ring
        // and under its title bar, the first line of that ink is a link's.
        let model = try Self.model()
        model.toggleFarCast("atlas")
        model.frameCard(.storage)
        model.show(.card("atlas/farcast-system/datasphere"))
        let card = try FarCastDepthTests.drawnCard(model, .storage, at: model.camera).insetBy(dx: 8, dy: 8)
        let drawn = try WallpaperTests.render(WorldScreen(model: model, library: WallpaperLibrary(seed: 1, builtIn: nil)), size: Self.viewport)
        let focus = try NameKnockoutTests.paint(Palette.standard.focus)
        var ink: [CGPoint] = []
        for y in Int((card.minY + 40) * 2)..<Int(min(card.maxY, Self.viewport.height) * 2) {
            for x in Int(card.minX * 2)..<Int(min(card.maxX, Self.viewport.width) * 2) where !NameKnockoutTests.differs(drawn.pixels.rgb(x, y), focus) {
                ink.append(CGPoint(x: (Double(x) + 0.5) / 2, y: (Double(y) + 0.5) / 2))
            }
        }
        let first = try #require(ink.first, "no link drawn on DataSphere's card")
        let line = ink.filter { abs($0.y - first.y) < 2 }.map(\.x).sorted()
        let link = CGPoint(x: line[line.count / 2], y: first.y + 1)
        let clicks = HUDTargetTests.Clicks(WorldScreen(model: model, library: WallpaperLibrary(seed: 1, builtIn: nil)), size: Self.viewport)
        defer { clicks.close() }
        clicks.settle()
        try #require(model.farcastSurface?.target == .storage && model.focus == nil)
        try clicks.click(link)
        clicks.wait { model.farcastSurface == nil }
        #expect(model.farcastSurface == nil && model.focus.map { model.index.apps[$0] != nil } == true, "\(link): \(String(describing: model.focus))")
        #endif
    }

    @Test("the header's FarCast button through the taps' guard: a second tap 0.1 s after the one that opened the menu leaves it open; one 0.6 s after closes it")
    func doubleTapButton() throws {
        let clock = WorldModelTests.Clock()
        let model = try Self.model(clock: clock)
        model.tapFarCastButton("atlas")
        #expect(model.farcastSurface?.instance == "atlas" && model.flight?.path.to == model.view(of: .farcast("atlas")))
        clock.time += .milliseconds(100)
        model.tapFarCastButton("atlas")
        #expect(model.farcastSurface?.instance == "atlas")
        clock.time += .milliseconds(500)
        model.tapFarCastButton("atlas")
        #expect(model.farcastSurface == nil)
    }

    #if os(macOS)
    /// The first button element labelled `label` under `element`, depth
    /// first, as an assistive client reads a window's tree.
    static func button(labelled label: String, under element: AnyObject, depth: Int = 0) -> AnyObject? {
        guard depth < 16 else { return nil }
        for child in HitTestTests.Tree.children(element) {
            if HitTestTests.Tree.label(child) == label, HitTestTests.Tree.role(child) == NSAccessibility.Role.button.rawValue { return child }
            if let found = button(labelled: label, under: child, depth: depth + 1) { return found }
        }
        return nil
    }
    #endif

    @Test(
        "the header's FarCast button on the map: a click opens the menu and a second 0.1 s later, held by the taps' guard, leaves it open; its VoiceOver default action, at once after, closes it and opens it again, as before the guard, held by nothing",
        .enabled(if: LegendFilterTests.onTheMac, "a window ordered in takes the clicks and has an accessibility tree; an iOS test run has no window scene")
    )
    func buttonGuardIsThePointers() throws {
        #if os(macOS)
        let clock = WorldModelTests.Clock()
        let model = try Self.model(clock: clock)
        model.show(.instance("atlas"))
        let spoken = try #require(model.glances["atlas"]).spoken
        // Where the map draws the button, from the frames it publishes.
        let (_, published) = try FarCastDepthTests.drawnMap(model)
        let frame = try #require(published.frames.first { $0.instance == "atlas" && $0.part == .button }, "the button is folded").rect
        let point = CGPoint(x: frame.midX, y: frame.midY)
        let clicks = HUDTargetTests.Clicks(WorldViewport(model: model, wallpapers: []), size: Self.viewport)
        defer { clicks.close() }
        clicks.settle()
        // A click opens it and flies to the sheet; the instance shown again,
        // the button stands where it stood.
        try clicks.click(point)
        clicks.wait { model.farcastSurface != nil }
        #expect(model.farcastSurface?.instance == "atlas")
        model.show(.instance("atlas"))
        clicks.settle()
        clock.time += .milliseconds(100)
        try clicks.click(point)
        clicks.settle(0.2)
        #expect(model.farcastSurface?.instance == "atlas", "a second click 0.1 s after the first closed the menu")
        // VoiceOver's default action, 0.1 s after the click that acted: it
        // closes the menu, then opens it. Read as an assistive client only
        // for the press, the window not run meanwhile.
        try HitTestTests.asAssistiveClient {
            let button = try #require(Self.button(labelled: spoken, under: clicks.root), "no button labelled '\(spoken)'")
            #expect(button.accessibilityPerformPress?() == true)
        }
        #expect(model.farcastSurface == nil, "VoiceOver's action was held by the taps' guard")
        model.show(.instance("atlas"))
        clicks.settle()
        try HitTestTests.asAssistiveClient {
            let button = try #require(Self.button(labelled: spoken, under: clicks.root), "no button labelled '\(spoken)'")
            #expect(button.accessibilityPerformPress?() == true)
        }
        #expect(model.farcastSurface?.instance == "atlas")
        #endif
    }

    @Test("a framed card moves for no report of the HUD's pieces outside the settle window, as when the fixture's alerts go; inside it, 0.5 s from a new HUD layout, a report frames the card again; during a flight to a card, a report sends the flight on to the card's new view, never cutting it short")
    func settleWindow() throws {
        let clock = WorldModelTests.Clock()
        let model = try Self.model(clock: clock)
        let alerts = try #require(Self.macRegions["alerts"])
        let token = UUID()
        let technocore = "atlas/farcast-system/technocore"
        model.toggleFarCast("atlas")
        model.frameCard(.kernel)
        let framed = model.camera
        // The card's header row's top: TechnoCore's camera is lowered until
        // it is 12 points under the top HUD's foot (`cardFramed`).
        let top = { (camera: Camera) throws -> CGFloat in try #require(model.farcastHeaderRow(at: camera)).lowerBound }
        #expect(abs(try top(framed) - 123) <= 0.5)

        // A second later, outside any window: the fixture's alerts go, from
        // the world and from the HUD. The top HUD's foot rises to the free
        // area's top, 84, and the card's view with it, but the card stays.
        // Placed 8 under that foot, the card has its header row's foot
        // 84 + 8 − 52 = 40 points down with the sheet's depth left out, on
        // screen: so its view is lowered, the row's top at 96.
        clock.time += .seconds(1)
        model.update(world: try HUDClearanceTests.withoutAlerts())
        model.report("alerts", token: token, frame: nil)
        #expect(model.hudRegions["alerts"] == nil && model.topHUDFoot == 84)
        #expect(model.camera == framed && model.restingLevel() == .card(technocore))
        #expect(try HUDClearanceTests.cardRule(model, .kernel, foot: 84).row == .lowered)
        #expect(abs(try top(try #require(model.fitted(.card(technocore)))) - 96) <= 0.5)

        // A new HUD layout frames the card again, under the foot as it is,
        // and opens the window: 0.2 s later the alerts' row comes back, and
        // the card goes back under it.
        model.layoutChanged(compact: false)
        #expect(abs(try top(model.camera) - 96) <= 0.5)
        clock.time += .milliseconds(200)
        model.report("alerts", token: token, frame: alerts)
        #expect(abs(try top(model.camera) - 123) <= 0.5 && model.restingLevel() == .card(technocore))

        // 0.6 s after the window opened, past it: the row going moves
        // nothing, and coming back nothing either.
        clock.time += .milliseconds(400)
        let kept = model.camera
        model.report("alerts", token: token, frame: nil)
        #expect(model.camera == kept)
        model.report("alerts", token: token, frame: alerts)
        #expect(model.camera == kept && model.topHUDFoot == 111)

        // During a flight to DataSphere's card: a new layout opens the
        // window and leaves the flight as it is, its view unmoved; 0.1 s
        // later the alerts' row reports 20 points lower, and the flight is
        // sent on, in its own style, to the card's view under it.
        model.frameCard(.storage)
        let first = try #require(model.flight)
        model.layoutChanged(compact: false)
        #expect(model.flight?.id == first.id)
        clock.time += .milliseconds(100)
        model.report("alerts", token: token, frame: alerts.offsetBy(dx: 0, dy: 20))
        let sent = try #require(model.flight)
        #expect(sent.id != first.id && sent.path.style == first.path.style && sent.path.to == model.camera && sent.path.to != first.path.to)
        let drawn = try FarCastDepthTests.drawnCard(model, .storage, at: sent.path.to)
        #expect(abs(drawn.minY - (131 + 8)) <= 0.5, "\(drawn)")
    }

    @Test("a new safe area frames a resting sheet again, its camera keeping 8 points in from the safe area's sides, and opens the settle window: a report of the legend, a piece at the foot, 0.2 s later frames it again over the legend's new top; 0.6 s after the safe area, nothing moves")
    func safeAreaReframes() throws {
        let clock = WorldModelTests.Clock()
        // Short cards: the sheet fits the measured free area at about 0.468
        // and is centred in it (`sheetFramed`).
        var heights = Menu.heights
        for role in ["technocore", "datasphere", "fatline", "shrike"] { heights["atlas/farcast-system/\(role)"] = 60 }
        let model = try Self.model(heights: heights, clock: clock)
        let legend = try #require(Self.macRegions["legend"])
        let token = UUID()
        let middle = { () throws -> CGPoint in
            let (row, drawn) = try FarCastDepthTests.drawnSheet(model, at: model.camera)
            return CGPoint(x: drawn.midX, y: (row.minY + drawn.maxY) / 2)
        }
        model.toggleFarCast("atlas")
        #expect(model.restingLevel() == .farcast("atlas"))
        let first = try middle()
        #expect(abs(first.x - 560) <= 0.5 && abs(first.y - 317) <= 0.5, "\(first)")

        // 300 points of safe area at the leading side: the measured free
        // area runs from 308 to 1096 across, its middle 702, and the sheet,
        // still fitted by its height, is centred there.
        clock.time += .seconds(1)
        model.safeArea = EdgeInsets(top: 0, leading: 300, bottom: 0, trailing: 0)
        #expect(model.hudFree.minX == 308 && model.hudFree.maxX == 1096)
        let moved = try middle()
        #expect(abs(moved.x - 702) <= 0.5 && abs(moved.y - 317) <= 0.5 && model.restingLevel() == .farcast("atlas"), "\(moved)")

        // 0.2 s later the legend reports 40 points higher: the free area's
        // foot is 475, so the sheet fits at 308 / 743.6, about 0.414, still
        // past 0.4, and is centred in it, its middle at 297.
        clock.time += .milliseconds(200)
        model.report("legend", token: token, frame: legend.offsetBy(dx: 0, dy: -40))
        #expect(model.bottomHUDTop == 483)
        let raised = try middle()
        #expect(abs(model.camera.scale - 308 / 743.6) < 1e-9, "\(model.camera.scale)")
        #expect(abs(raised.x - 702) <= 0.5 && abs(raised.y - 297) <= 0.5, "\(raised)")

        // 0.6 s after the safe area, past the window: the legend back where
        // it was moves nothing.
        clock.time += .milliseconds(400)
        let kept = model.camera
        model.report("legend", token: token, frame: legend)
        #expect(model.camera == kept && model.bottomHUDTop == 523)
    }
}
