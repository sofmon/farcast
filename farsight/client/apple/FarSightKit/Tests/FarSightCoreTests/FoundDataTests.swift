import Testing
@testable import FarSightCore

/// The one step that lets the app destroy what an instance stored
/// (ADR 0021 decision 9): when a release that deletes the data may be asked
/// for, and what it takes to agree to one.
@Suite("A release that finds data")
struct FoundDataTests {
    typealias R = InstallReplies

    static let keeps = PlanCommand.release(deletesData: false), deletes = PlanCommand.release(deletesData: true)

    // MARK: - The rule as a table

    struct Row: CustomTestStringConvertible, Sendable {
        var name: String
        var plan: PlanDocument
        var found: (before: FoundData?, refused: FoundData?)
        var isOver = false
        var testDescription: String { name }

        init(_ name: String, _ plan: PlanDocument, _ found: FoundData?, refusedBefore: FoundData?, isOver: Bool = false) {
            (self.name, self.plan, self.found, self.isOver) = (name, plan, (found, refusedBefore), isOver)
        }
    }

    static let rows: [Row] = [
        Row("blocked because the storage holds data", R.plan(keeps, "birch", blocks: [R.failure(.bucketHoldsData)]), .byThePlan, refusedBefore: .byThePlan),
        Row("blocked for it, and for something else", R.plan(keeps, "birch", blocks: [R.failure(.forbidden), R.failure(.bucketHoldsData)]), .byThePlan, refusedBefore: .byThePlan),
        Row("not counted, no right to", R.plan(keeps, "birch", stored: .notCounted(.readerNotGranted)), nil, refusedBefore: .byTheRun),
        Row("not counted, no answer", R.plan(keeps, "birch", stored: .notCounted(.readerFailed)), nil, refusedBefore: .byTheRun),
        Row("counted, and empty", R.plan(keeps, "birch", stored: .empty), nil, refusedBefore: nil, isOver: true),
        Row("no bucket recorded", R.plan(keeps, "birch", stored: .noBucket), nil, refusedBefore: nil, isOver: true),
        Row("its bucket is gone", R.plan(keeps, "birch", stored: .gone), nil, refusedBefore: nil, isOver: true),
        // farcast blocks it, and does not only say so.
        Row("holds data, and is not blocked", R.plan(keeps, "birch", stored: .holdsData), nil, refusedBefore: nil),
        Row("says nothing of the storage", R.plan(keeps, "birch"), nil, refusedBefore: nil),
        Row("blocked by something else", R.plan(keeps, "birch", blocks: [R.failure(.credentialMissing)]), nil, refusedBefore: nil),
        Row("not counted, and blocked by something else", R.plan(keeps, "birch", stored: .notCounted(.readerFailed), blocks: [R.failure(.forbidden)]), nil, refusedBefore: nil),
        // The other plans say nothing of it, whatever they hold.
        Row("the plan that deletes it, blocked", R.plan(deletes, "birch", blocks: [R.failure(.bucketHoldsData)]), nil, refusedBefore: nil),
        Row("the plan that deletes it", R.plan(deletes, "birch", stored: .holdsData), nil, refusedBefore: nil),
        Row("the plan that deletes it, not counted", R.plan(deletes, "birch", stored: .notCounted(.readerFailed)), nil, refusedBefore: nil),
        Row("the plan that deletes it finds none", R.plan(deletes, "birch", stored: .empty), nil, refusedBefore: nil, isOver: true),
        Row("an abandon", R.plan(.abandon, "birch", blocks: [R.failure(.bucketHoldsData)]), nil, refusedBefore: nil),
        Row("an install", R.plan(.install, "birch", blocks: [R.failure(.bucketHoldsData)]), nil, refusedBefore: nil),
    ]

    @Test("a release that deletes the data may be asked for in two cases alone, by what the plan that keeps it says and whether one was refused for it before", arguments: rows)
    func table(_ row: Row) {
        #expect(FoundData(row.plan, wasRefused: false) == row.found.before)
        #expect(FoundData(row.plan, wasRefused: true) == row.found.refused)
        #expect(FoundData.isOver(by: row.plan) == row.isOver)
    }

    @Test("the table has every case of the rule, and every way a storage can stand")
    func wholeTable() {
        #expect(Set(Self.rows.flatMap { [$0.found.before, $0.found.refused] }.compactMap(\.self)) == Set(FoundData.allCases))
        let said = Self.rows.filter { $0.plan.command == Self.keeps }.compactMap(\.plan.storedData)
        for data in StoredData.allCases { #expect(said.contains(data), "\(data)") }
    }

    // MARK: - In the wizard

    /// Birch, running, and the plan of a release that keeps its data.
    private static func planned(_ plan: PlanDocument, beside: [InstanceListing] = []) -> InstallFlow {
        var flow = InstallFlow.listing([R.instance("birch", .running)] + beside)
        #expect(flow.handle(.release("birch")) == .plan(keeps, name: "birch"))
        flow.reply(.plan(plan))
        return flow
    }

    /// Birch, whose plan is blocked because its storage holds data, once the
    /// look that follows has found it as it was.
    private static func blocked(beside: [InstanceListing] = []) -> InstallFlow {
        var flow = planned(R.plan(keeps, "birch", digest: "blocked", blocks: [R.failure(.bucketHoldsData)]), beside: beside)
        #expect(flow.isLooking && flow.foundData == .byThePlan, "what the plan says does not wait for the look")
        flow.reply(.listing(InstallListing(instances: [R.instance("birch", .running)] + beside)))
        return flow
    }

    /// Birch, whose data nobody could count, and whose release was refused
    /// for it as it ran. Its next plan is not here yet.
    private static func refused(_ status: Instance.Status = .running) -> InstallFlow {
        var flow = planned(R.plan(keeps, "birch", stored: .notCounted(.readerFailed)))
        #expect(flow.foundData == nil && flow.handle(.deleteData) == nil, "nobody has found any yet")
        flow.retypedName = "birch"
        #expect(flow.handle(.confirm) == .confirm(keeps, name: "birch", digest: "digest-1"))
        #expect(flow.fails(.bucketHoldsData, held: [R.instance("birch", status)]) == .plan(keeps, name: "birch"))
        return flow
    }

    @Test("a release that its plan found data for is planned a second time only once the operator goes on, and only that plan is agreed to, with the name typed anew")
    func byThePlan() {
        var flow = Self.blocked()
        #expect(flow.foundData == .byThePlan && !flow.wasRefusedForData)
        // It is blocked: no name typed makes it one to agree to.
        flow.retypedName = "birch"
        #expect(!flow.isPlanOpen && !flow.canConfirm && flow.handle(.confirm) == nil && flow.handle(.goAhead) == nil)

        #expect(flow.handle(.deleteData) == .plan(Self.deletes, name: "birch"))
        #expect(flow.screen == .release && flow.plan == nil && flow.retypedName.isEmpty && flow.foundData == nil, "the name is not typed again")
        #expect(flow.handle(.confirm) == nil && flow.running == .plan(Self.deletes, name: "birch"), "there is nothing to agree to yet")
        // Nor is a name typed before the plan is there one typed for it.
        flow.retypedName = "birch"
        flow.reply(.plan(R.plan(Self.deletes, "birch", digest: "digest-2", stored: .holdsData)))
        #expect(flow.retypedName.isEmpty && flow.isPlanOpen && !flow.canConfirm && flow.handle(.confirm) == nil, "a name typed before it was taken for this one")
        #expect(flow.foundData == nil && flow.handle(.deleteData) == nil)
        flow.retypedName = "birch"
        #expect(flow.handle(.confirm) == .confirm(Self.deletes, name: "birch", digest: "digest-2"))
        flow.reply(.released(R.released("birch")))
        #expect(flow.screen == .removed(Self.deletes))
    }

    @Test("a release refused for data as it ran may go on to delete it, whether or not it had begun: where the next plan counts it, and where it cannot", arguments: [
        Instance.Status.running, .deleting,
    ])
    func byTheRun(_ status: Instance.Status) {
        let looking = Self.refused(status)
        #expect(looking.failure?.kind == .bucketHoldsData && looking.wasRefusedForData && looking.standing?.isBeingReleased == (status == .deleting))
        #expect(looking.foundData == nil, "its next plan is not here yet")
        for (plan, found) in [
            (R.plan(Self.keeps, "birch", digest: "digest-2", blocks: [R.failure(.bucketHoldsData)]), FoundData.byThePlan),
            (R.plan(Self.keeps, "birch", digest: "digest-2", stored: .notCounted(.readerFailed)), .byTheRun),
        ] {
            var flow = looking
            flow.reply(.plan(plan))
            #expect(flow.foundData == found && flow.wasRefusedForData && flow.failure?.kind == .bucketHoldsData && flow.retypedName.isEmpty)
            #expect(flow.handle(.deleteData) == .plan(Self.deletes, name: "birch"))
            #expect(flow.failure == nil && flow.plan == nil && flow.retypedName.isEmpty)
            flow.reply(.plan(R.plan(Self.deletes, "birch", digest: "digest-3", stored: .notCounted(.readerFailed))))
            #expect(!flow.canConfirm)
            flow.retypedName = "birch"
            #expect(flow.handle(.confirm) == .confirm(Self.deletes, name: "birch", digest: "digest-3"))
        }
        // One that nobody can count may be tried once more as it was: the
        // operator may have taken the data out meanwhile. While it runs there
        // is nothing to ask for.
        var again = looking
        again.reply(.plan(R.plan(Self.keeps, "birch", digest: "digest-2", stored: .notCounted(.readerFailed))))
        again.retypedName = "birch"
        #expect(again.handle(.confirm) == .confirm(Self.keeps, name: "birch", digest: "digest-2"))
        #expect(again.foundData == nil && again.handle(.deleteData) == nil)
    }

    @Test("a release refused for data whose next plan never came is planned again before anything may delete the data")
    func noNextPlan() {
        var flow = Self.planned(R.plan(Self.keeps, "birch", stored: .notCounted(.readerFailed)))
        flow.retypedName = "birch"
        _ = flow.handle(.confirm)
        // What this Mac holds could not be read, so nothing planned it again:
        // the plan still here is the one from before the refusal.
        #expect(flow.fails(.bucketHoldsData, held: nil) == nil)
        #expect(flow.wasRefusedForData && flow.foundData == nil && flow.handle(.deleteData) == nil)
        #expect(flow.handle(.tryAgain) == .plan(Self.keeps, name: "birch"))
        flow.reply(.plan(R.plan(Self.keeps, "birch", digest: "digest-2", stored: .notCounted(.readerFailed))))
        #expect(flow.foundData == .byTheRun)
    }

    @Test("nothing else that goes wrong with a release lets one be asked for that deletes the data", arguments: InstallFailure.Kind.allCases.filter { $0 != .bucketHoldsData && $0 != .planChanged })
    func anotherFailure(_ kind: InstallFailure.Kind) {
        var flow = Self.planned(R.plan(Self.keeps, "birch", stored: .notCounted(.readerFailed)))
        flow.retypedName = "birch"
        _ = flow.handle(.confirm)
        #expect(flow.fails(kind, held: [R.instance("birch", .deleting)]) == .plan(Self.keeps, name: "birch"))
        flow.reply(.plan(R.plan(Self.keeps, "birch", stored: .notCounted(.readerFailed))))
        #expect(!flow.wasRefusedForData && flow.foundData == nil && flow.handle(.deleteData) == nil)
    }

    @Test("leaving the screen, turning to another FarCast, or a plan that counts and finds nothing ends what was found")
    func ends() {
        let uncounted = R.plan(Self.keeps, "birch", stored: .notCounted(.readerFailed))
        func isAsked(_ flow: InstallFlow) -> Bool {
            var flow = flow
            return flow.handle(.deleteData) != nil
        }
        var found = Self.refused()
        found.reply(.plan(uncounted))
        #expect(isAsked(found))

        for way in [InstallAction.back, .home] {
            var left = found
            #expect(left.handle(way) == .listing && !isAsked(left))
            left.reply(.listing(InstallListing(instances: [R.instance("birch", .running), R.instance("cedar", .running)])))
            #expect(!isAsked(left))
            _ = left.handle(.release("birch"))
            left.reply(.plan(uncounted))
            #expect(!left.wasRefusedForData && !isAsked(left), "\(way)")
        }

        var turned = InstallFlow.listing([R.instance("birch", .running), R.instance("cedar", .running)])
        _ = turned.handle(.release("birch"))
        turned.reply(.plan(uncounted))
        turned.retypedName = "birch"
        _ = turned.handle(.confirm)
        turned.fails(.bucketHoldsData, held: [R.instance("birch", .running), R.instance("cedar", .running)])
        turned.reply(.plan(uncounted))
        #expect(isAsked(turned))
        #expect(turned.handle(.release("cedar")) == .plan(Self.keeps, name: "cedar"))
        turned.reply(.plan(R.plan(Self.keeps, "cedar", stored: .notCounted(.readerFailed))))
        #expect(!turned.wasRefusedForData && !isAsked(turned))

        // It never came to be an instance: its pending install is what there
        // is to remove.
        var entry = Self.planned(uncounted)
        entry.retypedName = "birch"
        _ = entry.handle(.confirm)
        #expect(entry.fails(.bucketHoldsData, pending: [R.pending("birch", .verified)]) == .plan(.abandon, name: "birch"))
        #expect(entry.screen == .abandon && !entry.wasRefusedForData && !isAsked(entry))

        for data in [StoredData.empty, .noBucket, .gone] {
            var counted = Self.refused()
            counted.reply(.plan(R.plan(Self.keeps, "birch", stored: data)))
            #expect(!counted.wasRefusedForData && !isAsked(counted), "\(data)")
            // And the next one that cannot count goes by nothing older.
            _ = counted.handle(.tryAgain)
            counted.reply(.plan(uncounted))
            #expect(!isAsked(counted), "\(data)")
        }
    }

    @Test("a second plan that finds nothing to delete is not shown: the release that keeps the data is planned in its place")
    func nothingLeft() {
        for data in [StoredData.empty, .noBucket, .gone] {
            var flow = Self.blocked()
            _ = flow.handle(.deleteData)
            #expect(flow.reply(.plan(R.plan(Self.deletes, "birch", digest: "digest-2", stored: data))) == .plan(Self.keeps, name: "birch"), "\(data)")
            #expect(flow.plan == nil)
            flow.retypedName = "birch"
            #expect(flow.handle(.confirm) == nil)
        }
    }

    @Test("another try at a release never deletes the data by itself, whatever became of the one that would have", arguments: [InstallFailure.Kind.timeout, .planChanged, .bucketHoldsData])
    func afterTheSecond(_ kind: InstallFailure.Kind) {
        // The second plan could not be made.
        var unread = Self.blocked()
        _ = unread.handle(.deleteData)
        #expect(unread.fails(kind, held: [R.instance("birch", .running)]) == nil)
        #expect(unread.foundData == nil && unread.handle(.deleteData) == nil && !unread.wasRefusedForData)
        #expect(unread.handle(.tryAgain) == .plan(Self.keeps, name: "birch"))
        // It was agreed to, and did not end well.
        var flow = Self.blocked()
        flow.answer(flow.handle(.deleteData))
        flow.retypedName = "birch"
        #expect(flow.handle(.confirm) == .confirm(Self.deletes, name: "birch", digest: "digest-1"))
        #expect(flow.fails(kind, held: [R.instance("birch", .deleting)]) == .plan(Self.keeps, name: "birch"))
        #expect(flow.retypedName.isEmpty && !flow.wasRefusedForData)
        // It is asked for again as the first time.
        flow.reply(.plan(R.plan(Self.keeps, "birch", blocks: [R.failure(.bucketHoldsData)])))
        #expect(flow.foundData == .byThePlan && flow.handle(.deleteData) == .plan(Self.deletes, name: "birch"))
    }

    @Test("no other screen takes it, and neither does a release whose plan is not here")
    func notAskedFor() {
        var flows = [
            InstallFlow.listing([R.instance("birch", .running)]), .basics(), .google(), .checking(), .cost(), .creating(), .halfWay(), .abandon(), .releasing(),
        ]
        var waiting = InstallFlow.listing([R.instance("birch", .running)])
        _ = waiting.handle(.release("birch"))
        flows.append(waiting)
        waiting.reply(.failed(R.failure(.bucketHoldsData)))
        flows.append(waiting)
        for var flow in flows {
            let before = flow
            #expect(flow.foundData == nil && flow.handle(.deleteData) == nil && flow == before, "\(flow.screen)")
        }
    }

    /// Two thousand sittings of 40 presses and answers each, at a release:
    /// what was found is kept here a second time, apart from the flow.
    @Test("no order of presses and answers asks for the deletion before farcast found data in this sitting, or agrees to it without the name typed for its own plan")
    func anyOrder() {
        let anywhere: [InstallAction] = [
            .release("birch"), .release("cedar"), .deleteData, .confirm, .goAhead, .tryAgain, .remove("birch"), .back, .home, .look,
        ]
        // Most presses are those a release's plan offers.
        let actions = anywhere + Array(repeating: [.deleteData, .confirm], count: 8).flatMap(\.self)
        let held = InstallListing(instances: [R.instance("birch", .running), R.instance("cedar", .deleting)])
        var asked = (byThePlan: 0, byTheRun: 0), agreed = 0
        for seed in 0..<2_000 {
            var random = InstallFlowTests.Seeded(state: UInt64(seed))
            var flow = InstallFlow.listing(held.instances)
            var unanswered: [InstallCommand] = []
            // The instance whose release that keeps the data was refused for
            // it since the operator came to its screen.
            var refused: String?
            var typed = false
            for _ in 0..<40 {
                let before = flow, run: InstallCommand?
                if !unanswered.isEmpty, Int.random(in: 0..<3, using: &random) > 0 {
                    let command = unanswered.removeFirst()
                    let answer: InstallReply = switch command {
                    case .listing: .listing(held)
                    case .confirm(let command, let name, _) where command.isRelease:
                        [InstallReply.failed(R.failure(.bucketHoldsData)), .failed(R.failure(.timeout)), .failed(R.failure(.planChanged)), .released(R.released(name))]
                            .randomElement(using: &random) ?? .verified
                    default: InstallFlowTests.anyAnswer(command, &random)
                    }
                    run = flow.receive(answer, to: command)
                    // One like it may have been let go of, and was answered first.
                    let isHeard = before.running == command && flow.running != before.running
                    if isHeard, case .confirm(Self.keeps, let name, _) = command, case .failed(let failure) = answer, failure.kind == .bucketHoldsData { refused = name }
                    if isHeard, case .plan(let plan) = answer, [.empty, .noBucket, .gone].contains(plan.storedData) { refused = nil }
                } else {
                    let action = actions.randomElement(using: &random) ?? .look
                    run = flow.handle(action)
                    if case .plan(Self.deletes, let name) = run {
                        #expect(action == .deleteData && before.screen == .release && before.name == name)
                        if before.plan?.command == Self.keeps, before.plan?.instance == name, before.plan?.blocks.contains(where: { $0.kind == .bucketHoldsData }) == true {
                            asked.byThePlan += 1
                        } else if refused == name, before.plan?.command == Self.keeps, case .notCounted? = before.plan?.storedData, before.plan?.isConfirmable == true {
                            asked.byTheRun += 1
                        } else {
                            Issue.record("the deletion was asked for, and nobody had found data: \(String(describing: before.plan))")
                        }
                    }
                }
                if let run {
                    unanswered.append(run)
                    if case .plan = run { typed = false; #expect(flow.retypedName.isEmpty) }
                    if case .confirm(Self.deletes, let name, let digest) = run {
                        #expect(typed && before.plan?.command == Self.deletes && before.plan?.instance == name && before.plan?.digest == digest)
                        #expect(![.empty, .noBucket, .gone].contains(before.plan?.storedData))
                        agreed += 1
                    }
                }
                if flow.screen != .release || flow.name != before.name { refused = nil }
                // Typed whenever there is a field for it or not, a plan still
                // being made included: it counts for the plan it was typed over.
                if flow.screen == .release, Int.random(in: 0..<4, using: &random) > 0 {
                    flow.retypedName = flow.name ?? ""
                    typed = flow.plan != nil
                }
            }
        }
        #expect(asked.byThePlan > 200 && asked.byTheRun > 40 && agreed > 60, "the sittings hardly come there: \(asked), \(agreed)")
    }
}
