import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures

@Suite("The world on screen")
struct WorldModelTests {
    let viewport = CGSize(width: 1440, height: 900)

    func model(store: ArrangementStore? = nil) throws -> WorldModel {
        let model = WorldModel(world: try Fixtures.world(), store: store)
        model.viewportChanged(to: viewport)
        return model
    }

    @Test("the first frame shows the whole world")
    func firstFrame() throws {
        let model = try model()
        let visible = model.camera.visibleWorld(in: viewport)
        #expect(visible.contains(model.geometry.bounds))
    }

    @Test("focusing an app flies to it, at one to one, centred on it, and lifts it")
    func focusing() throws {
        let model = try model()
        model.focus(on: "atlas/home/photos")
        #expect(model.focus == "atlas/home/photos")
        let goal = try #require(model.flight).path.to
        let photos = try #require(model.geometry.apps["atlas/home/photos"])
        #expect(goal == model.camera && goal.scale == 1 && goal.center == CGPoint(x: photos.midX, y: photos.midY))
        // A 1120 × 740 panel fits this 1440 × 900 window at one to one.
        let panel = model.camera.screen(photos, in: viewport)
        #expect(CGRect(origin: .zero, size: viewport).contains(panel))
        #expect(model.liveApps(at: model.camera).contains("atlas/home/photos"))
        #expect(model.currentInstanceID == "atlas")
    }

    /// A clock a test moves by hand, for the model's `now`.
    final class Clock {
        var time = ContinuousClock.now
    }

    @Test("a tap on the map less than 0.45 s after one that acted does nothing, one 0.5 s after acts, and Jump's, an alert's or a key's focus is never held; the guard reads a clock that never goes back, and a time read before the last acting tap's holds nothing")
    func tapGuard() throws {
        let model = try model()
        // The model's own clock is the continuous one, not the wall clock,
        // which the user or a time sync may set back.
        let before = ContinuousClock.now
        let read = model.now()
        let after = ContinuousClock.now
        #expect(before <= read && read <= after)
        let clock = Clock()
        model.now = { clock.time }
        #expect(WorldModel.doubleTapGuard == 0.45)

        model.tapApp("atlas/home/notes")
        #expect(model.focus == "atlas/home/notes")
        let goal = try #require(model.flight).path.to
        // 0.1 s later, as a double click's second click: ignored, the
        // focus and the flight's goal as they were.
        clock.time += .milliseconds(100)
        model.tapApp("atlas/home/photos")
        #expect(model.focus == "atlas/home/notes" && model.flight?.path.to == goal && model.camera == goal)
        // 0.5 s after the first, which acted: it acts.
        clock.time += .milliseconds(400)
        model.tapApp("atlas/home/photos")
        let photos = try #require(model.geometry.apps["atlas/home/photos"])
        #expect(model.focus == "atlas/home/photos" && model.camera.center == CGPoint(x: photos.midX, y: photos.midY))
        // 0.1 s after that tap, a focus by name (Jump, an alert, a key)
        // acts.
        clock.time += .milliseconds(100)
        model.focus(on: "atlas/shop/web")
        #expect(model.focus == "atlas/shop/web")
        // It does not count as a tap: a tap 0.3 s after the last one that
        // acted, 0.2 s after the focus by name, is still held.
        clock.time += .milliseconds(200)
        model.tapApp("atlas/home/notes")
        #expect(model.focus == "atlas/shop/web")
        // Two taps 0.5 s apart both act.
        clock.time += .milliseconds(500)
        model.tapApp("atlas/home/notes")
        #expect(model.focus == "atlas/home/notes")
        clock.time += .milliseconds(500)
        model.tapApp("borealis/lab/wiki")
        #expect(model.focus == "borealis/lab/wiki")

        // A time read 60 s before the last acting tap's holds nothing: the
        // tap acts, and the guard runs from it again, so a second tap
        // 0.1 s later is held and one 0.5 s later acts. A guard that took
        // the negative interval for a recent tap would hold every tap for
        // the next 60 s.
        clock.time -= .seconds(60)
        model.tapApp("atlas/home/photos")
        #expect(model.focus == "atlas/home/photos")
        clock.time += .milliseconds(100)
        model.tapApp("atlas/dev/forge")
        #expect(model.focus == "atlas/home/photos")
        clock.time += .milliseconds(400)
        model.tapApp("atlas/dev/forge")
        #expect(model.focus == "atlas/dev/forge")
    }

    @Test("Esc zooms out one level at a time, from an app to its repo, its instance, then the whole world, and stays there; with the palette open it only closes it")
    func escaping() throws {
        let model = try model()
        model.focus(on: "borealis/lab/wiki")
        model.escape()
        #expect(model.focus == nil)
        #expect(model.camera == model.fitted(.group("borealis/lab")))
        model.escape()
        #expect(model.camera == model.fitted(.instance("borealis")))
        model.escape()
        #expect(model.camera == model.fitted(.world))
        model.escape()
        #expect(model.camera == model.fitted(.world))

        model.focus(on: "atlas/home/photos")
        let focused = model.camera
        model.isPalettePresented = true
        model.escape()
        #expect(!model.isPalettePresented)
        #expect(model.focus == "atlas/home/photos")
        #expect(model.camera == focused)
    }

    @Test("with nothing focused, Esc from inside a repo zooms out to that repo")
    func escapingFromAZoom() throws {
        let model = try model()
        model.viewportFrame = CGRect(origin: .zero, size: viewport)
        // Zoomed in by hand on the middle of atlas's home repo.
        let home = try #require(model.geometry.groups["atlas/home"]).frame
        let middle = model.camera.screen(CGPoint(x: home.midX, y: home.midY), in: viewport)
        #expect(model.scrolled(by: CGSize(width: 0, height: 25), at: middle, precise: false, zoom: true))
        #expect(model.focus == nil)
        #expect(home.contains(model.camera.world(model.bounds.freeCentre, in: viewport)))
        #expect(model.outerLevels() == [.group("atlas/home"), .instance("atlas"), .world])
        model.escape()
        #expect(model.camera == model.fitted(.group("atlas/home")))
    }

    @Test("three quick presses of Esc, none waiting for the flight before, reach the whole world")
    func escapingQuickly() throws {
        let model = try model()
        model.focus(on: "atlas/dev/forge")
        var goals: [Camera] = []
        for _ in 0..<3 {
            model.escape()
            // Still in flight: the next press goes on from this one's goal.
            #expect(model.flight?.path.to == model.camera)
            goals.append(model.camera)
        }
        #expect(goals == [model.fitted(.group("atlas/dev")), model.fitted(.instance("atlas")), model.fitted(.world)])
    }

    @Test("Esc skips a level the view already shows whole: from a repo whose view shows its whole instance, it goes on to the world")
    func escapingSkips() throws {
        let site = Application(id: "solo/web/site", name: "site", role: "the site", state: .running)
        let world = World(
            instances: [Instance(
                id: "solo", spending: Spending(),
                groups: [AppGroup(id: "solo/web", namespace: "web", source: "github.com/example/web", apps: [site])]
            )],
            devices: [Device(id: World.operatorDeviceID, name: "This Mac", role: .operator, note: "operator")]
        )
        // A tall window, 560 × 1400: the site's panel is the window's size,
        // so at one to one it fills the window and its repo's frame, 0.06u
        // wider a side, is not shown whole. The repo's frame, 627.2 × 1512
        // (0.12u and 0.2u more, u = 560), fits the free area less the fit's
        // 40-point margins, 432 × 1086, at more than 0.6, so its view is
        // held at 0.6; there the instance's wall, 851.2 × 1814.4 (0.4u and
        // 0.54u more), is drawn 510.7 × 1088.6, inside the free area, 512 ×
        // 1166, as the repo's view places it. A wider screen fits the repo
        // by the free area's height, and its wall, 0.54u taller, is not
        // shown whole there.
        let screen = CGSize(width: 560, height: 1400)
        let model = WorldModel(world: world)
        model.viewportChanged(to: screen)
        model.focus(on: "solo/web/site")
        #expect(model.camera.scale == 1)
        #expect(!model.showsWhole(.group("solo/web")))
        #expect(model.fitted(.group("solo/web"))?.scale == CameraBounds.fitMaxScale)
        model.escape()
        #expect(model.camera == model.fitted(.group("solo/web")))
        #expect(model.showsWhole(.instance("solo")))
        #expect(!model.showsWhole(.world))
        model.escape()
        #expect(model.camera == model.fitted(.world))
    }

    @Test("Esc from beyond the whole world's view, zoomed out past it, frames it")
    func escapingFromFarOut() throws {
        let model = try model()
        model.magnifyChanged(0.1, at: CGPoint(x: 720, y: 450))
        model.magnifyEnded()
        #expect(model.camera.scale < model.fitted(.world)!.scale)
        #expect(model.showsWhole(.world))
        model.escape()
        #expect(model.camera == model.fitted(.world))
    }

    @Test("Esc never zooms in to a level: panned at the whole world's scale, a little or to a limit, it frames the whole world again")
    func escapingFromAPan() throws {
        let model = try model()
        model.viewportFrame = CGRect(origin: .zero, size: viewport)
        let scrolls = [CGSize(width: 600, height: 0), CGSize(width: -600, height: 0), CGSize(width: 0, height: 250)]
        let drags = [CGSize(width: 60000, height: 0), CGSize(width: -60000, height: 0), CGSize(width: 0, height: 60000), CGSize(width: 0, height: -60000)]
        for (pan, isDrag) in scrolls.map({ ($0, false) }) + drags.map({ ($0, true) }) {
            model.show(.world)
            let whole = model.camera
            if isDrag {
                model.panChanged(pan)
                model.panEnded(pan, predicted: pan)
            } else {
                #expect(model.scrolled(by: pan, at: CGPoint(x: 720, y: 450), precise: true, zoom: false))
            }
            #expect(model.camera != whole && model.camera.scale == whole.scale, "\(pan)")
            model.escape()
            #expect(model.camera == whole, "panned by \(pan), Esc went to \(model.camera), not the whole world")
        }
    }

    @Test("with an app still focused but left behind, zoomed out and panned away, Esc frames the whole world, not the app's repo")
    func escapingFromAStaleFocus() throws {
        let model = try model()
        model.focus(on: "atlas/home/photos")
        model.show(.app("atlas/home/photos"))
        model.magnifyChanged(0.01, at: CGPoint(x: 720, y: 450))
        model.magnifyEnded()
        let down = CGSize(width: 0, height: -60000)
        model.panChanged(down)
        model.panEnded(down, predicted: down)
        #expect(model.focus == "atlas/home/photos")
        #expect(model.camera.scale == model.bounds.minScale)
        #expect(model.outerLevels() == [.group("atlas/home"), .instance("atlas"), .world])
        #expect(!model.showsWhole(.group("atlas/home")))
        model.escape()
        #expect(model.focus == nil)
        #expect(model.camera == model.fitted(.world))
    }

    @Test("on the smallest Mac window, from an app in an instance too tall to show whole even as far out as the camera goes, Esc reaches the whole world in three presses and stays there")
    func escapingAtTheFarthestZoom() throws {
        let model = WorldModel(world: Self.tallWorld())
        model.viewportChanged(to: WorldScreen.minimumWindow)
        let instance = try #require(model.fitted(.instance("big")))
        #expect(instance.scale == Camera.scales.lowerBound)
        model.show(.instance("big"))
        #expect(!model.showsWhole(.instance("big")), "too tall to show whole")

        model.focus(on: "big/g0/a")
        var goals: [Camera] = []
        for _ in 0..<3 {
            let before = model.camera.scale
            model.escape()
            #expect(model.camera.scale <= before)
            goals.append(model.camera)
        }
        #expect(goals == [model.fitted(.group("big/g0")), instance, model.fitted(.world)])
        model.escape()
        #expect(model.camera == model.fitted(.world))
    }

    /// Two instances: one of 120 one-app repos, three to a row, 40 rows,
    /// too tall for the smallest Mac window to show whole even as far out as
    /// the camera goes, and one of a single repo. There the panels are the
    /// window's size, 667 × 460, the rows 579.6 units apart (460 and 0.26u,
    /// u = 460), and the wall 39 × 579.6 + 460 + 0.2u + 0.54u = 23,405
    /// units tall: 281 points at 0.012, more than the free area's 226. (27
    /// rows, 15,870 units, are drawn 190 points: shown whole.)
    static func tallWorld() -> World {
        let groups = (0..<120).map { i in
            AppGroup(
                id: "big/g\(i)", namespace: "g\(i)", source: "github.com/example/g\(i)",
                apps: [Application(id: "big/g\(i)/a", name: "a", role: "an app", state: .running)]
            )
        }
        return World(
            instances: [
                Instance(id: "big", spending: Spending(), groups: groups),
                Instance(id: "small", spending: Spending(), groups: [AppGroup(
                    id: "small/web", namespace: "web", source: "github.com/example/web",
                    apps: [Application(id: "small/web/site", name: "site", role: "the site", state: .running)]
                )]),
            ],
            devices: [Device(id: World.operatorDeviceID, name: "This Mac", role: .operator, note: "operator")]
        )
    }

    /// A tall window of a 4K display on its side, where a one-app repo's
    /// view and its instance's are drawn at the same scale, the closest a
    /// fit draws, and the repo's view does not show the instance whole.
    /// The panels are the window's size, u = 2160: solo's repo's frame,
    /// 2419.2 × 3732 (0.12u and 0.2u more), fits the free area less the
    /// fit's 40-point margins, 2032 × 2986, at 0.80, and its wall, 3283.2 ×
    /// 4898.4 (0.4u and 0.54u more), at 0.610: both are held at 0.6. The
    /// wall stands 0.34u above the repo's frame and 0.2u below it, so at the
    /// repo's view its middle is drawn 0.07u × 0.6 = 90.7 points above the
    /// free area's, which leaves it (3066 − 0.6 × 4898.4) / 2 = 63.5: its top
    /// lies 27 points above the free area. On a wider screen a repo is
    /// fitted by the free area's height and its instance, 0.54u taller,
    /// under the repo's scale; an instance of more than one app is two
    /// panels wide or tall, and never fitted at 0.6.
    static let tallDisplay = CGSize(width: 2160, height: 3300)

    /// Two instances: "top", a repo of three apps on one row and a repo of
    /// one app wrapped to the next, and under it "solo", a single repo of a
    /// single app, at one scale on `tallDisplay`.
    static func soloWorld() -> World {
        let app = { (id: String) in Application(id: id, name: String(id.split(separator: "/").last ?? ""), role: "an app", state: .running) }
        return World(
            instances: [
                Instance(id: "top", spending: Spending(), groups: [
                    AppGroup(id: "top/a", namespace: "a", source: "github.com/example/a", apps: ["top/a/one", "top/a/two", "top/a/three"].map(app)),
                    AppGroup(id: "top/b", namespace: "b", source: "github.com/example/b", apps: [app("top/b/four")]),
                ]),
                Instance(id: "solo", spending: Spending(), groups: [
                    AppGroup(id: "solo/web", namespace: "web", source: "github.com/example/web", apps: [app("solo/web/site")]),
                ]),
            ],
            devices: [Device(id: World.operatorDeviceID, name: "This Mac", role: .operator, note: "operator")]
        )
    }

    /// Two instances: "big", one repo of `apps` apps, wrapped at three
    /// across, and "small", one repo of one app. In the smallest Mac
    /// window, its panels 667 × 460 and its rows 579.6 units apart, the fit
    /// area is 146 points tall, so a repo of 22 rows or more, (22 − 1) ×
    /// 579.6 + 460 + 0.2u = 12,724 units and more, is fitted as far out as
    /// the camera goes, 0.012, its instance with it; with 33 rows, 99 apps,
    /// the instance, 0.54u taller than its repo, is drawn 239 points tall,
    /// past the free area's 226: the repo's view does not show it whole,
    /// and a drop in the repo or a new app keeps both views at that scale,
    /// the repo under the free centre.
    static func bigRepo(_ apps: Int) -> World {
        World(
            instances: [
                Instance(id: "big", spending: Spending(), groups: [AppGroup(
                    id: "big/g", namespace: "g", source: "github.com/example/g",
                    apps: (0..<apps).map { Application(id: "big/g/a\($0)", name: "a\($0)", role: "an app", state: .running) }
                )]),
                Instance(id: "small", spending: Spending(), groups: [AppGroup(
                    id: "small/web", namespace: "web", source: "github.com/example/web",
                    apps: [Application(id: "small/web/site", name: "site", role: "the site", state: .running)]
                )]),
            ],
            devices: [Device(id: World.operatorDeviceID, name: "This Mac", role: .operator, note: "operator")]
        )
    }

    @Test("on the smallest Mac window, as far out as the camera goes and panned off the whole world's view, Esc frames the whole world, not an instance drawn at the same scale, nor after a scroll in and back out leaves the camera a hair closer")
    func escapingFromAPanAtTheFarthestZoom() throws {
        for notch in [false, true] {
            let model = WorldModel(world: Self.tallWorld())
            model.viewportFrame = CGRect(origin: .zero, size: WorldScreen.minimumWindow)
            model.viewportChanged(to: WorldScreen.minimumWindow)
            let whole = try #require(model.fitted(.world))
            let instance = try #require(model.fitted(.instance("big")))
            #expect(whole.scale == Camera.scales.lowerBound && instance.scale == whole.scale)
            model.show(.world)
            if notch {
                let point = CGPoint(x: 300, y: 200)
                #expect(model.scrolled(by: CGSize(width: 0, height: 0.1), at: point, precise: true, zoom: true))
                #expect(model.scrolled(by: CGSize(width: 0, height: -0.1), at: point, precise: true, zoom: true))
                #expect(model.camera.scale > whole.scale && model.rests(at: whole), "\(model.camera)")
            }
            #expect(model.scrolled(by: CGSize(width: 0, height: 40), at: CGPoint(x: 300, y: 200), precise: true, zoom: false))
            #expect(model.camera != whole && model.camera != instance && (model.camera.scale == whole.scale) != notch)
            #expect(model.outerLevels().contains(.instance("big")) && !model.showsWhole(.instance("big")))
            model.escape()
            #expect(model.camera == whole, "after a notch: \(notch)")
        }
    }

    /// A world of `seed`'s own: one to three instances of one to six repos
    /// of one to five apps, a few hosts, and one or two devices.
    static func generated(_ seed: UInt64) -> World {
        var state = seed
        func next(_ n: Int) -> Int {
            state = state &* 6364136223846793005 &+ 1442695040888963407
            return Int((state >> 33) % UInt64(n))
        }
        var instances: [Instance] = []
        var hosts: [FarSightCore.Host] = []
        for i in 0..<(1 + next(3)) {
            let groups = (0..<(1 + next(6))).map { g in
                AppGroup(
                    id: "i\(i)/g\(g)", namespace: "g\(g)", source: "github.com/example/g\(g)",
                    apps: (0..<(1 + next(5))).map { a in Application(id: "i\(i)/g\(g)/a\(a)", name: "a\(a)", role: "an app", state: .running) }
                )
            }
            instances.append(Instance(id: "i\(i)", spending: Spending(), groups: groups))
            for h in 0..<next(4) {
                hosts.append(FarSightCore.Host(id: "i\(i)/h\(h)", name: "h\(h)", instanceID: "i\(i)", note: ""))
            }
        }
        let devices = (0..<(1 + next(2))).map { d in
            Device(id: d == 0 ? World.operatorDeviceID : "d\(d)", name: "d\(d)", role: .operator, note: "")
        }
        return World(instances: instances, devices: devices, hosts: hosts)
    }

    /// The screens Esc is tried on, with the HUD each gives: Mac windows,
    /// from the smallest to a 4K display and a MacBook's full screen; an
    /// iPad; and phones, upright and on their side.
    static let escapeScreens: [(CGSize, compact: Bool, short: Bool)] = [
        (CGSize(width: 1440, height: 900), false, false), (WorldScreen.minimumWindow, false, false),
        (CGSize(width: 393, height: 852), true, false), (CGSize(width: 852, height: 393), true, true),
        (CGSize(width: 1032, height: 1376), false, false), (CGSize(width: 2560, height: 1440), false, false),
        (CGSize(width: 320, height: 568), true, false), (CGSize(width: 568, height: 320), true, true),
        (CGSize(width: 1728, height: 1117), false, false), (CGSize(width: 3840, height: 2160), false, false),
    ]

    @Test("in generated worlds on every screen, Esc from the whole world's view moves nothing, and from any app reaches it in three presses without zooming in")
    func escapingEverywhere() throws {
        var failures: [String] = []
        for seed in UInt64(1)...40 {
            let world = Self.generated(seed)
            for (screen, compact, short) in Self.escapeScreens {
                let model = WorldModel(world: world)
                model.layoutChanged(compact: compact, short: short)
                model.viewportChanged(to: screen)
                let whole = try #require(model.fitted(.world))
                model.show(.world)
                for _ in 0..<3 {
                    model.escape()
                    if model.camera != whole { failures.append("seed \(seed) in \(screen): from the world's view to \(model.camera)") }
                }
                for app in model.index.apps.keys.sorted() {
                    model.focus(on: app)
                    var scales = [model.camera.scale]
                    for _ in 0..<3 {
                        model.escape()
                        scales.append(model.camera.scale)
                    }
                    let zoomsIn = zip(scales, scales.dropFirst()).contains { $1 > $0 }
                    if model.camera != whole || zoomsIn { failures.append("seed \(seed) in \(screen) from \(app): scales \(scales)") }
                }
            }
        }
        #expect(failures.isEmpty, "\(failures.count): \(failures.prefix(6))")
    }

    @Test("in generated worlds on every screen, a 4K display and a MacBook's full screen among them, Esc from an app climbs to its repo, its instance and the whole world in that order, skipping only a level the view it leaves shows whole, each press moving the camera and none zooming in, and at the world stays")
    func escapingClimbs() throws {
        var failures: [String] = []
        for seed in UInt64(1)...40 {
            let world = Self.generated(seed)
            for (screen, compact, short) in Self.escapeScreens {
                let model = WorldModel(world: world)
                model.layoutChanged(compact: compact, short: short)
                model.viewportChanged(to: screen)
                let whole = try #require(model.fitted(.world))
                for app in model.index.apps.keys.sorted() {
                    let group = try #require(model.index.groupOfApp[app]), instance = try #require(model.index.instanceID(ofApp: app))
                    let rungs: [WorldModel.Target] = [.group(group), .instance(instance), .world]
                    let views = try rungs.map { try #require(model.fitted($0)) }
                    model.focus(on: app)
                    // The rung the camera rests at, the outermost if two
                    // share a view; the app's own is -1.
                    var climbed = -1, presses = 0
                    func fail(_ why: String) { failures.append("seed \(seed) in \(screen) from \(app), press \(presses): \(why)") }
                    while climbed < rungs.count - 1, presses < 3 {
                        let before = model.camera
                        let shown = rungs.map(model.showsWhole)
                        model.escape()
                        presses += 1
                        guard let reached = views.lastIndex(of: model.camera) else {
                            fail("rests at no level's view: \(model.camera)")
                            break
                        }
                        guard reached > climbed else {
                            fail("went to \(rungs[reached]) again, or back to it")
                            break
                        }
                        if model.camera.scale > before.scale { fail("zoomed in from \(before.scale) to \(model.camera.scale)") }
                        if model.camera == before { fail("did not move from \(rungs[reached])'s view") }
                        for skipped in (climbed + 1)..<reached where !shown[skipped] && views[skipped] != model.camera {
                            fail("skipped \(rungs[skipped]), which the view it left did not show whole")
                        }
                        climbed = reached
                    }
                    if model.camera != whole { fail("not at the whole world's view after \(presses) presses") }
                    model.escape()
                    if model.camera != whole { fail("a press at the whole world's view moved to \(model.camera)") }
                }
            }
        }
        #expect(failures.isEmpty, "\(failures.count): \(failures.prefix(6))")
    }

    @Test("on a tall display, where a repo's view and its instance's are drawn at the same scale, the closest a fit draws, Esc still goes from the app to its repo, then to its instance, then to the whole world, and stays there")
    func escapingAtOneScale() throws {
        let model = WorldModel(world: Self.soloWorld())
        model.viewportChanged(to: Self.tallDisplay)
        let repo = try #require(model.fitted(.group("solo/web")))
        let instance = try #require(model.fitted(.instance("solo")))
        #expect(repo.scale == CameraBounds.fitMaxScale && instance.scale == repo.scale && instance != repo)
        model.focus(on: "solo/web/site")
        var goals: [Camera] = []
        for _ in 0..<3 {
            model.escape()
            goals.append(model.camera)
            if goals.count == 1 { #expect(!model.showsWhole(.instance("solo")), "the repo's view shows its whole instance") }
        }
        #expect(goals == [repo, instance, model.fitted(.world)])
        model.escape()
        #expect(model.camera == model.fitted(.world))
    }

    @Test("on a tall display, a wheel notch in and back out at a repo's view leaves the camera a hair farther out, still at the repo, and Esc goes on to the instance drawn at the repo's scale")
    func escapingAfterAWheelNotch() throws {
        let screen = Self.tallDisplay
        let model = WorldModel(world: Self.soloWorld())
        model.viewportFrame = CGRect(origin: .zero, size: screen)
        model.viewportChanged(to: screen)
        model.show(.group("solo/web"))
        let repo = model.camera
        let point = CGPoint(x: 1080, y: 1640)
        #expect(model.scrolled(by: CGSize(width: 0, height: 0.3), at: point, precise: false, zoom: true))
        #expect(model.scrolled(by: CGSize(width: 0, height: -0.3), at: point, precise: false, zoom: true))
        #expect(model.camera.scale < repo.scale && model.rests(at: repo), "\(model.camera), from \(repo)")
        let instance = try #require(model.view(of: .instance("solo")))
        #expect(instance.scale == repo.scale && !model.showsWhole(.instance("solo")))
        model.escape()
        #expect(model.camera == instance)
    }

    @Test("at a repo whose view and its instance's share a scale, on a tall display, at the closest a fit draws, and in the smallest Mac window, as far out as the camera goes, whether Esc flew there or the repo was shown, Esc goes on to the instance after the repo's view moved under the still camera, by a drop in the repo or a live read adding an app to it, and after a new HUD, which frames the repo again")
    func escapingAfterTheLevelMoved() throws {
        // With panels the screen's size a repo's view and its instance's
        // share the closest a fit draws only for an instance of one app
        // (`tallDisplay`), whose repo a drop or a live read moves out from
        // under the free centre, leaving the camera at no level, or grows
        // with the instance, out of that scale; so those changes are tried
        // where both views share the farthest the camera goes (`bigRepo`).
        let cases: [(change: String, world: World, app: String, instance: String, screen: CGSize)] = [
            ("HUD", Self.soloWorld(), "solo/web/site", "solo", Self.tallDisplay),
            ("drop", Self.bigRepo(99), "big/g/a0", "big", WorldScreen.minimumWindow),
            ("live read", Self.bigRepo(99), "big/g/a0", "big", WorldScreen.minimumWindow),
        ]
        for (change, world, app, instance, screen) in cases {
            for byEsc in [true, false] {
                let model = WorldModel(world: world)
                // For the HUD's change, a phone's HUD first and the Mac's
                // after: under neither does solo, its top 27 points above
                // the free area at the repo's view (`tallDisplay`), and 14
                // under the phone's insets, show whole.
                if change == "HUD" { model.layoutChanged(compact: true) }
                model.viewportChanged(to: screen)
                let repo = try #require(model.index.groupOfApp[app])
                if byEsc {
                    model.focus(on: app)
                    model.escape()
                } else {
                    model.show(.group(repo))
                }
                let landed = model.camera
                #expect(landed == model.view(of: .group(repo)), "\(change)")
                switch change {
                case "HUD":
                    model.layoutChanged(compact: false)
                case "drop":
                    // Taking hold of an app stops a flight where it has got
                    // to, so this drag waits for Esc's flight to land. The
                    // repo's first app goes a cell left, where nothing
                    // stands.
                    if byEsc { model.show(.group(repo)) }
                    let point = CGPoint(x: screen.width / 2, y: screen.height / 2)
                    #expect(model.beginMove(.app(app), at: point))
                    model.move(.app(app), to: CGPoint(x: point.x - model.metrics.pitch.width * model.camera.scale, y: point.y))
                    model.endMove(.app(app))
                default:
                    var grown = world
                    let i = try #require(grown.instances.firstIndex { $0.id == instance })
                    let g = try #require(grown.instances[i].groups.firstIndex { $0.id == repo })
                    grown.instances[i].groups[g].apps.append(Application(id: "\(repo)/new", name: "new", role: "an app", state: .running))
                    model.update(world: grown)
                }
                let view = try #require(model.view(of: .instance(instance)))
                if change == "HUD" {
                    // A new HUD frames the level the camera rests at again:
                    // the camera follows the repo's view, still at the scale
                    // its instance's is drawn at.
                    #expect(model.camera != landed && model.camera == model.view(of: .group(repo)), "\(change)")
                } else {
                    #expect(model.camera == landed && model.camera != model.view(of: .group(repo)), "\(change)")
                }
                #expect(!model.showsWhole(.instance(instance)) && view.scale == model.camera.scale, "\(change)")
                model.escape()
                #expect(model.camera == view, "\(change), by Esc \(byEsc): Esc went to \(model.camera), not the instance's view \(view)")
            }
        }
    }

    @Test("in generated worlds on every screen, Esc at a repo goes on up from it after the repo's view moved under the still camera, by a drop in the repo or a live read adding an app to it: in order, skipping only a level the view it leaves shows whole, and zooming in only to frame the whole world; a new HUD frames the repo again instead")
    func escapingClimbsAfterTheLevelMoved() throws {
        var failures: [String] = []
        // The cases where the instance's view is drawn at the camera's scale
        // and the repo's view does not show it whole: those a rule for a
        // camera at no level gets wrong. With panels the screen's size
        // these arise after such a change only where both views are drawn
        // as far out as the camera goes and the instance is taller than the
        // free area, which a generated world never is: so worlds of one
        // repo of 99 to 156 apps are tried in the smallest Mac window too
        // (`bigRepo`), one a seed for the first twenty.
        var atOneScale = 0
        for seed in UInt64(1)...40 {
            var tried = [(Self.generated(seed), Self.escapeScreens)]
            if seed <= 20 { tried.append((Self.bigRepo(96 + 3 * Int(seed)), [(WorldScreen.minimumWindow, compact: false, short: false)])) }
            for (world, screens) in tried {
                for (screen, compact, short) in screens {
                    for instance in world.instances {
                        for group in instance.groups {
                            guard let app = group.apps.first?.id, let last = group.apps.last?.id else { continue }
                            let rungs: [WorldModel.Target] = [.group(group.id), .instance(instance.id), .world]
                            for change in ["HUD", "drop", "live read"] {
                                let model = WorldModel(world: world)
                                model.layoutChanged(compact: compact, short: short)
                                model.viewportChanged(to: screen)
                                model.focus(on: app)
                                model.escape()
                                let landed = model.camera
                                guard landed == model.view(of: .group(group.id)) else { continue }
                                switch change {
                                case "HUD":
                                    model.layoutChanged(compact: !compact, short: !short)
                                case "drop":
                                    // The drag waits for Esc's flight to land. The
                                    // repo's last app goes a cell right; where
                                    // something stands there, the drop is refused.
                                    // A repo of one app would go whole, out from
                                    // under the camera, which is then at no level:
                                    // `escapingAfterAPanAtOneScale` covers that.
                                    guard group.apps.count > 1 else { continue }
                                    model.show(.group(group.id))
                                    let point = CGPoint(x: screen.width / 2, y: screen.height / 2)
                                    guard model.beginMove(.app(last), at: point) else { continue }
                                    model.move(.app(last), to: CGPoint(x: point.x + model.metrics.pitch.width * model.camera.scale, y: point.y))
                                    model.endMove(.app(last))
                                default:
                                    var grown = world
                                    let i = try #require(grown.instances.firstIndex { $0.id == instance.id })
                                    let g = try #require(grown.instances[i].groups.firstIndex { $0.id == group.id })
                                    grown.instances[i].groups[g].apps.append(Application(id: "\(group.id)/new", name: "new", role: "an app", state: .running))
                                    model.update(world: grown)
                                }
                                var climbed = 0, presses = 0
                                func fail(_ why: String) { failures.append("seed \(seed) in \(screen) after a \(change) at \(group.id), press \(presses): \(why)") }
                                // A new HUD frames the level the camera rests at
                                // again: the camera follows the repo's view, and
                                // stays only where that view has not moved.
                                if change == "HUD", let view = model.view(of: .group(group.id)), !model.rests(at: view) {
                                    fail("a new HUD left the camera off the repo's view: \(model.camera), not \(view)")
                                }
                                // A camera the change moved is at no level the
                                // change left under it.
                                guard model.camera == landed else { continue }
                                // Where a change framed the instance closer than the
                                // camera stands, Esc could neither go out to it,
                                // which would zoom in, nor skip it, which the view
                                // does not show whole: no rung would answer both
                                // rules. A drop or a live read only grows the
                                // instance, and a new HUD moves the camera with the
                                // repo, so no case comes here.
                                if let view = model.view(of: .instance(instance.id)), view.scale > landed.scale * (1 + 1e-9) {
                                    fail("the change framed the instance closer than the camera stands, at \(view.scale), from \(landed.scale)")
                                    continue
                                }
                                if model.view(of: .instance(instance.id))?.scale == landed.scale, !model.showsWhole(.instance(instance.id)) {
                                    atOneScale += 1
                                }
                                while climbed < rungs.count - 1, presses < 3 {
                                    let views = rungs.map(model.view(of:))
                                    let before = model.camera
                                    let shown = rungs.map(model.showsWhole)
                                    model.escape()
                                    presses += 1
                                    guard let reached = views.lastIndex(of: model.camera) else {
                                        fail("rests at no level's view: \(model.camera)")
                                        break
                                    }
                                    guard reached > climbed else {
                                        fail("went to \(rungs[reached]) again, or back to it")
                                        break
                                    }
                                    if model.camera.scale > before.scale * (1 + 1e-9), reached < rungs.count - 1 {
                                        fail("zoomed in from \(before.scale) to \(model.camera.scale)")
                                    }
                                    for skipped in (climbed + 1)..<reached where !shown[skipped] && views[skipped] != model.camera {
                                        fail("skipped \(rungs[skipped]), which the view it left did not show whole")
                                    }
                                    climbed = reached
                                }
                                if climbed < rungs.count - 1 { fail("not at the whole world's view") }
                            }
                        }
                    }
                }
            }
        }
        #expect(failures.isEmpty, "\(failures.count): \(failures.prefix(6))")
        #expect(atOneScale > 20, "\(atOneScale) cases at one scale")
    }

    @Test("on a tall display, panned by hand off a repo's view, Esc goes by the rule for a camera at no level: not to the instance drawn at the camera's scale, but on to the whole world")
    func escapingAfterAPanAtOneScale() throws {
        let screen = Self.tallDisplay
        let model = WorldModel(world: Self.soloWorld())
        model.viewportFrame = CGRect(origin: .zero, size: screen)
        model.viewportChanged(to: screen)
        model.focus(on: "solo/web/site")
        model.escape()
        model.show(.group("solo/web"))
        #expect(model.scrolled(by: CGSize(width: 40, height: 0), at: CGPoint(x: 1080, y: 1650), precise: true, zoom: false))
        #expect(model.showsWhole(.group("solo/web")) && !model.showsWhole(.instance("solo")))
        #expect(model.view(of: .instance("solo"))?.scale == model.camera.scale)
        model.escape()
        #expect(model.camera == model.view(of: .world))
    }

    @Test("with an app focused, a pinch in at the app's view, already one to one, the closest the camera goes, leaves the camera there, and Esc goes out to its repo, not back to the app")
    func escapingFromCloserThanTheApp() throws {
        let model = try model()
        model.focus(on: "atlas/home/photos")
        model.show(.app("atlas/home/photos"))
        let app = model.camera
        // Nothing is drawn larger than one to one, so no pinch takes the
        // camera past the app's view: it stays there, and Esc goes on from
        // the app.
        model.magnifyChanged(4, at: CGPoint(x: 720, y: 450))
        model.magnifyEnded()
        #expect(app.scale == Camera.scales.upperBound && model.camera == app)
        #expect(model.focus == "atlas/home/photos")
        model.escape()
        #expect(model.camera == model.fitted(.group("atlas/home")))
    }

    @Test("the camera rests at a view within a hundredth of a point on screen and a part in a billion of its scale, and not beyond")
    func restingAtAView() throws {
        let model = try model()
        let c = model.camera
        // A point on screen, in world units.
        let point = 1 / c.scale
        func moved(_ x: CGFloat, _ y: CGFloat) -> Camera {
            Camera(center: CGPoint(x: c.center.x + x * point, y: c.center.y + y * point), scale: c.scale)
        }
        #expect(model.rests(at: c))
        #expect(model.rests(at: moved(0.005, 0)) && model.rests(at: moved(0, -0.009)) && model.rests(at: moved(0.006, 0.006)))
        #expect(!model.rests(at: moved(0.02, 0)) && !model.rests(at: moved(0, -0.011)) && !model.rests(at: moved(0.008, 0.008)))
        #expect(model.rests(at: Camera(center: c.center, scale: c.scale * (1 + 5e-10))))
        #expect(model.rests(at: Camera(center: c.center, scale: c.scale * (1 - 5e-10))))
        #expect(!model.rests(at: Camera(center: c.center, scale: c.scale * (1 + 2e-9))))
        #expect(!model.rests(at: Camera(center: c.center, scale: c.scale * (1 - 2e-9))))
    }

    @Test("on a viewport of 200 by 150 points, where a repo's view is drawn as far out as the camera goes and brought inside its limits, Esc from an app, drawn at one to one, goes where the ladder says: to its repo, one of a single app among them")
    func escapingOnATinyViewport() throws {
        let screen = CGSize(width: 200, height: 150)
        // Under the compact HUD, whose insets take 64 points at the top and
        // 144 at the foot, more than the 150 here, the free area is a point
        // tall, so a repo is fitted as far out as the camera goes. An app's
        // view is one to one on every screen, so never its repo's, and does
        // not show its repo whole: from any app, Esc goes to its repo.
        #expect(WorldModel.compactInsets.top + WorldModel.compactInsets.bottom > screen.height)
        for (world, app, expected) in [
            (try Fixtures.world(), "atlas/home/notes", WorldModel.Target.group("atlas/home")),
            // dev has one app.
            (try Fixtures.world(), "atlas/dev/forge", .group("atlas/dev")),
            (Self.tallWorld(), "big/g0/a", .group("big/g0")),
        ] {
            let model = WorldModel(world: world)
            model.layoutChanged(compact: true)
            model.viewportChanged(to: screen)
            model.focus(on: app)
            model.show(.app(app))
            #expect(model.bounds.free.height == 1)
            #expect(model.camera.scale == 1 && model.view(of: expected)?.scale == Camera.scales.lowerBound, "\(app)")
            #expect(!model.showsWhole(expected), "\(app)")
            #expect(model.escapeLevel() == expected, "\(app)")
        }
    }

    @Test("Esc during a drag ends it first: a drop that is refused puts the repo back, and Esc goes where it would from the map as it stays")
    func escapingDuringADrag() throws {
        let screen = CGSize(width: 3840, height: 2160)
        let model = WorldModel(world: try Fixtures.world())
        model.viewportChanged(to: screen)
        model.show(.group("atlas/shop"))
        let start = model.position(of: .group("borealis/lab"))
        let point = CGPoint(x: 1920, y: 1080)
        #expect(model.beginMove(.group("borealis/lab"), at: point))
        // Up into atlas's rows: the drop is refused.
        model.move(.group("borealis/lab"), to: CGPoint(x: point.x, y: point.y - 2 * model.metrics.pitch.height * model.camera.scale))
        #expect(model.position(of: .group("borealis/lab")).row < 0)
        #expect(model.arrangement.hasConflicts(for: model.world))
        model.escape()
        #expect(model.position(of: .group("borealis/lab")) == start)
        #expect(model.camera == model.view(of: .instance("atlas")))
    }

    @Test("with an app focused, Esc goes to its repo and its instance wherever the camera has been moved")
    func escapingKeepsTheFocus() throws {
        let model = try model()
        model.focus(on: "borealis/lab/wiki")
        model.show(.app("borealis/lab/wiki"))
        let home = try #require(model.geometry.groups["atlas/home"]).frame
        model.look(at: CGPoint(x: home.midX, y: home.midY), animated: false)
        #expect(home.contains(model.camera.world(model.bounds.freeCentre, in: viewport)))
        #expect(model.focus == "borealis/lab/wiki")
        #expect(model.outerLevels() == [.group("borealis/lab"), .instance("borealis"), .world])
        model.escape()
        #expect(model.camera == model.fitted(.group("borealis/lab")))
    }

    @Test("with nothing focused, Esc's repo is the one under the free centre, not the one under the viewport's centre")
    func escapingFromTheFreeCentre() throws {
        let model = try model()
        model.show(.app("atlas/home/photos"))
        let s = model.camera.scale
        // The free centre lies this far above the viewport's, in world units.
        let offset = (viewport.height / 2 - model.bounds.freeCentre.y) / s
        #expect(offset > 0)
        let home = try #require(model.geometry.groups["atlas/home"]).frame
        model.look(at: CGPoint(x: home.midX, y: home.maxY - 2 / s + offset), animated: false)
        let free = model.camera.world(model.bounds.freeCentre, in: viewport)
        #expect(home.contains(free))
        #expect(!model.geometry.groups.values.contains { $0.frame.contains(model.camera.center) })
        #expect(model.outerLevels() == [.group("atlas/home"), .instance("atlas"), .world])
        model.escape()
        #expect(model.camera == model.fitted(.group("atlas/home")))
    }

    @Test("with nothing focused and no repo under the free centre, Esc's instance is the one nearest the free centre")
    func escapingToTheNearestInstance() throws {
        let model = try model()
        model.show(.app("atlas/home/photos"))
        let s = model.camera.scale
        let offset = (viewport.height / 2 - model.bounds.freeCentre.y) / s
        let g = model.geometry
        // A free centre in no repo, whose nearest instance is not the
        // viewport centre's.
        var found: CGPoint?
        search: for x in stride(from: g.bounds.minX, through: g.bounds.maxX, by: g.bounds.width / 40) {
            for y in stride(from: g.bounds.minY, through: g.bounds.maxY, by: 2 / s) {
                let free = CGPoint(x: x, y: y), centre = CGPoint(x: x, y: y + offset)
                guard g.instance(nearest: free) != g.instance(nearest: centre),
                      !g.groups.values.contains(where: { $0.frame.contains(free) }) else { continue }
                found = centre
                break search
            }
        }
        model.look(at: try #require(found), animated: false)
        let free = model.camera.world(model.bounds.freeCentre, in: viewport)
        #expect(!g.groups.values.contains { $0.frame.contains(free) })
        let nearest = try #require(g.instance(nearest: free))
        #expect(nearest != g.instance(nearest: model.camera.center))
        #expect(model.outerLevels() == [.instance(nearest), .world])
        model.escape()
        #expect(model.camera == model.fitted(.instance(nearest)))
    }

    @Test("alerts come critical first, and Space walks through them: the first, about DataSphere, opens its card and leaves the focus as it was")
    func alerts() throws {
        let model = try model()
        #expect(model.alerts.map(\.severity) == [.critical, .warning, .warning])
        let sealed = WorldModel.FarCastOpen(instance: "borealis", target: .storage, viaAlert: true)
        model.openNextAlert()
        #expect(model.farcastSurface == sealed)
        #expect(model.focus == nil)
        model.openNextAlert()
        model.openNextAlert()
        model.openNextAlert()
        #expect(model.farcastSurface == sealed)
        #expect(model.focus == "atlas/dev/forge")
    }

    @Test("dragging a group moves its apps, and the arrangement is kept")
    func dragging() throws {
        let suite = "farsight.tests.\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let world = try Fixtures.world()
        let store = ArrangementStore(defaults: defaults)

        let model = WorldModel(world: world, store: store)
        model.viewportChanged(to: viewport)
        let before = model.geometry.apps["atlas/home/notes"]!
        let scale = model.camera.scale, pitch = model.metrics.pitch
        // Take home by its header and drag it a pitch left: dev stands to
        // its right. A third of a pitch leaves it on its cell; the whole
        // pitch moves it and its apps a cell.
        let grab = model.camera.screen(model.geometry.groups["atlas/home"]!.header.origin, in: viewport)
        let point = CGPoint(x: grab.x + 10, y: grab.y + 5)
        #expect(model.beginMove(.group("atlas/home"), at: point))
        model.move(.group("atlas/home"), to: CGPoint(x: point.x - pitch.width / 3 * scale, y: point.y))
        #expect(model.position(of: .group("atlas/home")) == Arrangement.Cell(col: 0, row: 0))
        model.move(.group("atlas/home"), to: CGPoint(x: point.x - pitch.width * scale, y: point.y))
        model.endMove(.group("atlas/home"))
        #expect(model.position(of: .group("atlas/home")) == Arrangement.Cell(col: -1, row: 0))
        let after = model.geometry.apps["atlas/home/notes"]!
        #expect(abs(before.minX - after.minX - pitch.width) < 1e-9)
        #expect(after.minY == before.minY)
        #expect(model.geometry.apps["atlas/home/photos"].map { abs($0.minX - after.minX - pitch.width) < 1e-9 } == true)

        // Opened again in a window of the same size, whose sizes the map is
        // laid out at, it reads the same cells.
        let opened = { () -> WorldModel in
            let model = WorldModel(world: world, store: store)
            model.viewportChanged(to: self.viewport)
            return model
        }
        let reopened = opened()
        #expect(reopened.arrangement == model.arrangement)
        #expect(reopened.geometry.apps["atlas/home/notes"] == after)
        reopened.resetArrangement()
        #expect(reopened.geometry.apps["atlas/home/notes"] == before)
        #expect(defaults.data(forKey: "farsight.arrangement.v3") == nil)
        #expect(opened().geometry.apps["atlas/home/notes"] == before)
    }

    @Test("a pinch zooms about where it started, even as the map moves under it")
    func pinching() throws {
        let model = try model()
        let anchor = CGPoint(x: 400, y: 300)
        let pinned = model.camera.world(anchor, in: viewport)
        model.magnifyChanged(1.5, at: anchor)
        model.magnifyChanged(3, at: CGPoint(x: 999, y: 999))
        model.magnifyEnded()
        let after = model.camera.screen(pinned, in: viewport)
        #expect(abs(after.x - anchor.x) < 0.001 && abs(after.y - anchor.y) < 0.001)
    }

    @Test("a fling coasts; a placed drag does not")
    func panning() throws {
        let model = try model()
        model.panChanged(CGSize(width: 50, height: 0))
        model.panEnded(CGSize(width: 50, height: 0), predicted: CGSize(width: 52, height: 0))
        #expect(model.flight == nil)
        model.panChanged(CGSize(width: 50, height: 0))
        model.panEnded(CGSize(width: 50, height: 0), predicted: CGSize(width: 400, height: 0))
        #expect(model.flight?.path.style == .glide)
    }

    @Test("the palette finds apps, repos, instances and FarCast's cards by any word, and FarCast's group is not a repo")
    func searching() throws {
        let model = try model()
        #expect(model.search("pho").map(\.title) == ["photos"])
        #expect(model.search("borealis wiki").map(\.title) == ["wiki"])
        #expect(model.search("forge").contains { $0.target == .group("atlas/dev") })
        for result in model.search("") {
            switch result.target {
            case .app, .farcast: break
            default: Issue.record("the empty query shows \(result.id)")
            }
        }
        #expect(model.search("datasphere").filter { if case .card = $0.target { true } else { false } }.count == 2)
        for query in ["", "farcast", "atlas", "borealis"] {
            #expect(!model.search(query).contains { $0.target == .group("atlas/farcast-system") || $0.target == .group("borealis/farcast-system") }, "\(query)")
        }
        #expect(model.search("nothing-is-called-this").isEmpty)
    }

    @Test("hosts are toned by what reached them")
    func hostTones() throws {
        let model = try model()
        #expect(model.hostTones["maps"] == .used)
        #expect(model.hostTones["cdn"] == .declared)
        #expect(model.hostTones["tracker"] == .refused)
        #expect(model.hostTones["pay"] == .planned)
    }

    @Test("money reads the way the HUD says it")
    func money() {
        #expect(Format.dollars(4180) == "$41.80")
        #expect(Format.dollars(5) == "$0.05")
        #expect(Format.dollars(-1250) == "-$12.50")
        #expect(Format.dollars(Int.min) == "-$92233720368547758.08")
        #expect(Format.percent(0.92) == "92%")
        #expect(Format.percent(1e300) == "99999%")
        #expect(Format.percent(.nan) == "–")
    }

    @Test("a drop that would put one instance in another's rows is refused: a borealis group a row above its grid's first, back to its cell")
    func refusedDrop() throws {
        let model = try model()
        let before = model.arrangement
        let lab = try #require(model.geometry.groups["borealis/lab"]).header.origin
        let point = model.camera.screen(CGPoint(x: lab.x + 10, y: lab.y + 5), in: viewport)
        #expect(model.beginMove(.group("borealis/lab"), at: point))
        // A row up, into atlas's rows.
        model.move(.group("borealis/lab"), to: CGPoint(x: point.x, y: point.y - model.metrics.pitch.height * model.camera.scale))
        #expect(model.position(of: .group("borealis/lab")) == Arrangement.Cell(col: 0, row: -1))
        #expect(model.arrangement.hasConflicts(for: model.world))
        model.endMove(.group("borealis/lab"))
        #expect(model.arrangement == before)
        #expect(model.position(of: .group("borealis/lab")) == Arrangement.Cell(col: 0, row: 0))
    }

    @Test("a group dragged below its instance's foot grows its instance and moves the instance below down; nothing overlaps, and the drop is kept")
    func dropBelow() throws {
        let suite = "farsight.tests.\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let world = try Fixtures.world()
        let store = ArrangementStore(defaults: defaults)
        let model = WorldModel(world: world, store: store)
        model.viewportChanged(to: viewport)
        let atlas = try #require(model.geometry.territories["atlas"]).frame, borealis = try #require(model.geometry.territories["borealis"]).frame
        let shop = try #require(model.geometry.groups["atlas/shop"]).header.origin
        let point = model.camera.screen(CGPoint(x: shop.x + 10, y: shop.y + 5), in: viewport)
        #expect(model.beginMove(.group("atlas/shop"), at: point))
        model.move(.group("atlas/shop"), to: CGPoint(x: point.x, y: point.y + model.metrics.pitch.height * model.camera.scale))
        model.endMove(.group("atlas/shop"))
        #expect(model.position(of: .group("atlas/shop")) == Arrangement.Cell(col: 0, row: 2))
        #expect(!model.arrangement.hasConflicts(for: world))
        let grown = try #require(model.geometry.territories["atlas"]).frame, moved = try #require(model.geometry.territories["borealis"]).frame
        // Atlas grows a row's pitch down, from the same top; borealis's band
        // starts an instance gap below atlas's, so it moves down as far.
        let pitch = model.metrics.pitch.height
        #expect(grown.minY == atlas.minY && abs(grown.maxY - atlas.maxY - pitch) < 1e-9)
        #expect(abs(moved.minY - borealis.minY - (grown.maxY - atlas.maxY)) < 1e-9 && moved.size == borealis.size)
        func disjoint(_ rects: [CGRect]) -> Bool {
            for (i, a) in rects.enumerated() {
                for b in rects[(i + 1)...] where a.intersects(b) { return false }
            }
            return true
        }
        #expect(disjoint(Array(model.geometry.apps.values)) && disjoint(model.geometry.groups.values.map(\.frame)))
        #expect(disjoint(model.geometry.territories.values.map(\.frame)))
        #expect(WorldModel(world: world, store: store).arrangement.groupOrigins["atlas/shop"] == Arrangement.Cell(col: 0, row: 2))
    }

    @Test("a group dragged left of its instance's groups is kept, and its wall grows left")
    func dropLeft() throws {
        let model = try model()
        let atlas = try #require(model.geometry.territories["atlas"]).frame
        let shop = try #require(model.geometry.groups["atlas/shop"]).header.origin
        let point = model.camera.screen(CGPoint(x: shop.x + 10, y: shop.y + 5), in: viewport)
        #expect(model.beginMove(.group("atlas/shop"), at: point))
        model.move(.group("atlas/shop"), to: CGPoint(x: point.x - model.metrics.pitch.width * model.camera.scale, y: point.y))
        model.endMove(.group("atlas/shop"))
        #expect(model.position(of: .group("atlas/shop")) == Arrangement.Cell(col: -1, row: 1))
        #expect(!model.arrangement.hasConflicts(for: model.world))
        let grown = try #require(model.geometry.territories["atlas"]).frame
        #expect(abs(atlas.minX - grown.minX - model.metrics.pitch.width) < 1e-9 && abs(grown.maxX - atlas.maxX) < 1e-9)
        #expect(grown.minY == atlas.minY && grown.maxY == atlas.maxY)
    }

    @Test("a dragged item stays under the pointer while the camera zooms, within half a pitch: it moves by whole cells")
    func moveUnderZoom() throws {
        let model = try model()
        let point = CGPoint(x: 700, y: 300)
        #expect(model.beginMove(.group("atlas/home"), at: point))
        let held = model.camera.world(point, in: viewport)
        let grid = try #require(model.geometry.grids["atlas"])
        let corner = grid.rect(model.position(of: .group("atlas/home"))).origin
        _ = model.scrolled(by: CGSize(width: 0, height: 20), at: CGPoint(x: 100, y: 100), precise: false, zoom: true)
        model.move(.group("atlas/home"), to: point)
        let now = model.camera.world(point, in: viewport)
        // The group's corner follows the pointer to the nearest cell's.
        let moved = grid.rect(model.position(of: .group("atlas/home"))).origin
        #expect(abs((moved.x - corner.x) - (now.x - held.x)) <= model.metrics.pitch.width / 2)
        #expect(abs((moved.y - corner.y) - (now.y - held.y)) <= model.metrics.pitch.height / 2)
        #expect(moved != corner)
        model.endMove(.group("atlas/home"))
    }

    @Test("a pinch is not a drag: a move it catches goes back, and none starts during one")
    func pinchCancelsMove() throws {
        let model = try model()
        let before = model.arrangement
        let point = CGPoint(x: 700, y: 300)
        #expect(model.beginMove(.group("atlas/home"), at: point))
        model.move(.group("atlas/home"), to: CGPoint(x: point.x + 200, y: point.y))
        model.magnifyChanged(1.4, at: point)
        #expect(model.arrangement == before)
        #expect(!model.beginMove(.group("atlas/dev"), at: point))
        model.magnifyEnded()
        model.endMove(.group("atlas/home"))
        #expect(model.arrangement == before)
    }

    @Test("a fresh pan moves from its first event")
    func freshPan() throws {
        let model = try model()
        let start = model.camera
        model.panChanged(CGSize(width: 12, height: 0))
        #expect(abs(model.camera.center.x - (start.center.x - 12 / start.scale)) < 0.001)
    }

    @Test("a flight started mid-pan wins, and the pan resumes without a jump")
    func flightDuringPan() throws {
        let model = try model()
        model.panChanged(CGSize(width: 10, height: 0))
        model.focus(on: "atlas/home/photos")
        let goal = model.camera
        model.panChanged(CGSize(width: 40, height: 0))
        #expect(model.camera == goal)
    }

    @Test("a pan that resumes after a pinch does not jump")
    func panAfterPinch() throws {
        let model = try model()
        model.panChanged(CGSize(width: 20, height: 0))
        model.magnifyChanged(1.5, at: CGPoint(x: 700, y: 450))
        model.panChanged(CGSize(width: 140, height: 60))  // the fingers' centroid moved during the pinch
        model.magnifyEnded()
        let afterPinch = model.camera
        // One finger lifted; the other drags on. The first event re-anchors
        // where the camera is, the next moves it by just the 10 points between.
        model.panChanged(CGSize(width: 150, height: 60))
        #expect(model.camera == afterPinch)
        model.panChanged(CGSize(width: 160, height: 60))
        #expect(abs(model.camera.center.x - (afterPinch.center.x - 10 / afterPinch.scale)) < 0.001)
        #expect(abs(model.camera.center.y - afterPinch.center.y) < 0.001)
    }

    @Test("a cancelled pan or pinch leaves nothing anchored")
    func cancelling() throws {
        let model = try model()
        model.magnifyChanged(2, at: .zero)
        model.magnifyEnded()  // what a cancelled pinch's reset calls
        model.panChanged(CGSize(width: 30, height: 0))
        let moved = model.camera
        model.panCancelled()
        // A new pan anchors afresh where the camera is, not at the old pan's start.
        model.panChanged(CGSize(width: 5, height: 0))
        #expect(model.camera == moved.panned(by: CGSize(width: 5, height: 0)))
    }

    @Test("a scroll over the HUD is the HUD's")
    func scrollingOverTheHUD() throws {
        let model = try model()
        model.viewportFrame = CGRect(x: 0, y: 0, width: 1440, height: 900)
        model.hudRegions["app strip"] = CGRect(x: 400, y: 820, width: 600, height: 60)
        let camera = model.camera
        #expect(!model.scrolled(by: CGSize(width: 0, height: 10), at: CGPoint(x: 500, y: 850), precise: true, zoom: false))
        #expect(model.camera == camera)
        #expect(model.scrolled(by: CGSize(width: 0, height: 10), at: CGPoint(x: 500, y: 400), precise: true, zoom: false))
        #expect(model.camera != camera)
    }

    @Test("Space goes to the alert after the one last opened, however it was opened")
    func alertCursor() throws {
        let model = try model()
        model.open(model.alerts[1])
        model.openNextAlert()
        #expect(model.focus == model.alerts[2].subject.appID)
    }

    @Test("on a phone, a focused app is drawn full and can be live")
    func narrowViewport() throws {
        // At one to one the app's panel, 1120 × 740 at the map's sizes here,
        // is wider than this phone, which shows its middle: drawn full, and
        // live.
        let model = WorldModel(world: try Fixtures.world())
        model.layoutChanged(compact: true)
        let phone = CGSize(width: 390, height: 844)
        model.viewportChanged(to: phone)
        model.show(.app("atlas/home/photos"))
        model.focus = "atlas/home/photos"
        let drawn = model.camera.screen(model.geometry.apps["atlas/home/photos"]!, in: phone)
        #expect(AppLevel(scale: model.camera.scale, drawn: drawn.size, screenWidth: phone.width) == .full)
        #expect(model.liveApps(at: model.camera).contains("atlas/home/photos"))
        // Live from 0.6 (`MapLevels.live`), as on every screen; at 0.59,
        // though still full, none is.
        let middle = CGPoint(x: phone.width / 2, y: phone.height / 2)
        model.magnifyChanged(MapLevels.live / model.camera.scale, at: middle)
        model.magnifyEnded()
        #expect(abs(model.camera.scale - 0.6) < 1e-9 && model.liveApps(at: model.camera).contains("atlas/home/photos"))
        model.magnifyChanged(0.59 / model.camera.scale, at: middle)
        model.magnifyEnded()
        #expect(abs(model.camera.scale - 0.59) < 1e-9 && model.liveApps(at: model.camera).isEmpty)
        let shrunk = model.camera.screen(model.geometry.apps["atlas/home/photos"]!, in: phone)
        #expect(AppLevel(scale: model.camera.scale, drawn: shrunk.size, screenWidth: phone.width) == .full)
    }

    @Test("a scroll mid-pan stands: the pan resumes from it without undoing it")
    func scrollDuringPan() throws {
        let model = try model()
        model.viewportFrame = CGRect(origin: .zero, size: viewport)
        model.panChanged(CGSize(width: 10, height: 0))
        #expect(model.scrolled(by: CGSize(width: 0, height: 10), at: CGPoint(x: 700, y: 450), precise: false, zoom: true))
        let zoomed = model.camera
        model.panChanged(CGSize(width: 20, height: 0))
        #expect(model.camera.scale == zoomed.scale)
        #expect(model.camera.center == zoomed.center)
        model.panChanged(CGSize(width: 30, height: 0))
        #expect(abs(model.camera.center.x - (zoomed.center.x - 10 / zoomed.scale)) < 0.001)
    }

    @Test("the coasting tail of a fling does not stop a flight")
    func momentumDuringFlight() throws {
        let model = try model()
        model.viewportFrame = CGRect(origin: .zero, size: viewport)
        model.focus(on: "atlas/home/photos")
        let goal = model.camera
        #expect(model.scrolled(by: CGSize(width: 30, height: 0), at: CGPoint(x: 700, y: 450), precise: true, zoom: false, momentum: true))
        #expect(model.flight != nil)
        #expect(model.camera == goal)
    }

    @Test("only web tiles are budgeted: sketches never take a live slot, and FarCast's components have no panel to take one")
    func budgetIsForTiles() throws {
        let model = try model()
        // At the scale apps may be live from (`MapLevels.live`), centred
        // where home's notes and photos meet shop's web and api: shop's
        // sketches on screen beside home's running apps.
        let photos = try #require(model.geometry.apps["atlas/home/photos"])
        let gap = model.metrics.cellGap
        try RenderHarness.put(model, at: CGPoint(x: photos.minX - gap / 2, y: photos.maxY + gap / 2), scale: MapLevels.live)
        let screen = CGRect(origin: .zero, size: viewport)
        let shown = Set(model.geometry.apps.filter { model.camera.screen($0.value, in: viewport).intersects(screen) }.keys)
        #expect(shown.contains("atlas/shop/web") && shown.contains("atlas/shop/api"), "\(shown.sorted())")
        let live = model.liveApps(at: model.camera)
        #expect(live.contains("atlas/home/notes") && live.contains("atlas/home/photos"), "\(live.sorted())")
        #expect(live.allSatisfy { !$0.contains("farcast-system") && !$0.contains("/shop/") })
        // Farther out, at 0.59, none is live.
        try RenderHarness.put(model, at: CGPoint(x: photos.minX - gap / 2, y: photos.maxY + gap / 2), scale: 0.59)
        #expect(model.liveApps(at: model.camera).isEmpty)
        model.show(.app("atlas/home/notes"))
        #expect(model.liveApps(at: model.camera).contains("atlas/home/notes"))
    }

    @Test("a saved layout full of conflicts loads without any")
    func conflictingSaveLoadsClean() throws {
        let suite = "farsight.tests.\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let world = try Fixtures.world()
        // Photos on notes's cell, dev on home's, and borealis's groups a
        // row up, in atlas's rows.
        var bad = Arrangement.standard(for: world)
        bad.appOffsets["atlas/home/photos"] = bad.appOffsets["atlas/home/notes"]
        bad.groupOrigins["atlas/dev"] = bad.groupOrigins["atlas/home"]
        for group in world.instances[1].groups { bad.groupOrigins[group.id]?.row -= 1 }
        #expect(bad.hasConflicts(for: world))
        let store = ArrangementStore(defaults: defaults)
        store.save(bad)
        let model = WorldModel(world: world, store: store)
        #expect(!model.arrangement.hasConflicts(for: world))
    }

    @Test("two windows' moves both survive: each save adds its own item to what is stored")
    func twoWindows() throws {
        let suite = "farsight.tests.\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let world = try Fixtures.world()
        let store = ArrangementStore(defaults: defaults)
        let a = WorldModel(world: world, store: store), b = WorldModel(world: world, store: store)
        a.viewportChanged(to: viewport)
        b.viewportChanged(to: viewport)
        // Photos a row up in one window, above atlas's first row, where
        // nothing stands; wiki a row down in the other.
        let point = CGPoint(x: 700, y: 300)
        #expect(a.beginMove(.app("atlas/home/photos"), at: point))
        a.move(.app("atlas/home/photos"), to: CGPoint(x: point.x, y: point.y - a.metrics.pitch.height * a.camera.scale))
        a.endMove(.app("atlas/home/photos"))
        #expect(b.beginMove(.app("borealis/lab/wiki"), at: point))
        b.move(.app("borealis/lab/wiki"), to: CGPoint(x: point.x, y: point.y + b.metrics.pitch.height * b.camera.scale))
        b.endMove(.app("borealis/lab/wiki"))
        #expect(a.arrangement.appOffsets["atlas/home/photos"] == Arrangement.Cell(col: 1, row: -1))
        #expect(b.arrangement.appOffsets["borealis/lab/wiki"] == Arrangement.Cell(col: 0, row: 1))
        let fresh = WorldModel(world: world, store: store)
        #expect(fresh.arrangement.appOffsets["atlas/home/photos"] == a.arrangement.appOffsets["atlas/home/photos"])
        #expect(fresh.arrangement.appOffsets["borealis/lab/wiki"] == b.arrangement.appOffsets["borealis/lab/wiki"])
    }

    // MARK: - The camera's limits

    @Test("every view the map frames in the fixture is inside the camera's limits, on every screen")
    func fittedInside() throws {
        let screens: [(CGSize, Bool, Bool)] = [
            (viewport, false, false), (CGSize(width: 1032, height: 1376), false, false), (CGSize(width: 393, height: 852), true, false),
            (CGSize(width: 667, height: 375), true, true), (WorldScreen.minimumWindow, false, false), (CGSize(width: 2560, height: 1440), false, false),
        ]
        for (screen, compact, short) in screens {
            let model = WorldModel(world: try Fixtures.world())
            model.layoutChanged(compact: compact, short: short)
            model.viewportChanged(to: screen)
            var targets: [WorldModel.Target] = [.world]
            targets += model.world.instances.map { .instance($0.id) }
            // FarCast's own group and components have no place.
            targets += model.index.groups.keys.filter { model.geometry.groups[$0] != nil }.map { .group($0) }
            targets += model.index.apps.keys.filter { model.geometry.apps[$0] != nil }.map { .app($0) }
            targets += model.world.devices.map { .device($0.id) }
            let whole = try #require(model.fitted(.world))
            for target in targets {
                let fit = try #require(model.fitted(target))
                let frame = try #require(model.frame(of: target))
                #expect(model.geometry.bounds.contains(frame), "\(target)")
                #expect(fit.scale >= whole.scale, "\(target) in \(screen)")
                #expect(model.bounds.clamped(fit) == fit, "\(target) in \(screen)")
                model.show(target)
                #expect(model.camera == fit, "\(target) in \(screen)")
            }
        }
    }

    @Test("a pan or a scroll far past the world stops at the limit, where the world still shows, and a fling past it lands there")
    func panLimits() throws {
        let model = try model()
        model.viewportFrame = CGRect(origin: .zero, size: viewport)
        let bounds = model.bounds
        // Dragged far to the right: the camera goes left, to its limit.
        model.panChanged(CGSize(width: 40000, height: 0))
        let left = model.camera
        #expect(abs(bounds.parallax(for: left).dx + 1) < 1e-9)
        // Dragged further, it stays there. The limit is reached from a
        // camera about a million world units past it, whose last bit is
        // 1.2e-10 (`CameraBounds.clamped` moves it by the difference), so
        // from two such cameras it is reached to within a few of those
        // bits, not always to the same bit.
        let rounding = 4 * (CGFloat(90000) / left.scale).ulp
        let atLeft = { (camera: Camera) in
            camera.scale == left.scale && camera.center.y == left.center.y && abs(camera.center.x - left.center.x) <= rounding
        }
        model.panChanged(CGSize(width: 90000, height: 0))
        #expect(atLeft(model.camera), "\(model.camera), not \(left)")
        let drawn = left.screen(model.geometry.bounds, in: viewport)
        #expect(drawn.intersection(bounds.free).width >= min(drawn.width, bounds.free.width / 4) - 1e-6)
        // A fling on past it coasts nowhere.
        model.panEnded(CGSize(width: 90000, height: 0), predicted: CGSize(width: 95000, height: 0))
        #expect(model.flight == nil)
        #expect(atLeft(model.camera), "\(model.camera), not \(left)")

        // Scrolled far the other way and down: the right and bottom limits.
        for _ in 0..<400 {
            _ = model.scrolled(by: CGSize(width: -500, height: -500), at: CGPoint(x: 700, y: 450), precise: true, zoom: false)
        }
        let corner = bounds.parallax(for: model.camera)
        #expect(abs(corner.dx - 1) < 1e-9 && abs(corner.dy - 1) < 1e-9)
        // The other way, it moves at once.
        let stopped = model.camera
        _ = model.scrolled(by: CGSize(width: 100, height: 0), at: CGPoint(x: 700, y: 450), precise: true, zoom: false)
        #expect(abs(model.camera.center.x - (stopped.center.x - 100 / stopped.scale)) < 1e-6)

        // A fling far past the limit glides to it.
        model.panChanged(CGSize(width: 0, height: 0))
        model.panEnded(CGSize(width: -10, height: 0), predicted: CGSize(width: -50000, height: 0))
        #expect(model.flight?.path.style == .glide)
        #expect(model.flight?.path.to == model.camera)
        #expect(abs(model.bounds.parallax(for: model.camera).dx - 1) < 1e-9)
    }

    @Test("a zoom out stops at half the world's fit, by pinch, scroll or step, without drifting")
    func zoomOutLimit() throws {
        let model = try model()
        model.viewportFrame = CGRect(origin: .zero, size: viewport)
        let least = model.bounds.minScale
        #expect(abs(least - (try #require(model.fitted(.world))).scale / 2) < 1e-12)
        model.magnifyChanged(0.1, at: CGPoint(x: 300, y: 200))
        model.magnifyEnded()
        #expect(model.camera.scale == least)
        let stopped = model.camera
        model.magnifyChanged(0.5, at: CGPoint(x: 900, y: 600))
        model.magnifyEnded()
        #expect(model.camera == stopped)
        #expect(model.scrolled(by: CGSize(width: 0, height: -40), at: CGPoint(x: 1000, y: 300), precise: false, zoom: true))
        #expect(model.camera == stopped)
        model.zoomStep(0.5, at: CGPoint(x: 100, y: 100))
        #expect(model.camera == stopped)
        #expect(model.flight == nil)
    }

    @Test("a camera at no level keeps the world point under the viewport's centre, and its scale, when the window changes and the world is laid out at its size, brought inside the new limits: a larger window leaves one at a pan limit where its point now lies, a smaller one brings it inside, a larger one raises the zoom-out limit; a pan under way takes hold again where the camera is")
    func viewportReclamps() throws {
        let model = try model()
        model.panChanged(CGSize(width: -60000, height: 0))
        model.panEnded(CGSize(width: -60000, height: 0), predicted: CGSize(width: -60000, height: 0))
        let atLimit = model.camera
        #expect(abs(model.bounds.parallax(for: atLimit).dx - 1) < 1e-9)
        #expect(model.restingLevel() == nil)

        // The world is laid out again at each size, so the camera's point,
        // past the world's right edge, is found again at its share of the
        // world's bounds (`MapAnchor.world`) as they are laid out there.
        // Larger: the world grows by 1000 / 900 and the free area, the HUD's
        // insets kept, by 1552 / 1392, a little more, so the right limit
        // moves out past the point: the camera is there, at its scale.
        var anchor = model.mapAnchor(at: model.camera.center)
        model.viewportChanged(to: CGSize(width: 1600, height: 1000))
        var kept = model.geometry.point(for: anchor, sheet: nil)
        #expect(model.camera.scale == atLimit.scale)
        #expect(hypot(model.camera.center.x - kept.x, model.camera.center.y - kept.y) < 1e-6, "\(model.camera), not at \(kept)")
        #expect(model.bounds.clamped(model.camera) == model.camera)
        #expect(model.flight == nil)
        // Smaller: the world shrinks by 600 / 1000 and the free area by 752 /
        // 1552, more, so the limit comes in past the point, and the camera
        // with it, at once.
        anchor = model.mapAnchor(at: model.camera.center)
        model.viewportChanged(to: CGSize(width: 800, height: 600))
        kept = model.geometry.point(for: anchor, sheet: nil)
        #expect(model.camera.scale == atLimit.scale && model.camera.center.x < kept.x - 1, "\(model.camera), from \(kept)")
        #expect(model.camera == model.bounds.clamped(Camera(center: kept, scale: atLimit.scale)))
        #expect(model.flight == nil)
        #expect(abs(model.bounds.parallax(for: model.camera).dx - 1) < 1e-9)

        // Zoomed out to the limit, then the window grows: the limit rises.
        model.magnifyChanged(0.01, at: CGPoint(x: 400, y: 300))
        model.magnifyEnded()
        let small = model.camera.scale
        model.viewportChanged(to: CGSize(width: 2880, height: 1800))
        #expect(model.camera.scale > small)
        #expect(model.camera.scale == model.bounds.minScale)

        // A pan under way when the window changes takes hold again where the
        // camera is put: its next event moves nothing, and the one after
        // moves the camera by the fingers' move between them.
        model.show(.world)
        model.panChanged(CGSize(width: 10, height: 0))
        model.viewportChanged(to: CGSize(width: 2900, height: 1800))
        let put = model.camera
        model.panChanged(CGSize(width: 20, height: 0))
        #expect(model.camera == put)
        model.panChanged(CGSize(width: 30, height: 0))
        #expect(model.camera == put.panned(by: CGSize(width: 10, height: 0)))
    }

    @Test("a flight under way when the limits change by a new HUD, with no level resting, is sent on to its goal brought inside; a new window ends it, the camera put inside at once")
    func flightReclamped() throws {
        // The phone's HUD first, then the Mac's: its free area is narrower,
        // so the right pan limit comes in.
        let model = WorldModel(world: try Fixtures.world())
        model.layoutChanged(compact: true)
        model.viewportChanged(to: viewport)
        let world = model.geometry.bounds
        model.look(at: CGPoint(x: world.maxX + 1e6, y: world.midY), animated: true)
        let goal = model.camera
        #expect(model.flight?.path.to == goal)
        #expect(model.restingLevel() == nil)
        model.layoutChanged(compact: false)
        #expect(model.camera != goal)
        #expect(model.flight?.path.to == model.camera)
        #expect(model.flight?.path.style == .glide)
        #expect(model.bounds.clamped(model.camera) == model.camera)

        model.look(at: CGPoint(x: world.maxX + 1e6, y: world.midY), animated: true)
        let far = model.camera
        #expect(model.flight != nil)
        model.viewportChanged(to: CGSize(width: 800, height: 600))
        #expect(model.flight == nil)
        #expect(model.camera != far)
        #expect(model.bounds.clamped(model.camera) == model.camera)
    }

    // MARK: - The camera at one to one, on a new viewport or HUD

    @Test("an app focused lands at one to one, centred on it: in a 1120 × 740 window, the size of an app's panel, the panel fills the viewport")
    func focusFillsTheViewport() throws {
        let screen = CGSize(width: 1120, height: 740)
        let model = WorldModel(world: try Fixtures.world())
        model.viewportChanged(to: screen)
        #expect(model.metrics.panel == screen)
        model.focus(on: "atlas/home/notes")
        #expect(try #require(model.flight).path.to == model.camera)
        #expect(model.camera.scale == 1)
        let drawn = model.camera.screen(try #require(model.geometry.apps["atlas/home/notes"]), in: screen)
        #expect(abs(drawn.minX) < 1e-9 && abs(drawn.minY) < 1e-9, "\(drawn)")
        #expect(abs(drawn.width - screen.width) < 1e-9 && abs(drawn.height - screen.height) < 1e-9, "\(drawn)")
    }

    @Test("a camera resting at a level frames it again at a new window's size, with no flight: an instance flown to, a repo shown, and the whole world right after the first frame")
    func viewportReframes() throws {
        let levels: [WorldModel.Target] = [.instance("atlas"), .group("atlas/shop"), .world]
        for level in levels {
            let model = try model()
            switch level {
            case .instance: model.fly(to: level)
            case .group: model.show(level)
            default: break
            }
            #expect(model.restingLevel() == level, "\(level)")
            let before = model.camera
            model.viewportChanged(to: CGSize(width: 1000, height: 700))
            #expect(model.flight == nil, "\(level)")
            // Its view depends on the viewport, so the camera moved with it.
            #expect(model.camera != before, "\(level)")
            #expect(model.rests(at: try #require(model.view(of: level))), "\(level): \(model.camera)")
            #expect(model.restingLevel() == level, "\(level)")
        }
    }

    @Test("a new window during a flight to an app ends the flight with the camera at the app's view")
    func viewportEndsAFlightToAnApp() throws {
        let model = try model()
        model.focus(on: "atlas/home/photos")
        #expect(model.flight != nil)
        model.viewportChanged(to: CGSize(width: 1000, height: 700))
        #expect(model.flight == nil)
        #expect(model.camera == model.view(of: .app("atlas/home/photos")))
    }

    @Test("a camera panned by hand into photos keeps its point there, at the same share of photos's panel, and its scale, in a new window")
    func viewportKeepsTheCentre() throws {
        let model = try model()
        let photos = try #require(model.geometry.apps["atlas/home/photos"])
        let point = CGPoint(x: photos.minX + 0.3 * photos.width, y: photos.minY + 0.6 * photos.height)
        try RenderHarness.put(model, at: point, scale: 0.5)
        #expect(model.restingLevel() == nil)
        let screen = CGSize(width: 1000, height: 700)
        model.viewportChanged(to: screen)
        #expect(model.camera.scale == 0.5)
        let now = try #require(model.geometry.apps["atlas/home/photos"])
        let share = CGPoint(x: (model.camera.center.x - now.minX) / now.width, y: (model.camera.center.y - now.minY) / now.height)
        #expect(abs(share.x - 0.3) < 1e-6 && abs(share.y - 0.6) < 1e-6, "\(share)")
        // Photos lies in the world's middle: no limit moved the camera.
        #expect(model.bounds.clamped(Camera(center: point, scale: 0.5)) == Camera(center: point, scale: 0.5))
    }

    @Test("a drag under way when the window changes is put back, unsaved, and the camera keeps its place in the dragged app at its first cell")
    func viewportCancelsADrag() throws {
        let suite = "farsight.tests.\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let world = try Fixtures.world()
        let model = WorldModel(world: world, store: ArrangementStore(defaults: defaults))
        model.viewportChanged(to: viewport)
        let forge = try #require(model.geometry.apps["atlas/dev/forge"])
        let wall = try #require(model.geometry.territories["atlas"]).frame
        try RenderHarness.put(model, at: CGPoint(x: forge.minX + 0.4 * forge.width, y: forge.minY + 0.5 * forge.height), scale: 0.3)
        #expect(model.restingLevel() == nil)
        let start = model.position(of: .app("atlas/dev/forge"))
        // forge, held at the viewport's centre, goes a cell right, past
        // atlas's three columns, and its wall grows by a pitch.
        let centre = CGPoint(x: viewport.width / 2, y: viewport.height / 2)
        #expect(model.beginMove(.app("atlas/dev/forge"), at: centre))
        model.move(.app("atlas/dev/forge"), to: CGPoint(x: centre.x + model.metrics.pitch.width * model.camera.scale, y: centre.y))
        #expect(model.position(of: .app("atlas/dev/forge")) != start)
        #expect(try #require(model.geometry.territories["atlas"]).frame.maxX > wall.maxX + 1)
        let arranged = model.arrangement
        model.viewportChanged(to: CGSize(width: 1000, height: 700))
        #expect(model.position(of: .app("atlas/dev/forge")) == start)
        // Back on its cell, laid out at the new size: atlas's wall and
        // forge's panel are those of the arrangement before the drag there.
        var before = arranged
        before.appOffsets["atlas/dev/forge"] = start
        let unmoved = WorldGeometry(world: world, index: model.index, arrangement: before, metrics: model.metrics)
        #expect(model.geometry.territories["atlas"]?.frame == unmoved.territories["atlas"]?.frame)
        #expect(defaults.data(forKey: ArrangementStore.key(for: .fixture)) == nil)
        // The anchor is taken once forge is back: at its share of forge's
        // panel, not of the grown wall.
        let back = try #require(model.geometry.apps["atlas/dev/forge"])
        #expect(back == unmoved.apps["atlas/dev/forge"] && back.size == model.metrics.panel && forge.size == CGSize(width: 1440, height: 900))
        let share = CGPoint(x: (model.camera.center.x - back.minX) / back.width, y: (model.camera.center.y - back.minY) / back.height)
        #expect(abs(share.x - 0.4) < 1e-6 && abs(share.y - 0.5) < 1e-6, "\(share)")
        #expect(abs(model.camera.scale - 0.3) < 1e-6)
        // A move after it finds no drag.
        model.move(.app("atlas/dev/forge"), to: CGPoint(x: centre.x + 2 * model.metrics.pitch.width * model.camera.scale, y: centre.y))
        #expect(model.position(of: .app("atlas/dev/forge")) == start)
    }

    @Test("a pinch under way when the window changes stops: its next event is ignored, as after a flight, and the next pinch zooms")
    func viewportStopsAPinch() throws {
        let model = try model()
        let point = CGPoint(x: 600, y: 400)
        model.magnifyChanged(1.5, at: point)
        model.viewportChanged(to: CGSize(width: 1000, height: 700))
        let put = model.camera
        model.magnifyChanged(2, at: point)
        #expect(model.camera == put)
        model.magnifyEnded()
        model.magnifyChanged(1.5, at: point)
        #expect(model.camera.scale > put.scale)
        model.magnifyEnded()
    }

    @Test("a double tap on the ground at 0.8 flies to one to one, the closest the camera goes, keeping the point under it")
    func doubleTapLandsAtOne() throws {
        let model = try model()
        let photos = try #require(model.geometry.apps["atlas/home/photos"])
        try RenderHarness.put(model, at: CGPoint(x: photos.midX, y: photos.midY), scale: 0.8)
        let point = CGPoint(x: 700, y: 420)
        let under = model.camera.world(point, in: viewport)
        model.zoomStep(2, at: point)
        let goal = try #require(model.flight).path.to
        #expect(goal.scale == 1)
        let kept = goal.screen(under, in: viewport)
        #expect(abs(kept.x - point.x) < 1e-6 && abs(kept.y - point.y) < 1e-6, "\(kept)")
    }

    @Test("a new HUD frames a resting level again: an instance at rest, with no flight; during a flight to it, the flight goes on to its new view")
    func layoutReframes() throws {
        let model = try model()
        model.show(.instance("atlas"))
        let before = model.camera
        model.layoutChanged(compact: true)
        #expect(model.flight == nil)
        // Its fit depends on the HUD's insets.
        #expect(model.camera != before)
        #expect(model.rests(at: try #require(model.view(of: .instance("atlas")))))
        #expect(model.restingLevel() == .instance("atlas"))

        let flying = try self.model()
        flying.fly(to: .instance("atlas"))
        let first = try #require(flying.flight)
        flying.layoutChanged(compact: true)
        let resent = try #require(flying.flight)
        #expect(resent.id != first.id && resent.path.style == first.path.style)
        #expect(resent.path.to == flying.camera && flying.camera != first.path.to)
        #expect(flying.rests(at: try #require(flying.view(of: .instance("atlas")))))
        #expect(flying.restingLevel() == .instance("atlas"))
    }

    @Test("a world that shrinks brings the camera inside; during a drag, only at the drop, gliding")
    func worldReclamps() throws {
        let world = try Fixtures.world()
        var smaller = world
        let index = WorldIndex(world)
        smaller.instances.removeAll { $0.id == "borealis" }
        smaller.hosts.removeAll { $0.instanceID == "borealis" }
        smaller.connections.removeAll { index.instanceID(of: $0) == "borealis" }
        smaller.alerts.removeAll { alert in
            switch alert.subject {
            case .instance(let id): id == "borealis"
            case .app(let id): id.hasPrefix("borealis/")
            case .device: false
            }
        }

        // Panned to the bottom limit, under borealis.
        let model = WorldModel(world: world)
        model.viewportChanged(to: viewport)
        model.panChanged(CGSize(width: 0, height: -60000))
        model.panEnded(CGSize(width: 0, height: -60000), predicted: CGSize(width: 0, height: -60000))
        let bottom = model.camera
        model.update(world: smaller)
        #expect(model.camera != bottom)
        #expect(model.flight == nil)
        #expect(model.bounds.clamped(model.camera) == model.camera)
        #expect(abs(model.bounds.parallax(for: model.camera).dy - 1) < 1e-9)

        // The same while a repo of atlas is held: the camera waits for the
        // drop, then glides inside.
        let held = WorldModel(world: world)
        held.viewportChanged(to: viewport)
        held.panChanged(CGSize(width: 0, height: -60000))
        held.panEnded(CGSize(width: 0, height: -60000), predicted: CGSize(width: 0, height: -60000))
        let point = CGPoint(x: 700, y: 300)
        #expect(held.beginMove(.group("atlas/home"), at: point))
        held.update(world: smaller)
        #expect(held.camera == bottom)
        held.endMove(.group("atlas/home"))
        #expect(held.flight?.path.style == .glide)
        #expect(held.camera == held.bounds.clamped(bottom))
        #expect(held.camera != bottom)
    }

    /// Takes atlas's home repo by its title and moves it `distance` world
    /// units right, still held.
    func dragHome(_ model: WorldModel, by distance: CGFloat) throws {
        let header = try #require(model.geometry.groups["atlas/home"]).header.origin
        let grab = model.camera.screen(header, in: viewport)
        let point = CGPoint(x: grab.x + 10, y: grab.y + 5)
        #expect(model.beginMove(.group("atlas/home"), at: point))
        model.move(.group("atlas/home"), to: CGPoint(x: point.x + distance * model.camera.scale, y: point.y))
    }

    @Test("a change of HUD alone brings the camera inside the limits it gives: at a pan limit, and at the zoom-out limit")
    func layoutReclamps() throws {
        let model = try model()
        let up = CGSize(width: 0, height: 60000)
        model.panChanged(up)
        model.panEnded(up, predicted: up)
        let top = model.camera
        #expect(abs(model.bounds.parallax(for: top).dy + 1) < 1e-9)
        model.layoutChanged(compact: true)
        #expect(model.camera != top)
        #expect(model.bounds.clamped(model.camera) == model.camera)
        #expect(abs(model.bounds.parallax(for: model.camera).dy + 1) < 1e-9)

        let out = try self.model()
        out.magnifyChanged(0.01, at: CGPoint(x: 720, y: 450))
        out.magnifyEnded()
        let least = out.camera.scale
        out.layoutChanged(compact: false, short: true)
        #expect(out.bounds.minScale > least)
        #expect(out.camera.scale == out.bounds.minScale)
        #expect(out.bounds.clamped(out.camera) == out.camera)
    }

    @Test("putting the arrangement back, which shrinks the world, brings the camera inside")
    func resetReclamps() throws {
        let model = try model()
        let before = model.geometry.bounds
        try dragHome(model, by: 6000)
        model.endMove(.group("atlas/home"))
        #expect(model.geometry.bounds.maxX > before.maxX + 1000, "the drop grew the world")
        let left = CGSize(width: -60000, height: 0)
        model.panChanged(left)
        model.panEnded(left, predicted: left)
        let right = model.camera
        #expect(abs(model.bounds.parallax(for: right).dx - 1) < 1e-9)
        model.resetArrangement()
        #expect(model.geometry.bounds == before)
        #expect(model.camera != right)
        #expect(model.bounds.clamped(model.camera) == model.camera)
        #expect(abs(model.bounds.parallax(for: model.camera).dx - 1) < 1e-9)
    }

    @Test("a pinch that puts a held repo back, which shrinks the world, zooms from the camera brought inside")
    func pinchCancellingDragReclamps() throws {
        let model = try model()
        model.viewportFrame = CGRect(origin: .zero, size: viewport)
        try dragHome(model, by: 6000)
        for _ in 0..<300 {
            _ = model.scrolled(by: CGSize(width: -500, height: 0), at: CGPoint(x: 700, y: 450), precise: true, zoom: false)
        }
        let grown = model.camera
        let p = CGPoint(x: 300, y: 450)
        model.magnifyChanged(1, at: p)
        let first = model.camera
        #expect(first != grown)
        #expect(model.bounds.clamped(first) == first)
        model.magnifyChanged(1.5, at: p)
        #expect(model.camera == model.bounds.zoomed(first, by: 1.5, keeping: p))
        model.magnifyEnded()
    }

    @Test("a flight ends a drag where it stands")
    func flightEndsDrag() throws {
        let model = try model()
        let point = CGPoint(x: 700, y: 300)
        // A row up, above atlas's first row, where nothing stands: a drop
        // the map keeps.
        #expect(model.beginMove(.group("atlas/home"), at: point))
        model.move(.group("atlas/home"), to: CGPoint(x: point.x, y: point.y - model.metrics.pitch.height * model.camera.scale))
        let dropped = model.position(of: .group("atlas/home"))
        #expect(dropped == Arrangement.Cell(col: 0, row: -1))
        model.fly(to: .world)
        model.move(.group("atlas/home"), to: CGPoint(x: point.x + 400, y: point.y + 400))
        #expect(model.position(of: .group("atlas/home")) == dropped)
    }
}

/// FarCast's menu on the map as `WorldModel` keeps it (the spec's §14.7 to
/// §14.9): opening and closing, the camera's reach while it is open, the
/// cards' and the sheet's cameras, every way it closes, and a refresh. The
/// cards' pages' heights are `FarCastSheetTests`', and each card is its page
/// under its 32-point title bar there as here, so the numbers are the same
/// in both.
@Suite("FarCast's menu on the map")
struct FarCastMenuTests {
    static let mac = CGSize(width: 1440, height: 900)
    static let phone = CGSize(width: 393, height: 852)
    static let shrike = "borealis/farcast-system/shrike"

    /// The cards' pages' heights, in layout points, title bar not included:
    /// borealis's as the approved mockup measured them, atlas's
    /// illustrative (`FarCastSheetTests`). A card is its page under its
    /// 32-point title bar (`card`).
    static let heights: [String: CGFloat] = [
        "atlas/farcast-system/technocore": 183, "atlas/farcast-system/datasphere": 231,
        "atlas/farcast-system/fatline": 164, "atlas/farcast-system/shrike": 137,
        "borealis/farcast-system/technocore": 220, "borealis/farcast-system/datasphere": 260,
        "borealis/farcast-system/fatline": 180, "borealis/farcast-system/shrike": 160,
    ]

    /// borealis's pages 200 points taller each, so its sheet hangs past its
    /// wall's foot with Shrike's card wholly past the world's, where a
    /// camera framing that card lies outside the world's bounds: with the
    /// fixture's pages, under the sheet's 44-unit title band and 20-unit
    /// gaps, Shrike's card ends only 16 units past the wall's foot.
    static var hanging: [String: CGFloat] {
        var hanging = heights
        for role in ["technocore", "datasphere", "fatline", "shrike"] { hanging["borealis/farcast-system/\(role)", default: 0] += 200 }
        return hanging
    }

    /// Pages 1000 points tall, far taller than any card's, for atlas's
    /// four cards: its sheet hangs over borealis.
    static var tall: [String: CGFloat] {
        var tall = heights
        for role in ["technocore", "datasphere", "fatline", "shrike"] { tall["atlas/farcast-system/\(role)"] = 1000 }
        return tall
    }

    /// The height of the card whose page is `page` tall: the page under the
    /// card's 32-point title bar.
    static func card(_ page: CGFloat) -> CGFloat {
        FarCastSheet.cardTitleBar + page
    }

    static func model(
        _ viewport: CGSize = mac, compact: Bool = false, heights: [String: CGFloat] = heights, world: World? = nil
    ) throws -> WorldModel {
        let model = WorldModel(world: try world ?? Fixtures.world())
        model.measureCard = { app, _ in Self.card(heights[app.id] ?? 200) }
        model.layoutChanged(compact: compact)
        model.viewportChanged(to: viewport)
        model.viewportFrame = CGRect(origin: .zero, size: viewport)
        return model
    }

    /// borealis's menu open, the camera on its Shrike card, which hangs
    /// past the world's foot where the model's pages are `hanging`.
    static func onShrike(_ model: WorldModel) throws -> Camera {
        model.toggleFarCast("borealis")
        model.show(.card(shrike))
        let camera = model.camera
        try #require(model.bounds.clamped(camera) != camera, "the card is inside the world's limits")
        try #require(model.reach.clamped(camera) == camera)
        return camera
    }

    @Test("the button toggles, and another instance's opens it and closes the first")
    func toggling() throws {
        let model = try Self.model()
        #expect(model.farcastSurface == nil && model.farcastSheet == nil)
        model.toggleFarCast("atlas")
        #expect(model.farcastSurface == WorldModel.FarCastOpen(instance: "atlas", target: nil, viaAlert: false))
        #expect(model.farcastSheet?.instance == "atlas")
        #expect(Set(model.farcastCards.keys) == Set(SystemGlance.order))
        // The fixture's sheet (§14.2): one column, the cards the map's panel
        // width wide, which is the window's, and 20 a side; a 44-unit title
        // band, each card its page under its 32-point title bar, 20 between
        // two and 20 under the last: in this 1440 × 900 window atlas 1480 ×
        // (44 + 4 × 32 + 715 + 60 + 20) = 1480 × 967, borealis 1480 × (44 +
        // 128 + 820 + 80) = 1480 × 1072, to the last bits of numbers its
        // wall's place leaves.
        func size(_ instance: String) -> Bool {
            guard let frame = model.farcastSheet?.frame else { return false }
            let pages = ["technocore", "datasphere", "fatline", "shrike"].reduce(0) { $0 + (Self.heights["\(instance)/farcast-system/\($1)"] ?? 0) }
            let expected = CGSize(width: model.metrics.panel.width + 2 * 20, height: 44 + 4 * 32 + pages + 3 * 20 + 20)
            return abs(frame.width - expected.width) < 1e-9 && abs(frame.height - expected.height) < 1e-9
        }
        #expect(model.metrics.panel.width == Self.mac.width && model.metrics.panel.width + 40 == 1480)
        #expect(size("atlas"))
        model.toggleFarCast("borealis")
        #expect(model.farcastSurface?.instance == "borealis")
        #expect(model.farcastSheet?.instance == "borealis")
        #expect(size("borealis"))
        model.toggleFarCast("borealis")
        #expect(model.farcastSurface == nil && model.farcastSheet == nil && model.farcastCards.isEmpty)
    }

    @Test("opening flies to the sheet's view, which it then rests at; closing leaves the camera where it was; a close made below the world's foot glides back inside the world")
    func cameraStays() throws {
        let model = try Self.model(heights: Self.hanging)
        model.show(.instance("atlas"))
        let atlas = model.camera
        model.toggleFarCast("atlas")
        let opening = try #require(model.flight)
        #expect(opening.path.to == model.view(of: .farcast("atlas")) && model.camera == opening.path.to)
        #expect(model.restingLevel() == .farcast("atlas"))
        // Back at the instance, the menu still open: a close leaves the
        // camera there.
        model.show(.instance("atlas"))
        #expect(model.camera == atlas && model.farcastSurface?.instance == "atlas")
        model.toggleFarCast("atlas")
        #expect(model.camera == atlas && model.flight == nil)

        let onCard = try Self.onShrike(model)
        model.closeFarCast()
        let flight = try #require(model.flight)
        #expect(flight.path.style == .glide)
        #expect(flight.path.to == model.bounds.clamped(onCard))
        #expect(model.camera == model.bounds.clamped(onCard))
    }

    @Test("it stays open through a pan, a pinch, a scroll, a zoom step and the minimap, its card still targeted by its alert, and none of them pulls a camera on a hanging card back into the world")
    func staysOpen() throws {
        let model = try Self.model(heights: Self.hanging)
        let centre = CGPoint(x: Self.mac.width / 2, y: Self.mac.height / 2)
        let targeted = WorldModel.FarCastOpen(instance: "borealis", target: .monitor, viaAlert: true)
        model.openFarCast("borealis", at: .monitor, viaAlert: true)
        model.show(.card(Self.shrike))
        try #require(model.bounds.clamped(model.camera) != model.camera, "the card is inside the world's limits")
        try #require(model.farcastSurface == targeted)
        let lifted = try #require(model.liftedLines), outlined = model.liftedApps
        let card = try #require(model.frame(of: .card(Self.shrike)))
        let outside = { (camera: Camera) in model.bounds.clamped(camera) != camera }
        let moves: [(String, () -> Void)] = [
            ("pan", {
                model.panChanged(CGSize(width: 30, height: -20))
                model.panEnded(CGSize(width: 30, height: -20), predicted: CGSize(width: 30, height: -20))
            }),
            // The card's view here is one to one, the closest the camera
            // goes, so the pinch and the wheel zoom out.
            ("pinch", {
                model.magnifyChanged(0.8, at: centre)
                model.magnifyEnded()
            }),
            ("scroll", { _ = model.scrolled(by: CGSize(width: 0, height: -10), at: centre, precise: true, zoom: false) }),
            ("wheel", { _ = model.scrolled(by: CGSize(width: 0, height: -2), at: centre, precise: false, zoom: true) }),
            ("minimap", { model.look(at: CGPoint(x: card.midX, y: card.midY), animated: false) }),
        ]
        for (name, move) in moves {
            model.show(.card(Self.shrike))
            let shown = model.camera
            move()
            #expect(model.camera != shown, "\(name) moved nothing")
            #expect(model.farcastSurface == targeted, "\(name)")
            #expect(model.liftedLines == lifted && model.liftedApps == outlined, "\(name)")
            #expect(outside(model.camera), "\(name): \(model.camera)")
            #expect(model.reach.clamped(model.camera) == model.camera, "\(name)")
        }
        // A zoom step, the double tap on the ground among them, flies to a
        // goal still past the world's foot. At the card's view, one to one,
        // the closest the camera goes, the double tap moves nothing; from
        // half as close, on the same point, it flies back to one to one.
        model.show(.card(Self.shrike))
        let shown = model.camera
        #expect(shown.scale == Camera.scales.upperBound)
        model.zoomStep(2, at: model.camera.screen(CGPoint(x: card.midX, y: card.midY), in: Self.mac))
        #expect(model.flight == nil && model.camera == shown)
        try RenderHarness.put(model, at: shown.center, scale: shown.scale / 2)
        model.zoomStep(2, at: model.camera.screen(CGPoint(x: card.midX, y: card.midY), in: Self.mac))
        let goal = try #require(model.flight).path.to
        #expect(goal.scale == Camera.scales.upperBound)
        #expect(outside(goal))
        #expect(model.reach.clamped(goal) == goal)
        #expect(model.farcastSurface == targeted)
        #expect(model.liftedLines == lifted && model.liftedApps == outlined)
    }

    @Test("with the sheet open and the camera panned by hand onto DataSphere's card, a new window keeps the sheet's own point under the viewport's centre, as the sheet is drawn there, hung and at its depth, within half a point")
    func viewportKeepsTheSheetPoint() throws {
        let model = try Self.model()
        let datasphere = "borealis/farcast-system/datasphere"
        model.toggleFarCast("borealis")
        model.show(.card(datasphere))
        // Across, far enough that the sheet stands well off the free area's
        // middle, where its depth moves it most for its travel; down, so
        // the card, framed under the top HUD, has its middle 30 points over
        // the viewport's.
        let framed = try FarCastDepthTests.drawnCard(model, .storage, at: model.camera)
        let pan = CGSize(width: 450, height: Self.mac.height / 2 - framed.midY - 30)
        model.panChanged(pan)
        model.panEnded(pan, predicted: pan)
        #expect(model.restingLevel() == nil)
        let before = model.camera
        let point = try #require(model.farcastSheetPoint(under: CGPoint(x: Self.mac.width / 2, y: Self.mac.height / 2), at: before))
        #expect(try #require(model.frame(of: .card(datasphere))).contains(point))
        let frame = try #require(model.farcastSheet).frame
        let share = CGPoint(x: (point.x - frame.minX) / frame.width, y: (point.y - frame.minY) / frame.height)
        let screen = CGSize(width: 1000, height: 700)
        model.viewportChanged(to: screen)
        model.viewportFrame = CGRect(origin: .zero, size: screen)
        // The map and the sheet are laid out at the new size, the cards
        // 1000 wide and as tall as before (this model's heights do not
        // change with the width): the sheet's point at the same share of
        // the sheet, still on DataSphere's card.
        let sheet = try #require(model.farcastSheet).frame
        #expect(sheet.width == 1040 && abs(sheet.height - frame.height) < 1e-9, "\(sheet)")
        let kept = CGPoint(x: sheet.minX + share.x * sheet.width, y: sheet.minY + share.y * sheet.height)
        #expect(try #require(model.frame(of: .card(datasphere))).contains(kept))
        let middle = CGPoint(x: screen.width / 2, y: screen.height / 2)
        let drawn = try #require(model.drawn(sheetPoint: kept, at: model.camera))
        #expect(hypot(drawn.x - middle.x, drawn.y - middle.y) <= 0.5, "\(drawn), not \(middle)")
        #expect(model.camera.scale == before.scale)
        #expect(model.reach.clamped(model.camera) == model.camera)
        // The sheet moves at its depth by where it lies in the free area:
        // the point kept under the centre as the map puts it would leave
        // the sheet's point, as drawn, elsewhere.
        let mapKept = try #require(model.drawn(sheetPoint: kept, at: Camera(center: kept, scale: before.scale)))
        #expect(hypot(mapKept.x - middle.x, mapKept.y - middle.y) > 0.5, "\(mapKept)")
    }

    @Test("it closes on Esc first, with the camera unchanged; on F; on a tap on the ground; on focusing an app; on flying to an instance or the world")
    func closing() throws {
        let model = try Self.model()
        model.show(.instance("atlas"))
        let atlas = model.camera
        model.toggleFarCast("atlas")
        // Opening flies to the sheet; back at the instance, the menu open,
        // Esc closes it there.
        model.show(.instance("atlas"))
        model.escape()
        #expect(model.farcastSurface == nil)
        #expect(model.camera == atlas && model.flight == nil)

        model.toggleFarCast("atlas")
        #expect(model.currentInstanceID == "atlas")
        model.toggleFarCast(try #require(model.currentInstanceID))
        #expect(model.farcastSurface == nil)

        model.toggleFarCast("atlas")
        model.focus = "atlas/home/notes"
        model.tapGround()
        #expect(model.farcastSurface == nil && model.focus == nil)

        model.toggleFarCast("atlas")
        model.focus(on: "atlas/home/notes")
        #expect(model.farcastSurface == nil && model.focus == "atlas/home/notes")

        for target in [WorldModel.Target.instance("borealis"), .world, .group("atlas/home"), .device("pixel-phone")] {
            model.toggleFarCast("atlas")
            model.fly(to: target)
            #expect(model.farcastSurface == nil, "\(target)")
        }
        // Shown, not flown: the first frame and the tests' own cameras.
        model.toggleFarCast("atlas")
        model.show(.world)
        #expect(model.farcastSurface?.instance == "atlas")
        // To a card or the sheet: it stays.
        model.fly(to: .farcast("atlas"))
        model.fly(to: .card("atlas/farcast-system/fatline"))
        #expect(model.farcastSurface?.instance == "atlas")
    }

    @Test("a tapped card is framed full at one to one, the map's panel width wide, centred across, its top 8 points under the top HUD's foot, or lower, its instance's header row's top 12 under that foot, where the row would stand partly on screen above that: TechnoCore's, lowered, on a Mac 1440 × 900, in the smallest Mac window and on an iPhone 393 × 852; a very tall one on the iPhone by the same rule, the rest of it below")
    func framingCards() throws {
        // No HUD is laid out here, so the top HUD's foot is the free area's
        // top: 84 on the Mac, 64 on the iPhone (`WorldModel.topHUDFoot`).
        for (screen, compact, foot) in [(Self.mac, false, CGFloat(84)), (WorldScreen.minimumWindow, false, 84), (Self.phone, true, 64)] {
            let model = try Self.model(screen, compact: compact)
            model.toggleFarCast("atlas")
            model.frameCard(.kernel)
            #expect(model.farcastSurface == WorldModel.FarCastOpen(instance: "atlas", target: .kernel, viaAlert: false))
            #expect(model.flight != nil)
            #expect(model.topHUDFoot == foot, "\(screen)")
            // As it is drawn: hung from its button, at its depth.
            let drawn = try FarCastDepthTests.drawnCard(model, .kernel, at: model.camera)
            #expect(model.camera.scale == 1, "\(screen): \(model.camera.scale)")
            #expect(PanelLevel.card(scale: model.camera.scale, drawnWidth: drawn.width, screenWidth: screen.width) == .full, "\(screen)")
            #expect(abs(drawn.width - model.metrics.panel.width) < 1e-6, "\(screen): \(drawn)")
            #expect(abs(drawn.midX - screen.width / 2) <= 0.5, "\(screen): \(drawn)")
            // Placed with its top 8 under the foot, the card has its header
            // row's foot 52 points over it (the title band's 44 and the
            // hang's 8) with the sheet's depth left out: 40 or 20 points
            // down, on screen. So the camera is lowered until the row's top
            // as drawn is 12 under the foot, and the card is drawn where
            // that camera draws it.
            let rule = try HUDClearanceTests.cardRule(model, .kernel, foot: foot)
            #expect(rule.row == .lowered, "\(screen)")
            let row = try #require(model.farcastHeaderRow(at: model.camera))
            #expect(abs(row.lowerBound - (foot + WorldModel.hudClearance)) <= 0.5, "\(screen): \(row)")
            #expect(NameKnockoutTests.same(drawn, try FarCastDepthTests.drawnCard(model, .kernel, at: rule.camera)) && drawn.minY > foot + WorldModel.cardClearance, "\(screen): \(drawn)")
        }
        // A page 2400 points tall, far taller than any card's, makes a
        // card 2432 units tall, its 32-point title bar over it: framed by
        // the same rule, at one to one. Placed with its top 8 points under
        // the compact HUD's top, 64, it has its header row's foot 52 over
        // it with the sheet's depth left out, at 20 points, on screen, as
        // over a card of any height: so it is lowered until the row's top
        // as drawn is 12 under the foot, the card under the row, the rest
        // of it below the screen, for the operator to pan down to.
        var long = Self.heights
        long["atlas/farcast-system/technocore"] = 2400
        let model = try Self.model(Self.phone, compact: true, heights: long)
        model.toggleFarCast("atlas")
        model.frameCard(.kernel)
        let card = try #require(model.frame(of: .card("atlas/farcast-system/technocore")))
        #expect(card.height == 2432)
        let drawn = try FarCastDepthTests.drawnCard(model, .kernel, at: model.camera)
        #expect(model.camera.scale == 1)
        let rule = try HUDClearanceTests.cardRule(model, .kernel, foot: 64)
        #expect(NameKnockoutTests.same(drawn, try FarCastDepthTests.drawnCard(model, .kernel, at: rule.camera)) && abs(drawn.midX - Self.phone.width / 2) <= 0.5, "\(rule.row): \(drawn)")
        let row = try #require(model.farcastHeaderRow(at: model.camera))
        #expect(rule.row == .lowered && abs(row.lowerBound - (64 + WorldModel.hudClearance)) <= 0.5 && drawn.minY > row.upperBound, "\(rule.row): the row \(row), the card \(drawn)")
        #expect(drawn.maxY > Self.phone.height)
    }

    @Test("F toggles the menu of the instance in view, and over a hanging sheet closes that one")
    func fKey() throws {
        // Tall pages, so atlas's sheet hangs over borealis.
        let model = try Self.model(heights: Self.tall)
        model.show(.instance("atlas"))
        let atlas = model.camera
        model.toggleFarCast(try #require(model.currentInstanceID))
        #expect(model.farcastSurface?.instance == "atlas")
        // Opening flies to the sheet; back at the instance, its sheet
        // still open, F closes it there.
        #expect(model.flight?.path.to == model.view(of: .farcast("atlas")))
        model.show(.instance("atlas"))
        model.toggleFarCast(try #require(model.currentInstanceID))
        #expect(model.farcastSurface == nil)
        #expect(model.camera == atlas)

        model.toggleFarCast("atlas")
        let sheet = try #require(model.farcastSheet).frame
        // A point on atlas's sheet that borealis is nearest to.
        let over = try #require(stride(from: sheet.maxY - 10, to: sheet.minY, by: -40).lazy
            .map { CGPoint(x: sheet.midX, y: $0) }
            .first { model.geometry.instance(nearest: $0) == "borealis" })
        model.look(at: over, animated: false)
        #expect(model.camera.center == over)
        #expect(model.currentInstanceID == "atlas")
        model.toggleFarCast(try #require(model.currentInstanceID))
        #expect(model.farcastSurface == nil)
        #expect(model.currentInstanceID == "borealis")
    }

    @Test("the reach: a camera on borealis's Shrike card is inside the reach and outside the world's bounds, and the wallpaper moves by the world's bounds, not the reach, so opening moves it not")
    func reach() throws {
        let model = try Self.model(heights: Self.hanging)
        let bounds = model.bounds
        #expect(model.reach == bounds)
        let onCard = try Self.onShrike(model)
        #expect(model.reach != bounds)
        #expect(model.reach.world == model.geometry.bounds.union(try #require(model.farcastSheet).frame))
        #expect(model.bounds == bounds)
        // What the wallpaper is given (`WorldViewport`), with the sheet
        // open, is what the world's bounds give, where the reach would give
        // another parallax: the sheet hangs past the world's foot.
        let motion = model.wallpaperMotion(at: onCard)
        #expect(motion.parallax == bounds.parallax(for: onCard) && motion.depth == bounds.depth(for: onCard))
        #expect(model.reach.parallax(for: onCard) != bounds.parallax(for: onCard))
        #expect(model.reach.clamped(onCard) == onCard && bounds.clamped(onCard) != onCard)
        model.closeFarCast()
        #expect(model.reach == bounds)
    }

    @Test("a refresh keeps the target by role and lays the sheet out again; an instance gone closes it")
    func refresh() throws {
        let world = try Fixtures.world()
        let model = WorldModel(world: world)
        var measured: [String] = []
        var extra: CGFloat = 0
        model.measureCard = { app, _ in
            measured.append(app.id)
            return Self.card((Self.heights[app.id] ?? 200) + extra)
        }
        model.viewportChanged(to: Self.mac)
        model.openFarCast("borealis", at: .storage, viaAlert: true)
        #expect(model.farcastSurface == WorldModel.FarCastOpen(instance: "borealis", target: .storage, viaAlert: true))
        #expect(measured.count == 4)
        let before = try #require(model.farcastSheet)
        // Measured once while open: retargeting a card, or opening the same
        // sheet again, measures nothing again.
        model.frameCard(.monitor)
        model.openFarCast("borealis", at: .storage, viaAlert: true)
        #expect(measured.count == 4)

        // A refresh that changes the content lays it out again under a
        // still camera.
        extra = 100
        var next = world
        next.alerts.reverse()
        let camera = model.camera
        model.update(world: next)
        #expect(model.camera == camera)
        #expect(measured.count == 8)
        #expect(model.farcastSurface == WorldModel.FarCastOpen(instance: "borealis", target: .storage, viaAlert: true))
        let after = try #require(model.farcastSheet)
        #expect(after.frame.height > before.frame.height)
        #expect(after.frame.minY == before.frame.minY)

        next.instances.removeAll { $0.id == "borealis" }
        next.connections.removeAll { model.index.instanceID(of: $0) == "borealis" }
        next.alerts.removeAll { alert in
            switch alert.subject {
            case .app(let id): id.hasPrefix("borealis/")
            case .instance(let id): id == "borealis"
            case .device: false
            }
        }
        next.hosts.removeAll { $0.instanceID == "borealis" }
        model.update(world: next)
        #expect(model.index.instances["borealis"] == nil)
        #expect(model.farcastSurface == nil && model.farcastSheet == nil)
    }

    @Test("a card's height is measured once a measure, its width and its sides: opening the open sheet again measures nothing; on a new window, the size quiet before it, each card is measured once at its width at the end of the change's turn, and the sheet takes those heights, its cards that wide; back at a width measured before, nothing is measured; at a change during a live resize, nothing is measured, and the sheet takes the height each card last had, its cards that wide; a change of the side safe areas measures each card once with them, and one of the top or the foot alone nothing")
    func measures() async throws {
        let model = WorldModel(world: try Fixtures.world())
        let clock = WorldModelTests.Clock()
        model.now = { clock.time }
        var measured: [(id: String, measure: WorldModel.CardMeasure)] = []
        // Narrower, taller: a tenth of what the card is narrower than 1440.
        model.measureCard = { app, measure in
            measured.append((app.id, measure))
            return Self.card(Self.heights[app.id] ?? 200) + (1440 - measure.width) / 10
        }
        model.viewportChanged(to: Self.mac)
        model.toggleFarCast("atlas")
        // The cards are the window's width.
        let mac = WorldModel.CardMeasure(width: Self.mac.width, leading: 0, trailing: 0)
        #expect(measured.count == 4 && measured.allSatisfy { $0.measure == mac } && Set(measured.map(\.id)).count == 4)
        let wide = try #require(model.farcastSheet)
        model.openFarCast("atlas", at: .storage, viaAlert: false)
        model.openFarCast("atlas", at: .kernel, viaAlert: false)
        #expect(measured.count == 4)

        // A phone on its side, a second after the last change: measured at
        // the end of the change's turn.
        measured.removeAll()
        clock.time += .seconds(1)
        model.viewportChanged(to: CGSize(width: 874, height: 402))
        #expect(measured.isEmpty)
        await model.cardSettle?.value
        let turned = WorldModel.CardMeasure(width: 874, leading: 0, trailing: 0)
        #expect(measured.count == 4 && measured.allSatisfy { $0.measure == turned } && Set(measured.map(\.id)).count == 4, "\(measured)")
        let narrow = try #require(model.farcastSheet)
        #expect(narrow.cardWidth == 874)
        for role in FarCastSheet.order {
            let id = try #require(model.farcastCards[role]?.appID)
            #expect(narrow.cards[role]?.height == Self.card(Self.heights[id] ?? 200) + (1440 - 874) / 10, "\(role)")
            #expect(narrow.cards[role]?.width == 874, "\(role)")
        }

        measured.removeAll()
        clock.time += .seconds(1)
        model.viewportChanged(to: Self.mac)
        await model.cardSettle?.value
        #expect(measured.isEmpty)
        #expect(model.farcastSheet?.cards == wide.cards)

        // A change 10 ms after the last, during a live resize: nothing is
        // measured, and the cards, 1000 wide, are as tall as they last
        // were, at 1440, though measured last at 874.
        clock.time += .milliseconds(10)
        model.viewportChanged(to: CGSize(width: 1000, height: 700))
        #expect(measured.isEmpty)
        let unmeasured = try #require(model.farcastSheet)
        #expect(unmeasured.cardWidth == 1000)
        for role in FarCastSheet.order {
            #expect(unmeasured.cards[role]?.width == 1000 && unmeasured.cards[role]?.height == wide.cards[role]?.height, "\(role)")
        }
        clock.time += .milliseconds(10)
        model.viewportChanged(to: Self.mac)
        #expect(measured.isEmpty && model.farcastSheet?.cards == wide.cards)

        let island = EdgeInsets(top: 0, leading: 62, bottom: 21, trailing: 62)
        model.safeArea = island
        let padded = WorldModel.CardMeasure(width: Self.mac.width, leading: 62, trailing: 62)
        #expect(measured.count == 4 && measured.allSatisfy { $0.measure == padded } && Set(measured.map(\.id)).count == 4, "\(measured)")
        #expect(model.cardSides == EdgeInsets(top: 0, leading: 62, bottom: 0, trailing: 62))
        measured.removeAll()
        model.safeArea = EdgeInsets(top: 24, leading: 62, bottom: 0, trailing: 62)
        #expect(measured.isEmpty)
        // A close forgets them.
        model.closeFarCast()
        model.toggleFarCast("atlas")
        #expect(measured.count == 4 && measured.allSatisfy { $0.measure == padded })
    }

    @Test("a refresh that grows the open sheet over the camera's centre puts the camera over its instance, and one that shrinks it off puts it over the instance below, the camera still")
    func refreshUnderTheCamera() throws {
        // With tall pages atlas's sheet hangs over borealis.
        let tall = Self.tall
        let probe = try Self.model(heights: tall)
        probe.toggleFarCast("atlas")
        let grown = try #require(probe.farcastSheet).frame

        let world = try Fixtures.world()
        let model = try Self.model(world: world)
        var heights = Self.heights
        model.measureCard = { app, _ in Self.card(heights[app.id] ?? 200) }
        model.toggleFarCast("atlas")
        let sheet = try #require(model.farcastSheet).frame
        // Just below the sheet's foot, over borealis, where the grown sheet
        // will lie.
        let below = try #require(stride(from: sheet.maxY + 10, to: grown.maxY, by: 40).lazy
            .map { CGPoint(x: sheet.midX, y: $0) }
            .first { model.geometry.instance(nearest: $0) == "borealis" })
        model.show(.instance("borealis"))
        model.look(at: below, animated: false)
        try #require(model.camera.center == below)
        #expect(model.currentInstanceID == "borealis")
        let camera = model.camera

        heights = tall
        model.update(world: world)
        #expect(try #require(model.farcastSheet).frame == grown)
        #expect(model.camera == camera)
        #expect(model.currentInstanceID == "atlas")

        heights = Self.heights
        model.update(world: world)
        #expect(try #require(model.farcastSheet).frame == sheet)
        #expect(model.camera == camera)
        #expect(model.currentInstanceID == "borealis")
    }

    @Test("a hovered card a refresh keeps stays hovered; one a refresh takes off the sheet lifts nothing more")
    func hoverAcrossARefresh() throws {
        let world = try Fixtures.world()
        let model = try Self.model(world: world)
        model.toggleFarCast("borealis")
        model.hoveredCard = .monitor
        model.update(world: world)
        #expect(model.hoveredCard == .monitor)

        // borealis's Shrike gone, and its watch on FatLine with it.
        var next = world
        let shrike = Self.shrike
        let instance = try #require(next.instances.firstIndex { $0.id == "borealis" })
        let group = try #require(next.instances[instance].groups.firstIndex { $0.isSystem })
        next.instances[instance].groups[group].apps.removeAll { $0.id == shrike }
        next.connections.removeAll { $0.from == .app(shrike) || $0.to == .app(shrike) }
        try next.validate()
        model.update(world: next)
        #expect(model.farcastSurface?.instance == "borealis")
        #expect(model.farcastCards[.monitor] == nil)
        #expect(model.hoveredCard == nil)
        #expect(model.liftedLines == [])
    }

    @Test("each targeting asks for VoiceOver's focus, though the role is the one targeted before: another instance's card in that role, or the same card again; the button and a FarCast row ask for none")
    func focusRequests() throws {
        let model = try Self.model()
        var asked = model.farcastFocusRequests
        func expectAsked(_ times: Int, _ comment: Comment) {
            #expect(model.farcastFocusRequests == asked + times, comment)
            asked = model.farcastFocusRequests
        }
        // The button targets nothing.
        model.toggleFarCast("atlas")
        expectAsked(0, "the button")
        // ⌘K's atlas DataSphere row, then the sealed alert: borealis's
        // DataSphere card, the same role.
        let row = try #require(model.search("datasphere").first { $0.target == .card("atlas/farcast-system/datasphere") })
        model.go(to: row)
        #expect(model.farcastSurface == WorldModel.FarCastOpen(instance: "atlas", target: .storage, viaAlert: false))
        expectAsked(1, "⌘K's row")
        let sealed = try #require(model.alerts.first { $0.id == "sealed-borealis" })
        model.open(sealed)
        #expect(model.farcastSurface == WorldModel.FarCastOpen(instance: "borealis", target: .storage, viaAlert: true))
        expectAsked(1, "the sealed alert, after atlas's DataSphere card")
        // The same card again, the sheet unchanged.
        model.open(sealed)
        expectAsked(1, "the sealed alert again")
        model.go(to: row)
        model.go(to: row)
        expectAsked(2, "the same row twice")
        // The button's menu, and a tap on a card, twice.
        model.openFarCast("borealis", at: .storage, viaAlert: false)
        expectAsked(1, "the button's menu")
        model.frameCard(.storage)
        model.frameCard(.storage)
        expectAsked(2, "a tap on the same card twice")
        // A FarCast row frames the sheet, and the button closes and opens
        // it: nothing is targeted.
        let menu = try #require(model.search("").first { $0.target == .farcast("atlas") })
        model.go(to: menu)
        model.toggleFarCast("atlas")
        model.toggleFarCast("atlas")
        expectAsked(0, "a FarCast row and the button")
    }

    @Test("a drag lays the open sheet out again as its wall moves, from the heights measured once; a close during a drag leaves the glide back inside to the drop")
    func dragging() throws {
        let model = try Self.model()
        var measured = 0
        model.measureCard = { app, _ in
            measured += 1
            return Self.card(Self.heights[app.id] ?? 200)
        }
        model.toggleFarCast("atlas")
        #expect(measured == 4)
        // The sheet's right edge is the content's, its top the header row's
        // foot (§14.2).
        func onItsWall(_ comment: Comment) throws {
            let wall = try #require(model.geometry.territories["atlas"]).frame
            let sheet = try #require(model.farcastSheet).frame
            #expect(sheet.maxX == wall.maxX - model.metrics.territoryInset.side, comment)
            #expect(sheet.minY == wall.minY + model.metrics.territoryInset.top, comment)
        }
        try onItsWall("open")
        let before = try #require(model.geometry.territories["atlas"]).frame
        let header = try #require(model.geometry.groups["atlas/dev"]).header.origin
        let grab = model.camera.screen(header, in: Self.mac)
        let point = CGPoint(x: grab.x + 10, y: grab.y + 5)
        #expect(model.beginMove(.group("atlas/dev"), at: point))
        var widest = before.maxX
        for step in 1...3 {
            model.move(.group("atlas/dev"), to: CGPoint(x: point.x + CGFloat(step) * 1000 * model.camera.scale, y: point.y))
            widest = max(widest, try #require(model.geometry.territories["atlas"]).frame.maxX)
            try onItsWall("move \(step)")
        }
        #expect(widest > before.maxX, "the drag did not widen atlas's wall")
        model.endMove(.group("atlas/dev"))
        try onItsWall("dropped")
        #expect(measured == 4)

        // Closed during a drag, on a card hanging past the world's foot: the
        // camera stays until the drop, which glides it inside.
        let held = try Self.model(heights: Self.hanging)
        let onCard = try Self.onShrike(held)
        let lab = try #require(held.geometry.groups["borealis/lab"]).header.origin
        #expect(held.beginMove(.group("borealis/lab"), at: held.camera.screen(lab, in: Self.mac)))
        held.closeFarCast()
        #expect(held.farcastSurface == nil)
        #expect(held.flight == nil && held.camera == onCard)
        held.endMove(.group("borealis/lab"))
        let glide = try #require(held.flight)
        #expect(glide.path.style == .glide)
        #expect(glide.path.to == held.bounds.clamped(onCard))
        #expect(held.camera == held.bounds.clamped(onCard))
    }

    @Test("opening changes no geometry and no route")
    func noGeometry() throws {
        let model = try Self.model()
        let geometry = model.geometry, routes = model.routes, arrangement = model.arrangement
        for instance in ["atlas", "borealis"] {
            model.toggleFarCast(instance)
            #expect(model.geometry == geometry && model.routes == routes && model.arrangement == arrangement, "\(instance)")
        }
        model.closeFarCast()
        #expect(model.geometry == geometry && model.routes == routes)
    }

    @Test("the title row frames the sheet: fitted, header row and all, into the measured free area less 24 points each way, no closer than 0.6, never farther out than 0.4, where its cards are full; centred in the free area where it fits its height there, otherwise its header row's top 24 points under the free area's top")
    func titleRow() throws {
        // borealis's sheet, the window's width and 40 more by 1072 units,
        // under its header band, 0.34u tall. No HUD is laid out here, so the
        // measured free area runs from 8 under the free area's top to 8 over
        // the viewport's foot, the insets' sides across (`hudFree`). On a
        // large display, 2600 × (1072 + 489.6), it fits at more than 0.6 and
        // is held there; on the Mac, 1480 × (1072 + 306), at (800 − 48) /
        // 1378, about 0.546; on an iPhone 393 × 852, 433 × (1072 + 133.6),
        // at (772 − 48) / 1205.6, about 0.6005, across at (377 − 48) / 433,
        // so held at 0.6, where it fits the free area wholly, its height
        // with 0.6 points to spare.
        let cases: [(CGSize, Bool, ClosedRange<CGFloat>)] = [
            (CGSize(width: 2560, height: 1440), false, 0.6...0.6), (Self.mac, false, 0.545...0.547), (Self.phone, true, 0.6...0.6),
        ]
        for (screen, compact, scale) in cases {
            let model = try Self.model(screen, compact: compact)
            model.toggleFarCast("borealis")
            model.fly(to: .farcast("borealis"))
            #expect(model.farcastSurface?.instance == "borealis")
            #expect(scale.contains(model.camera.scale), "\(screen): \(model.camera.scale)")
            let sheet = try #require(model.farcastSheet)
            // The header row and the sheet hung under it, as drawn, centred
            // in the measured free area (`FarCastDepthTests` holds it so).
            let (row, drawn) = try FarCastDepthTests.drawnSheet(model, at: model.camera)
            let free = model.hudFree
            #expect(row.minY >= free.minY + 24 - 0.5 && drawn.maxY <= free.maxY - 24 + 0.5, "\(screen): \(row), \(drawn) in \(free)")
            #expect(abs(drawn.midX - free.midX) <= 0.5, "\(screen)")
            #expect(free.contains(row) && free.contains(drawn), "\(screen)")
            // Each card is drawn full there.
            for card in sheet.cards.values {
                #expect(PanelLevel.card(scale: model.camera.scale, drawnWidth: model.camera.screen(card, in: screen).width, screenWidth: screen.width) == .full, "\(screen)")
            }
        }

        // In the smallest Mac window, 707 × (1072 + 156.4), it fits only at
        // (360 − 48) / 1228.4, about 0.254: at 0.4 it is too tall for the
        // free area, 92 to 452,
        // so it is framed by its head, its header row's top 24 points under
        // the free area's top, 32 under the top HUD's foot.
        let small = WorldScreen.minimumWindow
        let mac = try Self.model(small)
        mac.toggleFarCast("borealis")
        mac.fly(to: .farcast("borealis"))
        let frame = try #require(mac.farcastSheet).frame
        let header = try #require(mac.geometry.territories["borealis"]).header
        let both = frame.union(CGRect(x: frame.minX, y: header.minY, width: frame.width, height: header.height))
        #expect(both.height * MapLevels.full > mac.hudFree.height - 48)
        #expect(mac.camera.scale == MapLevels.full)
        let (row, drawn) = try FarCastDepthTests.drawnSheet(mac, at: mac.camera)
        #expect(abs(row.minY - (mac.topHUDFoot + 32)) <= 0.5 && abs(drawn.midX - mac.hudFree.midX) <= 0.5, "\(row), \(drawn)")
        #expect(drawn.maxY > mac.hudFree.maxY)
    }

    @Test("⌘K opens the palette over the open sheet: presenting it keeps the sheet; Esc closes the palette first, then the sheet")
    func palette() throws {
        let model = try Self.model()
        model.toggleFarCast("atlas")
        model.isPalettePresented = true
        #expect(model.farcastSurface?.instance == "atlas")
        model.escape()
        #expect(!model.isPalettePresented)
        #expect(model.farcastSurface?.instance == "atlas")
        model.escape()
        #expect(model.farcastSurface == nil)
    }

    @Test("the sealed alert opens borealis's menu at DataSphere, by an alert, and flies to its card, leaving the focus as it was; Space walks the fixture: sealed, then the cost alert frames borealis and closes it, then forge is focused, then sealed again opens the menu with forge still focused")
    func fromAnAlert() throws {
        let sealed = WorldModel.FarCastOpen(instance: "borealis", target: .storage, viaAlert: true)
        let model = try Self.model()
        model.focus = "atlas/home/notes"
        let alert = try #require(model.alerts.first)
        #expect(alert.id == "sealed-borealis")
        model.open(alert)
        #expect(model.farcastSurface == sealed)
        #expect(model.focus == "atlas/home/notes")
        #expect(model.flight != nil)
        let card = try #require(model.fitted(.card("borealis/farcast-system/datasphere")))
        #expect(model.camera == model.reach.clamped(card))

        let walk = try Self.model()
        walk.openNextAlert()
        #expect(walk.farcastSurface == sealed && walk.focus == nil)
        walk.openNextAlert()
        #expect(walk.farcastSurface == nil && walk.focus == nil)
        #expect(walk.camera == walk.fitted(.instance("borealis")))
        walk.openNextAlert()
        #expect(walk.farcastSurface == nil && walk.focus == "atlas/dev/forge")
        walk.openNextAlert()
        #expect(walk.farcastSurface == sealed && walk.focus == "atlas/dev/forge")
    }

    @Test("an alert about an app, an instance or a device closes the menu as it flies")
    func alertsElsewhere() throws {
        var world = try Fixtures.world()
        world.alerts.append(WorldAlert(id: "key", kind: .keeper, severity: .warning, title: "pixel-phone: leaf expired", subject: .device("pixel-phone")))
        try world.validate()
        let model = try Self.model(world: world)
        for id in ["denied-forge", "cost-borealis", "key"] {
            model.toggleFarCast("borealis")
            model.open(try #require(model.alerts.first { $0.id == id }))
            #expect(model.farcastSurface == nil && model.farcastSheet == nil, "\(id)")
            #expect(model.flight != nil, "\(id)")
        }
    }

    @Test("focusing a component opens its card instead, and focus stays")
    func focusingAComponent() throws {
        let model = try Self.model()
        model.focus(on: "atlas/home/notes")
        model.focus(on: "atlas/farcast-system/fatline")
        #expect(model.focus == "atlas/home/notes")
        #expect(model.farcastSurface == WorldModel.FarCastOpen(instance: "atlas", target: .boundary, viaAlert: false))
        let card = try #require(model.fitted(.card("atlas/farcast-system/fatline")))
        #expect(model.camera == model.reach.clamped(card))
    }

    @Test("⌘K: empty, the instance in view first, its FarCast row and its applications, then the other instance's, cut to the palette's eight, each under its section's head; 'datasphere' and 'kernel' find their cards; choosing one opens its card; any other row closes the menu")
    func palettesRows() throws {
        let model = try Self.model()
        // Over borealis: its FarCast row and its two applications, then
        // atlas's FarCast row and its applications in the world's order,
        // cut at eight.
        model.show(.instance("borealis"))
        try #require(model.currentInstanceID == "borealis")
        let overBorealis = model.search("")
        #expect(overBorealis.map(\.target) == [
            .farcast("borealis"), .app("borealis/lab/wiki"), .app("borealis/lab/renderer"),
            .farcast("atlas"), .app("atlas/home/notes"), .app("atlas/home/photos"), .app("atlas/dev/forge"), .app("atlas/shop/web"),
        ])
        #expect(overBorealis.map(\.section) == Array(repeating: "In view: borealis", count: 3) + Array(repeating: "atlas", count: 5))
        // Over atlas: its FarCast row and its six applications, then
        // borealis's FarCast row.
        model.show(.instance("atlas"))
        try #require(model.currentInstanceID == "atlas")
        let empty = model.search("")
        #expect(empty.count == WorldModel.paletteRows)
        #expect(empty.map(\.target) == [
            .farcast("atlas"), .app("atlas/home/notes"), .app("atlas/home/photos"), .app("atlas/dev/forge"),
            .app("atlas/shop/web"), .app("atlas/shop/api"), .app("atlas/shop/worker"), .farcast("borealis"),
        ])
        #expect(empty.map(\.section) == Array(repeating: "In view: atlas", count: 7) + ["borealis"])
        #expect(empty.allSatisfy { $0.alertID == nil })
        let menus = [empty[0], empty[7]]
        #expect(menus.map(\.title) == ["FarCast", "FarCast"])
        #expect(menus.map(\.detail) == ["atlas · 4 of 4 running", "borealis · storage sealed"])
        #expect(menus.allSatisfy { $0.symbol == "gearshape.2.fill" })

        let storage = model.search("datasphere")
        #expect(storage.map(\.target) == [.card("atlas/farcast-system/datasphere"), .card("borealis/farcast-system/datasphere")])
        #expect(storage.map(\.title) == ["DataSphere", "DataSphere"])
        #expect(storage.last?.detail == "borealis · FarCast · storage and keys · storage sealed")
        #expect(storage.allSatisfy { $0.symbol == "cylinder.split.1x2" })
        #expect(model.search("kernel").map(\.target) == [.card("atlas/farcast-system/technocore"), .card("borealis/farcast-system/technocore")])
        // Typed, no more than the palette draws either: "farcast" finds two
        // FarCast rows and eight cards.
        #expect(model.search("farcast").count == WorldModel.paletteRows)

        // Rows found by a query have no sections.
        #expect(storage.allSatisfy { $0.section.isEmpty })

        model.isPalettePresented = true
        model.go(to: try #require(storage.last))
        #expect(!model.isPalettePresented)
        #expect(model.farcastSurface == WorldModel.FarCastOpen(instance: "borealis", target: .storage, viaAlert: false))
        model.go(to: try #require(menus.first))
        #expect(model.farcastSurface == WorldModel.FarCastOpen(instance: "atlas", target: nil, viaAlert: false))
        #expect(model.camera == model.reach.clamped(try #require(model.fitted(.farcast("atlas")))))
        model.go(to: try #require(model.search("photos").first))
        #expect(model.farcastSurface == nil && model.focus == "atlas/home/photos")
        model.go(to: try #require(menus.last))
        model.go(to: try #require(model.search("atlas").first { $0.target == .instance("atlas") }))
        #expect(model.farcastSurface == nil)
    }

    @Test("a card's lines are lifted and the rest dimmed while it is targeted; TechnoCore lifts none and outlines its stopped apps; on close the focus's emphasis is back")
    func liftedLines() throws {
        let model = try Self.model()
        model.focus = "atlas/home/notes"
        #expect(model.liftedLines == nil && model.liftedApps.isEmpty)
        model.toggleFarCast("borealis")
        // Open, with no card targeted: every line as it is.
        #expect(model.liftedLines == [])
        let glance = try #require(model.glances["borealis"])
        let borealis = model.world.connections.filter { model.index.instanceID(of: $0) == "borealis" }

        model.frameCard(.boundary)
        let lifted = try #require(model.liftedLines)
        #expect(lifted == Set(borealis.filter { [.tunnel, .keeper, .egress].contains($0.kind) }.map(\.id)))
        #expect(!lifted.isEmpty)
        for connection in model.world.connections {
            #expect(Emphasis(connection, lifting: lifted) == (lifted.contains(connection.id) ? .lifted : .dimmed), "\(connection.id)")
        }
        #expect(model.liftedApps.isEmpty)
        // A hovered card lifts its own lines over the targeted card's.
        model.hoveredCard = .storage
        #expect(model.liftedLines == glance.lifted(.storage).lines)
        #expect(model.liftedLines == Set(borealis.filter { $0.kind == .keeper }.map(\.id)))
        model.hoveredCard = nil

        model.frameCard(.kernel)
        #expect(model.liftedLines == [])
        #expect(model.liftedApps == ["borealis/lab/renderer"])
        for connection in model.world.connections {
            #expect(Emphasis(connection, lifting: []) == .normal)
        }

        model.closeFarCast()
        #expect(model.liftedLines == nil && model.liftedApps.isEmpty)
        #expect(model.focus == "atlas/home/notes")
    }

    @Test("a link closes the menu and focuses its app, or frames its device; a link that names neither does nothing")
    func links() throws {
        let model = try Self.model()
        model.toggleFarCast("atlas")
        let storage = try #require(model.farcastCards[.storage])
        let notes = try #require(storage.links.first { $0.name == "notes" })
        #expect(model.follow(notes.url))
        #expect(model.farcastSurface == nil && model.farcastSheet == nil)
        #expect(model.focus == "atlas/home/notes")
        #expect(model.camera == model.reach.clamped(try #require(model.fitted(.app("atlas/home/notes")))))

        model.toggleFarCast("atlas")
        let keeper = try #require(storage.links.first { $0.name == "ubuntu-vm" })
        #expect(model.follow(keeper.url))
        #expect(model.farcastSurface == nil && model.farcastSheet == nil)
        #expect(model.camera == model.reach.clamped(try #require(model.fitted(.device("ubuntu-vm")))))

        // Not a link a note makes, or one to nothing in the world: the menu
        // stays open and the camera where it is.
        model.toggleFarCast("atlas")
        let camera = model.camera
        for text in ["https://example.test/atlas", "farsight://host/github.com", "farsight://app/atlas/home/gone", "farsight://device/gone"] {
            #expect(!model.follow(try #require(URL(string: text))), "\(text)")
        }
        #expect(model.farcastSurface?.instance == "atlas" && model.camera == camera)
    }

    @Test("the strip's FarCast chip toggles the menu of the instance in view, tinted by its worst problem and in focus blue while open, and the strip lists no FarCast group")
    func strip() throws {
        let model = try Self.model()
        let palette = Palette.standard
        model.show(.instance("borealis"))
        #expect(model.currentInstanceID == "borealis")
        #expect(AppStrip.groups(model).map(\.id) == ["borealis/lab"])
        let borealis = try #require(model.glances["borealis"])
        #expect(AppStrip.farcastTint(borealis, isOpen: false, palette: palette) == palette.critical.opacity(0.4))
        AppStrip.toggleFarCast(model)
        #expect(model.farcastSurface == WorldModel.FarCastOpen(instance: "borealis", target: nil, viaAlert: false))
        // It flies to the sheet, as the header's button does.
        #expect(model.flight?.path.to == model.view(of: .farcast("borealis")))
        #expect(AppStrip.farcastTint(borealis, isOpen: true, palette: palette) == palette.focus.opacity(0.55))
        AppStrip.toggleFarCast(model)
        #expect(model.farcastSurface == nil)

        model.show(.instance("atlas"))
        #expect(model.currentInstanceID == "atlas")
        let groups = try #require(model.world.instances.first { $0.id == "atlas" }).groups
        #expect(AppStrip.groups(model).map(\.id) == groups.filter { !$0.isSystem }.map(\.id))
        #expect(groups.contains(where: \.isSystem) && !AppStrip.groups(model).contains(where: \.isSystem))
        // atlas's FarCast has no problem ranked 1 to 5: no tint.
        let atlas = try #require(model.glances["atlas"])
        #expect(AppStrip.farcastTint(atlas, isOpen: false, palette: palette) == nil)
        AppStrip.toggleFarCast(model)
        #expect(model.farcastSurface?.instance == "atlas")

        // The strip is drawn only in the regular layout: never in the
        // compact or the short one, whatever room their regions leave.
        model.hudRegions["legend"] = CGRect(x: 16, y: 683, width: 358, height: 201)
        model.hudRegions["minimap"] = CGRect(x: 1174, y: 704, width: 250, height: 180)
        #expect(model.stripShown)
        model.layoutChanged(compact: true)
        #expect(!model.stripShown)
        model.layoutChanged(compact: true, short: true)
        #expect(!model.stripShown)
        model.layoutChanged(compact: false)
        #expect(model.stripShown)
    }

    @Test("an app wholly under the open sheet is not live")
    func underTheSheet() throws {
        // An app's panel stands a group's side inset, 0.06u, in from its
        // group's frame, and the sheet reaches 20 units past its cards. At
        // the reference size that inset is 44.4, so no app lies wholly
        // under a sheet; on an upright phone, 402 × 874, it is 24.1, and an
        // app at its group's right end does, in its height too: 874 points
        // from 0.14u (56.3) under the sheet's top, under the sheet's 967.
        let phone = CGSize(width: 402, height: 874)
        let model = try Self.model(phone, compact: true)
        model.toggleFarCast("atlas")
        let sheet = try #require(model.farcastSheet).frame
        model.closeFarCast()
        let under = try #require(model.geometry.apps.keys.sorted().first { id in
            guard let app = model.index.apps[id], app.state == .running, !app.isIllustrative,
                  let rect = model.geometry.apps[id] else { return false }
            return sheet.contains(rect)
        }, "no running app wholly under atlas's sheet")
        model.show(.app(under))
        #expect(model.liveApps(at: model.camera).contains(under))
        // Opening flies to the sheet; the app shown again, the menu open
        // (a camera shown never closes it).
        model.toggleFarCast("atlas")
        model.show(.app(under))
        #expect(model.farcastSurface?.instance == "atlas")
        #expect(!model.liveApps(at: model.camera).contains(under))
        model.closeFarCast()
        #expect(model.liveApps(at: model.camera).contains(under))
    }
}
