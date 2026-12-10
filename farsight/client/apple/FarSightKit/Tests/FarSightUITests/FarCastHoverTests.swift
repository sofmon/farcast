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

    static func layout(_ model: WorldModel, _ sheet: FarCastSheet, _ camera: Camera) -> FarCastSheetLayer.Layout {
        FarCastSheetLayer.layout(sheet, camera: camera, viewport: viewport, fullWidth: model.fullPanelWidth, header: nil)
    }

    static func hovered(_ point: CGPoint?, _ layout: FarCastSheetLayer.Layout, drawn: Set<SystemRole> = all) -> SystemRole? {
        FarCastSheetLayer.hovered(at: point, layout: layout, drawn: drawn)
    }

    @Test("a pointer on a marker's name is over its card, where the name lies over the next row's marker too; under a marker too narrow for a name it is over what is there")
    func markerNames() throws {
        let (model, sheet) = try Self.model()
        // From the least a name is drawn at to a Mac window's floor.
        for scale: CGFloat in [0.03, 0.05, 0.0616] {
            let layout = Self.layout(model, sheet, Self.camera(sheet, scale: scale))
            #expect(layout.levels.values.allSatisfy { $0 == .marker }, "at \(scale)")
            for (top, below) in [(SystemRole.kernel, SystemRole.boundary), (.storage, .monitor)] {
                let marker = try #require(layout.cards[top]), next = try #require(layout.cards[below])
                let area = FarCastSheetLayer.nameTapArea(marker: marker)
                let at = "\(top) at \(scale)"
                #expect(Self.hovered(CGPoint(x: marker.midX, y: marker.midY), layout) == top, "\(at)")
                // The name over the ground between the rows.
                let gap = CGPoint(x: marker.midX, y: (marker.maxY + next.minY) / 2)
                #expect(layout.ground.contains(gap), "\(at)")
                #expect(Self.hovered(gap, layout) == top, "\(at)")
                // The name over the next row's marker: drawn after every
                // card, it is on top there.
                try #require(area.maxY > next.minY + 1, "\(at): the name does not reach the next row")
                let over = CGPoint(x: next.midX, y: (next.minY + area.maxY) / 2)
                #expect(next.contains(over) && area.contains(over), "\(at)")
                #expect(Self.hovered(over, layout) == top, "\(at)")
                // Under the name, the next row's marker.
                let under = CGPoint(x: next.midX, y: area.maxY + 1)
                #expect(next.contains(under), "\(at)")
                #expect(Self.hovered(under, layout) == below, "\(at)")
                // The bottom row's names, on the ground let down under them.
                let bottomName = CGPoint(x: next.midX, y: next.maxY + 8)
                #expect(layout.ground.contains(bottomName), "\(at)")
                #expect(Self.hovered(bottomName, layout) == below, "\(at)")
            }
        }
        // At 0.025 a marker is 28 points wide, too narrow for a name: under
        // it is bare ground, then the next row's marker.
        let narrow = Self.layout(model, sheet, Self.camera(sheet, scale: 0.025))
        let kernel = try #require(narrow.cards[.kernel]), boundary = try #require(narrow.cards[.boundary])
        #expect(narrow.levels[.kernel] == .marker && kernel.width < 30)
        let gap = CGPoint(x: kernel.midX, y: kernel.maxY + 2)
        #expect(gap.y < boundary.minY && narrow.ground.contains(gap))
        #expect(Self.hovered(gap, narrow) == nil)
        #expect(Self.hovered(CGPoint(x: boundary.midX, y: boundary.minY + 1), narrow) == .boundary)
    }

    @Test("a pointer on a glance or a full card is over it, inside its rounded corners")
    func glancesAndFullCards() throws {
        let (model, sheet) = try Self.model()
        for (scale, level) in [(CGFloat(0.15), PanelLevel.glance), (0.3, .full)] {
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

    @Test("bare ground, the title row, off the sheet and no pointer are over no card")
    func noCard() throws {
        let (model, sheet) = try Self.model()
        for scale: CGFloat in [0.05, 0.15, 0.3] {
            let layout = Self.layout(model, sheet, Self.camera(sheet, scale: scale))
            let kernel = try #require(layout.cards[.kernel]), storage = try #require(layout.cards[.storage])
            let at = "at \(scale)"
            // Between the columns.
            let between = CGPoint(x: (kernel.maxX + storage.minX) / 2, y: kernel.midY)
            #expect(layout.ground.contains(between), "\(at)")
            #expect(Self.hovered(between, layout) == nil, "\(at)")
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
        // Far out the title row lies over the top row's markers, and takes
        // their taps: a pointer there is over no card.
        let far = Self.layout(model, sheet, Self.camera(sheet, scale: 0.05))
        let kernel = try #require(far.cards[.kernel])
        let under = CGPoint(x: kernel.midX, y: far.title.maxY - 2)
        try #require(kernel.contains(under), "the title row does not reach the markers at 0.05")
        #expect(Self.hovered(under, far) == nil)
        #expect(Self.hovered(CGPoint(x: kernel.midX, y: far.title.maxY + 2), far) == .kernel)
    }

    @Test("a card that is not drawn is over nothing, nor is its name, which leaves the marker under it")
    func notDrawn() throws {
        let (model, sheet) = try Self.model()
        let markers = Self.layout(model, sheet, Self.camera(sheet, scale: 0.05))
        let kernel = try #require(markers.cards[.kernel]), boundary = try #require(markers.cards[.boundary])
        let drawn = Self.all.subtracting([.kernel])
        #expect(Self.hovered(CGPoint(x: kernel.midX, y: kernel.midY), markers, drawn: drawn) == nil)
        #expect(Self.hovered(CGPoint(x: kernel.midX, y: (kernel.maxY + boundary.minY) / 2), markers, drawn: drawn) == nil)
        let area = FarCastSheetLayer.nameTapArea(marker: kernel)
        let over = CGPoint(x: boundary.midX, y: (boundary.minY + area.maxY) / 2)
        #expect(area.contains(over) && boundary.contains(over))
        #expect(Self.hovered(over, markers, drawn: drawn) == .boundary)
        #expect(Self.hovered(over, markers, drawn: Self.all) == .kernel)

        let glances = Self.layout(model, sheet, Self.camera(sheet, scale: 0.15))
        let storage = try #require(glances.cards[.storage])
        let middle = CGPoint(x: storage.midX, y: storage.midY)
        #expect(Self.hovered(middle, glances, drawn: Self.all.subtracting([.storage])) == nil)
        #expect(Self.hovered(middle, glances, drawn: []) == nil)
        #expect(Self.hovered(middle, glances) == .storage)
    }

    @Test("a still pointer read again after a zoom or a pan: a zoom at it turns its marker into a glance and keeps it; one that takes its name away leaves bare ground; a zoom about the middle takes the card off it; a pan brings the next card under it")
    func stillPointer() throws {
        let (model, sheet) = try Self.model()
        let viewport = Self.viewport
        let before = Self.camera(sheet, scale: 0.05)
        let markers = Self.layout(model, sheet, before)
        let kernel = try #require(markers.cards[.kernel]), storage = try #require(markers.cards[.storage])
        #expect(markers.levels[.kernel] == .marker)

        // A pinch or a wheel's zoom at the pointer, three times in: the
        // marker grows round it into a glance.
        let point = CGPoint(x: kernel.midX, y: kernel.midY)
        #expect(Self.hovered(point, markers) == .kernel)
        let inAtPoint = Self.layout(model, sheet, before.zoomed(by: 3, keeping: point, in: viewport))
        #expect(inAtPoint.levels[.kernel] == .glance)
        #expect(Self.hovered(point, inAtPoint) == .kernel)

        // On the marker's name, 3 points under it, over the ground between
        // the rows. The same zoom at it takes the card past marker level, so
        // its name goes: the point is on bare ground, 9 points under the
        // glance.
        let name = CGPoint(x: kernel.midX, y: kernel.maxY + 3)
        #expect(Self.hovered(name, markers) == .kernel)
        let pastName = Self.layout(model, sheet, before.zoomed(by: 3, keeping: name, in: viewport))
        let glance = try #require(pastName.cards[.kernel]), boundary = try #require(pastName.cards[.boundary])
        #expect(pastName.levels[.kernel] == .glance)
        #expect(name.y > glance.maxY + 8 && name.y < boundary.minY && pastName.ground.contains(name))
        #expect(Self.hovered(name, pastName) == nil)

        // A zoom about the middle of the screen, as a key's, three times
        // out from the glances: the card shrinks toward the middle, and the
        // point is off the sheet.
        let glances = Self.layout(model, sheet, Self.camera(sheet, scale: 0.15))
        let corner = try #require(glances.cards[.kernel])
        let near = CGPoint(x: corner.minX + 20, y: corner.minY + 30)
        #expect(Self.hovered(near, glances) == .kernel)
        let middle = CGPoint(x: viewport.width / 2, y: viewport.height / 2)
        let out = Self.layout(model, sheet, Self.camera(sheet, scale: 0.15).zoomed(by: 1.0 / 3, keeping: middle, in: viewport))
        #expect(out.levels[.kernel] == .marker)
        #expect(!out.ground.contains(near))
        #expect(Self.hovered(near, out) == nil)

        // A trackpad's pan under the still point, by one column: DataSphere
        // comes under it; by half a column, the ground between them.
        let column = storage.midX - kernel.midX
        let panned = Self.layout(model, sheet, before.panned(by: CGSize(width: -column, height: 0)))
        #expect(Self.hovered(point, panned) == .storage)
        let half = Self.layout(model, sheet, before.panned(by: CGSize(width: -column / 2, height: 0)))
        #expect(half.ground.contains(point))
        #expect(Self.hovered(point, half) == nil)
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
