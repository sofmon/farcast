import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures
#if os(macOS)
import AppKit
#endif

/// The cameras of FarCast's sheet against the HUD: a card framed under the
/// top HUD's foot (`WorldModel.cardView`), and the sheet's camera
/// (`WorldModel.sheetView`), each keeping its instance's header row clear
/// of the top HUD (`WorldModel.clearOfTheHUD`); the top HUD's foot
/// (`WorldModel.topHUDFoot`), and the illustrative label, a piece of the HUD
/// at the top that leaves a scroll to the map. And what the HUD's pieces
/// tell every app's page it covers (`WorldModel.pageInsets`).
///
/// The HUD is laid out as each platform can lay it out in a test run: on
/// the Mac in a window as the app opens it, its title bar hidden over the
/// map, never ordered in, whose safe area keeps the HUD 32 points down, as
/// the running app does (the alerts' row from 82 to 111 points); on iOS
/// offscreen, an iOS test run having no window scene, at the size classes
/// and safe area given. Where the iPhone's compact HUD is checked on the
/// Mac, which has no compact HUD, it takes the regions the iPhone 17 Pro
/// simulator laid out (`iPhone17ProRegions`).
@Suite("A camera that lands the header row in view keeps it clear of the top HUD")
struct HUDClearanceTests {
    typealias Menu = FarCastMenuTests

    /// The cards' pages' heights for the cards' and the sheet's cases here:
    /// the fixture's (`FarCastMenuTests.heights`), but taller, so the cards
    /// below TechnoCore's stand far under their header row and the sheet,
    /// at the scale its cards turn full, is too tall for the free area on
    /// these screens: TechnoCore's page 408 points (atlas) and 428
    /// (borealis), FatLine's 400 on both, and borealis's Shrike 220; each
    /// card is its page under its 32-point title bar. atlas's sheet is then
    /// 44 + 4 × 32 + 1176 + 3 × 20 + 20 = 1428 units tall, borealis's 1560,
    /// and with the header band, 251.6 (0.34u), 1679.6 and 1811.6.
    static let heights: [String: CGFloat] = {
        var heights = Menu.heights
        heights["atlas/farcast-system/technocore"] = 408
        heights["borealis/farcast-system/technocore"] = 428
        heights["atlas/farcast-system/fatline"] = 400
        heights["borealis/farcast-system/fatline"] = 400
        heights["borealis/farcast-system/shrike"] = 220
        return heights
    }()

    /// The cards' pages' heights for a card on a screen too short for it
    /// and its header row (`tooShort`): DataSphere's under a short
    /// TechnoCore card, TechnoCore's page 48 points, DataSphere's 272
    /// (atlas) and 305 (borealis).
    static let short: [String: CGFloat] = {
        var heights = Menu.heights
        heights["atlas/farcast-system/technocore"] = 48
        heights["borealis/farcast-system/technocore"] = 48
        heights["atlas/farcast-system/datasphere"] = 272
        heights["borealis/farcast-system/datasphere"] = 305
        return heights
    }()

    static let iPhone17Pro = CGSize(width: 402, height: 874)
    /// The iPhone 17 Pro's safe area, upright: under the Dynamic Island, and
    /// over the home indicator.
    static let iPhone17ProSafeArea = EdgeInsets(top: 62, leading: 0, bottom: 34, trailing: 0)

    /// The HUD's pieces on the iPhone 17 Pro, upright, as its simulator laid
    /// them out offscreen with `iPhone17ProSafeArea` (2026-12-20; the
    /// legend 2026-12-21, folded to its title row, which its folded form
    /// has been since): the two instance chips on two lines each, World and
    /// Jump, the alerts' pill (three icons and "3 alerts", 33⅓ tall, its
    /// foot 171⅔), and at the foot the legend, folded as the compact layout
    /// starts it, 48⅓ tall, and the minimap, open, with no app strip, the
    /// minimap's top at 730. For the Mac's run of the iPhone's case.
    static let iPhone17ProRegions: [String: CGRect] = [
        "instances": CGRect(x: 10, y: 72, width: 244.33, height: 56.33),
        "top buttons": CGRect(x: 296, y: 83.67, width: 96, height: 33),
        "alerts": CGRect(x: 124.33, y: 138.33, width: 153.33, height: 33.33),
        "legend": CGRect(x: 10, y: 781.67, width: 244, height: 48.33),
        "minimap": CGRect(x: 262, y: 730, width: 130, height: 100),
    ]

    /// The iPhone 17 Pro on its side: its safe area, beside the Dynamic
    /// Island and over the home indicator.
    static let iPhone17ProSide = CGSize(width: 874, height: 402)
    static let iPhone17ProSideSafeArea = EdgeInsets(top: 0, leading: 62, bottom: 21, trailing: 62)

    /// The HUD's pieces on the iPhone 17 Pro on its side, as its simulator
    /// laid them out offscreen with `iPhone17ProSideSafeArea` (2026-12-20):
    /// the top bar alone, the instance chips on one line, the alerts' pill
    /// in it with its three icons, and World and Jump; nothing at the foot.
    static let iPhone17ProSideRegions: [String: CGRect] = [
        "instances": CGRect(x: 72, y: 10, width: 332.67, height: 34.33),
        "alerts": CGRect(x: 412.67, y: 10.67, width: 91.33, height: 33),
        "top buttons": CGRect(x: 706, y: 10.67, width: 96, height: 33),
    ]

    /// The whole screen, the map and its HUD, laid out for `model`'s
    /// viewport, so the HUD's pieces report where they are
    /// (`WorldModel.hudRegions`) and the map its frame. Kept alive while a
    /// test reads them: a piece that goes away takes its region with it.
    final class Laid {
        #if os(macOS)
        let window: NSWindow
        #else
        let renderer: ImageRenderer<AnyView>
        #endif

        /// `compact`, `short` (a phone on its side) and `safeArea` are
        /// iOS's; the Mac's window has its own safe area and only the
        /// regular HUD. The strip is drawn only once the legend's and the
        /// minimap's regions are reported (`WorldModel.stripShown`), so the
        /// screen is laid out until its regions stop changing.
        init(_ model: WorldModel, marked: Bool = false, compact: Bool = false, short: Bool = false, safeArea: EdgeInsets = EdgeInsets()) throws {
            let size = model.viewport
            let screen = WorldScreen(model: model, library: WallpaperLibrary(seed: 1, builtIn: nil), marked: marked)
            #if os(macOS)
            window = NSWindow(
                contentRect: NSRect(origin: CGPoint(x: -6000, y: -6000), size: size),
                styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView], backing: .buffered, defer: false
            )
            window.titlebarAppearsTransparent = true
            window.titleVisibility = .hidden
            let root = NSHostingView(rootView: screen)
            window.contentView = root
            // A fifth of a second, and on a busy Mac until the instances
            // have reported, and the label where it is drawn, for five
            // seconds at most.
            let least = Date().addingTimeInterval(0.2), most = Date().addingTimeInterval(5)
            repeat {
                RunLoop.main.run(until: Date().addingTimeInterval(0.02))
                root.layoutSubtreeIfNeeded()
            } while Date() < least || (Date() < most && (
                model.hudRegions["instances"] == nil || (marked && model.hudRegions["illustrative"] == nil)
                    || model.stripShown != (model.hudRegions["app strip"] != nil)
            ))
            #else
            let content = screen
                .safeAreaPadding(safeArea)
                .frame(width: size.width, height: size.height)
                .environment(\.horizontalSizeClass, compact ? .compact : .regular)
                .environment(\.verticalSizeClass, short ? .compact : .regular)
                .environment(\.displayScale, FarCastDepthTests.displayScale)
            renderer = ImageRenderer(content: AnyView(content))
            renderer.proposedSize = ProposedViewSize(size)
            renderer.scale = FarCastDepthTests.displayScale
            // Rendered, the main loop run a moment, and rendered again,
            // until no region changed between two renders, four at most.
            var regions = model.hudRegions
            _ = try #require(renderer.cgImage)
            for _ in 0..<3 where regions != model.hudRegions || model.stripShown != (model.hudRegions["app strip"] != nil) {
                regions = model.hudRegions
                RunLoop.main.run(until: Date().addingTimeInterval(0.05))
                _ = try #require(renderer.cgImage)
            }
            #endif
        }

        /// The screen laid out again after its model changed under it, as a
        /// widget folding or opening (`WorldModel.widgetExpanded`), until
        /// `done`: on the Mac for `seconds` at least, so the HUD's
        /// animations run out and the views they take away go, then until
        /// `done`, for five seconds at most; on iOS rendered again, the main
        /// loop run a moment between renders, twice at least and until
        /// `done`, ten times at most.
        func settle(_ seconds: TimeInterval = 0.5, until done: () -> Bool = { true }) throws {
            #if os(macOS)
            let least = Date().addingTimeInterval(seconds), most = Date().addingTimeInterval(5)
            repeat {
                RunLoop.main.run(until: Date().addingTimeInterval(0.02))
                window.contentView?.layoutSubtreeIfNeeded()
            } while Date() < least || (!done() && Date() < most)
            #else
            for render in 0..<10 {
                _ = try #require(renderer.cgImage)
                RunLoop.main.run(until: Date().addingTimeInterval(0.05))
                if render >= 1, done() { break }
            }
            _ = try #require(renderer.cgImage)
            #endif
        }
    }

    /// The top HUD's foot worked out here from `model`'s regions: the
    /// lowest foot of the pieces at the top, in the viewport's points, and
    /// never above the free area's top.
    static func foot(_ model: WorldModel) -> CGFloat {
        let top = ["instances", "alerts", "top buttons", "refresh", "listing problem", "illustrative"]
        return top.compactMap { model.hudRegions[$0] }.map { $0.maxY - model.viewportFrame.minY }.reduce(model.bounds.free.minY, max)
    }

    /// What a card's camera did with its instance's header row
    /// (`WorldModel.cardView`).
    enum CardRow: Equatable {
        /// The camera as placed, the card's top 8 points under the HUD's
        /// foot: the row, with the sheet's depth left out, already clear of
        /// the HUD, or wholly above the screen.
        case placed
        /// Lowered at one to one, the row's top 12 points under the HUD's
        /// foot.
        case lowered
    }

    /// The card's camera for `role`'s card, worked out here from where the
    /// card and its instance's header row are drawn, `foot` the top HUD's
    /// foot: placed at one to one, the card centred across and its top
    /// `WorldModel.cardClearance`, 8 points, under `foot`, found by panning
    /// until it is drawn there. Whether it is lowered is decided on the
    /// sheet's layout with its depth left out, the layout Reduce Motion
    /// draws, where the sheet hangs and does not move at its depth: the
    /// card placed so there, if the header row there stands partly on
    /// screen with its top less than `WorldModel.hudClearance`, 12 points,
    /// under `foot`, the camera placed with the card as drawn, hung and at
    /// the sheet's depth, is panned down until the row's top as drawn is
    /// there (the row is on the map, so it moves with a pan point for
    /// point); else it is that camera as placed. `model`'s Reduce Motion is
    /// as it was once this returns.
    static func cardRule(_ model: WorldModel, _ role: SystemRole, foot: CGFloat) throws -> (camera: Camera, row: CardRow, placed: Camera) {
        let card = try #require(model.farcastSheet?.cards[role])
        let place = { () throws -> Camera in
            var placed = Camera(center: CGPoint(x: card.midX, y: card.midY), scale: 1)
            for _ in 0..<60 {
                let drawn = try FarCastDepthTests.drawnCard(model, role, at: placed)
                let error = CGSize(width: model.viewport.width / 2 - drawn.midX, height: foot + WorldModel.cardClearance - drawn.minY)
                if abs(error.width) < 1e-10, abs(error.height) < 1e-10 { break }
                placed = placed.panned(by: error)
            }
            return placed
        }
        let reduceMotion = model.reduceMotion
        model.reduceMotion = true
        let decided: ClosedRange<CGFloat>
        do {
            defer { model.reduceMotion = reduceMotion }
            decided = try #require(model.farcastHeaderRow(at: try place()))
        }
        let placed = try place()
        let clear = foot + WorldModel.hudClearance
        if decided.lowerBound >= clear || decided.upperBound <= 0 { return (placed, .placed, placed) }
        let row = try #require(model.farcastHeaderRow(at: placed))
        return (placed.panned(by: CGSize(width: 0, height: clear - row.lowerBound)), .lowered, placed)
    }

    /// `role`'s card framed (`frameCard`), against the card's rule worked
    /// out here (`cardRule`) from the top HUD's foot as worked out here
    /// (`foot`): the flight ends on the card's view; at one to one, the
    /// card, the map's panel width wide, is centred across and drawn where
    /// the rule's camera draws it, within half a point: lowered, its
    /// header row's top 12 points under the foot and the card lower than
    /// 8 under it; placed, the card's top 8 points under the foot. The card
    /// as drawn, and what the camera did with the row.
    @discardableResult
    static func checkCard(_ model: WorldModel, _ role: SystemRole, at: String) throws -> (card: CGRect, row: CardRow) {
        model.frameCard(role)
        let camera = model.camera
        let instance = try #require(model.farcastSurface?.instance)
        let id = try #require(FarCastDepthTests.ids[instance]?[role])
        #expect(model.flight?.path.to == camera && model.fitted(.card(id)) == camera, "\(at): the flight ends elsewhere")
        let drawn = try FarCastDepthTests.drawnCard(model, role, at: camera)
        let foot = foot(model)
        let (rule, outcome, _) = try cardRule(model, role, foot: foot)
        let expected = try FarCastDepthTests.drawnCard(model, role, at: rule)
        #expect(camera.scale == 1, "\(at): \(camera.scale)")
        #expect(abs(drawn.width - model.metrics.panel.width) < 1e-6, "\(at): \(drawn)")
        #expect(abs(drawn.midX - model.viewport.width / 2) <= 0.5, "\(at): not centred across, \(drawn)")
        #expect(NameKnockoutTests.same(drawn, expected), "\(at): \(outcome), drawn \(drawn), the rule's \(expected)")
        let row = try #require(model.farcastHeaderRow(at: camera))
        switch outcome {
        case .lowered:
            #expect(abs(row.lowerBound - (foot + WorldModel.hudClearance)) <= 0.5 && drawn.minY > foot + WorldModel.cardClearance, "\(at): the row \(row), the card \(drawn), the foot \(foot)")
        case .placed:
            #expect(abs(drawn.minY - (foot + WorldModel.cardClearance)) <= 0.5, "\(at): its top \(drawn.minY), the foot \(foot)")
        }
        return (drawn, outcome)
    }

    @Test("the top HUD's foot is the lowest foot of the HUD's pieces along the top, in the viewport's points, and never above the free area's top; with none recorded, the free area's top; the pieces at the screen's foot count for nothing")
    func topFoot() throws {
        let model = try Menu.model(Menu.mac)
        let free = model.bounds.free
        #expect(model.topHUDFoot == free.minY)
        // The instances' row stands above the free area's top: it does not
        // raise the foot.
        model.hudRegions["instances"] = CGRect(x: 86, y: 48, width: 368, height: 24)
        #expect(model.topHUDFoot == free.minY)
        // The alerts' row, as the Mac's window lays it out, stands below.
        model.hudRegions["alerts"] = CGRect(x: 398, y: 82, width: 644, height: 29)
        #expect(model.topHUDFoot == 111)
        // The pieces at the foot of the screen do not count.
        model.hudRegions["legend"] = CGRect(x: 16, y: 683, width: 358, height: 201)
        model.hudRegions["minimap"] = CGRect(x: 1174, y: 704, width: 250, height: 180)
        model.hudRegions["app strip"] = CGRect(x: 406, y: 845, width: 736, height: 39)
        #expect(model.topHUDFoot == 111)
        // Each piece at the top counts, the lowest foot wins.
        for (name, foot) in [("top buttons", CGFloat(120)), ("refresh", 130), ("listing problem", 170), ("illustrative", 180)] {
            model.hudRegions[name] = CGRect(x: 600, y: foot - 30, width: 100, height: 30)
            #expect(model.topHUDFoot == foot, "\(name)")
        }
        // In the viewport's points.
        model.viewportFrame = CGRect(x: 100, y: 40, width: 1440, height: 900)
        #expect(model.topHUDFoot == 140)
        model.viewportFrame = CGRect(origin: .zero, size: Menu.mac)
        for name in WorldModel.topRegions { model.hudRegions[name] = nil }
        #expect(model.topHUDFoot == free.minY)
        // The instance chips count too: on two lines, as the iPhone draws
        // them, with no alerts' row, they are the foot.
        model.hudRegions["instances"] = CGRect(x: 10, y: 72, width: 244.33, height: 56.33)
        #expect(abs(model.topHUDFoot - (72 + 56.33)) < 1e-9)
    }

    @Test("a view that goes leaves its name's region the frame reported most recently of those still reporting under the name, in every model, never one picked in a dictionary's order; the top HUD's foot follows it")
    func regionReportsInOrder() throws {
        // Forty models, each with tokens of its own, as the views hold them:
        // a dictionary keyed by them orders them differently in each.
        for n in 0..<40 {
            let model = try Menu.model(Menu.mac)
            let a = UUID(), b = UUID(), c = UUID(), d = UUID()
            let row = { (height: CGFloat) in CGRect(x: 398, y: 82, width: 644, height: height) }
            model.report("alerts", token: a, frame: row(29))
            model.report("alerts", token: b, frame: row(30))
            model.report("alerts", token: c, frame: row(31))
            model.report("alerts", token: d, frame: row(32))
            #expect(model.hudRegions["alerts"]?.height == 32, "\(n)")
            // d goes: c reported last of those left.
            model.report("alerts", token: d, frame: nil)
            #expect(model.hudRegions["alerts"]?.height == 31 && model.topHUDFoot == 82 + 31, "\(n): \(String(describing: model.hudRegions["alerts"]))")
            // a reports again, the latest; then goes: c again, reported
            // after b.
            model.report("alerts", token: a, frame: row(33))
            #expect(model.hudRegions["alerts"]?.height == 33, "\(n)")
            model.report("alerts", token: a, frame: nil)
            #expect(model.hudRegions["alerts"]?.height == 31, "\(n): \(String(describing: model.hudRegions["alerts"]))")
            // c goes: b; b goes: none.
            model.report("alerts", token: c, frame: nil)
            #expect(model.hudRegions["alerts"]?.height == 30, "\(n): \(String(describing: model.hudRegions["alerts"]))")
            model.report("alerts", token: b, frame: nil)
            #expect(model.hudRegions["alerts"] == nil && model.topHUDFoot == model.bounds.free.minY, "\(n)")
        }
    }

    @Test("on a Mac 1440 × 900, the HUD laid out, a framed TechnoCore card lands at one to one, the map's panel width wide and centred across, its header row's top 12 points under the top HUD's foot, the alerts' row's, or the illustrative label's where it is drawn, the card lower than 8 under it; the chip and the button are drawn there; with no HUD recorded, the row's top 12 points under the free area's top; the flight ends there")
    func cardUnderTheHUD() throws {
        for marked in [false, true] {
            for instance in ["atlas", "borealis"] {
                let at = "\(instance), marked \(marked)"
                let model = try Menu.model(Menu.mac, heights: Self.heights)
                let laid = try Laid(model, marked: marked)
                let free = model.bounds.free
                let alerts = try #require(model.hudRegions["alerts"], "\(at): no alerts' row")
                let label = model.hudRegions["illustrative"]
                try #require((label != nil) == marked, "\(at): \(String(describing: label))")
                let foot = model.topHUDFoot
                #expect(foot == Self.foot(model), "\(at)")
                // Below the free area's top: the alerts' row, and the label
                // lower still where it is drawn.
                let lowest = (label ?? alerts).maxY - model.viewportFrame.minY
                #expect(foot == lowest && foot > free.minY, "\(at): the foot \(foot), the alerts \(alerts), the label \(String(describing: label))")
                model.toggleFarCast(instance)
                let (card, kept) = try Self.checkCard(model, .kernel, at: at)
                // Placed with its top 8 under the foot, 111 or lower, its
                // title band's 44 units and the 8-point hang over it put the
                // header row's foot 52 points above the card's top, with the
                // sheet's depth left out: at least 67 points down, on screen,
                // behind the HUD. So it is lowered, its top as drawn 12 under
                // the foot.
                #expect(kept == .lowered, "\(at)")
                let camera = model.camera
                let row = try #require(model.farcastHeaderRow(at: camera))
                #expect(abs(row.lowerBound - (foot + 12)) <= 0.5 && card.minY > row.upperBound, "\(at): the row \(row), the card \(card), the foot \(foot)")
                // The header row as the map draws it there, the camera put
                // there with no flight.
                model.show(.card(try #require(FarCastDepthTests.ids[instance]?[.kernel])))
                try #require(model.flight == nil && model.camera == camera, "\(at)")
                let (_, published) = try FarCastDepthTests.drawnMap(model)
                let chip = try #require(published.frames.first { $0.instance == instance && $0.part == .chip }, "\(at)")
                let button = try #require(published.frames.first { $0.instance == instance && $0.part == .button }, "\(at): the button is folded")
                #expect(abs(button.rect.minY - row.lowerBound) <= 0.5 && abs(button.rect.maxY - row.upperBound) <= 0.5, "\(at): button \(button.rect), row \(row)")
                #expect(chip.rect.minY >= foot + 12 - 0.5 && chip.rect.height <= button.rect.height + 0.5, "\(at): chip \(chip.rect), button \(button.rect)")
                _ = laid
            }
        }
        // With no HUD recorded, as where none is laid out: the foot is the
        // free area's top, 84, so placed, the row's foot is 84 + 8 − 52 = 40
        // points down with the sheet's depth left out, on screen.
        let model = try Menu.model(Menu.mac, heights: Self.heights)
        #expect(model.hudRegions.isEmpty && model.topHUDFoot == model.bounds.free.minY)
        model.toggleFarCast("atlas")
        #expect(try Self.checkCard(model, .kernel, at: "no HUD").row == .lowered)
        let row = try #require(model.farcastHeaderRow(at: model.camera))
        #expect(abs(row.lowerBound - (model.bounds.free.minY + 12)) <= 0.5, "\(row)")
    }

    @Test("a framed card whose header row stands far above the screen keeps the camera that puts its top 8 points under the top HUD's foot: DataSphere's, FatLine's and Shrike's at one to one, centred across, on a Mac 1440 × 900, the HUD and the illustrative label laid out")
    func rowFarAbove() throws {
        let model = try Menu.model(Menu.mac, heights: Self.heights)
        let laid = try Laid(model, marked: true)
        for instance in ["atlas", "borealis"] {
            model.toggleFarCast(instance)
            for role in [SystemRole.storage, .boundary, .monitor] {
                let at = "\(instance) \(role)"
                #expect(try Self.checkCard(model, role, at: at).row == .placed, "\(at)")
                let row = try #require(model.farcastHeaderRow(at: model.camera))
                #expect(row.upperBound < -200, "\(at): \(row)")
            }
        }
        _ = laid
    }

    @Test("on a screen too short for a card and its header row, a framed card is still lowered at one to one where its header row would stand partly on screen less than 12 points under the top HUD's foot, the row's top lowered there, though the card then runs past what the HUD leaves: DataSphere's card under a short TechnoCore card, and TechnoCore's, in Mac windows 1440 × 825 and 1440 × 754, then under a listing problem reaching 170 points down")
    func tooShort() throws {
        for screen in [CGSize(width: 1440, height: 825), CGSize(width: 1440, height: 754)] {
            for instance in ["atlas", "borealis"] {
                let at = "\(instance) at \(screen.height)"
                let model = try Menu.model(screen, heights: Self.short)
                let laid = try Laid(model)
                let foot = model.topHUDFoot
                model.toggleFarCast(instance)
                // Over DataSphere's card, placed with its top 8 under the
                // foot, stand the 20 units between the cards, TechnoCore's
                // card, 48 + 32 = 80, the title band's 44 and the hang's 8:
                // the header row's foot 152 points above the card's top with
                // the sheet's depth left out. Under a foot of 111, or 93
                // offscreen on iOS, that is above the screen's top: the row
                // lies wholly above it, behind nothing, and the camera is the
                // one placed. Drawn, the depth raises the sheet by at most 6,
                // to 2 points under its button, so the row stands at most 6
                // lower.
                let (storage, kept) = try Self.checkCard(model, .storage, at: at)
                #expect(kept == .placed, "\(at)")
                let row = try #require(model.farcastHeaderRow(at: model.camera))
                #expect(row.upperBound <= foot + 8 - 152 + 6 + 0.5 && row.upperBound <= 0, "\(at): row \(row), foot \(foot)")
                // At 754, in the Mac's window, whose HUD's foot is 111, the
                // row and the card are taller than what the HUD leaves;
                // offscreen on iOS the HUD stands 18 points higher.
                if screen.height == 754, LegendFilterTests.onTheMac {
                    #expect(storage.maxY - row.lowerBound > model.bounds.free.maxY - foot, "\(at): row \(row), card \(storage), foot \(foot)")
                }
                #expect(try Self.checkCard(model, .kernel, at: "\(at), TechnoCore").row == .lowered, "\(at)")
                // A listing problem as the Connected view draws it, three
                // lines under Refresh: DataSphere's top placed 8 under it,
                // 178, puts the header row's foot 152 above that with the
                // sheet's depth left out, at 26 points, on screen, its top
                // above 182: so the camera is lowered, whatever the depth,
                // the row's top as drawn 12 under the problem's foot.
                model.hudRegions["refresh"] = CGRect(x: 1320, y: 102, width: 104, height: 36)
                model.hudRegions["listing problem"] = CGRect(x: 1000, y: 146, width: 424, height: 24)
                #expect(model.topHUDFoot == 170)
                #expect(try Self.cardRule(model, .storage, foot: 170).row == .lowered, "\(at)")
                let (under, outcome) = try Self.checkCard(model, .storage, at: "\(at), under the problem")
                let lowered = try #require(model.farcastHeaderRow(at: model.camera))
                #expect(outcome == .lowered && abs(lowered.lowerBound - 182) <= 0.5 && under.minY > 178, "\(at): \(outcome), \(lowered), \(under)")
                _ = laid
            }
        }
    }

    @Test("on the iPhone 17 Pro, upright, the HUD under the Dynamic Island: every card framed at one to one, the map's panel width wide and centred across, TechnoCore's lowered until its header row's top is 12 points under the alerts' pill, each later one's top 8 under it, its row far above the screen; the sheet's camera at the scale its cards turn full, too tall for the measured free area there, its header row's top 24 points under that area's top, 32 under the pill, the chip and the button drawn there, centred across, the rest below; the flight ends there")
    func iPhone17Pro() throws {
        for instance in ["atlas", "borealis"] {
            let model = try Menu.model(Self.iPhone17Pro, compact: true, heights: Self.heights)
            #if os(iOS)
            let laid = try Laid(model, compact: true, safeArea: Self.iPhone17ProSafeArea)
            #else
            model.hudRegions = Self.iPhone17ProRegions
            let laid: Laid? = nil
            #endif
            let foot = model.topHUDFoot
            try #require(foot > 165 && foot < 178, "\(instance): the foot \(foot)")
            model.toggleFarCast(instance)
            // Placed with its top 8 under the pill's foot, TechnoCore's card
            // has its header row's foot 52 points above it with the sheet's
            // depth left out: on screen, behind the HUD, so it is lowered.
            // Each later card stands under TechnoCore's, 440 or 460 units
            // tall here, and its row's foot more than 500 points above its
            // top, past the screen's top: it is placed.
            for role in FarCastSheet.order {
                let row = try Self.checkCard(model, role, at: "\(instance) \(role)").row
                #expect(row == (role == .kernel ? .lowered : .placed), "\(instance) \(role)")
            }
            model.fly(to: .farcast(instance))
            let camera = model.camera
            #expect(model.flight?.path.to == camera && model.fitted(.farcast(instance)) == camera, "\(instance)")
            let (row, sheet) = try FarCastDepthTests.drawnSheet(model, at: camera)
            let free = model.hudFree
            // The measured free area: from 8 under the pill's foot to 8 over
            // the minimap's top, 730 (no app strip), 8 in from the sides:
            // 542⅓ tall and 386 wide. The sheet with its header band, 1679.6
            // (atlas) and 1811.6 (borealis) units tall, fits it only under
            // 0.3, so it is drawn at 0.4, from its header row's top 24
            // points under the area's top.
            #expect(abs(free.minY - (foot + 8)) < 1e-9 && abs(free.maxY - 722) < 0.5 && abs(free.width - 386) < 0.5, "\(free)")
            #expect(camera.scale == MapLevels.full, "\(instance): \(camera)")
            #expect(abs(row.minY - (foot + 32)) <= 0.5 && abs(sheet.midX - free.midX) <= 0.5, "\(instance): \(row), \(sheet), the foot \(foot)")
            #expect(sheet.maxY > free.maxY, "\(instance): \(sheet)")
            // The chip and the button as the map draws them there, below
            // the alerts' pill.
            model.show(.farcast(instance))
            try #require(model.flight == nil && model.camera == camera, "\(instance)")
            let (_, published) = try FarCastDepthTests.drawnMap(model)
            let chip = try #require(published.frames.first { $0.instance == instance && $0.part == .chip }, "\(instance)")
            let button = try #require(published.frames.first { $0.instance == instance && $0.part == .button }, "\(instance): the button is folded")
            #expect(chip.rect.minY >= foot + 12 - 0.5 && button.rect.minY >= foot + 12 - 0.5, "\(instance): chip \(chip.rect), button \(button.rect), the foot \(foot)")
            _ = laid
        }
    }

    @Test("the sheet's camera keeps the header row clear of the top HUD: on a Mac 1440 × 900, the HUD laid out, the sheet, too tall for the measured free area at the scale its cards turn full, is drawn at that scale, its header row's top 24 points under that area's top, 32 under the top HUD's foot; a listing problem reaching 190 points down, then 300, lowers the area's top, and the row with it; the scale and the camera across stay; the flight ends there")
    func sheetUnderTheHUD() throws {
        for marked in [false, true] {
            for instance in ["atlas", "borealis"] {
                let at = "\(instance), marked \(marked)"
                let model = try Menu.model(Menu.mac, heights: Self.heights)
                let laid = try Laid(model, marked: marked)
                model.toggleFarCast(instance)
                model.fly(to: .farcast(instance))
                let placed = model.camera
                #expect(model.flight?.path.to == placed && model.fitted(.farcast(instance)) == placed, "\(at)")
                let foot = model.topHUDFoot
                let (row, sheet) = try FarCastDepthTests.drawnSheet(model, at: placed)
                // 1679.6 and 1811.6 units at 0.4 are 672 and 725 points, more
                // than the measured free area, from 8 under the HUD's foot
                // (111 on the Mac, or the label's) to 8 over the legend's top
                // (683 on the Mac).
                #expect(placed.scale == MapLevels.full, "\(at): \(placed)")
                #expect(abs(row.minY - (foot + 32)) <= 0.5 && sheet.maxY > model.hudFree.maxY, "\(at): \(row), \(sheet), the foot \(foot)")

                // A listing problem 190 points down, then 300: the row's top
                // 32 below it.
                model.hudRegions["refresh"] = CGRect(x: 1320, y: 102, width: 104, height: 36)
                for height in [CGFloat(44), 154] {
                    model.hudRegions["listing problem"] = CGRect(x: 1000, y: 146, width: 424, height: height)
                    model.fly(to: .farcast(instance))
                    let lowered = model.camera
                    #expect(model.flight?.path.to == lowered && model.fitted(.farcast(instance)) == lowered, "\(at), \(height)")
                    #expect(lowered.scale == placed.scale && abs(lowered.center.x - placed.center.x) * lowered.scale < 0.01, "\(at), \(height)")
                    let (moved, under) = try FarCastDepthTests.drawnSheet(model, at: lowered)
                    #expect(abs(moved.minY - (146 + height + 32)) <= 0.5, "\(at), \(height): \(moved)")
                    #expect(abs(under.midX - sheet.midX) < 1e-6, "\(at), \(height)")
                }
                _ = laid
            }
        }
    }

    @Test("in the illustrative Mac window a little shorter than the default, 1440 × 800 and 1440 × 820, the sheet's camera lands the header row 32 points below the illustrative label, 24 under the measured free area's top, the chip and the button drawn there, though the sheet's foot then runs past the free area's; the flight ends there")
    func sheetUnderTheLabel() throws {
        var past = 0
        for height in [CGFloat(800), 820] {
            let screen = CGSize(width: 1440, height: height)
            let model = try Menu.model(screen, heights: Self.heights)
            let laid = try Laid(model, marked: true)
            let label = try #require(model.hudRegions["illustrative"], "\(height)")
            let foot = model.topHUDFoot
            try #require(foot == label.maxY - model.viewportFrame.minY, "\(height): the foot \(foot), the label \(label)")
            for instance in ["atlas", "borealis"] {
                let at = "\(instance) at \(height)"
                model.toggleFarCast(instance)
                model.fly(to: .farcast(instance))
                let camera = model.camera
                #expect(model.flight?.path.to == camera && model.fitted(.farcast(instance)) == camera, "\(at)")
                let (row, sheet) = try FarCastDepthTests.drawnSheet(model, at: camera)
                let free = model.hudFree
                #expect(abs(row.minY - (foot + 32)) <= 0.5 && abs(sheet.midX - free.midX) <= 0.5, "\(at): \(row), \(sheet), the foot \(foot)")
                // At 0.4 the sheet, 672 or 725 points, is taller than the
                // free area here, under 450 points.
                if sheet.maxY > free.maxY { past += 1 }
                model.show(.farcast(instance))
                try #require(model.flight == nil && model.camera == camera, "\(at)")
                let (_, published) = try FarCastDepthTests.drawnMap(model)
                let chip = try #require(published.frames.first { $0.instance == instance && $0.part == .chip }, "\(at)")
                let button = try #require(published.frames.first { $0.instance == instance && $0.part == .button }, "\(at): the button is folded")
                #expect(chip.rect.minY >= foot + 12 - 0.5 && button.rect.minY >= foot + 12 - 0.5, "\(at): chip \(chip.rect), button \(button.rect), the foot \(foot)")
                model.toggleFarCast(instance)
            }
            _ = laid
        }
        #expect(past == 4, "\(past)")
    }

    @Test(
        "the alerts' row is still recorded after the window is resized across its switch from titles to icons and back: the top HUD's foot is its foot, and a framed TechnoCore card lands its header row's top 12 points below it",
        .enabled(if: LegendFilterTests.onTheMac, "a window to resize; an iOS test run has no window scene")
    )
    func alertsAfterResize() throws {
        #if os(macOS)
        let model = try Menu.model(Menu.mac, heights: Self.heights)
        let laid = try Laid(model)
        let titles = try #require(model.hudRegions["alerts"])
        func resize(_ width: CGFloat) {
            laid.window.setContentSize(NSSize(width: width, height: Menu.mac.height))
            let until = Date().addingTimeInterval(0.6)
            repeat {
                RunLoop.main.run(until: Date().addingTimeInterval(0.02))
                laid.window.contentView?.layoutSubtreeIfNeeded()
            } while Date() < until
        }
        resize(WorldScreen.minimumWindow.width)
        let icons = try #require(model.hudRegions["alerts"], "the alerts' row is lost at \(WorldScreen.minimumWindow.width)")
        try #require(icons.width < titles.width - 100, "no switch to icons: \(icons), \(titles)")
        resize(Menu.mac.width)
        let alerts = try #require(model.hudRegions["alerts"], "the alerts' row is lost back at \(Menu.mac.width)")
        #expect(alerts.width > icons.width + 100, "\(alerts)")
        let foot = model.topHUDFoot
        #expect(foot == alerts.maxY - model.viewportFrame.minY && foot > model.bounds.free.minY, "\(foot), \(alerts)")
        model.toggleFarCast("atlas")
        let (card, kept) = try Self.checkCard(model, .kernel, at: "resized")
        let row = try #require(model.farcastHeaderRow(at: model.camera))
        #expect(kept == .lowered && abs(row.lowerBound - (foot + 12)) <= 0.5 && card.minY > foot + 8, "\(row), \(card), the foot \(foot)")
        #endif
    }

    @Test("the illustrative label is drawn where asked, top-leading under the instances, and reports its region; a scroll over it is the map's, over the instances the HUD's; unasked, it is not drawn")
    func illustrativeLabel() throws {
        for marked in [true, false] {
            let model = try Menu.model(Menu.mac)
            let laid = try Laid(model, marked: marked)
            let instances = try #require(model.hudRegions["instances"])
            guard marked else {
                #expect(model.hudRegions["illustrative"] == nil)
                continue
            }
            let label = try #require(model.hudRegions["illustrative"])
            #expect(abs(label.minX - 16) < 0.5 && abs(label.minY - (instances.minY + 54)) < 0.5, "\(label), the instances \(instances)")
            #expect(label.width > 250 && label.height > 25, "\(label)")
            let viewport = CGRect(origin: .zero, size: Menu.mac)
            #expect(viewport.contains(label.offsetBy(dx: -model.viewportFrame.minX, dy: -model.viewportFrame.minY)))
            let over = CGPoint(x: label.midX - model.viewportFrame.minX, y: label.midY - model.viewportFrame.minY)
            let camera = model.camera
            #expect(model.scrolled(by: CGSize(width: 0, height: 20), at: over, precise: true, zoom: false))
            #expect(model.camera != camera)
            let moved = model.camera
            let chips = CGPoint(x: instances.midX - model.viewportFrame.minX, y: instances.midY - model.viewportFrame.minY)
            #expect(!model.scrolled(by: CGSize(width: 0, height: 20), at: chips, precise: true, zoom: false))
            #expect(model.camera == moved)
            _ = laid
        }
    }

    // MARK: - The pages' insets

    /// A world with no alerts: no alerts' row is laid out.
    static func withoutAlerts() throws -> World {
        var world = try Fixtures.world()
        world.alerts.removeAll()
        return world
    }

    /// `model`'s page insets worked out here from its regions, as
    /// `WorldModel.notePageInsets` says, for the compact and regular
    /// layouts: the top bar's foot with `row` and the HUD's 10 points
    /// reserved under it, never above another piece along the top; the
    /// free area's foot, the HUD's floor, whatever the pieces at the foot
    /// (the operator's decision of 2026-12-21); 8 points more, rounded up.
    static func pageInsets(_ model: WorldModel, row: CGFloat) -> EdgeInsets {
        let foot = { (name: String) in model.hudRegions[name].map { $0.maxY - model.viewportFrame.minY } }
        let bar = ["instances", "top buttons"].compactMap(foot).max() ?? model.safeArea.top
        let others = ["alerts", "refresh", "listing problem", "illustrative"].compactMap(foot)
        let top = max(bar + row + 10, others.max() ?? 0)
        return EdgeInsets(
            top: (top + 8 - 1e-6).rounded(.up), leading: model.safeArea.leading,
            bottom: (model.viewport.height - model.bounds.free.maxY + 8 - 1e-6).rounded(.up), trailing: model.safeArea.trailing
        )
    }

    @Test("on the iPhone 17 Pro upright, the HUD under the Dynamic Island, every page is told 180 points at the top, the instances' foot (128⅓) with the alerts' pill reserved (33⅓ and 10) and 8, rounded up, whether the alerts are there or not; at the bottom, from the HUD's floor, which is the open minimap's top (730, no app strip), to the foot and 8, 152; at the sides the safe area's 0; the same with the viewport elsewhere in the window")
    func pageInsetsOnTheIPhone() throws {
        var told: [EdgeInsets] = []
        for world in [try Fixtures.world(), try Self.withoutAlerts()] {
            let alerts = !world.alerts.isEmpty
            let model = try Menu.model(Self.iPhone17Pro, compact: true, world: world)
            #if os(iOS)
            let laid = try Laid(model, compact: true, safeArea: Self.iPhone17ProSafeArea)
            // The screen reports its safe area.
            #expect(model.safeArea == Self.iPhone17ProSafeArea, "\(model.safeArea)")
            #else
            model.safeArea = Self.iPhone17ProSafeArea
            model.hudRegions = alerts ? Self.iPhone17ProRegions : Self.iPhone17ProRegions.filter { $0.key != "alerts" }
            let laid: Laid? = nil
            #endif
            try #require((model.hudRegions["alerts"] != nil) == alerts, "alerts \(alerts)")
            // No app strip in the compact layout.
            #expect(model.hudRegions["app strip"] == nil && !model.stripShown)
            let insets = model.pageInsets
            let row = WorldModel.alertsRowHeight(.compact)
            #expect(abs(row - (33 + 1.0 / 3)) < 1e-9)
            #expect(insets == Self.pageInsets(model, row: row), "alerts \(alerts): \(insets)")
            if let pill = model.hudRegions["alerts"] {
                // The alerts' pill is the reserve: 10 under the instances'
                // foot, 33⅓ tall.
                let instances = try #require(model.hudRegions["instances"])
                #expect(abs(pill.minY - (instances.maxY + 10)) < 0.01 && abs(pill.height - row) < 0.01, "\(pill), \(instances)")
            }
            // 874 − 730 + 8 = 152 at the foot.
            #expect(abs((model.hudRegions["minimap"]?.minY ?? 0) - model.viewportFrame.minY - 730) < 0.01, "\(String(describing: model.hudRegions["minimap"]))")
            #expect(insets.top == 180 && insets.bottom == 152 && insets.leading == 0 && insets.trailing == 0, "alerts \(alerts): \(insets)")
            told.append(insets)

            // The viewport 100 points right and 40 down in the window, the
            // HUD's pieces with it: the same insets.
            let moved = try Menu.model(Self.iPhone17Pro, compact: true, world: world)
            moved.safeArea = model.safeArea
            moved.viewportFrame = CGRect(origin: CGPoint(x: 100, y: 40), size: Self.iPhone17Pro)
            moved.hudRegions = model.hudRegions.mapValues { $0.offsetBy(dx: 100, dy: 40) }
            #expect(moved.pageInsets == insets, "alerts \(alerts): \(moved.pageInsets)")
            _ = laid
        }
        #expect(told[0] == told[1])
    }

    @Test("in a regular HUD 1440 × 900, laid out, the pages are told the same insets with the alerts and without them: on the Mac, the alerts' foot (111) and 8 at the top, the HUD's floor (750; the open legend's top, 683, stands over it) to the foot and 8 at the bottom; the screen reports its safe area, the HUD 16 points under it")
    func pageInsetsInARegularHUD() throws {
        var told: [EdgeInsets] = []
        for world in [try Fixtures.world(), try Self.withoutAlerts()] {
            let alerts = !world.alerts.isEmpty
            let model = try Menu.model(Menu.mac, world: world)
            let laid = try Laid(model)
            try #require((model.hudRegions["alerts"] != nil) == alerts, "alerts \(alerts)")
            let instances = try #require(model.hudRegions["instances"])
            #expect(abs(model.safeArea.top - (instances.minY - model.viewportFrame.minY - 16)) < 0.5, "\(model.safeArea), \(instances)")
            #expect(model.safeArea.leading == 0 && model.safeArea.trailing == 0, "\(model.safeArea)")
            let insets = model.pageInsets
            #expect(insets == Self.pageInsets(model, row: WorldModel.alertsRowHeight(.regular)), "alerts \(alerts): \(insets)")
            if let row = model.hudRegions["alerts"] {
                // The reserve is the row laid out: 10 under the top bar's
                // foot, its measured height.
                #expect(abs(row.minY - (instances.maxY + 10)) < 0.01, "\(row), \(instances)")
                #expect(abs(row.height - WorldModel.alertsRowHeight(.regular)) < 0.01, "\(row)")
            }
            if LegendFilterTests.onTheMac {
                #expect(insets.top == 119 && insets.bottom == 158, "alerts \(alerts): \(insets)")
                #expect(model.hudRegions["legend"]?.minY == 683 && model.bounds.free.maxY == 750, "\(String(describing: model.hudRegions["legend"]))")
            }
            told.append(insets)
            _ = laid
        }
        #expect(told[0] == told[1], "\(told)")
    }

    @Test("the pages' insets: a taller alerts' row raises the reserve once, and it stays when the alerts go; each layout keeps its own, the short one included, whose alerts are in the top bar, from the bar's top taken from its other pieces, so alerts taller than them move nothing; a layout change takes no alerts laid out in another layout; at the bottom, in the regular and compact layouts the HUD's floor, from the free area's foot, whatever the pieces at the foot or the safe area, and in the short one, with nothing at the foot, the safe area's bottom; a side that moves by half a point or less is not stored, nor is anything before the viewport has a size")
    func pageInsetsRules() throws {
        let model = try Menu.model(Menu.mac)
        let free = model.bounds.free
        // No piece recorded: the safe area's top with the row reserved, and
        // the HUD's floor, 900 − 750 and 8.
        let row = WorldModel.alertsRowHeight(.regular)
        #expect(free.maxY == 750)
        #expect(model.pageInsets == EdgeInsets(top: (row + 18 - 1e-6).rounded(.up), leading: 0, bottom: 158, trailing: 0), "\(model.pageInsets)")
        model.safeArea = EdgeInsets(top: 32, leading: 0, bottom: 20, trailing: 0)
        #expect(model.pageInsets.top == (32 + row + 18 - 1e-6).rounded(.up) && model.pageInsets.bottom == 158, "\(model.pageInsets)")

        // The Mac's top bar and alerts' row, as its window lays them out.
        model.hudRegions["instances"] = CGRect(x: 86, y: 48, width: 368, height: 24)
        model.hudRegions["top buttons"] = CGRect(x: 1269, y: 48, width: 154, height: 24)
        model.hudRegions["alerts"] = CGRect(x: 398, y: 82, width: 644, height: 29)
        // The top bar's foot, 72, and the reserve: the row as measured in
        // the regular layout, and 10.
        let bar: CGFloat = 72
        let mac = (bar + row + 10 + 8 - 1e-6).rounded(.up)
        #expect(model.pageInsets.top == mac, "\(model.pageInsets)")
        // A taller row, as larger text lays it out, raises it: 45 tall.
        model.hudRegions["alerts"] = CGRect(x: 398, y: 82, width: 644, height: 45)
        #expect(model.pageInsets.top == bar + 10 + 45 + 8, "\(model.pageInsets)")
        // The alerts gone, the reserve stays the tallest row recorded.
        model.hudRegions["alerts"] = nil
        #expect(model.pageInsets.top == bar + 10 + 45 + 8, "\(model.pageInsets)")
        // A piece along the top lower than that, the illustrative label,
        // is the top by itself: no row is reserved under it.
        model.hudRegions["illustrative"] = CGRect(x: 16, y: 102, width: 300, height: 40)
        #expect(model.pageInsets.top == CGFloat(142 + 8), "\(model.pageInsets)")
        model.hudRegions["illustrative"] = nil

        // The compact layout keeps its own reserve, its pill's 33⅓, not the
        // regular one's.
        model.layoutChanged(compact: true)
        #expect(model.pageInsets.top == (bar + WorldModel.alertsRowHeight(.compact) + 10 + 8 - 1e-6).rounded(.up), "\(model.pageInsets)")
        // The short layout's alerts are in the top bar, which starts at 48:
        // their pill, 33 tall, is reserved from there, to 81, below the
        // bar's foot, 72; and 8.
        model.layoutChanged(compact: true, short: true)
        #expect(WorldModel.alertsRowHeight(.short) == 33)
        #expect(model.pageInsets.top == CGFloat(48 + 33 + 8), "\(model.pageInsets)")
        // Taller alerts in it, 35 from 48, raise it to 83 + 8, and it stays
        // when they go.
        model.hudRegions["alerts"] = CGRect(x: 300, y: 48, width: 104, height: 35)
        #expect(model.pageInsets.top == CGFloat(83 + 8), "\(model.pageInsets)")
        model.hudRegions["alerts"] = nil
        #expect(model.pageInsets.top == CGFloat(83 + 8), "\(model.pageInsets)")
        // Back in the regular layout, its own tallest row again.
        model.layoutChanged(compact: false)
        #expect(model.pageInsets.top == bar + 10 + 45 + 8, "\(model.pageInsets)")

        // A phone turned from its side upright: the alerts the short layout
        // laid out in its bar, 38 tall at larger text, are still recorded
        // when the compact layout starts, and do not raise its reserve;
        // only the pill it reports does. In either order of the layout's
        // change and the report, the top stays 180, the instances' foot
        // (128⅓) with the pill's 33⅓ and 10, and 8, rounded up (not 185,
        // with 38).
        let phone = try Menu.model(Self.iPhone17Pro, compact: true)
        phone.safeArea = Self.iPhone17ProSafeArea
        phone.hudRegions = Self.iPhone17ProRegions
        #expect(phone.pageInsets.top == 180, "\(phone.pageInsets)")
        let inline = UUID(), pill = UUID()
        phone.layoutChanged(compact: true, short: true)
        phone.report("alerts", token: pill, frame: nil)
        phone.report("alerts", token: inline, frame: CGRect(x: 129, y: 72, width: 104, height: 38), layout: .short)
        phone.layoutChanged(compact: true)
        #expect(phone.pageInsets.top == 180, "\(phone.pageInsets)")
        phone.report("alerts", token: pill, frame: Self.iPhone17ProRegions["alerts"], layout: .compact)
        phone.report("alerts", token: inline, frame: nil)
        #expect(phone.pageInsets.top == 180, "\(phone.pageInsets)")
        // The compact pill reported before the layout's change is not the
        // short layout's, and counts once the layout is compact.
        phone.layoutChanged(compact: true, short: true)
        phone.report("alerts", token: inline, frame: CGRect(x: 129, y: 72, width: 104, height: 38), layout: .short)
        phone.report("alerts", token: pill, frame: nil)
        let tall = UUID()
        phone.report("alerts", token: tall, frame: CGRect(x: 124.33, y: 138.33, width: 153.33, height: 40), layout: .compact)
        phone.report("alerts", token: inline, frame: nil)
        phone.layoutChanged(compact: true)
        // 128⅓ + 10 + 40 + 8 = 186⅓, rounded up.
        #expect(phone.pageInsets.top == 187, "\(phone.pageInsets)")

        // On its side, alerts taller than the top bar's other pieces stand
        // centred in it, starting above them: the bar's top is the highest
        // top of the instances and World and Jump alone, 11, so the top is
        // the same with the alerts and without them. The instances 11 to
        // 45, World and Jump 11.5 to 44.5, the pill 10 to 46, 36 tall: the
        // pill reserved from the bar's top, to 47, past its own foot; and
        // 8, 55, after the pill goes too (from the pill's top it would be
        // 54 while it is there).
        let turned = try Menu.model(Self.iPhone17ProSide, compact: true)
        turned.layoutChanged(compact: true, short: true)
        turned.hudRegions["instances"] = CGRect(x: 72, y: 11, width: 332, height: 34)
        turned.hudRegions["top buttons"] = CGRect(x: 706, y: 11.5, width: 96, height: 33)
        let tallPill = UUID()
        turned.report("alerts", token: tallPill, frame: CGRect(x: 412, y: 10, width: 91, height: 36), layout: .short)
        #expect(turned.pageInsets.top == 55, "\(turned.pageInsets)")
        turned.report("alerts", token: tallPill, frame: nil)
        #expect(turned.hudRegions["alerts"] == nil && turned.pageInsets.top == 55, "\(turned.pageInsets)")

        // The bottom: the HUD's floor, whatever the pieces at the foot,
        // open or folded, though the bottom HUD's top, which the sheet's
        // camera keeps clear of (`hudFree`), is the highest top of those
        // pieces, never under the free area's foot.
        model.hudRegions["legend"] = CGRect(x: 16, y: 683, width: 358, height: 201)
        model.hudRegions["minimap"] = CGRect(x: 1174, y: 704, width: 250, height: 180)
        #expect(model.bottomHUDTop == 683 && model.pageInsets.bottom == 158, "\(model.pageInsets)")
        model.hudRegions["legend"] = WidgetFoldTests.macFoldedLegend
        model.hudRegions["minimap"] = WidgetFoldTests.macFoldedMinimap
        #expect(model.bottomHUDTop == free.maxY && model.pageInsets.bottom == 158, "\(model.pageInsets), \(free)")
        model.hudRegions["legend"] = CGRect(x: 16, y: 860, width: 100, height: 30)
        model.hudRegions["minimap"] = nil
        #expect(model.bottomHUDTop == free.maxY && model.pageInsets.bottom == (900 - free.maxY + 8 - 1e-6).rounded(.up), "\(model.pageInsets), \(free)")
        // The compact layout's floor, 900 − (900 − 144) and 8; the short
        // one's, with nothing at the foot, the safe area's bottom, 20, and
        // 8.
        model.layoutChanged(compact: true)
        #expect(model.pageInsets.bottom == 152, "\(model.pageInsets)")
        model.layoutChanged(compact: true, short: true)
        model.hudRegions["legend"] = nil
        #expect(model.pageInsets.bottom == 28, "\(model.pageInsets)")
        model.layoutChanged(compact: false)
        #expect(model.pageInsets.bottom == 158, "\(model.pageInsets)")

        // The sides: the safe area's, stored only past half a point.
        let before = model.pageInsets
        model.safeArea = EdgeInsets(top: 32, leading: 0.5, bottom: 20, trailing: 0.4)
        #expect(model.pageInsets == before, "\(model.pageInsets)")
        model.safeArea = EdgeInsets(top: 32, leading: 62, bottom: 20, trailing: 62)
        #expect(model.pageInsets.leading == 62 && model.pageInsets.trailing == 62, "\(model.pageInsets)")

        // Nothing before the viewport has a size.
        let fresh = WorldModel(world: try Fixtures.world())
        fresh.hudRegions = Self.iPhone17ProRegions
        fresh.safeArea = Self.iPhone17ProSafeArea
        #expect(fresh.pageInsets == EdgeInsets())
    }
}
