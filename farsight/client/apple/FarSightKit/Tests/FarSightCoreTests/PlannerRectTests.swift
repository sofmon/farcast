import CoreGraphics
import Testing
@testable import FarSightCore
import FarSightFixtures

/// The planner's rarer ways, on layouts given as panels' places rather than
/// an arrangement: an app that stands flush against the panel in its line's
/// way, nearer than the gap the standard arrangement keeps between panels,
/// and a line with no street it can reach. Each group's frame and each
/// instance's wall are built round the panels with the metrics' insets, as
/// the map builds them, and the lines are planned as the map plans them.
@Suite("The planner's rarer ways")
struct PlannerRectTests {
    /// The sizes the rarer ways are laid out for: the reference size and an
    /// upright iPhone's.
    static let sizes = [MapMetrics.reference, MapMetrics(viewport: CGSize(width: 402, height: 874))]

    @Test("the layouts are what their names say: an app 20 units from the panel in its way, and nothing laid on anything")
    func placed() throws {
        func app(_ layout: Layout, _ id: String) throws -> CGRect { try #require(layout.geometry.apps[id], "\(layout.label) \(id)") }
        for layout in Layout.rects {
            let (left, right) = try #require(Layout.flush[layout.name], "\(layout.label)")
            let a = try app(layout, left), b = try app(layout, right)
            let m = layout.geometry.metrics
            #expect(abs(b.minX - a.maxX - 20 * m.unit) < 1e-9 && a.minY == b.minY, "\(layout.label)")
            #expect(b.minX - a.maxX < m.cellGap && b.minX - a.maxX < m.leastBend, "\(layout.label)")
        }
        #expect(Layout.rects.count == Layout.flush.count * Self.sizes.count)
        for metrics in Self.sizes {
            // Dev's frame 20 units below home's, forge under notes.
            let lastResort = Layout.lastResort(metrics)
            let home = try #require(lastResort.geometry.groups["atlas/home"]?.frame)
            let dev = try #require(lastResort.geometry.groups["atlas/dev"]?.frame)
            let notes = try app(lastResort, "atlas/home/notes"), forge = try app(lastResort, "atlas/dev/forge")
            #expect(abs(dev.minY - home.maxY - 20 * metrics.unit) < 1e-9 && forge.minX < notes.maxX && notes.minX < forge.maxX, "\(lastResort.label)")
        }
        for layout in Layout.rects + Layout.rarer + Self.sizes.map(Layout.lastResort) {
            let g = layout.geometry
            #expect(Self.disjoint(Array(g.apps.values)), "\(layout.label)")
            #expect(Self.disjoint(g.groups.values.map(\.frame)), "\(layout.label)")
            #expect(Self.disjoint(g.territories.values.map(\.frame)), "\(layout.label)")
            #expect(Set(g.territories.keys) == Set(layout.world.instances.map(\.id)), "\(layout.label)")
        }
    }

    @Test("an app flush against the panel in its line's way is left through its top or bottom edge")
    func sideExits() throws {
        for metrics in Self.sizes {
            let layouts = Layout.rects.filter { $0.geometry.metrics == metrics }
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
                #expect(bend.side == .bottom, "\(layout.label)")
                #expect(plan.start == CGPoint(x: bend.startX, y: panel.maxY))
                #expect(panel.minX < plan.start.x && plan.start.x < panel.maxX)
                // Egress leaves the edge straight down. Every case here is an
                // egress line: a device's line ends past its gate, at no app.
                let end = plan.isEgress ? route.segments.first! : route.segments.last!
                let (at, toward) = plan.isEgress ? (end.start, end.control1) : (end.end, end.control2)
                #expect(at == plan.start && toward.x == at.x && toward.y > at.y, "\(layout.label)")
            }
            // Two lines leave one edge a line spread apart, the first
            // `MapMetrics.sideExit` in from the corner, the one that turns
            // farther down farther in, so neither crosses the other.
            let layout = try #require(layouts.first { $0.name == "photos flush against notes: two lines leave one edge" })
            let photos = try #require(layout.geometry.apps["atlas/home/photos"])
            let maps = try #require(layout.geometry.plans["e2"]), cdn = try #require(layout.geometry.plans["e3"])
            #expect(maps.start.x == photos.maxX - metrics.sideExit && abs(cdn.start.x - (maps.start.x - metrics.lineSpread)) < 1e-9, "\(layout.label)")
            #expect(cdn.crossing.y > maps.crossing.y, "\(layout.label)")
        }
    }

    @Test("where no street round what stands in its way can be reached, a line runs over the panel, as a last resort")
    func overPanelLastResort() throws {
        // dev beside home shuts the streets round photos for notes's line,
        // and dev's name and forge stand under notes, where a quarter turn
        // out of its bottom edge would go.
        for metrics in Self.sizes {
            let layout = Layout.lastResort(metrics)
            #expect(layout.geometry.plans["e1"]?.bends == [], "\(layout.label)")
            #expect(Set(Rules.overPanels(layout.world, layout.index, layout.geometry, layout.routes).keys) == ["e1"], "\(layout.label)")
            #expect(Rules.wall(layout.world, layout.index, layout.geometry, layout.routes).isEmpty, "\(layout.label)")
        }
    }

    static func disjoint(_ rects: [CGRect]) -> Bool {
        for (i, a) in rects.enumerated() {
            for b in rects[(i + 1)...] where a.intersects(b) { return false }
        }
        return true
    }
}

extension Layout {
    /// A layout of `world` from each app's top-left corner (`places`, in
    /// world units): each group framed round its panels and each instance
    /// walled round its groups with `metrics`' insets, its gates where the
    /// map puts them, and its lines planned. FarCast's own groups have no
    /// place, nor has an app `places` leaves out.
    init(_ name: String, _ world: World, places: [String: CGPoint], metrics: MapMetrics) {
        let groupInset = metrics.groupInset, wallInset = metrics.territoryInset
        var apps: [String: CGRect] = [:]
        var groups: [String: WorldGeometry.GroupFrame] = [:]
        var territories: [String: WorldGeometry.Territory] = [:]
        for instance in world.instances {
            var content = CGRect.null
            for group in instance.groups where !group.isSystem {
                var panels = CGRect.null
                for app in group.apps {
                    guard let place = places[app.id] else { continue }
                    let rect = CGRect(origin: place, size: metrics.panel)
                    apps[app.id] = rect
                    panels = panels.union(rect)
                }
                guard !panels.isNull else { continue }
                let frame = CGRect(
                    x: panels.minX - groupInset.side,
                    y: panels.minY - groupInset.top,
                    width: panels.width + 2 * groupInset.side,
                    height: panels.height + groupInset.top + groupInset.bottom
                )
                groups[group.id] = WorldGeometry.GroupFrame(
                    frame: frame,
                    header: CGRect(x: frame.minX, y: frame.minY, width: frame.width, height: groupInset.top)
                )
                content = content.union(frame)
            }
            guard !content.isNull else { continue }
            let wall = CGRect(
                x: content.minX - wallInset.side,
                y: content.minY - wallInset.top,
                width: content.width + 2 * wallInset.side,
                height: content.height + wallInset.top + wallInset.bottom
            )
            let y0 = wall.minY + wallInset.top, y1 = max(y0, wall.maxY - metrics.gateFoot)
            territories[instance.id] = WorldGeometry.Territory(
                frame: wall,
                header: CGRect(x: wall.minX, y: wall.minY, width: wall.width, height: wallInset.top),
                inGate: WorldGeometry.Gate(x: wall.minX, y0: y0, y1: y1),
                outGate: WorldGeometry.Gate(x: wall.maxX, y0: y0, y1: y1)
            )
        }
        let geometry = WorldGeometry(
            world: world, index: WorldIndex(world), apps: apps, groups: groups, territories: territories, metrics: metrics
        )
        self.init(name, world, geometry: geometry)
    }

    /// The top-left corner of `cell`'s panel in a grid laid out for
    /// `metrics` whose wall's top is `top`, as the map puts its grids.
    static func corner(_ cell: Cell, top: CGFloat, metrics: MapMetrics) -> CGPoint {
        CGPoint(
            x: metrics.territoryInset.side + metrics.groupInset.side + CGFloat(cell.col) * metrics.pitch.width,
            y: top + metrics.territoryInset.top + metrics.groupInset.top + CGFloat(cell.row) * metrics.pitch.height
        )
    }

    /// The cells atlas's apps stand on where the wide gates were designed:
    /// home over dev at the right, shop along atlas's foot, and the top
    /// left empty.
    static let designedCells: [String: Cell] = [
        "atlas/home/notes": Cell(col: 2, row: 0), "atlas/home/photos": Cell(col: 3, row: 0),
        "atlas/dev/forge": Cell(col: 2, row: 1),
        "atlas/shop/web": Cell(col: 0, row: 2), "atlas/shop/api": Cell(col: 1, row: 2), "atlas/shop/worker": Cell(col: 2, row: 2),
    ]

    /// The cells the standard arrangement puts atlas's apps on: home's and
    /// dev's on the first row, shop's on the second.
    static let standardCells: [String: Cell] = [
        "atlas/home/notes": Cell(col: 0, row: 0), "atlas/home/photos": Cell(col: 1, row: 0),
        "atlas/dev/forge": Cell(col: 2, row: 0),
        "atlas/shop/web": Cell(col: 0, row: 1), "atlas/shop/api": Cell(col: 1, row: 1), "atlas/shop/worker": Cell(col: 2, row: 1),
    ]

    /// borealis's lab: wiki, then renderer, on one row.
    static let labCells: [String: Cell] = ["borealis/lab/wiki": Cell(col: 0, row: 0), "borealis/lab/renderer": Cell(col: 1, row: 0)]

    /// Each app's top-left corner for `metrics`: atlas's apps on `atlas`'s
    /// cells, borealis's on lab's, borealis's wall two instance gaps below
    /// the foot of atlas's, clear of atlas's hosts; then `moves`, each a
    /// world point, applied.
    static func places(atlas: [String: Cell], metrics: MapMetrics, moving moves: (inout [String: CGPoint]) -> Void = { _ in }) -> [String: CGPoint] {
        var places: [String: CGPoint] = [:]
        for (app, cell) in atlas { places[app] = corner(cell, top: 0, metrics: metrics) }
        let rows = (atlas.values.map(\.row).max() ?? 0) + 1
        let atlasFoot = metrics.territoryInset.top + metrics.groupInset.top + CGFloat(rows) * metrics.panel.height
            + CGFloat(rows - 1) * metrics.cellGap + metrics.groupInset.bottom + metrics.territoryInset.bottom
        for (app, cell) in labCells { places[app] = corner(cell, top: atlasFoot + 2 * metrics.instanceGap, metrics: metrics) }
        moves(&places)
        return places
    }

    /// The flush layouts' names, each with the app whose line is in the way
    /// and the panel 20 units right of it.
    static let flush: [String: (String, String)] = [
        "notes flush against photos": ("atlas/home/notes", "atlas/home/photos"),
        "wiki flush against renderer": ("borealis/lab/wiki", "borealis/lab/renderer"),
        "photos flush against notes: two lines leave one edge": ("atlas/home/photos", "atlas/home/notes"),
    ]

    /// Apps flush against the panel in their line's way, 20 units from it,
    /// whose lines leave through their bottom edge, one app's two lines
    /// among them: photos moved left to 20 units from notes where the wide
    /// gates were designed, renderer to 20 units from wiki, and notes to 20
    /// units right of photos; at each of `PlannerRectTests.sizes`.
    static let rects: [Layout] = {
        guard let world = try? Fixtures.world() else { return [] }
        return PlannerRectTests.sizes.flatMap { metrics -> [Layout] in
            let flushGap = 20 * metrics.unit
            func right(of left: String, _ mover: String) -> (inout [String: CGPoint]) -> Void {
                { places in
                    guard let a = places[left] else { return }
                    places[mover] = CGPoint(x: a.x + metrics.panel.width + flushGap, y: a.y)
                }
            }
            return [
                Layout("notes flush against photos", world, places: places(
                    atlas: designedCells, metrics: metrics, moving: right(of: "atlas/home/notes", "atlas/home/photos")
                ), metrics: metrics),
                Layout("wiki flush against renderer", world, places: places(
                    atlas: standardCells, metrics: metrics, moving: right(of: "borealis/lab/wiki", "borealis/lab/renderer")
                ), metrics: metrics),
                Layout("photos flush against notes: two lines leave one edge", world, places: places(
                    atlas: designedCells, metrics: metrics, moving: right(of: "atlas/home/photos", "atlas/home/notes")
                ), metrics: metrics),
            ]
        }
    }()

    /// Layouts that take the planner's rarer ways no layout of cells does,
    /// at the reference size: two bends the same way that become one, and a
    /// bend kept from being steep.
    ///
    /// For the first, photos a fifth of a panel higher than notes and forge
    /// a tenth lower, shop half a pitch lower, out of their way: notes's
    /// line passes under photos, then under forge. For the second, photos 40
    /// units right of notes, where the wide gates were designed, its top
    /// 120 units below notes's top, and forge two cells right and a row
    /// lower, clear of home's frame and of both streets round photos.
    static let rarer: [Layout] = {
        guard let world = try? Fixtures.world() else { return [] }
        let metrics = MapMetrics.reference
        let h = metrics.panel.height
        return [
            Layout("photos higher, forge lower: two bends become one", world, places: places(atlas: standardCells, metrics: metrics) { p in
                guard let notes = p["atlas/home/notes"], let photos = p["atlas/home/photos"], let forge = p["atlas/dev/forge"] else { return }
                p["atlas/home/photos"] = CGPoint(x: photos.x, y: notes.y - 0.2 * h)
                p["atlas/dev/forge"] = CGPoint(x: forge.x, y: notes.y + 0.1 * h)
                for id in ["atlas/shop/web", "atlas/shop/api", "atlas/shop/worker"] {
                    if let q = p[id] { p[id] = CGPoint(x: q.x, y: q.y + 0.5 * metrics.pitch.height) }
                }
            }, metrics: metrics),
            Layout("photos 40 right of notes, notes 120 higher: a steep bend costs more", world, places: places(
                atlas: designedCells.merging(["atlas/dev/forge": Cell(col: 4, row: 2)]) { $1 }, metrics: metrics
            ) { p in
                guard let notes = p["atlas/home/notes"] else { return }
                p["atlas/home/photos"] = CGPoint(x: notes.x + metrics.panel.width + 40 * metrics.unit, y: notes.y + 120 * metrics.unit)
            }, metrics: metrics),
        ]
    }()

    /// Dev beside home, where the wide gates were designed: forge 240 units
    /// right of notes, dev's frame 20 units below home's, so forge stands
    /// under notes.
    static func lastResort(_ metrics: MapMetrics) -> Layout {
        let world = (try? Fixtures.world()) ?? World(instances: [])
        return Layout("dev beside home", world, places: places(atlas: designedCells, metrics: metrics) { places in
            guard let notes = places["atlas/home/notes"] else { return }
            let inset = metrics.groupInset
            places["atlas/dev/forge"] = CGPoint(
                x: notes.x + 240 * metrics.unit,
                y: notes.y + metrics.panel.height + inset.bottom + 20 * metrics.unit + inset.top
            )
        }, metrics: metrics)
    }
}
