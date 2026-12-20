import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures

/// What FarCast's own cards and an instance's chip say after a read that
/// failed in part, as the Phase 7 rehearsal found them wanting (F1–F5, F8):
/// Shrike's watch from its evidence, one sentence a failed section and never
/// the CLI's message, the chip in brief, counts in the singular for one, and
/// the least width at which a panel or a card is drawn full.
@Suite("Panel wording")
struct PanelWordingTests {
    static let readAt = Date(timeIntervalSince1970: 1_794_477_600)
    static let raw = "kube: GET /apis/apps/v1/namespaces/farcast-system/deployments: 401 Unauthorized: RAW-CLI-MESSAGE"
    /// What a section not read for want of a reader says after its name.
    static let noReaderWhy = "credential missing — set up the instance's reader in a terminal: farcast reader init <instance>, "
        + "the printed Cloud Shell script, reader record and reader grant; farcast instances shows the reader's state"
    static let skew = "the read was refused · version skew — build farcast and FarCast from one commit"
    let system = "a/farcast-system"

    func model(_ world: World) -> WorldModel {
        let model = WorldModel(world: world, store: nil)
        model.viewportChanged(to: CGSize(width: 1440, height: 900))
        return model
    }

    func read(_ problems: [SectionProblem] = [], _ edit: (inout World) -> Void = { _ in }) -> World {
        var world = Worlds.slice("a", readAt: Self.readAt)
        world.instances[0].problems = problems
        edit(&world)
        return world
    }

    func noReader(_ section: SectionProblem.Section) -> SectionProblem {
        SectionProblem(section: section, kind: .credentialMissing, message: Self.raw)
    }

    func setShrike(_ state: AppState, in world: inout World) {
        let i = world.instances[0].groups[0].apps.firstIndex { $0.system == .monitor }!
        world.instances[0].groups[0].apps[i].state = state
    }

    // MARK: - F1: Shrike's watch, from its evidence

    @Test("a current watch the read observed is the evidence: Shrike watches, though the apps section failed")
    func watchIsEvidence() throws {
        let world = read([noReader(.apps)]) { setShrike(.unknown, in: &$0) }
        let facts = try PanelFacts.of(model(world), "\(system)/shrike")
        #expect(facts["line watched"] == "1" && facts["refusals seen"] == "0")
        #expect(!facts.values.contains("not watching") && !facts.values.contains("not read"))
    }

    @Test("with no watch and its state not read, Shrike is not read, never not watching")
    func noEvidenceIsNotRead() throws {
        let world = read([noReader(.apps)]) { world in
            setShrike(.unknown, in: &world)
            world.connections.removeAll { $0.kind == .watch }
        }
        let model = model(world)
        #expect(try PanelFacts.of(model, "\(system)/shrike") == ["Shrike's watch on FatLine": "not read"])
        #expect(try PanelFacts.note(model, "\(system)/shrike").contains("apps not read · \(Self.noReaderWhy)"))

        // A watch that faded is no evidence either.
        var stale = world
        stale.connections.append(Connection(
            id: "a/watch", from: .app("\(system)/shrike"), to: .app("\(system)/fatline"),
            kind: .watch, evidence: .observed, label: "watches", isStale: true
        ))
        #expect(try PanelFacts.of(self.model(stale), "\(system)/shrike") == ["Shrike's watch on FatLine": "not read"])
    }

    @Test("the CLI's own vector, apps failed and network read, says Shrike watches, through the real adapter")
    func watchFromTheVector() throws {
        let world = try RenderHarness.vector("account_in_message")
        let model = model(world)
        let shrike = try #require(model.index.apps["atlas/farcast-system/shrike"])
        #expect(shrike.state == .running)
        let facts = try PanelFacts.of(model, "atlas/farcast-system/shrike")
        #expect(facts["line watched"] == "1" && facts["refusals seen"] == "0")
        #expect(!facts.values.contains("not watching") && !facts.values.contains("not read"))
    }

    @Test("with its state read and no watch, Shrike is not watching")
    func readStateWithoutWatch() throws {
        let world = read { $0.connections.removeAll { $0.kind == .watch } }
        #expect(try PanelFacts.of(model(world), "\(system)/shrike")["no current watch on FatLine in the snapshot"] == "not watching")
    }

    // MARK: - F3, F5: one sentence a section, never the CLI's message

    @Test("each card says its own failed sections in one sentence each, and none repeats the CLI's message")
    func sentencesNotMessages() throws {
        let model = model(read([noReader(.spend), noReader(.apps), noReader(.policy)]))
        let notes = try ["technocore", "fatline", "datasphere", "shrike"].map { try PanelFacts.note(model, "\(system)/\($0)") }
        #expect(!notes.contains { $0.contains("RAW-CLI-MESSAGE") || $0.contains("kube: GET") })
        let kernel = try #require(model.index.apps["\(system)/technocore"])
        #expect(SystemSummary(app: kernel, model: model).problems == [
            "spending not read · \(Self.noReaderWhy)",
            "apps not read · \(Self.noReaderWhy)",
        ])
        #expect(notes[1].hasPrefix("egress policy not read · \(Self.noReaderWhy)\n"))
        #expect(!notes[1].contains("spending not read"))
        #expect(notes[2].hasPrefix("apps not read · credential missing"))
        // Shrike's watch was read: nothing failed that is its.
        let shrike = try #require(model.index.apps["\(system)/shrike"])
        #expect(SystemSummary(app: shrike, model: model).problems.isEmpty)
    }

    @Test("a refused read says it was refused, on every card, and never 'read not read'")
    func refusedRead() throws {
        let refused = SectionProblem(section: .read, kind: .versionSkew, message: Self.raw)
        let model = model(read([refused]))
        for component in ["technocore", "fatline", "datasphere", "shrike"] {
            let note = try PanelFacts.note(model, "\(system)/\(component)")
            #expect(note.components(separatedBy: Self.skew).count == 2, "\(component)")
            #expect(!note.contains("read not read") && !note.contains("RAW-CLI-MESSAGE"), "\(component)")
        }
    }

    @Test("a section that failed twice the same way is said once")
    func saidOnce() throws {
        let model = model(read([
            SectionProblem(section: .spend, kind: .internal, message: "expected spending is not one: -1 cents"),
            SectionProblem(section: .spend, kind: .internal, message: "total spending is not one: -1 cents"),
        ]))
        let kernel = try #require(model.index.apps["\(system)/technocore"])
        #expect(SystemSummary(app: kernel, model: model).problems == ["spending not read · internal error"])
    }

    @Test("a spending figure the map cannot draw says so, never that spending was not read")
    func figureNotDrawn() throws {
        let model = model(read([
            SectionProblem(section: .figures, kind: .internal, message: "expected spending is not one: -1 cents"),
            SectionProblem(section: .figures, kind: .internal, message: "total spending is not one: -1 cents"),
        ]))
        let kernel = try #require(model.index.apps["\(system)/technocore"])
        #expect(SystemSummary(app: kernel, model: model).problems == ["spending figure not drawn · out of range"])
        #expect(!(try PanelFacts.note(model, "\(system)/technocore")).contains("spending not read"))
        let fatline = try #require(model.index.apps["\(system)/fatline"])
        #expect(SystemSummary(app: fatline, model: model).problems.isEmpty)
    }

    // MARK: - F5: counts

    @Test("a count of one is singular on every card; any other count is plural")
    func counts() throws {
        let one = model(read { world in
            world.instances[0].groups[1].apps[0].state = .stopped
            world.connections.append(Connection(
                id: "a/refused", from: .app("a/web/site"), to: .host("a/api.example.test"),
                kind: .egress, evidence: .denied, label: "≥2 refused", count: 2
            ))
        })
        let kernel = try PanelFacts.of(one, "\(system)/technocore")
        #expect(kernel["app stopped"] == "1" && kernel["apps stopped"] == nil)
        let boundary = try PanelFacts.of(one, "\(system)/fatline")
        #expect(boundary["line out, counted"] == "1" && boundary["refused at the wall"] == "1")
        #expect(try PanelFacts.of(one, "\(system)/shrike")["refusal seen"] == "1")
        let storage = try PanelFacts.of(one, "\(system)/datasphere")
        #expect(storage["keeper"] == "1" && storage["keepers needing attention"] == "0")

        let two = model(read { world in
            world.instances[0].groups[1].apps[0].state = .stopped
            world.instances[0].groups[1].apps.append(Application(id: "a/web/worker", name: "worker", role: "", state: .stopped))
            world.devices.append(Device(id: "a/tablet", name: "tablet", role: .keeper, note: "keeper", health: .unseen))
        })
        #expect(try PanelFacts.of(two, "\(system)/technocore")["apps stopped"] == "2")
        #expect(try PanelFacts.of(two, "\(system)/shrike")["refusals seen"] == "0")
        let both = try PanelFacts.of(two, "\(system)/datasphere")
        #expect(both["keepers"] == "2" && both["keeper needing attention"] == "1")
    }

    @Test("TechnoCore counts applications stopped, never FarCast's own components, and Shrike's unread state leaves the count")
    func stoppedCountsApplicationsOnly() throws {
        // The tunnel down: Shrike's state is not read, the apps section is.
        let down = model(read([
            SectionProblem(section: .network, kind: .tunnelUnreachable, message: "x"),
            SectionProblem(section: .seal, kind: .tunnelUnreachable, message: "x"),
        ]) { setShrike(.unknown, in: &$0) })
        #expect(try PanelFacts.of(down, "\(system)/technocore")["apps stopped"] == "0")
        #expect(SystemSummary(app: try #require(down.index.apps["\(system)/technocore"]), model: down).problems.isEmpty)
        // FatLine scaled to zero is no application stopped.
        let fatlineStopped = read { world in
            let i = world.instances[0].groups[0].apps.firstIndex { $0.system == .boundary }!
            world.instances[0].groups[0].apps[i].state = .stopped
        }
        #expect(try PanelFacts.of(model(fatlineStopped), "\(system)/technocore")["apps stopped"] == "0")
        // An application whose state was not read still leaves the count unread.
        let unknownApp = read { $0.instances[0].groups[1].apps[0].state = .unknown }
        #expect(try PanelFacts.of(model(unknownApp), "\(system)/technocore")["apps stopped"] == "not read")
    }

    @Test("keepers needing attention: not read where no keeper's health was read, and of those read where some were")
    func keepersNeedingAttention() throws {
        let none = read { world in
            for i in world.devices.indices where world.devices[i].role == .keeper { world.devices[i].health = .unknown }
        }
        let unread = try PanelFacts.of(model(none), "\(system)/datasphere")
        #expect(unread["keepers needing attention"] == "not read" && unread["keeper not read"] == "1")
        let some = read { world in
            world.devices.append(Device(id: "a/tablet", name: "tablet", role: .keeper, note: "keeper", health: .unknown))
        }
        let part = try PanelFacts.of(model(some), "\(system)/datasphere")
        #expect(part["keepers needing attention, of those read"] == "0" && part["keepers needing attention"] == nil)
        #expect(part["keeper not read"] == "1" && part["keepers"] == "2")
    }

    // MARK: - F8: a declaration's use

    @Test("a declared line is never used only where the network was read; unread, its use was not read")
    func declaredUse() throws {
        func world(_ problems: [SectionProblem]) -> World {
            read(problems) { world in
                world.connections.append(Connection(
                    id: "a/declared", from: .app("a/web/site"), to: .host("a/api.example.test"),
                    kind: .egress, evidence: .declared, label: "declared · unused"
                ))
            }
        }
        #expect(try PanelFacts.of(model(world([])), "\(system)/fatline")["declared, never used"] == "1")
        let unread = try PanelFacts.of(model(world([SectionProblem(section: .network, kind: .tunnelUnreachable, message: "x")])), "\(system)/fatline")
        #expect(unread["declared, use not read"] == "1" && unread["declared, never used"] == nil)
        let noPolicy = try PanelFacts.of(model(world([SectionProblem(section: .policy, kind: .forbidden, message: "x")])), "\(system)/fatline")
        #expect(noPolicy["declared, never used"] == "not read")
    }

    @Test("with neither the policy nor the network read, the declared figure claims no use either way")
    func declaredUseNothingRead() throws {
        let world = read([
            SectionProblem(section: .policy, kind: .credentialMissing, message: "x"),
            SectionProblem(section: .network, kind: .tunnelUnreachable, message: "x"),
        ])
        let facts = try PanelFacts.of(model(world), "\(system)/fatline")
        #expect(facts["declared, use not read"] == "not read" && facts["declared, never used"] == nil)
    }

    // MARK: - A group the reader may not read (ADR 0023 M2.4, P5)

    @Test("a group the reader may not read is drawn as not read, with the kind's label; the groups it read are not")
    func groupNotRead() async throws {
        let world = try await RenderHarness.feedWorld("atlas", read: .world(RenderHarness.vector("namespace_unread")))
        let model = model(world)
        let lab = try #require(model.index.groups["atlas/lab"])
        let shop = try #require(model.index.groups["atlas/shop"])
        #expect(lab.appsProblem?.kind == .forbidden && lab.apps.isEmpty)
        #expect(GroupHeader.notRead(lab) == "applications not read · forbidden")
        #expect(GroupHeader.notRead(shop) == nil)
        #expect(model.groupOrder.filter { GroupHeader.notRead($0) != nil }.map(\.id) == ["atlas/lab"])
        // The chip says nothing of it: the apps section was read.
        #expect(Format.readState(try #require(world.instances.first), brief: true) == nil)
        // Its frame and header draw, at the map's own scale.
        let frame = try #require(model.geometry.groups["atlas/lab"])
        let area = CGSize(width: 900, height: 400)
        let camera = Camera.fitting(frame.frame, in: area)
        let layer = ImageRenderer(content: ZStack(alignment: .topLeading) {
            TerritoryLayer(geometry: model.geometry, index: model.index, camera: camera, viewport: area)
            GateLabels(model: model, camera: camera, viewport: area, screen: CGRect(origin: .zero, size: area))
            GroupHeader(
                group: lab, rect: camera.screen(frame.header, in: area), frame: camera.screen(frame.frame, in: area),
                scale: camera.scale, model: model
            )
        }.frame(width: area.width, height: area.height))
        #expect(layer.cgImage != nil)
    }

    // MARK: - F4: the chip

    @Test("the chip summarises what failed: counted, with why, never one entry a section")
    func chipSummary() {
        let time = "read \(Format.time(Self.readAt))"
        let unread = read([noReader(.spend), noReader(.apps), noReader(.policy)]).instances[0]
        #expect(Format.readState(unread) == "\(time) · 3 sections not read · credential missing")
        #expect(Format.readState(unread, brief: true) == "3 sections not read · credential missing")
        let refused = read([SectionProblem(section: .read, kind: .versionSkew, message: Self.raw)]).instances[0]
        #expect(Format.readState(refused) == "\(time) · read refused · version skew")
        let healthy = read().instances[0]
        #expect(Format.readState(healthy) == time)
        #expect(Format.readState(healthy, brief: true) == nil)
        var released = healthy
        released.status = .deleting
        #expect(Format.readState(released, brief: true) == "release incomplete, may still be billing")
    }

    @Test("what failed outlives the spending on a narrow chip, and is said at its shortest before the name stands alone")
    func chipVariants() throws {
        let refused = read([SectionProblem(section: .read, kind: .versionSkew, message: Self.raw)]).instances[0]
        let variants = TerritoryLabel.variants(refused, showsReadState: true)
        let time = "read \(Format.time(Self.readAt))"
        #expect(variants.map(\.readState) == [
            "\(time) · read refused · version skew",
            "\(time) · read refused · version skew",
            "read refused · version skew",
            "read refused · version skew",
            "read refused",
            nil,
        ])
        #expect(variants.map { $0.spending == nil } == [false, false, false, true, true, true])
        #expect(variants.map(\.truncates) == [false, false, false, false, false, true])
        // Nothing failed: the share goes last, before the name.
        let healthy = TerritoryLabel.variants(read().instances[0], showsReadState: true)
        #expect(healthy.map(\.readState) == [time, time, nil, nil])
        #expect(healthy.map { $0.spending == nil } == [false, false, false, true])
        // The fixture says no read state at all.
        #expect(TerritoryLabel.variants(read().instances[0], showsReadState: false).map(\.readState) == [nil, nil, nil])
        #expect(Format.readHeadline(read([noReader(.spend), noReader(.apps)]).instances[0]) == "2 sections not read")
        #expect(Format.readHeadline(read().instances[0]) == nil)
    }

    @Test("in a 540-point band the refused chip still says the read was refused, and the name alone never runs past its band")
    func chipFitsItsBand() throws {
        var world = Worlds.slice("rehearsal", readAt: Self.readAt)
        world.instances[0].problems = [SectionProblem(section: .read, kind: .versionSkew, message: Self.raw)]
        let model = model(world)
        let instance = model.world.instances[0]
        let scale = try #require(model.fitted(.group("rehearsal/web"))).scale
        let label = TerritoryLabel(
            instance: instance, rect: CGRect(x: 0, y: 0, width: 620, height: 56), scale: scale, metrics: model.metrics, showsReadState: true
        ) {}
        let size = TerritoryLabel.size(at: scale, unit: model.metrics.unit)
        // The chip at its largest.
        #expect(size == 28)
        func width(_ variant: TerritoryLabel.Variant, proposed: CGFloat? = nil) throws -> CGFloat {
            let renderer = ImageRenderer(content: label.chip(size: size, variant))
            renderer.scale = 1
            renderer.proposedSize = ProposedViewSize(width: proposed, height: nil)
            return CGFloat(try #require(renderer.cgImage).width)
        }
        // What ViewThatFits picks: the first variant at its own width that fits.
        var chosen: TerritoryLabel.Variant?
        for variant in TerritoryLabel.variants(instance, showsReadState: true) {
            if try width(variant) <= 540 {
                chosen = variant
                break
            }
        }
        #expect(chosen?.readState?.contains("read refused") == true, "\(String(describing: chosen))")
        // The last, proposed less than its name needs, cuts the name and
        // stays within what it was given.
        let last = try #require(TerritoryLabel.variants(instance, showsReadState: true).last)
        let whole = try width(last), cut = try width(last, proposed: 120)
        #expect(whole > 120)
        // A whole pixel at most for the image's rounding up.
        #expect(cut <= 121, "\(cut) of \(whole)")
    }

    @Test("a share at the floor, or from a stale checkpoint, says so")
    func shareSaysStaleAndFloor() {
        var spending = read().instances[0].spending
        #expect(Format.share(spending) == "total 30%")
        spending.isCheckpointStale = true
        #expect(Format.share(spending) == "total 30% · stale")
        spending.floor = SpendingFloor(since: Self.readAt, stillBurningMonthCents: 5703, levers: [])
        #expect(Format.share(spending) == "total 30% · at the floor · stale")
    }

    @Test("the chip stands in the part of its band that is on screen")
    func chipBand() {
        let visible = CGRect(x: 8, y: 0, width: 1424, height: 900)
        // Running off the right edge, and off the left.
        #expect(TerritoryLabel.band(CGRect(x: 600, y: 40, width: 2000, height: 50), within: visible)
            == CGRect(x: 600, y: 40, width: 832, height: 50))
        #expect(TerritoryLabel.band(CGRect(x: -900, y: 40, width: 1200, height: 50), within: visible)
            == CGRect(x: 8, y: 40, width: 292, height: 50))
        // Only its width is cut: a band above the screen keeps its place.
        #expect(TerritoryLabel.band(CGRect(x: 100, y: -80, width: 300, height: 50), within: visible)
            == CGRect(x: 100, y: -80, width: 300, height: 50))
        // None of it on screen: the band as it is.
        let away = CGRect(x: 2000, y: 40, width: 300, height: 50)
        #expect(TerritoryLabel.band(away, within: visible) == away)
    }

    @Test("the chip's disclosure says each message once, under every sentence it explains")
    func disclosureGroups() {
        let problems = [noReader(.spend), noReader(.apps), SectionProblem(section: .network, kind: .tunnelUnreachable, message: "dial tcp: i/o timeout"), noReader(.policy)]
        let groups = ReadDetailsContent.groups(problems)
        #expect(groups.map(\.message) == [Self.raw, "dial tcp: i/o timeout"])
        #expect(groups[0].sentences.count == 3 && groups[1].sentences == ["network not read · tunnel unreachable"])
        let image = ImageRenderer(content: ReadDetailsContent(instance: read(problems).instances[0]).frame(width: 460)).cgImage
        #expect(image != nil)
    }

    // MARK: - F2: the figures whole

    @Test("a Mac window no smaller than its minimum draws a focused app full, and a framed card full, at one to one, as does a window smaller than any phone")
    func leastWholeWidth() {
        let world = read()
        // A Mac window at its minimum, with the HUD's regular insets: a
        // focused app is drawn at one to one, past the scale an app turns
        // full at (`MapLevels.full`), though its panel, 1120 × 740 at the
        // map's sizes here, is larger than this window, which shows a part
        // of it. An app's level goes by the scale, so its page is drawn at
        // the same size at each level on every screen; no least width
        // applies to it.
        let mac = WorldModel(world: world, store: nil)
        mac.viewportChanged(to: WorldScreen.minimumWindow)
        if let app = mac.geometry.apps.keys.min() {
            mac.focus(on: app)
            let drawn = mac.camera.screen(mac.geometry.apps[app] ?? .zero, in: WorldScreen.minimumWindow)
            let level = AppLevel(scale: mac.camera.scale, drawn: drawn.size, screenWidth: WorldScreen.minimumWindow.width)
            #expect(mac.camera.scale == 1 && level == .full, "\(app): \(drawn)")
        } else {
            Issue.record("the world has no app on the map")
        }
        // A card framed is drawn at one to one, past the scale a card
        // turns full at, as an app's panel does (`PanelLevel.card`): its
        // page laid out at its width and drawn whole, so no least width
        // applies to it either, there or in a window smaller than any
        // phone.
        let tiny = WorldModel(world: world, store: nil)
        tiny.layoutChanged(compact: true)
        tiny.viewportChanged(to: CGSize(width: 320, height: 300))
        for (model, screen) in [(mac, WorldScreen.minimumWindow), (tiny, CGSize(width: 320, height: 300))] {
            guard let instance = model.world.instances.first?.id else {
                Issue.record("the world has no instance")
                continue
            }
            model.toggleFarCast(instance)
            model.frameCard(.kernel)
            if let card = model.farcastSheet?.cards[.kernel] {
                let drawn = model.camera.screen(card, in: screen)
                let level = PanelLevel.card(scale: model.camera.scale, drawnWidth: drawn.width, screenWidth: screen.width)
                #expect(model.camera.scale == 1 && level == .full, "\(screen): \(model.camera.scale), \(level)")
            } else {
                Issue.record("\(screen): no TechnoCore card")
            }
        }
    }

    @Test(
        "on the Mac, an app's still frame is read as its full panel is: one button element with the same label, whose default action focuses the app",
        .enabled(if: LegendFilterTests.onTheMac, "NSHostingView's accessibility tree; an iOS test run has no window scene")
    )
    func stillFrameSpoken() throws {
        #if os(macOS)
        try HitTestTests.asAssistiveClient {
            // In a 1440 × 900 window, with 1120 × 740 panels: full at 0.4, a
            // still frame at 0.2 (`AppLevel`).
            let size = CGSize(width: 1440, height: 900)
            let model = WorldModel(world: try Fixtures.world(), store: nil)
            model.viewportChanged(to: size)
            let id = "atlas/home/photos"
            let photos = try #require(model.geometry.apps[id])
            var said: [AppLevel: String] = [:]
            for (scale, level) in [(MapLevels.full, AppLevel.full), (0.2, .still)] as [(CGFloat, AppLevel)] {
                try RenderHarness.put(model, at: CGPoint(x: photos.midX, y: photos.midY), scale: scale)
                let drawn = model.camera.screen(photos, in: size)
                try #require(AppLevel(scale: model.camera.scale, drawn: drawn.size, screenWidth: size.width) == level, "at \(scale)")
                model.focus = nil
                let tree = HitTestTests.Tree(WorldViewport(model: model, wallpapers: []), size: size)
                let found = tree.elements.filter { HitTestTests.Tree.label($0).hasPrefix("photos, home") }
                try #require(found.count == 1, "\(level): \(found.map(HitTestTests.Tree.label))")
                #expect(HitTestTests.Tree.role(found[0]) == NSAccessibility.Role.button.rawValue, "\(level)")
                #expect(HitTestTests.Tree.children(found[0]).isEmpty, "\(level): one element")
                said[level] = HitTestTests.Tree.label(found[0])
                // Its default action focuses the app, as a tap does.
                #expect((found[0] as AnyObject).accessibilityPerformPress?() == true, "\(level)")
                #expect(model.focus == id, "\(level)")
                tree.host.window.orderOut(nil)
                // The focus flies to the app; the next level starts from
                // the world, the flight ended.
                model.show(.world)
            }
            #expect(said[.still] != nil && said[.still] == said[.full], "\(said)")
        }
        #endif
    }

    @Test("VoiceOver hears every figure and every word of a FarCast card")
    func spokenSurface() throws {
        var world = read([noReader(.apps)])
        world.instances[0].spending.notMetered = ["data through the carrier", "bucket storage and operations"]
        let model = model(world)
        let kernel = try #require(model.index.apps["\(system)/technocore"])
        let summary = SystemSummary(app: kernel, model: model)
        let spoken = summary.spoken
        for fact in summary.facts {
            #expect(spoken.contains("\(fact.value) \(fact.label)"), "\(fact.label)")
        }
        #expect(spoken.contains("apps not read · \(Self.noReaderWhy)"))
        #expect(spoken.contains("Not metered: data through the carrier; bucket storage and operations."))
        #expect(spoken.hasSuffix(summary.text))
    }
}
