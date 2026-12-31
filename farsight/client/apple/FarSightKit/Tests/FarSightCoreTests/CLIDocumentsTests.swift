import Foundation
import Testing
@testable import FarSightCore

/// The adapter on documents made by hand: what a vector cannot show — a
/// schema this build does not read, a word it does not know, a figure the
/// map cannot draw, a field Go omits.
@Suite("Reading farcast's documents")
struct CLIDocumentsTests {
    /// A world document, schema 3, about `atlas`, each part replaceable.
    struct Doc {
        var schema: String? = "3"
        var name = "atlas"
        var status = "running"
        var level = "ok"
        var limit = "5000"
        var recorded = "5000"
        var expected = "1805"
        var total = "2269"
        var spend: String?
        var components = #"[{"role":"boundary","name":"fatline","state":"running","ready":2,"desired":2,"version":null},{"role":"kernel","name":"technocore","state":"running","ready":1,"desired":1,"version":null}]"#
        var groups = #"[{"namespace":"shop","metered":true,"provenance":null,"apps":[{"name":"api","state":"running","ready":1,"desired":1,"stopped_by":null,"month_cents":100}]}]"#
        var hosts = #"[{"name":"api.example","seen_as":[]}]"#
        var lines = #"[{"kind":"egress","from":{"app":"shop/api"},"to":{"host":"api.example"},"evidence":"observed","ports":[{"port":443,"evidence":"observed","count":3,"fails":0,"reason":null,"last_seen":null,"no_longer_declared":false}],"stale":false,"drift":false,"last_seen":null,"since":null},{"kind":"tunnel","from":{"device":"operator"},"to":{"component":"boundary"},"evidence":"observed","label_hint":"read_now"}]"#
        var devices = #"[{"id":"operator","role":"operator"},{"id":"atlas/phone","role":"keeper","name":"phone","health":"healthy"}]"#
        var alerts = "[]"
        var sections = #"{"spend":{"read":true},"apps":{"read":true},"policy":{"read":true},"network":{"read":true},"seal":{"read":true},"identity":{"read":false,"skipped":"not_federated"}}"#
        /// The record's identity, as `install` and `reader init` write it;
        /// `null` for a record whose identity farcast refused.
        var identity = #"{"routes":{"reader":"uploaded_key","writer":"google_made_key"},"anchor":"none","providers":{"read":false}}"#

        var json: String {
            let spend = self.spend ?? #"{"read":true,"currency":"USD","period":"monthly","total_cents":\#(total),"expected_cents":\#(expected),"confirmed_cents":464,"has_confirmation":true,"confirmed_through":"2026-11-08T00:00:00Z","limit_cents":\#(limit),"recorded_limit_cents":\#(recorded),"level":"\#(level)","checkpoint_stale":false,"not_metered":null,"caveats":null}"#
            let schema = self.schema.map { #""schema":\#($0),"# } ?? ""
            return #"{\#(schema)"generated_at":"2026-11-12T10:00:00Z","farcast":{"version":"v0","commit":"0e54eb1"},"instance":{"name":"\#(name)","status":"\#(status)","cloud_logging":"system_only","spend":\#(spend),"network":{"read":true,"replica":"fatline-0","since":null,"fatline_replicas":2},"components":\#(components),"hosts_omitted":0,"caveats":null,"identity":\#(identity)},"groups":\#(groups),"hosts":\#(hosts),"lines":\#(lines),"devices":\#(devices),"alerts":\#(alerts),"sections":\#(sections)}"#
        }

        var data: Data { Data(json.utf8) }

        /// The world it reads as, checked as the feed checks it.
        func world() throws -> World {
            let world = try CLIDocuments.world(data, asReadOf: "atlas").world
            try world.validate(asReadOf: "atlas", source: .live)
            return world
        }

        /// Why it is refused.
        var refusal: ReadFailure? {
            failure { _ = try CLIDocuments.world(data, asReadOf: "atlas") }
        }
    }

    @Test("the hand-made document reads, and validates")
    func baseline() throws {
        let world = try Doc().world()
        let instance = try #require(world.instances.first)
        #expect(instance.problems.isEmpty)
        #expect(instance.groups.first?.apps.count == 4)
        #expect(instance.groups.first?.apps.filter { $0.state == .unknown }.map(\.system) == [.monitor, .storage])
        #expect(instance.groups.last?.source == "repository not recorded on this Mac")
        #expect(instance.spending.notMetered.isEmpty && instance.caveats.isEmpty)
    }

    @Test("a schema this build does not read is skew; no schema number is refused", arguments: [
        ("1", SectionProblem.Kind.versionSkew), ("2", .versionSkew), ("4", .versionSkew), (nil, .internal), (#""3""#, .internal),
        ("3.5", .internal), ("null", .internal),
    ] as [(String?, SectionProblem.Kind)])
    func schema(number: String?, kind: SectionProblem.Kind) {
        var doc = Doc()
        doc.schema = number
        #expect(doc.refusal?.kind == kind)
        let head = number.map { "\"schema\":\($0)," } ?? ""
        let listing = Data(#"{\#(head)"generated_at":"2026-11-12T10:00:00Z","farcast":{"version":"v0","commit":"0e54eb1"},"instances":[]}"#.utf8)
        #expect(failure { _ = try CLIDocuments.instances(listing) }?.kind == kind)
    }

    @Test("schema 3 is the one read: the hand-made world and listing read")
    func schemaThreeReads() throws {
        #expect(CLIDocuments.schema == 3)
        #expect(throws: Never.self) { try Doc().world() }
        let listing = Data(#"{"schema":3,"generated_at":"2026-11-12T10:00:00Z","farcast":{"version":"v0","commit":"0e54eb1"},"instances":[]}"#.utf8)
        #expect(try CLIDocuments.instances(listing).instances.isEmpty)
    }

    @Test("a schema-4 document of another shape reads as skew, not as one that could not be read")
    func skewBeforeShape() {
        let data = Data(#"{"schema":4,"instances":"a string now"}"#.utf8)
        let refusal = failure { _ = try CLIDocuments.instances(data) }
        #expect(refusal?.kind == .versionSkew)
        #expect(refusal?.message == "farcast wrote schema 4 and this FarCast reads schema 3; build both from the same commit")
    }

    @Test("a schema-2 world, as a farcast before ADR 0024 M3b.12 wrote it, five sections and no identity, reads as skew")
    func schemaTwoIsSkew() {
        var doc = Doc()
        doc.schema = "2"
        doc.sections = #"{"spend":{"read":true},"apps":{"read":true},"policy":{"read":true},"network":{"read":true},"seal":{"read":true}}"#
        #expect(doc.refusal == ReadFailure(
            kind: .versionSkew,
            message: "farcast wrote schema 2 and this FarCast reads schema 3; build both from the same commit"
        ))
    }

    @Test("a schema-1 listing, with its gcloud pin, reads as skew: the app and its farcast were built from different commits")
    func schemaOneIsSkew() {
        let data = Data(#"{"schema":1,"generated_at":"2026-11-12T10:00:00Z","farcast":{"version":"v0","commit":"0e54eb1"},"instances":[{"name":"atlas","status":"running","gcloud_pinned":true}]}"#.utf8)
        let refusal = failure { _ = try CLIDocuments.instances(data) }
        #expect(refusal == ReadFailure(
            kind: .versionSkew,
            message: "farcast wrote schema 1 and this FarCast reads schema 3; build both from the same commit"
        ))
    }

    @Test("what is not a JSON object is refused", arguments: ["not json", "[1,2]", "", "\"atlas\""])
    func notJSON(text: String) {
        let data = Data(text.utf8)
        #expect(failure { _ = try CLIDocuments.world(data, asReadOf: "atlas") }?.kind == .internal)
        #expect(failure { _ = try CLIDocuments.instances(data) }?.message == "farcast's instances output is not a JSON object")
        #expect(failure { _ = try CLIDocuments.version(data) }?.kind == .internal)
        #expect(CLIDocuments.failure(data) == nil)
    }

    @Test("a byte that is not UTF-8 is refused, never read past")
    func badUTF8() {
        var bytes = Array(Doc().data)
        let inKey = bytes.firstIndex(of: UInt8(ascii: "a"))!  // inside the first key, a string
        bytes.insert(0xFF, at: inKey)
        #expect(failure { _ = try CLIDocuments.world(Data(bytes), asReadOf: "atlas") }?.kind == .internal)
    }

    @Test("the error envelope: its kind and message, an unknown kind as unknown")
    func envelope() {
        let unknown = Data(#"{"error":{"message":"the sun flared","code":1,"kind":"solar_flare"}}"#.utf8)
        #expect(CLIDocuments.failure(unknown) == ReadFailure(kind: .unknown, message: "the sun flared"))
        #expect(failure { _ = try CLIDocuments.world(unknown, asReadOf: "atlas") }?.kind == .unknown)
        let none = Data(#"{"error":{"message":"no kind","code":1}}"#.utf8)
        #expect(CLIDocuments.failure(none)?.kind == .unknown)
        #expect(CLIDocuments.failure(Data(#"{"error":"a string"}"#.utf8)) == nil)
    }

    @Test("an envelope in a document gives the envelope's kind")
    func envelopeInDocument() {
        let data = Data(#"{"schema":3,"error":{"message":"took too long","code":1,"kind":"timeout"}}"#.utf8)
        #expect(failure { _ = try CLIDocuments.world(data, asReadOf: "atlas") } == ReadFailure(kind: .timeout, message: "took too long"))
        #expect(failure { _ = try CLIDocuments.version(data) }?.kind == .timeout)
    }

    @Test("a document about another instance is refused, as is a name install never creates")
    func otherInstance() {
        var doc = Doc()
        doc.name = "lab"
        #expect(doc.refusal == ReadFailure(kind: .internal, message: "asked for atlas; farcast answered about lab"))
        let data = Doc().data
        #expect(failure { _ = try CLIDocuments.world(data, asReadOf: "Atlas") }?.kind == .internal)
    }

    @Test("a word the map's structure rests on, unknown, fails the read")
    func strictWords() {
        var kind = Doc()
        kind.lines = #"[{"kind":"teleport","from":{"app":"shop/api"},"to":{"host":"api.example"},"evidence":"observed"}]"#
        var evidence = Doc()
        evidence.lines = #"[{"kind":"egress","from":{"app":"shop/api"},"to":{"host":"api.example"},"evidence":"rumoured"}]"#
        var role = Doc()
        role.components = #"[{"role":"scheduler","name":"x","state":"running"}]"#
        var deviceRole = Doc()
        deviceRole.devices = #"[{"id":"atlas/tablet","role":"tablet"}]"#
        var duplicateRole = Doc()
        duplicateRole.components = #"[{"role":"boundary","name":"a","state":"running"},{"role":"boundary","name":"b","state":"running"}]"#
        var twoKeys = Doc()
        twoKeys.lines = #"[{"kind":"watch","from":{"component":"monitor","app":"shop/api"},"to":{"component":"boundary"},"evidence":"observed"}]"#
        var noKey = Doc()
        noKey.lines = #"[{"kind":"watch","from":{},"to":{"component":"boundary"},"evidence":"observed"}]"#
        var strangeDevice = Doc()
        strangeDevice.lines = #"[{"kind":"keeper","from":{"device":"lab/phone"},"to":{"component":"storage"},"evidence":"observed"}]"#
        var subject = Doc()
        subject.alerts = #"[{"id":"x","kind":"cost","severity":"warning","subject":{},"title":"about nothing"}]"#
        var operatorID = Doc()
        operatorID.devices = #"[{"id":"mac","role":"operator"}]"#
        for doc in [kind, evidence, role, deviceRole, duplicateRole, twoKeys, noKey, strangeDevice, subject, operatorID] {
            #expect(doc.refusal?.kind == .internal, "\(doc.json)")
        }
    }

    @Test("a word in a tolerant enum, unknown, reads as unknown, and the world validates")
    func tolerantWords() throws {
        var doc = Doc()
        doc.status = "migrating"
        doc.level = "warn99"
        doc.components = #"[{"role":"boundary","name":"fatline","state":"hibernating","ready":1,"desired":1}]"#
        doc.devices = #"[{"id":"operator","role":"operator"},{"id":"atlas/phone","role":"keeper","health":"quarantined"},{"id":"atlas/nas","role":"keeper"}]"#
        doc.alerts = #"[{"id":"solar:instance","kind":"solar_flare","severity":"catastrophic","subject":{"instance":true},"title":"the sun"}]"#
        let world = try doc.world()
        let instance = try #require(world.instances.first)
        #expect(instance.status == .unknown)
        #expect(instance.spending.level == .unknown)
        #expect(instance.groups[0].apps.first { $0.system == .boundary }?.state == .unknown)
        #expect(world.devices.first { $0.id == "atlas/phone" }?.health == .unknown)
        #expect(world.devices.first { $0.id == "atlas/nas" }?.health == .unknown)
        #expect(world.devices.first { $0.id == "atlas/nas" }?.name == "nas")
        #expect(world.alerts.first?.kind == .unknown)
        #expect(world.alerts.first?.severity == .warning)
        #expect(world.alerts.first?.id == "atlas/solar:instance")
    }

    @Test("a group or app or keeper the map cannot draw fails the read")
    func illegalNames() {
        var system = Doc()
        system.groups = #"[{"namespace":"farcast-system","metered":true,"provenance":null,"apps":[]}]"#
        var empty = Doc()
        empty.groups = #"[{"namespace":"","metered":true,"provenance":null,"apps":[]}]"#
        var slash = Doc()
        slash.groups = #"[{"namespace":"shop","metered":true,"provenance":null,"apps":[{"name":"a/b","state":"running"}]}]"#
        var keeper = Doc()
        keeper.devices = #"[{"id":"operator","role":"operator"},{"id":"phone","role":"keeper"}]"#
        for doc in [system, empty, slash, keeper] {
            #expect(doc.refusal?.kind == .internal, "\(doc.json)")
        }
    }

    @Test("a figure the map cannot draw becomes a problem, never a refusal", arguments: [
        ("expected", "-5", "expected spending is not one: -5 cents"),
        ("total", "100000000001", "total spending is not one: 100000000001 cents"),
        ("limit", "0", "the kernel's cost limit is not one: 0 cents"),
        ("recorded", "-1", "the recorded cost limit is not one: -1 cents"),
    ])
    func figures(field: String, value: String, message: String) throws {
        var doc = Doc()
        switch field {
        case "expected": doc.expected = value
        case "total": doc.total = value
        case "limit": doc.limit = value
        default: doc.recorded = value
        }
        let instance = try #require(try doc.world().instances.first)
        #expect(instance.problems == [SectionProblem(section: .figures, kind: .internal, message: message)])
        let spending = instance.spending
        switch field {
        case "expected": #expect(spending.expectedCents == nil)
        case "total": #expect(spending.totalCents == nil)
        case "limit": #expect(spending.limitCents == nil)
        default: #expect(spending.recordedLimitCents == nil)
        }
    }

    @Test("with both cost limits figures the map cannot draw, the read still lands: the figures are said, the section was read")
    func bothLimitsNotDrawn() throws {
        var doc = Doc()
        doc.limit = "0"
        doc.recorded = "-1"
        let instance = try #require(try doc.world().instances.first)
        #expect(instance.problems.map(\.section) == [.figures, .figures])
        #expect(instance.problem(in: .spend) == nil)
        #expect(instance.problems.map(\.sentence) == ["spending figure not drawn · out of range", "spending figure not drawn · out of range"])
    }

    @Test("an app's figure the map cannot draw becomes a problem, and the app says it has none")
    func appFigure() throws {
        var doc = Doc()
        doc.groups = #"[{"namespace":"shop","metered":true,"provenance":null,"apps":[{"name":"api","state":"running","ready":-1,"desired":2,"stopped_by":"cost_guard","month_cents":-3},{"name":"web","state":"stopped","stopped_by":"operator","month_cents":null}]}]"#
        let instance = try #require(try doc.world().instances.first)
        #expect(instance.problems == [SectionProblem(section: .figures, kind: .internal, message: "shop/api's spending this month is not one: -3 cents")])
        let api = try #require(instance.groups.last?.apps.first)
        #expect(api.monthCents == nil && api.costNote == "not a figure the map can draw")
        #expect(api.ready == nil && api.desired == 2 && api.role == "running")
        #expect(api.stopReason == "stopped by the cost guard")
        // The kernel's one reason is the only one said; any other word on
        // the wire leaves the app plainly "stopped".
        #expect(instance.groups.last?.apps.last?.stopReason == nil)
        #expect(instance.groups.last?.apps.last?.costNote == "not told apart from an app of the same name")
    }

    @Test("the floor: levers in the map's words, an unknown one as written, and a figure it cannot draw a problem")
    func floor() throws {
        var doc = Doc()
        doc.spend = #"{"read":true,"currency":"USD","period":"monthly","total_cents":2269,"expected_cents":1805,"confirmed_cents":464,"has_confirmation":true,"confirmed_through":"2026-11-08T00:00:00Z","limit_cents":5000,"recorded_limit_cents":5000,"level":"reached","checkpoint_stale":false,"at_floor":true,"floor":{"since":"2026-11-12T08:30:00Z","still_burning_month_cents":-1,"levers":["drop_carrier","sell_the_house","release_instance"]},"not_metered":null,"caveats":null}"#
        doc.alerts = #"[{"id":"at_floor:component:kernel","kind":"at_floor","severity":"critical","subject":{"component":"kernel"},"title":"t"},{"id":"x:instance","kind":"something_new","severity":"loud","subject":{"instance":true},"title":"t"}]"#
        let world = try doc.world()
        let instance = try #require(world.instances.first)
        let floor = try #require(instance.spending.floor)
        #expect(floor.levers == ["drop the load-balancer carrier", "sell_the_house", "release the instance"])
        #expect(floor.stillBurningMonthCents == nil)
        #expect(instance.problems == [SectionProblem(section: .figures, kind: .internal, message: "what still burns at the floor is not one: -1 cents")])
        #expect(instance.spending.atFloor == true)
        #expect(world.alerts.map(\.kind) == [.atFloor, .unknown])
        #expect(world.alerts.map(\.severity) == [.critical, .warning])
    }

    @Test("at_floor: null from a kernel that records no floor, false from one that does, absent from an older CLI")
    func atFloorStates() throws {
        func spend(_ atFloor: String) -> String {
            #"{"read":true,"currency":"USD","period":"monthly","total_cents":10,"expected_cents":10,"confirmed_cents":null,"has_confirmation":false,"confirmed_through":null,"limit_cents":5000,"recorded_limit_cents":5000,"level":"ok","checkpoint_stale":false,\#(atFloor)"not_metered":null,"caveats":null}"#
        }
        for (field, want) in [(#""at_floor":null,"floor":null,"#, Bool?.none), (#""at_floor":false,"floor":null,"#, false), ("", nil)] {
            var doc = Doc()
            doc.spend = spend(field)
            let spending = try #require(try doc.world().instances.first).spending
            #expect(spending.atFloor == want, "\(field)")
            #expect(spending.floor == nil)
        }
    }

    @Test("spending read with no recorded limit is a problem with the record, and the world validates")
    func noRecordedLimit() throws {
        var doc = Doc()
        doc.recorded = "null"
        doc.limit = "null"
        let instance = try #require(try doc.world().instances.first)
        #expect(instance.problems == [SectionProblem(section: .record, kind: .internal, message: "the record holds no cost limit")])
    }

    @Test("a section not read says so; one skipped says nothing; spending not read is no figure")
    func sections() throws {
        var doc = Doc()
        doc.spend = #"{"read":false}"#
        doc.groups = #"[{"namespace":"shop","metered":true,"provenance":null,"apps":[{"name":"api","state":"running","month_cents":null}]}]"#
        doc.sections = #"{"spend":{"read":false},"apps":{"read":true},"policy":{"read":true},"network":{"read":false,"error":{"kind":"tunnel_unreachable","message":"no tunnel"}},"seal":{"read":false,"skipped":"not_deployed"},"identity":{"read":false,"skipped":"not_federated"}}"#
        let instance = try #require(try doc.world().instances.first)
        #expect(instance.problems == [
            SectionProblem(section: .spend, kind: .unknown, message: "not read", readerRoute: .uploadedKey),
            SectionProblem(section: .network, kind: .tunnelUnreachable, message: "no tunnel", readerRoute: .uploadedKey),
        ])
        #expect(instance.spending == Spending())
        #expect(instance.groups.last?.apps.first?.costNote == "spending not read")
    }

    @Test("counts are floors that never overflow, and every label part is said")
    func egressLabels() throws {
        var doc = Doc()
        doc.lines = #"[{"kind":"egress","from":{"app":"shop/api"},"to":{"host":"api.example"},"evidence":"observed","ports":[{"evidence":"observed","count":9223372036854775807,"fails":1,"no_longer_declared":true},{"evidence":"observed","count":9223372036854775807},{"evidence":"denied","count":4}],"drift":true}]"#
        let line = try #require(try doc.world().connections.first)
        #expect(line.count == Int.max)
        #expect(line.label == "≥\(Int.max) ok · ≥1 failed · ≥4 refused · not declared · no longer declared")
        #expect(line.isStale == false)
    }

    @Test("what is missing is taken word for word, a word this build does not know too; absent and null are not said, which is not none")
    func missingParts() throws {
        func missing(_ field: String) throws -> [String]? {
            let data = Data(#"{"schema":3,"generated_at":"2026-11-12T10:00:00Z","farcast":{"version":"v0","commit":"0e54eb1"},"instances":[{"name":"atlas","status":"running"\#(field)}]}"#.utf8)
            let listing = try CLIDocuments.instances(data)
            #expect(listing.instances[0].problem == nil)
            return listing.instances[0].missing
        }
        #expect(try missing(#","missing":["reader","a part of tomorrow"]"#) == ["reader", "a part of tomorrow"])
        #expect(try missing(#","missing":[]"#) == [])
        #expect(try missing(#","missing":null"#) == nil)
        #expect(try missing("") == nil)
    }

    @Test("whether a farcast is at work on an entry: as it says, beside an error too, and no where an older farcast did not say")
    func busy() throws {
        let error = #","error":{"kind":"record_unreadable","message":"m"}"#
        for (member, busy) in [(#","busy":true"#, true), (#","busy":false"#, false), (#","busy":null"#, false), ("", false)] {
            let entries = #"[{"name":"a","status":"running"\#(member)},{"name":"b"\#(member)\#(error)}]"#
            let pending = #"[{"name":"c","kind":"install","state":"verified"\#(member)},{"name":"d"\#(member)\#(error)}]"#
            let listing = try CLIDocuments.instances(Data(#"{"schema":3,"generated_at":"2026-11-12T10:00:00Z","farcast":{"version":"v0","commit":"0e54eb1"},"instances":\#(entries),"pending":\#(pending)}"#.utf8))
            #expect(listing.instances.map(\.busy) == [busy, busy], "\(member)")
            #expect(listing.pending.map(\.busy) == [busy, busy], "\(member)")
        }
    }

    @Test("whether a cluster may have been asked for: as it says, and yes beside an error, for null and where an older farcast did not say")
    func clusterAsked() throws {
        let error = #","error":{"kind":"record_unreadable","message":"m"}"#
        for (member, asked) in [(#","cluster_asked":true"#, true), (#","cluster_asked":false"#, false), (#","cluster_asked":null"#, true), ("", true)] {
            let entries = #"[{"name":"a","status":"deleting"\#(member)},{"name":"b"\#(error)}]"#
            let listing = try CLIDocuments.instances(Data(#"{"schema":3,"generated_at":"2026-11-12T10:00:00Z","farcast":{"version":"v0","commit":"0e54eb1"},"instances":\#(entries)}"#.utf8))
            #expect(listing.instances.map(\.clusterAsked) == [asked, true], "\(member)")
        }
    }

    @Test("a listing entry carries only what it has: one omitted field never fails the listing")
    func sparseListing() throws {
        let data = Data(#"{"schema":3,"generated_at":"2026-11-12T10:00:00Z","farcast":{"version":"v0","commit":"0e54eb1"},"instances":[{"name":"atlas"},{"name":"Bad_Name","status":"running","components":{"fatline":true,"kernel":false,"keyholder":false}},{"name":"x","error":{"kind":"record_unreadable","message":"m"}}]}"#.utf8)
        let listing = try CLIDocuments.instances(data)
        #expect(listing.instances[0] == InstanceListing(name: "atlas"))
        #expect(listing.instances[1].problem == SectionProblem(
            section: .record, kind: .internal,
            message: "this is not a name 'farcast install' creates, so FarCast does not read it"
        ))
        #expect(listing.instances[1].components == [.boundary: true, .kernel: false, .storage: false])
        #expect(listing.instances[2].problem?.kind == .recordUnreadable)
        let nullList = Data(#"{"schema":3,"generated_at":"2026-11-12T10:00:00Z","farcast":{"version":"v0","commit":"0e54eb1"},"instances":null}"#.utf8)
        #expect(try CLIDocuments.instances(nullList).instances.isEmpty)
        let noList = Data(#"{"schema":3,"generated_at":"2026-11-12T10:00:00Z","farcast":{"version":"v0","commit":"0e54eb1"}}"#.utf8)
        #expect(failure { _ = try CLIDocuments.instances(noList) }?.message.hasPrefix("farcast's instances output could not be read: instances") == true)
    }

    @Test("the reader's state: each word by an explicit table, a word this build does not know as unknown, none said as nil")
    func readerStates() throws {
        let words: [(String, ReaderState)] = [
            ("none", .none), ("key_missing", .keyMissing), ("not_uploaded", .notUploaded),
            ("not_granted", .notGranted), ("granted", .granted),
        ]
        #expect(Set(words.map(\.1)) == Set(ReaderState.allCases).subtracting([.unknown]))
        for (word, state) in words {
            #expect(CLIDocuments.readerState(word) == state, "\(word)")
        }
        for word in ["Granted", "keyMissing", "", "pinned", "granted "] {
            #expect(CLIDocuments.readerState(word) == .unknown, "\(word)")
        }
        // A key this build does not decode is ignored: entries a and b carry
        // one, c none.
        let entries = #"[{"name":"a","status":"running","reader":"not_granted","migrated":false},{"name":"b","status":"running","reader":"rotating","migrated":true},{"name":"c","status":"running"}]"#
        let data = Data(#"{"schema":3,"generated_at":"2026-11-12T10:00:00Z","farcast":{"version":"v0","commit":"0e54eb1"},"instances":\#(entries)}"#.utf8)
        let listing = try CLIDocuments.instances(data).instances
        #expect(listing.map(\.reader) == [.notGranted, .unknown, nil])
    }

    @Test("a group the reader may not read carries why, as the apps section's kind; a group read carries nothing")
    func groupAppsError() throws {
        var doc = Doc()
        doc.groups = #"[{"namespace":"lab","metered":false,"provenance":null,"apps":[],"apps_error":{"kind":"forbidden","message":"the workloads in lab: 403"}},{"namespace":"shop","metered":true,"provenance":null,"apps":[{"name":"api","state":"running","ready":1,"desired":1,"stopped_by":null,"month_cents":100}],"apps_error":null},{"namespace":"odd","metered":true,"provenance":null,"apps":[],"apps_error":{"kind":"solar_flare","message":"m"}}]"#
        let instance = try #require(try doc.world().instances.first)
        let groups = Dictionary(uniqueKeysWithValues: instance.groups.map { ($0.namespace, $0) })
        #expect(groups["lab"]?.appsProblem == SectionProblem(section: .apps, kind: .forbidden, message: "the workloads in lab: 403"))
        #expect(groups["lab"]?.apps.isEmpty == true)
        #expect(groups["shop"]?.appsProblem == nil)
        #expect(groups["odd"]?.appsProblem?.kind == .unknown)
        #expect(groups[Instance.systemNamespace]?.appsProblem == nil)
        // The section was read: the marks are the groups', never a problem of the instance.
        #expect(instance.problems.isEmpty)
        let mark = try #require(groups["lab"]?.appsProblem)
        #expect(ProblemText.groupNotRead(mark) == "applications not read · forbidden")
    }

    @Test("the group label: the repository without its scheme, the short ref, seven digits, never an at sign")
    func groupLabel() throws {
        var doc = Doc()
        doc.groups = #"[{"namespace":"shop","metered":false,"provenance":{"repository":"ssh://git.example/shop.git/","ref":"refs/tags/v1","commit":"abcdef0123","manifest_digest":"x","storage_wired":false},"apps":[]}]"#
        doc.lines = "[]"
        #expect(try doc.world().instances.first?.groups.last?.source == "git.example/shop · v1 at abcdef0 · not metered")
    }

    // MARK: - ADR 0024 M3b.12: identity and pending

    @Test("the identity's and pending entry's words: each by an explicit table, an unknown word as unknown")
    func identityWords() {
        let routes: [(String, IdentityRoute)] = [
            ("certificate", .certificate), ("public_key", .publicKey), ("uploaded_key", .uploadedKey),
            ("google_made_key", .googleMadeKey), ("none", .noRoute),
        ]
        #expect(Set(routes.map(\.1)) == Set(IdentityRoute.allCases).subtracting([.unknown]))
        for (word, route) in routes {
            #expect(CLIDocuments.identityRoute(word) == route, "\(word)")
        }
        let roles: [(String, IdentityRole)] = [("reader", .reader), ("writer", .writer)]
        #expect(Set(roles.map(\.1)) == Set(IdentityRole.allCases).subtracting([.unknown]))
        for (word, role) in roles {
            #expect(CLIDocuments.identityRole(word) == role, "\(word)")
        }
        let anchors: [(String, AnchorState)] = [("ok", .ok), ("expiring", .expiring), ("expired", .expired), ("none", .noAnchor)]
        #expect(Set(anchors.map(\.1)) == Set(AnchorState.allCases).subtracting([.unknown]))
        for (word, anchor) in anchors {
            #expect(CLIDocuments.anchorState(word) == anchor, "\(word)")
        }
        let kinds: [(String, PendingKind)] = [("install", .install), ("device_add", .deviceAdd)]
        #expect(Set(kinds.map(\.1)) == Set(PendingKind.allCases).subtracting([.unknown]))
        for (word, kind) in kinds {
            #expect(CLIDocuments.pendingKind(word) == kind, "\(word)")
        }
        let states: [(String, PendingState)] = [
            ("keys_made", .keysMade), ("setup_shown", .setupShown), ("coordinates_received", .coordinatesReceived), ("verified", .verified),
        ]
        #expect(Set(states.map(\.1)) == Set(PendingState.allCases).subtracting([.unknown]))
        for (word, state) in states {
            #expect(CLIDocuments.pendingState(word) == state, "\(word)")
        }
        // Never a raw value, nor a case's name, nor a near miss.
        for word in ["", "Certificate", "certificate ", "uploadedKey", "noRoute", "publicKey", "googleMadeKey", "unknown", "fallback"] {
            #expect(CLIDocuments.identityRoute(word) == .unknown, "\(word)")
        }
        for word in ["", "Reader", "operator", "unknown"] {
            #expect(CLIDocuments.identityRole(word) == .unknown, "\(word)")
        }
        for word in ["", "OK", "noAnchor", "unknown", "expiring "] {
            #expect(CLIDocuments.anchorState(word) == .unknown, "\(word)")
        }
        for word in ["", "deviceAdd", "device add", "release"] {
            #expect(CLIDocuments.pendingKind(word) == .unknown, "\(word)")
        }
        for word in ["", "keysMade", "done", "verified "] {
            #expect(CLIDocuments.pendingState(word) == .unknown, "\(word)")
        }
    }

    @Test("every alert word world raises, fallback_route among them, by an explicit table; any other word is unknown")
    func alertWords() {
        let words: [(String, WorldAlert.Kind)] = [
            ("cost", .cost), ("checkpoint_stale", .checkpointStale), ("at_floor", .atFloor), ("sealed", .sealed),
            ("denied", .denied), ("unattributed_denials", .unattributedDenials), ("not_ready", .notReady), ("keeper", .keeper),
            ("unmetered_namespace", .unmeteredNamespace), ("logging_unverified", .loggingUnverified),
            ("release_incomplete", .releaseIncomplete), ("hosts_omitted", .hostsOmitted), ("drift", .drift),
            ("anchor_expiring", .anchorExpiring), ("anchor_expired", .anchorExpired), ("unknown_provider", .unknownProvider),
            ("fallback_route", .fallbackRoute),
        ]
        #expect(Set(words.map(\.1)) == Set(WorldAlert.Kind.allCases).subtracting([.unknown]))
        for (word, kind) in words {
            #expect(CLIDocuments.alertKind(word) == kind, "\(word)")
        }
        for word in ["", "anchorExpired", "fallbackRoute", "Anchor_expired", "unknown_provider ", "unknown"] {
            #expect(CLIDocuments.alertKind(word) == .unknown, "\(word)")
        }
    }

    @Test("a listing's identity and pending entries: words through the tables, unknown ones unknown, absence nil or none")
    func listingIdentity() throws {
        let entries = #"[{"name":"a","status":"running","reader":"granted","identity":{"routes":{"reader":"certificate","writer":"pigeon"},"roles":["writer","reader","writer","seer"],"anchor":"rusty"}},{"name":"b","status":"running","reader":"none","identity":{"routes":{"reader":"none","writer":"google_made_key"},"roles":null,"anchor":"none"}},{"name":"c","status":"running"},{"name":"d","error":{"kind":"record_unreadable","message":"m"}}]"#
        let pending = #"[{"name":"p","kind":"teleport","state":"warp","since":"2026-11-13T10:00:00Z","stale":false},{"name":"q","kind":"install","state":"verified"},{"name":"r","error":{"kind":"solar_flare","message":"m"}}]"#
        let data = Data(#"{"schema":3,"generated_at":"2026-11-12T10:00:00Z","farcast":{"version":"v0","commit":"0e54eb1"},"instances":\#(entries),"pending":\#(pending)}"#.utf8)
        let listing = try CLIDocuments.instances(data)
        #expect(listing.instances[0].identity == InstanceIdentity(readerRoute: .certificate, writerRoute: .unknown, roles: [.reader, .writer, .unknown], anchor: .unknown))
        #expect(listing.instances[1].identity == InstanceIdentity(readerRoute: .noRoute, writerRoute: .googleMadeKey, roles: [], anchor: .noAnchor))
        #expect(listing.instances[2].identity == nil)
        #expect(listing.instances[3].identity == nil)
        // A pending entry since after the listing was made is no age at all;
        // one with no time has none; unknown words read as unknown.
        #expect(listing.pending == [
            PendingInstall(name: "p", kind: .unknown, state: .unknown, since: Date(timeIntervalSince1970: 1_794_564_000), ageDays: 0, stale: false),
            PendingInstall(name: "q", kind: .install, state: .verified, since: nil, ageDays: nil, stale: false),
            PendingInstall(name: "r", problem: SectionProblem(section: .record, kind: .unknown, message: "m")),
        ])
        #expect(listing.pending[1].note == "pending install · verified")
        #expect(listing.pending[0].note == "pending, of a kind this FarCast does not know · in a state this FarCast does not know · 0 days")
        // Absent and null both read as none.
        for tail in [#""pending":null"#, #""pending":[]"#] {
            let doc = Data(#"{"schema":3,"generated_at":"2026-11-12T10:00:00Z","farcast":{"version":"v0","commit":"0e54eb1"},"instances":[],\#(tail)}"#.utf8)
            #expect(try CLIDocuments.instances(doc).pending.isEmpty, "\(tail)")
        }
        let none = Data(#"{"schema":3,"generated_at":"2026-11-12T10:00:00Z","farcast":{"version":"v0","commit":"0e54eb1"},"instances":[]}"#.utf8)
        #expect(try CLIDocuments.instances(none).pending.isEmpty)
    }

    @Test("a pending entry's age: whole days by the listing's own time, rounded down, never fewer than none")
    func pendingAge() {
        let now = Date(timeIntervalSince1970: 1_794_477_600)
        let day: TimeInterval = 86_400
        #expect(CLIDocuments.ageDays(from: now, to: now) == 0)
        #expect(CLIDocuments.ageDays(from: now.addingTimeInterval(-day + 1), to: now) == 0)
        #expect(CLIDocuments.ageDays(from: now.addingTimeInterval(-day), to: now) == 1)
        #expect(CLIDocuments.ageDays(from: now.addingTimeInterval(-7 * day + 1), to: now) == 6)
        #expect(CLIDocuments.ageDays(from: now.addingTimeInterval(-7 * day), to: now) == 7)
        #expect(CLIDocuments.ageDays(from: now.addingTimeInterval(3 * day), to: now) == 0)
        #expect(CLIDocuments.ageDays(from: .distantPast, to: .distantFuture) > 0)
    }

    @Test("the readable names: the readable instances, less every pending name, so a name in both is read under neither")
    func readableNames() {
        let stamp = CLIStamp(version: "v0", commit: "0e54eb1")
        let listing = CLIListing(
            stamp: stamp,
            instances: [InstanceListing(name: "atlas"), InstanceListing(name: "Bad_Name"), InstanceListing(name: "beacon"), InstanceListing(name: "lab")],
            pending: [PendingInstall(name: "beacon"), PendingInstall(name: "comet"), PendingInstall(name: "x", problem: SectionProblem(section: .record, kind: .recordUnreadable, message: "m"))]
        )
        #expect(listing.readableNames == ["atlas", "lab"])
        #expect(CLIListing(stamp: stamp, instances: [InstanceListing(name: "atlas")]).readableNames == ["atlas"])
        let errored = CLIListing(stamp: stamp, instances: [InstanceListing(name: "atlas")], pending: [PendingInstall(name: "atlas", problem: SectionProblem(section: .record, kind: .recordUnreadable, message: "m"))])
        #expect(errored.readableNames.isEmpty)
    }

    @Test("a world whose record's identity farcast refused: its section problems carry the unknown route and no reader step")
    func refusedIdentity() throws {
        var doc = Doc()
        doc.identity = "null"
        doc.spend = #"{"read":false}"#
        doc.groups = "[]"
        doc.lines = "[]"
        doc.hosts = "[]"
        let refused = #"{"read":false,"error":{"kind":"credential_missing","message":"instance atlas's record names no route"}}"#
        doc.sections = #"{"spend":\#(refused),"apps":\#(refused),"policy":\#(refused),"network":\#(refused),"seal":\#(refused),"identity":{"read":false,"skipped":"not_federated"}}"#
        let instance = try #require(try doc.world().instances.first)
        #expect(instance.problems.map(\.section) == [.spend, .apps, .policy, .network, .seal])
        #expect(instance.problems.allSatisfy { $0.kind == .credentialMissing && $0.readerRoute == .unknown })
        for problem in instance.problems {
            #expect(!problem.sentence.contains(" — "), "\(problem.sentence)")
            #expect(problem.sentence == "\(ProblemText.what(problem.section, .credentialMissing)) · credential missing")
        }
        // credential_refused there likewise; credential_expired keeps its
        // renewal, which is true on every route: the enrolment's, or the
        // private tunnel's for the two sections read through it.
        doc.sections = doc.sections.replacingOccurrences(of: "credential_missing", with: "credential_refused")
        #expect(try #require(try doc.world().instances.first).problems.allSatisfy { !$0.sentence.contains(" — ") })
        doc.sections = doc.sections.replacingOccurrences(of: "credential_refused", with: "credential_expired")
        #expect(try #require(try doc.world().instances.first).problems.allSatisfy {
            $0.sentence.contains($0.section == .network || $0.section == .seal ? " — a certificate of the private tunnel has ended" : " — this Mac's enrolment has ended")
        })
    }

    @Test("the reader's route reaches only the six sections' problems: never the record's, a figure's or the read's")
    func routeOnlyOnSections() throws {
        var doc = Doc()
        doc.identity = #"{"routes":{"reader":"certificate","writer":"certificate"},"anchor":"ok","providers":{"read":true,"known":2,"unknown":0}}"#
        doc.recorded = "null"
        doc.limit = "null"
        doc.expected = "-5"
        doc.sections = #"{"spend":{"read":true},"apps":{"read":true},"policy":{"read":true},"network":{"read":true},"seal":{"read":true},"identity":{"read":false,"error":{"kind":"cluster_unreachable","message":"dial tcp"}}}"#
        let instance = try #require(try doc.world().instances.first)
        #expect(instance.problems == [
            SectionProblem(section: .identity, kind: .clusterUnreachable, message: "dial tcp", readerRoute: .certificate),
            SectionProblem(section: .figures, kind: .internal, message: "expected spending is not one: -5 cents"),
            SectionProblem(section: .record, kind: .internal, message: "the record holds no cost limit"),
        ])
        // The record's problem equals the listing's own, so the feed says it once.
        #expect(instance.problem(in: .record) == InstanceListing(name: "atlas", status: .running).recordProblems.first)
        #expect(instance.problem(in: .identity)?.sentence == "identity not read · IAM unreachable — check the network")
        // An uploaded reader's route, and an unknown word.
        doc = Doc()
        doc.sections = #"{"spend":{"read":true},"apps":{"read":false,"error":{"kind":"forbidden","message":"m"}},"policy":{"read":true},"network":{"read":true},"seal":{"read":true},"identity":{"read":false,"skipped":"not_federated"}}"#
        #expect(try #require(try doc.world().instances.first).problems.map(\.readerRoute) == [.uploadedKey])
        doc.identity = #"{"routes":{"reader":"carrier_pigeon","writer":"none"},"anchor":"rusty","providers":{"read":false}}"#
        #expect(try #require(try doc.world().instances.first).problems.map(\.readerRoute) == [.unknown])
    }

    @Test("a world without the identity section, or without the instance's identity, is refused or read as the wire rule says")
    func identityShape() throws {
        var noSection = Doc()
        noSection.sections = #"{"spend":{"read":true},"apps":{"read":true},"policy":{"read":true},"network":{"read":true},"seal":{"read":true}}"#
        #expect(noSection.refusal?.kind == .internal)
        #expect(noSection.refusal?.message.contains("sections.identity") == true)
        // The instance's identity is a pointer in Go: absent reads as null.
        var json = Doc().json
        json = json.replacingOccurrences(of: #","identity":{"routes":{"reader":"uploaded_key","writer":"google_made_key"},"anchor":"none","providers":{"read":false}}"#, with: "")
        #expect(!json.contains(#""anchor""#))
        let world = try CLIDocuments.world(Data(json.utf8), asReadOf: "atlas").world
        #expect(world.instances.first?.problems.isEmpty == true)
    }

    @Test("the names install creates are the only ones read", arguments: [
        ("atlas", true), ("a", true), ("a-1", true), (String(repeating: "a", count: 32), true),
        ("", false), ("-a", false), ("a-", false), ("A", false), ("a_b", false), ("a/b", false), ("..", false),
        (String(repeating: "a", count: 33), false), ("atlas\n", false), ("1a", false), ("atlás", false),
        ("farcast-atlas", false), ("farcast-a", false), ("farcast", true), ("farcastatlas", true), ("my-farcast-atlas", true),
    ])
    func instanceNames(name: String, readable: Bool) {
        #expect(InstanceName.isReadable(name) == readable)
    }
}
