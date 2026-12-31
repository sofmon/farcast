/// The passphrase a copy of the storage keys is locked with, on its way to
/// farcast. It is a type of its own, and stands beside a command and never in
/// one, because the flow keeps its commands and compares them. No description
/// of it and no mirror shows what it holds, and two of them cannot be
/// compared.
public struct Passphrase: Sendable {
    /// farcast's own floor, counted as farcast counts: in Unicode scalars,
    /// where Swift's `count` would take two for one.
    public static let leastCharacters = 12
    /// All that farcast reads of one, in bytes of UTF-8.
    public static let mostBytes = 4096

    public enum Refusal: Error, Sendable, Equatable { case tooShort, tooLong }

    private let text: String

    /// Refuses what farcast would refuse, before a run of it is begun.
    public init(_ typed: String) throws(Refusal) {
        // farcast drops the line's end it finds behind one, so none is
        // counted here either.
        var scalars = typed.unicodeScalars[...]
        while let last = scalars.last, last == "\n" || last == "\r" { scalars.removeLast() }
        guard scalars.count >= Self.leastCharacters else { throw .tooShort }
        text = String(String.UnicodeScalarView(scalars))
        guard text.utf8.count <= Self.mostBytes else { throw .tooLong }
    }

    /// Hands out the bytes for as long as `use` runs, for the one place that
    /// writes them to farcast.
    public func withBytes<Result>(_ use: ([UInt8]) throws -> Result) rethrows -> Result { try use(Array(text.utf8)) }
}

extension Passphrase: CustomStringConvertible, CustomDebugStringConvertible, CustomReflectable {
    public var description: String { "a passphrase" }
    public var debugDescription: String { description }
    public var customMirror: Mirror { Mirror(self, children: []) }
}
