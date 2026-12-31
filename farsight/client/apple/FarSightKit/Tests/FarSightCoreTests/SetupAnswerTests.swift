import Foundation
import Testing
@testable import FarSightCore

/// What `SetupLines.answer` makes of a paste, held to farcast's own reader of
/// its stdin: every case of Go's vector (`coordinates/joined.json`), and the
/// cases of Go's tests of the join (cli/m3b14walk_line_test.go,
/// cli/installverify_test.go). The bound of four pieces is not among them: it
/// is the terminal prompt's, which waits for each piece, and a paste comes
/// whole.
@Suite("The setup line, however a terminal broke it")
struct SetupAnswerTests {
    typealias R = InstallReplies

    struct File: Decodable {
        let joined: [Entry]
    }

    struct Entry: Decodable {
        let name: String
        let text: String
        let want: [String: String]
        let bareNumber: Bool
        let verifiedNumber: String?
        let number: String?
        let refused: SetupLinesTests.Refusal?

        enum CodingKeys: String, CodingKey {
            case name, text, want, number, refused
            case bareNumber = "bare_number"
            case verifiedNumber = "verified_number"
        }
    }

    /// A line an install waits for, what it is held to, and whether that
    /// install takes the number alone.
    struct Route: Sendable, CustomTestStringConvertible {
        let testDescription: String
        let want: SetupLines.SetupLine
        let line: String
        let takesBareNumber: Bool
    }

    static let number = "123456789012"
    static let want = R.want("birch")
    static let line = R.line("birch", number: number)
    static let other = R.line("cedar", number: number)

    /// Go's two routes: the certificate route, and the one whose line names
    /// no pool and gives `-` for it and for both providers.
    static let routes: [Route] = {
        var bare = want
        (bare.pool, bare.readerProvider, bare.writerProvider) = ("", "", "")
        return [
            Route(testDescription: "certificate", want: want, line: line, takesBareNumber: true),
            Route(
                testDescription: "google_made_key", want: bare,
                line: "s1 \(bare.project) \(number) - - - \(bare.readerAccount) \(bare.writerAccount) \(bare.nodeAccount)", takesBareNumber: false
            ),
        ]
    }()

    static func refused(_ field: SetupLineField, _ reason: SetupLineReason) -> SetupLineFailure {
        .line(SetupLineError(line: .setup, field: field, reason: reason))
    }

    /// What `text` comes to: "line|number", or the refusal.
    static func read(
        _ text: String, _ want: SetupLines.SetupLine = want, verified: String = "", takesBareNumber: Bool = false
    ) -> Result<String, SetupLineFailure> {
        do throws(SetupLineFailure) {
            let answer = try SetupLines.answer(text, want: want, verified: verified, takesBareNumber: takesBareNumber)
            return .success("\(answer.line)|\(answer.number)")
        } catch {
            return .failure(error)
        }
    }

    static let taken = Result<String, SetupLineFailure>.success("\(line)|\(number)")

    /// `line` cut every `width` characters, each piece ended by `end`, as
    /// Go's `broken` cuts it.
    static func broken(_ line: String, _ width: Int, _ end: String) -> String {
        var out = "", rest = line[...]
        while rest.count > width {
            out += rest.prefix(width) + end
            rest = rest.dropFirst(width)
        }
        return out + rest + end
    }

    // MARK: - Go's vector

    @Test("every case of Go's vector, 40 of them, gives Go's number or Go's refusal")
    func vector() throws {
        let file = try JSONDecoder().decode(File.self, from: try Vectors.data("coordinates/joined.json"))
        #expect(file.joined.count == 40)
        #expect(Set(file.joined.map(\.name)).count == 40)
        for entry in file.joined {
            let want = SetupLinesTests.setup(entry.want)
            do throws(SetupLineFailure) {
                let answer = try SetupLines.answer(entry.text, want: want, verified: entry.verifiedNumber ?? "", takesBareNumber: entry.bareNumber)
                #expect(answer.number == entry.number, "\(entry.name)")
                #expect(entry.refused == nil, "\(entry.name) is taken, and Go refuses it")
                // What farcast is given is a line it takes as it stands.
                let given = Self.read(answer.line, want, verified: entry.verifiedNumber ?? "", takesBareNumber: entry.bareNumber)
                #expect(given == .success("\(answer.line)|\(answer.number)"), "\(entry.name)")
                if !entry.bareNumber { #expect(throws: Never.self, "\(entry.name)") { try SetupLines.checkSetupLine(answer.line, want: want) } }
            } catch .line(let error) {
                let codes = SetupLinesTests.Refusal(line: error.line.rawValue, field: error.field.rawValue, reason: error.reason.rawValue)
                #expect(codes == entry.refused, "\(entry.name)")
            } catch {
                Issue.record("\(entry.name): \(error)")
            }
        }
    }

    // MARK: - Broken by a terminal

    @Test("broken in two at every place after the tag, with what a terminal leaves at the break", arguments: routes)
    func brokenInTwo(_ route: Route) {
        let taken = Result<String, SetupLineFailure>.success("\(route.line)|\(Self.number)")
        for at in 2..<route.line.count {
            let (a, b) = (String(route.line.prefix(at)), String(route.line.dropFirst(at)))
            var variants = [a + "\n" + b + "\n", a + " \n" + b + "\n", a + "\n " + b + "\n", a + "   \r\n" + b + "  \r\n", a + "\r\n" + b + "\r\n"]
            // The space that the break fell on, dropped.
            if b.first == " " { variants.append(a + "\n" + b.dropFirst() + "\n") }
            for (i, text) in variants.enumerated() {
                #expect(Self.read(text, route.want, takesBareNumber: route.takesBareNumber) == taken, "broken at \(at), variant \(i)")
            }
        }
    }

    @Test("broken in three, and in more pieces than the terminal's prompt waits for")
    func brokenInMore() {
        for i in 2..<Self.line.count - 1 {
            for j in i + 1..<Self.line.count where (i + j) % 29 == 0 {
                let pieces = [Self.line.prefix(i), Self.line.prefix(j).dropFirst(i), Self.line.dropFirst(j)]
                #expect(Self.read(pieces.joined(separator: "\n")) == Self.taken, "broken at \(i) and \(j)")
            }
        }
        for cuts in [[2, 3, 4], [40, 90, 182], [100, 101, Self.line.count - 1], [3, 120, 121], [40, 90, 140, 182], Array(2..<Self.line.count)] {
            var pieces: [Substring] = [], start = 0
            for cut in cuts + [Self.line.count] {
                pieces.append(Self.line.prefix(cut).dropFirst(start))
                start = cut
            }
            #expect(Self.read(pieces.joined(separator: "\n")) == Self.taken, "\(pieces.count) pieces")
        }
    }

    @Test("at every width its tag fits in; and with a piece left out, or its last character, never", arguments: routes)
    func everyWidth(_ route: Route) {
        let taken = Result<String, SetupLineFailure>.success("\(route.line)|\(Self.number)")
        for width in 2...route.line.count {
            for end in ["\n", "\r\n", "  \n  "] {
                #expect(Self.read(Self.broken(route.line, width, end), route.want, takesBareNumber: route.takesBareNumber) == taken, "\(width)")
            }
            if width < route.line.count {
                let at = route.line.count / width / 2 * width
                let left = String(route.line.prefix(at) + route.line.dropFirst(at + width))
                // Where digits alone are left, they are the bare number that
                // the certificate route takes.
                if !SetupLines.matches(.number, left), case .success = Self.read(Self.broken(left, width, "\n"), route.want, takesBareNumber: route.takesBareNumber) {
                    Issue.record("broken at \(width) with a piece left out, is taken")
                }
            }
            if case .success = Self.read(Self.broken(String(route.line.dropLast()), width, "\n"), route.want, takesBareNumber: route.takesBareNumber) {
                Issue.record("broken at \(width) with its last character left out, is taken")
            }
        }
    }

    @Test("a row that a terminal padded, and tabs for spaces")
    func padded() {
        #expect(Self.read(Self.line.prefix(182) + String(repeating: " ", count: 18) + Self.line.dropFirst(182)) == Self.taken)
        #expect(Self.read(Self.line.replacing(" ", with: "\t", maxReplacements: 3)) == Self.taken)
    }

    // MARK: - What is not joined

    @Test("a digit moved from one field to the next is another line, not a broken one")
    func movedDigit() {
        // Another project, whose ID ends in this one's number's first digits,
        // and this install's own IDs after it: with no white space the two
        // lines are one text, so only the count of words tells them apart.
        let project = Self.want.project
        let moved = Self.line.replacing(" " + Self.number, with: Self.number.prefix(2) + " " + Self.number.dropFirst(2))
        #expect(moved.filter { $0 != " " } == Self.line.filter { $0 != " " })
        for text in [moved, moved + "\n", moved.replacing(" ", with: "\n"), moved.replacing(" ", with: "  ")] {
            #expect(Self.read(text) == .failure(Self.refused(.project, .mismatch)))
        }
        // The project's own last letters gone over to the number's side.
        let back = Self.line.replacing(project + " ", with: project.dropLast(2) + " " + project.suffix(2))
        #expect(Self.read(back.replacing(" ", with: "\n")) == .failure(Self.refused(.number, .shape)))
        // Fewer words than fields: a space of the line's is gone, and no
        // break takes one away without leaving white space in its place.
        #expect(Self.read(Self.line.replacing(project + " ", with: project)) == .failure(Self.refused(.fields, .count)))
    }

    @Test("a broken line's first piece with anything but its rest after it")
    func wrongRest() {
        let head = Self.line.prefix(182)
        // Another install's rest of the line, in the same pool.
        var sibling = Self.want
        sibling.nodeAccount = "naz" + String(repeating: "z", count: 27)
        let siblingLine = Self.line.replacing(Self.want.nodeAccount, with: sibling.nodeAccount)
        let rests: [(String, String)] = [
            ("another install's rest", String(siblingLine.dropFirst(182))), ("words", "this is not the rest of the line"), ("the whole line again", Self.line),
            ("the device coordinates tag", "c1 " + Self.line.dropFirst(3)),
        ]
        for (name, rest) in rests {
            #expect(Self.read(head + "\n" + rest) == .failure(Self.refused(.fields, .count)), "\(name)")
        }
        #expect(Self.read("s1 \(Self.want.project)\n" + String(repeating: "9", count: 21)) == .failure(Self.refused(.fields, .count)))
    }

    @Test("another install's line, broken or whole, is refused by the first field that farcast can name")
    func anotherInstalls() {
        // The same project, so that the pool is the first that differs.
        let other = Self.other.replacing(R.want("cedar").project, with: Self.want.project)
        let pool = Self.refused(.pool, .mismatch)
        #expect(Self.read(other) == .failure(pool))
        let at = 3 + Self.want.project.count + 1 + Self.number.count + 1
        #expect(Self.read(other.prefix(at) + "\n" + other.dropFirst(at)) == .failure(pool), "broken at the space before its pool")
        #expect(Self.read(other.prefix(150) + "\n" + other.dropFirst(150)) == .failure(Self.refused(.fields, .count)), "broken inside a field")
    }

    @Test("only a line that begins with the tag, as a word of its own, is joined")
    func beginsWithTheTag() {
        let rest = String(Self.line.dropFirst(3))
        let broken = String(rest.prefix(57)) + "\n" + String(rest.dropFirst(57))
        let notALine = Self.refused(.line, .shape), noFields = Self.refused(.fields, .count)
        let cases: [(String, SetupLineFailure)] = [
            ("s\n1 " + rest, notALine), ("s1" + broken, notALine), ("s12 " + broken, notALine), ("x s1 " + broken, notALine),
            ("d1 " + broken, notALine), ("d1 " + rest, Self.refused(.tag, .otherLine)),
            ("s1", noFields), ("s1\n\n \n\t\n", noFields),
        ]
        for (text, refusal) in cases {
            #expect(Self.read(text) == .failure(refusal), "\(text.prefix(8))")
        }
        // The tag and the break right after it.
        #expect(Self.read("s1\n" + rest) == Self.taken)
    }

    // MARK: - The number

    @Test("a number that is not the one verified is refused, whole, broken or alone")
    func verified() {
        let other = R.line("birch", number: "1" + Self.number)
        let mismatch = Result<String, SetupLineFailure>.failure(Self.refused(.number, .mismatch))
        for text in [Self.line, Self.broken(Self.line, 57, "\n")] { #expect(Self.read(text, verified: Self.number) == Self.taken) }
        for text in [other, Self.broken(other, 57, "\n")] { #expect(Self.read(text, verified: Self.number) == mismatch) }
        #expect(Self.read("1" + Self.number, verified: Self.number, takesBareNumber: true) == mismatch)
    }

    @Test("the number alone, where the install takes it and where it does not")
    func bareNumber() {
        for text in [Self.number, "  \(Self.number) \r\n"] {
            #expect(Self.read(text, takesBareNumber: true) == .success("\(Self.number)|\(Self.number)"))
            #expect(Self.read(text) == .failure(Self.refused(.fields, .count)))
        }
        #expect(Self.read("1234\n5678", takesBareNumber: true) == .failure(Self.refused(.line, .shape)), "a number is never joined")
        #expect(Self.read(String(repeating: "1", count: 21), takesBareNumber: true) == .failure(Self.refused(.tag, .shape)))
    }

    // MARK: - The edges

    @Test("exactly 4 KiB is read, and one byte more is refused")
    func mostBytes() {
        #expect(SetupLines.maxAnswerBytes == 4_096)
        let room = SetupLines.maxAnswerBytes - Self.line.utf8.count
        #expect(Self.read(Self.line + String(repeating: "\n", count: room)) == Self.taken)
        #expect(Self.read(Self.line + String(repeating: "\n", count: room + 1)) == .failure(Self.refused(.line, .shape)))
    }

    @Test("white space is Go's: Unicode's own list, of each scalar")
    func whiteSpace() {
        // unicode.IsSpace, from Go's documentation and its White_Space table.
        let ranges: [ClosedRange<UInt32>] = [
            0x09...0x0D, 0x20...0x20, 0x85...0x85, 0xA0...0xA0, 0x1680...0x1680, 0x2000...0x200A, 0x2028...0x2029, 0x202F...0x202F, 0x205F...0x205F,
            0x3000...0x3000,
        ]
        let go = Set(ranges.joined())
        var swift: Set<UInt32> = []
        for value in UInt32(0)...0x10FFFF {
            if let scalar = Unicode.Scalar(value), SetupLines.isSpace(scalar) { swift.insert(value) }
        }
        #expect(swift == go)
        #expect(SetupLines.trimmed("\r\n a\r\n\u{3000}b \r\n") == "a\r\n\u{3000}b")
        #expect(SetupLines.words("\r\n a\r\n\u{3000}b \r\n") == ["a", "b"])
        #expect(SetupLines.trimmed(" \r\n").isEmpty && SetupLines.words(" \r\n").isEmpty)
    }

    @Test("values to check a line against that are no line's own are the caller's fault, whatever was pasted")
    func badWant() {
        var numbered = Self.want
        numbered.number = Self.number
        var short = Self.want
        short.pool = "p"
        for want in [numbered, short, SetupLines.SetupLine()] {
            for text in [Self.line, Self.broken(Self.line, 57, "\n"), ""] { #expect(Self.read(text, want) == .failure(.input)) }
        }
    }
}
