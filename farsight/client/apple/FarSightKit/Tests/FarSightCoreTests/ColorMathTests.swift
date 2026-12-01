import Foundation
import Testing
@testable import FarSightCore

/// The colour arithmetic the wallpaper and the readability test share,
/// against values published with each definition.
@Suite("Colour arithmetic")
struct ColorMathTests {
    static func close(_ a: Double, _ b: Double, _ tolerance: Double) -> Bool {
        abs(a - b) <= tolerance
    }

    static func close(_ a: (Double, Double, Double), _ b: (Double, Double, Double), _ tolerance: Double) -> Bool {
        close(a.0, b.0, tolerance) && close(a.1, b.1, tolerance) && close(a.2, b.2, tolerance)
    }

    @Test("the transfer curve: its ends, its linear toe, its inverse, and odd for extended values")
    func transfer() {
        #expect(ColorMath.linear(0) == 0)
        #expect(Self.close(ColorMath.linear(1), 1, 1e-15))
        #expect(ColorMath.linear(0.040_45) == 0.040_45 / 12.92)
        // The two pieces meet at the threshold.
        #expect(Self.close(pow((0.040_45 + 0.055) / 1.055, 2.4), 0.040_45 / 12.92, 1e-7))
        #expect(Self.close(ColorMath.linear(0.5), 0.214_041_140_5, 1e-9))
        #expect(ColorMath.linear(-0.5) == -ColorMath.linear(0.5))
        #expect(ColorMath.gamma(-0.2) == -ColorMath.gamma(0.2))
        for i in 0...1_000 {
            let v = Double(i) / 1_000
            #expect(Self.close(ColorMath.gamma(ColorMath.linear(v)), v, 1e-12))
            #expect(Self.close(ColorMath.linear(ColorMath.gamma(v)), v, 1e-12))
        }
    }

    @Test("the 256 linear levels are the curve at each byte, from 0 to 1, rising")
    func levels() {
        let levels = ColorMath.linearLevels
        #expect(levels.count == 256)
        #expect(levels[0] == 0)
        #expect(Self.close(levels[255], 1, 1e-15))
        for i in 1..<256 {
            #expect(levels[i] > levels[i - 1])
            #expect(levels[i] == ColorMath.linear(Double(i) / 255))
        }
    }

    @Test("Display P3 luminance: white is 1, and sRGB's primaries keep their Rec. 709 weights through P3")
    func luminance() {
        #expect(Self.close(ColorMath.luminanceP3(1, 1, 1), 1, 1e-7))
        let weights = [(1.0, 0.0, 0.0, 0.212_6), (0, 1, 0, 0.715_2), (0, 0, 1, 0.072_2)]
        for (r, g, b, y) in weights {
            let p3 = ColorMath.p3(fromLinearSRGB: (r, g, b))
            #expect(Self.close(ColorMath.luminanceP3(p3.0, p3.1, p3.2), y, 1e-4))
        }
        #expect(Self.close(SRGBColor(hex: 0xFFFFFF).luminance, 1, 1e-7))
        #expect(SRGBColor(hex: 0x000000).luminance == 0)
    }

    @Test("sRGB and Display P3: white to white, sRGB red inside P3, and each way back")
    func p3() {
        #expect(Self.close(ColorMath.p3(fromLinearSRGB: (1, 1, 1)), (1, 1, 1), 1e-6))
        #expect(Self.close(ColorMath.sRGB(fromLinearP3: (1, 1, 1)), (1, 1, 1), 1e-6))
        #expect(Self.close(ColorMath.p3(fromLinearSRGB: (1, 0, 0)), (0.822_462_1, 0.033_194_1, 0.017_082_7), 1e-12))
        // P3's green is outside sRGB: a channel goes below 0.
        let green = ColorMath.sRGB(fromLinearP3: (0, 1, 0))
        #expect(green.0 < 0 && green.2 < 0 && green.1 > 1)
        for c in [(0.1, 0.5, 0.9), (1, 0, 0), (0.02, 0.03, 0.01), (0.7, 0.7, 0.2)] {
            #expect(Self.close(ColorMath.sRGB(fromLinearP3: ColorMath.p3(fromLinearSRGB: c)), c, 1e-6))
        }
    }

    @Test("OKLab: Björn Ottosson's values for white, black and the sRGB primaries")
    func oklab() {
        let known: [((Double, Double, Double), OKLab)] = [
            ((1, 1, 1), OKLab(l: 1, a: 0, b: 0)),
            ((0, 0, 0), OKLab(l: 0, a: 0, b: 0)),
            ((1, 0, 0), OKLab(l: 0.627_955, a: 0.224_863, b: 0.125_846)),
            ((0, 1, 0), OKLab(l: 0.866_440, a: -0.233_888, b: 0.179_498)),
            ((0, 0, 1), OKLab(l: 0.452_014, a: -0.032_457, b: -0.311_528)),
        ]
        for (rgb, want) in known {
            let have = ColorMath.oklab(fromLinearSRGB: rgb)
            #expect(Self.close((have.l, have.a, have.b), (want.l, want.a, want.b), 1e-5), "\(rgb): \(have)")
        }
    }

    @Test("OKLab and back, in gamut and out of it")
    func oklabRoundTrip() {
        var generator = SplitMix64(seed: 7)
        for _ in 0..<2_000 {
            let c = (
                Double.random(in: -0.2...1.2, using: &generator),
                Double.random(in: -0.2...1.2, using: &generator),
                Double.random(in: -0.2...1.2, using: &generator)
            )
            let back = ColorMath.linearSRGB(from: ColorMath.oklab(fromLinearSRGB: c))
            #expect(Self.close(back, c, 1e-6), "\(c) came back as \(back)")
        }
    }

    @Test("OKLCh: polar OKLab, hue in degrees from 0 up to 360")
    func oklch() {
        let lch = OKLab(l: 0.5, a: 0, b: 0.1).lch
        #expect(Self.close(lch.c, 0.1, 1e-15) && Self.close(lch.h, 90, 1e-12))
        #expect(Self.close(OKLab(l: 0.5, a: 0, b: -0.1).lch.h, 270, 1e-12))
        #expect(OKLab(l: 0.5, a: 0, b: 0).lch.h == 0)
        for (given, want) in [(-30.0, 330.0), (720, 0), (360, 0), (359.5, 359.5), (-720.25, 359.75), (.nan, 0), (.infinity, 0)] {
            #expect(OKLCh.normalized(given) == want, "\(given)")
        }
        // A hue a hair below 0 does not round up to 360.
        let tiny = OKLCh.normalized(-1e-20)
        #expect(tiny >= 0 && tiny < 360)
        #expect(OKLCh.hueDistance(350, 10) == 20)
        #expect(OKLCh.hueDistance(10, 190) == 180)
        var generator = SplitMix64(seed: 11)
        for _ in 0..<500 {
            let lab = OKLab(
                l: Double.random(in: 0...1, using: &generator),
                a: Double.random(in: -0.4...0.4, using: &generator),
                b: Double.random(in: -0.4...0.4, using: &generator)
            )
            let back = lab.lch.lab
            #expect(Self.close((back.l, back.a, back.b), (lab.l, lab.a, lab.b), 1e-12))
        }
    }

    @Test("an sRGB colour holds [0, 1] channels, and 0xRRGGBB both ways")
    func srgb() {
        let color = SRGBColor(hex: 0x5ED3B2)
        #expect(color.red == Double(0x5E) / 255 && color.green == Double(0xD3) / 255 && color.blue == Double(0xB2) / 255)
        for hex: UInt32 in [0x000000, 0xFFFFFF, 0x0B0F14, 0x5ED3B2, 0xFF6A55, 0x123456] {
            #expect(SRGBColor(hex: hex).hex == hex)
            #expect(SRGBColor(hex: hex).rounded == SRGBColor(hex: hex))
        }
        let clamped = SRGBColor(red: -0.5, green: 1.5, blue: .nan)
        #expect(clamped == SRGBColor(red: 0, green: 1, blue: 0))
        #expect(SRGBColor(red: 0.5, green: 0.5, blue: 0.5).hex == 0x808080)
    }

    @Test("WCAG contrast: 21 for white on black, 1 for a colour on itself, either way round")
    func contrast() {
        #expect(Self.close(ColorMath.contrast(1, 0), 21, 1e-12))
        #expect(ColorMath.contrast(0, 1) == ColorMath.contrast(1, 0))
        #expect(ColorMath.contrast(0.3, 0.3) == 1)
    }

    @Test("bringing a colour into sRGB keeps its lightness and hue and gives up chroma alone")
    func clamping() {
        // Inside already: unchanged.
        let inside = OKLCh(l: 0.6, c: 0.05, h: 200)
        let kept = SRGBColor(clamping: inside).oklch
        #expect(Self.close(kept.l, inside.l, 1e-7) && Self.close(kept.c, inside.c, 1e-7) && Self.close(kept.h, inside.h, 1e-4), "\(kept)")

        // Far outside: as much chroma as sRGB holds there, on the gamut's edge.
        for h in stride(from: 0.0, to: 360, by: 30) {
            let wanted = OKLCh(l: 0.7, c: 0.5, h: h)
            let color = SRGBColor(clamping: wanted)
            let have = color.oklch
            #expect(Self.close(have.l, 0.7, 1e-6), "hue \(h): L \(have.l)")
            #expect(OKLCh.hueDistance(have.h, h) < 0.01, "hue \(h) became \(have.h)")
            #expect(have.c < 0.5 && have.c > 0.05)
            let channels = [color.red, color.green, color.blue]
            #expect(channels.contains { $0 < 1e-6 || $0 > 1 - 1e-6 }, "hue \(h): \(channels) is not on the edge")
        }

        // Lightness past either end is clamped; no chroma at all is a grey.
        #expect(SRGBColor(clamping: OKLCh(l: 1.4, c: 0, h: 0)).hex == 0xFFFFFF)
        #expect(SRGBColor(clamping: OKLCh(l: -1, c: 0.2, h: 40)).hex == 0x000000)
        let grey = SRGBColor(clamping: OKLCh(l: 0.5, c: -1, h: 40))
        #expect(Self.close((grey.red, grey.green, grey.blue), (grey.red, grey.red, grey.red), 1e-12))
        #expect(SRGBColor(clamping: OKLCh(l: 0.5, c: .nan, h: 40)) == grey)
    }
}
