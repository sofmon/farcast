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
        let bench = Bench(isPlannedAgain ? Farcast(plans: [.plays, .fails(refusal)], confirms: [.fails(.planChanged)]) : Farcast(confirms: [.fails(refusal)]))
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
        let bench = Bench(Farcast(plans: [.plays, .fails(.installState)], confirms: [.fails(.internal)]))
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
        #expect(try !other.says("Nothing was changed") && other.says("Some of it may be gone already"))
        let never = Bench(Farcast(plans: [.fails(.timeout)]))
        let first = try await InstallHosted(never.model)
        try await first.ask(.remove("copper-kettle"))
        #expect(try first.says("Nothing was changed"))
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
        try await bench.ask(.release)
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
            "Everything in its encrypted storage", "What its applications keep in the cluster",
            "The cluster farcast-\(Self.made) is deleted, with everything that runs in it.", "The instance's encrypted storage is deleted.",
            "The storage keys on this \(InstallWords.device)",
        ] {
            #expect(seen.says(said), "\(said)")
        }
        // VoiceOver reads what the page says, and then one list at a time.
        let order = ["ends its billing", "Nobody can read again", "Its image registry", "Everything in its encrypted storage", "Deleted at Google"]
            .map { said in seen.said.firstIndex { $0.contains(said) } ?? -1 }
        #expect(order.first != -1 && order == order.sorted(), "\(seen.said)")
        // Pasted first, the teardown takes away the access a release needs.
        #expect(!seen.labels.contains { $0.localizedCaseInsensitiveContains("teardown") || $0.hasPrefix("Open") || $0.hasPrefix("Step") }, "\(seen.labels)")
        #expect(seen.ticks.isEmpty)
        #expect(try hosted.frame("Its name").maxY < hosted.frame("Not now").minY)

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
        #expect(bench.confirms == [.confirm(.release, name: Self.made, digest: plan.digest)])

        #expect(bench.model.flow.screen == .removed(.release))
        seen = try hosted.seen()
        #expect(seen.says("\(Self.made) is removed") && seen.says("One paste is left, and only you can do it."))
        #expect(seen.says("Google still keeps the setup. This text is gone once you leave"))
        #expect(seen.isEnabled("Done") == false && seen.isEnabled("Leave anyway") == true)
        try await hosted.press(GoogleWords.copyTeardown)
        #expect(try bench.copied == [Self.block(plan.teardown)])
        #endif
    }

    @Test("a release that failed says that it may still be there and bill, and is looked at again before it takes the name anew")
    func releaseFailed() async throws {
        let bench = Bench(Farcast(confirms: [.fails(.internal)])), journey = bench.journey
        try await bench.ask(.release(Self.made))
        bench.model.edit { $0.retypedName = Self.made }
        journey.act()
        try await bench.settle()
        let notice = try #require(journey.help(.removal).notice?.text)
        #expect(notice.contains(Farcast.message(.internal)) && notice.contains("It may still be there, and bill"), "\(notice)")
        // It only looks: the old plan is spent, and the name with it.
        #expect(journey.actName == "Try again" && journey.canAct && !journey.isActDestructive)
        journey.act()
        try await bench.settle()
        #expect(bench.asked.last == .plan(.release, name: Self.made) && bench.confirms.count == 1)
        #expect(bench.model.flow.retypedName.isEmpty)
        #expect(journey.actName == "Remove it" && !journey.canAct && journey.removalHint?.text == "Type its name to remove it")
        journey.act()
        try await bench.settle()
        #expect(bench.confirms.count == 1, "the name was not typed again")
    }

    // MARK: - Either

    @Test("a removal whose plan changed did nothing, says so, and takes the operator's word anew", arguments: [PlanCommand.abandon, .release])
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

    @Test("a removal farcast would refuse says why, and can only be looked at again", arguments: [PlanCommand.abandon, .release])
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
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac), arguments: [PlanCommand.abandon, .release]
    )
    func reading(_ command: PlanCommand) async throws {
        #if os(macOS)
        let bench = Bench(Farcast(plans: [.holds]))
        let hosted = try await InstallHosted(bench.model)
        bench.model.send(command == .release ? .release(Self.made) : .remove(Self.shown))
        try await bench.until { if case .plan = bench.asked.last { true } else { false } }
        let seen = try hosted.seen()
        #expect(seen.says("Reading what there is to remove…"))
        #expect(!seen.buttons.contains { ["Keep it", "Not now", "Remove it", "Try again"].contains($0.label) && $0.isEnabled }, "\(seen.buttons)")
        #endif
    }

    @Test("what is being erased is not to be stopped, left or asked for again", arguments: [PlanCommand.abandon, .release])
    func erasing(_ command: PlanCommand) async throws {
        let bench = Bench(Farcast(confirms: [.holds])), journey = bench.journey
        try await bench.ask(command)
        bench.giveWord()
        journey.act()
        try await bench.until { bench.confirms.count == 1 }
        let screen = bench.model.flow.screen
        #expect(journey.isErasing && journey.title(.removal) == "Removing \(command == .release ? Self.made : Self.shown)")
        #expect(journey.leaveName == nil && journey.actName == nil && journey.removalHint?.isWorking == true)
        journey.leave()
        journey.act()
        for action in [InstallAction.home, .look, .tryAgain, .confirm] { bench.model.send(action) }
        #expect(bench.model.flow.screen == screen && journey.isErasing)
        #expect(bench.confirms.count == 1 && bench.asked.last == bench.confirms.last, "a second run began beside it")
        if command == .release { #expect(journey.about(.removal) == "It cannot be stopped once it has begun.") }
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
        #expect(try help(at: 3).drawn == "\(GoogleWords.teardownQuestion(.abandon)) (project \(project)) [y/N] y")
        #expect(try help(at: 3).said.contains("press Authorize"))
        let end = try help(at: 4)
        #expect(["“pool: deleted” or “pool: absent”", "“Teardown complete.”", "names no policy, paste the same teardown again."].allSatisfy(end.said.contains))
        #expect(end.drawn == "pool: deleted\nTeardown complete.")
        #expect(LandmarkTerminal.teardownEnd.lines.map(\.isMarked) == [true, true], "both lines decide")
        // A release's asks another question.
        journey.leave()
        try await bench.settle()
        try await bench.ask(.release)
        bench.giveWord()
        journey.act()
        try await bench.settle()
        #expect(journey.at == 1, "it begins again")
        #expect(try help(at: 3).drawn.hasPrefix(GoogleWords.teardownQuestion(.release)))
    }

    // MARK: - What cannot be gone on with

    @Test(
        "what cannot be gone on with says why and what to do, and offers nothing farcast would refuse",
        arguments: [
            ("hollow-pine", "FarCast cannot read hollow-pine", ["a workload identity pool, its two providers and three service accounts", "pending/hollow-pine"], true),
            ("torn-page", "FarCast cannot read torn-page", ["a cluster named farcast-torn-page. While it is there, it bills.", "To end the billing"], true),
            ("second-window", "second-window is not an install", ["Leave it as it is."], false),
            ("odd-lamp", "FarCast does not know where odd-lamp stands", ["a farcast from the same release"], false),
        ]
    )
    func explained(name: String, title: String, ways: [String], opensProjects: Bool) async throws {
        let bench = Bench(Farcast(listing: Self.stuck)), journey = bench.journey
        try await bench.begin()
        let entry = try #require(journey.held.first { $0.name == name })
        #expect(entry.exit == nil && entry.action == "What to do")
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
        #expect(!help.text.isEmpty && help.acts.isEmpty && help.address == (opensProjects ? .projects : nil))
        // farcast's own reason, where it gave one.
        #expect(help.notice?.text == (opensProjects ? "The reason: \(Self.unread)" : nil))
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
    nonisolated static let neverPasted = "I never pasted the setup, or it made nothing"

    /// One of each thing the wizard cannot go on with.
    nonisolated static let unread = "it could not be read"
    nonisolated static let stuck: InstallListing = {
        let unreadable = SectionProblem(section: .record, kind: .recordUnreadable, message: unread)
        return InstallListing(
            instances: [InstanceListing(name: "torn-page", problem: unreadable)],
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
            /// As the fixtures play it, once this opens.
            case waits(Gate)
            case fails(InstallFailure.Kind)
            /// A plan with this against it.
            case blocked(InstallFailure.Kind)
        }

        private let fixtures = InstallFixtureRunner(course: .unfinishedInstalls, pace: 0)
        private let listing: InstallListing?
        private let plans: Mutex<[Turn]>
        private let confirms: Mutex<[Turn]>
        private let runs = Mutex<[InstallCommand]>([])

        init(listing: InstallListing? = nil, plans: [Turn] = [], confirms: [Turn] = []) {
            self.listing = listing
            self.plans = Mutex(plans)
            self.confirms = Mutex(confirms)
        }

        var asked: [InstallCommand] { runs.withLock { $0 } }

        static func message(_ kind: InstallFailure.Kind) -> String { "farcast's own words for \(kind)." }
        private static func failure(_ kind: InstallFailure.Kind) -> InstallFailure { InstallFailure(kind: kind, message: message(kind)) }

        func run(_ command: InstallCommand, progress: @escaping @Sendable (InstallEvent) -> Void) async -> InstallReply {
            runs.withLock { $0.append(command) }
            let turn: Turn
            switch command {
            case .listing:
                if let listing { return .listing(listing) }
                turn = .plays
            case .plan: turn = plans.withLock { $0.isEmpty ? .plays : $0.removeFirst() }
            case .confirm: turn = confirms.withLock { $0.isEmpty ? .plays : $0.removeFirst() }
            default: turn = .plays
            }
            switch turn {
            case .plays: return await fixtures.run(command, progress: progress)
            case .waits(let gate):
                await gate.wait()
                return await fixtures.run(command, progress: progress)
            case .fails(let kind): return .failed(Self.failure(kind))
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
        private let farcast: Farcast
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
            try await ask(command == .release ? InstallAction.release(InstallRemovalTests.made) : .remove(InstallRemovalTests.shown))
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
