import Foundation

/// How bright a wallpaper may be, and the one curve that brings any image
/// under it.
///
/// Readability rests on one number: no wallpaper pixel is brighter than
/// relative luminance `luminance` (linear Display P3). Over anything under it,
/// the lines, labels and text the readability test lists keep WCAG contrast on
/// the map's surfaces, whatever the image. Every wallpaper, FarCast's own or
/// the operator's, is brought under it when it is prepared, by one curve on
/// luminance alone:
///
///     L' = cap · (1 − e^(−L / cap))
///
/// Each pixel's linear RGB is scaled by L'/L, so its hue and its saturation
/// are kept and only its light changes. The curve is below the cap for every
/// luminance a pixel can have, rises with L, and is close to L itself for
/// dark pixels (6% lower at L = 0.04), so a dark image comes through nearly as
/// it is and a bright one is compressed towards the cap. It never brightens a
/// pixel: 1 − e^(−x) ≤ x.
public enum WallpaperCap {
    /// The brightest a wallpaper pixel may be: relative luminance, linear
    /// Display P3.
    public static let luminance = 0.32

    /// The curve, on relative luminance. Zero, a negative luminance and one
    /// that is not finite give 0; a finite one gives less than the cap, up to
    /// a luminance so large (about 12, far past any pixel's 1) that
    /// 1 − e^(−L / cap) rounds to 1 in a Double, where it gives the cap itself.
    public static func curve(_ l: Double) -> Double {
        guard l.isFinite, l > 0 else { return 0 }
        return luminance * -expm1(-l / luminance)
    }

    /// One pixel, linear Display P3, capped: its channels scaled by L'/L, then,
    /// if one is above 1 (an extended-range input), all three scaled so the
    /// largest is 1. A pixel of no luminance, or of a negative or non-finite
    /// one, is black.
    public static func apply(_ c: (Double, Double, Double)) -> (Double, Double, Double) {
        let l = ColorMath.luminanceP3(c.0, c.1, c.2)
        guard l.isFinite, l > 0, c.0.isFinite, c.1.isFinite, c.2.isFinite else { return (0, 0, 0) }
        let k = curve(l) / l
        var out = (c.0 * k, c.1 * k, c.2 * k)
        let top = max(out.0, out.1, out.2)
        if top > 1 { out = (out.0 / top, out.1 / top, out.2 / top) }
        return out
    }

    /// 8-bit RGBA, encoded Display P3, every pixel capped by `apply`: each
    /// colour byte read through the 256 linear levels, the pixel capped, and
    /// each channel encoded again to the nearest level. Alpha is kept.
    ///
    /// Every complete group of four bytes is taken as a pixel, so row padding
    /// is changed too, which nothing draws. The colour bytes are taken as the
    /// colour, as they are for an opaque pixel: an image with transparency is
    /// to be drawn opaque (over the ground) first, because a premultiplied
    /// pixel capped here would not be capped once it is composited.
    ///
    /// Rounding to 8 bits moves each channel by about half a level at most,
    /// and the brightest the curve gives an 8-bit pixel is about 0.306 (pure
    /// white), so every pixel stays under the cap as encoded.
    public static func apply(rgba bytes: [UInt8]) -> [UInt8] {
        let levels = ColorMath.linearLevels
        let encode = encodeTable
        let top = Double(encode.count - 1)
        var out = bytes
        var i = 0
        while i + 3 < bytes.count {
            let r = levels[Int(bytes[i])], g = levels[Int(bytes[i + 1])], b = levels[Int(bytes[i + 2])]
            let l = ColorMath.luminanceP3(r, g, b)
            if l > 0 {
                // An 8-bit Display P3 pixel is never above 1 in a channel,
                // and the curve never brightens, so no channel passes 1.
                let k = curve(l) / l
                out[i] = encode[Int(min(r * k, 1) * top + 0.5)]
                out[i + 1] = encode[Int(min(g * k, 1) * top + 0.5)]
                out[i + 2] = encode[Int(min(b * k, 1) * top + 0.5)]
            }
            i += 4
        }
        return out
    }

    /// Linear values in steps of 1/65535, encoded to the nearest 8-bit level.
    /// A step is about a twentieth of a level at most, in the darkest tones,
    /// where the transfer curve is steepest.
    static let encodeTable: [UInt8] = (0...65_535).map { i in
        UInt8(min(max((ColorMath.gamma(Double(i) / 65_535) * 255).rounded(), 0), 255))
    }
}
