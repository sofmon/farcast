import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures
#if os(macOS)
import AppKit
#endif

/// FarCast's cards as the sheet draws them (the spec's §14.3 and §14.4):
/// the full card an app panel the screen's width, its title bar and its page
/// laid out at that width with the side safe areas beside it and drawn whole
/// at the camera's scale, never cut; what VoiceOver and Copy say of it, its
/// glance, its level and its border.
@Suite("FarCast's cards")
struct FarCastCardTests {
    /// The widths a card is laid out at here, with the side safe areas
    /// beside it: an upright iPhone 17 Pro's, the same phone on its side,
    /// its Dynamic Island's 62 points a side, and a Mac window's.
    static let widths: [(width: CGFloat, sides: EdgeInsets)] = [
        (402, EdgeInsets()), (874, EdgeInsets(top: 0, leading: 62, bottom: 0, trailing: 62)), (1440, EdgeInsets()),
    ]

    /// The fixture's two instances, then every preset.
    static func worlds() throws -> [(name: String, model: WorldModel, instances: [String])] {
        let fixture = try Fixtures.world()
        return [("fixture", FarCastSummaryTests.model(fixture), fixture.instances.map(\.id))]
            + (try Presets.all()).map { ($0.name, FarCastSummaryTests.model($0.world), [Presets.instance]) }
    }

    /// The components of `instance`, in the cards' order.
    static func components(_ model: WorldModel, _ instance: String) throws -> [(app: Application, component: SystemGlance.Component)] {
        let glance = SystemGlance(instanceID: instance, world: model.world, index: model.index)
        return try SystemGlance.order.map { role in
            let component = try #require(glance.component(role))
            let id = try #require(component.appID, "\(instance) has no \(role)")
            return (try #require(model.index.apps[id]), component)
        }
    }

    /// `role`'s component of `instance` and its app.
    static func card(_ model: WorldModel, _ instance: String, _ role: SystemRole) throws -> (app: Application, component: SystemGlance.Component) {
        let found = try components(model, instance).first { $0.component.role == role }
        return try #require(found, "\(instance) has no \(role)")
    }

    /// The fixture with a third app in borealis's lab, so borealis is wide
    /// enough to reach under atlas's sheet.
    static func widened() throws -> World {
        var world = try Fixtures.world()
        let i = try #require(world.instances.firstIndex { $0.id == "borealis" })
        let g = try #require(world.instances[i].groups.firstIndex { $0.id == "borealis/lab" })
        world.instances[i].groups[g].apps.append(Application(id: "borealis/lab/archive", name: "archive", role: "an archive", state: .running))
        try world.validate()
        return world
    }

    @Test("a card's height is its content's: its 32-point title bar over its page laid out at its width with its sides, to a card's size, the same twice, and never shorter where the card is narrower; for every component of the fixture and every preset, at 402, at 874 with the island's 62 a side, and at 1440")
    func pageFits() throws {
        var measured = 0
        for (name, model, instances) in try Self.worlds() {
            for instance in instances {
                let preset = name == "fixture" ? "fixture \(instance)" : name
                for (app, component) in try Self.components(model, instance) {
                    let card = "\(preset)/\(SystemGlance.name(component.role))"
                    let summary = SystemSummary(app: app, model: model, palette: .standard)
                    var heights: [CGFloat] = []
                    for (width, sides) in Self.widths {
                        let height = FarCastCard.height(app: app, model: model, palette: .standard, width: width, sides: sides)
                        // The page alone, measured apart, under the bar.
                        let page = FarCastCard.idealHeight(
                            FarCastCardPage(summary: summary, component: component, width: width, sides: sides).environment(\.palette, .standard), width: width
                        )
                        // Finite and of a card's size: a spacer that took the
                        // unbounded height it was offered would show here.
                        #expect(height.isFinite && height > AppPanel.titleBarHeight + 60 && height < 2000, "\(card) at \(width): \(height)")
                        #expect(abs(height - (AppPanel.titleBarHeight + page)) <= 0.5, "\(card) at \(width): \(height), its page \(page)")
                        #expect(FarCastCard.height(app: app, model: model, palette: .standard, width: width, sides: sides) == height, "\(card) at \(width)")
                        heights.append(height)
                        measured += 1
                    }
                    // Narrower, its figures and notes stand in fewer columns.
                    #expect(zip(heights, heights.dropFirst()).allSatisfy { $0 >= $1 - 0.5 }, "\(card): \(heights)")
                }
            }
        }
        #expect(measured == 3 * (8 + 4 * (try Presets.all()).count))
    }

    @Test("a card's figures stand in balanced rows of columns at least 150 points wide, from one to six, so no row holds fewer than the others but by one; its notes in columns at least 300 points wide, from one to three; the content width is the card's less its padding")
    func responsiveColumns() {
        typealias Page = FarCastCardPage
        // The content widths: 402 − 2 × 24, 874 − 2 × 78 (the island's 62 a
        // side and 16), 874 − 2 × 24, and 1440 − 2 × 24.
        let content = { (width: CGFloat, sides: EdgeInsets) in width - Page.padding(sides: sides).leading - Page.padding(sides: sides).trailing }
        let island = EdgeInsets(top: 0, leading: 62, bottom: 0, trailing: 62)
        #expect(content(402, EdgeInsets()) == 354 && content(874, island) == 718 && content(874, EdgeInsets()) == 826 && content(1440, EdgeInsets()) == 1392)
        // Six figures: three rows of two on an upright phone, two rows of
        // three on its side, one row of six in a Mac window.
        #expect(Page.figureColumns(width: 354, count: 6) == 2)
        #expect(Page.figureColumns(width: 1392, count: 6) == 6)
        #expect(Page.figureColumns(width: 718, count: 6) == 3)
        // Five fit in 826, so six take two rows, balanced at three.
        #expect(Page.figureColumns(width: 826, count: 6) == 3)
        #expect(Page.figureColumns(width: 354, count: 4) == 2)
        #expect(Page.figureColumns(width: 1392, count: 4) == 4)
        #expect(Page.noteColumns(width: 354) == 1)
        #expect(Page.noteColumns(width: 718) == 2)
        #expect(Page.noteColumns(width: 1392) == 3)
        // Every width and count: as few rows as columns that fit allow, the
        // figures spread so the rows differ by at most one, and every
        // column at least 150 wide where there is more than one.
        for width in stride(from: CGFloat(100), through: 2000, by: 7) {
            let fit = min(max(Int(((width + 14) / 164).rounded(.down)), 1), 6)
            for count in 1...12 {
                let columns = Page.figureColumns(width: width, count: count)
                let rows = (count + columns - 1) / columns
                #expect(columns >= 1 && columns <= fit, "\(width), \(count): \(columns)")
                #expect(rows == (count + fit - 1) / fit, "\(width), \(count): \(rows) rows")
                #expect(columns == 1 || (count + columns - 2) / (columns - 1) > rows, "\(width), \(count): \(columns) is not the fewest for \(rows) rows")
                #expect(columns == 1 || EqualColumns.columnWidth(width, count: columns, spacing: 14) >= 150, "\(width), \(count)")
            }
            let notes = Page.noteColumns(width: width)
            #expect(notes >= 1 && notes <= 3 && (notes == 1 || EqualColumns.columnWidth(width, count: notes, spacing: 28) >= 300), "\(width): \(notes)")
            #expect(notes == 3 || EqualColumns.columnWidth(width, count: notes + 1, spacing: 28) < 300, "\(width): \(notes)")
        }
    }

    @Test("a card spans the screen, so its page and its title bar are padded by the side safe areas: at 874 with the island's 62 a side the page's padding is 78 and the bar's 74; at 402 with none, 24 and 12")
    func sidePadding() {
        let island = EdgeInsets(top: 0, leading: 62, bottom: 0, trailing: 62)
        let page = FarCastCardPage.padding(sides: island), bar = FarCastCardContent.barPadding(sides: island)
        #expect(page.leading == 78 && page.trailing == 78 && page.top == 16 && page.bottom == 20)
        #expect(bar.leading == 74 && bar.trailing == 74)
        let plain = FarCastCardPage.padding(sides: EdgeInsets()), none = FarCastCardContent.barPadding(sides: EdgeInsets())
        #expect(plain.leading == 24 && plain.trailing == 24 && none.leading == 12 && none.trailing == 12)
        // Each side its own: the island on the leading side alone, and a
        // small inset under the least padding.
        let one = EdgeInsets(top: 0, leading: 62, bottom: 0, trailing: 4)
        #expect(FarCastCardPage.padding(sides: one).leading == 78 && FarCastCardPage.padding(sides: one).trailing == 24)
        #expect(FarCastCardContent.barPadding(sides: one) == (74, 16))
        // A card's title bar is an app's.
        #expect(FarCastSheet.cardTitleBar == AppPanel.titleBarHeight)
    }

    @Test("the sheet's title row is its 44-unit title band: at scale 0.4 17.6 points tall, its words drawn, its type 11 points (half the band, at least 11), its padding 8 (20 units, at least 6), its foot on TechnoCore's drawn top; at 0.3 13.2 points, under 14, its words not drawn; at 1 44 points, its type 22 and its padding 20; and padded at each end by the device's safe area there at the camera's scale, as a card is in its own points")
    func titleRow() throws {
        // With no safe area, the sheet's inset on screen at each end; with
        // the island's 62 at the leading end and 4 at the trailing one,
        // those at the scale on top: at 0.4, 8 + 62 × 0.4 = 32.8 and
        // 8 + 4 × 0.4 = 9.6; at 1, 20 + 62 = 82 and 20 + 4 = 24. So at 1,
        // where a card spans the screen and the sheet's edges stand 20
        // past the screen's, its words start 62 in, at the safe area's edge.
        let one = EdgeInsets(top: 0, leading: 62, bottom: 0, trailing: 4)
        let bare = FarCastSheetLayer.titlePadding(scale: 0.4, sides: EdgeInsets())
        let near = FarCastSheetLayer.titlePadding(scale: 0.4, sides: one), whole = FarCastSheetLayer.titlePadding(scale: 1, sides: one)
        #expect(abs(bare.leading - 8) < 1e-9 && abs(bare.trailing - 8) < 1e-9, "\(bare)")
        #expect(abs(near.leading - 32.8) < 1e-9 && abs(near.trailing - 9.6) < 1e-9, "\(near)")
        #expect(whole == (82, 24), "\(whole)")
        let model = try FarCastMenuTests.model()
        model.toggleFarCast("atlas")
        let sheet = try #require(model.farcastSheet)
        let ink = try NameKnockoutTests.paint(Palette.standard.text)
        let cases: [(scale: CGFloat, height: CGFloat, words: Bool, size: CGFloat, padding: CGFloat)] = [
            (0.4, 17.6, true, 11, 8), (0.3, 13.2, false, 11, 6), (1, 44, true, 22, 20),
        ]
        for (scale, height, words, size, padding) in cases {
            let at = "at \(scale)"
            // The sheet's top 20 points under the viewport's, its top band
            // and TechnoCore's card's head in view.
            let viewport = CGSize(width: (sheet.frame.width * scale + 40).rounded(.up), height: 200)
            let camera = try FarCastDepthTests.still(model, on: CGPoint(x: sheet.frame.midX, y: sheet.frame.minY + 80 / scale), scale: scale)
            let layout = try FarCastDepthTests.layout(model, at: camera, viewport: viewport)
            let kernel = try #require(layout.cards[.kernel])
            #expect(abs(layout.title.height - height) < 1e-9 && layout.titleWords == words, "\(at): \(layout.title)")
            #expect(
                layout.titleSize == size && abs(layout.titleLeading - padding) < 1e-9 && abs(layout.titleTrailing - padding) < 1e-9,
                "\(at): \(layout.titleSize), \(layout.titleLeading), \(layout.titleTrailing)"
            )
            // TechnoCore's card full from 0.4, the scale an app turns full
            // at; at 0.3 a glance, 1120 × 0.3 = 336 points wide, past the
            // glance's 90 on this narrow viewport.
            let level: PanelLevel = scale >= MapLevels.full ? .full : .glance
            #expect(abs(layout.title.maxY - kernel.minY) < 1e-9 && layout.levels[.kernel] == level, "\(at): \(layout.title), \(kernel)")
            // Drawn over black: the words' colour in the title row only
            // where it draws its words.
            let drawn = try WallpaperTests.render(
                ZStack { Color.black; FarCastSheetLayer(model: model, camera: camera, viewport: viewport, headers: [:], reduceMotion: true) },
                size: viewport
            )
            let (xs, ys) = NameKnockoutTests.pixels(inside: layout.title, drawn)
            var count = 0
            for y in ys {
                for x in xs where !NameKnockoutTests.differs(drawn.pixels.rgb(x, y), ink) {
                    count += 1
                }
            }
            #expect(!xs.isEmpty && !ys.isEmpty && (words ? count > 10 : count == 0), "\(at): \(count) pixels of the words' colour")
        }
    }

    @Test("the sheet's ground's corner radius is 0.06 of the map's u on screen, from 3 to 30 points: 24.1 on an upright iPhone's map at one to one, 30 where u is 900, 3 far out; the layer lays the sheet out with it")
    func groundRadius() throws {
        #expect(abs(FarCastSheetLayer.groundRadius(scale: 1, u: 402) - 24.12) < 1e-9)
        #expect(FarCastSheetLayer.groundRadius(scale: 1, u: 900) == 30)
        #expect(FarCastSheetLayer.groundRadius(scale: 0.01, u: 402) == 3)
        // The reference size's u, 740: 44.4 at one to one, held to 30; 22.2
        // at a half.
        #expect(FarCastSheetLayer.groundRadius(scale: 1, u: 740) == 30)
        #expect(abs(FarCastSheetLayer.groundRadius(scale: 0.5, u: 740) - 22.2) < 1e-9)
        let model = try FarCastMenuTests.model()
        model.toggleFarCast("atlas")
        let sheet = try #require(model.farcastSheet)
        for scale: CGFloat in [0.05, 0.5, 1] {
            let layout = try FarCastDepthTests.layout(model, at: Camera(center: CGPoint(x: sheet.frame.midX, y: sheet.frame.midY), scale: scale), viewport: FarCastMenuTests.mac)
            #expect(layout.radius == FarCastSheetLayer.groundRadius(scale: scale, u: model.metrics.u), "\(scale)")
        }
    }

    @Test("a full card draws its content whole at the camera's scale, its title bar included: its name in the bar's middle and the hairline at its foot, scaled; its page's ink inside the padded content box from the bar's foot; its last line inside the card; at 402, at 874 with the island's 62 a side, and at 1440, at scales 0.4 and 1")
    func pageDrawn() throws {
        let palette = Palette.standard
        let ground = try NameKnockoutTests.paint(palette.panelBar)
        let fixture = FarCastSummaryTests.model(try Fixtures.world())
        let floor = FarCastSummaryTests.model(try RenderHarness.vector("at_floor"))
        // TechnoCore at the floor, the tallest page; borealis's DataSphere,
        // sealed, with its alert's banner.
        let cards: [(String, WorldModel, String, SystemRole)] = [
            ("at the floor/TechnoCore", floor, Presets.instance, .kernel), ("borealis/DataSphere", fixture, "borealis", .storage),
        ]
        for (name, model, instance, role) in cards {
            let (app, component) = try Self.card(model, instance, role)
            let summary = SystemSummary(app: app, model: model, palette: palette)
            let nameWidth = FarCastSheetLayer.textWidth(SystemGlance.name(role), size: 13, weight: .semibold)
            for (width, sides) in Self.widths {
                let height = FarCastCard.height(app: app, model: model, palette: palette, width: width, sides: sides)
                let padding = FarCastCardPage.padding(sides: sides), bar = FarCastCardContent.barPadding(sides: sides)
                for scale in [0.4, 1] as [CGFloat] {
                    let size = CGSize(width: width * scale, height: height * scale)
                    let drawn = try WallpaperTests.render(
                        FarCastCardFull(summary: summary, component: component, size: size, scale: scale, width: width, sides: sides)
                            .background(palette.panelBar),
                        size: size
                    )
                    let at = "\(name) \(width) wide at \(scale)"
                    /// The ink in `rect`: the bounds of the pixels that are
                    /// not the panel bar, in points.
                    func ink(_ rect: CGRect) -> CGRect {
                        let (xs, ys) = NameKnockoutTests.pixels(inside: rect, drawn)
                        var box = CGRect.null
                        for y in ys {
                            for x in xs where NameKnockoutTests.differs(drawn.pixels.rgb(x, y), ground) {
                                box = box.union(CGRect(x: CGFloat(x) / 2, y: CGFloat(y) / 2, width: 0.5, height: 0.5))
                            }
                        }
                        return box
                    }
                    // The title bar, scaled with the card: the name at 13
                    // points, after the bar's padding, the dot and its gap,
                    // in the bar's middle; the hairline at its foot.
                    let bar32 = AppPanel.titleBarHeight * scale
                    let nameRect = CGRect(x: (bar.leading + 16) * scale - 2, y: 0, width: nameWidth * scale + 4, height: bar32 - scale)
                    let barInk = ink(nameRect)
                    #expect(
                        !barInk.isNull && barInk.height >= 8 * scale - 1 && barInk.height <= 13 * scale + 1 && abs(barInk.midY - 16 * scale) <= 3 * scale + 1,
                        "\(at): the name's ink \(barInk)"
                    )
                    // From a point over the bar's foot to half a point
                    // under it, in the page's top padding.
                    let hairline = ink(CGRect(x: 0, y: bar32 - 1, width: size.width, height: 1.5))
                    #expect(!hairline.isNull && hairline.width >= size.width - 1, "\(at): the hairline \(hairline)")
                    // Nothing of the bar left of its padding: on a phone on
                    // its side, nothing under the island.
                    let left = ink(CGRect(x: 0, y: 0, width: max(bar.leading * scale - 1, 0.5), height: bar32 - scale))
                    #expect(left.isNull, "\(at): ink in the bar's padding at \(left)")
                    // The page: its ink starts at its padding, scaled, from
                    // the bar's foot, stays inside the padded content box,
                    // and its last line, the state line, ends its bottom
                    // padding above the card's foot, inside the card.
                    let page = ink(CGRect(x: 0, y: bar32 + 1, width: size.width, height: size.height - bar32 - 1))
                    let top = (AppPanel.titleBarHeight + padding.top) * scale
                    let foot = (height - padding.bottom) * scale
                    try #require(!page.isNull, "\(at): no page is drawn")
                    #expect(page.minY >= top - 1 && page.minY <= top + 14 * scale + 1, "\(at): the page's ink starts at \(page.minY), its first line at \(top)")
                    #expect(abs(page.minX - padding.leading * scale) <= 2 * scale + 1, "\(at): the page's ink starts at x \(page.minX)")
                    #expect(page.maxX <= (width - padding.trailing) * scale + 1, "\(at): the page's ink ends at x \(page.maxX)")
                    #expect(page.maxY <= foot + 1 && page.maxY >= foot - 16 * scale - 1, "\(at): the page's ink ends at \(page.maxY), its last line at \(foot)")
                    #expect(page.maxY <= size.height - 0.5, "\(at): the page's ink reaches the card's foot, \(size.height)")
                }
            }
        }
    }

    @Test("on the sheet a full card draws its content at the camera's scale: its page's ink starts at the page's padding, scaled, under the title bar, scaled too, and ends inside the padded content box, scaled")
    func pageOnTheSheet() throws {
        let model = try FarCastMenuTests.model()
        model.toggleFarCast("borealis")
        let sheet = try #require(model.farcastSheet)
        let ground = try NameKnockoutTests.paint(Palette.standard.panelBar)
        let card = try #require(sheet.cards[.storage])
        let padding = FarCastCardPage.padding(sides: model.cardSides)
        // Full from 0.4 (`PanelLevel.card`).
        for scale: CGFloat in [0.4, 0.6] {
            let viewport = CGSize(width: (card.width * scale + 40).rounded(.up), height: (card.height * scale + 40).rounded(.up))
            // The card in the middle, as the sheet is drawn, hung.
            let camera = try FarCastDepthTests.still(model, on: CGPoint(x: card.midX, y: card.midY), scale: scale)
            let layout = try FarCastDepthTests.layout(model, at: camera, viewport: viewport)
            let rect = try #require(layout.cards[.storage])
            try #require(NameKnockoutTests.same(rect, CGRect(x: 20, y: 20, width: card.width * scale, height: card.height * scale)), "\(rect)")
            try #require(layout.levels[.storage] == .full, "at \(scale)")
            let drawn = try WallpaperTests.render(
                ZStack { Color.black; FarCastSheetLayer(model: model, camera: camera, viewport: viewport, headers: [:], reduceMotion: true) },
                size: viewport
            )
            // The page's ink, clear of the card's ring, the bar's hairline
            // and the card's rounded foot.
            let bar = AppPanel.titleBarHeight * scale
            let area = CGRect(
                x: rect.minX + 4, y: rect.minY + bar + 1,
                width: rect.width - 8, height: rect.height - bar - 5 - layout.cardRadius
            )
            let (xs, ys) = NameKnockoutTests.pixels(inside: area, drawn)
            var page = CGRect.null
            for y in ys {
                for x in xs where NameKnockoutTests.differs(drawn.pixels.rgb(x, y), ground) {
                    page = page.union(CGRect(x: CGFloat(x) / 2, y: CGFloat(y) / 2, width: 0.5, height: 0.5))
                }
            }
            let at = "at \(scale)"
            try #require(!page.isNull, "\(at): no page is drawn")
            let top = rect.minY + (AppPanel.titleBarHeight + padding.top) * scale
            #expect(page.minY >= top - 1 && page.minY <= top + 14 * scale + 1, "\(at): the page's ink starts at \(page.minY), its first line at \(top)")
            #expect(abs(page.minX - (rect.minX + padding.leading * scale)) <= 2 * scale + 1, "\(at): the page's ink starts at x \(page.minX)")
            #expect(
                page.maxX <= rect.minX + (sheet.cardWidth - padding.trailing) * scale + 1,
                "\(at): the page's ink ends at x \(page.maxX)"
            )
        }
    }

    @Test("on the sheet at its view, 0.4, a ringed card's title bar is drawn whole inside its ring and its rounded corner: TechnoCore's, targeted, in its 3-point focus ring, and borealis's DataSphere's, in its alert's 2.5-point ring; every pixel of ink of the bar drawn alone at that scale lies inside the ring's inner edge and is drawn the same on the sheet, its dot and its state word with it; the bar's padding there is more than 12 points")
    func ringedBarsWhole() throws {
        let palette = Palette.standard
        let ground = try NameKnockoutTests.paint(palette.panelBar)
        for (instance, role, targeted) in [("atlas", SystemRole.kernel, true), ("borealis", .storage, false)] {
            let at = "\(instance) \(role)"
            // In a Mac window 1440 × 900 the cards are 1440 wide, drawn 576
            // at 0.4, their corners 18 points round (40 × 1440 / 740 × 0.4,
            // held to 18) and their bars 12.8 tall.
            let model = try FarCastMenuTests.model()
            if targeted { model.openFarCast(instance, at: role, viaAlert: false) } else { model.toggleFarCast(instance) }
            let sheet = try #require(model.farcastSheet)
            let card = try #require(sheet.cards[role])
            let scale = MapLevels.full
            let viewport = CGSize(width: (card.width * scale + 40).rounded(.up), height: (card.height * scale + 40).rounded(.up))
            let camera = try FarCastDepthTests.still(model, on: CGPoint(x: card.midX, y: card.midY), scale: scale)
            let layout = try FarCastDepthTests.layout(model, at: camera, viewport: viewport)
            let rect = try #require(layout.cards[role])
            try #require(NameKnockoutTests.same(rect, CGRect(x: 20, y: 20, width: card.width * scale, height: card.height * scale)), "\(at): \(rect)")
            try #require(layout.levels[role] == .full, "\(at)")
            let text = try #require(model.farcastCards[role])
            let surface = try #require(model.farcastSurface)
            let border = FarCastCard.border(level: .full, alert: text.alert, targeted: surface.target == role, viaAlert: surface.viaAlert, state: text.state)
            try #require(border.width == (targeted ? 3 : 2.5), "\(at): \(border)")
            let radius = layout.cardRadius
            let padding = FarCastCardContent.barPadding(sides: model.cardSides, scale: scale, ring: border.width, radius: radius)
            #expect(padding.leading > 12 && padding.trailing > 12, "\(at): \(padding)")
            let drawn = try WallpaperTests.render(
                ZStack { Color.black; FarCastSheetLayer(model: model, camera: camera, viewport: viewport, headers: [:], reduceMotion: true) },
                size: viewport
            )
            let (app, component) = try Self.card(model, instance, role)
            let summary = SystemSummary(app: app, model: model, palette: palette)
            let alone = try WallpaperTests.render(
                FarCastCardFull(summary: summary, component: component, size: rect.size, scale: scale, width: sheet.cardWidth, sides: model.cardSides, ring: border.width, radius: radius)
                    .background(palette.panelBar),
                size: rect.size
            )
            // The ring is stroked inside the card's edge: its inner edge is
            // the card's shape inset by its width.
            let inner = RoundedRectangle(cornerRadius: max(radius - border.width, 0), style: .continuous)
                .path(in: CGRect(origin: .zero, size: rect.size).insetBy(dx: border.width, dy: border.width))
            // The bar's rows, short of its hairline, a point above its foot.
            let bar = AppPanel.titleBarHeight * scale
            var ink = 0, leftmost = CGFloat.infinity, rightmost = -CGFloat.infinity
            var cut: [CGPoint] = [], unlike: [CGPoint] = []
            for y in 0..<Int((bar - 1) * 2) {
                for x in 0..<Int(rect.width * 2) {
                    let a = alone.pixels.rgb(x, y)
                    guard NameKnockoutTests.differs(a, ground) else { continue }
                    let p = CGPoint(x: (Double(x) + 0.5) / 2, y: (Double(y) + 0.5) / 2)
                    ink += 1
                    leftmost = min(leftmost, p.x)
                    rightmost = max(rightmost, p.x)
                    if !inner.contains(p) { cut.append(p) }
                    if NameKnockoutTests.differs(a, drawn.pixels.rgb(x + 40, y + 40)) { unlike.append(p) }
                }
            }
            // Ink from the dot, at the padding, to the state word, ending at
            // the padding before the card's end.
            #expect(ink > 200 && abs(leftmost - padding.leading * scale) < 1.5 && abs(rightmost - (rect.width - padding.trailing * scale)) < 1.5, "\(at): \(ink) pixels from \(leftmost) to \(rightmost)")
            #expect(cut.isEmpty, "\(at): \(cut.count) pixels of the bar under the ring or the corner, from \(cut.prefix(4))")
            #expect(unlike.isEmpty, "\(at): \(unlike.count) pixels of the bar drawn otherwise on the sheet, from \(unlike.prefix(4))")
        }

        // Whatever the bar ends in, at the sheet's view in a Mac window,
        // 0.4, and at the closest a phone's sheet is framed at, 0.6, in
        // each ring: a state word that starts, and ends, with an accented
        // capital, whose accent stands highest; a pill, whose top is the
        // line's, last; and a block as tall as the line, its ink at the
        // line's top at the trailing end, where the corner cuts deepest.
        // Clipped by the card's corner, every pixel of their ink lies inside
        // the ring's inner edge, the last of it at the padding; and the
        // padding, on screen, is at least a point past the ring's inner
        // edge, found on the ring's own path, at the line's top and foot.
        for (scale, width) in [(MapLevels.full, CGFloat(1440)), (CameraBounds.fitMaxScale, 402)] {
            let unit = MapMetrics(viewport: CGSize(width: width, height: width == 1440 ? 900 : 874)).unit
            let radius = FarCastSheetLayer.cardRadius(scale: scale, unit: unit)
            // The bar on a card 40 points taller than it, as a card's page
            // runs on under its bar: the card's lower corners lie far below.
            let size = CGSize(width: width * scale, height: (AppPanel.titleBarHeight * scale).rounded(.up) + 40)
            let corner = RoundedRectangle(cornerRadius: radius, style: .continuous)
            for ring: CGFloat in [3, 2.5] {
                let padding = FarCastCardContent.barPadding(sides: EdgeInsets(), scale: scale, ring: ring, radius: radius).trailing
                let inner = RoundedRectangle(cornerRadius: max(radius - ring, 0), style: .continuous)
                    .path(in: CGRect(origin: .zero, size: size).insetBy(dx: ring, dy: ring))
                // The inner edge's least x at the line's top and its foot, to
                // a thousandth of a point, on the path: the corners are
                // alike, so the leading one's is the trailing one's.
                for y in [(AppPanel.titleBarHeight - FarCastCardContent.barLine) / 2 * scale, (AppPanel.titleBarHeight + FarCastCardContent.barLine) / 2 * scale] {
                    var outside: CGFloat = 0, inside = size.width / 2
                    while inside - outside > 0.001 {
                        let mid = (inside + outside) / 2
                        if inner.contains(CGPoint(x: mid, y: y)) { inside = mid } else { outside = mid }
                    }
                    #expect(padding * scale - inside >= 1 - 0.002, "at \(scale), \(width) wide, in a \(ring)-point ring, corners \(radius) round: the padding \(padding * scale) on screen, the inner edge at \(inside) at \(y)")
                }
                for ends in ["ÉTÉ", "pill", "block"] {
                    let at = "\(ends) at \(scale), \(width) wide, in a \(ring)-point ring, corners \(radius) round"
                    let bar = PanelTitleBar(
                        dot: palette.state(.running), name: "TechnoCore", detail: "the kernel",
                        leadingPadding: padding, trailingPadding: padding
                    ) {
                        if ends == "pill" {
                            Text(verbatim: "running").font(.system(size: 11)).foregroundStyle(palette.secondaryText)
                            Pill(text: "Ålert", color: palette.color(.warning))
                        } else if ends == "block" {
                            Text(verbatim: "running").font(.system(size: 11)).foregroundStyle(palette.secondaryText)
                            Color.white.frame(width: 6, height: FarCastCardContent.barLine)
                        } else {
                            Text(verbatim: ends).font(.system(size: 11)).foregroundStyle(palette.secondaryText)
                        }
                    }
                    .frame(width: width)
                    .scaleEffect(scale, anchor: .topLeading)
                    .frame(width: size.width, height: size.height, alignment: .topLeading)
                    .background(palette.panelBar)
                    .clipShape(corner)
                    let drawn = try WallpaperTests.render(ZStack(alignment: .topLeading) { palette.panelBar; bar }, size: size)
                    var ink = 0, rightmost = -CGFloat.infinity
                    var cut: [CGPoint] = []
                    for y in 0..<Int((AppPanel.titleBarHeight * scale - 1) * 2) {
                        for x in 0..<Int(size.width * 2) {
                            let p = CGPoint(x: (Double(x) + 0.5) / 2, y: (Double(y) + 0.5) / 2)
                            guard NameKnockoutTests.differs(drawn.pixels.rgb(x, y), ground) else { continue }
                            ink += 1
                            rightmost = max(rightmost, p.x)
                            if !inner.contains(p) { cut.append(p) }
                        }
                    }
                    #expect(ink > 100 && abs(rightmost - (size.width - padding * scale)) < 1.5, "\(at): \(ink) pixels to \(rightmost)")
                    #expect(cut.isEmpty, "\(at): \(cut.count) pixels under the ring or the corner, from \(cut.prefix(4))")
                }
            }
        }
        // Past the corner nothing is cut, however far down: a continuous
        // corner ends within 2 radii of the top.
        for (radius, y) in [(CGFloat(0.5), CGFloat(8)), (18, 72), (18, 200), (13, 30)] {
            #expect(FarCastCardContent.cornerInset(radius: radius, at: y) == 0, "\(radius) at \(y)")
        }
        #expect(FarCastCardContent.cornerInset(radius: 18, at: 1) > 5)
    }

    @Test("a full card's title bar, laid out at the card's width, holds its dot, its name, its pill and its state whole, its role cut to an ellipsis at least, at the narrowest width a card spans, 320 points (a narrow iPad split), and on a phone on its side within the island's 62 points a side; for every component of the fixture and every preset")
    func titleBarFits() throws {
        var widest = (0.0 as CGFloat, "")
        let ellipsis = FarCastSheetLayer.textWidth("…", size: 11)
        let island = EdgeInsets(top: 0, leading: 62, bottom: 0, trailing: 62)
        for (name, model, instances) in try Self.worlds() {
            for instance in instances {
                for (app, component) in try Self.components(model, instance) {
                    let summary = SystemSummary(app: app, model: model)
                    let problem = FarCastCard.problem(summary, component: component)
                    // Inside the padding, the dot and the gaps of
                    // `PanelTitleBar`: the dot's 8 and 8; the name and 8;
                    // the role, cut to an ellipsis, 8, the spacer's 4 and 8;
                    // the pill, its 7 a side, and 8; the state.
                    let fixed = 8 + 8 + FarCastSheetLayer.textWidth(SystemGlance.name(component.role), size: 13, weight: .semibold) + 8
                        + ellipsis + 8 + 4 + 8 + FarCastSheetLayer.textWidth(FarCastCard.stateWord(component), size: 11)
                    let pill = { (text: String) in FarCastSheetLayer.textWidth(text, size: 10, weight: .semibold) + 2 * 7 + 8 }
                    let whole = fixed + (problem.map { pill($0.text) } ?? 0)
                    let card = "\(name) \(app.id)"
                    for (width, sides) in [(CGFloat(320), EdgeInsets()), (874, island)] {
                        let bar = FarCastCardContent.barPadding(sides: sides)
                        #expect(bar.leading + whole + bar.trailing <= width, "\(card) at \(width): \(whole)")
                    }
                    if whole > widest.0 { widest = (whole, card) }
                }
            }
        }
        // The widest takes most of the narrowest card: FatLine's, with an
        // alert about refusals no app is tied to.
        #expect(widest.0 > 280 - 24 && widest.1.hasSuffix("fatline"), "\(widest)")
    }

    @Test("drawn at the card's width, a full card's title bar keeps its name, its pill and its state as wide as on a card 1440 wide, at 320 points and on a phone on its side; there it starts 74 points in and ends 74 before the card's end, clear of the island")
    func titleBarDrawn() throws {
        // The widest title bar of the fixture's and the presets' cards
        // (`titleBarFits`): FatLine's, with an alert about refusals no app
        // is tied to.
        let world = try #require(try Presets.all().first { $0.name == "unattributed denials" }).world
        let model = FarCastSummaryTests.model(world)
        let (app, component) = try Self.card(model, Presets.instance, .boundary)
        let summary = SystemSummary(app: app, model: model)
        try #require(FarCastCard.problem(summary, component: component)?.text == "refusals not tied to an app")
        let ground = try NameKnockoutTests.paint(Palette.standard.panelBar)
        /// The runs of ink across the bar of a card `width` wide with
        /// `sides`, drawn at one to one, left to right, each its first and
        /// last pixel column: a dot, a word or words, a pill. Two runs are 5
        /// points apart or more.
        func runs(_ width: CGFloat, sides: EdgeInsets = EdgeInsets()) throws -> [ClosedRange<Int>] {
            let size = CGSize(width: width, height: 30)
            let drawn = try WallpaperTests.render(
                FarCastCardFull(summary: summary, component: component, size: size, scale: 1, width: width, sides: sides)
                    .background(Palette.standard.panelBar),
                size: size
            )
            var found: [ClosedRange<Int>] = []
            for x in 0..<Int(width * 2) where (4..<58).contains(where: { NameKnockoutTests.differs(drawn.pixels.rgb(x, $0), ground) }) {
                if let last = found.last, x - last.upperBound < 10 {
                    found[found.count - 1] = last.lowerBound...x
                } else {
                    found.append(x...x)
                }
            }
            return found
        }
        let island = EdgeInsets(top: 0, leading: 62, bottom: 0, trailing: 62)
        let roomy = try runs(1440), narrow = try runs(320), side = try runs(874, sides: island)
        func width(_ run: ClosedRange<Int>?) -> Int { run.map { $0.upperBound - $0.lowerBound } ?? -1 }
        try #require(roomy.count >= 5 && narrow.count >= 5 && side.count >= 5, "\(roomy) \(narrow) \(side)")
        // The name, after the dot; the state, last; the pill, before it.
        for (drawn, at) in [(narrow, "320"), (side, "874 on its side")] {
            #expect(abs(width(drawn[1]) - width(roomy[1])) <= 1, "the name at \(at): \(drawn) against \(roomy)")
            #expect(abs(width(drawn.last) - width(roomy.last)) <= 1, "the state at \(at): \(drawn) against \(roomy)")
            #expect(abs(width(drawn[drawn.count - 2]) - width(roomy[roomy.count - 2])) <= 1, "the pill at \(at): \(drawn) against \(roomy)")
        }
        // The dot starts at the bar's padding, 12 points in, or 74 on a
        // phone on its side; the state ends at the padding before the end.
        #expect(abs((narrow.first?.lowerBound ?? 0) - 24) <= 2 && abs((side.first?.lowerBound ?? 0) - 148) <= 2, "\(narrow.first as Any) \(side.first as Any)")
        #expect((side.last?.upperBound ?? .max) <= (874 - 74) * 2 + 1 && (narrow.last?.upperBound ?? .max) <= (320 - 12) * 2 + 1, "\(side.last as Any) \(narrow.last as Any)")
    }

    @Test("a full card's pill is its most urgent problem: its headline's first part of the most urgent kind, a warning or worse, else its first alert's phrase, the alert's where it is more urgent; none for a card with neither")
    func pills() throws {
        let fixture = FarCastSummaryTests.model(try Fixtures.world())
        func pill(_ model: WorldModel, _ instance: String, _ role: SystemRole) throws -> FarCastCard.Problem? {
            let found = try Self.card(model, instance, role)
            return FarCastCard.problem(SystemSummary(app: found.app, model: model), component: found.component)
        }
        typealias Problem = FarCastCard.Problem
        // The mockup's: borealis's level and its seal.
        #expect(try pill(fixture, "borealis", .kernel) == Problem(text: "level 90%", tone: .level(.warn90)))
        #expect(try pill(fixture, "borealis", .storage) == Problem(text: "sealed", tone: .critical))
        #expect(try pill(fixture, "borealis", .boundary) == nil)
        #expect(try pill(fixture, "borealis", .monitor) == nil)
        // atlas's FatLine: "1 refused", the worst of its headline.
        #expect(try pill(fixture, "atlas", .boundary) == Problem(text: "1 refused", tone: .denied))
        #expect(try pill(fixture, "atlas", .kernel) == nil)
        let presets = try Presets.all()
        func preset(_ name: String) throws -> WorldModel {
            FarCastSummaryTests.model(try #require(presets.first { $0.name == name }).world)
        }
        #expect(try pill(try preset("at the floor"), Presets.instance, .kernel) == Problem(text: "at the floor", tone: .critical))
        #expect(try pill(try preset("checkpoint stale"), Presets.instance, .kernel) == Problem(text: "checkpoint stale", tone: .critical))
        // An alert the headline does not say: its phrase, in its severity.
        #expect(try pill(try preset("unattributed denials"), Presets.instance, .boundary) == Problem(text: "refusals not tied to an app", tone: .warning))
        // A state is said after the pill, never as one.
        #expect(try pill(try preset("FatLine stopped"), Presets.instance, .boundary) == nil)

        // An alert more urgent than the headline's worst part: the alert's
        // phrase; as urgent, the headline's part.
        let (app, component) = try Self.card(fixture, "borealis", .storage)
        var summary = SystemSummary(app: app, model: fixture)
        try #require(summary.alerts.first?.severity == .critical && component.word == "storage sealed")
        summary.headline = [SystemSummary.HeadlinePart(text: "1 keeper needing attention", tone: .warning, bold: true)]
        #expect(FarCastCard.problem(summary, component: component) == Problem(text: "storage sealed", tone: .critical))
        summary.headline.append(SystemSummary.HeadlinePart(text: "sealed", tone: .critical, bold: true))
        #expect(FarCastCard.problem(summary, component: component) == Problem(text: "sealed", tone: .critical))
        summary.alerts = []
        summary.headline = [SystemSummary.HeadlinePart(text: "2 apps storing", tone: .text, bold: false)]
        #expect(FarCastCard.problem(summary, component: component) == nil)
    }

    @Test("a page's figures fill rows of their columns, each row as tall as its tallest figure; its notes fill their columns in reading order, split where the tallest column is shortest")
    func pageColumns() {
        #expect(EqualColumns.rowHeights([1, 5, 2, 3, 4, 6, 7], count: 6) == [6, 7])
        #expect(EqualColumns.rowHeights([3, 2], count: 6) == [3])
        #expect(EqualColumns.rowHeights([], count: 6) == [])
        #expect(EqualColumns.columnWidth(1072, count: 6, spacing: 14) == 167 as CGFloat)
        typealias Split = [Range<Int>]
        #expect(NoteColumns.split([], count: 3, spacing: 6) == [0..<0, 0..<0, 0..<0] as Split)
        // One note: the first column; the others empty after it.
        #expect(NoteColumns.split([10], count: 3, spacing: 6) == [0..<1, 1..<1, 1..<1] as Split)
        #expect(NoteColumns.split([10, 10, 10], count: 3, spacing: 6) == [0..<1, 1..<2, 2..<3] as Split)
        // A tall first note stands alone; the rest share the other two,
        // more in the earlier of two as short.
        #expect(NoteColumns.split([50, 10, 10, 10], count: 3, spacing: 6) == [0..<1, 1..<3, 3..<4] as Split)
        // Four alike: two, then one and one, the tallest 26 either way.
        #expect(NoteColumns.split([10, 10, 10, 10], count: 3, spacing: 6) == [0..<2, 2..<3, 3..<4] as Split)
        // The spacing between notes counts: in two columns, three short
        // notes over one long one are 42 tall with it, 6 between each, and
        // two and two 41, so two and two; with none between, 30 against 35,
        // so three and one.
        #expect(NoteColumns.split([10, 10, 10, 25], count: 2, spacing: 6) == [0..<2, 2..<4] as Split)
        #expect(NoteColumns.split([10, 10, 10, 25], count: 2, spacing: 0) == [0..<3, 3..<4] as Split)
        // Every split is every note once, in order.
        for heights in [[CGFloat](), [5], [9, 1, 1, 1, 1, 1, 1], [1, 2, 3, 4, 5, 6, 7, 8]] {
            let runs = NoteColumns.split(heights, count: 3, spacing: 6)
            #expect(runs.count == 3 && runs.flatMap { Array($0) } == Array(heights.indices), "\(heights): \(runs)")
        }
    }

    @Test("a glance draws as many of its headline's lines as fit whole under its name, and keeps its name inside a glance too short for its padding")
    func glanceLines() {
        let line: CGFloat = 13
        // 10 and 20 for the name, then 4 and 13 a line, and 4 at least
        // under the last.
        #expect(FarCastSheetLayer.glanceLineCount(height: 50, lineHeight: line) == 0)
        #expect(FarCastSheetLayer.glanceLineCount(height: 51, lineHeight: line) == 1)
        #expect(FarCastSheetLayer.glanceLineCount(height: 67, lineHeight: line) == 1)
        #expect(FarCastSheetLayer.glanceLineCount(height: 68, lineHeight: line) == 2)
        #expect(FarCastSheetLayer.glanceLineCount(height: 30, lineHeight: line) == 0)
        #expect(FarCastSheetLayer.glanceLineCount(height: .infinity, lineHeight: line) == 0)
        #expect(FarCastSheetLayer.glancePadding(height: 100) == 10)
        #expect(FarCastSheetLayer.glancePadding(height: 30) == 5)
        #expect(FarCastSheetLayer.glancePadding(height: 12) == 0)
        // The system font's line at 11 points.
        #expect((12...16).contains(FarCastSheetLayer.glanceLineHeight), "\(FarCastSheetLayer.glanceLineHeight)")
    }

    @Test("a glance says its name and as many of its headline's lines as fit whole under it; where none fits, a component that is not running says its state's first part on the name's row, whole, the name cut first, and the rest of its state where the whole name fits beside it; a running one says no more")
    func glanceText() throws {
        let presets = try Presets.all()
        func cards(_ preset: String) throws -> [SystemRole: FarCastCardText] {
            let model = try FarCastMenuTests.model(world: try #require(presets.first { $0.name == preset }).world)
            model.toggleFarCast(Presets.instance)
            return model.farcastCards
        }
        let stopped = try cards("FatLine stopped"), starting = try cards("TechnoCore starting 1 of 2")
        let fatline = try #require(stopped[.boundary]), kernel = try #require(stopped[.kernel]), technocore = try #require(starting[.kernel])
        #expect(fatline.stateWords == "stopped" && fatline.glanceParts.first == "stopped" && kernel.stateWords == nil)
        #expect(technocore.stateWords == "starting · 1 of 2 ready")
        let line = FarCastSheetLayer.glanceLineHeight
        func fits(_ text: FarCastSheetLayer.GlanceText, width: CGFloat) -> Bool {
            let row = FarCastSheetLayer.textWidth(text.name, size: 13, weight: .semibold)
                + (text.state.map { 6 + FarCastSheetLayer.textWidth($0, size: 11) } ?? 0)
            return 10 + 7 + 6 + row + 10 <= width
        }
        // Two lines, then one: the state is the first line's start, and
        // nothing stands beside the name.
        for (height, count) in [(200, 2), (34 + line + 4, 1)] as [(CGFloat, Int)] {
            let text = FarCastSheetLayer.glanceText(fatline, size: CGSize(width: 160, height: height))
            #expect(text.name == "FatLine" && text.state == nil && text.lines.count == count, "\(height): \(text)")
            #expect(text.lines.first?.hasPrefix("stopped") == true, "\(height): \(text)")
        }
        // None: 1 point short of a line, the least a glance is wide, and a
        // card at the glance's least scale, 252 units tall.
        for size in [CGSize(width: 160, height: 34 + line + 3), CGSize(width: 120, height: 43), CGSize(width: 120, height: 27)] {
            let text = FarCastSheetLayer.glanceText(fatline, size: size)
            #expect(text.lines.isEmpty && text.state == "stopped" && fits(text, width: size.width), "\(size): \(text)")
            // A running component says only its name.
            #expect(FarCastSheetLayer.glanceText(kernel, size: size) == .init(name: "TechnoCore", state: nil, lines: []), "\(size)")
            // TechnoCore starting: "starting" whole, its name cut first
            // where the glance is at its least.
            let start = FarCastSheetLayer.glanceText(technocore, size: size)
            #expect(start.lines.isEmpty && start.state == "starting" && fits(start, width: size.width), "\(size): \(start)")
            if size.width == 120 { #expect(start.name.hasSuffix("…") && start.name.count > 1, "\(size): \(start)") }
        }
        // Wide enough for the whole name beside it, all of the state.
        let wide = FarCastSheetLayer.glanceText(technocore, size: CGSize(width: 300, height: 43))
        #expect(wide == .init(name: "TechnoCore", state: "starting · 1 of 2 ready", lines: []), "\(wide)")
    }

    @Test("drawn, a glance with no room for a line under its name draws a stopped component's state on the name's row, after the name")
    func glanceStateDrawn() throws {
        let presets = try Presets.all()
        let model = try FarCastMenuTests.model(world: try #require(presets.first { $0.name == "FatLine stopped" }).world)
        model.toggleFarCast(Presets.instance)
        let sheet = try #require(model.farcastSheet)
        let card = try #require(model.farcastCards[.boundary])
        // A glance 123 points wide, too short for a line under its name.
        let scale: CGFloat = 0.11
        let viewport = CGSize(width: (sheet.frame.width * scale + 40).rounded(.up), height: (sheet.frame.height * scale + 40).rounded(.up))
        let camera = try FarCastDepthTests.still(model, on: CGPoint(x: sheet.frame.midX, y: sheet.frame.midY), scale: scale)
        let layout = try FarCastDepthTests.layout(model, at: camera, viewport: viewport)
        let rect = try #require(layout.cards[.boundary])
        let text = FarCastSheetLayer.glanceText(card, size: rect.size)
        try #require(layout.levels[.boundary] == .glance && text.lines.isEmpty && text.state == "stopped", "\(rect): \(text)")
        let drawn = try WallpaperTests.render(
            ZStack { Color.black; FarCastSheetLayer(model: model, camera: camera, viewport: viewport, headers: [:], reduceMotion: true) },
            size: viewport
        )
        // The card's ground, in its empty lower right corner.
        let ground = drawn.pixels.rgb(Int((rect.maxX - 8) * 2), Int((rect.maxY - 4) * 2))
        let padding = FarCastSheetLayer.glancePadding(height: rect.height)
        let after = rect.minX + 10 + 7 + 6 + FarCastSheetLayer.textWidth(text.name, size: 13, weight: .semibold) + 3
        let row = CGRect(x: after, y: rect.minY + padding + 3, width: rect.maxX - 10 - after, height: 14)
        let (xs, ys) = NameKnockoutTests.pixels(inside: row, drawn)
        var ink = 0
        for y in ys {
            for x in xs where NameKnockoutTests.differs(drawn.pixels.rgb(x, y), ground) {
                ink += 1
            }
        }
        #expect(xs.count > 40 && ink > 30, "\(ink) pixels of ink after the name in \(row)")
    }

    @Test("nothing lost: every value, label, problem and note SystemSummary builds, the headline and the state line, are in a full card's accessibility label and value, for the fixture and every preset")
    func nothingLost() throws {
        for (name, model, instances) in try Self.worlds() {
            for instance in instances {
                for (app, component) in try Self.components(model, instance) {
                    let summary = SystemSummary(app: app, model: model)
                    let (label, value) = FarCastCard.accessibility(level: .full, summary: summary, component: component)
                    let card = "\(name) \(app.id)"
                    #expect(label.contains(SystemGlance.name(component.role)), "\(card)")
                    #expect(label.contains(summary.headlineText), "\(card)")
                    for alert in summary.alerts {
                        #expect(label.contains(Display.message(alert.title)), "\(card): \(alert.title)")
                    }
                    for fact in summary.facts {
                        #expect(value.contains(fact.value) && value.contains(fact.label), "\(card): \(fact.value) \(fact.label)")
                    }
                    for problem in summary.problems {
                        #expect(value.contains(problem), "\(card): \(problem)")
                    }
                    for line in summary.noteParts {
                        let words = line.map(\.text).joined()
                        #expect(value.contains(words), "\(card): \(words)")
                    }
                    #expect(value.hasSuffix(summary.stateLine), "\(card)")
                    #expect(!summary.stateLine.isEmpty && !summary.headline.isEmpty, "\(card)")
                }
            }
        }
    }

    @Test("a card and an app turn full at the same scale, 0.4, and a card turns a glance at an app's glance width; where an app shows a still frame a card shows a glance or a marker by its drawn width: across Camera.scales, sampled, every card, the map's panel width wide, and all three levels are seen")
    func levels() throws {
        let model = RenderHarness.model(try Fixtures.world())
        let territory = try #require(model.geometry.territories["atlas"]).frame
        let sheet = FarCastSheet(
            instance: "atlas", territory: territory,
            cardWidth: model.metrics.panel.width, heights: [.kernel: 386, .storage: 335, .boundary: 271, .monitor: 181], metrics: model.metrics
        )
        let screen = model.viewport.width
        let glance = MapLevels.glanceWidth(screenWidth: screen)
        let low = log(Camera.scales.lowerBound), high = log(Camera.scales.upperBound)
        var seen: Set<PanelLevel> = [], stills = 0
        for i in 0..<60 {
            let camera = Camera(center: CGPoint(x: territory.midX, y: territory.midY), scale: exp(low + (high - low) * CGFloat(i) / 59))
            // An app's panel drawn at this scale, as the map draws it.
            let drawnApp = CGSize(width: model.metrics.panel.width * camera.scale, height: model.metrics.panel.height * camera.scale)
            let app = AppLevel(scale: camera.scale, drawn: drawnApp, screenWidth: screen)
            for role in SystemGlance.order {
                let card = camera.screen(try #require(sheet.cards[role]), in: model.viewport)
                let level = PanelLevel.card(scale: camera.scale, drawnWidth: card.width, screenWidth: screen)
                #expect(abs(card.width - model.metrics.panel.width * camera.scale) < 1e-9, "\(camera.scale) \(role)")
                // Full exactly where an app is.
                #expect((level == .full) == (app == .full), "\(camera.scale) \(role): \(level), an app \(app)")
                #expect((level == .full) == (camera.scale >= MapLevels.full - 1e-9), "\(camera.scale) \(role)")
                // Short of it, a glance from an app's glance width, a
                // marker below, whatever an app shows there.
                if level != .full {
                    #expect(level == (card.width >= glance ? .glance : .marker), "\(camera.scale) \(role): \(level)")
                }
                if app == .still { stills += 1 }
                // An app's glance needs the width and a height; a card's,
                // the width alone.
                if app == .glance { #expect(level == .glance, "\(camera.scale) \(role)") }
                seen.insert(level)
            }
        }
        #expect(seen == [.marker, .glance, .full])
        #expect(stills > 0)
    }

    @Test("the glance's colour and line")
    func glances() throws {
        let fixture = FarCastSummaryTests.model(try Fixtures.world())
        func glance(_ model: WorldModel, _ instance: String, _ role: SystemRole) throws -> (parts: [String], tone: SystemGlance.Tone, summary: SystemSummary) {
            let (app, component) = try #require(try Self.components(model, instance).first { $0.component.role == role })
            let summary = SystemSummary(app: app, model: model)
            let all = SystemGlance(instanceID: instance, world: model.world, index: model.index)
            return (
                FarCastCard.glanceParts(summary: summary, component: component),
                FarCastCard.glanceTone(summary: summary, component: component, glance: all),
                summary
            )
        }
        // atlas's FatLine raises no signal; its headline's worst part, "1
        // refused", is red.
        let fatline = try glance(fixture, "atlas", .boundary)
        #expect(fatline.parts == ["3 lines out", "1 refused", "2 devices in"])
        #expect(fatline.tone == .critical)
        #expect(fatline.summary.headline[1].tone == .denied)
        // borealis's TechnoCore: the cost alert is the instance's, so the
        // level's warning colours it.
        let kernel = try glance(fixture, "borealis", .kernel)
        #expect(kernel.parts == ["level 90%", "1 app stopped"])
        #expect(kernel.tone == .warning)
        // A quiet card is said in the secondary text colour.
        #expect(try glance(fixture, "borealis", .monitor).tone == .secondary)
        // The signal's tone first: borealis's sealed DataSphere.
        #expect(try glance(fixture, "borealis", .storage).tone == .critical)
        // Not running, the state's words first, so the state is never
        // said in colour alone; and the two lines break between parts.
        let presets = try Presets.all()
        let stopped = FarCastSummaryTests.model(try #require(presets.first { $0.name == "FatLine stopped" }).world)
        let line = try glance(stopped, Presets.instance, .boundary)
        #expect(line.parts == ["stopped", "network not read"])
        #expect(line.tone == .critical)
        let lines = FarCastSheet.glanceLines(line.parts, width: 200) { CGFloat($0.count) * 6 }
        #expect(lines.first?.hasPrefix("stopped · ") == true)
        let starting = FarCastSummaryTests.model(try #require(presets.first { $0.name == "TechnoCore starting 1 of 2" }).world)
        #expect(try glance(starting, Presets.instance, .kernel).parts.first == "starting · 1 of 2 ready")
        #expect(try glance(starting, Presets.instance, .kernel).tone == .warning)
    }

    @Test("Copy is the card's spoken text with its state line")
    func copy() throws {
        for (name, model, instances) in try Self.worlds() {
            for instance in instances {
                for (app, component) in try Self.components(model, instance) {
                    let summary = SystemSummary(app: app, model: model)
                    let text = FarCastCard.copyText(summary: summary, component: component)
                    let card = "\(name) \(app.id)"
                    #expect(text.hasPrefix("\(SystemGlance.name(component.role)), \(SystemGlance.roleLine(component.role))"), "\(card)")
                    #expect(text.contains(summary.headlineText), "\(card)")
                    #expect(text.contains(summary.spoken), "\(card)")
                    #expect(text.hasSuffix("\n" + summary.stateLine), "\(card)")
                }
            }
        }
        let fixture = FarCastSummaryTests.model(try Fixtures.world())
        let (app, component) = try #require(try Self.components(fixture, "borealis").first { $0.component.role == .storage })
        #expect(FarCastCard.copyText(summary: SystemSummary(app: app, model: fixture), component: component) == """
            DataSphere, storage and keys
            sealed · 2 apps storing · 1 keeper needing attention
            borealis storage: K1 sealed
            2 apps storing here
            1 keeper
            1 keeper needing attention
            sealed storage
            Storing here: wiki, renderer.
            Keepers: pixel-phone, leaf expired.
            The provider holds encrypted blobs under opaque names. It still sees how many there are, how large each one is, the shape of the tree, and when each is read and written. DataSphere's README lists the rest.
            running
            """)
    }

    @Test("a card's height is measured the same twice, whatever the palette, grows with what the card says, is taller on a narrower screen, where its figures and notes stand in fewer columns, and is 0 for an app that is no component")
    func heights() throws {
        let fixture = FarCastSummaryTests.model(try Fixtures.world())
        let kernel = try #require(fixture.index.apps["atlas/farcast-system/technocore"])
        func height(_ app: Application, _ model: WorldModel, palette: Palette = .standard, width: CGFloat = 1120) -> CGFloat {
            FarCastCard.height(app: app, model: model, palette: palette, width: width, sides: EdgeInsets())
        }
        let once = height(kernel, fixture)
        #expect(height(kernel, fixture) == once)
        // The palette colours the card; it does not change its height.
        #expect(height(kernel, fixture, palette: Palette(PaletteSeed(shadowHue: 90, shadowChroma: 0.03, lightHue: 200, lightChroma: 0.1))) == once)
        let floor = FarCastSummaryTests.model(try RenderHarness.vector("at_floor"))
        let atFloor = height(try #require(floor.index.apps[Presets.id(.kernel)]), floor)
        #expect(atFloor > once)
        // Shrike says least, TechnoCore most.
        let shrike = height(try #require(fixture.index.apps["atlas/farcast-system/shrike"]), fixture)
        #expect(shrike < once)
        // On an upright phone TechnoCore's six figures take three rows of
        // two, and its notes one column: taller than in a Mac window.
        #expect(height(kernel, fixture, width: 402) > height(kernel, fixture, width: 1440) + 40)
        // An app that is not a component has no card.
        #expect(height(try #require(fixture.index.apps["atlas/home/notes"]), fixture) == 0)
    }

    @Test("a card's border: an alert's ring is 2.5 points in its severity, a target's not by an alert 3 points in focus blue, both 2 on a marker, and otherwise 1 point, half a point on a marker")
    func borders() {
        typealias Tone = FarCastCard.BorderTone
        func border(_ level: PanelLevel, _ alert: WorldAlert.Severity?, targeted: Bool = false, viaAlert: Bool = false, state: AppState = .running) -> (Tone, CGFloat, Bool) {
            let b = FarCastCard.border(level: level, alert: alert, targeted: targeted, viaAlert: viaAlert, state: state)
            return (b.tone, b.width, b.dashed)
        }
        for level in [PanelLevel.glance, .full] {
            // An alert names it.
            #expect(border(level, .critical) == (.severity(.critical), 2.5, false))
            #expect(border(level, .warning) == (.severity(.warning), 2.5, false))
            // An alert targeted it.
            #expect(border(level, .critical, targeted: true, viaAlert: true) == (.severity(.critical), 2.5, false))
            // Targeted otherwise: focus blue, even with an alert.
            #expect(border(level, nil, targeted: true) == (.focus, 3, false))
            #expect(border(level, .critical, targeted: true) == (.focus, 3, false))
            // Neither.
            #expect(border(level, nil) == (.stroke, 1, false))
        }
        #expect(border(.marker, .critical) == (.severity(.critical), 2, false))
        #expect(border(.marker, nil, targeted: true) == (.focus, 2, false))
        #expect(border(.marker, nil) == (.stroke, 0.5, false))
        // A state not read is dashed, unless the card is targeted.
        #expect(border(.full, nil, state: .unknown) == (.stroke, 1, true))
        #expect(border(.marker, .warning, state: .unknown) == (.severity(.warning), 2, true))
        #expect(border(.full, nil, targeted: true, state: .unknown) == (.focus, 3, false))
        for state in [AppState.running, .starting, .stopped, .notDeployed] {
            #expect(border(.glance, nil, state: state).2 == false)
        }
    }

    // MARK: - The sheet on the map

    @Test("the sheet's cards lie over the map and under nothing on it, an over-tier line and another instance's header row included, and the sheet never lies in its own header row")
    func zOrder() throws {
        typealias Drawn = NameKnockoutTests.Drawn
        let viewport = FarCastMenuTests.mac
        // Tall pages, so atlas's sheet hangs past atlas's foot, and a third
        // app in borealis's lab, so borealis reaches under the sheet: it
        // lies on borealis's header row.
        let model = try FarCastMenuTests.model(heights: FarCastMenuTests.tall, world: try Self.widened())
        model.show(.world)
        let library = WallpaperLibrary(seed: 1, builtIn: nil)
        func screen() throws -> Drawn {
            try WallpaperTests.render(WorldScreen(model: model, library: library), size: viewport)
        }
        func at(_ drawn: Drawn, _ p: CGPoint) -> (Double, Double, Double) {
            drawn.pixels.rgb(Int(p.x * 2), Int(p.y * 2))
        }
        // The middle of the screen, clear of the HUD: its top bar and alerts,
        // the legend and the minimap.
        let clear = CGRect(x: 340, y: 90, width: 820, height: 590)

        let closed = try screen()
        model.filter = .off
        let unlined = try screen()
        model.filter = .all
        let camera = model.camera
        model.toggleFarCast("atlas")
        // Opening flies to the sheet's view; the whole world is shown again
        // for what follows.
        #expect(model.flight?.path.to == model.view(of: .farcast("atlas")))
        model.show(.world)
        #expect(model.camera == camera && model.flight == nil)
        let open = try screen()
        let sheet = try #require(model.farcastSheet)
        let panel = try NameKnockoutTests.paint(Palette.standard.panel)
        let atlas = try #require(model.geometry.territories["atlas"])
        let borealis = try #require(model.geometry.territories["borealis"])
        try #require(sheet.frame.maxY > borealis.header.maxY && sheet.frame.intersects(borealis.header), "the sheet at \(sheet.frame) misses borealis's header row at \(borealis.header)")

        // Where the header rows are drawn.
        let published = HeaderLadderTests.Published()
        _ = try WallpaperTests.render(
            WorldViewport(model: model, wallpapers: []).overlayPreferenceValue(HeaderFrames.self) { frames in
                GeometryReader { proxy in published.record(frames, in: proxy) }
            },
            size: viewport
        )
        let chip = try #require(published.frames.first { $0.instance == "atlas" && $0.part == .chip })
        let button = try #require(published.frames.first { $0.instance == "atlas" && $0.part == .button })
        let layout = try FarCastDepthTests.layout(
            model, at: camera, viewport: viewport,
            header: FarCastSheetLayer.HeaderRow(chip: chip.rect, button: button.rect, anchorWidth: button.anchorWidth)
        )
        let tail = try #require(layout.tail)

        // The sheet drawn alone. Inside a card, clear of the title row and
        // of the card's edge, the screen is the sheet as it is drawn alone:
        // a card is opaque, and nothing on the map is drawn over it. The
        // ground between and round the cards is glass, which an offscreen
        // render does not draw as a window does (drawn alone, not at all),
        // so the ground is not checked here.
        let alone = try WallpaperTests.render(
            FarCastSheetLayer(model: model, camera: camera, viewport: viewport, headers: [:], reduceMotion: true), size: viewport
        )
        let insides = layout.cards.values.map { $0.insetBy(dx: 3, dy: 3) }
        func onCard(_ p: CGPoint) -> Bool {
            insides.contains { $0.contains(p) } && !layout.title.insetBy(dx: -1, dy: -1).contains(p)
        }

        // An over-tier line under a card: a point on a line that crosses a
        // wall, inside a card by 20 units, clear of the title row. Closed, a
        // line is drawn there; open, the card is.
        var found: (id: String, point: CGPoint)?
        search: for connection in model.world.connections where connection.crossesWall {
            guard let route = model.routes[connection.id] else { continue }
            for segment in route.segments {
                for t in stride(from: 0.0, through: 1.0, by: 0.001) {
                    let w = segment.point(at: t)
                    guard sheet.cards.values.contains(where: { $0.insetBy(dx: 20, dy: 20).contains(w) }),
                          !sheet.titleBand.insetBy(dx: -20, dy: -20).contains(w) else { continue }
                    let p = camera.screen(w, in: viewport)
                    guard clear.contains(p), onCard(p), NameKnockoutTests.differs(at(closed, p), at(unlined, p)) else { continue }
                    found = (connection.id, p)
                    break search
                }
            }
        }
        let (line, point) = try #require(found, "no line that crosses a wall runs under a card")
        #expect(!NameKnockoutTests.differs(at(open, point), at(alone, point)), "\(line) shows through a card at \(point): \(at(open, point))")

        // Every card, as it is drawn alone: nothing on the map is drawn over
        // it, the lines over the panels and borealis's header row included.
        var checked = 0
        var differ: [String] = []
        for inside in insides {
            let (xs, ys) = NameKnockoutTests.pixels(inside: inside.intersection(clear), open)
            for y in ys where y % 2 == 0 {
                for x in xs where x % 2 == 0 && onCard(CGPoint(x: (Double(x) + 0.5) / 2, y: (Double(y) + 0.5) / 2)) {
                    checked += 1
                    if NameKnockoutTests.differs(open.pixels.rgb(x, y), alone.pixels.rgb(x, y)) { differ.append("(\(x), \(y))") }
                }
            }
        }
        #expect(checked > 2000 && differ.isEmpty, "the map shows over a card at \(differ.count) of \(checked) pixels: \(differ.prefix(6))")
        // borealis's header row, where a card lies over it: the card's,
        // where it was borealis's closed.
        let row = camera.screen(borealis.header, in: viewport).intersection(clear)
        let (rx, ry) = NameKnockoutTests.pixels(inside: row, open)
        var covered = 0, shown = 0
        for y in ry {
            for x in rx where onCard(CGPoint(x: (Double(x) + 0.5) / 2, y: (Double(y) + 0.5) / 2)) {
                if NameKnockoutTests.differs(closed.pixels.rgb(x, y), alone.pixels.rgb(x, y)) { covered += 1 }
                if NameKnockoutTests.differs(open.pixels.rgb(x, y), alone.pixels.rgb(x, y)) { shown += 1 }
            }
        }
        #expect(covered > 100 && shown == 0, "borealis's header row under a card: \(covered) pixels covered, \(shown) shown")

        // atlas's own chip, as it was closed.
        let (cx, cy) = NameKnockoutTests.pixels(inside: chip.rect, open)
        var changed = 0
        for y in cy {
            for x in cx where NameKnockoutTests.differs(open.pixels.rgb(x, y), closed.pixels.rgb(x, y)) {
                changed += 1
            }
        }
        #expect(!cx.isEmpty && changed == 0, "atlas's chip changed at \(changed) pixels")

        // atlas's header row above the tail, across the sheet: the ground's
        // colour nowhere it was not already (a few of the chip's text's
        // smoothed pixels are), and as it was closed but for the button,
        // which shows the menu open.
        let foot = TerritoryLabel.row(camera.screen(atlas.header, in: viewport), scale: camera.scale, unit: model.metrics.unit)
        let above = CGRect(x: layout.ground.minX, y: foot.lowerBound, width: layout.ground.width, height: tail.apex.y - 1 - foot.lowerBound)
        let (ax, ay) = NameKnockoutTests.pixels(inside: above, open)
        var ground = 0, moved = 0
        for y in ay {
            for x in ax {
                let p = CGPoint(x: (Double(x) + 0.5) / 2, y: (Double(y) + 0.5) / 2)
                if !NameKnockoutTests.differs(open.pixels.rgb(x, y), panel), NameKnockoutTests.differs(closed.pixels.rgb(x, y), panel) { ground += 1 }
                if !button.rect.insetBy(dx: -2, dy: -2).contains(p), NameKnockoutTests.differs(open.pixels.rgb(x, y), closed.pixels.rgb(x, y)) { moved += 1 }
            }
        }
        #expect(!ax.isEmpty && !ay.isEmpty, "the header row above the tail: \(above)")
        #expect(ground == 0, "the ground is drawn in atlas's header row at \(ground) pixels")
        #expect(moved == 0, "atlas's header row changed at \(moved) pixels")
    }

    @Test("the cards are opaque at marker, glance and full, a stopped one's faded glance and marker too: drawn over red and over blue, a card's inside is the same")
    func opaqueCards() throws {
        let presets = try Presets.all()
        let stopped = try #require(presets.first { $0.name == "FatLine stopped" }).world
        let cases: [(String, WorldModel, String)] = [
            ("fixture", try FarCastMenuTests.model(), "borealis"),
            ("FatLine stopped", try FarCastMenuTests.model(world: stopped), Presets.instance),
        ]
        var checked = 0
        for (name, model, instance) in cases {
            model.toggleFarCast(instance)
            let sheet = try #require(model.farcastSheet)
            for scale: CGFloat in [0.1, 0.15, 0.3] {
                let viewport = CGSize(width: (sheet.frame.width * scale + 40).rounded(.up), height: (sheet.frame.height * scale + 40).rounded(.up))
                let camera = try FarCastDepthTests.still(model, on: CGPoint(x: sheet.frame.midX, y: sheet.frame.midY), scale: scale)
                let layout = try FarCastDepthTests.layout(model, at: camera, viewport: viewport)
                func drawn(over color: Color) throws -> NameKnockoutTests.Drawn {
                    try WallpaperTests.render(
                        ZStack { color; FarCastSheetLayer(model: model, camera: camera, viewport: viewport, headers: [:], reduceMotion: true) },
                        size: viewport
                    )
                }
                let red = try drawn(over: .red), blue = try drawn(over: .blue)
                for role in FarCastSheet.order {
                    let card = try #require(layout.cards[role])
                    let at = "\(name) \(role) at \(scale), \(String(describing: layout.levels[role]))"
                    // Inside its rounded corners, clear of its edge and of the
                    // title row.
                    let inside = card.insetBy(dx: 3, dy: 3)
                    let shape = Path(roundedRect: inside, cornerRadius: layout.cardRadius, style: .continuous)
                    let (xs, ys) = NameKnockoutTests.pixels(inside: inside, red)
                    var differ = 0
                    for y in ys where y % 2 == 0 {
                        for x in xs where x % 2 == 0 {
                            let p = CGPoint(x: (Double(x) + 0.5) / 2, y: (Double(y) + 0.5) / 2)
                            guard shape.contains(p), !layout.title.contains(p) else { continue }
                            checked += 1
                            if NameKnockoutTests.differs(red.pixels.rgb(x, y), blue.pixels.rgb(x, y)) { differ += 1 }
                        }
                    }
                    #expect(!xs.isEmpty && !ys.isEmpty && differ == 0, "\(at): \(differ) pixels show what is under the card")
                }
            }
        }
        #expect(checked > 3000, "\(checked)")
    }

    @Test("each card is one element: its label at marker, glance and full; its default action frames it")
    func cardElements() throws {
        let model = try FarCastMenuTests.model()
        model.toggleFarCast("borealis")
        let glance = try #require(model.glances["borealis"])
        for role in SystemGlance.order {
            let card = try #require(model.farcastCards[role])
            let app = try #require(model.index.apps[card.appID])
            let summary = SystemSummary(app: app, model: model, palette: .standard)
            let component = try #require(glance.component(role))
            for level in [PanelLevel.marker, .glance, .full] {
                let expected = FarCastCard.accessibility(level: level, summary: summary, component: component)
                let said = FarCastSheetLayer.accessibility(card, level: level)
                #expect(said.label == expected.label && said.value == expected.value, "\(role) at \(level)")
                #expect(level == .full ? !said.value.isEmpty : said.value.isEmpty, "\(role) at \(level)")
            }
        }
        let storage = try #require(model.farcastCards[.storage])
        #expect(FarCastSheetLayer.accessibility(storage, level: .marker).label == "DataSphere, running, borealis storage: K1 sealed")
        // The default action is the tap's: it targets the card and frames it.
        model.frameCard(.monitor)
        #expect(model.farcastSurface == WorldModel.FarCastOpen(instance: "borealis", target: .monitor, viaAlert: false))
        let framed = try #require(model.fitted(.card(FarCastMenuTests.shrike)))
        #expect(model.camera == model.reach.clamped(framed))
        // The sheet's own words, as VoiceOver reads it and its title row says
        // it all.
        #expect(FarCastSheetLayer.titleWords(glance: glance, instance: model.world.instances.first { $0.id == "borealis" }, source: model.world.source, name: "borealis")
            == "FarCast in borealis · 4 of 4 running · storage sealed")
        let atlas = try #require(model.glances["atlas"])
        #expect(FarCastSheetLayer.titleWords(glance: atlas, instance: nil, source: .fixture, name: "atlas") == "FarCast in atlas · 4 of 4 running")
    }

    @Test("the title row's ladder: with a phrase it outlasts the instance's name, and the last rung is FarCast cut")
    func titleLadder() {
        typealias Rung = FarCastSheetLayer.TitleRung
        #expect(FarCastSheetLayer.titleLadder(phrase: true, more: true, read: true) == [
            Rung(named: true, count: true, phrase: .withMore, read: true), Rung(named: true, count: true, phrase: .withMore),
            Rung(named: true, phrase: .withMore), Rung(phrase: .withMore), Rung(phrase: .alone), Rung(phrase: .cut),
            Rung(), Rung(cut: true),
        ])
        #expect(FarCastSheetLayer.titleLadder(phrase: true, more: false, read: false) == [
            Rung(named: true, count: true, phrase: .withMore), Rung(named: true, phrase: .withMore), Rung(phrase: .withMore),
            Rung(phrase: .cut), Rung(), Rung(cut: true),
        ])
        #expect(FarCastSheetLayer.titleLadder(phrase: false, more: false, read: true) == [
            Rung(named: true, count: true, read: true), Rung(named: true, count: true), Rung(named: true), Rung(), Rung(cut: true),
        ])
    }

    @Test("a marker's name is drawn on its own marker, where that holds its ink, cut to the sheet's width less 6, and nowhere else on the sheet: not on another card, the ground between them or the title row, whose words are not drawn at marker level; the ground is the sheet's")
    func markerNames() throws {
        let viewport = FarCastMenuTests.mac
        let model = try FarCastMenuTests.model()
        model.toggleFarCast("atlas")
        let sheet = try #require(model.farcastSheet)
        let ink = try NameKnockoutTests.paint(Palette.standard.text)
        // atlas's cards, tallest first: DataSphere's 263 units, TechnoCore's
        // 215, FatLine's 196, Shrike's 169. A marker holds its name's ink
        // from the scale its height is `markerNameHeight`: only DataSphere's
        // halfway between its scale and TechnoCore's, every one 5% past
        // Shrike's. Both are far out: the markers at least 30 points wide,
        // narrower than the sheet moves at its depth from.
        let tallest = FarCastSheet.order.compactMap { sheet.cards[$0]?.height }.sorted(by: >)
        let least = FarCastSheetLayer.markerNameHeight
        let one = (least / tallest[0] + least / tallest[1]) / 2, all = least / tallest[3] * 1.05
        try #require(
            tallest.count == 4 && sheet.cardWidth * one >= 30 && FarCastSheet.depthRamp(scale: all, cardWidth: sheet.cardWidth) == 0,
            "\(tallest), \(one), \(all)"
        )
        var namedAt: [CGFloat: Int] = [:]
        for scale: CGFloat in [one, all] {
            let camera = Camera(center: CGPoint(x: sheet.frame.midX, y: sheet.frame.midY), scale: scale)
            let layout = try FarCastDepthTests.layout(model, at: camera, viewport: viewport)
            #expect(layout.levels.count == 4 && layout.levels.values.allSatisfy { $0 == .marker }, "at \(scale)")
            // Far out the sheet neither hangs nor moves at its depth: it is
            // drawn where the map puts it.
            #expect(model.farcastShift(at: camera)?.offset == .zero, "at \(scale)")
            let frame = camera.screen(sheet.frame, in: viewport)
            #expect(NameKnockoutTests.same(layout.ground, frame), "at \(scale): \(layout.ground)")
            for role in FarCastSheet.order {
                let marker = try #require(layout.cards[role])
                #expect(marker.width >= 30, "a marker \(marker.width) wide at \(scale) has no name")
                // Centred on its marker and cut to the sheet's width less
                // 6, a name keeps 3 points inside each side.
                let width = FarCastSheet.markerNameWidth(cardWidth: marker.width, scale: scale, side: sheet.side)
                #expect(abs(width - (sheet.frame.width * scale - 6)) < 1e-9, "\(role) at \(scale)")
                #expect(abs((marker.midX - width / 2) - (frame.minX + 3)) < 1e-6 && abs((marker.midX + width / 2) - (frame.maxX - 3)) < 1e-6, "\(role) at \(scale)")
            }
            // Drawn over black: the names' colour on each named marker,
            // within its height and the halo's 1.5 points, and nowhere else
            // on the sheet.
            let drawn = try WallpaperTests.render(
                ZStack { Color.black; FarCastSheetLayer(model: model, camera: camera, viewport: viewport, headers: [:], reduceMotion: true) },
                size: viewport
            )
            /// The pixels of a name's colour in `rect`, but on any marker of
            /// `others`, which may carry its own name.
            func names(in rect: CGRect, except others: [CGRect] = []) -> Int {
                let (xs, ys) = NameKnockoutTests.pixels(inside: rect, drawn)
                var count = 0
                for y in ys {
                    for x in xs where !NameKnockoutTests.differs(drawn.pixels.rgb(x, y), ink) {
                        let p = CGPoint(x: (Double(x) + 0.5) / 2, y: (Double(y) + 0.5) / 2)
                        if !others.contains(where: { $0.contains(p) }) { count += 1 }
                    }
                }
                return count
            }
            var rows: [CGRect] = []
            for role in FarCastSheet.order {
                let marker = try #require(layout.cards[role])
                let row = CGRect(x: frame.minX, y: marker.minY - 1.5, width: frame.width, height: marker.height + 3)
                rows.append(row)
                let named = FarCastSheetLayer.named(marker, level: .marker)
                namedAt[scale, default: 0] += named ? 1 : 0
                // A row reaches 1.5 points past its marker, over the next
                // marker where the 20 units between them are drawn under 3
                // points: there the next marker's own name's ink may reach
                // its top, as DataSphere's does under TechnoCore's row at the
                // first scale. The other markers are left out of the row.
                let others = FarCastSheet.order.filter { $0 != role }.compactMap { layout.cards[$0] }
                let count = names(in: row, except: others)
                #expect(named ? count > 10 : count == 0, "\(role) at \(scale), named \(named): \(count) pixels of a name's colour on its row")
            }
            // The rest of the sheet, outside every row: the title row, the
            // gaps and the ground under the last card. Two rows overlap where
            // the gap between their markers, 20 units, is drawn under the
            // halo's 1.5 points a side.
            var rest: [(top: CGFloat, foot: CGFloat)] = []
            var reached = frame.minY
            for row in rows.sorted(by: { $0.minY < $1.minY }) {
                if row.minY > reached { rest.append((reached, row.minY)) }
                reached = max(reached, row.maxY)
            }
            if frame.maxY > reached { rest.append((reached, frame.maxY)) }
            var elsewhere = 0
            for (top, foot) in rest {
                elsewhere += names(in: CGRect(x: frame.minX, y: top, width: frame.width, height: foot - top))
            }
            #expect(elsewhere == 0, "at \(scale): \(elsewhere) pixels of a name's colour off the markers")
        }
        // At the first only DataSphere's marker, atlas's tallest, holds a
        // name; at the second every one does.
        #expect(namedAt[one] == 1 && namedAt[all] == 4, "\(namedAt)")
        // At the first TechnoCore's name is wider than the sheet: it is cut.
        #expect(
            FarCastSheetLayer.textWidth("TechnoCore", size: 10)
                > FarCastSheet.markerNameWidth(cardWidth: sheet.cardWidth * one, scale: one, side: sheet.side)
        )
        // Glances have no names on them, and the ground is the sheet's, as
        // drawn: moved by its shift.
        let camera = Camera(center: CGPoint(x: sheet.frame.midX, y: sheet.frame.midY), scale: 0.15)
        let layout = try FarCastDepthTests.layout(model, at: camera, viewport: viewport)
        let offset = try #require(model.farcastShift(at: camera)).offset
        #expect(layout.levels.values.allSatisfy { $0 == .glance })
        #expect(layout.cards.values.allSatisfy { !FarCastSheetLayer.named($0, level: .glance) })
        #expect(NameKnockoutTests.same(layout.ground, camera.screen(sheet.frame, in: viewport).offsetBy(dx: offset.dx, dy: offset.dy)), "\(layout.ground)")
    }

    @Test("a marker is filled in its state's colour and carries an alert on its border")
    func markerColours() throws {
        // A Mac's width: a card turns a glance at 0.08 × 1440 = 115.2
        // points (`MapLevels.glanceWidth`).
        let viewport = CGSize(width: 1440, height: 400)
        let model = try FarCastMenuTests.model()
        model.toggleFarCast("borealis")
        let sheet = try #require(model.farcastSheet)
        // A marker 112 points wide, nearly as wide as a marker is drawn on
        // this screen, so its inside shows on each side of its name, which
        // lies on it: the cards, the window's width, at 112 / 1440.
        let camera = Camera(center: CGPoint(x: sheet.frame.midX, y: sheet.frame.midY), scale: 112 / sheet.cardWidth)
        let layout = try FarCastDepthTests.layout(model, at: camera, viewport: viewport)
        let marker = try #require(layout.cards[.storage])
        let name = FarCastSheetLayer.textWidth("DataSphere", size: 10, weight: .medium)
        #expect(layout.levels[.storage] == .marker && FarCastSheetLayer.named(marker, level: .marker) && marker.width - name > 40, "\(marker), \(name)")
        #expect(model.farcastCards[.storage]?.state == .running && model.farcastCards[.storage]?.alert == .critical)
        let drawn = try WallpaperTests.render(
            FarCastSheetLayer(model: model, camera: camera, viewport: viewport, headers: [:], reduceMotion: true), size: viewport
        )
        let palette = Palette.standard
        let fill = try WallpaperTests.render(
            ZStack { palette.panel; palette.state(.running).opacity(0.8) }, size: CGSize(width: 4, height: 4)
        ).pixels.rgb(4, 4)
        let critical = try NameKnockoutTests.paint(palette.critical)
        // Inside, clear of its border, on each side of its name and its
        // halo, 4 points clear: its state's colour at 0.8 over the ground.
        let inside = marker.insetBy(dx: 4, dy: 4)
        let words = CGRect(x: marker.midX - name / 2 - 4, y: inside.minY, width: name + 8, height: inside.height)
        let (xs, ys) = NameKnockoutTests.pixels(inside: inside, drawn)
        var unlike = 0, sampled = 0
        for y in ys {
            for x in xs where !words.contains(CGPoint(x: (Double(x) + 0.5) / 2, y: (Double(y) + 0.5) / 2)) {
                sampled += 1
                if NameKnockoutTests.differs(drawn.pixels.rgb(x, y), fill) { unlike += 1 }
            }
        }
        #expect(sampled > 2000 && ys.count > 20 && unlike == 0, "the marker's inside is not its state's colour at \(unlike) of \(sampled) pixels")
        // Its border, a point in from each side: the alert's critical
        // colour.
        var points: [CGPoint] = []
        for y in stride(from: inside.minY, to: inside.maxY, by: 4) {
            points += [CGPoint(x: marker.minX + 1, y: y), CGPoint(x: marker.maxX - 1, y: y)]
        }
        points.append(CGPoint(x: marker.midX, y: marker.maxY - 1))
        let off = points.filter { NameKnockoutTests.differs(drawn.pixels.rgb(Int($0.x * 2), Int($0.y * 2)), critical) }
        #expect(points.count > 8 && off.isEmpty, "the border is not critical at \(off)")
    }

    // MARK: - Links, Copy and VoiceOver

    @Test("a card's links are its notes' app and device names, once each, in the notes' order, and its actions are 'Copy' and 'Show <name>' for each")
    func links() throws {
        let model = try FarCastMenuTests.model()
        model.toggleFarCast("atlas")
        func card(_ role: SystemRole) throws -> FarCastCardText { try #require(model.farcastCards[role]) }
        #expect(try card(.storage).links.map(\.name) == ["notes", "photos", "forge", "ubuntu-vm"])
        #expect(try card(.storage).links.map(\.url.absoluteString) == [
            "farsight://app/atlas/home/notes", "farsight://app/atlas/home/photos", "farsight://app/atlas/dev/forge", "farsight://device/ubuntu-vm",
        ])
        #expect(try card(.storage).actionNames == ["Copy", "Show notes", "Show photos", "Show forge", "Show ubuntu-vm"])
        // "Coming in: This Mac, your tunnel; ubuntu-vm, keeper."
        #expect(try card(.boundary).actionNames == ["Copy", "Show This Mac", "Show ubuntu-vm"])
        #expect(try card(.monitor).actionNames == ["Copy", "Show forge"])
        // atlas stopped nothing: TechnoCore names nothing.
        #expect(try card(.kernel).actionNames == ["Copy"])

        // Everywhere: each name a note links, once, and nothing else; each
        // one the model can follow.
        for (name, model, instances) in try Self.worlds() {
            for instance in instances {
                model.toggleFarCast(instance)
                for role in SystemGlance.order {
                    guard let card = model.farcastCards[role], let app = model.index.apps[card.appID] else { continue }
                    var linked: [String] = []
                    for case .link(let text, let url) in SystemSummary(app: app, model: model).noteParts.joined() where !linked.contains(url.absoluteString) {
                        linked.append(url.absoluteString)
                        #expect(card.links.contains(FarCastCardText.Link(name: text, url: url)), "\(name) \(card.appID): \(text)")
                    }
                    #expect(card.links.map(\.url.absoluteString) == linked, "\(name) \(card.appID)")
                    #expect(card.actionNames == ["Copy"] + card.links.map { "Show " + $0.name }, "\(name) \(card.appID)")
                    for link in card.links {
                        let target = try #require(SystemSummary.target(of: link.url), "\(name) \(link.url)")
                        #expect(target.kind == "app" ? model.index.apps[target.id] != nil : model.index.devices[target.id] != nil, "\(name) \(link.url)")
                    }
                }
            }
        }
    }

    @Test(
        "on the Mac, the sheet is one container read right after its instance's label, each card one button element with its level's label, its default action framing it, and its actions 'Copy' and 'Show …'",
        .enabled(if: LegendFilterTests.onTheMac, "NSHostingView's accessibility tree; an iOS test run has no window scene")
    )
    func accessibilityTree() throws {
        #if os(macOS)
        // AppKit builds SwiftUI's accessibility tree only for an assistive
        // client. The test says it is one, as VoiceOver does, through the
        // application's AXEnhancedUserInterface attribute, and says it no
        // longer is when it ends. It never performs "Copy", which would
        // write the clipboard of the machine it runs on.
        let app = NSApplication.shared
        let key = "accessibilityEnhancedUserInterface"
        try #require(
            app.responds(to: Selector(("setAccessibilityEnhancedUserInterface:"))),
            "AppKit no longer takes AXEnhancedUserInterface here; walk the sheet with VoiceOver instead"
        )
        let was = (app.value(forKey: key) as? Bool) ?? false
        app.setValue(true, forKey: key)
        defer { app.setValue(was, forKey: key) }

        func children(_ element: AnyObject) -> [AnyObject] { (element.value(forKey: "accessibilityChildren") as? [AnyObject]) ?? [] }
        func label(_ element: AnyObject) -> String { (element.value(forKey: "accessibilityLabel") as? String) ?? "" }
        func value(_ element: AnyObject) -> String { (element.value(forKey: "accessibilityValue") as? String) ?? "" }
        func axRole(_ element: AnyObject) -> String { (element.value(forKey: "accessibilityRole") as? String) ?? "" }
        func actions(_ element: AnyObject) -> [NSAccessibilityCustomAction] {
            (element.value(forKey: "accessibilityCustomActions") as? [NSAccessibilityCustomAction]) ?? []
        }

        let model = try FarCastMenuTests.model()
        model.show(.instance("atlas"))
        model.toggleFarCast("atlas")
        // Opening flies to the sheet's view, where the cards are full; the
        // instance's view is shown again, where they are glances.
        #expect(model.flight?.path.to == model.view(of: .farcast("atlas")))
        model.show(.instance("atlas"))
        let host = LegendFilterTests.Host(WorldScreen(model: model, library: WallpaperLibrary(seed: 1, builtIn: nil)), size: FarCastMenuTests.mac)
        host.settle()
        let glance = try #require(model.glances["atlas"])
        let words = FarCastSheetLayer.titleWords(glance: glance, instance: nil, source: .fixture, name: "atlas")
        #expect(words == "FarCast in atlas · 4 of 4 running")

        /// The sheet's container among the hosting view's elements, and the
        /// element read just before it, if one is.
        func sheet() throws -> (sheet: AnyObject, before: AnyObject?) {
            let top = children(host.root)
            let i = try #require(top.firstIndex { label($0) == words }, "no element is labelled '\(words)' among \(top.map(label))")
            return (top[i], i > 0 ? top[i - 1] : nil)
        }
        let (container, read) = try sheet()
        let before = try #require(read, "the sheet is read first")
        // Just before it, atlas's label: its chip, then its FarCast button.
        let row = children(before)
        #expect(row.count == 2 && label(row.first ?? before).hasPrefix("atlas, ") && label(row.last ?? before) == glance.spoken, "\(row.map(label))")
        #expect(actions(container).map(\.name).contains("Close"))

        // Four buttons, in the cards' order, each labelled for its level.
        let camera = model.camera
        let sheetValue = try #require(model.farcastSheet)
        let layout = FarCastSheetLayer.layout(
            sheetValue, camera: camera, viewport: FarCastMenuTests.mac, screenWidth: FarCastMenuTests.mac.width, metrics: model.metrics,
            header: nil, shift: model.farcastShift(at: camera), sides: model.cardSides
        )
        let cards = children(container)
        try #require(cards.count == 4, "\(cards.map(label))")
        for (element, role) in zip(cards, FarCastSheet.order) {
            let card = try #require(model.farcastCards[role])
            let level = try #require(layout.levels[role])
            let said = FarCastSheetLayer.accessibility(card, level: level)
            #expect(axRole(element) == NSAccessibility.Role.button.rawValue, "\(role)")
            #expect(label(element) == said.label && value(element) == said.value, "\(role) at \(level): \(label(element))")
            // AppKit lists them last first; the set is the card's.
            #expect(Set(actions(element).map(\.name)) == Set(card.actionNames), "\(role): \(actions(element).map(\.name))")
        }
        #expect(Set(layout.levels.values) == [.glance])

        // The default action frames the card, as a tap does.
        let pressed = (cards[3] as AnyObject).accessibilityPerformPress?()
        #expect(pressed == true)
        #expect(model.farcastSurface?.target == .monitor)

        // Full: DataSphere framed, at one to one, with its value and every
        // link's action. atlas's header row is above the screen, and the
        // sheet is read first.
        model.frameCard(.storage)
        model.show(.card("atlas/farcast-system/datasphere"))
        host.settle()
        let framed = children(try sheet().sheet)
        let storage = try #require(model.farcastCards[.storage])
        let element = try #require(framed.first { label($0).hasPrefix("DataSphere, ") })
        let full = FarCastSheetLayer.accessibility(storage, level: .full)
        #expect(label(element) == full.label && value(element) == full.value && !full.value.isEmpty)
        #expect(Set(actions(element).map(\.name)) == ["Copy", "Show notes", "Show photos", "Show forge", "Show ubuntu-vm"])
        // "Show notes" is a link's tap: it closes the menu and focuses notes.
        let show = try #require(actions(element).first { $0.name == "Show notes" })
        #expect(show.handler?() == true)
        #expect(model.farcastSurface == nil && model.focus == "atlas/home/notes")
        #endif
    }
}
