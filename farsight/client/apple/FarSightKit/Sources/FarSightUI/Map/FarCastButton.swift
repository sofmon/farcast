import SwiftUI
import FarSightCore
#if os(macOS)
import AppKit
#else
import UIKit
#endif

/// An instance's FarCast button (the spec's §3), at the right end of its
/// header row, beside the instance's chip: FarCast's four components as
/// four dots, in TechnoCore, DataSphere, FatLine, Shrike order, and the
/// most urgent thing they say (`SystemGlance`). A tap opens or closes the
/// instance's FarCast menu; its context menu and VoiceOver's actions open
/// the menu at one component's card.
///
/// It is a map chip, not glass, as tall as the instance's chip, and one of
/// the map's names: the lines over the panels pass under it. The header
/// row chooses its form (`TerritoryLabel.ladder`); whether the menu is open
/// is the model's (`WorldModel.farcastSurface`), so a form the row tears
/// down mid-zoom loses nothing.
struct FarCastButton: View {
    let glance: SystemGlance
    /// What it says beside the chip's chosen form (`SystemGlance.say`).
    let said: SystemGlance.Said
    let form: Form
    /// The instance chip's type size (`TerritoryLabel.size(at:unit:)`).
    let size: CGFloat
    let isOpen: Bool
    /// Opens or closes the instance's menu: VoiceOver's default action and
    /// the context menu's first item, and a tap where `tap` is nil.
    let toggle: () -> Void
    /// Opens the instance's menu at a component's card.
    let open: (SystemRole) -> Void
    /// A tap or click on it, where it differs from `toggle`: the map's goes
    /// through the taps' guard (`WorldModel.tapFarCastButton`), which holds
    /// neither VoiceOver's action nor the context menu's.
    var tap: (() -> Void)? = nil
    @State private var hovered = false
    @Environment(\.palette) private var palette

    /// The button's forms, widest first (§3.7). B1: the glyph, "FarCast",
    /// the dots, the phrase and "+N", the chevron. B2: as B1 without the
    /// word. B3: the glyph, the dots and the chevron. B4: the dots alone.
    /// In B3 and B4 the worst component's dot becomes its badge.
    nonisolated enum Form: Equatable, Sendable {
        case b1
        case b2
        case b3
        case b4
    }

    /// One part of the button, as it is drawn left to right.
    nonisolated struct Part: Equatable, Sendable {
        nonisolated enum Kind: Equatable, Sendable {
            /// `gearshape.2.fill`.
            case glyph
            /// "FarCast".
            case word
            /// One component's dot.
            case dot
            /// The worst component's dot, grown, its symbol inside.
            case badge
            /// The signal's symbol and words, and "+N".
            case phrase
            /// `chevron.down`, or `chevron.up` while the menu is open.
            case chevron
        }

        let kind: Kind
        /// The component a dot or the badge stands for, or the phrase is
        /// about.
        var role: SystemRole? = nil
        /// A dot's or the badge's diameter, in points; 0 for every other
        /// part.
        var diameter: CGFloat = 0
        /// A dot's, the badge's or the phrase's tone.
        var tone: SystemGlance.Tone? = nil
        /// A dot's shape; the badge is filled.
        var shape: SystemGlance.DotShape? = nil
        /// A warning ring round a dot: a section of its component's own was
        /// not read.
        var ringed = false
    }

    /// What VoiceOver gives as the button's hint.
    nonisolated static let hint = "Opens FarCast's components"

    /// A dot's diameter, `size` the chip's type size.
    nonisolated static func dotDiameter(size: CGFloat) -> CGFloat {
        min(max(0.4 * size, 6), 10)
    }

    /// The badge's diameter.
    nonisolated static func badgeDiameter(size: CGFloat) -> CGFloat {
        max(12, 0.8 * size)
    }

    /// The gap between dots: at least 8 points where any dot is ringed, so
    /// two rings keep 3 points between them.
    nonisolated static func dotGap(size: CGFloat, ringed: Bool) -> CGFloat {
        max(ringed ? 8 : 3, 0.25 * size)
    }

    /// B4's width, the least the button takes: its padding and its four
    /// dots, one of them the badge where `badge`, and the gaps between them.
    nonisolated static func leastWidth(size: CGFloat, badge: Bool, ringed: Bool = false) -> CGFloat {
        let dot = dotDiameter(size: size)
        let dots = badge ? badgeDiameter(size: size) + 3 * dot : 4 * dot
        return 0.9 * size + dots + 3 * dotGap(size: size, ringed: ringed)
    }

    /// The parts `form` draws, left to right: the glyph and the word where
    /// the form has them, the four dots in `SystemGlance.order`, the
    /// worst component's a badge in B3 and B4 (`said.badge`), the phrase in
    /// B1 and B2 where there is one, and the chevron but in B4.
    nonisolated static func parts(glance: SystemGlance, said: SystemGlance.Said, form: Form, size: CGFloat) -> [Part] {
        var parts: [Part] = []
        if form != .b4 { parts.append(Part(kind: .glyph)) }
        if form == .b1 { parts.append(Part(kind: .word)) }
        let badge = form == .b3 || form == .b4 ? said.badge : nil
        for dot in glance.dots {
            if dot.role == badge {
                parts.append(Part(kind: .badge, role: dot.role, diameter: badgeDiameter(size: size), tone: dot.tone, shape: .filled, ringed: dot.ownSectionNotRead))
            } else {
                parts.append(Part(kind: .dot, role: dot.role, diameter: dotDiameter(size: size), tone: dot.tone, shape: dot.shape, ringed: dot.ownSectionNotRead))
            }
        }
        if form == .b1 || form == .b2, let phrase = said.phrase {
            parts.append(Part(kind: .phrase, role: phrase.role, tone: phrase.tone))
        }
        if form != .b4 { parts.append(Part(kind: .chevron)) }
        return parts
    }

    /// The context menu's items: "Open FarCast", then each component by
    /// its name and its own word ("DataSphere · storage sealed"), in
    /// `SystemGlance.order`.
    nonisolated static func menuItems(glance: SystemGlance) -> [String] {
        ["Open FarCast"] + glance.components.map { "\(SystemGlance.name($0.role)) · \($0.word)" }
    }

    /// VoiceOver's actions, one per component: "Open TechnoCore" and so on.
    nonisolated static func actionNames() -> [String] {
        SystemGlance.order.map { "Open \(SystemGlance.name($0))" }
    }

    /// What VoiceOver gives as the button's value.
    nonisolated static func spokenValue(isOpen: Bool) -> String {
        isOpen ? "open" : "closed"
    }

    /// The capsule's height at the chip's type size `size`, in points, as
    /// it is drawn (`capsule`): its tallest line, the bold system font's at
    /// `size`, and 0.16 × `size` of padding above and below. The line is
    /// measured as the platform lays a line out in that font, which is the
    /// height a SwiftUI `Text` takes, rounded as the platform rounds it; the
    /// font's ascender, descender and leading alone fall short of it by up
    /// to 1.4 points on the Mac. The open sheet hangs from its foot
    /// (`FarCastSheet.buttonFoot`).
    nonisolated static func height(size: CGFloat) -> CGFloat {
        #if os(macOS)
        let font = NSFont.systemFont(ofSize: size, weight: .bold)
        #else
        let font = UIFont.systemFont(ofSize: size, weight: .bold)
        #endif
        return (" " as NSString).size(withAttributes: [.font: font]).height + 0.32 * size
    }

    var body: some View {
        let parts = Self.parts(glance: glance, said: said, form: form, size: size)
        let ringed = glance.dots.contains(where: \.ownSectionNotRead)
        let least = Self.leastWidth(size: size, badge: glance.badge != nil, ringed: ringed)
        let items = Self.menuItems(glance: glance)
        let actions = Self.actionNames()
        Button(action: tap ?? toggle) {
            capsule(parts, ringed: ringed)
                .mapName()
                .anchorPreference(key: HeaderFrames.self, value: .bounds) {
                    [HeaderFrames.Frame(instance: glance.instanceID, part: .button, bounds: $0, anchorWidth: least)]
                }
                .background(alignment: Self.hitAlignment) {
                    // The hit area, larger than the capsule where the
                    // capsule is small: on the Mac at least 28 points tall,
                    // centred; on touch at least 44, grown upward only, never
                    // down into an open sheet.
                    Color.clear
                        .frame(minHeight: Self.hitHeight)
                        .contentShape(Rectangle())
                }
        }
        .buttonStyle(.plain)
        .onHover { hovered = $0 }
        .help(glance.tooltip)
        .accessibilityLabel(glance.spoken)
        .accessibilityHint(Self.hint)
        .accessibilityValue(Self.spokenValue(isOpen: isOpen))
        // VoiceOver's default action is `toggle`, never the tap's guard.
        .accessibilityAction { toggle() }
        .accessibilityActions {
            ForEach(SystemGlance.order.indices, id: \.self) { i in
                Button(actions[i]) { open(SystemGlance.order[i]) }
            }
        }
        .contextMenu {
            Button(items[0]) { if !isOpen { toggle() } }
            Divider()
            ForEach(glance.components.indices, id: \.self) { i in
                let role = glance.components[i].role
                Button { open(role) } label: {
                    Label(items[i + 1], systemImage: SystemGlance.symbol(role))
                }
            }
        }
    }

    #if os(macOS)
    private static let hitHeight: CGFloat = 28
    private static let hitAlignment = Alignment.center
    #else
    private static let hitHeight: CGFloat = 44
    private static let hitAlignment = Alignment.bottom
    #endif

    /// The capsule: the chip's ground, the chip's height, its parts, and
    /// its outline.
    private func capsule(_ parts: [Part], ringed: Bool) -> some View {
        let s = size
        let dots = parts.filter { $0.kind == .dot || $0.kind == .badge }
        return ZStack {
            // The chip's name's line, unseen: the capsule takes the chip's
            // height.
            Text(verbatim: " ")
                .font(.system(size: s, weight: .bold))
                .hidden()
            HStack(spacing: 0.4 * s) {
                if parts.contains(where: { $0.kind == .glyph }) {
                    Image(systemName: "gearshape.2.fill")
                        .font(.system(size: 0.7 * s))
                        .foregroundStyle(palette.secondaryText)
                }
                if parts.contains(where: { $0.kind == .word }) {
                    Text(verbatim: "FarCast")
                        .font(.system(size: 0.62 * s, weight: .semibold))
                        .foregroundStyle(palette.text)
                }
                HStack(spacing: Self.dotGap(size: s, ringed: ringed)) {
                    ForEach(dots.indices, id: \.self) { i in
                        DotMark(part: dots[i])
                    }
                }
                if parts.contains(where: { $0.kind == .phrase }), let phrase = said.phrase {
                    HStack(spacing: 0.25 * s) {
                        if let symbol = phrase.symbol {
                            Image(systemName: symbol)
                        }
                        Text(verbatim: phrase.phrase)
                        if said.plusN > 0 {
                            Text(verbatim: "+\(said.plusN)")
                                .foregroundStyle(palette.secondaryText)
                        }
                    }
                    .font(.system(size: 0.62 * s, weight: .semibold))
                    .foregroundStyle(palette.tone(phrase.tone))
                }
                if parts.contains(where: { $0.kind == .chevron }) {
                    Image(systemName: isOpen ? "chevron.up" : "chevron.down")
                        .font(.system(size: 0.45 * s, weight: .semibold))
                        .foregroundStyle(palette.tertiaryText)
                }
            }
        }
        .lineLimit(1)
        .fixedSize()
        .padding(.horizontal, 0.45 * s)
        .padding(.vertical, 0.16 * s)
        .background {
            ZStack {
                Capsule().fill(palette.chip)
                if isOpen { Capsule().fill(palette.focus.opacity(0.22)) }
            }
        }
        .overlay {
            let outline = outline
            Capsule().strokeBorder(outline.color, lineWidth: outline.width)
        }
    }

    /// The top signal's outline, 2 points in its tone; else, while the menu
    /// is open, 1.5 points of focus blue; else the resting 1 point, which
    /// a pointer over it lightens.
    private var outline: (color: Color, width: CGFloat) {
        if let tone = said.outline { return (palette.tone(tone), 2) }
        if isOpen { return (palette.focus, 1.5) }
        return (hovered ? palette.text.opacity(0.6) : palette.systemGroupStroke, 1)
    }
}

/// One of the button's dots, or its badge (§3.5, §3.6); the strip's
/// FarCast chip draws the dots too.
struct DotMark: View {
    let part: FarCastButton.Part
    @Environment(\.palette) private var palette

    var body: some View {
        let d = part.diameter
        let color = part.tone.map { palette.tone($0) } ?? palette.secondaryText
        ZStack {
            if part.kind == .badge, let role = part.role {
                Circle().fill(color)
                // A stopped component's badge: grey, ringed critical.
                if part.tone == .stopped {
                    Circle().strokeBorder(palette.critical, lineWidth: 1.5)
                }
                Image(systemName: SystemGlance.symbol(role))
                    .font(.system(size: 0.6 * d, weight: .bold))
                    .foregroundStyle(palette.ground)
            } else {
                switch part.shape ?? .filled {
                case .filled: Circle().fill(color)
                case .hollow: Circle().strokeBorder(color, lineWidth: 1.5)
                case .dashed: Circle().strokeBorder(color, style: StrokeStyle(lineWidth: 1.5, dash: [2, 2]))
                }
            }
        }
        .frame(width: d, height: d)
        .overlay {
            // A section of its own not read: a warning ring, 1 point clear.
            if part.ringed {
                Circle()
                    .stroke(palette.warning, lineWidth: 1.5)
                    .frame(width: d + 3.5, height: d + 3.5)
            }
        }
    }
}

/// Where each instance's chip and FarCast button are drawn on the map,
/// for the open sheet's tail and its drawn top (the spec's §14.5): each
/// publishes its capsule's bounds. A button folded into its chip publishes
/// none, and the sheet then has no tail. The chip and the button are
/// separate views, so their frames come as separate entries; whoever reads
/// them groups them by instance.
nonisolated struct HeaderFrames: PreferenceKey {
    nonisolated enum Part: Equatable, Sendable {
        case chip
        case button
    }

    nonisolated struct Frame {
        let instance: String
        let part: Part
        let bounds: Anchor<CGRect>
        /// The button's least form's width, at its capsule's trailing end,
        /// where the tail points; 0 for the chip.
        let anchorWidth: CGFloat
    }

    static var defaultValue: [Frame] { [] }

    static func reduce(value: inout [Frame], nextValue: () -> [Frame]) {
        value += nextValue()
    }
}
