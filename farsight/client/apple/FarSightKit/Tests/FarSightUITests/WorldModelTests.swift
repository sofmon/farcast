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

    @Test("focusing an app flies to it and lifts it")
    func focusing() throws {
        let model = try model()
        model.focus(on: "atlas/home/photos")
        #expect(model.focus == "atlas/home/photos")
        #expect(model.flight != nil)
        let panel = model.camera.screen(model.geometry.apps["atlas/home/photos"]!, in: viewport)
        #expect(CGRect(origin: .zero, size: viewport).contains(panel))
        #expect(model.liveApps(at: model.camera).contains("atlas/home/photos"))
        #expect(model.currentInstanceID == "atlas")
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
        let screen = CGSize(width: 1920, height: 1200)
        let model = WorldModel(world: world)
        model.viewportChanged(to: screen)
        model.focus(on: "solo/web/site")
        #expect(!model.showsWhole(.group("solo/web")))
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

    /// Two instances: one of 40 one-app repos, too tall for the smallest
    /// Mac window to show whole even as far out as the camera goes, and one
    /// of a single repo.
    static func tallWorld() -> World {
        let groups = (0..<40).map { i in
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

    @Test("on a 4K display, where a repo's view and its instance's are drawn at the same scale, the closest a fit draws, Esc still goes from the app to its repo, then to its instance, then to the whole world, and stays there")
    func escapingAtOneScale() throws {
        let screen = CGSize(width: 3840, height: 2160)
        let model = WorldModel(world: try Fixtures.world())
        model.viewportChanged(to: screen)
        let repo = try #require(model.fitted(.group("borealis/lab")))
        let instance = try #require(model.fitted(.instance("borealis")))
        #expect(repo.scale == CameraBounds.fitMaxScale && instance.scale == repo.scale && instance != repo)
        model.focus(on: "borealis/lab/wiki")
        var goals: [Camera] = []
        for _ in 0..<3 {
            model.escape()
            goals.append(model.camera)
            if goals.count == 1 { #expect(!model.showsWhole(.instance("borealis")), "the repo's view shows its whole instance") }
        }
        #expect(goals == [repo, instance, model.fitted(.world)])
        model.escape()
        #expect(model.camera == model.fitted(.world))
    }

    @Test("on a 4K display, a wheel notch in and back out at a repo's view leaves the camera a hair farther out, still at the repo, and Esc goes on to the instance drawn at the repo's scale")
    func escapingAfterAWheelNotch() throws {
        let screen = CGSize(width: 3840, height: 2160)
        let model = WorldModel(world: try Fixtures.world())
        model.viewportFrame = CGRect(origin: .zero, size: screen)
        model.viewportChanged(to: screen)
        model.show(.group("borealis/lab"))
        let repo = model.camera
        let point = CGPoint(x: 1920, y: 1047)
        #expect(model.scrolled(by: CGSize(width: 0, height: 0.3), at: point, precise: false, zoom: true))
        #expect(model.scrolled(by: CGSize(width: 0, height: -0.3), at: point, precise: false, zoom: true))
        #expect(model.camera.scale < repo.scale && model.rests(at: repo), "\(model.camera), from \(repo)")
        let instance = try #require(model.view(of: .instance("borealis")))
        #expect(instance.scale == repo.scale && !model.showsWhole(.instance("borealis")))
        model.escape()
        #expect(model.camera == instance)
    }

    @Test("on a 4K display, at a repo whose view and its instance's share a scale, whether Esc flew there or the repo was shown, Esc goes on to the instance after the repo's view moved under the still camera: by a new HUD, a drop in the repo, a live read adding an app to it")
    func escapingAfterTheLevelMoved() throws {
        let screen = CGSize(width: 3840, height: 2160)
        let cases: [(change: String, world: World, app: String, instance: String)] = [
            ("HUD", try Fixtures.world(), "borealis/lab/wiki", "borealis"),
            ("drop", try Fixtures.world(), "borealis/lab/wiki", "borealis"),
            ("live read", Self.generated(1), "i2/g0/a0", "i2"),
        ]
        for (change, world, app, instance) in cases {
            for byEsc in [true, false] {
                let model = WorldModel(world: world)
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
                    model.layoutChanged(compact: false, short: true)
                case "drop":
                    // Taking hold of an app stops a flight where it has got
                    // to, so this drag waits for Esc's flight to land.
                    if byEsc { model.show(.group(repo)) }
                    let point = CGPoint(x: screen.width / 2, y: screen.height / 2)
                    #expect(model.beginMove(.app(app), at: point))
                    model.move(.app(app), to: CGPoint(x: point.x + Metrics.snap * model.camera.scale, y: point.y))
                    model.endMove(.app(app))
                default:
                    var grown = world
                    let i = try #require(grown.instances.firstIndex { $0.id == instance })
                    let g = try #require(grown.instances[i].groups.firstIndex { $0.id == repo })
                    grown.instances[i].groups[g].apps.append(Application(id: "\(repo)/new", name: "new", role: "an app", state: .running))
                    model.update(world: grown)
                }
                let view = try #require(model.view(of: .instance(instance)))
                #expect(model.camera == landed && model.camera != model.view(of: .group(repo)), "\(change)")
                #expect(!model.showsWhole(.instance(instance)) && view.scale == landed.scale, "\(change)")
                model.escape()
                #expect(model.camera == view, "\(change), by Esc \(byEsc): Esc went to \(model.camera), not the instance's view \(view)")
            }
        }
    }

    @Test("in generated worlds on every screen, Esc at a repo goes on up from it after the repo's view moved under the still camera, by a new HUD, a drop in the repo or a live read adding an app to it: in order, skipping only a level the view it leaves shows whole, and zooming in only to frame the whole world")
    func escapingClimbsAfterTheLevelMoved() throws {
        var failures: [String] = []
        // The cases where the instance's view is drawn at the camera's scale
        // and the repo's view does not show it whole: those a rule for a
        // camera at no level gets wrong.
        var atOneScale = 0
        for seed in UInt64(1)...40 {
            let world = Self.generated(seed)
            for (screen, compact, short) in Self.escapeScreens {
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
                                // The drag waits for Esc's flight to land.
                                model.show(.group(group.id))
                                let point = CGPoint(x: screen.width / 2, y: screen.height / 2)
                                guard model.beginMove(.app(last), at: point) else { continue }
                                model.move(.app(last), to: CGPoint(x: point.x + Metrics.snap * model.camera.scale, y: point.y))
                                model.endMove(.app(last))
                            default:
                                var grown = world
                                let i = try #require(grown.instances.firstIndex { $0.id == instance.id })
                                let g = try #require(grown.instances[i].groups.firstIndex { $0.id == group.id })
                                grown.instances[i].groups[g].apps.append(Application(id: "\(group.id)/new", name: "new", role: "an app", state: .running))
                                model.update(world: grown)
                            }
                            // A camera the change moved is at no level.
                            guard model.camera == landed else { continue }
                            if model.view(of: .instance(instance.id))?.scale == landed.scale, !model.showsWhole(.instance(instance.id)) {
                                atOneScale += 1
                            }
                            var climbed = 0, presses = 0
                            func fail(_ why: String) { failures.append("seed \(seed) in \(screen) after a \(change) at \(group.id), press \(presses): \(why)") }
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
        #expect(failures.isEmpty, "\(failures.count): \(failures.prefix(6))")
        #expect(atOneScale > 20, "\(atOneScale) cases at one scale")
    }

    @Test("on a 4K display, panned by hand off a repo's view, Esc goes by the rule for a camera at no level: not to the instance drawn at the camera's scale, but on to the whole world")
    func escapingAfterAPanAtOneScale() throws {
        let screen = CGSize(width: 3840, height: 2160)
        let model = WorldModel(world: try Fixtures.world())
        model.viewportFrame = CGRect(origin: .zero, size: screen)
        model.viewportChanged(to: screen)
        model.focus(on: "borealis/lab/wiki")
        model.escape()
        model.show(.group("borealis/lab"))
        #expect(model.scrolled(by: CGSize(width: 40, height: 0), at: CGPoint(x: 1920, y: 1080), precise: true, zoom: false))
        #expect(model.showsWhole(.group("borealis/lab")) && !model.showsWhole(.instance("borealis")))
        #expect(model.view(of: .instance("borealis"))?.scale == model.camera.scale)
        model.escape()
        #expect(model.camera == model.view(of: .world))
    }

    @Test("with an app focused and the camera pinched in past the app's view, Esc goes out to its repo, not back to the app")
    func escapingFromCloserThanTheApp() throws {
        let model = try model()
        model.focus(on: "atlas/home/photos")
        model.show(.app("atlas/home/photos"))
        let app = model.camera
        model.magnifyChanged(4, at: CGPoint(x: 720, y: 450))
        model.magnifyEnded()
        #expect(model.camera.scale > app.scale && !model.showsWhole(.app("atlas/home/photos")))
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

    @Test("on a viewport of 200 by 150 points, where views are drawn as far out as the camera goes and brought inside its limits, Esc from an app goes where the ladder says")
    func escapingOnATinyViewport() throws {
        let screen = CGSize(width: 200, height: 150)
        for (world, app, expected) in [
            // The app's view and its repo's are drawn at the same scale.
            (try Fixtures.world(), "atlas/dev/forge", WorldModel.Target.group("atlas/dev")),
            (try Fixtures.world(), "atlas/farcast-system/shrike", .group("atlas/farcast-system")),
            // The app's view is its repo's: Esc goes on past both.
            (Self.tallWorld(), "big/g0/a", .instance("big")),
        ] {
            let model = WorldModel(world: world)
            model.layoutChanged(compact: true, short: true)
            model.viewportChanged(to: screen)
            model.focus(on: app)
            model.show(.app(app))
            #expect(model.escapeLevel() == expected, "\(app)")
        }
    }

    @Test("Esc during a drag ends it first: a drop that is refused puts the repo back, and Esc goes where it would from the map as it stays")
    func escapingDuringADrag() throws {
        let screen = CGSize(width: 3840, height: 2160)
        let model = WorldModel(world: try Fixtures.world())
        model.viewportChanged(to: screen)
        model.show(.group("borealis/lab"))
        let start = model.position(of: .group("atlas/home"))
        let point = CGPoint(x: 1920, y: 1080)
        #expect(model.beginMove(.group("atlas/home"), at: point))
        // Down into borealis: the drop is refused.
        model.move(.group("atlas/home"), to: CGPoint(x: point.x, y: point.y + 4800 * model.camera.scale))
        #expect(model.arrangement.hasConflicts(for: model.world))
        model.escape()
        #expect(model.position(of: .group("atlas/home")) == start)
        #expect(model.camera == model.view(of: .instance("borealis")))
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

    @Test("alerts come critical first, and Space walks through them")
    func alerts() throws {
        let model = try model()
        #expect(model.alerts.map(\.severity) == [.critical, .warning, .warning])
        model.openNextAlert()
        #expect(model.focus == model.alerts[0].subject.appID)
        model.openNextAlert()
        model.openNextAlert()
        model.openNextAlert()
        #expect(model.focus == model.alerts[0].subject.appID)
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
        let scale = model.camera.scale
        // Take home by its header and drag it 300 world units right.
        let grab = model.camera.screen(model.geometry.groups["atlas/home"]!.header.origin, in: viewport)
        let point = CGPoint(x: grab.x + 10, y: grab.y + 5)
        #expect(model.beginMove(.group("atlas/home"), at: point))
        model.move(.group("atlas/home"), to: CGPoint(x: point.x + 100 * scale, y: point.y))
        model.move(.group("atlas/home"), to: CGPoint(x: point.x + 300 * scale, y: point.y))
        model.endMove(.group("atlas/home"))
        let after = model.geometry.apps["atlas/home/notes"]!
        #expect(abs(after.minX - before.minX - 300) <= Metrics.snap)
        #expect(after.minY == before.minY)

        let reopened = WorldModel(world: world, store: store)
        #expect(reopened.geometry.apps["atlas/home/notes"] == after)
        reopened.resetArrangement()
        #expect(reopened.geometry.apps["atlas/home/notes"] == before)
        #expect(WorldModel(world: world, store: store).geometry.apps["atlas/home/notes"] == before)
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

    @Test("the palette finds apps, repos and instances by any word")
    func searching() throws {
        let model = try model()
        #expect(model.search("pho").map(\.title) == ["photos"])
        #expect(model.search("borealis wiki").map(\.title) == ["wiki"])
        #expect(model.search("forge").contains { $0.target == .group("atlas/dev") })
        #expect(model.search("").allSatisfy { if case .app = $0.target { true } else { false } })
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

    @Test("a drop that would put one instance in another's rows is refused")
    func refusedDrop() throws {
        let model = try model()
        let before = model.arrangement
        let point = CGPoint(x: 700, y: 300)
        #expect(model.beginMove(.group("atlas/home"), at: point))
        // Far down, into borealis.
        model.move(.group("atlas/home"), to: CGPoint(x: point.x, y: point.y + 4800 * model.camera.scale))
        #expect(model.arrangement.hasConflicts(for: model.world))
        model.endMove(.group("atlas/home"))
        #expect(model.arrangement == before)
    }

    @Test("a dragged item stays under the pointer while the camera zooms")
    func moveUnderZoom() throws {
        let model = try model()
        let point = CGPoint(x: 700, y: 300)
        #expect(model.beginMove(.group("atlas/home"), at: point))
        let held = model.camera.world(point, in: viewport)
        let origin = model.position(of: .group("atlas/home"))
        _ = model.scrolled(by: CGSize(width: 0, height: 20), at: CGPoint(x: 100, y: 100), precise: false, zoom: true)
        model.move(.group("atlas/home"), to: point)
        let now = model.camera.world(point, in: viewport)
        let moved = model.position(of: .group("atlas/home"))
        #expect(abs((moved.x - origin.x) - (now.x - held.x)) <= Metrics.snap)
        #expect(abs((moved.y - origin.y) - (now.y - held.y)) <= Metrics.snap)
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
        let model = WorldModel(world: try Fixtures.world())
        model.layoutChanged(compact: true)
        let phone = CGSize(width: 390, height: 844)
        model.viewportChanged(to: phone)
        model.show(.app("atlas/home/photos"))
        model.focus = "atlas/home/photos"
        let drawn = model.camera.screen(model.geometry.apps["atlas/home/photos"]!, in: phone)
        #expect(drawn.width >= model.fullPanelWidth)
        #expect(model.liveApps(at: model.camera).contains("atlas/home/photos"))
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

    @Test("only web tiles are budgeted: FarCast's surfaces and sketches never take a live slot")
    func budgetIsForTiles() throws {
        let model = try model()
        model.show(.instance("atlas"))
        model.show(.group("atlas/farcast-system"))
        let live = model.liveApps(at: model.camera)
        #expect(live.allSatisfy { !$0.contains("farcast-system") && !$0.contains("/shop/") })
        model.show(.app("atlas/home/notes"))
        #expect(model.liveApps(at: model.camera).contains("atlas/home/notes"))
    }

    @Test("a saved layout full of conflicts loads without any")
    func conflictingSaveLoadsClean() throws {
        let suite = "farsight.tests.\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let world = try Fixtures.world()
        var bad = Arrangement.standard(for: world)
        bad.appOffsets["atlas/home/photos"] = bad.appOffsets["atlas/home/notes"]
        bad.groupOrigins["atlas/dev"] = bad.groupOrigins["atlas/home"]
        for group in world.instances[1].groups { bad.groupOrigins[group.id]?.y -= 3000 }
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
        let point = CGPoint(x: 700, y: 300)
        #expect(a.beginMove(.app("atlas/home/photos"), at: point))
        a.move(.app("atlas/home/photos"), to: CGPoint(x: point.x + 40, y: point.y))
        a.endMove(.app("atlas/home/photos"))
        #expect(b.beginMove(.app("borealis/lab/wiki"), at: point))
        b.move(.app("borealis/lab/wiki"), to: CGPoint(x: point.x, y: point.y + 40))
        b.endMove(.app("borealis/lab/wiki"))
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
            targets += model.index.groups.keys.map { .group($0) }
            targets += model.index.apps.keys.map { .app($0) }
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

    @Test("a smaller window brings the camera inside its new limits; a larger one raises the zoom-out limit; a camera inside does not move, and a pan goes on")
    func viewportReclamps() throws {
        let model = try model()
        model.panChanged(CGSize(width: -60000, height: 0))
        model.panEnded(CGSize(width: -60000, height: 0), predicted: CGSize(width: -60000, height: 0))
        let atLimit = model.camera
        #expect(abs(model.bounds.parallax(for: atLimit).dx - 1) < 1e-9)

        // Larger: the limits widen, and the camera, inside, stays.
        model.viewportChanged(to: CGSize(width: 1600, height: 1000))
        #expect(model.camera == atLimit)
        // Smaller: the limit comes in, and the camera with it, at once.
        model.viewportChanged(to: CGSize(width: 800, height: 600))
        #expect(model.camera != atLimit)
        #expect(model.flight == nil)
        #expect(model.bounds.clamped(model.camera) == model.camera)
        #expect(abs(model.bounds.parallax(for: model.camera).dx - 1) < 1e-9)

        // Zoomed out to the limit, then the window grows: the limit rises.
        model.magnifyChanged(0.01, at: CGPoint(x: 400, y: 300))
        model.magnifyEnded()
        let small = model.camera.scale
        model.viewportChanged(to: CGSize(width: 2880, height: 1800))
        #expect(model.camera.scale > small)
        #expect(model.camera.scale == model.bounds.minScale)

        // A pan under way when the window changes and the camera stays
        // inside is not cut into: it goes on from where it began.
        model.show(.world)
        let start = model.camera
        model.panChanged(CGSize(width: 10, height: 0))
        model.viewportChanged(to: CGSize(width: 2900, height: 1800))
        model.panChanged(CGSize(width: 20, height: 0))
        #expect(model.camera == start.panned(by: CGSize(width: 20, height: 0)))
    }

    @Test("a flight under way when the limits change is sent on to its goal brought inside")
    func flightReclamped() throws {
        let model = try model()
        let world = model.geometry.bounds
        model.look(at: CGPoint(x: world.maxX + 1e6, y: world.midY), animated: true)
        let goal = model.camera
        #expect(model.flight?.path.to == goal)
        model.viewportChanged(to: CGSize(width: 800, height: 600))
        #expect(model.camera != goal)
        #expect(model.flight?.path.to == model.camera)
        #expect(model.flight?.path.style == .glide)
        #expect(model.bounds.clamped(model.camera) == model.camera)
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
        #expect(model.beginMove(.group("atlas/home"), at: point))
        model.move(.group("atlas/home"), to: CGPoint(x: point.x + 30, y: point.y))
        let dropped = model.position(of: .group("atlas/home"))
        model.fly(to: .world)
        model.move(.group("atlas/home"), to: CGPoint(x: point.x + 400, y: point.y + 400))
        #expect(model.position(of: .group("atlas/home")) == dropped)
    }
}
