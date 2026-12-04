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
/// width, inside the legend.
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
        "offered less than its filter's own width, the legend is wider than offered rather than squeeze the filter",
        .enabled(if: LegendFilterTests.onTheMac, "the Mac's segmented control only")
    )
    func neverSqueezed() throws {
        #if os(macOS)
        let host = Host(
            HStack {
                ConnectionLegend(model: model(), startsExpanded: true).frame(width: 200)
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

        func settle() {
            for _ in 0..<5 {
                RunLoop.main.run(until: Date().addingTimeInterval(0.02))
                root.layoutSubtreeIfNeeded()
            }
        }

        func segmentedControls() -> [NSSegmentedControl] { Self.find(in: root) }

        private static func find(in view: NSView) -> [NSSegmentedControl] {
            if let control = view as? NSSegmentedControl { return [control] }
            return view.subviews.flatMap { find(in: $0) }
        }
    }
    #endif
}
