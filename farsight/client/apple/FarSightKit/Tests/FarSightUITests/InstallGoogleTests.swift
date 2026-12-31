import Foundation
import Synchronization
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures
#if os(macOS)
import AppKit
#endif

/// The step at Google: the setup out to Cloud Shell, its one line back, and
/// farcast's check of it. What is said and what may be done next is read of
/// the journey, with no window; what is pressed, read out or typed, in one.
@Suite("Install: Google and the check") struct InstallGoogleTests {
    // MARK: - Words

    @Test("a refused line is said by its field, and quotes nothing of it")
    func refusedLine() {
        let setup = InstallFixtures.setup()
        let other = InstallFixtures.setup(number: 7).expect
        var want = setup.expect
        want.number = "123456789"
        // Each field in turn from another install's line.
        let changed: [(WritableKeyPath<SetupLines.SetupLine, String>, String)] = [
            (\.project, "The project"), (\.pool, "The pool"), (\.readerProvider, "The reader's provider"),
            (\.writerProvider, "The writer's provider"), (\.readerAccount, "The reader's account"),
            (\.writerAccount, "The writer's account"), (\.nodeAccount, "The machines' account"),
        ]
        for (path, name) in changed {
            var line = want
            line[keyPath: path] = other[keyPath: path]
            let text = [
                "s1", line.project, line.number, line.pool, line.readerProvider, line.writerProvider,
                line.readerAccount, line.writerAccount, line.nodeAccount,
            ].joined(separator: " ")
            let verdict = GoogleWords.verdict(PastedLine.read(text, want: setup.expect))
            #expect(verdict.tone == .problem && verdict.text.hasPrefix(name + " in that line is not this install's"), "\(verdict.text)")
            #expect(text.split(separator: " ").dropFirst().allSatisfy { !verdict.text.contains($0) }, "\(name): a value is quoted")
        }
    }

    @Test("every refusal farcast's check can name has words, and none is the code itself")
    func refusalWords() {
        for field in SetupLineField.allCases {
            for reason in SetupLineReason.allCases {
                let verdict = GoogleWords.verdict(.refused(SetupLineError(line: .setup, field: field, reason: reason)))
                #expect(verdict.tone == .problem && !verdict.text.isEmpty && !verdict.text.contains("_"), "\(field) \(reason): \(verdict.text)")
            }
            // A field of the line is said by its name, and the line's own
            // shape needs none.
            let refused = GoogleWords.refusedByFarcast(field), name = GoogleWords.name(field)
            #expect(!refused.contains("_") && refused.contains(", at \(name).") != [.line, .tag, .fields].contains(field), "\(refused)")
        }
        #expect(Set(SetupLineField.allCases.map { GoogleWords.name($0) }).count == SetupLineField.allCases.count, "two fields have one name")
        #expect(GoogleWords.refusedByFarcast(nil) == GoogleWords.refusedByFarcast(.line))
    }

    /// CloudShellWordsTests holds what is quoted to farcast's own blocks.
    @Test("what Cloud Shell asks and prints is drawn in the setup's own words, for a new project and for one there was")
    func setupsOwnWords() {
        for setup in Self.setups {
            let question = CloudShellWords.question(setup.origin)
            let asked = LandmarkTerminal.question(setup).lines.filter { !$0.types.isEmpty }
            #expect(asked.count == 1 && asked.first?.types == "y")
            #expect(asked.first?.says.contains(question) == true && asked.first?.says.contains(setup.project) == true)
            // The rare one is answered with a no.
            #expect(LandmarkTerminal.secondQuestion(setup).lines.map(\.types) == ["n"])
        }
        for trouble in BlockTrouble.allCases {
            let seen = GoogleWords.seen(trouble)
            #expect(seen.isPrinted == (trouble.quote != nil) && seen.text.hasPrefix(trouble.quote ?? seen.text), "\(trouble): \(seen.text)")
        }
        #expect(Set(BlockTrouble.allCases.map { GoogleWords.seen($0).text }).count == BlockTrouble.allCases.count, "two rows read alike")
        #expect(LandmarkTerminal.lineBack.lines.filter(\.isMarked).map(\.says) == [SetupLineKind.setup.tag], "another line is marked than the one to copy")
    }

    @Test("what is said of each way the setup can end is what the buttons under it do")
    func adviceAndRemedy() {
        for origin in Self.setups.map(\.origin) {
            for trouble in BlockTrouble.possible(origin) {
                let advice = GoogleWords.advice(trouble, origin)
                let says = switch trouble.remedy {
                case .pasteAgain: ["aste the same setup again"]
                case .fixBilling: ["billing", "paste the same setup again"]
                case .seeConsole: ["Google's console", "paste the same setup again"]
                case .askFirst: ["Ask ", "paste the same setup again", "emove this install"]
                case .startOver: ["emove this install"]
                }
                #expect(says.allSatisfy(advice.contains), "\(trouble), \(origin): \(advice)")
                // Nothing says to paste what no button there copies.
                #expect(trouble.remedy != .startOver || !advice.contains("aste the same setup"), "\(trouble), \(origin): \(advice)")
            }
        }
    }

    @Test("what Google learns speaks of a project made only where the setup makes one, and says that the instance's name is seen once installed")
    func whatGoogleLearns() {
        for setup in Self.setups {
            let learns = InstallReadingPane.whatGoogleLearns(setup)
            #expect(learns.contains { $0.contains("made a project") } == (setup.origin == .setup))
            #expect(learns.last?.hasPrefix("When you install: ") == true && learns.last?.contains("farcast-\(setup.name),") == true)
        }
    }

    /// One that makes its project, and one for a project there was.
    private static var setups: [SetupDocument] {
        var inputs = InstallFixtures.inputs
        inputs.project = .existing("a-project-there-was")
        return [InstallFixtures.setup(), InstallFixtures.setup(for: inputs)]
    }

    // MARK: - The guide, with no window

    @Test("the next thing to do follows the buttons pressed and the paste, whichever was first")
    func nextThing() async throws {
        let bench = try await Bench.atGoogle()
        let (model, journey) = (bench.model, bench.journey)
        let lines = try bench.lines
        let first = journey.help(.google).title
        #expect(journey.at == 1 && !journey.canGoOn && journey.nextName == "Check it")

        // The line may come back to a window opened again, where no button
        // was pressed.
        model.edit { $0.pasted = lines[0] }
        #expect(journey.canGoOn && journey.help(.google).title != first)
        // Taken away again, or a wrong one, the guide is where it was.
        for text in ["", lines[2]] {
            model.edit { $0.pasted = text }
            #expect(!journey.canGoOn && journey.at == 1 && journey.help(.google).title == first)
        }
        model.edit { $0.pasted = "" }

        // Copied first: opening the page after it takes nobody back.
        journey.copy(try bench.setup.block, at: 2)
        journey.openCloudShell()
        #expect(journey.at == 2 && journey.isCopied)
        #expect(bench.log.opened == [.cloudShell])
        // Nor does it from the question on; and from there back to the paste
        // the copy is asked for again, since the clipboard may hold something
        // else by then.
        journey.at = 4
        journey.openCloudShell()
        #expect(journey.at == 4)
        journey.look(at: 2, copiesAt: 2, opens: false)
        #expect(journey.at == 2 && !journey.isCopied)
        // Each of the five has words of its own.
        let titles = (1...5).map { number in
            journey.at = number
            return journey.help(.google).title
        }
        #expect(Set(titles).count == 5, "\(titles)")
        #expect(bench.farcast.asked.allSatisfy { if case .verify = $0 { false } else { true } }, "looking about asked Google")
    }

    @Test("the step that waits for the setup says that it can take a few minutes, in the words of the check that comes after it")
    func setupTakesAWhile() async throws {
        let bench = try await Bench.atGoogle(), journey = bench.journey
        for number in 1...4 {
            journey.at = number
            #expect(!journey.help(.google).text.contains { $0.contains("minutes") }, "at \(number) nobody waits yet")
        }
        journey.at = 5
        let words = "It can take a few minutes"
        #expect(journey.help(.google).text.contains { $0.contains(words) && $0.contains("leave its page open") })
        bench.model.edit { $0.pasted = (try? bench.lines[0]) ?? "" }
        journey.next()
        try #require(bench.model.flow.screen == .checking && bench.model.flow.running != nil)
        #expect(journey.help(.google).text.contains { $0.contains(words) })
    }

    @Test("in a narrow window a press on a step opens what it is about, a second closes it, and another step's takes its place")
    func helpOfAStep() async throws {
        let journey = try await Bench.atGoogle().journey
        journey.look(at: 2, copiesAt: 2, opens: true)
        #expect(journey.isHelpOpen && journey.at == 2)
        journey.look(at: 4, copiesAt: 2, opens: true)
        #expect(journey.isHelpOpen && journey.at == 4)
        journey.look(at: 4, copiesAt: 2, opens: true)
        #expect(!journey.isHelpOpen && journey.at == 4)
        // Beside the choices it is always there, and nothing opens.
        journey.look(at: 2, copiesAt: 2, opens: false)
        #expect(!journey.isHelpOpen && journey.at == 2)
    }

    @Test("a check that did not get through is tried again from what farcast kept, and never where Google holds another setup")
    func triesAgain() async throws {
        // Where farcast lists that it has no line, the one in the box goes
        // to it again.
        let kinds: [InstallFailure.Kind] = [.timeout, .installState, .credentialRefused, .credentialMissing, .forbidden, .internal, .setupMismatch]
        let bench = try await Bench.atGoogle(answers: kinds.map(Self.failed))
        let (model, journey) = (bench.model, bench.journey)
        let line = try bench.lines[0], name = try bench.setup.name
        model.edit { $0.pasted = line }
        var sent: [String?] = [line]
        for kind in kinds {
            journey.next()
            try await bench.settle()
            #expect(model.flow.failure?.kind == kind && model.flow.screen == .checking && journey.step == .google)
            #expect(bench.farcast.checks.last == .verify(name: name, line: sent.last ?? nil), "\(kind)")
            #expect(bench.farcast.asked.last == .listing, "\(kind)")
            sent.append(kind == .installState ? line : nil)
            // Either there is a way to say what Cloud Shell said, or the
            // help says that trying again changes nothing.
            let help = journey.help(.google)
            guard kind != .setupMismatch else {
                #expect(journey.nextName == nil && !journey.canGoOn)
                #expect(help.text.contains { $0.contains("Trying again does not change it") } && help.acts.isEmpty)
                continue
            }
            #expect(journey.nextName == "Try again" && journey.canGoOn, "\(kind)")
            try #require(help.acts.first).run()
            #expect(journey.reading == .troubles, "\(kind)")
            journey.reading = nil
        }
        // Return and the bar's button do nothing where there is no other try.
        let asked = bench.farcast.asked.count
        journey.next()
        try await bench.settle()
        #expect(bench.farcast.asked.count == asked)
    }

    @Test("nothing said on the way to the yes claims that anything was made or bills, and the right line and a failed check both say that nothing costs yet")
    func nothingBillsYet() async throws {
        let failures: [InstallFailure.Kind] = [.lineRefused, .timeout, .credentialRefused, .setupMismatch]
        let bench = try await Bench.atGoogle(answers: failures.map(Self.failed))
        let (model, journey, lines) = (bench.model, bench.journey, try bench.lines)
        func said() -> [String] {
            let help = journey.help(.google)
            let words = [journey.title(.google), journey.about(.google), help.title] + help.text
            return words + [help.notice?.text, journey.hint?.text, journey.nextName, GoogleWords.verdict(model.flow.pastedLine).text].compactMap(\.self)
        }
        for number in 1...5 {
            journey.at = number
            #expect(Self.claims(said()) == [], "at \(number)")
        }
        for (failure, line) in zip(failures, [lines[1], lines[0], lines[0], lines[0]]) {
            if model.flow.screen == .google {
                model.edit { $0.pasted = line }
                #expect(Self.claims(said()) == [] && said().contains { $0.contains("The check makes nothing, and costs nothing.") }, "\(said())")
            }
            journey.next()
            #expect(Self.claims(said()) == [], "while it checks")
            try await bench.settle()
            #expect(model.flow.failure?.kind == failure)
            #expect(Self.claims(said()) == [], "\(failure)")
            #expect(failure == .lineRefused || journey.about(.google) == "Nothing costs anything yet.")
        }
        #expect(model.flow.up.isEmpty && !model.flow.clusterMayExist)
        #expect(bench.farcast.asked.allSatisfy { if case .confirm = $0 { false } else { true } })
    }

    @Test("a setup that could not be read says why, and is asked for again")
    func setupNotRead() async throws {
        let failure = InstallFailure(kind: .internal, message: "The install's file could not be read.")
        let bench = Bench(.unfinishedInstalls, answers: [.failed(failure)])
        try await bench.goOn("misty-garden")
        let journey = bench.journey
        #expect(journey.step == .google && bench.model.flow.setup == nil)
        #expect(journey.help(.google).notice?.text == failure.message)
        #expect(journey.nextName == "Try again" && journey.canGoOn)
        journey.next()
        try await bench.settle()
        #expect(bench.farcast.asked.suffix(2) == [.show("misty-garden"), .show("misty-garden")])
        #expect(bench.model.flow.setup != nil && journey.help(.google).notice == nil)
        #expect(journey.nextName == "Check it" && !journey.canGoOn)
    }

    @Test("an install gone on with, whose kept line farcast refuses, shows its setup again from the first step, and says the refusal")
    func keptLineRefused() async throws {
        let bench = Bench(.unfinishedInstalls, answers: [Self.failed(.lineRefused)])
        try await bench.goOn("velvet-canyon")
        let journey = bench.journey
        #expect(bench.farcast.asked.suffix(2) == [.verify(name: "velvet-canyon", line: nil), .show("velvet-canyon")])
        #expect(journey.step == .google && journey.at == 1 && bench.model.flow.setup != nil)
        #expect(bench.model.flow.failure?.field == .number && !journey.canGoOn, "the empty box is sent")
        bench.model.edit { $0.pasted = (try? bench.lines[0]) ?? "" }
        #expect(bench.model.flow.failure == nil && journey.canGoOn)
    }

    /// Words that would say something is there or bills. That nothing costs
    /// anything is the opposite.
    static func claims(_ said: [String]) -> [String] {
        said.filter { text in
            let text = text.lowercased().replacing("nothing costs anything", with: "").replacing("costs nothing", with: "")
            return ["bills", "costs", "was made", "were made", "is up", "is running", "is ready"].contains { text.contains($0) }
        }
    }

    static func failed(_ kind: InstallFailure.Kind) -> InstallReply {
        let message = switch kind {
        case .lineRefused: "The line is not this install's."
        case .timeout: "Google still refused this Mac's certificates after 10 minutes."
        case .setupMismatch: "Google holds another setup under this install's IDs than the one this Mac made."
        default: "Google refused this Mac's reader."
        }
        return .failed(InstallFailure(kind: kind, message: message, field: kind == .lineRefused ? .number : nil))
    }

    // MARK: - In a window

    @Test(
        "the five small steps are pressed through one by one, the page opened and the setup copied whole on the way",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func pressedThrough() async throws {
        #if os(macOS)
        var bench = Bench()
        let hosted = try await bench.hosted()
        let setup = try bench.setup
        let asked = bench.farcast.asked.count
        func now() throws -> [String] { try hosted.labels(of: .button).filter { $0.hasPrefix("Step ") && $0.hasSuffix(", now") } }

        #expect(try now() == ["Step 1: Open Cloud Shell, now"])
        try await hosted.press("Open")
        #expect(bench.log.opened == [.cloudShell])
        #expect(try now() == ["Step 2: Copy the setup, paste it there, now"])
        #expect(try hosted.says(ConsoleAddress.cloudShell.rawValue), "where it goes is not said")
        try await hosted.press(GoogleWords.copySetup)
        // The whole of it and nothing else, and the step waits to be told
        // that it was pasted.
        #expect(bench.log.copied == [setup.block])
        #expect(try now() == ["Step 2: Copy the setup, paste it there, now"])
        #expect(try !hosted.labels(of: .button).contains(GoogleWords.copySetup))
        try await hosted.press("Done")
        // Google asks once the setup needs the account, so after the paste.
        #expect(try now() == ["Step 3: Authorize it, if it asks, now"])
        try await hosted.press("Done")
        #expect(try now() == ["Step 4: Answer y when it asks, now"])
        try await hosted.press("Done")
        let buttons = try hosted.labels(of: .button)
        #expect(buttons.filter { $0.hasPrefix("Step ") && $0.hasSuffix(", done") }.count == 4)
        #expect(buttons.contains("Step 5: Copy the last line it prints, now") && buttons.contains("Paste") && !buttons.contains("Done"))

        // Back to the setup, which can be copied once more.
        try await hosted.press("Step 2")
        try await hosted.press(GoogleWords.copySetup)
        #expect(bench.log.copied == [setup.block, setup.block])
        #expect(bench.log.opened == [.cloudShell], "one press opens one page")
        #expect(bench.farcast.asked.count == asked, "a press beside the browser runs farcast")
        #endif
    }

    @Test(
        "Check waits for this install's own line while any other paste is called what it is, and hands farcast that line alone, once",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func lineBack() async throws {
        #if os(macOS)
        var bench = Bench(answers: [Self.failed(.lineRefused)])
        let hosted = try await bench.hosted()
        let (setup, lines) = (try bench.setup, try bench.lines)
        func paste(_ text: String) throws -> [String] {
            bench.model.edit { $0.pasted = text }
            return try hosted.labels()
        }
        #expect(try !hosted.isEnabled("Check it"))

        // Wrong in the ways a paste goes wrong: each is said, and there is
        // still a place to paste into.
        for wrong in lines[2...] {
            let said = try paste(wrong)
            let words = GoogleWords.verdict(bench.model.flow.pastedLine).text
            #expect(said.contains { $0.contains(words) }, "\(words)")
            #expect(said.contains("Paste") && !said.contains("Clear"))
            #expect(try !hosted.isEnabled("Check it"), "\(words)")
        }
        // The setup itself is called what it is; a part of it is some other
        // wrong paste.
        #expect(try paste("\n\(setup.block)  ").contains { $0.contains(GoogleWords.setupInTheBox) })
        #expect(try !hosted.isEnabled("Check it"))
        #expect(try !paste(String(setup.block.prefix(200))).contains { $0.contains(GoogleWords.setupInTheBox) })

        // The right one after them stands alone: nothing of what was wrong
        // is still said, and all five steps are behind it.
        let right = try paste(lines[1])
        #expect(right.contains("That is the right line.") && right.contains("Clear"))
        #expect(right.filter { $0.hasPrefix("Step ") && $0.hasSuffix(", done") }.count == 5)
        #expect(!right.contains { $0.contains(GoogleWords.setupInTheBox) || $0.contains("is not the line") })
        try await hosted.press("Clear")
        #expect(bench.model.flow.pasted.isEmpty && bench.journey.at == 1)
        #expect(try !hosted.isEnabled("Check it"))

        // Broken by the terminal, it is handed over whole.
        _ = try paste(lines[1])
        try await hosted.press("Check it")
        #expect(bench.farcast.asked.last == .verify(name: setup.name, line: lines[0]))

        // farcast refused it: said by the field, and not sent again.
        let asked = bench.farcast.asked.count
        #expect(try hosted.labels().contains { $0.contains(GoogleWords.refusedByFarcast(.number)) })
        #expect(try !hosted.isEnabled("Check it"))
        try await hosted.press("Check it")
        bench.journey.next()
        try await hosted.settle()
        #expect(bench.farcast.asked.count == asked)
        // The next paste is read anew.
        #expect(try !paste(lines[0]).contains { $0.contains("FarCast refused the line") })
        try await hosted.press("Check it")
        #expect(bench.journey.step == .install && bench.model.flow.pasted.isEmpty, "the line is kept past its use")
        #endif
    }

    @Test(
        "the setup can be read before it is pasted, with its digest, both certificates and what Google learns, and each copy button copies its own and says so for a moment",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func readFirst() async throws {
        #if os(macOS)
        var bench = Bench()
        let hosted = try await bench.hosted()
        let setup = try bench.setup
        bench.journey.at = 2
        try await hosted.press("Read it first…")
        let said = try hosted.labels()
        let texts = [setup.block, setup.blockSHA256, setup.readerCertificate, setup.writerCertificate]
        for text in texts + InstallReadingPane.whatGoogleLearns(setup) {
            #expect(said.contains { $0.contains(text) }, "\(text.prefix(60))")
        }
        // What lies under it is neither read nor pressed meanwhile.
        #expect(!said.contains("Check it") && !said.contains { $0.hasPrefix("Step ") })

        let copies = [
            ("Copy the reader's certificate", setup.readerCertificate), ("Copy the writer's certificate", setup.writerCertificate),
            (GoogleWords.copySetup, setup.block),
        ]
        for (name, text) in copies {
            try await hosted.press(name)
            #expect(bench.log.copied.last == text, "\(name)")
        }
        #expect(bench.log.copied.count == copies.count)
        // The one just copied says so, unless this Mac was so slow that its
        // two seconds are over; and then every button has its name again.
        let names = Set(copies.map(\.0))
        let justAfter = try hosted.labels(of: .button)
        if bench.model.justCopied != nil {
            #expect(justAfter.filter { $0 == "Copied" }.count == 1 && names.subtracting(justAfter) == [GoogleWords.copySetup])
        }
        for _ in 0..<2_000 where bench.model.justCopied != nil { try await Task.sleep(for: .milliseconds(5)) }
        let after = try hosted.labels(of: .button)
        #expect(!after.contains("Copied") && names.isSubset(of: after))

        try await hosted.press("Close")
        #expect(bench.journey.reading == nil && bench.journey.at == 2)
        #expect(try hosted.labels(of: .button).contains("Step 2: Copy the setup, paste it there, now"))
        #endif
    }

    @Test(
        "each way the setup can end is picked from a list, one at a time, with what to do and the button that does it",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func troubles() async throws {
        #if os(macOS)
        var bench = Bench()
        let hosted = try await bench.hosted()
        let (setup, remove) = (try bench.setup, "Remove this install…")
        bench.journey.at = 2
        try await hosted.press("Something else happened…")
        #expect(try !hosted.labels(of: .button).contains(remove), "it is offered before anything is picked")

        // No terminal: another way to it, and the address, for a browser
        // that does not come up.
        try await hosted.press("There is no terminal")
        try await hosted.press(GoogleWords.openCloudShell)
        #expect(bench.log.opened == [.cloudShell])
        #expect(try hosted.labels().contains(ConsoleAddress.cloudShell.rawValue), "where it goes is not said")
        // The rare question, which is answered with a no.
        try await hosted.press("It asks a second question")
        #expect(try hosted.labels().contains { $0.hasPrefix("Type n and press Return") })

        for trouble in BlockTrouble.possible(setup.origin) {
            let seen = GoogleWords.seen(trouble)
            try await hosted.press(seen.isPrinted ? "Cloud Shell says: \(seen.text)" : seen.text)
            let said = try hosted.labels()
            #expect(said.contains(GoogleWords.advice(trouble, setup.origin)), "\(trouble)")
            let offered = Set(said).intersection([GoogleWords.copySetup, remove, InstallWords.open(.billing), InstallWords.open(.projects), GoogleWords.openCloudShell])
            let expected: Set<String> = switch trouble.remedy {
            case .pasteAgain: [GoogleWords.copySetup, remove]
            case .fixBilling: [InstallWords.open(.billing), GoogleWords.copySetup]
            case .seeConsole: [InstallWords.open(.projects), GoogleWords.copySetup, remove]
            case .askFirst: [GoogleWords.copySetup, remove]
            case .startOver: [remove]
            }
            #expect(offered == expected, "\(trouble): \(offered)")
        }
        // The last of them, which can be mended, still takes the way out.
        #expect(bench.farcast.asked.allSatisfy { if case .plan = $0 { false } else { true } })
        try await hosted.press(remove)
        #expect(bench.farcast.asked.last == .plan(.abandon, name: setup.name))
        #expect(bench.journey.isRemoving && bench.journey.reading == nil)
        #endif
    }

    @Test(
        "the check says what it waits for; past its bound it is tried again without the line, and another setup held there leaves the removal and the setup alone",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func checks() async throws {
        #if os(macOS)
        var bench = Bench(answers: [.timeout, .setupMismatch, .setupMismatch].map(Self.failed))
        let hosted = try await bench.hosted()
        let (name, line) = (try bench.setup.name, try bench.lines[0])
        bench.model.edit { $0.pasted = line }
        bench.farcast.hold(saying: [.began(.verifyTokens), .waiting(.verifyTokens, attempt: 3, retryIn: 15)])
        bench.journey.next()
        for _ in 0..<2_000 where bench.model.flow.phases.first?.state != .waiting(attempt: 3, retryIn: 15, until: nil) {
            try await Task.sleep(for: .milliseconds(5))
        }
        let during = try hosted.labels()
        for words in ["Asking Google", "Google accepts this Mac's two certificates, not ready yet, and asked again by itself", "Google holds what the setup says, not started"] {
            #expect(during.contains(words), "\(words)")
        }
        // The line is on its way: there is nothing to change or press.
        #expect(!during.contains("Paste") && !during.contains("Clear") && !during.contains("Try again"))
        #expect(try !hosted.isEnabled("Check it"))
        #expect(Self.claims(during) == [])
        bench.farcast.release()
        try await hosted.settle()

        let late = try hosted.labels()
        #expect(late.contains { $0.contains("after 10 minutes") } && late.contains("Nothing costs anything yet."))
        #expect(late.contains("Show the setup again") && Self.claims(late) == [])
        // While what else it may have said is being read, Return tries
        // nothing behind it.
        let checked = bench.farcast.asked.count
        try await hosted.press("It said something else…")
        try await hosted.pressReturn()
        #expect(bench.journey.reading == .troubles && bench.farcast.asked.count == checked)
        try await hosted.press("Close")
        try await hosted.press("Try again")
        #expect(bench.farcast.checks.last == .verify(name: name, line: nil))

        let other = try hosted.labels()
        #expect(other.contains { $0.contains("Google holds another setup") } && Self.claims(other) == [])
        #expect(Set(other).intersection(["Try again", "Check it"]) == [], "a try that changes nothing is offered")
        // The setup again asks farcast nothing, and its line may be checked
        // anew: what was pasted there may be this install's own by then.
        let asked = bench.farcast.asked.count
        try await hosted.press("Show the setup again")
        #expect(bench.model.flow.screen == .google && bench.model.flow.failure == nil && bench.farcast.asked.count == asked)
        // farcast kept its line, so there is nothing to paste for a check.
        #expect(try hosted.labels().contains(GoogleWords.keptLine) && hosted.isEnabled("Check it"))
        bench.model.edit { $0.pasted = line }
        try await hosted.press("Check it")
        #expect(bench.farcast.checks.last == .verify(name: name, line: line))
        try await hosted.press("Remove this install…")
        #expect(bench.farcast.asked.last == .plan(.abandon, name: name))
        #endif
    }

    @Test(
        "the line's place has the keyboard as the step comes up, after a reading and on coming back; Return checks, once there is a line",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func keyboard() async throws {
        #if os(macOS)
        var bench = Bench()
        let hosted = try await bench.hosted()
        let line = try bench.lines[0]
        #expect(try hosted.hasKeyboard("Paste"), "Command V goes nowhere")
        bench.journey.at = 2
        try await hosted.press("Read it first…")
        try await hosted.press("Close")
        #expect(try hosted.hasKeyboard("Paste"), "the reading kept it")
        bench.journey.go(to: .keys)
        try await hosted.settle()
        bench.journey.go(to: .google)
        try await hosted.settle()
        #expect(try hosted.hasKeyboard("Paste"), "the step looked back at kept it")

        // Nothing to check yet.
        let asked = bench.farcast.asked.count
        try await hosted.pressReturn()
        #expect(bench.farcast.asked.count == asked && bench.model.flow.screen == .google)
        bench.model.edit { $0.pasted = line }
        try await hosted.settle()
        // Another line can still be pasted over this one.
        #expect(try hosted.hasKeyboard("Clear"))
        try await hosted.pressReturn()
        #expect(bench.farcast.asked.contains(.verify(name: try bench.setup.name, line: line)))
        #expect(bench.journey.step == .install)
        #endif
    }
}

/// What a press or a reading of the whole step showed.
extension InstallGoogleTests {
    @Test(
        "the setup shown again after a check that failed can be opened and copied, whatever line was still there",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func shownAgain() async throws {
        #if os(macOS)
        var bench = Bench(answers: [Self.failed(.setupMismatch)])
        let hosted = try await bench.hosted()
        let line = try bench.lines[0]
        bench.model.edit { $0.pasted = line }
        try await hosted.press("Check it")
        try await hosted.press("Show the setup again")
        let buttons = try hosted.labels(of: .button)
        #expect(buttons.contains("Open") && buttons.contains(GoogleWords.copySetup), "\(buttons)")
        #expect(buttons.contains("Step 1: Open Cloud Shell, now"))
        #endif
    }

    @Test(
        "the help is read whole, beside the five steps and not between them, and no symbol says its name",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func readInOrder() async throws {
        #if os(macOS)
        var bench = Bench()
        let hosted = try await bench.hosted()
        let said = try hosted.labels(), help = bench.journey.help(.google)
        let rows = said.indices.filter { said[$0].hasPrefix("Step ") }
        let first = try #require(rows.first), last = try #require(rows.last)
        for text in [bench.journey.about(.google), help.title] + help.text {
            let at = try #require(said.firstIndex(of: text), "\(text)")
            #expect(at < first || at > last, "'\(text)' is read between two steps")
        }
        let images = try hosted.labels(of: .image)
        #expect(images.allSatisfy { $0.hasPrefix("Drawing") }, "\(images)")
        #endif
    }
}

// MARK: - The bench

extension InstallGoogleTests {
    /// The wizard over the fixtures, with what it hands to the browser and
    /// to the clipboard, and what it asks of farcast.
    struct Bench {
        final class Log {
            var opened: [ConsoleAddress] = []
            var copied: [String] = []
        }

        let model: InstallModel
        let farcast: Farcast
        let log = Log()
        /// The steps, for a test with no window; a hosted one has its own.
        private(set) var journey: InstallJourney

        init(_ course: InstallCourse = .smooth, answers: [InstallReply] = []) {
            let log = log
            farcast = Farcast(course, answers: answers)
            model = InstallModel(
                flow: InstallFixtures.flow(farcastConfirmed: true, timeZone: "Europe/Amsterdam"), runner: farcast,
                open: { log.opened.append($0) }, copy: { log.copied.append($0) }
            )
            journey = InstallJourney(model: model)
            journey.reduceMotion = true
        }

        static func atGoogle(answers: [InstallReply] = []) async throws -> Bench {
            let bench = Bench(answers: answers)
            bench.model.send(.look)
            try await bench.toGoogle()
            return bench
        }

        var setup: SetupDocument { get throws { try #require(model.flow.setup) } }
        /// What Cloud Shell may have printed: this install's line, the same
        /// broken in pieces, and then the wrong ones.
        var lines: [String] { get throws { InstallFixtures.cloudShellLines(try setup).map(\.text) } }

        /// Until the run in progress has answered and the steps have followed
        /// it, as `InstallHosted.settle` waits, and as long.
        func settle() async throws {
            var still = 0
            for _ in 0..<4_000 where still < 4 {
                try await Task.sleep(for: .milliseconds(5))
                let flow = model.flow
                still = flow.running != nil || (flow.screen == .start && flow.listing == nil) ? 0 : still + 1
            }
            try #require(still == 4, "a run did not answer")
        }

        /// From the first step, by the bar's own button.
        func toGoogle() async throws {
            try await settle()
            for _ in 0..<9 where model.flow.screen != .google {
                if journey.step == .cloud { model.edit { $0.draft.cloud = .google } }
                if journey.step == .limit { model.edit { $0.draft.cost = .amount(InstallFixtures.inputs.costLimitCents) } }
                journey.next()
                try await settle()
            }
            try #require(journey.step == .google && model.flow.setup != nil, "it stopped at \(journey.step)")
        }

        /// An install this Mac holds already, gone on with.
        func goOn(_ name: String) async throws {
            model.send(.look)
            try await settle()
            model.send(.goOn(name))
            try await settle()
        }

        #if os(macOS)
        /// The same wizard in its window, at Google.
        mutating func hosted(size: CGSize = InstallHosted.sizes[0]) async throws -> InstallHosted {
            let hosted = try await InstallHosted(model, size: size)
            journey = hosted.journey
            // The window takes this from the Mac's own setting as it opens,
            // whatever the steps were told before.
            journey.reduceMotion = true
            try await toGoogle()
            try await hosted.settle()
            return hosted
        }
        #endif
    }

    /// The fixtures' farcast, which keeps what it is asked, and answers its
    /// next reads of the setup and its next checks as it was told to first.
    /// As farcast does, it lists the line of a check that failed as kept.
    nonisolated final class Farcast: InstallRunner {
        private struct Kept {
            var asked: [InstallCommand] = []
            var answers: [InstallReply]
            var says: [InstallProgress] = []
            var isHeld = false
            /// Whose line it kept.
            var lineOf: String?
        }

        private let fixtures: InstallFixtureRunner
        private let kept: Mutex<Kept>

        init(_ course: InstallCourse, answers: [InstallReply]) {
            fixtures = InstallFixtureRunner(course: course, pace: 0)
            kept = Mutex(Kept(answers: answers))
        }

        var asked: [InstallCommand] { kept.withLock { $0.asked } }
        var checks: [InstallCommand] { asked.filter { if case .verify = $0 { true } else { false } } }

        /// The next check says `events` and stays at it until `release`.
        func hold(saying events: [InstallProgress]) {
            kept.withLock {
                $0.says = events
                $0.isHeld = true
            }
        }

        func release() { kept.withLock { $0.isHeld = false } }

        func run(_ command: InstallCommand, secret: Passphrase?, progress: @escaping @Sendable (InstallProgress) -> Void) async -> InstallReply {
            kept.withLock { $0.asked.append(command) }
            let isAnswered = switch command {
            case .verify, .show: true
            default: false
            }
            guard isAnswered else {
                let reply = await fixtures.run(command, progress: progress)
                guard case .listing(var listing) = reply, let name = kept.withLock({ $0.lineOf }) else { return reply }
                for at in listing.pending.indices where listing.pending[at].name == name { listing.pending[at].state = .coordinatesReceived }
                return .listing(listing)
            }
            for event in kept.withLock({ $0.isHeld ? $0.says : [] }) { progress(event) }
            // A minute at the most, for a test that ended before it let go.
            for _ in 0..<12_000 where kept.withLock({ $0.isHeld }) { try? await Task.sleep(for: .milliseconds(5)) }
            let answer = kept.withLock { $0.answers.isEmpty ? nil : $0.answers.removeFirst() }
            guard let answer else { return await fixtures.run(command, progress: progress) }
            if case .verify(let name, _) = command, case .failed(let failure) = answer {
                kept.withLock { $0.lineOf = [.installState, .lineRefused].contains(failure.kind) ? nil : name }
            }
            return answer
        }
    }
}

#if os(macOS)
private extension InstallHosted {
    /// Whether the pane that holds the button `label` has the keyboard,
    /// which everything in that pane then says.
    func hasKeyboard(_ label: String) throws -> Bool {
        var has = false
        try HitTestTests.asAssistiveClient {
            tree.host.settle()
            let button = tree.elements.first { HitTestTests.Tree.label($0) == label && HitTestTests.Tree.role($0) == NSAccessibility.Role.button.rawValue }
            has = try #require(button, "no button is named '\(label)'").value(forKey: "accessibilityFocused") as? Bool == true
        }
        return has
    }

    /// Return, as a window asks its default button first.
    func pressReturn() async throws {
        let event = try #require(NSEvent.keyEvent(
            with: .keyDown, location: .zero, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
            windowNumber: tree.host.window.windowNumber, context: nil, characters: "\r", charactersIgnoringModifiers: "\r",
            isARepeat: false, keyCode: 36
        ))
        _ = tree.host.window.performKeyEquivalent(with: event)
        try await settle()
    }
}
#endif
