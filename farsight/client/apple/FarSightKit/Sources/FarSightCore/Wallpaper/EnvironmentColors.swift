import Foundation

/// A point in the space of looks a wallpaper can give the map: a hue and a
/// chroma from its shadow, and a hue and a chroma from its light.
///
/// That is all a wallpaper sets. Lightness is fixed per colour, whatever the
/// image (`EnvironmentToken.lightness`), so contrast hardly depends on the
/// wallpaper, and chroma is held low: at most 0.03 on the shadow side, and on
/// the light side at most 0.10 for the wall, 0.05 for a group's stroke and
/// 0.032 for text (`EnvironmentToken.chromaRule`). The colours that mean
/// something keep their own colour on every wallpaper. The readability test
/// walks this whole space.
public struct PaletteSeed: Sendable, Hashable {
    /// Degrees, [0, 360); 0 when `shadowChroma` is 0.
    public let shadowHue: Double
    /// [0, 0.03].
    public let shadowChroma: Double
    /// Degrees, [0, 360); 0 when `lightChroma` is 0.
    public let lightHue: Double
    /// [0, 0.10].
    public let lightChroma: Double

    public static let shadowChromaRange = 0.0...0.03
    public static let lightChromaRange = 0.0...0.10

    /// Each chroma clamped into its range and each hue into [0, 360); a value
    /// that is not finite is 0, and so is a hue with no chroma, which would
    /// change no colour.
    public init(shadowHue: Double, shadowChroma: Double, lightHue: Double, lightChroma: Double) {
        let shadow = Self.clamped(shadowChroma, Self.shadowChromaRange)
        let light = Self.clamped(lightChroma, Self.lightChromaRange)
        self.shadowChroma = shadow
        self.lightChroma = light
        self.shadowHue = shadow == 0 ? 0 : OKLCh.normalized(shadowHue)
        self.lightHue = light == 0 ? 0 : OKLCh.normalized(lightHue)
    }

    /// The seed of an image's roles: each cluster's hue and chroma, a neutral
    /// cluster's chroma (below `WallpaperCluster.neutralChroma`) taken as 0.
    public init(_ roles: WallpaperRoles) {
        let chroma = { (cluster: WallpaperCluster) in cluster.isNeutral ? 0 : cluster.chroma }
        self.init(
            shadowHue: roles.shadow.hue, shadowChroma: chroma(roles.shadow),
            lightHue: roles.light.hue, lightChroma: chroma(roles.light)
        )
    }

    /// A grey wallpaper's seed: no hue on either side.
    public static let neutral = PaletteSeed(shadowHue: 0, shadowChroma: 0, lightHue: 0, lightChroma: 0)

    private static func clamped(_ value: Double, _ range: ClosedRange<Double>) -> Double {
        value.isFinite ? min(max(value, range.lowerBound), range.upperBound) : 0
    }
}

/// The colours of the map that a wallpaper sets, by name. Each has a fixed
/// lightness in OKLCh and takes the hue of one side of the seed, with a
/// chroma that is a fixed share of that side's, under its own ceiling.
public enum EnvironmentToken: String, Sendable, CaseIterable {
    // From the shadow: the ground and what is built on it.
    case ground, territory, groupFill, panel, panelBar, panelStroke
    // From the light: what is drawn on it.
    case wall, groupStroke, systemGroupStroke, text, secondaryText, tertiaryText

    public enum Side: Sendable {
        case shadow, light
    }

    public var side: Side {
        switch self {
        case .ground, .territory, .groupFill, .panel, .panelBar, .panelStroke: .shadow
        case .wall, .groupStroke, .systemGroupStroke, .text, .secondaryText, .tertiaryText: .light
        }
    }

    /// OKLab L, the same on every wallpaper.
    public var lightness: Double {
        switch self {
        case .ground: 0.19
        case .territory: 0.24
        case .groupFill: 0.215
        case .panel: 0.22
        case .panelBar: 0.25
        case .panelStroke: 0.37
        case .wall: 0.74
        case .groupStroke: 0.50
        case .systemGroupStroke: 0.58
        case .text: 0.94
        case .secondaryText: 0.74
        case .tertiaryText: 0.62
        }
    }

    /// The share of its side's chroma it takes, and the most it takes.
    public var chromaRule: (share: Double, ceiling: Double) {
        switch self {
        case .ground, .territory, .groupFill, .panel, .panelBar, .panelStroke: (1, 0.03)
        case .wall: (1.15, 0.10)
        case .groupStroke: (1, 0.045)
        case .systemGroupStroke: (1, 0.05)
        case .text: (0.3, 0.02)
        case .secondaryText: (0.45, 0.032)
        case .tertiaryText: (0.4, 0.028)
        }
    }

    /// Its colour in OKLCh for `seed`, before it is brought into sRGB.
    public func lch(_ seed: PaletteSeed) -> OKLCh {
        let (hue, chroma) = switch side {
        case .shadow: (seed.shadowHue, seed.shadowChroma)
        case .light: (seed.lightHue, seed.lightChroma)
        }
        let rule = chromaRule
        return OKLCh(l: lightness, c: min(rule.share * chroma, rule.ceiling), h: hue)
    }
}

/// The map's environment colours for one wallpaper: the ground, the
/// surfaces built on it, the strokes and the text. Everything else the map
/// draws in means something and keeps its colour on every wallpaper.
public struct EnvironmentColors: Sendable, Hashable {
    public var ground: SRGBColor
    public var territory: SRGBColor
    public var groupFill: SRGBColor
    public var panel: SRGBColor
    public var panelBar: SRGBColor
    public var panelStroke: SRGBColor
    public var wall: SRGBColor
    public var groupStroke: SRGBColor
    public var systemGroupStroke: SRGBColor
    public var text: SRGBColor
    public var secondaryText: SRGBColor
    public var tertiaryText: SRGBColor

    public init(
        ground: SRGBColor, territory: SRGBColor, groupFill: SRGBColor,
        panel: SRGBColor, panelBar: SRGBColor, panelStroke: SRGBColor,
        wall: SRGBColor, groupStroke: SRGBColor, systemGroupStroke: SRGBColor,
        text: SRGBColor, secondaryText: SRGBColor, tertiaryText: SRGBColor
    ) {
        self.ground = ground
        self.territory = territory
        self.groupFill = groupFill
        self.panel = panel
        self.panelBar = panelBar
        self.panelStroke = panelStroke
        self.wall = wall
        self.groupStroke = groupStroke
        self.systemGroupStroke = systemGroupStroke
        self.text = text
        self.secondaryText = secondaryText
        self.tertiaryText = tertiaryText
    }

    /// The derivation: each token at its fixed lightness, its side's hue and
    /// its share of that side's chroma, brought into sRGB by lowering chroma
    /// alone (`SRGBColor(clamping:)`). Pure: the same seed gives the same
    /// colours.
    public init(_ seed: PaletteSeed) {
        let color = { (token: EnvironmentToken) in SRGBColor(clamping: token.lch(seed)) }
        self.init(
            ground: color(.ground), territory: color(.territory), groupFill: color(.groupFill),
            panel: color(.panel), panelBar: color(.panelBar), panelStroke: color(.panelStroke),
            wall: color(.wall), groupStroke: color(.groupStroke), systemGroupStroke: color(.systemGroupStroke),
            text: color(.text), secondaryText: color(.secondaryText), tertiaryText: color(.tertiaryText)
        )
    }

    public subscript(token: EnvironmentToken) -> SRGBColor {
        switch token {
        case .ground: ground
        case .territory: territory
        case .groupFill: groupFill
        case .panel: panel
        case .panelBar: panelBar
        case .panelStroke: panelStroke
        case .wall: wall
        case .groupStroke: groupStroke
        case .systemGroupStroke: systemGroupStroke
        case .text: text
        case .secondaryText: secondaryText
        case .tertiaryText: tertiaryText
        }
    }

    /// Every colour rounded to 8 bits a channel, as hex constants hold them.
    public var rounded: EnvironmentColors {
        EnvironmentColors(
            ground: ground.rounded, territory: territory.rounded, groupFill: groupFill.rounded,
            panel: panel.rounded, panelBar: panelBar.rounded, panelStroke: panelStroke.rounded,
            wall: wall.rounded, groupStroke: groupStroke.rounded, systemGroupStroke: systemGroupStroke.rounded,
            text: text.rounded, secondaryText: secondaryText.rounded, tertiaryText: tertiaryText.rounded
        )
    }
}
