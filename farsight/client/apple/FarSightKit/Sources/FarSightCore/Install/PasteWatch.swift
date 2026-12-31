/// The pasteboard, as far as FarCast uses it. What is on it cannot be asked
/// for here: a paste is the operator's own act, and the system hands its text
/// to the box it is pasted into. (A plain `Pasteboard` is a type of the
/// Mac's own, and the two names would collide wherever AppKit is imported.)
@MainActor
public protocol TextPasteboard {
    /// How often its contents have changed, by any app. Reading the count
    /// reads no contents.
    var changeCount: Int { get }
    /// Puts `text` in place of whatever is there, for this device only, so
    /// that Universal Clipboard does not carry it to another.
    func write(_ text: String)
    /// Takes away whatever is there.
    func clear()
}

/// Whether the pasteboard still holds what the operator last pasted into the
/// wizard: the line that Cloud Shell printed, which a browser put there and
/// not this app. Once that line has been verified it has done its work, and
/// the pasteboard is cleared of it (docs/design/install-wizard-design.md §6).
///
/// Anything copied since then is somebody's, and stays. The change count is
/// all there is to go by, and it is looked at twice: in a paste that the app
/// handles itself, by its paste button or its Paste command, and when the
/// verification has succeeded. It is never looked at while somebody types.
public struct PasteWatch: Sendable, Equatable {
    /// The change count at that paste; nil when there is none to clear up.
    private var count: Int?

    public init() {}

    /// The app handled a paste, with the pasteboard at `count`.
    public mutating func pasted(count: Int) {
        self.count = count
    }

    /// The box no longer holds what was pasted into it: it was emptied, or
    /// the wizard turned to another install. A later verification says
    /// nothing about that paste, so its text is left where it is.
    public mutating func forget() {
        count = nil
    }

    /// A verification succeeded, with the pasteboard at `count`: whether the
    /// pasteboard is to be cleared. Yes, once, and only where nothing has
    /// changed it since the paste.
    public mutating func checked(count: Int) -> Bool {
        defer { self.count = nil }
        return self.count == count
    }
}

extension PasteWatch {
    /// `pasted(count:)`, with the pasteboard's own count.
    @MainActor
    public mutating func pasted(on pasteboard: any TextPasteboard) {
        pasted(count: pasteboard.changeCount)
    }

    /// `checked(count:)`, and the clearing it calls for. With no paste to
    /// clear up the pasteboard is not looked at. A failed verification does
    /// not come here: its line is still to be corrected.
    @MainActor
    public mutating func checked(on pasteboard: any TextPasteboard) {
        guard count != nil, checked(count: pasteboard.changeCount) else { return }
        pasteboard.clear()
    }
}
