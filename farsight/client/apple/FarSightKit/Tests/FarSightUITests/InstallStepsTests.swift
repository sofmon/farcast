import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures
#if os(macOS)
import AppKit
#endif

/// Where these tests take the wizard on from: with a window, or with none.
protocol InstallSeat {
    var model: InstallModel { get }
    var journey: InstallJourney { get }
    func settle() async throws
}

extension InstallSeat {
    func next() async throws {
        journey.next()
        try await settle()
    }

    /// On by the bar's own way alone, on Google Cloud, with a limit of $200
    /// where none is chosen.
    func reach(_ step: InstallStep) async throws {
        for _ in 0..<9 where journey.step < step {
            if journey.step == .cloud, model.flow.draft.cloud == nil { model.edit { $0.draft.cloud = .google } }
            if journey.step == .limit, model.flow.draft.costLimitCents == nil { model.edit { $0.draft.cost = .amount(20_000) } }
            try await next()
        }
        try #require(journey.step == step, "it stopped at \(journey.step)")
    }
}

/// The install's steps before Google, Welcome to Keys, and the bar at the
/// foot: what each says, what it waits for, and what a press does. Rules and
/// words are asked of the journey alone; what is pressed, read or closed is
/// asked of a hosted window, and those are the Mac's tests.
@Suite("Install: the steps before Google") struct InstallStepsTests {
    /// The wizard with no window, at its first step.
    struct Sitting: InstallSeat {
        let model: InstallModel
        let journey: InstallJourney

        var flow: InstallFlow { model.flow }

        /// `flow` is a wizard already somewhere, which asks for nothing by
        /// itself; without one it opens as its window opens it.
        init(_ course: InstallCourse = .smooth, runner: (any InstallRunner)? = nil, at flow: InstallFlow? = nil) async throws {
            model = InstallModel(
                flow: flow ?? InstallFixtures.flow(farcastConfirmed: true, timeZone: "Europe/Amsterdam"),
                runner: runner ?? InstallFixtureRunner(course: course, pace: 0), open: { _ in }, copy: { _ in }
            )
            journey = InstallJourney(model: model)
            journey.reduceMotion = true
            if flow == nil { model.send(.look) }
            try await settle()
        }

        /// The wizard of a window, taken on without it.
        init(_ seat: some InstallSeat) {
            model = seat.model
            journey = seat.journey
        }

        /// Until the run last asked for has answered and the steps have
        /// followed it, as `InstallHosted.settle` waits.
        func settle() async throws {
            var still = 0
            for _ in 0..<4_000 where still < 4 {
                try await Task.sleep(for: .milliseconds(5))
                still = model.flow.running == nil ? still + 1 : 0
            }
            try #require(still == 4, "a run did not answer")
        }
    }

    /// A farcast that holds nothing, and is still finding out what it offers.
    struct Silent: InstallRunner {
        func run(_ command: InstallCommand, secret: Passphrase?, progress: @escaping @Sendable (InstallProgress) -> Void) async -> InstallReply {
            if command != .listing { try? await Task.sleep(for: .seconds(600)) }
            return .listing(InstallListing())
        }
    }

    /// farcast as the fixtures play it, but for the first run of each kind in
    /// `refusals`, which fails so; and for a check it is told to hold.
    actor Refusing: InstallRunner {
        enum Run { case listing, offer, check, setup }

        private let inner: InstallFixtureRunner
        private var refusals: [Run: InstallFailure]
        private var holdsChecks: Bool

        init(_ course: InstallCourse = .smooth, _ refusals: [Run: InstallFailure] = [:], holdsChecks: Bool = false) {
            inner = InstallFixtureRunner(course: course, pace: 0)
            self.refusals = refusals
            self.holdsChecks = holdsChecks
        }

        func letGo() { holdsChecks = false }

        func run(_ command: InstallCommand, secret: Passphrase?, progress: @escaping @Sendable (InstallProgress) -> Void) async -> InstallReply {
            let run: Run? = switch command {
            case .listing: .listing
            case .offer: .offer
            case .check: .check
            case .setup: .setup
            case .show, .verify, .plan, .confirm, .storage, .copyKeys: nil
            }
            while run == .check, holdsChecks { try? await Task.sleep(for: .milliseconds(5)) }
            if let run, let failure = refusals.removeValue(forKey: run) { return .failed(failure) }
            return await inner.run(command, progress: progress)
        }
    }

    /// farcast as the fixtures play it, but that it says once each of
    /// `abilities` of itself, and only when it is let go, before it can
    /// install.
    actor Unable: InstallRunner {
        private let inner: InstallFixtureRunner
        private var abilities: [InstallOffer.Ability]
        private var isHeld: Bool

        init(_ abilities: [InstallOffer.Ability], course: InstallCourse = .smooth, isHeld: Bool = false) {
            inner = InstallFixtureRunner(course: course, pace: 0)
            self.abilities = abilities
            self.isHeld = isHeld
        }

        func letGo() { isHeld = false }

        func run(_ command: InstallCommand, secret: Passphrase?, progress: @escaping @Sendable (InstallProgress) -> Void) async -> InstallReply {
            while command == .offer, isHeld { try? await Task.sleep(for: .milliseconds(5)) }
            let reply = await inner.run(command, progress: progress)
            guard case .offer(var offer) = reply, !abilities.isEmpty else { return reply }
            offer.ability = abilities.removeFirst()
            return .offer(offer)
        }
    }

    /// farcast as the fixtures play it, but for a limit it does not take.
    struct RefusingLimit: InstallRunner {
        let cents: Int
        private let inner = InstallFixtureRunner(pace: 0)

        init(cents: Int) { self.cents = cents }

        func run(_ command: InstallCommand, secret: Passphrase?, progress: @escaping @Sendable (InstallProgress) -> Void) async -> InstallReply {
            if case .check(let inputs) = command, inputs.costLimitCents == cents { return .checked(InstallCheck(limit: .notALimit)) }
            return await inner.run(command, progress: progress)
        }
    }

    // MARK: - What is here already

    @Test("every install this device holds is one line with one next step, what may bill first, and what cannot be removed is not offered to be")
    func entries() async throws {
        let sitting = try await Sitting(.unfinishedInstalls), journey = sitting.journey
        let entries = Dictionary(uniqueKeysWithValues: journey.held.map { ($0.name, $0) })
        #expect(entries.count == 14)
        #expect(entries.mapValues(\.action) == [
            "copper-kettle": "Go on", "early-robin": "Go on", "tin-lantern": "Go on", "misty-garden": "Go on", "velvet-canyon": "Go on", "tidy-compass": "Go on", "wooden-spoon": "Go on",
            "hollow-pine": "What to do", "lost-button": "Remove it", "second-window": "What to do",
            "patient-otter": "Go on", "broken-wheel": "Go on", "half-moon": "Go on", "steady-anchor": "Open it",
        ])
        #expect(entries.filter { $0.value.exit == .remove }.keys.sorted() == ["copper-kettle", "early-robin", "misty-garden", "tidy-compass", "velvet-canyon", "wooden-spoon"])
        #expect(entries.filter { $0.value.exit == .release }.keys.sorted() == ["broken-wheel", "half-moon", "patient-otter", "steady-anchor", "tin-lantern"])
        #expect(Set(journey.held.prefix(5).map(\.name)) == ["patient-otter", "broken-wheel", "half-moon", "steady-anchor", "tin-lantern"])
        for name in ["broken-wheel", "half-moon", "patient-otter"] {
            #expect(entries[name]?.short.contains("bill") == true, "\(name) may bill, and its line does not say so")
        }
        #expect(entries.filter(\.value.isStale).map(\.key) == ["wooden-spoon"])
        // Each one picked is what the bar's button and the help are about.
        for entry in journey.held {
            journey.pick = .held(entry.id)
            let help = journey.help(.welcome)
            #expect(journey.nextName == entry.action && journey.canGoOn, "\(entry.name)")
            #expect(help.title == entry.name && help.text.contains(entry.standing), "\(entry.name)")
            // One alone has storage keys to copy.
            let copies = entry.name == "steady-anchor" ? [KeyCopyWords.openFromStart] : []
            #expect(help.acts.map(\.title) == copies + (entry.exit == nil ? [] : ["Remove it…"]), "\(entry.name)")
            #expect((help.notice != nil) == entry.isStale, "\(entry.name)")
        }
        #expect(entries["wooden-spoon"]?.age == "Begun 9 days ago")
        journey.pick = .new
        #expect(journey.nextName == "Start" && journey.help(.welcome).acts.isEmpty)
        // Whether its storage is open, no file here says, and nobody asked.
        #expect(entries["steady-anchor"]?.standing.contains("is installed") == true && entries["steady-anchor"]?.short.contains("up") == false)

        // Those made another way, or elsewhere: one line each, and never as
        // something that can simply go on.
        let others = try await Sitting(.madeElsewhere).journey.held
        #expect(Dictionary(uniqueKeysWithValues: others.map { ($0.name, $0.action) }) == [
            "amber-mill": "What to do", "silent-harbor": "What to do", "north-window": "Go on", "paper-boat": "Open it",
        ])
        #expect(others.filter { $0.exit == .release }.map(\.name).sorted() == ["amber-mill", "north-window", "paper-boat"])
        for name in ["amber-mill", "silent-harbor"] { #expect(others.first { $0.name == name }?.standing.contains("bills") == true, "\(name)") }
    }

    @Test("a name both recorded and begun is one line, going on where the flow does, and removed as an instance, which farcast alone does then")
    func both() throws {
        var listing = InstallListing(
            instances: [InstanceListing(name: "tin-lantern", status: .provisioning, clusterAsked: false)],
            pending: [PendingInstall(name: "tin-lantern", kind: .install, state: .verified)]
        )
        let entry = try #require(StartEntry.all(listing).first)
        #expect(StartEntry.all(listing).count == 1)
        #expect(entry.resume == InstallResume("tin-lantern", in: listing))
        #expect(entry.exit == .release)
        // farcast releases none beside an install that never was verified.
        listing.pending[0].state = .setupShown
        #expect(StartEntry.all(listing).first?.exit == nil)
        listing.instances[0].clusterAsked = true
        listing.pending = [PendingInstall(name: "tin-lantern", kind: .deviceAdd, state: .setupShown)]
        #expect(StartEntry.all(listing).first?.exit == .release)
        listing.pending = []
        #expect(StartEntry.all(listing).first?.exit == .release)
    }

    @Test("each install gone on with lands where it stopped, and never at a question as if it were new")
    func goesOn() async throws {
        let landings: [(name: String, screen: InstallScreen, step: InstallStep?)] = [
            ("copper-kettle", .google, .google), ("misty-garden", .google, .google), ("wooden-spoon", .google, .google),
            ("velvet-canyon", .cost, .install), ("tidy-compass", .cost, .install), ("tin-lantern", .cost, .install),
            ("patient-otter", .cost, .install), ("broken-wheel", .cost, .install), ("half-moon", .cost, .install),
            ("steady-anchor", .ready, .install),
            // No step: a removal, or why there is nothing to go on with.
            ("early-robin", .abandon, nil), ("lost-button", .abandon, nil), ("hollow-pine", .explain(.unreadable), nil), ("second-window", .explain(.deviceAdd), nil),
        ]
        for (name, screen, step) in landings {
            let sitting = try await Sitting(.unfinishedInstalls), journey = sitting.journey
            journey.pick = .held(try #require(journey.held.first { $0.name == name }).id)
            try await sitting.next()
            #expect(sitting.flow.screen == screen && sitting.flow.name == name, "\(name) went to \(sitting.flow.screen)")
            #expect(journey.isRemoving == (step == nil), "\(name)")
            if let step { #expect(journey.step == step, "\(name) is at \(journey.step)") }
            if screen == .cost {
                let isNew = ["velvet-canyon", "tidy-compass", "tin-lantern"].contains(name)
                #expect(journey.isGoingOn == !isNew, "\(name)")
                if case .held(let failure) = journey.state {
                    #expect(name == "broken-wheel" && failure.kind == .clusterFailed, "\(name): \(failure)")
                } else {
                    #expect(journey.title(.install) == (isNew ? "Install \(name)?" : "Finish \(name)?"))
                }
            }
        }
    }

    @Test("a removal begun from the first step is of the kind its install takes, says a FarCast's ends the billing, and removes nothing by itself")
    func removes() async throws {
        let sitting = try await Sitting(.unfinishedInstalls), journey = sitting.journey
        let held = journey.held
        for entry in held where entry.exit != nil {
            journey.pick = .held(entry.id)
            try #require(journey.help(.welcome).acts.first { $0.title == "Remove it…" }).run()
            try await sitting.settle()
            #expect(sitting.flow.screen == (entry.exit == .release ? .release : .abandon), "\(entry.name)")
            #expect(sitting.flow.name == entry.name)
            if entry.exit == .release {
                // The one that never asked for a cluster has none to end.
                #expect(journey.removalAbout.contains("ends its billing") == (entry.name != "tin-lantern"))
                #expect(journey.removalAbout.contains("There is no cluster to delete at Google") == (entry.name == "tin-lantern"))
            }
            journey.leave()
            try await sitting.settle()
            #expect(journey.step == .welcome && journey.held == held, "\(entry.name) is not as it was")
        }
    }

    /// A device that holds one of each thing the wizard cannot go on with,
    /// and the wizard on the one named.
    static func odd(_ name: String) -> InstallFlow {
        let unreadable = SectionProblem(section: .record, kind: .recordUnreadable, message: "it could not be read")
        let listing = InstallListing(
            instances: [
                InstanceListing(name: "torn-page", problem: unreadable), InstanceListing(name: "last-ember", status: .deleting),
                InstanceListing(name: "far-echo", status: .unknown),
            ],
            pending: [
                PendingInstall(name: "hollow-pine", problem: unreadable), PendingInstall(name: "second-window", kind: .deviceAdd, state: .setupShown),
                PendingInstall(name: "odd-lamp", kind: .install, state: .unknown),
            ]
        )
        var flow = InstallFixtures.flow(farcastConfirmed: true)
        _ = flow.handle(.look)
        _ = flow.receive(.listing(listing), to: .listing)
        return flow
    }

    @Test("what cannot be gone on with says why and what to do about it, and leads back to the start; a removal that stopped half way is taken up again")
    func explains() async throws {
        let ways: [(name: String, says: [String])] = [
            ("hollow-pine", ["a workload identity pool", "pending/hollow-pine"]), ("torn-page", ["a cluster named farcast-torn-page", "To end the billing"]),
            ("second-window", ["Leave it as it is"]), ("odd-lamp", ["from the same release"]), ("far-echo", ["from the same release"]),
        ]
        for (name, says) in ways {
            let sitting = try await Sitting(at: Self.odd(name)), journey = sitting.journey
            sitting.model.send(.goOn(name))
            try await sitting.settle()
            guard case .explain(let reason) = sitting.flow.screen else {
                Issue.record("\(name) went to \(sitting.flow.screen)")
                continue
            }
            #expect(journey.title(.removal).contains(name))
            #expect(!journey.help(.removal).text.joined().isEmpty)
            let words = journey.ways(out: reason).joined(separator: " ")
            for way in says { #expect(words.contains(way), "\(name): \(words)") }
            #expect(journey.actName == "Back to the start" && journey.canAct && !journey.isActDestructive)
            journey.act()
            try await sitting.settle()
            #expect(!journey.isRemoving && journey.step == .welcome, "\(name)")
        }
        let sitting = try await Sitting(at: Self.odd("last-ember"))
        #expect(sitting.journey.held.first { $0.name == "last-ember" }?.exit == nil, "its way on is the removal")
        sitting.model.send(.goOn("last-ember"))
        try await sitting.settle()
        #expect(sitting.flow.screen == .release && sitting.journey.isRemoving)
    }

    @Test("a new install begun beside what is here can be left again, one alone has nowhere to go back to, and one put off waits on the first step")
    func leaves() async throws {
        let beside = try await Sitting(.unfinishedInstalls)
        beside.journey.pick = .new
        try await beside.next()
        #expect(beside.journey.step == .cloud)
        beside.journey.back()
        #expect(beside.journey.step == .welcome && beside.journey.held.isEmpty && beside.journey.canGoBack)
        beside.journey.back()
        try await beside.settle()
        #expect(beside.journey.held.count == 14)

        let alone = try await Sitting()
        #expect(!alone.journey.canGoBack)
        try await alone.reach(.google)
        let name = try #require(alone.flow.name)
        alone.journey.go(to: .welcome)
        let act = try #require(alone.journey.help(.welcome).acts.first)
        #expect(act.title == "Leave it for now")
        act.run()
        try await alone.settle()
        #expect(alone.journey.held.map(\.name) == [name])
        #expect(alone.journey.nextName == "Go on")
        try await alone.next()
        #expect(alone.journey.step == .google && alone.flow.name == name)
    }

    // MARK: - The rules of the choices

    @Test("a read that failed says why on its own step, and is asked again there")
    func asksAgain() async throws {
        func refusal(_ words: String) -> InstallFailure { InstallFailure(kind: .timeout, message: words) }
        let runner = Refusing(.smooth, [
            .listing: refusal("no list"), .offer: refusal("no offer"), .check: refusal("no check"), .setup: refusal("no keys"),
        ])
        let sitting = try await Sitting(runner: runner), journey = sitting.journey
        @MainActor func expect(_ words: String, at step: InstallStep, _ here: SourceLocation = #_sourceLocation) {
            #expect(journey.step == step && journey.trouble?.message == words, "\(journey.step)", sourceLocation: here)
            let notice = journey.help(step).notice
            #expect(notice?.tone == .problem && notice?.text.contains(words) == true, sourceLocation: here)
            #expect(journey.nextName == "Try again" && journey.canGoOn, sourceLocation: here)
        }
        expect("no list", at: .welcome)
        // With nothing held, the offer is asked for by itself.
        try await sitting.next()
        expect("no offer", at: .welcome)
        try await sitting.next()
        try await sitting.reach(.name)
        try await sitting.next()
        expect("no check", at: .name)
        try await sitting.next()
        #expect(journey.step == .keys)
        try await sitting.next()
        expect("no keys", at: .keys)
        try await sitting.next()
        #expect(journey.step == .google)

        // Begun beside others, the offer is still to come when Cloud opens.
        let beside = try await Sitting(runner: Refusing(.unfinishedInstalls, [.offer: refusal("no offer")]))
        beside.journey.pick = .new
        try await beside.next()
        #expect(beside.journey.step == .cloud && beside.journey.trouble != nil && beside.journey.nextName == "Try again")
        try await beside.next()
        #expect(beside.journey.trouble == nil && beside.flow.draft.regionID == "europe-west4")
    }

    @Test("no cloud is named before one is asked for, and none is chosen for the operator: Next waits for one, and one in development is explained and never taken")
    func clouds() async throws {
        let sitting = try await Sitting(), journey = sitting.journey
        // The first step and the bar are for every cloud.
        for pick in [nil, "account", "billing", "browser", "time"] {
            journey.picked[.welcome] = pick
            let help = journey.help(.welcome)
            let said = [journey.title(.welcome), journey.about(.welcome), help.title] + help.text + InstallStep.path.map(\.label)
            #expect(help.address == nil, "a page opens before a cloud is picked")
            #expect(!said.contains { text in ["Google", "Amazon", "Microsoft"].contains { text.contains($0) } }, "\(said)")
        }
        try await sitting.next()
        #expect(journey.step == .cloud && sitting.flow.draft.cloud == nil)
        #expect(!journey.canGoOn && journey.nextName == "Next" && journey.hint?.text == "Pick a cloud to go on")
        for cloud in CloudProvider.allCases where !cloud.isReady {
            journey.explain(cloud.id, on: .cloud, opens: false)
            let help = journey.help(.cloud)
            #expect(help.title == cloud.name && help.text.contains { $0.contains("cannot install it here yet") })
            #expect(sitting.flow.draft.cloud == nil && !journey.canGoOn)
        }
        journey.picked[.cloud] = nil
        sitting.model.edit { $0.draft.cloud = .google }
        // What it costs there, and whom that is paid to, before anything else.
        #expect(journey.help(.cloud).text.first == "FarCast costs about $77.42 a month there. Google bills you directly, and you pay FarCast nothing.")
        #expect(journey.help(.cloud).address == .billing && journey.canGoOn && journey.hint == nil)
        try await sitting.next()
        #expect(journey.step == .place && journey.isDone(.cloud))
        sitting.model.edit { $0.draft.cloud = nil }
        #expect(!journey.isDone(.cloud))
        try await sitting.reach(.name)
        #expect(!journey.canGoOn && journey.hint?.text == "Cloud is not settled yet")
    }

    @Test("a cloud can be picked, and gone on from, while farcast is still finding what it costs")
    func cloudFirst() async throws {
        let model = InstallModel(
            flow: InstallFixtures.flow(farcastConfirmed: true, timeZone: "Europe/Amsterdam"), runner: Silent(), open: { _ in }, copy: { _ in }
        )
        let journey = InstallJourney(model: model)
        journey.reduceMotion = true
        model.send(.look)
        for _ in 0..<4_000 where model.flow.running != .offer { try await Task.sleep(for: .milliseconds(2)) }
        try #require(model.flow.running == .offer && journey.canGoOn)
        journey.next()
        #expect(journey.step == .cloud && !journey.canGoOn && journey.hint?.text == "Pick a cloud to go on")
        model.edit { $0.draft.cloud = .google }
        #expect(journey.canGoOn && journey.help(.cloud).text.first == "Google bills you directly, and you pay FarCast nothing.")
        journey.next()
        #expect(journey.step == .place && !journey.canGoOn && model.flow.draft.cloud == .google)
    }

    @Test("no limit is chosen for the operator: Next waits for one and the word by it says so, and one typed counts once it is an amount")
    func limits() async throws {
        let sitting = try await Sitting(), journey = sitting.journey
        try await sitting.reach(.limit)
        #expect(sitting.flow.draft.cost == .notChosen)
        #expect(!journey.canGoOn && journey.hint?.text == "Pick a limit to go on" && journey.hint?.isWorking == false)
        try await sitting.next()
        #expect(journey.step == .limit, "Next goes on with no limit")
        for (cost, title) in [(InstallDraft.Cost.amount(20_000), "$200 a month"), (.other("150"), "$150 a month"), (.other(" $149.50"), "$149.50 a month")] {
            sitting.model.edit { $0.draft.cost = cost }
            #expect(journey.canGoOn && journey.hint == nil, "\(cost)")
            #expect(journey.help(.limit).title == title)
        }
        for typed in ["", "lots", "0", "-150"] {
            sitting.model.edit { $0.draft.cost = .other(typed) }
            #expect(!journey.canGoOn && journey.hint != nil, "'\(typed)'")
        }
    }

    @Test("what FarCast costs alone and what of it the limit counts are farcast's own figures, and a limit under them is warned about and still taken")
    func belowFloor() async throws {
        let sitting = try await Sitting(), journey = sitting.journey
        try await sitting.reach(.limit)
        let floor = InstallFixtures.floor
        // Nothing pressed yet.
        #expect(journey.help(.limit).text.first?.hasPrefix("FarCast alone costs about $77.42 a month. $40.42 of it counts toward the limit.") == true)
        #expect(journey.about(.limit).contains("The cluster, about $37, storage and traffic are extra."))
        let words = try [floor.meteredCents, floor.meteredCents + 1, floor.totalCents - 1, floor.totalCents].map { cents in
            sitting.model.edit { $0.draft.cost = .amount(cents) }
            let help = journey.help(.limit)
            #expect((help.notice?.tone == .warning) == (cents < floor.totalCents), "\(cents)")
            return try #require(help.text.last)
        }
        #expect(words[0] != words[1], "one its own parts use up says no more than one that leaves some")
        #expect(words[1] == words[2] && words[2] == words[3])

        sitting.model.edit { $0.draft.cost = .other("50") }
        try await sitting.next()
        #expect(journey.step == .name)
        try await sitting.next()
        #expect(sitting.flow.currentCheck?.belowFloor == true)
        #expect(journey.step == .keys, "it was read on its own step, and stops nobody here")
        #expect(sitting.flow.draft.costLimitCents == 5_000)
    }

    @Test("a place that takes only some customers waits for the operator's word, which another place does not keep")
    func restricted() async throws {
        let sitting = try await Sitting(), journey = sitting.journey
        try await sitting.reach(.place)
        #expect(sitting.flow.draft.regionID == "europe-west4" && journey.canGoOn, "the nearest is picked by itself")
        #expect(journey.help(.place).text.first?.contains("time zone") == true, "why it was is not said")
        sitting.model.edit { $0.draft.pick("me-central2") }
        #expect(!journey.canGoOn && journey.hint?.text.contains("billing qualifies") == true)
        #expect(journey.help(.place).title == "Dammam, Saudi Arabia")
        #expect(journey.help(.place).notice?.tone == .warning)
        sitting.model.edit { $0.draft.restrictedAcknowledged = true }
        #expect(journey.canGoOn && journey.hint == nil)
        sitting.model.edit { $0.draft.pick("europe-west3"); $0.draft.pick("me-central2") }
        #expect(!journey.canGoOn)
        sitting.model.edit { $0.draft.pick("europe-west3") }
        #expect(journey.canGoOn && journey.help(.place).notice == nil)
        #expect(journey.help(.place).text.first?.contains("time zone") == false, "it was picked, and not suggested")
    }

    @Test("a project that holds a FarCast already is warned about once, by the project, and then taken")
    func projectInUse() async throws {
        let sitting = try await Sitting(.unfinishedInstalls), journey = sitting.journey
        let used = InstallFixtures.setup(for: InstallInputs(cloud: .google, name: "misty-garden", project: .new, region: "europe-west4", costLimitCents: 20_000), number: 102).project
        journey.pick = .new
        try await sitting.next()
        try await sitting.reach(.name)
        // As the tile does it.
        journey.picked[.name] = "own"
        sitting.model.edit { $0.draft.project = .existing(used) }
        #expect(journey.help(.name).notice == nil)
        try await sitting.next()
        #expect(sitting.flow.currentCheck?.projectInUse == true)
        #expect(journey.step == .name, "it went on before the warning was read")
        let notice = journey.help(.name).notice
        #expect(notice?.tone == .warning && notice?.text.contains("already holds a FarCast") == true)
        try await sitting.next()
        #expect(journey.step == .keys)
    }

    @Test("until the keys are made each choice can be changed; from then on it is shown as it was, says why it stays, and leads to the install's removal")
    func fixed() async throws {
        let sitting = try await Sitting(), journey = sitting.journey
        try await sitting.reach(.cloud)
        // Another cloud read about after the pick changes nothing of it.
        sitting.model.edit { $0.draft.cloud = .google }
        journey.explain(CloudProvider.amazon.id, on: .cloud, opens: false)
        #expect(journey.help(.cloud).title == "Amazon Web Services" && journey.canGoOn)
        try await sitting.reach(.keys)
        journey.go(to: .limit)
        #expect(sitting.flow.screen == .basics && journey.help(.limit).acts.isEmpty && journey.help(.limit).notice == nil)
        sitting.model.edit { $0.draft.cost = .amount(40_000) }
        journey.go(to: .keys)
        try await sitting.settle()
        #expect(journey.step == .keys && journey.nextName == "Make the keys")
        try await sitting.next()
        #expect(journey.step == .google && journey.isFixed && journey.nextName == "Check it")
        let draft = journey.draft
        for step in [InstallStep.cloud, .place, .limit, .name] {
            journey.go(to: step)
            #expect(journey.step == step && sitting.flow.screen == .google, "\(step)")
            #expect(journey.help(step).notice?.text.contains("so it stays") == true, "\(step)")
            #expect(journey.help(step).acts.map(\.title) == ["Remove this install…"], "\(step)")
            #expect(journey.nextName == "Next" && journey.canGoOn, "\(step)")
            if step == .cloud { #expect(journey.help(.cloud).title == "Google Cloud", "the keys are said to be for a cloud only read about") }
        }
        try await sitting.next()
        #expect(journey.step == .keys, "Next goes to the step after, and not to the last one been to")
        #expect(journey.draft == draft && draft.costLimitCents == 40_000)
        journey.go(to: .limit)
        try #require(journey.help(.limit).acts.first).run()
        try await sitting.settle()
        #expect(sitting.flow.screen == .abandon && journey.isRemoving)
    }

    // MARK: - Why the way on is closed

    @Test("on Name a closed Next names the step that waits, and nothing where the refusal stands by the name; a step that wants something again is not ticked")
    func hints() async throws {
        let sitting = try await Sitting(), journey = sitting.journey
        try await sitting.reach(.keys)
        journey.go(to: .place)
        sitting.model.edit { $0.draft.pick("me-central2") }
        #expect(!journey.isDone(.place))
        journey.go(to: .name)
        #expect(journey.step == .name && !journey.canGoOn && journey.hint?.text == "Place is not settled yet")
        sitting.model.edit { $0.draft.pick("europe-west4"); $0.draft.cost = .other("") }
        #expect(journey.hint?.text == "Limit is not settled yet" && journey.isDone(.place) && !journey.isDone(.limit))
        sitting.model.edit { $0.draft.cost = .amount(20_000); $0.draft.name = "" }
        #expect(journey.hint?.text == "It needs a name and a project" && journey.isDone(.limit))
    }

    @Test("a name that is taken is shown at the name, from wherever Keys was pressed")
    func taken() async throws {
        let sitting = try await Sitting(.unfinishedInstalls), journey = sitting.journey
        journey.pick = .new
        try await sitting.next()
        try await sitting.reach(.keys)
        journey.go(to: .name)
        sitting.model.edit { $0.draft.name = "misty-garden" }
        journey.go(to: .place)
        journey.go(to: .keys)
        try await sitting.settle()
        #expect(journey.step == .name && !journey.canGoOn && journey.hint == nil)
        #expect(sitting.flow.currentCheck?.name == .taken)
    }
}

#if os(macOS)
extension InstallHosted: InstallSeat {}

/// One reading of the window, as VoiceOver is told of it. Much is asked of
/// one reading, since each takes a tenth of a second.
private struct Seen {
    struct Thing {
        let element: AnyObject
        var role: String
        var label: String
        var value: String
        var isEnabled: Bool
        var isSelected: Bool
    }

    var all: [Thing]

    var buttons: [Thing] { all.filter { $0.role == NSAccessibility.Role.button.rawValue } }
    var fields: [Thing] { all.filter { $0.role == NSAccessibility.Role.textField.rawValue } }
    /// The bar's eight, in their order.
    var chips: [Thing] {
        let labels = InstallStep.path.flatMap { step in ["this step", "done", "seen", "to come"].map { "\(step.label), \($0)" } }
        return buttons.filter { labels.contains($0.label) }
    }

    func says(_ text: String) -> Bool { all.contains { $0.label.contains(text) || $0.value.contains(text) } }

    /// The first button whose label begins so.
    func button(_ label: String, _ here: SourceLocation = #_sourceLocation) throws -> Thing {
        try #require(buttons.first { $0.label.hasPrefix(label) }, "'\(label)' among \(buttons.map(\.label))", sourceLocation: here)
    }
}

private extension InstallHosted {
    func seen() throws -> Seen {
        var all: [Seen.Thing] = []
        // Some of AppKit's own children answer none of these, and raise an
        // exception when asked.
        let keys = ["accessibilityChildren", "accessibilityLabel", "accessibilityRole", "accessibilityValue"].map(NSSelectorFromString)
        func walk(_ element: AnyObject, depth: Int) {
            guard depth < 16 else { return }
            for child in HitTestTests.Tree.children(element) where keys.allSatisfy({ (child as? NSObject)?.responds(to: $0) == true }) {
                func flag(_ name: String) -> Bool {
                    (child as? NSObject)?.responds(to: NSSelectorFromString("isAccessibility\(name)")) == true && child.value(forKey: "accessibility\(name)") as? Bool == true
                }
                all.append(Seen.Thing(
                    element: child, role: HitTestTests.Tree.role(child), label: HitTestTests.Tree.label(child),
                    value: child.value(forKey: "accessibilityValue") as? String ?? "", isEnabled: flag("Enabled"), isSelected: flag("Selected")
                ))
                walk(child, depth: depth + 1)
            }
        }
        try HitTestTests.asAssistiveClient {
            tree.host.settle()
            walk(tree.host.root, depth: 0)
        }
        return Seen(all: all)
    }

    /// What the window says after `act` and any run it began. The window is
    /// drawn once, at the end, with no slide to wait out: it took this Mac's
    /// own setting for that as it opened.
    @discardableResult
    func after(_ act: () async throws -> Void) async throws -> Seen {
        journey.reduceMotion = true
        try await act()
        try await InstallStepsTests.Sitting(self).settle()
        try #require(journey.flight == nil)
        return try seen()
    }

    /// Presses a thing just read: a place's tile and its line in the list
    /// begin alike, and an open help closes from two places, so a label's
    /// beginning does not always say which.
    @discardableResult
    func press(_ thing: Seen.Thing) async throws -> Seen {
        try await after { try HitTestTests.asAssistiveClient { _ = thing.element.accessibilityPerformPress?() } }
    }

    @discardableResult
    func edit(_ change: (inout InstallFlow) -> Void) async throws -> Seen { try await after { model.edit(change) } }

    /// On as `reach` goes. Each step come to takes a second to draw, so
    /// those on the way are not.
    @discardableResult
    func skip(to step: InstallStep) async throws -> Seen { try await after { try await InstallStepsTests.Sitting(self).reach(step) } }

    /// Escape, as the window is given it; whether anything took it.
    func escape() throws -> Bool {
        let key = try #require(NSEvent.keyEvent(
            with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: tree.host.window.windowNumber, context: nil,
            characters: "\u{1b}", charactersIgnoringModifiers: "\u{1b}", isARepeat: false, keyCode: 53
        ))
        return tree.host.window.performKeyEquivalent(with: key)
    }
}
#endif

/// The steps pressed.
extension InstallStepsTests {
    @Test(
        "an unusable farcast says why and cannot be picked; a usable one is picked, which runs nothing, and then checked",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func finder() async throws {
        #if os(macOS)
        let hosted = try await InstallHosted(farcastConfirmed: false), model = hosted.model
        #expect(model.flow.farcast == nil, "none is picked for the operator")
        var seen = try hosted.seen()
        #expect(try !seen.button("Check it").isEnabled && seen.says("Pick a copy to go on"))
        let refused = InstallFixtures.candidates.filter { !$0.isUsable }
        #expect(refused.count == 2)
        for candidate in refused {
            let line = try seen.button(candidate.path)
            #expect(line.label.contains("Cannot be used: it ") && !line.isEnabled, "\(line.label)")
            seen = try await hosted.press(line)
            #expect(model.flow.farcast == nil, "\(candidate.path)")
        }
        seen = try await hosted.press(seen.button(InstallFixtureProbe.farcast))
        #expect(model.flow.farcast == InstallFixtureProbe.farcast)
        #expect(!model.flow.isFarcastConfirmed && model.flow.listing == nil, "a pick runs nothing")
        #expect(try seen.button(InstallFixtureProbe.farcast).isSelected)
        seen = try await hosted.press(seen.button("Check it"))
        #expect(model.flow.isFarcastConfirmed)
        #expect(try seen.button("Start").isEnabled)
        #endif
    }

    @Test("a farcast that says it cannot install brings whoever went on already back to the first step, and says why once")
    func cannotInstallSaid() async throws {
        let farcast = Unable([.noSource, .noSource], isHeld: true)
        let sitting = try await Sitting(runner: farcast, at: InstallFixtures.flow(farcastConfirmed: true)), model = sitting.model, journey = sitting.journey
        model.send(.look)
        for _ in 0..<4_000 where model.flow.running != .offer { try await Task.sleep(for: .milliseconds(5)) }
        journey.next()
        #expect(journey.step == .cloud && model.flow.screen == .basics)
        await farcast.letGo()
        try await sitting.settle()
        let why = try #require(FarcastWords.why(.noSource))
        #expect(journey.step == .welcome && model.flow.screen == .before)
        #expect(journey.spoken == "\(FarcastWords.cannotInstall). \(why)")
        #expect(journey.title(.welcome) == FarcastWords.cannotInstall && journey.nextName == "Try again" && journey.canGoOn)
        #expect(!journey.canShow(.keys))
        journey.go(to: .cloud)
        try await sitting.settle()
        #expect(journey.step == .welcome, "the bar goes past it")
        // The second is no better, and the third installs.
        journey.next()
        try await sitting.settle()
        #expect(model.flow.cannotInstall == .noSource)
        journey.next()
        try await sitting.settle()
        #expect(model.flow.cannotInstall == nil && journey.title(.welcome) == "Your own FarCast" && journey.nextName == "Start")
        journey.next()
        #expect(journey.step == .cloud)
    }

    @Test(
        "the first step of a farcast that cannot install says which one, why, and how one that can is built, and goes back to what is here",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func cannotInstallShown() async throws {
        #if os(macOS)
        let farcast = Unable([.fromCheckout], course: .unfinishedInstalls)
        let hosted = try await InstallHosted(
            InstallModel(flow: InstallFixtures.flow(farcastConfirmed: true), runner: farcast, open: { _ in }, copy: { _ in })
        ), journey = hosted.journey
        #expect(journey.held.count > 1)
        var seen = try await hosted.press(hosted.seen().button("Start a new one"))
        seen = try await hosted.press(#require(seen.buttons.first { $0.label == "Start" }))
        let why = try #require(FarcastWords.why(.fromCheckout)), path = try #require(hosted.model.flow.farcast)
        for words in [FarcastWords.cannotInstall, path, why, FarcastWords.stillReads] + FarcastWords.howToBuild {
            #expect(seen.says(words), "\(words)")
        }
        #expect(try seen.button("Try again").isEnabled)
        seen = try await hosted.press(seen.button("Back"))
        #expect(journey.held.count > 1 && hosted.model.flow.screen == .start, "what is here is shut out too")
        #endif
    }

    @Test("an install not finished is gone on with once farcast has said that it can, and the button waits for that and says so")
    func asksWhetherItCanFinish() async throws {
        let farcast = Unable([.carried], course: .unfinishedInstalls, isHeld: true)
        let sitting = try await Sitting(runner: farcast), model = sitting.model, journey = sitting.journey
        journey.pick = .held(try #require(journey.held.first { $0.name == "copper-kettle" }).id)
        #expect(journey.nextName == "Go on" && journey.canGoOn && journey.hint == nil)
        journey.next()
        #expect(model.flow.running == .offer && journey.step == .welcome && !journey.canGoOn)
        #expect(try #require(journey.hint).isWorking && journey.hint?.text.contains("whether it can finish this") == true)
        // Another one of the list is not what it is asked about.
        journey.pick = .held(try #require(journey.held.first { $0.name == "patient-otter" }).id)
        #expect(journey.canGoOn && journey.hint == nil)
        journey.pick = .held(try #require(journey.held.first { $0.name == "copper-kettle" }).id)
        await farcast.letGo()
        try await sitting.settle()
        #expect(model.flow.screen == .google && model.flow.name == "copper-kettle" && journey.step == .google)
    }

    @Test("a farcast that cannot finish an install says so before anything is pasted, of that install, and leaves its removal", .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac))
    func cannotFinishShown() async throws {
        #if os(macOS)
        let farcast = Unable([.noSource], course: .unfinishedInstalls)
        let hosted = try await InstallHosted(
            InstallModel(flow: InstallFixtures.flow(farcastConfirmed: true), runner: farcast, open: { _ in }, copy: { _ in })
        ), journey = hosted.journey
        journey.pick = .held(try #require(journey.held.first { $0.name == "copper-kettle" }).id)
        try await hosted.settle()
        var seen = try await hosted.press(hosted.seen().button("Go on"))
        for words in [FarcastWords.cannotInstall, "copper-kettle needs another one to go on.", try #require(FarcastWords.why(.noSource)), FarcastWords.staysAsItIs] + FarcastWords.howToBuild {
            #expect(seen.says(words), "\(words)")
        }
        #expect(!seen.says(FarcastWords.stillReads) && hosted.model.flow.setup == nil, "that is said of a new install")
        seen = try await hosted.press(seen.button("Back"))
        journey.pick = .held(try #require(journey.held.first { $0.name == "copper-kettle" }).id)
        #expect(journey.canGoOn && journey.help(.welcome).acts.map(\.title) == ["Remove it…"])
        // It is not asked again, and one that may bill is gone on with.
        journey.next()
        #expect(hosted.model.flow.screen == .before && hosted.model.flow.running == nil && journey.nextName == "Try again")
        journey.back()
        try await hosted.settle()
        journey.pick = .held(try #require(journey.held.first { $0.name == "patient-otter" }).id)
        journey.next()
        try await hosted.settle()
        #expect(hosted.model.flow.plan?.instance == "patient-otter")
        #endif
    }

    /// Two copies of farcast behind one runner, as the app has it. Each check
    /// waits until it is let go of: the first then lists, and the second is
    /// refused.
    actor TwoCopies: InstallRunner {
        private var isFree = [false, false]
        private(set) var begun = 0
        private(set) var done = 0

        func letGo(_ check: Int) { isFree[check] = true }

        func run(_ command: InstallCommand, secret: Passphrase?, progress: @escaping @Sendable (InstallProgress) -> Void) async -> InstallReply {
            let mine = begun
            begun += 1
            while !isFree[mine] { try? await Task.sleep(for: .milliseconds(5)) }
            done += 1
            return mine == 0 ? .listing(InstallListing()) : .failed(InstallFailure(kind: .versionSkew, message: "another release"))
        }

        /// Until so many have begun and so many are done, and the wizard had
        /// the time to hear of it.
        func wait(begun: Int, done: Int) async throws {
            for _ in 0..<4_000 where self.begun < begun || self.done < done { try await Task.sleep(for: .milliseconds(5)) }
            try #require(self.begun == begun && self.done == done)
            try await Task.sleep(for: .milliseconds(50))
        }
    }

    @Test("what one copy of farcast answers late does not confirm the copy picked since, whichever of the two answers first", arguments: [[0, 1], [1, 0]])
    func lateCopy(_ order: [Int]) async throws {
        let copies = ["/opt/homebrew/bin/farcast", "/usr/local/bin/farcast"], farcast = TwoCopies()
        let flow = InstallFlow(timeZone: "Europe/Amsterdam", farcast: nil, candidates: copies.map { FarcastCandidate(path: $0) })
        let sitting = try await Sitting(runner: farcast, at: flow), model = sitting.model
        model.send(.pickFarcast(copies[0]))
        model.send(.checkFarcast)
        try await farcast.wait(begun: 1, done: 0)
        model.send(.pickFarcast(copies[1]))
        model.send(.checkFarcast)
        try await farcast.wait(begun: 2, done: 0)
        await farcast.letGo(order[0])
        try await farcast.wait(begun: 2, done: 1)
        // The second one's own answer counts, and the first one's never does.
        #expect(!model.flow.isFarcastConfirmed && (model.flow.running == .listing) == (order[0] == 0))
        await farcast.letGo(order[1])
        try await farcast.wait(begun: 2, done: 2)
        #expect(!model.flow.isFarcastConfirmed && model.flow.failure?.kind == .versionSkew && model.flow.running == nil && model.flow.farcast == copies[1])
    }

    @Test(
        "the first step says what it takes and names no cloud, and a press explains a thing; the bar says of every step whether it is this one, done, seen or to come",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func bar() async throws {
        #if os(macOS)
        let prototype = InstallPrototype(courses: [], course: "", play: { _ in }, lines: InstallFixtures.cloudShellLines)
        let hosted = try await InstallHosted(prototype: prototype), journey = hosted.journey
        var seen = try hosted.seen()
        #expect(seen.says(InstallPrototypeTools.words), "nothing says that none of it is real")
        #expect(seen.says("How it goes"))
        for thing in ["A cloud account, The one that pays", "Billing, Straight from the provider", "Your browser, For one paste", "20 minutes, "] {
            let button = try seen.button(thing)
            #expect(button.isEnabled && button.element.value(forKey: "accessibilityHelp") as? String == "Explains it", "\(thing)")
        }
        #expect(seen.chips.map(\.label) == ["Welcome, this step"] + ["Cloud", "Place", "Limit", "Name", "Keys", "Connect", "Install"].map { "\($0), to come" })
        #expect(seen.chips.filter(\.isEnabled).map(\.label) == ["Welcome, this step"])
        #expect(seen.chips.filter(\.isSelected).map(\.label) == ["Welcome, this step"])
        #expect(try !seen.button("Back").isEnabled)
        seen = try await hosted.press(seen.button("Limit, to come"))
        #expect(journey.step == .welcome)
        seen = try await hosted.press(seen.button("Billing"))
        #expect(seen.says("you pay FarCast nothing") && !seen.says("Google") && !seen.buttons.contains { $0.label.hasPrefix("Open ") })
        seen = try await hosted.press(seen.button("Billing"))
        #expect(seen.says("How it goes") && !seen.says("you pay FarCast nothing"))

        seen = try await hosted.skip(to: .keys)
        #expect(try seen.button("Make the keys").isEnabled)
        #expect(seen.buttons.allSatisfy { !$0.label.isEmpty })
        seen = try await hosted.press(seen.button("Limit, done"))
        #expect(journey.step == .limit)
        #expect(seen.chips.map(\.label) == [
            "Welcome, done", "Cloud, done", "Place, done", "Limit, this step", "Name, done", "Keys, seen", "Connect, to come", "Install, to come",
        ])
        #expect(seen.chips.filter { !$0.isEnabled }.map(\.label) == ["Connect, to come", "Install, to come"])
        #expect(try seen.button("Limit, this step").isSelected && !seen.button("Keys, seen").isSelected)
        seen = try await hosted.press(seen.button("Connect, to come"))
        #expect(journey.step == .limit)
        try await hosted.press(seen.button("Keys, seen"))
        #expect(journey.step == .keys)
        #endif
    }

    @Test(
        "several installs are a line each and one of them is picked; one alone is gone on with by its name, and the steps its choices were made on, not known here, cannot be gone to",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func welcomeBack() async throws {
        #if os(macOS)
        let several = try await InstallHosted(.unfinishedInstalls)
        var seen = try several.seen()
        #expect(seen.says("Welcome back"))
        for entry in several.journey.held {
            let line = "\(entry.name), \(entry.short)\(entry.isStale ? ", A week old or more" : "")"
            #expect(seen.buttons.contains { $0.label == line }, "\(line) among \(seen.buttons.map(\.label))")
        }
        #expect(try seen.button("broken-wheel").isSelected && !seen.button("lost-button").isSelected)
        seen = try await several.press(seen.button("lost-button"))
        #expect(several.journey.entry?.name == "lost-button")
        #expect(try !seen.button("broken-wheel").isSelected && seen.button("lost-button").isSelected)
        #expect(seen.buttons.contains { $0.label == "Remove it" } && !seen.buttons.contains { $0.label == "Remove it…" })
        seen = try await several.press(seen.button("misty-garden"))
        try await several.press(seen.button("Remove it…"))
        #expect(several.model.flow.screen == .abandon && several.model.flow.name == "misty-garden")

        let left = try await Sitting()
        try await left.reach(.google)
        left.model.send(.home)
        try await left.settle()
        let one = try await InstallHosted(left.model)
        seen = try one.seen()
        #expect(try seen.button("Go on with quiet-harbor").isSelected)
        seen = try await one.press(seen.button("Start a new one"))
        #expect(try seen.button("Start a new one").isSelected && one.journey.nextName == "Start")
        seen = try await one.press(seen.button("Go on with quiet-harbor"))
        seen = try await one.press(try #require(seen.buttons.first { $0.label == "Go on" }))
        #expect(one.journey.step == .google)
        #expect(seen.chips.filter(\.isEnabled).map(\.label) == ["Welcome, done", "Connect, this step"])
        one.journey.back()
        #expect(one.journey.step == .welcome)
        #endif
    }

    @Test(
        "every place is in the list with its country and ID, a press picks it there or among the four nearest, and one that takes only some customers asks for a word first",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func places() async throws {
        #if os(macOS)
        let hosted = try await InstallHosted(), model = hosted.model
        var seen = try await hosted.skip(to: .place)
        #expect(!hosted.journey.listsPlaces, "it opens on the map")
        // The four nearest, the suggested one first, and none restricted.
        let near = ["Eemshaven, Netherlands", "Frankfurt, Germany", "St. Ghislain, Belgium", "Berlin, Germany"]
        #expect(seen.buttons.map(\.label).filter(near.contains) == near)
        #expect(try seen.buttons.first { $0.label == near[0] }?.isSelected == true && seen.button("Next").isEnabled)
        seen = try await hosted.press(try #require(seen.buttons.first { $0.label == near[1] }))
        #expect(model.flow.draft.regionID == "europe-west3")
        seen = try await hosted.press(seen.button("List"))
        #expect(seen.says("Every place") && seen.says(InstallFixtures.catalogue.asOf) && seen.says("farcast install --region"))
        for region in InstallFixtures.catalogue.regions {
            let state = region.access == .open ? region.id == "europe-west3" ? "selected" : "" : "invoiced billing only"
            #expect(seen.buttons.filter { $0.label == RegionWords.spoken(region) }.map(\.value) == [state], "\(region.id)")
        }
        #expect(seen.buttons.allSatisfy { !$0.label.isEmpty })
        seen = try await hosted.press(seen.button("Dammam, Saudi Arabia"))
        #expect(model.flow.draft.regionID == "me-central2")
        #expect(try seen.says("Google opens Dammam only to customers on invoiced billing") && !seen.button("Next").isEnabled)
        let word = try #require(seen.all.first { $0.role == NSAccessibility.Role.checkBox.rawValue })
        #expect(word.label.contains(RegionWords.qualifies))
        seen = try await hosted.press(word)
        #expect(try model.flow.draft.restrictedAcknowledged && seen.button("Next").isEnabled)
        #endif
    }

    @Test(
        "at Limit no amount is picked and Next is closed, with what the limit leaves out already on the screen; an amount pressed is the one picked, until another is typed",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func limitPressed() async throws {
        #if os(macOS)
        let hosted = try await InstallHosted(), model = hosted.model
        var seen = try await hosted.skip(to: .limit)
        @MainActor func amounts() -> [Bool] { seen.buttons.filter { $0.label.hasPrefix("$") }.map(\.isSelected) }
        #expect(amounts() == [false, false, false])
        #expect(try seen.says("Pick a limit to go on") && !seen.button("Next").isEnabled)
        #expect(seen.says("The cluster, about $37, storage and traffic are extra."))
        #expect(seen.says("FarCast alone costs about $77.42 a month. $40.42 of it counts toward the limit."))
        #expect(seen.buttons.allSatisfy { !$0.label.isEmpty })
        seen = try await hosted.press(seen.button("$200"))
        #expect(model.flow.draft.cost == .amount(20_000) && amounts() == [false, true, false])
        #expect(try seen.button("Next").isEnabled && !seen.says("Pick a limit to go on"))
        seen = try await hosted.edit { $0.draft.cost = .other("50") }
        #expect(amounts() == [false, false, false] && seen.fields.map(\.value) == ["50"])
        #expect(try seen.says(CostWords.belowFloor) && seen.button("Next").isEnabled)
        #endif
    }

    @Test(
        "a name that cannot be used says why until it is changed, and can be typed on while farcast checks it; an own project needs its ID, and a new one forgets it",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func names() async throws {
        #if os(macOS)
        let runner = Refusing(.unfinishedInstalls, [.setup: InstallFailure(kind: .nameTaken, message: "taken")], holdsChecks: true)
        let model = InstallModel(flow: InstallFixtures.flow(farcastConfirmed: true), runner: runner, open: { _ in }, copy: { _ in })
        let hosted = try await InstallHosted(model), journey = hosted.journey
        let taken = "already holds a FarCast or an install of that name"
        journey.pick = .new
        var seen = try await hosted.skip(to: .name)
        #expect(seen.fields.isEmpty && seen.says(model.flow.draft.name), "a suggested name is not typed")
        seen = try await hosted.press(seen.button("Type my own"))
        #expect(seen.fields.map(\.value) == [model.flow.draft.name])
        #expect(seen.buttons.allSatisfy { !$0.label.isEmpty })

        // One that is in use, with farcast still at its answer.
        model.edit { $0.draft.name = "misty-garden" }
        journey.next()
        seen = try hosted.seen()
        #expect(try seen.says("Checking the name…") && !seen.button("Next").isEnabled)
        #expect(seen.fields.map(\.isEnabled) == [true], "the check takes the keyboard from the name")
        await runner.letGo()
        seen = try await hosted.after {}
        #expect(try journey.step == .name && seen.says(taken) && !seen.button("Next").isEnabled)
        for (name, says) in [("farcast-mine", "cannot begin with"), ("My Cloud", "lowercase letters"), ("", "It needs a name.")] {
            seen = try await hosted.edit { $0.draft.name = name }
            #expect(try seen.says(says) && !seen.says(taken) && !seen.button("Next").isEnabled, "'\(name)'")
        }
        seen = try await hosted.press(seen.button("Another"))
        #expect(try seen.fields.isEmpty && !seen.says("It needs a name.") && seen.button("Next").isEnabled)

        #expect(model.flow.draft.project == .new)
        seen = try await hosted.press(seen.button("One I have"))
        #expect(try seen.button("Open your projects in your browser").isEnabled && !seen.button("Next").isEnabled)
        #expect(!seen.says("That is"), "an empty field is no mistake yet")
        let pasted: [(id: String, says: String?)] = [
            ("123456789012", "That is the project number."), ("My Example Project", "That is the project's name."), ("my-example-project", nil),
        ]
        for (id, says) in pasted {
            seen = try await hosted.edit { $0.draft.project = .existing(id) }
            #expect(seen.fields.map(\.value) == [id])
            #expect(seen.says(says ?? id) && seen.says("That is") == (says != nil), "\(id)")
            #expect(try seen.button("Next").isEnabled == (says == nil), "\(id)")
        }
        seen = try await hosted.press(seen.button("A new project"))
        #expect(model.flow.draft.project == .new && seen.fields.isEmpty)
        seen = try await hosted.press(seen.button("One I have"))
        #expect(model.flow.draft.project == .existing(""))
        try await hosted.press(seen.button("A new project"))

        // Taken between the check and the keys, and so back here from Keys.
        try await InstallStepsTests.Sitting(hosted).reach(.keys)
        seen = try await hosted.after { journey.next() }
        #expect(journey.step == .name && seen.says(taken))
        seen = try await hosted.press(seen.button("Another"))
        #expect(try !seen.says(taken) && seen.button("Next").isEnabled)
        #endif
    }

    @Test(
        "a limit farcast does not take is said on the step its check ran from, until another is chosen",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func limitRefused() async throws {
        #if os(macOS)
        let flow = InstallFixtures.flow(farcastConfirmed: true, timeZone: "Europe/Amsterdam")
        let hosted = try await InstallHosted(InstallModel(flow: flow, runner: RefusingLimit(cents: 20_000), open: { _ in }, copy: { _ in }))
        var seen = try await hosted.skip(to: .name)
        #expect(try !seen.says(ChoiceWords.notALimit) && seen.button("Next").isEnabled)
        seen = try await hosted.after { hosted.journey.next() }
        #expect(try hosted.journey.step == .name && seen.says(ChoiceWords.notALimit) && !seen.button("Next").isEnabled)
        seen = try await hosted.edit { $0.draft.cost = .amount(40_000) }
        #expect(try !seen.says(ChoiceWords.notALimit) && seen.button("Next").isEnabled)
        #endif
    }

    @Test(
        "the bar fits the narrowest window that has it: no step is squeezed, and Back and Next stand clear of the window's edges",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac), arguments: [InstallStep.welcome, .keys, .google]
    )
    func barFits(_ step: InstallStep) async throws {
        #if os(macOS)
        // Beside it a window of the same kind, with room to spare.
        var widths: [[CGFloat]] = []
        for width in [660.0, 1000] {
            let hosted = try await InstallHosted(size: CGSize(width: width, height: 860))
            let seen = try await hosted.skip(to: step)
            let frames = seen.chips.map { HitTestTests.Tree.frame($0.element) }
            try #require(frames.count == InstallStep.path.count)
            widths.append(frames.map(\.width))
            let window = hosted.tree.host.window.frame
            let ends = try [seen.button("Back"), seen.button(try #require(hosted.journey.nextName))].map { HitTestTests.Tree.frame($0.element) }
            #expect(ends[0].minX >= window.minX + 14 && ends[1].maxX <= window.maxX - 14, "\(ends) in \(window)")
            #expect(zip(frames, frames.dropFirst()).allSatisfy { $0.maxX <= $1.minX }, "\(frames)")
        }
        #expect(zip(widths[0], widths[1]).allSatisfy { abs($0 - $1) < 0.5 }, "\(widths)")
        #endif
    }

    @Test(
        "Cloud shows all three, each with where it stands; a press takes the one that is ready, and says of another that it is in development",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac), arguments: ["1440x900", "393x852"]
    )
    func cloudCards(_ window: String) async throws {
        #if os(macOS)
        let hosted = try await InstallHosted(size: try InstallWalkTests.size(window)), (model, journey) = (hosted.model, hosted.journey)
        var seen = try await hosted.press(hosted.seen().button("Start"))
        try #require(journey.step == .cloud)
        // Read as its owner's name and the service's, or, in a row, whole.
        let cards = window == "393x852"
            ? ["Google Cloud, Ready to use, about $77.42 a month", "Amazon Web Services, In development", "Microsoft Azure, In development"]
            : ["Google, Cloud, Ready to use", "Amazon, Web Services, In development", "Microsoft, Azure, In development"]
        #expect(seen.buttons.map(\.label).filter(cards.contains) == cards && seen.buttons.filter(\.isSelected).map(\.label) == ["Cloud, this step"])
        #expect(try !seen.button("Next").isEnabled)
        seen = try await hosted.press(seen.button(cards[1]))
        #expect(seen.says("you cannot install it here yet") && model.flow.draft.cloud == nil && journey.isHelpOpen == (window == "393x852"))
        #expect(try !seen.button("Next").isEnabled)
        if journey.isHelpOpen { seen = try await hosted.press(seen.button("Close the explanation")) }
        seen = try await hosted.press(seen.button(cards[0]))
        #expect(try model.flow.draft.cloud == .google && seen.button(cards[0]).isSelected && seen.button("Next").isEnabled)
        #expect(!seen.says("you cannot install it here yet"))
        // What it costs there is beside it, or behind the (?).
        if window == "393x852" { seen = try await hosted.press(seen.button("Explain this step")) }
        #expect(try seen.says("Google bills you directly") && seen.button("Open billing in your browser").isEnabled)
        #endif
    }

    @Test(
        "Keys names the five choices that cannot be changed after it, each a way back to it; once the keys are made they are shown and take no press",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func keys() async throws {
        #if os(macOS)
        let hosted = try await InstallHosted(), (model, journey) = (hosted.model, hosted.journey)
        // The places as their list: the map has tests of its own.
        journey.listsPlaces = true
        var seen = try await hosted.skip(to: .keys)
        #expect(seen.says("After this, these five cannot be changed."))
        let facts = ["Cloud, Google Cloud", "Place, Eemshaven", "Limit, $200 a month", "Name, quiet-harbor", "Project, a new one"]
        #expect(seen.buttons.map(\.label).filter(facts.contains) == facts)
        seen = try await hosted.press(seen.button(facts[1]))
        #expect(journey.step == .place && model.flow.screen == .basics)
        #expect(try seen.button("Frankfurt, Germany").isEnabled)

        try await Sitting(hosted).reach(.google)
        let draft = journey.draft
        seen = try await hosted.after { journey.go(to: .keys) }
        #expect(seen.says("Made for these five, which stay as they are.") && !seen.says("After this"))
        seen = try await hosted.press(seen.button(facts[4]))
        let closed: [(step: InstallStep, choices: [String])] = [
            (.name, ["A new project", "One I have"]), (.limit, ["$100", "$400"]), (.place, ["Frankfurt, Germany", "Dammam, Saudi Arabia"]), (.cloud, ["Google, Cloud", "Microsoft, Azure"]),
        ]
        for (step, choices) in closed {
            if step != .name { seen = try await hosted.after { journey.go(to: step) } }
            #expect(journey.step == step)
            #expect(try seen.says("The keys were made for this choice, so it stays.") && seen.button("Remove this install…").isEnabled, "\(step)")
            #expect(seen.fields.allSatisfy { !$0.isEnabled }, "\(step)")
            for choice in choices {
                #expect(try !seen.button(choice).isEnabled, "\(choice)")
                seen = try await hosted.press(seen.button(choice))
            }
        }
        #expect(journey.draft == draft && model.flow.draft == draft)
        #endif
    }

    @Test(
        "in a phone's window the help waits behind the (?), opens over the choices, and the X or Escape closes it; a warning and what the limit leaves out need no press",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func phone() async throws {
        #if os(macOS)
        let hosted = try await InstallHosted(size: InstallHosted.sizes[3]), journey = hosted.journey
        var seen = try hosted.seen()
        #expect(try !seen.says("How it goes") && seen.button("Billing").isEnabled)
        // It closes from itself, and from the title over it.
        for which in 0..<2 {
            seen = try await hosted.press(seen.button("Explain this step"))
            #expect(seen.says("How it goes"))
            #expect(!seen.buttons.contains { $0.label.hasPrefix("Billing") }, "what the help covers is still read")
            let closes = seen.buttons.filter { $0.label == "Close the explanation" }
            try #require(closes.count == 2)
            seen = try await hosted.press(closes[which])
            #expect(!journey.isHelpOpen && !seen.says("How it goes"))
        }
        seen = try await hosted.press(seen.button("Billing"))
        #expect(seen.says("you pay FarCast nothing"))
        let isTaken = try hosted.escape()
        seen = try hosted.seen()
        #expect(try isTaken && !journey.isHelpOpen && !seen.says("you pay FarCast nothing") && seen.button("Billing").isEnabled)
        // The step's own again, and not the thing last pressed.
        seen = try await hosted.press(seen.button("Explain this step"))
        #expect(seen.says("How it goes"))

        seen = try await hosted.skip(to: .limit)
        #expect(!journey.isHelpOpen, "the help follows to the next step")
        #expect(seen.says("The cluster, about $37, storage and traffic are extra.") && !seen.says(CostWords.belowFloor))
        #expect(seen.chips.map(\.label).prefix(4) == ["Welcome, done", "Cloud, done", "Place, done", "Limit, this step"])
        seen = try await hosted.edit { $0.draft.cost = .other("50") }
        #expect(seen.says(CostWords.belowFloor), "the warning is behind the (?)")
        #endif
    }

    // MARK: - What VoiceOver is told

    @Test(
        "VoiceOver reads each group of panes whole and the bar after them, no picture by its name, every field by what it is for, and as selected only what is chosen",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac), arguments: ["1440x900", "1100x700", "393x852"]
    )
    func spoken(_ window: String) async throws {
        #if os(macOS)
        let hosted = try await InstallHosted(size: try InstallWalkTests.size(window)), journey = hosted.journey
        var seen = try hosted.seen()
        let read = seen.all.map { $0.label.isEmpty ? $0.value : $0.label }
        let tiles = read.indices.filter { at in ["A cloud account", "Billing", "Your browser", "20 minutes"].contains { read[at].hasPrefix("\($0), ") } }
        try #require(tiles.count == 4)
        // With its element for each tile, nothing else stands between them.
        for at in tiles[0]...tiles[3] where !tiles.contains(at) { #expect(!read[at].hasPrefix("How it goes") && !read[at].hasPrefix("Paste one text"), "\(read)") }
        let title = try #require(read.firstIndex(of: "Your own FarCast")), back = try #require(read.firstIndex(of: "Back"))
        #expect(title < tiles[0] && tiles[3] < back, "\(read)")

        for step in [InstallStep.welcome, .cloud, .limit, .name, .keys] {
            seen = try await hosted.skip(to: step)
            #expect(seen.all.filter { $0.role == NSAccessibility.Role.image.rawValue && !$0.label.isEmpty }.map(\.label) == [], "\(step)")
            #expect(seen.chips.filter(\.isSelected).map(\.label) == ["\(step.label), this step"])
            switch step {
            case .limit:
                #expect(seen.fields.map(\.label) == ["Dollars a month"])
                let amounts = seen.buttons.filter { $0.label.hasPrefix("$") }
                #expect(amounts.count == 3 && amounts.allSatisfy { $0.label.hasSuffix("percent") }, "\(amounts.map(\.label))")
            case .name:
                seen = try await hosted.press(seen.button("Type my own"))
                seen = try await hosted.press(seen.button("One I have"))
                #expect(seen.fields.map(\.label) == ["The instance's name", "The project's ID"])
                try await hosted.press(seen.button("A new project"))
            default: break
            }
        }
        #expect(journey.step == .keys)
        #endif
    }

    @Test(
        "while one step slides to the next, only the one come to is read; and of the installs held, only the one picked is read as selected",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func slides() async throws {
        #if os(macOS)
        let hosted = try await InstallHosted()
        hosted.journey.reduceMotion = false
        hosted.journey.next()
        try #require(hosted.journey.flight != nil)
        #expect(try !hosted.seen().buttons.contains { $0.label.hasPrefix("Billing, ") })

        let holding = try await InstallHosted(.unfinishedInstalls)
        let picked = try holding.seen().buttons.filter { button in button.isSelected && holding.journey.held.contains { button.label.hasPrefix("\($0.name), ") } }
        #expect(picked.map(\.label) == ["broken-wheel, Stopped half way, and may bill"])
        #endif
    }
}
