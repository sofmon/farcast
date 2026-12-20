import CoreGraphics
import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures

/// Over the panels, a line passes under the map's names the way a road
/// passes under a map's label: within 2 points (`ConnectionLayer.knockoutPadding`)
/// of the frame of an app's name, a group's header or an instance's label,
/// no line, casing or end is drawn. A gate's label yields to a line's end:
/// it lies under the hosts' and the devices' cards, where lines end, so
/// within 2 points of it the line and its casing are cut, and its
/// arrowhead or refusal's cross is drawn whole. The lines' own labels are
/// drawn over everything, and never cut.
@Suite("Lines under names")
struct NameKnockoutTests {
    typealias Drawn = (pixels: Pixels, width: Int, height: Int)

    /// The room a name keeps clear around its frame, as the README says.
    static let padding: CGFloat = 2

    // MARK: - Drawn

    @Test("a line, faded or not, and its casing are cut within a name's padded frame and drawn whole outside it, and an end inside one is drawn whole outside it, where the line comes out from under the name")
    func cutAroundNames() throws {
        let palette = Palette.standard
        let observed = EdgeStyle(Connection(id: "o", from: .app("a"), to: .host("h"), kind: .egress, evidence: .observed, label: ""), palette: palette)
        let refused = EdgeStyle(Connection(id: "r", from: .app("a"), to: .host("h"), kind: .egress, evidence: .denied, label: ""), palette: palette)
        let straight = { (y: CGFloat, to: CGFloat) -> Path in
            var path = Path()
            path.move(to: CGPoint(x: 10, y: y))
            path.addLine(to: CGPoint(x: to, y: y))
            return path
        }
        let lines = [
            // Solid, across a name.
            ConnectionLayer.Line(path: straight(20, 190), end: nil, style: observed, width: observed.width, opacity: 1),
            // Stale, across a name: drawn in a layer of its own.
            ConnectionLayer.Line(path: straight(60, 190), end: nil, style: observed, width: observed.width, opacity: 0.45),
            // An arrowhead inside a name.
            ConnectionLayer.Line(
                path: straight(100, 150),
                end: ConnectionLayer.LineEnd(kind: .arrow, tip: CGPoint(x: 150, y: 100), from: CGPoint(x: 140, y: 100)),
                style: observed, width: observed.width, opacity: 1
            ),
            // A refusal's cross inside a name, faded.
            ConnectionLayer.Line(
                path: straight(140, 150),
                end: ConnectionLayer.LineEnd(kind: .wall, tip: CGPoint(x: 150, y: 140), from: CGPoint(x: 140, y: 140)),
                style: refused, width: refused.width, opacity: 0.45
            ),
        ]
        // The two ends, each with its casing, lie wholly inside their names.
        // Two names overlap on the solid line, which is cut across both.
        let names = [
            CGRect(x: 80, y: 14, width: 40, height: 12),
            CGRect(x: 100, y: 17, width: 35, height: 6),
            CGRect(x: 80, y: 54, width: 40, height: 12),
            CGRect(x: 134, y: 90, width: 26, height: 20),
            CGRect(x: 138, y: 128, width: 24, height: 24),
        ]
        // The arrowhead, half its length across with its casing, and the
        // cross lie within their names' height.
        #expect((6 + observed.width * 1.5) / 2 + 1.5 < names[3].height / 2 && Self.crossReach < names[4].height / 2)
        let size = CGSize(width: 200, height: 170)
        let draw = { (knockouts: [CGRect]) in
            Canvas { context, _ in
                ConnectionLayer.drawLines(lines, outside: knockouts, casing: palette.casing, in: context)
            }
        }
        let cut = try WallpaperTests.render(draw(names), size: size)
        let whole = try WallpaperTests.render(draw([]), size: size)
        // The two ends are drawn before their names, which they run into
        // straight from the left, each wholly within its name's height: the
        // arrowhead where the round cap of its line's casing clears the
        // name's padding, the cross where its arms, with their casing, do.
        let padding = Self.padding
        let placed = [
            lines[0], lines[1],
            Self.straight(CGPoint(x: 10, y: 100), CGPoint(x: names[3].minX - padding - Self.cap(observed.width), y: 100), .arrow, style: observed, width: observed.width),
            Self.straight(CGPoint(x: 10, y: 140), CGPoint(x: names[4].minX - padding - Self.crossReach, y: 140), .wall, style: refused, width: refused.width, opacity: 0.45),
        ]
        Self.expectCut(cut, whole, knockouts: names, outside: try Self.reference(placed, size: size))

        // Each line that crosses a name runs on 3 points past its padded
        // frames on both sides: the solid line, and the faded one faded,
        // not gone.
        for (gap, y, sides) in [(names[0].union(names[1]), 20.0, [-1.0, 1.0]), (names[2], 60.0, [-1.0, 1.0])] {
            for side in sides {
                let x = side < 0 ? gap.minX - padding - 3 : gap.maxX + padding + 3
                let rgb = cut.pixels.rgb(Int(x * 2), Int(y * 2))
                #expect(min(rgb.0, rgb.1, rgb.2) < 0.9, "no line beside \(gap) at x \(x): \(rgb)")
            }
        }
    }

    @Test("an arrowhead or a cross whose line runs under a name itself at its end is drawn whole where the line comes out from under it, pointing along the line, faded or not, the line cut there, as the same line ended there with no names; one that only grazes a name beside its line, or whose line runs under the name only behind a tip past it, is drawn at its tip, and the name cuts what lies under it")
    func endsUnderNames() throws {
        let palette = Palette.standard
        let observed = EdgeStyle(Connection(id: "o", from: .app("a"), to: .host("h"), kind: .egress, evidence: .observed, label: ""), palette: palette)
        let refused = EdgeStyle(Connection(id: "r", from: .app("a"), to: .host("h"), kind: .egress, evidence: .denied, label: ""), palette: palette)
        let lifted = observed.width * 1.4
        let padding = Self.padding
        // Each case: the line as drawn, its name, and where the test expects
        // its end: moved to a tip the test works out from the name's frame,
        // its padding and the drawn sizes, or left at its tip, and why. The
        // lines moved run straight at a side of their name, along an axis,
        // and their end lies across the name's other axis wholly within the
        // name's span: so the end clears the name where its leading edge
        // does, the round cap of the line's casing for an arrowhead, which
        // reaches further past the tip than the head's own casing (1.5
        // points), or for a cross its arms with their casing. The lines left
        // at their tips reach into their name only with their end beside the
        // line, or run under it only behind a tip past it.
        let n1 = CGRect(x: 20, y: 41, width: 40, height: 14)
        let n3 = CGRect(x: 90, y: 40, width: 40, height: 14)
        let n4 = CGRect(x: 160, y: 30, width: 40, height: 14)
        let nf = CGRect(x: 230, y: 41, width: 40, height: 14)
        let nx = CGRect(x: 300, y: 41, width: 40, height: 14)
        let nh = CGRect(x: 405, y: 85, width: 40, height: 20)
        let ng = CGRect(x: 470, y: 41, width: 40, height: 14)
        // A line at 45 degrees, down and to the right, through the bottom
        // right corner of its name's padded frame, its tip the head's length
        // (6 points and one and a half widths) and half a point past that
        // corner: so the corner lies half a point behind the middle of the
        // head's base, and the line's middle half a point more than the
        // head's length behind its tip.
        let nd = CGRect(x: 380, y: 30, width: 40, height: 14)
        let slantCorner = CGPoint(x: nd.maxX + padding, y: nd.maxY + padding)
        let past = (6 + lifted * 1.5 + 0.5) / 2.squareRoot()
        // A refusal's line running right below a name's corner: of its
        // cross, only the end of the arm that rises to the right reaches the
        // name, a point below the padded frame and a point short of its
        // side.
        let nc = CGRect(x: 490, y: 136, width: 25, height: 14)
        // A refusal's line running right, its name ahead of the tip and
        // above the line, further from both than a cross's arm reaches: the
        // name's padded corner half a point across and half a point up past
        // the end of the arm that reaches up ahead, with the cross at the
        // line's tip, (100, 160). Only that arm, with its casing, meets the
        // corner.
        let na = CGRect(x: 109.5, y: 136.5, width: 40, height: 14)
        let armCasing: CGFloat = (2.5 + 3) / 2
        // A refusal's line running right to a tip at (300, 160), its cross
        // clear of a name it runs under behind it, a strip 3 points high
        // whose own frame ends 11 points back, within the cross's own length
        // (`need`): so its end may be moved. Ahead of the tip, a name's
        // padded corner lies a point and a half across and up past the end
        // of the arm that reaches up ahead: drawn back along the line where
        // that arm's end lies 2.75 points from the corner, 0.8 points back,
        // where the arms' casing still clears the strip's margin.
        let behind = CGRect(x: 277, y: 158.5, width: 12, height: 3)
        let ahead = CGRect(x: 310.5, y: 132, width: 28, height: 17.5)
        let shy = (armCasing * armCasing - 1.5 * 1.5).squareRoot() - 1.5
        let cases: [(what: String, line: ConnectionLayer.Line, names: [CGRect], tip: CGPoint?, why: Why?)] = [
            // Up into a name, as the router draws a lifted line that arrives
            // at a marker's bottom centre, where its name hangs: the tip a
            // point inside the name's padded frame, the head wholly in it.
            // Drawn below the name, pointing up.
            ("up into a name", Self.straight(CGPoint(x: 40, y: 110), CGPoint(x: 40, y: 40), .arrow, style: observed, width: lifted),
             [n1], CGPoint(x: 40, y: n1.maxY + padding + Self.cap(lifted)), nil),
            // Down onto a title bar: the tip a point onto the bar, and the
            // rest of the head above it. Drawn above the bar's padding.
            ("down onto a bar", Self.straight(CGPoint(x: 110, y: 4), CGPoint(x: 110, y: 41), .arrow, style: observed, width: lifted),
             [n3], CGPoint(x: 110, y: n3.minY - padding - Self.cap(lifted)), nil),
            // Down through a name to a marker just below it, as between two
            // markers stacked close: the tip a point past the name's padded
            // frame, the rest of the head under the name. Its line runs under
            // the name only behind its tip, which lies under none: the place
            // the head would clear the name lies past the name, above it.
            // Drawn at its tip, the name cutting the head.
            ("down through a name", Self.straight(CGPoint(x: 180, y: 4), CGPoint(x: 180, y: 47), .arrow, style: observed, width: lifted),
             [n4], nil, .farSide),
            // The first again, faded: drawn in a layer of its own.
            ("up into a name, faded", Self.straight(CGPoint(x: 250, y: 110), CGPoint(x: 250, y: 40), .arrow, style: observed, width: lifted, opacity: 0.45),
             [nf], CGPoint(x: 250, y: nf.maxY + padding + Self.cap(lifted)), nil),
            // A refusal's cross, up into a name: below it, by its arms'
            // reach.
            ("a cross up into a name", Self.straight(CGPoint(x: 320, y: 120), CGPoint(x: 320, y: 40), .wall, style: refused, width: refused.width),
             [nx], CGPoint(x: 320, y: nx.maxY + padding + Self.crossReach), nil),
            // Across into a name from its side, the tip inside it: before
            // its leading edge, pointing across.
            ("across into a name", Self.straight(CGPoint(x: 350, y: 95), CGPoint(x: 420, y: 95), .arrow, style: observed, width: observed.width),
             [nh], CGPoint(x: nh.minX - padding - Self.cap(observed.width), y: 95), nil),
            // Up towards a name, the tip 2.6 points below its padded frame:
            // only the round cap of the line's casing, 2.9 points, reaches
            // into it, by 0.3 points. Drawn at its tip, the name cutting the
            // cap.
            ("up, the cap just into a name", Self.straight(CGPoint(x: 490, y: 110), CGPoint(x: 490, y: ng.maxY + padding + 2.6), .arrow, style: observed, width: lifted),
             [ng], nil, .grazes),
            // Slantwise out of a name's corner, its head just past it: only
            // the casing along the head's base reaches into the name. Drawn
            // at its tip, the name cutting that casing.
            ("slantwise out of a name's corner", Self.straight(CGPoint(x: slantCorner.x - 42, y: slantCorner.y - 42), CGPoint(x: slantCorner.x + past, y: slantCorner.y + past), .arrow, style: observed, width: lifted),
             [nd], nil, .grazes),
            // A refusal's cross below a name's corner: drawn at its tip, the
            // name cutting the end of its rising arm.
            ("a cross below a name's corner", Self.straight(CGPoint(x: 455, y: 160), CGPoint(x: 480, y: 160), .wall, style: refused, width: refused.width),
             [nc], nil, .grazes),
            // A refusal's cross whose arm reaches up ahead into a name's
            // padded corner: drawn at its tip, the name cutting that arm.
            ("a cross's arm into a name's corner", Self.straight(CGPoint(x: 20, y: 160), CGPoint(x: 100, y: 160), .wall, style: refused, width: refused.width),
             [na], nil, .grazes),
            // A refusal's cross clear of the name its line runs under just
            // behind it, its arm into a name ahead: drawn back along the line
            // where that arm clears the name ahead.
            ("a cross's arm into a name ahead, its line under a name behind", Self.straight(CGPoint(x: 190, y: 160), CGPoint(x: 300, y: 160), .wall, style: refused, width: refused.width),
             [ahead, behind], CGPoint(x: 300 - shy, y: 160), nil),
        ]
        // At its tip, the slantwise line's end reaches into its name only by
        // the casing along the head's base: the corner lies within that
        // casing's 1.5 points of the base, and the head's sides with their
        // casing, and the tip with the round cap of the line's casing, are
        // clear of the padded frame.
        let slant = try #require(cases.first { $0.what == "slantwise out of a name's corner" }?.line.end)
        let corners = Self.head(slant, width: lifted)
        let ndPadded = nd.insetBy(dx: -padding, dy: -padding)
        let away = { (p: CGPoint) in hypot(max(ndPadded.minX - p.x, 0, p.x - ndPadded.maxX), max(ndPadded.minY - p.y, 0, p.y - ndPadded.maxY)) }
        let sides = [(corners[0], corners[1]), (corners[0], corners[2])].flatMap { a, b in
            stride(from: 0.0, through: 1.0, by: 0.01).map { CGPoint(x: a.x + (b.x - a.x) * $0, y: a.y + (b.y - a.y) * $0) }
        }
        #expect(Self.distance(slantCorner, corners[1], corners[2]) < 1.5, "the slantwise head's base is clear of its name")
        #expect(away(slant.tip) > Self.cap(lifted) && sides.allSatisfy { away($0) > 1.5 }, "more than the slantwise head's base reaches into its name")
        // The name the cross's arm reaches up into lies further from its
        // line than a cross's arm reaches, across and down.
        let arm = try #require(cases.first { $0.what == "a cross's arm into a name's corner" })
        #expect(!arm.names[0].insetBy(dx: -padding, dy: -padding).intersects(arm.line.path.boundingRect.insetBy(dx: -7, dy: -7)))
        // The cross clear of the name behind it, with its margin, at its tip
        // and where it is drawn; and the line under the name itself 11
        // points back, more than a point within the cross's own length.
        let strip = [behind.insetBy(dx: -padding, dy: -padding)]
        #expect(!Self.reaches(.wall, tip: CGPoint(x: 300, y: 160), along: CGVector(dx: 1, dy: 0), width: refused.width, frames: strip))
        #expect(!Self.reaches(.wall, tip: CGPoint(x: 300 - shy, y: 160), along: CGVector(dx: 1, dy: 0), width: refused.width, frames: strip))
        #expect(300 - behind.maxX < Self.need(.wall, width: refused.width) - 1)

        let size = CGSize(width: 520, height: 175)
        let names = cases.flatMap(\.names)
        let frames = names.map { $0.insetBy(dx: -padding, dy: -padding) }
        let lines = cases.map(\.line)
        let drawn = try WallpaperTests.render(
            Canvas { context, _ in ConnectionLayer.drawLines(lines, outside: names, casing: palette.casing, in: context) },
            size: size
        )
        let whole = try Self.reference(lines, size: size)
        // Each line as the test expects it: a moved one cut at its new tip,
        // its end there, the line running on behind it as it did; one left
        // at its tip as it is.
        let expected = cases.map { c in
            guard let tip = c.tip, let end = c.line.end else { return c.line }
            return Self.straight(end.from, tip, end.kind, style: c.line.style, width: c.line.width, opacity: c.line.opacity)
        }
        let unclipped = try Self.reference(expected, size: size)
        let reference = try Self.referenceCut(expected, frames: frames, size: size)

        let white = Self.blank
        for (c, placed) in zip(cases, expected) {
            let end = try #require(c.line.end)
            let piece = [[end.from, end.tip]]
            let placement = Self.placement(piece, kind: end.kind, width: c.line.width, names: names)
            // Each end did reach under its name, and nothing is drawn there.
            let padded = c.names[0].insetBy(dx: -padding, dy: -padding)
            let (xs, ys) = Self.pixels(inside: padded, drawn)
            var under = 0, drawnInside = 0, expectedInside = 0
            for y in ys {
                for x in xs {
                    if !white(whole.pixels.rgb(x, y)) { under += 1 }
                    if !white(drawn.pixels.rgb(x, y)) { drawnInside += 1 }
                    if !white(unclipped.pixels.rgb(x, y)) { expectedInside += 1 }
                }
            }
            #expect(under > 0, "\(c.what): nothing of it under its name to begin with")
            #expect(drawnInside == 0, "\(c.what): drawn inside its name, padded, at \(drawnInside) pixels")

            guard let tip = c.tip else {
                // Left at its tip: the test's own search says why.
                #expect(placement == .atTip(c.why ?? .grazes), "\(c.what): the search found \(placement)")
                if c.why == .grazes {
                    // Its line's middle lies outside every name, padded, at
                    // its tip and for its end's length behind it.
                    let length = hypot(end.tip.x - end.from.x, end.tip.y - end.from.y)
                    let least = Self.need(end.kind, width: c.line.width)
                    let inside = stride(from: 0.0, through: least, by: 0.01).filter { s in
                        let p = CGPoint(x: end.tip.x - (end.tip.x - end.from.x) * s / length, y: end.tip.y - (end.tip.y - end.from.y) * s / length)
                        return frames.contains { $0.contains(p) }
                    }
                    #expect(inside.isEmpty, "\(c.what): its line runs under a name \(inside.first ?? 0) behind its tip")
                }
                continue
            }
            // Moved: the test's own end reaches into no name there, it has
            // its length of line behind it, and the test's own search finds
            // the same place, where renders of the end alone say it is
            // drawn in no name, and in one a point nearer its tip.
            #expect(expectedInside == 0, "\(c.what): the test's own end reaches into its name at \(expectedInside) pixels")
            #expect(hypot(tip.x - end.from.x, tip.y - end.from.y) >= Self.need(end.kind, width: c.line.width), "\(c.what): too little line behind")
            if case .moved(0, let t) = placement {
                let found = Self.cut(piece[0], at: t).before[1]
                #expect(hypot(found.x - tip.x, found.y - tip.y) < 0.001, "\(c.what): the search found \(found), worked out \(tip)")
            } else {
                Issue.record("\(c.what): the search found \(placement)")
            }
            let renders = try Self.confirmed(piece, placement, kind: end.kind, style: c.line.style, width: c.line.width, frames: frames, nearer: hypot(tip.x - end.tip.x, tip.y - end.tip.y) >= 1)
            #expect(renders.isEmpty, "\(c.what): \(renders)")

            // The end, unfaded, in its line's colour inside its casing.
            guard c.line.opacity == 1, let moved = placed.end else { continue }
            let colour = try Self.paint(c.line.style.color)
            let path = stride(from: 0.0, through: 1.0, by: 0.01).map { t in CGPoint(x: end.from.x + (tip.x - end.from.x) * t, y: end.from.y + (tip.y - end.from.y) * t) }
            let found = try Self.endDrawn(moved, width: c.line.width, colour: colour, path: path, on: drawn) { _ in false }
            #expect(found.own > 20 && found.ring > 20, "\(c.what): \(found.own) and \(found.ring) pixels of its end checked")
            #expect(found.off.isEmpty, "\(c.what): \(found.off)")
        }
        // Everywhere, the lines are drawn as the test expects them: those
        // left at their tips cut by the names as the test cuts them.
        var differ: [String] = []
        for y in 0..<drawn.height {
            for x in 0..<drawn.width where Self.differs(drawn.pixels.rgb(x, y), reference.pixels.rgb(x, y)) {
                differ.append("(\(x), \(y)): \(drawn.pixels.rgb(x, y)), \(reference.pixels.rgb(x, y))")
            }
        }
        #expect(differ.isEmpty, "the lines differ from the test's own at \(differ.count) pixels: \(differ.prefix(6))")
    }

    @Test("an end is moved only where its line's middle runs under a name itself, at its tip or within the end's own length behind it: an arrowhead whose line runs half a point beside a name's margin, an arrowhead and a cross whose lines run half a point outside a name, in its margin, and a cross whose line runs under a name only from 0.03 points beyond that length, its margin within it, are drawn at their tips, cut by the names; an arrowhead and a cross whose lines run half a point inside a name, an arrowhead whose tip alone lies a twentieth of a point inside a name's edge, and a cross whose line runs under a name from 0.3 points within that length, on the end's own piece or the one before, are moved; and an arrowhead whose line runs under a name to 2.05 points short of its tip, and through the name's margin to a twentieth of a point short, the place where it would clear the name lying past it, is drawn at its tip, cut by the name, as are two under names 2 points wide whose margins end a twentieth of a point and a point short of their tips, their heads beside the names drawn as with no names")
    func endsMovedOnlyWhereTheirLineRunsUnder() throws {
        let palette = Palette.standard
        let observed = EdgeStyle(Connection(id: "o", from: .app("a"), to: .host("h"), kind: .egress, evidence: .observed, label: ""), palette: palette)
        let refused = EdgeStyle(Connection(id: "r", from: .app("a"), to: .host("h"), kind: .egress, evidence: .denied, label: ""), palette: palette)
        let lifted = observed.width * 1.4
        let padding = Self.padding
        let need = Self.need(.wall, width: refused.width)
        let cap = Self.cap(lifted)
        // A refusal's line runs right to a tip at (x, 160). Ahead of the tip
        // a name's padded corner lies a point and a half across and up past
        // the end of the cross's arm that reaches up ahead, as in
        // `endsUnderNames`: where the line runs under a name itself at its
        // end, the cross is drawn back along the line where that arm, with
        // its casing, clears the corner, `shy` back.
        let armCasing: CGFloat = (2.5 + 3) / 2
        let shy = (armCasing * armCasing - 1.5 * 1.5).squareRoot() - 1.5
        let ahead = { (x: CGFloat) in CGRect(x: x + 10.5, y: 132, width: 28, height: 17.5) }
        // Behind the tip, a name 3 points high and 12 wide, the line along
        // its middle, its own frame's right edge `back` behind the tip.
        let behind = { (x: CGFloat, back: CGFloat) in CGRect(x: x - back - 12, y: 158.5, width: 12, height: 3) }
        let cross = { (pieces: [[CGPoint]]) -> ConnectionLayer.Line in
            let last = pieces[pieces.count - 1]
            return ConnectionLayer.Line(path: Self.path(pieces), end: ConnectionLayer.LineEnd(kind: .wall, tip: last[1], from: last[0]), style: refused, width: refused.width, opacity: 1)
        }
        let arrow = { (from: CGPoint, to: CGPoint) in Self.straight(from, to, .arrow, style: observed, width: lifted) }
        // A lifted line rises along x = 40 to a tip at y 40, beside a name
        // whose padded frame's left edge lies half a point right of it: its
        // head, with its casing, and the round cap of its line's casing,
        // reach into the name's margin, and its line's middle runs under
        // neither the name nor its margin.
        let beside = CGRect(x: 40.5 + padding, y: 30, width: 30, height: 14)
        // A lifted line falls along x = 120 through a name, to a tip a
        // twentieth of a point below its padded frame, less than one of the
        // code's steps: the line runs under the name 2.05 points behind the
        // tip, and the place where its head would clear the name lies past
        // it, above it.
        let through = CGRect(x: 105, y: 30, width: 30, height: 14)
        let pastTip = through.maxY + padding + 0.05
        // The same along x = 420 and x = 470, under names 2 points wide, to
        // tips a twentieth of a point and a point below their padded frames.
        // Drawn at their tips, the heads reach out of either side of the
        // names' padded frames.
        let thin = CGRect(x: 419, y: 30, width: 2, height: 14), thinner = CGRect(x: 469, y: 30, width: 2, height: 14)
        // A lifted line rises along x = 200 to a tip a twentieth of a point
        // inside a name's lower edge: of its line's middle only the tip and
        // the twentieth of a point behind it lie under the name, less than
        // one of the code's steps.
        let edge = CGRect(x: 185, y: 30, width: 30, height: 14)
        // Lifted lines rising along a name's left edge, to a tip at y 40:
        // half a point outside the name, in its margin; and half a point
        // inside it.
        let outside = CGRect(x: 260, y: 30, width: 30, height: 14), inside = CGRect(x: 340, y: 30, width: 30, height: 14)
        // Refusals' lines running right along a name's upper edge, to a tip
        // at x 80 and 220: half a point above the name, in its margin; and
        // half a point inside it.
        let above = CGRect(x: 60, y: 230.5, width: 40, height: 14), within = CGRect(x: 200, y: 229.5, width: 40, height: 14)
        let cases: [(what: String, line: ConnectionLayer.Line, pieces: [[CGPoint]], names: [CGRect], tip: CGPoint?, why: Why?)] = [
            ("an arrowhead whose line runs half a point beside a name's margin", arrow(CGPoint(x: 40, y: 120), CGPoint(x: 40, y: 40)),
             [[CGPoint(x: 40, y: 120), CGPoint(x: 40, y: 40)]], [beside], nil, .grazes),
            ("an arrowhead whose line runs under a name, and through its margin to just short of its tip", arrow(CGPoint(x: 120, y: 4), CGPoint(x: 120, y: pastTip)),
             [[CGPoint(x: 120, y: 4), CGPoint(x: 120, y: pastTip)]], [through], nil, .farSide),
            ("an arrowhead whose tip alone lies a twentieth of a point inside a name's edge", arrow(CGPoint(x: 200, y: 120), CGPoint(x: 200, y: edge.maxY - 0.05)),
             [[CGPoint(x: 200, y: 120), CGPoint(x: 200, y: edge.maxY - 0.05)]], [edge], CGPoint(x: 200, y: edge.maxY + padding + cap), nil),
            ("an arrowhead whose line runs half a point outside a name, in its margin", arrow(CGPoint(x: 259.5, y: 120), CGPoint(x: 259.5, y: 40)),
             [[CGPoint(x: 259.5, y: 120), CGPoint(x: 259.5, y: 40)]], [outside], nil, .margin),
            ("an arrowhead whose line runs half a point inside a name", arrow(CGPoint(x: 340.5, y: 120), CGPoint(x: 340.5, y: 40)),
             [[CGPoint(x: 340.5, y: 120), CGPoint(x: 340.5, y: 40)]], [inside], CGPoint(x: 340.5, y: inside.maxY + padding + cap), nil),
            ("a cross whose line runs under a name from 0.3 points within its length behind its tip", cross([[CGPoint(x: 30, y: 160), CGPoint(x: 100, y: 160)]]),
             [[CGPoint(x: 30, y: 160), CGPoint(x: 100, y: 160)]], [ahead(100), behind(100, need - 0.3)], CGPoint(x: 100 - shy, y: 160), nil),
            ("a cross whose line runs under a name from 0.03 points beyond its length behind its tip, the name's margin within it", cross([[CGPoint(x: 150, y: 160), CGPoint(x: 220, y: 160)]]),
             [[CGPoint(x: 150, y: 160), CGPoint(x: 220, y: 160)]], [ahead(220), behind(220, need + 0.03)], nil, .margin),
            ("the same 0.3 points within, on the piece before the end's own, 3 points long", cross([[CGPoint(x: 270, y: 160), CGPoint(x: 337, y: 160)], [CGPoint(x: 337, y: 160), CGPoint(x: 340, y: 160)]]),
             [[CGPoint(x: 270, y: 160), CGPoint(x: 337, y: 160)], [CGPoint(x: 337, y: 160), CGPoint(x: 340, y: 160)]], [ahead(340), behind(340, need - 0.3)], CGPoint(x: 340 - shy, y: 160), nil),
            ("a cross whose line runs half a point outside a name, in its margin", cross([[CGPoint(x: 4, y: 230), CGPoint(x: 80, y: 230)]]),
             [[CGPoint(x: 4, y: 230), CGPoint(x: 80, y: 230)]], [above], nil, .margin),
            ("a cross whose line runs half a point inside a name", cross([[CGPoint(x: 120, y: 230), CGPoint(x: 220, y: 230)]]),
             [[CGPoint(x: 120, y: 230), CGPoint(x: 220, y: 230)]], [within], CGPoint(x: within.minX - padding - Self.crossReach, y: 230), nil),
            ("an arrowhead whose line runs under a name 2 points wide, and through its margin to just short of its tip", arrow(CGPoint(x: 420, y: 4), CGPoint(x: 420, y: pastTip)),
             [[CGPoint(x: 420, y: 4), CGPoint(x: 420, y: pastTip)]], [thin], nil, .farSide),
            ("an arrowhead whose line runs under a name 2 points wide, and through its margin to a point short of its tip", arrow(CGPoint(x: 470, y: 4), CGPoint(x: 470, y: thinner.maxY + padding + 1)),
             [[CGPoint(x: 470, y: 4), CGPoint(x: 470, y: thinner.maxY + padding + 1)]], [thinner], nil, .farSide),
        ]
        // The ends left at their tips that show beside their names.
        let showsBeside = Set(cases.filter { $0.names == [thin] || $0.names == [thinner] }.map(\.what))
        #expect(showsBeside.count == 2)
        // The cross's arms, with their casing, clear each name behind, with
        // its margin, at its tip and `shy` back. A name 0.3 points within the
        // cross's own length of line lies more than one of the code's steps
        // within it, and one 0.03 points beyond lies less than a step
        // beyond it. The arrowhead whose tip alone lies in its name: its line
        // a step back lies clear of the name.
        for back in [need - 0.3, need + 0.03] {
            let strip = [behind(0, back).insetBy(dx: -padding, dy: -padding)]
            for x in [0, -shy] {
                #expect(!Self.reaches(.wall, tip: CGPoint(x: x, y: 160), along: CGVector(dx: 1, dy: 0), width: refused.width, frames: strip), "\(back) back, at \(x)")
            }
        }
        #expect(need - 0.3 < need - ConnectionLayer.placementStep && 0.03 < ConnectionLayer.placementStep && 0.05 < ConnectionLayer.placementStep)

        let size = CGSize(width: 520, height: 260)
        let names = cases.flatMap(\.names)
        let frames = names.map { $0.insetBy(dx: -padding, dy: -padding) }
        let lines = cases.map(\.line)
        let drawn = try WallpaperTests.render(
            Canvas { context, _ in ConnectionLayer.drawLines(lines, outside: names, casing: palette.casing, in: context) },
            size: size
        )
        let whole = try Self.reference(lines, size: size)
        var expected: [ConnectionLayer.Line] = []
        for c in cases {
            let end = try #require(c.line.end)
            let placement = Self.placement(c.pieces, kind: end.kind, width: c.line.width, names: names)
            expected.append(placement.atItsTip ? c.line : Self.expectedLine(c.pieces, placement, kind: end.kind, style: c.line.style, width: c.line.width))
            guard let tip = c.tip else {
                #expect(placement == .atTip(c.why ?? .grazes), "\(c.what): the search found \(placement)")
                if c.why == .grazes || c.why == .margin {
                    // Its line's middle lies in no name, at its tip and for
                    // its end's length behind it; grazing, in no margin
                    // either; in a margin, in one somewhere there.
                    let least = Self.need(end.kind, width: c.line.width)
                    let length = hypot(end.tip.x - end.from.x, end.tip.y - end.from.y)
                    let middle = stride(from: 0.0, through: least, by: 0.01).map { s in
                        CGPoint(x: end.tip.x - (end.tip.x - end.from.x) * s / length, y: end.tip.y - (end.tip.y - end.from.y) * s / length)
                    }
                    #expect(!middle.contains { p in names.contains { $0.contains(p) } }, "\(c.what): its line runs under a name within its end's length")
                    let margin = middle.contains { p in frames.contains { $0.contains(p) } }
                    #expect(margin == (c.why == .margin), "\(c.what): its line runs \(margin ? "" : "not ")through a margin within its end's length")
                }
                if c.why == .grazes || c.why == .margin || showsBeside.contains(c.what) {
                    // Outside the names, and the caps of its line's casing
                    // they leave out, its end as with no names.
                    let seen = Self.showing(c.line, frames: frames, drawn: drawn, whole: whole)
                    #expect(seen.shown > 20 && seen.unlike == 0, "\(c.what): \(seen.unlike) of \(seen.shown) pixels of its end outside the names unlike the line with no names")
                }
                continue
            }
            guard case .moved(let k, let t) = placement else {
                Issue.record("\(c.what): the search found \(placement)")
                continue
            }
            let found = Self.cut(c.pieces[k], at: t).before[1]
            #expect(k == c.pieces.count - 1 && hypot(found.x - tip.x, found.y - tip.y) < 0.001, "\(c.what): the search found \(found) on piece \(k), worked out \(tip)")
            let renders = try Self.confirmed(c.pieces, placement, kind: end.kind, style: c.line.style, width: c.line.width, frames: frames)
            #expect(renders.isEmpty, "\(c.what): \(renders)")
            let moved = try #require(expected.last?.end)
            let ended = try Self.endDrawn(moved, width: c.line.width, colour: try Self.paint(c.line.style.color), path: Self.sampled(try #require(expected.last).path), on: drawn) { _ in false }
            #expect(ended.own > 20 && ended.ring > 20, "\(c.what): \(ended.own) and \(ended.ring) pixels of its end checked")
            #expect(ended.off.isEmpty, "\(c.what): \(ended.off)")
        }
        // Inside each name, padded, nothing is drawn; and everywhere the
        // lines are drawn as the test expects them, those at their tips cut
        // by the names as the test cuts them (`drawCut`).
        for frame in frames {
            let (xs, ys) = Self.pixels(inside: frame, drawn)
            #expect(ys.allSatisfy { y in xs.allSatisfy { x in Self.blank(drawn.pixels.rgb(x, y)) } }, "drawn inside \(frame)")
        }
        let reference = try Self.referenceCut(expected, frames: frames, size: size)
        var differ: [String] = []
        for y in 0..<drawn.height {
            for x in 0..<drawn.width where Self.differs(drawn.pixels.rgb(x, y), reference.pixels.rgb(x, y)) {
                differ.append("(\(x), \(y)): \(drawn.pixels.rgb(x, y)), \(reference.pixels.rgb(x, y))")
            }
        }
        #expect(differ.isEmpty, "the lines differ from the test's own at \(differ.count) pixels: \(differ.prefix(6))")
    }

    @Test("an end's own length behind its tip is measured along its line, and every tenth of a point of it is looked at: an arrowhead whose line runs under a name from 0.03 points beyond that length, through the name's margin after, and one whose line dips into a name within that length of its tip as the crow flies but 26 points behind it along a zigzag, are drawn at their tips, cut by the names; arrowheads whose lines run under a name from 0.3 points within that length and from 6.41 points, and one whose line cuts across a name's corner for 0.13 points, are moved; and a cross that clears a name ahead a twentieth of a point back, nearer its tip than a step, is moved there")
    func endsByTheirOwnLengthAlongTheLine() throws {
        let palette = Palette.standard
        let observed = EdgeStyle(Connection(id: "o", from: .app("a"), to: .host("h"), kind: .egress, evidence: .observed, label: ""), palette: palette)
        let refused = EdgeStyle(Connection(id: "r", from: .app("a"), to: .host("h"), kind: .egress, evidence: .denied, label: ""), palette: palette)
        let lifted = observed.width * 1.4
        let padding = Self.padding
        let cap = Self.cap(lifted)
        let need = Self.need(.arrow, width: lifted)
        // Each case: its pieces, its names, the end's kind, whether the test
        // expects it moved, and to where, where the test works that out, or
        // why it is left at its tip, and whether something of it then shows
        // outside its names; and how far behind the tip along the line, and
        // as the crow flies, its line's middle first lies in a name itself.
        typealias Case = (what: String, pieces: [[CGPoint]], names: [CGRect], kind: Route.End, moved: Bool, tip: CGPoint?, why: Why?, shows: Bool, along: CGFloat, chord: CGFloat?)
        var cases: [Case] = []
        // Lifted lines run right along y 31, a point inside the top of a
        // name 40 points wide, and step up 2 points to y 29, a point into
        // the margin above it, for the last `stretch` to a tip over the
        // name: their middles run under the name itself from `stretch` and
        // √2 points of line behind the tip, half-way up the step. From 0.03
        // points beyond the head's length: drawn at its tip, cut. From 0.3
        // points within it, and from 6.41 points: moved back along the line
        // to where the round cap of its line's casing clears the name's
        // padded frame, to its left.
        let steps: [(String, CGFloat)] = [("0.03 points beyond its head's length", need + 0.03), ("0.3 points within its head's length", need - 0.3), ("6.41 points", 5 + 2.squareRoot())]
        for (i, (label, back)) in steps.enumerated() {
            let left = 40 + CGFloat(i) * 100
            let name = CGRect(x: left, y: 30, width: 40, height: 20)
            let tip = CGPoint(x: left + 32, y: 29)
            let stretch = back - 2.squareRoot()
            let pieces = [
                [CGPoint(x: left - 30, y: 31), CGPoint(x: tip.x - stretch - 2, y: 31)],
                [CGPoint(x: tip.x - stretch - 2, y: 31), CGPoint(x: tip.x - stretch, y: 29)],
                [CGPoint(x: tip.x - stretch, y: 29), tip],
            ]
            let moved = back < need
            cases.append(("an arrowhead whose line runs under a name from \(label) behind its tip", pieces, [name], .arrow, moved, moved ? CGPoint(x: name.minX - padding - cap, y: 31) : nil, moved ? nil : .margin, !moved, back, nil))
        }
        // Two names 100 points wide, 4 points apart, the gap between them
        // all margin. A lifted line runs right along the gap, dips half a
        // point into the lower name, and zigzags up and down the gap to its
        // tip: the dip lies 9.6 points from the tip as the crow flies,
        // within the head's length, and 26.2 behind it along the line.
        // Drawn at its tip, cut, its head wholly under the names.
        let upper = CGRect(x: 100, y: 100, width: 100, height: 20), lower = CGRect(x: 100, y: 124, width: 100, height: 20)
        var zigzag = [CGPoint(x: 20, y: 122), CGPoint(x: 148, y: 122), CGPoint(x: 150, y: 124.5)]
        for i in 0..<7 { zigzag.append(CGPoint(x: 151 + CGFloat(i), y: i % 2 == 0 ? 120.5 : 123.5)) }
        zigzag += [CGPoint(x: 157.5, y: 122), CGPoint(x: 159.5, y: 122)]
        cases.append(("an arrowhead whose line dips into a name within its head's length of its tip as the crow flies, but not along the line", zip(zigzag, zigzag.dropFirst()).map { [$0, $1] }, [upper, lower], .arrow, false, nil, .margin, false, 26.16, 9.59))
        // A lifted line runs down to the right at 45 degrees, 99 points, to
        // a tip in the margin round a name's top right corner: its middle
        // cuts across the corner, inside the name from 0.25 to 0.38 points
        // behind the tip, more than one of the code's steps and less than
        // two. Moved back along the line, to where the test finds the head
        // clear of the name.
        let corner = CGPoint(x: 300, y: 140)
        let u = 1 / 2.squareRoot()
        let clipped = CGRect(x: corner.x - 0.25 * u - 30, y: corner.y - 0.38 * u, width: 30, height: 20)
        cases.append(("an arrowhead whose line cuts across a name's corner for 0.13 points", [[CGPoint(x: corner.x - 99 * u, y: corner.y - 99 * u), corner]], [clipped], .arrow, true, nil, nil, false, 0.25, nil))
        // A refusal's line runs right to a tip at (450, 170), along a name 3
        // points high whose own frame ends 0.3 points within the cross's
        // own length behind the tip. Ahead of the tip, a name's padded
        // corner lies 1.9194 points across and up past the end of the arm
        // that reaches up ahead, inside the 2.75 points of that arm's
        // casing: the cross clears it `close` back, 0.05 points, nearer its
        // tip than the code's first step back. Moved there.
        let a: CGFloat = 1.9194
        let armCasing: CGFloat = (2.5 + 3) / 2
        let close = (armCasing * armCasing - a * a).squareRoot() - a
        let wall = Self.need(.wall, width: refused.width)
        let ahead = CGRect(x: 450 + 7 + a + padding, y: 170 - 7 - a - padding - 17.5, width: 28, height: 17.5)
        let strip = CGRect(x: 450 - (wall - 0.3) - 12, y: 168.5, width: 12, height: 3)
        cases.append(("a cross that clears a name ahead a twentieth of a point back", [[CGPoint(x: 380, y: 170), CGPoint(x: 450, y: 170)]], [ahead, strip], .wall, true, CGPoint(x: 450 - close, y: 170), nil, false, wall - 0.3, nil))
        #expect(abs(close - 0.05) < 0.001 && close < ConnectionLayer.placementStep, "the cross clears the name ahead \(close) back")
        // At its tip it reaches into that name, and it clears the strip
        // behind, with its margin, there and where it is moved.
        let aheadPadded = ahead.insetBy(dx: -padding, dy: -padding), stripPadded = strip.insetBy(dx: -padding, dy: -padding)
        #expect(Self.reaches(.wall, tip: CGPoint(x: 450, y: 170), along: CGVector(dx: 1, dy: 0), width: refused.width, frames: [aheadPadded]))
        for x in [450, 450 - close] {
            #expect(!Self.reaches(.wall, tip: CGPoint(x: x, y: 170), along: CGVector(dx: 1, dy: 0), width: refused.width, frames: [stripPadded]), "the cross at \(x) reaches into the strip")
        }

        // Walking back from the tip along the line, a thousandth of a point
        // at a time: how far along the line, and how far from the tip as
        // the crow flies, its middle first lies in a name itself, and how
        // much of its line within its end's own length lies in one.
        let firstIn = { (c: Case) -> (along: CGFloat, chord: CGFloat, within: CGFloat) in
            let least = Self.need(c.kind, width: c.kind == .wall ? refused.width : lifted)
            let last = c.pieces[c.pieces.count - 1]
            let tip = last[last.count - 1]
            var along: CGFloat = 0, within: CGFloat = 0
            var first: (CGFloat, CGFloat)?
            var behind = tip
            for piece in c.pieces.reversed() {
                let count = max(1, Int(hypot(piece[1].x - piece[0].x, piece[1].y - piece[0].y) / 0.001))
                for i in stride(from: count, through: 0, by: -1) {
                    let p = Self.cut(piece, at: CGFloat(i) / CGFloat(count)).before[1]
                    let step = hypot(p.x - behind.x, p.y - behind.y)
                    along += step
                    behind = p
                    guard c.names.contains(where: { $0.contains(p) }) else { continue }
                    if first == nil { first = (along, hypot(p.x - tip.x, p.y - tip.y)) }
                    if along <= least { within += step }
                }
            }
            return (first?.0 ?? .infinity, first?.1 ?? .infinity, within)
        }
        for c in cases {
            let line = firstIn(c)
            #expect(abs(line.along - c.along) < 0.01, "\(c.what): its line first runs under a name \(line.along) behind its tip along the line")
            if let chord = c.chord {
                #expect(abs(line.chord - chord) < 0.01 && chord < need, "\(c.what): its line first runs under a name \(line.chord) from its tip")
            }
            if c.what.contains("corner") {
                #expect(line.within > ConnectionLayer.placementStep && line.within < 2 * ConnectionLayer.placementStep, "\(c.what): its line runs under the name for \(line.within)")
            }
        }

        let size = CGSize(width: 520, height: 190)
        let names = cases.flatMap(\.names)
        let frames = names.map { $0.insetBy(dx: -padding, dy: -padding) }
        let lines = cases.map { c in
            let last = c.pieces[c.pieces.count - 1]
            return ConnectionLayer.Line(path: Self.path(c.pieces), end: ConnectionLayer.LineEnd(kind: c.kind, tip: last[1], from: last[0]), style: c.kind == .wall ? refused : observed, width: c.kind == .wall ? refused.width : lifted, opacity: 1)
        }
        let drawn = try WallpaperTests.render(
            Canvas { context, _ in ConnectionLayer.drawLines(lines, outside: names, casing: palette.casing, in: context) },
            size: size
        )
        let whole = try Self.reference(lines, size: size)
        var expected: [ConnectionLayer.Line] = []
        for (c, line) in zip(cases, lines) {
            let end = try #require(line.end)
            let placement = Self.placement(c.pieces, kind: c.kind, width: line.width, names: names)
            expected.append(placement.atItsTip ? line : Self.expectedLine(c.pieces, placement, kind: c.kind, style: line.style, width: line.width))
            guard c.moved else {
                #expect(placement == .atTip(c.why ?? .grazes), "\(c.what): the search found \(placement)")
                let renders = try Self.confirmed(c.pieces, placement, kind: c.kind, style: line.style, width: line.width, frames: frames, nearer: true)
                #expect(renders.isEmpty, "\(c.what): \(renders)")
                // Outside the names, and the caps of its line's casing they
                // leave out, its end as with no names.
                let seen = Self.showing(line, frames: frames, drawn: drawn, whole: whole)
                #expect((seen.shown > 20) == c.shows && seen.unlike == 0, "\(c.what): \(seen.unlike) of \(seen.shown) pixels of its end outside the names unlike the line with no names")
                continue
            }
            guard case .moved(let k, let t) = placement else {
                Issue.record("\(c.what): the search found \(placement)")
                continue
            }
            let found = Self.cut(c.pieces[k], at: t).before[1]
            if let tip = c.tip {
                #expect(hypot(found.x - tip.x, found.y - tip.y) < 0.001, "\(c.what): the search found \(found) on piece \(k), worked out \(tip)")
            }
            let renders = try Self.confirmed(c.pieces, placement, kind: c.kind, style: line.style, width: line.width, frames: frames, nearer: c.tip.map { hypot($0.x - end.tip.x, $0.y - end.tip.y) >= 1 } ?? false)
            #expect(renders.isEmpty, "\(c.what): \(renders)")
            let moved = try #require(expected.last?.end)
            let ended = try Self.endDrawn(moved, width: line.width, colour: try Self.paint(line.style.color), path: Self.sampled(try #require(expected.last).path), on: drawn) { _ in false }
            #expect(ended.own > 20 && ended.ring > 20, "\(c.what): \(ended.own) and \(ended.ring) pixels of its end checked")
            #expect(ended.off.isEmpty, "\(c.what): \(ended.off)")
        }
        // Inside each name, padded, nothing is drawn; and everywhere the
        // lines are drawn as the test expects them, those at their tips cut
        // by the names as the test cuts them (`drawCut`).
        for frame in frames {
            let (xs, ys) = Self.pixels(inside: frame, drawn)
            #expect(ys.allSatisfy { y in xs.allSatisfy { x in Self.blank(drawn.pixels.rgb(x, y)) } }, "drawn inside \(frame)")
        }
        let reference = try Self.referenceCut(expected, frames: frames, size: size)
        var differ: [String] = []
        for y in 0..<drawn.height {
            for x in 0..<drawn.width where Self.differs(drawn.pixels.rgb(x, y), reference.pixels.rgb(x, y)) {
                differ.append("(\(x), \(y)): \(drawn.pixels.rgb(x, y)), \(reference.pixels.rgb(x, y))")
            }
        }
        #expect(differ.isEmpty, "the lines differ from the test's own at \(differ.count) pixels: \(differ.prefix(6))")
    }

    @Test("an end whose line runs along the margin round a name, 1.95 points clear of the name itself, is drawn at its tip, cut, its line along the margin drawn wherever the margin leaves it, though a place where the end clears the name lies a hundred points back; one whose line runs half a point inside the name is moved back out from under it")
    func endsByTheNameNotItsMargin() throws {
        let palette = Palette.standard
        let keeper = EdgeStyle(Connection(id: "k", from: .device("d"), to: .app("a"), kind: .keeper, evidence: .observed, label: ""), palette: palette)
        let padding = Self.padding
        // Dashed lines running right to an arrowhead at x 200, under a name
        // 120 points wide: along y 100, a twentieth of a point inside the
        // name's margin, below its lower edge; and along y 160, half a point
        // inside the name itself.
        let margin = CGRect(x: 100, y: 80, width: 120, height: 18.05)
        let name = CGRect(x: 100, y: 140, width: 120, height: 20.5)
        let along = Self.straight(CGPoint(x: 20, y: 100), CGPoint(x: 200, y: 100), .arrow, style: keeper, width: keeper.width)
        let under = Self.straight(CGPoint(x: 20, y: 160), CGPoint(x: 200, y: 160), .arrow, style: keeper, width: keeper.width)
        let names = [margin, name]
        let frames = names.map { $0.insetBy(dx: -padding, dy: -padding) }
        #expect(abs(frames[0].maxY - 100.05) < 1e-9 && abs(100 - margin.maxY - 1.95) < 1e-9 && abs(name.maxY - 160.5) < 1e-9)
        // Along the margin, the end clears the name 110 points back, with
        // 70 points of line behind it.
        #expect(!Self.reaches(.arrow, tip: CGPoint(x: 90, y: 100), along: CGVector(dx: 1, dy: 0), width: keeper.width, frames: frames))

        let line = { (l: ConnectionLayer.Line) in [[l.end?.from ?? .zero, l.end?.tip ?? .zero]] }
        let placements = [along, under].map { Self.placement(line($0), kind: .arrow, width: keeper.width, names: names) }
        #expect(placements[0] == .atTip(.margin), "along the margin: \(placements[0])")
        // Under the name, moved to where the round cap of its line's casing
        // clears the name's margin.
        if case .moved(0, let t) = placements[1] {
            let found = Self.cut(line(under)[0], at: t).before[1]
            let place = CGPoint(x: frames[1].minX - Self.cap(keeper.width), y: 160)
            #expect(hypot(found.x - place.x, found.y - place.y) < 0.001, "under the name: the search found \(found), worked out \(place)")
        } else {
            Issue.record("under the name: \(placements[1])")
        }
        let expected = zip([along, under], placements).map { l, placement in
            Self.expectedLine(line(l), placement, kind: .arrow, style: keeper, width: keeper.width)
        }

        let size = CGSize(width: 240, height: 190)
        let drawn = try WallpaperTests.render(
            Canvas { context, _ in ConnectionLayer.drawLines([along, under], outside: names, casing: palette.casing, in: context) },
            size: size
        )
        // Below the margin, along the name, short of the cap of its casing
        // the name leaves out around the tip, the dashed line, its casing
        // and the head as with no names.
        let whole = try Self.reference([along], size: size)
        let below = Self.pixels(in: CGRect(x: 104, y: frames[0].maxY + 0.5, width: 90, height: 3), drawn) { _ in true }
        #expect(below.filter { !Self.blank(whole.pixels.rgb($0.x, $0.y)) }.count > 200, "below the margin: \(below.count) pixels")
        #expect(below.allSatisfy { !Self.differs(drawn.pixels.rgb($0.x, $0.y), whole.pixels.rgb($0.x, $0.y)) }, "below the margin the line is not as with no names")
        // Everywhere, both as the test expects them, cut by the names as the
        // test cuts them (`drawCut`).
        let reference = try Self.referenceCut(expected, frames: frames, size: size)
        var differ: [String] = []
        for y in 0..<drawn.height {
            for x in 0..<drawn.width where Self.differs(drawn.pixels.rgb(x, y), reference.pixels.rgb(x, y)) {
                differ.append("(\(x), \(y)): \(drawn.pixels.rgb(x, y)), \(reference.pixels.rgb(x, y))")
            }
        }
        #expect(differ.isEmpty, "the lines differ from the test's own at \(differ.count) pixels: \(differ.prefix(6))")
    }

    @Test("an end moved out from under a name leaves nothing cut where it was: a line that passes beside its own tip, just outside the name's margin, is drawn whole there, the round cap of its casing included")
    func nothingCutWhereAMovedEndWas() throws {
        let palette = Palette.standard
        let observed = EdgeStyle(Connection(id: "o", from: .app("a"), to: .host("h"), kind: .egress, evidence: .observed, label: ""), palette: palette)
        let lifted = observed.width * 1.4
        let padding = Self.padding
        // A lifted line runs right to x 95, down 30 points, right 5 and up
        // 30, to a tip at (100, 100) under a name 2 points wide: its first
        // stretch ends two points short of the name's margin, its round cap
        // reaching 0.9 points into it.
        let name = CGRect(x: 99, y: 90, width: 2, height: 12)
        let pieces = [
            [CGPoint(x: 60, y: 100), CGPoint(x: 95, y: 100)],
            [CGPoint(x: 95, y: 100), CGPoint(x: 95, y: 130)],
            [CGPoint(x: 95, y: 130), CGPoint(x: 100, y: 130)],
            [CGPoint(x: 100, y: 130), CGPoint(x: 100, y: 100)],
        ]
        let line = ConnectionLayer.Line(path: Self.path(pieces), end: ConnectionLayer.LineEnd(kind: .arrow, tip: CGPoint(x: 100, y: 100), from: CGPoint(x: 100, y: 130)), style: observed, width: lifted, opacity: 1)
        let frames = [name.insetBy(dx: -padding, dy: -padding)]
        let placement = Self.placement(pieces, kind: .arrow, width: lifted, names: [name])
        guard case .moved(3, _) = placement else {
            Issue.record("the test's own search: \(placement)")
            return
        }
        let expected = Self.expectedLine(pieces, placement, kind: .arrow, style: observed, width: lifted)
        let end = try #require(expected.end)
        #expect(abs(end.tip.x - 100) < 1e-9 && end.tip.y > frames[0].maxY + Self.cap(lifted) - 0.001, "the head at \(end.tip)")
        // The cap of its casing the name would leave out around the tip, had
        // the end stayed there, reaches over the first stretch's end outside
        // the margin; the moved end leaves none.
        let old = Self.capsBeside(line, frames: frames, gates: [])
        #expect(old.contains(CGPoint(x: 96.5, y: 100)) && Self.capsBeside(expected, frames: frames, gates: []).isEmpty)

        let size = CGSize(width: 140, height: 150)
        let drawn = try WallpaperTests.render(
            Canvas { context, _ in ConnectionLayer.drawLines([line], outside: [name], casing: palette.casing, in: context) },
            size: size
        )
        // Beside the margin, where the old tip's cap would have cut: the line
        // and its casing as the moved line is drawn with no names.
        let whole = try Self.reference([expected], size: size)
        let beside = Self.pixels(in: CGRect(x: 95.5, y: 97.5, width: 1.2, height: 5), drawn) { _ in true }
        #expect(beside.filter { !Self.blank(whole.pixels.rgb($0.x, $0.y)) }.count > 10, "beside the margin: \(beside.count) pixels")
        #expect(beside.allSatisfy { !Self.differs(drawn.pixels.rgb($0.x, $0.y), whole.pixels.rgb($0.x, $0.y)) }, "beside the margin the line is cut")
        let reference = try Self.referenceCut([expected], frames: frames, size: size)
        var differ: [String] = []
        for y in 0..<drawn.height {
            for x in 0..<drawn.width where Self.differs(drawn.pixels.rgb(x, y), reference.pixels.rgb(x, y)) {
                differ.append("(\(x), \(y)): \(drawn.pixels.rgb(x, y)), \(reference.pixels.rgb(x, y))")
            }
        }
        #expect(differ.isEmpty, "the line differs from the test's own at \(differ.count) pixels: \(differ.prefix(6))")
    }

    @Test("an arrowhead at the end of a curve that runs under a name at its tip is drawn where the curve comes out from under it, pointing the way the curve runs there, just under 45 degrees from the way it runs into its tip, at 44.6 degrees, and at 44.98 where a tenth of a point of curve back it runs at more than 45, as the same curve ended there with no names")
    func curvedEndUnderName() throws {
        let palette = Palette.standard
        let observed = EdgeStyle(Connection(id: "o", from: .app("a"), to: .host("h"), kind: .egress, evidence: .observed, label: ""), palette: palette)
        let lifted = observed.width * 1.4
        // A lifted line rises and bends right into a name, its tip under it,
        // running right there: x = 30 + leg·t³, y = 40 + leg·(1 - t)³. Its
        // legs are 80 points long, under a name from x 45; and 80.03, under a
        // name from x 44.9098, where the curve comes out from under the name
        // running at 44.98 degrees, and a tenth of a point of curve back
        // runs at more than 45.
        for (leg, left, angles) in [(80.0, 45.0, 44.0..<Self.largestTurn), (80.03, 44.9098, 44.9..<Self.largestTurn)] {
            let curve = [CGPoint(x: 30, y: 40 + leg), CGPoint(x: 30, y: 40), CGPoint(x: 30, y: 40), CGPoint(x: 30 + leg, y: 40)]
            let name = CGRect(x: left, y: 30, width: 80, height: 20)
            let line = ConnectionLayer.Line(
                path: Self.path([curve]),
                end: ConnectionLayer.LineEnd(kind: .arrow, tip: curve[3], from: curve[2]),
                style: observed,
                width: lifted,
                opacity: 1
            )
            let padded = name.insetBy(dx: -Self.padding, dy: -Self.padding)
            // Where the test finds the end clear of the name, and what renders
            // of the end alone say of that place.
            let placement = Self.placement([curve], kind: .arrow, width: lifted, names: [name])
            let renders = try Self.confirmed([curve], placement, kind: .arrow, style: observed, width: lifted, frames: [padded], nearer: true)
            #expect(renders.isEmpty, "legs \(leg): renders of the head: \(renders)")
            guard case .moved(0, let t) = placement else {
                Issue.record("legs \(leg): the test's own search: \(placement)")
                continue
            }
            // Here that is where the round cap of the line's casing leaves the
            // name's padded frame by its left edge, the curve's tip below its
            // top: x + cap = the padded frame's left edge, so
            // t = ∛((left edge - cap - 30) / leg).
            let analytic = pow((padded.minX - Self.cap(lifted) - 30) / leg, 1.0 / 3)
            let tip = Self.cut(curve, at: t).before[3]
            #expect(abs(tip.x - (padded.minX - Self.cap(lifted))) < 0.002 && abs(t - analytic) < 0.0001, "legs \(leg): the search found t \(t), tip \(tip); worked out, t \(analytic)")
            // The curve runs up and to the right there, at 44.6 degrees, or
            // 44.98: far from the way it runs into its tip, straight to the
            // right, but not more than the 45 degrees a moved end may turn.
            let along = Self.cut(curve, at: t).along
            let angle = atan2(-along.dy, along.dx) * 180 / .pi
            #expect(angles.contains(angle) && abs(Self.turn([curve], piece: 0, t: t) + angle) < 1e-9, "legs \(leg): the curve runs at \(angle) degrees at the place")
            if leg > 80 {
                // A tenth of a point of curve back, it runs at more than 45.
                var back = t, walked: CGFloat = 0
                var last = tip
                while walked < 0.1 {
                    back -= 0.00001
                    let p = Self.cut(curve, at: back).before[3]
                    walked += hypot(p.x - last.x, p.y - last.y)
                    last = p
                }
                let behind = Self.cut(curve, at: back).along
                #expect(atan2(-behind.dy, behind.dx) * 180 / .pi > Self.largestTurn, "legs \(leg): a tenth of a point back, the curve runs at \(atan2(-behind.dy, behind.dx) * 180 / .pi) degrees")
            }

            let size = CGSize(width: 160, height: 130)
            let drawn = try WallpaperTests.render(
                Canvas { context, _ in ConnectionLayer.drawLines([line], outside: [name], casing: palette.casing, in: context) },
                size: size
            )
            let expected = Self.expectedLine([curve], placement, kind: .arrow, style: observed, width: lifted)
            let reference = try Self.reference([expected], size: size)
            let end = try #require(expected.end)
            let found = try Self.endDrawn(end, width: lifted, colour: try Self.paint(observed.color), path: Self.sampled(expected.path), on: drawn) { _ in false }
            #expect(found.own > 20 && found.ring > 20, "legs \(leg): \(found.own) and \(found.ring) pixels of the head checked")
            #expect(found.off.isEmpty, "legs \(leg): the head: \(found.off)")
            var differ: [String] = []
            var inside = 0
            for y in 0..<drawn.height {
                for x in 0..<drawn.width {
                    let p = CGPoint(x: (Double(x) + 0.5) / 2, y: (Double(y) + 0.5) / 2)
                    if padded.contains(p), !Self.blank(drawn.pixels.rgb(x, y)) { inside += 1 }
                    if Self.differs(drawn.pixels.rgb(x, y), reference.pixels.rgb(x, y)) { differ.append("(\(x), \(y)): \(drawn.pixels.rgb(x, y)), \(reference.pixels.rgb(x, y))") }
                }
            }
            #expect(inside == 0, "legs \(leg): drawn inside the name, padded, at \(inside) pixels")
            #expect(differ.isEmpty, "legs \(leg): the curve differs from the test's own at \(differ.count) pixels: \(differ.prefix(6))")
        }
    }

    @Test("an end with too little line behind where it would come out from under a name, on a straight line or at the end of a line's last subpath though the subpath before it ends clear of the name, and one whose line runs under a name only behind a tip past it, are drawn at their tips, the name cutting them, with no cap of the line's casing beside it, and a short arrowhead under a name narrower than it shows beside the name as with no names; an end clear of every name, one over a gate's label only, and a line that starts under a name keep their ends as they are")
    func endsLeftAtTheirTips() throws {
        let palette = Palette.standard
        let observed = EdgeStyle(Connection(id: "o", from: .app("a"), to: .host("h"), kind: .egress, evidence: .observed, label: ""), palette: palette)
        let refused = EdgeStyle(Connection(id: "r", from: .app("a"), to: .host("h"), kind: .egress, evidence: .denied, label: ""), palette: palette)
        let lifted = observed.width * 1.4
        let padding = Self.padding
        let n1 = CGRect(x: 20, y: 41, width: 40, height: 14)
        let n2 = CGRect(x: 90, y: 41, width: 40, height: 14)
        let n4 = CGRect(x: 230, y: 41, width: 40, height: 14)
        let n5 = CGRect(x: 300, y: 41, width: 40, height: 14)
        let gate = CGRect(x: 160, y: 50, width: 40, height: 40)
        // Up into a name, the tip a point inside its padded frame, as
        // `endsUnderNames`, but starting just below where the head would
        // clear the name: 5 points of line behind it there, short of the
        // head's length. Drawn at its tip, wholly under the name, with
        // nothing of it, nor of the round cap of its line's casing, beyond
        // the name.
        let short = Self.straight(CGPoint(x: 40, y: n1.maxY + padding + Self.cap(lifted) + 5), CGPoint(x: 40, y: 40), .arrow, style: observed, width: lifted)
        // A refusal's cross the same way, with 5 points of line behind it
        // where it would clear the name. Drawn at its tip, its arms reaching
        // up out of the name.
        let shortCross = Self.straight(CGPoint(x: 110, y: n2.maxY + padding + Self.crossReach + 5), CGPoint(x: 110, y: 40), .wall, style: refused, width: refused.width)
        // An arrowhead in a gate's label, which yields to it, its line
        // running up into the label from below: drawn whole where it is.
        let overGate = Self.straight(CGPoint(x: 180, y: 110), CGPoint(x: 180, y: 60), .arrow, style: observed, width: observed.width)
        // Down out of a name, as a line leaves a marker's bottom centre, to
        // an arrowhead far from any name: as it is, but where it starts.
        let leaving = Self.straight(CGPoint(x: 250, y: 40), CGPoint(x: 250, y: 110), .arrow, style: observed, width: observed.width)
        // Up towards a name, the tip 3 points below its padded frame: the
        // round cap of the line's casing, 2.9 points, falls short of it.
        // As it is, pixel for pixel.
        let clear = Self.straight(CGPoint(x: 320, y: 110), CGPoint(x: 320, y: n5.maxY + padding + 3), .arrow, style: observed, width: lifted)
        #expect(Self.cap(lifted) < 3)
        // Down and to the right through a name, from 4 points above its
        // padded frame, to a tip 6 points below it: the head behind the
        // tip, with its casing, reaches back into the name, and the line
        // runs under the name 6.7 points behind the tip, within the head's
        // length. The place where the head would clear the name lies past
        // the name, above it: drawn at its tip, the name cutting the back
        // of the head.
        let n6 = CGRect(x: 380, y: 41, width: 40, height: 14)
        let top = n6.minY - padding - 4, bottom = n6.maxY + padding
        let outStart = CGPoint(x: 392, y: top), outTip = CGPoint(x: 392 + (bottom + 6 - top) / 2, y: bottom + 6)
        let outOf = Self.straight(outStart, outTip, .arrow, style: observed, width: lifted)
        #expect(6 * 1.25.squareRoot() < Self.need(.arrow, width: lifted))
        // As `short`, under a name only 2 points wide: drawn at its tip, its
        // head reaches out of either side of the name's padded frame from 6
        // points behind the tip to its base, and its casing from 3.
        let n7 = CGRect(x: 449, y: 41, width: 2, height: 14)
        let narrow = Self.straight(CGPoint(x: 450, y: n7.maxY + padding + Self.cap(lifted) + 5), CGPoint(x: 450, y: 40), .arrow, style: observed, width: lifted)
        // A line of two subpaths along x = 490: up from below to 18 points
        // short of a name's padded frame, and up again from under the name
        // to a tip under it. Its end lies at the end of the last subpath,
        // 20 points long and wholly under the name: drawn at its tip, with
        // too little line behind where it would come out from under the
        // name, though the subpath before ends where the head would be
        // clear of it.
        let n8 = CGRect(x: 480, y: 40, width: 20, height: 30)
        var parted = Path()
        parted.move(to: CGPoint(x: 490, y: 125))
        parted.addLine(to: CGPoint(x: 490, y: 90))
        parted.move(to: CGPoint(x: 490, y: 65))
        parted.addLine(to: CGPoint(x: 490, y: 45))
        let twoParts = ConnectionLayer.Line(path: parted, end: ConnectionLayer.LineEnd(kind: .arrow, tip: CGPoint(x: 490, y: 45), from: CGPoint(x: 490, y: 65)), style: observed, width: lifted, opacity: 1)
        #expect(!Self.reaches(.arrow, tip: CGPoint(x: 490, y: 90), along: CGVector(dx: 0, dy: -1), width: lifted, frames: [n8.insetBy(dx: -padding, dy: -padding)]))
        let lines = [short, shortCross, overGate, leaving, clear, outOf, narrow, twoParts]
        let names = [n1, n2, n4, n5, n6, n7, n8]
        let frames = names.map { $0.insetBy(dx: -padding, dy: -padding) }
        let gates = [gate.insetBy(dx: -padding, dy: -padding)]
        // The test's own search, and renders of each end alone, agree: each
        // line's last subpath is one straight piece, from the end's `from`
        // to its tip.
        for (line, placement) in zip(lines, [Placement.atTip(.short), .atTip(.short), .kept, .kept, .kept, .atTip(.farSide), .atTip(.short), .atTip(.short)]) {
            let end = try #require(line.end)
            let piece = [[end.from, end.tip]]
            #expect(Self.placement(piece, kind: end.kind, width: line.width, names: names) == placement, "the end at \(end.tip)")
            let renders = try Self.confirmed(piece, placement, kind: end.kind, style: line.style, width: line.width, frames: frames, nearer: true)
            #expect(renders.isEmpty, "the end at \(end.tip): \(renders)")
        }
        let size = CGSize(width: 520, height: 130)
        let drawn = try WallpaperTests.render(
            Canvas { context, _ in ConnectionLayer.drawLines(lines, outside: names, yielding: [gate], casing: palette.casing, in: context) },
            size: size
        )
        let whole = try Self.reference(lines, size: size)
        // Every line as it is, cut as the test cuts it: by the names, the
        // caps of the lines' casings beside them, and, for the line but not
        // its end, the gate's label.
        let expected = try WallpaperTests.render(Self.drawCut(lines, frames: frames, gates: gates), size: size)

        // Beyond each name a line comes out from under at an end, the short
        // arrow's tip and the leaving line's start, outside the padded
        // frame, where the casing's round cap would reach: nothing.
        let white = Self.blank
        for (line, end, name) in [(short, CGPoint(x: 40, y: 40), n1), (leaving, CGPoint(x: 250, y: 40), n4)] {
            let reach = Self.cap(line.width) + 1
            let edge = name.minY - padding, far = end.y - Self.cap(line.width) - 0.5
            let (xs, ys) = Self.pixels(inside: CGRect(x: end.x - reach, y: far, width: reach * 2, height: edge - far).insetBy(dx: 0, dy: 0.5), drawn)
            var marked = 0, touched = 0
            for y in ys {
                for x in xs {
                    if !white(whole.pixels.rgb(x, y)) { marked += 1 }
                    if !white(drawn.pixels.rgb(x, y)) { touched += 1 }
                }
            }
            #expect(marked > 0 && touched == 0, "beyond \(name): \(marked) pixels to leave out, \(touched) drawn")
        }
        // Above the name the short cross runs into, beyond the square the
        // name leaves out around its tip, its arms, as with no name at all.
        let arms = Self.pixels(in: CGRect(x: 100, y: 28, width: 20, height: 40 - (Self.cap(refused.width) + 1) - 0.5 - 28), drawn) { _ in true }
        #expect(arms.filter { !white(whole.pixels.rgb($0.x, $0.y)) }.count > 20, "the short cross's arms above its name")
        #expect(arms.allSatisfy { !Self.differs(drawn.pixels.rgb($0.x, $0.y), whole.pixels.rgb($0.x, $0.y)) }, "the short cross's arms above its name are cut")
        // Below the name the slanting line comes out from under, from half a
        // point past the padded frame: its head, at its tip, as with no
        // name at all.
        let below = Self.pixels(in: CGRect(x: outTip.x - 16, y: bottom + 0.5, width: 32, height: 16), drawn) { _ in true }
        #expect(below.filter { !white(whole.pixels.rgb($0.x, $0.y)) }.count > 40, "below \(n6): \(below.count) pixels")
        #expect(below.allSatisfy { !Self.differs(drawn.pixels.rgb($0.x, $0.y), whole.pixels.rgb($0.x, $0.y)) }, "below \(n6), the head is not as it is with no name")
        // Beside the narrow name, the short head, at its tip, as with no
        // name at all.
        let seen = Self.showing(narrow, frames: frames, drawn: drawn, whole: whole)
        #expect(seen.shown > 20 && seen.unlike == 0, "beside \(n7): \(seen.unlike) of \(seen.shown) pixels of the head unlike the line with no names")
        // Inside each name nothing is drawn, and everywhere the lines are
        // drawn as the test expects them.
        for frame in frames {
            let (xs, ys) = Self.pixels(inside: frame, drawn)
            #expect(ys.allSatisfy { y in xs.allSatisfy { x in white(drawn.pixels.rgb(x, y)) } }, "drawn inside \(frame)")
        }
        var differ: [String] = []
        for y in 0..<drawn.height {
            for x in 0..<drawn.width where Self.differs(drawn.pixels.rgb(x, y), expected.pixels.rgb(x, y)) {
                differ.append("(\(x), \(y)): \(drawn.pixels.rgb(x, y)), \(expected.pixels.rgb(x, y))")
            }
        }
        #expect(differ.isEmpty, "the lines differ from the test's own at \(differ.count) pixels: \(differ.prefix(6))")
        // The end clear of the name, with the round cap of its line's
        // casing, pixel for pixel; and the end over the gate's label, whole,
        // where the line and its casing under it do not show.
        for (line, what, yields) in [(clear, "the end clear of its name", false), (overGate, "the end over the gate's label", true)] {
            let end = try #require(line.end)
            let reach = Self.endReach(end, width: line.width)
            let shaft = { (p: CGPoint) in Self.distance(p, end.from, end.tip) }
            let box = CGRect(x: end.tip.x - 16, y: end.tip.y - 16, width: 32, height: 32)
            let around = Self.pixels(in: box, drawn) { p in
                yields
                    ? reach(p, 0) && (Self.within(end, width: line.width, p) || shaft(p) > Self.cap(line.width) + 0.75)
                    : reach(p, 0) || shaft(p) <= Self.cap(line.width) + 0.75
            }
            let unlike = around.filter { Self.differs(drawn.pixels.rgb($0.x, $0.y), whole.pixels.rgb($0.x, $0.y)) }
            #expect(around.filter { !white(whole.pixels.rgb($0.x, $0.y)) }.count > 40, "\(what): \(around.count) pixels")
            #expect(unlike.isEmpty, "\(what) differs at \(unlike.count) pixels: \(unlike.prefix(4))")
        }
        // Under the gate's label, away from the end, the line is cut.
        let end = try #require(overGate.end)
        let under = Self.pixels(in: gates[0], drawn) { !Self.endReach(end, width: overGate.width)($0, 1) }
        #expect(under.filter { !white(whole.pixels.rgb($0.x, $0.y)) }.count > 20)
        #expect(under.allSatisfy { white(drawn.pixels.rgb($0.x, $0.y)) }, "the line is drawn under the gate's label")
    }

    @Test("an end whose line runs under a name at its tip and comes out from under it round a bend is moved there, pointing along the line, where the line turns it 45 degrees or less, at 20, 40, 44.9 and exactly 45 degrees, and drawn at its tip, cut by the name, where it turns it more, at 45.5, 50 and 90 degrees and round a hairpin, an arrowhead or a cross, and where the end points no way at its tip; so is one whose line runs under another name, or only through the margin round one, before it is clear of the first, an arrowhead or a cross, one whose head, out from under its name before the bend, would reach into the margin round a name whose own frame lies beyond the end's reach of the line, and one that only grazes a name beside its line; an end drawn at its tip shows outside a name narrower than it as with no names")
    func endsRoundBendsAndPastNames() throws {
        let palette = Palette.standard
        let observed = EdgeStyle(Connection(id: "o", from: .app("a"), to: .host("h"), kind: .egress, evidence: .observed, label: ""), palette: palette)
        let refused = EdgeStyle(Connection(id: "r", from: .app("a"), to: .host("h"), kind: .egress, evidence: .denied, label: ""), palette: palette)
        let lifted = observed.width * 1.4
        let padding = Self.padding
        let cap = Self.cap(lifted)
        // Each case: its pieces, its names, the end's kind, and where the
        // test works out its end is moved, and how far the line turns it
        // there, or why it is left at its tip, and whether something of the
        // end then shows outside its names. `from`, where given, is where
        // the end points from, in place of the last point but one.
        typealias Case = (what: String, pieces: [[CGPoint]], names: [CGRect], kind: Route.End, place: CGPoint?, turn: CGFloat, why: Why?, shows: Bool, from: CGPoint?)
        var cases: [Case] = []
        // A lifted line rises 14 points to its tip, wholly under a name whose
        // padded frame spans 30 points across it and reaches a point below
        // where it bends: before the bend it runs 60 points straight, at
        // `turn` degrees right of straight up. Its head clears the name
        // where the round cap of its line's casing clears the padded frame's
        // lower edge, on that straight stretch: there it points `turn`
        // degrees from the way it points at its tip. The first row at the
        // top, the second 100 points lower.
        for (i, (turn, row)) in [(20.0, 0.0), (40.0, 0), (50.0, 0), (90.0, 0), (44.9, 100), (45.5, 100)].enumerated() {
            let x = 60 + CGFloat(i % 4) * 80
            let bend = CGPoint(x: x, y: 36 + row), tip = CGPoint(x: x, y: 22 + row)
            let (sine, cosine) = (sin(turn * .pi / 180), cos(turn * .pi / 180))
            let start = CGPoint(x: bend.x - 60 * sine, y: bend.y + 60 * cosine)
            let name = CGRect(x: x - 13, y: 18 + row, width: 26, height: 17)
            // On the straight stretch, where the cap lies its own radius
            // below the padded frame, or, run level, its own radius left of
            // it.
            let back = turn < 90 ? (name.maxY + padding + cap - bend.y) / cosine : bend.x - (name.minX - padding - cap)
            let place = CGPoint(x: bend.x - back * sine, y: bend.y + back * cosine)
            let moved = CGFloat(turn) <= Self.largestTurn
            cases.append(("round a bend of \(turn) degrees", [[start, bend], [bend, tip]], [name], .arrow, moved ? place : nil, turn, moved ? nil : .turned, false, nil))
        }
        // The same, round a bend of exactly 45 degrees, its straight stretch
        // 40 points across and 40 up: moved onto it, where the cap clears
        // the padded frame's lower edge.
        do {
            let x: CGFloat = 220, row: CGFloat = 100
            let bend = CGPoint(x: x, y: 36 + row), tip = CGPoint(x: x, y: 22 + row)
            let name = CGRect(x: x - 13, y: 18 + row, width: 26, height: 17)
            let y = name.maxY + padding + cap
            cases.append(("round a bend of exactly 45 degrees", [[CGPoint(x: x - 40, y: bend.y + 40), bend], [bend, tip]], [name], .arrow, CGPoint(x: x - (y - bend.y), y: y), 45, nil, false, nil))
        }
        // Round a bend of 90 degrees, the line running right 60 points and
        // then up 14 to its tip, under a name only 2 points wide: drawn at
        // its tip, its head reaches out of either side of the name's padded
        // frame from 6 points behind the tip to its base, and its casing
        // from 3.
        do {
            let x: CGFloat = 300
            let name = CGRect(x: x - 1, y: 118, width: 2, height: 17)
            cases.append(("round a bend of 90 degrees, under a name narrower than its head", [[CGPoint(x: x - 60, y: 136), CGPoint(x: x, y: 136)], [CGPoint(x: x, y: 136), CGPoint(x: x, y: 122)]], [name], .arrow, nil, 90, .turned, true, nil))
        }
        // A refusal's line the same way, round a bend of 90 degrees, under a
        // name 26 points wide: drawn at its tip, its upper arms, with their
        // casing, reach out of the name above it.
        do {
            let x: CGFloat = 380
            let name = CGRect(x: x - 13, y: 118, width: 26, height: 17)
            cases.append(("a cross round a bend of 90 degrees", [[CGPoint(x: x - 60, y: 136), CGPoint(x: x, y: 136)], [CGPoint(x: x, y: 136), CGPoint(x: x, y: 122)]], [name], .wall, nil, 90, .turned, true, nil))
        }
        // A lifted line falls to its tip, which lies under a name; 6 points
        // above that name's padded frame lies another's, 10 points high. Out
        // from under the first, the head has no room to clear both before
        // its line runs under the second.
        let first = CGRect(x: 365, y: 58, width: 30, height: 10), second = CGRect(x: 365, y: 42, width: 30, height: 6)
        #expect(first.minY - second.maxY - padding * 2 < cap + 6 + lifted * 1.5 + 1.5)
        cases.append(("past another name", [[CGPoint(x: 380, y: 4), CGPoint(x: 380, y: 60)]], [first, second], .arrow, nil, 0, .farSide, false, nil))
        // A refusal's line the same way, its cross's arms with their casing
        // reaching 9.75 points either way: no room either. Drawn at its tip,
        // its upper arms reach out of the first name, between the two.
        let firstBelow = CGRect(x: 445, y: 158, width: 30, height: 10), secondAbove = CGRect(x: 445, y: 142, width: 30, height: 6)
        #expect(firstBelow.minY - secondAbove.maxY - padding * 2 < Self.crossReach * 2)
        cases.append(("a cross past another name", [[CGPoint(x: 460, y: 104), CGPoint(x: 460, y: 160)]], [firstBelow, secondAbove], .wall, nil, 0, .farSide, true, nil))
        // As the arrowhead past another name, but the second name lies a
        // point right of the line, which passes only through its margin:
        // out from under the first name and its margin, the line runs under
        // the second's margin before the head has room. Drawn at its tip,
        // the part of its head between the two outside them.
        let again = CGRect(x: 565, y: 58, width: 30, height: 10), aside = CGRect(x: 581, y: 42, width: 30, height: 6)
        #expect(again.minY - aside.maxY - padding * 2 < cap + 6 + lifted * 1.5 + 1.5 && aside.minX - 580 == 1)
        cases.append(("past another name's margin", [[CGPoint(x: 580, y: 4), CGPoint(x: 580, y: 60)]], [again, aside], .arrow, nil, 0, .farSide, true, nil))
        // A lifted line rises 65 points and hooks 8 points right and 12 down
        // to its tip, the hook under a name: out from under it, the line
        // runs up, turned 180 degrees from the way the end points at its tip.
        let hooked = CGRect(x: 532, y: 117, width: 31, height: 26)
        cases.append(("round a hairpin", [[CGPoint(x: 540, y: 190), CGPoint(x: 540, y: 125)], [CGPoint(x: 540, y: 125), CGPoint(x: 548, y: 125)], [CGPoint(x: 548, y: 125), CGPoint(x: 548, y: 137)]], [hooked], .arrow, nil, 180, .turned, false, nil))
        // A lifted line rises into a name, as in `endsUnderNames`, but its
        // end points from its tip, so no way at all.
        let pointless = CGRect(x: 597, y: 118, width: 26, height: 17)
        cases.append(("pointing no way at its tip", [[CGPoint(x: 610, y: 190), CGPoint(x: 610, y: 122)]], [pointless], .arrow, nil, 0, .turned, false, CGPoint(x: 610, y: 122)))
        // A lifted line runs right, 2 points below a name's padded frame:
        // its line's middle lies outside the frame, but the round cap of its
        // casing, and its head with its casing, reach into it.
        let above = CGRect(x: 450, y: 62, width: 40, height: 14)
        cases.append(("grazing a name beside its line", [[CGPoint(x: 420, y: 80), CGPoint(x: 480, y: 80)]], [above], .arrow, nil, 0, .grazes, true, nil))
        // A lifted line runs left 50 points and turns up 10 to its tip,
        // under a name. Half a point above the turn the head would clear
        // that name, but there the casing of its base reaches 0.2 points
        // into the margin round a name below, whose own frame lies 13
        // points below the line, beyond the 12.9 an arrowhead with its
        // casing reaches from its tip, and whose margin lies within it.
        // Round the bend, the line runs 90 degrees from the way the end
        // points at its tip: drawn at its tip, cut by the name, its head
        // showing below the name.
        let overTurn = CGRect(x: 390, y: 230, width: 20, height: 14.6), belowTurn = CGRect(x: 390, y: 263, width: 20, height: 10)
        let headReach = (6 + lifted * 1.5) * 1.25.squareRoot() + 1.5
        #expect(belowTurn.minY - 250 > headReach && belowTurn.minY - padding - 250 < headReach, "the end reaches \(headReach) from its tip")
        cases.append(("a name below the turn whose margin, but not its own frame, lies within the end's reach", [[CGPoint(x: 450, y: 250), CGPoint(x: 400, y: 250)], [CGPoint(x: 400, y: 250), CGPoint(x: 400, y: 240)]], [overTurn, belowTurn], .arrow, nil, 90, .turned, true, nil))

        let names = cases.flatMap(\.names)
        let frames = names.map { $0.insetBy(dx: -padding, dy: -padding) }
        let style = { (c: Case) in c.kind == .wall ? refused : observed }
        let width = { (c: Case) in c.kind == .wall ? refused.width : lifted }
        let lines = cases.map { c in
            let last = c.pieces[c.pieces.count - 1]
            return ConnectionLayer.Line(path: Self.path(c.pieces), end: ConnectionLayer.LineEnd(kind: c.kind, tip: last[1], from: c.from ?? last[0]), style: style(c), width: width(c), opacity: 1)
        }
        // The test's own search: the place it finds, or why it leaves the end
        // at its tip; and how far the line turns there, worked out.
        var expected: [ConnectionLayer.Line] = []
        for (c, line) in zip(cases, lines) {
            let placement = Self.placement(c.pieces, kind: c.kind, width: width(c), names: names, from: c.from)
            expected.append(placement.atItsTip ? line : Self.expectedLine(c.pieces, placement, kind: c.kind, style: style(c), width: width(c)))
            let renders = try Self.confirmed(c.pieces, placement, kind: c.kind, style: style(c), width: width(c), frames: frames, nearer: true)
            #expect(renders.isEmpty, "\(c.what): \(renders)")
            if let place = c.place {
                guard case .moved(0, let t) = placement else {
                    Issue.record("\(c.what): the search found \(placement)")
                    continue
                }
                let found = Self.cut(c.pieces[0], at: t).before[1]
                #expect(hypot(found.x - place.x, found.y - place.y) < 0.001, "\(c.what): the search found \(found), worked out \(place)")
                #expect(abs(Self.turn(c.pieces, piece: 0, t: t) - c.turn) < 1e-6, "\(c.what): turned \(Self.turn(c.pieces, piece: 0, t: t))")
            } else {
                #expect(placement == .atTip(c.why ?? .grazes), "\(c.what): the search found \(placement)")
            }
        }
        // The hairpin's first stretch runs straight up, 180 degrees from the
        // way its end points at its tip, straight down; and the bend of
        // exactly 45 degrees lies where rounding may tip a turn over the
        // limit: its cosine lies within 10⁻¹⁵ of cos 45°.
        let hairpin = try #require(cases.first { $0.what == "round a hairpin" })
        #expect(abs(Self.turn(hairpin.pieces, piece: 0, t: 0.5)) == 180)
        #expect(abs(560 / (hypot(40, 40) * 14) - cos(Self.largestTurn * .pi / 180)) < 1e-15)

        let size = CGSize(width: 640, height: 290)
        let drawn = try WallpaperTests.render(
            Canvas { context, _ in ConnectionLayer.drawLines(lines, outside: names, casing: palette.casing, in: context) },
            size: size
        )
        let whole = try Self.reference(lines, size: size)
        let reference = try Self.referenceCut(expected, frames: frames, size: size)
        let white = Self.blank
        for (c, (line, placed)) in zip(cases, zip(lines, expected)) {
            // Something of each end lay in its first name, and nothing is
            // drawn there now.
            let (xs, ys) = Self.pixels(inside: c.names[0].insetBy(dx: -padding, dy: -padding), drawn)
            let under = ys.flatMap { y in xs.filter { x in !white(whole.pixels.rgb(x, y)) } }
            let inside = ys.flatMap { y in xs.filter { x in !white(drawn.pixels.rgb(x, y)) } }
            #expect(!under.isEmpty && inside.isEmpty, "\(c.what): \(under.count) pixels under its name, \(inside.count) drawn there")
            // An end left at its tip that reaches out of its names: there,
            // as with no names.
            if c.shows {
                let seen = Self.showing(line, frames: frames, drawn: drawn, whole: whole)
                #expect(seen.shown > 20 && seen.unlike == 0, "\(c.what): \(seen.unlike) of \(seen.shown) pixels of its end outside the names unlike the line with no names")
            }
            // A moved end, whole, in its colour inside its casing.
            guard c.place != nil, let end = placed.end else { continue }
            let found = try Self.endDrawn(end, width: width(c), colour: try Self.paint(style(c).color), path: Self.sampled(placed.path), on: drawn) { _ in false }
            #expect(found.own > 20 && found.ring > 20, "\(c.what): \(found.own) and \(found.ring) pixels of its end checked")
            #expect(found.off.isEmpty, "\(c.what): \(found.off)")
        }
        // Everywhere, the lines are drawn as the test expects them: the
        // moved ends where the test places them, the rest at their tips,
        // cut by the names as the test cuts them.
        var differ: [String] = []
        for y in 0..<drawn.height {
            for x in 0..<drawn.width where Self.differs(drawn.pixels.rgb(x, y), reference.pixels.rgb(x, y)) {
                differ.append("(\(x), \(y)): \(drawn.pixels.rgb(x, y)), \(reference.pixels.rgb(x, y))")
            }
        }
        #expect(differ.isEmpty, "the lines differ from the test's own at \(differ.count) pixels: \(differ.prefix(6))")
    }

    @Test("an end moved out from under a name is drawn where its own length of line and a twentieth of a point more is left behind it, and left at its tip, cut by the name, where a twentieth of a point less is: an arrowhead's length, or the reach of a cross's arms from its middle with their casing, measured along the line, straight or curved")
    func leastLineBehind() throws {
        let palette = Palette.standard
        let observed = EdgeStyle(Connection(id: "o", from: .app("a"), to: .host("h"), kind: .egress, evidence: .observed, label: ""), palette: palette)
        let refused = EdgeStyle(Connection(id: "r", from: .app("a"), to: .host("h"), kind: .egress, evidence: .denied, label: ""), palette: palette)
        let lifted = observed.width * 1.4
        let padding = Self.padding
        // How much more or less line than the end's own length lies behind
        // the place where the end would come out from under its name.
        let margin: CGFloat = 0.05
        // Up into a name, the tip a point inside its padded frame, as
        // `endsLeftAtTheirTips`' short lines, but starting the end's own
        // length and `margin` more, or `margin` less, below where the end
        // clears the name: an arrowhead where the round cap of its line's
        // casing does, a cross where its arms with their casing do.
        var cases: [(what: String, piece: [CGPoint], kind: Route.End, style: EdgeStyle, width: CGFloat, name: CGRect, drawn: Bool)] = []
        let ends: [(String, Route.End, EdgeStyle, CGFloat, CGFloat)] = [
            ("an arrowhead", .arrow, observed, lifted, Self.cap(lifted)),
            ("a cross", .wall, refused, refused.width, Self.crossReach),
        ]
        for (i, (what, kind, style, width, reach)) in ends.enumerated() {
            for (j, more) in [true, false].enumerated() {
                let x = CGFloat(40 + (i * 2 + j) * 70)
                let name = CGRect(x: x - 20, y: 41, width: 40, height: 14)
                let start = name.maxY + padding + reach + Self.need(kind, width: width) + (more ? margin : -margin)
                cases.append(("\(what) with \(more ? "more" : "less") line than its length behind", [CGPoint(x: x, y: start), CGPoint(x: x, y: 40)], kind, style, width, name, more))
            }
        }
        // A lifted line that bends as `curvedEndUnderName`'s does, started
        // where its arrowhead's length and `margin` more lies behind where
        // the head comes out from under the name, measured along the
        // curve. The chord from its start to there is shorter than the
        // head's length.
        let full = [CGPoint(x: 320, y: 120), CGPoint(x: 320, y: 40), CGPoint(x: 320, y: 40), CGPoint(x: 400, y: 40)]
        let bent = CGRect(x: 335, y: 30, width: 80, height: 20)
        let names = cases.map(\.name) + [bent]
        let frames = names.map { $0.insetBy(dx: -padding, dy: -padding) }
        // How long a piece is between two of its parameters, in four
        // thousand steps.
        let along = { (points: [CGPoint], a: CGFloat, b: CGFloat) -> CGFloat in
            var total: CGFloat = 0
            var last = Self.cut(points, at: a).before[points.count - 1]
            for i in 1...4000 {
                let p = Self.cut(points, at: a + (b - a) * CGFloat(i) / 4000).before[points.count - 1]
                total += hypot(p.x - last.x, p.y - last.y)
                last = p
            }
            return total
        }
        guard case .moved(0, let out) = Self.placement([full], kind: .arrow, width: lifted, names: names) else {
            Issue.record("the test's own search finds no place on the curve")
            return
        }
        // Where on the curve it starts, by halves, to a ten-millionth of the
        // curve's parameter; then the curve from there on, its points
        // divided from its tip.
        let least = Self.need(.arrow, width: lifted) + margin
        var (low, high): (CGFloat, CGFloat) = (0, out)
        while high - low > 1e-7 {
            let middle = (low + high) / 2
            if along(full, middle, out) > least { low = middle } else { high = middle }
        }
        let rest = Array(Self.cut(Array(full.reversed()), at: 1 - low).before.reversed())
        cases.append(("an arrowhead on a curve with more line than its length behind", rest, .arrow, observed, lifted, bent, true))

        // The test's own search, and renders of each end alone, agree; a
        // moved end has its length and `margin` more behind it.
        var placements: [Placement] = []
        for c in cases {
            let placement = Self.placement([c.piece], kind: c.kind, width: c.width, names: names)
            placements.append(placement)
            let renders = try Self.confirmed([c.piece], placement, kind: c.kind, style: c.style, width: c.width, frames: frames, nearer: true)
            #expect(renders.isEmpty, "\(c.what): \(renders)")
            guard c.drawn else {
                #expect(placement == .atTip(.short), "\(c.what): the test's own search: \(placement)")
                continue
            }
            guard case .moved(0, let t) = placement else {
                Issue.record("\(c.what): the test's own search: \(placement)")
                continue
            }
            let need = Self.need(c.kind, width: c.width)
            let behind = along(c.piece, 0, t)
            #expect(abs(behind - need - margin) < 0.001, "\(c.what): \(behind) behind the place, its length \(need)")
            let place = Self.cut(c.piece, at: t).before[c.piece.count - 1]
            if c.piece.count == 4 {
                #expect(hypot(place.x - c.piece[0].x, place.y - c.piece[0].y) < need, "\(c.what): the chord to the place is \(hypot(place.x - c.piece[0].x, place.y - c.piece[0].y))")
            }
        }

        let lines = cases.map { c in
            ConnectionLayer.Line(
                path: Self.path([c.piece]),
                end: ConnectionLayer.LineEnd(kind: c.kind, tip: c.piece[c.piece.count - 1], from: c.piece[c.piece.count - 2]),
                style: c.style,
                width: c.width,
                opacity: 1
            )
        }
        let size = CGSize(width: 430, height: 130)
        let drawn = try WallpaperTests.render(
            Canvas { context, _ in ConnectionLayer.drawLines(lines, outside: cases.map(\.name), casing: palette.casing, in: context) },
            size: size
        )
        let whole = try Self.reference(lines, size: size)
        let expected = try Self.referenceCut(zip(cases, placements).map { c, placement in
            Self.expectedLine([c.piece], placement, kind: c.kind, style: c.style, width: c.width)
        }, frames: frames, size: size)
        // Inside each name, padded, nothing is drawn.
        for c in cases {
            let (xs, ys) = Self.pixels(inside: c.name.insetBy(dx: -padding, dy: -padding), drawn)
            let under = ys.flatMap { y in xs.filter { x in !Self.blank(whole.pixels.rgb(x, y)) } }
            let inside = ys.flatMap { y in xs.filter { x in !Self.blank(drawn.pixels.rgb(x, y)) } }
            #expect(!under.isEmpty && inside.isEmpty, "\(c.what): \(under.count) pixels under its name, \(inside.count) drawn there")
        }
        // Everywhere the lines are drawn as the test expects them: a moved
        // end at its place, and a line too short for its end as it is, its
        // end at its tip, cut by its name as the test cuts it.
        var differ: [String] = []
        for y in 0..<drawn.height {
            for x in 0..<drawn.width where Self.differs(drawn.pixels.rgb(x, y), expected.pixels.rgb(x, y)) {
                differ.append("(\(x), \(y)): \(drawn.pixels.rgb(x, y)), \(expected.pixels.rgb(x, y))")
            }
        }
        #expect(differ.isEmpty, "the lines differ from the test's own at \(differ.count) pixels: \(differ.prefix(6))")
    }

    @Test("an end whose line runs under two names is drawn at the nearest place between them where it clears both, even where its tip has only 0.8 points to lie in there, or 0.3, less than a step of half a point, or 0.15, less than a step of a fifth of a point")
    func endBetweenTwoNames() throws {
        let palette = Palette.standard
        let observed = EdgeStyle(Connection(id: "o", from: .app("a"), to: .host("h"), kind: .egress, evidence: .observed, label: ""), palette: palette)
        let lifted = observed.width * 1.4
        let padding = Self.padding
        // Two names, one above the other, across every line of a band,
        // their padded frames 15.4 points apart, 14.9 in the second band
        // and 14.75 in the third. A lifted arrowhead pointing up, with the
        // round cap of its line's casing 2.9 points ahead of its tip, and its
        // head with the head's casing 11.7 points behind it, fits between
        // them only with its tip within 0.8 points, 0.3 or 0.15 of the upper
        // frame's padding and that cap. The nearest place is the highest.
        var names: [CGRect] = []
        var lines: [ConnectionLayer.Line] = []
        let upperFrame = CGRect(x: 10, y: 30, width: 640, height: 14).insetBy(dx: -padding, dy: -padding)
        let nearest = upperFrame.maxY + Self.cap(lifted)
        for (band, (window, gap, apart)) in [(0.8, 15.4, 0.1), (0.3, 14.9, 0.1), (0.15, 14.75, 0.01)].enumerated() {
            let left = CGFloat(band) * 660
            let upper = CGRect(x: left + 10, y: 30, width: 640, height: 14)
            let lower = CGRect(x: left + 10, y: upper.maxY + padding * 2 + Self.cap(lifted) + CGFloat(window) + (6 + lifted * 1.5) + 1.5, width: 640, height: 14)
            let top = upper.maxY + padding, bottom = lower.minY - padding
            #expect(abs(bottom - top - gap) < 1e-9 && abs(bottom - (6 + lifted * 1.5) - 1.5 - nearest - window) < 1e-9, "the gap \(bottom - top)")
            names += [upper, lower]
            // Thirty-one lines rising from below both, through the lower
            // name, their tips under the upper one a tenth of a point apart,
            // from 40 to 43, or in the third band a hundredth, from 40 to
            // 40.3, so that where each tip lies against a step of a fifth of
            // a point comes round more than once.
            lines += (0...30).map { i in
                Self.straight(CGPoint(x: left + 20 + CGFloat(i) * 20, y: 200), CGPoint(x: left + 20 + CGFloat(i) * 20, y: 40 + CGFloat(i) * apart), .arrow, style: observed, width: lifted)
            }
        }
        let frames = names.map { $0.insetBy(dx: -padding, dy: -padding) }
        // The test's own search finds that place for every one, and renders
        // of the end alone say it is drawn in no name there, and in one a
        // point nearer its tip.
        for line in lines {
            let end = try #require(line.end)
            let piece = [[end.from, end.tip]]
            let placement = Self.placement(piece, kind: .arrow, width: lifted, names: names)
            if case .moved(0, let t) = placement {
                let found = Self.cut(piece[0], at: t).before[1]
                #expect(abs(found.y - nearest) < 0.001, "the tip at \(end.tip): the search found \(found), worked out \(nearest)")
            } else {
                Issue.record("the tip at \(end.tip): the search found \(placement)")
            }
            let renders = try Self.confirmed(piece, placement, kind: .arrow, style: observed, width: lifted, frames: frames, nearer: true)
            #expect(renders.isEmpty, "the tip at \(end.tip): \(renders)")
        }
        // Drawn, each line is the same line ended there with no names.
        let size = CGSize(width: 1980, height: 210)
        let drawn = try WallpaperTests.render(
            Canvas { context, _ in ConnectionLayer.drawLines(lines, outside: names, casing: palette.casing, in: context) },
            size: size
        )
        let whole = try Self.reference(lines, size: size)
        let expected = try Self.reference(lines.map { line in
            let from = line.end?.from ?? .zero
            return Self.straight(from, CGPoint(x: from.x, y: nearest), .arrow, style: observed, width: lifted)
        }, size: size)
        Self.expectCut(drawn, whole, knockouts: names, outside: expected)
    }

    @Test("among names, a line with a point that is not a finite number, or one too long to walk back along a tenth of a point at a time, is left as it is, and is drawn without stopping the app")
    func linesLeftAsTheyAre() throws {
        let palette = Palette.standard
        let observed = EdgeStyle(Connection(id: "o", from: .app("a"), to: .host("h"), kind: .egress, evidence: .observed, label: ""), palette: palette)
        let name = CGRect(x: -20, y: 30, width: 40, height: 20)
        let tip = CGPoint(x: 0, y: 40)
        // A curve rising to a tip under the name.
        let curve = { (control: CGPoint) -> ConnectionLayer.Line in
            var path = Path()
            path.move(to: CGPoint(x: 0, y: 150))
            path.addCurve(to: tip, control1: control, control2: CGPoint(x: 0, y: 70))
            return ConnectionLayer.Line(path: path, end: ConnectionLayer.LineEnd(kind: .arrow, tip: tip, from: CGPoint(x: 0, y: 70)), style: observed, width: observed.width, opacity: 1)
        }
        // With every point finite, its end is moved out from under the name.
        #expect(ConnectionLayer.placed(curve(CGPoint(x: 0, y: 110)), among: [name]).end?.tip != tip)
        // Straight, 600,000 points long: more than the walk takes steps for.
        let long = Self.straight(CGPoint(x: 0, y: 600_040), tip, .arrow, style: observed, width: observed.width)
        #expect(600_000 / ConnectionLayer.placementStep > CGFloat(ConnectionLayer.placementSteps))
        let lines = [CGPoint(x: CGFloat.nan, y: 110), CGPoint(x: CGFloat.infinity, y: 110), CGPoint(x: 1e300, y: 110)].map(curve) + [long]
        for line in lines {
            let placed = ConnectionLayer.placed(line, among: [name])
            #expect(
                placed.end?.tip == line.end?.tip && placed.end?.from == line.end?.from && placed.path.description == line.path.description,
                "\(line.path.description): \(placed.path.description), its end at \(String(describing: placed.end?.tip))"
            )
        }
        _ = try WallpaperTests.render(
            Canvas { context, _ in ConnectionLayer.drawLines(lines, outside: [name], casing: palette.casing, in: context) },
            size: CGSize(width: 40, height: 60)
        )
    }

    @Test("the map's over tier cuts its lines where it is told to, its stale and refused ones included, draws an end it would cut where its line comes out from under the cut, and never cuts its labels")
    func overTierCuts() throws {
        // 700 high: the world, its panels the window's size, framed at
        // 0.096, below 0.095 times the map's unit, 700 / 740 (the lines draw
        // their labels above 0.1 times it, `ConnectionLayer`).
        let viewport = CGSize(width: 1100, height: 700)
        // wiki's line refused too: forge's, the fixture's one refused line,
        // runs 220 units from forge to its wall, too short at this scale to
        // come out from under its cross's knockout.
        var world = try Fixtures.world()
        let wiki = try #require(world.connections.firstIndex { $0.id == "b1" })
        world.connections[wiki].evidence = .denied
        let model = WorldModel(world: world)
        model.viewportChanged(to: viewport)
        let over = model.world.connections.filter { $0.crossesWall && model.filter.shows($0, focus: nil) }
        let room = CGRect(origin: .zero, size: viewport).insetBy(dx: 20, dy: 20)

        // At the opening camera, below 0.1 times the map's unit, the lines
        // draw without labels, so all the over tier draws is lines: a
        // knockout at the middle of every line, and around every refused
        // line's cross and one arrowhead.
        let far = model.camera
        #expect(far.scale * model.metrics.unit < 0.095, "scale \(far.scale)")
        var knockouts: [CGRect] = []
        var stale = 0, crosses = 0, arrows = 0
        for connection in over {
            guard let route = model.routes[connection.id],
                  let tip = Self.drawn(model, connection, route, width: EdgeStyle(connection, palette: .standard).width, camera: far, viewport: viewport).end?.tip else { continue }
            let middle = far.screen(route.segments[route.segments.count / 2].point(at: 0.5), in: viewport)
            let knockout = CGRect(x: middle.x - 8, y: middle.y - 8, width: 16, height: 16)
            guard room.contains(knockout) else { continue }
            knockouts.append(knockout)
            if connection.isStale { stale += 1 }
            let end = CGRect(x: tip.x - 13, y: tip.y - 13, width: 26, height: 26)
            switch route.end {
            case .wall:
                knockouts.append(end)
                crosses += 1
            case .arrow where arrows == 0:
                knockouts.append(end)
                arrows += 1
            case .arrow:
                break
            }
        }
        #expect(knockouts.count >= 10)
        #expect(stale >= 1 && crosses >= 2 && arrows == 1, "stale \(stale), crosses \(crosses), arrows \(arrows)")
        let layer = { (camera: Camera, knockouts: [CGRect]) in
            ConnectionLayer(model: model, camera: camera, viewport: viewport, tier: .over, knockouts: knockouts)
        }
        // A line that starts or ends in a knockout, or just past one, shows
        // no cap beyond it (`endsUnderNames`): around each such end the two
        // may differ.
        var caps: [CGRect] = []
        for connection in over {
            let width = EdgeStyle(connection, palette: .standard).width
            guard let route = model.routes[connection.id], let first = route.segments.first,
                  let tip = Self.drawn(model, connection, route, width: width, camera: far, viewport: viewport).end?.tip else { continue }
            let reach = (width + 3) / 2 + 1
            for end in [far.screen(first.start, in: viewport), tip]
            where knockouts.contains(where: { $0.insetBy(dx: -Self.padding - reach, dy: -Self.padding - reach).contains(end) }) {
                caps.append(CGRect(x: end.x - reach, y: end.y - reach, width: reach * 2, height: reach * 2))
            }
        }
        // Each end whose line runs under a knockout at its end is drawn
        // where the test finds its line comes out from under it, from
        // renders of the end alone, or at its tip where it cannot be there,
        // as is any other: every line drawn by the test that way, with no
        // knockouts, is the layer outside them, and, cut as the test cuts
        // it, the layer everywhere. The cross and the arrowhead the
        // knockouts cover are among them.
        var expected: [ConnectionLayer.Line] = []
        var placed: [String: Placement] = [:]
        let padded = knockouts.map { $0.insetBy(dx: -Self.padding, dy: -Self.padding) }
        for line in Self.routeLines(model, camera: far, viewport: viewport) {
            let placement = Self.placement(line.pieces, kind: line.kind, width: line.width, names: knockouts, head: line.head)
            let renders = try Self.confirmed(line.pieces, placement, kind: line.kind, style: line.style, width: line.width, frames: padded, head: line.head)
            #expect(renders.isEmpty, "\(line.id), \(placement): \(renders)")
            if placement != .kept { placed[line.id] = placement }
            expected.append(Self.expectedLine(line.pieces, placement, kind: line.kind, style: line.style, width: line.width, opacity: line.opacity, head: line.head))
        }
        // Every cross and arrowhead under a knockout is moved out from
        // under it, but forge's cross: it is drawn at its tip, cut.
        let moved = placed.values.filter { if case .moved = $0 { true } else { false } }.count
        #expect(placed["e5"] == .atTip(.short), "\(String(describing: placed["e5"]))")
        #expect(moved >= crosses + arrows - 1, "ends moved out from under the knockouts: \(placed)")
        let layered = try WallpaperTests.render(layer(far, knockouts), size: viewport)
        Self.expectCut(
            layered,
            try WallpaperTests.render(layer(far, []), size: viewport),
            knockouts: knockouts,
            beyond: caps,
            outside: try Self.reference(expected, size: viewport)
        )
        let byTest = try Self.referenceCut(expected, frames: padded, size: viewport)
        var differ: [String] = []
        for y in 0..<layered.height {
            for x in 0..<layered.width where Self.differs(layered.pixels.rgb(x, y), byTest.pixels.rgb(x, y)) {
                differ.append("(\(x), \(y)): \(layered.pixels.rgb(x, y)), \(byTest.pixels.rgb(x, y))")
            }
        }
        #expect(differ.isEmpty, "the layer differs from the lines as the test cuts them at \(differ.count) pixels: \(differ.prefix(6))")

        // Nearer, the labels are drawn: a knockout over the start of each
        // label that stands alone beside its host leaves the label whole.
        var labelled: [String: [Route]] = [:]
        for connection in model.world.connections where model.filter.shows(connection, focus: nil) {
            guard let route = model.routes[connection.id] else { continue }
            labelled["\(route.labelPoint.x),\(route.labelPoint.y)", default: []].append(route)
        }
        let lone = labelled.values.compactMap { $0.count == 1 && $0[0].labelPlacement == .leading ? $0[0].labelPoint : nil }
        let spread = lone.reduce(CGRect.null) { $0.union(CGRect(origin: $1, size: .zero)) }
        // Pinched in to 0.12 about the middle of the screen, and dragged
        // until the labels' middle lies there.
        let middle = CGPoint(x: viewport.width / 2, y: viewport.height / 2)
        model.magnifyChanged(0.12 / model.camera.scale, at: middle)
        model.magnifyEnded()
        let drag = CGSize(width: (model.camera.center.x - spread.midX) * model.camera.scale, height: (model.camera.center.y - spread.midY) * model.camera.scale)
        model.panChanged(drag)
        model.panEnded(drag, predicted: drag)
        let near = model.camera
        #expect(abs(near.scale - 0.12) < 1e-9 && hypot(near.center.x - spread.midX, near.center.y - spread.midY) < 1e-6, "camera \(near)")
        let alone = lone.map { near.screen($0, in: viewport) }.filter { room.contains($0) }
        #expect(alone.count >= 4)
        let overLabels = alone.map { CGRect(x: $0.x - 20, y: $0.y - 15, width: 60, height: 30) }
        let cut = try WallpaperTests.render(layer(near, overLabels), size: viewport)
        let whole = try WallpaperTests.render(layer(near, []), size: viewport)
        for point in alone {
            // Three points into the chip, on its middle: its own ground.
            let x = Int((point.x + 3) * 2), y = Int(point.y * 2)
            let (a, b) = (cut.pixels.rgb(x, y), whole.pixels.rgb(x, y))
            #expect(max(a.0, a.1, a.2) < 0.5, "the label at \(point) was cut: \(a)")
            #expect(!Self.differs(a, b), "the label at \(point) differs: \(a), \(b)")
        }
    }

    @Test("a line's label is drawn over the lines it crosses, outside any name too")
    func labelsOverLines() throws {
        let viewport = Self.iPad
        let model = WorldModel(world: try Fixtures.world())
        model.layoutChanged(compact: false)
        model.viewportChanged(to: viewport)
        model.filter = .boundary
        let camera = model.camera
        // The app's opening camera on the iPad, where the labels are drawn
        // (above 0.1 times the map's unit, 1032 / 740) and lines run under
        // some of them: a label on its own line stands over it.
        #expect(ConnectionLayer.drawsLabels(at: camera.scale, unit: model.metrics.unit), "\(camera.scale)")
        let layer = { (knockouts: [CGRect]) in
            ConnectionLayer(model: model, camera: camera, viewport: viewport, tier: .over, knockouts: knockouts)
        }
        // A name over the whole layer cuts every line and leaves the labels.
        let labels = try WallpaperTests.render(layer([CGRect(origin: .zero, size: viewport)]), size: viewport)
        let both = try WallpaperTests.render(layer([]), size: viewport)

        // The chips, short of their edges and outlines by 1.5 points: inside
        // them, a line under a chip shows only through the chip's own
        // translucency, as the white does.
        let (width, height) = (both.width, both.height)
        var chip = [Bool](repeating: false, count: width * height)
        for y in 0..<height {
            for x in 0..<width {
                let c = labels.pixels.rgb(x, y)
                chip[y * width + x] = min(c.0, c.1, c.2) < 0.995
            }
        }
        let inside = Self.eroded(chip, width: width, height: height, by: 3)
        let through = 1 - Palette.chipOpacity
        var under = 0, over = 0
        var first: [String] = []
        for y in 0..<height {
            for x in 0..<width where inside[y * width + x] {
                let (a, b) = (both.pixels.rgb(x, y), labels.pixels.rgb(x, y))
                let d = max(abs(a.0 - b.0), abs(a.1 - b.1), abs(a.2 - b.2))
                if d > 3.0 / 255 { under += 1 }
                if d > through + 3.0 / 255 {
                    over += 1
                    if first.count < 6 { first.append("(\(x), \(y)): \(a), \(b)") }
                }
            }
        }
        #expect(under > 100, "lines pass under the chips at \(under) pixels")
        #expect(over == 0, "a line is drawn over a chip at \(over) pixels: \(first)")
    }

    // MARK: - Collected

    enum Level: String, CaseIterable {
        /// The whole world on the iPad, pinched out from the opening camera
        /// to `markersScale`: every app a marker with its name inside it.
        /// No group of the fixture has a row under another, so the first
        /// thing under each marker is its group's frame border, and no
        /// name is drawn under a marker (`MarkerNamePlace`).
        case markers
        /// One instance framed, then pinched out to `glancesScale`: every
        /// app a glance, its name on a band.
        case glances
        /// One instance framed: every app a still frame, its name on a tag.
        case frames
        /// atlas's home and the two cells under it, centred between them
        /// at the scale apps turn full at (`MapLevels.full`): their apps
        /// full panels, each name on its title bar.
        case panels
    }

    /// The iPad the map was checked on, in points.
    static let iPad = CGSize(width: 1032, height: 1376)

    /// The scale the iPad's whole world is pinched out to for markers. On
    /// the iPad, its panels the screen's size, 1032 × 1376, an app is a
    /// glance from 90 / 1032 = 0.0872, where it is drawn 90 points wide
    /// (`MapLevels.glanceWidth`; it is drawn 84 points tall,
    /// `MapLevels.glanceLeastHeight`, from 0.061), up to a still frame's
    /// 0.15, so a marker below 0.0872; a marker's name may be under it from
    /// 16 / 268.3 = 0.0596, where the gap between cells, 0.26 of 1032 units,
    /// is drawn 16 points, where the room under it holds it
    /// (`MarkerNamePlace`). 0.075 is inside both, and inside the camera's
    /// zoom-out limit there, 0.0552.
    static let markersScale: CGFloat = 0.075

    /// The scale the iPad's atlas is pinched out to for glances: between
    /// 0.0872, where an app is drawn a glance's least width, and 0.15,
    /// where it turns a still frame (see `markersScale`).
    static let glancesScale: CGFloat = 0.13

    /// The iPad's opening camera pinched about the screen's middle to
    /// `scale`.
    static func pinchToMarkers(_ model: WorldModel, scale: CGFloat = markersScale) {
        model.magnifyChanged(scale / model.camera.scale, at: CGPoint(x: iPad.width / 2, y: iPad.height / 2))
        model.magnifyEnded()
    }

    /// Something the map writes that is a name, and where the test expects
    /// it: from the world's geometry and each name's own layout, never from
    /// the frames the map collects.
    struct Name {
        let what: String
        /// Whether the map must draw it: it is wholly on screen.
        let required: Bool
        /// Whether it yields to a line's end: a gate's label does, no
        /// other name.
        var yields = false
        let matches: (CGRect) -> Bool
    }

    /// Takes what the map collects, as the over tier is given it.
    final class Seen {
        /// The names' frames, of each kind.
        var frames = MapNames.Frames()
        /// Every name's frame, the gates' labels last.
        var names: [CGRect] { frames.hard + frames.yielding }

        func record(_ frames: MapNames.Frames) -> Color {
            self.frames = frames
            return .clear
        }
    }

    @Test("the over tier is given the frame of every name the map draws, of its kind, and nothing else, and draws nothing inside one but a line's end in a gate's label", arguments: Level.allCases)
    func namesCollected(_ level: Level) throws {
        let viewport = Self.iPad
        // Without the lines' labels: they are drawn over everything, names
        // included (`overTierCuts`, `labelsOverLines`). Inside a name the
        // over tier is to draw nothing at all but a line's end inside a
        // gate's label. And with borealis's tunnel stale, so that atlas
        // alone has a tunnel the operator uses: borealis's IN gate says
        // only "IN".
        var world = try Fixtures.world()
        for i in world.connections.indices { world.connections[i].label = "" }
        let tunnel = try #require(world.connections.firstIndex { $0.id == "b4" })
        world.connections[tunnel].isStale = true
        let model = WorldModel(world: world)
        model.layoutChanged(compact: false)
        model.viewportChanged(to: viewport)
        #expect(model.tunnelled == ["atlas"])
        switch level {
        case .markers: Self.pinchToMarkers(model)
        case .glances:
            model.show(.instance("atlas"))
            model.magnifyChanged(Self.glancesScale / model.camera.scale, at: CGPoint(x: viewport.width / 2, y: viewport.height / 2))
            model.magnifyEnded()
            try #require(abs(model.camera.scale - Self.glancesScale) < 1e-9, "at \(model.camera.scale)")
        case .frames:
            // atlas's view on the iPad lies between a still frame's scale
            // and a full panel's.
            model.show(.instance("atlas"))
            try #require(model.camera.scale >= MapLevels.still && model.camera.scale < MapLevels.full, "at \(model.camera.scale)")
        case .panels:
            // home's view on the iPad is drawn short of full: the group is
            // centred across at the scale its apps turn full, where it is
            // still wholly on screen, and down on the street between atlas's
            // rows, so web and api, shop's first two apps, under it, are
            // too. A panel is the screen's size, so at 0.4 home alone leaves
            // its two title bars and its header the only names wholly on
            // screen; home, the 0.06u between it and shop and shop are 3226
            // units tall, 1290 points, inside the iPad's 1376.
            let home = try #require(model.geometry.groups["atlas/home"]).frame
            let shop = try #require(model.geometry.groups["atlas/shop"]).frame
            try RenderHarness.put(model, at: CGPoint(x: home.midX, y: (home.maxY + shop.minY) / 2), scale: MapLevels.full)
            let screen = CGRect(origin: .zero, size: viewport)
            try #require(screen.contains(model.camera.screen(home, in: viewport)))
            for app in ["atlas/shop/web", "atlas/shop/api"] {
                try #require(screen.contains(model.camera.screen(try #require(model.geometry.apps[app]), in: viewport)), "\(app)")
            }
        }
        let camera = model.camera
        let screen = CGRect(origin: .zero, size: viewport)

        // With only the lines that cross a wall shown, every line is in the
        // over tier; with none, the map is the same but for them.
        let seen = Seen()
        model.filter = .boundary
        let drawn = try WallpaperTests.render(
            WorldViewport(model: model, wallpapers: []).overMapNames { seen.record($0) },
            size: viewport
        )
        model.filter = .off
        let bare = try WallpaperTests.render(WorldViewport(model: model, wallpapers: []), size: viewport)

        var expected: [Name] = []
        var levels: Set<String> = []
        for app in model.appOrder {
            guard let world = model.geometry.apps[app.id] else { continue }
            let rect = camera.screen(world, in: viewport)
            let required = screen.contains(rect)
            switch AppLevel(scale: camera.scale, drawn: rect.size, screenWidth: viewport.width) {
            case .marker:
                if required { levels.insert("marker") }
                // What stands under the marker first: no group of the
                // fixture has a row under another, no panel of its group
                // stands under it, so its group's frame border does, 0.06 of
                // 1032 units under its foot, drawn 4.6 points at 0.075.
                let group = try #require(model.index.groupOfApp[app.id].flatMap { model.geometry.groups[$0] }).frame
                #expect(!model.geometry.apps.values.contains { $0 != world && group.contains($0) && $0.minY >= world.maxY }, "\(app.id)")
                let below = (group.maxY - world.maxY) * camera.scale
                switch MarkerNamePlace(cellGap: model.metrics.cellGap * camera.scale, marker: rect.size, below: below) {
                case .under:
                    // Centred under the marker, its foot 14 points below
                    // the marker's.
                    expected.append(Name(what: "\(app.id)'s marker name", required: required) { k in
                        abs(k.midX - rect.midX) < 0.5 && abs(k.maxY - (rect.maxY + 14)) < 0.5 && (8...16).contains(k.height) && k.width > 8
                    })
                case .inside:
                    // Centred on the marker, no wider than it less 2 points
                    // a side.
                    expected.append(Name(what: "\(app.id)'s marker name", required: required) { k in
                        abs(k.midX - rect.midX) < 0.5 && abs(k.midY - rect.midY) < 0.5 && (8...16).contains(k.height)
                            && k.width > 8 && k.width <= rect.width - 4 + 0.5
                    })
                case .none:
                    // A marker this small has no name.
                    continue
                }
            case .glance:
                if required { levels.insert("glance") }
                // The dot and the name, from the band's leading edge,
                // centred down it: not the band, which in this world is
                // always wider.
                let band = CGRect(x: rect.minX + 10, y: rect.minY + 10, width: rect.width - 20, height: 20)
                expected.append(Name(what: "\(app.id)'s name", required: required) { k in
                    abs(k.minX - band.minX) < 0.5 && abs(k.midY - band.midY) < 0.5
                        && (13...20).contains(k.height) && k.width > 20 && k.width < band.width - 1
                })
            case .still:
                if required { levels.insert("still") }
                // The name tag: a chip 20 points tall, 6 points in from the
                // frame's top left, no wider than the frame less 6 points a
                // side.
                expected.append(Name(what: "\(app.id)'s name tag", required: required) { k in
                    abs(k.minX - (rect.minX + 6)) < 0.5 && abs(k.minY - (rect.minY + 6)) < 0.5 && abs(k.height - 20) < 0.5
                        && k.width > 20 && k.width <= rect.width - 12 + 0.5
                })
            case .full:
                if required { levels.insert("full") }
                let bar = CGRect(x: rect.minX, y: rect.minY, width: rect.width, height: AppPanel.titleBarHeight)
                expected.append(Name(what: "\(app.id)'s title bar", required: required) { Self.same($0, bar) })
            }
        }
        for group in model.groupOrder {
            guard let frame = model.geometry.groups[group.id] else { continue }
            let header = camera.screen(frame.header, in: viewport)
            // Drawn only where the band and the group are drawn large
            // enough (`GroupHeader.shown`).
            guard GroupHeader.shown(band: header.height, frameWidth: camera.screen(frame.frame, in: viewport).width) else { continue }
            let unit = model.metrics.unit
            let size = min(max(54 * unit * camera.scale, 11), 22)
            let inset = min(max(60 * unit * camera.scale, 6), 24)
            // What is written on the band, from its leading inset, centred
            // across it and down it: not the band, which in this world is
            // always wider.
            expected.append(Name(what: "\(group.id)'s header", required: screen.contains(header)) { k in
                abs(k.minX - (header.minX + inset)) < 0.5 && abs(k.midY - header.midY) < 0.5
                    && k.height >= size && k.height <= max(header.height, size + 10) && k.width > size && k.width < header.width - 2 * inset - 1
            })
        }
        let visible = CGRect(x: 8, y: 0, width: viewport.width - 16, height: viewport.height)
        for instance in model.world.instances {
            guard let territory = model.geometry.territories[instance.id] else { continue }
            let rect = camera.screen(territory.header, in: viewport)
            let size = TerritoryLabel.size(at: camera.scale, unit: model.metrics.unit)
            let height = max(rect.height, size + 12)
            let inset = FarCastSheet.rowInset(scale: camera.scale, side: model.metrics.territoryInset.side)
            let band = TerritoryLabel.band(rect.insetBy(dx: inset, dy: 0), within: visible)
            // The chip, at its band's leading edge, centred down it: not the
            // band, which in this world is always wider and taller.
            expected.append(Name(what: "\(instance.id)'s label", required: screen.contains(rect)) { k in
                abs(k.minX - band.minX) < 0.5 && abs(k.midY - (rect.maxY - height / 2)) < 0.5
                    && k.height >= size && k.height < height - 1 && k.width < band.width - 1
            })
            // Its FarCast button, at the band's right end, centred down the
            // row, as tall as the chip at least.
            expected.append(Name(what: "\(instance.id)'s FarCast button", required: screen.contains(rect)) { k in
                abs(k.maxX - band.maxX) < 0.5 && abs(k.midY - (rect.maxY - height / 2)) < 0.5
                    && k.height >= size && k.height < height - 1 && k.width < band.width - 1
            })
        }
        // An instance with no applications: its room's note, centred in
        // the room. The fixture has none.
        for instance in model.world.instances {
            guard let room = model.geometry.rooms[instance.id] else { continue }
            let rect = camera.screen(room, in: viewport)
            expected.append(Name(what: "\(instance.id)'s room's note", required: false) { k in
                abs(k.midX - rect.midX) < 0.5 && abs(k.midY - rect.midY) < 0.5 && (13...20).contains(k.height)
            })
        }
        // Each instance's gates' labels, on their chips beside its wall, as
        // `gateChips` works them out from the world and their own text:
        // names that yield to a line's end.
        let chips = try Self.gateChips(model, camera: camera, viewport: viewport)
        #expect(Set(chips.map(\.text)) == ["IN · your tunnel to FatLine", "IN", "OUT · FatLine egress"])
        for chip in chips {
            expected.append(Name(what: chip.what, required: screen.contains(chip.rect), yields: true) { Self.sameChip($0, chip.rect) })
        }

        // Every app's panel is the same size, so every one wholly on screen
        // is at the same level.
        switch level {
        case .markers: #expect(levels == ["marker"])
        case .glances: #expect(levels == ["glance"])
        case .frames: #expect(levels == ["still"])
        case .panels: #expect(levels == ["full"])
        }
        let required = expected.filter(\.required)
        if level == .markers {
            #expect(required.count == expected.count, "\(required.count) of \(expected.count) names wholly on screen")
        } else {
            #expect(required.count >= 4, "\(required.count) names wholly on screen")
        }

        var matched = Array(repeating: 0, count: expected.count)
        var strays: [CGRect] = []
        var kinds: [String] = []
        for (knockout, yields) in seen.frames.hard.map({ ($0, false) }) + seen.frames.yielding.map({ ($0, true) }) {
            let hits = expected.indices.filter { expected[$0].matches(knockout) }
            if hits.isEmpty { strays.append(knockout) }
            for i in hits {
                matched[i] += 1
                if expected[i].yields != yields { kinds.append("\(expected[i].what) \(yields ? "yields" : "does not yield") to a line's end") }
            }
        }
        #expect(strays.isEmpty, "frames no name accounts for: \(strays)")
        #expect(kinds.isEmpty, "names of the wrong kind: \(kinds)")
        for (i, name) in expected.enumerated() {
            #expect(matched[i] <= 1, "\(name.what): \(matched[i]) frames")
            if name.required {
                #expect(matched[i] == 1, "\(name.what) is not among the knockouts")
            }
        }

        // Inside every name the over tier drew nothing: the map there is the
        // map with no line shown. Inside a gate's label, only a line's end
        // may be drawn.
        let differ = Self.drawnInside(seen, drawn, bare, ends: Self.overEnds(model, camera: camera, viewport: viewport))
        #expect(differ.isEmpty, "the over tier drew inside names: \(differ)")

        // Each chip is filled, in the palette's chip, in its room beside its
        // text, drawn on its own and on the map: not open map. Its ends are
        // round, so its corners are open map.
        let whole = chips.filter { screen.contains($0.rect) }
        let samples = try Self.chipColour(whole, model: model, camera: camera, viewport: viewport, map: bare)
        #expect(samples.filled == samples.sampled, "\(samples.filled) of \(samples.sampled) points on chips")
        #expect(samples.onMap == samples.sampled, "\(samples.onMap) of \(samples.sampled) points on chips on the map")
        #expect(samples.open == samples.corners, "\(samples.corners - samples.open) of \(samples.corners) corners of chips are filled")
        if level == .markers {
            #expect(samples.sampled >= 8, "points sampled on chips: \(samples.sampled)")
            #expect(samples.corners >= 16, "corners sampled on chips: \(samples.corners)")
        }
        // Each chip says its gate's text, in the observed colour: the same,
        // pixel for pixel, as the test's own chip around that text.
        let unlike = try Self.chipText(whole, model: model, camera: camera, viewport: viewport)
        #expect(unlike.isEmpty, "chips that do not say their text: \(unlike)")

        // Lines cross a gate's label at the markers' and the glances'
        // cameras, so the frames were given to the lines that cross them, in
        // the lines' own coordinates. The lines that cross a wall keep off
        // the panels and, as drawn at the atlas view's scale, off the
        // groups' names (`LinePlanner`); a marker's name lies inside it.
        func crosses(_ connection: Connection, _ frames: [CGRect]) -> Bool {
            guard let route = model.routes[connection.id] else { return false }
            return route.segments.contains { segment in
                stride(from: 0.0, through: 1.0, by: 0.005).contains { t in
                    let p = camera.screen(segment.point(at: t), in: viewport)
                    return frames.contains { $0.insetBy(dx: 1, dy: 1).contains(p) }
                }
            }
        }
        let crossing = model.world.connections.filter { $0.crossesWall && crosses($0, seen.names) }
        switch level {
        // With the whole world pinched out to markers, every name of an app
        // lies inside its marker and the lines that cross a wall run beside
        // the markers, in the gaps and the streets: the tunnel to borealis,
        // climbing from This Mac, runs through borealis's IN gate's label,
        // which says only "IN" here, the tunnel being stale, and a line's
        // end yields to; it passes under no other name, and no other line
        // crosses one.
        case .markers:
            #expect(crossing.map(\.id) == ["b4"], "lines crossing a name: \(crossing.map(\.id))")
            #expect(!crossing.contains { crosses($0, seen.frames.hard) }, "lines crossing a name that does not yield: \(crossing.map(\.id))")
        // With atlas pinched out to a glance's scale, the tunnel to
        // borealis, curving down from This Mac, passes left of and under
        // borealis's IN gate's label, which says only "IN" here, and enters
        // the wall below it: the label, a fixed size on screen, takes less
        // of the world there than at the markers' scale. No line crosses a
        // name.
        case .glances:
            #expect(crossing.isEmpty, "lines crossing a name: \(crossing.map(\.id))")
        // With atlas framed, the same tunnel passes beside that label, and
        // under no name; with a group's panels drawn full, no line crosses
        // a name, nor a gate's label, drawn far smaller than the gap above
        // its band's highest line. Here the frames are checked by where
        // they are, and what is drawn inside them, against the map with no
        // line shown.
        case .frames, .panels: #expect(crossing.isEmpty, "lines crossing a name: \(crossing.map(\.id))")
        }
        var lines = 0
        for y in 0..<drawn.height where y % 4 == 0 {
            for x in 0..<drawn.width where x % 4 == 0 && Self.differs(drawn.pixels.rgb(x, y), bare.pixels.rgb(x, y)) {
                lines += 1
            }
        }
        #expect(lines > 100, "the lines are drawn outside the names")
    }

    @Test("the lines under the panels are not cut: they show under the names they cross")
    func underTierWhole() throws {
        let viewport = Self.iPad
        // At the markers camera a name lies under a marker only where the
        // room under it holds it, and no line runs level there
        // (`MarkerNamePlace`); in the fixture no group has a row under
        // another, and no line passes under a name of an app. So a copy of
        // the world lays out two groups down a column, home with notes over
        // an empty cell over photos, and lab with renderer under wiki, where
        // notes's and wiki's names are under their markers, and gives each
        // lower app a line up to the upper one, which rises into its name.
        var world = try Fixtures.world()
        world.connections.append(Connection(id: "z1", from: .app("atlas/home/photos"), to: .app("atlas/home/notes"), kind: .appToApp, evidence: .observed, label: ""))
        world.connections.append(Connection(id: "z2", from: .app("borealis/lab/renderer"), to: .app("borealis/lab/wiki"), kind: .appToApp, evidence: .observed, label: ""))
        let suite = "farsight.tests.\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let store = ArrangementStore(defaults: defaults)
        var arrangement = Arrangement.standard(for: world)
        arrangement.groupOrigins["atlas/home"] = Arrangement.Cell(col: 0, row: 0)
        arrangement.appOffsets["atlas/home/notes"] = Arrangement.Cell(col: 0, row: 0)
        arrangement.appOffsets["atlas/home/photos"] = Arrangement.Cell(col: 0, row: 2)
        arrangement.groupOrigins["atlas/dev"] = Arrangement.Cell(col: 1, row: 0)
        arrangement.groupOrigins["atlas/shop"] = Arrangement.Cell(col: 0, row: 3)
        arrangement.appOffsets["borealis/lab/renderer"] = Arrangement.Cell(col: 0, row: 1)
        store.save(arrangement)
        let model = WorldModel(world: world, store: store)
        try #require(model.arrangement == arrangement, "the layout is refused")
        model.layoutChanged(compact: false)
        model.viewportChanged(to: viewport)
        Self.pinchToMarkers(model)
        // Focused, an app none of whose lines is shown lifts none of those
        // shown, the lines inside the walls: every one dims and stays under
        // the panels, with no label, and the over tier draws nothing.
        model.focus = "atlas/dev/forge"
        #expect(!model.world.connections.contains { !$0.crossesWall && model.routes[$0.id] != nil && ($0.from.appID == "atlas/dev/forge" || $0.to.appID == "atlas/dev/forge") })
        let camera = model.camera
        let seen = Seen()
        model.filter = .inside
        let drawn = try WallpaperTests.render(
            WorldViewport(model: model, wallpapers: []).overMapNames { seen.record($0) },
            size: viewport
        )
        model.filter = .off
        let bare = try WallpaperTests.render(WorldViewport(model: model, wallpapers: []), size: viewport)
        // notes's and wiki's names are under their markers.
        for id in ["atlas/home/notes", "borealis/lab/wiki"] {
            let marker = camera.screen(try #require(model.geometry.apps[id]), in: viewport)
            #expect(seen.frames.hard.contains { abs($0.midX - marker.midX) < 0.5 && abs($0.maxY - (marker.maxY + 14)) < 0.5 }, "\(id)")
        }

        // Every name over the under tier that a line passes through, and in
        // how many of them it shows between the letters. Not the gates'
        // labels: they lie under the under tier, so its lines always show in
        // them.
        var crossed: [String] = []
        var shown = 0
        for name in seen.frames.hard {
            let through = model.world.connections.filter { connection in
                guard !connection.crossesWall, let route = model.routes[connection.id] else { return false }
                return route.segments.contains { segment in
                    stride(from: 0.0, through: 1.0, by: 0.005).contains { t in
                        name.insetBy(dx: 1, dy: 1).contains(camera.screen(segment.point(at: t), in: viewport))
                    }
                }
            }
            guard !through.isEmpty else { continue }
            let (xs, ys) = Self.pixels(inside: name, drawn)
            var count = 0
            for y in ys {
                for x in xs where Self.differs(drawn.pixels.rgb(x, y), bare.pixels.rgb(x, y)) { count += 1 }
            }
            crossed.append("\(through.map(\.id)) through \(name): \(count) pixels")
            if count > 0 { shown += 1 }
        }
        #expect(shown >= 2, "the lines under the panels show in \(shown) of the names they cross: \(crossed)")
    }

    // MARK: - Ends on the map

    @Test("on the map, a lifted line that rises into a marker's name ends with its head whole just below the name, pointing up, in its colour inside its casing, and nothing of it is drawn in the name")
    func endBelowAMarkersName() throws {
        // No line in the fixture does this at the iPad's cameras
        // (`endsOnTheMap`): no group of the fixture has a row under another,
        // so the first thing under each marker is its group's frame border
        // and its name is never drawn under it (`MarkerNamePlace`). A copy
        // of the world gives photos a line up to notes, and home is laid out
        // down one column, notes, an empty cell and photos, with dev beside
        // notes and shop under home, so notes stands two rows directly above
        // photos inside its own group: the cell under notes is its group's
        // and empty, so nothing stands under notes for more than a cell, and
        // a line that rises into a marker runs no level stretch under it
        // (`MarkerNamePlace.Room`), so its name is under it. With photos focused and the map pinched out so
        // notes is a marker with its name under it, the line rises into
        // notes's name at the marker's bottom centre. On the iPad, its panels
        // the screen's size, 1032 × 1376, that is from 16 / 268.3 = 0.0596,
        // where the gap between cells is drawn 16 points, to 90 / 1032 =
        // 0.0872, where notes is drawn 90 points wide and turns a glance by
        // both its sides (`AppLevel`: it is drawn 84 points tall from
        // 0.061). Up the empty row its line is long
        // enough behind its head. The line ends at the marker's foot, a
        // twentieth of a point inside it, and the name's padded frame starts
        // there where the name is 12 points tall, as on the iPhone
        // simulator: whether the tip lies inside it turns on how the name's
        // frame falls on the screen's points, so the scale is the nearest to
        // the middle of that range, a thousandth at a time, where it does.
        // The lines' labels are blank: drawn over everything, one would lie
        // over the head.
        var world = try Fixtures.world()
        for i in world.connections.indices { world.connections[i].label = "" }
        let without = world
        world.connections.append(Connection(
            id: "z1", from: .app("atlas/home/photos"), to: .app("atlas/home/notes"),
            kind: .appToApp, evidence: .observed, label: ""
        ))
        let suite = "farsight.tests.\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let store = ArrangementStore(defaults: defaults)
        var arrangement = Arrangement.standard(for: world)
        arrangement.groupOrigins["atlas/home"] = Arrangement.Cell(col: 0, row: 0)
        arrangement.appOffsets["atlas/home/notes"] = Arrangement.Cell(col: 0, row: 0)
        arrangement.appOffsets["atlas/home/photos"] = Arrangement.Cell(col: 0, row: 2)
        arrangement.groupOrigins["atlas/dev"] = Arrangement.Cell(col: 1, row: 0)
        arrangement.groupOrigins["atlas/shop"] = Arrangement.Cell(col: 0, row: 3)
        store.save(arrangement)
        let make = { (world: World, scale: CGFloat) in
            let model = WorldModel(world: world, store: store)
            model.layoutChanged(compact: false)
            model.viewportChanged(to: Self.iPad)
            Self.pinchToMarkers(model, scale: scale)
            model.focus = "atlas/home/photos"
            return model
        }
        try #require(make(world, Self.markersScale).arrangement == arrangement, "the layout is refused")
        // notes's marker, and its name, centred under it, its foot 14
        // points below the marker's; and the line's tip inside the name.
        var candidate: (scale: CGFloat, model: WorldModel, seen: Seen, drawn: Drawn, line: RouteLine, marker: CGRect, name: CGRect)?
        let metrics = make(world, Self.markersScale).metrics
        let nameUnder = 16 / metrics.cellGap
        let glance = max(MapLevels.glanceWidth(screenWidth: Self.iPad.width) / metrics.panel.width, MapLevels.glanceLeastHeight / metrics.panel.height)
        let middle = ((nameUnder + glance) / 2 * 1000).rounded() / 1000
        search: for k in 0...20 {
            for scale in Set([middle + CGFloat(k) / 1000, middle - CGFloat(k) / 1000]).sorted() where scale > nameUnder && scale < glance {
                let model = make(world, scale)
                guard let notes = model.geometry.apps["atlas/home/notes"] else { continue }
                let marker = model.camera.screen(notes, in: Self.iPad)
                let seen = Seen()
                let drawn = try WallpaperTests.render(WorldViewport(model: model, wallpapers: []).overMapNames { seen.record($0) }, size: Self.iPad)
                guard let line = Self.routeLines(model, camera: model.camera, viewport: Self.iPad).first(where: { $0.id == "z1" }),
                      let name = seen.frames.hard.first(where: { abs($0.midX - marker.midX) < 0.5 && abs($0.maxY - (marker.maxY + 14)) < 0.5 }),
                      name.insetBy(dx: -Self.padding, dy: -Self.padding).contains(line.tip) else { continue }
                candidate = (scale, model, seen, drawn, line, marker, name)
                break search
            }
        }
        let (scale, model, seen, drawn, line, marker, name) = try #require(candidate, "no scale from \(nameUnder) to \(glance) where the line's tip lies in notes's name")
        let plain = make(without, scale)
        let camera = model.camera
        #expect(abs(camera.scale - scale) < 1e-9 && plain.camera == camera)
        // notes is a marker here, its name under it by the rule.
        let notes = try #require(model.geometry.apps["atlas/home/notes"])
        let notesMarker = camera.screen(notes, in: Self.iPad)
        #expect(AppLevel(scale: camera.scale, drawn: notesMarker.size, screenWidth: Self.iPad.width) == .marker)
        let room = try #require(model.nameRooms["atlas/home/notes"])
        #expect(MarkerNamePlace(cellGap: model.metrics.cellGap * camera.scale, marker: notesMarker.size, below: room.drawn(at: camera.scale)) == .under)
        // The same map without the line.
        let bare = try WallpaperTests.render(WorldViewport(model: plain, wallpapers: []), size: Self.iPad)
        let over = Self.routeLines(model, camera: camera, viewport: Self.iPad)
        let padded = name.insetBy(dx: -Self.padding, dy: -Self.padding)
        #expect(padded.contains(line.tip) && abs(line.tip.x - marker.midX) < 0.5, "the line's tip \(line.tip), the name \(name)")

        // Where the test finds the head clear of every name, and what
        // renders of the head alone say of that place.
        let frames = seen.frames.hard.map { $0.insetBy(dx: -Self.padding, dy: -Self.padding) }
        let placement = Self.placement(line.pieces, kind: line.kind, width: line.width, names: seen.frames.hard, head: line.head)
        let renders = try Self.confirmed(line.pieces, placement, kind: line.kind, style: line.style, width: line.width, frames: frames, head: line.head)
        #expect(renders.isEmpty, "renders of the head: \(renders)")
        #expect(!placement.atItsTip, "the test's own search: \(placement)")
        let expected = Self.expectedLine(line.pieces, placement, kind: line.kind, style: line.style, width: line.width, head: line.head)
        let end = try #require(expected.end)
        // Just below the name's padding, by the round cap of the line's
        // casing, at the marker's bottom centre, pointing up.
        let along = CGVector(dx: end.tip.x - end.from.x, dy: end.tip.y - end.from.y)
        #expect(abs(end.tip.y - (padded.maxY + Self.cap(line.width))) < 0.05 && abs(end.tip.x - marker.midX) < 0.5, "the head's tip \(end.tip), below \(padded)")
        #expect(along.dy < 0 && abs(along.dx) < -along.dy * 0.02, "the head points along \(along)")

        // The head in its colour inside its casing, where no other line lies.
        let others = (over + Self.routeLines(model, camera: camera, viewport: Self.iPad, over: false)).filter { $0.id != "z1" }
            .map(\.overLine)
        let gates = seen.frames.yielding.map { $0.insetBy(dx: -Self.padding, dy: -Self.padding) }
        let nearby = Self.near(others, end.tip)
        let found = try Self.endDrawn(end, width: line.width, colour: try Self.paint(line.style.color), path: Self.sampled(expected.path), on: drawn) { Self.covers(nearby, labels: gates, $0) }
        #expect(found.own > 20 && found.ring > 20, "\(found.own) and \(found.ring) pixels of the head checked")
        #expect(found.off.isEmpty, "the head below notes's name: \(found.off)")
        // As the test draws the line, cut at that place, by `drawCased` over
        // the map without it: around the head, its casing and the cap of its
        // line's casing, where no other line of either map lies, the same to
        // the pixel.
        let byTest = try WallpaperTests.render(WorldViewport(model: plain, wallpapers: []).overMapNames { _ in Self.drawExpected([expected]) }, size: Self.iPad)
        let plainLines = (Self.routeLines(plain, camera: camera, viewport: Self.iPad) + Self.routeLines(plain, camera: camera, viewport: Self.iPad, over: false)).map(\.overLine)
        let besides = Self.near(others + plainLines, end.tip)
        let reach = Self.endReach(end, width: line.width)
        let shaft = Self.sampled(expected.path)
        let box = CGRect(x: end.tip.x - 16, y: end.tip.y - 16, width: 32, height: 32)
        let around = Self.pixels(in: box, drawn) { p in
            (reach(p, 0) || Self.distance(p, shaft) <= Self.cap(line.width) + 0.75) && !Self.covers(besides, labels: gates, p)
        }
        let unlike = around.filter { Self.differs(drawn.pixels.rgb($0.x, $0.y), byTest.pixels.rgb($0.x, $0.y)) }
        #expect(around.count > 100 && unlike.isEmpty, "the head differs from the test's at \(unlike.count) of \(around.count) pixels: \(unlike.prefix(4))")

        // Inside the name's padded frame, nothing of the line: the map there
        // is the map without it.
        let (xs, ys) = Self.pixels(inside: padded, drawn)
        var differ = 0
        for y in ys {
            for x in xs where Self.differs(drawn.pixels.rgb(x, y), bare.pixels.rgb(x, y)) { differ += 1 }
        }
        #expect(xs.count * ys.count > 1000 && differ == 0, "the line is drawn inside notes's name at \(differ) of \(xs.count * ys.count) pixels")
    }

    /// The cameras the map is checked at, each with what becomes of the ends
    /// there in the fixture, its lines' labels blank. Every one is a camera
    /// the app itself reaches on its screen: the opening camera, a target
    /// shown, or a pinch about the middle of the screen, which the camera's
    /// bounds hold no further out than half the world's fit (`CameraBounds`),
    /// the world laid out at the screen's size: on the iPad 0.0552, on the
    /// iPhone upright 0.0476, in a Mac window of 1440 by 900 0.0567, and in
    /// the smallest Mac window 0.0276.
    enum Scene: String, CaseIterable, CustomTestStringConvertible {
        case padOpening, padGlanceAtlas, padGlanceBorealis, padPanelsHome, padPanelsLab, padPhotosFocused
        case phoneOpening, phoneSmall, phoneRendererFocusedSmall
        case macApiFocusedSmall, windowSmall

        var testDescription: String { rawValue }

        /// The screen: the iPad, the iPhone upright, a Mac window of 1440 by
        /// 900, or the smallest Mac window (`WorldScreen.minimumWindow`).
        var viewport: CGSize {
            switch self {
            case .phoneOpening, .phoneSmall, .phoneRendererFocusedSmall: CGSize(width: 393, height: 852)
            case .macApiFocusedSmall: CGSize(width: 1440, height: 900)
            case .windowSmall: WorldScreen.minimumWindow
            default: NameKnockoutTests.iPad
            }
        }
        /// Whether the HUD takes a narrow screen's insets, as on the iPhone
        /// upright; a Mac window keeps the regular ones, as the iPad does.
        var compact: Bool { viewport.width < 400 }
        var target: WorldModel.Target? {
            switch self {
            case .padGlanceAtlas: .instance("atlas")
            case .padGlanceBorealis: .instance("borealis")
            case .padPanelsHome: .group("atlas/home")
            case .padPanelsLab: .group("borealis/lab")
            case .padPhotosFocused: .app("atlas/home/photos")
            default: nil
            }
        }
        /// The scale the opening camera is pinched to, about the middle of
        /// the screen: on the iPhone, below its opening's (0.0953), where it
        /// stood at the reference size, 1.41 and 1.38 times the smallest;
        /// on the Mac, between its smallest (0.0567) and its opening's
        /// (0.113); in the smallest Mac window, 0.033, 1.19 times its
        /// smallest, between 0.0315 and 0.034, where photos's line to maps
        /// alone is crowded (`crowded`). Each lies a percent or more
        /// inside a range of scales where every end on screen is placed as
        /// at the scale itself, so no scene turns on how a name's frame
        /// falls on the screen's pixels. The smallest window pinched out as
        /// far as the camera goes is not a scene: there a line's end can lie
        /// in the margin round a name by how the name's text is laid out,
        /// which differs between platforms.
        var scale: CGFloat? {
            switch self {
            case .phoneSmall: 0.068
            case .phoneRendererFocusedSmall: 0.066
            case .macApiFocusedSmall: 0.07
            case .windowSmall: 0.033
            default: nil
            }
        }
        var focus: String? {
            switch self {
            case .padPhotosFocused: "atlas/home/photos"
            case .macApiFocusedSmall: "atlas/shop/api"
            case .phoneRendererFocusedSmall: "borealis/lab/renderer"
            default: nil
            }
        }
        /// The ends moved there: none. Every line that crosses a wall
        /// arrives at its app level, or round a bend in the gap beside it,
        /// and at no camera the app reaches in the fixture does an end's line
        /// run under a name itself at its end with a place clear of the
        /// names behind it, before it runs under another or turns more than
        /// 45 degrees. A moved end is checked on the map with a line of the
        /// test's own (`endBelowAMarkersName`).
        var moved: [String] { [] }
        /// The ends drawn at their tips, cut by the names, and why: none.
        /// The tunnels' and the keepers' lines run level in through their
        /// IN gates and end past the wall, in the side inset, where the map
        /// puts their tips on screen (`ConnectionLayer.arrivalEnd`): short
        /// of every group, and at least 1.5 points past the band. Down to
        /// the iPhone's and the Mac's pinched scenes their heads are drawn
        /// as with no name at all. Pinched to 0.068 on the iPhone and to
        /// 0.033 in the smallest Mac window, the only names on the map are
        /// the instances' labels and the gates': a group's header band,
        /// 0.14 of the screen's shorter side, is drawn 3.7 and 2.1 points
        /// tall, under the 9 a group's name needs (`GroupHeader.shown`),
        /// and a marker, 26.7 × 57.9 and 22.0 × 15.2 points, with the gap
        /// between cells drawn 6.9 and 3.9 points, carries no name
        /// (`MarkerNamePlace`). So no end at atlas's OUT wall, its hosts or
        /// the IN gates meets one.
        var atTip: [String: Why] { [:] }
        /// The ends, kept or at their tips, whose pixels other lines and
        /// their ends all but cover: in the smallest Mac window, pinched in
        /// to 0.033, where atlas's hosts stand a few points apart, 5 points
        /// from the wall, photos's to maps.
        var crowded: Set<String> {
            switch self {
            case .windowSmall: ["e2"]
            default: []
            }
        }
        /// Which lines are shown: all of them.
        var filter: ConnectionFilter { .all }
        /// How many of the over tier's ends are on screen. Where the panels
        /// fill the screen, the hosts the lines end at are off it, but the
        /// lines into the instance end 120 units inside its wall, beside
        /// its first group: with home's panels or lab's, the instance's two
        /// lines in are on screen; with photos focused, none is, and that
        /// scene checks only that. With atlas framed, its two lines in and
        /// forge's refused cross are: borealis stands an instance gap, the
        /// screen's shorter side, 1032 units, below atlas, off the screen at
        /// atlas's view; with borealis framed, its two lines in. With renderer focused on the iPhone, only its own line
        /// is in the over tier. A title bar met from above is checked with a
        /// line of the test's own (`endsUnderNames`).
        var ends: Int {
            switch self {
            case .padOpening, .phoneOpening: 12
            case .padGlanceAtlas: 3
            case .padGlanceBorealis: 2
            case .padPanelsHome, .padPanelsLab: 2
            case .padPhotosFocused: 0
            case .phoneSmall: 12
            case .phoneRendererFocusedSmall: 1
            case .macApiFocusedSmall: 3
            case .windowSmall: 12
            }
        }
    }

    @Test("at cameras the app reaches on the iPad, the iPhone and the Mac, standard ones and some smaller and larger, an end is moved only where its line runs under a name itself at its end and the test finds it can be, and is drawn whole where the test finds its line comes out from under the name; an end that reaches into a name but cannot be moved, only grazes one, or whose line passes only through the margin round one, is drawn at its tip, cut by the names as the test cuts it; and every other end is drawn as with no name at all", arguments: Scene.allCases)
    func endsOnTheMap(_ scene: Scene) throws {
        var world = try Fixtures.world()
        for i in world.connections.indices { world.connections[i].label = "" }
        let fixture = world
        let viewport = scene.viewport
        let make = { (filter: ConnectionFilter) in
            let model = WorldModel(world: fixture)
            model.layoutChanged(compact: scene.compact)
            model.viewportChanged(to: viewport)
            if let target = scene.target { model.show(target) }
            if let scale = scene.scale {
                model.magnifyChanged(scale / model.camera.scale, at: CGPoint(x: viewport.width / 2, y: viewport.height / 2))
                model.magnifyEnded()
            }
            model.focus = scene.focus
            model.filter = filter
            return model
        }
        let model = make(scene.filter), plain = make(.off)
        let camera = model.camera
        #expect(plain.camera == camera)
        if let scale = scene.scale { #expect(abs(camera.scale - scale) < 1e-9, "scale \(camera.scale)") }
        #expect(model.flight == nil)
        let seen = Seen()
        let drawn = try WallpaperTests.render(WorldViewport(model: model, wallpapers: []).overMapNames { seen.record($0) }, size: viewport)
        // The over tier given no name but the gates' labels, with the gates'
        // bands over its lines, over the same map with no lines.
        let bands = TerritoryLayer.bands(model.geometry, world: model.world, camera: camera, viewport: viewport)
        let reference = try WallpaperTests.render(
            WorldViewport(model: plain, wallpapers: []).overMapNames { names in
                ConnectionLayer(model: model, camera: camera, viewport: viewport, tier: .over, knockouts: [], yielding: names.yielding, bands: bands)
            },
            size: viewport
        )
        let frames = seen.frames.hard.map { $0.insetBy(dx: -Self.padding, dy: -Self.padding) }
        let gates = seen.frames.yielding.map { $0.insetBy(dx: -Self.padding, dy: -Self.padding) }
        let screen = CGRect(origin: .zero, size: viewport)

        // Where the test finds each end is to be drawn, and what renders of
        // the end alone say of that; those on screen are checked.
        let over = Self.routeLines(model, camera: camera, viewport: viewport)
        var placements: [String: Placement] = [:]
        for line in over {
            let placement = Self.placement(line.pieces, kind: line.kind, width: line.width, names: seen.frames.hard, head: line.head)
            placements[line.id] = placement
            let renders = try Self.confirmed(line.pieces, placement, kind: line.kind, style: line.style, width: line.width, frames: frames, head: line.head)
            #expect(renders.isEmpty, "\(line.id), \(placement): \(renders)")
        }
        let shown = Set(over.filter { screen.insetBy(dx: 16, dy: 16).contains($0.tip) }.map(\.id))
        #expect(shown.count == scene.ends, "\(shown.count) ends on screen")
        let moved = placements.filter { shown.contains($0.key) && !$0.value.atItsTip }.keys.sorted()
        #expect(moved == scene.moved, "ends moved: \(placements.filter { !$0.value.atItsTip })")
        var atTip: [String: Why] = [:]
        for (id, placement) in placements where shown.contains(id) {
            if case .atTip(let why) = placement { atTip[id] = why }
        }
        #expect(atTip == scene.atTip, "ends at their tips, cut: \(atTip)")

        // The over tier as the test expects it, over the same map with no
        // lines: every line drawn by `drawCased`, its end where the test
        // places it, cut by the names as the test cuts it, and the gates'
        // bands over the lines and under their ends.
        let expected = over.map { line in
            Self.expectedLine(line.pieces, placements[line.id] ?? .kept, kind: line.kind, style: line.style, width: line.width, opacity: line.opacity, head: line.head)
        }
        let cutByTest = try WallpaperTests.render(
            WorldViewport(model: plain, wallpapers: []).overMapNames { _ in Self.drawCut(expected, frames: frames, gates: gates, bands: bands) },
            size: viewport
        )

        // Every line as the map draws it, and as the reference does: where
        // another may lie over an end, the end is not checked there.
        let under = Self.routeLines(model, camera: camera, viewport: viewport, over: false)
        let underLines = under.map(\.overLine)
        var lines = underLines
        for (line, placed) in zip(over, expected) {
            lines.append(line.overLine)
            if !(placements[line.id]?.atItsTip ?? true) {
                lines.append(OverLine(id: line.id, width: line.width, path: Self.sampled(placed.path), end: placed.end ?? line.end))
            }
        }
        var movedChecked = 0, keptChecked = 0, cutChecked = 0
        for (line, placed) in zip(over, expected) where shown.contains(line.id) {
            let end = placed.end ?? line.end
            let others = Self.near(lines.filter { $0.id != line.id }, end.tip)
            let below = Self.near(underLines, end.tip)
            // Around the end, its casing and the round cap of its line's
            // casing, and the line just behind it, wherever no line under
            // the panels lies: as the test draws the over tier, every end
            // where the test places it, cut by the names as the test cuts
            // them.
            let reach = Self.endReach(end, width: line.width)
            let tail = Self.near([OverLine(id: line.id, width: line.width, path: Self.sampled(placed.path), end: end)], end.tip).first?.path ?? []
            let shaft = { (p: CGPoint) in Self.distance(p, tail) <= Self.cap(line.width) + 0.75 }
            let box = CGRect(x: end.tip.x - 16, y: end.tip.y - 16, width: 32, height: 32)
            let around = Self.pixels(in: box, drawn) { p in (reach(p, 0) || shaft(p)) && !Self.covers(below, labels: [], p) }
            let unlike = around.filter { Self.differs(drawn.pixels.rgb($0.x, $0.y), cutByTest.pixels.rgb($0.x, $0.y)) }
            #expect(around.count > 20, "\(line.id): \(around.count) pixels of its end at \(end.tip) checked")
            #expect(unlike.isEmpty, "\(line.id)'s end at \(end.tip) differs from the test's at \(unlike.count) of \(around.count) pixels: \(unlike.prefix(4))")
            // A point or more outside the names, and the caps of its line's
            // casing they leave out, whose edges are smoothed as the names'
            // are, where no other line lies: of the end at its tip, as the
            // map with no names draws it.
            let caps = Self.capsBeside(placed, frames: frames, gates: gates)
            let capsEdge = caps.strokedPath(StrokeStyle(lineWidth: 2))
            let open = around.filter { p in
                let at = CGPoint(x: (Double(p.x) + 0.5) / 2, y: (Double(p.y) + 0.5) / 2)
                return !frames.contains { $0.insetBy(dx: -1, dy: -1).contains(at) } && !caps.contains(at) && !capsEdge.contains(at) && !Self.covers(others, labels: gates, at)
            }
            switch placements[line.id] ?? .kept {
            case .kept:
                let unnamed = open.filter { Self.differs(drawn.pixels.rgb($0.x, $0.y), reference.pixels.rgb($0.x, $0.y)) }
                if scene.crowded.contains(line.id) {
                    // Other lines' ends lie over all but a few of its pixels:
                    // it is checked above, against the test's own over tier.
                    #expect(open.count <= 20, "\(line.id): \(open.count) pixels of its end at \(end.tip) clear of the names and the other lines: not crowded")
                } else {
                    #expect(open.count > 20, "\(line.id): \(open.count) pixels of its end at \(end.tip) clear of the names")
                }
                #expect(unnamed.isEmpty, "\(line.id)'s end differs from the map with no names at \(unnamed.count) of \(open.count) pixels: \(unnamed.prefix(4))")
                keptChecked += 1
            case .atTip:
                let shows = open.filter { !Self.blank(reference.pixels.rgb($0.x, $0.y)) }
                if scene.crowded.contains(line.id) {
                    // Names and other lines' ends lie over all but a few of
                    // its pixels: it is checked above, against the test's
                    // own over tier.
                    #expect(shows.count <= 10, "\(line.id): \(shows.count) pixels of its end at its tip outside the names: not crowded")
                } else {
                    #expect(shows.count > 10, "\(line.id): \(shows.count) pixels of its end at its tip outside the names")
                }
                #expect(shows.allSatisfy { !Self.differs(drawn.pixels.rgb($0.x, $0.y), reference.pixels.rgb($0.x, $0.y)) }, "\(line.id)'s end is not drawn at its tip")
                cutChecked += 1
            case .moved:
                movedChecked += 1
                if line.opacity == 1 {
                    let found = try Self.endDrawn(end, width: line.width, colour: try Self.paint(line.style.color), path: Self.sampled(placed.path), on: drawn) { Self.covers(others, labels: gates, $0) }
                    #expect(found.off.isEmpty, "\(line.id)'s end at \(end.tip): \(found.off)")
                }
            }
        }
        #expect(movedChecked == scene.moved.count, "\(movedChecked) moved ends checked")
        #expect(cutChecked == scene.atTip.count, "\(cutChecked) ends at their tips, cut, checked")
        #expect(keptChecked == scene.ends - scene.moved.count - scene.atTip.count, "\(keptChecked) ends kept where they are checked")
    }

    // MARK: - Gates' labels

    @Test("over a name that yields to it, a line's arrowhead and cross are drawn whole, faded or not, the line and its casing are cut, and a line that starts under it shows no cap beside it; over any other name, the line and its casing are cut, and its end is drawn whole where the line comes out from under the name")
    func endsOverYieldingNames() throws {
        let palette = Palette.standard
        let observed = EdgeStyle(Connection(id: "o", from: .app("a"), to: .host("h"), kind: .egress, evidence: .observed, label: ""), palette: palette)
        let refused = EdgeStyle(Connection(id: "r", from: .app("a"), to: .host("h"), kind: .egress, evidence: .denied, label: ""), palette: palette)
        // Each line runs 30 points into its name, from outside it, and ends
        // at its middle: an arrowhead, and a refusal's cross, each drawn
        // whole and faded.
        let ends: [(Route.End, EdgeStyle, Double)] = [(.arrow, observed, 1), (.arrow, observed, 0.45), (.wall, refused, 1), (.wall, refused, 0.45)]
        var lines: [ConnectionLayer.Line] = []
        var names: [CGRect] = []
        for (i, (kind, style, opacity)) in ends.enumerated() {
            let y = 30 + CGFloat(i) * 50
            var path = Path()
            path.move(to: CGPoint(x: 10, y: y))
            path.addLine(to: CGPoint(x: 150, y: y))
            let end = ConnectionLayer.LineEnd(kind: kind, tip: CGPoint(x: 150, y: y), from: CGPoint(x: 140, y: y))
            lines.append(ConnectionLayer.Line(path: path, end: end, style: style, width: style.width, opacity: opacity))
            names.append(CGRect(x: 120, y: y - 16, width: 60, height: 32))
        }
        // And one that starts a point above a name, inside its padded
        // frame, and runs down out from under it, as a line leaves a device
        // whose card lies on a gate's label.
        var down = Path()
        down.move(to: CGPoint(x: 50, y: 230))
        down.addLine(to: CGPoint(x: 50, y: 290))
        let leaving = ConnectionLayer.Line(path: down, end: nil, style: observed, width: observed.width, opacity: 1)
        let label = CGRect(x: 30, y: 231, width: 40, height: 14)
        let reach = (leaving.width + 3) / 2 + 1
        let cap = CGRect(x: 50 - reach, y: 230 - reach, width: reach * 2, height: reach * 2)

        let size = CGSize(width: 200, height: 300)
        let draw = { (hard: [CGRect], yielding: [CGRect]) in
            Canvas { context, _ in
                ConnectionLayer.drawLines(lines + [leaving], outside: hard, yielding: yielding, casing: palette.casing, in: context)
            }
        }
        let yielded = try WallpaperTests.render(draw([], names + [label]), size: size)
        let cut = try WallpaperTests.render(draw(names + [label], []), size: size)
        let whole = try WallpaperTests.render(draw([], []), size: size)

        // Over any other name the line and its casing are cut, and its end
        // is drawn whole before the name, where the line comes out from
        // under it: an arrowhead where the round cap of its line's casing
        // clears the name's padding, a cross where its arms, with their
        // casing, do. Each end lies within its name's height.
        var before: [ConnectionLayer.Line] = []
        for (line, name) in zip(lines, names) {
            let end = try #require(line.end)
            let x = name.minX - Self.padding - (end.kind == .arrow ? Self.cap(line.width) : Self.crossReach)
            #expect(Self.crossReach < name.height / 2)
            before.append(Self.straight(CGPoint(x: 10, y: end.tip.y), CGPoint(x: x, y: end.tip.y), end.kind, style: line.style, width: line.width, opacity: line.opacity))
        }
        Self.expectCut(cut, whole, knockouts: names + [label], beyond: [cap], outside: try Self.reference(before + [leaving], size: size))

        let white = { (c: (Double, Double, Double)) in min(c.0, c.1, c.2) >= 0.995 }
        for (line, name) in zip(lines, names) {
            let end = try #require(line.end)
            let shaft = { (p: CGPoint) in Self.distance(p, CGPoint(x: 10, y: end.tip.y), end.tip) }
            let around = Self.endReach(end, width: line.width)
            // The end, wherever no line passes under it: as it is drawn with
            // no name at all.
            let shape = Self.pixels(in: name.insetBy(dx: -8, dy: -8), yielded) { p in
                around(p, 0) && (Self.within(end, width: line.width, p) || shaft(p) > (line.width + 3) / 2 + 0.75)
            }
            let changed = shape.filter { Self.differs(yielded.pixels.rgb($0.x, $0.y), whole.pixels.rgb($0.x, $0.y)) }
            let marked = shape.filter { !white(whole.pixels.rgb($0.x, $0.y)) }
            #expect(marked.count > 40, "\(end.kind) at \(end.tip): \(marked.count) pixels of it")
            #expect(changed.isEmpty, "\(end.kind) at \(end.tip), faded \(line.opacity): not whole at \(changed.count) pixels: \(changed.prefix(4))")
            #expect(shape.allSatisfy { white(cut.pixels.rgb($0.x, $0.y)) }, "\(end.kind) at \(end.tip) is drawn under a name")

            // The line and its casing under the name, short of the end: cut.
            let padded = name.insetBy(dx: -Self.padding, dy: -Self.padding)
            let under = Self.pixels(in: padded, yielded) { !around($0, 1) }
            let left = under.filter { !white(yielded.pixels.rgb($0.x, $0.y)) }
            let lined = under.filter { !white(whole.pixels.rgb($0.x, $0.y)) }
            #expect(lined.count > 40, "under \(name): \(lined.count) pixels of line")
            #expect(left.isEmpty, "the line is drawn under \(name) at \(left.count) pixels: \(left.prefix(4))")
        }
        // Above the name the line comes out from under, where its casing's
        // round cap would reach: nothing.
        let edge = label.minY - Self.padding, far = 230 - ((leaving.width + 3) / 2 + 0.5)
        let (xs, ys) = Self.pixels(inside: CGRect(x: 50 - (edge - far), y: far, width: (edge - far) * 2, height: edge - far).insetBy(dx: 0, dy: 0.5), yielded)
        var marked = 0, touched = 0
        for y in ys {
            for x in xs {
                if !white(whole.pixels.rgb(x, y)) { marked += 1 }
                if !white(yielded.pixels.rgb(x, y)) { touched += 1 }
            }
        }
        #expect(marked > 0 && touched == 0, "above the name the line leaves: \(marked) pixels to leave out, \(touched) drawn")

        // Outside the names, and that cap, as with none.
        var differ: [String] = []
        for y in 0..<yielded.height {
            for x in 0..<yielded.width {
                let p = CGPoint(x: (Double(x) + 0.5) / 2, y: (Double(y) + 0.5) / 2)
                guard !(names + [label]).contains(where: { $0.insetBy(dx: -Self.padding - 1.5, dy: -Self.padding - 1.5).contains(p) }),
                      !cap.insetBy(dx: -1.5, dy: -1.5).contains(p) else { continue }
                let (a, b) = (yielded.pixels.rgb(x, y), whole.pixels.rgb(x, y))
                if max(abs(a.0 - b.0), abs(a.1 - b.1), abs(a.2 - b.2)) > 8.0 / 255 { differ.append("(\(x), \(y))") }
            }
        }
        #expect(differ.isEmpty, "outside the names the lines differ at \(differ.count) pixels: \(differ.prefix(6))")
    }

    @Test("the FarCast button is one of the map's names: a line over the panels is cut under it, and drawn beside it")
    func buttonIsAName() throws {
        let palette = Palette.standard
        let world = try Fixtures.world()
        let instance = try #require(world.instances.first { $0.id == "borealis" })
        let glance = SystemGlance(instanceID: "borealis", world: world, index: WorldIndex(world))
        let scale: CGFloat = 0.2
        // A header band the wall's top inset tall, as drawn at the scale.
        let metrics = try WorldModel.fixtureMetrics()
        let rect = CGRect(x: 20, y: 20, width: 2000 * scale, height: metrics.territoryInset.top * scale)
        let label = TerritoryLabel(instance: instance, rect: rect, scale: scale, metrics: metrics, glance: glance) {}
        let size = CGSize(width: rect.maxX + 20, height: rect.maxY + 20)
        // A line across the row's middle, through the chip and the button.
        let row = TerritoryLabel.row(rect, scale: scale, unit: metrics.unit)
        let y = (row.lowerBound + row.upperBound) / 2
        let style = EdgeStyle(Connection(id: "o", from: .app("a"), to: .host("h"), kind: .egress, evidence: .observed, label: ""), palette: palette)
        var path = Path()
        path.move(to: CGPoint(x: 0, y: y))
        path.addLine(to: CGPoint(x: size.width, y: y))
        let line = ConnectionLayer.Line(path: path, end: nil, style: style, width: style.width, opacity: 1)

        let seen = Seen()
        let published = HeaderLadderTests.Published()
        func drawing(_ lines: [ConnectionLayer.Line]) -> some View {
            label
                .frame(width: size.width, height: size.height, alignment: .topLeading)
                .overlayPreferenceValue(HeaderFrames.self) { frames in
                    GeometryReader { proxy in published.record(frames, in: proxy) }
                }
                .overMapNames { names in
                    seen.record(names)
                    Canvas { context, _ in
                        _ = ConnectionLayer.drawLines(lines, outside: names.hard, yielding: names.yielding, casing: palette.casing, in: context)
                    }
                }
        }
        let drawn = try WallpaperTests.render(drawing([line]), size: size)
        let bare = try WallpaperTests.render(drawing([]), size: size)

        // The button publishes its capsule, and the over tier is given that
        // frame as a name the lines pass under, beside the chip's.
        let button = try #require(published.frames.first { $0.part == .button }?.rect)
        let chip = try #require(published.frames.first { $0.part == .chip }?.rect)
        #expect(button.minY < y && button.maxY > y && button.minX > chip.maxX, "the button at \(button), the chip at \(chip), the line at \(y)")
        #expect(seen.frames.hard.contains { Self.same($0, button) }, "the button at \(button) is not a name: \(seen.frames.hard)")
        #expect(seen.frames.hard.contains { Self.same($0, chip) }, "the chip at \(chip) is not a name: \(seen.frames.hard)")
        #expect(seen.frames.yielding.isEmpty)

        // Under the button, with its margin, the row as it is with no line.
        let (xs, ys) = Self.pixels(inside: button.insetBy(dx: -Self.padding, dy: -Self.padding), drawn)
        var under = 0
        for y in ys {
            for x in xs where Self.differs(drawn.pixels.rgb(x, y), bare.pixels.rgb(x, y)) {
                under += 1
            }
        }
        #expect(!xs.isEmpty && !ys.isEmpty && under == 0, "the line is drawn under the button at \(under) pixels")
        // Between the chip and the button, the line is drawn.
        let gap = Self.pixels(in: CGRect(x: chip.maxX + 4, y: y - 0.5, width: button.minX - chip.maxX - 8, height: 1), drawn) { _ in true }
        let lined = gap.filter { Self.differs(drawn.pixels.rgb($0.x, $0.y), bare.pixels.rgb($0.x, $0.y)) }
        #expect(gap.count > 10 && lined.count == gap.count, "the line is drawn at \(lined.count) of \(gap.count) pixels between the chip and the button")
    }

    @Test("a gate's label, the longer IN label included, is a name that yields to a line's end: an arrowhead or a cross over it is drawn whole, and the line under it is cut; and no label reaches further past its wall than GateLabels looks")
    func gateLabelsYield() throws {
        let palette = Palette.standard
        // The widest band, 14 points.
        let scale: CGFloat = 0.45, unit = try WorldModel.fixtureMetrics().unit
        #expect(TerritoryLayer.bandWidth(at: scale, unit: unit) == 14)
        let gates = [
            TerritoryLayer.Gate(point: CGPoint(x: 260, y: 70), label: "IN · your tunnel to FatLine", before: true),
            TerritoryLayer.Gate(point: CGPoint(x: 260, y: 150), label: "IN", before: true),
            TerritoryLayer.Gate(point: CGPoint(x: 20, y: 230), label: "OUT · FatLine egress", before: false),
        ]
        let size = CGSize(width: 300, height: 260)
        let chips = try gates.map { try Self.gateChip($0.label, at: $0.point, before: $0.before, scale: scale, unit: unit) }

        // How far each label reaches past its wall: the IN gate's before it,
        // the OUT gate's after it. The tunnel's IN label is the widest.
        let reaches = zip(gates, chips).map { gate, chip in gate.before ? gate.point.x - chip.minX : chip.maxX - gate.point.x }
        #expect(reaches.max() == reaches[0], "reaches \(reaches)")
        #expect(GateLabels.reach >= reaches[0] + 20, "GateLabels.reach \(GateLabels.reach), the tunnel's IN label reaches \(reaches[0])")

        // A line from the left into each label, ending at its middle: an
        // arrowhead, a refusal's cross, an arrowhead.
        let observed = EdgeStyle(Connection(id: "o", from: .app("a"), to: .host("h"), kind: .egress, evidence: .observed, label: ""), palette: palette)
        let refused = EdgeStyle(Connection(id: "r", from: .app("a"), to: .host("h"), kind: .egress, evidence: .denied, label: ""), palette: palette)
        let lines = zip(chips, [Route.End.arrow, .wall, .arrow]).map { chip, kind in
            let style = kind == .arrow ? observed : refused
            let tip = CGPoint(x: chip.midX, y: chip.midY)
            var path = Path()
            path.move(to: CGPoint(x: 0, y: tip.y))
            path.addLine(to: tip)
            let end = ConnectionLayer.LineEnd(kind: kind, tip: tip, from: CGPoint(x: tip.x - 10, y: tip.y))
            return ConnectionLayer.Line(path: path, end: end, style: style, width: style.width, opacity: 1)
        }

        let seen = Seen()
        func drawing(_ lines: [ConnectionLayer.Line], names: Bool) -> some View {
            ZStack(alignment: .topLeading) {
                ForEach(gates.indices, id: \.self) { i in
                    GateLabel(gate: gates[i], point: gates[i].point, scale: scale, unit: unit)
                }
            }
            .frame(width: size.width, height: size.height, alignment: .topLeading)
            .overMapNames { frames in
                seen.record(frames)
                Canvas { context, _ in
                    _ = ConnectionLayer.drawLines(
                        lines, outside: names ? frames.hard : [], yielding: names ? frames.yielding : [], casing: palette.casing, in: context
                    )
                }
            }
        }
        let whole = try WallpaperTests.render(drawing(lines, names: false), size: size)
        let labels = try WallpaperTests.render(drawing([], names: false), size: size)
        let yielded = try WallpaperTests.render(drawing(lines, names: true), size: size)

        // Each label is a name that yields, on the chip worked out from its
        // text, and none is any other kind.
        #expect(seen.frames.hard.isEmpty)
        #expect(seen.frames.yielding.count == 3)
        for (gate, chip) in zip(gates, chips) {
            #expect(seen.frames.yielding.contains { Self.sameChip($0, chip) }, "\(gate.label) at \(chip): \(seen.frames.yielding)")
        }

        for (line, chip) in zip(lines, chips) {
            let end = try #require(line.end)
            let around = Self.endReach(end, width: line.width)
            let shaft = { (p: CGPoint) in Self.distance(p, CGPoint(x: 0, y: end.tip.y), end.tip) }
            // The end, wherever its line does not run under it: as it is
            // drawn with no name at all.
            let shape = Self.pixels(in: chip.insetBy(dx: -8, dy: -8), yielded) { p in
                around(p, 0) && (Self.within(end, width: line.width, p) || shaft(p) > (line.width + 3) / 2 + 0.75)
            }
            let changed = shape.filter { Self.differs(yielded.pixels.rgb($0.x, $0.y), whole.pixels.rgb($0.x, $0.y)) }
            let marked = shape.filter { Self.differs(whole.pixels.rgb($0.x, $0.y), labels.pixels.rgb($0.x, $0.y)) }
            #expect(marked.count > 40, "\(end.kind) in \(chip): \(marked.count) pixels of it")
            #expect(changed.isEmpty, "\(end.kind) in \(chip) is not whole at \(changed.count) pixels: \(changed.prefix(4))")
            // The line and its casing under the label, short of the end:
            // cut, the label as it is with no line.
            let under = Self.pixels(in: chip.insetBy(dx: -Self.padding, dy: -Self.padding), yielded) { !around($0, 1) }
            let left = under.filter { Self.differs(yielded.pixels.rgb($0.x, $0.y), labels.pixels.rgb($0.x, $0.y)) }
            let lined = under.filter { Self.differs(whole.pixels.rgb($0.x, $0.y), labels.pixels.rgb($0.x, $0.y)) }
            #expect(lined.count > 20, "under \(chip): \(lined.count) pixels of line")
            #expect(left.isEmpty, "the line is drawn under \(chip) at \(left.count) pixels: \(left.prefix(4))")
        }
    }

    @Test("on the map, a line that passes under a gate's label is cut there, and outside the labels the lines are drawn as if they were no names; at the opening cameras no line's end reaches a gate's label")
    func linesUnderGateLabels() throws {
        // A gate's label stands above its band's top end, and every line
        // crosses its band level, below that end, so in the fixture no
        // line's end reaches a gate's label, the hosts' and the devices'
        // cards standing level with their lines. The tunnel to borealis
        // climbs from This Mac, in the gap between the instances, and passes
        // under borealis's IN gate's label: on a phone, upright, and on the
        // iPad, each at its opening camera. An arrowhead and a cross drawn
        // whole over a label that yields to them are held by
        // `endsOverYieldingNames`.
        for (viewport, compact) in [(CGSize(width: 393, height: 852), true), (Self.iPad, false)] {
            let opening = try Self.opening(viewport, compact: compact)
            let camera = opening.model.camera
            #expect(camera.scale * opening.model.metrics.unit > TerritoryLayer.gateLabelScale, "scale \(camera.scale)")
            let labels = opening.seen.frames.yielding.map { $0.insetBy(dx: -Self.padding, dy: -Self.padding) }
            #expect(labels.count == 4, "\(labels.count) gates' labels")
            let lines = Self.overLines(opening.model, camera: camera, viewport: viewport)

            // No end, with its casing, reaches into a label or its margin.
            let reaching = lines.filter { line in
                let reach = Self.endReach(line.end, width: line.width)
                return labels.contains { label in !Self.pixels(in: label, opening.drawn) { reach($0, 0) }.isEmpty }
            }
            #expect(reaching.isEmpty, "ends on a gate's label: \(reaching.map(\.id))")

            // Under a label: cut, as the map is with no line shown.
            var under: [String: Int] = [:]
            for line in lines {
                for p in line.path where labels.contains(where: { $0.insetBy(dx: 3.5, dy: 3.5).contains(p) }) {
                    let (x, y) = (Int(p.x * 2), Int(p.y * 2))
                    #expect(!Self.differs(opening.drawn.pixels.rgb(x, y), opening.bare.pixels.rgb(x, y)), "\(line.id) is drawn under a gate's label at \(p)")
                    under[line.id, default: 0] += 1
                }
            }
            #expect(Set(under.keys) == ["b4"] && under["b4", default: 0] > 5, "points of line under a gate's label: \(under)")
            Self.expectSame(opening.drawn, opening.reference, outside: labels)
        }
    }

    @Test("the gates' labels are drawn, and are names, only where the map is drawn larger than a scale of 0.025 divided by the map's unit")
    func gateLabelsThreshold() throws {
        #expect(TerritoryLayer.gateLabelScale == 0.025)
        // The smallest Mac window: on the iPad, 1032 × 1376, the camera
        // zooms out no further than half the world's fit, 0.0552, 0.077
        // times the map's unit there (1032 / 740), so the map is drawn at
        // 0.025 / unit only on a smaller screen.
        let viewport = WorldScreen.minimumWindow
        // The camera's scale the labels turn at: the gate-label scale is
        // in the map's units (`MapMetrics.unit`), as a model laid out in
        // this window has them.
        let probe = WorldModel(world: try Fixtures.world())
        probe.layoutChanged(compact: false)
        probe.viewportChanged(to: viewport)
        let threshold = TerritoryLayer.gateLabelScale / probe.metrics.unit
        for (wanted, shown) in [(threshold * 1.04, true), (threshold, false), (threshold * 0.96, false)] {
            let model = WorldModel(world: try Fixtures.world())
            model.layoutChanged(compact: false)
            model.viewportChanged(to: viewport)
            #expect(model.bounds.minScale < threshold * 0.96)
            // A pinch at the middle of the screen, to `target` exactly: to
            // `wanted` itself where a factor takes the opening's scale there,
            // as one does to the threshold, and otherwise to the nearest
            // scale above it a factor reaches, a few units in its last place
            // away: the products of the opening's scale step past some
            // scales.
            let from = model.camera.scale
            var factor = wanted / from
            while from * factor > wanted { factor = factor.nextDown }
            while from * factor < wanted { factor = factor.nextUp }
            let target = from * factor
            if wanted == threshold { #expect(target == threshold) }
            #expect(abs(target - wanted) <= 4 * wanted.ulp, "target \(target), wanted \(wanted)")
            model.magnifyChanged(factor, at: CGPoint(x: viewport.width / 2, y: viewport.height / 2))
            model.magnifyEnded()
            let camera = model.camera
            #expect(camera.scale == target, "scale \(camera.scale), not \(target)")
            model.filter = .off
            let seen = Seen()
            let map = try WallpaperTests.render(WorldViewport(model: model, wallpapers: []).overMapNames { seen.record($0) }, size: viewport)
            let chips = try Self.gateChips(model, camera: camera, viewport: viewport)
            let screen = CGRect(origin: .zero, size: viewport)
            #expect(chips.count == 4 && chips.allSatisfy { screen.contains($0.rect) })
            let samples = try Self.chipColour(chips, model: model, camera: camera, viewport: viewport, map: map)
            let (sampled, filled, onMap) = (samples.sampled, samples.filled, samples.onMap)
            #expect(sampled >= 4, "at \(camera.scale): \(sampled) points sampled")
            if shown {
                #expect(camera.scale > threshold)
                #expect(seen.frames.yielding.count == 4, "at \(camera.scale): \(seen.frames.yielding)")
                for chip in chips {
                    #expect(seen.frames.yielding.contains { Self.sameChip($0, chip.rect) }, "at \(camera.scale): \(chip.what) at \(chip.rect) is not a name")
                }
                #expect(filled == sampled, "at \(camera.scale): \(filled) of \(sampled) points on chips")
                #expect(onMap == sampled, "at \(camera.scale): \(onMap) of \(sampled) points on chips on the map")
            } else {
                #expect(camera.scale <= threshold)
                #expect(seen.frames.yielding.isEmpty, "at \(camera.scale): \(seen.frames.yielding)")
                #expect(filled == 0, "at \(camera.scale): \(filled) of \(sampled) points on chips")
                #expect(onMap == 0, "at \(camera.scale): \(onMap) of \(sampled) points on chips on the map")
            }
        }
    }

    @Test("a gate's label that reaches onto the screen from a wall beyond either edge is drawn, and is a name, beside the narrowest band and the widest", arguments: [false, true], [true, false])
    func gateLabelsReachPastTheirWall(_ before: Bool, _ narrow: Bool) throws {
        // The camera's pan limit keeps some of the world in view, by a share
        // of the screen past the world's bounds, whose hosts and devices are
        // sized by the screen too: so the wall goes past the screen's edge
        // only where the map is drawn large enough. On a screen 320 points
        // wide, as an iPad's narrowest split is, its panels 320 × 568, it
        // goes far enough from about 0.35 for the IN gate and 0.41 for the
        // OUT gate, so both do at 0.42. There the band is held at its
        // narrowest, 7 points, where the scale alone would make it 36 ×
        // 320 / 740 × 0.42 = 6.5 (`TerritoryLayer.bandWidth`): a lower floor
        // would show. The widest band is on the iPad, at 0.45, 22.6 points
        // by the scale alone, held to 14.
        let zoom: CGFloat = narrow ? 0.42 : 0.45
        let viewport = narrow ? CGSize(width: 320, height: 568) : Self.iPad
        let model = WorldModel(world: try Fixtures.world())
        model.layoutChanged(compact: narrow)
        model.viewportChanged(to: viewport)
        // A pinch at the middle of the screen, to `zoom`, which the camera's
        // bounds let it reach.
        model.magnifyChanged(zoom / model.camera.scale, at: CGPoint(x: viewport.width / 2, y: viewport.height / 2))
        model.magnifyEnded()
        #expect(abs(model.camera.scale - zoom) < 1e-9, "scale \(model.camera.scale), not \(zoom)")
        let band = TerritoryLayer.bandWidth(at: model.camera.scale, unit: model.metrics.unit)
        #expect(band == (narrow ? 7 : 14) && (36 * model.metrics.unit * zoom < 7) == narrow, "band \(band) at \(model.camera.scale)")
        let atlas = try #require(model.geometry.territories["atlas"])
        let what = "atlas's \(before ? "IN" : "OUT") gate label"
        // How far the label reaches past atlas's wall: the IN gate's before
        // its leading edge, the OUT gate's past its trailing one.
        let wall = model.camera.screen(atlas.frame, in: viewport)
        let start = try #require(Self.gateChips(model, camera: model.camera, viewport: viewport).first { $0.what == what })
        let reach = before ? wall.minX - start.rect.minX : start.rect.maxX - wall.maxX
        #expect(reach > 100, "\(what) reaches \(reach) points past its wall")
        // Dragged until 2 points of the label are left on screen, at the
        // screen's trailing edge or its leading one, its band's top end level
        // with the screen's middle.
        let gate = model.camera.screen(before ? atlas.inGate.top : atlas.outGate.top, in: viewport)
        let drag = CGSize(
            width: before ? viewport.width - 2 + reach - wall.minX : 2 - reach - wall.maxX,
            height: viewport.height / 2 - gate.y
        )
        model.panChanged(drag)
        model.panEnded(drag, predicted: drag)
        let camera = model.camera
        model.filter = .off
        let seen = Seen()
        let map = try WallpaperTests.render(WorldViewport(model: model, wallpapers: []).overMapNames { seen.record($0) }, size: viewport)
        let label = try #require(Self.gateChips(model, camera: camera, viewport: viewport).first { $0.what == what })
        let onScreen = before ? viewport.width - label.rect.minX : label.rect.maxX
        #expect(abs(onScreen - 2) < 0.01 && label.rect.minY > 0 && label.rect.maxY < viewport.height, "\(label.rect)")
        #expect(seen.frames.yielding.contains { Self.sameChip($0, label.rect) }, "\(label.what) at \(label.rect) is not a name: \(seen.frames.yielding)")
        // Drawn on its own, it is given the screen itself, with no margin,
        // as a wall drawn on its own gives it: sampled a point in from the
        // label's end.
        let samples = try Self.chipColour([label], model: model, camera: camera, viewport: viewport, map: map, inset: 1)
        #expect(
            samples.sampled == 1 && samples.filled == 1 && samples.onMap == 1,
            "\(samples.filled) and, on the map, \(samples.onMap) of \(samples.sampled) points on \(label.what)"
        )
    }

    @Test("with the lines' labels, no line's label lies over a name, at the opening camera or with atlas framed", arguments: [false, true])
    func labelsOverNames(_ framed: Bool) throws {
        let keeper = try #require(Fixtures.world().connections.first { $0.id == "e11" })
        #expect(keeper.kind == .keeper && !keeper.label.isEmpty)
        for blank in [[], ["e11"]] {
            var world = try Fixtures.world()
            for i in world.connections.indices where blank.contains(world.connections[i].id) { world.connections[i].label = "" }
            let model = WorldModel(world: world)
            model.layoutChanged(compact: false)
            model.viewportChanged(to: Self.iPad)
            if framed { model.show(.instance("atlas")) }
            let camera = model.camera
            #expect(ConnectionLayer.drawsLabels(at: camera.scale, unit: model.metrics.unit), "labels are drawn at \(camera.scale)")
            // The keeper's route puts its label at the middle of its climb
            // outside atlas's wall: ubuntu-vm stands level with its one
            // line, which runs straight in. The map then places it by the
            // device label's rule (`ConnectionLayer.deviceLabelBox`).
            if blank.isEmpty {
                let route = try #require(model.routes["e11"])
                let atlas = try #require(model.geometry.territories["atlas"])
                #expect(route.labelPlacement == .centered && route.labelPoint == route.segments[0].point(at: 0.5), "e11's label at \(route.labelPoint)")
                #expect(route.labelPoint.x < atlas.frame.minX && route.segments[0].start.y == route.segments[0].end.y)
                // At the opening camera it stands under ubuntu-vm's card.
                // With atlas framed, atlas's wall stands `wall` points from
                // the screen's left edge (60 here), too near it for the
                // label to end 8 points before the band and start no more
                // than 20 points past the edge: it is not drawn.
                let wall = camera.screen(atlas.frame, in: Self.iPad).minX
                let label = try ArrivalTests.keeperLabel(camera: camera, viewport: Self.iPad)
                #expect(label.spot == (framed ? .none : .underItsCard), "e11's label, atlas's wall \(wall) in: \(String(describing: label.rule))")
                if let rule = label.rule {
                    #expect(ArrivalTests.drawnAt(label.found, rule), "e11's label is drawn at \(label.found), the rule puts it at \(rule)")
                } else {
                    #expect(label.found.isNull, "e11's label is drawn at \(label.found)")
                }
            }
            let seen = Seen()
            model.filter = .boundary
            let drawn = try WallpaperTests.render(WorldViewport(model: model, wallpapers: []).overMapNames { seen.record($0) }, size: Self.iPad)
            model.filter = .off
            let bare = try WallpaperTests.render(WorldViewport(model: model, wallpapers: []), size: Self.iPad)
            let chips = try Self.gateChips(model, camera: camera, viewport: Self.iPad)
            let inside = Self.drawnInside(seen, drawn, bare, ends: Self.overEnds(model, camera: camera, viewport: Self.iPad))
            let touched = inside.map { inside in
                chips.first(where: { Self.sameChip($0.rect, inside.frame) })?.what ?? "\(inside.frame)"
            }
            #expect(touched.isEmpty, "with \(blank) unlabelled, labels lie over \(touched), at \(inside.map(\.count)) pixels")
        }
    }

    @Test("a gate's label lies over the ground: on a chip, clear of walls and cards, the chip over the wallpaper; and in the fixture no host's or device's card meets a gate's label")
    func gateLabelsOverTheGround() throws {
        // The iPad's narrowest split, 320 by 568: at its opening camera, the
        // map drawn at 0.088, 0.038 times the map's unit (320 / 740), over
        // the 0.025 the gates' labels are drawn above, and under 1.6 times
        // it. A gate's label stands above its band's top end, the
        // lines into an instance cross from a device's height below it, and
        // the hosts and devices stand level with their lines, so in the
        // fixture no card meets a label at a camera the app reaches where
        // the labels are drawn. So the order of a label under a card that
        // meets it is not checked here.
        let split = CGSize(width: 320, height: 568)
        let screen = CGRect(origin: .zero, size: split)
        let model = WorldModel(world: try Fixtures.world())
        model.layoutChanged(compact: true)
        model.viewportChanged(to: split)
        model.filter = .off
        let camera = model.camera
        #expect(camera.scale * model.metrics.unit > TerritoryLayer.gateLabelScale && camera.scale * model.metrics.unit < 1.6 * TerritoryLayer.gateLabelScale, "scale \(camera.scale)")
        let chips = try Self.gateChips(model, camera: camera, viewport: split).filter { $0.rect.intersects(screen) }
        #expect(chips.count == 4)
        let cards = (Array(model.geometry.hosts.values) + Array(model.geometry.devices.values)).map { camera.screen($0, in: split) }
        #expect(cards.allSatisfy { card in !chips.contains { $0.rect.intersects(card) } })
        // Over a wallpaper of one colour, which also hides what lies under
        // the map offscreen on macOS.
        let (wallpaper, image) = try Self.plainWallpaper()
        let map = try WallpaperTests.render(WorldViewport(model: model, wallpapers: [wallpaper]), size: split)
        let at = { (x: Int, y: Int) in CGPoint(x: (Double(x) + 0.5) / 2, y: (Double(y) + 0.5) / 2) }

        // On a chip, clear of every wall, header and card, the map is the
        // chip over the open wallpaper: the ground's dots lie under it. On
        // its capsule, that is, a point in from its edge: its corners, and
        // its edge's smoothed pixels, are partly the map (at the split's
        // opening a dot lies under borealis's OUT chip's rounded end).
        let reference = try WallpaperTests.render(
            ZStack(alignment: .topLeading) {
                Image(decorative: image, scale: 1).resizable().frame(width: split.width, height: split.height)
                GateLabels(model: model, camera: camera, viewport: split, screen: screen)
            },
            size: split
        )
        var clear: [CGRect] = []
        for territory in model.geometry.territories.values {
            clear.append(camera.screen(territory.frame, in: split).insetBy(dx: -3, dy: -3))
            clear.append(camera.screen(territory.header, in: split).insetBy(dx: -3, dy: -3))
        }
        for rect in Array(model.geometry.hosts.values) + Array(model.geometry.devices.values) {
            clear.append(camera.screen(rect, in: split).insetBy(dx: -2, dy: -2))
        }
        // The ground's dots that lie on a chip in the open: one every 200
        // world units, or 5 times as far apart while that is under 24 points.
        var spacing: CGFloat = 200
        while spacing * camera.scale < 24 { spacing *= 5 }
        let visible = camera.visibleWorld(in: split)
        var dots = 0
        var gx = (visible.minX / spacing).rounded(.down) * spacing
        while gx <= visible.maxX {
            var gy = (visible.minY / spacing).rounded(.down) * spacing
            while gy <= visible.maxY {
                let p = camera.screen(CGPoint(x: gx, y: gy), in: split)
                if chips.contains(where: { $0.rect.insetBy(dx: 2, dy: 2).contains(p) }) && !clear.contains(where: { $0.contains(p) }) { dots += 1 }
                gy += spacing
            }
            gx += spacing
        }
        var compared = 0
        var differ: [CGPoint] = []
        for chip in chips {
            let capsule = Capsule().path(in: chip.rect.insetBy(dx: 1, dy: 1))
            let (xs, ys) = Self.pixels(inside: chip.rect.insetBy(dx: 1, dy: 1), map)
            for y in ys {
                for x in xs where capsule.contains(at(x, y)) && !clear.contains(where: { $0.contains(at(x, y)) }) {
                    compared += 1
                    if Self.differs(map.pixels.rgb(x, y), reference.pixels.rgb(x, y)) { differ.append(at(x, y)) }
                }
            }
        }
        #expect(dots >= 1, "the ground's dots on a chip: \(dots)")
        #expect(compared > 1000, "points compared on chips: \(compared)")
        #expect(differ.isEmpty, "a chip is not the chip over the wallpaper at \(differ.count) of \(compared) points: \(differ.prefix(4))")
    }

    // MARK: - Helpers


    /// `mask` with every point taken out that is within `radius` pixels,
    /// across or down, of one it does not hold, or of the edge.
    static func eroded(_ mask: [Bool], width: Int, height: Int, by radius: Int) -> [Bool] {
        let span = 2 * radius + 1
        var across = [Bool](repeating: false, count: mask.count)
        var row = [Int](repeating: 0, count: width + 1)
        for y in 0..<height {
            for x in 0..<width { row[x + 1] = row[x] + (mask[y * width + x] ? 1 : 0) }
            for x in radius..<max(radius, width - radius) where row[x + radius + 1] - row[x - radius] == span {
                across[y * width + x] = true
            }
        }
        var result = [Bool](repeating: false, count: mask.count)
        var column = [Int](repeating: 0, count: height + 1)
        for x in 0..<width {
            for y in 0..<height { column[y + 1] = column[y] + (across[y * width + x] ? 1 : 0) }
            for y in radius..<max(radius, height - radius) where column[y + radius + 1] - column[y - radius] == span {
                result[y * width + x] = true
            }
        }
        return result
    }

    /// Whether two pixels differ by more than drawing the same thing twice
    /// may: a level in 255 now and then, in one channel. More than 3 levels,
    /// counted in levels: the channels are levels over 255, and their
    /// difference, taken in fractions, may land a hair either side of 3 /
    /// 255 where it is exactly 3 levels.
    static func differs(_ a: (Double, Double, Double), _ b: (Double, Double, Double)) -> Bool {
        (max(abs(a.0 - b.0), abs(a.1 - b.1), abs(a.2 - b.2)) * 255).rounded() > 3
    }

    static func same(_ a: CGRect, _ b: CGRect) -> Bool {
        abs(a.minX - b.minX) < 0.5 && abs(a.minY - b.minY) < 0.5 && abs(a.maxX - b.maxX) < 0.5 && abs(a.maxY - b.maxY) < 0.5
    }

    /// The pixels of a drawing at twice its size wholly inside `rect`.
    static func pixels(inside rect: CGRect, _ drawn: Drawn) -> (Range<Int>, Range<Int>) {
        let x0 = max(Int((rect.minX * 2).rounded(.up)), 0), x1 = min(Int((rect.maxX * 2).rounded(.down)), drawn.width)
        let y0 = max(Int((rect.minY * 2).rounded(.up)), 0), y1 = min(Int((rect.maxY * 2).rounded(.down)), drawn.height)
        return (x0..<max(x0, x1), y0..<max(y0, y1))
    }

    /// `cut` and `whole` are the same lines drawn over white, with and
    /// without `knockouts`. Inside each knockout, padded, `whole` drew
    /// something and `cut` left every pixel white; a point or more outside
    /// every one, and outside the caps `beyond` them, the two are the same,
    /// or `cut` is the same as `outside`: the lines as the test expects
    /// them there, their ends moved out from under the knockouts.
    static func expectCut(_ cut: Drawn, _ whole: Drawn, knockouts: [CGRect], beyond: [CGRect] = [], outside: Drawn? = nil) {
        let expected = outside ?? whole
        var near = [Bool](repeating: false, count: cut.width * cut.height)
        for cap in beyond {
            let (nx, ny) = pixels(inside: cap.insetBy(dx: -1.5, dy: -1.5), cut)
            for y in ny {
                for x in nx { near[y * cut.width + x] = true }
            }
        }
        for knockout in knockouts {
            let padded = knockout.insetBy(dx: -Self.padding, dy: -Self.padding)
            let (xs, ys) = pixels(inside: padded, cut)
            var marked = 0
            var touched: [String] = []
            for y in ys {
                for x in xs {
                    let (w, c) = (whole.pixels.rgb(x, y), cut.pixels.rgb(x, y))
                    if min(w.0, w.1, w.2) < 0.995 { marked += 1 }
                    if min(c.0, c.1, c.2) < 0.995 { touched.append("(\(x), \(y)): \(c)") }
                }
            }
            #expect(marked > 0, "nothing to cut in \(knockout)")
            #expect(touched.isEmpty, "drawn inside \(knockout), padded, at \(touched.count) pixels: \(touched.prefix(4))")
            let (nx, ny) = pixels(inside: padded.insetBy(dx: -1.5, dy: -1.5), cut)
            for y in ny {
                for x in nx { near[y * cut.width + x] = true }
            }
        }
        // A clip may change how an edge is smoothed, by a few levels in
        // 255 where a casing's round cap meets the open white.
        var differ: [String] = []
        var drawnOutside = 0
        for y in 0..<cut.height {
            for x in 0..<cut.width where !near[y * cut.width + x] {
                let (c, w) = (cut.pixels.rgb(x, y), expected.pixels.rgb(x, y))
                if min(w.0, w.1, w.2) < 0.995 { drawnOutside += 1 }
                if max(abs(c.0 - w.0), abs(c.1 - w.1), abs(c.2 - w.2)) > 8.0 / 255 { differ.append("(\(x), \(y)): \(c), \(w)") }
            }
        }
        #expect(drawnOutside > 0)
        #expect(differ.isEmpty, "outside the knockouts the lines differ at \(differ.count) pixels: \(differ.prefix(6))")
    }

    // MARK: - Gates' labels, as the map draws them

    /// One gate's label: what it says and its chip's frame on screen.
    struct Chip {
        let what: String
        let text: String
        let rect: CGRect
    }

    /// Where the map is to draw each instance's gates' labels, worked out
    /// from the world, the camera and the text's own size, never from the
    /// map's drawing: each gate's band's top end, its text and its side are
    /// `TerritoryLayer.gates`', so the label measured is the one the map
    /// says. A gate's band is `min(max(36 × unit × scale, 7), 14)` wide,
    /// and its round top is centred on the band's top end, half that width
    /// above it. The IN gate's label ends, and the OUT gate's starts, the band's
    /// width and 6 points more from its wall, and the text's middle is 8
    /// points above the band's round top. Its chip is 7 points wider than
    /// the text on each side, and 3 points taller above and below.
    static func gateChips(_ model: WorldModel, camera: Camera, viewport: CGSize) throws -> [Chip] {
        var chips: [Chip] = []
        for instance in model.world.instances {
            guard let territory = model.geometry.territories[instance.id] else { continue }
            for gate in TerritoryLayer.gates(territory, tunnelled: model.tunnelled.contains(instance.id)) {
                chips.append(Chip(
                    what: "\(instance.id)'s \(gate.before ? "IN" : "OUT") gate label",
                    text: gate.label,
                    rect: try Self.gateChip(
                        gate.label, at: camera.screen(gate.point, in: viewport), before: gate.before, scale: camera.scale, unit: model.metrics.unit
                    )
                ))
            }
        }
        return chips
    }

    /// The chip of a gate's label that says `text`, `point` its band's top
    /// end on screen, as `gateChips` works it out, `unit` the map's unit
    /// (`MapMetrics.unit`).
    static func gateChip(_ text: String, at point: CGPoint, before: Bool, scale: CGFloat, unit: CGFloat) throws -> CGRect {
        let width = min(max(36 * unit * scale, 7), 14)
        let size = try Self.textSize(text)
        let chip = CGSize(width: size.width + 14, height: size.height + 6)
        let at = CGPoint(x: before ? point.x - (width + 6) : point.x + (width + 6), y: point.y - width / 2 - 8)
        return CGRect(x: before ? at.x + 7 - chip.width : at.x - 7, y: at.y - chip.height / 2, width: chip.width, height: chip.height)
    }

    /// Takes a view's size, as it is laid out.
    final class Measured {
        var size: CGSize?

        func record(_ size: CGSize) -> Color {
            self.size = size
            return .clear
        }
    }

    /// The size of a gate's label's text, in its font, laid out on its own.
    static func textSize(_ text: String) throws -> CGSize {
        let measured = Measured()
        let renderer = ImageRenderer(content: Text(text)
            .font(.system(size: 11, weight: .semibold))
            .fixedSize()
            .background(GeometryReader { measured.record($0.size) }))
        renderer.scale = 2
        _ = try #require(renderer.cgImage)
        return try #require(measured.size)
    }

    /// Whether `a` is the chip `b`: each edge, its width and its height
    /// within half a point.
    static func sameChip(_ a: CGRect, _ b: CGRect) -> Bool {
        same(a, b) && abs(a.width - b.width) < 0.5 && abs(a.height - b.height) < 0.5
    }

    /// `color` laid over white, as `WallpaperTests.render` draws it.
    static func paint(_ color: Color) throws -> (Double, Double, Double) {
        try WallpaperTests.render(Rectangle().fill(color), size: CGSize(width: 4, height: 4)).pixels.rgb(4, 4)
    }

    /// What `chipColour` finds on the chips.
    struct ChipSamples {
        /// The points on screen in the chips' room beside their text, one
        /// at each end of each, level with its middle.
        var sampled = 0
        /// Of those, the ones that are the palette's chip in the gates'
        /// labels drawn on their own over white.
        var filled = 0
        /// Of those, the ones that are, on the map, the ground at the
        /// chip's opacity over some colour.
        var onMap = 0
        /// The points on screen at the chips' corners, a point and a half in
        /// from both edges: outside a capsule as tall as the chip.
        var corners = 0
        /// Of those, the ones that are the white in the gates' labels drawn
        /// on their own.
        var open = 0
    }

    /// The gates' labels drawn on their own, as the map places them, over
    /// white, and `map`, sampled on `chips`: at each end of each, `inset`
    /// points in from it, in its room beside its text, and at each of its
    /// corners. On the map a chip is checked only as the ground at the
    /// chip's opacity over some colour, because on macOS the map drawn
    /// offscreen has the scroll wheel's reader under it, a platform view
    /// drawn as a placeholder, not the white.
    static func chipColour(_ chips: [Chip], model: WorldModel, camera: Camera, viewport: CGSize, map: Drawn, inset: CGFloat = 3.5) throws -> ChipSamples {
        let colour = try paint(Palette.standard.chip)
        #expect(Self.differs(colour, (1, 1, 1)))
        let ground = try paint(Palette.standard.ground)
        let opacity = Palette.chipOpacity, slack = 3.0 / 255
        // In every channel, the ground at the chip's opacity over any colour.
        let over = { (c: (Double, Double, Double)) in
            [(c.0, ground.0), (c.1, ground.1), (c.2, ground.2)].allSatisfy { value, g in
                value >= opacity * g - slack && value <= opacity * g + (1 - opacity) + slack
            }
        }
        let screen = CGRect(origin: .zero, size: viewport)
        let drawn = try WallpaperTests.render(
            ZStack(alignment: .topLeading) { GateLabels(model: model, camera: camera, viewport: viewport, screen: screen) },
            size: viewport
        )
        let at = { (d: Drawn, p: CGPoint) in d.pixels.rgb(Int(p.x * 2), Int(p.y * 2)) }
        var found = ChipSamples()
        for chip in chips {
            for x in [chip.rect.minX + inset, chip.rect.maxX - inset] {
                let p = CGPoint(x: x, y: chip.rect.midY)
                guard screen.contains(p) else { continue }
                found.sampled += 1
                if !Self.differs(at(drawn, p), colour) { found.filled += 1 }
                if over(at(map, p)) { found.onMap += 1 }
            }
            let inner = chip.rect.insetBy(dx: 1.5, dy: 1.5)
            for x in [inner.minX, inner.maxX] {
                for y in [inner.minY, inner.maxY] {
                    let p = CGPoint(x: x, y: y)
                    guard screen.contains(p) else { continue }
                    found.corners += 1
                    if !Self.differs(at(drawn, p), (1, 1, 1)) { found.open += 1 }
                }
            }
        }
        return found
    }

    /// The gates' labels drawn on their own, as the map places them, and
    /// `chips` drawn by the test from their text alone: a capsule in the
    /// palette's chip, with the text at its middle in the observed colour.
    /// Each chip whose pixels differ between the two, and how many do.
    static func chipText(_ chips: [Chip], model: WorldModel, camera: Camera, viewport: CGSize) throws -> [String] {
        let screen = CGRect(origin: .zero, size: viewport)
        let drawn = try WallpaperTests.render(
            ZStack(alignment: .topLeading) { GateLabels(model: model, camera: camera, viewport: viewport, screen: screen) },
            size: viewport
        )
        let reference = try WallpaperTests.render(
            ZStack(alignment: .topLeading) {
                ForEach(chips.indices, id: \.self) { i in
                    Text(chips[i].text)
                        .font(.system(size: 11, weight: .semibold))
                        .foregroundStyle(Palette.standard.observed)
                        .fixedSize()
                        .frame(width: chips[i].rect.width, height: chips[i].rect.height)
                        .background(Palette.standard.chip, in: Capsule())
                        .position(x: chips[i].rect.midX, y: chips[i].rect.midY)
                }
            },
            size: viewport
        )
        var unlike: [String] = []
        for chip in chips {
            let (xs, ys) = Self.pixels(inside: chip.rect, drawn)
            var count = 0
            for y in ys {
                for x in xs where Self.differs(drawn.pixels.rgb(x, y), reference.pixels.rgb(x, y)) { count += 1 }
            }
            if count > 0 { unlike.append("\(chip.what) \"\(chip.text)\": \(count) of \(xs.count * ys.count) pixels") }
        }
        return unlike
    }

    /// A wallpaper of one colour, its frosted form the same, and its image.
    static func plainWallpaper() throws -> (PreparedWallpaper, CGImage) {
        let renderer = ImageRenderer(content: Color(red: 0.30, green: 0.42, blue: 0.55).frame(width: 16, height: 16))
        renderer.scale = 1
        let image = try #require(renderer.cgImage)
        return (PreparedWallpaper(source: .builtIn, image: image, frosted: image, palette: .standard, target: 16, size: CGSize(width: 16, height: 16)), image)
    }

    /// The map at its opening camera on `viewport`, its lines unlabelled:
    /// with the lines that cross a wall shown (`drawn`, and the names it
    /// collects in `seen`); with none (`bare`); and with none, and over it
    /// the same lines, with the gates' bands over them, as the over tier
    /// draws them when no gate's label is a name (`reference`).
    struct Opening {
        let model: WorldModel
        let seen: Seen
        let drawn: Drawn
        let bare: Drawn
        let reference: Drawn
    }

    static func opening(_ viewport: CGSize, compact: Bool) throws -> Opening {
        var world = try Fixtures.world()
        for i in world.connections.indices { world.connections[i].label = "" }
        let fixture = world
        let make = {
            let model = WorldModel(world: fixture)
            model.layoutChanged(compact: compact)
            model.viewportChanged(to: viewport)
            return model
        }
        let model = make(), plain = make()
        model.filter = .boundary
        plain.filter = .off
        let camera = model.camera
        #expect(plain.camera == camera)
        let seen = Seen()
        let drawn = try WallpaperTests.render(WorldViewport(model: model, wallpapers: []).overMapNames { seen.record($0) }, size: viewport)
        let bare = try WallpaperTests.render(WorldViewport(model: plain, wallpapers: []), size: viewport)
        let bands = TerritoryLayer.bands(model.geometry, world: model.world, camera: camera, viewport: viewport)
        let reference = try WallpaperTests.render(
            WorldViewport(model: plain, wallpapers: []).overMapNames { names in
                ConnectionLayer(model: model, camera: camera, viewport: viewport, tier: .over, knockouts: names.hard, bands: bands)
            },
            size: viewport
        )
        return Opening(model: model, seen: seen, drawn: drawn, bare: bare, reference: reference)
    }

    /// How far past a name's padded frame a line's start under it may be
    /// left out: as far as a lifted line's casing's round cap reaches, and
    /// a point more, along it and across.
    static let capReach: CGFloat = 5

    /// `drawn` and `reference` are the same, but within `capReach` of
    /// `labels`.
    static func expectSame(_ drawn: Drawn, _ reference: Drawn, outside labels: [CGRect]) {
        let near = labels.map { $0.insetBy(dx: -capReach, dy: -capReach) }
        var compared = 0
        var differ: [String] = []
        for y in 0..<drawn.height {
            for x in 0..<drawn.width {
                let p = CGPoint(x: (Double(x) + 0.5) / 2, y: (Double(y) + 0.5) / 2)
                guard !near.contains(where: { $0.contains(p) }) else { continue }
                compared += 1
                if differs(drawn.pixels.rgb(x, y), reference.pixels.rgb(x, y)) { differ.append("(\(x), \(y))") }
            }
        }
        #expect(compared > drawn.width * drawn.height / 2)
        #expect(differ.isEmpty, "outside the gates' labels the map differs from its reference at \(differ.count) pixels: \(differ.prefix(6))")
    }

    /// One line the over tier draws, on screen: points along it, and its
    /// end.
    struct OverLine {
        let id: String
        let width: CGFloat
        let path: [CGPoint]
        let end: ConnectionLayer.LineEnd
    }

    /// The lines that cross a wall, as the over tier draws them with no app
    /// focused (`ConnectionLayer.drawn`).
    static func overLines(_ model: WorldModel, camera: Camera, viewport: CGSize) -> [OverLine] {
        model.world.connections.compactMap { connection in
            guard connection.crossesWall, let route = model.routes[connection.id] else { return nil }
            let width = EdgeStyle(connection, palette: .standard).width
            let drawn = drawn(model, connection, route, width: width, camera: camera, viewport: viewport)
            guard let end = drawn.end else { return nil }
            return OverLine(id: connection.id, width: width, path: sampled(path(drawn.pieces)), end: end)
        }
    }

    /// `connection`'s route as the map draws it on screen, for a line
    /// `width` wide (`ConnectionLayer.drawn`).
    static func drawn(_ model: WorldModel, _ connection: Connection, _ route: Route, width: CGFloat, camera: Camera, viewport: CGSize) -> (pieces: [[CGPoint]], end: ConnectionLayer.LineEnd?) {
        ConnectionLayer.drawn(
            route,
            plan: model.geometry.plans[connection.id],
            territory: model.index.instanceID(of: connection).flatMap { model.geometry.territories[$0] },
            width: width,
            camera: camera,
            viewport: viewport,
            inset: model.metrics.territoryInset.side,
            unit: model.metrics.unit
        )
    }

    /// Whether one of `lines` may be drawn at `p`: its end, with its casing,
    /// or its line, with its casing, but for where the line passes under a
    /// gate's label (`labels`, padded).
    static func covers(_ lines: [OverLine], labels: [CGRect], _ p: CGPoint) -> Bool {
        let passing = labels.contains { $0.insetBy(dx: 0.75, dy: 0.75).contains(p) }
        return lines.contains { line in
            endReach(line.end, width: line.width)(p, 0.5) || (!passing && distance(p, line.path) <= (line.width + 3) / 2 + 0.75)
        }
    }

    /// Of `lines`, those that pass within 32 points of `point`, each with
    /// only its points that do: what may lie over an end there.
    static func near(_ lines: [OverLine], _ point: CGPoint) -> [OverLine] {
        let area = CGRect(x: point.x - 32, y: point.y - 32, width: 64, height: 64)
        return lines.compactMap { line in
            let path = line.path.filter { area.contains($0) }
            let tip = line.end.tip
            guard !path.isEmpty || area.insetBy(dx: -16, dy: -16).contains(tip) else { return nil }
            return OverLine(id: line.id, width: line.width, path: path, end: line.end)
        }
    }

    /// How far from its tip a line's end reaches, with its casing, and more:
    /// a cross's arm reaches 7 points across and 7 down, and 2.75 more with
    /// its casing; a lifted line's head no more than 12.
    static let endClearance: CGFloat = 14

    /// Where the lines that cross a wall end on screen.
    static func overEnds(_ model: WorldModel, camera: Camera, viewport: CGSize) -> [CGPoint] {
        overLines(model, camera: camera, viewport: viewport).map(\.end.tip)
    }

    /// The names inside which `drawn` and `bare` differ: inside a gate's
    /// label, away from every line's end in `ends`; inside any other name,
    /// anywhere.
    static func drawnInside(_ seen: Seen, _ drawn: Drawn, _ bare: Drawn, ends: [CGPoint]) -> [(frame: CGRect, count: Int, first: [String])] {
        var found: [(frame: CGRect, count: Int, first: [String])] = []
        for (frame, yields) in seen.frames.hard.map({ ($0, false) }) + seen.frames.yielding.map({ ($0, true) }) {
            let (xs, ys) = pixels(inside: frame, drawn)
            var count = 0
            var first: [String] = []
            for y in ys {
                for x in xs {
                    let p = CGPoint(x: (Double(x) + 0.5) / 2, y: (Double(y) + 0.5) / 2)
                    if yields, ends.contains(where: { hypot($0.x - p.x, $0.y - p.y) < endClearance }) { continue }
                    guard differs(drawn.pixels.rgb(x, y), bare.pixels.rgb(x, y)) else { continue }
                    count += 1
                    if first.count < 4 { first.append("(\(x), \(y)): \(drawn.pixels.rgb(x, y)), \(bare.pixels.rgb(x, y))") }
                }
            }
            if count > 0 { found.append((frame, count, first)) }
        }
        return found
    }

    // MARK: - Ends placed out from under names, as the test finds them

    /// How far a casing's round cap reaches past its line's end: half the
    /// line's width and 1.5 points, the casing being 3 points wider than
    /// its line.
    static func cap(_ width: CGFloat) -> CGFloat {
        (width + 3) / 2
    }

    /// How far a cross reaches across or down from its middle, with its
    /// casing: its arms 7 points out, stroked 2.5 wide, their casing 1.5
    /// more each side.
    static let crossReach: CGFloat = 7 + (2.5 + 3) / 2

    /// The least line an end needs behind it to be drawn where it is moved:
    /// an arrowhead's length, 6 points and one and a half line widths or
    /// `head` where it is given, or how far a cross's arms reach from its
    /// middle, 7 points across and 7 down, with their casing.
    static func need(_ kind: Route.End, width: CGFloat, head: CGFloat? = nil) -> CGFloat {
        switch kind {
        case .arrow: head ?? 6 + width * 1.5
        case .wall: 7 * 2.squareRoot() + (2.5 + 3) / 2
        }
    }

    /// Whether a pixel is white, or a level or two off it, as smoothing
    /// leaves the edge of a clip that a shape only touches.
    static func blank(_ c: (Double, Double, Double)) -> Bool {
        min(c.0, c.1, c.2) >= 1 - 3.0 / 255
    }

    /// A straight line from `from` to `to`, ending there in `kind`.
    static func straight(_ from: CGPoint, _ to: CGPoint, _ kind: Route.End?, style: EdgeStyle, width: CGFloat, opacity: Double = 1) -> ConnectionLayer.Line {
        var path = Path()
        path.move(to: from)
        path.addLine(to: to)
        let end = kind.map { ConnectionLayer.LineEnd(kind: $0, tip: to, from: from) }
        return ConnectionLayer.Line(path: path, end: end, style: style, width: width, opacity: opacity)
    }

    /// `lines` drawn as the test expects to see them with no name at all:
    /// each over its casing, by `drawCased`, a faded one in a layer of its
    /// own, faded as one.
    static func drawExpected(_ lines: [ConnectionLayer.Line]) -> some View {
        Canvas { context, _ in
            for line in lines {
                let draw = { (into: GraphicsContext) in
                    ConnectionLayer.drawCased(line.path, end: line.end, style: line.style, width: line.width, casing: Palette.standard.casing, in: into)
                }
                if line.opacity < 1 {
                    var faded = context
                    faded.opacity = line.opacity
                    faded.drawLayer { draw($0) }
                } else {
                    draw(context)
                }
            }
        }
    }

    /// `lines` drawn as the test expects to see them with no name at all,
    /// over white (`drawExpected`).
    static func reference(_ lines: [ConnectionLayer.Line], size: CGSize) throws -> Drawn {
        try WallpaperTests.render(drawExpected(lines), size: size)
    }

    /// `lines` drawn as the test expects names to cut them, with each end
    /// where the line gives it, as ends were drawn before any was moved:
    /// each over its casing, by `drawCased`, a faded one in a layer of its
    /// own, faded as one, nowhere inside `frames`, already padded, nor in
    /// the line's caps beside them (`capsBeside`); and the line and its
    /// casing, but not its end, nowhere inside `gates`, already padded.
    /// With `bands`, the lines are drawn in a layer of their own, and the
    /// gates' bands over them, where they are, but not where an end, with
    /// its casing, lies, as the map's over tier draws them
    /// (`ConnectionLayer.drawBands`).
    static func drawCut(_ lines: [ConnectionLayer.Line], frames: [CGRect], gates: [CGRect] = [], bands: [CGRect] = []) -> some View {
        Canvas { context, _ in
            let outline = { (rects: [CGRect]) -> Path in
                var path = Path()
                for rect in rects { path.addRect(rect) }
                return path
            }
            let drawAll = { (context: GraphicsContext) in
                var context = context
                if !frames.isEmpty { context.clip(to: outline(frames), options: .inverse) }
                for line in lines {
                    var context = context
                    let caps = capsBeside(line, frames: frames, gates: gates)
                    if !caps.isEmpty { context.clip(to: caps, options: .inverse) }
                    let draw = { (into: GraphicsContext) in
                        var under = into
                        if !gates.isEmpty { under.clip(to: outline(gates), options: .inverse) }
                        ConnectionLayer.drawCased(line.path, end: line.end, style: line.style, width: line.width, casing: Palette.standard.casing, in: under, ending: into)
                    }
                    if line.opacity < 1 {
                        var faded = context
                        faded.opacity = line.opacity
                        faded.drawLayer { draw($0) }
                    } else {
                        draw(context)
                    }
                }
            }
            if bands.isEmpty {
                drawAll(context)
            } else {
                context.drawLayer { layer in
                    drawAll(layer)
                    let ends = lines.flatMap { line in line.end.map { ConnectionLayer.endCover($0, width: line.width) } ?? [] }
                    ConnectionLayer.drawBands(bands, under: ends, color: Palette.standard.observed, in: layer)
                }
            }
        }
    }

    /// `lines` drawn over white as the test expects names to cut them
    /// (`drawCut`).
    static func referenceCut(_ lines: [ConnectionLayer.Line], frames: [CGRect], size: CGSize) throws -> Drawn {
        try WallpaperTests.render(drawCut(lines, frames: frames), size: size)
    }

    /// Where the test expects the names to leave out the round cap of a
    /// line's casing, as the README gives it: at each end of `line` whose
    /// line, a cap's reach and a point more back from that end, lies under
    /// a frame, a square around the end as far either way, along the line
    /// and across it. The line runs there from its last point, control
    /// points included, more than a hundredth of a point from the end; an
    /// end with no such point gets a disc, where it lies under a frame. At
    /// the line's start the frames are `frames` and `gates`, at its end
    /// `frames` alone, all already padded.
    static func capsBeside(_ line: ConnectionLayer.Line, frames: [CGRect], gates: [CGRect]) -> Path {
        var points: [CGPoint] = []
        line.path.forEach { element in
            switch element {
            case .move(let to), .line(let to): points.append(to)
            case .quadCurve(let to, let control): points += [control, to]
            case .curve(let to, let control1, let control2): points += [control1, control2, to]
            case .closeSubpath: break
            }
        }
        var caps = Path()
        guard let first = points.first, let last = points.last else { return caps }
        let reach = cap(line.width) + 1
        for (end, others, names) in [(first, points, frames + gates), (last, points.reversed(), frames)] where !names.isEmpty {
            guard let from = others.first(where: { hypot($0.x - end.x, $0.y - end.y) > 0.01 }) else {
                if names.contains(where: { $0.contains(end) }) {
                    caps.addEllipse(in: CGRect(x: end.x - reach, y: end.y - reach, width: reach * 2, height: reach * 2))
                }
                continue
            }
            let length = hypot(end.x - from.x, end.y - from.y)
            let (ox, oy) = ((end.x - from.x) / length * reach, (end.y - from.y) / length * reach)
            guard names.contains(where: { $0.contains(CGPoint(x: end.x - ox, y: end.y - oy)) }) else { continue }
            caps.move(to: CGPoint(x: end.x - oy - ox, y: end.y + ox - oy))
            caps.addLine(to: CGPoint(x: end.x - oy + ox, y: end.y + ox + oy))
            caps.addLine(to: CGPoint(x: end.x + oy + ox, y: end.y - ox + oy))
            caps.addLine(to: CGPoint(x: end.x + oy - ox, y: end.y - ox - oy))
            caps.closeSubpath()
        }
        return caps
    }

    /// Of `line`'s end, drawn at its tip among `frames`, already padded, and
    /// alone near it: the pixels of the end and its casing that lie more
    /// than a point outside every frame, and outside the caps of the line's
    /// casing the frames leave out (`capsBeside`), where `whole`, the line
    /// drawn with no names, marks them; and how many of those `drawn` does
    /// not draw as `whole` does. An end dropped, or drawn anywhere else,
    /// leaves them unlike.
    static func showing(_ line: ConnectionLayer.Line, frames: [CGRect], drawn: Drawn, whole: Drawn) -> (shown: Int, unlike: Int) {
        guard let end = line.end else { return (0, 0) }
        let reach = endReach(end, width: line.width)
        let caps = capsBeside(line, frames: frames, gates: [])
        let box = CGRect(x: end.tip.x - 16, y: end.tip.y - 16, width: 32, height: 32)
        let open = pixels(in: box, drawn) { p in
            reach(p, 0) && !frames.contains { $0.insetBy(dx: -1, dy: -1).contains(p) } && !caps.contains(p)
        }
        let shown = open.filter { !blank(whole.pixels.rgb($0.x, $0.y)) }
        return (shown.count, shown.filter { differs(drawn.pixels.rgb($0.x, $0.y), whole.pixels.rgb($0.x, $0.y)) }.count)
    }

    /// A Bézier piece of 2, 3 or 4 points cut at `t`, its legs divided at
    /// `t` in turn: the points of its part before `t`, the last of them the
    /// point at `t`, and the way the piece runs there.
    static func cut(_ points: [CGPoint], at t: CGFloat) -> (before: [CGPoint], along: CGVector) {
        var level = points
        var before = [points[0]]
        var along = CGVector(dx: 0, dy: 0)
        while level.count > 1 {
            if level.count == 2 { along = CGVector(dx: level[1].x - level[0].x, dy: level[1].y - level[0].y) }
            level = (0..<(level.count - 1)).map { i in
                CGPoint(x: level[i].x + (level[i + 1].x - level[i].x) * t, y: level[i].y + (level[i + 1].y - level[i].y) * t)
            }
            before.append(level[0])
        }
        return (before, along)
    }

    /// Points along a path of straight lines and cubic curves.
    static func sampled(_ path: Path) -> [CGPoint] {
        var points: [CGPoint] = []
        path.forEach { element in
            switch element {
            case .move(let to):
                points.append(to)
            case .line(let to):
                if let last = points.last { points += stride(from: 0.01, through: 1.0, by: 0.01).map { cut([last, to], at: $0).before[1] } }
            case .curve(let to, let c1, let c2):
                if let last = points.last { points += stride(from: 0.005, through: 1.0, by: 0.005).map { cut([last, c1, c2, to], at: $0).before[3] } }
            case .quadCurve, .closeSubpath:
                break
            }
        }
        return points
    }

    /// A path through Bézier pieces of 2, 3 or 4 points.
    static func path(_ pieces: [[CGPoint]]) -> Path {
        var path = Path()
        for (i, piece) in pieces.enumerated() {
            if i == 0 { path.move(to: piece[0]) }
            switch piece.count {
            case 4: path.addCurve(to: piece[3], control1: piece[1], control2: piece[2])
            case 3: path.addQuadCurve(to: piece[2], control: piece[1])
            default: path.addLine(to: piece[1])
            }
        }
        return path
    }

    /// Whether an end drawn at `tip`, pointing along `along`, is drawn
    /// inside `frames`: the end alone, on a stub of its line a hundredth of
    /// a point long, so with the round cap of the line's casing around the
    /// tip, drawn by `drawCased` at twice its size over white, 64 points
    /// square around the tip; and any pixel wholly inside a frame more than
    /// 3 levels in 255 off white in a channel. A pixel the frame's edge
    /// crosses is not looked at, and a shape that only touches a frame is
    /// smoothed into it by a level or two: so an end found drawn in a frame
    /// reaches into it, and one found drawn in none reaches into none by
    /// more than half a point.
    static func inks(_ kind: Route.End, tip: CGPoint, along: CGVector, style: EdgeStyle, width: CGFloat, frames: [CGRect], head: CGFloat? = nil) throws -> Bool {
        let box = CGRect(x: tip.x - 32, y: tip.y - 32, width: 64, height: 64)
        let near = frames.filter { $0.intersects(box) }.map { $0.offsetBy(dx: -box.minX, dy: -box.minY) }
        guard !near.isEmpty else { return false }
        let length = hypot(along.dx, along.dy)
        let (dx, dy) = (along.dx / length, along.dy / length)
        let at = CGPoint(x: 32, y: 32)
        var stub = Path()
        stub.move(to: CGPoint(x: at.x - dx * 0.01, y: at.y - dy * 0.01))
        stub.addLine(to: at)
        let end = ConnectionLayer.LineEnd(kind: kind, tip: at, from: CGPoint(x: at.x - dx, y: at.y - dy), head: head)
        let renderer = ImageRenderer(content: Canvas { context, _ in
            ConnectionLayer.drawCased(stub, end: end, style: style, width: width, casing: Palette.standard.casing, in: context)
        }.frame(width: 64, height: 64).background(Color.white))
        renderer.proposedSize = ProposedViewSize(width: 64, height: 64)
        renderer.scale = 2
        let image = try #require(renderer.cgImage)
        #expect(image.bitsPerComponent == 8 && image.bitsPerPixel == 32)
        let bytes = [UInt8](try #require(image.dataProvider?.data) as Data)
        for frame in near {
            let xs = max(Int((frame.minX * 2).rounded(.up)), 0)..<min(Int((frame.maxX * 2).rounded(.down)), image.width)
            let ys = max(Int((frame.minY * 2).rounded(.up)), 0)..<min(Int((frame.maxY * 2).rounded(.down)), image.height)
            for y in ys {
                for x in xs {
                    let i = y * image.bytesPerRow + x * 4
                    if bytes[i..<(i + 3)].contains(where: { $0 < 252 }) { return true }
                }
            }
        }
        return false
    }

    /// Whether an end of `kind` on a line `width` wide, drawn at `tip` and
    /// pointing along `along`, reaches into any of `frames`, by the sizes
    /// the README gives: the round cap of its line's casing, `cap(width)`
    /// round the tip; an arrowhead with its casing, 1.5 points round it; a
    /// cross's two strokes with their casing, 2.75 points round them. Each
    /// edge and stroke is measured at points a fiftieth of a point apart.
    static func reaches(_ kind: Route.End, tip: CGPoint, along: CGVector, width: CGFloat, frames: [CGRect], head: CGFloat? = nil) -> Bool {
        let away = { (p: CGPoint, r: CGRect) in hypot(max(r.minX - p.x, 0, p.x - r.maxX), max(r.minY - p.y, 0, p.y - r.maxY)) }
        let near = frames.filter { $0.insetBy(dx: -16, dy: -16).contains(tip) }
        guard !near.isEmpty else { return false }
        if near.contains(where: { away(tip, $0) < cap(width) }) { return true }
        let end = ConnectionLayer.LineEnd(kind: kind, tip: tip, from: CGPoint(x: tip.x - along.dx, y: tip.y - along.dy), head: head)
        let strokes: [(CGPoint, CGPoint)]
        let round: CGFloat
        switch kind {
        case .arrow:
            let corners = Self.head(end, width: width)
            strokes = [(corners[0], corners[1]), (corners[1], corners[2]), (corners[2], corners[0])]
            round = 1.5
        case .wall:
            strokes = arms(end)
            round = (2.5 + 3) / 2
        }
        for (a, b) in strokes {
            let count = Int((hypot(b.x - a.x, b.y - a.y) / 0.02).rounded(.up))
            for i in 0...count {
                let s = CGFloat(i) / CGFloat(count)
                let p = CGPoint(x: a.x + (b.x - a.x) * s, y: a.y + (b.y - a.y) * s)
                if near.contains(where: { away(p, $0) < round }) { return true }
            }
        }
        return false
    }

    /// Where the test expects a line's end to be drawn among names.
    enum Placement: Equatable {
        /// At its tip, whole: it reaches into no name there.
        case kept
        /// At its tip, cut by the names it reaches into, as ends were
        /// drawn before they were moved: why.
        case atTip(Why)
        /// Moved back: on the `piece`th piece, at `t`.
        case moved(piece: Int, t: CGFloat)

        /// Whether the end is drawn at its tip, whole or cut.
        var atItsTip: Bool {
            if case .moved = self { false } else { true }
        }
    }

    /// Why an end that reaches into a name, or the margin round one, is
    /// drawn at its tip.
    enum Why: Equatable {
        /// Its line's middle lies in no name, nor in the margin round one,
        /// at its tip or within the end's own length of line behind it: the
        /// end only grazes a name beside its line.
        case grazes
        /// Its line's middle passes through the margin round a name at its
        /// tip or within the end's own length of line behind it, where the
        /// name cuts it, but lies in no name itself there.
        case margin
        /// The nearest place back along the line where the end clears every
        /// name and the margin round it has less line behind it than the
        /// end's own length, or there is none.
        case short
        /// Walking back from the tip, once the line has come out from under
        /// the names and their margins (from the tip, if that lies under
        /// none), it runs under a name or a margin again before that place.
        case farSide
        /// At that place the line runs more than 45 degrees from the way the
        /// end points at its tip, or the end points no way at its tip.
        case turned
    }

    /// The most, in degrees, the test lets a moved end turn from the way it
    /// points at its tip, as the README gives it.
    static let largestTurn: CGFloat = 45

    /// Where an end of `kind` at the end of `pieces` is to be drawn among
    /// names whose own frames are `names`, each with its margin, `padding`
    /// round it, as the test finds it on its own (`reaches`). Kept where it
    /// reaches into no name with its margin at its tip. At its tip, cut,
    /// where its line's middle lies in no name's own frame at the tip, nor
    /// at any point a fiftieth of a point apart within `need` of line
    /// behind it: `margin` where it lies in a margin there, `grazes` where
    /// it lies in none. Otherwise the first place, walking back a twentieth
    /// of a point of line at a time, finer than the code's steps, where it
    /// reaches into no name with its margin, then found between that step
    /// and the one before to a ten-thousandth of a point: moved there, but
    /// at its tip, cut, where that place has less line behind it than
    /// `need`, or there is none (`short`); where a step on the way lies in
    /// a name with its margin once the tip or a step before it has lain in
    /// none (`farSide`); and where the line there runs more than
    /// `largestTurn` degrees, and a billionth of a degree for rounding,
    /// from the way the end points at its tip, from `from`, or from the
    /// last point but one where `from` is not given, or where the end
    /// points no way at all (`turned`).
    static func placement(_ pieces: [[CGPoint]], kind: Route.End, width: CGFloat, names: [CGRect], from: CGPoint? = nil, head: CGFloat? = nil) -> Placement {
        let frames = names.map { $0.insetBy(dx: -padding, dy: -padding) }
        let clear = { (k: Int, t: CGFloat) -> Bool in
            let c = cut(pieces[k], at: t)
            return !reaches(kind, tip: c.before[c.before.count - 1], along: c.along, width: width, frames: frames, head: head)
        }
        guard !clear(pieces.count - 1, 1) else { return .kept }
        // Each piece's length, along it, in fine steps: where along the line
        // a length from its start falls.
        let fine = 4000
        var lengths: [[CGFloat]] = []
        var total: CGFloat = 0
        for piece in pieces {
            var run: [CGFloat] = [total]
            var last = piece[0]
            for i in 1...fine {
                let c = cut(piece, at: CGFloat(i) / CGFloat(fine))
                let p = c.before[c.before.count - 1]
                total += hypot(p.x - last.x, p.y - last.y)
                run.append(total)
                last = p
            }
            lengths.append(run)
        }
        let place = { (s: CGFloat) -> (k: Int, t: CGFloat) in
            let k = lengths.lastIndex { $0[0] <= s } ?? 0
            let run = lengths[k]
            let i = min(run.lastIndex { $0 <= s } ?? 0, fine - 1)
            let span = run[i + 1] - run[i]
            let within = span > 0 ? min(max((s - run[i]) / span, 0), 1) : 0
            return (k, (CGFloat(i) + within) / CGFloat(fine))
        }
        let point = { (s: CGFloat) -> CGPoint in
            let p = place(s)
            return cut(pieces[p.k], at: p.t).before.last ?? .zero
        }
        let under = { (s: CGFloat) in frames.contains { $0.contains(point(s)) } }
        let inName = { (s: CGFloat) in names.contains { $0.contains(point(s)) } }
        let least = need(kind, width: width, head: head)
        // The line's middle, at the tip and behind it for the end's length:
        // in a name itself, or only in the margin round one.
        let looked = Int((min(least, total) / 0.02).rounded(.down))
        let window = (0...looked).map { total - CGFloat($0) * 0.02 }
        guard window.contains(where: inName) else { return .atTip(window.contains(where: under) ? .margin : .grazes) }
        // The way the end points at its tip.
        let last = pieces[pieces.count - 1]
        let tip = last[last.count - 1], behind = from ?? last[last.count - 2]
        let into = CGVector(dx: tip.x - behind.x, dy: tip.y - behind.y)
        var out = !under(total)
        var reached = total
        var s = total - 0.05
        while s >= 0 {
            if !under(s) {
                out = true
            } else if out {
                return .atTip(.farSide)
            }
            let p = place(s)
            guard clear(p.k, p.t) else {
                if s < least { return .atTip(.short) }
                reached = s
                s -= 0.05
                continue
            }
            var (low, high) = (s, reached)
            while high - low > 0.0001 {
                let middle = (low + high) / 2
                let m = place(middle)
                if clear(m.k, m.t) { low = middle } else { high = middle }
            }
            guard low >= least else { return .atTip(.short) }
            let found = place(low)
            let along = cut(pieces[found.k], at: found.t).along
            guard hypot(into.dx, into.dy) > 0 else { return .atTip(.turned) }
            let cosine = (along.dx * into.dx + along.dy * into.dy) / (hypot(along.dx, along.dy) * hypot(into.dx, into.dy))
            guard acos(min(max(cosine, -1), 1)) * 180 / .pi <= largestTurn + 1e-9 else { return .atTip(.turned) }
            return .moved(piece: found.k, t: found.t)
        }
        return .atTip(.short)
    }

    /// How far in degrees the way a line runs at `t` on its `k`th piece is
    /// from the way it runs into its tip, from its last point but one;
    /// positive turning clockwise on the screen.
    static func turn(_ pieces: [[CGPoint]], piece k: Int, t: CGFloat) -> CGFloat {
        let last = pieces[pieces.count - 1]
        let into = atan2(last[last.count - 1].y - last[last.count - 2].y, last[last.count - 1].x - last[last.count - 2].x)
        let along = cut(pieces[k], at: t).along
        var degrees = (atan2(along.dy, along.dx) - into) * 180 / .pi
        while degrees > 180 { degrees -= 360 }
        while degrees < -180 { degrees += 360 }
        return degrees
    }

    /// What renders of the end alone (`inks`) say against `placement`: a
    /// kept end is drawn in no frame at its tip; a moved one in none where
    /// it is placed, and, with `nearer`, in one a point nearer its tip; one
    /// left at its tip and cut, with `nearer`, in one at its tip. What does
    /// not hold. Where the line runs into a frame at a slant, a point
    /// nearer may reach less than half a point into it, and an end may
    /// graze a frame by less than that, which the renders cannot tell.
    static func confirmed(_ pieces: [[CGPoint]], _ placement: Placement, kind: Route.End, style: EdgeStyle, width: CGFloat, frames: [CGRect], nearer checked: Bool = false, head: CGFloat? = nil) throws -> [String] {
        let at = { (k: Int, t: CGFloat) throws -> Bool in
            let c = cut(pieces[k], at: t)
            return try inks(kind, tip: c.before[c.before.count - 1], along: c.along, style: style, width: width, frames: frames, head: head)
        }
        switch placement {
        case .kept:
            return try at(pieces.count - 1, 1) ? ["drawn in a name at its tip"] : []
        case .atTip:
            guard checked else { return [] }
            return try at(pieces.count - 1, 1) ? [] : ["drawn in no name at its tip"]
        case .moved(let k, let t):
            var off: [String] = []
            if try at(k, t) { off.append("drawn in a name where it is placed") }
            guard checked else { return off }
            // A point nearer the tip, along the piece.
            var nearer = t
            var walked: CGFloat = 0
            var last = cut(pieces[k], at: t).before.last ?? .zero
            while walked < 1, nearer < 1 {
                nearer = min(nearer + 0.0005, 1)
                let p = cut(pieces[k], at: nearer).before.last ?? .zero
                walked += hypot(p.x - last.x, p.y - last.y)
                last = p
            }
            if try !at(k, nearer) { off.append("drawn in no name a point nearer its tip") }
            return off
        }
    }

    /// The line through `pieces` drawn with its end where `placement` puts
    /// it: whole, with its end at its tip, which the names may then cut
    /// (`drawCut`); or cut at the place, with its end there, pointing the
    /// way the line runs there.
    static func expectedLine(_ pieces: [[CGPoint]], _ placement: Placement, kind: Route.End, style: EdgeStyle, width: CGFloat, opacity: Double = 1, head: CGFloat? = nil) -> ConnectionLayer.Line {
        switch placement {
        case .kept, .atTip:
            let last = pieces[pieces.count - 1]
            let end = ConnectionLayer.LineEnd(kind: kind, tip: last[last.count - 1], from: last[last.count - 2], head: head)
            return ConnectionLayer.Line(path: path(pieces), end: end, style: style, width: width, opacity: opacity)
        case .moved(let k, let t):
            let c = cut(pieces[k], at: t)
            let tip = c.before[c.before.count - 1]
            let length = hypot(c.along.dx, c.along.dy)
            let from = CGPoint(x: tip.x - c.along.dx / length, y: tip.y - c.along.dy / length)
            return ConnectionLayer.Line(
                path: path(Array(pieces[..<k]) + [c.before]),
                end: ConnectionLayer.LineEnd(kind: kind, tip: tip, from: from, head: head),
                style: style,
                width: width,
                opacity: opacity
            )
        }
    }

    /// One line the over tier draws, as the test reads it from the world:
    /// its pieces on screen, its end, how it looks, how wide, how faded,
    /// and its arrowhead's length where the map shortens it (a line into an
    /// instance, `ConnectionLayer.arrivalEnd`).
    struct RouteLine {
        let id: String
        let pieces: [[CGPoint]]
        let kind: Route.End
        let style: EdgeStyle
        let width: CGFloat
        let opacity: Double
        let head: CGFloat?
        /// Points along it.
        let sampled: [CGPoint]

        init(id: String, pieces: [[CGPoint]], kind: Route.End, style: EdgeStyle, width: CGFloat, opacity: Double, head: CGFloat? = nil) {
            (self.id, self.pieces, self.kind, self.style, self.width, self.opacity, self.head) = (id, pieces, kind, style, width, opacity, head)
            sampled = NameKnockoutTests.sampled(NameKnockoutTests.path(pieces))
        }

        var tip: CGPoint { pieces[pieces.count - 1][3] }
        /// Its end at its tip, as the map draws it.
        var end: ConnectionLayer.LineEnd {
            ConnectionLayer.LineEnd(kind: kind, tip: tip, from: pieces[pieces.count - 1][2], head: head)
        }
        /// As the test reads it, to be looked up beside other lines.
        var overLine: OverLine { OverLine(id: id, width: width, path: sampled, end: end) }
    }

    /// The lines the map draws, each as the test reads it from the world
    /// and the map places it on screen (`ConnectionLayer.drawn`): the over
    /// tier's (`over`), or the under tier's. With no app focused, the lines
    /// that cross a wall are drawn over the panels; with one focused, its
    /// own, 1.4 times as wide, and the rest, faded to 0.16, under them. A
    /// stale line is faded to 0.45.
    static func routeLines(_ model: WorldModel, camera: Camera, viewport: CGSize, over: Bool = true) -> [RouteLine] {
        model.world.connections.compactMap { connection in
            guard model.filter.shows(connection, focus: model.focus), let route = model.routes[connection.id] else { return nil }
            let touches = model.focus.map { connection.from.appID == $0 || connection.to.appID == $0 } ?? false
            let lifted = model.focus != nil && touches
            guard (lifted || (model.focus == nil && connection.crossesWall)) == over else { return nil }
            let health: Device.Health = if case .device(let id) = connection.from { model.index.devices[id]?.health ?? .healthy } else { .healthy }
            let style = EdgeStyle(connection, health: health, palette: .standard)
            let width = style.width * (lifted ? 1.4 : 1)
            let drawn = drawn(model, connection, route, width: width, camera: camera, viewport: viewport)
            return RouteLine(
                id: connection.id,
                pieces: drawn.pieces,
                kind: route.end,
                style: style,
                width: width,
                opacity: (model.focus != nil && !touches ? 0.16 : 1) * (connection.isStale ? 0.45 : 1),
                head: drawn.end?.head
            )
        }
    }

    /// On `drawn`, the end `end` of a line `width` wide through `path`:
    /// wholly inside it, its own colour; just outside it, the casing's;
    /// where `covered` lets nothing else lie over it. What was off, and
    /// how many pixels of each were checked.
    static func endDrawn(_ end: ConnectionLayer.LineEnd, width: CGFloat, colour: (Double, Double, Double), path: [CGPoint], on drawn: Drawn, covered: @escaping (CGPoint) -> Bool) throws -> (off: [String], own: Int, ring: Int) {
        let casing = try paint(Palette.standard.casing)
        let tip = end.tip
        let box = CGRect(x: tip.x - 16, y: tip.y - 16, width: 32, height: 32)
        let beside = { (p: CGPoint) in distance(p, path) > cap(width) + 0.75 && !covered(p) }
        let own: [(x: Int, y: Int)]
        let ring: [(x: Int, y: Int)]
        switch end.kind {
        case .arrow:
            let head = head(end, width: width)
            own = pixels(in: box, drawn) { within(end, width: width, $0) && !covered($0) }
            ring = pixels(in: box, drawn) { (-1.0 ... -0.4).contains(depth($0, in: head)) && beside($0) }
        case .wall:
            let arms = arms(end)
            let reach = { (p: CGPoint) in arms.map { distance(p, $0.0, $0.1) }.min() ?? .infinity }
            own = pixels(in: box, drawn) { within(end, width: width, $0) && hypot($0.x - tip.x, $0.y - tip.y) > 1.5 && !covered($0) }
            ring = pixels(in: box, drawn) { (1.75 ... 2.25).contains(reach($0)) && beside($0) }
        }
        var off: [String] = []
        let unpainted = own.filter { differs(drawn.pixels.rgb($0.x, $0.y), colour) }
        let uncased = ring.filter { differs(drawn.pixels.rgb($0.x, $0.y), casing) }
        if !unpainted.isEmpty { off.append("not its colour at \(unpainted.count) of \(own.count) pixels: \(unpainted.prefix(4))") }
        if !uncased.isEmpty { off.append("no casing at \(uncased.count) of \(ring.count) pixels: \(uncased.prefix(4))") }
        return (off, own.count, ring.count)
    }

    // MARK: - Geometry

    /// The pixels of a drawing at twice its size, within `bounds`, whose
    /// middles `holds`.
    static func pixels(in bounds: CGRect, _ drawn: Drawn, where holds: (CGPoint) -> Bool) -> [(x: Int, y: Int)] {
        let (xs, ys) = pixels(inside: bounds, drawn)
        var found: [(x: Int, y: Int)] = []
        for y in ys {
            for x in xs where holds(CGPoint(x: (Double(x) + 0.5) / 2, y: (Double(y) + 0.5) / 2)) {
                found.append((x, y))
            }
        }
        return found
    }

    /// How far `p` is from the segment from `a` to `b`.
    static func distance(_ p: CGPoint, _ a: CGPoint, _ b: CGPoint) -> CGFloat {
        let (dx, dy) = (b.x - a.x, b.y - a.y)
        let length = dx * dx + dy * dy
        let t = length > 0 ? min(max(((p.x - a.x) * dx + (p.y - a.y) * dy) / length, 0), 1) : 0
        return hypot(p.x - (a.x + t * dx), p.y - (a.y + t * dy))
    }

    /// How far `p` is from a line through `points`.
    static func distance(_ p: CGPoint, _ points: [CGPoint]) -> CGFloat {
        zip(points, points.dropFirst()).reduce(CGFloat.infinity) { min($0, distance(p, $1.0, $1.1)) }
    }

    /// A route on screen, as points along it.
    static func sampled(_ route: Route, camera: Camera, viewport: CGSize) -> [CGPoint] {
        route.segments.flatMap { segment in
            stride(from: 0.0, through: 1.0, by: 0.005).map { camera.screen(segment.point(at: $0), in: viewport) }
        }
    }

    /// The map's arrowhead for a line `width` wide: 6 points long and one
    /// and a half widths, or as long as its end says (`LineEnd.head`), its
    /// base half as wide as it is long.
    static func head(_ end: ConnectionLayer.LineEnd, width: CGFloat) -> [CGPoint] {
        let size = end.head ?? 6 + width * 1.5
        let length = max(hypot(end.tip.x - end.from.x, end.tip.y - end.from.y), 0.001)
        let (dx, dy) = ((end.tip.x - end.from.x) / length, (end.tip.y - end.from.y) / length)
        let base = CGPoint(x: end.tip.x - dx * size, y: end.tip.y - dy * size)
        return [end.tip, CGPoint(x: base.x - dy * size / 2, y: base.y + dx * size / 2), CGPoint(x: base.x + dy * size / 2, y: base.y - dx * size / 2)]
    }

    /// The map's refusal cross: two arms, 7 points out from its tip each
    /// way.
    static func arms(_ end: ConnectionLayer.LineEnd) -> [(CGPoint, CGPoint)] {
        let t = end.tip
        return [(CGPoint(x: t.x - 7, y: t.y - 7), CGPoint(x: t.x + 7, y: t.y + 7)), (CGPoint(x: t.x - 7, y: t.y + 7), CGPoint(x: t.x + 7, y: t.y - 7))]
    }

    /// How far inside the triangle `corners` `p` lies: the distance to its
    /// nearest side, less than nought outside it.
    static func depth(_ p: CGPoint, in corners: [CGPoint]) -> CGFloat {
        let sides = [(corners[0], corners[1]), (corners[1], corners[2]), (corners[2], corners[0])]
        let turns = sides.map { (a, b) in (b.x - a.x) * (p.y - a.y) - (b.y - a.y) * (p.x - a.x) }
        let inside = turns.allSatisfy { $0 >= 0 } || turns.allSatisfy { $0 <= 0 }
        let nearest = sides.map { distance(p, $0.0, $0.1) }.min() ?? 0
        return inside ? nearest : -nearest
    }

    /// Whether `p` lies wholly in an end's own colour: three quarters of a
    /// point inside an arrowhead, or as near a cross's arm's middle.
    static func within(_ end: ConnectionLayer.LineEnd, width: CGFloat, _ p: CGPoint) -> Bool {
        switch end.kind {
        case .arrow: depth(p, in: head(end, width: width)) >= 0.75
        case .wall: arms(end).contains { distance(p, $0.0, $0.1) <= 0.75 }
        }
    }

    /// Whether a point lies on an end or its casing, or within `more`
    /// points of it, with three quarters of a point for smoothing: an
    /// arrowhead's casing is 1.5 points out from its edge, a cross's 2.75
    /// from its arms' middles.
    static func endReach(_ end: ConnectionLayer.LineEnd, width: CGFloat) -> (CGPoint, CGFloat) -> Bool {
        switch end.kind {
        case .arrow:
            let corners = head(end, width: width)
            return { p, more in depth(p, in: corners) >= -(1.5 + 0.75 + more) }
        case .wall:
            let arms = arms(end)
            return { p, more in arms.contains { distance(p, $0.0, $0.1) <= 2.75 + 0.75 + more } }
        }
    }
}
