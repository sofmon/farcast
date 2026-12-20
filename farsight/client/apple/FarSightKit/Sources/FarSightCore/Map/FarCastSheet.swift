import CoreGraphics

/// The sheet FarCast's button lays over its instance (the spec's §14.2): the
/// four components as cards, in world units, from the instance's territory,
/// the cards' width and their measured heights alone. It takes no camera,
/// and nothing on the map knows it exists: `WorldGeometry`, `Arrangement`
/// and the routes are the same with it open or closed.
///
/// A card is an app panel as wide as the screen, `cardWidth` (the map's
/// panel width), and exactly as tall as its content laid out at that width:
/// an app's 32-point title bar over its page, drawn whole at the camera's
/// scale, as a web page is: at one to one where the camera's scale is 1, so
/// one layout point is one world unit. Its height is only its content's,
/// never the screen's.
///
/// The cards stand in one column, TechnoCore, DataSphere, FatLine, then
/// Shrike, top to bottom, `cardGap` apart. The sheet is the cards with its
/// own chrome round them, sized in points at one to one, which follows none
/// of the map's spacing: `inset` a side, its title band's `titleBand` on top
/// and `bottom` under the last card, so a card's width and 40 wide. Its
/// right edge is the content's, the wall's side inset inside the wall, and
/// its top is the header row's foot, the wall's top inset under the wall's
/// top. Where the instance's content is narrower than a card and its two
/// insets, as one cell of content is on a screen whose shorter side is
/// under 333 points, the ground beside the cards narrows to what the
/// content leaves (`side`), so the sheet never reaches into the wall's side
/// insets, where the gates' lines end. It goes down, and may hang past the
/// instance's foot over whatever lies below.
///
/// It also carries the drawing's pure rules, in screen points: the glance's
/// two lines (§14.3), the tail up to the button and the drawn top (§14.5),
/// the marker level's names (§14.3), and where the sheet is drawn against
/// where the map puts it: hung from its button, down and across, and moved
/// at its depth, a layer over the map (`shift`, `LayerDepth`).
public struct FarCastSheet: Sendable, Equatable {
    /// TechnoCore, DataSphere, FatLine, then Shrike, top to bottom.
    public static let order = SystemGlance.order
    /// A card's title bar, in world units: an app's, 32 points tall at one
    /// to one (`AppPanel.titleBarHeight`). It is part of the card, so it
    /// scales with it. A card with no measured height is its bar alone.
    public static let cardTitleBar: CGFloat = 32
    /// Between two cards, in world units.
    public static let cardGap: CGFloat = 20
    /// The sheet's ground beside its cards, a side, in world units, where
    /// the instance's content leaves room for it (`side`).
    public static let inset: CGFloat = 20
    /// The sheet's top band, where its title row is, in world units.
    public static let titleBand: CGFloat = 44
    /// The sheet's ground under its last card, in world units.
    public static let bottom: CGFloat = 20

    public let instance: String
    /// In world units.
    public let frame: CGRect
    /// The sheet's top `FarCastSheet.titleBand` units, where its title row
    /// is.
    public let titleBand: CGRect
    /// Each card's rect, in world units: `cardWidth` wide and exactly its
    /// measured height tall.
    public let cards: [SystemRole: CGRect]
    /// The cards' width, in world units: the map's panel width when the
    /// sheet was laid out.
    public let cardWidth: CGFloat
    /// The sheet's ground beside its cards, a side, in world units:
    /// `inset`, or less where the instance's content, its wall's width less
    /// the wall's side insets, is narrower than a card and two insets;
    /// then half of what the content leaves beside a card, and never less
    /// than 0.
    public let side: CGFloat

    /// `territory` is the instance's wall's frame, laid out with `metrics`,
    /// whose wall insets place the sheet. Each card is `cardWidth` wide,
    /// the map's panel width, and as tall as its height in `heights`: its
    /// whole content's, title bar and page, measured at that width. A
    /// height missing from them, or one that is not a finite positive
    /// number, counts as `cardTitleBar`, so that card is its title bar
    /// alone.
    public init(instance: String, territory: CGRect, cardWidth: CGFloat, heights: [SystemRole: CGFloat], metrics: MapMetrics) {
        let cardWidth = cardWidth.isFinite ? max(cardWidth, 0) : 0
        let content = territory.width - 2 * metrics.territoryInset.side
        // What the content leaves beside a card, a side; within a billionth
        // of a unit of the inset it is the inset, so a wall's place does not
        // narrow the ground by its last bits.
        let room = (content - cardWidth) / 2
        let side = !room.isFinite || room >= Self.inset - 1e-9 ? Self.inset : max(room, 0)
        let width = cardWidth + 2 * side
        let minX = territory.maxX - metrics.territoryInset.side - width
        let minY = territory.minY + metrics.territoryInset.top
        var cards: [SystemRole: CGRect] = [:]
        var y = minY + Self.titleBand
        for (index, role) in Self.order.enumerated() {
            if index > 0 { y += Self.cardGap }
            let measured = heights[role] ?? 0
            let height = measured.isFinite && measured > 0 ? measured : Self.cardTitleBar
            cards[role] = CGRect(x: minX + side, y: y, width: cardWidth, height: height)
            y += height
        }
        self.instance = instance
        self.cards = cards
        self.cardWidth = cardWidth
        self.side = side
        frame = CGRect(x: minX, y: minY, width: width, height: y + Self.bottom - minY)
        titleBand = CGRect(x: minX, y: minY, width: width, height: Self.titleBand)
    }

    /// The card at `point`, in world units; nil between cards and off the
    /// sheet.
    public func role(at point: CGPoint) -> SystemRole? {
        Self.order.first { cards[$0]?.contains(point) == true }
    }

    // MARK: The glance's line

    /// A glance's line in at most two lines of `width` points (§14.3), as
    /// `measure` sizes text. Lines break only between `parts`, which are
    /// joined " · ", so no line ends on a separator and no part is split;
    /// only a first part wider than the line by itself breaks, by words. The
    /// second line keeps the whole parts that fit, and ends in " …" when
    /// some are left. Text that fits no line whole, not even one word of it,
    /// is cut with "…".
    public static func glanceLines(_ parts: [String], width: CGFloat, measure: (String) -> CGFloat) -> [String] {
        let separator = " · "
        let parts = parts.filter { !$0.isEmpty }
        guard !parts.isEmpty else { return [] }
        func fits(_ text: String) -> Bool {
            measure(text) <= width
        }
        // The second line: as many whole parts as fit, with " …" when some
        // are left; when not even the first fits, it is cut.
        func second(_ rest: [String]) -> String {
            var line = "", kept = 0
            while kept < rest.count {
                let next = line.isEmpty ? rest[kept] : line + separator + rest[kept]
                guard fits(next + (kept < rest.count - 1 ? " …" : "")) else { break }
                line = next
                kept += 1
            }
            if line.isEmpty { return cut(rest.joined(separator: separator), width: width, measure: measure) }
            return kept < rest.count ? line + " …" : line
        }
        var first = "", taken = 0
        while taken < parts.count {
            let next = first.isEmpty ? parts[taken] : first + separator + parts[taken]
            guard fits(next) else { break }
            first = next
            taken += 1
        }
        if taken == parts.count { return [first] }
        if !first.isEmpty { return [first, second(Array(parts[taken...]))] }
        // The first part alone is wider than the line: it breaks by words.
        let words = parts[0].split(separator: " ").map(String.init)
        var fitting = 0
        while fitting < words.count, fits(words[...fitting].joined(separator: " ")) {
            fitting += 1
        }
        let others = Array(parts.dropFirst())
        guard fitting > 0 else {
            return [cut(parts[0], width: width, measure: measure)] + (others.isEmpty ? [] : [second(others)])
        }
        let restOfFirst = words[fitting...].joined(separator: " ")
        let rest = (restOfFirst.isEmpty ? [] : [restOfFirst]) + others
        let head = words[..<fitting].joined(separator: " ")
        return rest.isEmpty ? [head] : [head, second(rest)]
    }

    /// `text` cut to `width` with an ellipsis, as many characters kept as
    /// fit; "…" alone when none does.
    public static func cut(_ text: String, width: CGFloat, measure: (String) -> CGFloat) -> String {
        if measure(text) <= width { return text }
        let characters = Array(text)
        var low = 0, high = characters.count
        while low < high {
            let mid = (low + high + 1) / 2
            if measure(String(characters[..<mid]) + "…") <= width { low = mid } else { high = mid - 1 }
        }
        return String(characters[..<low]) + "…"
    }

    // MARK: The tail and the top

    /// The triangle that rises from the sheet's top edge to the button's
    /// foot (§14.5), in screen points.
    public struct Tail: Sendable, Equatable {
        public let apex: CGPoint
        /// Where its base meets the sheet's top edge.
        public let base: ClosedRange<CGFloat>
        public let baseY: CGFloat
    }

    /// The tail of a sheet hung from its button (`shift`), from the sheet's
    /// drawn rect up to the capsule's foot: the whole gap, however tall, so
    /// it reaches the button, its apex under the centre of the button's
    /// least form, `anchorWidth` wide at the capsule's trailing end, on
    /// either side of the base and however far. Its base, clamp(1.2 ×
    /// height, 10, 20) wide, is centred at least `radius` + 10 in from the
    /// sheet's sides, so it keeps off the corners. The sheet hangs across
    /// too (`across`), its right edge under the button's trailing end, so
    /// where that end is on screen the anchor stands at most `radius` + 10
    /// less half `anchorWidth` past the base's right clamp, or inside it,
    /// and the tail leans by no more: the ground's radius stops growing at
    /// one to one (`FarCastSheetLayer.groundRadius`), so neither does that
    /// lean. The depth moves the sheet up to its reach either way of there,
    /// and the tail leans by that more. A button held short of the band's
    /// end, at the screen's edge or the HUD's, can stand far left of a
    /// sheet mostly off the screen, and the tail leans all the way to it.
    /// Where its upper part, above the line 1 under the chip's foot, would
    /// lie over the chip or within 10 of it across, it stops on that line;
    /// a chip beside the button that ends as low leaves it on the button's
    /// foot. Nil when the button is folded into the chip or publishes no
    /// frame (`capsule` nil), when the sheet is too narrow for a base, and
    /// when the height is under 1.5.
    public static func tail(sheet: CGRect, radius: CGFloat, capsule: CGRect?, chip: CGRect?, anchorWidth: CGFloat) -> Tail? {
        guard let capsule else { return nil }
        var height = sheet.minY - capsule.maxY
        let apexX = capsule.maxX - anchorWidth / 2
        let low = sheet.minX + radius + 10, high = sheet.maxX - radius - 10
        guard low <= high else { return nil }
        let baseX = min(max(apexX, low), high)
        guard baseX.isFinite, apexX.isFinite else { return nil }
        if let chip, height > sheet.minY - chip.maxY - 1 {
            // Its part above the line 1 under the chip's foot: from where
            // its sides cross that line, `crossing` of the way up from its
            // base, to its apex.
            let crossing = max(sheet.minY - chip.maxY - 1, 0) / max(height, 1e-9)
            let half = min(max(1.2 * height, 10), 20) / 2
            let left = baseX - half + (apexX - baseX + half) * crossing, right = baseX + half + (apexX - baseX - half) * crossing
            if chip.maxX > min(left, apexX) - 10, chip.minX < max(right, apexX) + 10 {
                height = sheet.minY - chip.maxY - 1
            }
        }
        guard height >= 1.5 else { return nil }
        let half = min(max(1.2 * height, 10), 20) / 2
        return Tail(apex: CGPoint(x: apexX, y: sheet.minY - height), base: (baseX - half)...(baseX + half), baseY: sheet.minY)
    }

    /// Where the sheet's drawn top stands, in screen points: 2 under each of
    /// its own header's frames (the chip, the button) whose x-range overlaps
    /// the sheet's, and the sheet's own top otherwise. Far out the header
    /// outgrows its row, the wall's top inset; the sheet's world frame does
    /// not move.
    public static func drawnTop(sheet: CGRect, ownHeader frames: [CGRect]) -> CGFloat {
        frames.reduce(sheet.minY) { top, frame in
            frame.minX < sheet.maxX && frame.maxX > sheet.minX ? max(top, frame.maxY + 2) : top
        }
    }

    // MARK: Hung from its button, at its depth

    /// How far under its button's foot the sheet hangs, in points.
    public static let hangGap: CGFloat = 8
    /// How far the sheet moves at its depth (`LayerDepth`), each way but
    /// up, in points, where its cards are full.
    public static let depthReach: CGFloat = 48
    /// The least the sheet's top keeps under its button's foot as it moves
    /// at its depth, in points.
    public static let buttonClearance: CGFloat = 2

    /// Where an instance's FarCast button's foot is drawn, from the header
    /// row's rule alone, not from the button's own frame, so the button
    /// folding into its chip during a pan never moves the sheet: the row is
    /// `band`'s height, or the chip's type size and 12 points where that is
    /// more, and ends on the band's foot; the button, `buttonHeight` tall
    /// (the UI measures it from its font), is centred in it. `band` is the
    /// instance's header band, on screen.
    public static func buttonFoot(band: CGRect, typeSize: CGFloat, buttonHeight: CGFloat) -> CGFloat {
        let row = max(band.height, typeSize + 12)
        return band.maxY - row / 2 + buttonHeight / 2
    }

    /// How far the sheet is drawn down from where the map puts it so it
    /// hangs from its button: up, so its top is `hangGap` under the
    /// button's foot, wherever the button stands farther above it; never
    /// down. Zoomed in, the header band outgrows the button, which stays
    /// in the band's middle, so the sheet rises with it; far out, where the
    /// sheet's top lies less than `hangGap` under the button, it stays.
    /// Both from the scale and the band, not the pan.
    public static func hang(sheetTop: CGFloat, buttonFoot: CGFloat) -> CGFloat {
        let hang = buttonFoot + hangGap - sheetTop
        return hang.isFinite ? min(0, hang) : 0
    }

    /// How far in from its header band's sides an instance's header row
    /// stands at `scale`, in points: the territory's side inset, `side`
    /// world units (`MapMetrics.territoryInset`), on screen, so the chip
    /// starts and the button ends on the content's edges, the sheet's right
    /// edge among them, but never more than 40 points or less than 10. The
    /// row (`TerritoryLabel`) and the sheet's hang across (`across`) read
    /// it, so they agree.
    public static func rowInset(scale: CGFloat, side: CGFloat) -> CGFloat {
        min(max(side * scale, 10), 40)
    }

    /// How far right the sheet is drawn from where the map puts it so it
    /// hangs from its button across too: so its right edge stands under the
    /// button's trailing end, where the header row ends, `rowInset` in from
    /// `band`'s right end, wherever that is right of the sheet's right
    /// edge; never left. The sheet's right edge stands the wall's side
    /// inset, `side` world units, in from the wall and the row's end at
    /// most 40 points, so where side × scale passes 40 the sheet moves right
    /// by side × scale − 40 points (the side inset is 0.2 of the map's
    /// shorter side: in a 1440 × 900 window 180 units, so closer than 0.22,
    /// and 140 at one to one); where side × scale is from 10
    /// to 40 they line up, and farther out the row ends less than 10 points
    /// left of the sheet's right edge, and the sheet stays. `band` is the
    /// instance's header band on screen, as the map puts it, not cut to
    /// what is in view: from the scale and the band alone, never the
    /// button's drawn frame, so a pan that holds the button at the screen's
    /// or the HUD's edge, or folds it into its chip, never moves the sheet.
    public static func across(sheet: CGRect, band: CGRect, scale: CGFloat, side: CGFloat) -> CGFloat {
        let across = band.maxX - rowInset(scale: scale, side: side) - sheet.maxX
        return across.isFinite ? max(0, across) : 0
    }

    /// How much of `depthReach` the sheet moves by at `scale`, for cards
    /// `cardWidth` world units wide, the screen's width: none while they are
    /// markers, up to the scale they turn glances at, an app's glance width
    /// on that screen over their width (`MapLevels.glanceWidth`); all of it
    /// from the scale they turn full at (`MapLevels.full`); and in
    /// proportion between, so far out the sheet stays put and it never
    /// jumps where its cards change level. Where the glance's scale is not
    /// under the full one, as on a screen under 225 points wide, none under
    /// `MapLevels.full` and all of it from there. Full, as a card's level
    /// counts it, within a billionth of the scale (`PanelLevel.card`), so a
    /// camera a last bit short of it moves the sheet its whole reach too.
    public static func depthRamp(scale: CGFloat, cardWidth: CGFloat) -> CGFloat {
        if scale >= MapLevels.full - 1e-9 { return 1 }
        let start = MapLevels.glanceWidth(screenWidth: cardWidth) / cardWidth
        let ramp = (scale - start) / (MapLevels.full - start)
        guard ramp.isFinite, MapLevels.full > start else { return scale >= MapLevels.full ? 1 : 0 }
        return min(max(ramp, 0), 1)
    }

    /// Where the sheet is drawn, against where the map puts it.
    public struct Shift: Sendable, Equatable {
        /// Down, from `hang`: zero or less.
        public let hang: CGFloat
        /// Across, from `across`: zero or more.
        public let across: CGFloat
        /// At its depth (`LayerDepth.offset`), worked out from the sheet
        /// hung both ways, `across` and `hang`.
        public let depth: CGVector
        /// How far it may move at its depth across and down; zero under
        /// Reduce Motion.
        public let reach: CGFloat
        /// How far it may move up at its depth: to `buttonClearance` under
        /// its button's foot, and no more than `reach`.
        public let up: CGFloat
        /// The button's foot (`buttonFoot`), on screen.
        public let buttonFoot: CGFloat

        public init(hang: CGFloat, across: CGFloat, depth: CGVector, reach: CGFloat, up: CGFloat, buttonFoot: CGFloat) {
            self.hang = hang
            self.across = across
            self.depth = depth
            self.reach = reach
            self.up = up
            self.buttonFoot = buttonFoot
        }

        /// What the whole sheet is moved by, on screen: the hang, across
        /// and down, and the depth.
        public var offset: CGVector {
            CGVector(dx: across + depth.dx, dy: hang + depth.dy)
        }
    }

    /// How the sheet, drawn in `sheet` where the map puts it, is drawn
    /// instead, in screen points: hung from its button, down (`hang`) and
    /// across (`across`), then moved at its depth (`LayerDepth`) from there
    /// in `free`, the part of the viewport the HUD leaves free. The depth's
    /// reach is `depthReach` times the ramp at `scale` (`depthRamp`), across
    /// both ways and down; up, the hung sheet keeps `buttonClearance` under
    /// its button's foot. Under Reduce Motion it hangs, and does not move at
    /// its depth. `band` is its instance's header band on screen, uncut,
    /// `typeSize` the header row's type size and `buttonHeight` its button's
    /// height there, `cardWidth` its cards' width in world units, the
    /// screen's, and `sideInset` the wall's side inset in world units
    /// (`rowInset`).
    public static func shift(
        sheet: CGRect, band: CGRect, scale: CGFloat, typeSize: CGFloat, buttonHeight: CGFloat,
        cardWidth: CGFloat, sideInset: CGFloat, free: CGRect, reduceMotion: Bool
    ) -> Shift {
        let foot = buttonFoot(band: band, typeSize: typeSize, buttonHeight: buttonHeight)
        let hang = hang(sheetTop: sheet.minY, buttonFoot: foot)
        let across = across(sheet: sheet, band: band, scale: scale, side: sideInset)
        let hung = sheet.offsetBy(dx: across, dy: hang)
        let ramped = depthReach * depthRamp(scale: scale, cardWidth: cardWidth)
        let reach = reduceMotion || !ramped.isFinite ? 0 : ramped
        let rest = hung.minY - foot
        let up = rest.isFinite ? min(reach, max(rest - buttonClearance, 0)) : 0
        let depth = LayerDepth.offset(
            of: hung, in: free, reach: LayerDepth.Reach(left: reach, right: reach, up: up, down: reach), reduceMotion: reduceMotion
        )
        return Shift(hang: hang, across: across, depth: depth, reach: reach, up: up, buttonFoot: foot)
    }

    // MARK: Markers

    /// The most a marker's name may take, in points, for a card `cardWidth`
    /// points wide at `scale`: the sheet's width there, the card's and the
    /// ground beside it, `side` world units a side (the sheet's own `side`,
    /// `inset` where the content leaves room), less 6, so a name centred on
    /// its marker stays on the sheet's ground. In one column no name stands
    /// beside another.
    public static func markerNameWidth(cardWidth: CGFloat, scale: CGFloat, side: CGFloat = inset) -> CGFloat {
        cardWidth + 2 * side * scale - 6
    }
}
