import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures
#if os(macOS)
import AppKit
#endif

/// What an accessibility hit test finds where FarCast's open sheet, or ⌘K's
/// palette, lies over the map: the element the hosting view gives for a
/// point of the screen (`NSView.accessibilityHitTest`), what an assistive
/// client asks for at a point. On the Mac, in a test host that says it is
/// an assistive client; none of it is checked with VoiceOver running.
///
/// In this host SwiftUI answers a hit test with the first element, in the
/// order its accessibility tree lists them, the order VoiceOver is given,
/// whose frame holds the point, not the one drawn on top
/// (`readingOrderDecides`). An open sheet is listed right after its
/// instance's label, before the HUD and the rest of the map
/// (`FarCastSheetLayer`), so it wins a hit test at every point of its
/// ground, its element's frame, not its tail's, that it shares with
/// anything listed after it. Over the panels and the names under it
/// that is right (`sheet`); under the HUD it is not (`hudOverTheSheet`, a
/// known issue). The palette is modal for accessibility: while it is up
/// the map and the rest of the HUD are hidden from it (`palette`).
///
/// The tests are the Mac's: an iOS test run has no window scene to host
/// the screen in. They are declared on every platform, and skipped, with
/// that reason, off the Mac, so every run counts them.
@Suite("Accessibility hit tests over FarCast's sheet and ⌘K's palette")
struct HitTestTests {
    /// The sizes `sheet` opens atlas's menu at.
    static func size(_ window: LegendFilterTests.Window) -> CGSize {
        switch window {
        case .standard: FarCastMenuTests.mac
        case .fullScreen: CGSize(width: 1728, height: 1084)
        case .small: CGSize(width: 900, height: 600)
        case .smallest: WorldScreen.minimumWindow
        }
    }

    /// What lies under the palette in `palette`.
    nonisolated enum Beneath: CaseIterable, Sendable {
        /// atlas's menu, open at the whole world.
        case atlasSheet
        /// The map alone, at the whole world.
        case map
    }

    /// The windows `hudOverTheSheet` frames TechnoCore's card in.
    nonisolated enum Framed: CaseIterable, Sendable {
        /// The Mac's standard window, 1440 × 900: the sheet lies inside it.
        case standard
        /// The size the map's metrics are built for, 1120 × 740: the
        /// sheet, 40 points wider than its cards, spans the window.
        case reference
        /// The smallest Mac window, which the sheet spans too.
        case smallest
    }

    /// The size of a `Framed` window.
    static func size(_ framed: Framed) -> CGSize {
        switch framed {
        case .standard: FarCastMenuTests.mac
        case .reference: MapMetrics.reference.panel
        case .smallest: WorldScreen.minimumWindow
        }
    }

    @Test(
        "on the Mac, SwiftUI answers a hit test by reading order: an element read first is found where it lies under one drawn over it, and a hidden one is never found",
        .enabled(if: LegendFilterTests.onTheMac, "NSHostingView's accessibility tree; an iOS test run has no window scene")
    )
    func readingOrderDecides() throws {
        #if os(macOS)
        try Self.asAssistiveClient {
            // "top", 100 points square in the middle, is drawn over
            // "bottom", which fills the view.
            let plain = Self.probe(ZStack { Self.element("bottom"); Self.element("top").frame(width: 100, height: 100) })
            #expect(plain.order == ["top", "bottom"] && plain.found == "top", "\(plain)")
            // Read first, "bottom" is found under "top".
            let first = Self.probe(ZStack { Self.element("bottom").accessibilitySortPriority(1); Self.element("top").frame(width: 100, height: 100) })
            #expect(first.order == ["bottom", "top"] && first.found == "bottom", "\(first)")
            // Hidden, it is not read and not found.
            let hidden = Self.probe(ZStack {
                Self.element("bottom").accessibilitySortPriority(1).accessibilityHidden(true)
                Self.element("top").frame(width: 100, height: 100)
            })
            #expect(hidden.order == ["top"] && hidden.found == "top", "\(hidden)")
        }
        #endif
    }

    @Test(
        "on the Mac, with atlas's menu open at the whole world, a hit test on the sheet finds the card there, or the sheet itself on its ground and title row: never a panel, a group or a name under it",
        .enabled(if: LegendFilterTests.onTheMac, "NSHostingView's accessibility tree; an iOS test run has no window scene"),
        arguments: LegendFilterTests.Window.allCases
    )
    func sheet(window: LegendFilterTests.Window) throws {
        #if os(macOS)
        try Self.asAssistiveClient {
            let size = Self.size(window)
            let model = try FarCastMenuTests.model(size)
            model.show(.world)
            let camera = model.camera
            model.toggleFarCast("atlas")
            // Opening flies to the sheet's view; the whole world is shown
            // again for what follows.
            let flies = model.flight?.path.to == model.view(of: .farcast("atlas"))
            #expect(flies, "\(window): opening the menu flies elsewhere")
            model.show(.world)
            let stays = model.camera == camera && model.flight == nil
            #expect(stays, "\(window): the whole world is not where it was")
            let sheet = try #require(model.farcastSheet)
            let layout = FarCastSheetLayer.layout(
                sheet, camera: camera, viewport: size, screenWidth: size.width, metrics: model.metrics, header: try Self.header(model, "atlas", size: size),
                shift: model.farcastShift(at: camera), sides: model.cardSides
            )
            let tree = Tree(WorldScreen(model: model, library: WallpaperLibrary(seed: 1, builtIn: nil)), size: size)
            let unmoved = model.camera == camera
            #expect(unmoved, "\(window): the window moved the camera")
            let (container, cards) = try Self.sheetElements(tree, model, "atlas")
            let at = "\(window) at \(camera.scale)"

            // What the map draws under the sheet: the panels and the
            // groups' headers, on screen.
            let panels = model.appOrder.compactMap { app in model.geometry.apps[app.id].map { (app.id, camera.screen($0, in: size)) } }
            let headers = model.groupOrder.compactMap { group in model.geometry.groups[group.id].map { (group.id, camera.screen($0.header, in: size)) } }
            let under = { (p: CGPoint) in (panels + headers).filter { $0.1.contains(p) }.map(\.0) }

            // Each card's middle, below the title row where that lies over
            // its top padding at glance level: the card, never what lies
            // under it. At marker level the title row lies over no card.
            for role in FarCastSheet.order {
                let card = try #require(layout.cards[role])
                let top = max(card.minY, layout.title.maxY)
                try #require(top + 2 < card.maxY, "\(at): \(role)'s card lies under the title row")
                let p = CGPoint(x: card.midX, y: (top + card.maxY) / 2)
                let found = tree.hit(p), isCard = found === cards[role]
                #expect(isCard, "\(at): \(role)'s middle \(p), over \(under(p)), finds \(Tree.describe(found))")
            }
            // Where a card lies over a panel, below the title row, by more
            // than 4 points each way, the card. atlas's sheet, from the
            // content's top, holds TechnoCore's card from 44 to 259 units and
            // DataSphere's from 279 to 542, and a panel of its first row
            // stands from 0.14u, 126 in the standard window and 64.4 in the
            // smallest, to 1026 and 524.4: both lie over one.
            var over = 0
            for role in FarCastSheet.order {
                let card = try #require(layout.cards[role])
                for (app, panel) in panels {
                    let left = max(card.minX, panel.minX), right = min(card.maxX, panel.maxX)
                    let top = max(card.minY, panel.minY, layout.title.maxY), bottom = min(card.maxY, panel.maxY)
                    guard right - left > 4, bottom - top > 4 else { continue }
                    over += 1
                    let p = CGPoint(x: (left + right) / 2, y: (top + bottom) / 2)
                    let found = tree.hit(p), isCard = found === cards[role]
                    #expect(isCard, "\(at): \(role)'s card over \(app) at \(p) finds \(Tree.describe(found))")
                }
            }
            #expect(over >= 2, "\(at): the cards lie over \(over) panels")

            // Everywhere on the ground, on a grid of 30 points across its
            // longer side, 2 points in from its edge and 1.5 points clear
            // of a card's edge and the title row's foot, where the
            // elements' frames, rounded to the window's pixels, may differ:
            // in a card, the card; on the title row, the sheet, or the card
            // whose top it lies over; elsewhere the sheet.
            let ground = FarCastSheetLayer.ground(layout.ground, radius: layout.radius, tail: nil)
            let area = layout.ground.insetBy(dx: 2, dy: 2).intersection(CGRect(origin: .zero, size: size).insetBy(dx: 2, dy: 2))
            let step = max(layout.ground.width, layout.ground.height) / 30
            let edges = layout.cards.values.flatMap { [$0.minX, $0.maxX] }
            let rows = layout.cards.values.flatMap { [$0.minY, $0.maxY] } + [layout.title.maxY]
            var checked = 0, overMap = 0
            var wrong: [String] = []
            for y in stride(from: area.minY, through: area.maxY, by: step) {
                for x in stride(from: area.minX, through: area.maxX, by: step) {
                    let p = CGPoint(x: x, y: y)
                    guard ground.contains(p),
                          !edges.contains(where: { abs($0 - x) < 1.5 }),
                          !rows.contains(where: { abs($0 - y) < 1.5 }) else { continue }
                    let inCard = FarCastSheet.order.first { layout.cards[$0]?.contains(p) == true }
                    let found = tree.hit(p)
                    let fine: Bool
                    if layout.title.contains(p) {
                        fine = found === container || inCard.map { found === cards[$0] } == true
                    } else if let inCard {
                        fine = found === cards[inCard]
                    } else {
                        fine = found === container
                    }
                    checked += 1
                    if !under(p).isEmpty { overMap += 1 }
                    if !fine { wrong.append("\(p) over \(under(p)) finds \(Tree.describe(found))") }
                }
            }
            #expect(checked > 200 && overMap > 100, "\(at): \(checked) points on the ground, \(overMap) over a panel or a group's header")
            #expect(wrong.isEmpty, "\(at): \(wrong.count) of \(checked) points: \(wrong.prefix(6))")
        }
        #endif
    }

    @Test(
        "on the Mac, while ⌘K's palette is up the map and the rest of the HUD are hidden from accessibility: a hit test on each of its rows finds that row, over atlas's open sheet or the panels, and one on a grid over the window finds nothing under the palette",
        .enabled(if: LegendFilterTests.onTheMac, "NSHostingView's accessibility tree; an iOS test run has no window scene"),
        arguments: Beneath.allCases
    )
    func palette(beneath: Beneath) throws {
        #if os(macOS)
        try Self.asAssistiveClient {
            let size = FarCastMenuTests.mac
            // Over the sheet, atlas's pages 1000 points tall, so its cards
            // stand under the palette's rows: at the fixture's, under the
            // sheet's 44-unit title band, one row's middle lies over a card.
            let model = try FarCastMenuTests.model(size, heights: beneath == .atlasSheet ? FarCastMenuTests.tall : FarCastMenuTests.heights)
            model.show(.world)
            if beneath == .atlasSheet { model.toggleFarCast("atlas") }
            let camera = model.camera
            model.isPalettePresented = true
            let tree = Tree(WorldScreen(model: model, library: WallpaperLibrary(seed: 1, builtIn: nil)), size: size)
            let unmoved = model.camera == camera
            #expect(unmoved, "\(beneath): the window moved the camera")

            // The palette's elements: its search symbol, its field, a row
            // for each result, which the button says as its title and its
            // detail, and the head of each section, text that is no button.
            // Nothing else is read.
            let results = model.search("")
            let said = results.map { "\($0.title), \($0.detail)" }
            let elements = tree.elements
            let rows = said.compactMap { words in elements.first { Tree.label($0) == words } }
            let everyRow = rows.count == said.count && !said.isEmpty
            #expect(everyRow, "\(beneath): found \(rows.map { Tree.label($0) }) of \(said)")
            var sections: [String] = []
            for result in results where !result.section.isEmpty && sections.last != result.section { sections.append(result.section) }
            let heads = sections.compactMap { head in elements.first { Tree.label($0) == head } }
            let everyHead = heads.count == sections.count && sections.count >= 2
            #expect(everyHead, "\(beneath): found heads \(heads.map { Tree.label($0) }) of \(sections)")
            #expect(heads.allSatisfy { Tree.role($0) != NSAccessibility.Role.button.rawValue }, "\(beneath): \(heads.map { Tree.describe($0) })")
            let field = elements.filter { Tree.role($0) == NSAccessibility.Role.textField.rawValue }
            let symbol = elements.filter { Tree.role($0) == NSAccessibility.Role.image.rawValue && Tree.label($0) == "Search" }
            let one = field.count == 1 && symbol.count == 1
            #expect(one, "\(beneath): \(field.count) fields, \(symbol.count) search symbols")
            let palette = rows + heads + field + symbol
            let others = elements.filter { element in !palette.contains { $0 === element } }.map { Tree.describe($0) }
            #expect(others.isEmpty, "\(beneath): \(others.count) more elements are read: \(others.prefix(8))")

            // Each row's middle finds the row, never what lies under it; and
            // where a row lies over one of the sheet's cards, so does a
            // point of it over the card's middle.
            let sheet = model.farcastSheet.map {
                FarCastSheetLayer.layout(
                    $0, camera: camera, viewport: size, screenWidth: size.width, metrics: model.metrics, header: nil, shift: model.farcastShift(at: camera),
                    sides: model.cardSides
                )
            }
            let panels = model.appOrder.compactMap { app in model.geometry.apps[app.id].map { camera.screen($0, in: size) } }
            var overCards = 0, overPanels = 0
            for row in rows {
                let middle = tree.viewport(Tree.frame(row))
                var points = [CGPoint(x: middle.midX, y: middle.midY)]
                if let card = sheet?.cards.values.first(where: { $0.minY < middle.midY && middle.midY < $0.maxY && middle.minX < $0.midX && $0.midX < middle.maxX }) {
                    points.append(CGPoint(x: card.midX, y: middle.midY))
                    overCards += 1
                }
                if panels.contains(where: { $0.contains(points[0]) }) { overPanels += 1 }
                for p in points {
                    let found = tree.hit(p)
                    let isRow = found === row
                    #expect(isRow, "\(beneath): the row '\(Tree.label(row))' at \(p) finds \(Tree.describe(found))")
                }
            }
            switch beneath {
            case .atlasSheet: #expect(overCards >= 2, "\(overCards) rows lie over atlas's cards")
            case .map: #expect(overPanels >= 2, "\(overPanels) rows' middles lie over a panel")
            }

            // Anywhere in the window, 40 points apart: the palette, or
            // nothing but the hosting view.
            var wrong: [String] = []
            for y in stride(from: 10, to: size.height, by: 40) {
                for x in stride(from: 10, to: size.width, by: 40) {
                    let found = tree.hit(CGPoint(x: x, y: y))
                    guard let found, found !== tree.host.root, !palette.contains(where: { $0 === found }) else { continue }
                    wrong.append("(\(x), \(y)) finds \(Tree.describe(found))")
                }
            }
            #expect(wrong.isEmpty, "\(beneath): \(wrong.count) points: \(wrong.prefix(6))")
        }
        #endif
    }

    @Test(
        "known issues, on the Mac: with atlas's open sheet framed on TechnoCore's card, its header row lowered below the top HUD's foot, a hit test on each alert of the alerts' row, on the World button and on Jump to… finds it, above the sheet's ground; on the minimap and on its fold button, over the ground, it finds the sheet, which is read before them; with DataSphere's card framed, TechnoCore's card lies under the alerts' row, and a hit test on each alert finds the sheet too; in a window the sheet lies inside and in two it spans",
        .enabled(if: LegendFilterTests.onTheMac, "NSHostingView's accessibility tree; an iOS test run has no window scene"),
        arguments: Framed.allCases
    )
    func hudOverTheSheet(framed: Framed) throws {
        #if os(macOS)
        try Self.asAssistiveClient {
            let size = Self.size(framed)
            let model = try FarCastMenuTests.model(size)
            model.toggleFarCast("atlas")
            model.frameCard(.kernel)
            model.show(.card(try #require(model.farcastCards[.kernel]?.appID)))
            let camera = model.camera
            let sheet = try #require(model.farcastSheet)
            let layout = FarCastSheetLayer.layout(
                sheet, camera: camera, viewport: size, screenWidth: size.width, metrics: model.metrics, header: try Self.header(model, "atlas", size: size),
                shift: model.farcastShift(at: camera), sides: model.cardSides
            )
            let tree = Tree(WorldScreen(model: model, library: WallpaperLibrary(seed: 1, builtIn: nil)), size: size)
            let unmoved = model.camera == camera
            #expect(unmoved, "\(framed): the window moved the camera")
            // Framed at one to one where none of the HUD was recorded, so
            // under the free area's top, 84: placed 8 under it, TechnoCore's
            // card would have its header row's foot on screen behind the
            // HUD, so the camera is lowered until the row's top is 12 under
            // it, 96. The row, about 42 tall, its 8-point hang, the title
            // band's 44 and the sheet's depth put TechnoCore's card, 215
            // units, from about 205; DataSphere's 20 under it, 263 tall, to
            // about 705; FatLine's, 196, from about 725; Shrike's, 169, from
            // about 940. The sheet draws its cards inside the screen grown
            // by 60: all four in 900 + 60, the first three in 740 + 60 and
            // the first two in 460 + 60.
            let row = try #require(model.farcastHeaderRow(at: camera))
            #expect(abs(row.lowerBound - 96) <= 0.5, "\(framed): the row \(row)")
            let drawn = FarCastSheet.order.filter { layout.cards[$0]?.intersects(FarCastSheetLayer.screen(size)) == true }
            let expected: [SystemRole] = switch framed {
            case .standard: FarCastSheet.order
            case .reference: [.kernel, .storage, .boundary]
            case .smallest: [.kernel, .storage]
            }
            #expect(drawn == expected, "\(framed): \(drawn)")
            let (container, cards) = try Self.sheetElements(tree, model, "atlas", drawn: drawn)
            let elements = tree.elements
            let find = { (name: String) throws -> AnyObject in
                try #require(elements.first { Tree.label($0) == name }, "\(framed): no element is labelled '\(name)'")
            }
            // The alerts' row, an element an alert, each labelled with its
            // title, in the world's order; then World, Jump to…, the
            // minimap and its fold button.
            let titles = model.world.alerts.map { Display.message($0.title) }
            try #require(!titles.isEmpty)
            let alerts = try titles.map(find)
            let hud = try alerts + ["World", "Jump to…", "Minimap", "Collapse minimap"].map(find)
            // Each element's point: in the middle across, 3 points above its
            // foot.
            let point = { (element: AnyObject) -> CGPoint in
                let at = tree.viewport(Tree.frame(element))
                return CGPoint(x: at.midX, y: at.maxY - 3)
            }

            // The sheet's element's frame is its ground's, to the window's
            // pixels, never its tail's, which rises from the ground's top to
            // its button.
            let tail = try #require(layout.tail, "\(framed): the sheet has no tail")
            let frame = tree.viewport(Tree.frame(container)), ground = layout.ground
            let groundFrame = abs(frame.minX - ground.minX) <= 1 && abs(frame.minY - ground.minY) <= 1
                && abs(frame.maxX - ground.maxX) <= 1 && abs(frame.maxY - ground.maxY) <= 1
            #expect(groundFrame, "\(framed): the sheet's element's frame \(frame), its ground \(ground), its tail's apex \(tail.apex)")

            // The issue is pinned as it stands, not recorded with
            // withKnownIssue: ./check.sh counts each run's tests from its
            // "Test run with N tests" line, and a run's "with N known issues"
            // there, on the Mac alone, would make the Mac's count differ
            // from the iOS simulator's. A change that makes the HUD found
            // where it lies over the sheet fails this test, which is then
            // turned round to expect the HUD.
            let drawnGround = FarCastSheetLayer.ground(ground, radius: layout.radius, tail: nil)
            var over: [String] = []
            for element in hud {
                // Where its point is drawn over the sheet's ground, today the
                // sheet, or a card of it, is found there, not the HUD's
                // element; off the ground, the element.
                let p = point(element)
                let found = tree.hit(p)
                if drawnGround.contains(p) {
                    over.append(Tree.label(element))
                    let isSheet = found === container || cards.values.contains { $0 === found }
                    #expect(isSheet, "\(framed): \(Tree.label(element)) at \(p) finds \(Tree.describe(found)), not the sheet: has the known issue gone?")
                } else {
                    let isElement = found === element
                    #expect(isElement, "\(framed): \(Tree.label(element)) at \(p), off the sheet's ground, finds \(Tree.describe(found))")
                }
            }
            // The alerts' row, World and Jump to… stand above the header
            // row, lowered to 96, and so above the ground under it. The
            // sheet, 40 points wider than its card, which is the window's
            // width, spans all three windows, 20 points past each side: in
            // the 1440-point window from -20 to 1460, so it holds the
            // minimap's point, 1299 across (the minimap 250 wide, 16 in from
            // the right), and its fold button's, about 1404, in the
            // minimap's top right corner. The minimap and its fold button
            // lie over the sheet in all three.
            #expect(alerts.allSatisfy { point($0).y < row.lowerBound }, "\(framed): \(alerts.map(point)), the row from \(row.lowerBound)")
            #expect(over == ["Minimap", "Collapse minimap"], "\(framed): \(over) lie over the sheet's ground \(ground)")

            // A later card framed: DataSphere's, its top 8 points under the
            // foot, 92, with TechnoCore's card above it, under the alerts'
            // row. Each alert there lies over the sheet's ground and finds
            // the sheet: pinned as it stands, as above.
            model.show(.card(try #require(model.farcastCards[.storage]?.appID)))
            tree.host.settle()
            let later = model.camera
            let laterLayout = FarCastSheetLayer.layout(
                sheet, camera: later, viewport: size, screenWidth: size.width, metrics: model.metrics, header: try Self.header(model, "atlas", size: size),
                shift: model.farcastShift(at: later), sides: model.cardSides
            )
            let storage = try #require(laterLayout.cards[.storage])
            #expect(abs(storage.minY - 92) <= 0.5, "\(framed): DataSphere's card \(storage)")
            let (laterContainer, laterCards) = try Self.sheetElements(
                tree, model, "atlas", drawn: FarCastSheet.order.filter { laterLayout.cards[$0]?.intersects(FarCastSheetLayer.screen(size)) == true }
            )
            let laterGround = FarCastSheetLayer.ground(laterLayout.ground, radius: laterLayout.radius, tail: nil)
            for alert in try titles.map(find) {
                let p = point(alert)
                try #require(laterGround.contains(p), "\(framed): \(Tree.label(alert)) at \(p) is off the sheet's ground \(laterLayout.ground)")
                let found = tree.hit(p)
                let isSheet = found === laterContainer || laterCards.values.contains { $0 === found }
                #expect(isSheet, "\(framed): \(Tree.label(alert)) at \(p) finds \(Tree.describe(found)), not the sheet: has the known issue gone?")
            }
        }
        #endif
    }
}

extension HitTestTests {
    /// Where `instance`'s chip and FarCast button are drawn, as the sheet
    /// reads them (`FarCastSheetLayer.rows`).
    static func header(_ model: WorldModel, _ instance: String, size: CGSize) throws -> FarCastSheetLayer.HeaderRow {
        let published = HeaderLadderTests.Published()
        _ = try WallpaperTests.render(
            WorldViewport(model: model, wallpapers: []).overlayPreferenceValue(HeaderFrames.self) { frames in
                GeometryReader { proxy in published.record(frames, in: proxy) }
            },
            size: size
        )
        let chip = published.frames.first { $0.instance == instance && $0.part == .chip }
        let button = published.frames.first { $0.instance == instance && $0.part == .button }
        return FarCastSheetLayer.HeaderRow(chip: chip?.rect, button: button?.rect, anchorWidth: button?.anchorWidth ?? 0)
    }
}

#if os(macOS)
extension HitTestTests {
    /// Says the test is an assistive client while `body` runs, as VoiceOver
    /// does, through the application's AXEnhancedUserInterface attribute, so
    /// AppKit builds SwiftUI's accessibility tree, and says it no longer is
    /// when it ends (as `ArrivalTests.arrivalElements`).
    static func asAssistiveClient(_ body: () throws -> Void) throws {
        let app = NSApplication.shared
        let key = "accessibilityEnhancedUserInterface"
        try #require(
            app.responds(to: Selector(("setAccessibilityEnhancedUserInterface:"))),
            "AppKit no longer takes AXEnhancedUserInterface here; check the hit tests with VoiceOver instead"
        )
        let was = (app.value(forKey: key) as? Bool) ?? false
        app.setValue(true, forKey: key)
        defer { app.setValue(was, forKey: key) }
        try body()
    }

    /// An element labelled `name`, a button.
    static func element(_ name: String) -> some View {
        Color.clear.accessibilityElement().accessibilityLabel(name).accessibilityAddTraits(.isButton)
    }

    /// What a hit test at the middle of `view`, hosted 400 points square,
    /// finds, and the order its elements are read in.
    static func probe(_ view: some View) -> (found: String?, order: [String]) {
        let tree = Tree(view.frame(width: 400, height: 400), size: CGSize(width: 400, height: 400))
        return (tree.hit(CGPoint(x: 200, y: 200)).map { Tree.label($0) }, Tree.children(tree.host.root).map { Tree.label($0) })
    }

    /// `instance`'s open sheet among the hosting view's elements, by its
    /// title row's words, and its cards, each by its name: those `drawn`,
    /// and no other.
    static func sheetElements(
        _ tree: Tree, _ model: WorldModel, _ instance: String, drawn: [SystemRole] = FarCastSheet.order
    ) throws -> (container: AnyObject, cards: [SystemRole: AnyObject]) {
        let words = FarCastSheetLayer.titleWords(
            glance: model.glances[instance], instance: model.world.instances.first { $0.id == instance },
            source: model.world.source, name: instance
        )
        let top = Tree.children(tree.host.root)
        let container = try #require(top.first { Tree.label($0) == words }, "no element is labelled '\(words)' among \(top.map(Tree.label))")
        var cards: [SystemRole: AnyObject] = [:]
        for role in FarCastSheet.order {
            cards[role] = Tree.children(container).first { Tree.label($0).hasPrefix(SystemGlance.name(role) + ", ") }
        }
        try #require(Set(cards.keys) == Set(drawn), "\(Tree.children(container).map(Tree.label))")
        return (container, cards)
    }

    /// A view hosted in a window, settled, and its accessibility tree as an
    /// assistive client reads it. AppKit gives an element's frame, and takes
    /// a hit test's point, in screen coordinates, from the bottom left, y
    /// up; the view fills the hosting view, whose coordinates run from the
    /// top left, so a point of the view is mapped through the hosting
    /// view's and the window's conversions.
    struct Tree {
        let host: LegendFilterTests.Host

        init(_ view: some View, size: CGSize) {
            host = LegendFilterTests.Host(view, size: size)
            host.settle()
        }

        /// The tree of a view already hosted.
        init(host: LegendFilterTests.Host) {
            self.host = host
        }

        /// The value of the one button labelled `name`; nil where there is
        /// no such button, or more than one.
        func value(of name: String) -> String? {
            let found = elements.filter { Self.label($0) == name && Self.role($0) == NSAccessibility.Role.button.rawValue }
            guard found.count == 1 else { return nil }
            return found[0].value(forKey: "accessibilityValue") as? String
        }

        static func children(_ element: AnyObject) -> [AnyObject] {
            (element.value(forKey: "accessibilityChildren") as? [AnyObject]) ?? []
        }

        static func label(_ element: AnyObject) -> String {
            (element.value(forKey: "accessibilityLabel") as? String) ?? ""
        }

        static func role(_ element: AnyObject) -> String {
            (element.value(forKey: "accessibilityRole") as? String) ?? ""
        }

        /// The element's frame, on the screen.
        static func frame(_ element: AnyObject) -> CGRect {
            (element.value(forKey: "accessibilityFrame") as? NSValue)?.rectValue ?? .null
        }

        static func describe(_ element: AnyObject?) -> String {
            guard let element else { return "nothing" }
            return "\(role(element)) '\(label(element).prefix(60))'"
        }

        /// Every element under the hosting view, depth first.
        var elements: [AnyObject] {
            var all: [AnyObject] = []
            func walk(_ element: AnyObject, depth: Int) {
                guard depth < 16 else { return }
                for child in Self.children(element) {
                    all.append(child)
                    walk(child, depth: depth + 1)
                }
            }
            walk(host.root, depth: 0)
            return all
        }

        /// A frame on the screen, in the view's points.
        func viewport(_ frame: CGRect) -> CGRect {
            host.root.convert(host.window.convertFromScreen(frame), from: nil)
        }

        /// What a hit test at `point` of the view finds.
        func hit(_ point: CGPoint) -> AnyObject? {
            let screen = host.window.convertToScreen(host.root.convert(CGRect(origin: point, size: .zero), to: nil))
            return hit(screen: NSPoint(x: screen.midX, y: screen.midY))
        }

        /// What a hit test at `point` of the screen finds.
        func hit(screen point: NSPoint) -> AnyObject? {
            host.root.accessibilityHitTest(point) as AnyObject?
        }
    }
}
#endif
