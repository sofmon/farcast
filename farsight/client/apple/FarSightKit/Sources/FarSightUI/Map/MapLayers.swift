import SwiftUI
import FarSightCore

/// Instances' walls with their two gates' bands, and the frames of the
/// groups inside them. The gates' labels are views of their own
/// (`GateLabels`).
struct TerritoryLayer: View {
    let geometry: WorldGeometry
    let index: WorldIndex
    let camera: Camera
    let viewport: CGSize
    @Environment(\.palette) private var palette

    var body: some View {
        let palette = self.palette
        Canvas { context, size in
            let screen = CGRect(origin: .zero, size: size)
            let scale = camera.scale, unit = geometry.metrics.unit

            // Walls and frames are drawn in their ids' order, never a
            // dictionary's, which differs between two equal geometries: the
            // frames of two groups on neighbouring rows come within a stroke
            // of each other at small scales, where their fills and strokes
            // overlap, so the order they are drawn in shows.
            for (_, territory) in geometry.territories.sorted(by: { $0.key < $1.key }) {
                let rect = camera.screen(territory.frame, in: viewport)
                guard rect.intersects(screen) else { continue }
                let wall = Self.wall(rect, at: scale, unit: unit)
                context.fill(wall, with: .color(palette.territorySurface))
                context.stroke(wall, with: .color(palette.wall), lineWidth: min(max(10 * unit * scale, 1.5), 4))

                // Each gate's band, see-through, so the wall and the
                // wallpaper show in it. The lines that cross the wall are
                // drawn over it, and the over tier draws it again over them,
                // where they are (`ConnectionLayer.drawBands`): so the band
                // lies over the lines, and they show through it.
                for gate in [territory.inGate, territory.outGate] {
                    let band = Capsule().path(in: Self.band(gate, camera: camera, viewport: viewport, unit: unit))
                    context.fill(band, with: .color(palette.observed.opacity(Self.bandOpacity)))
                    context.stroke(band, with: .color(palette.observed), lineWidth: Self.bandStroke)
                }
            }

            for (id, group) in geometry.groups.sorted(by: { $0.key < $1.key }) {
                let rect = camera.screen(group.frame, in: viewport)
                guard rect.intersects(screen) else { continue }
                let info = index.groups[id]
                let frame = RoundedRectangle(cornerRadius: max(3, 44 * unit * scale), style: .continuous).path(in: rect)
                context.fill(frame, with: .color(palette.groupSurface))
                let illustrative = info?.isIllustrative ?? false
                let unread = info?.appsProblem != nil
                let stroke = illustrative ? palette.illustrative.opacity(0.7)
                    : unread ? palette.warning.opacity(0.6)
                    : palette.groupStroke
                context.stroke(frame, with: .color(stroke), style: StrokeStyle(lineWidth: 1.5, dash: illustrative || unread ? [7, 5] : []))
                // A group whose applications were not read and that holds
                // none a line names says so where its panels would be; one
                // that holds some says it on its header (GroupHeader).
                if let info, info.apps.isEmpty, let said = GroupHeader.notRead(info) {
                    let top = camera.screen(group.header, in: viewport).maxY
                    let size = min(max(54 * unit * scale, 11), 22) * 0.8
                    let text = context.resolve(
                        Text(verbatim: said)
                            .font(.system(size: size, weight: .semibold))
                            .foregroundStyle(palette.warning)
                    )
                    let measured = text.measure(in: CGSize(width: 2000, height: 200))
                    if measured.width + 24 < rect.width, top + measured.height < rect.maxY {
                        context.draw(text, at: CGPoint(x: rect.midX, y: (top + rect.maxY) / 2), anchor: .center)
                    }
                }
            }
        }
    }

    /// One of an instance's gates as its label sees it: where its band's top
    /// end is on the map, what its label says, and whether the label stands
    /// before the wall (the IN gate's, left of it) or after it (the OUT
    /// gate's, right of it).
    nonisolated struct Gate {
        let point: CGPoint
        let label: String
        let before: Bool
    }

    /// An instance's two gates; only an instance the operator has a tunnel
    /// into says so at its IN gate, and where the tunnel ends.
    nonisolated static func gates(_ territory: WorldGeometry.Territory, tunnelled: Bool) -> [Gate] {
        [
            Gate(point: territory.inGate.top, label: tunnelled ? "IN · your tunnel to FatLine" : "IN", before: true),
            Gate(point: territory.outGate.top, label: "OUT · FatLine egress", before: false),
        ]
    }

    /// How wide a gate's band is drawn at a scale, in points: 36 units
    /// (`MapMetrics.unit`), between 7 and 14 points.
    nonisolated static func bandWidth(at scale: CGFloat, unit: CGFloat) -> CGFloat {
        min(max(36 * unit * scale, 7), 14)
    }

    /// How opaque a band's fill is: the wall, the wallpaper and the lines
    /// under it show through.
    nonisolated static let bandOpacity: Double = 0.16

    /// How wide a band's outline is drawn, in points.
    nonisolated static let bandStroke: CGFloat = 1.5

    /// Where every instance's two gates' bands are drawn, on screen, in the
    /// world's order (`band`): what the over tier draws again over its lines.
    nonisolated static func bands(_ geometry: WorldGeometry, world: World, camera: Camera, viewport: CGSize) -> [CGRect] {
        world.instances.compactMap { geometry.territories[$0.id] }.flatMap { territory in
            [territory.inGate, territory.outGate].map { band($0, camera: camera, viewport: viewport, unit: geometry.metrics.unit) }
        }
    }

    /// Where a gate's band is drawn, on screen: along its wall from the
    /// band's top end to its bottom end, as wide as `bandWidth`, its round
    /// ends centred on those ends.
    nonisolated static func band(_ gate: WorldGeometry.Gate, camera: Camera, viewport: CGSize, unit: CGFloat) -> CGRect {
        let top = camera.screen(gate.top, in: viewport)
        let bottom = camera.screen(CGPoint(x: gate.x, y: gate.y1), in: viewport)
        let width = bandWidth(at: camera.scale, unit: unit)
        return CGRect(x: top.x - width / 2, y: top.y - width / 2, width: width, height: bottom.y - top.y + width)
    }

    /// At this scale and below, times the map's unit (`MapMetrics.unit`),
    /// the gates' labels are not drawn.
    static let gateLabelScale: CGFloat = 0.025

    /// Where a gate's label is written, `gate` the band's top end on screen:
    /// the end of its text before the gate, or its start after it, level
    /// with the text's middle, 8 points above the band's round top.
    nonisolated static func gateLabelPoint(_ gate: CGPoint, before: Bool, at scale: CGFloat, unit: CGFloat) -> CGPoint {
        let width = bandWidth(at: scale, unit: unit)
        return CGPoint(x: gate.x + (before ? -(width + 6) : width + 6), y: gate.y - width / 2 - 8)
    }

    /// An instance's wall drawn at `rect`, its corners 90 units round
    /// (`MapMetrics.unit`), at least 4 points. The wallpaper's frosted form
    /// is cut to the same shape, and the ground's dots kept out of it.
    nonisolated static func wall(_ rect: CGRect, at scale: CGFloat, unit: CGFloat) -> Path {
        RoundedRectangle(cornerRadius: max(4, 90 * unit * scale), style: .continuous).path(in: rect)
    }
}

/// The labels of the instances' gates, where the map is drawn larger
/// than `TerritoryLayer.gateLabelScale`, for each instance whose wall,
/// widened across by as far as a label reaches and up by as far as one rises
/// above it, meets `screen`. They take no taps, and are hidden from
/// accessibility.
struct GateLabels: View {
    let model: WorldModel
    let camera: Camera
    let viewport: CGSize
    /// Where the map places views, in viewport points.
    let screen: CGRect

    /// How far past its wall a gate's label may reach, and more: the widest
    /// chip, "IN · your tunnel to FatLine" beside the widest band, reaches
    /// about 168 points.
    static let reach: CGFloat = 190

    /// How far above its wall's top a gate's label may rise, and more: it
    /// stands above its band's top end, `MapMetrics.territoryInset.top` below
    /// the wall's top, and at the smallest scale the labels are drawn at,
    /// its chip rises about 15 points above the wall.
    static let rise: CGFloat = 24

    var body: some View {
        let unit = model.metrics.unit
        if camera.scale * unit > TerritoryLayer.gateLabelScale {
            ForEach(model.world.instances) { instance in
                if let territory = model.geometry.territories[instance.id],
                   Self.reachable(camera.screen(territory.frame, in: viewport)).intersects(screen) {
                    ForEach(TerritoryLayer.gates(territory, tunnelled: model.tunnelled.contains(instance.id)), id: \.before) { gate in
                        GateLabel(gate: gate, point: camera.screen(gate.point, in: viewport), scale: camera.scale, unit: unit)
                    }
                }
            }
            .allowsHitTesting(false)
            .accessibilityHidden(true)
        }
    }

    /// Where a wall drawn at `wall` may have its gates' labels: widened
    /// across by `reach`, and up by `rise`.
    static func reachable(_ wall: CGRect) -> CGRect {
        CGRect(x: wall.minX - reach, y: wall.minY - rise, width: wall.width + 2 * reach, height: wall.height + rise)
    }
}

/// The label of one of an instance's gates, above its band's top end. It
/// stands outside the wall, on the open wallpaper, so it gets a chip of its
/// own; and it is one of the map's names, which the lines over the panels
/// pass under. It lies under the hosts' and the devices' cards, where lines
/// end, so it yields to a line's end: an arrowhead or a cross is drawn
/// whole over it.
struct GateLabel: View {
    let gate: TerritoryLayer.Gate
    /// The band's top end on screen.
    let point: CGPoint
    let scale: CGFloat
    /// The map's unit (`MapMetrics.unit`).
    let unit: CGFloat
    @Environment(\.palette) private var palette

    /// The chip's room around its text, across and down.
    static let padding = CGSize(width: 7, height: 3)

    var body: some View {
        let at = TerritoryLayer.gateLabelPoint(point, before: gate.before, at: scale, unit: unit)
        Text(gate.label)
            .font(.system(size: 11, weight: .semibold))
            .foregroundStyle(palette.observed)
            .fixedSize()
            .padding(.horizontal, Self.padding.width)
            .padding(.vertical, Self.padding.height)
            .background(palette.chip, in: Capsule())
            .mapNameYieldingToLineEnds()
            // The text's end, or its start, at `at`: the chip's edge just
            // beyond it.
            .frame(width: 0, height: 0, alignment: gate.before ? .trailing : .leading)
            .position(x: at.x + (gate.before ? Self.padding.width : -Self.padding.width), y: at.y)
    }
}

/// The hosts outside the walls and the operator's devices.
struct OutsideLayer: View {
    let model: WorldModel
    let camera: Camera
    let viewport: CGSize
    @Environment(\.palette) private var palette

    var body: some View {
        let palette = self.palette
        let unit = model.metrics.unit
        Canvas { context, size in
            let screen = CGRect(origin: .zero, size: size)
            for host in model.world.hosts {
                guard let world = model.geometry.hosts[host.id] else { continue }
                let rect = camera.screen(world, in: viewport)
                guard rect.intersects(screen) else { continue }
                let tone = model.hostTones[host.id] ?? .unconnected
                let (color, dash): (Color, [CGFloat]) = switch tone {
                case .used: (palette.observed, [])
                case .refused: (palette.denied, [])
                case .planned: (palette.planned, [6, 4])
                case .declared: (palette.declared, [2, 4])
                case .unconnected: (palette.tertiaryText, [1, 5])
                }
                Self.card(
                    context, rect, title: Display.name(host.name), note: Display.name(host.note), color: color, dash: dash,
                    scale: camera.scale, unit: unit, palette: palette
                )
            }
            for device in model.world.devices {
                guard let world = model.geometry.devices[device.id] else { continue }
                let rect = camera.screen(world, in: viewport)
                guard rect.intersects(screen) else { continue }
                // A device an alert is about takes the alert's colour, as a
                // panel does; otherwise its health's. One whose health was not
                // read says so rather than passing for healthy or not.
                let alert = model.alertByDevice[device.id]
                let color = alert.map { palette.severity($0.severity) } ?? palette.device(device)
                let note = device.health == .unknown && device.role == .keeper
                    ? "\(Display.name(device.note)) · not read" : Display.name(device.note)
                Self.card(
                    context, rect, title: Display.name(device.name), note: note, color: color, dash: [], scale: camera.scale, unit: unit,
                    palette: palette
                )
            }
        }
    }

    private static func card(
        _ context: GraphicsContext,
        _ rect: CGRect,
        title: String,
        note: String,
        color: Color,
        dash: [CGFloat],
        scale: CGFloat,
        unit: CGFloat,
        palette: Palette
    ) {
        let shape = RoundedRectangle(cornerRadius: max(3, 30 * unit * scale), style: .continuous).path(in: rect)
        context.fill(shape, with: .color(palette.panel))
        context.stroke(shape, with: .color(color), style: StrokeStyle(lineWidth: 1.5, dash: dash))
        guard rect.width > 70 else { return }
        var context = context
        context.clip(to: shape)
        let size = min(max(44 * unit * scale, 9), 16)
        let inset = min(max(30 * unit * scale, 6), 16)
        context.draw(
            Text(title).font(.system(size: size, weight: .semibold)).foregroundStyle(palette.text),
            at: CGPoint(x: rect.minX + inset, y: rect.minY + rect.height * 0.36),
            anchor: .leading
        )
        if rect.height > 34 {
            context.draw(
                Text(note).font(.system(size: size * 0.78)).foregroundStyle(color.opacity(0.9)),
                at: CGPoint(x: rect.minX + inset, y: rect.minY + rect.height * 0.7),
                anchor: .leading
            )
        }
    }
}

/// An instance's name and spending, above its wall, and — for an instance
/// read from a live world — when it was read and, in brief, what of the read
/// failed. Tap to frame it. Given the instance's `SystemGlance`, the row
/// also carries its FarCast button at the band's right end (the spec's
/// §3.2): the chip and the button share one ladder of forms (`ladder`).
///
/// The chip never runs past its band, nor off the screen: where the whole
/// of it does not fit, it says less (`variants`). What failed outlives the
/// spending: a share from a snapshot the latest read could not renew would
/// pass for current, so the spending goes before what failed does, and what
/// failed is said at its shortest before the chip is the name alone, which
/// it keeps however small the instance is drawn — cut short, never past its
/// band. What failed is counted, never listed; the CLI's own words for it
/// are behind the chip's info button, once for the instance.
///
/// The ladder keeps three rules (§3.7): the button's word yields first; a
/// problem's phrase outranks the full spending split but never the share,
/// the figure enforcement compares; and the button's dots yield only at the
/// fold, where the button folds into one dot inside the chip.
struct TerritoryLabel: View {
    let instance: Instance
    let rect: CGRect
    let scale: CGFloat
    /// The map's sizes: its unit sizes the chip's type
    /// (`MapMetrics.unit`), and the wall's side inset the row's
    /// (`FarCastSheet.rowInset`).
    let metrics: MapMetrics
    /// The instance's most urgent alert: the chip takes its colour.
    var alert: WorldAlert? = nil
    /// Whether to say when the instance was read: only a live world is read.
    var showsReadState = false
    /// The part of the viewport the row may stand in (`visible(viewport:hud:row:)`).
    var visible: CGRect = .infinite
    /// The instance's FarCast button as values; nil draws the chip alone.
    var glance: SystemGlance? = nil
    /// Whether the instance's FarCast menu is open.
    var isOpen = false
    let action: () -> Void
    /// Opens or closes the instance's FarCast menu: the button's VoiceOver
    /// default action and its context menu's first item, and its tap where
    /// `tap` is nil.
    var toggle: () -> Void = {}
    /// Opens the instance's FarCast menu at a component's card: the
    /// button's context menu and VoiceOver's actions.
    var openCard: (SystemRole) -> Void = { _ in }
    /// The button's tap or click, where it differs from `toggle`: the
    /// map's goes through the taps' guard (`WorldModel.tapFarCastButton`).
    var tap: (() -> Void)? = nil
    @Environment(\.palette) private var palette

    /// One way of saying the chip: its spending and read state, either nil
    /// when left out, whether its name is cut short to fit, and the facts
    /// it says that the FarCast button would otherwise say too.
    struct Variant: Equatable {
        var spending: String?
        var readState: String?
        var truncates = false
        /// "at the floor", "checkpoint stale": said by the spending, so
        /// the button's phrase skips them.
        var says: Set<SystemGlance.ChipFact> = []
    }

    /// One rung of the header row's ladder: the chip's form, by its index
    /// in `variants`, beside the button's. A nil button is the fold: the
    /// chip alone, cut, with the worst colour's dot inside it.
    nonisolated struct Pair: Equatable, Sendable {
        let chip: Int
        let button: FarCastButton.Form?
        /// Whether the chip takes what the band leaves and cuts its name.
        let cut: Bool
    }

    /// The pairs the row tries, first that fits wins (§3.7). C1 is the
    /// first of the chip's `variants`, C2 the second, `middle` the live
    /// forms between, and C6 the last, the name alone:
    /// - with no phrase, (C1, B1), (C1, B3), (C2, B1), (C2, B3), each middle
    ///   form with B3, (C6, B3), (C6, B4);
    /// - with a phrase, (C1, B1), (C1, B2), (C2, B1), (C2, B2), (C2, B3),
    ///   each middle form with B3, (C6, B2), (C6, B3), (C6, B4);
    /// - then C6 cut beside B4, and the fold.
    nonisolated static func ladder(variants: Int, middle: Range<Int>, hasPhrase: Bool) -> [Pair] {
        let last = max(variants - 1, 0)
        let opening: [(Int, FarCastButton.Form)] = hasPhrase
            ? [(0, .b1), (0, .b2), (1, .b1), (1, .b2), (1, .b3)]
            : [(0, .b1), (0, .b3), (1, .b1), (1, .b3)]
        let closing: [FarCastButton.Form] = hasPhrase ? [.b2, .b3, .b4] : [.b3, .b4]
        return opening.map { Pair(chip: $0.0, button: $0.1, cut: false) }
            + middle.map { Pair(chip: $0, button: .b3, cut: false) }
            + closing.map { Pair(chip: last, button: $0, cut: false) }
            + [Pair(chip: last, button: .b4, cut: true), Pair(chip: last, button: nil, cut: true)]
    }

    /// The part of the viewport an instance's header row may stand in
    /// (§3.2): 8 points in from the screen's sides, and 8 points short of
    /// each of `hud`'s regions whose height on screen overlaps `row`'s. The
    /// regions are in viewport coordinates: the HUD's top buttons (World
    /// and Jump), Refresh, and a listing problem, all on the right.
    nonisolated static func visible(viewport: CGSize, hud: [CGRect], row: ClosedRange<CGFloat>) -> CGRect {
        var maxX = viewport.width - 8
        for region in hud where region.minY < row.upperBound && region.maxY > row.lowerBound {
            maxX = min(maxX, region.minX - 8)
        }
        return CGRect(x: 8, y: 0, width: max(maxX - 8, 0), height: viewport.height)
    }

    /// The least a cut chip takes, `size` its type size, `name` the name it
    /// draws, with its info button where it has one: as the mockup has it,
    /// its padding and its name cut to its first character and "…", or
    /// whole where that is narrower, measured in the name's font; and the
    /// info button with the space before it, estimated at 1.2 × `size`.
    /// Rounded up to the point, and held at or above the chip drawn so
    /// (`HeaderLadderTests`). The fold stands where this, the gap and the
    /// button's least form do not fit, so a chip beside a button always
    /// shows at least its name's first character.
    static func leastChip(name: String, size: CGFloat, info: Bool) -> CGFloat {
        let whole = FarCastSheetLayer.textWidth(name, size: size, weight: .bold)
        let cut = FarCastSheetLayer.textWidth(String(name.prefix(1)) + "…", size: size, weight: .bold)
        return (0.9 * size + min(whole, cut)).rounded(.up) + (info ? 1.2 * size : 0)
    }

    /// Whether the chip carries its info button: a live instance whose read
    /// failed somewhere, or saw what it could not draw.
    private var hasInfo: Bool {
        showsReadState && (!instance.problems.isEmpty || !instance.caveats.isEmpty)
    }

    /// What the chip says, roomiest first. With problems: both spending
    /// parts and the read time, then the share, then what failed without
    /// the read time beside the share, then without the share, then at its
    /// shortest, then the name alone. Without problems, the spending goes
    /// last, before the name.
    static func variants(_ instance: Instance, showsReadState: Bool) -> [Variant] {
        let spending = instance.spending
        let full = Format.spending(spending), share = Format.share(spending)
        let readState = showsReadState ? Format.readState(instance) : nil
        var variants = [Variant(spending: full, readState: readState), Variant(spending: share, readState: readState)]
        if showsReadState, let brief = Format.readState(instance, brief: true) {
            variants += [Variant(spending: share, readState: brief), Variant(spending: nil, readState: brief)]
            if let headline = Format.readHeadline(instance), headline != brief {
                variants.append(Variant(spending: nil, readState: headline))
            }
        } else if readState != nil {
            variants.append(Variant(spending: share, readState: nil))
        }
        variants.append(Variant(spending: nil, readState: nil, truncates: true))
        // What a chip that says the spending says of the floor and the
        // checkpoint (`Format.spending`, `Format.share`).
        var says: Set<SystemGlance.ChipFact> = []
        if spending.isRead, spending.floor != nil { says.insert(.atFloor) }
        if spending.isRead, spending.isCheckpointStale { says.insert(.checkpointStale) }
        for i in variants.indices where variants[i].spending != nil {
            variants[i].says = says
        }
        return variants
    }

    /// The chip's type size at a scale: 96 units (`MapMetrics.unit`),
    /// between 13 and 28 points.
    static func size(at scale: CGFloat, unit: CGFloat) -> CGFloat {
        min(max(96 * unit * scale, 13), 28)
    }

    /// Where the row stands on screen, top to foot, `rect` its header band:
    /// on the band's foot, at least the chip's type size and 12 points
    /// tall, so far out it rises above the wall.
    static func row(_ rect: CGRect, scale: CGFloat, unit: CGFloat) -> ClosedRange<CGFloat> {
        (rect.maxY - max(rect.height, size(at: scale, unit: unit) + 12))...rect.maxY
    }

    var body: some View {
        let size = Self.size(at: scale, unit: metrics.unit)
        // The open sheet hangs across from the same inset
        // (`FarCastSheet.across`), so its right edge stands under the
        // button's trailing end.
        let inset = FarCastSheet.rowInset(scale: scale, side: metrics.territoryInset.side)
        let height = max(rect.height, size + 12)
        let band = Self.band(rect.insetBy(dx: inset, dy: 0), within: visible)
        let variants = Self.variants(instance, showsReadState: showsReadState)
        Group {
            if let glance {
                let pairs = Self.pairs(variants, glance: glance)
                ViewThatFits(in: .horizontal) {
                    ForEach(pairs.indices, id: \.self) { i in
                        header(pairs[i], size: size, variants: variants, glance: glance)
                    }
                }
            } else {
                ViewThatFits(in: .horizontal) {
                    ForEach(variants.indices, id: \.self) { i in
                        chip(size: size, variants[i])
                    }
                }
            }
        }
        .accessibilityElement(children: .contain)
        // While its FarCast menu is open, read first, and its sheet right
        // after it (`FarCastSheetLayer`).
        .accessibilitySortPriority(isOpen ? 2 : 0)
        .frame(width: max(band.width, 1), height: height, alignment: .leading)
        .position(x: band.midX, y: rect.maxY - height / 2)
    }

    /// Where the chip may stand: its band, cut across to what is on screen,
    /// or the band itself when none of it is. Only its width is cut; it
    /// keeps its place above the wall.
    static func band(_ band: CGRect, within visible: CGRect) -> CGRect {
        let left = max(band.minX, visible.minX), right = min(band.maxX, visible.maxX)
        return right - left < 1 ? band : CGRect(x: left, y: band.minY, width: right - left, height: band.height)
    }

    /// The ladder for this chip's `variants` beside `glance`'s button,
    /// leaving out a B2 that would have no phrase to say.
    static func pairs(_ variants: [Variant], glance: SystemGlance) -> [Pair] {
        let hasPhrase = glance.say(chipSays: variants.first?.says ?? []).phrase != nil
        return ladder(variants: variants.count, middle: 2..<max(2, variants.count - 1), hasPhrase: hasPhrase).filter { pair in
            pair.button != .b2 || glance.say(chipSays: variants[pair.chip].says).phrase != nil
        }
    }

    /// One rung of the ladder as it is drawn: the chip at the band's left,
    /// the button at its right end, at least `max(8, 0.6 × size)` apart; or
    /// the fold. A cut chip's rung reports, as its ideal width, the least
    /// chip (`leastChip`), the gap and the button's least form, so the fold
    /// stands only where those do not fit.
    @ViewBuilder
    func header(_ pair: Pair, size: CGFloat, variants: [Variant], glance: SystemGlance) -> some View {
        let variant = Variant(
            spending: variants[pair.chip].spending, readState: variants[pair.chip].readState,
            truncates: pair.cut, says: variants[pair.chip].says
        )
        let said = glance.say(chipSays: variant.says)
        let gap = max(8, 0.6 * size)
        if let form = pair.button {
            let row = HStack(spacing: 0) {
                chip(size: size, variant)
                    .layoutPriority(1)
                Spacer(minLength: gap)
                FarCastButton(glance: glance, said: said, form: form, size: size, isOpen: isOpen, toggle: toggle, open: openCard, tap: tap)
            }
            if pair.cut {
                let least = FarCastButton.leastWidth(
                    size: size, badge: said.badge != nil, ringed: glance.dots.contains(where: \.ownSectionNotRead)
                )
                row.frame(minWidth: 0, idealWidth: Self.leastChip(name: Display.name(instance.id), size: size, info: hasInfo) + gap + least, maxWidth: .infinity, alignment: .leading)
            } else {
                row
            }
        } else {
            chip(size: size, variant, foldDot: glance.worst.map { palette.tone($0) })
        }
    }

    /// The chip, saying `variant`; folded, with `foldDot`, the worst
    /// colour's 8-point dot, inside it at its trailing end.
    func chip(size: CGFloat, _ variant: Variant, foldDot: Color? = nil) -> some View {
        let spending = instance.spending
        let hasProblems = !instance.problems.isEmpty || instance.status == .deleting
        return HStack(alignment: .center, spacing: size * 0.45) {
            Button(action: action) {
                HStack(alignment: .firstTextBaseline, spacing: size * 0.5) {
                    Text(Display.name(instance.id))
                        .font(.system(size: size, weight: .bold))
                        .foregroundStyle(palette.text)
                        .truncationMode(.tail)
                    if let text = variant.spending {
                        Text(text)
                            .font(.system(size: size * 0.62, weight: .medium, design: .monospaced))
                            .foregroundStyle(palette.level(spending.level))
                    }
                    if let readState = variant.readState {
                        Text(readState)
                            .font(.system(size: size * 0.55, weight: .medium))
                            .foregroundStyle(hasProblems ? palette.warning : palette.secondaryText)
                    }
                }
            }
            .buttonStyle(.plain)
            .accessibilityLabel(([Display.name(instance.id), Format.spendingSpoken(spending)]
                + (showsReadState ? Format.readState(instance).map { [$0] } ?? [] : [])
                + (alert.map { [Display.message($0.title)] } ?? [])).joined(separator: ", "))
            if hasInfo {
                ReadDetailsButton(instance: instance, size: size * 0.6)
                    .layoutPriority(1)
            }
            if let foldDot {
                Circle()
                    .fill(foldDot)
                    .frame(width: 8, height: 8)
                    .accessibilityHidden(true)
            }
        }
        .lineLimit(1)
        // Every variant but the last stands at its own width, for the
        // container to choose by; the last takes the band and cuts its name.
        .fixedSize(horizontal: !variant.truncates, vertical: true)
        // Drawn small, the chip may stand partly on the open wallpaper, so it
        // carries its own ground.
        .padding(.horizontal, size * 0.45)
        .padding(.vertical, size * 0.16)
        .background(palette.chip, in: Capsule())
        .overlay {
            if let alert {
                Capsule().strokeBorder(palette.severity(alert.severity), lineWidth: 2)
            }
        }
        .mapName()
        .anchorPreference(key: HeaderFrames.self, value: .bounds) {
            [HeaderFrames.Frame(instance: instance.id, part: .chip, bounds: $0, anchorWidth: 0)]
        }
    }
}

/// The info button on an instance's chip, and what it opens: each part of
/// the last read that failed, in the map's sentence and then in the CLI's
/// own words, whole; and what the read saw and could not draw. This is the
/// one place the CLI's message is shown, for the whole instance.
struct ReadDetailsButton: View {
    let instance: Instance
    let size: CGFloat
    @State private var isPresented = false
    @Environment(\.palette) private var palette

    var body: some View {
        Button {
            isPresented = true
        } label: {
            Image(systemName: "info.circle")
                .font(.system(size: size, weight: .semibold))
                .foregroundStyle(instance.problems.isEmpty ? palette.secondaryText : palette.warning)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help("What the last read could not do, in farcast's own words")
        .accessibilityLabel("Details of \(Display.name(instance.id))'s last read")
        .popover(isPresented: $isPresented, arrowEdge: .bottom) {
            ReadDetails(instance: instance)
        }
    }
}

/// An instance's read problems, each as the map says it and as farcast
/// said it, and its caveats. Every message is drawn through
/// `Display.message`, which escapes what could reorder or hide text. It
/// scrolls, being off the map.
struct ReadDetails: View {
    let instance: Instance
    @Environment(\.palette) private var palette

    var body: some View {
        ScrollView {
            ReadDetailsContent(instance: instance)
        }
        .frame(idealWidth: 460, maxWidth: 460)
        .frame(minHeight: 120, idealHeight: 380, maxHeight: 560)
        .background(palette.panel)
        .presentationBackground(palette.panel)
        .environment(\.colorScheme, .dark)
    }
}

struct ReadDetailsContent: View {
    let instance: Instance
    @Environment(\.palette) private var palette

    /// The problems by what farcast said, in the order it first said it:
    /// sections that failed for one reason — a refused token stops every
    /// read after it — share one message, said once under their sentences.
    static func groups(_ problems: [SectionProblem]) -> [(sentences: [String], message: String)] {
        var groups: [(sentences: [String], message: String)] = []
        for problem in problems {
            if let i = groups.firstIndex(where: { $0.message == problem.message }) {
                if !groups[i].sentences.contains(problem.sentence) { groups[i].sentences.append(problem.sentence) }
            } else {
                groups.append(([problem.sentence], problem.message))
            }
        }
        return groups
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(verbatim: "\(Display.name(instance.id)): \(Format.readState(instance) ?? "")")
                .font(.headline)
                .foregroundStyle(palette.text)
            let groups = Self.groups(instance.problems)
            ForEach(groups.indices, id: \.self) { i in
                VStack(alignment: .leading, spacing: 4) {
                    ForEach(groups[i].sentences.indices, id: \.self) { j in
                        Text(groups[i].sentences[j])
                            .font(.callout.weight(.semibold))
                            .foregroundStyle(palette.warning)
                    }
                    Text(verbatim: Display.message(groups[i].message))
                        .font(.caption.monospaced())
                        .foregroundStyle(palette.secondaryText)
                        .padding(.top, 2)
                }
            }
            if !instance.caveats.isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    Text("What this read could not draw")
                        .font(.callout.weight(.semibold))
                        .foregroundStyle(palette.text)
                    ForEach(instance.caveats.indices, id: \.self) { i in
                        Text(verbatim: Display.message(instance.caveats[i]))
                            .font(.callout)
                            .foregroundStyle(palette.secondaryText)
                    }
                }
            }
        }
        .fixedSize(horizontal: false, vertical: true)
        .textSelection(.enabled)
        .padding(16)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(palette.panel)
    }
}

/// A group's name on its top band. Drag it to move the whole group; tap it to
/// frame the group. The name is drawn only where the band and the group are
/// drawn large enough to hold it (`shown`); where they are not, the header
/// draws nothing and is still the group's move handle, its tap and its
/// element for VoiceOver, which says what the name would.
struct GroupHeader: View {
    let group: AppGroup
    /// The header band, on screen.
    let rect: CGRect
    /// The whole group, on screen.
    let frame: CGRect
    let scale: CGFloat
    let model: WorldModel
    @Environment(\.palette) private var palette

    /// Whether a group's name is drawn: where its header band is drawn at
    /// least 9 points tall, `band`, and the group at least 60 points wide,
    /// `frameWidth`. Its type is never under 11 points, so on a smaller
    /// band it would lie over the group's panels and the row above.
    nonisolated static func shown(band: CGFloat, frameWidth: CGFloat) -> Bool {
        band >= 9 && frameWidth >= 60
    }

    /// What VoiceOver says of a header drawn `width` points wide: what its
    /// name says, the words a drawn name shows at that width, each after a
    /// comma: the group's name, that its applications were not read, its
    /// source from 300 points wide, and that it is illustrative from 200.
    nonisolated static func spoken(_ group: AppGroup, width: CGFloat) -> String {
        var words = [Display.name(group.namespace)]
        if let said = notRead(group) { words.append(said) }
        if width > 300 { words.append(Display.name(group.source)) }
        if group.isIllustrative, width > 200 { words.append("illustrative") }
        return words.joined(separator: ", ")
    }

    var body: some View {
        if Self.shown(band: rect.height, frameWidth: frame.width) {
            named
        } else {
            unnamed
        }
    }

    /// A header too small for its name: nothing drawn, and no name for a
    /// line to pass under, over the band, grown down to 21 points within
    /// the group, over its own panels, which lie above it and keep their
    /// taps, so it can be taken hold of.
    private var unnamed: some View {
        let height = min(max(rect.height, 21), max(frame.height, 1))
        return Color.clear
            .frame(width: max(rect.width, 1), height: height)
            .contentShape(Rectangle())
            .moveHandle(model, .group(group.id))
            .onTapGesture { model.fly(to: .group(group.id)) }
            .position(x: rect.midX, y: rect.minY + height / 2)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(Self.spoken(group, width: rect.width))
            .accessibilityAddTraits(.isButton)
            .accessibilityHint("Drag to move the group")
    }

    private var named: some View {
        let unit = model.metrics.unit
        let size = min(max(54 * unit * scale, 11), 22)
        let height = max(rect.height, 1)
        return HStack(spacing: size * 0.6) {
            Image(systemName: "shippingbox")
                .font(.system(size: size * 0.8))
                .foregroundStyle(palette.secondaryText)
            Text(Display.name(group.namespace))
                .font(.system(size: size, weight: .semibold))
                .foregroundStyle(palette.text)
            if let said = Self.notRead(group) {
                Text(verbatim: said)
                    .font(.system(size: size * 0.72, weight: .semibold))
                    .foregroundStyle(palette.warning)
            }
            if rect.width > 300 {
                Text(Display.name(group.source))
                    .font(.system(size: size * 0.72))
                    .foregroundStyle(palette.secondaryText)
            }
            if group.isIllustrative, rect.width > 200 {
                Text("illustrative")
                    .font(.system(size: size * 0.66, weight: .semibold))
                    .foregroundStyle(palette.illustrative)
                    .padding(.horizontal, 6)
                    .padding(.vertical, 2)
                    .overlay(Capsule().strokeBorder(palette.illustrative.opacity(0.7)))
            }
        }
        .lineLimit(1)
        // As wide as what is written, which the frame below puts at the
        // band's leading edge: a line passes under the name, and across the
        // rest of the band.
        .mapName()
        .padding(.horizontal, min(max(60 * unit * scale, 6), 24))
        // Centred down the band, which it may overflow a little at its
        // smallest, and no taller: it never grows over its own panels.
        .frame(width: max(rect.width, 1), height: height, alignment: .leading)
        .contentShape(Rectangle())
        .moveHandle(model, .group(group.id))
        .onTapGesture { model.fly(to: .group(group.id)) }
        .position(x: rect.midX, y: rect.minY + height / 2)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isButton)
        .accessibilityHint("Drag to move the group")
    }

    /// What the map says of a group whose applications the reader could not
    /// read (`AppGroup.appsProblem`, ADR 0023 M2.4): that they were not
    /// read, with the kind's label. Nil when they were read.
    nonisolated static func notRead(_ group: AppGroup) -> String? {
        group.appsProblem.map(ProblemText.groupNotRead)
    }
}
