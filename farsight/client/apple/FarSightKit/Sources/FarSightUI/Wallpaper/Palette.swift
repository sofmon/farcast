import SwiftUI
import FarSightCore

/// The map's colours, for one wallpaper.
///
/// Two kinds. The environment colours — the ground, the surfaces built on
/// it, the walls, the strokes and the text — are derived from the wallpaper
/// (`EnvironmentColors`, FarSightCore), each at a fixed lightness with a low
/// chroma, so every wallpaper gives the map its own look and none moves the
/// contrast much. The meaning colours — a state, a level, a kind of line —
/// are fixed, whatever the wallpaper, so a state reads the same on every one.
///
/// Passed down the view tree in the environment (`\.palette`) and read with
/// `@Environment(\.palette)`; a Canvas closure captures the palette its view
/// read in `body`. WallpaperTests holds every palette the derivation can make
/// to WCAG contrast over every wallpaper under the cap.
public nonisolated struct Palette: Sendable, Equatable {
    /// The colours the wallpaper sets.
    public var environment: EnvironmentColors

    public init(_ environment: EnvironmentColors) {
        self.environment = environment
    }

    /// The palette of a point in the derivation's space, each colour rounded
    /// to 8 bits a channel, as `standard` is written.
    public init(_ seed: PaletteSeed) {
        self.init(EnvironmentColors(seed).rounded)
    }

    /// The palette an image's analysis gives.
    public init(_ analysis: WallpaperAnalysis) {
        self.init(analysis.seed)
    }

    /// FarCast's own wallpaper's palette, written out so the first frame
    /// needs no analysis. WallpaperTests holds it to what the derivation
    /// makes of `Wallpaper/default.heic`.
    public static let standard = Palette(EnvironmentColors(
        ground: SRGBColor(hex: 0x0D1519),
        territory: SRGBColor(hex: 0x182125),
        groupFill: SRGBColor(hex: 0x121B1F),
        panel: SRGBColor(hex: 0x131C20),
        panelBar: SRGBColor(hex: 0x1A2328),
        panelStroke: SRGBColor(hex: 0x384146),
        wall: SRGBColor(hex: 0xC5A57A),
        groupStroke: SRGBColor(hex: 0x736046),
        systemGroupStroke: SRGBColor(hex: 0x8C7659),
        text: SRGBColor(hex: 0xF3EADE),
        secondaryText: SRGBColor(hex: 0xB5A998),
        tertiaryText: SRGBColor(hex: 0x8F8477)
    ))

    // MARK: - Environment colours, from the wallpaper

    /// The ground: what shows before the wallpaper is ready and wherever it
    /// is not drawn, and the casing under every connection line.
    public var ground: Color { Color(environment.ground) }
    public var territory: Color { Color(environment.territory) }
    public var groupFill: Color { Color(environment.groupFill) }
    public var wall: Color { Color(environment.wall) }
    public var groupStroke: Color { Color(environment.groupStroke) }
    /// FarCast's own: the FarCast button's resting outline and its sheet's
    /// rim (it was the system group's frame).
    public var systemGroupStroke: Color { Color(environment.systemGroupStroke) }
    public var panel: Color { Color(environment.panel) }
    public var panelStroke: Color { Color(environment.panelStroke) }
    public var panelBar: Color { Color(environment.panelBar) }
    public var text: Color { Color(environment.text) }
    public var secondaryText: Color { Color(environment.secondaryText) }
    public var tertiaryText: Color { Color(environment.tertiaryText) }

    // Surfaces over the wallpaper. Each lets some of it through and covers
    // the rest with its own colour, enough that the labels and text
    // WallpaperTests lists keep WCAG contrast on it over any wallpaper no
    // brighter than WallpaperCap.luminance. Outlines and faded lines are not
    // held to that; WallpaperTests names them.

    /// How much of a chip is its own colour: the least, in steps of 0.005,
    /// at which a label in the watch colour (#8A93A0) keeps 4.5:1 on a chip
    /// over any wallpaper under the cap, for every palette (4.53; 4.44 at
    /// 0.94).
    public static let chipOpacity = 0.945
    /// How much of an instance's surface is its own colour.
    public static let territorySurfaceOpacity = 0.62
    /// How much of a group's surface is its own colour: the least, in steps
    /// of 0.01, at which a group's secondary text keeps 4.5:1 on it over the
    /// instance's surface over any frosted wallpaper under the cap, for
    /// every palette (4.51; 4.46 at 0.67, 4.11 at 0.6).
    public static let groupSurfaceOpacity = 0.68

    /// Behind a label: a connection's, a gate's, an instance's, and a repo's
    /// name in the app strip. Nearly opaque, because a label may stand on the
    /// open wallpaper or, in the strip, on an app's light page.
    var chip: Color { ground.opacity(Self.chipOpacity) }
    /// Under every connection line, opaque: a line's contrast is held
    /// against it, not against the wallpaper.
    var casing: Color { ground }
    /// The inside of an instance's wall, over the wallpaper's frosted form.
    var territorySurface: Color { territory.opacity(Self.territorySurfaceOpacity) }
    /// A group's frame, over its instance's surface.
    var groupSurface: Color { groupFill.opacity(Self.groupSurfaceOpacity) }

    // MARK: - Meaning colours, fixed

    /// The colours that mean something, the same on every wallpaper.
    enum Fixed {
        // States.
        static let running = SRGBColor(hex: 0x5ED3B2)
        static let stopped = SRGBColor(hex: 0x8A93A0)
        static let focus = SRGBColor(hex: 0x7FB8F2)
        static let warning = SRGBColor(hex: 0xFF9F43)
        static let critical = SRGBColor(hex: 0xFF6A55)
        static let illustrative = SRGBColor(hex: 0xB7A4FF)
        static let money = SRGBColor(hex: 0xE8C98A)
        // Connections, by what is known about them.
        static let observed = SRGBColor(hex: 0x7FB8F2)
        static let declared = SRGBColor(hex: 0xB4B9BF)
        static let denied = SRGBColor(hex: 0xFF6A55)
        static let storage = SRGBColor(hex: 0x5ED3B2)
        static let keeper = SRGBColor(hex: 0xC9CFD6)
        static let planned = SRGBColor(hex: 0xB7A4FF)
        static let watch = SRGBColor(hex: 0x8A93A0)
        // An app's page, until tiles exist.
        static let page = SRGBColor(hex: 0xF3F1EC)
        static let pageInk = SRGBColor(hex: 0xD9D4CA)
        static let pageInkStrong = SRGBColor(hex: 0xBEB6A8)
    }

    var running: Color { Color(Fixed.running) }
    var stopped: Color { Color(Fixed.stopped) }
    var focus: Color { Color(Fixed.focus) }
    var warning: Color { Color(Fixed.warning) }
    var critical: Color { Color(Fixed.critical) }
    var illustrative: Color { Color(Fixed.illustrative) }
    var money: Color { Color(Fixed.money) }
    var observed: Color { Color(Fixed.observed) }
    var declared: Color { Color(Fixed.declared) }
    var denied: Color { Color(Fixed.denied) }
    var storage: Color { Color(Fixed.storage) }
    var keeper: Color { Color(Fixed.keeper) }
    var planned: Color { Color(Fixed.planned) }
    var watch: Color { Color(Fixed.watch) }
    var page: Color { Color(Fixed.page) }
    var pageInk: Color { Color(Fixed.pageInk) }
    var pageInkStrong: Color { Color(Fixed.pageInkStrong) }
    /// The ground's decorative dot grid.
    var gridDot: Color { Color.white.opacity(0.06) }

    // MARK: - By meaning

    /// Spending by the kernel's own level, never by a share worked out here:
    /// calm, then a warning, then critical where TechnoCore acts. A level not
    /// read is said in plain text, never in the calm colour.
    func level(_ level: Spending.Level) -> Color {
        switch level {
        case .ok, .warn50: running
        case .warn75, .warn90: warning
        case .reached: critical
        case .unknown: secondaryText
        }
    }

    /// An app's state. Only a running app is drawn in the running colour; one
    /// not read is drawn in the secondary text colour, with a dashed outline
    /// (`Theme.stateDash`), so it never passes for running.
    func state(_ state: AppState) -> Color {
        switch state {
        case .running: running
        case .starting: warning
        case .stopped, .notDeployed: stopped
        case .unknown: secondaryText
        }
    }

    /// A device by its health. One not read is not called unhealthy.
    func device(_ device: Device) -> Color {
        switch device.health {
        case .healthy: device.role == .operator ? focus : keeper
        case .expired, .revoked, .unseen: warning
        case .unknown: secondaryText
        }
    }

    func severity(_ severity: WorldAlert.Severity) -> Color {
        severity == .critical ? critical : warning
    }
}

extension Color {
    /// An encoded sRGB colour, as FarSightCore holds one.
    nonisolated init(_ color: SRGBColor) {
        self.init(.sRGB, red: color.red, green: color.green, blue: color.blue)
    }
}

// MARK: - In the environment

/// Where a view finds its palette. Written out rather than made with the
/// Entry macro, whose attribute is outside the source gate's set.
nonisolated struct PaletteKey: EnvironmentKey {
    static let defaultValue = Palette.standard
}

extension EnvironmentValues {
    /// The palette of the wallpaper shown, `Palette.standard` until one is.
    public nonisolated var palette: Palette {
        get { self[PaletteKey.self] }
        set { self[PaletteKey.self] = newValue }
    }
}

/// Puts a palette in the environment, and interpolates from the last one
/// when the change comes inside an animation, so the map's colours change
/// with the wallpaper's crossfade.
struct PaletteEnvironment: ViewModifier, Animatable {
    var palette: Palette

    nonisolated var animatableData: PaletteVector {
        get { PaletteVector(palette.environment) }
        set { palette = Palette(newValue.colors) }
    }

    func body(content: Content) -> some View {
        content.environment(\.palette, palette)
    }
}

/// The environment colours as numbers, encoded sRGB, three a colour in
/// `EnvironmentToken` order: what SwiftUI interpolates between two palettes.
/// A missing value is 0, which is what `zero`, the empty vector, holds.
nonisolated struct PaletteVector: VectorArithmetic, Sendable {
    var values: [Double]

    init(values: [Double]) {
        self.values = values
    }

    init(_ colors: EnvironmentColors) {
        values = EnvironmentToken.allCases.flatMap { token in
            let color = colors[token]
            return [color.red, color.green, color.blue]
        }
    }

    /// The colours this vector holds, each channel clamped into [0, 1].
    var colors: EnvironmentColors {
        let color = { (token: EnvironmentToken) -> SRGBColor in
            let i = (EnvironmentToken.allCases.firstIndex(of: token) ?? 0) * 3
            return SRGBColor(red: value(i), green: value(i + 1), blue: value(i + 2))
        }
        return EnvironmentColors(
            ground: color(.ground), territory: color(.territory), groupFill: color(.groupFill),
            panel: color(.panel), panelBar: color(.panelBar), panelStroke: color(.panelStroke),
            wall: color(.wall), groupStroke: color(.groupStroke), systemGroupStroke: color(.systemGroupStroke),
            text: color(.text), secondaryText: color(.secondaryText), tertiaryText: color(.tertiaryText)
        )
    }

    private func value(_ i: Int) -> Double {
        i < values.count ? values[i] : 0
    }

    static var zero: PaletteVector { PaletteVector(values: []) }

    static func + (a: PaletteVector, b: PaletteVector) -> PaletteVector {
        combine(a, b, +)
    }

    static func - (a: PaletteVector, b: PaletteVector) -> PaletteVector {
        combine(a, b, -)
    }

    mutating func scale(by rhs: Double) {
        values = values.map { $0 * rhs }
    }

    var magnitudeSquared: Double {
        values.reduce(0) { $0 + $1 * $1 }
    }

    private static func combine(_ a: PaletteVector, _ b: PaletteVector, _ op: (Double, Double) -> Double) -> PaletteVector {
        let count = max(a.values.count, b.values.count)
        return PaletteVector(values: (0..<count).map { op($0 < a.values.count ? a.values[$0] : 0, $0 < b.values.count ? b.values[$0] : 0) })
    }
}
