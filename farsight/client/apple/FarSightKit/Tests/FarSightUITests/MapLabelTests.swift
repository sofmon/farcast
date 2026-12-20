import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures
#if os(macOS)
import AppKit
#endif

/// The map's labels at small scales: a marker's name drawn under it only
/// where the room under its foot holds the name clear of what stands there
/// (`MarkerNamePlace.Room`); the labels of the lines inside a wall never
/// over one another, a group's header or an application's name
/// (`ConnectionLayer.placeLabels`); and a group's header, where its band is
/// too small for its name, still its move handle and its element for
/// VoiceOver (`GroupHeader`).
@Suite("The map's labels at small scales")
struct MapLabelTests {
    /// The windows the map is laid out for, each its own size and the HUD
    /// layout it would have: an iPhone upright and on its side, an iPad
    /// upright, a Mac window, the Mac's smallest, and the reference size.
    static let windows: [(size: CGSize, compact: Bool, short: Bool)] = [
        (CGSize(width: 402, height: 874), true, false), (CGSize(width: 874, height: 402), true, true),
        (CGSize(width: 834, height: 1210), false, false), (CGSize(width: 1440, height: 900), false, false),
        (WorldScreen.minimumWindow, false, false), (CGSize(width: 1120, height: 740), false, false),
    ]

    /// A model of the fixture laid out for `size`'s window (`viewportChanged`).
    static func model(_ size: CGSize, compact: Bool = false, short: Bool = false, arrangement: Arrangement? = nil) throws -> WorldModel {
        let world = try Fixtures.world()
        var store: ArrangementStore?
        if let arrangement {
            let suite = "farsight.tests.\(UUID().uuidString)"
            let defaults = try #require(UserDefaults(suiteName: suite))
            store = ArrangementStore(defaults: defaults)
            store?.save(arrangement)
        }
        let model = WorldModel(world: world, store: store)
        if let arrangement { try #require(model.arrangement == arrangement) }
        model.layoutChanged(compact: compact, short: short)
        model.viewportChanged(to: size)
        return model
    }

    /// The names the map draws at its camera.
    static func names(_ model: WorldModel) throws -> MapNames.Frames {
        let seen = NameKnockoutTests.Seen()
        _ = try WallpaperTests.render(WorldViewport(model: model, wallpapers: []).overMapNames { seen.record($0) }, size: model.viewport)
        return seen.frames
    }

    /// Each shown group's header's drawn words, by group, as `GroupHeader`
    /// lays them out: from the band's leading inset, centred down it.
    static func headers(_ model: WorldModel, in frames: MapNames.Frames) -> [String: CGRect] {
        let camera = model.camera
        var found: [String: CGRect] = [:]
        for group in model.groupOrder {
            guard let frame = model.geometry.groups[group.id] else { continue }
            let header = camera.screen(frame.header, in: model.viewport)
            guard GroupHeader.shown(band: header.height, frameWidth: camera.screen(frame.frame, in: model.viewport).width) else { continue }
            let inset = min(max(60 * model.metrics.unit * camera.scale, 6), 24)
            found[group.id] = frames.hard.first { abs($0.minX - (header.minX + inset)) < 0.5 && abs($0.midY - header.midY) < 0.5 }
        }
        return found
    }

    /// Each marker's place for its name by the rule, and by the cell gap
    /// alone, the prototype's, and its name's frame where the map draws one.
    static func markerNames(_ model: WorldModel, in frames: MapNames.Frames) -> [(id: String, marker: CGRect, place: MarkerNamePlace, byGap: MarkerNamePlace, name: CGRect?)] {
        let camera = model.camera
        let screen = CGRect(origin: .zero, size: model.viewport)
        var found: [(id: String, marker: CGRect, place: MarkerNamePlace, byGap: MarkerNamePlace, name: CGRect?)] = []
        for app in model.appOrder {
            guard let world = model.geometry.apps[app.id] else { continue }
            let marker = camera.screen(world, in: model.viewport)
            guard screen.contains(marker),
                  AppLevel(scale: camera.scale, drawn: marker.size, screenWidth: model.viewport.width) == .marker else { continue }
            let gap = model.metrics.cellGap * camera.scale
            let place = MarkerNamePlace(cellGap: gap, marker: marker.size, below: model.nameRooms[app.id]?.drawn(at: camera.scale) ?? .infinity)
            let name: CGRect? = switch place {
            case .under: frames.hard.first { abs($0.midX - marker.midX) < 0.5 && abs($0.maxY - (marker.maxY + 14)) < 0.5 }
            case .inside: frames.hard.first { abs($0.midX - marker.midX) < 0.5 && abs($0.midY - marker.midY) < 0.5 && $0.width <= marker.width - 4 + 0.5 }
            case .none: nil
            }
            found.append((app.id, marker, place, MarkerNamePlace(cellGap: gap, marker: marker.size), name))
        }
        return found
    }

    @Test("at the world's view in a 1120 × 740 window, about 0.099, in a 1440 × 900 one and in a 900 × 700 one, and at the scales of the 1440 × 900 and 900 × 700 windows where the cell gap would hold a name under a marker, no marker's name lies on a group's header, its name, source or capsule; a name lies under its marker only where nothing drawn stands within 16 points under the marker's foot: no frame border, panel, card, name or line running level")
    func markerNamesClearOfHeaders() throws {
        var changed = 0, checked = 0
        // Where the cell gap would hold a name under a marker, from 16
        // points of gap to where apps turn glances or still frames: none
        // in the 1120 × 740 window (from 16 / 192.4 = 0.083 to 90 / 1120 =
        // 0.080); from 16 / 234 = 0.068 to 0.08 in the 1440 × 900 one; and
        // from 16 / 182 = 0.088 to 90 / 900 = 0.1 in the 900 × 700 one, a
        // band beside the 1440 window's, at panels nearer the reference's.
        let cases = [CGSize(width: 1120, height: 740), CGSize(width: 1440, height: 900), CGSize(width: 900, height: 700)]
        for size in cases {
            let model = try Self.model(size)
            model.show(.world)
            var cameras = [model.camera]
            // Where a marker's name would go under it by the cell gap alone:
            // from 16 points of gap to where apps turn glances or still
            // frames, about shop's header.
            let lo = MarkerNamePlace.underReach / model.metrics.cellGap
            let hi = min(MapLevels.glanceLeastHeight / model.metrics.panel.height, MapLevels.still, MapLevels.glanceWidth(screenWidth: size.width) / model.metrics.panel.width)
            let shop = try #require(model.geometry.groups["atlas/shop"]).frame
            for k in [0.1, 0.5, 0.9] where lo < hi {
                cameras.append(Camera(center: CGPoint(x: shop.midX, y: shop.minY), scale: lo + (hi - lo) * k))
            }
            for camera in cameras {
                try RenderHarness.put(model, at: camera.center, scale: camera.scale)
                let at = "\(size) at \(model.camera.scale)"
                let frames = try Self.names(model)
                let headers = Self.headers(model, in: frames)
                let markers = Self.markerNames(model, in: frames)
                for marker in markers {
                    checked += 1
                    if marker.byGap == .under && marker.place != .under { changed += 1 }
                    if marker.place != .none { #expect(marker.name != nil, "\(at): \(marker.id)'s name, \(marker.place), is not drawn") }
                    guard let name = marker.name else { continue }
                    for (group, header) in headers {
                        #expect(!name.intersects(header), "\(at): \(marker.id)'s name \(name) on \(group)'s header \(header)")
                    }
                    guard marker.place == .under else { continue }
                    // Under its marker: no other name, frame border or card
                    // within the name and its margin, nor a line running
                    // level there.
                    let clear = name.insetBy(dx: -2, dy: -2)
                    #expect(!frames.hard.contains { $0 != name && $0.intersects(clear) }, "\(at): \(marker.id)'s name meets a name")
                    let edges = (model.geometry.groups.values.map(\.frame) + model.geometry.territories.values.map(\.frame)).flatMap { frame in
                        let drawn = model.camera.screen(frame, in: size)
                        return [CGRect(x: drawn.minX, y: drawn.minY, width: drawn.width, height: 0), CGRect(x: drawn.minX, y: drawn.maxY, width: drawn.width, height: 0)]
                    }
                    #expect(!edges.contains { $0.minX < clear.maxX && $0.maxX > clear.minX && $0.minY > clear.minY && $0.minY < clear.maxY }, "\(at): \(marker.id)'s name on a frame border")
                    for (id, route) in model.routes {
                        let level = route.segments.flatMap { segment in
                            (0..<48).compactMap { k -> CGPoint? in
                                let p = model.camera.screen(segment.point(at: CGFloat(k) / 48), in: size)
                                let q = model.camera.screen(segment.point(at: CGFloat(k + 1) / 48), in: size)
                                return abs(q.y - p.y) < abs(q.x - p.x) ? CGPoint(x: (p.x + q.x) / 2, y: (p.y + q.y) / 2) : nil
                            }
                        }
                        #expect(!level.contains { clear.insetBy(dx: 0, dy: -MarkerNamePlace.lineReach).contains($0) }, "\(at): \(id) runs level under \(marker.id)'s name")
                    }
                }
            }
        }
        // Names the cell gap alone would put under their markers go inside
        // them: every group of the fixture has one row, so its frame's
        // border stands 0.06u under each marker's foot.
        #expect(changed > 0 && checked > 20, "\(changed) of \(checked) markers' names moved")
    }

    @Test("with renderer laid under wiki, wiki's name is under its marker where the cell gap holds it, in a 1440 × 900 window: renderer's panel, a cell gap down, is the first thing under it, and renderer's, over its group's frame border, is inside")
    func markerNameUnderWhereItFits() throws {
        let world = try Fixtures.world()
        var arrangement = Arrangement.standard(for: world)
        arrangement.appOffsets["borealis/lab/renderer"] = Arrangement.Cell(col: 0, row: 1)
        let size = CGSize(width: 1440, height: 900)
        let model = try Self.model(size, arrangement: arrangement)
        let lab = try #require(model.geometry.groups["borealis/lab"]).frame
        let lo = MarkerNamePlace.underReach / model.metrics.cellGap
        let hi = MapLevels.glanceLeastHeight / model.metrics.panel.height
        try #require(lo < hi)
        try RenderHarness.put(model, at: CGPoint(x: lab.midX, y: lab.midY), scale: (lo + hi) / 2)
        let markers = Self.markerNames(model, in: try Self.names(model))
        let wiki = try #require(markers.first { $0.id == "borealis/lab/wiki" }), renderer = try #require(markers.first { $0.id == "borealis/lab/renderer" })
        #expect(wiki.place == .under && wiki.name != nil, "\(wiki)")
        #expect(renderer.byGap == .under && renderer.place == .inside && renderer.name != nil, "\(renderer)")
    }

    @Test("on an iPhone, upright and on its side, at the world's, atlas's and borealis's views, every marker's name is placed as the cell gap alone places it")
    func phonesAsToday() throws {
        var markers = 0
        for (size, short) in [(CGSize(width: 402, height: 874), false), (CGSize(width: 874, height: 402), true)] {
            let model = try Self.model(size, compact: true, short: short)
            for level in [WorldModel.Target.world, .instance("atlas"), .instance("borealis")] {
                model.show(level)
                let frames = try Self.names(model)
                for marker in Self.markerNames(model, in: frames) {
                    markers += 1
                    #expect(marker.place == marker.byGap, "\(size) \(level): \(marker.id) \(marker.place), \(marker.byGap)")
                    if marker.place != .none { #expect(marker.name != nil, "\(size) \(level): \(marker.id)") }
                }
            }
        }
        #expect(markers >= 16, "\(markers) markers")
    }

    /// The labels the over tier places with `placeLabels`, as
    /// `ConnectionLayer` gathers them: each line shown, not dimmed, other
    /// than a device's line ending at its gate, where the camera's scale
    /// times the map's unit is over 0.1.
    static func lineLabels(_ model: WorldModel) -> [(route: Route, id: String, text: String)] {
        guard model.camera.scale * model.geometry.metrics.unit > 0.1 else { return [] }
        return model.world.connections.compactMap { connection in
            guard model.filter.shows(connection, focus: model.focus), let route = model.routes[connection.id] else { return nil }
            if case .device = connection.from, let plan = model.geometry.plans[connection.id], !plan.isEgress { return nil }
            return (route, connection.id, Display.name(connection.label))
        }
    }

    /// A label's chip size, as the map measures it, measured once.
    final class Sizes {
        var known: [String: CGSize] = [:]
        func size(_ text: String) -> CGSize {
            if let size = known[text] { return size }
            let size = (try? ArrivalTests.chipSize(text)) ?? .zero
            known[text] = size
            return size
        }
    }

    @Test("the lines' labels at six sizes, from the world's view to an app's: no chip overlaps another; none on a line inside a wall lies on a group's header or an app's name; each says its words, or only their first part, before ' · '; and they are placed the same in whatever order they are given")
    func lineLabels() throws {
        let sizes = Sizes()
        var centred = 0, shortened = 0, stacked = 0
        for window in Self.windows {
            let model = try Self.model(window.size, compact: window.compact, short: window.short)
            let shop = try #require(model.geometry.groups["atlas/shop"]).frame
            let levels: [WorldModel.Target] = [.world, .instance("atlas"), .instance("borealis"), .group("atlas/shop"), .app("atlas/shop/api")]
            for level in levels {
                model.show(level)
                var cameras = [model.camera]
                if level == .group("atlas/shop") {
                    cameras.append(Camera(center: CGPoint(x: shop.midX, y: shop.midY), scale: min(model.camera.scale * 2, Camera.scales.upperBound)))
                }
                for camera in cameras {
                    try RenderHarness.put(model, at: camera.center, scale: camera.scale)
                    let at = "\(window.size) \(level) at \(model.camera.scale)"
                    let frames = try Self.names(model)
                    let labels = Self.lineLabels(model)
                    let room = (model.metrics.host.height + model.metrics.hostGap) * model.camera.scale
                    let placed = ConnectionLayer.placeLabels(labels, size: sizes.size, names: frames.hard, room: room, camera: model.camera, viewport: window.size)
                    for (i, a) in placed.enumerated() {
                        for b in placed.dropFirst(i + 1) {
                            #expect(!a.rect.intersects(b.rect), "\(at): \(labels[a.index].id)'s chip \(a.rect) on \(labels[b.index].id)'s \(b.rect)")
                        }
                        guard labels[a.index].route.labelPlacement == .centered else { continue }
                        centred += 1
                        let full = labels[a.index].text
                        #expect(a.text == full || a.text == full.components(separatedBy: " · ").first, "\(at): \(a.text)")
                        if a.text != full { shortened += 1 }
                        if a.rect.midY != model.camera.screen(labels[a.index].route.labelPoint, in: window.size).y { stacked += 1 }
                        #expect(!frames.hard.contains { $0.intersects(a.rect) }, "\(at): \(labels[a.index].id)'s chip \(a.rect) on a name")
                    }
                    let reversed = ConnectionLayer.placeLabels(labels.reversed(), size: sizes.size, names: frames.hard, room: room, camera: model.camera, viewport: window.size)
                    #expect(reversed.map { labels.count - 1 - $0.index } == placed.map(\.index) && reversed.map(\.rect) == placed.map(\.rect), "\(at): placed by the order given")
                }
            }
        }
        // The chips that met were kept apart, stacked or shortened.
        #expect(centred > 20 && stacked > 0 && shortened > 0, "\(centred) chips on lines, \(stacked) stacked, \(shortened) shortened")
    }

    @Test("on an upright iPhone at atlas's view the map draws the two 'via FatLine' chips where their labels are placed, stacked one over the other, not overlapping")
    func lineLabelsDrawn() throws {
        let size = CGSize(width: 402, height: 874)
        let model = try Self.model(size, compact: true)
        model.show(.instance("atlas"))
        let frames = try Self.names(model)
        // e6's and e7's labels alone, and none.
        var labelled = model.world, blank = model.world
        for i in model.world.connections.indices {
            if !["e6", "e7"].contains(model.world.connections[i].id) { labelled.connections[i].label = "" }
            blank.connections[i].label = ""
        }
        let camera = model.camera
        let draw = { (world: World) throws in
            let m = WorldModel(world: world, store: nil)
            m.layoutChanged(compact: true)
            m.viewportChanged(to: size)
            try RenderHarness.put(m, at: camera.center, scale: camera.scale)
            return (try WallpaperTests.render(ConnectionLayer(model: m, camera: m.camera, viewport: size, tier: .over, knockouts: frames.hard), size: size), m)
        }
        let (drawn, with) = try draw(labelled)
        let (bare, _) = try draw(blank)
        let sizes = Sizes()
        let labels = Self.lineLabels(with).filter { !$0.text.isEmpty }
        try #require(labels.map(\.id).sorted() == ["e6", "e7"])
        let room = (with.metrics.host.height + with.metrics.hostGap) * with.camera.scale
        let placed = ConnectionLayer.placeLabels(labels, size: sizes.size, names: frames.hard, room: room, camera: with.camera, viewport: size)
        try #require(placed.count == 2, "\(placed)")
        #expect(!placed[0].rect.intersects(placed[1].rect) && placed[0].rect.midY < placed[1].rect.midY, "\(placed)")
        // Where the drawings differ, a chip is: inside the placed chips,
        // and at each one's middle.
        let union = placed.map { $0.rect.insetBy(dx: -1, dy: -1) }
        var stray = 0, hit = [false, false]
        for y in 0..<drawn.height {
            for x in 0..<drawn.width where NameKnockoutTests.differs(drawn.pixels.rgb(x, y), bare.pixels.rgb(x, y)) {
                let p = CGPoint(x: CGFloat(x) / 2 + 0.25, y: CGFloat(y) / 2 + 0.25)
                if !union.contains(where: { $0.contains(p) }) { stray += 1 }
                for (k, chip) in placed.enumerated() where chip.rect.insetBy(dx: chip.rect.width / 2 - 4, dy: chip.rect.height / 2 - 4).contains(p) { hit[k] = true }
            }
        }
        #expect(stray == 0 && hit == [true, true], "\(stray) pixels off the placed chips; drawn at their middles \(hit)")
    }

    @Test(
        "on the Mac, where a group's band is drawn too small for its name, the name is not drawn and the header is still the group's: VoiceOver reads it, saying what its name would, a button with its hint, and a drag on its band moves the group one cell",
        .enabled(if: LegendFilterTests.onTheMac, "a window ordered in takes the clicks and has an accessibility tree; an iOS test run has no window scene")
    )
    func hiddenHeaders() throws {
        #if os(macOS)
        // In a 1440 × 900 window, its panels the window's size, lab's band,
        // 0.14 of 900 units, 126, is drawn 8.3 points at 8.3 / 126 =
        // 0.0659, under the 9 a name needs; at 0.2, 25.2 points, its name is
        // drawn.
        let size = FarCastMenuTests.mac
        let id = "borealis/lab"
        let world = try Fixtures.world()
        let lab = try #require(world.instances.flatMap(\.groups).first { $0.id == id })
        let hidden = 8.3 / MapMetrics(viewport: size).groupInset.top
        var said: [CGFloat: String] = [:]
        try HitTestTests.asAssistiveClient {
            for scale in [hidden, 0.2] as [CGFloat] {
                let model = WorldModel(world: world, store: nil)
                model.viewportChanged(to: size)
                let frame = try #require(model.geometry.groups[id])
                try RenderHarness.put(model, at: CGPoint(x: frame.frame.midX, y: frame.frame.midY), scale: scale)
                let header = model.camera.screen(frame.header, in: size)
                let shown = GroupHeader.shown(band: header.height, frameWidth: model.camera.screen(frame.frame, in: size).width)
                #expect(shown == (scale == 0.2), "at \(scale): band \(header.height)")
                // Its name drawn only where shown: a name on the band.
                let frames = try Self.names(model)
                #expect(frames.hard.contains { $0.intersects(header.insetBy(dx: 0, dy: 1)) } == shown, "at \(scale)")
                let tree = HitTestTests.Tree(WorldViewport(model: model, wallpapers: []), size: size)
                let found = tree.elements.filter { HitTestTests.Tree.label($0).hasPrefix(Display.name(lab.namespace)) && HitTestTests.Tree.role($0) == NSAccessibility.Role.button.rawValue && HitTestTests.Tree.frame($0).height < 30 }
                try #require(found.count == 1, "at \(scale): \(tree.elements.map { HitTestTests.Tree.describe($0) })")
                said[scale] = HitTestTests.Tree.label(found[0])
                #expect(said[scale] == GroupHeader.spoken(lab, width: header.width), "at \(scale): \(said[scale] ?? "")")
                #expect((found[0].value(forKey: "accessibilityHelp") as? String) == "Drag to move the group" || (found[0].value(forKey: "accessibilityHint") as? String) == "Drag to move the group", "at \(scale)")
                tree.host.window.orderOut(nil)
            }
        }
        // The drag, on the hidden name's band, by one pitch.
        let model = WorldModel(world: world, store: nil)
        let clicks = HUDTargetTests.Clicks(WorldViewport(model: model, wallpapers: []), size: size)
        defer { clicks.close() }
        model.viewportChanged(to: size)
        let frame = try #require(model.geometry.groups[id])
        try RenderHarness.put(model, at: CGPoint(x: frame.frame.midX, y: frame.frame.midY), scale: hidden)
        clicks.settle()
        let header = model.camera.screen(frame.header, in: size)
        try #require(header.height < 9)
        let start = model.position(of: .group(id))
        let grab = CGPoint(x: header.minX + 30, y: header.midY)
        try clicks.drag(from: grab, to: CGPoint(x: grab.x + model.metrics.pitch.width * model.camera.scale, y: grab.y))
        clicks.wait { model.position(of: .group(id)) != start }
        #expect(model.position(of: .group(id)) == start + Arrangement.Cell(col: 1, row: 0))
        #endif
    }
}
