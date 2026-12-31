/// A text that takes a setup out of Google, or what farcast printed in its
/// place, where the app has the one copy there is: no run of farcast prints it
/// again, since the removal that printed it has also removed what it is made
/// from.
///
/// It names accounts and a project, so no description of it, and no mirror,
/// shows it.
public struct OnlyCopy: Sendable, Equatable, CustomStringConvertible, CustomDebugStringConvertible, CustomReflectable {
    /// Nil where not even the app has read it yet.
    public let text: String?
    /// farcast prints it as the removal under way ends, to this app alone.
    public let isComing: Bool
    /// Nobody could read it, so what is in it is not known, nor whether
    /// farcast prints it again: what is said of it may claim neither.
    public let isUnread: Bool
    /// No page shows it now, so nobody can copy it: another farcast is at work
    /// on the install, and may need what the text takes away.
    public let isKeptBack: Bool

    public init(_ text: String?, isComing: Bool = false, isUnread: Bool = false, isKeptBack: Bool = false) {
        self.text = text
        self.isComing = isComing
        self.isUnread = isUnread
        self.isKeptBack = isKeptBack
    }

    public var description: String { "a text that is nowhere else (not shown)" }
    public var debugDescription: String { description }
    public var customMirror: Mirror { Mirror(self, children: []) }
}

extension InstallFlow {
    /// An erasing of a pending install began and did not end well: farcast may
    /// have lost the teardown with the rest, and the page may hold the only
    /// copy. Not where a plan that may still be agreed to has a text of its
    /// own, which its removal prints again; one made once the IDs were gone
    /// has none. Another farcast at work on it does not end that: the text is
    /// no less the only copy while the page keeps it back.
    public var isTeardownLastCopy: Bool {
        guard screen == .abandon, !isRemovalRunning, case .block = lastTeardown else { return false }
        return !(canConfirm && isPlanWithText)
    }

    /// The plan, before its yes and while it is carried out, has the text that
    /// farcast prints as it ends.
    private var isPlanWithText: Bool { if case .block = plan?.teardown { true } else { false } }

    /// What a removal printed that nobody could read, for the page of that
    /// removal to offer: from the moment it came, whatever the look after it
    /// finds, and not only once the removal is known to be done. The text that
    /// takes the setup out may be in it, and leaving the page loses it.
    ///
    /// Nil where the page has that text to paste, and once a listing shows a
    /// FarCast that no release has begun to delete: then that run removed
    /// nothing, and the next one prints the text.
    public var offeredAnswer: UnreadAnswer? {
        switch screen {
        case .abandon, .removed: if case .block = teardown { return nil }
        case .release: if let standing, standing.record != nil, !standing.isBeingReleased { return nil }
        default: return nil
        }
        return unreadAnswer
    }

    /// The text that would be lost with this app now, until the operator says
    /// that it has run; nil where there is none, or where another run of
    /// farcast prints it again:
    ///
    /// | | |
    /// |---|---|
    /// | a pending install, before its removal is agreed to | `install --abandon --plan` prints it again |
    /// | a removal under way that will print one | nowhere else, once it ends |
    /// | a pending install whose removal stopped half way | perhaps nowhere else |
    /// | the same, planned again or under way again with no text in the plan | perhaps nowhere else: farcast prints none |
    /// | the same, while another farcast is at work on it | perhaps nowhere else, and the page shows it once that one is done |
    /// | a release that stopped, its record still here | `release` again prints it |
    /// | a removal whose answer nobody could read | perhaps nowhere else, whatever its page |
    /// | a removal that is done | nowhere else |
    public var onlyCopy: OnlyCopy? {
        if isRemovalRunning {
            switch lastTeardown {
            case .hashOnly: return OnlyCopy(nil, isComing: true)
            case .block(let text, _) where !teardownSeen: return OnlyCopy(text, isComing: isPlanWithText)
            case .block, .idsGone, .neverShown, .notRecorded, nil: break
            }
        } else if case .block(let text, _) = lastTeardown, !teardownSeen {
            if case .removed = screen { return OnlyCopy(text) }
            if isTeardownLastCopy { return OnlyCopy(text, isKeptBack: isAnotherAtWork) }
        }
        return offeredAnswer.map { OnlyCopy($0.text, isUnread: true) }
    }

    private var isRemovalRunning: Bool {
        if case .confirm(let command, _, _) = running { command != .install } else { false }
    }
}
