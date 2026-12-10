import CoreGraphics

/// Sizes on the map, in world units. At camera scale 1 a world unit is one
/// point, so a panel is drawn at the size its web UI would be laid out for.
public enum Metrics {
    /// One app's panel.
    public static let panel = CGSize(width: 1120, height: 740)
    /// Between panels inside a group.
    public static let panelGap = CGSize(width: 160, height: 160)

    /// Around a group's panels; the top band carries the group's header.
    public static let groupInset = Inset(top: 140, side: 60, bottom: 60)
    /// Between groups in an instance's standard arrangement.
    public static let groupGap = CGSize(width: 280, height: 200)
    /// Columns per instance in the standard arrangement.
    public static let columns = 2

    /// Around an instance's groups; the line drawn there is its wall.
    public static let territoryInset = Inset(top: 260, side: 160, bottom: 160)
    /// Between one instance's territory and the next.
    public static let instanceGap: CGFloat = 900

    /// Hosts stand outside an instance's right wall, where egress leaves.
    public static let host = CGSize(width: 820, height: 150)
    public static let hostOffset: CGFloat = 420
    public static let hostGap: CGFloat = 70

    /// The operator's devices stand left of every territory, where the tunnel
    /// comes in.
    public static let device = CGSize(width: 1000, height: 220)
    public static let deviceOffset: CGFloat = 640
    public static let deviceGap: CGFloat = 120

    /// How far apart two lines leave the same panel edge, and cross one gate.
    public static let lineSpread: CGFloat = 70

    /// How far past its wall a line into an instance ends, under the
    /// 160-unit side inset.
    public static let gateArrival: CGFloat = 120
    /// Where the lines into an instance cross its IN band (`LinePlanner`):
    /// the first this far below the band's top, a device's height, so This
    /// Mac's card stays clear of the IN label.
    public static let slotFirst: CGFloat = device.height
    /// The rest a device's pitch apart, closer where the band is short.
    public static let slotPitch: CGFloat = device.height + deviceGap
    /// None nearer the band's foot than this; where they cannot all keep to
    /// that, the first rises to this far below the band's top.
    public static let slotEnd: CGFloat = 110

    // How a line that crosses a wall finds its way there (`LinePlanner`).
    // Several are tuned to the panel and inset sizes above.

    /// A line nearer a panel or a group's name than this is in its way.
    public static let lineClearance: CGFloat = 40
    /// The least height of a street, the gap between panels a line runs
    /// along; panels closer than this stand together, as one.
    public static let streetHeight: CGFloat = 100
    /// How far a line keeps off a group's border it runs along.
    public static let borderClearance: CGFloat = 60
    /// How far into a street a line runs from the side of what it passes,
    /// or along its middle when the street is narrower than twice this.
    public static let lane: CGFloat = 100
    /// The least room a bend takes along its line.
    public static let leastBend: CGFloat = 40
    /// The most room a bend takes along its line.
    public static let widestBend: CGFloat = 480
    /// A bend is meant to be at least a third as wide as it climbs (up to
    /// `widestBend`); a steeper one costs three times what it lacks.
    public static let bendSlope: CGFloat = 3
    /// A gate's band ends this far above its wall's foot.
    public static let gateFoot: CGFloat = 60
    /// Every line runs level at least this far before it crosses a wall;
    /// a device's line climbs to its crossing's height this far left of
    /// the leftmost wall.
    public static let levelRun: CGFloat = 40
    /// A line that leaves an app's top or bottom edge, because the app
    /// stands flush against what is in its way, leaves it this far in from
    /// its corner.
    public static let sideExit: CGFloat = 120
    /// How many bends ahead a line weighs a street before taking it.
    public static let lookAhead = 3
    /// What a line that can only pass over a panel costs, in panel heights.
    public static let overPanelCost: CGFloat = 4
    /// The scale at which a line keeps clear of names and a device line's
    /// label of other lines: the atlas view's. Names and labels are drawn at
    /// a fixed size on screen, so their size in world units is judged there.
    public static let labelScale: CGFloat = 0.214

    /// Dragged groups and apps land on this grid.
    public static let snap: CGFloat = 20

    public struct Inset: Sendable, Equatable {
        public var top: CGFloat
        public var side: CGFloat
        public var bottom: CGFloat
    }
}

extension CGPoint {
    /// The point on the `Metrics.snap` grid nearest to this one.
    public var snapped: CGPoint {
        CGPoint(
            x: (x / Metrics.snap).rounded() * Metrics.snap,
            y: (y / Metrics.snap).rounded() * Metrics.snap
        )
    }
}
