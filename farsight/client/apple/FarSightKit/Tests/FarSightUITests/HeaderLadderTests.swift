import Foundation
import Observation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures

/// An instance's header row: its chip and its FarCast button, the one ladder
/// of forms they share (the spec's §3.7), the band the screen and the HUD
/// cut (§3.2), and what the button draws and says (§3.4 to §3.6, §3.9).
@Suite("The header row: the chip and the FarCast button")
struct HeaderLadderTests {
    typealias Pair = TerritoryLabel.Pair

    /// Scales whose chip type sizes are the floor (13), a middle (19.2) and
    /// the cap (28).
    nonisolated static let scales: [CGFloat] = [0.1, 0.2, 0.3]

    static func glance(_ world: World, _ instance: String) -> SystemGlance {
        SystemGlance(instanceID: instance, world: world, index: WorldIndex(world))
    }

    static func button(_ glance: SystemGlance, _ form: FarCastButton.Form, size: CGFloat, isOpen: Bool = false) -> FarCastButton {
        FarCastButton(glance: glance, said: glance.say(chipSays: []), form: form, size: size, isOpen: isOpen, toggle: {}, open: { _ in })
    }

    /// `view` drawn at its ideal size, or `proposed` wide, in points, to the
    /// half point.
    static func size(_ view: some View, proposed: CGFloat? = nil) throws -> CGSize {
        let renderer = ImageRenderer(content: view)
        renderer.scale = 2
        renderer.proposedSize = ProposedViewSize(width: proposed, height: nil)
        let image = try #require(renderer.cgImage)
        return CGSize(width: CGFloat(image.width) / 2, height: CGFloat(image.height) / 2)
    }

    /// The fixture's atlas, and a live instance whose read failed, so its
    /// chip carries the info button; each with its glance.
    static func instances() throws -> [(instance: Instance, glance: SystemGlance, live: Bool)] {
        let fixture = try Fixtures.world()
        var live = try Worlds.liveFixture()
        live.instances[0].problems = [SectionProblem(section: .read, kind: .versionSkew, message: "skew")]
        return [
            (fixture.instances[0], glance(fixture, fixture.instances[0].id), false),
            (live.instances[0], glance(live, live.instances[0].id), true),
        ]
    }

    /// Takes the header frames the row publishes.
    final class Published {
        var frames: [(instance: String, part: HeaderFrames.Part, rect: CGRect, anchorWidth: CGFloat)] = []

        func record(_ frames: [HeaderFrames.Frame], in proxy: GeometryProxy) -> Color {
            self.frames = frames.map { ($0.instance, $0.part, proxy[$0.bounds], $0.anchorWidth) }
            return .clear
        }
    }

    /// `label` drawn in a canvas that holds it, and the header frames it
    /// published.
    static func published(_ label: TerritoryLabel) throws -> Published {
        let published = Published()
        let canvas = CGSize(width: label.rect.maxX + 60, height: label.rect.maxY + 60)
        let renderer = ImageRenderer(content: label
            .frame(width: canvas.width, height: canvas.height, alignment: .topLeading)
            .overlayPreferenceValue(HeaderFrames.self) { frames in
                GeometryReader { proxy in published.record(frames, in: proxy) }
            })
        renderer.proposedSize = ProposedViewSize(canvas)
        _ = try #require(renderer.cgImage)
        return published
    }

    @Test("the pairs, in order, with and without a phrase, and a live chip's middle forms between")
    func pairs() throws {
        #expect(TerritoryLabel.ladder(variants: 3, middle: 2..<2, hasPhrase: false) == [
            Pair(chip: 0, button: .b1, cut: false), Pair(chip: 0, button: .b3, cut: false),
            Pair(chip: 1, button: .b1, cut: false), Pair(chip: 1, button: .b3, cut: false),
            Pair(chip: 2, button: .b3, cut: false), Pair(chip: 2, button: .b4, cut: false),
            Pair(chip: 2, button: .b4, cut: true), Pair(chip: 2, button: nil, cut: true),
        ])
        #expect(TerritoryLabel.ladder(variants: 3, middle: 2..<2, hasPhrase: true) == [
            Pair(chip: 0, button: .b1, cut: false), Pair(chip: 0, button: .b2, cut: false),
            Pair(chip: 1, button: .b1, cut: false), Pair(chip: 1, button: .b2, cut: false),
            Pair(chip: 1, button: .b3, cut: false),
            Pair(chip: 2, button: .b2, cut: false), Pair(chip: 2, button: .b3, cut: false), Pair(chip: 2, button: .b4, cut: false),
            Pair(chip: 2, button: .b4, cut: true), Pair(chip: 2, button: nil, cut: true),
        ])
        // A live chip whose read failed: C3, C4 and C5 between C2 and C6.
        #expect(TerritoryLabel.ladder(variants: 6, middle: 2..<5, hasPhrase: false) == [
            Pair(chip: 0, button: .b1, cut: false), Pair(chip: 0, button: .b3, cut: false),
            Pair(chip: 1, button: .b1, cut: false), Pair(chip: 1, button: .b3, cut: false),
            Pair(chip: 2, button: .b3, cut: false), Pair(chip: 3, button: .b3, cut: false), Pair(chip: 4, button: .b3, cut: false),
            Pair(chip: 5, button: .b3, cut: false), Pair(chip: 5, button: .b4, cut: false),
            Pair(chip: 5, button: .b4, cut: true), Pair(chip: 5, button: nil, cut: true),
        ])
        // The fixture's chips: atlas has no phrase, borealis has one.
        let world = try Fixtures.world()
        for (id, phrase) in [("atlas", false), ("borealis", true)] {
            let instance = try #require(world.instances.first { $0.id == id })
            let variants = TerritoryLabel.variants(instance, showsReadState: false)
            #expect(TerritoryLabel.pairs(variants, glance: Self.glance(world, id))
                == TerritoryLabel.ladder(variants: 3, middle: 2..<2, hasPhrase: phrase), "\(id)")
        }
    }

    @Test("the share yields only to the button's glyph and dots: every C1 and C2 pair comes first, the last of them B3, every middle form stands with B3, and only the fold has no button")
    func shareFirst() {
        for (variants, middle) in [(3, 2..<2), (4, 2..<3), (6, 2..<5)] {
            for hasPhrase in [false, true] {
                let pairs = TerritoryLabel.ladder(variants: variants, middle: middle, hasPhrase: hasPhrase)
                let shares = pairs.prefix { $0.chip <= 1 }
                #expect(shares.last == Pair(chip: 1, button: .b3, cut: false), "\(variants) \(hasPhrase)")
                #expect(!pairs.dropFirst(shares.count).contains { $0.chip <= 1 }, "\(variants) \(hasPhrase)")
                // The word yields first.
                #expect(Array(pairs.prefix(2)) == [
                    Pair(chip: 0, button: .b1, cut: false), Pair(chip: 0, button: hasPhrase ? .b2 : .b3, cut: false),
                ])
                for pair in pairs where middle.contains(pair.chip) {
                    #expect(pair.button == .b3, "\(variants) \(hasPhrase) \(pair)")
                }
                #expect(pairs.filter { $0.button == nil } == [Pair(chip: variants - 1, button: nil, cut: true)])
                #expect(pairs.last?.button == nil)
            }
        }
    }

    @Test("a chip that says the floor or a stale checkpoint makes the button skip it", arguments: [
        ("at_floor", SystemGlance.ChipFact.atFloor), ("stale_checkpoint", .checkpointStale),
    ])
    func chipSays(_ vector: String, _ fact: SystemGlance.ChipFact) throws {
        let world = try RenderHarness.vector(vector)
        let instance = world.instances[0]
        let variants = TerritoryLabel.variants(instance, showsReadState: true)
        for variant in variants {
            #expect(variant.says == (variant.spending == nil ? [] : [fact]), "\(variant)")
        }
        let glance = Self.glance(world, instance.id)
        let signal = try #require(glance.signals.first { $0.chipFact == fact })
        // Beside the spending, the phrase is never the chip's fact, and
        // "+N" does not count it; beside the name alone, it is said.
        let beside = glance.say(chipSays: try #require(variants.first).says)
        #expect(beside.phrase?.chipFact != fact)
        #expect(beside.plusN == max(glance.signals.filter { $0.chipFact != fact }.count - 1, 0))
        #expect(beside.outline == glance.top?.outline && beside.badge == glance.badge)
        let alone = glance.say(chipSays: try #require(variants.last).says)
        #expect(alone.phrase == glance.top)
        #expect(glance.signals.contains(signal))
    }

    @Test("the fold stands only where the least chip, the gap and the least button do not fit", arguments: scales)
    func fold(_ scale: CGFloat) throws {
        let metrics = try WorldModel.fixtureMetrics()
        let size = TerritoryLabel.size(at: scale, unit: metrics.unit)
        let gap = max(8, 0.6 * size)
        for (instance, glance, live) in try Self.instances() {
            let label = TerritoryLabel(
                instance: instance, rect: CGRect(x: 20, y: 20, width: 2000, height: 50), scale: scale, metrics: metrics, showsReadState: live,
                glance: glance
            ) {}
            let variants = TerritoryLabel.variants(instance, showsReadState: live)
            let last = try #require(variants.last)
            // The cut chip at its least, as the mockup has it: its name cut
            // to its first character and "…", or whole where that is
            // narrower, each drawn at its ideal width. Proposed a point
            // wide, the chip is its padding and its info button alone: the
            // name draws nothing.
            func least(_ named: Instance) throws -> CGFloat {
                var cut = named
                cut.id = String(Display.name(named.id).prefix(1)) + "…"
                func chip(_ one: Instance) throws -> CGFloat {
                    let drawn = TerritoryLabel(instance: one, rect: label.rect, scale: scale, metrics: metrics, showsReadState: live, glance: glance) {}
                    return try Self.size(drawn.chip(size: size, last)).width
                }
                return min(try chip(named), try chip(cut))
            }
            let empty = try Self.size(label.chip(size: size, last), proposed: 1).width
            // The instance's own name, one with a wide first letter, and one
            // a letter long, which is narrower whole than cut.
            var wide = instance, short = instance
            wide.id = "Wombat"
            short.id = "i"
            for named in [instance, wide, short] {
                let measured = try least(named)
                let said = "\(named.id) at \(size), live \(live)"
                #expect(measured > empty + 0.2 * size, "\(said): \(measured), its padding \(empty)")
                let estimate = TerritoryLabel.leastChip(name: Display.name(named.id), size: size, info: live)
                #expect(estimate >= measured, "\(said): \(estimate) against \(measured)")
                // And no more than the rounding and the info button's
                // estimate above it, so the fold does not stand where the
                // chip fits.
                #expect(estimate <= measured + 1 + (live ? 0.1 * size : 0), "\(said): \(estimate) against \(measured)")
            }
            let estimate = TerritoryLabel.leastChip(name: Display.name(instance.id), size: size, info: live)
            let button = FarCastButton.leastWidth(size: size, badge: glance.badge != nil, ringed: glance.dots.contains(where: \.ownSectionNotRead))
            let threshold = estimate + gap + button
            // Every pair but the fold is wider, at its ideal, than a band
            // a point under the threshold.
            let pairs = TerritoryLabel.pairs(variants, glance: glance)
            for pair in pairs where pair.button != nil {
                let width = try Self.size(label.header(pair, size: size, variants: variants, glance: glance)).width
                #expect(width > threshold - 1, "\(instance.id) at \(size): \(pair) is \(width) of \(threshold)")
            }
            // On the map: a band a point over the threshold draws a button;
            // a point under, the fold, which publishes no button's frame.
            let inset = FarCastSheet.rowInset(scale: scale, side: metrics.territoryInset.side)
            for (extra, button) in [(1.0, true), (-1.0, false)] as [(CGFloat, Bool)] {
                let rect = CGRect(x: 20, y: 20, width: threshold + extra + 2 * inset, height: 50)
                let drawn = try Self.published(
                    TerritoryLabel(instance: instance, rect: rect, scale: scale, metrics: metrics, showsReadState: live, glance: glance) {}
                )
                #expect(drawn.frames.contains { $0.part == .button } == button, "\(instance.id) at \(size), \(extra)")
                #expect(drawn.frames.contains { $0.part == .chip && $0.instance == instance.id })
            }
        }
    }

    @Test("the button's forms narrow from B1 to B4, and B4 is as wide as its parts", arguments: scales)
    func forms(_ scale: CGFloat) throws {
        let size = TerritoryLabel.size(at: scale, unit: try WorldModel.fixtureMetrics().unit)
        let world = try Fixtures.world()
        // borealis says "storage sealed", and DataSphere's dot is the badge.
        let borealis = Self.glance(world, "borealis")
        let widths = try [FarCastButton.Form.b1, .b2, .b3, .b4].map { try Self.size(Self.button(borealis, $0, size: size)).width }
        #expect(widths == widths.sorted(by: >) && Set(widths).count == 4, "\(widths)")
        #expect(abs(widths[3] - FarCastButton.leastWidth(size: size, badge: true)) <= 0.5, "\(widths[3])")
        // atlas says nothing, and has no badge.
        let atlas = Self.glance(world, "atlas")
        let plain = try [FarCastButton.Form.b1, .b3, .b4].map { try Self.size(Self.button(atlas, $0, size: size)).width }
        #expect(plain == plain.sorted(by: >) && Set(plain).count == 3, "\(plain)")
        #expect(abs(plain[2] - FarCastButton.leastWidth(size: size, badge: false)) <= 0.5, "\(plain[2])")
        // Open, it is no wider.
        #expect(try Self.size(Self.button(atlas, .b1, size: size, isOpen: true)).width == plain[0])
    }

    @Test("the band stops 8 points short of World, Jump, Refresh and a listing problem wherever they share the row's height, and nowhere else")
    func hud() {
        let viewport = CGSize(width: 1440, height: 900)
        let top = CGRect(x: 1290, y: 20, width: 130, height: 40)
        let refresh = CGRect(x: 1320, y: 70, width: 104, height: 36)
        let problem = CGRect(x: 1000, y: 114, width: 420, height: 60)
        let hud = [top, refresh, problem]
        func right(_ row: ClosedRange<CGFloat>, _ regions: [CGRect] = hud) -> CGFloat {
            TerritoryLabel.visible(viewport: viewport, hud: regions, row: row).maxX
        }
        // 8 points in from the screen's sides, with no HUD in the row.
        #expect(TerritoryLabel.visible(viewport: viewport, hud: [], row: 0...50) == CGRect(x: 8, y: 0, width: 1424, height: 900))
        #expect(right(200...240) == 1432)
        #expect(right(-40...10) == 1432)
        // Each region the row shares a height with.
        #expect(right(30...50) == 1282)
        #expect(right(62...68) == 1432)
        #expect(right(80...100) == 1312)
        #expect(right(100...130) == 992)
        #expect(right(40...80) == 1282)
        // Touching is not sharing.
        #expect(right(60...70) == 1432)
        #expect(right(174...200) == 1432)
    }

    /// Whether an observer of a value was told it changed.
    final class Told {
        var value = false
    }

    @Test("the band's HUD is observed: World and Jump, Refresh or a listing problem appearing, moving or going, or the viewport moving, redraws the map though its camera rests; another piece of the HUD, or one that stays where it was, does not")
    func hudObserved() throws {
        let model = WorldModel(world: try Fixtures.world())
        model.viewportFrame = CGRect(x: 0, y: 28, width: 1440, height: 900)
        #expect(model.headerRowHUD.isEmpty)
        func redraws(_ change: () -> Void) -> Bool {
            let told = Told()
            withObservationTracking {
                _ = model.headerRowHUD
            } onChange: {
                MainActor.assumeIsolated { told.value = true }
            }
            change()
            return told.value
        }
        let problem = CGRect(x: 1000, y: 142, width: 420, height: 60)
        #expect(redraws { model.hudRegions["listing problem"] = problem })
        #expect(model.headerRowHUD == [CGRect(x: 1000, y: 114, width: 420, height: 60)])
        #expect(!redraws { model.hudRegions["listing problem"] = problem })
        #expect(!redraws { model.hudRegions["minimap"] = CGRect(x: 1200, y: 700, width: 200, height: 150) })
        #expect(redraws { model.hudRegions["refresh"] = CGRect(x: 1320, y: 98, width: 104, height: 36) })
        #expect(redraws { model.hudRegions["top buttons"] = CGRect(x: 1290, y: 48, width: 130, height: 40) })
        #expect(redraws { model.hudRegions["listing problem"] = problem.offsetBy(dx: -20, dy: 0) })
        #expect(redraws { model.viewportFrame = CGRect(x: 0, y: 0, width: 1440, height: 900) })
        #expect(model.headerRowHUD == [
            CGRect(x: 1290, y: 48, width: 130, height: 40), CGRect(x: 1320, y: 98, width: 104, height: 36), CGRect(x: 980, y: 142, width: 420, height: 60),
        ])
        #expect(redraws { model.hudRegions["listing problem"] = nil })
        #expect(model.headerRowHUD.count == 2)
    }

    @Test("the button's dots are in TechnoCore, DataSphere, FatLine, Shrike order, and the badge is the worst component's; its capsule is the chip's height", arguments: scales)
    func parts(_ scale: CGFloat) throws {
        let metrics = try WorldModel.fixtureMetrics()
        let size = TerritoryLabel.size(at: scale, unit: metrics.unit)
        let world = try Fixtures.world()
        let borealis = Self.glance(world, "borealis")
        let said = borealis.say(chipSays: [])
        func kinds(_ form: FarCastButton.Form) -> [FarCastButton.Part.Kind] {
            FarCastButton.parts(glance: borealis, said: said, form: form, size: size).map(\.kind)
        }
        #expect(kinds(.b1) == [.glyph, .word, .dot, .dot, .dot, .dot, .phrase, .chevron])
        #expect(kinds(.b2) == [.glyph, .dot, .dot, .dot, .dot, .phrase, .chevron])
        #expect(kinds(.b3) == [.glyph, .dot, .badge, .dot, .dot, .chevron])
        #expect(kinds(.b4) == [.dot, .badge, .dot, .dot])
        let marks = FarCastButton.parts(glance: borealis, said: said, form: .b4, size: size)
        #expect(marks.map(\.role) == SystemGlance.order)
        let badge = try #require(marks.first { $0.kind == .badge })
        #expect(badge.role == .storage && badge.tone == .critical)
        #expect(badge.diameter == max(12, 0.8 * size))
        for mark in marks where mark.kind == .dot {
            #expect(mark.diameter == min(max(0.4 * size, 6), 10))
            #expect(mark.tone == .running && mark.shape == .filled)
        }
        let phrase = try #require(FarCastButton.parts(glance: borealis, said: said, form: .b1, size: size).first { $0.kind == .phrase })
        #expect(phrase.role == .storage && phrase.tone == .critical)
        // atlas says nothing: no phrase, no badge.
        let atlas = Self.glance(world, "atlas")
        #expect(!FarCastButton.parts(glance: atlas, said: atlas.say(chipSays: []), form: .b4, size: size).contains { $0.kind == .badge })
        #expect(!FarCastButton.parts(glance: atlas, said: atlas.say(chipSays: []), form: .b1, size: size).contains { $0.kind == .phrase })

        // The capsule is the chip's height, to the half point.
        let instance = try #require(world.instances.first { $0.id == "borealis" })
        let label = TerritoryLabel(
            instance: instance, rect: CGRect(x: 0, y: 0, width: 2000, height: 50), scale: scale, metrics: metrics, glance: borealis
        ) {}
        let chip = try Self.size(label.chip(size: size, try #require(TerritoryLabel.variants(instance, showsReadState: false).first))).height
        for form in [FarCastButton.Form.b1, .b2, .b3, .b4] {
            let button = try Self.size(Self.button(borealis, form, size: size)).height
            #expect(abs(button - chip) <= 0.5, "\(form) at \(size): \(button) against the chip's \(chip)")
        }
    }

    @Test("the tooltip, the VoiceOver words and hint, and the context menu's items")
    func words() throws {
        let world = try Fixtures.world()
        let borealis = Self.glance(world, "borealis")
        let atlas = Self.glance(world, "atlas")
        #expect(borealis.tooltip == "FarCast in borealis: DataSphere: borealis storage: K1 sealed · TechnoCore running · FatLine running · Shrike watching. Lays their cards over the instance (F).")
        #expect(borealis.spoken == "FarCast in borealis: DataSphere: borealis storage: K1 sealed · TechnoCore running · FatLine running · Shrike watching. Lays their cards over the instance.")
        #expect(atlas.tooltip == String(atlas.spoken.dropLast()) + " (F).")
        #expect(FarCastButton.hint == "Opens FarCast's components")
        #expect(FarCastButton.spokenValue(isOpen: true) == "open" && FarCastButton.spokenValue(isOpen: false) == "closed")
        #expect(FarCastButton.actionNames() == ["Open TechnoCore", "Open DataSphere", "Open FatLine", "Open Shrike"])
        #expect(FarCastButton.menuItems(glance: borealis) == [
            "Open FarCast", "TechnoCore · running", "DataSphere · storage sealed", "FatLine · running", "Shrike · watching",
        ])
        #expect(FarCastButton.menuItems(glance: atlas) == [
            "Open FarCast", "TechnoCore · running", "DataSphere · running, not sealed", "FatLine · running", "Shrike · watching",
        ])
    }

    @Test("the HUD's chip carries the worst colour and says 'FarCast: storage sealed' for borealis, and nothing for atlas")
    func hudChip() throws {
        let world = try Fixtures.world()
        let borealis = try #require(world.instances.first { $0.id == "borealis" })
        let atlas = try #require(world.instances.first { $0.id == "atlas" })
        let sealed = Self.glance(world, "borealis"), quiet = Self.glance(world, "atlas")
        #expect(sealed.worst == .critical && sealed.hudSuffix == "FarCast: storage sealed")
        #expect(InstanceChip.help(borealis, glance: sealed) == InstanceChip.help(borealis, glance: nil) + " · FarCast: storage sealed")
        #expect(InstanceChip.spoken(borealis, glance: sealed)
            == "borealis, \(Format.spendingSpoken(borealis.spending)), FarCast: storage sealed, critical")
        // atlas's FarCast says nothing ranked 1 to 5: no dot, no words.
        #expect(quiet.worst == nil && quiet.hudSuffix == nil)
        #expect(InstanceChip.help(atlas, glance: quiet) == InstanceChip.help(atlas, glance: nil))
        #expect(InstanceChip.spoken(atlas, glance: quiet) == "atlas, \(Format.spendingSpoken(atlas.spending))")
        // A warning: refusals FatLine could not tie to an app.
        let denials = try RenderHarness.vector("unattributed_denial")
        let warned = Self.glance(denials, denials.instances[0].id)
        #expect(warned.worst == .warning)
        #expect(InstanceChip.spoken(denials.instances[0], glance: warned).hasSuffix(", FarCast: refusals not tied to an app, warning"))
    }

    @Test("the minimap's corner dot stands inset 3 points at a territory's top right, 5 across, where FarCast's worst problem ranks 1 to 5")
    func minimapDot() throws {
        #expect(Minimap.cornerDot(CGRect(x: 10, y: 20, width: 100, height: 50)) == CGRect(x: 102, y: 23, width: 5, height: 5))
        #expect(Minimap.cornerDot(CGRect(x: 0, y: 0, width: 40, height: 30)) == CGRect(x: 32, y: 3, width: 5, height: 5))
        // In the fixture, borealis's only: its storage is sealed.
        let model = WorldModel(world: try Fixtures.world())
        #expect(model.geometry.territories.keys.filter { model.glances[$0]?.worst != nil } == ["borealis"])
    }

    @Test("a room's header carries the chip and the FarCast button, four dashed rings")
    func room() throws {
        let world = World(instances: [.notYetRead(Worlds.listing("atlas"))], source: .live)
        try world.validate()
        let model = WorldModel(world: world)
        #expect(model.geometry.rooms["atlas"] != nil)
        let glance = try #require(model.glances["atlas"])
        let instance = world.instances[0]
        let scale: CGFloat = 0.2
        // A band the room's width and the wall's top inset's height, as
        // drawn at the scale.
        let room = try #require(model.geometry.rooms["atlas"])
        let label = TerritoryLabel(
            instance: instance, rect: CGRect(x: 20, y: 20, width: room.width * scale, height: model.metrics.territoryInset.top * scale),
            scale: scale, metrics: model.metrics, showsReadState: true, glance: glance
        ) {}
        let drawn = try Self.published(label)
        #expect(drawn.frames.contains { $0.instance == "atlas" && $0.part == .chip })
        let button = try #require(drawn.frames.first { $0.instance == "atlas" && $0.part == .button })
        let size = TerritoryLabel.size(at: scale, unit: model.metrics.unit)
        #expect(button.rect.width > 0 && button.anchorWidth == FarCastButton.leastWidth(size: size, badge: false))
        let marks = FarCastButton.parts(glance: glance, said: glance.say(chipSays: []), form: .b4, size: size)
        #expect(marks.map(\.kind) == [.dot, .dot, .dot, .dot])
        #expect(marks.allSatisfy { $0.shape == .dashed && $0.tone == .secondary && !$0.ringed })
        #expect(glance.say(chipSays: []).phrase == nil)
    }
}
