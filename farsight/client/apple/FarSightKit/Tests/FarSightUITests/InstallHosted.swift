#if os(macOS)
import AppKit
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures

/// The install wizard over the fixtures, hosted in a window never shown and
/// pressed as VoiceOver presses it. Each reading of its tree says it is an
/// assistive client for that reading alone, since other suites run between a
/// press and its answer.
struct InstallHosted {
    /// The Mac's window as it opens, a smaller one beside a browser, one too
    /// narrow for the help beside the choices, and a phone's.
    nonisolated static let sizes = [
        CGSize(width: 1440, height: 900), CGSize(width: 1100, height: 700), CGSize(width: 680, height: 860), CGSize(width: 393, height: 852),
    ]

    let model: InstallModel
    let journey: InstallJourney
    let tree: HitTestTests.Tree

    /// Every run answers at once unless `pace` says otherwise, and with no
    /// wallpaper, which no test here looks at.
    init(
        _ course: InstallCourse = .smooth, size: CGSize = InstallHosted.sizes[0], pace: Double = 0, farcastConfirmed: Bool = true,
        prototype: InstallPrototype? = nil, open: @escaping (ConsoleAddress) -> Void = { _ in }, copy: @escaping (String) -> Void = { _ in }
    ) async throws {
        let flow = InstallFixtures.flow(farcastConfirmed: farcastConfirmed, timeZone: "Europe/Amsterdam")
        try await self.init(
            InstallModel(flow: flow, runner: InstallFixtureRunner(course: course, pace: pace), open: open, copy: copy), size: size, prototype: prototype
        )
    }

    init(_ model: InstallModel, size: CGSize = InstallHosted.sizes[0], prototype: InstallPrototype? = nil, library: WallpaperLibrary? = nil) async throws {
        self.model = model
        journey = InstallJourney(model: model)
        // A slide would only be waited out.
        journey.reduceMotion = true
        let view = InstallWindow(journey: journey, prototype: prototype, library: library ?? WallpaperLibrary(seed: 1, allowsFolders: false, hold: .zero))
            .frame(width: size.width, height: size.height)
            .environment(\.appearsActive, true)
            .environment(\.glassStandsIn, true)
        tree = HitTestTests.Tree(host: LegendFilterTests.Host(view, size: size))
        // The window has set the Mac's own as it opened.
        draw()
        journey.reduceMotion = true
        try await settle()
    }

    /// Until the run the last press started has answered, the steps have
    /// followed it, and it is drawn. The limit is for a run that never
    /// answers, and counts this test's turns on the main actor, not seconds:
    /// the hosted tests share it, and an answer can queue for minutes behind
    /// the others.
    func settle() async throws {
        draw()
        // The steps follow a change in a turn of their own, and may start a
        // run then.
        var still = 0
        for _ in 0..<4_000 where still < 4 {
            try await Task.sleep(for: .milliseconds(5))
            still = isWaiting ? 0 : still + 1
        }
        try #require(!isWaiting, "a run did not answer")
        draw()
    }

    /// Lets the window take in what changed and lay it out, in as many turns
    /// of the run loop as `Host.settle` gives, each a tenth as long. No
    /// slide or fade runs here to be waited out, and the time is taken from
    /// the main actor, which every hosted suite shares: at `Host.settle`'s
    /// own the wizard's suites took 230 seconds together, and at these 105
    /// (2026-12-23).
    func draw() {
        for _ in 0..<5 {
            RunLoop.main.run(until: Date().addingTimeInterval(0.002))
            tree.host.root.layoutSubtreeIfNeeded()
        }
    }

    private var isWaiting: Bool {
        let flow = model.flow
        return flow.running != nil || journey.flight != nil || (flow.screen == .start && flow.isFarcastConfirmed && flow.listing == nil)
    }

    /// Every element under the hosting view, depth first, but for those
    /// that answer no accessibility key: the region list's rows are
    /// such, and `Tree.elements` raises an exception at one.
    private var elements: [AnyObject] {
        let keys = ["accessibilityChildren", "accessibilityLabel", "accessibilityRole", "accessibilityValue"].map(NSSelectorFromString)
        var all: [AnyObject] = []
        func walk(_ element: AnyObject, depth: Int) {
            guard depth < 16 else { return }
            for child in HitTestTests.Tree.children(element) where keys.allSatisfy({ (child as? NSObject)?.responds(to: $0) == true }) {
                all.append(child)
                walk(child, depth: depth + 1)
            }
        }
        walk(tree.host.root, depth: 0)
        return all
    }

    private func reading<T>(_ body: ([AnyObject]) throws -> T) throws -> T {
        var read: T?
        try HitTestTests.asAssistiveClient {
            draw()
            read = try body(elements)
        }
        return try #require(read)
    }

    /// The one button among `elements` whose label begins so.
    private func button(_ label: String, in elements: [AnyObject], _ here: SourceLocation) throws -> AnyObject {
        let buttons = elements.filter { HitTestTests.Tree.role($0) == NSAccessibility.Role.button.rawValue }
        let found = buttons.filter { HitTestTests.Tree.label($0).hasPrefix(label) }
        let labels = buttons.map { HitTestTests.Tree.label($0) }
        try #require(found.count == 1, "'\(label)' among \(labels)", sourceLocation: here)
        return found[0]
    }

    func isEnabled(_ label: String, sourceLocation here: SourceLocation = #_sourceLocation) throws -> Bool {
        try reading { (try button(label, in: $0, here).value(forKey: "accessibilityEnabled") as? Bool) == true }
    }

    /// What a button says it does, beyond its name.
    func help(_ label: String, sourceLocation here: SourceLocation = #_sourceLocation) throws -> String? {
        try reading { try button(label, in: $0, here).value(forKey: "accessibilityHelp") as? String }
    }

    func press(_ label: String, sourceLocation here: SourceLocation = #_sourceLocation) async throws {
        try reading { _ = try button(label, in: $0, here).accessibilityPerformPress?() }
        try await settle()
    }

    /// Where the one control labelled so is, in the window's points from
    /// its top left.
    func frame(_ label: String, sourceLocation here: SourceLocation = #_sourceLocation) throws -> CGRect {
        try reading { elements in
            let found = elements.filter { HitTestTests.Tree.label($0).hasPrefix(label) && HitTestTests.Tree.role($0) != NSAccessibility.Role.staticText.rawValue }
            try #require(found.count == 1, "'\(label)'", sourceLocation: here)
            return tree.viewport(HitTestTests.Tree.frame(found[0]))
        }
    }

    /// What the screen's elements say, in the order they are read; those
    /// of one role, where one is given.
    func labels(of role: NSAccessibility.Role? = nil) throws -> [String] {
        try reading { elements in
            elements.filter { role == nil || HitTestTests.Tree.role($0) == role?.rawValue }.map { element in
                let label = HitTestTests.Tree.label(element)
                // A line of text says itself in its value.
                return label.isEmpty && role == nil ? element.value(forKey: "accessibilityValue") as? String ?? "" : label
            }
        }
    }

    /// Whether the screen says `text`, in a label or a value.
    func says(_ text: String) throws -> Bool {
        try reading { elements in
            elements.contains { element in
                ["accessibilityLabel", "accessibilityValue"].contains { (element.value(forKey: $0) as? String)?.contains(text) == true }
            }
        }
    }
}
#endif
