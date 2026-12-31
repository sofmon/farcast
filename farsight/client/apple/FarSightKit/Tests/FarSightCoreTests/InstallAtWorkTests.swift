import Testing
import FarSightCore

/// An install or a FarCast that another farcast is at work on: one in a
/// terminal, or one that went on after this app was quit. It finishes by
/// itself, and until it has there is only to look again.
@Suite("Install: another farcast at work") struct InstallAtWorkTests {
    private typealias R = InstallReplies

    /// `flow`'s listing with birch busy where farcast may say so: on its
    /// entry, on its record, or on both.
    private struct Held: Sendable, CustomTestStringConvertible {
        var testDescription: String
        var stop: InstallFlowTests.Stop
        var listing: InstallListing

        static let all: [Held] = InstallFlowTests.stops.flatMap { stop in
            [(true, false), (false, true), (true, true)].compactMap { onEntry, onRecord -> Held? in
                guard !onEntry || stop.pending != nil, !onRecord || stop.instance != nil else { return nil }
                var entry = stop.pending, record = stop.instance
                if onEntry { entry?.busy = true }
                if onRecord { record?.busy = true }
                return Held(
                    testDescription: "\(stop.testDescription), busy on \(onEntry ? onRecord ? "both" : "its entry" : "its record")", stop: stop,
                    listing: InstallListing(instances: [record].compactMap(\.self), pending: [entry].compactMap(\.self))
                )
            }
        }
    }

    private static func start(_ listing: InstallListing) -> InstallFlow { .listing(listing.instances, pending: listing.pending) }

    private static func busy(_ entry: PendingInstall) -> InstallListing {
        var entry = entry
        entry.busy = true
        return InstallListing(pending: [entry])
    }

    private static func busy(_ record: InstanceListing) -> InstallListing {
        var record = record
        record.busy = true
        return InstallListing(instances: [record])
    }

    @Test("one that is listed so is only looked at again: nothing goes on with it, shows its setup or removes it, whatever else is said of it", arguments: Held.all)
    private func onlyLookedAt(_ held: Held) {
        #expect(InstallResume("birch", in: held.listing) == .atWork)
        let standing = InstallStanding("birch", in: held.listing)
        #expect(standing.isAtWork && !standing.isWhole && !standing.canBeReleased && !standing.isHandOff && !standing.isGone)
        #expect(standing.clusterMayExist, "it may be asking for one now")

        var flow = Self.start(held.listing)
        let before = flow
        #expect(flow.isAtWork(on: "birch"))
        for action in [InstallAction.goOn("birch"), .remove("birch"), .release("birch"), .confirm, .deleteData] {
            #expect(flow.handle(action) == nil && flow == before, "\(action)")
        }
        // Once it is done, the operator's look finds it where it stands now.
        #expect(flow.handle(.look) == .listing)
        flow.reply(.listing(InstallListing(instances: [held.stop.instance].compactMap(\.self), pending: [held.stop.pending].compactMap(\.self))))
        #expect(!flow.isAtWork(on: "birch") && flow.handle(.goOn("birch")) == held.stop.run && flow.screen == held.stop.screen)
    }

    @Test("what farcast's own listings call busy is at work here, and nothing else is", arguments: [
        ("instances/certificate.json", ["beacon"]), ("instances/pending.json", ["comet", "finch"]),
    ])
    func farcastsWord(_ vector: String, _ busy: [String]) throws {
        let said = try CLIDocuments.instances(try Vectors.data(vector))
        let listing = InstallListing(instances: said.instances, pending: said.pending)
        let names = Set(listing.instances.map(\.name) + listing.pending.map(\.name))
        #expect(names.filter { InstallStanding($0, in: listing).isAtWork }.sorted() == busy)
        #expect(names.filter { InstallResume($0, in: listing) == .atWork }.sorted() == busy)
    }

    @Test("beside one that is at work, another goes on as ever, and so does a new install")
    func beside() {
        var listing = Self.busy(R.pending("birch", .verified))
        listing.pending.append(R.pending("cedar", .verified))
        var flow = Self.start(listing)
        #expect(!flow.isAtWork(on: "cedar") && flow.handle(.goOn("cedar")) == .plan(.install, name: "cedar"))
        flow = Self.start(listing)
        #expect(flow.handle(.remove("cedar")) == .plan(.abandon, name: "cedar"))
        flow = Self.start(listing)
        #expect(flow.handle(.startNew) == .offer)
    }

    // MARK: - A run refused beside it

    /// A run under way, and what this Mac may hold of birch meanwhile.
    private struct Refused: Sendable, CustomTestStringConvertible {
        var testDescription: String
        var flow: InstallFlow
        var held: InstallListing

        init(_ what: String, _ flow: InstallFlow, _ held: InstallListing = InstallAtWorkTests.busy(R.pending("birch", .verified))) {
            testDescription = what
            self.flow = flow
            self.held = held
        }

        /// Every run about birch.
        static var all: [Refused] {
            let record = InstallAtWorkTests.busy(R.instance("birch", .running))
            var show = InstallFlow.listing(pending: [R.pending("birch", .setupShown)])
            _ = show.handle(.goOn("birch"))
            var plan = InstallFlow.listing(pending: [R.pending("birch", .verified)])
            _ = plan.handle(.goOn("birch"))
            var planAbandon = InstallFlow.listing(pending: [R.pending("birch", .verified)])
            _ = planAbandon.handle(.remove("birch"))
            var planRelease = InstallFlow.listing([R.instance("birch", .running)])
            _ = planRelease.handle(.release("birch"))
            var abandoning = InstallFlow.abandon()
            _ = abandoning.handle(.confirm)
            var storage = InstallFlow.creating()
            _ = storage.receive(.installed(R.result("birch", storage: .sealed)), to: storage.running ?? .listing)
            return [
                Refused("the setup shown", show), Refused("the check with Google", .checking()), Refused("the plan of an install", plan),
                Refused("the plan of a removal", planAbandon), Refused("the plan of a release", planRelease, record),
                Refused("an install", .creating()), Refused("an install that is recorded by now", .creating(), record),
                Refused("a removal", abandoning), Refused("a release", .releasing(), record), Refused("the storage", storage, record),
            ]
        }
    }

    @Test("whatever is refused beside it is followed by a look, and while that finds it at work nothing but another look is begun", arguments: Refused.all)
    private func refused(_ run: Refused) throws {
        var flow = run.flow
        let screen = flow.screen, asked = try #require(flow.running)
        #expect(flow.reply(.failed(R.failure(.runInProgress))) == .listing, "\(asked)")
        // The other one may be asking for a cluster now, so from here on no
        // page says that nothing bills: not while FarCast looks either.
        #expect(flow.isAnotherAtWork && flow.clusterMayExist, "\(asked)")
        for _ in 0..<3 {
            #expect(flow.reply(.listing(run.held)) == nil, "something was begun beside it")
            #expect(flow.isAnotherAtWork && flow.failure?.kind == .runInProgress && flow.running == nil && flow.screen == screen)
            #expect(flow.clusterMayExist)
            // Nor by any press but the one that looks.
            let before = flow
            #expect(!flow.canGoAhead && !flow.canConfirm && !flow.isPlanOpen && flow.foundData == nil && !flow.mayCopyKeys(of: "birch"))
            for action in [InstallAction.goAhead, .confirm, .remove("birch"), .release("birch"), .deleteData, .goOn("birch")] {
                #expect(flow.handle(action) == nil && flow == before, "\(action)")
            }
            for way in [InstallAction.home, .back] where way == .home || screen != .creating {
                var left = flow
                #expect(left.handle(way) == .listing && left.screen == .start, "\(way)")
            }
            #expect(flow.handle(.tryAgain) == .listing && flow.failure?.kind == .runInProgress && flow.isLooking)
        }
        // A look that fails too says nothing new, and may be tried again.
        flow.reply(.failed(R.failure(.timeout)))
        #expect(flow.isAnotherAtWork && flow.failure?.kind == .runInProgress && flow.handle(.tryAgain) == .listing)
    }

    @Test("refused where farcast cannot be asked what this Mac holds, it is taken to be at work still", arguments: Refused.all)
    private func lookFailed(_ run: Refused) {
        var flow = run.flow
        flow.reply(.failed(R.failure(.runInProgress)))
        flow.reply(.failed(R.failure(.timeout)))
        // The list from before says nothing of a farcast that came since.
        #expect(flow.listing == nil && flow.isAnotherAtWork && flow.clusterMayExist && flow.failure?.kind == .runInProgress)
        #expect(flow.handle(.remove("birch")) == nil && flow.handle(.tryAgain) == .listing)
    }

    @Test("with the setup and its line on screen, the line is not sent beside it")
    func lineNotSent() {
        var flow = InstallFlow.checking()
        flow.reply(.failed(R.failure(.lineRefused)))
        #expect(flow.screen == .google && flow.handle(.tryAgain) == .show("birch"))
        flow.pasted = R.line("birch")
        #expect(flow.reply(.failed(R.failure(.runInProgress))) == .listing)
        flow.reply(.listing(Self.busy(R.pending("birch", .setupShown))))
        #expect(flow.setup != nil && flow.pastedLine.line != nil && !flow.canGoAhead && flow.handle(.goAhead) == nil)
        // Once the other one is done, it is.
        _ = flow.handle(.tryAgain)
        flow.reply(.listing(InstallListing(pending: [R.pending("birch", .setupShown)])))
        #expect(flow.canGoAhead)
    }

    @Test("a failure of another kind waits for it too, where the look after it finds it at work", arguments: Refused.all)
    private func failedBeside(_ run: Refused) {
        var flow = run.flow
        guard case .confirm = flow.running else { return }
        #expect(flow.reply(.failed(R.failure(.timeout))) == .listing)
        #expect(flow.reply(.listing(run.held)) == nil && flow.isAnotherAtWork)
        #expect(flow.handle(.tryAgain) == .listing && flow.failure?.kind == .timeout)
    }

    @Test("a form refused so is asked about again: there is no install yet that anyone could be at work on")
    func formRefused() {
        var flow = InstallFlow.listing()
        _ = flow.handle(.startNew)
        #expect(flow.reply(.failed(R.failure(.runInProgress))) == .listing)
        #expect(flow.reply(.listing(InstallListing())) == nil && !flow.isAnotherAtWork)
        #expect(flow.handle(.tryAgain) == .offer)

        flow = .basics()
        _ = flow.handle(.goAhead)
        #expect(flow.reply(.failed(R.failure(.runInProgress))) == .listing)
        flow.reply(.listing(InstallListing()))
        guard case .check? = flow.handle(.tryAgain) else { Issue.record("the form is not checked again"); return }
        // The keys: made or not, an entry of the name that is at work is not
        // shown.
        flow.reply(.checked(InstallCheck()))
        _ = flow.handle(.goAhead)
        #expect(flow.screen == .keys)
        #expect(flow.reply(.failed(R.failure(.runInProgress))) == .listing)
        #expect(flow.reply(.listing(Self.busy(R.pending(flow.draft.name, .setupShown)))) == nil && flow.screen == .keys)
    }

    @Test("a pending install that is a FarCast by now may have a cluster, whether or not farcast can be asked what this Mac holds")
    func becameAnInstance() {
        for held in [nil, InstallListing(instances: [R.instance("birch", .provisioning)])] as [InstallListing?] {
            var flow = InstallFlow.listing(pending: [R.pending("birch", .verified)])
            _ = flow.handle(.goOn("birch"))
            #expect(!flow.clusterMayExist, "a pending install has none")
            #expect(flow.reply(.failed(R.failure(.nameTaken))) == .listing && flow.clusterMayExist && flow.standing == nil)
            flow.reply(held.map(InstallReply.listing) ?? .failed(R.failure(.timeout)))
            #expect(flow.clusterMayExist && flow.failure?.kind == .nameTaken && flow.handle(.tryAgain) != nil)
        }
    }

    // MARK: - Once it is done

    /// `flow`'s run is refused, and the other farcast is found at work once.
    private static func waiting(_ flow: InstallFlow, _ held: InstallListing) -> InstallFlow {
        var flow = flow
        flow.reply(.failed(R.failure(.runInProgress)))
        flow.reply(.listing(held))
        #expect(flow.handle(.tryAgain) == .listing)
        return flow
    }

    @Test("an install refused beside another is done where that one made it, and else is planned and asked anew")
    func installAfter() {
        let waiting = Self.waiting(.creating(), Self.busy(R.instance("birch", .provisioning)))
        #expect(waiting.clusterMayExist)
        var flow = waiting
        #expect(flow.reply(.listing(InstallListing(instances: [R.instance("birch", .running, missing: [])]))) == .storage("birch"))
        #expect(flow.screen == .ready && flow.failure == nil && !flow.clusterMayExist)

        // It stopped half way: what is up is said, and this one did nothing.
        flow = waiting
        #expect(flow.reply(.listing(InstallListing(instances: [R.instance("birch", .running, [.boundary, .monitor])]))) == .plan(.install, name: "birch"))
        #expect(flow.screen == .cost && flow.failure == nil && flow.note == .planChanged && flow.clusterMayExist)
        #expect(flow.up == [.cluster, .address, .fatline, .shrike] && !flow.canConfirm)
        flow.answer(flow.running)
        #expect(flow.canConfirm && flow.note == .planChanged, "it is asked, and not done by itself")

        // It was taken away.
        flow = waiting
        #expect(flow.reply(.listing(InstallListing())) == nil && flow.isGone && flow.failure?.kind == .runInProgress)
        #expect(flow.handle(.tryAgain) == .listing && flow.screen == .start)
    }

    @Test("a release refused beside another is done where that one did it, and else is planned anew and its name typed again")
    func releaseAfter() {
        let waiting = Self.waiting(.releasing(), Self.busy(R.instance("birch", .deleting)))
        var flow = waiting
        #expect(flow.reply(.listing(InstallListing())) == nil && flow.screen == .removed(.release(deletesData: false)))
        #expect(flow.lastTeardown?.reason == nil, "that there was a teardown is not said")

        flow = waiting
        #expect(flow.reply(.listing(InstallListing(instances: [R.instance("birch", .running)]))) == .plan(.release(deletesData: false), name: "birch"))
        #expect(flow.screen == .release && flow.note == .planChanged && flow.failure == nil && flow.retypedName.isEmpty)
        flow.answer(flow.running)
        #expect(flow.isPlanOpen && !flow.canConfirm)
    }

    @Test("a removal refused beside another is done where that one did it, with the teardown at hand; and what became a FarCast is no pending install to remove")
    func abandonAfter() {
        var abandoning = InstallFlow.abandon()
        _ = abandoning.handle(.confirm)
        let waiting = Self.waiting(abandoning, Self.busy(R.pending("birch", .setupShown)))
        var flow = waiting
        #expect(flow.reply(.listing(InstallListing())) == nil && flow.screen == .removed(.abandon))
        #expect(flow.lastTeardown == R.block("birch"))

        flow = waiting
        #expect(flow.reply(.listing(InstallListing(pending: [R.pending("birch", .setupShown)]))) == .plan(.abandon, name: "birch"))
        #expect(flow.note == .planChanged && flow.failure == nil && flow.screen == .abandon)

        flow = waiting
        #expect(flow.reply(.listing(InstallListing(instances: [R.instance("birch", .running)]))) == nil)
        #expect(flow.lastTeardown == nil && flow.teardown == nil && flow.screen == .abandon && flow.failure?.kind == .runInProgress)
    }

    @Test("a plan refused so is not made again by itself: what refused it may be no farcast that the listing knows of", arguments: Refused.all)
    private func planNotRepeated(_ run: Refused) {
        var flow = run.flow
        guard case .plan = flow.running else { return }
        flow.reply(.failed(R.failure(.runInProgress)))
        let instances = run.held.instances.map { listed in var listed = listed; listed.busy = false; return listed }
        let pending = run.held.pending.map { listed in var listed = listed; listed.busy = false; return listed }
        #expect(flow.reply(.listing(InstallListing(instances: instances, pending: pending))) == nil)
        guard case .plan? = flow.handle(.tryAgain) else { Issue.record("it cannot be asked for again"); return }
    }

    // MARK: - Opened again

    @Test("an app opened again while the install it began goes on finds it at work, begins nothing beside it, and opens it once it is done")
    func openedAgain() {
        var flow = InstallFlow(timeZone: "Test/East", farcast: R.farcast)
        var ran = [flow.handle(.look)].compactMap(\.self)
        for held in [Self.busy(R.pending("birch", .verified)), Self.busy(R.instance("birch", .provisioning)), Self.busy(R.instance("birch", .running, [.boundary]))] {
            #expect(flow.reply(.listing(held)) == nil)
            #expect(flow.handle(.goOn("birch")) == nil && flow.screen == .start)
            ran += [flow.handle(.look)].compactMap(\.self)
        }
        #expect(ran == Array(repeating: .listing, count: 4), "\(ran)")
        flow.reply(.listing(InstallListing(instances: [R.instance("birch", .running, missing: [])])))
        #expect(flow.handle(.goOn("birch")) == .storage("birch") && flow.screen == .ready)
    }

    // MARK: - The keys

    @Test("the storage keys are copied of an install that has ended, with nothing at work on it")
    func keysCopied() throws {
        var flow = InstallFlow.creating()
        #expect(!flow.mayCopyKeys(of: "birch"))
        #expect(flow.reply(.installed(R.result("birch"))) == nil && flow.mayCopyKeys(of: "birch"))
        #expect(!InstallFlow.cost().mayCopyKeys(of: "birch") && !InstallFlow.releasing().mayCopyKeys(of: "birch") && !InstallFlow.listing().mayCopyKeys(of: "birch"))

        // The look at its storage is only a read, and holds nobody up.
        flow = .creating()
        #expect(flow.reply(.installed(R.result("birch", storage: .sealed))) == .storage("birch") && flow.mayCopyKeys(of: "birch"))
        flow.reply(.failed(R.failure(.runInProgress)))
        flow.reply(.listing(Self.busy(R.instance("birch", .deleting))))
        #expect(flow.screen == .ready && !flow.mayCopyKeys(of: "birch"))
    }
}
