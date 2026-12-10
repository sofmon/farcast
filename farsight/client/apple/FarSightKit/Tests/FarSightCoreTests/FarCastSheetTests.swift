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

    /// The fixture's reference heights, as the mockup measured them.
    static let atlas: [SystemRole: CGFloat] = [.kernel: 386, .storage: 335, .boundary: 271, .monitor: 181]
    static let borealis: [SystemRole: CGFloat] = [.kernel: 407, .storage: 375, .boundary: 271, .monitor: 181]

    /// Six points a character, as a test's ruler.
    static func measure(_ text: String) -> CGFloat {
        CGFloat(text.count) * 6
    }

    @Test("two columns from a content 2400 wide, one below, and one in an empty room")
    func columns() {
        #expect(Sheet.twoColumns == 2400)
        #expect(Sheet(instance: "a", territory: Self.territory(content: 2380), referenceHeights: Self.atlas).columns == 1)
        #expect(Sheet(instance: "a", territory: Self.territory(content: 2400), referenceHeights: Self.atlas).columns == 2)
        // An instance with no applications has a one-panel group's room.
        #expect(Sheet(instance: "a", territory: Self.territory(content: 1240), referenceHeights: Self.atlas).columns == 1)
    }

    @Test("a card is 1120 wide and 3.5 times its reference height, rounded up to 20")
    func cardHeight() {
        #expect(Sheet.column == 320 && Sheet.unitsPerPoint == 3.5)
        #expect(Sheet.cardHeight(reference: 386) == 1360)
        #expect(Sheet.cardHeight(reference: 181) == 640)
        #expect(Sheet.cardHeight(reference: 614) == 2160)
        #expect(Sheet.cardHeight(reference: 400) == 1400)
        let sheet = Sheet(instance: "a", territory: Self.territory(content: 2400), referenceHeights: Self.atlas)
        #expect(sheet.cards.values.allSatisfy { $0.width == 1120 })
        #expect(sheet.cards.count == 4)
    }

    @Test("in two columns a row's cards share the taller height; in one column each keeps its own")
    func rowHeights() {
        let two = Sheet(instance: "a", territory: Self.territory(content: 4000), referenceHeights: Self.atlas)
        #expect(Sheet.order.map { two.cards[$0]?.height } == [1360, 1360, 960, 960])
        let one = Sheet(instance: "a", territory: Self.territory(content: 1240), referenceHeights: Self.atlas)
        #expect(Sheet.order.map { one.cards[$0]?.height } == [1360, 1180, 960, 640])
    }

    @Test("TechnoCore top left, DataSphere top right, FatLine and Shrike under them; one column in the same order")
    func order() throws {
        #expect(Sheet.order == [.kernel, .storage, .boundary, .monitor])
        #expect(Sheet.order != SystemRole.allCases)
        let two = Sheet(instance: "a", territory: Self.territory(content: 4000), referenceHeights: Self.atlas)
        let kernel = try #require(two.cards[.kernel]), storage = try #require(two.cards[.storage])
        let boundary = try #require(two.cards[.boundary]), monitor = try #require(two.cards[.monitor])
        #expect(kernel.minY == storage.minY && storage.minX == kernel.maxX + 160)
        #expect(boundary.minX == kernel.minX && boundary.minY == kernel.maxY + 160)
        #expect(monitor.minX == storage.minX && monitor.minY == boundary.minY)
        #expect(kernel.minX == two.frame.minX + 60 && kernel.minY == two.frame.minY + 140)
        for role in Sheet.order {
            let rect = try #require(two.cards[role])
            #expect(two.role(at: CGPoint(x: rect.midX, y: rect.midY)) == role)
        }
        #expect(two.role(at: CGPoint(x: kernel.maxX + 80, y: kernel.midY)) == nil)
        #expect(two.role(at: CGPoint(x: two.frame.midX, y: two.frame.minY + 70)) == nil)

        let one = Sheet(instance: "a", territory: Self.territory(content: 1240), referenceHeights: Self.atlas)
        let rects = try Sheet.order.map { try #require(one.cards[$0]) }
        #expect(rects.allSatisfy { $0.minX == one.frame.minX + 60 })
        #expect(zip(rects, rects.dropFirst()).allSatisfy { $1.minY == $0.maxY + 160 })
    }

    @Test("the frame: 2520 or 1240 wide, its right edge 160 inside the wall, its top the header row's foot, its title band the top 140")
    func frame() {
        for (content, width, rows) in [(CGFloat(4000), CGFloat(2520), [CGFloat(1360), 960]), (1240, 1240, [1360, 1180, 960, 640])] {
            let territory = Self.territory(content: content)
            let sheet = Sheet(instance: "a", territory: territory, referenceHeights: Self.atlas)
            #expect(sheet.instance == "a")
            #expect(sheet.frame.width == width)
            #expect(sheet.frame.maxX == territory.maxX - 160)
            #expect(sheet.frame.minY == territory.minY + 260)
            #expect(sheet.frame.height == 140 + rows.reduce(0, +) + 160 * CGFloat(rows.count - 1) + 60)
            #expect(sheet.titleBand == CGRect(x: sheet.frame.minX, y: sheet.frame.minY, width: width, height: 140))
        }
    }

    @Test("the fixture's sheets: atlas 2520 × 2680, borealis 2520 × 2760")
    func fixtureSheets() {
        let territory = Self.territory(content: 4040)
        let atlas = Sheet(instance: "atlas", territory: territory, referenceHeights: Self.atlas)
        #expect(atlas.frame.size == CGSize(width: 2520, height: 2680))
        let borealis = Sheet(instance: "borealis", territory: territory, referenceHeights: Self.borealis)
        #expect(borealis.frame.size == CGSize(width: 2520, height: 2760))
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

    @Test("at marker level the ground drops by 16 − 60·scale points, and names are cut to their column's pitch")
    func markers() {
        #expect(abs(Sheet.markerGroundDrop(scale: 0.05) - 13) < 1e-9)
        #expect(abs(Sheet.markerGroundDrop(scale: 0.1) - 10) < 1e-9)
        #expect(Sheet.markerGroundDrop(scale: 0.3) == 0)
        #expect(abs(Sheet.markerNameWidth(cardWidth: 56, scale: 0.05) - 58) < 1e-9)
        #expect(abs(Sheet.markerNameWidth(cardWidth: 1120 * 0.03, scale: 0.03) - (33.6 + 4.8 - 6)) < 1e-9)
    }

    @Test("the sheet stays clear of the gates: its left edge 40 or more inside the IN wall and its right edge 160 inside the OUT wall, in the standard world, the operator's dragged atlas and a content 2400 wide")
    func clearOfTheGates() throws {
        let world = try Fixtures.world()
        let index = WorldIndex(world)
        // borealis's lab with renderer 40 right of wiki: 2400 wide.
        var narrow = Arrangement.standard(for: world)
        narrow.appOffsets["borealis/lab/renderer"] = CGPoint(x: 1160, y: 0)
        let arrangements = [
            ("standard", Arrangement.standard(for: world)),
            ("the operator's dragged atlas", Layouts.operatorAtlas(world)),
            ("a content 2400 wide", narrow),
        ]
        for (name, arrangement) in arrangements {
            let geometry = WorldGeometry(world: world, index: index, arrangement: arrangement)
            for (instance, heights) in [("atlas", Self.atlas), ("borealis", Self.borealis)] {
                let territory = try #require(geometry.territories[instance]?.frame)
                let sheet = Sheet(instance: instance, territory: territory, referenceHeights: heights)
                #expect(sheet.frame.minX >= territory.minX + 40, "\(name), \(instance)")
                #expect(sheet.frame.maxX == territory.maxX - 160, "\(name), \(instance)")
            }
        }
        // At 2400 the sheet takes two columns, 2520 wide, and its left edge
        // stands exactly 40 inside the wall.
        let geometry = WorldGeometry(world: world, index: index, arrangement: narrow)
        let territory = try #require(geometry.territories["borealis"]?.frame)
        #expect(territory.width - 2 * 160 == 2400)
        let sheet = Sheet(instance: "borealis", territory: territory, referenceHeights: Self.borealis)
        #expect(sheet.columns == 2 && sheet.frame.minX == territory.minX + 40)
    }
}
