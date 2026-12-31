/// A way the setup can end in Cloud Shell other than complete, as the
/// operator sees it there: FarCast cannot read Cloud Shell, so the guide
/// lists each by the words the block prints and says what to do (§4 S4).
///
/// One case for each cause the block tells apart, in the order it works in.
/// What each quotes is held to farcast's own blocks (CloudShellWordsTests),
/// which also fails when the block learns a cause that is not here.
public enum BlockTrouble: Sendable, Equatable, Hashable, CaseIterable, Identifiable {
    /// It waits for the operator to press Authorize, or stopped for it.
    case notAuthorized

    // The new project.
    case projectShutDown
    case projectPolicy
    /// Most likely this very project, still being made, or made while Cloud
    /// Shell was signed in with another account of the operator's.
    case projectIDTaken
    case projectLimit
    /// Google's own terms, which a new account accepts once in the console.
    /// It is said of the project, or of a service the setup turns on.
    case termsNotAccepted
    case projectIDRefused
    case projectNotAllowed
    /// Its create failed for no reason the block knows, and may still go on.
    case projectNotSeen

    // What it is billed to.
    case billingNotRead
    case billingAccountsNotRead
    case billingAccountsNotUnderstood
    case noBillingAccount
    case billingLinkPolicy
    case billingLinkLimit
    case billingLinkNotAllowed
    case billingLinkNotSeen
    case billingNotEnabled

    // The setup itself, whatever its line begins with.
    case policy
    case billing
    case noPolicy
    /// An ID of the setup's own was used before.
    case usedID
    /// The setup's pool, or one of its providers, was deleted before.
    case deletedPool
    case numberNotRead
    /// It stopped half way, or says anything else.
    case other

    public var id: Self { self }

    /// Where the setup is when it ends this way.
    public enum Stage: Sendable, Equatable, CaseIterable {
        case start, project, billing, setup
    }

    public var stage: Stage {
        switch self {
        case .notAuthorized: .start
        case .projectShutDown, .projectPolicy, .projectIDTaken, .projectLimit, .termsNotAccepted, .projectIDRefused, .projectNotAllowed, .projectNotSeen: .project
        case .billingNotRead, .billingAccountsNotRead, .billingAccountsNotUnderstood, .noBillingAccount,
             .billingLinkPolicy, .billingLinkLimit, .billingLinkNotAllowed, .billingLinkNotSeen, .billingNotEnabled: .billing
        case .policy, .billing, .noPolicy, .usedID, .deletedPool, .numberNotRead, .other: .setup
        }
    }

    /// What the block prints of it, and of nothing else: how its line begins
    /// where that says it, and the words in it that do where any of the
    /// setup's steps can end so. Nil for what has no words of its own.
    public var quote: String? {
        switch self {
        case .notAuthorized: "does not let Cloud Shell act for this account"
        case .projectShutDown: "project: shut down"
        case .projectPolicy: "project: refused by policy: "
        case .projectIDTaken: "project: refused; the ID is taken"
        case .projectLimit: "project: refused; this account has as many projects as Google allows it"
        case .termsNotAccepted: "the terms of Google Cloud are not accepted yet"
        case .projectIDRefused: "project: refused; Google does not accept this ID"
        case .projectNotAllowed: "project: refused; this account may not make a project"
        case .projectNotSeen: "project: its create failed"
        case .billingNotRead: "billing: not read"
        case .billingAccountsNotRead: "billing accounts: not read"
        case .billingAccountsNotUnderstood: "billing accounts: the list was not understood"
        case .noBillingAccount: "billing accounts: no open one that this account can see"
        case .billingLinkPolicy: "billing link: refused by policy: "
        case .billingLinkLimit: "billing link: refused; that billing account holds as many projects as Google allows it"
        case .billingLinkNotAllowed: "billing link: refused; most likely this account may not use that billing account"
        case .billingLinkNotSeen: "billing link: not seen as made"
        case .billingNotEnabled: "billing: linked, but not seen as enabled"
        case .policy: "refused by policy: "
        case .billing: "the message names billing"
        case .noPolicy: "refused; the message names no policy"
        case .usedID: "the ID may be a deleted one"
        case .deletedPool: "DELETED. Google keeps a deleted"
        case .numberNotRead: "project number: not read"
        case .other: nil
        }
    }

    /// What the wizard offers for it.
    public enum Remedy: Sendable, Equatable, CaseIterable {
        /// The same setup, pasted once more: it keeps what exists.
        case pasteAgain
        /// The provider's billing page first, then the same setup again.
        case fixBilling
        /// The provider's console first, for what only its own page takes,
        /// then the same setup again.
        case seeConsole
        /// Somebody else has to allow it first, and then the same setup
        /// again; or start over with a project there is.
        case askFirst
        /// Remove this install and what its setup made, then start afresh.
        case startOver
    }

    public var remedy: Remedy {
        switch self {
        case .notAuthorized, .projectIDTaken, .projectNotSeen, .billingNotRead, .billingAccountsNotRead,
             .billingLinkNotAllowed, .billingLinkNotSeen, .noPolicy, .numberNotRead, .other: .pasteAgain
        case .noBillingAccount, .billingLinkLimit, .billingNotEnabled, .billing: .fixBilling
        case .projectShutDown, .termsNotAccepted: .seeConsole
        case .projectPolicy, .projectLimit, .projectNotAllowed, .billingLinkPolicy: .askFirst
        case .projectIDRefused, .billingAccountsNotUnderstood, .policy, .usedID, .deletedPool: .startOver
        }
    }

    /// Those that can happen on this install: a project the operator already
    /// had is neither made nor linked.
    public static func possible(_ origin: ProjectOrigin) -> [BlockTrouble] {
        allCases.filter { origin == .setup || $0.stage == .start || $0.stage == .setup }
    }
}
