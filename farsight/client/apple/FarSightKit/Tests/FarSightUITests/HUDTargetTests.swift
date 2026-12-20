import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures
#if os(macOS)
import AppKit
#endif

/// The HUD's plain buttons drawn on a glass capsule, the alerts' and the app
/// strip's (`hudGlassTarget`): a click anywhere on the capsule, on its
/// padding as on its icon or its words, does what the button does, and one
/// in the gap between two alerts is the map's.
///
/// On the Mac, in a test host: a click is a left mouse down and up sent to a
/// window ordered in far off every screen (`Clicks`). A window never ordered
/// in, as the other window tests host theirs, takes no click at all. Without
/// `hudGlassTarget` a click on the padding did nothing here, and on an
/// alert's did not reach the map either (the focus stayed), while one on
/// the icon or the words did what the button does.
/// What brought it was seen on an iPhone simulator (iOS 26.0): a tap on the
/// sealed-storage alert's lock, at the icon itself, reached the map. That is
/// not reproduced here, and nothing here is checked on iOS or visionOS.
///
/// Where a capsule's edges are is read from the layout, never from the
/// button's accessibility frame, which is the button's content shape and so
/// shrinks to the icon and words without `hudGlassTarget`: the row's or the
/// strip's region (`hudRegion`) gives the outer edges and the band, and the
/// accessibility frame only the capsule's middle, which its even padding
/// keeps in place either way, to within a point.
///
/// The tests are the Mac's: an iOS test run has no window scene to host the
/// screen in. They are declared on every platform, and skipped, with that
/// reason, off the Mac, so every run counts them.
@Suite("The HUD's glass buttons take a click anywhere on their capsule")
struct HUDTargetTests {
    /// The alert row as a window draws it.
    nonisolated enum Row: CaseIterable, Sendable {
        /// Each alert's icon and title, in the window FarCast opens.
        case titles
        /// Icons alone, in `WorldScreen.minimumWindow`, too narrow for the
        /// titles: the row the bug was seen in.
        case icons
    }

    /// The app focused before each click on an alert, so a click the map
    /// takes shows: its tap clears the focus.
    static let focused = "atlas/home/notes"

    @Test(
        "on the Mac, a click on an alert's capsule, on its padding as on its icon or title, does what opening the alert does; one in the gap between the first two is the map's, and opens nothing",
        .enabled(if: LegendFilterTests.onTheMac, "a window ordered in takes the clicks; an iOS test run has no window scene"),
        arguments: Row.allCases
    )
    func alerts(row: Row) throws {
        #if os(macOS)
        try HitTestTests.asAssistiveClient {
            let size = row == .titles ? FarCastMenuTests.mac : WorldScreen.minimumWindow
            let model = try FarCastMenuTests.model(size)
            let clicks = Clicks(WorldScreen(model: model, library: WallpaperLibrary(seed: 1, builtIn: nil)), size: size)
            defer { clicks.close() }
            let alerts = model.alerts
            // The lock first, the alert the bug was seen on.
            try #require(alerts.map(\.id) == ["sealed-borealis", "cost-borealis", "denied-forge"], "\(alerts.map(\.id))")
            try #require(AlertBar.symbol(alerts[0].kind) == "lock.fill")
            Self.reset(model, focus: Self.focused)
            clicks.settle()
            let home = Seen(model)

            // The row, its capsules side by side: the first starts at its
            // leading edge, the last ends at its trailing edge, and each
            // spans its height. Each alert's button is found by its title,
            // in either row.
            let region = try #require(model.hudRegions["alerts"])
            let middles = try alerts.map { alert in
                let title = Display.message(alert.title)
                return try clicks.middle(in: region) { $0 == title }
            }
            // Which row it is: from the row's edge to the first middle, and
            // from each middle to the next, under 50 points with icons alone,
            // over 60 with titles.
            let steps = zip(middles, [region.minX] + middles.dropLast().map(\.x)).map { $0.x - $1 }
            switch row {
            case .titles: #expect(steps.allSatisfy { $0 > 60 }, "\(middles) in \(region)")
            case .icons: #expect(steps.allSatisfy { $0 > 0 && $0 < 50 }, "\(middles) in \(region)")
            }
            var targets: [Target] = []
            for (i, (alert, middle)) in zip(alerts, middles).enumerated() {
                targets.append(Target(
                    name: alert.id, middle: middle, band: region.minY...region.maxY,
                    leading: i == 0 ? region.minX : nil, trailing: i == alerts.count - 1 ? region.maxX : nil,
                    tap: { model.open(alert) }
                ))
            }

            // The gap between the lock's capsule and the next, 8 points
            // across: the lock's capsule is twice as wide as its middle is
            // from the row's edge.
            let gap = CGPoint(x: 2 * middles[0].x - region.minX + 4, y: region.midY)
            #expect(gap.x < middles[1].x - 4, "\(row): the gap at \(gap), the next middle \(middles[1])")
            try clicks.click(gap)
            clicks.wait { model.focus == nil }
            let beside = Seen(model)
            let mapTookIt = beside == Seen(menu: nil, focus: nil, camera: home.camera)
            #expect(mapTookIt, "\(row): a click in the gap at \(gap): \(beside)")

            try Self.check(targets, model: model, clicks: clicks, focus: Self.focused, home: home, at: "\(row)")
        }
        #endif
    }

    @Test(
        "on the Mac, a click on the app strip's FarCast chip or an app's chip, on its padding as on its words, does what the chip does",
        .enabled(if: LegendFilterTests.onTheMac, "a window ordered in takes the clicks; an iOS test run has no window scene")
    )
    func strip() throws {
        #if os(macOS)
        try HitTestTests.asAssistiveClient {
            // The window FarCast opens: in the smallest the strip shows only
            // part of its first chip.
            let size = FarCastMenuTests.mac
            let model = try FarCastMenuTests.model(size)
            let clicks = Clicks(WorldScreen(model: model, library: WallpaperLibrary(seed: 1, builtIn: nil)), size: size)
            defer { clicks.close() }
            Self.reset(model, focus: nil)
            clicks.settle()
            let home = Seen(model)

            // The strip's chips lie 6 points inside its scroll view, the
            // FarCast chip first, at the leading edge.
            let region = try #require(model.hudRegions["app strip"])
            let inner = region.insetBy(dx: 6, dy: 6)
            let instance = try #require(model.currentInstanceID)
            let glance = try #require(model.glances[instance])
            let app = try #require(AppStrip.groups(model).first?.apps.first)
            let name = Display.name(app.name)
            // The FarCast chip is labelled as the map's FarCast button is,
            // so each is looked for inside the strip.
            let targets = [
                Target(
                    name: "FarCast", middle: try clicks.middle(in: region) { $0 == glance.spoken }, band: inner.minY...inner.maxY,
                    leading: inner.minX, trailing: nil, tap: { AppStrip.toggleFarCast(model) }
                ),
                Target(
                    name: app.id, middle: try clicks.middle(in: region) { $0.hasPrefix("\(name), ") }, band: inner.minY...inner.maxY,
                    leading: nil, trailing: nil, tap: { model.focus(on: app.id) }
                ),
            ]
            try Self.check(targets, model: model, clicks: clicks, focus: nil, home: home, at: "the strip")
        }
        #endif
    }

    @Test(
        "on the Mac, a drag of a still frame's name tag by one pitch at 0.2 moves its app one cell, as a drag of a glance's name band does at 0.13",
        .enabled(if: LegendFilterTests.onTheMac, "a window ordered in takes the clicks; an iOS test run has no window scene")
    )
    func moveHandles() throws {
        #if os(macOS)
        // In a 1440 × 900 window, with 1120 × 740 panels: at 0.2 an app is
        // a still frame, drawn 224 × 148; at 0.13 a glance, drawn 145.6 ×
        // 96.2, from 84 / 740 = 0.1135 to 0.15 (`AppLevel`). borealis's
        // renderer has an empty cell on its right.
        let size = FarCastMenuTests.mac
        let id = "borealis/lab/renderer"
        for (scale, level) in [(0.2, AppLevel.still), (0.13, .glance)] as [(CGFloat, AppLevel)] {
            let model = try FarCastMenuTests.model(size)
            let clicks = Clicks(WorldScreen(model: model, library: WallpaperLibrary(seed: 1, builtIn: nil)), size: size)
            defer { clicks.close() }
            let before = try #require(model.geometry.apps[id])
            try RenderHarness.put(model, at: CGPoint(x: before.midX, y: before.midY), scale: scale)
            clicks.settle()
            let drawn = model.camera.screen(before, in: size)
            try #require(AppLevel(scale: model.camera.scale, drawn: drawn.size, screenWidth: size.width) == level, "at \(scale)")
            // The tag stands 6 points in from the frame's top left, 20 tall;
            // the glance's band 10 points in, 20 tall: each taken on its
            // name's dot.
            let grab = level == .still ? CGPoint(x: drawn.minX + 17, y: drawn.minY + 16) : CGPoint(x: drawn.minX + 14, y: drawn.minY + 20)
            let start = model.position(of: .app(id))
            let pitch = model.metrics.pitch.width * model.camera.scale
            try clicks.drag(from: grab, to: CGPoint(x: grab.x + pitch, y: grab.y))
            clicks.wait { model.position(of: .app(id)) != start }
            #expect(model.position(of: .app(id)) == start + Arrangement.Cell(col: 1, row: 0), "\(level) at \(scale)")
            let after = try #require(model.geometry.apps[id])
            #expect(abs(after.minX - (before.minX + model.metrics.pitch.width)) < 1e-6 && abs(after.minY - before.minY) < 1e-6, "\(level) at \(scale): \(after)")
        }
        #endif
    }
}

#if os(macOS)
extension HUDTargetTests {
    /// A glass button: its capsule's middle, its band from top to foot,
    /// those of its ends the layout gives, and what it does.
    struct Target {
        let name: String
        let middle: CGPoint
        let band: ClosedRange<CGFloat>
        let leading: CGFloat?
        let trailing: CGFloat?
        let tap: () -> Void

        /// Where a click lands: the middle, on the icon or the words; then
        /// padding, 2.5 points inside the top and the foot, at the middle
        /// across, and 4 points inside each end the layout gives, at
        /// mid-height.
        var spots: [(name: String, point: CGPoint)] {
            var spots = [
                ("middle", middle),
                ("top", CGPoint(x: middle.x, y: band.lowerBound + 2.5)),
                ("foot", CGPoint(x: middle.x, y: band.upperBound - 2.5)),
            ]
            if let leading { spots.append(("leading end", CGPoint(x: leading + 4, y: middle.y))) }
            if let trailing { spots.append(("trailing end", CGPoint(x: trailing - 4, y: middle.y))) }
            return spots
        }
    }

    /// What a click is checked by: FarCast's menu, the focus, and the camera
    /// where it rests or is flying to.
    struct Seen: Equatable, CustomStringConvertible {
        var menu: WorldModel.FarCastOpen?
        var focus: String?
        var camera: Camera

        init(menu: WorldModel.FarCastOpen?, focus: String?, camera: Camera) {
            self.menu = menu
            self.focus = focus
            self.camera = camera
        }

        init(_ model: WorldModel) {
            self.init(menu: model.farcastSurface, focus: model.focus, camera: model.camera)
        }

        var description: String {
            let menu = menu.map { "\($0.instance)'s at \($0.target.map { "\($0)" } ?? "no card")" } ?? "none"
            return "menu \(menu), focus \(focus ?? "none"), camera \(camera)"
        }
    }

    /// Where every click starts: nothing open, the whole world, and `focus`
    /// focused, set without a flight.
    static func reset(_ model: WorldModel, focus: String?) {
        model.isPalettePresented = false
        model.tapGround()
        model.show(.world)
        model.focus = focus
    }

    /// Each target's tap from where every click starts, then a click on each
    /// of its spots from there, which must do the same.
    static func check(_ targets: [Target], model: WorldModel, clicks: Clicks, focus: String?, home: Seen, at place: String) throws {
        for target in targets {
            reset(model, focus: focus)
            target.tap()
            let tapped = Seen(model)
            try #require(tapped != home, "\(place): \(target.name)'s tap changes nothing a click is checked by")
            for spot in target.spots {
                reset(model, focus: focus)
                clicks.settle()
                try #require(Seen(model) == home)
                try clicks.click(spot.point)
                clicks.wait { Seen(model) == tapped }
                let seen = Seen(model)
                #expect(seen == tapped, "\(place): a click on \(target.name)'s \(spot.name) at \(spot.point): \(seen), not \(tapped)")
            }
        }
    }

    /// A view hosted in a borderless window ordered in at (-6000, -6000), off
    /// every screen, so it takes clicks and is not seen. Borderless, so
    /// AppKit leaves it there: a titled window is moved onto a screen.
    struct Clicks {
        let root: NSView
        let window: NSWindow

        init(_ view: some View, size: CGSize) {
            root = NSHostingView(rootView: view)
            window = NSWindow(
                contentRect: NSRect(origin: CGPoint(x: -6000, y: -6000), size: size),
                styleMask: [.borderless], backing: .buffered, defer: false
            )
            window.contentView = root
            window.orderFrontRegardless()
            settle()
        }

        func close() {
            window.orderOut(nil)
        }

        func settle(_ seconds: TimeInterval = 0.1) {
            let end = Date().addingTimeInterval(seconds)
            repeat {
                RunLoop.main.run(until: Date().addingTimeInterval(0.02))
                root.layoutSubtreeIfNeeded()
            } while Date() < end
        }

        /// Runs the window until `done`, for five seconds at most: a test
        /// run with every suite at once on a busy Mac can be slow.
        func wait(until done: () -> Bool) {
            let end = Date().addingTimeInterval(5)
            while !done(), Date() < end { settle(0.02) }
        }

        /// A left mouse down and up at `point` of the view, whose
        /// coordinates run from the top left; the window's run from the
        /// bottom left.
        func click(_ point: CGPoint) throws {
            let location = root.convert(point, to: nil)
            for type in [NSEvent.EventType.leftMouseDown, .leftMouseUp] {
                let event = try #require(NSEvent.mouseEvent(
                    with: type, location: location, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                    windowNumber: window.windowNumber, context: nil, eventNumber: 0, clickCount: 1,
                    pressure: type == .leftMouseDown ? 1 : 0
                ))
                window.sendEvent(event)
                settle(0.02)
            }
        }

        /// A left mouse down at `start`, `steps` drags along the straight
        /// line to `end`, and a left mouse up there, in the view's points.
        func drag(from start: CGPoint, to end: CGPoint, steps: Int = 12) throws {
            func send(_ type: NSEvent.EventType, at point: CGPoint) throws {
                let event = try #require(NSEvent.mouseEvent(
                    with: type, location: root.convert(point, to: nil), modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                    windowNumber: window.windowNumber, context: nil, eventNumber: 0, clickCount: 1,
                    pressure: type == .leftMouseUp ? 0 : 1
                ))
                window.sendEvent(event)
                settle(0.02)
            }
            try send(.leftMouseDown, at: start)
            for i in 1...max(steps, 1) {
                let t = CGFloat(i) / CGFloat(max(steps, 1))
                try send(.leftMouseDragged, at: CGPoint(x: start.x + (end.x - start.x) * t, y: start.y + (end.y - start.y) * t))
            }
            try send(.leftMouseUp, at: end)
        }

        /// The middle, in the view's points, of the one element whose label
        /// `matches` and whose middle lies in `region`, as an assistive client
        /// reads the tree (`HitTestTests.asAssistiveClient`).
        func middle(in region: CGRect, where matches: (String) -> Bool) throws -> CGPoint {
            var found: [CGRect] = []
            func walk(_ element: AnyObject, depth: Int) {
                guard depth < 16 else { return }
                for child in HitTestTests.Tree.children(element) {
                    if matches(HitTestTests.Tree.label(child)) {
                        let frame = root.convert(window.convertFromScreen(HitTestTests.Tree.frame(child)), from: nil)
                        if region.contains(CGPoint(x: frame.midX, y: frame.midY)) { found.append(frame) }
                    }
                    walk(child, depth: depth + 1)
                }
            }
            walk(root, depth: 0)
            try #require(found.count == 1, "\(found.count) elements so labelled with their middle inside \(region): \(found)")
            return CGPoint(x: found[0].midX, y: found[0].midY)
        }
    }
}
#endif
