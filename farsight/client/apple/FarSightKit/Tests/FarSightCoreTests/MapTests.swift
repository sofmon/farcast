import CoreGraphics
import Foundation
import Testing
@testable import FarSightCore
import FarSightFixtures

@Suite("Where things sit on the map")
struct MapTests {
    let world: World
    let index: WorldIndex
    let geometry: WorldGeometry

    init() throws {
        world = try Fixtures.world()
        index = WorldIndex(world)
        geometry = WorldGeometry(world: world, index: index, arrangement: .standard(for: world))
    }

    @Test("every app, group, host and device has a place")
    func everythingIsPlaced() {
        #expect(Set(geometry.apps.keys) == Set(index.apps.keys))
        #expect(Set(geometry.groups.keys) == Set(index.groups.keys))
        #expect(Set(geometry.territories.keys) == Set(index.instances.keys))
        #expect(Set(geometry.hosts.keys) == Set(index.hosts.keys))
        #expect(Set(geometry.devices.keys) == Set(index.devices.keys))
        for rect in geometry.apps.values { #expect(geometry.bounds.contains(rect)) }
    }

    @Test("in the standard arrangement nothing overlaps")
    func nothingOverlaps() {
        func disjoint(_ rects: [CGRect]) -> Bool {
            for (i, a) in rects.enumerated() {
                for b in rects[(i + 1)...] where a.intersects(b) { return false }
            }
            return true
        }
        #expect(disjoint(Array(geometry.apps.values)))
        #expect(disjoint(geometry.groups.values.map(\.frame)))
        #expect(disjoint(geometry.territories.values.map(\.frame)))
        #expect(disjoint(Array(geometry.hosts.values)))
        #expect(disjoint(Array(geometry.devices.values)))
    }

    @Test("every app sits inside its group, and every group inside its instance")
    func nesting() {
        for (appID, rect) in geometry.apps {
            let group = index.groupOfApp[appID]!
            #expect(geometry.groups[group]!.frame.contains(rect))
        }
        for (groupID, frame) in geometry.groups {
            let instance = index.instanceOfGroup[groupID]!
            #expect(geometry.territories[instance]!.frame.contains(frame.frame))
        }
    }

    @Test("hosts stand outside the right wall, devices left of every wall")
    func outsiders() {
        for host in world.hosts {
            #expect(geometry.hosts[host.id]!.minX > geometry.territories[host.instanceID]!.frame.maxX)
        }
        let left = geometry.territories.values.map(\.frame.minX).min()!
        for rect in geometry.devices.values { #expect(rect.maxX < left) }
    }

    @Test("each gate is a band along its wall, from the foot of the instance's name to just above the wall's foot")
    func gates() {
        for instance in world.instances {
            let territory = geometry.territories[instance.id]!
            let frame = territory.frame
            let y0 = frame.minY + Metrics.territoryInset.top, y1 = frame.maxY - Metrics.gateFoot
            #expect(territory.header.maxY == y0)
            #expect(territory.inGate == WorldGeometry.Gate(x: frame.minX, y0: y0, y1: y1))
            #expect(territory.outGate == WorldGeometry.Gate(x: frame.maxX, y0: y0, y1: y1))
            #expect(territory.outGate.top == CGPoint(x: frame.maxX, y: y0))
        }
    }

    @Test("a gate's band grows with its instance")
    func gatesGrow() {
        var arrangement = Arrangement.standard(for: world)
        arrangement.appOffsets["borealis/lab/renderer", default: .zero].y += 1800
        let grown = WorldGeometry(world: world, index: index, arrangement: arrangement)
        let before = geometry.territories["borealis"]!, after = grown.territories["borealis"]!
        #expect(after.frame.maxY - before.frame.maxY == 900)
        #expect(after.outGate.y0 == before.outGate.y0 && after.inGate.y0 == before.inGate.y0)
        #expect(after.outGate.y1 - before.outGate.y1 == 900 && after.inGate.y1 - before.inGate.y1 == 900)
    }

    @Test("the arrangement moves a group's apps with it, and survives coding")
    func moving() throws {
        var arrangement = Arrangement.standard(for: world)
        let before = geometry.apps["atlas/home/photos"]!
        arrangement.groupOrigins["atlas/home", default: .zero].x += 400
        let moved = WorldGeometry(world: world, index: index, arrangement: arrangement)
        #expect(moved.apps["atlas/home/photos"]! == before.offsetBy(dx: 400, dy: 0))
        #expect(moved.apps["atlas/home/notes"]! == geometry.apps["atlas/home/notes"]!.offsetBy(dx: 400, dy: 0))

        let decoded = try JSONDecoder().decode(Arrangement.self, from: JSONEncoder().encode(arrangement))
        #expect(decoded == arrangement)
    }

    func disjoint(_ rects: [CGRect]) -> Bool {
        for (i, a) in rects.enumerated() {
            for b in rects[(i + 1)...] where a.intersects(b) { return false }
        }
        return true
    }

    @Test("a saved arrangement keeps its places, puts what is new in free space, and keeps what is gone")
    func completing() {
        let standard = Arrangement.standard(for: world)
        var saved = standard
        // Since the save: a new group, a new app in an old group, and a group
        // the world no longer has.
        saved.groupOrigins["atlas/dev"] = nil
        saved.appOffsets["atlas/dev/forge"] = nil
        saved.appOffsets["atlas/home/photos"] = nil
        saved.groupOrigins["gone/group"] = CGPoint(x: 1, y: 1)

        let completed = saved.completed(for: world, from: standard)
        #expect(completed.groupOrigins["atlas/home"] == standard.groupOrigins["atlas/home"])
        #expect(completed.groupOrigins["gone/group"] == CGPoint(x: 1, y: 1))
        #expect(index.apps.keys.allSatisfy { completed.appOffsets[$0] != nil })

        let placed = WorldGeometry(world: world, index: index, arrangement: completed)
        #expect(disjoint(Array(placed.apps.values)))
        #expect(disjoint(placed.groups.values.map(\.frame)))
        #expect(disjoint(placed.territories.values.map(\.frame)))
        #expect(placed.apps["atlas/home/photos"]!.minX > placed.apps["atlas/home/notes"]!.maxX)
        #expect(!completed.hasConflicts(for: world))
    }

    @Test("the standard arrangement has no conflicts")
    func standardIsClean() {
        #expect(!Arrangement.standard(for: world).hasConflicts(for: world))
    }

    @Test("an instance that would share rows with another moves down, whole")
    func separating() {
        var arrangement = Arrangement.standard(for: world)
        for group in world.instances[1].groups {
            arrangement.groupOrigins[group.id]?.y -= 3000
        }
        #expect(arrangement.hasConflicts(for: world))
        let separated = arrangement.separated(for: world)
        #expect(!separated.hasConflicts(for: world))
        let before = arrangement.groupOrigins["borealis/lab"]!, after = separated.groupOrigins["borealis/lab"]!
        let system = arrangement.groupOrigins["borealis/farcast-system"]!, systemAfter = separated.groupOrigins["borealis/farcast-system"]!
        #expect(after.x == before.x && after.y > before.y)
        #expect(after.y - before.y == systemAfter.y - system.y)
        #expect(separated.groupOrigins["atlas/home"] == arrangement.groupOrigins["atlas/home"])
    }

    @Test("snapping lands on the grid")
    func snapping() {
        #expect(CGPoint(x: 29, y: -31).snapped == CGPoint(x: 20, y: -40))
    }
}

@Suite("How connections are drawn")
struct RouteTests {
    let world: World
    let geometry: WorldGeometry
    let routes: [String: Route]

    init() throws {
        world = try Fixtures.world()
        let index = WorldIndex(world)
        geometry = WorldGeometry(world: world, index: index, arrangement: .standard(for: world))
        routes = Router.routes(world: world, index: index, geometry: geometry)
    }

    @Test("every connection has a route")
    func complete() {
        #expect(Set(routes.keys) == Set(world.connections.map(\.id)))
    }

    @Test("egress runs level from its app, crosses the OUT wall once inside its band, and arrives at its host")
    func egress() throws {
        let route = routes["e2"]!  // photos → maps
        let plan = try #require(geometry.plans["e2"])
        let photos = geometry.apps["atlas/home/photos"]!, maps = geometry.hosts["maps"]!
        let gate = geometry.territories["atlas"]!.outGate
        // Nothing stands between photos and its wall: one level line.
        #expect(plan.bends.isEmpty)
        #expect(route.segments[0].start == plan.start)
        #expect(plan.start.x == photos.maxX && photos.minY < plan.start.y && plan.start.y < photos.maxY)
        #expect(plan.crossing.x == gate.x && gate.y0 <= plan.crossing.y && plan.crossing.y <= gate.y1)
        let into = try #require(route.segments.firstIndex { $0.end == plan.crossing })
        #expect(route.segments[into].start.y == plan.crossing.y)
        #expect(route.segments[into + 1].start == plan.crossing)
        #expect(route.segments.last!.end == plan.outside)
        #expect(plan.outside.x == maps.minX && maps.minY < plan.outside.y && plan.outside.y < maps.maxY)
        #expect(Rules.wallCrossings(route, geometry.territories["atlas"]!.frame).right == [plan.crossing.y])
        #expect(route.end == .arrow)
    }

    @Test("a refused line ends on its wall, inside its band")
    func denied() throws {
        let route = routes["e5"]!  // forge → tracker, refused
        let plan = try #require(geometry.plans["e5"])
        let gate = geometry.territories["atlas"]!.outGate
        #expect(route.segments.last!.end == plan.crossing)
        #expect(plan.crossing.x == gate.x && gate.y0 <= plan.crossing.y && plan.crossing.y <= gate.y1)
        for segment in route.segments {
            for step in 0...40 { #expect(segment.point(at: CGFloat(step) / 40).x <= gate.x + 1e-9) }
        }
        #expect(route.end == .wall)
    }

    @Test("the tunnel climbs in the corridor, then runs level in through the IN gate to FatLine")
    func tunnel() throws {
        let route = routes["e10"]!
        let plan = try #require(geometry.plans["e10"])
        let gate = geometry.territories["atlas"]!.inGate
        let mac = geometry.devices["mac"]!, fatline = geometry.apps["atlas/farcast-system/fatline"]!
        #expect(route.segments[0].start == plan.outside)
        #expect(plan.outside.x == mac.maxX && mac.minY < plan.outside.y && plan.outside.y < mac.maxY)
        #expect(route.segments[0].end == CGPoint(x: geometry.corridorX, y: plan.crossing.y))
        #expect(route.segments[1].start.y == route.segments[1].end.y)
        #expect(route.segments[1].end == plan.crossing)
        #expect(plan.crossing.x == gate.x && gate.y0 <= plan.crossing.y && plan.crossing.y <= gate.y1)
        #expect(route.segments.last!.end == plan.start)
        #expect(plan.start.x == fatline.minX && fatline.minY < plan.start.y && plan.start.y < fatline.maxY)
        let left = geometry.territories.values.map(\.frame.minX).min()!
        #expect(geometry.corridorX == left - Metrics.levelRun)
        #expect(mac.maxX < geometry.corridorX && geometry.corridorX < left)
    }

    @Test("no device line crosses an instance it is not going into")
    func deviceLinesStayOut() {
        for connection in world.connections where connection.kind == .tunnel || connection.kind == .keeper {
            let target = WorldIndex(world).instanceID(of: connection)!
            let route = routes[connection.id]!
            for segment in route.segments.dropLast() {
                for step in 0...40 {
                    let point = segment.point(at: CGFloat(step) / 40)
                    for (id, territory) in geometry.territories where id != target {
                        #expect(!territory.frame.insetBy(dx: 1, dy: 1).contains(point))
                    }
                }
            }
        }
    }

    @Test("lines leaving one panel leave it on its edge, a line spread apart")
    func spread() {
        let photos = geometry.apps["atlas/home/photos"]!
        let maps = routes["e2"]!.segments[0].start, cdn = routes["e3"]!.segments[0].start
        #expect(maps.x == photos.maxX && cdn.x == photos.maxX)
        #expect(abs(maps.y - cdn.y) >= Metrics.lineSpread)
    }

    @Test("a segment's ends are its first and last points")
    func bezier() {
        let segment = routes["e6"]!.segments[0]
        #expect(segment.point(at: 0) == segment.start)
        #expect(segment.point(at: 1) == segment.end)
    }

    @Test("the filter keeps boundary and inside apart, and storage to the focused app")
    func filter() {
        let byID = Dictionary(uniqueKeysWithValues: world.connections.map { ($0.id, $0) })
        let egress = byID["e1"]!, link = byID["e6"]!, storage = byID["e12"]!
        #expect(ConnectionFilter.boundary.shows(egress, focus: nil))
        #expect(!ConnectionFilter.boundary.shows(link, focus: nil))
        #expect(ConnectionFilter.inside.shows(link, focus: nil))
        #expect(!ConnectionFilter.all.shows(storage, focus: nil))
        #expect(!ConnectionFilter.all.shows(storage, focus: "atlas/home/photos"))
        #expect(ConnectionFilter.all.shows(storage, focus: "atlas/home/notes"))
        #expect(!ConnectionFilter.boundary.shows(storage, focus: "atlas/home/notes"))
        #expect(!ConnectionFilter.off.shows(egress, focus: nil))
        #expect(Emphasis(egress, focus: "atlas/home/notes") == .lifted)
        #expect(Emphasis(egress, focus: "atlas/home/photos") == .dimmed)
        #expect(Emphasis(egress, focus: nil) == .normal)
    }

    @Test("a refused tunnel ends on the IN wall, inside its band")
    func refusedTunnel() throws {
        var world = self.world
        let i = try #require(world.connections.firstIndex { $0.id == "e10" })
        world.connections[i].evidence = .denied
        let index = WorldIndex(world)
        let geometry = WorldGeometry(world: world, index: index, arrangement: .standard(for: world))
        let route = try #require(Router.routes(world: world, index: index, geometry: geometry)["e10"])
        let plan = try #require(geometry.plans["e10"])
        let gate = geometry.territories["atlas"]!.inGate
        #expect(route.segments.count == 2)
        #expect(route.segments.last!.end == plan.crossing)
        #expect(plan.crossing.x == gate.x && gate.y0 <= plan.crossing.y && plan.crossing.y <= gate.y1)
        #expect(route.end == .wall)
    }

    @Test("labels of lines reaching one host stand apart")
    func stackedLabels() throws {
        var world = self.world
        world.connections.append(Connection(
            id: "x", from: .app("atlas/home/notes"), to: .host("maps"), kind: .egress, evidence: .observed, label: "3 ok"
        ))
        let index = WorldIndex(world)
        let geometry = WorldGeometry(world: world, index: index, arrangement: .standard(for: world))
        let routes = Router.routes(world: world, index: index, geometry: geometry)
        // One point, two places in the stack; the drawing spreads them in
        // screen points.
        #expect(routes["e2"]!.labelPoint == routes["x"]!.labelPoint)
        #expect(Set([routes["e2"]!.labelStack.index, routes["x"]!.labelStack.index]) == [0, 1])
        #expect(routes["e2"]!.labelStack.count == 2)
        #expect(routes["e1"]!.labelStack.count == 1)
    }

    @Test("however many lines leave a panel, they leave it on its edge, apart, and keep their order to the wall")
    func spreadStaysOnThePanel() throws {
        var world = self.world
        for n in 0..<24 {
            world.connections.append(Connection(
                id: "s\(n)", from: .app("atlas/home/notes"), to: .host("sync"), kind: .egress, evidence: .observed, label: ""
            ))
        }
        let index = WorldIndex(world)
        let geometry = WorldGeometry(world: world, index: index, arrangement: .standard(for: world))
        let panel = geometry.apps["atlas/home/notes"]!
        let routes = Router.routes(world: world, index: index, geometry: geometry)
        let leaving = world.connections.filter { $0.from == .app("atlas/home/notes") && $0.kind == .egress }
        #expect(leaving.count == 25)
        var plans: [WorldGeometry.LinePlan] = []
        for connection in leaving {
            let plan = try #require(geometry.plans[connection.id])
            let start = routes[connection.id]!.segments[0].start
            #expect(start == plan.start)
            let onSide = start.x == panel.maxX && panel.minY < start.y && start.y < panel.maxY
            let onTopOrBottom = (start.y == panel.minY || start.y == panel.maxY) && panel.minX < start.x && start.x < panel.maxX
            #expect(onSide || onTopOrBottom)
            plans.append(plan)
        }
        // Apart, in the order they cross: none crosses another on its way.
        let byExit = plans.sorted { $0.start.y < $1.start.y }
        for (a, b) in zip(byExit, byExit.dropFirst()) {
            #expect(b.start.y > a.start.y)
            #expect(b.crossing.y > a.crossing.y)
        }
        // More than their street holds a line spread apart: they run closer
        // in it, as a bundle, and not out over the panels.
        #expect(!Rules.fits(plans.sorted { $0.crossing.y < $1.crossing.y }.map(\.street), Metrics.lineSpread))
        #expect(Rules.overPanels(world, index, geometry, routes).isEmpty)
    }

    @Test("side by side is a conflict: instances are rows, lines run sideways between them")
    func sideBySide() {
        let index = WorldIndex(world)
        var arrangement = Arrangement.standard(for: world)
        let atlas = WorldGeometry(world: world, index: index, arrangement: arrangement).territories["atlas"]!.frame
        let borealis = WorldGeometry(world: world, index: index, arrangement: arrangement).territories["borealis"]!.frame
        for group in world.instances[1].groups {
            arrangement.groupOrigins[group.id]?.x += atlas.maxX + 3000 - borealis.minX
            arrangement.groupOrigins[group.id]?.y += atlas.minY - borealis.minY
        }
        let moved = WorldGeometry(world: world, index: index, arrangement: arrangement)
        #expect(!moved.territories["atlas"]!.frame.intersects(moved.territories["borealis"]!.frame))
        #expect(arrangement.hasConflicts(for: world))
    }

    @Test("a group that grew onto a sibling moves below its instance's groups; the others stay")
    func grownGroup() {
        let standard = Arrangement.standard(for: world)
        var saved = standard
        // dev sits below home in column 1. Give home's row a third app, as if
        // photos had been added after home's other apps were placed at the
        // far right: it lands where dev would collide.
        saved.appOffsets["atlas/home/photos"] = nil
        saved.appOffsets["atlas/home/notes"] = CGPoint(x: 0, y: 900)
        let completed = saved.completed(for: world, from: standard)
        #expect(!completed.hasConflicts(for: world))
        #expect(completed.groupOrigins["atlas/dev"] == standard.groupOrigins["atlas/dev"])
        #expect(completed.groupOrigins["atlas/farcast-system"] == standard.groupOrigins["atlas/farcast-system"])
    }

    @Test("a new instance takes no one's place: it goes below the instances already placed")
    func newInstanceGoesLast() {
        var world = self.world
        world.instances.insert(Instance(
            id: "andromeda",
            spending: Spending(expectedCents: 0, limitCents: 1000),
            groups: [AppGroup(
                id: "andromeda/farcast-system", namespace: "farcast-system", source: "FarCast", isSystem: true,
                apps: [Application(id: "andromeda/farcast-system/fatline", name: "FatLine", role: "network boundary", state: .running, system: .boundary)]
            )]
        ), at: 0)
        let saved = Arrangement.standard(for: self.world)
        let completed = saved.completed(for: world, from: Arrangement.standard(for: world))
        #expect(completed.groupOrigins["atlas/home"] == saved.groupOrigins["atlas/home"])
        #expect(completed.groupOrigins["borealis/lab"] == saved.groupOrigins["borealis/lab"])
        let placed = WorldGeometry(world: world, index: WorldIndex(world), arrangement: completed)
        #expect(placed.territories["andromeda"]!.frame.minY > placed.territories["borealis"]!.frame.maxY)
        #expect(!completed.hasConflicts(for: world))
    }

    @Test("the standard arrangement keeps a tall stack of hosts out of the next instance's rows")
    func standardSeparatesHosts() {
        var world = self.world
        for n in 0..<8 {
            world.hosts.append(Host(id: "x\(n)", name: "x\(n).example.test", instanceID: "atlas", note: "illustrative"))
            world.connections.append(Connection(
                id: "xe\(n)", from: .app("atlas/shop/worker"), to: .host("x\(n)"), kind: .egress, evidence: .planned, label: ""
            ))
        }
        #expect(!Arrangement.standard(for: world).hasConflicts(for: world))
    }

    @Test("an app that comes back onto a sibling moves to the right of its group")
    func returningApp() {
        let standard = Arrangement.standard(for: world)
        var saved = standard
        saved.appOffsets["atlas/home/photos"] = saved.appOffsets["atlas/home/notes"]
        let completed = saved.completed(for: world, from: standard)
        #expect(!completed.hasConflicts(for: world))
        #expect(completed.appOffsets["atlas/home/notes"] == standard.appOffsets["atlas/home/notes"])
        #expect(completed.appOffsets["atlas/home/photos"]!.x > completed.appOffsets["atlas/home/notes"]!.x)
    }
}

/// The rules every line that crosses a wall keeps, held on the arrangements
/// the wide gates were designed on (the standard one and three an operator's
/// drags make of it) and on others dragged from those four.
@Suite("Lines that cross a wall")
struct WallLineTests {
    @Test("the arrangements are drops the map accepts")
    func accepted() {
        let layouts = Layout.all
        #expect(layouts.count > 100, "\(layouts.count) arrangements")
        for name in (Layout.scenarios + Layout.rarer).map(\.name) { #expect(layouts.contains { $0.name == name }) }
        for layout in layouts { #expect(!layout.arrangement.hasConflicts(for: layout.world), "\(layout.name)") }
    }

    @Test("every line that crosses a wall crosses its own wall once, level, inside its band, and no other wall")
    func wall() {
        for layout in Layout.all {
            let problems = Rules.wall(layout.world, layout.index, layout.geometry, layout.routes)
            #expect(problems.isEmpty, "\(layout.name): \(problems)")
        }
    }

    @Test("a refused line ends on its wall, inside its band, and goes no further")
    func refused() throws {
        var world = try Fixtures.world()
        for i in world.connections.indices where world.connections[i].crossesWall {
            world.connections[i].evidence = .denied
        }
        let index = WorldIndex(world)
        for scenario in Layout.scenarios {
            let arrangement = scenario.arrangement(world)
            let geometry = WorldGeometry(world: world, index: index, arrangement: arrangement)
            let routes = Router.routes(world: world, index: index, geometry: geometry)
            for connection in world.connections where connection.crossesWall {
                let route = try #require(routes[connection.id])
                let plan = try #require(geometry.plans[connection.id])
                let territory = try #require(index.instanceID(of: connection).flatMap { geometry.territories[$0] })
                let gate = plan.isEgress ? territory.outGate : territory.inGate
                #expect(route.end == .wall)
                #expect(route.segments.last!.end == plan.crossing, "\(scenario.name) \(connection.id)")
                #expect(plan.crossing.x == gate.x && gate.y0 <= plan.crossing.y && plan.crossing.y <= gate.y1)
            }
            #expect(Rules.wall(world, index, geometry, routes).isEmpty, "\(scenario.name)")
        }
    }

    @Test("in these arrangements no line that crosses a wall runs over a panel that is not one of its ends")
    func overPanels() {
        for layout in Layout.all {
            let over = Rules.overPanels(layout.world, layout.index, layout.geometry, layout.routes)
            #expect(over.isEmpty, "\(layout.name): \(over)")
        }
    }

    @Test("an app flush against the panel in its line's way is left, or reached, through its top or bottom edge")
    func sideExits() throws {
        let layouts = Layout.all
        for (name, id, app) in [
            ("notes flush against photos", "e1", "atlas/home/notes"),
            ("DataSphere flush against FatLine", "e11", "atlas/farcast-system/datasphere"),
            ("wiki flush against renderer", "b1", "borealis/lab/wiki"),
            ("photos flush against notes: two lines leave one edge", "e2", "atlas/home/photos"),
            ("photos flush against notes: two lines leave one edge", "e3", "atlas/home/photos"),
        ] {
            let layout = try #require(layouts.first { $0.name == name })
            let plan = try #require(layout.geometry.plans[id]), route = try #require(layout.routes[id])
            let panel = try #require(layout.geometry.apps[app])
            let bend = try #require(plan.bends.first)
            #expect(bend.side == .bottom, "\(name)")
            #expect(plan.start == CGPoint(x: bend.startX, y: panel.maxY))
            #expect(panel.minX < plan.start.x && plan.start.x < panel.maxX)
            // Egress leaves the edge straight down; a device's line arrives
            // straight up into it, so its arrowhead points at the panel.
            let end = plan.isEgress ? route.segments.first! : route.segments.last!
            let (at, toward) = plan.isEgress ? (end.start, end.control1) : (end.end, end.control2)
            #expect(at == plan.start && toward.x == at.x && toward.y > at.y, "\(name)")
        }
        // Two lines leave one edge a line spread apart, the first
        // `Metrics.sideExit` in from the corner, the one that turns farther
        // down farther in, so neither crosses the other.
        let layout = try #require(layouts.first { $0.name == "photos flush against notes: two lines leave one edge" })
        let photos = try #require(layout.geometry.apps["atlas/home/photos"])
        let maps = try #require(layout.geometry.plans["e2"]), cdn = try #require(layout.geometry.plans["e3"])
        #expect(maps.start.x == photos.maxX - Metrics.sideExit && cdn.start.x == maps.start.x - Metrics.lineSpread)
        #expect(cdn.crossing.y > maps.crossing.y)
    }

    @Test("where no street round what stands in its way can be reached, a line runs over the panel, as a last resort")
    func overPanelLastResort() throws {
        // dev dragged up beside home shuts the streets round photos for
        // notes's line, and dev's name and forge, moved with it, stand under
        // notes, where a quarter turn out of its bottom edge would go.
        let world = try Fixtures.world()
        var arrangement = Arrangement.standard(for: world)
        Layout.Drag(isGroup: true, id: "atlas/dev", dx: 240, dy: -180).applied(to: &arrangement)
        #expect(!arrangement.hasConflicts(for: world))
        let layout = Layout("dev beside home", world, arrangement)
        #expect(layout.geometry.plans["e1"]?.bends == [])
        #expect(Set(Rules.overPanels(world, layout.index, layout.geometry, layout.routes).keys) == ["e1"])
        #expect(Rules.wall(world, layout.index, layout.geometry, layout.routes).isEmpty)
    }

    @Test("lines through one band cross it a line spread apart, closer only where more share a street than it holds")
    func spacing() {
        var squeezed = Set<String>()
        for layout in Layout.all {
            for (id, territory) in layout.geometry.territories {
                for isEgress in [true, false] {
                    let gate = isEgress ? territory.outGate : territory.inGate
                    let plans = layout.world.connections.compactMap { connection in
                        layout.geometry.plans[connection.id].flatMap {
                            $0.isEgress == isEgress && layout.index.instanceID(of: connection) == id ? $0 : nil
                        }
                    }.sorted { $0.crossing.y < $1.crossing.y }
                    for plan in plans {
                        #expect(gate.y0 <= plan.crossing.y && plan.crossing.y <= gate.y1, "\(layout.name)")
                    }
                    let gaps = zip(plans, plans.dropFirst()).map { $1.crossing.y - $0.crossing.y }
                    #expect(gaps.allSatisfy { $0 > 0 }, "\(layout.name): \(id) \(gaps)")
                    if gaps.contains(where: { $0 < Metrics.lineSpread - 1e-6 }) {
                        squeezed.insert(layout.name)
                        #expect(!Rules.fits(plans.map(\.street), Metrics.lineSpread), "\(layout.name): \(id) \(gaps)")
                    }
                }
            }
        }
        #expect(squeezed.contains("shuffled, dev 180 lower: the foot strip squeezes"))
    }

    @Test("in the designed arrangements, lines through one band cross it at least a line spread apart")
    func spacingDesigned() {
        for layout in Layout.all where Layout.scenarios.contains(where: { $0.name == layout.name }) {
            for (id, plans) in Rules.bands(layout) {
                let ys = plans.map(\.crossing.y).sorted()
                for (a, b) in zip(ys, ys.dropFirst()) { #expect(b - a >= Metrics.lineSpread - 1e-6, "\(layout.name): \(id)") }
            }
        }
    }

    @Test("hosts and devices stand level with the mean of their lines' crossings, as near as their neighbours let them")
    func level() {
        for layout in Layout.all + Layout.crowded {
            let geometry = layout.geometry
            let lines = layout.world.connections.compactMap { c in geometry.plans[c.id].map { (c, $0) } }
            for (id, territory) in geometry.territories {
                let hosts = layout.world.hosts.filter { $0.instanceID == id }.compactMap { host -> (CGRect, CGFloat)? in
                    let ys = lines.filter { $0.0.to == .host(host.id) }.map(\.1.crossing.y)
                    guard let rect = geometry.hosts[host.id], !ys.isEmpty else { return nil }
                    return (rect, ys.reduce(0, +) / CGFloat(ys.count))
                }
                let problems = Rules.level(hosts, pitch: Metrics.host.height + Metrics.hostGap, top: territory.frame.minY)
                #expect(problems.isEmpty, "\(layout.name): hosts of \(id) \(problems)")
            }
            let top = geometry.territories.values.map(\.frame.minY).min()!
            let devices = layout.world.devices.compactMap { device -> (CGRect, CGFloat)? in
                let ys = lines.filter { $0.0.from == .device(device.id) }.map(\.1.crossing.y)
                guard let rect = geometry.devices[device.id], !ys.isEmpty else { return nil }
                return (rect, ys.reduce(0, +) / CGFloat(ys.count))
            }
            let problems = Rules.level(devices, pitch: Metrics.device.height + Metrics.deviceGap, top: top)
            #expect(problems.isEmpty, "\(layout.name): devices \(problems)")
        }
    }

    @Test("lines to one host arrive on it, and a device's lines leave it, apart, in the order they cross their walls")
    func ends() {
        var spread = 0
        for layout in Layout.all + Layout.crowded {
            var byEnd: [String: [(id: String, plan: WorldGeometry.LinePlan)]] = [:]
            for connection in layout.world.connections {
                guard let plan = layout.geometry.plans[connection.id] else { continue }
                let far: CGRect?, key: String
                switch (connection.from, connection.to) {
                case (_, .host(let id)): (far, key) = (layout.geometry.hosts[id], "host \(id)")
                case (.device(let id), _): (far, key) = (layout.geometry.devices[id], "device \(id)")
                default: (far, key) = (nil, "")
                }
                guard let far else { Issue.record("\(connection.id) has no far end"); continue }
                #expect(plan.outside.x == (plan.isEgress ? far.minX : far.maxX))
                #expect(far.minY < plan.outside.y && plan.outside.y < far.maxY, "\(layout.name): \(connection.id)")
                byEnd[key, default: []].append((connection.id, plan))
            }
            // Taken in the order their lines cross, top to bottom, they
            // stand one step apart, so none crosses another on its way: a
            // line spread, or closer where at a line spread they would
            // spread over more than 110 units of a host's middle (160 of a
            // device's).
            for (key, lines) in byEnd where lines.count > 1 {
                let sorted = lines.sorted { $0.plan.crossing.y != $1.plan.crossing.y ? $0.plan.crossing.y < $1.plan.crossing.y : $0.id < $1.id }
                let reach = key.hasPrefix("host") ? Metrics.host.height - 40 : Metrics.device.height - 60
                let step = min(Metrics.lineSpread, reach / CGFloat(sorted.count - 1))
                for (a, b) in zip(sorted, sorted.dropFirst()) {
                    #expect(abs(b.plan.outside.y - a.plan.outside.y - step) < 1e-9, "\(layout.name): \(key), \(a.id) and \(b.id)")
                }
                spread += 1
            }
        }
        // This Mac's two lines in every layout, and the hosts' in the
        // crowded ones.
        #expect(spread > Layout.all.count)
    }

    @Test("lines that cross a wall do not cross each other, but for This Mac's tunnel and a keeper's line in the corridor, and two egress lines in one dragged arrangement")
    func crossings() {
        // The one crossing the fixture forces: This Mac reaches both
        // instances from the one column of devices, so its tunnel into an
        // instance can cross the keeper's line into it. In the designed
        // arrangements it is the only one. In one dragged arrangement
        // (random 162) photos's line bends down across notes's, where
        // notes's runs under photos on its way to its last street: a band
        // orders its lines by how they join their last streets only.
        let rarer = Layout.rarer.map(\.name) + Layout.crowded.map(\.name)
        var withPair: [String: [String]] = [:]
        for layout in Layout.all + Layout.crowded {
            let pairs = Rules.crossingPairs(layout)
            for pair in pairs { withPair[pair, default: []].append(layout.name) }
            if Layout.scenarios.contains(where: { $0.name == layout.name }) {
                #expect(pairs == ["e10 × e11"], "\(layout.name): \(pairs)")
            } else if rarer.contains(layout.name) {
                #expect(Set(pairs).isSubset(of: ["e10 × e11"]), "\(layout.name): \(pairs)")
            }
            // Where it is not this crossing, it is the same in the other
            // instance, but in one dragged arrangement, where two egress
            // lines cross.
            let allowed: Set<String> = layout.name.hasPrefix("random 162:") ? ["e10 × e11", "e1 × e2"] : ["e10 × e11", "b4 × b5"]
            #expect(Set(pairs).isSubset(of: allowed), "\(layout.name): \(pairs)")
        }
        // In borealis, only where its FatLine is dragged down below its
        // DataSphere.
        let borealis = withPair["b4 × b5", default: []].map { $0.hasPrefix("random 121:") ? "random 121:" : $0 }
        #expect(Set(borealis) == ["standard, borealis/farcast-system/fatline dragged 0.0, 720.0", "random 121:"], "\(borealis)")
    }

    @Test("the strip along a wall's foot is a last resort: in the designed arrangements, only the lines it was designed for cross there")
    func footStrip() {
        let expected: [String: Set<String>] = [
            "standard": ["b5"],
            "stacked: photos under notes, forge beside them": ["e8", "b5"],
            "shuffled: shop on top, home at the bottom": ["e1", "b5"],
            "wide: renderer below wiki": ["b5"],
            "shuffled, dev 180 lower: the foot strip squeezes": ["e1", "e2", "b5"],
        ]
        for layout in Layout.all where Layout.scenarios.contains(where: { $0.name == layout.name }) || Layout.rarer.contains(where: { $0.name == layout.name }) {
            #expect(Rules.footStrip(layout) == expected[layout.name, default: ["b5"]], "\(layout.name): \(Rules.footStrip(layout))")
        }
    }

    @Test("a line that crosses a wall keeps a line clearance from every panel but its ends, and crosses half a line spread inside its band's ends")
    func clearances() {
        // Not in the crowded layouts: where more lines share a street than
        // it holds, they bundle closer, and nearer the panels beside it.
        for layout in Layout.all {
            let least = Rules.clearance(layout)
            #expect(least.distance >= Metrics.lineClearance - 1e-6, "\(layout.name): \(least)")
            for (id, territory) in layout.geometry.territories {
                for connection in layout.world.connections where layout.index.instanceID(of: connection) == id {
                    guard let plan = layout.geometry.plans[connection.id] else { continue }
                    let gate = plan.isEgress ? territory.outGate : territory.inGate
                    let pad = Metrics.lineSpread / 2
                    #expect(plan.crossing.y >= gate.y0 + pad - 1e-6 && plan.crossing.y <= gate.y1 - pad + 1e-6, "\(layout.name): \(connection.id)")
                }
            }
        }
    }

    @Test("a line crosses its wall a border clearance from the groups its last run passes, but in the arrangements that do not leave room for it")
    func borders() {
        // Where the band's lines cannot all keep that far from the borders
        // a line spread apart, or a line runs level from its app that near
        // a border. None of these is a designed arrangement but the one
        // whose foot strip squeezes.
        let near: [String: Set<String>] = [
            "shuffled, dev 180 lower: the foot strip squeezes": ["e2", "e3"],
            "shuffled, photos 360 higher: two bends become one": ["e1", "e3"],
            "random 5:": ["e1"],
            "random 83:": ["e3"],
            "random 162:": ["e1"],
            "random 269:": ["e2", "e3"],
        ]
        for layout in Layout.all {
            let expected = near.first { layout.name == $0.key || ($0.key.hasSuffix(":") && layout.name.hasPrefix($0.key)) }?.value ?? []
            #expect(Rules.nearBorders(layout) == expected, "\(layout.name): \(Rules.nearBorders(layout))")
        }
    }

    @Test("two bends the same way in a row become one where nothing stands in the way")
    func merged() throws {
        let layout = try #require(Layout.all.first { $0.name == "shuffled, photos 360 higher: two bends become one" })
        let plan = try #require(layout.geometry.plans["e1"])
        // notes's line steps down once, as it leaves notes, to the height it
        // crosses at, where it would step twice.
        #expect(plan.bends.count == 1, "\(plan.bends)")
        let bend = try #require(plan.bends.first)
        #expect(bend.startX == plan.start.x && bend.to == plan.crossing.y && bend.to > bend.from)
    }

    @Test("a bend narrower than a third of its climb costs more: the line takes a wider one")
    func steep() throws {
        let layout = try #require(Layout.all.first { $0.name == "stacked, api 120 left and 440 higher: a steep bend costs more" })
        let plan = try #require(layout.geometry.plans["e11"])
        // The keeper's line into DataSphere bends up as it leaves it, at
        // least a third as wide as it climbs, rather than down through a
        // bend four times narrower.
        let bend = try #require(plan.bends.first)
        #expect(plan.bends.count == 1 && bend.to < bend.from, "\(plan.bends)")
        #expect(abs(bend.endX - bend.startX) >= abs(bend.to - bend.from) / Metrics.bendSlope, "\(bend)")
    }

    @Test("the same plans, hosts, devices and routes whatever order the connections come in")
    func order() throws {
        let world = try Fixtures.world()
        var reversed = world, rotated = world
        reversed.connections.reverse()
        rotated.connections = Array(world.connections[9...] + world.connections[..<9])
        for scenario in Layout.scenarios {
            let arrangement = scenario.arrangement(world)
            let index = WorldIndex(world)
            let geometry = WorldGeometry(world: world, index: index, arrangement: arrangement)
            let routes = Router.routes(world: world, index: index, geometry: geometry)
            for other in [reversed, rotated] {
                let otherIndex = WorldIndex(other)
                let otherGeometry = WorldGeometry(world: other, index: otherIndex, arrangement: arrangement)
                #expect(otherGeometry == geometry, "\(scenario.name)")
                #expect(Router.routes(world: other, index: otherIndex, geometry: otherGeometry) == routes, "\(scenario.name)")
            }
        }
    }
}

/// One arrangement of the fixture, laid out and routed.
struct Layout: Sendable {
    let name: String
    let world: World
    let index: WorldIndex
    let arrangement: Arrangement
    let geometry: WorldGeometry
    let routes: [String: Route]

    init(_ name: String, _ world: World, _ arrangement: Arrangement) {
        self.name = name
        self.world = world
        self.arrangement = arrangement
        index = WorldIndex(world)
        geometry = WorldGeometry(world: world, index: index, arrangement: arrangement)
        routes = Router.routes(world: world, index: index, geometry: geometry)
    }

    /// A drag of a group (`isGroup`) or an app by (dx, dy), landing on the
    /// map's grid, as a drop does.
    struct Drag: Sendable {
        let isGroup: Bool
        let id: String
        let dx: CGFloat
        let dy: CGFloat

        func applied(to arrangement: inout Arrangement) {
            if isGroup {
                guard let o = arrangement.groupOrigins[id] else { return }
                arrangement.groupOrigins[id] = CGPoint(x: o.x + dx, y: o.y + dy).snapped
            } else {
                guard let o = arrangement.appOffsets[id] else { return }
                arrangement.appOffsets[id] = CGPoint(x: o.x + dx, y: o.y + dy).snapped
            }
        }
    }

    struct Scenario: Sendable {
        let name: String
        let drags: [Drag]

        func arrangement(_ world: World) -> Arrangement {
            var arrangement = Arrangement.standard(for: world)
            for drag in drags { drag.applied(to: &arrangement) }
            return arrangement
        }
    }

    /// The standard arrangement and three an operator's drags make of the
    /// fixture, the ones the wide gates were designed on.
    static let scenarios = [
        Scenario(name: "standard", drags: []),
        Scenario(name: "stacked: photos under notes, forge beside them", drags: [
            Drag(isGroup: false, id: "atlas/home/photos", dx: -1280, dy: 900),
            Drag(isGroup: true, id: "atlas/dev", dx: 1280, dy: 520),
        ]),
        Scenario(name: "shuffled: shop on top, home at the bottom", drags: [
            Drag(isGroup: true, id: "atlas/shop", dx: 2800, dy: -2280),
            Drag(isGroup: true, id: "atlas/home", dx: -2800, dy: 2280),
            Drag(isGroup: true, id: "atlas/dev", dx: 0, dy: 1000),
        ]),
        Scenario(name: "wide: renderer below wiki", drags: [
            Drag(isGroup: false, id: "borealis/lab/renderer", dx: -1280, dy: 900),
        ]),
    ]

    /// Arrangements that take the planner's rarer ways: apps dragged flush
    /// against the panel in their way, whose lines leave or arrive through
    /// their top or bottom edge, one app's two lines among them; a band
    /// whose foot strip holds more lines than it fits a line spread apart;
    /// two bends the same way that become one; a bend kept from being
    /// steep; and a line whose level run would graze a panel's edge but for
    /// its clearance.
    static let rarer = [
        Scenario(name: "notes flush against photos", drags: [
            Drag(isGroup: false, id: "atlas/home/photos", dx: -140, dy: 0),
        ]),
        Scenario(name: "DataSphere flush against FatLine", drags: [
            Drag(isGroup: false, id: "atlas/farcast-system/datasphere", dx: -140, dy: 0),
        ]),
        Scenario(name: "wiki flush against renderer", drags: [
            Drag(isGroup: false, id: "borealis/lab/renderer", dx: -140, dy: 0),
        ]),
        Scenario(name: "shuffled, dev 180 lower: the foot strip squeezes", drags: scenarios[2].drags + [
            Drag(isGroup: true, id: "atlas/dev", dx: 0, dy: 180),
        ]),
        Scenario(name: "photos flush against notes: two lines leave one edge", drags: [
            Drag(isGroup: false, id: "atlas/home/notes", dx: 2420, dy: 0),
        ]),
        Scenario(name: "shuffled, photos 360 higher: two bends become one", drags: scenarios[2].drags + [
            Drag(isGroup: false, id: "atlas/home/photos", dx: 0, dy: -360),
        ]),
        Scenario(name: "stacked, api 120 left and 440 higher: a steep bend costs more", drags: scenarios[1].drags + [
            Drag(isGroup: false, id: "atlas/shop/api", dx: -120, dy: -440),
        ]),
        Scenario(name: "dev 1300 right and 160 lower: worker's line keeps its clearance from forge", drags: [
            Drag(isGroup: true, id: "atlas/dev", dx: 1300, dy: 160),
        ]),
    ]

    /// The standard arrangement with more lines to one host than the
    /// fixture has, where every host has one: a second to maps, and 24 more
    /// to sync, more than notes's street holds a line spread apart.
    static let crowded: [Layout] = {
        guard let world = try? Fixtures.world() else { return [] }
        var two = world, many = world
        two.connections.append(Connection(
            id: "x", from: .app("atlas/home/notes"), to: .host("maps"), kind: .egress, evidence: .observed, label: "3 ok"
        ))
        for n in 0..<24 {
            many.connections.append(Connection(
                id: "s\(n)", from: .app("atlas/home/notes"), to: .host("sync"), kind: .egress, evidence: .observed, label: ""
            ))
        }
        return [
            Layout("standard, notes and photos to maps", two, .standard(for: two)),
            Layout("standard, 25 lines from notes to sync", many, .standard(for: many)),
        ]
    }()

    /// The four scenarios and the rarer ones; the standard one with every group and app dragged
    /// 240 and 720 points each way; and random drags of one to four groups
    /// or apps from the scenarios, from a fixed seed. Only drops the map
    /// accepts are kept.
    static let all: [Layout] = {
        guard let world = try? Fixtures.world() else { return [] }
        var layouts = (scenarios + rarer).map { Layout($0.name, world, $0.arrangement(world)) }
        let groups = world.instances.flatMap(\.groups)
        let movers = groups.map { (true, $0.id) } + groups.flatMap(\.apps).map { (false, $0.id) }
        // Panels or groups on each other, which `hasConflicts` refuses
        // first, told without a layout.
        func overlaps(_ arrangement: Arrangement) -> Bool {
            var panels: [CGRect] = []
            for instance in world.instances {
                var frames: [CGRect] = []
                for group in instance.groups {
                    guard let origin = arrangement.groupOrigins[group.id] else { continue }
                    let frame = arrangement.frame(of: group, origin: origin)
                    if frames.contains(where: { $0.intersects(frame) }) { return true }
                    frames.append(frame)
                    for app in group.apps {
                        let offset = arrangement.appOffsets[app.id] ?? .zero
                        let panel = CGRect(origin: CGPoint(x: origin.x + offset.x, y: origin.y + offset.y), size: Metrics.panel)
                        if panels.contains(where: { $0.intersects(panel) }) { return true }
                        panels.append(panel)
                    }
                }
            }
            return false
        }
        func keep(_ name: String, _ arrangement: Arrangement) {
            if !overlaps(arrangement), !arrangement.hasConflicts(for: world) {
                layouts.append(Layout(name, world, arrangement))
            }
        }
        for (isGroup, id) in movers {
            for d in [240, -240, 720, -720] as [CGFloat] {
                for (dx, dy) in [(d, 0), (0, d)] as [(CGFloat, CGFloat)] {
                    var arrangement = scenarios[0].arrangement(world)
                    Drag(isGroup: isGroup, id: id, dx: dx, dy: dy).applied(to: &arrangement)
                    keep("standard, \(id) dragged \(dx), \(dy)", arrangement)
                }
            }
        }
        var random = Random(seed: 2026_12_02)
        for n in 0..<300 {
            let scenario = scenarios[random.below(scenarios.count)]
            var arrangement = scenario.arrangement(world)
            var drags: [String] = []
            for _ in 0...random.below(4) {
                let (isGroup, id) = movers[random.below(movers.count)]
                let dx = CGFloat(random.below(151) - 75) * 20, dy = CGFloat(random.below(121) - 60) * 20
                Drag(isGroup: isGroup, id: id, dx: dx, dy: dy).applied(to: &arrangement)
                drags.append("\(id) \(dx), \(dy)")
            }
            keep("random \(n): \(scenario.name), \(drags.joined(separator: "; "))", arrangement)
        }
        return layouts
    }()

    /// A small fixed-seed generator, so the drags are the same on every run.
    struct Random {
        var state: UInt64

        init(seed: UInt64) { state = seed }

        mutating func below(_ n: Int) -> Int {
            state = state &* 6_364_136_223_846_793_005 &+ 1_442_695_040_888_963_407
            return Int((state >> 33) % UInt64(n))
        }
    }
}

/// The rules a layout's lines that cross a wall keep, as checks that name
/// what breaks them.
enum Rules {
    /// The route at `n` points a segment, its first point once.
    static func points(_ route: Route, _ n: Int = 48) -> [CGPoint] {
        var points: [CGPoint] = []
        for (k, segment) in route.segments.enumerated() {
            for i in (k == 0 ? 0 : 1)...n { points.append(segment.point(at: CGFloat(i) / CGFloat(n))) }
        }
        return points
    }

    /// The heights at which the route's points cross the frame's left and
    /// right walls, inside the frame's height. A crossing is counted where
    /// the line reaches or passes the wall, so one that ends or starts on it
    /// counts once; a refused line's last step, to the wall, does not count.
    static func wallCrossings(_ route: Route, _ frame: CGRect) -> (left: [CGFloat], right: [CGFloat]) {
        let points = points(route)
        var left: [CGFloat] = [], right: [CGFloat] = []
        for k in 1..<points.count where !(route.end == .wall && k == points.count - 1) {
            let a = points[k - 1], b = points[k]
            for x in [frame.minX, frame.maxX] where (a.x < x && b.x >= x) || (a.x >= x && b.x < x) {
                let y = a.y + (b.y - a.y) * (x - a.x) / (b.x - a.x)
                guard y > frame.minY && y < frame.maxY else { continue }
                if x == frame.minX { left.append(y) } else { right.append(y) }
            }
        }
        return (left, right)
    }

    /// What breaks the wall's rule: a line that crosses a wall crosses its
    /// own instance's wall once, at its gate's side, level, inside the band,
    /// or (refused) ends on it there; no line crosses any other wall, or any
    /// wall's top or bottom; and every line runs unbroken from its start to
    /// its end.
    static func wall(_ world: World, _ index: WorldIndex, _ geometry: WorldGeometry, _ routes: [String: Route]) -> [String] {
        var problems: [String] = []
        for connection in world.connections {
            guard let route = routes[connection.id] else { problems.append("\(connection.id) has no route"); continue }
            for (a, b) in zip(route.segments, route.segments.dropFirst()) where a.end != b.start {
                problems.append("\(connection.id) is broken between \(a.end) and \(b.start)")
            }
            let own = index.instanceID(of: connection)
            let points = points(route)
            for (id, territory) in geometry.territories {
                let frame = territory.frame
                for (a, b) in zip(points, points.dropFirst()) {
                    for y in [frame.minY, frame.maxY] where (a.y - y) * (b.y - y) < 0 {
                        let x = a.x + (b.x - a.x) * (y - a.y) / (b.y - a.y)
                        if x > frame.minX && x < frame.maxX { problems.append("\(connection.id) crosses \(id)'s top or bottom") }
                    }
                }
                let crossings = wallCrossings(route, frame)
                guard connection.crossesWall, own == id, let plan = geometry.plans[connection.id] else {
                    if !(crossings.left + crossings.right).isEmpty { problems.append("\(connection.id) crosses \(id)'s wall") }
                    continue
                }
                let gate = plan.isEgress ? territory.outGate : territory.inGate
                let wanted = plan.isEgress ? crossings.right : crossings.left
                let other = plan.isEgress ? crossings.left : crossings.right
                if !other.isEmpty { problems.append("\(connection.id) crosses its wall's other side") }
                if plan.crossing.x != gate.x || plan.crossing.y < gate.y0 || plan.crossing.y > gate.y1 {
                    problems.append("\(connection.id) crosses off its band, at \(plan.crossing)")
                }
                // Level where it crosses: the segment that reaches the wall.
                if !route.segments.contains(where: { $0.end == plan.crossing && $0.start.y == plan.crossing.y && $0.start != $0.end }) {
                    problems.append("\(connection.id) does not run level into its wall")
                }
                if route.end == .wall {
                    if route.segments.last?.end != plan.crossing { problems.append("\(connection.id) is refused off its band") }
                    if !wanted.isEmpty { problems.append("\(connection.id) is refused, but crosses") }
                } else if wanted != [plan.crossing.y] {
                    problems.append("\(connection.id) crosses its wall at \(wanted), not once at \(plan.crossing.y)")
                }
            }
        }
        return problems
    }

    /// Lines that cross a wall and run over a panel that is not one of
    /// their ends, with how far, where that is more than a point.
    static func overPanels(_ world: World, _ index: WorldIndex, _ geometry: WorldGeometry, _ routes: [String: Route]) -> [String: CGFloat] {
        var over: [String: CGFloat] = [:]
        for connection in world.connections where connection.crossesWall {
            guard let route = routes[connection.id] else { continue }
            let points = points(route)
            let mine = [connection.from.appID, connection.to.appID].compactMap { $0 }
            var length: CGFloat = 0
            for (app, rect) in geometry.apps where !mine.contains(app) {
                for (a, b) in zip(points, points.dropFirst()) {
                    let mid = CGPoint(x: (a.x + b.x) / 2, y: (a.y + b.y) / 2)
                    if mid.x > rect.minX && mid.x < rect.maxX && mid.y > rect.minY && mid.y < rect.maxY {
                        length += hypot(b.x - a.x, b.y - a.y)
                    }
                }
            }
            if length > 1 { over[connection.id] = length }
        }
        return over
    }

    /// The pairs of lines that cross a wall and cross each other, each
    /// named "a × b", a's id before b's.
    static func crossingPairs(_ layout: Layout) -> [String] {
        let ids = layout.world.connections.filter { $0.crossesWall && layout.routes[$0.id] != nil }.map(\.id).sorted()
        let sampled = ids.map { points(layout.routes[$0]!, 24) }
        var pairs: [String] = []
        for i in ids.indices {
            for j in ids.indices where j > i && !crossings(sampled[i], sampled[j]).isEmpty {
                pairs.append("\(ids[i]) × \(ids[j])")
            }
        }
        return pairs
    }

    /// Where polylines p and q cross, away from their ends: within 5 of
    /// either line's first or last point the two meet there rather than
    /// cross. Crossings within 2 of one another count once.
    static func crossings(_ p: [CGPoint], _ q: [CGPoint]) -> [CGPoint] {
        guard let p0 = p.first, let p1 = p.last, let q0 = q.first, let q1 = q.last else { return [] }
        func box(_ points: [CGPoint]) -> CGRect {
            let xs = points.map(\.x), ys = points.map(\.y)
            return CGRect(x: xs.min()!, y: ys.min()!, width: xs.max()! - xs.min()!, height: ys.max()! - ys.min()!)
        }
        let qBox = box(q)
        guard box(p).insetBy(dx: -1, dy: -1).intersects(qBox) else { return [] }
        var found: [CGPoint] = []
        for i in 1..<p.count {
            let a = p[i - 1], b = p[i]
            if max(a.x, b.x) < qBox.minX || min(a.x, b.x) > qBox.maxX || max(a.y, b.y) < qBox.minY || min(a.y, b.y) > qBox.maxY { continue }
            for j in 1..<q.count {
                let c = q[j - 1], d = q[j]
                if max(a.x, b.x) < min(c.x, d.x) || max(c.x, d.x) < min(a.x, b.x) || max(a.y, b.y) < min(c.y, d.y) || max(c.y, d.y) < min(a.y, b.y) { continue }
                let r = (b.x - a.x) * (d.y - c.y) - (b.y - a.y) * (d.x - c.x)
                if abs(r) < 1e-9 { continue }
                let t = ((c.x - a.x) * (d.y - c.y) - (c.y - a.y) * (d.x - c.x)) / r
                let u = ((c.x - a.x) * (b.y - a.y) - (c.y - a.y) * (b.x - a.x)) / r
                guard t >= 0, t <= 1, u >= 0, u <= 1 else { continue }
                let x = CGPoint(x: a.x + t * (b.x - a.x), y: a.y + t * (b.y - a.y))
                if [p0, p1, q0, q1].contains(where: { hypot($0.x - x.x, $0.y - x.y) < 5 }) { continue }
                if found.contains(where: { hypot($0.x - x.x, $0.y - x.y) < 2 }) { continue }
                found.append(x)
            }
        }
        return found
    }

    /// The least distance from a line that crosses a wall to a panel that
    /// is not one of its ends, with the line and the panel, over the
    /// layout's lines that cross a wall.
    static func clearance(_ layout: Layout) -> (distance: CGFloat, what: String) {
        var least = (distance: CGFloat.infinity, what: "")
        for connection in layout.world.connections where connection.crossesWall {
            guard let route = layout.routes[connection.id] else { continue }
            let mine = [connection.from.appID, connection.to.appID].compactMap { $0 }
            let points = points(route)
            for (app, rect) in layout.geometry.apps where !mine.contains(app) {
                for p in points {
                    let d = hypot(max(rect.minX - p.x, 0, p.x - rect.maxX), max(rect.minY - p.y, 0, p.y - rect.maxY))
                    if d < least.distance { least = (d, "\(connection.id) and \(app)") }
                }
            }
        }
        return least
    }

    /// The lines that cross their wall in the strip along its foot, below
    /// the lowest groups (`Metrics.territoryInset.bottom` above the foot).
    static func footStrip(_ layout: Layout) -> Set<String> {
        Set(layout.world.connections.compactMap { connection in
            guard let plan = layout.geometry.plans[connection.id],
                  let territory = layout.index.instanceID(of: connection).flatMap({ layout.geometry.territories[$0] }) else { return nil }
            return plan.crossing.y > territory.frame.maxY - Metrics.territoryInset.bottom ? connection.id : nil
        })
    }

    /// The lines that cross their wall nearer than `Metrics.borderClearance`
    /// to the top or bottom border of a group of their instance that their
    /// last run passes, from where their last bend ends (or their app, with
    /// none) to the wall.
    static func nearBorders(_ layout: Layout) -> Set<String> {
        var near: Set<String> = []
        for connection in layout.world.connections {
            guard let plan = layout.geometry.plans[connection.id], let id = layout.index.instanceID(of: connection),
                  let instance = layout.world.instances.first(where: { $0.id == id }) else { continue }
            let xe = plan.bends.last?.endX ?? plan.start.x
            let x0 = min(xe, plan.crossing.x), x1 = max(xe, plan.crossing.x)
            for group in instance.groups {
                guard let frame = layout.geometry.groups[group.id]?.frame, frame.maxX > x0, frame.minX < x1 else { continue }
                if min(abs(plan.crossing.y - frame.minY), abs(plan.crossing.y - frame.maxY)) < Metrics.borderClearance - 1e-6 {
                    near.insert(connection.id)
                }
            }
        }
        return near
    }

    /// Whether heights can stand `gap` apart, in the given order, each in
    /// its own range.
    static func fits(_ ranges: [ClosedRange<CGFloat>], _ gap: CGFloat) -> Bool {
        for i in ranges.indices {
            for j in ranges.indices where j > i {
                if ranges[j].upperBound - ranges[i].lowerBound < CGFloat(j - i) * gap - 1e-6 { return false }
            }
        }
        return true
    }

    /// Each band's plans, by instance and side.
    static func bands(_ layout: Layout) -> [String: [WorldGeometry.LinePlan]] {
        var bands: [String: [WorldGeometry.LinePlan]] = [:]
        for connection in layout.world.connections {
            guard let plan = layout.geometry.plans[connection.id], let id = layout.index.instanceID(of: connection) else { continue }
            bands["\(id) \(plan.isEgress ? "OUT" : "IN")", default: []].append(plan)
        }
        return bands
    }

    /// What keeps rects (hosts, or devices) with the height each wants from
    /// standing level with it: each stands at the height it wants, unless
    /// those beside it or the top keep it off. Rects that stand exactly
    /// `pitch` apart, middle to middle, keep each other off, and then their
    /// middles, each less its place in the run times `pitch`, average to
    /// what they want, likewise; a run whose first rect stands at `top`
    /// wants to stand higher.
    static func level(_ rects: [(rect: CGRect, want: CGFloat)], pitch: CGFloat, top: CGFloat) -> [String] {
        let sorted = rects.sorted { $0.rect.midY < $1.rect.midY }
        var runs: [[(rect: CGRect, want: CGFloat)]] = []
        for entry in sorted {
            if let last = runs.last?.last {
                let gap = entry.rect.midY - last.rect.midY
                if gap < pitch - 1e-6 { return ["\(last.rect) and \(entry.rect) stand closer than \(pitch)"] }
                if gap < pitch + 1e-6 { runs[runs.count - 1].append(entry); continue }
            }
            runs.append([entry])
        }
        var problems: [String] = []
        for run in runs {
            let at = run.enumerated().map { $1.rect.midY - CGFloat($0) * pitch }.reduce(0, +) / CGFloat(run.count)
            let want = run.enumerated().map { $1.want - CGFloat($0) * pitch }.reduce(0, +) / CGFloat(run.count)
            if abs(run[0].rect.minY - top) < 1e-6 {
                if want > at + 1e-6 { problems.append("\(run.map(\.rect)) stand at the top, but want to stand lower") }
            } else if abs(at - want) > 1e-6 {
                problems.append("\(run.map(\.rect)) stand at \(at), not \(want)")
            }
        }
        return problems
    }
}
