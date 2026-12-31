import FarSightCore
#if os(macOS)
import AppKit
#else
import UIKit
#endif

/// The system's pasteboard, the one place where FarCast writes to it. What it
/// writes stays on this device: it is never offered to Universal Clipboard.
/// On a Mac it is marked as transient as well, by the type that clipboard
/// managers look for. That is a request: an app that keeps a history of
/// copies may keep this one all the same.
public struct SystemPasteboard: TextPasteboard {
    #if os(macOS)
    private let board: NSPasteboard

    public init(_ board: NSPasteboard = .general) { self.board = board }
    #else
    private let board: UIPasteboard

    public init(_ board: UIPasteboard = .general) { self.board = board }
    #endif

    public var changeCount: Int { board.changeCount }

    #if os(macOS)
    /// Of the convention that apps share at nspasteboard.org: its contents
    /// are there for a moment, and are not to be recorded.
    static let transient = NSPasteboard.PasteboardType("org.nspasteboard.TransientType")

    public func write(_ text: String) {
        // The option holds until the pasteboard is cleared or prepared again,
        // so `clearContents` in its place would undo it.
        board.prepareForNewContents(with: .currentHostOnly)
        board.setString(text, forType: .string)
        board.setString("", forType: Self.transient)
    }

    public func clear() { board.clearContents() }
    #else
    public func write(_ text: String) {
        board.setObjects([text], localOnly: true, expirationDate: nil)
    }

    public func clear() { board.items = [] }
    #endif
}
