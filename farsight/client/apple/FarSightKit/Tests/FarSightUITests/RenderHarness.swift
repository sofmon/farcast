import Foundation
import ImageIO
import SwiftUI
import Testing
import UniformTypeIdentifiers
@testable import FarSightUI
import FarSightCore
import FarSightFixtures

/// Draws FarCast's button in its forms and folded, its cards at marker,
/// glance and full level, a card's page at one to one, its sheet on the
/// map, the tunnel's and the keepers' line ends at each IN gate, the
/// instances' header rows, what their disclosures open, a host card and a
/// group the reader may not read, at 2x, and writes them as PNGs to look
/// at: the visual check behind the header row, the sheet and the Connected
/// view's live states. Each live world is read from the CLI's own vectors
/// through the real adapter and the real feed.
///
/// It runs only with FARSIGHT_RENDERS set to a directory outside the
/// repository, which it writes into; nothing under `farsight/` may hold an
/// image. FARSIGHT_RENDER_DOCS may name a directory of world documents a
/// rehearsal printed (`reader-missing.json`), read in place of the vector
/// nearest to it. Offscreen drawing composites no Liquid Glass; these are
/// for layout and wording.
@Suite("Renders")
struct RenderHarness {
    nonisolated static let directory = ProcessInfo.processInfo.environment["FARSIGHT_RENDERS"]
    nonisolated static let documents = ProcessInfo.processInfo.environment["FARSIGHT_RENDER_DOCS"]
    static let viewport = CGSize(width: 1440, height: 900)

    @Test("FarCast's button, cards and sheet, the line ends at the IN gates, header rows, disclosures, a host card and groups, drawn to PNGs", .enabled(if: RenderHarness.directory != nil))
    func render() async throws {
        let out = URL(fileURLWithPath: try #require(Self.directory))
        try FileManager.default.createDirectory(at: out, withIntermediateDirectories: true)
        // FarCast's own wallpaper under the map, as the app draws it.
        let library = WallpaperLibrary(seed: 1, allowsFolders: false, hold: .zero)
        library.start()
        await library.settled()
        defer { library.stop() }

        // (1) Healthy, then (3) the same instance refused on its next read,
        // its snapshot kept: the feed does what the app does.
        let healthy = try await Self.feedWorld("atlas", read: .world(Self.vector("healthy")))
        // The read refused as a whole is a farcast of another schema: no
        // vector holds it, since the CLI never writes one.
        let refusal = ReadFailure(
            kind: .versionSkew,
            message: "farcast wrote schema 4 and this FarCast reads schema 3; build both from the same commit"
        )
        let refused = try await Self.feedWorld("atlas", read: .world(Self.vector("healthy")), then: .failure(refusal))
        // (2) No reader: spend, apps and policy not read, network read.
        let readerMissing: World
        if let documents = Self.documents {
            let data = try Data(contentsOf: URL(fileURLWithPath: documents).appending(path: "reader-missing.json"))
            readerMissing = try await Self.feedWorld("rehearsal", read: .world(CLIDocuments.world(data, asReadOf: "rehearsal").world))
        } else {
            readerMissing = try await Self.feedWorld("atlas", read: .world(Self.vector("reader_missing")))
        }
        let floor = try await Self.feedWorld("atlas", read: .world(Self.vector("at_floor")))
        let tunnelDown = try await Self.feedWorld("atlas", read: .world(Self.vector("tunnel_down")))
        let namespaceUnread = try await Self.feedWorld("atlas", read: .world(Self.vector("namespace_unread")))
        let sealed = try await Self.feedWorld("atlas", read: .world(Self.vector("sealed_replica")))
        let noKernel = try await Self.feedWorld("atlas", read: .world(Self.vector("no_kernel")))
        let fixture = try Fixtures.world()

        // The FarCast button: B1 to B4, closed and open, at the floor of
        // the chip's type size and at atlas framed; the badge where a form
        // draws one; and the header row folded.
        let buttons: [(String, World, String)] = [
            ("atlas", fixture, "atlas"), ("borealis", fixture, "borealis"), ("floor", floor, "atlas"),
            ("sealed-replica", sealed, "atlas"), ("tunnel-down", tunnelDown, "atlas"), ("no-kernel", noKernel, "atlas"),
        ]
        for (name, world, id) in buttons {
            let instance = try #require(world.instances.first { $0.id == id })
            try Self.write(Self.buttons(world, instance), to: out, "\(name)-button.png")
            try Self.write(Self.fold(world, instance), to: out, "\(name)-button-fold.png")
        }

        // Each card at marker, glance and full: the open sheet drawn alone
        // at 0.05, 0.15 and 0.4, the scale cards turn full at
        // (`MapLevels.full`); and each world's header row and what its
        // disclosure opens.
        let cards: [(String, World)] = [
            ("healthy", healthy), ("reader-missing", readerMissing), ("floor", floor), ("sealed-replica", sealed), ("tunnel-down", tunnelDown),
        ]
        for (name, world) in cards {
            let model = Self.model(world)
            model.toggleFarCast(try #require(world.instances.first).id)
            for (level, scale) in [("marker", 0.05), ("glance", 0.15), ("full", MapLevels.full)] as [(String, CGFloat)] {
                try Self.write(try Self.sheet(model, scale: scale), to: out, "\(name)-cards-\(level).png")
            }
        }
        for (name, world) in cards + [("refused", refused)] {
            let model = Self.model(world)
            try Self.write(Self.chip(model, width: Self.viewport.width), to: out, "\(name)-chip.png")
            try Self.write(Self.chip(model, width: 620), to: out, "\(name)-chip-narrow.png")
            if let instance = world.instances.first, !instance.problems.isEmpty || !instance.caveats.isEmpty {
                try Self.write(ReadDetailsContent(instance: instance).frame(width: 460), to: out, "\(name)-chip-details.png")
            }
        }

        // The farthest out a card is drawn full, on a phone on its side: the
        // scale cards turn full at (`MapLevels.full`).
        for (name, world) in [("reader-missing", readerMissing), ("floor", floor)] {
            let phone = WorldModel(world: world, store: nil)
            phone.layoutChanged(compact: true, short: true)
            phone.viewportChanged(to: CGSize(width: 667, height: 375))
            phone.toggleFarCast(try #require(world.instances.first).id)
            try Self.write(try Self.sheet(phone, scale: MapLevels.full), to: out, "\(name)-cards-phone.png")
        }

        // A full card at a scale of 1, its content at one to one, at each
        // width a card spans here: an upright iPhone 17 Pro's, the same
        // phone on its side within its island's 62 points a side, and a Mac
        // window's; at the floor, TechnoCore, the tallest page, and the
        // fixture's borealis DataSphere, sealed, with its banner.
        let fixtureModel = Self.model(fixture)
        let floorModel = Self.model(floor)
        let pages: [(String, WorldModel, String, SystemRole)] = [
            ("floor-technocore", floorModel, "atlas", .kernel), ("borealis-datasphere", fixtureModel, "borealis", .storage),
        ]
        for (name, model, instance, role) in pages {
            let component = try #require(SystemGlance(instanceID: instance, world: model.world, index: model.index).component(role))
            let id = try #require(component.appID)
            let app = try #require(model.index.apps[id])
            let summary = SystemSummary(app: app, model: model)
            for (width, sides) in FarCastCardTests.widths {
                let height = FarCastCard.height(app: app, model: model, palette: .standard, width: width, sides: sides)
                let size = CGSize(width: width, height: height)
                try Self.write(
                    FarCastCardFull(summary: summary, component: component, size: size, scale: 1, width: width, sides: sides)
                        .background(Palette.standard.panelBar).padding(12).background(Palette.standard.ground),
                    to: out, "\(name)-card-\(Int(width)).png"
                )
            }
        }

        // The sheet on the map: the fixture, atlas's menu open. At 0.05 in
        // the smallest Mac window, where the camera reaches it; at 0.149,
        // the operator's scale, and 0.4, full (`MapLevels.full`), in the
        // standard window.
        for (scale, window) in [(0.05, WorldScreen.minimumWindow), (0.149, Self.viewport), (MapLevels.full, Self.viewport)] as [(CGFloat, CGSize)] {
            let model = Self.model(fixture)
            model.viewportChanged(to: window)
            model.toggleFarCast("atlas")
            let sheet = try #require(model.farcastSheet).frame
            try Self.put(model, at: CGPoint(x: sheet.midX, y: sheet.midY), scale: scale)
            try Self.write(Self.map(model, library), to: out, "sheet-\(scale).png")
        }

        // The line ends: a close-up of each IN gate at 0.05, 0.149 and 0.4,
        // where the tunnel and the keeper arrive; and atlas's tunnel
        // refused at its gate (an edit), which crosses into the band and
        // stops with a cross.
        var refusing = fixture
        let e10 = try #require(refusing.connections.firstIndex { $0.id == "e10" })
        refusing.connections[e10].evidence = .denied
        for (name, world, instances) in [("ends", fixture, ["atlas", "borealis"]), ("ends-refused", refusing, ["atlas"])] {
            for instance in instances {
                for scale in [0.05, 0.149, 0.4] as [CGFloat] {
                    let model = Self.model(world)
                    model.viewportChanged(to: CGSize(width: 640, height: 400))
                    let territory = try #require(model.geometry.territories[instance])
                    let arriving = model.world.connections.filter { [.tunnel, .keeper].contains($0.kind) && model.index.instanceID(of: $0) == instance }
                    let ys = arriving.compactMap { model.geometry.plans[$0.id]?.crossing.y }
                    try #require(!ys.isEmpty, "nothing arrives at \(instance)'s IN gate")
                    try Self.put(model, at: CGPoint(x: territory.inGate.x, y: ys.reduce(0, +) / CGFloat(ys.count)), scale: scale)
                    try Self.write(Self.map(model, library), to: out, "\(name)-\(instance)-\(scale).png")
                }
            }
        }

        // (5) A declared host whose use was not read, and the boundary's
        // gate and line beside it.
        let down = Self.model(tunnelDown)
        let host = try #require(tunnelDown.hosts.first { $0.name == "sentry.io" })
        let hostCard = try #require(down.geometry.hosts[host.id])
        let size = CGSize(width: 640, height: 200)
        let camera = Camera.fitting(hostCard, in: size, margin: 20)
        try Self.write(
            OutsideLayer(model: down, camera: camera, viewport: size).frame(width: size.width, height: size.height).background(Palette.standard.ground),
            to: out, "tunnel-down-host-card.png"
        )
        // (6) A group the reader may not read, beside one it read: the
        // frames and headers as the map draws them.
        let unread = Self.model(namespaceUnread)
        let groups = ["atlas/lab", "atlas/shop"].compactMap { unread.geometry.groups[$0] }
        try #require(groups.count == 2)
        let both = groups.reduce(CGRect.null) { $0.union($1.frame) }
        let area = CGSize(width: 1100, height: 420)
        let view = Camera.fitting(both, in: area, margin: 24)
        try Self.write(
            ZStack(alignment: .topLeading) {
                TerritoryLayer(geometry: unread.geometry, index: unread.index, camera: view, viewport: area)
                GateLabels(model: unread, camera: view, viewport: area, screen: CGRect(origin: .zero, size: area))
                ForEach(unread.groupOrder.filter { !$0.isSystem }) { group in
                    if let frame = unread.geometry.groups[group.id] {
                        GroupHeader(
                            group: group, rect: view.screen(frame.header, in: area), frame: view.screen(frame.frame, in: area),
                            scale: view.scale, model: unread
                        )
                    }
                }
            }
            .frame(width: area.width, height: area.height)
            .background(Palette.standard.ground),
            to: out, "namespace-unread-groups.png"
        )
    }

    /// The viewports the world in cells is drawn for, each in a window its
    /// own size, with the HUD layout it would have: an upright iPhone, one
    /// on its side, a Mac window, and the reference size.
    static let cellWindows: [(size: CGSize, compact: Bool, short: Bool)] = [
        (CGSize(width: 402, height: 874), true, false), (CGSize(width: 874, height: 402), false, true),
        (CGSize(width: 1440, height: 900), false, false), (CGSize(width: 1120, height: 740), false, false),
    ]

    @Test("the world in cells, laid out for an upright and a turned iPhone, a Mac window and the reference size, each in a window its size: the world, atlas, borealis, the street under photos closer, and dev a cell right, drawn to PNGs", .enabled(if: RenderHarness.directory != nil))
    func cells() async throws {
        let out = URL(fileURLWithPath: try #require(Self.directory))
        try FileManager.default.createDirectory(at: out, withIntermediateDirectories: true)
        let library = WallpaperLibrary(seed: 1, allowsFolders: false, hold: .zero)
        library.start()
        await library.settled()
        defer { library.stop() }
        let world = try Fixtures.world()
        var devRight = Arrangement.standard(for: world)
        devRight.groupOrigins["atlas/dev"] = Arrangement.Cell(col: 3, row: 0)
        for window in Self.cellWindows {
            let name = "\(Int(window.size.width))x\(Int(window.size.height))"
            for (layout, arrangement) in [("standard", Arrangement.standard(for: world)), ("dev-right", devRight)] {
                let suite = "farsight.tests.\(UUID().uuidString)"
                let defaults = try #require(UserDefaults(suiteName: suite))
                defer { defaults.removePersistentDomain(forName: suite) }
                let store = ArrangementStore(defaults: defaults)
                store.save(arrangement)
                let model = WorldModel(world: world, store: store)
                try #require(model.arrangement == arrangement, "\(layout)")
                model.layoutChanged(compact: window.compact, short: window.short)
                model.viewportChanged(to: window.size)
                if layout == "standard" {
                    model.show(.world)
                    try Self.write(Self.map(model, library), to: out, "cells-\(name)-world.png")
                    model.show(.instance("atlas"))
                    try Self.write(Self.map(model, library), to: out, "cells-\(name)-atlas.png")
                    model.show(.instance("borealis"))
                    try Self.write(Self.map(model, library), to: out, "cells-\(name)-borealis.png")
                    // The street between atlas's rows, under photos, where
                    // the lines from home and api run.
                    let photos = try #require(model.geometry.apps["atlas/home/photos"])
                    let shop = try #require(model.geometry.groups["atlas/shop"]).frame
                    try Self.put(model, at: CGPoint(x: photos.maxX, y: (photos.maxY + shop.minY) / 2), scale: 0.35)
                    try Self.write(Self.map(model, library), to: out, "cells-\(name)-street.png")
                } else {
                    model.show(.instance("atlas"))
                    try Self.write(Self.map(model, library), to: out, "cells-\(name)-dev-right.png")
                }
            }
        }
    }

    /// The windows the world at each size is drawn for, with the HUD layout
    /// and the safe area each has: an upright iPhone 17 Pro, the same on its
    /// side, an iPad upright and a Mac window.
    static let sizeWindows: [(size: CGSize, compact: Bool, short: Bool, safeArea: EdgeInsets)] = [
        (CGSize(width: 402, height: 874), true, false, HUDClearanceTests.iPhone17ProSafeArea),
        (CGSize(width: 874, height: 402), true, true, HUDClearanceTests.iPhone17ProSideSafeArea),
        (CGSize(width: 834, height: 1210), false, false, EdgeInsets()),
        (CGSize(width: 1440, height: 900), false, false, EdgeInsets()),
        (WorldScreen.minimumWindow, false, false, EdgeInsets()),
        (MapMetrics.reference.panel, false, false, EdgeInsets()),
    ]

    @Test("the world at each size, the map laid out at the window's size: the world, atlas, borealis and dev framed, the street under photos closer, an app active, a card framed and the sheet open, on an upright and a turned iPhone, an iPad, a Mac window, the Mac's smallest window and one of the reference size, drawn to PNGs", .enabled(if: RenderHarness.directory != nil))
    func sizes() async throws {
        let out = URL(fileURLWithPath: try #require(Self.directory))
        try FileManager.default.createDirectory(at: out, withIntermediateDirectories: true)
        let library = WallpaperLibrary(seed: 1, allowsFolders: false, hold: .zero)
        library.start()
        await library.settled()
        defer { library.stop() }
        let world = try Fixtures.world()
        for window in Self.sizeWindows {
            let name = "size-\(Int(window.size.width))x\(Int(window.size.height))"
            let model = WorldModel(world: world, store: nil)
            model.layoutChanged(compact: window.compact, short: window.short)
            model.safeArea = window.safeArea
            model.viewportChanged(to: window.size)
            try #require(model.metrics == MapMetrics(viewport: window.size))
            model.show(.world)
            try Self.write(Self.map(model, library), to: out, "\(name)-world.png")
            for (target, view) in [(WorldModel.Target.instance("atlas"), "atlas"), (.instance("borealis"), "borealis"), (.group("atlas/dev"), "dev")] {
                model.show(target)
                try Self.write(Self.map(model, library), to: out, "\(name)-\(view).png")
            }
            // The street between atlas's rows, under photos.
            let photos = try #require(model.geometry.apps["atlas/home/photos"])
            let shop = try #require(model.geometry.groups["atlas/shop"]).frame
            try Self.put(model, at: CGPoint(x: photos.maxX, y: (photos.maxY + shop.minY) / 2), scale: 0.35)
            try Self.write(Self.map(model, library), to: out, "\(name)-street.png")
            // notes active, at one to one.
            model.focus = "atlas/home/notes"
            model.show(.app("atlas/home/notes"))
            try Self.write(Self.map(model, library), to: out, "\(name)-active.png")
            model.focus = nil
            // atlas's sheet, its cards measured as they are drawn:
            // TechnoCore's card framed, then the sheet's own view.
            model.show(.instance("atlas"))
            model.toggleFarCast("atlas")
            model.show(.card("atlas/farcast-system/technocore"))
            try Self.write(Self.map(model, library), to: out, "\(name)-card.png")
            model.show(.farcast("atlas"))
            try Self.write(Self.map(model, library), to: out, "\(name)-sheet.png")
        }
    }

    @Test("TechnoCore's and DataSphere's cards framed at the card cameras' six sizes, the HUD laid out as each device lays it out, its pieces outlined over the map, with the top HUD's foot and 12 points under it marked and the safe area's top and sides shaded, drawn to PNGs", .enabled(if: RenderHarness.directory != nil))
    func cardCameras() async throws {
        let out = URL(fileURLWithPath: try #require(Self.directory))
        try FileManager.default.createDirectory(at: out, withIntermediateDirectories: true)
        let library = WallpaperLibrary(seed: 1, allowsFolders: false, hold: .zero)
        library.start()
        await library.settled()
        defer { library.stop() }
        let world = try Fixtures.world()
        for size in CardCameraTests.sizes {
            let name = "card-camera-\(Int(size.width))x\(Int(size.height))"
            // The cards measured as they are drawn.
            let model = WorldModel(world: world, store: nil)
            let (compact, short) = CardCameraTests.layout(size)
            model.layoutChanged(compact: compact, short: short)
            model.viewportChanged(to: size)
            model.viewportFrame = CGRect(origin: .zero, size: size)
            let hud = try CardCameraTests.laid(model)
            model.toggleFarCast("atlas")
            for role in [SystemRole.kernel, .storage] {
                model.frameCard(role)
                model.show(.card(try #require(model.farcastCards[role]?.appID)))
                // Taken before the map is drawn, which tells the model a
                // viewport frame of its own: the regions in the viewport's
                // points as the HUD laid out reported them.
                let foot = model.topHUDFoot, safe = model.safeArea
                let regions = model.hudRegions.sorted { $0.key < $1.key }.map {
                    $0.value.offsetBy(dx: -model.viewportFrame.minX, dy: -model.viewportFrame.minY)
                }
                let marks = Canvas { context, _ in
                    let width = size.width
                    let shade = GraphicsContext.Shading.color(.gray.opacity(0.35))
                    context.fill(Path(CGRect(x: 0, y: 0, width: width, height: safe.top)), with: shade)
                    context.fill(Path(CGRect(x: 0, y: safe.top, width: safe.leading, height: size.height - safe.top)), with: shade)
                    context.fill(
                        Path(CGRect(x: width - safe.trailing, y: safe.top, width: safe.trailing, height: size.height - safe.top)), with: shade
                    )
                    for region in regions {
                        context.stroke(Path(region), with: .color(.red), lineWidth: 1.5)
                    }
                    var line = Path()
                    line.move(to: CGPoint(x: 0, y: foot))
                    line.addLine(to: CGPoint(x: width, y: foot))
                    context.stroke(line, with: .color(.red), style: StrokeStyle(lineWidth: 1, dash: [6, 4]))
                    var clear = Path()
                    clear.move(to: CGPoint(x: 0, y: foot + WorldModel.hudClearance))
                    clear.addLine(to: CGPoint(x: width, y: foot + WorldModel.hudClearance))
                    context.stroke(clear, with: .color(.green), style: StrokeStyle(lineWidth: 1, dash: [2, 3]))
                }
                try Self.write(
                    ZStack(alignment: .topLeading) { Self.map(model, library); marks.frame(width: size.width, height: size.height) },
                    to: out, "\(name)-\(role == .kernel ? "technocore" : "datasphere").png"
                )
            }
            _ = hud
        }
    }

    // MARK: - Worlds

    static func vectorURL(_ name: String) -> URL {
        URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
            .appending(path: "FarSightCoreTests/Vectors/world/\(name).json")
    }

    static func vectorData(_ name: String) throws -> Data {
        try Data(contentsOf: vectorURL(name))
    }

    static func vector(_ name: String) throws -> World {
        try CLIDocuments.world(vectorData(name), asReadOf: "atlas").world
    }

    /// What the feed holds after a listing and one read, or two.
    static func feedWorld(_ name: String, read: FakeReader.Answer, then next: FakeReader.Answer? = nil) async throws -> World {
        let listing = InstanceListing(
            name: name, status: .running, cloudLogging: .systemOnly, recordedLimitCents: 5000,
            components: [.kernel: true, .monitor: true, .boundary: true, .storage: true], reader: .granted
        )
        let reader = FakeReader(listing: [listing], worlds: [name: read])
        let feed = WorldFeed(reader: reader)
        await feed.refresh()?.value
        if let next {
            reader.set(name, next)
            await feed.refresh()?.value
        }
        try #require(feed.world.instances.first?.readAt != nil)
        return feed.world
    }

    static func model(_ world: World) -> WorldModel {
        let model = WorldModel(world: world, store: nil)
        model.viewportChanged(to: viewport)
        return model
    }

    /// Puts `model`'s camera at `scale`, as a pinch about the screen's
    /// middle does, then centres it on `center`, as the minimap does. A
    /// flight under way, as opening FarCast's menu starts, is stopped where
    /// it has got to first, as the minimap stops one, so the pinch starts
    /// from the camera it is measured from.
    static func put(_ model: WorldModel, at center: CGPoint, scale: CGFloat) throws {
        if model.flight != nil { model.look(at: model.camera(at: Date()).center, animated: false) }
        model.magnifyChanged(scale / model.camera.scale, at: CGPoint(x: model.viewport.width / 2, y: model.viewport.height / 2))
        model.magnifyEnded()
        model.look(at: center, animated: false)
        try #require(abs(model.camera.scale - scale) < 1e-6, "the camera stops at \(model.camera.scale), not \(scale)")
    }

    // MARK: - Views

    /// The map alone, without the HUD, as `model`'s camera shows it, over
    /// the wallpaper `library` shows.
    static func map(_ model: WorldModel, _ library: WallpaperLibrary) -> some View {
        WorldViewport(model: model, wallpapers: library.layers)
            .frame(width: model.viewport.width, height: model.viewport.height)
            .background(Palette.standard.ground)
    }

    /// `model`'s open sheet drawn alone at `scale`, centred as it is drawn,
    /// hung from its button, not moving at its depth, with 40 points round
    /// it: its cards at the level that scale gives them.
    static func sheet(_ model: WorldModel, scale: CGFloat) throws -> some View {
        let frame = try #require(model.farcastSheet).frame
        let size = CGSize(width: (frame.width * scale + 80).rounded(.up), height: (frame.height * scale + 80).rounded(.up))
        let camera = try FarCastDepthTests.still(model, on: CGPoint(x: frame.midX, y: frame.midY), scale: scale)
        return FarCastSheetLayer(model: model, camera: camera, viewport: size, headers: [:], reduceMotion: true)
            .frame(width: size.width, height: size.height)
            .background(Palette.standard.territorySurface)
            .background(Palette.standard.ground)
    }

    /// `instance`'s FarCast button in each form, B1 to B4, closed and then
    /// open, at the chip's least type size and at 19.2 points; each saying
    /// what it says beside the chip's roomiest form.
    static func buttons(_ world: World, _ instance: Instance) -> some View {
        let glance = SystemGlance(instanceID: instance.id, world: world, index: WorldIndex(world))
        let says = TerritoryLabel.variants(instance, showsReadState: world.source == .live).first?.says ?? []
        let said = glance.say(chipSays: says)
        let forms: [FarCastButton.Form] = [.b1, .b2, .b3, .b4]
        return VStack(alignment: .leading, spacing: 12) {
            ForEach([13, 19.2] as [CGFloat], id: \.self) { size in
                ForEach([false, true], id: \.self) { open in
                    HStack(spacing: 16) {
                        ForEach(forms.indices, id: \.self) { i in
                            FarCastButton(glance: glance, said: said, form: forms[i], size: size, isOpen: open, toggle: {}, open: { _ in })
                        }
                    }
                }
            }
        }
        .padding(16)
        .background(Palette.standard.territorySurface)
        .background(Palette.standard.ground)
    }

    /// `instance`'s header row at 0.2, in a band a point narrower than the
    /// least chip, the gap and the least button: the chip cut, with the
    /// fold's dot where a signal ranks 1 to 5, and no button.
    static func fold(_ world: World, _ instance: Instance) -> some View {
        let live = world.source == .live
        let glance = SystemGlance(instanceID: instance.id, world: world, index: WorldIndex(world))
        let scale: CGFloat = 0.2
        let metrics = WorldModel(world: world).metrics
        let size = TerritoryLabel.size(at: scale, unit: metrics.unit)
        let info = live && (!instance.problems.isEmpty || !instance.caveats.isEmpty)
        let least = TerritoryLabel.leastChip(name: Display.name(instance.id), size: size, info: info) + max(8, 0.6 * size)
            + FarCastButton.leastWidth(size: size, badge: glance.badge != nil, ringed: glance.dots.contains(where: \.ownSectionNotRead))
        let inset = FarCastSheet.rowInset(scale: scale, side: metrics.territoryInset.side)
        let rect = CGRect(x: 20, y: 20, width: least - 1 + 2 * inset, height: 50)
        return TerritoryLabel(instance: instance, rect: rect, scale: scale, metrics: metrics, showsReadState: live, glance: glance) {}
            .frame(width: rect.maxX + 20, height: rect.maxY + 20, alignment: .topLeading)
            .background(Palette.standard.territorySurface)
            .background(Palette.standard.ground)
    }

    /// An instance's header row, its chip and its FarCast button, in a band
    /// `width` wide, at the scale the instance is framed at.
    static func chip(_ model: WorldModel, width: CGFloat) -> some View {
        let instance = model.world.instances[0]
        let scale = model.fitted(.instance(instance.id))?.scale ?? 0.3
        let band = CGRect(x: 0, y: 0, width: width, height: 56)
        return TerritoryLabel(
            instance: instance, rect: band, scale: scale, metrics: model.metrics, alert: model.alertByInstance[instance.id],
            showsReadState: true, visible: band.insetBy(dx: 8, dy: 0), glance: model.glances[instance.id]
        ) {}
            .frame(width: width, height: band.height)
            .background(Palette.standard.territorySurface)
            .background(Palette.standard.ground)
    }

    @MainActor
    static func write(_ view: some View, to directory: URL, _ name: String) throws {
        let renderer = ImageRenderer(content: view)
        renderer.scale = 2
        let image = try #require(renderer.cgImage, "\(name) did not draw")
        let url = directory.appending(path: name)
        let destination = try #require(CGImageDestinationCreateWithURL(url as CFURL, UTType.png.identifier as CFString, 1, nil))
        CGImageDestinationAddImage(destination, image, nil)
        #expect(CGImageDestinationFinalize(destination))
    }
}
