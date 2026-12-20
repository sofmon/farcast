import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures

/// What FarCast's cards say, from `SystemSummary`: the headline of each
/// (§4.5), the notes with their names as links, the seal's scope, the note
/// that a kernel not running stops nothing, and the state and version line
/// (§4.6); and that nothing it said before is said differently.
@Suite("What FarCast's cards say")
struct FarCastSummaryTests {
    typealias Part = SystemSummary.HeadlinePart

    static func summary(_ model: WorldModel, _ id: String) throws -> SystemSummary {
        SystemSummary(app: try #require(model.index.apps[id]), model: model)
    }

    static func model(_ world: World) -> WorldModel {
        WorldModel(world: world, store: nil)
    }

    /// `world` with the app `id` changed by `change`.
    static func editing(_ world: World, _ id: String, _ change: (inout Application) -> Void) throws -> World {
        var world = world
        for i in world.instances.indices {
            for j in world.instances[i].groups.indices {
                if let k = world.instances[i].groups[j].apps.firstIndex(where: { $0.id == id }) {
                    change(&world.instances[i].groups[j].apps[k])
                    return world
                }
            }
        }
        Issue.record("no app \(id)")
        return world
    }

    /// A note's line as text, each link written `<text=url>`.
    static func written(_ line: [SystemSummary.NotePart]) -> String {
        line.map { part in
            switch part {
            case .text(let text): text
            case .link(let text, let url): "<\(text)=\(url.absoluteString)>"
            }
        }.joined()
    }

    @Test("the headlines of the fixture's eight cards")
    func fixtureHeadlines() throws {
        let model = Self.model(try Fixtures.world())
        let expected: [String: [Part]] = [
            "atlas/farcast-system/technocore": [
                Part(text: "ok", tone: .level(.ok), bold: true, lead: "level "),
                Part(text: "0 apps stopped", tone: .text, bold: false),
            ],
            "borealis/farcast-system/technocore": [
                Part(text: "90%", tone: .level(.warn90), bold: true, lead: "level "),
                Part(text: "1 app stopped", tone: .text, bold: false),
            ],
            "atlas/farcast-system/datasphere": [
                Part(text: "not sealed", tone: .text, bold: false),
                Part(text: "3 apps storing", tone: .text, bold: false),
                Part(text: "1 keeper", tone: .text, bold: false),
            ],
            "borealis/farcast-system/datasphere": [
                Part(text: "sealed", tone: .critical, bold: true),
                Part(text: "2 apps storing", tone: .text, bold: false),
                Part(text: "1 keeper needing attention", tone: .warning, bold: true),
            ],
            "atlas/farcast-system/fatline": [
                Part(text: "3 lines out", tone: .text, bold: false),
                Part(text: "1 refused", tone: .denied, bold: true),
                Part(text: "2 devices in", tone: .text, bold: false),
            ],
            "borealis/farcast-system/fatline": [
                Part(text: "2 lines out", tone: .text, bold: false),
                Part(text: "0 refused", tone: .text, bold: false),
                Part(text: "2 devices in", tone: .text, bold: false),
            ],
            "atlas/farcast-system/shrike": [
                Part(text: "watching", tone: .text, bold: false),
                Part(text: "3 lines watched", tone: .text, bold: false),
                Part(text: "1 refusal seen", tone: .denied, bold: true),
            ],
            "borealis/farcast-system/shrike": [
                Part(text: "watching", tone: .text, bold: false),
                Part(text: "2 lines watched", tone: .text, bold: false),
                Part(text: "0 refusals seen", tone: .text, bold: false),
            ],
        ]
        for (id, parts) in expected {
            #expect(try Self.summary(model, id).headline == parts, "\(id)")
        }
        let text = { (id: String) in try Self.summary(model, id).headlineText }
        #expect(try text("atlas/farcast-system/technocore") == "level ok · 0 apps stopped")
        #expect(try text("borealis/farcast-system/technocore") == "level 90% · 1 app stopped")
        #expect(try text("atlas/farcast-system/datasphere") == "not sealed · 3 apps storing · 1 keeper")
        #expect(try text("borealis/farcast-system/datasphere") == "sealed · 2 apps storing · 1 keeper needing attention")
        #expect(try text("atlas/farcast-system/fatline") == "3 lines out · 1 refused · 2 devices in")
        #expect(try text("borealis/farcast-system/fatline") == "2 lines out · 0 refused · 2 devices in")
        #expect(try text("atlas/farcast-system/shrike") == "watching · 3 lines watched · 1 refusal seen")
        #expect(try text("borealis/farcast-system/shrike") == "watching · 2 lines watched · 0 refusals seen")

        // How urgent each part is, and the colour each tone is drawn in.
        #expect(try Self.summary(model, "borealis/farcast-system/datasphere").headline.map(\.severity) == [2, 0, 1])
        #expect(try Self.summary(model, "atlas/farcast-system/fatline").headline.map(\.severity) == [0, 2, 0])
        #expect(try Self.summary(model, "borealis/farcast-system/technocore").headline.map(\.severity) == [1, 0])
        #expect(Part(text: "limit reached", tone: .level(.reached), bold: true).severity == 2)
        #expect(Part(text: "50%", tone: .level(.warn50), bold: true).severity == 0)
        #expect(Part(text: "75%", tone: .level(.warn75), bold: true).severity == 1)
        let palette = Palette.standard
        #expect(palette.color(.text) == palette.text && palette.color(.secondary) == palette.secondaryText)
        #expect(palette.color(.denied) == palette.denied && palette.color(.critical) == palette.critical && palette.color(.warning) == palette.warning)
        #expect(palette.color(.running) == palette.running && palette.color(.observed) == palette.observed)
        #expect(palette.color(.declared) == palette.declared && palette.color(.storage) == palette.storage)
        for level in Spending.Level.allCases {
            #expect(palette.color(.level(level)) == palette.level(level))
        }
    }

    @Test("a figure not read says not read in its headline, never 0")
    func unreadHeadlines() throws {
        let missing = Self.model(try RenderHarness.vector("reader_missing"))
        #expect(try Self.summary(missing, "atlas/farcast-system/technocore").headline == [
            Part(text: "spending not read", tone: .secondary, bold: false),
            Part(text: "apps stopped not read", tone: .secondary, bold: false),
        ])
        #expect(try Self.summary(missing, "atlas/farcast-system/datasphere").headlineText == "not sealed · apps storing not read · 1 keeper")
        let down = Self.model(try RenderHarness.vector("tunnel_down"))
        #expect(try Self.summary(down, "atlas/farcast-system/fatline").headline == [Part(text: "network not read", tone: .secondary, bold: false)])
        #expect(try Self.summary(down, "atlas/farcast-system/shrike").headline == [Part(text: "watch not read", tone: .secondary, bold: false)])
        #expect(try Self.summary(down, "atlas/farcast-system/datasphere").headline.first == Part(text: "seal not read", tone: .secondary, bold: false))
        // Every part said in the secondary tone says what was not read,
        // and no part counts what its figure says was not read.
        for model in [missing, down] {
            for role in ["technocore", "datasphere", "fatline", "shrike"] {
                let summary = try Self.summary(model, "atlas/farcast-system/\(role)")
                for part in summary.headline where part.tone == .secondary {
                    #expect(part.text.hasSuffix("not read"), "\(role): \(part.text)")
                }
                for fact in summary.facts where fact.value == "not read" {
                    let noun = fact.label.split(separator: " ").first.map(String.init) ?? fact.label
                    #expect(!summary.headline.contains { $0.text.hasPrefix("0 ") && $0.text.contains(noun) }, "\(role): \(summary.headlineText) beside \(fact.label)")
                }
            }
        }
    }

    @Test("the name notes, with their links")
    func nameNotes() throws {
        let model = Self.model(try Fixtures.world())
        let notes = { (id: String) in try Self.summary(model, id).noteParts.map(Self.written) }
        #expect(try notes("borealis/farcast-system/technocore") == [
            "Stopped: <renderer=farsight://app/borealis/lab/renderer>, stopped by the cost guard.",
            "Not metered: data through the carrier; bucket storage and operations; registry storage; the cluster's own managed workloads; the GKE cluster fee.",
            "At the limit, TechnoCore stops your applications, highest cost first. It stops applications only, never FarCast's own components.",
        ])
        #expect(try notes("atlas/farcast-system/fatline") == [
            "Coming in: <This Mac=farsight://device/mac>, your tunnel; <ubuntu-vm=farsight://device/ubuntu-vm>, keeper.",
            "Application egress and your tunnel pass here. Image pulls and calls to the provider's API do not.",
        ])
        #expect(try notes("borealis/farcast-system/fatline").first == "Coming in: <This Mac=farsight://device/mac>, your tunnel; <pixel-phone=farsight://device/pixel-phone>, keeper, leaf expired.")
        let provider = "The provider holds encrypted blobs under opaque names. It still sees how many there are, how large each one is, the shape of the tree, and when each is read and written. DataSphere's README lists the rest."
        #expect(try notes("atlas/farcast-system/datasphere") == [
            "Storing here: <notes=farsight://app/atlas/home/notes>, <photos=farsight://app/atlas/home/photos>, <forge=farsight://app/atlas/dev/forge>.",
            "Keepers: <ubuntu-vm=farsight://device/ubuntu-vm>.",
            provider,
        ])
        #expect(try notes("borealis/farcast-system/datasphere") == [
            "Storing here: <wiki=farsight://app/borealis/lab/wiki>, <renderer=farsight://app/borealis/lab/renderer>.",
            "Keepers: <pixel-phone=farsight://device/pixel-phone>, leaf expired.",
            provider,
        ])
        #expect(try notes("atlas/farcast-system/shrike") == ["<forge=farsight://app/atlas/dev/forge> → tracker.example.test: 2 denied"])
        #expect(try notes("borealis/farcast-system/shrike") == ["Nothing refused."])
        // The plain note is the lines' words.
        let atlas = try Self.summary(model, "atlas/farcast-system/datasphere")
        #expect(atlas.note == atlas.noteParts.map { $0.map(\.text).joined() }.joined(separator: "\n"))
        #expect(atlas.note?.hasPrefix("Storing here: notes, photos, forge.\nKeepers: ubuntu-vm.\n") == true)

        // Every link names what it links to.
        for instance in ["atlas", "borealis"] {
            for role in ["technocore", "datasphere", "fatline", "shrike"] {
                for case .link(_, let url) in try Self.summary(model, "\(instance)/farcast-system/\(role)").noteParts.joined() {
                    let target = try #require(SystemSummary.target(of: url), "\(url)")
                    #expect(target.kind == "app" ? model.index.apps[target.id] != nil : model.index.devices[target.id] != nil, "\(url)")
                }
            }
        }
        // An id comes back whole, whatever it holds; any other URL names
        // nothing.
        for id in ["atlas/home/notes", "a b/c?d#e%f", "ünï/ç", "a/tablet"] {
            for kind in ["app", "device"] {
                let url = try #require(SystemSummary.link(kind, id))
                let target = try #require(SystemSummary.target(of: url))
                #expect(target.kind == kind && target.id == id, "\(url)")
            }
        }
        for text in ["https://app/x", "farsight://host/x", "farsight://app/", "farsight://app"] {
            #expect(SystemSummary.target(of: try #require(URL(string: text))) == nil, "\(text)")
        }

        // Stopped apps, grouped by why: "a and b, each <reason>"; with no
        // reason, the name alone.
        let guard_ = Self.model(try RenderHarness.vector("cost_guard_stop"))
        #expect(try Self.summary(guard_, "atlas/farcast-system/technocore").noteParts.map(Self.written).first
            == "Stopped: <api=farsight://app/atlas/shop/api>, stopped by the cost guard; <web=farsight://app/atlas/shop/web>.")
        let floor = Self.model(try RenderHarness.vector("at_floor"))
        #expect(try Self.summary(floor, "atlas/farcast-system/technocore").noteParts.map(Self.written).dropFirst().first
            == "Stopped: <api=farsight://app/atlas/shop/api> and <web=farsight://app/atlas/shop/web>, each stopped by the cost guard.")
        // Keepers, each with its health where it needs saying.
        let keepers = Self.model(try RenderHarness.vector("keepers"))
        #expect(try Self.summary(keepers, "atlas/farcast-system/datasphere").noteParts.map(Self.written).dropFirst().first
            == "Keepers: <laptop=farsight://device/atlas/laptop>, leaf expired; <nas=farsight://device/atlas/nas>, not seen through the tunnel for a day; <phone=farsight://device/atlas/phone>.")
        // A refused line is listed coming in, refused.
        var world = try Fixtures.world()
        let e11 = try #require(world.connections.firstIndex { $0.id == "e11" })
        world.connections[e11].evidence = .denied
        #expect(try Self.summary(Self.model(world), "atlas/farcast-system/fatline").noteParts.map(Self.written).first
            == "Coming in: <This Mac=farsight://device/mac>, your tunnel; <ubuntu-vm=farsight://device/ubuntu-vm>, keeper, refused at the wall.")
        // Where the network was not read now, no one is said to be coming in.
        let down = Self.model(try RenderHarness.vector("tunnel_down"))
        #expect(try !Self.summary(down, "atlas/farcast-system/fatline").noteParts.map(Self.written).contains { $0.hasPrefix("Coming in") })
    }

    @Test("a sealed title in the CLI's words gives the seal's scope in the figure and the headline")
    func sealScope() throws {
        let model = Self.model(try RenderHarness.vector("sealed_replica"))
        let summary = try Self.summary(model, "atlas/farcast-system/datasphere")
        #expect(summary.facts.contains { $0.value == "sealed on 1 of 2" && $0.label == "storage" })
        #expect(summary.headline.first == Part(text: "sealed on 1 of 2", tone: .critical, bold: true))
        #expect(summary.alerts.map(\.title) == ["Storage is sealed on 1 of 2 replicas"] && summary.dotTone == .critical)
        // A title in other words says "sealed".
        let fixture = try Self.summary(Self.model(try Fixtures.world()), "borealis/farcast-system/datasphere")
        #expect(fixture.facts.contains { $0.value == "sealed" && $0.label == "storage" })
        #expect(fixture.headline.first?.text == "sealed")
    }

    @Test("TechnoCore stopped or not deployed adds that it stops none")
    func kernelNotRunning() throws {
        let line = "TechnoCore is what stops applications at the limit. While it is not running, it stops none."
        let none = try Self.summary(Self.model(try RenderHarness.vector("no_kernel")), "atlas/farcast-system/technocore")
        #expect(none.noteParts.first == [.text(line)])
        let fixture = try Fixtures.world()
        let stopped = try Self.editing(fixture, "atlas/farcast-system/technocore") { $0.state = .stopped }
        #expect(try Self.summary(Self.model(stopped), "atlas/farcast-system/technocore").noteParts.first == [.text(line)])
        for state in [AppState.running, .starting, .unknown] {
            let world = try Self.editing(fixture, "atlas/farcast-system/technocore") { $0.state = state }
            #expect(try !Self.summary(Self.model(world), "atlas/farcast-system/technocore").noteParts.contains([.text(line)]), "\(state)")
        }
    }

    @Test("the state and version line")
    func stateLines() throws {
        let healthy = try RenderHarness.vector("healthy")
        #expect(try Self.summary(Self.model(healthy), "atlas/farcast-system/technocore").stateLine == "running · 1 of 1 ready · image sha256:333333333333 · go1.27.5")
        let drift = Self.model(try RenderHarness.vector("drift"))
        #expect(try Self.summary(drift, "atlas/farcast-system/fatline").stateLine == "running · 2 of 2 ready · image sha256:111111111111 · Go release not recorded")
        let unrecorded = try Self.editing(healthy, "atlas/farcast-system/technocore") { $0.version = nil }
        #expect(try Self.summary(Self.model(unrecorded), "atlas/farcast-system/technocore").stateLine == "running · 1 of 1 ready · image not on this machine's record")
        let noKernel = Self.model(try RenderHarness.vector("no_kernel"))
        #expect(try Self.summary(noKernel, "atlas/farcast-system/technocore").stateLine == "not deployed")
        let missing = Self.model(try RenderHarness.vector("reader_missing"))
        #expect(try Self.summary(missing, "atlas/farcast-system/technocore").stateLine == "state not read")
        // Shrike runs by the tunnel's word, but with no reader the workloads
        // were not read, so its image was not either: it is not said to be
        // missing from the record.
        #expect(try Self.summary(missing, "atlas/farcast-system/shrike").stateLine == "running · image not read")
        // With the workloads read, Shrike's version is its container's
        // digest, which no record is checked against.
        #expect(try Self.summary(Self.model(healthy), "atlas/farcast-system/shrike").stateLine == "running · 2 of 2 ready · image sha256:222222222222 · go1.27.4")
        let undigested = try Self.editing(healthy, "atlas/farcast-system/shrike") { $0.version = nil; $0.go = nil }
        #expect(try Self.summary(Self.model(undigested), "atlas/farcast-system/shrike").stateLine == "running · 2 of 2 ready · image digest not read")
        // Stopped, none desired: no count of ready replicas.
        let stopped = try Self.editing(healthy, "atlas/farcast-system/fatline") { $0.state = .stopped; $0.ready = 0; $0.desired = 0 }
        #expect(try Self.summary(Self.model(stopped), "atlas/farcast-system/fatline").stateLine == "stopped · image sha256:111111111111 · go1.27.4")
        // What the CLI sent is escaped.
        let hostile = try Self.editing(healthy, "atlas/farcast-system/datasphere") { $0.version = "sha\nx"; $0.go = "go\u{1B}1" }
        #expect(try Self.summary(Self.model(hostile), "atlas/farcast-system/datasphere").stateLine == "running · 2 of 2 ready · image sha\\nx · go\\x1b1")
        // The fixture carries no counts and no versions.
        let fixture = Self.model(try Fixtures.world())
        for instance in ["atlas", "borealis"] {
            for role in ["technocore", "datasphere", "fatline", "shrike"] {
                #expect(try Self.summary(fixture, "\(instance)/farcast-system/\(role)").stateLine == "running", "\(instance) \(role)")
            }
        }
    }

    @Test("nothing said before is said differently")
    func nothingReworded() throws {
        for (name, world) in [("fixture", try Fixtures.world()), ("healthy", try RenderHarness.vector("healthy"))] {
            let model = Self.model(world)
            let before = try #require(Self.before[name])
            #expect(before.count == 8 || (name == "healthy" && before.count == 4), "\(name): \(before.count)")
            for (id, said) in before {
                let summary = try Self.summary(model, id)
                #expect(summary.facts.map { "\($0.value) | \($0.label)" } == said.facts, "\(name) \(id)")
                // The old lines, in their order, among the new.
                let lines = summary.note?.components(separatedBy: "\n") ?? []
                var rest = lines[...]
                for line in said.notes {
                    guard let at = rest.firstIndex(of: line) else {
                        Issue.record("\(name) \(id): \"\(line)\" is not said, or not in its order: \(lines)")
                        break
                    }
                    rest = rest[(at + 1)...]
                }
                #expect(summary.text.hasSuffix(summary.note ?? ""))
            }
        }
    }

    /// What SystemSummary said before it gained its headlines and name notes, for each FarCast
    /// component in the fixture and the `healthy` vector: each figure as "value | label", and
    /// each line of its notes.
    static let before: [String: [String: (facts: [String], notes: [String])]] = [
        "fixture": [
            "atlas/farcast-system/technocore": (
                facts: [
                    "$29.00 | confirmed through Nov 10",
                    "$12.80 | expected, the open window",
                    "$150.00 | the kernel's cost limit",
                    "ok | level · total 28% of the limit",
                    "0 | apps stopped",
                    "not recorded | at the instance floor",
                ],
                notes: [
                    "Not metered: data through the carrier; bucket storage and operations; registry storage; the cluster's own managed workloads; the GKE cluster fee.",
                    "At the limit, TechnoCore stops your applications, highest cost first. It stops applications only, never FarCast's own components.",
                ]
            ),
            "atlas/farcast-system/shrike": (
                facts: [
                    "3 | lines watched",
                    "1 | refusal seen",
                ],
                notes: [
                    "forge → tracker.example.test: 2 denied",
                ]
            ),
            "atlas/farcast-system/fatline": (
                facts: [
                    "3 | lines out, counted",
                    "1 | refused at the wall",
                    "1 | declared, never used",
                    "2 | devices coming in",
                ],
                notes: [
                    "Application egress and your tunnel pass here. Image pulls and calls to the provider's API do not.",
                ]
            ),
            "atlas/farcast-system/datasphere": (
                facts: [
                    "3 | apps storing here",
                    "1 | keeper",
                    "0 | keepers needing attention",
                    "not sealed | storage",
                ],
                notes: [
                    "The provider holds encrypted blobs under opaque names. It still sees how many there are, how large each one is, the shape of the tree, and when each is read and written. DataSphere's README lists the rest.",
                ]
            ),
            "borealis/farcast-system/technocore": (
                facts: [
                    "$48.00 | confirmed through Nov 10",
                    "$7.20 | expected, the open window",
                    "$60.00 | the kernel's cost limit",
                    "90% | level · total 92% of the limit",
                    "1 | app stopped",
                    "not recorded | at the instance floor",
                ],
                notes: [
                    "Not metered: data through the carrier; bucket storage and operations; registry storage; the cluster's own managed workloads; the GKE cluster fee.",
                    "At the limit, TechnoCore stops your applications, highest cost first. It stops applications only, never FarCast's own components.",
                ]
            ),
            "borealis/farcast-system/shrike": (
                facts: [
                    "2 | lines watched",
                    "0 | refusals seen",
                ],
                notes: [
                    "Nothing refused.",
                ]
            ),
            "borealis/farcast-system/fatline": (
                facts: [
                    "2 | lines out, counted",
                    "0 | refused at the wall",
                    "0 | declared, never used",
                    "2 | devices coming in",
                ],
                notes: [
                    "Application egress and your tunnel pass here. Image pulls and calls to the provider's API do not.",
                ]
            ),
            "borealis/farcast-system/datasphere": (
                facts: [
                    "2 | apps storing here",
                    "1 | keeper",
                    "1 | keeper needing attention",
                    "sealed | storage",
                ],
                notes: [
                    "The provider holds encrypted blobs under opaque names. It still sees how many there are, how large each one is, the shape of the tree, and when each is read and written. DataSphere's README lists the rest.",
                ]
            ),
        ],
        "healthy": [
            "atlas/farcast-system/technocore": (
                facts: [
                    "$4.64 | confirmed through Nov 8",
                    "$18.05 | expected, the open window",
                    "$50.00 | the kernel's cost limit",
                    "ok | level · total 45% of the limit",
                    "0 | apps stopped",
                    "no | at the instance floor",
                ],
                notes: [
                    "Not metered: data through the carrier (egress and load-balancer processing); bucket storage and operations; registry storage; the cluster's own managed workloads (modelled at about $37/month in the floor, unverified); the GKE cluster fee, if the free credit is spent on another cluster.",
                    "At the limit, TechnoCore stops your applications, highest cost first. It stops applications only, never FarCast's own components.",
                ]
            ),
            "atlas/farcast-system/shrike": (
                facts: [
                    "1 | line watched",
                    "0 | refusals seen",
                ],
                notes: [
                    "counted by fatline-5d8c7b9f4-x2k7q since Nov 11 09:00 · 1 of 2 FatLine replicas · every count is a floor",
                    "Nothing refused.",
                ]
            ),
            "atlas/farcast-system/fatline": (
                facts: [
                    "1 | line out, counted",
                    "0 | refused at the wall",
                    "1 | declared, never used",
                    "2 | devices coming in",
                ],
                notes: [
                    "counted by fatline-5d8c7b9f4-x2k7q since Nov 11 09:00 · 1 of 2 FatLine replicas · every count is a floor",
                    "Application egress and your tunnel pass here. Image pulls and calls to the provider's API do not.",
                ]
            ),
            "atlas/farcast-system/datasphere": (
                facts: [
                    "2 | apps wired to storage, not counted",
                    "1 | keeper",
                    "0 | keepers needing attention",
                    "not sealed | storage",
                ],
                notes: [
                    "The provider holds encrypted blobs under opaque names. It still sees how many there are, how large each one is, the shape of the tree, and when each is read and written. DataSphere's README lists the rest.",
                ]
            ),
        ],
    ]

}

/// When a FarCast card is a marker, a glance or full.
@Suite("A panel's level")
struct PanelLevelTests {
    @Test("a card's level changes at an app's glance width on its screen, max(90, 0.08 × the screen's width), and at the scale an app turns full at, 0.4, whatever its width", arguments: [402, 1120, 1440, 2560, 200] as [CGFloat])
    func levels(screenWidth: CGFloat) {
        let glance = max(90, 0.08 * screenWidth)
        #expect(MapLevels.glanceWidth(screenWidth: screenWidth) == glance)
        // Short of full, by the drawn width alone.
        for scale in [CGFloat(0.01), 0.2, 0.3999] {
            #expect(PanelLevel.card(scale: scale, drawnWidth: glance.nextDown, screenWidth: screenWidth) == .marker, "\(scale)")
            #expect(PanelLevel.card(scale: scale, drawnWidth: glance, screenWidth: screenWidth) == .glance, "\(scale)")
            #expect(PanelLevel.card(scale: scale, drawnWidth: 2000, screenWidth: screenWidth) == .glance, "\(scale)")
            #expect(PanelLevel.card(scale: scale, drawnWidth: 0, screenWidth: screenWidth) == .marker, "\(scale)")
        }
        // From 0.4, full, however narrow it is drawn.
        for width in [CGFloat(0), glance.nextDown, 2000] {
            #expect(PanelLevel.card(scale: 0.4, drawnWidth: width, screenWidth: screenWidth) == .full, "\(width)")
            #expect(PanelLevel.card(scale: 1, drawnWidth: width, screenWidth: screenWidth) == .full, "\(width)")
        }
    }

    @Test("a card as wide as its screen: on an upright phone 402 wide, full at 0.4, a glance at 0.3 (120.6 points, past 90), a marker at 0.2 (80.4); in a window 1440 wide, a glance at 0.39 (561.6 points, past 115.2), a marker at 0.07 (100.8, under 115.2)")
    func cardsByScale() {
        let phone: CGFloat = 402, window: CGFloat = 1440
        #expect(PanelLevel.card(scale: 0.4, drawnWidth: phone * 0.4, screenWidth: phone) == .full)
        #expect(PanelLevel.card(scale: 0.3, drawnWidth: phone * 0.3, screenWidth: phone) == .glance)
        #expect(PanelLevel.card(scale: 0.2, drawnWidth: phone * 0.2, screenWidth: phone) == .marker)
        #expect(PanelLevel.card(scale: 0.39, drawnWidth: window * 0.39, screenWidth: window) == .glance)
        #expect(PanelLevel.card(scale: 0.07, drawnWidth: window * 0.07, screenWidth: window) == .marker)
    }
}
