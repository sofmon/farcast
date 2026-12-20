import CoreGraphics
import Foundation
import Testing
@testable import FarSightCore
import FarSightFixtures

/// The sheet of FarCast's cards as a value (the spec's §14.2), and the
/// drawing's pure rules it carries (§14.3, §14.5). Territories are built
/// by hand here.
@Suite("The sheet of FarCast's cards")
struct FarCastSheetTests {
    typealias Sheet = FarCastSheet

    /// The map's sizes the sheets here are laid out with, but where a test
    /// names others.
    static let metrics = MapMetrics.reference

    /// A territory whose content, inside the wall's side insets of
    /// `metrics`, is `content` wide.
    static func territory(
        content: CGFloat, metrics: MapMetrics = metrics, x: CGFloat = 1000, y: CGFloat = 2000, height: CGFloat = 2500
    ) -> CGRect {
        CGRect(x: x, y: y, width: content + 2 * metrics.territoryInset.side, height: height)
    }

    /// The cards' pages' heights, in layout points, title bar not included:
    /// borealis's as the approved mockup measured them, atlas's
    /// illustrative.
    static let atlasPages: [SystemRole: CGFloat] = [.kernel: 183, .storage: 231, .boundary: 164, .monitor: 137]
    static let borealisPages: [SystemRole: CGFloat] = [.kernel: 220, .storage: 260, .boundary: 180, .monitor: 160]

    /// The cards' heights, as the UI measures them: each page under its
    /// 32-point title bar. atlas's are 215, 263, 196 and 169; borealis's
    /// 252, 292, 212 and 192.
    static let atlas = atlasPages.mapValues { Sheet.cardTitleBar + $0 }
    static let borealis = borealisPages.mapValues { Sheet.cardTitleBar + $0 }

    /// The sheet's height for cards `heights` tall: its 44-unit title band,
    /// the cards, 20 between each two of the four, and 20 under the last.
    static func height(_ heights: [SystemRole: CGFloat]) -> CGFloat {
        44 + Sheet.order.reduce(0) { $0 + (heights[$1] ?? 0) } + 3 * 20 + 20
    }

    /// Six points a character, as a test's ruler.
    static func measure(_ text: String) -> CGFloat {
        CGFloat(text.count) * 6
    }

    /// An upright iPhone's map, a Mac window's and the reference size's.
    static let screens = [
        MapMetrics(viewport: CGSize(width: 402, height: 874)), MapMetrics.reference, MapMetrics(viewport: CGSize(width: 1440, height: 900)),
    ]

    @Test("a card is exactly its measured height, its 32-point title bar and its page laid out at its width, with no reserve and no rounding, and the cards' width wide, at every screen's width")
    func cardHeight() throws {
        #expect(Sheet.cardTitleBar == 32)
        #expect(Sheet.inset == 20 && Sheet.titleBand == 44 && Sheet.cardGap == 20 && Sheet.bottom == 20)
        // Fractions and a card shorter than its bar are taken as they are.
        let heights: [SystemRole: CGFloat] = [.kernel: 215, .storage: 263.5, .boundary: 32.25, .monitor: 0.5]
        for metrics in Self.screens {
            let width = metrics.panel.width
            let sheet = Sheet(
                instance: "a", territory: Self.territory(content: 4 * width, metrics: metrics), cardWidth: width, heights: heights, metrics: metrics
            )
            #expect(sheet.cardWidth == width, "\(width)")
            for role in Sheet.order {
                let card = try #require(sheet.cards[role])
                #expect(card.height == heights[role] && card.width == width, "\(width) \(role): \(card)")
            }
        }
    }

    @Test("one column at every width: TechnoCore, DataSphere, FatLine, Shrike top to bottom, each the cards' width wide at the sheet's left edge + 20, 20 apart, the first under the 44-unit title band, 20 over the sheet's foot")
    func oneColumn() throws {
        #expect(Sheet.order == [.kernel, .storage, .boundary, .monitor])
        #expect(Sheet.order != SystemRole.allCases)
        let width = Self.metrics.panel.width
        // From a content just wide enough for a card and its two insets to
        // where two columns would once have begun, and on.
        for content in [width + 40, 2380, 2400, 4040, 8000] {
            let sheet = Sheet(instance: "a", territory: Self.territory(content: content), cardWidth: width, heights: Self.atlas, metrics: Self.metrics)
            let rects = try Sheet.order.map { try #require(sheet.cards[$0]) }
            #expect(sheet.cards.count == 4 && sheet.side == 20)
            #expect(rects.allSatisfy { $0.minX == sheet.frame.minX + 20 && $0.width == width }, "\(content)")
            #expect(rects.map(\.height) == [215, 263, 196, 169], "\(content)")
            #expect(rects.first?.minY == sheet.frame.minY + 44, "\(content)")
            #expect(zip(rects, rects.dropFirst()).allSatisfy { $1.minY == $0.maxY + 20 }, "\(content)")
            #expect(rects.last.map { sheet.frame.maxY - $0.maxY } == 20, "\(content)")
        }
    }

    @Test("a missing height, or one that is not a finite positive number, makes a card its title bar alone")
    func badHeights() {
        let heights: [SystemRole: CGFloat] = [.storage: .nan, .boundary: -40, .monitor: .infinity]
        let width = Self.metrics.panel.width
        let sheet = Sheet(instance: "a", territory: Self.territory(content: width + 40), cardWidth: width, heights: heights, metrics: Self.metrics)
        #expect(Sheet.order.map { sheet.cards[$0]?.height } == [32, 32, 32, 32])
        // To the last bits of numbers the wall's place leaves.
        #expect(abs(sheet.frame.height - (44 + 4 * 32 + 3 * 20 + 20)) < 1e-9)
    }

    @Test("a point finds the card it is on, and nothing between cards, in the title band or in the side insets")
    func roleAt() throws {
        let width = Self.metrics.panel.width
        let sheet = Sheet(instance: "a", territory: Self.territory(content: 4040), cardWidth: width, heights: Self.borealis, metrics: Self.metrics)
        for role in Sheet.order {
            let rect = try #require(sheet.cards[role])
            #expect(sheet.role(at: CGPoint(x: rect.midX, y: rect.midY)) == role)
            // In the 20-unit side insets, on the sheet.
            for x in [rect.minX - 10, rect.maxX + 10] {
                #expect(sheet.frame.contains(CGPoint(x: x, y: rect.midY)) && sheet.role(at: CGPoint(x: x, y: rect.midY)) == nil, "\(role) at \(x)")
            }
        }
        let kernel = try #require(sheet.cards[.kernel]), storage = try #require(sheet.cards[.storage])
        #expect(sheet.role(at: CGPoint(x: kernel.midX, y: (kernel.maxY + storage.minY) / 2)) == nil)
        #expect(sheet.role(at: CGPoint(x: sheet.frame.midX, y: sheet.frame.minY + 22)) == nil)
    }

    @Test("the frame: the cards' width and 40 wide at every wall width, its right edge a wall's side inset inside the wall, its top the header band's foot, its title band the top 44, 20 under the last card, on an upright iPhone's map, a Mac window's and the reference size's")
    func frame() {
        for metrics in Self.screens {
            let width = metrics.panel.width
            for content in [width + 40, width + 41, 2 * width + metrics.cellGap + 0.12 * metrics.u, 4040] {
                let territory = Self.territory(content: content, metrics: metrics)
                let sheet = Sheet(instance: "a", territory: territory, cardWidth: width, heights: Self.atlas, metrics: metrics)
                let at = "\(width) wide, content \(content)"
                #expect(sheet.instance == "a")
                #expect(sheet.frame.width == width + 40, "\(at)")
                #expect(sheet.frame.maxX == territory.maxX - metrics.territoryInset.side, "\(at)")
                #expect(sheet.frame.minY == territory.minY + metrics.territoryInset.top, "\(at)")
                #expect(abs(sheet.frame.height - Self.height(Self.atlas)) < 1e-9, "\(at)")
                #expect(sheet.titleBand == CGRect(x: sheet.frame.minX, y: sheet.frame.minY, width: width + 40, height: 44), "\(at)")
            }
        }
    }

    @Test("the fixture's sheets, at its cards' heights: the cards' width and 40 wide, by 44, the cards, 3 × 20 and 20 tall, atlas 967 and borealis 1072, on the fixture's walls laid out for an upright iPhone's map, the reference size's and a Mac window's")
    func fixtureSheets() throws {
        let world = try Fixtures.world()
        let index = WorldIndex(world)
        // 44 + (215 + 263 + 196 + 169) + 60 + 20, and 44 + (252 + 292 +
        // 212 + 192) + 60 + 20.
        #expect(Self.height(Self.atlas) == 967 && Self.height(Self.borealis) == 1072)
        for metrics in Self.screens {
            let width = metrics.panel.width
            let geometry = WorldGeometry(world: world, index: index, arrangement: .standard(for: world), metrics: metrics)
            for (instance, heights) in [("atlas", Self.atlas), ("borealis", Self.borealis)] {
                let territory = try #require(geometry.territories[instance]).frame
                let sheet = Sheet(instance: instance, territory: territory, cardWidth: width, heights: heights, metrics: metrics)
                // To the last bits of numbers the wall's place leaves.
                #expect(sheet.frame.width == width + 40 && abs(sheet.frame.height - Self.height(heights)) < 1e-9, "\(instance) at \(width)")
                #expect(Sheet.order.map { sheet.cards[$0]?.height } == Sheet.order.map { heights[$0] }, "\(instance) at \(width)")
            }
        }
    }

    @Test("the glance's two lines break between parts, never after a separator, and end in an ellipsis when parts are left")
    func glanceLines() {
        let parts = ["not sealed", "3 apps storing", "1 keeper"]
        #expect(Sheet.glanceLines(parts, width: 162, measure: Self.measure) == ["not sealed · 3 apps storing", "1 keeper"])
        #expect(Sheet.glanceLines(parts, width: 126, measure: Self.measure) == ["not sealed", "3 apps storing …"])
        #expect(Sheet.glanceLines(parts, width: 1000, measure: Self.measure) == ["not sealed · 3 apps storing · 1 keeper"])
        #expect(Sheet.glanceLines([], width: 100, measure: Self.measure).isEmpty)
        // A part wider than the line by itself breaks by words.
        #expect(Sheet.glanceLines(["refusals not tied to an app", "1 refused"], width: 100, measure: Self.measure)
            == ["refusals not", "tied to an app …"])
        #expect(Sheet.glanceLines(["refusals not tied to an app"], width: 100, measure: Self.measure) == ["refusals not", "tied to an app"])
        // Nothing fits whole: it is cut.
        #expect(Sheet.glanceLines(["DataSphere"], width: 30, measure: Self.measure) == ["Data…"])
        for width in stride(from: CGFloat(30), through: 300, by: 6) {
            let lines = Sheet.glanceLines(parts, width: width, measure: Self.measure)
            #expect(lines.count <= 2)
            #expect(lines.allSatisfy { !$0.hasSuffix("·") && !$0.hasSuffix("· ") && Self.measure($0) <= width }, "\(width)")
        }
    }

    @Test("the drawn top holds 2 points under its own chip or button wherever either overlaps the sheet's width, and is the sheet's own otherwise")
    func drawnTop() {
        let sheet = CGRect(x: 100, y: 300, width: 600, height: 500)
        // A chip centred in a 300-point row.
        #expect(Sheet.drawnTop(sheet: sheet, ownHeader: [CGRect(x: 150, y: 135, width: 200, height: 30)]) == 300)
        // A chip standing on the row's foot.
        #expect(Sheet.drawnTop(sheet: sheet, ownHeader: [CGRect(x: 150, y: 270, width: 200, height: 30)]) == 302)
        // A button taller than the row, hanging 6 points below its foot.
        #expect(Sheet.drawnTop(sheet: sheet, ownHeader: [
            CGRect(x: 150, y: 270, width: 200, height: 30), CGRect(x: 500, y: 266, width: 180, height: 40),
        ]) == 308)
        // A chip outside the sheet's width.
        #expect(Sheet.drawnTop(sheet: sheet, ownHeader: [CGRect(x: 720, y: 280, width: 100, height: 40)]) == 300)
        #expect(Sheet.drawnTop(sheet: sheet, ownHeader: []) == 300)
    }

    @Test("a marker's name may take the sheet's width less 6, its ground a side as the sheet has it")
    func markers() {
        // The card's width and 20 units a side, at the scale, less 6.
        #expect(abs(Sheet.markerNameWidth(cardWidth: 56, scale: 0.05) - (56 + 2 - 6)) < 1e-9)
        #expect(abs(Sheet.markerNameWidth(cardWidth: 1120 * 0.03, scale: 0.03) - (33.6 + 1.2 - 6)) < 1e-9)
        #expect(abs(Sheet.markerNameWidth(cardWidth: 320 * 0.03, scale: 0.03, side: 19.2) - (9.6 + 1.152 - 6)) < 1e-9)
        let width = Self.metrics.panel.width
        let sheet = Sheet(instance: "a", territory: Self.territory(content: 4040), cardWidth: width, heights: Self.atlas, metrics: Self.metrics)
        // A sheet whose ground beside its cards is narrowed by its content
        // (`clearOfTheGates`).
        let split = MapMetrics(viewport: CGSize(width: 320, height: 834))
        let narrow = Sheet(
            instance: "a", territory: Self.territory(content: 320 + 0.12 * 320, metrics: split), cardWidth: 320, heights: Self.atlas, metrics: split
        )
        for (sheet, at) in [(sheet, "wide"), (narrow, "narrowed")] {
            for scale in [CGFloat(0.02), 0.05, 0.1] {
                let card = (sheet.cards[.kernel]?.width ?? 0) * scale
                #expect(abs(Sheet.markerNameWidth(cardWidth: card, scale: scale, side: sheet.side) + 6 - sheet.frame.width * scale) < 1e-9, "\(at) \(scale)")
            }
        }
    }

    @Test("the sheet stays clear of the gates, over the content: its left edge a wall's side inset or more inside the IN wall and its right edge a side inset inside the OUT wall, in the standard world, the operator's dragged atlas, an instance listed but not read, in its room, and an instance whose only group holds one app, at the reference size and in a 320-wide split, where one cell of content is narrower than a card and its two insets")
    func clearOfTheGates() throws {
        let world = try Fixtures.world()
        let index = WorldIndex(world)
        let arrangements = [
            ("standard", Arrangement.standard(for: world)),
            ("the operator's dragged atlas", Layouts.operatorAtlas(world)),
        ]
        for (name, arrangement) in arrangements {
            let geometry = WorldGeometry(world: world, index: index, arrangement: arrangement, metrics: Self.metrics)
            let side = geometry.metrics.territoryInset.side
            for (instance, heights) in [("atlas", Self.atlas), ("borealis", Self.borealis)] {
                let territory = try #require(geometry.territories[instance]?.frame)
                let sheet = Sheet(instance: instance, territory: territory, cardWidth: Self.metrics.panel.width, heights: heights, metrics: Self.metrics)
                #expect(sheet.frame.minX >= territory.minX + side, "\(name), \(instance)")
                #expect(sheet.frame.maxX == territory.maxX - side, "\(name), \(instance)")
            }
        }
        // One cell of content: a room, and a group of one app, each W +
        // 0.12u wide: 1208.8 at the reference size, so a card and its two
        // 20-unit insets, 1160, fit; 358.4 in a 320-wide split, under the
        // 360 a card and its insets take (W + 40 passes W + 0.12u wherever
        // u is under 333), so the ground beside the cards narrows to what
        // the content leaves, 19.2 a side, and the cards stay 320 wide.
        let listed = Instance.notYetRead(InstanceListing(name: "vega", status: .running, cloudLogging: .unverified, recordedLimitCents: 5000))
        let solo = Instance(id: "solo", spending: Spending(), groups: [AppGroup(
            id: "solo/web", namespace: "web", source: "github.com/example/web",
            apps: [Application(id: "solo/web/site", name: "site", role: "the site", state: .running)]
        )])
        let split = MapMetrics(viewport: CGSize(width: 320, height: 834))
        var narrowed = 0
        for metrics in [Self.metrics, split] {
            for (name, instance) in [("listed, not read", listed), ("one app", solo)] {
                let at = "\(name), \(metrics.panel.width) wide"
                let one = World(instances: [instance])
                let geometry = WorldGeometry(world: one, index: WorldIndex(one), arrangement: .standard(for: one), metrics: metrics)
                let side = geometry.metrics.territoryInset.side
                let territory = try #require(geometry.territories[instance.id]?.frame)
                let content = territory.width - 2 * side
                #expect(abs(content - (metrics.panel.width + 0.12 * metrics.u)) < 1e-9, "\(at)")
                #expect(name != "listed, not read" || geometry.rooms[instance.id] != nil, "\(at)")
                let sheet = Sheet(instance: instance.id, territory: territory, cardWidth: metrics.panel.width, heights: Self.atlas, metrics: metrics)
                #expect(sheet.frame.maxX == territory.maxX - side, "\(at)")
                #expect(sheet.frame.minX >= territory.minX + side, "\(at): \(sheet.frame.minX - territory.minX) in from the IN wall")
                #expect(Sheet.order.allSatisfy { sheet.cards[$0]?.width == metrics.panel.width }, "\(at)")
                if content < metrics.panel.width + 2 * Sheet.inset {
                    narrowed += 1
                    #expect(abs(sheet.side - 0.06 * metrics.u) < 1e-9 && abs(sheet.frame.width - content) < 1e-9, "\(at): \(sheet.side)")
                } else {
                    #expect(sheet.side == Sheet.inset && sheet.frame.width == metrics.panel.width + 40, "\(at)")
                }
            }
        }
        // Both one-cell cases in the split are the narrowed ones.
        #expect(narrowed == 2)
    }
}
