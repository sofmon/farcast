import Foundation
import Testing
@testable import FarSightCore
import FarSightFixtures

/// The adapter against the CLI's own golden vectors: the documents
/// `farcast` prints, byte for byte, decoded as the Connected view decodes
/// them (ADR 0021 decision 7 and Verification 4).
@Suite("The CLI's vectors")
struct VectorTests {
    /// Every world vector present today. A new one in Go fails here until it
    /// gains an expectation.
    static let worldVectors = [
        "account_in_message.json", "anchor_expired.json", "anchor_expiring.json", "at_floor.json",
        "certificate_route.json", "checkpoint_version_skew.json", "cost_guard_stop.json",
        "cost_reached_stopped_apps.json", "drift.json",
        "error_not_found.json", "fallback_route.json", "healthy.json", "host_cap_exceeded.json",
        "hostile_host_name.json", "identity_unreadable.json", "keepers.json", "legacy_bare_keys.json", "mixed_evidence.json",
        "namespace_unread.json", "never_connected.json", "no_kernel.json", "nothing_read.json", "reader_missing.json",
        "release_incomplete.json", "removed_app_violation.json", "sealed_replica.json",
        "shared_app_name.json", "shared_app_name_namespaced.json", "stale_checkpoint.json", "stale_stop_record.json",
        "system_namespace_rows.json", "tunnel_down.json", "unattributed_denial.json", "unknown_provider.json",
        "unmetered_namespace.json",
    ]

    /// A world vector, read as the app reads `atlas`, and checked as the
    /// feed checks it.
    static func world(_ name: String) throws -> World {
        let world = try CLIDocuments.world(try Vectors.data("world/\(name).json"), asReadOf: "atlas").world
        try world.validate(asReadOf: "atlas", source: .live)
        return world
    }

    static func instance(_ world: World) throws -> Instance {
        try #require(world.instances.first)
    }

    static func line(_ world: World, to host: String) throws -> Connection {
        try #require(world.connections.first { $0.kind == .egress && $0.to == .host("atlas/\(host)") })
    }

    static let technocore = "atlas/farcast-system/technocore"
    static let fatline = "atlas/farcast-system/fatline"
    static let datasphere = "atlas/farcast-system/datasphere"

    @Test("every world vector is decoded and validates, or is refused with its kind")
    func everyWorldVectorIsDecodedOrRefused() throws {
        let names = try Vectors.names("world")
        #expect(names == Self.worldVectors)
        // The one envelope left since ADR 0023 M2.4: world's reader-related
        // refusals are each section's, never the whole document's.
        let refusals: [String: SectionProblem.Kind] = [
            "error_not_found.json": .notFound,
        ]
        for name in names {
            let data = try Vectors.data("world/\(name)")
            if let kind = refusals[name] {
                #expect(CLIDocuments.failure(data)?.kind == kind, "\(name)")
                #expect(failure { _ = try CLIDocuments.world(data, asReadOf: "atlas") }?.kind == kind, "\(name)")
                continue
            }
            let world = try CLIDocuments.world(data, asReadOf: "atlas").world
            #expect(world.source == .live, "\(name)")
            #expect(throws: Never.self, "\(name)") { try world.validate(asReadOf: "atlas", source: .live) }
        }
    }

    @Test("healthy: every section read, the replica named, spending split, every id prefixed")
    func healthy() throws {
        let document = try CLIDocuments.world(try Vectors.data("world/healthy.json"), asReadOf: "atlas")
        #expect(document.stamp == CLIStamp(version: "v0.0.0-vector", commit: "0e54eb1"))
        let world = try Self.world("healthy")
        let instance = try Self.instance(world)
        #expect(instance.problems.isEmpty)
        #expect(instance.status == .running)
        #expect(instance.cloudLogging == .systemOnly)
        #expect(instance.readAt == Date(timeIntervalSince1970: 1_794_477_600))
        #expect(instance.network?.replica == "fatline-5d8c7b9f4-x2k7q")
        #expect(instance.network?.fatlineReplicas == 2)
        #expect(instance.network?.since == Date(timeIntervalSince1970: 1_794_384_000))
        #expect(instance.caveats.isEmpty)

        let spending = instance.spending
        #expect(spending.confirmedCents == 464)
        #expect(spending.expectedCents == 1805)
        #expect(spending.totalCents == 2269)
        #expect(spending.limitCents == 5000)
        #expect(spending.recordedLimitCents == 5000)
        #expect(spending.hasConfirmation)
        #expect(spending.level == .ok)
        #expect(spending.notMetered.count == 5)

        let groups = instance.groups
        #expect(groups.map(\.id) == ["atlas/farcast-system", "atlas/shop"])
        #expect(groups[0].isSystem && groups[0].source == "FarCast")
        #expect(groups[0].apps.map(\.id) == SystemComponent.all.map { SystemComponent.appID($0.role, in: "atlas") })
        #expect(groups[0].apps.allSatisfy { $0.state == .running })
        #expect(groups[1].source == "github.com/example/shop · main at 4f2a9c1")
        let api = try #require(groups[1].apps.first { $0.name == "api" })
        #expect(api.id == "atlas/shop/api")
        #expect(api.monthCents == 825 && api.costNote == nil)
        #expect(api.role == "2 of 2 ready")

        let tunnel = try #require(world.connections.first { $0.kind == .tunnel })
        #expect(tunnel.from == .device("operator"))
        #expect(tunnel.to == .app(Self.fatline))
        #expect(tunnel.label == "you · this read")

        let stripe = try Self.line(world, to: "api.stripe.com")
        #expect(stripe.id == "atlas/egress:app:shop/api>host:api.stripe.com")
        #expect(stripe.from == .app("atlas/shop/api"))
        #expect(stripe.evidence == .observed)
        #expect(stripe.count == 120)
        #expect(stripe.label == "≥120 ok · ≥2 failed")
        #expect(try Self.line(world, to: "sentry.io").label == "declared · unused")

        let host = try #require(world.hosts.first { $0.name == "api.stripe.com" })
        #expect(host.id == "atlas/api.stripe.com" && host.instanceID == "atlas")
        #expect(host.note == "reached by shop/api")
        #expect(world.hosts.first { $0.name == "sentry.io" }?.note == "declared by shop/api, never used")

        let keeper = try #require(world.devices.first { $0.id == "atlas/phone" })
        #expect(keeper.health == .healthy)
        #expect(keeper.name == "phone" && keeper.note == "keeper for atlas")
        #expect(world.devices.first { $0.role == .operator }?.name == "This Mac")
        #expect(world.connections.contains { $0.kind == .keeper && $0.from == .device("atlas/phone") && $0.to == .app(Self.datasphere) })
        #expect(world.connections.contains { $0.kind == .watch && $0.label == "watches" })
        #expect(world.connections.filter { $0.kind == .storage }.allSatisfy { $0.label == "storage · wired, not counted" })

        let apps = instance.groups.flatMap(\.apps)
        #expect(apps.allSatisfy { $0.id.hasPrefix("atlas/") })
        #expect(world.connections.allSatisfy { $0.id.hasPrefix("atlas/") })
        #expect(world.alerts.isEmpty)
    }

    @Test("never_connected: no tunnel recorded, the seal skipped, nothing drawn between")
    func neverConnected() throws {
        let instance = try Self.instance(Self.world("never_connected"))
        let world = try Self.world("never_connected")
        #expect(instance.problem(in: .network)?.kind == .notConnected)
        #expect(instance.problem(in: .seal) == nil)
        #expect(instance.network == nil)
        #expect(world.connections.isEmpty)
        #expect(instance.groups.count == 1)
    }

    @Test("every world and instances vector is schema 3, the schema this build reads")
    func everyVectorIsSchemaThree() throws {
        struct Head: Decodable { let schema: Int? }
        #expect(CLIDocuments.schema == 3)
        for name in try Vectors.names("world") where name != "error_not_found.json" {
            #expect(try JSONDecoder().decode(Head.self, from: try Vectors.data("world/\(name)")).schema == 3, "\(name)")
        }
        #expect(try Vectors.names("instances") == ["certificate.json", "empty.json", "handoff.json", "pending.json", "unreadable.json"])
        for name in try Vectors.names("instances") {
            #expect(try JSONDecoder().decode(Head.self, from: try Vectors.data("instances/\(name)")).schema == 3, "\(name)")
        }
    }

    @Test("nothing_read: five problems, with the vector's kinds; spending not read")
    func nothingRead() throws {
        let instance = try Self.instance(Self.world("nothing_read"))
        #expect(instance.problems.map(\.section) == [.spend, .apps, .policy, .network, .seal])
        #expect(instance.problems.map(\.kind) == [.credentialRefused, .credentialRefused, .credentialRefused, .tunnelUnreachable, .tunnelUnreachable])
        #expect(!instance.spending.isRead)
        #expect(instance.spending.level == .unknown)
        #expect(instance.groups.flatMap(\.apps).filter { $0.system != nil }.allSatisfy { $0.state == .unknown })
    }

    @Test("reader_missing: no reader, so the three cluster sections are not read and the two through the tunnel are")
    func readerMissing() throws {
        let world = try Self.world("reader_missing")
        let instance = try Self.instance(world)
        #expect(instance.problems.map(\.section) == [.spend, .apps, .policy])
        #expect(instance.problems.allSatisfy { $0.kind == .credentialMissing })
        #expect(instance.problem(in: .network) == nil && instance.problem(in: .seal) == nil)
        #expect(instance.network?.replica == "fatline-5d8c7b9f4-x2k7q")
        #expect(!instance.spending.isRead)
        #expect(ProblemText.summary(instance.problems) == ["3 sections not read · credential missing"])
        // The message is the CLI's, as the vector holds it.
        struct Sections: Decodable {
            struct Status: Decodable {
                struct Problem: Decodable { let message: String }
                let error: Problem?
            }

            let spend: Status
        }
        struct Document: Decodable { let sections: Sections }
        let wire = try JSONDecoder().decode(Document.self, from: try Vectors.data("world/reader_missing.json")).sections
        #expect(instance.problem(in: .spend)?.message == wire.spend.error?.message)
        #expect(world.connections.contains { $0.kind == .tunnel })
    }

    @Test("namespace_unread: the group the reader may not read is marked forbidden, with no apps; the others read; the alert stays")
    func namespaceUnread() throws {
        struct Group: Decodable {
            struct Problem: Decodable { let kind: String, message: String }
            let namespace: String
            let appsError: Problem?

            enum CodingKeys: String, CodingKey {
                case namespace
                case appsError = "apps_error"
            }
        }
        struct Document: Decodable { let groups: [Group] }
        let wire = try JSONDecoder().decode(Document.self, from: try Vectors.data("world/namespace_unread.json")).groups
        let world = try Self.world("namespace_unread")
        let instance = try Self.instance(world)
        // The apps section was read: the mark is the group's, never the instance's.
        #expect(instance.problems.isEmpty)
        let lab = try #require(instance.groups.first { $0.namespace == "lab" })
        #expect(lab.appsProblem?.section == .apps)
        #expect(lab.appsProblem?.kind == .forbidden)
        #expect(lab.appsProblem?.message == wire.first { $0.namespace == "lab" }?.appsError?.message)
        #expect(lab.apps.isEmpty)
        #expect(lab.source == "repository not recorded on this Mac · not metered")
        #expect(ProblemText.groupNotRead(try #require(lab.appsProblem)) == "applications not read · forbidden")
        let shop = try #require(instance.groups.first { $0.namespace == "shop" })
        #expect(shop.appsProblem == nil)
        #expect(shop.apps.map(\.name) == ["api", "web"])
        #expect(shop.apps.allSatisfy { $0.state == .running })
        #expect(instance.groups.filter { $0.appsProblem != nil }.map(\.namespace) == ["lab"])
        let alert = try #require(world.alerts.first { $0.kind == .unmeteredNamespace })
        #expect(alert.id == "atlas/unmetered_namespace:component:kernel:lab")
        #expect(alert.subject == .app(Self.technocore))
    }

    @Test("release_incomplete: the instance may still be billing, and the alert is about it")
    func releaseIncomplete() throws {
        let world = try Self.world("release_incomplete")
        #expect(try Self.instance(world).status == .deleting)
        #expect(try Self.instance(world).problems.map(\.kind)
            == [.clusterUnreachable, .clusterUnreachable, .clusterUnreachable, .timeout, .timeout])
        let alert = try #require(world.alerts.first { $0.kind == .releaseIncomplete })
        #expect(alert.subject == .instance("atlas"))
        #expect(alert.severity == .critical)
        #expect(alert.id == "atlas/release_incomplete:instance")
    }

    @Test("sealed_replica: the sealed alert is on DataSphere")
    func sealedReplica() throws {
        let alert = try #require(try Self.world("sealed_replica").alerts.first { $0.kind == .sealed })
        #expect(alert.subject == .app(Self.datasphere))
    }

    @Test("stale_checkpoint: the checkpoint is stale, and the alert is on TechnoCore")
    func staleCheckpoint() throws {
        let world = try Self.world("stale_checkpoint")
        #expect(try Self.instance(world).spending.isCheckpointStale)
        let alert = try #require(world.alerts.first { $0.kind == .checkpointStale })
        #expect(alert.subject == .app(Self.technocore))
    }

    @Test("unmetered_namespace: the alert names the namespace and sits on TechnoCore; the group says it is not metered")
    func unmeteredNamespace() throws {
        let world = try Self.world("unmetered_namespace")
        let alert = try #require(world.alerts.first { $0.kind == .unmeteredNamespace })
        #expect(alert.id == "atlas/unmetered_namespace:component:kernel:lab")
        #expect(alert.subject == .app(Self.technocore))
        let lab = try #require(try Self.instance(world).groups.first { $0.namespace == "lab" })
        #expect(lab.source.hasSuffix("· not metered"))
        #expect(lab.source == "repository not recorded on this Mac · not metered")
        #expect(lab.apps.first?.costNote == "not metered")
        #expect(try Self.instance(world).caveats == ["storage wiring unknown for lab"])
    }

    @Test("checkpoint_version_skew: the spend section's problem is version skew")
    func checkpointVersionSkew() throws {
        #expect(try Self.instance(Self.world("checkpoint_version_skew")).problem(in: .spend)?.kind == .versionSkew)
    }

    @Test("shared_app_name: two apps of one name have no figure, and say why")
    func sharedAppName() throws {
        let webs = try Self.instance(Self.world("shared_app_name")).groups.flatMap(\.apps).filter { $0.name == "web" }
        #expect(webs.map(\.id) == ["atlas/blog/web", "atlas/shop/web"])
        for web in webs {
            #expect(web.monthCents == nil)
            #expect(web.costNote == "not told apart from an app of the same name")
        }
    }

    @Test("mixed_evidence: one line, counted and refused")
    func mixedEvidence() throws {
        let label = try Self.line(Self.world("mixed_evidence"), to: "api.stripe.com").label
        #expect(label.contains("ok") && label.contains("refused"))
        let host = try #require(try Self.world("mixed_evidence").hosts.first { $0.name == "api.stripe.com" })
        #expect(host.note.contains("also written API.Stripe.com."))
    }

    @Test("drift: a host the policy does not declare is said so, and alerted")
    func drift() throws {
        let world = try Self.world("drift")
        #expect(try Self.line(world, to: "tracker.example").label.contains("not declared"))
        #expect(try Self.line(world, to: "old-cdn.example").label.contains("no longer declared"))
        #expect(try Self.line(world, to: "old-cdn.example").isStale)
        #expect(world.alerts.contains { $0.kind == .drift && $0.subject == .app("atlas/shop/api") })
    }

    @Test("unattributed_denial and system_namespace_rows: the alert is on FatLine")
    func unattributedDenials() throws {
        for name in ["unattributed_denial", "system_namespace_rows"] {
            let world = try Self.world(name)
            let alert = try #require(world.alerts.first { $0.kind == .unattributedDenials }, "\(name)")
            #expect(alert.subject == .app(Self.fatline), "\(name)")
        }
        #expect(try Self.instance(Self.world("system_namespace_rows")).caveats.count == 1)
    }

    @Test("hostile_host_name: the adapter keeps the bytes, and Display escapes them as Go does")
    func hostileHostName() throws {
        let world = try Self.world("hostile_host_name")
        let host = try #require(world.hosts.first { $0.name.unicodeScalars.contains("\u{202E}") })
        #expect(host.name == "pay\u{202E}pal\u{9B}.example")
        #expect(Display.name(host.name) == "pay\\u202epal\\u009b.example")
        let line = try #require(world.connections.first { $0.to == .host(host.id) })
        #expect(line.evidence == .denied)
        for drawn in [Display.name(line.label), Display.name(host.note), Display.name(host.name)] {
            #expect(!drawn.unicodeScalars.contains { $0 == "\u{202E}" || (0x80...0x9F).contains($0.value) }, "\(drawn)")
        }
    }

    @Test("host_cap_exceeded: 200 hosts, and an alert for the rest")
    func hostCapExceeded() throws {
        let world = try Self.world("host_cap_exceeded")
        #expect(world.hosts.count == 200)
        let alert = try #require(world.alerts.first { $0.kind == .hostsOmitted })
        #expect(alert.subject == .app(Self.fatline))
    }

    @Test("keepers: each keeper's health, and alerts on the devices that need attention")
    func keepers() throws {
        let world = try Self.world("keepers")
        let health = Dictionary(uniqueKeysWithValues: world.devices.map { ($0.id, $0.health) })
        #expect(health == ["atlas/laptop": .expired, "atlas/nas": .unseen, "atlas/phone": .healthy, "operator": .healthy])
        #expect(world.devices.first { $0.id == "atlas/laptop" }?.note == "keeper for atlas · leaf expired")
        #expect(world.devices.first { $0.id == "atlas/nas" }?.note == "keeper for atlas · not seen for a day")
        let subjects = Set(world.alerts.filter { $0.kind == .keeper }.map(\.subject))
        #expect(subjects == [.device("atlas/laptop"), .device("atlas/nas")])
        #expect(try Self.instance(world).network?.fatlineReplicas == 1)
    }

    @Test("removed_app_violation: an app the monitor names but the cluster does not run")
    func removedAppViolation() throws {
        let world = try Self.world("removed_app_violation")
        let worker = try #require(try Self.instance(world).groups.flatMap(\.apps).first { $0.name == "worker" })
        #expect(worker.state == .notDeployed)
        #expect(try Self.instance(world).caveats.count == 1)
        #expect(try Self.line(world, to: "queue.example").label == "≥3 refused")
        #expect(try Self.line(world, to: "queue.example").count == 3)
    }

    @Test("account_in_message: the CLI's messages are carried as they are; the adapter escapes nothing")
    func accountInMessage() throws {
        struct Sections: Decodable {
            struct Status: Decodable {
                struct Problem: Decodable { let message: String }
                let error: Problem?
            }

            let spend: Status, apps: Status, policy: Status
        }
        struct Document: Decodable { let sections: Sections }
        let wire = try JSONDecoder().decode(Document.self, from: try Vectors.data("world/account_in_message.json")).sections
        let instance = try Self.instance(Self.world("account_in_message"))
        #expect(instance.problem(in: .spend)?.message == wire.spend.error?.message)
        #expect(instance.problem(in: .apps)?.message == wire.apps.error?.message)
        #expect(instance.problem(in: .policy)?.message == wire.policy.error?.message)
        #expect(instance.problem(in: .policy)?.message.contains("\n") == true)
        #expect(instance.problem(in: .spend)?.kind == .clusterRejected)
        #expect(instance.problem(in: .apps)?.kind == .forbidden)
        #expect(instance.problem(in: .policy)?.kind == .unauthorized)
        #expect(instance.network?.fatlineReplicas == nil)
    }

    @Test("tunnel_down: nothing through the tunnel was read, and no tunnel is drawn")
    func tunnelDown() throws {
        let world = try Self.world("tunnel_down")
        let instance = try Self.instance(world)
        #expect(instance.network == nil)
        #expect(instance.problem(in: .network)?.kind == .tunnelUnreachable)
        #expect(instance.problem(in: .seal)?.kind == .tunnelUnreachable)
        #expect(!world.connections.contains { $0.kind == .tunnel })
    }

    @Test("tunnel_down: a line only declared says its use was not read, and its host likewise, never unused")
    func tunnelDownDeclaredUse() throws {
        let world = try Self.world("tunnel_down")
        for host in ["api.stripe.com", "sentry.io"] {
            #expect(try Self.line(world, to: host).label == "declared · use not read", "\(host)")
            #expect(world.hosts.first { $0.name == host }?.note == "declared by shop/api, use not read", "\(host)")
        }
        #expect(!world.connections.contains { $0.label.contains("unused") })
        #expect(!world.hosts.contains { $0.note.contains("never used") })
        // Read, and nothing counted: unused, as before.
        let healthy = try Self.world("healthy")
        #expect(try Self.line(healthy, to: "sentry.io").label == "declared · unused")
    }

    @Test("cost_reached_stopped_apps: a critical cost alert, and the stopped apps as the vector has them")
    func costReachedStoppedApps() throws {
        let world = try Self.world("cost_reached_stopped_apps")
        let alert = try #require(world.alerts.first { $0.kind == .cost })
        #expect(alert.severity == .critical)
        #expect(alert.subject == .instance("atlas"))
        let shop = try #require(try Self.instance(world).groups.first { $0.namespace == "shop" })
        #expect(shop.apps.allSatisfy { $0.state == .stopped && $0.stopReason == nil })
        #expect(try Self.instance(world).spending.level == .reached)
        #expect(try Self.instance(world).spending.caveats.count == 1)
    }

    @Test("cost_guard_stop: the app the kernel recorded stopping says the cost guard; one it did not, no reason")
    func costGuardStop() throws {
        let instance = try Self.instance(Self.world("cost_guard_stop"))
        let shop = try #require(instance.groups.first { $0.namespace == "shop" })
        let api = try #require(shop.apps.first { $0.name == "api" })
        let web = try #require(shop.apps.first { $0.name == "web" })
        #expect(api.state == .stopped && api.stopReason == "stopped by the cost guard")
        #expect(web.state == .stopped && web.stopReason == nil)
        #expect(instance.spending.atFloor == false && instance.spending.floor == nil)
        #expect(instance.spending.level == .reached)
    }

    @Test("stale_stop_record: a record for an app running again labels nothing")
    func staleStopRecord() throws {
        let world = try Self.world("stale_stop_record")
        let apps = try Self.instance(world).groups.flatMap(\.apps).filter { $0.system == nil }
        #expect(!apps.isEmpty)
        #expect(apps.allSatisfy { $0.state == .running && $0.stopReason == nil })
        #expect(world.alerts.isEmpty)
    }

    @Test("at_floor: the floor on TechnoCore, critical, with what still burns and the levers")
    func atFloor() throws {
        let world = try Self.world("at_floor")
        let instance = try Self.instance(world)
        let spending = instance.spending
        #expect(spending.atFloor == true)
        let floor = try #require(spending.floor)
        #expect(floor.since == Date(timeIntervalSince1970: 1_794_472_200))
        #expect(floor.stillBurningMonthCents == 5703)
        #expect(floor.levers == ["drop the load-balancer carrier", "release the instance"])
        let alert = try #require(world.alerts.first { $0.kind == .atFloor })
        #expect(alert.severity == .critical)
        #expect(alert.subject == .app(Self.technocore))
        #expect(alert.id == "atlas/at_floor:component:kernel")
        #expect(alert.title.contains("drop the load-balancer carrier, or release the instance"))
        // The cost alert keeps its own rule beside it.
        #expect(world.alerts.contains { $0.kind == .cost && $0.severity == .critical })
        let shop = try #require(instance.groups.first { $0.namespace == "shop" })
        #expect(shop.apps.allSatisfy { $0.state == .stopped && $0.stopReason == "stopped by the cost guard" })
    }

    @Test("legacy_bare_keys: an older kernel's checkpoint reads, each figure its app's, and its silence is said")
    func legacyBareKeys() throws {
        let instance = try Self.instance(Self.world("legacy_bare_keys"))
        #expect(instance.problem(in: .spend) == nil)
        #expect(instance.spending.atFloor == nil && instance.spending.floor == nil)
        let api = try #require(instance.groups.flatMap(\.apps).first { $0.id == "atlas/shop/api" })
        #expect(api.monthCents == 825 && api.costNote == nil)
        #expect(instance.spending.caveats.count == 2)
        #expect(instance.spending.caveats.contains { $0.contains("before the kernel recorded namespaces") })
        #expect(instance.spending.caveats.contains { $0.contains("keeps no record of what it stops") })
    }

    @Test("shared_app_name_namespaced: two namespaces' web, each with its own figure")
    func sharedAppNameNamespaced() throws {
        let instance = try Self.instance(Self.world("shared_app_name_namespaced"))
        let webs = instance.groups.flatMap(\.apps).filter { $0.name == "web" }
        #expect(webs.map(\.id) == ["atlas/blog/web", "atlas/shop/web"])
        #expect(webs.map(\.monthCents) == [309, 206])
        #expect(webs.allSatisfy { $0.costNote == nil })
        #expect(instance.spending.caveats.isEmpty)
    }

    @Test("no_kernel: spending not read, so no app has a figure, and says why")
    func noKernel() throws {
        let instance = try Self.instance(Self.world("no_kernel"))
        #expect(instance.problem(in: .spend)?.kind == .kernelAbsent)
        let shop = try #require(instance.groups.first { $0.namespace == "shop" })
        #expect(shop.apps.allSatisfy { $0.monthCents == nil && $0.costNote == "spending not read" })
        #expect(shop.source.hasSuffix(" · not metered"))
        #expect(instance.groups[0].apps.first { $0.system == .kernel }?.state == .notDeployed)
    }

    @Test("a component's image version and Go release come through as the CLI wrote them, and null stays nil")
    func componentVersions() throws {
        func component(_ vector: String, _ role: SystemRole) throws -> Application {
            let instance = try Self.instance(Self.world(vector))
            return try #require(instance.groups.first(where: \.isSystem)?.apps.first { $0.system == role })
        }
        let expected: [(vector: String, role: SystemRole, version: String?, go: String?)] = [
            ("healthy", .kernel, "sha256:333333333333", "go1.27.5"),
            ("healthy", .boundary, "sha256:111111111111", "go1.27.4"),
            ("healthy", .monitor, "sha256:222222222222", "go1.27.4"),
            ("healthy", .storage, "sha256:444444444444", "go1.27.4"),
            // This Mac's record names no Go release for the image it runs.
            ("drift", .boundary, "sha256:111111111111", nil),
            // Not deployed: no image, so neither.
            ("no_kernel", .kernel, nil, nil),
        ]
        for row in expected {
            let app = try component(row.vector, row.role)
            #expect(app.version == row.version, "\(row.vector) \(row.role)")
            #expect(app.go == row.go, "\(row.vector) \(row.role)")
        }
        // The fixture carries neither, for any app.
        let fixture = try Fixtures.world()
        let apps = fixture.instances.flatMap(\.groups).flatMap(\.apps)
        #expect(!apps.isEmpty)
        #expect(apps.allSatisfy { $0.version == nil && $0.go == nil })
    }

    @Test("the instances vectors: an empty listing, and one with unreadable records")
    func instancesVectors() throws {
        let empty = try CLIDocuments.instances(try Vectors.data("instances/empty.json"))
        #expect(empty.instances.isEmpty && empty.pending.isEmpty && empty.readableNames.isEmpty)
        #expect(empty.stamp == CLIStamp(version: "v0.0.0-vector", commit: "0e54eb1"))

        let listing = try CLIDocuments.instances(try Vectors.data("instances/unreadable.json"))
        #expect(listing.stamp == CLIStamp(version: "v0.0.0-vector", commit: "0e54eb1"))
        #expect(listing.instances.map(\.name) == ["atlas", "broken", "empty", "lab"])
        let atlas = listing.instances[0], broken = listing.instances[1], blank = listing.instances[2], lab = listing.instances[3]
        #expect(atlas.reader == .granted)
        #expect(atlas.status == .running && atlas.cloudLogging == .systemOnly)
        #expect(atlas.components == [.boundary: true, .kernel: true, .storage: true])
        #expect(atlas.components[.monitor] == nil)
        #expect(atlas.recordedLimitCents == 5000 && atlas.problem == nil)
        for unreadable in [broken, blank] {
            #expect(unreadable.problem?.section == .record)
            #expect(unreadable.problem?.kind == .recordUnreadable)
            #expect(unreadable.status == .unknown && unreadable.components.isEmpty)
            #expect(unreadable.reader == nil)
        }
        #expect(lab.status == .provisioning && lab.cloudLogging == .unverified)
        #expect(lab.reader == ReaderState.none)
        #expect(lab.components == [.boundary: false, .monitor: false, .kernel: false, .storage: false])
        #expect(lab.recordedLimitCents == 1250)
        // What each record does not show up: nothing of a whole FarCast,
        // every part of one whose create is under way, and nothing said of
        // one that could not be read.
        #expect(atlas.missing == [])
        #expect(lab.missing == ["cluster", "carrier", "fatline", "reader", "technocore", "keyholder"])
        #expect(broken.missing == nil && blank.missing == nil)
        // The identity of the records `install` and `reader init` write; an
        // unreadable record has none.
        #expect(atlas.identity == InstanceIdentity(readerRoute: .uploadedKey, writerRoute: .googleMadeKey, roles: [.reader], anchor: .noAnchor))
        #expect(lab.identity == InstanceIdentity(readerRoute: .uploadedKey, writerRoute: .googleMadeKey, roles: [], anchor: .noAnchor))
        #expect(broken.identity == nil && blank.identity == nil)
        // Whether a cluster may be there is said of one that could not be
        // read too: nobody knows that none is.
        #expect(listing.instances.map(\.clusterAsked) == [true, true, true, true])
        #expect(try Self.keys("instances/unreadable.json", "instances")[1][""] == ["busy", "cluster_asked", "error", "name"])
        #expect(listing.pending.isEmpty)
        #expect(listing.readableNames == ["atlas", "broken", "empty", "lab"])
    }

    @Test("the version vector: the stamp the app checks its own commit against")
    func versionVector() throws {
        #expect(try CLIDocuments.version(try Vectors.data("version/version.json")) == CLIStamp(version: "v0.0.0-vector", commit: "0e54eb1"))
    }

    @Test("every error kind the CLI can send maps to one the map knows, and every kind the map knows is sent")
    func everyErrorKindMaps() throws {
        struct Kinds: Decodable { let kinds: [String] }
        let wire = try JSONDecoder().decode(Kinds.self, from: try Vectors.data("kinds/kinds.json")).kinds
        #expect(wire.count == 32)
        #expect(wire.contains("credential_expired"))
        #expect(!wire.contains { ["kubectl_missing", "kubectl_failed", "gcloud_mismatch", "gcloud_signed_out", "auth_tool_missing", "not_migrated"].contains($0) })
        let mapped = wire.map(CLIDocuments.kind)
        #expect(!mapped.contains(.unknown))
        #expect(Set(mapped) == Set(SectionProblem.Kind.allCases).subtracting([.unknown]))
        #expect(Set(mapped).count == wire.count)
    }

    // MARK: - ADR 0024 M3b.12: the identity

    @Test("every alert a world vector raises is of a kind this build knows, and only fallback_route's vector raises the fallback alert")
    func everyAlertKindIsKnown() throws {
        for name in try Vectors.names("world") where name != "error_not_found.json" {
            let world = try Self.world(String(name.dropLast(".json".count)))
            #expect(!world.alerts.contains { $0.kind == .unknown }, "\(name)")
            #expect(world.alerts.contains { $0.kind == .fallbackRoute } == (name == "fallback_route.json"), "\(name)")
        }
    }

    @Test("certificate_route: both roles on the certificate route, the providers read, nothing to say")
    func certificateRoute() throws {
        let world = try Self.world("certificate_route")
        let instance = try Self.instance(world)
        #expect(instance.problems.isEmpty)
        #expect(world.alerts.isEmpty)
        #expect(ProblemText.summary(instance.problems).isEmpty)
    }

    @Test("anchor_expiring: a warning on the instance, by role, never on this Mac's device")
    func anchorExpiring() throws {
        let world = try Self.world("anchor_expiring")
        #expect(try Self.instance(world).problems.isEmpty)
        let alert = try #require(world.alerts.first)
        #expect(world.alerts.count == 1)
        #expect(alert.kind == .anchorExpiring)
        #expect(alert.severity == .warning)
        #expect(alert.subject == .instance("atlas"))
        #expect(alert.id == "atlas/anchor_expiring:instance:writer")
        #expect(alert.title == "This machine's writer anchor ends in 30 days")
        #expect(world.devices.first { $0.role == .operator }?.health == .healthy)
    }

    @Test("anchor_expired: the cluster and identity sections credential expired on the certificate route, said with the renewal; the alert critical")
    func anchorExpired() throws {
        let world = try Self.world("anchor_expired")
        let instance = try Self.instance(world)
        #expect(instance.problems.map(\.section) == [.spend, .apps, .policy, .identity])
        #expect(instance.problems.allSatisfy { $0.kind == .credentialExpired && $0.readerRoute == .certificate })
        #expect(instance.problem(in: .spend)?.sentence
            == "spending not read · credential expired — this Mac's enrolment has ended; a human paste renews it, "
            + "with farcast device renew from a later FarCast")
        #expect(instance.problem(in: .identity)?.sentence.hasPrefix("identity not read · credential expired — ") == true)
        #expect(ProblemText.summary(instance.problems) == ["4 sections not read · credential expired"])
        let alert = try #require(world.alerts.first)
        #expect(world.alerts.count == 1)
        #expect(alert.kind == .anchorExpired && alert.severity == .critical)
        #expect(alert.subject == .instance("atlas"))
        #expect(alert.id == "atlas/anchor_expired:instance:reader")
    }

    @Test("unknown_provider: a critical alert on the instance, never a device")
    func unknownProvider() throws {
        let world = try Self.world("unknown_provider")
        #expect(try Self.instance(world).problems.isEmpty)
        let alert = try #require(world.alerts.first)
        #expect(world.alerts.count == 1)
        #expect(alert.kind == .unknownProvider && alert.severity == .critical)
        #expect(alert.subject == .instance("atlas"))
        #expect(alert.id == "atlas/unknown_provider:instance")
        #expect(!world.alerts.contains { if case .device = $0.subject { true } else { false } })
    }

    @Test("identity_unreadable: the identity section forbidden, said as IAM's, with the pool viewer grant")
    func identityUnreadable() throws {
        let world = try Self.world("identity_unreadable")
        let instance = try Self.instance(world)
        let problem = try #require(instance.problems.first)
        #expect(instance.problems.count == 1)
        #expect(problem.section == .identity && problem.kind == .forbidden && problem.readerRoute == .certificate)
        #expect(problem.sentence == "identity not read · forbidden — the reader may not list the pool's providers; "
            + "check the setup's pool viewer grant; IAM changes can take 7 minutes or longer")
        #expect(ProblemText.summary(instance.problems) == ["identity not read · forbidden"])
        #expect(world.alerts.isEmpty)
    }

    @Test("fallback_route: install's record, its reader on none, said with the reader's steps; the identity skipped; the writer's alert a warning on the instance")
    func fallbackRoute() throws {
        let world = try Self.world("fallback_route")
        let instance = try Self.instance(world)
        #expect(instance.problems.map(\.section) == [.spend, .apps, .policy])
        #expect(instance.problems.allSatisfy { $0.kind == .credentialMissing && $0.readerRoute == .noRoute })
        #expect(instance.problem(in: .spend)?.sentence == "spending not read · credential missing — set up the instance's reader "
            + "in a terminal: farcast reader init <instance>, the printed Cloud Shell script, reader record and reader grant; "
            + "farcast instances shows the reader's state")
        #expect(instance.problem(in: .identity) == nil)
        let alert = try #require(world.alerts.first)
        #expect(world.alerts.count == 1)
        #expect(alert.kind == .fallbackRoute)
        #expect(alert.severity == .warning)
        #expect(alert.subject == .instance("atlas"))
        #expect(alert.id == "atlas/fallback_route:instance:writer")
        #expect(alert.title == "This instance's writer is a key Google made, which does not expire until it is deleted")
        #expect(!world.alerts.contains { if case .device = $0.subject { true } else { false } })
    }

    @Test("the fallback vectors carry the uploaded reader's route on their section problems, and today's words")
    func fallbackRouteOnProblems() throws {
        let instance = try Self.instance(Self.world("reader_missing"))
        #expect(instance.problems.allSatisfy { $0.readerRoute == .uploadedKey })
        #expect(instance.problem(in: .spend)?.sentence
            == ProblemText.sentence(.spend, .credentialMissing))
        let nothing = try Self.instance(Self.world("nothing_read"))
        #expect(nothing.problems.allSatisfy { $0.readerRoute == .uploadedKey })
        #expect(nothing.problem(in: .spend)?.sentence == ProblemText.sentence(.spend, .credentialRefused))
    }

    /// A listing's entry or pending entry, as Go wrote it, for the keys it
    /// holds.
    static func keys(_ path: String, _ list: String) throws -> [[String: [String]]] {
        let object = try #require(try JSONSerialization.jsonObject(with: try Vectors.data(path)) as? [String: Any])
        let entries = try #require(object[list] as? [[String: Any]])
        return entries.map { entry in
            var keys: [String: [String]] = ["": entry.keys.sorted()]
            if let identity = entry["identity"] as? [String: Any] {
                keys["identity"] = identity.keys.sorted()
                keys["routes"] = (identity["routes"] as? [String: Any])?.keys.sorted()
            }
            return keys
        }
    }

    @Test("instances/pending.json: each pending entry its kind, state and age by the listing's own time; stale passed through; the errored ones a name and a problem")
    func pendingVector() throws {
        let listing = try CLIDocuments.instances(try Vectors.data("instances/pending.json"))
        #expect(listing.instances.map(\.name) == ["atlas"])
        #expect(listing.instances[0].identity == InstanceIdentity(readerRoute: .uploadedKey, writerRoute: .googleMadeKey, roles: [.reader, .writer], anchor: .noAnchor))
        let pending = listing.pending
        #expect(pending.map(\.name) == ["beacon", "comet", "delta", "ember", "finch"])
        #expect(pending.map(\.kind) == [.install, .install, .deviceAdd, .unknown, .unknown])
        #expect(pending.map(\.state) == [.keysMade, .setupShown, .coordinatesReceived, .unknown, .unknown])
        #expect(pending.map(\.ageDays) == [1, 8, 2, nil, nil])
        #expect(pending.map(\.stale) == [false, true, false, false, false])
        // Another farcast was at work on two of them, one of which cannot be
        // read.
        #expect(pending.map(\.busy) == [false, true, false, false, true])
        #expect(listing.instances.map(\.busy) == [false])
        #expect(pending.map(\.since) == [
            Date(timeIntervalSince1970: 1_794_391_200), Date(timeIntervalSince1970: 1_793_786_400),
            Date(timeIntervalSince1970: 1_794_304_800), nil, nil,
        ])
        for entry in pending.prefix(3) {
            #expect(entry.problem == nil, "\(entry.name)")
        }
        let ember = pending[3]
        #expect(ember.problem?.section == .record && ember.problem?.kind == .recordUnreadable)
        #expect(ember.problem?.message.hasPrefix("pending/ember/pending.yaml") == true)
        #expect(ember.problem?.readerRoute == nil)
        // An entry whose pending.yaml is gone is no unreadable one: only its
        // removal is left, and the wizard offers that, once the farcast that
        // is at work on it is done.
        var finch = pending[4]
        #expect(finch.problem?.section == .record && finch.problem?.kind == .pendingUnrecorded)
        #expect(pending.map { InstallResume($0) } == [
            .showSetup, .atWork, .explain(.deviceAdd), .explain(.unreadable), .atWork,
        ])
        finch.busy = false
        #expect(InstallResume(finch) == .removeOnly)
        #expect(pending.map(\.note) == [
            "pending install · keys made · 1 day",
            "pending install · setup shown · 8 days · stale",
            "pending device add · coordinates received · 2 days",
            nil, nil,
        ])
        // Pending names are never read.
        #expect(listing.readableNames == ["atlas"])
        // Go wrote an errored entry as its name, `busy` and its error alone,
        // and every other entry with its six keys.
        #expect(try Self.keys("instances/pending.json", "pending").map { $0[""] ?? [] } == [
            ["busy", "kind", "name", "since", "stale", "state"], ["busy", "kind", "name", "since", "stale", "state"],
            ["busy", "kind", "name", "since", "stale", "state"], ["busy", "error", "name"], ["busy", "error", "name"],
        ])
    }

    @Test("instances/certificate.json: routes, roles and anchor through the tables; the identity holds exactly its three keys")
    func certificateVector() throws {
        let listing = try CLIDocuments.instances(try Vectors.data("instances/certificate.json"))
        #expect(listing.pending.isEmpty)
        #expect(listing.instances.map(\.name) == ["atlas", "beacon"])
        #expect(listing.instances[0].identity == InstanceIdentity(readerRoute: .certificate, writerRoute: .certificate, roles: [.reader, .writer], anchor: .expiring))
        #expect(listing.instances[1].identity == InstanceIdentity(readerRoute: .certificate, writerRoute: .noRoute, roles: [.reader], anchor: .ok))
        #expect(listing.instances.allSatisfy { $0.reader == .granted && $0.problem == nil })
        // beacon's kernel was deployed and its apply failed, which only
        // `missing` tells.
        #expect(listing.instances.map(\.missing) == [[], ["technocore"]])
        #expect(listing.instances.map(\.busy) == [false, true])
        #expect(listing.instances.map(\.clusterAsked) == [true, true])
        #expect(listing.instances[1].components[.kernel] == true)
        // JSONDecoder passes over a key it does not decode, so a key Go
        // added by mistake, an ID say, would never show here: the keys are
        // held to the three, and the routes to the two.
        for name in ["certificate.json", "handoff.json", "pending.json", "unreadable.json"] {
            for entry in try Self.keys("instances/\(name)", "instances") where entry["identity"] != nil {
                #expect(entry["identity"] == ["anchor", "roles", "routes"], "\(name)")
                #expect(entry["routes"] == ["reader", "writer"], "\(name)")
            }
        }
        #expect(ReaderStep.next(for: listing.instances[0])?.note == "reader granted · this Mac's anchor ends within 45 days; a human paste renews it")
        #expect(ReaderStep.writer(for: listing.instances[0]) == "writer: certificate")
        #expect(ReaderStep.next(for: listing.instances[1]) == ReaderStep(note: "reader granted", tone: .settled))
        #expect(ReaderStep.writer(for: listing.instances[1]) == "writer: none on this Mac")
    }

    @Test("instances/handoff.json: a cluster may bill unless farcast says that none was asked for, whatever the status is and what stands beside the record")
    func handOffVector() throws {
        let document = try CLIDocuments.instances(try Vectors.data("instances/handoff.json"))
        #expect(document.instances.map(\.name) == ["alder", "birch", "cedar"])
        #expect(document.instances.map(\.status) == [.deleting, .deleting, .provisioning])
        #expect(document.instances.map(\.clusterAsked) == [true, false, false])
        #expect(document.pending.map(\.name) == ["alder", "cedar"])
        let listing = InstallListing(instances: document.instances, pending: document.pending)
        func standing(_ name: String) -> InstallStanding { InstallStanding(name, in: listing) }
        // A release that stopped at the cluster's delete, beside an entry with
        // no pending.yaml, which is what one of a hand-off leaves as well.
        #expect(!standing("alder").isHandOff && standing("alder").clusterMayExist && standing("alder").canBeReleased)
        // One that has only this Mac left to do, and a hand-off as it stopped.
        #expect(standing("birch").isHandOff && !standing("birch").clusterMayExist && standing("birch").canBeReleased)
        #expect(standing("cedar").isHandOff && !standing("cedar").clusterMayExist && standing("cedar").canBeReleased)
        #expect(document.instances.map { InstallResume($0.name, in: listing) } == [.finishRelease, .finishRelease, .plan])
    }
}
