import CoreGraphics

/// The sheet FarCast's button lays over its instance (the spec's §14.2): the
/// four components as cards, in world units, from the instance's territory
/// and the cards' reference heights alone. It takes no camera, and nothing
/// on the map knows it exists: `WorldGeometry`, `Arrangement` and the routes
/// are the same with it open or closed.
///
/// A card is an app panel: as wide as every app's (`Metrics.panel`), with
/// an app's 32-point title bar, and under it the card's page, laid out once
/// `pageWidth` points wide and drawn at the panel's own scale, as a web page
/// is: at one to one where the camera's scale is 1, so one layout point is
/// one world unit.
///
/// The cards stand in one column, TechnoCore, DataSphere, FatLine, then
/// Shrike, top to bottom, `cardGap` apart: the 60 units the sheet leaves
/// under its last card. The sheet is the cards with a group's insets round
/// them: 60 a side, its title band's 140 on top and 60 under the last card,
/// so 1240 wide. Its right edge is the content's, `territoryInset.side`
/// inside the wall, and its top is the header row's foot. It goes down, and
/// may hang past the instance's foot over whatever lies below.
///
/// It also carries the drawing's pure rules, in screen points: the glance's
/// two lines (§14.3), the tail toward the button and the drawn top (§14.5),
/// and the marker level's names (§14.3).
public struct FarCastSheet: Sendable, Equatable {
    /// TechnoCore, DataSphere, FatLine, then Shrike, top to bottom.
    public static let order = SystemGlance.order
    /// The width a card's page is laid out at, in layout points: an app
    /// panel's, 1120, so the page is drawn at one to one at camera scale 1.
    public static let pageWidth = Metrics.panel.width
    /// The title bar's height on a card, in world units: an app's 32-point
    /// title bar where a panel turns full at its widest, 320 points (where
    /// the camera's scale is 320 / 1120, `WorldModel.fullPanelWidth`). The
    /// bar is drawn 32 points tall at every zoom, so where the card is drawn
    /// wider it takes fewer units and the page more room. Where a panel
    /// turns full at 280 points, a phone on its side, the bar takes 128
    /// units at that scale, 16 more than this, which the page's bottom
    /// padding (20 points) takes; no line of the page is cut.
    public static let titleBar: CGFloat = 112
    /// Between two cards, in world units: the sheet's bottom inset, the
    /// space under its last card.
    public static let cardGap = Metrics.groupInset.bottom

    public let instance: String
    /// In world units.
    public let frame: CGRect
    /// The sheet's top `Metrics.groupInset.top`, where its title row is.
    public let titleBand: CGRect
    /// Each card's rect, in world units: a panel wide, `titleBar` plus its
    /// page tall (`cardHeight`).
    public let cards: [SystemRole: CGRect]

    /// A card's height in world units from its reference height: the
    /// title bar's 112, then the page's height rounded up to
    /// `Metrics.snap`.
    ///
    /// A reference height is the card's page alone, title bar not
    /// included: its ideal height in layout points, laid out `pageWidth`
    /// (1120) points wide at one to one, which is its height in world
    /// units. The UI measures it once per card while the sheet is open.
    public static func cardHeight(reference points: CGFloat) -> CGFloat {
        titleBar + (points / Metrics.snap).rounded(.up) * Metrics.snap
    }

    /// `territory` is the instance's wall's frame. `referenceHeights` are
    /// the cards' pages' heights (`cardHeight`). A height missing from them,
    /// or one that is not a finite positive number, counts as 0, so that
    /// card is its title bar alone.
    public init(instance: String, territory: CGRect, referenceHeights: [SystemRole: CGFloat]) {
        let inset = Metrics.groupInset
        let width = Metrics.panel.width + 2 * inset.side
        let minX = territory.maxX - Metrics.territoryInset.side - width
        let minY = territory.minY + Metrics.territoryInset.top
        var cards: [SystemRole: CGRect] = [:]
        var y = minY + inset.top
        for (index, role) in Self.order.enumerated() {
            if index > 0 { y += Self.cardGap }
            let points = referenceHeights[role] ?? 0
            let height = Self.cardHeight(reference: points.isFinite ? max(points, 0) : 0)
            cards[role] = CGRect(x: minX + inset.side, y: y, width: Metrics.panel.width, height: height)
            y += height
        }
        self.instance = instance
        self.cards = cards
        frame = CGRect(x: minX, y: minY, width: width, height: y + inset.bottom - minY)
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

    /// The most a marker's name may take, in points, for a card `cardWidth`
    /// points wide at `scale`: the sheet's width there, the card's and its
    /// 60-unit side insets, less 6, so a name centred on its marker stays
    /// on the sheet's ground. In one column no name stands beside another.
    public static func markerNameWidth(cardWidth: CGFloat, scale: CGFloat) -> CGFloat {
        cardWidth + 2 * Metrics.groupInset.side * scale - 6
    }
}
