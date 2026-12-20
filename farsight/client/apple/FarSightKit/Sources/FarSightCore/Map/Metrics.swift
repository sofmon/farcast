import CoreGraphics

/// Sizes on the map, in world units, for one window. At camera scale 1 a
/// world unit is one point, so an app's panel is drawn exactly the size of
/// the map's viewport. Everything that has a geometry reads its sizes from
/// it (`WorldGeometry.metrics`); nothing reads a size from anywhere else.
///
/// Spacing is a share of `u`, the viewport's shorter side, so turning a
/// phone changes the panels' shape and not the spacing between them. Sizes
/// carried over from the map's first, fixed sizes, when a panel was 1120 by
/// 740, are written as so many `unit`s: that size times u / 740.
public struct MapMetrics: Sendable, Equatable {
    /// One app's panel: the viewport's size.
    public var panel: CGSize
    /// The viewport's shorter side, which the spacing is a share of.
    public var u: CGFloat
    /// One unit of the map's first, fixed sizes, in this window's world
    /// units: u / 740. A type size, a corner radius or a stroke written as
    /// so many units times the scale is that many times this, so it keeps
    /// its size against the panels.
    public var unit: CGFloat

    /// Between two cells' panels, across and down.
    public var cellGap: CGFloat
    /// From one cell's panel to the next one's, across and down.
    public var pitch: CGSize { CGSize(width: panel.width + cellGap, height: panel.height + cellGap) }

    /// Around a group's panels; the top band carries the group's header.
    public var groupInset: Inset

    /// Around an instance's groups; the line drawn there is its wall.
    public var territoryInset: Inset
    /// Between one instance's band (its wall and its hosts) and the next
    /// instance's wall.
    public var instanceGap: CGFloat

    /// Hosts stand outside an instance's right wall, where egress leaves.
    public var host: CGSize
    public var hostOffset: CGFloat
    public var hostGap: CGFloat

    /// The operator's devices stand left of every territory, where the tunnel
    /// comes in.
    public var device: CGSize
    public var deviceOffset: CGFloat
    public var deviceGap: CGFloat

    /// How far apart two lines leave the same panel edge, and cross one gate.
    public var lineSpread: CGFloat

    /// How far past its wall a line into an instance ends, inside the wall's
    /// side inset.
    public var gateArrival: CGFloat
    /// Where the lines into an instance cross its IN band (`LinePlanner`):
    /// the first this far below the band's top, a device's height, so This
    /// Mac's card stays clear of the IN label.
    public var slotFirst: CGFloat { device.height }
    /// The rest a device's pitch apart, closer where the band is short.
    public var slotPitch: CGFloat { device.height + deviceGap }
    /// None nearer the band's foot than this; where they cannot all keep to
    /// that, the first rises to this far below the band's top.
    public var slotEnd: CGFloat

    // How a line that crosses a wall finds its way there (`LinePlanner`).
    // Three are shares of u tuned to the gaps between cells and frames; the
    // rest are units.

    /// A line nearer a panel or a group's name than this is in its way.
    public var lineClearance: CGFloat
    /// The least height of a street, the gap between panels a line runs
    /// along; panels closer than this stand together, as one.
    public var streetHeight: CGFloat
    /// How far a line keeps off a group's border it runs along.
    public var borderClearance: CGFloat
    /// How near a line in the gap between two groups' frames, where it has
    /// no room for `borderClearance`, may come to either border.
    public var gapClearance: CGFloat
    /// How far into a street a line runs from the side of what it passes,
    /// or along its middle when the street is narrower than twice this.
    public var lane: CGFloat
    /// The least room a bend takes along its line.
    public var leastBend: CGFloat
    /// The most room a bend takes along its line.
    public var widestBend: CGFloat
    /// A bend is meant to be at least a third as wide as it climbs (up to
    /// `widestBend`); a steeper one costs three times what it lacks.
    public static let bendSlope: CGFloat = 3
    /// A gate's band ends this far above its wall's foot.
    public var gateFoot: CGFloat
    /// Every line runs level at least this far before it crosses a wall;
    /// a device's line climbs to its crossing's height this far left of
    /// the leftmost wall.
    public var levelRun: CGFloat
    /// A line that leaves an app's top or bottom edge, because the app
    /// stands flush against what is in its way, leaves it this far in from
    /// its corner.
    public var sideExit: CGFloat
    /// How many bends ahead a line weighs a street before taking it.
    public static let lookAhead = 3
    /// What a line that can only pass over a panel costs, in panel heights.
    public static let overPanelCost: CGFloat = 4
    /// The scale an instance is viewed at, at which a line keeps clear of
    /// names and a device line's label of other lines. Names and labels are
    /// drawn at a fixed size on screen, so their size in world units is
    /// judged there: 0.8 of the scale that fits a three-by-two-cell
    /// instance's wall in the viewport, leaving room for the HUD.
    public var labelScale: CGFloat

    /// Lines to one host arrive spread along its middle, at most this far
    /// apart from the first to the last: its height less 40 units.
    public var hostArrivals: CGFloat { host.height - 40 * unit }
    /// Lines from one device leave it spread along its middle, at most this
    /// far apart from the first to the last: its height less 60 units.
    public var deviceExits: CGFloat { device.height - 60 * unit }
    /// Two lines that cross this near an end they share are not counted as
    /// crossing: they meet there.
    public var sharedEnd: CGFloat
    /// How far right of its host an egress line's label starts (`Router`).
    public var hostLabelGap: CGFloat
    /// Two ends at least this far apart across are joined by a horizontal
    /// S, nearer ones by a bend (`Router.run`).
    public var runSwitch: CGFloat
    /// The least reach of a horizontal or vertical S's control points, a
    /// side (`Router.horizontal`, `Router.vertical`).
    public var runReach: CGFloat
    /// What a device line's label keeps clear of other lines on either side
    /// of its text, across (`Router`).
    public var labelPad: CGFloat

    public struct Inset: Sendable, Equatable {
        public var top: CGFloat
        public var side: CGFloat
        public var bottom: CGFloat

        public init(top: CGFloat, side: CGFloat, bottom: CGFloat) {
            self.top = top
            self.side = side
            self.bottom = bottom
        }
    }

    /// The map's sizes for a viewport `viewport` points in size, both sides
    /// finite and above zero: a panel that size, spacing a share of its
    /// shorter side.
    public init(viewport: CGSize) {
        let w = viewport.width, h = viewport.height
        let u = min(w, h), unit = u / 740
        panel = viewport
        self.u = u
        self.unit = unit
        cellGap = 0.26 * u
        groupInset = Inset(top: 0.14 * u, side: 0.06 * u, bottom: 0.06 * u)
        territoryInset = Inset(top: 0.34 * u, side: 0.20 * u, bottom: 0.20 * u)
        instanceGap = u
        host = CGSize(width: 820 * unit, height: 150 * unit)
        hostOffset = 420 * unit
        hostGap = 70 * unit
        device = CGSize(width: 1000 * unit, height: 220 * unit)
        deviceOffset = 640 * unit
        deviceGap = 120 * unit
        lineSpread = 70 * unit
        gateArrival = 120 * unit
        slotEnd = 110 * unit
        lineClearance = 0.025 * u
        streetHeight = 0.10 * u
        borderClearance = 0.025 * u
        gapClearance = 0.01 * u
        lane = 100 * unit
        leastBend = 40 * unit
        widestBend = 480 * unit
        gateFoot = 60 * unit
        levelRun = 40 * unit
        sideExit = 120 * unit
        // A three-by-two-cell instance's wall: three panels, two cell gaps,
        // two group sides and two wall sides across (3W + 1.04u); two
        // panels, a cell gap, a group's top and bottom and a wall's top and
        // bottom down (2H + u).
        labelScale = 0.8 * min(w / (3 * w + 1.04 * u), h / (2 * h + u))
        sharedEnd = 260 * unit
        hostLabelGap = 40 * unit
        runSwitch = 240 * unit
        runReach = 120 * unit
        labelPad = 20 * unit
    }

    /// The sizes the map uses before it knows its viewport, and wherever no
    /// size matters: a 1120 × 740 viewport, so one unit is one world unit.
    public static let reference = MapMetrics(viewport: CGSize(width: 1120, height: 740))
}

/// How much of an app the map draws, by the camera's scale: the same scales
/// on every screen, since an app's panel is the screen's size, so a page's
/// text is drawn at the same size at each level everywhere. Where the scale
/// alone would draw something too small to read, a level also needs a
/// least drawn size, in points.
public enum MapLevels {
    /// From this scale an app's panel is drawn full: its page under its
    /// title bar.
    public static let full: CGFloat = 0.4
    /// From this scale, below `full`, a still frame of the page with a name
    /// tag, where the panel is drawn at least `stillLeastWidth` wide.
    public static let still: CGFloat = 0.15
    public static let stillLeastWidth: CGFloat = 64
    /// Below `still`, a glance, where the panel is drawn at least
    /// `glanceWidth(screenWidth:)` wide and `glanceLeastHeight` tall, so its
    /// name, state and cost are not cut; a marker below that.
    public static let glanceShare: CGFloat = 0.08
    public static let glanceLeastWidth: CGFloat = 90
    public static let glanceLeastHeight: CGFloat = 84
    /// From this scale a full app may be live (`LiveBudget`), at most
    /// `liveBudget` of them.
    public static let live: CGFloat = 0.6
    public static let liveBudget = 4

    /// The least width a glance is drawn at on a screen `screenWidth`
    /// points wide: 8% of it, never under `glanceLeastWidth`.
    public static func glanceWidth(screenWidth: CGFloat) -> CGFloat {
        max(glanceLeastWidth, glanceShare * screenWidth)
    }
}
