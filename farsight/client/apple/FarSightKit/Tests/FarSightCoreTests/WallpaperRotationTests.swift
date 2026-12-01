import Foundation
import Testing
@testable import FarSightCore

/// The order wallpapers are shown in: rounds, no repeat, and nothing to
/// schedule where there is nothing to change to.
@Suite("The wallpaper rotation")
struct WallpaperRotationTests {
    /// What a rotation shows, from its start through `advances` moves.
    static func shown(_ rotation: inout WallpaperRotation<Int>, advances: Int, _ generator: inout SplitMix64) -> [Int] {
        var shown = rotation.current.map { [$0] } ?? []
        for _ in 0..<advances {
            if let next = rotation.advance(using: &generator) { shown.append(next) }
        }
        return shown
    }

    @Test("SplitMix64 gives its published sequence from seed 0")
    func splitMix() {
        var generator = SplitMix64(seed: 0)
        #expect(generator.next() == 0xE220_A839_7B1D_CDAF)
        #expect(generator.next() == 0x6E78_9E6A_A1B9_65F4)
        #expect(generator.next() == 0x06C4_5D18_8009_454F)
        var a = SplitMix64(seed: 99), b = SplitMix64(seed: 99)
        #expect((0..<10).map { _ in a.next() } == (0..<10).map { _ in b.next() })
    }

    @Test("every round shows every wallpaper once", arguments: [2, 3, 7, 12])
    func rounds(count: Int) {
        for seed in 0..<20 {
            var generator = SplitMix64(seed: UInt64(seed))
            var rotation = WallpaperRotation(items: Array(0..<count), using: &generator)
            let shown = Self.shown(&rotation, advances: count * 10 - 1, &generator)
            #expect(shown.count == count * 10)
            for round in 0..<10 {
                let slice = shown[(round * count)..<((round + 1) * count)]
                #expect(Set(slice) == Set(0..<count), "seed \(seed), round \(round): \(Array(slice))")
            }
        }
    }

    @Test("no wallpaper is shown twice in a row, across rounds too", arguments: [2, 3, 5, 30])
    func noRepeat(count: Int) {
        for seed in 0..<50 {
            var generator = SplitMix64(seed: UInt64(seed))
            var rotation = WallpaperRotation(items: Array(0..<count), using: &generator)
            let shown = Self.shown(&rotation, advances: 400, &generator)
            for (a, b) in zip(shown, shown.dropFirst()) {
                #expect(a != b, "seed \(seed): \(a) twice")
            }
        }
    }

    @Test("what comes next is known before it is due")
    func nextIsKnown() {
        var generator = SplitMix64(seed: 5)
        var rotation = WallpaperRotation(items: Array(0..<4), using: &generator)
        for _ in 0..<40 {
            let next = rotation.next
            #expect(next != nil && next != rotation.current)
            #expect(rotation.advance(using: &generator) == next)
            #expect(rotation.current == next)
        }
    }

    @Test("the same seed gives the same order; another seed gives another")
    func seeded() {
        func order(_ seed: UInt64) -> [Int] {
            var generator = SplitMix64(seed: seed)
            var rotation = WallpaperRotation(items: Array(0..<10), using: &generator)
            return Self.shown(&rotation, advances: 49, &generator)
        }
        #expect(order(1) == order(1))
        #expect(order(1) != order(2))
    }

    @Test("every wallpaper is as likely to come first")
    func fair() {
        var firsts = [0, 0, 0]
        for seed in 0..<3_000 {
            var generator = SplitMix64(seed: UInt64(seed))
            let rotation = WallpaperRotation(items: [0, 1, 2], using: &generator)
            firsts[rotation.current ?? 0] += 1
        }
        #expect(firsts.allSatisfy { $0 > 850 && $0 < 1_150 }, "\(firsts)")
    }

    @Test("one wallpaper: shown, and nothing to change to or schedule")
    func one() {
        var generator = SplitMix64(seed: 1)
        var rotation = WallpaperRotation(items: ["built-in"], using: &generator)
        #expect(rotation.current == "built-in")
        #expect(rotation.next == nil && rotation.upcoming.isEmpty)
        #expect(rotation.advance(using: &generator) == nil)
        #expect(rotation.current == "built-in")
        for interval in WallpaperSettings.Interval.allCases {
            #expect(rotation.delay(every: interval) == nil)
        }
        #expect(rotation.show("built-in", using: &generator))
        #expect(rotation.current == "built-in")
    }

    @Test("no wallpaper at all: nothing shown, nothing scheduled")
    func none() {
        var generator = SplitMix64(seed: 1)
        var rotation = WallpaperRotation<String>(items: [], using: &generator)
        #expect(rotation.current == nil && rotation.next == nil)
        #expect(rotation.advance(using: &generator) == nil)
        #expect(rotation.delay(every: .oneMinute) == nil)
        #expect(!rotation.show("anything", using: &generator))
    }

    @Test("the delay is the interval, and never schedules nothing")
    func delay() {
        var generator = SplitMix64(seed: 1)
        let rotation = WallpaperRotation(items: [1, 2], using: &generator)
        #expect(rotation.delay(every: .never) == nil)
        #expect(rotation.delay(every: .oneMinute) == .seconds(60))
        #expect(rotation.delay(every: .fiveMinutes) == .seconds(300))
        #expect(rotation.delay(every: .oneHour) == .seconds(3_600))
    }

    @Test("a start that is one of the items is shown first, and the rest of its round is everything else")
    func start() {
        for seed in 0..<20 {
            var generator = SplitMix64(seed: UInt64(seed))
            var rotation = WallpaperRotation(items: Array(0..<6), start: 4, using: &generator)
            #expect(rotation.current == 4)
            #expect(Set(rotation.upcoming) == [0, 1, 2, 3, 5])
            let shown = Self.shown(&rotation, advances: 11, &generator)
            #expect(Set(shown[0..<6]) == Set(0..<6) && Set(shown[6..<12]) == Set(0..<6))
        }
        var generator = SplitMix64(seed: 3)
        let elsewhere = WallpaperRotation(items: [1, 2, 3], start: 9, using: &generator)
        #expect(elsewhere.current.map { [1, 2, 3].contains($0) } == true)
    }

    @Test("repeats among the items are dropped")
    func repeats() {
        var generator = SplitMix64(seed: 8)
        var rotation = WallpaperRotation(items: [3, 1, 3, 2, 1], using: &generator)
        #expect(rotation.items == [3, 1, 2])
        let shown = Self.shown(&rotation, advances: 8, &generator)
        #expect(Set(shown[0..<3]) == [1, 2, 3] && Set(shown[3..<6]) == [1, 2, 3])
    }

    @Test("showing one now takes it out of the round, and the round goes on without a repeat")
    func show() {
        for seed in 0..<30 {
            var generator = SplitMix64(seed: UInt64(seed))
            var rotation = WallpaperRotation(items: Array(0..<5), using: &generator)
            let pick = rotation.upcoming.last ?? -1
            #expect(rotation.show(pick, using: &generator))
            #expect(rotation.current == pick)
            #expect(!rotation.upcoming.contains(pick))
            #expect(rotation.next != pick)
            // What is left of the round, then whole rounds again.
            let left = rotation.upcoming.count
            let shown = Self.shown(&rotation, advances: left + 10, &generator)
            #expect(Set(shown) == Set(0..<5))
            for (a, b) in zip(shown, shown.dropFirst()) { #expect(a != b) }
            #expect(Set(shown[(left + 1)...].prefix(5)) == Set(0..<5))
        }
    }

    @Test("showing the last of a round starts the next round, not with it")
    func showLast() {
        for seed in 0..<30 {
            var generator = SplitMix64(seed: UInt64(seed))
            var rotation = WallpaperRotation(items: [0, 1], using: &generator)
            let other = rotation.upcoming[0]
            #expect(rotation.show(other, using: &generator))
            #expect(rotation.current == other)
            #expect(rotation.upcoming.count == 2 && rotation.next != other)
        }
    }

    @Test("showing one already shown this round shows it again, and the round goes on")
    func showAgain() {
        var generator = SplitMix64(seed: 4)
        var rotation = WallpaperRotation(items: Array(0..<4), using: &generator)
        let first = rotation.current ?? -1
        rotation.advance(using: &generator)
        let upcoming = rotation.upcoming
        #expect(rotation.show(first, using: &generator))
        #expect(rotation.current == first)
        #expect(rotation.upcoming == upcoming)
    }

    @Test("showing what is shown, or what is not an item, changes nothing")
    func showNothing() {
        var generator = SplitMix64(seed: 6)
        var rotation = WallpaperRotation(items: Array(0..<4), using: &generator)
        let before = rotation
        #expect(rotation.show(rotation.current ?? -1, using: &generator))
        #expect(rotation == before)
        #expect(!rotation.show(99, using: &generator))
        #expect(rotation == before)
    }
}
