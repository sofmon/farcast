import SwiftUI
import FarSightCore

/// How much a panel shows, by how wide it is drawn on screen: a marker
/// under `min(120, fullWidth / 2)` points, a glance under `fullWidth`, and
/// the full panel from there. An application's panel and a FarCast card
/// change level at the same widths.
nonisolated enum PanelLevel: Equatable {
    case marker
    case glance
    case full

    init(width: CGFloat, fullWidth: CGFloat) {
        self = width < min(120, fullWidth * 0.5) ? .marker : width < fullWidth ? .glance : .full
    }
}

/// One application's place on the map. How much it shows depends on how
/// large it is drawn (`PanelLevel`): far away, a marker; nearer, a glance —
/// name, status, cost; close, the app itself, live or showing its last
/// frame. It draws applications only: FarCast's own components have no
/// panel, and each instance's FarCast button says them.
struct AppPanel: View {
    let app: Application
    let group: AppGroup
    /// Where the panel is drawn, in viewport points.
    let rect: CGRect
    let scale: CGFloat
    let isFocused: Bool
    let isLive: Bool
    /// Whether TechnoCore's card, targeted or hovered on its instance's
    /// open sheet, outlines this stopped app: 2 points of stopped grey,
    /// unless it is focused.
    var isOutlined = false
    let alert: WorldAlert?
    /// Narrower than this on screen, the panel shows a glance, not its app.
    let fullWidth: CGFloat
    let model: WorldModel
    @Environment(\.palette) private var palette

    static let titleBarHeight: CGFloat = 32

    private var level: PanelLevel {
        PanelLevel(width: rect.width, fullWidth: fullWidth)
    }

    var body: some View {
        Group {
            switch level {
            case .marker: marker
            case .glance: glance
            case .full: full
            }
        }
        .frame(width: rect.width, height: rect.height)
        .position(x: rect.midX, y: rect.midY)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilityText)
        .accessibilityAddTraits(.isButton)
        .accessibilityAction { model.focus(on: app.id) }
    }

    // MARK: - Levels

    private var marker: some View {
        RoundedRectangle(cornerRadius: 3, style: .continuous)
            .fill(stateColor.opacity(app.state.isDormant ? 0.35 : 0.8))
            .overlay(
                RoundedRectangle(cornerRadius: 3, style: .continuous)
                    .strokeBorder(borderColor, style: StrokeStyle(lineWidth: isFocused || isOutlined || alert != nil ? 2 : 0.5, dash: dash))
            )
            .overlay(alignment: .bottom) {
                if rect.width >= 30 {
                    Text(Display.name(app.name))
                        .font(.system(size: 10, weight: .medium))
                        .foregroundStyle(palette.text)
                        .fixedSize()
                        // Before the offset, so the frame moves with the name.
                        .mapName()
                        .offset(y: 14)
                }
            }
            .contentShape(Rectangle())
            .onTapGesture { model.focus(on: app.id) }
    }

    private var glance: some View {
        VStack(alignment: .leading, spacing: 4) {
            // The name band is the handle that moves the app; the rest of the
            // card pans the map like empty space does.
            HStack(spacing: 6) {
                // The dot and the name, not the band they stand on, which
                // has no ground of its own: a line passes under the name and
                // across the rest of the card.
                HStack(spacing: 6) {
                    Circle().fill(stateColor).frame(width: 7, height: 7)
                    Text(Display.name(app.name))
                        .font(.system(size: 13, weight: .semibold))
                        .foregroundStyle(palette.text)
                }
                .mapName()
                Spacer(minLength: 0)
            }
            .frame(height: 20)
            .contentShape(Rectangle())
            .moveHandle(model, .app(app.id))
            Text(statusLine)
                .font(.system(size: 11))
                .foregroundStyle(statusColor)
                .lineLimit(2)
            Spacer(minLength: 0)
            Text(Format.cost(of: app))
                .font(.system(size: 11, design: .monospaced))
                .foregroundStyle(palette.money)
        }
        .lineLimit(1)
        .padding(10)
        .frame(width: rect.width, height: rect.height, alignment: .topLeading)
        .background(palette.panel, in: shape)
        .overlay(shape.strokeBorder(borderColor, style: StrokeStyle(lineWidth: borderWidth, dash: dash)))
        .opacity(app.state.isDormant ? 0.75 : 1)
        .contentShape(shape)
        .onTapGesture { model.focus(on: app.id) }
    }

    private var full: some View {
        VStack(spacing: 0) {
            titleBar
            surface
        }
        .background(palette.panel)
        .clipShape(shape)
        .overlay(shape.strokeBorder(borderColor, style: StrokeStyle(lineWidth: borderWidth, dash: dash)))
        .shadow(color: .black.opacity(isFocused ? 0.5 : 0.3), radius: isFocused ? 24 : 10, y: 6)
    }

    // MARK: - Full panel parts

    private var titleBar: some View {
        PanelTitleBar(dot: stateColor, name: Display.name(app.name), detail: Display.name(group.namespace)) {
            badge
            Text(Format.cost(of: app))
                .font(.system(size: 11, design: .monospaced))
                .foregroundStyle(palette.money)
        }
        .mapName()
        .contentShape(Rectangle())
        .moveHandle(model, .app(app.id))
        .onTapGesture { model.focus(on: app.id) }
    }

    /// The app's state, when it is anything but running; otherwise what the
    /// live budget would do with this panel. Tiles are not built, so nothing
    /// is live yet and there is no last frame: the pill says "would".
    @ViewBuilder
    private var badge: some View {
        if app.state != .running {
            Pill(text: app.state.label, color: palette.state(app.state))
        } else if app.isIllustrative {
            // A sketch of decided behaviour: no deployment, no UI, nothing
            // to budget.
            Pill(text: "illustrative", color: palette.illustrative)
        } else if isLive {
            Pill(text: "would be live", color: palette.focus)
                .help("Tiles are not built yet. Close up like this, the app's own UI would run here.")
        } else {
            Pill(text: "would be frozen", color: palette.secondaryText)
                .help("Tiles are not built yet. Outside the live budget, this would show the app's last frame.")
        }
    }

    private var surface: some View {
        let size = CGSize(width: rect.width, height: max(rect.height - Self.titleBarHeight, 0))
        return ZStack {
            PageSketch(seed: app.id, illustrative: app.isIllustrative)
            switch app.state {
            case .stopped, .notDeployed:
                palette.ground.opacity(0.55)
                Label(statusLine, systemImage: app.state == .stopped ? "pause.circle" : "circle.dashed")
                    .font(.system(size: min(max(30 * scale, 12), 20), weight: .semibold))
                    .foregroundStyle(palette.text)
            case .running, .starting, .unknown:
                EmptyView()
            }
        }
        .frame(width: size.width, height: size.height)
        .saturation(isLive || app.isIllustrative ? 1 : 0.3)
        .overlay(alignment: .bottomLeading) {
            if size.height > 120 {
                Text(app.isIllustrative
                    ? "illustrative · not a deployment, and it has no UI"
                    : "placeholder · \(Display.name(app.name))'s own web UI is drawn here once tiles exist")
                    .font(.system(size: 10))
                    .foregroundStyle(palette.tertiaryText)
                    .padding(8)
            }
        }
        .clipped()
        .contentShape(Rectangle())
        .onTapGesture { model.focus(on: app.id) }
    }

    // MARK: - Appearance

    private var shape: RoundedRectangle {
        RoundedRectangle(cornerRadius: Self.cornerRadius(scale: scale), style: .continuous)
    }

    /// A glance's and a full panel's corner radius at `scale`: 40 world
    /// units, between 4 and 18 points. A FarCast card's is the same.
    static func cornerRadius(scale: CGFloat) -> CGFloat {
        min(max(40 * scale, 4), 18)
    }

    private var stateColor: Color {
        app.isIllustrative ? palette.illustrative : palette.state(app.state)
    }

    private var borderColor: Color {
        if isFocused { return palette.focus }
        if isOutlined { return palette.stopped }
        if let alert { return palette.severity(alert.severity) }
        if app.isIllustrative { return palette.illustrative }
        return palette.panelStroke
    }

    private var borderWidth: CGFloat {
        isFocused ? 3 : isOutlined ? 2 : alert != nil ? 2.5 : 1
    }

    private var dash: [CGFloat] {
        if isFocused { return [] }
        return app.isIllustrative ? [7, 5] : Theme.stateDash(app.state)
    }

    /// What the glance says under the name: the state when it is not
    /// running, else the alert, else what the app is.
    private var statusLine: String {
        switch app.state {
        case .stopped: return Display.name(app.stopReason ?? "stopped")
        case .notDeployed: return "not deployed"
        case .starting:
            if let ready = app.ready, let desired = app.desired { return "starting · \(ready) of \(desired) ready" }
            return "starting"
        case .unknown: return "state not read"
        case .running: break
        }
        if let alert { return Display.message(alert.title) }
        return Display.name(app.role)
    }

    private var statusColor: Color {
        if let alert { return palette.severity(alert.severity).opacity(0.9) }
        switch app.state {
        case .stopped: return palette.critical.opacity(0.9)
        case .starting: return palette.warning
        case .notDeployed, .unknown: return palette.secondaryText
        case .running: break
        }
        if app.isIllustrative { return palette.illustrative }
        return palette.secondaryText
    }

    private var accessibilityText: String {
        var parts = [
            Display.name(app.name),
            Display.name(group.namespace),
            app.isIllustrative ? "illustrative" : app.state.label,
        ]
        if let alert { parts.append(Display.message(alert.title)) }
        if app.isIllustrative { parts.append("not a deployment") }
        return parts.joined(separator: ", ")
    }
}

/// A full panel's title bar, an app's or a FarCast card's, 32 points tall
/// at every zoom on the panel bar: its dot, its name, what it belongs to
/// (an app's namespace, a card's role), then `trailing` at its end. Where
/// it is short of room, what it belongs to is cut first, then what of
/// `trailing` has no higher layout priority than 0; its name last.
struct PanelTitleBar<Trailing: View>: View {
    let dot: Color
    let name: String
    let detail: String
    @ViewBuilder let trailing: Trailing
    @Environment(\.palette) private var palette

    var body: some View {
        HStack(spacing: 8) {
            Circle().fill(dot).frame(width: 8, height: 8)
            Text(verbatim: name)
                .font(.system(size: 13, weight: .semibold))
                .foregroundStyle(palette.text)
                .layoutPriority(1)
            Text(verbatim: detail)
                .font(.system(size: 11))
                .foregroundStyle(palette.secondaryText)
                .layoutPriority(-1)
            Spacer(minLength: 4)
                .layoutPriority(-2)
            trailing
        }
        .lineLimit(1)
        .padding(.horizontal, 12)
        .frame(height: AppPanel.titleBarHeight)
        .background(palette.panelBar)
    }
}

/// A small outlined label.
struct Pill: View {
    let text: String
    let color: Color

    var body: some View {
        Text(text)
            .font(.system(size: 10, weight: .semibold))
            .foregroundStyle(color)
            .padding(.horizontal, 7)
            .padding(.vertical, 2)
            .background(color.opacity(0.14), in: Capsule())
    }
}
