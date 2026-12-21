import Foundation
import Observation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures
#if os(macOS)
import AppKit
#endif

/// The bottom widgets folding (the operator's decision of 2026-12-21): the
/// Connections legend folds to its title row and the minimap to a bar as
/// wide as it and as tall as the folded legend, each keeping its width and
/// its foot, at the operator's tap and while an app fills the screen
/// (`WorldModel.widgetExpanded`, `WorldModel.appFillsScreen`). What fills
/// the screen is judged where the camera rests, so the widgets fold as the
/// flight to an app sets off and stay folded on a flight on to another;
/// the operator's choice is kept by layout, and a tap while an app fills
/// the screen opens a widget for that visit alone. The pages' insets stay
/// at the HUD's floor, so no page lays out again as they fold, and the
/// sheet's camera, flown to from an app filling the screen, lands framed
/// for the widgets as they open again.
///
/// The HUD is laid out as `HUDClearanceTests` lays it out: on the Mac in a
/// window, which has only the regular layout; on iOS offscreen, at the
/// size classes and safe area given.
@Suite("The bottom widgets fold, by the operator's tap and while an app fills the screen")
struct WidgetFoldTests {
    typealias Menu = FarCastMenuTests
    typealias Clearance = HUDClearanceTests

    /// Long enough for a fold's animation, 0.25 s, to run out, and the
    /// view it takes away to go, in seconds.
    static let faded: TimeInterval = 0.45

    static let notes = "atlas/home/notes"
    static let photos = "atlas/home/photos"

    /// The Mac's folded legend and minimap in a 1440 × 900 window, as its
    /// window lays them out: each 44 points tall on the open widgets' foot,
    /// 884, as wide as open, 358 and 250.
    static let macFoldedLegend = CGRect(x: 16, y: 840, width: 358, height: 44)
    static let macFoldedMinimap = CGRect(x: 1174, y: 840, width: 250, height: 44)

    /// Whether an observer of the widgets' fold, both widgets read as the
    /// regular HUD reads them, is told it changed by `change`.
    static func refolds(_ model: WorldModel, _ change: () -> Void) -> Bool {
        let told = HeaderLadderTests.Told()
        withObservationTracking {
            for widget in HUDWidget.allCases { _ = model.widgetExpanded(widget, in: .regular) }
        } onChange: {
            MainActor.assumeIsolated { told.value = true }
        }
        change()
        return told.value
    }

    /// Both widgets' state, the legend's first.
    static func fold(_ model: WorldModel, in layout: HUDLayout? = nil) -> [Bool] {
        HUDWidget.allCases.map { model.widgetExpanded($0, in: layout) }
    }

    @Test("an app fills the screen where the focused app's view is where the camera rests, from the flight's take-off: not at the whole world, an instance, the sheet or a card framed at one to one, nor at an app's view unfocused, which focusing makes it; then until a pan of 0.02 points, a pinch out, Esc, 0, the minimap, a tap on bare map or FarCast's sheet, but not a zoom in at one to one; on through a flight on to another app, which no observer of it hears, and a resize, which keeps a widget opened for the visit")
    func signal() throws {
        let model = try Menu.model(Menu.mac)
        let centre = CGPoint(x: Menu.mac.width / 2, y: Menu.mac.height / 2)
        #expect(!model.appFillsScreen && model.restingLevel() == .world)
        model.fly(to: .instance("atlas"))
        #expect(!model.appFillsScreen)
        model.toggleFarCast("atlas")
        #expect(!model.appFillsScreen)
        model.frameCard(.kernel)
        #expect(model.camera.scale == 1 && !model.appFillsScreen, "\(model.camera)")
        model.closeFarCast()

        // At an app's view unfocused: not filled; focused there, with no
        // flight, filled; the focus cleared by a tap on bare map, not.
        model.show(.app(Self.notes))
        let view = try #require(model.view(of: .app(Self.notes)))
        #expect(model.focus == nil && model.rests(at: view) && !model.appFillsScreen)
        model.focus = Self.notes
        #expect(model.appFillsScreen)
        model.tapGround()
        #expect(!model.appFillsScreen)

        // From the flight's take-off, the camera resting at its goal.
        model.show(.world)
        model.focus(on: Self.notes)
        let flight = try #require(model.flight)
        #expect(flight.path.to == model.camera && model.appFillsScreen)
        #expect(Self.fold(model) == [false, false])

        // A pan of 0.02 points, the camera at one to one.
        model.panChanged(CGSize(width: 0.02, height: 0))
        model.panEnded(CGSize(width: 0.02, height: 0), predicted: CGSize(width: 0.02, height: 0))
        #expect(!model.appFillsScreen && Self.fold(model) == [true, true])

        // A pinch out.
        model.focus(on: Self.notes)
        #expect(model.appFillsScreen)
        model.magnifyChanged(0.9, at: centre)
        model.magnifyEnded()
        #expect(!model.appFillsScreen)

        // A zoom in at one to one moves nothing, once the flight there has
        // landed: a zoom step mid-flight starts from where it is drawn.
        model.focus(on: Self.notes)
        model.show(.app(Self.notes))
        model.zoomStep(1.25, at: centre)
        #expect(model.appFillsScreen && model.camera.scale == 1)

        // Esc, to the app's repo.
        let group = try #require(model.index.groupOfApp[Self.notes])
        model.escape()
        #expect(!model.appFillsScreen && model.restingLevel() == .group(group))

        // The minimap.
        model.focus(on: Self.notes)
        model.look(at: CGPoint(x: model.camera.center.x + 400, y: model.camera.center.y), animated: false)
        #expect(!model.appFillsScreen)

        // 0, as the HUD's World button and its key do it.
        model.focus(on: Self.notes)
        model.focus = nil
        model.fly(to: .world)
        #expect(!model.appFillsScreen)

        // FarCast's sheet.
        model.focus(on: Self.notes)
        model.toggleFarCast("atlas")
        #expect(!model.appFillsScreen && model.restingLevel() == .farcast("atlas"))
        model.closeFarCast()

        // A flight on to another app: filled throughout, its observer told
        // nothing.
        model.focus(on: Self.notes)
        let told = HeaderLadderTests.Told()
        withObservationTracking {
            _ = model.appFillsScreen
        } onChange: {
            MainActor.assumeIsolated { told.value = true }
        }
        model.focus(on: Self.photos)
        #expect(model.appFillsScreen && model.focus == Self.photos && !told.value)

        // A resize frames the app again at the new size, still filled, and
        // the legend opened for the visit stays open.
        model.toggleWidget(.legend)
        model.viewportChanged(to: CGSize(width: 1000, height: 700))
        #expect(model.appFillsScreen && model.activeApp(at: model.camera) == Self.photos)
        #expect(model.visitExpanded == [.legend: true] && Self.fold(model) == [true, false])
    }

    @Test("the operator's choice is kept by layout, both open in the regular layout and the minimap alone in the compact one at first; a tap with no app filling the screen changes it, and a layout change and back finds it as left; while an app fills the screen both are folded, a tap opens or folds one for that visit alone and never changes the choice, and a flight on to another app or a move away forgets the visit")
    func choiceAndVisit() throws {
        let model = try Menu.model(Menu.mac)
        #expect(model.expandedWidgets[.regular] == [.legend, .minimap] && model.expandedWidgets[.compact] == [.minimap])
        #expect(Self.fold(model, in: .regular) == [true, true] && Self.fold(model, in: .compact) == [false, true])
        #expect(Self.fold(model, in: .short) == [false, false])

        // At the whole world, a tap folds the legend: the choice.
        model.toggleWidget(.legend)
        #expect(Self.fold(model) == [false, true] && model.expandedWidgets[.regular] == [.minimap])

        // An app fills the screen: both folded.
        model.focus(on: Self.notes)
        #expect(Self.fold(model) == [false, false] && model.visitExpanded.isEmpty)
        // A tap opens the legend for this visit; the minimap's fold, opened
        // and folded again, is the visit's too. The choice stays.
        model.toggleWidget(.legend)
        #expect(Self.fold(model) == [true, false] && model.visitExpanded == [.legend: true])
        model.toggleWidget(.minimap)
        model.toggleWidget(.minimap)
        #expect(Self.fold(model) == [true, false] && model.visitExpanded == [.legend: true, .minimap: false])
        #expect(model.expandedWidgets[.regular] == [.minimap])

        // A flight on to another app: a new visit, both folded again.
        model.focus(on: Self.photos)
        #expect(Self.fold(model) == [false, false] && model.visitExpanded.isEmpty)

        // Opened for the visit, then a move away: the choice again.
        model.toggleWidget(.legend)
        #expect(Self.fold(model) == [true, false])
        model.panChanged(CGSize(width: 0.02, height: 0))
        model.panEnded(CGSize(width: 0.02, height: 0), predicted: CGSize(width: 0.02, height: 0))
        #expect(!model.appFillsScreen && model.visitExpanded.isEmpty && Self.fold(model) == [false, true])
        // Back to the same app: a new visit, folded.
        model.focus(on: Self.photos)
        #expect(Self.fold(model) == [false, false])
        model.escape()

        // A layout change and back finds each layout's choice as left.
        model.layoutChanged(compact: true)
        #expect(Self.fold(model) == [false, true])
        model.toggleWidget(.legend)
        #expect(Self.fold(model) == [true, true] && model.expandedWidgets[.compact] == [.legend, .minimap])
        model.layoutChanged(compact: false)
        #expect(Self.fold(model) == [false, true])
        model.layoutChanged(compact: true, short: true)
        model.layoutChanged(compact: true)
        #expect(Self.fold(model) == [true, true])
    }

    @Test("the fold is observed and changes only where it changes: a pan, a scroll or a piece of the HUD moving tells its observer nothing; an app coming to fill the screen tells it; a zoom in at one to one there, or a flight on to another app, does not; a tap opening a widget for the visit does, and so does the flight on that forgets it; the move away tells it once, the pan on nothing")
    func observed() throws {
        let model = try Menu.model(Menu.mac)
        let centre = CGPoint(x: Menu.mac.width / 2, y: Menu.mac.height / 2)
        #expect(!Self.refolds(model) {
            model.panChanged(CGSize(width: 40, height: 0))
            model.panChanged(CGSize(width: 80, height: 10))
            model.panEnded(CGSize(width: 80, height: 10), predicted: CGSize(width: 80, height: 10))
        })
        #expect(!Self.refolds(model) { _ = model.scrolled(by: CGSize(width: 5, height: 3), at: centre, precise: true, zoom: false) })
        #expect(!Self.refolds(model) { model.hudRegions["legend"] = Self.macFoldedLegend })
        #expect(Self.refolds(model) { model.focus(on: Self.notes) })
        #expect(!Self.refolds(model) { model.show(.app(Self.notes)) })
        #expect(!Self.refolds(model) { model.zoomStep(1.25, at: centre) })
        #expect(!Self.refolds(model) { model.focus(on: Self.photos) })
        #expect(Self.refolds(model) { model.toggleWidget(.legend) })
        #expect(Self.refolds(model) { model.focus(on: Self.notes) })
        #expect(Self.refolds(model) { model.panChanged(CGSize(width: 0.02, height: 0)) })
        #expect(!Self.refolds(model) { model.panChanged(CGSize(width: 30, height: 0)) })
        model.panEnded(CGSize(width: 30, height: 0), predicted: CGSize(width: 30, height: 0))
    }

    @Test("laid out, a widget folds keeping its width and its foot, and the app strip's decision stays: on the Mac in 1440 × 900 (the legend 358, the minimap 250), 1000 × 700, 800 × 600, 667 × 460 and an iPhone's size on its side, the two folded bars one height, their tops level, the minimap's region still recorded; the same at an app filling the screen; on an iPhone 17 Pro upright the legend starts folded, and the minimap folds to its height; on iPads, the legend 290 wide either way; on its side nothing at the foot folds")
    func laidOut() throws {
        // Folds both widgets of `model` by taps, laid out in `laid`, and
        // checks them against `open`, their open regions.
        func foldBoth(_ model: WorldModel, _ laid: Clearance.Laid, layout: HUDLayout, at place: String) throws {
            let open = (legend: try #require(model.hudRegions["legend"], "\(place)"), minimap: try #require(model.hudRegions["minimap"], "\(place)"))
            let strip = (model.stripShown, model.hudRegions["app strip"])
            for widget in HUDWidget.allCases where model.widgetExpanded(widget, in: layout) {
                model.toggleWidget(widget, in: layout)
            }
            try laid.settle { (model.hudRegions["minimap"]?.height ?? 0) < 60 && (model.hudRegions["legend"]?.height ?? 0) < 60 }
            try Self.checkFolded(model, open: open, strip: strip, at: place)
        }
        #if os(iOS)
        let phone = try Menu.model(Clearance.iPhone17Pro, compact: true)
        let upright = try Clearance.Laid(phone, compact: true, safeArea: Clearance.iPhone17ProSafeArea)
        #expect(Self.fold(phone, in: .compact) == [false, true])
        let legend = try #require(phone.hudRegions["legend"])
        #expect(legend.height < 60, "\(legend)")
        try foldBoth(phone, upright, layout: .compact, at: "an iPhone 17 Pro upright")
        let side = try Menu.model(Clearance.iPhone17ProSide, compact: true)
        side.layoutChanged(compact: true, short: true)
        let turned = try Clearance.Laid(side, compact: true, short: true, safeArea: Clearance.iPhone17ProSideSafeArea)
        side.toggleWidget(.minimap, in: .short)
        try turned.settle()
        #expect(side.hudRegions["legend"] == nil && side.hudRegions["minimap"] == nil && side.hudRegions["app strip"] == nil)
        var laid: [Clearance.Laid] = [upright, turned]
        for size in [CGSize(width: 834, height: 1210), CGSize(width: 744, height: 1133), CGSize(width: 1210, height: 834)] {
            let pad = try Menu.model(size)
            let screen = try Clearance.Laid(pad, safeArea: EdgeInsets(top: 24, leading: 0, bottom: 20, trailing: 0))
            laid.append(screen)
            #expect(abs((pad.hudRegions["legend"]?.width ?? 0) - 290) < 0.01, "\(size)")
            try foldBoth(pad, screen, layout: .regular, at: "an iPad \(size)")
            #expect(abs((pad.hudRegions["legend"]?.width ?? 0) - 290) < 0.01, "\(size)")
        }
        _ = laid
        #else
        let windows: [CGSize] = [
            CGSize(width: 1440, height: 900), CGSize(width: 1000, height: 700), CGSize(width: 800, height: 600),
            WorldScreen.minimumWindow, Clearance.iPhone17ProSide,
        ]
        for size in windows {
            let model = try Menu.model(size)
            let laid = try Clearance.Laid(model)
            if size == CGSize(width: 1440, height: 900) {
                #expect(model.hudRegions["legend"]?.width == 358 && model.hudRegions["minimap"]?.width == 250)
            }
            let open = (legend: try #require(model.hudRegions["legend"]), minimap: try #require(model.hudRegions["minimap"]))
            let strip = (model.stripShown, model.hudRegions["app strip"])
            try foldBoth(model, laid, layout: .regular, at: "\(size)")
            if size == CGSize(width: 1440, height: 900) {
                #expect(model.hudRegions["legend"] == Self.macFoldedLegend && model.hudRegions["minimap"] == Self.macFoldedMinimap)
            }
            // Open again by taps, then folded by an app filling the screen:
            // the same bars.
            let folded = (model.hudRegions["legend"], model.hudRegions["minimap"])
            model.toggleWidget(.legend)
            model.toggleWidget(.minimap)
            try laid.settle { model.hudRegions["legend"] == open.legend && model.hudRegions["minimap"] == open.minimap }
            #expect(model.hudRegions["legend"] == open.legend && model.hudRegions["minimap"] == open.minimap, "\(size)")
            model.focus(on: Self.notes)
            try laid.settle { model.hudRegions["legend"] == folded.0 && model.hudRegions["minimap"] == folded.1 }
            #expect(model.appFillsScreen && model.hudRegions["legend"] == folded.0 && model.hudRegions["minimap"] == folded.1, "\(size)")
            #expect(model.stripShown == strip.0 && model.hudRegions["app strip"] == strip.1, "\(size)")
            _ = laid
        }
        #endif
    }

    @Test("the two folded bars are one height at every text size, from the default to the largest accessibility size, each widget's name kept to one line: on an iPhone 17 Pro upright, the folded legend 244 wide and the minimap's bar 130, where \"Minimap\" would wrap from one size over the default; on an iPad, 290 and 250, where \"Connections\" would wrap first; on the Mac, 358 and 250")
    func barsOneHeight() throws {
        let sizes: [DynamicTypeSize] = [.large, .xLarge, .xxLarge, .xxxLarge, .accessibility1, .accessibility3, .accessibility5]
        let cases: [(place: String, viewport: CGSize, layout: HUDLayout, legend: CGFloat, map: CGSize)] = [
            ("an iPhone 17 Pro upright", Clearance.iPhone17Pro, .compact, 244, CGSize(width: 110, height: 80)),
            ("an iPad", CGSize(width: 834, height: 1210), .regular, 290, CGSize(width: 230, height: 160)),
            ("the Mac", Menu.mac, .regular, 358, CGSize(width: 230, height: 160)),
        ]
        for (place, viewport, layout, width, map) in cases {
            let model = try Menu.model(viewport, compact: layout == .compact)
            for widget in HUDWidget.allCases where model.widgetExpanded(widget, in: layout) {
                model.toggleWidget(widget, in: layout)
            }
            try #require(Self.fold(model, in: layout) == [false, false], "\(place)")
            for size in sizes {
                // Each laid out alone, as the foot's row offers it: the
                // legend the width it takes there, the minimap its own.
                let legend = FarCastCard.size(
                    of: ConnectionLegend(model: model, layout: layout).dynamicTypeSize(size),
                    proposed: CGSize(width: width, height: 2000)
                )
                let minimap = FarCastCard.size(
                    of: Minimap(model: model, layout: layout, size: map).dynamicTypeSize(size),
                    proposed: CGSize(width: 2000, height: 2000)
                )
                #expect(abs(legend.height - minimap.height) < 0.01, "\(place), \(size): the legend \(legend), the minimap's bar \(minimap)")
                #expect(abs(minimap.width - (map.width + 2 * Minimap.padding)) < 0.01, "\(place), \(size): the minimap's bar \(minimap)")
            }
        }
    }

    /// The folded widgets of `model` against `open`, their open regions:
    /// each as wide as open, from the same left edge, on the same foot; the
    /// two bars one height, their tops level; the strip as it was.
    static func checkFolded(
        _ model: WorldModel, open: (legend: CGRect, minimap: CGRect), strip: (Bool, CGRect?), at place: String
    ) throws {
        let legend = try #require(model.hudRegions["legend"], "\(place): the legend's region")
        let minimap = try #require(model.hudRegions["minimap"], "\(place): the folded minimap's region")
        for (folded, was, name) in [(legend, open.legend, "legend"), (minimap, open.minimap, "minimap")] {
            #expect(abs(folded.width - was.width) < 0.01 && abs(folded.minX - was.minX) < 0.01, "\(place): the \(name) \(folded), open \(was)")
            #expect(abs(folded.maxY - was.maxY) < 0.01, "\(place): the \(name)'s foot \(folded), open \(was)")
        }
        #expect(abs(legend.height - minimap.height) < 0.01 && abs(legend.minY - minimap.minY) < 0.01, "\(place): \(legend), \(minimap)")
        #expect(legend.height < 60, "\(place): \(legend)")
        let same = switch (model.hudRegions["app strip"], strip.1) {
        case (nil, nil): true
        case let (now?, was?): ViewportTests.same(now, was, 0.01)
        default: false
        }
        #expect(model.stripShown == strip.0 && same, "\(place): the strip \(String(describing: model.hudRegions["app strip"])), was \(String(describing: strip.1))")
    }

    @Test("the pages' insets stay at the HUD's floor as the widgets fold and open, and their observer is told nothing: in a 1440 × 900 Mac window, laid out, 158 at the bottom (the open legend's top, 683, would give 225), at the whole world, at an app filling the screen, the widgets folded, and back; on an iPhone 17 Pro upright, 152, the minimap's top 730, open or folded")
    func pageInsetsHeld() throws {
        func quiet(_ model: WorldModel, _ change: () throws -> Void) rethrows -> Bool {
            let told = HeaderLadderTests.Told()
            withObservationTracking {
                _ = model.pageInsets
            } onChange: {
                MainActor.assumeIsolated { told.value = true }
            }
            try change()
            return !told.value
        }
        #if os(macOS)
        let model = try Menu.model(Menu.mac)
        let laid = try Clearance.Laid(model)
        let open = try #require(model.hudRegions["legend"])
        #expect(open.minY == 683 && model.pageInsets.bottom == 158, "\(open), \(model.pageInsets)")
        let insets = model.pageInsets
        #expect(try quiet(model) {
            model.focus(on: Self.notes)
            try laid.settle { model.hudRegions["legend"] == Self.macFoldedLegend }
        })
        #expect(model.hudRegions["legend"] == Self.macFoldedLegend && model.pageInsets == insets, "\(model.pageInsets)")
        #expect(try quiet(model) {
            model.escape()
            try laid.settle { model.hudRegions["legend"] == open }
        })
        #expect(model.hudRegions["legend"] == open && model.pageInsets == insets, "\(model.pageInsets)")
        // The iPhone's compact HUD, from its regions.
        let phone = try Menu.model(Clearance.iPhone17Pro, compact: true)
        phone.safeArea = Clearance.iPhone17ProSafeArea
        phone.hudRegions = Clearance.iPhone17ProRegions
        #expect(phone.pageInsets.bottom == 152)
        let folded = try #require(Clearance.iPhone17ProRegions["legend"])
        #expect(quiet(phone) { phone.hudRegions["minimap"] = CGRect(x: 262, y: folded.minY, width: 130, height: folded.height) })
        #expect(phone.pageInsets.bottom == 152)
        _ = laid
        #else
        let phone = try Menu.model(Clearance.iPhone17Pro, compact: true)
        let laid = try Clearance.Laid(phone, compact: true, safeArea: Clearance.iPhone17ProSafeArea)
        #expect(abs((phone.hudRegions["minimap"]?.minY ?? 0) - 730) < 0.01 && phone.pageInsets.bottom == 152, "\(phone.pageInsets)")
        let insets = phone.pageInsets
        #expect(try quiet(phone) {
            phone.focus(on: Self.notes)
            try laid.settle { (phone.hudRegions["minimap"]?.height ?? 100) < 60 }
        })
        #expect((phone.hudRegions["minimap"]?.height ?? 100) < 60 && phone.pageInsets == insets, "\(phone.pageInsets)")
        #endif
    }

    @Test("FarCast's sheet flown to from an app filling the screen lands framed for the widgets as they open again: the flight sets off framed for the folded bars, the open widgets' reports inside the settle window send it on to the camera the sheet takes from the whole world; past the window nothing moves; Esc from the app frames the level it goes out to with the HUD's fixed insets, the bars folded or not")
    func sheetFromAnApp() throws {
        let clock = WorldModelTests.Clock()
        // Short cards: the sheet fits the measured free area and is centred
        // in it (`FarCastCameraTests.safeAreaReframes`), so its camera moves
        // with the bottom HUD's top.
        var heights = Menu.heights
        for role in ["technocore", "datasphere", "fatline", "shrike"] { heights["atlas/farcast-system/\(role)"] = 60 }
        let regions = FarCastCameraTests.macRegions
        let legend = try #require(regions["legend"]), minimap = try #require(regions["minimap"])
        // The Mac's folded bars at 1120 × 740: 44 tall on the open widgets'
        // foot, 724.
        let foldedLegend = CGRect(x: legend.minX, y: legend.maxY - 44, width: legend.width, height: 44)
        let foldedMinimap = CGRect(x: minimap.minX, y: minimap.maxY - 44, width: minimap.width, height: 44)

        let whole = try FarCastCameraTests.model(heights: heights, clock: clock)
        whole.toggleFarCast("atlas")
        let framed = whole.camera
        #expect(whole.bottomHUDTop == 523)

        let model = try FarCastCameraTests.model(heights: heights, clock: clock)
        let legendToken = UUID(), minimapToken = UUID()
        model.focus(on: Self.notes)
        #expect(model.appFillsScreen && Self.fold(model) == [false, false])
        clock.time += .seconds(1)
        model.report("legend", token: legendToken, frame: foldedLegend)
        model.report("minimap", token: minimapToken, frame: foldedMinimap)
        // The folded bars lie under the free area's foot, which is then the
        // bottom HUD's top.
        #expect(model.bottomHUDTop == model.bounds.free.maxY && model.bottomHUDTop == 590)

        model.toggleFarCast("atlas")
        #expect(!model.appFillsScreen && Self.fold(model) == [true, true] && model.restingLevel() == .farcast("atlas"))
        let early = model.camera
        #expect(early != framed && early == model.fitted(.farcast("atlas")), "\(early), \(framed)")

        // A layout pass later the open widgets report, inside the window.
        clock.time += .milliseconds(50)
        model.report("legend", token: legendToken, frame: legend)
        model.report("minimap", token: minimapToken, frame: minimap)
        let sent = try #require(model.flight)
        #expect(sent.path.to == model.camera && model.restingLevel() == .farcast("atlas"))
        #expect(abs(model.camera.scale - framed.scale) < 1e-9 && hypot(model.camera.center.x - framed.center.x, model.camera.center.y - framed.center.y) * framed.scale < 0.01, "\(model.camera), \(framed)")

        // Past the window nothing moves.
        clock.time += .milliseconds(600)
        let kept = model.camera
        model.report("legend", token: legendToken, frame: legend.offsetBy(dx: 0, dy: -40))
        #expect(model.camera == kept)
        model.report("legend", token: legendToken, frame: legend)

        // Esc from an app filling the screen: its repo, by the HUD's fixed
        // insets, whatever the bars.
        model.closeFarCast()
        model.focus(on: Self.notes)
        clock.time += .seconds(1)
        model.report("legend", token: legendToken, frame: foldedLegend)
        model.report("minimap", token: minimapToken, frame: foldedMinimap)
        model.escape()
        let level = try #require(model.restingLevel())
        let out = model.camera
        #expect(out == model.view(of: level), "\(level)")
        clock.time += .milliseconds(50)
        model.report("legend", token: legendToken, frame: legend)
        model.report("minimap", token: minimapToken, frame: minimap)
        #expect(model.camera == out && model.view(of: level) == out, "\(level)")
    }

    @Test("a live read that moves the app filling the screen from under the camera leaves the camera where it is (B130): the app no longer fills the screen, the widget opened for the visit is forgotten and both come back as the operator's choice has them, and their reports as they open, and the alerts' row's, a moment later, inside what would be the settle window, move nothing")
    func liveReadMovesTheApp() throws {
        let clock = WorldModelTests.Clock()
        let regions = FarCastCameraTests.macRegions
        let legend = try #require(regions["legend"]), minimap = try #require(regions["minimap"])
        let alerts = try #require(regions["alerts"])
        // The Mac's folded bars at 1120 × 740, as `sheetFromAnApp` has them.
        let foldedLegend = CGRect(x: legend.minX, y: legend.maxY - 44, width: legend.width, height: 44)
        let foldedMinimap = CGRect(x: minimap.minX, y: minimap.maxY - 44, width: minimap.width, height: 44)
        let wiki = "borealis/lab/wiki"

        let model = try FarCastCameraTests.model(clock: clock)
        let legendToken = UUID(), minimapToken = UUID(), alertsToken = UUID()
        model.focus(on: wiki)
        model.show(.app(wiki))
        clock.time += .seconds(1)
        model.report("legend", token: legendToken, frame: foldedLegend)
        model.report("minimap", token: minimapToken, frame: foldedMinimap)
        model.toggleWidget(.minimap)
        #expect(model.appFillsScreen && model.visitExpanded == [.minimap: true] && Self.fold(model) == [false, true])
        let camera = model.camera
        let before = try #require(model.view(of: .app(wiki)))
        #expect(model.rests(at: before) && model.restingLevel() == .app(wiki))

        // Four repos of three apps each added to atlas, which stands over
        // borealis: wiki's panel moves down the map.
        var grown = try Fixtures.world()
        let atlas = try #require(grown.instances.firstIndex { $0.id == "atlas" })
        for repo in ["more1", "more2", "more3", "more4"] {
            let apps = ["one", "two", "three"].map { Application(id: "atlas/\(repo)/\($0)", name: $0, role: "an app", state: .running) }
            grown.instances[atlas].groups.append(AppGroup(id: "atlas/\(repo)", namespace: repo, source: "github.com/example/\(repo)", apps: apps))
        }
        try grown.validate()
        model.update(world: grown)
        let moved = try #require(model.view(of: .app(wiki)))
        #expect(moved != before && !model.rests(at: moved), "\(moved), \(before)")
        #expect(model.camera == camera && model.flight == nil, "\(model.camera), not \(camera)")
        #expect(!model.appFillsScreen && model.visitExpanded.isEmpty && Self.fold(model) == [true, true])

        // The widgets report as they open 50 ms later, and the alerts' row
        // with them: nothing moves.
        clock.time += .milliseconds(50)
        model.report("legend", token: legendToken, frame: legend)
        model.report("minimap", token: minimapToken, frame: minimap)
        model.report("alerts", token: alertsToken, frame: alerts.offsetBy(dx: 0, dy: 4))
        #expect(model.camera == camera && model.flight == nil && !model.appFillsScreen, "\(model.camera), not \(camera)")
    }

    @Test("laid out in a 1440 × 900 Mac window, FarCast's sheet opened from an app filling the screen, its widgets folded, lands where the sheet opened from the whole world lands, the widgets open again",
        .enabled(if: LegendFilterTests.onTheMac, "a window lays the HUD out as the app does; an iOS test run renders it offscreen")
    )
    func sheetFromAnAppLaidOut() throws {
        #if os(macOS)
        let whole = try Menu.model(Menu.mac)
        let wholeLaid = try Clearance.Laid(whole)
        whole.toggleFarCast("atlas")
        try wholeLaid.settle(0.6)
        let framed = whole.camera
        #expect(whole.restingLevel() == .farcast("atlas"))

        let model = try Menu.model(Menu.mac)
        let laid = try Clearance.Laid(model)
        let open = try #require(model.hudRegions["legend"])
        model.focus(on: Self.notes)
        try laid.settle { model.hudRegions["legend"] == Self.macFoldedLegend }
        #expect(model.hudRegions["legend"] == Self.macFoldedLegend)
        model.toggleFarCast("atlas")
        try laid.settle(0.6) { model.hudRegions["legend"] == open }
        #expect(model.hudRegions["legend"] == open && model.restingLevel() == .farcast("atlas"))
        #expect(abs(model.camera.scale - framed.scale) < 1e-9 && hypot(model.camera.center.x - framed.center.x, model.camera.center.y - framed.center.y) * framed.scale < 0.01, "\(model.camera), \(framed)")
        _ = (wholeLaid, laid)
        #endif
    }

    @Test(
        "on the Mac, a click on the open minimap's fold button, 4 points outside the circle it draws, folds it and moves no camera, nor does a click at once on the map fading out; a click on the folded bar, on its words or near its end, opens it; a click on the legend's title row folds and opens it; at an app filling the screen, a click on the folded legend opens it for the visit; VoiceOver reads each with its state",
        .enabled(if: LegendFilterTests.onTheMac, "a window ordered in takes the clicks; an iOS test run has no window scene")
    )
    func clicks() throws {
        #if os(macOS)
        try HitTestTests.asAssistiveClient {
            let size = Menu.mac
            let model = try Menu.model(size)
            let clicks = HUDTargetTests.Clicks(WorldScreen(model: model, library: WallpaperLibrary(seed: 1, builtIn: nil)), size: size)
            defer { clicks.close() }
            clicks.settle(0.3)
            let home = model.camera
            let tree = HitTestTests.Tree(host: LegendFilterTests.Host(root: clicks.root, window: clicks.window))

            // The fold button, over the map's top right corner, clicked 4
            // points left of the circle it draws, 28 across: inside the
            // circle 40 across that takes its press, over the map.
            let region = try #require(model.hudRegions["minimap"])
            let button = try clicks.middle(in: region) { $0 == "Collapse minimap" }
            #expect(button.x > region.maxX - 40 && button.y < region.minY + 40, "\(button) in \(region)")
            try clicks.click(CGPoint(x: button.x - Minimap.foldSize / 2 - 4, y: button.y))
            clicks.wait { model.hudRegions["minimap"].map { $0.height < 60 } ?? false }
            // The map fades out as the bar fades in, and until it has gone it
            // takes a click: one on it at once, above where the bar stands,
            // moves no camera.
            let fading = CGPoint(x: region.midX, y: region.minY + 50)
            #expect(fading.y < region.maxY - 44 - 10 && fading.x < button.x - 30, "\(fading) in \(region)")
            try clicks.click(fading)
            clicks.settle(Self.faded)
            #expect(!model.widgetExpanded(.minimap) && model.camera == home && model.flight == nil, "\(model.camera)")
            #expect(tree.value(of: "Minimap") == "collapsed")

            // The folded bar: on its words, then near its trailing end.
            let bar = try #require(model.hudRegions["minimap"])
            for point in [CGPoint(x: bar.minX + 40, y: bar.midY), CGPoint(x: bar.maxX - 4, y: bar.midY)] {
                try clicks.click(point)
                clicks.wait { model.widgetExpanded(.minimap) && (model.hudRegions["minimap"]?.height ?? 0) > 100 }
                #expect(model.widgetExpanded(.minimap) && model.camera == home, "a click at \(point)")
                clicks.settle(Self.faded)
                model.toggleWidget(.minimap)
                clicks.wait { (model.hudRegions["minimap"]?.height ?? 100) < 60 }
                clicks.settle(Self.faded)
            }
            model.toggleWidget(.minimap)
            clicks.settle(Self.faded)

            // The legend's title row.
            let legend = try #require(model.hudRegions["legend"])
            try clicks.click(CGPoint(x: legend.minX + 60, y: legend.minY + 22))
            clicks.wait { (model.hudRegions["legend"]?.height ?? 100) < 60 }
            clicks.settle(Self.faded)
            #expect(!model.widgetExpanded(.legend) && model.expandedWidgets[.regular] == [.minimap] && model.camera == home)
            #expect(tree.value(of: "Connections") == "collapsed")
            let folded = try #require(model.hudRegions["legend"])
            try clicks.click(CGPoint(x: folded.minX + 60, y: folded.midY))
            clicks.wait { (model.hudRegions["legend"]?.height ?? 0) > 100 }
            clicks.settle(Self.faded)
            #expect(model.widgetExpanded(.legend) && model.camera == home)
            #expect(tree.value(of: "Connections") == "expanded")

            // At an app filling the screen: the folded legend opened for the
            // visit, the choice as it was.
            model.focus(on: Self.notes)
            clicks.wait { (model.hudRegions["legend"]?.height ?? 100) < 60 }
            clicks.settle(Self.faded)
            let bar2 = try #require(model.hudRegions["legend"])
            try clicks.click(CGPoint(x: bar2.minX + 60, y: bar2.midY))
            clicks.wait { (model.hudRegions["legend"]?.height ?? 0) > 100 }
            #expect(model.appFillsScreen && model.visitExpanded == [.legend: true] && model.expandedWidgets[.regular] == [.legend, .minimap])
        }
        #endif
    }
}
