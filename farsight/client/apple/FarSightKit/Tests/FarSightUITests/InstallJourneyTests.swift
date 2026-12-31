import CoreGraphics
import Synchronization
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures

/// What the wizard says and lets through where a run fails, is still under
/// way, or was begun before, looked at without a window.
@Suite("Install: what is said and what is let through")
struct InstallJourneyTests {
    /// The fixtures' farcast, but for the runs `answer` answers itself.
    private struct Scripted: InstallRunner {
        let farcast: InstallFixtureRunner
        let answer: @Sendable (InstallCommand) async -> InstallReply?

        func run(_ command: InstallCommand, secret: Passphrase?, progress: @escaping @Sendable (InstallProgress) -> Void) async -> InstallReply {
            if let said = await answer(command) { return said }
            return await farcast.run(command, progress: progress)
        }
    }

    /// Holds a run until it is let go.
    private actor Gate {
        private var isOpen = false
        private var waiting: [CheckedContinuation<Void, Never>] = []

        func pass() async {
            if !isOpen { await withCheckedContinuation { waiting.append($0) } }
        }

        func open() {
            isOpen = true
            waiting.forEach { $0.resume() }
            waiting = []
        }
    }

    private struct Walk {
        let model: InstallModel
        let journey: InstallJourney
        var flow: InstallFlow { model.flow }

        init(_ course: InstallCourse = .smooth, answer: @escaping @Sendable (InstallCommand) async -> InstallReply? = { _ in nil }) async throws {
            model = InstallModel(
                flow: InstallFixtures.flow(farcastConfirmed: true, timeZone: "Europe/Amsterdam"),
                runner: Scripted(farcast: InstallFixtureRunner(course: course, pace: 0), answer: answer), open: { _ in }, copy: { _ in }
            )
            journey = InstallJourney(model: model)
            journey.reduceMotion = true
            model.send(.look)
            try await settle()
        }

        /// Until nothing runs and the steps have followed.
        func settle(_ isSettled: (InstallFlow) -> Bool = { $0.running == nil }) async throws {
            var still = 0
            for _ in 0..<4_000 where still < 4 {
                try await Task.sleep(for: .milliseconds(2))
                still = isSettled(flow) ? still + 1 : 0
            }
            try #require(still == 4, "a run did not answer")
        }

        func next() async throws {
            try #require(journey.canGoOn, "\(journey.step): \(String(describing: journey.hint))")
            journey.next()
            try await settle()
        }

        /// As far as `step`, with $200 a month and the first of everything.
        func go(to step: InstallStep) async throws {
            while journey.step < step {
                if journey.step == .cloud { model.edit { $0.draft.cloud = .google } }
                if journey.step == .limit { model.edit { $0.draft.cost = .amount(20_000) } }
                if journey.step == .google { try paste() }
                try await next()
            }
            #expect(journey.step == step)
        }

        func paste() throws {
            let setup = try #require(flow.setup)
            model.edit { $0.pasted = InstallFixtures.cloudShellLines(setup)[1].text }
        }

        func goOn(_ name: String) async throws {
            model.send(.goOn(name))
            try await settle()
        }

        func remove(_ name: String) async throws {
            journey.pick = .held(try #require(journey.held.first { $0.name == name }).id)
            journey.remove()
            try await settle()
        }

        var says: String {
            let help = journey.help(journey.isRemoving ? .removal : journey.step)
            return ([journey.about(journey.isRemoving ? .removal : journey.step), help.title] + help.text + [help.notice?.text ?? ""]).joined(separator: "\n")
        }
    }

    // MARK: - Before the yes

    @Test("while the keys are being made, nothing they are made for can be opened, nor chosen again")
    func making() async throws {
        let gate = Gate()
        let walk = try await Walk { command in
            if case .setup = command { await gate.pass() }
            return nil
        }
        try await walk.go(to: .keys)
        walk.journey.next()
        try await walk.settle { $0.running != nil }
        for step in InstallStep.path where step != .keys {
            #expect(!walk.journey.canShow(step), "\(step)")
            walk.journey.go(to: step)
            #expect(walk.journey.step == .keys, "\(step)")
        }
        #expect(walk.journey.canShow(.keys) && !walk.journey.canGoBack)
        await gate.open()
        try await walk.settle()
        #expect(walk.journey.step == .google && walk.journey.canShow(.limit) && walk.journey.draft.costLimitCents == 20_000)
    }

    @Test("a limit that is no amount is told how one is written")
    func limit() async throws {
        let walk = try await Walk()
        try await walk.go(to: .limit)
        #expect(walk.journey.hint?.text == "Pick a limit to go on")
        for typed in ["149,50", "0", "1.234"] {
            walk.model.edit { $0.draft.cost = .other(typed) }
            #expect(!walk.journey.canGoOn && walk.journey.hint?.text == "Type dollars, such as 150 or 149.50", "\(typed)")
        }
        walk.model.edit { $0.draft.cost = .other("149.50") }
        #expect(walk.journey.canGoOn && walk.journey.hint == nil)
    }

    @Test("a project that holds a FarCast already is said before the keys, whatever was pressed since, and gone past by the next press")
    func inUse() async throws {
        let walk = try await Walk { command in
            guard case .check(let inputs) = command, case .existing = inputs.project else { return nil }
            var check = InstallCheck(belowFloor: false, pricedElsewhere: false)
            check.projectInUse = true
            return .checked(check)
        }
        try await walk.go(to: .name)
        walk.model.edit { $0.draft.project = .existing("example-project-123") }
        walk.journey.picked[.name] = nil
        try await walk.next()
        #expect(walk.journey.step == .name && walk.says.contains("already holds a FarCast"))
        try await walk.next()
        #expect(walk.journey.step == .keys)
    }

    @Test("a check that failed goes back to all five steps with an empty box, so the setup can be copied again, and needs its line no more", arguments: [InstallCourse.neverSettles, .anotherSetup])
    func again(_ course: InstallCourse) async throws {
        let walk = try await Walk(course)
        try await walk.go(to: .google)
        try walk.paste()
        try await walk.next()
        #expect(walk.flow.screen == .checking && walk.flow.failure != nil)
        // What the button does.
        GoogleChoices(journey: walk.journey).showAgain()
        try await walk.settle()
        #expect(walk.flow.screen == .google && walk.flow.pasted.isEmpty && !walk.journey.isLineGood && walk.journey.at == 1)
        // farcast kept the line that came before, so the check needs none; one
        // that is pasted counts first.
        #expect(walk.flow.isLineKept && walk.journey.canGoOn && walk.journey.hint == nil)
        walk.model.edit { $0.pasted = "not a setup's line" }
        #expect(!walk.journey.canGoOn && walk.journey.hint?.text == "It needs the line Cloud Shell prints")
        try walk.paste()
        #expect(walk.journey.canGoOn)
    }

    // MARK: - The yes, and the wait

    @Test("what an install gone on with is agreed to by has a figure for each part it adds, and none for those up already", arguments: [
        "tidy-compass": Set(InstallPart.allCases), "patient-otter": Set(InstallPart.allCases), "half-moon": [.technocore, .datasphere],
    ])
    func added(_ name: String, _ parts: Set<InstallPart>) async throws {
        let walk = try await Walk(.unfinishedInstalls)
        try await walk.goOn(name)
        #expect(walk.journey.state == .question && walk.journey.offer == nil)
        let step = AgreeChoices(journey: walk.journey)
        #expect(Set(InstallPart.allCases.filter { step.price($0, isShort: false) != nil }) == parts)
        #expect(Set(InstallPart.allCases).subtracting(parts) == walk.flow.up)
        // An unfinished create's cluster is not said to be up, and may bill.
        #expect(walk.journey.isGoingOn == (name != "tidy-compass"))
    }

    @Test("a fresh install's parts are priced before its plan is there, and by the plan as farcast's floor has them")
    func priced() async throws {
        let walk = try await Walk { command in
            if case .plan = command { return .failed(InstallFailure(kind: .timeout, message: "Google did not answer.")) }
            return nil
        }
        try await walk.go(to: .install)
        let step = AgreeChoices(journey: walk.journey)
        let before = InstallPart.allCases.map { step.price($0, isShort: false) }
        #expect(before == ["$37.00 a month", "$18.25 a month", "$11.09 a month", "part of FatLine", "$3.69 a month", "$7.39 a month"])
        let planned = try await Walk()
        try await planned.go(to: .install)
        #expect(InstallPart.allCases.map { AgreeChoices(journey: planned.journey).price($0, isShort: false) } == before)
    }

    @Test("Google's fee for a second cluster is said beside the yes that makes the cluster, unpressed")
    func second() async throws {
        let fresh = try await Walk()
        try await fresh.go(to: .install)
        #expect(AgreeChoices(journey: fresh.journey).small?.contains("about $73 more if this billing account already runs a cluster") == true)
        let half = try await Walk(.unfinishedInstalls)
        try await half.goOn("half-moon")
        #expect(AgreeChoices(journey: half.journey).small?.contains("$73") == false)
        // Begun before, with no cluster made yet: this yes makes it.
        let none = try await Walk(.unfinishedInstalls)
        try await none.goOn("patient-otter")
        #expect(AgreeChoices(journey: none.journey).small?.contains("about $73 more") == true)
    }

    @Test("while it installs, FarCast is to keep running; stopped with nothing up yet, the cluster may bill, and every other step says where to look")
    func stopped() async throws {
        let gate = Gate(), isMade = Mutex(false)
        let walk = try await Walk { command in
            if command == .listing, isMade.withLock({ $0 }) {
                return .listing(InstallListing(instances: [InstanceListing(name: "quiet-harbor", status: .error)]))
            }
            guard case .confirm = command else { return nil }
            await gate.pass()
            isMade.withLock { $0 = true }
            return .failed(InstallFailure(kind: .internal, message: "Google could not finish the cluster."))
        }
        try await walk.go(to: .install)
        walk.journey.agree()
        try await walk.settle { $0.running != nil }
        #expect(walk.says.contains(InstallWords.isTouch ? "Keep FarCast open." : "farcast goes on even if you quit FarCast."))
        walk.journey.go(to: .welcome)
        #expect(walk.says.contains("bills until you remove it") && walk.journey.hint == nil)
        await gate.open()
        try await walk.settle()
        #expect(walk.journey.step == .welcome && walk.journey.hint?.text.contains("stopped") == true)
        #expect(walk.says.contains("bills until you remove it") && !walk.says.contains("another day"))
        walk.journey.go(to: .install)
        #expect(walk.flow.up.isEmpty && walk.says.contains("Its cluster may be there already, and bill."))
    }

    // MARK: - A removal

    @Test("an install whose IDs are gone is told, before its removal and after, that its setup may still be in Google")
    func lost() async throws {
        let walk = try await Walk(.unfinishedInstalls)
        try await walk.remove("lost-button")
        for _ in 0..<2 {
            #expect(walk.journey.isSetupLost && walk.journey.about(.removal).contains("still in Google"))
            #expect(walk.journey.help(.removal).notice?.tone == .warning && walk.journey.help(.removal).address == .projects)
            guard walk.flow.screen == .abandon else { break }
            try #require(walk.journey.canAct)
            walk.journey.act()
            try await walk.settle()
        }
        #expect(walk.flow.screen == .removed(.abandon))
    }

    @Test("leaving a release is never called keeping it, and one that failed says what is there and bills by what this Mac holds, also once farcast cannot look", arguments: [
        // farcast marks the record before it deletes anything.
        (Instance.Status.running, "Nothing was deleted: it is still there, and bills."), (.error, "Nothing was deleted: its cluster may still be there, and bill."),
        (.deleting, "Its removal began. What is left may still bill"), (nil, "It may still be there, and bill"),
    ])
    func release(_ status: Instance.Status?, _ says: String) async throws {
        let isBroken = Mutex(false)
        let walk = try await Walk(.unfinishedInstalls) { command in
            switch command {
            case .listing where isBroken.withLock({ $0 }):
                guard let status else { return .failed(InstallFailure(kind: .internal, message: "The records could not be read.")) }
                return .listing(InstallListing(instances: [InstanceListing(name: "steady-anchor", status: status)]))
            case .confirm(.release(_), _, _):
                isBroken.withLock { $0 = true }
                return .failed(InstallFailure(kind: .forbidden, message: "Google refused to delete the registry."))
            case .plan(.release(_), _) where isBroken.withLock({ $0 }):
                return .failed(InstallFailure(kind: .timeout, message: "Google did not answer."))
            default: return nil
            }
        }
        try await walk.remove("steady-anchor")
        #expect(walk.journey.leaveName == "Not now" && walk.journey.actName == "Remove it" && !walk.journey.canAct)
        walk.model.edit { $0.retypedName = "steady-anchor" }
        for _ in 0..<2 {
            walk.journey.act()
            try await walk.settle()
            #expect(walk.journey.leaveName == "Not now" && walk.journey.actName == "Try again" && walk.journey.canAct)
            #expect(walk.says.contains(says) && !walk.says.contains("FarCast changed nothing"), "\(walk.says)")
        }
        #expect(walk.flow.plan == nil)
    }

    @Test("what was said over a plan does not answer the next one")
    func changed() async throws {
        let walk = try await Walk(.unfinishedInstalls) { command in
            if case .confirm(.abandon, _, _) = command { .failed(InstallFailure(kind: .planChanged, message: "The plan changed.")) } else { nil }
        }
        try await walk.remove("misty-garden")
        #expect(walk.journey.teardownBlock != nil && !walk.journey.canAct)
        walk.journey.removesAnyway = true
        walk.journey.at = 3
        try #require(walk.journey.canAct)
        walk.journey.act()
        try await walk.settle()
        #expect(walk.flow.note == .planChanged && !walk.journey.removesAnyway && walk.journey.at == 1 && !walk.journey.canAct)
    }

    @Test("a removal farcast has a good plan for is confirmed at once, though a reason stands over it")
    func reason() async throws {
        let walk = try await Walk(.unfinishedInstalls) { command in
            if case .show("misty-garden") = command { .failed(InstallFailure(kind: .installState, message: "Its keys are not whole.")) } else { nil }
        }
        try await walk.goOn("misty-garden")
        #expect(walk.flow.screen == .abandon && walk.flow.failure?.kind == .installState && walk.flow.canConfirm)
        #expect(walk.journey.actName == "Remove it" && walk.says.contains("Its keys are not whole."))
    }

    @Test("after a removal, a project of the operator's own is never said to be one to shut down")
    func project() async throws {
        let walk = try await Walk(.unfinishedInstalls)
        try await walk.remove("misty-garden")
        walk.model.edit { $0.teardownSeen = true }
        walk.journey.act()
        try await walk.settle()
        #expect(walk.flow.screen == .removed(.abandon) && walk.says.contains("If you gave it a project of your own, leave that one"))
    }

    // MARK: - Answers that come while something else is looked at

    /// Fails the first run that `which` picks, and leaves the rest to the
    /// fixtures.
    private static func failingOnce(_ kind: InstallFailure.Kind = .timeout, _ which: @escaping @Sendable (InstallCommand) -> Bool) -> @Sendable (InstallCommand) async -> InstallReply? {
        let isDone = Once()
        return { command in which(command) && isDone.first() ? .failed(InstallFailure(kind: kind, message: "farcast's words")) : nil }
    }

    private nonisolated final class Once: Sendable {
        private let runs = Mutex(0)
        /// Whether this is run number `at`, counted from the first.
        func first(at: Int = 1) -> Bool { runs.withLock { $0 += 1; return $0 == at } }
    }

    @Test("whoever goes back while the name is checked is left where they went, whatever the check says")
    func leftAlone() async throws {
        let gate = Gate()
        let walk = try await Walk { command in
            if case .check = command { await gate.pass() }
            return nil
        }
        try await walk.go(to: .name)
        walk.journey.next()
        try await Task.sleep(for: .milliseconds(40))
        try #require(walk.flow.running != nil)
        walk.journey.back()
        #expect(walk.journey.step == .limit)
        walk.model.edit { $0.draft.cost = .other("1") }
        await gate.open()
        try await walk.settle()
        #expect(walk.journey.step == .limit)
    }

    @Test("a check tried again is answered as the first would have been: on to Keys, or to the warning of a project in use")
    func triedAgain() async throws {
        let isCheck: @Sendable (InstallCommand) -> Bool = { if case .check = $0 { true } else { false } }
        let plain = try await Walk(answer: Self.failingOnce(.timeout, isCheck))
        try await plain.go(to: .limit)
        plain.model.edit { $0.draft.cost = .amount(20_000) }
        try await plain.next()
        try await plain.next()
        #expect(plain.journey.step == .name && plain.journey.nextName == "Try again")
        try await plain.next()
        #expect(plain.journey.step == .keys)

        let fails = Self.failingOnce(.timeout, isCheck)
        let used = try await Walk { command in
            if let failure = await fails(command) { return failure }
            if case .check = command { return .checked(InstallCheck(project: .fine, projectInUse: true)) }
            return nil
        }
        try await used.go(to: .name)
        used.model.edit { $0.draft.project = .existing("example-project-123") }
        used.journey.picked[.name] = nil
        try await used.next()
        try await used.next()
        #expect(used.journey.step == .name && used.says.contains("already holds a FarCast"))
        try await used.next()
        #expect(used.journey.step == .keys)
    }

    @Test("a new install left before its offer came can be begun again from the first step")
    func offerAgain() async throws {
        let walk = try await Walk(.unfinishedInstalls, answer: Self.failingOnce { $0 == .offer })
        walk.journey.pick = .new
        try await walk.next()
        #expect(walk.journey.step == .cloud && walk.journey.nextName == "Try again")
        walk.journey.back()
        try await walk.settle()
        try await walk.next()
        #expect(walk.journey.step == .cloud && walk.journey.offer != nil)
    }

    @Test("what comes of a run is said on the other steps, and where it is")
    func news() async throws {
        let isConfirm: @Sendable (InstallCommand) -> Bool = { if case .confirm = $0 { true } else { false } }
        for (course, says) in [(InstallCourse.planChanges, "The plan changed"), (.smooth, "It is ready")] {
            let gate = Gate()
            let walk = try await Walk(course) { command in
                if isConfirm(command) { await gate.pass() }
                return nil
            }
            try await walk.go(to: .install)
            walk.journey.agree()
            try await Task.sleep(for: .milliseconds(40))
            walk.journey.go(to: .limit)
            #expect(walk.journey.hint == nil)
            await gate.open()
            try await walk.settle()
            #expect(walk.journey.step == .limit && walk.journey.hint?.text.hasPrefix(says) == true, "\(course)")
            #expect(walk.journey.hint?.text.hasSuffix("Go to Install") == true)
            #expect(walk.journey.spoken.contains(course == .smooth ? "is ready" : InstallWords.planChanged), "\(walk.journey.spoken)")
            walk.journey.go(to: .install)
            #expect(walk.journey.hint == nil)
        }
        let gate = Gate()
        let walk = try await Walk { command in
            guard case .verify = command else { return nil }
            await gate.pass()
            return .failed(InstallFailure(kind: .timeout, message: "farcast's words"))
        }
        try await walk.go(to: .google)
        try walk.paste()
        walk.journey.next()
        try await Task.sleep(for: .milliseconds(40))
        walk.journey.go(to: .limit)
        await gate.open()
        try await walk.settle()
        #expect(walk.journey.step == .limit && walk.journey.hint?.text == "The check with Google stopped. Go to Connect")
    }

    @Test("a FarCast that is gone as its storage is looked at is not called ready on the other steps")
    func goneSince() async throws {
        let isGone = Mutex(false)
        let walk = try await Walk(.storageLocked) { command in
            if case .storage = command {
                isGone.withLock { $0 = true }
                return .failed(InstallFailure(kind: .notFound, message: "farcast's words"))
            }
            return command == .listing && isGone.withLock({ $0 }) ? .listing(InstallListing()) : nil
        }
        try await walk.go(to: .install)
        walk.journey.agree()
        try await walk.settle()
        try #require(walk.flow.screen == .ready && walk.flow.isGone)
        walk.journey.go(to: .google)
        #expect(walk.journey.step == .google && walk.journey.hint?.text == "It is not here any more. Go to Install")
        walk.journey.go(to: .install)
        #expect(walk.journey.title(.install) == "It is not here any more" && walk.journey.hint == nil)
    }

    @Test("an install farcast ended without all of its parts is said to be one on every step, and is never called ready")
    func notWhole() async throws {
        let isMade = Mutex(false)
        let walk = try await Walk { command in
            guard case .confirm = command, !isMade.withLock({ $0 }) else { return nil }
            isMade.withLock { $0 = true }
            return .installed(ResultDocument(name: "quiet-harbor", region: "europe-west4", status: .running, parts: [
                "cluster", "carrier", "fatline", "reader", "technocore", "keyholder",
            ].map { .init(name: $0, state: $0 == "keyholder" ? .missing : .up) }))
        }
        try await walk.go(to: .install)
        walk.journey.agree()
        walk.journey.go(to: .limit)
        try await walk.settle()
        #expect(walk.journey.step == .limit && walk.journey.hint?.text == "Not all of it was made. Go to Install")
        #expect(!walk.journey.isDone(.install) && !walk.journey.spoken.contains("is ready"), "\(walk.journey.spoken)")
        walk.journey.go(to: .welcome)
        #expect(walk.journey.help(.welcome).text == ["Not all of it was made. What is there bills until you remove it."])
        // A storage that was not made is not one that is locked.
        #expect(!walk.journey.isStorageShut && walk.journey.late.isEmpty)
    }

    @Test("a check that Google accepted and farcast did not get to say goes on to the cost, and one whose install is gone goes back to the start")
    func acceptedUnheard() async throws {
        for state in [PendingState.verified, nil] {
            let hasRun = Mutex(false)
            let walk = try await Walk { command in
                if case .verify = command {
                    hasRun.withLock { $0 = true }
                    return .failed(InstallFailure(kind: .answerUnread, message: "farcast's answer could not be read."))
                }
                guard command == .listing, hasRun.withLock({ $0 }) else { return nil }
                return .listing(InstallListing(pending: state.map { [PendingInstall(name: "quiet-harbor", kind: .install, state: $0)] } ?? []))
            }
            try await walk.go(to: .google)
            try walk.paste()
            try await walk.next()
            #expect(walk.flow.screen == .checking && walk.flow.failure?.kind == .answerUnread)
            let title = walk.journey.title(.google)
            if state == nil {
                #expect(title == "It is not here any more" && walk.journey.nextName == "Back to the start" && walk.says.contains("holds nothing of quiet-harbor"))
                try await walk.next()
                #expect(walk.flow.name == nil)
            } else {
                #expect(title == "Google accepted it" && walk.journey.nextName == "Go on" && walk.says.contains("asks before it makes anything"))
                try await walk.next()
                #expect(walk.journey.step == .install && walk.flow.screen == .cost)
            }
        }
    }

    @Test("while FarCast looks how far a run that failed got, it says so, and not that it does the run's work")
    func looking() async throws {
        let gate = Gate(), hasFailed = Mutex(false)
        let walk = try await Walk { command in
            if case .verify = command {
                hasFailed.withLock { $0 = true }
                return .failed(InstallFailure(kind: .internal, message: "farcast's words"))
            }
            if command == .listing, hasFailed.withLock({ $0 }) { await gate.pass() }
            return nil
        }
        try await walk.go(to: .google)
        try walk.paste()
        walk.journey.next()
        try await walk.settle { $0.isLooking }
        #expect(walk.journey.hint?.text == "Looking how far it got…" && walk.journey.hint?.isWorking == true && !walk.journey.canGoOn)
        #expect(walk.flow.failure?.message == "farcast's words" && walk.journey.title(.google) == "Not yet")
        await gate.open()
        try await walk.settle()
        // What kind it was says what to do, and not only that Google is slow.
        #expect(walk.journey.nextName == "Try again" && walk.says.contains(InstallWords.meaning(.internal)))
    }

    @Test("a name that is refused has no tick, and one typed after a draw that failed is kept")
    func names() async throws {
        let refused = try await Walk(answer: Self.failingOnce(.nameTaken) { if case .setup = $0 { true } else { false } })
        try await refused.go(to: .keys)
        #expect(refused.journey.isDone(.name))
        try await refused.next()
        #expect(refused.journey.step == .name && !refused.journey.isDone(.name) && refused.journey.isDone(.limit))
        refused.model.edit { $0.draft.name = "my-own-cloud" }
        #expect(refused.journey.isDone(.name))

        let draws = Once()
        let drawn = try await Walk { $0 == .offer && draws.first(at: 2) ? .failed(InstallFailure(kind: .timeout, message: "farcast's words")) : nil }
        try await drawn.go(to: .name)
        drawn.model.send(.anotherName)
        try await drawn.settle()
        #expect(drawn.journey.nextName == "Try again")
        drawn.model.edit { $0.draft.name = "my-own-cloud" }
        #expect(drawn.journey.nextName == "Next")
        try await drawn.next()
        #expect(drawn.flow.draft.name == "my-own-cloud" && drawn.journey.step == .keys)
    }

    @Test("a removal begun on the first step and left says that the first step is back")
    func backAtTheStart() async throws {
        let walk = try await Walk(.unfinishedInstalls)
        try await walk.remove("misty-garden")
        #expect(walk.journey.spoken.hasPrefix("Remove misty-garden?"))
        walk.journey.leave()
        try await walk.settle()
        #expect(walk.journey.spoken.hasPrefix(walk.journey.title(.welcome)))
    }

    // MARK: - What the words promise

    @Test("no help promises that keys never leave, that a message comes, or that nobody else is answered")
    func promises() async throws {
        let walk = try await Walk()
        try await walk.go(to: .limit)
        let floor = try #require(walk.journey.offer).floor
        let said = [InstallStep.limit, .keys, .google].flatMap { [walk.journey.about($0)] + walk.journey.help($0).text }
            + InstallPart.allCases.flatMap(\.text) + InstallTerm.allCases.flatMap { [$0.line] + $0.text(floor) }
        for promise in ["never leave", "warns you", "gets an answer", "nothing you did not allow", "only way in and out"] {
            #expect(!said.contains { $0.contains(promise) }, "\(promise)")
        }
        // What the cloud still sees (datasphere/README.md).
        let storage = InstallPart.datasphere.text.joined()
        for seen in ["how many files", "how large", "how they are grouped", "when they are used"] { #expect(storage.contains(seen), "\(seen)") }
        #expect(walk.journey.help(.keys).text.joined().contains("a backup may hold a copy"))
    }

    @Test("a window takes the phone's bar where the wide one does not fit", arguments: [393: InstallSize.phone, 520: .phone, 659: .phone, 660: .narrow, 1059: .narrow, 1060: .wide])
    func sizes(_ width: Int, _ size: InstallSize) {
        #expect(InstallSize(CGSize(width: width, height: 900)) == size)
        #expect(InstallSize(CGSize(width: width, height: 640)) == (size == .wide ? .narrow : size))
    }
}
