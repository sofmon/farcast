import SwiftUI
import FarSightCore

/// Which lines are drawn, and what each kind of line means.
struct ConnectionLegend: View {
    @Bindable var model: WorldModel
    @State private var expanded: Bool
    /// Narrow: the filter's segments get short titles.
    let compact: Bool
    @Environment(\.palette) private var palette

    init(model: WorldModel, startsExpanded: Bool, compact: Bool = false) {
        self.model = model
        self.compact = compact
        _expanded = State(initialValue: startsExpanded)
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
        #if os(macOS)
        // As wide as the filter, which is never squeezed (`filter`).
        LegendColumn(spacing: 10) { rows }
            .padding(14)
            .hudGlass(in: RoundedRectangle(cornerRadius: 22, style: .continuous))
        #else
        VStack(alignment: .leading, spacing: 10) { rows }
            .padding(14)
            // Up to 290 wide; narrower when the row beside it needs the room.
            .frame(minWidth: 0, maxWidth: 290, alignment: .leading)
            .hudGlass(in: RoundedRectangle(cornerRadius: 22, style: .continuous))
        #endif
    }

    @ViewBuilder private var rows: some View {
        Button {
            withAnimation(.smooth(duration: 0.25)) { expanded.toggle() }
        } label: {
            HStack {
                Text("Connections").font(.headline)
                Spacer()
                Image(systemName: "chevron.down")
                    .rotationEffect(.degrees(expanded ? 0 : 180))
                    .foregroundStyle(.secondary)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)

        filter

        if expanded {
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

    /// Which lines are drawn. On the Mac it is laid out at its own width:
    /// an NSSegmentedControl given less than that draws its segments at
    /// their own width all the same once it is clicked, past its frame and
    /// out of the legend. "Boundary" is "Wall" where the row leaves no
    /// room for it.
    @ViewBuilder private var filter: some View {
        #if os(macOS)
        ViewThatFits(in: .horizontal) {
            picker(boundary: "Boundary").fixedSize(horizontal: true, vertical: false)
            picker(boundary: "Wall").fixedSize(horizontal: true, vertical: false)
        }
        .layoutValue(key: SetsLegendWidth.self, value: true)
        #else
        picker(boundary: compact ? "Wall" : "Boundary")
        #endif
    }

    private func picker(boundary: String) -> some View {
        Picker("Connections", selection: $model.filter) {
            Text("All").tag(ConnectionFilter.all)
            Text(boundary).tag(ConnectionFilter.boundary)
                .accessibilityLabel("Boundary")
            Text("Inside").tag(ConnectionFilter.inside)
            Text("Off").tag(ConnectionFilter.off)
        }
        .pickerStyle(.segmented)
        .labelsHidden()
    }
}

/// Marks the row whose width the legend takes (`LegendColumn`).
nonisolated struct SetsLegendWidth: LayoutValueKey {
    static let defaultValue = false
}

/// The legend's rows, top to bottom, `spacing` apart, as wide as the row
/// marked `SetsLegendWidth` is for what the legend is offered; every other
/// row is offered that width, so the entries wrap to the filter. With no
/// row marked, as wide as it is offered, or its widest row's own width.
struct LegendColumn: Layout {
    var spacing: CGFloat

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
