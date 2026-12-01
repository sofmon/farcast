import Foundation

/// What an image's colours are, measured: its pixels grouped into a few
/// clusters in OKLab, and the two of them the map's colours are taken from.
///
/// No model and no randomness: the same pixels give the same clusters, so a
/// wallpaper's look can be tested. The roles are chosen by one rule
/// (`WallpaperRoles.choose`), the one place a later step may hand to Apple's
/// on-device model, which could then only choose among these clusters.
public struct WallpaperAnalysis: Sendable, Equatable {
    /// Sorted by lightness, darkest first. Never empty.
    public let clusters: [WallpaperCluster]
    public let roles: WallpaperRoles

    /// How many clusters k-means looks for. An image with fewer distinct
    /// colours, or fewer pixels, gets fewer.
    public static let clusterCount = 6
    /// k-means' rounds of assignment and update, at most: it stops sooner
    /// only where a round moves nothing, after which every round would be the
    /// same.
    public static let iterations = 14
    /// The longest side of an image the analysis takes. A larger one is
    /// refused rather than read slowly: the analysis is of a thumbnail.
    public static let maximumSide = 256

    /// The analysis of an 8-bit RGBA image, encoded Display P3, as
    /// `CIContext.createCGImage` draws one: `bytesPerRow` bytes a row, red,
    /// green, blue and alpha in that order. Only opaque pixels (alpha 255)
    /// are read; the colour of the others is not the image's own. It is
    /// meant for the image as decoded, before `WallpaperCap`, so a bright
    /// accent still reads as bright.
    ///
    /// Nil when the bytes cannot hold such an image, a side is longer than
    /// `maximumSide`, or no pixel is opaque.
    public init?(rgba bytes: [UInt8], width: Int, height: Int, bytesPerRow: Int) {
        guard let colors = Self.colors(rgba: bytes, width: width, height: height, bytesPerRow: bytesPerRow) else { return nil }
        self.init(colors: colors)
    }

    /// The analysis of colours already in OKLab, one per pixel. Nil when
    /// there are none.
    public init?(colors: [OKLab]) {
        let clusters = Self.clusters(colors)
        guard let roles = WallpaperRoles.choose(from: clusters) else { return nil }
        self.clusters = clusters
        self.roles = roles
    }

    /// The point of the derivation's space this image is.
    public var seed: PaletteSeed { PaletteSeed(roles) }

    /// The map's environment colours for this image.
    public var colors: EnvironmentColors { EnvironmentColors(seed) }

    /// Every opaque pixel in OKLab, row by row. Nil as the initialiser says.
    public static func colors(rgba bytes: [UInt8], width: Int, height: Int, bytesPerRow: Int) -> [OKLab]? {
        // bytesPerRow no longer than the bytes, so the product cannot overflow.
        guard width > 0, height > 0, width <= maximumSide, height <= maximumSide,
              bytesPerRow >= width * 4, bytesPerRow <= bytes.count,
              bytes.count >= (height - 1) * bytesPerRow + width * 4 else { return nil }
        let levels = ColorMath.linearLevels
        var colors: [OKLab] = []
        colors.reserveCapacity(width * height)
        for y in 0..<height {
            var i = y * bytesPerRow
            for _ in 0..<width {
                if bytes[i + 3] == 255 {
                    let p3 = (levels[Int(bytes[i])], levels[Int(bytes[i + 1])], levels[Int(bytes[i + 2])])
                    colors.append(ColorMath.oklab(fromLinearSRGB: ColorMath.sRGB(fromLinearP3: p3)))
                }
                i += 4
            }
        }
        return colors.isEmpty ? nil : colors
    }

    /// k-means over `colors`, by squared distance in OKLab, with
    /// `clusterCount` clusters seeded at lightness quantiles: the colours
    /// sorted by L (equal L in the order given) and cut into that many runs
    /// of equal length, each run's mean a seed. A colour goes to the nearest
    /// centre, the first of equal ones, and each centre moves to the mean of
    /// its colours; a centre left with none stays where it is. Clusters with
    /// no colour at the end are dropped, so an image of two colours has two.
    /// Sorted by L, darkest first, equal L in seed order. A colour with a
    /// coordinate that is not finite is left out; empty when none is left.
    /// Nothing in it is random.
    public static func clusters(_ given: [OKLab]) -> [WallpaperCluster] {
        let colors = given.filter { $0.l.isFinite && $0.a.isFinite && $0.b.isFinite }
        let n = colors.count
        let k = min(clusterCount, n)
        guard k > 0 else { return [] }

        let byLightness = colors.indices.sorted { (colors[$0].l, $0) < (colors[$1].l, $1) }
        let seeds = (0..<k).map { run in
            mean(of: byLightness[(run * n / k)..<((run + 1) * n / k)].map { colors[$0] })
        }

        let ls = colors.map(\.l), aa = colors.map(\.a), bb = colors.map(\.b)
        var cl = seeds.map(\.l), ca = seeds.map(\.a), cb = seeds.map(\.b)
        var assignment = [Int](repeating: -1, count: n)
        var counts = [Int](repeating: 0, count: k)
        for _ in 0..<iterations {
            var moved = false
            for i in 0..<n {
                let l = ls[i], a = aa[i], b = bb[i]
                var best = 0
                var distance = Double.infinity
                for c in 0..<k {
                    let dl = l - cl[c], da = a - ca[c], db = b - cb[c]
                    let d = dl * dl + da * da + db * db
                    if d < distance {
                        distance = d
                        best = c
                    }
                }
                if assignment[i] != best {
                    assignment[i] = best
                    moved = true
                }
            }
            guard moved else { break }
            var sl = [Double](repeating: 0, count: k), sa = sl, sb = sl
            counts = [Int](repeating: 0, count: k)
            for i in 0..<n {
                let c = assignment[i]
                sl[c] += ls[i]
                sa[c] += aa[i]
                sb[c] += bb[i]
                counts[c] += 1
            }
            for c in 0..<k where counts[c] > 0 {
                let count = Double(counts[c])
                (cl[c], ca[c], cb[c]) = (sl[c] / count, sa[c] / count, sb[c] / count)
            }
        }

        counts = [Int](repeating: 0, count: k)
        for c in assignment { counts[c] += 1 }
        return (0..<k)
            .filter { counts[$0] > 0 }
            .map { WallpaperCluster(share: Double(counts[$0]) / Double(n), lab: OKLab(l: cl[$0], a: ca[$0], b: cb[$0])) }
            .enumerated()
            .sorted { ($0.element.lab.l, $0.offset) < ($1.element.lab.l, $1.offset) }
            .map(\.element)
    }

    private static func mean(of colors: [OKLab]) -> OKLab {
        var sum = (0.0, 0.0, 0.0)
        for color in colors { sum = (sum.0 + color.l, sum.1 + color.a, sum.2 + color.b) }
        let count = Double(max(colors.count, 1))
        return OKLab(l: sum.0 / count, a: sum.1 / count, b: sum.2 / count)
    }
}

/// One of an image's colour clusters.
public struct WallpaperCluster: Sendable, Hashable {
    /// The part of the image's opaque pixels in it, in (0, 1].
    public var share: Double
    /// Its centre: the mean of its pixels.
    public var lab: OKLab

    public init(share: Double, lab: OKLab) {
        self.share = share
        self.lab = lab
    }

    public var lightness: Double { lab.l }
    public var chroma: Double { lab.lch.c }
    /// Degrees, [0, 360); 0 for a colour with no chroma.
    public var hue: Double { lab.lch.h }

    /// Below this chroma a cluster is taken as neutral, a grey: its hue is
    /// noise, and the colours taken from it have none.
    public static let neutralChroma = 0.012

    public var isNeutral: Bool { chroma < Self.neutralChroma }
}

/// The two clusters the map's colours come from: `shadow`, for the ground and
/// the surfaces on it, and `light`, for the walls, strokes and text.
public struct WallpaperRoles: Sendable, Hashable {
    public var shadow: WallpaperCluster
    public var light: WallpaperCluster

    public init(shadow: WallpaperCluster, light: WallpaperCluster) {
        self.shadow = shadow
        self.light = light
    }

    /// Of an image's clusters, the least share a cluster needs to be its
    /// shadow: a sliver of near-black is not the image's ground.
    public static let shadowShare = 0.06
    /// The least lightness a cluster needs to be its light, where one has it.
    public static let lightLightness = 0.55

    /// The rule. Shadow: the darkest cluster with at least `shadowShare` of
    /// the image, or the darkest if none has. Light: of the clusters at least
    /// `lightLightness` light (or of all, if none is), the one with the most
    /// chroma × √share, the first of equals in the order given: a colour that
    /// is both vivid and present. The two may be one cluster. Nil when there
    /// is no cluster. `clusters` is expected darkest first, as
    /// `WallpaperAnalysis.clusters` gives them.
    public static func choose(from clusters: [WallpaperCluster]) -> WallpaperRoles? {
        guard let darkest = clusters.first else { return nil }
        let shadow = clusters.first { $0.share >= shadowShare } ?? darkest
        let bright = clusters.filter { $0.lightness >= lightLightness }
        let pool = bright.isEmpty ? clusters : bright
        var light = pool[0]
        var score = Self.score(light)
        for cluster in pool.dropFirst() {
            let s = Self.score(cluster)
            if s > score {
                light = cluster
                score = s
            }
        }
        return WallpaperRoles(shadow: shadow, light: light)
    }

    private static func score(_ cluster: WallpaperCluster) -> Double {
        let s = cluster.chroma * max(cluster.share, 0).squareRoot()
        return s.isFinite ? s : 0
    }
}
