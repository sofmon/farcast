import Synchronization
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures

/// The page that saves a copy of the storage keys: what it shows, that it can
/// always be left, and where the passphrase typed on it goes and is not.
@Suite("The page that saves a copy of the storage keys")
struct InstallKeyCopyTests {
    static let secret = "correct horse battery", name = "steady-anchor"

    /// farcast as the fixtures play it, which keeps what each run was given
    /// beside its command, and holds a copy until it is let go.
    actor Farcast: InstallRunner {
        private let inner: InstallFixtureRunner
        private(set) var given: [(command: InstallCommand, secret: [UInt8]?)] = []
        private var isHeld = false
        private(set) var isHolding = false

        init(_ course: InstallCourse) { inner = InstallFixtureRunner(course: course, pace: 0) }

        func hold() { isHeld = true }
        func letGo() { isHeld = false }
        func choosePlace(_ suggested: String) async -> KeyCopyPlace { await inner.choosePlace(suggested) }

        func run(_ command: InstallCommand, secret: Passphrase?, progress: @escaping @Sendable (InstallProgress) -> Void) async -> InstallReply {
            given.append((command, secret?.withBytes(\.self)))
            while command.kind == .copy, isHeld {
                isHolding = true
                try? await Task.sleep(for: .milliseconds(5))
            }
            return await inner.run(command, secret: secret, progress: progress)
        }
    }

    /// The wizard on its first screen, with one FarCast listed.
    static func begun(_ course: InstallCourse = .copyFails) async throws -> (farcast: Farcast, journey: InstallJourney) {
        let farcast = Farcast(course)
        let model = InstallModel(flow: InstallFixtures.flow(farcastConfirmed: true), runner: farcast, open: { _ in }, copy: { _ in })
        let journey = InstallJourney(model: model)
        journey.reduceMotion = true
        journey.choosesPlace = { await farcast.choosePlace($0) }
        model.send(.look)
        try await wait { journey.flow.listing != nil && journey.flow.running == nil }
        return (farcast, journey)
    }

    static func wait(_ isSo: () async -> Bool) async throws {
        for _ in 0..<4_000 {
            if await isSo() { return }
            try await Task.sleep(for: .milliseconds(5))
        }
        Issue.record("it never came to it")
    }

    static func type(_ typed: String, _ again: String, in journey: InstallJourney) { (journey.passphrase.typed, journey.passphrase.again) = (typed, again) }

    private static func isEmpty(_ journey: InstallJourney) -> Bool { journey.passphrase.typed.isEmpty && journey.passphrase.again.isEmpty }

    @Test("the passphrase goes to the one run that takes it, and is gone from the screen as it does; a copy that failed takes it typed again")
    func handedOver() async throws {
        let (farcast, journey) = try await Self.begun()
        journey.openCopy(of: Self.name)
        Self.type(Self.secret, Self.secret, in: journey)
        #expect(!journey.canSaveCopy, "no place was chosen")
        journey.saveCopy()
        #expect(!Self.isEmpty(journey) && journey.flow.running == nil, "a press that does nothing forgets nothing")
        journey.choosePlace()
        try await Self.wait { journey.flow.keyCopy?.place != nil }
        Self.type(Self.secret, "correct horse batter", in: journey)
        #expect(!journey.canSaveCopy, "the two are not the same")
        Self.type(Self.secret, Self.secret, in: journey)
        #expect(journey.canSaveCopy)
        await farcast.hold()
        journey.saveCopy()
        #expect(Self.isEmpty(journey) && journey.flow.isCopying, "it waits on the screen for the run to end")
        try await Self.wait { await farcast.isHolding }
        journey.leaveCopy()
        #expect(journey.flow.keyCopy != nil && journey.flow.isCopying, "it was left half way")
        await farcast.letGo()
        try await Self.wait { journey.flow.running == nil }
        guard case .notMade? = journey.flow.keyCopy?.outcome else { Issue.record("it did not fail"); return }
        try await Self.wait { journey.spoken.hasPrefix("No copy was made") }
        #expect(Self.isEmpty(journey) && !journey.canSaveCopy)

        // Another place, and all of it once more.
        journey.choosePlace()
        try await Self.wait { journey.flow.keyCopy?.place != nil }
        #expect(!journey.canSaveCopy, "nothing is tried again by itself")
        Self.type(Self.secret, Self.secret, in: journey)
        journey.saveCopy()
        try await Self.wait { journey.flow.running == nil }
        guard case .saved? = journey.flow.keyCopy?.outcome else { Issue.record("it was not saved"); return }
        journey.leaveCopy()
        journey.model.send(.look)
        try await Self.wait { journey.flow.running == nil }
        let given = await farcast.given
        #expect(given.filter { $0.command.kind == .copy }.map(\.secret) == [Array(Self.secret.utf8), Array(Self.secret.utf8)])
        #expect(given.count > 3 && given.allSatisfy { ($0.secret != nil) == ($0.command.kind == .copy) }, "a run that takes none was given it")
    }

    @Test("a run that a copy sets off after it is given no passphrase")
    func notTheNextOne() async throws {
        let (farcast, journey) = try await Self.begun(.dataFoundLate)
        journey.openCopy(of: Self.name)
        journey.choosePlace()
        try await Self.wait { journey.flow.keyCopy?.place != nil }
        // The list is read once more as the copy is asked for, and again when
        // it is made.
        journey.model.send(.look)
        #expect(journey.flow.running == .listing)
        Self.type(Self.secret, Self.secret, in: journey)
        journey.saveCopy()
        #expect(journey.flow.isCopying)
        try await Self.wait { journey.flow.running == nil }
        let given = await farcast.given
        #expect(given.last?.command == .listing && given.last?.secret == nil && given.filter { $0.secret != nil }.count == 1)
    }

    @Test("leaving the page by any way forgets what was typed, at once")
    func forgotten() async throws {
        for leave in [{ $0.leaveCopy() }, { $0.model.send(.goOn(Self.name)) }, { $0.model.send(.startNew) },
                      { $0.model.restart(flow: InstallFixtures.flow(farcastConfirmed: true), runner: InstallFixtureRunner(pace: 0)) }] as [(InstallJourney) -> Void] {
            let (_, journey) = try await Self.begun(.dataFoundLate)
            journey.openCopy(of: Self.name)
            Self.type(Self.secret, Self.secret, in: journey)
            leave(journey)
            #expect(Self.isEmpty(journey) && journey.flow.keyCopy == nil)
        }
    }

    @Test("a place that comes after the page was left is nobody's, and with nobody to ask there is none to choose")
    func lateAnswer() async throws {
        let (_, journey) = try await Self.begun(.dataFoundLate)
        let asked = Mutex(false)
        journey.choosesPlace = { _ in
            asked.withLock { $0 = true }
            try? await Task.sleep(for: .milliseconds(40))
            return KeyCopyPlace(path: "/Users/example/Documents/late.yaml", verdict: .free)
        }
        journey.openCopy(of: Self.name)
        journey.choosePlace()
        try await Self.wait { asked.withLock { $0 } }
        #expect(journey.isChoosingPlace && !journey.canSaveCopy)
        journey.leaveCopy()
        try await Self.wait { !journey.isChoosingPlace }
        #expect(journey.flow.keyCopy == nil)
        journey.openCopy(of: Self.name)
        #expect(journey.flow.keyCopy?.place == nil)
        journey.choosesPlace = nil
        journey.choosePlace()
        #expect(!journey.isChoosingPlace)
    }

    // MARK: - On screen

    #if os(macOS)
    private static func hosted(_ course: InstallCourse, _ size: CGSize = InstallHosted.sizes[0]) async throws -> (InstallHosted, Farcast) {
        let farcast = Farcast(course)
        let hosted = try await InstallHosted(
            InstallModel(flow: InstallFixtures.flow(farcastConfirmed: true), runner: farcast, open: { _ in }, copy: { _ in }), size: size
        )
        hosted.journey.choosesPlace = { await farcast.choosePlace($0) }
        return (hosted, farcast)
    }
    #endif

    @Test(
        "a FarCast on this Mac is offered a copy where it is listed, and the page says all there is to know, takes every press and is left by one",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func offered() async throws {
        #if os(macOS)
        for size in InstallHosted.sizes {
            let (hosted, farcast) = try await Self.hosted(.dataFoundLate, size), journey = hosted.journey
            if journey.step == .welcome, size.width < 1100 { journey.explainStep() }
            hosted.draw()
            try await hosted.press(KeyCopyWords.openFromStart)
            #expect(journey.flow.keyCopy?.name == Self.name && journey.flow.screen == .start)
            for text in KeyCopyWords.why(Self.name) + KeyCopyWords.about(Self.name) + [KeyCopyWords.passphraseAdvice, KeyCopyWords.placeAdvice, KeyCopyWords.optional] {
                #expect(try hosted.says(text), "\(size): \(text)")
            }
            #expect(try !hosted.isEnabled(KeyCopyWords.save) && hosted.isEnabled(KeyCopyWords.choose))
            // What is under it can be neither pressed nor read.
            #expect(try hosted.labels(of: .button).filter { !$0.isEmpty }.sorted() == ["Close", KeyCopyWords.choose, KeyCopyWords.save].sorted(), "\(size)")
            try await hosted.press("Close")
            #expect(try journey.flow.keyCopy == nil && !hosted.says(KeyCopyWords.optional))
            #expect(await farcast.given.map(\.command) == [.listing], "a page that was only looked at ran something")
        }
        #endif
    }

    @Test(
        "a place that is taken asks for another, a copy that fails says that none was made, and one that is saved says where it is",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac), arguments: [InstallCourse.copyPlaceTaken, .copyFails]
    )
    func said(_ course: InstallCourse) async throws {
        #if os(macOS)
        let (hosted, _) = try await Self.hosted(course), journey = hosted.journey
        func choose(_ button: String) async throws {
            try await hosted.press(button)
            try await Self.wait { !journey.isChoosingPlace && journey.flow.keyCopy?.place != nil }
            hosted.draw()
        }
        try await hosted.press(KeyCopyWords.openFromStart)
        try await choose(KeyCopyWords.choose)
        Self.type(Self.secret, Self.secret, in: journey)
        hosted.draw()
        #expect(try hosted.says("/Users/example/Documents/steady-anchor-storage-keys.yaml") && hosted.says("Both are the same."))
        if course == .copyPlaceTaken {
            #expect(try hosted.says("Something is there already.") && !hosted.isEnabled(KeyCopyWords.save))
        } else {
            try await hosted.press(KeyCopyWords.save)
            #expect(try hosted.says("No copy was made") && hosted.says("could not be written whole") && hosted.says("Choose another place to try again."))
            #expect(try !hosted.isEnabled(KeyCopyWords.save) && !hosted.says("Both are the same."))
        }
        try await choose(KeyCopyWords.chooseAnother)
        #expect(try hosted.says("/Users/example/Desktop/steady-anchor-storage-keys.yaml") && !hosted.says("Something is there already."))
        Self.type(Self.secret, "correct horse!", in: journey)
        hosted.draw()
        #expect(try hosted.says("The two are not the same.") && !hosted.isEnabled(KeyCopyWords.save))
        Self.type(Self.secret, Self.secret, in: journey)
        hosted.draw()
        #expect(try !hosted.labels().contains { $0.contains("horse") }, "what is typed can be read off the screen")
        try await hosted.press(KeyCopyWords.save)
        #expect(try hosted.says("The copy is saved") && hosted.says("It is at /Users/example/Desktop/steady-anchor-storage-keys.yaml."))
        try await hosted.press("Done")
        #expect(journey.flow.keyCopy == nil && journey.flow.screen == .start)
        #endif
    }

    @Test("while the copy is written the page cannot be left, and a window closed over it keeps nothing that was typed", .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac))
    func closed() async throws {
        #if os(macOS)
        let (hosted, farcast) = try await Self.hosted(.dataFoundLate), journey = hosted.journey
        journey.openCopy(of: Self.name)
        journey.choosePlace()
        try await Self.wait { journey.flow.keyCopy?.place != nil }
        Self.type(Self.secret, Self.secret, in: journey)
        hosted.draw()
        // The window goes, and the page is there again when it comes back.
        hosted.tree.host.root.removeFromSuperview()
        hosted.tree.host.window.contentView = nil
        hosted.draw()
        try await Self.wait { Self.isEmpty(journey) }
        #expect(journey.flow.keyCopy?.name == Self.name)

        let (again, slow) = try await Self.hosted(.dataFoundLate)
        again.journey.openCopy(of: Self.name)
        again.journey.choosePlace()
        try await Self.wait { again.journey.flow.keyCopy?.place != nil }
        Self.type(Self.secret, Self.secret, in: again.journey)
        await slow.hold()
        again.journey.saveCopy()
        try await Self.wait { await slow.isHolding }
        again.draw()
        #expect(try again.says(KeyCopyWords.saving) && !again.isEnabled("Close") && !again.says(KeyCopyWords.passphraseAdvice))
        await slow.letGo()
        try await again.settle()
        #expect(try again.says("The copy is saved") && again.isEnabled("Close"))
        #expect(await farcast.given.allSatisfy { $0.secret == nil })
        #endif
    }
}
