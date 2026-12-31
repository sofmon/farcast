import Foundation
import Testing
@testable import FarSightCore

/// A pasteboard that keeps what the app did to it, and that any app may write
/// to, as the system's.
@MainActor
final class FakePasteboard: TextPasteboard {
    private var count = 7
    private(set) var text: String?
    /// How often the count was asked for.
    private(set) var looks = 0
    private(set) var clears = 0

    var changeCount: Int {
        looks += 1
        return count
    }

    func write(_ text: String) {
        count += 1
        self.text = text
    }

    func clear() {
        count += 1
        clears += 1
        text = nil
    }

    /// The operator copies `text` in another app.
    func copied(_ text: String) {
        count += 1
        self.text = text
    }
}

/// When the wizard clears the pasteboard, and what it may open
/// (docs/design/install-wizard-design.md §4 S4 and S5, §6).
@Suite("The pasteboard and the browser")
@MainActor
struct PasteWatchTests {
    // MARK: - Clearing up after a paste

    @Test("the line that was pasted is cleared once it is verified: the browser put it there, and not the app")
    func clearsThePaste() {
        let board = FakePasteboard()
        var watch = PasteWatch()
        board.copied("the line")
        watch.pasted(on: board)
        #expect(board.text == "the line" && board.clears == 0, "a paste clears nothing")
        watch.checked(on: board)
        #expect(board.text == nil && board.clears == 1)
    }

    @Test("what was copied after the paste stays, by whichever app it was", arguments: [true, false])
    func keepsWhatCameAfter(_ isTheAppsOwn: Bool) {
        let board = FakePasteboard()
        var watch = PasteWatch()
        board.copied("the line")
        watch.pasted(on: board)
        if isTheAppsOwn { board.write("a command") } else { board.copied("the same line") }
        let left = board.text
        watch.checked(on: board)
        #expect(board.text == left && board.clears == 0)
        // Nor does the next verification clear it: that paste is over.
        watch.checked(on: board)
        #expect(board.text == left && board.clears == 0)
    }

    @Test("what the app itself wrote is not cleared, for it pasted nothing")
    func keepsItsOwn() {
        let board = FakePasteboard()
        var watch = PasteWatch()
        board.write("the setup")
        watch.checked(on: board)
        #expect(board.text == "the setup" && board.clears == 0)
    }

    @Test("with no paste of its own the pasteboard is not even looked at, and each paste is looked at once")
    func looks() {
        let board = FakePasteboard()
        var watch = PasteWatch()
        watch.checked(on: board)
        #expect(board.looks == 0, "a line gone on with, or typed, is no paste")
        board.copied("a wrong line")
        watch.pasted(on: board)
        #expect(board.looks == 1)
        // The box was emptied, or the wizard turned to another install.
        watch.forget()
        watch.checked(on: board)
        #expect(board.looks == 1 && board.text == "a wrong line")
    }

    @Test("a second paste takes the first one's place, and one verification clears once")
    func secondPaste() {
        let board = FakePasteboard()
        var watch = PasteWatch()
        board.copied("another install's line")
        watch.pasted(on: board)
        board.copied("this install's line")
        watch.pasted(on: board)
        watch.checked(on: board)
        #expect(board.text == nil && board.clears == 1)
        board.copied("something else")
        watch.checked(on: board)
        #expect(board.text == "something else" && board.clears == 1)
    }

    @Test("the rule itself, by the counts alone")
    func counts() {
        var watch = PasteWatch()
        func clears(at count: Int) -> Bool { watch.checked(count: count) }
        #expect(!clears(at: 0), "no paste, whatever the count")
        watch.pasted(count: 3)
        #expect(!clears(at: 4))
        #expect(!clears(at: 3), "asked once for each paste")
        watch.pasted(count: 3)
        #expect(clears(at: 3))
        #expect(watch == PasteWatch())
        // A pasteboard whose count began again, as after a new login.
        watch.pasted(count: 900)
        #expect(!clears(at: 2))
    }

    // MARK: - The addresses

    /// Keeps the addresses that it was handed.
    final class FakeOpener: AddressOpener {
        var opened: [ConsoleAddress] = []
        var isTaken = true

        func open(_ address: ConsoleAddress) -> Bool {
            opened.append(address)
            return isTaken
        }
    }

    @Test("three fixed addresses can be opened and no other, with nothing of an install in any of them")
    func addresses() throws {
        #expect(ConsoleAddress.allCases.map(\.rawValue) == [
            "https://shell.cloud.google.com/?show=terminal",
            "https://console.cloud.google.com/billing",
            "https://console.cloud.google.com/cloud-resource-manager",
        ])
        for address in ConsoleAddress.allCases {
            let parts = try #require(URLComponents(string: address.rawValue))
            #expect(parts.scheme == "https" && parts.host?.hasSuffix(".cloud.google.com") == true, "\(address)")
            #expect(parts.user == nil && parts.password == nil && parts.port == nil && parts.fragment == nil, "\(address)")
            // What the live opener makes of it is the address, letter by letter.
            #expect(URL(string: address.rawValue)?.absoluteString == address.rawValue)
        }
        // What a provider or a paste says is no address to open.
        for other in [
            "https://shell.cloud.google.com/", "https://shell.cloud.google.com/?ephemeral=true&show=terminal",
            "https://console.cloud.google.com/billing?project=made-up-birch", "file:///etc/hosts", "",
        ] { #expect(ConsoleAddress(rawValue: other) == nil, "\(other)") }

        let opener = FakeOpener(), taken: any AddressOpener = opener
        #expect(ConsoleAddress.allCases.allSatisfy { taken.open($0) })
        #expect(opener.opened == ConsoleAddress.allCases)
        opener.isTaken = false
        #expect(!taken.open(.billing), "an address that the system did not take is told apart")
    }
}
