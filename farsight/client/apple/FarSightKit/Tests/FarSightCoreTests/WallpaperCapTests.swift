import Foundation
import Testing
@testable import FarSightCore

/// The one curve that brings every wallpaper under the readability cap.
@Suite("The wallpaper's cap")
struct WallpaperCapTests {
    static let cap = WallpaperCap.luminance

    /// A pixel's luminance, from its encoded bytes.
    static func luminance(_ r: UInt8, _ g: UInt8, _ b: UInt8) -> Double {
        let levels = ColorMath.linearLevels
        return ColorMath.luminanceP3(levels[Int(r)], levels[Int(g)], levels[Int(b)])
    }

    @Test("the cap is 0.32")
    func value() {
        #expect(Self.cap == 0.32)
    }

    @Test("the curve is below the cap for every luminance a pixel has, and never above it at all")
    func belowTheCap() {
        for i in 0...100_000 {
            let l = Double(i) / 100_000
            #expect(WallpaperCap.curve(l) < Self.cap)
        }
        // Past any pixel: 1 - e^(-L/cap) rounds to 1 in a Double only from
        // about 12, where the curve gives the cap itself.
        for l in [1.5, 10, 11] {
            #expect(WallpaperCap.curve(l) < Self.cap)
        }
        for l in [13, 100, 1e6, Double.greatestFiniteMagnitude] {
            #expect(WallpaperCap.curve(l) == Self.cap)
        }
        #expect(WallpaperCap.curve(1) < 0.306 && WallpaperCap.curve(1) > 0.305)
    }

    @Test("the curve rises with luminance and never brightens")
    func monotonic() {
        var previous = WallpaperCap.curve(0)
        for i in 1...100_000 {
            let l = Double(i) / 100_000
            let y = WallpaperCap.curve(l)
            #expect(y > previous, "flat or falling at \(l)")
            #expect(y <= l)
            previous = y
        }
        previous = WallpaperCap.curve(1)
        for i in 1...10_000 {
            let y = WallpaperCap.curve(1 + Double(i) / 100)
            #expect(y >= previous)
            previous = y
        }
    }

    @Test("the curve is near the identity for dark pixels")
    func identityInTheDark() {
        for l in [1e-9, 1e-6, 1e-4, 0.001, 0.005] {
            #expect(abs(WallpaperCap.curve(l) - l) <= l * 0.01, "\(l)")
        }
        // 6% lower at 0.04, where the old backdrop's darkest folds were.
        let at = WallpaperCap.curve(0.04)
        #expect(at > 0.04 * 0.93 && at < 0.04 * 0.95)
    }

    @Test("no luminance, a negative one, and one that is not finite give black")
    func degenerate() {
        for l in [0, -0.1, -.infinity, .infinity, .nan] {
            #expect(WallpaperCap.curve(l) == 0)
        }
        for c in [(0.0, 0.0, 0.0), (-0.5, -0.5, -0.5), (.nan, 0.5, 0.5), (0.2, .infinity, 0.2)] {
            let out = WallpaperCap.apply(c)
            #expect(out == (0, 0, 0), "\(c) gave \(out)")
        }
    }

    @Test("a pixel is scaled whole: its luminance follows the curve and its channels keep their ratios")
    func pixel() {
        var generator = SplitMix64(seed: 3)
        for _ in 0..<5_000 {
            let c = (
                Double.random(in: 0...1, using: &generator),
                Double.random(in: 0...1, using: &generator),
                Double.random(in: 0...1, using: &generator)
            )
            let l = ColorMath.luminanceP3(c.0, c.1, c.2)
            guard l > 0 else { continue }
            let out = WallpaperCap.apply(c)
            #expect(abs(ColorMath.luminanceP3(out.0, out.1, out.2) - WallpaperCap.curve(l)) < 1e-12)
            let k = WallpaperCap.curve(l) / l
            #expect(abs(out.0 - c.0 * k) < 1e-15 && abs(out.1 - c.1 * k) < 1e-15 && abs(out.2 - c.2 * k) < 1e-15)
        }
    }

    @Test("an extended-range pixel is brought inside 1 as well, and still under the cap")
    func extended() {
        for c in [(4.0, 0.0, 0.0), (0.0, 0.0, 12.0), (3.0, 0.1, 0.1), (5.0, 4.9, 4.8)] {
            let out = WallpaperCap.apply(c)
            #expect(max(out.0, out.1, out.2) <= 1 + 1e-15, "\(c) gave \(out)")
            #expect(ColorMath.luminanceP3(out.0, out.1, out.2) < Self.cap)
            // Still the same colour: the channels in the same ratio.
            let top = max(c.0, c.1, c.2), outTop = max(out.0, out.1, out.2)
            #expect(abs(out.0 / outTop - c.0 / top) < 1e-12 && abs(out.2 / outTop - c.2 / top) < 1e-12)
        }
    }

    /// Every encoded pixel on a grid of every third level, both ends kept.
    static func gridBytes() -> [UInt8] {
        let steps = Array(stride(from: 0, through: 255, by: 3)).map(UInt8.init) + [255]
        var bytes: [UInt8] = []
        bytes.reserveCapacity(steps.count * steps.count * steps.count * 4)
        for r in steps {
            for g in steps {
                for b in steps {
                    bytes += [r, g, b, UInt8(truncatingIfNeeded: Int(r) &+ Int(b))]
                }
            }
        }
        return bytes
    }

    @Test("8-bit pixels come out under the cap as encoded, their alpha untouched")
    func bytes() {
        let input = Self.gridBytes()
        let output = WallpaperCap.apply(rgba: input)
        #expect(output.count == input.count)
        var brightest = 0.0
        for i in stride(from: 0, to: input.count, by: 4) {
            let y = Self.luminance(output[i], output[i + 1], output[i + 2])
            brightest = max(brightest, y)
            #expect(output[i + 3] == input[i + 3])
            // The order of the channels is kept: what was redder stays redder.
            if input[i] > input[i + 1] { #expect(output[i] >= output[i + 1]) }
            if input[i + 1] > input[i + 2] { #expect(output[i + 1] >= output[i + 2]) }
            // Each channel lands on the level nearest the curve's own answer,
            // give or take the table's step, a fortieth of a level at most.
            let levels = ColorMath.linearLevels
            let want = WallpaperCap.apply((levels[Int(input[i])], levels[Int(input[i + 1])], levels[Int(input[i + 2])]))
            for (c, w) in [(output[i], want.0), (output[i + 1], want.1), (output[i + 2], want.2)] {
                #expect(abs(Double(c) - ColorMath.gamma(w) * 255) <= 0.525)
            }
        }
        #expect(brightest < Self.cap)
        #expect(brightest > 0.3, "white should come out near 0.306, not \(brightest)")
    }

    @Test("dark pixels come through as they are, and a grey ramp keeps rising")
    func darkAndRamp() {
        var dark: [UInt8] = []
        for v in 0...40 { dark += [UInt8(v), UInt8(v / 2), UInt8(v), 255] }
        let out = WallpaperCap.apply(rgba: dark)
        for i in stride(from: 0, to: dark.count, by: 4) {
            for c in 0..<3 { #expect(abs(Int(out[i + c]) - Int(dark[i + c])) <= 1, "level \(dark[i])") }
        }
        var ramp: [UInt8] = []
        for v in 0...255 { ramp += [UInt8(v), UInt8(v), UInt8(v), 255] }
        let capped = WallpaperCap.apply(rgba: ramp)
        for v in 1...255 { #expect(capped[v * 4] >= capped[(v - 1) * 4]) }
        #expect(capped[255 * 4] < 255)
    }

    @Test("bytes that are not a whole pixel are left alone, and no bytes give none")
    func ragged() {
        #expect(WallpaperCap.apply(rgba: []).isEmpty)
        let input: [UInt8] = [255, 255, 255, 255, 255, 255, 255]
        let out = WallpaperCap.apply(rgba: input)
        #expect(out.count == 7)
        #expect(Array(out[4...]) == [255, 255, 255])
        #expect(out[0] < 255)
    }

    @Test("the encoding table: every linear step to its nearest level, both ends exact")
    func encodeTable() {
        let table = WallpaperCap.encodeTable
        #expect(table.count == 65_536)
        #expect(table[0] == 0 && table[65_535] == 255)
        for i in 1..<table.count { #expect(table[i] >= table[i - 1]) }
        // Each level's own linear value encodes back to it.
        for level in 0...255 {
            let index = Int(ColorMath.linearLevels[level] * 65_535 + 0.5)
            #expect(Int(table[index]) == level, "level \(level)")
        }
    }
}
