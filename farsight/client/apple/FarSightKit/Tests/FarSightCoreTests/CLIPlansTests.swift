import Testing
@testable import FarSightCore

/// What the operator remembers of farcast's plans (`CLIPlans`): which digest
/// may be confirmed, and when a release that deletes data may be planned.
@Suite("The plans that may be confirmed")
struct CLIPlansTests {
    typealias R = InstallReplies
    static let keeps = PlanCommand.release(deletesData: false), deletes = PlanCommand.release(deletesData: true)

    private static let names = CLINamesTests.names(["birch", "ash"], [R.pending("elm", .verified)])

    /// Why `digest` is not taken; nil where it is, and is spent by it.
    private static func spend(_ plans: inout CLIPlans, _ digest: String, _ command: PlanCommand, _ name: String = "birch") -> InstallFailure.Kind? {
        do throws(InstallFailure) {
            try plans.spend(digest, of: command, name)
            return nil
        } catch { return error.kind }
    }

    private static func begin(_ plans: inout CLIPlans, _ command: PlanCommand, _ name: String = "birch") -> InstallFailure.Kind? {
        do throws(InstallFailure) {
            try plans.begin(command, name)
            return nil
        } catch { return error.kind }
    }

    /// Birch planned: `command` is asked for, and comes back as `plan`.
    private static func planned(_ command: PlanCommand, _ digest: String = "one", blocks: [InstallFailure] = [], stored: StoredData? = nil) -> CLIPlans {
        var plans = CLIPlans()
        ask(&plans, command, digest, blocks: blocks, stored: stored)
        return plans
    }

    private static func ask(_ plans: inout CLIPlans, _ command: PlanCommand, _ digest: String = "one", blocks: [InstallFailure] = [], stored: StoredData? = nil) {
        #expect(begin(&plans, command) == nil)
        plans.take(R.plan(command, "birch", digest: digest, stored: stored, blocks: blocks))
    }

    // MARK: - The digest

    @Test("a plan is confirmed by its own digest, command, options and name, and once", arguments: [PlanCommand.install, .abandon, keeps])
    func once(_ command: PlanCommand) {
        for other in PlanCommand.allCases where other != command {
            var plans = Self.planned(command)
            #expect(Self.spend(&plans, "one", other) == .planChanged, "\(other)")
            #expect(Self.spend(&plans, "one", command) == nil, "a try at another plan took it")
        }
        var plans = Self.planned(command)
        #expect(Self.spend(&plans, "two", command) == .planChanged)
        #expect(Self.spend(&plans, "one", command, "ash") == .planChanged)
        #expect(Self.spend(&plans, "one", command) == nil)
        #expect(Self.spend(&plans, "one", command) == .planChanged, "it was spent")
        var none = CLIPlans()
        #expect(Self.spend(&none, "one", command) == .planChanged)
    }

    @Test("a newer plan of the command takes the older one's place as it is asked for, whatever comes of it", arguments: [PlanCommand.install, .abandon, keeps])
    func newest(_ command: PlanCommand) {
        var asked = Self.planned(command)
        #expect(Self.begin(&asked, command) == nil)
        #expect(Self.spend(&asked, "one", command) == .planChanged, "it did not come back")
        var again = Self.planned(command)
        Self.ask(&again, command, "two")
        #expect(Self.spend(&again, "one", command) == .planChanged)
        #expect(Self.spend(&again, "two", command) == nil)
        var blocked = Self.planned(command)
        Self.ask(&blocked, command, "two", blocks: [R.failure(.forbidden)])
        for digest in ["one", "two"] { #expect(Self.spend(&blocked, digest, command) == .planChanged, "\(digest)") }
    }

    @Test("a confirm spends every plan of its instance, and none of another's")
    func ofTheName() {
        var plans = Self.planned(.install)
        Self.ask(&plans, .abandon, "two")
        #expect(Self.begin(&plans, .install, "ash") == nil)
        plans.take(R.plan(.install, "ash", digest: "three"))
        #expect(Self.spend(&plans, "one", .install) == nil)
        #expect(Self.spend(&plans, "two", .abandon) == .planChanged)
        #expect(Self.spend(&plans, "three", .install, "ash") == nil)
    }

    @Test("a plan is gone with what it is about, by what its line may name")
    func gone() {
        for (command, names, isKept) in [
            (PlanCommand.install, Self.names, true), (Self.keeps, Self.names, true),
            (.install, CLINamesTests.names(["ash"]), false), (Self.keeps, CLINamesTests.names(["ash"]), false),
            // An install that is only pending is not released.
            (.install, CLINamesTests.names([], [R.pending("birch", .verified)]), true), (Self.keeps, CLINamesTests.names([], [R.pending("birch", .verified)]), false),
        ] {
            var plans = Self.planned(command)
            plans.hold(to: names)
            #expect(Self.spend(&plans, "one", command) == (isKept ? nil : .planChanged), "\(command)")
        }
        var plans = Self.planned(.install)
        plans.clear()
        #expect(Self.spend(&plans, "one", .install) == .planChanged)
    }

    // MARK: - The stored data

    @Test("a release that deletes the data is planned only where the one rule for it finds some", arguments: FoundDataTests.rows)
    func found(_ row: FoundDataTests.Row) throws {
        guard row.plan.command == Self.keeps else { return }
        for wasRefused in [false, true] {
            var plans = CLIPlans()
            if wasRefused {
                #expect(Self.begin(&plans, Self.keeps) == nil)
                plans.refuse(Self.keeps, "birch", .bucketHoldsData)
            }
            #expect(Self.begin(&plans, Self.deletes) == .usage, "nothing was planned since")
            #expect(Self.begin(&plans, Self.keeps) == nil)
            #expect(Self.begin(&plans, Self.deletes) == .usage, "the plan is not back")
            plans.take(row.plan)
            let found = wasRefused ? row.found.refused : row.found.before
            #expect(Self.begin(&plans, Self.deletes) == (found == nil ? .usage : nil))
        }
    }

    /// Birch, whose storage holds data by its plan.
    private static let holdsData = planned(keeps, "keeps", blocks: [R.failure(.bucketHoldsData)])

    @Test("its own plan is what is confirmed, and is judged anew after any confirm")
    func deletesOnce() {
        var plans = Self.holdsData
        Self.ask(&plans, Self.deletes, "deletes", stored: .holdsData)
        #expect(Self.spend(&plans, "deletes", Self.keeps) == .planChanged)
        #expect(Self.spend(&plans, "deletes", Self.deletes) == nil)
        plans.refuse(Self.deletes, "birch", .internal)
        #expect(Self.begin(&plans, Self.deletes) == .usage, "it is planned without the data first")
        // Nor while that is under way, whatever the one before it found.
        var asked = Self.holdsData
        #expect(Self.begin(&asked, Self.keeps) == nil)
        #expect(Self.begin(&asked, Self.deletes) == .usage)
        // A release that keeps the data is the newer word, and takes this back.
        var back = Self.holdsData
        Self.ask(&back, Self.deletes, "deletes", stored: .holdsData)
        Self.ask(&back, Self.keeps, "keeps", blocks: [R.failure(.bucketHoldsData)])
        #expect(Self.spend(&back, "deletes", Self.deletes) == .planChanged)
    }

    @Test("what was found ends with a turn to another instance, with one that is gone, and with a plan that finds none")
    func over() {
        var other = Self.holdsData
        other.turn(to: "ash")
        other.turn(to: "birch")
        #expect(Self.begin(&other, Self.deletes) == .usage)
        var same = Self.holdsData
        same.turn(to: "birch")
        #expect(Self.begin(&same, Self.deletes) == nil)
        var gone = Self.holdsData
        gone.hold(to: CLINamesTests.names(["ash"]))
        #expect(Self.begin(&gone, Self.deletes) == .usage)
        // Its own plan finds none now: there is nothing it could delete, so
        // it is not one to agree to, and not one to ask for again.
        var empty = Self.holdsData
        Self.ask(&empty, Self.deletes, "deletes", stored: .empty)
        #expect(Self.spend(&empty, "deletes", Self.deletes) == .planChanged)
        #expect(Self.begin(&empty, Self.deletes) == .usage)
        // Nor does an earlier refusal outlive a count that found none.
        var counted = CLIPlans()
        #expect(Self.begin(&counted, Self.keeps) == nil)
        counted.refuse(Self.keeps, "birch", .bucketHoldsData)
        Self.ask(&counted, Self.keeps, "one", stored: .empty)
        Self.ask(&counted, Self.keeps, "two", stored: .notCounted(.readerFailed))
        #expect(Self.begin(&counted, Self.deletes) == .usage)
    }

    @Test("only a release that keeps the data, refused because there is some, counts as a refusal for it")
    func refusals() {
        for (command, kind) in [(Self.keeps, InstallFailure.Kind.internal), (.abandon, .bucketHoldsData), (Self.deletes, .bucketHoldsData)] {
            var plans = CLIPlans()
            plans.refuse(command, "birch", kind)
            Self.ask(&plans, Self.keeps, stored: .notCounted(.readerFailed))
            #expect(Self.begin(&plans, Self.deletes) == .usage, "\(command) \(kind)")
        }
    }
}
