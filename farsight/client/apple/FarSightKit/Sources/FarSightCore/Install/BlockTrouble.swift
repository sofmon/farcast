/// A way the setup can end in Cloud Shell other than complete, as the
/// operator sees it there: FarCast cannot read Cloud Shell, so the guide
/// lists each by the words the block prints and says what to do (§4 S4).
public enum BlockTrouble: Sendable, Equatable, Hashable, CaseIterable, Identifiable {
    /// "Google does not let Cloud Shell act for this account yet. …", and,
    /// where nobody pressed Authorize, "Stopped: Google still does not …".
    case notAuthorized
    /// "… refused by policy: <names>".
    case policy
    /// "…; the message names billing", or no open billing account.
    case billing
    /// The new project was refused.
    case projectRefused
    /// The project was made, and linking the billing account was refused.
    case billingLinkRefused
    /// "… refused; the message names no policy".
    case noPolicy
    /// "…; the ID may be a deleted one".
    case usedID
    /// "project number: not read".
    case numberNotRead
    /// It stopped half way, or anything else.
    case other

    public var id: Self { self }

    /// What the wizard offers for it.
    public enum Remedy: Sendable, Equatable {
        /// The same setup, pasted once more: it keeps what exists.
        case pasteAgain
        /// The provider's billing page first, then the same setup again.
        case fixBilling
        /// Remove this install and what its setup made, then start afresh.
        case startOver
    }

    public var remedy: Remedy {
        switch self {
        case .billing: .fixBilling
        case .notAuthorized, .billingLinkRefused, .noPolicy, .numberNotRead, .other: .pasteAgain
        case .policy, .projectRefused, .usedID: .startOver
        }
    }

    /// Those that can happen on this install: a project the operator already
    /// had is neither made nor linked.
    public static func possible(_ origin: ProjectOrigin) -> [BlockTrouble] {
        allCases.filter { trouble in
            switch trouble {
            case .projectRefused, .billingLinkRefused: origin == .setup
            case .notAuthorized, .policy, .billing, .noPolicy, .usedID, .numberNotRead, .other: true
            }
        }
    }
}
