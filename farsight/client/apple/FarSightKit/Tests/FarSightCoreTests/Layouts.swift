import CoreGraphics
@testable import FarSightCore

/// Arrangements of the fixture that tests share.
enum Layouts {
    typealias Cell = Arrangement.Cell

    /// The operator's dragged atlas, read from their screenshot: each app's
    /// cell in atlas's grid. Their places in world units, at the map's first
    /// sizes (a pitch of 1280 by 900, cell (0, 0)'s panel at (220, 400)),
    /// rounded to the nearest cell: web (1820, 400), api (3660, 400),
    /// worker (2200, 1300), notes (1820, 2380), photos (3480, 2820), forge
    /// (2680, 3940). FarCast's four stand where the screenshot had them,
    /// from before they left the map: (220, 700), (220, 1580), (220, 2500)
    /// and (220, 3480).
    static let operatorCells: [String: Cell] = [
        "atlas/shop/web": Cell(col: 1, row: 0),
        "atlas/shop/api": Cell(col: 3, row: 0),
        "atlas/shop/worker": Cell(col: 2, row: 1),
        "atlas/home/notes": Cell(col: 1, row: 2),
        "atlas/home/photos": Cell(col: 3, row: 3),
        "atlas/dev/forge": Cell(col: 2, row: 4),
        "atlas/farcast-system/technocore": Cell(col: 0, row: 0),
        "atlas/farcast-system/datasphere": Cell(col: 0, row: 1),
        "atlas/farcast-system/fatline": Cell(col: 0, row: 2),
        "atlas/farcast-system/shrike": Cell(col: 0, row: 3),
    ]

    /// The standard arrangement with atlas as the operator dragged it: each
    /// group's origin its apps' least column and least row, each app offset
    /// from it. Borealis keeps the standard arrangement.
    static func operatorAtlas(_ world: World) -> Arrangement {
        var arrangement = Arrangement.standard(for: world)
        var byGroup: [String: [(app: String, cell: Cell)]] = [:]
        for (app, cell) in operatorCells {
            guard let slash = app.lastIndex(of: "/") else { continue }
            byGroup[String(app[..<slash]), default: []].append((app, cell))
        }
        for (group, apps) in byGroup {
            let origin = Cell(col: apps.map(\.cell.col).min() ?? 0, row: apps.map(\.cell.row).min() ?? 0)
            arrangement.groupOrigins[group] = origin
            for (app, cell) in apps {
                arrangement.appOffsets[app] = cell - origin
            }
        }
        return arrangement
    }
}
