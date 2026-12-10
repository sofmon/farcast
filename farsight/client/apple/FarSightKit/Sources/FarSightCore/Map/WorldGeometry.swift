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
    /// the instance's name (`Metrics.territoryInset.top` below the wall's
    /// top) to `Metrics.gateFoot` above its foot. It grows with the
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
        /// For a device's line, where it ends: `Metrics.gateArrival` past
        /// its wall, level with its crossing.
        public var start: CGPoint
        /// Its bends, in order from its app toward its wall. The last one
        /// reaches the crossing's height. A device's line has none.
        public var bends: [Bend]
        /// Where it crosses its wall, inside the gate's band.
        public var crossing: CGPoint
        /// The street it reaches its wall in: the heights it could cross at
        /// without running nearer a panel or a group's name than
        /// `Metrics.lineClearance`. Its band spaces the lines that share it
        /// `Metrics.lineSpread` apart inside their streets where they fit,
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

    public private(set) var apps: [String: CGRect] = [:]
    public private(set) var groups: [String: GroupFrame] = [:]
    public private(set) var territories: [String: Territory] = [:]
    public private(set) var hosts: [String: CGRect] = [:]
    public private(set) var devices: [String: CGRect] = [:]
    /// Instance id → its room's rect. An instance with no applications —
    /// never read, freshly installed, or whose apps section failed — keeps
    /// the room of one one-panel group as its content, where its room key
    /// (`Arrangement.roomKey`) says. Its wall, gates, label and FarCast
    /// button stand round it as round any content; inside it the map
    /// writes one note.
    public private(set) var rooms: [String: CGRect] = [:]
    /// Connection id → how that line runs, for every line that crosses a
    /// wall and has both its ends on the map.
    public private(set) var plans: [String: LinePlan] = [:]
    /// Everything above; the "whole world" view fits this.
    public private(set) var bounds: CGRect = .null
    /// Where a device's line has climbed, in the corridor between the
    /// devices and every wall, to the height it crosses its wall at; from
    /// here it runs level in. `Metrics.levelRun` left of the leftmost wall.
    public private(set) var corridorX: CGFloat = 0

    public init(world: World, index: WorldIndex, arrangement: Arrangement) {
        let groupInset = Metrics.groupInset, territoryInset = Metrics.territoryInset

        for instance in world.instances {
            var content = CGRect.null
            for group in instance.groups where !group.isSystem {
                let origin = arrangement.groupOrigins[group.id] ?? .zero
                var panels = CGRect.null
                for app in group.apps {
                    let offset = arrangement.appOffsets[app.id] ?? .zero
                    let rect = CGRect(
                        origin: CGPoint(x: origin.x + offset.x, y: origin.y + offset.y),
                        size: Metrics.panel
                    )
                    apps[app.id] = rect
                    panels = panels.union(rect)
                }
                if panels.isNull {
                    // A group with no apps still keeps its place.
                    panels = CGRect(origin: origin, size: Metrics.panel)
                }
                let frame = CGRect(
                    x: panels.minX - groupInset.side,
                    y: panels.minY - groupInset.top,
                    width: panels.width + 2 * groupInset.side,
                    height: panels.height + groupInset.top + groupInset.bottom
                )
                groups[group.id] = GroupFrame(
                    frame: frame,
                    header: CGRect(x: frame.minX, y: frame.minY, width: frame.width, height: groupInset.top)
                )
                content = content.union(frame)
            }
            if content.isNull {
                // A room: one one-panel group's frame, where its key says.
                let anchor = arrangement.groupOrigins[Arrangement.roomKey(instance.id)] ?? .zero
                content = CGRect(
                    x: anchor.x - groupInset.side,
                    y: anchor.y - groupInset.top,
                    width: Metrics.panel.width + 2 * groupInset.side,
                    height: Metrics.panel.height + groupInset.top + groupInset.bottom
                )
                rooms[instance.id] = content
            }

            let frame = CGRect(
                x: content.minX - territoryInset.side,
                y: content.minY - territoryInset.top,
                width: content.width + 2 * territoryInset.side,
                height: content.height + territoryInset.top + territoryInset.bottom
            )
            let y0 = frame.origin.y + territoryInset.top
            let y1 = max(y0, frame.origin.y + frame.size.height - Metrics.gateFoot)
            territories[instance.id] = Territory(
                frame: frame,
                header: CGRect(x: frame.minX, y: frame.minY, width: frame.width, height: territoryInset.top),
                inGate: Gate(x: frame.origin.x, y0: y0, y1: y1),
                outGate: Gate(x: frame.origin.x + frame.size.width, y0: y0, y1: y1)
            )
        }

        let planner = LinePlanner(world: world, index: index, apps: apps, groups: groups, territories: territories)
        plans = planner.plans
        hosts = planner.hosts
        devices = planner.devices
        if let left = territories.values.map(\.frame.minX).min() {
            corridorX = left - Metrics.levelRun
        }

        for rect in Array(apps.values) + groups.values.map(\.frame) + territories.values.map(\.frame)
            + Array(hosts.values) + Array(devices.values) {
            bounds = bounds.union(rect)
        }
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

extension CGRect {
    /// 0 inside the rectangle, otherwise the distance to its nearest edge.
    public func distance(to point: CGPoint) -> CGFloat {
        let dx = max(minX - point.x, 0, point.x - maxX)
        let dy = max(minY - point.y, 0, point.y - maxY)
        return (dx * dx + dy * dy).squareRoot()
    }
}
