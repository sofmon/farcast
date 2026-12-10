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

    @Test("every application and group has a place, FarCast's components none, and every instance a territory")
    func everythingIsPlaced() {
        let system = world.instances.flatMap(\.groups).filter(\.isSystem)
        #expect(system.count == 2)
        #expect(Set(geometry.apps.keys) == Set(index.apps.keys).subtracting(system.flatMap(\.apps).map(\.id)))
        #expect(Set(geometry.groups.keys) == Set(index.groups.keys).subtracting(system.map(\.id)))
        #expect(Set(geometry.territories.keys) == Set(index.instances.keys))
        #expect(geometry.rooms.isEmpty)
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
        // lab is borealis's one row, so all 1800 of it.
        #expect(after.frame.maxY - before.frame.maxY == 1800)
        #expect(after.outGate.y0 == before.outGate.y0 && after.inGate.y0 == before.inGate.y0)
        #expect(after.outGate.y1 - before.outGate.y1 == 1800 && after.inGate.y1 - before.inGate.y1 == 1800)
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
        let applications = world.instances.flatMap(\.groups).filter { !$0.isSystem }.flatMap(\.apps)
        #expect(applications.allSatisfy { completed.appOffsets[$0.id] != nil })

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

    @Test("an instance that would share rows with another moves down, whole, its room key with it")
    func separating() {
        var arrangement = Arrangement.standard(for: world)
        for group in world.instances[1].groups {
            arrangement.groupOrigins[group.id]?.y -= 3000
        }
        #expect(arrangement.hasConflicts(for: world))
        let separated = arrangement.separated(for: world)
        #expect(!separated.hasConflicts(for: world))
        let before = arrangement.groupOrigins["borealis/lab"]!, after = separated.groupOrigins["borealis/lab"]!
        // The room key, borealis's system group's id, moves with its groups.
        let room = arrangement.groupOrigins[Arrangement.roomKey("borealis")]!
        let roomAfter = separated.groupOrigins[Arrangement.roomKey("borealis")]!
        #expect(Arrangement.roomKey("borealis") == "borealis/farcast-system")
        #expect(after.x == before.x && after.y > before.y)
        #expect(after.y - before.y == roomAfter.y - room.y)
        #expect(separated.groupOrigins["atlas/home"] == arrangement.groupOrigins["atlas/home"])
    }

    @Test("snapping lands on the grid")
    func snapping() {
        #expect(CGPoint(x: 29, y: -31).snapped == CGPoint(x: 20, y: -40))
    }

    @Test("without FarCast's group the standard arrangement is atlas 4360 × 2500 and borealis 2840 × 1360, 900 apart")
    func standardSizes() throws {
        let atlas = try #require(geometry.territories["atlas"]?.frame)
        let borealis = try #require(geometry.territories["borealis"]?.frame)
        #expect(atlas == CGRect(x: 0, y: 0, width: 4360, height: 2500))
        #expect(borealis == CGRect(x: 0, y: 3400, width: 2840, height: 1360))
        #expect(borealis.minY - atlas.maxY == 900)
        // Each instance's room key holds where its first group stands.
        let standard = Arrangement.standard(for: world)
        #expect(standard.groupOrigins[Arrangement.roomKey("atlas")] == standard.groupOrigins["atlas/home"])
        #expect(standard.groupOrigins[Arrangement.roomKey("borealis")] == standard.groupOrigins["borealis/lab"])
    }

    /// An instance as listed and not read yet: FarCast's group alone.
    static func listed(_ name: String) -> Instance {
        .notYetRead(InstanceListing(name: name, status: .running, cloudLogging: .unverified, recordedLimitCents: 5000))
    }

    @Test("an instance with no applications keeps a room of one one-panel group: 1560 × 1360, both gates, at its first group's place, or its saved system group's origin")
    func room() throws {
        // Alone.
        let alone = World(instances: [Self.listed("vega")])
        let placed = WorldGeometry(world: alone, index: WorldIndex(alone), arrangement: .standard(for: alone))
        let wall = try #require(placed.territories["vega"])
        #expect(wall.frame == CGRect(x: 0, y: 0, width: 1560, height: 1360))
        #expect(placed.rooms == ["vega": CGRect(x: 160, y: 260, width: 1240, height: 940)])
        #expect(wall.inGate == WorldGeometry.Gate(x: 0, y0: 260, y1: 1300))
        #expect(wall.outGate == WorldGeometry.Gate(x: 1560, y0: 260, y1: 1300))
        #expect(placed.apps.isEmpty && placed.groups.isEmpty)
        #expect(placed.bounds == wall.frame)

        // After the fixture's instances: below borealis, at the place its
        // first group would take.
        var after = world
        after.instances.append(Self.listed("vega"))
        let standard = Arrangement.standard(for: after)
        let below = WorldGeometry(world: after, index: WorldIndex(after), arrangement: standard)
        let borealis = try #require(below.territories["borealis"]?.frame)
        let vega = try #require(below.territories["vega"]?.frame)
        #expect(vega == CGRect(x: 0, y: borealis.maxY + 900, width: 1560, height: 1360))
        let anchor = try #require(standard.groupOrigins[Arrangement.roomKey("vega")])
        #expect(below.rooms["vega"] == CGRect(x: anchor.x - 60, y: anchor.y - 140, width: 1240, height: 940))
        #expect(!standard.hasConflicts(for: after))

        // A saved system group's origin, which completing keeps.
        var saved = Arrangement.standard(for: world)
        saved.groupOrigins[Arrangement.roomKey("vega")] = CGPoint(x: 3000, y: 9000)
        let completed = saved.completed(for: after, from: standard)
        #expect(completed.groupOrigins[Arrangement.roomKey("vega")] == CGPoint(x: 3000, y: 9000))
        let kept = WorldGeometry(world: after, index: WorldIndex(after), arrangement: completed)
        #expect(kept.rooms["vega"] == CGRect(x: 2940, y: 8860, width: 1240, height: 940))
        #expect(kept.territories["vega"]?.frame == CGRect(x: 2780, y: 8600, width: 1560, height: 1360))
    }

    /// Two application groups for a room to gain: one of four apps, two
    /// rows of a wide group, and one of one.
    static func gaining(_ instance: Instance) -> Instance {
        var grown = instance
        let name = instance.id
        func app(_ group: String, _ app: String) -> Application {
            Application(id: "\(name)/\(group)/\(app)", name: app, role: app, state: .running)
        }
        grown.groups.append(AppGroup(
            id: "\(name)/web", namespace: "web", source: "github.com/example/web",
            apps: ["a", "b", "c", "d"].map { app("web", $0) }
        ))
        grown.groups.append(AppGroup(
            id: "\(name)/jobs", namespace: "jobs", source: "github.com/example/jobs", apps: [app("jobs", "cron")]
        ))
        return grown
    }

    @Test("a room that gains applications grows where it stood: its band's top stays, its first group stands at the room's anchor, and only the instances below move, once")
    func roomGrows() throws {
        func layout(_ world: World, _ arrangement: Arrangement) -> WorldGeometry {
            WorldGeometry(world: world, index: WorldIndex(world), arrangement: arrangement)
        }
        // Two rooms, the first grows; three rooms, the middle one grows;
        // two rooms, the second, its room saved 400 right and 600 lower,
        // grows.
        for (names, growing, moved) in [(["vega", "lyra"], 0, CGPoint.zero), (["vega", "lyra", "deneb"], 1, .zero), (["vega", "lyra"], 1, CGPoint(x: 400, y: 600))] {
            let rooms = World(instances: names.map(Self.listed))
            var saved = Arrangement.standard(for: rooms)
            let name = names[growing]
            saved.groupOrigins[Arrangement.roomKey(name), default: .zero].x += moved.x
            saved.groupOrigins[Arrangement.roomKey(name), default: .zero].y += moved.y
            #expect(!saved.hasConflicts(for: rooms))
            let before = layout(rooms, saved)
            #expect(Set(before.rooms.keys) == Set(names))

            var grown = rooms
            grown.instances[growing] = Self.gaining(rooms.instances[growing])
            let completed = saved.completed(for: grown, from: .standard(for: grown))
            let after = layout(grown, completed)
            let anchor = try #require(saved.groupOrigins[Arrangement.roomKey(name)])
            #expect(completed.groupOrigins["\(name)/web"] == anchor, "\(names) \(name)")
            #expect(after.rooms[name] == nil && after.rooms.count == names.count - 1)
            let old = try #require(before.territories[name]?.frame), new = try #require(after.territories[name]?.frame)
            #expect(new.minY == old.minY && new.height > old.height, "\(names) \(name)")
            let growth = new.maxY - old.maxY
            for (k, other) in names.enumerated() where k != growing {
                let was = try #require(before.territories[other]?.frame), now = try #require(after.territories[other]?.frame)
                #expect(now == was.offsetBy(dx: 0, dy: k < growing ? 0 : growth), "\(names) \(other)")
            }
            #expect(after.territories.values.map(\.frame).sorted { $0.minY < $1.minY }.map(\.minY) == names.compactMap { after.territories[$0]?.frame.minY })
            #expect(!completed.hasConflicts(for: grown), "\(names) \(name)")
        }
    }

    @Test("a saved arrangement keeps every application where it was dragged; the wall closes in on them; FarCast's old entries stay, inert")
    func operatorsAtlas() throws {
        let saved = Layouts.operatorAtlas(world)
        let completed = saved.completed(for: world, from: .standard(for: world))
        let placed = WorldGeometry(world: world, index: index, arrangement: completed)
        for (app, place) in Layouts.operatorPlaces where !app.hasPrefix("atlas/farcast-system/") {
            #expect(placed.apps[app] == CGRect(origin: place, size: Metrics.panel), "\(app)")
        }
        // The content's left edge is shop's and home's frames', 1760.
        let atlas = try #require(placed.territories["atlas"]?.frame)
        #expect(atlas == CGRect(x: 1600, y: 0, width: 3400, height: 4900))
        // FarCast's entries stay in the arrangement and place nothing.
        for (app, place) in Layouts.operatorPlaces where app.hasPrefix("atlas/farcast-system/") {
            #expect(completed.appOffsets[app] == CGPoint(x: place.x - 220, y: place.y - 700), "\(app)")
            #expect(placed.apps[app] == nil)
        }
        #expect(completed.groupOrigins[Arrangement.roomKey("atlas")] == CGPoint(x: 220, y: 700))
        #expect(placed.groups["atlas/farcast-system"] == nil && placed.rooms.isEmpty)
        #expect(!completed.hasConflicts(for: world))
    }

    @Test("no route starts or ends at a system app, and the watch and storage lines have none")
    func noSystemEnds() throws {
        let routes = Router.routes(world: world, index: index, geometry: geometry)
        #expect(Set(routes.keys) == Set(world.connections.map(\.id)).subtracting(["e9", "e12", "e13", "e14", "b3", "b6", "b7"]))
        let system = Set(world.instances.flatMap(\.groups).filter(\.isSystem).flatMap(\.apps).map(\.id))
        #expect(system.allSatisfy { geometry.apps[$0] == nil })
        for connection in world.connections where [connection.from.appID, connection.to.appID].contains(where: { $0.map(system.contains) ?? false }) {
            guard let route = routes[connection.id] else { continue }
            // The tunnel's and the keepers' lines end past their gate.
            let plan = try #require(geometry.plans[connection.id])
            let gate = try #require(index.instanceID(of: connection).flatMap { geometry.territories[$0]?.inGate })
            #expect(connection.kind == .tunnel || connection.kind == .keeper, "\(connection.id)")
            #expect(route.segments.last?.end == plan.start && plan.start.x == gate.x + Metrics.gateArrival, "\(connection.id)")
        }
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

    @Test("every connection but Shrike's watch and the apps' storage lines has a route")
    func complete() {
        let undrawn = world.connections.filter { $0.kind == .watch || $0.kind == .storage }.map(\.id)
        #expect(undrawn.sorted() == ["b3", "b6", "b7", "e12", "e13", "e14", "e9"])
        #expect(Set(routes.keys) == Set(world.connections.map(\.id)).subtracting(undrawn))
    }

    @Test("egress runs level from its app, crosses the OUT wall once inside its band, and arrives at its host")
    func egress() throws {
        let route = routes["e4"]!  // forge → git
        let plan = try #require(geometry.plans["e4"])
        let forge = geometry.apps["atlas/dev/forge"]!, git = geometry.hosts["git"]!
        let gate = geometry.territories["atlas"]!.outGate
        // Nothing stands between forge and its wall: one level line.
        #expect(plan.bends.isEmpty)
        #expect(route.segments[0].start == plan.start)
        #expect(plan.start.x == forge.maxX && forge.minY < plan.start.y && plan.start.y < forge.maxY)
        #expect(plan.crossing.x == gate.x && gate.y0 <= plan.crossing.y && plan.crossing.y <= gate.y1)
        let into = try #require(route.segments.firstIndex { $0.end == plan.crossing })
        #expect(route.segments[into].start.y == plan.crossing.y)
        #expect(route.segments[into + 1].start == plan.crossing)
        #expect(route.segments.last!.end == plan.outside)
        #expect(plan.outside.x == git.minX && git.minY < plan.outside.y && plan.outside.y < git.maxY)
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

    @Test("the tunnel climbs in the corridor, runs level in through the IN gate, and ends 120 past the wall with an arrowhead")
    func tunnel() throws {
        let route = routes["e10"]!
        let plan = try #require(geometry.plans["e10"])
        let gate = geometry.territories["atlas"]!.inGate
        let mac = geometry.devices["mac"]!
        #expect(route.segments.count == 3)
        #expect(route.segments[0].start == plan.outside)
        #expect(plan.outside.x == mac.maxX && mac.minY < plan.outside.y && plan.outside.y < mac.maxY)
        #expect(route.segments[0].end == CGPoint(x: geometry.corridorX, y: plan.crossing.y))
        #expect(route.segments[1].start.y == route.segments[1].end.y)
        #expect(route.segments[1].end == plan.crossing)
        #expect(plan.crossing.x == gate.x && gate.y0 <= plan.crossing.y && plan.crossing.y <= gate.y1)
        #expect(route.segments[2].start == plan.crossing && route.segments[2].end == plan.start)
        #expect(plan.start == CGPoint(x: gate.x + Metrics.gateArrival, y: plan.crossing.y))
        #expect(Metrics.gateArrival == 120)
        #expect(plan.bends.isEmpty)
        #expect(route.end == .arrow)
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

    @Test("the filter keeps boundary and inside apart, and never draws storage or Shrike's watch")
    func filter() {
        let byID = Dictionary(uniqueKeysWithValues: world.connections.map { ($0.id, $0) })
        let egress = byID["e1"]!, link = byID["e6"]!, storage = byID["e12"]!, watch = byID["e9"]!
        #expect(ConnectionFilter.boundary.shows(egress, focus: nil))
        #expect(!ConnectionFilter.boundary.shows(link, focus: nil))
        #expect(ConnectionFilter.inside.shows(link, focus: nil))
        for filter in ConnectionFilter.allCases {
            for focus in [nil, "atlas/home/notes", "atlas/home/photos", "atlas/farcast-system/shrike"] {
                #expect(!filter.shows(storage, focus: focus) && !filter.shows(watch, focus: focus), "\(filter) \(focus ?? "nil")")
            }
        }
        #expect(!ConnectionFilter.off.shows(egress, focus: nil))
        #expect(Emphasis(egress, focus: "atlas/home/notes") == .lifted)
        #expect(Emphasis(egress, focus: "atlas/home/photos") == .dimmed)
        #expect(Emphasis(egress, focus: nil) == .normal)
        #expect(Emphasis(egress, lifting: ["e1"]) == .lifted)
        #expect(Emphasis(egress, lifting: ["e6"]) == .dimmed)
        #expect(Emphasis(egress, lifting: []) == .normal)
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
        // shop sits below home. Move notes a row down, as if photos had been
        // added after it: photos lands beside notes, and home grows onto
        // shop.
        saved.appOffsets["atlas/home/photos"] = nil
        saved.appOffsets["atlas/home/notes"] = CGPoint(x: 0, y: 900)
        let completed = saved.completed(for: world, from: standard)
        #expect(!completed.hasConflicts(for: world))
        #expect(completed.groupOrigins["atlas/dev"] == standard.groupOrigins["atlas/dev"])
        #expect(completed.groupOrigins["atlas/shop"] == standard.groupOrigins["atlas/shop"])
        let placed = WorldGeometry(world: world, index: WorldIndex(world), arrangement: completed)
        #expect(placed.groups["atlas/home"]!.frame.minY > placed.groups["atlas/shop"]!.frame.maxY)
        // The room key is the standard's.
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
    @Test("the arrangements are drops the map accepts, and each scenario makes what its name says")
    func accepted() throws {
        let layouts = Layout.all
        #expect(layouts.count > 100, "\(layouts.count) arrangements")
        for name in (Layout.scenarios + Layout.rarer).map(\.name) { #expect(layouts.contains { $0.name == name }) }
        for layout in layouts { #expect(!layout.arrangement.hasConflicts(for: layout.world), "\(layout.name)") }

        func geometry(_ name: String) throws -> WorldGeometry {
            try #require(layouts.first { $0.name == name }).geometry
        }
        func app(_ g: WorldGeometry, _ id: String) throws -> CGRect { try #require(g.apps[id]) }
        func group(_ g: WorldGeometry, _ id: String) throws -> CGRect { try #require(g.groups[id]?.frame) }
        // Photos under notes, forge beside them: dev right of home, beside
        // its rows.
        let stacked = try geometry(Layout.scenarios[1].name)
        let notes = try app(stacked, "atlas/home/notes"), photos = try app(stacked, "atlas/home/photos")
        let beside = try group(stacked, "atlas/dev"), homes = try group(stacked, "atlas/home")
        #expect(photos.minX == notes.minX && photos.minY > notes.maxY)
        #expect(beside.minX > homes.maxX && beside.minY < homes.maxY && homes.minY < beside.maxY)
        // Shop above atlas's other groups, home below them.
        let shuffled = try geometry(Layout.scenarios[2].name)
        let shop = try group(shuffled, "atlas/shop"), home = try group(shuffled, "atlas/home")
        let dev = try group(shuffled, "atlas/dev")
        #expect(shop.maxY < home.minY && shop.maxY < dev.minY)
        #expect(home.maxY > dev.maxY)
        // Renderer below wiki.
        let wide = try geometry(Layout.scenarios[3].name)
        let wiki = try app(wide, "borealis/lab/wiki"), renderer = try app(wide, "borealis/lab/renderer")
        #expect(renderer.minX == wiki.minX && renderer.minY > wiki.maxY)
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

    @Test("an app flush against the panel in its line's way is left through its top or bottom edge")
    func sideExits() throws {
        let layouts = Layout.all
        for (name, id, app) in [
            ("notes flush against photos", "e1", "atlas/home/notes"),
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
            // Egress leaves the edge straight down. Every case here is an
            // egress line: a device's line ends past its gate, at no app.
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
        var arrangement = Layout.Scenario(name: "", drags: Layout.designed).arrangement(world)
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
        // In the standard arrangement four lines share the street between
        // atlas's rows: more than it holds a line spread apart.
        #expect(squeezed.contains("standard"))
    }

    @Test("in the designed arrangements, lines through one band cross it at least a line spread apart, but atlas's OUT band where atlas is standard")
    func spacingDesigned() {
        // Where atlas keeps the standard arrangement, home and dev stand
        // side by side over shop: notes's line, photos's two and api's
        // cross atlas's OUT wall in the one street between the rows, 180
        // high, so 60 apart.
        let squeezed: Set<String> = ["standard: atlas OUT", "wide: renderer below wiki: atlas OUT"]
        var found = Set<String>()
        for layout in Layout.all where Layout.scenarios.contains(where: { $0.name == layout.name }) {
            for (id, plans) in Rules.bands(layout) {
                let ys = plans.map(\.crossing.y).sorted()
                let gaps = zip(ys, ys.dropFirst()).map { $1 - $0 }
                if gaps.contains(where: { $0 < Metrics.lineSpread - 1e-6 }) { found.insert("\(layout.name): \(id)") }
                if squeezed.contains("\(layout.name): \(id)") {
                    // forge's two lines above them keep a line spread.
                    #expect(gaps.count == 5 && gaps.suffix(3).allSatisfy { abs($0 - 60) < 1e-9 }, "\(layout.name): \(id) \(gaps)")
                    #expect(gaps.prefix(2).allSatisfy { $0 >= Metrics.lineSpread }, "\(layout.name): \(id) \(gaps)")
                }
            }
        }
        #expect(found == squeezed, "\(found.sorted())")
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

    @Test("lines that cross a wall do not cross each other")
    func crossings() {
        // An instance's device lines cross its IN band in slots ordered by
        // where their devices stand, so no device's line crosses another
        // line. A band orders its egress lines by how they join their last
        // streets only; in these arrangements no two of them cross.
        for layout in Layout.all + Layout.crowded {
            let pairs = Rules.crossingPairs(layout)
            #expect(pairs.isEmpty, "\(layout.name): \(pairs)")
        }
    }

    @Test("the strip along a wall's foot is a last resort: in the designed arrangements, only the lines it was designed for cross there")
    func footStrip() {
        // A device's line crosses in a slot, never in the strip. Borealis
        // is one row unless renderer is dragged below wiki, so wiki's line,
        // which passes renderer below, crosses in borealis's strip.
        let expected: [String: Set<String>] = [
            "stacked: photos under notes, forge beside them": ["e8", "b1"],
            "shuffled: shop on top, home at the bottom": ["e1", "b1"],
            "wide: renderer below wiki": [],
        ]
        for layout in Layout.all where Layout.scenarios.contains(where: { $0.name == layout.name }) || Layout.rarer.contains(where: { $0.name == layout.name }) {
            #expect(Rules.footStrip(layout) == expected[layout.name, default: ["b1"]], "\(layout.name): \(Rules.footStrip(layout))")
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
        // a border. In the standard arrangement home and dev stand side by
        // side over shop, and notes's line, photos's two and api's cross
        // atlas's OUT wall in the one street between the rows: photos's
        // and api's nearer a border than that. So do they where atlas
        // stands as the standard arrangement puts it, and where one group
        // or app is dragged from it, but where listed here.
        let street: Set<String> = ["e2", "e3", "e8"]
        let near: [String: Set<String>] = [
            "shuffled, photos 360 higher: two bends become one": ["e1", "e2"],
            "standard, atlas/home dragged 0.0, -240.0": ["e2", "e8"],
            "standard, atlas/home dragged 0.0, -720.0": [],
            "standard, atlas/dev dragged 0.0, -240.0": [],
            "standard, atlas/dev dragged 0.0, -720.0": [],
            "standard, atlas/shop dragged 0.0, 240.0": [],
            "standard, atlas/home/notes dragged 0.0, -720.0": ["e3", "e8"],
            "standard, atlas/home/photos dragged 0.0, -240.0": ["e2", "e8"],
            "standard, atlas/home/photos dragged 0.0, -720.0": [],
            "standard, atlas/dev/forge dragged 0.0, -240.0": [],
            "standard, atlas/dev/forge dragged 0.0, -720.0": [],
            "standard, atlas/shop/web dragged 0.0, 240.0": ["e3"],
            "standard, atlas/shop/api dragged 0.0, 240.0": ["e3"],
            "standard, atlas/shop/worker dragged 0.0, 240.0": ["e3"],
            "random 20:": street,
            "random 39:": ["e2", "e8"],
            "random 43:": ["e2"],
            "random 54:": ["e3"],
            "random 69:": street,
            "random 111:": ["e1", "e2", "e3", "e8"],
            "random 154:": ["e1", "e3"],
            "random 174:": ["e3"],
            "random 207:": ["e3", "e8"],
            "random 219:": street,
            "random 231:": street,
            "random 253:": street,
            "random 256:": ["e3", "e8"],
            "random 282:": street,
        ]
        let standardAtlas: Set<String> = ["standard", "wide: renderer below wiki", "wiki flush against renderer"]
        for layout in Layout.all {
            let fromStandard = standardAtlas.contains(layout.name) || layout.name.hasPrefix("standard, ")
            let expected = near.first { layout.name == $0.key || ($0.key.hasSuffix(":") && layout.name.hasPrefix($0.key)) }?.value
                ?? (fromStandard ? street : [])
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
        let layout = try #require(Layout.all.first { $0.name == "notes 120 right and 120 higher: a steep bend costs more" })
        let plan = try #require(layout.geometry.plans["e1"])
        let notes = try #require(layout.geometry.apps["atlas/home/notes"])
        let photos = try #require(layout.geometry.apps["atlas/home/photos"])
        // Photos stands 40 to the right of notes, across notes's middle.
        // Notes's line leaves notes near its top and steps 10 up into the
        // street above photos, a bend at least a third as wide as it
        // climbs, rather than leave near its bottom and drop 310 into the
        // nearer street below through the same 40 units.
        let bend = try #require(plan.bends.first)
        #expect(plan.bends.count == 1 && bend.to < bend.from, "\(plan.bends)")
        #expect(plan.start.x == notes.maxX && plan.start.y < notes.midY)
        #expect(plan.crossing.y < photos.minY)
        #expect(photos.minX - notes.maxX == 40 && bend.endX - bend.startX == 40 && plan.start.y - bend.to == 10, "\(bend)")
        #expect(abs(bend.endX - bend.startX) >= abs(bend.to - plan.start.y) / Metrics.bendSlope, "\(bend)")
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

/// The tunnel's and the keepers' lines: each crosses its instance's IN band
/// in a slot, ordered by where its device stands, and ends
/// `Metrics.gateArrival` past the wall.
@Suite("Lines into an instance")
struct SlotTests {
    let world: World
    let geometry: WorldGeometry
    let routes: [String: Route]

    init() throws {
        world = try Fixtures.world()
        let index = WorldIndex(world)
        geometry = WorldGeometry(world: world, index: index, arrangement: .standard(for: world))
        routes = Router.routes(world: world, index: index, geometry: geometry)
    }

    /// The device lines into `instance`, top to bottom, by id.
    static func slotted(_ world: World, _ geometry: WorldGeometry, into instance: String) -> [String] {
        let index = WorldIndex(world)
        var lines: [(id: String, y: CGFloat)] = []
        for connection in world.connections where connection.kind == .tunnel || connection.kind == .keeper {
            guard index.instanceID(of: connection) == instance, let plan = geometry.plans[connection.id] else { continue }
            lines.append((connection.id, plan.crossing.y))
        }
        return lines.sorted { $0.y != $1.y ? $0.y < $1.y : $0.id < $1.id }.map(\.id)
    }

    /// "k01", "k02" and so on.
    static func keeperName(_ k: Int) -> String { k < 10 ? "k0\(k)" : "k\(k)" }

    @Test("the fixture's slots: atlas takes ubuntu-vm's keeper at y0 + 220 and This Mac's tunnel at y0 + 560; borealis This Mac's tunnel then pixel-phone's keeper")
    func fixture() throws {
        let atlas = try #require(geometry.territories["atlas"]?.inGate)
        let borealis = try #require(geometry.territories["borealis"]?.inGate)
        let y = { (id: String) in geometry.plans[id]?.crossing.y ?? .nan }
        #expect(y("e11") == atlas.y0 + 220 && y("e10") == atlas.y0 + 560)
        #expect(y("b4") == borealis.y0 + 220 && y("b5") == borealis.y0 + 560)
        #expect(Metrics.slotFirst == 220 && Metrics.slotPitch == 340 && Metrics.slotEnd == 110)
        #expect(Self.slotted(world, geometry, into: "atlas") == ["e11", "e10"])
        #expect(Self.slotted(world, geometry, into: "borealis") == ["b4", "b5"])
        // So no two device lines cross in the corridor.
        let pairs = Rules.crossingPairs(Layout("standard", world, .standard(for: world)))
        #expect(pairs.isEmpty, "\(pairs)")
    }

    @Test("a device with one line runs dead level into its gate, and a device stands level with the mean of its crossings")
    func level() throws {
        for (device, line) in [("ubuntu-vm", "e11"), ("pixel-phone", "b5")] {
            let rect = try #require(geometry.devices[device])
            let plan = try #require(geometry.plans[line]), route = try #require(routes[line])
            #expect(plan.outside.y == plan.crossing.y && rect.midY == plan.crossing.y, "\(device)")
            #expect(route.segments[0].start.y == route.segments[0].end.y, "\(device)")
        }
        let mac = try #require(geometry.devices["mac"])
        let crossings = try ["e10", "b4"].map { try #require(geometry.plans[$0]).crossing.y }
        #expect(abs(mac.midY - (crossings[0] + crossings[1]) / 2) < 1e-9)
    }

    @Test("a line into an instance ends 120 past its wall, inside its own wall, and a refused one stops on the wall with a cross")
    func ends() throws {
        let index = WorldIndex(world)
        let lines = world.connections.filter { $0.kind == .tunnel || $0.kind == .keeper }
        #expect(lines.map(\.id).sorted() == ["b4", "b5", "e10", "e11"])
        for connection in lines {
            let territory = try #require(index.instanceID(of: connection).flatMap { geometry.territories[$0] })
            let plan = try #require(geometry.plans[connection.id]), route = try #require(routes[connection.id])
            let gate = territory.inGate
            #expect(!plan.isEgress && plan.bends.isEmpty && plan.street == plan.crossing.y...plan.crossing.y)
            #expect(plan.crossing == CGPoint(x: gate.x, y: plan.crossing.y))
            #expect(plan.start == CGPoint(x: gate.x + 120, y: plan.crossing.y), "\(connection.id)")
            // In the side inset, short of every group.
            #expect(plan.start.x < territory.frame.minX + Metrics.territoryInset.side)
            #expect(route.segments.last?.end == plan.start && route.end == .arrow, "\(connection.id)")
        }
        var refused = world
        for i in refused.connections.indices where lines.contains(where: { $0.id == refused.connections[i].id }) {
            refused.connections[i].evidence = .denied
        }
        let refusedIndex = WorldIndex(refused)
        let refusedGeometry = WorldGeometry(world: refused, index: refusedIndex, arrangement: .standard(for: refused))
        let refusedRoutes = Router.routes(world: refused, index: refusedIndex, geometry: refusedGeometry)
        // A refusal changes no slot.
        #expect(refusedGeometry == geometry)
        for connection in lines {
            let plan = try #require(refusedGeometry.plans[connection.id]), route = try #require(refusedRoutes[connection.id])
            #expect(route.segments.count == 2 && route.segments.last?.end == plan.crossing, "\(connection.id)")
            #expect(route.end == .wall, "\(connection.id)")
        }
    }

    @Test("three instances, with keepers in all three and in two: slots ordered by device in each, and This Mac at the mean of its three crossings")
    func threeInstances() throws {
        let world = try Self.threeInstances()
        let layout = Layout("three instances", world, .standard(for: world))
        let geometry = layout.geometry
        #expect(geometry.territories.keys.sorted() == ["atlas", "borealis", "cygnus"])
        // In each instance, its lines cross in the order their devices
        // stand, from 220 below its band's top at a pitch of 340.
        for instance in ["atlas", "borealis", "cygnus"] {
            let gate = try #require(geometry.territories[instance]?.inGate)
            let ids = Self.slotted(world, geometry, into: instance)
            #expect(ids.count == 2, "\(instance)")
            let devices = try ids.map { id in
                let connection = try #require(world.connections.first { $0.id == id })
                guard case .device(let device) = connection.from else { throw SlotError.notADevice(id) }
                return try #require(geometry.devices[device]).midY
            }
            #expect(devices == devices.sorted(), "\(instance): \(ids)")
            let ys = try ids.map { try #require(geometry.plans[$0]).crossing.y }
            #expect(ys == [gate.y0 + 220, gate.y0 + 560], "\(instance)")
        }
        #expect(Self.slotted(world, geometry, into: "cygnus") == ["cb4", "cb5"])
        let mac = try #require(geometry.devices["mac"])
        let crossings = try ["e10", "b4", "cb4"].map { try #require(geometry.plans[$0]).crossing.y }
        #expect(abs(mac.midY - crossings.reduce(0, +) / 3) < 1e-9)
        // This Mac stands above pixel-phone, at the mean of its crossings,
        // so its climb into cygnus crosses pixel-phone's level line into
        // borealis. No order inside one instance avoids that.
        let pixel = try #require(geometry.devices["pixel-phone"]), phone = try #require(geometry.devices["cygnus/phone"])
        #expect(mac.midY < pixel.midY && pixel.midY < phone.midY)
        #expect(Rules.crossingPairs(layout) == ["b5 × cb4"])
        #expect(Rules.wall(world, layout.index, geometry, layout.routes).isEmpty)

        // Keepers in two of the three: cygnus's one line takes its first
        // slot.
        var two = world
        two.connections.removeAll { $0.id == "cb5" }
        let twoLayout = Layout("three instances, keepers in two", two, .standard(for: two))
        let cygnus = try #require(twoLayout.geometry.territories["cygnus"]?.inGate)
        #expect(Self.slotted(two, twoLayout.geometry, into: "cygnus") == ["cb4"])
        #expect(twoLayout.geometry.plans["cb4"]?.crossing.y == cygnus.y0 + 220)
        #expect(Self.slotted(two, twoLayout.geometry, into: "atlas") == ["e11", "e10"])
        #expect(Self.slotted(two, twoLayout.geometry, into: "borealis") == ["b4", "b5"])
        let twoMac = try #require(twoLayout.geometry.devices["mac"])
        let twoCrossings = try ["e10", "b4", "cb4"].map { try #require(twoLayout.geometry.plans[$0]).crossing.y }
        #expect(abs(twoMac.midY - twoCrossings.reduce(0, +) / 3) < 1e-9)
        // The same one crossing: This Mac's climb into cygnus still
        // crosses pixel-phone's line.
        #expect(Rules.crossingPairs(twoLayout) == ["b5 × cb4"])
        #expect(Rules.wall(two, twoLayout.index, twoLayout.geometry, twoLayout.routes).isEmpty)
    }

    @Test("a short band compresses the slots, never under a line spread, lifts the first to y0 + 110 where even that does not fit, and spreads them over the band where nothing fits")
    func shortBand() throws {
        // n lines into a one-row instance, whose band is 1040 long: the last
        // slot may stand no lower than 930 below its top.
        for (keepers, first, step) in [(4, 220, 177.5), (10, 220, 71), (11, 110, 820.0 / 11), (12, 35, 970.0 / 12)] as [(Int, CGFloat, CGFloat)] {
            let (world, arrangement) = try Self.oneRow(keepers: keepers)
            let layout = Layout("one row, \(keepers) keepers", world, arrangement)
            let gate = try #require(layout.geometry.territories["borealis"]?.inGate)
            #expect(gate.y1 - gate.y0 == 1040)
            let ids = Self.slotted(world, layout.geometry, into: "borealis")
            // In the order their devices stand: This Mac, then the keepers
            // by name.
            #expect(ids == ["b4"] + (1..<keepers).map { "x" + Self.keeperName($0) } + ["b5"], "\(keepers)")
            let ys = try ids.map { try #require(layout.geometry.plans[$0]).crossing.y }
            for (k, y) in ys.enumerated() {
                #expect(abs(y - (gate.y0 + first + CGFloat(k) * step)) < 1e-9, "\(keepers) keepers, slot \(k)")
            }
            if keepers < 12 {
                #expect(zip(ys, ys.dropFirst()).allSatisfy { $1 - $0 >= Metrics.lineSpread - 1e-9 })
                #expect(ys.last! <= gate.y1 - 110 + 1e-9)
            } else {
                #expect(abs(ys.last! - (gate.y1 - 35)) < 1e-9)
            }
            #expect(Rules.wall(world, layout.index, layout.geometry, layout.routes).isEmpty, "\(keepers)")
            #expect(Rules.crossingPairs(layout).isEmpty, "\(keepers)")
        }
        // A single line: at the first slot, else as low as the foot allows,
        // never above 110 below the band's top.
        #expect(LinePlanner.slots(1, top: 0, foot: 1040) == [220])
        #expect(LinePlanner.slots(1, top: 0, foot: 300) == [190])
        #expect(LinePlanner.slots(1, top: 0, foot: 200) == [110])
        #expect(LinePlanner.slots(0, top: 0, foot: 1040).isEmpty)
    }

    @Test("slots ignore the order connections come in")
    func order() throws {
        let three = try Self.threeInstances()
        let (row, arrangement) = try Self.oneRow(keepers: 12)
        for (world, arrangement) in [(three, Arrangement.standard(for: three)), (row, arrangement)] {
            let index = WorldIndex(world)
            let geometry = WorldGeometry(world: world, index: index, arrangement: arrangement)
            let routes = Router.routes(world: world, index: index, geometry: geometry)
            var random = Layout.Random(seed: 2026_12_05)
            var shuffled = world.connections
            for i in stride(from: shuffled.count - 1, to: 0, by: -1) { shuffled.swapAt(i, random.below(i + 1)) }
            for connections in [Array(world.connections.reversed()), shuffled] {
                var other = world
                other.connections = connections
                let otherIndex = WorldIndex(other)
                let otherGeometry = WorldGeometry(world: other, index: otherIndex, arrangement: arrangement)
                #expect(otherGeometry == geometry)
                #expect(Router.routes(world: other, index: otherIndex, geometry: otherGeometry) == routes)
            }
        }
    }

    enum SlotError: Error {
        case notADevice(String)
    }

    /// The fixture with a third instance, cygnus, below borealis: borealis's
    /// applications and hosts again under new ids, with This Mac's tunnel
    /// and a keeper of its own, cygnus/phone.
    static func threeInstances() throws -> World {
        var world = try Fixtures.world()
        let borealis = try #require(world.instances.first { $0.id == "borealis" })
        let index = WorldIndex(world)
        func renamed(_ id: String) -> String { id.hasPrefix("borealis/") ? "cygnus/" + id.dropFirst("borealis/".count) : id }
        var cygnus = borealis
        cygnus.id = "cygnus"
        for g in cygnus.groups.indices {
            cygnus.groups[g].id = renamed(cygnus.groups[g].id)
            for a in cygnus.groups[g].apps.indices { cygnus.groups[g].apps[a].id = renamed(cygnus.groups[g].apps[a].id) }
        }
        world.instances.append(cygnus)
        for host in world.hosts where host.instanceID == "borealis" {
            var copy = host
            copy.id = "c-\(host.id)"
            copy.instanceID = "cygnus"
            world.hosts.append(copy)
        }
        world.devices.append(Device(id: "cygnus/phone", name: "cygnus-phone", role: .keeper, note: "keeper for cygnus", health: .healthy))
        for connection in world.connections where index.instanceID(of: connection) == "borealis" {
            var copy = connection
            copy.id = "c\(connection.id)"
            func moved(_ end: Endpoint) -> Endpoint {
                switch end {
                case .app(let id): .app(renamed(id))
                case .host(let id): .host("c-\(id)")
                case .device(let id): .device(connection.kind == .keeper ? "cygnus/phone" : id)
                }
            }
            copy.from = moved(connection.from)
            copy.to = moved(connection.to)
            if connection.kind == .keeper { copy.label = "keeper · keyholder only" }
            world.connections.append(copy)
        }
        return world
    }

    /// Borealis alone, lab in one row, with This Mac's tunnel and `keepers`
    /// keepers' lines into it: pixel-phone's, and those of k01, k02 and so
    /// on.
    static func oneRow(keepers: Int) throws -> (World, Arrangement) {
        var world = try Fixtures.world()
        world.instances.removeAll { $0.id != "borealis" }
        world.hosts.removeAll { $0.instanceID != "borealis" }
        world.connections.removeAll { !$0.id.hasPrefix("b") }
        world.devices.removeAll { $0.id == "ubuntu-vm" }
        for k in 1..<keepers {
            let id = Self.keeperName(k)
            world.devices.append(Device(id: id, name: id, role: .keeper, note: "", health: .healthy))
            world.connections.append(Connection(
                id: "x\(id)", from: .device(id), to: .app("borealis/farcast-system/datasphere"),
                kind: .keeper, evidence: .observed, label: "keeper"
            ))
        }
        // Wiki, then renderer.
        let pitch = Metrics.panel.width + Metrics.panelGap.width
        var arrangement = Arrangement()
        arrangement.groupOrigins["borealis/lab"] = CGPoint(x: 220, y: 400)
        arrangement.appOffsets["borealis/lab/wiki"] = .zero
        arrangement.appOffsets["borealis/lab/renderer"] = CGPoint(x: pitch, y: 0)
        return (world, arrangement)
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

    /// Where the wide gates were designed, atlas's groups stood apart: home
    /// over dev at the right, shop along the foot, and the top left, where
    /// FarCast's group stood then, empty; borealis stood as far below. From
    /// the standard arrangement, that is home 2800 right, and dev, shop and
    /// borealis's lab 1140 lower. The scenarios keep those places, so each
    /// still makes what its name says.
    static let designed = [
        Drag(isGroup: true, id: "atlas/home", dx: 2800, dy: 0),
        Drag(isGroup: true, id: "atlas/dev", dx: 0, dy: 1140),
        Drag(isGroup: true, id: "atlas/shop", dx: 0, dy: 1140),
        Drag(isGroup: true, id: "borealis/lab", dx: 0, dy: 1140),
    ]

    /// The standard arrangement and three an operator's drags make of the
    /// fixture, the ones the wide gates were designed on.
    static let scenarios = [
        Scenario(name: "standard", drags: []),
        Scenario(name: "stacked: photos under notes, forge beside them", drags: designed + [
            Drag(isGroup: false, id: "atlas/home/photos", dx: -1280, dy: 900),
            Drag(isGroup: true, id: "atlas/dev", dx: 1280, dy: 520),
        ]),
        Scenario(name: "shuffled: shop on top, home at the bottom", drags: designed + [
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
    /// their top or bottom edge, one app's two lines among them; two bends
    /// the same way that become one; a bend kept from being steep; and a
    /// line whose level run would graze a panel's edge but for its
    /// clearance. Those in atlas start from the places the scenarios
    /// were designed on (`designed`).
    static let rarer = [
        Scenario(name: "notes flush against photos", drags: designed + [
            Drag(isGroup: false, id: "atlas/home/photos", dx: -140, dy: 0),
        ]),
        Scenario(name: "wiki flush against renderer", drags: [
            Drag(isGroup: false, id: "borealis/lab/renderer", dx: -140, dy: 0),
        ]),
        Scenario(name: "photos flush against notes: two lines leave one edge", drags: designed + [
            Drag(isGroup: false, id: "atlas/home/notes", dx: 2420, dy: 0),
        ]),
        Scenario(name: "shuffled, photos 360 higher: two bends become one", drags: scenarios[2].drags + [
            Drag(isGroup: false, id: "atlas/home/photos", dx: 0, dy: -360),
        ]),
        Scenario(name: "notes 120 right and 120 higher: a steep bend costs more", drags: designed + [
            Drag(isGroup: false, id: "atlas/home/notes", dx: 120, dy: -120),
        ]),
        Scenario(name: "dev 1300 right and 160 lower: worker's line keeps its clearance from forge", drags: designed + [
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
        // FarCast's own groups and apps have no place to drag.
        let groups = world.instances.flatMap(\.groups).filter { !$0.isSystem }
        let movers = groups.map { (true, $0.id) } + groups.flatMap(\.apps).map { (false, $0.id) }
        // Panels or groups on each other, which `hasConflicts` refuses
        // first, told without a layout.
        func overlaps(_ arrangement: Arrangement) -> Bool {
            var panels: [CGRect] = []
            for instance in world.instances {
                var frames: [CGRect] = []
                for group in instance.groups where !group.isSystem {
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
    /// its end. Shrike's watch and the storage lines have no route: FarCast's
    /// components have no place on the map.
    static func wall(_ world: World, _ index: WorldIndex, _ geometry: WorldGeometry, _ routes: [String: Route]) -> [String] {
        var problems: [String] = []
        for connection in world.connections {
            if connection.kind == .storage || connection.kind == .watch {
                if routes[connection.id] != nil { problems.append("\(connection.id) is drawn, but storage and watch lines are not") }
                continue
            }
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
