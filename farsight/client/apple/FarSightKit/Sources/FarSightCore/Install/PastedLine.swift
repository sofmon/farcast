/// What the operator pasted into S5's box, read here before anything runs,
/// against the line this install waits for. farcast's own check is the one
/// that counts; this one says at once what is wrong, by the field and never
/// by a value.
///
/// A terminal wraps the setup's line when it is copied, so a broken one is
/// put together again, by farcast's own rule (`SetupLines.answer`): what is
/// taken here farcast takes, and what farcast would refuse is refused here.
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

    /// The paste as farcast would read it. Two things are told apart that
    /// farcast has no word for: a box with nothing in it, and the project's
    /// number alone.
    public static func read(_ text: String, want: SetupLines.SetupLine) -> PastedLine {
        let held = SetupLines.trimmed(text)
        if held.isEmpty { return .empty }
        if SetupLines.matches(.number, held) { return .bareNumber }
        do throws(SetupLineFailure) {
            let line = try SetupLines.answer(text, want: want).line
            return SetupLines.same(line, held) ? .whole(line) : .joined(line)
        } catch {
            return .refused(refusal(error))
        }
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
