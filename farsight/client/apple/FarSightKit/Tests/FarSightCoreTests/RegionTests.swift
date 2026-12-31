import CoreGraphics
import Foundation
import Testing
@testable import FarSightCore

/// The region map's values: where a place is, where the camera may go, and
/// what a press means.
@Suite("The region map")
struct RegionTests {
    /// The regions that farcast offers, and the whole degrees of each place:
    /// the real crowd, Europe's above all, that a press has to tell apart. The
    /// app has no list of its own. None where farcast's offer does not read,
    /// which `offered` says.
    static let regions: [Region] = catalogue?.regions ?? []
    static let catalogue = try? CLIDocuments.offer(Vectors.data("install/check_offer.json")).document.catalogue

    static func region(_ id: String, _ latitude: Int, _ longitude: Int) -> Region {
        Region(id: id, place: id, country: "", continent: .europe, latitude: latitude, longitude: longitude)
    }

    /// The sizes the wizard gives the map, then very wide, very narrow, very
    /// tall, one with no room inside the margins, and none.
    static let viewports: [CGSize] = [
        CGSize(width: 560, height: 360), CGSize(width: 1000, height: 520),
        CGSize(width: 3000, height: 90), CGSize(width: 60, height: 900), CGSize(width: 500, height: 4000),
        CGSize(width: 40, height: 30), .zero,
    ]

    /// Cameras inside the map and far outside it, at every scale there is.
    static let cameras: [Camera] = {
        let world = WorldProjection.world
        let steps: [CGFloat] = [-50, -1, 0, 0.02, 0.3, 0.5, 0.77, 1, 2, 90]
        return steps.flatMap { x in
            steps.flatMap { y in
                [Camera.scales.lowerBound, 0.05, 0.08, 0.2, 0.6, 1].map { scale in
                    Camera(center: CGPoint(x: x * world.width, y: y * world.height), scale: scale)
                }
            }
        }
    }()

    @Test("the world's corners, the equator and the meridian are where the land mask's cells put them")
    func projection() {
        let world = WorldProjection.world
        #expect(WorldProjection.point(latitude: 90, longitude: -180) == CGPoint(x: world.minX, y: world.minY))
        #expect(WorldProjection.point(latitude: -90, longitude: 180) == CGPoint(x: world.maxX, y: world.maxY))
        #expect(WorldProjection.point(latitude: 0, longitude: 0) == CGPoint(x: world.midX, y: world.midY))
        #expect(world.size == CGSize(width: CGFloat(LandMask.columns) * WorldProjection.perDegree, height: CGFloat(LandMask.rows) * WorldProjection.perDegree))

        let shown = WorldProjection.shown
        #expect(CGPoint(x: shown.minX, y: shown.minY) == WorldProjection.point(latitude: 78, longitude: -180))
        #expect(CGPoint(x: shown.maxX, y: shown.maxY) == WorldProjection.point(latitude: -54, longitude: 180))
        for region in Self.regions {
            let point = WorldProjection.point(region)
            #expect(shown.contains(point), "\(region.id)")
            #expect(90 - point.y / WorldProjection.perDegree == CGFloat(region.latitude), "\(region.id)")
            #expect(point.x / WorldProjection.perDegree - 180 == CGFloat(region.longitude), "\(region.id)")
        }
    }

    @Test("the whole map is all of what is shown, centred, wherever the camera's own farthest scale reaches that far")
    func whole() {
        let shown = WorldProjection.shown
        for viewport in Self.viewports where min(viewport.width / shown.width, viewport.height / shown.height) >= Camera.scales.lowerBound {
            let whole = RegionCamera(viewport: viewport).whole
            let drawn = whole.screen(shown, in: viewport)
            #expect(abs(drawn.midX - viewport.width / 2) < 1e-6 && abs(drawn.midY - viewport.height / 2) < 1e-6, "\(viewport): \(drawn)")
            #expect(drawn.width < viewport.width + 1e-6 && drawn.height < viewport.height + 1e-6, "\(viewport): \(drawn)")
            #expect(abs(drawn.width - viewport.width) < 1e-6 || abs(drawn.height - viewport.height) < 1e-6, "\(viewport): \(drawn)")
        }
    }

    @Test("the camera never shows past the map's edge, nor goes out past the whole of it, wherever it is sent")
    func neverPastTheEdge() {
        let shown = WorldProjection.shown
        var failures: [String] = []
        func check(_ camera: Camera, _ bounds: RegionCamera, _ what: String) {
            let seen = camera.visibleWorld(in: bounds.viewport)
            // On an axis with more room than map, the map is centred; on
            // any other, no more than the map is seen.
            func inside(_ low: CGFloat, _ high: CGFloat, _ from: CGFloat, _ to: CGFloat) -> Bool {
                high - low >= to - from ? abs((low + high) - (from + to)) < 1e-6 : low >= from - 1e-6 && high <= to + 1e-6
            }
            if camera.scale < bounds.whole.scale
                || !inside(seen.minX, seen.maxX, shown.minX, shown.maxX)
                || !inside(seen.minY, seen.maxY, shown.minY, shown.maxY) {
                failures.append("\(what) in \(bounds.viewport): \(camera)")
            }
            if bounds.clamped(camera) != camera { failures.append("\(what) in \(bounds.viewport) moves again: \(camera)") }
        }
        for viewport in Self.viewports {
            let bounds = RegionCamera(viewport: viewport)
            check(bounds.whole, bounds, "the whole")
            check(bounds.fitting(Self.regions), bounds, "every region")
            for region in Self.regions { check(bounds.fitting([region]), bounds, region.id) }
            for camera in Self.cameras {
                let inside = bounds.clamped(camera)
                check(inside, bounds, "\(camera)")
                check(bounds.panned(inside, by: CGSize(width: 700, height: -300)), bounds, "\(camera) panned")
                for factor in [0.01, 0.8, 1.3, 50, .nan] {
                    check(bounds.zoomed(inside, by: factor, keeping: CGPoint(x: 10, y: 20)), bounds, "\(camera) × \(factor)")
                }
            }
        }
        #expect(failures.isEmpty, "\(failures.count): \(failures.prefix(4))")
    }

    @Test("a zoom keeps the place under the pointer there, but at an edge")
    func zoomKeepsItsAnchor() {
        var kept = 0
        for viewport in Self.viewports.prefix(2) {
            let bounds = RegionCamera(viewport: viewport)
            let anchor = CGPoint(x: viewport.width * 0.7, y: viewport.height * 0.2)
            for camera in Self.cameras.map(bounds.clamped) {
                for factor: CGFloat in [0.7, 1.4, 6] {
                    let free = camera.zoomed(by: factor, keeping: anchor, in: viewport)
                    guard bounds.clamped(free) == free else { continue }
                    let place = camera.world(anchor, in: viewport)
                    let now = bounds.zoomed(camera, by: factor, keeping: anchor).screen(place, in: viewport)
                    #expect(hypot(now.x - anchor.x, now.y - anchor.y) < 1e-6, "\(camera) × \(factor): \(now)")
                    kept += 1
                }
            }
        }
        #expect(kept > 100, "only \(kept) of the zooms were away from an edge")
    }

    @Test("a zoom out ends at the whole map, and stays there without drifting")
    func zoomOutStops() {
        let bounds = RegionCamera(viewport: Self.viewports[0])
        var camera = bounds.fitting([Self.region("a", 53, 7)])
        for _ in 0..<200 { camera = bounds.zoomed(camera, by: 0.9, keeping: CGPoint(x: 50, y: 300)) }
        #expect(abs(camera.scale - bounds.whole.scale) < 1e-12)
        #expect(hypot(camera.center.x - bounds.whole.center.x, camera.center.y - bounds.whole.center.y) < 1e-6)
    }

    @Test("fitting regions shows every one of them clear of the map's edge, and fitting none shows the whole")
    func fitting() {
        let europe = Self.regions.filter { $0.id.hasPrefix("europe-") }
        for viewport in Self.viewports.prefix(2) {
            let bounds = RegionCamera(viewport: viewport)
            let camera = bounds.fitting(europe)
            let free = CGRect(origin: .zero, size: viewport).insetBy(dx: RegionCamera.margin - 1e-6, dy: RegionCamera.margin - 1e-6)
            for region in europe {
                #expect(free.contains(camera.screen(WorldProjection.point(region), in: viewport)), "\(region.id) in \(viewport)")
            }
            #expect(camera.scale > bounds.whole.scale * 3)
            #expect(bounds.fitting([]) == bounds.whole)
        }
    }

    @Test("a press takes the one region within reach, and nothing beyond it")
    func pickOne() {
        let viewport = Self.viewports[0]
        let regions = [Self.region("here", 10, 20), Self.region("there", 10, -60)]
        let camera = RegionCamera(viewport: viewport).whole
        let dot = camera.screen(WorldProjection.point(regions[0]), in: viewport)
        func pick(_ dx: CGFloat, _ dy: CGFloat) -> RegionPick {
            RegionPick.at(CGPoint(x: dot.x + dx, y: dot.y + dy), in: regions, camera: camera, viewport: viewport)
        }
        #expect(pick(0, 0) == .region("here"))
        #expect(pick(0, RegionPick.reach - 0.01) == .region("here"))
        #expect(pick(0, RegionPick.reach + 0.01) == .nothing)
        // Within reach on each axis, and not from corner to corner.
        #expect(pick(RegionPick.reach - 1, RegionPick.reach - 1) == .nothing)
        #expect(RegionPick.at(dot, in: [], camera: camera, viewport: viewport) == .nothing)
    }

    @Test("a press on several goes in on all of them, the nearest first, and selects none")
    func pickSeveral() {
        let viewport = Self.viewports[0]
        let regions = [Self.region("far", 10, 25), Self.region("near", 10, 20), Self.region("away", 10, 60)]
        let bounds = RegionCamera(viewport: viewport)
        let dot = bounds.whole.screen(WorldProjection.point(regions[1]), in: viewport)
        #expect(RegionPick.at(dot, in: regions, camera: bounds.whole, viewport: viewport) == .closer(["near", "far"]))
        // Once in, each stands alone.
        let closer = bounds.fitting(Array(regions.prefix(2)))
        for region in regions.prefix(2) {
            let dot = closer.screen(WorldProjection.point(region), in: viewport)
            #expect(RegionPick.at(dot, in: regions, camera: closer, viewport: viewport) == .region(region.id))
        }
    }

    @Test("several that no closer camera would tell apart: the nearest is taken, and the first by ID of two as near")
    func pickAtTheClosest() {
        let viewport = Self.viewports[0]
        // A degree apart, 20 points at the closest: between them, both are
        // within reach.
        let regions = [Self.region("b", 45, 8), Self.region("a", 45, 9)]
        let camera = RegionCamera(viewport: viewport).fitting(regions)
        #expect(camera.scale == Camera.scales.upperBound)
        let west = camera.screen(WorldProjection.point(regions[0]), in: viewport)
        func pick(_ dx: CGFloat) -> RegionPick {
            RegionPick.at(CGPoint(x: west.x + dx, y: west.y), in: regions, camera: camera, viewport: viewport)
        }
        #expect(pick(8) == .region("b"))
        #expect(pick(12) == .region("a"))
        #expect(pick(10) == .region("a"))
        // Nor on a map too small to go in as far as that: fitted on both, it
        // comes no closer, and still answers.
        let small = CGSize(width: 40, height: 30)
        let fitted = RegionCamera(viewport: small).fitting(regions)
        #expect(fitted.scale < Camera.scales.upperBound / 2)
        let dot = fitted.screen(WorldProjection.point(regions[0]), in: small)
        #expect(RegionPick.at(dot, in: regions, camera: fitted, viewport: small) == .region("b"))
    }

    /// The wizard's map in its window at its narrowest, at its first size and
    /// at its widest.
    static let windows = [CGSize(width: 468, height: 172), CGSize(width: 592, height: 217), CGSize(width: 768, height: 282)]

    @Test("every region that farcast offers has its place on the map and in the list, once, and may be the one that is asked for")
    func offered() throws {
        struct Printed: Decodable {
            struct Catalogue: Decodable { var regions: [Entry] }
            struct Entry: Decodable { var id: String }
            var catalogue: Catalogue
        }
        let printed = try JSONDecoder().decode(Printed.self, from: Vectors.data("install/check_offer.json")).catalogue.regions.map(\.id)
        let catalogue = try #require(Self.catalogue)
        #expect(!printed.isEmpty && catalogue.regions.map(\.id) == printed)
        #expect(catalogue.sections.flatMap(\.regions).map(\.id).sorted() == printed.sorted())
        // Two at one place would be one dot, and only one of them could ever
        // be pressed.
        let places = catalogue.regions.map { WorldProjection.point($0) }
        #expect(Set(places.map { "\($0.x) \($0.y)" }).count == printed.count && places.allSatisfy(WorldProjection.shown.contains))
        for id in printed {
            var draft = InstallDraft()
            draft.pick(id)
            #expect(draft.regionID == id && !draft.needs(in: catalogue).contains(.region), "\(id)")
        }
    }

    @Test("every region that farcast offers is selected by pressing its own dot, from the whole map, in three presses at most", arguments: windows)
    func everyRegionCanBePicked(viewport: CGSize) {
        #expect(!Self.regions.isEmpty)
        let bounds = RegionCamera(viewport: viewport)
        let map = CGRect(origin: .zero, size: viewport)
        for region in Self.regions {
            var camera = bounds.whole
            var picked: String?
            var presses = 0
            while picked == nil, presses < 3 {
                let dot = camera.screen(WorldProjection.point(region), in: viewport)
                #expect(map.contains(dot), "\(region.id) is off the map at press \(presses + 1)")
                presses += 1
                switch RegionPick.at(dot, in: Self.regions, camera: camera, viewport: viewport) {
                case .region(let id): picked = id
                case .closer(let ids):
                    #expect(ids.contains(region.id))
                    camera = bounds.fitting(Self.regions.filter { ids.contains($0.id) })
                case .nothing: Issue.record("a press on \(region.id)'s dot means nothing")
                }
            }
            #expect(picked == region.id, "\(region.id) after \(presses) presses")
        }
    }

    @Test("wherever the map is pressed, it means regions of the offer near there, or nothing", arguments: windows)
    func nothingElseIsPicked(viewport: CGSize) throws {
        let regions = Dictionary(uniqueKeysWithValues: Self.regions.map { ($0.id, $0) }), bounds = RegionCamera(viewport: viewport)
        var picked: Set<String> = [], failures: [String] = []
        // From the whole map, and from as near as each region can be shown.
        for camera in [bounds.whole] + Self.regions.map({ bounds.fitting([$0]) }) {
            for x in stride(from: 0, through: viewport.width, by: 10) {
                for y in stride(from: 0, through: viewport.height, by: 10) {
                    let press = CGPoint(x: x, y: y), ids: [String]
                    switch RegionPick.at(press, in: Self.regions, camera: camera, viewport: viewport) {
                    case .region(let id): ids = [id]
                    case .closer(let several): ids = several
                    case .nothing: continue
                    }
                    picked.formUnion(ids)
                    for id in ids {
                        guard let region = regions[id] else { failures.append("\(id) is in no offer"); continue }
                        let dot = camera.screen(WorldProjection.point(region), in: viewport)
                        if hypot(dot.x - press.x, dot.y - press.y) > RegionPick.reach { failures.append("\(id) from \(press)") }
                    }
                }
            }
        }
        #expect(failures.isEmpty, "\(failures.count): \(failures.prefix(4))")
        #expect(picked == Set(regions.keys))
    }

    @Test("of a region that the offer does not name there is nothing to ask farcast for")
    func notOffered() throws {
        let catalogue = try #require(Self.catalogue)
        var draft = InstallDraft()
        draft.cloud = .google
        draft.name = "atlas"
        draft.cost = .amount(10_000)
        draft.pick("mars-north1")
        #expect(draft.needs(in: catalogue) == [.region] && draft.inputs(in: catalogue) == nil)
        draft.pick(catalogue.defaultID)
        #expect(draft.inputs(in: catalogue)?.region == catalogue.defaultID)
    }

    @Test("the time zone suggests its region, and the catalogue's default stands in for one it lacks or a restricted one")
    func suggestion() {
        var regions = [Self.region("first", 0, 0), Self.region("second", 10, 10), Self.region("restricted", 20, 20)]
        regions[1].timeZones = ["Europe/Somewhere", "Europe/Elsewhere"]
        regions[2].timeZones = ["Asia/Somewhere"]
        regions[2].access = .invoicedBillingOnly
        let catalogue = RegionCatalogue(asOf: "2026-12-22", defaultID: "first", regions: regions)
        #expect(catalogue.suggestion(timeZone: "Europe/Elsewhere") == RegionSuggestion(id: "second", reason: .timeZone))
        #expect(catalogue.suggestion(timeZone: "Europe/Nowhere") == RegionSuggestion(id: "first", reason: .catalogueDefault))
        #expect(catalogue.suggestion(timeZone: "Asia/Somewhere") == RegionSuggestion(id: "first", reason: .catalogueDefault))
    }

    @Test("the list has a section for each continent that holds a region, in order, its places alphabetical")
    func sections() {
        func place(_ id: String, _ place: String, _ continent: Continent) -> Region {
            Region(id: id, place: place, country: "", continent: continent, latitude: 0, longitude: 0)
        }
        let catalogue = RegionCatalogue(asOf: "2026-12-22", defaultID: "e1", regions: [
            place("e1", "Turin", .europe), place("s1", "Osasco", .southAmerica), place("e2", "Milan", .europe), place("a1", "Tokyo", .asiaPacific),
        ])
        #expect(catalogue.sections.map(\.continent) == [.asiaPacific, .europe, .southAmerica])
        #expect(catalogue.sections.map { $0.regions.map(\.id) } == [["a1"], ["e2", "e1"], ["s1"]])
    }
}
