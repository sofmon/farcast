import SwiftUI
import FarSightCore

/// The instance in view in one row: first a chip for its FarCast menu, then
/// every app, by repo. A position-free way to any app: tap one and the
/// camera flies there. The FarCast chip opens and closes the menu of the
/// instance in view, opening it flying to the sheet's view. Drawn only where the regular layout leaves room for it between
/// the Connections legend and the minimap (`WorldModel.stripShown`), and
/// scrolled sideways where its chips do not fit; elsewhere Jump, which lists
/// the instance in view first, and the FarCast button on the instance's
/// header reach the same places.
struct AppStrip: View {
    let model: WorldModel
    @Namespace private var glass
    @Environment(\.palette) private var palette

    /// The repos the strip lists: the instance in view's, FarCast's own
    /// left out (it has the leading chip).
    static func groups(_ model: WorldModel) -> [AppGroup] {
        let instanceID = model.currentInstanceID
        return model.world.instances.first { $0.id == instanceID }?.groups.filter { !$0.isSystem } ?? []
    }

    /// The FarCast chip's tint: focus while the menu of the instance in view
    /// is open; else the colour of FarCast's most urgent problem, where it
    /// ranks 1 to 5; else none.
    static func farcastTint(_ glance: SystemGlance?, isOpen: Bool, palette: Palette) -> Color? {
        if isOpen { return palette.focus.opacity(0.55) }
        return glance?.worst.map { palette.tone($0).opacity(0.4) }
    }

    /// The FarCast chip's tap: opens or closes the menu of the instance in
    /// view, as its FarCast button does (`WorldModel.toggleFarCast`):
    /// opening flies to the sheet's view; closing leaves the camera where
    /// it is, but for gliding it back inside the world.
    static func toggleFarCast(_ model: WorldModel) {
        if let instanceID = model.currentInstanceID { model.toggleFarCast(instanceID) }
    }

    var body: some View {
        let instanceID = model.currentInstanceID
        let glance = instanceID.flatMap { model.glances[$0] }
        let groups = Self.groups(model)
        // The scroll view takes whatever width the bottom row leaves it; the
        // glass container goes inside it, around the chips themselves.
        ScrollView(.horizontal) {
            HUDGlassGroup(spacing: 6) {
                HStack(spacing: 6) {
                    if let glance {
                        farcast(glance, isOpen: model.farcastSurface?.instance == glance.instanceID)
                    }
                    ForEach(groups) { group in
                        // The repo's name has no glass of its own and floats
                        // over whatever the map shows under the strip — the
                        // wallpaper, or an app's light page — so it carries a
                        // chip, as the map's labels do.
                        Text(Display.name(group.namespace))
                            .font(.caption2.weight(.semibold))
                            .foregroundStyle(palette.text)
                            .padding(.horizontal, 7)
                            .padding(.vertical, 3)
                            .background(palette.chip, in: Capsule())
                            .padding(.leading, glance == nil && group.id == groups.first?.id ? 0 : 4)
                        ForEach(group.apps) { app in
                            chip(app)
                        }
                    }
                }
                .padding(6)
            }
        }
        .scrollIndicators(.hidden)
        .frame(minWidth: 0, maxWidth: 780)
        .fixedSize(horizontal: false, vertical: true)
        .layoutPriority(-1)
    }

    /// FarCast's chip: its glyph, its name and its four dots, 6 points
    /// across, each in its shape and colour, as the button draws them.
    private func farcast(_ glance: SystemGlance, isOpen: Bool) -> some View {
        Button {
            Self.toggleFarCast(model)
        } label: {
            HStack(spacing: 6) {
                Image(systemName: "gearshape.2.fill")
                    .foregroundStyle(palette.secondaryText)
                Text("FarCast")
                HStack(spacing: 3) {
                    ForEach(glance.dots.indices, id: \.self) { i in
                        let dot = glance.dots[i]
                        DotMark(part: FarCastButton.Part(kind: .dot, role: dot.role, diameter: 6, tone: dot.tone, shape: dot.shape))
                    }
                }
            }
            .font(.callout.weight(isOpen ? .semibold : .regular))
            .padding(.horizontal, 11)
            .padding(.vertical, 6)
            .hudGlassTarget()
        }
        .buttonStyle(.plain)
        .hudGlass(tint: Self.farcastTint(glance, isOpen: isOpen, palette: palette), interactive: true)
        .hudGlassID("farcast:\(glance.instanceID)", in: glass)
        .help(glance.tooltip)
        .accessibilityLabel(glance.spoken)
        .accessibilityHint(FarCastButton.hint)
        .accessibilityValue(FarCastButton.spokenValue(isOpen: isOpen))
    }

    private func chip(_ app: Application) -> some View {
        let focused = model.focus == app.id
        let alert = model.alert(for: app.id)
        let dot: Color = alert.map { palette.severity($0.severity) }
            ?? (app.isIllustrative ? palette.illustrative : palette.state(app.state))
        return Button {
            model.focus(on: app.id)
        } label: {
            HStack(spacing: 6) {
                Circle().fill(dot).frame(width: 6, height: 6)
                Text(Display.name(app.name))
            }
            .font(.callout.weight(focused ? .semibold : .regular))
            .padding(.horizontal, 11)
            .padding(.vertical, 6)
            .hudGlassTarget()
        }
        .buttonStyle(.plain)
        .hudGlass(tint: focused ? palette.focus.opacity(0.55) : nil, interactive: true)
        .hudGlassID(app.id, in: glass)
        .accessibilityLabel("\(Display.name(app.name)), \(app.isIllustrative ? "illustrative" : app.state.label)\(alert.map { ", \(Display.message($0.title))" } ?? "")")
    }
}
