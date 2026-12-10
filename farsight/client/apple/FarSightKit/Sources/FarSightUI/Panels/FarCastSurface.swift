import SwiftUI
import FarSightCore
#if os(macOS)
import AppKit
#else
import UIKit
#endif

/// One FarCast component's card at full level (the spec's §14.4), laid out
/// in a 320-point column with every size times `unit`: the title row, the
/// headline, where it is on the map, its alerts, the kernel's spending
/// bar, its figures, what the read could not say, its notes, and its state
/// and version line at the foot.
///
/// Nothing scrolls and nothing is cut: no scroll view, no line limit, no
/// "more". The text is not selectable, so a drag on it pans the map. The
/// sizes are fixed points, not Dynamic Type: the camera scales them, as it
/// scales the map's names.
///
/// It draws the content only. The card's ground and border are the sheet's
/// (`FarCastCard.border`).
struct FarCastCardContent: View {
    let summary: SystemSummary
    let component: SystemGlance.Component
    /// Screen points per layout point: 3.5 times the camera's scale on the
    /// map, and 1 where the card is measured.
    let unit: CGFloat
    /// Whether the role stands beside the name, chosen once at unit 1
    /// (`FarCastCard.roleBeside`), so the card is laid out the same way at
    /// every unit as where it was measured.
    let roleBeside: Bool
    @Environment(\.palette) private var palette

    var body: some View {
        let k = unit
        VStack(alignment: .leading, spacing: 10 * k) {
            titleRow(k)
            Text(FarCastCard.headline(summary, palette: palette, size: 12 * k))
                .fixedSize(horizontal: false, vertical: true)
            Text(FarCastCard.whereLine(component.role))
                .font(.system(size: 10 * k))
                .foregroundStyle(palette.secondaryText)
                .fixedSize(horizontal: false, vertical: true)
            ForEach(Array(summary.alerts.enumerated()), id: \.offset) { _, alert in
                row(AlertBar.symbol(alert.kind), Display.message(alert.title), weight: .semibold, color: palette.severity(alert.severity), k)
            }
            if component.role == .kernel, let spending = summary.spending {
                SpendingBar(spending: spending)
                    .frame(height: 8 * k)
            }
            if !summary.facts.isEmpty {
                figures(k)
            }
            ForEach(Array(summary.problems.enumerated()), id: \.offset) { _, problem in
                row("exclamationmark.triangle.fill", problem, weight: .regular, color: palette.warning, k)
            }
            if !summary.noteParts.isEmpty {
                VStack(alignment: .leading, spacing: 6 * k) {
                    ForEach(Array(summary.noteParts.enumerated()), id: \.offset) { _, line in
                        Text(FarCastCard.note(line, link: palette.focus))
                            .font(.system(size: 12 * k))
                            .foregroundStyle(palette.text)
                            .tint(palette.focus)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            // At the foot, so the shorter card of a row ends with it. The
            // spacer takes no height where the card is measured at its
            // ideal height.
            VStack(alignment: .leading, spacing: 0) {
                Spacer(minLength: 0)
                Text(summary.stateLine)
                    .font(.system(size: 10 * k))
                    .monospacedDigit()
                    .foregroundStyle(palette.secondaryText)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(EdgeInsets(top: 13 * k, leading: 14 * k, bottom: 14 * k, trailing: 14 * k))
        .frame(maxWidth: .infinity, alignment: .topLeading)
    }

    /// The symbol in its circle, tinted with the component's dot colour;
    /// the name, and the role beside it where it fits, else under it, 3
    /// points down, as the mockup has them; the state pill when it is not
    /// running, 3 points down too.
    private func titleRow(_ k: CGFloat) -> some View {
        let dot = palette.tone(summary.dotTone)
        let name = Text(SystemGlance.name(component.role))
            .font(.system(size: 13 * k, weight: .bold))
            .foregroundStyle(palette.text)
        let role = Text(SystemGlance.roleLine(component.role))
            .font(.system(size: 11 * k))
            .foregroundStyle(palette.secondaryText)
            .fixedSize(horizontal: false, vertical: true)
        return HStack(alignment: .top, spacing: 8 * k) {
            ZStack {
                Circle().fill(dot.opacity(0.18))
                Image(systemName: SystemGlance.symbol(component.role))
                    .font(.system(size: 12 * k))
                    .foregroundStyle(dot)
            }
            .frame(width: 22 * k, height: 22 * k)
            Group {
                if roleBeside {
                    HStack(alignment: .firstTextBaseline, spacing: 6 * k) {
                        name
                        role
                    }
                } else {
                    VStack(alignment: .leading, spacing: 0) {
                        name
                        role
                    }
                }
            }
            .padding(.top, 3 * k)
            .frame(maxWidth: .infinity, alignment: .leading)
            if let pill = FarCastCard.pill(component) {
                Pill(text: pill, color: palette.state(component.state), unit: k)
                    .padding(.top, 3 * k)
            }
        }
    }

    /// An alert or a problem: its symbol, then its words, wrapping.
    private func row(_ symbol: String, _ text: String, weight: Font.Weight, color: Color, _ k: CGFloat) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 6 * k) {
            Image(systemName: symbol)
            Text(text)
                .fixedSize(horizontal: false, vertical: true)
        }
        .font(.system(size: 12 * k, weight: weight))
        .foregroundStyle(color)
    }

    /// Two columns of value over label, a row as tall as its taller figure.
    private func figures(_ k: CGFloat) -> some View {
        let facts = summary.facts
        let rows = stride(from: 0, to: facts.count, by: 2).map { Array(facts[$0..<min($0 + 2, facts.count)]) }
        return VStack(alignment: .leading, spacing: 9 * k) {
            ForEach(rows.indices, id: \.self) { r in
                HStack(alignment: .top, spacing: 12 * k) {
                    ForEach(rows[r].indices, id: \.self) { c in
                        fact(rows[r][c], k)
                    }
                    if rows[r].count == 1 {
                        Color.clear.frame(maxWidth: .infinity, maxHeight: 0)
                    }
                }
            }
        }
    }

    private func fact(_ fact: SystemSummary.Fact, _ k: CGFloat) -> some View {
        VStack(alignment: .leading, spacing: 1 * k) {
            Text(fact.value)
                .font(.system(size: 13 * k, weight: .semibold))
                .monospacedDigit()
                .foregroundStyle(fact.tone)
                .fixedSize(horizontal: false, vertical: true)
            Text(fact.label)
                .font(.system(size: 10 * k))
                .foregroundStyle(palette.secondaryText)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// A full card on the map, `size` on screen, at `unit` points a layout
/// point. Its content is laid out again at that unit, so its text is crisp
/// at every zoom.
///
/// The system font is not linear in size. Its lines are set a little
/// taller at some sizes than at others, by up to about 2 layout points a
/// card, so the content may take up to `FarCastCard.footAllowance` of its
/// bottom padding (`CardFit`). And a line may break differently at `unit`
/// than at 1: where the content would then not fit even so, the card draws
/// its layout at 1, which `reference` measured, scaled by `unit`. That is
/// softer when scaled up, and kept rare (`FarCastCardTests`).
struct FarCastCardFull: View {
    let summary: SystemSummary
    let component: SystemGlance.Component
    /// The card's size on screen, in points.
    let size: CGSize
    let unit: CGFloat
    /// Its height at unit 1, in layout points (`FarCastCard.referenceHeight`).
    let reference: CGFloat
    /// Whether its role stands beside its name (`FarCastCard.roleBeside`).
    let roleBeside: Bool

    var body: some View {
        ViewThatFits(in: .vertical) {
            CardFit(allowance: FarCastCard.footAllowance * unit) {
                FarCastCardContent(summary: summary, component: component, unit: unit, roleBeside: roleBeside)
            }
            Self.fallback(summary: summary, component: component, unit: unit, reference: reference, roleBeside: roleBeside)
        }
        .frame(width: size.width, height: size.height, alignment: .topLeading)
    }

    /// The card as it is drawn where its layout at `unit` does not fit: its
    /// layout at 1, `reference` tall, scaled by `unit`.
    static func fallback(
        summary: SystemSummary, component: SystemGlance.Component, unit: CGFloat, reference: CGFloat, roleBeside: Bool
    ) -> some View {
        FarCastCardContent(summary: summary, component: component, unit: 1, roleBeside: roleBeside)
            .frame(width: FarCastCard.column, height: reference)
            .scaleEffect(unit, anchor: .topLeading)
            .frame(width: FarCastCard.column * unit, height: reference * unit, alignment: .topLeading)
    }
}

/// Lays a full card's content out top first, at the card's height, or at
/// its own where that is taller, so the content runs on into its bottom
/// padding. Asked for its ideal height, it says the content's less
/// `allowance`: so `ViewThatFits` keeps the content where it overruns the
/// card by no more than that, and draws the fallback past it.
struct CardFit: Layout {
    let allowance: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let content = subviews.first else { return .zero }
        let ideal = content.sizeThatFits(ProposedViewSize(width: proposal.width, height: nil))
        return CGSize(width: proposal.width ?? ideal.width, height: proposal.height ?? max(ideal.height - allowance, 0))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        guard let content = subviews.first else { return }
        let ideal = content.sizeThatFits(ProposedViewSize(width: bounds.width, height: nil))
        content.place(
            at: bounds.origin,
            anchor: .topLeading,
            proposal: ProposedViewSize(width: bounds.width, height: max(bounds.height, ideal.height))
        )
    }
}

/// What a FarCast card says and how it is measured, apart from drawing it.
enum FarCastCard {
    /// The width a card is laid out at, in layout points.
    static let column = FarCastSheet.column

    /// How much of its 14-point bottom padding a full card's content may
    /// take, in layout points, before the card draws its scaled fallback:
    /// the most the system font's line heights add at one size over
    /// another. A sweep of the fixture's and the test presets' cards from
    /// unit 0.86 to 2 by 0.01 found at most 2.9 points a card on iOS, and
    /// none on the Mac, a line that breaks differently aside. The state and
    /// version line keeps at least 11 points under it.
    static let footAllowance: CGFloat = 3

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

    /// The room beside a card's symbol for its name and role, in layout
    /// points: the column less the 14-point padding each side, the
    /// 22-point symbol and the 8 points after it.
    static let titleRoom: CGFloat = column - 2 * 14 - 22 - 8

    /// Whether a full card's role stands beside its name, as the mockup
    /// sets it where it fits, rather than under it. Chosen once, at unit 1:
    /// the name at 13 bold, 6 points, then the role at 11, within
    /// `titleRoom`, less the state pill and the 8 points before it where
    /// there is one, and less 8 more, since the system font is set a little
    /// wider at the least unit a card is full at (about 4 points at 0.875).
    /// So every unit lays the title row out as the reference did.
    static func roleBeside(_ component: SystemGlance.Component) -> Bool {
        roleBeside(component.role, pill: pill(component))
    }

    /// Whether `role`'s card, with the state pill `pill` or none, sets its
    /// role beside its name (`roleBeside(_:)`).
    static func roleBeside(_ role: SystemRole, pill: String?) -> Bool {
        let name = FarCastSheetLayer.textWidth(SystemGlance.name(role), size: 13, weight: .bold)
        let line = FarCastSheetLayer.textWidth(SystemGlance.roleLine(role), size: 11)
        let pill = pill.map { FarCastSheetLayer.textWidth($0, size: 10, weight: .semibold) + 2 * 7 + 8 } ?? 0
        return name + 6 + line <= titleRoom - pill - 8
    }

    /// The state pill's words, when the component is not running:
    /// "stopped", "starting · 1 of 2 ready", "not deployed", "state not
    /// read". Nil when it runs.
    static func pill(_ component: SystemGlance.Component) -> String? {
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

    /// The component's state in words, as VoiceOver says it: "running", or
    /// the pill's words with a comma for the dot.
    static func stateSpoken(_ component: SystemGlance.Component) -> String {
        pill(component).map { $0.replacingOccurrences(of: " · ", with: ", ") } ?? "running"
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

    /// The glance's line before it is cut to two lines (§14.3): the state
    /// pill's words first when the component is not running, so the glance
    /// never says a state in colour alone, then the headline's parts.
    static func glanceParts(summary: SystemSummary, component: SystemGlance.Component) -> [String] {
        (pill(component).map { [$0] } ?? []) + summary.headline.map(\.words)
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
            + (pill(component).map { ", \($0)" } ?? "")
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

    /// The card's height at unit 1 in its 320-point column, at its ideal
    /// height, in layout points: what `FarCastSheet` makes its world height
    /// from. Measured through the platform's hosting controller.
    static func referenceHeight(app: Application, model: WorldModel, palette: Palette) -> CGFloat {
        nativeHeight(app: app, model: model, palette: palette, unit: 1)
    }

    /// The card's ideal height laid out at `unit`, 320 × `unit` wide, in
    /// points; 0 for an app that is not a component.
    static func nativeHeight(app: Application, model: WorldModel, palette: Palette, unit: CGFloat) -> CGFloat {
        guard let role = app.system, let instanceID = model.index.instanceID(ofApp: app.id),
              let component = SystemGlance(instanceID: instanceID, world: model.world, index: model.index).component(role) else { return 0 }
        let summary = SystemSummary(app: app, model: model, palette: palette)
        let content = FarCastCardContent(summary: summary, component: component, unit: unit, roleBeside: roleBeside(component))
            .environment(\.palette, palette)
        return idealHeight(content, width: column * unit)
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
    let glanceTone: SystemGlance.Tone
    /// VoiceOver's label at each level.
    let labels: [PanelLevel: String]
    /// VoiceOver's value at full level.
    let value: String
    let stateLine: String
    let copyText: String
    /// Each name linked in the notes, once, in the order the notes say them.
    let links: [Link]
    /// Whether the full card's role stands beside its name
    /// (`FarCastCard.roleBeside`).
    let roleBeside: Bool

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
        roleBeside = FarCastCard.roleBeside(component)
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
/// Bottom first: its ground, with the tail toward its button in the same
/// path; the four cards, each at the apps' own level (`PanelLevel`); the
/// markers' names, each on the panel's halo; and the title row, on its own
/// ground, over the cards' tops where it grows down. A drag anywhere on it
/// pans the map. A tap on a marker or its name, or on a glance, frames that
/// card, one on the title row frames the sheet, and one on the ground or
/// the tail, or on a full card outside a link, does nothing. A link in a
/// full card closes the sheet and goes to what it names
/// (`WorldModel.follow`). A pointer over a card, or a marker's name, lifts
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
/// it; and where the HUD lies over the sheet (the World button, Jump to…
/// and the minimap, with a card framed), it finds the sheet, not the HUD:
/// a known issue, kept by that order (`HitTestTests`). While ⌘K's palette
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

    /// The sheet as it is drawn, on screen.
    struct Layout: Equatable {
        /// The ground: the sheet's frame, its top kept 2 points under its
        /// own header's chip and button (`FarCastSheet.drawnTop`), its foot
        /// let down at marker level under the bottom row's names
        /// (`FarCastSheet.markerGroundDrop`).
        let ground: CGRect
        /// The ground's corner radius, a group frame's.
        let radius: CGFloat
        let tail: FarCastSheet.Tail?
        let cards: [SystemRole: CGRect]
        let levels: [SystemRole: PanelLevel]
        /// A glance's and a full card's corner radius, an app panel's.
        let cardRadius: CGFloat
        /// The title row: the sheet's top 140 units, or its type size and
        /// 10 points where that is more, never past the ground's foot.
        let title: CGRect
        /// The title row's type size and its padding across.
        let titleSize: CGFloat
        let titlePadding: CGFloat
    }

    static func layout(_ sheet: FarCastSheet, camera: Camera, viewport: CGSize, fullWidth: CGFloat, header: HeaderRow?) -> Layout {
        let scale = camera.scale
        let frame = camera.screen(sheet.frame, in: viewport)
        let cards = sheet.cards.mapValues { camera.screen($0, in: viewport) }
        let levels = cards.mapValues { PanelLevel(width: $0.width, fullWidth: fullWidth) }
        let top = FarCastSheet.drawnTop(sheet: frame, ownHeader: [header?.chip, header?.button].compactMap { $0 })
        // At marker level the bottom row's names hang under its markers.
        let bottom = sheet.cards.values.map(\.minY).max()
        let names = sheet.cards.contains { role, world in
            world.minY == bottom && cards[role].map { named($0, level: levels[role]) } == true
        }
        let foot = frame.maxY + (names ? FarCastSheet.markerGroundDrop(scale: scale) : 0)
        let ground = CGRect(x: frame.minX, y: top, width: frame.width, height: max(foot - top, 1))
        let radius = max(3, 44 * scale)
        let tail = FarCastSheet.tail(
            sheet: ground, radius: radius, capsule: header?.button, chip: header?.chip, anchorWidth: header?.anchorWidth ?? 0
        )
        let size = min(max(54 * scale, 11), 22)
        let band = camera.screen(sheet.titleBand, in: viewport)
        let title = CGRect(x: ground.minX, y: ground.minY, width: ground.width, height: min(max(band.maxY - ground.minY, size + 10), ground.height))
        return Layout(
            ground: ground, radius: radius, tail: tail, cards: cards, levels: levels, cardRadius: cardRadius(scale: scale),
            title: title, titleSize: size, titlePadding: min(max(60 * scale, 6), 24)
        )
    }

    /// A card's corner radius at `scale`, an app panel's.
    static func cardRadius(scale: CGFloat) -> CGFloat {
        min(max(40 * scale, 4), 18)
    }

    /// Whether a card has a name under it: a marker at least 30 points
    /// wide.
    static func named(_ card: CGRect, level: PanelLevel?) -> Bool {
        level == .marker && card.width >= 30
    }

    /// The card a pointer at `point` is over, on screen, of the cards
    /// `drawn` (§4.7): the one whose lines it lifts. It is read from where
    /// the pointer and the cards are, not from a view's hover, so a zoom or
    /// a pan under a still pointer reads it again. Top first, as the sheet
    /// takes a tap: the title row, which lies over the top row's markers
    /// far out, is no card; a marker's name (`nameTapArea`), drawn after
    /// every card, is its card's, over the next row's marker; then a card:
    /// a marker by its rect, a glance or a full card by its rounded shape.
    /// Nil on bare ground, off the sheet, and with no point.
    static func hovered(at point: CGPoint?, layout: Layout, drawn: Set<SystemRole>) -> SystemRole? {
        guard let point, !layout.title.contains(point) else { return nil }
        // The last drawn lies on top.
        let roles = FarCastSheet.order.reversed().filter { drawn.contains($0) }
        let name = roles.first { role in
            guard let card = layout.cards[role] else { return false }
            return named(card, level: layout.levels[role]) && nameTapArea(marker: card).contains(point)
        }
        if let name { return name }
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

    /// The ground and the tail as one path, so the fill and the outline run
    /// round both: a rounded rect, the tail spliced into its top edge.
    static func ground(_ rect: CGRect, radius: CGFloat, tail: FarCastSheet.Tail?) -> Path {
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

    /// Where a tap or a pointer on a marker's name counts as on its card,
    /// on screen: the marker's width, 16 points from its foot down, which
    /// holds the name and the gap to the next row (the mockup's).
    static func nameTapArea(marker: CGRect) -> CGRect {
        CGRect(x: marker.minX, y: marker.maxY, width: marker.width, height: 16)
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
    }

    /// The open sheet, as it is drawn, where its ground meets the screen
    /// grown by 60 points; nil where it does not.
    private func shown() -> (sheet: FarCastSheet, surface: WorldModel.FarCastOpen, layout: Layout)? {
        guard let sheet = model.farcastSheet, let surface = model.farcastSurface, surface.instance == sheet.instance else { return nil }
        let layout = Self.layout(sheet, camera: camera, viewport: viewport, fullWidth: model.fullPanelWidth, header: headers[sheet.instance])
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
            // mockup's is, so its own header row above it is never darkened.
            Self.ground(layout.ground, radius: layout.radius, tail: nil)
                .fill(palette.panel)
                .shadow(color: .black.opacity(0.5), radius: 24, y: 6)
                .mask(alignment: .topLeading) {
                    Rectangle()
                        .frame(width: viewport.width + 200, height: max(viewport.height - layout.ground.minY + 100, 0))
                        .offset(x: -100, y: layout.ground.minY)
                }
                .allowsHitTesting(false)
                .accessibilityHidden(true)
            // The ground and the tail take a tap, and do nothing with it, so
            // nothing under them does.
            ground
                .fill(palette.panel)
                .overlay { ground.stroke(palette.systemGroupStroke, style: StrokeStyle(lineWidth: 1.5, lineJoin: .round)) }
                .contentShape(ground)
                .onTapGesture {}
                .accessibilityHidden(true)
            ForEach(FarCastSheet.order, id: \.self) { role in
                if let rect = layout.cards[role], let level = layout.levels[role], rect.intersects(screen), let card = model.farcastCards[role] {
                    FarCastCardOnSheet(
                        model: model, card: card, rect: rect, level: level, scale: camera.scale, surface: surface, glance: glance,
                        focus: $cardFocus, pending: $pendingFocus
                    )
                }
            }
            // The markers' names, after every card, so none lies under the
            // row below, and a tap on one goes to its card, not to the
            // marker under it. Only under a marker that is drawn, so no name
            // stands, or takes a tap, where a component has no card.
            ForEach(FarCastSheet.order, id: \.self) { role in
                if let rect = layout.cards[role], Self.named(rect, level: layout.levels[role]), rect.intersects(screen),
                   model.farcastCards[role] != nil {
                    MarkerName(
                        model: model, role: role, marker: rect,
                        width: FarCastSheet.markerNameWidth(cardWidth: rect.width, scale: camera.scale)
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
        .accessibilityLabel(words)
        .accessibilityAction(named: "Close") { model.closeFarCast() }
        .accessibilityAction(.escape) { model.closeFarCast() }
        .accessibilitySortPriority(1)
    }

    /// The title row (§14.5), a group header's: on its own ground, clipped
    /// to the sheet's top corners. A tap frames the sheet.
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
        .padding(.horizontal, layout.titlePadding)
        .frame(width: layout.title.width, height: layout.title.height, alignment: .leading)
        .background(palette.panel)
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
/// and its headline's two lines; or the full card (`FarCastCardFull`),
/// whose links go where they name. A pointer over it lifts its lines, as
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
        RoundedRectangle(cornerRadius: FarCastSheetLayer.cardRadius(scale: scale), style: .continuous)
    }

    private var marker: some View {
        RoundedRectangle(cornerRadius: 3, style: .continuous)
            .fill(palette.state(card.state).opacity(card.state.isDormant ? 0.35 : 0.8))
            .overlay(
                RoundedRectangle(cornerRadius: 3, style: .continuous)
                    .strokeBorder(borderColor, style: StrokeStyle(lineWidth: border.width, dash: dash))
            )
            .contentShape(Rectangle())
            .onTapGesture { model.frameCard(card.role) }
    }

    private var glanceCard: some View {
        let lines = FarCastSheet.glanceLines(card.glanceParts, width: max(rect.width - 20, 1)) {
            FarCastSheetLayer.textWidth($0, size: 11)
        }
        return VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                Circle().fill(palette.state(card.state)).frame(width: 7, height: 7)
                Text(verbatim: SystemGlance.name(card.role))
                    .font(.system(size: 13, weight: .semibold))
                    .foregroundStyle(palette.text)
            }
            .frame(height: 20)
            ForEach(lines.indices, id: \.self) { i in
                Text(verbatim: lines[i])
                    .font(.system(size: 11))
                    .foregroundStyle(palette.tone(card.glanceTone))
            }
            Spacer(minLength: 0)
        }
        .lineLimit(1)
        .padding(10)
        .frame(width: rect.width, height: rect.height, alignment: .topLeading)
        .background(palette.panelBar, in: shape)
        .clipShape(shape)
        .overlay(shape.strokeBorder(borderColor, style: StrokeStyle(lineWidth: border.width, dash: dash)))
        .opacity(card.state.isDormant ? 0.75 : 1)
        .contentShape(shape)
        .onTapGesture { model.frameCard(card.role) }
    }

    @ViewBuilder
    private var full: some View {
        let unit = FarCastSheet.unitsPerPoint * scale
        if let app = model.index.apps[card.appID], let component = glance?.component(card.role) {
            FarCastCardFull(
                summary: SystemSummary(app: app, model: model, palette: palette), component: component,
                size: rect.size, unit: unit, reference: model.cardReference(card.role) ?? rect.height / unit,
                roleBeside: card.roleBeside
            )
            .background(palette.panelBar, in: shape)
            .clipShape(shape)
            .overlay(shape.strokeBorder(borderColor, style: StrokeStyle(lineWidth: border.width, dash: dash)))
            // A link in its notes closes the sheet and goes where it
            // names. No URL is ever handed to the system.
            .environment(\.openURL, OpenURLAction { url in model.follow(url) ? .handled : .discarded })
        } else {
            shape.fill(palette.panelBar)
                .overlay(shape.strokeBorder(borderColor, style: StrokeStyle(lineWidth: border.width, dash: dash)))
        }
    }
}

/// A marker's name on FarCast's sheet (§14.3): 10 points, under the
/// marker, its foot 14 points below the marker's, cut to its column's pitch
/// so two never meet, on the panel's halo, so it reads where it lies over
/// the next row's marker. Not a map name: nothing is drawn over the sheet.
///
/// The name is part of its card, as the mockup's is: a tap in the marker's
/// width and 16 points under it (`FarCastSheetLayer.nameTapArea`) frames
/// the card, and a pointer there lifts its lines (`FarCastSheetLayer.hovered`,
/// which the layer reads; the name has no hover of its own). Drawn after
/// every card, it takes that tap, and that pointer, over the next row's
/// marker.
private struct MarkerName: View {
    let model: WorldModel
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

    var body: some View {
        let label = Text(verbatim: SystemGlance.name(role))
            .font(.system(size: 10, weight: .medium))
            .lineLimit(1)
            .truncationMode(.tail)
        let area = FarCastSheetLayer.nameTapArea(marker: marker)
        Group {
            ZStack {
                ForEach(Self.halo.indices, id: \.self) { i in
                    label
                        .foregroundStyle(palette.panel.opacity(0.8))
                        .offset(Self.halo[i])
                }
                label.foregroundStyle(palette.text)
            }
            .frame(width: max(width, 1), height: 40, alignment: .bottom)
            .position(x: marker.midX, y: marker.maxY + 14 - 20)
            .allowsHitTesting(false)
            Color.clear
                .frame(width: area.width, height: area.height)
                .contentShape(Rectangle())
                .onTapGesture { model.frameCard(role) }
                .position(x: area.midX, y: area.midY)
        }
        .accessibilityHidden(true)
    }
}
