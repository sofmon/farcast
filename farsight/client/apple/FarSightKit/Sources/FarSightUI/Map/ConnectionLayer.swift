import SwiftUI
import FarSightCore
#if os(macOS)
import AppKit
#else
import UIKit
#endif

/// The connections, drawn twice: once under the panels, for lines that stay
/// inside an instance, and once over them, for lines that cross a wall and
/// for everything the focused app touches. While FarCast's menu is open, the
/// lines its hovered or targeted card lifts take the focused app's place
/// (`WorldModel.liftedLines`). Labels are always on top, except for dimmed
/// lines, which have none. A line from a
/// device into an instance ends past its IN gate where the map has room for
/// its arrowhead (`arrivalEnd`, `drawn`), and its label keeps off the gate
/// (`deviceLabelBox`). VoiceOver is given each such line that arrives as an
/// element of the over tier, a clear 16-point square at its tip
/// (`arrivals`). In the Mac's accessibility tree, in a test host, each has
/// that square as its frame, and a hit test at its tip finds it
/// (`ArrivalTests`); whether VoiceOver speaks them is not yet checked with
/// it running. On the map the over tier also draws the gates' bands again
/// over its lines, where they are, and under their ends (`drawBands`): the
/// walls draw the bands under everything, so a band lies over the lines
/// that cross it, reads whole along its wall, and the lines show through
/// it.
///
/// Every line is cased: under it runs an opaque stroke of the palette's
/// ground, `casingWidth` wider than the line and solid where the line is
/// dashed, at the line's own opacity. So a line's contrast is held against
/// its casing, never against the wallpaper behind it.
///
/// Over the panels, a line passes under the map's names the way a road
/// passes under a map's label: on a name's frame (`knockouts`) and in the
/// margin `knockoutPadding` wide round it, neither the line, its casing nor
/// its end is drawn. An arrowhead or a refusal's cross whose line runs
/// under a name itself at its end, at its tip or within the end's own
/// length behind it, is drawn where its line comes out from under the
/// names, whole, pointing along the line, and the line ends there: at the
/// nearest place back along the line where the end, with its casing and
/// the round cap of its line's casing, clears every name and its margin.
/// That holds when there is such a place with enough line behind it, the
/// end is not turned more than 45 degrees there, and the line, once out
/// from under the names and their margins (from its tip, if that lies
/// under none), runs under none again before that place. Otherwise it is
/// drawn at its tip, and the names cut what lies under them. So is an end
/// that only grazes a name beside its line, and one whose line at its end
/// passes only through the margin round a name, where it is cut, and not
/// under the name itself. A gate's label yields to a line's end
/// (`yielding`): the line and its casing are cut there, but an arrowhead
/// or a refusal's cross is drawn whole over it, where it is. A line's own
/// label is drawn over everything, and never cut.
struct ConnectionLayer: View {
    enum Tier {
        case under
        case over
    }

    let model: WorldModel
    let camera: Camera
    let viewport: CGSize
    let tier: Tier
    /// The frames of the names the lines pass under, ends and all, in this
    /// layer's coordinates: an app's name, a group's header, an instance's
    /// label (`MapNames`). The map gives them to the over tier only.
    var knockouts: [CGRect] = []
    /// The frames of the names that yield to a line's end, in this layer's
    /// coordinates: the gates' labels. They lie under the hosts' and the
    /// devices' cards, where lines end, so a line's arrowhead or cross is
    /// drawn whole over one, and only the line and its casing pass under
    /// it. The map gives them to the over tier only.
    var yielding: [CGRect] = []
    /// Where the gates' bands are, in this layer's coordinates, to be drawn
    /// again over its lines and under their ends (`drawBands`). The map
    /// gives them to the over tier only.
    var bands: [CGRect] = []
    @Environment(\.palette) private var palette

    /// How much wider than its line a casing is, across both sides.
    nonisolated static let casingWidth: CGFloat = 3

    /// The scale, times the map's unit, at and below which the lines'
    /// labels are not drawn (`drawsLabels`).
    static let labelLeastScale: CGFloat = 0.1

    /// Whether the lines' labels are drawn at `scale` on a map whose unit
    /// is `unit`: only above `labelLeastScale` times the unit. Farther out
    /// their chips, a fixed size on screen, would crowd each other at the
    /// hosts.
    static func drawsLabels(at scale: CGFloat, unit: CGFloat) -> Bool {
        scale * unit > labelLeastScale
    }

    /// A line's label's chip size, measured without drawing it: its text
    /// at 11 points, medium, rounded up to whole points, and 6 points
    /// across and 3 down on each side, as the map measures it where it
    /// draws it (`labelChip`), give or take a point.
    static func chipSize(_ label: String) -> CGSize {
        #if os(macOS)
        let font = NSFont.systemFont(ofSize: 11, weight: .medium)
        let line = font.ascender - font.descender + font.leading
        #else
        let font = UIFont.systemFont(ofSize: 11, weight: .medium)
        let line = font.lineHeight
        #endif
        let size = (label as NSString).size(withAttributes: [.font: font])
        return CGSize(width: size.width.rounded(.up) + 12, height: max(size.height, line).rounded(.up) + 6)
    }

    /// How far around a name's frame no line is drawn.
    static let knockoutPadding: CGFloat = 2

    var body: some View {
        let palette = self.palette
        let connections = model.world.connections
        let routes = model.routes
        let geometry = model.geometry
        let index = model.index
        let focus = model.focus
        // An open FarCast menu's emphasis replaces the focus's: read here,
        // outside the canvas, so a change to it redraws the lines.
        let lifted = model.liftedLines
        let filter = model.filter
        let devices = index.devices

        let canvas = Canvas { context, size in
            let screen = CGRect(origin: .zero, size: size).insetBy(dx: -20, dy: -20)
            var lines: [Line] = []
            var labels: [(Route, Connection, EdgeStyle)] = []
            // The labels of the lines from a device that end at their IN
            // gate, placed last, by their own rule (`deviceLabelBox`), each
            // with its line as drawn.
            var deviceLabels: [(Route, Connection, EdgeStyle, [[CGPoint]])] = []
            // Every line drawn, in either tier, as it is drawn: what such a
            // label keeps off when it leaves its own line.
            var drawnLines: [(id: String, pieces: [[CGPoint]])] = []

            for connection in connections {
                guard filter.shows(connection, focus: focus), let route = routes[connection.id] else { continue }
                let emphasis = lifted.map { Emphasis(connection, lifting: $0) } ?? Emphasis(connection, focus: focus)
                // With an app focused, only its own lines rise above the
                // panels; the rest dim and sink under them, so none crosses
                // the app the operator is looking at.
                let over = emphasis == .lifted || (emphasis == .normal && connection.crossesWall)
                let health: Device.Health = if case .device(let id) = connection.from { devices[id]?.health ?? .healthy } else { .healthy }
                let style = EdgeStyle(connection, health: health, palette: palette)
                let width = style.width * (emphasis == .lifted ? 1.4 : 1)
                let plan = geometry.plans[connection.id]
                let drawn = Self.drawn(
                    route, plan: plan, territory: index.instanceID(of: connection).flatMap { geometry.territories[$0] },
                    width: width, camera: camera, viewport: viewport, inset: geometry.metrics.territoryInset.side, unit: geometry.metrics.unit
                )
                if tier == .over { drawnLines.append((connection.id, drawn.pieces)) }

                if over == (tier == .over) {
                    let path = Self.path(drawn.pieces)
                    guard path.boundingRect.intersects(screen) else { continue }
                    lines.append(Line(
                        path: path,
                        end: drawn.end,
                        style: style,
                        width: width,
                        opacity: (emphasis == .dimmed ? 0.16 : 1) * (connection.isStale ? 0.45 : 1)
                    ))
                }
                // Labels are fixed-size chips; farther out they would crowd
                // each other at the hosts, so the lines speak alone.
                if tier == .over, emphasis != .dimmed, Self.drawsLabels(at: camera.scale, unit: geometry.metrics.unit) {
                    if case .device = connection.from, let plan, !plan.isEgress {
                        deviceLabels.append((route, connection, style, drawn.pieces))
                    } else {
                        labels.append((route, connection, style))
                    }
                }
            }

            // The lines, cut where they pass under a name; over them the
            // gates' bands, under the lines' ends; then the lines' labels,
            // over everything and never cut.
            if bands.isEmpty {
                Self.drawLines(lines, outside: knockouts, yielding: yielding, casing: palette.casing, in: context)
            } else {
                context.drawLayer { layer in
                    let ends = Self.drawLines(lines, outside: knockouts, yielding: yielding, casing: palette.casing, in: layer)
                    Self.drawBands(bands, under: ends, color: palette.observed, in: layer)
                }
            }

            // Where each label goes, and what it says (`placeLabels`). A
            // stack may take only its host's own rows.
            let room = (geometry.metrics.host.height + geometry.metrics.hostGap) * camera.scale
            var sizes: [String: CGSize] = [:]
            let measure = { (text: String) -> CGSize in
                if let size = sizes[text] { return size }
                let size = Self.labelChip(text, context, color: palette.text, stale: false)?.size ?? .zero
                sizes[text] = size
                return size
            }
            let placements = Self.placeLabels(
                labels.map { (route: $0.0, id: $0.1.id, text: Display.name($0.1.label)) },
                size: measure, names: knockouts, room: room, camera: camera, viewport: viewport
            )
            // Every label drawn, in drawing order.
            var placed: [CGRect] = []
            for placement in placements {
                let (_, connection, style) = labels[placement.index]
                let color = placement.lines > 1 ? palette.secondaryText : style.color
                guard let chip = Self.labelChip(placement.text, context, color: color, stale: placement.lines == 1 && connection.isStale) else { continue }
                Self.drawChip(chip.text, in: placement.rect, context, color: color, chip: palette.chip)
                placed.append(placement.rect)
            }

            // Then the labels of the lines from a device that end at their
            // IN gate, in the world's order, each clear of every label drawn
            // before it, or not drawn.
            guard !deviceLabels.isEmpty else { return }
            let cards = geometry.devices.values.map { camera.screen($0, in: viewport) }
            let near = CGRect(origin: .zero, size: size).insetBy(dx: -40, dy: -40)
            let sampled = Dictionary(drawnLines.map { ($0.id, Self.sampled($0.pieces, within: near)) }, uniquingKeysWith: { first, _ in first })
            for (route, connection, style, pieces) in deviceLabels {
                guard let plan = geometry.plans[connection.id],
                      let chip = Self.labelChip(Display.name(connection.label), context, color: style.color, stale: connection.isStale) else { continue }
                var single = route
                single.labelStack = (0, 1)
                let device: CGRect? = if case .device(let id) = connection.from { geometry.devices[id].map { camera.screen($0, in: viewport) } } else { nil }
                let box = Self.deviceLabelBox(
                    size: chip.size,
                    origin: Self.labelRect(single, size: chip.size, camera: camera, viewport: viewport).origin,
                    right: Self.labelLimit(wall: plan.crossing.x, camera: camera, viewport: viewport, unit: geometry.metrics.unit),
                    ownLine: Self.sampled(pieces, within: near),
                    device: device,
                    cards: cards,
                    names: yielding,
                    placed: placed,
                    others: drawnLines.filter { $0.id != connection.id }.map { sampled[$0.id] ?? [] }
                )
                guard let box else { continue }
                Self.drawChip(chip.text, in: box, context, color: style.color, chip: palette.chip)
                placed.append(box)
            }
        }

        if tier == .over {
            let arrivals = Self.arrivals(
                connections.filter { filter.shows($0, focus: focus) }, routes: routes, geometry: geometry, index: index,
                focus: focus, lifted: lifted, camera: camera, viewport: viewport
            )
            // Over the canvas, which is not in the tree: a clear 16-point
            // square at each arriving line's tip, one element each, in the
            // world's order, alone in a container of their own. They are
            // views over the canvas: as its accessibility children, the way
            // they were first built, they reached the Mac's tree with no
            // frame. They draw nothing and take no tap or hover, which go to
            // the map under them.
            canvas.overlay(alignment: .topLeading) {
                ZStack(alignment: .topLeading) {
                    ForEach(arrivals) { arrival in
                        Color.clear
                            .frame(width: 16, height: 16)
                            .accessibilityElement()
                            .accessibilityLabel(arrival.sentence)
                            .position(arrival.tip)
                    }
                }
                .frame(width: viewport.width, height: viewport.height, alignment: .topLeading)
                .accessibilityElement(children: .contain)
                .allowsHitTesting(false)
            }
        } else {
            canvas
        }
    }

    /// Where a line ends and how: an arrowhead, or the cross of a refusal,
    /// at `tip`, the line arriving from the direction of `from`. `head` is
    /// the arrowhead's length where it is not `headLength(width:)`: a line
    /// into an instance shortens its head where the inset past its gate
    /// leaves no room for the whole head (`arrivalEnd`).
    struct LineEnd {
        let kind: Route.End
        let tip: CGPoint
        let from: CGPoint
        var head: CGFloat? = nil
    }

    /// A line into an instance as VoiceOver hears it: where its tip is drawn
    /// on screen, and what it is.
    struct Arrival: Identifiable {
        let id: String
        let tip: CGPoint
        let sentence: String
    }

    /// Of `connections`, those drawn, each tunnel and keeper line that
    /// arrives, its tip drawn on the screen, as VoiceOver hears it
    /// (`arrivalSentence`), in the world's order. A refused one is not.
    /// `lifted` is an open FarCast menu's lifted lines, whose emphasis
    /// replaces the focus's (`WorldModel.liftedLines`).
    static func arrivals(
        _ connections: [Connection],
        routes: [String: Route],
        geometry: WorldGeometry,
        index: WorldIndex,
        focus: String?,
        lifted: Set<String>? = nil,
        camera: Camera,
        viewport: CGSize
    ) -> [Arrival] {
        let screen = CGRect(origin: .zero, size: viewport)
        return connections.compactMap { connection in
            guard connection.kind == .tunnel || connection.kind == .keeper, connection.evidence != .denied,
                  case .device(let deviceID) = connection.from, let device = index.devices[deviceID],
                  let route = routes[connection.id], route.end == .arrow else { return nil }
            let style = EdgeStyle(connection, health: device.health, palette: .standard)
            let emphasis = lifted.map { Emphasis(connection, lifting: $0) } ?? Emphasis(connection, focus: focus)
            let width = style.width * (emphasis == .lifted ? 1.4 : 1)
            let drawn = Self.drawn(
                route, plan: geometry.plans[connection.id], territory: index.instanceID(of: connection).flatMap { geometry.territories[$0] },
                width: width, camera: camera, viewport: viewport, inset: geometry.metrics.territoryInset.side, unit: geometry.metrics.unit
            )
            guard let tip = drawn.end?.tip, screen.contains(tip) else { return nil }
            return Arrival(
                id: connection.id,
                tip: tip,
                sentence: arrivalSentence(kind: connection.kind, device: device.name, isOperator: device.role == .operator)
            )
        }
    }

    /// What VoiceOver says of a line that comes in through an instance's IN
    /// gate: the operator's tunnel, another device's, or a keeper's line.
    /// The device's name is escaped (`Display.name`).
    nonisolated static func arrivalSentence(kind: Connection.Kind, device: String, isOperator: Bool) -> String {
        let name = Display.name(device)
        if kind == .keeper {
            return "\(name)'s keeper line: through FatLine to DataSphere's keyholder only."
        }
        return isOperator ? "Your tunnel: mutual TLS, ends at FatLine." : "\(name)'s tunnel: mutual TLS, ends at FatLine."
    }

    /// Where a line into an instance ends on screen, in points past its
    /// wall's line, and how long its arrowhead is there, at `scale`, for a
    /// line `lineWidth` wide: `want` is where its route puts its tip,
    /// `inset` the wall's side inset in world units, where the
    /// applications start, and `unit` the map's unit, which sizes the band
    /// (`TerritoryLayer.bandWidth`). The head's base clears the band by 2
    /// points, the tip moved on if it must be; but the tip stays 4 points
    /// short of the applications, and never nearer the wall than the band's
    /// inner edge and 1.5 points. Where both cannot hold, the head shrinks,
    /// to 4 points at least, and its base enters the band. So with the side
    /// inset 0.2 of the map's shorter side, 148 units, and the band at its
    /// 7-point floor, below a scale of about 0.13 / `unit` the head of a
    /// 2.5-point line does not clear the band whole, and below about
    /// 0.034 / `unit`, where the band nearly fills the inset, the tip stands
    /// a fraction of a point past the applications' edge.
    nonisolated static func arrivalEnd(
        scale: CGFloat, unit: CGFloat, lineWidth: CGFloat, want: CGFloat, inset: CGFloat
    ) -> (past: CGFloat, head: CGFloat) {
        let bandIn = TerritoryLayer.bandWidth(at: scale, unit: unit) / 2, head = headLength(width: lineWidth)
        let cap = max(inset * scale - 4, bandIn + 1.5)
        let past = min(max(want, bandIn + head + 2), cap)
        return (past, max(4, min(head, past - bandIn - 1)))
    }

    /// `route` as the map draws it on screen, for a line `width` wide: each
    /// piece a cubic's four points, and its end. A line into an instance
    /// that arrives (its plan not egress, its end an arrowhead, its last
    /// piece level from where it crosses its wall) ends where `arrivalEnd`
    /// puts it: its last piece runs straight and level from the crossing to
    /// there, and its end carries the head's length. Every other route is
    /// drawn as its segments are. Where a line's end is placed on screen is
    /// decided here and only here. `inset` is the wall's side inset in world
    /// units and `unit` the map's unit (`MapMetrics`), as `arrivalEnd`
    /// takes them.
    static func drawn(
        _ route: Route,
        plan: WorldGeometry.LinePlan?,
        territory: WorldGeometry.Territory?,
        width: CGFloat,
        camera: Camera,
        viewport: CGSize,
        inset: CGFloat,
        unit: CGFloat
    ) -> (pieces: [[CGPoint]], end: LineEnd?) {
        var pieces = route.segments.map { s in
            [s.start, s.control1, s.control2, s.end].map { camera.screen($0, in: viewport) }
        }
        guard let last = route.segments.last, let lastPiece = pieces.last else { return (pieces, nil) }
        if let plan, let territory, !plan.isEgress, route.end == .arrow,
           last.start == plan.crossing, abs(last.end.y - last.start.y) < 1e-6 {
            let start = lastPiece[0]
            let wall = camera.screen(CGPoint(x: territory.inGate.x, y: 0), in: viewport).x
            let end = arrivalEnd(scale: camera.scale, unit: unit, lineWidth: width, want: lastPiece[3].x - wall, inset: inset)
            let tip = CGPoint(x: wall + end.past, y: start.y)
            let third = CGPoint(x: start.x + (tip.x - start.x) / 3, y: start.y)
            let twoThirds = CGPoint(x: start.x + (tip.x - start.x) * 2 / 3, y: start.y)
            pieces[pieces.count - 1] = [start, third, twoThirds, tip]
            return (pieces, LineEnd(kind: .arrow, tip: tip, from: twoThirds, head: end.head))
        }
        return (pieces, LineEnd(kind: route.end, tip: lastPiece[3], from: lastPiece[2]))
    }

    /// A path through cubic pieces of four points each.
    static func path(_ pieces: [[CGPoint]]) -> Path {
        var path = Path()
        for (i, piece) in pieces.enumerated() where piece.count == 4 {
            if i == 0 { path.move(to: piece[0]) }
            path.addCurve(to: piece[3], control1: piece[1], control2: piece[2])
        }
        return path
    }

    /// Points along cubic pieces of four points each, no more than 2 points
    /// apart along them, from each piece's start to its end. With `within`,
    /// only the pieces whose points lie partly inside it.
    static func sampled(_ pieces: [[CGPoint]], within: CGRect? = nil) -> [CGPoint] {
        var points: [CGPoint] = []
        for piece in pieces where piece.count == 4 {
            guard piece.allSatisfy({ $0.x.isFinite && $0.y.isFinite }) else { continue }
            if let within {
                let bounds = piece.dropFirst().reduce(CGRect(origin: piece[0], size: .zero)) { $0.union(CGRect(origin: $1, size: .zero)) }
                guard bounds.insetBy(dx: -1, dy: -1).intersects(within) else { continue }
            }
            // A point moves along a cubic at most three times its longest
            // leg as its parameter runs from 0 to 1.
            let legs = zip(piece, piece.dropFirst()).map { hypot($1.x - $0.x, $1.y - $0.y) }
            let steps = max(1, min(Int(((legs.max() ?? 0) * 3 / 2).rounded(.up)), 1 << 16))
            for i in 0...steps {
                let t = CGFloat(i) / CGFloat(steps), u = 1 - t
                let (a, b, c, d) = (u * u * u, 3 * u * u * t, 3 * u * t * t, t * t * t)
                points.append(CGPoint(
                    x: a * piece[0].x + b * piece[1].x + c * piece[2].x + d * piece[3].x,
                    y: a * piece[0].y + b * piece[1].y + c * piece[2].y + d * piece[3].y
                ))
            }
        }
        return points
    }

    /// How far right a device's line's label may reach, on screen, for a
    /// line into the instance whose wall is at `wall`: 8 points short of its
    /// band's outer edge, so neither the band nor the line's end there is
    /// ever under it. `unit` is the map's unit (`TerritoryLayer.bandWidth`).
    static func labelLimit(wall: CGFloat, camera: Camera, viewport: CGSize, unit: CGFloat) -> CGFloat {
        camera.screen(CGPoint(x: wall, y: 0), in: viewport).x - TerritoryLayer.bandWidth(at: camera.scale, unit: unit) / 2 - 8
    }

    /// Where the label of a line from a device that ends at its IN gate, an
    /// arrival just past it or a refusal in it, is drawn, `size` its chip's
    /// size and `origin` where its route puts the chip: its right edge no
    /// farther than `right`, its left no farther out than 20 points past
    /// the screen's, and clear of every device's card (`cards`), every
    /// gate's label (`names`) and every label drawn before it (`placed`).
    /// On its own line, slid left as far as `right` asks, where some point
    /// of `ownLine` lies inside it; else under its device's card, 4 points
    /// below it, then over it, 4 points above it, its leading edge at the
    /// card's or as far left as `right` asks, where no point of any other
    /// line drawn (`others`) lies within 2 points of it; else nowhere, and
    /// it is not drawn.
    nonisolated static func deviceLabelBox(
        size: CGSize,
        origin: CGPoint,
        right: CGFloat,
        ownLine: [CGPoint],
        device: CGRect?,
        cards: [CGRect],
        names: [CGRect],
        placed: [CGRect],
        others: [[CGPoint]]
    ) -> CGRect? {
        let meets = { (r: CGRect, list: [CGRect]) in
            list.contains { q in q.minX < r.maxX && q.maxX > r.minX && q.minY < r.maxY && q.maxY > r.minY }
        }
        let under = { (points: [CGPoint], r: CGRect, pad: CGFloat) in
            points.contains { q in q.x > r.minX - pad && q.x < r.maxX + pad && q.y > r.minY - pad && q.y < r.maxY + pad }
        }
        let clear = { (r: CGRect) in
            r.maxX <= right + 0.5 && r.minX >= -20 && !meets(r, cards) && !meets(r, names) && !meets(r, placed)
        }
        let on = CGRect(x: min(origin.x, right - size.width), y: origin.y, width: size.width, height: size.height)
        if clear(on), under(ownLine, on, 0) { return on }
        guard let device else { return nil }
        for y in [device.maxY + 4, device.minY - 4 - size.height] {
            let r = CGRect(x: min(device.minX, right - size.width), y: y, width: size.width, height: size.height)
            if clear(r), !others.contains(where: { under($0, r, 2) }) { return r }
        }
        return nil
    }

    /// One line as it is drawn: its path on screen, its end, how it looks,
    /// how wide, and how faded.
    struct Line {
        let path: Path
        let end: LineEnd?
        let style: EdgeStyle
        let width: CGFloat
        let opacity: Double
    }

    /// The refused cross's stroke.
    static let crossWidth: CGFloat = 2.5

    /// How far each of the refused cross's arms reaches from its middle,
    /// across and down.
    static let crossArm: CGFloat = 7

    /// Draws `lines` in order, each over its casing. On any of `knockouts`,
    /// and in the margin `knockoutPadding` wide round it, the line, its
    /// casing and its end are cut. An arrowhead or a cross whose line runs
    /// under one of them itself, at its tip or within the end's own length
    /// behind it, is first moved back along the line to where the line
    /// comes out from under the names, and drawn whole there
    /// (`placed(_:among:)`). Where there is no such place, or it has too
    /// little line behind it, turns the end more than 45 degrees, or lies
    /// past a name or a margin the line runs under again once out from
    /// under them (from the tip, if that lies under none), the end is drawn
    /// at its tip, and the names cut it there. So is an end that only
    /// grazes a name, and one whose line there passes only through the
    /// margin round a name, where it is cut. Within `knockoutPadding` of
    /// any of `yielding` only the line and its casing are cut, and its end,
    /// an arrowhead or a cross with its casing, is drawn whole where it is.
    /// A line that starts or ends under a name, or just past one, ends there:
    /// the round cap of its casing, which reaches past that end, is not
    /// drawn beside the name either, nor what a name leaves of a head it all
    /// but hides. At the line's end only `knockouts` count for that. A faded
    /// line is placed the same way, and drawn with its casing and its end in
    /// a layer of its own, faded as one, so the casing fades with it and
    /// never shows through the line; the layer is cut by `knockouts`, and
    /// the line inside it by `yielding`.
    ///
    /// Returns what each end drawn covers, with its casing, where it was
    /// drawn (`endCover`), so what is drawn over the lines can leave them
    /// uncovered.
    @discardableResult
    static func drawLines(_ lines: [Line], outside knockouts: [CGRect], yielding: [CGRect] = [], casing: Color, in context: GraphicsContext) -> [Path] {
        var covers: [Path] = []
        var context = context
        let pad = { (frames: [CGRect]) in frames.map { $0.insetBy(dx: -knockoutPadding, dy: -knockoutPadding) } }
        let names = pad(knockouts), yields = pad(yielding)
        // Filled nonzero, so where frames overlap the overlap is cut too,
        // as it would not be even-odd.
        let cut = { (frames: [CGRect]) in
            var path = Path()
            for frame in frames { path.addRect(frame) }
            return path
        }
        if !names.isEmpty { context.clip(to: cut(names), options: .inverse) }
        let passing = cut(yields)
        let starts = names + yields
        for line in lines {
            let line = names.isEmpty ? line : placed(line, among: knockouts)
            if let end = line.end { covers += endCover(end, width: line.width) }
            var context = context
            if !starts.isEmpty {
                let caps = capsPast(line, atStart: starts, atEnd: names)
                if !caps.isEmpty { context.clip(to: caps, options: .inverse) }
            }
            let draw = { (into: GraphicsContext) in
                var path = into
                if !yields.isEmpty { path.clip(to: passing, options: .inverse) }
                drawCased(line.path, end: line.end, style: line.style, width: line.width, casing: casing, in: path, ending: into)
            }
            if line.opacity < 1 {
                var faded = context
                faded.opacity = line.opacity
                faded.drawLayer { draw($0) }
            } else {
                draw(context)
            }
        }
        return covers
    }

    /// What an end covers as `drawCased` draws it: its arrowhead or cross,
    /// and its casing round it.
    static func endCover(_ end: LineEnd, width: CGFloat) -> [Path] {
        switch endShape(end, width: width) {
        case .arrow(let head, _):
            [head, head.strokedPath(StrokeStyle(lineWidth: casingWidth, lineJoin: .round))]
        case .cross(let cross):
            [cross.strokedPath(StrokeStyle(lineWidth: crossWidth + casingWidth, lineCap: .round))]
        }
    }

    /// The gates' bands, each a capsule in `bands`, drawn over `context`, a
    /// layer of the lines alone, only where the lines are and as much as
    /// they cover it (source-atop): filled with `color` at
    /// `TerritoryLayer.bandOpacity` and stroked with it, as the walls draw
    /// them under everything. Laid over the walls' bands, the layer comes
    /// out as the lines with a band drawn once over them, so the lines show
    /// through the band and its outline runs unbroken over them, and where
    /// no line is the band is the walls' alone. A line's end is drawn over
    /// a band: none is drawn again where an end covers (`ends`), as a
    /// refusal's cross on the wall.
    static func drawBands(_ bands: [CGRect], under ends: [Path], color: Color, in context: GraphicsContext) {
        var context = context
        context.blendMode = .sourceAtop
        let reach = bands.reduce(CGRect.null) { $0.union($1) }.insetBy(dx: -2, dy: -2)
        for cover in ends where cover.boundingRect.intersects(reach) {
            context.clip(to: cover, options: .inverse)
        }
        for rect in bands {
            let band = Capsule().path(in: rect)
            context.fill(band, with: .color(color.opacity(TerritoryLayer.bandOpacity)))
            context.stroke(band, with: .color(color), lineWidth: TerritoryLayer.bandStroke)
        }
    }

    /// How far apart, along a line, `placed(_:among:)` looks for a place
    /// for its end, at most. Between two names on the map, the places where
    /// an end fits may span less than half a point of line.
    static let placementStep: CGFloat = 0.1

    /// How many steps of `placementStep` `placed(_:among:)` takes along one
    /// piece of a line, at most: a line with a piece that may be longer,
    /// some 100,000 points, is left as it is.
    static let placementSteps = 1 << 20

    /// How far, in degrees, an end that `placed(_:among:)` moves may point
    /// from the way it points at its tip, at most.
    static let largestTurn: CGFloat = 45

    /// `line` as it is to be drawn among names whose own frames, unpadded,
    /// are `names`, each with the margin `knockoutPadding` wide round it in
    /// which `drawLines` cuts the line. Its end, drawn at its tip, covers
    /// its arrowhead or cross with that end's casing, and the round cap of
    /// the line's own casing around the tip. An end is moved only where it
    /// reaches into a name or its margin and its line runs under a name
    /// itself at its end: the line's middle lies inside a name's own frame
    /// at the tip, or within the end's own length (`endLength`) of line
    /// behind it. An end whose line there passes only through the margin
    /// round a name is left at its tip. An end that is moved goes back
    /// along the line to the nearest place where all of it lies outside
    /// every name and its margin, most often where the line comes out from
    /// under the name. There it points along the line as the line runs
    /// there, and the line is cut there, so the two are drawn as the same
    /// line ending at that place. The end is left at its tip, and the line
    /// whole, where that place has less line behind it than the end's own
    /// length, or there is none; where the line, once out from under the
    /// names and their margins (from its tip, if that lies under none),
    /// runs under a name or a margin again before that place; and where the
    /// way the line runs there is more than `largestTurn` degrees from the
    /// way the end points at its tip. So is
    /// an end that reaches into no name or margin.
    ///
    /// The end is taken to lie at the end of the path's last subpath. The
    /// line is walked back from there `placementStep` at a time: first for
    /// the end's own length, to see whether it runs under a name itself
    /// there, then for the place, which is found between the last step that
    /// reached a name or a margin and the first that did not, to within a
    /// ten-thousandth of a point. A line with a point that is not a finite
    /// number, or with a piece longer than `placementSteps` steps may
    /// cover, is left as it is.
    static func placed(_ line: Line, among names: [CGRect]) -> Line {
        guard let end = line.end, !names.isEmpty else { return line }
        let kind = end.kind, width = line.width, head = end.head
        // Only the names the end could reach from anywhere along the line:
        // their own frames, and with their margins (`padded`).
        let reach = endRadius(kind, width: width, head: head)
        let near = line.path.boundingRect.insetBy(dx: -reach, dy: -reach)
        let margin = { (frame: CGRect) in frame.insetBy(dx: -knockoutPadding, dy: -knockoutPadding) }
        let names = names.filter { margin($0).intersects(near) }
        let padded = names.map(margin)
        let arriving = CGVector(dx: end.tip.x - end.from.x, dy: end.tip.y - end.from.y)
        guard reaches(kind, width: width, head: head, tip: end.tip, along: arriving, into: padded) else { return line }

        var elements: [Path.Element] = []
        line.path.forEach { elements.append($0) }
        // The pieces of the last subpath, each with the element that draws
        // it.
        var pieces: [(element: Int, piece: Piece)] = []
        var current = CGPoint.zero, start = CGPoint.zero
        for (i, element) in elements.enumerated() {
            switch element {
            case .move(let to):
                pieces.removeAll()
                (current, start) = (to, to)
            case .line(let to):
                pieces.append((i, Piece(points: [current, to])))
                current = to
            case .quadCurve(let to, let control):
                pieces.append((i, Piece(points: [current, control, to])))
                current = to
            case .curve(let to, let control1, let control2):
                pieces.append((i, Piece(points: [current, control1, control2, to])))
                current = to
            case .closeSubpath:
                pieces.append((i, Piece(points: [current, start])))
                current = start
            }
        }
        guard pieces.allSatisfy({ entry in
            entry.piece.points.allSatisfy { $0.x.isFinite && $0.y.isFinite }
                && entry.piece.speedBound / placementStep <= CGFloat(placementSteps)
        }) else { return line }

        // The line up to the piece `k`, and that piece up to `cut`.
        let upTo = { (k: Int, cut: Piece.Cut) -> Path in
            var path = Path()
            for element in elements[..<pieces[k].element] {
                switch element {
                case .move(let to): path.move(to: to)
                case .line(let to): path.addLine(to: to)
                case .quadCurve(let to, let control): path.addQuadCurve(to: to, control: control)
                case .curve(let to, let control1, let control2): path.addCurve(to: to, control1: control1, control2: control2)
                case .closeSubpath: path.closeSubpath()
                }
            }
            let kept = cut.before
            switch kept.count {
            case 4: path.addCurve(to: kept[3], control1: kept[1], control2: kept[2])
            case 3: path.addQuadCurve(to: kept[2], control: kept[1])
            default: path.addLine(to: cut.point)
            }
            return path
        }
        let need = endLength(kind, width: width, head: head)
        // Whether a point lies under a name itself, and whether it lies
        // under a name or the margin round it.
        let underName = { (p: CGPoint) in names.contains { $0.contains(p) } }
        let under = { (p: CGPoint) in padded.contains { $0.contains(p) } }

        // Whether the line runs under a name itself at its tip, or within
        // the end's own length of line behind it. An end that only grazes a
        // name beside its line, or whose line there passes only through the
        // margin round a name, is left at its tip.
        var runsUnder = false
        var left = need
        within: for k in pieces.indices.reversed() {
            let piece = pieces[k].piece
            let steps = piece.steps
            var last = piece.points[piece.points.count - 1]
            for i in stride(from: steps, through: 0, by: -1) {
                let point = piece.point(at: CGFloat(i) / CGFloat(steps))
                left -= hypot(last.x - point.x, last.y - point.y)
                last = point
                guard left >= 0 else { break within }
                if underName(point) {
                    runsUnder = true
                    break within
                }
            }
        }
        guard runsUnder, let tipPiece = pieces.last?.piece else { return line }

        let lengths = pieces.map { $0.piece.length }
        let clear = { (cut: Piece.Cut) in
            guard let along = cut.direction else { return false }
            return !reaches(kind, width: width, head: head, tip: cut.point, along: along, into: padded)
        }
        // Whether the walk has come out from under the names and their
        // margins: from then on, a name or a margin the line runs under lies
        // between the end and any place farther back, and the end is left at
        // its tip.
        var out = !under(tipPiece.points[tipPiece.points.count - 1])
        // The least the cosine of the angle between the way the end points
        // at its tip and the way the line runs at the place may be.
        let straightEnough = cos(largestTurn * .pi / 180)

        var before = lengths.reduce(0, +)
        for k in pieces.indices.reversed() {
            let piece = pieces[k].piece
            before -= lengths[k]
            let steps = piece.steps, speed = piece.speedBound
            // How much line lies behind the point the walk last reached, and
            // the last step it took that reached a name or a margin, in this
            // piece.
            var behind = before + lengths[k]
            var reached: CGFloat? = k == pieces.count - 1 ? 1 : nil
            var last = piece.points[piece.points.count - 1]
            // The piece's own end is the line's tip, already tried, or the
            // start of the piece after it, tried with that piece's direction.
            for i in stride(from: k == pieces.count - 1 ? steps - 1 : steps, through: 0, by: -1) {
                let t = CGFloat(i) / CGFloat(steps)
                let cut = piece.cut(at: t)
                behind -= hypot(last.x - cut.point.x, last.y - cut.point.y)
                last = cut.point
                if !under(cut.point) {
                    out = true
                } else if out {
                    return line
                }
                guard clear(cut) else {
                    // Every place from here back has less line behind it.
                    if behind < need { return line }
                    reached = t
                    continue
                }
                var found = cut
                if var high = reached {
                    // Between the two steps, to within a ten-thousandth of
                    // a point.
                    var low = t
                    while (high - low) * speed > 0.0001 {
                        let middle = (low + high) / 2
                        let cut = piece.cut(at: middle)
                        if clear(cut) { (low, found) = (middle, cut) } else { high = middle }
                    }
                }
                guard behind + hypot(found.point.x - cut.point.x, found.point.y - cut.point.y) >= need,
                      let along = found.direction else { return line }
                let length = hypot(along.dx, along.dy)
                // Not where the line turns the end too far; within rounding,
                // a turn of exactly `largestTurn` is not too far. An end
                // that points no way at its tip, its `from` at its tip, is
                // left there.
                let cosine = (along.dx * arriving.dx + along.dy * arriving.dy) / (length * hypot(arriving.dx, arriving.dy))
                guard cosine >= straightEnough - 1e-12 else { return line }
                let tip = found.point
                let from = CGPoint(x: tip.x - along.dx / length, y: tip.y - along.dy / length)
                return Line(
                    path: upTo(k, found),
                    end: LineEnd(kind: kind, tip: tip, from: from, head: head),
                    style: line.style,
                    width: line.width,
                    opacity: line.opacity
                )
            }
        }
        return line
    }

    /// The least line an end needs behind it to be drawn where
    /// `placed(_:among:)` moves it, and how far behind its tip
    /// `placed(_:among:)` looks for its line running under a name itself:
    /// an arrowhead's length, `head` where it is given, or how far a
    /// cross's arms reach from its middle, with their casing.
    static func endLength(_ kind: Route.End, width: CGFloat, head: CGFloat? = nil) -> CGFloat {
        switch kind {
        case .arrow: head ?? headLength(width: width)
        case .wall: crossArm * 2.squareRoot() + (crossWidth + casingWidth) / 2
        }
    }

    /// How far from its tip any of an end reaches, with its casing and the
    /// round cap of its line's casing; an arrowhead `head` long where it is
    /// given.
    private static func endRadius(_ kind: Route.End, width: CGFloat, head: CGFloat? = nil) -> CGFloat {
        let cap = (width + casingWidth) / 2
        return switch kind {
        case .arrow: max(cap, (head ?? headLength(width: width)) * 1.25.squareRoot() + casingWidth / 2)
        case .wall: max(cap, endLength(.wall, width: width))
        }
    }

    /// Whether an end of `kind`, on a line `width` wide, drawn at `tip` and
    /// pointing along `along`, reaches into any of `names`: its arrowhead,
    /// `head` long where it is given, or its cross, the end's casing around
    /// it, or the round cap of the line's casing around the tip. Each name
    /// is first passed over when the bounds of all of that miss it, and
    /// every name at once when none lies within `endRadius` of the tip.
    private static func reaches(_ kind: Route.End, width: CGFloat, head: CGFloat? = nil, tip: CGPoint, along: CGVector, into names: [CGRect]) -> Bool {
        let radius = endRadius(kind, width: width, head: head)
        let around = CGRect(x: tip.x - radius, y: tip.y - radius, width: radius * 2, height: radius * 2)
        guard names.contains(where: { $0.intersects(around) }) else { return false }
        let cap = (width + casingWidth) / 2
        var bounds = CGRect(x: tip.x - cap, y: tip.y - cap, width: cap * 2, height: cap * 2)
        let length = max(hypot(along.dx, along.dy), 0.001)
        let corners = headCorners(tip, dx: along.dx / length, dy: along.dy / length, length: head ?? headLength(width: width))
        let arms = crossArms(tip)
        let edges: [(CGPoint, CGPoint)]
        let outline: CGFloat
        switch kind {
        case .arrow:
            edges = [(corners[0], corners[1]), (corners[1], corners[2]), (corners[2], corners[0])]
            outline = casingWidth / 2
            for corner in corners {
                bounds = bounds.union(CGRect(x: corner.x - outline, y: corner.y - outline, width: outline * 2, height: outline * 2))
            }
        case .wall:
            edges = arms
            outline = (crossWidth + casingWidth) / 2
            let span = crossArm + outline
            bounds = bounds.union(CGRect(x: tip.x - span, y: tip.y - span, width: span * 2, height: span * 2))
        }
        for name in names where name.intersects(bounds) {
            if distance(tip, name) < cap { return true }
            if edges.contains(where: { distance($0.0, $0.1, name) < outline }) { return true }
            // A name wholly inside the head.
            if kind == .arrow, inside(CGPoint(x: name.minX, y: name.minY), corners) { return true }
        }
        return false
    }

    /// How far `p` lies from `rect`: nought inside it.
    private static func distance(_ p: CGPoint, _ rect: CGRect) -> CGFloat {
        hypot(max(rect.minX - p.x, 0, p.x - rect.maxX), max(rect.minY - p.y, 0, p.y - rect.maxY))
    }

    /// How far the segment from `a` to `b` lies from `rect`: nought where it
    /// meets it. Apart, the two are nearest at an end of the segment or at
    /// a corner of the rectangle.
    private static func distance(_ a: CGPoint, _ b: CGPoint, _ rect: CGRect) -> CGFloat {
        // The segment clipped to the rectangle's four sides in turn: it
        // meets the rectangle when some of it is left.
        var (low, high): (CGFloat, CGFloat) = (0, 1)
        let (dx, dy) = (b.x - a.x, b.y - a.y)
        var meets = true
        for (p, q) in [(-dx, a.x - rect.minX), (dx, rect.maxX - a.x), (-dy, a.y - rect.minY), (dy, rect.maxY - a.y)] {
            if p == 0 {
                if q < 0 { meets = false }
            } else if p < 0 {
                low = max(low, q / p)
            } else {
                high = min(high, q / p)
            }
        }
        if meets, low <= high { return 0 }
        let corners = [
            CGPoint(x: rect.minX, y: rect.minY), CGPoint(x: rect.maxX, y: rect.minY),
            CGPoint(x: rect.minX, y: rect.maxY), CGPoint(x: rect.maxX, y: rect.maxY),
        ]
        let toCorners = corners.map { c in
            let length = dx * dx + dy * dy
            let t = length > 0 ? min(max(((c.x - a.x) * dx + (c.y - a.y) * dy) / length, 0), 1) : 0
            return hypot(c.x - (a.x + t * dx), c.y - (a.y + t * dy))
        }
        return min(distance(a, rect), distance(b, rect), toCorners.min() ?? .infinity)
    }

    /// Whether `p` lies inside the triangle `corners`, or on its edge.
    private static func inside(_ p: CGPoint, _ corners: [CGPoint]) -> Bool {
        let turns = [(corners[0], corners[1]), (corners[1], corners[2]), (corners[2], corners[0])].map { a, b in
            (b.x - a.x) * (p.y - a.y) - (b.y - a.y) * (p.x - a.x)
        }
        return turns.allSatisfy { $0 >= 0 } || turns.allSatisfy { $0 <= 0 }
    }

    /// A straight line, or a quadratic or cubic curve, by its points, as one
    /// piece of a path.
    private struct Piece {
        let points: [CGPoint]

        /// The piece up to a point on it.
        struct Cut {
            /// The points of the piece before the cut, the last of them the
            /// point the piece is cut at.
            let before: [CGPoint]
            /// The way the piece runs there, or nil where it does not move.
            let direction: CGVector?
            var point: CGPoint { before[before.count - 1] }
        }

        /// The piece cut at `t`, by de Casteljau's construction.
        func cut(at t: CGFloat) -> Cut {
            var level = points
            var before = [level[0]]
            var last = (level[0], level[level.count - 1])
            while level.count > 1 {
                if level.count == 2 { last = (level[0], level[1]) }
                level = zip(level, level.dropFirst()).map { a, b in
                    CGPoint(x: a.x + (b.x - a.x) * t, y: a.y + (b.y - a.y) * t)
                }
                before.append(level[0])
            }
            // The last two points of the construction run along the piece;
            // where they meet, the nearest earlier point that does not.
            let point = level[0]
            var direction = CGVector(dx: last.1.x - last.0.x, dy: last.1.y - last.0.y)
            if hypot(direction.dx, direction.dy) < 1e-9 {
                guard let behind = before.dropLast().last(where: { hypot($0.x - point.x, $0.y - point.y) > 1e-9 }) else {
                    return Cut(before: before, direction: nil)
                }
                direction = CGVector(dx: point.x - behind.x, dy: point.y - behind.y)
            }
            return Cut(before: before, direction: direction)
        }

        /// How fast a point moves along the piece, at most, as its
        /// parameter runs from 0 to 1.
        var speedBound: CGFloat {
            let legs = zip(points, points.dropFirst()).map { hypot($1.x - $0.x, $1.y - $0.y) }
            return CGFloat(points.count - 1) * (legs.max() ?? 0)
        }

        /// How many steps of the parameter take no more than
        /// `placementStep` of line each.
        var steps: Int { max(1, Int((speedBound / ConnectionLayer.placementStep).rounded(.up))) }

        /// The point at `t`.
        func point(at t: CGFloat) -> CGPoint {
            let u = 1 - t
            let p = points
            switch p.count {
            case 4:
                let (a, b, c, d) = (u * u * u, 3 * u * u * t, 3 * u * t * t, t * t * t)
                return CGPoint(x: a * p[0].x + b * p[1].x + c * p[2].x + d * p[3].x, y: a * p[0].y + b * p[1].y + c * p[2].y + d * p[3].y)
            case 3:
                let (a, b, c) = (u * u, 2 * u * t, t * t)
                return CGPoint(x: a * p[0].x + b * p[1].x + c * p[2].x, y: a * p[0].y + b * p[1].y + c * p[2].y)
            default:
                return CGPoint(x: u * p[0].x + t * p[1].x, y: u * p[0].y + t * p[1].y)
            }
        }

        /// The piece's length, along those steps.
        var length: CGFloat {
            let steps = self.steps
            var total: CGFloat = 0
            var last = points[0]
            for i in 1...steps {
                let point = point(at: CGFloat(i) / CGFloat(steps))
                total += hypot(point.x - last.x, point.y - last.y)
                last = point
            }
            return total
        }
    }

    /// Around each end of `line` that comes out from under a name, the line
    /// running under the name just behind it: as far as its casing's round
    /// cap reaches, and a point more, both along the line and across it.
    /// So neither that cap nor a sliver of a head the name all but hides is
    /// left beside the name; an arrowhead's own casing reaches less far past
    /// its tip. The names are `atStart` at the line's start and `atEnd` at
    /// its end. An end the line arrives at from outside a name keeps all of
    /// itself that the name leaves. At its end, `line` is as
    /// `placed(_:among:)` leaves it: an end it moves lies clear of every
    /// name, so nothing is cut around it; one it leaves at its tip is cut
    /// here like any other.
    private static func capsPast(_ line: Line, atStart: [CGRect], atEnd: [CGRect]) -> Path {
        var points: [CGPoint] = []
        line.path.forEach { element in
            switch element {
            case .move(let to), .line(let to): points.append(to)
            case .quadCurve(let to, let control): points += [control, to]
            case .curve(let to, let control1, let control2): points += [control1, control2, to]
            case .closeSubpath: break
            }
        }
        guard let first = points.first, let last = points.last else { return Path() }
        let apart = { (a: CGPoint, b: CGPoint) in hypot(a.x - b.x, a.y - b.y) > 0.01 }
        let reach = (line.width + casingWidth) / 2 + 1
        var caps = Path()
        let ends = [(first, points.first { apart($0, first) }, atStart), (last, points.last { apart($0, last) }, atEnd)]
        for (end, behind, names) in ends where !names.isEmpty {
            guard let behind else {
                if names.contains(where: { $0.contains(end) }) {
                    caps.addEllipse(in: CGRect(x: end.x - reach, y: end.y - reach, width: reach * 2, height: reach * 2))
                }
                continue
            }
            // Out of the line, and across it.
            let length = hypot(end.x - behind.x, end.y - behind.y)
            let out = CGVector(dx: (end.x - behind.x) / length * reach, dy: (end.y - behind.y) / length * reach)
            let across = CGVector(dx: -out.dy, dy: out.dx)
            guard names.contains(where: { $0.contains(CGPoint(x: end.x - out.dx, y: end.y - out.dy)) }) else { continue }
            caps.move(to: CGPoint(x: end.x + across.dx - out.dx, y: end.y + across.dy - out.dy))
            caps.addLine(to: CGPoint(x: end.x + across.dx + out.dx, y: end.y + across.dy + out.dy))
            caps.addLine(to: CGPoint(x: end.x - across.dx + out.dx, y: end.y - across.dy + out.dy))
            caps.addLine(to: CGPoint(x: end.x - across.dx - out.dx, y: end.y - across.dy - out.dy))
            caps.closeSubpath()
        }
        return caps
    }

    /// A line and its end, each over a casing of its own. Every casing is
    /// drawn first, so none cuts a line it lies under; then the line; then
    /// its end. Into an arrowhead the line stops just past the head's base,
    /// under the head, so its round cap never shows past the tip. The line
    /// and its casing are drawn into `context`, and the end and its casing
    /// into `ending`, or into `context` when it is not given.
    static func drawCased(
        _ path: Path,
        end: LineEnd?,
        style: EdgeStyle,
        width: CGFloat,
        casing: Color,
        in context: GraphicsContext,
        ending: GraphicsContext? = nil
    ) {
        let ends = ending ?? context
        let shape = end.map { Self.endShape($0, width: width) }
        context.stroke(path, with: .color(casing), style: StrokeStyle(lineWidth: width + casingWidth, lineCap: .round, lineJoin: .round))
        switch shape {
        case .arrow(let head, _):
            ends.stroke(head, with: .color(casing), style: StrokeStyle(lineWidth: casingWidth, lineJoin: .round))
        case .cross(let cross):
            ends.stroke(cross, with: .color(casing), style: StrokeStyle(lineWidth: crossWidth + casingWidth, lineCap: .round))
        case nil:
            break
        }
        var line = context
        if case .arrow(_, let under) = shape {
            line.clip(to: under, options: .inverse)
        }
        line.stroke(path, with: .color(style.color), style: StrokeStyle(lineWidth: width, lineCap: style.cap, lineJoin: .round, dash: style.dash))
        switch shape {
        case .arrow(let head, _):
            ends.fill(head, with: .color(style.color))
        case .cross(let cross):
            ends.stroke(cross, with: .color(style.color), style: StrokeStyle(lineWidth: crossWidth, lineCap: .round))
        case nil:
            break
        }
    }

    private enum EndShape {
        /// The head, and where the line is not drawn: from just past the
        /// head's base to just beyond its tip.
        case arrow(head: Path, under: Path)
        /// Refused here: a cross on the wall, and nothing beyond it.
        case cross(Path)
    }

    private static func endShape(_ end: LineEnd, width: CGFloat) -> EndShape {
        let tip = end.tip
        var dx = tip.x - end.from.x, dy = tip.y - end.from.y
        let length = max(hypot(dx, dy), 0.001)
        dx /= length
        dy /= length
        switch end.kind {
        case .arrow:
            let size = end.head ?? headLength(width: width)
            let corners = headCorners(tip, dx: dx, dy: dy, length: size)
            var head = Path()
            head.move(to: corners[0])
            head.addLine(to: corners[1])
            head.addLine(to: corners[2])
            head.closeSubpath()
            // From a point past the base, where the head is wider than the
            // line, to beyond the line's cap at the tip, as wide as the head
            // and a line's width more.
            let near = size - 1, far = width + 1, half = size * 0.5 + width
            var under = Path()
            under.move(to: CGPoint(x: tip.x - dx * near - dy * half, y: tip.y - dy * near + dx * half))
            under.addLine(to: CGPoint(x: tip.x + dx * far - dy * half, y: tip.y + dy * far + dx * half))
            under.addLine(to: CGPoint(x: tip.x + dx * far + dy * half, y: tip.y + dy * far - dx * half))
            under.addLine(to: CGPoint(x: tip.x - dx * near + dy * half, y: tip.y - dy * near - dx * half))
            under.closeSubpath()
            return .arrow(head: head, under: under)
        case .wall:
            var cross = Path()
            for (from, to) in crossArms(tip) {
                cross.move(to: from)
                cross.addLine(to: to)
            }
            return .cross(cross)
        }
    }

    /// How long an arrowhead is on a line `width` wide, unless its end
    /// says otherwise (`LineEnd.head`).
    nonisolated static func headLength(width: CGFloat) -> CGFloat {
        6 + width * 1.5
    }

    /// An arrowhead's corners: its tip, and the two ends of its base,
    /// `length` back along (`dx`, `dy`), a unit vector, and half as far
    /// across.
    private static func headCorners(_ tip: CGPoint, dx: CGFloat, dy: CGFloat, length: CGFloat) -> [CGPoint] {
        let size = length
        return [
            tip,
            CGPoint(x: tip.x - dx * size - dy * size * 0.5, y: tip.y - dy * size + dx * size * 0.5),
            CGPoint(x: tip.x - dx * size + dy * size * 0.5, y: tip.y - dy * size - dx * size * 0.5),
        ]
    }

    /// The refused cross's two strokes through `tip`, each `crossArm` out
    /// from it across and down, either way.
    private static func crossArms(_ tip: CGPoint) -> [(CGPoint, CGPoint)] {
        let size = crossArm
        return [
            (CGPoint(x: tip.x - size, y: tip.y - size), CGPoint(x: tip.x + size, y: tip.y + size)),
            (CGPoint(x: tip.x - size, y: tip.y + size), CGPoint(x: tip.x + size, y: tip.y - size)),
        ]
    }

    /// A line's label as it is drawn: its text, 11 points, in `color`,
    /// lighter when the line is stale, and the size of the chip it is drawn
    /// on, the text's and 6 points across and 3 down on each side. Nil for
    /// an empty label.
    private static func labelChip(_ label: String, _ context: GraphicsContext, color: Color, stale: Bool) -> (text: GraphicsContext.ResolvedText, size: CGSize)? {
        guard !label.isEmpty else { return nil }
        let text = context.resolve(
            Text(label)
                .font(.system(size: 11, weight: .medium))
                .foregroundStyle(color.opacity(stale ? 0.6 : 1))
        )
        let size = text.measure(in: CGSize(width: 320, height: 40))
        return (text, CGSize(width: size.width + 12, height: size.height + 6))
    }

    /// A line's label as the map places it (`placeLabels`): which of the
    /// labels given, what it says, where its chip is drawn, on screen, and
    /// how many lines it stands for: one, or a stack's, where its chip says
    /// how many there are.
    nonisolated struct PlacedLabel: Equatable {
        let index: Int
        let text: String
        let rect: CGRect
        var lines = 1
    }

    /// Where the labels of the lines given, `labels`, are drawn, and what
    /// each says, in the order they are drawn, each chip `size` of its text:
    /// - first those that start beside a host, in the order of their points:
    ///   labels sharing a point stack, by their lines' ids, lifted and
    ///   lowered about it (`labelRect`); a stack taller than its host's
    ///   rows, `room`, is one chip at its point saying how many lines there
    ///   are;
    /// - then those centred on their lines, the labels of lines inside a
    ///   wall, which overlap no label drawn before them, no other of them
    ///   and no name, `names` (a group's header, an application's name):
    ///   where their chips would overlap one another, they stack as labels
    ///   sharing a point do, each on its own line, top to bottom in their
    ///   points' order; one that still overlaps a label or a name says only
    ///   its first part, before " · ", and one that overlaps even so is not
    ///   drawn.
    /// The order never depends on a dictionary's.
    nonisolated static func placeLabels(
        _ labels: [(route: Route, id: String, text: String)],
        size: (String) -> CGSize,
        names: [CGRect],
        room: CGFloat,
        camera: Camera,
        viewport: CGSize
    ) -> [PlacedLabel] {
        let key = { (i: Int) in labels[i].route.labelPoint }
        let byPoint = { (a: Int, b: Int) -> Bool in
            let p = key(a), q = key(b)
            if p.y != q.y { return p.y < q.y }
            if p.x != q.x { return p.x < q.x }
            return labels[a].id < labels[b].id
        }
        var placements: [PlacedLabel] = []
        var placed: [CGRect] = []

        // Beside the hosts: each point's stack, in the points' order. A
        // label with no words keeps its place in its stack and draws no
        // chip.
        let leading = labels.indices.filter { labels[$0].route.labelPlacement == .leading }.sorted(by: byPoint)
        var stack: [Int] = []
        func flush() {
            defer { stack.removeAll() }
            guard let first = stack.first else { return }
            if stack.count > 1, CGFloat(stack.count) * 23 > room {
                var single = labels[first].route
                single.labelStack = (0, 1)
                let text = "\(stack.count) lines"
                let rect = labelRect(single, size: size(text), camera: camera, viewport: viewport)
                placements.append(PlacedLabel(index: first, text: text, rect: rect, lines: stack.count))
                placed.append(rect)
                return
            }
            for (position, i) in stack.enumerated() where !labels[i].text.isEmpty {
                var route = labels[i].route
                route.labelStack = (position, stack.count)
                let rect = labelRect(route, size: size(labels[i].text), camera: camera, viewport: viewport)
                placements.append(PlacedLabel(index: i, text: labels[i].text, rect: rect))
                placed.append(rect)
            }
        }
        for i in leading {
            if let last = stack.last, key(last) != key(i) { flush() }
            stack.append(i)
        }
        flush()

        // On their lines: those whose chips overlap, at their own places,
        // form one stack.
        let onLines = labels.indices.filter { labels[$0].route.labelPlacement == .centered }.sorted(by: byPoint)
        let centred = onLines.filter { !labels[$0].text.isEmpty }
        var own: [Int: CGRect] = [:]
        var ownStack: [Int: (index: Int, count: Int)] = [:]
        for i in centred {
            var route = labels[i].route
            let sharing = onLines.filter { key($0) == key(i) }
            route.labelStack = (sharing.firstIndex(of: i) ?? 0, sharing.count)
            ownStack[i] = route.labelStack
            own[i] = labelRect(route, size: size(labels[i].text), camera: camera, viewport: viewport)
        }
        var stacks: [[Int]] = []
        var stackOf: [Int: Int] = [:]
        for i in centred {
            let touching = Set(centred.compactMap { j -> Int? in
                guard j != i, let s = stackOf[j], let a = own[i], let b = own[j], a.intersects(b) else { return nil }
                return s
            }).sorted()
            if let into = touching.first {
                for other in touching.dropFirst().reversed() {
                    stacks[into] += stacks[other]
                    stacks[other] = []
                }
                stacks[into].append(i)
                for j in stacks[into] { stackOf[j] = into }
            } else {
                stackOf[i] = stacks.count
                stacks.append([i])
            }
        }
        for members in stacks where !members.isEmpty {
            let ordered = members.sorted(by: byPoint)
            for (position, i) in ordered.enumerated() {
                var route = labels[i].route
                route.labelStack = ordered.count == 1 ? ownStack[i] ?? (0, 1) : (position, ordered.count)
                let full = labels[i].text
                let short = full.components(separatedBy: " · ").first ?? full
                for text in short == full ? [full] : [full, short] {
                    let rect = labelRect(route, size: size(text), camera: camera, viewport: viewport)
                    if placed.contains(where: { $0.intersects(rect) }) || names.contains(where: { $0.intersects(rect) }) { continue }
                    placements.append(PlacedLabel(index: i, text: text, rect: rect))
                    placed.append(rect)
                    break
                }
            }
        }
        return placements
    }

    /// Where a label whose chip is `size` stands for `route`, on screen:
    /// starting at its label point, or centred on it, lifted or lowered
    /// among the labels that share the point.
    nonisolated static func labelRect(_ route: Route, size: CGSize, camera: Camera, viewport: CGSize) -> CGRect {
        let point = camera.screen(route.labelPoint, in: viewport)
        let origin = switch route.labelPlacement {
        case .leading: CGPoint(x: point.x, y: point.y - size.height / 2)
        case .centered: CGPoint(x: point.x - size.width / 2, y: point.y - size.height / 2)
        }
        // Labels sharing a point stack in screen points, so they stay apart
        // at every zoom.
        let lift = (CGFloat(route.labelStack.index) - CGFloat(route.labelStack.count - 1) / 2) * (size.height + 4)
        return CGRect(origin: CGPoint(x: origin.x, y: origin.y + lift), size: size)
    }

    /// A label's chip at `rect`, its text in the middle.
    private static func drawChip(_ text: GraphicsContext.ResolvedText, in rect: CGRect, _ context: GraphicsContext, color: Color, chip: Color) {
        let shape = Capsule().path(in: rect)
        context.fill(shape, with: .color(chip))
        context.stroke(shape, with: .color(color.opacity(0.35)), lineWidth: 1)
        context.draw(text, at: CGPoint(x: rect.midX, y: rect.midY), anchor: .center)
    }
}

/// The frames of the map's names, which the over tier's lines pass under: an
/// app's name at every level of its panel (the marker's name, the glance's
/// name band, the still frame's name tag, the full panel's title bar), a
/// group's header, an instance's label and a gate's label. Each name
/// publishes its bounds (`mapName()`, or for a gate's label
/// `mapNameYieldingToLineEnds()`), and the map resolves them where it draws
/// the over tier (`overMapNames(_:)`). A name that is not drawn publishes
/// nothing.
///
/// A gate's label yields to a line's end: it lies under the hosts' and the
/// devices' cards outside the wall, where lines end, so a line's arrowhead
/// or refusal's cross is drawn whole over it, and only the line and its
/// casing pass under it. No line, casing or end is drawn over any other
/// name, nor in the margin round it (`ConnectionLayer.knockoutPadding`).
/// An arrowhead or a cross whose line runs under one itself, at its tip or
/// within the end's own length behind it, is drawn back along its line
/// where it comes out from under the name, clear of every such name and
/// its margin, when there is enough line there, it is not turned more than
/// 45 degrees there, and the line, once out from under the names and their
/// margins (from the end's tip, if that lies under none), runs under none
/// again before that place. Otherwise it is drawn at its tip, and the name
/// cuts what lies under it; so is an end that only grazes a name, and one
/// whose line there passes only through the margin round a name, where it
/// is cut.
///
/// A name's frame is where the map lays the name out, on the screen's
/// pixels. So where a line runs within a pixel of a name's own edge, a pan
/// or a zoom by less than a pixel can move its end from its tip to where
/// its line comes out from under the names, and back.
nonisolated struct MapNames: PreferenceKey {
    /// One name's bounds, and whether it yields to a line's end.
    nonisolated struct Name {
        let bounds: Anchor<CGRect>
        let yields: Bool
    }

    /// The names' frames in one view's coordinates: those no part of a line
    /// is drawn near (`hard`), and the gates' labels, which yield to a
    /// line's end (`yielding`).
    nonisolated struct Frames {
        var hard: [CGRect] = []
        var yielding: [CGRect] = []
    }

    static var defaultValue: [Name] { [] }

    static func reduce(value: inout [Name], nextValue: () -> [Name]) {
        value += nextValue()
    }
}

extension View {
    /// Marks this view as one of the map's names: the over tier's lines
    /// pass under its frame, and no line, casing or end is drawn there or
    /// in the margin round it. An end that reaches it is drawn back along
    /// its line where it clears every such name and its margin when its
    /// line runs under one of them itself, at its tip or within the end's
    /// own length behind it, where it can be (`ConnectionLayer`);
    /// otherwise, and where its line there passes only through the margin,
    /// it is drawn at its tip, and cut by the name.
    func mapName() -> some View {
        anchorPreference(key: MapNames.self, value: .bounds) { [MapNames.Name(bounds: $0, yields: false)] }
    }

    /// Marks this view as one of the map's names that yields to a line's
    /// end: the over tier's lines and their casings pass under its frame,
    /// and a line's arrowhead or cross is drawn whole over it.
    func mapNameYieldingToLineEnds() -> some View {
        anchorPreference(key: MapNames.self, value: .bounds) { [MapNames.Name(bounds: $0, yields: true)] }
    }

    /// `content` drawn over this view, given the frames of the map's names
    /// inside it, in this view's own coordinates, wherever each is placed.
    func overMapNames(@ViewBuilder _ content: @escaping (MapNames.Frames) -> some View) -> some View {
        overlayPreferenceValue(MapNames.self) { names in
            GeometryReader { proxy in
                content(MapNames.Frames(
                    hard: names.filter { !$0.yields }.map { proxy[$0.bounds] },
                    yielding: names.filter(\.yields).map { proxy[$0.bounds] }
                ))
            }
        }
    }
}

/// How a connection looks, from what kind it is and what is known about it.
/// Solid means FatLine counted it; dots mean only declared; red with short
/// dashes means refused, so a refusal reads without its colour too; violet
/// dashes mean decided but not built. No two grades share a dash.
struct EdgeStyle {
    let color: Color
    let width: CGFloat
    let dash: [CGFloat]
    /// Round, except on the refused line: round caps would close its short
    /// gaps.
    var cap: CGLineCap { dash == Self.deniedDash ? .butt : .round }

    /// The refused line's dash, which no other line uses.
    static let deniedDash: [CGFloat] = [2, 3]

    /// `health` is the health of the device a line starts at, if it does.
    /// Every colour is a meaning colour, fixed on every wallpaper, but for a
    /// keeper whose health was not read, drawn in the palette's secondary
    /// text.
    init(_ connection: Connection, health: Device.Health = .healthy, palette: Palette) {
        switch (connection.kind, connection.evidence) {
        case (_, .denied):
            (color, width, dash) = (palette.denied, 2, Self.deniedDash)
        case (_, .planned):
            (color, width, dash) = (palette.planned, 2, [8, 6])
        case (_, .declared):
            (color, width, dash) = (palette.declared, 1.8, [0.5, 6])
        case (.egress, .observed):
            (color, width, dash) = (palette.observed, 2, [])
        case (.tunnel, .observed):
            (color, width, dash) = (palette.observed, 2.6, [])
        case (.keeper, .observed):
            let color: Color = switch health {
            case .healthy: palette.keeper
            case .expired, .revoked, .unseen: palette.warning
            case .unknown: palette.secondaryText
            }
            (self.color, width, dash) = (color, 2, [7, 6])
        case (.storage, .observed):
            (color, width, dash) = (palette.storage, 2, [6, 5])
        case (.appToApp, .observed):
            (color, width, dash) = (palette.planned, 2, [])
        case (.watch, .observed):
            (color, width, dash) = (palette.watch, 1.5, [3, 5])
        }
    }
}
