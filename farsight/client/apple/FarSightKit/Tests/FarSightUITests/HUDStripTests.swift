import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures
#if os(macOS)
import AppKit
#endif

/// The HUD where a phone has no room for the app strip: the strip drawn only
/// where the regular layout leaves it room between the Connections legend and
/// the minimap (`WorldModel.stripShown`, `HUD.stripShown`), the camera's and
/// the pages' insets without it, the alerts folded into a pill in the compact
/// and short layouts (`AlertsPill`), Jump listing the instance in view first
/// and, from the pill, the alerts (`WorldModel.search`), and the minimap's
/// marks never under 3 × 3 points (`MinimapFit.mark`).
///
/// The HUD is laid out as `HUDClearanceTests` lays it out: on the Mac in a
/// window, which has only the regular layout; on iOS offscreen, at the size
/// classes and safe area given. Where a phone's HUD is checked on the Mac it
/// takes the regions the iPhone 17 Pro simulator laid out.
@Suite("The HUD: the strip by room, the insets without it, the alerts' pill, Jump and the minimap's marks")
struct HUDStripTests {
    typealias Menu = FarCastMenuTests
    typealias Clearance = HUDClearanceTests

    /// The Mac's legend and minimap in a 1440 × 900 window, as its window
    /// lays them out: the room between them, less 16 a side, is 768.
    static let macLegend = CGRect(x: 16, y: 683, width: 358, height: 201)
    static let macMinimap = CGRect(x: 1174, y: 704, width: 250, height: 180)

    @Test("the strip is drawn in 120 points of room or more, and one drawn is kept down to 112: 120 shows it, 119.9 does not; drawn, 113 keeps it, 111.9 does not")
    func stripRule() {
        #expect(HUD.stripLeastRoom == 120 && HUD.stripHysteresis == 8 && HUD.rowSpacing == 16)
        #expect(HUD.stripShown(room: 120, wasShown: false))
        #expect(!HUD.stripShown(room: 119.9, wasShown: false))
        #expect(HUD.stripShown(room: 113, wasShown: true))
        #expect(HUD.stripShown(room: 112, wasShown: true))
        #expect(!HUD.stripShown(room: 111.9, wasShown: true))
    }

    @Test("the model decides the strip from the legend's and the minimap's regions: never in the compact layout, on the iPhone 17 Pro's regions; in the regular one on the Mac's 1440 × 900 regions, 768 points apart less the row's spacing; not with the legend and the minimap 64 points apart; kept from 120 down to 112 as they close in, and back only at 120")
    func decision() throws {
        let phone = try Menu.model(Clearance.iPhone17Pro, compact: true)
        phone.hudRegions = Clearance.iPhone17ProRegions
        #expect(!phone.stripShown)
        // Even with the Mac's room, the compact layout draws none.
        phone.hudRegions["legend"] = Self.macLegend
        phone.hudRegions["minimap"] = Self.macMinimap
        #expect(!phone.stripShown)

        let mac = try Menu.model(Menu.mac)
        // Nothing reported yet: no strip.
        #expect(!mac.stripShown)
        mac.hudRegions["legend"] = Self.macLegend
        mac.hudRegions["minimap"] = Self.macMinimap
        #expect(Self.macMinimap.minX - Self.macLegend.maxX - 2 * HUD.rowSpacing == 768)
        #expect(mac.stripShown)
        // 64 points apart: 32 of room.
        mac.hudRegions["minimap"] = Self.macMinimap.offsetBy(dx: Self.macLegend.maxX + 64 - Self.macMinimap.minX, dy: 0)
        #expect(!mac.stripShown)
        // The room as the window narrows, then widens: the minimap's left
        // edge `room` + 32 right of the legend's.
        for (room, shown) in [(120, true), (113, true), (112, true), (111.9, false), (119.9, false), (120, true)] as [(CGFloat, Bool)] {
            mac.hudRegions["minimap"] = Self.macMinimap.offsetBy(dx: Self.macLegend.maxX + 2 * HUD.rowSpacing + room - Self.macMinimap.minX, dy: 0)
            #expect(mac.stripShown == shown, "room \(room)")
        }
        // A layout with no strip takes it away, and the regular one gives
        // it back from the regions recorded.
        mac.layoutChanged(compact: true)
        #expect(!mac.stripShown)
        mac.layoutChanged(compact: false)
        #expect(mac.stripShown)
    }

    @Test("laid out: no app strip in the compact layout, an iPhone 17 Pro upright, nor in the short one, on its side, which has nothing at its foot; in the regular one the legend keeps its own width whether the strip is drawn or not: on an iPad upright and an iPad mini, 290, the strip drawn; on the Mac the legend's Boundary form, 358, the strip drawn at 1440 × 900, 1000 × 700 and 800 × 600, not at 667 × 460, and kept as a window narrows from 120 points of room to 112")
    func laidOut() throws {
        #if os(iOS)
        let phone = try Menu.model(Clearance.iPhone17Pro, compact: true)
        let upright = try Clearance.Laid(phone, compact: true, safeArea: Clearance.iPhone17ProSafeArea)
        try #require(phone.hudRegions["legend"] != nil && phone.hudRegions["minimap"] != nil)
        #expect(phone.hudRegions["app strip"] == nil && !phone.stripShown)
        let side = try Menu.model(Clearance.iPhone17ProSide, compact: true)
        side.layoutChanged(compact: true, short: true)
        let turned = try Clearance.Laid(side, compact: true, short: true, safeArea: Clearance.iPhone17ProSideSafeArea)
        try #require(side.hudRegions["instances"] != nil)
        #expect(side.hudRegions["app strip"] == nil && side.hudRegions["legend"] == nil && side.hudRegions["minimap"] == nil && !side.stripShown)
        // Regular: the room, the minimap's left edge less the legend's right
        // edge less 16 a side, is 230 on an 11-inch iPad upright and 140 on
        // an iPad mini; on a regular screen 700 wide, 96, under 120.
        let pads: [(CGSize, CGFloat, Bool)] = [
            (CGSize(width: 834, height: 1210), 230, true), (CGSize(width: 744, height: 1133), 140, true), (CGSize(width: 700, height: 1133), 96, false),
        ]
        var laid: [Clearance.Laid] = []
        for (size, room, shown) in pads {
            let pad = try Menu.model(size)
            laid.append(try Clearance.Laid(pad, safeArea: EdgeInsets(top: 24, leading: 0, bottom: 20, trailing: 0)))
            let legend = try #require(pad.hudRegions["legend"]), minimap = try #require(pad.hudRegions["minimap"])
            #expect(abs(legend.width - 290) < 0.01, "\(size): \(legend)")
            #expect(abs(minimap.minX - legend.maxX - 2 * HUD.rowSpacing - room) < 0.01, "\(size): \(legend), \(minimap)")
            #expect(pad.stripShown == shown && (pad.hudRegions["app strip"] != nil) == shown, "\(size)")
        }
        _ = (upright, turned, laid)
        #else
        // The Mac's windows: the room is the window's width less the HUD's
        // 16 a side, the legend, the minimap's 250 and the row's 16 twice.
        let windows: [(CGSize, CGFloat?, Bool)] = [
            (CGSize(width: 1440, height: 900), 358, true), (CGSize(width: 1000, height: 700), 358, true),
            (CGSize(width: 800, height: 600), 358, true), (WorldScreen.minimumWindow, nil, false),
            // The regular HUD at an iPhone's size on its side, as the Mac
            // lays it out: room enough.
            (Clearance.iPhone17ProSide, 358, true),
        ]
        for (size, boundary, shown) in windows {
            let model = try Menu.model(size)
            let laid = try Clearance.Laid(model)
            let legend = try #require(model.hudRegions["legend"]), minimap = try #require(model.hudRegions["minimap"])
            let room = minimap.minX - legend.maxX - 2 * HUD.rowSpacing
            #expect(abs(room - (size.width - 32 - legend.width - 250 - 32)) < 0.01, "\(size): \(legend), \(minimap)")
            if let boundary {
                #expect(abs(legend.width - boundary) < 0.01, "\(size): \(legend)")
            } else {
                // The smallest window has no room for the Boundary form,
                // and the legend takes its narrower Wall form.
                #expect(legend.width < 358, "\(size): \(legend)")
            }
            #expect(model.stripShown == shown && (model.hudRegions["app strip"] != nil) == shown, "\(size): room \(room)")
            if let strip = model.hudRegions["app strip"] {
                #expect(strip.minX >= legend.maxX + HUD.rowSpacing - 0.5 && strip.maxX <= minimap.minX - HUD.rowSpacing + 0.5, "\(size): \(strip)")
            }
            _ = laid
        }
        // A window narrowed about the least room: from 800 wide (128) to
        // 784 (112) the strip is kept; at 783 (111) it goes; it comes back
        // at 792 (120), not at 791 (119).
        let model = try Menu.model(CGSize(width: 800, height: 600))
        let laid = try Clearance.Laid(model)
        func resize(_ width: CGFloat) {
            laid.window.setContentSize(NSSize(width: width, height: 600))
            let until = Date().addingTimeInterval(0.3)
            repeat {
                RunLoop.main.run(until: Date().addingTimeInterval(0.02))
                laid.window.contentView?.layoutSubtreeIfNeeded()
            } while Date() < until
        }
        for (width, shown) in [(800, true), (786, true), (784, true), (783, false), (791, false), (792, true)] as [(CGFloat, Bool)] {
            resize(width)
            #expect(model.stripShown == shown && (model.hudRegions["app strip"] != nil) == shown, "at \(width)")
        }
        #endif
    }

    @Test("the camera's insets without the strip: in the compact layout the minimap's top is 730 on an iPhone 17 Pro upright, and the compact insets' foot, 144, is the screen's foot less it; the short layout has nothing at its foot, and its insets' foot, 24, covers the home indicator's 21")
    func insetsMeasured() throws {
        #if os(iOS)
        let phone = try Menu.model(Clearance.iPhone17Pro, compact: true)
        let upright = try Clearance.Laid(phone, compact: true, safeArea: Clearance.iPhone17ProSafeArea)
        let minimap = try #require(phone.hudRegions["minimap"])
        let side = try Menu.model(Clearance.iPhone17ProSide, compact: true)
        side.layoutChanged(compact: true, short: true)
        let turned = try Clearance.Laid(side, compact: true, short: true, safeArea: Clearance.iPhone17ProSideSafeArea)
        let foot = WorldModel.bottomRegions.compactMap { side.hudRegions[$0] }
        _ = (upright, turned)
        #else
        let minimap = try #require(Clearance.iPhone17ProRegions["minimap"])
        let foot = WorldModel.bottomRegions.compactMap { Clearance.iPhone17ProSideRegions[$0] }
        #endif
        #expect(abs(minimap.minY - 730) < 0.01, "\(minimap)")
        #expect(WorldModel.compactInsets.bottom == 144)
        #expect(abs(WorldModel.compactInsets.bottom - (Clearance.iPhone17Pro.height - minimap.minY)) <= 1)
        #expect(foot.isEmpty, "\(foot)")
        #expect(WorldModel.shortInsets.bottom == 24 && WorldModel.shortInsets.bottom >= Clearance.iPhone17ProSideSafeArea.bottom)
    }

    @Test("on the iPhone 17 Pro on its side every page is told (53, 62, 29, 62), with the alerts and without them: the top bar's foot, 44⅓, and 8, rounded up; the home indicator's 21 and 8; the Dynamic Island's 62 at the sides")
    func pageInsetsOnItsSide() throws {
        var told: [EdgeInsets] = []
        for world in [try Fixtures.world(), try Clearance.withoutAlerts()] {
            let alerts = !world.alerts.isEmpty
            let model = try Menu.model(Clearance.iPhone17ProSide, compact: true, world: world)
            model.layoutChanged(compact: true, short: true)
            #if os(iOS)
            let laid = try Clearance.Laid(model, compact: true, short: true, safeArea: Clearance.iPhone17ProSideSafeArea)
            #expect(model.safeArea == Clearance.iPhone17ProSideSafeArea, "\(model.safeArea)")
            #else
            model.safeArea = Clearance.iPhone17ProSideSafeArea
            model.hudRegions = alerts ? Clearance.iPhone17ProSideRegions : Clearance.iPhone17ProSideRegions.filter { $0.key != "alerts" }
            let laid: Clearance.Laid? = nil
            #endif
            try #require((model.hudRegions["alerts"] != nil) == alerts, "alerts \(alerts)")
            if let pill = model.hudRegions["alerts"], let instances = model.hudRegions["instances"] {
                // The pill is in the top bar, its icons alone, 33 tall,
                // within the bar's 34⅓.
                #expect(abs(pill.height - WorldModel.alertsRowHeight(.short)) < 0.01 && pill.minY >= instances.minY && pill.maxY <= instances.maxY, "\(pill), \(instances)")
            }
            #expect(model.pageInsets == EdgeInsets(top: 53, leading: 62, bottom: 29, trailing: 62), "alerts \(alerts): \(model.pageInsets)")
            told.append(model.pageInsets)
            _ = laid
        }
        #expect(told[0] == told[1])
    }

    @Test("Jump from the alerts' pill lists the alerts first, most urgent first, each with its symbol and severity, outside the eight, and each opens its alert; from the search button its first row is the FarCast row of the instance in view; with FarCast's menu open its four cards come first, outside the eight; closing the palette forgets the pill; the sections' heads are no rows")
    func jump() throws {
        let fresh = { () throws -> WorldModel in
            let model = try Menu.model(Menu.mac)
            model.show(.instance("atlas"))
            return model
        }
        let model = try fresh()
        model.openJump(alerts: true)
        #expect(model.isPalettePresented && model.paletteShowsAlerts)
        let rows = model.search("")
        let alerts = Array(rows.prefix { $0.section == "Alerts" })
        #expect(alerts.map(\.alertID) == ["sealed-borealis", "cost-borealis", "denied-forge"])
        #expect(alerts.map(\.alertID) == model.alerts.map(\.id))
        #expect(alerts.map(\.title) == model.alerts.map { Display.message($0.title) })
        #expect(alerts.map(\.symbol) == model.alerts.map { AlertBar.symbol($0.kind) })
        #expect(alerts.map(\.detail) == ["critical", "warning", "warning"])
        // Then the eight, the instance in view first.
        let eight = Array(rows.dropFirst(alerts.count))
        #expect(eight.count == WorldModel.paletteRows)
        #expect(eight.first?.target == .farcast("atlas") && eight.first?.section == "In view: atlas")
        #expect(eight.allSatisfy { $0.alertID == nil && !$0.section.isEmpty })
        // Each opens its alert, as the alert itself does (`open(_:)`), and
        // closes the palette.
        for row in alerts {
            let opened = try fresh()
            opened.open(try #require(opened.alerts.first { $0.id == row.alertID }))
            let jumped = try fresh()
            jumped.openJump(alerts: true)
            jumped.go(to: row)
            #expect(!jumped.isPalettePresented && !jumped.paletteShowsAlerts, "\(row.id)")
            #expect(jumped.focus == opened.focus && jumped.farcastSurface == opened.farcastSurface && jumped.camera == opened.camera, "\(row.id)")
        }
        // Closed, the palette forgets the pill.
        model.isPalettePresented = false
        #expect(!model.paletteShowsAlerts && !model.search("").contains { $0.section == "Alerts" })
        // From the search button: the instance in view first.
        model.openJump(alerts: false)
        #expect(model.isPalettePresented && !model.paletteShowsAlerts)
        #expect(model.search("").first?.target == .farcast("atlas"))
        model.isPalettePresented = false
        // With atlas's sheet open: its four cards, in the sheet's order,
        // then the eight; from the pill, the alerts before them.
        model.toggleFarCast("atlas")
        let glance = try #require(model.glances["atlas"])
        let cards = try FarCastSheet.order.map { role in try #require(glance.components.first { $0.role == role }?.appID) }
        model.openJump(alerts: false)
        let withSheet = model.search("")
        #expect(withSheet.prefix(4).map(\.target) == cards.map(WorldModel.Target.card))
        #expect(withSheet.prefix(4).map(\.title) == FarCastSheet.order.map(SystemGlance.name))
        #expect(withSheet.prefix(4).allSatisfy { $0.section == "Cards in FarCast, atlas" })
        #expect(withSheet.count == 4 + WorldModel.paletteRows)
        model.isPalettePresented = false
        model.openJump(alerts: true)
        let both = model.search("")
        #expect(Array(both.map(\.section).prefix(7)) == ["Alerts", "Alerts", "Alerts"] + Array(repeating: "Cards in FarCast, atlas", count: 4))
        #expect(both.count == 3 + 4 + WorldModel.paletteRows)
        // With a query, as before: no sections, no alerts.
        #expect(model.search("photos").allSatisfy { $0.section.isEmpty && $0.alertID == nil })
    }

    @Test("the alerts' pill says how many alerts there are, '3 alerts', '1 alert', and draws at most three icons; on the Mac it is one element, '3 alerts', a button, with an action for each alert, by its title, which opens it; pressed, it opens Jump with the alerts first")
    func pill() throws {
        #expect(AlertsPill.spoken(3) == "3 alerts" && AlertsPill.spoken(1) == "1 alert" && AlertsPill.shownIcons == 3)
        #if os(macOS)
        try HitTestTests.asAssistiveClient {
            let model = try Menu.model(Menu.mac)
            let size = CGSize(width: 400, height: 120)
            let tree = HitTestTests.Tree(
                AlertsPill(model: model, showsCount: true, layout: .compact).frame(width: size.width, height: size.height),
                size: size
            )
            let found = tree.elements.filter { HitTestTests.Tree.label($0) == "3 alerts" }
            try #require(found.count == 1, "\(tree.elements.map { HitTestTests.Tree.describe($0) })")
            let pill = found[0]
            #expect(HitTestTests.Tree.role(pill) == NSAccessibility.Role.button.rawValue)
            #expect(HitTestTests.Tree.children(pill).isEmpty, "one element")
            // One action for each alert, by its title. The Mac's tree lists
            // them last declared first.
            let actions = (pill.value(forKey: "accessibilityCustomActions") as? [NSAccessibilityCustomAction]) ?? []
            #expect(actions.map(\.name).sorted() == model.alerts.map { Display.message($0.title) }.sorted(), "\(actions.map(\.name))")
            for alert in model.alerts {
                let action = try #require(actions.first { $0.name == Display.message(alert.title) }, "\(alert.id)")
                // Opened by hand on a model given the same pieces of the
                // HUD, the pill's among them: a card is framed under the top
                // HUD's foot (`WorldModel.cardView`).
                let opened = try Menu.model(Menu.mac)
                opened.hudRegions = model.hudRegions
                opened.open(try #require(opened.alerts.first { $0.id == alert.id }))
                model.tapGround()
                model.show(.world)
                #expect(action.handler?() ?? false, "\(alert.id)")
                #expect(model.focus == opened.focus && model.farcastSurface == opened.farcastSurface && model.camera == opened.camera, "\(alert.id)")
            }
            model.tapGround()
            #expect((pill as AnyObject).accessibilityPerformPress?() == true)
            #expect(model.isPalettePresented && model.paletteShowsAlerts)
            tree.host.window.orderOut(nil)
        }
        #endif
    }

    @Test("in a world of ten instances, in the compact minimap, 110 × 80 points, an app's panel mapped is under 3 points, and every app's mark the minimap draws is at least 3 × 3, centred on its panel's mapped centre; the marks are drawn in the world's order, apps, then hosts, then devices")
    func minimapMarks() throws {
        let model = WorldModel(world: try Self.tenfold())
        let viewport = Clearance.iPhone17ProSide
        model.viewportChanged(to: viewport)
        let fit = MinimapFit(bounds: model.geometry.bounds, size: CGSize(width: 110, height: 80), unit: model.geometry.metrics.unit)
        var smallest = CGFloat.infinity
        var marked = 0
        for app in model.appOrder {
            // FarCast's own components have no panel and no mark.
            guard let rect = model.geometry.apps[app.id] else { continue }
            marked += 1
            smallest = min(smallest, rect.width * fit.scale, rect.height * fit.scale)
            let mark = fit.mark(rect)
            #expect(mark.width >= MinimapFit.leastMark && mark.height >= MinimapFit.leastMark, "\(app.id): \(mark)")
            let centre = CGPoint(x: (rect.midX - fit.origin.x) * fit.scale + fit.offset.x, y: (rect.midY - fit.origin.y) * fit.scale + fit.offset.y)
            #expect(abs(mark.midX - centre.x) < 1e-9 && abs(mark.midY - centre.y) < 1e-9, "\(app.id)")
        }
        #expect(MinimapFit.leastMark == 3)
        // Eight applications, and six in each of ten copies of atlas.
        #expect(marked == 8 + 10 * 6, "\(marked) marks")
        #expect(smallest < 3, "the smallest panel mapped is \(smallest) points")
        // What the minimap draws: those marks, in the world's order, then
        // the hosts' and the devices', in the world's lists.
        let marks = Minimap.marks(model, fit: fit)
        #expect(marks.apps.map(\.app.id) == model.appOrder.map(\.id).filter { model.geometry.apps[$0] != nil })
        #expect(marks.apps.allSatisfy { $0.rect == fit.mark(model.geometry.apps[$0.app.id] ?? .null) })
        #expect(marks.hosts == model.world.hosts.compactMap { model.geometry.hosts[$0.id].map(fit.map) })
        #expect(marks.devices == model.world.devices.compactMap { model.geometry.devices[$0.id].map(fit.map) })
        #expect(!marks.hosts.isEmpty && !marks.devices.isEmpty)
    }

    /// The fixture with atlas copied ten times, each copy under its own name.
    static func tenfold() throws -> World {
        var world = try Fixtures.world()
        let atlas = try #require(world.instances.first { $0.id == "atlas" })
        let connections = world.connections.filter { connection in
            [connection.from, connection.to].contains { end in end.appID?.hasPrefix("atlas/") ?? false }
        }
        for k in 1...10 {
            var copy = atlas
            copy.id = "atlas\(k)"
            for g in copy.groups.indices {
                copy.groups[g].id = copy.groups[g].id.replacingOccurrences(of: "atlas/", with: "atlas\(k)/")
                for a in copy.groups[g].apps.indices {
                    copy.groups[g].apps[a].id = copy.groups[g].apps[a].id.replacingOccurrences(of: "atlas/", with: "atlas\(k)/")
                }
            }
            world.instances.append(copy)
            for connection in connections {
                var c = connection
                c.id = "\(connection.id)-\(k)"
                c.from = Self.renamed(connection.from, k)
                c.to = Self.renamed(connection.to, k)
                world.connections.append(c)
            }
        }
        return world
    }

    static func renamed(_ end: Endpoint, _ k: Int) -> Endpoint {
        guard case .app(let id) = end, id.hasPrefix("atlas/") else { return end }
        return .app(id.replacingOccurrences(of: "atlas/", with: "atlas\(k)/"))
    }
}
