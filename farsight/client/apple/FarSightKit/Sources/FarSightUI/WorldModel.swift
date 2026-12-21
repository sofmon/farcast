import Foundation
import Observation
import SwiftUI
import FarSightCore

/// One world on screen: the snapshot, where the operator has put things, and
/// where the camera looks. Views read it; gestures and the HUD change it.
///
/// Each window owns one. A live world changes under it as reads land
/// (`update(world:)`); the model's identity never changes for one screen.
@Observable
public final class WorldModel {
    public private(set) var world: World
    public private(set) var index: WorldIndex
    public private(set) var arrangement: Arrangement
    public private(set) var geometry: WorldGeometry
    public private(set) var routes: [String: Route]
    /// The map's sizes: the arrangement is completed, the geometry laid out
    /// and the views draw with them.
    public private(set) var metrics: MapMetrics
    /// What stands under each app's panel, for its marker's name
    /// (`MarkerNamePlace.Room`), worked out with the geometry and the
    /// routes.
    private(set) var nameRooms: [String: MarkerNamePlace.Room] = [:]

    // Derived once per snapshot, so no frame recomputes them.
    private(set) var hostTones: [String: HostTone] = [:]
    /// Apps and groups in a stable order, for drawing.
    private(set) var appOrder: [Application] = []
    private(set) var groupOrder: [AppGroup] = []
    /// Most urgent first, then in the snapshot's order.
    private(set) var alerts: [WorldAlert] = []
    /// The alert each app shows: its most urgent.
    private(set) var alertByApp: [String: WorldAlert] = [:]
    /// The alert each instance's label shows: its most urgent.
    private(set) var alertByInstance: [String: WorldAlert] = [:]
    /// The alert each device's card shows: its most urgent.
    private(set) var alertByDevice: [String: WorldAlert] = [:]
    /// Instances the operator has a tunnel into.
    private(set) var tunnelled: Set<String> = []
    /// Each instance's FarCast button as values (`SystemGlance`): its dots,
    /// its ranked signals, and what each of its cards lifts.
    private(set) var glances: [String: SystemGlance] = [:]

    /// Where the camera rests — or will rest, once a flight lands. Only
    /// `place(_:)` sets it, always inside `reach`: the world's bounds, and
    /// the open FarCast sheet's frame.
    public private(set) var camera = Camera(center: .zero, scale: 0.05)
    /// The instance the camera is over, or nearest to: while FarCast's
    /// menu is open and the camera's centre is on its sheet, the sheet's,
    /// so F over a sheet hanging over the next instance closes it. Stored,
    /// and changed only when that changes, so the HUD does not redraw on
    /// every frame of a pan.
    private(set) var currentInstanceID: String?
    private(set) var flight: Flight?
    public private(set) var viewport: CGSize = .zero
    /// What the HUD covers, so fitting a view keeps clear of it.
    private(set) var hudInsets = WorldModel.regularInsets

    /// The app the operator is looking at: its connections are lifted, every
    /// other line dims, unless FarCast's menu is open (`liftedLines`).
    /// `focus(on:)` never focuses one of FarCast's components. A change of
    /// it notes whether an app fills the screen (`appFillsScreen`): a tap on
    /// bare map clears it without moving the camera.
    public var focus: String? {
        didSet { noteFullScreen() }
    }
    public var filter: ConnectionFilter = .all
    /// Whether ⌘K's palette is up. Closing it, however it closes, clears
    /// `paletteShowsAlerts`.
    var isPalettePresented = false {
        didSet { if !isPalettePresented, paletteShowsAlerts { paletteShowsAlerts = false } }
    }
    /// Whether the palette up was opened from the alerts' pill
    /// (`openJump(alerts:)`): its list with nothing typed starts with the
    /// alerts.
    private(set) var paletteShowsAlerts = false

    /// FarCast's menu on the map (the spec's §14.7): whose sheet of cards
    /// is open, at which card, and whether an alert targeted it. One is
    /// open at a time; nil when none is.
    public private(set) var farcastSurface: FarCastOpen?
    /// The open sheet, laid out over its instance in world units. Nothing
    /// else on the map knows it is there: the geometry and the routes are
    /// the same with it open or closed.
    public private(set) var farcastSheet: FarCastSheet?
    /// What the open sheet's cards say, without colour, worked out when it
    /// is laid out.
    private(set) var farcastCards: [SystemRole: FarCastCardText] = [:]
    /// The card a pointer is over, as FarCast's sheet layer reads it from
    /// where the pointer and the cards are (`hover(_:)`,
    /// `FarCastSheetLayer.hovered`). Cleared when its card is no longer on
    /// the sheet, and with the sheet.
    var hoveredCard: SystemRole?
    /// Where the pointer is during a drag that pans the map, in the map's
    /// points (`MapSpace`); nil when no such drag is going on. FarCast's
    /// sheet layer follows it, since a drag carries the pointer with the
    /// map and may get no hover on its way.
    var panPointer: CGPoint?
    /// Counts each time a card is targeted, by an alert, ⌘K, the button's
    /// menu or a tap (`openFarCast`, `frameCard`), so VoiceOver's focus is
    /// moved to it (`FarCastSheetLayer`; not yet checked with VoiceOver
    /// running) though its role is the one targeted before: on another
    /// instance's sheet, or the same card again. Opening the sheet by its
    /// button targets nothing, and leaves it as it is.
    private(set) var farcastFocusRequests = 0
    /// What a FarCast card's height is measured at: its width, the map's
    /// panel width, and the device's side safe areas, which pad its title
    /// bar and page (`FarCastCardPage.padding(sides:)`).
    struct CardMeasure: Hashable {
        var width: CGFloat
        var leading: CGFloat
        var trailing: CGFloat
    }
    /// Measures a card's height at a measure: its whole content's, title bar
    /// and page, in layout points at one to one (`FarCastCard.height`), which
    /// is its height in world units. Nil measures it as the card is drawn;
    /// tests set it, so their numbers are their own.
    @ObservationIgnored var measureCard: ((Application, CardMeasure) -> CGFloat)?
    /// The open sheet's cards' heights, by app id, then by measure: each
    /// measured once at a measure while the sheet is open, and again for
    /// each new world.
    @ObservationIgnored private var cardHeights: [String: [CardMeasure: CGFloat]] = [:]
    /// The measure of the height each card last had on the sheet, measured
    /// then or before, by app id: where a card has no height at the current
    /// measure, the sheet takes its height there (`placeSheet`), so during a
    /// live resize the cards keep the heights they were last drawn with.
    @ObservationIgnored private var lastCardMeasure: [String: CardMeasure] = [:]
    /// The device's side safe areas, its leading and trailing alone, that a
    /// FarCast card's title bar and page are padded by (`safeArea`), so on a
    /// phone on its side no text lies under the Dynamic Island. Changed only
    /// where a side changes.
    private(set) var cardSides = EdgeInsets()
    /// Whether Reduce Motion is on: the open FarCast sheet then hangs from
    /// its button but does not move at its depth (`farcastShift`), as the
    /// wallpaper does not move. The map's viewport sets it from the
    /// setting it is given (`WorldViewport`), so the cameras that frame a
    /// card or the sheet and the sheet as drawn agree. Off until then.
    var reduceMotion = false
    /// Each instance's header row as the open sheet's layer last drew it
    /// (`FarCastSheetLayer.rows`), in the viewport's points: where the open
    /// sheet's tail reaches its button, for what a zoom keeps under the
    /// pointer (`farcastSheetPoint`). Not observed: nothing redraws when
    /// it changes.
    @ObservationIgnored var headerRows: [String: FarCastSheetLayer.HeaderRow] = [:]

    /// Where the HUD's pieces are, in global coordinates, so a scroll over one
    /// is left to it (but `scrollThroughRegions`), and a camera that lands an
    /// instance's header row in view keeps it under the top ones
    /// (`topHUDFoot`). Not observed: nothing redraws when they move, but the
    /// header row (`headerRowHUD`).
    @ObservationIgnored var hudRegions: [String: CGRect] = [:] {
        didSet {
            // An alerts' frame set here and not reported (`report`), as
            // tests set one, is the current layout's.
            if !reporting, hudRegions["alerts"] != oldValue["alerts"] {
                alertsLayout = hudRegions["alerts"] == nil ? nil : hudLayout
            }
            noteHeaderRowHUD()
            notePageInsets()
            noteStrip()
        }
    }
    /// The views that report each `hudRegions` name (`HUDRegion`), by the
    /// token each holds, with the frame each last reported, in the order of
    /// their last reports: the last reported most recently.
    @ObservationIgnored private var regionReports: [String: [(token: UUID, frame: CGRect)]] = [:]
    /// The layout each view reporting the alerts laid them out in, by its
    /// token.
    @ObservationIgnored private var alertsReports: [UUID: HUDLayout] = [:]
    /// The layout the alerts' frame in `hudRegions` was laid out in; nil
    /// where none is recorded. A layout change leaves the last layout's
    /// frame recorded until the new layout's HUD reports its own, so the
    /// page insets take the alerts' row only from the layout it was laid
    /// out in (`notePageInsets`).
    @ObservationIgnored private var alertsLayout: HUDLayout?
    /// Whether `report` is setting `hudRegions`.
    @ObservationIgnored private var reporting = false

    /// Records that the view holding `token` reports `frame` under `name`
    /// in `hudRegions`, or, with nil, that it has gone; the alerts' views
    /// say the layout they are laid out in, `layout` (the current one where
    /// nil). Several views report under one name, one at a time, and one
    /// that comes can report, even the very frame, before the one it
    /// replaces goes: on a resize across the alerts' switch from titles to
    /// icons, the titles' row reports the icons' frame, then the icons' row
    /// does, then the titles' row goes. So a view that goes clears the name
    /// only where no other view still reports under it, and otherwise
    /// leaves it the frame reported most recently of those that remain.
    /// While the settle window is open (`settling`), a report of a piece
    /// along the top or the foot frames a resting level again
    /// (`reframeResting`), a flight sent on to it.
    func report(_ name: String, token: UUID, frame: CGRect?, layout: HUDLayout? = nil) {
        var reports = regionReports[name] ?? []
        reports.removeAll { $0.token == token }
        if let frame { reports.append((token, frame)) }
        regionReports[name] = reports.isEmpty ? nil : reports
        let shown = reports.last
        if name == "alerts" {
            alertsReports[token] = frame == nil ? nil : layout ?? hudLayout
            alertsLayout = shown.flatMap { alertsReports[$0.token] }
        }
        reporting = true
        hudRegions[name] = shown?.frame
        reporting = false
        // Inside the settle window a piece along the top or the foot frames
        // a resting level again: a card's and the sheet's cameras keep clear
        // of them (`cardView`, `sheetView`). Outside it nothing moves, so an
        // alert coming or going never moves a framed card.
        if Self.topRegions.contains(name) || Self.bottomRegions.contains(name), settling {
            reframeResting(endingFlight: false)
        }
    }

    /// How long the settle window stays open (`report`): after a new
    /// viewport, HUD layout or safe area, and as the bottom widgets open
    /// again when a flight by name takes the camera off an app filling the
    /// screen (`fly(to:)`), the HUD's pieces report where they now are a
    /// layout pass or more later, and in any order.
    static let settleWindow: Duration = .milliseconds(500)

    /// When the settle window last opened, by `now`; nil once a pan, a
    /// pinch, a drag or a flight by name (`fly(to:)`, `show(_:)`) closed it,
    /// though a flight by name off an app filling the screen opens it again
    /// once its goal is placed.
    @ObservationIgnored private var settleStart: ContinuousClock.Instant?

    /// Opens the settle window from now.
    private func openSettleWindow() {
        settleStart = now()
    }

    /// Whether the settle window is open: opened less than `settleWindow`
    /// ago and not closed since. A time read before it opened holds it
    /// shut, so no clock can keep it open.
    private var settling: Bool {
        guard let start = settleStart else { return false }
        let since = start.duration(to: now())
        return since >= .zero && since < Self.settleWindow
    }

    /// Where the map's viewport is, in global coordinates.
    @ObservationIgnored var viewportFrame: CGRect = .zero {
        didSet {
            noteHeaderRowHUD()
            notePageInsets()
        }
    }

    /// The HUD's pieces an instance's header row stops short of
    /// (`TerritoryLabel.visible`), in the viewport's coordinates: World and
    /// Jump, Refresh, and a listing problem. Observed, and changed only when
    /// one of them appears, moves or goes, or the viewport moves, so the map
    /// redraws then, though its camera rests, and on no frame of a pan.
    private(set) var headerRowHUD: [CGRect] = []

    /// The `hudRegions` names `headerRowHUD` holds.
    static let headerRowRegions = ["top buttons", "refresh", "listing problem"]

    /// Stores `headerRowHUD` from `hudRegions`, when it changed.
    private func noteHeaderRowHUD() {
        let regions = Self.headerRowRegions.compactMap { hudRegions[$0] }
            .map { $0.offsetBy(dx: -viewportFrame.minX, dy: -viewportFrame.minY) }
        if regions != headerRowHUD { headerRowHUD = regions }
    }

    /// The `hudRegions` names of the HUD's pieces along the top of the
    /// screen: the instances, the alerts, World and Jump, Refresh, a listing
    /// problem, and the illustrative label.
    static let topRegions = ["instances", "alerts", "top buttons", "refresh", "listing problem", "illustrative"]

    /// The `hudRegions` names of the HUD's pieces a scroll over is still the
    /// map's: the illustrative label, which takes no pointer
    /// (`IllustrativeLabel`).
    static let scrollThroughRegions: Set<String> = ["illustrative"]

    /// The top HUD's foot, in the viewport's points: the lowest foot of its
    /// pieces along the top (`topRegions`), and never above the free area's
    /// top. The free area's top is not the HUD's foot: on the Mac and the
    /// iPhone the alerts' row, and on the Mac the illustrative label, stand
    /// below it. With no piece recorded, as where no HUD is laid out, the
    /// free area's top.
    var topHUDFoot: CGFloat {
        Self.topRegions.compactMap { hudRegions[$0] }
            .reduce(bounds.free.minY) { foot, region in max(foot, region.maxY - viewportFrame.minY) }
    }

    /// How far under the top HUD's foot a camera that lands an instance's
    /// header row in view puts the row's top, in points (`clearOfTheHUD`).
    static let hudClearance: CGFloat = 12

    /// How far under the top HUD's foot a framed card's top is drawn, in
    /// points (`cardView`).
    static let cardClearance: CGFloat = 8

    /// How far the measured free area (`hudFree`) keeps from the HUD's
    /// pieces and the safe area's sides, in points.
    static let hudFreeMargin: CGFloat = 8

    /// The part of the viewport the HUD leaves free, as measured from its
    /// pieces: from `hudFreeMargin` under the top HUD's foot (`topHUDFoot`)
    /// to as far over the bottom HUD's top (`bottomHUDTop`); across, as far
    /// in from the safe area's sides, and never past the free area the HUD's
    /// insets leave (`CameraBounds.free`). At least a point each way. The
    /// sheet's camera fits and centres in it (`sheetView`).
    var hudFree: CGRect {
        let free = bounds.free
        let left = max(free.minX, safeArea.leading + Self.hudFreeMargin)
        let right = max(viewport.width - free.maxX, safeArea.trailing + Self.hudFreeMargin)
        let top = topHUDFoot + Self.hudFreeMargin
        let bottom = bottomHUDTop - Self.hudFreeMargin
        return CGRect(x: left, y: top, width: max(viewport.width - left - right, 1), height: max(bottom - top, 1))
    }

    /// The `hudRegions` names of the HUD's pieces along the foot of the
    /// screen: the Connections legend, the minimap and the app strip.
    static let bottomRegions = ["legend", "minimap", "app strip"]

    /// The bottom HUD's top, in the viewport's points: the highest top of
    /// its pieces along the foot of the screen (`bottomRegions`), and never
    /// below the free area's foot. With no piece recorded, as in a layout
    /// with nothing at the foot, the viewport's foot less the safe area's
    /// bottom.
    var bottomHUDTop: CGFloat {
        let tops = Self.bottomRegions.compactMap { hudRegions[$0] }.map { $0.minY - viewportFrame.minY }
        guard let highest = tops.min() else { return viewport.height - safeArea.bottom }
        return min(highest, bounds.free.maxY)
    }

    /// The `hudRegions` names of the HUD's top bar: the instances, and
    /// World and Jump. The alerts' row stands under it (`HUD`), and in the
    /// short layout the alerts are in it.
    static let topBarRegions = ["instances", "top buttons"]

    /// The HUD's spacing between its top bar and the alerts' row, in points
    /// (`HUD`'s stack).
    static let alertsSpacing: CGFloat = 10

    /// How tall the alerts are laid out in `layout`, in points, as
    /// measured: their pill, on an iPhone 17 Pro upright 33⅓ (138⅓ to
    /// 171⅔ points; its count's line is a third of a point taller than the
    /// icons' row it replaced) and on its side 33, its icons alone in the
    /// top bar (10⅔ to 43⅔), which the Mac's tests of those layouts take
    /// too; in the regular layout their row, 29 on the Mac (82 to 111
    /// points) and 33⅓ on an iPad (84⅓ to 117⅔ on an 11-inch one, upright
    /// or on its side; its row of icons, on an iPad mini, is 33).
    static func alertsRowHeight(_ layout: HUDLayout) -> CGFloat {
        switch layout {
        case .compact: 33 + 1.0 / 3
        case .short: 33
        case .regular:
            #if os(macOS)
            29
            #else
            33 + 1.0 / 3
            #endif
        }
    }

    /// How the HUD is laid out (`layoutChanged`): regular on an iPad and
    /// the Mac, which keeps it; compact on a phone upright and in a narrow
    /// split; short on a phone on its side.
    private(set) var hudLayout: HUDLayout = .regular

    /// What each app's page is told the HUD covers, in layout points, which
    /// are points at one to one: its top and bottom from the HUD's bands,
    /// its sides the device's safe area (`notePageInsets`). The same for
    /// every app, and held steady in a layout: an alert coming or going, or
    /// the bottom widgets folding or opening, lays no page out again, so no
    /// page can tell when the operator makes an app fill the screen.
    /// Changed only where a side moves by more than half a point.
    private(set) var pageInsets = EdgeInsets()

    /// The device's safe area around the HUD, as the screen reports it
    /// (`WorldScreen`): the page insets' sides, where no piece of the HUD
    /// is recorded their top, and in the short layout their bottom. A
    /// change notes the page insets, measures the open sheet's cards again
    /// at new sides, frames a resting level again, since the sheet's camera
    /// keeps clear of the safe area (`hudFree`), and opens the settle
    /// window (`report`).
    @ObservationIgnored var safeArea = EdgeInsets() {
        didSet {
            guard safeArea != oldValue else { return }
            notePageInsets()
            let sides = EdgeInsets(top: 0, leading: safeArea.leading, bottom: 0, trailing: safeArea.trailing)
            if sides != cardSides {
                cardSides = sides
                // The open sheet's cards, padded by the new sides, measured
                // again where they were not at these sides before.
                if farcastSurface != nil {
                    measureCards()
                    placeSheet()
                }
            }
            reframeResting(endingFlight: false)
            openSettleWindow()
        }
    }

    /// The tallest alerts recorded in each layout, from frames laid out in
    /// that layout (`notePageInsets`).
    @ObservationIgnored private var tallestAlerts: [HUDLayout: CGFloat] = [:]

    /// Stores `pageInsets` from where the HUD's pieces are, in the
    /// viewport's points, where a side moved by more than half a point:
    /// - the top: the alerts are reserved, as the larger of their measured
    ///   height in this layout (`alertsRowHeight`) and the tallest alerts
    ///   recorded in it, from frames laid out in it alone (a layout change
    ///   leaves the last layout's frame recorded for a moment); in the
    ///   compact and regular layouts under the top bar's foot
    ///   (`topBarRegions`; the safe area's top where neither is recorded),
    ///   with the HUD's spacing; in the short layout, whose alerts are in
    ///   the top bar, from the bar's top, the highest top of the instances
    ///   and World and Jump, never of the alerts, so alerts taller than
    ///   those do not move it. Never above the foot of the top
    ///   bar, of the alerts themselves where laid out in this layout, or of
    ///   another piece along the top (Refresh, a listing problem, the
    ///   illustrative label), which stand where they stand whatever the
    ///   alerts. So larger text raises the reserve once, and in no layout
    ///   does an alert coming or going move it. Then 8 points more, rounded
    ///   up to a whole point;
    /// - the bottom: in the compact and regular layouts the HUD's floor,
    ///   from the free area's foot (`CameraBounds.free`, the HUD's insets)
    ///   to the viewport's foot, never the bottom widgets' measured tops,
    ///   so their folding and opening (`widgetExpanded`) moves nothing on a
    ///   page (the operator's decision of 2026-12-21): 158 points in the
    ///   regular layout, where the open legend stands 67 points over it in
    ///   a 1440 × 900 Mac window, and 152 in the compact one, the minimap's
    ///   top on an iPhone 17 Pro upright; in the short layout, which has
    ///   nothing at the foot, from the bottom HUD's top (`bottomHUDTop`),
    ///   the safe area's bottom; either 8 points more, rounded up;
    /// - the sides: the safe area's.
    /// Nothing is stored before the viewport has a size.
    private func notePageInsets() {
        guard viewport.width > 0, viewport.height > 0 else { return }
        let feet = { (names: [String]) in
            names.compactMap { self.hudRegions[$0] }.map { $0.maxY - self.viewportFrame.minY }
        }
        // The alerts, where laid out in this layout.
        let alerts = alertsLayout == hudLayout ? hudRegions["alerts"] : nil
        if let alerts {
            tallestAlerts[hudLayout] = max(tallestAlerts[hudLayout] ?? 0, alerts.height)
        }
        let reserve = max(Self.alertsRowHeight(hudLayout), tallestAlerts[hudLayout] ?? 0)
        let bar = feet(Self.topBarRegions).max() ?? safeArea.top
        let others = feet(Self.topRegions.filter { $0 != "alerts" && !Self.topBarRegions.contains($0) })
            + [alerts.map { $0.maxY - viewportFrame.minY }].compactMap { $0 }
        let reserved: CGFloat
        switch hudLayout {
        case .short:
            // The top bar's top: the highest top of the instances and World
            // and Jump, never the alerts', which stand centred in the bar
            // and, where taller than its other pieces, start above them. So
            // the bar's top is the same whether the alerts are in it or not.
            let tops = Self.topBarRegions.compactMap { hudRegions[$0] }.map { $0.minY - viewportFrame.minY }
            reserved = (tops.min() ?? safeArea.top) + reserve
        case .compact, .regular:
            reserved = bar + reserve + Self.alertsSpacing
        }
        let top = max(reserved, bar, others.max() ?? 0)
        let floor: CGFloat = switch hudLayout {
        case .short: bottomHUDTop
        case .compact, .regular: bounds.free.maxY
        }
        // A millionth over a whole point, left by converting the regions,
        // rounds down to it.
        let whole = { (value: CGFloat) in (value - 1e-6).rounded(.up) }
        let insets = EdgeInsets(
            top: whole(top + 8),
            leading: safeArea.leading,
            bottom: whole(viewport.height - floor + 8),
            trailing: safeArea.trailing
        )
        let old = pageInsets
        if abs(insets.top - old.top) > 0.5 || abs(insets.leading - old.leading) > 0.5
            || abs(insets.bottom - old.bottom) > 0.5 || abs(insets.trailing - old.trailing) > 0.5 {
            pageInsets = insets
        }
    }

    /// Where this world's source keeps its arrangement: one store per
    /// source, so a live instance named like a fixture instance never
    /// inherits the fixture's places.
    @ObservationIgnored private var store: ArrangementStore?
    /// Counts every change to the camera. A gesture's anchor records the
    /// count after its own change; finding it moved on means something else
    /// moved the camera meanwhile — a flight, a scroll, the minimap — and the
    /// anchor is stale.
    @ObservationIgnored private var cameraEpoch = 0
    /// A pan's starting camera and the drag's translation when it started.
    @ObservationIgnored private var panAnchor: (camera: Camera, base: CGSize, epoch: Int)?
    /// A pinch's starting camera, where it is (in the viewport's points),
    /// and, where it began over FarCast's drawn sheet, the sheet's own point
    /// there (`farcastSheetPoint`), which it keeps under the fingers.
    @ObservationIgnored private var zoomAnchor: (camera: Camera, point: CGPoint, sheet: CGPoint?, epoch: Int)?
    /// A pan that a pinch or a flight cut into: until it ends, its events wait
    /// for the flight to land, then re-anchor where the camera is, without a
    /// jump.
    @ObservationIgnored private var panInterrupted = false
    /// A pinch that a flight cut into: its events are ignored until it ends.
    @ObservationIgnored private var pinchInterrupted = false
    /// The drag that is moving a group or an app: what, from which cell (a
    /// group's origin, an app's offset), where on it the pointer took hold
    /// (in world units, from the top-left of its cell's panel), and whether
    /// the world had a conflict before it began, so a drop is refused only
    /// for one it causes.
    @ObservationIgnored private var activeMove: (item: Movable, start: Arrangement.Cell, grab: CGSize, hadConflicts: Bool)?
    @ObservationIgnored private var flights = 0
    /// The level the camera was last sent to by name (`fly(to:)`, `show(_:)`)
    /// and where that left it. While the camera is still there, Esc counts
    /// it as at that level, though the level's own view has moved since.
    @ObservationIgnored private var sent: (level: Target, camera: Camera)?
    @ObservationIgnored private var hasFramed = false
    /// The alert last opened, by id, so a reordering does not move Space
    /// on to the wrong one.
    @ObservationIgnored private var alertCursor: String?

    static let regularInsets = ViewportInsets(top: 84, leading: 24, bottom: 150, trailing: 24)
    /// The compact HUD's insets: at the foot, the legend and the minimap,
    /// with no app strip; 144 is the minimap's top on an iPhone 17 Pro
    /// upright, 730, from its foot, 874.
    static let compactInsets = ViewportInsets(top: 64, leading: 8, bottom: 144, trailing: 8)

    struct Flight: Equatable {
        let id: Int
        let path: CameraFlight
        /// When it began, on the wall clock, which the map's timeline draws
        /// it by (`camera(at:)`), and by `now` (`drawnCamera()`).
        let start: Date
        let begun: ContinuousClock.Instant
    }

    public enum Target: Hashable, Sendable {
        case world
        case instance(String)
        case group(String)
        case app(String)
        case device(String)
        /// A FarCast component's card on its instance's open sheet, by the
        /// component's app id.
        case card(String)
        /// An instance's open FarCast sheet, with the header row over it.
        case farcast(String)
    }

    /// Which FarCast menu is open, and at which card.
    public struct FarCastOpen: Equatable, Sendable {
        public let instance: String
        /// The card it was opened at, or a tap framed; nil for none.
        public var target: SystemRole?
        /// Whether an alert targeted the card, which then carries the
        /// alert's ring.
        public var viaAlert: Bool
    }

    /// What the operator can drag on the map.
    enum Movable: Hashable, Sendable {
        case group(String)
        case app(String)
    }

    /// `store` gives the defaults the arrangement is kept in; the key is
    /// the world's source's, whatever source the store was made for.
    public init(world: World, store: ArrangementStore? = nil) {
        let store = store?.for(world.source)
        let index = WorldIndex(world)
        let metrics = MapMetrics.reference
        let standard = Arrangement.standard(for: world)
        let arrangement = store?.load()?.completed(for: world, from: standard) ?? standard
        let geometry = WorldGeometry(world: world, index: index, arrangement: arrangement, metrics: metrics)
        self.metrics = metrics
        self.world = world
        self.index = index
        self.arrangement = arrangement
        self.geometry = geometry
        self.routes = Router.routes(world: world, index: index, geometry: geometry)
        self.store = store
        nameRooms = MarkerNamePlace.rooms(geometry: geometry, routes: routes)
        derive()
    }

    /// A new snapshot of the world, validated by whoever read it: a live
    /// world changes as each instance's read lands.
    ///
    /// What the operator arranged stays where it is, and what is new is
    /// placed around it. When the source changes, the arrangement is the new
    /// source's own, never the old one's completed into it. Focus on an app
    /// that is gone, or on one of FarCast's components, is dropped, and a
    /// drag on something that is gone is put back. An open FarCast menu is
    /// measured and laid out again, keeping its target by role, or closed
    /// if its instance is gone. The camera stays, except that the first
    /// world with anything in it is framed, a change of source flies to the
    /// whole world, and a camera the new world's bounds leave outside is
    /// brought inside; while something is being dragged, only once it is
    /// dropped.
    public func update(world new: World) {
        let sourceChanged = new.source != world.source
        let newIndex = WorldIndex(new)
        if let active = activeMove {
            let gone = switch active.item {
            case .group(let id): newIndex.groups[id] == nil
            case .app(let id): newIndex.apps[id] == nil
            }
            // Back where it started, unsaved: on a change of source its
            // start belongs to the other source's layout.
            if gone || sourceChanged {
                activeMove = nil
                settleOwesTheCamera = false
                if !sourceChanged { set(active.item, active.start) }
            }
        }
        let standard = Arrangement.standard(for: new)
        if sourceChanged {
            store = store?.for(new.source)
            arrangement = store?.load()?.completed(for: new, from: standard) ?? standard
        } else {
            arrangement = arrangement.completed(for: new, from: standard)
        }
        world = new
        index = newIndex
        chipSizes = [:]
        if let focus, index.apps[focus] == nil || index.apps[focus]?.system != nil { self.focus = nil }
        rebuild()
        derive()
        if let surface = farcastSurface {
            if index.instances[surface.instance] == nil {
                closeFarCast()
            } else {
                forgetCardHeights()
                writeCards()
                if let hovered = hoveredCard, farcastCards[hovered] == nil { hoveredCard = nil }
            }
        }
        if !hasFramed, fitted(.world) != nil {
            hasFramed = true
            show(.world)
        } else if sourceChanged {
            fly(to: .world)
        } else if activeMove == nil {
            keepInBounds()
        }
    }

    private func derive() {
        appOrder = index.apps.values.sorted { $0.id < $1.id }
        groupOrder = index.groups.values.sorted { $0.id < $1.id }
        alerts = world.alerts.enumerated()
            .sorted { ($1.element.severity, $0.offset) < ($0.element.severity, $1.offset) }
            .map(\.element)
        alertByApp = [:]
        alertByInstance = [:]
        alertByDevice = [:]
        for alert in alerts {
            switch alert.subject {
            case .app(let id): if alertByApp[id] == nil { alertByApp[id] = alert }
            case .instance(let id): if alertByInstance[id] == nil { alertByInstance[id] = alert }
            case .device(let id): if alertByDevice[id] == nil { alertByDevice[id] = alert }
            }
        }
        glances = [:]
        for instance in world.instances {
            glances[instance.id] = SystemGlance(instanceID: instance.id, world: world, index: index)
        }
        tunnelled = Set(world.connections.filter { line in
            guard line.kind == .tunnel, line.evidence == .observed, !line.isStale,
                  case .device(let id) = line.from, index.devices[id]?.role == .operator else { return false }
            return true
        }.compactMap { index.instanceID(of: $0) })
        hostTones = [:]
        for host in world.hosts {
            let lines = world.connections.filter { $0.to == .host(host.id) }
            hostTones[host.id] =
                if lines.isEmpty { .unconnected }
                else if lines.contains(where: { $0.evidence == .observed }) { .used }
                else if lines.contains(where: { $0.evidence == .denied }) { .refused }
                else if lines.allSatisfy({ $0.evidence == .planned }) { .planned }
                else { .declared }
        }
    }

    // MARK: - The camera

    /// The camera's limits from the world alone: its zoom-out and pan
    /// limits, from the world's bounds, the viewport and the HUD. While
    /// FarCast's menu is open, the camera may go as far as `reach`.
    var bounds: CameraBounds {
        CameraBounds(world: geometry.bounds, viewport: viewport, insets: hudInsets)
    }

    /// How far the camera may go now: `bounds`, joined, while FarCast's
    /// menu is open, with its sheet's frame, so a card hanging past the
    /// world's foot can be framed and panned to (the spec's §14.7). The
    /// wallpaper's parallax and depth, Esc's levels and the whole world's
    /// fit keep `bounds`, so opening the menu moves none of them.
    var reach: CameraBounds {
        guard let sheet = farcastSheet else { return bounds }
        return CameraBounds(world: geometry.bounds.union(sheet.frame), viewport: viewport, insets: hudInsets)
    }

    /// How the wallpaper moves at `camera` (`WallpaperLayers`): its parallax
    /// and its depth, from `bounds`, never `reach`, so FarCast's menu
    /// opening or closing moves neither.
    func wallpaperMotion(at camera: Camera) -> (parallax: CGVector, depth: CGFloat) {
        let bounds = bounds
        return (bounds.parallax(for: camera), bounds.depth(for: camera))
    }

    /// Sets where the camera rests, brought inside `reach`: a pan or a
    /// scroll past a limit stops at it. It notes the instance the camera is
    /// over and whether an app fills the screen (`appFillsScreen`).
    private func place(_ camera: Camera) {
        let camera = reach.clamped(camera)
        self.camera = camera
        cameraEpoch += 1
        noteCurrentInstance()
        noteFullScreen()
    }

    /// Stores the instance the camera is over (`currentInstanceID`).
    private func noteCurrentInstance() {
        let centre = camera.center
        let current = farcastSheet.flatMap { $0.frame.contains(centre) ? $0.instance : nil }
            ?? geometry.instance(nearest: centre)
        if current != currentInstanceID { currentInstanceID = current }
    }

    /// Brings the camera back inside `reach` after it changed under it: a
    /// new HUD where no level rests, a new world or arrangement, FarCast's
    /// menu closing. A camera already inside is left alone, so nothing moves
    /// and no gesture is cut into. A flight under way is sent on, in its own
    /// style, from where it has got to, to its goal brought inside, so it
    /// still lands where the camera rests. Otherwise the camera is put
    /// there at once, or, when `gliding`, glides there.
    private func keepInBounds(gliding: Bool = false) {
        let inside = reach.clamped(camera)
        guard inside != camera else { return }
        if let flight {
            fly(to: inside, style: flight.path.style)
        } else if gliding {
            fly(to: inside, style: .glide)
        } else {
            place(inside)
        }
    }

    /// The camera at `date`: during a flight, wherever the flight has got to.
    func camera(at date: Date) -> Camera {
        guard let flight else { return camera }
        guard flight.path.duration > 0 else { return flight.path.to }
        return flight.path.camera(at: date.timeIntervalSince(flight.start) / flight.path.duration)
    }

    /// The camera as it is drawn now, by `now`: during a flight, wherever
    /// the flight has got to since it began; otherwise where it rests.
    func drawnCamera() -> Camera {
        guard let flight else { return camera }
        guard flight.path.duration > 0 else { return flight.path.to }
        let elapsed = flight.begun.duration(to: now()).components
        let seconds = Double(elapsed.seconds) + Double(elapsed.attoseconds) / 1e18
        return flight.path.camera(at: seconds / flight.path.duration)
    }

    /// The viewport's size, whenever it changes. A drag under way is put
    /// back where it started, unsaved, since its grab was taken at the old
    /// size. The map is laid out for the new size at once
    /// (`MapMetrics(viewport:)`, `layOut(for:)`), so every app's panel is
    /// the viewport's size and nothing is drawn from the old sizes. Laying
    /// it out leaves the camera where it is, not kept inside the new limits
    /// as other changes keep it (`keepInBounds`): a camera resting at a
    /// level is judged against where it was sent, which a limit would move
    /// it from, and an anchored camera is brought inside below. The open
    /// sheet's cards are drawn at the new width with the heights they last
    /// had, and measured at the end of this main-actor turn where the size
    /// had been quiet for `cardSettleDelay`, otherwise, during a live
    /// resize, once the size has been quiet that long (`settleCards`).
    /// Then the camera: the first time, it frames the whole world and rests
    /// there, as if sent to it; after that, a camera resting at a level
    /// (`restingLevel()`) frames that level again at the new size, and any
    /// other keeps the world point under the viewport's centre, as the
    /// camera is drawn (`drawnCamera()`), where it lies in what it lay in
    /// (`mapAnchor(at:)`), at the scale it is drawn at, brought inside
    /// `reach`: a glide's or a zoom step's goal is not on screen yet.
    /// Either way a flight under way ends, the camera is put there at once,
    /// and a pan or a pinch under way takes hold again where it is. Then
    /// the settle window opens (`report`). Whether an app fills the screen
    /// is noted once, at the end (`noteFullScreen(after:)`): an app that
    /// filled the screen fills it again at the new size, though the map is
    /// laid out for that size before the camera frames the app there.
    public func viewportChanged(to size: CGSize) {
        guard size.width > 0, size.height > 0, size != viewport else { return }
        noteFullScreen {
            // First, so an anchor on the dragged item is taken where it
            // started.
            cancelMove()
            // Before the size changes: the sheet is drawn by it, and the map
            // by the old sizes; and the camera as it is drawn, mid-flight
            // included.
            let drawn = drawnCamera()
            let anchor = mapAnchor(at: drawn.center, seenFrom: drawn)
            viewport = size
            flight = nil
            // The camera stays where it is until it is framed or anchored
            // below: where it rests is judged against where it was sent.
            layOut(for: MapMetrics(viewport: size))
            noteViewportCards()
            if !hasFramed, let whole = fitted(.world) {
                hasFramed = true
                place(whole)
                sent = (.world, camera)
            } else if !reframeResting(endingFlight: true) {
                place(camera(anchoredAt: anchor, scale: drawn.scale))
            }
            notePageInsets()
            openSettleWindow()
        }
    }

    /// How long the viewport's size must have been quiet for a change of
    /// it to measure the open sheet's cards at once (`viewportChanged`),
    /// and how long after the last of a run of quicker changes they are
    /// measured (`settleCards`). Measuring a card lays it out in a hosting
    /// controller, a few milliseconds a card, too slow for every frame of a
    /// live resize; a rotation, a split view's change and a resize's first
    /// frame come after a quiet size.
    static let cardSettleDelay: Duration = .milliseconds(300)

    /// Waits `duration` before the open sheet's cards are measured after a
    /// live resize (`settleCards`); throws where the wait is cancelled.
    /// Tests set it, so they drive the wait.
    @ObservationIgnored var sleep: (Duration) async throws -> Void = { try await Task.sleep(for: $0) }

    /// When the viewport's size last changed, by `now`; nil before any
    /// change.
    @ObservationIgnored private var lastViewportChange: ContinuousClock.Instant?

    /// The wait after a viewport change at whose end the open sheet's
    /// cards are measured (`settleCards`): to the end of the main-actor
    /// turn where the size had been quiet, else `cardSettleDelay`;
    /// cancelled by the next change. Nil where none waits.
    @ObservationIgnored private(set) var cardSettle: Task<Void, Never>?

    /// Whether the open sheet's cards were measured again under a drag
    /// (`settleCards`), which left the camera to the drop (`endMove`).
    @ObservationIgnored private var settleOwesTheCamera = false

    /// The open sheet's cards on a new viewport, the sheet laid out already
    /// with the heights they last had: where the size had been quiet for
    /// `cardSettleDelay` before this change, or the time read is before the
    /// last change's, which holds nothing, measured at the new measure at
    /// the end of this main-actor turn, so a phone's rotation, whose new
    /// safe area arrives in the same turn as its viewport (`safeArea`),
    /// measures each card once, at its new sides; otherwise once
    /// `cardSettleDelay` has passed with no other change. Either way
    /// `settleCards` measures them. Every change is timed, the sheet open
    /// or not, and cancels the wait before it.
    private func noteViewportCards() {
        let time = now()
        let quiet = lastViewportChange.map { last in
            let since = last.duration(to: time)
            return since < .zero || since >= Self.cardSettleDelay
        } ?? true
        lastViewportChange = time
        cardSettle?.cancel()
        cardSettle = nil
        guard farcastSurface != nil else { return }
        let delay: Duration? = quiet ? nil : Self.cardSettleDelay
        let sleep = self.sleep
        cardSettle = Task { [weak self] in
            if let delay {
                do { try await sleep(delay) } catch { return }
            }
            guard !Task.isCancelled else { return }
            self?.settleCards()
        }
    }

    /// At the end of the wait after a viewport change (`noteViewportCards`):
    /// the open sheet's cards measured at the current measure where they
    /// were not, the sheet laid out with them, and a resting level framed
    /// again (`reframeResting`), a flight sent on to it; with none resting,
    /// the camera kept inside `reach`. Under a drag the camera stays where
    /// it is, since the next pointer event reads the pointer through it, and
    /// the drop takes this step instead (`endMove`).
    private func settleCards() {
        cardSettle = nil
        guard farcastSurface != nil else { return }
        measureCards()
        placeSheet()
        guard activeMove == nil else {
            settleOwesTheCamera = true
            return
        }
        if !reframeResting(endingFlight: false) { keepInBounds() }
    }

    /// The HUD takes more of a narrow screen, and less of a short one. A
    /// camera resting at a level frames it again under the new HUD
    /// (`reframeResting`); any other is kept inside the bounds the new HUD
    /// gives. The pages are told the new HUD's bands (`pageInsets`), the
    /// app strip is decided again (`stripShown`), and the settle window
    /// opens (`report`). Whether an app fills the screen is noted again at
    /// the end (`noteFullScreen(after:)`): the new insets bound an app's
    /// view, and a camera already inside them is not placed again.
    func layoutChanged(compact: Bool, short: Bool = false) {
        noteFullScreen {
            let layout: HUDLayout = short ? .short : compact ? .compact : .regular
            if layout != hudLayout { hudLayout = layout }
            hudInsets = short ? Self.shortInsets : compact ? Self.compactInsets : Self.regularInsets
            if !reframeResting(endingFlight: false) { keepInBounds() }
            notePageInsets()
            noteStrip()
            openSettleWindow()
        }
    }

    /// Whether the HUD draws the app strip: only in the regular layout,
    /// where the room between the Connections legend and the minimap holds
    /// it (`HUD.stripShown`), measured from their regions, which never
    /// depend on the strip. Observed, and changed only when the decision
    /// changes (`noteStrip`).
    private(set) var stripShown = false

    /// Stores `stripShown` from the layout and the regions of the legend
    /// and the minimap, when it changes. Where either region is not
    /// recorded, the decision stands.
    private func noteStrip() {
        var shown = stripShown
        if hudLayout != .regular {
            shown = false
        } else if let legend = hudRegions["legend"], let minimap = hudRegions["minimap"] {
            shown = HUD.stripShown(room: minimap.minX - legend.maxX - 2 * HUD.rowSpacing, wasShown: stripShown)
        }
        if shown != stripShown { stripShown = shown }
    }

    // MARK: - The bottom widgets

    /// Whether an app fills the screen: the focused app, where the camera
    /// rests at its view (`activeApp(at:)`), judged where the camera rests
    /// (`camera`), which is a flight's goal from its take-off. So it turns
    /// true as a flight to an app sets off, stays true on a flight from an
    /// app that fills the screen on to another, and turns false at the
    /// first move away: a pan of a hundredth of a point, any zoom out, the
    /// minimap, Esc, 0, FarCast's sheet, a jump elsewhere, the focus
    /// cleared, or a live read or a drop that moves the app's panel from
    /// under the camera, which stays where it is (`update(world:)`). A zoom
    /// in at one to one moves nothing, and leaves it true. While it is true
    /// the bottom widgets are folded (`widgetExpanded`). Stored, and changed
    /// only when it changes (`noteFullScreen`), so the HUD, which reads it,
    /// is not drawn again on every event of a pan, nor on a flight from one
    /// app to another; never worked out in the HUD from the camera, which
    /// changes on every one.
    private(set) var appFillsScreen = false

    /// The app that fills the screen (`appFillsScreen`), or nil: the visit
    /// the widgets opened for it belong to (`visitExpanded`). Not observed:
    /// nothing is drawn from which app it is.
    @ObservationIgnored private var fullScreenApp: String?

    /// Whether a change under way notes whether an app fills the screen
    /// once, when it is done (`noteFullScreen(after:)`), rather than at each
    /// of its steps.
    @ObservationIgnored private var holdingFullScreen = false

    /// The operator's own choice of the bottom widgets each layout draws
    /// open, kept in memory for the session, each layout's its own, so a
    /// phone turned on its side and back, or an iPad's split narrowed and
    /// widened, finds each widget as the operator last left it in that
    /// layout. At first both are open in the regular layout and the minimap
    /// alone in the compact one, as the HUD drew them before they folded;
    /// the short layout has neither. Changed only by a tap made while no
    /// app fills the screen (`toggleWidget`).
    private(set) var expandedWidgets: [HUDLayout: Set<HUDWidget>] = [.regular: [.legend, .minimap], .compact: [.minimap], .short: []]

    /// While an app fills the screen, the widgets the operator opened, true,
    /// or folded again, false, for this visit to it alone (`toggleWidget`).
    /// Cleared whenever the app that fills the screen changes: a flight on
    /// to another app folds them again, and leaving the app gives each
    /// widget back as the operator's own choice has it (`expandedWidgets`).
    private(set) var visitExpanded: [HUDWidget: Bool] = [:]

    /// Whether `widget` is drawn open in `layout`, the HUD's own
    /// (`hudLayout`) where nil: while an app fills the screen, folded, but
    /// where the operator opened it for this visit (`visitExpanded`);
    /// otherwise as the operator last chose in that layout
    /// (`expandedWidgets`).
    func widgetExpanded(_ widget: HUDWidget, in layout: HUDLayout? = nil) -> Bool {
        if appFillsScreen { return visitExpanded[widget] ?? false }
        return expandedWidgets[layout ?? hudLayout]?.contains(widget) ?? false
    }

    /// A tap on a widget's title row, on the folded minimap's bar or on the
    /// open minimap's fold button: folds it where it is drawn open, opens it
    /// where it is folded. While an app fills the screen, for this visit
    /// alone (`visitExpanded`); otherwise as the operator's own choice for
    /// `layout`, the HUD's own where nil (`expandedWidgets`).
    func toggleWidget(_ widget: HUDWidget, in layout: HUDLayout? = nil) {
        let layout = layout ?? hudLayout
        let expanded = !widgetExpanded(widget, in: layout)
        if appFillsScreen {
            visitExpanded[widget] = expanded
        } else if expanded {
            expandedWidgets[layout, default: []].insert(widget)
        } else {
            expandedWidgets[layout, default: []].remove(widget)
        }
    }

    /// Stores whether an app fills the screen (`appFillsScreen`), and
    /// which, from where the camera rests, each only where it changed.
    /// Where the app changes, the widgets opened or folded for the last
    /// visit are forgotten (`visitExpanded`). It opens no settle window of
    /// its own: a flight by name that takes the camera off an app filling
    /// the screen opens it (`fly(to:)`), for the widgets opening again then,
    /// and nothing else that ends a visit needs it. A pan, a pinch or the
    /// minimap leaves no level resting; a live read or a drop that moves the
    /// app's panel from under the camera leaves the app's level resting
    /// where it was, and a window open then would send the camera after the
    /// panel as the widgets reported, though a live read leaves the camera
    /// where it is (`update(world:)`). Nothing is noted while a change holds
    /// it (`noteFullScreen(after:)`).
    private func noteFullScreen() {
        guard !holdingFullScreen else { return }
        let app = activeApp(at: camera)
        if app != fullScreenApp {
            fullScreenApp = app
            if !visitExpanded.isEmpty { visitExpanded = [:] }
        }
        let fills = app != nil
        if fills != appFillsScreen { appFillsScreen = fills }
    }

    /// Runs `change`, noting whether an app fills the screen once, after
    /// it, not at each of its steps (`noteFullScreen`): a new viewport lays
    /// the map out at the new size before it frames an app filling the
    /// screen again there, and a focus moved on to another app comes before
    /// the flight to it, and neither step of the way should forget a
    /// visit's widgets, nor fold or open them. Inside another such change,
    /// that change notes it.
    private func noteFullScreen(after change: () -> Void) {
        guard !holdingFullScreen else { return change() }
        holdingFullScreen = true
        change()
        holdingFullScreen = false
        noteFullScreen()
    }

    /// Opens ⌘K's palette: from the alerts' pill, `alerts`, its list with
    /// nothing typed starts with the alerts; from the search button, ⌘K or
    /// the palette's key, with the instance in view (`search`).
    func openJump(alerts: Bool) {
        if paletteShowsAlerts != alerts { paletteShowsAlerts = alerts }
        isPalettePresented = true
    }

    /// The level the camera rests at: the one it was last sent to by name
    /// (`fly(to:)`, `show(_:)`), while it rests where that left it, mid-flight
    /// included, since a flight's goal is where the camera rests. Nil where
    /// it has been moved since, or was never sent.
    func restingLevel() -> Target? {
        guard let sent, rests(at: sent.camera) else { return nil }
        return sent.level
    }

    /// Frames the level the camera rests at (`restingLevel()`) again, where
    /// its view, brought inside `reach`, has moved by more than `rests(at:)`
    /// allows: the view depends on the viewport and the HUD. When
    /// `endingFlight`, a flight under way ends and the camera is put there
    /// at once, put again where its view has not moved; otherwise it is put
    /// there, or, during a flight, the flight is sent on to it in its own
    /// style, as `keepInBounds` sends one on. The level then rests at the
    /// new camera. Returns whether a level rests and has a view: false, and
    /// nothing done, where none does.
    @discardableResult
    private func reframeResting(endingFlight: Bool) -> Bool {
        guard let level = restingLevel(), let view = fitted(level) else { return false }
        let goal = reach.clamped(view)
        let moves = !rests(at: goal)
        if endingFlight {
            flight = nil
            place(moves ? goal : camera)
        } else if moves {
            if let flight { fly(to: goal, style: flight.path.style) } else { place(goal) }
        } else {
            keepInBounds()
        }
        sent = (level, camera)
        return true
    }

    /// What the world point `point` lies in (`WorldGeometry.anchor`): the
    /// open sheet as it is drawn at the camera, where `point` is drawn on
    /// it, by the sheet's own point there (`farcastSheetPoint`); else what
    /// the map has there.
    func mapAnchor(at point: CGPoint) -> MapAnchor {
        mapAnchor(at: point, seenFrom: camera)
    }

    /// `mapAnchor(at:)`, the sheet as it is drawn at `camera`.
    private func mapAnchor(at point: CGPoint, seenFrom camera: Camera) -> MapAnchor {
        let sheet = farcastSheet.flatMap { sheet in
            farcastSheetPoint(under: camera.screen(point, in: viewport), at: camera).map { (frame: sheet.frame, point: $0) }
        }
        return geometry.anchor(at: point, sheet: sheet)
    }

    /// The camera at `scale` that puts `anchor`, where it lies on the map
    /// now, at the viewport's centre: a point of the open sheet as the sheet
    /// is drawn there, hung and at its depth (`landing`); any other as the
    /// map puts it. With nothing on the map, the camera's centre stays.
    private func camera(anchoredAt anchor: MapAnchor, scale: CGFloat) -> Camera {
        guard !geometry.bounds.isNull else { return Camera(center: camera.center, scale: scale) }
        let point = geometry.point(for: anchor, sheet: farcastSheet?.frame)
        let centred = Camera(center: point, scale: scale)
        if case .sheet = anchor, farcastSheet != nil { return landing(centred, sheetPoint: point) }
        return centred
    }

    /// The short HUD's insets: nothing at the foot, so 24 covers the home
    /// indicator's 21 points on an iPhone on its side, and 3 to spare.
    static let shortInsets = ViewportInsets(top: 52, leading: 16, bottom: 24, trailing: 16)

    func frame(of target: Target) -> CGRect? {
        switch target {
        case .world: geometry.bounds.isNull ? nil : geometry.bounds
        case .instance(let id): geometry.territories[id]?.frame
        case .group(let id): geometry.groups[id]?.frame
        case .app(let id): geometry.apps[id]
        case .device(let id): geometry.devices[id]
        case .card(let id): cardFrame(id)
        case .farcast(let id): farcastSheet.flatMap { $0.instance == id ? $0.frame : nil }
        }
    }

    /// A component's card on the open sheet; nil where its instance's sheet
    /// is not the one open.
    private func cardFrame(_ appID: String) -> CGRect? {
        guard let sheet = farcastSheet, let role = index.apps[appID]?.system,
              index.instanceID(ofApp: appID) == sheet.instance else { return nil }
        return sheet.cards[role]
    }

    /// The camera that shows `target`: an app at one to one, centred on the
    /// viewport, so its panel, as large as the viewport, fills it, and the
    /// HUD floats over it; a FarCast card at one to one under the top HUD
    /// (`cardView`) and an open sheet (`sheetView`), each with its
    /// instance's header row kept clear of the top HUD; the whole world
    /// with room for the lines' labels
    /// beside it (`worldView`); anything else the way the whole world is
    /// shown (`CameraBounds.fitting`). On any screen with room for the fit's
    /// margin each but a card and a sheet is inside `bounds`: what it shows
    /// lies inside the world, drawn at least as large as the whole world is
    /// at its zoom-out limit. A card and a sheet are inside `reach`.
    func fitted(_ target: Target) -> Camera? {
        guard let rect = frame(of: target), viewport.width > 0, viewport.height > 0 else { return nil }
        switch target {
        case .app:
            return Camera(center: CGPoint(x: rect.midX, y: rect.midY), scale: 1)
        case .card:
            return cardView(rect)
        case .farcast(let id):
            return sheetView(rect, instance: id)
        case .world:
            return worldView(rect)
        case .instance, .group, .device:
            return CameraBounds.fitting(rect, in: viewport, insets: hudInsets)
        }
    }

    /// The whole world's camera: its bounds, `world`, fitted as every
    /// level is (`CameraBounds.fitting`), with room for the lines' labels
    /// the map draws at that scale (`labelReach`). Their chips are a fixed
    /// size on screen, so they take more of the world the farther out it is
    /// drawn, and a host's stack of them turns into one shorter chip where
    /// its host's rows leave it no room: so the labels' reach at the scale
    /// fitted is joined, `labelRoom` points wider each way, to what was
    /// fitted, and that is fitted again, until the labels drawn at the
    /// scale reached lie inside what was fitted, so no chip beside a host
    /// or a device runs past the screen's edge. What is fitted only grows,
    /// so the scale only falls, and each round the chips grow by less,
    /// until they grow by less than that room. Where the labels would have
    /// the world drawn at a scale the map draws none at
    /// (`ConnectionLayer.drawsLabels`), the world is fitted alone, no
    /// closer than the closest such scale, and no label is drawn. Never
    /// farther out than the camera goes (`bounds`): where the labels would
    /// have the world drawn smaller than its zoom-out limit, as one long
    /// label can in a large window, where the world fitted alone is drawn
    /// at more than twice the scale the labels need, each refit is drawn
    /// at that limit, as a flight to it would land, and that label does
    /// not fit. Worked out once for a viewport and the HUD's insets, and
    /// again only once the map is laid out again (`rebuild`), since a live
    /// resize asks for it at each of the HUD's reports.
    private func worldView(_ world: CGRect) -> Camera {
        if let memo = worldViewMemo, memo.viewport == viewport, memo.insets == hudInsets { return memo.camera }
        let view = labelledWorldView(world)
        worldViewMemo = (viewport, hudInsets, view)
        return view
    }

    /// `worldView`, worked out.
    private func labelledWorldView(_ world: CGRect) -> Camera {
        let unit = metrics.unit
        let bounds = self.bounds
        var fitted = world
        var view = CameraBounds.fitting(fitted, in: viewport, insets: hudInsets)
        for _ in 0..<32 {
            guard ConnectionLayer.drawsLabels(at: view.scale, unit: unit) else {
                var labelless = ConnectionLayer.labelLeastScale / unit
                if ConnectionLayer.drawsLabels(at: labelless, unit: unit) { labelless = labelless.nextDown }
                return Camera.fitting(
                    world, in: viewport, insets: hudInsets, margin: CameraBounds.fitMargin, maxScale: min(CameraBounds.fitMaxScale, labelless)
                )
            }
            let reach = labelReach(at: view)
            if reach.isNull || fitted.contains(reach) { return view }
            let room = Self.labelRoom / view.scale
            fitted = fitted.union(reach.insetBy(dx: -room, dy: -room))
            view = bounds.clamped(CameraBounds.fitting(fitted, in: viewport, insets: hudInsets))
        }
        return view
    }

    /// How much wider each way than the lines' labels, in points at the
    /// scale they are worked out at, the world's view makes room for them
    /// at each round (`worldView`).
    static let labelRoom: CGFloat = 1

    /// The world's view worked out last (`worldView`), with the viewport
    /// and the HUD's insets it was worked out for; nil once the map is laid
    /// out again (`rebuild`).
    @ObservationIgnored private var worldViewMemo: (viewport: CGSize, insets: ViewportInsets, camera: Camera)?

    /// The lines' labels' chip sizes the world's view has measured
    /// (`chipSize`), by their text; emptied by each new world.
    @ObservationIgnored private var chipSizes: [String: CGSize] = [:]

    /// How many times the lines' labels' reach has been worked out
    /// (`labelReach`), for the tests that hold the world's view's cost down.
    @ObservationIgnored private(set) var labelReaches = 0

    /// A line's label's chip size (`ConnectionLayer.chipSize`), measured
    /// once for each text the world's view meets.
    private func chipSize(_ text: String) -> CGSize {
        if let size = chipSizes[text] { return size }
        let size = ConnectionLayer.chipSize(text)
        chipSizes[text] = size
        return size
    }

    /// Where the lines' labels the map may draw at `view` may lie, in world
    /// units (`ConnectionLayer`): every line's, whatever the legend's filter
    /// and the focus let the map draw, so the whole world's view does not
    /// move when either changes; each beside a host or on a line inside a
    /// wall where the map places it before any name pushes it aside or
    /// shortens it (`placeLabels`); and each of a line from a device into
    /// an instance at every place its rule may put it (`deviceLabelBox`):
    /// on its line, slid left of its gate's band, and under and over its
    /// device's card. Null where no label is drawn at `view`'s scale.
    func labelReach(at view: Camera) -> CGRect {
        labelReaches += 1
        let scale = view.scale
        guard ConnectionLayer.drawsLabels(at: scale, unit: metrics.unit) else { return .null }
        let inWorld = { (rect: CGRect) in
            CGRect(origin: view.world(rect.origin, in: self.viewport), size: CGSize(width: rect.width / scale, height: rect.height / scale))
        }
        var labels: [(route: Route, id: String, text: String)] = []
        var reach = CGRect.null
        for connection in world.connections {
            guard let route = routes[connection.id] else { continue }
            let text = Display.name(connection.label)
            if case .device(let id) = connection.from, let plan = geometry.plans[connection.id], !plan.isEgress {
                guard !text.isEmpty else { continue }
                let chip = chipSize(text)
                let size = CGSize(width: chip.width / scale, height: chip.height / scale)
                let band = TerritoryLayer.bandWidth(at: scale, unit: metrics.unit)
                let right = plan.crossing.x - (band / 2 + 8) / scale
                let point = route.labelPoint
                reach = reach.union(CGRect(x: min(point.x - size.width / 2, right - size.width), y: point.y - size.height / 2, width: size.width, height: size.height))
                if let card = geometry.devices[id] {
                    let left = min(card.minX, right - size.width)
                    reach = reach.union(CGRect(x: left, y: card.maxY + 4 / scale, width: size.width, height: size.height))
                    reach = reach.union(CGRect(x: left, y: card.minY - (4 + chip.height) / scale, width: size.width, height: size.height))
                }
            } else {
                labels.append((route, connection.id, text))
            }
        }
        let room = (metrics.host.height + metrics.hostGap) * scale
        let size = { (text: String) in self.chipSize(text) }
        for placed in ConnectionLayer.placeLabels(labels, size: size, names: [], room: room, camera: view, viewport: viewport) {
            reach = reach.union(inWorld(placed.rect))
        }
        return reach
    }

    /// A card's camera (the spec's §14.7): at one to one, where the card,
    /// as wide as the screen, fills its width, centred across, its top
    /// `cardClearance` points under the top HUD's foot (`topHUDFoot`); the
    /// rest lies below, for the operator to pan down to. The card is put
    /// there as it is drawn, hung and at its depth (`farcastShift`), not
    /// where the map puts its world rect (`settled`). Then its instance's
    /// header row is kept clear of the top HUD (`clearOfTheHUD`), as the
    /// sheet's is, decided on the sheet's layout with its depth left out:
    /// where the row, standing where it would over the card placed so with
    /// the sheet not moved at its depth, would be partly on screen less
    /// than `hudClearance` points under the HUD's foot, under the HUD or,
    /// on the Mac, in the title bar's strip, as it is over the sheet's
    /// first card at every size, the camera is lowered at one to one until
    /// the row's top as drawn stands that far under the foot, and the card
    /// lands at least as much lower: a few points more where the sheet
    /// moves at its depth, which moves it a little faster than the map and
    /// never against it (`LayerDepth`). Where the row would lie wholly
    /// above the screen, the camera is the one placed: so it is over a
    /// later card wherever the cards above it hold the row off the screen,
    /// which they do over every later card at the heights the cards are
    /// drawn at; a short card above can leave the row on screen, and then
    /// a later card's camera is lowered too. With the depth left out of the
    /// decision, neither the depth nor Reduce Motion, which turns it off,
    /// changes which cards' cameras are lowered: over the first card on a
    /// phone on its side the depth alone would lift the row off the
    /// screen's top and leave the sheet's title band under the HUD. Every
    /// lowered camera is taken, so `clearOfTheHUD` never raises a card's
    /// camera; a raised one could not keep the card's top 12 points under
    /// the HUD's foot in any case, since the card was placed with its top 8
    /// under it. Only the cameras that frame a card keep the row clear:
    /// once the operator pans or zooms, nothing does.
    private func cardView(_ card: CGRect) -> Camera {
        let goal = CGPoint(x: viewport.width / 2, y: topHUDFoot + Self.cardClearance)
        let start = Camera(center: CGPoint(x: card.midX, y: card.minY + viewport.height / 2 - goal.y), scale: 1)
        let placed = settled(start, at: goal) { self.drawn(sheetPoint: CGPoint(x: card.midX, y: card.minY), at: $0) }
        // The card is placed as drawn, at its depth, and the row is on the
        // map: with the sheet not moved at its depth, the card placed so
        // would put the row the depth's way down lower.
        let depth = farcastShift(at: placed)?.depth.dy ?? 0
        return clearOfTheHUD(placed, target: card, decidedLower: depth) { _ in true }
    }

    /// How far the sheet's camera keeps the sheet in from the measured free
    /// area's sides (`hudFree`), each way, in points (`sheetView`).
    static let sheetMargin: CGFloat = 24

    /// An open sheet's camera, from its title row (the spec's §14.7): the
    /// sheet with its instance's header row over it, its world rect the
    /// sheet joined with the header band across the sheet's width, fitted
    /// into the measured free area (`hudFree`) less `sheetMargin` each
    /// way, no closer than `CameraBounds.fitMaxScale`; but never farther out
    /// than its cards turn full at (`MapLevels.full`) or than the camera
    /// goes (`reach`), and never closer than one to one. Where it fits the
    /// free area's height at that scale, it is centred in the free area;
    /// otherwise centred across, its header row's top `sheetMargin` under
    /// the free area's top, the rest below for the operator to pan down
    /// to. What is placed is what is drawn: the header row, from its
    /// button's top, and the sheet under it, hung and at its depth
    /// (`farcastShift`), from the sheet's drawn sides across. Then the
    /// header row is kept clear of the top HUD (`clearOfTheHUD`): where it
    /// stands behind the HUD, the camera is lowered so the row's top is 12
    /// points under the HUD's foot, at the same scale and centred across as
    /// before, however far down the sheet's foot then runs: the row holds
    /// the button the sheet hangs from, so it is not left behind the HUD.
    /// Every lowered camera is taken, so the sheet's camera is never
    /// raised.
    private func sheetView(_ sheet: CGRect, instance: String) -> Camera? {
        guard let header = geometry.territories[instance]?.header else { return nil }
        let rect = sheet.union(CGRect(x: sheet.minX, y: header.minY, width: sheet.width, height: header.height))
        let free = hudFree
        let margin = Self.sheetMargin
        let fit = min((free.width - 2 * margin) / rect.width, (free.height - 2 * margin) / rect.height, CameraBounds.fitMaxScale)
        let scale = min(max(fit, MapLevels.full, reach.minScale), 1)
        // The header row's top and the sheet's foot as drawn, and the
        // sheet's drawn middle across.
        let ends = { (camera: Camera) -> (row: CGFloat, foot: CGFloat, midX: CGFloat)? in
            guard let row = self.farcastHeaderRow(at: camera), let drawn = self.drawn(sheetRect: sheet, at: camera) else { return nil }
            return (row.lowerBound, drawn.maxY, drawn.midX)
        }
        let placed: Camera
        if rect.height * scale <= free.height - 2 * margin {
            let start = Camera(
                center: CGPoint(
                    x: rect.midX - (free.midX - viewport.width / 2) / scale,
                    y: rect.midY - (free.midY - viewport.height / 2) / scale
                ),
                scale: scale
            )
            placed = settled(start, at: CGPoint(x: free.midX, y: free.midY)) { camera in
                ends(camera).map { CGPoint(x: $0.midX, y: ($0.row + $0.foot) / 2) }
            }
        } else {
            let start = Camera(
                center: CGPoint(
                    x: rect.midX - (free.midX - viewport.width / 2) / scale,
                    y: rect.minY - (free.minY + margin - viewport.height / 2) / scale
                ),
                scale: scale
            )
            placed = settled(start, at: CGPoint(x: free.midX, y: free.minY + margin)) { camera in
                ends(camera).map { CGPoint(x: $0.midX, y: $0.row) }
            }
        }
        return clearOfTheHUD(placed, target: sheet) { _ in true }
    }

    /// The open sheet's instance's header row as drawn at `camera`, top to
    /// foot, in the viewport's points: its FarCast button's, which the
    /// row's rule centres in it (`FarCastSheet.Shift.buttonFoot`), as tall
    /// as its font and padding say (`FarCastButton.height`). The chip is
    /// drawn from the same font and padding, no taller
    /// (`FarCastDepthTests`), and centred in the row too, so folded or not
    /// the row stands there.
    /// Nil with no sheet open.
    func farcastHeaderRow(at camera: Camera) -> ClosedRange<CGFloat>? {
        guard let shift = farcastShift(at: camera) else { return nil }
        let height = FarCastButton.height(size: TerritoryLabel.size(at: camera.scale, unit: metrics.unit))
        return (shift.buttonFoot - height)...shift.buttonFoot
    }

    /// Where `rect`, a world rect of the open sheet, is drawn at `camera`,
    /// with the sheet's shift (`farcastShift`), in the viewport's points.
    /// Nil with no sheet open.
    func drawn(sheetRect rect: CGRect, at camera: Camera) -> CGRect? {
        guard let shift = farcastShift(at: camera) else { return nil }
        return camera.screen(rect, in: viewport).offsetBy(dx: shift.offset.dx, dy: shift.offset.dy)
    }

    /// `camera`, which lands `target`, a world rect of the open sheet, as it
    /// is drawn, so that its instance's header row as drawn
    /// (`farcastHeaderRow`) keeps clear of the top HUD, `H` its foot
    /// (`topHUDFoot`). The cameras that frame a card (`cardView`) and the
    /// sheet (`sheetView`) end in it, each taking every lowered camera.
    /// Step 1 is decided on the row `decidedLower` points lower than it is
    /// drawn at `camera` (a card's camera leaves the sheet's depth out so),
    /// and every pan puts the row as drawn where it says:
    /// 1. with that row's top at or under H + 12 (`hudClearance`), or its
    ///    foot at or above the viewport's top, wholly off it, the camera as
    ///    it is;
    /// 2. else lowered, panned at its scale so the row's top lands on
    ///    H + 12, where what it frames still `fits`, `target` as drawn
    ///    there;
    /// 3. else raised, panned up so the row's foot lands on the viewport's
    ///    top, where `target`'s drawn top stays at or under H + 12;
    /// 4. else the camera as it is.
    /// The row is on the map, from the header band on screen, so it moves
    /// with a pan point for point, and each pan puts it exactly there; the
    /// sheet moves at its depth, so `target` is drawn again at each. A pan
    /// down or up moves neither the hang across nor the depth across, so
    /// the target stays where it was across, and the scale is kept.
    private func clearOfTheHUD(_ camera: Camera, target: CGRect, decidedLower: CGFloat = 0, fits: (CGRect) -> Bool) -> Camera {
        guard let row = farcastHeaderRow(at: camera) else { return camera }
        let clear = topHUDFoot + Self.hudClearance
        if row.lowerBound + decidedLower >= clear || row.upperBound + decidedLower <= 0 { return camera }
        let lowered = camera.panned(by: CGSize(width: 0, height: clear - row.lowerBound))
        if let drawn = drawn(sheetRect: target, at: lowered), fits(drawn) { return lowered }
        let raised = camera.panned(by: CGSize(width: 0, height: -row.upperBound))
        if let drawn = drawn(sheetRect: target, at: raised), drawn.minY >= clear { return raised }
        return camera
    }

    // MARK: - FarCast's sheet as drawn

    /// How the open FarCast sheet is drawn at `camera`, against where the
    /// map puts it: hung from its button, down and across, then moved at
    /// its depth (`FarCastSheet.shift`), from its instance's header band on
    /// screen, as the map puts it and never cut to what is in view, the
    /// header row's type size and its button's height there, the free
    /// area, its cards' width, and `reduceMotion`. The
    /// sheet's layer draws it so, and the cameras that frame a card or the
    /// sheet, and a zoom over it, land on it so. Nil with no sheet open or
    /// no viewport.
    func farcastShift(at camera: Camera) -> FarCastSheet.Shift? {
        guard let sheet = farcastSheet, let band = geometry.territories[sheet.instance]?.header,
              viewport.width > 0, viewport.height > 0 else { return nil }
        let size = TerritoryLabel.size(at: camera.scale, unit: metrics.unit)
        return FarCastSheet.shift(
            sheet: camera.screen(sheet.frame, in: viewport), band: camera.screen(band, in: viewport), scale: camera.scale,
            typeSize: size, buttonHeight: FarCastButton.height(size: size), cardWidth: sheet.cardWidth,
            sideInset: metrics.territoryInset.side, free: bounds.free, reduceMotion: reduceMotion
        )
    }

    /// The open sheet's ground and tail as drawn at `camera`, in the
    /// viewport's points, as one path (`FarCastSheetLayer.ground`), laid
    /// out as the sheet's layer lays it out (`FarCastSheetLayer.layout`):
    /// its frame moved by `shift`, its top 2 points under its own chip and
    /// button wherever they overlap it (`FarCastSheet.drawnTop`), and its
    /// tail up to its button (`FarCastSheet.tail`), from the header row the
    /// sheet's layer last drew (`headerRows`); with none, no tail. Nil with
    /// no sheet open.
    func farcastGround(at camera: Camera, shift: FarCastSheet.Shift) -> Path? {
        guard let sheet = farcastSheet else { return nil }
        let layout = FarCastSheetLayer.layout(
            sheet, camera: camera, viewport: viewport, screenWidth: viewport.width, metrics: metrics, header: headerRows[sheet.instance],
            shift: shift, sides: cardSides
        )
        return FarCastSheetLayer.ground(layout.ground, radius: layout.radius, tail: layout.tail)
    }

    /// Where `point`, in the viewport's points, is over the open sheet as
    /// drawn at `camera`, its ground or its tail (`farcastGround`): the
    /// sheet's own point there, the world point that, drawn with the
    /// sheet's shift, lies under it. Nil off the drawn sheet, and with no
    /// sheet open.
    func farcastSheetPoint(under point: CGPoint, at camera: Camera) -> CGPoint? {
        guard let shift = farcastShift(at: camera), let ground = farcastGround(at: camera, shift: shift),
              ground.contains(point) else { return nil }
        return camera.world(CGPoint(x: point.x - shift.offset.dx, y: point.y - shift.offset.dy), in: viewport)
    }

    /// Where `point`, a world point of the open sheet, is drawn at
    /// `camera`, with the sheet's shift (`farcastShift`), in the viewport's
    /// points. Nil with no sheet open.
    func drawn(sheetPoint point: CGPoint, at camera: Camera) -> CGPoint? {
        guard let shift = farcastShift(at: camera) else { return nil }
        let drawn = camera.screen(point, in: viewport)
        return CGPoint(x: drawn.x + shift.offset.dx, y: drawn.y + shift.offset.dy)
    }

    /// `camera` moved, at its scale, so that `point`, a world point of the
    /// open sheet, is drawn, with the sheet's shift, where `camera` puts it
    /// on the map.
    private func landing(_ camera: Camera, sheetPoint point: CGPoint) -> Camera {
        settled(camera, at: camera.screen(point, in: viewport)) { self.drawn(sheetPoint: point, at: $0) }
    }

    /// `camera` panned, at its scale, so that `drawn`, a point of the open
    /// sheet as it is drawn at a camera, lands on `goal`, in the viewport's
    /// points. Across, it moves with the camera's pan across alone, and
    /// down with its pan down alone: each way piecewise linear and rising,
    /// at least as fast as the map (`LayerDepth`), the hang a constant at
    /// one scale. So a few Newton steps settle it, each from how far one
    /// point of pan moves it. Where `drawn` is nil, the camera as it is.
    private func settled(_ camera: Camera, at goal: CGPoint, drawn: (Camera) -> CGPoint?) -> Camera {
        var camera = camera
        for _ in 0..<12 {
            guard let at = drawn(camera), at.x.isFinite, at.y.isFinite else { break }
            let error = CGSize(width: at.x - goal.x, height: at.y - goal.y)
            guard abs(error.width) > 1e-7 || abs(error.height) > 1e-7 else { break }
            guard let across = drawn(camera.panned(by: CGSize(width: 1, height: 0))),
                  let down = drawn(camera.panned(by: CGSize(width: 0, height: 1))) else { break }
            let rate = CGSize(width: across.x - at.x, height: down.y - at.y)
            camera = camera.panned(by: CGSize(
                width: -error.width / (rate.width.isFinite ? max(rate.width, 1) : 1),
                height: -error.height / (rate.height.isFinite ? max(rate.height, 1) : 1)
            ))
        }
        return camera
    }

    /// `camera` zoomed by `factor` about `anchor`, in the viewport's points,
    /// as `reach.zoomed` does it, but where `sheet`, a world point of the
    /// open sheet, was drawn under `anchor` (`farcastSheetPoint`): that
    /// point of the sheet is kept under it as the sheet is drawn at the new
    /// scale, hung and at its depth, then the camera brought inside
    /// `reach`.
    private func zoomed(_ camera: Camera, by factor: CGFloat, keeping anchor: CGPoint, sheet: CGPoint?) -> Camera {
        let reach = reach
        guard let sheet else { return reach.zoomed(camera, by: factor, keeping: anchor) }
        // The scale as `CameraBounds.zoomed` takes it: within the camera's
        // scales, and no farther out than the zoom-out limit.
        let scale = max(Camera(center: .zero, scale: camera.scale * factor).scale, reach.minScale)
        guard scale != camera.scale else { return reach.clamped(camera) }
        let pinned = Camera(
            center: CGPoint(
                x: sheet.x - (anchor.x - viewport.width / 2) / scale,
                y: sheet.y - (anchor.y - viewport.height / 2) / scale
            ),
            scale: scale
        )
        return reach.clamped(settled(pinned, at: anchor) { self.drawn(sheetPoint: sheet, at: $0) })
    }

    /// Flies the camera to `target`. A flight to a place by name, an app,
    /// a repo, an instance, a device or the whole world, closes FarCast's
    /// menu first, so what the camera flies to is never under it; one to a
    /// card or a sheet keeps it. It closes the settle window (`report`),
    /// and opens it again once the goal is placed and sent, where the
    /// flight takes the camera off an app that filled the screen
    /// (`appFillsScreen`): the bottom widgets open again as it sets off,
    /// and the camera of a card or FarCast's sheet, which F, the strip's
    /// FarCast chip and Jump's FarCast row fly to from an app filling the
    /// screen and which keeps clear of the bottom HUD as measured
    /// (`cardView`, `sheetView`), was worked out from them folded, so their
    /// reports in the window send the flight on to them open
    /// (`reframeResting`). A flight on to another app keeps it filled, and
    /// Esc and 0 clear the focus before they fly, so their flights, framed
    /// by the HUD's fixed insets, open none.
    public func fly(to target: Target) {
        let filled = appFillsScreen
        settleStart = nil
        switch target {
        case .card, .farcast: break
        case .world, .instance, .group, .app, .device: closeFarCast()
        }
        guard let goal = fitted(target) else { return }
        fly(to: goal, style: .arc)
        sent = (target, camera)
        if filled, !appFillsScreen { openSettleWindow() }
    }

    /// Puts the camera on `target` at once, without flying. It never closes
    /// FarCast's menu. It closes the settle window (`report`), and opens it
    /// again where it takes the camera off an app that filled the screen,
    /// as `fly(to:)` does.
    public func show(_ target: Target) {
        let filled = appFillsScreen
        settleStart = nil
        guard let goal = fitted(target) else { return }
        flight = nil
        place(goal)
        sent = (target, camera)
        if filled, !appFillsScreen { openSettleWindow() }
    }

    /// Flies to `goal` brought inside `reach`, so a flight lands where the
    /// camera rests. Its frames on the way are not held to the limits: an
    /// arc may zoom out past them for a moment.
    private func fly(to goal: Camera, style: CameraFlight.Style) {
        // A flight ends a drag where it stands: the map is about to move out
        // from under a pointer that is holding still.
        if let active = activeMove { endMove(active.item) }
        let goal = reach.clamped(goal)
        let now = Date()
        let path = CameraFlight(from: camera(at: now), to: goal, viewport: viewport, style: style)
        place(goal)
        guard path.duration > 0 else {
            flight = nil
            return
        }
        flights += 1
        let id = flights
        flight = Flight(id: id, path: path, start: now, begun: self.now())
        Task { [weak self] in
            try? await Task.sleep(for: .seconds(path.duration))
            if self?.flight?.id == id { self?.flight = nil }
        }
    }

    /// Stops a flight where it is, so a gesture starts from what is on screen.
    private func land() {
        guard flight != nil else { return }
        place(camera(at: Date()))
        flight = nil
    }

    func panChanged(_ translation: CGSize) {
        // A gesture closes the settle window.
        settleStart = nil
        // A pinch owns the camera while it lasts.
        guard zoomAnchor == nil, !pinchInterrupted else {
            panInterrupted = true
            panAnchor = nil
            return
        }
        // Something else moved the camera since this pan's last event — a
        // flight, a scroll, the minimap. That move stands: the pan lets a
        // flight land, then resumes from where the camera is.
        if let anchor = panAnchor, anchor.epoch != cameraEpoch {
            panAnchor = nil
            panInterrupted = true
        }
        if panAnchor == nil {
            if panInterrupted, flight != nil { return }
            land()
            // A fresh pan moves from its first event; one resuming after an
            // interruption starts where the fingers are now.
            panAnchor = (camera, panInterrupted ? translation : .zero, cameraEpoch)
            panInterrupted = false
        }
        // Past a limit the camera stops there. The anchor stays where the pan
        // began, so the map follows the fingers again once they come back
        // to where it stopped.
        if let anchor = panAnchor {
            place(anchor.camera.panned(by: translation - anchor.base))
            panAnchor?.epoch = cameraEpoch
        }
    }

    func panEnded(_ translation: CGSize, predicted: CGSize) {
        panInterrupted = false
        guard let anchor = panAnchor else { return }
        panAnchor = nil
        // A fling coasts on; a placed drag stays put; a pan something else
        // overtook does not coast over it.
        guard anchor.epoch == cameraEpoch else { return }
        let coast = hypot(predicted.width - translation.width, predicted.height - translation.height)
        if coast > 30 { fly(to: anchor.camera.panned(by: predicted - anchor.base), style: .glide) }
    }

    /// The pan gesture went away without ending, as a cancelled one does.
    func panCancelled() {
        panAnchor = nil
        panInterrupted = false
    }

    /// A pinch about `point`, in the viewport's points: the world point
    /// under it stays there; where the pinch began over FarCast's drawn
    /// sheet, the sheet's own point there does instead
    /// (`farcastSheetPoint`), as the sheet is drawn at each scale.
    func magnifyChanged(_ magnification: CGFloat, at point: CGPoint) {
        // A gesture closes the settle window.
        settleStart = nil
        guard !pinchInterrupted else { return }
        // Something else moved the camera mid-pinch; that move stands, and
        // the rest of this pinch is ignored.
        if let anchor = zoomAnchor, anchor.epoch != cameraEpoch {
            zoomAnchor = nil
            pinchInterrupted = true
            return
        }
        if zoomAnchor == nil {
            land()
            if panAnchor != nil { panInterrupted = true }
            panAnchor = nil
            // A pinch is not a drag: a move it caught goes back where it was.
            cancelMove()
            zoomAnchor = (camera, point, farcastSheetPoint(under: point, at: camera), cameraEpoch)
        }
        if let anchor = zoomAnchor {
            place(zoomed(anchor.camera, by: magnification, keeping: anchor.point, sheet: anchor.sheet))
            zoomAnchor?.epoch = cameraEpoch
        }
    }

    /// Called when a pinch ends and when it is cancelled.
    func magnifyEnded() {
        zoomAnchor = nil
        pinchInterrupted = false
    }

    /// A trackpad scroll pans; a mouse wheel, or a scroll with ⌘ held, zooms
    /// about `point`, keeping what is under it there: over FarCast's drawn
    /// sheet, the sheet's own point (`farcastSheetPoint`), elsewhere the
    /// map's. Returns whether the map took it: a scroll over the HUD is the
    /// HUD's, but over a piece that takes no pointer, the illustrative label
    /// (`scrollThroughRegions`), which is the map's.
    /// The coasting tail of a fling (`momentum`) never stops a flight; only a
    /// scroll the fingers are making does.
    func scrolled(by delta: CGSize, at point: CGPoint, precise: Bool, zoom: Bool, momentum: Bool = false) -> Bool {
        let global = CGPoint(x: viewportFrame.minX + point.x, y: viewportFrame.minY + point.y)
        if hudRegions.contains(where: { !Self.scrollThroughRegions.contains($0.key) && $0.value.contains(global) }) { return false }
        if momentum, flight != nil { return true }
        land()
        if zoom || !precise {
            let factor = pow(precise ? 1.006 : 1.1, delta.height)
            place(zoomed(camera, by: factor, keeping: point, sheet: farcastSheetPoint(under: point, at: camera)))
        } else {
            place(camera.panned(by: delta))
        }
        return true
    }

    /// One step in or out, animated, about `point`, keeping what is under
    /// it there as a scroll's zoom does.
    func zoomStep(_ factor: CGFloat, at point: CGPoint) {
        let now = camera(at: Date())
        fly(to: zoomed(now, by: factor, keeping: point, sheet: farcastSheetPoint(under: point, at: now)), style: .glide)
    }

    /// Centres the camera on a world point: what the minimap does.
    func look(at point: CGPoint, animated: Bool) {
        let goal = Camera(center: point, scale: camera(at: Date()).scale)
        if animated {
            fly(to: goal, style: .glide)
        } else {
            land()
            place(goal)
        }
    }

    /// The running apps that would show live at `camera`: none farther out
    /// than `MapLevels.live`, where a page would be too small to use. Only
    /// web tiles are budgeted: FarCast's components have no panel, and an
    /// illustrative app has no UI to run. An app wholly under the open
    /// FarCast sheet is not live: nothing of it shows.
    func liveApps(at camera: Camera) -> Set<String> {
        let sheet = farcastSheet?.frame
        let running = geometry.apps.filter { id, rect in
            guard let app = index.apps[id], app.state == .running, !app.isIllustrative,
                  sheet?.contains(rect) != true else { return false }
            return true
        }
        return LiveBudget.live(running, camera: camera, viewport: viewport, focus: focus, minimumScale: MapLevels.live)
    }

    // MARK: - Focus and alerts

    /// Focuses an app and flies to it, which closes FarCast's menu. A
    /// component is never focused: its card is opened on its instance's
    /// sheet instead, and the focus stays as it was.
    public func focus(on appID: String) {
        if openCard(appID, viaAlert: false) { return }
        noteFullScreen {
            focus = appID
            fly(to: .app(appID))
        }
    }

    /// How long after a tap on the map that acted another is ignored: a
    /// double click starts a flight to one to one, and its second click
    /// would land on whatever is drawn under the pointer mid-flight,
    /// usually the next row's app.
    static let doubleTapGuard: TimeInterval = 0.45

    /// When a tap on the map last acted (`mapTapActs`), by `now`; nil
    /// before any.
    @ObservationIgnored private var lastMapTap: ContinuousClock.Instant?

    /// The time, read for the taps' guard (`mapTapActs`) and the settle
    /// window (`settling`): a clock that never goes back, so setting the
    /// wall clock back, or a time sync stepping it back, cannot make a tap
    /// look recent. Tests set it, so they can drive the time.
    @ObservationIgnored var now: () -> ContinuousClock.Instant = { ContinuousClock.now }

    /// The taps' guard: whether a tap on the map, on an app, a FarCast card
    /// or a FarCast button, may act now, which it then records. Not where a
    /// tap on the map acted less than `doubleTapGuard` before. A time read
    /// before the last acting tap's holds nothing, so the guard can never
    /// hold every later tap.
    private func mapTapActs() -> Bool {
        let time = now()
        if let last = lastMapTap {
            let since = last.duration(to: time)
            if since >= .zero, since < .seconds(Self.doubleTapGuard) { return false }
        }
        lastMapTap = time
        return true
    }

    /// A tap on an app's panel, still frame, glance or marker: it focuses
    /// the app (`focus(on:)`), unless the taps' guard holds it
    /// (`mapTapActs`), when it does nothing. Jump, alerts and keys call
    /// `focus(on:)` and are not held.
    func tapApp(_ appID: String) {
        guard mapTapActs() else { return }
        focus(on: appID)
    }

    /// A tap on a card on the open sheet, at any level: on the card the
    /// camera rests framed at, nothing, so a link in its notes is followed
    /// and nothing else moves; else it frames the card (`frameCard`), unless
    /// the taps' guard holds it (`mapTapActs`). A tap that does nothing is
    /// not recorded as acting.
    func tapCard(_ role: SystemRole) {
        guard let id = farcastCards[role]?.appID else { return }
        if let sent, sent.level == .card(id), rests(at: sent.camera) { return }
        guard mapTapActs() else { return }
        frameCard(role)
    }

    /// A tap or click on an instance's FarCast button in its header row: it
    /// opens or closes the instance's menu (`toggleFarCast`), unless the
    /// taps' guard holds it (`mapTapActs`), so the second tap of a double
    /// tap does not close the menu the first opened. The button's VoiceOver
    /// default action and its context menu's first item call
    /// `toggleFarCast` and are not held.
    func tapFarCastButton(_ instance: String) {
        guard mapTapActs() else { return }
        toggleFarCast(instance)
    }

    func clearFocus() {
        focus = nil
    }

    /// A tap on bare map: nothing stays focused, and FarCast's menu closes.
    func tapGround() {
        clearFocus()
        closeFarCast()
    }

    /// Esc: with the palette open, closes it and does nothing else. Then,
    /// with FarCast's menu open, closes it and does nothing else, but for
    /// gliding a camera left past the world's foot back inside. Otherwise
    /// it goes out one level, and nothing stays focused: from an app to its
    /// repo, then to its instance, then to the whole world, skipping a level
    /// the screen already shows whole. A drag under way ends first, where it
    /// stands, so the level is judged on the map as it stays. It flies to
    /// `escapeLevel()`, so no press zooms in, except to frame the whole
    /// world. Where the camera rests is a flight's goal, so presses quicker
    /// than the flights go on from where the last one is going.
    func escape() {
        if isPalettePresented {
            isPalettePresented = false
            return
        }
        if farcastSurface != nil {
            closeFarCast()
            return
        }
        if let active = activeMove { endMove(active.item) }
        let level = escapeLevel()
        focus = nil
        fly(to: level)
    }

    /// Where Esc goes once neither the palette nor FarCast's menu is open.
    /// The levels form a ladder: the focused app, if there is one, then
    /// `outerLevels()`, the whole world last. A card and a sheet are never
    /// on it. Two scales are the same here to a part in a billion
    /// (`sameScale`).
    ///
    /// The camera is at a level where it rests at the level's own view
    /// (`view(of:)`), and where it rests where it was sent to the level
    /// (`fly(to:)`, `show(_:)`) though the level's view has moved since: a
    /// live read, a drop, a new HUD or window. Of two such levels, the
    /// outermost counts. From there Esc goes to the first level after it
    /// that the camera does not show whole and whose view is drawn no closer
    /// than the camera draws. Two levels' views can be drawn at the same
    /// scale: a repo's and its instance's, both held at the closest a fit
    /// draws (`CameraBounds.fitMaxScale`) on a large screen; an instance's
    /// and the whole world's, both at the farthest the camera goes
    /// (`Camera.scales`) on a small one. Esc still goes from the one to the
    /// other. Nothing comes after the whole world.
    ///
    /// Where the camera is at no level, moved by hand or with the focused
    /// app left behind, Esc goes to the first of `outerLevels()` that the
    /// camera does not show whole and whose view is drawn farther out than
    /// the camera draws.
    ///
    /// When there is none, the whole world. Framed already, nothing moves.
    /// Otherwise it is framed: the camera already shows it whole from a
    /// level, or the operator zoomed out past it or panned away from it, or
    /// it changed under a still camera.
    func escapeLevel() -> Target {
        let outer = outerLevels()
        var ladder = outer
        if let focus, index.apps[focus] != nil { ladder.insert(.app(focus), at: 0) }
        let views = ladder.map(view(of:))
        var at = views.lastIndex { $0.map(rests(at:)) ?? false }
        if let sent, rests(at: sent.camera), let i = ladder.firstIndex(of: sent.level) { at = max(at ?? i, i) }
        let same = camera.scale * Self.sameScale
        if let at {
            return ladder.indices.dropFirst(at + 1).first { i in
                guard !showsWhole(ladder[i]), let goal = views[i] else { return false }
                return goal.scale <= camera.scale + same
            }.map { ladder[$0] } ?? .world
        }
        return outer.first { level in
            guard !showsWhole(level), let goal = view(of: level) else { return false }
            return goal.scale < camera.scale - same
        } ?? .world
    }

    /// Where flying to `target` lands: its fitted view, brought inside
    /// `bounds`, which leaves it as it is on any screen with room for the
    /// fit's margin.
    func view(of target: Target) -> Camera? {
        fitted(target).map(bounds.clamped)
    }

    /// Whether the camera rests at `view`: the same scale, to a part in a
    /// billion, and the same centre, to a hundredth of a point on screen.
    func rests(at view: Camera) -> Bool {
        Self.camera(camera, restsAt: view)
    }

    /// Whether `camera` rests at `view`, by `rests(at:)`'s tolerances.
    static func camera(_ camera: Camera, restsAt view: Camera) -> Bool {
        abs(view.scale - camera.scale) <= camera.scale * sameScale
            && hypot(view.center.x - camera.center.x, view.center.y - camera.center.y) * camera.scale <= 0.01
    }

    /// The app that is active at `camera`, a camera the map is drawn at:
    /// the focused app, where `camera` is its view (`view(of:)`), by
    /// `rests(at:)`'s tolerances, so at one to one, where its panel fills the
    /// viewport and the HUD floats over its page. It is drawn with no
    /// corners, border or title bar. Nil where there is none, mid-flight to
    /// it included.
    func activeApp(at camera: Camera) -> String? {
        guard let focus, let view = view(of: .app(focus)), Self.camera(camera, restsAt: view) else { return nil }
        return focus
    }

    /// How far apart two scales may be, as a share of the camera's, and
    /// still be the same to Esc: a part in a billion, far more than a wheel
    /// notch in and back out leaves.
    static let sameScale = 1e-9

    /// What Esc goes out to, nearest first: the focused app's repo and
    /// instance; with no app focused, the repo under the free centre, if
    /// any, and the instance there or nearest to it; then the whole world.
    func outerLevels() -> [Target] {
        let group: String?, instance: String?
        if let focus, index.apps[focus] != nil {
            group = index.groupOfApp[focus]
            instance = index.instanceID(ofApp: focus)
        } else {
            let centre = camera.world(bounds.freeCentre, in: viewport)
            group = groupOrder.first { geometry.groups[$0.id]?.frame.contains(centre) ?? false }?.id
            instance = geometry.instance(nearest: centre)
        }
        return [group.map(Target.group), instance.map(Target.instance), .world].compactMap { $0 }
    }

    /// Whether the camera, where it rests, shows all of `target`: drawn
    /// inside the part of the viewport the HUD leaves free, give or take 2
    /// points.
    func showsWhole(_ target: Target) -> Bool {
        guard let frame = frame(of: target) else { return true }
        return bounds.free.insetBy(dx: -2, dy: -2).contains(camera.screen(frame, in: viewport))
    }

    /// Opens what an alert is about: a component's card is opened on its
    /// instance's sheet, ringed in the alert's colour, and the focus stays
    /// as it was; any other app is focused; an instance or a device is
    /// framed, and nothing stays focused. All but a component's close
    /// FarCast's menu as they fly.
    func open(_ alert: WorldAlert) {
        alertCursor = alert.id
        switch alert.subject {
        case .app(let id):
            if openCard(id, viaAlert: true) { return }
            focus(on: id)
        case .instance(let id):
            focus = nil
            fly(to: .instance(id))
        case .device(let id):
            focus = nil
            fly(to: .device(id))
        }
    }

    /// Space: the alert after the one last opened, round and round. If that
    /// one is gone, the most urgent.
    func openNextAlert() {
        guard !alerts.isEmpty else { return }
        let last = alertCursor.flatMap { id in alerts.firstIndex { $0.id == id } }
        open(alerts[last.map { ($0 + 1) % alerts.count } ?? 0])
    }

    func alert(for appID: String) -> WorldAlert? {
        alertByApp[appID]
    }

    // MARK: - Arranging

    /// Where `item` is arranged: a group's origin cell, an app's offset from
    /// its group's.
    func position(of item: Movable) -> Arrangement.Cell {
        switch item {
        case .group(let id): arrangement.groupOrigins[id] ?? .zero
        case .app(let id): arrangement.appOffsets[id] ?? .zero
        }
    }

    /// A drag on `item`'s handle began at `point`, in viewport coordinates.
    /// Returns whether the move starts: not during a pinch.
    @discardableResult
    func beginMove(_ item: Movable, at point: CGPoint) -> Bool {
        // A gesture closes the settle window.
        settleStart = nil
        if let active = activeMove, active.item != item { endMove(active.item) }
        guard zoomAnchor == nil, !pinchInterrupted else { return false }
        // Taking hold of something stops the map, as grabbing the map does.
        land()
        let start = position(of: item)
        let held = camera(at: Date()).world(point, in: viewport)
        let corner = grid(of: item).map { $0.rect(cell(of: item, at: start)).origin } ?? held
        activeMove = (item, start, CGSize(width: held.x - corner.x, height: held.y - corner.y), arrangement.hasConflicts(for: world))
        return true
    }

    /// The pointer moved to `point`: the item follows it by whole cells, the
    /// cell its panel's top-left corner is nearest, keeping the place it was
    /// taken by under the pointer — as the camera is drawn, mid-flight
    /// included — whatever the camera does meanwhile. A drag never moves its
    /// own instance's grid, so where the pointer is never feeds back.
    func move(_ item: Movable, to point: CGPoint) {
        guard let active = activeMove, active.item == item, let grid = grid(of: item) else { return }
        let held = camera(at: Date()).world(point, in: viewport)
        let cell = grid.cell(nearest: CGPoint(x: held.x - active.grab.width, y: held.y - active.grab.height))
        let position = position(for: item, cell: cell)
        guard position != self.position(of: item) else { return }
        set(item, position)
        rebuild()
    }

    /// The drag ended, was cancelled, or lost its handle. A drop that would
    /// put two apps on one cell, make two groups' cells overlap, or put an
    /// instance's rows in the one above is refused: the item goes back where
    /// it was. A conflict that was there before the drag does not refuse it.
    ///
    /// The camera is held to the world's bounds only once the drag ends: the
    /// world grows and shrinks under a drag, and a camera that followed it
    /// would carry the item under the pointer with it. A drop that leaves the
    /// camera outside glides it back inside.
    func endMove(_ item: Movable) {
        guard let active = activeMove, active.item == item else { return }
        activeMove = nil
        if !active.hadConflicts, arrangement.hasConflicts(for: world) {
            set(item, active.start)
            rebuild()
        }
        // Saved on top of what the store holds, so another window's moves
        // since are kept: whatever this window placed that the store lacks,
        // and the whole instance the drop happened in, as this window shows
        // it. If that would make the stored layout overlap — another window
        // dropped something on the same spot — this window's layout, the
        // one the operator just looked at, is saved whole.
        if let store {
            var saved = store.load() ?? arrangement
            for (id, origin) in arrangement.groupOrigins where saved.groupOrigins[id] == nil { saved.groupOrigins[id] = origin }
            for (id, offset) in arrangement.appOffsets where saved.appOffsets[id] == nil { saved.appOffsets[id] = offset }
            let appID: String? = if case .app(let id) = item { id } else { nil }
            let groupID: String? = switch item {
            case .group(let id): id
            case .app(let id): index.groupOfApp[id]
            }
            if let instanceID = groupID.flatMap({ index.instanceOfGroup[$0] }), let instance = index.instances[instanceID] {
                for group in instance.groups {
                    saved.groupOrigins[group.id] = arrangement.groupOrigins[group.id]
                    for app in group.apps { saved.appOffsets[app.id] = arrangement.appOffsets[app.id] }
                }
            } else if let appID {
                saved.appOffsets[appID] = arrangement.appOffsets[appID]
            }
            store.save(saved.hasConflicts(for: world) ? arrangement : saved)
        }
        // The cards measured again under the drag left the camera to the
        // drop: a resting level is framed again with them.
        if settleOwesTheCamera {
            settleOwesTheCamera = false
            if !reframeResting(endingFlight: false) { keepInBounds(gliding: true) }
        } else {
            keepInBounds(gliding: true)
        }
    }

    /// Puts a move back where it started, without saving. Whoever cancels
    /// it moves the camera: a new viewport frames or anchors it, a pinch
    /// takes hold of it.
    func cancelMove() {
        guard let active = activeMove else { return }
        activeMove = nil
        settleOwesTheCamera = false
        set(active.item, active.start)
        rebuild()
        keepInBounds()
    }

    /// The grid `item`'s cells are counted in: its instance's.
    private func grid(of item: Movable) -> WorldGeometry.Grid? {
        let group: String? = switch item {
        case .group(let id): id
        case .app(let id): index.groupOfApp[id]
        }
        return group.flatMap { index.instanceOfGroup[$0] }.flatMap { geometry.grids[$0] }
    }

    /// The cell `item` stands on with its arranged position at `position`:
    /// a group's origin is already a cell of its grid, an app's offset is
    /// counted from its group's origin.
    private func cell(of item: Movable, at position: Arrangement.Cell) -> Arrangement.Cell {
        guard case .app(let id) = item, let group = index.groupOfApp[id],
              let origin = arrangement.groupOrigins[group] else { return position }
        return origin + position
    }

    /// The arranged position that puts `item` on `cell`.
    private func position(for item: Movable, cell: Arrangement.Cell) -> Arrangement.Cell {
        guard case .app(let id) = item, let group = index.groupOfApp[id],
              let origin = arrangement.groupOrigins[group] else { return cell }
        return cell - origin
    }

    public func resetArrangement() {
        arrangement = .standard(for: world)
        rebuild()
        keepInBounds()
        store?.clear()
    }

    private func set(_ item: Movable, _ position: Arrangement.Cell) {
        switch item {
        case .group(let id): arrangement.groupOrigins[id] = position
        case .app(let id): arrangement.appOffsets[id] = position
        }
    }

    /// Where everything is drawn, again, the open FarCast sheet with it,
    /// so it follows its wall. It leaves the camera where it is: each
    /// caller keeps the camera inside the new bounds, except a drag's
    /// moves, which leave that to the drop (`endMove`).
    private func rebuild() {
        geometry = WorldGeometry(world: world, index: index, arrangement: arrangement, metrics: metrics)
        routes = Router.routes(world: world, index: index, geometry: geometry)
        worldViewMemo = nil
        nameRooms = MarkerNamePlace.rooms(geometry: geometry, routes: routes)
        placeSheet()
        noteCurrentInstance()
        // A live read or a drop can move the app filling the screen from
        // under a camera that stays.
        noteFullScreen()
    }

    /// The map laid out for `metrics`: everything drawn again at those
    /// sizes, the arrangement's cells unchanged, the open sheet laid out at
    /// the new width with the heights its cards have, each at the new
    /// measure where it was measured there, else at the last measure it was
    /// measured at (`placeSheet`). It measures no card and leaves the camera
    /// where it is: a new viewport frames or anchors it itself, by where it
    /// rested before, and decides when cards are measured
    /// (`viewportChanged`). Nothing is laid out again for the sizes it
    /// already has.
    private func layOut(for metrics: MapMetrics) {
        guard metrics != self.metrics else { return }
        self.metrics = metrics
        rebuild()
    }

    // MARK: - FarCast's menu on the map

    /// The button, F and the strip's chip: opens `instance`'s menu, closing
    /// any other, and flies to it (`sheetView`), as Jump's FarCast row
    /// does; or closes it, which leaves the camera where it is, but for
    /// gliding a camera on the part of the sheet past the world back inside
    /// (`closeFarCast`).
    public func toggleFarCast(_ instance: String) {
        if farcastSurface?.instance == instance {
            closeFarCast()
        } else {
            openSheet(FarCastOpen(instance: instance, target: nil, viaAlert: false))
            if farcastSurface?.instance == instance { fly(to: .farcast(instance)) }
        }
    }

    /// Opens `instance`'s menu, closing any other, targeted at `role`'s
    /// card, and flies to that card. An alert's (`viaAlert`) gives the card
    /// the alert's ring.
    func openFarCast(_ instance: String, at role: SystemRole?, viaAlert: Bool) {
        openSheet(FarCastOpen(instance: instance, target: role, viaAlert: viaAlert))
        guard farcastSurface?.instance == instance, let role, let id = farcastCards[role]?.appID else { return }
        farcastFocusRequests += 1
        fly(to: .card(id))
    }

    /// Opens the card of the component `appID` on its instance's sheet
    /// (`openFarCast`). False, and nothing done, for an app that is not one
    /// of FarCast's components.
    @discardableResult
    private func openCard(_ appID: String, viaAlert: Bool) -> Bool {
        guard let role = index.apps[appID]?.system, let instance = index.instanceID(ofApp: appID) else { return false }
        openFarCast(instance, at: role, viaAlert: viaAlert)
        return true
    }

    /// The lines the open sheet's card lifts on the map (the spec's §4.7):
    /// the hovered card's, else the targeted card's. Every other line dims.
    /// Empty, which leaves every line as it is, while no card is hovered or
    /// targeted, or for a card that lifts none. Nil while the menu is
    /// closed, when the focus's emphasis holds.
    var liftedLines: Set<String>? {
        guard let surface = farcastSurface else { return nil }
        guard let role = hoveredCard ?? surface.target else { return [] }
        return glances[surface.instance]?.lifted(role).lines ?? []
    }

    /// The apps the open sheet's hovered or targeted card outlines in
    /// stopped grey: TechnoCore's, its instance's stopped applications.
    var liftedApps: Set<String> {
        guard let surface = farcastSurface, let role = hoveredCard ?? surface.target else { return [] }
        return glances[surface.instance]?.lifted(role).apps ?? []
    }

    /// Sets the card a pointer is over (`FarCastSheetLayer.hovered`): only
    /// to a card on the open sheet, nil otherwise, and only where that
    /// differs from the one set, so a pointer moving over one card, or a
    /// sheet moving under a still one, writes nothing.
    func hover(_ role: SystemRole?) {
        let role = role.flatMap { farcastCards[$0] == nil ? nil : $0 }
        if hoveredCard != role { hoveredCard = role }
    }

    /// Frames a card on the open sheet: targets it, not by an alert, and
    /// flies to it (`cardView`). A tap on a card (`tapCard`) and VoiceOver's
    /// default action on it.
    func frameCard(_ role: SystemRole) {
        guard var surface = farcastSurface, let id = farcastCards[role]?.appID else { return }
        surface.target = role
        surface.viaAlert = false
        farcastSurface = surface
        farcastFocusRequests += 1
        fly(to: .card(id))
    }

    /// A link in a FarCast card's notes, or its "Show <name>" (the spec's
    /// §14.8): closes the menu, then focuses the app it names, or frames
    /// the device. False, and nothing done, for a URL that names neither
    /// (`SystemSummary.target(of:)`) or names something not in the world.
    @discardableResult
    func follow(_ url: URL) -> Bool {
        guard let (kind, id) = SystemSummary.target(of: url) else { return false }
        if kind == "app" {
            guard index.apps[id] != nil else { return false }
            closeFarCast()
            focus(on: id)
        } else {
            guard index.devices[id] != nil else { return false }
            closeFarCast()
            fly(to: .device(id))
        }
        return true
    }

    /// Closes the menu, its target and its hover with it. A camera that was
    /// on the part of the sheet hanging past the world glides back inside
    /// the world's bounds: the one camera move a close makes. During a
    /// drag, the drop does that.
    func closeFarCast() {
        guard farcastSurface != nil else { return }
        farcastSurface = nil
        farcastSheet = nil
        farcastCards = [:]
        hoveredCard = nil
        forgetCardHeights()
        noteCurrentInstance()
        if activeMove == nil { keepInBounds(gliding: true) }
    }

    /// Opens `surface`, closing any other; the camera stays, but for a
    /// camera on another instance's sheet, which glides inside the new
    /// reach.
    private func openSheet(_ surface: FarCastOpen) {
        guard index.instances[surface.instance] != nil else { return }
        let switching = farcastSurface.map { $0.instance != surface.instance } ?? false
        if switching {
            forgetCardHeights()
            hoveredCard = nil
        }
        farcastSurface = surface
        writeCards()
        noteCurrentInstance()
        if switching, activeMove == nil { keepInBounds(gliding: true) }
    }

    /// The open sheet's cards: what each says, and its height at the
    /// current measure, measured once while the sheet is open; then the
    /// sheet laid out.
    private func writeCards() {
        guard let surface = farcastSurface, let glance = glances[surface.instance] else { return }
        var cards: [SystemRole: FarCastCardText] = [:]
        for component in glance.components {
            guard let id = component.appID, let app = index.apps[id],
                  let text = FarCastCardText(app: app, model: self, glance: glance) else { continue }
            cards[component.role] = text
        }
        farcastCards = cards
        measureCards()
        placeSheet()
    }

    /// What a card's height is measured at now (`CardMeasure`): the map's
    /// panel width, and the side safe areas (`cardSides`).
    var currentCardMeasure: CardMeasure {
        CardMeasure(width: metrics.panel.width, leading: cardSides.leading, trailing: cardSides.trailing)
    }

    /// Measures each card on the open sheet, in the sheet's order, that has
    /// no height at the current measure, once (`measureCard`, or as it is
    /// drawn, `FarCastCard.height`).
    private func measureCards() {
        let measure = currentCardMeasure
        let sides = EdgeInsets(top: 0, leading: measure.leading, bottom: 0, trailing: measure.trailing)
        for role in FarCastSheet.order {
            guard let id = farcastCards[role]?.appID, cardHeights[id]?[measure] == nil, let app = index.apps[id] else { continue }
            cardHeights[id, default: [:]][measure] = measureCard?(app, measure)
                ?? FarCastCard.height(app: app, model: self, palette: .standard, width: measure.width, sides: sides)
            lastCardMeasure[id] = measure
        }
    }

    /// Forgets every card's height: on a close, on switching instance and
    /// for a new world.
    private func forgetCardHeights() {
        cardHeights = [:]
        lastCardMeasure = [:]
    }

    /// Lays the open sheet out over its instance's wall as it stands now,
    /// its cards the map's panel width wide.
    private func placeSheet() {
        guard let surface = farcastSurface, let territory = geometry.territories[surface.instance] else {
            if farcastSheet != nil {
                farcastSheet = nil
                noteCurrentInstance()
            }
            return
        }
        // Each card's height at the current measure, which it then last
        // had, else at the measure it last had a height at: during a live
        // resize, the heights it was last drawn with.
        let measure = currentCardMeasure
        var heights: [SystemRole: CGFloat] = [:]
        for (role, card) in farcastCards {
            let measured = cardHeights[card.appID]
            if let height = measured?[measure] {
                heights[role] = height
                lastCardMeasure[card.appID] = measure
            } else {
                heights[role] = lastCardMeasure[card.appID].flatMap { measured?[$0] }
            }
        }
        let sheet = FarCastSheet(
            instance: surface.instance, territory: territory.frame, cardWidth: metrics.panel.width, heights: heights, metrics: geometry.metrics
        )
        guard sheet != farcastSheet else { return }
        farcastSheet = sheet
        // A sheet that grew over the camera's centre, or shrank off it,
        // changes the instance the camera is over, though it rests.
        noteCurrentInstance()
    }

    // MARK: - Search

    struct SearchResult: Identifiable, Hashable {
        let id: String
        let title: String
        let detail: String
        let symbol: String
        let target: Target
        /// The alert the row opens (`go(to:)`), where it is an alert's.
        var alertID: String? = nil
        /// The head of the section the row is in, which the palette draws
        /// over the section's first row and nothing selects; empty for
        /// rows found by a query, which have no sections.
        var section: String = ""
    }

    /// How many rows of applications and FarCast menus ⌘K's palette lists
    /// with nothing typed, the sections' heads not counted, and how many
    /// rows a query finds.
    static let paletteRows = 8

    /// ⌘K's rows for `query`, every word of which a row's title or detail
    /// must hold: each instance; its repos and applications; its FarCast
    /// menu, said by its most urgent signal, else how many components run;
    /// and each of FarCast's components, by its name, its role's words and
    /// its own word ("storage sealed", "running"). No more than
    /// `paletteRows`.
    ///
    /// With no query, in sections (`SearchResult.section`): first, where
    /// the palette was opened from the alerts' pill, "Alerts", each alert,
    /// most urgent first; then, while FarCast's menu is open, "Cards in
    /// FarCast, <instance>", its sheet's cards in their order. Both lie
    /// outside the `paletteRows`. Then the instance in view, "In view:
    /// <instance>", with its FarCast menu and its applications, then each
    /// other instance in the world's order, under its name, the same way:
    /// these cut to `paletteRows` rows. So where the app strip is not
    /// drawn, the palette starts where the strip did: the instance in view,
    /// its FarCast menu first.
    func search(_ query: String) -> [SearchResult] {
        let words = query.lowercased().split(separator: " ").map(String.init)
        guard !words.isEmpty else { return sections() }
        var results: [SearchResult] = []
        for instance in world.instances {
            let name = Display.name(instance.id)
            results.append(SearchResult(
                id: "instance:\(instance.id)", title: name,
                // The same words as the instance's label: both parts, or
                // what was not read, never a share made into a whole.
                detail: "instance · \(Format.spending(instance.spending))",
                symbol: "square.dashed", target: .instance(instance.id)
            ))
            for group in instance.groups where !group.isSystem {
                let groupName = Display.name(group.namespace)
                results.append(SearchResult(
                    id: "group:\(group.id)", title: groupName,
                    detail: "\(name) · \(Display.name(group.source))", symbol: "folder", target: .group(group.id)
                ))
                for app in group.apps {
                    results.append(SearchResult(
                        id: "app:\(app.id)", title: Display.name(app.name),
                        detail: "\(name) · \(groupName) · \(Display.name(app.role))",
                        symbol: "app", target: .app(app.id)
                    ))
                }
            }
            guard let glance = glances[instance.id] else { continue }
            let says = glance.top?.phrase ?? (glance.wasRead ? glance.summary : "not read yet")
            results.append(SearchResult(
                id: "farcast:\(instance.id)", title: "FarCast",
                detail: "\(name) · \(says)", symbol: "gearshape.2.fill", target: .farcast(instance.id)
            ))
            for component in glance.components {
                guard let appID = component.appID else { continue }
                results.append(SearchResult(
                    id: "card:\(appID)", title: SystemGlance.name(component.role),
                    detail: "\(name) · FarCast · \(SystemGlance.roleLine(component.role)) · \(component.word)",
                    symbol: SystemGlance.symbol(component.role), target: .card(appID)
                ))
            }
        }
        return Array(results.filter { result in
            let text = "\(result.title) \(result.detail)".lowercased()
            return words.allSatisfy(text.contains)
        }.prefix(Self.paletteRows))
    }

    /// ⌘K's rows with nothing typed, in sections (`search`).
    private func sections() -> [SearchResult] {
        var extra: [SearchResult] = []
        if paletteShowsAlerts {
            for alert in alerts {
                extra.append(SearchResult(
                    id: "alert:\(alert.id)", title: Display.message(alert.title), detail: alert.severity.rawValue,
                    symbol: AlertBar.symbol(alert.kind), target: Self.target(of: alert.subject), alertID: alert.id, section: "Alerts"
                ))
            }
        }
        if let open = farcastSurface?.instance, let glance = glances[open] {
            let name = Display.name(open)
            for role in FarCastSheet.order {
                guard let component = glance.components.first(where: { $0.role == role }), let appID = component.appID else { continue }
                extra.append(SearchResult(
                    id: "card:\(appID)", title: SystemGlance.name(role),
                    detail: "\(name) · FarCast · \(SystemGlance.roleLine(role)) · \(component.word)",
                    symbol: SystemGlance.symbol(role), target: .card(appID), section: "Cards in FarCast, \(name)"
                ))
            }
        }
        let inView = currentInstanceID
        let instances = world.instances.filter { $0.id == inView } + world.instances.filter { $0.id != inView }
        var rows: [SearchResult] = []
        for instance in instances {
            let name = Display.name(instance.id)
            let section = instance.id == inView ? "In view: \(name)" : name
            if let glance = glances[instance.id] {
                let says = glance.top?.phrase ?? (glance.wasRead ? glance.summary : "not read yet")
                rows.append(SearchResult(
                    id: "farcast:\(instance.id)", title: "FarCast",
                    detail: "\(name) · \(says)", symbol: "gearshape.2.fill", target: .farcast(instance.id), section: section
                ))
            }
            for group in instance.groups where !group.isSystem {
                let groupName = Display.name(group.namespace)
                for app in group.apps {
                    rows.append(SearchResult(
                        id: "app:\(app.id)", title: Display.name(app.name),
                        detail: "\(name) · \(groupName) · \(Display.name(app.role))",
                        symbol: "app", target: .app(app.id), section: section
                    ))
                }
            }
        }
        return extra + rows.prefix(Self.paletteRows)
    }

    /// Where an alert about `subject` points the camera.
    private static func target(of subject: AlertSubject) -> Target {
        switch subject {
        case .app(let id): .app(id)
        case .instance(let id): .instance(id)
        case .device(let id): .device(id)
        }
    }

    /// Goes where a ⌘K row says. An alert's row opens its alert
    /// (`open(_:)`). A component's row opens its card on its instance's
    /// sheet; a FarCast row opens that sheet, if it is closed, and frames
    /// it; any other closes FarCast's menu as it flies.
    func go(to result: SearchResult) {
        isPalettePresented = false
        if let id = result.alertID {
            if let alert = alerts.first(where: { $0.id == id }) { open(alert) }
            return
        }
        switch result.target {
        case .app(let id):
            focus(on: id)
        case .card(let id):
            openCard(id, viaAlert: false)
        case .farcast(let id):
            if farcastSurface?.instance != id { openSheet(FarCastOpen(instance: id, target: nil, viaAlert: false)) }
            fly(to: .farcast(id))
        case .world, .instance, .group, .device:
            fly(to: result.target)
        }
    }

    // MARK: - Hosts

    /// What a host's lines say about it, strongest evidence first.
    enum HostTone {
        /// FatLine counted traffic to it.
        case used
        /// Refused at the wall; nothing ever crossed.
        case refused
        /// Only decided-but-not-built lines reach it.
        case planned
        /// Declared, and no use counted: never used where the network was
        /// read, its use not read where it was not.
        case declared
        /// No line reaches it at all.
        case unconnected
    }
}

private extension CGSize {
    static func - (a: CGSize, b: CGSize) -> CGSize {
        CGSize(width: a.width - b.width, height: a.height - b.height)
    }
}

/// How the HUD is laid out: regular on an iPad and the Mac; compact on a
/// phone upright and in a narrow split, the HUD taking more of the screen;
/// short on a phone on its side, its alerts in the top bar.
nonisolated enum HUDLayout: Hashable, Sendable {
    case regular
    case compact
    case short
}

/// The two widgets along the HUD's foot, in the compact and regular
/// layouts, that fold to a bar as tall as a title row, keeping their width
/// and their foot (`WorldModel.widgetExpanded`): the Connections legend
/// and the minimap. The short layout has neither.
nonisolated enum HUDWidget: Hashable, Sendable, CaseIterable {
    case legend
    case minimap
}

/// Keeps the operator's arrangement on this device. ADR 0021 gives layout
/// state to the FarSight server; this is the stand-in until that server
/// exists. One arrangement for every instance of a source: it keeps the
/// places of groups the world no longer shows, so an instance that comes
/// back finds its layout.
///
/// Each source has its own key, so a real instance named like a fixture
/// instance never inherits the fixture's places. The keys are those of the
/// arrangement in cells: a layout kept in world units, under the keys
/// before them, is not read again.
public struct ArrangementStore {
    private let defaults: UserDefaults
    public let source: World.Source

    public init(defaults: UserDefaults = .standard, source: World.Source = .fixture) {
        self.defaults = defaults
        self.source = source
    }

    /// The key each source's arrangement is kept under.
    public static func key(for source: World.Source) -> String {
        switch source {
        case .fixture: "farsight.arrangement.v3"
        case .live: "farsight.arrangement.live.v2"
        }
    }

    /// The store for `source`, in the same defaults.
    func `for`(_ source: World.Source) -> ArrangementStore {
        ArrangementStore(defaults: defaults, source: source)
    }

    func load() -> Arrangement? {
        defaults.data(forKey: Self.key(for: source)).flatMap { try? JSONDecoder().decode(Arrangement.self, from: $0) }
    }

    func save(_ arrangement: Arrangement) {
        if let data = try? JSONEncoder().encode(arrangement) { defaults.set(data, forKey: Self.key(for: source)) }
    }

    func clear() {
        defaults.removeObject(forKey: Self.key(for: source))
    }
}
