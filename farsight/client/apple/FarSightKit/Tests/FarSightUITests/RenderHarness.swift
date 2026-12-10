import Foundation
import ImageIO
import SwiftUI
import Testing
import UniformTypeIdentifiers
@testable import FarSightUI
import FarSightCore
import FarSightFixtures

/// Draws FarCast's button in its forms and folded, its cards at marker,
/// glance and full level, a card drawn by its fallback, its sheet on the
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
            message: "farcast wrote schema 3 and this FarCast reads schema 2; build both from the same commit"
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
        // at 0.05, 0.15 and 0.3; and each world's header row and what its
        // disclosure opens.
        let cards: [(String, World)] = [
            ("healthy", healthy), ("reader-missing", readerMissing), ("floor", floor), ("sealed-replica", sealed), ("tunnel-down", tunnelDown),
        ]
        for (name, world) in cards {
            let model = Self.model(world)
            model.toggleFarCast(try #require(world.instances.first).id)
            for (level, scale) in [("marker", 0.05), ("glance", 0.15), ("full", 0.3)] as [(String, CGFloat)] {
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

        // The least a card is drawn full anywhere: a phone on its side.
        for (name, world) in [("reader-missing", readerMissing), ("floor", floor)] {
            let phone = WorldModel(world: world, store: nil)
            phone.layoutChanged(compact: true, short: true)
            phone.viewportChanged(to: CGSize(width: 667, height: 375))
            phone.toggleFarCast(try #require(world.instances.first).id)
            try Self.write(try Self.sheet(phone, scale: phone.fullPanelWidth / Metrics.panel.width), to: out, "\(name)-cards-phone.png")
        }

        // One card drawn by its fallback (`FarCastCardTests.needsFallback`):
        // at the floor, TechnoCore at k 0.91. Its layout at that k, which
        // runs past the card's foot; the fallback alone; and the card as the
        // sheet draws it.
        let floorModel = Self.model(floor)
        let kernel = try #require(floorModel.index.apps[Presets.id(.kernel)])
        let component = try #require(SystemGlance(instanceID: "atlas", world: floor, index: floorModel.index).component(.kernel))
        let summary = SystemSummary(app: kernel, model: floorModel)
        let reference = FarCastCard.referenceHeight(app: kernel, model: floorModel, palette: .standard)
        let k: CGFloat = 0.91
        let card = CGSize(width: FarCastCard.column * k, height: FarCastSheet.cardHeight(reference: reference) * k / FarCastSheet.unitsPerPoint)
        try Self.write(
            FarCastCardContent(summary: summary, component: component, unit: k, roleBeside: FarCastCard.roleBeside(component)).frame(width: card.width).fixedSize(horizontal: false, vertical: true)
                .background(Palette.standard.panelBar).padding(12).background(Palette.standard.ground),
            to: out, "floor-technocore-0.91-layout.png"
        )
        try Self.write(
            FarCastCardFull.fallback(summary: summary, component: component, unit: k, reference: reference, roleBeside: FarCastCard.roleBeside(component))
                .frame(width: card.width, height: card.height, alignment: .topLeading)
                .background(Palette.standard.panelBar).padding(12).background(Palette.standard.ground),
            to: out, "floor-technocore-0.91-fallback.png"
        )
        try Self.write(
            FarCastCardFull(summary: summary, component: component, size: card, unit: k, reference: reference, roleBeside: FarCastCard.roleBeside(component))
                .background(Palette.standard.panelBar).padding(12).background(Palette.standard.ground),
            to: out, "floor-technocore-0.91.png"
        )

        // The sheet on the map: the fixture, atlas's menu open. At 0.05 in
        // the smallest Mac window, where the camera reaches it; at 0.149,
        // the operator's scale, and 0.3, full, in the standard window.
        for (scale, window) in [(0.05, WorldScreen.minimumWindow), (0.149, Self.viewport), (0.3, Self.viewport)] as [(CGFloat, CGSize)] {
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
    /// middle does, then centres it on `center`, as the minimap does.
    static func put(_ model: WorldModel, at center: CGPoint, scale: CGFloat) throws {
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

    /// `model`'s open sheet drawn alone at `scale`, centred, with 40 points
    /// round it: its cards at the level that scale gives them.
    static func sheet(_ model: WorldModel, scale: CGFloat) throws -> some View {
        let frame = try #require(model.farcastSheet).frame
        let size = CGSize(width: (frame.width * scale + 80).rounded(.up), height: (frame.height * scale + 80).rounded(.up))
        let camera = Camera(center: CGPoint(x: frame.midX, y: frame.midY), scale: scale)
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
        let size = TerritoryLabel.size(at: scale)
        let info = live && (!instance.problems.isEmpty || !instance.caveats.isEmpty)
        let least = TerritoryLabel.leastChip(name: Display.name(instance.id), size: size, info: info) + max(8, 0.6 * size)
            + FarCastButton.leastWidth(size: size, badge: glance.badge != nil, ringed: glance.dots.contains(where: \.ownSectionNotRead))
        let inset = min(max(160 * scale, 10), 40)
        let rect = CGRect(x: 20, y: 20, width: least - 1 + 2 * inset, height: 50)
        return TerritoryLabel(instance: instance, rect: rect, scale: scale, showsReadState: live, glance: glance) {}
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
            instance: instance, rect: band, scale: scale, alert: model.alertByInstance[instance.id],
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
