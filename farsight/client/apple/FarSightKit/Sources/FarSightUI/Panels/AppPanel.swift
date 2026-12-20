import SwiftUI
import FarSightCore

/// How much a FarCast card shows, by the camera's scale and the width it is
/// drawn at (`MapLevels`), as an application's panel does (`AppLevel`): the
/// full card from `MapLevels.full`, the scale an app's panel turns full at;
/// a glance where it is drawn at least an app's glance width on a screen
/// `screenWidth` points wide (`MapLevels.glanceWidth`); a marker below. A
/// card has no still frame: it is drawn by the client, not a page. Its
/// height is its content's, so its width alone counts.
nonisolated enum PanelLevel: Equatable {
    case marker
    case glance
    case full

    static func card(scale: CGFloat, drawnWidth: CGFloat, screenWidth: CGFloat) -> PanelLevel {
        if scale >= MapLevels.full - 1e-9 { return .full }
        return drawnWidth >= MapLevels.glanceWidth(screenWidth: screenWidth) ? .glance : .marker
    }
}

/// How much an application's panel shows, by the camera's scale and the
/// size it is drawn at (`MapLevels`): the full panel from `MapLevels.full`;
/// a still frame of its page from `MapLevels.still`, where it is drawn at
/// least `MapLevels.stillLeastWidth` wide; a glance where it is drawn wide
/// and tall enough for its name, state and cost, on a screen
/// `screenWidth` points wide (`MapLevels.glanceWidth`); a marker below.
/// Both sides count, so a short panel never shows a glance whose lines are
/// cut.
nonisolated enum AppLevel: Equatable {
    case marker
    case glance
    case still
    case full

    init(scale: CGFloat, drawn: CGSize, screenWidth: CGFloat) {
        if scale >= MapLevels.full - 1e-9 {
            self = .full
        } else if scale >= MapLevels.still - 1e-9, drawn.width >= MapLevels.stillLeastWidth {
            self = .still
        } else if drawn.width >= MapLevels.glanceWidth(screenWidth: screenWidth), drawn.height >= MapLevels.glanceLeastHeight {
            self = .glance
        } else {
            self = .marker
        }
    }
}

/// Where a marker's name is drawn: under the marker while the gap drawn
/// between two cells (`MapMetrics.cellGap` at the scale) is at least 16
/// points, so it does not reach the next row, and the room drawn under the
/// marker's foot, `below`, holds it clear of whatever stands there (`Room`);
/// else inside the marker where the marker is at least 34 × 20 points; else
/// nowhere. The name under a marker runs to 14 points below its foot, and
/// no line is drawn within 2 points of a name, so it needs 16.
nonisolated enum MarkerNamePlace: Equatable {
    case under
    case inside
    case none

    /// How far below a marker's foot its name reaches, with the margin no
    /// line is drawn in round a name, in points.
    static let underReach: CGFloat = 16

    /// How far a line drawn over the panels reaches either side of where it
    /// runs, its casing included, in points: half of the widest line, a
    /// lifted one, and its casing.
    static let lineReach: CGFloat = (2 * 1.4 + ConnectionLayer.casingWidth) / 2

    init(cellGap: CGFloat, marker: CGSize, below: CGFloat = .infinity) {
        if cellGap >= Self.underReach, below >= Self.underReach {
            self = .under
        } else if marker.width >= 34, marker.height >= 20 {
            self = .inside
        } else {
            self = .none
        }
    }

    /// What stands under an app's panel, across its width, in world units
    /// from its foot: the nearest frame border, panel, header or card, and
    /// the nearest line running level there, each within `Room.reach` of
    /// it.
    struct Room: Equatable {
        /// The nearest border of a group's frame or a wall (a header band
        /// starts at its frame's border), another panel, a host's or a
        /// device's card.
        var frames: CGFloat
        /// The nearest line where it runs level, as the lines bundled in a
        /// street do. A line that rises into the marker or leaves it passes
        /// under its name, as lines pass under every name
        /// (`ConnectionLayer`), and does not count.
        var lines: CGFloat

        /// How far under the panel's foot the room is looked for, as a
        /// share of the map's shorter side: a name never needs more.
        static let reach: CGFloat = 0.5

        /// The room drawn at `scale`, in points: to the nearest thing, a
        /// line's by its nearer edge (`lineReach`).
        func drawn(at scale: CGFloat) -> CGFloat {
            min(frames * scale, lines * scale - MarkerNamePlace.lineReach)
        }
    }

    /// The room under each app's panel (`Room`), by app id, on the map laid
    /// out as `geometry` and `routes` say. Worked out on every new layout,
    /// a new viewport's included, so the lines' points are sorted down the
    /// map once and each panel looks only at those within `Room.reach`
    /// under its foot: a point farther down leaves the room at the reach.
    static func rooms(geometry: WorldGeometry, routes: [String: Route]) -> [String: Room] {
        let reach = Room.reach * geometry.metrics.u
        // What can stand under a panel: every group's frame, every wall,
        // every panel, host and device, by its rect; and every line, by
        // points along it.
        let frames = geometry.groups.values.map(\.frame) + geometry.territories.values.map(\.frame)
        let cards = Array(geometry.apps.values) + Array(geometry.hosts.values) + Array(geometry.devices.values)
        let points = levelPoints(routes).sorted { $0.y < $1.y }
        var rooms: [String: Room] = [:]
        for (id, panel) in geometry.apps {
            let foot = panel.maxY
            let across = { (lo: CGFloat, hi: CGFloat) in hi > panel.minX && lo < panel.maxX }
            var room = Room(frames: reach, lines: reach)
            for frame in frames where across(frame.minX, frame.maxX) {
                for edge in [frame.minY, frame.maxY] where edge >= foot {
                    room.frames = min(room.frames, edge - foot)
                }
            }
            for card in cards where card != panel && card.minY >= foot && across(card.minX, card.maxX) {
                room.frames = min(room.frames, card.minY - foot)
            }
            // The first point at the foot or under it, then each down to
            // the reach.
            var low = 0, high = points.count
            while low < high {
                let mid = (low + high) / 2
                if points[mid].y < foot - 1e-9 { low = mid + 1 } else { high = mid }
            }
            for point in points[low...] {
                guard point.y - foot < reach else { break }
                if point.x >= panel.minX, point.x <= panel.maxX {
                    room.lines = min(room.lines, max(point.y - foot, 0))
                }
            }
            rooms[id] = room
        }
        return rooms
    }

    /// Every line's level stretches, by the middles of its short steps,
    /// 24 a segment, that run more across than down.
    static func levelPoints(_ routes: [String: Route]) -> [CGPoint] {
        routes.values.flatMap { route in
            route.segments.flatMap { segment in
                (0..<24).compactMap { k -> CGPoint? in
                    let p = segment.point(at: CGFloat(k) / 24), q = segment.point(at: CGFloat(k + 1) / 24)
                    guard abs(q.y - p.y) < abs(q.x - p.x) else { return nil }
                    return CGPoint(x: (p.x + q.x) / 2, y: (p.y + q.y) / 2)
                }
            }
        }
    }
}

/// One application's place on the map. How much it shows depends on the
/// camera's scale and how large it is drawn (`AppLevel`): far away, a
/// marker; nearer, a glance — name, status, cost — or a still frame of its
/// page with a name tag; close, the app itself, live or showing its last
/// frame, its title bar over its page. It draws applications only:
/// FarCast's own components have no panel, and each instance's FarCast
/// button says them.
///
/// Its page is laid out at the panel's size, told the page insets, and
/// only ever scaled (`pageLayout`).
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
    /// How much it shows, from the scale, the drawn size and the screen's
    /// width (`AppLevel`).
    let level: AppLevel
    /// The panel's size in layout points, the map's (`MapMetrics.panel`).
    let panel: CGSize
    /// What its page is told the HUD covers (`WorldModel.pageInsets`).
    let pageInsets: EdgeInsets
    /// Whether it is the active app (`WorldModel.activeApp(at:)`): at one to
    /// one, filling the viewport, it is drawn with no corners, border or
    /// title bar.
    var isActive = false
    let model: WorldModel
    @Environment(\.palette) private var palette

    static let titleBarHeight: CGFloat = 32

    /// The size an app's page is laid out at and the insets it is told: the
    /// panel's size, `panel`, and `insets`, the page insets, whatever the
    /// level, the rect it is drawn in, the scale, or whether the title bar
    /// is drawn, which lies over the page and takes no part in its layout.
    /// So a zoom only ever scales a page, and only a new panel size or new
    /// insets lay it out again. A glance and a marker draw no page.
    static func pageLayout(
        level: AppLevel, drawn: CGRect, scale: CGFloat, panel: CGSize, insets: EdgeInsets, isActive: Bool
    ) -> (size: CGSize, insets: EdgeInsets) {
        (panel, insets)
    }

    var body: some View {
        Group {
            switch level {
            case .marker: marker
            case .glance: glance
            case .still: still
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
                if markerName == .under {
                    Text(Display.name(app.name))
                        .font(.system(size: 10, weight: .medium))
                        .foregroundStyle(palette.text)
                        .fixedSize()
                        // Before the offset, so the frame moves with the name.
                        .mapName()
                        .offset(y: 14)
                }
            }
            .overlay {
                if markerName == .inside {
                    Text(Display.name(app.name))
                        .font(.system(size: 10, weight: .medium))
                        .foregroundStyle(palette.text)
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .mapName()
                        .frame(maxWidth: max(rect.width - 4, 1))
                }
            }
            .contentShape(Rectangle())
            .onTapGesture { model.tapApp(app.id) }
    }

    private var markerName: MarkerNamePlace {
        MarkerNamePlace(cellGap: model.metrics.cellGap * scale, marker: rect.size, below: model.nameRooms[app.id]?.drawn(at: scale) ?? .infinity)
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
        .onTapGesture { model.tapApp(app.id) }
    }

    /// The page, laid out at the panel's size and scaled to the rect, with
    /// the title bar over its top edge, 32 points tall on screen at every
    /// zoom; the active app's page alone, its corners square and with no
    /// border.
    private var full: some View {
        ZStack(alignment: .top) {
            surface
            if !isActive { titleBar }
        }
        .frame(width: rect.width, height: rect.height)
        .clipShape(shape)
        .overlay {
            if !isActive { shape.strokeBorder(borderColor, style: StrokeStyle(lineWidth: borderWidth, dash: dash)) }
        }
        // One shadow, the panel's own, cast outside it: not one under each
        // of its pieces, which would lay the title bar's over the page.
        .compositingGroup()
        .shadow(color: .black.opacity(isFocused ? 0.5 : 0.3), radius: isFocused ? 24 : 10, y: 6)
    }

    /// The page drawn whole, laid out and scaled as a full panel's is
    /// (`pageLayout`), as its last frame is drawn: never live, so
    /// desaturated. A name tag stands at its top left in place of the title
    /// bar, and is the handle that moves the app, as a glance's name band
    /// is. The page takes no input: a tap anywhere on the panel activates
    /// the app (`WorldModel.tapApp`), and the rest of it pans the map like
    /// empty space does.
    private var still: some View {
        ZStack {
            page
                .saturation(app.isIllustrative ? 1 : 0.3)
            switch app.state {
            case .stopped, .notDeployed:
                // The stopped veil's mark alone: its words would be drawn
                // too small to read.
                palette.ground.opacity(0.55)
                Image(systemName: app.state == .stopped ? "pause.circle" : "circle.dashed")
                    .font(.system(size: min(max(30 * model.metrics.unit * scale, 12), 20), weight: .semibold))
                    .foregroundStyle(palette.text)
            case .running, .starting, .unknown:
                EmptyView()
            }
        }
        .frame(width: rect.width, height: rect.height)
        .clipShape(shape)
        .overlay(alignment: .topLeading) { nameTag }
        .overlay(shape.strokeBorder(borderColor, style: StrokeStyle(lineWidth: borderWidth, dash: dash)))
        .contentShape(shape)
        .onTapGesture { model.tapApp(app.id) }
    }

    /// A still frame's name tag: the app's state dot and name, 11 points,
    /// on a chip 20 points tall, 6 points in from the frame's top left, and
    /// no wider than the frame less 6 points a side.
    private var nameTag: some View {
        HStack(spacing: 5) {
            Circle().fill(stateColor).frame(width: 7, height: 7)
            Text(Display.name(app.name))
                .font(.system(size: 11, weight: .semibold))
                .foregroundStyle(palette.text)
                .lineLimit(1)
                .truncationMode(.tail)
        }
        .padding(.horizontal, 8)
        .frame(height: 20)
        .background(palette.panelBar.opacity(0.86), in: Capsule())
        .overlay(Capsule().strokeBorder(palette.panelStroke.opacity(0.6), lineWidth: 1))
        .mapName()
        .contentShape(Capsule())
        .moveHandle(model, .app(app.id))
        .frame(maxWidth: max(rect.width - 12, 1), alignment: .leading)
        .padding(6)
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
        .onTapGesture { model.tapApp(app.id) }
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

    /// The page sketch, laid out as `pageLayout` says and drawn at the
    /// camera's scale in the panel's rect.
    private var page: some View {
        let layout = Self.pageLayout(level: level, drawn: rect, scale: scale, panel: panel, insets: pageInsets, isActive: isActive)
        return PageSketch(
            plan: PageSketch.plan(seed: app.id, size: layout.size, insets: layout.insets),
            illustrative: app.isIllustrative,
            scale: scale
        )
    }

    /// The full panel's page, under its title bar: a stopped or not
    /// deployed app's veiled, its state centred in the page's content, and
    /// the placeholder's caption at the content's foot, so neither lies
    /// under the HUD's bands.
    private var surface: some View {
        let layout = Self.pageLayout(level: level, drawn: rect, scale: scale, panel: panel, insets: pageInsets, isActive: isActive)
        let laid = PageSketch.content(size: layout.size, insets: layout.insets)
        let content = CGRect(x: laid.minX * scale, y: laid.minY * scale, width: max(laid.width * scale, 1), height: max(laid.height * scale, 1))
        return ZStack {
            page
            switch app.state {
            case .stopped, .notDeployed:
                palette.ground.opacity(0.55)
                Label(statusLine, systemImage: app.state == .stopped ? "pause.circle" : "circle.dashed")
                    .font(.system(size: min(max(30 * model.metrics.unit * scale, 12), 20), weight: .semibold))
                    .foregroundStyle(palette.text)
                    .frame(width: content.width, height: content.height)
                    .position(x: content.midX, y: content.midY)
            case .running, .starting, .unknown:
                EmptyView()
            }
            if content.height > 120 {
                Text(app.isIllustrative
                    ? "illustrative · not a deployment, and it has no UI"
                    : "placeholder · \(Display.name(app.name))'s own web UI is drawn here once tiles exist")
                    .font(.system(size: 10))
                    .foregroundStyle(palette.tertiaryText)
                    .padding(8)
                    .frame(width: content.width, height: content.height, alignment: .bottomLeading)
                    .position(x: content.midX, y: content.midY)
            }
        }
        .frame(width: rect.width, height: rect.height)
        .saturation(isLive || app.isIllustrative ? 1 : 0.3)
        .clipped()
        .contentShape(Rectangle())
        .onTapGesture { model.tapApp(app.id) }
    }

    // MARK: - Appearance

    /// The panel's shape: square for the active app, which fills the
    /// viewport.
    private var shape: RoundedRectangle {
        RoundedRectangle(cornerRadius: isActive ? 0 : Self.cornerRadius(scale: scale, unit: model.metrics.unit), style: .continuous)
    }

    /// A glance's and a full panel's corner radius at `scale`: 40 units
    /// (`MapMetrics.unit`), between 4 and 18 points. A FarCast card's is
    /// the same.
    static func cornerRadius(scale: CGFloat, unit: CGFloat) -> CGFloat {
        min(max(40 * unit * scale, 4), 18)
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
/// on the panel bar: its dot, its name, what it belongs to (an app's
/// namespace, a card's role), then `trailing` at its end, `leadingPadding`
/// and `trailingPadding` points in from its ends (12 each unless given: a
/// card spans the screen, so its bar keeps clear of the side safe areas).
/// An app's bar is 32 points on screen at every zoom; a card's is part of
/// the card and scales with it. Where it is short of room, what it belongs
/// to is cut first, then what of `trailing` has no higher layout priority
/// than 0; its name last.
struct PanelTitleBar<Trailing: View>: View {
    let dot: Color
    let name: String
    let detail: String
    var leadingPadding: CGFloat = 12
    var trailingPadding: CGFloat = 12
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
        .padding(.leading, leadingPadding)
        .padding(.trailing, trailingPadding)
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
