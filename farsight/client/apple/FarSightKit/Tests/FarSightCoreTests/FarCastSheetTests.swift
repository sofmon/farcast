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

    /// A territory whose content, inside the 160-unit side insets, is
    /// `content` wide.
    static func territory(content: CGFloat, x: CGFloat = 1000, y: CGFloat = 2000, height: CGFloat = 2500) -> CGRect {
        CGRect(x: x, y: y, width: content + 2 * Metrics.territoryInset.side, height: height)
    }

    /// The cards' reference heights, their pages' in layout points:
    /// borealis's as the approved mockup measured them (rounded there to
    /// 20), atlas's illustrative and unrounded, so the rounding shows.
    static let atlas: [SystemRole: CGFloat] = [.kernel: 183, .storage: 231, .boundary: 164, .monitor: 137]
    static let borealis: [SystemRole: CGFloat] = [.kernel: 220, .storage: 260, .boundary: 180, .monitor: 160]

    /// Six points a character, as a test's ruler.
    static func measure(_ text: String) -> CGFloat {
        CGFloat(text.count) * 6
    }

    @Test("a card is an app's title bar, 112 units, then its page rounded up to 20; the page is laid out 1120 wide")
    func cardHeight() {
        #expect(Sheet.pageWidth == Metrics.panel.width && Sheet.pageWidth == 1120)
        // 32 points of title bar where a panel turns full at 320 points.
        #expect(Sheet.titleBar == 112 && Sheet.titleBar == 32 * Metrics.panel.width / 320)
        #expect(Sheet.cardHeight(reference: 220) == 332)
        #expect(Sheet.cardHeight(reference: 221) == 352)
        #expect(Sheet.cardHeight(reference: 183) == 312)
        #expect(Sheet.cardHeight(reference: 0.5) == 132)
        #expect(Sheet.cardHeight(reference: 0) == 112)
    }

    @Test("one column at every width: TechnoCore, DataSphere, FatLine, Shrike top to bottom, each a panel wide at the sheet's left edge + 60, 60 apart")
    func oneColumn() throws {
        #expect(Sheet.order == [.kernel, .storage, .boundary, .monitor])
        #expect(Sheet.order != SystemRole.allCases)
        #expect(Sheet.cardGap == 60 && Sheet.cardGap == Metrics.groupInset.bottom)
        // An instance with no applications has a one-panel group's room;
        // 2400 was where two columns began.
        for content in [CGFloat(1240), 2380, 2400, 4040, 8000] {
            let sheet = Sheet(instance: "a", territory: Self.territory(content: content), referenceHeights: Self.atlas)
            let rects = try Sheet.order.map { try #require(sheet.cards[$0]) }
            #expect(sheet.cards.count == 4)
            #expect(rects.allSatisfy { $0.minX == sheet.frame.minX + 60 && $0.width == 1120 }, "\(content)")
            #expect(rects.map(\.height) == [312, 352, 292, 252], "\(content)")
            #expect(rects.first?.minY == sheet.frame.minY + 140, "\(content)")
            #expect(zip(rects, rects.dropFirst()).allSatisfy { $1.minY == $0.maxY + 60 }, "\(content)")
            #expect(rects.last.map { sheet.frame.maxY - $0.maxY } == 60, "\(content)")
        }
    }

    @Test("a missing height, or one that is not a finite positive number, makes a card its title bar alone")
    func badHeights() {
        let heights: [SystemRole: CGFloat] = [.storage: .nan, .boundary: -40, .monitor: .infinity]
        let sheet = Sheet(instance: "a", territory: Self.territory(content: 1240), referenceHeights: heights)
        #expect(Sheet.order.map { sheet.cards[$0]?.height } == [112, 112, 112, 112])
        let cards: CGFloat = 4 * 112
        #expect(sheet.frame.height == 140 + cards + 3 * 60 + 60)
    }

    @Test("a point finds the card it is on, and nothing between cards, in the title band or in the side insets")
    func roleAt() throws {
        let sheet = Sheet(instance: "a", territory: Self.territory(content: 4040), referenceHeights: Self.borealis)
        for role in Sheet.order {
            let rect = try #require(sheet.cards[role])
            #expect(sheet.role(at: CGPoint(x: rect.midX, y: rect.midY)) == role)
            #expect(sheet.role(at: CGPoint(x: rect.minX - 30, y: rect.midY)) == nil)
            #expect(sheet.role(at: CGPoint(x: rect.maxX + 30, y: rect.midY)) == nil)
        }
        let kernel = try #require(sheet.cards[.kernel]), storage = try #require(sheet.cards[.storage])
        #expect(sheet.role(at: CGPoint(x: kernel.midX, y: (kernel.maxY + storage.minY) / 2)) == nil)
        #expect(sheet.role(at: CGPoint(x: sheet.frame.midX, y: sheet.frame.minY + 70)) == nil)
    }

    @Test("the frame: 1240 wide at every width, its right edge 160 inside the wall, its top the header row's foot, its title band the top 140, 60 under the last card")
    func frame() {
        for content in [CGFloat(1240), 4040] {
            let territory = Self.territory(content: content)
            let sheet = Sheet(instance: "a", territory: territory, referenceHeights: Self.atlas)
            #expect(sheet.instance == "a")
            #expect(sheet.frame.width == 1240)
            #expect(sheet.frame.maxX == territory.maxX - 160)
            #expect(sheet.frame.minY == territory.minY + 260)
            let cards: CGFloat = 312 + 352 + 292 + 252
            #expect(sheet.frame.height == 140 + cards + 3 * 60 + 60)
            #expect(sheet.titleBand == CGRect(x: sheet.frame.minX, y: sheet.frame.minY, width: 1240, height: 140))
        }
    }

    @Test("the fixture's sheets: atlas 1240 × 1588, borealis 1240 × 1648")
    func fixtureSheets() {
        let territory = Self.territory(content: 4040)
        let atlas = Sheet(instance: "atlas", territory: territory, referenceHeights: Self.atlas)
        #expect(atlas.frame.size == CGSize(width: 1240, height: 1588))
        let borealis = Sheet(instance: "borealis", territory: territory, referenceHeights: Self.borealis)
        #expect(borealis.frame.size == CGSize(width: 1240, height: 1648))
        #expect(Sheet.order.map { borealis.cards[$0]?.height } == [332, 372, 292, 272])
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

    @Test("the tail: 14 points at most, none under 1.5 or with the button folded, its base 10 to 20, off the corners, leaning at most 10, never over the chip")
    func tail() throws {
        let sheet = CGRect(x: 100, y: 200, width: 600, height: 500)
        func capsule(gap: CGFloat, trailing: CGFloat = 620) -> CGRect {
            CGRect(x: trailing - 120, y: sheet.minY - gap - 30, width: 120, height: 30)
        }
        // 14 at most, and the gap less 0.5 below that.
        let tall = try #require(Sheet.tail(sheet: sheet, radius: 10, capsule: capsule(gap: 40), chip: nil, anchorWidth: 40))
        #expect(tall.apex == CGPoint(x: 600, y: 186) && tall.baseY == 200)
        #expect(abs(tall.base.lowerBound - 591.6) < 1e-9 && abs(tall.base.upperBound - 608.4) < 1e-9)
        let short = try #require(Sheet.tail(sheet: sheet, radius: 10, capsule: capsule(gap: 10), chip: nil, anchorWidth: 40))
        #expect(short.apex.y == 190.5)
        // None under 1.5.
        #expect(Sheet.tail(sheet: sheet, radius: 10, capsule: capsule(gap: 1.9), chip: nil, anchorWidth: 40) == nil)
        #expect(Sheet.tail(sheet: sheet, radius: 10, capsule: capsule(gap: 2), chip: nil, anchorWidth: 40)?.apex.y == 198.5)
        // None when the button is folded or publishes no frame.
        #expect(Sheet.tail(sheet: sheet, radius: 10, capsule: nil, chip: nil, anchorWidth: 40) == nil)
        // The base, between 10 and 20.
        for gap in stride(from: CGFloat(2), through: 40, by: 0.5) {
            let tail = try #require(Sheet.tail(sheet: sheet, radius: 10, capsule: capsule(gap: gap), chip: nil, anchorWidth: 40))
            let width = tail.base.upperBound - tail.base.lowerBound
            #expect(width >= 10 - 1e-9 && width <= 20 + 1e-9, "\(gap)")
            #expect(sheet.minY - tail.apex.y <= 14, "\(gap)")
        }
        // Past the sheet's corner, the base keeps off it and the apex leans
        // toward the button by at most 10.
        let past = try #require(Sheet.tail(sheet: sheet, radius: 10, capsule: capsule(gap: 40, trailing: 900), chip: nil, anchorWidth: 40))
        #expect(past.base.upperBound <= sheet.maxX - 10)
        #expect(abs(past.apex.x - (past.base.lowerBound + past.base.upperBound) / 2 - 10) < 1e-9)
        #expect(past.apex.x == 690)
        // Too narrow for a base off both corners.
        #expect(Sheet.tail(sheet: CGRect(x: 0, y: 200, width: 30, height: 100), radius: 10, capsule: capsule(gap: 40), chip: nil, anchorWidth: 40) == nil)
        // A chip it would rise over holds it to the gap under the chip less 1.
        let chip = CGRect(x: 560, y: 170, width: 100, height: 25)
        let under = try #require(Sheet.tail(sheet: sheet, radius: 10, capsule: capsule(gap: 40), chip: chip, anchorWidth: 40))
        #expect(under.apex.y == 196)
        #expect(Sheet.tail(sheet: sheet, radius: 10, capsule: capsule(gap: 40), chip: chip.offsetBy(dx: 0, dy: 4), anchorWidth: 40) == nil)
        // A chip off to the side does not.
        let aside = try #require(Sheet.tail(sheet: sheet, radius: 10, capsule: capsule(gap: 40), chip: chip.offsetBy(dx: -300, dy: 0), anchorWidth: 40))
        #expect(aside.apex.y == 186)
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

    @Test("a marker's name may take the sheet's width less 6")
    func markers() {
        #expect(abs(Sheet.markerNameWidth(cardWidth: 56, scale: 0.05) - 56) < 1e-9)
        #expect(abs(Sheet.markerNameWidth(cardWidth: 1120 * 0.03, scale: 0.03) - (33.6 + 3.6 - 6)) < 1e-9)
        let territory = Self.territory(content: 4040)
        let sheet = Sheet(instance: "a", territory: territory, referenceHeights: Self.atlas)
        for scale in [CGFloat(0.02), 0.05, 0.1] {
            let card = (sheet.cards[.kernel]?.width ?? 0) * scale
            #expect(abs(Sheet.markerNameWidth(cardWidth: card, scale: scale) + 6 - sheet.frame.width * scale) < 1e-9, "\(scale)")
        }
    }

    @Test("the sheet stays clear of the gates, over the content: its left edge 160 or more inside the IN wall and its right edge 160 inside the OUT wall, in the standard world, the operator's dragged atlas and an empty room")
    func clearOfTheGates() throws {
        let world = try Fixtures.world()
        let index = WorldIndex(world)
        let arrangements = [
            ("standard", Arrangement.standard(for: world)),
            ("the operator's dragged atlas", Layouts.operatorAtlas(world)),
        ]
        for (name, arrangement) in arrangements {
            let geometry = WorldGeometry(world: world, index: index, arrangement: arrangement)
            for (instance, heights) in [("atlas", Self.atlas), ("borealis", Self.borealis)] {
                let territory = try #require(geometry.territories[instance]?.frame)
                let sheet = Sheet(instance: instance, territory: territory, referenceHeights: heights)
                #expect(sheet.frame.minX >= territory.minX + 160, "\(name), \(instance)")
                #expect(sheet.frame.maxX == territory.maxX - 160, "\(name), \(instance)")
            }
        }
        // In an empty room, a one-panel group's, the sheet is the content.
        let territory = Self.territory(content: 1240)
        let sheet = Sheet(instance: "a", territory: territory, referenceHeights: Self.atlas)
        #expect(sheet.frame.minX == territory.minX + 160)
    }
}
