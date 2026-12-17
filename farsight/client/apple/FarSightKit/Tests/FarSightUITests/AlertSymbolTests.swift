import Foundation
import Testing
@testable import FarSightUI
import FarSightCore
#if os(macOS)
import AppKit
#else
import UIKit
#endif

/// The HUD's alert symbols: an SF Symbol name the system does not know
/// draws nothing, so each is looked up on the platform the tests run on, one
/// test on every runtime, so each run counts the same tests.
@Suite("The alerts' symbols")
struct AlertSymbolTests {
    @Test("every alert kind's symbol is one the system draws, and each is its own")
    func everySymbolResolves() {
        for kind in WorldAlert.Kind.allCases {
            let name = AlertBar.symbol(kind)
            #if os(macOS)
            #expect(NSImage(systemSymbolName: name, accessibilityDescription: nil) != nil, "\(kind): \(name)")
            #else
            #expect(UIImage(systemName: name) != nil, "\(kind): \(name)")
            #endif
        }
        let symbols = WorldAlert.Kind.allCases.map(AlertBar.symbol)
        #expect(Set(symbols).count == symbols.count)
        #expect(AlertBar.symbol(.anchorExpiring) == "calendar.badge.clock")
        #expect(AlertBar.symbol(.anchorExpired) == "calendar.badge.exclamationmark")
        #expect(AlertBar.symbol(.unknownProvider) == "person.crop.circle.badge.questionmark")
        #expect(AlertBar.symbol(.fallbackRoute) == "key.horizontal")
    }
}
