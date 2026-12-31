/// Where farcast found that an instance's storage holds data. This is the
/// whole rule for a release that deletes it (ADR 0021 decision 9): one is
/// planned in these two cases alone, for that instance and in that sitting,
/// and only once the operator chose to go on.
///
/// | The plan that keeps the data | Such a release was refused for data before | |
/// |---|---|---|
/// | is blocked because the storage holds some | either | `byThePlan` |
/// | could not count it | yes | `byTheRun` |
/// | could not count it | no | nothing was found |
/// | counted it and found none | either | nothing is there, and what was found before is over |
/// | is blocked by something else | either | it says nothing of the data |
public enum FoundData: Sendable, Equatable, CaseIterable {
    /// A release that keeps the data was planned, and blocked because the
    /// storage holds some.
    case byThePlan
    /// A release that keeps the data was agreed to and refused because the
    /// storage holds some, and the plan made after that could not count it.
    case byTheRun

    /// `wasRefused` is whether a release of the same instance that keeps the
    /// data was refused for it in this sitting.
    public init?(_ plan: PlanDocument, wasRefused: Bool) {
        guard plan.command == .release(deletesData: false) else { return nil }
        if plan.blocks.contains(where: { $0.kind == .bucketHoldsData }) {
            self = .byThePlan
            return
        }
        guard wasRefused, plan.blocks.isEmpty, case .notCounted? = plan.storedData else { return nil }
        self = .byTheRun
    }

    /// Whether `plan` counted the storage and there is nothing in it, or none
    /// to count: then what was found before is over.
    public static func isOver(by plan: PlanDocument) -> Bool {
        switch plan.storedData {
        case .noBucket, .empty, .gone: true
        case .holdsData, .notCounted, nil: false
        }
    }
}
