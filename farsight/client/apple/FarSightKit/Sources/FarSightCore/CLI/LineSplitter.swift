import Foundation

/// Cuts a child's output into lines as it arrives. A chunk may end anywhere,
/// inside a line or inside a character, so bytes are kept until their line
/// is whole and only then read as text.
///
/// A line longer than `limit` bytes is cut there and the rest of it dropped,
/// so output with no newline in it is never held whole. Bytes that are no
/// UTF-8 read as U+FFFD.
public struct LineSplitter: Sendable, Equatable {
    public let limit: Int
    /// The line at hand, up to `limit`.
    private var line = Data()

    public init(limit: Int) {
        self.limit = max(limit, 0)
    }

    /// Every line `chunk` ends, without its newline; an empty line is one.
    public mutating func append(_ chunk: Data) -> [String] {
        var lines: [String] = []
        var rest = chunk[...]
        while let newline = rest.firstIndex(of: UInt8(ascii: "\n")) {
            keep(rest[..<newline])
            lines.append(String(decoding: line, as: UTF8.self))
            line.removeAll(keepingCapacity: true)
            rest = rest[rest.index(after: newline)...]
        }
        keep(rest)
        return lines
    }

    /// What came after the last newline, once the output has ended; nil when
    /// nothing did.
    public mutating func end() -> String? {
        guard !line.isEmpty else { return nil }
        defer { line = Data() }
        return String(decoding: line, as: UTF8.self)
    }

    private mutating func keep(_ bytes: Data) {
        line.append(bytes.prefix(limit - line.count))
    }
}
