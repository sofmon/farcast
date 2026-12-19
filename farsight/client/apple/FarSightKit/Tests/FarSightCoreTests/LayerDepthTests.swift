import CoreGraphics
import Foundation
import Testing
@testable import FarSightCore

/// A layer over the map moving at its depth: a little faster than the map,
/// within its reach, held once out of view. Held as properties over free
/// areas, layer sizes and pans across the whole travel and past it.
@Suite("A layer at its depth")
struct LayerDepthTests {
    /// A Mac's free area (1440 × 900 less the HUD), a phone's, and the
    /// smallest Mac window's.
    static let frees = [
        CGRect(x: 24, y: 84, width: 1392, height: 666), CGRect(x: 8, y: 64, width: 377, height: 598),
        CGRect(x: 24, y: 84, width: 619, height: 226),
    ]
    /// A small layer, one about the free area's size, and one far larger.
    static let sizes = [CGSize(width: 120, height: 80), CGSize(width: 354, height: 454), CGSize(width: 1240, height: 1588)]
    static let reach = LayerDepth.Reach(left: 48, right: 48, up: 6, down: 48)

    /// `size` placed with its centre `along` the free area's centre, per
    /// axis, in points.
    static func rect(_ size: CGSize, in free: CGRect, at along: CGVector) -> CGRect {
        CGRect(x: free.midX + along.dx - size.width / 2, y: free.midY + along.dy - size.height / 2, width: size.width, height: size.height)
    }

    @Test("with its centre on the free area's centre it is where the map puts it")
    func centred() {
        for free in Self.frees {
            for size in Self.sizes {
                let offset = LayerDepth.offset(of: Self.rect(size, in: free, at: .zero), in: free, reach: Self.reach, reduceMotion: false)
                #expect(abs(offset.dx) < 1e-12 && abs(offset.dy) < 1e-12, "\(size) in \(free): \(offset)")
            }
        }
    }

    @Test("its position runs from -1, wholly off the free area's left or top edge, to 1, wholly off the right or bottom, and is held there past them")
    func position() {
        let free = Self.frees[0], size = Self.sizes[0]
        let travel = CGVector(dx: free.width / 2 + size.width / 2, dy: free.height / 2 + size.height / 2)
        let at = { (dx: CGFloat, dy: CGFloat) in LayerDepth.position(of: Self.rect(size, in: free, at: CGVector(dx: dx, dy: dy)), in: free) }
        #expect(abs(at(travel.dx, travel.dy).dx - 1) < 1e-12 && abs(at(travel.dx, travel.dy).dy - 1) < 1e-12)
        #expect(abs(at(-travel.dx, -travel.dy).dx + 1) < 1e-12 && abs(at(-travel.dx, -travel.dy).dy + 1) < 1e-12)
        #expect(abs(at(travel.dx / 2, -travel.dy / 4).dx - 0.5) < 1e-12 && abs(at(travel.dx / 2, -travel.dy / 4).dy + 0.25) < 1e-12)
        // Wholly off the right edge is where its left edge meets it.
        let off = Self.rect(size, in: free, at: CGVector(dx: travel.dx, dy: 0))
        #expect(abs(off.minX - free.maxX) < 1e-9)
        #expect(at(5 * travel.dx, -9 * travel.dy) == CGVector(dx: 1, dy: -1))
    }

    @Test("it moves within its reach: across both ways, up and down each by its own")
    func bounded() {
        var failures: [String] = []
        for free in Self.frees {
            for size in Self.sizes {
                let travel = CGVector(dx: free.width / 2 + size.width / 2, dy: free.height / 2 + size.height / 2)
                for i in -30...30 {
                    for j in -30...30 {
                        let along = CGVector(dx: travel.dx * CGFloat(i) / 20, dy: travel.dy * CGFloat(j) / 20)
                        let offset = LayerDepth.offset(of: Self.rect(size, in: free, at: along), in: free, reach: Self.reach, reduceMotion: false)
                        if offset.dx < -48 - 1e-12 || offset.dx > 48 + 1e-12 || offset.dy < -6 - 1e-12 || offset.dy > 48 + 1e-12 {
                            failures.append("\(size) in \(free) at \(along): \(offset)")
                        }
                    }
                }
                // Each bound is reached, wholly out of view.
                let corner = LayerDepth.offset(of: Self.rect(size, in: free, at: travel), in: free, reach: Self.reach, reduceMotion: false)
                let other = LayerDepth.offset(
                    of: Self.rect(size, in: free, at: CGVector(dx: -travel.dx, dy: -travel.dy)), in: free, reach: Self.reach, reduceMotion: false
                )
                #expect(abs(corner.dx - 48) < 1e-9 && abs(corner.dy - 48) < 1e-9 && abs(other.dx + 48) < 1e-9 && abs(other.dy + 6) < 1e-9)
            }
        }
        // Left and right each by its own reach.
        #expect(LayerDepth.offset(of: Self.rect(Self.sizes[0], in: Self.frees[0], at: CGVector(dx: -5000, dy: 0)), in: Self.frees[0], reach: LayerDepth.Reach(left: 30, right: 48, up: 6, down: 48), reduceMotion: false).dx == -30)
        #expect(failures.isEmpty, "\(failures.count): \(failures.prefix(4))")
    }

    @Test("panned across in 2-point steps it moves a little faster than the map while in view, never against it, never by a jump, and not at all once wholly out of view")
    func continuousAndHeld() {
        var failures: [String] = []
        for free in Self.frees {
            for size in Self.sizes {
                let travel = CGVector(dx: free.width / 2 + size.width / 2, dy: free.height / 2 + size.height / 2)
                // Across, then down.
                for (axis, half, reach) in [(0, travel.dx, CGFloat(48)), (1, travel.dy, CGFloat(48))] {
                    let rate = reach / half
                    var x = -half - 200
                    var last: CGFloat?
                    while x <= half + 200 {
                        let along = axis == 0 ? CGVector(dx: x, dy: 0) : CGVector(dx: 0, dy: x)
                        let offset = LayerDepth.offset(of: Self.rect(size, in: free, at: along), in: free, reach: Self.reach, reduceMotion: false)
                        let drawn = x + (axis == 0 ? offset.dx : offset.dy)
                        if let last {
                            let step = drawn - last
                            // Up, the reach is 6, so slower there than down.
                            let fastest = 2 * (1 + rate)
                            if step < 2 - 1e-9 || step > fastest + 1e-9 { failures.append("\(size) in \(free), axis \(axis), at \(x): \(step)") }
                            let inView = abs(x) < half - 2
                            if inView && step <= 2 + 1e-9 && x > 0 { failures.append("\(size) in \(free), axis \(axis), at \(x): not faster, \(step)") }
                            if abs(x) > half + 2 && abs(step - 2) > 1e-9 { failures.append("\(size) in \(free), axis \(axis), at \(x): moved out of view, \(step)") }
                        }
                        last = drawn
                        x += 2
                    }
                }
            }
        }
        #expect(failures.isEmpty, "\(failures.count): \(failures.prefix(4))")
    }

    @Test("under Reduce Motion it does not move")
    func reduceMotion() {
        for free in Self.frees {
            for size in Self.sizes {
                for along in [CGVector(dx: 300, dy: -200), CGVector(dx: -5000, dy: 5000), .zero] {
                    let rect = Self.rect(size, in: free, at: along)
                    #expect(LayerDepth.offset(of: rect, in: free, reach: Self.reach, reduceMotion: true) == .zero)
                }
            }
        }
    }

    @Test("a reach that is negative or not finite is none; a rect or free area that is not finite moves nothing")
    func outOfRange() {
        let free = Self.frees[0]
        let rect = Self.rect(Self.sizes[0], in: free, at: CGVector(dx: 300, dy: 200))
        #expect(LayerDepth.offset(of: rect, in: free, reach: LayerDepth.Reach(-10), reduceMotion: false) == .zero)
        #expect(LayerDepth.offset(of: rect, in: free, reach: LayerDepth.Reach(.nan), reduceMotion: false) == .zero)
        #expect(LayerDepth.offset(of: rect, in: free, reach: LayerDepth.Reach(.infinity), reduceMotion: false) == .zero)
        #expect(LayerDepth.offset(of: rect, in: free, reach: .zero, reduceMotion: false) == .zero)
        let wild = CGRect(x: CGFloat.nan, y: 0, width: 10, height: CGFloat.infinity)
        #expect(LayerDepth.offset(of: wild, in: free, reach: LayerDepth.Reach(48), reduceMotion: false) == .zero)
        #expect(LayerDepth.position(of: rect, in: CGRect(x: 0, y: 0, width: CGFloat.infinity, height: 1)).dx == 0)
    }
}
