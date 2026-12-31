import Testing
@testable import FarSightCore

/// What is pasted into the wizard's box, read before anything runs
/// (docs/design/install-wizard-design.md §4 S5): the line however a terminal
/// broke it, and a refusal that names a field and never a value. The rule is
/// farcast's, which SetupAnswerTests holds to Go's cases.
@Suite("The pasted line")
struct PastedLineTests {
    typealias R = InstallReplies

    static let want = R.want("birch")
    static let line = R.line("birch")
    static let breaks = ["\n", "\r\n", "\n    ", " \r\n\t", "\n\n"]

    static func read(_ text: String) -> PastedLine { PastedLine.read(text, want: want) }

    static func refused(_ field: SetupLineField, _ reason: SetupLineReason) -> PastedLine {
        .refused(SetupLineError(line: .setup, field: field, reason: reason))
    }

    /// `text` cut every `width` characters, as a window's edge cuts it.
    static func wrapped(_ text: String, _ width: Int, _ join: String) -> String {
        var rows: [Substring] = []
        var rest = text[...]
        while !rest.isEmpty {
            rows.append(rest.prefix(width))
            rest = rest.dropFirst(width)
        }
        return rows.joined(separator: join)
    }

    @Test("the line as it was printed, with or without white space around it")
    func whole() {
        for text in [Self.line, Self.line + "\n", " \t\(Self.line)\r\n\r\n"] { #expect(Self.read(text) == .whole(Self.line)) }
        #expect(Self.read(Self.line).line == Self.line)
    }

    @Test("a break at any one place after the tag is put together again")
    func brokenAnywhere() {
        for join in Self.breaks {
            #expect(Self.read("s" + join + Self.line.dropFirst()) == Self.refused(.line, .shape), "farcast does not join a tag that is broken")
        }
        for at in 2..<Self.line.count {
            for join in Self.breaks {
                let text = Self.line.prefix(at) + join + Self.line.dropFirst(at)
                #expect(Self.read(String(text)) == .joined(Self.line), "broken at \(at)")
            }
        }
    }

    @Test("a line pasted beside what the box held takes its place, and the rest of a broken line does not")
    func secondPaste() {
        let line = Self.line
        for old in [R.line("cedar"), "123456789012", "the setup's whole text\n", line] {
            for text in [old + line, line + old, old + "\n" + line] { #expect(Self.read(PastedLine.inBox(text, after: old)) == .whole(line), "\(old)") }
        }
        let (start, rest) = (String(line.prefix(57)), String(line.dropFirst(57)))
        #expect(PastedLine.inBox(start + rest, after: start) == line)
        #expect(PastedLine.inBox(line, after: "") == line)
        // Typed a letter at a time, or shortened, it is what it is.
        #expect(PastedLine.inBox("s1 s", after: "s1 ") == "s1 s")
        #expect(PastedLine.inBox("s1", after: "s1 ") == "s1")
    }

    @Test("a window of any width, a very narrow one included", arguments: [2, 7, 20, 40, 57, 80, 132])
    func window(_ width: Int) {
        for join in Self.breaks { #expect(Self.read(Self.wrapped(Self.line, width, join)) == .joined(Self.line)) }
    }

    @Test("what farcast is given is a line it takes, whatever was pasted, and only this install's")
    func whatFarcastIsGiven() throws {
        for number in ["1", String(repeating: "9", count: 20)] {
            let line = R.line("birch", number: number)
            let given = try #require(Self.read(Self.wrapped(line, 57, "\n")).line)
            #expect(try SetupLines.checkSetupLine(given, want: Self.want).number == number)
        }
        // Without the pool: the fields it lacks stay absent.
        var want = Self.want
        (want.pool, want.readerProvider, want.writerProvider) = ("", "", "")
        let line = "s1 \(want.project) 123 - - - \(want.readerAccount) \(want.writerAccount) \(want.nodeAccount)"
        #expect(PastedLine.read(line, want: want) == .whole(line))
        #expect(PastedLine.read(Self.wrapped(line, 33, "\n"), want: want) == .joined(line))
    }

    @Test("another install's line is refused by its field, whole or broken")
    func another() {
        let other = R.line("cedar")
        #expect(Self.read(other) == Self.refused(.project, .mismatch))
        // Broken where a space was it still has its nine words, and so its
        // fields. Broken anywhere else, farcast counts ten and names none.
        let spaces = Set(other.enumerated().filter { $0.element == " " }.map(\.offset))
        for at in 2..<other.count {
            let isAtSpace = spaces.contains(at) || spaces.contains(at - 1)
            #expect(
                Self.read(other.prefix(at) + "\n" + other.dropFirst(at)) == (isAtSpace ? Self.refused(.project, .mismatch) : Self.refused(.fields, .count)),
                "broken at \(at)"
            )
        }
        // An earlier install in the same project.
        let earlier = other.replacing("made-up-cedar", with: Self.want.project)
        #expect(Self.read(earlier) == Self.refused(.pool, .mismatch))
        #expect(Self.read(Self.wrapped(earlier, 57, "\n")) == Self.refused(.fields, .count))
        // A project whose ID goes on where this one's ends.
        let longer = R.line("birch").replacing(Self.want.project, with: Self.want.project + "7")
        #expect(Self.read(longer) == Self.refused(.project, .mismatch))
    }

    @Test("a line cut off, or missing a field, is never taken, at any place")
    func cutOff() {
        for count in 1..<Self.line.count {
            let part = String(Self.line.prefix(count))
            #expect(Self.read(part).line == nil, "\(count) characters")
            #expect(Self.read(Self.wrapped(part, 57, "\n")).line == nil, "\(count) characters, broken")
        }
        #expect(Self.read(Self.wrapped(String(Self.line.dropLast(5)), 57, "\n")) == Self.refused(.fields, .count))
        for gone in 0..<9 {
            var fields = Self.line.split(separator: " ")
            fields.remove(at: gone)
            for join in [" ", "\n"] { #expect(Self.read(fields.joined(separator: join)).line == nil, "field \(gone)") }
        }
    }

    @Test("a line pasted twice is not guessed at")
    func doubled() {
        for join in ["", " ", "\n"] { #expect(Self.read(Self.line + join + Self.line).line == nil) }
        #expect(Self.read(Self.line + "\n" + Self.line) == Self.refused(.fields, .count))
    }

    @Test("a number alone is known for what it is")
    func bareNumber() {
        for text in ["123456789012", " 123456789012\n"] { #expect(Self.read(text) == .bareNumber) }
        #expect(Self.read("123456789012").line == nil)
        #expect(Self.read(String(repeating: "1", count: 21)) == Self.refused(.tag, .shape))
    }

    @Test("digits and spaces that only look like the line's are refused", arguments: [
        ("123", "\u{FF11}\u{FF12}\u{FF13}"), ("123", "\u{0661}\u{0662}\u{0663}"), ("s1", "\u{0455}1"), ("made", "ma\u{200B}de"),
    ])
    func lookAlikes(_ real: String, _ fake: String) {
        let text = R.line("birch", number: "123").replacing(real, with: fake, maxReplacements: 1)
        for pasted in [text, Self.wrapped(text, 57, "\n")] { #expect(Self.read(pasted) == Self.refused(.line, .shape)) }
        #expect(Self.read("\u{0661}\u{0662}\u{0663}") == Self.refused(.line, .shape))
    }

    @Test("white space of any kind is white space, as it is to farcast", arguments: ["\u{00A0}", "\u{0085}", "\u{2028}", "\u{3000}", "\t"])
    func otherSpaces(_ space: String) {
        #expect(Self.read(Self.line.replacing(" ", with: space)) == .joined(Self.line))
        #expect(Self.read(space + Self.line + space) == .whole(Self.line))
        #expect(Self.read(space) == .empty)
    }

    @Test("nothing, and far too much")
    func extremes() {
        for text in ["", " ", "\r\n\t "] { #expect(Self.read(text) == .empty) }
        // More than 4 KiB is more than farcast reads, whatever it holds.
        for text in [
            String(repeating: "x", count: 200_000), String(repeating: Self.line + "\n", count: 500), String(repeating: "\n", count: 200_000) + Self.line,
        ] { #expect(Self.read(text) == Self.refused(.line, .shape)) }
        #expect(Self.read(String(repeating: "\n", count: SetupLines.maxAnswerBytes - Self.line.utf8.count) + Self.line) == .whole(Self.line))
    }

    @Test("a refusal says nothing that was pasted")
    func quotesNothing() {
        let secrets = R.line("cedar").split(separator: " ").dropFirst().map(String.init)
        for text in [R.line("cedar"), Self.wrapped(R.line("cedar"), 57, "\n"), String(R.line("cedar").dropLast(9))] {
            let said = String(reflecting: Self.read(text))
            for secret in secrets { #expect(!said.contains(secret)) }
        }
    }

    @Test("a line to wait for that is none refuses every paste")
    func badWant() {
        #expect(PastedLine.read(Self.line, want: SetupLines.SetupLine()) == Self.refused(.line, .mismatch))
    }
}
