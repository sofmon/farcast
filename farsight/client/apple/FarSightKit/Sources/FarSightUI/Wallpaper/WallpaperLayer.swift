import SwiftUI
import FarSightCore

/// The wallpaper under the map: one image, drawn larger than its aspect fill
/// by a reserve of 3% a side and moved a little within it as the camera
/// moves (`WallpaperParallax`): across as the camera pans, the way the map
/// moves but much less, and up to 3% larger as it zooms in. Where the camera
/// is within its pan and zoom limits (`CameraBounds`) sets the move, so it
/// also moves a little when the world's extent changes under a still camera.
/// The move is held within the reserve, so no edge shows; under Reduce
/// Motion it stays still, grown and centred. Inside every instance's wall
/// its frosted form is drawn in the same rectangle, so it lines up with the
/// image behind it, which makes a wall read as a pane laid over the
/// wallpaper. The surfaces above both are tinted in TerritoryLayer.
///
/// While one wallpaper gives way to the next, both are drawn, the one coming
/// fading in over the one going, each in the rectangle its own fill gives,
/// moved and scaled alike; the fade is the animation WorldScreen puts on the
/// change, and with Reduce Motion it is swapped at once.
struct WallpaperLayers: View {
    /// Bottom first: the one going, then the one shown.
    let wallpapers: [PreparedWallpaper]
    let viewport: CGSize
    /// The instances' walls, in viewport points.
    let walls: [CGRect]
    let scale: CGFloat
    /// The map's unit (`MapMetrics.unit`), which the walls' corners are
    /// drawn with (`TerritoryLayer.wall`).
    let unit: CGFloat
    /// Where the camera is across its pan range, each axis in [-1, 1]
    /// (`CameraBounds.parallax`).
    let parallax: CGVector
    /// How close the camera is zoomed, in [0, 1] (`CameraBounds.depth`).
    let depth: CGFloat
    /// Whether Reduce Motion is on: the wallpaper then stays still, grown
    /// and centred.
    let reduceMotion: Bool

    var body: some View {
        ZStack(alignment: .topLeading) {
            ForEach(wallpapers, id: \.source) { wallpaper in
                WallpaperPicture(image: wallpaper.image, rect: rect(for: wallpaper))
                    .transition(OpacityTransition())
            }
            ZStack(alignment: .topLeading) {
                ForEach(wallpapers, id: \.source) { wallpaper in
                    WallpaperPicture(image: wallpaper.frosted, rect: rect(for: wallpaper))
                        .transition(OpacityTransition())
                }
            }
            .clipShape(WallsShape(walls: walls, scale: scale, unit: unit))
        }
        .frame(width: viewport.width, height: viewport.height, alignment: .topLeading)
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }

    /// Where a wallpaper is drawn now, its open image and its frosted form
    /// alike: its fill, grown by the reserve, moved and scaled for the
    /// camera.
    private func rect(for wallpaper: PreparedWallpaper) -> CGRect {
        WallpaperParallax.rect(
            fill: Self.fill(wallpaper.image, in: viewport),
            viewport: viewport,
            parallax: parallax,
            depth: depth,
            reduceMotion: reduceMotion
        )
    }

    /// Where an image would be drawn to fill `viewport`, keeping its
    /// proportions: centred, as small as covers the whole of it. The
    /// wallpaper is drawn from this, grown by the reserve
    /// (`WallpaperParallax.rect`).
    nonisolated static func fill(_ image: CGImage, in viewport: CGSize) -> CGRect {
        fill(CGSize(width: image.width, height: image.height), in: viewport)
    }

    /// The same, for an image of `size`: what `WallpaperNeed` prepares an
    /// image at, in the size a window asks for, which includes the reserve
    /// and the growth for depth (`WallpaperParallax.largest`).
    nonisolated static func fill(_ size: CGSize, in viewport: CGSize) -> CGRect {
        let width = max(size.width, 1), height = max(size.height, 1)
        let scale = max(viewport.width / width, viewport.height / height)
        let size = CGSize(width: width * scale, height: height * scale)
        return CGRect(
            x: (viewport.width - size.width) / 2,
            y: (viewport.height - size.height) / 2,
            width: size.width,
            height: size.height
        )
    }
}

/// One image in its rectangle, as a plain image view, so the GPU keeps it
/// while it and the map move: a frame moves and scales it, and no pixel of
/// it is drawn again.
private struct WallpaperPicture: View {
    let image: CGImage
    let rect: CGRect

    var body: some View {
        Image(decorative: image, scale: 1)
            .resizable()
            .interpolation(.high)
            .frame(width: rect.width, height: rect.height)
            .position(x: rect.midX, y: rect.midY)
    }
}

/// The insides of the instances' walls, the same shapes TerritoryLayer draws.
nonisolated struct WallsShape: Shape {
    let walls: [CGRect]
    let scale: CGFloat
    let unit: CGFloat

    func path(in rect: CGRect) -> Path {
        var path = Path()
        for wall in walls {
            path.addPath(TerritoryLayer.wall(wall, at: scale, unit: unit))
        }
        return path
    }
}

/// The palette's ground, filling what it is given: under the map until the
/// wallpaper is ready, and wherever it is not drawn. Whoever places it lets
/// it ignore the safe area, so it reaches the window's edges, under a
/// hidden title bar and an iPhone's status bar too.
struct GroundFill: View {
    @Environment(\.palette) private var palette

    var body: some View {
        palette.ground
    }
}
