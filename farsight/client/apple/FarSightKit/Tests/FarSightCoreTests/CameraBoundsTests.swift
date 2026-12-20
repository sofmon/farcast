import CoreGraphics
import Foundation
import Testing
@testable import FarSightCore
import FarSightFixtures

/// The camera's limits, held as properties over a grid of cameras: centres
/// far outside the world on every side and inside it, every scale the camera
/// has, and screens from a large Mac window down to one the HUD leaves a
/// point of.
@Suite("The camera's limits")
struct CameraBoundsTests {
    let geometry: WorldGeometry

    init() throws {
        let world = try Fixtures.world()
        geometry = WorldGeometry(world: world, index: WorldIndex(world), arrangement: .standard(for: world), metrics: .reference)
    }

    static let regular = ViewportInsets(top: 84, leading: 24, bottom: 150, trailing: 24)
    static let compact = ViewportInsets(top: 64, leading: 8, bottom: 190, trailing: 8)
    /// Unequal on every side, so no side stands in for another.
    static let lopsided = ViewportInsets(top: 84, leading: 300, bottom: 150, trailing: 24)

    /// Screens and what the HUD covers on each, a lopsided HUD and a tiny
    /// screen, last, among them.
    static let screens: [(viewport: CGSize, insets: ViewportInsets)] = [
        (CGSize(width: 1440, height: 900), regular),
        (CGSize(width: 1032, height: 1376), regular),
        (CGSize(width: 390, height: 844), compact),
        (CGSize(width: 667, height: 460), regular),
        (CGSize(width: 3000, height: 800), .zero),
        (CGSize(width: 1440, height: 900), lopsided),
        (CGSize(width: 40, height: 30), regular),
    ]

    /// The fixture's world, and others wide, tall and tiny.
    var worlds: [CGRect] {
        [
            geometry.bounds,
            CGRect(x: -3000, y: 1000, width: 20000, height: 9000),
            CGRect(x: 0, y: 0, width: 800, height: 30000),
            CGRect(x: 50, y: -70, width: 10, height: 10),
        ]
    }

    /// From the farthest scale to the closest, one to one, which is the
    /// camera's upper bound.
    static let scales: [CGFloat] = [Camera.scales.lowerBound, 0.02, 0.05, 0.1, 0.3, 0.6, Camera.scales.upperBound]

    /// Centres across and far beyond `world` on every side.
    static func centres(around world: CGRect) -> [CGPoint] {
        let steps: [CGFloat] = [-60, -3, -1, -0.6, -0.5, -0.2, 0, 0.3, 0.5, 0.7, 1, 4, 80]
        return steps.flatMap { sx in
            steps.map { sy in CGPoint(x: world.midX + sx * world.width, y: world.midY + sy * world.height) }
        }
    }

    func everyCase(_ check: (CameraBounds, Camera) -> String?) -> [String] {
        var failures: [String] = []
        for world in worlds {
            for screen in Self.screens {
                let bounds = CameraBounds(world: world, viewport: screen.viewport, insets: screen.insets)
                for centre in Self.centres(around: world) {
                    for scale in Self.scales {
                        if let failure = check(bounds, Camera(center: centre, scale: scale)) {
                            failures.append("\(world) in \(screen.viewport) at \(centre) × \(scale): \(failure)")
                        }
                    }
                }
            }
        }
        return failures
    }

    @Test("zoomed out as far as it goes, the world is drawn at half the scale it is fitted at, within the camera's scales")
    func zoomOutLimit() {
        for world in worlds {
            for screen in Self.screens {
                let bounds = CameraBounds(world: world, viewport: screen.viewport, insets: screen.insets)
                let fit = Camera.fitting(world, in: screen.viewport, insets: screen.insets, margin: 40, maxScale: 0.6)
                #expect(bounds.minScale == min(max(fit.scale * 0.5, Camera.scales.lowerBound), Camera.scales.upperBound))
                #expect(bounds.minScale <= fit.scale)
            }
        }
        #expect(CameraBounds.fitMargin == 40 && CameraBounds.fitMaxScale == 0.6)
        #expect(CameraBounds.zoomOut == 0.5 && CameraBounds.reach == 0.5)
        // At 1440 × 900, the fixture's world is fitted no closer than its
        // margin lets it, and zooms out to half that.
        let bounds = CameraBounds(world: geometry.bounds, viewport: CGSize(width: 1440, height: 900), insets: Self.regular)
        let fit = CameraBounds.fitting(geometry.bounds, in: bounds.viewport, insets: Self.regular)
        #expect(fit.scale > Camera.scales.lowerBound * 2)
        #expect(abs(bounds.minScale - fit.scale / 2) < 1e-12)
    }

    @Test("the free area is the viewport less what the HUD covers, at least a point each way, and the free centre its centre")
    func freeArea() {
        for world in worlds {
            for screen in Self.screens {
                let bounds = CameraBounds(world: world, viewport: screen.viewport, insets: screen.insets)
                let (v, i) = (screen.viewport, screen.insets)
                let free = CGRect(x: i.leading, y: i.top, width: max(v.width - i.leading - i.trailing, 1), height: max(v.height - i.top - i.bottom, 1))
                #expect(bounds.free == free, "\(v): \(bounds.free), not \(free)")
                #expect(bounds.freeCentre == CGPoint(x: free.midX, y: free.midY))
            }
        }
        let lopsided = CameraBounds(world: geometry.bounds, viewport: CGSize(width: 1440, height: 900), insets: Self.lopsided)
        #expect(lopsided.free == CGRect(x: 300, y: 84, width: 1116, height: 666))
        // The HUD covers all of a tiny screen: a point is left, where its
        // top and leading insets end.
        let tiny = CameraBounds(world: geometry.bounds, viewport: CGSize(width: 40, height: 30), insets: Self.regular)
        #expect(tiny.free == CGRect(x: 24, y: 84, width: 1, height: 1))
        #expect(tiny.freeCentre == CGPoint(x: 24.5, y: 84.5))
    }

    @Test("a camera brought inside is zoomed out no further than the limit, and its free centre lies where it may")
    func clampedIsInside() {
        let failures = everyCase { bounds, camera in
            let inside = bounds.clamped(camera)
            guard inside.scale >= bounds.minScale else { return "scale \(inside.scale) under \(bounds.minScale)" }
            let centre = inside.world(bounds.freeCentre, in: bounds.viewport)
            let allowed = bounds.allowed(at: inside.scale).insetBy(dx: -1e-6, dy: -1e-6)
            return allowed.contains(centre) ? nil : "free centre \(centre) outside \(allowed)"
        }
        #expect(failures.isEmpty, "\(failures.count): \(failures.prefix(4))")
    }

    @Test("at the pan limit the world still fills a quarter of the free area, or all of itself where it is smaller: the viewport never shows nothing")
    func neverEmpty() {
        let failures = everyCase { bounds, camera in
            let inside = bounds.clamped(camera)
            let drawn = inside.screen(bounds.world, in: bounds.viewport)
            let seen = drawn.intersection(bounds.free)
            guard !seen.isNull else { return "nothing of the world in the free area" }
            let wide = min(drawn.width, bounds.free.width / 4) - 1e-6
            let high = min(drawn.height, bounds.free.height / 4) - 1e-6
            return seen.width >= wide && seen.height >= high ? nil : "only \(seen.size) of \(drawn.size) seen in \(bounds.free.size)"
        }
        #expect(failures.isEmpty, "\(failures.count): \(failures.prefix(4))")
    }

    @Test("bringing a camera inside twice is bringing it inside once")
    func idempotent() {
        let failures = everyCase { bounds, camera in
            let once = bounds.clamped(camera)
            return bounds.clamped(once) == once ? nil : "\(once) moved again"
        }
        #expect(failures.isEmpty, "\(failures.count): \(failures.prefix(4))")
    }

    @Test("a camera already inside is returned as it is")
    func insideUnchanged() {
        var failures: [String] = []
        for world in worlds {
            for screen in Self.screens {
                let bounds = CameraBounds(world: world, viewport: screen.viewport, insets: screen.insets)
                for scale in Self.scales where scale >= bounds.minScale {
                    let allowed = bounds.allowed(at: scale)
                    for fx in stride(from: 0.0, through: 1.0, by: 0.125) {
                        for fy in stride(from: 0.0, through: 1.0, by: 0.125) {
                            let centre = CGPoint(x: allowed.minX + fx * allowed.width, y: allowed.minY + fy * allowed.height)
                            let camera = Camera(
                                center: CGPoint(
                                    x: centre.x - (bounds.freeCentre.x - screen.viewport.width / 2) / scale,
                                    y: centre.y - (bounds.freeCentre.y - screen.viewport.height / 2) / scale
                                ),
                                scale: scale
                            )
                            if bounds.clamped(camera) != camera { failures.append("\(camera) in \(screen.viewport) was moved") }
                        }
                    }
                }
            }
        }
        #expect(failures.isEmpty, "\(failures.count): \(failures.prefix(4))")
    }

    @Test("every view the map frames in the fixture's world — the world, each instance, repo, app and device — is inside, on every screen with room for it")
    func fittedUnchanged() {
        var targets: [(String, CGRect, isApp: Bool)] = [("world", geometry.bounds, false)]
        targets += geometry.territories.map { ("instance \($0.key)", $0.value.frame, false) }
        targets += geometry.groups.map { ("group \($0.key)", $0.value.frame, false) }
        targets += geometry.apps.map { ("app \($0.key)", $0.value, true) }
        targets += geometry.devices.map { ("device \($0.key)", $0.value, false) }
        // The tiny screen is left out: there the HUD leaves no room for a
        // fit's margin, and a fit is not centred in the free area.
        for screen in Self.screens.dropLast() {
            let bounds = CameraBounds(world: geometry.bounds, viewport: screen.viewport, insets: screen.insets)
            let whole = CameraBounds.fitting(geometry.bounds, in: screen.viewport, insets: screen.insets)
            for (name, rect, isApp) in targets {
                #expect(geometry.bounds.contains(rect), "\(name)")
                let fit = isApp
                    ? Camera.fitting(rect, in: screen.viewport, insets: screen.insets, margin: 12, maxScale: 1)
                    : CameraBounds.fitting(rect, in: screen.viewport, insets: screen.insets)
                #expect(fit.scale >= whole.scale, "\(name) in \(screen.viewport)")
                #expect(bounds.clamped(fit) == fit, "\(name) in \(screen.viewport): \(fit) moved to \(bounds.clamped(fit))")
            }
        }
    }

    @Test("with a FarCast sheet over an instance, the sheet and every card are framed inside the reach on every screen with room for them, and borealis's Shrike card lies outside the world's bounds")
    func sheetFittedInReach() throws {
        // The cards' heights of `FarCastSheetTests`, borealis's 200 units
        // taller each, as longer pages make them, so its sheet hangs past
        // its wall's foot with Shrike's card wholly past it.
        let heights: [String: [SystemRole: CGFloat]] = [
            "atlas": FarCastSheetTests.atlas,
            "borealis": FarCastSheetTests.borealis.mapValues { $0 + 200 },
        ]
        for (instance, reference) in heights.sorted(by: { $0.key < $1.key }) {
            let territory = try #require(geometry.territories[instance]?.frame)
            let sheet = FarCastSheet(instance: instance, territory: territory, cardWidth: geometry.metrics.panel.width, heights: reference, metrics: geometry.metrics)
            let reach = geometry.bounds.union(sheet.frame)
            var targets: [(String, CGRect, isCard: Bool)] = [("\(instance)'s sheet", sheet.frame, false)]
            targets += FarCastSheet.order.compactMap { role in sheet.cards[role].map { ("\(instance)'s \(role) card", $0, true) } }
            #expect(targets.count == 5)
            // The tiny screen is left out, as in `fittedUnchanged`.
            for screen in Self.screens.dropLast() {
                let bounds = CameraBounds(world: reach, viewport: screen.viewport, insets: screen.insets)
                let whole = CameraBounds.fitting(reach, in: screen.viewport, insets: screen.insets)
                for (name, rect, isCard) in targets {
                    #expect(reach.contains(rect), "\(name)")
                    let fit = isCard
                        ? Camera.fitting(rect, in: screen.viewport, insets: screen.insets, margin: 12, maxScale: 1)
                        : CameraBounds.fitting(rect, in: screen.viewport, insets: screen.insets)
                    #expect(fit.scale >= whole.scale, "\(name) in \(screen.viewport)")
                    #expect(bounds.clamped(fit) == fit, "\(name) in \(screen.viewport): \(fit) moved to \(bounds.clamped(fit))")
                }
            }
            if instance == "borealis" {
                let shrike = try #require(sheet.cards[.monitor])
                #expect(shrike.minY > geometry.bounds.maxY)
                // The sheet stands a wall's top inset below the wall's top, so
                // it hangs that and its height, less the wall's height, below
                // the wall's foot: 251.6 + (44 + 1748 + 3 × 20 + 20) − 1287.6
                // = 836 at the reference size.
                let hang = geometry.metrics.territoryInset.top + sheet.frame.height - territory.height
                #expect(abs(sheet.frame.maxY - territory.maxY - hang) < 1e-9 && hang > 0)
            }
        }
    }

    @Test("a zoom keeps its scale within the limits, then the point under the pointer, then the camera inside")
    func zoomKeepsAnchor() {
        var failures: [String] = []
        let factors: [CGFloat] = [0.01, 0.5, 0.9, 1.1, 2, 100]
        let anchors = [CGPoint(x: 0, y: 0), CGPoint(x: 400, y: 300), CGPoint(x: 1300, y: 820)]
        for world in worlds {
            for screen in Self.screens.prefix(4) {
                let bounds = CameraBounds(world: world, viewport: screen.viewport, insets: screen.insets)
                for scale in Self.scales {
                    let camera = bounds.clamped(Camera(center: CGPoint(x: world.midX, y: world.midY), scale: scale))
                    for factor in factors {
                        for anchor in anchors {
                            let zoomed = bounds.zoomed(camera, by: factor, keeping: anchor)
                            let wanted = min(max(camera.scale * factor, bounds.minScale), Camera.scales.upperBound)
                            if abs(zoomed.scale - wanted) > 1e-12 { failures.append("scale \(zoomed.scale), not \(wanted)") }
                            // Where the zoom alone lands inside, the point
                            // under the pointer stays there.
                            let pinned = camera.world(anchor, in: screen.viewport)
                            let free = Camera(
                                center: CGPoint(
                                    x: pinned.x - (anchor.x - screen.viewport.width / 2) / wanted,
                                    y: pinned.y - (anchor.y - screen.viewport.height / 2) / wanted
                                ),
                                scale: wanted
                            )
                            if bounds.clamped(free) == free {
                                let now = zoomed.screen(pinned, in: screen.viewport)
                                if hypot(now.x - anchor.x, now.y - anchor.y) > 1e-6 { failures.append("anchor \(anchor) moved to \(now)") }
                            }
                            if bounds.clamped(zoomed) != zoomed { failures.append("\(zoomed) is outside") }
                        }
                    }
                }
            }
        }
        #expect(failures.isEmpty, "\(failures.count): \(failures.prefix(4))")
    }

    @Test("a zoom that cannot change the scale, at either end of the camera's range, still brings a camera from outside inside")
    func zoomAtScaleLimitBringsInside() {
        var failures: [String] = []
        for world in worlds {
            for screen in Self.screens {
                let bounds = CameraBounds(world: world, viewport: screen.viewport, insets: screen.insets)
                for centre in Self.centres(around: world) {
                    for (scale, factor) in [(bounds.minScale, CGFloat(0.5)), (Camera.scales.upperBound, 2)] {
                        let zoomed = bounds.zoomed(Camera(center: centre, scale: scale), by: factor, keeping: CGPoint(x: 100, y: 100))
                        if zoomed.scale != scale { failures.append("\(world) in \(screen.viewport) at \(centre): scale \(zoomed.scale), not \(scale)") }
                        if bounds.clamped(zoomed) != zoomed { failures.append("\(world) in \(screen.viewport) at \(centre) × \(scale): \(zoomed) is outside") }
                    }
                }
            }
        }
        #expect(failures.isEmpty, "\(failures.count): \(failures.prefix(4))")
    }

    @Test("a zoom out at the limit stops there without drifting")
    func zoomOutStops() {
        let viewport = CGSize(width: 1440, height: 900)
        let bounds = CameraBounds(world: geometry.bounds, viewport: viewport, insets: Self.regular)
        let anchor = CGPoint(x: 300, y: 700)
        var camera = CameraBounds.fitting(geometry.bounds, in: viewport, insets: Self.regular)
        var steps = 0
        while camera.scale > bounds.minScale, steps < 100 {
            camera = bounds.zoomed(camera, by: 0.9, keeping: anchor)
            steps += 1
        }
        #expect(camera.scale == bounds.minScale)
        let stopped = camera
        for _ in 0..<50 { camera = bounds.zoomed(camera, by: 0.9, keeping: anchor) }
        #expect(camera == stopped)
        #expect(bounds.zoomed(camera, by: .nan, keeping: anchor).scale == bounds.minScale)
    }

    @Test("the parallax is 0 at the world's own fit, ±1 at the pan limits, and rises with the free centre between them")
    func parallax() {
        for world in worlds {
            for screen in Self.screens.dropLast() {
                let bounds = CameraBounds(world: world, viewport: screen.viewport, insets: screen.insets)
                let fit = CameraBounds.fitting(world, in: screen.viewport, insets: screen.insets)
                let atFit = bounds.parallax(for: fit)
                #expect(abs(atFit.dx) < 1e-9 && abs(atFit.dy) < 1e-9, "\(world) in \(screen.viewport): \(atFit)")
                for scale in Self.scales {
                    let far: [(CGPoint, CGVector)] = [
                        (CGPoint(x: world.midX - 1e7, y: world.midY), CGVector(dx: -1, dy: 0)),
                        (CGPoint(x: world.midX + 1e7, y: world.midY), CGVector(dx: 1, dy: 0)),
                        (CGPoint(x: world.midX, y: world.midY - 1e7), CGVector(dx: 0, dy: -1)),
                        (CGPoint(x: world.midX, y: world.midY + 1e7), CGVector(dx: 0, dy: 1)),
                    ]
                    for (centre, expected) in far {
                        // Its free centre over the world's centre on the
                        // other axis, then pushed past the limit on this one.
                        let start = Camera(center: centre, scale: scale)
                        let held = start.world(bounds.freeCentre, in: screen.viewport)
                        let level = Camera(
                            center: CGPoint(
                                x: start.center.x + (expected.dx == 0 ? world.midX - held.x : 0),
                                y: start.center.y + (expected.dy == 0 ? world.midY - held.y : 0)
                            ),
                            scale: scale
                        )
                        let atLimit = bounds.parallax(for: bounds.clamped(level))
                        #expect(abs(atLimit.dx - expected.dx) < 1e-9 && abs(atLimit.dy - expected.dy) < 1e-9, "\(world) in \(screen.viewport) at \(scale): \(atLimit), not \(expected)")
                    }
                    // Across the whole range and past it, in small steps.
                    let allowed = bounds.allowed(at: max(scale, bounds.minScale))
                    var last = -CGFloat.infinity
                    for step in 0...400 {
                        let x = allowed.minX - allowed.width * 0.2 + allowed.width * 1.4 * CGFloat(step) / 400
                        let camera = Camera(
                            center: CGPoint(x: x - (bounds.freeCentre.x - screen.viewport.width / 2) / scale, y: world.midY),
                            scale: scale
                        )
                        let fx = bounds.parallax(for: camera).dx
                        #expect(fx >= last && fx - last < 0.05 || last == -.infinity, "\(fx) after \(last)")
                        #expect((-1...1).contains(fx))
                        last = fx
                    }
                }
            }
        }
    }

    @Test("the depth is 0 at the zoom-out limit, 1 at the closest zoom, and rises between them")
    func depth() {
        let bounds = CameraBounds(world: geometry.bounds, viewport: CGSize(width: 1440, height: 900), insets: Self.regular)
        #expect(bounds.depth(for: Camera(center: .zero, scale: bounds.minScale)) == 0)
        #expect(bounds.depth(for: Camera(center: .zero, scale: Camera.scales.upperBound)) == 1)
        #expect(bounds.depth(for: Camera(center: .zero, scale: Camera.scales.lowerBound)) == 0, "a flight's frame out past the limit")
        var last: CGFloat = -1
        for step in 0...100 {
            let scale = bounds.minScale * pow(Camera.scales.upperBound / bounds.minScale, CGFloat(step) / 100)
            let depth = bounds.depth(for: Camera(center: .zero, scale: scale))
            #expect(depth > last && abs(depth - CGFloat(step) / 100) < 1e-9)
            last = depth
        }
    }

    @Test("with no world, or no viewport, nothing is bounded")
    func nothingToBound() {
        let cameras = [Camera(center: .zero, scale: 0.05), Camera(center: CGPoint(x: -1e9, y: 4e8), scale: Camera.scales.lowerBound)]
        let empties = [
            CameraBounds(world: .null, viewport: CGSize(width: 1440, height: 900), insets: Self.regular),
            CameraBounds(world: CGRect(x: 10, y: 10, width: 0, height: 400), viewport: CGSize(width: 1440, height: 900), insets: Self.regular),
            CameraBounds(world: geometry.bounds, viewport: .zero, insets: Self.regular),
        ]
        for bounds in empties {
            #expect(!bounds.isBounding)
            #expect(bounds.minScale == Camera.scales.lowerBound)
            for camera in cameras {
                #expect(bounds.clamped(camera) == camera)
                #expect(bounds.parallax(for: camera) == .zero)
                #expect(bounds.depth(for: camera) == 0)
            }
        }
        let open = empties[0]
        let zoomed = open.zoomed(cameras[0], by: 2, keeping: CGPoint(x: 100, y: 100))
        #expect(zoomed == cameras[0].zoomed(by: 2, keeping: CGPoint(x: 100, y: 100), in: open.viewport))
    }
}
