import Foundation
import ImageIO
import SwiftUI
import Testing
import UniformTypeIdentifiers
@testable import FarSightUI
import FarSightCore
import FarSightFixtures

/// Renders the screen at a few camera positions, over FarCast's own
/// wallpaper, prepared by a library of the test's own: the whole world,
/// atlas, photos focused, and FarCast's menu open on the map, on a Mac
/// window and on an iPhone.
/// Always a smoke test: the whole view tree builds and draws. With
/// FARSIGHT_SNAPSHOTS set to a directory, the frames are also written there as
/// PNGs to look at.
///
/// A shot that opens the menu puts the camera at its goal at once
/// (`show(_:)`) and checks no flight is under way: the map draws a flight's
/// camera as it goes, and a render would draw its first frame.
///
/// ImageRenderer draws offscreen, so Liquid Glass is not composited the way a
/// window shows it; these frames are for layout, not for the glass.
@Suite("Snapshots")
struct SnapshotTests {
    static let viewport = CGSize(width: 1440, height: 900)
    static let phone = CGSize(width: 393, height: 852)

    enum Shot: String, CaseIterable {
        case world, atlas, photos
        /// The sealed alert opened: borealis's menu at DataSphere's card.
        case borealis
        /// The operator's dragged atlas at their camera, 0.149, its menu open.
        case operatorCamera
        /// atlas's menu open, its sheet framed from the title row, then
        /// zoomed about its top to the scale its cards turn full.
        case menuFull
        /// atlas's menu open over the whole world.
        case menuWorld
        /// An iPhone, atlas framed, its menu open: markers.
        case phoneMarkers
        /// An iPhone, TechnoCore's card tapped: framed full.
        case phoneCard
    }

    /// The operator's dragged atlas, read from their screenshot: each
    /// application's cell in atlas's grid. The same cells as
    /// `Layouts.operatorCells` in the Core tests, which this target cannot
    /// import; FarCast's four have no place.
    static let operatorCells: [String: Arrangement.Cell] = [
        "atlas/shop/web": Arrangement.Cell(col: 1, row: 0),
        "atlas/shop/api": Arrangement.Cell(col: 3, row: 0),
        "atlas/shop/worker": Arrangement.Cell(col: 2, row: 1),
        "atlas/home/notes": Arrangement.Cell(col: 1, row: 2),
        "atlas/home/photos": Arrangement.Cell(col: 3, row: 3),
        "atlas/dev/forge": Arrangement.Cell(col: 2, row: 4),
    ]

    /// The standard arrangement with atlas as the operator dragged it, as
    /// `Layouts.operatorAtlas` builds it.
    static func operatorAtlas(_ world: World) -> Arrangement {
        var arrangement = Arrangement.standard(for: world)
        var byGroup: [String: [(app: String, cell: Arrangement.Cell)]] = [:]
        for (app, cell) in operatorCells {
            guard let slash = app.lastIndex(of: "/") else { continue }
            byGroup[String(app[..<slash]), default: []].append((app, cell))
        }
        for (group, apps) in byGroup {
            let origin = Arrangement.Cell(col: apps.map(\.cell.col).min() ?? 0, row: apps.map(\.cell.row).min() ?? 0)
            arrangement.groupOrigins[group] = origin
            for (app, cell) in apps {
                arrangement.appOffsets[app] = cell - origin
            }
        }
        return arrangement
    }

    @Test("the screen draws", arguments: Shot.allCases)
    func draws(_ shot: Shot) async throws {
        let library = WallpaperLibrary(seed: 1, allowsFolders: false, hold: .zero)
        library.start()
        await library.settled()
        defer { library.stop() }
        #expect(library.shown?.source == .builtIn)
        #expect(library.palette == .standard)
        let world = try Fixtures.world()
        let onPhone = shot == .phoneMarkers || shot == .phoneCard
        let viewport = onPhone ? Self.phone : Self.viewport

        let suite = "farsight.tests.\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let store = ArrangementStore(defaults: defaults)
        if shot == .operatorCamera { store.save(Self.operatorAtlas(world)) }

        let model = WorldModel(world: world, store: store)
        model.layoutChanged(compact: onPhone)
        model.viewportChanged(to: viewport)
        switch shot {
        case .world: model.show(.world)
        case .atlas: model.show(.instance("atlas"))
        case .photos:
            model.focus = "atlas/home/photos"
            model.show(.app("atlas/home/photos"))
        case .borealis:
            model.open(try #require(model.alerts.first { $0.id == "sealed-borealis" }))
            model.show(.card("borealis/farcast-system/datasphere"))
            #expect(model.farcastSurface == WorldModel.FarCastOpen(instance: "borealis", target: .storage, viaAlert: true))
        case .operatorCamera:
            let grid = try #require(model.geometry.grids["atlas"])
            let notes = try #require(Self.operatorCells["atlas/home/notes"])
            #expect(model.geometry.apps["atlas/home/notes"] == grid.rect(notes))
            model.toggleFarCast("atlas")
            // Opening flies to the sheet; the whole world, where the first
            // framing put the camera, is shown again first.
            model.show(.world)
            // A wheel's zoom about the middle, to the operator's scale, then
            // the minimap's look at where they were: on their screenshot,
            // (2500, 2450), 0.607 of notes's width in from its left and
            // 0.095 of its height down from its top, notes then 1120 × 740
            // at (1820, 2380).
            let steps = log(0.149 / model.camera.scale) / log(1.1)
            #expect(model.scrolled(by: CGSize(width: 0, height: steps), at: CGPoint(x: viewport.width / 2, y: viewport.height / 2), precise: false, zoom: true))
            let rect = grid.rect(notes)
            model.look(at: CGPoint(x: rect.minX + (2500 - 1820) / 1120 * rect.width, y: rect.minY + (2450 - 2380) / 740 * rect.height), animated: false)
            #expect(abs(model.camera.scale - 0.149) < 1e-6, "at \(model.camera.scale)")
        case .menuFull:
            model.toggleFarCast("atlas")
            // The sheet framed from its title row, fitted no farther out
            // than its cards turn full; then a wheel's zoom about the
            // sheet's top to a hair past that scale, the farthest out its
            // cards are full, reads them full there.
            model.show(.farcast("atlas"))
            let sheet = try #require(model.farcastSheet).frame
            let cardWidth = try #require(model.farcastSheet).cardWidth
            let full = MapLevels.full * 1.001
            let top = model.camera.screen(CGPoint(x: sheet.midX, y: sheet.minY), in: viewport)
            #expect(model.scrolled(by: CGSize(width: 0, height: log(full / model.camera.scale) / log(1.1)), at: top, precise: false, zoom: true))
            #expect(PanelLevel.card(scale: model.camera.scale, drawnWidth: cardWidth * model.camera.scale, screenWidth: viewport.width) == .full, "at \(model.camera.scale)")
        case .menuWorld:
            model.toggleFarCast("atlas")
            model.show(.world)
        case .phoneMarkers:
            model.show(.instance("atlas"))
            model.toggleFarCast("atlas")
            // Opening flies to the sheet; back at the instance, the menu
            // open, its cards are markers.
            model.show(.instance("atlas"))
        case .phoneCard:
            model.show(.instance("atlas"))
            model.toggleFarCast("atlas")
            model.frameCard(.kernel)
            model.show(.card("atlas/farcast-system/technocore"))
            #expect(model.farcastSurface?.target == .kernel)
        }
        let menu: [Shot] = [.borealis, .operatorCamera, .menuFull, .menuWorld, .phoneMarkers, .phoneCard]
        if menu.contains(shot) {
            #expect(model.farcastSheet != nil && model.flight == nil, "\(shot)")
        }

        let screen = WorldScreen(model: model, library: library).frame(width: viewport.width, height: viewport.height)
        #if os(iOS)
        let content = screen.environment(\.horizontalSizeClass, onPhone ? .compact : .regular)
        #else
        let content = screen
        #endif
        let renderer = ImageRenderer(content: content)
        renderer.proposedSize = ProposedViewSize(viewport)
        renderer.scale = 2
        let image = try #require(renderer.cgImage)
        #expect(image.width == Int(viewport.width * 2))

        if let directory = ProcessInfo.processInfo.environment["FARSIGHT_SNAPSHOTS"] {
            let url = URL(fileURLWithPath: directory).appendingPathComponent("\(shot.rawValue).png")
            let destination = try #require(CGImageDestinationCreateWithURL(url as CFURL, UTType.png.identifier as CFString, 1, nil))
            CGImageDestinationAddImage(destination, image, nil)
            #expect(CGImageDestinationFinalize(destination))
        }
    }
}
