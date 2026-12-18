import SwiftUI

// Liquid Glass is the HUD's material: everything that floats over the map —
// the top bar, the alerts, the legend, the minimap, the app strip and the
// jump palette. Nothing on the map itself is glass; the map is content, and
// glass is for the layer that navigates it. The one glass laid on the map is
// FarCast's menu's ground (`FarCastSheetLayer`): the menu is a layer over the
// map, as the HUD is, and its cards on it are opaque panels, as apps are.
//
// visionOS has no `glassEffect`, `GlassEffectContainer` or glass button
// styles: there every window is glass already. The helpers below fall back to
// `glassBackgroundEffect` and the bordered styles, so the HUD is written once.

extension View {
    /// The HUD's glass in a capsule.
    func hudGlass(tint: Color? = nil, interactive: Bool = false) -> some View {
        hudGlass(tint: tint, interactive: interactive, in: Capsule())
    }

    /// The HUD's glass in `shape`, optionally tinted, optionally reacting to
    /// touch and pointer the way a control does.
    @ViewBuilder
    func hudGlass<S: InsettableShape>(tint: Color? = nil, interactive: Bool = false, in shape: S) -> some View {
        #if os(visionOS)
        glassBackgroundEffect(in: shape)
        #else
        glassEffect(Glass.regular.tint(tint).interactive(interactive), in: shape)
        #endif
    }

    /// The label of a plain button drawn on `hudGlass`'s capsule, made to
    /// take a tap anywhere on that capsule: a plain button takes one only
    /// where its label draws. On an iPhone simulator (iOS 26.0) a tap on the
    /// sealed-storage alert's lock, at the icon itself, reached the map while
    /// the other alerts took theirs; why is not known, and with this it opens
    /// the alert. On the Mac, in a test host, without it a click on a strip
    /// chip's padding did nothing and one on an alert's opened nothing, nor
    /// reached the map (`HUDTargetTests`), and an alert's accessibility frame
    /// was only its icon and words; with it, that frame is the capsule.
    func hudGlassTarget() -> some View {
        contentShape(Capsule())
    }

    /// Lets glass morph between places that share `id` inside one
    /// `HUDGlassGroup`, the way the focused chip slides along the app strip.
    @ViewBuilder
    func hudGlassID<ID: Hashable & Sendable>(_ id: ID, in namespace: Namespace.ID) -> some View {
        #if os(visionOS)
        self
        #else
        glassEffectID(id, in: namespace)
        #endif
    }

    /// A glass button, or a prominent one for the current choice.
    func hudButton(prominent: Bool = false) -> some View {
        modifier(HUDButtonStyle(prominent: prominent))
    }
}

/// Glass shapes inside one group render together, and blend and morph when
/// they come within `spacing` of each other.
struct HUDGlassGroup<Content: View>: View {
    var spacing: CGFloat = 10
    @ViewBuilder var content: Content

    var body: some View {
        #if os(visionOS)
        content
        #else
        GlassEffectContainer(spacing: spacing) { content }
        #endif
    }
}

private struct HUDButtonStyle: ViewModifier {
    let prominent: Bool

    func body(content: Content) -> some View {
        #if os(visionOS)
        if prominent {
            content.buttonStyle(.borderedProminent)
        } else {
            content.buttonStyle(.bordered)
        }
        #else
        if prominent {
            content.buttonStyle(.glassProminent)
        } else {
            content.buttonStyle(.glass)
        }
        #endif
    }
}
