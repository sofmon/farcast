import CoreGraphics

/// Where a place is on the region map: equirectangular, so x and y are
/// linear in longitude and latitude, as the land mask's cells are. In world
/// units, `perDegree` to a degree, so `Camera`, whose closest is one screen
/// point to a unit, zooms from the whole world in to 20 points a degree.
public enum WorldProjection {
    public static let perDegree: CGFloat = 20
    /// The whole world.
    public static let world = CGRect(x: 0, y: 0, width: 360 * perDegree, height: 180 * perDegree)
    /// What the map shows of it: 78° north to 54° south. No region lies
    /// beyond, and the Arctic islands and Antarctica would take a fifth of
    /// the height. Dots of land 2, 3 or 4 degrees apart, as the whole map's
    /// are on a Mac, are cut by neither edge.
    public static let shown = rect(north: 78, south: -54, west: -180, east: 180)

    public static func point(latitude: CGFloat, longitude: CGFloat) -> CGPoint {
        CGPoint(x: (longitude + 180) * perDegree, y: (90 - latitude) * perDegree)
    }

    public static func point(_ region: Region) -> CGPoint {
        point(latitude: CGFloat(region.latitude), longitude: CGFloat(region.longitude))
    }

    static func rect(north: CGFloat, south: CGFloat, west: CGFloat, east: CGFloat) -> CGRect {
        let a = point(latitude: north, longitude: west), b = point(latitude: south, longitude: east)
        return CGRect(x: a.x, y: a.y, width: b.x - a.x, height: b.y - a.y)
    }
}

/// Where the region map's camera may go: out no further than the whole of
/// `WorldProjection.shown`, and never past its edge. The app map's own
/// bounds (`CameraBounds`) let a world drift half out of view under a HUD;
/// this map has no HUD, and its world has an edge.
public struct RegionCamera: Sendable, Equatable {
    /// How far a fitted region stands from the map's edge, in points.
    public static let margin: CGFloat = 44

    public let viewport: CGSize

    public init(viewport: CGSize) {
        self.viewport = viewport
    }

    /// The whole map, centred.
    public var whole: Camera {
        Camera.fitting(WorldProjection.shown, in: viewport, margin: 0)
    }

    /// `camera` brought inside.
    public func clamped(_ camera: Camera) -> Camera {
        let whole = whole
        let scale = max(camera.scale, whole.scale)
        let shown = WorldProjection.shown
        func held(_ centre: CGFloat, _ low: CGFloat, _ high: CGFloat, _ span: CGFloat) -> CGFloat {
            guard centre.isFinite, high - low > span else { return (low + high) / 2 }
            return min(max(centre, low + span / 2), high - span / 2)
        }
        return Camera(
            center: CGPoint(
                x: held(camera.center.x, shown.minX, shown.maxX, viewport.width / scale),
                y: held(camera.center.y, shown.minY, shown.maxY, viewport.height / scale)
            ),
            scale: scale
        )
    }

    public func panned(_ camera: Camera, by delta: CGSize) -> Camera {
        clamped(camera.panned(by: delta))
    }

    /// `camera` zoomed by `factor`, the place under `anchor` kept there but
    /// at an edge. At the farthest out it stops without drifting.
    public func zoomed(_ camera: Camera, by factor: CGFloat, keeping anchor: CGPoint) -> Camera {
        guard factor.isFinite, factor > 0 else { return clamped(camera) }
        return clamped(camera.zoomed(by: max(factor, whole.scale / camera.scale), keeping: anchor, in: viewport))
    }

    /// The camera that shows every one of `regions`, `margin` clear of the
    /// edge; the whole map for none.
    public func fitting(_ regions: [Region]) -> Camera {
        let points = regions.map { WorldProjection.point($0) }
        guard let first = points.first else { return whole }
        let rect = points.dropFirst().reduce(CGRect(origin: first, size: .zero)) { $0.union(CGRect(origin: $1, size: .zero)) }
        return clamped(Camera.fitting(rect, in: viewport, margin: Self.margin))
    }
}

/// What a press on the region map means.
public enum RegionPick: Sendable, Equatable {
    /// The one region it selects.
    case region(String)
    /// Several stand too close to tell apart: the camera goes in to show
    /// them, and nothing is selected.
    case closer([String])
    case nothing

    /// How far from a dot a press still means it: a target 28 points across.
    public static let reach: CGFloat = 14

    /// What a press at `point` of the viewport means: the one region within
    /// reach; or, where two or more are, those, to go in on. Where going in
    /// would come no closer than `camera` already is, the nearest is taken,
    /// so no press at the closest is ever without an answer.
    public static func at(_ point: CGPoint, in regions: [Region], camera: Camera, viewport: CGSize) -> RegionPick {
        let near = regions
            .map { region in
                let p = camera.screen(WorldProjection.point(region), in: viewport)
                return (region: region, distance: hypot(p.x - point.x, p.y - point.y))
            }
            .filter { $0.distance <= reach }
            .sorted { ($0.distance, $0.region.id) < ($1.distance, $1.region.id) }
        guard let nearest = near.first else { return .nothing }
        guard near.count > 1 else { return .region(nearest.region.id) }
        let closer = RegionCamera(viewport: viewport).fitting(near.map(\.region))
        guard closer.scale > camera.scale * 1.01 else { return .region(nearest.region.id) }
        return .closer(near.map(\.region.id))
    }
}
