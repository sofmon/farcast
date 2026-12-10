import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures
#if os(macOS)
import AppKit
#endif

/// FarCast's cards as the sheet draws them (the spec's §14.3 and §14.4):
/// the full card laid out at the camera's size and never cut, what
/// VoiceOver and Copy say of it, its glance, its level and its border.
@Suite("FarCast's cards")
struct FarCastCardTests {
    /// The units a full card is laid out at: the least a card turns full
    /// at on the smallest screens (0.875 to 0.91), and up to the camera's
    /// closest, a scale of 2, which is 7.
    static let units: [CGFloat] = [0.875, 0.91, 1, 1.25, 1.5, 2, 2.5, 3.5, 5, 7]

    /// The cards whose layout at a unit is taller than their world height
    /// and the foot's allowance (`FarCastCard.footAllowance`) allow, and so
    /// are drawn by the scaled fallback there, each "<preset>/<component>
    /// at k=<k>". Each was looked at before it was added. The fixture's
    /// must stay out of it.
    ///
    /// At the floor, TechnoCore: the vector's caveat ("the kernel is
    /// enforcing USD 20.00 and this machine has …") takes three lines at
    /// unit 1 and four where the system font is set a little wider, which
    /// is not at the same units on the Mac and on iOS. On the Mac, at 0.91:
    /// the card is 714.9 layout points tall there against 702.9 of room,
    /// and at 0.875 the caveat breaks as at 1 again. On iOS, from about
    /// 0.86 to 0.94: 688.8 to 690.5 against 674.3 of room.
    #if os(macOS)
    static let needsFallback: Set<String> = ["at the floor/TechnoCore at k=0.91"]
    #else
    static let needsFallback: Set<String> = ["at the floor/TechnoCore at k=0.875", "at the floor/TechnoCore at k=0.91"]
    #endif

    /// The fixture's two instances, then every preset.
    static func worlds() throws -> [(name: String, model: WorldModel, instances: [String])] {
        let fixture = try Fixtures.world()
        return [("fixture", FarCastSummaryTests.model(fixture), fixture.instances.map(\.id))]
            + (try Presets.all()).map { ($0.name, FarCastSummaryTests.model($0.world), [Presets.instance]) }
    }

    /// The components of `instance`, in the cards' order.
    static func components(_ model: WorldModel, _ instance: String) throws -> [(app: Application, component: SystemGlance.Component)] {
        let glance = SystemGlance(instanceID: instance, world: model.world, index: model.index)
        return try SystemGlance.order.map { role in
            let component = try #require(glance.component(role))
            let id = try #require(component.appID, "\(instance) has no \(role)")
            return (try #require(model.index.apps[id]), component)
        }
    }

    @Test("the fit guard: at k = 0.875, 0.91, 1, 1.25, 1.5, 2, 2.5, 3.5, 5 and 7 the native layout fits the card's world height, for every component of the fixture and every preset; the scaled fallback fits at every k")
    func fitGuard() throws {
        var found: Set<String> = []
        var measured: [String] = []
        for (name, model, instances) in try Self.worlds() {
            for instance in instances {
                let preset = name == "fixture" ? "fixture \(instance)" : name
                for (app, component) in try Self.components(model, instance) {
                    let card = SystemGlance.name(component.role)
                    let reference = FarCastCard.referenceHeight(app: app, model: model, palette: .standard)
                    // Finite and of a card's size: a spacer that took the
                    // unbounded height it was offered would show here.
                    #expect(reference.isFinite && reference > 100 && reference < 1000, "\(preset)/\(card): \(reference)")
                    let height = FarCastSheet.cardHeight(reference: reference)
                    measured.append("\(preset)/\(card) \(reference) → \(height)")
                    for k in Self.units {
                        let native = FarCastCard.nativeHeight(app: app, model: model, palette: .standard, unit: k)
                        #expect(native.isFinite && native > 0 && native / k < 1000, "\(preset)/\(card) at \(k): \(native)")
                        // The card is height × k / 3.5 points tall on
                        // screen, and its content may run on into its foot.
                        let drawn = height * k / FarCastSheet.unitsPerPoint
                        if native > drawn + FarCastCard.footAllowance * k { found.insert("\(preset)/\(card) at k=\(k)") }
                        // The fallback is the reference layout scaled by k.
                        #expect(reference * k <= drawn, "\(preset)/\(card) at \(k)")
                    }
                }
            }
        }
        #expect(measured.count == 8 + 4 * (try Presets.all()).count)
        #expect(found == Self.needsFallback, "\(found.sorted())\n\(measured.joined(separator: "\n"))")
        #expect(!found.contains { $0.hasPrefix("fixture ") })
    }

    @Test("a full card's role stands beside its name, as the mockup's does, where it fits at every unit a card is full at, and under it elsewhere")
    func roleBeside() throws {
        let pills: [String?] = [nil, "stopped", "starting", "starting · 1 of 2 ready", "not deployed", "state not read"]
        var stacked: [String] = []
        for role in SystemGlance.order {
            for pill in pills {
                guard FarCastCard.roleBeside(role, pill: pill) else {
                    stacked.append("\(SystemGlance.name(role)) \(pill ?? "running")")
                    continue
                }
                // The name, 6 points and the role, in the room beside the
                // symbol less the pill and its gap, measured at each unit.
                for k in Self.units {
                    let used = FarCastSheetLayer.textWidth(SystemGlance.name(role), size: 13 * k, weight: .bold) + 6 * k
                        + FarCastSheetLayer.textWidth(SystemGlance.roleLine(role), size: 11 * k)
                    let pillWidth = pill.map { FarCastSheetLayer.textWidth($0, size: 10 * k, weight: .semibold) + 22 * k } ?? 0
                    #expect(used <= FarCastCard.titleRoom * k - pillWidth, "\(role) \(pill ?? "running") at \(k): \(used)")
                }
            }
        }
        // Running, every card's role is beside its name, as in the mockup;
        // a pill puts it under where the two do not fit beside it.
        #expect(stacked == [
            "TechnoCore stopped", "TechnoCore starting", "TechnoCore starting · 1 of 2 ready", "TechnoCore not deployed",
            "TechnoCore state not read", "DataSphere starting · 1 of 2 ready", "DataSphere not deployed", "DataSphere state not read",
            "FatLine starting · 1 of 2 ready",
        ], "\(stacked)")
        // The card chooses by its component, at unit 1 whatever unit it is
        // laid out at.
        let fixture = FarCastSummaryTests.model(try Fixtures.world())
        for (_, component) in try Self.components(fixture, "atlas") {
            #expect(FarCastCard.roleBeside(component) == FarCastCard.roleBeside(component.role, pill: FarCastCard.pill(component)))
        }
    }

    @Test("a full card keeps its content where it runs no more than the allowance into its foot, and takes the fallback past it")
    func footAllowance() {
        // The content as a block `content` tall in a card 300 tall; the
        // fallback is 10 × 10, so the size says which was taken.
        func taken(_ content: CGFloat, allowance: CGFloat) -> CGSize {
            let card = ViewThatFits(in: .vertical) {
                CardFit(allowance: allowance) { Color.clear.frame(width: 100, height: content) }
                Color.clear.frame(width: 10, height: 10)
            }
            return FarCastCard.size(of: card, proposed: CGSize(width: 100, height: 300))
        }
        #expect(taken(250, allowance: 3) == CGSize(width: 100, height: 300))
        #expect(taken(303, allowance: 3) == CGSize(width: 100, height: 300))
        #expect(taken(304, allowance: 3) == CGSize(width: 10, height: 10))
        #expect(taken(301, allowance: 0) == CGSize(width: 10, height: 10))
        #expect(taken(300, allowance: 0) == CGSize(width: 100, height: 300))
    }

    @Test("nothing lost: every value, label, problem and note SystemSummary builds, the headline and the state line, are in a full card's accessibility label and value, for the fixture and every preset")
    func nothingLost() throws {
        for (name, model, instances) in try Self.worlds() {
            for instance in instances {
                for (app, component) in try Self.components(model, instance) {
                    let summary = SystemSummary(app: app, model: model)
                    let (label, value) = FarCastCard.accessibility(level: .full, summary: summary, component: component)
                    let card = "\(name) \(app.id)"
                    #expect(label.contains(SystemGlance.name(component.role)), "\(card)")
                    #expect(label.contains(summary.headlineText), "\(card)")
                    for alert in summary.alerts {
                        #expect(label.contains(Display.message(alert.title)), "\(card): \(alert.title)")
                    }
                    for fact in summary.facts {
                        #expect(value.contains(fact.value) && value.contains(fact.label), "\(card): \(fact.value) \(fact.label)")
                    }
                    for problem in summary.problems {
                        #expect(value.contains(problem), "\(card): \(problem)")
                    }
                    for line in summary.noteParts {
                        let words = line.map(\.text).joined()
                        #expect(value.contains(words), "\(card): \(words)")
                    }
                    #expect(value.hasSuffix(summary.stateLine), "\(card)")
                    #expect(!summary.stateLine.isEmpty && !summary.headline.isEmpty, "\(card)")
                }
            }
        }
    }

    @Test("a card's level is an app panel's: across Camera.scales, sampled, the card and a panel at the same scale take the same PanelLevel")
    func levels() throws {
        let model = RenderHarness.model(try Fixtures.world())
        let territory = try #require(model.geometry.territories["atlas"]).frame
        let sheet = FarCastSheet(
            instance: "atlas", territory: territory,
            referenceHeights: [.kernel: 386, .storage: 335, .boundary: 271, .monitor: 181]
        )
        let panel = try #require(model.geometry.apps["atlas/home/notes"])
        let low = log(Camera.scales.lowerBound), high = log(Camera.scales.upperBound)
        var seen: Set<PanelLevel> = []
        for i in 0..<60 {
            let camera = Camera(center: CGPoint(x: territory.midX, y: territory.midY), scale: exp(low + (high - low) * CGFloat(i) / 59))
            for fullWidth in [280, 300, 320] as [CGFloat] {
                for role in SystemGlance.order {
                    let card = camera.screen(try #require(sheet.cards[role]), in: model.viewport)
                    let app = camera.screen(panel, in: model.viewport)
                    let level = PanelLevel(width: card.width, fullWidth: fullWidth)
                    #expect(level == PanelLevel(width: app.width, fullWidth: fullWidth), "\(camera.scale) \(fullWidth) \(role)")
                    seen.insert(level)
                }
            }
        }
        #expect(seen == [.marker, .glance, .full])
    }

    @Test("the glance's colour and line")
    func glances() throws {
        let fixture = FarCastSummaryTests.model(try Fixtures.world())
        func glance(_ model: WorldModel, _ instance: String, _ role: SystemRole) throws -> (parts: [String], tone: SystemGlance.Tone, summary: SystemSummary) {
            let (app, component) = try #require(try Self.components(model, instance).first { $0.component.role == role })
            let summary = SystemSummary(app: app, model: model)
            let all = SystemGlance(instanceID: instance, world: model.world, index: model.index)
            return (
                FarCastCard.glanceParts(summary: summary, component: component),
                FarCastCard.glanceTone(summary: summary, component: component, glance: all),
                summary
            )
        }
        // atlas's FatLine raises no signal; its headline's worst part, "1
        // refused", is red.
        let fatline = try glance(fixture, "atlas", .boundary)
        #expect(fatline.parts == ["3 lines out", "1 refused", "2 devices in"])
        #expect(fatline.tone == .critical)
        #expect(fatline.summary.headline[1].tone == .denied)
        // borealis's TechnoCore: the cost alert is the instance's, so the
        // level's warning colours it.
        let kernel = try glance(fixture, "borealis", .kernel)
        #expect(kernel.parts == ["level 90%", "1 app stopped"])
        #expect(kernel.tone == .warning)
        // A quiet card is said in the secondary text colour.
        #expect(try glance(fixture, "borealis", .monitor).tone == .secondary)
        // The signal's tone first: borealis's sealed DataSphere.
        #expect(try glance(fixture, "borealis", .storage).tone == .critical)
        // Not running, the state's words first, so the state is never
        // said in colour alone; and the two lines break between parts.
        let presets = try Presets.all()
        let stopped = FarCastSummaryTests.model(try #require(presets.first { $0.name == "FatLine stopped" }).world)
        let line = try glance(stopped, Presets.instance, .boundary)
        #expect(line.parts == ["stopped", "network not read"])
        #expect(line.tone == .critical)
        let lines = FarCastSheet.glanceLines(line.parts, width: 200) { CGFloat($0.count) * 6 }
        #expect(lines.first?.hasPrefix("stopped · ") == true)
        let starting = FarCastSummaryTests.model(try #require(presets.first { $0.name == "TechnoCore starting 1 of 2" }).world)
        #expect(try glance(starting, Presets.instance, .kernel).parts.first == "starting · 1 of 2 ready")
        #expect(try glance(starting, Presets.instance, .kernel).tone == .warning)
    }

    @Test("Copy is the card's spoken text with its state line")
    func copy() throws {
        for (name, model, instances) in try Self.worlds() {
            for instance in instances {
                for (app, component) in try Self.components(model, instance) {
                    let summary = SystemSummary(app: app, model: model)
                    let text = FarCastCard.copyText(summary: summary, component: component)
                    let card = "\(name) \(app.id)"
                    #expect(text.hasPrefix("\(SystemGlance.name(component.role)), \(SystemGlance.roleLine(component.role))"), "\(card)")
                    #expect(text.contains(summary.headlineText), "\(card)")
                    #expect(text.contains(summary.spoken), "\(card)")
                    #expect(text.hasSuffix("\n" + summary.stateLine), "\(card)")
                }
            }
        }
        let fixture = FarCastSummaryTests.model(try Fixtures.world())
        let (app, component) = try #require(try Self.components(fixture, "borealis").first { $0.component.role == .storage })
        #expect(FarCastCard.copyText(summary: SystemSummary(app: app, model: fixture), component: component) == """
            DataSphere, storage and keys
            sealed · 2 apps storing · 1 keeper needing attention
            borealis storage: K1 sealed
            2 apps storing here
            1 keeper
            1 keeper needing attention
            sealed storage
            Storing here: wiki, renderer.
            Keepers: pixel-phone, leaf expired.
            The provider holds encrypted blobs under opaque names. It still sees how many there are, how large each one is, the shape of the tree, and when each is read and written. DataSphere's README lists the rest.
            running
            """)
    }

    @Test("a reference height is measured once, the same twice, and grows with what the card says")
    func referenceHeights() throws {
        let fixture = FarCastSummaryTests.model(try Fixtures.world())
        let kernel = try #require(fixture.index.apps["atlas/farcast-system/technocore"])
        let once = FarCastCard.referenceHeight(app: kernel, model: fixture, palette: .standard)
        #expect(FarCastCard.referenceHeight(app: kernel, model: fixture, palette: .standard) == once)
        // The palette colours the card; it does not change its height.
        #expect(FarCastCard.referenceHeight(app: kernel, model: fixture, palette: Palette(PaletteSeed(shadowHue: 90, shadowChroma: 0.03, lightHue: 200, lightChroma: 0.1))) == once)
        let floor = FarCastSummaryTests.model(try RenderHarness.vector("at_floor"))
        let atFloor = FarCastCard.referenceHeight(app: try #require(floor.index.apps[Presets.id(.kernel)]), model: floor, palette: .standard)
        #expect(atFloor > once)
        // Shrike says least, TechnoCore most.
        let shrike = FarCastCard.referenceHeight(app: try #require(fixture.index.apps["atlas/farcast-system/shrike"]), model: fixture, palette: .standard)
        #expect(shrike < once)
        // An app that is not a component has no card.
        #expect(FarCastCard.referenceHeight(app: try #require(fixture.index.apps["atlas/home/notes"]), model: fixture, palette: .standard) == 0)
    }

    @Test("a card's border: an alert's ring is 2.5 points in its severity, a target's not by an alert 3 points in focus blue, both 2 on a marker, and otherwise 1 point, half a point on a marker")
    func borders() {
        typealias Tone = FarCastCard.BorderTone
        func border(_ level: PanelLevel, _ alert: WorldAlert.Severity?, targeted: Bool = false, viaAlert: Bool = false, state: AppState = .running) -> (Tone, CGFloat, Bool) {
            let b = FarCastCard.border(level: level, alert: alert, targeted: targeted, viaAlert: viaAlert, state: state)
            return (b.tone, b.width, b.dashed)
        }
        for level in [PanelLevel.glance, .full] {
            // An alert names it.
            #expect(border(level, .critical) == (.severity(.critical), 2.5, false))
            #expect(border(level, .warning) == (.severity(.warning), 2.5, false))
            // An alert targeted it.
            #expect(border(level, .critical, targeted: true, viaAlert: true) == (.severity(.critical), 2.5, false))
            // Targeted otherwise: focus blue, even with an alert.
            #expect(border(level, nil, targeted: true) == (.focus, 3, false))
            #expect(border(level, .critical, targeted: true) == (.focus, 3, false))
            // Neither.
            #expect(border(level, nil) == (.stroke, 1, false))
        }
        #expect(border(.marker, .critical) == (.severity(.critical), 2, false))
        #expect(border(.marker, nil, targeted: true) == (.focus, 2, false))
        #expect(border(.marker, nil) == (.stroke, 0.5, false))
        // A state not read is dashed, unless the card is targeted.
        #expect(border(.full, nil, state: .unknown) == (.stroke, 1, true))
        #expect(border(.marker, .warning, state: .unknown) == (.severity(.warning), 2, true))
        #expect(border(.full, nil, targeted: true, state: .unknown) == (.focus, 3, false))
        for state in [AppState.running, .starting, .stopped, .notDeployed] {
            #expect(border(.glance, nil, state: state).2 == false)
        }
    }

    // MARK: - The sheet on the map

    @Test("the sheet lies over the map and under nothing on it, an over-tier line included, and never in its own header row")
    func zOrder() throws {
        typealias Drawn = NameKnockoutTests.Drawn
        let viewport = FarCastMenuTests.mac
        // A tall TechnoCore, so atlas's sheet hangs past atlas's foot onto
        // borealis's header row.
        var heights = FarCastMenuTests.heights
        heights["atlas/farcast-system/technocore"] = 700
        let model = try FarCastMenuTests.model(heights: heights)
        model.show(.world)
        let library = WallpaperLibrary(seed: 1, builtIn: nil)
        func screen() throws -> Drawn {
            try WallpaperTests.render(WorldScreen(model: model, library: library), size: viewport)
        }
        func at(_ drawn: Drawn, _ p: CGPoint) -> (Double, Double, Double) {
            drawn.pixels.rgb(Int(p.x * 2), Int(p.y * 2))
        }
        // The middle of the screen, clear of the HUD: its top bar and alerts,
        // the legend and the minimap.
        let clear = CGRect(x: 340, y: 90, width: 820, height: 590)

        let closed = try screen()
        model.filter = .off
        let unlined = try screen()
        model.filter = .all
        let camera = model.camera
        model.toggleFarCast("atlas")
        #expect(model.camera == camera && model.flight == nil)
        let open = try screen()
        let sheet = try #require(model.farcastSheet)
        let panel = try NameKnockoutTests.paint(Palette.standard.panel)
        let atlas = try #require(model.geometry.territories["atlas"])
        let borealis = try #require(model.geometry.territories["borealis"])
        try #require(sheet.frame.maxY > borealis.header.maxY && sheet.frame.intersects(borealis.header), "the sheet at \(sheet.frame) misses borealis's header row at \(borealis.header)")

        // Where the header rows are drawn.
        let published = HeaderLadderTests.Published()
        _ = try WallpaperTests.render(
            WorldViewport(model: model, wallpapers: []).overlayPreferenceValue(HeaderFrames.self) { frames in
                GeometryReader { proxy in published.record(frames, in: proxy) }
            },
            size: viewport
        )
        let chip = try #require(published.frames.first { $0.instance == "atlas" && $0.part == .chip })
        let button = try #require(published.frames.first { $0.instance == "atlas" && $0.part == .button })
        let layout = FarCastSheetLayer.layout(
            sheet, camera: camera, viewport: viewport, fullWidth: model.fullPanelWidth,
            header: FarCastSheetLayer.HeaderRow(chip: chip.rect, button: button.rect, anchorWidth: button.anchorWidth)
        )
        let tail = try #require(layout.tail)

        // An over-tier line under the sheet: a point on a line that crosses
        // a wall, on the sheet's ground, clear of its cards and its title
        // row. Closed, a line is drawn there; open, the ground is.
        var found: (id: String, point: CGPoint)?
        search: for connection in model.world.connections where connection.crossesWall {
            guard let route = model.routes[connection.id] else { continue }
            for segment in route.segments {
                for t in stride(from: 0.0, through: 1.0, by: 0.01) {
                    let w = segment.point(at: t)
                    guard sheet.frame.insetBy(dx: 40, dy: 40).contains(w),
                          !sheet.titleBand.insetBy(dx: -40, dy: -40).contains(w),
                          !sheet.cards.values.contains(where: { $0.insetBy(dx: -40, dy: -40).contains(w) }) else { continue }
                    let p = camera.screen(w, in: viewport)
                    guard clear.contains(p), NameKnockoutTests.differs(at(closed, p), at(unlined, p)) else { continue }
                    found = (connection.id, p)
                    break search
                }
            }
        }
        let (line, point) = try #require(found, "no line that crosses a wall runs on the sheet's ground")
        #expect(!NameKnockoutTests.differs(at(open, point), panel), "\(line) shows through the sheet at \(point): \(at(open, point))")

        // The ground, beside and between the cards: the panel's colour.
        let kernel = try #require(sheet.cards[.kernel]), storage = try #require(sheet.cards[.storage])
        let boundary = try #require(sheet.cards[.boundary])
        var grounds: [CGPoint] = [CGPoint(x: kernel.midX, y: (kernel.maxY + boundary.minY) / 2)]
        for y in stride(from: kernel.minY + 100, to: boundary.maxY - 100, by: 200) {
            grounds += [CGPoint(x: sheet.frame.minX + 30, y: y), CGPoint(x: (kernel.maxX + storage.minX) / 2, y: y), CGPoint(x: sheet.frame.maxX - 30, y: y)]
        }
        let onScreen = grounds.map { camera.screen($0, in: viewport) }.filter { clear.contains($0) }
        #expect(onScreen.count > 10, "\(onScreen.count) points of the ground on screen")
        let unlike = onScreen.filter { NameKnockoutTests.differs(at(open, $0), panel) }
        #expect(unlike.isEmpty, "the ground is not the panel's colour at \(unlike)")

        // Inside its ground the screen is the sheet as it is drawn alone:
        // nothing on the map is drawn over it, the lines over the panels
        // and borealis's header row included.
        let alone = try WallpaperTests.render(
            FarCastSheetLayer(model: model, camera: camera, viewport: viewport, headers: [:], reduceMotion: true), size: viewport
        )
        let inside = layout.ground.insetBy(dx: 3, dy: 3).intersection(clear)
        let (xs, ys) = NameKnockoutTests.pixels(inside: inside, open)
        var differ: [String] = []
        for y in ys where y % 2 == 0 {
            for x in xs where x % 2 == 0 && NameKnockoutTests.differs(open.pixels.rgb(x, y), alone.pixels.rgb(x, y)) {
                differ.append("(\(x), \(y))")
            }
        }
        #expect(!xs.isEmpty && !ys.isEmpty && differ.isEmpty, "the map shows over the sheet at \(differ.count) pixels: \(differ.prefix(6))")
        // borealis's header row, where the sheet lies over it: the sheet's,
        // where it was borealis's closed.
        let row = camera.screen(borealis.header, in: viewport).intersection(layout.ground.insetBy(dx: 3, dy: 3)).intersection(clear)
        let (rx, ry) = NameKnockoutTests.pixels(inside: row, open)
        var covered = 0, shown = 0
        for y in ry {
            for x in rx {
                if NameKnockoutTests.differs(closed.pixels.rgb(x, y), alone.pixels.rgb(x, y)) { covered += 1 }
                if NameKnockoutTests.differs(open.pixels.rgb(x, y), alone.pixels.rgb(x, y)) { shown += 1 }
            }
        }
        #expect(covered > 100 && shown == 0, "borealis's header row under the sheet: \(covered) pixels covered, \(shown) shown")

        // atlas's own chip, as it was closed.
        let (cx, cy) = NameKnockoutTests.pixels(inside: chip.rect, open)
        var changed = 0
        for y in cy {
            for x in cx where NameKnockoutTests.differs(open.pixels.rgb(x, y), closed.pixels.rgb(x, y)) {
                changed += 1
            }
        }
        #expect(!cx.isEmpty && changed == 0, "atlas's chip changed at \(changed) pixels")

        // atlas's header row above the tail, across the sheet: the ground's
        // colour nowhere it was not already (a few of the chip's text's
        // smoothed pixels are), and as it was closed but for the button,
        // which shows the menu open.
        let foot = TerritoryLabel.row(camera.screen(atlas.header, in: viewport), scale: camera.scale)
        let above = CGRect(x: layout.ground.minX, y: foot.lowerBound, width: layout.ground.width, height: tail.apex.y - 1 - foot.lowerBound)
        let (ax, ay) = NameKnockoutTests.pixels(inside: above, open)
        var ground = 0, moved = 0
        for y in ay {
            for x in ax {
                let p = CGPoint(x: (Double(x) + 0.5) / 2, y: (Double(y) + 0.5) / 2)
                if !NameKnockoutTests.differs(open.pixels.rgb(x, y), panel), NameKnockoutTests.differs(closed.pixels.rgb(x, y), panel) { ground += 1 }
                if !button.rect.insetBy(dx: -2, dy: -2).contains(p), NameKnockoutTests.differs(open.pixels.rgb(x, y), closed.pixels.rgb(x, y)) { moved += 1 }
            }
        }
        #expect(!ax.isEmpty && !ay.isEmpty, "the header row above the tail: \(above)")
        #expect(ground == 0, "the ground is drawn in atlas's header row at \(ground) pixels")
        #expect(moved == 0, "atlas's header row changed at \(moved) pixels")
    }

    @Test("each card is one element: its label at marker, glance and full; its default action frames it")
    func cardElements() throws {
        let model = try FarCastMenuTests.model()
        model.toggleFarCast("borealis")
        let glance = try #require(model.glances["borealis"])
        for role in SystemGlance.order {
            let card = try #require(model.farcastCards[role])
            let app = try #require(model.index.apps[card.appID])
            let summary = SystemSummary(app: app, model: model, palette: .standard)
            let component = try #require(glance.component(role))
            for level in [PanelLevel.marker, .glance, .full] {
                let expected = FarCastCard.accessibility(level: level, summary: summary, component: component)
                let said = FarCastSheetLayer.accessibility(card, level: level)
                #expect(said.label == expected.label && said.value == expected.value, "\(role) at \(level)")
                #expect(level == .full ? !said.value.isEmpty : said.value.isEmpty, "\(role) at \(level)")
            }
        }
        let storage = try #require(model.farcastCards[.storage])
        #expect(FarCastSheetLayer.accessibility(storage, level: .marker).label == "DataSphere, running, borealis storage: K1 sealed")
        // The default action is the tap's: it targets the card and frames it.
        model.frameCard(.monitor)
        #expect(model.farcastSurface == WorldModel.FarCastOpen(instance: "borealis", target: .monitor, viaAlert: false))
        let framed = try #require(model.fitted(.card(FarCastMenuTests.shrike)))
        #expect(model.camera == model.reach.clamped(framed))
        // The sheet's own words, as VoiceOver reads it and its title row says
        // it all.
        #expect(FarCastSheetLayer.titleWords(glance: glance, instance: model.world.instances.first { $0.id == "borealis" }, source: model.world.source, name: "borealis")
            == "FarCast in borealis · 4 of 4 running · storage sealed")
        let atlas = try #require(model.glances["atlas"])
        #expect(FarCastSheetLayer.titleWords(glance: atlas, instance: nil, source: .fixture, name: "atlas") == "FarCast in atlas · 4 of 4 running")
    }

    @Test("the title row's ladder: with a phrase it outlasts the instance's name, and the last rung is FarCast cut")
    func titleLadder() {
        typealias Rung = FarCastSheetLayer.TitleRung
        #expect(FarCastSheetLayer.titleLadder(phrase: true, more: true, read: true) == [
            Rung(named: true, count: true, phrase: .withMore, read: true), Rung(named: true, count: true, phrase: .withMore),
            Rung(named: true, phrase: .withMore), Rung(phrase: .withMore), Rung(phrase: .alone), Rung(phrase: .cut),
            Rung(), Rung(cut: true),
        ])
        #expect(FarCastSheetLayer.titleLadder(phrase: true, more: false, read: false) == [
            Rung(named: true, count: true, phrase: .withMore), Rung(named: true, phrase: .withMore), Rung(phrase: .withMore),
            Rung(phrase: .cut), Rung(), Rung(cut: true),
        ])
        #expect(FarCastSheetLayer.titleLadder(phrase: false, more: false, read: true) == [
            Rung(named: true, count: true, read: true), Rung(named: true, count: true), Rung(named: true), Rung(), Rung(cut: true),
        ])
    }

    @Test("the marker names are cut to their column's pitch and the ground drops under the bottom row's names")
    func markerNames() throws {
        let viewport = FarCastMenuTests.mac
        let model = try FarCastMenuTests.model()
        model.toggleFarCast("atlas")
        let sheet = try #require(model.farcastSheet)
        for scale: CGFloat in [0.03, 0.056] {
            let camera = Camera(center: CGPoint(x: sheet.frame.midX, y: sheet.frame.midY), scale: scale)
            let layout = FarCastSheetLayer.layout(sheet, camera: camera, viewport: viewport, fullWidth: model.fullPanelWidth, header: nil)
            #expect(layout.levels.count == 4 && layout.levels.values.allSatisfy { $0 == .marker }, "at \(scale)")
            let kernel = try #require(layout.cards[.kernel]), storage = try #require(layout.cards[.storage])
            #expect(kernel.width >= 30, "a marker \(kernel.width) wide at \(scale) has no name")
            // Two names side by side, each centred under its marker and cut
            // to its column's pitch less 6, keep 6 points between them.
            let width = FarCastSheet.markerNameWidth(cardWidth: kernel.width, scale: scale)
            #expect(abs(width - (1280 * scale - 6)) < 1e-9)
            #expect(abs((storage.midX - width / 2) - (kernel.midX + width / 2) - 6) < 1e-6)
            // The ground is let down under the bottom row by 16 points less
            // the 60-unit inset, so each name's foot, 14 under its marker,
            // stays on it.
            let frame = camera.screen(sheet.frame, in: viewport)
            #expect(abs(layout.ground.maxY - (frame.maxY + 16 - 60 * scale)) < 1e-6, "at \(scale)")
            for role in [SystemRole.boundary, .monitor] {
                let marker = try #require(layout.cards[role])
                #expect(marker.maxY + 14 <= layout.ground.maxY + 1e-9, "\(role)'s name at \(scale)")
            }
        }
        // At 0.03 TechnoCore's name is wider than its column: it is cut.
        #expect(FarCastSheetLayer.textWidth("TechnoCore", size: 10) > FarCastSheet.markerNameWidth(cardWidth: 1120 * 0.03, scale: 0.03))
        // Glances have no names under them: the ground is the sheet's.
        let camera = Camera(center: CGPoint(x: sheet.frame.midX, y: sheet.frame.midY), scale: 0.15)
        let layout = FarCastSheetLayer.layout(sheet, camera: camera, viewport: viewport, fullWidth: model.fullPanelWidth, header: nil)
        #expect(layout.levels.values.allSatisfy { $0 == .glance })
        #expect(layout.ground == camera.screen(sheet.frame, in: viewport))
    }

    @Test("a marker's name is part of its card: a tap or a pointer counts in the marker's width and 16 points under it, which hold the name and the gap to the next row")
    func markerNameTaps() throws {
        let viewport = FarCastMenuTests.mac
        let model = try FarCastMenuTests.model()
        model.toggleFarCast("atlas")
        let sheet = try #require(model.farcastSheet)
        // From the least a name is drawn at to the most a marker is drawn
        // at; 0.0616 is a 1440 × 900 Mac's floor.
        for scale: CGFloat in [0.03, 0.05, 0.0616, 0.1] {
            let camera = Camera(center: CGPoint(x: sheet.frame.midX, y: sheet.frame.midY), scale: scale)
            let layout = FarCastSheetLayer.layout(sheet, camera: camera, viewport: viewport, fullWidth: model.fullPanelWidth, header: nil)
            #expect(layout.levels.values.allSatisfy { $0 == .marker }, "at \(scale)")
            for (top, below) in [(SystemRole.kernel, SystemRole.boundary), (.storage, .monitor)] {
                let marker = try #require(layout.cards[top]), next = try #require(layout.cards[below])
                let area = FarCastSheetLayer.nameTapArea(marker: marker)
                #expect(area == CGRect(x: marker.minX, y: marker.maxY, width: marker.width, height: 16), "\(top) at \(scale)")
                // The name, 10 points with its foot 14 under its marker,
                // lies in it, and so does the gap to the next row: a tap on
                // the name's upper part, over the sheet's ground, frames
                // its card rather than doing nothing.
                #expect(area.minY <= marker.maxY + 14 - 12 && marker.maxY + 14 <= area.maxY, "\(top) at \(scale)")
                #expect(area.maxY >= next.minY - 1e-9, "\(top) at \(scale): the gap to \(below)")
                // Where the next row starts above the name's foot, the name's
                // lower part lies over that row's marker; the name is drawn
                // after every card, so its card takes that tap (the
                // mockup's `hitSheet`).
                if next.minY < marker.maxY + 14 {
                    #expect(area.intersects(next) && area.contains(CGPoint(x: next.midX, y: (next.minY + marker.maxY + 14) / 2)), "\(top) at \(scale)")
                }
                // The bottom row's names stay on the ground let down under
                // them.
                let bottom = FarCastSheetLayer.nameTapArea(marker: next)
                #expect(bottom.maxY <= layout.ground.maxY + 1e-6, "\(below) at \(scale)")
            }
        }
    }

    @Test("a marker is filled in its state's colour and carries an alert on its border")
    func markerColours() throws {
        let viewport = CGSize(width: 400, height: 400)
        let model = try FarCastMenuTests.model()
        model.toggleFarCast("borealis")
        let sheet = try #require(model.farcastSheet)
        let camera = Camera(center: CGPoint(x: sheet.frame.midX, y: sheet.frame.midY), scale: 0.05)
        let layout = FarCastSheetLayer.layout(sheet, camera: camera, viewport: viewport, fullWidth: model.fullPanelWidth, header: nil)
        let marker = try #require(layout.cards[.storage])
        #expect(layout.levels[.storage] == .marker)
        #expect(model.farcastCards[.storage]?.state == .running && model.farcastCards[.storage]?.alert == .critical)
        let drawn = try WallpaperTests.render(
            FarCastSheetLayer(model: model, camera: camera, viewport: viewport, headers: [:], reduceMotion: true), size: viewport
        )
        let palette = Palette.standard
        let fill = try WallpaperTests.render(
            ZStack { palette.panel; palette.state(.running).opacity(0.8) }, size: CGSize(width: 4, height: 4)
        ).pixels.rgb(4, 4)
        let critical = try NameKnockoutTests.paint(palette.critical)
        // Inside, clear of its border and of the title row over the top
        // row's tops: its state's colour at 0.8 over the ground.
        let interior = CGRect(x: marker.minX + 4, y: max(marker.minY, layout.title.maxY) + 2, width: marker.width - 8, height: 0)
        let inside = CGRect(x: interior.minX, y: interior.minY, width: interior.width, height: marker.maxY - 4 - interior.minY)
        let (xs, ys) = NameKnockoutTests.pixels(inside: inside, drawn)
        var unlike = 0
        for y in ys {
            for x in xs where NameKnockoutTests.differs(drawn.pixels.rgb(x, y), fill) {
                unlike += 1
            }
        }
        #expect(xs.count > 20 && ys.count > 20 && unlike == 0, "the marker's inside is not its state's colour at \(unlike) pixels")
        // Its border, a point in from each side, below the title row: the
        // alert's critical colour.
        var points: [CGPoint] = []
        for y in stride(from: inside.minY, to: inside.maxY, by: 4) {
            points += [CGPoint(x: marker.minX + 1, y: y), CGPoint(x: marker.maxX - 1, y: y)]
        }
        points.append(CGPoint(x: marker.midX, y: marker.maxY - 1))
        let off = points.filter { NameKnockoutTests.differs(drawn.pixels.rgb(Int($0.x * 2), Int($0.y * 2)), critical) }
        #expect(points.count > 8 && off.isEmpty, "the border is not critical at \(off)")
    }

    // MARK: - Links, Copy and VoiceOver

    @Test("a card's links are its notes' app and device names, once each, in the notes' order, and its actions are 'Copy' and 'Show <name>' for each")
    func links() throws {
        let model = try FarCastMenuTests.model()
        model.toggleFarCast("atlas")
        func card(_ role: SystemRole) throws -> FarCastCardText { try #require(model.farcastCards[role]) }
        #expect(try card(.storage).links.map(\.name) == ["notes", "photos", "forge", "ubuntu-vm"])
        #expect(try card(.storage).links.map(\.url.absoluteString) == [
            "farsight://app/atlas/home/notes", "farsight://app/atlas/home/photos", "farsight://app/atlas/dev/forge", "farsight://device/ubuntu-vm",
        ])
        #expect(try card(.storage).actionNames == ["Copy", "Show notes", "Show photos", "Show forge", "Show ubuntu-vm"])
        // "Coming in: This Mac, your tunnel; ubuntu-vm, keeper."
        #expect(try card(.boundary).actionNames == ["Copy", "Show This Mac", "Show ubuntu-vm"])
        #expect(try card(.monitor).actionNames == ["Copy", "Show forge"])
        // atlas stopped nothing: TechnoCore names nothing.
        #expect(try card(.kernel).actionNames == ["Copy"])

        // Everywhere: each name a note links, once, and nothing else; each
        // one the model can follow.
        for (name, model, instances) in try Self.worlds() {
            for instance in instances {
                model.toggleFarCast(instance)
                for role in SystemGlance.order {
                    guard let card = model.farcastCards[role], let app = model.index.apps[card.appID] else { continue }
                    var linked: [String] = []
                    for case .link(let text, let url) in SystemSummary(app: app, model: model).noteParts.joined() where !linked.contains(url.absoluteString) {
                        linked.append(url.absoluteString)
                        #expect(card.links.contains(FarCastCardText.Link(name: text, url: url)), "\(name) \(card.appID): \(text)")
                    }
                    #expect(card.links.map(\.url.absoluteString) == linked, "\(name) \(card.appID)")
                    #expect(card.actionNames == ["Copy"] + card.links.map { "Show " + $0.name }, "\(name) \(card.appID)")
                    for link in card.links {
                        let target = try #require(SystemSummary.target(of: link.url), "\(name) \(link.url)")
                        #expect(target.kind == "app" ? model.index.apps[target.id] != nil : model.index.devices[target.id] != nil, "\(name) \(link.url)")
                    }
                }
            }
        }
    }

    @Test(
        "on the Mac, the sheet is one container read right after its instance's label, each card one button element with its level's label, its default action framing it, and its actions 'Copy' and 'Show …'",
        .enabled(if: LegendFilterTests.onTheMac, "NSHostingView's accessibility tree; an iOS test run has no window scene")
    )
    func accessibilityTree() throws {
        #if os(macOS)
        // AppKit builds SwiftUI's accessibility tree only for an assistive
        // client. The test says it is one, as VoiceOver does, through the
        // application's AXEnhancedUserInterface attribute, and says it no
        // longer is when it ends. It never performs "Copy", which would
        // write the clipboard of the machine it runs on.
        let app = NSApplication.shared
        let key = "accessibilityEnhancedUserInterface"
        try #require(
            app.responds(to: Selector(("setAccessibilityEnhancedUserInterface:"))),
            "AppKit no longer takes AXEnhancedUserInterface here; walk the sheet with VoiceOver instead"
        )
        let was = (app.value(forKey: key) as? Bool) ?? false
        app.setValue(true, forKey: key)
        defer { app.setValue(was, forKey: key) }

        func children(_ element: AnyObject) -> [AnyObject] { (element.value(forKey: "accessibilityChildren") as? [AnyObject]) ?? [] }
        func label(_ element: AnyObject) -> String { (element.value(forKey: "accessibilityLabel") as? String) ?? "" }
        func value(_ element: AnyObject) -> String { (element.value(forKey: "accessibilityValue") as? String) ?? "" }
        func axRole(_ element: AnyObject) -> String { (element.value(forKey: "accessibilityRole") as? String) ?? "" }
        func actions(_ element: AnyObject) -> [NSAccessibilityCustomAction] {
            (element.value(forKey: "accessibilityCustomActions") as? [NSAccessibilityCustomAction]) ?? []
        }

        let model = try FarCastMenuTests.model()
        model.show(.instance("atlas"))
        model.toggleFarCast("atlas")
        let host = LegendFilterTests.Host(WorldScreen(model: model, library: WallpaperLibrary(seed: 1, builtIn: nil)), size: FarCastMenuTests.mac)
        host.settle()
        let glance = try #require(model.glances["atlas"])
        let words = FarCastSheetLayer.titleWords(glance: glance, instance: nil, source: .fixture, name: "atlas")
        #expect(words == "FarCast in atlas · 4 of 4 running")

        /// The sheet's container among the hosting view's elements, and the
        /// element read just before it.
        func sheet() throws -> (sheet: AnyObject, before: AnyObject) {
            let top = children(host.root)
            let i = try #require(top.firstIndex { label($0) == words }, "no element is labelled '\(words)' among \(top.map(label))")
            try #require(i > 0, "the sheet is read first")
            return (top[i], top[i - 1])
        }
        let (container, before) = try sheet()
        // Just before it, atlas's label: its chip, then its FarCast button.
        let row = children(before)
        #expect(row.count == 2 && label(row.first ?? before).hasPrefix("atlas, ") && label(row.last ?? before) == glance.spoken, "\(row.map(label))")
        #expect(actions(container).map(\.name).contains("Close"))

        // Four buttons, in the cards' order, each labelled for its level.
        let camera = model.camera
        let sheetValue = try #require(model.farcastSheet)
        let layout = FarCastSheetLayer.layout(sheetValue, camera: camera, viewport: FarCastMenuTests.mac, fullWidth: model.fullPanelWidth, header: nil)
        let cards = children(container)
        try #require(cards.count == 4, "\(cards.map(label))")
        for (element, role) in zip(cards, FarCastSheet.order) {
            let card = try #require(model.farcastCards[role])
            let level = try #require(layout.levels[role])
            let said = FarCastSheetLayer.accessibility(card, level: level)
            #expect(axRole(element) == NSAccessibility.Role.button.rawValue, "\(role)")
            #expect(label(element) == said.label && value(element) == said.value, "\(role) at \(level): \(label(element))")
            // AppKit lists them last first; the set is the card's.
            #expect(Set(actions(element).map(\.name)) == Set(card.actionNames), "\(role): \(actions(element).map(\.name))")
        }
        #expect(Set(layout.levels.values) == [.glance])

        // The default action frames the card, as a tap does.
        let pressed = (cards[3] as AnyObject).accessibilityPerformPress?()
        #expect(pressed == true)
        #expect(model.farcastSurface?.target == .monitor)

        // Full: DataSphere framed, with its value and every link's action.
        model.frameCard(.storage)
        model.show(.card("atlas/farcast-system/datasphere"))
        host.settle()
        let framed = children(try sheet().sheet)
        let storage = try #require(model.farcastCards[.storage])
        let element = try #require(framed.first { label($0).hasPrefix("DataSphere, ") })
        let full = FarCastSheetLayer.accessibility(storage, level: .full)
        #expect(label(element) == full.label && value(element) == full.value && !full.value.isEmpty)
        #expect(Set(actions(element).map(\.name)) == ["Copy", "Show notes", "Show photos", "Show forge", "Show ubuntu-vm"])
        // "Show notes" is a link's tap: it closes the menu and focuses notes.
        let show = try #require(actions(element).first { $0.name == "Show notes" })
        #expect(show.handler?() == true)
        #expect(model.farcastSurface == nil && model.focus == "atlas/home/notes")
        #endif
    }
}
