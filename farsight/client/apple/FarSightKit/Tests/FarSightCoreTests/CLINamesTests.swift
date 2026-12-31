import Foundation
import Testing
@testable import FarSightCore

/// Which line may name what (`CLINames`), as a table of its own: the names
/// this Mac holds down one side, and what a line does with a name across.
@Suite("What each line may name")
struct CLINamesTests {
    typealias R = InstallReplies

    // MARK: - The rows

    @Test("every line the app runs has its row, and names what the row says")
    func rows() throws {
        let rows: [String: CLINames.Rule] = [
            "version": .nothing, "instances": .nothing, "install_check": .nothing,
            "install_check_project": .chosen(try inputs(.existing("proj-atlas")), makesKeys: false),
            "install_check_new_project": .chosen(try inputs(.new), makesKeys: false),
            "install_setup_project": .chosen(try inputs(.existing("proj-atlas")), makesKeys: true),
            "install_setup_new_project": .chosen(try inputs(.new), makesKeys: true),
            "install_show": .held("atlas"), "install_verify": .held("atlas"), "install_verify_again": .held("atlas"),
            "install_plan": .held("atlas"), "install_confirm": .held("atlas"),
            "abandon_plan": .held("atlas"), "abandon_confirm": .held("atlas"),
            "release_plan": .recorded("atlas"), "release_confirm": .recorded("atlas"),
            "release_plan_delete_data": .recorded("atlas"), "release_confirm_delete_data": .recorded("atlas"),
            "world": .readable("atlas"), "storage_key_export": .readable("atlas"),
        ]
        #expect(rows.keys.sorted() == (try Vectors.argv()).keys.sorted())
        for line in try CLICommandTests.lines() {
            #expect(line.command.names == rows[line.key], "\(line.key)")
            // Each value that is an instance's name in the argv is the one
            // that is held to the table.
            let named = try #require(Vectors.argv()[line.key]).contains { $0 == "<name>" || $0 == "<instance>" }
            #expect((line.command.names.name != nil) == named, "\(line.key)")
        }
    }

    private func inputs(_ project: InstallProject) throws -> InstallInputs { try CLICommandTests.inputs(project).inputs }

    // MARK: - The names

    struct Held: CustomTestStringConvertible, Sendable {
        var testDescription: String
        var record = false
        var entry: PendingInstall?
        /// Whether each of the three may name it.
        var held: Bool, recorded: Bool, readable: Bool
    }

    /// Each stands under the name birch.
    static let table: [Held] = [
        Held(testDescription: "nothing of the name", held: false, recorded: false, readable: false),
        Held(testDescription: "an instance", record: true, held: true, recorded: true, readable: true),
        Held(testDescription: "a pending install", entry: R.pending("birch", .verified), held: true, recorded: false, readable: false),
        Held(testDescription: "a pending install in a state this app does not know", entry: R.pending("birch", .unknown), held: true, recorded: false, readable: false),
        Held(testDescription: "what is left of a pending install", entry: R.unread("birch", .pendingUnrecorded), held: true, recorded: false, readable: false),
        Held(testDescription: "an entry that cannot be read", entry: R.unread("birch", .recordUnreadable), held: false, recorded: false, readable: false),
        Held(testDescription: "an entry of a kind this app does not know", entry: R.pending("birch", .verified, kind: .unknown), held: false, recorded: false, readable: false),
        Held(testDescription: "a device add", entry: R.pending("birch", .verified, kind: .deviceAdd), held: false, recorded: false, readable: false),
        // An install that stopped as it was handed over: a release takes it.
        Held(testDescription: "an instance and its install", record: true, entry: R.pending("birch", .verified), held: true, recorded: true, readable: false),
        // The instance is meant, and never the device being added to it.
        Held(testDescription: "an instance and a device add", record: true, entry: R.pending("birch", .verified, kind: .deviceAdd), held: true, recorded: true, readable: false),
    ]

    static func names(_ instances: [String], _ pending: [PendingInstall] = [], offer: InstallOffer? = nil) -> CLINames {
        CLINames(CLIListing(stamp: CLIStamp(version: "v", commit: Fixture.appCommit), instances: instances.map { R.instance($0, .running) }, pending: pending), offer: offer)
    }

    @Test("a line names what farcast lists, by what it does with it, and never a device add", arguments: table)
    func names(_ row: Held) {
        let names = Self.names(row.record ? ["birch"] : [], row.entry.map { [$0] } ?? [])
        for (rule, may) in [(CLINames.Rule.held("birch"), row.held), (.recorded("birch"), row.recorded), (.readable("birch"), row.readable)] {
            #expect(names.refusal(rule)?.kind == (may ? nil : .notFound), "\(rule)")
        }
        #expect(names.refusal(.held("ash"))?.kind == .notFound)
        #expect(names.refusal(.nothing) == nil)
    }

    @Test("a name that farcast could not have given is taken for none, though it is listed", arguments: ["", "Birch", "-o", "a/b", "../birch", "farcast-birch", "birch-", "birch\n"])
    func shape(_ name: String) {
        let names = Self.names([name], offer: R.offer())
        for rule in [CLINames.Rule.held(name), .recorded(name), .chosen(Self.chosen(name: name), makesKeys: false)] {
            #expect(names.refusal(rule)?.kind == .usage, "\(rule)")
        }
        #expect(names.refusal(.readable(name)) != nil)
    }

    // MARK: - What the operator chose

    /// One of the regions in `R.offer()`.
    static let region = "north-one1"

    static func chosen(name: String = "birch", project: InstallProject = .new, region: String = region, cents: Int = 11050) -> InstallInputs {
        InstallInputs(cloud: .google, name: name, project: project, region: region, costLimitCents: cents)
    }

    @Test("a check and a new setup take the name the operator chose, held here or not, but for a device add's")
    func chosenName() {
        let names = Self.names(["ash"], [R.pending("elm", .verified), R.pending("fir", .verified, kind: .deviceAdd), R.pending("ash", .verified, kind: .deviceAdd)], offer: R.offer())
        for makesKeys in [false, true] {
            // Whether it is taken is farcast's to say.
            for name in ["birch", "ash", "elm"] { #expect(names.refusal(.chosen(Self.chosen(name: name), makesKeys: makesKeys)) == nil, "\(name)") }
            #expect(names.refusal(.chosen(Self.chosen(name: "fir"), makesKeys: makesKeys))?.kind == .nameTaken)
        }
    }

    @Test("their region is one that farcast offered, their limit a sum and their project an ID")
    func chosenValues() throws {
        let offered = Self.names([], offer: R.offer())
        try #require(R.offer().catalogue.region(Self.region) != nil)
        for makesKeys in [false, true] {
            func kind(_ names: CLINames, _ inputs: InstallInputs) -> InstallFailure.Kind? { names.refusal(.chosen(inputs, makesKeys: makesKeys))?.kind }
            #expect(kind(offered, Self.chosen()) == nil)
            #expect(kind(offered, Self.chosen(region: "mars-north1")) == .usage)
            #expect(kind(Self.names([]), Self.chosen()) == .usage, "nothing was offered")
            for cents in [0, -1, World.maxCents + 1] { #expect(kind(offered, Self.chosen(cents: cents)) == .usage, "\(cents)") }
            for cents in [1, World.maxCents] { #expect(kind(offered, Self.chosen(cents: cents)) == nil, "\(cents)") }
            for id in ["", "My project", "123456789012", "--yes"] { #expect(kind(offered, Self.chosen(project: .existing(id))) == .usage, "\(id)") }
            #expect(kind(offered, Self.chosen(project: .existing("proj-birch"))) == nil)
        }
    }

    @Test("keys are made only for an install that this farcast can finish")
    func ability() {
        let inputs = Self.chosen()
        for ability in InstallOffer.Ability.allCases {
            var offer = R.offer()
            offer.ability = ability
            let names = Self.names([], offer: offer)
            #expect(names.refusal(.chosen(inputs, makesKeys: true))?.kind == (ability.canInstall ? nil : .usage), "\(ability)")
            #expect(names.refusal(.chosen(inputs, makesKeys: false)) == nil, "\(ability)")
        }
    }
}
