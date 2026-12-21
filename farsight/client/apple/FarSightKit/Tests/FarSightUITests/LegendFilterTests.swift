import Foundation
import SwiftUI
import Testing
@testable import FarSightUI
import FarSightCore
#if os(macOS)
import AppKit
#endif

/// The connection legend's filter on the Mac (`ConnectionLegend.filter`).
/// An NSSegmentedControl laid out narrower than its own width draws its
/// segments at that width once it is clicked, past its frame and out of the
/// legend. A click cannot be made here, so what is held is the cause: in
/// every window, and for every choice, the control is laid out at its own
/// width, inside the legend. Folded, the legend draws no filter at all, and
/// is as wide as open (`ConnectionLegend.filterWidths`).
///
/// The tests are the Mac's: elsewhere the filter is UIKit's control, laid
/// out as before, which draws its titles smaller to fit, and an iOS test run
/// has no window scene to host it in. They are declared on every platform,
/// and skipped, with that reason, off the Mac, so every run counts them.
@Suite("The connection legend's filter on the Mac")
struct LegendFilterTests {
    #if os(macOS)
    nonisolated static let onTheMac = true
    #else
    nonisolated static let onTheMac = false
    #endif

    nonisolated enum Window: CaseIterable, Sendable {
        /// The window FarCast opens.
        case standard
        /// The Mac's full screen.
        case fullScreen
        case small
        /// `WorldScreen.minimumWindow`.
        case smallest
    }

    @Test(
        "the filter is laid out at its own width, inside the legend, which is as wide as it",
        .enabled(if: LegendFilterTests.onTheMac, "the Mac's segmented control only"),
        arguments: Window.allCases
    )
    func ownWidth(window: Window) throws {
        #if os(macOS)
        let size = size(window)
        let model = model()
        model.viewportChanged(to: size)
        let host = Host(HUD(model: model), size: size)

        for filter in ConnectionFilter.allCases {
            model.filter = filter
            host.settle()
            let controls = host.segmentedControls()
            try #require(controls.count == 1, "one filter in the HUD, found \(controls.count)")
            let control = controls[0]
            // The HUD's regions are in the window's global space, which in a
            // hosting view at the window's root is the view's own.
            let frame = control.convert(control.bounds, to: host.root)
            let legend = try #require(model.hudRegions["legend"])
            let own = control.intrinsicContentSize.width
            #expect(abs(frame.width - own) < 0.5, "\(size), \(filter): laid out \(frame.width) wide, its own width \(own)")
            #expect(
                frame.minX >= legend.minX - 0.5 && frame.maxX <= legend.maxX + 0.5,
                "\(size), \(filter): the filter spans \(frame.minX)...\(frame.maxX), the legend \(legend.minX)...\(legend.maxX)"
            )
            // As wide as the filter and the legend's padding on each side.
            #expect(abs(legend.width - (frame.width + 28)) < 0.5, "\(size), \(filter): the legend is \(legend.width) wide")
            #expect(control.selectedSegment == ConnectionFilter.allCases.firstIndex(of: filter))
            if window == .standard {
                #expect(control.label(forSegment: 1) == "Boundary")
            }
        }
        #endif
    }

    @Test(
        "folded, the legend is its title row alone, as wide as open and on the same foot, with no segmented control left in the window, drawn or hidden, for a click, Tab or VoiceOver to reach, and its title row says it is collapsed; open again, the one filter is back at its own width, and the legend as it was",
        .enabled(if: LegendFilterTests.onTheMac, "the Mac's segmented control only"),
        arguments: Window.allCases
    )
    func foldedWidth(window: Window) throws {
        #if os(macOS)
        try HitTestTests.asAssistiveClient {
            let size = size(window)
            let model = model()
            model.viewportChanged(to: size)
            let host = Host(HUD(model: model), size: size)
            host.settle()
            let open = try #require(model.hudRegions["legend"])
            try #require(host.segmentedControls().count == 1, "one filter in the open legend")
            let tree = HitTestTests.Tree(host: host)
            #expect(tree.value(of: "Connections") == "expanded", "\(size)")

            model.toggleWidget(.legend)
            #expect(!model.widgetExpanded(.legend))
            host.settle(0.5) { host.segmentedControls().isEmpty }
            let folded = try #require(model.hudRegions["legend"])
            #expect(abs(folded.width - open.width) < 0.5 && abs(folded.minX - open.minX) < 0.5, "\(size): folded \(folded), open \(open)")
            #expect(abs(folded.maxY - open.maxY) < 0.5 && folded.height < open.height - 100, "\(size): folded \(folded), open \(open)")
            let controls = host.segmentedControls()
            #expect(controls.isEmpty, "\(size): \(controls.count) segmented controls in the folded legend's window")
            let segments = ["All", "Boundary", "Wall", "Inside", "Off"]
            let reachable = tree.elements.map(HitTestTests.Tree.label).filter(segments.contains)
            #expect(reachable.isEmpty, "\(size): \(reachable) read by an assistive client")
            #expect(tree.value(of: "Connections") == "collapsed", "\(size)")

            model.toggleWidget(.legend)
            host.settle(0.5) { host.segmentedControls().count == 1 }
            let reopened = try #require(model.hudRegions["legend"])
            #expect(ViewportTests.same(reopened, open, 0.5), "\(size): \(reopened), was \(open)")
            let back = host.segmentedControls()
            try #require(back.count == 1, "one filter in the legend open again, found \(back.count)")
            #expect(abs(back[0].convert(back[0].bounds, to: host.root).width - back[0].intrinsicContentSize.width) < 0.5)
        }
        #endif
    }

    @Test(
        "offered less than its filter's own width, the legend is wider than offered rather than squeeze the filter",
        .enabled(if: LegendFilterTests.onTheMac, "the Mac's segmented control only")
    )
    func neverSqueezed() throws {
        #if os(macOS)
        let host = Host(
            HStack {
                ConnectionLegend(model: model()).frame(width: 200)
                Spacer(minLength: 0)
            }
            .frame(width: 600, height: 400),
            size: CGSize(width: 600, height: 400)
        )
        host.settle()
        let controls = host.segmentedControls()
        try #require(controls.count == 1, "one filter, found \(controls.count)")
        let control = controls[0]
        let width = control.convert(control.bounds, to: host.root).width
        let own = control.intrinsicContentSize.width
        #expect(abs(width - own) < 0.5, "laid out \(width) wide, its own width \(own)")
        #expect(width > 200 - 28)
        #expect(control.label(forSegment: 1) == "Wall")
        #endif
    }

    #if os(macOS)
    func size(_ window: Window) -> CGSize {
        switch window {
        case .standard: CGSize(width: 1440, height: 900)
        case .fullScreen: CGSize(width: 1728, height: 1084)
        case .small: CGSize(width: 900, height: 600)
        case .smallest: WorldScreen.minimumWindow
        }
    }

    func model() -> WorldModel {
        WorldModel(world: Worlds.slice("a", readAt: Date(timeIntervalSince1970: 1_794_477_600)), store: nil)
    }

    /// A view hosted as the app hosts it, at `size`, kept alive with its
    /// window, which is never shown.
    struct Host {
        let root: NSView
        let window: NSWindow

        init(_ view: some View, size: CGSize) {
            root = NSHostingView(rootView: view)
            window = NSWindow(
                contentRect: NSRect(origin: .zero, size: size), styleMask: [.titled], backing: .buffered, defer: false
            )
            window.contentView = root
        }

        /// A view hosted already, at `root` in `window`.
        init(root: NSView, window: NSWindow) {
            self.root = root
            self.window = window
        }

        func settle() {
            for _ in 0..<5 {
                RunLoop.main.run(until: Date().addingTimeInterval(0.02))
                root.layoutSubtreeIfNeeded()
            }
        }

        /// Runs the window for `seconds` at least, so an animation started
        /// in it runs out and a view it takes away goes, and then until
        /// `done`, for five seconds at most: a test run with every suite at
        /// once on a busy Mac can be slow.
        func settle(_ seconds: TimeInterval, until done: () -> Bool = { true }) {
            let least = Date().addingTimeInterval(seconds), most = Date().addingTimeInterval(5)
            repeat {
                RunLoop.main.run(until: Date().addingTimeInterval(0.02))
                root.layoutSubtreeIfNeeded()
            } while Date() < least || (!done() && Date() < most)
        }

        func segmentedControls() -> [NSSegmentedControl] { Self.find(in: root) }

        private static func find(in view: NSView) -> [NSSegmentedControl] {
            if let control = view as? NSSegmentedControl { return [control] }
            return view.subviews.flatMap { find(in: $0) }
        }
    }
    #endif
}
