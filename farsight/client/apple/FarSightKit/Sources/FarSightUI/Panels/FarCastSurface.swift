import SwiftUI
import FarSightCore
#if os(macOS)
import AppKit
#else
import UIKit
#endif

/// One FarCast component's page (the spec's §14.4): what its card says
/// under its title bar, laid out `width` points wide, the card's width,
/// which is the screen's, at one to one, as an app's web page is, and drawn
/// whole at the camera's scale (`FarCastCardFull`). Top to bottom: the
/// headline, where the component is on the map, its alerts as banners and
/// what the read could not say under them, the kernel's spending bar, its
/// figures in balanced rows (`figureColumns`), its notes in columns in
/// reading order (`noteColumns`), and its state and version line at the
/// foot. So TechnoCore's six figures stand in one row on a Mac and in three
/// rows of two on a phone upright.
///
/// Nothing scrolls and nothing is cut: no scroll view, no line limit, no
/// "more". The text is not selectable, so a drag on it pans the map. The
/// sizes are fixed points, not Dynamic Type: the camera scales the page,
/// as it scales an app's.
///
/// A card spans the screen, so its sides are padded by the device's side
/// safe areas (`sides`, its leading and trailing alone) and at least 24
/// points (`padding(sides:)`): on a phone on its side no text lies under
/// the Dynamic Island, while the card's ground reaches its edges.
///
/// Its where line and its state line are in the secondary text colour, not
/// the mockup's tertiary one, which falls short of 4.5:1 on the panel bar
/// over some wallpapers (`WallpaperTests`). It draws the content only. The
/// card's ground and border are the sheet's (`FarCastCard.border`).
struct FarCastCardPage: View {
    let summary: SystemSummary
    let component: SystemGlance.Component
    /// The page's width, in layout points: the card's.
    let width: CGFloat
    /// The device's safe area beside the card: its leading and trailing.
    var sides = EdgeInsets()
    @Environment(\.palette) private var palette

    /// The page's padding, in layout points: 16 on top and 20 under its
    /// last line, and a side 16 more than the safe area there, at least 24.
    static func padding(sides: EdgeInsets) -> EdgeInsets {
        EdgeInsets(top: 16, leading: max(24, sides.leading + 16), bottom: 20, trailing: max(24, sides.trailing + 16))
    }

    /// How many columns `count` figures stand in across a content box
    /// `width` points wide: as many columns at least 150 points wide, 14
    /// apart, as fit, from one to six; then as few rows of them as hold the
    /// figures, and the figures spread evenly over those rows, so no row
    /// holds a lone figure under a full one (six in 354 points: three rows
    /// of two, not two of two and one of one).
    static func figureColumns(width: CGFloat, count n: Int) -> Int {
        let across = ((width + 14) / (150 + 14)).rounded(.down)
        let fit = across.isFinite ? min(max(Int(across), 1), 6) : 1
        guard n > 0 else { return fit }
        let rows = (n + fit - 1) / fit
        return (n + rows - 1) / rows
    }

    /// How many columns the notes stand in across a content box `width`
    /// points wide: as many at least 300 points wide, 28 apart, as fit,
    /// from one to three.
    static func noteColumns(width: CGFloat) -> Int {
        let across = ((width + 28) / (300 + 28)).rounded(.down)
        return across.isFinite ? min(max(Int(across), 1), 3) : 1
    }

    var body: some View {
        let padding = Self.padding(sides: sides)
        let content = width - padding.leading - padding.trailing
        VStack(alignment: .leading, spacing: 0) {
            Text(FarCastCard.headline(summary, palette: palette, size: 14))
                .fixedSize(horizontal: false, vertical: true)
            Text(FarCastCard.whereLine(component.role))
                .font(.system(size: 11.5))
                .foregroundStyle(palette.secondaryText)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.top, 2)
            if !summary.alerts.isEmpty || !summary.problems.isEmpty {
                VStack(alignment: .leading, spacing: 8) {
                    ForEach(Array(summary.alerts.enumerated()), id: \.offset) { _, alert in
                        banner(alert)
                    }
                    ForEach(Array(summary.problems.enumerated()), id: \.offset) { _, problem in
                        HStack(alignment: .firstTextBaseline, spacing: 8) {
                            Image(systemName: "exclamationmark.triangle.fill")
                            Text(problem)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                        .font(.system(size: 13))
                        .foregroundStyle(palette.warning)
                    }
                }
                .padding(.top, 12)
            }
            if component.role == .kernel, let spending = summary.spending {
                SpendingBar(spending: spending)
                    .frame(height: 8)
                    .padding(.top, 12)
            }
            if !summary.facts.isEmpty {
                EqualColumns(count: Self.figureColumns(width: content, count: summary.facts.count), spacing: 14) {
                    ForEach(Array(summary.facts.enumerated()), id: \.offset) { _, fact in
                        figure(fact)
                    }
                }
                .padding(.top, 14)
            }
            if !summary.noteParts.isEmpty {
                NoteColumns(count: Self.noteColumns(width: content), gap: 28, spacing: 6) {
                    ForEach(Array(summary.noteParts.enumerated()), id: \.offset) { _, line in
                        Text(FarCastCard.note(line, link: palette.focus))
                            .font(.system(size: 12.5))
                            .lineSpacing(3)
                            .foregroundStyle(palette.text)
                            .tint(palette.focus)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .padding(.top, 14)
            }
            Text(summary.stateLine)
                .font(.system(size: 11.5))
                .monospacedDigit()
                .foregroundStyle(palette.secondaryText)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.top, 14)
        }
        .padding(padding)
        .frame(width: width, alignment: .topLeading)
    }

    /// An alert, as a banner tinted in its severity's colour: its symbol,
    /// then its title, wrapping.
    private func banner(_ alert: WorldAlert) -> some View {
        let color = palette.severity(alert.severity)
        return HStack(alignment: .firstTextBaseline, spacing: 8) {
            Image(systemName: AlertBar.symbol(alert.kind))
            Text(Display.message(alert.title))
                .fixedSize(horizontal: false, vertical: true)
        }
        .font(.system(size: 13, weight: .semibold))
        .foregroundStyle(color)
        .padding(.horizontal, 12)
        .padding(.vertical, 8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(color.opacity(0.12), in: RoundedRectangle(cornerRadius: 8, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(color.opacity(0.45), lineWidth: 1))
    }

    /// A figure: its value over its label.
    private func figure(_ fact: SystemSummary.Fact) -> some View {
        VStack(alignment: .leading, spacing: 1) {
            Text(fact.value)
                .font(.system(size: 18, weight: .semibold))
                .monospacedDigit()
                .foregroundStyle(fact.tone)
                .fixedSize(horizontal: false, vertical: true)
            Text(fact.label)
                .font(.system(size: 11))
                .foregroundStyle(palette.secondaryText)
                .fixedSize(horizontal: false, vertical: true)
        }
    }
}

/// `count` columns of equal width, `spacing` apart across and down, filled
/// a row at a time in order: a page's figures. Each row is as tall as its
/// tallest view; each view is offered its column's width and takes its own
/// height.
struct EqualColumns: Layout {
    let count: Int
    let spacing: CGFloat

    /// A column's width in `width`.
    static func columnWidth(_ width: CGFloat, count: Int, spacing: CGFloat) -> CGFloat {
        max((width - CGFloat(max(count, 1) - 1) * spacing) / CGFloat(max(count, 1)), 0)
    }

    /// Each row's height, from each view's.
    static func rowHeights(_ heights: [CGFloat], count: Int) -> [CGFloat] {
        stride(from: 0, to: heights.count, by: max(count, 1)).map { start in
            heights[start..<min(start + max(count, 1), heights.count)].max() ?? 0
        }
    }

    private func heights(_ subviews: Subviews, column: CGFloat) -> [CGFloat] {
        subviews.map { $0.sizeThatFits(ProposedViewSize(width: column, height: nil)).height }
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = proposal.width ?? CGFloat(count) * 160
        let rows = Self.rowHeights(heights(subviews, column: Self.columnWidth(width, count: count, spacing: spacing)), count: count)
        return CGSize(width: width, height: rows.reduce(0, +) + CGFloat(max(rows.count - 1, 0)) * spacing)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let column = Self.columnWidth(bounds.width, count: count, spacing: spacing)
        let rows = Self.rowHeights(heights(subviews, column: column), count: count)
        var y = bounds.minY
        for (r, height) in rows.enumerated() {
            for c in 0..<max(count, 1) {
                let i = r * max(count, 1) + c
                guard i < subviews.count else { break }
                subviews[i].place(
                    at: CGPoint(x: bounds.minX + CGFloat(c) * (column + spacing), y: y), anchor: .topLeading,
                    proposal: ProposedViewSize(width: column, height: nil)
                )
            }
            y += height + spacing
        }
    }
}

/// A page's notes in `count` columns `gap` apart, in reading order, as a
/// web page's text columns are: the first column takes the first notes,
/// the next column the next ones, `spacing` between two notes, and a note
/// is never split. Where the notes split is where the tallest column is
/// shortest (`split`).
struct NoteColumns: Layout {
    let count: Int
    let gap: CGFloat
    let spacing: CGFloat

    /// The notes of `heights`, in order, as at most `count` runs, one a
    /// column: the split whose tallest column, `spacing` between its notes,
    /// is shortest; of splits as short, the one that puts more in the
    /// earlier columns. A column may be empty only after the last that is
    /// not.
    static func split(_ heights: [CGFloat], count: Int, spacing: CGFloat) -> [Range<Int>] {
        func height(_ run: Range<Int>) -> CGFloat {
            run.isEmpty ? 0 : heights[run].reduce(0, +) + CGFloat(run.count - 1) * spacing
        }
        // The best split of the notes from `start` into `columns` runs:
        // its tallest column and its runs.
        func best(from start: Int, columns: Int) -> (tallest: CGFloat, runs: [Range<Int>]) {
            guard columns > 1 else { return (height(start..<heights.count), [start..<heights.count]) }
            var found: (tallest: CGFloat, runs: [Range<Int>])?
            // The longest first run first, so a tie keeps more in it.
            for end in stride(from: heights.count, through: start, by: -1) {
                let first = start..<end
                let rest = best(from: end, columns: columns - 1)
                let tallest = max(height(first), rest.tallest)
                if found.map({ tallest < $0.tallest }) ?? true {
                    found = (tallest, [first] + rest.runs)
                }
            }
            return found ?? (0, [])
        }
        return best(from: 0, columns: max(count, 1)).runs
    }

    private func layout(_ subviews: Subviews, width: CGFloat) -> (column: CGFloat, heights: [CGFloat], runs: [Range<Int>]) {
        let column = EqualColumns.columnWidth(width, count: count, spacing: gap)
        let heights = subviews.map { $0.sizeThatFits(ProposedViewSize(width: column, height: nil)).height }
        return (column, heights, Self.split(heights, count: count, spacing: spacing))
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = proposal.width ?? CGFloat(count) * 320
        let (_, heights, runs) = layout(subviews, width: width)
        let tallest = runs.map { run in run.isEmpty ? 0 : heights[run].reduce(0, +) + CGFloat(run.count - 1) * spacing }.max() ?? 0
        return CGSize(width: width, height: tallest)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let (column, heights, runs) = layout(subviews, width: bounds.width)
        for (c, run) in runs.enumerated() {
            var y = bounds.minY
            for i in run {
                subviews[i].place(
                    at: CGPoint(x: bounds.minX + CGFloat(c) * (column + gap), y: y), anchor: .topLeading,
                    proposal: ProposedViewSize(width: column, height: nil)
                )
                y += heights[i] + spacing
            }
        }
    }
}

/// A full card's content, laid out `width` points wide, the card's width,
/// at one to one: its title bar (`PanelTitleBar`), 32 points tall, with the
/// card's dot, name and role, the pill of its most urgent problem
/// (`FarCastCard.problem`) and its state, the role cut first where it is
/// short of room, then the pill, padded a side 12 more than the device's
/// safe area there and at least 12, and clear of the card's ring and
/// corners as drawn (`barPadding`); a hairline at the bar's foot; and under
/// it the card's page (`FarCastCardPage`). Fixed to its ideal height, which
/// is the card's (`FarCastCard.height`): the bar's padding never changes
/// it, the bar being 32 points tall whatever its padding.
struct FarCastCardContent: View {
    let summary: SystemSummary
    let component: SystemGlance.Component
    /// The card's width, in layout points.
    let width: CGFloat
    /// The device's safe area beside the card: its leading and trailing.
    var sides = EdgeInsets()
    /// The scale the card is drawn at, and, on screen, in points, the
    /// width of the ring drawn inside its edge and the radius of its
    /// corners, which clip it (`barPadding`): 1, none and square where it is
    /// measured.
    var scale: CGFloat = 1
    var ring: CGFloat = 0
    var radius: CGFloat = 0
    @Environment(\.palette) private var palette

    /// How tall the title bar's tallest line is, in layout points, centred
    /// in the bar: its name's, at 13 points, and its pill's.
    static let barLine: CGFloat = 16

    /// The title bar's padding at its leading and trailing ends, in layout
    /// points: 12 more than the safe area there, at least 12; and, drawn at
    /// `scale` inside a ring `ring` points wide and corners `radius` points
    /// round on screen, at least a point, on screen, past the ring's inner
    /// edge (`ringInnerEdge`) everywhere across the bar's tallest line
    /// (`barLine`), from its top to its foot. The ring's inner edge is the
    /// card's shape inset by the ring, its corners the ring's width less
    /// round, which is the edge the card is drawn whole inside: the corner
    /// that clips the card lies outside it. So at the sheet's view, where
    /// the bar is drawn small, nothing in the line, a capital's or an
    /// accent's top or a pill's, lies under the ring or is cut by the
    /// corner; at one to one, with the corners at most 18 points round, 12
    /// is that. The line's top lies under the ring's top edge wherever a
    /// full card is drawn: at 0.4, the least scale a card is full at, it is
    /// 3.2 points down, and no ring is wider than 3.
    static func barPadding(sides: EdgeInsets, scale: CGFloat = 1, ring: CGFloat = 0, radius: CGFloat = 0) -> (leading: CGFloat, trailing: CGFloat) {
        let top = (AppPanel.titleBarHeight - barLine) / 2 * scale
        let foot = (AppPanel.titleBarHeight + barLine) / 2 * scale
        let clear = scale > 0 && (ring > 0 || radius > 0)
            ? (max(ringInnerEdge(ring: ring, radius: radius, at: top), ringInnerEdge(ring: ring, radius: radius, at: foot)) + 1) / scale
            : 0
        return (max(12, sides.leading + 12, clear), max(12, sides.trailing + 12, clear))
    }

    /// How far in from a card's side the inner edge of a ring `ring` points
    /// wide, stroked inside the card's edge, lies at `y` points under the
    /// card's top, on screen: the ring's width, and as far again as a
    /// corner `radius` less the ring round cuts the card that far under the
    /// ring's top edge (`cornerInset`). Above that edge, where the ring
    /// runs across the card, the edge at its top.
    static func ringInnerEdge(ring: CGFloat, radius: CGFloat, at y: CGFloat) -> CGFloat {
        ring + cornerInset(radius: max(radius - ring, 0), at: max(y - ring, 0))
    }

    /// How far in from a card's side its corner, `radius` points round and
    /// continuous, as a card's shape is (`FarCastCardOnSheet`), cuts the
    /// card at `y` points under its top, in points; 0 below the corner, and
    /// for square corners. Found on the shape's own outline, to a
    /// thousandth of a point, in a square of 8 radii: a continuous corner
    /// ends within 2 radii of the top, so from half the square's side down
    /// the side is straight and nothing is cut.
    static func cornerInset(radius: CGFloat, at y: CGFloat) -> CGFloat {
        let side = 8 * radius
        guard radius > 0, y >= 0, y < side / 2 else { return 0 }
        let shape = RoundedRectangle(cornerRadius: radius, style: .continuous).path(in: CGRect(x: 0, y: 0, width: side, height: side))
        // Inside at half the side, where the corner has ended; outside at 0
        // where it cuts.
        var inside = side / 2, outside: CGFloat = 0
        guard !shape.contains(CGPoint(x: 0, y: y)) else { return 0 }
        while inside - outside > 0.001 {
            let mid = (inside + outside) / 2
            if shape.contains(CGPoint(x: mid, y: y)) { inside = mid } else { outside = mid }
        }
        return inside
    }

    var body: some View {
        let problem = FarCastCard.problem(summary, component: component)
        let bar = Self.barPadding(sides: sides, scale: scale, ring: ring, radius: radius)
        VStack(spacing: 0) {
            PanelTitleBar(
                dot: palette.state(component.state), name: SystemGlance.name(component.role), detail: SystemGlance.roleLine(component.role),
                leadingPadding: bar.leading, trailingPadding: bar.trailing
            ) {
                if let problem {
                    Pill(text: problem.text, color: palette.color(problem.tone))
                }
                Text(verbatim: FarCastCard.stateWord(component))
                    .font(.system(size: 11))
                    .foregroundStyle(palette.secondaryText)
                    .layoutPriority(1)
            }
            .overlay(alignment: .bottom) {
                palette.panelStroke.frame(height: 1)
            }
            FarCastCardPage(summary: summary, component: component, width: width, sides: sides)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(width: width, alignment: .topLeading)
        .fixedSize(horizontal: false, vertical: true)
    }
}

/// A full card on the map, `size` on screen, as an app panel is drawn full
/// (`AppPanel`): its content (`FarCastCardContent`), its title bar and its
/// page, laid out once at the card's width in world units, `width`, and
/// drawn whole at `scale`, the camera's, from its top left, its title bar
/// included; framed to the card's drawn size and clipped. So a card is
/// exactly its content's height at every zoom, and its content never
/// reflows with the zoom: at a scale of 1 it reads at one to one, as an
/// app's web page does.
struct FarCastCardFull: View {
    let summary: SystemSummary
    let component: SystemGlance.Component
    /// The card's size on screen, in points.
    let size: CGSize
    /// The camera's scale: screen points per world unit, and so per layout
    /// point of the content.
    let scale: CGFloat
    /// The card's width in world units, which its content is laid out at.
    let width: CGFloat
    /// The device's safe area beside the card: its leading and trailing.
    var sides = EdgeInsets()
    /// The width of the ring drawn inside the card's edge and the radius
    /// of its corners, on screen, in points, which its title bar keeps
    /// clear of (`FarCastCardContent.barPadding`).
    var ring: CGFloat = 0
    var radius: CGFloat = 0

    var body: some View {
        FarCastCardContent(summary: summary, component: component, width: width, sides: sides, scale: scale, ring: ring, radius: radius)
            .scaleEffect(scale, anchor: .topLeading)
            .frame(width: size.width, height: size.height, alignment: .topLeading)
            .clipped()
    }
}

/// What a FarCast card says and how it is measured, apart from drawing it.
enum FarCastCard {
    /// Where the component is on the map now that it has no panel (§4.3,
    /// item 3).
    static func whereLine(_ role: SystemRole) -> String {
        switch role {
        case .kernel: "On the map: the instance's label shows TechnoCore's spending figures."
        case .storage: "On the map: no place of its own. Its keepers stand left of the IN gate."
        case .boundary: "On the map: the IN and OUT gates."
        case .monitor: "On the map: no place of its own. It runs in FatLine's Pod."
        }
    }

    /// The component's state in words, when it is not running: "stopped",
    /// "starting · 1 of 2 ready", "not deployed", "state not read". Nil
    /// when it runs.
    static func stateWords(_ component: SystemGlance.Component) -> String? {
        switch component.state {
        case .running: nil
        case .starting:
            if let ready = component.ready, let desired = component.desired {
                "starting · \(ready) of \(desired) ready"
            } else {
                "starting"
            }
        case .stopped: "stopped"
        case .notDeployed: "not deployed"
        case .unknown: "state not read"
        }
    }

    /// The state a full card's title bar ends in: "running", or
    /// `stateWords`.
    static func stateWord(_ component: SystemGlance.Component) -> String {
        stateWords(component) ?? "running"
    }

    /// The component's state in words, as VoiceOver says it: "running", or
    /// the state's words with a comma for the dot.
    static func stateSpoken(_ component: SystemGlance.Component) -> String {
        stateWords(component).map { $0.replacingOccurrences(of: " · ", with: ", ") } ?? "running"
    }

    /// A card's most urgent problem, as its title bar's pill says it.
    struct Problem: Equatable {
        let text: String
        let tone: SystemSummary.HeadlinePart.Tone
    }

    /// The pill on a full card's title bar: its most urgent problem, so it
    /// reads wherever the card is full. Its headline's first part of the
    /// most urgent kind, a warning or worse ("level 90%", "sealed", "1
    /// refused"), in its tone; else, or where an alert about the component
    /// is more urgent, its first alert's phrase (`SystemGlance.Component.word`)
    /// in the alert's severity. Nil for a card with neither. Its state is
    /// not a pill: the title bar says it after the pill.
    static func problem(_ summary: SystemSummary, component: SystemGlance.Component) -> Problem? {
        let worst = summary.headline.map(\.severity).max() ?? 0
        let part = worst > 0 ? summary.headline.first { $0.severity == worst } : nil
        let alert = summary.alerts.first
        let alertRank = alert.map { $0.severity == .critical ? 2 : 1 } ?? 0
        if let part, part.severity >= alertRank {
            return Problem(text: part.words, tone: part.tone)
        }
        if let alert {
            return Problem(text: component.word, tone: alert.severity == .critical ? .critical : .warning)
        }
        return nil
    }

    /// The headline, each part in its tone and bold where marked, its
    /// `lead` in the text colour, the parts joined " · " in the secondary
    /// text colour.
    static func headline(_ summary: SystemSummary, palette: Palette, size: CGFloat) -> AttributedString {
        var out = AttributedString()
        for (i, part) in summary.headline.enumerated() {
            if i > 0 {
                var separator = AttributedString(" · ")
                separator.foregroundColor = palette.secondaryText
                separator.font = .system(size: size)
                out += separator
            }
            if !part.lead.isEmpty {
                var lead = AttributedString(part.lead)
                lead.foregroundColor = palette.text
                lead.font = .system(size: size)
                out += lead
            }
            var text = AttributedString(part.text)
            text.foregroundColor = palette.color(part.tone)
            text.font = .system(size: size, weight: part.bold ? .semibold : .regular)
            out += text
        }
        return out
    }

    /// One note line, its names links (`SystemSummary.link`) in `link`'s
    /// colour.
    static func note(_ line: [SystemSummary.NotePart], link: Color) -> AttributedString {
        var out = AttributedString()
        for part in line {
            switch part {
            case .text(let text):
                out += AttributedString(text)
            case .link(let text, let url):
                var name = AttributedString(text)
                name.link = url
                name.foregroundColor = link
                out += name
            }
        }
        return out
    }

    /// The glance's line before it is cut to two lines (§14.3): the state's
    /// words first when the component is not running (`stateWords`), so the
    /// glance never says a state in colour alone, then the headline's parts.
    static func glanceParts(summary: SystemSummary, component: SystemGlance.Component) -> [String] {
        (stateWords(component).map { [$0] } ?? []) + summary.headline.map(\.words)
    }

    /// The glance line's one colour, its worst problem's (§14.3): the tone
    /// of the component's highest-ranked signal on the button; else, by
    /// the headline's own parts, critical over warning; else secondary.
    static func glanceTone(summary: SystemSummary, component: SystemGlance.Component, glance: SystemGlance) -> SystemGlance.Tone {
        if let signal = glance.signals.first(where: { $0.role == component.role }) { return signal.tone }
        switch summary.headline.map(\.severity).max() ?? 0 {
        case 2...: return .critical
        case 1: return .warning
        default: return .secondary
        }
    }

    /// What VoiceOver says of a card at each level (§14.11). A marker: its
    /// name, its state and its first alert's title. A glance: the same and
    /// its headline. Full: its name, role, state, headline and every
    /// alert's title, and as its value every figure, problem and note, then
    /// the state and version line. Markers and glances have no value.
    static func accessibility(level: PanelLevel, summary: SystemSummary, component: SystemGlance.Component) -> (label: String, value: String) {
        let name = SystemGlance.name(component.role)
        let state = stateSpoken(component)
        let titles = summary.alerts.map { Display.message($0.title) }
        switch level {
        case .marker:
            return (([name, state] + titles.prefix(1)).joined(separator: ", "), "")
        case .glance:
            return (([name, state] + titles.prefix(1) + [summary.headlineText]).joined(separator: ", "), "")
        case .full:
            let label = ([name, SystemGlance.roleLine(component.role), state, summary.headlineText] + titles).joined(separator: ", ")
            let value = [summary.spoken, summary.stateLine].filter { !$0.isEmpty }.joined(separator: "\n")
            return (label, value)
        }
    }

    /// What "Copy" puts on the clipboard (§14.8): the card's text as
    /// VoiceOver speaks it at full level, a line each, its state and
    /// version line last.
    static func copyText(summary: SystemSummary, component: SystemGlance.Component) -> String {
        let head = "\(SystemGlance.name(component.role)), \(SystemGlance.roleLine(component.role))"
            + (stateWords(component).map { ", \($0)" } ?? "")
        let lines = [head, summary.headlineText] + summary.alerts.map { Display.message($0.title) }
            + [summary.spoken, summary.stateLine]
        return lines.filter { !$0.isEmpty }.joined(separator: "\n")
    }

    /// Puts `text` on the clipboard, as "Copy" does.
    static func copy(_ text: String) {
        #if os(macOS)
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
        #else
        UIPasteboard.general.string = text
        #endif
    }

    /// The colour a card's border takes.
    nonisolated enum BorderTone: Equatable {
        case severity(WorldAlert.Severity)
        case focus
        case stroke
    }

    /// A card's border, as an app panel's is (§14.3): where an alert names
    /// the component and the card is not targeted, or an alert targeted it,
    /// the alert's severity, 2.5 points; targeted not by an alert, focus
    /// blue, 3 points, even with an alert; otherwise the panel stroke, 1
    /// point. A marker's ring is 2 points, its plain border half a point.
    /// Dashed where the component's state was not read and it is not
    /// targeted (`Theme.stateDash`).
    nonisolated static func border(
        level: PanelLevel, alert: WorldAlert.Severity?, targeted: Bool, viaAlert: Bool, state: AppState
    ) -> (tone: BorderTone, width: CGFloat, dashed: Bool) {
        let marker = level == .marker
        let dashed = state == .unknown && !targeted
        if let alert, !targeted || viaAlert {
            return (.severity(alert), marker ? 2 : 2.5, dashed)
        }
        if targeted {
            return (.focus, marker ? 2 : 3, false)
        }
        return (.stroke, marker ? 0.5 : 1, dashed)
    }

    // MARK: - Measuring

    /// The card's height: its whole content's ideal height, title bar and
    /// page (`FarCastCardContent`), laid out `width` points wide with
    /// `sides` beside it, in layout points, which is its height in world
    /// units, since it is drawn at one to one at a scale of 1. Measured
    /// through the platform's hosting controller; 0 for an app that is not a
    /// component, which the sheet makes its title bar alone.
    static func height(app: Application, model: WorldModel, palette: Palette, width: CGFloat, sides: EdgeInsets) -> CGFloat {
        guard let role = app.system, let instanceID = model.index.instanceID(ofApp: app.id),
              let component = SystemGlance(instanceID: instanceID, world: model.world, index: model.index).component(role) else { return 0 }
        let summary = SystemSummary(app: app, model: model, palette: palette)
        let content = FarCastCardContent(summary: summary, component: component, width: width, sides: sides)
            .environment(\.palette, palette)
        return idealHeight(content, width: width)
    }

    /// `view`'s ideal height at `width`. Fixed to its ideal vertically, so
    /// a spacer in it takes none of the unbounded height it is offered.
    static func idealHeight(_ view: some View, width: CGFloat) -> CGFloat {
        let root = view.frame(width: width).fixedSize(horizontal: false, vertical: true)
        return size(of: root, proposed: CGSize(width: width, height: .greatestFiniteMagnitude)).height
    }

    /// The size `view` takes when offered `proposed`, laid out by the
    /// platform's hosting controller, with no window.
    static func size(of view: some View, proposed: CGSize) -> CGSize {
        #if os(macOS)
        let host = NSHostingController(rootView: view)
        #else
        let host = UIHostingController(rootView: view)
        #endif
        return host.sizeThatFits(in: proposed)
    }
}


/// What a FarCast card says, without colour: what the sheet draws at
/// marker and glance level, what VoiceOver says at each level, what Copy
/// copies, and the names its notes link to. Worked out once when the sheet
/// is laid out, from `SystemSummary` with the standard palette, since its
/// words do not depend on the palette.
struct FarCastCardText: Equatable {
    /// A name in the card's notes, and where it links.
    struct Link: Equatable {
        let name: String
        let url: URL
    }

    let role: SystemRole
    let appID: String
    /// The component's state as the button draws it, Shrike's by its
    /// evidence.
    let state: AppState
    /// Its first alert's severity, critical first.
    let alert: WorldAlert.Severity?
    let glanceParts: [String]
    /// The state's words where the component is not running
    /// (`FarCastCard.stateWords`), which `glanceParts` start with.
    let stateWords: String?
    let glanceTone: SystemGlance.Tone
    /// VoiceOver's label at each level.
    let labels: [PanelLevel: String]
    /// VoiceOver's value at full level.
    let value: String
    let stateLine: String
    let copyText: String
    /// Each name linked in the notes, once, in the order the notes say them.
    let links: [Link]

    /// The card's context menu and VoiceOver's actions on it, in order
    /// (§14.8, §14.11): "Copy", then "Show <name>" for each link.
    var actionNames: [String] {
        ["Copy"] + links.map { "Show " + $0.name }
    }

    /// Nil for an app that is not one of `glance`'s components.
    init?(app: Application, model: WorldModel, glance: SystemGlance) {
        guard let role = app.system, let component = glance.component(role), component.appID == app.id else { return nil }
        let summary = SystemSummary(app: app, model: model, palette: .standard)
        self.role = role
        appID = app.id
        state = component.state
        alert = summary.alerts.first?.severity
        glanceParts = FarCastCard.glanceParts(summary: summary, component: component)
        stateWords = FarCastCard.stateWords(component)
        glanceTone = FarCastCard.glanceTone(summary: summary, component: component, glance: glance)
        var labels: [PanelLevel: String] = [:]
        for level in [PanelLevel.marker, .glance, .full] {
            labels[level] = FarCastCard.accessibility(level: level, summary: summary, component: component).label
        }
        self.labels = labels
        value = FarCastCard.accessibility(level: .full, summary: summary, component: component).value
        stateLine = summary.stateLine
        copyText = FarCastCard.copyText(summary: summary, component: component)
        var links: [Link] = []
        for case .link(let name, let url) in summary.noteParts.joined() where !links.contains(where: { $0.url == url }) {
            links.append(Link(name: name, url: url))
        }
        self.links = links
    }
}

extension Palette {
    /// A meaning of the FarCast button's, drawn.
    func tone(_ tone: SystemGlance.Tone) -> Color {
        switch tone {
        case .running: running
        case .warning: warning
        case .critical: critical
        case .stopped: stopped
        case .secondary: secondaryText
        }
    }
}

// MARK: - The sheet on the map

/// FarCast's menu on the map (the spec's §14.3, §14.5, §14.6): the open
/// sheet, laid over its instance in world space. It lies over every line,
/// name, panel and card on the map, its own instance's and any other's,
/// and under the HUD. It marks no name: nothing is drawn over it.
///
/// It is a layer over the map, and drawn as one: hung from its button,
/// down and across, and moved at its depth (`WorldModel.farcastShift`,
/// `FarCastSheet.shift`).
/// Everything it places, its ground and tail, its title row and band, its
/// cards and the markers' names, is moved from where the map puts it by
/// the one shift the model's cameras and zooms land on, and its tail
/// reaches its button's foot. So a tap, a hover and a card's accessibility
/// element are where the card is drawn. Nothing else on the map moves.
///
/// Bottom first: a focused panel's shadow round it; its ground, with the
/// tail toward its button in the same path, the HUD's glass tinted lightly
/// (`hudGlass`), so the map is seen to go on under it, blurred, and an
/// outline; the four cards, each at the apps' own level (`PanelLevel`) and
/// opaque, as an app's panel is; the markers' names, each on its own
/// marker, on the panel's halo; and the title row, on the glass in the
/// title band and exactly its height, its words drawn only where the band
/// is at least 14 points tall, so it lies over no card, and no name lies
/// over another card's marker (`MarkerName`). Reduce Transparency turns
/// the glass opaque, as the system's does everywhere.
/// An offscreen render (`ImageRenderer`) does not draw the glass as a
/// window does: on the Mac host a grey ground with a little of the map
/// blurred in it, on the iOS simulator a dark one. So the tests check the
/// cards, which are opaque, not the glass, which was checked by eye in the
/// running app on a Mac and an iPhone 17 Pro simulator. A drag anywhere on it
/// pans the map. A tap on a card at any level, a marker's name on it
/// included, frames that card, but on the card the camera rests framed at,
/// where it does nothing (`WorldModel.tapCard`); one on the title row
/// frames the sheet, and one on the ground or the tail does nothing. A link
/// in a full card closes the sheet and goes to what it names
/// (`WorldModel.follow`). A pointer over a card lifts
/// its lines (`hovered`). The layer works out which card that is from where
/// the pointer was last seen over the sheet and where the cards are drawn,
/// whenever either changes, so a zoom or a pan under a still pointer, or a
/// card changing level under it, reads it again; no card's own hover is
/// used. One `onContinuousHover` on the drawn sheet watches the pointer
/// where the sheet already takes a tap, and takes none itself; a drag that
/// pans the map carries the pointer with it. A sheet that is drawn again,
/// or opens, under a pointer not seen over it hovers nothing until the
/// pointer moves. That wiring is not yet checked in the running app: the
/// tests check `hovered` and `WorldModel.hover`. Each card's context menu,
/// and VoiceOver's actions on it, give "Copy" and "Show <name>" for each
/// link.
///
/// Each time a card is targeted, by an alert, ⌘K, the button's menu,
/// VoiceOver's "Open …" or a tap, VoiceOver's focus is moved to it
/// (`WorldModel.farcastFocusRequests`; not yet checked with VoiceOver
/// running), though it, or its role on another sheet, was the one targeted
/// before: at once where it is drawn, else when it is. Opened by the
/// button, nothing is targeted, and the focus is left where it is.
///
/// It is read right after its instance's label (`TerritoryLabel`), before
/// the HUD and the rest of the map (its sort priority). On the Mac, in a
/// test host, SwiftUI answers an accessibility hit test with the first
/// element, in that order, whose frame holds the point, not the one drawn
/// on top. So there, at the whole world in four window sizes, a hit test
/// on a grid over the ground finds the card there, or the sheet itself on
/// bare ground and the title row, never a panel or a group's header under
/// it; and where the HUD lies over the sheet's ground (with TechnoCore's
/// card framed, the minimap, and on the Mac the alerts' row, over the
/// title band), it finds the sheet, not the HUD: a known issue, kept by
/// that order (`HitTestTests`). The sheet's element's frame is its
/// ground's, never its tail's, so the World button and Jump to…, which
/// the tail can rise behind, are found. While ⌘K's palette
/// is up the sheet is hidden from accessibility with the rest of the map
/// (`WorldScreen`). None of this is checked with VoiceOver running.
///
/// Drawn only where it meets the screen grown by 60 points, and each card
/// only where it does. It fades in and out in 0.15 seconds, at once under
/// Reduce Motion.
struct FarCastSheetLayer: View {
    let model: WorldModel
    let camera: Camera
    let viewport: CGSize
    /// Each instance's header row as the map draws it (`rows`).
    let headers: [String: HeaderRow]
    /// Whether Reduce Motion is on: the sheet then comes and goes at once,
    /// with no fade. Whether it moves at its depth is the model's
    /// (`WorldModel.reduceMotion`), which its cameras read too.
    let reduceMotion: Bool
    @Environment(\.palette) private var palette
    /// The card VoiceOver's focus is on, of those on the sheet.
    @AccessibilityFocusState private var cardFocus: SystemRole?
    /// The card a target named, until VoiceOver's focus has moved to it:
    /// a card the camera is still flying to is not drawn yet.
    @State private var pendingFocus: SystemRole?
    /// Where the pointer was last seen over the drawn sheet, in the map's
    /// points (`MapSpace`); nil once it has left it, and while no sheet is
    /// drawn.
    @State private var pointer: CGPoint?

    /// Where an instance's chip and FarCast button are drawn, on screen,
    /// and the width of the button's least form at its trailing end, where
    /// the tail points. A folded button has no frame.
    struct HeaderRow: Equatable {
        var chip: CGRect?
        var button: CGRect?
        var anchorWidth: CGFloat = 0
    }

    /// The header frames the map's labels publish, by instance, in
    /// `proxy`'s coordinates.
    static func rows(_ frames: [HeaderFrames.Frame], in proxy: GeometryProxy) -> [String: HeaderRow] {
        var rows: [String: HeaderRow] = [:]
        for frame in frames {
            let rect = proxy[frame.bounds]
            switch frame.part {
            case .chip:
                rows[frame.instance, default: HeaderRow()].chip = rect
            case .button:
                rows[frame.instance, default: HeaderRow()].button = rect
                rows[frame.instance, default: HeaderRow()].anchorWidth = frame.anchorWidth
            }
        }
        return rows
    }

    /// The sheet as it is drawn, on screen: where the map puts it, moved by
    /// its shift, hung from its button and at its depth
    /// (`WorldModel.farcastShift`).
    struct Layout: Equatable {
        /// The ground: the sheet's frame, moved by its shift, its top kept 2
        /// points under its own header's chip and button
        /// (`FarCastSheet.drawnTop`).
        let ground: CGRect
        /// The ground's corner radius (`groundRadius`).
        let radius: CGFloat
        /// The tail up to its button's foot (`FarCastSheet.tail`).
        let tail: FarCastSheet.Tail?
        /// Each card as it is drawn: its world rect on screen, moved by the
        /// sheet's shift. Its tap, its hover and its accessibility element
        /// are there, and a zoom keeps the sheet's own point under the
        /// pointer there (`WorldModel.farcastSheetPoint`).
        let cards: [SystemRole: CGRect]
        let levels: [SystemRole: PanelLevel]
        /// A glance's and a full card's corner radius, an app panel's.
        let cardRadius: CGFloat
        /// The title row: the sheet's title band, `FarCastSheet.titleBand`
        /// units, as drawn, from the ground's top to the band's foot, so it
        /// is exactly the band's height wherever the ground's top is the
        /// sheet's, and never lies over a card.
        let title: CGRect
        /// Whether the title row draws its words: where the band is drawn
        /// at least 14 points tall.
        let titleWords: Bool
        /// The title row's type size, and its padding at its leading and
        /// trailing ends (`titlePadding`).
        let titleSize: CGFloat
        let titleLeading: CGFloat
        let titleTrailing: CGFloat
    }

    /// The sheet as it is drawn at `camera` in `viewport`, on a screen
    /// `screenWidth` points wide, laid out with `metrics`, the map's sizes:
    /// each card at its level by the camera's scale and its drawn width
    /// (`PanelLevel.card`); each of its rects where the map puts it,
    /// moved by `shift`, the one shift the model's cameras and zooms land on
    /// (`WorldModel.farcastShift`), so its ground, its title row and band
    /// and its cards, and so the markers' names on them, move together; nil
    /// `shift`, where the map puts it. Its tail reaches the button in
    /// `header` from the moved ground: hung across, the ground's right edge
    /// stands under the button's trailing end, so the tail leans only by
    /// what keeps its base off the ground's rounded corner (`groundRadius`),
    /// and as far as the shift's depth takes the sheet either way of there.
    /// The title row is the band (`Layout.title`), its type half the band's
    /// height from 11 to 22 points, its words drawn only where the band is at
    /// least 14 points tall, its padding at each end the sheet's side inset
    /// on screen and the device's safe area there, `sides`, at the camera's
    /// scale (`titlePadding`).
    static func layout(
        _ sheet: FarCastSheet, camera: Camera, viewport: CGSize, screenWidth: CGFloat, metrics: MapMetrics, header: HeaderRow?,
        shift: FarCastSheet.Shift?, sides: EdgeInsets
    ) -> Layout {
        let scale = camera.scale
        let offset = shift?.offset ?? .zero
        let drawn = { (rect: CGRect) in camera.screen(rect, in: viewport).offsetBy(dx: offset.dx, dy: offset.dy) }
        let frame = drawn(sheet.frame)
        let cards = sheet.cards.mapValues(drawn)
        let levels = cards.mapValues { PanelLevel.card(scale: scale, drawnWidth: $0.width, screenWidth: screenWidth) }
        let top = FarCastSheet.drawnTop(sheet: frame, ownHeader: [header?.chip, header?.button].compactMap { $0 })
        let ground = CGRect(x: frame.minX, y: top, width: frame.width, height: max(frame.maxY - top, 1))
        let radius = Self.groundRadius(scale: scale, u: metrics.u)
        let tail = FarCastSheet.tail(
            sheet: ground, radius: radius, capsule: header?.button, chip: header?.chip, anchorWidth: header?.anchorWidth ?? 0
        )
        let band = drawn(sheet.titleBand)
        let size = min(max(0.5 * band.height, 11), 22)
        let title = CGRect(x: ground.minX, y: ground.minY, width: ground.width, height: min(max(band.maxY - ground.minY, 0), ground.height))
        let padding = titlePadding(scale: scale, sides: sides)
        return Layout(
            ground: ground, radius: radius, tail: tail, cards: cards, levels: levels,
            cardRadius: cardRadius(scale: scale, unit: metrics.unit), title: title, titleWords: band.height >= 14, titleSize: size,
            titleLeading: padding.leading, titleTrailing: padding.trailing
        )
    }

    /// The title row's padding at its leading and trailing ends at `scale`,
    /// in points: the sheet's side inset on screen, from 6 to 24 points, so
    /// its words start over the cards' edges; and the device's safe area at
    /// that end, `sides`, at `scale`, as a card's title bar and page are
    /// padded by it in the card's own points (`FarCastCardContent.barPadding`,
    /// `FarCastCardPage.padding`). So at one to one, where a card spans the
    /// screen, the words start at the safe area's edge, as they start at the
    /// screen's edge where there is none, and on a phone on its side none
    /// lies under the Dynamic Island; and wherever they are drawn, they
    /// start at the same place over the cards in the cards' own points.
    static func titlePadding(scale: CGFloat, sides: EdgeInsets) -> (leading: CGFloat, trailing: CGFloat) {
        let inset = min(max(FarCastSheet.inset * scale, 6), 24)
        return (inset + sides.leading * scale, inset + sides.trailing * scale)
    }

    /// The ground's corner radius at `scale`, in points: 0.06 of the map's
    /// `u` on screen, from 3 to 30 points, so closer in the tail's base,
    /// which keeps the radius and 10 off the corner (`FarCastSheet.tail`),
    /// still stands within about 10 of the button's least form, and the
    /// tail rises nearly upright.
    static func groundRadius(scale: CGFloat, u: CGFloat) -> CGFloat {
        min(max(3, 0.06 * u * scale), 30)
    }

    /// A card's corner radius at `scale`, an app panel's
    /// (`AppPanel.cornerRadius`).
    static func cardRadius(scale: CGFloat, unit: CGFloat) -> CGFloat {
        AppPanel.cornerRadius(scale: scale, unit: unit)
    }

    /// A glance's padding top and bottom, in points: 10, as an app's
    /// glance's, or less on a glance too short for its name's 20 points
    /// and 10 each side, so the name stays inside it.
    static func glancePadding(height: CGFloat) -> CGFloat {
        min(10, max((height - 20) / 2, 0))
    }

    /// How many of its headline's lines (`FarCastSheet.glanceLines`) a
    /// glance `height` points tall draws: as many as fit whole under its top
    /// padding and its name's 20 points, each 4 points under the last and
    /// `lineHeight` tall, with at least 4 points under the last, so none
    /// runs past its foot.
    static func glanceLineCount(height: CGFloat, lineHeight: CGFloat = glanceLineHeight) -> Int {
        let room = height - glancePadding(height: height) - 20 - 4
        guard room.isFinite, lineHeight > 0 else { return 0 }
        return max(Int((room / (lineHeight + 4)).rounded(.down)), 0)
    }

    /// What a glance says, as it draws it (`glanceText`).
    struct GlanceText: Equatable {
        /// Its name, cut where its state's words need the room.
        let name: String
        /// The state's words on the name's row, where no line fits under it.
        let state: String?
        /// The headline's lines under the name.
        let lines: [String]
    }

    /// What a glance `size` big says (§14.3): its name, and as many of its
    /// headline's lines (`FarCastSheet.glanceLines`) as fit whole under it
    /// (`glanceLineCount`), so none runs past its foot. Where none fits and
    /// the component is not running, its state's words stand on the name's
    /// row after the name, so the glance never says a state in colour alone
    /// (`FarCastCard.glanceParts`): their first part ("stopped",
    /// "starting") whole, cut only where the row itself is narrower, and
    /// each further one ("1 of 2 ready") only where the whole name fits
    /// beside it; the name takes the rest of the row, cut where it is
    /// short. The row is the glance's width less its 10 points a side, the
    /// dot's 7 and 6 after it, and 6 between the name and the state; the
    /// name is measured at 13 points semibold, the state at 11.
    static func glanceText(_ card: FarCastCardText, size: CGSize) -> GlanceText {
        let name = SystemGlance.name(card.role)
        let inner = max(size.width - 20, 1)
        let small = { (text: String) in textWidth(text, size: 11) }
        let lines = FarCastSheet.glanceLines(card.glanceParts, width: inner, measure: small)
            .prefix(glanceLineCount(height: size.height))
        guard lines.isEmpty, let words = card.stateWords else { return GlanceText(name: name, state: nil, lines: Array(lines)) }
        let row = max(inner - 7 - 6 - 6, 0)
        let parts = words.components(separatedBy: " · ")
        let whole = textWidth(name, size: 13, weight: .semibold)
        var state = FarCastSheet.cut(parts[0], width: row, measure: small)
        for part in parts.dropFirst() {
            let longer = state + " · " + part
            guard small(longer) + whole <= row else { break }
            state = longer
        }
        let room = max(row - small(state), 0)
        return GlanceText(name: FarCastSheet.cut(name, width: room) { textWidth($0, size: 13, weight: .semibold) }, state: state, lines: [])
    }

    /// A glance's line's height: the system font's at 11 points, rounded
    /// up to a point.
    static let glanceLineHeight: CGFloat = {
        #if os(macOS)
        let font = NSFont.systemFont(ofSize: 11)
        return (font.ascender - font.descender + font.leading).rounded(.up)
        #else
        return UIFont.systemFont(ofSize: 11).lineHeight.rounded(.up)
        #endif
    }()

    /// Whether a card has its name on it (`MarkerName`): a marker at least
    /// 30 points wide and `markerNameHeight` tall.
    static func named(_ card: CGRect, level: PanelLevel?) -> Bool {
        level == .marker && card.width >= 30 && card.height >= markerNameHeight
    }

    /// A marker's name's height, its ink's: the system font's at 10 points,
    /// medium, from its capitals' tops to its descenders' feet, rounded up
    /// to a point.
    static let markerNameHeight: CGFloat = {
        #if os(macOS)
        let font = NSFont.systemFont(ofSize: 10, weight: .medium)
        #else
        let font = UIFont.systemFont(ofSize: 10, weight: .medium)
        #endif
        return (font.capHeight - font.descender).rounded(.up)
    }()

    /// The card a pointer at `point` is over, on screen, of the cards
    /// `drawn` (§4.7): the one whose lines it lifts. It is read from where
    /// the pointer and the cards are, not from a view's hover, so a zoom or
    /// a pan under a still pointer reads it again. Top first, as the sheet
    /// takes a tap: the title row is no card, and at marker level lies over
    /// none; then a card: a marker by its rect, its name on it taking no
    /// tap, a glance or a full card by its rounded shape. Nil on bare
    /// ground, off the sheet, and with no point.
    static func hovered(at point: CGPoint?, layout: Layout, drawn: Set<SystemRole>) -> SystemRole? {
        guard let point, !layout.title.contains(point) else { return nil }
        // The last drawn lies on top.
        let roles = FarCastSheet.order.reversed().filter { drawn.contains($0) }
        return roles.first { role in
            guard let card = layout.cards[role], let level = layout.levels[role] else { return false }
            switch level {
            case .marker:
                return card.contains(point)
            case .glance, .full:
                return Path(roundedRect: card, cornerRadius: layout.cardRadius, style: .continuous).contains(point)
            }
        }
    }

    /// The ground and the tail as a shape, for the glass (`ground`), its
    /// coordinates the screen's: it is drawn in a view that fills the
    /// viewport. Inset, as the glass may inset it for its edge, the rect and
    /// its corners shrink, and the tail stays where it is.
    nonisolated struct GroundShape: InsettableShape {
        let rect: CGRect
        let radius: CGFloat
        let tail: FarCastSheet.Tail?
        var inset: CGFloat = 0

        func path(in _: CGRect) -> Path {
            FarCastSheetLayer.ground(rect.insetBy(dx: inset, dy: inset), radius: max(radius - inset, 0), tail: tail)
        }

        func inset(by amount: CGFloat) -> GroundShape {
            var shape = self
            shape.inset += amount
            return shape
        }
    }

    /// The ground and the tail as one path, so the fill and the outline run
    /// round both: a rounded rect, the tail spliced into its top edge.
    nonisolated static func ground(_ rect: CGRect, radius: CGFloat, tail: FarCastSheet.Tail?) -> Path {
        let r = max(min(radius, rect.width / 2, rect.height / 2), 0)
        var path = Path()
        path.move(to: CGPoint(x: rect.minX + r, y: rect.minY))
        if let tail {
            path.addLine(to: CGPoint(x: tail.base.lowerBound, y: tail.baseY))
            path.addLine(to: tail.apex)
            path.addLine(to: CGPoint(x: tail.base.upperBound, y: tail.baseY))
        }
        path.addLine(to: CGPoint(x: rect.maxX - r, y: rect.minY))
        path.addArc(tangent1End: CGPoint(x: rect.maxX, y: rect.minY), tangent2End: CGPoint(x: rect.maxX, y: rect.minY + r), radius: r)
        path.addLine(to: CGPoint(x: rect.maxX, y: rect.maxY - r))
        path.addArc(tangent1End: CGPoint(x: rect.maxX, y: rect.maxY), tangent2End: CGPoint(x: rect.maxX - r, y: rect.maxY), radius: r)
        path.addLine(to: CGPoint(x: rect.minX + r, y: rect.maxY))
        path.addArc(tangent1End: CGPoint(x: rect.minX, y: rect.maxY), tangent2End: CGPoint(x: rect.minX, y: rect.maxY - r), radius: r)
        path.addLine(to: CGPoint(x: rect.minX, y: rect.minY + r))
        path.addArc(tangent1End: CGPoint(x: rect.minX, y: rect.minY), tangent2End: CGPoint(x: rect.minX + r, y: rect.minY), radius: r)
        path.closeSubpath()
        return path
    }

    /// What VoiceOver says of a card at `level` (§14.11): its label, and
    /// at full level its value.
    static func accessibility(_ card: FarCastCardText, level: PanelLevel) -> (label: String, value: String) {
        (card.labels[level] ?? SystemGlance.name(card.role), level == .full ? card.value : "")
    }

    /// One way of saying the title row (§14.5), roomiest first.
    nonisolated struct TitleRung: Equatable, Sendable {
        /// The top signal's phrase: with "+N", without it, or cut short.
        nonisolated enum Phrase: Equatable, Sendable {
            case none
            case withMore
            case alone
            case cut
        }

        /// "FarCast in <name>", or "FarCast".
        var named = false
        /// "N of 4 running".
        var count = false
        var phrase = Phrase.none
        /// "read HH:MM".
        var read = false
        /// "FarCast" cut short, where nothing else fits.
        var cut = false
    }

    /// The title row's ladder (§14.5). With a phrase: all of it, then
    /// without "read", without the count, "FarCast" and the phrase with
    /// "+N", "FarCast" and the phrase, "FarCast" and the phrase cut, then
    /// "FarCast", and "FarCast" cut. With none: all of it, without "read",
    /// "FarCast in <name>", "FarCast", and "FarCast" cut. The phrase
    /// outlasts the instance's name, which the header just above says.
    nonisolated static func titleLadder(phrase: Bool, more: Bool, read: Bool) -> [TitleRung] {
        var rungs: [TitleRung] = []
        let said: TitleRung.Phrase = phrase ? .withMore : .none
        if read { rungs.append(TitleRung(named: true, count: true, phrase: said, read: true)) }
        rungs.append(TitleRung(named: true, count: true, phrase: said))
        if phrase {
            rungs.append(TitleRung(named: true, phrase: .withMore))
            rungs.append(TitleRung(phrase: .withMore))
            if more { rungs.append(TitleRung(phrase: .alone)) }
            rungs.append(TitleRung(phrase: .cut))
        } else {
            rungs.append(TitleRung(named: true))
        }
        return rungs + [TitleRung(), TitleRung(cut: true)]
    }

    /// The title row's words, whole, as VoiceOver reads the sheet: "FarCast
    /// in atlas · 4 of 4 running", the top signal's phrase, and when the
    /// instance was read.
    static func titleWords(glance: SystemGlance?, instance: Instance?, source: World.Source, name: String) -> String {
        var parts = ["FarCast in \(Display.name(name))", glance?.summary ?? "Not read yet."]
        if let phrase = glance?.say(chipSays: []).phrase { parts.append(phrase.phrase) }
        if source == .live, let read = instance?.readAt { parts.append("read \(Format.time(read))") }
        return parts.joined(separator: " · ")
    }

    /// `text`'s width in the system font, regular, semibold or bold, in
    /// points, rounded up: as the glances' lines, the title row's cut
    /// phrase, a full card's title row and the least cut chip are measured.
    static func textWidth(_ text: String, size: CGFloat, weight: Font.Weight = .regular) -> CGFloat {
        #if os(macOS)
        let font = NSFont.systemFont(ofSize: size, weight: weight == .bold ? .bold : weight == .semibold ? .semibold : .regular)
        #else
        let font = UIFont.systemFont(ofSize: size, weight: weight == .bold ? .bold : weight == .semibold ? .semibold : .regular)
        #endif
        return (text as NSString).size(withAttributes: [.font: font]).width.rounded(.up)
    }

    /// Where views are placed: the viewport grown by 60 points.
    static func screen(_ viewport: CGSize) -> CGRect {
        CGRect(origin: .zero, size: viewport).insetBy(dx: -60, dy: -60)
    }

    /// What the hovered card is read from (`hovered`): where the pointer
    /// was last seen over the sheet, the sheet as it is drawn, and the
    /// cards drawn.
    private struct HoverInput: Equatable {
        var pointer: CGPoint?
        var layout: Layout?
        var drawn: Set<SystemRole>
    }

    var body: some View {
        let shown = shown()
        let cards = shown.map { drawnCards($0.layout) } ?? []
        // During a drag that pans the map, where the drag is, once the
        // pointer was seen over the sheet (below).
        let at = pointer == nil ? nil : model.panPointer ?? pointer
        ZStack(alignment: .topLeading) {
            if let shown {
                drawn(shown.sheet, surface: shown.surface, layout: shown.layout)
                    .id(shown.sheet.instance)
                    .transition(.opacity)
            }
        }
        .frame(width: viewport.width, height: viewport.height, alignment: .topLeading)
        .animation(reduceMotion ? nil : .easeInOut(duration: 0.15), value: model.farcastSurface?.instance)
        .onChange(of: model.farcastFocusRequests) { pendingFocus = model.farcastSurface?.target }
        // The hover is read again whenever the pointer moves and whenever
        // the sheet moves or changes under it: a view that goes, or comes
        // under a still pointer, is told nothing of it.
        .onChange(of: HoverInput(pointer: at, layout: shown?.layout, drawn: cards), initial: true) { _, input in
            model.hover(input.layout.flatMap { Self.hovered(at: input.pointer, layout: $0, drawn: input.drawn) })
        }
        // A sheet that is not drawn hears nothing of the pointer, which may
        // go anywhere meanwhile.
        .onChange(of: shown == nil) { _, gone in
            if gone { pointer = nil }
        }
        // A drag that pans the map carries the pointer with it, and may get
        // no hover on its way, so the drag says where the pointer is, and
        // where it is left when the drag ends. Only once the pointer was
        // seen over the sheet: a finger's drag hovers nothing.
        .onChange(of: model.panPointer) { _, location in
            if let location, pointer != nil { pointer = location }
        }
        // The model reads the header rows too: a zoom over the tail keeps
        // the sheet's own point under the pointer, as over its ground
        // (`WorldModel.farcastSheetPoint`).
        .onChange(of: headers, initial: true) { _, rows in
            model.headerRows = rows
        }
    }

    /// The open sheet, as it is drawn, where its ground meets the screen
    /// grown by 60 points; nil where it does not.
    private func shown() -> (sheet: FarCastSheet, surface: WorldModel.FarCastOpen, layout: Layout)? {
        guard let sheet = model.farcastSheet, let surface = model.farcastSurface, surface.instance == sheet.instance else { return nil }
        let layout = Self.layout(
            sheet, camera: camera, viewport: viewport, screenWidth: viewport.width, metrics: model.metrics,
            header: headers[sheet.instance], shift: model.farcastShift(at: camera), sides: model.cardSides
        )
        guard layout.ground.intersects(Self.screen(viewport)) else { return nil }
        return (sheet, surface, layout)
    }

    /// The cards `drawn` draws: those that meet the screen grown by 60
    /// points.
    private func drawnCards(_ layout: Layout) -> Set<SystemRole> {
        let screen = Self.screen(viewport)
        return Set(FarCastSheet.order.filter { role in
            layout.cards[role]?.intersects(screen) == true && layout.levels[role] != nil && model.farcastCards[role] != nil
        })
    }

    private func drawn(_ sheet: FarCastSheet, surface: WorldModel.FarCastOpen, layout: Layout) -> some View {
        let glance = model.glances[sheet.instance]
        let instance = model.world.instances.first { $0.id == sheet.instance }
        let screen = Self.screen(viewport)
        let ground = Self.ground(layout.ground, radius: layout.radius, tail: layout.tail)
        let words = Self.titleWords(glance: glance, instance: instance, source: model.world.source, name: sheet.instance)
        return ZStack(alignment: .topLeading) {
            // A focused panel's shadow, cut at the sheet's top, as the
            // mockup's is, so its own header row above it is never darkened,
            // and drawn only outside the ground, so none of it shows through
            // the glass.
            Self.ground(layout.ground, radius: layout.radius, tail: nil)
                .fill(palette.panel)
                .shadow(color: .black.opacity(0.5), radius: 24, y: 6)
                .mask(alignment: .topLeading) {
                    Path { path in
                        path.addRect(CGRect(
                            x: -100, y: layout.ground.minY, width: viewport.width + 200,
                            height: max(viewport.height - layout.ground.minY + 100, 0)
                        ))
                        path.addPath(Self.ground(layout.ground, radius: layout.radius, tail: nil))
                    }
                    .fill(style: FillStyle(eoFill: true))
                }
                .allowsHitTesting(false)
                .accessibilityHidden(true)
            // The ground and the tail: the HUD's glass, tinted lightly with
            // the panel's colour so the title row reads over a light
            // wallpaper or a web page, and an outline. Lightly: on the
            // iPhone 17 Pro simulator (iOS 26.0) a tint of 0.35 drew the
            // glass all but opaque, with nothing of the map seen under it;
            // at 0.15 the instance's wall, its foot and the lines show
            // through, as they do untinted.
            Color.clear
                .hudGlass(tint: palette.panel.opacity(0.15), in: GroundShape(rect: layout.ground, radius: layout.radius, tail: layout.tail))
                .allowsHitTesting(false)
                .accessibilityHidden(true)
            ground
                .stroke(palette.systemGroupStroke, style: StrokeStyle(lineWidth: 1.5, lineJoin: .round))
                .allowsHitTesting(false)
                .accessibilityHidden(true)
            // The ground and the tail take a tap, and do nothing with it, so
            // nothing under them does.
            Color.clear
                .contentShape(ground)
                .onTapGesture {}
                .accessibilityHidden(true)
            ForEach(FarCastSheet.order, id: \.self) { role in
                if let rect = layout.cards[role], let level = layout.levels[role], rect.intersects(screen), let card = model.farcastCards[role],
                   let width = sheet.cards[role]?.width {
                    FarCastCardOnSheet(
                        model: model, card: card, rect: rect, width: width, level: level, scale: camera.scale, surface: surface, glance: glance,
                        focus: $cardFocus, pending: $pendingFocus
                    )
                }
            }
            // The markers' names, each on its own marker, after every card.
            // Only on a marker that is drawn, so no name stands where a
            // component has no card.
            ForEach(FarCastSheet.order, id: \.self) { role in
                if let rect = layout.cards[role], Self.named(rect, level: layout.levels[role]), rect.intersects(screen),
                   model.farcastCards[role] != nil {
                    MarkerName(
                        role: role, marker: rect,
                        width: FarCastSheet.markerNameWidth(cardWidth: rect.width, scale: camera.scale, side: sheet.side)
                    )
                }
            }
            titleRow(sheet, layout: layout, glance: glance, instance: instance)
        }
        .frame(width: viewport.width, height: viewport.height, alignment: .topLeading)
        // Where the pointer is over the sheet: over its ground and tail, and
        // so over its cards, names and title row, all of which take the
        // sheet's taps. A frame takes no hit, so the map round the sheet is
        // not watched, and watching takes no tap, menu or drag from anything.
        // None of this is yet checked in the running app.
        .onContinuousHover(coordinateSpace: .named(MapSpace.name)) { phase in
            if case .active(let location) = phase {
                pointer = location
            } else {
                pointer = nil
            }
        }
        .accessibilityElement(children: .contain)
        // Its element's frame is its ground's. Left to itself, SwiftUI gives
        // the element the bounds of everything in it, the tail and the
        // outline included, and the tail rises to its button, behind the
        // top bar where a card is framed: a hit test on the HUD's buttons
        // there would find the sheet, which is read before them.
        .contentShape(.accessibility, GroundShape(rect: layout.ground, radius: layout.radius, tail: nil))
        .accessibilityLabel(words)
        .accessibilityAction(named: "Close") { model.closeFarCast() }
        .accessibilityAction(.escape) { model.closeFarCast() }
        .accessibilitySortPriority(1)
    }

    /// The title row (§14.5), a group header's: on the glass in the sheet's
    /// title band, the band's height, clipped to the sheet's top corners. It
    /// draws its words only where the band is at least 14 points tall
    /// (`Layout.titleWords`). A tap frames the sheet.
    private func titleRow(_ sheet: FarCastSheet, layout: Layout, glance: SystemGlance?, instance: Instance?) -> some View {
        let size = layout.titleSize, small = size * 0.72
        let said = glance?.say(chipSays: [])
        let read = model.world.source == .live ? instance?.readAt.map { "read \(Format.time($0))" } : nil
        let rungs = Self.titleLadder(phrase: said?.phrase != nil, more: (said?.plusN ?? 0) > 0, read: read != nil)
        let row = HStack(spacing: size * 0.6) {
            Image(systemName: "gearshape.2.fill")
                .font(.system(size: size * 0.8))
                .foregroundStyle(palette.secondaryText)
            ViewThatFits(in: .horizontal) {
                ForEach(rungs.indices, id: \.self) { i in
                    titleRung(rungs[i], name: sheet.instance, count: glance?.summary ?? "Not read yet.", said: said, read: read, size: size, small: small)
                }
            }
        }
        .lineLimit(1)
        .padding(.leading, layout.titleLeading)
        .padding(.trailing, layout.titleTrailing)
        .opacity(layout.titleWords ? 1 : 0)
        .frame(width: layout.title.width, height: layout.title.height, alignment: .leading)
        .contentShape(Rectangle())
        .onTapGesture { model.fly(to: .farcast(sheet.instance)) }
        return VStack(spacing: 0) {
            row
            Spacer(minLength: 0)
        }
        .frame(width: layout.ground.width, height: layout.ground.height, alignment: .top)
        .clipShape(RoundedRectangle(cornerRadius: max(min(layout.radius, layout.ground.width / 2, layout.ground.height / 2), 0)))
        .position(x: layout.ground.midX, y: layout.ground.midY)
        .accessibilityHidden(true)
    }

    /// One rung of the title row's ladder.
    @ViewBuilder
    private func titleRung(_ rung: TitleRung, name: String, count: String, said: SystemGlance.Said?, read: String?, size: CGFloat, small: CGFloat) -> some View {
        let farcast = rung.named ? "FarCast in \(Display.name(name))" : "FarCast"
        if rung.cut {
            Text(verbatim: farcast)
                .font(.system(size: size, weight: .semibold))
                .foregroundStyle(palette.text)
                .truncationMode(.tail)
        } else {
            let line = HStack(alignment: .firstTextBaseline, spacing: 0) {
                Text(verbatim: farcast)
                    .font(.system(size: size, weight: .semibold))
                    .foregroundStyle(palette.text)
                    .fixedSize()
                if rung.count {
                    Text(verbatim: " · \(count)")
                        .font(.system(size: small))
                        .foregroundStyle(palette.secondaryText)
                        .fixedSize()
                }
                if rung.phrase != .none, let phrase = said?.phrase {
                    Text(verbatim: " · ")
                        .font(.system(size: small))
                        .foregroundStyle(palette.secondaryText)
                        .fixedSize()
                    if let symbol = phrase.symbol {
                        Image(systemName: symbol)
                            .font(.system(size: small, weight: .semibold))
                            .foregroundStyle(palette.tone(phrase.tone))
                        Text(verbatim: " ")
                            .font(.system(size: small))
                            .fixedSize()
                    }
                    Text(verbatim: phrase.phrase)
                        .font(.system(size: small, weight: .semibold))
                        .foregroundStyle(palette.tone(phrase.tone))
                        .truncationMode(.tail)
                        .fixedSize(horizontal: rung.phrase != .cut, vertical: false)
                    if rung.phrase == .withMore, let plusN = said?.plusN, plusN > 0 {
                        Text(verbatim: " +\(plusN)")
                            .font(.system(size: small, weight: .semibold))
                            .foregroundStyle(palette.secondaryText)
                            .fixedSize()
                    }
                }
                if rung.read, let read {
                    Text(verbatim: " · \(read)")
                        .font(.system(size: small))
                        .foregroundStyle(palette.secondaryText)
                        .fixedSize()
                }
            }
            if rung.phrase == .cut, let phrase = said?.phrase {
                // Chosen where "FarCast", the dot, the symbol and the
                // phrase's first word with an ellipsis fit.
                let word = (phrase.phrase.split(separator: " ").first.map(String.init) ?? phrase.phrase) + "…"
                let least = Self.textWidth(farcast, size: size, weight: .semibold) + Self.textWidth(" · ", size: small)
                    + (phrase.symbol == nil ? 0 : small * 1.3) + Self.textWidth(word, size: small, weight: .semibold)
                line.frame(minWidth: 0, idealWidth: least, maxWidth: .infinity, alignment: .leading)
            } else {
                line
            }
        }
    }
}

/// One card on FarCast's sheet, at its level (§14.3), as an app panel at
/// that level: a marker, filled in its state's colour; a glance, its name
/// and as many of its headline's two lines as fit, or its state beside its
/// name (`FarCastSheetLayer.glanceText`); or the full card
/// (`FarCastCardFull`), its title bar and its page, whose links go where
/// they name. A tap on it at any level goes to `WorldModel.tapCard`, beside
/// a link's own tap on a full card. A pointer over it lifts its lines, as
/// the sheet layer reads it (`FarCastSheetLayer.hovered`): the card has no
/// hover of its own, since a level's view that goes or comes under a still
/// pointer is told nothing. Its context menu gives "Copy" and "Show <name>"
/// for each link. Each is one accessibility element with the button trait,
/// whose default action frames it and whose actions are its context menu's
/// (§14.11).
private struct FarCastCardOnSheet: View {
    let model: WorldModel
    let card: FarCastCardText
    /// The card, on screen.
    let rect: CGRect
    /// The card's width in world units, which its content is laid out at.
    let width: CGFloat
    let level: PanelLevel
    let scale: CGFloat
    let surface: WorldModel.FarCastOpen
    let glance: SystemGlance?
    /// VoiceOver's focus on the sheet's cards.
    let focus: AccessibilityFocusState<SystemRole?>.Binding
    /// The card VoiceOver's focus is to move to when it is drawn.
    @Binding var pending: SystemRole?
    @Environment(\.palette) private var palette

    var body: some View {
        let words = FarCastSheetLayer.accessibility(card, level: level)
        let role = card.role
        let actions = card.actionNames
        Group {
            switch level {
            case .marker: marker
            case .glance: glanceCard
            case .full: full
            }
        }
        .frame(width: rect.width, height: rect.height)
        .contextMenu {
            ForEach(actions.indices, id: \.self) { i in
                Button(actions[i]) { act(i) }
            }
        }
        .accessibilityHidden(true)
        // The card's one element, over what it draws: on iOS a view that
        // carries the focus binding is left out of an ImageRenderer's
        // drawing, so it is a clear one.
        .overlay {
            Color.clear
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(words.label)
                .accessibilityValue(words.value)
                .accessibilityAddTraits(.isButton)
                .accessibilityAction { model.frameCard(role) }
                .accessibilityActions {
                    ForEach(actions.indices, id: \.self) { i in
                        Button(actions[i]) { act(i) }
                    }
                }
                .accessibilityFocused(focus, equals: role)
        }
        .onChange(of: pending == role, initial: true) { _, named in
            guard named else { return }
            focus.wrappedValue = role
            pending = nil
        }
        .position(x: rect.midX, y: rect.midY)
    }

    /// The `i`th of `card.actionNames`: "Copy", then each link.
    private func act(_ i: Int) {
        if i == 0 {
            FarCastCard.copy(card.copyText)
        } else if card.links.indices.contains(i - 1) {
            model.follow(card.links[i - 1].url)
        }
    }

    private var border: (tone: FarCastCard.BorderTone, width: CGFloat, dashed: Bool) {
        FarCastCard.border(level: level, alert: card.alert, targeted: surface.target == card.role, viaAlert: surface.viaAlert, state: card.state)
    }

    private var borderColor: Color {
        switch border.tone {
        case .severity(let severity): palette.severity(severity)
        case .focus: palette.focus
        case .stroke: palette.panelStroke
        }
    }

    private var dash: [CGFloat] {
        border.dashed ? Theme.stateDash(card.state) : []
    }

    /// A card's shape, an app panel's.
    private var shape: RoundedRectangle {
        RoundedRectangle(cornerRadius: FarCastSheetLayer.cardRadius(scale: scale, unit: model.metrics.unit), style: .continuous)
    }

    /// A marker, filled in its state's colour as an app's is, over the
    /// panel's colour, so it is as opaque on the glass as a card is.
    private var marker: some View {
        RoundedRectangle(cornerRadius: 3, style: .continuous)
            .fill(palette.state(card.state).opacity(card.state.isDormant ? 0.35 : 0.8))
            .background(palette.panel, in: RoundedRectangle(cornerRadius: 3, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 3, style: .continuous)
                    .strokeBorder(borderColor, style: StrokeStyle(lineWidth: border.width, dash: dash))
            )
            .contentShape(Rectangle())
            .onTapGesture { model.tapCard(card.role) }
    }

    private var glanceCard: some View {
        let text = FarCastSheetLayer.glanceText(card, size: rect.size)
        return VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                Circle().fill(palette.state(card.state)).frame(width: 7, height: 7)
                Text(verbatim: text.name)
                    .font(.system(size: 13, weight: .semibold))
                    .foregroundStyle(palette.text)
                if let state = text.state {
                    Text(verbatim: state)
                        .font(.system(size: 11))
                        .foregroundStyle(palette.tone(card.glanceTone))
                }
            }
            .frame(height: 20)
            ForEach(text.lines.indices, id: \.self) { i in
                Text(verbatim: text.lines[i])
                    .font(.system(size: 11))
                    .foregroundStyle(palette.tone(card.glanceTone))
            }
            Spacer(minLength: 0)
        }
        .lineLimit(1)
        .padding(.horizontal, 10)
        .padding(.vertical, FarCastSheetLayer.glancePadding(height: rect.height))
        .frame(width: rect.width, height: rect.height, alignment: .topLeading)
        .background(palette.panelBar, in: shape)
        .clipShape(shape)
        .overlay(shape.strokeBorder(borderColor, style: StrokeStyle(lineWidth: border.width, dash: dash)))
        .opacity(card.state.isDormant ? 0.75 : 1)
        // Faded over the panel's colour, so it is opaque on the glass.
        .background(palette.panel, in: shape)
        .contentShape(shape)
        .onTapGesture { model.tapCard(card.role) }
    }

    @ViewBuilder
    private var full: some View {
        if let app = model.index.apps[card.appID], let component = glance?.component(card.role) {
            FarCastCardFull(
                summary: SystemSummary(app: app, model: model, palette: palette), component: component, size: rect.size, scale: scale,
                width: width, sides: model.cardSides, ring: border.width,
                radius: FarCastSheetLayer.cardRadius(scale: scale, unit: model.metrics.unit)
            )
            .background(palette.panelBar, in: shape)
            .clipShape(shape)
            .overlay(shape.strokeBorder(borderColor, style: StrokeStyle(lineWidth: border.width, dash: dash)))
            // A link in its notes closes the sheet and goes where it
            // names. No URL is ever handed to the system.
            .environment(\.openURL, OpenURLAction { url in model.follow(url) ? .handled : .discarded })
            // A tap frames the card, beside a link's own tap, never in its
            // place: on the card the camera rests framed at, the tap does
            // nothing (`WorldModel.tapCard`), so only the link acts.
            .contentShape(shape)
            .simultaneousGesture(TapGesture().onEnded { model.tapCard(card.role) })
        } else {
            shape.fill(palette.panelBar)
                .overlay(shape.strokeBorder(borderColor, style: StrokeStyle(lineWidth: border.width, dash: dash)))
                .contentShape(shape)
                .onTapGesture { model.tapCard(card.role) }
        }
    }
}

/// A marker's name on FarCast's sheet (§14.3): 10 points, its ink centred
/// on its own marker, cut to the sheet's width
/// (`FarCastSheet.markerNameWidth`), on the panel's halo, so it reads over
/// the marker's colour. Only on a marker as tall as its ink
/// (`FarCastSheetLayer.named`), so it lies over no other card: the cards
/// are `FarCastSheet.cardGap` units apart, too little at marker level for
/// a name under its marker, as an app's is, which would lie over the next
/// card's marker.
/// Not a map name: nothing is drawn over the sheet.
///
/// It takes no tap: one there is on its marker, which frames the card, and
/// a pointer there is over its marker (`FarCastSheetLayer.hovered`).
private struct MarkerName: View {
    let role: SystemRole
    /// The marker, on screen.
    let marker: CGRect
    /// The most it may take across (`FarCastSheet.markerNameWidth`).
    let width: CGFloat
    @Environment(\.palette) private var palette

    /// The halo's offsets: the name drawn again in the panel's colour 1.5
    /// points out each way.
    static let halo: [CGSize] = [
        CGSize(width: 1.5, height: 0), CGSize(width: -1.5, height: 0), CGSize(width: 0, height: 1.5), CGSize(width: 0, height: -1.5),
        CGSize(width: 1.06, height: 1.06), CGSize(width: 1.06, height: -1.06), CGSize(width: -1.06, height: 1.06), CGSize(width: -1.06, height: -1.06),
    ]

    /// How far the name's line is raised from the marker's middle so its
    /// ink, capitals to descenders, is centred there: half its ascender
    /// over its capitals.
    static let raise: CGFloat = {
        #if os(macOS)
        let font = NSFont.systemFont(ofSize: 10, weight: .medium)
        #else
        let font = UIFont.systemFont(ofSize: 10, weight: .medium)
        #endif
        return (font.ascender - font.capHeight) / 2
    }()

    var body: some View {
        let label = Text(verbatim: SystemGlance.name(role))
            .font(.system(size: 10, weight: .medium))
            .lineLimit(1)
            .truncationMode(.tail)
        ZStack {
            ForEach(Self.halo.indices, id: \.self) { i in
                label
                    .foregroundStyle(palette.panel.opacity(0.8))
                    .offset(Self.halo[i])
            }
            label.foregroundStyle(palette.text)
        }
        .frame(width: max(width, 1), height: 40)
        .position(x: marker.midX, y: marker.midY - Self.raise)
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }
}
