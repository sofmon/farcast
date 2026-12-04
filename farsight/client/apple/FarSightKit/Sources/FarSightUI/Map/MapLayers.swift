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
            let scale = camera.scale

            for territory in geometry.territories.values {
                let rect = camera.screen(territory.frame, in: viewport)
                guard rect.intersects(screen) else { continue }
                let wall = Self.wall(rect, at: scale)
                context.fill(wall, with: .color(palette.territorySurface))
                context.stroke(wall, with: .color(palette.wall), lineWidth: min(max(10 * scale, 1.5), 4))

                // Each gate's band, see-through, so the wall and the
                // wallpaper show in it. The lines that cross the wall are
                // drawn over it, and the over tier draws it again over them,
                // where they are (`ConnectionLayer.drawBands`): so the band
                // lies over the lines, and they show through it.
                for gate in [territory.inGate, territory.outGate] {
                    let band = Capsule().path(in: Self.band(gate, camera: camera, viewport: viewport))
                    context.fill(band, with: .color(palette.observed.opacity(Self.bandOpacity)))
                    context.stroke(band, with: .color(palette.observed), lineWidth: Self.bandStroke)
                }
            }

            for (id, group) in geometry.groups {
                let rect = camera.screen(group.frame, in: viewport)
                guard rect.intersects(screen) else { continue }
                let info = index.groups[id]
                let frame = RoundedRectangle(cornerRadius: max(3, 44 * scale), style: .continuous).path(in: rect)
                context.fill(frame, with: .color(palette.groupSurface))
                let illustrative = info?.isIllustrative ?? false
                let unread = info?.appsProblem != nil
                let stroke = illustrative ? palette.illustrative.opacity(0.7)
                    : unread ? palette.warning.opacity(0.6)
                    : (info?.isSystem ?? false) ? palette.systemGroupStroke : palette.groupStroke
                context.stroke(frame, with: .color(stroke), style: StrokeStyle(lineWidth: 1.5, dash: illustrative || unread ? [7, 5] : []))
                // A group whose applications were not read and that holds
                // none a line names says so where its panels would be; one
                // that holds some says it on its header (GroupHeader).
                if let info, info.apps.isEmpty, let said = GroupHeader.notRead(info) {
                    let top = camera.screen(group.header, in: viewport).maxY
                    let size = min(max(54 * scale, 11), 22) * 0.8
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
    /// into says so at its IN gate.
    nonisolated static func gates(_ territory: WorldGeometry.Territory, tunnelled: Bool) -> [Gate] {
        [
            Gate(point: territory.inGate.top, label: tunnelled ? "IN · your tunnel" : "IN", before: true),
            Gate(point: territory.outGate.top, label: "OUT · FatLine egress", before: false),
        ]
    }

    /// How wide a gate's band is drawn at a scale, in points.
    nonisolated static func bandWidth(at scale: CGFloat) -> CGFloat {
        min(max(36 * scale, 7), 14)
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
            [territory.inGate, territory.outGate].map { band($0, camera: camera, viewport: viewport) }
        }
    }

    /// Where a gate's band is drawn, on screen: along its wall from the
    /// band's top end to its bottom end, as wide as `bandWidth`, its round
    /// ends centred on those ends.
    nonisolated static func band(_ gate: WorldGeometry.Gate, camera: Camera, viewport: CGSize) -> CGRect {
        let top = camera.screen(gate.top, in: viewport)
        let bottom = camera.screen(CGPoint(x: gate.x, y: gate.y1), in: viewport)
        let width = bandWidth(at: camera.scale)
        return CGRect(x: top.x - width / 2, y: top.y - width / 2, width: width, height: bottom.y - top.y + width)
    }

    /// At this scale and below, the gates' labels are not drawn.
    static let gateLabelScale: CGFloat = 0.025

    /// Where a gate's label is written, `gate` the band's top end on screen:
    /// the end of its text before the gate, or its start after it, level
    /// with the text's middle, 8 points above the band's round top.
    nonisolated static func gateLabelPoint(_ gate: CGPoint, before: Bool, at scale: CGFloat) -> CGPoint {
        let width = bandWidth(at: scale)
        return CGPoint(x: gate.x + (before ? -(width + 6) : width + 6), y: gate.y - width / 2 - 8)
    }

    /// An instance's wall drawn at `rect`. The wallpaper's frosted form is
    /// cut to the same shape, and the ground's dots kept out of it.
    nonisolated static func wall(_ rect: CGRect, at scale: CGFloat) -> Path {
        RoundedRectangle(cornerRadius: max(4, 90 * scale), style: .continuous).path(in: rect)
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
    /// chip, "OUT · FatLine egress" beside the widest band, reaches about
    /// 141 points.
    static let reach: CGFloat = 160

    /// How far above its wall's top a gate's label may rise, and more: it
    /// stands above its band's top end, `Metrics.territoryInset.top` below
    /// the wall's top, and at the smallest scale the labels are drawn at,
    /// its chip rises about 15 points above the wall.
    static let rise: CGFloat = 24

    var body: some View {
        if camera.scale > TerritoryLayer.gateLabelScale {
            ForEach(model.world.instances) { instance in
                if let territory = model.geometry.territories[instance.id],
                   Self.reachable(camera.screen(territory.frame, in: viewport)).intersects(screen) {
                    ForEach(TerritoryLayer.gates(territory, tunnelled: model.tunnelled.contains(instance.id)), id: \.before) { gate in
                        GateLabel(gate: gate, point: camera.screen(gate.point, in: viewport), scale: camera.scale)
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
    @Environment(\.palette) private var palette

    /// The chip's room around its text, across and down.
    static let padding = CGSize(width: 7, height: 3)

    var body: some View {
        let at = TerritoryLayer.gateLabelPoint(point, before: gate.before, at: scale)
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
                Self.card(context, rect, title: Display.name(host.name), note: Display.name(host.note), color: color, dash: dash, scale: camera.scale, palette: palette)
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
                Self.card(context, rect, title: Display.name(device.name), note: note, color: color, dash: [], scale: camera.scale, palette: palette)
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
        palette: Palette
    ) {
        let shape = RoundedRectangle(cornerRadius: max(3, 30 * scale), style: .continuous).path(in: rect)
        context.fill(shape, with: .color(palette.panel))
        context.stroke(shape, with: .color(color), style: StrokeStyle(lineWidth: 1.5, dash: dash))
        guard rect.width > 70 else { return }
        var context = context
        context.clip(to: shape)
        let size = min(max(44 * scale, 9), 16)
        let inset = min(max(30 * scale, 6), 16)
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
/// failed. Tap to frame it.
///
/// The chip never runs past its band, nor off the screen: where the whole
/// of it does not fit, it says less (`variants`). What failed outlives the
/// spending: a share from a snapshot the latest read could not renew would
/// pass for current, so the spending goes before what failed does, and what
/// failed is said at its shortest before the chip is the name alone, which
/// it keeps however small the instance is drawn — cut short, never past its
/// band. What failed is counted, never listed; the CLI's own words for it
/// are behind the chip's info button, once for the instance.
struct TerritoryLabel: View {
    let instance: Instance
    let rect: CGRect
    let scale: CGFloat
    /// The instance's most urgent alert: the chip takes its colour.
    var alert: WorldAlert? = nil
    /// Whether to say when the instance was read: only a live world is read.
    var showsReadState = false
    /// The part of the viewport the chip may stand in.
    var visible: CGRect = .infinite
    let action: () -> Void
    @Environment(\.palette) private var palette

    /// One way of saying the chip: its spending and read state, either nil
    /// when left out, and whether its name is cut short to fit.
    struct Variant: Equatable {
        var spending: String?
        var readState: String?
        var truncates = false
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
        return variants
    }

    /// The chip's type size at a scale.
    static func size(at scale: CGFloat) -> CGFloat {
        min(max(96 * scale, 13), 28)
    }

    var body: some View {
        let size = Self.size(at: scale)
        let inset = min(max(160 * scale, 10), 40)
        let height = max(rect.height, size + 12)
        let band = Self.band(rect.insetBy(dx: inset, dy: 0), within: visible)
        let variants = Self.variants(instance, showsReadState: showsReadState)
        ViewThatFits(in: .horizontal) {
            ForEach(variants.indices, id: \.self) { i in
                chip(size: size, variants[i])
            }
        }
        .accessibilityElement(children: .contain)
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

    func chip(size: CGFloat, _ variant: Variant) -> some View {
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
            if showsReadState, !instance.problems.isEmpty || !instance.caveats.isEmpty {
                ReadDetailsButton(instance: instance, size: size * 0.6)
                    .layoutPriority(1)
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
/// frame the group.
struct GroupHeader: View {
    let group: AppGroup
    /// The header band, on screen.
    let rect: CGRect
    /// The whole group, on screen: the header never reaches outside it.
    let frame: CGRect
    let scale: CGFloat
    let model: WorldModel
    @Environment(\.palette) private var palette

    var body: some View {
        let size = min(max(54 * scale, 11), 22)
        let height = min(max(rect.height, size + 10), frame.height)
        HStack(spacing: size * 0.6) {
            Image(systemName: group.isSystem ? "gearshape.2.fill" : "shippingbox")
                .font(.system(size: size * 0.8))
                .foregroundStyle(palette.secondaryText)
            Text(group.isSystem ? "FarCast" : Display.name(group.namespace))
                .font(.system(size: size, weight: .semibold))
                .foregroundStyle(palette.text)
            if let said = Self.notRead(group) {
                Text(verbatim: said)
                    .font(.system(size: size * 0.72, weight: .semibold))
                    .foregroundStyle(palette.warning)
            }
            if rect.width > 300 {
                Text(group.isSystem ? "the OS itself, shown as apps" : Display.name(group.source))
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
        .padding(.horizontal, min(max(60 * scale, 6), 24))
        .frame(width: max(rect.width, 1), height: height, alignment: .leading)
        .contentShape(Rectangle())
        .moveHandle(model, .group(group.id))
        .onTapGesture { model.fly(to: .group(group.id)) }
        // Grown to stay legible when small, it grows down over its own
        // panels (which sit above it and keep their taps), never up over the
        // instance's label.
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
