import Foundation
import Synchronization
import Testing
@testable import FarSightCore

/// The whole wizard once, against what farcast itself says: the flow and the
/// operator that runs its steps, on an executor that runs nothing and answers
/// with Go's own documents. Every other test holds one of the parts to answers
/// that somebody wrote; here nothing is written by hand but what a person
/// chooses, types and presses.
///
/// It is one install from its first screen to its release: `atlas`, which its
/// operator puts in the project they have. farcast's own test
/// (`TestReplayVectors`) holds each document used here to that one name,
/// project, region and limit.
@Suite("The wizard against farcast's own answers")
struct InstallReplayTests {
    // MARK: - A Mac

    /// What farcast does when it is started with one of the app's lines: what
    /// it says as it runs, the document it prints, how it exits, and what this
    /// Mac holds after it.
    private struct Answer {
        /// The line's name in `app/argv.json`.
        var line: String
        var prints: String
        var says: String? = nil
        var exit: Int32 = 0
        /// The listing from then on; nil where it changes nothing here.
        var leaves: String? = nil
    }

    /// A Mac with farcast on it, and the wizard in front of its operator.
    /// farcast answers a line only where it is one of `argv.json`'s, word for
    /// word and with these values in it, and only so often as it is in the
    /// script: any other is an answer that the flow has no way on from.
    private final class Mac {
        static let config = Fixture.settings.configDirectory
        static let values = ["name": "atlas", "project": "proj-atlas", "region": "us-central1", "cost_limit": "100.00"]

        var flow: InstallFlow
        /// Every step the flow asked for, and the screen it did so on.
        private(set) var asked: [(on: InstallScreen, InstallCommand)] = []
        /// The screens and the parts that were up, after each thing that
        /// farcast said.
        private(set) var parts: [Set<InstallPart>] = []

        private let executor: ScriptedExecutor
        private let cli: CLIOperator
        private var answers: [(argv: [String], Answer)] = []

        init(holds listing: String, _ answers: Answer...) throws {
            executor = try Fixture.executor(instances: listing)
            cli = Fixture.operator(executor)
            flow = InstallFlow(timeZone: "America/Winnipeg", farcast: Fixture.settings.farcast)
            for answer in answers {
                var values = Self.values
                // A confirm is of the plan before it, by that plan's digest.
                if answer.line.contains("_confirm"), let plan = self.answers.last(where: { $0.1.line.contains("_plan") }) {
                    values["digest"] = try Self.digest(plan.1.prints)
                }
                self.answers.append((try Vectors.argv(answer.line, config: Self.config, instance: "atlas", values), answer))
            }
        }

        private static func digest(_ plan: String) throws -> String {
            struct Printed: Decodable { var digest: String }
            return try JSONDecoder().decode(Printed.self, from: Vectors.data(plan)).digest
        }

        /// What the operator does, and all that follows of it by itself.
        func press(_ action: InstallAction) async throws {
            var next = flow.handle(action)
            while let command = next {
                asked.append((flow.screen, command))
                next = flow.receive(try await run(command), to: command)
            }
        }

        private func run(_ command: InstallCommand) async throws -> InstallReply {
            let next = answers.first
            if let (argv, answer) = next {
                let end = Fixture.exited(answer.exit, try Vectors.data(answer.prints))
                let said = try answer.says.map { try CLIProgressTests.lines($0).map { ScriptedExecutor.Said($0) } } ?? []
                executor.answer(argv, with: .said(said, then: end))
            }
            let told = Mutex<[InstallProgress]>([])
            let ran = executor.invocations.count
            let reply = await cli.run(command) { step in told.withLock { $0.append(step) } }
            for step in told.withLock({ $0 }) {
                flow.progress(step, of: command)
                parts.append(flow.up)
            }
            guard let (argv, answer) = next, executor.invocations.dropFirst(ran).contains(where: { $0.arguments == argv }) else { return reply }
            // Once, and then farcast has no such answer any more.
            answers.removeFirst()
            executor.answer(argv, with: .result(Fixture.exited(1)))
            if let listing = answer.leaves {
                executor.answer(try Vectors.argv("instances", config: Self.config), with: .result(Fixture.exited(0, try Vectors.data(listing))))
            }
            return reply
        }

        /// Nothing of the script is left that farcast was not asked.
        var isPlayedOut: Bool { answers.isEmpty }

        /// The names in `argv.json` of all the lines that started farcast,
        /// each with these values and with the digest of a plan that was
        /// printed before it. A line that is none of them has no name here.
        func lines(since: Int = 0) throws -> [String] {
            var known: [[String]: String] = [:]
            for plan in [
                "plan/install.json", "plan/install_abandon.json", "replay/release_plan.json", "replay/release_plan_not_counted.json",
                "replay/release_plan_delete_data.json",
            ] {
                let values = Self.values.merging(["digest": try Self.digest(plan), "path": "/nowhere"]) { $1 }
                for key in try Vectors.argv().keys { known[try Vectors.argv(key, config: Self.config, instance: "atlas", values)] = key }
            }
            return try executor.invocations.dropFirst(since).map { try #require(known[$0.arguments], "farcast was started with a line that is not the app's") }
        }

        /// The lines without the two that go before each: which farcast it is,
        /// and what this Mac holds.
        func steps() throws -> [String] { try lines().filter { $0 != "version" && $0 != "instances" } }

        var invocations: [Invocation] { executor.invocations }
        var inputs: [String] { executor.inputs.compactMap(\.self) }
    }

    /// The text of a teardown in one of farcast's results.
    private static func teardown(_ result: String) throws -> Teardown {
        struct Printed: Decodable {
            struct Block: Decodable { var block: String, sha256: String }
            var teardown: Block
        }
        let block = try JSONDecoder().decode(Printed.self, from: Vectors.data(result)).teardown
        #expect(!block.block.isEmpty && block.sha256.count == 64)
        return .block(text: block.block, sha256: block.sha256)
    }

    // MARK: - An install

    @Test("from a Mac that holds nothing to a FarCast that is up: the form, the setup, its line, one yes, and nothing that nobody asked for")
    func install() async throws {
        let mac = try Mac(
            holds: "instances/empty.json",
            Answer(line: "install_check", prints: "install/check_offer.json"),
            Answer(line: "install_check_project", prints: "install/check_ok.json"),
            Answer(line: "install_setup_project", prints: "install/setup.json", leaves: "replay/listed_shown.json"),
            Answer(line: "install_verify", prints: "install/verified.json", says: "verify.txt", leaves: "replay/listed_verified.json"),
            Answer(line: "install_plan", prints: "plan/install.json"),
            Answer(line: "install_confirm", prints: "install/result.json", says: "install.txt", leaves: "replay/listed_installed.json")
        )
        try await mac.press(.look)
        #expect(mac.flow.screen == .start && mac.flow.listing == InstallListing() && mac.flow.failure == nil)

        // S1, and the offer behind it.
        try await mac.press(.startNew)
        #expect(mac.flow.screen == .before && mac.flow.cannotInstall == nil)
        let offer = try #require(mac.flow.offer)
        try await mac.press(.goAhead)

        // S2. The region is the one that the offer gives this Mac's time zone,
        // and the limit one of the offer's three. The name is typed, which
        // farcast offered another for, and so is the project they have.
        #expect(mac.flow.screen == .basics && mac.flow.draft.regionID == "us-central1" && mac.flow.draft.regionReason == .suggested(.timeZone))
        #expect(mac.flow.draft.name == offer.suggestedName && offer.suggestedName != "atlas")
        mac.flow.draft.cloud = .google
        mac.flow.draft.name = "atlas"
        mac.flow.draft.project = .existing("proj-atlas")
        mac.flow.draft.cost = .amount(try #require(offer.costChoicesCents.first))
        #expect(mac.flow.canGoAhead)
        try await mac.press(.goAhead)
        #expect(mac.flow.screen == .keys && mac.flow.currentCheck?.isAccepted == true && mac.flow.name == nil)

        // S3 makes the keys, and the setup is on the screen.
        try await mac.press(.goAhead)
        let setup = try #require(mac.flow.setup)
        #expect(mac.flow.screen == .google && mac.flow.name == "atlas" && setup.project == "proj-atlas" && setup.region == "us-central1")
        #expect(!mac.flow.canGoAhead, "there is no line yet")

        // The line that the setup prints in Cloud Shell. One press checks it,
        // and once Google has said yes there is a plan, and nothing is made.
        let line = String(decoding: try Vectors.data("replay/line.txt"), as: UTF8.self)
        mac.flow.pasted = line
        #expect(mac.flow.pastedLine.line != nil && mac.flow.canGoAhead)
        try await mac.press(.goAhead)
        #expect(mac.flow.screen == .cost && mac.flow.failure == nil && mac.flow.pasted.isEmpty)
        let plan = try #require(mac.flow.plan)
        #expect(plan.command == .install && plan.cost?.limitCents == setup.costLimitCents && mac.flow.canConfirm)
        #expect(mac.flow.up.isEmpty && !mac.flow.clusterMayExist)

        // The one yes: every part comes up, and the storage opens last.
        let before = mac.parts.count
        try await mac.press(.confirm)
        #expect(mac.flow.screen == .ready && mac.flow.up == Set(InstallPart.allCases) && mac.flow.storage == .open)
        #expect(mac.flow.lacking.isEmpty && !mac.flow.clusterMayExist && mac.flow.plan == nil && mac.flow.result?.name == "atlas")
        #expect(mac.flow.phases.allSatisfy { $0.state == .done })
        #expect(Set(mac.flow.phases.map(\.id)) == Set(InstallFlowTests.steps.map { PhaseProgress.ID(phase: $0.0, part: $0.1) }))
        let came = mac.parts.dropFirst(before).reduce(into: [Set<InstallPart>]()) { if $0.last != $1 { $0.append($1) } }
        let order: [Set<InstallPart>] = [[.cluster], [.fatline, .shrike], [.address], [.technocore], [.datasphere]]
        #expect(came == order.indices.reduce(into: [[]]) { $0.append($0[$1].union(order[$1])) })

        // And the first screen has it, with nothing left to do.
        try await mac.press(.home)
        #expect(mac.flow.screen == .start && mac.flow.listing.flatMap { InstallResume("atlas", in: $0) } == .done && mac.flow.listing?.pending.isEmpty == true)

        // What was run for it, each line once and in this order.
        #expect(try mac.steps() == ["install_check", "install_check_project", "install_setup_project", "install_verify", "install_plan", "install_confirm"])
        #expect(try mac.lines() == ["version", "instances", "install_check"]
            + ["install_check_project", "install_setup_project", "install_verify", "install_plan", "install_confirm"].flatMap { ["version", "instances", $0] }
            + ["version", "instances"])
        #expect(mac.isPlayedOut && mac.asked.map(\.on) == [.start, .before, .basics, .keys, .checking, .cost, .creating, .start])
        // The line went to farcast's stdin, once, and into no argument.
        #expect(mac.inputs == [mac.asked.compactMap { if case .verify(_, let line) = $0.1 { line } else { nil } }.first].compactMap(\.self))
        #expect(mac.inputs.map { $0.trimmingCharacters(in: .newlines) } == [line.trimmingCharacters(in: .newlines)])
        let number = try #require(line.split(separator: " ").dropFirst(2).first)
        #expect(!mac.invocations.contains { $0.arguments.contains { $0.contains(number) } })
    }

    // MARK: - A removal

    @Test("an install that Google has said yes to, not agreed to and then taken away, with the text that takes its setup out")
    func abandon() async throws {
        let mac = try Mac(
            holds: "replay/listed_verified.json",
            Answer(line: "install_check", prints: "install/check_offer.json"),
            Answer(line: "install_plan", prints: "plan/install.json"),
            Answer(line: "abandon_plan", prints: "plan/install_abandon.json"),
            Answer(line: "abandon_confirm", prints: "install/abandon.json", leaves: "instances/empty.json")
        )
        try await mac.press(.look)
        #expect(mac.flow.listing.flatMap { InstallResume("atlas", in: $0) } == .plan)
        try await mac.press(.goOn("atlas"))
        #expect(mac.flow.screen == .cost && mac.flow.canConfirm)
        try await mac.press(.notNow)
        #expect(mac.flow.screen == .start && mac.flow.listing?.pending.map(\.name) == ["atlas"], "it stays pending")

        // The text is there before the yes, since what makes it is erased by it.
        try await mac.press(.remove("atlas"))
        let text = try Self.teardown("install/abandon.json")
        #expect(mac.flow.screen == .abandon && mac.flow.canConfirm && mac.flow.plan?.teardown == text && mac.flow.plan?.mayLeaveThePool == false)
        try await mac.press(.confirm)
        #expect(mac.flow.screen == .removed(.abandon) && mac.flow.lastTeardown == text && !mac.flow.isTeardownOlder)
        #expect(mac.flow.abandoned?.teardown == text && mac.flow.leftover == nil && !mac.flow.clusterMayExist)

        try await mac.press(.home)
        #expect(mac.flow.screen == .start && mac.flow.listing == InstallListing())
        #expect(try mac.steps() == ["install_check", "install_plan", "abandon_plan", "abandon_confirm"] && mac.isPlayedOut && mac.inputs.isEmpty)
    }

    // MARK: - A release

    @Test("an instance whose storage holds nothing is released after its name was typed again, and leaves its setup's removal")
    func release() async throws {
        let mac = try Mac(
            holds: "replay/listed_installed.json",
            Answer(line: "release_plan", prints: "replay/release_plan.json"),
            Answer(line: "release_confirm", prints: "replay/release_result.json", says: "release.txt", leaves: "instances/empty.json")
        )
        try await mac.press(.look)
        try await mac.press(.release("atlas"))
        #expect(mac.flow.screen == .release && mac.flow.isPlanOpen && mac.flow.foundData == nil && mac.flow.plan?.storedData == .empty)
        // Only its hash is there before the yes: pasted now, the text would
        // take away the account that deletes.
        guard case .hashOnly(let hash)? = mac.flow.teardown, case .block(_, let sha256) = try Self.teardown("replay/release_result.json") else {
            Issue.record("the plan of a release has the teardown's text")
            return
        }
        #expect(hash == sha256)

        try await mac.press(.confirm)
        #expect(mac.flow.screen == .release && mac.flow.running == nil && !mac.isPlayedOut, "its name was not typed")
        mac.flow.retypedName = "atlas"
        try await mac.press(.confirm)
        #expect(mac.flow.screen == .removed(.release(deletesData: false)) && mac.flow.failure == nil)
        #expect(try mac.flow.lastTeardown == Self.teardown("replay/release_result.json"))
        #expect(mac.flow.released?.name == "atlas" && mac.flow.phases.allSatisfy { $0.state == .done } && !mac.flow.phases.isEmpty)

        try await mac.press(.home)
        #expect(mac.flow.listing == InstallListing() && mac.isPlayedOut)
        #expect(try mac.steps() == ["release_plan", "release_confirm"])
    }

    @Test("data that only the release itself finds stops it with nothing deleted, and goes only after a second plan, a choice and the name once more")
    func releaseOfData() async throws {
        let mac = try Mac(
            holds: "replay/listed_installed.json",
            Answer(line: "release_plan", prints: "replay/release_plan_not_counted.json"),
            Answer(line: "release_confirm", prints: "replay/release_refused.json", exit: 1),
            Answer(line: "release_plan", prints: "replay/release_plan_not_counted.json"),
            Answer(line: "release_plan_delete_data", prints: "replay/release_plan_delete_data.json"),
            Answer(line: "release_confirm_delete_data", prints: "replay/release_result_delete_data.json", says: "release.txt", leaves: "instances/empty.json")
        )
        try await mac.press(.look)
        try await mac.press(.release("atlas"))
        #expect(mac.flow.isPlanOpen && mac.flow.plan?.storedData == .notCounted(.readerFailed) && mac.flow.foundData == nil, "nobody knows of any data yet")
        // So nothing asks for its deletion, whatever is pressed.
        try await mac.press(.deleteData)
        #expect(mac.asked.last?.1 == .plan(.release(deletesData: false), name: "atlas"))
        mac.flow.retypedName = "atlas"
        try await mac.press(.confirm)

        // Refused: what is there was listed, and the release that keeps the
        // data planned again. farcast deleted nothing.
        #expect(mac.flow.screen == .release && mac.flow.failure?.kind == .bucketHoldsData && mac.flow.foundData == .byTheRun)
        #expect(mac.flow.standing?.record?.status == .running && mac.flow.standing?.isBeingReleased == false && mac.flow.retypedName.isEmpty)
        try await mac.press(.deleteData)
        #expect(mac.flow.plan?.command == .release(deletesData: true) && !mac.flow.canConfirm, "the name is typed for this one")
        mac.flow.retypedName = "atlas"
        try await mac.press(.confirm)
        #expect(mac.flow.screen == .removed(.release(deletesData: true)))
        #expect(try mac.flow.lastTeardown == Self.teardown("replay/release_result_delete_data.json"))

        try await mac.press(.home)
        #expect(mac.flow.listing == InstallListing() && mac.isPlayedOut)
        #expect(try mac.steps() == ["release_plan", "release_confirm", "release_plan", "release_plan_delete_data", "release_confirm_delete_data"])
    }
}
