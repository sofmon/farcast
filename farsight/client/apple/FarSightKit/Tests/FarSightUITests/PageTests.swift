import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures

/// An app's page: laid out at the panel's size and told the page insets,
/// whatever its level, the zoom or the title bar (`AppPanel.pageLayout`); a
/// sketch that reflows with the size it is laid out at (`PageSketch.plan`);
/// and the active app, at one to one, drawn with no title bar, corners or
/// border (`WorldModel.activeApp(at:)`).
@Suite("An app's page is laid out at the panel's size and only scaled")
struct PageTests {
    /// The first of the fixture's apps, in id order, whose page is of
    /// `kind`.
    static func seed(_ kind: PageSketch.Kind) throws -> String {
        let ids = try Fixtures.world().instances.flatMap(\.groups).flatMap(\.apps).map(\.id).sorted()
        return try #require(ids.first { PageSketch.kind(seed: $0) == kind }, "no app's page is \(kind)")
    }

    /// The iPhone 17 Pro upright, its HUD's regions as its simulator laid
    /// them out (`HUDClearanceTests.iPhone17ProRegions`) and its safe area:
    /// pages told something at the top and the bottom.
    static func phone() throws -> WorldModel {
        let model = try FarCastMenuTests.model(HUDClearanceTests.iPhone17Pro, compact: true)
        model.safeArea = HUDClearanceTests.iPhone17ProSafeArea
        model.hudRegions = HUDClearanceTests.iPhone17ProRegions
        return model
    }

    @Test("an app's page is laid out at the panel's size and told the page insets: full at 0.4, 0.7 and 1 and a still frame at 0.2, active or not, never at the size it is drawn or less the title bar; drawn with the bar shown and hidden it is the same page; laid out turned, it reflows")
    func pageLayout() throws {
        let model = try Self.phone()
        let insets = model.pageInsets
        try #require(insets.top > 100 && insets.bottom > 100, "\(insets)")
        let panel = model.metrics.panel
        let id = "atlas/home/notes"
        let world = try #require(model.geometry.apps[id])
        for (level, scale) in [(AppLevel.full, CGFloat(0.4)), (.full, 0.7), (.full, 1), (.still, 0.2)] {
            let drawn = CGRect(x: 30, y: 40, width: world.width * scale, height: world.height * scale)
            #expect(AppLevel(scale: scale, drawn: drawn.size, screenWidth: model.viewport.width) == level, "\(level) at \(scale)")
            var plans: [PageSketch.Plan] = []
            for active in [false, true] {
                let at = "\(level) at \(scale), active \(active)"
                let laid = AppPanel.pageLayout(level: level, drawn: drawn, scale: scale, panel: panel, insets: insets, isActive: active)
                #expect(laid.size == panel && laid.insets == insets, "\(at): \(laid)")
                // Not the size it is drawn at, nor the panel less the bar.
                if scale < 1 { #expect(laid.size != drawn.size, "\(at)") }
                #expect(laid.size != CGSize(width: panel.width, height: panel.height - AppPanel.titleBarHeight), "\(at)")
                plans.append(PageSketch.plan(seed: id, size: laid.size, insets: laid.insets))
            }
            #expect(plans[0] == plans[1], "\(level) at \(scale)")
        }

        // Drawn full at one to one with the title bar shown (not active)
        // and hidden (active), the page under the bar is the same, pixel
        // for pixel, 24 points in from the sides and the foot, clear of the
        // corners and the border, and from 8 points under the bar down;
        // where the bar is, it is not. Drawn by Core Graphics, so the two
        // drawings are compared as drawn whatever other suites drew first
        // (`WallpaperTests.renderByCoreGraphics`).
        let app = try #require(model.index.apps[id])
        let group = try #require(model.index.groupOfApp[id].flatMap { model.index.groups[$0] })
        func drawnPanel(active: Bool) throws -> (pixels: Pixels, width: Int, height: Int) {
            let view = AppPanel(
                app: app, group: group, rect: CGRect(origin: .zero, size: panel), scale: 1, isFocused: true, isLive: false,
                alert: nil, level: .full, panel: panel, pageInsets: insets, isActive: active, model: model
            )
            return try WallpaperTests.renderByCoreGraphics(view, size: panel)
        }
        let shown = try drawnPanel(active: false), hidden = try drawnPanel(active: true)
        let pixel = CGFloat(shown.width) / panel.width
        func differing(_ rect: CGRect) -> Int {
            var count = 0
            for y in Int(rect.minY * pixel)..<Int(rect.maxY * pixel) {
                for x in Int(rect.minX * pixel)..<Int(rect.maxX * pixel) where shown.pixels.rgb(x, y) != hidden.pixels.rgb(x, y) {
                    count += 1
                }
            }
            return count
        }
        let under = CGRect(x: 24, y: AppPanel.titleBarHeight + 8, width: panel.width - 48, height: panel.height - AppPanel.titleBarHeight - 32)
        #expect(differing(under) == 0, "the page under the bar moved")
        let bar = CGRect(x: 24, y: 0, width: panel.width - 48, height: AppPanel.titleBarHeight)
        #expect(differing(bar) > 1000, "the bar is not drawn over the page")
        // The page drawn is the one told the insets: its header band, from
        // its top edge, reaches 52 points under the top inset, and its
        // ground lies under that, above its content.
        let colour = { (y: CGFloat) in hidden.pixels.rgb(Int(600 * pixel), Int(y * pixel)) }
        #expect(colour(insets.top + 52 - 4) == colour(40) && colour(insets.top + 52 + 8) != colour(40), "the header band does not end 52 under the top inset")

        // Laid out turned, every kind of page reflows: on the reference
        // panel and on an upright phone's.
        for kind in PageSketch.Kind.allCases {
            let seed = try Self.seed(kind)
            for size in [panel, HUDClearanceTests.iPhone17Pro] {
                let turned = CGSize(width: size.height, height: size.width)
                #expect(PageSketch.plan(seed: seed, size: size, insets: insets) != PageSketch.plan(seed: seed, size: turned, insets: insets), "\(kind) at \(size)")
            }
        }
    }

    /// The first of the fixture's running apps that are not illustrative,
    /// in the world's order, whose page is of `kind`: a page drawn with no
    /// veil, in the page's own inks.
    static func running(_ kind: PageSketch.Kind, in model: WorldModel) throws -> Application {
        let apps = model.world.instances.flatMap(\.groups).flatMap(\.apps)
        return try #require(
            apps.first { $0.state == .running && !$0.isIllustrative && model.geometry.apps[$0.id] != nil && PageSketch.kind(seed: $0.id) == kind },
            "no running app's page is \(kind)"
        )
    }

    @Test("below one to one an app's page is only scaled: drawn full at 0.5 and as a still frame at 0.3 and 0.2, each kind of page has its header band, title pill and blocks where its plan at the panel's size, told the page insets, puts them, times the scale, and the page's ground everywhere else")
    func pageScaled() throws {
        let model = try Self.phone()
        let insets = model.pageInsets
        let panel = model.metrics.panel
        try #require(insets.top > 100 && insets.bottom > 100, "\(insets)")
        typealias Colour = (Double, Double, Double)
        func near(_ a: Colour, _ b: Colour, within: Double) -> Bool {
            max(abs(a.0 - b.0), abs(a.1 - b.1), abs(a.2 - b.2)) <= within
        }
        enum Ink { case ground, ink, strong, either }
        for kind in PageSketch.Kind.allCases {
            let app = try Self.running(kind, in: model)
            let group = try #require(model.index.groupOfApp[app.id].flatMap { model.index.groups[$0] })
            // The page as laid out at the panel's size, never at the size
            // it is drawn: what every scale must draw, scaled.
            let plan = PageSketch.plan(seed: app.id, size: panel, insets: insets)
            let content = PageSketch.content(size: panel, insets: insets)
            try #require(!plan.blocks.isEmpty, "\(kind)")
            let chart = plan.chart.first.flatMap { point in plan.blocks.firstIndex { $0.rect.contains(point) } }
            for (level, scale) in [(AppLevel.full, CGFloat(0.5)), (.still, 0.3), (.still, 0.2)] {
                let at = "\(kind) \(level) at \(scale)"
                let size = CGSize(width: panel.width * scale, height: panel.height * scale)
                #expect(AppLevel(scale: scale, drawn: size, screenWidth: model.viewport.width) == level, "\(at)")
                let view = AppPanel(
                    app: app, group: group, rect: CGRect(origin: .zero, size: size), scale: scale, isFocused: false, isLive: false,
                    alert: nil, level: level, panel: panel, pageInsets: insets, isActive: false, model: model
                )
                let image = try WallpaperTests.render(view, size: size)
                let pixel = CGFloat(image.width) / size.width
                // What the plan draws at a layout point: its ground, the
                // ink of its header band and plain blocks, the strong ink of
                // its title pill and strong blocks, or either ink in the
                // chart's block, which its line crosses; nil within 1.5
                // drawn points of an edge, where the drawing is smoothed,
                // and inside a rounded corner.
                let margin = 1.5 / scale
                func grown(_ rect: CGRect) -> CGRect { rect.insetBy(dx: -margin, dy: -margin) }
                func inner(_ rect: CGRect, radius: CGFloat) -> CGRect { rect.insetBy(dx: radius + margin, dy: radius + margin) }
                func ink(at q: CGPoint) -> Ink? {
                    if inner(plan.title, radius: 6).contains(q) { return .strong }
                    if inner(plan.header, radius: 0).contains(q), !grown(plan.title).contains(q) { return .ink }
                    for (i, block) in plan.blocks.enumerated() where inner(block.rect, radius: 10).contains(q) {
                        return i == chart ? .either : block.strong ? .strong : .ink
                    }
                    let edged = ([plan.header, plan.title] + plan.blocks.map(\.rect)).contains { grown($0).contains(q) }
                    return edged ? nil : .ground
                }
                // Drawn points left out: 20 points from the panel's edges
                // (its border and rounded corners); the full panel's title
                // bar, and the still frame's name tag, 6 points down and 20
                // tall; and the full panel's caption, at the foot of the
                // content box.
                let caption = CGRect(x: content.minX * scale - 2, y: content.maxY * scale - 32, width: content.width * scale + 4, height: 34)
                var seen: [Ink: [(CGPoint, Colour)]] = [:]
                for py in stride(from: 0, to: image.height, by: 3) {
                    for px in stride(from: 0, to: image.width, by: 3) {
                        let p = CGPoint(x: (CGFloat(px) + 0.5) / pixel, y: (CGFloat(py) + 0.5) / pixel)
                        guard p.x >= 20, p.y >= 20, p.x <= size.width - 20, p.y <= size.height - 20 else { continue }
                        if level == .full, p.y < AppPanel.titleBarHeight + 2 || caption.contains(p) { continue }
                        if level == .still, p.y < 30 { continue }
                        guard let expected = ink(at: CGPoint(x: p.x / scale, y: p.y / scale)) else { continue }
                        seen[expected, default: []].append((p, image.pixels.rgb(px, py)))
                    }
                }
                let ground = try #require(seen[.ground]?.first, "\(at): no ground seen").1
                #expect((seen[.ground]?.count ?? 0) > 50 && (seen[.ink]?.count ?? 0) > 50, "\(at): \(seen.mapValues(\.count))")
                // One ground, everywhere the plan has none.
                let off = seen[.ground, default: []].filter { !near($0.1, ground, within: 2.0 / 255) }
                #expect(off.isEmpty, "\(at): \(off.count) points of the ground drawn otherwise, first at \(off.first.map { "\($0.0)" } ?? "")")
                // One ink where the plan has its header band or a plain
                // block, another, the strong one, where it has its title or
                // a strong block, both unlike the ground; the chart's block
                // unlike the ground.
                for (tone, other) in [(Ink.ink, Ink.strong), (.strong, .ink)] {
                    let points = seen[tone, default: []]
                    guard let first = points.first?.1 else { continue }
                    let wrong = points.filter { !near($0.1, first, within: 2.0 / 255) || near($0.1, ground, within: 8.0 / 255) }
                    #expect(wrong.isEmpty, "\(at): \(wrong.count) of \(points.count) \(tone) points drawn otherwise, first at \(wrong.first.map { "\($0.0)" } ?? "")")
                    if let second = seen[other]?.first?.1 { #expect(!near(first, second, within: 8.0 / 255), "\(at)") }
                }
                let either = seen[.either, default: []].filter { near($0.1, ground, within: 8.0 / 255) }
                #expect(either.isEmpty, "\(at): \(either.count) points of the chart's block drawn as the ground")
            }
        }
    }

    @Test("a page's sketch fills its size inside its insets: on an upright phone, told the HUD's bands, the list has no sidebar and the tiles 2 columns; in a Mac window, a sidebar and 6 columns; every block in the content box; the header band from the page's top edge to 52 under the top inset, the title 20 in and 15 down; the dashboard's chart's line, stroked as it is drawn at a still frame's, a full page's and one to one's scale, its ends moved in by half its width and the points between in proportion, and its ink, as the page draws it, inside its block's sides")
    func sketches() throws {
        // The iPhone 17 Pro upright, its strip hidden: the top as its page
        // insets say (180), the bottom from the HUD's floor, the open
        // minimap's top, 730, to the foot, 874, and 8 (152). A Mac window
        // 1440 × 900: the alerts' foot, 111, and 8 (119); the HUD's floor,
        // 750, to the foot, and 8 (158).
        let cases: [(size: CGSize, insets: EdgeInsets, sidebar: Bool, columns: Int, across: Int)] = [
            (CGSize(width: 402, height: 874), EdgeInsets(top: 180, leading: 0, bottom: 152, trailing: 0), false, 2, 1),
            (CGSize(width: 1440, height: 900), EdgeInsets(top: 119, leading: 0, bottom: 158, trailing: 0), true, 6, 3),
        ]
        for (size, insets, sidebar, columns, across) in cases {
            let content = PageSketch.content(size: size, insets: insets)
            #expect(content == CGRect(x: 20, y: insets.top + 72, width: size.width - 40, height: size.height - insets.top - insets.bottom - 92), "\(size)")
            for kind in PageSketch.Kind.allCases {
                let at = "\(kind) at \(size)"
                let plan = PageSketch.plan(seed: try Self.seed(kind), size: size, insets: insets)
                #expect(plan.header == CGRect(x: 0, y: 0, width: size.width, height: insets.top + 52), "\(at)")
                #expect(plan.title == CGRect(x: 20, y: insets.top + 15, width: 160, height: 22), "\(at)")
                #expect(!plan.blocks.isEmpty, "\(at)")
                for block in plan.blocks {
                    #expect(content.insetBy(dx: -1e-9, dy: -1e-9).contains(block.rect), "\(at): \(block.rect) outside \(content)")
                }
                for point in plan.chart {
                    #expect(content.insetBy(dx: -1e-9, dy: -1e-9).contains(point), "\(at): \(point)")
                }
                let top = plan.blocks.filter { abs($0.rect.minY - content.minY) < 1e-9 }
                switch kind {
                case .tiles:
                    // As many columns as are 150 wide and 16 apart, at most
                    // six: 362 holds 2 (2 × 150 + 16 = 316, 3 need 482);
                    // 1400 holds 8, held to 6.
                    #expect(top.count == columns, "\(at): \(top.count) columns")
                    #expect(top.allSatisfy { $0.rect.width >= 150 }, "\(at)")
                    #expect(plan.chart.isEmpty, "\(at)")
                case .list:
                    // A sidebar only where the content is at least 600 wide.
                    let side = plan.blocks.contains { $0.rect == CGRect(x: content.minX, y: content.minY, width: 220, height: content.height) }
                    #expect(side == sidebar, "\(at): sidebar \(side)")
                    #expect(top.count == (sidebar ? 2 : 1), "\(at)")
                    #expect(plan.chart.isEmpty, "\(at)")
                case .dashboard:
                    // Cards across: three from 700 wide, two from 420, else
                    // one; a chart under them where 80 is left.
                    #expect(top.count == across, "\(at): \(top.count) across")
                    #expect(plan.chart.count == 13, "\(at)")
                    // The line's points run across the chart's block, side
                    // to side; drawn, stroked max(2, 6 × scale) wide, its
                    // ends are moved in by half that and the points between
                    // in proportion, so no part of the stroke reaches past
                    // the block's sides, the line's whole width inside.
                    let start = try #require(plan.chart.first), end = try #require(plan.chart.last)
                    let block = try #require(plan.blocks.first { $0.rect.contains(start) }).rect
                    for scale in [MapLevels.still, MapLevels.full, 1] {
                        let (points, width) = PageSketch.chartLine(plan.chart, scale: scale)
                        let first = try #require(points.first), last = try #require(points.last)
                        #expect(width == max(2, 6 * scale), "\(at) at \(scale)")
                        #expect(abs(first.x - width / 2 - block.minX * scale) < 1e-9 && abs(last.x + width / 2 - block.maxX * scale) < 1e-9, "\(at) at \(scale): from \(first.x) to \(last.x), \(width) wide, in \(block)")
                        #expect(points.allSatisfy { $0.y - width / 2 >= block.minY * scale && $0.y + width / 2 <= block.maxY * scale }, "\(at) at \(scale)")
                        // Each point as far along the drawn line, as a share
                        // of it from the first point to the last, as it lies
                        // along the plan's, and as high as the plan's, scaled.
                        let shares = zip(points, plan.chart).filter { point, planned in
                            abs((point.x - first.x) / (last.x - first.x) - (planned.x - start.x) / (end.x - start.x)) > 1e-9
                                || abs(point.y - planned.y * scale) > 1e-9
                        }
                        #expect(points.count == plan.chart.count && shares.isEmpty, "\(at) at \(scale): \(shares.count) points out of proportion, first \(String(describing: shares.first))")
                        // As the page draws it, at twice its size, over its
                        // ground: in the block's height, every pixel wholly
                        // past the block's sides is the ground, where nothing
                        // but the line could put ink, so none of the line's
                        // ink lies past them; and the line is drawn, its ink
                        // unlike the block's own over the block's middle half.
                        // The drawing is twice the page's size, its last
                        // column or row part page and part white where the
                        // page is not a whole number of half points; only
                        // the columns wholly on the page are read.
                        let page = CGSize(width: size.width * scale, height: size.height * scale)
                        let drawn = try WallpaperTests.renderByCoreGraphics(PageSketch(plan: plan, illustrative: false, scale: scale), size: page)
                        let pixel: CGFloat = 2
                        let columns = min(drawn.width, Int((page.width * pixel).rounded(.down)))
                        let left = block.minX * scale * pixel, right = block.maxX * scale * pixel
                        let rows = Int((block.minY * scale * pixel).rounded(.up))..<Int((block.maxY * scale * pixel).rounded(.down))
                        // The ground halfway between the page's edge and the
                        // block's left side, and the block's own colour a
                        // tenth of its height under its top, clear of the
                        // line, which swings 0.3 of its height from the middle.
                        let ground = drawn.pixels.rgb(Int(left / 2), (rows.lowerBound + rows.upperBound) / 2)
                        let fill = drawn.pixels.rgb(Int((left + right) / 2), Int((block.minY + block.height / 10) * scale * pixel))
                        var past: [(x: Int, y: Int)] = [], line = 0
                        for y in rows {
                            for x in 0..<columns where CGFloat(x + 1) <= left || CGFloat(x) >= right {
                                if NameKnockoutTests.differs(drawn.pixels.rgb(x, y), ground) { past.append((x, y)) }
                            }
                            for x in Int(left + (right - left) / 4)..<Int(right - (right - left) / 4) where NameKnockoutTests.differs(drawn.pixels.rgb(x, y), fill) {
                                line += 1
                            }
                        }
                        #expect(NameKnockoutTests.differs(fill, ground), "\(at) at \(scale): the block drawn as the ground")
                        #expect(past.isEmpty, "\(at) at \(scale): \(past.count) pixels of ink past the block's sides, from \(left) to \(right) at twice the size, first \(past.prefix(4))")
                        #expect(line > 20, "\(at) at \(scale): the line drawn in \(line) pixels over the block's middle half")
                    }
                }
            }
        }
        // A short content box has no chart, and one with no height nothing.
        let dashboard = try Self.seed(.dashboard)
        let short = PageSketch.plan(seed: dashboard, size: CGSize(width: 800, height: 400), insets: EdgeInsets(top: 100, leading: 0, bottom: 100, trailing: 0))
        #expect(short.chart.isEmpty && short.blocks.count == 3, "\(short.blocks.count) blocks")
        let none = PageSketch.plan(seed: dashboard, size: CGSize(width: 800, height: 280), insets: EdgeInsets(top: 100, leading: 0, bottom: 100, trailing: 0))
        #expect(none.blocks.isEmpty && none.chart.isEmpty)
    }

    @Test("every page lies inside its content box at every size the map lays it out at, panels being the screen's size: the smallest Mac window, phones upright and on their side, iPads either way, a Mac window and the reference size, told insets from none to more than the screen leaves; its blocks and its chart in the content box, and blocks wherever the box has room; in the smallest Mac window, under the regular HUD's bands, a box 91 points tall holds a row of tiles and the dashboard's cards cut to its height")
    func pagesInsideTheirContent() throws {
        let screens: [CGSize] = [
            WorldScreen.minimumWindow, CGSize(width: 402, height: 874), CGSize(width: 874, height: 402), CGSize(width: 393, height: 852),
            CGSize(width: 852, height: 393), CGSize(width: 320, height: 568), CGSize(width: 744, height: 1133), CGSize(width: 1133, height: 744),
            CGSize(width: 834, height: 1210), CGSize(width: 1210, height: 834), MapMetrics.reference.panel, CGSize(width: 1440, height: 900),
        ]
        // The HUD's bands as the layouts tell them, with none and more: the
        // short layout's 53 and 29, the regular's 119 and 158, the compact's
        // 180 and 152; and more at the foot, 225 and 313, as the open
        // widgets' tops on a Mac and an iPad would give, were the insets
        // still to follow them; the island's 62 a side.
        let tops: [CGFloat] = [0, 53, 119, 180, 250], bottoms: [CGFloat] = [0, 29, 152, 158, 225, 313], sides: [CGFloat] = [0, 62]
        var checked = 0, empty = 0
        for size in screens {
            for top in tops {
                for bottom in bottoms {
                    for side in sides {
                        let insets = EdgeInsets(top: top, leading: side, bottom: bottom, trailing: side)
                        let content = PageSketch.content(size: size, insets: insets)
                        let room = content.width > 0 && content.height > 0
                        for kind in PageSketch.Kind.allCases {
                            let at = "\(kind) at \(size), \(top), \(bottom), \(side)"
                            let plan = PageSketch.plan(seed: try Self.seed(kind), size: size, insets: insets)
                            for block in plan.blocks {
                                #expect(content.insetBy(dx: -1e-9, dy: -1e-9).contains(block.rect), "\(at): \(block.rect) outside \(content)")
                            }
                            for point in plan.chart {
                                #expect(content.insetBy(dx: -1e-9, dy: -1e-9).contains(point), "\(at): \(point)")
                            }
                            #expect(plan.blocks.isEmpty == !room, "\(at): \(plan.blocks.count) blocks in \(content)")
                            checked += 1
                            if !room { empty += 1 }
                        }
                    }
                }
            }
        }
        #expect(checked == screens.count * tops.count * bottoms.count * sides.count * 3 && empty > 0 && empty < checked / 2, "\(empty) of \(checked)")
        // The smallest Mac window under the regular HUD: 460 − 119 − 158 −
        // 92 = 91 points of content, 627 wide. Three tiles across, 198.3
        // wide, would be 148.8 tall: one row, held to 91; two of the
        // dashboard's cards, 120 tall, held to 91, and no chart.
        let insets = EdgeInsets(top: 119, leading: 0, bottom: 158, trailing: 0)
        let content = PageSketch.content(size: WorldScreen.minimumWindow, insets: insets)
        #expect(content.height == 91)
        let tiles = PageSketch.plan(seed: try Self.seed(.tiles), size: WorldScreen.minimumWindow, insets: insets)
        #expect(tiles.blocks.count == 3 && tiles.blocks.allSatisfy { $0.rect.height == 91 && $0.rect.minY == content.minY }, "\(tiles.blocks.map(\.rect))")
        let dashboard = PageSketch.plan(seed: try Self.seed(.dashboard), size: WorldScreen.minimumWindow, insets: insets)
        #expect(dashboard.blocks.count == 2 && dashboard.blocks.allSatisfy { $0.rect.height == 91 } && dashboard.chart.isEmpty, "\(dashboard.blocks.map(\.rect))")
    }

    @Test("the active app, the focused one at its view, at one to one, is drawn with no title bar and square corners; at one to one unfocused, or focused and framed at 0.5, it has its bar and its rounded corners; mid-flight to it, it is not active yet")
    func activeApp() throws {
        let screen = CGSize(width: 1120, height: 740)
        let model = WorldModel(world: try Fixtures.world())
        model.viewportChanged(to: screen)
        try #require(model.metrics.panel == screen)
        let id = "atlas/home/notes"
        let world = try #require(model.geometry.apps[id])
        model.focus(on: id)
        let start = try #require(model.flight).start
        #expect(model.activeApp(at: model.camera(at: start)) == nil, "active mid-flight")
        model.show(.app(id))
        #expect(model.activeApp(at: model.camera) == id)

        // What the map draws: whether notes's title bar is among its names;
        // the colour at its top-left corner, 1 point in; and inside, 30
        // points in each way, clear of a corner's 18-point radius and of the
        // border: the page's header band where no title bar is drawn, else
        // the bar, 32 points tall.
        func drawn() throws -> (bar: Bool, corner: (Double, Double, Double), inside: (Double, Double, Double)) {
            let seen = NameKnockoutTests.Seen()
            let image = try WallpaperTests.render(WorldViewport(model: model, wallpapers: []).overMapNames { seen.record($0) }, size: screen)
            let rect = model.camera.screen(world, in: screen)
            let bar = CGRect(x: rect.minX, y: rect.minY, width: rect.width, height: AppPanel.titleBarHeight)
            let pixel = CGFloat(image.width) / screen.width
            let at = { (dx: CGFloat, dy: CGFloat) in image.pixels.rgb(Int((rect.minX + dx) * pixel), Int((rect.minY + dy) * pixel)) }
            return (seen.frames.hard.contains { NameKnockoutTests.same($0, bar) }, at(1, 1), at(30, 30))
        }
        try #require(model.pageInsets.top + 52 > 31, "the header band ends above 30 points: \(model.pageInsets)")
        let active = try drawn()
        #expect(!active.bar, "the active app draws its title bar")
        // Square, with no border: its corner is the page's header band.
        #expect(active.corner == active.inside, "the corner \(active.corner), the band \(active.inside)")

        // Unfocused at the same camera: not active, so its bar is drawn and
        // its corner rounded, the map under it showing there.
        model.clearFocus()
        #expect(model.activeApp(at: model.camera) == nil)
        let resting = try drawn()
        #expect(resting.bar, "no title bar at one to one, unfocused")
        #expect(resting.corner != resting.inside, "the corner \(resting.corner) is drawn as the page")

        // Focused again and framed at 0.5, still full: it has its bar.
        model.focus(on: id)
        try RenderHarness.put(model, at: CGPoint(x: world.midX, y: world.midY), scale: 0.5)
        #expect(model.focus == id && model.activeApp(at: model.camera) == nil)
        #expect(AppLevel(scale: 0.5, drawn: CGSize(width: world.width * 0.5, height: world.height * 0.5), screenWidth: screen.width) == .full)
        #expect(try drawn().bar, "no title bar at 0.5")
    }
}
