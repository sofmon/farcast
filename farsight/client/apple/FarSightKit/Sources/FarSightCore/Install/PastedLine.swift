/// What the operator pasted into S5's box, read here before anything runs,
/// against the line this install waits for. farcast's own check is the one
/// that counts; this one says at once what is wrong, by the field and never
/// by a value.
///
/// A terminal wraps the setup's line when it is copied, so a broken one is
/// put together again. The join here is the wizard's own reading, whatever
/// the pieces; Go's cases are ported into `SetupLines` with the live app
/// (docs/backlog.md B152).
public enum PastedLine: Sendable, Equatable {
    case empty
    /// This install's line, as farcast takes it.
    case whole(String)
    /// This install's line, broken across lines, put together again.
    case joined(String)
    /// A project number alone: the console steps' answer, which the wizard
    /// does not take until those steps are walked (Q6).
    case bareNumber
    case refused(SetupLineError)

    /// What farcast is given: the line, when the paste holds it.
    public var line: String? {
        switch self {
        case .whole(let line), .joined(let line): line
        case .empty, .bareNumber, .refused: nil
        }
    }

    /// What the box holds when `old` became `text` in it. A line pasted
    /// before or after what was there is the one meant, and takes its place:
    /// the rest of a broken line never begins as a line does.
    public static func inBox(_ text: String, after old: String) -> String {
        guard !old.isEmpty else { return text }
        let added = text.hasPrefix(old) ? text.dropFirst(old.count) : text.hasSuffix(old) ? text.dropLast(old.count) : ""
        return added.drop(while: \.isWhitespace).hasPrefix(SetupLineKind.setup.tag + " ") ? String(added) : text
    }

    public static func read(_ text: String, want: SetupLines.SetupLine) -> PastedLine {
        let space: Set<UInt8> = [0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x20]
        let bytes = Array(text.utf8)
        guard let first = bytes.firstIndex(where: { !space.contains($0) }),
              let last = bytes.lastIndex(where: { !space.contains($0) })
        else { return .empty }
        let held = String(decoding: bytes[first...last], as: UTF8.self)
        if SetupLines.matches(.number, held) { return .bareNumber }
        do throws(SetupLineFailure) {
            _ = try SetupLines.checkSetupLine(held, want: want)
            return .whole(held)
        } catch .line(let error) {
            // It read as a line with a value of another install's: nothing
            // broke it, and joining it could move a digit between fields.
            if error.reason == .mismatch { return .refused(error) }
            let squeezed = held.utf8.filter { !space.contains($0) }
            switch rejoined(squeezed, want: want) {
            case .success(let line): return .joined(line)
            case .failure(let found):
                // A paste over more than one line is refused as no line at
                // all, whosever it is, so it is the walk that knows the field.
                let broken = held.utf8.contains { space.contains($0) && $0 != 0x20 }
                let plain = squeezed.allSatisfy { (0x21...0x7E).contains($0) }
                return .refused(broken && plain ? found : error)
            }
        } catch {
            return .refused(refusal(error))
        }
    }

    /// The paste with all its white space gone, walked along `want`: its own
    /// fields in their order, with a number where `want` has none. The line
    /// put together again, or the first field that is not this install's.
    private static func rejoined(_ squeezed: [UInt8], want: SetupLines.SetupLine) -> Result<String, SetupLineError> {
        func refused(_ field: SetupLineField, _ reason: SetupLineReason) -> Result<String, SetupLineError> {
            .failure(SetupLineError(line: .setup, field: field, reason: reason))
        }
        let digits = UInt8(ascii: "0")...UInt8(ascii: "9")
        let fields: [(SetupLineField, String)] = [
            (.tag, SetupLineKind.setup.tag), (.project, want.project), (.number, ""), (.pool, want.pool),
            (.readerProvider, want.readerProvider), (.writerProvider, want.writerProvider),
            (.readerAccount, want.readerAccount), (.writerAccount, want.writerAccount), (.nodeAccount, want.nodeAccount),
        ]
        var rest = squeezed[...]
        var line: [String] = []
        for (field, value) in fields {
            let piece: String
            if field == .number {
                // What follows the number starts with a letter, or is
                // absent, so it is every digit here.
                piece = String(decoding: rest.prefix(while: digits.contains), as: UTF8.self)
                guard SetupLines.matches(.number, piece) else { return refused(field, piece.isEmpty ? .absent : .shape) }
            } else {
                piece = value.isEmpty ? SetupLines.absentField : value
                guard rest.starts(with: piece.utf8) else {
                    // Nothing left but a field's own beginning: cut off there.
                    return refused(field, field == .tag ? .shape : piece.utf8.starts(with: rest) ? .absent : .mismatch)
                }
            }
            line.append(piece)
            rest = rest.dropFirst(piece.utf8.count)
        }
        return rest.isEmpty ? .success(line.joined(separator: " ")) : refused(.fields, .count)
    }

    private static func refusal(_ failure: SetupLineFailure) -> SetupLineError {
        switch failure {
        case .line(let error): error
        // The line farcast gave to wait for is itself no line: the paste is
        // refused as a whole, since no field of it can be named.
        case .input: SetupLineError(line: .setup, field: .line, reason: .mismatch)
        }
    }
}
