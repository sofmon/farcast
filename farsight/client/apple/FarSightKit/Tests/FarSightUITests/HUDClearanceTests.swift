import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures
#if os(macOS)
import AppKit
#endif

/// A camera that lands an open FarCast sheet's header row in view keeps it
/// clear of the top HUD (`WorldModel.clearOfTheHUD`): the top HUD's foot
/// (`WorldModel.topHUDFoot`), the cameras of a card (whole and head) and of
/// the sheet, and the illustrative label, a piece of the HUD at the top that
/// leaves a scroll to the map.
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

    static let iPhone17Pro = CGSize(width: 402, height: 874)
    /// The iPhone 17 Pro's safe area, upright: under the Dynamic Island, and
    /// over the home indicator.
    static let iPhone17ProSafeArea = EdgeInsets(top: 62, leading: 0, bottom: 34, trailing: 0)

    /// The HUD's pieces on the iPhone 17 Pro, upright, as its simulator laid
    /// them out offscreen with `iPhone17ProSafeArea` (2026-12-19): the two
    /// instance chips on two lines each, World and Jump, and the alerts'
    /// row of three icons, whose foot, 171.3, matches the alerts' foot in
    /// the hand check's screenshot. For the Mac's run of the iPhone's case.
    static let iPhone17ProRegions: [String: CGRect] = [
        "instances": CGRect(x: 10, y: 72, width: 244.33, height: 56.33),
        "top buttons": CGRect(x: 296, y: 83.67, width: 96, height: 33),
        "alerts": CGRect(x: 129.33, y: 138.33, width: 143.33, height: 33),
        "legend": CGRect(x: 10, y: 687.33, width: 244, height: 89.33),
        "minimap": CGRect(x: 262, y: 676.67, width: 130, height: 100),
        "app strip": CGRect(x: 10, y: 786.67, width: 382, height: 43.33),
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

        /// `compact` and `safeArea` are iOS's; the Mac's window has its own
        /// safe area and no compact HUD.
        init(_ model: WorldModel, marked: Bool = false, compact: Bool = false, safeArea: EdgeInsets = EdgeInsets()) throws {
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
            } while Date() < least || (Date() < most && (model.hudRegions["instances"] == nil || (marked && model.hudRegions["illustrative"] == nil)))
            #else
            let content = screen
                .safeAreaPadding(safeArea)
                .frame(width: size.width, height: size.height)
                .environment(\.horizontalSizeClass, compact ? .compact : .regular)
                .environment(\.verticalSizeClass, .regular)
                .environment(\.displayScale, FarCastDepthTests.displayScale)
            renderer = ImageRenderer(content: AnyView(content))
            renderer.proposedSize = ProposedViewSize(size)
            renderer.scale = FarCastDepthTests.displayScale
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

    /// What a camera that frames a card or the sheet does with the header
    /// row.
    enum Outcome: Equatable {
        /// The camera as it lands its target: the row is clear, wholly off
        /// the screen's top, or can be neither lowered nor raised.
        case kept
        /// Panned down, the row's top 12 points under the HUD's foot.
        case lowered
        /// Panned up, the row's foot on the screen's top.
        case raised
    }

    /// The rule, worked out here from `today`, the camera that lands
    /// `target`, a world rect of the open sheet, as drawn, from the drawn
    /// header row and the drawn target alone.
    static func rule(_ model: WorldModel, today: Camera, target: CGRect, fits: (CGRect) -> Bool) throws -> (Outcome, Camera) {
        let clear = foot(model) + 12
        let row = try #require(model.farcastHeaderRow(at: today))
        if row.lowerBound >= clear || row.upperBound <= 0 { return (.kept, today) }
        let lowered = today.panned(by: CGSize(width: 0, height: clear - row.lowerBound))
        if fits(try #require(model.drawn(sheetRect: target, at: lowered))) { return (.lowered, lowered) }
        let raised = today.panned(by: CGSize(width: 0, height: -row.upperBound))
        if try #require(model.drawn(sheetRect: target, at: raised)).minY >= clear { return (.raised, raised) }
        return (.kept, today)
    }

    /// The camera at `camera`'s scale that lands `role`'s card as it is
    /// drawn where the card's camera put it before the header row was kept
    /// clear of the HUD: whole, centred in the free area; a head, centred
    /// across with its top 12 points under the free area's top. Found here
    /// by panning until it is there.
    static func landed(_ model: WorldModel, _ role: SystemRole, near camera: Camera) throws -> (camera: Camera, head: Bool) {
        let card = try #require(model.farcastSheet?.cards[role])
        let whole = Camera.fitting(card, in: model.viewport, insets: model.hudInsets, margin: 12, maxScale: 1)
        let head = card.width * whole.scale < model.fullPanelWidth
        let free = model.bounds.free
        var camera = camera
        for _ in 0..<60 {
            let drawn = try FarCastDepthTests.drawnCard(model, role, at: camera)
            let goal = CGPoint(x: free.midX, y: head ? free.minY + 12 + drawn.height / 2 : free.midY)
            let error = CGSize(width: goal.x - drawn.midX, height: goal.y - drawn.midY)
            if abs(error.width) < 1e-10, abs(error.height) < 1e-10 { break }
            camera = camera.panned(by: error)
        }
        return (camera, head)
    }

    /// `role`'s card framed (`frameCard`), against the rule worked out here
    /// from where it lands as drawn: the flight ends on the camera the rule
    /// gives, within half a point as drawn, and what it says.
    @discardableResult
    static func checkCard(_ model: WorldModel, _ role: SystemRole, at: String) throws -> Outcome {
        model.frameCard(role)
        let camera = model.camera
        let instance = try #require(model.farcastSurface?.instance)
        let id = try #require(FarCastDepthTests.ids[instance]?[role])
        #expect(model.flight?.path.to == camera && model.fitted(.card(id)) == camera, "\(at): the flight ends elsewhere")
        let (today, head) = try landed(model, role, near: camera)
        let card = try #require(model.farcastSheet?.cards[role])
        let bottom = model.bounds.free.maxY - 12
        let (outcome, expected) = try rule(model, today: today, target: card) { head || $0.maxY <= bottom }
        let drawn = try FarCastDepthTests.drawnCard(model, role, at: camera)
        let goal = try FarCastDepthTests.drawnCard(model, role, at: expected)
        #expect(NameKnockoutTests.same(drawn, goal), "\(at): \(outcome), drawn \(drawn), the rule's \(goal)")
        #expect(abs(drawn.midX - model.bounds.free.midX) <= 0.5, "\(at): not centred across, \(drawn)")
        #expect(camera.scale == expected.scale, "\(at)")
        return outcome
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

    @Test("on a Mac 1440 × 900, the HUD laid out, a framed TechnoCore card lands its header row's top 12 points under the top HUD's foot, the alerts' row's, or the illustrative label's where it is drawn, the whole card in the free area and centred across, at one to one; the chip and the button are drawn there, the chip no taller than the button; with no HUD recorded, 12 points under the free area's top; the flight ends there")
    func cardUnderTheHUD() throws {
        for marked in [false, true] {
            for instance in ["atlas", "borealis"] {
                let at = "\(instance), marked \(marked)"
                let model = try Menu.model(Menu.mac)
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
                #expect(try Self.checkCard(model, .kernel, at: at) == .lowered, "\(at)")
                let camera = model.camera
                #expect(camera.scale == 1, "\(at)")
                let row = try #require(model.farcastHeaderRow(at: camera))
                #expect(abs(row.lowerBound - (foot + 12)) < 1e-6, "\(at): the row's top \(row.lowerBound), the foot \(foot)")
                let card = try FarCastDepthTests.drawnCard(model, .kernel, at: camera)
                #expect(card.maxY <= free.maxY - 12 && card.minY > row.upperBound, "\(at): \(card)")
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
        // With no HUD recorded, as where none is laid out.
        let model = try Menu.model(Menu.mac)
        #expect(model.hudRegions.isEmpty && model.topHUDFoot == model.bounds.free.minY)
        model.toggleFarCast("atlas")
        #expect(try Self.checkCard(model, .kernel, at: "no HUD") == .lowered)
        let row = try #require(model.farcastHeaderRow(at: model.camera))
        #expect(abs(row.lowerBound - (model.bounds.free.minY + 12)) < 1e-6, "\(row)")
    }

    @Test("a framed card whose header row stands far above the screen keeps its camera: DataSphere's, FatLine's and Shrike's at one to one on a Mac 1440 × 900, the HUD and the illustrative label laid out")
    func rowFarAbove() throws {
        let model = try Menu.model(Menu.mac)
        let laid = try Laid(model, marked: true)
        for instance in ["atlas", "borealis"] {
            model.toggleFarCast(instance)
            for role in [SystemRole.storage, .boundary, .monitor] {
                let at = "\(instance) \(role)"
                #expect(try Self.checkCard(model, role, at: at) == .kept, "\(at)")
                let row = try #require(model.farcastHeaderRow(at: model.camera))
                #expect(row.upperBound < -200, "\(at): \(row)")
                let card = try FarCastDepthTests.drawnCard(model, role, at: model.camera)
                let free = model.bounds.free
                #expect(abs(card.midX - free.midX) <= 0.5 && abs(card.midY - free.midY) <= 0.5, "\(at): \(card) in \(free)")
            }
        }
        _ = laid
    }

    @Test("on a screen too short for the card and its header row, the row is raised off the screen's top where the card's top then stays under the HUD, else the card keeps its camera: a Mac window 1440 × 754, then a listing problem reaching 170 points down; and 1440 × 825, where on the Mac the card lowered would end inside the free area's last 12 points")
    func tooShort() throws {
        // On the Mac's window borealis's card lowered would end about 671
        // points down, the free area's foot at 675: inside its last 12
        // points, so it is raised. atlas's, 20 units shorter, and either
        // offscreen on iOS, where the HUD's foot stands 17 points higher,
        // are lowered.
        let tall = CGSize(width: 1440, height: 825)
        for instance in ["atlas", "borealis"] {
            let model = try Menu.model(tall)
            let laid = try Laid(model)
            model.toggleFarCast(instance)
            let outcome = try Self.checkCard(model, .kernel, at: "\(instance) at 825")
            let raised = LegendFilterTests.onTheMac && instance == "borealis"
            #expect(outcome == (raised ? .raised : .lowered), "\(instance) at 825: \(outcome)")
            _ = laid
        }
        let screen = CGSize(width: 1440, height: 754)
        for instance in ["atlas", "borealis"] {
            let model = try Menu.model(screen)
            let laid = try Laid(model)
            let foot = model.topHUDFoot
            model.toggleFarCast(instance)
            #expect(try Self.checkCard(model, .kernel, at: "\(instance) raised") == .raised, "\(instance)")
            let row = try #require(model.farcastHeaderRow(at: model.camera))
            let card = try FarCastDepthTests.drawnCard(model, .kernel, at: model.camera)
            #expect(abs(row.upperBound) < 1e-6 && card.minY >= foot + 12, "\(instance): row \(row), card \(card), foot \(foot)")
            #expect(model.camera.scale == 1)
            // Lowered, it would not have fitted: from the row's top to the
            // card's foot is more than the HUD's foot and 12 leave.
            #expect(card.maxY - row.lowerBound > model.bounds.free.maxY - 12 - (foot + 12), "\(instance)")
            // A listing problem as the Connected view draws it, three lines
            // under Refresh: raised, the card's top would be under it.
            model.hudRegions["refresh"] = CGRect(x: 1320, y: 102, width: 104, height: 36)
            model.hudRegions["listing problem"] = CGRect(x: 1000, y: 146, width: 424, height: 24)
            #expect(model.topHUDFoot == 170)
            #expect(try Self.checkCard(model, .kernel, at: "\(instance) kept") == .kept, "\(instance)")
            let kept = try FarCastDepthTests.drawnCard(model, .kernel, at: model.camera)
            let free = model.bounds.free
            #expect(abs(kept.midY - free.midY) <= 0.5 && abs(kept.midX - free.midX) <= 0.5, "\(instance): \(kept) in \(free)")
            let under = try #require(model.farcastHeaderRow(at: model.camera))
            #expect(under.lowerBound < 182 && under.upperBound > 0, "\(instance): \(under)")
            _ = laid
        }
    }

    @Test("on the iPhone 17 Pro, upright, the HUD under the Dynamic Island: TechnoCore's card keeps its camera, its header row already below the alerts' row; DataSphere's and FatLine's are lowered, their rows 12 points below it; Shrike's keeps its camera, its row far above; the sheet's camera is lowered, its header row 12 points below the alerts' row, the chip and the button drawn there, at the scale its cards turn full and centred across, its foot past the free area's; the flight ends there")
    func iPhone17Pro() throws {
        for instance in ["atlas", "borealis"] {
            let model = try Menu.model(Self.iPhone17Pro, compact: true)
            #if os(iOS)
            let laid = try Laid(model, compact: true, safeArea: Self.iPhone17ProSafeArea)
            #else
            model.hudRegions = Self.iPhone17ProRegions
            let laid: Laid? = nil
            #endif
            let foot = model.topHUDFoot
            try #require(foot > 165 && foot < 178, "\(instance): the foot \(foot)")
            model.toggleFarCast(instance)
            let expected: [SystemRole: Outcome] = [.kernel: .kept, .storage: .lowered, .boundary: .lowered, .monitor: .kept]
            for role in FarCastSheet.order {
                let at = "\(instance) \(role)"
                let outcome = try Self.checkCard(model, role, at: at)
                #expect(outcome == expected[role], "\(at): \(outcome)")
                let row = try #require(model.farcastHeaderRow(at: model.camera))
                switch role {
                case .kernel: #expect(row.lowerBound > foot + 12 + 10, "\(at): \(row)")
                case .storage, .boundary: #expect(abs(row.lowerBound - (foot + 12)) < 1e-6, "\(at): \(row)")
                case .monitor: #expect(row.upperBound < 0, "\(at): \(row)")
                }
            }
            model.fly(to: .farcast(instance))
            let camera = model.camera
            #expect(model.flight?.path.to == camera && model.fitted(.farcast(instance)) == camera, "\(instance)")
            let (row, sheet) = try FarCastDepthTests.drawnSheet(model, at: camera)
            let free = model.bounds.free
            #expect(abs(row.minY - (foot + 12)) < 1e-6, "\(instance): \(row), the foot \(foot)")
            #expect(abs(camera.scale - model.fullPanelWidth / Metrics.panel.width) < 1e-12 && abs(sheet.midX - free.midX) <= 0.5, "\(instance): \(camera), \(sheet)")
            // Lowered, its foot runs past the free area's, as a sheet taller
            // than the room below the HUD does: the operator pans to it.
            #expect(sheet.maxY > free.maxY - 12, "\(instance): \(sheet)")
            // The chip and the button as the map draws them there, below
            // the alerts' row.
            model.show(.farcast(instance))
            try #require(model.flight == nil && model.camera == camera, "\(instance)")
            let (_, published) = try FarCastDepthTests.drawnMap(model)
            let chip = try #require(published.frames.first { $0.instance == instance && $0.part == .chip }, "\(instance)")
            let button = try #require(published.frames.first { $0.instance == instance && $0.part == .button }, "\(instance): the button is folded")
            #expect(chip.rect.minY >= foot + 12 - 0.5 && button.rect.minY >= foot + 12 - 0.5, "\(instance): chip \(chip.rect), button \(button.rect), the foot \(foot)")
            _ = laid
        }
    }

    @Test("the sheet's camera keeps the header row clear of the top HUD: on a Mac 1440 × 900, the HUD laid out, it keeps its camera, the row already below it; a listing problem reaching 190 points down lowers it 12 below that, the sheet's foot still in the free area; one reaching 300 points lowers it too, the sheet's foot then past the free area's; the scale and the camera across stay; the flight ends there")
    func sheetUnderTheHUD() throws {
        for marked in [false, true] {
            for instance in ["atlas", "borealis"] {
                let at = "\(instance), marked \(marked)"
                let model = try Menu.model(Menu.mac)
                let laid = try Laid(model, marked: marked)
                model.toggleFarCast(instance)
                model.fly(to: .farcast(instance))
                let centred = model.camera
                #expect(model.flight?.path.to == centred && model.fitted(.farcast(instance)) == centred, "\(at)")
                let free = model.bounds.free
                let foot = model.topHUDFoot
                let (row, sheet) = try FarCastDepthTests.drawnSheet(model, at: centred)
                #expect(row.minY >= foot + 12, "\(at): \(row), the foot \(foot)")
                #expect(abs((row.minY + sheet.maxY) / 2 - free.midY) <= 0.5, "\(at)")

                // A listing problem 190 points down, then 300: lowered, the
                // row's top 12 below it.
                model.hudRegions["refresh"] = CGRect(x: 1320, y: 102, width: 104, height: 36)
                for (height, inside) in [(CGFloat(44), true), (154, false)] {
                    model.hudRegions["listing problem"] = CGRect(x: 1000, y: 146, width: 424, height: height)
                    model.fly(to: .farcast(instance))
                    let lowered = model.camera
                    #expect(model.flight?.path.to == lowered && model.fitted(.farcast(instance)) == lowered, "\(at), \(height)")
                    #expect(lowered.scale == centred.scale && lowered.center.x == centred.center.x, "\(at), \(height)")
                    let (moved, under) = try FarCastDepthTests.drawnSheet(model, at: lowered)
                    #expect(abs(moved.minY - (146 + height + 12)) < 1e-6, "\(at), \(height): \(moved)")
                    #expect((under.maxY <= free.maxY - 12) == inside, "\(at), \(height): \(under)")
                    #expect(abs(under.midX - sheet.midX) < 1e-6, "\(at), \(height)")
                }
                _ = laid
            }
        }
    }

    @Test("in the illustrative Mac window a little shorter than the default, 1440 × 800 and 1440 × 820, the sheet's camera lands the header row at least 12 points below the illustrative label, the chip and the button drawn there, and lowers it there though the sheet's foot then runs into the free area's last 12 points or past them; the flight ends there")
    func sheetUnderTheLabel() throws {
        var past = 0
        for height in [CGFloat(800), 820] {
            let screen = CGSize(width: 1440, height: height)
            let model = try Menu.model(screen)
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
                let free = model.bounds.free
                #expect(row.minY >= foot + 12 - 1e-6 && abs(sheet.midX - free.midX) <= 0.5, "\(at): \(row), \(sheet), the foot \(foot)")
                if sheet.maxY > free.maxY - 12 {
                    // Lowered where the step's fit stopped it before.
                    #expect(abs(row.minY - (foot + 12)) < 1e-6, "\(at): \(row)")
                    past += 1
                }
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
        // On the Mac's window, the label 133 points down, the case the
        // review found: lowered, the sheet's foot past the free area's last
        // 12 points. Offscreen on iOS the HUD stands higher.
        if LegendFilterTests.onTheMac { #expect(past > 0, "\(past)") }
    }

    @Test(
        "the alerts' row is still recorded after the window is resized across its switch from titles to icons and back: the top HUD's foot is its foot, and a framed TechnoCore card lands its header row 12 points below it",
        .enabled(if: LegendFilterTests.onTheMac, "a window to resize; an iOS test run has no window scene")
    )
    func alertsAfterResize() throws {
        #if os(macOS)
        let model = try Menu.model(Menu.mac)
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
        #expect(try Self.checkCard(model, .kernel, at: "resized") == .lowered)
        let row = try #require(model.farcastHeaderRow(at: model.camera))
        #expect(abs(row.lowerBound - (foot + 12)) < 1e-6, "\(row), the foot \(foot)")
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
}
