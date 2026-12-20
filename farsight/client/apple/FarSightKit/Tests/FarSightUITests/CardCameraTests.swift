import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures

/// A framed card's camera (`WorldModel.cardView`) at every size the world is
/// laid out for in the planner's tests (the core tests' `Layout.viewports`)
/// and at the reference size, the HUD laid out as each device lays it out:
/// TechnoCore's card, the first on the sheet, under its instance's header
/// row, lowered until the row's top is 12 points under the top HUD's foot,
/// the sheet's title row's words kept out of the side safe areas there;
/// a later card's top 8 points under that foot, its row far above the
/// screen; a pan and a fling's glide that move the row under the HUD left
/// where they put it, and a pinch, a scroll's zoom and a zoom step that
/// move it there too; a rotation or a resize framing TechnoCore's card
/// again, lowered, at the new size; and the same cameras lowered with and
/// without Reduce Motion, TechnoCore's alone, since the decision leaves
/// the sheet's depth out, as the sheet's own camera is lowered alike with
/// and without; and TechnoCore's alone with the cards measured as the app
/// draws them.
@Suite("A framed card's camera keeps its instance's header row clear of the top HUD, at every size")
struct CardCameraTests {
    typealias Clearance = HUDClearanceTests
    typealias Menu = FarCastMenuTests

    /// The sizes: an iPhone 17 Pro upright and on its side, an 11-inch iPad
    /// upright, a Mac window 1440 × 900 and the Mac's smallest
    /// (`WorldScreen.minimumWindow`), which are the planner's tests' sizes,
    /// and the reference size (`MapMetrics.reference`), 1120 × 740.
    nonisolated static let sizes: [CGSize] = [
        CGSize(width: 1440, height: 900), CGSize(width: 667, height: 460), CGSize(width: 1120, height: 740),
        CGSize(width: 402, height: 874), CGSize(width: 874, height: 402), CGSize(width: 834, height: 1210),
    ]

    /// Where `size` is turned or resized from (`turned`): a phone from its
    /// other orientation, the iPad from its side, a Mac window from another.
    static func from(_ size: CGSize) -> CGSize {
        switch size {
        case Clearance.iPhone17Pro: Clearance.iPhone17ProSide
        case Clearance.iPhone17ProSide: Clearance.iPhone17Pro
        case CGSize(width: 834, height: 1210): CGSize(width: 1210, height: 834)
        case CGSize(width: 1440, height: 900): MapMetrics.reference.panel
        case WorldScreen.minimumWindow: CGSize(width: 1440, height: 900)
        default: WorldScreen.minimumWindow
        }
    }

    /// The HUD's layout at `size`: compact on a phone, short on its side,
    /// regular on an iPad and in a Mac window.
    static func layout(_ size: CGSize) -> (compact: Bool, short: Bool) {
        (size == Clearance.iPhone17Pro || size == Clearance.iPhone17ProSide, size == Clearance.iPhone17ProSide)
    }

    /// What a device's HUD reports at a size: its pieces' regions and its
    /// safe area; and what keeps it laid out, since a piece that goes away
    /// takes its region with it.
    struct Laid {
        let regions: [String: CGRect]
        let safeArea: EdgeInsets
        let kept: AnyObject?
    }

    /// The HUD laid out at `size` for `model`, whose viewport it is, its
    /// pieces reporting where they are: on iOS offscreen, at the size
    /// classes and the safe area of the device that has the size (the
    /// iPhone 17 Pro's, an iPad's 24 at the top and 20 at the foot, none
    /// for a Mac window's size); on the Mac in a window like the app's, but
    /// for a phone's size, which takes the regions and the safe area the
    /// iPhone 17 Pro simulator laid out (`HUDClearanceTests.iPhone17ProRegions`).
    static func laid(_ model: WorldModel) throws -> Laid {
        let size = model.viewport
        let (compact, short) = layout(size)
        #if os(iOS)
        let safeArea: EdgeInsets = switch size {
        case Clearance.iPhone17Pro: Clearance.iPhone17ProSafeArea
        case Clearance.iPhone17ProSide: Clearance.iPhone17ProSideSafeArea
        case CGSize(width: 834, height: 1210), CGSize(width: 1210, height: 834): EdgeInsets(top: 24, leading: 0, bottom: 20, trailing: 0)
        default: EdgeInsets()
        }
        let laid = try Clearance.Laid(model, compact: compact, short: short, safeArea: safeArea)
        return Laid(regions: model.hudRegions, safeArea: model.safeArea, kept: laid)
        #else
        _ = (compact, short)
        switch size {
        case Clearance.iPhone17Pro:
            model.safeArea = Clearance.iPhone17ProSafeArea
            model.hudRegions = Clearance.iPhone17ProRegions
            return Laid(regions: model.hudRegions, safeArea: model.safeArea, kept: nil)
        case Clearance.iPhone17ProSide:
            model.safeArea = Clearance.iPhone17ProSideSafeArea
            model.hudRegions = Clearance.iPhone17ProSideRegions
            return Laid(regions: model.hudRegions, safeArea: model.safeArea, kept: nil)
        default:
            let laid = try Clearance.Laid(model)
            return Laid(regions: model.hudRegions, safeArea: model.safeArea, kept: laid)
        }
        #endif
    }

    /// A model at `size`, its HUD's layout the size's, its cards' pages the
    /// menu tests' heights (`FarCastMenuTests.heights`), or where `asDrawn`
    /// each card measured as the app draws it, at the width and the side
    /// safe areas the HUD's layout gives it; its clock `clock`; the HUD laid
    /// out (`laid`), kept laid out while the test holds what is returned
    /// with it, and a second past, so no settle window is open.
    static func model(_ size: CGSize, clock: WorldModelTests.Clock, asDrawn: Bool = false) throws -> (model: WorldModel, hud: Laid) {
        let (compact, short) = layout(size)
        let model = try Menu.model(size, compact: compact)
        if asDrawn { model.measureCard = nil }
        model.now = { clock.time }
        if short { model.layoutChanged(compact: true, short: true) }
        let hud = try laid(model)
        clock.time += .seconds(1)
        try #require(model.topHUDFoot == Clearance.foot(model), "\(size)")
        return (model, hud)
    }

    @Test("TechnoCore's card framed: at one to one, lowered until atlas's header row's top is 12 points under the top HUD's foot, the card drawn under it, and nothing of the header row, the sheet's ground or its tail drawn above that foot, nor in the safe area's top, the Mac's title bar's strip; and the sheet's title row's words between the side safe areas, none under a phone's Dynamic Island", arguments: sizes)
    func firstCard(_ size: CGSize) throws {
        let clock = WorldModelTests.Clock()
        let (model, hud) = try Self.model(size, clock: clock)
        defer { withExtendedLifetime(hud) {} }
        let foot = model.topHUDFoot
        model.toggleFarCast("atlas")
        model.frameCard(.kernel)
        let camera = model.camera
        let id = try #require(model.farcastCards[.kernel]?.appID)
        #expect(camera.scale == 1, "\(size)")
        let row = try #require(model.farcastHeaderRow(at: camera))
        #expect(abs(row.lowerBound - (foot + WorldModel.hudClearance)) <= 0.5, "\(size): the row \(row), the foot \(foot)")
        let card = try FarCastDepthTests.drawnCard(model, .kernel, at: camera)
        #expect(card.minY > foot && card.minY > row.upperBound, "\(size): the card \(card), the row \(row), the foot \(foot)")
        // As the map draws it there, put there with no flight: the chip and
        // the button, and the sheet's ground with its tail up to the
        // button, from the header row as drawn.
        model.show(.card(id))
        try #require(model.flight == nil && model.camera == camera, "\(size)")
        let header = try HitTestTests.header(model, "atlas", size: size)
        let chip = try #require(header.chip, "\(size): no chip"), button = try #require(header.button, "\(size): the button is folded")
        let sheet = try #require(model.farcastSheet)
        let layout = FarCastSheetLayer.layout(
            sheet, camera: camera, viewport: size, screenWidth: size.width, metrics: model.metrics, header: header,
            shift: model.farcastShift(at: camera), sides: model.cardSides
        )
        let ground = FarCastSheetLayer.ground(layout.ground, radius: layout.radius, tail: layout.tail).boundingRect
        let top = max(foot, model.safeArea.top)
        #expect(chip.minY >= top - 0.5 && button.minY >= top - 0.5, "\(size): chip \(chip), button \(button), the foot \(foot)")
        #expect(layout.tail != nil && ground.minY >= top - 0.5, "\(size): the ground and its tail \(ground), the foot \(foot)")
        // The sheet's title row, padded at each end so its words start and
        // end over the card's edges moved in by the safe area there: at one
        // to one the card spans the screen, so at the safe area's edges.
        let safe = model.safeArea
        let words = (layout.title.minX + layout.titleLeading, layout.title.maxX - layout.titleTrailing)
        #expect(
            abs(card.minX) < 1e-6 && abs(card.maxX - size.width) < 1e-6
                && abs(words.0 - (card.minX + safe.leading)) < 1e-9 && abs(words.1 - (card.maxX - safe.trailing)) < 1e-9,
            "\(size): the title row's words from \(words.0) to \(words.1), the card \(card), the safe area \(safe)"
        )
        // As drawn by the sheet's layer over black: its gear and its words,
        // in the text's two colours, lie between the side safe areas, as a
        // card's title bar and page do, so on a phone on its side none lies
        // under the Dynamic Island, which stands level with the row there.
        // Taken inside the title band, 2 points under the ground's outline
        // along its top.
        let palette = Palette.standard
        let inks = [try NameKnockoutTests.paint(palette.text), try NameKnockoutTests.paint(palette.secondaryText)]
        let drawn = try WallpaperTests.render(
            ZStack {
                Color.black
                FarCastSheetLayer(model: model, camera: camera, viewport: size, headers: [sheet.instance: header], reduceMotion: false)
            },
            size: size
        )
        let band = CGRect(x: 0, y: layout.title.minY + 2, width: size.width, height: max(layout.title.height - 2, 0))
        let inked = { (x: Int, y: Int) in inks.contains { !NameKnockoutTests.differs(drawn.pixels.rgb(x, y), $0) } }
        let ink = NameKnockoutTests.pixels(in: band, drawn) { _ in true }.filter { inked($0.x, $0.y) }
        let aside = NameKnockoutTests.pixels(in: band, drawn) { $0.x < safe.leading || $0.x > size.width - safe.trailing }
            .filter { inked($0.x, $0.y) }
        #expect(ink.count > 10, "\(size): \(ink.count) pixels of the title row's colours in its band \(band)")
        #expect(aside.isEmpty, "\(size): \(aside.count) pixels of the title row's colours in the side safe areas \(safe): \(aside.prefix(4))")
    }

    @Test("a later card framed, DataSphere's: at one to one, its top 8 points under the top HUD's foot, atlas's header row wholly above the screen", arguments: sizes)
    func laterCard(_ size: CGSize) throws {
        let clock = WorldModelTests.Clock()
        let (model, hud) = try Self.model(size, clock: clock)
        defer { withExtendedLifetime(hud) {} }
        let foot = model.topHUDFoot
        model.toggleFarCast("atlas")
        model.frameCard(.storage)
        let camera = model.camera
        #expect(camera.scale == 1, "\(size)")
        let card = try FarCastDepthTests.drawnCard(model, .storage, at: camera)
        #expect(abs(card.minY - (foot + WorldModel.cardClearance)) <= 0.5, "\(size): the card \(card), the foot \(foot)")
        let row = try #require(model.farcastHeaderRow(at: camera))
        #expect(row.upperBound <= 0, "\(size): the row \(row)")
    }

    @Test("after a pan that moves atlas's header row under the top HUD, TechnoCore's card framed, the camera is the pan's: it stays there, at a report of the HUD's pieces and a layout change as well; and after a fling that glides it there, the card framed again, the glide's goal is the panned camera, the row still under the HUD, and no level rests", arguments: sizes)
    func panLeavesTheCamera(_ size: CGSize) throws {
        let clock = WorldModelTests.Clock()
        let (model, hud) = try Self.model(size, clock: clock)
        defer { withExtendedLifetime(hud) {} }
        let foot = model.topHUDFoot
        model.toggleFarCast("atlas")
        model.frameCard(.kernel)
        let id = try #require(model.farcastCards[.kernel]?.appID)
        model.show(.card(id))
        clock.time += .seconds(1)
        let framed = model.camera
        let row = try #require(model.farcastHeaderRow(at: framed))
        // A pan, with no fling, that puts the row's top 20 points above the
        // HUD's foot, its foot still on screen: behind the HUD.
        let lift = CGSize(width: 0, height: foot - 20 - row.lowerBound)
        model.panChanged(.zero)
        model.panChanged(lift)
        model.panEnded(lift, predicted: lift)
        let panned = model.camera
        let expected = framed.panned(by: lift)
        #expect(model.flight == nil && abs(panned.scale - 1) < 1e-12, "\(size)")
        #expect(hypot(panned.center.x - expected.center.x, panned.center.y - expected.center.y) < 1e-9, "\(size): \(panned), not \(expected)")
        let under = try #require(model.farcastHeaderRow(at: panned))
        #expect(under.lowerBound < foot && under.upperBound > 0, "\(size): the row \(under), the foot \(foot)")
        #expect(model.restingLevel() == nil, "\(size)")
        // The HUD's pieces reporting again, each where it is, and the same
        // layout told again: nothing moves the camera.
        for (name, frame) in model.hudRegions.sorted(by: { $0.key < $1.key }) {
            model.report(name, token: UUID(), frame: frame)
        }
        let (compact, short) = Self.layout(size)
        model.layoutChanged(compact: compact, short: short)
        #expect(model.camera == panned && model.flight == nil, "\(size): \(model.camera), not \(panned)")

        // The card framed again, then a fling: the fingers lift 40 points
        // short of where the row's top would stand 20 above the foot, and
        // the pan glides on to there. The glide's goal, where the camera is
        // put at once, is the panned camera, the row behind the HUD.
        model.show(.card(id))
        clock.time += .seconds(1)
        try #require(model.camera == framed && model.restingLevel() == .card(id), "\(size)")
        let lifted = CGSize(width: 0, height: lift.height + 40)
        model.panChanged(.zero)
        model.panChanged(lifted)
        model.panEnded(lifted, predicted: lift)
        let goal = try #require(model.flight?.path.to, "\(size): no glide")
        #expect(model.camera == goal, "\(size): \(model.camera), not the glide's goal \(goal)")
        #expect(hypot(goal.center.x - expected.center.x, goal.center.y - expected.center.y) < 1e-9 && abs(goal.scale - 1) < 1e-12, "\(size): \(goal), not \(expected)")
        let glided = try #require(model.farcastHeaderRow(at: goal))
        #expect(glided.lowerBound < foot && glided.upperBound > 0, "\(size): the row \(glided), the foot \(foot)")
        #expect(model.restingLevel() == nil, "\(size)")
    }

    @Test("after a pinch about the screen's top, TechnoCore's card framed, that moves atlas's header row under the top HUD, and a zoom step in about the row's middle, as a double tap makes, that leaves it there; and after a mouse wheel's and a ⌘-scroll's zoom out about the screen's top, each from the card framed again, that move it there: the camera is the pinch's, the step's goal and each scroll's, each the zoom about its point, the row still under the HUD, and no level rests, so none applies the card's rule", arguments: sizes)
    func zoomLeavesTheCamera(_ size: CGSize) throws {
        let clock = WorldModelTests.Clock()
        let (model, hud) = try Self.model(size, clock: clock)
        defer { withExtendedLifetime(hud) {} }
        let foot = model.topHUDFoot
        model.toggleFarCast("atlas")
        model.frameCard(.kernel)
        let id = try #require(model.farcastCards[.kernel]?.appID)
        model.show(.card(id))
        clock.time += .seconds(1)
        let framed = model.camera
        // The row behind the HUD, its top above the foot and its foot on
        // screen: where the card's rule, were it applied, would lower it.
        let underTheHUD = { (row: ClosedRange<CGFloat>) in row.lowerBound < foot && row.upperBound > 0 }

        // A pinch out to half about the screen's top middle, off the sheet
        // as drawn: the map, and the header band with it, closes in on that
        // point, so the row, 12 points under the foot before, rises behind
        // the HUD. The pinch's camera is the zoom about that point, and its
        // end leaves it there.
        let top = CGPoint(x: size.width / 2, y: 0)
        try #require(model.farcastSheetPoint(under: top, at: framed) == nil, "\(size)")
        let pinch = model.reach.clamped(model.reach.zoomed(framed, by: 0.5, keeping: top))
        model.magnifyChanged(0.5, at: top)
        #expect(model.camera == pinch, "\(size): \(model.camera), not \(pinch)")
        model.magnifyEnded()
        #expect(model.camera == pinch && model.flight == nil, "\(size): \(model.camera), not \(pinch)")
        let pinched = try #require(model.farcastHeaderRow(at: pinch))
        #expect(underTheHUD(pinched), "\(size): the row \(pinched), the foot \(foot)")
        #expect(model.restingLevel() == nil, "\(size)")

        // A zoom step in by 2, as a double tap makes, about the row's middle,
        // off the sheet as drawn: the row's middle stays where it is, so the
        // row, its type grown back to one to one's, stays behind the HUD. The
        // step's goal, where the camera is put at once, is the zoom about
        // that point.
        let middle = CGPoint(x: size.width / 2, y: (pinched.lowerBound + pinched.upperBound) / 2)
        try #require(model.farcastSheetPoint(under: middle, at: pinch) == nil, "\(size)")
        let step = model.reach.clamped(model.reach.zoomed(pinch, by: 2, keeping: middle))
        model.zoomStep(2, at: middle)
        #expect(model.camera == step && (model.flight.map { $0.path.to == step } ?? true), "\(size): \(model.camera), not \(step)")
        let stepped = try #require(model.farcastHeaderRow(at: step))
        #expect(underTheHUD(stepped) && step.scale == 1, "\(size): the row \(stepped), the foot \(foot), at \(step.scale)")
        #expect(model.restingLevel() == nil, "\(size)")

        // A scroll's zoom about the screen's top middle, off the sheet as
        // drawn, each from the card framed again: seven notches of a mouse
        // wheel out, and a ⌘-scroll out on a trackpad. Each zooms out to
        // about half, so the row rises behind the HUD as the pinch's did.
        // The camera is the zoom about that point, at the scale the scroll
        // reached, and stays there.
        for (precise, zoom, delta) in [(false, false, CGFloat(-7)), (true, true, CGFloat(-116))] {
            let at = "\(size), precise \(precise), zoom \(zoom)"
            model.show(.card(id))
            clock.time += .seconds(1)
            try #require(model.camera == framed && model.restingLevel() == .card(id), "\(at)")
            #expect(model.scrolled(by: CGSize(width: 0, height: delta), at: top, precise: precise, zoom: zoom), "\(at): the map did not take it")
            let scrolled = model.camera
            #expect(scrolled.scale < 0.6, "\(at): at \(scrolled.scale)")
            let zoomed = model.reach.clamped(model.reach.zoomed(framed, by: scrolled.scale / framed.scale, keeping: top))
            #expect(scrolled == zoomed && model.flight == nil, "\(at): \(scrolled), not \(zoomed)")
            let row = try #require(model.farcastHeaderRow(at: scrolled))
            #expect(underTheHUD(row), "\(at): the row \(row), the foot \(foot)")
            #expect(model.restingLevel() == nil, "\(at)")
        }
    }

    @Test("turned or resized with TechnoCore's card resting framed, the HUD and the safe area arriving after the viewport: the card is framed again at the new size with no flight, at one to one, lowered until atlas's header row's top is 12 points under the new top HUD's foot, and rests there", arguments: sizes)
    func turned(_ size: CGSize) throws {
        let start = Self.from(size)
        let clock = WorldModelTests.Clock()
        // The HUD as each size lays it out, from a model of its own.
        let before = try Self.model(start, clock: clock).hud
        let after = try Self.model(size, clock: clock).hud
        let (compact, short) = Self.layout(start)
        let model = try Menu.model(start, compact: compact)
        model.now = { clock.time }
        if short { model.layoutChanged(compact: true, short: true) }
        model.safeArea = before.safeArea
        var tokens: [String: UUID] = [:]
        for (name, frame) in before.regions.sorted(by: { $0.key < $1.key }) {
            let token = UUID()
            tokens[name] = token
            model.report(name, token: token, frame: frame, layout: name == "alerts" ? Self.hudLayout(start) : nil)
        }
        model.toggleFarCast("atlas")
        model.frameCard(.kernel)
        let id = try #require(model.farcastCards[.kernel]?.appID)
        model.show(.card(id))
        try #require(model.restingLevel() == .card(id), "\(start)")
        // A second later: the viewport, then the size classes, then the
        // HUD's views, the old going and the new coming, then the safe
        // area.
        clock.time += .seconds(1)
        model.viewportChanged(to: size)
        let (endCompact, endShort) = Self.layout(size)
        model.layoutChanged(compact: endCompact, short: endShort)
        for (name, token) in tokens.sorted(by: { $0.key < $1.key }) { model.report(name, token: token, frame: nil) }
        for (name, frame) in after.regions.sorted(by: { $0.key < $1.key }) {
            model.report(name, token: UUID(), frame: frame, layout: name == "alerts" ? Self.hudLayout(size) : nil)
        }
        model.safeArea = after.safeArea
        let foot = model.topHUDFoot
        try #require(foot == Clearance.foot(model), "\(start) to \(size)")
        let view = try #require(model.view(of: .card(id)))
        #expect(model.flight == nil && model.restingLevel() == .card(id) && model.rests(at: view), "\(start) to \(size): \(model.camera), not \(view)")
        #expect(model.camera.scale == 1, "\(start) to \(size)")
        let row = try #require(model.farcastHeaderRow(at: model.camera))
        #expect(abs(row.lowerBound - (foot + WorldModel.hudClearance)) <= 0.5, "\(start) to \(size): the row \(row), the foot \(foot)")
        let card = try FarCastDepthTests.drawnCard(model, .kernel, at: model.camera)
        #expect(abs(card.minX) < 1e-6 && abs(card.width - size.width) < 1e-6 && card.minY > row.upperBound, "\(start) to \(size): \(card)")
    }

    @Test("framed with and without Reduce Motion, which turns the sheet's depth off: the same cards' cameras are lowered, TechnoCore's on atlas and borealis and no other, never DataSphere's, FatLine's or Shrike's, each lowered one with its instance's header row's top as drawn 12 points under the top HUD's foot and each other with its card's top 8 under it; and the sheet's camera is lowered alike with and without, its header row's top as drawn at least 12 under that foot", arguments: sizes)
    func reduceMotion(_ size: CGSize) throws {
        var cards: [Bool: Set<String>] = [:], sheets: [Bool: Set<String>] = [:]
        for reduceMotion in [false, true] {
            let clock = WorldModelTests.Clock()
            let (model, hud) = try Self.model(size, clock: clock)
            defer { withExtendedLifetime(hud) {} }
            model.reduceMotion = reduceMotion
            let foot = model.topHUDFoot
            for instance in ["atlas", "borealis"] {
                let at = "\(size) \(instance), Reduce Motion \(reduceMotion)"
                model.toggleFarCast(instance)
                try #require(model.farcastSurface?.instance == instance, "\(at)")
                for role in FarCastSheet.order {
                    model.frameCard(role)
                    let camera = model.camera
                    let card = try FarCastDepthTests.drawnCard(model, role, at: camera)
                    let row = try #require(model.farcastHeaderRow(at: camera))
                    // Lowered, the card stands lower than the camera that
                    // puts its top 8 under the foot.
                    if card.minY > foot + WorldModel.cardClearance + 0.5 {
                        cards[reduceMotion, default: []].insert("\(instance) \(role)")
                        #expect(abs(row.lowerBound - (foot + WorldModel.hudClearance)) <= 0.5, "\(at) \(role): the row \(row), the foot \(foot)")
                    } else {
                        #expect(abs(card.minY - (foot + WorldModel.cardClearance)) <= 0.5, "\(at) \(role): the card \(card), the foot \(foot)")
                    }
                }
                // The sheet's camera, lowered where its row's top as drawn
                // lands on the line 12 under the foot.
                let view = try #require(model.fitted(.farcast(instance)), "\(at)")
                let row = try #require(model.farcastHeaderRow(at: view))
                if abs(row.lowerBound - (foot + WorldModel.hudClearance)) < 1e-6 { sheets[reduceMotion, default: []].insert(instance) }
                #expect(row.lowerBound >= foot + WorldModel.hudClearance - 0.5, "\(at): the sheet's row \(row), the foot \(foot)")
                model.closeFarCast()
            }
        }
        #expect(cards[false] == cards[true], "\(size): with the depth \(String(describing: cards[false])), without \(String(describing: cards[true]))")
        #expect(sheets[false] == sheets[true], "\(size): with the depth \(String(describing: sheets[false])), without \(String(describing: sheets[true]))")
        // Of each instance's four cards, the first alone: with the depth left
        // out its header row's foot stands 52 points over the card's top
        // (the title band's 44 and the hang's 8), on screen under every
        // foot here; over each later card it stands higher by every card
        // above and its 20-point gap, more than 280 points over its top
        // with these heights, wholly above the screen.
        for reduceMotion in [false, true] {
            let lowered = cards[reduceMotion] ?? []
            #expect(lowered == ["atlas kernel", "borealis kernel"], "\(size), Reduce Motion \(reduceMotion): \(lowered.sorted())")
        }
    }

    @Test("with the cards measured as the app draws them, not given the menu tests' heights: the same cards' cameras are lowered, TechnoCore's on atlas and borealis and no other, each lowered one with its instance's header row's top as drawn 12 points under the top HUD's foot and each other with its card's top 8 under it; and on the iPhone 17 Pro upright the sheet's camera is at the scale its cards turn full, its header row's top as drawn at least 12 under that foot", arguments: sizes)
    func asDrawn(_ size: CGSize) throws {
        let clock = WorldModelTests.Clock()
        let (model, hud) = try Self.model(size, clock: clock, asDrawn: true)
        defer { withExtendedLifetime(hud) {} }
        let foot = model.topHUDFoot
        var lowered: [String] = []
        for instance in ["atlas", "borealis"] {
            let at = "\(size) \(instance)"
            model.toggleFarCast(instance)
            let sheet = try #require(model.farcastSheet, "\(at)")
            // Measured as drawn: TechnoCore's card is not the height the
            // menu tests give it.
            let given = Menu.card(try #require(Menu.heights["\(instance)/farcast-system/technocore"]))
            try #require(sheet.instance == instance && sheet.cards[.kernel].map { abs($0.height - given) > 1 } == true, "\(at): \(String(describing: sheet.cards[.kernel]))")
            for role in FarCastSheet.order {
                model.frameCard(role)
                let camera = model.camera
                let card = try FarCastDepthTests.drawnCard(model, role, at: camera)
                let row = try #require(model.farcastHeaderRow(at: camera))
                if card.minY > foot + WorldModel.cardClearance + 0.5 {
                    lowered.append("\(instance) \(role)")
                    #expect(abs(row.lowerBound - (foot + WorldModel.hudClearance)) <= 0.5, "\(at) \(role): the row \(row), the foot \(foot)")
                } else {
                    #expect(abs(card.minY - (foot + WorldModel.cardClearance)) <= 0.5, "\(at) \(role): the card \(card), the foot \(foot)")
                }
            }
            let view = try #require(model.fitted(.farcast(instance)), "\(at)")
            let row = try #require(model.farcastHeaderRow(at: view))
            #expect(row.lowerBound >= foot + WorldModel.hudClearance - 0.5, "\(at): the sheet's row \(row), the foot \(foot)")
            if size == Clearance.iPhone17Pro { #expect(view.scale == MapLevels.full, "\(at): the sheet's camera at \(view.scale)") }
            model.closeFarCast()
        }
        #expect(lowered == ["atlas kernel", "borealis kernel"], "\(size): \(lowered)")
    }

    /// The HUD layout an alerts' row is reported under at `size`.
    static func hudLayout(_ size: CGSize) -> HUDLayout {
        let (compact, short) = layout(size)
        return short ? .short : compact ? .compact : .regular
    }
}
