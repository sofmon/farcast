import CoreGraphics
@testable import FarSightCore

/// Arrangements of the fixture that tests share.
enum Layouts {
    /// The operator's dragged atlas, read from their screenshot and snapped
    /// to the map's 20-unit grid: each app's top-left corner in world units,
    /// atlas's wall's top-left at (0, 0). FarCast's four stand where the
    /// screenshot had them, from before they left the map.
    static let operatorPlaces: [String: CGPoint] = [
        "atlas/shop/web": CGPoint(x: 1820, y: 400),
        "atlas/shop/api": CGPoint(x: 3660, y: 400),
        "atlas/shop/worker": CGPoint(x: 2200, y: 1300),
        "atlas/home/notes": CGPoint(x: 1820, y: 2380),
        "atlas/home/photos": CGPoint(x: 3480, y: 2820),
        "atlas/dev/forge": CGPoint(x: 2680, y: 3940),
        "atlas/farcast-system/technocore": CGPoint(x: 220, y: 700),
        "atlas/farcast-system/datasphere": CGPoint(x: 220, y: 1580),
        "atlas/farcast-system/fatline": CGPoint(x: 220, y: 2500),
        "atlas/farcast-system/shrike": CGPoint(x: 220, y: 3480),
    ]

    /// The standard arrangement with atlas as the operator dragged it: each
    /// group's origin at its apps' least x and least y, each app offset from
    /// it. Borealis keeps the standard arrangement, moved below atlas
    /// (`separated`).
    static func operatorAtlas(_ world: World) -> Arrangement {
        var arrangement = Arrangement.standard(for: world)
        var byGroup: [String: [(app: String, place: CGPoint)]] = [:]
        for (app, place) in operatorPlaces {
            guard let slash = app.lastIndex(of: "/") else { continue }
            byGroup[String(app[..<slash]), default: []].append((app, place))
        }
        for (group, apps) in byGroup {
            let origin = CGPoint(x: apps.map(\.place.x).min() ?? 0, y: apps.map(\.place.y).min() ?? 0)
            arrangement.groupOrigins[group] = origin
            for (app, place) in apps {
                arrangement.appOffsets[app] = CGPoint(x: place.x - origin.x, y: place.y - origin.y)
            }
        }
        return arrangement.separated(for: world)
    }
}
