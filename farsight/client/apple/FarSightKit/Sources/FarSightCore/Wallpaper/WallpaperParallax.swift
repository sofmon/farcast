import CoreGraphics

/// How the wallpaper moves under the map: a little, the way distant ground
/// does.
///
/// It is drawn larger than the size that aspect-fills the window, by a
/// reserve of 3% of that size on every side, and moves within the reserve:
/// across, the way the map moves on screen but much less, by up to 3% of
/// its filled width or height each way from the centre, so 6% from one pan
/// limit to the other; and larger by up to 3% as the camera zooms in from
/// its zoom-out limit to its closest. Where the camera is across its pan
/// range and how close it is zoomed come from `CameraBounds`, which takes
/// them from the world's bounds as they are now: so the wallpaper also
/// moves a little while the camera stands still when the world's extent
/// changes, as a repo is dragged past its edge or a live read adds or
/// removes an instance. The move is held within the reserve, so no edge of
/// the image shows, a flight's frame past the camera's limits included.
///
/// Under Reduce Motion it does not move: it is drawn grown by the reserve
/// and centred. The reserve stays, so the crop keeps its size; turning the
/// setting on puts it back to the centre at once, by up to 3% of its fill
/// each way, without its growth for depth.
public enum WallpaperParallax {
    /// How far the wallpaper may move each way, as a share of its filled
    /// width or height: the reserve drawn past each side.
    public static let reserve: CGFloat = 0.03
    /// How much larger the wallpaper is drawn at the closest zoom than at the
    /// zoom-out limit.
    public static let depthGrowth: CGFloat = 0.03

    /// How much larger than the size that aspect-fills the window the
    /// wallpaper is drawn at the zoom-out limit: the filled size and the
    /// reserve on both sides.
    public static var overscan: CGFloat { 1 + 2 * reserve }

    /// How much larger than the size that aspect-fills the window the
    /// wallpaper is drawn at most: grown by the reserve, and by its growth
    /// for depth at the closest zoom. A window asks for it at this size, so
    /// it is never drawn larger than it was prepared.
    public static var largest: CGFloat { overscan * (1 + depthGrowth) }

    /// Where the wallpaper is drawn in `viewport`, from `fill`, the
    /// rectangle that aspect-fills it: grown by `overscan` about the
    /// viewport's centre; moved against `parallax` (`CameraBounds.parallax`,
    /// each axis in [-1, 1]) by up to `reserve` of the filled size, so it
    /// moves the way the map does on screen; and scaled about its own centre
    /// by 1 + `depthGrowth` · `depth` (`CameraBounds.depth`, in [0, 1]). With
    /// `reduceMotion`, only grown. For every parallax and depth it covers
    /// whatever `fill` covers, when `fill` is centred in the viewport, as an
    /// aspect fill is.
    public static func rect(fill: CGRect, viewport: CGSize, parallax: CGVector, depth: CGFloat, reduceMotion: Bool) -> CGRect {
        let middle = CGPoint(x: viewport.width / 2, y: viewport.height / 2)
        let grown = CGRect(
            x: middle.x + (fill.minX - middle.x) * overscan,
            y: middle.y + (fill.minY - middle.y) * overscan,
            width: fill.width * overscan,
            height: fill.height * overscan
        )
        guard !reduceMotion else { return grown }
        let moved = grown.offsetBy(
            dx: -unit(parallax.dx) * reserve * fill.width,
            dy: -unit(parallax.dy) * reserve * fill.height
        )
        let growth = 1 + depthGrowth * (depth.isFinite ? min(max(depth, 0), 1) : 0)
        return CGRect(
            x: moved.midX - moved.width * growth / 2,
            y: moved.midY - moved.height * growth / 2,
            width: moved.width * growth,
            height: moved.height * growth
        )
    }

    private static func unit(_ value: CGFloat) -> CGFloat {
        guard value.isFinite else { return 0 }
        return min(max(value, -1), 1)
    }
}
