import SwiftUI

/// Says that nothing on this map was read from an instance: drawn over the
/// illustrative world where `WorldScreen` is asked to mark it, on macOS,
/// where that world shares the app with the Connected view. Top-leading, 70
/// points down and 16 in, on glass.
///
/// It is a piece of the HUD at the top of the screen (`hudRegion`,
/// "illustrative"), so a camera that lands an instance's header row in view
/// keeps the row under it (`WorldModel.topHUDFoot`). It takes no pointer:
/// taps and drags over it are the map's, and so is a scroll
/// (`WorldModel.scrollThroughRegions`).
struct IllustrativeLabel: View {
    let model: WorldModel

    /// What it says.
    static let words = "Illustrative — nothing here is read from an instance"

    var body: some View {
        Label(Self.words, systemImage: "paintpalette")
            .font(.callout.weight(.medium))
            .padding(.horizontal, 14)
            .padding(.vertical, 8)
            #if os(visionOS)
            .glassBackgroundEffect(in: Capsule())
            #else
            .glassEffect(.regular, in: Capsule())
            #endif
            .hudRegion(model, "illustrative")
            .padding(.top, 70)
            .padding(.leading, 16)
            .allowsHitTesting(false)
    }
}
