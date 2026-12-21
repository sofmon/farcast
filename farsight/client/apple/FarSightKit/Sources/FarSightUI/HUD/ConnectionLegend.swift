import SwiftUI
import FarSightCore

/// Which lines are drawn, and what each kind of line means. Open, its title
/// row, the filter and the kinds of line; folded, its title row alone, in
/// every layout, as wide as it is open, so only its top moves
/// (`WorldModel.widgetExpanded`).
struct ConnectionLegend: View {
    @Bindable var model: WorldModel
    /// The layout the HUD draws it in: the one whose choice it shows
    /// (`WorldModel.expandedWidgets`). In the compact one the filter's
    /// segments get short titles.
    let layout: HUDLayout
    @Environment(\.palette) private var palette

    init(model: WorldModel, layout: HUDLayout = .regular) {
        self.model = model
        self.layout = layout
    }

    /// Each kind of line the map draws, and what it means. The tunnel's and
    /// the keepers' lines end inside the instance, past FatLine's IN gate;
    /// storage and the watch are not drawn, so they have no row.
    static let entries: [(String, Connection.Kind, Connection.Evidence)] = [
        ("counted by FatLine", .egress, .observed),
        // True whether or not the network was read: a line only declared
        // has had no use counted, which is not the same as none.
        ("declared, no use counted", .egress, .declared),
        ("refused at the wall", .egress, .denied),
        ("your tunnel, mutual TLS, ends at FatLine", .tunnel, .observed),
        ("keeper, via FatLine to DataSphere's keyholder only", .keeper, .observed),
        ("decided, not built (illustrative), e.g. app to app via FatLine", .appToApp, .planned),
    ]

    var body: some View {
        let expanded = model.widgetExpanded(.legend, in: layout)
        #if os(macOS)
        // As wide as the filter, which is never squeezed (`filter`); folded,
        // the filter not drawn, as wide as it would be (`filterWidths`).
        LegendColumn(spacing: 10, filter: expanded ? nil : Self.filterWidths) { rows(expanded: expanded) }
            .padding(WidgetTitle.padding)
            .hudGlass(in: RoundedRectangle(cornerRadius: 22, style: .continuous))
        #else
        VStack(alignment: .leading, spacing: 10) { rows(expanded: expanded) }
            .padding(WidgetTitle.padding)
            // Up to 290 wide; narrower when the row beside it needs the
            // room. Its title row takes the width it is offered, so it is
            // as wide folded as open.
            .frame(minWidth: 0, maxWidth: 290, alignment: .leading)
            .hudGlass(in: RoundedRectangle(cornerRadius: 22, style: .continuous))
        #endif
    }

    @ViewBuilder private func rows(expanded: Bool) -> some View {
        Button {
            model.toggleWidget(.legend, in: layout)
        } label: {
            WidgetTitle(title: "Connections", expanded: expanded)
        }
        .buttonStyle(.plain)
        .accessibilityValue(expanded ? "expanded" : "collapsed")

        if expanded {
            filter
                .transition(OpacityTransition())
                #if os(macOS)
                .layoutValue(key: SetsLegendWidth.self, value: true)
                #endif

            VStack(alignment: .leading, spacing: 7) {
                ForEach(Self.entries, id: \.0) { title, kind, evidence in
                    HStack(spacing: 10) {
                        LineSwatch(style: EdgeStyle(Connection(
                            id: title, from: .app(""), to: .app(""), kind: kind, evidence: evidence, label: ""
                        ), palette: palette), refused: evidence == .denied, arrival: kind == .tunnel)
                        .frame(width: 34, height: 12)
                        Text(title)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            .transition(OpacityTransition())
        }
    }

    /// Which lines are drawn, drawn only while the legend is open. On the
    /// Mac it is laid out at its own width: an NSSegmentedControl given
    /// less than that draws its segments at their own width all the same
    /// once it is clicked, past its frame and out of the legend. "Boundary"
    /// is "Wall" where the row leaves no room for it.
    @ViewBuilder private var filter: some View {
        #if os(macOS)
        ViewThatFits(in: .horizontal) {
            Self.picker($model.filter, boundary: "Boundary").fixedSize(horizontal: true, vertical: false)
            Self.picker($model.filter, boundary: "Wall").fixedSize(horizontal: true, vertical: false)
        }
        #else
        Self.picker($model.filter, boundary: layout == .compact ? "Wall" : "Boundary")
        #endif
    }

    private static func picker(_ selection: Binding<ConnectionFilter>, boundary: String) -> some View {
        Picker("Connections", selection: selection) {
            Text("All").tag(ConnectionFilter.all)
            Text(boundary).tag(ConnectionFilter.boundary)
                .accessibilityLabel("Boundary")
            Text("Inside").tag(ConnectionFilter.inside)
            Text("Off").tag(ConnectionFilter.off)
        }
        .pickerStyle(.segmented)
        .labelsHidden()
    }

    #if os(macOS)
    /// The filter's own widths, its Boundary form's and its Wall form's,
    /// for the folded legend, which takes the width the filter would take
    /// without drawing it (`LegendColumn.filter`), so it is as wide folded
    /// as open, and the app strip's room, and so its decision, never moves
    /// with the fold (`WorldModel.stripShown`). Measured once, off screen,
    /// each form laid out as `filter` lays it out, at its own width, by the
    /// platform's hosting controller with no window
    /// (`FarCastCard.size(of:proposed:)`): so the folded legend holds no
    /// control, drawn or hidden, that a click, Tab under full keyboard
    /// access or VoiceOver could reach, and the window holds no filter
    /// while it is folded (`LegendFilterTests`). The Mac's control font does
    /// not change in a session.
    static let filterWidths = LegendColumn.FilterWidths(boundary: ownWidth(boundary: "Boundary"), wall: ownWidth(boundary: "Wall"))

    /// The filter's own width with `boundary` for its Boundary segment's
    /// title, measured off screen (`filterWidths`).
    private static func ownWidth(boundary: String) -> CGFloat {
        FarCastCard.size(
            of: picker(.constant(.all), boundary: boundary).fixedSize(horizontal: true, vertical: false),
            proposed: CGSize(width: 10_000, height: 10_000)
        ).width
    }
    #endif
}

/// A bottom widget's title row: its name, and at its trailing end a chevron
/// pointing down while the widget is open and up while it is folded. The
/// Connections legend's title row and the folded minimap's bar are both
/// this row, padded alike (`padding`), so the two folded bars are one
/// height by construction, and their tops line up in the foot's
/// bottom-aligned row. Its name keeps to one line at every text size,
/// tightened and then cut short where the row has no room for it, never
/// wrapped: the compact minimap's bar leaves "Minimap" 102 points, and a
/// name that wrapped there, from one size over the default up, would make
/// that bar taller than the legend's beside it (`WidgetFoldTests`). The
/// button the row labels carries the whole name for VoiceOver.
struct WidgetTitle: View {
    let title: String
    let expanded: Bool

    /// The padding round a widget's title row, and round all of the
    /// legend, open or folded.
    static let padding: CGFloat = 14

    var body: some View {
        HStack {
            Text(title).font(.headline).lineLimit(1).allowsTightening(true)
            Spacer()
            Image(systemName: "chevron.down")
                .rotationEffect(.degrees(expanded ? 0 : 180))
                .foregroundStyle(.secondary)
        }
        .contentShape(Rectangle())
    }
}

/// Marks the row whose width the legend takes (`LegendColumn`).
nonisolated struct SetsLegendWidth: LayoutValueKey {
    static let defaultValue = false
}

/// The legend's rows, top to bottom, `spacing` apart, as wide as the row
/// marked `SetsLegendWidth` is for what the legend is offered; every other
/// row is offered that width, so the entries wrap to the filter. With no
/// row marked, as wide as `filter` says the filter would be, where it is
/// given, as in the folded legend, which does not draw the filter; else as
/// wide as it is offered, or its widest row's own width.
struct LegendColumn: Layout {
    /// The filter's own widths, its two forms', for a column that does not
    /// hold it (`ConnectionLegend.filterWidths`).
    nonisolated struct FilterWidths: Equatable, Sendable {
        var boundary: CGFloat
        var wall: CGFloat

        /// The width the filter takes offered `offered`, as its
        /// ViewThatFits picks a form by its own width: the Boundary form's
        /// where it fits, the Wall form's where it does not, though that
        /// may not fit either; with no width offered, the Boundary form's.
        func width(offered: CGFloat?) -> CGFloat {
            guard let offered, boundary > offered else { return boundary }
            return wall
        }
    }

    var spacing: CGFloat
    /// Where set, the widths of the filter the column is as wide as without
    /// holding it.
    var filter: FilterWidths? = nil

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = width(proposal, subviews)
        let heights = subviews.map { $0.sizeThatFits(ProposedViewSize(width: width, height: nil)).height }
        return CGSize(width: width, height: heights.reduce(0, +) + spacing * CGFloat(max(subviews.count - 1, 0)))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var y = bounds.minY
        for subview in subviews {
            let offer = ProposedViewSize(width: bounds.width, height: nil)
            let height = subview.sizeThatFits(offer).height
            subview.place(
                at: CGPoint(x: bounds.minX, y: y), anchor: .topLeading,
                proposal: ProposedViewSize(width: bounds.width, height: height)
            )
            y += height + spacing
        }
    }

    private func width(_ proposal: ProposedViewSize, _ subviews: Subviews) -> CGFloat {
        let offer = ProposedViewSize(width: proposal.width, height: nil)
        if let sizing = subviews.first(where: { $0[SetsLegendWidth.self] }) {
            return sizing.sizeThatFits(offer).width
        }
        if let filter { return filter.width(offered: proposal.width) }
        return proposal.width ?? subviews.map { $0.sizeThatFits(offer).width }.max() ?? 0
    }
}

/// A short sample of a line style, cased as the map cases it: the casings
/// first, then the line, then the refused cross. An arrival's sample runs
/// through a short band, a gate's, at 60% of its width, and ends in a small
/// arrowhead just past it, as a line into an instance does.
private struct LineSwatch: View {
    let style: EdgeStyle
    let refused: Bool
    var arrival = false
    @Environment(\.palette) private var palette

    /// The band's width, and how long the arrival's arrowhead is.
    static let band: CGFloat = 3
    static let head: CGFloat = 6

    var body: some View {
        let casing = palette.casing
        let observed = palette.observed
        Canvas { context, size in
            let y = size.height / 2
            let bandX = size.width * 0.6
            let tip = bandX + Self.band / 2 + 1 + Self.head
            var path = Path()
            path.move(to: CGPoint(x: 2.5, y: y))
            path.addLine(to: CGPoint(x: arrival ? tip - Self.head + 1 : size.width - (refused ? 6 : 2.5), y: y))
            var head = Path()
            if arrival {
                head.move(to: CGPoint(x: tip, y: y))
                head.addLine(to: CGPoint(x: tip - Self.head, y: y - Self.head / 2))
                head.addLine(to: CGPoint(x: tip - Self.head, y: y + Self.head / 2))
                head.closeSubpath()
            }
            var cross = Path()
            if refused {
                let x = size.width - 4, y = size.height / 2
                cross.move(to: CGPoint(x: x - 3.5, y: y - 3.5))
                cross.addLine(to: CGPoint(x: x + 3.5, y: y + 3.5))
                cross.move(to: CGPoint(x: x - 3.5, y: y + 3.5))
                cross.addLine(to: CGPoint(x: x + 3.5, y: y - 3.5))
            }
            context.stroke(
                path,
                with: .color(casing),
                style: StrokeStyle(lineWidth: style.width + ConnectionLayer.casingWidth, lineCap: .round)
            )
            if refused {
                context.stroke(cross, with: .color(casing), style: StrokeStyle(lineWidth: 2 + ConnectionLayer.casingWidth, lineCap: .round))
            }
            if arrival {
                context.stroke(head, with: .color(casing), style: StrokeStyle(lineWidth: ConnectionLayer.casingWidth, lineJoin: .round))
            }
            context.stroke(
                path,
                with: .color(style.color),
                style: StrokeStyle(lineWidth: style.width, lineCap: style.cap, dash: style.dash)
            )
            if refused {
                context.stroke(cross, with: .color(style.color), style: StrokeStyle(lineWidth: 2, lineCap: .round))
            }
            if arrival {
                // The gate's band over the line, as the map draws it, and
                // the head over the band.
                let band = Capsule().path(in: CGRect(x: bandX - Self.band / 2, y: 0, width: Self.band, height: size.height))
                context.fill(band, with: .color(observed.opacity(TerritoryLayer.bandOpacity)))
                context.stroke(band, with: .color(observed), lineWidth: 1)
                context.fill(head, with: .color(style.color))
            }
        }
        .accessibilityHidden(true)
    }
}
