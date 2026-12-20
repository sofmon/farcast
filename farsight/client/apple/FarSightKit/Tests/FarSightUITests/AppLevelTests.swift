import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
@testable import FarSightCore
import FarSightFixtures

/// An app's level by the camera's scale (`AppLevel`, `MapLevels`), and the
/// names the map writes at small scales: a marker's (`MarkerNamePlace`) and
/// a group's (`GroupHeader.shown`).
///
/// `AppLevel` is a pure function of the scale, the drawn size and the
/// screen's width, so each screen's numbers need no world laid out for it:
/// an app's panel is the screen's size, so it is drawn the screen's size
/// times the scale.
@Suite("App levels by scale")
struct AppLevelTests {
    /// The level of an app whose panel is `screen`'s size, at `scale`.
    static func level(_ scale: CGFloat, on screen: CGSize) -> AppLevel {
        AppLevel(scale: scale, drawn: CGSize(width: screen.width * scale, height: screen.height * scale), screenWidth: screen.width)
    }

    @Test("on an upright iPhone, 402 × 874: full from 0.4; a still frame from 0.16, not at 0.15, where it is drawn 60.3 points wide, under 64; below, a marker, never a glance, which needs 90 points across, at 0.224")
    func phoneUpright() {
        let phone = CGSize(width: 402, height: 874)
        #expect(Self.level(0.4, on: phone) == .full)
        // Drawn 160.8 × 349.5.
        #expect(Self.level(0.3999, on: phone) == .still)
        // 0.16 × 402 = 64.3 points wide, at least 64.
        #expect(Self.level(0.16, on: phone) == .still)
        // 0.15 × 402 = 60.3 points wide, under 64: the floor makes 0.15 to
        // 0.159 a marker on this screen.
        #expect(Self.level(0.15, on: phone) == .marker)
        #expect(Self.level(0.149, on: phone) == .marker)
        // A glance needs max(90, 0.08 × 402 = 32.2) = 90 points across:
        // scale 90 / 402 = 0.224, past the still frame's.
        #expect(MapLevels.glanceWidth(screenWidth: phone.width) == 90)
        for k in 0..<150 {
            #expect(Self.level(CGFloat(k) / 1000, on: phone) != .glance, "at \(k) / 1000")
        }
    }

    @Test("in a 1440 × 900 Mac window: a glance from 0.09334, where it is drawn 84 points tall, to 0.1499; a marker at 0.0933, 83.97 tall; a still frame at 0.15")
    func macWindow() {
        let mac = CGSize(width: 1440, height: 900)
        // A glance needs max(90, 0.08 × 1440) = 115.2 points across, scale
        // 0.08, and 84 tall, scale 84 / 900 = 0.09333: the height binds.
        #expect(MapLevels.glanceWidth(screenWidth: mac.width) == 115.2)
        #expect(Self.level(0.09334, on: mac) == .glance)
        #expect(Self.level(0.1499, on: mac) == .glance)
        #expect(Self.level(0.0933, on: mac) == .marker)
        #expect(Self.level(0.15, on: mac) == .still)
        #expect(Self.level(0.3999, on: mac) == .still)
        #expect(Self.level(0.4, on: mac) == .full)
    }

    @Test("on an iPhone on its side, 874 × 402: no glance, which needs 84 points down, at 0.209, past the still frame's 0.15: a marker at 0.149, a still frame at 0.15")
    func phoneOnItsSide() {
        let phone = CGSize(width: 874, height: 402)
        // Drawn 130.2 × 59.9: too short for a glance's name, state and cost.
        #expect(Self.level(0.149, on: phone) == .marker)
        // Drawn 131.1 wide, at least 64.
        #expect(Self.level(0.15, on: phone) == .still)
        for k in 0..<150 {
            #expect(Self.level(CGFloat(k) / 1000, on: phone) != .glance, "at \(k) / 1000")
        }
    }

    @Test("on a 2560 × 1080 screen, where a glance's width binds: a marker at 0.079, drawn 202.2 wide, under 0.08 × 2560 = 204.8, though 85.3 tall; a glance at 0.0801, drawn 205.1 × 86.5")
    func wideScreen() {
        let wide = CGSize(width: 2560, height: 1080)
        #expect(MapLevels.glanceWidth(screenWidth: wide.width) == 204.8)
        #expect(Self.level(0.079, on: wide) == .marker)
        #expect(Self.level(0.0801, on: wide) == .glance)
    }

    @Test("on the map, every app's panel on screen is drawn full at 0.4, under its title bar, and none is at 0.399, where each is a still frame under its name tag")
    func fullOnTheMap() throws {
        let viewport = CGSize(width: 1440, height: 900)
        let model = WorldModel(world: try Fixtures.world())
        model.viewportChanged(to: viewport)
        let atlas = try #require(model.geometry.territories["atlas"]).frame
        let screen = CGRect(origin: .zero, size: viewport)
        for (scale, full) in [(MapLevels.full, true), (0.399, false)] as [(CGFloat, Bool)] {
            try RenderHarness.put(model, at: CGPoint(x: atlas.midX, y: atlas.midY), scale: scale)
            let seen = NameKnockoutTests.Seen()
            _ = try WallpaperTests.render(WorldViewport(model: model, wallpapers: []).overMapNames { seen.record($0) }, size: viewport)
            // The panels the map draws: those that meet the screen grown by
            // 60 points.
            let drawn = model.appOrder.compactMap { app in
                model.geometry.apps[app.id].map { (app.id, model.camera.screen($0, in: viewport)) }
            }
            .filter { $0.1.intersects(screen.insetBy(dx: -60, dy: -60)) }
            #expect(drawn.count >= 4, "at \(scale): \(drawn.count) panels drawn")
            for (id, rect) in drawn {
                let bar = CGRect(x: rect.minX, y: rect.minY, width: rect.width, height: AppPanel.titleBarHeight)
                let hasBar = seen.frames.hard.contains { NameKnockoutTests.same($0, bar) }
                let hasTag = seen.frames.hard.contains { abs($0.minX - (rect.minX + 6)) < 0.5 && abs($0.minY - (rect.minY + 6)) < 0.5 && abs($0.height - 20) < 0.5 }
                #expect(hasBar == full && hasTag == !full, "\(id) at \(scale): title bar \(hasBar), name tag \(hasTag)")
            }
        }
    }

    @Test("a marker's name: under it while the gap between cells is drawn at least 16 points and the room under the marker holds it, 16 points, else inside it where it is drawn at least 34 × 20 points, else none; on the map at the scales either side of each change, under a marker with a panel of its group a cell under it, inside one whose group's frame border lies under it")
    func markerNames() throws {
        #expect(MarkerNamePlace(cellGap: 16, marker: CGSize(width: 10, height: 10)) == .under)
        #expect(MarkerNamePlace(cellGap: 15.9, marker: CGSize(width: 34, height: 20)) == .inside)
        #expect(MarkerNamePlace(cellGap: 15.9, marker: CGSize(width: 33.9, height: 20)) == .none)
        #expect(MarkerNamePlace(cellGap: 15.9, marker: CGSize(width: 34, height: 19.9)) == .none)
        // The room under the marker: 16 points, where the name and the
        // margin no line is drawn in round it end.
        #expect(MarkerNamePlace.underReach == 16)
        #expect(MarkerNamePlace(cellGap: 16, marker: CGSize(width: 10, height: 10), below: 16) == .under)
        #expect(MarkerNamePlace(cellGap: 16, marker: CGSize(width: 34, height: 20), below: 15.9) == .inside)
        #expect(MarkerNamePlace(cellGap: 40, marker: CGSize(width: 33.9, height: 20), below: 15.9) == .none)
        // A room drawn: a frame's at the scale; a line's by its nearer
        // edge, half a lifted line (2 × 1.4) and its casing (3).
        #expect(abs(MarkerNamePlace.lineReach - 2.9) < 1e-12)
        #expect(MarkerNamePlace.Room(frames: 200, lines: 300).drawn(at: 0.1) == 20)
        #expect(abs(MarkerNamePlace.Room(frames: 400, lines: 200).drawn(at: 0.1) - 17.1) < 1e-9)

        // On the map, in the smallest Mac window, its panels the window's
        // size, 667 × 460, with 119.6 units between cells (0.26 of 460),
        // renderer laid a cell under wiki: wiki's name is under it from
        // 16 / 119.6 = 0.1338, renderer's panel, a cell gap under wiki's
        // foot, the first thing there; photos's group's frame border stands
        // 0.06 of 460 = 27.6 units under its foot, drawn 3.7 points at
        // 0.135, so its name is inside it there. Inside from 34 / 667 =
        // 0.0510, the width binding (20 / 460 = 0.0435); none below. Under
        // a still frame's 0.15 and drawn under 84 points tall, each is a
        // marker.
        let viewport = WorldScreen.minimumWindow
        let world = try Fixtures.world()
        let suite = "farsight.tests.\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let store = ArrangementStore(defaults: defaults)
        var arrangement = Arrangement.standard(for: world)
        arrangement.appOffsets["borealis/lab/renderer"] = Arrangement.Cell(col: 0, row: 1)
        store.save(arrangement)
        let model = WorldModel(world: world, store: store)
        try #require(model.arrangement == arrangement)
        model.viewportChanged(to: viewport)
        let under = 16 / model.metrics.cellGap, inside = max(34 / model.metrics.panel.width, 20 / model.metrics.panel.height)
        #expect(abs(under - 0.1338) < 0.0001 && abs(inside - 0.0510) < 0.0001, "\(under), \(inside)")
        // The rooms, from the geometry: under wiki, renderer's panel, a cell
        // gap down, and no line running level nearer; under photos, its
        // group's frame border.
        let wiki = try #require(model.nameRooms["borealis/lab/wiki"]), photos = try #require(model.nameRooms["atlas/home/photos"])
        #expect(abs(wiki.frames - model.metrics.cellGap) < 1e-9 && wiki.lines >= model.metrics.cellGap, "\(wiki)")
        #expect(abs(photos.frames - model.metrics.groupInset.bottom) < 1e-9, "\(photos)")
        let cases: [(CGFloat, MarkerNamePlace, MarkerNamePlace)] = [
            (under * 1.01, .under, .inside), (under * 0.99, .inside, .inside), (inside * 1.01, .inside, .inside), (inside * 0.99, .none, .none),
        ]
        for (scale, wikiPlace, photosPlace) in cases {
            for (id, place) in [("borealis/lab/wiki", wikiPlace), ("atlas/home/photos", photosPlace)] {
                let app = try #require(model.geometry.apps[id])
                try RenderHarness.put(model, at: CGPoint(x: app.midX, y: app.midY), scale: scale)
                let marker = model.camera.screen(app, in: viewport)
                #expect(AppLevel(scale: scale, drawn: marker.size, screenWidth: viewport.width) == .marker, "\(id) at \(scale)")
                let below = try #require(model.nameRooms[id]).drawn(at: scale)
                #expect(MarkerNamePlace(cellGap: model.metrics.cellGap * scale, marker: marker.size, below: below) == place, "\(id) at \(scale)")
                let seen = NameKnockoutTests.Seen()
                _ = try WallpaperTests.render(WorldViewport(model: model, wallpapers: []).overMapNames { seen.record($0) }, size: viewport)
                // Centred under the marker, its foot 14 points below the
                // marker's; or centred on it.
                let found = seen.frames.hard.filter { abs($0.midX - marker.midX) < 0.5 && abs($0.maxY - (marker.maxY + 14)) < 0.5 }
                let on = seen.frames.hard.filter { abs($0.midX - marker.midX) < 0.5 && abs($0.midY - marker.midY) < 0.5 && $0.width <= marker.width - 4 + 0.5 }
                #expect(found.count == (place == .under ? 1 : 0) && on.count == (place == .inside ? 1 : 0), "\(id): \(place) at \(scale): \(found), \(on)")
            }
        }
    }

    @Test("the room under each panel is the nearest frame border, panel or card and the nearest line running level within half the map's shorter side under its foot, as a scan of every frame, card and line point finds it: on the fixture at every size, crowded with lines, and on a world of eleven instances")
    func roomsAsEveryPointFindsThem() throws {
        /// The room under each panel by the rule, scanning every frame,
        /// card and line point for each panel.
        func scanned(_ geometry: WorldGeometry, _ routes: [String: Route]) -> [String: MarkerNamePlace.Room] {
            let reach = MarkerNamePlace.Room.reach * geometry.metrics.u
            let frames = geometry.groups.values.map(\.frame) + geometry.territories.values.map(\.frame)
            let cards = Array(geometry.apps.values) + Array(geometry.hosts.values) + Array(geometry.devices.values)
            let points = MarkerNamePlace.levelPoints(routes)
            var rooms: [String: MarkerNamePlace.Room] = [:]
            for (id, panel) in geometry.apps {
                let foot = panel.maxY
                let across = { (lo: CGFloat, hi: CGFloat) in hi > panel.minX && lo < panel.maxX }
                var room = MarkerNamePlace.Room(frames: reach, lines: reach)
                for frame in frames where across(frame.minX, frame.maxX) {
                    for edge in [frame.minY, frame.maxY] where edge >= foot { room.frames = min(room.frames, edge - foot) }
                }
                for card in cards where card != panel && card.minY >= foot && across(card.minX, card.maxX) {
                    room.frames = min(room.frames, card.minY - foot)
                }
                for point in points where point.y >= foot - 1e-9 && point.x >= panel.minX && point.x <= panel.maxX {
                    room.lines = min(room.lines, max(point.y - foot, 0))
                }
                rooms[id] = room
            }
            return rooms
        }
        let fixture = try Fixtures.world()
        var crowded = fixture
        for n in 0..<24 {
            crowded.connections.append(Connection(id: "s\(n)", from: .app("atlas/home/notes"), to: .host("sync"), kind: .egress, evidence: .observed, label: ""))
        }
        // Eleven instances: atlas copied ten times under new ids.
        var eleven = fixture
        let atlas = try #require(fixture.instances.first { $0.id == "atlas" })
        let index = WorldIndex(fixture)
        for n in 1..<10 {
            let id = "atlas\(n)"
            let renamed = { (s: String) in s.hasPrefix("atlas/") ? id + "/" + s.dropFirst("atlas/".count) : s }
            var copy = atlas
            copy.id = id
            for g in copy.groups.indices {
                copy.groups[g].id = renamed(copy.groups[g].id)
                for a in copy.groups[g].apps.indices { copy.groups[g].apps[a].id = renamed(copy.groups[g].apps[a].id) }
            }
            eleven.instances.append(copy)
            for host in fixture.hosts where host.instanceID == "atlas" {
                var h = host
                h.id = "\(id)-\(host.id)"
                h.instanceID = id
                eleven.hosts.append(h)
            }
            for connection in fixture.connections where index.instanceID(of: connection) == "atlas" {
                var c = connection
                c.id = "\(id)-\(connection.id)"
                let moved = { (end: Endpoint) -> Endpoint in
                    switch end {
                    case .app(let a): .app(renamed(a))
                    case .host(let h): .host("\(id)-\(h)")
                    case .device(let d): .device(d)
                    }
                }
                c.from = moved(connection.from)
                c.to = moved(connection.to)
                eleven.connections.append(c)
            }
        }
        try eleven.validate()
        #expect(eleven.instances.count == 11)
        let sizes = [CGSize(width: 402, height: 874), CGSize(width: 874, height: 402), CGSize(width: 834, height: 1210), CGSize(width: 1440, height: 900), WorldScreen.minimumWindow]
        var compared = 0, nearer = 0
        for (name, world) in [("fixture", fixture), ("crowded", crowded), ("eleven", eleven)] {
            let index = WorldIndex(world)
            for size in name == "eleven" ? [CGSize(width: 1440, height: 900)] : sizes {
                let geometry = WorldGeometry(world: world, index: index, arrangement: .standard(for: world), metrics: MapMetrics(viewport: size))
                let routes = Router.routes(world: world, index: index, geometry: geometry)
                let rooms = MarkerNamePlace.rooms(geometry: geometry, routes: routes)
                let expected = scanned(geometry, routes)
                #expect(rooms == expected, "\(name) at \(size)")
                compared += expected.count
                nearer += expected.values.filter { $0.lines < MarkerNamePlace.Room.reach * geometry.metrics.u }.count
            }
        }
        // The fixture's panels at five sizes, twice, and the eleven
        // instances' at one; lines run level within reach under some of
        // them, so the scan has something to find.
        #expect(compared > 100 && nearer > 10, "\(compared) rooms, \(nearer) with a line within reach")

        // A line running level across notes's panel at its foot, at 0.4u
        // under it, past half the reach, and at 0.7u, past the reach: the
        // room the scan finds, 0, 0.4u and the reach, in every case.
        let metrics = MapMetrics(viewport: CGSize(width: 1440, height: 900))
        let geometry = WorldGeometry(world: fixture, index: WorldIndex(fixture), arrangement: .standard(for: fixture), metrics: metrics)
        let notes = try #require(geometry.apps["atlas/home/notes"])
        let reach = MarkerNamePlace.Room.reach * metrics.u
        for (depth, room) in [(CGFloat(0), CGFloat(0)), (0.4 * metrics.u, 0.4 * metrics.u), (0.7 * metrics.u, reach)] {
            let y = notes.maxY + depth
            let a = CGPoint(x: notes.minX + 10, y: y), b = CGPoint(x: notes.maxX - 10, y: y)
            let line = Route.Segment(start: a, control1: CGPoint(x: (2 * a.x + b.x) / 3, y: y), control2: CGPoint(x: (a.x + 2 * b.x) / 3, y: y), end: b)
            let routes = ["level": Route(segments: [line], end: .arrow, labelPoint: b, labelPlacement: .leading)]
            let rooms = MarkerNamePlace.rooms(geometry: geometry, routes: routes)
            #expect(rooms == scanned(geometry, routes), "at \(depth)")
            #expect(abs((rooms["atlas/home/notes"]?.lines ?? -1) - room) < 1e-6, "at \(depth): \(String(describing: rooms["atlas/home/notes"]))")
        }
    }

    @Test("a group's name is drawn where its header band is drawn at least 9 points tall and the group at least 60 wide: not at 8.9 points, and at 9")
    func groupNames() throws {
        #expect(!GroupHeader.shown(band: 8.9, frameWidth: 100))
        #expect(GroupHeader.shown(band: 9, frameWidth: 100))
        #expect(!GroupHeader.shown(band: 9, frameWidth: 59.9))
        #expect(GroupHeader.shown(band: 9, frameWidth: 60))

        // On the map: the scale at which home's band, 0.14 of 740 units, is
        // drawn 8.9 points, and the one at which it is drawn 9.
        let viewport = CGSize(width: 1440, height: 900)
        let model = WorldModel(world: try Fixtures.world())
        model.viewportChanged(to: viewport)
        let home = try #require(model.geometry.groups["atlas/home"])
        #expect(home.header.height == model.metrics.groupInset.top)
        for (band, shown) in [(8.9, false), (9, true)] as [(CGFloat, Bool)] {
            let scale = band / model.metrics.groupInset.top
            try RenderHarness.put(model, at: CGPoint(x: home.frame.midX, y: home.frame.midY), scale: scale)
            let header = model.camera.screen(home.header, in: viewport)
            #expect(abs(header.height - band) < 1e-9 && model.camera.screen(home.frame, in: viewport).width >= 60, "at \(scale)")
            let seen = NameKnockoutTests.Seen()
            _ = try WallpaperTests.render(WorldViewport(model: model, wallpapers: []).overMapNames { seen.record($0) }, size: viewport)
            // What is written on the band, from its leading inset, centred
            // down it.
            let inset = min(max(60 * model.metrics.unit * scale, 6), 24)
            let named = seen.frames.hard.contains { abs($0.minX - (header.minX + inset)) < 0.5 && abs($0.midY - header.midY) < 0.5 }
            #expect(named == shown, "band \(band): \(named)")
        }
    }
}
