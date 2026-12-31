import Foundation
import Testing
@testable import FarSightCore

/// What the wizard quotes of Cloud Shell, held to the blocks farcast writes,
/// as its own vectors have them: the operator finds a line by its words, so
/// a word changed there and not here sends them past it.
@Suite("Cloud Shell's words")
struct CloudShellWordsTests {
    typealias Setups = CLIInstallDocumentsTests

    static let setups: [(vector: String, origin: ProjectOrigin)] = [("setup_new_project", .setup), ("setup", .given)]

    static func block(_ vector: String) throws -> String {
        let setup = try CLIDocuments.setup(Setups.vector(vector), for: "atlas").document
        return setup.block
    }

    /// Every teardown farcast prints, by the removal it belongs to.
    static func teardowns() throws -> [(vector: String, of: PlanCommand, text: String)] {
        let abandons = try ["abandon", "abandon_google_made_key"].map { name in
            let document = try CLIDocuments.abandon(Setups.vector(name), of: "atlas").document
            let text: String? = if case .block(let text, _) = document.teardown { text } else { nil }
            return (name, PlanCommand.abandon, try #require(text, "\(name) has no block"))
        }
        let releases = try ["release_result", "release_result_finish", "release_result_handoff"].map { name in
            (name, PlanCommand.release(deletesData: false), try #require(CLIDocuments.release(Setups.vector(name), of: "atlas").document.teardown).text)
        }
        return abandons + releases
    }

    /// The lines a block prints, as its script writes them: a figure or a
    /// policy's name is still the script's own variable.
    static func printed(_ block: String) -> [String] {
        block.split(separator: "\n").compactMap { line in
            for quote in ["'", "\""] {
                guard let from = line.range(of: "echo \(quote)"), let to = line[from.upperBound...].range(of: quote) else { continue }
                return String(line[from.upperBound..<to.lowerBound])
            }
            return nil
        }
    }

    // MARK: - The setup

    @Test("the setup asks what the wizard says it asks, for a new project and for one there was, and ends as it is drawn")
    func setup() throws {
        for (vector, origin) in Self.setups {
            let block = try Self.block(vector), lines = Self.printed(block)
            // As it is drawn: the project in brackets, and a y to answer it.
            #expect(block.contains("printf '\(CloudShellWords.question(origin)) (project %s) [y/N] '"), "\(vector)")
            #expect(block.contains("printf '\(CloudShellWords.secondQuestion) (project %s) [y/N] '"), "\(vector)")
            #expect(Array(lines.suffix(2)) == [CloudShellWords.setupComplete, CloudShellWords.beforeTheLine], "\(vector)")
        }
        // Only the setup that makes a project asks about one.
        #expect(try !Self.block("setup").contains(CloudShellWords.question(.setup)))
    }

    @Test("each way the setup can end is quoted in words its block prints, and offered only where the block can end so")
    func troublesQuoted() throws {
        for (vector, origin) in Self.setups {
            let block = try Self.block(vector)
            for trouble in BlockTrouble.allCases {
                guard let quote = trouble.quote else { continue }
                #expect(block.contains(quote) == BlockTrouble.possible(origin).contains(trouble), "\(trouble) in \(vector): \(quote)")
            }
        }
        // Two with one quote could not be told apart in the list.
        let quotes = BlockTrouble.allCases.compactMap(\.quote)
        #expect(Set(quotes).count == quotes.count && quotes.count == BlockTrouble.allCases.count - 1)
        #expect(BlockTrouble.other.quote == nil)
    }

    /// Words that only a line about something that went wrong has.
    static let wrong = [
        "refused", "not read", "not understood", "failed", "not seen", "shut down", "no open one", "DELETED", "not accepted", "does not let",
    ]

    @Test("every cause the setup's block names is in the list, once, and what the list offers for it is what the block says to do")
    func everyCause() throws {
        for (vector, origin) in Self.setups {
            let lines = Self.printed(try Self.block(vector)).filter { line in Self.wrong.contains(where: line.contains) }
                // The end of any setup that is not complete: its reason
                // stands above it. And what comes before the second question.
                .filter { !$0.hasPrefix("Setup not complete: ") && !$0.hasPrefix("Workload Identity counts, not read in full: ") }
            #expect(lines.count > (origin == .setup ? 25 : 5), "\(vector): \(lines.count)")
            for line in lines {
                // Its own case, before the one of any step.
                let found = BlockTrouble.possible(origin).filter { trouble in trouble.quote.map(line.contains) ?? false }
                let trouble = try #require(found.first, "\(vector) prints a cause the list does not have: \(line)")
                #expect(found.count == 1 || (found.count == 2 && found.last == .policy), "\(found): \(line)")
                // By the line's beginning, where it is about one thing.
                if let quote = trouble.quote, trouble.stage == .billing || (trouble.stage == .project && trouble != .termsNotAccepted) {
                    #expect(line.hasPrefix(quote), "\(trouble): \(line)")
                }

                let pastes = line.contains("aste this block again"), removes = line.contains("emove this install")
                let offered = trouble.remedy
                if pastes { #expect(offered != .startOver, "\(line)") }
                if removes { #expect(offered != .fixBilling, "\(line)") }
                if removes, !pastes { #expect([.startOver, .askFirst].contains(offered), "\(line)") }
                if line.contains("n the console") || line.contains("Open the console") {
                    #expect([.seeConsole, .fixBilling].contains(offered), "\(line)")
                }
            }
        }
        // What a policy refuses of a new project, the block takes to an
        // administrator first; what it refuses of the setup, no paste mends.
        let new = try Self.block("setup_new_project")
        #expect(new.contains("Ask an administrator about that policy, or remove this install and start another in a project you already have."))
        #expect(BlockTrouble.projectPolicy.remedy == .askFirst && BlockTrouble.policy.remedy == .startOver)
        for (vector, _) in Self.setups {
            let end = try #require(Self.printed(try Self.block(vector)).first { $0.hasPrefix("Setup not complete: ") })
            #expect(end.hasSuffix("Unless a policy did, paste this block again."))
        }
    }

    // MARK: - The teardown

    @Test("each teardown asks the question of its own removal, and ends as the wizard tells the operator to read it")
    func teardown() throws {
        let release = PlanCommand.release(deletesData: false)
        #expect(CloudShellWords.teardownQuestion(.abandon) != CloudShellWords.teardownQuestion(release))
        #expect(CloudShellWords.teardownQuestion(release) == CloudShellWords.teardownQuestion(.release(deletesData: true)))
        for (vector, command, text) in try Self.teardowns() {
            #expect(text.contains("printf '\(CloudShellWords.teardownQuestion(command)) (project %s) [y/N] '"), "\(vector)")
            #expect(!text.contains(CloudShellWords.teardownQuestion(command.isRelease ? .abandon : release)), "\(vector)")
            let lines = Self.printed(text)
            #expect(lines.last == CloudShellWords.teardownComplete, "\(vector)")
            let unfinished = lines.filter { $0.hasPrefix(CloudShellWords.teardownNotComplete) }
            #expect(unfinished.count == 1 && unfinished.first?.hasSuffix("Unless a policy did, paste this block again.") == true, "\(vector)")
            // The one end of it that says there was nothing to take out.
            #expect(lines.contains { $0.contains("Stopped before removing anything") }, "\(vector)")
        }
        // A setup with no pool, a Google-made key's, prints no pool's line.
        for (vector, _, text) in try Self.teardowns() where vector != "abandon_google_made_key" {
            #expect(Set(Self.printed(text)).isSuperset(of: [CloudShellWords.poolDeleted, CloudShellWords.poolAbsent]), "\(vector)")
        }
    }

    @Test("every block waits for Authorize in the words the wizard lists it by, and says how to go on")
    func authorize() throws {
        let quote = try #require(BlockTrouble.notAuthorized.quote)
        for text in try Self.setups.map({ try Self.block($0.vector) }) + Self.teardowns().map(\.text) {
            let lines = Self.printed(text).filter { $0.contains(quote) }
            #expect(lines.count == 2 && lines.allSatisfy { $0.contains("reload the page") || $0.contains("Reload the page") })
            #expect(lines.allSatisfy { $0.contains("press Authorize") && $0.contains("paste this block again") })
        }
    }
}
