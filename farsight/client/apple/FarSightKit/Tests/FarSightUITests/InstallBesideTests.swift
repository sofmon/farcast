import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures
#if os(macOS)
import AppKit
#endif

/// What the wizard shows while another farcast is at work on an install: that
/// it is, that it finishes by itself, and one button, which only looks. The
/// rules behind it are `InstallAtWorkTests`'s.
@Suite("Install: the pages beside another farcast") struct InstallBesideTests {
    private typealias Farcast = InstallRemovalTests.Farcast
    private typealias Bench = InstallRemovalTests.Bench
    private typealias Sitting = InstallStepsTests.Sitting

    private nonisolated static let name = "tidy-compass"

    /// What this Mac holds of it: an install that Google accepted, or the
    /// FarCast it became.
    private nonisolated static func pending(busy: Bool) -> InstallListing {
        var entry = PendingInstall(name: name, kind: .install, state: .verified, since: .now, ageDays: 9, stale: true)
        entry.busy = busy
        return InstallListing(pending: [entry])
    }

    private nonisolated static func record(_ status: Instance.Status = .running, busy: Bool, missing: [String] = []) -> InstallListing {
        var record = InstanceListing(
            name: name, status: status, recordedLimitCents: 20_000, components: [:], missing: missing, reader: .granted,
            identity: InstanceIdentity(readerRoute: .certificate, writerRoute: .certificate, roles: [.reader, .writer], anchor: .ok)
        )
        record.busy = busy
        return InstallListing(instances: [record])
    }

    /// farcast's own words where it refused, and what the page adds to them.
    private static let refused = InstallFailure(kind: .runInProgress, message: Farcast.message(.runInProgress))

    /// The wizard where `action` was agreed to and refused, on a Mac that
    /// lists `held` from then on, and listed `first` or the same before.
    private static func refused(_ action: InstallAction, _ held: InstallListing, first: InstallListing? = nil) async throws -> (flow: InstallFlow, farcast: Farcast) {
        var flow = InstallFixtures.flow(farcastConfirmed: true, timeZone: "Europe/Amsterdam")
        func reply(_ reply: InstallReply) throws { _ = flow.receive(reply, to: try #require(flow.running)) }
        _ = flow.handle(.look)
        var before = first ?? held
        for at in before.instances.indices { before.instances[at].busy = false }
        for at in before.pending.indices { before.pending[at].busy = false }
        try reply(.listing(before))
        _ = flow.handle(action)
        // A pending install is gone on with by a farcast that can install.
        if flow.running == .offer { try reply(.offer(InstallFixtures.offer())) }
        if case .plan(let command, _)? = flow.running {
            let setup = InstallFixtures.setup(for: InstallInputs(cloud: .google, name: name, project: .new, region: "europe-west4", costLimitCents: 20_000), number: 1)
            try reply(.plan(InstallFixtures.plan(command, for: setup, extent: command.isRelease ? .init(cluster: .running, hasRegistry: true) : .init())))
            flow.retypedName = name
            try #require(flow.handle(.confirm)?.isWrite == true)
        }
        try reply(.failed(refused))
        try reply(.listing(held))
        try #require(flow.isAnotherAtWork && flow.running == nil)
        return (flow, Farcast(.unfinishedInstalls, listing: held))
    }

    // MARK: - The start

    @Test("one that is listed so says what is going on, and its one button only looks, until it is done")
    func start() async throws {
        let farcast = Farcast(.unfinishedInstalls, listing: Self.pending(busy: true))
        let sitting = try await Sitting(runner: farcast), journey = sitting.journey
        for held in [Self.record(.provisioning, busy: true), Self.record(busy: false)] {
            let entry = try #require(journey.entry)
            #expect(journey.held.count == 1 && entry.resume == .atWork && entry.group == .atWork)
            // Not that it stopped, nor a way to be rid of it, nor its age.
            #expect(entry.exit == nil && !entry.isStale && entry.short == "farcast is still working on it" && entry.invitation == "Look again at tidy-compass")
            #expect(entry.standing.contains("It finishes by itself, and writes down what it did.") && entry.standing.contains("look again"))
            let help = journey.help(.welcome)
            #expect(help.text.contains(entry.standing) && help.acts.isEmpty && help.notice == nil)
            #expect(journey.about(.welcome) == "farcast is still working on tidy-compass.")
            #expect(journey.nextName == "Look again" && journey.canGoOn)
            journey.pick = .held(entry.id)
            farcast.lists(held, after: .listing)
            try await sitting.next()
            #expect(journey.step == .welcome && sitting.flow.screen == .start)
        }
        // The same line, picked still, though an install became a FarCast.
        #expect(farcast.asked == [.listing, .listing, .listing], "something was begun beside it: \(farcast.asked)")
        #expect(journey.pick == .held(Self.name) && journey.entry?.resume == .done && journey.nextName == "Open it")
        try await sitting.next()
        #expect(sitting.flow.screen == .ready && farcast.asked.contains(.storage(Self.name)))
    }

    @Test("one picked that is gone by the next look is picked no more, and does not turn the button into a new install beside others")
    func gone() async throws {
        var listing = Self.pending(busy: true)
        listing.pending.append(PendingInstall(name: "wooden-spoon", kind: .install, state: .setupShown, since: .now, ageDays: 0))
        let farcast = Farcast(.unfinishedInstalls, listing: listing)
        let sitting = try await Sitting(runner: farcast), journey = sitting.journey
        journey.pick = .held(Self.name)
        listing.pending.removeFirst()
        farcast.lists(listing, after: .listing)
        try await sitting.next()
        #expect(journey.entry?.name == "wooden-spoon" && journey.nextName == "Go on")
        journey.pick = .new
        #expect(journey.entry == nil && journey.nextName == "Start")
    }

    // MARK: - A page whose run was refused

    private nonisolated struct Page: Sendable, CustomTestStringConvertible {
        var testDescription: String
        var action: InstallAction
        var held: InstallListing
        var step: InstallStep
        /// farcast names what is there once the other one is done.
        var after: InstallListing
    }

    private nonisolated static let pages: [Page] = [
        Page(testDescription: "an install", action: .goOn(name), held: pending(busy: true), step: .install, after: record(busy: false)),
        Page(testDescription: "an install that is recorded", action: .goOn(name), held: record(.provisioning, busy: true, missing: ["fatline"]), step: .install, after: record(busy: false)),
        Page(testDescription: "a removal", action: .remove(name), held: pending(busy: true), step: .removal, after: InstallListing()),
        Page(testDescription: "a release", action: .release(name), held: record(.deleting, busy: true, missing: ["fatline"]), step: .removal, after: InstallListing()),
    ]

    @Test("a page whose run was refused says that another farcast is at work and finishes by itself, and offers only to look again", arguments: pages)
    private func page(_ page: Page) async throws {
        // A release that began is gone on with as one, so a plain listing
        // is what it is asked from.
        var held = page.held
        if case .release = page.action { held.instances[0].status = .running }
        let (flow, farcast) = try await Self.refused(page.action, held)
        let sitting = try await Sitting(runner: farcast, at: flow), (model, journey) = (sitting.model, sitting.journey)
        journey.follow()
        try await sitting.settle()
        #expect(journey.isRemoving == (page.step == .removal))
        let step = journey.isRemoving ? InstallStep.removal : journey.step
        #expect(step == page.step && journey.title(step) == "farcast is still at work")
        #expect(journey.about(step) == "It finishes by itself. Until then you can only look.")
        let help = journey.help(step), text = help.text.joined(separator: " ")
        #expect(help.title == "Another farcast is at work" && help.acts.isEmpty && text.contains("so nothing was done now") && text.contains("may bill"))
        #expect(!text.contains("—") && !text.contains("Try again"))
        if step == .removal {
            #expect(help.notice?.text == Farcast.message(.runInProgress))
            #expect(journey.actName == "Look again" && journey.canAct && !journey.isActDestructive)
            #expect(journey.teardownBlock == nil && !journey.isGone && journey.removalHint == nil)
            // An abandon's text is kept, not shown, and may be nowhere else.
            let keeps = page.action == .remove(Self.name)
            #expect(journey.isLastCopy == keeps && (journey.keptBack != nil) == keeps && journey.leaveName == (keeps ? "Leave anyway" : "Back to the start"))
        } else {
            #expect(!journey.isOnlyRemovable(Self.refused) && journey.againName == "Look again" && !journey.isLost)
        }
        #expect(farcast.asked.isEmpty)
        // While it looks, and once the other one is done.
        farcast.lists(page.after, after: .listing)
        if step == .removal { journey.act() } else { journey.model.send(.tryAgain) }
        try await sitting.settle()
        // The fixtures hold no storage of it, so the look at that is followed
        // by one more at what there is.
        #expect(farcast.asked.first == .listing && farcast.asked.allSatisfy { [.listing, .storage(Self.name)].contains($0) }, "\(farcast.asked)")
        switch page.action {
        case .goOn: #expect(journey.isReady && journey.isFinished)
        case .remove:
            #expect(sitting.flow.screen == .removed(.abandon) && journey.teardownBlock != nil, "the text is at hand again")
            model.edit { $0.teardownSeen = true }
            let help = journey.help(.removal)
            #expect(help.notice?.text == "Another run of farcast removed it." && help.notice?.tone == .information)
        default:
            #expect(sitting.flow.screen == .removed(.release(deletesData: false)))
            let text = journey.help(.removal).text
            #expect(text.contains("Another run of farcast removed it. If that one ran in Terminal, the text that takes its setup out was printed there."), "\(text)")
            #expect(!text.contains { $0.contains(Farcast.message(.runInProgress)) }, "it is at work no more")
        }
    }

    @Test("a removal of what another farcast is making a FarCast of is not called gone, nor a FarCast to remove, before that one is done")
    func becomesAnInstance() async throws {
        let (flow, farcast) = try await Self.refused(.remove(Self.name), Self.record(.provisioning, busy: true), first: Self.pending(busy: false))
        let sitting = try await Sitting(runner: farcast, at: flow), journey = sitting.journey
        #expect(!journey.isGone && journey.isInstance && journey.title(.removal) == "farcast is still at work" && journey.actName == "Look again")
        farcast.lists(Self.record(busy: false), after: .listing)
        journey.act()
        try await sitting.settle()
        #expect(journey.isGone && journey.title(.removal) == "tidy-compass is a FarCast now" && journey.teardownBlock == nil)
    }

    @Test("a check with Google that another farcast stands beside is not repeated, nor its setup shown again, until that one is done")
    func checking() async throws {
        var flow = InstallFixtures.flow(farcastConfirmed: true, timeZone: "Europe/Amsterdam")
        func reply(_ reply: InstallReply) throws { _ = flow.receive(reply, to: try #require(flow.running)) }
        var held = Self.pending(busy: false)
        held.pending[0].state = .coordinatesReceived
        _ = flow.handle(.look)
        try reply(.listing(held))
        #expect(flow.handle(.goOn(Self.name)) == .offer)
        try reply(.offer(InstallFixtures.offer()))
        #expect(flow.running == .verify(name: Self.name, line: nil))
        // What Google says would leave only the removal at another time.
        try reply(.failed(InstallFailure(kind: .setupMismatch, message: "another setup")))
        // By now it says that Google accepted the setup.
        held.pending[0].busy = true
        held.pending[0].state = .verified
        try reply(.listing(held))
        let farcast = Farcast(.unfinishedInstalls, listing: held)
        let sitting = try await Sitting(runner: farcast, at: flow), journey = sitting.journey
        journey.follow()
        try await sitting.settle()
        #expect(journey.step == .google && journey.title(.google) == "farcast is still at work")
        #expect(journey.help(.google).title == "Another farcast is at work" && journey.help(.google).acts.isEmpty)
        #expect(journey.nextName == "Look again" && journey.canGoOn)
        #if os(macOS)
        if LegendFilterTests.onTheMac {
            let hosted = try await InstallHosted(sitting.model)
            #expect(try hosted.says("another setup"))
            let labels = try hosted.labels(of: .button)
            #expect(labels.contains("Look again") && !labels.contains("Remove this install…") && !labels.contains("Show the setup again"), "\(labels)")
        }
        #endif
        try await sitting.next()
        #expect(farcast.asked.last == .listing && !farcast.asked.contains { $0.about != nil }, "\(farcast.asked)")
        // It is done: what Google said is the page's again.
        held.pending[0].busy = false
        farcast.lists(held, after: .listing)
        try await sitting.next()
        #expect(journey.title(.google) != "farcast is still at work" && journey.nextName == nil)
    }

    @Test("refused where nobody is at work on this one any more, the page does not say that one is")
    func overByThen() {
        let model = InstallModel(flow: InstallFixtures.flow(farcastConfirmed: true, timeZone: "Europe/Amsterdam"), runner: InstallFixtureRunner(pace: 0), open: { _ in }, copy: { _ in })
        let words = InstallJourney(model: model).meaning(Self.refused)
        #expect(words == "Another run of farcast was at work, so nothing was done now. Try again.")
    }

    // MARK: - What the window shows

    @Test("the window of each says it, shows what farcast said, and has no button that removes, installs or copies the teardown", .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac), arguments: pages)
    private func window(_ page: Page) async throws {
        #if os(macOS)
        var held = page.held
        if case .release = page.action { held.instances[0].status = .running }
        let (flow, farcast) = try await Self.refused(page.action, held)
        let hosted = try await InstallHosted(InstallModel(flow: flow, runner: farcast, open: { _ in }, copy: { _ in }), size: InstallHosted.sizes[1])
        #expect((hosted.journey.overflow[page.step] ?? 0) <= 0, "its words are cut off: \(hosted.journey.overflow)")
        #expect(try hosted.says("farcast is still at work") && hosted.says(Farcast.message(.runInProgress)))
        let labels = try hosted.labels(of: .button)
        #expect(labels.filter { $0 == "Look again" }.count == 1, "\(labels)")
        for label in ["Remove it", "Remove it…", "Try again", "Install FarCast", "Finish installing", "Keep it", "Not now", "Every detail…", GoogleWords.copyTeardown] {
            #expect(!labels.contains(label), "\(label)")
        }
        if page.step == .removal {
            // What the plan would have removed is not on offer now.
            #expect(try hosted.says("Another farcast is at work on it") && !hosted.says("Nobody can read again") && !hosted.says("This Mac erases"))
        }
        #expect(farcast.asked.isEmpty)
        try await hosted.press("Look again")
        #expect(farcast.asked == [.listing])
        #expect(try hosted.says("farcast is still at work"), "it is at work still")
        #endif
    }

    @Test("the storage keys of one that another farcast is at work on are not copied, and the page says why")
    func keys() async throws {
        var flow = InstallFixtures.flow(farcastConfirmed: true, timeZone: "Europe/Amsterdam")
        func reply(_ reply: InstallReply) throws { _ = flow.receive(reply, to: try #require(flow.running)) }
        _ = flow.handle(.look)
        try reply(.listing(Self.record(busy: false)))
        _ = flow.handle(.goOn(Self.name))
        try reply(.storage(.locked))
        let farcast = Farcast(.unfinishedInstalls, listing: Self.record(.deleting, busy: true))
        let sitting = try await Sitting(runner: farcast, at: flow), journey = sitting.journey
        journey.openCopy()
        #expect(sitting.flow.keyCopy?.name == Self.name)

        _ = flow.handle(.tryAgain)
        try reply(.failed(Self.refused))
        try reply(.listing(Self.record(.deleting, busy: true)))
        let beside = try await Sitting(runner: farcast, at: flow)
        beside.journey.openCopy()
        #expect(beside.flow.screen == .ready && beside.flow.keyCopy == nil)
        #if os(macOS)
        if LegendFilterTests.onTheMac {
            let hosted = try await InstallHosted(beside.model)
            #expect(try hosted.says(InstallWords.anotherAtWork) && !hosted.isEnabled("Save a copy…"))
        }
        #endif
    }
}
