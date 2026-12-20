import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures

/// Which of FarCast's cards a pointer is over (the spec's §4.7): the one
/// whose lines it lifts. It is read from where the pointer and the cards
/// are (`FarCastSheetLayer.hovered`), so a zoom or a pan under a still
/// pointer, or a card changing level under it, reads it again; and the
/// model keeps it only for a card on the open sheet (`WorldModel.hover`).
/// The layer's wiring, its `onContinuousHover` and the drag it follows, is
/// not checked here, nor in the running app.
@Suite("FarCast's hovered card")
struct FarCastHoverTests {
    static let viewport = FarCastMenuTests.mac
    static let all = Set(FarCastSheet.order)

    /// atlas's sheet open in a 1440 × 900 Mac window, at the fixture's
    /// card heights (§14.2).
    static func model() throws -> (model: WorldModel, sheet: FarCastSheet) {
        let model = try FarCastMenuTests.model()
        model.toggleFarCast("atlas")
        return (model, try #require(model.farcastSheet))
    }

    /// The camera on the sheet's middle at `scale`.
    static func camera(_ sheet: FarCastSheet, scale: CGFloat) -> Camera {
        Camera(center: CGPoint(x: sheet.frame.midX, y: sheet.frame.midY), scale: scale)
    }

    /// The sheet as the layer draws it at `camera`: hung from its button
    /// and at its depth, by the model's shift (`WorldModel.farcastShift`).
    static func layout(_ model: WorldModel, _ sheet: FarCastSheet, _ camera: Camera) -> FarCastSheetLayer.Layout {
        FarCastSheetLayer.layout(
            sheet, camera: camera, viewport: viewport, screenWidth: viewport.width, metrics: model.metrics, header: nil, shift: model.farcastShift(at: camera),
            sides: model.cardSides
        )
    }

    /// `camera` zoomed by `factor` about `point` as a pinch there zooms it
    /// (`WorldModel.magnifyChanged`): over the drawn sheet, the sheet's own
    /// point under it stays there.
    static func pinched(_ model: WorldModel, _ camera: Camera, by factor: CGFloat, at point: CGPoint) throws -> Camera {
        try RenderHarness.put(model, at: camera.center, scale: camera.scale)
        let at = model.camera
        try #require(
            abs(at.scale - camera.scale) < 1e-9 && hypot(at.center.x - camera.center.x, at.center.y - camera.center.y) < 1e-6,
            "the camera is put at \(at), not \(camera)"
        )
        model.magnifyChanged(factor, at: point)
        model.magnifyEnded()
        return model.camera
    }

    static func hovered(_ point: CGPoint?, _ layout: FarCastSheetLayer.Layout, drawn: Set<SystemRole> = all) -> SystemRole? {
        FarCastSheetLayer.hovered(at: point, layout: layout, drawn: drawn)
    }

    /// Every point of each marker, every half point down it at its two
    /// edges and its middle, that `hovered` gives to another card or to
    /// none.
    static func strays(_ layout: FarCastSheetLayer.Layout) throws -> [String] {
        var strays: [String] = []
        for role in FarCastSheet.order {
            let marker = try #require(layout.cards[role])
            for y in stride(from: marker.minY + 0.25, to: marker.maxY, by: 0.5) {
                for x in [marker.minX + 0.25, marker.midX, marker.maxX - 0.25] {
                    let found = hovered(CGPoint(x: x, y: y), layout)
                    if found != role { strays.append("\(role) at (\(x), \(y)) is \(found.map { "\($0)" } ?? "no card")") }
                }
            }
        }
        return strays
    }

    @Test("at marker level every point of a marker is over its own card, its name on it included: the title row is the title band alone and lies over no marker, and between two markers is bare ground; from a marker too narrow for a name to the most a marker is drawn at")
    func markerNames() throws {
        let (model, sheet) = try Self.model()
        // Markers 28 points wide, which draw no name, 33.6, 45.9, 56, 69 and
        // 112, nearly as wide as a marker is drawn on this 1440-wide screen
        // (under its glance width, 115.2): the cards, the window's width, at
        // those widths over 1440.
        for width: CGFloat in [28, 33.6, 45.9, 56, 69, 112] {
            let scale = width / sheet.cardWidth
            let layout = Self.layout(model, sheet, Self.camera(sheet, scale: scale))
            #expect(layout.levels.values.allSatisfy { $0 == .marker }, "at \(scale)")
            let kernel = try #require(layout.cards[.kernel])
            #expect(!layout.titleWords && layout.title.maxY <= kernel.minY + 1e-9, "at \(scale): the title row reaches \(layout.title.maxY), TechnoCore's marker starts at \(kernel.minY)")
            let strays = try Self.strays(layout)
            #expect(strays.isEmpty, "at \(scale): \(strays.count) points, \(strays.prefix(4))")
            for (top, below) in zip(FarCastSheet.order, FarCastSheet.order.dropFirst()) {
                let marker = try #require(layout.cards[top]), next = try #require(layout.cards[below])
                let gap = CGPoint(x: marker.midX, y: (marker.maxY + next.minY) / 2)
                #expect(layout.ground.contains(gap) && Self.hovered(gap, layout) == nil, "\(top) at \(scale)")
            }
            // A name is drawn where its marker holds its ink, and on it.
            for role in FarCastSheet.order {
                let marker = try #require(layout.cards[role])
                let named = FarCastSheetLayer.named(marker, level: .marker)
                #expect(named == (marker.width >= 30 && marker.height >= FarCastSheetLayer.markerNameHeight), "\(role) at \(scale)")
            }
        }
        // Nearer, at the most a marker is drawn at, the names are drawn on
        // every marker: Shrike's, atlas's shortest card, 169 units, is 169 ×
        // 112 / 1440 = 13.1 points tall there.
        let near = Self.layout(model, sheet, Self.camera(sheet, scale: 112 / sheet.cardWidth))
        #expect(FarCastSheet.order.allSatisfy { role in near.cards[role].map { FarCastSheetLayer.named($0, level: .marker) } == true })
        #expect((8...12).contains(FarCastSheetLayer.markerNameHeight), "\(FarCastSheetLayer.markerNameHeight)")
    }

    @Test("under the real header row, at an iPhone's whole world and in the smallest Mac window, every point of each of atlas's and borealis's markers is over its own card")
    func markersAtTheWorld() throws {
        for (size, compact) in [(FarCastMenuTests.phone, true), (WorldScreen.minimumWindow, false)] {
            for instance in ["atlas", "borealis"] {
                let model = try FarCastMenuTests.model(size, compact: compact)
                model.show(.world)
                let camera = model.camera
                model.toggleFarCast(instance)
                let at = "\(instance) in \(size) at \(camera.scale)"
                // Opening flies to the sheet's view; the whole world is
                // shown again for what follows.
                #expect(model.flight?.path.to == model.view(of: .farcast(instance)), "\(at): opening the menu flies elsewhere")
                model.show(.world)
                #expect(model.camera == camera, "\(at): the whole world is not where it was")
                let sheet = try #require(model.farcastSheet)
                let header = try HitTestTests.header(model, instance, size: size)
                try #require(header.chip != nil, "\(at): no chip")
                let layout = FarCastSheetLayer.layout(
                    sheet, camera: camera, viewport: size, screenWidth: size.width, metrics: model.metrics, header: header, shift: model.farcastShift(at: camera),
                    sides: model.cardSides
                )
                #expect(layout.levels.values.allSatisfy { $0 == .marker }, "\(at)")
                let strays = try Self.strays(layout)
                #expect(strays.isEmpty, "\(at): \(strays.count) points, \(strays.prefix(4))")
                // borealis's DataSphere, sealed, carries its own name on
                // the iPhone.
                if instance == "borealis", compact {
                    let storage = try #require(layout.cards[.storage])
                    #expect(FarCastSheetLayer.named(storage, level: .marker), "\(at): \(storage)")
                }
            }
        }
    }

    @Test("a pointer on a glance or a full card is over it, inside its rounded corners")
    func glancesAndFullCards() throws {
        let (model, sheet) = try Self.model()
        // A glance at 0.15, full from 0.4 (`PanelLevel.card`).
        for (scale, level) in [(CGFloat(0.15), PanelLevel.glance), (0.4, .full)] {
            let layout = Self.layout(model, sheet, Self.camera(sheet, scale: scale))
            #expect(layout.levels.values.allSatisfy { $0 == level }, "at \(scale)")
            for role in FarCastSheet.order {
                let card = try #require(layout.cards[role])
                let at = "\(role) at \(scale)"
                #expect(Self.hovered(CGPoint(x: card.midX, y: card.midY), layout) == role, "\(at)")
                #expect(Self.hovered(CGPoint(x: card.minX + 1, y: card.midY), layout) == role, "\(at): its edge")
                // Its corner, outside the rounded shape, is the sheet's
                // ground.
                let corner = CGPoint(x: card.minX + 1, y: card.maxY - 1)
                #expect(card.contains(corner) && layout.ground.contains(corner), "\(at)")
                #expect(Self.hovered(corner, layout) == nil, "\(at): its corner")
            }
        }
    }

    @Test("a pointer is over the card drawn under it, hung from its button and at its depth, not the one whose world rect is there: TechnoCore's card framed on a Mac, the sheet drawn tens of points up")
    func followsTheDrawing() throws {
        let (model, sheet) = try Self.model()
        model.show(.card(try #require(model.farcastCards[.kernel]?.appID)))
        let camera = model.camera
        let shift = try #require(model.farcastShift(at: camera))
        try #require(shift.offset.dy < -40, "\(shift.offset)")
        let layout = Self.layout(model, sheet, camera)
        let kernel = try #require(layout.cards[.kernel]), storage = try #require(layout.cards[.storage])
        let world = camera.screen(try #require(sheet.cards[.kernel]), in: Self.viewport)
        #expect(NameKnockoutTests.same(kernel, world.offsetBy(dx: shift.offset.dx, dy: shift.offset.dy)), "\(kernel), \(world)")
        // Inside the drawn card, above its world rect: over it.
        let top = CGPoint(x: kernel.midX, y: kernel.minY + 10)
        #expect(!world.contains(top) && Self.hovered(top, layout) == .kernel, "\(top)")
        // Inside its world rect, on DataSphere's card as drawn: over
        // DataSphere.
        let below = CGPoint(x: storage.midX, y: storage.minY + 4)
        try #require(world.contains(below) && !kernel.contains(below), "\(below): \(world), \(kernel)")
        #expect(Self.hovered(below, layout) == .storage)
    }

    @Test("bare ground, the title row, off the sheet and no pointer are over no card")
    func noCard() throws {
        let (model, sheet) = try Self.model()
        for scale: CGFloat in [0.05, 0.15, 0.3] {
            let layout = Self.layout(model, sheet, Self.camera(sheet, scale: scale))
            let kernel = try #require(layout.cards[.kernel])
            let at = "at \(scale)"
            // Beside the cards, on the sheet's side inset.
            let beside = CGPoint(x: (layout.ground.minX + kernel.minX) / 2, y: kernel.maxY - 1)
            #expect(layout.ground.contains(beside), "\(at)")
            #expect(Self.hovered(beside, layout) == nil, "\(at)")
            // The title row.
            #expect(Self.hovered(CGPoint(x: layout.title.midX, y: layout.title.midY), layout) == nil, "\(at)")
            // Off the sheet, each side.
            let ground = layout.ground
            for point in [
                CGPoint(x: ground.minX - 10, y: ground.midY), CGPoint(x: ground.maxX + 10, y: ground.midY),
                CGPoint(x: ground.midX, y: ground.maxY + 10), CGPoint(x: kernel.midX, y: ground.minY - 10),
            ] {
                #expect(Self.hovered(point, layout) == nil, "\(at): \(point)")
            }
            #expect(Self.hovered(nil, layout) == nil, "\(at)")
        }
        // At every level the title row is the title band alone, and ends
        // where TechnoCore's card starts: a pointer just above is over no
        // card, one just under over TechnoCore. At marker and glance level
        // the band is too short for its words, under 14 points; drawn at
        // least that tall, at 0.4, they are drawn.
        for (scale, level, words) in [(CGFloat(0.05), PanelLevel.marker, false), (0.12, .glance, false), (0.4, .full, true)] {
            let layout = Self.layout(model, sheet, Self.camera(sheet, scale: scale))
            let kernel = try #require(layout.cards[.kernel])
            let at = "at \(scale)"
            #expect(layout.levels[.kernel] == level && layout.titleWords == words, "\(at)")
            #expect(abs(layout.title.maxY - kernel.minY) < 1e-9 && abs(layout.title.height - FarCastSheet.titleBand * scale) < 1e-9, "\(at): \(layout.title), \(kernel)")
            #expect(Self.hovered(CGPoint(x: kernel.midX, y: kernel.minY - 0.5), layout) == nil, "\(at)")
            #expect(Self.hovered(CGPoint(x: kernel.midX, y: kernel.minY + 0.5), layout) == .kernel, "\(at)")
        }
    }

    @Test("a card that is not drawn is over nothing, and leaves the cards beside it as they are")
    func notDrawn() throws {
        let (model, sheet) = try Self.model()
        let markers = Self.layout(model, sheet, Self.camera(sheet, scale: 0.05))
        let kernel = try #require(markers.cards[.kernel]), next = try #require(markers.cards[.storage])
        let drawn = Self.all.subtracting([.kernel])
        let onKernel = CGPoint(x: kernel.midX, y: kernel.midY)
        #expect(Self.hovered(onKernel, markers, drawn: drawn) == nil)
        #expect(Self.hovered(onKernel, markers, drawn: Self.all) == .kernel)
        #expect(Self.hovered(CGPoint(x: kernel.midX, y: (kernel.maxY + next.minY) / 2), markers, drawn: drawn) == nil)
        #expect(Self.hovered(CGPoint(x: next.midX, y: next.minY + 0.5), markers, drawn: drawn) == .storage)

        let glances = Self.layout(model, sheet, Self.camera(sheet, scale: 0.15))
        let storage = try #require(glances.cards[.storage])
        let middle = CGPoint(x: storage.midX, y: storage.midY)
        #expect(Self.hovered(middle, glances, drawn: Self.all.subtracting([.storage])) == nil)
        #expect(Self.hovered(middle, glances, drawn: []) == nil)
        #expect(Self.hovered(middle, glances) == .storage)
    }

    @Test("a still pointer read again after a zoom or a pan: a pinch at it turns its marker into a glance and keeps it, as the sheet is drawn at the new scale; one at the ground between two markers keeps it between them; one about the middle takes the card off it; a pan brings the next card under it, and one sideways the ground beside it")
    func stillPointer() throws {
        let (model, sheet) = try Self.model()
        let viewport = Self.viewport
        // A marker 112 points wide, nearly as wide as markers are drawn on
        // this 1440-wide screen, and so as tall: the cards, the window's
        // width, at 112 / 1440.
        let before = Self.camera(sheet, scale: 112 / sheet.cardWidth)
        let markers = Self.layout(model, sheet, before)
        let kernel = try #require(markers.cards[.kernel]), storage = try #require(markers.cards[.storage])
        #expect(markers.levels[.kernel] == .marker)

        // A pinch at the pointer, twice in: the marker grows round it into
        // a glance, the sheet's point under it kept there as the sheet is
        // drawn at the new scale (`WorldModel.farcastSheetPoint`).
        let point = CGPoint(x: kernel.midX, y: kernel.maxY - 2)
        #expect(Self.hovered(point, markers) == .kernel)
        let inAtPoint = Self.layout(model, sheet, try Self.pinched(model, before, by: 2, at: point))
        #expect(inAtPoint.levels[.kernel] == .glance)
        #expect(Self.hovered(point, inAtPoint) == .kernel)

        // On the ground in the middle of the 1.6 points between the marker
        // and the next, 20 units at 112 / 1440: no card. The same zoom at it
        // takes the cards past marker level, and the point is on the ground
        // still, in the middle of the 3.1 points between the glances, as the
        // sheet's point under it is kept within half a point.
        let gap = CGPoint(x: kernel.midX, y: (kernel.maxY + storage.minY) / 2)
        #expect(gap.y > kernel.maxY + 0.5 && gap.y < storage.minY - 0.5 && markers.ground.contains(gap))
        #expect(Self.hovered(gap, markers) == nil)
        let zoomed = Self.layout(model, sheet, try Self.pinched(model, before, by: 2, at: gap))
        let glance = try #require(zoomed.cards[.kernel]), next = try #require(zoomed.cards[.storage])
        #expect(zoomed.levels[.kernel] == .glance)
        #expect(gap.y > glance.maxY + 1 && gap.y < next.minY - 1 && zoomed.ground.contains(gap), "\(gap), \(glance), \(next)")
        #expect(Self.hovered(gap, zoomed) == nil)

        // A pinch about the middle of the screen three times out from the
        // glances, to the camera's floor: the card shrinks toward the
        // middle, and the point is off the sheet.
        let glances = Self.layout(model, sheet, Self.camera(sheet, scale: 0.15))
        let corner = try #require(glances.cards[.kernel])
        let near = CGPoint(x: corner.minX + 20, y: corner.minY + 30)
        #expect(Self.hovered(near, glances) == .kernel)
        let middle = CGPoint(x: viewport.width / 2, y: viewport.height / 2)
        let out = Self.layout(model, sheet, try Self.pinched(model, Self.camera(sheet, scale: 0.15), by: 1.0 / 3, at: middle))
        #expect(out.levels[.kernel] == .marker)
        #expect(!out.ground.contains(near))
        #expect(Self.hovered(near, out) == nil)

        // A trackpad's pan under the still point, by the cards' pitch:
        // DataSphere's foot comes under it; sideways, to the sheet's side
        // inset, the ground beside the cards.
        let panned = Self.layout(model, sheet, before.panned(by: CGSize(width: 0, height: -(storage.maxY - kernel.maxY))))
        #expect(Self.hovered(point, panned) == .storage)
        let inset = (markers.ground.minX + kernel.minX) / 2
        let aside = Self.layout(model, sheet, before.panned(by: CGSize(width: point.x - inset, height: 0)))
        #expect(aside.ground.contains(point))
        #expect(Self.hovered(point, aside) == nil)
    }

    /// Whether an observer of a value was told it changed.
    final class Told {
        var value = false
    }

    @Test("the model keeps a hover only for a card on the open sheet, and writes it only when it changes")
    func modelHover() throws {
        let world = try Fixtures.world()
        let model = try FarCastMenuTests.model(world: world)
        func tells(_ change: () -> Void) -> Bool {
            let told = Told()
            withObservationTracking {
                _ = model.hoveredCard
            } onChange: {
                MainActor.assumeIsolated { told.value = true }
            }
            change()
            return told.value
        }
        // No sheet open: no card to hover.
        model.hover(.storage)
        #expect(model.hoveredCard == nil)

        model.toggleFarCast("borealis")
        #expect(tells { model.hover(.storage) })
        #expect(model.hoveredCard == .storage)
        let glance = try #require(model.glances["borealis"])
        #expect(model.liftedLines == glance.lifted(.storage).lines)
        // The same card again, as each move over it reads it: no observer
        // is told. Observation itself tells none of an equal value, in the
        // toolchain this was written with (Swift 6.4), so this holds without
        // `hover`'s own check as well: a mutation that drops it passes.
        #expect(!tells { model.hover(.storage) })
        #expect(tells { model.hover(.monitor) })
        #expect(tells { model.hover(nil) })
        #expect(!tells { model.hover(nil) })
        #expect(model.hoveredCard == nil && model.liftedLines == [])

        // borealis's Shrike gone, and its watch on FatLine with it: its card
        // is no longer on the sheet, and cannot be hovered.
        var next = world
        let shrike = FarCastMenuTests.shrike
        let instance = try #require(next.instances.firstIndex { $0.id == "borealis" })
        let group = try #require(next.instances[instance].groups.firstIndex { $0.isSystem })
        next.instances[instance].groups[group].apps.removeAll { $0.id == shrike }
        next.connections.removeAll { $0.from == .app(shrike) || $0.to == .app(shrike) }
        try next.validate()
        model.update(world: next)
        #expect(model.farcastCards[.monitor] == nil)
        model.hover(.monitor)
        #expect(model.hoveredCard == nil)
        model.hover(.storage)
        #expect(model.hoveredCard == .storage)
        model.closeFarCast()
        #expect(model.hoveredCard == nil)
    }
}
