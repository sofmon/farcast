/// The order wallpapers are shown in.
///
/// Rounds: each round shows every wallpaper once, in a shuffled order, before
/// any is shown again, and a round never starts with the one the last round
/// ended on, so no wallpaper is shown twice in a row. The round in progress
/// is known ahead (`upcoming`), so the next wallpaper can be prepared before
/// it is due.
///
/// A value, with no clock and no randomness of its own: every shuffle draws
/// from the generator it is handed, so a seeded one gives the same order
/// every time. When to move on is the caller's (`delay`).
public struct WallpaperRotation<Item: Hashable & Sendable>: Sendable, Equatable {
    /// Every wallpaper, in the order given, each once.
    public private(set) var items: [Item]
    /// The one shown. Nil only when there are no items.
    public private(set) var current: Item?
    /// The rest of the round, in the order it will be shown. Never empty
    /// while there are two items or more, and never starting with `current`.
    public private(set) var upcoming: [Item]

    /// A rotation over `items` (repeats dropped), showing `start` when it is
    /// one of them, and otherwise the first of a shuffled round. The round
    /// begins with whatever is shown, so every other item comes before it is
    /// shown again.
    public init(items: [Item], start: Item? = nil, using generator: inout some RandomNumberGenerator) {
        var seen = Set<Item>()
        self.items = items.filter { seen.insert($0).inserted }
        upcoming = []
        if let start, seen.contains(start) {
            current = start
            upcoming = Self.shuffled(self.items.filter { $0 != start }, using: &generator)
        } else {
            var round = Self.shuffled(self.items, using: &generator)
            current = round.isEmpty ? nil : round.removeFirst()
            upcoming = round
        }
        refill(using: &generator)
    }

    /// The wallpaper that comes next, to prepare ahead. Nil with fewer than
    /// two items.
    public var next: Item? { upcoming.first }

    /// How long to show the current wallpaper before moving on, for
    /// `interval`: nil, nothing to schedule, when it is never or there is
    /// nothing else to show.
    public func delay(every interval: WallpaperSettings.Interval) -> Duration? {
        items.count > 1 ? interval.duration : nil
    }

    /// Moves to the next wallpaper and returns it. Nil, and nothing changes,
    /// with fewer than two items.
    @discardableResult
    public mutating func advance(using generator: inout some RandomNumberGenerator) -> Item? {
        guard !upcoming.isEmpty else { return nil }
        current = upcoming.removeFirst()
        refill(using: &generator)
        return current
    }

    /// Shows `item` now, as the operator asked. It counts as shown in this
    /// round, so the round goes on without it; one already shown this round
    /// is shown again, because it was asked for. False, and nothing changes,
    /// when it is not one of the items.
    @discardableResult
    public mutating func show(_ item: Item, using generator: inout some RandomNumberGenerator) -> Bool {
        guard items.contains(item) else { return false }
        guard item != current else { return true }
        current = item
        upcoming.removeAll { $0 == item }
        refill(using: &generator)
        return true
    }

    /// With the round over, the next one: every item, shuffled, never
    /// starting with the one just shown.
    private mutating func refill(using generator: inout some RandomNumberGenerator) {
        guard upcoming.isEmpty, items.count > 1 else { return }
        var round = Self.shuffled(items, using: &generator)
        if round[0] == current {
            round.swapAt(0, 1 + Int(generator.next(upperBound: UInt64(round.count - 1))))
        }
        upcoming = round
    }

    /// Fisher and Yates, written out so the order a seed gives does not
    /// depend on the standard library's own shuffle.
    static func shuffled(_ items: [Item], using generator: inout some RandomNumberGenerator) -> [Item] {
        var out = items
        var i = out.count - 1
        while i > 0 {
            let j = Int(generator.next(upperBound: UInt64(i + 1)))
            out.swapAt(i, j)
            i -= 1
        }
        return out
    }
}

/// SplitMix64 (Steele, Lea and Flood): a small generator whose whole output
/// follows from its seed, so a rotation can be replayed in a test.
public struct SplitMix64: RandomNumberGenerator, Sendable, Equatable {
    private var state: UInt64

    public init(seed: UInt64) {
        state = seed
    }

    public mutating func next() -> UInt64 {
        state &+= 0x9E37_79B9_7F4A_7C15
        var z = state
        z = (z ^ (z >> 30)) &* 0xBF58_476D_1CE4_E5B9
        z = (z ^ (z >> 27)) &* 0x94D0_49BB_1331_11EB
        return z ^ (z >> 31)
    }
}
