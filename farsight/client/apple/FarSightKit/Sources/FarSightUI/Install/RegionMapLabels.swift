import CoreGraphics

/// Where the region map's labels go: beside their dots, each only where it
/// covers no other label and stands as near no other dot as its own, so none
/// is read as another's. The selected region's and the one under the pointer
/// are always written, first, and the rest give way.
nonisolated enum RegionMapLabels {
    struct Label {
        var id: String
        /// Its dot as drawn, or all of the dots it speaks for.
        var mark: CGRect
        var size: CGSize
        var always = false
    }

    /// Between a dot and its label.
    static let gap: CGFloat = 3

    /// The labels written, by region, inside `area` and clear of `taken`.
    static func placed(_ labels: [Label], in area: CGRect, clearOf taken: [CGRect] = []) -> [String: CGRect] {
        var placed: [String: CGRect] = [:]
        var covered = taken
        for label in labels.filter(\.always) + labels.filter({ !$0.always }) {
            let others = labels.filter { $0.id != label.id && !label.mark.contains($0.mark) }.map(\.mark)
            let spots = spots(for: label)
            let free = spots.first { spot in
                let near = spot.insetBy(dx: -gap - 1, dy: -gap - 1)
                return area.contains(spot) && !covered.contains(where: spot.intersects) && !others.contains(where: near.intersects)
            }
            guard let spot = free ?? (label.always ? leastBad(spots, in: area, own: label.mark, covered: covered, dots: others) : nil) else { continue }
            placed[label.id] = spot
            covered.append(spot)
        }
        return placed
    }

    /// Right of the dot, left of it, over it and under it.
    private static func spots(for label: Label) -> [CGRect] {
        let (size, out) = (label.size, label.mark.insetBy(dx: -gap, dy: -gap))
        return [
            CGPoint(x: out.maxX, y: out.midY - size.height / 2),
            CGPoint(x: out.minX - size.width, y: out.midY - size.height / 2),
            CGPoint(x: out.midX - size.width / 2, y: out.minY - size.height),
            CGPoint(x: out.midX - size.width / 2, y: out.maxY),
        ].map { CGRect(origin: $0, size: size) }
    }

    /// Where a label that must be written goes when no spot is free: brought
    /// inside, clear of its own dot if it can be, then over as few labels as
    /// can be, then as few dots.
    private static func leastBad(_ spots: [CGRect], in area: CGRect, own: CGRect, covered: [CGRect], dots: [CGRect]) -> CGRect? {
        spots
            .map { spot in
                var spot = spot
                spot.origin.x = max(min(spot.minX, area.maxX - spot.width), area.minX)
                spot.origin.y = max(min(spot.minY, area.maxY - spot.height), area.minY)
                return (spot: spot, own: spot.intersects(own) ? 1 : 0, labels: covered.filter(spot.intersects).count, dots: dots.filter(spot.intersects).count)
            }
            .min { ($0.own, $0.labels, $0.dots) < ($1.own, $1.labels, $1.dots) }?.spot
    }
}
