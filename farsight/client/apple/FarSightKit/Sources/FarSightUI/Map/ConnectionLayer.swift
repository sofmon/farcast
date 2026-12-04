import SwiftUI
import FarSightCore

/// The connections, drawn twice: once under the panels, for lines that stay
/// inside an instance, and once over them, for lines that cross a wall and
/// for everything the focused app touches. Labels are always on top, except
/// for lines dimmed by another app's focus, which have none. On the map the
/// over tier also draws the gates' bands again over its lines, where they
/// are, and under their ends (`drawBands`): the walls draw the bands under
/// everything, so a band lies over the lines that cross it, reads whole
/// along its wall, and the lines show through it.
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
    static let casingWidth: CGFloat = 3

    /// How far around a name's frame no line is drawn.
    static let knockoutPadding: CGFloat = 2

    var body: some View {
        let palette = self.palette
        let connections = model.world.connections
        let routes = model.routes
        let focus = model.focus
        let filter = model.filter
        let devices = model.index.devices

        Canvas { context, size in
            let screen = CGRect(origin: .zero, size: size).insetBy(dx: -20, dy: -20)
            var lines: [Line] = []
            var labels: [(Route, Connection, EdgeStyle)] = []

            for connection in connections {
                guard filter.shows(connection, focus: focus), let route = routes[connection.id] else { continue }
                let emphasis = Emphasis(connection, focus: focus)
                // With an app focused, only its own lines rise above the
                // panels; the rest dim and sink under them, so none crosses
                // the app the operator is looking at.
                let over = emphasis == .lifted || (emphasis == .normal && connection.crossesWall)
                let health: Device.Health = if case .device(let id) = connection.from { devices[id]?.health ?? .healthy } else { .healthy }
                let style = EdgeStyle(connection, health: health, palette: palette)

                if over == (tier == .over) {
                    var path = Path()
                    for (i, segment) in route.segments.enumerated() {
                        let start = camera.screen(segment.start, in: viewport)
                        if i == 0 { path.move(to: start) }
                        path.addCurve(
                            to: camera.screen(segment.end, in: viewport),
                            control1: camera.screen(segment.control1, in: viewport),
                            control2: camera.screen(segment.control2, in: viewport)
                        )
                    }
                    guard path.boundingRect.intersects(screen) else { continue }

                    let end = route.segments.last.map {
                        LineEnd(kind: route.end, tip: camera.screen($0.end, in: viewport), from: camera.screen($0.control2, in: viewport))
                    }
                    lines.append(Line(
                        path: path,
                        end: end,
                        style: style,
                        width: style.width * (emphasis == .lifted ? 1.4 : 1),
                        opacity: (emphasis == .dimmed ? 0.16 : 1) * (connection.isStale ? 0.45 : 1)
                    ))
                }
                // Labels are fixed-size chips; below this scale they would
                // crowd each other at the hosts, so the lines speak alone.
                if tier == .over, emphasis != .dimmed, camera.scale > 0.1 {
                    labels.append((route, connection, style))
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

            // Stacks are counted from the labels actually drawn — a dimmed
            // or filtered line leaves its stack. A stack may take only its
            // host's own rows; one that would not fit says how many lines
            // there are.
            let room = (Metrics.host.height + Metrics.hostGap) * camera.scale
            var stacks: [String: [Int]] = [:]
            for (i, label) in labels.enumerated() {
                stacks["\(label.0.labelPoint.x),\(label.0.labelPoint.y)", default: []].append(i)
            }
            for members in stacks.values {
                let ordered = members.sorted { labels[$0].1.id < labels[$1].1.id }
                if ordered.count > 1, CGFloat(ordered.count) * 23 > room {
                    var single = labels[ordered[0]].0
                    single.labelStack = (0, 1)
                    Self.drawLabel("\(ordered.count) lines", single, context, camera: camera, viewport: viewport, color: palette.secondaryText, chip: palette.chip, stale: false)
                    continue
                }
                for (position, i) in ordered.enumerated() {
                    var (route, connection, style) = labels[i]
                    route.labelStack = (position, ordered.count)
                    Self.drawLabel(Display.name(connection.label), route, context, camera: camera, viewport: viewport, color: style.color, chip: palette.chip, stale: connection.isStale)
                }
            }
        }
    }

    /// Where a line ends and how: an arrowhead, or the cross of a refusal,
    /// at `tip`, the line arriving from the direction of `from`.
    struct LineEnd {
        let kind: Route.End
        let tip: CGPoint
        let from: CGPoint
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
        let kind = end.kind, width = line.width
        // Only the names the end could reach from anywhere along the line:
        // their own frames, and with their margins (`padded`).
        let reach = endRadius(kind, width: width)
        let near = line.path.boundingRect.insetBy(dx: -reach, dy: -reach)
        let margin = { (frame: CGRect) in frame.insetBy(dx: -knockoutPadding, dy: -knockoutPadding) }
        let names = names.filter { margin($0).intersects(near) }
        let padded = names.map(margin)
        let arriving = CGVector(dx: end.tip.x - end.from.x, dy: end.tip.y - end.from.y)
        guard reaches(kind, width: width, tip: end.tip, along: arriving, into: padded) else { return line }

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
        let need = endLength(kind, width: width)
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
            return !reaches(kind, width: width, tip: cut.point, along: along, into: padded)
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
                    end: LineEnd(kind: kind, tip: tip, from: from),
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
    /// an arrowhead's length, or how far a cross's arms reach from its
    /// middle, with their casing.
    static func endLength(_ kind: Route.End, width: CGFloat) -> CGFloat {
        switch kind {
        case .arrow: headLength(width: width)
        case .wall: crossArm * 2.squareRoot() + (crossWidth + casingWidth) / 2
        }
    }

    /// How far from its tip any of an end reaches, with its casing and the
    /// round cap of its line's casing.
    private static func endRadius(_ kind: Route.End, width: CGFloat) -> CGFloat {
        let cap = (width + casingWidth) / 2
        return switch kind {
        case .arrow: max(cap, headLength(width: width) * 1.25.squareRoot() + casingWidth / 2)
        case .wall: max(cap, endLength(.wall, width: width))
        }
    }

    /// Whether an end of `kind`, on a line `width` wide, drawn at `tip` and
    /// pointing along `along`, reaches into any of `names`: its arrowhead or
    /// cross, the end's casing around it, or the round cap of the line's
    /// casing around the tip. Each name is first passed over when the
    /// bounds of all of that miss it, and every name at once when none lies
    /// within `endRadius` of the tip.
    private static func reaches(_ kind: Route.End, width: CGFloat, tip: CGPoint, along: CGVector, into names: [CGRect]) -> Bool {
        let radius = endRadius(kind, width: width)
        let around = CGRect(x: tip.x - radius, y: tip.y - radius, width: radius * 2, height: radius * 2)
        guard names.contains(where: { $0.intersects(around) }) else { return false }
        let cap = (width + casingWidth) / 2
        var bounds = CGRect(x: tip.x - cap, y: tip.y - cap, width: cap * 2, height: cap * 2)
        let length = max(hypot(along.dx, along.dy), 0.001)
        let head = headCorners(tip, dx: along.dx / length, dy: along.dy / length, width: width)
        let arms = crossArms(tip)
        let edges: [(CGPoint, CGPoint)]
        let outline: CGFloat
        switch kind {
        case .arrow:
            edges = [(head[0], head[1]), (head[1], head[2]), (head[2], head[0])]
            outline = casingWidth / 2
            for corner in head {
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
            if kind == .arrow, inside(CGPoint(x: name.minX, y: name.minY), head) { return true }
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
            let size = headLength(width: width)
            let corners = headCorners(tip, dx: dx, dy: dy, width: width)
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

    /// How long an arrowhead is on a line `width` wide.
    static func headLength(width: CGFloat) -> CGFloat {
        6 + width * 1.5
    }

    /// An arrowhead's corners: its tip, and the two ends of its base, its
    /// length back along (`dx`, `dy`), a unit vector, and half as far across.
    private static func headCorners(_ tip: CGPoint, dx: CGFloat, dy: CGFloat, width: CGFloat) -> [CGPoint] {
        let size = headLength(width: width)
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

    private static func drawLabel(
        _ label: String,
        _ route: Route,
        _ context: GraphicsContext,
        camera: Camera,
        viewport: CGSize,
        color: Color,
        chip: Color,
        stale: Bool
    ) {
        guard !label.isEmpty else { return }
        let point = camera.screen(route.labelPoint, in: viewport)
        let text = context.resolve(
            Text(label)
                .font(.system(size: 11, weight: .medium))
                .foregroundStyle(color.opacity(stale ? 0.6 : 1))
        )
        let size = text.measure(in: CGSize(width: 320, height: 40))
        let box = CGSize(width: size.width + 12, height: size.height + 6)
        let origin = switch route.labelPlacement {
        case .leading: CGPoint(x: point.x, y: point.y - box.height / 2)
        case .centered: CGPoint(x: point.x - box.width / 2, y: point.y - box.height / 2)
        }
        // Labels sharing a point stack in screen points, so they stay apart
        // at every zoom.
        let lift = (CGFloat(route.labelStack.index) - CGFloat(route.labelStack.count - 1) / 2) * (box.height + 4)
        let rect = CGRect(origin: CGPoint(x: origin.x, y: origin.y + lift), size: box)
        let shape = Capsule().path(in: rect)
        context.fill(shape, with: .color(chip))
        context.stroke(shape, with: .color(color.opacity(0.35)), lineWidth: 1)
        context.draw(text, at: CGPoint(x: rect.midX, y: rect.midY), anchor: .center)
    }
}

/// The frames of the map's names, which the over tier's lines pass under: an
/// app's name at every level of its panel (the marker's name, the glance's
/// name band, the full panel's title bar), a group's header, an instance's
/// label and a gate's label. Each name publishes its bounds (`mapName()`,
/// or for a gate's label `mapNameYieldingToLineEnds()`), and the map
/// resolves them where it draws the over tier (`overMapNames(_:)`). A name
/// that is not drawn publishes nothing.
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
