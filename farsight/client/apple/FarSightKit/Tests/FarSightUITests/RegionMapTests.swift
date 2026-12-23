import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
@testable import FarSightCore
import FarSightFixtures
#if os(macOS)
import AppKit
#endif

/// Where it runs: the map, the cards of the places nearest and the list,
/// which are one choice (docs/design/install-wizard-design.md §6). The
/// projection, the camera's bounds and what a press means are `RegionTests`'.
///
/// What needs no window is asked of the map's own model, at the sizes the
/// window gives it, which those with a window check they are. Those are the
/// Mac's, and declared on every platform, so every run counts them.
@Suite("Install: the map of the places") struct RegionMapTests {
    static let catalogue = InstallFixtures.catalogue
    /// In the list's order, which the map is read in too.
    static let regions = catalogue.sections.flatMap(\.regions)

    static func region(_ id: String) throws -> Region { try #require(catalogue.region(id)) }

    /// The map in each of `InstallHosted.sizes`, and in the two wide ones
    /// with a restricted place's own question under it.
    static let sizes = [
        CGSize(width: 788, height: 352), CGSize(width: 788, height: 287), CGSize(width: 636, height: 352), CGSize(width: 636, height: 287),
        CGSize(width: 608, height: 266), CGSize(width: 347, height: 172),
    ]

    static func isTested(_ map: CGSize) -> Bool { sizes.contains { abs($0.width - map.width) < 4 && abs($0.height - map.height) < 4 } }

    /// A map of `size`, moved at once.
    static func map(_ size: CGSize = sizes[0]) -> RegionMapModel {
        let map = RegionMapModel()
        map.reduceMotion = true
        map.viewportChanged(to: size)
        return map
    }

    static func dot(_ region: Region, on map: RegionMapModel) -> CGPoint {
        map.camera.screen(WorldProjection.point(region), in: map.viewport)
    }

    static func all(_ map: RegionMapModel) -> CGRect { CGRect(origin: .zero, size: map.viewport) }

    // MARK: - The map's camera

    @Test("a scroll over the map is the page's unless ⌘ is held, and what it coasts on to goes where the scroll went")
    func scroll() throws {
        let map = Self.map(), point = CGPoint(x: 300, y: 120)
        func scroll(_ height: CGFloat, command: Bool, momentum: Bool = false, precise: Bool = true) -> Bool {
            map.scrolled(by: CGSize(width: 0, height: height), at: point, precise: precise, command: command, momentum: momentum)
        }
        #expect(!scroll(40, command: false) && !scroll(20, command: false, momentum: true))
        #expect(map.showsWholeWorld)
        // Even with ⌘ pressed while the page still coasts.
        #expect(!scroll(20, command: true, momentum: true) && map.showsWholeWorld)

        let under = map.camera.world(point, in: map.viewport)
        #expect(scroll(120, command: true) && !map.showsWholeWorld)
        let after = map.camera.screen(under, in: map.viewport)
        #expect(hypot(after.x - point.x, after.y - point.y) < 0.01, "what was under the pointer is at \(after)")
        // ⌘ let go while the zoom coasts: the page does not jump, and the map
        // goes no further.
        let zoomed = map.camera
        #expect(scroll(80, command: false, momentum: true) && map.camera == zoomed)
        #expect(!scroll(10, command: false) && map.camera == zoomed)
        // A wheel's notch goes in too, and the other way out, to the whole
        // world and no further.
        #expect(scroll(1, command: true, precise: false) && map.camera.scale > zoomed.scale)
        #expect(scroll(-2_000, command: true) && map.showsWholeWorld)
    }

    @Test("a drag holds the place under it and stops at the world's edge, a pinch takes over from it, and a map resized shows the whole world still")
    func gestures() throws {
        let map = Self.map(), middle = CGPoint(x: map.viewport.width / 2, y: map.viewport.height / 2)
        map.pan(CGSize(width: 80, height: 0))
        map.panEnded()
        #expect(map.showsWholeWorld, "the whole world has nowhere to go")

        map.pinch(4, at: middle)
        map.pinchEnded()
        let start = map.camera
        map.pan(CGSize(width: 10, height: 5))
        map.pan(CGSize(width: 40, height: 20))
        // The drag starts where its first event finds it.
        #expect(abs((start.center.x - map.camera.center.x) * start.scale - 30) < 0.01)
        #expect(abs((start.center.y - map.camera.center.y) * start.scale - 15) < 0.01)
        // Past the edge and back: at the edge, then where it was.
        map.pan(CGSize(width: 90_000, height: 20))
        let edge = map.camera.visibleWorld(in: map.viewport).minX
        #expect(abs(edge - WorldProjection.shown.minX) < 0.01)
        map.pan(CGSize(width: 10, height: 5))
        #expect(abs(map.camera.center.x - start.center.x) < 0.01)
        let before = map.camera
        map.pinch(1.5, at: middle)
        map.pan(CGSize(width: 300, height: 5))
        #expect(abs(map.camera.scale - before.scale * 1.5) < 0.0001 && abs(map.camera.center.x - before.center.x) < 0.01)
        map.pinchEnded()
        map.panEnded()

        // Gone in, a restricted place's question under the map takes some of
        // its height, and what was in its middle stays there.
        let there = map.camera
        map.viewportChanged(to: Self.sizes[1])
        #expect(!map.showsWholeWorld && map.camera == there)
        map.showWholeWorld()
        for size in Self.sizes {
            map.viewportChanged(to: size)
            #expect(map.showsWholeWorld && map.camera == RegionCamera(viewport: size).whole, "\(size)")
        }
    }

    @Test("a place picked moves the map only where it was out of sight, and as near as it was; the whole world never moves")
    func reveals() throws {
        for size in Self.sizes {
            let map = Self.map(size), whole = map.camera
            for region in Self.regions { map.reveal(region) }
            #expect(map.showsWholeWorld && map.camera == whole)

            map.show(Self.regions.filter { $0.continent == .europe })
            let europe = map.camera
            #expect(!map.showsWholeWorld)
            var stayed = 0
            for region in Self.regions {
                map.show(Self.regions.filter { $0.continent == .europe })
                let was = Self.dot(region, on: map), all = Self.all(map)
                map.reveal(region)
                #expect(map.camera.scale == europe.scale && all.contains(Self.dot(region, on: map)), "\(region.id) in \(size)")
                if all.insetBy(dx: RegionCamera.margin, dy: RegionCamera.margin).contains(was) {
                    stayed += 1
                    #expect(map.camera == europe, "\(region.id) in \(size)")
                } else if !all.contains(was) {
                    #expect(map.camera != europe, "\(region.id) in \(size)")
                }
            }
            #expect(stayed > 5 && stayed < 20, "\(stayed) in \(size)")
        }
    }

    @Test("every place can be picked by pressing its own dot, from the whole world, in three presses at most, and goes in without picking until then")
    func presses() {
        for size in Self.sizes {
            for region in Self.regions {
                let map = Self.map(size)
                var picked: String?, presses = 0
                while picked == nil, presses < 3 {
                    let before = map.camera.scale
                    picked = map.press(at: Self.dot(region, on: map), in: Self.regions)
                    presses += 1
                    #expect((picked == nil) == (map.camera.scale > before), "\(region.id) in \(size)")
                }
                #expect(picked == region.id, "\(region.id) in \(size), after \(presses) presses")
            }
        }
    }

    // MARK: - What it draws

    @Test("the whole world fills the map from side to side or from top to foot, in its middle, and every place's mark is whole on it and clear of the button")
    func fills() {
        for size in Self.sizes {
            let map = Self.map(size), all = Self.all(map)
            let drawn = map.camera.screen(WorldProjection.shown, in: size)
            #expect(all.insetBy(dx: -0.01, dy: -0.01).contains(drawn), "\(size): \(drawn)")
            #expect(abs(drawn.width - all.width) < 0.01 || abs(drawn.height - all.height) < 0.01, "\(size): \(drawn)")
            #expect(abs(drawn.midX - all.midX) < 0.01 && abs(drawn.midY - all.midY) < 0.01, "\(size): \(drawn)")
            #expect(drawn.width > all.width * 0.98, "\(size): \(drawn)")
            for region in Self.regions {
                let mark = RegionMark.frame(at: Self.dot(region, on: map), selected: true)
                #expect(all.contains(mark) && !mark.intersects(RegionMap.corner(in: size)), "\(region.id) in \(size): \(mark)")
            }
        }
    }

    @Test("the land's dots stand 4 points apart or more at every zoom, only as far apart as that takes, and none is cut by the map's top or foot")
    func land() {
        for size in Self.sizes {
            for zoom in [1, 1.3, 2, 5, 12, 40] as [CGFloat] {
                let map = Self.map(size), scale = min(map.camera.scale * zoom, Camera.scales.upperBound), at = "\(size) at \(zoom)"
                let land = map.land(at: scale), step = RegionMapModel.step(at: scale)
                #expect(step == 1 || CGFloat(step - 1) * WorldProjection.perDegree * scale < 4, "\(at)")
                // Every dot against the next in its row, and every row
                // against the next.
                let rows = Dictionary(grouping: land.dots, by: \.y)
                func least(_ places: [CGFloat]) -> CGFloat {
                    let sorted = places.sorted()
                    return zip(sorted, sorted.dropFirst()).map { ($1 - $0) * scale }.min() ?? .infinity
                }
                let apart = min(least(Array(rows.keys)), rows.values.map { least($0.map(\.x)) }.min() ?? .infinity)
                #expect(rows.count > 20 && apart > 3.999 && abs(apart - land.spacing) < 0.001, "\(at): \(apart)")
                let ink = land.spacing * 0.45 / 2 / scale
                #expect(rows.keys.allSatisfy { WorldProjection.shown.minY <= $0 - ink && $0 + ink <= WorldProjection.shown.maxY }, "\(at)")
            }
        }
    }

    @Test("no label covers another, a dot not its own or the button in the corner; the selected one's is always written, whole and clear of its own dot")
    func labels() throws {
        for size in Self.sizes {
            for zoom in [1, 2, 6] as [CGFloat] {
                for selected in Self.regions {
                    let map = Self.map(size)
                    map.pinch(zoom, at: Self.dot(selected, on: map))
                    let labels = Self.regions
                        .filter { CGRect(origin: .zero, size: size).contains(Self.dot($0, on: map)) }
                        .map { region in
                            RegionMapLabels.Label(
                                id: region.id, mark: RegionMark.frame(at: Self.dot(region, on: map), selected: region.id == selected.id),
                                size: CGSize(width: 14 + 6 * RegionWords.short(region).count, height: 17), always: region.id == selected.id
                            )
                        }
                    let area = CGRect(origin: .zero, size: size).insetBy(dx: 4, dy: 4), button = RegionMap.corner(in: size)
                    let foot = map.showsWholeWorld ? .null : RegionMap.foot(in: size)
                    let placed = RegionMapLabels.placed(labels, in: area, clearOf: [button, foot])
                    let at = "\(selected.id) at \(zoom) in \(size)"

                    let own = try #require(placed[selected.id], "\(at)")
                    let ring = try #require(labels.first { $0.id == selected.id }).mark
                    #expect(area.contains(own) && !own.intersects(ring) && !own.intersects(button) && !own.intersects(foot), "\(at): \(own)")
                    for (id, box) in placed where id != selected.id {
                        #expect(area.contains(box) && !box.intersects(button) && !box.intersects(foot), "\(at): \(id)")
                        #expect(!placed.contains { $0.key != id && $0.value.intersects(box) }, "\(at): \(id)")
                        #expect(!labels.contains { $0.id != id && $0.mark.intersects(box) }, "\(at): \(id)")
                    }
                }
            }
        }
    }

    @Test("what the pointer says of several dots stands clear of all of them, at the map's edge too")
    func crowdLabel() throws {
        let area = CGRect(x: 4, y: 4, width: 496, height: 252)
        let dots = [CGPoint(x: 462, y: 192), CGPoint(x: 454, y: 197)].map { RegionMark.frame(at: $0, selected: false) }
        let both = dots[0].union(dots[1])
        let size = CGSize(width: 95, height: 32)
        for others in [[], [CGRect(x: 380, y: 150, width: 60, height: 80)]] as [[CGRect]] {
            let labels = [
                RegionMapLabels.Label(id: "one", mark: both, size: size, always: true),
                RegionMapLabels.Label(id: "two", mark: dots[1], size: CGSize(width: 50, height: 17)),
            ]
            let box = try #require(RegionMapLabels.placed(labels, in: area, clearOf: others)["one"])
            #expect(area.contains(box) && !box.intersects(both), "\(box)")
        }
    }

    @Test("the pointer over several dots means all of them, the nearest first, and over one that one; going in on them, or away, forgets it")
    func hover() throws {
        let map = Self.map(), frankfurt = try Self.region("europe-west3")
        map.hover(Self.dot(try Self.region("africa-south1"), on: map), in: Self.regions)
        #expect(map.under == .region("africa-south1"))
        map.hover(Self.dot(frankfurt, on: map), in: Self.regions)
        guard case .closer(let ids) = map.under else {
            Issue.record("\(map.under)")
            return
        }
        #expect(ids.first == frankfurt.id && ids.count > 3)
        #expect(map.press(at: Self.dot(frankfurt, on: map), in: Self.regions) == nil && map.under == .nothing)
        map.hover(Self.dot(frankfurt, on: map), in: Self.regions)
        map.hover(nil, in: Self.regions)
        #expect(map.under == .nothing)
    }

    // MARK: - Its words

    @Test("every place is spoken with its country and ID, one that is its own country once, and a restricted one says so")
    func words() throws {
        for region in Self.regions {
            let spoken = RegionWords.spoken(region)
            #expect(spoken.hasPrefix(region.place) && spoken.hasSuffix(", \(region.id)") && spoken.contains(region.country), "\(spoken)")
            #expect(!RegionWords.short(region).contains(",") && region.place.hasPrefix(RegionWords.short(region)), "\(region.id)")
            #expect(RegionWords.state(region, selected: false) == (region.access == .open ? "" : "invoiced billing only"), "\(region.id)")
            #expect(RegionWords.state(region, selected: true).hasPrefix("selected"), "\(region.id)")
        }
        #expect(Set(Self.regions.map(RegionWords.spoken)).count == Self.regions.count)
        #expect(RegionWords.spoken(try Self.region("asia-east2")) == "Hong Kong, asia-east2")
        #expect(RegionWords.short(try Self.region("us-south1")) == "Dallas")
        // The names are farcast's to say, and could turn what is drawn after
        // them about.
        let odd = Region(id: "a\u{202E}b", place: "c\u{202E}d, e", country: "f\u{202E}g", continent: .europe, latitude: 0, longitude: 0)
        #expect(!(RegionWords.spoken(odd) + RegionWords.short(odd) + RegionWords.warning(odd)).unicodeScalars.contains("\u{202E}"))
    }

    // MARK: - On the screen

    @Test(
        "in every window each place is a button at its dot and a row of the list, with its country and ID; the selected one and a restricted one say so",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac), arguments: ["1440x900", "1100x700", "680x860", "393x852"]
    )
    func reads(_ window: String) async throws {
        #if os(macOS)
        let hosted = try await InstallHosted(size: try InstallWalkTests.size(window))
        try await hosted.go(to: .place)
        let states = ["Eemshaven, Netherlands, europe-west4": "selected", "Dammam, Saudi Arabia, me-central2": "invoiced billing only"]
        func said(_ places: [InstallHosted.Place]) -> [String: String] {
            Dictionary(uniqueKeysWithValues: places.filter { !$0.value.isEmpty }.map { ($0.label, $0.value) })
        }
        let frame = try hosted.map(), drawn = try hosted.places(), dots = drawn.regions
        #expect(!drawn.contains { $0.role == .image && !$0.label.isEmpty }, "a symbol is read by its name: \(drawn.filter { $0.role == .image }.map(\.label))")
        #expect(Self.isTested(frame.size), "the map is \(frame.size)")
        #expect(dots.map(\.label) == Self.regions.map(RegionWords.spoken) && dots.allSatisfy { $0.role == .button })
        #expect(said(dots) == states)
        // Each stands where a press on the drawing means it.
        let map = Self.map(frame.size)
        for (region, dot) in zip(Self.regions, dots) {
            let there = Self.dot(region, on: map)
            #expect(hypot(dot.middle.x - frame.minX - there.x, dot.middle.y - frame.minY - there.y) < 1, "\(region.id)")
        }
        let button = try #require(drawn.first { $0.label == "List" }).frame.offsetBy(dx: -frame.minX, dy: -frame.minY)
        #expect(RegionMap.corner(in: frame.size).contains(button), "\(button) in \(frame.size)")

        try await hosted.press("List")
        let rows = try hosted.places().regions
        #expect(rows.count == Self.regions.count && Set(rows.map(\.label)) == Set(dots.map(\.label)), "\(rows.map(\.label))")
        #expect(rows.allSatisfy { $0.role == .button } && said(rows) == states)
        let continents = rows.compactMap { row in Self.regions.first { RegionWords.spoken($0) == row.label }?.continent }
        #expect(zip(continents, continents.dropFirst()).filter { $0 != $1 }.count == Set(continents).count - 1, "the list is read across its columns")
        try await hosted.press("Map")
        #expect(try hosted.places().regions.map(\.frame) == dots.map(\.frame))
        #endif
    }

    @Test(
        "the map, a card and the list are one choice, and the map moves only to a place out of its sight; a crowd is gone in on; nothing is picked once the keys are made",
        .enabled(if: LegendFilterTests.onTheMac, "a window ordered in takes the clicks; an iOS test run has no window scene")
    )
    func choices() async throws {
        #if os(macOS)
        let (hosted, clicks) = try await InstallHosted.clicked()
        defer { clicks.close() }
        let journey = hosted.journey
        try await hosted.go(to: .place)
        #expect(journey.draft.regionID == "europe-west4" && journey.draft.regionReason == .suggested(.timeZone), "showing the map picked something")

        let whole = try hosted.places().regions, johannesburg = try whole.of("africa-south1").middle
        try clicks.click(johannesburg)
        try await hosted.settle()
        #expect(journey.draft.regionID == "africa-south1" && journey.draft.regionReason == .picked)
        #expect(journey.help(.place).title == "Johannesburg, South Africa")
        let picked = try hosted.places().regions
        #expect(try picked.map(\.frame) == whole.map(\.frame) && picked.of("africa-south1").value == "selected")

        try clicks.click(CGPoint(x: johannesburg.x - 80, y: johannesburg.y))
        try clicks.click(try whole.of("europe-west3").middle)
        try await hosted.settle()
        #expect(journey.draft.regionID == "africa-south1", "a crowd or the sea picked something")
        let closer = try hosted.places(), crowd = closer.regions
        #expect(crowd.count < 20 && crowd.contains { $0.label.hasSuffix("europe-west3") } && !crowd.contains { $0.value == "selected" })

        // A dot is where the pointer is already, so the map stays for it,
        // also for one at its edge.
        let map = try hosted.map(), edge = try #require(crowd.min { min($0.middle.x - map.minX, map.maxX - $0.middle.x) < min($1.middle.x - map.minX, map.maxX - $1.middle.x) })
        let button = try #require(closer.first { $0.label == "Whole world" }).frame.offsetBy(dx: -map.minX, dy: -map.minY)
        #expect(RegionMap.foot(in: map.size).contains(button), "\(button) in \(map.size)")
        try await hosted.press(edge)
        #expect(try hosted.places().regions.map(\.frame) == crowd.map(\.frame), "\(edge.label)")
        // A card of a place in sight: the map stays.
        try await hosted.press(try #require(closer.first { $0.label == "Frankfurt, Germany" }))
        #expect(journey.draft.regionID == "europe-west3")
        #expect(try hosted.places().regions.map(\.frame) == crowd.map(\.frame))
        // A row of one far off: the map has gone there when it is back.
        try await hosted.press("List")
        let rows = try hosted.places().regions
        #expect(try rows.of("europe-west3").value == "selected")
        try await hosted.press(try rows.of("australia-southeast1"))
        #expect(journey.draft.regionID == "australia-southeast1")
        try await hosted.press("Map")
        let there = try hosted.places().regions
        #expect(try there.of("australia-southeast1").value == "selected" && !there.contains { $0.label.hasSuffix("europe-west3") })
        try await hosted.press("Whole world")
        let back = try hosted.places()
        #expect(back.regions.map(\.frame) == whole.map(\.frame) && !back.contains { $0.role == .checkBox || $0.label == "Whole world" })

        // A restricted one asks, each time it is picked.
        try await hosted.press(try back.regions.of("me-central2"))
        let asked = try hosted.places(), tick = try #require(asked.first { $0.role == .checkBox })
        let less = try hosted.map().size
        #expect(less.height < Self.sizes[0].height && Self.isTested(less), "the map is \(less)")
        #expect(tick.label.contains(RegionWords.qualifies) && asked.first { $0.label == "Next" }?.isEnabled == false)
        let why = RegionWords.warning(try Self.region("me-central2"))
        #expect(asked.contains { $0.value == why })
        try await hosted.press(tick)
        #expect(try journey.draft.restrictedAcknowledged && hosted.isEnabled("Next"))
        try await hosted.press(try hosted.places().regions.of("me-central1"))
        let open = try hosted.places()
        #expect(!journey.draft.restrictedAcknowledged && !open.contains { $0.role == .checkBox } && open.first { $0.label == "Next" }?.isEnabled == true)

        // Once the keys are made for it, it is shown and no longer chosen,
        // by neither a click nor VoiceOver.
        hosted.model.edit { $0.draft.cost = .amount(20_000) }
        try await hosted.go(to: .google)
        journey.go(to: .place)
        try await hosted.settle()
        #expect(journey.step == .place && journey.isFixed)
        let sydney = try hosted.places().regions.of("australia-southeast1")
        try clicks.click(sydney.middle)
        try await hosted.press(sydney)
        #expect(try journey.draft.regionID == "me-central1" && hosted.places().regions.of("me-central1").value == "selected")
        #endif
    }

    // MARK: - To look at

    @Test("the map drawn to PNGs, gone in and under the pointer as no walk has it", .enabled(if: RenderHarness.directory != nil))
    func render() throws {
        #if os(macOS)
        let out = URL(fileURLWithPath: try #require(RenderHarness.directory))
        try FileManager.default.createDirectory(at: out, withIntermediateDirectories: true)
        for size in [Self.sizes[0], Self.sizes[5]] {
            let map = Self.map(size)
            func draw(_ name: String, selected: String = "europe-west4", under: String? = nil) throws {
                if let under { map.hover(Self.dot(try Self.region(under), on: map), in: Self.regions) }
                let view = RegionMap(regions: Self.regions, selected: selected, map: map) { _ in }
                    .frame(width: size.width, height: size.height)
                    .background(Palette.standard.ground)
                    .environment(\.glassStandsIn, true)
                    .preferredColorScheme(.dark)
                let host = LegendFilterTests.Host(view, size: size)
                host.settle()
                map.reduceMotion = true
                let image = try #require(host.root.bitmapImageRepForCachingDisplay(in: host.root.bounds))
                host.root.cacheDisplay(in: host.root.bounds, to: image)
                try #require(image.representation(using: .png, properties: [:])).write(to: out.appending(path: "places-\(Int(size.width))-\(name).png"))
            }
            try draw("crowd", under: "europe-west3")
            _ = map.press(at: Self.dot(try Self.region("europe-west3"), on: map), in: Self.regions)
            try draw("closer", under: "europe-west9")
            map.showWholeWorld()
            try draw("restricted", selected: "me-central2", under: "australia-southeast1")
        }
        #endif
    }
}

#if os(macOS)
/// The place step's own, over `InstallHosted`.
private extension InstallHosted {
    /// One thing on the screen: a dot of the map, a row, a card, a button.
    struct Place {
        let element: AnyObject
        let label: String
        let value: String
        let role: NSAccessibility.Role
        let isEnabled: Bool
        /// In the window's points, from its top left.
        let frame: CGRect
        var middle: CGPoint { CGPoint(x: frame.midX, y: frame.midY) }
    }

    /// The wizard in a window that takes the pointer's clicks, off every
    /// screen.
    static func clicked(size: CGSize = sizes[0]) async throws -> (InstallHosted, HUDTargetTests.Clicks) {
        let model = InstallModel(
            flow: InstallFixtures.flow(farcastConfirmed: true, timeZone: "Europe/Amsterdam"), runner: InstallFixtureRunner(course: .smooth, pace: 0),
            open: { _ in }, copy: { _ in }
        )
        let journey = InstallJourney(model: model)
        let view = InstallWindow(journey: journey, prototype: nil, library: WallpaperLibrary(seed: 1, allowsFolders: false, hold: .zero))
            .frame(width: size.width, height: size.height)
            .environment(\.appearsActive, true)
            .environment(\.glassStandsIn, true)
        let clicks = HUDTargetTests.Clicks(view, size: size)
        let tree = HitTestTests.Tree(host: LegendFilterTests.Host(root: clicks.root, window: clicks.window))
        let hosted = InstallHosted(model: model, journey: journey, tree: tree)
        try await hosted.settle()
        return (hosted, clicks)
    }

    private init(model: InstallModel, journey: InstallJourney, tree: HitTestTests.Tree) {
        self.model = model
        self.journey = journey
        self.tree = tree
    }

    /// Where the map is drawn, by the view under it that reads the scrolls:
    /// its element reaches only from its first dot to its last.
    func map() throws -> CGRect {
        func find(_ view: NSView) -> NSView? { view is ScrollWheelReader.MonitorView ? view : view.subviews.lazy.compactMap(find).first }
        let view = try #require(find(tree.host.root), "no map")
        return view.convert(view.bounds, to: tree.host.root)
    }

    /// Everything on the screen, in the order it is read. A reading takes
    /// the most of these tests' time, so a state is read once.
    func places() throws -> [Place] {
        typealias Tree = HitTestTests.Tree
        var places: [Place] = []
        try HitTestTests.asAssistiveClient {
            tree.host.settle()
            places = tree.elements.map { element in
                Place(
                    element: element, label: Tree.label(element), value: element.value(forKey: "accessibilityValue") as? String ?? "",
                    role: NSAccessibility.Role(rawValue: Tree.role(element)), isEnabled: element.value(forKey: "accessibilityEnabled") as? Bool ?? true,
                    frame: tree.viewport(Tree.frame(element))
                )
            }
        }
        return places
    }

    /// On to `step` by the bar's own way, with no slide to wait out: the
    /// window took this Mac's own Reduce Motion as it opened.
    func go(to step: InstallStep) async throws {
        journey.reduceMotion = true
        while journey.step < step {
            let from = journey.step
            if from == .cloud { model.edit { $0.draft.cloud = .google } }
            journey.next()
            try await settle()
            try #require(journey.step > from, "no way on from \(from)")
        }
    }

    func press(_ place: Place) async throws {
        try HitTestTests.asAssistiveClient { _ = place.element.accessibilityPerformPress?() }
        try await settle()
    }
}

private extension [InstallHosted.Place] {
    /// The regions among them: the dots in the map's sight, or the list's
    /// rows. A card says no ID.
    var regions: [InstallHosted.Place] {
        let spoken = Set(RegionMapTests.regions.map(RegionWords.spoken))
        return filter { spoken.contains($0.label) }
    }

    func of(_ id: String) throws -> InstallHosted.Place {
        let found = filter { $0.label.hasSuffix(", \(id)") }
        try #require(found.count == 1, "\(id), \(found.count) times")
        return found[0]
    }
}
#endif
