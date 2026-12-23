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
        modifier(HUDGlass(tint: tint, interactive: interactive, shape: shape))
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
    @Environment(\.glassStandsIn) private var standsIn

    func body(content: Content) -> some View {
        #if os(visionOS)
        if prominent {
            content.buttonStyle(.borderedProminent)
        } else {
            content.buttonStyle(.bordered)
        }
        #else
        if standsIn {
            content.buttonStyle(GlassStandInButton(prominent: prominent))
        } else if prominent {
            content.buttonStyle(.glassProminent)
        } else {
            content.buttonStyle(.glass)
        }
        #endif
    }
}

// MARK: - In a picture

/// Set by the tests that draw the install's pictures, and by nothing else: a
/// window that is off every screen draws nothing wherever tinted glass is in
/// it, so a plain capsule stands in for the glass there.
nonisolated private struct GlassStandsInKey: EnvironmentKey {
    static let defaultValue = false
}

extension EnvironmentValues {
    nonisolated var glassStandsIn: Bool {
        get { self[GlassStandsInKey.self] }
        set { self[GlassStandsInKey.self] = newValue }
    }
}

#if !os(visionOS)
private struct HUDGlass<S: InsettableShape>: ViewModifier {
    let tint: Color?
    let interactive: Bool
    let shape: S
    @Environment(\.glassStandsIn) private var standsIn

    func body(content: Content) -> some View {
        if standsIn {
            content.background {
                shape.fill(.black.opacity(0.35))
                shape.fill(tint ?? .white.opacity(0.1))
                shape.strokeBorder(.white.opacity(0.22))
            }
        } else {
            content.glassEffect(Glass.regular.tint(tint).interactive(interactive), in: shape)
        }
    }
}

private struct GlassStandInButton: ButtonStyle {
    let prominent: Bool
    @Environment(\.controlSize) private var size
    @Environment(\.isEnabled) private var isEnabled

    func makeBody(configuration: Configuration) -> some View {
        let height: CGFloat = switch size {
        case .mini: 16
        case .small: 20
        case .large: 30
        case .extraLarge: 38
        default: 24
        }
        configuration.label
            .font(size == .extraLarge ? .title3 : size == .large ? .body : .callout)
            .foregroundStyle(.white)
            .padding(.horizontal, height * 0.42)
            .frame(minHeight: height)
            .background {
                Capsule().fill(.black.opacity(0.3))
                Capsule().fill(prominent ? Color.accentColor : .white.opacity(0.14))
                Capsule().strokeBorder(.white.opacity(0.2))
            }
            .opacity(isEnabled ? 1 : 0.45)
    }
}
#endif
