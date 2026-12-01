import Foundation
import Testing
@testable import FarSightCore

/// An image's colours, measured: the pixels it reads, k-means over them, the
/// two roles, and the colours the map takes from them.
@Suite("A wallpaper's colours")
struct WallpaperAnalysisTests {
    /// An RGBA image, `padding` spare bytes at the end of each row filled
    /// with a bright opaque colour that is not the image's.
    static func image(
        width: Int, height: Int, padding: Int = 0,
        _ pixel: (Int, Int) -> (UInt8, UInt8, UInt8, UInt8)
    ) -> (bytes: [UInt8], bytesPerRow: Int) {
        let bytesPerRow = width * 4 + padding
        var bytes = [UInt8](repeating: 0, count: bytesPerRow * height)
        for y in 0..<height {
            for x in 0..<width {
                let (r, g, b, a) = pixel(x, y)
                let i = y * bytesPerRow + x * 4
                (bytes[i], bytes[i + 1], bytes[i + 2], bytes[i + 3]) = (r, g, b, a)
            }
            for p in 0..<padding { bytes[y * bytesPerRow + width * 4 + p] = p % 4 == 1 ? 40 : 255 }
        }
        return (bytes, bytesPerRow)
    }

    static func analyse(width: Int, height: Int, padding: Int = 0, _ pixel: (Int, Int) -> (UInt8, UInt8, UInt8, UInt8)) -> WallpaperAnalysis? {
        let (bytes, bytesPerRow) = image(width: width, height: height, padding: padding, pixel)
        return WallpaperAnalysis(rgba: bytes, width: width, height: height, bytesPerRow: bytesPerRow)
    }

    /// An encoded Display P3 colour in OKLab, as the analysis reads it.
    static func lab(_ r: UInt8, _ g: UInt8, _ b: UInt8) -> OKLab {
        let levels = ColorMath.linearLevels
        return ColorMath.oklab(fromLinearSRGB: ColorMath.sRGB(fromLinearP3: (levels[Int(r)], levels[Int(g)], levels[Int(b)])))
    }

    /// Equal but for rounding: a mean of a hundred equal values need not be
    /// that value to the last bit.
    static func close(_ a: OKLab, _ b: OKLab) -> Bool {
        a.distanceSquared(to: b) < 1e-24
    }

    static func close(_ a: [WallpaperCluster], _ b: [WallpaperCluster]) -> Bool {
        a.count == b.count && zip(a, b).allSatisfy { abs($0.share - $1.share) < 1e-12 && close($0.lab, $1.lab) }
    }

    static func cluster(l: Double, c: Double, h: Double, share: Double) -> WallpaperCluster {
        WallpaperCluster(share: share, lab: OKLCh(l: l, c: c, h: h).lab)
    }

    // MARK: - Reading the pixels

    @Test("the analysis's fixed numbers")
    func constants() {
        #expect(WallpaperAnalysis.clusterCount == 6)
        #expect(WallpaperAnalysis.iterations == 14)
        #expect(WallpaperAnalysis.maximumSide == 256)
        #expect(WallpaperCluster.neutralChroma == 0.012)
        #expect(WallpaperRoles.shadowShare == 0.06)
        #expect(WallpaperRoles.lightLightness == 0.55)
    }

    @Test("bytes that cannot hold the image, a side past 256 and an image with no opaque pixel are refused")
    func refused() {
        let opaque = { (_: Int, _: Int) in (UInt8(30), UInt8(60), UInt8(90), UInt8(255)) }
        let (bytes, row) = Self.image(width: 8, height: 8, opaque)
        #expect(WallpaperAnalysis(rgba: bytes, width: 8, height: 8, bytesPerRow: row) != nil)
        #expect(WallpaperAnalysis(rgba: bytes, width: 0, height: 8, bytesPerRow: row) == nil)
        #expect(WallpaperAnalysis(rgba: bytes, width: 8, height: 0, bytesPerRow: row) == nil)
        #expect(WallpaperAnalysis(rgba: bytes, width: 8, height: 8, bytesPerRow: 28) == nil)
        #expect(WallpaperAnalysis(rgba: bytes, width: 8, height: 9, bytesPerRow: row) == nil)
        #expect(WallpaperAnalysis(rgba: Array(bytes.dropLast()), width: 8, height: 8, bytesPerRow: row) == nil)
        #expect(WallpaperAnalysis(rgba: bytes, width: -1, height: 8, bytesPerRow: row) == nil)
        // A row length that would overflow is refused, not trapped on.
        #expect(WallpaperAnalysis(rgba: bytes, width: 8, height: 8, bytesPerRow: .max) == nil)
        #expect(WallpaperAnalysis(rgba: bytes, width: 8, height: 1, bytesPerRow: .max) == nil)

        #expect(Self.analyse(width: 256, height: 1, opaque) != nil)
        #expect(Self.analyse(width: 257, height: 1, opaque) == nil)
        #expect(Self.analyse(width: 1, height: 257, opaque) == nil)

        #expect(Self.analyse(width: 8, height: 8) { _, _ in (200, 100, 50, 254) } == nil)
        #expect(Self.analyse(width: 8, height: 8) { _, _ in (0, 0, 0, 0) } == nil)
    }

    @Test("the last row may end without its padding")
    func shortLastRow() {
        let (bytes, row) = Self.image(width: 4, height: 3, padding: 12) { _, _ in (10, 200, 120, 255) }
        let trimmed = Array(bytes.dropLast(12))
        #expect(WallpaperAnalysis(rgba: trimmed, width: 4, height: 3, bytesPerRow: row) != nil)
        #expect(WallpaperAnalysis(rgba: Array(trimmed.dropLast()), width: 4, height: 3, bytesPerRow: row) == nil)
    }

    @Test("only the image's own opaque pixels are read: not row padding, not transparent pixels")
    func onlyOpaque() throws {
        let pixel = { (x: Int, y: Int) -> (UInt8, UInt8, UInt8, UInt8) in
            (x + y) % 3 == 0 ? (20, 30, 60, 255) : (220, 140, 40, 255)
        }
        let plain = try #require(Self.analyse(width: 24, height: 16, pixel))
        let padded = try #require(Self.analyse(width: 24, height: 16, padding: 20, pixel))
        #expect(padded == plain)

        // The same image with a transparent stripe of another colour.
        let striped = try #require(Self.analyse(width: 25, height: 16) { x, y in
            x == 24 ? (255, 255, 255, 128) : pixel(x, y)
        })
        #expect(striped == plain)
        let colors = try #require(WallpaperAnalysis.colors(rgba: Self.image(width: 3, height: 1) { x, _ in
            x == 1 ? (255, 255, 255, 0) : (40, 80, 120, 255)
        }.bytes, width: 3, height: 1, bytesPerRow: 12))
        #expect(colors == [Self.lab(40, 80, 120), Self.lab(40, 80, 120)])
    }

    @Test("pixels are read as Display P3: P3's own green is greener than sRGB holds")
    func displayP3() throws {
        let colors = try #require(WallpaperAnalysis.colors(rgba: [0, 255, 0, 255, 255, 255, 255, 255], width: 2, height: 1, bytesPerRow: 8))
        let green = colors[0].lch
        #expect(green.c > 0.29, "P3 green has more chroma than sRGB green's 0.29: \(green.c)")
        #expect(abs(colors[1].l - 1) < 1e-6 && abs(colors[1].a) < 1e-6 && abs(colors[1].b) < 1e-6)
    }

    // MARK: - k-means

    @Test("no colours, no clusters; colours that are not finite are left out")
    func empty() {
        #expect(WallpaperAnalysis.clusters([]).isEmpty)
        #expect(WallpaperAnalysis(colors: []) == nil)
        #expect(WallpaperAnalysis(colors: [OKLab(l: .nan, a: 0, b: 0), OKLab(l: 0.5, a: .infinity, b: 0)]) == nil)
        let one = WallpaperAnalysis.clusters([OKLab(l: .nan, a: 0, b: 0), OKLab(l: 0.4, a: 0.01, b: 0.02)])
        #expect(one == [WallpaperCluster(share: 1, lab: OKLab(l: 0.4, a: 0.01, b: 0.02))])
    }

    @Test("six colours in equal parts are six clusters, each a sixth, darkest first")
    func sixColours() {
        let palette = [
            OKLab(l: 0.9, a: 0.02, b: 0.01), OKLab(l: 0.1, a: 0, b: -0.02), OKLab(l: 0.5, a: -0.1, b: 0.05),
            OKLab(l: 0.3, a: 0.08, b: 0), OKLab(l: 0.7, a: 0, b: 0.12), OKLab(l: 0.6, a: 0.1, b: -0.1),
        ]
        let colors = (0..<600).map { palette[$0 % 6] }
        let clusters = WallpaperAnalysis.clusters(colors)
        #expect(Self.close(clusters, palette.sorted { $0.l < $1.l }.map { WallpaperCluster(share: 1.0 / 6, lab: $0) }))
    }

    @Test("an image with fewer colours than clusters has as many clusters as colours, in their shares")
    func fewColours() {
        let navy = OKLab(l: 0.25, a: -0.01, b: -0.08), sand = OKLab(l: 0.8, a: 0.01, b: 0.05)
        let colors = (0..<1_000).map { $0 % 10 < 7 ? navy : sand }
        let clusters = WallpaperAnalysis.clusters(colors)
        #expect(Self.close(clusters, [WallpaperCluster(share: 0.7, lab: navy), WallpaperCluster(share: 0.3, lab: sand)]))

        let single = WallpaperAnalysis.clusters(Array(repeating: sand, count: 50))
        #expect(Self.close(single, [WallpaperCluster(share: 1, lab: sand)]))

        // Fewer pixels than clusters: one cluster a pixel.
        let three = [OKLab(l: 0.7, a: 0, b: 0), OKLab(l: 0.2, a: 0, b: 0), OKLab(l: 0.5, a: 0.1, b: 0)]
        #expect(WallpaperAnalysis.clusters(three).map(\.lab.l) == [0.2, 0.5, 0.7])
    }

    @Test("two blobs: every cluster falls inside one, and the blobs keep their shares")
    func blobs() {
        var generator = SplitMix64(seed: 42)
        var colors: [OKLab] = []
        for i in 0..<5_000 {
            let dark = i % 5 < 3
            let centre = dark ? OKLab(l: 0.2, a: 0.02, b: -0.06) : OKLab(l: 0.8, a: 0.09, b: 0.07)
            colors.append(OKLab(
                l: centre.l + Double.random(in: -0.05...0.05, using: &generator),
                a: centre.a + Double.random(in: -0.02...0.02, using: &generator),
                b: centre.b + Double.random(in: -0.02...0.02, using: &generator)
            ))
        }
        // Seeds that fall between the blobs end with no colour and are dropped.
        let clusters = WallpaperAnalysis.clusters(colors)
        #expect(clusters.count >= 2 && clusters.count <= 6)
        let dark = clusters.filter { $0.lightness < 0.5 }
        #expect(dark.allSatisfy { $0.lightness > 0.15 && $0.lightness < 0.25 })
        #expect(clusters.filter { $0.lightness >= 0.5 }.allSatisfy { $0.lightness > 0.75 && $0.lightness < 0.85 })
        #expect(abs(dark.map(\.share).reduce(0, +) - 0.6) < 1e-12)
        #expect(abs(clusters.map(\.share).reduce(0, +) - 1) < 1e-12)
        #expect(clusters.map(\.lightness) == clusters.map(\.lightness).sorted())
    }

    @Test("the seeds are the means of six runs of colours by lightness, so the same colours give the same clusters")
    func deterministic() throws {
        var generator = SplitMix64(seed: 9)
        let colors = (0..<3_000).map { _ in
            OKLab(
                l: Double.random(in: 0...1, using: &generator),
                a: Double.random(in: -0.2...0.2, using: &generator),
                b: Double.random(in: -0.2...0.2, using: &generator)
            )
        }
        let first = WallpaperAnalysis.clusters(colors)
        #expect(WallpaperAnalysis.clusters(colors) == first)
        #expect(first.count == 6)

        // An image whose six lightness runs are already its clusters does not
        // move: the seeds are where k-means ends.
        let bands = (0..<600).map { i in OKLab(l: Double(i / 100) * 0.15 + 0.1, a: 0, b: 0) }
        let clusters = WallpaperAnalysis.clusters(Array(bands.reversed()))
        #expect(Self.close(clusters, (0..<6).map { WallpaperCluster(share: 1.0 / 6, lab: OKLab(l: Double($0) * 0.15 + 0.1, a: 0, b: 0)) }))

        // The same pixels, analysed as an image twice.
        let pixel = { (x: Int, y: Int) -> (UInt8, UInt8, UInt8, UInt8) in
            (UInt8((x * 37 + y * 11) % 256), UInt8((x * y) % 256), UInt8((x + 3 * y) % 256), 255)
        }
        let a = try #require(Self.analyse(width: 64, height: 48, pixel))
        let b = try #require(Self.analyse(width: 64, height: 48, pixel))
        #expect(a == b)
        #expect(a.seed == b.seed && a.colors == b.colors)
    }

    // MARK: - Roles

    @Test("no cluster, no roles")
    func noRoles() {
        #expect(WallpaperRoles.choose(from: []) == nil)
    }

    @Test("a grey image has no hue on either side")
    func neutral() throws {
        let analysis = try #require(Self.analyse(width: 32, height: 32) { x, y in
            let v = UInt8((x * 8 + y) % 256)
            return (v, v, v, 255)
        })
        #expect(analysis.clusters.allSatisfy { $0.isNeutral })
        #expect(analysis.seed == .neutral)
        #expect(analysis.colors == EnvironmentColors(.neutral))
    }

    @Test("a one-colour image is its own shadow and light, its chroma held to each side's ceiling")
    func monochrome() throws {
        let analysis = try #require(Self.analyse(width: 16, height: 16) { _, _ in (0, 150, 140, 255) })
        #expect(analysis.clusters.count == 1)
        let teal = analysis.clusters[0]
        #expect(analysis.roles == WallpaperRoles(shadow: teal, light: teal))
        #expect(teal.chroma > 0.10)
        let seed = analysis.seed
        #expect(seed.shadowChroma == 0.03 && seed.lightChroma == 0.10)
        #expect(abs(seed.shadowHue - teal.hue) < 1e-9 && abs(seed.lightHue - teal.hue) < 1e-9)
    }

    @Test("one bright accent on a dark image: the accent is the light, the dark the shadow")
    func accent() throws {
        // 70% navy, 20% slate, 10% bright orange.
        let analysis = try #require(Self.analyse(width: 50, height: 20) { x, y in
            let i = y * 50 + x
            if i % 10 == 0 { return (255, 140, 30, 255) }
            if i % 10 < 3 { return (60, 70, 90, 255) }
            return (14, 22, 52, 255)
        })
        let orange = Self.lab(255, 140, 30), navy = Self.lab(14, 22, 52)
        #expect(analysis.clusters.count == 3)
        #expect(Self.close(analysis.roles.light.lab, orange))
        #expect(abs(analysis.roles.light.share - 0.1) < 1e-12)
        #expect(Self.close(analysis.roles.shadow.lab, navy))
        #expect(OKLCh.hueDistance(analysis.seed.lightHue, orange.lch.h) < 1e-9)
        #expect(OKLCh.hueDistance(analysis.seed.shadowHue, navy.lch.h) < 1e-9)
    }

    @Test("a sliver of black is not the shadow; with no cluster of 6% the darkest is")
    func shadowShare() {
        let sliver = Self.cluster(l: 0.05, c: 0, h: 0, share: 0.03)
        let ground = Self.cluster(l: 0.3, c: 0.05, h: 140, share: 0.5)
        let sky = Self.cluster(l: 0.7, c: 0.06, h: 230, share: 0.47)
        #expect(WallpaperRoles.choose(from: [sliver, ground, sky])?.shadow == ground)
        let exactly = Self.cluster(l: 0.05, c: 0.02, h: 20, share: 0.06)
        #expect(WallpaperRoles.choose(from: [exactly, ground, sky])?.shadow == exactly)
        let thin = (0..<20).map { Self.cluster(l: 0.1 + Double($0) * 0.04, c: 0.03, h: Double($0) * 18, share: 0.05) }
        #expect(WallpaperRoles.choose(from: thin)?.shadow == thin[0])
    }

    @Test("the light is the most vivid and present of the light clusters: chroma times the root of its share")
    func lightScore() {
        let dark = Self.cluster(l: 0.2, c: 0.2, h: 30, share: 0.5)
        let small = Self.cluster(l: 0.6, c: 0.16, h: 60, share: 0.04)
        let large = Self.cluster(l: 0.8, c: 0.06, h: 250, share: 0.46)
        // 0.16 × 0.2 = 0.032 against 0.06 × 0.678 = 0.0407: the large one.
        #expect(WallpaperRoles.choose(from: [dark, small, large])?.light == large)
        let vivid = Self.cluster(l: 0.6, c: 0.25, h: 60, share: 0.04)
        // 0.25 × 0.2 = 0.05: the vivid one, small as it is.
        #expect(WallpaperRoles.choose(from: [dark, vivid, large])?.light == vivid)
        // The dark cluster is the most vivid of all, and not light enough.
        #expect(WallpaperRoles.choose(from: [dark, small, large])?.light != dark)
    }

    @Test("an image with nothing light takes its light from all its clusters")
    func veryDark() throws {
        let clusters = [
            Self.cluster(l: 0.1, c: 0.01, h: 0, share: 0.6),
            Self.cluster(l: 0.3, c: 0.12, h: 300, share: 0.3),
            Self.cluster(l: 0.45, c: 0.02, h: 90, share: 0.1),
        ]
        let roles = try #require(WallpaperRoles.choose(from: clusters))
        #expect(roles.shadow == clusters[0] && roles.light == clusters[1])
        // From pixels: a night sky with a dim violet glow.
        let analysis = try #require(Self.analyse(width: 40, height: 40) { x, y in
            (x + y) % 4 == 0 ? (60, 20, 90, 255) : (6, 6, 10, 255)
        })
        #expect(analysis.clusters.allSatisfy { $0.lightness < 0.55 })
        #expect(OKLCh.hueDistance(analysis.seed.lightHue, Self.lab(60, 20, 90).lch.h) < 1e-9)
        #expect(analysis.colors.ground == EnvironmentColors(analysis.seed).ground)
    }

    @Test("a very bright image still gives a dark ground: lightness is fixed, only hue and chroma come from it")
    func veryBright() throws {
        let analysis = try #require(Self.analyse(width: 40, height: 40) { x, y in
            (x * y) % 3 == 0 ? (250, 246, 235, 255) : (255, 214, 170, 255)
        })
        #expect(analysis.clusters.allSatisfy { $0.lightness > 0.85 })
        #expect(analysis.roles.shadow == analysis.clusters[0])
        let ground = analysis.colors.ground.oklch
        #expect(abs(ground.l - 0.19) < 1e-6)
        #expect(analysis.colors.ground.luminance < 0.01)
    }

    @Test("ties go to the first cluster in the order given")
    func ties() {
        // Chroma exactly 0.1 in both, to the last bit.
        let a = WallpaperCluster(share: 0.5, lab: OKLab(l: 0.6, a: 0.1, b: 0))
        let b = WallpaperCluster(share: 0.5, lab: OKLab(l: 0.7, a: 0, b: -0.1))
        #expect(WallpaperRoles.choose(from: [a, b])?.light == a)
        #expect(WallpaperRoles.choose(from: [b, a])?.light == b)
    }

    @Test("the rule's two edges: a cluster exactly 0.55 light is in the light pool, one exactly 0.012 in chroma is not neutral")
    func edges() {
        // Vivid and dark: the light only if the pool were all clusters.
        let dark = WallpaperCluster(share: 0.5, lab: OKLCh(l: 0.2, c: 0.2, h: 30).lab)
        let edge = WallpaperCluster(share: 0.5, lab: OKLab(l: WallpaperRoles.lightLightness, a: 0.05, b: 0))
        #expect(WallpaperRoles.choose(from: [dark, edge])?.light == edge)
        let atThreshold = WallpaperCluster(share: 1, lab: OKLab(l: 0.5, a: WallpaperCluster.neutralChroma, b: 0))
        #expect(atThreshold.chroma == WallpaperCluster.neutralChroma)
        #expect(!atThreshold.isNeutral)
    }

    // MARK: - The seed and the derivation

    @Test("a cluster below 0.012 chroma is neutral, and gives its side no hue")
    func neutralThreshold() {
        let grey = Self.cluster(l: 0.3, c: 0.011, h: 120, share: 0.5)
        let tinted = Self.cluster(l: 0.7, c: 0.013, h: 40, share: 0.5)
        #expect(grey.isNeutral && !tinted.isNeutral)
        let seed = PaletteSeed(WallpaperRoles(shadow: grey, light: tinted))
        #expect(seed.shadowChroma == 0 && seed.shadowHue == 0)
        #expect(abs(seed.lightChroma - 0.013) < 1e-12 && abs(seed.lightHue - 40) < 1e-9)
    }

    @Test("a seed holds its chroma in range, its hue in [0, 360), and no hue without chroma")
    func seedClamps() {
        let seed = PaletteSeed(shadowHue: -90, shadowChroma: 0.5, lightHue: 725, lightChroma: 0.4)
        #expect(seed.shadowChroma == 0.03 && seed.lightChroma == 0.10)
        #expect(seed.shadowHue == 270 && seed.lightHue == 5)
        let flat = PaletteSeed(shadowHue: 100, shadowChroma: -1, lightHue: 200, lightChroma: 0)
        #expect(flat == .neutral)
        let broken = PaletteSeed(shadowHue: .nan, shadowChroma: 0.02, lightHue: 30, lightChroma: .nan)
        #expect(broken.shadowHue == 0 && broken.shadowChroma == 0.02 && broken.lightChroma == 0 && broken.lightHue == 0)
        #expect(PaletteSeed.shadowChromaRange == 0...0.03 && PaletteSeed.lightChromaRange == 0...0.10)
    }

    @Test("each colour's lightness, side and chroma rule, as decided")
    func tokens() {
        let table: [(EnvironmentToken, Double, EnvironmentToken.Side, Double, Double)] = [
            (.ground, 0.19, .shadow, 1, 0.03), (.territory, 0.24, .shadow, 1, 0.03), (.groupFill, 0.215, .shadow, 1, 0.03),
            (.panel, 0.22, .shadow, 1, 0.03), (.panelBar, 0.25, .shadow, 1, 0.03), (.panelStroke, 0.37, .shadow, 1, 0.03),
            (.wall, 0.74, .light, 1.15, 0.10), (.groupStroke, 0.50, .light, 1, 0.045),
            (.systemGroupStroke, 0.58, .light, 1, 0.05), (.text, 0.94, .light, 0.3, 0.02),
            (.secondaryText, 0.74, .light, 0.45, 0.032), (.tertiaryText, 0.62, .light, 0.4, 0.028),
        ]
        #expect(table.map(\.0) == EnvironmentToken.allCases)
        for (token, lightness, side, share, ceiling) in table {
            #expect(token.lightness == lightness && token.side == side)
            #expect(token.chromaRule.share == share && token.chromaRule.ceiling == ceiling)
        }
        let seed = PaletteSeed(shadowHue: 40, shadowChroma: 0.02, lightHue: 250, lightChroma: 0.08)
        let wall = EnvironmentToken.wall.lch(seed)
        #expect(wall.l == 0.74 && abs(wall.c - 0.092) < 1e-15 && wall.h == 250)
        // 0.3 × 0.08 and 0.45 × 0.08 are over their ceilings; 0.4 × 0.08 too.
        #expect(EnvironmentToken.text.lch(seed).c == 0.02)
        #expect(EnvironmentToken.secondaryText.lch(seed).c == 0.032)
        #expect(EnvironmentToken.tertiaryText.lch(seed).c == 0.028)
        #expect(EnvironmentToken.groupStroke.lch(seed).c == 0.045)
        #expect(EnvironmentToken.systemGroupStroke.lch(seed).c == 0.05)
        let pale = PaletteSeed(shadowHue: 40, shadowChroma: 0.02, lightHue: 250, lightChroma: 0.03)
        #expect(abs(EnvironmentToken.text.lch(pale).c - 0.009) < 1e-15)
        #expect(abs(EnvironmentToken.wall.lch(pale).c - 0.0345) < 1e-15)
        #expect(EnvironmentToken.groupStroke.lch(pale).c == 0.03)
        #expect(EnvironmentToken.ground.lch(seed) == OKLCh(l: 0.19, c: 0.02, h: 40))
    }

    @Test("every token's most chroma fits inside sRGB at its lightness, at every hue, so none is ever bent")
    func insideSRGB() {
        for token in EnvironmentToken.allCases {
            for h in 0..<360 {
                let want = OKLCh(l: token.lightness, c: token.chromaRule.ceiling, h: Double(h))
                let have = SRGBColor(clamping: want).oklch
                #expect(abs(have.c - want.c) < 1e-7, "\(token.rawValue) at \(h)°: \(have.c)")
            }
        }
    }

    @Test("for any clusters, the derived colours lie in the space decided: fixed lightness, held chroma, the side's hue")
    func derivationSpace() {
        var generator = SplitMix64(seed: 2_026)
        for trial in 0..<1_500 {
            let count = Int.random(in: 1...6, using: &generator)
            var clusters = (0..<count).map { _ in
                Self.cluster(
                    l: Double.random(in: 0...1, using: &generator),
                    c: Double.random(in: 0...0.35, using: &generator),
                    h: Double.random(in: 0..<360, using: &generator),
                    share: Double.random(in: 0.001...1, using: &generator)
                )
            }
            clusters.sort { $0.lightness < $1.lightness }
            guard let roles = WallpaperRoles.choose(from: clusters) else {
                Issue.record("no roles for \(clusters)")
                continue
            }
            #expect(clusters.contains(roles.shadow) && clusters.contains(roles.light))
            let seed = PaletteSeed(roles)
            #expect(PaletteSeed.shadowChromaRange.contains(seed.shadowChroma))
            #expect(PaletteSeed.lightChromaRange.contains(seed.lightChroma))
            #expect(seed.shadowChroma == 0 || seed.shadowChroma >= WallpaperCluster.neutralChroma)
            #expect(seed.lightChroma == 0 || seed.lightChroma >= WallpaperCluster.neutralChroma)
            let colors = EnvironmentColors(seed)
            for token in EnvironmentToken.allCases {
                let have = colors[token].oklch
                let (hue, chroma) = token.side == .shadow ? (seed.shadowHue, seed.shadowChroma) : (seed.lightHue, seed.lightChroma)
                let held = min(token.chromaRule.share * chroma, token.chromaRule.ceiling)
                #expect(abs(have.l - token.lightness) < 1e-6, "trial \(trial), \(token.rawValue): L \(have.l)")
                #expect(have.c <= token.chromaRule.ceiling + 1e-7 && abs(have.c - held) < 1e-6, "trial \(trial), \(token.rawValue): C \(have.c)")
                #expect(have.c <= 0.10 + 1e-7)
                if have.c > 1e-3 { #expect(OKLCh.hueDistance(have.h, hue) < 0.01, "trial \(trial), \(token.rawValue): h \(have.h)") }
            }
        }
    }

    @Test("the derivation is pure, and its colours read back by name")
    func derivation() {
        let seed = PaletteSeed(shadowHue: 210, shadowChroma: 0.025, lightHue: 30, lightChroma: 0.07)
        let colors = EnvironmentColors(seed)
        #expect(EnvironmentColors(seed) == colors)
        let named: [(EnvironmentToken, SRGBColor)] = [
            (.ground, colors.ground), (.territory, colors.territory), (.groupFill, colors.groupFill),
            (.panel, colors.panel), (.panelBar, colors.panelBar), (.panelStroke, colors.panelStroke),
            (.wall, colors.wall), (.groupStroke, colors.groupStroke), (.systemGroupStroke, colors.systemGroupStroke),
            (.text, colors.text), (.secondaryText, colors.secondaryText), (.tertiaryText, colors.tertiaryText),
        ]
        for (token, color) in named {
            #expect(colors[token] == color)
            #expect(colors[token] == SRGBColor(clamping: token.lch(seed)))
            #expect(colors.rounded[token].hex == color.hex)
            #expect(colors.rounded[token] == SRGBColor(hex: color.hex))
        }
    }

    @Test("a grey wallpaper's colours are greys, from a near-black ground to a near-white text")
    func neutralColours() {
        let colors = EnvironmentColors(.neutral)
        for token in EnvironmentToken.allCases {
            let color = colors[token]
            #expect(abs(color.red - color.green) < 1e-6 && abs(color.green - color.blue) < 1e-6, "\(token.rawValue)")
        }
        #expect(colors.ground.hex == 0x141414)
        #expect(colors.text.hex == 0xEBEBEB)
    }

    @Test("over the whole space, the surfaces stay in their order of light, and panel text keeps 4.5:1 on an opaque panel")
    func order() {
        for shadowHue in stride(from: 0.0, to: 360, by: 15) {
            for shadowChroma in [0, 0.015, 0.03] {
                for lightHue in stride(from: 0.0, to: 360, by: 15) {
                    for lightChroma in [0, 0.05, 0.10] {
                        let seed = PaletteSeed(shadowHue: shadowHue, shadowChroma: shadowChroma, lightHue: lightHue, lightChroma: lightChroma)
                        let c = EnvironmentColors(seed)
                        let y = { (token: EnvironmentToken) in c[token].luminance }
                        let order: [EnvironmentToken] = [.ground, .groupFill, .panel, .territory, .panelBar, .panelStroke, .groupStroke, .systemGroupStroke, .tertiaryText, .text]
                        for (low, high) in zip(order, order.dropFirst()) {
                            #expect(y(low) < y(high), "\(seed): \(low.rawValue) against \(high.rawValue)")
                        }
                        #expect(y(.tertiaryText) < y(.secondaryText) && y(.secondaryText) < y(.text))
                        for text in [EnvironmentToken.text, .secondaryText, .tertiaryText] {
                            let ratio = ColorMath.contrast(y(text), y(.panel))
                            #expect(ratio >= 4.5, "\(seed): \(text.rawValue) on the panel, \(ratio)")
                        }
                    }
                }
            }
        }
    }
}
