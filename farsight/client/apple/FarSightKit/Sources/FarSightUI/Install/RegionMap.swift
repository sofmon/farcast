import SwiftUI
import FarSightCore

/// The world in dots on a pane's glass, and on it a dot a region. A press on
/// one selects it; a press on several too close to tell apart goes in on them.
///
/// It is drawn from the land mask compiled into the app, so choosing a place
/// asks no map service for one and tells nobody which was looked at.
struct RegionMap: View {
    /// In the list's order, which VoiceOver reads them in too.
    let regions: [Region]
    let selected: String
    let map: RegionMapModel
    let pick: (String) -> Void
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    static let shape = RoundedRectangle(cornerRadius: 14, style: .continuous)

    /// Where the button to the list lies over a map of `size`, which the
    /// labels keep out of.
    nonisolated static func corner(in size: CGSize) -> CGRect {
        CGRect(x: size.width - 80, y: 0, width: 80, height: 36)
    }

    /// Where the button back to the whole world lies, on a map gone in on.
    nonisolated static func foot(in size: CGSize) -> CGRect {
        CGRect(x: 0, y: size.height - 36, width: 128, height: 36)
    }

    var body: some View {
        GeometryReader { proxy in
            let size = proxy.size
            TimelineView(.animation(minimumInterval: nil, paused: map.flight == nil)) { timeline in
                RegionMapDrawing(regions: regions, selected: selected, map: map, camera: map.camera(at: timeline.date, in: size))
            }
            .contentShape(Rectangle())
            .onTapGesture { point in
                if let id = map.press(at: point, in: regions) { pick(id) }
            }
            .modifier(RegionMapGestures(map: map))
            .onContinuousHover { phase in
                switch phase {
                case .active(let point): map.hover(point, in: regions)
                case .ended: map.hover(nil, in: regions)
                }
            }
            #if os(macOS)
            .pointerStyle(pointer)
            .background(
                ScrollWheelReader(isEnabled: true) { delta, point, precise, command, momentum in
                    map.scrolled(by: delta, at: point, precise: precise, command: command, momentum: momentum)
                }
            )
            #endif
            .accessibilityHidden(true)
            .overlay(alignment: .topLeading) { elements(in: size) }
            .onAppear { map.viewportChanged(to: size) }
            .onChange(of: size) { _, size in map.viewportChanged(to: size) }
        }
        .overlay(alignment: .bottomLeading) {
            if !map.showsWholeWorld {
                Button { map.showWholeWorld() } label: { Label("Whole world", systemImage: "globe") }
                    .hudButton()
                    .padding(4)
            }
        }
        .clipShape(Self.shape)
        .onChange(of: reduceMotion, initial: true) { _, on in map.reduceMotion = on }
    }

    #if os(macOS)
    /// What a press here would do.
    private var pointer: PointerStyle? {
        switch map.under {
        case .region: .link
        case .closer: .zoomIn
        case .nothing: nil
        }
    }
    #endif

    /// Over the drawing, which is not in the accessibility tree, an element
    /// at each region's dot, where the camera rests. They draw nothing, and
    /// a press goes through them to the map.
    private func elements(in size: CGSize) -> some View {
        let camera = map.camera(at: .distantFuture, in: size)
        return ZStack(alignment: .topLeading) {
            ForEach(Array(regions.enumerated()), id: \.element.id) { index, region in
                let point = camera.screen(WorldProjection.point(region), in: size)
                if CGRect(origin: .zero, size: size).contains(point) {
                    Color.clear
                        .frame(width: 2 * RegionPick.reach, height: 2 * RegionPick.reach)
                        .accessibilityElement()
                        .accessibilityLabel(Text(verbatim: RegionWords.spoken(region)))
                        .accessibilityValue(Text(verbatim: RegionWords.state(region, selected: region.id == selected)))
                        .accessibilityAddTraits(region.id == selected ? [.isButton, .isSelected] : [.isButton])
                        .accessibilityAction { pick(region.id) }
                        .accessibilitySortPriority(Double(regions.count - index))
                        .position(point)
                }
            }
        }
        .frame(width: size.width, height: size.height, alignment: .topLeading)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Map of the regions")
        .allowsHitTesting(false)
    }
}

/// Drag to move the map and pinch to zoom it. `@GestureState` resets when a
/// gesture is cancelled as well as when it ends, as `CameraGestures` has it.
private struct RegionMapGestures: ViewModifier {
    let map: RegionMapModel
    @GestureState private var panning = false
    @GestureState private var pinching = false

    func body(content: Content) -> some View {
        content
            .gesture(
                DragGesture(minimumDistance: 3)
                    .updating($panning) { _, state, _ in state = true }
                    .onChanged { map.pan($0.translation) }
            )
            .simultaneousGesture(
                MagnifyGesture()
                    .updating($pinching) { _, state, _ in state = true }
                    .onChanged { map.pinch($0.magnification, at: $0.startLocation) }
            )
            .onChange(of: panning) { _, active in
                if !active { map.panEnded() }
            }
            .onChange(of: pinching) { _, active in
                if !active { map.pinchEnded() }
            }
    }
}

/// One frame of the map.
private struct RegionMapDrawing: View {
    let regions: [Region]
    let selected: String
    let map: RegionMapModel
    let camera: Camera
    @Environment(\.palette) private var palette

    var body: some View {
        let palette = self.palette
        // The one under the pointer, or those a press goes in on, the
        // nearest first.
        let under: [String] = switch map.under {
        case .region(let id): [id]
        case .closer(let ids): ids
        case .nothing: []
        }
        let hovered = under.first
        let land = map.land(at: camera.scale)
        let isIn = !map.showsWholeWorld
        Canvas { context, size in
            let screen = CGRect(origin: .zero, size: size)
            Self.draw(land.dots, spacing: land.spacing, camera: camera, in: size, context, color: palette.landDot)

            // The one selected last, so no other covers it.
            let drawn = regions
                .map { (region: $0, point: camera.screen(WorldProjection.point($0), in: size)) }
                .filter { screen.insetBy(dx: -RegionMark.ring, dy: -RegionMark.ring).contains($0.point) }
            func rank(_ region: Region) -> Int { region.id == selected ? 2 : region.id == hovered ? 1 : 0 }
            for (region, point) in drawn.sorted(by: { rank($0.region) < rank($1.region) }) {
                RegionMark.draw(region, at: point, selected: region.id == selected, hovered: region.id == hovered, context, palette)
            }

            let marks = Dictionary(uniqueKeysWithValues: drawn.map { region, point in
                (region.id, RegionMark.frame(at: point, selected: region.id == selected))
            })
            var texts: [String: GraphicsContext.ResolvedText] = [:]
            let labels = drawn.map { region, point in
                let always = rank(region) > 0
                let text = context.resolve(Self.label(region, selected: region.id == selected, under: region.id == hovered ? under.count : 0, palette))
                texts[region.id] = text
                let measured = text.measure(in: CGSize(width: size.width * 0.8, height: size.height))
                let own = RegionMark.frame(at: point, selected: region.id == selected)
                return RegionMapLabels.Label(
                    id: region.id, mark: region.id == hovered ? under.compactMap { marks[$0] }.reduce(own) { $0.union($1) } : own,
                    size: CGSize(width: measured.width + 2 * Self.padding.width, height: measured.height + 2 * Self.padding.height),
                    always: always
                )
            }
            // The one under the pointer first: it is the one being read.
            let order = labels.sorted { ($0.id == hovered ? 0 : 1) < ($1.id == hovered ? 0 : 1) }
            let placed = RegionMapLabels.placed(order, in: screen.insetBy(dx: 4, dy: 4), clearOf: [RegionMap.corner(in: size)] + (isIn ? [RegionMap.foot(in: size)] : []))
            for label in order.reversed() {
                guard let box = placed[label.id], let text = texts[label.id] else { continue }
                if label.always {
                    let chip = RoundedRectangle(cornerRadius: 5, style: .continuous).path(in: box)
                    context.fill(chip, with: .color(palette.chip))
                    context.stroke(chip, with: .color(label.id == selected ? palette.focus : palette.panelStroke), lineWidth: 1)
                }
                context.draw(text, in: box.insetBy(dx: Self.padding.width, dy: Self.padding.height))
            }
        }
    }

    /// Between a label's words and its edge.
    private static let padding = CGSize(width: 5, height: 2)

    /// A region's label. `under` is how many regions a press where the
    /// pointer is means, of which this is the nearest: one, which is named in
    /// full, its country too, or several, which the press goes in on. None is
    /// its place alone.
    private static func label(_ region: Region, selected: Bool, under: Int, _ palette: Palette) -> Text {
        if under > 0 {
            let title = under == 1 ? RegionWords.named(region) : RegionWords.crowd(under)
            let detail = under == 1 ? Display.name(region.id) : RegionWords.closer
            return Text("\(Text(verbatim: title).font(.callout.weight(.semibold)).foregroundStyle(palette.text))\n\(Text(verbatim: detail).font(.caption).foregroundStyle(palette.secondaryText))")
        }
        return Text(verbatim: RegionWords.short(region))
            .font(selected ? .callout.weight(.semibold) : .caption)
            .foregroundStyle(selected ? palette.text : palette.secondaryText)
    }

    /// The land, a round dot a square of the mask.
    private static func draw(
        _ dots: [CGPoint], spacing: CGFloat, camera: Camera, in size: CGSize, _ context: GraphicsContext, color: Color
    ) {
        let across = min(max(spacing * 0.45, 1.5), 5)
        let visible = camera.visibleWorld(in: size).insetBy(dx: -across / camera.scale, dy: -across / camera.scale)
        var land = Path()
        for dot in dots where visible.contains(dot) {
            let p = camera.screen(dot, in: size)
            land.addEllipse(in: CGRect(x: p.x - across / 2, y: p.y - across / 2, width: across, height: across))
        }
        context.fill(land, with: .color(color))
    }
}

/// A region's mark, on the map and beside its name in the list: a round dot,
/// or, where only some customers may use it, a hollow diamond. The selected
/// one is larger and ringed.
enum RegionMark {
    static let size: CGFloat = 4
    static let selectedSize: CGFloat = 5.5
    /// How far from the middle the selected one's ring is.
    static let ring: CGFloat = 10

    /// What a mark at `point` covers, which labels keep clear of.
    static func frame(at point: CGPoint, selected: Bool) -> CGRect {
        let out = (selected ? ring : size) + 1
        return CGRect(x: point.x - out, y: point.y - out, width: 2 * out, height: 2 * out)
    }

    static func path(_ region: Region, at point: CGPoint, size: CGFloat) -> Path {
        guard region.access != .open else {
            return Path(ellipseIn: CGRect(x: point.x - size, y: point.y - size, width: 2 * size, height: 2 * size))
        }
        // A little larger than the dot, to look its size.
        let out = size * 1.35
        var path = Path()
        path.move(to: CGPoint(x: point.x, y: point.y - out))
        path.addLine(to: CGPoint(x: point.x + out, y: point.y))
        path.addLine(to: CGPoint(x: point.x, y: point.y + out))
        path.addLine(to: CGPoint(x: point.x - out, y: point.y))
        path.closeSubpath()
        return path
    }

    static func draw(_ region: Region, at point: CGPoint, selected: Bool, hovered: Bool, _ context: GraphicsContext, _ palette: Palette) {
        let color = selected ? palette.focus : palette.text
        if selected {
            let ring = Path(ellipseIn: CGRect(x: point.x - Self.ring, y: point.y - Self.ring, width: 2 * Self.ring, height: 2 * Self.ring))
            context.fill(ring, with: .color(palette.casing.opacity(0.75)))
            context.stroke(ring, with: .color(color), lineWidth: 2)
        }
        let mark = path(region, at: point, size: selected || hovered ? selectedSize : size)
        // The ground's own colour round it, so dots that touch stay apart.
        context.stroke(mark, with: .color(palette.casing), lineWidth: 3)
        if region.access == .open {
            context.fill(mark, with: .color(color))
        } else {
            context.fill(mark, with: .color(palette.casing))
            context.stroke(mark, with: .color(color), lineWidth: 1.5)
        }
    }
}

private extension Palette {
    /// The land's dots: the grid's white, stronger, since here the dots are
    /// what is read and not what lies under it.
    var landDot: Color { Color.white.opacity(0.2) }
}
