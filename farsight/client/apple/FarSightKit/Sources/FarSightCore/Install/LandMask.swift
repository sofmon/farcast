import Foundation

/// Which one-degree cells of the world hold land, as the region map draws
/// them: 360 by 180, from 90° north and 180° west. Decoded from
/// `LandMaskData`, which `farsight/client/landmask` writes from Natural
/// Earth's public-domain land and its Go test holds to that data.
public struct LandMask: Sendable, Equatable {
    public static let columns = 360
    public static let rows = 180

    /// One bit a cell, row by row from the north, the first cell of a row
    /// the high bit of its first byte.
    private let bits: [UInt8]

    /// Nil unless `encoded`, base64 with line breaks between rows, holds
    /// exactly one bit a cell.
    public init?(encoded: String) {
        let text = encoded.split(whereSeparator: \.isNewline).joined()
        guard let data = Data(base64Encoded: text), data.count == Self.rows * Self.columns / 8 else { return nil }
        bits = Array(data)
    }

    /// No land at all: what a mask that does not decode draws.
    public static let empty = LandMask(bits: [UInt8](repeating: 0, count: rows * columns / 8))

    private init(bits: [UInt8]) {
        self.bits = bits
    }

    /// The Earth's.
    public static let earth = LandMask(encoded: LandMaskData.encoded) ?? .empty

    public func isLand(column: Int, row: Int) -> Bool {
        guard (0..<Self.columns).contains(column), (0..<Self.rows).contains(row) else { return false }
        let cell = row * Self.columns + column
        return bits[cell / 8] & (0x80 >> UInt8(cell % 8)) != 0
    }

    public var landCells: Int {
        bits.reduce(0) { $0 + $1.nonzeroBitCount }
    }

    /// The centres of the map's dots, in world units: the world cut into
    /// squares `step` degrees across, one dot for each at least half land,
    /// so a coast neither grows nor vanishes as the map zooms out.
    public func dots(step: Int) -> [CGPoint] {
        let step = max(step, 1)
        let unit = WorldProjection.perDegree
        var dots: [CGPoint] = []
        for row in stride(from: 0, to: Self.rows, by: step) {
            for column in stride(from: 0, to: Self.columns, by: step) {
                var land = 0
                for r in row..<(row + step) {
                    for c in column..<(column + step) where isLand(column: c, row: r) { land += 1 }
                }
                if land * 2 >= step * step {
                    dots.append(CGPoint(x: (CGFloat(column) + CGFloat(step) / 2) * unit, y: (CGFloat(row) + CGFloat(step) / 2) * unit))
                }
            }
        }
        return dots
    }
}
