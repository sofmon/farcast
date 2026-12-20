import CoreGraphics

/// Where everything is drawn, in world units, for one world and one
/// arrangement: the panels, groups and walls, how each line that crosses a
/// wall runs (`plans`), and the hosts and devices, which stand level with
/// where their lines cross. FarCast's own components have no place: the
/// world keeps them, and each instance's FarCast button says them.
public struct WorldGeometry: Sendable, Equatable {
    /// An application group's frame. FarCast's own group has none.
    public struct GroupFrame: Sendable, Equatable {
        public var frame: CGRect
        /// The top band, where the group's name sits and where it is dragged.
        public var header: CGRect
    }

    public struct Territory: Sendable, Equatable {
        /// The instance's wall.
        public var frame: CGRect
        public var header: CGRect
        /// Where the operator's tunnel and the keepers' lines come through
        /// the left wall.
        public var inGate: Gate
        /// Where egress leaves through the right wall.
        public var outGate: Gate
    }

    /// One of a wall's two gates: a band along the wall, from the foot of
    /// the instance's name (`MapMetrics.territoryInset.top` below the wall's
    /// top) to `MapMetrics.gateFoot` above its foot. It grows with the
    /// instance. Every line that crosses the wall crosses it inside its
    /// band, level, at its own height.
    public struct Gate: Sendable, Equatable {
        /// The wall.
        public var x: CGFloat
        /// The band's top end.
        public var y0: CGFloat
        /// The band's bottom end, never above its top.
        public var y1: CGFloat

        /// The band's top end on the wall, where its label stands.
        public var top: CGPoint { CGPoint(x: x, y: y0) }
    }

    /// How one line that crosses its instance's wall runs, from its start to
    /// the wall and on to what stands outside: its host, or the device it
    /// comes from. `Router` draws it.
    public struct LinePlan: Sendable, Equatable {
        /// Egress leaves through its instance's OUT gate, planned from its
        /// app toward its wall. A device's line (the tunnel, a keeper's)
        /// comes in through the IN gate, in a slot, and is not traced.
        public var isEgress: Bool
        /// For egress, where the line meets its app: on its right edge,
        /// unless its first bend leaves from the app's top or bottom edge.
        /// For a device's line, where it ends: `MapMetrics.gateArrival` past
        /// its wall, level with its crossing.
        public var start: CGPoint
        /// Its bends, in order from its app toward its wall. The last one
        /// reaches the crossing's height. A device's line has none.
        public var bends: [Bend]
        /// Where it crosses its wall, inside the gate's band.
        public var crossing: CGPoint
        /// The street it reaches its wall in: the heights it could cross at
        /// without running nearer a panel or a group's name than
        /// `MapMetrics.lineClearance`. Its band spaces the lines that share it
        /// `MapMetrics.lineSpread` apart inside their streets where they fit,
        /// and closer where more lines share a street than it holds. A
        /// device's line's street is its slot's height alone.
        public var street: ClosedRange<CGFloat>
        /// Where it meets what stands outside: where it arrives at its host,
        /// or where it leaves its device.
        public var outside: CGPoint

        /// Where a line steps from one height to another: from `startX`,
        /// level at `from`, to `endX`, level at `to`. Along the line's way
        /// from its app, rightward.
        public struct Bend: Sendable, Equatable {
            public var startX: CGFloat
            public var endX: CGFloat
            public var from: CGFloat
            public var to: CGFloat
            /// Set when the line leaves its app from the app's top or bottom
            /// edge (at `startX`, height `from`) with a quarter turn, because
            /// the app stands flush against what is in its way.
            public var side: Side?

            public enum Side: Sendable, Equatable {
                case top
                case bottom
            }
        }
    }

    /// An instance's grid of cells, in world units: where cell (0, 0)'s
    /// panel stands, and a cell's step across and down. A grid stands where
    /// its instance does; no cell of it moves it.
    public struct Grid: Sendable, Equatable {
        /// The top-left corner of cell (0, 0)'s panel.
        public let origin: CGPoint
        public let pitch: CGSize
        public let panel: CGSize

        public init(origin: CGPoint, pitch: CGSize, panel: CGSize) {
            self.origin = origin
            self.pitch = pitch
            self.panel = panel
        }

        /// The panel of the app on `cell`.
        public func rect(_ cell: Arrangement.Cell) -> CGRect {
            CGRect(
                x: origin.x + CGFloat(cell.col) * pitch.width,
                y: origin.y + CGFloat(cell.row) * pitch.height,
                width: panel.width,
                height: panel.height
            )
        }

        /// The cell whose panel's top-left corner is nearest `topLeft`; a
        /// negative column or row where the point lies left of or above
        /// cell (0, 0).
        public func cell(nearest topLeft: CGPoint) -> Arrangement.Cell {
            Arrangement.Cell(
                col: Self.whole((topLeft.x - origin.x) / pitch.width),
                row: Self.whole((topLeft.y - origin.y) / pitch.height)
            )
        }

        /// `value` rounded to a whole number, held to a million either way,
        /// and 0 where it is not a number.
        private static func whole(_ value: CGFloat) -> Int {
            let rounded = value.rounded()
            guard rounded.isFinite else { return 0 }
            return Int(min(max(rounded, -1_000_000), 1_000_000))
        }
    }

    public private(set) var apps: [String: CGRect] = [:]
    public private(set) var groups: [String: GroupFrame] = [:]
    public private(set) var territories: [String: Territory] = [:]
    public private(set) var hosts: [String: CGRect] = [:]
    public private(set) var devices: [String: CGRect] = [:]
    /// Instance id → its room's rect. An instance with no applications —
    /// never read, freshly installed, or whose apps section failed — keeps
    /// the room of one cell as its content, on the cell its room key
    /// (`Arrangement.roomKey`) says, inset as a group's frame is. Its wall,
    /// gates, label and FarCast button stand round it as round any content;
    /// inside it the map writes one note.
    public private(set) var rooms: [String: CGRect] = [:]
    /// Instance id → its grid, which its arrangement's cells are counted in.
    public private(set) var grids: [String: Grid] = [:]
    /// Connection id → how that line runs, for every line that crosses a
    /// wall and has both its ends on the map.
    public private(set) var plans: [String: LinePlan] = [:]
    /// Everything above; the "whole world" view fits this.
    public private(set) var bounds: CGRect = .null
    /// Where a device's line has climbed, in the corridor between the
    /// devices and every wall, to the height it crosses its wall at; from
    /// here it runs level in. `MapMetrics.levelRun` left of the leftmost wall.
    public private(set) var corridorX: CGFloat = 0
    /// The sizes everything above was laid out with.
    public let metrics: MapMetrics

    /// The map of `world` with its apps on the cells `arrangement` gives.
    ///
    /// Instances stack top to bottom in the world's order. Each one's grid
    /// stands so that its wall's top is its band's top where its first row
    /// is row 0: `territoryInset.top` and `groupInset.top` above cell
    /// (0, 0)'s panel, and `territoryInset.side` and `groupInset.side` in
    /// from the map's left edge. The first instance's band starts at 0;
    /// each later one `instanceGap` below the foot of the band before it,
    /// its wall and its hosts. Hosts stand level with their lines, which
    /// need the walls first: so the instances are stacked by their walls
    /// and planned, and where any instance's hosts reach below its wall,
    /// the instances below it are stacked again by the bands and planned
    /// again. Hosts stand by their own wall and lines alone, so that second
    /// plan's bands are the first's, moved.
    public init(world: World, index: WorldIndex, arrangement: Arrangement, metrics: MapMetrics) {
        self.metrics = metrics
        lay(world: world, arrangement: arrangement, tops: nil)
        plan(world: world, index: index)
        var tops: [CGFloat] = [], top: CGFloat = 0
        var restacked = false
        for instance in world.instances {
            guard let grid = grids[instance.id], let wall = territories[instance.id]?.frame else { continue }
            let was = grid.origin.y - metrics.groupInset.top - metrics.territoryInset.top
            if abs(was - top) > 1e-9 { restacked = true }
            tops.append(top)
            var band = wall
            for host in world.hosts where host.instanceID == instance.id {
                if let rect = hosts[host.id] { band = band.union(rect) }
            }
            top += band.maxY - was + metrics.instanceGap
        }
        if restacked {
            lay(world: world, arrangement: arrangement, tops: tops)
            plan(world: world, index: index)
        }
    }

    /// Lays each instance's panels, group frames, room and wall out on its
    /// grid, its band's top at `tops`' entry for it, in the world's order;
    /// with no tops, each band's top `instanceGap` below the wall before.
    private mutating func lay(world: World, arrangement: Arrangement, tops: [CGFloat]?) {
        let groupInset = metrics.groupInset, territoryInset = metrics.territoryInset
        apps = [:]
        groups = [:]
        territories = [:]
        rooms = [:]
        grids = [:]
        var next: CGFloat = 0
        for (position, instance) in world.instances.enumerated() {
            let top = tops.map { position < $0.count ? $0[position] : next } ?? next
            let grid = Grid(
                origin: CGPoint(x: territoryInset.side + groupInset.side, y: top + territoryInset.top + groupInset.top),
                pitch: metrics.pitch,
                panel: metrics.panel
            )
            grids[instance.id] = grid
            var content = CGRect.null
            for group in instance.groups where !group.isSystem {
                let origin = arrangement.groupOrigins[group.id] ?? .zero
                var panels = CGRect.null
                for app in group.apps {
                    let rect = grid.rect(origin + (arrangement.appOffsets[app.id] ?? .zero))
                    apps[app.id] = rect
                    panels = panels.union(rect)
                }
                if panels.isNull {
                    // A group with no apps still keeps its cell.
                    panels = grid.rect(origin)
                }
                let frame = Self.framed(panels, groupInset)
                groups[group.id] = GroupFrame(
                    frame: frame,
                    header: CGRect(x: frame.minX, y: frame.minY, width: frame.width, height: groupInset.top)
                )
                content = content.union(frame)
            }
            if content.isNull {
                // A room: one cell's frame, where its key says.
                content = Self.framed(grid.rect(arrangement.groupOrigins[Arrangement.roomKey(instance.id)] ?? .zero), groupInset)
                rooms[instance.id] = content
            }

            let frame = Self.framed(content, territoryInset)
            let y0 = frame.origin.y + territoryInset.top
            let y1 = max(y0, frame.origin.y + frame.size.height - metrics.gateFoot)
            territories[instance.id] = Territory(
                frame: frame,
                header: CGRect(x: frame.minX, y: frame.minY, width: frame.width, height: territoryInset.top),
                inGate: Gate(x: frame.origin.x, y0: y0, y1: y1),
                outGate: Gate(x: frame.origin.x + frame.size.width, y0: y0, y1: y1)
            )
            next = frame.maxY + metrics.instanceGap
        }
    }

    /// `rect` with `inset` round it: its sides each side, its top above and
    /// its bottom below.
    private static func framed(_ rect: CGRect, _ inset: MapMetrics.Inset) -> CGRect {
        CGRect(
            x: rect.minX - inset.side,
            y: rect.minY - inset.top,
            width: rect.width + 2 * inset.side,
            height: rect.height + inset.top + inset.bottom
        )
    }

    /// The map round panels, group frames and walls already placed, its
    /// lines planned as they are for an arrangement: for layouts given as
    /// places rather than an arrangement, as tests of the planner's rarer
    /// ways give them, with two panels nearer than the standard arrangement
    /// puts them.
    init(
        world: World,
        index: WorldIndex,
        apps: [String: CGRect],
        groups: [String: GroupFrame],
        territories: [String: Territory],
        metrics: MapMetrics
    ) {
        self.metrics = metrics
        self.apps = apps
        self.groups = groups
        self.territories = territories
        plan(world: world, index: index)
    }

    /// Plans the lines that cross a wall, places the hosts and devices from
    /// the plan, and takes the bounds of everything placed.
    private mutating func plan(world: World, index: WorldIndex) {
        let planner = LinePlanner(world: world, index: index, apps: apps, groups: groups, territories: territories, metrics: metrics)
        plans = planner.plans
        hosts = planner.hosts
        devices = planner.devices
        if let left = territories.values.map(\.frame.minX).min() {
            corridorX = left - metrics.levelRun
        }
        bounds = Self.bounds(
            of: Array(apps.values) + groups.values.map(\.frame) + territories.values.map(\.frame) + Array(hosts.values) + Array(devices.values)
        )
    }

    /// The smallest rect holding every rect of `rects`; null for none. Its
    /// sides are the least and the greatest of theirs, taken as numbers and
    /// joined once, so the same rects in any order give the same rect to
    /// the last bit: joining rects one at a time rounds the far side anew
    /// at each, so the dictionaries' order, which changes from one launch
    /// to the next, would change the bounds, and the cameras fitted to them.
    static func bounds(of rects: [CGRect]) -> CGRect {
        var minX = CGFloat.infinity, minY = CGFloat.infinity
        var maxX = -CGFloat.infinity, maxY = -CGFloat.infinity
        for rect in rects where !rect.isNull {
            minX = min(minX, rect.minX)
            minY = min(minY, rect.minY)
            maxX = max(maxX, rect.maxX)
            maxY = max(maxY, rect.maxY)
        }
        guard minX <= maxX, minY <= maxY else { return .null }
        return CGRect(x: minX, y: minY, width: maxX - minX, height: maxY - minY)
    }

    /// The instance whose territory holds `point`, or failing that the one
    /// whose territory is nearest to it.
    public func instance(nearest point: CGPoint) -> String? {
        territories.min { a, b in
            let da = a.value.frame.distance(to: point), db = b.value.frame.distance(to: point)
            return (da, a.key) < (db, b.key)
        }?.key
    }
}

/// Where a point of the map lies in what it lies in, so that it can be found
/// again on the map laid out anew: drawn at another size, or with a drag put
/// back. Each case holds the point as fractions of its rect, 0 at the rect's
/// left edge or top and 1 at its right edge or foot.
public enum MapAnchor: Sendable, Equatable {
    /// A point of the open FarCast sheet, the sheet's own point, as fractions
    /// of the sheet's frame.
    case sheet(CGPoint)
    /// A point of an app's panel, by the app's id.
    case app(String, CGPoint)
    /// A point inside an instance's wall, in no app's panel, by the
    /// instance's id.
    case territory(String, CGPoint)
    /// Any other point, as fractions of the world's bounds.
    case world(CGPoint)
}

extension WorldGeometry {
    /// What `point`, a world point, lies in: the open FarCast sheet, where
    /// `sheet` gives its frame and the sheet's own point there; else the app
    /// whose panel holds it, the first in the apps' ids' order; else the
    /// instance whose wall holds it, the first in the instances' ids' order;
    /// else the world's bounds. The sheet comes first because it is drawn
    /// over the apps under it, so its caller gives it only where the point
    /// lies on the sheet as drawn.
    public func anchor(at point: CGPoint, sheet: (frame: CGRect, point: CGPoint)?) -> MapAnchor {
        if let sheet { return .sheet(Self.fractions(of: sheet.point, in: sheet.frame)) }
        if let app = apps.filter({ $0.value.contains(point) }).min(by: { $0.key < $1.key }) {
            return .app(app.key, Self.fractions(of: point, in: app.value))
        }
        if let territory = territories.filter({ $0.value.frame.contains(point) }).min(by: { $0.key < $1.key }) {
            return .territory(territory.key, Self.fractions(of: point, in: territory.value.frame))
        }
        return .world(Self.fractions(of: point, in: bounds))
    }

    /// Where `anchor` lies on this map, the open sheet's frame being
    /// `sheet`: at its fractions of its rect here, or, where that rect is
    /// gone (the app, the instance, or the sheet), at the same fractions of
    /// the world's bounds. With no bounds either, the origin.
    public func point(for anchor: MapAnchor, sheet: CGRect?) -> CGPoint {
        let rect: CGRect?, fractions: CGPoint
        switch anchor {
        case .sheet(let at): (rect, fractions) = (sheet, at)
        case .app(let id, let at): (rect, fractions) = (apps[id], at)
        case .territory(let id, let at): (rect, fractions) = (territories[id]?.frame, at)
        case .world(let at): (rect, fractions) = (bounds, at)
        }
        let found = rect.flatMap { $0.isNull ? nil : $0 } ?? bounds
        guard !found.isNull else { return .zero }
        return CGPoint(x: found.minX + fractions.x * found.width, y: found.minY + fractions.y * found.height)
    }

    /// `point` as fractions of `rect`: 0 along a side of no length, and both
    /// 0 for no rect.
    private static func fractions(of point: CGPoint, in rect: CGRect) -> CGPoint {
        guard !rect.isNull else { return .zero }
        return CGPoint(
            x: rect.width > 0 ? (point.x - rect.minX) / rect.width : 0,
            y: rect.height > 0 ? (point.y - rect.minY) / rect.height : 0
        )
    }
}

extension CGRect {
    /// 0 inside the rectangle, otherwise the distance to its nearest edge.
    public func distance(to point: CGPoint) -> CGFloat {
        let dx = max(minX - point.x, 0, point.x - maxX)
        let dy = max(minY - point.y, 0, point.y - maxY)
        return (dx * dx + dy * dy).squareRoot()
    }
}
