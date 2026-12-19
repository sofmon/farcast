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
    /// `focus(on:)` never focuses one of FarCast's components.
    public var focus: String?
    public var filter: ConnectionFilter = .all
    var isPalettePresented = false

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
    /// Measures a card's reference height: its page's, title bar not
    /// included, in layout points at one to one in the page's 1120-point
    /// width (`FarCastSheet.cardHeight`). Nil measures it as the card is
    /// drawn (`FarCastCard.referenceHeight`); tests set it, so their
    /// numbers are the spec's.
    @ObservationIgnored var measureCard: ((Application) -> CGFloat)?
    /// The open sheet's reference heights, by app id: measured once while
    /// it is open, and again for each new world.
    @ObservationIgnored private var cardHeights: [String: CGFloat] = [:]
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
        didSet { noteHeaderRowHUD() }
    }
    /// The views that report each `hudRegions` name (`HUDRegion`), by the
    /// token each holds, with the frame each last reported.
    @ObservationIgnored private var regionReports: [String: [UUID: CGRect]] = [:]

    /// Records that the view holding `token` reports `frame` under `name`
    /// in `hudRegions`, or, with nil, that it has gone. Several views
    /// report under one name, one at a time, and one that comes can report,
    /// even the very frame, before the one it replaces goes: on a resize
    /// across the alerts' switch from titles to icons, the titles' row
    /// reports the icons' frame, then the icons' row does, then the titles'
    /// row goes. So a view that goes clears the name only where no other
    /// view still reports under it, and otherwise leaves it that one's
    /// frame.
    func report(_ name: String, token: UUID, frame: CGRect?) {
        regionReports[name, default: [:]][token] = frame
        if let frame {
            hudRegions[name] = frame
        } else {
            hudRegions[name] = regionReports[name]?.values.first
            if regionReports[name]?.isEmpty == true { regionReports[name] = nil }
        }
    }

    /// Where the map's viewport is, in global coordinates.
    @ObservationIgnored var viewportFrame: CGRect = .zero {
        didSet { noteHeaderRowHUD() }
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
    /// The drag that is moving a group or an app: what, from where, where on
    /// it the pointer took hold (in world units), and whether the world had a
    /// conflict before it began, so a drop is refused only for one it causes.
    @ObservationIgnored private var activeMove: (item: Movable, start: CGPoint, grab: CGSize, hadConflicts: Bool)?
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
    static let compactInsets = ViewportInsets(top: 64, leading: 8, bottom: 190, trailing: 8)

    struct Flight: Equatable {
        let id: Int
        let path: CameraFlight
        let start: Date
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
        let standard = Arrangement.standard(for: world)
        let arrangement = store?.load()?.completed(for: world, from: standard) ?? standard
        let geometry = WorldGeometry(world: world, index: index, arrangement: arrangement)
        self.world = world
        self.index = index
        self.arrangement = arrangement
        self.geometry = geometry
        self.routes = Router.routes(world: world, index: index, geometry: geometry)
        self.store = store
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
        if let focus, index.apps[focus] == nil || index.apps[focus]?.system != nil { self.focus = nil }
        rebuild()
        derive()
        if let surface = farcastSurface {
            if index.instances[surface.instance] == nil {
                closeFarCast()
            } else {
                cardHeights = [:]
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
    /// scroll past a limit stops at it.
    private func place(_ camera: Camera) {
        let camera = reach.clamped(camera)
        self.camera = camera
        cameraEpoch += 1
        noteCurrentInstance()
    }

    /// Stores the instance the camera is over (`currentInstanceID`).
    private func noteCurrentInstance() {
        let centre = camera.center
        let current = farcastSheet.flatMap { $0.frame.contains(centre) ? $0.instance : nil }
            ?? geometry.instance(nearest: centre)
        if current != currentInstanceID { currentInstanceID = current }
    }

    /// Brings the camera back inside `reach` after it changed under it: a
    /// new viewport, a new HUD, a new world or arrangement, FarCast's menu
    /// closing. A camera already inside is left alone, so nothing moves and
    /// no gesture is cut into. A flight under way is sent on, in its own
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

    /// The viewport's size, whenever it changes. The first time, the camera
    /// frames the whole world; after that, it is kept inside the bounds the
    /// new size gives.
    public func viewportChanged(to size: CGSize) {
        guard size.width > 0, size.height > 0, size != viewport else { return }
        viewport = size
        if !hasFramed, let whole = fitted(.world) {
            hasFramed = true
            place(whole)
        } else {
            keepInBounds()
        }
    }

    /// The HUD takes more of a narrow screen, and less of a short one. The
    /// camera is kept inside the bounds the new HUD gives.
    func layoutChanged(compact: Bool, short: Bool = false) {
        hudInsets = short ? Self.shortInsets : compact ? Self.compactInsets : Self.regularInsets
        keepInBounds()
    }

    static let shortInsets = ViewportInsets(top: 52, leading: 16, bottom: 104, trailing: 16)

    /// How wide a focused app is drawn on this screen.
    var focusedPanelWidth: CGFloat {
        guard viewport.width > 0, viewport.height > 0 else { return 0 }
        let panel = CGRect(origin: .zero, size: Metrics.panel)
        return Camera.fitting(panel, in: viewport, insets: hudInsets, margin: 12, maxScale: 1).scale * Metrics.panel.width
    }

    /// Narrower than this on screen, a panel shows a glance, not its app. A
    /// focused app is drawn at least this wide on any screen that has room
    /// for `leastFullPanelWidth` — every phone, and a Mac window no smaller
    /// than `WorldScreen.minimumWindow`. On a smaller one, a focused app is a
    /// glance: a panel is never drawn whole where its figures would be cut.
    var fullPanelWidth: CGFloat { max(min(320, focusedPanelWidth * 0.95), Self.leastFullPanelWidth) }

    /// The narrowest a panel or a FarCast card is drawn full, anywhere: a
    /// phone on its side. A card's 32-point title bar takes 128 world units
    /// there, 16 more than the 112 the card leaves it
    /// (`FarCastSheet.titleBar`), which the bottom of its page gives up.
    static let leastFullPanelWidth: CGFloat = 280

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

    /// The camera that shows `target`: an app as large as the screen
    /// allows, up to its own size; a FarCast card (`cardView`) and an open
    /// sheet (`sheetView`) by their own rules, which keep the sheet's
    /// header row clear of the top HUD; anything else the way the whole
    /// world is shown (`CameraBounds.fitting`). On any screen with
    /// room for the fit's margin each but a card and a sheet is inside
    /// `bounds`: what it shows lies inside the world, drawn at least as
    /// large as the whole world is. A card and a sheet are inside `reach`.
    func fitted(_ target: Target) -> Camera? {
        guard let rect = frame(of: target), viewport.width > 0, viewport.height > 0 else { return nil }
        switch target {
        case .app:
            return Camera.fitting(rect, in: viewport, insets: hudInsets, margin: 12, maxScale: 1)
        case .card:
            return cardView(rect)
        case .farcast(let id):
            return sheetView(rect, instance: id)
        case .world, .instance, .group, .device:
            return CameraBounds.fitting(rect, in: viewport, insets: hudInsets)
        }
    }

    /// A card's camera (the spec's §14.7): the whole card, fitted as an app
    /// is, where that draws it at least `fullPanelWidth` wide. Otherwise
    /// its head: the card as wide as the free area less 12 points a side,
    /// up to its own size, centred across it, its top 12 points under the
    /// free area's top; the rest lies below, for the operator to pan down
    /// to. Where even that is narrower than `fullPanelWidth`, the card
    /// stays a glance, as a focused app does. The card is put there as it
    /// is drawn, hung and at its depth (`farcastShift`), not where the map
    /// puts its world rect (`landing`). Then its instance's header row is
    /// kept clear of the top HUD (`clearOfTheHUD`): lowered under it where
    /// the whole card still ends 12 points above the free area's foot, or
    /// for a head, always, since the head's top still shows under the row;
    /// else raised off the screen's top, where the card's top stays under
    /// the HUD; else as it is.
    private func cardView(_ card: CGRect) -> Camera {
        let whole = Camera.fitting(card, in: viewport, insets: hudInsets, margin: 12, maxScale: 1)
        let free = bounds.free
        if card.width * whole.scale >= fullPanelWidth {
            let landed = landing(whole, sheetPoint: CGPoint(x: card.midX, y: card.midY))
            return clearOfTheHUD(landed, target: card) { $0.maxY <= free.maxY - 12 }
        }
        let scale = Camera(center: .zero, scale: min(1, (free.width - 24) / max(card.width, 1))).scale
        let head = Camera(
            center: CGPoint(
                x: card.midX - (free.midX - viewport.width / 2) / scale,
                y: card.minY - (free.minY + 12 - viewport.height / 2) / scale
            ),
            scale: scale
        )
        return clearOfTheHUD(landing(head, sheetPoint: CGPoint(x: card.midX, y: card.minY)), target: card) { _ in true }
    }

    /// An open sheet's camera, from its title row (the spec's §14.7): the
    /// sheet with its instance's header row over it, centred in the free
    /// area at the scale its cards turn full, where that fits the free area
    /// less 12 points a side; otherwise fitted as a group is. The sheet's
    /// own 60-unit sides are not held to the 12 points: they may run into
    /// them, as on an iPhone 393 points wide, and past them by at most 5 a
    /// side. The scale is chosen by the world's rects, the header band and
    /// the sheet; what is centred is what is drawn: the header row, from
    /// its button's top, and the sheet under it, hung and at its depth
    /// (`farcastShift`), from the sheet's drawn sides across. Then the
    /// header row is kept clear of the top HUD (`clearOfTheHUD`): where it
    /// stands behind the HUD, the camera is lowered so the row's top is 12
    /// points under the HUD's foot, at the same scale and centred across as
    /// before, however far down the sheet's foot then runs, past the free
    /// area's foot or behind the HUD's pieces at the screen's foot, for the
    /// operator to pan to: the row holds the button the sheet hangs from,
    /// so it is not left behind the HUD. Every lowered camera is taken, so
    /// the sheet's camera is never raised.
    private func sheetView(_ sheet: CGRect, instance: String) -> Camera? {
        guard let header = geometry.territories[instance]?.header else { return nil }
        let rect = sheet.union(CGRect(x: sheet.minX, y: header.minY, width: sheet.width, height: header.height))
        let free = bounds.free
        // A hair over, where the division rounds down, so no card is drawn
        // a glance at the scale that turns it full.
        var full = fullPanelWidth / Metrics.panel.width
        if Metrics.panel.width * full < fullPanelWidth { full = full.nextUp }
        let cards = rect.width - 2 * Metrics.groupInset.side
        let fitted = if cards * full <= free.width - 24, rect.height * full <= free.height - 24 {
            Camera(
                center: CGPoint(
                    x: rect.midX - (free.midX - viewport.width / 2) / full,
                    y: rect.midY - (free.midY - viewport.height / 2) / full
                ),
                scale: full
            )
        } else {
            CameraBounds.fitting(rect, in: viewport, insets: hudInsets)
        }
        let goal = fitted.screen(CGPoint(x: rect.midX, y: rect.midY), in: viewport)
        let centred = settled(fitted, at: goal) { camera in
            guard let row = self.farcastHeaderRow(at: camera), let drawn = self.drawn(sheetRect: sheet, at: camera) else { return nil }
            return CGPoint(x: drawn.midX, y: (row.lowerBound + drawn.maxY) / 2)
        }
        return clearOfTheHUD(centred, target: sheet) { _ in true }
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
        let height = FarCastButton.height(size: TerritoryLabel.size(at: camera.scale))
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
    /// (`topHUDFoot`):
    /// 1. with the row's top at or under H + 12 (`hudClearance`), or its
    ///    foot at or above the viewport's top, wholly off it, the camera as
    ///    it is;
    /// 2. else lowered, panned down at its scale so the row's top lands on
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
    private func clearOfTheHUD(_ camera: Camera, target: CGRect, fits: (CGRect) -> Bool) -> Camera {
        guard let row = farcastHeaderRow(at: camera) else { return camera }
        let clear = topHUDFoot + Self.hudClearance
        if row.lowerBound >= clear || row.upperBound <= 0 { return camera }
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
    /// area, the width its cards turn full at, and `reduceMotion`. The
    /// sheet's layer draws it so, and the cameras that frame a card or the
    /// sheet, and a zoom over it, land on it so. Nil with no sheet open or
    /// no viewport.
    func farcastShift(at camera: Camera) -> FarCastSheet.Shift? {
        guard let sheet = farcastSheet, let band = geometry.territories[sheet.instance]?.header,
              viewport.width > 0, viewport.height > 0 else { return nil }
        let size = TerritoryLabel.size(at: camera.scale)
        return FarCastSheet.shift(
            sheet: camera.screen(sheet.frame, in: viewport), band: camera.screen(band, in: viewport), scale: camera.scale,
            typeSize: size, buttonHeight: FarCastButton.height(size: size), fullWidth: fullPanelWidth, free: bounds.free,
            reduceMotion: reduceMotion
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
            sheet, camera: camera, viewport: viewport, fullWidth: fullPanelWidth, header: headerRows[sheet.instance], shift: shift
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
    /// card or a sheet keeps it.
    public func fly(to target: Target) {
        switch target {
        case .card, .farcast: break
        case .world, .instance, .group, .app, .device: closeFarCast()
        }
        guard let goal = fitted(target) else { return }
        fly(to: goal, style: .arc)
        sent = (target, camera)
    }

    /// Puts the camera on `target` at once, without flying. It never closes
    /// FarCast's menu.
    public func show(_ target: Target) {
        guard let goal = fitted(target) else { return }
        flight = nil
        place(goal)
        sent = (target, camera)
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
        flight = Flight(id: id, path: path, start: now)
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

    /// The running apps that would show live at `camera`. Only web tiles
    /// are budgeted: FarCast's components have no panel, and an
    /// illustrative app has no UI to run. An app wholly under the open
    /// FarCast sheet is not live: nothing of it shows.
    func liveApps(at camera: Camera) -> Set<String> {
        let sheet = farcastSheet?.frame
        let running = geometry.apps.filter { id, rect in
            guard let app = index.apps[id], app.state == .running, !app.isIllustrative,
                  sheet?.contains(rect) != true else { return false }
            return true
        }
        return LiveBudget.live(
            running,
            camera: camera,
            viewport: viewport,
            focus: focus,
            minimumWidth: min(LiveBudget.minimumWidth, focusedPanelWidth * 0.95)
        )
    }

    // MARK: - Focus and alerts

    /// Focuses an app and flies to it, which closes FarCast's menu. A
    /// component is never focused: its card is opened on its instance's
    /// sheet instead, and the focus stays as it was.
    public func focus(on appID: String) {
        if openCard(appID, viaAlert: false) { return }
        focus = appID
        fly(to: .app(appID))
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
        abs(view.scale - camera.scale) <= camera.scale * Self.sameScale
            && hypot(view.center.x - camera.center.x, view.center.y - camera.center.y) * camera.scale <= 0.01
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

    func position(of item: Movable) -> CGPoint {
        switch item {
        case .group(let id): arrangement.groupOrigins[id] ?? .zero
        case .app(let id): arrangement.appOffsets[id] ?? .zero
        }
    }

    /// A drag on `item`'s handle began at `point`, in viewport coordinates.
    /// Returns whether the move starts: not during a pinch.
    @discardableResult
    func beginMove(_ item: Movable, at point: CGPoint) -> Bool {
        if let active = activeMove, active.item != item { endMove(active.item) }
        guard zoomAnchor == nil, !pinchInterrupted else { return false }
        // Taking hold of something stops the map, as grabbing the map does.
        land()
        let start = position(of: item)
        let held = camera(at: Date()).world(point, in: viewport)
        let origin = worldOrigin(of: item, at: start)
        activeMove = (item, start, CGSize(width: held.x - origin.x, height: held.y - origin.y), arrangement.hasConflicts(for: world))
        return true
    }

    /// The pointer moved to `point`: the item follows it, keeping the place
    /// it was taken by under the pointer — as the camera is drawn, mid-flight
    /// included — whatever the camera does meanwhile.
    func move(_ item: Movable, to point: CGPoint) {
        guard let active = activeMove, active.item == item else { return }
        let held = camera(at: Date()).world(point, in: viewport)
        let origin = CGPoint(x: held.x - active.grab.width, y: held.y - active.grab.height)
        set(item, position(for: item, worldOrigin: origin).snapped)
        rebuild()
    }

    /// The drag ended, was cancelled, or lost its handle. A drop that would
    /// put two panels, two groups or two instances' rows on top of each other
    /// is refused: the item goes back where it was. A conflict that was there
    /// before the drag does not refuse it.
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
        keepInBounds(gliding: true)
    }

    /// Puts a move back where it started, without saving.
    private func cancelMove() {
        guard let active = activeMove else { return }
        activeMove = nil
        set(active.item, active.start)
        rebuild()
        keepInBounds()
    }

    /// Where `item`'s arranged position puts it in the world: a group's origin
    /// is already a world point, an app's offset is relative to its group.
    private func worldOrigin(of item: Movable, at position: CGPoint) -> CGPoint {
        guard case .app(let id) = item, let group = index.groupOfApp[id],
              let origin = arrangement.groupOrigins[group] else { return position }
        return CGPoint(x: origin.x + position.x, y: origin.y + position.y)
    }

    private func position(for item: Movable, worldOrigin: CGPoint) -> CGPoint {
        guard case .app(let id) = item, let group = index.groupOfApp[id],
              let origin = arrangement.groupOrigins[group] else { return worldOrigin }
        return CGPoint(x: worldOrigin.x - origin.x, y: worldOrigin.y - origin.y)
    }

    public func resetArrangement() {
        arrangement = .standard(for: world)
        rebuild()
        keepInBounds()
        store?.clear()
    }

    private func set(_ item: Movable, _ point: CGPoint) {
        switch item {
        case .group(let id): arrangement.groupOrigins[id] = point
        case .app(let id): arrangement.appOffsets[id] = point
        }
    }

    /// Where everything is drawn, again, the open FarCast sheet with it,
    /// so it follows its wall. It leaves the camera where it is: each
    /// caller keeps the camera inside the new bounds, except a drag's
    /// moves, which leave that to the drop (`endMove`).
    private func rebuild() {
        geometry = WorldGeometry(world: world, index: index, arrangement: arrangement)
        routes = Router.routes(world: world, index: index, geometry: geometry)
        placeSheet()
        noteCurrentInstance()
    }

    // MARK: - FarCast's menu on the map

    /// The button, F and the strip's chip: opens `instance`'s menu, closing
    /// any other, or closes it. The camera stays.
    public func toggleFarCast(_ instance: String) {
        if farcastSurface?.instance == instance {
            closeFarCast()
        } else {
            openSheet(FarCastOpen(instance: instance, target: nil, viaAlert: false))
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

    /// A tap on a card at marker or glance level: targets it, not by an
    /// alert, and flies to it.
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
        cardHeights = [:]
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
            cardHeights = [:]
            hoveredCard = nil
        }
        farcastSurface = surface
        writeCards()
        noteCurrentInstance()
        if switching, activeMove == nil { keepInBounds(gliding: true) }
    }

    /// The open sheet's cards: what each says, and its reference height,
    /// measured once while the sheet is open; then the sheet laid out.
    private func writeCards() {
        guard let surface = farcastSurface, let glance = glances[surface.instance] else { return }
        var cards: [SystemRole: FarCastCardText] = [:]
        for component in glance.components {
            guard let id = component.appID, let app = index.apps[id],
                  let text = FarCastCardText(app: app, model: self, glance: glance) else { continue }
            cards[component.role] = text
            if cardHeights[id] == nil {
                cardHeights[id] = measureCard?(app) ?? FarCastCard.referenceHeight(app: app, model: self, palette: .standard)
            }
        }
        farcastCards = cards
        placeSheet()
    }

    /// Lays the open sheet out over its instance's wall as it stands now.
    private func placeSheet() {
        guard let surface = farcastSurface, let territory = geometry.territories[surface.instance] else {
            if farcastSheet != nil {
                farcastSheet = nil
                noteCurrentInstance()
            }
            return
        }
        var heights: [SystemRole: CGFloat] = [:]
        for (role, card) in farcastCards {
            heights[role] = cardHeights[card.appID]
        }
        let sheet = FarCastSheet(instance: surface.instance, territory: territory.frame, referenceHeights: heights)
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
    }

    /// How many rows ⌘K's palette draws. It does not scroll.
    static let paletteRows = 8

    /// ⌘K's rows for `query`, every word of which a row's title or detail
    /// must hold: each instance; its repos and applications; its FarCast
    /// menu, said by its most urgent signal, else how many components run;
    /// and each of FarCast's components, by its name, its role's words and
    /// its own word ("storage sealed", "running"). With no query, the
    /// applications, then each instance's FarCast menu. No more than the
    /// palette draws (`paletteRows`): with no query, the applications are
    /// cut first, so every FarCast row is drawn.
    func search(_ query: String) -> [SearchResult] {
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
        let words = query.lowercased().split(separator: " ").map(String.init)
        guard !words.isEmpty else {
            let apps = results.filter { if case .app = $0.target { true } else { false } }
            let menus = results.filter { if case .farcast = $0.target { true } else { false } }
            return Array((apps.prefix(max(0, Self.paletteRows - menus.count)) + menus).prefix(Self.paletteRows))
        }
        return Array(results.filter { result in
            let text = "\(result.title) \(result.detail)".lowercased()
            return words.allSatisfy(text.contains)
        }.prefix(Self.paletteRows))
    }

    /// Goes where a ⌘K row says. A component's row opens its card on its
    /// instance's sheet; a FarCast row opens that sheet, if it is closed,
    /// and frames it; any other closes FarCast's menu as it flies.
    func go(to result: SearchResult) {
        isPalettePresented = false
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

/// Keeps the operator's arrangement on this device. ADR 0021 gives layout
/// state to the FarSight server; this is the stand-in until that server
/// exists. One arrangement for every instance of a source: it keeps the
/// places of groups the world no longer shows, so an instance that comes
/// back finds its layout.
///
/// Each source has its own key, and the fixture keeps the key it always
/// had, so a real instance named like a fixture instance never inherits the
/// fixture's places.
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
        case .fixture: "farsight.arrangement.v2"
        case .live: "farsight.arrangement.live.v1"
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
