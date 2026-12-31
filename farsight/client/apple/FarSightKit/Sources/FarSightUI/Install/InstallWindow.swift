import SwiftUI
import FarSightCore

/// The install's window: the wallpaper, the step's panes over it, and the
/// steps along the foot. There is nothing to pan, zoom or look for: Back,
/// Next and the steps are the only ways to move (the operator's direction,
/// 2026-12-23).
public struct InstallWindow: View {
    private let journey: InstallJourney
    private let library: WallpaperLibrary
    private let prototype: InstallPrototype?
    @State private var window = UUID()
    @State private var viewport = CGSize.zero
    @Environment(\.displayScale) private var displayScale
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    /// The least it is drawn whole in: a phone's width.
    public static let minimumWindow = CGSize(width: 393, height: 640)
    /// Every step at its best, the help beside the choices.
    public static let bestWindow = CGSize(width: 1440, height: 900)

    /// `prototype` marks the window illustrative and says what happens in
    /// it; nil for the live wizard.
    public init(journey: InstallJourney, prototype: InstallPrototype? = nil) {
        self.init(journey: journey, prototype: prototype, library: .shared)
    }

    init(journey: InstallJourney, prototype: InstallPrototype?, library: WallpaperLibrary) {
        self.journey = journey
        self.prototype = prototype
        self.library = library
    }

    public var body: some View {
        ZStack {
            if let world = journey.world {
                WorldScreen(model: world, library: library)
                    .overlay(alignment: .top) {
                        if let prototype {
                            Button("Illustrative. Play it again") { prototype.play(prototype.course) }
                                .buttonStyle(.plain)
                                .font(.callout)
                                .foregroundStyle(library.palette.illustrative)
                                .padding(.top, 12)
                        }
                    }
                    .transition(.opacity)
            } else {
                steps.transition(.opacity)
            }
        }
        .animation(reduceMotion ? nil : .easeInOut(duration: 0.9), value: journey.world == nil)
        .onGeometryChange(for: CGSize.self) { $0.size } action: { size in
            viewport = size
            need()
        }
        .onChange(of: reduceMotion, initial: true) { _, on in journey.reduceMotion = on }
        .onAppear {
            library.start()
            journey.model.send(.look)
        }
        .onChange(of: displayScale) { need() }
        .onDisappear { library.release(window) }
        .background { GroundFill().ignoresSafeArea() }
        .modifier(PaletteEnvironment(palette: library.palette))
        .preferredColorScheme(.dark)
    }

    private func need() {
        guard let pixels = WorldScreen.wallpaperPixels(viewport, displayScale: displayScale * InstallWallpaper.overscan / WallpaperParallax.largest) else { return }
        library.need(pixels, for: window)
    }

    private var steps: some View {
        GeometryReader { proxy in
            let safe = proxy.safeAreaInsets
            let full = CGSize(width: proxy.size.width + safe.leading + safe.trailing, height: proxy.size.height + safe.top + safe.bottom)
            // The slide redraws every frame, and nothing else does.
            TimelineView(.animation(minimumInterval: nil, paused: journey.flight == nil)) { timeline in
                room(full, safe, at: timeline.date)
            }
            .ignoresSafeArea()
        }
    }

    /// Something is open over the step, and only that takes a press.
    private var isCovered: Bool { journey.reading != nil || journey.flow.keyCopy != nil }

    private func room(_ full: CGSize, _ safe: EdgeInsets, at date: Date) -> some View {
        let t = journey.progress(at: date)
        let from = journey.flight?.from ?? journey.step, to = journey.step
        let place = CGFloat(from.rawValue) + CGFloat(to.rawValue - from.rawValue) * t
        let pictures = InstallWallpaper.pictures(library.layers, in: full, at: place / CGFloat(InstallStep.path.count - 1), reduceMotion: reduceMotion)
        let side: CGFloat = to > from ? 1 : -1
        let top = max(52, safe.top + 6), foot = 96 + max(safe.bottom, 16)
        return ZStack(alignment: .topLeading) {
            ForEach(pictures) { picture in
                Image(decorative: picture.image, scale: 1)
                    .resizable()
                    .frame(width: picture.rect.width, height: picture.rect.height)
                    .position(x: picture.rect.midX, y: picture.rect.midY)
            }
            .accessibilityHidden(true)
            Group {
                if journey.isRemoving {
                    InstallStage(journey: journey, step: .removal, room: full, top: top, foot: foot).transition(.opacity)
                } else {
                    ForEach(InstallStep.path.filter { $0 == from || $0 == to }) { step in
                        InstallStage(journey: journey, step: step, room: full, top: top, foot: foot)
                            .environment(\.installShift, step == to ? side * (1 - t) * full.width : -side * t * full.width)
                            .allowsHitTesting(step == to && t >= 1)
                            .accessibilityHidden(step != to)
                            // Or the one below says that both are shown.
                            .accessibilityElement(children: .contain)
                    }
                    .transition(.opacity)
                }
            }
            .disabled(isCovered)
            .accessibilityHidden(isCovered)
            InstallBar(journey: journey, bottom: max(26, safe.bottom))
                .disabled(isCovered)
                .accessibilityElement(children: .contain)
                .accessibilityHidden(isCovered)
                // After the step it is under.
                .accessibilitySortPriority(-1)
            Group {
                if let reading = journey.reading {
                    InstallReadingPane(journey: journey, reading: reading).transition(.opacity)
                } else if let copy = journey.flow.keyCopy {
                    InstallKeyCopyPane(journey: journey, copy: copy).transition(.opacity)
                }
            }
            .padding(.top, top)
            .padding(.bottom, max(safe.bottom, 20))
            if let prototype {
                InstallPrototypeTools(journey: journey, prototype: prototype)
                    .padding(.top, max(safe.top - 22, 0))
            }
        }
        .animation(reduceMotion ? nil : .easeOut(duration: 0.3), value: journey.isRemoving)
        .animation(reduceMotion ? nil : .easeOut(duration: 0.2), value: journey.reading)
        .animation(reduceMotion ? nil : .easeOut(duration: 0.2), value: journey.flow.keyCopy == nil)
        .frame(width: full.width, height: full.height)
        .coordinateSpace(.named(InstallGlass.space))
        .environment(\.installGlass, InstallGlass(pictures: pictures.map { InstallGlass.Picture(id: $0.id, frosted: $0.frosted, rect: $0.rect) }))
        .environment(\.installSize, InstallSize(full))
    }
}

/// Where the wallpaper is drawn behind the steps: it goes a little way
/// across as they go by, and nears as they end. It stands on its lower edge,
/// so the light at its top rises over the panes.
enum InstallWallpaper {
    struct Picture: Identifiable {
        var id: String
        var image: CGImage
        var frosted: CGImage
        var rect: CGRect
    }

    static let overscan: CGFloat = 1.2

    static func pictures(_ layers: [PreparedWallpaper], in size: CGSize, at place: CGFloat, reduceMotion: Bool) -> [Picture] {
        layers.map { layer in
            let fill = WallpaperLayers.fill(layer.image, in: size)
            let place = reduceMotion ? 0.5 : min(max(place, 0), 1)
            let scale = 1.12 + (overscan - 1.12) * place
            let width = fill.width * scale, height = fill.height * scale
            // Never past the image's edge, however narrow the window.
            let reach = min((width - size.width) / 2, size.width * 0.09)
            let x = (size.width - width) / 2 + reach * (1 - 2 * place)
            return Picture(
                id: "\(layer.source)", image: layer.image, frosted: layer.frosted,
                rect: CGRect(x: x, y: size.height - height, width: width, height: height)
            )
        }
    }
}

/// One step's panes: the title and the help on the left and the choices on
/// the right, or, with less room, the title over the choices and the help
/// behind its button.
///
/// Each group of panes is a container to VoiceOver, for two reasons. It is
/// read whole before the next one. And a view that is said not to be hidden
/// shows again what is hidden inside it, down to the first container: without
/// one, every decorative symbol would be read by its name.
struct InstallStage: View {
    let journey: InstallJourney
    let step: InstallStep
    let room: CGSize
    let top: CGFloat
    let foot: CGFloat
    @Environment(\.installSize) private var size
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var isDone: Bool { step == .install && journey.isReady }
    /// The keys were made for what these steps chose.
    private var isLocked: Bool { journey.isFixed && step > .welcome && step < .keys }

    var body: some View {
        let height = max(room.height - top - foot, 200)
        Group {
            if size == .wide { wide(height) } else { narrow(height) }
        }
        .frame(width: room.width, height: height, alignment: .top)
        .offset(y: top)
    }

    private func wide(_ height: CGFloat) -> some View {
        HStack(alignment: .top, spacing: size.gap) {
            // The help is as high as what it says, and scrolls only where
            // that is more than the window has.
            ViewThatFits(in: .vertical) {
                side(height)
                ScrollView { side(height) }.scrollIndicators(.never)
            }
            .frame(width: 350)
            .frame(maxHeight: height, alignment: .top)
            InstallChoices(journey: journey, step: step)
                .disabled(isLocked)
                .frame(height: min(journey.height(step), height), alignment: .top)
                .accessibilityElement(children: .contain)
        }
        // The finish comes once the wait has gone, and not through it.
        .id(isDone)
        .transition(AsymmetricTransition(
            insertion: OpacityTransition().animation(.easeOut(duration: 0.5).delay(0.3)), removal: OpacityTransition().animation(.easeIn(duration: 0.25))
        ))
        .frame(maxWidth: 1180)
        .animation(reduceMotion ? nil : .easeInOut(duration: 0.8), value: isDone)
        .padding(.horizontal, 36)
        // Every step's title at one height, so only what changes moves.
        .padding(.top, max((height - InstallStep.tallest) / 2, 0))
    }

    private func side(_ height: CGFloat) -> some View {
        VStack(spacing: size.gap) {
            InstallTitlePane(journey: journey, step: step)
            InstallHelpPane(journey: journey, step: step)
        }
        .fixedSize(horizontal: false, vertical: true)
        .accessibilityElement(children: .contain)
        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { journey.overflow[step] = $0 - height }
    }

    private func narrow(_ height: CGFloat) -> some View {
        ScrollView {
            VStack(spacing: size.gap) {
                InstallTitlePane(journey: journey, step: step)
                if let notice = journey.help(step).notice, !journey.isHelpOpen {
                    InstallPane(padding: 14, fills: false) { InstallNotice(notice.tone, notice.text) }
                }
                InstallChoices(journey: journey, step: step)
                    .disabled(isLocked)
                    .accessibilityElement(children: .contain)
                    .accessibilityHidden(journey.isHelpOpen)
            }
            .accessibilityElement(children: .contain)
            .frame(maxWidth: 680)
            .padding(.horizontal, size == .phone ? 14 : 24)
            .frame(maxWidth: .infinity)
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { journey.overflow[step] = $0 - height }
        }
        .scrollBounceBehavior(.basedOnSize)
        .scrollIndicators(.never)
        .scrollClipDisabled()
        // Over the choices and not in their place, so what was pressed is
        // mostly still there to see.
        .overlay(alignment: .bottom) {
            if journey.isHelpOpen, step == (journey.isRemoving ? .removal : journey.step) {
                ViewThatFits(in: .vertical) {
                    InstallHelpPane(journey: journey, step: step)
                    ScrollView { InstallHelpPane(journey: journey, step: step) }.scrollIndicators(.never)
                }
                .accessibilityElement(children: .contain)
                .frame(maxWidth: 680)
                .padding(.horizontal, size == .phone ? 14 : 24)
                .shadow(color: .black.opacity(0.5), radius: 30)
                .transition(.opacity)
            }
        }
        .animation(reduceMotion ? nil : .easeOut(duration: 0.2), value: journey.isHelpOpen)
    }
}
