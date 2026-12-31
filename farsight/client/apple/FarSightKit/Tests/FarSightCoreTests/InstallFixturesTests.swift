import Foundation
import Synchronization
import Testing
@testable import FarSightCore
import FarSightFixtures

/// What the install wizard's prototype is played against: the catalogue, the
/// documents and the runner that stands in for farcast. Every course of
/// events is walked to its end through the wizard's own flow.
@Suite("Install fixtures")
struct InstallFixturesTests {
    // MARK: - The catalogue

    @Test("the catalogue lists the provider's public regions, whole and once each")
    func regions() {
        let catalogue = InstallFixtures.catalogue
        #expect(catalogue.regions.count == 43)
        #expect(Set(catalogue.regions.map(\.id)).count == 43)
        #expect(catalogue.sections.map(\.continent) == Continent.allCases)
        #expect(catalogue.region(catalogue.defaultID)?.access == .open)
        #expect(catalogue.regions.filter { $0.access != .open }.map(\.id) == ["me-central2"])
        for region in catalogue.regions {
            #expect(SetupLines.matches(.region, region.id), "\(region.id)")
            #expect(!region.place.isEmpty && !region.country.isEmpty, "\(region.id)")
            #expect((-90...90).contains(region.latitude) && (-180...180).contains(region.longitude), "\(region.id)")
        }
    }

    @Test("every time zone this Mac names has one region to suggest, but for the one that is no place")
    func timeZones() {
        let catalogue = InstallFixtures.catalogue
        let listed = catalogue.regions.flatMap(\.timeZones)
        #expect(Set(listed).count == listed.count, "a time zone is in two regions")
        #expect(Set(TimeZone.knownTimeZoneIdentifiers).subtracting(listed) == ["GMT"])
        #expect(catalogue.region("me-central2")?.timeZones == [])
    }

    @Test("a Mac's time zone opens the wizard on the nearest open region", arguments: [
        ("Europe/Amsterdam", "europe-west4"), ("Asia/Calcutta", "asia-south2"), ("Asia/Kolkata", "asia-south2"),
        ("America/Montreal", "northamerica-northeast2"), ("Europe/Kiev", "europe-central2"), ("America/New_York", "us-east4"),
        // Dammam is nearer, and open to few.
        ("Asia/Riyadh", "me-central1"),
    ])
    func suggested(timeZone: String, region: String) {
        #expect(InstallFixtures.catalogue.suggestion(timeZone: timeZone) == RegionSuggestion(id: region, reason: .timeZone))
    }

    @Test("a time zone that is no place opens it on farcast's default", arguments: ["GMT", "UTC", "Etc/GMT+5", "EST"])
    func noPlace(timeZone: String) {
        #expect(InstallFixtures.catalogue.suggestion(timeZone: timeZone) == RegionSuggestion(id: "us-central1", reason: .catalogueDefault))
    }

    // MARK: - The offer

    @Test("the floor adds up to farcast's own figure, the cluster alone unmetered")
    func floor() {
        let floor = InstallFixtures.floor
        #expect(floor.lines.map(\.monthCents) == [3700, 1825, 1109, 739, 369])
        #expect(floor.lines.map(\.monthCents).reduce(0, +) == floor.totalCents)
        #expect(floor.totalCents == 7742)
        #expect(floor.lines.filter { !$0.metered }.map(\.name) == ["cluster"])
        #expect(floor.lines.filter(\.metered).map(\.monthCents).reduce(0, +) == floor.meteredCents)
        #expect(Set(InstallPart.allCases.compactMap(\.floorLine)) == Set(floor.lines.map(\.name)), "a line is no part's, or a part names no line of the floor")
        #expect(InstallFixtures.offer().costChoicesCents == [10_000, 20_000, 40_000])
    }

    @Test("each offer suggests another name, one farcast takes and this Mac does not hold")
    func names() async throws {
        #expect(InstallFixtures.suggestedNames.allSatisfy(InstanceName.isReadable))
        let runner = InstallFixtureRunner(pace: 0)
        let first = try #require(await runner.offered())
        let second = try #require(await runner.offered())
        #expect(first != second)
        // Every name, once round: the one an install took is passed over.
        let inputs = InstallInputs(cloud: .google, name: first, project: .new, region: "europe-west4", costLimitCents: 20_000)
        _ = await runner.run(.setup(inputs)) { _ in }
        var offered: Set<String> = []
        for _ in InstallFixtures.suggestedNames { offered.insert(try #require(await runner.offered())) }
        #expect(!offered.contains(first))
        #expect(offered.count == InstallFixtures.suggestedNames.count - 1)
    }

    // MARK: - The courses

    @Test("every course of events reaches its end", arguments: InstallCourse.allCases)
    func course(_ course: InstallCourse) async throws {
        var walk = Walk(course, farcastConfirmed: course != .noFarcast)
        await walk.act(.look)
        if course == .noFarcast {
            for action in [InstallAction.pickFarcast(InstallFixtureProbe.farcast), .checkFarcast] { await walk.act(action) }
        }
        let begun: (entries: Int, records: Int) = switch course {
        case .unfinishedInstalls: (10, 5)
        case .madeElsewhere: (2, 4)
        case .dataStored, .dataUncounted, .dataFoundLate, .copyPlaceTaken, .copyFails: (0, 1)
        case .anotherAtWork: (1, 1)
        default: (0, 0)
        }
        #expect(walk.flow.listing?.pending.count == begun.entries && walk.flow.listing?.instances.count == begun.records)
        #expect(walk.ran == [.listing], "a cluster was looked into before the operator asked")
        try await walk.toTheLine()
        await walk.act(.goAhead)

        switch course {
        case .smooth, .slowCertificates, .unfinishedInstalls, .madeElsewhere, .noFarcast, .removalStops, .removalUnheard, .dataStored, .dataUncounted,
             .dataFoundLate, .anotherAtWork, .copyPlaceTaken, .copyFails:
            let tries = walk.waits(.verifyTokens) + walk.waits(.verifyReadBack)
            #expect(course == .slowCertificates ? tries >= 4 : tries == 0)
        case .neverSettles:
            #expect(walk.flow.screen == .checking)
            #expect(walk.flow.failure?.kind == .timeout)
            await walk.act(.tryAgain)
        case .anotherSetup:
            #expect(walk.flow.screen == .checking)
            #expect(walk.flow.failure?.kind == .setupMismatch)
            let ran = walk.ran.count
            await walk.act(.tryAgain)
            #expect(walk.ran.count == ran, "another try changes nothing")
            try await walk.remove()
            return
        case .readerRefused:
            #expect(walk.flow.screen == .cost)
            #expect(walk.flow.plan?.blocks.map(\.kind) == [.credentialRefused])
            #expect(!walk.flow.canConfirm)
            await walk.act(.tryAgain)
        case .planChanges:
            let reviewed = walk.flow.plan
            await walk.act(.confirm)
            #expect(walk.flow.note == .planChanged)
            #expect(walk.flow.plan?.digest != reviewed?.digest)
        case .refusedAtOnce, .createUnfinished, .createFails, .clusterUnreachable, .kernelStalls, .storageLate, .storageLocked, .openingStops:
            break
        }

        #expect(walk.flow.screen == .cost)
        #expect(walk.flow.failure == nil)
        #expect(walk.flow.canConfirm)
        await walk.act(.confirm)

        // What stops it leaves the wizard where it stopped, and what is there
        // and may bill is what the listing after it says; another try plans
        // before it does more.
        let stopped: (kind: InstallFailure.Kind, up: Set<InstallPart>)? = switch course {
        case .refusedAtOnce: (.clusterUnreachable, [])
        case .createUnfinished: (.createUnfinished, [])
        // farcast has no kind for it, and the next plan is what names it.
        case .createFails: (.internal, [])
        case .clusterUnreachable: (.clusterUnreachable, [.cluster])
        case .kernelStalls: (.rolloutStalled, [.cluster, .address, .fatline, .shrike])
        // Its record names every part, and nothing is known of the storage.
        case .openingStops: (.answerUnread, Set(InstallPart.allCases))
        // Another farcast was given the same yes first, and is at it still.
        case .anotherAtWork: (.runInProgress, [])
        case .smooth, .slowCertificates, .neverSettles, .anotherSetup, .readerRefused, .planChanges, .storageLate, .storageLocked,
             .unfinishedInstalls, .madeElsewhere, .noFarcast, .removalStops, .removalUnheard, .dataStored, .dataUncounted, .dataFoundLate,
             .copyPlaceTaken, .copyFails: nil
        }
        // Another try finds nothing missing: it was done, and this run did
        // not get to say so, or was not the one that did it.
        let isDoneAlready = course == .openingStops || course == .anotherAtWork
        // One refused before it was recorded made nothing.
        let isMade = stopped != nil && course != .refusedAtOnce
        #expect(walk.flow.failure?.kind == stopped?.kind)
        #expect(walk.flow.clusterMayExist == isMade)
        if let stopped {
            #expect(walk.flow.screen == .creating && walk.ran.last == .listing)
            #expect(walk.flow.up == stopped.up)
            #expect(walk.flow.standing?.clusterMayExist == isMade && walk.flow.standing?.isGone == false)
            #expect(walk.flow.isAnotherAtWork == (course == .anotherAtWork))
            await walk.act(.tryAgain)
        }
        // farcast says to the next plan of it that nothing is missing, or its
        // listing does.
        if let stopped, !isDoneAlready {
            #expect(walk.flow.screen == .cost)
            #expect(walk.flow.clusterMayExist == isMade && walk.flow.up == stopped.up)
            if course == .createFails {
                #expect(walk.flow.plan?.blocks.map(\.kind) == [.clusterFailed], "a failed cluster is only released")
                #expect(!walk.flow.canConfirm)
                try await walk.release()
                return
            }
            // One the create left is taken, and one that runs already is not
            // asked for again.
            let plan = try #require(walk.flow.plan)
            #expect(plan.targets(of: "create_cluster").isEmpty == isMade)
            #expect(plan.targets(of: "adopt_cluster") == (course == .createUnfinished ? [plan.cluster] : []))
            #expect(walk.flow.canConfirm)
            await walk.act(.confirm)
            // It is this instance's own, so farcast says nothing of having
            // found it.
            #expect(walk.flow.warnings.isEmpty)
        }

        #expect(walk.flow.screen == .ready)
        #expect(walk.flow.failure == nil)
        #expect(walk.flow.note == nil)
        #expect(!walk.flow.clusterMayExist)
        #expect(walk.yeses == (stopped != nil && !isDoneAlready || course == .planChanges ? 2 : 1), "one yes is asked for, and another only after a stop or a change")
        // The same yes opens the storage, last of all. One that did not open
        // stops nothing: it is looked at once more, and the operator is told
        // how it stands.
        let (stands, warned): (StorageState, [ProgressWarning.Code]) = switch course {
        case .storageLate: (.starting, [.rolloutUnfinished])
        case .storageLocked: (.locked, [.storageNotOpened])
        case .openingStops: (.locked, [])
        default: (.open, [])
        }
        #expect(walk.flow.storage == stands && walk.flow.warnings.map(\.code) == warned)
        #expect(walk.flow.up == Set(InstallPart.allCases).subtracting(stands == .open ? [] : [.datasphere]))
        let last: [InstallProgress] = switch course {
        case .storageLate: [.waiting(.storageWait, .dataSphere, attempt: 5, retryIn: 10), .warned(.rolloutUnfinished, .dataSphere)]
        case .storageLocked: [.began(.storageUnseal, .dataSphere), .warned(.storageNotOpened, .dataSphere)]
        case .openingStops: [.ended(.storageWait, .dataSphere), .began(.storageUnseal, .dataSphere)]
        default: [.began(.storageUnseal, .dataSphere), .ended(.storageUnseal, .dataSphere)]
        }
        // What another farcast did, this one's steps say nothing of.
        let isOnesOwn = course != .anotherAtWork
        #expect(!isOnesOwn || walk.events.suffix(2) == last)
        let looks: [InstallCommand] = stands == .open && isOnesOwn ? [] : [.storage(try #require(walk.flow.name))]
        #expect(walk.ran.filter(\.isStorage) == looks)
        if stands != .open {
            // The operator looks again until it is open.
            await walk.act(.tryAgain)
            if course == .storageLate {
                #expect(walk.flow.storage == .locked, "no run opened it")
                await walk.act(.tryAgain)
            }
            #expect(walk.flow.storage == .open && walk.flow.up == Set(InstallPart.allCases) && walk.flow.warnings.isEmpty)
        }

        let name = try #require(walk.flow.name)
        await walk.act(.home)
        let instance = try #require(walk.flow.listing?.instances.first { $0.name == name })
        #expect(walk.flow.listing?.pending.contains { $0.name == name } == false)
        #expect(SystemRole.allCases.allSatisfy { instance.components[$0] == true })
        #expect(instance.reader == .granted)
        #expect(InstallResume(instance) == .done)
        // farcast writes no other status after the create (§9), so an
        // instance that was unreachable then is listed so for good.
        #expect(instance.status == (course == .clusterUnreachable ? .unreachable : .running))
    }

    @Test("a FarCast made another way, or on another Mac, is found and not finished here, and an entry beside one hides nothing of it", arguments: [
        ("amber-mill", InstallScreen.explain(.anotherRoute), true),
        ("silent-harbor", .explain(.keysElsewhere), false),
        ("north-window", .cost, true),
        ("paper-boat", .ready, true),
    ])
    func elsewhere(name: String, screen: InstallScreen, canBeReleased: Bool) async throws {
        var walk = Walk(.madeElsewhere)
        await walk.act(.look)
        #expect(walk.flow.listing.map { InstallStanding(name, in: $0).canBeReleased } == canBeReleased)
        await walk.act(.goOn(name))
        #expect(walk.flow.screen == screen && walk.flow.failure == nil)
        switch screen {
        case .cost: #expect(walk.flow.canConfirm)
        case .ready: #expect(walk.flow.storage == .open)
        default:
            // farcast refuses the plan too, so nothing is asked of it.
            #expect(walk.ran == [.listing])
            await walk.say(.plan(.install, name: name))
            guard case .plan(let refused)? = walk.replies.last else { Issue.record("no plan"); return }
            #expect(refused.blocks.map(\.kind) == [screen == .explain(.anotherRoute) ? .installState : .credentialMissing])
        }
        guard canBeReleased else { return }
        await walk.act(.release(name))
        #expect(walk.flow.plan?.isConfirmable == true)
        walk.flow.retypedName = name
        await walk.act(.confirm)
        #expect(walk.flow.screen == .removed(.release(deletesData: false)))
        await walk.act(.home)
        #expect(walk.flow.listing?.instances.contains { $0.name == name } == false)
        #expect(walk.flow.listing?.pending.count == 2, "a release took an entry that is not its instance's")
    }

    @Test("another farcast at work is listed, refuses whoever agrees to something beside it, and does by itself what it was asked")
    func anotherAtWork() async throws {
        // As the app finds it that is opened again: two looks, and then it
        // is a FarCast like any other.
        var walk = Walk(.anotherAtWork)
        await walk.act(.look)
        let busy = try #require(walk.flow.listing?.pending.first).name
        #expect(walk.flow.isAtWork(on: busy) && walk.flow.listing?.instances.contains(where: \.busy) == false)
        await walk.act(.goOn(busy))
        #expect(walk.flow.screen == .start && walk.ran == [.listing])
        await walk.act(.look)
        #expect(walk.flow.isAtWork(on: busy))
        await walk.act(.look)
        #expect(!walk.flow.isAtWork(on: busy) && walk.flow.listing?.instances.first { $0.name == busy }.map(InstallResume.init) == .done)
        await walk.act(.goOn(busy))
        #expect(walk.flow.screen == .ready && walk.flow.storage == .open)

        // A release agreed to while another one runs.
        await walk.act(.home)
        let name = "steady-anchor"
        await walk.act(.release(name))
        walk.flow.retypedName = name
        await walk.act(.confirm)
        #expect(walk.flow.screen == .release && walk.flow.failure?.kind == .runInProgress && walk.flow.isAnotherAtWork)
        await walk.act(.tryAgain)
        #expect(walk.flow.screen == .removed(.release(deletesData: false)) && walk.flow.failure?.kind == .runInProgress)
        guard case .hashOnly? = walk.flow.lastTeardown else { Issue.record("\(String(describing: walk.flow.lastTeardown))"); return }

        // A removal of an install that nobody finished, the same way: its
        // teardown is at hand, since its plan held it.
        await walk.act(.home)
        try await walk.toTheLine()
        let begun = try #require(walk.flow.name)
        await walk.act(.remove(begun))
        await walk.act(.confirm)
        #expect(walk.flow.screen == .abandon && walk.flow.isAnotherAtWork)
        await walk.act(.tryAgain)
        #expect(walk.flow.screen == .removed(.abandon))
        guard case .block? = walk.flow.lastTeardown else { Issue.record("\(String(describing: walk.flow.lastTeardown))"); return }
        // The next yes under a name it met before is taken.
        await walk.act(.home)
        await walk.act(.release(busy))
        walk.flow.retypedName = busy
        await walk.act(.confirm)
        #expect(walk.flow.screen == .removed(.release(deletesData: false)) && walk.flow.failure == nil)
    }

    @Test("a look at the storage of a FarCast that is gone, or has none, finds none")
    func nothingToLookAt() async {
        let runner = InstallFixtureRunner(course: .madeElsewhere, pace: 0)
        guard case .failed(let gone) = await runner.run(.storage("nothing-here"), progress: { _ in }) else { Issue.record("it was found"); return }
        #expect(gone.kind == .notFound)
        #expect(await runner.run(.storage("north-window"), progress: { _ in }) == .storage(.unknown))
    }

    @Test("the fixtures say an install and a release as farcast does, line by line", arguments: ["install.txt", "release.txt"])
    func farcastsLines(_ file: String) async throws {
        var walk = Walk(.smooth)
        await walk.act(.look)
        await walk.act(.startNew)
        try await walk.toTheLine()
        await walk.act(.goAhead)
        var from = walk.lines.count
        await walk.act(.confirm)
        #expect(walk.flow.screen == .ready)
        if file == "release.txt" {
            let name = try #require(walk.flow.name)
            await walk.act(.home)
            from = walk.lines.count
            try await walk.release(name)
        }
        let read = try CLIProgressTests.lines(file).map(CLIDocuments.progress), played = walk.lines[from...]
        #expect(played.count == read.count)
        for (said, line) in zip(played, read) {
            guard case .event(let mine) = said, case .event(let farcasts) = line else {
                Issue.record("\(said), and farcast says \(line)")
                continue
            }
            #expect(said.timeless == InstallProgress.event(farcasts).timeless)
            // As long before it gives up as farcast.
            #expect(Self.patience(mine) == Self.patience(farcasts), "\(mine.phase)")
        }
    }

    /// How long farcast still waits, in minutes.
    private static func patience(_ event: ProgressEvent) -> Int? {
        guard case .waiting(_, _, let until?) = event.state else { return nil }
        return Int((until.timeIntervalSince(event.at) / 60).rounded())
    }

    @Test("an install left on this Mac goes on from where it stopped", arguments: [
        ("copper-kettle", InstallScreen.google), ("misty-garden", .google), ("wooden-spoon", .google),
        ("velvet-canyon", .cost), ("tidy-compass", .cost), ("lost-button", .abandon),
        ("hollow-pine", .explain(.unreadable)), ("second-window", .explain(.deviceAdd)),
        ("patient-otter", .cost), ("broken-wheel", .cost), ("half-moon", .cost), ("steady-anchor", .ready), ("tin-lantern", .cost),
    ])
    func resumed(name: String, screen: InstallScreen) async {
        var walk = Walk(.unfinishedInstalls)
        await walk.act(.look)
        await walk.act(.goOn(name))
        #expect(walk.flow.screen == screen)
        #expect(walk.flow.failure == nil)
        #expect(walk.flow.plan?.isConfirmable != (name == "broken-wheel"))
    }

    @Test("an install whose setup cannot be shown is left its removal alone, with farcast's reason over it")
    func neverShown() async throws {
        var walk = Walk(.unfinishedInstalls)
        await walk.act(.look)
        await walk.act(.goOn("early-robin"))
        #expect(walk.flow.screen == .abandon && walk.flow.failure?.kind == .installState && walk.flow.canConfirm)
        guard case .neverShown = walk.flow.plan?.teardown else { Issue.record("it has a teardown to paste"); return }
        try await walk.confirmRemoval(of: "early-robin")
    }

    @Test("an install handed over and stopped there bills nothing, is gone on with as a new one, and is released without a cluster to delete")
    func handedOver() async throws {
        var walk = Walk(.unfinishedInstalls)
        await walk.act(.look)
        #expect(walk.flow.listing.map { InstallStanding("tin-lantern", in: $0).isHandOff } == true)
        await walk.act(.goOn("tin-lantern"))
        #expect(!walk.flow.clusterMayExist && walk.flow.plan?.targets(of: "create_cluster").count == 1)
        await walk.act(.confirm)
        #expect(walk.flow.screen == .ready)

        var removed = Walk(.unfinishedInstalls)
        await removed.act(.look)
        await removed.act(.remove("tin-lantern"))
        #expect(removed.flow.failure?.kind == .installState && removed.flow.teardown == nil, "farcast abandons no instance")
        await removed.act(.home)
        await removed.act(.release("tin-lantern"))
        let plan = try #require(removed.flow.plan)
        #expect(!plan.deletesAtTheProvider && plan.isConfirmable && plan.erased.contains(.instanceRecord))
        removed.flow.retypedName = "tin-lantern"
        await removed.act(.confirm)
        #expect(removed.flow.released?.clusterWasNeverAsked == true && removed.flow.released?.logs == nil)
        let steps: [ProgressPhase] = removed.events.suffix(4).compactMap { said in if case .event(let event) = said { event.phase } else { nil } }
        #expect(steps == [.handOff, .handOff, .localErase, .localErase])
        guard case .block = removed.flow.lastTeardown else { Issue.record("its setup's teardown is lost"); return }
        await removed.act(.home)
        #expect(removed.flow.listing.map { InstallStanding("tin-lantern", in: $0).isGone } == true)
    }

    @Test("a removal that stops half way is gone on with, from what is left", arguments: [false, true])
    func removalStops(isMade: Bool) async throws {
        var walk = Walk(.removalStops)
        await walk.act(.look)
        try await walk.toTheLine()
        let name = try #require(walk.flow.name)
        if isMade {
            for action in [InstallAction.goAhead, .confirm, .release(name)] { await walk.act(action) }
            walk.flow.retypedName = name
        } else {
            await walk.act(.remove(name))
        }
        await walk.act(.confirm)
        #expect(walk.flow.screen == (isMade ? .release : .abandon) && walk.flow.failure?.kind == (isMade ? .timeout : .internal))
        #expect(walk.flow.standing?.isGone == false && walk.flow.standing?.isBeingReleased == isMade)
        // What takes the setup out is kept, where there is a text of it.
        if case .block = walk.flow.teardown { #expect(!isMade) } else { #expect(isMade) }
        // A release is planned again by itself, an abandon when it is asked.
        #expect(walk.flow.isPlanOpen == isMade)
        if !isMade { await walk.act(.tryAgain) }
        #expect(walk.flow.plan?.isConfirmable == true && walk.flow.retypedName.isEmpty)
        walk.flow.retypedName = name
        await walk.act(.confirm)
        #expect(walk.flow.screen == .removed(isMade ? .release(deletesData: false) : .abandon) && walk.flow.failure == nil)
        guard case .block = walk.flow.lastTeardown else { Issue.record("the teardown is lost"); return }
    }

    @Test("a removal whose answer is lost is done, with the teardown this app had, or with none", arguments: [false, true])
    func removalUnheard(isMade: Bool) async throws {
        var walk = Walk(.removalUnheard)
        await walk.act(.look)
        try await walk.toTheLine()
        let name = try #require(walk.flow.name)
        if isMade {
            for action in [InstallAction.goAhead, .confirm, .release(name)] { await walk.act(action) }
            walk.flow.retypedName = name
        } else {
            await walk.act(.remove(name))
        }
        await walk.act(.confirm)
        #expect(walk.flow.screen == .removed(isMade ? .release(deletesData: false) : .abandon) && walk.flow.failure?.kind == .answerUnread)
        if case .block = walk.flow.lastTeardown { #expect(!isMade) } else { #expect(isMade) }
    }

    @Test("a FarCast that stored something is removed only by a second plan, wherever the data was found", arguments: [
        (InstallCourse.dataStored, FoundData.byThePlan, false), (.dataUncounted, .byTheRun, false), (.dataFoundLate, .byThePlan, true),
    ])
    func dataFound(_ course: InstallCourse, _ found: FoundData, begun: Bool) async throws {
        let name = "steady-anchor", keeps = PlanCommand.release(deletesData: false), deletes = PlanCommand.release(deletesData: true)
        var walk = Walk(course)
        for action in [InstallAction.look, .release(name)] { await walk.act(action) }
        let isRefused = course != .dataStored
        #expect(walk.flow.wasRefusedForData == false && (walk.flow.foundData == nil) == isRefused)
        if isRefused {
            walk.flow.retypedName = name
            await walk.act(.confirm)
            #expect(walk.flow.failure?.kind == .bucketHoldsData && walk.flow.wasRefusedForData)
        }
        #expect(walk.flow.foundData == found && walk.flow.standing?.isBeingReleased == begun)
        let steps = walk.events.compactMap { if case .event(let event) = $0 { event.phase } else { nil } }
        #expect(steps.contains(.clusterDelete) == begun && steps.contains(.registryDelete) == begun && !steps.contains(.bucketDelete))
        #expect(!walk.ran.contains(.plan(deletes, name: name)))

        await walk.act(.deleteData)
        let plan = try #require(walk.flow.plan)
        #expect(plan.command == deletes && plan.isConfirmable && walk.flow.retypedName.isEmpty && !walk.flow.canConfirm)
        #expect(plan.losses.contains(found == .byThePlan ? .storage : .storageNotCounted), "what is lost is not said")
        walk.flow.retypedName = name
        await walk.act(.confirm)
        #expect(walk.flow.screen == .removed(deletes) && walk.flow.released?.deletedObjects == 12)
        #expect(walk.ran.count { if case .confirm(deletes, _, _) = $0 { true } else { false } } == 1)
        #expect(walk.ran.count { if case .confirm(keeps, _, _) = $0 { true } else { false } } == (isRefused ? 1 : 0))
        await walk.act(.home)
        #expect(walk.flow.listing == InstallListing())
    }

    @Test("a pending install is removed, its setup's teardown shown when there is one", arguments: ["copper-kettle", "misty-garden", "lost-button"])
    func removed(name: String) async throws {
        var walk = Walk(.unfinishedInstalls)
        await walk.act(.look)
        await walk.act(.remove(name))
        try await walk.confirmRemoval(of: name)
        let hasBlock = if case .block = walk.flow.lastTeardown { true } else { false }
        #expect(hasBlock == (name == "misty-garden"))
        await walk.act(.home)
        #expect(walk.flow.listing?.pending.contains { $0.name == name } == false)
    }

    @Test("an instance without every part is given the rest by one yes", arguments: ["patient-otter", "half-moon"])
    func theRest(name: String) async throws {
        let runs = name == "half-moon"
        var walk = Walk(.unfinishedInstalls)
        await walk.act(.look)
        await walk.act(.goOn(name))
        #expect(walk.flow.clusterMayExist)
        #expect(walk.flow.up == (runs ? [.cluster, .address, .fatline, .shrike] : []))
        let plan = try #require(walk.flow.plan)
        #expect(plan.images == (runs ? ["technocore", "datasphered"] : ["fatline", "shrike", "technocore", "datasphered"]))
        #expect(plan.standingCents == (runs ? 1108 : 7742))

        await walk.act(.confirm)
        #expect(walk.flow.screen == .ready)
        #expect(walk.yeses == 1)
        #expect(walk.events.contains(.began(.clusterCreate)) == !runs, "one that runs already is not made again")
        #expect(walk.flow.warnings.isEmpty, "a cluster of its own is not called found")
        #expect(walk.events.contains(.ended(.warmUp)) == runs && walk.events.contains(.ended(.warmUp, .fatLine)) != runs, "a tunnel that is there is only asked")

        await walk.act(.home)
        await walk.act(.goOn(name))
        #expect(walk.flow.screen == .ready, "nothing of it is left to install")
        #expect(walk.ran.last == .storage(name) && walk.flow.storage == .open)
    }

    // MARK: - The one plan

    @Test("a fresh install's one plan names everything it makes, and adds up to the floor")
    func freshPlan() async throws {
        var walk = Walk(.smooth)
        await walk.act(.look)
        try await walk.toTheLine()
        await walk.act(.goAhead)
        let plan = try #require(walk.flow.plan)
        let setup = try #require(walk.flow.setup)
        #expect(plan == InstallFixtures.plan(.install, for: setup))
        #expect(plan.isConfirmable)
        #expect(plan.facts.contains(.setup(blockSHA256: setup.blockSHA256, origin: setup.origin)))

        #expect(plan.cluster == "farcast-\(setup.name)")
        #expect(plan.targets(of: "create_cluster") == [plan.cluster])
        // Neither is there yet, so neither has its own name: farcast's
        // stand-ins for them.
        let registry = "\(setup.region)/\(setup.name)", bucket = "farcast-placeholder:bucket:\(setup.name)"
        #expect(plan.targets(of: "create_repository") == [registry])
        #expect(plan.targets(of: "set_pull_grant") == [registry])
        #expect(plan.images == ["fatline", "shrike", "technocore", "datasphered"])
        #expect(plan.targets(of: "push_image").map { String($0.prefix { $0 != "\u{40}" }) } == plan.images.map { "\(registry)/system/\($0)" })
        #expect(plan.targets(of: "push_image").allSatisfy { $0.contains(/\x40sha256:[0-9a-f]{64}$/) })

        #expect(plan.targets(of: "set_reader_repository_grant") == [registry])
        #expect(plan.targets(of: "create_bucket") == [bucket])
        #expect(plan.targets(of: "set_bucket_grant") == ["gs://\(bucket)"])
        #expect(plan.targets(of: "set_reader_bucket_grant") == ["gs://\(bucket)"])
        #expect(plan.reads.filter { $0.hasPrefix("configmap/") } == [
            "configmap/technocore-namespaces", "configmap/technocore-ledger", "configmap/technocore-profiles",
            "configmap/fatline-egress-policy", "configmap/datasphered-pin", "configmap/farcast-routes", "configmap/farcast-certificates",
        ])
        #expect(plan.mints == ["instance_ca", "fatline_leaf", "operator_leaf", "keyholder_leaf", "keyring"])

        let floor = InstallFixtures.floor
        #expect(plan.cost?.standing.map(\.monthCents).sorted() == floor.lines.map(\.monthCents).sorted())
        #expect(plan.standingCents == floor.totalCents)
        #expect(plan.standingCents == 7742)
        #expect(plan.cost?.floorCents == floor.totalCents)
        #expect(plan.cost?.limitCents == setup.costLimitCents)
        #expect(plan.cost?.standing.map(\.name) == floor.lines.map(\.name))
        #expect(Set(plan.facts.map { String(describing: $0) }).count == plan.facts.count, "a fact is stated twice")
    }

    @Test("a fresh install's plan does what farcast's does, in farcast's order")
    func farcastsOrder() throws {
        let farcasts = try CLIPlanDocumentTests.plan("install", of: .install)
        let plan = InstallFixtures.plan(.install, for: InstallFixtures.setup())
        #expect(plan.steps == farcasts.steps && plan.steps.first == "cost" && plan.steps.last == "identity_route")
        #expect(plan.cost?.standing == farcasts.cost?.standing && plan.cost?.standingMaxCents == farcasts.cost?.standingMaxCents)
        #expect(plan.reads == farcasts.reads)
        // What it says beside them comes last, and the bill last of all.
        #expect(plan.facts.count == plan.steps.count + plan.notices.count)
        #expect(Array(plan.facts.suffix(plan.notices.count)) == plan.notices.map(PlanFact.notice))
        #expect(plan.notices.last?.hasPrefix("Billing starts when the cluster is created") == true)
        // Each part's most, and all of them together, are the vector's.
        #expect(plan.cost?.standing.map(\.maxMonthCents) == [nil, nil, 1982, 1982, 991])
        #expect(plan.cost?.standingCents == 7742 && plan.cost?.standingMaxCents == 10_480)
        // What is given to whom is the call's own, and nobody's number shows.
        for fact in plan.facts {
            switch fact {
            case .readerGrant(let grant):
                #expect(plan.targets(of: "set_reader_\(grant.resource)_grant") == [grant.target] && !grant.roles.isEmpty)
            case .grant(let grant):
                #expect(plan.targets(of: "set_bucket_grant") == [grant.target] && grant.applies && grant.state == .missing)
                #expect(grant.principal.contains("/projects/farcast-placeholder:project_number/") && grant.principal != grant.sharedPrincipal)
            default: break
            }
        }
    }

    @Test("a release's plan does what farcast's does, in farcast's order, and one that would lose data is refused")
    func farcastsRelease() throws {
        let setup = InstallFixtures.setup()
        func plan(_ stored: StoredData?, deletesData: Bool = false) -> PlanDocument {
            let extent = InstallFixtures.Extent(
                cluster: .running, hasRegistry: true, isConnected: true, mayRead: true, hasKernel: true, hasStorage: stored != nil, stored: stored ?? .empty
            )
            return InstallFixtures.plan(.release(deletesData: deletesData), for: setup, extent: extent)
        }
        func farcasts(_ name: String, deletesData: Bool = false) throws -> PlanDocument {
            try CLIPlanDocumentTests.plan(name, of: .release(deletesData: deletesData))
        }
        #expect(try plan(.empty).steps == farcasts("release").steps && plan(.empty).storedData == .empty)
        #expect(try plan(nil).steps == farcasts("release_no_bucket").steps && plan(nil).storedData == .noBucket)
        #expect(try plan(.notCounted(.readerFailed)).steps == farcasts("release_not_counted").steps)
        #expect(try plan(.holdsData, deletesData: true).steps == farcasts("release_delete_data", deletesData: true).steps)
        // No vector has a bucket that is gone: nothing of it is deleted.
        #expect(plan(.gone).steps == plan(nil).steps && plan(.gone).storedData == .gone)
        #expect(plan(.empty).erased == [.readerKeys, .writerKeys, .storageKeys, .tunnelKeys, .instanceRecord])
        #expect(!plan(nil).erased.contains(.storageKeys))
        // Nobody's data goes without the word for it.
        let refused = plan(.holdsData)
        #expect(try refused.blocks.map(\.kind) == farcasts("release_blocked").blocks.map(\.kind))
        #expect(refused.facts.isEmpty && refused.blocks.map(\.kind) == [.bucketHoldsData] && !refused.isConfirmable)
        #expect(plan(.holdsData, deletesData: true).isConfirmable)
        // Each says whether data goes, and so has a digest of its own.
        #expect(plan(.empty).digest != plan(.empty, deletesData: true).digest)
    }

    @Test("what a plan cannot know yet it says so of, each for as long as it is so")
    func notKnownYet() throws {
        let setup = InstallFixtures.setup()
        func late(_ extent: InstallFixtures.Extent) -> String? {
            InstallFixtures.plan(.install, for: setup, extent: extent).notices.first { $0.hasPrefix("Not known yet: ") }
        }
        let fresh = try #require(late(.init())), connected = try #require(late(.init(cluster: .running, hasRegistry: true, isConnected: true)))
        let isKnown = [
            "the cluster's endpoint": true, "the load balancer's address": true, "the bucket's name": false,
            "the ID of the keyholder's ServiceAccount": false,
        ]
        for (what, isKnown) in isKnown { #expect(fresh.contains(what) && connected.contains(what) != isKnown, "\(what)") }
        #expect(late(.init(cluster: .running, hasRegistry: true, isConnected: true, mayRead: true, hasStorage: true)) == nil)
    }

    @Test("a plan that is blocked holds why, and nothing else, as farcast's does")
    func blockedPlan() async {
        let block = InstallFailure(kind: .installState, message: "Not yet.")
        for command in PlanCommand.allCases {
            let plan = InstallFixtures.plan(command, for: InstallFixtures.setup(), blocks: [block])
            #expect(plan.facts.isEmpty && plan.blocks == [block] && !plan.isConfirmable, "\(command)")
        }
        // A cluster that failed is one, wherever it is met.
        let runner = InstallFixtureRunner(course: .unfinishedInstalls, pace: 0)
        guard case .plan(let failed) = await runner.run(.plan(.install, name: "broken-wheel"), progress: { _ in }) else {
            Issue.record("no plan")
            return
        }
        #expect(failed.facts.isEmpty && failed.blocks.map(\.kind) == [.clusterFailed])
    }

    @Test("a plan for an instance gone on with leaves out what is up already, its cost too", arguments: [
        (InstallFixtures.Extent(cluster: .running, hasRegistry: true), [InstallPart.cluster]),
        (.init(cluster: .running, hasRegistry: true, isConnected: true), [.cluster, .address, .fatline, .shrike]),
        (.init(cluster: .running, hasRegistry: true, isConnected: true, mayRead: true), [.cluster, .address, .fatline, .shrike]),
        (.init(cluster: .running, hasRegistry: true, isConnected: true, mayRead: true, hasKernel: true), [.cluster, .address, .fatline, .shrike, .technocore]),
        (.init(cluster: .running, hasRegistry: true, isConnected: true, mayRead: true, hasStorage: true), [.cluster, .address, .fatline, .shrike, .datasphere]),
    ])
    func leftOut(extent: InstallFixtures.Extent, up: [InstallPart]) {
        let setup = InstallFixtures.setup()
        // A registry that is there is called by its own name.
        let fresh = InstallFixtures.plan(.install, for: setup, extent: .init(hasRegistry: true))
        let plan = InstallFixtures.plan(.install, for: setup, extent: extent)
        let lacking = InstallPart.allCases.filter { !up.contains($0) }

        let lines = InstallFixtures.floor.lines.filter { lacking.map(\.floorLine).contains($0.name) }
        #expect(plan.cost?.standing.map(\.monthCents).sorted() == lines.map(\.monthCents).sorted())
        #expect(plan.cost?.floorCents == InstallFixtures.floor.totalCents, "what the whole of it costs is still said")

        let images: [InstallPart: String] = [.fatline: "fatline", .shrike: "shrike", .technocore: "technocore", .datasphere: "datasphered"]
        #expect(plan.images == lacking.compactMap { images[$0] })
        #expect(plan.targets(of: "push_image").count == plan.images.count)
        #expect(plan.targets(of: "create_cluster").isEmpty && plan.targets(of: "adopt_cluster").isEmpty)
        // Each part makes sure of the registry it sends an image to.
        let registry = "\(setup.region)-docker.pkg.dev/\(setup.project)/\(plan.cluster)"
        #expect(plan.targets(of: "create_repository") == [registry])
        #expect(plan.targets(of: "push_image").allSatisfy { $0.hasPrefix("\(registry)/system/") })
        // The setup was agreed to with the cluster.
        #expect(!plan.steps.contains("setup") && !plan.steps.contains("region"))
        #expect(plan.reads.isEmpty == extent.mayRead)
        #expect(plan.targets(of: "create_bucket").isEmpty == up.contains(.datasphere))
        // It opens only storage that it makes.
        #expect(plan.steps.contains("unseal") != up.contains(.datasphere))
        // A key made again would lock out what was made with the first.
        #expect(plan.mints == (up.contains(.fatline) ? [] : ["instance_ca", "fatline_leaf", "operator_leaf"])
            + (up.contains(.datasphere) ? [] : ["keyholder_leaf", "keyring"]))
        #expect(plan.notices.last?.hasPrefix("This instance bills already") == true)
        #expect(plan.notices.contains { $0.contains("looked nothing up there") } == !extent.mayRead)
        for fact in plan.facts {
            switch fact {
            case .cost, .notice: continue
            default: #expect(fresh.facts.contains(fact), "a fresh install does not do this")
            }
        }
    }

    @Test("every change in what an instance has already changes its plan's digest")
    func digests() {
        let setup = InstallFixtures.setup()
        // A failed one is only ever blocked (`blockedPlan`).
        let clusters: [InstallFixtures.Extent.Cluster] = [.absent, .asAsked, .running]
        var seen: Set<String> = []
        for cluster in clusters {
            // An instance with every part is given no plan.
            for bits in 0..<32 where cluster != .running || bits & 30 != 30 {
                let extent = InstallFixtures.Extent(
                    cluster: cluster, hasRegistry: bits & 1 != 0, isConnected: bits & 2 != 0, mayRead: bits & 4 != 0,
                    hasKernel: bits & 8 != 0, hasStorage: bits & 16 != 0
                )
                let digest = InstallFixtures.plan(.install, for: setup, extent: extent).digest
                #expect(digest == InstallFixtures.plan(.install, for: setup, extent: extent).digest, "the same plan has two digests")
                #expect(seen.insert(digest).inserted, "\(extent) has another's digest")
            }
        }
        #expect(seen.count == 94)
        // Whether the setup was ever shown is an abandon's to know: an
        // install is planned only once its line has come back.
        #expect(InstallFixtures.plan(.abandon, for: setup).digest != InstallFixtures.plan(.abandon, for: setup, extent: .init(wasShown: false)).digest)
    }

    @Test("a plan says the master storage keys are made on this Mac, and that nothing stored can be read without them")
    func storageKeys() throws {
        let setup = InstallFixtures.setup()
        for extent in [InstallFixtures.Extent(), .init(cluster: .running, hasRegistry: true, isConnected: true)] {
            let plan = InstallFixtures.plan(.install, for: setup, extent: extent)
            let said = plan.notices.filter { $0.contains("master storage keys") }
            #expect(said.count == 1)
            let notice = try #require(said.first)
            #expect(notice.contains("made on this Mac, and stay there"))
            #expect(notice.contains("Without them, or a copy of them, nobody can read again what is stored"))
        }
        // They are made once: a plan that makes none does not say it does.
        let kept = InstallFixtures.plan(.install, for: setup, extent: .init(cluster: .running, hasRegistry: true, isConnected: true, hasStorage: true))
        #expect(!kept.notices.contains { $0.contains("master storage keys") })
    }

    @Test("a plan that makes the storage opens it: it says where the working keys go, that none goes now, and what a restart does; no other plan says any of it")
    func opening() {
        func said(_ extent: InstallFixtures.Extent) -> (opens: [PlanFact], notices: [String]) {
            let plan = InstallFixtures.plan(.install, for: InstallFixtures.setup(), extent: extent)
            return (
                plan.facts.filter { if case .unseal = $0 { true } else { false } },
                plan.notices.filter { $0.contains("working key") || $0.contains("locked again") }
            )
        }
        for (extent, none) in [
            (InstallFixtures.Extent(), "has no application yet, so no working key is sent now"),
            // One that is up already may run applications, from before it had
            // a storage.
            (.init(cluster: .running, hasRegistry: true, isConnected: true, mayRead: true, hasKernel: true), "One that runs already must be run once more"),
        ] {
            let (opens, notices) = said(extent)
            #expect(opens == [.unseal(component: "datasphered", replicas: 2, applications: [])])
            #expect(notices.count == 3)
            for words in [
                "go from this Mac", "into the memory of DataSphere's key holder in the cluster", "The provider runs the machines that memory is in",
                "stay on this Mac", none, "restarts is locked again",
            ] {
                #expect(notices.contains { $0.contains(words) }, "\(words)")
            }
        }
        let kept = said(.init(cluster: .running, hasRegistry: true, isConnected: true, hasStorage: true))
        #expect(kept.opens.isEmpty && kept.notices.isEmpty)
    }

    // MARK: - What farcast refuses

    @Test("the check gives farcast's verdict on each input")
    func verdicts() async {
        let runner = InstallFixtureRunner(course: .unfinishedInstalls, pace: 0)
        func check(_ name: String, _ project: InstallProject = .new, _ region: String = "us-central1", _ cents: Int = 10_000) async -> InstallReply {
            await runner.run(.check(InstallInputs(cloud: .google, name: name, project: project, region: region, costLimitCents: cents))) { _ in }
        }
        let held = InstallFixtures.setup(number: 101).project
        #expect(await check("a-new-one") == .checked(InstallCheck()))
        #expect(await check("half-moon") == .checked(InstallCheck(name: .taken)))
        #expect(await check("second-window") == .checked(InstallCheck(name: .taken)))
        #expect(await check("farcast-one") == .checked(InstallCheck(name: .reservedPrefix)))
        #expect(await check("A name") == .checked(InstallCheck(name: .notAName)))
        #expect(await check("a-new-one", .existing("Not An ID")) == .checked(InstallCheck(project: .notAProject)))
        #expect(await check("a-new-one", .existing(held)) == .checked(InstallCheck(project: .fine, projectInUse: true)))
        #expect(await check("a-new-one", .new, "europe-west4", 7741) == .checked(InstallCheck(belowFloor: true, pricedElsewhere: true)))
    }

    @Test("a name that is held, a line of another install and a digest that is not the plan's are refused")
    func refusals() async throws {
        let runner = InstallFixtureRunner(pace: 0)
        func run(_ command: InstallCommand) async -> InstallReply { await runner.run(command) { _ in } }
        func kind(_ reply: InstallReply) -> InstallFailure.Kind? {
            if case .failed(let failure) = reply { failure.kind } else { nil }
        }
        let inputs = InstallFixtures.inputs
        guard case .setup(let setup) = await run(.setup(inputs)) else {
            Issue.record("no setup")
            return
        }
        // Begun with these choices, it is shown again; with others farcast
        // calls it a use it was not made for.
        #expect(await run(.setup(inputs)) == .setup(setup))
        for change in [{ $0.costLimitCents += 100 }, { $0.region = "us-east4" }, { $0.project = .existing("another-project-1") }] as [(inout InstallInputs) -> Void] {
            var other = inputs
            change(&other)
            #expect(kind(await run(.setup(other))) == .usage)
        }
        #expect(await run(.show(inputs.name)) == .setup(setup))
        for command in [InstallCommand.show("nothing-here"), .plan(.install, name: "nothing-here"), .plan(.abandon, name: "nothing-here"), .plan(.release(deletesData: false), name: "nothing-here")] {
            #expect(kind(await run(command)) == .notFound, "\(command)")
        }
        #expect(kind(await run(.verify(name: inputs.name, line: nil))) == .installState)

        let lines = InstallFixtures.cloudShellLines(setup).map(\.text)
        guard case .failed(let refused) = await run(.verify(name: inputs.name, line: lines[2])) else {
            Issue.record("another install's line was taken")
            return
        }
        #expect(refused.kind == .lineRefused && refused.field == .project)
        #expect(await run(.verify(name: inputs.name, line: lines[0])) == .verified)

        guard case .plan(let plan) = await run(.plan(.install, name: inputs.name)) else {
            Issue.record("no plan")
            return
        }
        #expect(kind(await run(.confirm(.install, name: inputs.name, digest: "sha256:0"))) == .planChanged)
        #expect(await run(.confirm(.install, name: inputs.name, digest: plan.digest)) == .installed(InstallFixtures.result(setup)))
        #expect(kind(await run(.setup(inputs))) == .nameTaken)
        #expect(kind(await run(.confirm(.install, name: inputs.name, digest: plan.digest))) == .nameTaken)
        #expect(kind(await run(.plan(.install, name: inputs.name))) == .nameTaken, "nothing of it is left to install")
        // It is no pending install any more.
        #expect(kind(await run(.plan(.abandon, name: inputs.name))) == .notFound)
    }

    // MARK: - What Cloud Shell would print

    @Test("the lines Cloud Shell would print read as what they are called", arguments: [InstallProject.new, .existing("an-existing-project-30-letters")])
    func printed(project: InstallProject) throws {
        var inputs = InstallFixtures.inputs
        inputs.project = project
        let setup = InstallFixtures.setup(for: inputs)
        let read = InstallFixtures.cloudShellLines(setup).map { PastedLine.read($0.text, want: setup.expect) }
        try #require(read.count == 5)
        let line = InstallFixtures.cloudShellLines(setup)[0].text
        #expect(read[0] == .whole(line))
        #expect(read[1] == .joined(line))
        #expect(InstallFixtures.cloudShellLines(setup)[1].text.split(separator: "\n").count == 3)
        #expect(read[2] == .refused(SetupLineError(line: .setup, field: .project, reason: .mismatch)))
        #expect(read[3] == .refused(SetupLineError(line: .setup, field: .fields, reason: .count)))
        #expect(read[4] == .bareNumber)
    }

    // MARK: - The finder

    @Test("the made-up Mac holds one farcast to pick, and two with what is wrong with them")
    func finder() async {
        #expect(InstallFixtures.candidates == [
            FarcastCandidate(path: "/usr/local/bin/farcast"),
            FarcastCandidate(path: "/Users/example/bin/farcast-darwin-arm64", verdict: .refused(.notExecutable)),
            FarcastCandidate(path: "/Users/example/.local/bin/farcast", file: "/Users/Shared/farcast/farcast", verdict: .refused(.linksIntoAnOpenDirectory)),
        ])
        var walk = Walk(.smooth, farcastConfirmed: false)
        await walk.act(.look)
        #expect(walk.ran.isEmpty, "nothing runs before a copy is picked")
        await walk.act(.pickFarcast("/usr/local/bin/farcast"))
        await walk.act(.checkFarcast)
        #expect(walk.flow.isFarcastConfirmed)
    }

    // MARK: - Nothing real

    @Test("the setup, the teardown and the certificates can do nothing")
    func harmless() throws {
        let setup = InstallFixtures.setup()
        var blocks = [setup.block]
        for command in PlanCommand.allCases where command != .install {
            // A release's plan names the text by its hash alone.
            let block = InstallFixtures.released(setup, now: .now).teardown
            let stated = InstallFixtures.plan(command, for: setup).teardown
            #expect(block?.sha256.count == 64)
            #expect(stated == (command.isRelease ? .hashOnly(sha256: block?.sha256 ?? "") : .block(text: block?.text ?? "", sha256: block?.sha256 ?? "")), "\(command)")
            blocks.append(block?.text ?? "")
        }
        for block in blocks {
            let lines = block.split(separator: "\n", omittingEmptySubsequences: false).dropLast()
            #expect(lines.count > 5)
            #expect(lines.allSatisfy { $0.hasPrefix("#") }, "a line is no comment")
            // Nothing a shell reads even in a comment, history expansion
            // among it.
            #expect(!block.contains { "!`$\\\r".contains($0) })
        }
        for certificate in [setup.readerCertificate, setup.writerCertificate] {
            let body = certificate.split(separator: "\n").filter { !$0.hasPrefix("-----") }.joined()
            let text = String(decoding: try #require(Data(base64Encoded: body)), as: UTF8.self)
            #expect(text.hasPrefix("An illustration of the "))
        }
    }

    @Test("no fixture names a real account, address, project or home", arguments: InstallCourse.allCases)
    func nothingReal(_ course: InstallCourse) async throws {
        var walk = Walk(course)
        await walk.act(.look)
        for pending in walk.flow.listing?.pending ?? [] { await walk.say(.show(pending.name)); await walk.say(.plan(.abandon, name: pending.name)) }
        for instance in walk.flow.listing?.instances ?? [] {
            for command in PlanCommand.allCases { await walk.say(.plan(command, name: instance.name)) }
        }
        try await walk.toTheLine()
        // Whatever the course does to it, what another try comes to as well.
        for action in [InstallAction.goAhead, .confirm, .tryAgain, .confirm] { await walk.act(action) }

        let ids = /[a-z][a-z0-9]{29,31}/
        for reply in walk.replies {
            let text = String(describing: reply)
            // An image is named by its digest behind the same sign, and the
            // made-up project's own accounts by its ID.
            let named = text.replacing("\u{40}sha256:", with: "").replacing(/\x40exampleproject[a-z0-9]*\.iam\.gserviceaccount\.com/, with: "")
            #expect(!named.contains("\u{40}"), "an address")
            #expect(!text.contains("/Users/") && !text.contains(NSHomeDirectory()), "a home")
            guard case .setup(let setup) = reply else { continue }
            let want = setup.expect
            #expect(SetupLines.matches(.project, want.project) && want.project.hasPrefix("exampleproject"))
            for id in [want.pool, want.readerProvider, want.writerProvider] { #expect(SetupLines.matches(.longID, id)) }
            for id in [want.readerAccount, want.writerAccount, want.nodeAccount] { #expect(SetupLines.matches(.shortID, id)) }
            for match in setup.block.matches(of: ids) { #expect(match.output.hasPrefix("example")) }
        }
    }
}

/// The wizard played as the operator plays it, each run it asks for run to
/// its end before the next act.
private struct Walk {
    var flow: InstallFlow
    let runner: InstallFixtureRunner
    private(set) var ran: [InstallCommand] = []
    /// What farcast said, without its times.
    private(set) var events: [InstallProgress] = []
    private(set) var lines: [InstallProgress] = []
    private(set) var replies: [InstallReply] = []

    init(_ course: InstallCourse, farcastConfirmed: Bool = true) {
        flow = InstallFixtures.flow(farcastConfirmed: farcastConfirmed, timeZone: "Europe/Amsterdam")
        runner = InstallFixtureRunner(course: course, pace: 0)
    }

    mutating func act(_ action: InstallAction) async {
        var next = flow.handle(action)
        while let command = next {
            ran.append(command)
            let (reply, said) = await run(command)
            for event in said { flow.progress(event, of: command) }
            // Every step a run that ended well has is marked off, but the one
            // that a storage did not get past.
            let warnings = said.map(\.timeless)
            let open: [ProgressPhase] = warnings.contains(.warned(.rolloutUnfinished, .dataSphere)) ? [.storageWait]
                : warnings.contains(.warned(.storageNotOpened, .dataSphere)) ? [.storageUnseal] : []
            switch reply {
            case .verified, .installed:
                #expect(flow.phases.filter { $0.state != .done }.map(\.phase) == open, "\(command) left a step open")
            default: break
            }
            // Its steps brought every other part up, before the wizard says so.
            if case .installed = reply {
                #expect(flow.up == Set(InstallPart.allCases).subtracting(open.isEmpty ? [] : [.datasphere]))
            }
            next = flow.receive(reply, to: command)
        }
    }

    /// One run beside the flow.
    mutating func say(_ command: InstallCommand) async {
        _ = await run(command)
    }

    private mutating func run(_ command: InstallCommand) async -> (InstallReply, [InstallProgress]) {
        let heard = Mutex<[InstallProgress]>([])
        let reply = await runner.run(command) { event in heard.withLock { $0.append(event) } }
        let said = heard.withLock { $0 }
        lines += said
        events += said.map(\.timeless)
        replies.append(reply)
        return (reply, said)
    }

    func waits(_ phase: ProgressPhase) -> Int {
        events.count { said in
            guard case .event(let event) = said, case .waiting = event.state else { return false }
            return event.phase == phase
        }
    }

    /// How many times an install was agreed to.
    var yeses: Int {
        ran.count { if case .confirm(.install, _, _) = $0 { true } else { false } }
    }

    /// A new install as far as its line, pasted as a terminal breaks it.
    mutating func toTheLine() async throws {
        await act(.startNew)
        await act(.goAhead)
        #expect(flow.screen == .basics)
        flow.draft.cloud = .google
        flow.draft.cost = .amount(20_000)
        await act(.goAhead)
        #expect(flow.screen == .keys)
        await act(.goAhead)
        #expect(flow.screen == .google)
        flow.pasted = InstallFixtures.cloudShellLines(try #require(flow.setup))[1].text
        #expect(flow.canGoAhead)
    }

    mutating func remove() async throws {
        let name = try #require(flow.name)
        await act(.remove(name))
        try await confirmRemoval(of: name)
    }

    mutating func confirmRemoval(of name: String) async throws {
        #expect(flow.screen == .abandon)
        #expect(flow.plan?.teardown != nil)
        await act(.confirm)
        #expect(flow.screen == .removed(.abandon))
    }

    mutating func release(_ named: String? = nil) async throws {
        let name = try #require(named ?? flow.name)
        await act(.release(name))
        #expect(!flow.canConfirm, "a release waits for the name typed again")
        flow.retypedName = name
        await act(.confirm)
        #expect(flow.screen == .removed(.release(deletesData: false)))
        guard case .block? = flow.lastTeardown else {
            Issue.record("the teardown is lost")
            return
        }
        await act(.home)
        #expect(flow.listing == InstallListing())
    }
}

/// A plan's facts, asked for by what they are.
private extension PlanDocument {
    /// What it adds a month, line by line.
    var standingCents: Int? { cost?.standing.map(\.monthCents).reduce(0, +) }

    var images: [String] {
        facts.compactMap { if case .image(let image) = $0 { image.component } else { nil } }
    }

    var mints: [String] {
        facts.compactMap { if case .mint(let what) = $0 { what } else { nil } }
    }

    /// What it lets the instance's reader read.
    var reads: [String] {
        facts.compactMap { if case .readerMayRead(let what) = $0 { what } else { nil } }.flatMap { $0 }
    }

    var notices: [String] {
        facts.compactMap { if case .notice(let text) = $0 { text } else { nil } }
    }

    /// Every fact but the notices, by what it does and, where a plan has
    /// several, to what.
    var steps: [String] {
        facts.compactMap { fact in
            switch fact {
            case .cost: "cost"
            case .setup: "setup"
            case .cloud(_, let action, _): action
            case .region: "region"
            case .identityRoute: "identity_route"
            case .image(let image): "image:\(image.component)"
            case .mint(let what): "mint:\(what)"
            case .write(let kind, _, let name, _): "\(kind)/\(name)"
            case .readerMayRead: "reader"
            case .readerGrant(let grant): "reader_grant:\(grant.resource)"
            case .grant(let grant): "grant:\(grant.name)"
            case .kernelSettings: "kernel_settings"
            case .costLimit: "cost_limit"
            case .pin: "pin"
            case .restart(let component, _): "restart:\(component)"
            case .unseal: "unseal"
            case .storedData: "stored_data"
            case .keepers: "keepers"
            case .teardown: "teardown"
            case .erases: "erases"
            case .notice: nil
            }
        }
    }

    /// What it does `action` to at the provider.
    func targets(of action: String) -> [String] {
        facts.compactMap { if case .cloud(_, action, let target) = $0 { target } else { nil } }
    }
}

private extension InstallCommand {
    /// It looks into a cluster.
    var isStorage: Bool { if case .storage = self { true } else { false } }
}

private extension InstallFixtureRunner {
    /// The name one more offer suggests.
    func offered() async -> String? {
        if case .offer(let offer) = await run(.offer, progress: { _ in }) { offer.suggestedName } else { nil }
    }
}
