import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures

/// FarCast's open sheet hung from its button and moved at its depth, as the
/// model works it out (`WorldModel.farcastShift`): the button's height from
/// its font against the drawn row, the hang at scale 1, Reduce Motion, the
/// cameras that frame a card or the sheet landing on what is drawn, and a
/// zoom over the sheet keeping the sheet's point under the pointer.
@Suite("FarCast's sheet, hung and at its depth, on the map")
struct FarCastDepthTests {
    typealias Menu = FarCastMenuTests

    static let ids: [String: [SystemRole: String]] = Dictionary(uniqueKeysWithValues: ["atlas", "borealis"].map { instance in
        (instance, [
            .kernel: "\(instance)/farcast-system/technocore", .storage: "\(instance)/farcast-system/datasphere",
            .boundary: "\(instance)/farcast-system/fatline", .monitor: "\(instance)/farcast-system/shrike",
        ])
    })

    /// The open sheet's card for `role`, as drawn at `camera`: where the map
    /// puts it, moved by the sheet's shift.
    static func drawnCard(_ model: WorldModel, _ role: SystemRole, at camera: Camera) throws -> CGRect {
        let card = try #require(model.farcastSheet?.cards[role])
        let shift = try #require(model.farcastShift(at: camera))
        return camera.screen(card, in: model.viewport).offsetBy(dx: shift.offset.dx, dy: shift.offset.dy)
    }

    /// The open sheet's header row and the sheet as drawn at `camera`: the
    /// row from its button's top to its foot (`FarCastSheet.buttonFoot`),
    /// across the drawn sheet's width, and the sheet moved by its shift.
    static func drawnSheet(_ model: WorldModel, at camera: Camera) throws -> (row: CGRect, sheet: CGRect) {
        let frame = try #require(model.farcastSheet).frame
        let shift = try #require(model.farcastShift(at: camera))
        let sheet = camera.screen(frame, in: model.viewport).offsetBy(dx: shift.offset.dx, dy: shift.offset.dy)
        let height = FarCastButton.height(size: TerritoryLabel.size(at: camera.scale, unit: model.metrics.unit))
        return (CGRect(x: sheet.minX, y: shift.buttonFoot - height, width: sheet.width, height: height), sheet)
    }

    /// A camera at `scale` that draws `point`, a world point of the open
    /// sheet, at the middle of the screen as the sheet is drawn, for a test
    /// that draws the sheet in a viewport of its own. The model works the
    /// sheet's depth out in its own viewport, which knows nothing of that
    /// one, so it is turned off (`WorldModel.reduceMotion`); the camera
    /// takes the hang, across and down, the same wherever the camera is at
    /// one scale.
    static func still(_ model: WorldModel, on point: CGPoint, scale: CGFloat) throws -> Camera {
        model.reduceMotion = true
        let shift = try #require(model.farcastShift(at: Camera(center: point, scale: scale)))
        return Camera(center: CGPoint(x: point.x + shift.across / scale, y: point.y + shift.hang / scale), scale: scale)
    }

    /// The open sheet as the layer draws it at `camera` in `viewport`, with
    /// `header`: by the model's shift (`WorldModel.farcastShift`).
    static func layout(
        _ model: WorldModel, at camera: Camera, viewport: CGSize, header: FarCastSheetLayer.HeaderRow? = nil
    ) throws -> FarCastSheetLayer.Layout {
        FarCastSheetLayer.layout(
            try #require(model.farcastSheet), camera: camera, viewport: viewport, screenWidth: viewport.width, metrics: model.metrics,
            header: header, shift: model.farcastShift(at: camera), sides: model.cardSides
        )
    }

    /// The screen's scale the drawn frames are rounded to: a Retina Mac's,
    /// an iPhone's. An offscreen render lays out at 1x unless told, and
    /// rounds each frame's edges to whole points there.
    #if os(macOS)
    static let displayScale: CGFloat = 2
    #else
    static let displayScale: CGFloat = 3
    #endif

    /// How far apart two points are, in points.
    static func distance(_ a: CGPoint, _ b: CGPoint) -> CGFloat {
        hypot(a.x - b.x, a.y - b.y)
    }

    @Test("the button is drawn as tall as its font and padding say, and its foot where the header row's rule puts it, within half a point; the chip beside it no taller")
    func buttonHeight() throws {
        let world = try Fixtures.world()
        let instance = try #require(world.instances.first { $0.id == "atlas" })
        let glance = HeaderLadderTests.glance(world, "atlas")
        // atlas's header band as the model lays it out, drawn at each scale,
        // cut to 1600 points across.
        let model = WorldModel(world: world)
        let header = try #require(model.geometry.territories["atlas"]).header
        var checked = 0
        for scale in [CGFloat(0.12), 0.15, 0.2, 0.25, 0.3, 0.6, 1] {
            let size = TerritoryLabel.size(at: scale, unit: model.metrics.unit)
            let rect = CGRect(x: 20, y: 30, width: min(header.width * scale, 1600), height: header.height * scale)
            let label = TerritoryLabel(instance: instance, rect: rect, scale: scale, metrics: model.metrics, glance: glance) {}
            let published = HeaderLadderTests.Published()
            let canvas = CGSize(width: rect.maxX + 60, height: rect.maxY + 60)
            let renderer = ImageRenderer(content: label
                .frame(width: canvas.width, height: canvas.height, alignment: .topLeading)
                .overlayPreferenceValue(HeaderFrames.self) { frames in
                    GeometryReader { proxy in published.record(frames, in: proxy) }
                }
                .environment(\.displayScale, Self.displayScale))
            renderer.proposedSize = ProposedViewSize(canvas)
            renderer.scale = Self.displayScale
            _ = try #require(renderer.cgImage)
            let button = try #require(published.frames.first { $0.part == .button }, "\(scale): no button")
            let height = FarCastButton.height(size: size)
            #expect(abs(button.rect.height - height) <= 0.5, "\(scale): drawn \(button.rect.height), measured \(height)")
            let foot = FarCastSheet.buttonFoot(band: rect, typeSize: size, buttonHeight: height)
            #expect(abs(button.rect.maxY - foot) <= 0.5, "\(scale): drawn foot \(button.rect.maxY), the rule's \(foot)")
            // The chip, from the same font and padding, is no taller, so the
            // header row stands where the button does
            // (`WorldModel.farcastHeaderRow`).
            let chip = try #require(published.frames.first { $0.part == .chip }, "\(scale): no chip")
            #expect(chip.rect.height <= button.rect.height + 0.5 && chip.rect.minY >= button.rect.minY - 0.5, "\(scale): chip \(chip.rect), button \(button.rect)")
            checked += 1
        }
        #expect(checked == 7)
    }

    /// The map without its HUD as `model`'s camera shows it, laid out and
    /// drawn at 2x, so a frame is rounded to half a point, and the header
    /// frames its labels published.
    static func drawnMap(_ model: WorldModel) throws -> (drawn: NameKnockoutTests.Drawn, published: HeaderLadderTests.Published) {
        let published = HeaderLadderTests.Published()
        let map = WorldViewport(model: model, wallpapers: [])
            .overlayPreferenceValue(HeaderFrames.self) { frames in
                GeometryReader { proxy in published.record(frames, in: proxy) }
            }
            .environment(\.displayScale, 2)
        return (try WallpaperTests.render(map, size: model.viewport), published)
    }

    /// The camera at `scale` that puts the open sheet's centre, as drawn,
    /// hung from its button across and down, `offset` from the free area's
    /// centre, in points: where `offset` is zero, the sheet does not move
    /// at its depth.
    static func camera(_ model: WorldModel, scale: CGFloat, offset: CGSize = .zero) throws -> Camera {
        let sheet = try #require(model.farcastSheet).frame
        let free = model.bounds.free, viewport = model.viewport
        let shift = try #require(model.farcastShift(at: Camera(center: CGPoint(x: sheet.midX, y: sheet.midY), scale: scale)))
        return Camera(
            center: CGPoint(
                x: sheet.midX - (free.midX + offset.width - viewport.width / 2 - shift.across) / scale,
                y: sheet.midY - (free.midY + offset.height - viewport.height / 2 - shift.hang) / scale
            ),
            scale: scale
        )
    }

    @Test("drawn on the map, on a Mac: with the hung sheet centred in the free area, its top 8 points under its button's drawn foot, within 1; panned, 8 and the depth; its tail's apex on that foot, under the button's least form, leaning as far as the depth takes the sheet, and the tail and the ground drawn where the layout puts them; the layer tells the model the header rows")
    func drawnHang() throws {
        let screen = Menu.mac
        var checked: [String] = []
        // Centred; panned right and down; and left, the last so far that
        // its button's least form stands past the sheet's corner by more
        // than the tail's least lean, 10. At 0.4 and 0.5, where the cards
        // are full and the sheet moves its whole reach (`depthRamp`).
        let pans = [(CGFloat(0.5), CGSize.zero), (0.4, .zero), (0.5, CGSize(width: 150, height: 60)), (0.4, CGSize(width: -120, height: 40)), (0.4, CGSize(width: -500, height: 40))]
        for (scale, offset) in pans {
            let at = "at \(scale), \(offset)"
            let model = try Menu.model(screen)
            model.toggleFarCast("borealis")
            let goal = try Self.camera(model, scale: scale, offset: offset)
            try RenderHarness.put(model, at: goal.center, scale: scale)
            let camera = model.camera
            let shift = try #require(model.farcastShift(at: camera))
            try #require(shift.hang < -5 && shift.reach == FarCastSheet.depthReach, "\(at): \(shift)")
            if offset == .zero {
                #expect(abs(shift.depth.dx) < 1e-6 && abs(shift.depth.dy) < 1e-6, "\(at): \(shift.depth)")
            } else {
                #expect(shift.depth.dx * offset.width > 1 && shift.depth.dy > 1, "\(at): \(shift.depth)")
            }
            let (open, published) = try Self.drawnMap(model)
            let chip = try #require(published.frames.first { $0.instance == "borealis" && $0.part == .chip }, "\(at)")
            let button = try #require(published.frames.first { $0.instance == "borealis" && $0.part == .button }, "\(at): the button is folded")
            // The layer told the model the rows it drew from.
            let told = try #require(model.headerRows["borealis"], "\(at): the model was told no header row")
            #expect(told.button.map { NameKnockoutTests.same($0, button.rect) } == true && told.anchorWidth == button.anchorWidth, "\(at): \(told)")
            let row = FarCastSheetLayer.HeaderRow(chip: chip.rect, button: button.rect, anchorWidth: button.anchorWidth)
            let layout = try Self.layout(model, at: camera, viewport: screen, header: row)
            let tail = try #require(layout.tail, "\(at): no tail")
            // The gap: 8, and the depth down.
            let gap = layout.ground.minY - button.rect.maxY
            #expect(abs(gap - FarCastSheet.hangGap - shift.depth.dy) <= 1, "\(at): the gap is \(gap), the depth \(shift.depth.dy)")
            // The tail: its apex on the button's foot, under its least form.
            #expect(abs(tail.apex.y - button.rect.maxY) < 1e-9 && abs(tail.apex.x - (button.rect.maxX - button.anchorWidth / 2)) < 1e-9, "\(at): \(tail), \(button.rect)")
            #expect(tail.baseY == layout.ground.minY)
            // A zoom over the tail keeps the sheet's own point under the
            // pointer, as over its ground: the model reads the rows the
            // layer drew from. Beside the tail, the map's.
            let middle = (tail.base.lowerBound + tail.base.upperBound) / 2, half = (tail.base.upperBound - tail.base.lowerBound) / 2
            let inTail = CGPoint(x: tail.apex.x + 0.7 * (middle - tail.apex.x), y: tail.apex.y + 0.7 * (tail.baseY - tail.apex.y))
            #expect(model.farcastSheetPoint(under: inTail, at: camera) != nil, "\(at): \(inTail), in the tail")
            let besideTail = CGPoint(x: inTail.x + 0.7 * half + 4, y: inTail.y)
            #expect(model.farcastSheetPoint(under: besideTail, at: camera) == nil, "\(at): \(besideTail), beside the tail")

            // Drawn: closed, at the same camera, the map alone.
            model.toggleFarCast("borealis")
            try #require(model.farcastSheet == nil && model.camera == camera, "\(at): closing moved the camera")
            let (closed, _) = try Self.drawnMap(model)
            // Changed by more than 12 levels in a channel: an offscreen
            // render may draw a faint halo, up to about 5 levels, round the
            // glass, in a test run that has hosted a window before.
            func changed(_ p: CGPoint) -> Bool {
                let a = open.pixels.rgb(Int(p.x * 2), Int(p.y * 2)), b = closed.pixels.rgb(Int(p.x * 2), Int(p.y * 2))
                return max(abs(a.0 - b.0), abs(a.1 - b.1), abs(a.2 - b.2)) > 12.0 / 255
            }
            // The tail's two sides, from its apex to its base: its outline
            // drawn on each (an offscreen render does not draw the glass
            // inside it as a window does), and 4 points out from each, above
            // the ground, the map as it was closed.
            for (end, other) in [(tail.base.lowerBound, tail.base.upperBound), (tail.base.upperBound, tail.base.lowerBound)] {
                let run = CGVector(dx: end - tail.apex.x, dy: tail.baseY - tail.apex.y)
                let length = hypot(run.dx, run.dy)
                var out = CGVector(dx: run.dy / length, dy: -run.dx / length)
                if out.dx * (other - end) > 0 { out = CGVector(dx: -out.dx, dy: -out.dy) }
                for f in [0.2, 0.4, 0.6, 0.8] as [CGFloat] {
                    let p = CGPoint(x: tail.apex.x + f * run.dx, y: tail.apex.y + f * run.dy)
                    #expect(changed(p), "\(at): the tail's side is not drawn at \(p)")
                    let q = CGPoint(x: p.x + 4 * out.dx, y: p.y + 4 * out.dy)
                    if q.y < layout.ground.minY - 2 { #expect(!changed(q), "\(at): drawn beside the tail at \(q)") }
                }
            }
            // The ground's top, away from the tail, on screen: nothing drawn
            // above it, its outline on it. The sheet, the window's width and
            // 40 more, panned far left runs off the screen's left edge.
            let left = max(layout.ground.minX, 0) + 80, right = min(layout.ground.maxX, screen.width) - 80
            let x = abs(left - tail.apex.x) > 60 ? left : right
            let first = stride(from: layout.ground.minY - 6, through: layout.ground.minY + 3, by: 0.5).first { changed(CGPoint(x: x, y: $0)) }
            let edge = try #require(first, "\(at): the ground's top is not drawn at x \(x)")
            #expect(abs(edge - layout.ground.minY) <= 1, "\(at): drawn from \(edge), the layout's top \(layout.ground.minY)")
            checked.append("\(at): gap \(gap), drawn from \(edge - button.rect.maxY)")
        }
        #expect(checked.count == pans.count, "\(checked)")
    }

    @Test("zoomed in to one to one, the sheet hangs from its button across too: with the header band's right end on screen its right edge is on the button's drawn trailing end within a point, moved only at its depth, and its tail's apex on the button's foot under its least form, leaning, at rest, by no more than keeps its base off the sheet's rounded corner, and by at most the reach and 10 more as it moves; in a band so narrow the tail's base stands within 10 of the chip, the apex stays on the button's foot; with the button held at the screen's edge the sheet hangs across as far; under Reduce Motion it hangs and does not move")
    func hungAcross() throws {
        let screen = Menu.mac
        var checked = 0, held = 0, nearChip = 0
        for instance in ["atlas", "borealis"] {
            // One to one is the closest the camera goes: nothing is drawn
            // larger, so no closer scale is tried.
            for scale in [CGFloat(1)] {
                // Where the header row ends on screen, the band's right end
                // less 40 points: near the screen's left edge, the chip held
                // there, left of the free area's centre, right of it, and 40
                // points in from the screen's right edge; and past the edge,
                // where the button is held 8 points in from it.
                for end in [CGFloat(200), 230, 700, 1100, 1400, 2400] {
                    let at = "\(instance) at \(scale), \(end)"
                    let model = try Menu.model(screen)
                    model.toggleFarCast(instance)
                    let sheet = try #require(model.farcastSheet).frame
                    let wall = try #require(model.geometry.territories[instance]).frame.maxX
                    // The wall's side inset on screen is past the row's
                    // 40-point clamp at one to one, so the row ends 40
                    // points in from the band's right end.
                    let side = model.metrics.territoryInset.side
                    let inset = FarCastSheet.rowInset(scale: scale, side: side)
                    try #require(side * scale >= 40 && inset == 40, "\(at): \(inset)")
                    let center = CGPoint(x: wall - (end + inset - screen.width / 2) / scale, y: sheet.minY - (450 - screen.height / 2) / scale)
                    try RenderHarness.put(model, at: center, scale: scale)
                    let camera = model.camera
                    let (_, published) = try Self.drawnMap(model)
                    let chip = published.frames.first { $0.instance == instance && $0.part == .chip }
                    let button = try #require(published.frames.first { $0.instance == instance && $0.part == .button }, "\(at): the button is folded")
                    let row = FarCastSheetLayer.HeaderRow(chip: chip?.rect, button: button.rect, anchorWidth: button.anchorWidth)
                    let isHeld = end > screen.width - 8
                    if isHeld {
                        try #require(abs(button.rect.maxX - (screen.width - 8)) <= 1, "\(at): the button ends at \(button.rect.maxX)")
                        held += 1
                    } else {
                        try #require(abs(button.rect.maxX - end) <= 1, "\(at): the button ends at \(button.rect.maxX)")
                    }
                    if end < 300 {
                        try #require(abs((chip?.rect.minX ?? 0) - 8) <= 1, "\(at): the chip is not held at the screen's edge, \(String(describing: chip))")
                    }
                    let world = camera.screen(sheet, in: screen)
                    for reduceMotion in [false, true] {
                        model.reduceMotion = reduceMotion
                        let shift = try #require(model.farcastShift(at: camera))
                        try #require(shift.hang < -50 && shift.reach == (reduceMotion ? 0 : FarCastSheet.depthReach), "\(at): \(shift)")
                        // Across by side × scale − 40, held or not: from the
                        // band, never the button's drawn frame.
                        #expect(abs(shift.across - (side * scale - inset)) < 1e-9, "\(at), \(reduceMotion): \(shift.across)")
                        let layout = try Self.layout(model, at: camera, viewport: screen, header: row)
                        #expect(abs(layout.ground.maxX - (world.maxX + shift.across + shift.depth.dx)) < 1e-9, "\(at), \(reduceMotion): \(layout.ground)")
                        if !isHeld {
                            // The drawn right edge on the button's trailing
                            // end, but for the depth across.
                            #expect(abs(layout.ground.maxX - shift.depth.dx - button.rect.maxX) <= 1, "\(at), \(reduceMotion): edge \(layout.ground.maxX), depth \(shift.depth.dx), button \(button.rect)")
                        }
                        let tail = try #require(layout.tail, "\(at), \(reduceMotion): no tail")
                        let anchor = button.rect.maxX - button.anchorWidth / 2
                        #expect(abs(tail.apex.x - anchor) < 1e-9, "\(at), \(reduceMotion): apex \(tail.apex), button \(button.rect)")
                        // On the button's foot, the chip beside it ending as
                        // low.
                        #expect(abs(tail.apex.y - button.rect.maxY) < 1e-9, "\(at), \(reduceMotion): apex \(tail.apex), button \(button.rect)")
                        #expect(tail.baseY == layout.ground.minY && layout.ground.minY > button.rect.maxY + 1)
                        if let chip, min((tail.base.lowerBound + tail.base.upperBound) / 2, tail.apex.x) - 10 < chip.rect.maxX { nearChip += 1 }
                        // The tail's base keeps the ground's radius (30 at one
                        // to one) and 10 off its corner, so beside the button
                        // it stands more than 10 right of the chip the map
                        // draws; a chip as wide as a long instance name makes
                        // it, ending a point before the button and as low,
                        // stands within 10 of it, and the apex stays on the
                        // button's foot under its least form.
                        if let chip {
                            let wide = CGRect(x: chip.rect.minX, y: chip.rect.minY, width: button.rect.minX - 1 - chip.rect.minX, height: chip.rect.height)
                            let widened = try Self.layout(
                                model, at: camera, viewport: screen,
                                header: FarCastSheetLayer.HeaderRow(chip: wide, button: button.rect, anchorWidth: button.anchorWidth)
                            )
                            let beside = try #require(widened.tail, "\(at), \(reduceMotion): no tail beside the wide chip")
                            #expect(abs(beside.apex.x - anchor) < 1e-9 && abs(beside.apex.y - button.rect.maxY) < 1e-9, "\(at), \(reduceMotion): apex \(beside.apex), button \(button.rect)")
                            if min((beside.base.lowerBound + beside.base.upperBound) / 2, beside.apex.x) - 10 < wide.maxX { nearChip += 1 }
                        }
                        // At rest, past the base's clamp by at most the
                        // corner's radius and 10 less half the least form;
                        // moving, by the depth's reach and 10 more.
                        let base = (tail.base.lowerBound + tail.base.upperBound) / 2, lean = abs(tail.apex.x - base)
                        let corner = max(0, layout.radius + 10 - button.anchorWidth / 2)
                        #expect(lean <= shift.reach + 10 + corner + 1e-9, "\(at), \(reduceMotion): lean \(lean), reach \(shift.reach), corner \(corner)")
                        if !isHeld, reduceMotion {
                            #expect(lean <= corner + 1, "\(at): lean \(lean) with no depth, corner \(corner)")
                        }
                        checked += 1
                    }
                }
            }
        }
        // Two instances, six row ends, each with and without Reduce Motion;
        // one row end of each instance held.
        #expect(checked == 24 && held == 2, "\(checked) checked, \(held) held")
        // The band beside the wide chip is narrow enough: the old rule would
        // have held the apex 1 under the chip there.
        #expect(nearChip > 0, "\(nearChip)")
    }

    @Test("with the button held at the HUD's edge, short of World and Jump, the band's right end past them, the tail's apex stays on the button's foot under its least form, however far right of it the hung sheet's base stands; with and without Reduce Motion")
    func heldAtTheHUD() throws {
        let screen = Menu.mac
        let region = CGRect(x: 1240, y: 20, width: 176, height: 44)
        var far = 0, checked = 0
        for instance in ["atlas", "borealis"] {
            for (scale, end) in [(CGFloat(0.3), CGFloat(1700)), (0.4, 1800), (0.5, 1900), (0.7, 2100)] {
                let at = "\(instance) at \(scale), \(end)"
                let model = try Menu.model(screen)
                model.hudRegions["top buttons"] = region
                model.toggleFarCast(instance)
                let territory = try #require(model.geometry.territories[instance])
                let band = territory.header
                let inset = FarCastSheet.rowInset(scale: scale, side: model.metrics.territoryInset.side)
                // The row ends at `end`, its button's foot 60 points down,
                // the row over World and Jump.
                let size = TerritoryLabel.size(at: scale, unit: model.metrics.unit)
                let rowHeight = max(band.height * scale, size + 12), buttonHeight = FarCastButton.height(size: size)
                let bandFoot = 60 + rowHeight / 2 - buttonHeight / 2
                let center = CGPoint(x: territory.frame.maxX - (end + inset - screen.width / 2) / scale, y: band.maxY - (bandFoot - screen.height / 2) / scale)
                try RenderHarness.put(model, at: center, scale: scale)
                let camera = model.camera
                let (_, published) = try Self.drawnMap(model)
                let chip = published.frames.first { $0.instance == instance && $0.part == .chip }
                let button = try #require(published.frames.first { $0.instance == instance && $0.part == .button }, "\(at): the button is folded")
                try #require(abs(button.rect.maxX - (region.minX - 8)) <= 1, "\(at): the button ends at \(button.rect.maxX)")
                try #require(button.rect.minY < region.maxY && button.rect.maxY > region.minY, "\(at): the row is not over World and Jump, \(button.rect)")
                let row = FarCastSheetLayer.HeaderRow(chip: chip?.rect, button: button.rect, anchorWidth: button.anchorWidth)
                for reduceMotion in [false, true] {
                    model.reduceMotion = reduceMotion
                    let layout = try Self.layout(model, at: camera, viewport: screen, header: row)
                    try #require(layout.ground.minX < screen.width, "\(at), \(reduceMotion): the sheet is off the screen, \(layout.ground)")
                    let tail = try #require(layout.tail, "\(at), \(reduceMotion): no tail")
                    let anchor = button.rect.maxX - button.anchorWidth / 2
                    #expect(abs(tail.apex.x - anchor) < 1e-9 && abs(tail.apex.y - button.rect.maxY) < 1e-9, "\(at), \(reduceMotion): apex \(tail.apex), button \(button.rect)")
                    #expect(tail.apex.x >= button.rect.minX && tail.apex.x <= button.rect.maxX, "\(at), \(reduceMotion): apex \(tail.apex), button \(button.rect)")
                    if tail.base.lowerBound > button.rect.maxX { far += 1 }
                    checked += 1
                }
            }
        }
        #expect(checked == 16)
        // The case the review found: the base right of the button's
        // trailing end.
        #expect(far > 0, "\(far)")
    }

    @Test(
        "on the Mac, a hit test finds the card drawn under the point, hung and at its depth: with TechnoCore's card framed, TechnoCore above its world rect, and DataSphere where TechnoCore's world rect is",
        .enabled(if: LegendFilterTests.onTheMac, "NSHostingView's accessibility tree; an iOS test run has no window scene")
    )
    func hitTestsFollowTheDrawing() throws {
        #if os(macOS)
        try HitTestTests.asAssistiveClient {
            let size = Menu.mac
            let model = try Menu.model(size)
            model.toggleFarCast("atlas")
            model.show(.card(try #require(Self.ids["atlas"]?[.kernel])))
            let camera = model.camera
            let shift = try #require(model.farcastShift(at: camera))
            try #require(shift.offset.dy < -40, "\(shift.offset)")
            let layout = try Self.layout(model, at: camera, viewport: size)
            let tree = HitTestTests.Tree(WorldScreen(model: model, library: WallpaperLibrary(seed: 1, builtIn: nil)), size: size)
            let unmoved = model.camera == camera
            #expect(unmoved, "the window moved the camera")
            // TechnoCore's card, 215 units at one to one, lowered until its
            // header row's top is 12 points under the top HUD's foot, the
            // free area's top (84) where none was recorded as it was framed:
            // the row, about 42 tall, from 96, and the card under it, its
            // 8-point hang, the title band's 44 and the sheet's depth, from
            // about 190; DataSphere's 20 under it, 263 tall, and FatLine's
            // and Shrike's under that: the sheet draws its cards inside the
            // screen grown by 60 (960).
            let (_, cards) = try HitTestTests.sheetElements(tree, model, "atlas", drawn: FarCastSheet.order)
            let kernel = try #require(layout.cards[.kernel]), storage = try #require(layout.cards[.storage])
            let world = camera.screen(try #require(model.farcastSheet?.cards[.kernel]), in: size)
            // Inside the drawn card, above its world rect: the card.
            let top = CGPoint(x: kernel.midX, y: kernel.minY + 40)
            try #require(!world.contains(top), "\(top) in \(world)")
            let onTop = tree.hit(top), isKernel = onTop === cards[.kernel]
            #expect(isKernel, "\(top) finds \(HitTestTests.Tree.describe(onTop))")
            // Inside its world rect, on DataSphere's card as drawn:
            // DataSphere.
            let below = CGPoint(x: storage.midX, y: storage.minY + 10)
            try #require(world.contains(below) && !kernel.contains(below), "\(below): \(world), \(kernel)")
            let under = tree.hit(below), isStorage = under === cards[.storage]
            #expect(isStorage, "\(below) finds \(HitTestTests.Tree.describe(under))")
        }
        #endif
    }

    @Test(
        "on the Mac, a click on a glance where it is drawn, at its depth, frames it: on its side past its world rect and the sheet's, where the map would take the click",
        .enabled(if: LegendFilterTests.onTheMac, "a window ordered in takes the clicks; an iOS test run has no window scene")
    )
    func glanceClickFollowsTheDrawing() throws {
        #if os(macOS)
        try HitTestTests.asAssistiveClient {
            let size = Menu.mac
            let model = try Menu.model(size)
            model.toggleFarCast("borealis")
            // Glances, the sheet's middle 0.6 of its travel right of the
            // free area's: drawn about 20 points right of its world rect.
            let scale: CGFloat = 0.25
            let sheet = try #require(model.farcastSheet)
            let travel = model.bounds.free.width / 2 + sheet.frame.width * scale / 2
            let goal = try Self.camera(model, scale: scale, offset: CGSize(width: 0.6 * travel, height: 0))
            try RenderHarness.put(model, at: goal.center, scale: scale)
            let camera = model.camera
            let shift = try #require(model.farcastShift(at: camera))
            try #require(shift.depth.dx > 15, "\(shift)")
            let layout = try Self.layout(model, at: camera, viewport: size)
            let drawn = try #require(layout.cards[.storage])
            try #require(layout.levels[.storage] == .glance)
            let clicks = HUDTargetTests.Clicks(WorldScreen(model: model, library: WallpaperLibrary(seed: 1, builtIn: nil)), size: size)
            defer { clicks.close() }
            clicks.settle()
            try #require(model.camera == camera && model.farcastSurface?.target == nil, "\(model.camera)")
            // 5 points inside its right edge as drawn: right of its world
            // rect and of the sheet's world frame.
            let point = CGPoint(x: drawn.maxX - 5, y: drawn.midY)
            try #require(!camera.screen(sheet.frame, in: size).contains(point), "\(point)")
            try clicks.click(point)
            clicks.wait { model.farcastSurface?.target != nil }
            #expect(model.farcastSurface == WorldModel.FarCastOpen(instance: "borealis", target: .storage, viaAlert: false), "\(String(describing: model.farcastSurface))")
        }
        #endif
    }

    @Test("in a Mac window 1440 × 900 at scale 1 the sheet hangs about 124 points up, its top 8 under its button's foot, and 140 points right, the wall's side inset less the row's; far out it does not hang; under Reduce Motion it hangs and does not move")
    func hangOnTheMac() throws {
        let model = try Menu.model()
        model.toggleFarCast("borealis")
        let sheet = try #require(model.farcastSheet)
        let close = Camera(center: CGPoint(x: sheet.frame.midX + 300, y: sheet.frame.minY + 200), scale: 1)
        let shift = try #require(model.farcastShift(at: close))
        // The sheet's top is the header band's foot. The row is the band's
        // height, the wall's top inset at one to one (0.34 × 900 = 306
        // points), its button centred in it, about 42.4 points tall at its
        // 28-point type: so the sheet rises by half the band, less half the
        // button and the hang's gap, about (306 − 42.4) / 2 − 8 = 124 points.
        let band = model.metrics.territoryInset.top
        let typeSize = TerritoryLabel.size(at: 1, unit: model.metrics.unit)
        let up = max(band, typeSize + 12) / 2 - FarCastButton.height(size: typeSize) / 2 - FarCastSheet.hangGap
        #expect(abs(shift.hang + up) < 1e-9, "\(shift.hang), \(up)")
        // And right by the wall's side inset on screen less the row's
        // inset, 0.2 × 900 − 40 = 140 points, under the button's trailing
        // end.
        let side = model.metrics.territoryInset.side
        #expect(abs(shift.across - (side - FarCastSheet.rowInset(scale: 1, side: side))) < 1e-9, "\(shift.across)")
        let top = close.screen(sheet.frame, in: Menu.mac).minY
        #expect(abs(top + shift.hang - shift.buttonFoot - FarCastSheet.hangGap) < 1e-9)
        #expect(shift.reach == FarCastSheet.depthReach && shift.depth != .zero)
        let far = Camera(center: CGPoint(x: sheet.frame.midX, y: sheet.frame.minY), scale: 0.05)
        #expect(try #require(model.farcastShift(at: far)).hang == 0 && model.farcastShift(at: far)?.across == 0)
        // The model is told Reduce Motion, as the map's viewport tells it.
        model.reduceMotion = true
        let reduced = try #require(model.farcastShift(at: close))
        #expect(reduced.depth == .zero && reduced.reach == 0 && reduced.hang == shift.hang && reduced.across == shift.across)
        // No sheet open, no shift.
        model.closeFarCast()
        #expect(model.farcastShift(at: close) == nil)
    }

    @Test("the map's viewport tells the model the Reduce Motion setting it is given, so the cameras and the sheet as drawn agree")
    func viewportTellsReduceMotion() throws {
        for setting in [true, false, true] {
            let model = try Menu.model()
            model.reduceMotion = !setting
            _ = try WallpaperTests.render(WorldViewport(model: model, wallpapers: [], reduceMotion: setting), size: Menu.mac)
            #expect(model.reduceMotion == setting, "\(setting)")
        }
        // Not given, it is off, as the setting is until the operator turns
        // it on.
        let model = try Menu.model()
        model.reduceMotion = true
        _ = try WallpaperTests.render(WorldViewport(model: model, wallpapers: []), size: Menu.mac)
        #expect(!model.reduceMotion)
    }

    @Test("a framed card lands as it is drawn, hung and at its depth, within half a point: at one to one, the map's panel width wide, centred across, its top 8 points under the top HUD's foot, or lower where its instance's header row would stand partly on screen less than 12 points under that foot, the row's top then 12 under it (`HUDClearanceTests`); every card of atlas and borealis, on a Mac 1440 × 900, in the smallest Mac window and on an iPhone 393 × 852, with and without Reduce Motion; the flight ends there")
    func framedCards() throws {
        var moved: CGFloat = 0
        var lowered: Set<SystemRole> = []
        for (screen, compact) in [(Menu.mac, false), (WorldScreen.minimumWindow, false), (Menu.phone, true)] {
            for reduceMotion in [false, true] {
                let model = try Menu.model(screen, compact: compact)
                model.reduceMotion = reduceMotion
                for instance in ["atlas", "borealis"] {
                    model.toggleFarCast(instance)
                    for role in FarCastSheet.order {
                        let at = "\(screen) \(instance) \(role), Reduce Motion \(reduceMotion)"
                        let (drawn, row) = try HUDClearanceTests.checkCard(model, role, at: at)
                        if row == .lowered { lowered.insert(role) }
                        let shift = try #require(model.farcastShift(at: model.camera))
                        moved = max(moved, hypot(shift.offset.dx, shift.offset.dy))
                        #expect(!reduceMotion || shift.depth == .zero, "\(at)")
                        #expect(PanelLevel.card(scale: model.camera.scale, drawnWidth: drawn.width, screenWidth: screen.width) == .full, "\(at)")
                    }
                }
            }
        }
        // The correction is not idle: at one to one the sheet is drawn
        // about 100 points off its world rect.
        #expect(moved > 80)
        // No HUD is laid out, so the foot is the free area's top, 84 or 64.
        // The decision leaves the sheet's depth out, so it is the same with
        // and without Reduce Motion: TechnoCore's header row's foot stands
        // 52 points over its card's top (the title band's 44 and the hang's
        // 8), so over a card placed 8 under the foot it is 40 or 20 points
        // down, on screen, and the camera is lowered. Over DataSphere's card
        // stand TechnoCore's, 215 or 252 units, and the 20 between them as
        // well: its row's foot is more than 280 points over a top at most 92
        // down, wholly above the screen, and the later cards' higher still.
        // So TechnoCore's alone is lowered.
        #expect(lowered == [.kernel], "\(lowered)")
    }

    @Test("a very tall card on the iPhone is framed by its head, as every card is: at one to one, by the card's rule (`HUDClearanceTests`), centred across, the rest of it below the screen")
    func framedByItsHead() throws {
        // A card 2400 + 32 = 2432 units tall, at one to one far taller than
        // this phone (`framingCards`).
        var long = Menu.heights
        long["atlas/farcast-system/technocore"] = 2400
        let model = try Menu.model(Menu.phone, compact: true, heights: long)
        model.toggleFarCast("atlas")
        let (drawn, row) = try HUDClearanceTests.checkCard(model, .kernel, at: "the head")
        // No HUD is laid out, so the foot is the free area's top, 64:
        // placed with its top 8 under it, the card has its header row's
        // foot 52 points over it with the sheet's depth left out, at 20
        // points, on screen, however tall the card. So it is lowered, the
        // row's top as drawn 12 under the foot, the card under the row.
        let header = try #require(model.farcastHeaderRow(at: model.camera))
        #expect(row == .lowered && abs(header.lowerBound - (model.bounds.free.minY + 12)) <= 0.5, "\(row): the row \(header)")
        #expect(drawn.minY > header.upperBound && drawn.maxY > Menu.phone.height, "\(row): \(drawn), the row \(header)")
    }

    @Test("the sheet's camera fits its header row, from its button's top, and the sheet hung under it, as drawn, into the measured free area less 24 points each way, at no closer than 0.6 and never farther out than 0.4, where its cards are full; centred there where it fits the area's height, otherwise its header row's top 24 points under the area's top; the flight ends there; the header row as drawn, from its chip to its button, is on screen, the button's trailing end on the sheet's right edge but for its depth wherever the header band's end is on screen")
    func sheetCamera() throws {
        // The iPhone 17 Pro's screen, 402 × 874, besides the 393-point one.
        // borealis's sheet with its header band is the window's width and
        // 40 more by 1072 units and 0.34u (`FarCastMenuTests.titleRow`); no
        // HUD is laid out, so the measured free area runs from 8 under the
        // free area's top to 8 over the viewport's foot. It fits the large
        // display at more than 0.6, the Mac at about 0.546, each phone at
        // more than 0.6 (the 393-point one at 0.6005, the iPhone 17 Pro,
        // 442 × 1208.7 in 794 points, at 0.617), so at 0.6, and the
        // smallest Mac window, 360 points of free area tall, only at about
        // 0.254: too tall at 0.4.
        let iPhone17Pro = CGSize(width: 402, height: 874)
        let cases: [(CGSize, Bool, ClosedRange<CGFloat>, Bool)] = [
            (CGSize(width: 2560, height: 1440), false, 0.6...0.6, true), (Menu.mac, false, 0.545...0.547, true),
            (Menu.phone, true, 0.6...0.6, true), (iPhone17Pro, true, 0.6...0.6, true), (WorldScreen.minimumWindow, false, 0.4...0.4, false),
        ]
        for (screen, compact, scale, fits) in cases {
            let model = try Menu.model(screen, compact: compact)
            model.toggleFarCast("borealis")
            model.fly(to: .farcast("borealis"))
            let camera = model.camera
            #expect(model.flight?.path.to == camera && model.fitted(.farcast("borealis")) == camera, "\(screen)")
            #expect(scale.contains(camera.scale), "\(screen): \(camera.scale)")
            let (row, drawn) = try Self.drawnSheet(model, at: camera)
            let top = row.minY
            let free = model.hudFree
            #expect(abs(drawn.midX - free.midX) <= 0.5, "\(screen): \(drawn)")
            if fits {
                #expect(abs((top + drawn.maxY) / 2 - free.midY) <= 0.5, "\(screen): \(top) to \(drawn.maxY)")
                #expect(top >= free.minY + 24 - 0.5 && drawn.maxY <= free.maxY - 24 + 0.5, "\(screen)")
            } else {
                #expect(abs(top - (free.minY + 24)) <= 0.5 && drawn.maxY > free.maxY, "\(screen): \(top) to \(drawn.maxY)")
            }
            // The header row as the map draws it, the camera put there with no
            // flight: on screen, from its chip to its button, and the
            // button's trailing end on the drawn sheet's right edge, but for
            // the sheet's depth across, its header row's end, the band's
            // right end less its inset, on screen.
            model.show(.farcast("borealis"))
            try #require(model.flight == nil && model.camera == camera, "\(screen): \(model.camera)")
            let (_, published) = try Self.drawnMap(model)
            let whole = CGRect(origin: .zero, size: screen)
            let chip = try #require(published.frames.first { $0.instance == "borealis" && $0.part == .chip }, "\(screen)")
            let button = try #require(published.frames.first { $0.instance == "borealis" && $0.part == .button }, "\(screen): the button is folded")
            #expect(whole.contains(chip.rect) && whole.contains(button.rect), "\(screen): chip \(chip.rect), button \(button.rect)")
            let shift = try #require(model.farcastShift(at: camera))
            let band = camera.screen(try #require(model.geometry.territories["borealis"]).header, in: screen)
            let end = band.maxX - FarCastSheet.rowInset(scale: camera.scale, side: model.metrics.territoryInset.side)
            #expect(end <= screen.width - 10, "\(screen): the row's end \(end)")
            #expect(abs(drawn.maxX - shift.depth.dx - button.rect.maxX) <= 1, "\(screen): edge \(drawn.maxX), depth \(shift.depth.dx), button \(button.rect)")
            // Its cards are drawn full.
            for role in FarCastSheet.order {
                let card = try Self.drawnCard(model, role, at: camera)
                #expect(PanelLevel.card(scale: camera.scale, drawnWidth: card.width, screenWidth: screen.width) == .full, "\(screen)")
            }
        }
    }

    @Test("over the drawn sheet, a pinch, a wheel's zoom and a zoom step keep the sheet's point under the pointer within half a point; off it, the map's point")
    func zoomAboutTheSheet() throws {
        for (screen, compact) in [(Menu.mac, false), (Menu.phone, true)] {
            let model = try Menu.model(screen, compact: compact)
            model.toggleFarCast("borealis")
            model.show(.card(try #require(Self.ids["borealis"]?[.storage])))
            let start = model.camera
            // A point on the card, which at one to one is the screen's width
            // and, its top under the free area's, wholly on screen.
            let card = try Self.drawnCard(model, .storage, at: start)
            #expect(CGRect(origin: .zero, size: screen).insetBy(dx: -1e-6, dy: -1e-6).contains(card), "\(screen): \(card)")
            let point = CGPoint(x: card.minX + 0.25 * card.width, y: card.minY + 0.4 * card.height)
            let held = try #require(model.farcastSheetPoint(under: point, at: start))
            #expect(try #require(model.farcastSheet?.cards[.storage]).contains(held))
            #expect(Self.distance(try #require(model.drawn(sheetPoint: held, at: start)), point) < 1e-6)
            // Each keeps the card's point under the pointer, which the map's
            // point would not: the sheet is drawn by a shift that changes
            // with the scale.
            let keeps = { (camera: Camera, name: String) throws in
                let drawn = try #require(model.drawn(sheetPoint: held, at: camera))
                #expect(Self.distance(drawn, point) <= 0.5, "\(screen) \(name): \(drawn), not \(point)")
                #expect(Self.distance(camera.screen(held, in: screen), point) > 2, "\(screen) \(name): the shift did not change")
                #expect(model.reach.clamped(camera) == camera, "\(screen) \(name)")
            }
            // The card's view is one to one on every screen, the closest
            // the camera goes, so each zoom starts out: the pinch out and
            // back in a little, the wheel out three notches and back in two.
            for magnification in [CGFloat(0.7), 0.5, 0.85] {
                let was = model.camera
                model.magnifyChanged(magnification, at: point)
                #expect(model.camera.scale != was.scale, "\(screen) pinch \(magnification) did not zoom")
                try keeps(model.camera, "pinch \(magnification)")
            }
            model.magnifyEnded()
            model.show(.card(try #require(Self.ids["borealis"]?[.storage])))
            for notches in [CGFloat(-3), 2] {
                let was = model.camera
                _ = model.scrolled(by: CGSize(width: 0, height: notches), at: point, precise: false, zoom: true)
                #expect(model.camera.scale != was.scale, "\(screen) wheel \(notches) did not zoom")
                try keeps(model.camera, "wheel \(notches)")
            }
            // A step out.
            model.show(.card(try #require(Self.ids["borealis"]?[.storage])))
            model.zoomStep(0.5, at: point)
            try keeps(try #require(model.flight).path.to, "step")

            // Off the sheet: the map's point stays. At a card's view the sheet
            // spans the screen, so from the sheet's view, where it is drawn
            // narrower than the screen.
            model.show(.farcast("borealis"))
            let drawnSheet = try #require(model.farcastSheet).frame
            let shift = try #require(model.farcastShift(at: model.camera))
            let ground = model.camera.screen(drawnSheet, in: screen).offsetBy(dx: shift.offset.dx, dy: shift.offset.dy)
            let off = CGPoint(x: ground.minX - 20, y: ground.minY + 40)
            #expect(CGRect(origin: .zero, size: screen).contains(off), "\(screen): \(off)")
            #expect(model.farcastSheetPoint(under: off, at: model.camera) == nil)
            // Out, as above.
            let map = model.camera.world(off, in: screen)
            let shown = model.camera
            model.magnifyChanged(0.7, at: off)
            #expect(model.camera.scale != shown.scale, "\(screen) the pinch off the sheet did not zoom")
            #expect(Self.distance(model.camera.screen(map, in: screen), off) <= 0.5, "\(screen) off the sheet")
            model.magnifyEnded()
            model.show(.farcast("borealis"))
            let before = model.camera.world(off, in: screen)
            _ = model.scrolled(by: CGSize(width: 0, height: -2), at: off, precise: false, zoom: true)
            #expect(model.camera.scale != shown.scale, "\(screen) the wheel off the sheet did not zoom")
            #expect(Self.distance(model.camera.screen(before, in: screen), off) <= 0.5, "\(screen) wheel off the sheet")
        }
    }

    @Test("the drawn sheet is where a zoom finds it: over the part hung above its world rect it finds the sheet's point, and over the part of its world rect it has left it finds none")
    func whereTheSheetIsDrawn() throws {
        let model = try Menu.model()
        model.toggleFarCast("borealis")
        model.show(.card(try #require(Self.ids["borealis"]?[.kernel])))
        let camera = model.camera
        let sheet = try #require(model.farcastSheet).frame
        let world = camera.screen(sheet, in: Menu.mac)
        let shift = try #require(model.farcastShift(at: camera))
        try #require(shift.offset.dy < -40, "\(shift.offset)")
        // Just under the drawn top, above the world rect: the sheet's own
        // point there, just under its world top, where the map's point is
        // above the sheet.
        let above = CGPoint(x: world.midX + shift.offset.dx, y: world.minY + shift.offset.dy + 10)
        let found = try #require(model.farcastSheetPoint(under: above, at: camera))
        #expect(sheet.contains(found) && abs(found.y - (sheet.minY + 10 / camera.scale)) < 1e-6)
        #expect(!sheet.contains(camera.world(above, in: Menu.mac)))
        // Just above the world rect's foot, under the drawn foot.
        let below = CGPoint(x: world.midX, y: world.maxY - 10)
        #expect(below.y > world.maxY + shift.offset.dy)
        #expect(model.farcastSheetPoint(under: below, at: camera) == nil)
    }
}
