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
        geometry = WorldGeometry(world: world, index: index, arrangement: .standard(for: world), metrics: .reference)
    }

    typealias Cell = Arrangement.Cell

    /// The viewports the map is laid out for in these tests: an iPhone
    /// upright and on its side, a Mac window, and the reference size.
    static let viewports = [
        CGSize(width: 402, height: 874), CGSize(width: 874, height: 402), CGSize(width: 1440, height: 900), CGSize(width: 1120, height: 740),
    ]

    @Test("every application and group has a place, FarCast's components none, and every instance a territory")
    func everythingIsPlaced() {
        let system = world.instances.flatMap(\.groups).filter(\.isSystem)
        #expect(system.count == 2)
        #expect(Set(geometry.apps.keys) == Set(index.apps.keys).subtracting(system.flatMap(\.apps).map(\.id)))
        #expect(Set(geometry.groups.keys) == Set(index.groups.keys).subtracting(system.map(\.id)))
        #expect(Set(geometry.territories.keys) == Set(index.instances.keys))
        #expect(Set(geometry.grids.keys) == Set(index.instances.keys))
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
            let y0 = frame.minY + geometry.metrics.territoryInset.top, y1 = frame.maxY - geometry.metrics.gateFoot
            #expect(territory.header.maxY == y0)
            #expect(territory.inGate == WorldGeometry.Gate(x: frame.minX, y0: y0, y1: y1))
            #expect(territory.outGate == WorldGeometry.Gate(x: frame.maxX, y0: y0, y1: y1))
            #expect(territory.outGate.top == CGPoint(x: frame.maxX, y: y0))
        }
    }

    @Test("a gate's band grows with its instance: a row more, a pitch longer")
    func gatesGrow() {
        var arrangement = Arrangement.standard(for: world)
        arrangement.appOffsets["borealis/lab/renderer", default: .zero].row += 1
        let grown = WorldGeometry(world: world, index: index, arrangement: arrangement, metrics: .reference)
        let before = geometry.territories["borealis"]!, after = grown.territories["borealis"]!
        // lab is borealis's one row, so the whole row's pitch.
        let pitch = geometry.metrics.pitch.height
        #expect(abs(after.frame.maxY - before.frame.maxY - pitch) < 1e-9)
        #expect(after.outGate.y0 == before.outGate.y0 && after.inGate.y0 == before.inGate.y0)
        #expect(abs(after.outGate.y1 - before.outGate.y1 - pitch) < 1e-9 && abs(after.inGate.y1 - before.inGate.y1 - pitch) < 1e-9)
    }

    @Test("the arrangement moves a group's apps with it, by whole cells, and survives coding as cells")
    func moving() throws {
        var arrangement = Arrangement.standard(for: world)
        let before = geometry.apps["atlas/home/photos"]!
        arrangement.groupOrigins["atlas/home", default: .zero].col -= 1
        let moved = WorldGeometry(world: world, index: index, arrangement: arrangement, metrics: .reference)
        let step = geometry.metrics.pitch.width
        #expect(Self.close(moved.apps["atlas/home/photos"]!, before.offsetBy(dx: -step, dy: 0)))
        #expect(Self.close(moved.apps["atlas/home/notes"]!, geometry.apps["atlas/home/notes"]!.offsetBy(dx: -step, dy: 0)))

        let data = try JSONEncoder().encode(arrangement)
        let decoded = try JSONDecoder().decode(Arrangement.self, from: data)
        #expect(decoded == arrangement)
        let json = try #require(try JSONSerialization.jsonObject(with: data) as? [String: [String: [String: Int]]])
        #expect(json["groupOrigins"]?["atlas/home"] == ["col": -1, "row": 0])
        #expect(json["appOffsets"]?["atlas/home/photos"] == ["col": 1, "row": 0])
    }

    func disjoint(_ rects: [CGRect]) -> Bool {
        for (i, a) in rects.enumerated() {
            for b in rects[(i + 1)...] where a.intersects(b) { return false }
        }
        return true
    }

    /// Whether two rects are the same but for the last bits of their
    /// numbers: a cell's place is its grid's origin plus whole pitches.
    static func close(_ a: CGRect, _ b: CGRect) -> Bool {
        abs(a.minX - b.minX) < 1e-9 && abs(a.minY - b.minY) < 1e-9 && abs(a.width - b.width) < 1e-9 && abs(a.height - b.height) < 1e-9
    }

    @Test("a saved arrangement keeps its places, puts what is new in free cells, and keeps what is gone")
    func completing() {
        let standard = Arrangement.standard(for: world)
        var saved = standard
        // Since the save: a new group, a new app in an old group, and a group
        // the world no longer has.
        saved.groupOrigins["atlas/dev"] = nil
        saved.appOffsets["atlas/dev/forge"] = nil
        saved.appOffsets["atlas/home/photos"] = nil
        saved.groupOrigins["gone/group"] = Cell(col: 1, row: 1)

        let completed = saved.completed(for: world, from: standard)
        #expect(completed.groupOrigins["atlas/home"] == standard.groupOrigins["atlas/home"])
        #expect(completed.groupOrigins["gone/group"] == Cell(col: 1, row: 1))
        let applications = world.instances.flatMap(\.groups).filter { !$0.isSystem }.flatMap(\.apps)
        #expect(applications.allSatisfy { completed.appOffsets[$0.id] != nil })
        // dev, new, goes below atlas's groups at their left edge.
        #expect(completed.groupOrigins["atlas/dev"] == Cell(col: 0, row: 2))

        let placed = WorldGeometry(world: world, index: index, arrangement: completed, metrics: .reference)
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

    @Test("the standard arrangement is the fixture's cells: home's notes and photos and dev's forge on atlas's first row, shop's three apps on its second, and lab's two on borealis's first")
    func standardCells() {
        let standard = Arrangement.standard(for: world)
        #expect(Arrangement.across == 3)
        #expect(standard.groupOrigins["atlas/home"] == Cell(col: 0, row: 0))
        #expect(standard.groupOrigins["atlas/dev"] == Cell(col: 2, row: 0))
        #expect(standard.groupOrigins["atlas/shop"] == Cell(col: 0, row: 1))
        #expect(standard.groupOrigins["borealis/lab"] == Cell(col: 0, row: 0))
        let offsets: [String: Cell] = [
            "atlas/home/notes": Cell(col: 0, row: 0), "atlas/home/photos": Cell(col: 1, row: 0),
            "atlas/dev/forge": Cell(col: 0, row: 0),
            "atlas/shop/web": Cell(col: 0, row: 0), "atlas/shop/api": Cell(col: 1, row: 0), "atlas/shop/worker": Cell(col: 2, row: 0),
            "borealis/lab/wiki": Cell(col: 0, row: 0), "borealis/lab/renderer": Cell(col: 1, row: 0),
        ]
        for (app, cell) in offsets { #expect(standard.appOffsets[app] == cell, "\(app)") }
        #expect(standard.appOffsets.count == offsets.count)
        // Each instance's room key holds its grid's first cell, where its
        // first group stands.
        #expect(standard.groupOrigins[Arrangement.roomKey("atlas")] == Cell(col: 0, row: 0))
        #expect(standard.groupOrigins[Arrangement.roomKey("borealis")] == Cell(col: 0, row: 0))
    }

    @Test("instances stack in the world's order: each wall stands an instance gap below the band before it, its wall and its hosts")
    func stacking() throws {
        for viewport in Self.viewports {
            let metrics = MapMetrics(viewport: viewport)
            let placed = WorldGeometry(world: world, index: index, arrangement: .standard(for: world), metrics: metrics)
            let atlas = try #require(placed.territories["atlas"]?.frame), borealis = try #require(placed.territories["borealis"]?.frame)
            let band = world.hosts.filter { $0.instanceID == "atlas" }.compactMap { placed.hosts[$0.id] }.reduce(atlas) { $0.union($1) }
            #expect(atlas.minY == 0, "\(viewport)")
            #expect(abs(borealis.minY - band.maxY - metrics.instanceGap) < 1e-9, "\(viewport)")
            // The grids stand where their walls' tops say.
            let grid = try #require(placed.grids["borealis"])
            #expect(abs(grid.origin.y - (borealis.minY + metrics.territoryInset.top + metrics.groupInset.top)) < 1e-9, "\(viewport)")
            #expect(abs(grid.origin.x - (metrics.territoryInset.side + metrics.groupInset.side)) < 1e-9, "\(viewport)")
        }
    }

    @Test("an instance with more hosts than its wall holds pushes the next instance down by exactly the overflow, whatever order the connections come in")
    func stackingHosts() throws {
        var world = self.world
        for n in 0..<8 {
            world.hosts.append(Host(id: "x\(n)", name: "x\(n).example.test", instanceID: "atlas", note: "illustrative"))
            world.connections.append(Connection(
                id: "xe\(n)", from: .app("atlas/shop/worker"), to: .host("x\(n)"), kind: .egress, evidence: .planned, label: ""
            ))
        }
        let arrangement = Arrangement.standard(for: world)
        #expect(!arrangement.hasConflicts(for: world))
        let plain = WorldGeometry(world: self.world, index: index, arrangement: arrangement, metrics: .reference)
        let crowded = WorldGeometry(world: world, index: WorldIndex(world), arrangement: arrangement, metrics: .reference)
        let atlas = try #require(crowded.territories["atlas"]?.frame)
        let hosts = world.hosts.filter { $0.instanceID == "atlas" }.compactMap { crowded.hosts[$0.id] }
        let lowest = try #require(hosts.map(\.maxY).max())
        // The hosts reach below the wall: the overflow.
        #expect(lowest > atlas.maxY)
        #expect(atlas == plain.territories["atlas"]?.frame)
        let before = try #require(plain.territories["borealis"]?.frame), after = try #require(crowded.territories["borealis"]?.frame)
        #expect(abs(after.minY - before.minY - (lowest - atlas.maxY)) < 1e-9)
        #expect(abs(after.minY - lowest - crowded.metrics.instanceGap) < 1e-9)
        #expect(after.size == before.size)
        // borealis's apps keep their cells: they move with its grid.
        let dy = after.minY - before.minY
        #expect(crowded.apps["borealis/lab/wiki"] == plain.apps["borealis/lab/wiki"]?.offsetBy(dx: 0, dy: dy))
        var reversed = world
        reversed.connections.reverse()
        #expect(WorldGeometry(world: reversed, index: WorldIndex(reversed), arrangement: arrangement, metrics: .reference) == crowded)
    }

    @Test("a later instance's group above its grid's first row is a conflict, and completing moves it down to that row; in the first instance, and at a negative column anywhere, it is none, and the wall grows up or left by a pitch")
    func negativeCells() throws {
        let standard = Arrangement.standard(for: world)
        let metrics = MapMetrics.reference
        // borealis's lab a row up: into atlas's rows.
        var up = standard
        up.groupOrigins["borealis/lab"] = Cell(col: 0, row: -1)
        #expect(up.hasConflicts(for: world))
        let completed = up.completed(for: world, from: standard)
        #expect(completed.groupOrigins["borealis/lab"] == Cell(col: 0, row: 0))
        #expect(!completed.hasConflicts(for: world))
        // atlas's home a row up and shop a column left; borealis's lab a
        // column left.
        var free = standard
        free.groupOrigins["atlas/home"] = Cell(col: 0, row: -1)
        free.groupOrigins["atlas/shop"] = Cell(col: -1, row: 1)
        free.groupOrigins["borealis/lab"] = Cell(col: -1, row: 0)
        #expect(!free.hasConflicts(for: world))
        #expect(free.completed(for: world, from: standard) == free)
        let before = WorldGeometry(world: world, index: index, arrangement: standard, metrics: metrics)
        let after = WorldGeometry(world: world, index: index, arrangement: free, metrics: metrics)
        // Atlas's wall grows up a row's pitch and left a column's.
        let atlas = try #require(before.territories["atlas"]?.frame), grown = try #require(after.territories["atlas"]?.frame)
        #expect(abs(atlas.minY - grown.minY - metrics.pitch.height) < 1e-9 && abs(grown.maxY - atlas.maxY) < 1e-9)
        #expect(abs(atlas.minX - grown.minX - metrics.pitch.width) < 1e-9 && abs(grown.maxX - atlas.maxX) < 1e-9)
        // Borealis's one group moves its whole wall left a column's pitch.
        let lab = try #require(before.territories["borealis"]?.frame), moved = try #require(after.territories["borealis"]?.frame)
        #expect(abs(lab.minX - moved.minX - metrics.pitch.width) < 1e-9 && abs(lab.maxX - moved.maxX - metrics.pitch.width) < 1e-9)
        // The grids stay; the cells say where on them.
        #expect(after.grids["atlas"] == before.grids["atlas"])
        #expect(after.apps["atlas/home/notes"] == before.grids["atlas"]?.rect(Cell(col: 0, row: -1)))
    }

    @Test("the reference sizes, field by field: a 1120 × 740 viewport, so a unit is a world unit and the spacing is its share of 740")
    func referenceMetrics() {
        let m = MapMetrics.reference
        let u: CGFloat = 740
        // Name, value, and the size it is: a share of u, or so many units
        // of the map's first, fixed sizes, a unit here being 1. The last
        // three are the planner's numbers that carry no unit.
        let table: [(name: String, value: CGFloat, expected: CGFloat)] = [
            ("panel.width", m.panel.width, 1120), ("panel.height", m.panel.height, 740),
            ("u", m.u, u), ("unit", m.unit, 1),
            ("cellGap", m.cellGap, 0.26 * u),
            ("groupInset.top", m.groupInset.top, 0.14 * u), ("groupInset.side", m.groupInset.side, 0.06 * u),
            ("groupInset.bottom", m.groupInset.bottom, 0.06 * u),
            ("territoryInset.top", m.territoryInset.top, 0.34 * u), ("territoryInset.side", m.territoryInset.side, 0.20 * u),
            ("territoryInset.bottom", m.territoryInset.bottom, 0.20 * u),
            ("instanceGap", m.instanceGap, u),
            ("host.width", m.host.width, 820), ("host.height", m.host.height, 150),
            ("hostOffset", m.hostOffset, 420), ("hostGap", m.hostGap, 70),
            ("device.width", m.device.width, 1000), ("device.height", m.device.height, 220),
            ("deviceOffset", m.deviceOffset, 640), ("deviceGap", m.deviceGap, 120),
            ("lineSpread", m.lineSpread, 70),
            ("gateArrival", m.gateArrival, 120),
            ("slotEnd", m.slotEnd, 110),
            ("lineClearance", m.lineClearance, 0.025 * u),
            ("streetHeight", m.streetHeight, 0.10 * u),
            ("borderClearance", m.borderClearance, 0.025 * u),
            ("gapClearance", m.gapClearance, 0.01 * u),
            ("lane", m.lane, 100),
            ("leastBend", m.leastBend, 40), ("widestBend", m.widestBend, 480),
            ("gateFoot", m.gateFoot, 60),
            ("levelRun", m.levelRun, 40),
            ("sideExit", m.sideExit, 120),
            // 0.8 × min(1120 / (3 × 1120 + 1.04 × 740), 740 / (2 × 740 + 740)).
            ("labelScale", m.labelScale, 0.8 * 1120 / 4129.6),
            ("sharedEnd", m.sharedEnd, 260),
            ("hostLabelGap", m.hostLabelGap, 40),
            ("runSwitch", m.runSwitch, 240), ("runReach", m.runReach, 120),
            ("labelPad", m.labelPad, 20),
            ("bendSlope", MapMetrics.bendSlope, 3), ("lookAhead", CGFloat(MapMetrics.lookAhead), 3),
            ("overPanelCost", MapMetrics.overPanelCost, 4),
        ]
        for row in table {
            #expect(abs(row.value - row.expected) < 1e-9, "\(row.name): \(row.value), not \(row.expected)")
        }
        // Those that follow from others: the pitch, the slots, a host's and
        // a device's spread.
        #expect(m.pitch == CGSize(width: 1120 + 0.26 * u, height: 740 + 0.26 * u))
        #expect(m.slotFirst == 220 && m.slotPitch == 340)
        #expect(m.hostArrivals == 110 && m.deviceExits == 160)
        #expect(abs(m.labelScale - 0.217) < 0.0005)
        // Every stored size is in the table, so a size added is a row added.
        let stored = Set(Mirror(reflecting: m).children.compactMap(\.label))
        let named = Set(table.map { String($0.name.split(separator: ".")[0]) })
        #expect(stored == named.subtracting(["bendSlope", "lookAhead", "overPanelCost"]), "\(stored.symmetricDifference(named))")
        #expect(stored.count == 32)
    }

    @Test("on an iPhone upright the spacing is its share of 402, and turned on its side it is the same: only the panel's shape changes")
    func phoneMetrics() {
        let upright = MapMetrics(viewport: CGSize(width: 402, height: 874))
        let table: [(name: String, value: CGFloat, expected: CGFloat)] = [
            ("cellGap", upright.cellGap, 104.52),
            ("groupInset.top", upright.groupInset.top, 56.28), ("groupInset.side", upright.groupInset.side, 24.12),
            ("groupInset.bottom", upright.groupInset.bottom, 24.12),
            ("territoryInset.top", upright.territoryInset.top, 136.68), ("territoryInset.side", upright.territoryInset.side, 80.4),
            ("territoryInset.bottom", upright.territoryInset.bottom, 80.4),
            ("instanceGap", upright.instanceGap, 402),
            // 820 and 150 units, a unit 402 / 740.
            ("host.width", upright.host.width, 820 * 402 / 740), ("host.height", upright.host.height, 150 * 402 / 740),
            ("lineClearance", upright.lineClearance, 10.05), ("streetHeight", upright.streetHeight, 40.2),
            // 0.8 × 402 / (3 × 402 + 1.04 × 402): a three-cell row is wider,
            // for its height, than a two-row instance is tall.
            ("labelScale", upright.labelScale, 0.8 * 402 / 1624.08),
        ]
        for row in table {
            #expect(abs(row.value - row.expected) < 1e-9, "\(row.name): \(row.value), not \(row.expected)")
        }
        #expect(abs(upright.host.width - 445.46) < 0.005 && abs(upright.host.height - 81.49) < 0.005)
        #expect(abs(upright.labelScale - 0.19802) < 0.00001)
        #expect(upright.panel == CGSize(width: 402, height: 874))
        let turned = MapMetrics(viewport: CGSize(width: 874, height: 402))
        #expect(turned.panel == CGSize(width: 874, height: 402))
        #expect(turned.u == upright.u && turned.unit == upright.unit)
        #expect(turned.cellGap == upright.cellGap && turned.groupInset == upright.groupInset)
        #expect(turned.territoryInset == upright.territoryInset && turned.instanceGap == upright.instanceGap)
        #expect(turned.host == upright.host && turned.device == upright.device)
        #expect(turned.lineClearance == upright.lineClearance && turned.streetHeight == upright.streetHeight)
        #expect(turned.borderClearance == upright.borderClearance && turned.gapClearance == upright.gapClearance)
    }

    @Test("on an upright iPhone's sizes every panel is 402 × 874, and atlas's notes stands 0.20u + 0.06u in and 0.34u + 0.14u down")
    func phonePanels() throws {
        let metrics = MapMetrics(viewport: CGSize(width: 402, height: 874))
        let placed = WorldGeometry(world: world, index: index, arrangement: .standard(for: world), metrics: metrics)
        for rect in placed.apps.values { #expect(rect.size == CGSize(width: 402, height: 874)) }
        let notes = try #require(placed.apps["atlas/home/notes"])
        #expect(abs(notes.minX - 104.52) < 1e-9 && abs(notes.minY - 192.96) < 1e-9, "\(notes)")
    }

    @Test("one store, two sizes: the same arrangement laid out for an upright iPhone and a Mac window has no conflict in either and the same cells")
    func twoSizes() throws {
        var arrangement = Arrangement.standard(for: world)
        arrangement.groupOrigins["atlas/dev"] = Cell(col: 3, row: 0)
        arrangement.appOffsets["borealis/lab/renderer"] = Cell(col: 0, row: 1)
        #expect(!arrangement.hasConflicts(for: world))
        for viewport in [CGSize(width: 402, height: 874), CGSize(width: 1440, height: 900)] {
            let placed = WorldGeometry(world: world, index: index, arrangement: arrangement, metrics: MapMetrics(viewport: viewport))
            #expect(disjoint(Array(placed.apps.values)), "\(viewport)")
            #expect(disjoint(placed.groups.values.map(\.frame)), "\(viewport)")
            #expect(disjoint(placed.territories.values.map(\.frame)), "\(viewport)")
            // Each app on its cell of its instance's grid.
            for instance in world.instances {
                let grid = try #require(placed.grids[instance.id])
                for group in instance.groups where !group.isSystem {
                    let origin = try #require(arrangement.groupOrigins[group.id])
                    for app in group.apps {
                        let cell = origin + (arrangement.appOffsets[app.id] ?? .zero)
                        #expect(placed.apps[app.id] == grid.rect(cell), "\(viewport) \(app.id)")
                        #expect(grid.cell(nearest: grid.rect(cell).origin) == cell, "\(viewport) \(app.id)")
                    }
                }
            }
        }
    }

    @Test("a dragged group and app land on whole cells: a corner half a pitch off lands on the nearer, and one a pitch left of the grid on column -1")
    func landingOnCells() {
        let metrics = MapMetrics(viewport: CGSize(width: 402, height: 874))
        let grid = WorldGeometry.Grid(origin: CGPoint(x: 104.52, y: 192.96), pitch: metrics.pitch, panel: metrics.panel)
        let half = CGSize(width: metrics.pitch.width / 2, height: metrics.pitch.height / 2)
        let one = grid.rect(Cell(col: 1, row: 1)).origin
        let epsilon: CGFloat = 1e-6
        #expect(grid.cell(nearest: CGPoint(x: one.x - half.width + epsilon, y: one.y - half.height + epsilon)) == Cell(col: 1, row: 1))
        #expect(grid.cell(nearest: CGPoint(x: one.x - half.width - epsilon, y: one.y - half.height - epsilon)) == Cell(col: 0, row: 0))
        #expect(grid.cell(nearest: CGPoint(x: one.x + half.width - epsilon, y: one.y)) == Cell(col: 1, row: 1))
        #expect(grid.cell(nearest: CGPoint(x: one.x + half.width + epsilon, y: one.y)) == Cell(col: 2, row: 1))
        #expect(grid.cell(nearest: CGPoint(x: grid.origin.x - metrics.pitch.width, y: grid.origin.y - metrics.pitch.height)) == Cell(col: -1, row: -1))
        #expect(grid.cell(nearest: CGPoint(x: CGFloat.nan, y: .infinity)) == Cell(col: 0, row: 0))
    }

    @Test("without FarCast's group the standard arrangement is atlas 3W + 1.04u by 2H + u, borealis 2W + 0.78u by H + 0.74u, their bands u apart")
    func standardSizes() throws {
        for viewport in Self.viewports {
            let metrics = MapMetrics(viewport: viewport)
            let w = viewport.width, h = viewport.height, u = metrics.u
            let placed = WorldGeometry(world: world, index: index, arrangement: .standard(for: world), metrics: metrics)
            let atlas = try #require(placed.territories["atlas"]?.frame)
            let borealis = try #require(placed.territories["borealis"]?.frame)
            // Atlas: three cells and two gaps, two group sides and two wall
            // sides across; two rows and a gap, a group's top and bottom and
            // a wall's top and bottom down. Borealis: two cells and a gap,
            // and the same insets, across; one row down.
            #expect(abs(atlas.width - (3 * w + 2 * 0.26 * u + 2 * 0.06 * u + 2 * 0.20 * u)) < 1e-9, "\(viewport)")
            #expect(abs(atlas.width - (3 * w + 1.04 * u)) < 1e-9, "\(viewport)")
            #expect(abs(atlas.height - (2 * h + 0.26 * u + 0.20 * u + 0.54 * u)) < 1e-9, "\(viewport)")
            #expect(abs(atlas.height - (2 * h + u)) < 1e-9, "\(viewport)")
            #expect(abs(borealis.width - (2 * w + 0.78 * u)) < 1e-9, "\(viewport)")
            #expect(abs(borealis.height - (h + 0.74 * u)) < 1e-9, "\(viewport)")
            #expect(atlas.origin == .zero && borealis.minX == 0, "\(viewport)")
            let band = world.hosts.filter { $0.instanceID == "atlas" }.compactMap { placed.hosts[$0.id] }.reduce(atlas) { $0.union($1) }
            #expect(abs(borealis.minY - band.maxY - u) < 1e-9, "\(viewport)")
            if viewport == CGSize(width: 402, height: 874) {
                #expect(abs(atlas.width - 1624.08) < 1e-9 && abs(atlas.height - 2150) < 1e-9)
                #expect(abs(borealis.width - 1117.56) < 1e-9 && abs(borealis.height - 1171.48) < 1e-9)
            }
        }
    }

    /// An instance as listed and not read yet: FarCast's group alone.
    static func listed(_ name: String) -> Instance {
        .notYetRead(InstanceListing(name: name, status: .running, cloudLogging: .unverified, recordedLimitCents: 5000))
    }

    @Test("an instance with no applications keeps a room of one cell: W + 0.52u by H + 0.74u, both gates, at its grid's first cell, or its saved system group's cell")
    func room() throws {
        let m = MapMetrics.reference
        let w = m.panel.width, h = m.panel.height
        let wallSize = CGSize(width: w + 2 * m.groupInset.side + 2 * m.territoryInset.side, height: h + m.groupInset.top + m.groupInset.bottom + m.territoryInset.top + m.territoryInset.bottom)
        #expect(abs(wallSize.width - (w + 0.52 * m.u)) < 1e-9 && abs(wallSize.height - (h + 0.74 * m.u)) < 1e-9)
        func roomRect(_ grid: WorldGeometry.Grid, _ cell: Cell) -> CGRect {
            let panel = grid.rect(cell)
            return CGRect(x: panel.minX - m.groupInset.side, y: panel.minY - m.groupInset.top, width: w + 2 * m.groupInset.side, height: h + m.groupInset.top + m.groupInset.bottom)
        }
        // Alone.
        let alone = World(instances: [Self.listed("vega")])
        let placed = WorldGeometry(world: alone, index: WorldIndex(alone), arrangement: .standard(for: alone), metrics: m)
        let wall = try #require(placed.territories["vega"])
        #expect(wall.frame == CGRect(origin: .zero, size: wallSize))
        let grid = try #require(placed.grids["vega"])
        #expect(placed.rooms == ["vega": roomRect(grid, .zero)])
        #expect(placed.rooms["vega"]?.origin == CGPoint(x: m.territoryInset.side, y: m.territoryInset.top))
        let y0 = m.territoryInset.top, y1 = wallSize.height - m.gateFoot
        #expect(wall.inGate == WorldGeometry.Gate(x: 0, y0: y0, y1: y1))
        #expect(wall.outGate == WorldGeometry.Gate(x: wallSize.width, y0: y0, y1: y1))
        #expect(placed.apps.isEmpty && placed.groups.isEmpty)
        #expect(placed.bounds == wall.frame)

        // After the fixture's instances: below borealis's band, on its
        // grid's first cell.
        var after = world
        after.instances.append(Self.listed("vega"))
        let standard = Arrangement.standard(for: after)
        let below = WorldGeometry(world: after, index: WorldIndex(after), arrangement: standard, metrics: m)
        let borealis = try #require(below.territories["borealis"]?.frame)
        let vega = try #require(below.territories["vega"]?.frame)
        let band = after.hosts.filter { $0.instanceID == "borealis" }.compactMap { below.hosts[$0.id] }.reduce(borealis) { $0.union($1) }
        #expect(vega == CGRect(x: 0, y: band.maxY + m.instanceGap, width: wallSize.width, height: wallSize.height))
        #expect(standard.groupOrigins[Arrangement.roomKey("vega")] == .zero)
        let vegaGrid = try #require(below.grids["vega"])
        #expect(below.rooms["vega"] == roomRect(vegaGrid, .zero))
        #expect(!standard.hasConflicts(for: after))

        // A saved system group's cell, which completing keeps.
        var saved = Arrangement.standard(for: world)
        saved.groupOrigins[Arrangement.roomKey("vega")] = Cell(col: 2, row: 3)
        let completed = saved.completed(for: after, from: standard)
        #expect(completed.groupOrigins[Arrangement.roomKey("vega")] == Cell(col: 2, row: 3))
        let kept = WorldGeometry(world: after, index: WorldIndex(after), arrangement: completed, metrics: m)
        let keptGrid = try #require(kept.grids["vega"])
        let keptRoom = roomRect(keptGrid, Cell(col: 2, row: 3))
        #expect(kept.rooms["vega"] == keptRoom)
        let t = m.territoryInset
        #expect(kept.territories["vega"]?.frame == CGRect(
            x: keptRoom.minX - t.side, y: keptRoom.minY - t.top, width: keptRoom.width + 2 * t.side, height: keptRoom.height + t.top + t.bottom
        ))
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

    @Test("a room that gains applications grows where it stood: its band's top stays, its first group stands on the room's cell, and only the instances below move, once")
    func roomGrows() throws {
        func layout(_ world: World, _ arrangement: Arrangement) -> WorldGeometry {
            WorldGeometry(world: world, index: WorldIndex(world), arrangement: arrangement, metrics: .reference)
        }
        // Two rooms, the first grows; three rooms, the middle one grows;
        // two rooms, the second, its room saved a cell right and a row
        // lower, grows.
        for (names, growing, moved) in [(["vega", "lyra"], 0, Cell.zero), (["vega", "lyra", "deneb"], 1, .zero), (["vega", "lyra"], 1, Cell(col: 1, row: 1))] {
            let rooms = World(instances: names.map(Self.listed))
            var saved = Arrangement.standard(for: rooms)
            let name = names[growing]
            saved.groupOrigins[Arrangement.roomKey(name), default: .zero] = saved.groupOrigins[Arrangement.roomKey(name), default: .zero] + moved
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
                #expect(Self.close(now, was.offsetBy(dx: 0, dy: k < growing ? 0 : growth)), "\(names) \(other)")
            }
            #expect(after.territories.values.map(\.frame).sorted { $0.minY < $1.minY }.map(\.minY) == names.compactMap { after.territories[$0]?.frame.minY })
            #expect(!completed.hasConflicts(for: grown), "\(names) \(name)")
        }
    }

    @Test("a saved arrangement keeps every application on the cell it was dragged to; the wall closes in on them; FarCast's old entries stay, inert")
    func operatorsAtlas() throws {
        let saved = Layouts.operatorAtlas(world)
        let completed = saved.completed(for: world, from: .standard(for: world))
        let metrics = MapMetrics.reference
        let placed = WorldGeometry(world: world, index: index, arrangement: completed, metrics: metrics)
        let grid = try #require(placed.grids["atlas"])
        for (app, cell) in Layouts.operatorCells where !app.hasPrefix("atlas/farcast-system/") {
            #expect(placed.apps[app] == grid.rect(cell), "\(app)")
        }
        // The content is columns 1 to 3 and rows 0 to 4: the wall closes in
        // from the left, a column's pitch in from where column 0 would put
        // it.
        let atlas = try #require(placed.territories["atlas"]?.frame)
        let corner = grid.rect(Cell(col: 1, row: 0)).origin
        let g = metrics.groupInset, t = metrics.territoryInset
        let expected = CGRect(
            x: corner.x - g.side - t.side, y: corner.y - g.top - t.top,
            width: 3 * metrics.panel.width + 2 * metrics.cellGap + 2 * g.side + 2 * t.side,
            height: 5 * metrics.panel.height + 4 * metrics.cellGap + g.top + g.bottom + t.top + t.bottom
        )
        #expect(atlas == expected)
        #expect(atlas.minX == metrics.pitch.width && atlas.minY == 0)
        // FarCast's entries stay in the arrangement and place nothing.
        for (app, cell) in Layouts.operatorCells where app.hasPrefix("atlas/farcast-system/") {
            #expect(completed.appOffsets[app] == cell, "\(app)")
            #expect(placed.apps[app] == nil)
        }
        #expect(completed.groupOrigins[Arrangement.roomKey("atlas")] == .zero)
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
            #expect(route.segments.last?.end == plan.start && plan.start.x == gate.x + geometry.metrics.gateArrival, "\(connection.id)")
        }
    }

    @Test("a point is anchored in what it lies in, the open sheet first, then an app, then a wall, then the world's bounds, and found again at its fractions of that rect, on this map and on one laid out at another size; where the rect is gone, at those fractions of the world's bounds")
    func anchoring() throws {
        func at(_ rect: CGRect, _ x: CGFloat, _ y: CGFloat) -> CGPoint {
            CGPoint(x: rect.minX + x * rect.width, y: rect.minY + y * rect.height)
        }
        func near(_ a: CGPoint, _ b: CGPoint) -> Bool { abs(a.x - b.x) < 1e-9 && abs(a.y - b.y) < 1e-9 }
        func fractions(_ anchor: MapAnchor) -> CGPoint {
            switch anchor {
            case .sheet(let at), .app(_, let at), .territory(_, let at), .world(let at): at
            }
        }
        let photos = try #require(geometry.apps["atlas/home/photos"])
        let shop = try #require(geometry.groups["atlas/shop"]).frame
        let atlas = try #require(geometry.territories["atlas"]).frame

        // In photos's panel.
        let inPhotos = at(photos, 0.3, 0.6)
        let app = geometry.anchor(at: inPhotos, sheet: nil)
        #expect({ if case .app("atlas/home/photos", _) = app { true } else { false } }(), "\(app)")
        #expect(near(fractions(app), CGPoint(x: 0.3, y: 0.6)))
        #expect(near(geometry.point(for: app, sheet: nil), inPhotos))
        // In atlas's wall, in the street under photos, in no panel.
        let inStreet = CGPoint(x: photos.midX, y: (photos.maxY + shop.minY) / 2)
        let wall = geometry.anchor(at: inStreet, sheet: nil)
        #expect({ if case .territory("atlas", _) = wall { true } else { false } }(), "\(wall)")
        #expect(near(fractions(wall), CGPoint(x: (inStreet.x - atlas.minX) / atlas.width, y: (inStreet.y - atlas.minY) / atlas.height)))
        #expect(near(geometry.point(for: wall, sheet: nil), inStreet))
        // Left of every wall, in the corridor.
        let outside = CGPoint(x: atlas.minX - 10, y: atlas.midY)
        let world = geometry.anchor(at: outside, sheet: nil)
        #expect({ if case .world = world { true } else { false } }(), "\(world)")
        #expect(near(geometry.point(for: world, sheet: nil), outside))
        // The sheet first, over the app under it.
        let sheet = CGRect(x: photos.minX - 200, y: photos.minY - 300, width: 1240, height: 1600)
        let onSheet = geometry.anchor(at: inPhotos, sheet: (frame: sheet, point: at(sheet, 0.25, 0.5)))
        #expect({ if case .sheet = onSheet { true } else { false } }(), "\(onSheet)")
        #expect(near(fractions(onSheet), CGPoint(x: 0.25, y: 0.5)))
        #expect(near(geometry.point(for: onSheet, sheet: sheet), at(sheet, 0.25, 0.5)))

        // On the map laid out for an upright phone: at the same fractions of
        // the same rects there.
        let phone = WorldGeometry(world: self.world, index: index, arrangement: .standard(for: self.world), metrics: MapMetrics(viewport: CGSize(width: 402, height: 874)))
        let phonePhotos = try #require(phone.apps["atlas/home/photos"]), phoneAtlas = try #require(phone.territories["atlas"]).frame
        #expect(phonePhotos.size == CGSize(width: 402, height: 874))
        #expect(near(phone.point(for: app, sheet: nil), at(phonePhotos, 0.3, 0.6)))
        #expect(near(phone.point(for: wall, sheet: nil), at(phoneAtlas, fractions(wall).x, fractions(wall).y)))
        #expect(near(phone.point(for: world, sheet: nil), at(phone.bounds, fractions(world).x, fractions(world).y)))

        // Gone: the same fractions of the world's bounds.
        let f = CGPoint(x: 0.3, y: 0.6)
        for gone in [MapAnchor.app("atlas/home/gone", f), .territory("gone", f), .sheet(f)] {
            #expect(near(geometry.point(for: gone, sheet: nil), at(geometry.bounds, 0.3, 0.6)), "\(gone)")
        }
        // An empty map has no bounds: the origin.
        let empty = World(instances: [])
        let nothing = WorldGeometry(world: empty, index: WorldIndex(empty), arrangement: .standard(for: empty), metrics: .reference)
        #expect(nothing.bounds.isNull)
        #expect(nothing.anchor(at: CGPoint(x: 40, y: 50), sheet: nil) == .world(.zero))
        #expect(nothing.point(for: .world(f), sheet: nil) == .zero)
    }

    @Test("the world's bounds are every rect's least and greatest sides, taken as numbers and joined once: the same rects in any order give the same rect to the last bit; and equal inputs give equal maps, built eight at a time and all kept, whose dictionaries order their rects differently, at every size, in the layouts where joining in that order gave unequal bounds")
    func boundsInOneOrder() throws {
        // Rects laid out at 874 × 402. Joined one at a time the far side is
        // rounded anew at each join, so two orders of the same rects can
        // differ in the last bit; taken as numbers, every order gives the
        // same rect.
        let metrics = MapMetrics(viewport: CGSize(width: 874, height: 402))
        let one = WorldGeometry(world: world, index: index, arrangement: .standard(for: world), metrics: metrics)
        let rects = Array(one.apps.values) + one.groups.values.map(\.frame) + one.territories.values.map(\.frame)
            + Array(one.hosts.values) + Array(one.devices.values)
        let sorted = rects.sorted { ($0.minY, $0.minX, $0.maxY, $0.maxX) < ($1.minY, $1.minX, $1.maxY, $1.maxX) }
        let joined = { (rects: [CGRect]) in rects.reduce(CGRect.null) { $0.union($1) } }
        let orders = [sorted, Array(sorted.reversed()), sorted.enumerated().sorted { ($0.offset % 3, $0.offset) < ($1.offset % 3, $1.offset) }.map(\.element)]
        let bounds = WorldGeometry.bounds(of: sorted)
        for order in orders {
            #expect(WorldGeometry.bounds(of: order) == bounds)
            #expect(abs(joined(order).width - bounds.width) < 1e-9 && abs(joined(order).height - bounds.height) < 1e-9)
        }
        #expect(one.bounds == bounds && bounds.minX == rects.map(\.minX).min() && bounds.maxY == rects.map(\.maxY).max())
        #expect(WorldGeometry.bounds(of: []).isNull && WorldGeometry.bounds(of: [.null]).isNull)

        // Equal maps: each layout's eight geometries, all kept alive, so a
        // dictionary's storage, which seeds its order, differs between them.
        let drags: [(Bool, String, Arrangement.Cell)] = [
            (true, "atlas/home", Arrangement.Cell(col: 0, row: -2)), (true, "atlas/dev", Arrangement.Cell(col: 0, row: -2)),
            (false, "atlas/home/notes", Arrangement.Cell(col: 0, row: -2)), (false, "atlas/dev/forge", Arrangement.Cell(col: 0, row: -2)),
            (true, "atlas/home", Arrangement.Cell(col: 0, row: -1)), (true, "atlas/shop", Arrangement.Cell(col: 0, row: -2)),
        ]
        var built = 0
        for (isGroup, id, by) in drags {
            var arrangement = Arrangement.standard(for: world)
            Layout.Drag(isGroup: isGroup, id: id, by: by).applied(to: &arrangement)
            for viewport in Layout.viewports {
                let metrics = MapMetrics(viewport: viewport)
                let kept = (0..<8).map { _ in WorldGeometry(world: world, index: index, arrangement: arrangement, metrics: metrics) }
                built += kept.count
                #expect(kept.allSatisfy { $0 == kept[0] }, "\(id) by \(by) at \(viewport): \(Set(kept.map { "\($0.bounds)" }))")
            }
        }
        #expect(built == drags.count * Layout.viewports.count * 8)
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
        geometry = WorldGeometry(world: world, index: index, arrangement: .standard(for: world), metrics: .reference)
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
        #expect(plan.start == CGPoint(x: gate.x + geometry.metrics.gateArrival, y: plan.crossing.y))
        // 120 units, and at the reference size a unit is a world unit.
        #expect(geometry.metrics.gateArrival == 120 && geometry.metrics.unit == 1)
        #expect(plan.bends.isEmpty)
        #expect(route.end == .arrow)
        let left = geometry.territories.values.map(\.frame.minX).min()!
        #expect(geometry.corridorX == left - geometry.metrics.levelRun)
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
        #expect(abs(maps.y - cdn.y) >= geometry.metrics.lineSpread)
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
        let geometry = WorldGeometry(world: world, index: index, arrangement: .standard(for: world), metrics: .reference)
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
        let geometry = WorldGeometry(world: world, index: index, arrangement: .standard(for: world), metrics: .reference)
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
        let geometry = WorldGeometry(world: world, index: index, arrangement: .standard(for: world), metrics: .reference)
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
        #expect(!Rules.fits(plans.sorted { $0.crossing.y < $1.crossing.y }.map(\.street), geometry.metrics.lineSpread))
        #expect(Rules.overPanels(world, index, geometry, routes).isEmpty)
    }

    @Test("a group that grew onto a sibling moves below its instance's groups; the others stay")
    func grownGroup() {
        let standard = Arrangement.standard(for: world)
        var saved = standard
        // shop sits below home. Move notes a row down, onto web's cell, as
        // if photos had been added after it: photos lands beside notes, and
        // home grows onto shop.
        saved.appOffsets["atlas/home/photos"] = nil
        saved.appOffsets["atlas/home/notes"] = Arrangement.Cell(col: 0, row: 1)
        let completed = saved.completed(for: world, from: standard)
        #expect(!completed.hasConflicts(for: world))
        #expect(completed.groupOrigins["atlas/dev"] == standard.groupOrigins["atlas/dev"])
        #expect(completed.groupOrigins["atlas/shop"] == standard.groupOrigins["atlas/shop"])
        // Below every group of atlas, at their left edge: shop's row is the
        // last, so home's notes and photos stand on the row after it.
        #expect(completed.groupOrigins["atlas/home"] == Arrangement.Cell(col: 0, row: 1))
        #expect(completed.appOffsets["atlas/home/photos"] == Arrangement.Cell(col: 1, row: 1))
        let placed = WorldGeometry(world: world, index: WorldIndex(world), arrangement: completed, metrics: .reference)
        #expect(placed.groups["atlas/home"]!.frame.minY > placed.groups["atlas/shop"]!.frame.maxY)
        // The room key is the standard's.
        #expect(completed.groupOrigins["atlas/farcast-system"] == standard.groupOrigins["atlas/farcast-system"])
    }

    @Test("a new instance takes its place in the world's order: the others keep their cells, and those after it stand an instance gap below its band, so no two share rows")
    func newInstanceStacks() throws {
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
        #expect(completed.groupOrigins[Arrangement.roomKey("andromeda")] == .zero)
        let placed = WorldGeometry(world: world, index: WorldIndex(world), arrangement: completed, metrics: .reference)
        let andromeda = try #require(placed.territories["andromeda"]?.frame), atlas = try #require(placed.territories["atlas"]?.frame)
        let borealis = try #require(placed.territories["borealis"]?.frame)
        #expect(andromeda.minY == 0 && atlas.minY == andromeda.maxY + placed.metrics.instanceGap)
        #expect(borealis.minY > atlas.maxY)
        #expect(!completed.hasConflicts(for: world))
    }

    @Test("an app that comes back onto a sibling moves to the right of its group")
    func returningApp() {
        let standard = Arrangement.standard(for: world)
        var saved = standard
        saved.appOffsets["atlas/home/photos"] = saved.appOffsets["atlas/home/notes"]
        let completed = saved.completed(for: world, from: standard)
        #expect(!completed.hasConflicts(for: world))
        #expect(completed.appOffsets["atlas/home/notes"] == standard.appOffsets["atlas/home/notes"])
        #expect(completed.appOffsets["atlas/home/photos"] == Arrangement.Cell(col: 1, row: 0))
    }
}

/// The rules every line that crosses a wall keeps, held at every size the
/// map is laid out for, on the standard arrangement, four an operator's drags
/// make of it, and others dragged from those.
@Suite("Lines that cross a wall")
struct WallLineTests {
    @Test("the arrangements are drops the map accepts, the same cells for every size, and each scenario makes what its name says")
    func accepted() throws {
        let world = try Fixtures.world()
        let arrangements = Layout.arrangements
        #expect(arrangements.count > 80, "\(arrangements.count) arrangements")
        for name in Layout.scenarios.map(\.name) { #expect(arrangements.contains { $0.name == name }) }
        for (name, arrangement) in arrangements { #expect(!arrangement.hasConflicts(for: world), "\(name)") }
        #expect(Layout.all.count == arrangements.count * Layout.viewports.count)
        // Some drop takes a group or an app left of its grid's first
        // column, and some above atlas's first row.
        #expect(arrangements.contains { $0.arrangement.groupOrigins.values.contains { $0.col < 0 } || $0.arrangement.appOffsets.values.contains { $0.col < 0 } })
        #expect(arrangements.contains { $0.arrangement.groupOrigins["atlas/home"].map { $0.row < 0 } ?? false })

        for viewport in Layout.viewports {
            func geometry(_ name: String) throws -> WorldGeometry {
                try #require(Layout.named(name).first { $0.geometry.metrics.panel == viewport }).geometry
            }
            func app(_ g: WorldGeometry, _ id: String) throws -> CGRect { try #require(g.apps[id]) }
            func group(_ g: WorldGeometry, _ id: String) throws -> CGRect { try #require(g.groups[id]?.frame) }
            // Photos under notes, forge beside them: dev right of home,
            // beside its rows.
            let stacked = try geometry(Layout.scenarios[1].name)
            let notes = try app(stacked, "atlas/home/notes"), photos = try app(stacked, "atlas/home/photos")
            let beside = try group(stacked, "atlas/dev"), homes = try group(stacked, "atlas/home")
            #expect(photos.minX == notes.minX && photos.minY > notes.maxY, "\(viewport)")
            #expect(beside.minX > homes.maxX && beside.minY < homes.maxY && homes.minY < beside.maxY, "\(viewport)")
            // Shop above atlas's other groups, home below them.
            let shuffled = try geometry(Layout.scenarios[2].name)
            let shop = try group(shuffled, "atlas/shop"), home = try group(shuffled, "atlas/home")
            let dev = try group(shuffled, "atlas/dev")
            #expect(shop.maxY < home.minY && shop.maxY < dev.minY, "\(viewport)")
            #expect(home.maxY > dev.maxY, "\(viewport)")
            // Renderer below wiki.
            let wide = try geometry(Layout.scenarios[3].name)
            let wiki = try app(wide, "borealis/lab/wiki"), renderer = try app(wide, "borealis/lab/renderer")
            #expect(renderer.minX == wiki.minX && renderer.minY > wiki.maxY, "\(viewport)")
            // Dev a cell right: an empty cell between photos and forge.
            let right = try geometry(Layout.scenarios[4].name)
            let forge = try app(right, "atlas/dev/forge"), photosBefore = try app(right, "atlas/home/photos")
            let m = right.metrics
            #expect(abs(forge.minX - photosBefore.maxX - (m.cellGap + m.pitch.width)) < 1e-9, "\(viewport)")
        }
    }

    @Test("every line that crosses a wall crosses its own wall once, level, inside its band, and no other wall")
    func wall() {
        for layout in Layout.all + Layout.rects + Layout.rarer {
            let problems = Rules.wall(layout.world, layout.index, layout.geometry, layout.routes)
            #expect(problems.isEmpty, "\(layout.label): \(problems)")
        }
    }

    @Test("a refused line ends on its wall, inside its band, and goes no further")
    func refused() throws {
        var world = try Fixtures.world()
        for i in world.connections.indices where world.connections[i].crossesWall {
            world.connections[i].evidence = .denied
        }
        let index = WorldIndex(world)
        for viewport in Layout.viewports {
            for scenario in Layout.scenarios {
                let arrangement = scenario.arrangement(world)
                let geometry = WorldGeometry(world: world, index: index, arrangement: arrangement, metrics: MapMetrics(viewport: viewport))
                let routes = Router.routes(world: world, index: index, geometry: geometry)
                for connection in world.connections where connection.crossesWall {
                    let route = try #require(routes[connection.id])
                    let plan = try #require(geometry.plans[connection.id])
                    let territory = try #require(index.instanceID(of: connection).flatMap { geometry.territories[$0] })
                    let gate = plan.isEgress ? territory.outGate : territory.inGate
                    #expect(route.end == .wall)
                    #expect(route.segments.last!.end == plan.crossing, "\(viewport) \(scenario.name) \(connection.id)")
                    #expect(plan.crossing.x == gate.x && gate.y0 <= plan.crossing.y && plan.crossing.y <= gate.y1)
                }
                #expect(Rules.wall(world, index, geometry, routes).isEmpty, "\(viewport) \(scenario.name)")
            }
        }
    }

    @Test("in these layouts no line that crosses a wall runs over a panel that is not one of its ends")
    func overPanels() {
        for layout in Layout.all + Layout.rects + Layout.rarer {
            let over = Rules.overPanels(layout.world, layout.index, layout.geometry, layout.routes)
            #expect(over.isEmpty, "\(layout.label): \(over)")
        }
    }

    @Test("lines through one band cross it a line spread apart, closer only where more share a street than it holds")
    func spacing() {
        var squeezed = Set<String>()
        for layout in Layout.all + Layout.rects + Layout.rarer {
            let spread = layout.geometry.metrics.lineSpread
            for (id, territory) in layout.geometry.territories {
                for isEgress in [true, false] {
                    let gate = isEgress ? territory.outGate : territory.inGate
                    let plans = layout.world.connections.compactMap { connection in
                        layout.geometry.plans[connection.id].flatMap {
                            $0.isEgress == isEgress && layout.index.instanceID(of: connection) == id ? $0 : nil
                        }
                    }.sorted { $0.crossing.y < $1.crossing.y }
                    for plan in plans {
                        #expect(gate.y0 <= plan.crossing.y && plan.crossing.y <= gate.y1, "\(layout.label)")
                    }
                    let gaps = zip(plans, plans.dropFirst()).map { $1.crossing.y - $0.crossing.y }
                    #expect(gaps.allSatisfy { $0 > 0 }, "\(layout.label): \(id) \(gaps)")
                    if gaps.contains(where: { $0 < spread - 1e-6 }) {
                        squeezed.insert(layout.name)
                        #expect(!Rules.fits(plans.map(\.street), spread), "\(layout.label): \(id) \(gaps)")
                    }
                }
            }
        }
        // In the standard arrangement four lines share the street between
        // atlas's rows: more than it holds a line spread apart.
        #expect(squeezed.contains("standard"))
    }

    @Test("in the standard arrangement, at every size, notes's line, photos's two and api's cross atlas's OUT wall as one bundle in the gap between home's and shop's frames, centred, a gap clearance from each border; but where shop's name shuts the gap api's line would climb in; forge's two above them a line spread apart")
    func bundleInTheGap() throws {
        var shut = 0
        for layout in Layout.named("standard") {
            let g = layout.geometry, m = g.metrics
            let home = try #require(g.groups["atlas/home"]?.frame), shop = try #require(g.groups["atlas/shop"]?.frame)
            let y = { (id: String) throws -> CGFloat in try #require(g.plans[id]).crossing.y }
            // Where shop's name shuts the gap between api and worker, api's
            // line crosses in the strip under shop instead.
            let climbs = !Rules.shopNameShutsTheGap(layout)
            if !climbs { shut += 1 }
            let bundle = try (climbs ? ["e1", "e2", "e3", "e8"] : ["e1", "e2", "e3"]).map(y).sorted()
            let n = CGFloat(bundle.count)
            // The gap: 0.26u between the rows' panels, less a group's bottom
            // and a group's top inset, so 0.06u.
            let gap = shop.minY - home.maxY
            #expect(abs(gap - 0.06 * m.u) < 1e-9, "\(layout.label)")
            // n lines across it, a gap clearance in from each border: no
            // room for a line spread between any two.
            let spacing = min(m.lineSpread, (gap - 2 * m.gapClearance) / (n - 1))
            #expect(spacing < m.lineSpread)
            let gaps = zip(bundle, bundle.dropFirst()).map { $1 - $0 }
            #expect(gaps.allSatisfy { abs($0 - spacing) < 1e-6 }, "\(layout.label): \(bundle), \(gaps), not \(spacing) apart")
            #expect(abs(bundle[0] - home.maxY - m.gapClearance) < 1e-6 && abs(shop.minY - bundle[bundle.count - 1] - m.gapClearance) < 1e-6, "\(layout.label): \(bundle) in \(home.maxY)...\(shop.minY)")
            if !climbs {
                #expect(try y("e8") > shop.maxY, "\(layout.label)")
            }
            let forge = try ["e4", "e5"].map(y).sorted()
            #expect(forge[1] < bundle[0] && forge[1] - forge[0] >= m.lineSpread - 1e-6, "\(layout.label): \(forge)")
        }
        // On an upright phone, and nowhere else here.
        #expect(shut == 1)
    }

    @Test("hosts and devices stand level with the mean of their lines' crossings, as near as their neighbours let them")
    func level() {
        for layout in Layout.all + Layout.rects + Layout.rarer + Layout.crowded {
            let geometry = layout.geometry, m = geometry.metrics
            let lines = layout.world.connections.compactMap { c in geometry.plans[c.id].map { (c, $0) } }
            for (id, territory) in geometry.territories {
                let hosts = layout.world.hosts.filter { $0.instanceID == id }.compactMap { host -> (CGRect, CGFloat)? in
                    let ys = lines.filter { $0.0.to == .host(host.id) }.map(\.1.crossing.y)
                    guard let rect = geometry.hosts[host.id], !ys.isEmpty else { return nil }
                    return (rect, ys.reduce(0, +) / CGFloat(ys.count))
                }
                let problems = Rules.level(hosts, pitch: m.host.height + m.hostGap, top: territory.frame.minY)
                #expect(problems.isEmpty, "\(layout.label): hosts of \(id) \(problems)")
            }
            let top = geometry.territories.values.map(\.frame.minY).min()!
            let devices = layout.world.devices.compactMap { device -> (CGRect, CGFloat)? in
                let ys = lines.filter { $0.0.from == .device(device.id) }.map(\.1.crossing.y)
                guard let rect = geometry.devices[device.id], !ys.isEmpty else { return nil }
                return (rect, ys.reduce(0, +) / CGFloat(ys.count))
            }
            let problems = Rules.level(devices, pitch: m.device.height + m.deviceGap, top: top)
            #expect(problems.isEmpty, "\(layout.label): devices \(problems)")
        }
    }

    @Test("lines to one host arrive on it, and a device's lines leave it, apart, in the order they cross their walls")
    func ends() {
        var spread = 0
        for layout in Layout.all + Layout.rects + Layout.rarer + Layout.crowded {
            let m = layout.geometry.metrics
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
                #expect(far.minY < plan.outside.y && plan.outside.y < far.maxY, "\(layout.label): \(connection.id)")
                byEnd[key, default: []].append((connection.id, plan))
            }
            // Taken in the order their lines cross, top to bottom, they
            // stand one step apart, so none crosses another on its way: a
            // line spread, or closer where at a line spread they would
            // spread over more than a host's height less 40 units of its
            // middle (a device's less 60).
            for (key, lines) in byEnd where lines.count > 1 {
                let sorted = lines.sorted { $0.plan.crossing.y != $1.plan.crossing.y ? $0.plan.crossing.y < $1.plan.crossing.y : $0.id < $1.id }
                let reach = key.hasPrefix("host") ? m.host.height - 40 * m.unit : m.device.height - 60 * m.unit
                let step = min(m.lineSpread, reach / CGFloat(sorted.count - 1))
                for (a, b) in zip(sorted, sorted.dropFirst()) {
                    #expect(abs(b.plan.outside.y - a.plan.outside.y - step) < 1e-9, "\(layout.label): \(key), \(a.id) and \(b.id)")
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
        // streets, and a line that climbs past a street its band's lines
        // already run in joins it instead; in these layouts no two of them
        // cross.
        for layout in Layout.all + Layout.rects + Layout.rarer + Layout.crowded {
            let pairs = Rules.crossingPairs(layout)
            #expect(pairs.isEmpty, "\(layout.label): \(pairs)")
        }
    }

    @Test("the strip along a wall's foot is a last resort: a line crosses there only from its instance's last row, with something in its way in that row, and does where a one-row instance leaves it no street above")
    func footStrip() throws {
        // A device's line crosses in a slot, never in the strip. An egress
        // line crosses in the strip along its wall's foot only where it
        // cannot run on in its own row and no street between rows is open
        // to it: its app stands in its instance's last row, no panel of its
        // instance wholly below it, and a panel or a group's header stands
        // in its way in that row. The converse does not hold, since a
        // street counts as open by what it costs to reach the wall from it.
        // Where an instance's panels all stand in one row, its groups'
        // headers stand at the top of its band and leave no street above
        // them, so a line with a panel of that row in its way crosses in
        // the strip: wiki's, the line the strip was designed for, in
        // borealis, unless renderer is dragged below wiki.
        var wikiInTheStrip: Set<String> = []
        for layout in Layout.all + Layout.rects + Layout.rarer + Layout.crowded {
            let problems = Rules.footStripProblems(layout)
            #expect(problems.isEmpty, "\(layout.label): \(problems)")
            if Rules.footStrip(layout).contains("b1") { wikiInTheStrip.insert(layout.label) }
        }
        // In the standard arrangement wiki's line alone crosses there,
        // and api's too where shop's name shuts the gap between api and
        // worker that it would climb in to the street between the rows.
        for standard in Layout.named("standard") {
            #expect(wikiInTheStrip.contains(standard.label))
            let expected: Set<String> = Rules.shopNameShutsTheGap(standard) ? ["b1", "e8"] : ["b1"]
            #expect(Rules.footStrip(standard) == expected, "\(standard.label): \(Rules.footStrip(standard))")
        }
        for wide in Layout.named("wide: renderer below wiki") { #expect(!wikiInTheStrip.contains(wide.label)) }
    }

    @Test("a line that crosses a wall keeps a line clearance from every panel but its ends, and crosses half a line spread inside its band's ends")
    func clearances() {
        // Not in the crowded layouts: where more lines share a street than
        // it holds, they bundle closer, and nearer the panels beside it.
        for layout in Layout.all + Layout.rects + Layout.rarer {
            let m = layout.geometry.metrics
            let least = Rules.clearance(layout)
            #expect(least.distance >= m.lineClearance - 1e-6, "\(layout.label): \(least)")
            for (id, territory) in layout.geometry.territories {
                for connection in layout.world.connections where layout.index.instanceID(of: connection) == id {
                    guard let plan = layout.geometry.plans[connection.id] else { continue }
                    let gate = plan.isEgress ? territory.outGate : territory.inGate
                    let pad = m.lineSpread / 2
                    #expect(plan.crossing.y >= gate.y0 + pad - 1e-6 && plan.crossing.y <= gate.y1 - pad + 1e-6, "\(layout.label): \(connection.id)")
                }
            }
        }
    }

    @Test("a line's level runs keep a border clearance from the frame borders they run along, but a last run in a street that does not leave its lines room for it")
    func borders() throws {
        // Where the lines that cross a band cannot all keep that far from
        // the borders they run along a line spread apart, they come nearer:
        // n lines need 2 × borderClearance + (n − 1) × lineSpread between
        // the two bounds of the stretch of street they cross in, the bounds
        // being the borders their last runs pass and the panels and names
        // they keep a line clearance from (`Rules.borderProblems`). In the
        // standard arrangement home and dev stand side by side over shop,
        // and notes's line, photos's two and api's cross atlas's OUT wall
        // between home's and dev's frames' foot and shop's frame's top,
        // which stand 0.06u apart: less than the 0.05u + 3 × 0.095u four
        // lines need.
        var roomless: Set<String> = []
        for layout in Layout.all + Layout.rects + Layout.rarer + Layout.crowded {
            let problems = Rules.borderProblems(layout)
            #expect(problems.isEmpty, "\(layout.label): \(problems)")
            if !Rules.nearBorders(layout).isEmpty { roomless.insert(layout.label) }
        }
        for standard in Layout.named("standard") {
            let m = standard.geometry.metrics
            let home = try #require(standard.geometry.groups["atlas/home"]?.frame)
            let dev = try #require(standard.geometry.groups["atlas/dev"]?.frame)
            let shop = try #require(standard.geometry.groups["atlas/shop"]?.frame)
            #expect(home.maxY == dev.maxY && shop.minY - home.maxY < 2 * m.borderClearance + 3 * m.lineSpread)
            #expect(roomless.contains(standard.label))
        }
    }

    @Test("a level run that passes along a frame's top or bottom border keeps off it, and a bundle in the gap between two frames stands centred in it, a gap clearance or more from each border")
    func gaps() {
        for layout in Layout.all + Layout.rects + Layout.rarer + Layout.crowded {
            let problems = Rules.gapProblems(layout)
            #expect(problems.isEmpty, "\(layout.label): \(problems)")
        }
    }

    @Test("two bends the same way in a row become one where nothing stands in the way")
    func merged() throws {
        let layout = try #require(Layout.rarer.first { $0.name == "photos higher, forge lower: two bends become one" })
        let plan = try #require(layout.geometry.plans["e1"])
        let photos = try #require(layout.geometry.apps["atlas/home/photos"]), forge = try #require(layout.geometry.apps["atlas/dev/forge"])
        // notes's line passes under photos, then under forge, which stands
        // lower: it steps down once, as it leaves notes, to the height it
        // crosses at, where it would step twice.
        #expect(photos.maxY < forge.maxY)
        #expect(plan.bends.count == 1, "\(plan.bends)")
        let bend = try #require(plan.bends.first)
        #expect(bend.startX == plan.start.x && bend.to == plan.crossing.y && bend.to > bend.from)
        #expect(plan.crossing.y > forge.maxY)
    }

    @Test("a bend narrower than a third of its climb costs more: the line takes a wider one")
    func steep() throws {
        let layout = try #require(Layout.rarer.first { $0.name == "photos 40 right of notes, notes 120 higher: a steep bend costs more" })
        let m = layout.geometry.metrics
        let plan = try #require(layout.geometry.plans["e1"])
        let notes = try #require(layout.geometry.apps["atlas/home/notes"])
        let photos = try #require(layout.geometry.apps["atlas/home/photos"])
        // Photos stands 40 units to the right of notes, across notes's
        // middle. Notes's line leaves notes a line spread below its top and
        // steps up into the street above photos, 120 units high, whose lane
        // is its middle, 60 units below notes's top: 10 up through the 40
        // units, a bend at least a third as wide as it climbs, rather than
        // leave a line spread above notes's foot and drop into the street
        // below photos through the same 40.
        let bend = try #require(plan.bends.first)
        #expect(plan.bends.count == 1 && bend.to < bend.from, "\(plan.bends)")
        #expect(plan.start.x == notes.maxX && plan.start.y < notes.midY)
        #expect(plan.crossing.y < photos.minY)
        #expect(abs(photos.minX - notes.maxX - 40 * m.unit) < 1e-9 && abs(bend.endX - bend.startX - 40 * m.unit) < 1e-9, "\(bend)")
        #expect(abs(photos.minY - notes.minY - 120 * m.unit) < 1e-9)
        #expect(abs(plan.start.y - notes.minY - m.lineSpread) < 1e-9 && abs(plan.start.y - bend.to - (m.lineSpread - 60 * m.unit)) < 1e-9, "\(bend)")
        #expect(abs(bend.endX - bend.startX) >= abs(bend.to - plan.start.y) / MapMetrics.bendSlope, "\(bend)")
    }

    @Test("where dev or forge moved a cell or more to the right, home three right or shop one left, api's line no longer climbs across the street the lines from home run in, nor does any line run over a panel or near one: at every size")
    func regressions() throws {
        // The layouts in which, before the planner weighed what stands
        // across a line's whole way and the lines of its band traced before
        // it, lines ran over forge or photos, came nearer a panel than a
        // line clearance, or crossed: api's line climbed through the street
        // notes's and photos's lines run in, into the empty cell above
        // worker, and came back down across them.
        let names = [
            "dev one cell right", "standard, atlas/dev dragged 1, 0", "standard, atlas/dev dragged 2, 0", "standard, atlas/dev dragged 3, 0",
            "standard, atlas/dev/forge dragged 1, 0", "standard, atlas/dev/forge dragged 2, 0", "standard, atlas/home dragged 3, 0",
            "standard, atlas/shop dragged -1, 0",
        ]
        for name in names {
            let layouts = Layout.named(name)
            #expect(layouts.count == Layout.viewports.count, "\(name)")
            for layout in layouts {
                #expect(Rules.overPanels(layout.world, layout.index, layout.geometry, layout.routes).isEmpty, "\(layout.label)")
                #expect(Rules.clearance(layout).distance >= layout.geometry.metrics.lineClearance - 1e-6, "\(layout.label)")
                #expect(Rules.crossingPairs(layout).isEmpty, "\(layout.label)")
                #expect(Rules.gapProblems(layout).isEmpty, "\(layout.label)")
            }
        }
        // With dev a cell right, api's line drops into the strip under shop
        // rather than climb across the others' street.
        for layout in Layout.named("dev one cell right") {
            #expect(Rules.footStrip(layout).contains("e8"), "\(layout.label)")
        }
    }

    @Test("in the drops where lines once crossed, ran on a frame's border, crossed in the strip from a row with a panel below, or came nearer a border than a border clearance in a street with room, every rule holds at every size")
    func faults() throws {
        let world = try Fixtures.world()
        #expect(Layout.faults.count == Layout.faultScenarios.count * Layout.viewports.count)
        for scenario in Layout.faultScenarios {
            #expect(!scenario.arrangement(world).hasConflicts(for: world), "\(scenario.name)")
        }
        for layout in Layout.faults {
            let m = layout.geometry.metrics
            #expect(Rules.wall(layout.world, layout.index, layout.geometry, layout.routes).isEmpty, "\(layout.label)")
            #expect(Rules.overPanels(layout.world, layout.index, layout.geometry, layout.routes).isEmpty, "\(layout.label)")
            #expect(Rules.clearance(layout).distance >= m.lineClearance - 1e-6, "\(layout.label): \(Rules.clearance(layout))")
            #expect(Rules.crossingPairs(layout).isEmpty, "\(layout.label): \(Rules.crossingPairs(layout))")
            #expect(Rules.gapProblems(layout).isEmpty, "\(layout.label): \(Rules.gapProblems(layout))")
            #expect(Rules.borderProblems(layout).isEmpty, "\(layout.label): \(Rules.borderProblems(layout))")
            #expect(Rules.footStripProblems(layout).isEmpty, "\(layout.label): \(Rules.footStripProblems(layout))")
        }
    }

    @Test("the same plans, hosts, devices and routes whatever order the connections come in")
    func order() throws {
        let world = try Fixtures.world()
        var reversed = world, rotated = world
        reversed.connections.reverse()
        rotated.connections = Array(world.connections[9...] + world.connections[..<9])
        for viewport in Layout.viewports {
            let metrics = MapMetrics(viewport: viewport)
            for scenario in Layout.scenarios {
                let arrangement = scenario.arrangement(world)
                let index = WorldIndex(world)
                let geometry = WorldGeometry(world: world, index: index, arrangement: arrangement, metrics: metrics)
                let routes = Router.routes(world: world, index: index, geometry: geometry)
                for other in [reversed, rotated] {
                    let otherIndex = WorldIndex(other)
                    let otherGeometry = WorldGeometry(world: other, index: otherIndex, arrangement: arrangement, metrics: metrics)
                    #expect(otherGeometry == geometry, "\(viewport) \(scenario.name)")
                    #expect(Router.routes(world: other, index: otherIndex, geometry: otherGeometry) == routes, "\(viewport) \(scenario.name)")
                }
            }
        }
    }
}

/// The tunnel's and the keepers' lines: each crosses its instance's IN band
/// in a slot, ordered by where its device stands, and ends
/// `MapMetrics.gateArrival` past the wall.
@Suite("Lines into an instance")
struct SlotTests {
    let world: World
    let geometry: WorldGeometry
    let routes: [String: Route]

    init() throws {
        world = try Fixtures.world()
        let index = WorldIndex(world)
        geometry = WorldGeometry(world: world, index: index, arrangement: .standard(for: world), metrics: .reference)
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

    @Test("the fixture's slots: atlas takes ubuntu-vm's keeper a device's height below its band's top and This Mac's tunnel a device's pitch lower; borealis This Mac's tunnel then pixel-phone's keeper")
    func fixture() throws {
        let atlas = try #require(geometry.territories["atlas"]?.inGate)
        let borealis = try #require(geometry.territories["borealis"]?.inGate)
        let m = geometry.metrics
        let y = { (id: String) in geometry.plans[id]?.crossing.y ?? .nan }
        #expect(y("e11") == atlas.y0 + m.slotFirst && y("e10") == atlas.y0 + m.slotFirst + m.slotPitch)
        #expect(y("b4") == borealis.y0 + m.slotFirst && y("b5") == borealis.y0 + m.slotFirst + m.slotPitch)
        // 220 and 220 + 340 units, a unit being 1 at the reference size.
        #expect(m.slotFirst == 220 && m.slotPitch == 340 && m.slotEnd == 110)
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

    @Test("a line into an instance ends a gate arrival past its wall, inside its own wall, and a refused one stops on the wall with a cross")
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
            #expect(plan.start == CGPoint(x: gate.x + geometry.metrics.gateArrival, y: plan.crossing.y), "\(connection.id)")
            // In the side inset, short of every group.
            #expect(plan.start.x < territory.frame.minX + geometry.metrics.territoryInset.side)
            #expect(route.segments.last?.end == plan.start && route.end == .arrow, "\(connection.id)")
        }
        var refused = world
        for i in refused.connections.indices where lines.contains(where: { $0.id == refused.connections[i].id }) {
            refused.connections[i].evidence = .denied
        }
        let refusedIndex = WorldIndex(refused)
        let refusedGeometry = WorldGeometry(world: refused, index: refusedIndex, arrangement: .standard(for: refused), metrics: .reference)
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
        // stand, from a device's height below its band's top at a device's
        // pitch.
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
            #expect(ys == [gate.y0 + geometry.metrics.slotFirst, gate.y0 + geometry.metrics.slotFirst + geometry.metrics.slotPitch], "\(instance)")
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
        #expect(twoLayout.geometry.plans["cb4"]?.crossing.y == cygnus.y0 + twoLayout.geometry.metrics.slotFirst)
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

    @Test("a short band compresses the slots, never under a line spread, lifts the first to a slot end below its top where even that does not fit, and spreads them over the band where nothing fits")
    func shortBand() throws {
        // n lines into a one-row instance: its band runs from the foot of
        // its name to a gate foot above its wall's foot, so a panel's height,
        // a group's top and bottom insets and the wall's bottom inset, less
        // the gate foot, long; and the last slot may stand no nearer its
        // foot than a slot end.
        let m = MapMetrics.reference
        let band = m.panel.height + m.groupInset.top + m.groupInset.bottom + m.territoryInset.bottom - m.gateFoot
        let bottom = band - m.slotEnd
        // With This Mac's tunnel, `keepers` keepers make keepers + 1 lines,
        // keepers steps. 5 lines fit from the first slot, closer than a
        // device's pitch; 10 still a line spread apart or more; 11 do not,
        // and start a slot end below the top; 12 do not even so, and spread
        // over the band, half a line spread in from its ends.
        #expect((bottom - m.slotFirst) / 4 < m.slotPitch && (bottom - m.slotFirst) / 9 >= m.lineSpread)
        #expect((bottom - m.slotFirst) / 10 < m.lineSpread && (bottom - m.slotEnd) / 10 >= m.lineSpread)
        #expect((bottom - m.slotEnd) / 11 < m.lineSpread)
        let cases: [(keepers: Int, first: CGFloat, step: CGFloat)] = [
            (4, m.slotFirst, (bottom - m.slotFirst) / 4), (9, m.slotFirst, (bottom - m.slotFirst) / 9),
            (10, m.slotEnd, (bottom - m.slotEnd) / 10), (11, m.lineSpread / 2, (band - m.lineSpread) / 11),
        ]
        for (keepers, first, step) in cases {
            let (world, arrangement) = try Self.oneRow(keepers: keepers)
            let layout = Layout("one row, \(keepers) keepers", world, arrangement)
            let gate = try #require(layout.geometry.territories["borealis"]?.inGate)
            #expect(abs(gate.y1 - gate.y0 - band) < 1e-9)
            let ids = Self.slotted(world, layout.geometry, into: "borealis")
            // In the order their devices stand: This Mac, then the keepers
            // by name.
            #expect(ids == ["b4"] + (1..<keepers).map { "x" + Self.keeperName($0) } + ["b5"], "\(keepers)")
            let ys = try ids.map { try #require(layout.geometry.plans[$0]).crossing.y }
            for (k, y) in ys.enumerated() {
                #expect(abs(y - (gate.y0 + first + CGFloat(k) * step)) < 1e-9, "\(keepers) keepers, slot \(k)")
            }
            if keepers < 11 {
                #expect(zip(ys, ys.dropFirst()).allSatisfy { $1 - $0 >= m.lineSpread - 1e-9 })
                #expect(ys.last! <= gate.y1 - m.slotEnd + 1e-9)
            } else {
                #expect(abs(ys.last! - (gate.y1 - m.lineSpread / 2)) < 1e-9)
            }
            #expect(Rules.wall(world, layout.index, layout.geometry, layout.routes).isEmpty, "\(keepers)")
            #expect(Rules.crossingPairs(layout).isEmpty, "\(keepers)")
        }
        // A single line: at the first slot, else as low as the foot allows,
        // never above a slot end below the band's top. At the reference
        // size a unit is a world unit: the first slot 220 below the top, a
        // slot end 110.
        #expect(LinePlanner.slots(1, top: 0, foot: 1040, metrics: m) == [m.slotFirst] && m.slotFirst == 220)
        #expect(LinePlanner.slots(1, top: 0, foot: 300, metrics: m) == [300 - m.slotEnd] && m.slotEnd == 110)
        #expect(LinePlanner.slots(1, top: 0, foot: 200, metrics: m) == [m.slotEnd])
        #expect(LinePlanner.slots(0, top: 0, foot: 1040, metrics: m).isEmpty)
    }

    @Test("slots ignore the order connections come in")
    func order() throws {
        let three = try Self.threeInstances()
        let (row, arrangement) = try Self.oneRow(keepers: 12)
        for (world, arrangement) in [(three, Arrangement.standard(for: three)), (row, arrangement)] {
            let index = WorldIndex(world)
            let geometry = WorldGeometry(world: world, index: index, arrangement: arrangement, metrics: .reference)
            let routes = Router.routes(world: world, index: index, geometry: geometry)
            var random = Layout.Random(seed: 2026_12_05)
            var shuffled = world.connections
            for i in stride(from: shuffled.count - 1, to: 0, by: -1) { shuffled.swapAt(i, random.below(i + 1)) }
            for connections in [Array(world.connections.reversed()), shuffled] {
                var other = world
                other.connections = connections
                let otherIndex = WorldIndex(other)
                let otherGeometry = WorldGeometry(world: other, index: otherIndex, arrangement: arrangement, metrics: .reference)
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
        // Wiki, then renderer, on one row.
        var arrangement = Arrangement()
        arrangement.groupOrigins["borealis/lab"] = .zero
        arrangement.appOffsets["borealis/lab/wiki"] = .zero
        arrangement.appOffsets["borealis/lab/renderer"] = Arrangement.Cell(col: 1, row: 0)
        return (world, arrangement)
    }
}

/// One layout of the fixture, laid out for one window's sizes and routed:
/// an arrangement of cells, or panels placed where no arrangement puts them
/// (`PlannerRectTests`), which have none.
struct Layout: Sendable {
    let name: String
    let world: World
    let index: WorldIndex
    let arrangement: Arrangement?
    let geometry: WorldGeometry
    let routes: [String: Route]

    typealias Cell = Arrangement.Cell

    init(_ name: String, _ world: World, _ arrangement: Arrangement, metrics: MapMetrics = .reference) {
        self.name = name
        self.world = world
        self.arrangement = arrangement
        index = WorldIndex(world)
        geometry = WorldGeometry(world: world, index: index, arrangement: arrangement, metrics: metrics)
        routes = Router.routes(world: world, index: index, geometry: geometry)
    }

    /// A layout laid out already, with no arrangement.
    init(_ name: String, _ world: World, geometry: WorldGeometry) {
        self.name = name
        self.world = world
        arrangement = nil
        index = WorldIndex(world)
        self.geometry = geometry
        routes = Router.routes(world: world, index: index, geometry: geometry)
    }

    /// The layout's name with the viewport it is laid out for, as failures
    /// name it.
    var label: String {
        "\(Int(geometry.metrics.panel.width))×\(Int(geometry.metrics.panel.height)) \(name)"
    }

    /// A drag of a group (`isGroup`) or an app by whole cells, as a drop
    /// moves it.
    struct Drag: Sendable {
        let isGroup: Bool
        let id: String
        let by: Cell

        func applied(to arrangement: inout Arrangement) {
            if isGroup {
                guard let o = arrangement.groupOrigins[id] else { return }
                arrangement.groupOrigins[id] = o + by
            } else {
                guard let o = arrangement.appOffsets[id] else { return }
                arrangement.appOffsets[id] = o + by
            }
        }
    }

    /// The standard arrangement with the groups and apps it names on the
    /// cells it gives them (a group's origin, an app's offset), then its
    /// drags.
    struct Scenario: Sendable {
        let name: String
        var groups: [String: Cell] = [:]
        var apps: [String: Cell] = [:]
        var drags: [Drag] = []

        func arrangement(_ world: World) -> Arrangement {
            var arrangement = Arrangement.standard(for: world)
            for (id, cell) in groups { arrangement.groupOrigins[id] = cell }
            for (id, cell) in apps { arrangement.appOffsets[id] = cell }
            for drag in drags { drag.applied(to: &arrangement) }
            return arrangement
        }
    }

    /// The standard arrangement and four an operator's drags make of the
    /// fixture: photos under notes with dev beside them; shop on top and
    /// home at the bottom; renderer below wiki; and dev a cell to the
    /// right, which leaves a cell empty before forge.
    static let scenarios = [
        Scenario(name: "standard"),
        Scenario(
            name: "stacked: photos under notes, forge beside them",
            groups: ["atlas/home": Cell(col: 0, row: 0), "atlas/dev": Cell(col: 1, row: 0), "atlas/shop": Cell(col: 0, row: 2)],
            apps: ["atlas/home/notes": Cell(col: 0, row: 0), "atlas/home/photos": Cell(col: 0, row: 1)]
        ),
        Scenario(
            name: "shuffled: shop on top, home at the bottom",
            groups: ["atlas/shop": Cell(col: 0, row: 0), "atlas/dev": Cell(col: 0, row: 1), "atlas/home": Cell(col: 0, row: 2)]
        ),
        Scenario(name: "wide: renderer below wiki", apps: ["borealis/lab/renderer": Cell(col: 0, row: 1)]),
        Scenario(name: "dev one cell right", groups: ["atlas/dev": Cell(col: 3, row: 0)]),
    ]

    /// The viewports every layout is laid out for: an iPhone upright and on
    /// its side, an iPad upright, a Mac window, and the Mac's smallest.
    static let viewports = [
        CGSize(width: 402, height: 874), CGSize(width: 874, height: 402), CGSize(width: 834, height: 1210),
        CGSize(width: 1440, height: 900), CGSize(width: 667, height: 460),
    ]

    /// The scenarios; every group and app of the standard arrangement
    /// dragged one and two cells each way, three right and three down; and
    /// random drags of one to four groups or apps from the scenarios, by
    /// -3 to 3 columns and -2 to 2 rows, from a fixed seed. Only drops the
    /// map accepts are kept. The same cells for every size.
    static let arrangements: [(name: String, arrangement: Arrangement)] = {
        guard let world = try? Fixtures.world() else { return [] }
        var kept = scenarios.map { ($0.name, $0.arrangement(world)) }
        // FarCast's own groups and apps have no place to drag.
        let groups = world.instances.flatMap(\.groups).filter { !$0.isSystem }
        let movers = groups.map { (true, $0.id) } + groups.flatMap(\.apps).map { (false, $0.id) }
        func keep(_ name: String, _ arrangement: Arrangement) {
            if !arrangement.hasConflicts(for: world) { kept.append((name, arrangement)) }
        }
        let steps = [(1, 0), (-1, 0), (2, 0), (-2, 0), (0, 1), (0, -1), (0, 2), (0, -2), (3, 0), (0, 3)]
        for (isGroup, id) in movers {
            for (dc, dr) in steps {
                var arrangement = scenarios[0].arrangement(world)
                Drag(isGroup: isGroup, id: id, by: Cell(col: dc, row: dr)).applied(to: &arrangement)
                keep("standard, \(id) dragged \(dc), \(dr)", arrangement)
            }
        }
        var random = Random(seed: 2026_12_19)
        for n in 0..<randomDrags {
            let scenario = scenarios[random.below(scenarios.count)]
            var arrangement = scenario.arrangement(world)
            var drags: [String] = []
            for _ in 0...random.below(4) {
                let (isGroup, id) = movers[random.below(movers.count)]
                let dc = random.below(7) - 3, dr = random.below(5) - 2
                Drag(isGroup: isGroup, id: id, by: Cell(col: dc, row: dr)).applied(to: &arrangement)
                drags.append("\(id) \(dc), \(dr)")
            }
            keep("random \(n): \(scenario.name), \(drags.joined(separator: "; "))", arrangement)
        }
        return kept
    }()

    /// How many random drags are tried: enough that the drops kept (365 of
    /// them) reach the arrangements a few in a hundred of which once broke
    /// a rule, which 60 tries (115 drops) did not.
    static let randomDrags = 600

    /// A scenario's places, then more drags.
    static func dragged(_ base: Scenario, _ name: String, _ drags: [Drag]) -> Scenario {
        Scenario(name: name, groups: base.groups, apps: base.apps, drags: base.drags + drags)
    }

    /// Drops from the scenarios in which the planner once broke a rule,
    /// written out so they do not depend on the random drags. Each name
    /// says what the lines do there now.
    static let faultScenarios: [Scenario] = {
        let (standard, stacked, shuffled) = (scenarios[0], scenarios[1], scenarios[2])
        func group(_ id: String, _ col: Int, _ row: Int) -> Drag { Drag(isGroup: true, id: id, by: Cell(col: col, row: row)) }
        func app(_ id: String, _ col: Int, _ row: Int) -> Drag { Drag(isGroup: false, id: id, by: Cell(col: col, row: row)) }
        return [
            // notes's line came down level with dev's frame's foot, beside
            // home's frame, into a street photos's two lines climbed into
            // across it, and one of them ran on that foot.
            dragged(stacked, "stacked, shop a cell right and up under dev: notes's line and photos's two cross in the gap between dev's frame and shop's, in order, off both borders", [
                group("atlas/shop", 1, -1),
            ]),
            dragged(stacked, "stacked, shop three right and up: photos's two lines climb into the street under dev below notes's line, not across it", [
                group("atlas/shop", 3, -1),
            ]),
            // A line whose own street was open joined a bundle in a strip
            // far below it: the lines from home's row api's, under shop, and
            // api's line forge's.
            dragged(standard, "shop three left: the lines from home's row cross in the street below their row, not in the strip under shop", [
                group("atlas/shop", -3, 0),
            ]),
            dragged(standard, "web a row down and two left, forge six left and two down: api's line crosses in its own street, not in forge's strip", [
                app("atlas/shop/web", -2, 1), app("atlas/dev/forge", -3, 2), app("atlas/dev/forge", -3, 0),
            ]),
            // photos's two lines, whose street ends at home's header, were
            // squeezed beside api's bundle in the gap instead of joining it.
            dragged(stacked, "stacked, shop five left on the first row, notes three right on the second: photos's two lines join api's bundle in the gap", [
                group("atlas/shop", -2, -2), app("borealis/lab/renderer", 2, 0), app("atlas/home/notes", 3, 1), group("atlas/shop", -3, 0),
            ]),
            // forge's two lines, in a street too narrow for them, brought
            // every line of the band as close, api's beside shop's foot.
            dragged(shuffled, "shuffled, web over api, notes two lower, shop two right and down: only forge's two lines come closer, api's keeps off shop's foot", [
                app("atlas/shop/web", 1, -1), app("atlas/home/notes", 0, 2), group("atlas/shop", 2, 2),
            ]),
            // api's line took the sliver above dev's foot, inside dev's
            // frame, and notes's line, which must stay above it, came within
            // a border clearance of that foot.
            dragged(stacked, "stacked, shop five left on the second row, lab two left and down: notes's line and api's both cross below dev's frame, off its foot", [
                app("borealis/lab/renderer", 3, 2), group("atlas/shop", -3, -2), group("atlas/shop", -2, 1), group("borealis/lab", -2, 2),
            ]),
        ]
    }()

    /// Every fault scenario laid out for every viewport.
    static let faults: [Layout] = {
        guard let world = try? Fixtures.world() else { return [] }
        return viewports.flatMap { viewport in
            let metrics = MapMetrics(viewport: viewport)
            return faultScenarios.map { Layout($0.name, world, $0.arrangement(world), metrics: metrics) }
        }
    }()

    /// Every arrangement laid out for every viewport, in the viewports'
    /// order.
    static let all: [Layout] = {
        guard let world = try? Fixtures.world() else { return [] }
        return viewports.flatMap { viewport in
            let metrics = MapMetrics(viewport: viewport)
            return arrangements.map { Layout($0.name, world, $0.arrangement, metrics: metrics) }
        }
    }()

    /// The layouts of `name`, one for each viewport.
    static func named(_ name: String) -> [Layout] {
        all.filter { $0.name == name }
    }

    /// The standard arrangement with more lines to one host than the
    /// fixture has, where every host has one: a second to maps, and 24 more
    /// to sync, more than notes's street holds a line spread apart; for
    /// every viewport.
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
        return viewports.flatMap { viewport in
            let metrics = MapMetrics(viewport: viewport)
            return [
                Layout("standard, notes and photos to maps", two, .standard(for: two), metrics: metrics),
                Layout("standard, 25 lines from notes to sync", many, .standard(for: many), metrics: metrics),
            ]
        }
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
    /// the lowest groups (`MapMetrics.territoryInset.bottom` above the foot).
    static func footStrip(_ layout: Layout) -> Set<String> {
        Set(layout.world.connections.compactMap { connection in
            guard let plan = layout.geometry.plans[connection.id],
                  let territory = layout.index.instanceID(of: connection).flatMap({ layout.geometry.territories[$0] }) else { return nil }
            return plan.crossing.y > territory.frame.maxY - layout.geometry.metrics.territoryInset.bottom ? connection.id : nil
        })
    }

    /// The lines that cross their wall nearer than `MapMetrics.borderClearance`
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
                if min(abs(plan.crossing.y - frame.minY), abs(plan.crossing.y - frame.maxY)) < layout.geometry.metrics.borderClearance - 1e-6 {
                    near.insert(connection.id)
                }
            }
        }
        return near
    }

    /// What breaks the strip's rule (`WallLineTests.footStrip`): an egress
    /// line that crosses in the strip along its wall's foot from an app
    /// that does not stand in its instance's last row, no panel of its
    /// instance wholly below it, with a panel or a group's header in its
    /// way in that row (ahead of it, short of its wall, across its height);
    /// and, in an instance whose panels all stand in one row, a line with a
    /// panel of that row in its way that does not cross there.
    static func footStripProblems(_ layout: Layout) -> [String] {
        let geometry = layout.geometry
        let strip = footStrip(layout)
        var problems: [String] = []
        for instance in layout.world.instances {
            guard let wall = geometry.territories[instance.id]?.frame else { continue }
            let panels = instance.groups.flatMap(\.apps).compactMap { app in geometry.apps[app.id].map { (id: app.id, rect: $0) } }
            let headers = instance.groups.compactMap { geometry.groups[$0.id]?.header }
            let oneRow = Set(panels.map(\.rect.minY)).count == 1
            for connection in layout.world.connections where connection.kind == .egress && geometry.plans[connection.id] != nil {
                guard let id = connection.from.appID, let app = panels.first(where: { $0.id == id })?.rect else { continue }
                func inTheWay(_ r: CGRect) -> Bool { r.minX >= app.maxX && r.minX < wall.maxX && r.minY < app.maxY && r.maxY > app.minY }
                let others = panels.filter { $0.id != id }.map(\.rect)
                let lastRow = !others.contains { $0.minY >= app.maxY }
                let crosses = strip.contains(connection.id)
                if crosses && !lastRow { problems.append("\(connection.id) crosses in the strip, though a panel stands below its app") }
                if crosses && !(others + headers).contains(where: inTheWay) {
                    problems.append("\(connection.id) crosses in the strip, though nothing stands in its way in its row")
                }
                if oneRow && !crosses && others.contains(where: inTheWay) {
                    problems.append("\(connection.id) does not cross in the strip, though its instance is one row and a panel stands in its way")
                }
            }
        }
        return problems
    }

    /// What breaks the border rule (`WallLineTests.borders`): a level run of
    /// an egress line nearer than `MapMetrics.borderClearance` to the top or
    /// bottom border of a group of its instance that the run passes, but a
    /// last run where some stretch of its street round it, between two
    /// bounds, holds n of its band's lines and is lower than
    /// 2 × borderClearance + (n − 1) × lineSpread. The bounds are the borders
    /// the last runs pass of the lines whose streets meet its own, and
    /// those streets' ends a line clearance out, where the panels and names
    /// that end them stand.
    static func borderProblems(_ layout: Layout) -> [String] {
        let geometry = layout.geometry, metrics = geometry.metrics
        let clearance = metrics.borderClearance
        var problems: [String] = []
        for instance in layout.world.instances {
            let frames = instance.groups.compactMap { geometry.groups[$0.id]?.frame }
            func borders(_ x0: CGFloat, _ x1: CGFloat) -> [CGFloat] {
                frames.filter { $0.maxX > min(x0, x1) && $0.minX < max(x0, x1) }.flatMap { [$0.minY, $0.maxY] }
            }
            func lastRun(_ plan: WorldGeometry.LinePlan) -> [CGFloat] {
                borders(plan.bends.last?.endX ?? plan.start.x, plan.crossing.x)
            }
            let band = layout.world.connections.compactMap { connection -> (id: String, plan: WorldGeometry.LinePlan)? in
                guard let plan = geometry.plans[connection.id], plan.isEgress,
                      layout.index.instanceID(of: connection) == instance.id else { return nil }
                return (connection.id, plan)
            }
            for (id, plan) in band {
                // The level runs before the last: from its app to its first
                // bend, and from each bend to the next.
                var x = plan.start.x, y = plan.start.y
                for bend in plan.bends {
                    if bend.side == nil, bend.startX - x > 1,
                       let b = borders(x, bend.startX).first(where: { abs($0 - y) < clearance - 1e-6 }) {
                        problems.append("\(id) runs level at \(y) from \(x) to \(bend.startX), \(abs(b - y)) from a border at \(b)")
                    }
                    x = bend.endX
                    y = bend.to
                }
                let at = plan.crossing.y
                guard let b = lastRun(plan).first(where: { abs($0 - at) < clearance - 1e-6 }) else { continue }
                let sharing = band.filter { $0.plan.street.overlaps(plan.street) }.map(\.plan)
                let bounds = sharing.flatMap(lastRun)
                    + sharing.flatMap { [$0.street.lowerBound - metrics.lineClearance, $0.street.upperBound + metrics.lineClearance] }
                let roomless = bounds.filter { $0 <= at + 1e-6 }.contains { top in
                    bounds.filter { $0 >= at - 1e-6 }.contains { bottom in
                        let n = band.filter { $0.plan.crossing.y >= top - 1e-6 && $0.plan.crossing.y <= bottom + 1e-6 }.count
                        return bottom - top < 2 * clearance + CGFloat(n - 1) * metrics.lineSpread - 1e-6
                    }
                }
                if !roomless { problems.append("\(id) crosses at \(at), \(abs(b - at)) from a border at \(b), in a street with room") }
            }
        }
        return problems
    }

    /// Whether shop's name, as wide as the planner takes a group's name to
    /// be at the label scale (`LinePlanner.nameBlock`: 20 points and 12 ×
    /// 0.56 points a character, over the scale, from its header's left
    /// end), leaves less than a least bend of the gap between api and
    /// worker free, so api's line cannot climb through shop's header there.
    static func shopNameShutsTheGap(_ layout: Layout) -> Bool {
        let g = layout.geometry
        guard let shop = layout.world.instances.flatMap(\.groups).first(where: { $0.id == "atlas/shop" }),
              let header = g.groups[shop.id]?.header, let api = g.apps["atlas/shop/api"], let worker = g.apps["atlas/shop/worker"] else { return false }
        let text = "\(shop.namespace)  \(shop.source)"
        let width = min((20 + CGFloat(text.utf16.count) * 12 * 0.56) / g.metrics.labelScale, header.width)
        return worker.minX - max(api.maxX, header.minX + width) < g.metrics.leastBend
    }

    /// What breaks the gap rule (`WallLineTests.gaps`): a level run of an
    /// egress line within 0.005u of the top or bottom border of a group's
    /// frame of its instance that it passes along; and a bundle in a gap
    /// that does not stand centred in it. A line crosses its wall in a gap
    /// where, along its street from where its last bend starts, it is in no
    /// frame, and the nearest frame border above it and the nearest below
    /// stand less than a street apart (two frames on neighbouring rows stand
    /// 0.06u apart); or in the strip under the lowest frame along it, where
    /// its band's end stands less than a street below that frame's foot.
    /// The lines of a band that cross its wall in a gap, whichever their
    /// own streets, are that gap's bundle: n lines spaced min(lineSpread,
    /// (room − 2 × gapClearance) / (n − 1)) apart leave (room − (n − 1) ×
    /// spacing) / 2 to each bound, the bounds being the two borders, or the
    /// frame's foot and a gap clearance past the band's end, and room what
    /// lies between.
    static func gapProblems(_ layout: Layout) -> [String] {
        let geometry = layout.geometry, m = geometry.metrics
        var problems: [String] = []
        for instance in layout.world.instances {
            guard let gate = geometry.territories[instance.id]?.outGate else { continue }
            let end = max(gate.y0 + m.lineSpread / 2, gate.y1 - m.lineSpread / 2)
            let frames = instance.groups.compactMap { geometry.groups[$0.id]?.frame }
            let band = layout.world.connections.compactMap { connection -> (id: String, plan: WorldGeometry.LinePlan)? in
                guard let plan = geometry.plans[connection.id], plan.isEgress,
                      layout.index.instanceID(of: connection) == instance.id else { return nil }
                return (connection.id, plan)
            }
            var gaps: [String: (above: CGFloat, below: CGFloat)] = [:]
            for (id, plan) in band {
                var runs: [(x0: CGFloat, x1: CGFloat, y: CGFloat)] = []
                var x = plan.start.x, y = plan.start.y
                for bend in plan.bends {
                    if bend.side == nil { runs.append((x, bend.startX, y)) }
                    x = bend.endX
                    y = bend.to
                }
                runs.append((x, plan.crossing.x, plan.crossing.y))
                for run in runs where run.x1 - run.x0 > 1 {
                    for frame in frames where frame.maxX > run.x0 && frame.minX < run.x1 {
                        for border in [frame.minY, frame.maxY] where abs(border - run.y) < 0.005 * m.u {
                            problems.append("\(id) runs level at \(run.y) from \(run.x0) to \(run.x1), \(abs(border - run.y)) from a border at \(border)")
                        }
                    }
                }
                guard let last = runs.last, let start = plan.bends.last?.startX else { continue }
                let along = frames.filter { $0.maxX > min(start, last.x1) && $0.minX < max(start, last.x1) }
                guard !along.contains(where: { $0.minY < last.y && last.y < $0.maxY }) else { continue }
                let above = along.map(\.maxY).filter { $0 <= last.y }.max(), below = along.map(\.minY).filter { $0 >= last.y }.min()
                guard let above else { continue }
                let bound = below ?? end + m.gapClearance
                guard bound - above < m.streetHeight else { continue }
                gaps["\(above) \(bound)"] = (above, bound)
            }
            for bundle in gaps.values {
                let ys = band.map(\.plan.crossing.y).filter { bundle.above < $0 && $0 < bundle.below }.sorted()
                let room = bundle.below - bundle.above
                let n = CGFloat(ys.count)
                let spacing = ys.count > 1 ? min(m.lineSpread, (room - 2 * m.gapClearance) / (n - 1)) : 0
                let margin = (room - (n - 1) * spacing) / 2
                let gaps = zip(ys, ys.dropFirst()).map { $1 - $0 }
                if ys[0] - bundle.above < margin - 1e-6 || bundle.below - ys[ys.count - 1] < margin - 1e-6
                    || gaps.contains(where: { abs($0 - spacing) > 1e-6 }) {
                    problems.append("\(ys) between \(bundle.above) and \(bundle.below), not centred \(spacing) apart with \(margin) to each bound")
                }
            }
        }
        return problems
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
