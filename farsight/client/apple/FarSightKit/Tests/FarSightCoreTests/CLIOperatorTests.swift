import Foundation
import Synchronization
import Testing
@testable import FarSightCore

/// The operator that runs farcast for the wizard, against an executor that
/// runs nothing (ADR 0021 decision 9): it is the last to look before a line
/// that may cost money or destroy data, so each rule it holds has a test that
/// asks for what the rule refuses.
@Suite("The operator that runs farcast for the wizard")
struct CLIOperatorTests {
    typealias Step = ScriptedExecutor.Step
    static let keeps = PlanCommand.release(deletesData: false), deletes = PlanCommand.release(deletesData: true)
    static let config = Fixture.settings.configDirectory

    /// Where Go's vector says that a copy of the storage keys is, and what it
    /// is locked with here.
    static let copy = "/Users/you/Documents/atlas-storage-keys.yaml", passphrase = "correct horse battery staple"

    /// One setup's line, as Cloud Shell prints it.
    static let line = InstallReplies.line("atlas")

    static func inputs(_ project: InstallProject = .existing("proj-atlas")) -> InstallInputs {
        InstallInputs(cloud: .google, name: "atlas", project: project, region: "europe-west1", costLimitCents: 11050)
    }

    /// The digest in one of Go's plans.
    static func digest(_ plan: String) throws -> String {
        try CLIDocuments.plan(try Vectors.data("plan/\(plan).json"), of: planned(plan), for: "atlas").document.digest
    }

    private static func planned(_ plan: String) -> PlanCommand {
        plan == "install" ? .install : plan == "install_abandon" ? .abandon : plan == "release_delete_data" ? deletes : keeps
    }

    static func argv(_ command: InstallCommand) throws -> [String] {
        try #require(CLICommand(command)).arguments(configDirectory: config)
    }

    static func said(_ vector: String) throws -> Step { .result(Fixture.exited(0, try Vectors.data(vector))) }

    /// farcast on a Mac that holds atlas and three that are pending, each step
    /// answered as Go's vectors have it.
    struct Farcast {
        let executor: ScriptedExecutor
        let cli: CLIOperator

        init(instances: String = "instances/pending.json", probe: FakeProbe? = nil, appCommit: String? = Fixture.appCommit) throws {
            executor = try Fixture.executor(instances: instances)
            var disk = probe ?? Fixture.probe()
            if probe == nil, let folder = ChildEnvironment.directory(of: CLIOperatorTests.copy) { disk.entries[folder] = Fixture.directory }
            cli = Fixture.operator(executor, appCommit: appCommit, probe: disk)
            for (command, vector) in try CLIOperatorTests.steps() { try answer(command, CLIOperatorTests.said(vector)) }
        }

        func answer(_ command: InstallCommand, _ step: Step) throws {
            executor.answer(try CLIOperatorTests.argv(command), with: step)
        }

        func answer(_ command: InstallCommand, _ vector: String) throws { try answer(command, CLIOperatorTests.said(vector)) }

        func lists(_ vector: String) throws { try answer(.listing, vector) }

        /// What `command` needs to have gone before it: an offer, or a plan.
        func prepare(for command: InstallCommand) async throws {
            switch command {
            case .check, .setup: _ = await run(.offer)
            case .confirm(let planned, let name, _):
                if planned == CLIOperatorTests.deletes { try await findData() }
                _ = await run(.plan(planned, name: name))
            case .plan(CLIOperatorTests.deletes, _): try await findData()
            case .listing, .offer, .show, .verify, .plan, .storage, .copyKeys: break
            }
        }

        /// A release that keeps the data is planned, and blocked for it.
        func findData() async throws {
            let command = InstallCommand.plan(CLIOperatorTests.keeps, name: "atlas")
            try answer(command, "plan/release_blocked.json")
            _ = await run(command)
            try answer(command, "plan/release.json")
        }

        /// Every run is handed the passphrase, and only the copy of the keys
        /// is to take it.
        @discardableResult
        func run(_ command: InstallCommand) async -> InstallReply { await cli.run(command, secret: try? Passphrase(CLIOperatorTests.passphrase)) { _ in } }

        /// Why it was not done; nil where it was.
        func failure(_ command: InstallCommand) async -> InstallFailure? {
            if case .failed(let failure) = await run(command) { failure } else { nil }
        }

        /// The names of the lines run since the first `count`.
        func lines(since count: Int = 0) throws -> [String] {
            let known = try CLIOperatorTests.everyLine()
            return try executor.invocations.dropFirst(count).map { try #require(known[$0.arguments], "a line that is not the app's") }
        }
    }

    /// Every step, and the vector that answers it.
    static func steps() throws -> [(InstallCommand, String)] {
        [
            (.offer, "install/check_offer.json"),
            (.check(inputs()), "install/check_ok.json"),
            (.check(inputs(.new)), "install/check_new_project.json"),
            (.setup(inputs()), "install/setup.json"),
            (.setup(inputs(.new)), "install/setup_new_project.json"),
            (.show("atlas"), "install/setup.json"),
            (.verify(name: "atlas", line: line), "install/verified.json"),
            (.verify(name: "atlas", line: nil), "install/verified_before.json"),
            (.plan(.install, name: "atlas"), "plan/install.json"),
            (.confirm(.install, name: "atlas", digest: try digest("install")), "install/result.json"),
            (.plan(.abandon, name: "atlas"), "plan/install_abandon.json"),
            (.confirm(.abandon, name: "atlas", digest: try digest("install_abandon")), "install/abandon.json"),
            (.plan(keeps, name: "atlas"), "plan/release.json"),
            (.confirm(keeps, name: "atlas", digest: try digest("release")), "install/release_result.json"),
            (.plan(deletes, name: "atlas"), "plan/release_delete_data.json"),
            (.confirm(deletes, name: "atlas", digest: try digest("release_delete_data")), "install/release_result.json"),
            (.storage("atlas"), "world/healthy.json"),
            (.copyKeys(name: "atlas", path: copy), "storage/key_export.json"),
        ]
    }

    /// Each whole line the app may run, by argv.json's name for it.
    private static func everyLine() throws -> [[String]: String] {
        var known: [[String]: String] = [:]
        let values = ["name": "atlas", "project": "proj-atlas", "region": "europe-west1", "cost_limit": "110.50", "path": copy]
        for key in try Vectors.argv().keys {
            for plan in ["install", "install_abandon", "release", "release_delete_data"] {
                known[try Vectors.argv(key, config: config, instance: "atlas", values.merging(["digest": digest(plan)]) { $1 })] = key
            }
        }
        return known
    }

    // MARK: - The lines

    @Test("each step runs its own line and no other, after farcast said which it is and what this Mac holds")
    func lines() async throws {
        let keys = [
            "install_check", "install_check_project", "install_check_new_project", "install_setup_project", "install_setup_new_project",
            "install_show", "install_verify", "install_verify_again", "install_plan", "install_confirm", "abandon_plan", "abandon_confirm",
            "release_plan", "release_confirm", "release_plan_delete_data", "release_confirm_delete_data", "world", "storage_key_export",
        ]
        let steps = try Self.steps()
        #expect(steps.count == keys.count)
        let environment = try ChildEnvironment.build(parent: Fixture.parent)
        for (step, key) in zip(steps, keys) {
            let farcast = try Farcast()
            try await farcast.prepare(for: step.0)
            let before = farcast.executor.invocations.count
            #expect(await farcast.failure(step.0) == nil, "\(key)")
            #expect(try farcast.lines(since: before) == (key == "install_check" ? [key] : ["version", "instances", key]))
            let run = try #require(farcast.executor.invocations.last)
            #expect(run.executable == Fixture.settings.farcast && run.environment == environment)
            #expect(run.outputLimit == CLILimits.output && run.errorLimit == CLILimits.error)
            #expect(run.kind == step.0.kind, "\(key): the flow and the executor are told of two kinds")
            #expect(farcast.executor.inputs.last == (key == "install_verify" ? Self.line : key == "storage_key_export" ? Self.passphrase : nil), "\(key)")
        }
        let farcast = try Farcast()
        guard case .listing(let listing) = await farcast.run(.listing) else { throw Lost() }
        #expect(listing.instances.map(\.name) == ["atlas"] && listing.pending.map(\.name) == ["beacon", "comet", "delta", "ember", "finch"])
        #expect(try farcast.lines() == ["version", "instances"])
    }

    struct Lost: Error {}

    @Test("what comes back is what was asked for, read by the step's own reader")
    func replies() async throws {
        for (command, vector) in try Self.steps() {
            let farcast = try Farcast(), data = try Vectors.data(vector)
            try await farcast.prepare(for: command)
            let want: InstallReply = switch command {
            case .listing: throw Lost()
            case .offer: .offer(try CLIDocuments.offer(data).document)
            case .check(let inputs): .checked(try CLIDocuments.check(data, of: inputs).document)
            case .setup, .show: .setup(try CLIDocuments.setup(data, for: "atlas").document)
            case .verify: .verified
            case .plan(let planned, _): .plan(try CLIDocuments.plan(data, of: planned, for: "atlas").document)
            case .confirm(.install, _, _): .installed(try CLIDocuments.result(data, of: "atlas").document)
            case .confirm(.abandon, _, _): .abandoned(try CLIDocuments.abandon(data, of: "atlas").document)
            case .confirm(.release, _, _): .released(try CLIDocuments.release(data, of: "atlas").document)
            case .storage: .storage(StorageState(try CLIDocuments.world(data, asReadOf: "atlas").world, of: "atlas"))
            case .copyKeys: .copied(path: Self.copy)
            }
            #expect(await farcast.run(command) == want, "\(vector)")
        }
    }

    @Test("a farcast is run as long as the table gives it, and a confirm to its own end")
    func deadlines() async throws {
        let table = CLIDeadlines()
        #expect(table.verification > .seconds(600), "farcast could not say why it stopped")
        #expect(table.world >= .seconds(60))
        let want: [String: Duration] = [
            "version": table.version, "instances": table.instances, "world": table.world, "install_check": table.look,
            "install_check_project": table.look, "install_check_new_project": table.look, "install_show": table.look,
            "install_setup_project": table.setup, "install_setup_new_project": table.setup,
            "install_verify": table.verification, "install_verify_again": table.verification,
            "install_plan": table.plan, "release_plan": table.plan, "release_plan_delete_data": table.plan, "abandon_plan": table.abandonPlan,
        ]
        let letRun = ["install_confirm", "abandon_confirm", "release_confirm", "release_confirm_delete_data", "storage_key_export"]
        #expect((want.keys + letRun).sorted() == (try Vectors.argv()).keys.sorted())
        for line in try CLICommandTests.lines() {
            #expect(want[line.key] == table.deadline(of: line.command), "\(line.key)")
            // Only what nothing may stop is without one.
            #expect((table.deadline(of: line.command) == nil) == (line.kind == .confirm || line.kind == .copy), "\(line.key)")
        }
        var own = CLIDeadlines()
        (own.version, own.instances, own.verification) = (.seconds(1), .seconds(2), .seconds(3))
        let farcast = try Farcast(), cli = Fixture.operator(farcast.executor, deadlines: own)
        _ = await cli.run(.verify(name: "atlas", line: nil)) { _ in }
        #expect(farcast.executor.invocations.map(\.timeout) == [.seconds(1), .seconds(2), .seconds(3)])
    }

    @Test("a Mac that holds nothing yet has no configuration directory, and this alone of the two runs farcast on it")
    func newMac() async throws {
        var probe = Fixture.probe()
        probe.entries[Self.config] = nil
        probe.entries["/Users/op/Library/Application Support"] = Fixture.directory
        let farcast = try Farcast(instances: "instances/empty.json", probe: probe)
        #expect(await farcast.failure(.listing) == nil)
        let reader = Fixture.reader(farcast.executor, probe: probe), ran = farcast.executor.invocations.count
        #expect(await awaitFailure { _ = try await reader.listing() } != nil)
        #expect(farcast.executor.invocations.count == ran)
    }

    // MARK: - What a line may name

    @Test("a name that this Mac does not hold, or holds as something else, is given to no line")
    func foreignNames() async throws {
        for (name, isHeld) in [("beacon", true), ("finch", true), ("delta", false), ("ember", false), ("birch", false), ("Atlas", false)] {
            let farcast = try Farcast()
            for command in [InstallCommand.show(name), .verify(name: name, line: nil), .plan(.install, name: name), .plan(.abandon, name: name)] {
                let before = farcast.executor.invocations.count
                let failure = await farcast.failure(command)
                // What it holds is asked, and the script has no answer to it.
                #expect(failure?.kind == (isHeld ? .notStarted : .notFound), "\(command)")
                #expect(farcast.executor.invocations.count - before == (isHeld ? 3 : 2), "\(command)")
            }
            for command in [InstallCommand.plan(Self.keeps, name: name), .storage(name), .copyKeys(name: name, path: Self.copy)] {
                let before = farcast.executor.invocations.count
                #expect(await farcast.failure(command)?.kind == .notFound, "\(command)")
                #expect(try farcast.lines(since: before) == ["version", "instances"], "\(command)")
            }
        }
    }

    @Test("it is the listing before the line that counts, and not an earlier one")
    func namesOfNow() async throws {
        let farcast = try Farcast()
        #expect(await farcast.failure(.listing) == nil)
        try farcast.lists("instances/empty.json")
        #expect(await farcast.failure(.storage("atlas"))?.kind == .notFound)
        #expect(try farcast.lines() == ["version", "instances", "version", "instances"])
    }

    @Test("nothing is checked or set up in a region that farcast has not offered, or in one it offered before it was another build")
    func regions() async throws {
        for command in [InstallCommand.check(Self.inputs()), .setup(Self.inputs())] {
            let farcast = try Farcast()
            #expect(await farcast.failure(command)?.kind == .usage)
            #expect(try farcast.lines() == ["version", "instances"])
            #expect(await farcast.failure(.offer) == nil)
            var elsewhere = Self.inputs()
            elsewhere.region = "mars-north1"
            let before = farcast.executor.invocations.count
            for other in [InstallCommand.check(elsewhere), .setup(elsewhere)] { #expect(await farcast.failure(other)?.kind == .usage) }
            #expect(try farcast.lines(since: before) == ["version", "instances", "version", "instances"])
            #expect(await farcast.failure(command) == nil)
            // Another build came in between, and is gone again.
            farcast.executor.answer(try Vectors.argv("version", config: Self.config), with: Self.otherBuild("version/version.json"))
            #expect(await farcast.failure(.listing)?.kind == .otherCommit)
            farcast.executor.answer(try Vectors.argv("version", config: Self.config), with: try Self.said("version/version.json"))
            #expect(await farcast.failure(command)?.kind == .usage)
        }
    }

    @Test("no command is made for a cloud that farcast has no adapter for")
    func otherCloud() async throws {
        let farcast = try Farcast()
        var inputs = Self.inputs()
        inputs.cloud = .amazon
        for command in [InstallCommand.check(inputs), .setup(inputs)] { #expect(await farcast.failure(command)?.kind == .usage) }
        #expect(farcast.executor.invocations.isEmpty)
    }

    // MARK: - The commit

    private static func otherBuild(_ vector: String) -> Step {
        .result(Fixture.exited(0, (try? Vectors.data(vector, replacing: Fixture.appCommit, with: "1234567")) ?? Data()))
    }

    @Test("a farcast of another commit than the app's is not given a line, wherever it says so")
    func commitBefore() async throws {
        for (command, _) in try Self.steps() where command != .offer {
            for said in ["version", "instances"] {
                let farcast = try Farcast()
                try await farcast.prepare(for: command)
                let vector = said == "version" ? "version/version.json" : "instances/pending.json"
                farcast.executor.answer(try Vectors.argv(said, config: Self.config), with: Self.otherBuild(vector))
                let before = farcast.executor.invocations.count
                let failure = try #require(await farcast.failure(command))
                #expect(failure.kind == .otherCommit && failure.message.contains("1234567") && failure.answer == nil, "\(command)")
                #expect(try farcast.lines(since: before) == (said == "version" ? ["version"] : ["version", "instances"]), "\(command)")
            }
        }
    }

    @Test("a document of another commit is not gone by, though the check before it passed; of a confirm it is kept, and said to have been one")
    func commitAfter() async throws {
        for (command, vector) in try Self.steps() {
            let farcast = try Farcast()
            try await farcast.prepare(for: command)
            try farcast.answer(command, Self.otherBuild(vector))
            let failure = try #require(await farcast.failure(command), "\(command)")
            // A copy may be there, and whose it is cannot be told.
            #expect(failure.kind == (command.kind == .copy ? .answerUnread : .otherCommit) && failure.message.contains("1234567"), "\(command)")
            let isConfirm = if case .confirm = command { true } else { false }
            #expect((failure.answer?.text == String(decoding: try Vectors.data(vector, replacing: Fixture.appCommit, with: "1234567"), as: UTF8.self)) == isConfirm)
            #expect(failure.message.contains("may have done") == isConfirm)
        }
    }

    @Test("an app that does not know its own commit runs nothing, and neither does one whose settings need attention")
    func nothingRuns() async throws {
        let blind = try Farcast(appCommit: nil), lost = try Farcast(probe: FakeProbe())
        for (command, _) in try Self.steps() + [(.listing, "")] {
            if case .confirm = command { continue }
            if command == .plan(Self.deletes, name: "atlas") { continue }
            #expect(await blind.failure(command)?.kind == .otherCommit, "\(command)")
            let failure = await lost.failure(command)
            #expect(failure?.kind == .notStarted && failure?.message.contains("Settings need attention") == true, "\(command)")
        }
        #expect(blind.executor.invocations.isEmpty && lost.executor.invocations.isEmpty)
    }

    @Test("farcast's own word on a version is not the app's")
    func ownSkew() async throws {
        let farcast = try Farcast(), plan = InstallCommand.plan(.install, name: "atlas")
        try farcast.answer(plan, .result(Fixture.exited(1, Self.refusal("version_skew"))))
        #expect(await farcast.failure(plan)?.kind == .versionSkew)
    }

    // MARK: - The digest

    private static func refusal(_ kind: String, _ message: String = "farcast's words") -> Data {
        Data("{\"error\":{\"message\":\"\(message)\",\"code\":1,\"kind\":\"\(kind)\"}}\n".utf8)
    }

    /// A confirm of what farcast planned as `plan`.
    private static func confirm(_ plan: String) throws -> InstallCommand {
        .confirm(planned(plan), name: "atlas", digest: try digest(plan))
    }

    @Test("a confirm that no plan of this operator's stands behind is not run", arguments: ["install", "install_abandon", "release", "release_delete_data"])
    func foreignDigest(_ plan: String) async throws {
        let farcast = try Farcast(), confirm = try Self.confirm(plan)
        #expect(await farcast.failure(confirm)?.kind == .planChanged, "nothing was planned")
        #expect(farcast.executor.invocations.isEmpty)
        try await farcast.prepare(for: confirm)
        let ran = farcast.executor.invocations.count
        let other = InstallCommand.confirm(Self.planned(plan), name: "atlas", digest: "sha256:" + String(repeating: "0a", count: 32))
        #expect(await farcast.failure(other)?.kind == .planChanged, "another digest")
        for swapped in PlanCommand.allCases where swapped != Self.planned(plan) {
            #expect(await farcast.failure(.confirm(swapped, name: "atlas", digest: try Self.digest(plan)))?.kind == .planChanged, "\(swapped)")
        }
        #expect(farcast.executor.invocations.count == ran)
        #expect(await farcast.failure(confirm) == nil)
    }

    @Test("a digest is confirmed once, whatever became of the first confirm")
    func onceWhatever() async throws {
        let confirm = try Self.confirm("install")
        let ends: [(String, (Farcast) throws -> Void)] = [
            ("it was done", { _ in }),
            ("farcast refused it", { try $0.answer(confirm, .result(Fixture.exited(1, Self.refusal("internal")))) }),
            ("it was never started", { try $0.answer(confirm, .result(ExecutionResult(outcome: .launchFailed("no")))) }),
            ("its answer was no answer", { try $0.answer(confirm, .result(Fixture.exited(0, Data("half".utf8)))) }),
            ("this Mac could not be listed", { try $0.answer(.listing, .result(Fixture.exited(1, Self.refusal("internal")))) }),
            ("this Mac holds it no more", { try $0.lists("instances/empty.json") }),
            ("farcast was another build", { $0.executor.answer(try Vectors.argv("version", config: Self.config), with: Self.otherBuild("version/version.json")) }),
        ]
        for (what, spoil) in ends {
            let farcast = try Farcast()
            try await farcast.prepare(for: confirm)
            try spoil(farcast)
            _ = await farcast.run(confirm)
            // All is well again, and it is still spent.
            farcast.executor.answer(try Vectors.argv("version", config: Self.config), with: try Self.said("version/version.json"))
            try farcast.lists("instances/pending.json")
            try farcast.answer(confirm, "install/result.json")
            let ran = farcast.executor.invocations.count
            #expect(await farcast.failure(confirm)?.kind == .planChanged, "\(what)")
            #expect(farcast.executor.invocations.count == ran, "\(what)")
        }
    }

    @Test("a plan that a newer one, a blocked one or a listing without its name took the place of is not confirmed")
    func overtaken() async throws {
        let confirm = try Self.confirm("release"), plan = InstallCommand.plan(Self.keeps, name: "atlas")
        let ways: [(String, (Farcast) async throws -> Void)] = [
            ("a newer one failed", {
                try $0.answer(plan, .result(Fixture.exited(1, Self.refusal("forbidden"))))
                #expect(await $0.failure(plan)?.kind == .forbidden)
            }),
            ("a newer one came", {
                try $0.answer(plan, "plan/release_not_counted.json")
                #expect(await $0.failure(plan) == nil)
            }),
            ("a blocked one came", {
                try $0.answer(plan, "plan/release_blocked.json")
                #expect(await $0.failure(plan) == nil)
            }),
            ("it is gone from the listing", {
                try $0.lists("instances/empty.json")
                #expect(await $0.failure(.listing) == nil)
                try $0.lists("instances/pending.json")
            }),
            ("another build answered in between", {
                $0.executor.answer(try Vectors.argv("version", config: Self.config), with: Self.otherBuild("version/version.json"))
                #expect(await $0.failure(.listing)?.kind == .otherCommit)
                $0.executor.answer(try Vectors.argv("version", config: Self.config), with: try Self.said("version/version.json"))
            }),
        ]
        for (what, happens) in ways {
            let farcast = try Farcast()
            try await farcast.prepare(for: confirm)
            try await happens(farcast)
            let ran = farcast.executor.invocations.count
            #expect(await farcast.failure(confirm)?.kind == .planChanged, "\(what)")
            #expect(farcast.executor.invocations.count == ran, "\(what)")
        }
        // A blocked plan's own digest is none to confirm.
        let farcast = try Farcast(), blocked = try Self.digest("release_blocked")
        try farcast.answer(plan, "plan/release_blocked.json")
        #expect(await farcast.failure(plan) == nil)
        #expect(await farcast.failure(.confirm(Self.keeps, name: "atlas", digest: blocked))?.kind == .planChanged)
    }

    // MARK: - The stored data

    @Test("a release that deletes the data is planned only once farcast said that there is some")
    func deletesOnlyWhatWasFound() async throws {
        let plan = InstallCommand.plan(Self.keeps, name: "atlas"), deletes = InstallCommand.plan(Self.deletes, name: "atlas")
        let farcast = try Farcast()
        #expect(await farcast.failure(deletes)?.kind == .usage)
        // Its storage was counted, or could not be, and nobody met any.
        for vector in ["plan/release.json", "plan/release_not_counted.json", "plan/release_no_bucket.json"] {
            try farcast.answer(plan, vector)
            #expect(await farcast.failure(plan) == nil)
            #expect(await farcast.failure(deletes)?.kind == .usage, "\(vector)")
        }
        #expect(try !farcast.lines().contains("release_plan_delete_data"))
        try farcast.answer(plan, "plan/release_blocked.json")
        #expect(await farcast.failure(plan) == nil)
        #expect(await farcast.failure(deletes) == nil)
        #expect(await farcast.failure(try Self.confirm("release_delete_data")) == nil)
        // Its yes was for that once.
        #expect(await farcast.failure(deletes)?.kind == .usage)
    }

    @Test("data that farcast met as it ran counts too, where the plan after could not look")
    func foundByTheRun() async throws {
        let plan = InstallCommand.plan(Self.keeps, name: "atlas"), deletes = InstallCommand.plan(Self.deletes, name: "atlas")
        let farcast = try Farcast(), confirm = try Self.confirm("release")
        #expect(await farcast.failure(plan) == nil)
        try farcast.answer(confirm, .result(Fixture.exited(1, try Vectors.data("install/error_bucket_holds_data.json"))))
        #expect(await farcast.failure(confirm)?.kind == .bucketHoldsData)
        #expect(await farcast.failure(deletes)?.kind == .usage, "it is not planned again yet")
        // The wizard looks, and plans again, as it does after any that failed.
        #expect(await farcast.failure(.listing) == nil)
        try farcast.answer(plan, "plan/release_not_counted.json")
        #expect(await farcast.failure(plan) == nil)
        #expect(await farcast.failure(deletes) == nil)
        // It ends with a turn to another.
        #expect(await farcast.failure(.show("beacon")) != nil)
        #expect(await farcast.failure(deletes)?.kind == .usage)
    }

    // MARK: - The answer

    struct End: CustomTestStringConvertible, Sendable {
        var testDescription: String
        var result: ExecutionResult
        var kind: InstallFailure.Kind
        /// The kind for a confirm, where that is another.
        var confirmed: InstallFailure.Kind?
        var isKept = false
        var says: String

        init(_ name: String, _ result: ExecutionResult, _ kind: InstallFailure.Kind, confirmed: InstallFailure.Kind? = nil, isKept: Bool = false, says: String) {
            (testDescription, self.result, self.kind, self.confirmed, self.isKept, self.says) = (name, result, kind, confirmed, isKept, says)
        }
    }

    static let half = Data(#"{"schema":2,"kind":"release_result","teardown":{"block":"set -eu\nPRO"#.utf8)

    static let ends: [End] = [
        End("farcast refuses", Fixture.exited(1, refusal("forbidden", "not you")), .forbidden, says: "not you"),
        End("farcast refuses with a kind this app does not know", Fixture.exited(1, refusal("brand_new")), .internal, says: "farcast's words"),
        End("a refusal stands behind a document, whatever the exit says", Fixture.exited(0, half + Data("\n".utf8) + refusal("forbidden")), .forbidden, isKept: true, says: "farcast's words"),
        End("a refusal of a run whose output was cut", ExecutionResult(outcome: .exited(1), stdout: refusal("forbidden"), isOutputCut: true), .forbidden, says: "farcast's words"),
        End("exit 2 with no refusal", Fixture.exited(2, stderr: "farcast install: flag provided but not defined: -name\n"), .usage, says: "flag provided but not defined"),
        End("exit 2 with a refusal", Fixture.exited(2, refusal("not_found")), .notFound, says: "farcast's words"),
        End("a crash, which exits with 2 too", Fixture.exited(2, stderr: "panic: boom\n\ngoroutine 1 [running]:\nmain.main()"), .internal, confirmed: .answerUnread, says: "panic: boom"),
        End("another exit with no word", Fixture.exited(3), .internal, confirmed: .answerUnread, says: "exited 3 and printed nothing"),
        End("another exit after half an answer", Fixture.exited(1, half), .internal, confirmed: .answerUnread, isKept: true, says: "exited 1"),
        End("a signal", ExecutionResult(outcome: .signalled(9), stdout: half), .internal, confirmed: .answerUnread, isKept: true, says: "signal 9"),
        End("its time was over", ExecutionResult(outcome: .timedOut), .timeout, says: "did not finish"),
        End("it could not be started", ExecutionResult(outcome: .launchFailed("no such file")), .notStarted, says: "no such file"),
        End("it was cancelled before it began", ExecutionResult(outcome: .cancelled), .notStarted, says: "was not started"),
        End("it printed too much and was stopped", ExecutionResult(outcome: .outputTooLarge), .answerUnread, says: "more than 8 MiB"),
        End("it printed too much and ran to its end", ExecutionResult(outcome: .exited(0), isOutputTooLarge: true), .answerUnread, says: "more than 8 MiB"),
        End("its answer was cut", ExecutionResult(outcome: .exited(0), stdout: half, isOutputCut: true), .answerUnread, isKept: true, says: "not all that it printed arrived"),
        End("its answer is no document", Fixture.exited(0, Data("done!".utf8)), .answerUnread, isKept: true, says: "farcast"),
        End("it printed nothing", Fixture.exited(0), .answerUnread, says: "farcast"),
    ]

    @Test("every way a run ends without its document has its kind, and what a confirm printed is handed on", arguments: ends)
    func answers(_ end: End) async throws {
        for (command, _) in try Self.steps() {
            let isConfirm = if case .confirm = command { true } else { false }, isRead = !command.isWrite
            // Both may have done something by the time they broke.
            let mayHaveDone = isConfirm || command.kind == .copy
            // One that was cancelled was stopped, and of its exit 2 a crash is
            // not told apart.
            if isRead, end.result.outcome == .cancelled || end.testDescription.hasPrefix("a crash") { continue }
            let farcast = try Farcast()
            try await farcast.prepare(for: command)
            try farcast.answer(command, .result(end.result))
            let failure = try #require(await farcast.failure(command), "\(command)")
            #expect(failure.kind == (mayHaveDone ? end.confirmed ?? end.kind : end.kind), "\(command)")
            #expect(failure.message.contains(end.says), "\(command): \(failure.message)")
            #expect(failure.answer == (isConfirm && end.isKept ? UnreadAnswer(end.result.stdout) : nil), "\(command)")
        }
    }

    @Test("an answer about another instance, and one of another schema, are none; of a confirm each is handed on")
    func wrongAnswer() async throws {
        for (command, vector) in try Self.steps() {
            let isConfirm = if case .confirm = command { true } else { false }
            var wrong = [(try Vectors.data(vector, replacing: #""schema":"#, with: #""schema":9"#), InstallFailure.Kind.otherCommit)]
            switch command {
            case .offer, .check: break
            default: wrong.append((try Vectors.data(vector, replacing: #""atlas""#, with: #""birch""#), .answerUnread))
            }
            for (answer, kind) in wrong {
                let farcast = try Farcast()
                try await farcast.prepare(for: command)
                try farcast.answer(command, .result(Fixture.exited(0, answer)))
                let failure = try #require(await farcast.failure(command), "\(command)")
                #expect(failure.kind == (command.kind == .copy ? .answerUnread : kind), "\(command): \(failure.message)")
                #expect(failure.answer == (isConfirm ? UnreadAnswer(answer) : nil), "\(command)")
            }
        }
    }

    @Test("a read that was stopped says so, and is no run that never began")
    func readStopped() async throws {
        let farcast = try Farcast(), show = InstallCommand.show("atlas")
        try farcast.answer(show, .result(ExecutionResult(outcome: .cancelled)))
        #expect(await farcast.failure(show)?.kind == .timeout)
    }

    @Test("an exit 2 that came after a step of the run is no refusal of its words")
    func begunThenTwo() async throws {
        for (began, kind) in [(true, InstallFailure.Kind.answerUnread), (false, .usage)] {
            let farcast = try Farcast(), confirm = try Self.confirm("install")
            try await farcast.prepare(for: confirm)
            let said = began ? Self.event : Self.warning
            try farcast.answer(confirm, .said([.init(said)], then: Fixture.exited(2, stderr: "gone")))
            #expect(await farcast.failure(confirm)?.kind == kind, "\(began)")
            // Nor where nobody waits for it any more.
            let again = try Farcast(), latch = Latch()
            try await again.prepare(for: confirm)
            try again.answer(confirm, .said([.init(said)], then: Fixture.exited(2, stderr: "gone")))
            try again.answer(.listing, .held(latch, then: Fixture.exited(0, try Vectors.data("instances/pending.json"))))
            let run = Task { await again.failure(confirm) }
            await latch.reached()
            run.cancel()
            await latch.open()
            #expect(await run.value?.kind == kind, "\(began)")
        }
    }

    @Test("what stops the look before a line leaves the line not begun, whatever the reason; and of a listing the reason is its own")
    func stoppedBefore() async throws {
        for end in Self.ends where end.result.outcome != .cancelled && !end.testDescription.hasPrefix("a crash") {
            let farcast = try Farcast(), plan = InstallCommand.plan(.install, name: "atlas")
            try farcast.answer(.listing, .result(end.result))
            let failure = try #require(await farcast.failure(plan))
            #expect(failure.kind == .notStarted && failure.answer == nil && failure.message.hasPrefix("Nothing was begun: "), "\(end): \(failure.message)")
            #expect(try !farcast.lines().contains("install_plan"))
            // A refusal behind a document is an install's alone.
            if end.isKept, end.kind == .forbidden { continue }
            #expect(await farcast.failure(.listing)?.kind == end.kind, "\(end)")
        }
    }

    @Test("an abandon that another farcast overtook brings what it printed and why it is not to be used; one whose erasing failed is done, and says what is left")
    func abandonHalfWay() async throws {
        let confirm = try Self.confirm("install_abandon")
        let raced = try Farcast()
        try await raced.prepare(for: confirm)
        try raced.answer(confirm, .result(Fixture.exited(1, try Vectors.data("install/abandon_raced.json"))))
        let failure = try #require(await raced.failure(confirm))
        #expect(failure.kind == .installState && failure.message.contains("do not paste the block printed above"))
        #expect(failure.answer == UnreadAnswer(try Vectors.data("install/abandon_raced.json")))

        let left = try Farcast()
        try await left.prepare(for: confirm)
        let warning = #"{"schema":1,"kind":"warning","command":"install","at":"2026-12-24T10:00:00Z","code":"files_left","left":"keys_and_entry"}"#
        try left.answer(confirm, .said([.init(warning)], then: Fixture.exited(0, try Vectors.data("install/abandon.json"))))
        let told = Told()
        guard case .abandoned(let document) = await left.cli.run(confirm, progress: told.take) else { throw Lost() }
        guard case .block = document.teardown else { throw Lost() }
        guard case .warning(let said)? = told.all.last else { throw Lost() }
        #expect(said.code == .filesLeft && said.left == "keys_and_entry" && told.all.count == 2 && told.all.first == .begun)
    }

    // MARK: - Its progress

    static let event = #"{"schema":1,"kind":"event","command":"install","at":"2026-12-24T10:00:00Z","phase":"cluster.create","state":"begin"}"#
    static let warning = #"{"schema":1,"kind":"warning","command":"install","at":"2026-12-24T10:00:00Z","code":"region_restricted"}"#

    /// What a run said, and whether it said any of it too late.
    final class Told: Sendable {
        private let said = Mutex<[InstallProgress]>([])
        var all: [InstallProgress] { said.withLock { $0 } }
        func take(_ progress: InstallProgress) { said.withLock { $0.append(progress) } }
    }

    @Test("a run tells its steps in order and as they come, passes over what it has no word for, and tells nothing once it is over")
    func progress() async throws {
        let farcast = try Farcast(), verify = InstallCommand.verify(name: "atlas", line: nil), told = Told()
        let lines = String(decoding: try Vectors.data("events/verify.txt"), as: UTF8.self).split(separator: "\n").map(String.init)
        let noise = ["panic: no", #"{"schema":9,"kind":"event"}"#, "{"]
        try farcast.answer(verify, .said((lines + noise).map { .init($0) }, then: Fixture.exited(0, try Vectors.data("install/verified.json"))))
        #expect(await farcast.cli.run(verify, progress: told.take) == .verified)
        let over = told.all
        let want: [InstallProgress] = lines.compactMap { line in
            switch CLIDocuments.progress(line) {
            case .event(let event): .event(event)
            case .warning(let warning): .warning(warning)
            case .unknown, .text: nil
            }
        }
        #expect(!want.isEmpty && over == want)
        // What came before the line is none of its progress.
        farcast.executor.answer(try Vectors.argv("instances", config: Self.config), with: .said([.init(Self.event)], then: Fixture.exited(0, try Vectors.data("instances/pending.json"))))
        #expect(await farcast.failure(.listing) == nil)
        await Task.yield()
        #expect(told.all == over)
    }

    @Test("a confirm that nobody waits for any more is run to its end, and answers after its last word")
    func confirmGoesOn() async throws {
        let farcast = try Farcast(), confirm = try Self.confirm("install"), told = Told(), latch = Latch()
        try await farcast.prepare(for: confirm)
        try farcast.answer(confirm, .held(latch, then: Fixture.exited(0, try Vectors.data("install/result.json"))))
        let run = Task { await farcast.cli.run(confirm, progress: told.take) }
        await latch.reached()
        run.cancel()
        await latch.open()
        guard case .installed = await run.value else { throw Lost() }
    }

    @Test("a confirm is said to have begun once, just before farcast is started on it; of any other run, and of a confirm that farcast is never started on, nothing is said")
    func begun() async throws {
        for (command, _) in try Self.steps() {
            let farcast = try Farcast()
            try await farcast.prepare(for: command)
            let before = farcast.executor.invocations.count, told = Told(), ran = Mutex<[Int]>([])
            let reply = await farcast.cli.run(command, secret: try Passphrase(Self.passphrase)) { said in
                told.take(said)
                ran.withLock { $0.append(farcast.executor.invocations.count - before) }
            }
            if case .failed(let failure) = reply { Issue.record("\(command): \(failure.message)") }
            let isConfirm = if case .confirm = command { true } else { false }
            #expect(told.all == (isConfirm ? [.begun] : []), "\(command)")
            #expect(ran.withLock { $0 } == (isConfirm ? [2] : []), "\(command): `version` and `instances` ran, and the line did not yet")
        }
        let confirm = try Self.confirm("release")
        let ends: [(String, (Farcast) throws -> Void)] = [
            ("this Mac could not be listed", { try $0.answer(.listing, .result(Fixture.exited(1, Self.refusal("internal")))) }),
            ("the look was stopped", { try $0.answer(.listing, .result(ExecutionResult(outcome: .signalled(15)))) }),
            ("this Mac holds it no more", { try $0.lists("instances/empty.json") }),
            ("farcast is another build", { $0.executor.answer(try Vectors.argv("version", config: Self.config), with: Self.otherBuild("version/version.json")) }),
        ]
        for (what, spoil) in ends {
            let farcast = try Farcast(), told = Told()
            try await farcast.prepare(for: confirm)
            try spoil(farcast)
            guard case .failed = await farcast.cli.run(confirm, progress: told.take) else { throw Lost() }
            #expect(told.all.isEmpty, "\(what)")
        }
        let unplanned = Told()
        guard case .failed = await (try Farcast()).cli.run(confirm, progress: unplanned.take) else { throw Lost() }
        #expect(unplanned.all.isEmpty)
    }

    // MARK: - One at a time

    /// What became of a run that nobody waits for: nil until it is over.
    final class Heard: Sendable {
        private let said = Mutex<InstallReply?>(nil)
        var reply: InstallReply? { said.withLock { $0 } }
        var kind: InstallFailure.Kind? { if case .failed(let failure)? = reply { failure.kind } else { nil } }

        /// Runs `command`, and gives it time to end that nothing holds.
        init(_ command: InstallCommand, by farcast: Farcast) async {
            Task {
                let reply = await farcast.run(command)
                said.withLock { $0 = reply }
            }
            await CLIOperatorTests.wait { reply != nil }
        }
    }

    /// Gives `isSo` up to five seconds to come true, which only a test that
    /// is about to fail takes.
    static func wait(_ isSo: () async -> Bool) async {
        let end = ContinuousClock.now + .seconds(5)
        while await !isSo(), ContinuousClock.now < end { await Task.yield() }
    }

    @Test("a second write is refused at once, whichever two they are, and the first goes on")
    func secondWrite() async throws {
        let writes = try Self.steps().map(\.0).filter(\.isWrite)
        #expect(writes.count == 13)
        for second in writes {
            let farcast = try Farcast(), latch = Latch(), first = InstallCommand.verify(name: "atlas", line: nil)
            // Held in the look before its line: it has begun all the same.
            farcast.executor.answer(try Vectors.argv("version", config: Self.config), with: .held(latch, then: Fixture.exited(0, try Vectors.data("version/version.json"))))
            let run = Task { await farcast.run(first) }
            await latch.reached()
            #expect(await Heard(second, by: farcast).kind == .runInProgress, "\(second)")
            #expect(farcast.executor.invocations.count == 1, "\(second)")
            await latch.open()
            #expect(await run.value == .verified)
            // The mark is gone with it.
            #expect(await farcast.failure(first) == nil)
        }
    }

    @Test("a write that failed, however early, leaves the next one its turn")
    func afterAFailure() async throws {
        let farcast = try Farcast(), verify = InstallCommand.verify(name: "atlas", line: nil)
        for early in [InstallCommand.confirm(.install, name: "atlas", digest: "none"), .plan(Self.deletes, name: "atlas"), .plan(.install, name: "birch"),
                      .verify(name: "atlas", line: String(repeating: "x", count: StandardInput.maxBytes + 1))] {
            #expect(await farcast.failure(early) != nil)
            #expect(await farcast.failure(verify) == nil, "after \(early)")
        }
    }

    @Test("a read asked for while a write runs waits for its end, and reads what is there then")
    func readWaits() async throws {
        let farcast = try Farcast(), confirm = try Self.confirm("release"), latch = Latch()
        try await farcast.prepare(for: confirm)
        try farcast.answer(confirm, .held(latch, then: Fixture.exited(0, try Vectors.data("install/release_result.json"))))
        let write = Task { await farcast.run(confirm) }
        await latch.reached()
        let ran = farcast.executor.invocations.count
        let reads = (0..<3).map { _ in Task { await farcast.run(.listing) } }
        for _ in 0..<50 { await Task.yield() }
        #expect(farcast.executor.invocations.count == ran, "one read beside the write")
        try farcast.lists("instances/empty.json")
        await latch.open()
        guard case .released = await write.value else { throw Lost() }
        for read in reads { #expect(await read.value == .listing(InstallListing())) }
    }

    @Test("the reads that a write kept back are reads that the next write waits for")
    func readsLetIn() async throws {
        let farcast = try Farcast(), show = InstallCommand.show("atlas"), verify = InstallCommand.verify(name: "atlas", line: nil)
        let first = Latch(), second = Latch()
        try farcast.answer(verify, .held(first, then: Fixture.exited(0, try Vectors.data("install/verified.json"))))
        try farcast.answer(show, .held(second, then: Fixture.exited(0, try Vectors.data("install/setup.json"))))
        let write = Task { await farcast.run(verify) }
        await first.reached()
        let read = Task { await farcast.run(show) }
        for _ in 0..<50 { await Task.yield() }
        await first.open()
        #expect(await write.value == .verified)
        await second.reached()
        let ran = farcast.executor.invocations.count, next = Task { await farcast.run(verify) }
        for _ in 0..<50 { await Task.yield() }
        #expect(farcast.executor.invocations.count == ran, "a write beside a read")
        await second.open()
        guard case .setup = await read.value else { throw Lost() }
        #expect(await next.value == .verified)
    }

    @Test("a write waits for the reads that began before it, and keeps the next ones back")
    func writeWaits() async throws {
        let farcast = try Farcast(), latch = Latch(), show = InstallCommand.show("atlas"), verify = InstallCommand.verify(name: "atlas", line: nil)
        try farcast.answer(show, .held(latch, then: Fixture.exited(0, try Vectors.data("install/setup.json"))))
        let read = Task { await farcast.run(show) }
        await latch.reached()
        let write = Task { await farcast.run(verify) }
        // It has its turn before it runs anything: a confirm that would be
        // refused for its digest is refused for that.
        let none = InstallCommand.confirm(.install, name: "atlas", digest: "none")
        await Self.wait { await farcast.failure(none)?.kind == .runInProgress }
        #expect(await farcast.failure(none)?.kind == .runInProgress)
        #expect(try farcast.lines() == ["version", "instances", "install_show"])
        let next = Task { await farcast.run(.listing) }
        for _ in 0..<50 { await Task.yield() }
        await latch.open()
        guard case .setup = await read.value else { throw Lost() }
        #expect(await write.value == .verified)
        guard case .listing = await next.value else { throw Lost() }
        #expect(try farcast.lines() == ["version", "instances", "install_show", "version", "instances", "install_verify_again", "version", "instances"])
    }

    @Test("a read that is let go of is stopped where it runs, and leaves the row where it waits")
    func readLetGo() async throws {
        let farcast = try Farcast(), show = InstallCommand.show("atlas")
        try farcast.answer(show, .hangUntilCancelled)
        let running = Task { await farcast.failure(show) }
        await farcast.executor.hanging()
        running.cancel()
        #expect(await running.value?.kind == .timeout && farcast.executor.sawCancellation)

        let latch = Latch(), verify = InstallCommand.verify(name: "atlas", line: nil)
        try farcast.answer(verify, .held(latch, then: Fixture.exited(0, try Vectors.data("install/verified.json"))))
        let write = Task { await farcast.run(verify) }
        await latch.reached()
        let ran = farcast.executor.invocations.count
        // One is let go of as it waits, and one before it comes to wait.
        let waiting = Task { await farcast.failure(.listing) }
        for _ in 0..<50 { await Task.yield() }
        waiting.cancel()
        #expect(await waiting.value?.kind == .timeout)
        let early = Task { await farcast.failure(.listing) }
        early.cancel()
        #expect(await early.value?.kind == .timeout)
        #expect(farcast.executor.invocations.count == ran)
        await latch.open()
        #expect(await write.value == .verified)
        // Neither is counted among the reads that the next write waits for.
        #expect(await farcast.failure(verify) == nil)
    }

    // MARK: - What nobody is told

    @Test("a setup's line goes on farcast's stdin alone, and no description shows it or a digest")
    func withheld() async throws {
        let digest = try Self.digest("install"), farcast = try Farcast()
        let verify = InstallCommand.verify(name: "atlas", line: Self.line), confirm = InstallCommand.confirm(.install, name: "atlas", digest: digest)
        #expect(await farcast.failure(verify) == nil)
        try await farcast.prepare(for: confirm)
        #expect(await farcast.failure(confirm) == nil)
        #expect(farcast.executor.inputs.compactMap(\.self) == [Self.line])
        let secrets = [digest, String(digest.dropFirst(7))] + Self.line.split(separator: " ").map(String.init).filter { $0.count > 5 }
        for run in farcast.executor.invocations {
            for secret in secrets where secret != digest && !digest.hasSuffix(secret) {
                #expect(!run.arguments.contains { $0.contains(secret) } && !run.environment.values.contains { $0.contains(secret) })
            }
        }
        func texts(_ value: some Any) -> [String] {
            var dumped = ""
            dump(value, to: &dumped)
            return ["\(value)", String(reflecting: value), dumped]
        }
        let runs = farcast.executor.invocations.flatMap { texts($0) }
        let lines = try [verify, confirm].flatMap { command in texts(command) + texts([command]) + texts(try #require(CLICommand(command))) }
        // Nor does what the wizard holds of the two.
        guard case .plan(let plan) = await farcast.run(.plan(.install, name: "atlas")) else { throw Lost() }
        #expect(plan.digest == digest && "\(plan)".contains("atlas") && "\(plan)".contains("(not shown)"))
        var flow = InstallFlow.creating()
        flow.pasted = Self.line
        let held = texts(plan) + texts(InstallReply.plan(plan)) + texts(flow) + [PastedLine.whole(Self.line), .joined(Self.line)].flatMap { texts($0) }
        for text in runs + lines + held { for secret in secrets { #expect(!text.contains(secret), "\(text)") } }
        #expect("\(verify)" == "verify atlas" && "\(confirm)" == "confirm install of atlas")
        #expect(texts(InstallFailure(kind: .answerUnread, message: "m", answer: UnreadAnswer(Data("the block".utf8)))).allSatisfy { !$0.contains("the block") })
    }

    @Test("a failure repeats nothing that farcast was handed, wherever farcast or the system says it, and says the rest")
    func redacted() async throws {
        let digest = try Self.digest("install"), hex = String(digest.dropFirst(7))
        let words = Self.line.split(separator: " ").map(String.init), number = try #require(words.first { $0.count == 12 && $0.allSatisfy(\.isNumber) })
        let ids = words.filter { $0.count >= 20 }
        #expect(ids.count == 6)
        // Where the quote would end in the middle of it, no part of it is
        // shown.
        let long = String(repeating: "x", count: 980) + " " + digest
        let cases: [(InstallCommand, String, String)] =
            [digest, hex, "bad value \"\(digest)\" for flag -confirm", long].map { (.confirm(.install, name: "atlas", digest: digest), $0, hex.prefix(8).description) }
            + ([number] + ids).flatMap { word in [Self.line, word].map { (.verify(name: "atlas", line: Self.line), "panic: \($0)", word.prefix(8).description) } }
        for (command, said, secret) in cases {
            for end in [Fixture.exited(3, stderr: said), Fixture.exited(2, stderr: said), ExecutionResult(outcome: .launchFailed(said)),
                        Fixture.exited(1, Self.refusal("internal", said.replacingOccurrences(of: "\"", with: "'")))] {
                let farcast = try Farcast()
                try await farcast.prepare(for: command)
                try farcast.answer(command, .result(end))
                let failure = try #require(await farcast.failure(command))
                #expect(!failure.message.contains(secret) && failure.message.contains("not shown"), "\(failure.message)")
            }
        }
        let farcast = try Farcast(), confirm = InstallCommand.confirm(.install, name: "atlas", digest: digest)
        try await farcast.prepare(for: confirm)
        try farcast.answer(confirm, .result(Fixture.exited(3, stderr: "the disk is full, and proj-atlas is there")))
        #expect(await farcast.failure(confirm)?.message == "farcast install --confirm exited 3: the disk is full, and proj-atlas is there")
    }

    @Test("farcast's refusal of an old plan names the digest it was given and the one it has now: both are marked, and the sentence stays", arguments: [
        "install", "install_abandon", "release", "release_delete_data",
    ])
    func oldPlan(_ plan: String) async throws {
        let farcast = try Farcast(), confirm = try Self.confirm(plan)
        try await farcast.prepare(for: confirm)
        let given = "sha256:" + String(repeating: "0", count: 64)
        try farcast.answer(confirm, .result(Fixture.exited(1, try Vectors.data("plan/error_plan_changed.json", replacing: given, with: Self.digest(plan)))))
        #expect(await farcast.failure(confirm) == InstallFailure(
            kind: .planChanged,
            message: "the plan for this command is now (not shown), not the (not shown) given to --confirm: something it binds has changed since the plan "
                + "was made; run it with --plan to review the new one. Nothing was written."
        ))
    }

    private static let unsaid = "farcast's own words repeat what it was handed, so they are not shown"

    /// What a run was handed, each beside a word of it that no message may
    /// repeat: the digest of a plan, and what the line has that farcast drew
    /// itself in Go's one whole install.
    private static func handed() throws -> [(CLIWithheld, String)] {
        let digest = try digest("install"), line = String(decoding: try Vectors.data("replay/line.txt"), as: UTF8.self)
        let confirm = CLIWithheld(.confirm(.install("atlas"), digest: digest)), verify = CLIWithheld(.verify("atlas", lineOnInput: true), line: line)
        let words = line.split(whereSeparator: \.isWhitespace).map(String.init).filter { $0.count >= 12 }
        return [(confirm, String(digest.dropFirst(7)))] + words.map { (verify, $0) }
    }

    /// Whether `told` still has four characters in a row of `word`, however
    /// they are parted.
    private static func leaves(_ told: String, of word: String) -> Bool {
        let rest = told.replacingOccurrences(of: "(not shown)", with: "|").lowercased().filter { $0.isASCII && ($0.isLetter || $0.isNumber) || $0 == "|" }
        return (0...(word.count - 4)).contains { rest.contains(word.dropFirst($0).prefix(4)) }
    }

    @Test("a word that farcast was handed is marked however it is written, and nothing at all is shown where a part of it may be left")
    func spellings() throws {
        let handed = try Self.handed()
        #expect(handed.count == 8)
        for (withheld, word) in handed {
            let capitals = word.uppercased(), half = word.count / 2
            // Whole, whatever stands around it.
            for (said, told) in [
                ("no \(word) here", "no (not shown) here"), ("no \(capitals), \(word)", "no (not shown), (not shown)"), ("\"\(word)\"", "\"(not shown)\""),
                ("'\(word)'", "'(not shown)'"), ("a=\(word)&b", "a=(not shown)&b"), ("\(word)\u{40}proj-atlas.example", "(not shown)\u{40}proj-atlas.example"),
                ("\\u003a\(word)\\n", "\\u003a(not shown)\\n"), ("é\(word)…", "é(not shown)…"), ("\(word)\(word)", "(not shown)(not shown)"), (word, "(not shown)"),
            ] { #expect(withheld.from(said) == told, "\(said)") }
            // In two, by a line's end, a blank, an escape, or what no one sees;
            // and cut, at either end or at both. Half a digest is marked as
            // one, and the rest of these take the message with them.
            var parts = ["\n", " ", "\\", "\\n", "-", "\u{200B}", "\u{301}"].map { "\(word.prefix(half))\($0)\(word.suffix(word.count - half))" }
            for length in 4..<word.count {
                parts += [word.prefix(length), word.suffix(length), capitals.prefix(length), word.dropFirst((word.count - length) / 2).prefix(length)].map(String.init)
            }
            for part in parts {
                let told = withheld.from("no \(part) here")
                #expect(!Self.leaves(told, of: word) && (told == Self.unsaid || told.contains("(not shown)")), "\(part) of \(word)")
                #expect(told == Self.unsaid || word.count == 64, "\(part) of \(word)")
            }
            for length in 1..<4 {
                for cut in ["…", "..."] {
                    #expect(withheld.from("no \"\(word.prefix(length))\(cut)\" here") == Self.unsaid, "\(word.prefix(length)) of \(word)")
                    #expect(withheld.from("no \(cut)\(word.suffix(length))") == Self.unsaid, "\(word.suffix(length)) of \(word)")
                }
            }
            // One whole and one cut: no mark makes up for the part.
            #expect(withheld.from("\(word), \(word.prefix(8))") == Self.unsaid)
        }
    }

    @Test("a digest is marked in every message, whichever it is and however much of it is there; what has none in it is told as it is")
    func digests() throws {
        let hex = "94d96614e517495910ff2e431b999826c2ce4a033465dd4a27f61ec0007cb51a"
        for withheld in try [CLIWithheld(.show("atlas"))] + Self.handed().map(\.0) {
            for (said, told) in [
                ("now sha256:\(hex).", "now (not shown)."), ("SHA256:\(hex.uppercased())", "(not shown)"), ("ref\u{40}sha256:\(hex.prefix(12))…", "ref\u{40}(not shown)…"),
                ("the block (sha256 \(hex)) ran", "the block (sha256 (not shown)) ran"), ("\(hex.prefix(32))", "(not shown)"),
            ] { #expect(withheld.from(said) == told, "\(said)") }
            for said in [
                "", "--confirm takes the digest a plan printed: sha256: and 64 lowercase hex characters", "repository\u{40}sha256:…", "commit 0e54eb1 of 2026-12-24",
                "farcast install: the disk is full, exit status 1", "proj-atlas's pool is not there yet…", "ça ne va pas: \u{1F512}",
            ] { #expect(withheld.from(said) == said) }
        }
    }

    @Test("a project's ID that the operator chose is told, however long; one that farcast drew is not, and a word that no setup prints takes the message with it")
    func otherWords() throws {
        let words = Self.line.split(separator: " ").map(String.init)
        func with(_ field: String) -> CLIWithheld { CLIWithheld(.verify("atlas", lineOnInput: true), line: ([words[0], field] + words.dropFirst(2)).joined(separator: " ")) }
        let chosen = "farcast-production-europe", drawn = "k3q9x7m2w8r4t6y1u5i0o3p2a8s4d"
        let said = "farcast install: the project \(chosen) has no such pool"
        #expect(with(chosen).from(said) == said)
        #expect(with(drawn).from("in \(drawn)") == "in (not shown)" && with(drawn).from("in \(drawn.prefix(9))") == Self.unsaid)
        let odd = "projects/\"b1x9\"/é/pools/q7"
        #expect(with(odd).from("in \(odd)") == Self.unsaid && with(odd).from("in projects/\\\"b1x9\\\"") == Self.unsaid)
        let none = String(repeating: "é", count: 20)
        #expect(with(none).from("in \(none)") == Self.unsaid)
        // One that is the beginning of a later one leaves nothing of that.
        #expect(CLIWithheld(.verify("atlas", lineOnInput: true), line: "s1 \(drawn) \(drawn)xyz").from("no \(drawn)xyz here") == "no (not shown) here")
    }

    @Test("a passphrase takes the whole message with it, one of letters and digits alone too, and a digest beside it changes nothing", arguments: [
        passphrase, "correcthorsebattery9", "K3q9x7m2w8r4", "  battery staple ",
    ])
    func passphraseTakesAll(_ phrase: String) throws {
        let withheld = CLIWithheld(.exportKeys("atlas", path: Self.copy), secret: try Passphrase(phrase))
        let word = phrase.trimmingCharacters(in: .whitespaces)
        for said in [word, "no \(word) here", "\"\(word)\"", "sha256:\(String(repeating: "ab", count: 32)) and \(word)"] {
            #expect(withheld.from(said) == Self.unsaid, "\(said)")
        }
        #expect(withheld.from("the bucket cannot be read") == "the bucket cannot be read")
    }

    @Test("a line longer than any that a setup prints is not given to farcast")
    func longLine() async throws {
        let farcast = try Farcast()
        #expect(await farcast.failure(.verify(name: "atlas", line: String(repeating: "x", count: StandardInput.maxBytes + 1)))?.kind == .lineRefused)
        #expect(farcast.executor.invocations.isEmpty)
    }
}
