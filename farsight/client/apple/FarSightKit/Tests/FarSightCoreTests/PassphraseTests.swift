import Synchronization
import Testing
@testable import FarSightCore

/// The one secret a run can need: what farcast would refuse is refused
/// before a run, and no text the app could show or log holds it.
@Suite("The passphrase of a copy of the storage keys")
struct PassphraseTests {
    @Test("it is counted as farcast counts, in Unicode scalars, and not as Swift does")
    func counted() throws {
        #expect(throws: Passphrase.Refusal.tooShort) { try Passphrase("") }
        #expect(throws: Passphrase.Refusal.tooShort) { try Passphrase(String(repeating: "a", count: 11)) }
        _ = try Passphrase(String(repeating: "a", count: 12))
        // Six letters with an accent of their own are twelve scalars, and
        // six characters to Swift.
        let accents = String(repeating: "e\u{301}", count: 6)
        #expect(accents.count == 6)
        _ = try Passphrase(accents)
        // And twelve that take four bytes each are twelve.
        _ = try Passphrase(String(repeating: "\u{1F511}", count: 12))
        #expect(throws: Passphrase.Refusal.tooShort) { try Passphrase(String(repeating: "\u{1F511}", count: 11)) }
    }

    @Test("a line's end behind it is dropped, as farcast drops it, and is not counted")
    func lineEnd() throws {
        #expect(throws: Passphrase.Refusal.tooShort) { try Passphrase(String(repeating: "a", count: 11) + "\r\n") }
        for end in ["\n", "\r\n", "\n\n"] {
            #expect(try Passphrase("twelve chars" + end).withBytes(\.self) == Array("twelve chars".utf8))
        }
        #expect(try Passphrase("two\nlines and more").withBytes(\.self) == Array("two\nlines and more".utf8))
    }

    @Test("what farcast would not read whole is refused, by its bytes")
    func tooLong() throws {
        _ = try Passphrase(String(repeating: "a", count: 4096))
        #expect(throws: Passphrase.Refusal.tooLong) { try Passphrase(String(repeating: "a", count: 4097)) }
        #expect(throws: Passphrase.Refusal.tooLong) { try Passphrase(String(repeating: "\u{E9}", count: 2049)) }
    }

    @Test("no description, no mirror and no dump of it, or of what holds it, shows it")
    func neverShown() throws {
        let secret = "correct horse battery", passphrase = try Passphrase(secret)
        var dumped = ""
        dump(passphrase, to: &dumped)
        let boxed: [Any] = [passphrase, [passphrase], Optional(passphrase) as Any, (passphrase, 1), ["key": passphrase]]
        var shown = [dumped, "\(passphrase)", String(describing: passphrase), String(reflecting: passphrase), passphrase.description, passphrase.debugDescription]
        for box in boxed {
            var text = ""
            dump(box, to: &text)
            shown += [text, "\(box)", String(reflecting: box)]
        }
        for text in shown { #expect(!text.contains("horse"), "\(text)") }
        #expect(Mirror(reflecting: passphrase).children.isEmpty)
        #expect(!(passphrase as Any is any Equatable), "two can be compared, and one guessed")
    }

    @Test("a run is given a passphrase beside its command, and none where it asks for none")
    func besideTheCommand() async throws {
        let farcast = Asked()
        _ = await farcast.run(.listing) { _ in }
        #expect(farcast.secrets.withLock { $0 } == [false])
        _ = await farcast.run(.offer, secret: try Passphrase("correct horse battery")) { _ in }
        #expect(farcast.secrets.withLock { $0 } == [false, true])
    }

    /// Keeps no more than whether each run was given one.
    private final class Asked: InstallRunner {
        let secrets = Mutex<[Bool]>([])

        func run(_ command: InstallCommand, secret: Passphrase?, progress: @escaping @Sendable (InstallProgress) -> Void) async -> InstallReply {
            secrets.withLock { $0.append(secret != nil) }
            return .verified
        }
    }
}
