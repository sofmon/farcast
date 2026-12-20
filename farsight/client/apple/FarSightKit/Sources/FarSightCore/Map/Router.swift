import CoreGraphics

/// How one connection is drawn: a chain of cubic Bézier segments in world
/// units, what it ends in, and where its label goes.
public struct Route: Sendable, Equatable {
    public struct Segment: Sendable, Equatable {
        public var start: CGPoint
        public var control1: CGPoint
        public var control2: CGPoint
        public var end: CGPoint

        public func point(at t: CGFloat) -> CGPoint {
            let u = 1 - t
            let a = u * u * u, b = 3 * u * u * t, c = 3 * u * t * t, d = t * t * t
            return CGPoint(
                x: a * start.x + b * control1.x + c * control2.x + d * end.x,
                y: a * start.y + b * control1.y + c * control2.y + d * end.y
            )
        }
    }

    public enum End: Sendable, Equatable {
        /// It arrives.
        case arrow
        /// It was refused at the wall and never crossed.
        case wall
    }

    public enum LabelPlacement: Sendable, Equatable {
        /// The label starts at `labelPoint`, beside a host or a device.
        case leading
        /// The label is centred on `labelPoint`, on the line.
        case centered
    }

    public var segments: [Segment]
    public var end: End
    public var labelPoint: CGPoint
    public var labelPlacement: LabelPlacement
    /// This label's place among the labels that share its point, and how
    /// many share it. Labels are drawn at a fixed size, so the drawing
    /// spreads them in screen points, not here in world units.
    public var labelStack: (index: Int, count: Int) = (0, 1)

    public static func == (a: Route, b: Route) -> Bool {
        a.segments == b.segments && a.end == b.end && a.labelPoint == b.labelPoint
            && a.labelPlacement == b.labelPlacement && a.labelStack == b.labelStack
    }
}

/// Routes every connection the way the map's honesty needs: anything that
/// crosses an instance's wall crosses it inside that wall's gate, level, as
/// `WorldGeometry` plans it, so no line ever suggests a path FatLine does
/// not see. A line inside a wall runs between its panels' facing edges
/// (`between`).
public enum Router {
    public static func routes(world: World, index: WorldIndex, geometry: WorldGeometry) -> [String: Route] {
        let metrics = geometry.metrics
        let runSwitch = metrics.runSwitch, reach = metrics.runReach
        var routes: [String: Route] = [:]
        var deviceLines: [(id: String, label: String, climb: Route.Segment)] = []
        for connection in world.connections.stablySorted(by: { LinePlanner.compare($0.id, $1.id) < 0 }) {
            if let plan = geometry.plans[connection.id] {
                let refused = connection.evidence == .denied
                let toWall = path(plan, metrics: metrics)
                if plan.isEgress {
                    guard case .host(let hostID) = connection.to, let host = geometry.hosts[hostID] else { continue }
                    let label = CGPoint(x: host.origin.x + host.size.width + metrics.hostLabelGap, y: host.origin.y + host.size.height / 2)
                    routes[connection.id] = Route(
                        segments: refused ? toWall : toWall + [run(plan.crossing, plan.outside, switch: runSwitch, reach: reach)],
                        end: refused ? .wall : .arrow,
                        labelPoint: label,
                        labelPlacement: .leading
                    )
                } else {
                    // From its device the line climbs across the corridor,
                    // where no instance stands, to the height it crosses
                    // at, runs level in through its gate and, unless it was
                    // refused there, ends just past it.
                    let climbed = CGPoint(x: geometry.corridorX, y: plan.crossing.y)
                    let climb = run(plan.outside, climbed, switch: runSwitch, reach: reach)
                    let inside = refused ? [] : toWall.reversed().map(backward)
                    routes[connection.id] = Route(
                        segments: [climb, straight(climbed, plan.crossing)] + inside,
                        end: refused ? .wall : .arrow,
                        labelPoint: climb.point(at: 0.5),
                        labelPlacement: .centered
                    )
                    deviceLines.append((connection.id, connection.label, climb))
                }
            } else if !connection.crossesWall {
                guard let from = connection.from.appID.flatMap({ geometry.apps[$0] }),
                      let to = connection.to.appID.flatMap({ geometry.apps[$0] }) else { continue }
                let segment = between(from, to, reach: reach)
                routes[connection.id] = Route(
                    segments: [segment],
                    end: .arrow,
                    labelPoint: segment.point(at: 0.5),
                    labelPlacement: .centered
                )
            }
        }
        placeDeviceLabels(deviceLines, &routes, metrics: metrics)

        // Labels that would stand on one point, as those of lines to one
        // host do, are stacked, in a stable order.
        var byPoint: [String: [String]] = [:]
        for (id, route) in routes {
            byPoint["\(route.labelPoint.x),\(route.labelPoint.y)", default: []].append(id)
        }
        for ids in byPoint.values where ids.count > 1 {
            for (i, id) in ids.sorted().enumerated() {
                routes[id]?.labelStack = (i, ids.count)
            }
        }
        return routes
    }

    /// A planned line from its start to its wall: level runs and bends, the
    /// last reaching the height it crosses at, and level for at least
    /// `MapMetrics.levelRun` before the wall. For egress the start is its app;
    /// for a device's line, which has no bends, it is the line's end past
    /// the wall, and this is its way in, backwards.
    private static func path(_ plan: WorldGeometry.LinePlan, metrics: MapMetrics) -> [Route.Segment] {
        var path: [Route.Segment] = []
        var p = plan.start
        for bend in plan.bends {
            let q = CGPoint(x: bend.endX, y: bend.to)
            if bend.side != nil {
                // It leaves its app's top or bottom edge with a quarter turn.
                path.append(corner(CGPoint(x: bend.startX, y: bend.from), q))
            } else {
                if abs(bend.startX - p.x) > 1 {
                    let level = CGPoint(x: bend.startX, y: p.y)
                    path.append(straight(p, level))
                    p = level
                }
                path.append(Self.bend(p, q))
            }
            p = q
        }
        let wall = plan.crossing
        if abs(p.y - wall.y) < 1e-6 {
            path.append(straight(p, wall))
        } else {
            let direction: CGFloat = plan.isEgress ? 1 : -1
            let level = CGPoint(x: wall.x - direction * min(metrics.levelRun, abs(wall.x - p.x) / 4), y: wall.y)
            path.append(run(p, level, switch: metrics.runSwitch, reach: metrics.runReach))
            path.append(straight(level, wall))
        }
        return path
    }

    /// A device's line's label stands at the middle of its climb across the
    /// corridor. Where another line passes under it there, judged at
    /// `MapMetrics.labelScale`, it slides along its climb to the nearest place
    /// none does, or else where fewest do.
    private static func placeDeviceLabels(
        _ lines: [(id: String, label: String, climb: Route.Segment)],
        _ routes: inout [String: Route],
        metrics: MapMetrics
    ) {
        guard !lines.isEmpty else { return }
        let ids = routes.keys.sorted()
        // Each route's box, from its segments' control points, which hold
        // its curve, a unit wider all round. A route whose box lies wholly
        // off a label's has no point under it; the others are sampled when
        // first needed.
        let boxes = ids.map { id in
            var box = (x0: CGFloat.infinity, y0: CGFloat.infinity, x1: -CGFloat.infinity, y1: -CGFloat.infinity)
            for s in routes[id]?.segments ?? [] {
                for p in [s.start, s.control1, s.control2, s.end] {
                    box = (min(box.x0, p.x - 1), min(box.y0, p.y - 1), max(box.x1, p.x + 1), max(box.y1, p.y + 1))
                }
            }
            return box
        }
        var drawn = [[CGPoint]?](repeating: nil, count: ids.count)
        for line in lines {
            // The label's half width and half height in world units: an
            // estimate of its text at 11.5 points, with its chip's room.
            let w = (CGFloat(line.label.utf16.count) * 11.5 * 0.56 + 10) / metrics.labelScale / 2 + metrics.labelPad
            let h = (11.5 + 7) / metrics.labelScale / 2
            let spots = [0.5, 0.4, 0.6, 0.3, 0.7, 0.2, 0.8].map { line.climb.point(at: $0) }
            func hidden(_ p: CGPoint) -> Int {
                var count = 0
                for (k, id) in ids.enumerated() where id != line.id {
                    let box = boxes[k]
                    guard box.x1 - p.x > -w, box.x0 - p.x < w, box.y1 - p.y > -h, box.y0 - p.y < h else { continue }
                    let points = drawn[k] ?? sampled(routes[id]?.segments ?? [], 64)
                    drawn[k] = points
                    if points.contains(where: { abs($0.x - p.x) < w && abs($0.y - p.y) < h }) { count += 1 }
                }
                return count
            }
            var best: (point: CGPoint, count: Int)?
            for spot in spots {
                let count = hidden(spot)
                if best.map({ count < $0.count }) ?? true { best = (spot, count) }
                if count == 0 { break }
            }
            if let best { routes[line.id]?.labelPoint = best.point }
        }
    }

    /// The segments' points at `n` steps each, the first point once.
    private static func sampled(_ segments: [Route.Segment], _ n: Int) -> [CGPoint] {
        var points: [CGPoint] = []
        for (k, segment) in segments.enumerated() {
            for i in (k == 0 ? 0 : 1)...n { points.append(segment.point(at: CGFloat(i) / CGFloat(n))) }
        }
        return points
    }

    /// The segment run the other way.
    static func backward(_ s: Route.Segment) -> Route.Segment {
        Route.Segment(start: s.end, control1: s.control2, control2: s.control1, end: s.start)
    }

    /// A bend confined to the span between its ends: it leaves and arrives
    /// level and turns in the middle.
    static func bend(_ a: CGPoint, _ b: CGPoint) -> Route.Segment {
        let r = (b.x - a.x) / 2
        return Route.Segment(start: a, control1: CGPoint(x: a.x + r, y: a.y), control2: CGPoint(x: b.x - r, y: b.y), end: b)
    }

    /// A quarter turn: it leaves vertically and arrives level.
    static func corner(_ a: CGPoint, _ b: CGPoint) -> Route.Segment {
        let k: CGFloat = 0.5523
        return Route.Segment(
            start: a,
            control1: CGPoint(x: a.x, y: a.y + (b.y - a.y) * k),
            control2: CGPoint(x: b.x - (b.x - a.x) * k, y: b.y),
            end: b
        )
    }

    /// From a to b: straight when level; otherwise a horizontal S, or a bend
    /// where they are under `runSwitch` apart across, so close that the S's
    /// reach of at least `reach` a side would overshoot.
    static func run(_ a: CGPoint, _ b: CGPoint, switch runSwitch: CGFloat, reach: CGFloat) -> Route.Segment {
        if abs(a.y - b.y) < 1e-6 { return straight(a, b) }
        return abs(b.x - a.x) >= runSwitch ? horizontal(a, b, reach: reach) : bend(a, b)
    }

    /// A straight segment.
    static func straight(_ a: CGPoint, _ b: CGPoint) -> Route.Segment {
        Route.Segment(
            start: a,
            control1: CGPoint(x: a.x + (b.x - a.x) / 3, y: a.y + (b.y - a.y) / 3),
            control2: CGPoint(x: a.x + 2 * (b.x - a.x) / 3, y: a.y + 2 * (b.y - a.y) / 3),
            end: b
        )
    }

    /// A segment that leaves and arrives horizontally, its control points
    /// half the way across from its ends, and at least `reach`.
    static func horizontal(_ a: CGPoint, _ b: CGPoint, reach least: CGFloat) -> Route.Segment {
        let reach = max(abs(b.x - a.x) * 0.5, least)
        let direction: CGFloat = b.x >= a.x ? 1 : -1
        return Route.Segment(
            start: a,
            control1: CGPoint(x: a.x + reach * direction, y: a.y),
            control2: CGPoint(x: b.x - reach * direction, y: b.y),
            end: b
        )
    }

    /// A segment that leaves and arrives vertically, its control points
    /// half the way down from its ends, and at least `reach`.
    static func vertical(_ a: CGPoint, _ b: CGPoint, reach least: CGFloat) -> Route.Segment {
        let reach = max(abs(b.y - a.y) * 0.5, least)
        let direction: CGFloat = b.y >= a.y ? 1 : -1
        return Route.Segment(
            start: a,
            control1: CGPoint(x: a.x, y: a.y + reach * direction),
            control2: CGPoint(x: b.x, y: b.y - reach * direction),
            end: b
        )
    }

    /// Between two panels, from the facing edges, with control points at
    /// least `reach` from them.
    static func between(_ a: CGRect, _ b: CGRect, reach: CGFloat) -> Route.Segment {
        let dx = b.midX - a.midX, dy = b.midY - a.midY
        if abs(dx) >= abs(dy) {
            return horizontal(
                CGPoint(x: dx >= 0 ? a.maxX : a.minX, y: a.midY),
                CGPoint(x: dx >= 0 ? b.minX : b.maxX, y: b.midY),
                reach: reach
            )
        }
        return vertical(
            CGPoint(x: a.midX, y: dy >= 0 ? a.maxY : a.minY),
            CGPoint(x: b.midX, y: dy >= 0 ? b.minY : b.maxY),
            reach: reach
        )
    }
}
