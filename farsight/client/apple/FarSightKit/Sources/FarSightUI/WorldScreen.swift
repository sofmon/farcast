import SwiftUI
import FarSightCore

/// FarSight's one screen: the app world map, with the HUD floating over it.
/// There is no other place an app can be; to use one, the camera goes there.
///
/// Under the map lies the wallpaper the library shows, the same in every
/// window, and its palette is in the environment of everything drawn here.
/// The wallpaper moves a little as the camera does: a parallax within a
/// reserve of 3% a side, set by where the camera is within its pan and zoom
/// limits, and none under Reduce Motion (`WallpaperParallax`). A change of
/// wallpaper crossfades the image and the palette together, or swaps both at
/// once under Reduce Motion.
public struct WorldScreen: View {
    @State private var model: WorldModel
    private let library: WallpaperLibrary
    /// This window, for the library's count of what each window needs.
    @State private var window = UUID()
    @State private var viewport = CGSize.zero
    @Environment(\.displayScale) private var displayScale
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    #if os(iOS)
    @Environment(\.horizontalSizeClass) private var sizeClass
    @Environment(\.verticalSizeClass) private var verticalSizeClass
    #endif

    public init(model: WorldModel) {
        self.init(model: model, library: .shared)
    }

    /// With a library of its own, as the tests draw it.
    init(model: WorldModel, library: WallpaperLibrary) {
        _model = State(initialValue: model)
        self.library = library
    }

    public init(world: World, store: ArrangementStore? = nil) {
        self.init(model: WorldModel(world: world, store: store))
    }

    /// The smallest a Mac window drawing the map may be: with the HUD's
    /// regular insets, a focused app is still drawn whole there, at least
    /// `WorldModel.leastFullPanelWidth` wide, and a framed FarCast card
    /// turns full.
    public static let minimumWindow = CGSize(width: 667, height: 460)

    /// How a change of wallpaper is drawn: 1.2 seconds, eased in and out.
    static let crossfade = Animation.easeInOut(duration: 1.2)

    /// The animation a change of wallpaper and palette is drawn in: the
    /// crossfade, or, with Reduce Motion on, none, so both are swapped at
    /// once.
    static func changeAnimation(reduceMotion: Bool) -> Animation? {
        reduceMotion ? nil : crossfade
    }

    public var body: some View {
        ZStack {
            WorldViewport(model: model, wallpapers: library.layers, reduceMotion: reduceMotion)
                .ignoresSafeArea()
                .onGeometryChange(for: CGSize.self) { $0.size } action: { size in
                    viewport = size
                    need()
                }
                // ⌘K's palette is modal for accessibility too (`HUD`): the
                // map lies dimmed under it, and takes no tap while it is up.
                // An element read before the palette's rows, such as an open
                // FarCast sheet, would otherwise be what an accessibility hit
                // test finds on them, as it was on the Mac in a test host
                // (`HitTestTests`).
                .accessibilityHidden(model.isPalettePresented)
            HUD(model: model)
        }
        .task { library.start() }
        .onChange(of: displayScale) { need() }
        .onDisappear { library.release(window) }
        #if os(iOS)
        .onChange(of: [sizeClass, verticalSizeClass], initial: true) {
            model.layoutChanged(compact: sizeClass == .compact, short: verticalSizeClass == .compact)
        }
        #endif
        // Until the wallpaper is ready, and wherever it is not drawn: to the
        // window's edges, as the map is, under a hidden title bar too.
        .background { GroundFill().ignoresSafeArea() }
        .modifier(PaletteEnvironment(palette: library.palette))
        .animation(Self.changeAnimation(reduceMotion: reduceMotion), value: library.shown?.source)
        .preferredColorScheme(.dark)
    }

    /// Tells the library how many pixels wide and high the wallpaper covers
    /// in this window.
    private func need() {
        guard let pixels = Self.wallpaperPixels(viewport, displayScale: displayScale) else { return }
        library.need(pixels, for: window)
    }

    /// How many pixels wide and high the wallpaper covers in a window of
    /// `viewport` points, at most: the window, grown by the reserve the
    /// wallpaper moves in and by its growth at the closest zoom
    /// (`WallpaperParallax.largest`), so it is prepared at the largest size
    /// it is drawn and stays sharp. Nil for a window with no size.
    nonisolated static func wallpaperPixels(_ viewport: CGSize, displayScale: CGFloat) -> CGSize? {
        let grown = displayScale * WallpaperParallax.largest
        let width = viewport.width * grown, height = viewport.height * grown
        guard width.isFinite, height.isFinite, width >= 1, height >= 1 else { return nil }
        return CGSize(width: width, height: height)
    }
}

/// The coordinate space of the map's viewport. Drags measure in it, so a
/// panel that moves under the pointer does not move the drag with it.
enum MapSpace {
    static let name = "farsight.map"
}

/// Drag to pan, pinch to zoom, attached once to the whole viewport so it
/// never lives on a view that can vanish mid-gesture (a panel changes level
/// as the camera zooms). A child's own drag — a title bar, a group's header —
/// takes precedence over the pan; the pinch runs alongside everything.
/// `@GestureState` resets when a gesture is cancelled as well as when it
/// ends, so a cancelled gesture can never leave the camera anchored.
struct CameraGestures: ViewModifier {
    let model: WorldModel
    @GestureState private var panning = false
    @GestureState private var pinching = false

    func body(content: Content) -> some View {
        content
            .gesture(
                DragGesture(minimumDistance: 3, coordinateSpace: .named(MapSpace.name))
                    .updating($panning) { _, state, _ in state = true }
                    .onChanged { value in
                        model.panPointer = value.location
                        model.panChanged(value.translation)
                    }
                    .onEnded { value in
                        model.panPointer = nil
                        model.panEnded(value.translation, predicted: value.predictedEndTranslation)
                    }
            )
            .simultaneousGesture(
                MagnifyGesture()
                    .updating($pinching) { _, state, _ in state = true }
                    .onChanged { model.magnifyChanged($0.magnification, at: $0.startLocation) }
                    .onEnded { _ in model.magnifyEnded() }
            )
            .onChange(of: panning) { _, active in
                if !active {
                    model.panPointer = nil
                    model.panCancelled()
                }
            }
            .onChange(of: pinching) { _, active in
                if !active { model.magnifyEnded() }
            }
    }
}

/// Makes a view the handle that drags a group or an app. The model holds the
/// move; the handle starts it, feeds it the pointer, and ends it however the
/// drag stops — ended, cancelled, or the handle itself gone (scrolled out of
/// view, or swapped for another level of detail).
struct MoveHandle: ViewModifier {
    let model: WorldModel
    let item: WorldModel.Movable
    /// Whether this drag asked to move yet, and whether it was let. A drag
    /// asks once: one that began during a pinch stays a drag that moves
    /// nothing, rather than starting late from a stale touch-down.
    @State private var asked = false
    @State private var started = false
    @GestureState private var moving = false

    func body(content: Content) -> some View {
        content
            .gesture(
                DragGesture(minimumDistance: 3, coordinateSpace: .named(MapSpace.name))
                    .updating($moving) { _, state, _ in state = true }
                    .onChanged { value in
                        if !asked {
                            asked = true
                            started = model.beginMove(item, at: value.startLocation)
                        }
                        if started { model.move(item, to: value.location) }
                    }
                    .onEnded { _ in finish() }
            )
            .onChange(of: moving) { _, active in
                if !active { finish() }
            }
            .onDisappear { finish() }
    }

    private func finish() {
        asked = false
        guard started else { return }
        started = false
        model.endMove(item)
    }
}

/// Reports where a piece of the HUD is, so the map leaves scrolls over it
/// alone.
struct HUDRegion: ViewModifier {
    let model: WorldModel
    let name: String

    func body(content: Content) -> some View {
        content
            .onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: { model.hudRegions[name] = $0 }
            .onDisappear { model.hudRegions[name] = nil }
    }
}

extension View {
    func moveHandle(_ model: WorldModel, _ item: WorldModel.Movable) -> some View {
        modifier(MoveHandle(model: model, item: item))
    }

    func hudRegion(_ model: WorldModel, _ name: String) -> some View {
        modifier(HUDRegion(model: model, name: name))
    }
}
