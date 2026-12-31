import Foundation
import Synchronization
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures
#if os(macOS)
import AppKit
#endif

/// Taking an install out again, begun or finished: nothing goes before the
/// operator's own press, the teardown is never lost unsaid, and what cannot
/// be removed says what to do instead. What the screens rest on is asked of
/// the journey; a window is hosted where what is pressed, typed or read on
/// the screen is the point.
@Suite("Install: taking it out again") struct InstallRemovalTests {
    // MARK: - An install not finished

    @Test("an install is removed by a press of its own, after the operator's word on the teardown", .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac))
    func removed() async throws {
        #if os(macOS)
        let bench = Bench()
        let hosted = try await InstallHosted(bench.model, size: InstallHosted.sizes[1])
        // From the first step, as whoever gives it up finds it.
        try await hosted.press(Self.shown)
        try await hosted.press("Remove it…")
        let plan = try #require(bench.model.flow.plan), text = try Self.block(plan.teardown)
        var seen = try hosted.seen()
        #expect(seen.isEnabled("Remove it") == false && seen.ticks == [false])
        #expect(seen.says("Take it out of Google first"))
        try await hosted.press("Open")
        #expect(bench.opened == [.cloudShell])
        // All of it to read, before any of it is pasted.
        try await hosted.press("Read it first…")
        #expect(try hosted.says(text))
        try await hosted.press("Close")
        try await hosted.press(GoogleWords.copyTeardown)
        #expect(bench.copied == [text])
        // FarCast cannot see the browser: each step there is the operator's
        // to call done.
        try await hosted.press("Pasted")
        try await hosted.press("Answered")
        seen = try hosted.seen()
        #expect(seen.says("Step 4: Read how it ends, now"))
        #expect(seen.isEnabled("Remove it") == false, "the paste alone is no word on how it ended")
        try await hosted.tick()
        #expect(bench.confirms.isEmpty, "the tick alone erased it")
        try await hosted.press("Remove it")
        #expect(bench.confirms == [.confirm(.abandon, name: Self.shown, digest: plan.digest)])
        #expect(bench.model.flow.screen == .removed(.abandon))
        #endif
    }

    @Test("a teardown seen to end complete holds nobody up, and can still be read", .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac))
    func seenComplete() async throws {
        #if os(macOS)
        let bench = Bench()
        let hosted = try await InstallHosted(bench.model)
        try await hosted.confirm(.remove(Self.shown)) { bench.giveWord() }
        let text = try Self.block(bench.model.flow.lastTeardown)
        let seen = try hosted.seen()
        #expect(seen.isEnabled("Done") == true && seen.says("Nothing is left for you to do."))
        #expect(seen.isEnabled("Leave anyway") == nil && seen.isEnabled(GoogleWords.copyTeardown) == nil && seen.ticks.isEmpty, "\(seen.labels)")
        // Whoever a policy refused has torn down what there was, and goes on.
        #expect(seen.isEnabled("Did a policy refuse it?") == true)
        try await hosted.press("Read it once more…")
        #expect(try hosted.says(text))
        try await hosted.press(GoogleWords.copyTeardown)
        #expect(bench.copied == [text])
        try await hosted.press("Close")
        try await hosted.press("Done")
        #expect(bench.model.flow.screen == .start)
        #expect(bench.model.flow.listing?.pending.contains { $0.name == Self.shown } == false)
        #endif
    }

    @Test(
        "whoever never pasted the setup finds the way past its teardown without scrolling, can take it back, and erases nothing by it",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac), arguments: ["1100x700", "393x852"]
    )
    func neverPasted(window: String) async throws {
        #if os(macOS)
        let bench = Bench(), size = try InstallWalkTests.size(window)
        let hosted = try await InstallHosted(bench.model, size: size)
        try await hosted.ask(.remove(Self.shown))
        #expect(try hosted.says("If you pasted the setup, take it out of Google first."))
        let way = try hosted.frame(Self.neverPasted), bar = try hosted.frame("Keep it")
        #expect(way.minY > 0 && way.maxY < bar.minY, "it is at \(way), over a bar at \(bar)")
        for isPassed in [true, false, true] {
            try await hosted.press(Self.neverPasted)
            let seen = try hosted.seen()
            // Passed over, it has no end to have seen.
            #expect(seen.isEnabled("Remove it") == isPassed && seen.ticks == (isPassed ? [] : [false]))
        }
        #expect(bench.confirms.isEmpty, "saying so erased it")
        // What may be left is said before the press that erases.
        // A narrow window says so without a press.
        #expect(try hosted.says("If the setup did make something, that is left in Google."))
        #expect(hosted.journey.help(.removal).text.contains { $0.contains("for the last time") })
        try await hosted.press("Remove it")
        #expect(bench.confirms.count == 1 && bench.model.flow.screen == .removed(.abandon))
        #endif
    }

    @Test("the last copy of the teardown is not left behind unsaid", .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac))
    func lastCopy() async throws {
        #if os(macOS)
        let bench = Bench()
        let hosted = try await InstallHosted(bench.model, size: InstallHosted.sizes[3])
        try await hosted.confirm(.remove(Self.shown)) { hosted.journey.removesAnyway = true }
        let text = try Self.block(bench.model.flow.lastTeardown)
        var seen = try hosted.seen()
        #expect(seen.isEnabled("Done") == false && seen.isEnabled("Leave anyway") == true)
        #expect(seen.says("This text is shown for the last time. FarCast has no other copy."))
        #expect(seen.says("If you pasted the setup, Google still keeps it. This text is gone once you leave"))
        try await hosted.press("Read it…")
        #expect(try hosted.says(text))
        try await hosted.press("Close")
        // The way in that is left where a policy refused the setup, once
        // what the setup did make can be taken out.
        try await hosted.press("Did a policy refuse it?")
        #expect(try hosted.says("farcast install --google-made-key <file>"))
        hosted.journey.isHelpOpen = false
        try await hosted.tick()
        seen = try hosted.seen()
        #expect(seen.isEnabled("Done") == true && seen.isEnabled("Leave anyway") == nil)
        #endif
    }

    @Test(
        "a setup that ran is torn down first: nobody is asked whether they pasted it, and a teardown that cannot run is passed over by name",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func setupRan() async throws {
        #if os(macOS)
        let bench = Bench()
        let hosted = try await InstallHosted(bench.model, size: InstallHosted.sizes[2])
        // Its line came back in an earlier sitting.
        try await hosted.ask(.remove("velvet-canyon"))
        var seen = try hosted.seen()
        #expect(seen.says("First take its setup out of Google.") && seen.isEnabled("Remove it") == false)
        #expect(!seen.says("If you pasted the setup") && !seen.says(Self.neverPasted))
        try await hosted.press("The teardown cannot run any more")
        #expect(bench.confirms.isEmpty)
        let help = hosted.journey.help(.removal)
        #expect(help.title == "The teardown cannot run" && help.notice?.text == "What the setup made is left in Google.", "\(help.text)")
        try await hosted.press("Remove it")
        #expect(bench.confirms.count == 1 && bench.model.flow.screen == .removed(.abandon))
        seen = try hosted.seen()
        #expect(seen.says("Google still keeps the setup. This text is gone once you leave") && seen.isEnabled("Done") == false)
        // It ran, so no policy refused it.
        #expect(seen.isEnabled("Did a policy refuse it?") == nil)
        #endif
    }

    @Test(
        "a removal refused because the install is an instance by now says why, and shows no teardown to paste",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac),
        // The plan made again says so, or the confirm itself.
        arguments: [("1440x900", InstallFailure.Kind.installState, true), ("393x852", .nameTaken, false)]
    )
    func raced(window: String, refusal: InstallFailure.Kind, isPlannedAgain: Bool) async throws {
        #if os(macOS)
        let refused = Farcast.Turn.finds(refusal, InstallListing(instances: [InstanceListing(name: Self.shown, status: .provisioning)]))
        let bench = Bench(isPlannedAgain ? Farcast(plans: [.plays, refused], confirms: [.fails(.planChanged)]) : Farcast(confirms: [refused]))
        let hosted = try await InstallHosted(bench.model, size: InstallWalkTests.size(window))
        try await hosted.confirm(.remove(Self.shown)) { bench.giveWord() }
        let seen = try hosted.seen()
        #expect(seen.says(Farcast.message(refusal)))
        #expect(!seen.says(InstallWords.planChanged), "there is nothing to read again")
        // Pasted now, a teardown would delete that instance's accounts; and
        // no other try can remove it here.
        #expect(Set(seen.labels).subtracting(["Explain this step"]) == ["Back to the start"] && seen.ticks.isEmpty, "\(seen.labels)")
        try await hosted.press("Back to the start")
        #expect(bench.model.flow.screen == .start && bench.asked.last == .listing)
        #endif
    }

    @Test(
        "an erasing that failed, with a new plan or with none to be had, leaves the teardown on the screen and only another try",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac),
        // The teardown seen to end complete, or passed over as never pasted.
        arguments: [false, true]
    )
    func failed(isPassedOver: Bool) async throws {
        #if os(macOS)
        let bench = Bench(Farcast(plans: [.plays, .fails(.timeout)], confirms: [.fails(.internal)]))
        let hosted = try await InstallHosted(bench.model)
        if isPassedOver {
            try await hosted.ask(.remove(Self.shown))
            try await hosted.press(Self.neverPasted)
            try await hosted.press("Remove it")
        } else {
            try await hosted.confirm(.remove(Self.shown)) { bench.giveWord() }
        }
        // A word on how it ended stands, and can be taken back.
        if !isPassedOver { try await hosted.tick() }
        var seen = try hosted.seen()
        #expect(seen.says(Farcast.message(.internal)) && seen.isEnabled(GoogleWords.copyTeardown) == true)
        #expect(seen.isEnabled("Try again") == true && seen.isEnabled("Remove it") == nil)
        // It is about the teardown alone now, and not about what was said
        // over the plan that failed.
        #expect(!seen.says("You never pasted it") && !seen.says(Self.neverPasted) && !seen.says("This Mac erases"))
        #expect(seen.says("Step 1: Open Cloud Shell, now") && seen.says("The same page as before"))

        try await hosted.press("Try again")
        #expect(bench.model.flow.plan == nil)
        seen = try hosted.seen()
        #expect(seen.says(Farcast.message(.timeout)) && seen.isEnabled(GoogleWords.copyTeardown) == true && seen.ticks == [false])
        #expect(seen.isEnabled("Try again") == true && seen.isEnabled("Remove it") == nil)
        // farcast may have lost it with the rest.
        #expect(seen.says("This may be the only copy left of this text.") && seen.says("This text may be gone once you leave"))
        #expect(seen.isEnabled("Leave anyway") == true && seen.isEnabled("Keep it") == nil)

        // A plan at last asks for the word anew.
        try await hosted.press("Try again")
        #expect(bench.model.flow.plan != nil && bench.confirms.count == 1)
        seen = try hosted.seen()
        #expect(seen.isEnabled("Remove it") == false && seen.isEnabled(GoogleWords.copyTeardown) == true)
        #expect(seen.isEnabled("Keep it") == true && !seen.says("only copy left"), "farcast has it again")
        #endif
    }

    @Test("the only copy left of a teardown is not left behind unsaid, and nothing is said to be unchanged once an erasing began", .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac))
    func onlyCopy() async throws {
        #if os(macOS)
        let bench = Bench(Farcast(plans: [.plays, .fails(.notFound)], confirms: [.fails(.internal)]))
        let hosted = try await InstallHosted(bench.model)
        try await hosted.confirm(.remove(Self.shown)) { hosted.journey.removesAnyway = true }
        try await hosted.press("Try again")
        var seen = try hosted.seen()
        #expect(seen.says("This may be the only copy left of this text.") && seen.isEnabled(GoogleWords.copyTeardown) == true)
        #expect(seen.isEnabled("Keep it") == nil && seen.isEnabled("Leave anyway") == true)
        try await hosted.tick()
        seen = try hosted.seen()
        #expect(seen.isEnabled("Leave anyway") == nil && seen.isEnabled("Back to the start") == true)

        // With no teardown to paste the page has nothing but these words.
        let begun = Bench(Farcast(plans: [.plays, .fails(.timeout)], confirms: [.fails(.internal)]))
        let other = try await InstallHosted(begun.model)
        try await other.confirm(.remove("copper-kettle")) {}
        try await other.press("Try again")
        #expect(try !other.says("FarCast changed nothing") && other.says("Some of it may be gone already"))
        let never = Bench(Farcast(plans: [.fails(.timeout)]))
        let first = try await InstallHosted(never.model)
        try await first.ask(.remove("copper-kettle"))
        #expect(try first.says("FarCast changed nothing"))
        #endif
    }

    @Test(
        "an erasing that lost its IDs half way is planned again with no text: the old one stays the only copy, over that plan, while it is carried out, and until it is left",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func onlyCopyOverANewPlan() async throws {
        #if os(macOS)
        let gone = Teardown.idsGone(reason: "its IDs are gone"), gate = Gate(), only = "This may be the only copy left of this text."
        let none = PlanDocument(command: .abandon, instance: Self.shown, digest: "none", project: "", region: "", cluster: "", facts: [.teardown(gone), .erases([.pendingInstall])])
        let bench = Bench(Farcast(plans: [.plays, .answers(.plan(none))], confirms: [.fails(.internal), .waits(gate, .abandoned(AbandonDocument(name: Self.shown, teardown: gone)))]))
        let hosted = try await InstallHosted(bench.model), journey = hosted.journey
        try await hosted.confirm(.remove(Self.shown)) { journey.removesAnyway = true }
        try await hosted.press("Try again")
        var seen = try hosted.seen()
        #expect(bench.model.flow.canConfirm && seen.says(only) && seen.isEnabled(GoogleWords.copyTeardown) == true)
        #expect(seen.isEnabled("Leave anyway") == true && seen.isEnabled("Keep it") == nil && seen.says("This text may be gone once you leave"), "\(seen.labels)")
        // It can be agreed to all the same, once the text has run or is of
        // no use.
        #expect(seen.isEnabled("Remove it") == false && seen.isEnabled(Self.neverPasted) == true && seen.says("This Mac erases"))
        try await hosted.press(Self.neverPasted)
        #expect(try hosted.isEnabled("Remove it"))
        journey.act()
        #expect(journey.isErasing && journey.isLastCopyErasing && journey.whileErasing.contains("it may have the only copy left"))
        #expect(try hosted.says(only) && hosted.isEnabled("Read it…"))
        gate.open()
        try await hosted.settle()
        seen = try hosted.seen()
        #expect(bench.model.flow.screen == .removed(.abandon) && seen.isEnabled(GoogleWords.copyTeardown) == true, "\(seen.labels)")
        #expect(bench.model.flow.onlyCopy != nil && seen.isEnabled("Leave anyway") == true)
        try await hosted.press("Leave anyway")
        #expect(bench.model.flow.screen == .start && bench.model.flow.lastTeardown == nil && bench.model.flow.onlyCopy == nil)
        #endif
    }

    @Test(
        "while another farcast is at work the only copy of a teardown is kept and not shown, the page says so, and it is back once that one is done",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac), arguments: InstallWalkTests.sizes
    )
    func onlyCopyKeptBack(_ size: CGSize) async throws {
        #if os(macOS)
        func held(busy: Bool) -> InstallListing { InstallListing(pending: [PendingInstall(name: Self.shown, kind: .install, state: .setupShown, busy: busy)]) }
        let bench = Bench(Farcast(plans: [.plays, .finds(.runInProgress, held(busy: true))], confirms: [.fails(.internal)]))
        let hosted = try await InstallHosted(bench.model, size: size), journey = hosted.journey
        try await hosted.confirm(.remove(Self.shown)) { journey.removesAnyway = true }
        #expect(journey.keptBack == nil && journey.isLastCopy)
        try await hosted.press("Try again")
        let kept = try #require(journey.keptBack)
        var seen = try hosted.seen()
        #expect(bench.model.flow.isAnotherAtWork && seen.says(kept) && kept.contains("shows it again once the other farcast is done"), "\(seen.said)")
        #expect(seen.isEnabled(GoogleWords.copyTeardown) == nil && !seen.says("gone once you leave"), "it may not be pasted now")
        #expect(seen.isEnabled("Leave anyway") == true && seen.isEnabled("Back to the start") == nil && seen.isEnabled("Look again") == true, "\(seen.labels)")
        #expect((journey.overflow[.removal] ?? 0) <= 0, "its words are cut off")
        bench.farcast.lists(held(busy: false), after: .listing)
        try await hosted.press("Look again")
        seen = try hosted.seen()
        #expect(journey.keptBack == nil && seen.isEnabled(GoogleWords.copyTeardown) == true && journey.teardownBlock != nil, "\(seen.labels)")
        #endif
    }

    @Test(
        "the operator's word that the teardown ran stands for as long as that text does, over a new plan too, and for no other text",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac), arguments: [false, true]
    )
    func seenOnce(isNewer: Bool) async throws {
        #if os(macOS)
        let teardown = isNewer ? Teardown.block(text: "a newer teardown", sha256: "newer") : .idsGone(reason: "its IDs are gone")
        let next = PlanDocument(command: .abandon, instance: Self.shown, digest: "next", project: "", region: "", cluster: "", facts: [.teardown(teardown), .erases([.pendingInstall])])
        let bench = Bench(Farcast(plans: [.plays, .answers(.plan(next))], confirms: [.fails(.internal)]))
        let hosted = try await InstallHosted(bench.model), journey = hosted.journey
        try await hosted.confirm(.remove(Self.shown)) { journey.removesAnyway = true }
        try await hosted.tick()
        #expect(bench.model.flow.teardownSeen && bench.model.flow.onlyCopy == nil)
        try await hosted.press("Try again")
        let seen = try hosted.seen()
        #expect(bench.model.flow.canConfirm && seen.ticks == [!isNewer] && seen.isEnabled("Remove it") == !isNewer, "\(seen.labels)")
        #expect(bench.model.flow.onlyCopy == nil && !seen.says("Google still keeps the setup") && seen.isEnabled("Leave anyway") == nil, "\(seen.said)")
        // It is of this removal alone.
        bench.model.send(.home)
        #expect(!bench.model.flow.teardownSeen)
        #endif
    }

    @Test("a teardown kept over a plan that changed is said to be from before, until farcast has a newer one", .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac))
    func olderTeardown() async throws {
        #if os(macOS)
        let gone = Teardown.idsGone(reason: "its IDs are gone")
        let none = PlanDocument(command: .abandon, instance: Self.shown, digest: "none", project: "", region: "", cluster: "", facts: [.teardown(gone)])
        let bench = Bench(Farcast(
            plans: [.plays, .answers(.plan(none))],
            confirms: [.fails(.planChanged), .answers(.abandoned(AbandonDocument(name: Self.shown, teardown: gone)))]
        ))
        let hosted = try await InstallHosted(bench.model)
        try await hosted.ask(.remove(Self.shown))
        #expect(try !hosted.says(InstallJourney.olderTeardown), "it is the plan's own")
        bench.giveWord()
        hosted.journey.act()
        try await hosted.settle()
        var seen = try hosted.seen()
        // The next plan has none, and the one text there is stays, to be used
        // and seen to end before anything is erased.
        #expect(seen.says(InstallJourney.olderTeardown) && seen.isEnabled(GoogleWords.copyTeardown) == true && seen.ticks == [false])
        #expect(seen.says(InstallWords.planChanged) && seen.isEnabled("Remove it") == false)
        try await hosted.tick()
        try await hosted.press("Remove it")
        seen = try hosted.seen()
        #expect(bench.model.flow.screen == .removed(.abandon) && seen.says(InstallJourney.olderTeardown), "\(seen.labels)")

        // farcast has a newer one: nothing is said of the old.
        let renewed = Bench(Farcast(confirms: [.fails(.planChanged)]))
        let other = try await InstallHosted(renewed.model)
        try await other.confirm(.remove(Self.shown)) { renewed.giveWord() }
        #expect(try other.says(InstallWords.planChanged) && !other.says(InstallJourney.olderTeardown))
        #endif
    }

    @Test("a phone, too, says what is left in Google when the teardown is passed over", .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac))
    func passedOverOnAPhone() async throws {
        #if os(macOS)
        for (name, way) in [(Self.shown, Self.neverPasted), ("velvet-canyon", "The teardown cannot run any more")] {
            let bench = Bench()
            let hosted = try await InstallHosted(bench.model, size: InstallHosted.sizes[3])
            try await hosted.ask(.remove(name))
            #expect(try !hosted.says("left in Google"), "\(name)")
            try await hosted.press(way)
            #expect(try hosted.says("left in Google"), "\(name)")
        }
        #endif
    }

    @Test("a release's teardown names its project once the plan is done, and nothing is left to do once it is seen to end complete")
    func afterRelease() async throws {
        let bench = Bench(), journey = bench.journey
        try await bench.ask(Self.release)
        #expect(journey.help(.removal).text.contains { $0.contains("one more paste at Google") })
        let project = try #require(bench.model.flow.plan?.project)
        bench.giveWord()
        journey.act()
        try await bench.settle()
        #expect(journey.about(.removal) == "One paste is left, and only you can do it.")
        journey.at = 3
        guard case .terminal(let terminal)? = journey.help(.removal).drawing else {
            Issue.record("the question is not drawn")
            return
        }
        #expect(terminal.lines.contains { $0.says.contains(project) })
        bench.model.edit { $0.teardownSeen = true }
        #expect(journey.about(.removal) == "Nothing is left for you to do.")
    }

    @Test("what a release leaves elsewhere is said, for only its result says it: other devices, a keeper here, Google's logs, an account of the reader's")
    func stays() async throws {
        func said(_ change: (inout ReleaseDocument) -> Void) async throws -> [String] {
            var document = ReleaseDocument(name: Self.made, project: "p", origin: .setup, teardown: .init(text: "t", sha256: "s"))
            change(&document)
            let bench = Bench(Farcast(confirms: [.answers(.released(document))]))
            try await bench.ask(Self.release)
            bench.giveWord()
            bench.journey.act()
            try await bench.settle()
            #expect(bench.model.flow.screen == .removed(Self.release))
            bench.journey.explain("stays", on: .removal, opens: false)
            #expect(bench.journey.stays.isEmpty || bench.journey.help(.removal).text == bench.journey.stays)
            return bench.journey.stays
        }
        let here = InstallWords.here("This Mac")
        #expect(try await said { _ in }.isEmpty)
        #expect(try await said { $0.deletedObjects = 2; $0.keepersElsewhere = ["phone", "old-mini"] } == [
            "2 stored objects were deleted with it, for good.", "phone and old-mini still hold its keys: a release cannot reach another device.",
        ])
        #expect(try await said { $0.keeper = .init(isWiped: false, reason: "It is another instance's.") } == ["\(here)'s keeper still holds its keys. It is another instance's."])
        #expect(try await said { $0.keeper = .init(isWiped: true) }.isEmpty)
        #expect(try await said { $0.logs = .init(auditUntil: "2027-12-17", systemUntil: nil, metricsUntil: "2028-11-12", mayHoldAppOutput: true) } == [
            "Google keeps what it logged and measured, and nothing here can remove that: the changes to its cluster until 2027-12-17 and its measurements until 2028-11-12.",
            "What your applications printed may be in those logs.",
        ])
        #expect(try await said { $0.readerCommands = ["one", "two"] }.first?.hasSuffix("in Cloud Shell: one; two") == true)
        #expect(try await said { $0.readerUnprintable = "why" }.first?.hasSuffix("how to delete it: why") == true)
    }

    @Test("files that a removal could not take off this Mac are said, and it is not called gone", arguments: InstallLeftover.allCases)
    func filesLeft(_ leftover: InstallLeftover) async throws {
        let word = switch leftover { case .keysAndEntry: "keys_and_entry"; case .entry: "entry"; case .record: "record"; case .other: "later" }
        let bench = Bench(Farcast(says: [.warned(.filesLeft, left: word)]))
        try await bench.ask(Self.release)
        bench.giveWord()
        bench.journey.act()
        try await bench.settle()
        #expect(bench.model.flow.screen == .removed(Self.release))
        let journey = bench.journey, words = InstallWords.left(leftover)
        #expect(journey.removalTitle == "Not all of \(Self.made) is removed")
        // One paste is left first, and what stays here is said beside it.
        #expect(journey.removalAbout == "One paste is left, and only you can do it.")
        #expect(journey.help(.removal).notice?.text == words && words.hasSuffix("The start still shows it: remove it there once more."))
        #expect(words.contains("keys are erased") == [.entry, .record].contains(leftover))
        bench.model.edit { $0.teardownSeen = true }
        #expect(journey.removalAbout == "Some of it is still on this \(InstallWords.device).")
    }

    @Test("with no teardown to paste there is nothing to tick, and the reason is said", .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac))
    func neverShown() async throws {
        #if os(macOS)
        let bench = Bench()
        let hosted = try await InstallHosted(bench.model)
        try await hosted.ask(.remove("copper-kettle"))
        var seen = try hosted.seen()
        #expect(seen.ticks.isEmpty && seen.isEnabled(GoogleWords.copyTeardown) == nil && seen.isEnabled("Remove it") == true)
        #expect(seen.says("The setup was never shown, so nothing of it is in Google."), "nobody is told why there is none")
        try await hosted.press("Remove it")
        #expect(bench.model.flow.screen == .removed(.abandon))
        seen = try hosted.seen()
        #expect(seen.says("There is no teardown to paste.") && seen.says("The setup was never shown, so nothing of it is in Google."))
        #expect(seen.isEnabled("Done") == true && seen.isEnabled("Leave anyway") == nil && !seen.says("a workload identity pool"))
        #endif
    }

    @Test(
        "with the IDs gone from this Mac, the asking and the finished screen both say unasked what Google may still hold, and open where it is removed",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func idsGone() async throws {
        #if os(macOS)
        let bench = Bench()
        // A phone, whose help is behind the (?).
        let hosted = try await InstallHosted(bench.model, size: InstallHosted.sizes[3])
        try await hosted.ask(.remove("lost-button"))
        for screen in [InstallScreen.abandon, .removed(.abandon)] {
            #expect(bench.model.flow.screen == screen)
            let seen = try hosted.seen()
            #expect(seen.says("what it made is still in Google. Only you can remove it.") && !seen.says("Nothing is left for you to do."), "\(screen)")
            #expect(seen.says("a workload identity pool, its two providers and three service accounts"), "\(screen)")
            #expect(seen.says("linked to your billing: shut it down"), "\(screen)")
            #expect(seen.ticks.isEmpty && seen.isEnabled(GoogleWords.copyTeardown) == nil, "\(screen)")
            try await hosted.press("Explain this step")
            #expect(try hosted.says("IDs are gone from this Mac, so no teardown can be written."), "\(screen)")
            try await hosted.press(InstallWords.open(.projects))
            hosted.journey.isHelpOpen = false
            try await hosted.press(screen == .abandon ? "Remove it" : "Done")
        }
        #expect(bench.opened == [.projects, .projects] && bench.confirms.count == 1 && bench.model.flow.screen == .start)
        #endif
    }

    // MARK: - A FarCast that was made

    @Test(
        "a release takes the instance's exact name, says what is deleted for good, offers no teardown to paste before it, and shows it after",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func release() async throws {
        #if os(macOS)
        let bench = Bench()
        // The least room it has beside its help, with nothing to scroll.
        let hosted = try await InstallHosted(bench.model, size: InstallHosted.sizes[1])
        try await hosted.askForName(Self.made)
        let plan = try #require(bench.model.flow.plan)
        var seen = try hosted.seen()
        for said in [
            "It deletes this FarCast at Google, which ends its billing. It cannot be undone.",
            "Its image registry, builds included", "What its applications keep in the cluster", "Its storage holds nothing.",
            "The cluster farcast-\(Self.made) is deleted, with everything that runs in it.", "The instance's encrypted storage is deleted.",
            "The storage keys on this \(InstallWords.device)",
        ] {
            #expect(seen.says(said), "\(said)")
        }
        // The storage holds nothing, so nothing in it is lost.
        #expect(!seen.says("Everything in its encrypted storage"))
        // VoiceOver reads what the page says, and then one list at a time.
        let order = ["ends its billing", "Nobody can read again", "What its applications keep", "Its image registry", "Deleted at Google"]
            .map { said in seen.said.firstIndex { $0.contains(said) } ?? -1 }
        #expect(order.first != -1 && order == order.sorted(), "\(seen.said)")
        // Pasted first, the teardown takes away the access a release needs.
        #expect(!seen.labels.contains { $0.localizedCaseInsensitiveContains("teardown") || $0.hasPrefix("Open") || $0.hasPrefix("Step") }, "\(seen.labels)")
        #expect(seen.ticks.isEmpty)
        #expect(try hosted.frame("Its name").maxY < hosted.frame("Not now").minY && !hosted.canScroll)

        // The keyboard is in the field already.
        try hosted.type(String(Self.made.dropLast()))
        #expect(bench.model.flow.retypedName == String(Self.made.dropLast()))
        seen = try hosted.seen()
        #expect(seen.isEnabled("Remove it") == false && !seen.says("That is not its name."), "it is right so far")
        for wrong in ["", "Steady-anchor", "steady-anchor ", "steady-anchor2", Self.shown] {
            bench.model.edit { $0.retypedName = wrong }
            seen = try hosted.seen()
            #expect(seen.isEnabled("Remove it") == false && seen.says("That is not its name.") == !wrong.isEmpty, "'\(wrong)'")
        }
        bench.model.edit { $0.retypedName = Self.made }
        seen = try hosted.seen()
        #expect(seen.isEnabled("Remove it") == true && seen.says("That is its name."))
        #expect(bench.confirms.isEmpty, "the name alone deleted it")
        try await hosted.press("Remove it")
        #expect(bench.confirms == [.confirm(Self.release, name: Self.made, digest: plan.digest)])

        #expect(bench.model.flow.screen == .removed(Self.release))
        seen = try hosted.seen()
        #expect(seen.says("\(Self.made) is removed") && seen.says("One paste is left, and only you can do it."))
        #expect(seen.says("Google still keeps the setup. This text is gone once you leave"))
        #expect(seen.isEnabled("Done") == false && seen.isEnabled("Leave anyway") == true)
        try await hosted.press(GoogleWords.copyTeardown)
        // The text is the result's, which is the one copy of it there is,
        // and the one whose hash the plan stated.
        let block = try #require(bench.model.flow.released?.teardown)
        #expect(bench.copied == [block.text] && plan.teardown == .hashOnly(sha256: block.sha256))
        #endif
    }

    /// A release's plan with a keeper here or not, and other devices that
    /// keep the keys.
    private static func plan(_ data: StoredData, _ keeper: KeeperHere, _ elsewhere: [KeeperDevice] = [], erases: [EraseItem]) -> PlanDocument {
        PlanDocument(
            command: release, instance: made, digest: "d", project: "p", region: "r", cluster: "farcast-\(made)",
            facts: [
                .cloud(service: "container", action: "delete_cluster", target: "farcast-\(made)"),
                .cloud(service: "artifactregistry", action: "delete_repository", target: "farcast-\(made)"),
                .storedData(bucket: "", data), .keepers(here: keeper, elsewhere: elsewhere), .erases(erases), .teardown(.hashOnly(sha256: "ab"), origin: .given),
            ]
        )
    }

    @Test("what to look for before a release erases the keys, and who keeps them all the same, is said where there is any of it, and nothing where there is none")
    func first() {
        let keys: [EraseItem] = [.storageKeys, .instanceRecord], look = "for a bucket named farcast-\(Self.made)-*."
        func said(_ data: StoredData, _ keeper: KeeperHere = .none, _ elsewhere: [KeeperDevice] = [], erases: [EraseItem] = keys) -> [String] {
            PlanWords.first(Self.plan(data, keeper, elsewhere, erases: erases))
        }
        for data in StoredData.allCases {
            #expect(said(data).filter { $0.contains(look) }.count == (data == .noBucket ? 1 : 0), "\(data)")
        }
        // With no keys to erase there is nothing to look for first.
        #expect(said(.noBucket, erases: [.instanceRecord]).isEmpty)
        #expect(said(.empty, .keep).count == 1 && said(.empty, .untouched).count == 1)
        // A keeper that is wiped is among what is erased.
        #expect(said(.empty, .wipe, erases: keys + [.keeperBundle]).isEmpty && said(.empty, .wipe).count == 1)
        #expect(said(.empty, .none, [KeeperDevice(device: "phone")]) == ["phone holds the instance's keys too, and keeps them: a release cannot reach another device."])
        #expect(said(.noBucket, .keep, [KeeperDevice(device: "phone")]).count == 3)
    }

    @Test("a release that keeps the data is not said to take it: it stops where the storage holds some, and is said to", arguments: StoredData.allCases.filter { $0 != .holdsData })
    func keepsTheData(_ data: StoredData) async throws {
        let plan = Self.plan(data, .none, erases: [.readerKeys, .writerKeys, .instanceRecord])
        let bench = Bench(Farcast(plans: [.answers(.plan(plan))])), journey = bench.journey
        try await bench.ask(Self.release)
        let said = journey.help(.removal).text
        #expect(said.first == "The cluster and everything on it. Nobody can get any of it back.", "\(said)")
        // Where there is no storage to be found, there is none to look into.
        #expect(said.contains(InstallJourney.stopsAtData) == ![.noBucket, .gone].contains(data), "\(said)")
        #expect(!said.contains { $0.contains("stored") } && !plan.losses.map(PlanWords.lost).contains { $0.contains("encrypted storage") }, "\(said)")
    }

    @Test(
        "a release of a FarCast whose storage cannot be found names the bucket to look for, and who keeps the keys, on the page and before the name is typed",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac), arguments: [1, 3]
    )
    func firstOnThePage(_ size: Int) async throws {
        #if os(macOS)
        let plan = Self.plan(.noBucket, .keep, [KeeperDevice(device: "phone")], erases: [.readerKeys, .writerKeys, .storageKeys, .instanceRecord])
        let bench = Bench(Farcast(plans: [.answers(.plan(plan))]))
        let hosted = try await InstallHosted(bench.model, size: InstallHosted.sizes[size])
        try await hosted.ask(.release(Self.made))
        let seen = try hosted.seen()
        let order = [
            "Nobody can read again", "Before you remove it", "a bucket named farcast-\(Self.made)-*", "keeper keeps the instance's keys", "phone holds the instance's keys too",
            "Type \(Self.made) to remove it",
        ].map { said in seen.said.firstIndex { $0.contains(said) } ?? -1 }
        #expect(!order.contains(-1) && order == order.sorted(), "\(seen.said)")
        #expect(seen.isEnabled("Remove it") == false && bench.confirms.isEmpty)
        // More than either window has room for: the field for the name is
        // reached all the same, and the help beside it is whole.
        #expect(hosted.canScroll)
        if size == 1 { #expect((hosted.journey.overflow[.removal] ?? 0) <= 0, "its words are cut off") }
        #endif
    }

    @Test("a release that failed before it began says that all of it is there and bills, and is looked at again before it takes the name anew")
    func releaseFailed() async throws {
        let bench = Bench(Farcast(confirms: [.fails(.internal)])), journey = bench.journey
        try await bench.ask(.release(Self.made))
        bench.model.edit { $0.retypedName = Self.made }
        journey.act()
        try await bench.settle()
        let notice = try #require(journey.help(.removal).notice?.text)
        #expect(notice.contains(Farcast.message(.internal)) && notice.contains("Nothing was deleted: it is still there, and bills."), "\(notice)")
        // It was planned again by itself, and the name is spent with the plan
        // that it was typed for.
        #expect(bench.asked.suffix(2) == [.listing, .plan(Self.release, name: Self.made)] && bench.confirms.count == 1)
        #expect(bench.model.flow.retypedName.isEmpty)
        #expect(journey.actName == "Remove it" && !journey.canAct && journey.removalHint?.text == "Type its name to remove it")
        journey.act()
        try await bench.settle()
        #expect(bench.confirms.count == 1, "the name was not typed again")
        bench.giveWord()
        journey.act()
        try await bench.settle()
        #expect(bench.confirms.count == 2 && bench.model.flow.screen == .removed(Self.release))
    }

    @Test(
        "a release that would delete another install's cluster says so first of all and over the box for the name, and calls that cluster this one's nowhere",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac), arguments: InstallWalkTests.sizes
    )
    func anothersCluster(_ size: CGSize) async throws {
        #if os(macOS)
        // farcast says so as the release is agreed to, and all is there yet.
        let bench = Bench(Farcast(listing: InstallListing(instances: [InstanceListing(name: Self.made, status: .running)]), confirms: [.fails(.clusterForeign)]))
        let hosted = try await InstallHosted(bench.model, size: size), journey = hosted.journey
        try await hosted.ask(.release(Self.made))
        #expect(try journey.warnsOfAnothers == nil && !hosted.says(InstallWords.deletesAnothers))
        #expect(journey.about(.removal) == "It deletes this FarCast at Google, which ends its billing. It cannot be undone.")
        bench.giveWord()
        try await hosted.settle()
        try await hosted.press("Remove it")
        #expect(bench.model.flow.screen == .release && bench.model.flow.isPlanOpen)
        #expect(journey.about(.removal) == "The cluster it deletes at Google is another FarCast install's, and so is its bill. It cannot be undone.")
        let seen = try hosted.seen()
        let order = [InstallWords.deletesAnothers, "Type \(Self.made) to remove it"].map { said in seen.said.firstIndex { $0.contains(said) } ?? -1 }
        #expect(!order.contains(-1) && order == order.sorted(), "\(seen.said)")
        #expect(seen.says("the other install's applications keep in the cluster"), "\(seen.said)")
        #expect(!seen.says("this FarCast at Google") && !seen.says("ends its billing") && !seen.says("What its applications keep in the cluster"), "\(seen.said)")
        #expect(journey.help(.removal).text.first == "The other install's cluster, with everything on it. Nobody can get any of it back.")
        #expect(journey.help(.removal).notice?.text.hasSuffix("Nothing was deleted: the other install's cluster is still there.") == true)
        // In a lower window it scrolls, as after any failure.
        if size == InstallHosted.sizes[0] { #expect((journey.overflow[.removal] ?? 0) <= 0, "its words are cut off") }
        #expect(seen.isEnabled("Not now") == true && seen.isEnabled("Remove it") == false)
        #endif
    }

    @Test("once such a release has begun nobody says that the other install's cluster still stands, nor that leaving keeps it", arguments: [
        InstallRemovalTests.Farcast.Turn.plays, .fails(.timeout), .blocked(.bucketHoldsData),
    ])
    func anothersBegun(_ next: Farcast.Turn) async throws {
        let going = InstallListing(instances: [InstanceListing(name: Self.made, status: .deleting)])
        let bench = Bench(Farcast(
            listing: InstallListing(instances: [InstanceListing(name: Self.made, status: .running)]),
            plans: [.plays, .plays, next], confirms: [.fails(.clusterForeign), .finds(.bucketHoldsData, going)]
        )), journey = bench.journey
        try await bench.ask(Self.release)
        for _ in 0..<2 {
            bench.giveWord()
            journey.act()
            try await bench.settle()
        }
        #expect(bench.confirms.count == 2 && bench.model.flow.screen == .release && journey.deletesAnothers && bench.model.flow.standing?.isBeingReleased == true)
        #expect(journey.warnsOfAnothers == InstallWords.mayHaveDeletedAnothers)
        let help = journey.help(.removal), hasData = bench.model.flow.foundData != nil
        if case .blocked = next { #expect(hasData) } else { #expect(!hasData) }
        let page = ([journey.about(.removal), help.notice?.text, journey.warnsOfAnothers].compactMap(\.self) + help.text + journey.foundData).joined(separator: "\n")
        for said in ["and bills", "so is its bill", "Leave here to keep it", "belongs to another", "is still there."] { #expect(!page.contains(said), "\(said): \(page)") }
        #expect(journey.about(.removal).contains("was another") && ["may be gone already", "If it is still there"].contains(where: journey.about(.removal).contains), "\(page)")
        // After a sentence about the other's cluster the box names the data.
        if hasData { #expect(journey.foundData.first == journey.warnsOfAnothers && journey.foundData[1].hasPrefix("The data is what your applications stored.")) }
        // What is left on the start says it so too.
        bench.model.send(.home)
        try await bench.settle()
        let entry = try #require(journey.entry)
        #expect(entry.short == "The cluster there was another install's" && entry.standing == InstallWords.removingAnothers)
        #expect(entry.standing.contains("may be gone already") && !entry.standing.contains("belongs to"))
    }

    @Test("a release whose plan deletes a cluster is warned of, though the last listing says that none was asked for")
    func anothersAskedMeanwhile() async throws {
        let handOff = InstallListing(instances: [InstanceListing(
            name: Self.made, status: .provisioning, missing: ["cluster"],
            identity: InstanceIdentity(readerRoute: .certificate, writerRoute: .certificate, roles: [.reader, .writer], anchor: .ok), clusterAsked: false
        )])
        let bench = Bench(Farcast(listing: handOff, plans: [.fails(.clusterForeign)])), journey = bench.journey
        try await bench.ask(.goOn(Self.made))
        #expect(bench.model.flow.anothers == [Self.made] && !bench.model.flow.wouldDeleteAnothers)
        // A terminal has gone on with it since, and this plan deletes one.
        try await bench.ask(Self.release)
        #expect(bench.model.flow.plan?.deletesAtTheProvider == true && bench.model.flow.standing?.isHandOff == true)
        #expect(journey.warnsOfAnothers == InstallWords.deletesAnothers && journey.about(.removal).contains("another FarCast install's"))
        #expect(!journey.about(.removal).contains("ends its billing"))
    }

    @Test("once farcast has said that the other install's cluster is deleted, what is left is this FarCast's own, and is to be removed")
    func anothersDeleted() async throws {
        let going = InstallListing(instances: [InstanceListing(name: Self.made, status: .deleting)])
        let bench = Bench(Farcast(
            listing: InstallListing(instances: [InstanceListing(name: Self.made, status: .running)]),
            confirms: [.fails(.clusterForeign), .finds(.forbidden, going)], says: [.began(.clusterDelete), .ended(.clusterDelete)]
        )), journey = bench.journey
        try await bench.ask(Self.release)
        bench.giveWord()
        journey.act()
        try await bench.settle()
        #expect(journey.deletesAnothers, "it was told so after that step")
        bench.giveWord()
        journey.act()
        try await bench.settle()
        #expect(bench.confirms.count == 2 && bench.model.flow.standing?.isBeingReleased == true)
        #expect(!journey.deletesAnothers && journey.warnsOfAnothers == nil && !journey.about(.removal).contains("another"))
        bench.model.send(.home)
        try await bench.settle()
        let entry = try #require(journey.entry)
        #expect(entry.resume == .finishRelease && !entry.standing.contains("another") && entry.short.contains("may bill"), "\(entry.short)")
    }

    @Test(
        "a FarCast whose storage holds data says so, what that means and what was deleted by then, and is removed with it only after a second plan and the name typed again",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac), arguments: [
            (InstallCourse.dataStored, false, "Its storage holds data. Nothing is deleted yet."),
            (.dataUncounted, false, "Nothing was deleted before that."),
            (.dataFoundLate, true, "Its cluster and its image registry may be gone already. Its storage is not."),
        ]
    )
    func dataFound(_ course: InstallCourse, begun: Bool, _ then: String) async throws {
        #if os(macOS)
        let deletes = PlanCommand.release(deletesData: true), isRefused = course != .dataStored
        let bench = Bench(Farcast(course)), offer = "Delete its data too…"
        let hosted = try await InstallHosted(bench.model, size: InstallHosted.sizes[1]), journey = hosted.journey
        try await hosted.ask(.release(Self.made))
        if isRefused {
            #expect(try hosted.seen().isEnabled(offer) == nil, "nobody has found any yet")
            bench.giveWord()
            try await hosted.settle()
            try await hosted.press("Remove it")
        }
        var seen = try hosted.seen()
        #expect(seen.says("Its storage holds data") && seen.says("that cannot be undone: nobody can read it again.") && seen.says(then), "\(seen.said)")
        #expect(seen.says("FarCast found it only after you said yes.") == isRefused)
        #expect(seen.says("so it cannot say here whether the data is still there") == (course == .dataUncounted))
        #expect(journey.about(.removal) == (begun ? "Its removal began, and its storage still holds data." : "Its storage holds data. Nothing is deleted yet."))
        #expect(journey.help(.removal).title == "Keep it, or delete it" && seen.says("farcast storage cp"))
        #expect(seen.isEnabled(offer) == true && !bench.asked.contains(.plan(deletes, name: Self.made)))
        #expect((journey.overflow[.removal] ?? 0) <= 0, "its words are cut off")

        // It asks for a plan, and deletes nothing.
        let before = bench.confirms.count
        try await hosted.press(offer)
        #expect(bench.asked.last == .plan(deletes, name: Self.made) && bench.confirms.count == before)
        seen = try hosted.seen()
        #expect(seen.says("It deletes this FarCast at Google, and everything it stored, which ends its billing. It cannot be undone."))
        #expect(seen.says("Type steady-anchor to remove it and everything it stored") && seen.isEnabled(offer) == nil)
        #expect(seen.says(course == .dataUncounted ? "Whatever its encrypted storage holds" : "Everything in its encrypted storage"), "\(seen.said)")
        #expect(seen.says("The cluster, everything on it and everything it stored. Nobody can get any of it back.") && !seen.says(InstallJourney.stopsAtData))
        #expect(bench.model.flow.retypedName.isEmpty && seen.isEnabled("Remove it") == false)
        #expect(journey.removalHint?.text == "Type its name to remove it and what it stored")
        bench.giveWord()
        try await hosted.settle()
        let digest = try #require(bench.model.flow.plan?.digest)
        try await hosted.press("Remove it")
        #expect(bench.confirms.last == .confirm(deletes, name: Self.made, digest: digest) && bench.model.flow.screen == .removed(deletes))
        #expect(journey.stays.contains("12 stored objects were deleted with it, for good."))
        #endif
    }

    @Test("a FarCast that is not here any more is not said to be there and bill, and leads back to the start", .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac))
    func releasedMeanwhile() async throws {
        #if os(macOS)
        let bench = Bench(Farcast(listing: InstallListing(instances: [InstanceListing(name: Self.made, status: .running)]), plans: [.fails(.notFound)]))
        bench.farcast.lists(InstallListing(), after: .plan(Self.release, name: Self.made))
        let hosted = try await InstallHosted(bench.model), journey = hosted.journey
        try await hosted.ask(.release(Self.made))
        #expect(bench.asked.suffix(2) == [.plan(Self.release, name: Self.made), .listing])
        let seen = try hosted.seen()
        #expect(journey.isGone && seen.says(Farcast.message(.notFound)) && seen.says("This Mac holds no such FarCast any more.") && seen.says("It is not here any more"))
        #expect(!seen.says("bill") && !seen.says("Try again") && !seen.says("when this is done"), "\(seen.said)")
        #expect((journey.overflow[.removal] ?? 0) <= 0, "its words are cut off")
        #expect(Set(seen.labels).subtracting(["Explain this step"]) == ["Back to the start"])
        try await hosted.press("Back to the start")
        // With nothing left here, that is a new install's first step.
        #expect(!journey.isRemoving && journey.step == .welcome && bench.model.flow.name == nil)
        #endif
    }

    @Test(
        "a removal that is done, and whose answer never came, says so: an abandon's teardown is still here, and a release's is lost and what it left is to be looked for",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac), arguments: [(PlanCommand.abandon, false), (release, false), (release, true)]
    )
    func unheard(_ command: PlanCommand, isUnread: Bool) async throws {
        #if os(macOS)
        // The app could not read what came of it, where something did.
        let came = isUnread ? UnreadAnswer(Data("{\"teardown\":{\"block\":\"set -eu\\nPRO".utf8)) : nil
        let bench = Bench(Farcast(confirms: [.unheard(came)]))
        let hosted = try await InstallHosted(bench.model), journey = hosted.journey
        try await hosted.confirm(command.isRelease ? .release(Self.made) : .remove(Self.shown)) { bench.giveWord() }
        let seen = try hosted.seen(), flow = bench.model.flow
        #expect(flow.screen == .removed(command) && seen.says(Farcast.message(.answerUnread)))
        #expect((journey.overflow[.removal] ?? 0) <= 0, "its words are cut off")
        #expect(!seen.says("It may still be there") && seen.isEnabled("Try again") == nil && seen.isEnabled("Done") == true)
        let help = journey.help(.removal)
        if command.isRelease {
            #expect(journey.isSetupLost && journey.about(.removal) == "What its setup made is still in Google. Only you can remove it.")
            // A phone has the notice alone on the screen.
            #expect(help.title == "Look in Google yourself" && help.address == .projects && help.notice?.text.hasPrefix("What its setup made is still there.") == true)
            #expect(seen.says(isUnread ? InstallJourney.unreadTeardown : InstallJourney.unheardTeardown), "\(seen.said)")
            #expect(seen.says("remove a workload identity pool, its two providers and three service accounts"), "\(seen.said)")
            #expect((seen.isEnabled(InstallReadingPane.copyAnswer) != nil) == isUnread && seen.says("What farcast said is gone once you leave") == isUnread)
            if let came {
                try await hosted.press(InstallReadingPane.copyAnswer)
                #expect(bench.copied == [came.text])
                try await hosted.press("Read it…")
                #expect(try hosted.says(came.text) && hosted.says(InstallReadingPane.aboutAnswer))
                try await hosted.press("Close")
            }
        } else {
            // The operator tore it down before, and its text is in reach.
            #expect(!journey.isSetupLost && journey.about(.removal) == "Nothing is left for you to do." && journey.teardownBlock != nil)
        }
        try await hosted.press("Done")
        #expect(bench.model.flow.screen == .start)
        #endif
    }

    @Test("what a release printed that nobody could read is offered on its own page where the look after it fails, and leaving it is said to lose it", .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac))
    func unreadAndUnseen() async throws {
        #if os(macOS)
        let came = try #require(UnreadAnswer(Data("{\"teardown\":{\"block\":\"set -eu\\nPRO".utf8)))
        let bench = Bench(Farcast(plans: [.plays, .fails(.notFound)], confirms: [.unheard(came)])), hosted = try await InstallHosted(bench.model), journey = hosted.journey
        try await hosted.confirm(.release(Self.made)) {
            bench.giveWord()
            bench.farcast.losesLooks()
        }
        let seen = try hosted.seen()
        #expect(bench.model.flow.screen == .release && journey.title(.removal) == "\(Self.made) may be removed")
        #expect(seen.says(RemovalChoices.unreadSaid) && !seen.says("Nothing to remove") && (journey.overflow[.removal] ?? 0) <= 0, "\(seen.said)")
        #expect(seen.isEnabled("Leave anyway") == true && seen.isEnabled("Not now") == nil && seen.isEnabled("Try again") == true)
        try await hosted.press(InstallReadingPane.copyAnswer)
        #expect(bench.copied == [came.text])
        try await hosted.press("Read it…")
        #expect(try hosted.says(came.text))
        try await hosted.press("Close")
        // Another try does not find it, and nobody can look why: then this may
        // be all there is of it.
        try await hosted.press("Try again")
        let again = try hosted.seen()
        #expect(bench.model.flow.plan == nil && again.says(RemovalChoices.unreadSaid) && again.isEnabled("Read it…") == true)
        #expect(!again.says("Nothing to remove") && !again.says("It is not here"), "\(again.said)")
        #endif
    }

    @Test("an install that stopped as it was handed over is removed as a FarCast that has no cluster, and nothing is said to be deleted at Google or to bill")
    func handOff() async throws {
        let bench = Bench(Farcast(plans: [.fails(.installState)], confirms: [.fails(.internal)])), journey = bench.journey
        // Asked for as an install, it says how it is removed, and by what.
        try await bench.ask(.remove("tin-lantern"))
        #expect(journey.isGone && journey.isInstance && journey.title(.removal) == "tin-lantern is a FarCast now")
        #expect(journey.help(.removal).title == "It is removed another way" && journey.help(.removal).text.first?.hasSuffix("so nothing bills.") == true)
        #expect(journey.leaveName == "Back to the start" && journey.actName == nil && journey.removalHint == nil)
        journey.leave()
        try await bench.settle()
        let entry = try #require(journey.held.first { $0.name == "tin-lantern" })
        journey.pick = .held(entry.id)
        try #require(journey.help(.welcome).acts.first).run()
        try await bench.settle()
        #expect(bench.model.flow.screen == .release && journey.isOnlyHere && journey.about(.removal).hasPrefix("There is no cluster to delete at Google."))
        var said = journey.help(.removal).text.joined(separator: " ")
        #expect(said.contains("Its install stopped before it asked for a cluster, so nothing bills.") && !said.contains("everything on it") && !said.contains("earlier try"), "\(said)")
        bench.model.edit { $0.retypedName = "tin-lantern" }
        journey.act()
        try await bench.settle()
        said = try #require(journey.help(.removal).notice?.text)
        #expect(said.hasSuffix("Its install never asked for a cluster, so nothing bills."), "\(said)")
        journey.act()
        try await bench.settle()
        bench.model.edit { $0.retypedName = "tin-lantern" }
        journey.act()
        try await bench.settle()
        #expect(bench.model.flow.screen == .removed(Self.release) && journey.teardownBlock != nil && !journey.stays.contains { $0.contains("logged") })
    }

    @Test("a release that stopped on a FarCast that runs is never said to bill nothing, whatever stands beside its record", arguments: [
        SectionProblem.Kind.recordUnreadable, .pendingUnrecorded,
    ])
    func stoppedBesideAnEntry(_ kind: SectionProblem.Kind) async throws {
        let name = "paper-boat", bench = Bench(Farcast(.madeElsewhere, confirms: [.fails(.internal)]))
        try await bench.ask(InstallAction.release(name))
        bench.model.edit { $0.retypedName = name }
        let plan = try #require(bench.model.flow.plan), listing = try #require(bench.model.flow.listing)
        var record = try #require(listing.instances.first { $0.name == name }), entry = try #require(listing.pending.first { $0.name == name })
        record.status = .deleting
        entry.problem = SectionProblem(section: .record, kind: kind, message: "its pending.yaml")
        bench.farcast.lists(InstallListing(instances: [record], pending: [entry]), after: .confirm(plan.command, name: name, digest: plan.digest))
        bench.journey.act()
        try await bench.settle()
        let said = try #require(bench.journey.help(.removal).notice?.text)
        #expect(bench.model.flow.screen == .release && said.contains("Its removal began. What is left may still bill") && !said.contains("nothing bills"), "\(said)")
    }

    @Test("while FarCast looks what a removal that failed left, it offers another try and not the removal, and neither can be pressed yet", arguments: [PlanCommand.abandon, release])
    func looking(_ command: PlanCommand) async throws {
        let gate = Gate(), farcast = Farcast(confirms: [.fails(.internal)], looks: gate), bench = Bench(farcast), journey = bench.journey
        try await bench.ask(command)
        bench.giveWord()
        farcast.holdsLooks()
        journey.act()
        try await bench.until { bench.model.flow.isLooking }
        #expect(journey.actName == "Try again" && !journey.canAct && !journey.isActDestructive && !journey.isErasing)
        #expect(journey.removalHint?.text == "Looking what is left of it…" && journey.help(.removal).notice?.text.hasPrefix(Farcast.message(.internal)) == true)
        gate.open()
        try await bench.settle()
        // A release is planned again by itself, and waits for its name.
        #expect(journey.actName == (command.isRelease ? "Remove it" : "Try again") && journey.canAct == !command.isRelease)
    }

    // MARK: - Either

    @Test("a removal whose plan changed did nothing, says so, and takes the operator's word anew", arguments: [PlanCommand.abandon, release])
    func planChanged(_ command: PlanCommand) async throws {
        let bench = Bench(Farcast(confirms: [.fails(.planChanged)])), journey = bench.journey
        try await bench.ask(command)
        bench.giveWord()
        #expect(journey.canAct && journey.isActDestructive)
        journey.act()
        try await bench.settle()
        #expect(bench.confirms.count == 1 && bench.model.flow.plan != nil)
        #expect(journey.help(.removal).notice?.text == InstallWords.planChanged)
        #expect(!bench.model.flow.teardownSeen && bench.model.flow.retypedName.isEmpty)
        #expect(journey.actName == "Remove it" && !journey.canAct)
        bench.giveWord()
        journey.act()
        try await bench.settle()
        #expect(bench.confirms.count == 2 && bench.model.flow.screen == .removed(command))
    }

    @Test("a removal farcast would refuse says why, and can only be looked at again", arguments: [PlanCommand.abandon, release])
    func blocked(_ command: PlanCommand) async throws {
        let bench = Bench(Farcast(plans: [.blocked(.installState)])), journey = bench.journey
        try await bench.ask(command)
        bench.giveWord()
        #expect(journey.help(.removal).notice?.text == Farcast.message(.installState))
        #expect(journey.actName == "Try again" && journey.canAct && !journey.isActDestructive && journey.leaveName != nil)
        journey.act()
        try await bench.settle()
        #expect(bench.confirms.isEmpty && bench.asked.filter { $0 == bench.asked.last }.count == 2, "\(bench.asked)")
        #expect(journey.actName == "Remove it" && journey.help(.removal).notice == nil)
    }

    @Test(
        "while farcast reads what there is to remove, nothing is offered that would do nothing",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac), arguments: [PlanCommand.abandon, release]
    )
    func reading(_ command: PlanCommand) async throws {
        #if os(macOS)
        let bench = Bench(Farcast(plans: [.holds]))
        let hosted = try await InstallHosted(bench.model)
        bench.model.send(command.isRelease ? .release(Self.made) : .remove(Self.shown))
        try await bench.until { if case .plan = bench.asked.last { true } else { false } }
        let seen = try hosted.seen()
        #expect(seen.says("Reading what there is to remove…"))
        #expect(!seen.buttons.contains { ["Keep it", "Not now", "Remove it", "Try again"].contains($0.label) && $0.isEnabled }, "\(seen.buttons)")
        #endif
    }

    @Test("what is being erased is not to be stopped, left or asked for again", arguments: [PlanCommand.abandon, release])
    func erasing(_ command: PlanCommand) async throws {
        let bench = Bench(Farcast(confirms: [.holds])), journey = bench.journey
        try await bench.ask(command)
        bench.giveWord()
        journey.act()
        try await bench.until { bench.confirms.count == 1 }
        let screen = bench.model.flow.screen
        #expect(journey.isErasing && journey.title(.removal) == "Removing \(command.isRelease ? Self.made : Self.shown)")
        #expect(journey.leaveName == nil && journey.actName == nil && journey.removalHint?.isWorking == true)
        journey.leave()
        journey.act()
        for action in [InstallAction.home, .look, .tryAgain, .confirm] { bench.model.send(action) }
        #expect(bench.model.flow.screen == screen && journey.isErasing)
        #expect(bench.confirms.count == 1 && bench.asked.last == bench.confirms.last, "a second run began beside it")
        if command.isRelease { #expect(journey.about(.removal) == "It can take a few minutes, and cannot be stopped once it has begun.") }
    }

    @Test("a release that has nothing to delete at Google does not say that it takes minutes")
    func quickRelease() async throws {
        let bench = Bench(Farcast(confirms: [.holds])), journey = bench.journey
        // A hand-off that stopped: no cluster was ever asked for.
        try await bench.ask(InstallAction.release("tin-lantern"))
        try #require(bench.model.flow.plan?.deletesAtTheProvider == false)
        bench.model.edit { $0.retypedName = "tin-lantern" }
        journey.act()
        try await bench.until { bench.confirms.count == 1 }
        #expect(journey.isErasing && journey.about(.removal) == "It cannot be stopped once it has begun.")
        #expect(journey.removalHint?.text == "Erasing it from this \(InstallWords.device)…")
    }

    @Test(
        "Return keeps it, and never deletes: not with the teardown seen, nor with the whole name typed",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func returnKeeps() async throws {
        #if os(macOS)
        let bench = Bench()
        let hosted = try await InstallHosted(bench.model)
        let before = try #require(bench.model.flow.listing)
        try await hosted.ask(.remove(Self.shown))
        try await hosted.tick()
        #expect(try hosted.isEnabled("Remove it"))
        try hosted.type("\r", code: 36)
        try await hosted.settle()
        #expect(bench.model.flow.screen == .start && bench.model.flow.listing == before)

        try await hosted.ask(.release(Self.made))
        try hosted.type("\r", code: 36)
        try await hosted.settle()
        #expect(bench.model.flow.screen == .start && bench.model.flow.listing == before)

        // Someone typing the name presses Return after it without a thought.
        try await hosted.askForName(Self.made)
        try hosted.type(Self.made)
        #expect(try hosted.isEnabled("Remove it"))
        try hosted.type("\r", code: 36)
        #expect(bench.model.flow.screen == .release)
        try await hosted.press("Not now")
        #expect(bench.model.flow.screen == .start && bench.model.flow.listing == before)
        #expect(bench.confirms.isEmpty)
        #endif
    }

    @Test(
        "however long farcast takes to read what there is, the keyboard is in the field for the name once it is there",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func keyboardAfterReading() async throws {
        #if os(macOS)
        var gates = (0..<40).map { _ in Gate() }
        defer { gates.forEach { $0.open() } }
        let bench = Bench(Farcast(plans: gates.map { .waits($0) }))
        let hosted = try await InstallHosted(bench.model)
        try await hosted.askForName(Self.made) {
            try await bench.until { hosted.journey.isRemoving }
            // Drawn, and there is no field to type in yet.
            #expect(try hosted.seen().says("Reading what there is to remove…"))
            gates.removeFirst().open()
        }
        try hosted.type(Self.made)
        #expect(bench.model.flow.retypedName == Self.made)
        #expect(try hosted.isEnabled("Remove it"))
        #endif
    }

    @Test("the teardown's help names its project and its question, and says that the pool's line and the last one decide")
    func teardownHelp() async throws {
        let bench = Bench(), journey = bench.journey
        try await bench.ask(.abandon)
        let project = try #require(bench.model.flow.plan?.project)
        /// What the help says at `row`, and what its drawing shows.
        func help(at row: Int) throws -> (said: String, drawn: String) {
            journey.at = row
            let help = journey.help(.removal)
            #expect(help.symbol == "\(row).circle")
            guard case .terminal(let terminal) = help.drawing else { return (help.text.joined(separator: " "), "") }
            return (help.text.joined(separator: " "), terminal.lines.map { $0.says + $0.types }.joined(separator: "\n"))
        }
        #expect(try help(at: 1).said.contains("it must be the account that ran the setup"))
        #expect(try help(at: 2).said.contains("It takes out what the setup made, and nothing else."))
        #expect(try help(at: 3).drawn == "\(CloudShellWords.teardownQuestion(.abandon)) (project \(project)) [y/N] y")
        #expect(try help(at: 3).said.contains("press Authorize"))
        let end = try help(at: 4)
        #expect(["“pool: deleted” or “pool: absent”", "“Teardown complete.”", "names no policy, paste the same teardown again."].allSatisfy(end.said.contains))
        #expect(end.drawn == "pool: deleted\nTeardown complete.")
        #expect(LandmarkTerminal.teardownEnd.lines.map(\.isMarked) == [true, true], "both lines decide")
        // A release's asks another question.
        journey.leave()
        try await bench.settle()
        try await bench.ask(Self.release)
        bench.giveWord()
        journey.act()
        try await bench.settle()
        #expect(journey.at == 1, "it begins again")
        #expect(try help(at: 3).drawn.hasPrefix(CloudShellWords.teardownQuestion(Self.release)))
    }

    // MARK: - What cannot be gone on with

    @Test(
        "what cannot be gone on with says why and what to do, and offers nothing farcast would refuse",
        arguments: [
            ("hollow-pine", "FarCast cannot read hollow-pine", ["a workload identity pool, its two providers and three service accounts", "pending/hollow-pine"], true),
            ("torn-page", "FarCast cannot read torn-page", ["a cluster named farcast-torn-page. While it is there, it bills.", "To end the billing"], true),
            ("second-window", "second-window is not an install", ["Leave it as it is."], false),
            ("odd-lamp", "FarCast does not know where odd-lamp stands", ["a farcast from the same release"], false),
            // farcast has commands of its own for the parts that are missing,
            // and for those alone.
            ("amber-mill", "FarCast cannot finish amber-mill here", ["farcast kernel deploy amber-mill", "farcast storage deploy amber-mill", "Or remove it"], false),
            ("silent-harbor", "FarCast cannot finish silent-harbor here", ["Open FarCast where it was installed", "a cluster named farcast-silent-harbor"], true),
        ]
    )
    func explained(name: String, title: String, ways: [String], opensProjects: Bool) async throws {
        let bench = Bench(Farcast(listing: Self.stuck)), journey = bench.journey
        try await bench.begin()
        let entry = try #require(journey.held.first { $0.name == name })
        let isTorn = entry.resume == .explain(.unreadable), canRemove = name == "amber-mill"
        #expect(entry.exit == (canRemove ? .release : nil) && entry.action == "What to do")
        journey.pick = .held(entry.id)
        journey.next()
        try await bench.settle()
        guard case .explain(let reason) = bench.model.flow.screen else {
            Issue.record("it went to \(bench.model.flow.screen)")
            return
        }
        #expect(journey.isRemoving && journey.title(.removal) == title)
        let steps = journey.ways(out: reason).joined(separator: "\n"), help = journey.help(.removal)
        for way in ways { #expect(steps.contains(way), "\(steps)") }
        #expect(!steps.contains("farcast connect") && !steps.contains("farcast reader"), "it names a part that is there")
        #expect(!help.text.isEmpty && help.acts.map(\.title) == (canRemove ? ["Remove it…"] : []) && help.address == (opensProjects ? .projects : nil))
        #expect(help.text.contains("What is there of it bills.") == ["amber-mill", "silent-harbor"].contains(name))
        // farcast's own reason, where it gave one.
        #expect(help.notice?.text == (isTorn ? "The reason: \(Self.unread)" : nil))
        #expect(journey.teardownBlock == nil && journey.leaveName == nil && journey.removalHint == nil)
        #expect(journey.actName == "Back to the start" && journey.canAct && !journey.isActDestructive)
        journey.act()
        try await bench.settle()
        #expect(bench.model.flow.screen == .start)
        #expect(bench.asked.allSatisfy { $0 == .listing }, "\(bench.asked)")
    }

    @Test("on the screen, too, an explanation has every way out and one button", .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac))
    func explainedOnScreen() async throws {
        #if os(macOS)
        let bench = Bench(Farcast(listing: Self.stuck))
        let hosted = try await InstallHosted(bench.model, size: InstallHosted.sizes[3])
        try await hosted.ask(.goOn("torn-page"))
        let seen = try hosted.seen()
        for way in hosted.journey.ways(out: .unreadable) { #expect(seen.says(way), "\(way)") }
        // Unpressed, though a phone has its help behind the (?).
        #expect(seen.says("The reason: \(Self.unread)"))
        #expect(Set(seen.labels) == ["Explain this step", "Back to the start"], "\(seen.labels)")
        try await hosted.press("Explain this step")
        #expect(try hosted.says("It may, and bill, in your Google project."))
        try await hosted.press(InstallWords.open(.projects))
        #expect(bench.opened == [.projects])
        #endif
    }
}

// MARK: - The bench

extension InstallRemovalTests {
    /// Of the fixtures' unfinished installs: one whose setup was shown and
    /// may never have been pasted, and a FarCast with all of its parts.
    nonisolated static let shown = "misty-garden", made = "steady-anchor"
    /// The release an instance is first asked for: one that keeps its data.
    nonisolated static let release = PlanCommand.release(deletesData: false)
    nonisolated static let neverPasted = "I never pasted the setup, or it made nothing"

    /// One of each thing the wizard cannot go on with.
    nonisolated static let unread = "it could not be read"
    nonisolated static let stuck: InstallListing = {
        let unreadable = SectionProblem(section: .record, kind: .recordUnreadable, message: unread), missing = ["technocore", "keyholder"]
        return InstallListing(
            instances: [
                InstanceListing(name: "torn-page", problem: unreadable),
                InstanceListing(name: "amber-mill", status: .running, missing: missing, identity: InstanceIdentity(
                    readerRoute: .uploadedKey, writerRoute: .googleMadeKey, roles: [.reader, .writer], anchor: .noAnchor
                )),
                InstanceListing(name: "silent-harbor", status: .running, missing: missing, identity: InstanceIdentity(
                    readerRoute: .certificate, writerRoute: .certificate, anchor: .noAnchor
                )),
            ],
            pending: [
                PendingInstall(name: "hollow-pine", problem: unreadable),
                PendingInstall(name: "second-window", kind: .deviceAdd, state: .setupShown),
                PendingInstall(name: "odd-lamp", kind: .install, state: .unknown),
            ]
        )
    }()

    /// The text of a teardown there is to paste.
    static func block(_ teardown: Teardown?, sourceLocation here: SourceLocation = #_sourceLocation) throws -> String {
        guard case .block(let text, _)? = teardown else { return try #require(nil as String?, "there is no teardown to paste", sourceLocation: here) }
        return text
    }

    /// farcast as the fixtures play it over the unfinished installs, but for
    /// the plans and confirms told to go another way, in their order. It
    /// keeps what it was asked.
    nonisolated final class Farcast: InstallRunner {
        enum Turn {
            case plays, holds
            /// As the fixtures play it once this opens, or with this answer.
            case waits(Gate, InstallReply? = nil)
            case fails(InstallFailure.Kind)
            /// Refused so, over what it lists from then on.
            case finds(InstallFailure.Kind, InstallListing)
            case answers(InstallReply)
            /// A plan with this against it.
            case blocked(InstallFailure.Kind)
            /// Done as the fixtures do it, and its answer lost.
            case unheard(UnreadAnswer?)
        }

        private let fixtures: InstallFixtureRunner
        private let listing: Mutex<InstallListing?>
        /// What it lists once it was asked this.
        private let later = Mutex<(after: InstallCommand, listing: InstallListing)?>(nil)
        /// What a look waits for, once it is told to.
        private let looks: Gate?
        private let isLookHeld = Mutex(false)
        private let isBlind = Mutex(false)
        private let plans: Mutex<[Turn]>
        private let confirms: Mutex<[Turn]>
        /// What each confirm says before it does anything.
        private let says: [InstallProgress]
        private let runs = Mutex<[InstallCommand]>([])

        init(
            _ course: InstallCourse = .unfinishedInstalls, listing: InstallListing? = nil, plans: [Turn] = [], confirms: [Turn] = [],
            says: [InstallProgress] = [], looks: Gate? = nil
        ) {
            fixtures = InstallFixtureRunner(course: course, pace: 0)
            self.says = says
            self.looks = looks
            self.listing = Mutex(listing)
            self.plans = Mutex(plans)
            self.confirms = Mutex(confirms)
        }

        var asked: [InstallCommand] { runs.withLock { $0 } }

        func lists(_ listing: InstallListing, after command: InstallCommand) { later.withLock { $0 = (command, listing) } }
        func holdsLooks() { isLookHeld.withLock { $0 = true } }
        /// No look brings a list from here on.
        func losesLooks() { isBlind.withLock { $0 = true } }

        static func message(_ kind: InstallFailure.Kind) -> String { "farcast's own words for \(kind)." }
        private static func failure(_ kind: InstallFailure.Kind) -> InstallFailure { InstallFailure(kind: kind, message: message(kind)) }

        func run(_ command: InstallCommand, secret: Passphrase?, progress: @escaping @Sendable (InstallProgress) -> Void) async -> InstallReply {
            runs.withLock { $0.append(command) }
            if let later = later.withLock({ $0 }), later.after == command { listing.withLock { $0 = later.listing } }
            let turn: Turn
            switch command {
            case .listing:
                if let looks, isLookHeld.withLock({ $0 }) { await looks.wait() }
                if isBlind.withLock({ $0 }) { return .failed(Self.failure(.timeout)) }
                if let listing = listing.withLock({ $0 }) { return .listing(listing) }
                turn = .plays
            case .plan: turn = plans.withLock { $0.isEmpty ? .plays : $0.removeFirst() }
            case .confirm:
                says.forEach(progress)
                turn = confirms.withLock { $0.isEmpty ? .plays : $0.removeFirst() }
            default: turn = .plays
            }
            switch turn {
            case .plays: return await fixtures.run(command, progress: progress)
            case .waits(let gate, let reply):
                await gate.wait()
                return if let reply { reply } else { await fixtures.run(command, progress: progress) }
            case .fails(let kind): return .failed(Self.failure(kind))
            case .finds(let kind, let found):
                listing.withLock { $0 = found }
                return .failed(Self.failure(kind))
            case .answers(let reply): return reply
            case .unheard(let came):
                _ = await fixtures.run(command, progress: progress)
                var failure = Self.failure(.answerUnread)
                failure.answer = came
                return .failed(failure)
            case .blocked(let kind):
                guard case .plan(var plan) = await fixtures.run(command, progress: progress) else { return .failed(Self.failure(.internal)) }
                plan.blocks = [Self.failure(kind)]
                return .plan(plan)
            case .holds:
                try? await Task.sleep(for: .seconds(3600))
                return .failed(Self.failure(.timeout))
            }
        }
    }

    /// The wizard over it, with what it copied and opened. `journey` follows
    /// it with no window; a hosted window has a journey of its own.
    final class Bench {
        private final class Desk {
            var copied: [String] = []
            var opened: [ConsoleAddress] = []
        }

        let model: InstallModel
        private(set) lazy var journey = InstallJourney(model: model)
        let farcast: Farcast
        private let desk: Desk

        init(_ farcast: Farcast = Farcast()) {
            let desk = Desk()
            self.farcast = farcast
            self.desk = desk
            model = InstallModel(
                flow: InstallFixtures.flow(farcastConfirmed: true, timeZone: "Europe/Amsterdam"), runner: farcast,
                open: { desk.opened.append($0) }, copy: { desk.copied.append($0) }
            )
        }

        var copied: [String] { desk.copied }
        var opened: [ConsoleAddress] { desk.opened }
        var asked: [InstallCommand] { farcast.asked }
        var confirms: [InstallCommand] { asked.filter { if case .confirm = $0 { true } else { false } } }

        /// As the wizard's window does when it opens.
        func begin() async throws {
            journey.reduceMotion = true
            model.send(.look)
            try await settle()
        }

        func ask(_ action: InstallAction) async throws {
            if model.flow.listing == nil { try await begin() }
            model.send(action)
            try await settle()
        }

        /// The removal of the one kind or the other, as far as its question.
        func ask(_ command: PlanCommand) async throws {
            try await ask(command.isRelease ? InstallAction.release(InstallRemovalTests.made) : .remove(InstallRemovalTests.shown))
            try #require(model.flow.plan?.command == command)
        }

        /// What a removal waits for: the teardown seen, or the name typed.
        func giveWord() {
            model.edit { flow in
                if flow.screen == .release { flow.retypedName = InstallRemovalTests.made } else { flow.teardownSeen = true }
            }
        }

        func settle() async throws {
            var still = 0
            try await until {
                still = model.flow.running != nil || (model.flow.screen == .start && model.flow.listing == nil) ? 0 : still + 1
                return still == 4
            }
        }

        /// The limit is for what never comes, and counts turns on the main
        /// actor, as `InstallHosted.settle` does and for its reason.
        func until(_ isDone: () -> Bool) async throws {
            for _ in 0..<4_000 {
                if isDone() { return }
                try await Task.sleep(for: .milliseconds(5))
            }
            Issue.record("it never came")
        }
    }
}

#if os(macOS)
/// A removal's screen as VoiceOver finds it, read once for all that is asked
/// of it.
private struct Seen {
    var said: [String] = []
    var buttons: [(label: String, isEnabled: Bool)] = []
    /// Whether each box for the operator's word on the teardown is ticked.
    var ticks: [Bool] = []

    var labels: [String] { buttons.map(\.label) }

    /// Nil where there is no such button.
    func isEnabled(_ label: String) -> Bool? { buttons.first { $0.label == label }?.isEnabled }
    func says(_ text: String) -> Bool { said.contains { $0.contains(text) } }
}

private extension InstallHosted {
    func ask(_ action: InstallAction) async throws {
        model.send(action)
        try await settle()
    }

    /// A removal asked for and agreed to with no press, for a test of what
    /// comes of it.
    func confirm(_ removal: InstallAction, saying word: () -> Void) async throws {
        try await ask(removal)
        word()
        journey.act()
        try await settle()
    }

    /// Something in the window is more than it shows, and scrolls.
    var canScroll: Bool {
        func scrolls(_ view: NSView) -> Bool {
            if let pane = view as? NSScrollView, let content = pane.documentView, content.frame.height > pane.contentView.bounds.height + 1 { return true }
            return view.subviews.contains(where: scrolls)
        }
        return scrolls(tree.host.root)
    }

    func seen() throws -> Seen {
        typealias Tree = HitTestTests.Tree
        var seen = Seen()
        try HitTestTests.asAssistiveClient {
            tree.host.settle()
            for element in tree.elements {
                let label = Tree.label(element), value = element.value(forKey: "accessibilityValue")
                seen.said += [label, value as? String ?? ""].filter { !$0.isEmpty }
                switch Tree.role(element) {
                case NSAccessibility.Role.button.rawValue: seen.buttons.append((label, element.value(forKey: "accessibilityEnabled") as? Bool == true))
                case NSAccessibility.Role.checkBox.rawValue where label == RemovalChoices.tick: seen.ticks.append((value as? NSNumber)?.boolValue == true)
                default: break
                }
            }
        }
        return seen
    }

    /// Presses the box for the operator's word on the teardown, on or off.
    func tick(sourceLocation here: SourceLocation = #_sourceLocation) async throws {
        try HitTestTests.asAssistiveClient {
            tree.host.settle()
            let found = tree.elements.filter {
                HitTestTests.Tree.role($0) == NSAccessibility.Role.checkBox.rawValue && HitTestTests.Tree.label($0) == RemovalChoices.tick
            }
            try #require(found.count == 1, "\(found.count) boxes to tick", sourceLocation: here)
            _ = found[0].accessibilityPerformPress?()
        }
        try await settle()
    }

    /// A FarCast's removal asked for, until its field has the keyboard. Of
    /// two windows of one process that ask for it at once only one gets it,
    /// and every test's window is in this process, where the app has one
    /// install window: that one gets it the first time.
    func askForName(_ name: String, whileReading: () async throws -> Void = {}) async throws {
        for _ in 0..<40 {
            model.send(.release(name))
            try await whileReading()
            try await settle()
            if tree.host.window.firstResponder is NSTextView { return }
            journey.leave()
            try await settle()
        }
        Issue.record("the field for the name never has the keyboard")
    }

    /// A key, or text typed at once: to the button it is a shortcut of, or
    /// to what has the keyboard.
    func type(_ text: String, code: UInt16 = 0) throws {
        let window = tree.host.window
        let event = try #require(NSEvent.keyEvent(
            with: .keyDown, location: .zero, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber,
            context: nil, characters: text, charactersIgnoringModifiers: text, isARepeat: false, keyCode: code
        ))
        tree.host.settle()
        if !window.performKeyEquivalent(with: event) { window.sendEvent(event) }
        tree.host.settle()
    }
}
#endif
