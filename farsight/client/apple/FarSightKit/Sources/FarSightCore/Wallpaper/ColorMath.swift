import Foundation

/// The one copy of the colour arithmetic the wallpaper rests on, shared by the
/// map's views, the wallpaper's analysis and the tests that hold both.
///
/// sRGB and Display P3 share a transfer curve and a white point (D65) and
/// differ in primaries. Linear values are light; encoded values are what a
/// byte or a SwiftUI colour holds. OKLab and OKLCh are Björn Ottosson's, from
/// linear sRGB: L is perceived lightness, 0 for black and 1 for white, C is
/// chroma and h is hue in degrees.
public enum ColorMath {
    /// The sRGB (and Display P3) transfer curve, encoded to linear. Odd, so a
    /// negative extended-range value stays negative.
    public static func linear(_ v: Double) -> Double {
        let m = abs(v)
        let l = m <= 0.040_45 ? m / 12.92 : pow((m + 0.055) / 1.055, 2.4)
        return v < 0 ? -l : l
    }

    /// The transfer curve, linear to encoded.
    public static func gamma(_ v: Double) -> Double {
        let m = abs(v)
        let g = m <= 0.003_130_8 ? 12.92 * m : 1.055 * pow(m, 1 / 2.4) - 0.055
        return v < 0 ? -g : g
    }

    /// Relative luminance of a linear Display P3 colour.
    public static func luminanceP3(_ r: Double, _ g: Double, _ b: Double) -> Double {
        0.228_974_6 * r + 0.691_738_5 * g + 0.079_286_9 * b
    }

    /// Linear sRGB to linear Display P3.
    public static func p3(fromLinearSRGB c: (Double, Double, Double)) -> (Double, Double, Double) {
        (
            0.822_462_1 * c.0 + 0.177_538_0 * c.1,
            0.033_194_1 * c.0 + 0.966_805_8 * c.1,
            0.017_082_7 * c.0 + 0.072_397_4 * c.1 + 0.910_519_9 * c.2
        )
    }

    /// Linear Display P3 to linear sRGB. A P3 colour outside sRGB comes back
    /// with a channel below 0 or above 1.
    public static func sRGB(fromLinearP3 c: (Double, Double, Double)) -> (Double, Double, Double) {
        (
            1.224_940_1 * c.0 - 0.224_940_4 * c.1,
            -0.042_056_9 * c.0 + 1.042_057_1 * c.1,
            -0.019_637_6 * c.0 - 0.078_636_1 * c.1 + 1.098_273_5 * c.2
        )
    }

    /// WCAG's contrast ratio between two relative luminances, the lighter
    /// over the darker, from 1 to 21.
    public static func contrast(_ a: Double, _ b: Double) -> Double {
        (max(a, b) + 0.05) / (min(a, b) + 0.05)
    }

    /// Linear sRGB to OKLab.
    public static func oklab(fromLinearSRGB c: (Double, Double, Double)) -> OKLab {
        let l = cbrt(0.412_221_470_8 * c.0 + 0.536_332_536_3 * c.1 + 0.051_445_992_9 * c.2)
        let m = cbrt(0.211_903_498_2 * c.0 + 0.680_699_545_1 * c.1 + 0.107_396_956_6 * c.2)
        let s = cbrt(0.088_302_461_9 * c.0 + 0.281_718_837_6 * c.1 + 0.629_978_700_5 * c.2)
        return OKLab(
            l: 0.210_454_255_3 * l + 0.793_617_785_0 * m - 0.004_072_046_8 * s,
            a: 1.977_998_495_1 * l - 2.428_592_205_0 * m + 0.450_593_709_9 * s,
            b: 0.025_904_037_1 * l + 0.782_771_766_2 * m - 0.808_675_766_0 * s
        )
    }

    /// OKLab to linear sRGB. A colour outside sRGB comes back with a channel
    /// below 0 or above 1.
    public static func linearSRGB(from lab: OKLab) -> (Double, Double, Double) {
        let l = lab.l + 0.396_337_777_4 * lab.a + 0.215_803_757_3 * lab.b
        let m = lab.l - 0.105_561_345_8 * lab.a - 0.063_854_172_8 * lab.b
        let s = lab.l - 0.089_484_177_5 * lab.a - 1.291_485_548_0 * lab.b
        let (l3, m3, s3) = (l * l * l, m * m * m, s * s * s)
        return (
            4.076_741_662_1 * l3 - 3.307_711_591_3 * m3 + 0.230_969_929_2 * s3,
            -1.268_438_004_6 * l3 + 2.609_757_401_1 * m3 - 0.341_319_396_5 * s3,
            -0.004_196_086_3 * l3 - 0.703_418_614_7 * m3 + 1.707_614_701_0 * s3
        )
    }

    /// The 256 linear values of the 8-bit encoded levels, 0 to 255.
    public static let linearLevels: [Double] = (0...255).map { linear(Double($0) / 255) }
}

/// A colour in OKLab.
public struct OKLab: Sendable, Hashable {
    public var l: Double
    public var a: Double
    public var b: Double

    public init(l: Double, a: Double, b: Double) {
        self.l = l
        self.a = a
        self.b = b
    }

    /// The same colour in polar form.
    public var lch: OKLCh {
        OKLCh(l: l, c: (a * a + b * b).squareRoot(), h: OKLCh.degrees(atan2(b, a)))
    }

    /// Squared distance, the measure the wallpaper's clusters are made with.
    public func distanceSquared(to other: OKLab) -> Double {
        let dl = l - other.l, da = a - other.a, db = b - other.b
        return dl * dl + da * da + db * db
    }
}

/// A colour in OKLCh: lightness, chroma, and hue in degrees from 0 up to
/// (not including) 360.
public struct OKLCh: Sendable, Hashable {
    public var l: Double
    public var c: Double
    public var h: Double

    /// `h` is brought into [0, 360); a hue that is not finite is 0.
    public init(l: Double, c: Double, h: Double) {
        self.l = l
        self.c = c
        self.h = Self.normalized(h)
    }

    public var lab: OKLab {
        let radians = h * .pi / 180
        return OKLab(l: l, a: c * cos(radians), b: c * sin(radians))
    }

    /// A hue in [0, 360); one that is not finite is 0.
    public static func normalized(_ degrees: Double) -> Double {
        guard degrees.isFinite else { return 0 }
        let h = degrees.truncatingRemainder(dividingBy: 360)
        let positive = h < 0 ? h + 360 : h
        // -1e-20 + 360 rounds to 360 itself.
        return positive >= 360 ? 0 : positive
    }

    static func degrees(_ radians: Double) -> Double {
        normalized(radians * 180 / .pi)
    }

    /// How far apart two hues are around the circle, 0 to 180.
    public static func hueDistance(_ a: Double, _ b: Double) -> Double {
        let d = abs(normalized(a) - normalized(b))
        return min(d, 360 - d)
    }
}

/// An sRGB colour, encoded, each channel in [0, 1]: what a SwiftUI colour
/// made with `Color(red:green:blue:)` holds.
public struct SRGBColor: Sendable, Hashable {
    public var red: Double
    public var green: Double
    public var blue: Double

    /// Each channel clamped into [0, 1]; one that is not finite is 0.
    public init(red: Double, green: Double, blue: Double) {
        self.red = Self.unit(red)
        self.green = Self.unit(green)
        self.blue = Self.unit(blue)
    }

    /// From 0xRRGGBB.
    public init(hex: UInt32) {
        self.init(
            red: Double((hex >> 16) & 0xFF) / 255,
            green: Double((hex >> 8) & 0xFF) / 255,
            blue: Double(hex & 0xFF) / 255
        )
    }

    /// The colour of `lch` with its lightness and hue kept and as much of its
    /// chroma as sRGB holds: the chroma is lowered, never the lightness, until
    /// the colour is inside the gamut. A lightness outside [0, 1] is clamped
    /// first; a negative or non-finite chroma is 0.
    public init(clamping lch: OKLCh) {
        let l = Self.unit(lch.l)
        let c = lch.c.isFinite ? max(lch.c, 0) : 0
        func at(_ chroma: Double) -> (Double, Double, Double) {
            ColorMath.linearSRGB(from: OKLCh(l: l, c: chroma, h: lch.h).lab)
        }
        func inside(_ rgb: (Double, Double, Double)) -> Bool {
            let low = -1e-9, high = 1 + 1e-9
            return rgb.0 >= low && rgb.0 <= high && rgb.1 >= low && rgb.1 <= high && rgb.2 >= low && rgb.2 <= high
        }
        var rgb = at(c)
        if !inside(rgb) {
            // A grey of any lightness in [0, 1] is inside, so the bisection
            // always has an inside end.
            var lo = 0.0, hi = c
            for _ in 0..<48 {
                let mid = (lo + hi) / 2
                if inside(at(mid)) { lo = mid } else { hi = mid }
            }
            rgb = at(lo)
        }
        self.init(red: ColorMath.gamma(rgb.0), green: ColorMath.gamma(rgb.1), blue: ColorMath.gamma(rgb.2))
    }

    /// 0xRRGGBB, each channel rounded to the nearest 8-bit level.
    public var hex: UInt32 {
        let byte = { (v: Double) in UInt32((v * 255).rounded()) }
        return byte(red) << 16 | byte(green) << 8 | byte(blue)
    }

    /// The same colour rounded to 8 bits a channel, as a hex constant holds it.
    public var rounded: SRGBColor { SRGBColor(hex: hex) }

    public var linearSRGB: (Double, Double, Double) {
        (ColorMath.linear(red), ColorMath.linear(green), ColorMath.linear(blue))
    }

    public var linearP3: (Double, Double, Double) {
        ColorMath.p3(fromLinearSRGB: linearSRGB)
    }

    /// WCAG relative luminance.
    public var luminance: Double {
        let p3 = linearP3
        return ColorMath.luminanceP3(p3.0, p3.1, p3.2)
    }

    public var oklch: OKLCh {
        ColorMath.oklab(fromLinearSRGB: linearSRGB).lch
    }

    private static func unit(_ v: Double) -> Double {
        v.isFinite ? min(max(v, 0), 1) : 0
    }
}
