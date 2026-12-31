import Foundation
import Testing
@testable import FarSightUI
@testable import FarSightCore
import FarSightFixtures

/// What a page may say of the bill, of a deletion and of nothing being there
/// or done. It rests on what farcast said last, and where that is not known
/// the page says so, and what to do. So each thing that can go wrong is played
/// at each place it can go wrong at, over each thing the look after it can
/// find, or with no look that succeeds; and one table of sentences is held
/// against every page there is on the way.
@Suite("Install: what a page may say") struct InstallSaysTests {
    /// Where the wizard was when it went wrong.
    enum Place: CaseIterable {
        case setup, check, plan, rest, yes, planOver, midway, clusterUp, removal, removalYes, release, releaseYes, releaseMidway

        /// What this Mac held before it.
        var before: InstallListing {
            switch self {
            case .setup: Found.pending(.setupShown)
            case .check: Found.pending(.coordinatesReceived)
            case .plan, .yes, .planOver, .midway, .clusterUp, .removal, .removalYes: Found.pending(.verified)
            case .rest: Found.instance(.running, missing: ["technocore"])
            case .release, .releaseYes, .releaseMidway: Found.instance(.running)
            }
        }

        /// The steps farcast had said by then.
        var steps: [ProgressPhase] {
            switch self {
            case .planOver: [.planCheck]
            case .midway: [.planCheck, .clusterCreate]
            case .clusterUp: [.planCheck, .clusterCreate, .health]
            case .releaseMidway: [.planCheck, .clusterDelete]
            default: []
            }
        }
        /// A run that was agreed to, and may have done something.
        var isAgreed: Bool { [.yes, .planOver, .midway, .clusterUp, .removalYes, .releaseYes, .releaseMidway].contains(self) }
        /// A step after the plan's own had begun.
        var hasBegun: Bool { steps.count > 1 }
    }

    /// farcast ends so only before its first step, or never began.
    static let atOnce: Set<InstallFailure.Kind> = [.runInProgress, .usage, .notStarted]

    /// What the look after it can find of the install.
    enum Found: CaseIterable {
        case waiting, verified, handedOver, handOffReleased, making, failed, half, whole, going, torn, busyEntry, busyRecord, nothing

        static let name = "birch"
        static func pending(_ state: PendingState, busy: Bool = false) -> InstallListing {
            InstallListing(pending: [PendingInstall(name: name, kind: .install, state: state, busy: busy)])
        }
        static func instance(_ status: Instance.Status, missing: [String] = [], asked: Bool = true, busy: Bool = false) -> InstallListing {
            InstallListing(instances: [InstanceListing(
                name: name, status: status, missing: missing, reader: .granted,
                identity: InstanceIdentity(readerRoute: .certificate, writerRoute: .certificate, roles: [.reader, .writer], anchor: .ok), clusterAsked: asked, busy: busy
            )])
        }

        var listing: InstallListing {
            switch self {
            case .waiting: Self.pending(.setupShown)
            case .verified: Self.pending(.verified)
            case .handedOver: Self.instance(.provisioning, missing: ["cluster"], asked: false)
            case .handOffReleased: Self.instance(.deleting, missing: ["cluster"], asked: false)
            case .making: Self.instance(.provisioning, missing: ["cluster"])
            case .failed: Self.instance(.error, missing: ["cluster"])
            case .half: Self.instance(.running, missing: ["technocore"])
            case .whole: Self.instance(.running)
            case .going: Self.instance(.deleting)
            case .torn: InstallListing(pending: [PendingInstall(name: Self.name, problem: SectionProblem(section: .record, kind: .pendingUnrecorded, message: "its file"))])
            case .busyEntry: Self.pending(.verified, busy: true)
            case .busyRecord: Self.instance(.provisioning, missing: ["cluster"], busy: true)
            case .nothing: InstallListing()
            }
        }
    }

    /// One page, with what farcast said last of what is there: nil where that
    /// is from before something went wrong, and nobody has seen since.
    struct Page {
        var place: Place
        var kind: InstallFailure.Kind
        var flow: InstallFlow
        var known: InstallStanding?
        var journey: InstallJourney
        /// All that it says, on the step that it is about, and with the
        /// explanation of the first step.
        var own: String, said: String

        @MainActor init(_ place: Place, _ kind: InstallFailure.Kind, _ flow: InstallFlow, known: InstallListing?) {
            (self.place, self.kind, self.flow) = (place, kind, flow)
            self.known = known.map { InstallStanding(Found.name, in: $0) }
            journey = InstallJourney(model: InstallModel(flow: flow, runner: InstallFixtureRunner(), open: { _ in }, copy: { _ in }))
            let step = journey.isRemoving ? .removal : InstallStep.of(flow.screen).last ?? .welcome
            // What the pane of a removal says that has nothing else to show.
            let help = journey.help(step), isWaiting = flow.plan == nil && journey.teardownBlock == nil && journey.isRemoving && !flow.isAnotherAtWork
            let more: [String?] = [
                help.title, help.notice?.text, journey.removalHint?.text, journey.leaveName, journey.actName,
                isWaiting && flow.failure != nil && !journey.isGone ? journey.couldNotLook : nil,
            ]
            let entry = flow.screen == .start ? journey.entry.map { [$0.standing, $0.short, $0.invitation, $0.action] } ?? [] : []
            let gone = flow.plan.map(journey.lost) ?? [], ways: [String] = if case .explain(let reason) = flow.screen { journey.ways(out: reason) } else { [] }
            own = ([journey.title(step), journey.about(step)] + help.text + more.compactMap(\.self) + journey.foundData + entry + ways
                + [journey.warnsOfAnothers].compactMap(\.self) + (flow.screen == .release ? gone : [])).joined(separator: "\n")
            said = ([own] + (journey.isRemoving ? [] : journey.help(.welcome).text)).joined(separator: "\n")
        }

        /// The page says one of these.
        func says(_ words: [String]) -> Bool { words.contains(where: said.contains) }
        /// Nobody but this app is at work on it, and nothing is running.
        var isAtRest: Bool { flow.running == nil }
        /// The run did nothing: it only read, or was refused at once. So is
        /// an abandon of what farcast says is an instance.
        var didNothing: Bool {
            !place.isAgreed || InstallSaysTests.atOnce.contains(kind) || (!place.hasBegun && kind == .planChanged) || (place == .removalYes && [.installState, .nameTaken].contains(kind))
        }
    }

    /// A sentence, by words it alone has, and where it may stand.
    struct Rule {
        var what: String
        var words: [String]
        var mayStand: (Page) -> Bool
    }

    static let rules: [Rule] = [
        Rule(what: "nothing bills", words: [
            "nothing bills", "Nothing was made", "Nothing costs anything", "nothing costs anything", "No cluster was asked for", "never asked for a cluster",
            "before it asked for a cluster", "made none itself",
        ]) { $0.known?.neverAskedForACluster == true },
        Rule(what: "nothing is deleted", words: ["Nothing was deleted", "Nothing is deleted yet"]) { $0.known?.record != nil && $0.known?.isBeingReleased == false },
        // No refusal says it: farcast finds no install where there is a
        // FarCast by now, and no FarCast where there is an install.
        Rule(what: "it is gone", words: ["is not here", "holds nothing of", "holds no such", "Nothing to remove"]) { $0.known?.isGone == true },
        Rule(what: "it is a FarCast now", words: ["is a FarCast now"]) { $0.known.map { $0.record != nil } ?? [.installState, .nameTaken].contains($0.kind) },
        Rule(what: "nothing was done", words: ["nothing was done", "Nothing was done", "changed nothing", "did nothing"]) { $0.didNothing },
        Rule(what: "it is still kept", words: ["keeps it as far as it got", "until you remove it"]) { $0.known?.isGone != true },
        // A cluster that is another install's goes on billing its owner, and
        // no page calls it this one's.
        Rule(what: "its removal ends the billing, and is of this one's own cluster", words: [
            "ends its billing", "ends the billing", "end the billing", "ends that", "It deletes this FarCast", "its applications keep in the cluster", "that deletes it at Google first",
        ]) { $0.kind != .clusterForeign || $0.known?.neverAskedForACluster == true || $0.known?.isWhole == true },
        // Nor does a page promise that another install's cluster still stands
        // once the removal has begun: it may have deleted it.
        Rule(what: "the other install's cluster still stands", words: [
            "belongs to another FarCast install", "is another FarCast install's", "is another install's", "so is its bill", "Leave here to keep it", "Keep this one",
        ]) { $0.known?.isBeingReleased != true },
        Rule(what: "nothing left to do", words: ["Nothing is left for you to do", "birch is removed"]) { $0.known?.isGone == true },
    ]

    @Test("no page says that nothing bills, was made, was deleted, was done or is left, but where farcast said so last", arguments: Place.allCases)
    @MainActor func table(_ place: Place) throws {
        var broken: Set<String> = [], used: Set<String> = [], count = 0
        try Self.everyPage(from: place) { page in
            count += 1
            let at = "\(place) after \(page.kind), known \(page.known.map { "\($0.record?.status as Any) \($0.entry?.state as Any)" } ?? "nothing"), on \(page.flow.screen)"
            for rule in Self.rules where page.says(rule.words) {
                if rule.mayStand(page) { used.insert(rule.what) } else { broken.insert("\(rule.what): \(at)\n\(page.said)") }
            }
            guard page.isAtRest, case .some = page.flow.name else { return }
            if page.says(["One moment", "FarCast looks what is there"]) { broken.insert("waits for nothing: \(at)\n\(page.said)") }
            // farcast's own word that it is an instance is not lost with the look.
            if page.flow.screen == .abandon, page.known == nil, let why = page.flow.failure?.kind, [.installState, .nameTaken].contains(why), !page.says(["birch is a FarCast now"]) {
                broken.insert("not said to be a FarCast: \(at)\n\(page.said)")
            }
            // Where a cluster may be there, or nobody knows, the bill is said.
            // An abandon is of what never asked for a cluster, until farcast
            // finds no such install.
            let mayBill = page.known?.clusterMayExist ?? (page.flow.screen != .abandon || page.flow.failure?.kind == .notFound)
            if [.checking, .cost, .creating, .release, .abandon].contains(page.flow.screen), mayBill, !page.own.contains("bill") { broken.insert("says nothing of the bill: \(at)\n\(page.said)") }
            // A phone has the notice of a removal alone on the screen.
            if page.flow.screen == .release, page.known == nil, page.flow.failure != nil, page.flow.foundData == nil, page.flow.plan == nil, !page.flow.isAnotherAtWork, page.journey.help(.removal).notice?.text.contains("Try again looks") != true {
                broken.insert("the notice names no way on: \(at)\n\(page.said)")
            }
            // Beside data to be deleted it says that nobody knows what is
            // deleted already.
            if page.flow.foundData != nil, page.known == nil, !page.says(["What was deleted by then is not known", "could not see whether a removal of it began before"]) {
                broken.insert("not said to be unknown: \(at)\n\(page.said)")
            }
            // Where nobody knows, there is another try that looks.
            if page.known == nil, page.flow.failure != nil || page.flow.plan?.isConfirmable == false {
                var next = page.flow
                if next.handle(.tryAgain) == nil, page.kind != .setupMismatch, page.kind != .lineRefused, !page.journey.isGone { broken.insert("no other try: \(at)") }
            }
        }
        #expect(broken.isEmpty, "\(broken.count) of \(count) pages: \(broken.sorted().prefix(3).joined(separator: "\n---\n"))")
        #expect(count > 50 && !used.isEmpty)
    }

    @Test("past another install's cluster no page of one that may have asked for its own offers a removal, and one that asked for none leaves the cluster as it is")
    @MainActor func anothers() throws {
        var broken: Set<String> = [], kept = 0, left = 0
        for place in Place.allCases where [.plan, .rest, .yes, .planOver, .midway, .clusterUp].contains(place) {
            try Self.everyPage(from: place, kinds: [.clusterForeign]) { page in
                // As long as that is what the page is about, and nobody else
                // is at work or has removed it.
                let said = page.flow.failure.map { [$0] } ?? page.flow.plan?.blocks ?? []
                guard page.isAtRest, said.contains(where: { $0.kind == .clusterForeign }), !page.flow.isAnotherAtWork, !page.journey.isGone else { return }
                if page.journey.isLost {
                    if page.says(["Look for one named"]) { broken.insert("sends to another's: \(place)\n\(page.said)") }
                    return
                }
                let at = "\(place), known \(page.known.map { "\($0.record?.status as Any) \($0.entry?.state as Any)" } ?? "nothing"), on \(page.flow.screen)"
                let removes = (0...InstallStep.removal.rawValue).compactMap(InstallStep.init(rawValue:)).flatMap { page.journey.help($0).acts }.contains { $0.title.contains("Remove") }
                let isOver = said.contains(where: page.journey.isOnlyRemovable)
                if page.known?.neverAskedForACluster == true {
                    left += 1
                    if !isOver || !page.journey.mayRemove || !page.says(["That leaves the cluster as it is"]) { broken.insert("\(at)\n\(page.said)") }
                } else {
                    kept += 1
                    if isOver || removes || page.journey.mayRemove || page.journey.againName != "Look again" { broken.insert("a removal: \(at)") }
                    let warns = page.known?.isBeingReleased == true ? "going on would delete it" : "Removing this one would delete it"
                    if !page.says(["another install's"]) || !page.says([warns]) { broken.insert("\(at)\n\(page.said)") }
                }
            }
        }
        #expect(broken.isEmpty, "\(broken.sorted().prefix(4).joined(separator: "\n---\n"))")
        #expect(kept > 0 && left > 0)
    }

    /// The start after "Not now" on each page that has just said it, over all
    /// that may be listed by then, and the page of a release that is reached
    /// from there all the same.
    @Test("after Not now the start says whose the cluster is and offers no removal of it, and a release reached all the same never calls it this FarCast's, nor says that its billing ends", arguments: [
        Place.plan, .rest, .yes, .midway, .clusterUp,
    ])
    @MainActor func anothersLater(_ place: Place) throws {
        var broken: Set<String> = [], starts = 0, releases = 0
        try Self.everyPage(from: place, kinds: [.clusterForeign]) { page in
            // Of one that was gone by then, one listed later is another one.
            let said = page.flow.failure ?? page.flow.plan?.blocks.first
            guard page.isAtRest, !page.flow.isGone, [.cost, .creating].contains(page.flow.screen), said?.kind == .clusterForeign else { return }
            for found in Found.allCases {
                var flow = page.flow
                let held = InstallStanding(Found.name, in: found.listing), at = "\(place), then \(found)"
                let leaves = flow.handle(flow.screen == .cost ? .notNow : .home)
                try #require(leaves == .listing)
                _ = flow.receive(.listing(found.listing), to: .listing)
                guard !held.isGone, !held.isAtWork else { continue }
                let start = Page(place, .clusterForeign, flow, known: found.listing), entry = try #require(start.journey.entry)
                let removes = start.journey.help(.welcome).acts.contains { $0.title.contains("Remove") }
                guard held.record != nil, !held.neverAskedForACluster, !held.isWhole else {
                    // Its removal is an abandon, or a release that deletes
                    // nothing at Google: that cluster stays as it is. Or all
                    // of it runs, on a cluster of its own.
                    if ((held.neverAskedForACluster || held.isWhole) && flow.mayBeAnothers(Found.name)) || removes != (entry.exit != nil) || start.says(["another FarCast install"]) { broken.insert("warns of nothing: \(at)\n\(start.said)") }
                    continue
                }
                starts += 1
                if removes || entry.exit != nil { broken.insert("a removal on the start: \(at)") }
                if !start.says([held.isBeingReleased ? "was another FarCast install's" : "belongs to another FarCast install"]) || !start.says(["would delete"]) || !start.says(["start another under another name"]) { broken.insert("the start does not say it: \(at)\n\(start.said)") }
                // No sentence sends to a removal.
                if start.says(["Finish removing", "emove it", "bills until"]) { broken.insert("sends to a removal: \(at)\n\(start.said)") }

                guard flow.handle(.release(Found.name)) == .plan(.release(deletesData: false), name: Found.name) else { continue }
                var ways = [("before its plan", flow)]
                let planned = Self.plan(.release(deletesData: false))
                var here = flow, blocked = flow, failed = flow
                _ = here.receive(.plan(planned), to: .plan(.release(deletesData: false), name: Found.name))
                ways.append(("its plan", here))
                _ = blocked.receive(.plan(Self.plan(.release(deletesData: false), blocks: .bucketHoldsData)), to: .plan(.release(deletesData: false), name: Found.name))
                _ = blocked.receive(.listing(found.listing), to: .listing)
                ways.append(("its data found", blocked))
                if blocked.handle(.deleteData) != nil {
                    _ = blocked.receive(.plan(Self.plan(.release(deletesData: true))), to: .plan(.release(deletesData: true), name: Found.name))
                    ways.append(("its data too", blocked))
                }
                _ = failed.receive(.failed(InstallFailure(kind: .timeout, message: "farcast's words")), to: .plan(.release(deletesData: false), name: Found.name))
                ways.append(("its plan failed", failed))
                here.retypedName = Found.name
                let agreed = here.handle(.confirm), confirm = try #require(agreed)
                ways.append(("under way", here))
                _ = here.receive(.failed(InstallFailure(kind: .timeout, message: "farcast's words")), to: confirm)
                ways.append(("it stopped, and nobody has looked", here))
                _ = here.receive(.listing(found.listing), to: .listing)
                _ = here.receive(.plan(planned), to: .plan(.release(deletesData: false), name: Found.name))
                ways.append(("planned again after it stopped", here))
                for (what, flow) in ways {
                    let page = Page(place, .clusterForeign, flow, known: found.listing), at = "\(at), \(what)"
                    for rule in Self.rules where page.says(rule.words) && !rule.mayStand(page) { broken.insert("\(rule.what): \(at)\n\(page.said)") }
                    guard page.isAtRest else { continue }
                    releases += 1
                    let isOpen = flow.isPlanOpen
                    // First of all, and over the box for the name.
                    if !page.journey.removalAbout.contains("another") || (isOpen && page.journey.warnsOfAnothers == nil) { broken.insert("does not say whose it is: \(at)\n\(page.said)") }
                }
            }
        }
        #expect(broken.isEmpty, "\(broken.count): \(broken.sorted().prefix(4).joined(separator: "\n---\n"))")
        #expect(starts > 0 && releases > 0)
    }

    @Test("what cannot be gone on with sends nobody to delete a cluster that is another install's, nor the project it is in", arguments: [
        InstallResume.Reason.unreadable, .anotherRoute, .keysElsewhere,
    ])
    @MainActor func anothersExplained(_ reason: InstallResume.Reason) throws {
        func record(_ status: Instance.Status, _ route: IdentityRoute = .certificate, _ roles: Set<IdentityRole> = [.reader, .writer], problem: SectionProblem? = nil) -> InstallListing {
            InstallListing(instances: [InstanceListing(
                name: Found.name, status: status, missing: ["technocore"], problem: problem, reader: .granted,
                identity: InstanceIdentity(readerRoute: route, writerRoute: route, roles: roles, anchor: .ok)
            )])
        }
        let torn = SectionProblem(section: .record, kind: .recordUnreadable, message: "its file")
        var listings: [InstallListing] = switch reason {
        case .anotherRoute: [record(.running, .googleMadeKey), record(.provisioning, .googleMadeKey)]
        case .keysElsewhere: [record(.running, .certificate, []), record(.provisioning, .certificate, [])]
        default: [record(.provisioning, problem: torn), record(.provisioning)]
        }
        if reason == .unreadable { listings[1].pending = [PendingInstall(name: Found.name, problem: torn)] }
        for listing in listings {
            for isAnothers in [false, true] {
                var flow = InstallFixtures.flow(farcastConfirmed: true)
                _ = flow.handle(.look)
                _ = flow.receive(.listing(Found.making.listing), to: .listing)
                _ = flow.handle(.goOn(Found.name))
                _ = flow.receive(.plan(Self.plan(.install, blocks: isAnothers ? .clusterForeign : .forbidden)), to: .plan(.install, name: Found.name))
                _ = flow.receive(.listing(Found.making.listing), to: .listing)
                _ = flow.handle(.notNow)
                _ = flow.receive(.listing(listing), to: .listing)
                _ = flow.handle(.goOn(Found.name))
                try #require(flow.screen == .explain(reason))
                let page = Page(.plan, isAnothers ? .clusterForeign : .forbidden, flow, known: listing), help = page.journey.help(.removal)
                let sends = ["Look for one", "look through your projects", "shut it down", "shut the project down", "Deleting it", "delete the cluster", "ends its billing", "Or remove it"]
                #expect(page.says(sends) != isAnothers, "\(page.said)")
                #expect(page.says(["Leave the cluster named farcast-birch"]) == isAnothers && page.says(["belongs to another FarCast install"]) == isAnothers, "\(page.said)")
                if isAnothers { #expect(help.address == nil && help.acts.isEmpty, "\(help.acts.map(\.title))") }
            }
        }
    }

    @Test("a pending install alone whose file is damaged keeps its way out by hand, and past another install's cluster that way leaves the cluster and its project", arguments: [false, true])
    @MainActor func anothersTorn(isAnothers: Bool) throws {
        let torn = InstallListing(pending: [PendingInstall(name: Found.name, problem: SectionProblem(section: .record, kind: .recordUnreadable, message: "its file"))])
        var flow = InstallFixtures.flow(farcastConfirmed: true)
        _ = flow.handle(.look)
        _ = flow.receive(.listing(Found.verified.listing), to: .listing)
        _ = flow.handle(.goOn(Found.name))
        _ = flow.receive(.offer(InstallFixtures.offer()), to: .offer)
        _ = flow.receive(.plan(Self.plan(.install, blocks: isAnothers ? .clusterForeign : .forbidden)), to: .plan(.install, name: Found.name))
        _ = flow.receive(.listing(Found.verified.listing), to: .listing)
        _ = flow.handle(.notNow)
        _ = flow.receive(.listing(torn), to: .listing)
        _ = flow.handle(.goOn(Found.name))
        try #require(flow.screen == .explain(.unreadable) && flow.anothers.isEmpty == !isAnothers)
        let page = Page(.plan, isAnothers ? .clusterForeign : .forbidden, flow, known: torn)
        #expect(page.journey.help(.removal).address == .projects)
        for way in ["a workload identity pool, its two providers and three service accounts", "remove the folder pending/birch from FarCast's configuration folder yourself"] {
            #expect(page.says([way]), "\(page.said)")
        }
        #expect(page.says(["Leave the cluster named farcast-birch"]) == isAnothers && page.says(["shut it down"]) != isAnothers, "\(page.said)")
        #expect(!page.says(["would delete it", "Keep this one"]), "\(page.said)")
    }

    @Test(
        "what a removal printed that nobody could read is on its page from the moment it came, whatever a look finds or does not, and until then nothing says that there is nothing to remove",
        arguments: [Place.removalYes, .releaseYes, .releaseMidway]
    )
    @MainActor func unread(_ place: Place) throws {
        let answer = try #require(UnreadAnswer(Data("{\"teardown\":".utf8)))
        var lost: Set<String> = [], offered = 0
        try Self.everyPage(from: place, kinds: [.answerUnread, .otherCommit, .internal], came: answer) { page in
            // Then the removal did not touch it, and another prints the text.
            guard page.known?.record == nil || (page.flow.screen != .abandon && page.known?.isBeingReleased == true) else { return }
            let at = "\(page.kind), known \(page.known.map { "\($0.record?.status as Any) \($0.entry?.state as Any)" } ?? "nothing"), on \(page.flow.screen)"
            // An install's own text is on the page to paste, or kept from it
            // while another farcast may use what it takes away.
            if case .block = page.flow.teardown { return }
            offered += 1
            if page.journey.unreadAnswer != answer || page.flow.onlyCopy != OnlyCopy(answer.text, isUnread: true) { lost.insert(at) }
            if page.says(["Nothing to remove", "It is not here", "holds no such"]) { lost.insert("nothing there: \(at)") }
            if case .removed = page.flow.screen { return }
            if page.journey.leaveName != "Leave anyway" { lost.insert("leaves it as \(page.journey.leaveName ?? "nothing"): \(at)") }
        }
        #expect(lost.isEmpty, "\(lost.sorted().joined(separator: "\n"))")
        #expect((offered > 0) == (place != .removalYes))
    }

    @Test("the start says of an install that it bills, or may, only where a cluster may be there, and nothing else where one may", arguments: Found.allCases)
    @MainActor func start(_ found: Found) throws {
        let held = InstallStanding(Found.name, in: found.listing)
        guard !held.isGone else { return }
        let entry = try #require(StartEntry.all(found.listing).first), says = [entry.standing, entry.short].joined(separator: "\n").lowercased()
        let claims = says.replacing("nothing bills", with: "").contains("bill")
        if held.neverAskedForACluster { #expect(!claims, "\(says)") }
        if held.clusterMayExist, entry.resume != .done { #expect(claims && !says.contains("nothing bills"), "\(says)") }
    }

    @Test("what cannot be gone on with says whether it may bill, by what farcast lists of it, and that a removal ends that only where it may")
    @MainActor func explained() throws {
        var said: Set<String> = []
        let torn = SectionProblem(section: .record, kind: .recordUnreadable, message: "its file")
        let entries: [PendingInstall?] = [
            nil, PendingInstall(name: Found.name, kind: .install, state: .verified), PendingInstall(name: Found.name, kind: .install, state: .unknown),
            PendingInstall(name: Found.name, problem: torn), PendingInstall(name: Found.name, kind: .deviceAdd, state: .verified),
        ]
        let statuses: [Instance.Status?] = [nil, .provisioning, .running, .unreachable, .error, .deleting, .unknown]
        for (route, roles) in [(IdentityRoute.certificate, Set<IdentityRole>()), (.googleMadeKey, [.reader, .writer])] {
            for (entry, status) in entries.flatMap({ entry in statuses.map { (entry, $0) } }) {
                for asked in [true, false] {
                    let record = status.map { InstanceListing(
                        name: Found.name, status: $0, missing: ["technocore"], reader: .granted,
                        identity: InstanceIdentity(readerRoute: route, writerRoute: route, roles: roles, anchor: .ok), clusterAsked: asked
                    ) }
                    var flow = InstallFixtures.flow(farcastConfirmed: true)
                    let listing = InstallListing(instances: [record].compactMap(\.self), pending: [entry].compactMap(\.self))
                    _ = flow.handle(.look)
                    _ = flow.receive(.listing(listing), to: .listing)
                    _ = flow.handle(.goOn(Found.name))
                    guard case .explain(let reason) = flow.screen, reason != .deviceAdd else { continue }
                    let journey = InstallJourney(model: InstallModel(flow: flow, runner: InstallFixtureRunner(), open: { _ in }, copy: { _ in }))
                    let page = (journey.help(.removal).text + journey.ways(out: reason)).joined(separator: "\n"), at = "\(reason), \(String(describing: status)), asked \(asked)\n\(page)"
                    let held = InstallStanding(Found.name, in: listing), line = StartEntry.all(listing).map(\.standing).joined()
                    #expect(line.contains("bill") || !held.clusterMayExist, "\(at)\n\(line)")
                    if held.clusterMayExist { #expect(page.contains("bill") && !page.contains("nothing bills"), "\(at)") }
                    if held.isHandOff { #expect(!page.contains("ends its billing"), "\(at)") }
                    said.insert("\(reason) \(held.isHandOff)")
                }
            }
        }
        #expect(said.count > 5, "\(said)")
    }

    /// Every page there is after something went wrong at `place`: while the
    /// wizard looks, after each thing that finds, and after what it then asks
    /// for came, did not come, or was refused in its turn.
    @MainActor static func everyPage(
        from place: Place, kinds: [InstallFailure.Kind] = InstallFailure.Kind.allCases, came answer: UnreadAnswer? = nil, _ see: (Page) throws -> Void
    ) throws {
        for kind in kinds where !place.hasBegun || !atOnce.contains(kind) {
            var wrong: [InstallReply] = [.failed(InstallFailure(kind: kind, message: "farcast's words", answer: answer))]
            let began = try begun(place)
            if case .plan(let command, _)? = began.running { wrong.append(.plan(plan(command, blocks: kind))) }
            for reply in wrong {
                var flow = began
                let next = flow.receive(reply, to: try #require(flow.running))
                guard next == .listing else {
                    try see(Page(place, kind, flow, known: next == nil ? place.before : nil))
                    continue
                }
                try see(Page(place, kind, flow, known: nil))
                var blind = flow
                _ = blind.receive(.failed(InstallFailure(kind: .timeout, message: "no list")), to: .listing)
                try see(Page(place, kind, blind, known: nil))
                for found in Found.allCases {
                    var seen = flow
                    let then = seen.receive(.listing(found.listing), to: .listing)
                    try see(Page(place, kind, seen, known: found.listing))
                    guard case .plan(let command, _)? = then else { continue }
                    var planned = seen, refused = seen
                    _ = planned.receive(.plan(plan(command)), to: .plan(command, name: Found.name))
                    try see(Page(place, kind, planned, known: found.listing))
                    if refused.receive(.failed(InstallFailure(kind: .timeout, message: "no plan")), to: .plan(command, name: Found.name)) == .listing {
                        try see(Page(place, kind, refused, known: nil))
                        for since in [Found.nothing, .going, .whole] {
                            var again = refused
                            _ = again.receive(.listing(since.listing), to: .listing)
                            try see(Page(place, kind, again, known: since.listing))
                        }
                        _ = refused.receive(.failed(InstallFailure(kind: .timeout, message: "no list")), to: .listing)
                        try see(Page(place, kind, refused, known: nil))
                    } else {
                        try see(Page(place, kind, refused, known: nil))
                    }
                }
            }
        }
    }

    /// The wizard with the run going that is about to go wrong.
    private static func begun(_ place: Place) throws -> InstallFlow {
        var flow = InstallFixtures.flow(farcastConfirmed: true)
        func answer(_ reply: InstallReply) throws { _ = flow.receive(reply, to: try #require(flow.running)) }
        func press(_ action: InstallAction) { _ = flow.handle(action) }
        press(.look)
        try answer(.listing(place.before))
        switch place {
        case .removal, .removalYes: press(.remove(Found.name))
        case .release, .releaseYes, .releaseMidway: press(.release(Found.name))
        case .setup, .check, .plan, .rest, .yes, .planOver, .midway, .clusterUp:
            press(.goOn(Found.name))
            if flow.running == .offer { try answer(.offer(InstallFixtures.offer())) }
        }
        guard place.isAgreed else { return flow }
        guard case .plan(let command, _)? = flow.running else { throw InstallFailure(kind: .internal, message: "no plan is asked for at \(place)") }
        try answer(.plan(plan(command)))
        flow.retypedName = Found.name
        press(.confirm)
        let confirm = try #require(flow.running)
        for phase in place.steps {
            flow.progress(.began(phase), of: confirm)
            if phase != place.steps.last || place == .clusterUp || place == .planOver { flow.progress(.ended(phase), of: confirm) }
        }
        return flow
    }

    private static func plan(_ command: PlanCommand, blocks kind: InstallFailure.Kind? = nil) -> PlanDocument {
        let facts: [PlanFact] = switch command {
        case .abandon: [.teardown(.block(text: "the teardown", sha256: "its hash"))]
        case .release: [.cloud(service: "container", action: "delete_cluster", target: "farcast-birch"), .teardown(.hashOnly(sha256: "its hash"))]
        case .install: []
        }
        return PlanDocument(
            command: command, instance: Found.name, digest: "a digest", project: "a-project", region: "a-region", cluster: "farcast-birch", facts: facts,
            blocks: kind.map { [InstallFailure(kind: $0, message: "farcast's words")] } ?? []
        )
    }
}
