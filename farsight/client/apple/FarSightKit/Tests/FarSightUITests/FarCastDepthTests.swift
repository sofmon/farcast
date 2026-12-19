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
        let height = FarCastButton.height(size: TerritoryLabel.size(at: camera.scale))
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
            try #require(model.farcastSheet), camera: camera, viewport: viewport, fullWidth: model.fullPanelWidth, header: header,
            shift: model.farcastShift(at: camera)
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
        var checked = 0
        for scale in [CGFloat(0.12), 0.15, 0.2, 0.25, 0.3, 0.6, 1] {
            let size = TerritoryLabel.size(at: scale)
            let rect = CGRect(x: 20, y: 30, width: min(4360 * scale, 1600), height: 260 * scale)
            let label = TerritoryLabel(instance: instance, rect: rect, scale: scale, glance: glance) {}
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
        // than the tail's least lean, 10.
        let pans = [(CGFloat(0.3), CGSize.zero), (0.4, .zero), (0.3, CGSize(width: 150, height: 60)), (0.4, CGSize(width: -120, height: 40)), (0.4, CGSize(width: -500, height: 40))]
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
            // The ground's top, away from the tail: nothing drawn above it,
            // its outline on it.
            let x = abs(layout.ground.minX + 80 - tail.apex.x) > 60 ? layout.ground.minX + 80 : layout.ground.maxX - 80
            let first = stride(from: layout.ground.minY - 6, through: layout.ground.minY + 3, by: 0.5).first { changed(CGPoint(x: x, y: $0)) }
            let edge = try #require(first, "\(at): the ground's top is not drawn at x \(x)")
            #expect(abs(edge - layout.ground.minY) <= 1, "\(at): drawn from \(edge), the layout's top \(layout.ground.minY)")
            checked.append("\(at): gap \(gap), drawn from \(edge - button.rect.maxY)")
        }
        #expect(checked.count == pans.count, "\(checked)")
    }

    @Test("zoomed in, at one to one and closer, the sheet hangs from its button across too: with the header band's right end on screen its right edge is on the button's drawn trailing end within a point, moved only at its depth, and its tail's apex on the button's foot under its least form, leaning, at rest, by no more than keeps its base off the sheet's rounded corner, no more at 1.5 and 2 than at one to one, and by at most the reach and 10 more as it moves; in a band so narrow the tail's base stands within 10 of the chip, the apex stays on the button's foot; with the button held at the screen's edge the sheet hangs across as far; under Reduce Motion it hangs and does not move")
    func hungAcross() throws {
        let screen = Menu.mac
        var checked = 0, held = 0, nearChip = 0
        for instance in ["atlas", "borealis"] {
            // The lean at rest at one to one, by where the row ends.
            var leanAtOne: [CGFloat: CGFloat] = [:]
            for scale in [CGFloat(1), 1.5, 2] {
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
                    let inset = FarCastSheet.rowInset(scale: scale)
                    try #require(inset == 40, "\(at): \(inset)")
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
                        // Across by 160 × scale − 40, held or not: from the
                        // band, never the button's drawn frame.
                        #expect(abs(shift.across - (160 * scale - 40)) < 1e-9, "\(at), \(reduceMotion): \(shift.across)")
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
                        // At rest, past the base's clamp by at most the
                        // corner's radius and 10 less half the least form;
                        // moving, by the depth's reach and 10 more.
                        let base = (tail.base.lowerBound + tail.base.upperBound) / 2, lean = abs(tail.apex.x - base)
                        let corner = max(0, layout.radius + 10 - button.anchorWidth / 2)
                        #expect(lean <= shift.reach + 10 + corner + 1e-9, "\(at), \(reduceMotion): lean \(lean), reach \(shift.reach), corner \(corner)")
                        if !isHeld, reduceMotion {
                            #expect(lean <= corner + 1, "\(at): lean \(lean) with no depth, corner \(corner)")
                            // Closer in it leans no more than at one to one:
                            // the corner's radius stops growing there.
                            if scale == 1 {
                                leanAtOne[end] = lean
                            } else {
                                let one = try #require(leanAtOne[end], "\(at)")
                                #expect(lean <= one + 0.5, "\(at): lean \(lean), at one to one \(one)")
                            }
                        }
                        checked += 1
                    }
                }
            }
        }
        #expect(checked == 72 && held == 6, "\(checked) checked, \(held) held")
        // The narrow band is narrow enough: the old rule would have held the
        // apex 1 under the chip there.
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
                let inset = FarCastSheet.rowInset(scale: scale)
                // The row ends at `end`, its button's foot 60 points down,
                // the row over World and Jump.
                let size = TerritoryLabel.size(at: scale)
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
            let (_, cards) = try HitTestTests.sheetElements(tree, model, "atlas", drawn: [.kernel, .storage])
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

    @Test("on a Mac at scale 1 the sheet hangs about 100 points up, its top 8 under its button's foot, and 120 points right; far out it does not hang; under Reduce Motion it hangs and does not move")
    func hangOnTheMac() throws {
        let model = try Menu.model()
        model.toggleFarCast("borealis")
        let sheet = try #require(model.farcastSheet)
        let close = Camera(center: CGPoint(x: sheet.frame.midX + 300, y: sheet.frame.minY + 200), scale: 1)
        let shift = try #require(model.farcastShift(at: close))
        #expect(shift.hang > -106 && shift.hang < -94, "\(shift.hang)")
        // And 120 points right, under the button's trailing end.
        #expect(abs(shift.across - 120) < 1e-9, "\(shift.across)")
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

    @Test("a framed card lands as it is drawn, hung and at its depth, within half a point: centred in the free area, or its head 12 points under the free area's top, centred across, then moved down or up only as keeping its header row clear of the top HUD says (`HUDClearanceTests`); every card of atlas and borealis, on a Mac 1440 × 900, in the smallest Mac window and on an iPhone 393 × 852; the flight ends there")
    func framedCards() throws {
        var moved: CGFloat = 0
        var outcomes: [HUDClearanceTests.Outcome: Int] = [:]
        for (screen, compact) in [(Menu.mac, false), (WorldScreen.minimumWindow, false), (Menu.phone, true)] {
            for reduceMotion in [false, true] {
                let model = try Menu.model(screen, compact: compact)
                model.reduceMotion = reduceMotion
                for instance in ["atlas", "borealis"] {
                    model.toggleFarCast(instance)
                    for role in FarCastSheet.order {
                        let at = "\(screen) \(instance) \(role), Reduce Motion \(reduceMotion)"
                        outcomes[try HUDClearanceTests.checkCard(model, role, at: at), default: 0] += 1
                        let drawn = try Self.drawnCard(model, role, at: model.camera)
                        let shift = try #require(model.farcastShift(at: model.camera))
                        moved = max(moved, hypot(shift.offset.dx, shift.offset.dy))
                        #expect(!reduceMotion || shift.depth == .zero, "\(at)")
                        #expect(drawn.width >= model.fullPanelWidth, "\(at)")
                    }
                }
            }
        }
        // The correction is not idle: on the Mac at one to one the sheet is
        // drawn about 100 points off its world rect. And the header row's
        // rule both keeps cameras and moves them here.
        #expect(moved > 80)
        #expect(outcomes[.kept, default: 0] > 0 && outcomes[.lowered, default: 0] > 0, "\(outcomes)")
    }

    @Test("a very tall card on the iPhone is framed by its head as drawn, centred across, under its header row, whose top is 12 points under the free area's top")
    func framedByItsHead() throws {
        var long = Menu.heights
        long["atlas/farcast-system/technocore"] = 2040
        let model = try Menu.model(Menu.phone, compact: true, heights: long)
        model.toggleFarCast("atlas")
        #expect(try HUDClearanceTests.checkCard(model, .kernel, at: "the head") == .lowered)
        let free = model.bounds.free
        let drawn = try Self.drawnCard(model, .kernel, at: model.camera)
        let row = try #require(model.farcastHeaderRow(at: model.camera))
        #expect(abs(model.camera.scale - 0.315) < 0.001)
        #expect(abs(row.lowerBound - (free.minY + 12)) < 1e-6 && drawn.minY > row.upperBound, "\(row), \(drawn)")
        #expect(abs(drawn.midX - free.midX) <= 0.5, "\(drawn)")
        #expect(drawn.maxY > free.maxY)
    }

    @Test("the sheet's camera centres its header row, from its button's top, and the sheet hung under it, as drawn, in the free area: at the scale its cards turn full where that fits, otherwise fitted as a group is; the flight ends there; the header row as drawn, from its chip to its button, is on screen, the button's trailing end on the sheet's right edge but for its depth")
    func sheetCamera() throws {
        // The iPhone 17 Pro's screen, 402 × 874, besides the 393-point one.
        let iPhone17Pro = CGSize(width: 402, height: 874)
        for (screen, compact, fits) in [(CGSize(width: 2560, height: 1440), false, true), (Menu.mac, false, true), (Menu.phone, true, true), (iPhone17Pro, true, true), (WorldScreen.minimumWindow, false, false)] {
            let model = try Menu.model(screen, compact: compact)
            model.toggleFarCast("borealis")
            model.fly(to: .farcast("borealis"))
            let camera = model.camera
            #expect(model.flight?.path.to == camera && model.fitted(.farcast("borealis")) == camera, "\(screen)")
            if fits {
                #expect(abs(camera.scale - model.fullPanelWidth / Metrics.panel.width) < 1e-12, "\(screen)")
            } else {
                let sheet = try #require(model.farcastSheet).frame
                let header = try #require(model.geometry.territories["borealis"]).header
                let both = sheet.union(CGRect(x: sheet.minX, y: header.minY, width: sheet.width, height: header.height))
                #expect(camera.scale == CameraBounds.fitting(both, in: screen, insets: WorldModel.regularInsets).scale)
            }
            let (row, drawn) = try Self.drawnSheet(model, at: camera)
            let top = row.minY
            let free = model.bounds.free
            #expect(abs(drawn.midX - free.midX) <= 0.5, "\(screen): \(drawn)")
            #expect(abs((top + drawn.maxY) / 2 - free.midY) <= 0.5, "\(screen): \(top) to \(drawn.maxY)")
            #expect(free.insetBy(dx: -0.5, dy: -0.5).contains(CGRect(x: drawn.minX, y: top, width: drawn.width, height: drawn.maxY - top)), "\(screen)")
            // The header row as the map draws it, the camera put there with no
            // flight: on screen, from its chip to its button, and the
            // button's trailing end on the drawn sheet's right edge, but for
            // the sheet's depth across.
            model.show(.farcast("borealis"))
            try #require(model.flight == nil && model.camera == camera, "\(screen): \(model.camera)")
            let (_, published) = try Self.drawnMap(model)
            let whole = CGRect(origin: .zero, size: screen)
            let chip = try #require(published.frames.first { $0.instance == "borealis" && $0.part == .chip }, "\(screen)")
            let button = try #require(published.frames.first { $0.instance == "borealis" && $0.part == .button }, "\(screen): the button is folded")
            #expect(whole.contains(chip.rect) && whole.contains(button.rect), "\(screen): chip \(chip.rect), button \(button.rect)")
            let shift = try #require(model.farcastShift(at: camera))
            #expect(abs(drawn.maxX - shift.depth.dx - button.rect.maxX) <= 1, "\(screen): edge \(drawn.maxX), depth \(shift.depth.dx), button \(button.rect)")
            // Its cards are drawn full where it fits.
            for role in FarCastSheet.order where fits {
                let card = try Self.drawnCard(model, role, at: camera)
                #expect(PanelLevel(width: card.width, fullWidth: model.fullPanelWidth) == .full, "\(screen)")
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
            let card = try Self.drawnCard(model, .storage, at: start)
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
            for magnification in [CGFloat(1.5), 0.7, 1.2] {
                model.magnifyChanged(magnification, at: point)
                try keeps(model.camera, "pinch \(magnification)")
            }
            model.magnifyEnded()
            model.show(.card(try #require(Self.ids["borealis"]?[.storage])))
            for notches in [CGFloat(3), -4] {
                _ = model.scrolled(by: CGSize(width: 0, height: notches), at: point, precise: false, zoom: true)
                try keeps(model.camera, "wheel \(notches)")
            }
            model.show(.card(try #require(Self.ids["borealis"]?[.storage])))
            model.zoomStep(0.5, at: point)
            try keeps(try #require(model.flight).path.to, "step")

            // Off the sheet: the map's point stays.
            model.show(.card(try #require(Self.ids["borealis"]?[.storage])))
            let drawnSheet = try #require(model.farcastSheet).frame
            let shift = try #require(model.farcastShift(at: model.camera))
            let ground = model.camera.screen(drawnSheet, in: screen).offsetBy(dx: shift.offset.dx, dy: shift.offset.dy)
            let off = CGPoint(x: ground.minX - 20, y: ground.minY + 40)
            #expect(model.farcastSheetPoint(under: off, at: model.camera) == nil)
            let map = model.camera.world(off, in: screen)
            model.magnifyChanged(1.4, at: off)
            #expect(Self.distance(model.camera.screen(map, in: screen), off) <= 0.5, "\(screen) off the sheet")
            model.magnifyEnded()
            model.show(.card(try #require(Self.ids["borealis"]?[.storage])))
            let before = model.camera.world(off, in: screen)
            _ = model.scrolled(by: CGSize(width: 0, height: 2), at: off, precise: false, zoom: true)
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
