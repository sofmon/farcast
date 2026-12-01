import CoreGraphics
import Foundation
import Testing
@testable import FarSightCore

/// The wallpaper's small move under the map, held as properties over
/// screens, image proportions, every parallax and depth, and values past
/// their ranges.
@Suite("The wallpaper's parallax")
struct WallpaperParallaxTests {
    static let viewports = [
        CGSize(width: 1440, height: 900), CGSize(width: 390, height: 844), CGSize(width: 1032, height: 1376),
        CGSize(width: 3000, height: 1000), CGSize(width: 667, height: 460), CGSize(width: 1, height: 1),
    ]
    static let images = [
        CGSize(width: 1536, height: 1024), CGSize(width: 1500, height: 3000), CGSize(width: 4000, height: 1000),
        CGSize(width: 100, height: 100), CGSize(width: 1440, height: 900),
    ]
    static let amounts: [CGFloat] = [-5, -1, -0.75, -0.5, -0.25, 0, 0.25, 0.5, 0.75, 1, 5, .nan, .infinity]
    static let depths: [CGFloat] = [-1, 0, 0.25, 0.5, 0.75, 1, 3, .nan]

    /// The rectangle an image of `size` aspect-fills `viewport` in: centred,
    /// as small as covers it.
    static func fill(_ size: CGSize, in viewport: CGSize) -> CGRect {
        let scale = max(viewport.width / size.width, viewport.height / size.height)
        let drawn = CGSize(width: size.width * scale, height: size.height * scale)
        return CGRect(x: (viewport.width - drawn.width) / 2, y: (viewport.height - drawn.height) / 2, width: drawn.width, height: drawn.height)
    }

    static func close(_ a: CGRect, _ b: CGRect, within tolerance: CGFloat = 1e-9) -> Bool {
        abs(a.minX - b.minX) <= tolerance && abs(a.minY - b.minY) <= tolerance
            && abs(a.width - b.width) <= tolerance && abs(a.height - b.height) <= tolerance
    }

    @Test("the reserve is 3% a side and the depth 3%: the wallpaper is drawn 1.06 times its fill at the zoom-out limit, and at most, and so prepared, 1.06 × 1.03 times")
    func amountsDecided() {
        #expect(WallpaperParallax.reserve == 0.03)
        #expect(WallpaperParallax.depthGrowth == 0.03)
        #expect(abs(WallpaperParallax.overscan - 1.06) < 1e-12)
        #expect(abs(WallpaperParallax.largest - 1.06 * 1.03) < 1e-12)
        // No parallax and depth draw it larger than that.
        for viewport in Self.viewports {
            for image in Self.images {
                let fill = Self.fill(image, in: viewport)
                for dx in Self.amounts {
                    for depth in Self.depths {
                        let rect = WallpaperParallax.rect(fill: fill, viewport: viewport, parallax: CGVector(dx: dx, dy: -dx), depth: depth, reduceMotion: false)
                        #expect(rect.width <= fill.width * WallpaperParallax.largest * (1 + 1e-12))
                        #expect(rect.height <= fill.height * WallpaperParallax.largest * (1 + 1e-12))
                    }
                }
            }
        }
    }

    @Test("for every parallax and depth, past their ranges too, the wallpaper covers the whole viewport")
    func covers() {
        var failures: [String] = []
        for viewport in Self.viewports {
            let screen = CGRect(origin: .zero, size: viewport)
            for image in Self.images {
                let fill = Self.fill(image, in: viewport)
                for reduceMotion in [false, true] {
                    for dx in Self.amounts {
                        for dy in Self.amounts {
                            for depth in Self.depths {
                                let rect = WallpaperParallax.rect(
                                    fill: fill, viewport: viewport, parallax: CGVector(dx: dx, dy: dy), depth: depth, reduceMotion: reduceMotion
                                )
                                if !rect.insetBy(dx: -1e-9, dy: -1e-9).contains(screen) {
                                    failures.append("\(image) in \(viewport) at (\(dx), \(dy)) × \(depth): \(rect)")
                                }
                            }
                        }
                    }
                }
            }
        }
        #expect(failures.isEmpty, "\(failures.count): \(failures.prefix(4))")
    }

    @Test("still, it is the fill grown by the reserve about the viewport's centre, and Reduce Motion keeps it there whatever the camera does")
    func stillAndReduceMotion() {
        for viewport in Self.viewports {
            for image in Self.images {
                let fill = Self.fill(image, in: viewport)
                let grown = CGRect(
                    x: fill.midX - fill.width * 1.06 / 2, y: fill.midY - fill.height * 1.06 / 2,
                    width: fill.width * 1.06, height: fill.height * 1.06
                )
                let still = WallpaperParallax.rect(fill: fill, viewport: viewport, parallax: .zero, depth: 0, reduceMotion: false)
                #expect(Self.close(still, grown), "\(still), not \(grown)")
                for dx in Self.amounts {
                    for depth in Self.depths {
                        let reduced = WallpaperParallax.rect(
                            fill: fill, viewport: viewport, parallax: CGVector(dx: dx, dy: -dx), depth: depth, reduceMotion: true
                        )
                        #expect(Self.close(reduced, grown), "\(reduced), not \(grown)")
                    }
                }
            }
        }
    }

    @Test("it moves the way the map does on screen, by up to 3% of its fill: about 43 points in a window 1440 wide")
    func shift() {
        let viewport = CGSize(width: 1440, height: 900)
        let fill = Self.fill(CGSize(width: 1600, height: 1000), in: viewport)
        let still = WallpaperParallax.rect(fill: fill, viewport: viewport, parallax: .zero, depth: 0, reduceMotion: false)
        // The camera at its right limit: the map has slid left, and the
        // wallpaper with it.
        let right = WallpaperParallax.rect(fill: fill, viewport: viewport, parallax: CGVector(dx: 1, dy: 0), depth: 0, reduceMotion: false)
        #expect(abs((still.midX - right.midX) - 43.2) < 1e-9)
        #expect(right.midY == still.midY && right.size == still.size)
        let down = WallpaperParallax.rect(fill: fill, viewport: viewport, parallax: CGVector(dx: 0, dy: 1), depth: 0, reduceMotion: false)
        #expect(abs((still.midY - down.midY) - 27) < 1e-9)
        // At the left limit, the other way, as far.
        let left = WallpaperParallax.rect(fill: fill, viewport: viewport, parallax: CGVector(dx: -1, dy: 0), depth: 0, reduceMotion: false)
        #expect(abs((left.midX - still.midX) - 43.2) < 1e-9)
        // Continuous and in proportion between.
        var last = -CGFloat.infinity
        for step in 0...100 {
            let dx = -1 + 2 * CGFloat(step) / 100
            let rect = WallpaperParallax.rect(fill: fill, viewport: viewport, parallax: CGVector(dx: dx, dy: 0), depth: 0, reduceMotion: false)
            #expect(abs(rect.midX - (still.midX - dx * 43.2)) < 1e-9)
            #expect(-rect.midX > last)
            last = -rect.midX
        }
    }

    @Test("zoomed in, it grows about its own centre by up to 3%")
    func depth() {
        let viewport = CGSize(width: 1440, height: 900)
        let fill = Self.fill(CGSize(width: 1536, height: 1024), in: viewport)
        for parallax in [CGVector.zero, CGVector(dx: 0.6, dy: -1)] {
            let far = WallpaperParallax.rect(fill: fill, viewport: viewport, parallax: parallax, depth: 0, reduceMotion: false)
            let close = WallpaperParallax.rect(fill: fill, viewport: viewport, parallax: parallax, depth: 1, reduceMotion: false)
            let half = WallpaperParallax.rect(fill: fill, viewport: viewport, parallax: parallax, depth: 0.5, reduceMotion: false)
            #expect(abs(close.width - far.width * 1.03) < 1e-9 && abs(close.height - far.height * 1.03) < 1e-9)
            #expect(abs(half.width - far.width * 1.015) < 1e-9)
            #expect(abs(close.midX - far.midX) < 1e-9 && abs(close.midY - far.midY) < 1e-9)
        }
    }

    @Test("values past their ranges are held to them, and one that is not finite is none")
    func heldToRange() {
        let viewport = CGSize(width: 1440, height: 900)
        let fill = Self.fill(CGSize(width: 1536, height: 1024), in: viewport)
        let rect = { (dx: CGFloat, depth: CGFloat) in
            WallpaperParallax.rect(fill: fill, viewport: viewport, parallax: CGVector(dx: dx, dy: 0), depth: depth, reduceMotion: false)
        }
        #expect(rect(7, 0) == rect(1, 0))
        #expect(rect(-7, 0) == rect(-1, 0))
        #expect(rect(.nan, 0) == rect(0, 0))
        #expect(rect(0, 9) == rect(0, 1))
        #expect(rect(0, -2) == rect(0, 0))
        #expect(rect(0, .nan) == rect(0, 0))
        #expect(rect(.infinity, 0) == rect(0, 0))
    }
}
