import Testing
@testable import FarSightUI
import FarSightCore
#if os(macOS)
import AppKit
#endif

/// The one writer to the system's pasteboard, on a pasteboard of the test's
/// own: the general one holds what the operator last copied, and no test
/// touches it. That a copy stays on this device is not shown here: no call
/// tells which option a pasteboard was written with.
@Suite("The system's pasteboard") struct PasteboardTests {
    @Test(
        "a copy is the text whole and marked as passing, and clearing takes it away",
        // On a simulator that has just been made, as the check's is, the
        // pasteboard's first use holds the main actor for about 30 seconds
        // (2026-12-30), and every hosted test shares that actor.
        .enabled(if: LegendFilterTests.onTheMac, "a new simulator's pasteboard stalls the suites beside it")
    )
    func writes() {
        #if os(macOS)
        let own = NSPasteboard.withUniqueName()
        defer { own.releaseGlobally() }
        let board = SystemPasteboard(own)
        let text = "one line\nand “another”, with a tab\t"
        for text in ["what was there before", text] {
            let before = board.changeCount
            board.write(text)
            #expect(board.changeCount > before, "a copy that no count tells of")
        }
        // The operator's paste reads it, and that is no change to it.
        let written = board.changeCount
        #expect(own.string(forType: .string) == text)
        #expect(own.pasteboardItems?.count == 1)
        #expect(own.types?.contains(NSPasteboard.PasteboardType("org.nspasteboard.TransientType")) == true, "a clipboard manager would keep it")
        #expect(board.changeCount == written)

        var watch = PasteWatch()
        watch.pasted(on: board)
        watch.checked(on: board)
        #expect(own.string(forType: .string) == nil && own.types?.isEmpty != false)
        #expect(board.changeCount > written)
        #endif
    }
}
