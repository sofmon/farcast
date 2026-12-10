import Foundation
import Testing
@testable import FarSightCore
import FarSightFixtures

/// FarCast's button as values (the spec's §3.5, §3.6 and §3.9): the four
/// dots, the ranked signals and their words, and what each card lifts on
/// the map (§4.7).
@Suite("FarCast's glance")
struct SystemGlanceTests {
    typealias Glance = SystemGlance

    static func glance(_ world: World, _ instance: String = "atlas") -> Glance {
        Glance(instanceID: instance, world: world, index: WorldIndex(world))
    }

    static func fixture(_ instance: String) throws -> Glance {
        glance(try Fixtures.world(), instance)
    }

    /// `world` with its first instance's component in `role` changed.
    static func changing(_ world: World, _ role: SystemRole, _ change: (inout Application) -> Void) -> World {
        var world = world
        for g in world.instances[0].groups.indices where world.instances[0].groups[g].isSystem {
            for a in world.instances[0].groups[g].apps.indices where world.instances[0].groups[g].apps[a].system == role {
                change(&world.instances[0].groups[g].apps[a])
            }
        }
        return world
    }

    /// `world` with an alert about atlas's component in `role`.
    static func alerting(
        _ world: World, _ role: SystemRole, _ kind: WorldAlert.Kind, _ title: String, _ severity: WorldAlert.Severity = .warning
    ) -> World {
        var world = world
        world.alerts.append(WorldAlert(
            id: "atlas/test-\(world.alerts.count)", kind: kind, severity: severity, title: title,
            subject: .app(SystemComponent.appID(role, in: "atlas"))
        ))
        return world
    }

    /// `world` with its first instance's `section` not read.
    static func failing(_ world: World, _ sections: SectionProblem.Section...) -> World {
        var world = world
        for section in sections {
            world.instances[0].problems.append(SectionProblem(section: section, kind: .tunnelUnreachable, message: "not reached"))
        }
        return world
    }

    static func unwatched(_ world: World) -> World {
        var world = world
        world.connections.removeAll { $0.kind == .watch }
        return world
    }

    static func withoutAlerts(_ world: World) -> World {
        var world = world
        world.alerts.removeAll()
        return world
    }

    static func healthy() throws -> World {
        try VectorTests.world("healthy")
    }

    @Test("atlas: four green dots in the order TechnoCore, DataSphere, FatLine, Shrike, and no signal")
    func atlasAllWell() throws {
        let glance = try Self.fixture("atlas")
        #expect(Glance.order == [.kernel, .storage, .boundary, .monitor])
        #expect(glance.dots.map(\.role) == Glance.order)
        #expect(glance.components.map(\.role) == Glance.order)
        #expect(glance.dots.allSatisfy { $0.shape == .filled && $0.tone == .running && !$0.ownSectionNotRead })
        #expect(glance.signals.isEmpty && glance.top == nil)
        #expect(glance.say(chipSays: []) == Glance.Said(phrase: nil, plusN: 0, outline: nil, badge: nil, worst: nil))
        #expect(Glance.order.map(Glance.name) == ["TechnoCore", "DataSphere", "FatLine", "Shrike"])
        #expect(Glance.order.map(Glance.symbol) == ["cpu", "cylinder.split.1x2", "shield.lefthalf.filled", "eye"])
        #expect(Glance.order.map(Glance.roleLine) == ["kernel · cost and resources", "storage and keys", "network boundary", "traffic monitor"])
    }

    @Test("borealis: DataSphere's dot is critical from its sealed alert, 'storage sealed', critical outline and badge; TechnoCore stays green, the cost alert being the instance's")
    func borealisSealed() throws {
        let glance = try Self.fixture("borealis")
        #expect(glance.dot(.storage) == Glance.Dot(role: .storage, shape: .filled, tone: .critical, ownSectionNotRead: false))
        #expect(glance.dot(.kernel) == Glance.Dot(role: .kernel, shape: .filled, tone: .running, ownSectionNotRead: false))
        #expect(glance.signals == [Glance.Signal(
            rank: 1, role: .storage, phrase: "storage sealed", tone: .critical, symbol: "lock.fill", outline: .critical, chipFact: nil
        )])
        let said = glance.say(chipSays: [])
        #expect(said.phrase == glance.top)
        #expect(said.plusN == 0 && said.outline == .critical && said.badge == .storage && said.worst == .critical)
    }

    @Test("a sealed title in the CLI's words gives 'storage sealed on N of M', an operator hold included")
    func sealScope() throws {
        let world = try VectorTests.world("sealed_replica")
        #expect(Self.glance(world).top?.phrase == "storage sealed on 1 of 2")
        var held = world
        let index = try #require(held.alerts.firstIndex { $0.kind == .sealed })
        held.alerts[index].title = "Storage is sealed on 1 of 2 replicas, 1 under an operator hold"
        #expect(Self.glance(held).top?.phrase == "storage sealed on 1 of 2")
        let scope = try #require(Glance.sealScope("Storage is sealed on 1 of 1 replica"))
        #expect(scope.n == 1 && scope.of == 1)
        #expect(Glance.sealScope("borealis storage: K1 sealed") == nil)
        #expect(Glance.sealScope("Storage is sealed on many of 2 replicas") == nil)
    }

    @Test("at the floor and a stale checkpoint are rank 1 on TechnoCore, and a chip that says them skips them, keeping the dot, the outline and the badge, and +N not counting them")
    func chipFacts() throws {
        let floor = Self.glance(try VectorTests.world("at_floor"))
        #expect(floor.top == Glance.Signal(
            rank: 1, role: .kernel, phrase: "at the floor", tone: .critical, symbol: "arrow.down.to.line", outline: .critical, chipFact: .atFloor
        ))
        let stale = Self.glance(try VectorTests.world("stale_checkpoint"))
        #expect(stale.top == Glance.Signal(
            rank: 1, role: .kernel, phrase: "checkpoint stale", tone: .critical, symbol: "clock.badge.exclamationmark",
            outline: .critical, chipFact: .checkpointStale
        ))

        // Both, and a stopped Shrike behind them.
        var world = Self.alerting(try VectorTests.world("at_floor"), .kernel, .checkpointStale, "The kernel has not checkpointed", .critical)
        world = Self.changing(Self.unwatched(world), .monitor) { $0.state = .stopped }
        let both = Self.glance(world)
        #expect(both.signals.map(\.phrase) == ["at the floor", "checkpoint stale", "Shrike stopped"])
        #expect(both.dot(.kernel)?.tone == .critical && both.dot(.kernel)?.shape == .filled)

        let saidNothing = both.say(chipSays: [])
        #expect(saidNothing.phrase?.phrase == "at the floor" && saidNothing.plusN == 2)
        let saidFloor = both.say(chipSays: [.atFloor])
        #expect(saidFloor.phrase?.phrase == "checkpoint stale" && saidFloor.plusN == 1)
        let saidBoth = both.say(chipSays: [.atFloor, .checkpointStale])
        #expect(saidBoth.phrase?.phrase == "Shrike stopped" && saidBoth.plusN == 0)
        for said in [saidNothing, saidFloor, saidBoth] {
            #expect(said.outline == .critical && said.badge == .kernel && said.worst == .critical)
        }
    }

    @Test("a stopped TechnoCore, DataSphere or FatLine is rank 2 and critical; a stopped Shrike is rank 4 and a warning")
    func stopped() throws {
        for role in [SystemRole.kernel, .storage, .boundary] {
            let glance = Self.glance(Self.changing(try Self.healthy(), role) { $0.state = .stopped })
            #expect(glance.top == Glance.Signal(
                rank: 2, role: role, phrase: "\(Glance.name(role)) stopped", tone: .critical, symbol: "pause.circle", outline: .critical, chipFact: nil
            ), "\(role)")
            #expect(glance.dot(role)?.shape == .filled && glance.dot(role)?.tone == .stopped, "\(role)")
        }
        let shrike = Self.glance(Self.changing(Self.unwatched(try Self.healthy()), .monitor) { $0.state = .stopped })
        #expect(shrike.top == Glance.Signal(
            rank: 4, role: .monitor, phrase: "Shrike stopped", tone: .warning, symbol: "pause.circle", outline: .warning, chipFact: nil
        ))
        #expect(shrike.dot(.monitor)?.shape == .filled && shrike.dot(.monitor)?.tone == .stopped)
    }

    @Test("unattributed denials say 'refusals not tied to an app', with no number")
    func unattributedDenials() throws {
        let glance = Self.glance(try VectorTests.world("unattributed_denial"))
        #expect(glance.top == Glance.Signal(
            rank: 3, role: .boundary, phrase: "refusals not tied to an app", tone: .warning, symbol: "xmark.shield.fill",
            outline: .warning, chipFact: nil
        ))
        #expect(glance.dot(.boundary)?.tone == .warning)
    }

    @Test("hosts omitted say the count from the title, one host in the singular")
    func hostsOmitted() throws {
        let world = try VectorTests.world("host_cap_exceeded")
        let glance = Self.glance(world)
        #expect(glance.top == Glance.Signal(
            rank: 3, role: .boundary, phrase: "7 hosts not drawn", tone: .warning, symbol: "ellipsis.circle.fill", outline: .warning, chipFact: nil
        ))
        var untold = world
        let index = try #require(untold.alerts.firstIndex { $0.kind == .hostsOmitted })
        untold.alerts[index].title = "some hosts are not drawn"
        #expect(Self.glance(untold).top?.phrase == "hosts not drawn")
        var one = world
        one.alerts[index].title = "1 host past the first 200 are not drawn"
        #expect(Self.glance(one).top?.phrase == "1 host not drawn")
    }

    @Test("one unmetered namespace is named, several are counted as one signal")
    func unmeteredNamespaces() throws {
        let world = try VectorTests.world("unmetered_namespace")
        let one = Self.glance(world)
        #expect(one.top == Glance.Signal(
            rank: 3, role: .kernel, phrase: "lab not metered", tone: .warning, symbol: "eye.slash.fill", outline: .warning, chipFact: nil
        ))
        let two = Self.glance(Self.alerting(world, .kernel, .unmeteredNamespace, "ci is not metered: its spending is not counted against the limit"))
        #expect(two.signals.filter { $0.rank == 3 }.map(\.phrase) == ["2 namespaces not metered"])
    }

    @Test("an alert kind this build does not know is its title, cut to 28 characters with an ellipsis, in its severity")
    func unknownKind() throws {
        let title = "The keyholder lost its quorum and cannot unseal"
        let warning = Self.glance(Self.alerting(try Self.healthy(), .storage, .unknown, title))
        #expect(warning.top == Glance.Signal(
            rank: 3, role: .storage, phrase: "The keyholder lost its quor…", tone: .warning, symbol: "exclamationmark.triangle.fill",
            outline: .warning, chipFact: nil
        ))
        #expect(warning.top?.phrase.count == 28)
        // A kind this build knows, on a component it is not about, is told
        // the same way.
        let critical = Self.glance(Self.alerting(try Self.healthy(), .kernel, .sealed, "Short title", .critical))
        #expect(critical.top?.phrase == "Short title")
        #expect(critical.top?.tone == .critical && critical.top?.outline == .critical && critical.top?.rank == 3)
        // Drawn through Display.message.
        let hostile = Self.glance(Self.alerting(try Self.healthy(), .boundary, .unknown, "pay\u{202E}pal"))
        #expect(hostile.top?.phrase == Display.message("pay\u{202E}pal"))
    }

    @Test("starting: 'FatLine starting · 1 of 2 ready', or 'FatLine starting' without counts")
    func starting() throws {
        let counted = Self.glance(Self.changing(try Self.healthy(), .boundary) {
            $0.state = .starting
            $0.ready = 1
            $0.desired = 2
        })
        #expect(counted.top == Glance.Signal(
            rank: 5, role: .boundary, phrase: "FatLine starting · 1 of 2 ready", tone: .warning, symbol: "hourglass", outline: .warning, chipFact: nil
        ))
        #expect(counted.dot(.boundary)?.shape == .filled && counted.dot(.boundary)?.tone == .warning)
        #expect(counted.states.contains("FatLine starting, 1 of 2 ready"))
        let uncounted = Self.glance(Self.changing(try Self.healthy(), .boundary) {
            $0.state = .starting
            $0.ready = nil
            $0.desired = nil
        })
        #expect(uncounted.top?.phrase == "FatLine starting")
    }

    @Test("an own section not read gives the warning ring, and rank 6 only in a read that otherwise worked; several are one signal")
    func ownSectionNotRead() throws {
        func rings(_ glance: Glance) -> [SystemRole] {
            glance.dots.filter(\.ownSectionNotRead).map(\.role)
        }
        func rankSix(_ glance: Glance) -> [Glance.Signal] {
            glance.signals.filter { $0.rank == 6 }
        }
        let network = Self.glance(Self.failing(try Self.healthy(), .network))
        #expect(rings(network) == [.boundary, .monitor])
        #expect(rankSix(network) == [Glance.Signal(
            rank: 6, role: .boundary, phrase: "network not read", tone: .secondary, symbol: nil, outline: nil, chipFact: nil
        )])

        let networkAndSeal = Self.glance(Self.failing(try Self.healthy(), .network, .seal))
        #expect(rings(networkAndSeal) == [.storage, .boundary, .monitor])
        #expect(rankSix(networkAndSeal).map(\.phrase) == ["2 sections not read"])
        #expect(rankSix(networkAndSeal).map(\.role) == [.storage])

        let readFailed = Self.glance(Self.failing(try Self.healthy(), .network, .seal, .read))
        #expect(rings(readFailed) == [.storage, .boundary, .monitor])
        #expect(rankSix(readFailed).isEmpty)

        let spend = Self.glance(Self.failing(try Self.healthy(), .spend))
        #expect(rings(spend) == [.kernel])
        #expect(rankSix(spend).isEmpty)
    }

    @Test("Shrike watches from its evidence: a current observed watch makes it running whatever its state")
    func shrikeEvidence() throws {
        let glance = Self.glance(Self.changing(try Self.healthy(), .monitor) { $0.state = .unknown })
        #expect(glance.dot(.monitor) == Glance.Dot(role: .monitor, shape: .filled, tone: .running, ownSectionNotRead: false))
        #expect(glance.component(.monitor)?.state == .running && glance.component(.monitor)?.watching == true)
        #expect(!glance.signals.contains { $0.rank == 9 })
        #expect(glance.component(.monitor)?.word == "watching")
    }

    @Test("Shrike running with the network read and no current watch is a hollow ring and 'Shrike not watching'; a stale watch is no watch")
    func shrikeNotWatching() throws {
        var stale = try Self.healthy()
        for i in stale.connections.indices where stale.connections[i].kind == .watch {
            stale.connections[i].isStale = true
        }
        for world in [Self.unwatched(try Self.healthy()), stale] {
            let glance = Self.glance(world)
            #expect(glance.dot(.monitor) == Glance.Dot(role: .monitor, shape: .hollow, tone: .running, ownSectionNotRead: false))
            #expect(glance.top == Glance.Signal(
                rank: 7, role: .monitor, phrase: "Shrike not watching", tone: .secondary, symbol: nil, outline: nil, chipFact: nil
            ))
            #expect(glance.component(.monitor)?.watching == false)
        }
    }

    @Test("with the network not read, Shrike is never 'not watching'")
    func shrikeNetworkNotRead() throws {
        let world = try VectorTests.world("tunnel_down")
        for glance in [Self.glance(world), Self.glance(Self.changing(world, .monitor) { $0.state = .running })] {
            #expect(!glance.signals.contains { $0.phrase == "Shrike not watching" })
            #expect(glance.dot(.monitor)?.shape != .hollow)
            #expect(glance.component(.monitor)?.word != "not watching")
        }
        let running = Self.glance(Self.changing(world, .monitor) { $0.state = .running })
        #expect(running.dot(.monitor)?.shape == .filled && running.dot(.monitor)?.tone == .running)
        #expect(running.component(.monitor)?.word == "running, watch not read")
    }

    @Test("not deployed is a hollow grey ring and rank 8")
    func notDeployed() throws {
        let rankEight = Glance.Signal(
            rank: 8, role: .kernel, phrase: "TechnoCore not deployed", tone: .secondary, symbol: "circle.dashed", outline: nil, chipFact: nil
        )
        // The vector also alerts that shop is not metered, on TechnoCore:
        // the alert colours the dot, and the state is still said.
        let world = try VectorTests.world("no_kernel")
        let alerted = Self.glance(world)
        #expect(alerted.dot(.kernel)?.shape == .filled && alerted.dot(.kernel)?.tone == .warning)
        #expect(alerted.signals.map(\.rank) == [3, 8])
        #expect(alerted.signals.last == rankEight)
        #expect(alerted.component(.kernel)?.word == "shop not metered")

        let quiet = Self.glance(Self.withoutAlerts(world))
        #expect(quiet.dot(.kernel) == Glance.Dot(role: .kernel, shape: .hollow, tone: .stopped, ownSectionNotRead: true))
        #expect(quiet.signals == [rankEight])
        #expect(quiet.component(.kernel)?.word == "not deployed")
    }

    @Test("a component whose state was not read while another's was: dashed ring and rank 9")
    func stateNotRead() throws {
        let glance = Self.glance(Self.changing(try Self.healthy(), .boundary) { $0.state = .unknown })
        #expect(glance.dot(.boundary) == Glance.Dot(role: .boundary, shape: .dashed, tone: .secondary, ownSectionNotRead: false))
        #expect(glance.signals.contains(Glance.Signal(
            rank: 9, role: .boundary, phrase: "FatLine state not read", tone: .secondary, symbol: nil, outline: nil, chipFact: nil
        )))
        // With no component's state read, none is singled out.
        var none = try Self.healthy()
        for role in SystemRole.allCases {
            none = Self.changing(Self.unwatched(none), role) { $0.state = .unknown }
        }
        let unread = Self.glance(none)
        #expect(unread.dots.allSatisfy { $0.shape == .dashed })
        #expect(!unread.signals.contains { $0.rank == 9 })
    }

    @Test("an instance never read: four dashed rings and no signal")
    func neverRead() throws {
        let listing = InstanceListing(
            name: "atlas", status: .running, cloudLogging: .systemOnly, recordedLimitCents: 15000,
            components: [.kernel: true, .boundary: true, .storage: false]
        )
        var instance = Instance.notYetRead(listing)
        instance.problems.append(SectionProblem(section: .spend, kind: .kernelAbsent, message: "no kernel"))
        let world = World(instances: [instance], source: .live)
        try world.validate()
        let glance = Self.glance(world)
        #expect(!glance.wasRead)
        #expect(glance.dots == Glance.order.map { Glance.Dot(role: $0, shape: .dashed, tone: .secondary, ownSectionNotRead: false) })
        #expect(glance.signals.isEmpty)
        #expect(glance.say(chipSays: []) == Glance.Said(phrase: nil, plusN: 0, outline: nil, badge: nil, worst: nil))
        #expect(glance.summary == "Not read yet.")
    }

    @Test("+N counts the further signals the row does not already say")
    func plusN() throws {
        var world = Self.changing(try Self.healthy(), .boundary) { $0.state = .stopped }
        world = Self.changing(world, .storage) { $0.state = .starting }
        world = Self.unwatched(world)
        let glance = Self.glance(world)
        #expect(glance.signals.map(\.phrase) == ["FatLine stopped", "DataSphere starting · 2 of 2 ready", "Shrike not watching"])
        let said = glance.say(chipSays: [])
        #expect(said.phrase?.phrase == "FatLine stopped" && said.plusN == 2)
        // A chip fact the row does not raise skips nothing.
        #expect(glance.say(chipSays: [.atFloor, .checkpointStale]) == said)
    }

    @Test("within a rank, components go in dot order")
    func dotOrder() throws {
        var world = Self.changing(try Self.healthy(), .boundary) { $0.state = .stopped }
        world = Self.changing(world, .kernel) { $0.state = .stopped }
        world = Self.changing(world, .storage) { $0.state = .stopped }
        let glance = Self.glance(world)
        #expect(glance.signals.map(\.phrase) == ["TechnoCore stopped", "DataSphere stopped", "FatLine stopped"])
        #expect(glance.say(chipSays: []).badge == .kernel)
    }

    @Test("the worst colour and the badge stand only for ranks 1 to 5")
    func worstOnlyForTheFirstFiveRanks() throws {
        let starting = Self.glance(Self.changing(try Self.healthy(), .boundary) {
            $0.state = .starting
            $0.ready = 1
            $0.desired = 2
        })
        #expect(starting.worst == .warning && starting.badge == .boundary)
        #expect(starting.hudSuffix == "FarCast: FatLine starting · 1 of 2 ready")

        for world in [Self.unwatched(try Self.healthy()), Self.withoutAlerts(try VectorTests.world("no_kernel")), Self.failing(try Self.healthy(), .network)] {
            let glance = Self.glance(world)
            #expect(glance.top != nil)
            #expect((glance.top?.rank ?? 0) > 5)
            #expect(glance.worst == nil && glance.badge == nil && glance.hudSuffix == nil)
            let said = glance.say(chipSays: [])
            #expect(said.worst == nil && said.badge == nil && said.outline == nil)
        }
        #expect(try Self.fixture("borealis").hudSuffix == "FarCast: storage sealed")
        #expect(try Self.fixture("atlas").hudSuffix == nil)
    }

    @Test("the tooltip says each component, an alert's title first, and VoiceOver hears it without '(F)'")
    func tooltip() throws {
        let atlas = try Self.fixture("atlas")
        #expect(atlas.tooltip == "FarCast in atlas: TechnoCore running · DataSphere running, not sealed · FatLine running · Shrike watching. Lays their cards over the instance (F).")
        #expect(atlas.spoken == "FarCast in atlas: TechnoCore running · DataSphere running, not sealed · FatLine running · Shrike watching. Lays their cards over the instance.")
        let borealis = try Self.fixture("borealis")
        #expect(borealis.tooltip == "FarCast in borealis: DataSphere: borealis storage: K1 sealed · TechnoCore running · FatLine running · Shrike watching. Lays their cards over the instance (F).")
        // What was not read is said so, never as a "not".
        let unread = Self.glance(Self.failing(try Self.healthy(), .network, .seal))
        #expect(unread.states == "TechnoCore running · DataSphere running, seal not read · FatLine running, network not read · Shrike running, watch not read")
    }

    @Test("the count says how many run, Shrike by its evidence, and 'Not read yet.' for an instance never read")
    func count() throws {
        #expect(try Self.fixture("atlas").summary == "4 of 4 running")
        #expect(try Self.fixture("borealis").summary == "4 of 4 running")
        let watching = Self.glance(Self.changing(try Self.healthy(), .monitor) { $0.state = .unknown })
        #expect(watching.summary == "4 of 4 running" && watching.running == 4)
        let stopped = Self.glance(Self.changing(try Self.healthy(), .boundary) { $0.state = .stopped })
        #expect(stopped.summary == "3 of 4 running")
        let listed = World(instances: [Instance.notYetRead(InstanceListing(name: "atlas", status: .running, recordedLimitCents: 15000))], source: .live)
        #expect(Self.glance(listed).summary == "Not read yet.")
    }

    @Test("what each card lifts")
    func lifts() throws {
        let atlas = try Self.fixture("atlas")
        #expect(atlas.lifted(.boundary).lines == ["e1", "e2", "e3", "e4", "e5", "e8", "e10", "e11"])
        #expect(atlas.lifted(.storage).lines == ["e11"])
        #expect(atlas.lifted(.monitor).lines == ["e5"])
        #expect(atlas.lifted(.kernel) == Glance.Lifts(lines: [], apps: []))
        #expect(atlas.lifted(.boundary).apps.isEmpty && atlas.lifted(.storage).apps.isEmpty && atlas.lifted(.monitor).apps.isEmpty)
        let borealis = try Self.fixture("borealis")
        #expect(borealis.lifted(.kernel) == Glance.Lifts(lines: [], apps: ["borealis/lab/renderer"]))
    }

    @Test("a component's word is its own top phrase, else its state")
    func words() throws {
        // A phrase that names the component is not its word: the menu puts
        // the name before it.
        let stopped = Self.glance(Self.changing(try Self.healthy(), .boundary) { $0.state = .stopped })
        #expect(stopped.component(.boundary)?.word == "stopped")
        let borealis = try Self.fixture("borealis")
        #expect(borealis.component(.storage)?.word == "storage sealed")
        #expect(borealis.component(.kernel)?.word == "running")
        #expect(borealis.component(.monitor)?.word == "watching")
        let atlas = try Self.fixture("atlas")
        #expect(atlas.components.map(\.word) == ["running", "running, not sealed", "running", "watching"])
    }
}
