import CoreGraphics
import Foundation
import Testing
@testable import FarSightCore

/// FarCast's open sheet hung from its button and moved at its depth, in
/// screen points (`FarCastSheet.shift`), and its tail up to the button. The
/// header row and the button's height are given here as numbers: the UI's
/// tests hold the button's height to its font and the drawn row.
@Suite("FarCast's sheet, hung from its button, at its depth")
struct FarCastSheetHangTests {
    typealias Sheet = FarCastSheet

    /// A Mac's free area, 1440 × 900 less the HUD.
    static let free = CGRect(x: 24, y: 84, width: 1392, height: 666)

    /// The wall's side inset, in world units, that the row's inset and the
    /// hang across are worked out from: 160, the inset the band and sheet
    /// below are drawn with (`drawn`), the map's first sizes. These tests
    /// take the band, the sheet and the inset as given, so they keep that
    /// number.
    static let side: CGFloat = 160

    /// The header row's type size at `scale`, as the row draws it.
    static func typeSize(_ scale: CGFloat) -> CGFloat {
        min(max(96 * scale, 13), 28)
    }

    /// A ruler for the button's height: about the bold system font's line
    /// and its padding.
    static func buttonHeight(_ size: CGFloat) -> CGFloat {
        1.51 * size
    }

    /// The cards' width, in world units: the reference size's panel width.
    static let cardWidth: CGFloat = 1120

    /// A header band and its sheet on screen at `scale`, the band's top at
    /// `top`, the sheet's left edge at `left`, given by hand at the map's
    /// first sizes, not taken from the fixture's map: the sheet 1160 × 1072
    /// units, its cards 1120 wide and 20 a side, and 44 + 948 + 3 × 20 + 20
    /// tall (`FarCastSheetTests.borealis`); the band 2840 × 260 units, its
    /// right end the wall's, `side`, 160 units, right of the sheet's.
    static func drawn(_ scale: CGFloat, left: CGFloat = 100, top: CGFloat = 100) -> (band: CGRect, sheet: CGRect) {
        let width = cardWidth + 2 * Sheet.inset
        let band = CGRect(x: left - (2840 - 160 - width) * scale, y: top, width: 2840 * scale, height: 260 * scale)
        return (band, CGRect(x: left, y: band.maxY, width: width * scale, height: 1072 * scale))
    }

    static func shift(_ scale: CGFloat, left: CGFloat = 100, top: CGFloat = 100, reduceMotion: Bool = false) -> Sheet.Shift {
        let (band, sheet) = drawn(scale, left: left, top: top)
        let size = typeSize(scale)
        return Sheet.shift(
            sheet: sheet, band: band, scale: scale, typeSize: size, buttonHeight: buttonHeight(size),
            cardWidth: cardWidth, sideInset: side, free: free, reduceMotion: reduceMotion
        )
    }

    /// The scales from far out to closer than one to one.
    static let scales: [CGFloat] = (0...60).map { 0.02 * pow(100, CGFloat($0) / 60) }

    @Test("it hangs 8 points under its button's foot, moves 48 points at its depth, and never rises within 2 of the button")
    func constants() {
        #expect(Sheet.hangGap == 8)
        #expect(Sheet.depthReach == 48)
        #expect(Sheet.buttonClearance == 2)
    }

    @Test("the button's foot, from the header row's rule: the row the band's height or the type size and 12, ending on the band's foot, the button centred in it")
    func buttonFoot() {
        // Zoomed in, the band outgrows the row's least height.
        let band = CGRect(x: 0, y: 100, width: 2840, height: 260)
        #expect(abs(Sheet.buttonFoot(band: band, typeSize: 28, buttonHeight: 42) - (360 - 130 + 21)) < 1e-12)
        // Far out, the row is the type size and 12 tall, rising over the band.
        let far = CGRect(x: 0, y: 100, width: 142, height: 13)
        #expect(abs(Sheet.buttonFoot(band: far, typeSize: 13, buttonHeight: 19.6) - (113 - 12.5 + 9.8)) < 1e-12)
    }

    @Test("the hang: zoomed in, up so its top is exactly 8 under the button's foot, about 100 points at scale 1; far out, where the gap is under 8, none; never down; and the same wherever the camera pans")
    func hang() {
        var hung = 0
        for scale in Self.scales {
            let (band, sheet) = Self.drawn(scale)
            let foot = Sheet.buttonFoot(band: band, typeSize: Self.typeSize(scale), buttonHeight: Self.buttonHeight(Self.typeSize(scale)))
            let hang = Sheet.hang(sheetTop: sheet.minY, buttonFoot: foot)
            let natural = sheet.minY - foot, gap = sheet.minY + hang - foot
            #expect(hang <= 0, "\(scale)")
            if natural > Sheet.hangGap {
                #expect(abs(gap - Sheet.hangGap) < 1e-9, "\(scale): \(gap)")
                hung += 1
            } else {
                #expect(hang == 0 && gap == natural, "\(scale): \(hang)")
            }
            // Panned anywhere, the same.
            for (left, top) in [(CGFloat(-3000), CGFloat(-800)), (2000, 4000)] {
                let (b, s) = Self.drawn(scale, left: left, top: top)
                let f = Sheet.buttonFoot(band: b, typeSize: Self.typeSize(scale), buttonHeight: Self.buttonHeight(Self.typeSize(scale)))
                #expect(abs(Sheet.hang(sheetTop: s.minY, buttonFoot: f) - hang) < 1e-9, "\(scale)")
            }
        }
        #expect(hung > 20 && hung < Self.scales.count - 10)
        // Far out none, and at scale 1 about 100 points up.
        #expect(Self.shift(0.05).hang == 0 && Self.shift(0.1).hang == 0)
        #expect(abs(Self.shift(1).hang - (-130 + 1.51 * 28 / 2 + 8)) < 1e-9)
        #expect(Sheet.hang(sheetTop: 100, buttonFoot: .nan) == 0)
    }

    @Test("across: the header row stands 160 units in from the band's sides, at most 40 points and at least 10; the sheet hangs right so its right edge stands under the row's end, by nothing from a sixteenth to a quarter scale and farther out, by 160 × scale − 40 points closer, 120 at one to one; the same wherever the camera pans")
    func across() {
        var lined = 0, moved = 0, far = 0
        for scale in Self.scales + [0.0625, 0.25] {
            #expect(abs(Sheet.rowInset(scale: scale, side: Self.side) - min(max(160 * scale, 10), 40)) < 1e-12, "\(scale)")
            let (band, sheet) = Self.drawn(scale)
            let across = Sheet.across(sheet: sheet, band: band, scale: scale, side: Self.side)
            // Where the row ends against the sheet's right edge.
            let end = band.maxX - Sheet.rowInset(scale: scale, side: Self.side) - sheet.maxX
            if scale <= 0.25 + 1e-12 {
                #expect(abs(across) < 1e-9, "\(scale): \(across)")
                if scale >= 0.0625 - 1e-12 {
                    #expect(abs(end) < 1e-9, "\(scale): the row ends \(end) off the sheet's edge")
                    lined += 1
                } else {
                    // Far out the row ends left of the sheet's edge, by
                    // under 10 points, and the sheet stays.
                    #expect(end < 0 && end > -10, "\(scale): \(end)")
                    far += 1
                }
            } else {
                #expect(abs(across - (160 * scale - 40)) < 1e-9, "\(scale): \(across)")
                #expect(abs(sheet.maxX + across - (band.maxX - Sheet.rowInset(scale: scale, side: Self.side))) < 1e-9, "\(scale)")
                moved += 1
            }
            // Panned anywhere, the same.
            for (left, top) in [(CGFloat(-3000), CGFloat(-800)), (2000, 4000)] {
                let (b, s) = Self.drawn(scale, left: left, top: top)
                #expect(abs(Sheet.across(sheet: s, band: b, scale: scale, side: Self.side) - across) < 1e-9, "\(scale)")
            }
            #expect(Self.shift(scale).across == across, "\(scale)")
        }
        #expect(lined > 10 && moved > 10 && far > 10, "\(lined), \(moved), \(far)")
        // 160 × 1 − 40 at one to one; and, for the formula alone, at 2, a
        // scale past the camera's closest.
        #expect(abs(Self.shift(1).across - 120) < 1e-9 && abs(Self.shift(2).across - 280) < 1e-9)
        #expect(Sheet.across(sheet: CGRect(x: 0, y: 0, width: 10, height: 10), band: CGRect(x: CGFloat.nan, y: 0, width: 10, height: 10), scale: 1, side: Self.side) == 0)
    }

    @Test("the depth is worked out from the sheet hung both ways, across and down, and the sheet is moved by the hang and the depth")
    func depthFromTheHungSheet() {
        var checked = 0
        for scale in [CGFloat(0.2), 0.3, 0.6, 1, 2] {
            for (left, top) in [(CGFloat(100), CGFloat(100)), (-900, 300), (700, -400), (1400, 1200)] {
                let shift = Self.shift(scale, left: left, top: top)
                let (_, sheet) = Self.drawn(scale, left: left, top: top)
                let hung = sheet.offsetBy(dx: shift.across, dy: shift.hang)
                let depth = LayerDepth.offset(
                    of: hung, in: Self.free, reach: LayerDepth.Reach(left: shift.reach, right: shift.reach, up: shift.up, down: shift.reach),
                    reduceMotion: false
                )
                #expect(abs(shift.depth.dx - depth.dx) < 1e-9 && abs(shift.depth.dy - depth.dy) < 1e-9, "\(scale) at \(left), \(top): \(shift.depth), not \(depth)")
                #expect(shift.offset == CGVector(dx: shift.across + shift.depth.dx, dy: shift.hang + shift.depth.dy), "\(scale)")
                checked += 1
            }
        }
        #expect(checked == 20)
        // With the sheet hung both ways centred in the free area, it does not
        // move at its depth, though where the map puts it, 120 points left,
        // it would.
        let base = Self.shift(1)
        let (_, sheet) = Self.drawn(1)
        let left = Self.free.midX - sheet.width / 2 - base.across
        let top = 100 + Self.free.midY - (sheet.midY + base.hang)
        let centred = Self.shift(1, left: left, top: top)
        #expect(abs(centred.depth.dx) < 1e-9 && abs(centred.depth.dy) < 1e-9, "\(centred.depth)")
        #expect(abs(centred.offset.dx - 120) < 1e-9 && abs(centred.offset.dy - centred.hang) < 1e-9, "\(centred.offset)")
        let unhung = LayerDepth.offset(
            of: Self.drawn(1, left: left, top: top).sheet.offsetBy(dx: 0, dy: centred.hang), in: Self.free, reach: LayerDepth.Reach(48), reduceMotion: false
        )
        #expect(unhung.dx < -2, "\(unhung)")
    }

    @Test("the depth's ramp, by scale: none at and below the scale the cards turn glances at, an app's glance width over their width, 90 / 402 on an upright phone and 115.2 / 1440 = 0.08 in a 1440-wide window; all of it at and above the scale they turn full at, 0.4; in proportion between")
    func ramp() {
        #expect(MapLevels.full == 0.4)
        // The cards are the screen's width, so a card's drawn width at a
        // scale is that times the screen's width, and it turns a glance at
        // the app's glance width (`MapLevels.glanceWidth`): max(90, 0.08 ×
        // width) points.
        let screens: [(width: CGFloat, start: CGFloat)] = [(402, 90.0 / 402), (1440, 0.08), (Self.cardWidth, 90 / Self.cardWidth)]
        for (width, expected) in screens {
            let start = MapLevels.glanceWidth(screenWidth: width) / width
            #expect(abs(start - expected) < 1e-12, "\(width): \(start)")
            for scale in [0, start / 2, start] {
                #expect(Sheet.depthRamp(scale: scale, cardWidth: width) == 0, "\(width) at \(scale)")
            }
            for scale in [CGFloat(0.4), 0.6, 1] {
                #expect(Sheet.depthRamp(scale: scale, cardWidth: width) == 1, "\(width) at \(scale)")
            }
            // Linear between: a tenth of the way more at each tenth.
            for i in 0...10 {
                let scale = start + (0.4 - start) * CGFloat(i) / 10
                #expect(abs(Sheet.depthRamp(scale: scale, cardWidth: width) - CGFloat(i) / 10) < 1e-12, "\(width) at \(scale)")
            }
        }
        // Under 225 points wide a card turns a glance only past 0.4, 90 /
        // width: none under 0.4 and all of it from there.
        #expect(Sheet.depthRamp(scale: 0.399, cardWidth: 200) == 0 && Sheet.depthRamp(scale: 0.4, cardWidth: 200) == 1)
        // Full as a card's level counts it, within a billionth of 0.4
        // (`PanelLevel.card`): a camera a last bit short of it gets all of
        // it; 1e-6 short, not.
        for width in [CGFloat(402), 1120, 1440, 200] {
            #expect(Sheet.depthRamp(scale: CGFloat(0.4).nextDown, cardWidth: width) == 1, "\(width)")
            #expect(Sheet.depthRamp(scale: 0.4 - 1e-6, cardWidth: width) < 1, "\(width)")
        }
        #expect(Sheet.depthRamp(scale: .nan, cardWidth: Self.cardWidth) == 0)
        // Rising with the zoom.
        var last: CGFloat = -1
        for scale in Self.scales {
            let ramp = Sheet.depthRamp(scale: scale, cardWidth: Self.cardWidth)
            #expect(ramp >= last, "\(scale)")
            last = ramp
        }
        // The shift's reach is the ramp's share of 48: none at the glance's
        // scale, 90 / 1120 for these cards, all of it at 0.4.
        let start = 90 / Self.cardWidth
        #expect(Self.shift(start).reach == 0 && Self.shift(0.4).reach == 48)
        #expect(abs(Self.shift(0.2).reach - 48 * (0.2 - start) / (0.4 - start)) < 1e-9, "\(Self.shift(0.2).reach)")
    }

    @Test("at its depth: none with the hung sheet centred in the free area, within 48 across and down, up only to 2 under its button, held once out of view")
    func depth() {
        var failures: [String] = []
        for scale in [CGFloat(0.15), 0.3, 0.6, 1] {
            let base = Self.shift(scale)
            let (_, sheet) = Self.drawn(scale)
            // Centred: where the sheet's centre, hung both ways, is the free
            // area's.
            let left = Self.free.midX - sheet.width / 2 - base.across
            let top = 100 + (Self.free.midY - (sheet.midY + base.hang) )
            let centred = Self.shift(scale, left: left, top: top)
            #expect(abs(centred.depth.dx) < 1e-9 && abs(centred.depth.dy) < 1e-9, "\(scale): \(centred.depth)")
            #expect(abs(centred.offset.dy - centred.hang) < 1e-9, "\(scale): \(centred.offset)")
            // Every pan across and down, past the travel each way.
            let travel = CGSize(width: Self.free.width / 2 + sheet.width / 2, height: Self.free.height / 2 + sheet.height / 2)
            for i in -12...12 {
                for j in -12...12 {
                    let shift = Self.shift(scale, left: left + travel.width * CGFloat(i) / 10, top: top + travel.height * CGFloat(j) / 10)
                    let rise = shift.buttonFoot + Sheet.buttonClearance
                    let drawnTop = sheet.minY - 100 + top + travel.height * CGFloat(j) / 10 + shift.offset.dy
                    if abs(shift.depth.dx) > shift.reach + 1e-9 || shift.depth.dy > shift.reach + 1e-9 || shift.depth.dy < -shift.up - 1e-9 {
                        failures.append("\(scale) at \(i), \(j): \(shift.depth) beyond \(shift.reach), up \(shift.up)")
                    }
                    if drawnTop < rise - 1e-9 { failures.append("\(scale) at \(i), \(j): top \(drawnTop) over \(rise)") }
                    // Out of view, held at the bounds.
                    if abs(i) > 10, abs(abs(shift.depth.dx) - shift.reach) > 1e-9 { failures.append("\(scale) at \(i): not held, \(shift.depth.dx)") }
                    if j > 10, abs(shift.depth.dy - shift.reach) > 1e-9 { failures.append("\(scale) at \(j): not held, \(shift.depth.dy)") }
                    if j < -10, abs(shift.depth.dy + shift.up) > 1e-9 { failures.append("\(scale) at \(j): not held, \(shift.depth.dy)") }
                }
            }
            // Where it hangs, up is the 8-point gap less 2.
            #expect(base.hang < 0 ? base.up == min(6, base.reach) : true, "\(scale)")
        }
        #expect(failures.isEmpty, "\(failures.count): \(failures.prefix(4))")
        // Where it does not hang, up is the natural gap less 2: a row 40
        // tall, its button 30, 5 above the sheet. At 0.4, where the cards
        // are full, so the reach is all 48 points (`ramp`).
        let band = CGRect(x: 0, y: 100, width: 600, height: 40)
        let sheet = CGRect(x: 2000, y: 140, width: 372, height: 476)
        let shift = Sheet.shift(
            sheet: sheet, band: band, scale: 0.4, typeSize: 20, buttonHeight: 30, cardWidth: Self.cardWidth, sideInset: Self.side, free: Self.free,
            reduceMotion: false
        )
        #expect(shift.hang == 0 && shift.reach == 48 && abs(shift.up - 3) < 1e-12)
        #expect(abs(shift.buttonFoot - 135) < 1e-12)
    }

    @Test("far out, where its cards are markers, it does not move at its depth; under Reduce Motion it hangs but does not move")
    func stillWhereItShould() {
        for (left, top) in [(CGFloat(-2000), CGFloat(-900)), (2500, 1600), (400, 300)] {
            let far = Self.shift(0.08, left: left, top: top)
            #expect(far.depth == .zero && far.reach == 0 && far.hang == 0)
            for scale in [CGFloat(0.3), 1] {
                let moving = Self.shift(scale, left: left, top: top)
                let reduced = Self.shift(scale, left: left, top: top, reduceMotion: true)
                #expect(moving.depth != .zero, "\(scale)")
                #expect(reduced.depth == .zero && reduced.reach == 0 && reduced.up == 0, "\(scale)")
                #expect(reduced.hang == moving.hang && reduced.buttonFoot == moving.buttonFoot, "\(scale)")
            }
        }
    }

    @Test("the hung tail reaches the button's foot, the whole gap, its base 10 to 20 off the corners, its apex under the button's least form however far it stands either side of the base, and stops 1 under the chip it would rise over, but not beside a chip that ends as low as the button")
    func hungTail() throws {
        let sheet = CGRect(x: 100, y: 200, width: 600, height: 500)
        func capsule(gap: CGFloat, trailing: CGFloat = 620) -> CGRect {
            CGRect(x: trailing - 120, y: sheet.minY - gap - 30, width: 120, height: 30)
        }
        // The whole gap, past the old tail's 14 points.
        let tall = try #require(Sheet.tail(sheet: sheet, radius: 10, capsule: capsule(gap: 56), chip: nil, anchorWidth: 40))
        #expect(tall.apex == CGPoint(x: 600, y: 144) && tall.baseY == 200)
        #expect(abs(tall.base.lowerBound - 590) < 1e-9 && abs(tall.base.upperBound - 610) < 1e-9)
        for gap in stride(from: CGFloat(1.5), through: 56, by: 0.5) {
            let tail = try #require(Sheet.tail(sheet: sheet, radius: 10, capsule: capsule(gap: gap), chip: nil, anchorWidth: 40))
            #expect(abs(tail.apex.y - capsule(gap: gap).maxY) < 1e-9, "\(gap)")
            let width = tail.base.upperBound - tail.base.lowerBound
            #expect(width >= 10 - 1e-9 && width <= 20 + 1e-9, "\(gap)")
        }
        // None under 1.5, none with no button.
        #expect(Sheet.tail(sheet: sheet, radius: 10, capsule: capsule(gap: 1.4), chip: nil, anchorWidth: 40) == nil)
        #expect(Sheet.tail(sheet: sheet, radius: 10, capsule: nil, chip: nil, anchorWidth: 40) == nil)
        // Past the sheet's corner, the base keeps off it and the apex is on
        // the anchor, however far: a button held off the band's end, or the
        // depth across, can put the anchor past the clamp.
        let past = try #require(Sheet.tail(sheet: sheet, radius: 10, capsule: capsule(gap: 8, trailing: 900), chip: nil, anchorWidth: 40))
        #expect(past.base.upperBound <= sheet.maxX - 10)
        #expect(abs(past.apex.x - 880) < 1e-9 && abs((past.base.lowerBound + past.base.upperBound) / 2 - 680) < 1e-9)
        let near = try #require(Sheet.tail(sheet: sheet, radius: 10, capsule: capsule(gap: 8, trailing: 735), chip: nil, anchorWidth: 40))
        #expect(abs(near.apex.x - 715) < 1e-9)
        let round = try #require(Sheet.tail(sheet: sheet, radius: 44, capsule: capsule(gap: 8, trailing: 1000), chip: nil, anchorWidth: 20))
        #expect(abs(round.apex.x - 990) < 1e-9 && abs((round.base.lowerBound + round.base.upperBound) / 2 - (sheet.maxX - 54)) < 1e-9)
        // On the base's other side, a button held at the screen's edge or
        // the HUD's over a sheet mostly off the screen: the apex is on the
        // anchor there too, however far.
        for trailing in [CGFloat(0), 60, 125] {
            let left = try #require(Sheet.tail(sheet: sheet, radius: 10, capsule: capsule(gap: 8, trailing: trailing), chip: nil, anchorWidth: 40))
            #expect(abs(left.apex.x - (trailing - 20)) < 1e-9 && abs((left.base.lowerBound + left.base.upperBound) / 2 - 120) < 1e-9, "\(trailing)")
        }
        // Too narrow for a base off both corners.
        #expect(Sheet.tail(sheet: CGRect(x: 0, y: 200, width: 30, height: 100), radius: 10, capsule: capsule(gap: 8), chip: nil, anchorWidth: 40) == nil)
        // A chip it would rise over holds it 1 under the chip.
        let chip = CGRect(x: 560, y: 170, width: 100, height: 25)
        let under = try #require(Sheet.tail(sheet: sheet, radius: 10, capsule: capsule(gap: 40), chip: chip, anchorWidth: 40))
        #expect(under.apex.y == 196)
        // One that leaves it under 1.5: none.
        #expect(Sheet.tail(sheet: sheet, radius: 10, capsule: capsule(gap: 40), chip: chip.offsetBy(dx: 0, dy: 4), anchorWidth: 40) == nil)
        let aside = try #require(Sheet.tail(sheet: sheet, radius: 10, capsule: capsule(gap: 40), chip: chip.offsetBy(dx: -300, dy: 0), anchorWidth: 40))
        #expect(aside.apex.y == 160)
        // A chip beside the button, ending as low, over the tail's base,
        // which keeps off a corner well left of the button, as in a narrow
        // band zoomed in: the tail passes under the chip's foot only at its
        // apex, under the button, so it stays on the button's foot.
        let narrow = CGRect(x: -300, y: 200, width: 460, height: 500)
        let button = CGRect(x: 114, y: 160, width: 86, height: 32)
        for low in [CGFloat(0), 0.25] {
            let beside = CGRect(x: 8, y: 160 + low, width: 89, height: 32)
            for top in [CGFloat(208), 240] {
                let hung = CGRect(x: narrow.minX, y: top, width: narrow.width, height: narrow.height)
                let tail = try #require(Sheet.tail(sheet: hung, radius: 44, capsule: button, chip: beside, anchorWidth: 86), "\(low), \(top)")
                #expect(tail.apex == CGPoint(x: 157, y: 192), "\(low), \(top): \(tail)")
                #expect(tail.base.lowerBound < beside.maxX + 10, "\(low), \(top): \(tail)")
            }
        }
    }
}
