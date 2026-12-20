import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures

/// The world laid out at the viewport's size (`WorldModel.viewportChanged`):
/// every app's panel the screen's size, FarCast's cards its width, on
/// phones upright and on their side and in Mac windows; a rotation or a
/// resize framing a resting app or card again; the open sheet's cards
/// measured at once after a quiet size and otherwise once the size has
/// been quiet for `WorldModel.cardSettleDelay`; one store read the same way
/// at every size; and a camera at no level kept in what it lay in.
@Suite("The world at the viewport's size")
struct ViewportTests {
    typealias Menu = FarCastMenuTests
    typealias Clearance = HUDClearanceTests

    static let upright = HUDClearanceTests.iPhone17Pro
    static let side = HUDClearanceTests.iPhone17ProSide

    /// The Mac's HUD's pieces in a 1440 × 900 window, as its window lays
    /// them out (`HUDClearanceTests.topFoot`): the top HUD's foot is the
    /// alerts' row's, 111.
    static let macRegions: [String: CGRect] = [
        "instances": CGRect(x: 86, y: 48, width: 368, height: 24),
        "top buttons": CGRect(x: 1269, y: 48, width: 154, height: 24),
        "alerts": CGRect(x: 398, y: 82, width: 644, height: 29),
        "legend": CGRect(x: 16, y: 683, width: 358, height: 201),
        "minimap": CGRect(x: 1174, y: 704, width: 250, height: 180),
    ]

    /// Pages 150 points tall for atlas's four cards: its sheet is 44 + 4 ×
    /// (32 + 150) + 3 × 20 + 20 = 852 units tall.
    static let short: [String: CGFloat] = {
        var heights = Menu.heights
        for role in ["technocore", "datasphere", "fatline", "shrike"] { heights["atlas/farcast-system/\(role)"] = 150 }
        return heights
    }()

    /// `size`'s rect, from the screen's corner.
    static func screen(_ size: CGSize) -> CGRect {
        CGRect(origin: .zero, size: size)
    }

    /// Whether `a` is `b` to `tolerance` on each side.
    static func same(_ a: CGRect, _ b: CGRect, _ tolerance: CGFloat = 1e-9) -> Bool {
        abs(a.minX - b.minX) <= tolerance && abs(a.minY - b.minY) <= tolerance
            && abs(a.width - b.width) <= tolerance && abs(a.height - b.height) <= tolerance
    }

    @Test("on an iPhone 17 Pro, 402 × 874, the map is laid out at the screen's size, and an app focused lands at one to one, its panel drawn over the whole screen from its corner, active")
    func appOnThePhone() throws {
        let model = WorldModel(world: try Fixtures.world())
        model.layoutChanged(compact: true)
        model.viewportChanged(to: Self.upright)
        #expect(model.metrics == MapMetrics(viewport: Self.upright) && model.geometry.metrics == model.metrics)
        model.focus(on: "atlas/home/notes")
        #expect(try #require(model.flight).path.to == model.camera)
        #expect(model.camera.scale == 1)
        let drawn = model.camera.screen(try #require(model.geometry.apps["atlas/home/notes"]), in: Self.upright)
        #expect(Self.same(drawn, Self.screen(Self.upright)), "\(drawn)")
        #expect(model.activeApp(at: model.camera) == "atlas/home/notes")
    }

    @Test("an active app turned with the phone fills the screen at its new size, with no flight, at its view and still active: on its side, 874 × 402, and upright again")
    func rotationKeepsTheActiveApp() throws {
        let notes = "atlas/home/notes"
        let model = WorldModel(world: try Fixtures.world())
        model.layoutChanged(compact: true)
        model.viewportChanged(to: Self.upright)
        model.focus(on: notes)
        for (size, short) in [(Self.side, true), (Self.upright, false)] {
            model.viewportChanged(to: size)
            model.layoutChanged(compact: true, short: short)
            #expect(model.flight == nil, "\(size)")
            #expect(model.rests(at: try #require(model.view(of: .app(notes)))) && model.restingLevel() == .app(notes), "\(size)")
            let drawn = model.camera.screen(try #require(model.geometry.apps[notes]), in: size)
            #expect(Self.same(drawn, Self.screen(size)), "\(size): \(drawn)")
            #expect(model.activeApp(at: model.camera) == notes, "\(size)")
        }
    }

    @Test("the world is laid out anew for every size: after each of five changes the map's sizes are the viewport's, and every app's panel is the viewport's size")
    func rebuiltForEverySize() throws {
        let model = WorldModel(world: try Fixtures.world())
        model.viewportChanged(to: MapMetrics.reference.panel)
        for size in [Self.upright, Self.side, CGSize(width: 834, height: 1210), CGSize(width: 1440, height: 900), WorldScreen.minimumWindow] {
            model.viewportChanged(to: size)
            #expect(model.geometry.metrics == MapMetrics(viewport: size) && model.metrics == model.geometry.metrics, "\(size)")
            #expect(!model.geometry.apps.isEmpty && model.geometry.apps.values.allSatisfy { abs($0.width - size.width) < 1e-9 && abs($0.height - size.height) < 1e-9 }, "\(size)")
        }
    }

    @Test("a framed card is the screen's width at one to one, drawn from x 0, where the card's rule puts it (`HUDClearanceTests.cardRule`): TechnoCore's lowered until its header row's top is 12 points under the top HUD's foot on an iPhone 17 Pro upright, under its alerts' pill, and in a Mac window 1440 × 900, under its alerts' row; on its side, under the free area's top, which its short top bar does not reach")
    func cardsAtTheScreensWidth() throws {
        // The top HUD's foot: upright the pill's, 138⅓ + 33⅓ = 171⅔; on its
        // side the free area's top, the short HUD's 52, which the top bar's
        // foot, 44⅓, does not reach (`WorldModel.topHUDFoot`); on the Mac
        // the alerts' row's, 111.
        let cases: [(CGSize, Bool, [String: CGRect], CGFloat)] = [
            (Self.upright, false, Clearance.iPhone17ProRegions, 138.33 + 33.33),
            (Self.side, true, Clearance.iPhone17ProSideRegions, 52),
            (Menu.mac, false, Self.macRegions, 111),
        ]
        for (size, short, regions, foot) in cases {
            let model = try Menu.model(size, compact: size.width < 1000)
            if short { model.layoutChanged(compact: true, short: true) }
            model.hudRegions = regions
            #expect(abs(model.topHUDFoot - foot) < 0.01 && abs(Clearance.foot(model) - foot) < 0.01, "\(size): \(model.topHUDFoot)")
            model.toggleFarCast("atlas")
            model.frameCard(.kernel)
            let drawn = try FarCastDepthTests.drawnCard(model, .kernel, at: model.camera)
            #expect(model.camera.scale == 1, "\(size)")
            #expect(abs(drawn.minX) < 1e-6 && abs(drawn.width - size.width) < 1e-6, "\(size): \(drawn)")
            // Placed with its top 8 under the foot, the card has its header
            // row's foot 52 points over it with the sheet's depth left out,
            // at the foot less 44: under the pill's 171⅔ and the Mac's 111
            // well down the screen, and under the side's 52 still 8 points
            // down, on screen. So at every size the camera is lowered, the
            // row's top as drawn 12 under the foot, the card under it.
            let rule = try Clearance.cardRule(model, .kernel, foot: foot)
            #expect(NameKnockoutTests.same(drawn, try FarCastDepthTests.drawnCard(model, .kernel, at: rule.camera)), "\(size): \(rule.row), \(drawn)")
            let row = try #require(model.farcastHeaderRow(at: model.camera))
            #expect(rule.row == .lowered && abs(row.lowerBound - (foot + WorldModel.hudClearance)) <= 0.5, "\(size): \(rule.row), the row \(row)")
            #expect(drawn.minY > row.upperBound, "\(size): \(drawn), the row \(row)")
        }
    }

    @Test("turned with DataSphere's card framed, its HUD and its safe area arriving after the viewport in the same turn: the cards are measured once each, at the new width with the island's 62 points a side, and the card, moved down the sheet by TechnoCore's new height, is framed again at one to one, 874 wide from x 0, its top 8 points under the new top HUD's foot, there still once the turn's measure has run")
    func rotationReframesACard() async throws {
        let clock = WorldModelTests.Clock()
        var measured: [WorldModel.CardMeasure] = []
        let model = try Menu.model(Self.upright, compact: true)
        model.now = { clock.time }
        // Narrower and between wider sides, taller: a tenth of what the card
        // is narrower than 1440, and half its sides; so DataSphere's place,
        // under TechnoCore's card, says the measure TechnoCore had.
        let height = { (app: String, measure: WorldModel.CardMeasure) in
            Menu.card(Menu.heights[app] ?? 200) + (1440 - measure.width) / 10 + (measure.leading + measure.trailing) / 2
        }
        model.measureCard = { app, measure in
            measured.append(measure)
            return height(app.id, measure)
        }
        model.safeArea = Clearance.iPhone17ProSafeArea
        // The HUD's pieces upright, each reported by a view of its own.
        var reporting: [String: UUID] = [:]
        for (name, rect) in Clearance.iPhone17ProRegions.sorted(by: { $0.key < $1.key }) {
            let token = UUID()
            reporting[name] = token
            model.report(name, token: token, frame: rect, layout: name == "alerts" ? .compact : nil)
        }
        model.toggleFarCast("atlas")
        model.frameCard(.storage)
        let id = try #require(model.farcastCards[.storage]?.appID)
        let upright = try FarCastDepthTests.drawnCard(model, .storage, at: model.camera)
        #expect(abs(upright.width - Self.upright.width) < 1e-6 && abs(upright.minY - (model.topHUDFoot + 8)) <= 0.5, "\(upright)")

        // A second later the phone turns, in one turn of the main actor:
        // the viewport first, then the size classes, then the HUD's views,
        // the old going and the new coming, then the safe area.
        measured.removeAll()
        clock.time += .seconds(1)
        model.viewportChanged(to: Self.side)
        model.layoutChanged(compact: true, short: true)
        for (name, token) in reporting.sorted(by: { $0.key < $1.key }) { model.report(name, token: token, frame: nil) }
        for (name, rect) in Clearance.iPhone17ProSideRegions.sorted(by: { $0.key < $1.key }) {
            model.report(name, token: UUID(), frame: rect, layout: name == "alerts" ? .short : nil)
        }
        // Before the safe area: no card measured yet, the cards drawn 874
        // wide with the heights they had upright.
        #expect(measured.isEmpty, "\(measured)")
        let before = try #require(model.farcastSheet?.cards[.storage])
        model.safeArea = Clearance.iPhone17ProSideSafeArea
        let island = WorldModel.CardMeasure(width: Self.side.width, leading: 62, trailing: 62)
        // Measured once each, at the new width and the island's sides.
        #expect(measured.count == 4 && measured.allSatisfy { $0 == island } && model.currentCardMeasure == island, "\(measured)")
        // TechnoCore's card, measured 874 wide within 62 a side, is (1440 −
        // 874) / 10 + 62 − (1440 − 402) / 10 = 14.8 units taller than
        // upright: DataSphere's moved down the sheet by that, and is framed
        // where it now is.
        let kernel = try #require(model.farcastCards[.kernel]?.appID)
        let grown = height(kernel, island) - height(kernel, WorldModel.CardMeasure(width: Self.upright.width, leading: 0, trailing: 0))
        let after = try #require(model.farcastSheet?.cards[.storage])
        #expect(abs((after.minY - before.minY) - grown) < 1e-9 && abs(grown) > 10, "\(before.minY) to \(after.minY), TechnoCore by \(grown)")
        for at in ["at once", "after the turn's measure"] {
            if at != "at once" { await model.cardSettle?.value }
            let drawn = try FarCastDepthTests.drawnCard(model, .storage, at: model.camera)
            #expect(model.camera.scale == 1 && model.flight == nil && model.restingLevel() == .card(id), "\(at)")
            #expect(abs(drawn.minX) < 1e-6 && abs(drawn.width - Self.side.width) < 1e-6, "\(at): \(drawn)")
            // The free area's top, 52, under the top bar's foot, 44⅓.
            #expect(abs(model.topHUDFoot - 52) < 1e-9 && abs(drawn.minY - (model.topHUDFoot + 8)) <= 0.5, "\(at): \(drawn), the foot \(model.topHUDFoot)")
            #expect(measured.count == 4, "\(at): \(measured)")
        }
    }

    @Test("opening atlas's sheet on an iPhone 17 Pro upright flies to its view: with tall cards at 0.4, the scale its cards turn full, its header row's top 32 points under the alerts' pill, 24 under the measured free area's top; with short cards at its fit, between 0.4 and 0.6, its header row and the sheet wholly inside the measured free area, from 8 under the pill to 8 over the minimap")
    func sheetOnThePhone() throws {
        for tall in [true, false] {
            let at = tall ? "tall" : "short"
            let model = try Menu.model(Self.upright, compact: true, heights: tall ? Clearance.heights : Self.short)
            model.hudRegions = Clearance.iPhone17ProRegions
            model.toggleFarCast("atlas")
            let camera = model.camera
            #expect(model.flight?.path.to == camera && model.view(of: .farcast("atlas")) == camera, "\(at)")
            let (row, sheet) = try FarCastDepthTests.drawnSheet(model, at: camera)
            let free = model.hudFree
            let foot = model.topHUDFoot
            #expect(abs(free.minY - (foot + 8)) < 1e-9 && abs(free.maxY - 722) < 0.5, "\(at): \(free)")
            if tall {
                // 1428 units under a 136.7-unit header band fit the free area
                // only at (542.3 − 48) / 1564.7 = 0.32.
                #expect(camera.scale == MapLevels.full, "\(at): \(camera)")
                #expect(abs(row.minY - (foot + 32)) <= 0.5 && abs(sheet.midX - free.midX) <= 0.5, "\(at): \(row), \(sheet)")
            } else {
                // 852 units under the band, 442 wide: at (542.3 − 48) /
                // 988.7 = 0.5, across at (386 − 48) / 442 = 0.76.
                let frame = try #require(model.farcastSheet).frame
                let band = try #require(model.geometry.territories["atlas"]).header
                let rect = frame.union(CGRect(x: frame.minX, y: band.minY, width: frame.width, height: band.height))
                let fit = min((free.width - 48) / rect.width, (free.height - 48) / rect.height, CameraBounds.fitMaxScale)
                #expect(fit > MapLevels.full + 0.05 && fit < CameraBounds.fitMaxScale - 0.05 && abs(camera.scale - fit) < 1e-9, "\(at): \(camera), the fit \(fit)")
                #expect(free.contains(row) && free.contains(sheet), "\(at): \(row), \(sheet) in \(free)")
            }
        }
    }

    @Test("a tap on TechnoCore's card at the sheet's view, at 0.4, frames it at one to one, drawn from x 0 and the screen's width: on an iPhone 17 Pro upright and in a Mac window 1440 × 900")
    func tapAtTheSheet() throws {
        for (size, regions) in [(Self.upright, Clearance.iPhone17ProRegions), (Menu.mac, Self.macRegions)] {
            let clock = WorldModelTests.Clock()
            let model = try Menu.model(size, compact: size.width < 1000, heights: Clearance.heights)
            model.now = { clock.time }
            model.hudRegions = regions
            model.toggleFarCast("atlas")
            #expect(model.camera.scale == MapLevels.full, "\(size): \(model.camera)")
            clock.time += .seconds(1)
            model.tapCard(.kernel)
            let camera = model.camera
            let drawn = try FarCastDepthTests.drawnCard(model, .kernel, at: camera)
            #expect(model.flight?.path.to == camera && camera.scale == 1, "\(size): \(camera)")
            #expect(abs(drawn.minX) < 1e-6 && abs(drawn.width - size.width) < 1e-6, "\(size): \(drawn)")
        }
    }

    @Test(
        "during a live resize with the sheet open, thirty widths 10 ms apart: the cards are measured at the end of the first's turn, the size quiet a second before it, and then once each 0.3 s after the last, at the last width, and at no change between; at every change the map is laid out at that size and the sheet at that width, with the heights the cards last had",
        // Its waits give the main actor up, and every other test of the
        // run is ahead of them: the limit guards against a wait that never
        // ends, not against a slow run.
        .timeLimit(.minutes(10))
    )
    func liveResize() async throws {
        let clock = WorldModelTests.Clock()
        let settle = ManualClock()
        let model = WorldModel(world: try Fixtures.world())
        model.now = { clock.time }
        model.sleep = { try await settle.sleep(for: $0) }
        var measured: [WorldModel.CardMeasure] = []
        // Narrower, taller: a tenth of what the card is narrower than 1440,
        // so a card's height says the width it was measured at.
        let height = { (app: String, width: CGFloat) in Menu.card(Menu.heights[app] ?? 200) + (1440 - width) / 10 }
        model.measureCard = { app, measure in
            measured.append(measure)
            return height(app.id, measure.width)
        }
        model.viewportChanged(to: Menu.mac)
        model.toggleFarCast("atlas")
        #expect(measured.count == 4)
        // DataSphere's card framed: its place on the sheet is under
        // TechnoCore's, whose height the settle changes.
        model.frameCard(.storage)
        let datasphere = try #require(model.farcastCards[.storage]?.appID)
        measured.removeAll()
        clock.time += .seconds(1)
        let widths = (0..<30).map { 1400 - 20 * CGFloat($0) }
        for (i, width) in widths.enumerated() {
            if i > 0 { clock.time += .milliseconds(10) }
            let size = CGSize(width: width, height: 900)
            model.viewportChanged(to: size)
            // The first change, after a quiet size, measures at the end of
            // its turn, which ends long before the next change 10 ms later.
            if i == 0 { await model.cardSettle?.value }
            #expect(model.geometry.metrics == MapMetrics(viewport: size) && model.metrics == model.geometry.metrics, "\(width)")
            let sheet = try #require(model.farcastSheet)
            #expect(sheet.cardWidth == width, "\(width)")
            for role in FarCastSheet.order {
                let id = try #require(model.farcastCards[role]?.appID)
                #expect(sheet.cards[role]?.width == width && sheet.cards[role]?.height == height(id, 1400), "\(width) \(role)")
            }
        }
        // The first change alone, each card once, at 1400.
        #expect(measured.count == 4 && measured.allSatisfy { $0 == WorldModel.CardMeasure(width: 1400, leading: 0, trailing: 0) }, "\(measured)")
        // The wait for a quiet size, 0.3 s after the last change.
        let wait = try #require(model.cardSettle)
        await settle.sleeper(until: ManualClock.at(WorldModel.cardSettleDelay))
        #expect(measured.count == 4)
        settle.advance(by: WorldModel.cardSettleDelay)
        await wait.value
        let last = try #require(widths.last)
        #expect(measured.count == 8 && measured.dropFirst(4).allSatisfy { $0 == WorldModel.CardMeasure(width: last, leading: 0, trailing: 0) }, "\(measured)")
        #expect(model.cardSettle == nil)
        let sheet = try #require(model.farcastSheet)
        for role in FarCastSheet.order {
            let id = try #require(model.farcastCards[role]?.appID)
            #expect(sheet.cards[role]?.width == last && sheet.cards[role]?.height == height(id, last), "\(role)")
        }
        // TechnoCore's card grew by 58 units, (1400 − 820) / 10, so
        // DataSphere's moved down: it is framed again where it now is.
        let view = try #require(model.fitted(.card(datasphere)))
        #expect(model.rests(at: view) && model.restingLevel() == .card(datasphere), "\(model.camera), not \(view)")
        let drawn = try FarCastDepthTests.drawnCard(model, .storage, at: model.camera)
        #expect(abs(drawn.minX) < 1e-6 && abs(drawn.width - last) < 1e-6, "\(drawn)")
    }

    @Test("two windows of different sizes read one store the same way: a repo dragged a cell in a phone's window is on the same cell in a Mac window's, and in the phone's window laid out at the Mac's size the map is the Mac's")
    func twoSizesOneStore() throws {
        let suite = "farsight.tests.\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let world = try Fixtures.world()
        let store = ArrangementStore(defaults: defaults)
        let phone = WorldModel(world: world, store: store)
        phone.layoutChanged(compact: true)
        phone.viewportChanged(to: Self.upright)
        let start = phone.position(of: .group("atlas/dev"))
        // dev taken by its header and moved a pitch right, past atlas's
        // three columns, where nothing stands.
        let header = phone.camera.screen(try #require(phone.geometry.groups["atlas/dev"]).header.origin, in: Self.upright)
        let point = CGPoint(x: header.x + 10, y: header.y + 2)
        #expect(phone.beginMove(.group("atlas/dev"), at: point))
        phone.move(.group("atlas/dev"), to: CGPoint(x: point.x + phone.metrics.pitch.width * phone.camera.scale, y: point.y))
        phone.endMove(.group("atlas/dev"))
        #expect(phone.position(of: .group("atlas/dev")) == start + Arrangement.Cell(col: 1, row: 0))
        let cells = phone.arrangement

        let mac = WorldModel(world: world, store: store)
        mac.viewportChanged(to: Menu.mac)
        #expect(mac.arrangement == cells)
        let grid = try #require(mac.geometry.grids["atlas"])
        let origin = try #require(cells.groupOrigins["atlas/dev"])
        let forge = origin + (cells.appOffsets["atlas/dev/forge"] ?? .zero)
        #expect(mac.geometry.apps["atlas/dev/forge"] == grid.rect(forge) && grid.panel == Menu.mac)
        phone.viewportChanged(to: Menu.mac)
        #expect(phone.arrangement == cells && phone.geometry == mac.geometry)
    }

    @Test("a camera at no level keeps its point in the app it lay in, and in the wall it lay in, when a new window lays the world out anew: at the same share of the app's and of the wall's new rects, at its scale, far from where the world point under the old centre lies on the new map")
    func anchoredResize() throws {
        // photos at (0.3, 0.6) of its panel, at 0.5; then the street under
        // photos, in atlas's wall and in no panel, at 0.3.
        for (inApp, scale) in [(true, CGFloat(0.5)), (false, 0.3)] {
            let model = WorldModel(world: try Fixtures.world())
            model.viewportChanged(to: Menu.mac)
            let photos = try #require(model.geometry.apps["atlas/home/photos"])
            let shop = try #require(model.geometry.groups["atlas/shop"]).frame
            let wall = try #require(model.geometry.territories["atlas"]).frame
            let point = inApp
                ? CGPoint(x: photos.minX + 0.3 * photos.width, y: photos.minY + 0.6 * photos.height)
                : CGPoint(x: photos.midX, y: (photos.maxY + shop.minY) / 2)
            try RenderHarness.put(model, at: point, scale: scale)
            #expect(model.restingLevel() == nil)
            let anchor = model.mapAnchor(at: model.camera.center)
            if inApp {
                #expect({ if case .app("atlas/home/photos", _) = anchor { true } else { false } }(), "\(anchor)")
            } else {
                #expect({ if case .territory("atlas", _) = anchor { true } else { false } }(), "\(anchor)")
            }
            let share = inApp
                ? CGPoint(x: 0.3, y: 0.6)
                : CGPoint(x: (point.x - wall.minX) / wall.width, y: (point.y - wall.minY) / wall.height)
            model.viewportChanged(to: Self.upright)
            let rect = inApp ? try #require(model.geometry.apps["atlas/home/photos"]) : try #require(model.geometry.territories["atlas"]).frame
            let kept = CGPoint(x: rect.minX + share.x * rect.width, y: rect.minY + share.y * rect.height)
            let at = inApp ? "in photos" : "in atlas's wall"
            #expect(model.camera.scale == scale, "\(at)")
            #expect(hypot(model.camera.center.x - kept.x, model.camera.center.y - kept.y) < 1e-6, "\(at): \(model.camera.center), not \(kept)")
            // The map's sizes went from 900 to 402: the point kept lies far
            // from the old centre's world point, which a camera that kept
            // its centre would show; and no limit moved the camera.
            #expect(hypot(kept.x - point.x, kept.y - point.y) > 500, "\(at): \(kept), \(point)")
            #expect(model.bounds.clamped(Camera(center: kept, scale: scale)) == Camera(center: kept, scale: scale), "\(at)")
        }
    }

    /// The phone's HUD reported upright by a view of its own each, as the
    /// HUD reports it (`WorldModel.report`): the tokens, to withdraw them.
    static func reportUpright(_ model: WorldModel) -> [String: UUID] {
        var reporting: [String: UUID] = [:]
        for (name, rect) in Clearance.iPhone17ProRegions.sorted(by: { $0.key < $1.key }) {
            let token = UUID()
            reporting[name] = token
            model.report(name, token: token, frame: rect, layout: name == "alerts" ? .compact : nil)
        }
        return reporting
    }

    /// The phone turned onto its side in one turn of the main actor: the
    /// viewport first, then the size classes, then the HUD's views, the
    /// upright ones going and the side ones coming, then the safe area.
    static func turn(_ model: WorldModel, reporting: [String: UUID]) {
        model.viewportChanged(to: side)
        model.layoutChanged(compact: true, short: true)
        for (name, token) in reporting.sorted(by: { $0.key < $1.key }) { model.report(name, token: token, frame: nil) }
        for (name, rect) in Clearance.iPhone17ProSideRegions.sorted(by: { $0.key < $1.key }) {
            model.report(name, token: UUID(), frame: rect, layout: name == "alerts" ? .short : nil)
        }
        model.safeArea = Clearance.iPhone17ProSideSafeArea
    }

    @Test("turned with atlas's sheet open at its own view, its HUD and its safe area arriving after the viewport: the sheet is framed again at its view at the new size, with no flight, and rests there still once the turn's measure has run")
    func rotationAtTheSheetsView() async throws {
        let clock = WorldModelTests.Clock()
        let model = try Menu.model(Self.upright, compact: true)
        model.now = { clock.time }
        model.safeArea = Clearance.iPhone17ProSafeArea
        let reporting = Self.reportUpright(model)
        model.toggleFarCast("atlas")
        #expect(model.restingLevel() == .farcast("atlas"))
        let upright = model.camera
        clock.time += .seconds(1)
        Self.turn(model, reporting: reporting)
        #expect(model.farcastSheet?.cardWidth == Self.side.width)
        for at in ["at once", "after the turn's measure"] {
            if at != "at once" { await model.cardSettle?.value }
            let view = try #require(model.view(of: .farcast("atlas")))
            #expect(!WorldModel.camera(upright, restsAt: view), "\(at): the sheet's view did not move")
            #expect(model.flight == nil && model.restingLevel() == .farcast("atlas") && model.rests(at: view), "\(at): \(model.camera), not \(view)")
        }
    }

    @Test("turned while a tap on TechnoCore's card flies to it: the flight ends, and the card is framed at one to one at the new size, 874 wide from x 0, where the card's rule puts it (`HUDClearanceTests.cardRule`), lowered until atlas's header row's top is 12 points under the new top HUD's foot, there still once the turn's measure has run")
    func rotationMidFlightToACard() async throws {
        let clock = WorldModelTests.Clock()
        let model = try Menu.model(Self.upright, compact: true, heights: Clearance.heights)
        model.now = { clock.time }
        model.safeArea = Clearance.iPhone17ProSafeArea
        let reporting = Self.reportUpright(model)
        model.toggleFarCast("atlas")
        clock.time += .seconds(1)
        model.tapCard(.kernel)
        let id = try #require(model.farcastCards[.kernel]?.appID)
        #expect(model.flight != nil && model.restingLevel() == .card(id))
        clock.time += .milliseconds(100)
        Self.turn(model, reporting: reporting)
        for at in ["at once", "after the turn's measure"] {
            if at != "at once" { await model.cardSettle?.value }
            let drawn = try FarCastDepthTests.drawnCard(model, .kernel, at: model.camera)
            #expect(model.flight == nil && model.camera.scale == 1 && model.restingLevel() == .card(id), "\(at): \(model.camera)")
            #expect(abs(drawn.minX) < 1e-6 && abs(drawn.width - Self.side.width) < 1e-6, "\(at): \(drawn)")
            let rule = try Clearance.cardRule(model, .kernel, foot: model.topHUDFoot)
            #expect(NameKnockoutTests.same(drawn, try FarCastDepthTests.drawnCard(model, .kernel, at: rule.camera)), "\(at): \(rule.row), \(drawn), the foot \(model.topHUDFoot)")
            // On its side the foot is the free area's top, 52, which the top
            // bar does not reach: placed 8 under it, the card has its header
            // row's foot 52 over it with the sheet's depth left out, 8 points
            // down, on screen, so it is lowered.
            let row = try #require(model.farcastHeaderRow(at: model.camera))
            #expect(abs(model.topHUDFoot - 52) < 0.01 && rule.row == .lowered && abs(row.lowerBound - (52 + WorldModel.hudClearance)) <= 0.5, "\(at): \(rule.row), the row \(row), the foot \(model.topHUDFoot)")
        }
    }

    @Test("in a Mac window with DataSphere's card framed, a resize a second after the last whose width changes the cards' heights: the cards are measured at the new width at the end of its turn, and the card, moved down the sheet by TechnoCore's taller card, is framed again where it now is, 1000 wide from x 0, its top 8 points under the top HUD's foot")
    func quietCardResize() async throws {
        let clock = WorldModelTests.Clock()
        let model = try Menu.model(Menu.mac)
        model.now = { clock.time }
        // A unit taller for each 4 points the card is narrower than 1440.
        let height = { (app: String, width: CGFloat) in Menu.card(Menu.heights[app] ?? 200) + (1440 - width) / 4 }
        model.measureCard = { app, measure in height(app.id, measure.width) }
        model.hudRegions = Self.macRegions
        model.toggleFarCast("atlas")
        model.frameCard(.storage)
        let id = try #require(model.farcastCards[.storage]?.appID)
        let kernel = try #require(model.farcastCards[.kernel]?.appID)
        clock.time += .seconds(1)
        let size = CGSize(width: 1000, height: 700)
        model.viewportChanged(to: size)
        await model.cardSettle?.value
        let sheet = try #require(model.farcastSheet)
        // TechnoCore's card is (1440 − 1000) / 4 = 110 units taller than at
        // 1440: DataSphere's stands that much further down the sheet.
        let card = try #require(sheet.cards[.storage]), first = try #require(sheet.cards[.kernel])
        #expect(first.height == height(kernel, 1000) && abs(card.minY - first.maxY - FarCastSheet.cardGap) < 1e-9, "\(first), \(card)")
        let view = try #require(model.fitted(.card(id)))
        #expect(model.rests(at: view) && model.restingLevel() == .card(id), "\(model.camera), not \(view)")
        let drawn = try FarCastDepthTests.drawnCard(model, .storage, at: model.camera)
        #expect(abs(drawn.minX) < 1e-6 && abs(drawn.width - size.width) < 1e-6, "\(drawn)")
        #expect(abs(drawn.minY - (model.topHUDFoot + WorldModel.cardClearance)) <= 0.5, "\(drawn), the foot \(model.topHUDFoot)")
    }

    @Test(
        "during a live resize, each change cancels the wait the change before it started: a wait due 0.3 s after a change that another change 0.2 s later cancelled measures nothing when its time comes, and the later change's wait, due 0.3 s after it, measures each card once at the last width",
        // Its waits give the main actor up, and every other test of the
        // run is ahead of them: the limit guards against a wait that never
        // ends, not against a slow run.
        .timeLimit(.minutes(10))
    )
    func earlierWaitCancelled() async throws {
        let clock = WorldModelTests.Clock()
        let settle = ManualClock()
        let model = try Menu.model(Menu.mac)
        model.now = { clock.time }
        model.sleep = { try await settle.sleep(for: $0) }
        var measured: [WorldModel.CardMeasure] = []
        model.measureCard = { app, measure in
            measured.append(measure)
            return Menu.card(Menu.heights[app.id] ?? 200) + (1440 - measure.width) / 10
        }
        model.toggleFarCast("atlas")
        clock.time += .seconds(1)
        model.viewportChanged(to: CGSize(width: 1400, height: 900))
        await model.cardSettle?.value
        measured.removeAll()
        // 10 ms later a change waits until 0.3 s on the wait's clock.
        clock.time += .milliseconds(10)
        model.viewportChanged(to: CGSize(width: 1380, height: 900))
        let first = try #require(model.cardSettle)
        await settle.sleeper(until: ManualClock.at(.milliseconds(300)))
        // 0.2 s later another: it cancels that wait and waits until 0.5 s.
        settle.advance(by: .milliseconds(200))
        clock.time += .milliseconds(200)
        model.viewportChanged(to: CGSize(width: 1360, height: 900))
        let second = try #require(model.cardSettle)
        #expect(first.isCancelled && !second.isCancelled)
        await settle.sleeper(until: ManualClock.at(.milliseconds(500)))
        // At 0.35 s the first wait's time has come and gone: nothing is
        // measured.
        settle.advance(by: .milliseconds(150))
        await first.value
        #expect(measured.isEmpty, "\(measured)")
        // At 0.5 s the second's: each card once, at the last width.
        settle.advance(by: .milliseconds(150))
        await second.value
        #expect(measured.count == 4 && measured.allSatisfy { $0 == WorldModel.CardMeasure(width: 1360, leading: 0, trailing: 0) }, "\(measured)")
        #expect(model.cardSettle == nil)
    }

    @Test(
        "with the camera at no level far down a tall sheet, a live resize whose cards come out short when the wait ends: the sheet shrinks under the camera, which is brought inside the smaller sheet's reach",
        .timeLimit(.minutes(10))
    )
    func settleKeepsTheCameraInside() async throws {
        let clock = WorldModelTests.Clock()
        let settle = ManualClock()
        let model = try Menu.model(Menu.mac)
        model.now = { clock.time }
        model.sleep = { try await settle.sleep(for: $0) }
        // Pages 1500 points tall on cards 1400 wide and wider, 100 on
        // narrower ones.
        model.measureCard = { _, measure in Menu.card(measure.width >= 1400 ? 1500 : 100) }
        model.toggleFarCast("atlas")
        let tall = try #require(model.farcastSheet).frame
        // As far down the tall sheet as the camera goes.
        model.look(at: CGPoint(x: tall.midX, y: tall.maxY + 10_000), animated: false)
        #expect(model.restingLevel() == nil)
        clock.time += .seconds(1)
        model.viewportChanged(to: CGSize(width: 1400, height: 900))
        await model.cardSettle?.value
        clock.time += .milliseconds(10)
        model.viewportChanged(to: CGSize(width: 1380, height: 900))
        let wait = try #require(model.cardSettle)
        let before = model.camera
        #expect(model.reach.clamped(before) == before && model.restingLevel() == nil)
        await settle.sleeper(until: ManualClock.at(WorldModel.cardSettleDelay))
        settle.advance(by: WorldModel.cardSettleDelay)
        await wait.value
        let short = try #require(model.farcastSheet).frame
        #expect(short.height < tall.height / 4, "\(short), \(tall)")
        // The camera before lies outside the smaller sheet's reach: it is
        // brought inside, up the map, still at no level.
        #expect(model.reach.clamped(before) != before)
        #expect(model.reach.clamped(model.camera) == model.camera && model.camera.center.y < before.center.y - 1000, "\(model.camera), from \(before)")
        #expect(model.restingLevel() == nil)
    }

    @Test(
        "a drag taken during a live resize's wait holds the camera where it is through the cards' measure, which lays the sheet out anew; the drop then frames the sheet again at its view, with the cards' new heights",
        .timeLimit(.minutes(10))
    )
    func settleUnderADrag() async throws {
        let clock = WorldModelTests.Clock()
        let settle = ManualClock()
        let model = try Menu.model(Menu.mac)
        model.now = { clock.time }
        model.sleep = { try await settle.sleep(for: $0) }
        // Pages 150 points tall on a card 1440 wide, a unit taller for each
        // 4 points narrower: the sheet's view, its fit, moves with them.
        let height = { (width: CGFloat) in Menu.card(150) + (1440 - width) / 4 }
        model.measureCard = { _, measure in height(measure.width) }
        model.hudRegions = Self.macRegions
        model.toggleFarCast("atlas")
        clock.time += .seconds(1)
        model.viewportChanged(to: CGSize(width: 1400, height: 900))
        await model.cardSettle?.value
        #expect(model.restingLevel() == .farcast("atlas"))
        clock.time += .milliseconds(10)
        model.viewportChanged(to: CGSize(width: 1000, height: 900))
        let wait = try #require(model.cardSettle)
        #expect(model.restingLevel() == .farcast("atlas"))
        // borealis's lab taken by its header during the wait.
        let header = try #require(model.geometry.groups["borealis/lab"]).header
        let point = model.camera.screen(CGPoint(x: header.minX + 10, y: header.midY), in: model.viewport)
        #expect(model.beginMove(.group("borealis/lab"), at: point))
        let held = model.camera
        await settle.sleeper(until: ManualClock.at(WorldModel.cardSettleDelay))
        settle.advance(by: WorldModel.cardSettleDelay)
        await wait.value
        // The cards measured 1000 wide, 110 units taller, and the sheet laid
        // out with them; the camera where the drag found it, off the
        // sheet's new view.
        let sheet = try #require(model.farcastSheet)
        #expect(FarCastSheet.order.allSatisfy { sheet.cards[$0]?.height == height(1000) }, "\(sheet.cards)")
        #expect(model.camera == held, "\(model.camera), not \(held)")
        let view = try #require(model.view(of: .farcast("atlas")))
        #expect(!model.rests(at: view), "the sheet's view did not move: \(view)")
        model.endMove(.group("borealis/lab"))
        let dropped = try #require(model.view(of: .farcast("atlas")))
        #expect(model.restingLevel() == .farcast("atlas") && model.rests(at: dropped), "\(model.camera), not \(dropped)")

        // Again in a live resize's wait, 1380 wide, a width the cards were
        // not measured at: the sheet framed again with the heights they
        // last had, 1000 wide, at 0.4, too tall for the free area. Then
        // borealis's lab taken, and the cards measured under the drag, 95
        // units shorter each, so the sheet fits the free area closer than
        // 0.4: its view moved off the camera. Then a live read drops the
        // lab, and the drag with it: the camera stays where the drag held
        // it, and the measure's step goes with the drag, so a later drop,
        // atlas's dev taken and put back, leaves the camera there too.
        model.viewportChanged(to: CGSize(width: 1380, height: 900))
        let again = try #require(model.cardSettle)
        let lab = try #require(model.geometry.groups["borealis/lab"]).header
        #expect(model.beginMove(.group("borealis/lab"), at: model.camera.screen(CGPoint(x: lab.minX + 10, y: lab.midY), in: model.viewport)))
        let holding = model.camera
        await settle.sleeper(until: ManualClock.at(WorldModel.cardSettleDelay * 2))
        settle.advance(by: WorldModel.cardSettleDelay)
        await again.value
        let moved = try #require(model.view(of: .farcast("atlas")))
        #expect(model.camera == holding && !model.rests(at: moved), "\(model.camera), the view \(moved)")
        model.update(world: try Self.withoutLab())
        #expect(model.geometry.groups["borealis/lab"] == nil && model.camera == holding, "\(model.camera), not \(holding)")
        let dev = try #require(model.geometry.groups["atlas/dev"]).header
        #expect(model.beginMove(.group("atlas/dev"), at: model.camera.screen(CGPoint(x: dev.minX + 10, y: dev.midY), in: model.viewport)))
        model.endMove(.group("atlas/dev"))
        #expect(model.camera == holding && model.flight == nil, "\(model.camera), not \(holding)")
    }

    /// The fixture without borealis's lab, its two apps, their lines and
    /// any alert about them.
    static func withoutLab() throws -> World {
        var world = try Fixtures.world()
        let gone: Set<String> = ["borealis/lab/wiki", "borealis/lab/renderer"]
        let leaves = { (end: Endpoint) -> Bool in
            if case .app(let id) = end { return gone.contains(id) }
            return false
        }
        let borealis = try #require(world.instances.firstIndex { $0.id == "borealis" })
        world.instances[borealis].groups.removeAll { $0.id == "borealis/lab" }
        world.connections.removeAll { leaves($0.from) || leaves($0.to) }
        world.alerts.removeAll { alert in
            if case .app(let id) = alert.subject { return gone.contains(id) }
            return false
        }
        try world.validate()
        return world
    }

    @Test("a new viewport during a flight to no level, a fling's glide, a zoom step or the minimap's look, halfway through, keeps the point at the viewport's centre, as the camera is drawn then, where it lies in what it lay in, at the scale drawn, not the flight's goal: from a Mac window to an iPhone 17 Pro upright; with atlas's sheet open, a zoom step over DataSphere's card keeps the sheet's own point there, as the sheet is drawn then")
    func rotationMidGlide() throws {
        for kind in ["fling", "zoom step", "minimap"] {
            let clock = WorldModelTests.Clock()
            let model = WorldModel(world: try Fixtures.world())
            model.now = { clock.time }
            model.viewportChanged(to: Menu.mac)
            let photos = try #require(model.geometry.apps["atlas/home/photos"])
            try RenderHarness.put(model, at: CGPoint(x: photos.midX, y: photos.midY), scale: 0.5)
            switch kind {
            case "fling":
                model.panChanged(.zero)
                model.panChanged(CGSize(width: -40, height: 0))
                model.panEnded(CGSize(width: -40, height: 0), predicted: CGSize(width: -640, height: 0))
            case "zoom step":
                model.zoomStep(0.5, at: CGPoint(x: 400, y: 300))
            default:
                model.look(at: CGPoint(x: photos.minX - 300, y: photos.midY), animated: true)
            }
            let flight = try #require(model.flight, "\(kind)")
            #expect(flight.path.style == .glide && model.restingLevel() == nil, "\(kind)")
            // Halfway through its time: a glide's 0.45 s.
            clock.time += .milliseconds(Int((flight.path.duration * 500).rounded()))
            let drawn = flight.path.camera(at: 0.5)
            let anchor = model.mapAnchor(at: drawn.center)
            let goal = model.mapAnchor(at: flight.path.to.center)
            model.viewportChanged(to: Self.upright)
            let kept = Camera(center: model.geometry.point(for: anchor, sheet: nil), scale: drawn.scale)
            #expect(model.flight == nil, "\(kind)")
            #expect(model.reach.clamped(kept) == kept, "\(kind): a limit moves \(kept)")
            #expect(abs(model.camera.scale - kept.scale) < 1e-9 && hypot(model.camera.center.x - kept.center.x, model.camera.center.y - kept.center.y) < 1e-6, "\(kind): \(model.camera), not \(kept)")
            // The goal's point lies elsewhere on the new map, or at another
            // scale: a camera anchored there would be seen.
            let landed = model.geometry.point(for: goal, sheet: nil)
            #expect(hypot(landed.x - kept.center.x, landed.y - kept.center.y) > 20 || abs(flight.path.to.scale - kept.scale) > 0.01, "\(kind)")
        }

        // atlas's sheet open, the camera on DataSphere's card at 0.5: a zoom
        // step out to 0.25, halfway through its time, where the sheet is
        // hung by a band, and moved at a depth, that change with the scale.
        let clock = WorldModelTests.Clock()
        let model = try Menu.model(Menu.mac)
        model.now = { clock.time }
        model.toggleFarCast("atlas")
        model.show(.farcast("atlas"))
        let card = try #require(model.farcastSheet?.cards[.storage])
        try RenderHarness.put(model, at: CGPoint(x: card.midX, y: card.midY), scale: 0.5)
        let centre = CGPoint(x: Menu.mac.width / 2, y: Menu.mac.height / 2)
        model.zoomStep(0.5, at: centre)
        let flight = try #require(model.flight)
        #expect(flight.path.style == .glide && model.restingLevel() == nil)
        clock.time += .milliseconds(Int((flight.path.duration * 500).rounded()))
        let drawn = flight.path.camera(at: 0.5)
        let frame = try #require(model.farcastSheet).frame
        // The sheet's point under the centre as the sheet is drawn at that
        // camera; and the point the world point there finds as the sheet is
        // drawn at the flight's goal, elsewhere on the sheet.
        let point = try #require(model.farcastSheetPoint(under: centre, at: drawn))
        let atGoal = try #require(model.farcastSheetPoint(under: flight.path.to.screen(drawn.center, in: Menu.mac), at: flight.path.to))
        try #require(hypot(point.x - atGoal.x, point.y - atGoal.y) * drawn.scale > 2, "\(point), \(atGoal)")
        let anchor = model.geometry.anchor(at: drawn.center, sheet: (frame: frame, point: point))
        model.viewportChanged(to: Self.upright)
        #expect(model.flight == nil && abs(model.camera.scale - drawn.scale) < 1e-9, "\(model.camera)")
        // The sheet's point, where it lies on the sheet laid out at the new
        // size, is drawn at the new screen's centre.
        let kept = model.geometry.point(for: anchor, sheet: try #require(model.farcastSheet).frame)
        let at = try #require(model.drawn(sheetPoint: kept, at: model.camera))
        #expect(hypot(at.x - Self.upright.width / 2, at.y - Self.upright.height / 2) < 1e-6, "\(at)")
    }

    @Test("a camera resting at a level is framed at it again after every viewport change, from each of five sizes to each other: the whole world, both instances, three groups and two apps, on an iPhone 17 Pro upright and on its side, the Mac's smallest window, an 11-inch iPad upright and a Mac window 1440 × 900")
    func restingLevelsAtEverySize() throws {
        let sizes: [(CGSize, Bool, Bool)] = [
            (Self.upright, true, false), (Self.side, true, true), (WorldScreen.minimumWindow, false, false),
            (CGSize(width: 834, height: 1210), false, false), (Menu.mac, false, false),
        ]
        let targets: [WorldModel.Target] = [
            .world, .instance("atlas"), .instance("borealis"), .group("atlas/dev"), .group("atlas/shop"), .group("borealis/lab"),
            .app("atlas/dev/forge"), .app("borealis/lab/renderer"),
        ]
        var pairs = 0
        let world = try Fixtures.world()
        for target in targets {
            for (start, compact, short) in sizes {
                for (end, _, _) in sizes where end != start {
                    let model = WorldModel(world: world)
                    model.layoutChanged(compact: compact, short: short)
                    model.viewportChanged(to: start)
                    model.show(target)
                    try #require(model.restingLevel() == target, "\(target) at \(start)")
                    model.viewportChanged(to: end)
                    let view = try #require(model.view(of: target))
                    #expect(model.restingLevel() == target && model.rests(at: view), "\(target), \(start) to \(end): \(model.camera), not \(view)")
                    pairs += 1
                }
            }
        }
        #expect(pairs == 160)
    }

    @Test("at the world's view the lines' labels beside the hosts and the devices lie wholly on the screen at every size, the world's fit making room for them where they are drawn, whatever the legend's filter shows: an iPhone 17 Pro upright and on its side, the Mac's smallest window, an 11-inch iPad upright and a Mac window 1440 × 900")
    func worldViewHoldsItsLabels() throws {
        let fixture = try Fixtures.world()
        var blank = fixture
        for i in blank.connections.indices { blank.connections[i].label = "" }
        let sizes: [(CGSize, Bool, Bool)] = [
            (Self.upright, true, false), (Self.side, true, true), (WorldScreen.minimumWindow, false, false),
            (CGSize(width: 834, height: 1210), false, false), (Menu.mac, false, false),
        ]
        var labelled = 0
        for (size, compact, short) in sizes {
            let model = WorldModel(world: fixture), bare = WorldModel(world: blank)
            for m in [model, bare] {
                m.layoutChanged(compact: compact, short: short)
                m.viewportChanged(to: size)
            }
            let camera = model.camera
            #expect(model.restingLevel() == .world, "\(size)")
            // The chips: where the over tier with the labels differs from it
            // with none, at the world's view.
            let with = try WallpaperTests.render(ConnectionLayer(model: model, camera: camera, viewport: size, tier: .over), size: size)
            let without = try WallpaperTests.render(ConnectionLayer(model: bare, camera: camera, viewport: size, tier: .over), size: size)
            var chips = CGRect.null
            for y in 0..<with.height {
                for x in 0..<with.width where NameKnockoutTests.differs(with.pixels.rgb(x, y), without.pixels.rgb(x, y)) {
                    chips = chips.union(CGRect(x: CGFloat(x) / 2, y: CGFloat(y) / 2, width: 0.5, height: 0.5))
                }
            }
            if ConnectionLayer.drawsLabels(at: camera.scale, unit: model.metrics.unit) {
                labelled += 1
                #expect(!chips.isNull, "\(size): no label drawn at \(camera.scale)")
            }
            #expect(chips.isNull || Self.screen(size).insetBy(dx: 1, dy: 1).contains(chips), "\(size): the labels reach \(chips)")
            // The view makes room for every line's label, whatever the
            // legend's filter draws: with no line shown it does not move.
            model.filter = .off
            #expect(model.fitted(.world) == camera, "\(size): \(String(describing: model.fitted(.world))), not \(camera)")
        }
        // Drawn at the world's view on the iPad and the Mac.
        #expect(labelled >= 2)
    }

    /// Where `drawn` differs from `bare`, both drawn at twice their size, in
    /// points: null where they are alike.
    static func differing(_ drawn: NameKnockoutTests.Drawn, _ bare: NameKnockoutTests.Drawn) -> CGRect {
        var found = CGRect.null
        for y in 0..<drawn.height {
            for x in 0..<drawn.width where NameKnockoutTests.differs(drawn.pixels.rgb(x, y), bare.pixels.rgb(x, y)) {
                found = found.union(CGRect(x: CGFloat(x) / 2, y: CGFloat(y) / 2, width: 0.5, height: 0.5))
            }
        }
        return found
    }

    /// The fixture with ubuntu-vm's keeper line labelled 80 characters long,
    /// far wider than its device's card at the world's view.
    static func longKeeperWorld() throws -> World {
        var world = try Fixtures.world()
        let line = try #require(world.connections.firstIndex { $0.id == "e11" })
        world.connections[line].label = "keeper · keyholder only · on a long lease, renewed by hand on this Mac each week"
        try world.validate()
        return world
    }

    @Test("at the world's view a device's line's label wider than its card, which reaches past the world's left edge where the world is fitted alone, is drawn wholly on the screen; and every label drawn there lies inside what the view fits, the screen less the HUD's insets and the fit's margin, where the labels need the world fitted again more than once too: Mac windows 1440 × 900, 1920 × 1080 and 2560 × 1440")
    func worldViewRefits() throws {
        let world = try Self.longKeeperWorld()
        var blank = world
        if let line = blank.connections.firstIndex(where: { $0.id == "e11" }) { blank.connections[line].label = "" }
        var labelled = 0, refitted = 0
        for size in [Menu.mac, CGSize(width: 1920, height: 1080), CGSize(width: 2560, height: 1440)] {
            let model = WorldModel(world: world), bare = WorldModel(world: blank)
            for m in [model, bare] {
                m.layoutChanged(compact: false)
                m.viewportChanged(to: size)
            }
            let camera = model.camera
            let unit = model.metrics.unit
            guard ConnectionLayer.drawsLabels(at: camera.scale, unit: unit) else { continue }
            labelled += 1
            // The world fitted alone: with the keeper's label blank, every
            // label lies right of the world's left edge; with it long, one
            // reaches past it.
            let bounds = model.geometry.bounds
            let alone = CameraBounds.fitting(bounds, in: size, insets: model.hudInsets)
            #expect(bare.labelReach(at: alone).minX >= bounds.minX && model.labelReach(at: alone).minX < bounds.minX, "\(size)")
            // Drawn at the view: the over tier with the long label, against
            // it blank, differs at the keeper's label alone, on the screen.
            let with = try WallpaperTests.render(ConnectionLayer(model: model, camera: camera, viewport: size, tier: .over), size: size)
            let without = try WallpaperTests.render(ConnectionLayer(model: bare, camera: camera, viewport: size, tier: .over), size: size)
            let chip = Self.differing(with, without)
            #expect(!chip.isNull && Self.screen(size).insetBy(dx: 1, dy: 1).contains(chip), "\(size): the keeper's label at \(chip)")
            // Every label drawn at the view inside what it fits, as the
            // model places them, a point of room aside.
            let insets = model.hudInsets
            let fits = CGRect(
                x: insets.leading + CameraBounds.fitMargin, y: insets.top + CameraBounds.fitMargin,
                width: size.width - insets.leading - insets.trailing - 2 * CameraBounds.fitMargin,
                height: size.height - insets.top - insets.bottom - 2 * CameraBounds.fitMargin
            )
            let reach = camera.screen(model.labelReach(at: camera), in: size)
            #expect(fits.insetBy(dx: -1e-6, dy: -1e-6).contains(reach), "\(size): the labels reach \(reach), the view fits \(fits)")
            // How many rounds a fresh model takes: the first fit and each
            // refit work the reach out once, and so does the round that
            // finds the labels inside, so three or more is more than one
            // refit.
            let fresh = WorldModel(world: world)
            fresh.layoutChanged(compact: false)
            fresh.viewportChanged(to: size)
            if fresh.labelReaches >= 3 { refitted += 1 }
        }
        // The lines' labels are drawn at all three; at 1440 × 900 the
        // keeper's label, 80 characters, takes the world fitted again more
        // than once.
        #expect(labelled == 3 && refitted >= 1, "labelled at \(labelled) sizes, refitted more than once at \(refitted)")
    }

    /// The fixture with two more keepers' devices, each with a keeper line
    /// into borealis's DataSphere: with them in the column left of every
    /// wall, pixel-phone, borealis's own keeper, stands lowest of everything
    /// in the world, its card's foot the world's.
    static func lowKeeperWorld() throws -> World {
        var world = try Fixtures.world()
        for k in 0..<2 {
            world.devices.append(Device(id: "keeper-\(k)", name: "keeper-\(k)", role: .keeper, note: "keeper for borealis", health: .healthy))
            world.connections.append(Connection(
                id: "k\(k)", from: .device("keeper-\(k)"), to: .app("borealis/farcast-system/datasphere"), kind: .keeper,
                evidence: .observed, label: "keeper \(k)"
            ))
        }
        try world.validate()
        return world
    }

    @Test("at the world's view a device's line's label drawn under its card, where that device stands lowest in the world, so the label lies below the world's foot, is drawn wholly on the screen, inside what the view fits, the screen less the HUD's insets and the fit's margin, and inside the labels' reach the view made room for: pixel-phone's, under two more keepers' devices, in Mac windows 1440 × 900, 1920 × 1080 and 2560 × 1080")
    func worldViewHoldsALabelUnderACard() throws {
        let world = try Self.lowKeeperWorld()
        let line = try #require(world.connections.first { $0.id == "b5" })
        var blank = world
        if let index = blank.connections.firstIndex(where: { $0.id == line.id }) { blank.connections[index].label = "" }
        let label = ConnectionLayer.chipSize(Display.name(line.label))
        var labelled = 0
        // Windows where the label does not fit on its own line between the
        // card and the gate, so its rule puts it under the card.
        for size in [Menu.mac, CGSize(width: 1920, height: 1080), CGSize(width: 2560, height: 1080)] {
            let model = WorldModel(world: world), bare = WorldModel(world: blank)
            for m in [model, bare] {
                m.layoutChanged(compact: false)
                m.viewportChanged(to: size)
            }
            let camera = model.camera
            #expect(model.restingLevel() == .world, "\(size)")
            guard ConnectionLayer.drawsLabels(at: camera.scale, unit: model.metrics.unit) else { continue }
            labelled += 1
            let device = try #require(model.geometry.devices["pixel-phone"])
            try #require(abs(device.maxY - model.geometry.bounds.maxY) < 1e-9, "\(size): pixel-phone's foot \(device.maxY), the world's \(model.geometry.bounds.maxY)")
            // The box the label's rule puts under the card, 4 points below
            // it (`deviceLabelBox`, given nothing in its way), and drawn
            // there: the over tier with pixel-phone's line's label, against
            // it blank, differs at that label alone, each of its edges
            // within 2 points of the box's (the chip's outline reaches half
            // a point past its box, the pixels are half a point, and the
            // chip drawn is its text's measure, within a point of the
            // model's), so below the world's foot as drawn.
            let card = camera.screen(device, in: size)
            let plan = try #require(model.geometry.plans[line.id])
            let right = ConnectionLayer.labelLimit(wall: plan.crossing.x, camera: camera, viewport: size, unit: model.metrics.unit)
            let box = try #require(ConnectionLayer.deviceLabelBox(
                size: label, origin: .zero, right: right, ownLine: [], device: card, cards: [], names: [], placed: [], others: []
            ))
            let with = try WallpaperTests.render(ConnectionLayer(model: model, camera: camera, viewport: size, tier: .over), size: size)
            let without = try WallpaperTests.render(ConnectionLayer(model: bare, camera: camera, viewport: size, tier: .over), size: size)
            let chip = Self.differing(with, without)
            try #require(
                abs(box.minY - (card.maxY + 4)) < 1e-9 && !chip.isNull
                    && box.insetBy(dx: -2, dy: -2).contains(chip) && chip.insetBy(dx: -2, dy: -2).contains(box),
                "\(size): the label drawn at \(chip), its box \(box), the card \(card)"
            )
            // Drawn on the screen; and its box inside what the view fits,
            // clear of the HUD's insets and the fit's margin, and inside the
            // labels' reach the view made room for.
            let insets = model.hudInsets
            let fits = CGRect(
                x: insets.leading + CameraBounds.fitMargin, y: insets.top + CameraBounds.fitMargin,
                width: size.width - insets.leading - insets.trailing - 2 * CameraBounds.fitMargin,
                height: size.height - insets.top - insets.bottom - 2 * CameraBounds.fitMargin
            )
            let reach = camera.screen(model.labelReach(at: camera), in: size)
            #expect(Self.screen(size).insetBy(dx: 1, dy: 1).contains(chip), "\(size): the label drawn at \(chip)")
            #expect(fits.insetBy(dx: -1e-6, dy: -1e-6).contains(box), "\(size): the label's box \(box), the view fits \(fits)")
            #expect(reach.insetBy(dx: -1e-6, dy: -1e-6).contains(box), "\(size): the label's box \(box), the labels reach \(reach)")
        }
        // The lines' labels are drawn at all three.
        #expect(labelled == 3, "labelled at \(labelled) sizes")
    }

    /// The fixture with eight more keepers' devices, each with a keeper
    /// line into atlas's DataSphere: with them in the column left of every
    /// wall, keeper-0 stands highest of everything in the world, its card's
    /// top the world's, level with atlas's wall's, and keeper-1's card
    /// stands under it. keeper-0's line is labelled "keeper · leaf
    /// expired", wider than the room on its own line between its card and
    /// its gate in the windows `worldViewHoldsALabelOverACard` uses.
    static func highKeeperWorld() throws -> World {
        var world = try Fixtures.world()
        for k in 0..<8 {
            world.devices.append(Device(id: "keeper-\(k)", name: "keeper-\(k)", role: .keeper, note: "keeper for atlas", health: .healthy))
            world.connections.append(Connection(
                id: "k\(k)", from: .device("keeper-\(k)"), to: .app("atlas/farcast-system/datasphere"), kind: .keeper,
                evidence: .observed, label: k == 0 ? "keeper · leaf expired" : "keeper \(k)"
            ))
        }
        try world.validate()
        return world
    }

    @Test("at the world's view a device's line's label drawn over its card, where that device stands highest in the world and the space under its card is taken, so the label lies above the world's top, is drawn wholly on the screen, inside what the view fits, the screen less the HUD's insets and the fit's margin, and inside the labels' reach the view made room for: keeper-0's, over seven more keepers' devices, in Mac windows 1440 × 900, 1920 × 1080 and 2560 × 1080")
    func worldViewHoldsALabelOverACard() throws {
        let world = try Self.highKeeperWorld()
        let line = try #require(world.connections.first { $0.id == "k0" })
        var blank = world
        if let index = blank.connections.firstIndex(where: { $0.id == line.id }) { blank.connections[index].label = "" }
        let label = ConnectionLayer.chipSize(Display.name(line.label))
        var labelled = 0
        // Windows where the label does not fit on its own line between the
        // card and the gate, so its rule puts it off the line.
        for size in [Menu.mac, CGSize(width: 1920, height: 1080), CGSize(width: 2560, height: 1080)] {
            let model = WorldModel(world: world), bare = WorldModel(world: blank)
            for m in [model, bare] {
                m.layoutChanged(compact: false)
                m.viewportChanged(to: size)
            }
            let camera = model.camera
            #expect(model.restingLevel() == .world, "\(size)")
            guard ConnectionLayer.drawsLabels(at: camera.scale, unit: model.metrics.unit) else { continue }
            labelled += 1
            let device = try #require(model.geometry.devices["keeper-0"])
            try #require(abs(device.minY - model.geometry.bounds.minY) < 1e-9, "\(size): keeper-0's top \(device.minY), the world's \(model.geometry.bounds.minY)")
            // The box the label's rule puts over the card, 4 points above
            // it, since keeper-1's card takes the space under it
            // (`deviceLabelBox`, given that card alone in its way), and
            // drawn there: the over tier with keeper-0's line's label,
            // against it blank, differs at that label alone, each of its
            // edges within 2 points of the box's, as under a card, so above
            // the world's top as drawn.
            let card = camera.screen(device, in: size)
            let next = camera.screen(try #require(model.geometry.devices["keeper-1"]), in: size)
            let plan = try #require(model.geometry.plans[line.id])
            let right = ConnectionLayer.labelLimit(wall: plan.crossing.x, camera: camera, viewport: size, unit: model.metrics.unit)
            let box = try #require(ConnectionLayer.deviceLabelBox(
                size: label, origin: .zero, right: right, ownLine: [], device: card, cards: [next], names: [], placed: [], others: []
            ))
            let with = try WallpaperTests.render(ConnectionLayer(model: model, camera: camera, viewport: size, tier: .over), size: size)
            let without = try WallpaperTests.render(ConnectionLayer(model: bare, camera: camera, viewport: size, tier: .over), size: size)
            let chip = Self.differing(with, without)
            try #require(
                abs(box.maxY - (card.minY - 4)) < 1e-9 && !chip.isNull
                    && box.insetBy(dx: -2, dy: -2).contains(chip) && chip.insetBy(dx: -2, dy: -2).contains(box),
                "\(size): the label drawn at \(chip), its box \(box), the card \(card), keeper-1's \(next)"
            )
            // Drawn on the screen; and its box inside what the view fits,
            // clear of the HUD's insets and the fit's margin, and inside the
            // labels' reach the view made room for.
            let insets = model.hudInsets
            let fits = CGRect(
                x: insets.leading + CameraBounds.fitMargin, y: insets.top + CameraBounds.fitMargin,
                width: size.width - insets.leading - insets.trailing - 2 * CameraBounds.fitMargin,
                height: size.height - insets.top - insets.bottom - 2 * CameraBounds.fitMargin
            )
            let reach = camera.screen(model.labelReach(at: camera), in: size)
            #expect(Self.screen(size).insetBy(dx: 1, dy: 1).contains(chip), "\(size): the label drawn at \(chip)")
            #expect(fits.insetBy(dx: -1e-6, dy: -1e-6).contains(box), "\(size): the label's box \(box), the view fits \(fits)")
            #expect(reach.insetBy(dx: -1e-6, dy: -1e-6).contains(box), "\(size): the label's box \(box), the labels reach \(reach)")
        }
        // The lines' labels are drawn at all three.
        #expect(labelled == 3, "labelled at \(labelled) sizes")
    }

    /// The fixture with ubuntu-vm's keeper line labelled twice
    /// `longKeeperWorld`'s label, 161 characters.
    static func longerKeeperWorld() throws -> World {
        var world = try longKeeperWorld()
        let line = try #require(world.connections.firstIndex { $0.id == "e11" })
        world.connections[line].label = world.connections[line].label + " " + world.connections[line].label
        try world.validate()
        return world
    }

    @Test("at the world's view in a large Mac window, where the world fitted alone is drawn at more than twice the scale the lines' labels need, so they are drawn at its zoom-out limit too, one line's label so long that room for it there would have the world drawn smaller still leaves the view no farther out than that limit, where the camera rests, the view and the camera one: 1520 × 1400 and 1700 × 1400")
    func worldViewAtTheZoomOutLimit() throws {
        let world = try Self.longerKeeperWorld()
        for size in [CGSize(width: 1520, height: 1400), CGSize(width: 1700, height: 1400)] {
            let model = WorldModel(world: world)
            model.layoutChanged(compact: false)
            model.viewportChanged(to: size)
            let unit = model.metrics.unit
            let limit = model.bounds.minScale
            // At the zoom-out limit, half the scale the world is fitted at
            // alone, the lines' labels are drawn, and the world fitted with
            // room for those drawn there would be drawn smaller than it.
            let bounds = model.geometry.bounds
            let alone = CameraBounds.fitting(bounds, in: size, insets: model.hudInsets)
            try #require(ConnectionLayer.drawsLabels(at: limit, unit: unit), "\(size): \(limit * unit)")
            let reach = model.labelReach(at: Camera(center: alone.center, scale: limit))
            let roomy = CameraBounds.fitting(bounds.union(reach), in: size, insets: model.hudInsets)
            try #require(roomy.scale < limit, "\(size): \(roomy.scale), the limit \(limit)")
            // The view, where the camera rests.
            let view = try #require(model.fitted(.world))
            #expect(view.scale >= limit * (1 - 1e-12), "\(size): \(view.scale), the limit \(limit)")
            #expect(model.restingLevel() == .world && model.camera == view, "\(size): \(model.camera), the view \(view)")
        }
    }

    /// The fixture with a second line to sync, photos's, declared and
    /// unused, with a label longer than notes's: sync then has a stack of
    /// two lines' labels, which its host's rows, 220 units tall, hold as two
    /// labels 23 points apart only where the map is drawn at more than
    /// 46 / 220 = 0.209 times its unit, and turn into one chip saying how
    /// many lines there are farther out (`ConnectionLayer.placeLabels`).
    static func stackWorld() throws -> World {
        var world = try Fixtures.world()
        world.connections.append(Connection(
            id: "x1", from: .app("atlas/home/photos"), to: .host("sync"), kind: .egress, evidence: .declared,
            label: "declared · unused for a long while now"
        ))
        try world.validate()
        return world
    }

    @Test("at the world's view a host's stack of two lines' labels lies wholly on the screen in Mac windows where the world is fitted about the scale its host's rows stop holding the two labels, and they turn into one chip: drawn in a window of 1520 × 1400, and as the model places the labels at every size from 1472 to 1768 points wide and 1200 to 1400 tall, the view the same when asked again")
    func worldViewHoldsAHostsStack() throws {
        let world = try Self.stackWorld()
        // Drawn: the over tier with the labels, against it with none and
        // without photos's line to sync, so the stack's chip or labels are
        // among the pixels where the two differ, with that line.
        var bare = world
        bare.connections.removeAll { $0.id == "x1" }
        for i in bare.connections.indices { bare.connections[i].label = "" }
        let size = CGSize(width: 1520, height: 1400)
        let model = WorldModel(world: world), plain = WorldModel(world: bare)
        for m in [model, plain] {
            m.layoutChanged(compact: false)
            m.viewportChanged(to: size)
        }
        let camera = model.camera
        let unit = model.metrics.unit
        #expect(model.restingLevel() == .world)
        // The world fitted alone is drawn where the host's rows hold the
        // two labels; the view, with room for the labels, farther out,
        // where they are one chip, and where the labels are drawn.
        let alone = CameraBounds.fitting(model.geometry.bounds, in: size, insets: WorldModel.regularInsets)
        #expect(alone.scale * unit > 46 / 220 && camera.scale * unit < 46 / 220, "\(alone.scale * unit), \(camera.scale * unit)")
        #expect(ConnectionLayer.drawsLabels(at: camera.scale, unit: unit))
        let with = try WallpaperTests.render(ConnectionLayer(model: model, camera: camera, viewport: size, tier: .over), size: size)
        let without = try WallpaperTests.render(ConnectionLayer(model: plain, camera: camera, viewport: size, tier: .over), size: size)
        var chips = CGRect.null
        for y in 0..<with.height {
            for x in 0..<with.width where NameKnockoutTests.differs(with.pixels.rgb(x, y), without.pixels.rgb(x, y)) {
                chips = chips.union(CGRect(x: CGFloat(x) / 2, y: CGFloat(y) / 2, width: 0.5, height: 0.5))
            }
        }
        #expect(!chips.isNull && Self.screen(size).insetBy(dx: 1, dy: 1).contains(chips), "the labels reach \(chips)")

        // As the model places them (`WorldModel.labelReach`), across the
        // band of windows where the world is fitted about that scale, and
        // the labels are drawn: it lies at about 0.2 times the unit, twice
        // the scale the labels need (`ConnectionLayer.drawsLabels`).
        var sizes = 0, labelled = 0
        for width in stride(from: 1472, through: 1768, by: 8) {
            for height in stride(from: 1200, through: 1400, by: 40) {
                let size = CGSize(width: width, height: height)
                let model = WorldModel(world: world)
                model.layoutChanged(compact: false)
                model.viewportChanged(to: size)
                let camera = model.camera
                sizes += 1
                #expect(model.restingLevel() == .world && model.fitted(.world) == camera, "\(size)")
                guard ConnectionLayer.drawsLabels(at: camera.scale, unit: model.metrics.unit) else { continue }
                labelled += 1
                let reach = camera.screen(model.labelReach(at: camera), in: size)
                #expect(Self.screen(size).contains(reach), "\(size): the labels reach \(reach)")
            }
        }
        #expect(sizes == 38 * 6 && labelled == sizes)
    }

    @Test("the world's view is worked out once for a size and the HUD's insets, in a few rounds: in a live resize of a Mac window at the world's view, with the HUD's pieces reporting in the settle window, each step works out the lines' labels' reach as often as working the view out once at the step's size does, eight times at most, and asking for the view again works out nothing more", arguments: [false, true])
    func worldViewWorkedOutOnce(_ stack: Bool) throws {
        let world = stack ? try Self.stackWorld() : try Fixtures.world()
        let start = stack ? CGSize(width: 1560, height: 1400) : CGSize(width: 1000, height: 1200)
        // The Mac's HUD's pieces, those on the window's right kept at its
        // right edge.
        let regions = { (size: CGSize) -> [(String, CGRect)] in
            Self.macRegions.sorted { $0.key < $1.key }.map { name, frame in
                (name, frame.minX > 720 ? frame.offsetBy(dx: size.width - 1440, dy: 0) : frame)
            }
        }
        let model = WorldModel(world: world)
        model.layoutChanged(compact: false)
        model.viewportChanged(to: start)
        var tokens: [String: UUID] = [:]
        for (name, frame) in regions(start) {
            let token = UUID()
            tokens[name] = token
            model.report(name, token: token, frame: frame)
        }
        for step in 1...20 {
            let size = CGSize(width: start.width - CGFloat(2 * step), height: start.height)
            let before = model.labelReaches
            model.viewportChanged(to: size)
            for (name, frame) in regions(size) {
                model.report(name, token: try #require(tokens[name]), frame: frame)
            }
            #expect(model.restingLevel() == .world, "\(size)")
            let reaches = model.labelReaches - before
            let once = WorldModel(world: world)
            once.layoutChanged(compact: false)
            once.viewportChanged(to: size)
            // Each round works the reach out once: the first fit, each
            // refit, and the one that finds the labels inside what was
            // fitted. Each refit grows the chips by less than the one
            // before, so a point of room ends the refits within a few;
            // eight rounds fail a refit to a part in a trillion, which
            // takes 10 to 16 in these windows, and a stack that never
            // settles, which takes 32.
            #expect(reaches == once.labelReaches && reaches >= 1 && reaches <= 8, "\(size): \(reaches), once \(once.labelReaches)")
            let asked = model.labelReaches
            #expect(model.fitted(.world) == model.camera && model.labelReaches == asked, "\(size)")
        }
    }
}
