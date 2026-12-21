import SwiftUI
import FarSightCore

/// Everything that floats over the map, all of it Liquid Glass: instances and
/// jump along the top, alerts under them, the connection legend bottom left,
/// the minimap bottom right, and between them, where the regular layout
/// leaves room, the app strip (`WorldModel.stripShown`). The legend and the
/// minimap fold to their title rows, by the operator's taps and while an
/// app fills the screen (`WorldModel.widgetExpanded`), each keeping its
/// width and its foot.
struct HUD: View {
    let model: WorldModel

    #if os(iOS)
    @Environment(\.horizontalSizeClass) private var sizeClass
    @Environment(\.verticalSizeClass) private var verticalSizeClass
    private var compact: Bool { sizeClass == .compact }
    /// A phone on its side: the HUD keeps only the top bar, and the map
    /// gets the rest (WorldModel.shortInsets).
    private var short: Bool { verticalSizeClass == .compact }
    #else
    private let compact = false
    private let short = false
    #endif

    /// The spacing between the pieces along the regular layout's foot.
    nonisolated static let rowSpacing: CGFloat = 16

    /// The least room the app strip is drawn in, between the Connections
    /// legend and the minimap, less the row's spacing either side: about
    /// its FarCast chip, which it scrolls past to the rest.
    nonisolated static let stripLeastRoom: CGFloat = 120

    /// How much less room a strip already drawn keeps, so a resize about
    /// the least room does not draw it and take it away by turns.
    nonisolated static let stripHysteresis: CGFloat = 8

    /// Whether the regular layout draws the app strip in `room` points:
    /// from `stripLeastRoom`, or, where it is drawn already, `wasShown`,
    /// from `stripHysteresis` less.
    nonisolated static func stripShown(room: CGFloat, wasShown: Bool) -> Bool {
        wasShown ? room >= stripLeastRoom - stripHysteresis : room >= stripLeastRoom
    }

    /// How the bottom widgets fold and open, whether the operator's tap or
    /// an app filling the screen folds or opens them: as the legend opened
    /// before it could fold; at once under Reduce Motion
    /// (`WorldModel.reduceMotion`), as the approved mockup draws it.
    static let foldAnimation: Animation = .smooth(duration: 0.25)

    /// The layout this HUD is drawn in, by its size classes: the one whose
    /// choice of open widgets it shows (`WorldModel.widgetExpanded`), so a
    /// widget is drawn as its layout's choice has it from the first frame,
    /// before the model hears of the layout (`WorldModel.layoutChanged`).
    private var layout: HUDLayout {
        short ? .short : compact ? .compact : .regular
    }

    /// Which of the bottom widgets are open in this layout, legend first:
    /// what the foot's animation follows, so a fold the model makes, as an
    /// app comes to fill the screen, animates as a tap's does.
    private var fold: [Bool] {
        HUDWidget.allCases.map { model.widgetExpanded($0, in: layout) }
    }

    var body: some View {
        ZStack {
            VStack(spacing: 10) {
                TopBar(model: model, compact: compact, alertsInline: short)
                if compact, !short {
                    // On a phone upright the alerts fold into one pill
                    // under the top bar, as tall as their row was.
                    AlertsPill(model: model, showsCount: true, layout: .compact)
                } else if !short {
                    AlertBar(model: model)
                }
                Spacer(minLength: 0)
                if short {
                    // A phone on its side keeps nothing at the foot: the
                    // app strip would cover a fifth of its height, and Jump
                    // lists the instance in view first.
                } else if compact {
                    // No app strip: it would push the legend and the
                    // minimap up over the app in view.
                    HStack(alignment: .bottom, spacing: 8) {
                        ConnectionLegend(model: model, layout: .compact)
                            .hudRegion(model, "legend")
                            .layoutPriority(-1)
                        Minimap(model: model, layout: .compact, size: CGSize(width: 110, height: 80))
                    }
                    .animation(model.reduceMotion ? nil : Self.foldAnimation, value: fold)
                } else {
                    HStack(alignment: .bottom, spacing: Self.rowSpacing) {
                        ConnectionLegend(model: model, layout: .regular)
                            .hudRegion(model, "legend")
                        // The strip's slot yields, so the legend and the
                        // minimap take their own widths first and the room
                        // between them, from which the model decides the
                        // strip, never depends on the strip.
                        ZStack {
                            if model.stripShown {
                                AppStrip(model: model)
                                    .hudRegion(model, "app strip")
                            }
                        }
                        // Not animated by the fold: a chip's highlight, or
                        // the instance it lists, changed in the update that
                        // folds the widgets, as a chip's tap at the whole
                        // world makes it, changes at once, as it does when
                        // nothing folds.
                        .transaction { $0.animation = nil }
                        .frame(maxWidth: .infinity)
                        .layoutPriority(-1)
                        Minimap(model: model, layout: .regular, size: CGSize(width: 230, height: 160))
                    }
                    .animation(model.reduceMotion ? nil : Self.foldAnimation, value: fold)
                }
            }
            .padding(compact ? 10 : 16)
            // The keyboard covers the HUD rather than shoving it up: nothing
            // moves that the operator did not move.
            .ignoresSafeArea(.keyboard)
            // While the palette is up the rest of the HUD is hidden from
            // accessibility: it lies under the palette's dimmed ground, as
            // the map does (`WorldScreen`). What a window draws over the
            // map, such as the Connected view's Refresh, stays readable.
            .accessibilityHidden(model.isPalettePresented)

            if model.isPalettePresented {
                JumpPalette(model: model)
                    .transition(OpacityTransition().combined(with: ScaleTransition(0.97)))
            }
        }
        .animation(.smooth(duration: 0.2), value: model.isPalettePresented)
        .background(KeyboardShortcuts(model: model))
    }
}

/// The instances, each with its spending against its limit, and the jumps
/// that do not depend on where anything is.
private struct TopBar: View {
    let model: WorldModel
    let compact: Bool
    /// The alerts, as their pill's icons in the bar, when there is no room
    /// for them under it.
    let alertsInline: Bool

    var body: some View {
        HUDGlassGroup(spacing: 8) {
            HStack(spacing: 8) {
                // Each cluster reports its own region, so the gap between
                // them stays the map's for scrolling.
                HStack(spacing: 8) {
                    ForEach(model.world.instances) { instance in
                        Button {
                            model.fly(to: .instance(instance.id))
                        } label: {
                            InstanceChip(instance: instance, compact: compact, glance: model.glances[instance.id])
                        }
                        .hudButton(prominent: model.currentInstanceID == instance.id)
                    }
                }
                .hudRegion(model, "instances")
                if alertsInline {
                    // On a phone on its side the alerts' pill is in the
                    // bar, its icons alone, so it covers nothing the camera
                    // frames.
                    AlertsPill(model: model, showsCount: false, layout: .short)
                }
                Spacer(minLength: 8)
                HStack(spacing: 8) {
                Button {
                    model.focus = nil
                    model.fly(to: .world)
                } label: {
                    Label("World", systemImage: "globe")
                        .labelStyle(.iconOnly)
                }
                .hudButton()
                .help("Show the whole world (0)")
                Button {
                    model.openJump(alerts: false)
                } label: {
                    if compact {
                        Label("Jump", systemImage: "magnifyingglass").labelStyle(.iconOnly)
                    } else {
                        Label("Jump to…", systemImage: "magnifyingglass")
                    }
                }
                .hudButton()
                .help("Jump to an app, repo or instance (⌘K)")
                }
                .hudRegion(model, "top buttons")
            }
        }
        #if os(macOS)
        .padding(.leading, 70)  // the window's traffic lights
        #endif
    }
}

/// An instance's name and its spending in brief: the bar, confirmed solid
/// and expected lighter against the kernel's limit, coloured by the kernel's
/// level, and the total's share of that limit, labelled "total" on the chip
/// itself — the figure enforcement compares. The full split is on the
/// instance's label and in FarCast's TechnoCore card, and VoiceOver says it
/// here. After the share, where FarCast's most urgent problem ranks 1 to 5,
/// a dot in its colour, which the tooltip and VoiceOver say in words.
struct InstanceChip: View {
    let instance: Instance
    let compact: Bool
    /// The instance's FarCast button as values; nil draws no dot.
    var glance: SystemGlance? = nil
    @Environment(\.palette) private var palette

    var body: some View {
        let spending = instance.spending
        HStack(spacing: 7) {
            Text(Display.name(instance.id)).fontWeight(.semibold)
            if !compact {
                SpendingBar(spending: spending)
                    .frame(width: 36, height: 5)
            }
            Text(Format.share(spending))
                .monospacedDigit()
                .foregroundStyle(palette.level(spending.level))
            if let worst = glance?.worst {
                Circle()
                    .fill(palette.tone(worst))
                    .frame(width: 6, height: 6)
            }
        }
        .help(Self.help(instance, glance: glance))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Self.spoken(instance, glance: glance))
    }

    /// The tooltip: the spending, then FarCast's most urgent problem where
    /// it ranks 1 to 5 (" · FarCast: storage sealed").
    static func help(_ instance: Instance, glance: SystemGlance?) -> String {
        let spending = instance.spending
        let words = spending.isRead ? "\(Format.spending(spending)): the total's share is what enforcement compares" : Format.spending(spending)
        return words + (glance?.hudSuffix.map { " · \($0)" } ?? "")
    }

    /// What VoiceOver says: the name and the spending, then FarCast's most
    /// urgent problem and how bad it is, where it ranks 1 to 5 (", FarCast:
    /// storage sealed, critical").
    static func spoken(_ instance: Instance, glance: SystemGlance?) -> String {
        var words = "\(Display.name(instance.id)), \(Format.spendingSpoken(instance.spending))"
        if let suffix = glance?.hudSuffix {
            words += ", \(suffix)"
            switch glance?.worst {
            case .critical?: words += ", critical"
            case .warning?: words += ", warning"
            default: break
            }
        }
        return words
    }
}

/// Spending as a bar against the kernel's limit: the confirmed part solid,
/// the expected part lighter, never one undifferentiated length (ADR 0009
/// decision 4). Empty when nothing was read.
struct SpendingBar: View {
    let spending: Spending
    @Environment(\.palette) private var palette

    var body: some View {
        let color = palette.level(spending.level)
        Canvas { context, size in
            let track = Capsule().path(in: CGRect(origin: .zero, size: size))
            context.fill(track, with: .color(.white.opacity(0.18)))
            guard let bar = spending.bar else { return }
            var inside = context
            inside.clip(to: track)
            let confirmed = size.width * bar.confirmed, expected = size.width * bar.expected
            inside.fill(Path(CGRect(x: 0, y: 0, width: confirmed, height: size.height)), with: .color(color))
            inside.fill(
                Path(CGRect(x: confirmed, y: 0, width: expected, height: size.height)),
                with: .color(color.opacity(Theme.expectedShare))
            )
        }
        .accessibilityHidden(true)
    }
}

/// What needs looking at, most urgent first, in the regular layout; the
/// compact and short ones fold the alerts into a pill (`AlertsPill`). Each
/// opens what it is about: an app is focused, an instance or a device
/// framed.
struct AlertBar: View {
    let model: WorldModel
    @Environment(\.palette) private var palette

    var body: some View {
        let alerts = model.alerts
        if !alerts.isEmpty {
            ViewThatFits(in: .horizontal) {
                row(alerts, titles: true)
                row(alerts, titles: false)
            }
            .frame(maxWidth: .infinity)
        }
    }

    private func row(_ alerts: [WorldAlert], titles: Bool) -> some View {
        HUDGlassGroup(spacing: 8) {
            HStack(spacing: 8) {
                ForEach(alerts) { alert in
                    Button {
                        model.open(alert)
                    } label: {
                        Label(Display.message(alert.title), systemImage: Self.symbol(alert.kind))
                            .labelStyle(AlertLabelStyle(showsTitle: titles))
                            .font(.callout.weight(.medium))
                            .padding(.horizontal, 12)
                            .padding(.vertical, 7)
                            .hudGlassTarget()
                    }
                    .buttonStyle(.plain)
                    .hudGlass(tint: palette.severity(alert.severity).opacity(0.4), interactive: true)
                    .help(Display.message(alert.title))
                    // The label style leaves the title out of the icons'
                    // row, and with it out of what VoiceOver is given.
                    .accessibilityLabel(Display.message(alert.title))
                }
            }
            .fixedSize()
            .hudRegion(model, "alerts", layout: .regular)
        }
    }

    static func symbol(_ kind: WorldAlert.Kind) -> String {
        switch kind {
        case .cost: "dollarsign.circle.fill"
        case .checkpointStale: "clock.badge.exclamationmark"
        case .atFloor: "arrow.down.to.line"
        case .sealed: "lock.fill"
        case .denied: "xmark.octagon.fill"
        case .unattributedDenials: "xmark.shield.fill"
        case .notReady: "hourglass"
        case .keeper: "key.fill"
        case .unmeteredNamespace: "eye.slash.fill"
        case .loggingUnverified: "doc.text.magnifyingglass"
        case .releaseIncomplete: "trash.slash.fill"
        case .hostsOmitted: "ellipsis.circle.fill"
        case .drift: "arrow.triangle.branch"
        case .anchorExpiring: "calendar.badge.clock"
        case .anchorExpired: "calendar.badge.exclamationmark"
        case .unknownProvider: "person.crop.circle.badge.questionmark"
        case .fallbackRoute: "key.horizontal"
        case .unknown: "exclamationmark.triangle.fill"
        }
    }
}

/// The alerts folded into one glass button, in the compact layout under
/// the top bar and in the short one in it: up to three alerts' icons, most
/// urgent first, each in its severity's colour, and, where `showsCount`,
/// how many there are. As tall as the alerts' row it replaces, so the top
/// HUD's foot and the pages' insets do not move. It opens Jump with the
/// alerts first (`WorldModel.openJump(alerts:)`), each one tap from there.
/// VoiceOver reads it as one element, "3 alerts", with an action for each
/// alert that opens it, so every alert is still one step away. Nothing is
/// drawn where there is no alert.
struct AlertsPill: View {
    let model: WorldModel
    let showsCount: Bool
    /// The layout it is drawn in, which its region says.
    let layout: HUDLayout
    @Environment(\.palette) private var palette

    /// How many alerts there are, in words: "1 alert", "3 alerts".
    nonisolated static func spoken(_ count: Int) -> String {
        count == 1 ? "1 alert" : "\(count) alerts"
    }

    /// How many alerts' icons the pill draws: the most urgent, at most
    /// three.
    nonisolated static let shownIcons = 3

    var body: some View {
        let alerts = model.alerts
        if let worst = alerts.first {
            Button {
                model.openJump(alerts: true)
            } label: {
                HStack(spacing: 6) {
                    ForEach(alerts.prefix(Self.shownIcons)) { alert in
                        Image(systemName: AlertBar.symbol(alert.kind))
                            .foregroundStyle(palette.severity(alert.severity))
                    }
                    if showsCount {
                        Text(Self.spoken(alerts.count))
                    }
                }
                .font(.callout.weight(.medium))
                .padding(.horizontal, 12)
                .padding(.vertical, 7)
                .hudGlassTarget()
            }
            .buttonStyle(.plain)
            .hudGlass(tint: palette.severity(worst.severity).opacity(0.25), interactive: true)
            .fixedSize()
            .help(alerts.map { Display.message($0.title) }.joined(separator: "\n"))
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(Self.spoken(alerts.count))
            .accessibilityAddTraits(.isButton)
            .accessibilityAction { model.openJump(alerts: true) }
            .accessibilityActions {
                ForEach(alerts) { alert in
                    Button(Display.message(alert.title)) { model.open(alert) }
                }
            }
            .hudRegion(model, "alerts", layout: layout)
        }
    }
}

private struct AlertLabelStyle: LabelStyle {
    let showsTitle: Bool

    func makeBody(configuration: Configuration) -> some View {
        HStack(spacing: 6) {
            configuration.icon
            if showsTitle { configuration.title }
        }
    }
}

/// The keyboard: ⌘K jumps; Esc closes the palette, then FarCast's menu, or
/// goes out one level, from an app to its repo, its instance, then the
/// whole world; 0 shows the world; Space goes to the next alert; F opens or
/// closes the FarCast menu of the instance in view.
private struct KeyboardShortcuts: View {
    let model: WorldModel

    var body: some View {
        ZStack {
            Button("Jump to…") { model.openJump(alerts: false) }
                .keyboardShortcut("k", modifiers: .command)
            Button("Back out") { model.escape() }
                .keyboardShortcut(.escape, modifiers: [])
            Button("Whole world") {
                model.focus = nil
                model.fly(to: .world)
            }
            .keyboardShortcut("0", modifiers: [])
            .disabled(model.isPalettePresented)
            Button("Next alert") { model.openNextAlert() }
                .keyboardShortcut(.space, modifiers: [])
                .disabled(model.isPalettePresented)
            Button("FarCast") {
                if let id = model.currentInstanceID { model.toggleFarCast(id) }
            }
            .keyboardShortcut("f", modifiers: [])
            .disabled(model.isPalettePresented)
        }
        .frame(width: 0, height: 0)
        .opacity(0)
        .accessibilityHidden(true)
    }
}
