import Foundation
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures
#if os(macOS)
import AppKit
#endif

/// The whole install, walked as a person walks it: every step at every
/// window size, and every course of events to its end. Where the harness is
/// given a folder, each state is drawn there too.
@Suite("Install: the whole way") struct InstallWalkTests {
    nonisolated static let mac: Comment = "NSHostingView's window; an iOS test run has no window scene"
    /// The Mac's window as it opens, a smaller one beside a browser, one too
    /// narrow for the help beside the choices, and a phone's. Here and not in
    /// `InstallHosted`, which iOS lacks, since a test names them as its
    /// arguments there too.
    nonisolated static let sizes = [
        CGSize(width: 1440, height: 900), CGSize(width: 1100, height: 700), CGSize(width: 680, height: 860), CGSize(width: 393, height: 852),
    ]

    @Test(
        "every step fits its window, from the first to FarSight's own map",
        .enabled(if: LegendFilterTests.onTheMac, mac), arguments: ["1440x900", "1100x700", "680x860", "393x852"]
    )
    func steps(_ window: String) async throws {
        #if os(macOS)
        let size = try Self.size(window)
        let walk = try await Walk("\(Int(size.width))", .smooth, size: size)
        let (model, journey) = (walk.model, walk.journey), isWide = InstallSize(size) == .wide
        try walk.shot("welcome")
        if !isWide {
            journey.isHelpOpen = true
            try await walk.rest("welcome-help")
        }
        journey.next()
        try await walk.rest("cloud")
        #expect(!journey.canGoOn && model.flow.draft.cloud == nil, "no cloud is picked for the operator")
        journey.explain(CloudProvider.amazon.id, on: .cloud, opens: !isWide)
        try await walk.rest("cloud-amazon")
        journey.picked[.cloud] = nil
        journey.isHelpOpen = false
        model.edit { $0.draft.cloud = .google }
        try await walk.rest("cloud-picked")
        journey.next()
        try await walk.rest("place")
        journey.listsPlaces = true
        try await walk.rest("place-list")
        journey.listsPlaces = false
        journey.next()
        try await walk.rest("limit")
        #expect(!journey.canGoOn, "no limit is picked for the operator")
        model.edit { $0.draft.cost = .amount(20_000) }
        try await walk.rest("limit-picked")
        journey.next()
        try await walk.rest("name")
        journey.next()
        try await walk.rest("keys")
        #expect(journey.step == .keys)
        // Back to a choice, and on again, while nothing is made.
        journey.go(to: .place)
        #expect(journey.step == .place && model.flow.screen == .basics)
        journey.go(to: .keys)
        try await walk.rest()
        #expect(journey.step == .keys && model.flow.screen == .keys)
        journey.next()
        for number in 1...5 {
            try await walk.rest("google-\(number)")
            #expect(journey.step == .google && journey.at == number)
            journey.at = number + 1
        }
        journey.at = 4
        if !isWide {
            journey.isHelpOpen = true
            try await walk.rest("google-help")
        }
        journey.at = 5
        journey.reading = .setup
        try await walk.rest("google-setup")
        journey.reading = .troubles
        try await walk.rest("google-troubles")
        journey.reading = nil
        model.edit { flow in flow.pasted = flow.setup.map { InstallFixtures.cloudShellLines($0)[0].text } ?? "" }
        try await walk.rest("google-line")
        // A choice looked at after the keys are made stays as it is.
        journey.go(to: .limit)
        try await walk.rest("limit-kept")
        #expect(model.flow.screen == .google)
        journey.go(to: .google)
        try await walk.rest()
        journey.next()
        try await walk.rest("install")
        #expect(journey.step == .install && journey.state == .question)
        journey.explain("term-\(InstallTerm.keys.id)", on: .install, opens: !isWide)
        try await walk.rest("install-keys")
        journey.isHelpOpen = false
        journey.reading = .plan
        try await walk.rest("install-detail")
        journey.reading = nil
        journey.agree()
        try await walk.rest("ready")
        #expect(journey.state == .ready && model.flow.up.count == InstallPart.allCases.count)
        journey.enter()
        try await walk.rest("entered", settling: 1)
        #expect(journey.world?.world.source == .fixture)
        #endif
    }

    @Test(
        "every course comes to its end by its own buttons, and asks for a new yes after each change",
        .enabled(if: LegendFilterTests.onTheMac, mac), arguments: InstallCourse.allCases,
        // A phone's window is drawn, and has nothing of its own to go through.
        RenderHarness.directory == nil ? ["1440x900"] : ["1440x900", "393x852"]
    )
    func courses(_ course: InstallCourse, _ window: String) async throws {
        #if os(macOS)
        let size = try Self.size(window)
        let walk = try await Walk("\(course.rawValue)-\(Int(size.width))", course, size: size, farcastConfirmed: course != .noFarcast)
        try walk.shot("start")
        let end = try await walk.go { _ in }
        #expect(end == Self.ends[course], "\(end)")
        try await walk.rest("end")
        #endif
    }

    #if os(macOS)
    static func size(_ window: String) throws -> CGSize {
        let parts = window.split(separator: "x").compactMap { Double($0) }
        try #require(parts.count == 2)
        return CGSize(width: parts[0], height: parts[1])
    }

    enum End: Equatable { case ready, removal(InstallScreen) }

    /// Another setup under the pool's ID, and a cluster in an error state,
    /// are not mended by trying again: what is left is to remove them. The
    /// first of the unfinished installs is such a cluster, and the first of
    /// those made elsewhere is one that this Mac cannot finish.
    static let ends: [InstallCourse: End] = Dictionary(uniqueKeysWithValues: InstallCourse.allCases.map { course in
        switch course {
        case .anotherSetup: (course, .removal(.abandon))
        case .createFails, .unfinishedInstalls: (course, .removal(.release))
        case .madeElsewhere: (course, .removal(.explain(.anotherRoute)))
        default: (course, .ready)
        }
    })

    /// A hosted wizard, taken on step by step, each rest drawn.
    final class Walk {
        let hosted: InstallHosted
        let name: String
        private var drawn = 0

        var model: InstallModel { hosted.model }
        var journey: InstallJourney { hosted.journey }

        init(_ name: String, _ course: InstallCourse, size: CGSize, farcastConfirmed: Bool = true) async throws {
            self.name = name
            let library = WallpaperLibrary(seed: 1, allowsFolders: false, hold: .zero)
            if RenderHarness.directory != nil {
                library.start()
                await library.settled()
            }
            let model = InstallModel(
                flow: InstallFixtures.flow(farcastConfirmed: farcastConfirmed, timeZone: "Europe/Amsterdam"),
                runner: InstallFixtureRunner(course: course, pace: 0), open: { _ in }, copy: { _ in }
            )
            hosted = try await InstallHosted(model, size: size, library: library)
        }

        /// Waits for everything under way, and draws what it comes to.
        func rest(_ state: String? = nil, settling: TimeInterval = 0) async throws {
            try await hosted.settle()
            if settling > 0 { hosted.tree.host.settle(settling) }
            if let state { try shot(state) }
        }

        func shot(_ state: String) throws {
            let step = journey.isRemoving ? InstallStep.removal : journey.step
            // On a phone, and in a narrow window, a list may be longer than
            // the window, and scrolls.
            if InstallSize(hosted.tree.host.root.bounds.size) == .wide {
                #expect((journey.overflow[step] ?? 0) <= 0, "\(state) needs \(journey.overflow[step] ?? 0) more points")
            }
            guard let folder = RenderHarness.directory else { return }
            drawn += 1
            hosted.tree.host.settle(0.6)
            let root = hosted.tree.host.root
            let bitmap = try #require(root.bitmapImageRepForCachingDisplay(in: root.bounds))
            root.cacheDisplay(in: root.bounds, to: bitmap)
            let url = URL(fileURLWithPath: folder).appending(path: "install-\(name)-\(drawn < 10 ? "0" : "")\(drawn)-\(state).png")
            try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
            try #require(bitmap.representation(using: .png, properties: [:])).write(to: url)
        }

        /// Presses the way on, wherever that is, until there is none.
        func go(_ seen: (InstallFlow) -> Void) async throws -> End {
            var tries = 0
            for _ in 0..<40 {
                seen(model.flow)
                if journey.isRemoving {
                    try shot("removal")
                    return .removal(model.flow.screen)
                }
                let flow = model.flow
                switch (journey.step, journey.state) {
                case (.install, .ready): return .ready
                case (.install, .question):
                    try shot("ask")
                    journey.agree()
                case (.install, .held(let failure)), (.install, .stopped(let failure)):
                    tries += 1
                    try shot("trouble")
                    try #require(tries < 6, "it goes round")
                    if failure.kind == .clusterFailed { journey.remove() } else { model.send(.tryAgain) }
                default:
                    if !flow.isFarcastConfirmed { model.send(.pickFarcast(InstallFixtureProbe.farcast)) }
                    if journey.step == .cloud { model.edit { $0.draft.cloud = .google } }
                    if journey.step == .limit, flow.draft.costLimitCents == nil { model.edit { $0.draft.cost = .amount(20_000) } }
                    if flow.screen == .google, let setup = flow.setup { model.edit { $0.pasted = InstallFixtures.cloudShellLines(setup)[0].text } }
                    if let failure = flow.failure {
                        tries += 1
                        try shot("trouble")
                        try #require(tries < 6, "it goes round")
                        if failure.kind == .setupMismatch {
                            journey.remove()
                            try await rest()
                            continue
                        }
                    }
                    try #require(journey.canGoOn && journey.nextName != nil, "no way on from \(journey.step)")
                    journey.next()
                }
                try await rest()
            }
            Issue.record("it never ends")
            return .ready
        }
    }
    #endif
}
