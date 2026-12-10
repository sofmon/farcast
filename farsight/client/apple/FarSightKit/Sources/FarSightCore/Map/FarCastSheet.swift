import CoreGraphics

/// The sheet FarCast's button lays over its instance (the spec's §14.2): the
/// four components as cards an app panel wide, in world units, from the
/// instance's territory and the cards' reference heights alone. It takes no
/// camera, and nothing on the map knows it exists: `WorldGeometry`,
/// `Arrangement` and the routes are the same with it open or closed.
///
/// Its right edge is the content's, `territoryInset.side` inside the wall,
/// and its top is the header row's foot. Its rows go down, and may hang
/// past the instance's foot over whatever lies below.
///
/// It also carries the drawing's pure rules, in screen points: the glance's
/// two lines (§14.3), the tail toward the button and the drawn top (§14.5),
/// and the marker level's ground and names (§14.3).
public struct FarCastSheet: Sendable, Equatable {
    /// TechnoCore, DataSphere, then FatLine, Shrike: in two columns,
    /// TechnoCore | DataSphere over FatLine | Shrike.
    public static let order = SystemGlance.order
    /// The width a card's content is laid out at, in layout points.
    public static let column: CGFloat = 320
    /// World units per layout point: 3.5.
    public static let unitsPerPoint = Metrics.panel.width / column
    /// The content width that holds two columns: 2400.
    public static let twoColumns = 2 * Metrics.panel.width + Metrics.panelGap.width

    public let instance: String
    /// In world units.
    public let frame: CGRect
    /// The sheet's top `Metrics.groupInset.top`, where its title row is.
    public let titleBand: CGRect
    /// 2, or 1 when the content is narrower than `twoColumns`.
    public let columns: Int
    /// Each card's rect, in world units: a panel wide, and as tall as its
    /// row.
    public let cards: [SystemRole: CGRect]

    /// A card's height in world units from its reference height in layout
    /// points: 3.5 times it, rounded up to `Metrics.snap`.
    public static func cardHeight(reference points: CGFloat) -> CGFloat {
        (unitsPerPoint * points / Metrics.snap).rounded(.up) * Metrics.snap
    }

    /// `territory` is the instance's wall's frame. A height missing from
    /// `referenceHeights`, or one that is not a finite positive number,
    /// counts as 0.
    public init(instance: String, territory: CGRect, referenceHeights: [SystemRole: CGFloat]) {
        let inset = Metrics.groupInset, gap = Metrics.panelGap, card = Metrics.panel.width
        let columns = territory.width - 2 * Metrics.territoryInset.side >= Self.twoColumns ? 2 : 1
        let width = CGFloat(columns) * card + CGFloat(columns - 1) * gap.width + 2 * inset.side
        let minX = territory.maxX - Metrics.territoryInset.side - width
        let minY = territory.minY + Metrics.territoryInset.top
        let rows: [[SystemRole]] = columns == 2 ? [[.kernel, .storage], [.boundary, .monitor]] : Self.order.map { [$0] }
        func height(_ role: SystemRole) -> CGFloat {
            let points = referenceHeights[role] ?? 0
            return Self.cardHeight(reference: points.isFinite ? max(points, 0) : 0)
        }
        var cards: [SystemRole: CGRect] = [:]
        var y = minY + inset.top
        for row in rows {
            let rowHeight = row.map(height).max() ?? 0
            for (column, role) in row.enumerated() {
                cards[role] = CGRect(x: minX + inset.side + CGFloat(column) * (card + gap.width), y: y, width: card, height: rowHeight)
            }
            y += rowHeight + gap.height
        }
        self.instance = instance
        self.columns = columns
        self.cards = cards
        frame = CGRect(x: minX, y: minY, width: width, height: y - gap.height + inset.bottom - minY)
        titleBand = CGRect(x: minX, y: minY, width: width, height: inset.top)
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
    static func cut(_ text: String, width: CGFloat, measure: (String) -> CGFloat) -> String {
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

    /// The short triangle that rises from the sheet's top edge toward the
    /// button (§14.5), in screen points.
    public struct Tail: Sendable, Equatable {
        public let apex: CGPoint
        /// Where its base meets the sheet's top edge.
        public let base: ClosedRange<CGFloat>
        public let baseY: CGFloat
    }

    /// The tail from the sheet's drawn rect toward the capsule's foot, at
    /// the centre of the button's least form, `anchorWidth` wide at the
    /// capsule's trailing end. Its height is the gap under the capsule less
    /// 0.5, at most 14; where it would rise over the chip, at most the gap
    /// under the chip less 1. Its base, clamp(1.2 × height, 10, 20) wide, is
    /// centred at least `radius` + 10 in from the sheet's sides, so it keeps
    /// off the corners, and its apex leans toward the anchor by at most 10.
    /// Nil when the button is folded into the chip or publishes no frame
    /// (`capsule` nil), when the sheet is too narrow for a base, and when
    /// the height is under 1.5.
    public static func tail(sheet: CGRect, radius: CGFloat, capsule: CGRect?, chip: CGRect?, anchorWidth: CGFloat) -> Tail? {
        guard let capsule else { return nil }
        var height = min(sheet.minY - capsule.maxY - 0.5, 14)
        let anchor = capsule.maxX - anchorWidth / 2
        let low = sheet.minX + radius + 10, high = sheet.maxX - radius - 10
        guard low <= high else { return nil }
        let baseX = min(max(anchor, low), high)
        let apexX = min(max(anchor, baseX - 10), baseX + 10)
        guard baseX.isFinite, apexX.isFinite else { return nil }
        if let chip, chip.maxX > min(baseX, apexX) - 10, chip.minX < max(baseX, apexX) + 10 {
            height = min(height, sheet.minY - chip.maxY - 1)
        }
        guard height >= 1.5 else { return nil }
        let half = min(max(1.2 * height, 10), 20) / 2
        return Tail(apex: CGPoint(x: apexX, y: sheet.minY - height), base: (baseX - half)...(baseX + half), baseY: sheet.minY)
    }

    /// Where the sheet's drawn top stands, in screen points: 2 under each of
    /// its own header's frames (the chip, the button) whose x-range overlaps
    /// the sheet's, and the sheet's own top otherwise. Far out the header
    /// outgrows its 260-unit row; the sheet's world frame does not move.
    public static func drawnTop(sheet: CGRect, ownHeader frames: [CGRect]) -> CGFloat {
        frames.reduce(sheet.minY) { top, frame in
            frame.minX < sheet.maxX && frame.maxX > sheet.minX ? max(top, frame.maxY + 2) : top
        }
    }

    // MARK: Markers

    /// How far the sheet's ground is let down under its bottom row at marker
    /// level, in points, so the names under the markers stay on it: 16 less
    /// the 60-unit bottom inset.
    public static func markerGroundDrop(scale: CGFloat) -> CGFloat {
        max(0, 16 - Metrics.groupInset.bottom * scale)
    }

    /// The most a marker's name may take, in points: its column's pitch,
    /// less 6, so two names side by side never meet.
    public static func markerNameWidth(cardWidth: CGFloat, scale: CGFloat) -> CGFloat {
        cardWidth + Metrics.panelGap.width * scale - 6
    }
}
