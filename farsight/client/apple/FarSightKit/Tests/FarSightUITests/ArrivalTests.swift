import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures
#if os(macOS)
import AppKit
#endif

/// The tunnel's and the keepers' lines where they come into an instance, as
/// the map draws them on screen: where each ends past its IN gate and how
/// long its arrowhead is there (`ConnectionLayer.arrivalEnd`,
/// `ConnectionLayer.drawn`), where its label stands
/// (`ConnectionLayer.deviceLabelBox`), the sentence VoiceOver is given for
/// it (`ConnectionLayer.arrivalSentence`) and, on the Mac, that it is in the
/// accessibility tree, framed at its tip, and the legend's rows.
@Suite("Lines into an instance, on screen")
struct ArrivalTests {
    /// The tunnel's width, and a lifted tunnel's.
    static let widths: [CGFloat] = [2.6, 2.6 * 1.4]

    @Test("an arrival's end: its base clears the band by 2 points with a whole head from about 0.13; its tip never reaches the first group; where there is no room the head shrinks, never under 4 points")
    func arrivalEnds() throws {
        // The wall's side inset, where the applications start, and how far
        // past the wall a route puts a line's tip, both in world units, as
        // the model lays the map out; and the map's unit, which sizes the
        // band.
        let metrics = try WorldModel.fixtureMetrics()
        let inset = metrics.territoryInset.side, arrival = metrics.gateArrival, unit = metrics.unit
        for width in Self.widths {
            let whole = ConnectionLayer.headLength(width: width)
            for scale in [0.03, 0.05, 0.0818, 0.1, 0.122, 0.149, 0.286, 0.4, 1] as [CGFloat] {
                let bandIn = TerritoryLayer.bandWidth(at: scale, unit: unit) / 2
                let end = ConnectionLayer.arrivalEnd(scale: scale, unit: unit, lineWidth: width, want: arrival * scale, inset: inset)
                let content = inset * scale
                let at = "width \(width) at \(scale): past \(end.past), head \(end.head), band \(bandIn)"
                #expect(end.head >= 4 && end.head <= whole, "\(at)")
                #expect(end.past >= bandIn + 1.5 - 1e-9, "\(at)")
                if content - 4 >= bandIn + 1.5 {
                    #expect(end.past <= content - 4 + 1e-9, "\(at): 4 points short of the content")
                }
                if content > bandIn + 1.5 {
                    #expect(end.past < content, "\(at): short of the content")
                }
                if scale >= 0.149 {
                    #expect(end.head == whole && end.past - end.head >= bandIn + 2 - 1e-9, "\(at): whole, its base clear of the band")
                }
            }
            // At 0.05 the content starts inset × 0.05 points past the wall
            // (7.4 with a 148-unit inset): the tip stands 1.5 points past the
            // band, short of the content, and the head, 4 points long, has
            // its base inside the band.
            let far = ConnectionLayer.arrivalEnd(scale: 0.05, unit: unit, lineWidth: width, want: arrival * 0.05, inset: inset)
            let farBand = TerritoryLayer.bandWidth(at: 0.05, unit: unit) / 2
            #expect(far.past == farBand + 1.5 && far.past < inset * 0.05 && far.head == 4, "width \(width) at 0.05: \(far)")
            // At 0.03 the band, 7 points wide, nearly fills the inset,
            // inset × 0.03 points (4.44): the tip stands 1.5 points past the
            // band, a fraction of a point past the content's edge (0.56).
            let farther = ConnectionLayer.arrivalEnd(scale: 0.03, unit: unit, lineWidth: width, want: arrival * 0.03, inset: inset)
            let fartherBand = TerritoryLayer.bandWidth(at: 0.03, unit: unit) / 2
            #expect(
                farther.past == fartherBand + 1.5 && farther.head == 4 && farther.past > inset * 0.03 && farther.past - inset * 0.03 < 1,
                "width \(width) at 0.03: \(farther)"
            )
        }
        // The tunnel's head is whole, its base 2 points clear of the band,
        // from where the tip may stand that far, 4 points short of the
        // content: inset × scale - 4 = 3.5 + 9.9 + 2, the band's least half
        // width and the head's length (6 + 1.5 × 2.6), so from 19.4 / inset,
        // 0.131 with a 148-unit inset; a lifted tunnel's, 11.46 long, not
        // yet.
        let least = (TerritoryLayer.bandWidth(at: 0, unit: unit) / 2 + ConnectionLayer.headLength(width: 2.6) + 2 + 4) / inset
        #expect(abs(least - 19.4 / inset) < 1e-9 && abs(least - 0.131) < 0.001)
        #expect(TerritoryLayer.bandWidth(at: least, unit: unit) == TerritoryLayer.bandWidth(at: 0, unit: unit))
        let plain = ConnectionLayer.arrivalEnd(scale: least, unit: unit, lineWidth: 2.6, want: arrival * least, inset: inset)
        let plainBand = TerritoryLayer.bandWidth(at: least, unit: unit) / 2
        #expect(plain.head == ConnectionLayer.headLength(width: 2.6) && abs(plain.past - plain.head - plainBand - 2) < 1e-9, "\(plain)")
        let lifted = ConnectionLayer.arrivalEnd(scale: least, unit: unit, lineWidth: 2.6 * 1.4, want: arrival * least, inset: inset)
        #expect(lifted.head < ConnectionLayer.headLength(width: 2.6 * 1.4), "\(lifted)")
        // Close in, the route's own tip, the gate's arrival past the wall,
        // stands.
        let near = ConnectionLayer.arrivalEnd(scale: 1, unit: unit, lineWidth: 2.6, want: arrival, inset: inset)
        #expect(near.past == arrival && near.head == ConnectionLayer.headLength(width: 2.6))
    }

    /// The fixture's world, laid out as the app lays it out on a Mac
    /// window of 1440 by 900.
    static func model(_ world: World) -> WorldModel {
        let model = WorldModel(world: world)
        model.layoutChanged(compact: false)
        model.viewportChanged(to: viewport)
        return model
    }

    static let viewport = CGSize(width: 1440, height: 900)

    /// A camera at `scale` centred between ubuntu-vm's card and where its
    /// line crosses atlas's wall.
    static func camera(_ model: WorldModel, scale: CGFloat) throws -> Camera {
        let card = try #require(model.geometry.devices["ubuntu-vm"])
        let crossing = try #require(model.geometry.plans["e11"]).crossing
        return Camera(center: CGPoint(x: (card.midX + crossing.x) / 2, y: (card.midY + crossing.y) / 2), scale: scale)
    }

    @Test("the drawn end of the fixture's tunnels and keepers: the last piece runs level from the crossing to the moved tip, with its head; egress and refused ends are as the route has them")
    func drawnEnds() throws {
        var refusing = try Fixtures.world()
        let e10 = try #require(refusing.connections.firstIndex { $0.id == "e10" })
        refusing.connections[e10].evidence = .denied
        for world in [try Fixtures.world(), refusing] {
            let model = Self.model(world)
            for scale in [0.05, 0.149, 0.4] as [CGFloat] {
                let camera = try Self.camera(model, scale: scale)
                for connection in model.world.connections {
                    guard let route = model.routes[connection.id], let plan = model.geometry.plans[connection.id] else { continue }
                    let width = EdgeStyle(connection, palette: .standard).width
                    let territory = try #require(model.index.instanceID(of: connection).flatMap { model.geometry.territories[$0] })
                    let drawn = ConnectionLayer.drawn(
                        route, plan: plan, territory: territory, width: width, camera: camera, viewport: Self.viewport,
                        inset: model.metrics.territoryInset.side, unit: model.metrics.unit
                    )
                    let mapped = route.segments.map { s in [s.start, s.control1, s.control2, s.end].map { camera.screen($0, in: Self.viewport) } }
                    let end = try #require(drawn.end)
                    let at = "\(connection.id) at \(scale)"
                    #expect(drawn.pieces.count == mapped.count, "\(at)")
                    #expect(Array(drawn.pieces.dropLast()) == Array(mapped.dropLast()), "\(at): every piece but the last as the route has it")
                    guard !plan.isEgress, route.end == .arrow else {
                        // Egress, and a line refused at its IN gate: as the
                        // route has it, its end at the route's own tip.
                        #expect(drawn.pieces == mapped, "\(at)")
                        #expect(end.kind == route.end && end.tip == mapped[mapped.count - 1][3] && end.from == mapped[mapped.count - 1][2] && end.head == nil, "\(at): \(end)")
                        if connection.id == "e10" { #expect(connection.evidence == .denied && end.kind == .wall, "\(at)") }
                        continue
                    }
                    #expect(["e10", "e11", "b4", "b5"].contains(connection.id), "\(at)")
                    let wall = camera.screen(CGPoint(x: territory.inGate.x, y: 0), in: Self.viewport).x
                    let crossing = camera.screen(plan.crossing, in: Self.viewport)
                    let expected = ConnectionLayer.arrivalEnd(
                        scale: scale, unit: model.metrics.unit, lineWidth: width, want: model.metrics.gateArrival * scale,
                        inset: model.metrics.territoryInset.side
                    )
                    let last = try #require(drawn.pieces.last)
                    let tip = CGPoint(x: wall + expected.past, y: crossing.y)
                    #expect(abs(last[0].x - crossing.x) < 1e-9 && abs(last[0].y - crossing.y) < 1e-9, "\(at): from the crossing")
                    #expect(abs(last[3].x - tip.x) < 1e-9 && last.allSatisfy { abs($0.y - crossing.y) < 1e-9 }, "\(at): level, to \(tip): \(last)")
                    #expect(abs(last[1].x - (crossing.x + (tip.x - crossing.x) / 3)) < 1e-9 && abs(last[2].x - (crossing.x + (tip.x - crossing.x) * 2 / 3)) < 1e-9, "\(at): straight")
                    #expect(end.kind == .arrow && end.tip == last[3] && end.from == last[2] && end.head == expected.head, "\(at): \(end)")
                    // Close in, where it is the route's tip.
                    if scale == 0.4 {
                        #expect(abs(end.tip.x - mapped[mapped.count - 1][3].x) < 1e-9, "\(at)")
                    }
                }
            }
        }
    }

    /// A line through `points`, sampled as the map samples it.
    static func line(_ points: CGPoint...) -> [CGPoint] {
        ConnectionLayer.sampled(zip(points, points.dropFirst()).map { a, b in
            [a, CGPoint(x: a.x + (b.x - a.x) / 3, y: a.y + (b.y - a.y) / 3), CGPoint(x: a.x + (b.x - a.x) * 2 / 3, y: a.y + (b.y - a.y) * 2 / 3), b]
        })
    }

    @Test("a device line's label: on its own line ending 8 points before the band, else under its device's card, else over it, else none; never on the band, a card, a gate's label, another label, or, off its line, another line")
    func deviceLabels() throws {
        let size = CGSize(width: 120, height: 19)
        // A device's card at the left, its line running level to a wall
        // whose band's outer edge, less 8 points, is at x = 500.
        let card = CGRect(x: 40, y: 180, width: 120, height: 60)
        let right: CGFloat = 500
        let own = Self.line(CGPoint(x: 160, y: 210), CGPoint(x: 520, y: 210))
        let box = { (origin: CGPoint, ownLine: [CGPoint], cards: [CGRect], names: [CGRect], placed: [CGRect], others: [[CGPoint]], device: CGRect?) in
            ConnectionLayer.deviceLabelBox(
                size: size, origin: origin, right: right, ownLine: ownLine, device: device,
                cards: cards, names: names, placed: placed, others: others
            )
        }
        let under = CGRect(x: 40, y: 244, width: 120, height: 19)
        let over = CGRect(x: 40, y: 157, width: 120, height: 19)

        // 1. On its own line, where its route puts it.
        let middle = CGPoint(x: 280, y: 200.5)
        #expect(box(middle, own, [card], [], [], [], card) == CGRect(origin: middle, size: size))
        // Slid left to end 8 points before the band.
        #expect(box(CGPoint(x: 450, y: 200.5), own, [card], [], [], [], card) == CGRect(x: 380, y: 200.5, width: 120, height: 19))
        // Slid left past where its line runs: under its card.
        #expect(box(CGPoint(x: 450, y: 200.5), Self.line(CGPoint(x: 160, y: 210), CGPoint(x: 260, y: 210)), [card], [], [], [], card) == under)
        // Where its line does not pass, as on a climb that leaves it.
        #expect(box(CGPoint(x: 280, y: 120), own, [card], [], [], [], card) == under)
        // On another device's card, a gate's label, or a label drawn before
        // it: under its card.
        let other = CGRect(x: 300, y: 195, width: 60, height: 30)
        #expect(box(middle, own, [card, other], [], [], [], card) == under)
        #expect(box(middle, own, [card], [other], [], [], card) == under)
        #expect(box(middle, own, [card], [], [other], [], card) == under)

        // 2, 3. Under its card where no other line passes within 2 points,
        // else over it.
        let blocked = CGPoint(x: 400, y: 120)
        #expect(box(blocked, own, [card], [], [], [Self.line(CGPoint(x: 0, y: 261.5), CGPoint(x: 600, y: 261.5))], card) == over)
        #expect(box(blocked, own, [card], [], [], [Self.line(CGPoint(x: 0, y: 264.5), CGPoint(x: 600, y: 264.5))], card) == over)
        #expect(box(blocked, own, [card], [], [], [Self.line(CGPoint(x: 0, y: 265.5), CGPoint(x: 600, y: 265.5))], card) == under)
        #expect(box(blocked, own, [card], [], [], [Self.line(CGPoint(x: 0, y: 290), CGPoint(x: 600, y: 290))], card) == under)
        // Its own line under it there does not count.
        #expect(box(blocked, Self.line(CGPoint(x: 0, y: 250), CGPoint(x: 600, y: 250)), [card], [], [], [], card) == under)
        // A label drawn before it under the card: over it.
        #expect(box(blocked, own, [card], [], [CGRect(x: 100, y: 250, width: 80, height: 19)], [], card) == over)
        // Neither: none.
        let both = [Self.line(CGPoint(x: 0, y: 250), CGPoint(x: 600, y: 250)), Self.line(CGPoint(x: 0, y: 170), CGPoint(x: 600, y: 170))]
        #expect(box(blocked, own, [card], [], [], both, card) == nil)
        #expect(box(blocked, own, [card], [], [], [], nil) == nil)
        // A card standing within a label's width of the band: the label
        // slides left of the card's edge, and stays clear of the band.
        let near = CGRect(x: 440, y: 180, width: 120, height: 60)
        #expect(box(blocked, own, [near], [], [], [], near) == CGRect(x: 380, y: 244, width: 120, height: 19))
        // Never farther out than 20 points past the screen's left edge.
        let off = CGRect(x: -80, y: 180, width: 120, height: 60)
        #expect(box(blocked, own, [off], [], [], [], off) == nil)
        #expect(box(CGPoint(x: -21, y: 200.5), Self.line(CGPoint(x: -100, y: 210), CGPoint(x: 520, y: 210)), [], [], [], [], nil) == nil)
        #expect(box(CGPoint(x: -20, y: 200.5), Self.line(CGPoint(x: -100, y: 210), CGPoint(x: 520, y: 210)), [], [], [], [], nil) == CGRect(x: -20, y: 200.5, width: 120, height: 19))
    }

    /// Where the rule puts a label, on its own line or by its card.
    enum Spot: Equatable {
        case onItsLine, underItsCard, overItsCard, none
    }

    /// Takes a label's chip size, as the map measures it.
    final class ChipSize {
        var size: CGSize?
    }

    /// The size of a line's label's chip, as the map measures it: its text
    /// at 11 points, medium, and 6 points across and 3 down on each side.
    static func chipSize(_ label: String) throws -> CGSize {
        let measured = ChipSize()
        let renderer = ImageRenderer(content: Canvas { context, _ in
            let text = context.resolve(Text(label).font(.system(size: 11, weight: .medium)))
            let size = text.measure(in: CGSize(width: 320, height: 40))
            measured.size = CGSize(width: size.width + 12, height: size.height + 6)
        }.frame(width: 8, height: 8))
        renderer.scale = 2
        _ = try #require(renderer.cgImage)
        return try #require(measured.size)
    }

    /// ubuntu-vm's keeper label in the fixture, at `camera` on a screen of
    /// `viewport`: where the map draws it, found as the pixels by which the
    /// over tier with that label alone differs from it with none (the chip
    /// and its outline's smoothed edge, or null where nothing is drawn);
    /// where the rule puts it (`ConnectionLayer.deviceLabelBox`), from the
    /// map's own pieces, every other label blank; which of the rule's
    /// spots that is; how far right the rule lets it reach; and atlas's IN
    /// band.
    static func keeperLabel(camera: Camera, viewport: CGSize) throws -> (found: CGRect, rule: CGRect?, spot: Spot, right: CGFloat, band: CGRect) {
        let fixture = try Fixtures.world()
        var labelled = fixture, blank = fixture
        for i in fixture.connections.indices {
            if fixture.connections[i].id != "e11" { labelled.connections[i].label = "" }
            blank.connections[i].label = ""
        }
        let model = Self.model(labelled), bare = Self.model(blank)
        let chips = try NameKnockoutTests.gateChips(model, camera: camera, viewport: viewport).map(\.rect)
        let drawn = try WallpaperTests.render(ConnectionLayer(model: model, camera: camera, viewport: viewport, tier: .over, yielding: chips), size: viewport)
        let without = try WallpaperTests.render(ConnectionLayer(model: bare, camera: camera, viewport: viewport, tier: .over, yielding: chips), size: viewport)
        var found = CGRect.null
        for y in 0..<drawn.height {
            for x in 0..<drawn.width where NameKnockoutTests.differs(drawn.pixels.rgb(x, y), without.pixels.rgb(x, y)) {
                found = found.union(CGRect(x: CGFloat(x) / 2, y: CGFloat(y) / 2, width: 0.5, height: 0.5))
            }
        }

        let connection = try #require(model.world.connections.first { $0.id == "e11" })
        let route = try #require(model.routes["e11"])
        let plan = try #require(model.geometry.plans["e11"])
        let card = camera.screen(try #require(model.geometry.devices["ubuntu-vm"]), in: viewport)
        let size = try Self.chipSize(connection.label)
        var single = route
        single.labelStack = (0, 1)
        let near = CGRect(origin: .zero, size: viewport).insetBy(dx: -40, dy: -40)
        let pieces = { (c: Connection) throws in
            NameKnockoutTests.drawn(model, c, try #require(model.routes[c.id]), width: EdgeStyle(c, palette: .standard).width, camera: camera, viewport: viewport).pieces
        }
        let others = model.world.connections.filter { $0.id != "e11" && model.routes[$0.id] != nil && model.filter.shows($0, focus: nil) }
        let right = ConnectionLayer.labelLimit(wall: plan.crossing.x, camera: camera, viewport: viewport, unit: model.metrics.unit)
        let rule = ConnectionLayer.deviceLabelBox(
            size: size,
            origin: ConnectionLayer.labelRect(single, size: size, camera: camera, viewport: viewport).origin,
            right: right,
            ownLine: ConnectionLayer.sampled(try pieces(connection), within: near),
            device: card,
            cards: model.geometry.devices.values.map { camera.screen($0, in: viewport) },
            names: chips,
            placed: [],
            others: try others.map { ConnectionLayer.sampled(try pieces($0), within: near) }
        )
        let spot: Spot = switch rule {
        case nil: .none
        case let box? where abs(box.minY - (card.maxY + 4)) < 1e-9: .underItsCard
        case let box? where abs(box.maxY - (card.minY - 4)) < 1e-9: .overItsCard
        default: .onItsLine
        }
        let band = TerritoryLayer.band(try #require(model.geometry.territories["atlas"]).inGate, camera: camera, viewport: viewport, unit: model.metrics.unit)
        return (found, rule, spot, right, band)
    }

    /// Whether `found`, a label's chip with its outline's smoothed edge,
    /// is the chip `rule`: each edge within a point.
    static func drawnAt(_ found: CGRect, _ rule: CGRect) -> Bool {
        abs(found.minX - rule.minX) <= 1 && abs(found.maxX - rule.maxX) <= 1 && abs(found.minY - rule.minY) <= 1 && abs(found.maxY - rule.maxY) <= 1
    }

    @Test("ubuntu-vm's keeper label in the fixture: where the rule puts it, the map draws it, clear of the band and its head", arguments: [0.149, 0.4, 0.05] as [CGFloat])
    func fixtureKeeperLabel(scale: CGFloat) throws {
        let model = Self.model(try Fixtures.world())
        let label = try Self.keeperLabel(camera: try Self.camera(model, scale: scale), viewport: Self.viewport)
        // As the run found it: at 0.149, under ubuntu-vm's card, which
        // stands too near the wall for the label beside it on its line; at
        // 0.4, on its line. At 0.05 the rule finds no place, beside the
        // card, its line and the IN gate's label, and the map draws no
        // line's label below a scale of 0.1 anyway.
        let expected: Spot = switch scale {
        case 0.149: .underItsCard
        case 0.4: .onItsLine
        default: .none
        }
        #expect(label.spot == expected, "at \(scale): \(String(describing: label.rule))")
        guard let rule = label.rule else {
            #expect(scale <= 0.1 && label.found.isNull, "at \(scale) a label is drawn at \(label.found)")
            return
        }
        // The map draws it there, short of the band, and so of its own
        // head past the band.
        #expect(Self.drawnAt(label.found, rule), "at \(scale) the label is drawn at \(label.found), the rule puts it at \(rule)")
        #expect(rule.maxX <= label.right + 0.5 && label.found.maxX <= label.band.minX - 7, "at \(scale): \(label.found), the band at \(label.band.minX)")
    }

    @Test("the sentence VoiceOver is given for each line that comes in: 'Your tunnel: mutual TLS, ends at FatLine.' and 'ubuntu-vm's keeper line: through FatLine to DataSphere's keyholder only.'")
    func arrivalSentences() throws {
        #expect(ConnectionLayer.arrivalSentence(kind: .tunnel, device: "This Mac", isOperator: true) == "Your tunnel: mutual TLS, ends at FatLine.")
        #expect(ConnectionLayer.arrivalSentence(kind: .tunnel, device: "studio-mac", isOperator: false) == "studio-mac's tunnel: mutual TLS, ends at FatLine.")
        #expect(ConnectionLayer.arrivalSentence(kind: .keeper, device: "ubuntu-vm", isOperator: false) == "ubuntu-vm's keeper line: through FatLine to DataSphere's keyholder only.")
        // The device's name is escaped.
        #expect(ConnectionLayer.arrivalSentence(kind: .keeper, device: "vm\nevil", isOperator: false) == "vm\\nevil's keeper line: through FatLine to DataSphere's keyholder only.")

        // The over tier's elements at the whole world: one per line that
        // arrives, at its drawn tip, in the world's order.
        var world = try Fixtures.world()
        let model = Self.model(world)
        let arrivals = ConnectionLayer.arrivals(
            model.world.connections, routes: model.routes, geometry: model.geometry, index: model.index,
            focus: nil, camera: model.camera, viewport: Self.viewport
        )
        #expect(arrivals.map(\.id) == ["e10", "e11", "b4", "b5"])
        #expect(arrivals.map(\.sentence) == [
            "Your tunnel: mutual TLS, ends at FatLine.",
            "ubuntu-vm's keeper line: through FatLine to DataSphere's keyholder only.",
            "Your tunnel: mutual TLS, ends at FatLine.",
            "pixel-phone's keeper line: through FatLine to DataSphere's keyholder only.",
        ])
        for arrival in arrivals {
            let connection = try #require(model.world.connections.first { $0.id == arrival.id })
            let route = try #require(model.routes[arrival.id])
            let tip = NameKnockoutTests.drawn(model, connection, route, width: EdgeStyle(connection, palette: .standard).width, camera: model.camera, viewport: Self.viewport).end?.tip
            #expect(arrival.tip == tip, "\(arrival.id)")
        }
        // A refused line is not one: it never came in.
        let e10 = try #require(world.connections.firstIndex { $0.id == "e10" })
        world.connections[e10].evidence = .denied
        let refusing = Self.model(world)
        #expect(ConnectionLayer.arrivals(
            refusing.world.connections, routes: refusing.routes, geometry: refusing.geometry, index: refusing.index,
            focus: nil, camera: refusing.camera, viewport: Self.viewport
        ).map(\.id) == ["e11", "b4", "b5"])
    }

    @Test(
        "on the Mac, at the whole world, each line that comes in is an element of the map's accessibility tree, labelled with its sentence, one after another in the world's order, its frame a 16-point square at its line's tip, where a hit test finds it",
        .enabled(if: LegendFilterTests.onTheMac, "NSHostingView's accessibility tree; an iOS test run has no window scene")
    )
    func arrivalElements() throws {
        #if os(macOS)
        // AppKit builds SwiftUI's accessibility tree only for an assistive
        // client. The test says it is one, as VoiceOver does, through the
        // application's AXEnhancedUserInterface attribute, and says it no
        // longer is when it ends (as `FarCastCardTests.accessibilityTree`).
        let app = NSApplication.shared
        let key = "accessibilityEnhancedUserInterface"
        try #require(
            app.responds(to: Selector(("setAccessibilityEnhancedUserInterface:"))),
            "AppKit no longer takes AXEnhancedUserInterface here; listen to the lines with VoiceOver instead"
        )
        let was = (app.value(forKey: key) as? Bool) ?? false
        app.setValue(true, forKey: key)
        defer { app.setValue(was, forKey: key) }

        func children(_ element: AnyObject) -> [AnyObject] { (element.value(forKey: "accessibilityChildren") as? [AnyObject]) ?? [] }
        func label(_ element: AnyObject) -> String { (element.value(forKey: "accessibilityLabel") as? String) ?? "" }
        func isElement(_ element: AnyObject) -> Bool { (element.value(forKey: "isAccessibilityElement") as? Bool) ?? false }

        let model = Self.model(try Fixtures.world())
        let host = LegendFilterTests.Host(WorldScreen(model: model, library: WallpaperLibrary(seed: 1, builtIn: nil)), size: Self.viewport)
        host.settle()
        // What the over tier is given, at the camera the window settled at:
        // the whole world, as the app opens.
        let arrivals = ConnectionLayer.arrivals(
            model.world.connections, routes: model.routes, geometry: model.geometry, index: model.index,
            focus: nil, camera: model.camera, viewport: Self.viewport
        )
        #expect(arrivals.map(\.id) == ["e10", "e11", "b4", "b5"])
        let sentences = arrivals.map(\.sentence)

        // Every element of the tree, depth first, as an assistive client
        // walks it.
        var all: [AnyObject] = []
        func walk(_ element: AnyObject, depth: Int) {
            all.append(element)
            guard depth < 16 else { return }
            for child in children(element) { walk(child, depth: depth + 1) }
        }
        walk(host.root, depth: 0)
        let spoken = Set(sentences)
        let found = all.filter { spoken.contains(label($0)) }
        #expect(found.map(label) == sentences, "found \(found.map(label))")
        #expect(found.allSatisfy(isElement))
        // One after another, alone in their own container: the over tier's.
        let container = try #require(all.first { element in children(element).contains { spoken.contains(label($0)) } })
        let elements = children(container)
        #expect(elements.map(label) == sentences)

        // Each has a frame: the 16-point square the over tier lays out at
        // its line's tip, with its activation point at the square's centre,
        // and a hit test there finds it. AppKit gives an element's frame and
        // points in screen coordinates, from the bottom left, y up, rounded
        // to the window's pixels. The map fills the hosting view, so a point
        // of the viewport is that point of the hosting view, whose
        // coordinates run from the top left: the test maps each square
        // through the hosting view's and the window's conversions to the
        // screen.
        func frame(_ element: AnyObject) -> CGRect { (element.value(forKey: "accessibilityFrame") as? NSValue)?.rectValue ?? .null }
        func activation(_ element: AnyObject) -> CGPoint? { (element.value(forKey: "accessibilityActivationPoint") as? NSValue)?.pointValue }
        #expect(host.root.bounds.size == Self.viewport && model.viewportFrame.size == Self.viewport)
        try #require(elements.count == arrivals.count)
        for (element, arrival) in zip(elements, arrivals) {
            let square = CGRect(x: arrival.tip.x - 8, y: arrival.tip.y - 8, width: 16, height: 16)
            let expected = host.window.convertToScreen(host.root.convert(square, to: nil))
            let framed = frame(element)
            let at = "\(arrival.id): its frame \(framed), the square at its tip \(expected)"
            #expect(!framed.isNull, "\(at)")
            #expect(abs(framed.width - 16) <= 1 && abs(framed.height - 16) <= 1, "\(at)")
            #expect(abs(framed.midX - expected.midX) <= 1 && abs(framed.midY - expected.midY) <= 1, "\(at)")
            let point = try #require(activation(element), "\(arrival.id) has no activation point")
            #expect(abs(point.x - expected.midX) <= 1 && abs(point.y - expected.midY) <= 1, "\(arrival.id): activation point \(point)")
            let hit = host.root.accessibilityHitTest(NSPoint(x: expected.midX, y: expected.midY)) as AnyObject?
            #expect(hit === element, "\(arrival.id): a hit test at its tip finds \(hit.map(label) ?? "nothing")")
        }
        #endif
    }

    @Test("the legend's rows: the tunnel ends at FatLine, the keeper goes via FatLine to DataSphere's keyholder, and storage has no row")
    func legendRows() {
        #expect(ConnectionLegend.entries.map(\.0) == [
            "counted by FatLine",
            "declared, no use counted",
            "refused at the wall",
            "your tunnel, mutual TLS, ends at FatLine",
            "keeper, via FatLine to DataSphere's keyholder only",
            "decided, not built (illustrative), e.g. app to app via FatLine",
        ])
        #expect(ConnectionLegend.entries.allSatisfy { $0.1 != .storage && $0.1 != .watch })
        #expect(ConnectionLegend.entries.first { $0.1 == .tunnel }?.2 == .observed)
        #expect(ConnectionLegend.entries.first { $0.1 == .keeper }?.2 == .observed)
    }
}
