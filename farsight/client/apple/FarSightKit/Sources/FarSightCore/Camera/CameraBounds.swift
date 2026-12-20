import CoreGraphics
import Foundation

/// How far the camera may go: zoomed out no further than the whole world at
/// half the scale it is fitted at, and panned no further than keeps the
/// world in view. Made from the world's bounds, the viewport and what the
/// HUD covers; the map's camera rests only inside them.
///
/// The free area is the viewport less the HUD's insets, at least 1 point
/// each way, as `Camera.fitting` uses it; its centre is the free centre. At
/// the pan limit the free centre lies past the world's edge by half the free
/// area's half-extent, so the world still fills at least a quarter of the
/// free area's width, or height, whenever it is that wide: the viewport
/// never shows nothing.
///
/// With no world to bound — a `.null` or empty one — or no viewport, every
/// camera is inside.
public struct CameraBounds: Sendable, Equatable {
    /// How the whole world is fitted, and every target the map frames but
    /// an app: this far clear of the HUD, in points.
    public static let fitMargin: CGFloat = 40
    /// And never drawn closer than this.
    public static let fitMaxScale: CGFloat = 0.6
    /// Zoomed out as far as it goes, the world is drawn at this share of the
    /// scale it is fitted at.
    public static let zoomOut: CGFloat = 0.5
    /// How far past the world's edge the free centre may go, as a share of
    /// the free area's half-extent at the camera's scale.
    public static let reach: CGFloat = 0.5

    /// The world's bounds, in world units.
    public let world: CGRect
    public let viewport: CGSize
    public let insets: ViewportInsets
    /// The part of the viewport the HUD leaves free, in viewport points.
    public let free: CGRect
    /// The farthest the camera zooms out: half the world's fitted scale,
    /// within `Camera.scales`. With no world, `Camera.scales.lowerBound`.
    public let minScale: CGFloat

    public init(world: CGRect, viewport: CGSize, insets: ViewportInsets) {
        self.world = world
        self.viewport = viewport
        self.insets = insets
        free = CGRect(
            x: insets.leading,
            y: insets.top,
            width: max(viewport.width - insets.leading - insets.trailing, 1),
            height: max(viewport.height - insets.top - insets.bottom, 1)
        )
        minScale = Self.bounds(world, in: viewport)
            ? Camera.clamped(Self.fitting(world, in: viewport, insets: insets).scale * Self.zoomOut)
            : Camera.scales.lowerBound
    }

    /// The camera that shows all of `rect` the way the whole world is
    /// shown: `fitMargin` clear of the HUD, no closer than `fitMaxScale`.
    public static func fitting(_ rect: CGRect, in viewport: CGSize, insets: ViewportInsets) -> Camera {
        Camera.fitting(rect, in: viewport, insets: insets, margin: fitMargin, maxScale: fitMaxScale)
    }

    /// Whether there is anything to bound: a world with an area, and a
    /// viewport.
    public var isBounding: Bool {
        Self.bounds(world, in: viewport)
    }

    private static func bounds(_ world: CGRect, in viewport: CGSize) -> Bool {
        !world.isEmpty && world.width.isFinite && world.height.isFinite
            && viewport.width > 0 && viewport.height > 0 && viewport.width.isFinite && viewport.height.isFinite
    }

    /// The free centre, in viewport points.
    public var freeCentre: CGPoint {
        CGPoint(x: free.midX, y: free.midY)
    }

    /// Where the free centre may lie, in world units, at `scale`: the
    /// world's bounds grown by `reach` of the free area's half-extent.
    public func allowed(at scale: CGFloat) -> CGRect {
        let hw = free.width / 2 / scale, hh = free.height / 2 / scale
        return world.insetBy(dx: -Self.reach * hw, dy: -Self.reach * hh)
    }

    /// `camera` brought inside: zoomed in to `minScale` if it is out
    /// further, about the free centre, then moved the least that puts the
    /// free centre where it may lie. A camera already inside is returned as
    /// it is, so this never moves one that rests inside, and doing it twice
    /// is doing it once.
    public func clamped(_ camera: Camera) -> Camera {
        guard isBounding else { return camera }
        var camera = camera
        if camera.scale < minScale {
            let held = camera.world(freeCentre, in: viewport)
            camera = Camera(center: center(putting: held, atFreeCentreAt: minScale), scale: minScale)
        }
        let allowed = allowed(at: camera.scale)
        let centre = camera.world(freeCentre, in: viewport)
        // A hair outside is inside: what this returns is exactly on the
        // edge, give or take the last bit of a coordinate.
        let tolerance: CGFloat = 1e-6
        var shift = CGSize.zero
        if centre.x < allowed.minX - tolerance { shift.width = allowed.minX - centre.x }
        if centre.x > allowed.maxX + tolerance { shift.width = allowed.maxX - centre.x }
        if centre.y < allowed.minY - tolerance { shift.height = allowed.minY - centre.y }
        if centre.y > allowed.maxY + tolerance { shift.height = allowed.maxY - centre.y }
        guard shift != .zero else { return camera }
        camera.center = CGPoint(x: camera.center.x + shift.width, y: camera.center.y + shift.height)
        return camera
    }

    /// `camera` zoomed by `factor` about `anchor`, in viewport points: the
    /// scale kept between `minScale` and `Camera.scales.upperBound` first,
    /// then the world point under `anchor` kept under it, and only then the
    /// result brought inside. So a pinch or a scroll at the zoom-out limit
    /// stops there without drifting.
    public func zoomed(_ camera: Camera, by factor: CGFloat, keeping anchor: CGPoint) -> Camera {
        let scale = max(Camera.clamped(camera.scale * factor), minScale)
        guard scale != camera.scale else { return clamped(camera) }
        let pinned = camera.world(anchor, in: viewport)
        return clamped(Camera(
            center: CGPoint(
                x: pinned.x - (anchor.x - viewport.width / 2) / scale,
                y: pinned.y - (anchor.y - viewport.height / 2) / scale
            ),
            scale: scale
        ))
    }

    /// Where the free centre lies across the range it may move in, each axis
    /// from -1 to 1: 0 with the free centre over the world's centre, as the
    /// world's own fit puts it, and ±1 at the pan limits. Continuous and
    /// rising with the free centre; held to [-1, 1] for a camera outside,
    /// as a flight's frame may be. With no world, zero.
    public func parallax(for camera: Camera) -> CGVector {
        guard isBounding else { return .zero }
        let centre = camera.world(freeCentre, in: viewport)
        let hw = free.width / 2 / camera.scale, hh = free.height / 2 / camera.scale
        return CGVector(
            dx: Self.unit((centre.x - world.midX) / (world.width / 2 + Self.reach * hw)),
            dy: Self.unit((centre.y - world.midY) / (world.height / 2 + Self.reach * hh))
        )
    }

    /// How close the camera is zoomed, from 0 at `minScale` to 1 at
    /// `Camera.scales.upperBound`, one to one, where an active app fills the
    /// viewport, even in the logarithm of scale. With no world, 0.
    public func depth(for camera: Camera) -> CGFloat {
        guard isBounding, minScale < Camera.scales.upperBound else { return 0 }
        let depth = log(camera.scale / minScale) / log(Camera.scales.upperBound / minScale)
        guard depth.isFinite else { return 0 }
        return min(max(depth, 0), 1)
    }

    /// The centre that puts world point `point` at the free centre at `scale`.
    private func center(putting point: CGPoint, atFreeCentreAt scale: CGFloat) -> CGPoint {
        CGPoint(
            x: point.x - (freeCentre.x - viewport.width / 2) / scale,
            y: point.y - (freeCentre.y - viewport.height / 2) / scale
        )
    }

    private static func unit(_ value: CGFloat) -> CGFloat {
        guard value.isFinite else { return 0 }
        return min(max(value, -1), 1)
    }
}
