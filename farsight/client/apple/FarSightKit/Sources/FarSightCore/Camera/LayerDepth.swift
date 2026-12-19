import CoreGraphics

/// How a layer over the map moves: a little faster than the map, the way
/// nearer things do.
///
/// The principle: of two things on screen, the one on top moves faster as
/// the camera pans, so the screen reads in layers. The wallpaper, under the
/// map, moves slower than it (`WallpaperParallax`); the map moves with the
/// camera; a layer over the map moves a little faster. FarCast's open menu
/// is the first such layer (`FarCastSheet.shift`).
///
/// A layer moves at its depth only while some of it is in view, and never
/// far from where the map puts it, so it stays by what it belongs to. Per
/// axis, where the layer's rect stands across the free area, the part of
/// the viewport the HUD leaves free (`position`): -1 with it wholly off the
/// free area's left or top edge, 0 with its centre on the free area's
/// centre, and +1 wholly off the right or bottom edge; its centre travels
/// half the free area and half the rect each way from there. The layer is
/// moved that way by its reach times that position (`offset`): by nothing
/// with its centre on the free area's centre, by up to its reach each way,
/// and held at that once it is wholly out of view, so it neither jumps nor
/// drifts there. Inside its travel it moves faster than the map by its
/// reach over half its travel: FarCast's menu by about 5 to 15 percent
/// where its cards turn full, less as it grows. It is continuous
/// everywhere, and never moves against the map. Each direction has its
/// own reach, so a layer can be kept from rising over what it hangs from.
///
/// Under Reduce Motion it does not move: the map puts it where it is.
public enum LayerDepth {
    /// How far a layer may move from where the map puts it, each way, in
    /// points. A reach that is negative or not finite is none.
    public struct Reach: Sendable, Equatable {
        public var left: CGFloat
        public var right: CGFloat
        public var up: CGFloat
        public var down: CGFloat

        public init(left: CGFloat, right: CGFloat, up: CGFloat, down: CGFloat) {
            self.left = left
            self.right = right
            self.up = up
            self.down = down
        }

        /// As far each way.
        public init(_ all: CGFloat) {
            self.init(left: all, right: all, up: all, down: all)
        }

        public static let zero = Reach(0)
    }

    /// Where `rect` stands across `free`, each axis from -1, wholly off its
    /// left or top edge, through 0, its centre on the free area's centre,
    /// to 1, wholly off its right or bottom edge; held to [-1, 1] past
    /// them. Zero on an axis where the rect or the free area is not finite.
    public static func position(of rect: CGRect, in free: CGRect) -> CGVector {
        CGVector(
            dx: unit(rect.midX - free.midX, travel: free.width / 2 + rect.width / 2),
            dy: unit(rect.midY - free.midY, travel: free.height / 2 + rect.height / 2)
        )
    }

    /// How far the layer drawn in `rect` is moved at its depth, in points:
    /// each axis its reach that way times its `position`, so right and down
    /// are positive. With `reduceMotion`, zero.
    public static func offset(of rect: CGRect, in free: CGRect, reach: Reach, reduceMotion: Bool) -> CGVector {
        guard !reduceMotion else { return .zero }
        let t = position(of: rect, in: free)
        return CGVector(
            dx: t.dx * (t.dx < 0 ? bound(reach.left) : bound(reach.right)),
            dy: t.dy * (t.dy < 0 ? bound(reach.up) : bound(reach.down))
        )
    }

    private static func unit(_ distance: CGFloat, travel: CGFloat) -> CGFloat {
        let t = distance / travel
        guard t.isFinite, travel > 0 else { return 0 }
        return min(max(t, -1), 1)
    }

    private static func bound(_ reach: CGFloat) -> CGFloat {
        reach.isFinite ? max(reach, 0) : 0
    }
}
