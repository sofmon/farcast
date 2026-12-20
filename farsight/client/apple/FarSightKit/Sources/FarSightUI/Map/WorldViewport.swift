import SwiftUI
import FarSightCore

/// The map, drawn for the camera. Everything is placed in screen space from
/// world coordinates each frame, so lines stay crisp and text stays legible at
/// any zoom, and a panel always knows how large it is drawn.
struct WorldViewport: View {
    let model: WorldModel
    /// Drawn under everything, bottom first: the wallpaper going, while it
    /// crossfades, and the one shown. Empty until the first is ready, and the
    /// palette's ground shows.
    let wallpapers: [PreparedWallpaper]
    /// Whether Reduce Motion is on, which keeps the wallpaper still, and
    /// FarCast's open sheet from moving at its depth: the model is told
    /// (`WorldModel.reduceMotion`), so its cameras land on the sheet as it
    /// is drawn. WorldScreen passes the setting it reads; off unless given,
    /// as the setting is until the operator turns it on.
    var reduceMotion = false

    var body: some View {
        GeometryReader { proxy in
            TimelineView(.animation(minimumInterval: nil, paused: model.flight == nil)) { timeline in
                MapContent(
                    model: model,
                    wallpapers: wallpapers,
                    camera: model.camera(at: timeline.date),
                    viewport: proxy.size,
                    reduceMotion: reduceMotion
                )
            }
            .onAppear { model.viewportChanged(to: proxy.size) }
            .onChange(of: proxy.size) { _, size in model.viewportChanged(to: size) }
        }
        .coordinateSpace(.named(MapSpace.name))
        .onChange(of: reduceMotion, initial: true) { _, on in
            if model.reduceMotion != on { model.reduceMotion = on }
        }
        .modifier(CameraGestures(model: model))
        .onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: { model.viewportFrame = $0 }
        #if os(macOS)
        .background(
            ScrollWheelReader(isEnabled: !model.isPalettePresented) { delta, point, precise, zoom, momentum in
                model.scrolled(by: delta, at: point, precise: precise, zoom: zoom, momentum: momentum)
            }
        )
        #endif
    }

    /// What the room of an instance with no applications says (§2.2): that
    /// a live instance was never read, that its applications were not
    /// read, or that it has none.
    nonisolated static func roomNote(_ instance: Instance, source: World.Source) -> String {
        if source == .live, instance.readAt == nil { return "Not read yet." }
        if instance.problem(in: .apps) != nil { return "Applications not read." }
        return "No applications yet."
    }
}

/// The note centred in an instance's room, where it has no applications
/// (§2.2): 13 points, in the secondary text colour, one of the map's names.
/// Drawn only where it fits inside the room, 8 points from its sides.
private struct RoomNote: View {
    let text: String
    /// The room, on screen.
    let rect: CGRect
    @Environment(\.palette) private var palette

    var body: some View {
        ViewThatFits(in: [.horizontal, .vertical]) {
            Text(verbatim: text)
                .font(.system(size: 13))
                .foregroundStyle(palette.secondaryText)
                .fixedSize()
                .mapName()
            Color.clear.frame(width: 0, height: 0)
        }
        .frame(width: max(rect.width - 16, 1), height: max(rect.height, 1))
        .position(x: rect.midX, y: rect.midY)
        .allowsHitTesting(false)
    }
}

private struct MapContent: View {
    let model: WorldModel
    let wallpapers: [PreparedWallpaper]
    let camera: Camera
    let viewport: CGSize
    let reduceMotion: Bool

    var body: some View {
        let geometry = model.geometry
        let index = model.index
        let screen = CGRect(origin: .zero, size: viewport).insetBy(dx: -60, dy: -60)
        let live = model.liveApps(at: camera)
        // Read once here, not by each panel.
        let outlined = model.liftedApps
        let active = model.activeApp(at: camera)
        let pageInsets = model.pageInsets

        let walls = geometry.territories.values.map { camera.screen($0.frame, in: viewport) }

        ZStack(alignment: .topLeading) {
            if !wallpapers.isEmpty {
                // It moves a little with this frame's camera, through
                // flights, pans and pinches.
                let motion = model.wallpaperMotion(at: camera)
                WallpaperLayers(
                    wallpapers: wallpapers,
                    viewport: viewport,
                    walls: walls,
                    scale: camera.scale,
                    unit: model.metrics.unit,
                    parallax: motion.parallax,
                    depth: motion.depth,
                    reduceMotion: reduceMotion
                )
            }

            Ground(camera: camera, viewport: viewport, walls: walls, unit: model.metrics.unit)
                .onTapGesture(count: 2) { point in model.zoomStep(2, at: point) }
                .onTapGesture { model.tapGround() }

            TerritoryLayer(geometry: geometry, index: index, camera: camera, viewport: viewport)
                .allowsHitTesting(false)

            // The gates' labels, above the bands the walls draw, as views of
            // their own: names the lines over the panels pass under, but
            // that yield to a line's end. They lie under the hosts' and the
            // devices' cards, where lines end.
            GateLabels(model: model, camera: camera, viewport: viewport, screen: screen)

            ConnectionLayer(model: model, camera: camera, viewport: viewport, tier: .under)
                .allowsHitTesting(false)

            OutsideLayer(model: model, camera: camera, viewport: viewport)
                .allowsHitTesting(false)

            // Wherever its band meets the screen, a group's header is its
            // move handle and its element for VoiceOver; its name is drawn
            // only where the band holds it (`GroupHeader.shown`).
            ForEach(model.groupOrder) { group in
                if let frame = geometry.groups[group.id] {
                    let rect = camera.screen(frame.header, in: viewport)
                    if rect.intersects(screen) {
                        GroupHeader(group: group, rect: rect, frame: camera.screen(frame.frame, in: viewport), scale: camera.scale, model: model)
                    }
                }
            }

            ForEach(model.appOrder) { app in
                if let world = geometry.apps[app.id], let groupID = index.groupOfApp[app.id],
                   let group = index.groups[groupID] {
                    let rect = camera.screen(world, in: viewport)
                    if rect.intersects(screen) {
                        AppPanel(
                            app: app,
                            group: group,
                            rect: rect,
                            scale: camera.scale,
                            isFocused: model.focus == app.id,
                            isLive: live.contains(app.id),
                            isOutlined: outlined.contains(app.id),
                            alert: model.alert(for: app.id),
                            level: AppLevel(scale: camera.scale, drawn: rect.size, screenWidth: viewport.width),
                            panel: model.metrics.panel,
                            pageInsets: pageInsets,
                            isActive: active == app.id,
                            model: model
                        )
                    }
                }
            }

            // An instance with no applications: its room's note (§2.2).
            ForEach(model.world.instances) { instance in
                if let room = geometry.rooms[instance.id] {
                    let rect = camera.screen(room, in: viewport)
                    if rect.intersects(screen) {
                        RoomNote(text: WorldViewport.roomNote(instance, source: model.world.source), rect: rect)
                    }
                }
            }

            // After the group headers and the panels, so an instance's
            // label, and its FarCast button, always win their own taps
            // however small the map is drawn.
            let hud = model.headerRowHUD
            let openSheet = model.farcastSurface?.instance
            ForEach(model.world.instances) { instance in
                if let territory = geometry.territories[instance.id] {
                    let rect = camera.screen(territory.header, in: viewport)
                    if rect.intersects(screen) {
                        TerritoryLabel(
                            instance: instance,
                            rect: rect,
                            scale: camera.scale,
                            metrics: model.metrics,
                            alert: model.alertByInstance[instance.id],
                            showsReadState: model.world.source == .live,
                            visible: TerritoryLabel.visible(
                                viewport: viewport, hud: hud, row: TerritoryLabel.row(rect, scale: camera.scale, unit: model.metrics.unit)
                            ),
                            glance: model.glances[instance.id],
                            isOpen: openSheet == instance.id
                        ) {
                            model.fly(to: .instance(instance.id))
                        } toggle: {
                            model.toggleFarCast(instance.id)
                        } openCard: { role in
                            model.openFarCast(instance.id, at: role, viaAlert: false)
                        } tap: {
                            model.tapFarCastButton(instance.id)
                        }
                    }
                }
            }
        }
        // Over everything, the lines that cross a wall and the focused app's,
        // and over them, where they are, the gates' bands again, under the
        // lines' ends, so a band lies over the lines that cross it. They
        // pass under the names the stack holds: the apps', the groups', the
        // instances' and the gates'. A gate's label yields to a line's end,
        // which is drawn whole over it: it lies under the hosts' and the
        // devices' cards, where lines end. No other name does.
        .overMapNames { names in
            ConnectionLayer(
                model: model, camera: camera, viewport: viewport, tier: .over, knockouts: names.hard, yielding: names.yielding,
                bands: TerritoryLayer.bands(geometry, world: model.world, camera: camera, viewport: viewport)
            )
            .allowsHitTesting(false)
        }
        // FarCast's open sheet, over every line and name on the map and
        // under the HUD. Its top and its tail read where its own header row
        // is drawn.
        .overlayPreferenceValue(HeaderFrames.self) { frames in
            GeometryReader { proxy in
                FarCastSheetLayer(
                    model: model, camera: camera, viewport: viewport,
                    headers: FarCastSheetLayer.rows(frames, in: proxy), reduceMotion: reduceMotion
                )
            }
        }
        .frame(width: viewport.width, height: viewport.height, alignment: .topLeading)
        .clipped()
    }
}

/// The ground over the wallpaper: a dot grid that pans and zooms with the
/// map, so motion reads even over empty space, where the wallpaper moves only
/// a little (`WallpaperParallax`). The dots stay outside the walls, as they
/// did when the walls were opaque. It is also what a drag on empty space
/// grabs.
private struct Ground: View {
    let camera: Camera
    let viewport: CGSize
    /// The instances' walls, in viewport points.
    let walls: [CGRect]
    /// The map's unit (`MapMetrics.unit`): the dots stand 200 units apart,
    /// or a power of five times that where they would stand closer than 24
    /// points on screen.
    let unit: CGFloat
    @Environment(\.palette) private var palette

    var body: some View {
        let dot = palette.gridDot
        Canvas { context, size in
            // Everything outside every wall, overlapping walls included: the
            // same nonzero inside that the frosted form is cut to, inverted.
            var inside = Path()
            for wall in walls { inside.addPath(TerritoryLayer.wall(wall, at: camera.scale, unit: unit)) }
            context.clip(to: inside, options: .inverse)
            var spacing: CGFloat = 200 * unit
            while spacing * camera.scale < 24 { spacing *= 5 }
            let visible = camera.visibleWorld(in: viewport)
            var dots = Path()
            var x = (visible.minX / spacing).rounded(.down) * spacing
            while x <= visible.maxX {
                var y = (visible.minY / spacing).rounded(.down) * spacing
                while y <= visible.maxY {
                    let p = camera.screen(CGPoint(x: x, y: y), in: viewport)
                    dots.addRect(CGRect(x: p.x - 0.75, y: p.y - 0.75, width: 1.5, height: 1.5))
                    y += spacing
                }
                x += spacing
            }
            context.fill(dots, with: .color(dot))
        }
        .contentShape(Rectangle())
    }
}
