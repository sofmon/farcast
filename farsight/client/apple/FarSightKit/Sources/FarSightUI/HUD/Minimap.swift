import SwiftUI
import FarSightCore

/// The whole world, small, with the viewport drawn on it, and, where
/// FarCast's most urgent problem in an instance ranks 1 to 5, a dot in its
/// colour at the instance's top right, where its FarCast button is. Tap to
/// go there; drag to sweep the camera across. Every app's mark is at least
/// 3 × 3 points (`MinimapFit.mark`), so in a large world marks can overlap:
/// everything is drawn in the world's order, never a dictionary's, so they
/// overlap the same way each time.
///
/// It folds (`WorldModel.widgetExpanded`): open, a round button in its top
/// right corner, over the map, folds it; folded, it is a bar as wide as
/// the open minimap and as tall as the folded Connections legend, its
/// title row the legend's (`WidgetTitle`), reading "Minimap", and a tap
/// anywhere on it opens it. Both forms are one glass and report one region
/// (`hudRegion`), so the region stays recorded across a fold.
struct Minimap: View {
    let model: WorldModel
    /// The layout the HUD draws it in: the one whose choice it shows
    /// (`WorldModel.expandedWidgets`).
    let layout: HUDLayout
    let size: CGSize
    @Environment(\.palette) private var palette

    /// The open minimap's padding round its map.
    static let padding: CGFloat = 10

    /// How far the fold button stands in from the open minimap's top and
    /// right edges, and how large it is across, in points.
    static let foldInset: CGFloat = 6
    static let foldSize: CGFloat = 28

    /// The FarCast dot for a territory drawn at `mapped`: 5 points across,
    /// 3 points in from its top right corner.
    nonisolated static func cornerDot(_ mapped: CGRect) -> CGRect {
        CGRect(x: mapped.maxX - 3 - 5, y: mapped.minY + 3, width: 5, height: 5)
    }

    /// What the minimap marks for the world `model` holds, in `fit`'s
    /// points, each in the order it is drawn, the world's: every app's
    /// mark (`MinimapFit.mark`), by app, in `WorldModel.appOrder`; then
    /// every host's and every device's, in the world's lists.
    static func marks(_ model: WorldModel, fit: MinimapFit) -> (apps: [(app: Application, rect: CGRect)], hosts: [CGRect], devices: [CGRect]) {
        let geometry = model.geometry
        return (
            model.appOrder.compactMap { app in geometry.apps[app.id].map { (app, fit.mark($0)) } },
            model.world.hosts.compactMap { geometry.hosts[$0.id].map(fit.map) },
            model.world.devices.compactMap { geometry.devices[$0.id].map(fit.map) }
        )
    }

    var body: some View {
        // One container, so one glass and one region whichever form is
        // drawn: the region's token survives the fold.
        VStack(spacing: 0) {
            if model.widgetExpanded(.minimap, in: layout) {
                map
                    .padding(Self.padding)
                    // A sibling of the map over its top right corner, never
                    // inside it, so a press on it never reaches the map's
                    // drag, which moves the camera.
                    .overlay(alignment: .topTrailing) { foldButton }
                    .transition(OpacityTransition())
            } else {
                bar
                    .transition(OpacityTransition())
            }
        }
        .hudGlass(in: RoundedRectangle(cornerRadius: 20, style: .continuous))
        .hudRegion(model, "minimap")
    }

    /// The open minimap's fold button: a chevron pointing down in a small
    /// round button. It takes a press in a circle `foldInset` wider each
    /// way than the one drawn, 40 points across, as the approved mockup's
    /// does, the inset inside the button: a near miss folds the minimap
    /// rather than reaching the map round it, which moves the camera.
    private var foldButton: some View {
        Button {
            model.toggleWidget(.minimap, in: layout)
        } label: {
            Image(systemName: "chevron.down")
                .font(.caption.weight(.semibold))
                .frame(width: Self.foldSize, height: Self.foldSize)
                .background(Circle().fill(.black.opacity(0.55)))
                .overlay(Circle().strokeBorder(.white.opacity(0.2), lineWidth: 1))
                .padding(Self.foldInset)
                .contentShape(Circle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Collapse minimap")
        .help("Collapse minimap")
    }

    /// The folded minimap: the legend's title row, reading "Minimap", as
    /// wide as the open minimap, its padding included, and a tap anywhere
    /// on it opens it.
    private var bar: some View {
        Button {
            model.toggleWidget(.minimap, in: layout)
        } label: {
            WidgetTitle(title: "Minimap", expanded: false)
                .padding(WidgetTitle.padding)
                .frame(width: size.width + 2 * Self.padding)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Minimap")
        .accessibilityValue("collapsed")
        .accessibilityHint("Expands the minimap")
    }

    /// The open minimap's map, which runs a timeline only during a flight,
    /// so its viewport follows the camera's flight.
    private var map: some View {
        let palette = self.palette
        return TimelineView(.animation(minimumInterval: nil, paused: model.flight == nil)) { timeline in
            let camera = model.camera(at: timeline.date)
            let fit = MinimapFit(bounds: model.geometry.bounds, size: size, unit: model.geometry.metrics.unit)
            Canvas { context, _ in
                let geometry = model.geometry
                for instance in model.world.instances {
                    guard let territory = geometry.territories[instance.id] else { continue }
                    let rect = fit.map(territory.frame)
                    let wall = RoundedRectangle(cornerRadius: 3, style: .continuous).path(in: rect)
                    context.fill(wall, with: .color(palette.territory))
                    context.stroke(wall, with: .color(palette.wall), lineWidth: 1)
                }
                let marks = Self.marks(model, fit: fit)
                for (app, rect) in marks.apps {
                    let id = app.id
                    let color: Color =
                        if model.focus == id { palette.focus }
                        else if let alert = model.alert(for: id) { palette.severity(alert.severity) }
                        else if app.isIllustrative { palette.illustrative }
                        else {
                            // Small, a running app is drawn quietly; any other
                            // state in its own colour, an unread one fainter.
                            switch app.state {
                            case .running: palette.secondaryText
                            case .unknown: palette.tertiaryText
                            case .starting, .stopped, .notDeployed: palette.state(app.state)
                            }
                        }
                    context.fill(Path(rect), with: .color(color.opacity(0.85)))
                }
                for rect in marks.hosts {
                    context.fill(Path(rect), with: .color(palette.observed.opacity(0.35)))
                }
                for rect in marks.devices {
                    context.fill(Path(rect), with: .color(palette.focus.opacity(0.35)))
                }
                // Over the apps, so none covers it.
                for instance in model.world.instances {
                    if let territory = geometry.territories[instance.id], let worst = model.glances[instance.id]?.worst {
                        context.fill(Path(ellipseIn: Self.cornerDot(fit.map(territory.frame))), with: .color(palette.tone(worst)))
                    }
                }
                let view = fit.map(camera.visibleWorld(in: model.viewport)).intersection(CGRect(origin: .zero, size: size).insetBy(dx: -1, dy: -1))
                if !view.isNull {
                    context.stroke(Path(roundedRect: view, cornerRadius: 2), with: .color(.white.opacity(0.9)), lineWidth: 1.5)
                }
            }
            .frame(width: size.width, height: size.height)
            .contentShape(Rectangle())
            .gesture(
                // The touch-down glides there; the sweep after it follows the
                // finger. Nothing is kept between gestures, so none can stick.
                // Folded, the map takes none: as it fades out it still takes
                // a press, wherever the bar does not stand
                // (`WidgetFoldTests.clicks`).
                DragGesture(minimumDistance: 0)
                    .onChanged { value in
                        guard model.widgetExpanded(.minimap, in: layout) else { return }
                        model.look(at: fit.unmap(value.location), animated: value.translation == .zero)
                    }
            )
        }
        .accessibilityLabel("Minimap")
        .accessibilityHint("Tap a place to move the camera there")
    }
}

/// The world's bounds fitted into the minimap, keeping proportions, with a
/// margin of 200 units (`MapMetrics.unit`) round them.
nonisolated struct MinimapFit {
    let origin: CGPoint
    let scale: CGFloat
    let offset: CGPoint

    /// The least width and height of an app's mark, in points.
    static let leastMark: CGFloat = 3

    init(bounds: CGRect, size: CGSize, unit: CGFloat) {
        let margin = 200 * unit
        let world = bounds.isNull ? CGRect(x: 0, y: 0, width: 1, height: 1) : bounds.insetBy(dx: -margin, dy: -margin)
        scale = min(size.width / world.width, size.height / world.height)
        origin = world.origin
        offset = CGPoint(x: (size.width - world.width * scale) / 2, y: (size.height - world.height * scale) / 2)
    }

    func map(_ rect: CGRect) -> CGRect {
        CGRect(
            x: (rect.minX - origin.x) * scale + offset.x,
            y: (rect.minY - origin.y) * scale + offset.y,
            width: max(rect.width * scale, 1),
            height: max(rect.height * scale, 1)
        )
    }

    /// An app's mark for its panel, `rect`: the panel mapped, grown about
    /// its mapped centre to at least `leastMark` points each way, so a
    /// mark in a large world is never too small to see.
    func mark(_ rect: CGRect) -> CGRect {
        let centre = CGPoint(x: (rect.midX - origin.x) * scale + offset.x, y: (rect.midY - origin.y) * scale + offset.y)
        let width = max(rect.width * scale, Self.leastMark), height = max(rect.height * scale, Self.leastMark)
        return CGRect(x: centre.x - width / 2, y: centre.y - height / 2, width: width, height: height)
    }

    func unmap(_ point: CGPoint) -> CGPoint {
        CGPoint(x: (point.x - offset.x) / scale + origin.x, y: (point.y - offset.y) / scale + origin.y)
    }
}
