import Foundation

/// What a run was handed that no message may say again: the digest it
/// confirms, what the line of a setup holds, and the passphrase of a copy of
/// the storage keys. farcast quotes one of them in its most usual refusal of
/// a confirm, which names the digest it was given and the one its plan has
/// now; a crash or a usage error may quote any.
///
/// Such a word, and any digest, gets a mark in its place, and the rest of the
/// sentence stays: it says what to do next. Where a part of a word may be left
/// beside the marks, and wherever the passphrase stands, nothing of the
/// message is shown.
struct CLIWithheld: Sendable {
    /// Each one's letters and digits, in small letters and as bytes: a word is
    /// looked for however it is written. The longest is first, since one word
    /// may be the beginning of another, whose end would be left beside the mark.
    private var words: [[UInt8]] = []
    /// The texts that take the whole message with them.
    private var whole: [String] = []
    /// Every four and every five characters in a row of a word.
    private var parts: Set<UInt64> = []

    private static let name = Array("sha256:".utf8)
    private static let mark = "(not shown)"
    private static let nothing = "farcast's own words repeat what it was handed, so they are not shown"

    init(_ command: CLICommand, line: String? = nil, secret: Passphrase? = nil) {
        if case .confirm(_, let digest) = command { withhold(String(digest.drop { $0 != ":" }.dropFirst())) }
        // The line's drawn IDs and its project's number. A project's ID with a
        // hyphen is one that the operator chose, and may be any plain words:
        // no ID that is drawn has one.
        for word in (line ?? "").split(whereSeparator: \.isWhitespace).map(String.init) {
            let isLong = word.count >= 20 && !(word.contains("-") && SetupLines.matches(.project, word))
            if isLong || (word.count >= 6 && word.allSatisfy(\.isNumber)) { withhold(word) }
        }
        // Without the blanks at its ends, which a message is trimmed of.
        if let secret { whole.append(secret.withBytes { String(decoding: $0, as: UTF8.self) }.trimmingCharacters(in: .whitespacesAndNewlines)) }
        whole.removeAll(where: \.isEmpty)
    }

    private mutating func withhold(_ word: String) {
        let bytes = Self.folded(word.utf8)
        // One with anything else in it is no word that farcast draws, and may
        // be written with an escape: that is not told apart here.
        if bytes.count == word.utf8.count, !bytes.isEmpty { words.append(bytes) } else { whole.append(word) }
        words.sort { $0.count > $1.count }
        parts.formUnion(Self.runs(of: 4, in: bytes) + Self.runs(of: 5, in: bytes))
    }

    /// `text` with a mark for each word and each digest in it, or other words
    /// in its place.
    func from(_ text: String) -> String {
        guard !whole.contains(where: text.contains) else { return Self.nothing }
        let said = Array(text.utf8)
        var pieces: [ArraySlice<UInt8>] = [], start = 0, at = 0
        while at < said.count {
            let end = withheld(from: at, in: said)
            guard end > at else {
                at += 1
                continue
            }
            pieces.append(said[start..<at])
            (start, at) = (end, end)
        }
        pieces.append(said[start...])
        guard !pieces.contains(where: holdsPart) else { return Self.nothing }
        return pieces.map { String(decoding: $0, as: UTF8.self) }.joined(separator: Self.mark)
    }

    /// Where a word or a digest that begins at `at` ends; `at` where none does.
    /// A digest is told by its name, however short it was cut, or by its
    /// length: 32 hex characters are half of one.
    private func withheld(from at: Int, in said: [UInt8]) -> Int {
        let rest = said[at...]
        if Self.begins(rest, with: Self.name) {
            let hex = rest.dropFirst(Self.name.count).prefix(while: Self.isHex)
            if !hex.isEmpty { return hex.endIndex }
        }
        if let word = words.first(where: { Self.begins(rest, with: $0) }) { return at + word.count }
        guard at == 0 || Self.small(said[at - 1]) == nil else { return at }
        let hex = rest.prefix(while: Self.isHex)
        return hex.count >= 32 && (rest.dropFirst(hex.count).first.flatMap(Self.small) == nil) ? hex.endIndex : at
    }

    /// Whether `piece`, which has no whole word in it, may have a part of one:
    /// five of its letters and digits in a row, whatever stands between them;
    /// four that stand alone; or fewer where the text says that it is cut.
    /// Fewer than that elsewhere are not told from any other text.
    private func holdsPart(_ piece: ArraySlice<UInt8>) -> Bool {
        guard !parts.isEmpty else { return false }
        if Self.runs(of: 5, in: Self.folded(piece)).contains(where: parts.contains) { return true }
        return piece.split { Self.small($0) == nil }.contains { token in
            guard token.count < 4 else { return token.count == 4 && !parts.isDisjoint(with: Self.runs(of: 4, in: Self.folded(token))) }
            let part = Self.folded(token)
            return Self.isCut(piece[token.endIndex...].prefix(3)) && words.contains { $0.starts(with: part) }
                || Self.isCut(piece[..<token.startIndex].suffix(3)) && words.contains { $0.suffix(part.count).elementsEqual(part) }
        }
    }

    /// Whether the three bytes beside a token are an ellipsis, or dots that
    /// stand for one.
    private static func isCut(_ beside: ArraySlice<UInt8>) -> Bool { beside.elementsEqual("…".utf8) || beside.elementsEqual("...".utf8) }

    // MARK: - Letters and digits

    /// `byte` as a small letter or a digit of ASCII; nil for any other.
    private static func small(_ byte: UInt8) -> UInt8? {
        switch byte {
        case UInt8(ascii: "0")...UInt8(ascii: "9"), UInt8(ascii: "a")...UInt8(ascii: "z"): byte
        case UInt8(ascii: "A")...UInt8(ascii: "Z"): byte + 32
        default: nil
        }
    }

    private static func isHex(_ byte: UInt8) -> Bool { small(byte).map { $0 <= UInt8(ascii: "f") } ?? false }

    private static func folded(_ bytes: some Sequence<UInt8>) -> [UInt8] { bytes.compactMap(small) }

    private static func begins(_ rest: ArraySlice<UInt8>, with word: [UInt8]) -> Bool {
        rest.count >= word.count && zip(rest, word).allSatisfy { small($0) ?? $0 == $1 }
    }

    /// Every `length` of `bytes` in a row, each as one number.
    private static func runs(of length: Int, in bytes: [UInt8]) -> [UInt64] {
        guard bytes.count >= length else { return [] }
        return (0...(bytes.count - length)).map { at in bytes[at..<(at + length)].reduce(0) { $0 << 8 | UInt64($1) } }
    }
}
