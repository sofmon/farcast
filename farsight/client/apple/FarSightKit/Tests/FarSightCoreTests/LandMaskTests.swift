import CoreGraphics
import Foundation
import Testing
@testable import FarSightCore

/// The land mask as the region map reads it. That the Earth's is Natural
/// Earth's is the Go test's beside its generator, `farsight/client/landmask`.
@Suite("The land mask")
struct LandMaskTests {
    /// A mask of just these cells, by column and row.
    static func mask(_ cells: [(column: Int, row: Int)]) throws -> LandMask {
        var bytes = [UInt8](repeating: 0, count: 8100)
        for cell in cells {
            let bit = cell.row * 360 + cell.column
            bytes[bit / 8] |= 0x80 >> UInt8(bit % 8)
        }
        return try #require(LandMask(encoded: Data(bytes).base64EncodedString()))
    }

    @Test("a mask reads as its generator writes it: a line of base64 a row, the first cell the high bit")
    func decodes() throws {
        // The lines the generator's own test expects of land in the first
        // cell and in the last.
        let empty = String(repeating: "A", count: 60)
        let lines = ["g" + empty.dropFirst()] + Array(repeating: empty, count: 178) + [empty.dropFirst() + "B"]
        let mask = try #require(LandMask(encoded: lines.joined(separator: "\n")))
        #expect(mask.isLand(column: 0, row: 0))
        #expect(mask.isLand(column: 359, row: 179))
        #expect(mask.landCells == 2)
        #expect(try mask == Self.mask([(0, 0), (359, 179)]))
        // Beyond the world there is none, not the next row's.
        #expect(!mask.isLand(column: 360, row: 178))
        #expect(!mask.isLand(column: -1, row: 0))
        #expect(!mask.isLand(column: 0, row: 180))
        // A cell in the middle of a byte.
        let one = try Self.mask([(181, 40)])
        #expect(one.isLand(column: 181, row: 40) && one.landCells == 1)
    }

    @Test("a mask of any other size, or that is not base64, is refused")
    func refuses() {
        func encoded(_ count: Int) -> String { Data(repeating: 0xff, count: count).base64EncodedString() }
        #expect(LandMask(encoded: encoded(8100))?.landCells == 64800)
        #expect(LandMask(encoded: encoded(8099)) == nil)
        #expect(LandMask(encoded: encoded(8101)) == nil)
        #expect(LandMask(encoded: "") == nil)
        #expect(LandMask(encoded: "?" + encoded(8100).dropFirst()) == nil)
        #expect(LandMask.empty.landCells == 0 && LandMask.empty.dots(step: 1).isEmpty)
    }

    @Test("a square is drawn as a dot at its centre once half of it is land")
    func majority() throws {
        let unit = WorldProjection.perDegree
        // Two of the four cells of the square at 10, 20; one of the next's.
        let mask = try Self.mask([(10, 20), (11, 21), (12, 20)])
        #expect(mask.dots(step: 2) == [CGPoint(x: 11 * unit, y: 21 * unit)])
        #expect(mask.dots(step: 1) == [(10.5, 20.5), (12.5, 20.5), (11.5, 21.5)].map { CGPoint(x: $0.0 * unit, y: $0.1 * unit) })
        #expect(mask.dots(step: 0) == mask.dots(step: 1))
        #expect(mask.dots(step: 4).isEmpty)
        // A dot stands where the projection puts its cell's middle.
        #expect(try Self.mask([(189, 40)]).dots(step: 1) == [WorldProjection.point(latitude: 49.5, longitude: 9.5)])
    }

    @Test("no dot stands outside the world, whatever the step, even with land everywhere")
    func dotsStayInside() throws {
        let all = try #require(LandMask(encoded: Data(repeating: 0xff, count: 8100).base64EncodedString()))
        let world = WorldProjection.world
        for step in 1...50 {
            let dots = all.dots(step: step)
            let outside = dots.filter { $0.x < world.minX || $0.x > world.maxX || $0.y < world.minY || $0.y > world.maxY }
            #expect(outside.isEmpty, "step \(step): \(outside.prefix(3))")
            #expect(dots.count >= (360 / step) * (180 / step), "step \(step)")
        }
    }

    @Test("the Earth's mask decodes, to as much land as its generator counted")
    func earthDecodes() {
        #expect(LandMask(encoded: LandMaskData.encoded)?.landCells == 24162)
    }

    @Test("the Earth's land is where it is: under every region, inland on each continent, and not in mid-ocean")
    func earth() {
        func land(_ latitude: Int, _ longitude: Int) -> Bool {
            LandMask.earth.isLand(column: longitude + 180, row: 89 - latitude)
        }
        for (latitude, longitude) in [(23, 10), (62, 100), (47, 10), (38, -98), (-10, -55), (-25, 134), (-85, 0)] {
            #expect(land(latitude, longitude), "\(latitude), \(longitude)")
        }
        for (latitude, longitude) in [(0, -140), (30, -45), (-40, 80), (-30, -15), (88, 0)] {
            #expect(!land(latitude, longitude), "\(latitude), \(longitude)")
        }
        // A region's whole degrees are a corner of four cells.
        for region in RegionTests.regions {
            let (latitude, longitude) = (region.latitude, region.longitude)
            #expect(land(latitude, longitude) || land(latitude - 1, longitude) || land(latitude, longitude - 1) || land(latitude - 1, longitude - 1), "\(region.id)")
        }
    }
}
