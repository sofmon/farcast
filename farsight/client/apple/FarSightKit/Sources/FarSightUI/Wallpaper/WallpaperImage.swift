import CoreGraphics
import CoreImage
import Foundation
import ImageIO
import FarSightCore

/// Where a wallpaper comes from: FarCast's own, or a file in the operator's
/// folder, keyed by its path, size and modification date, so a changed file
/// is a new wallpaper.
public nonisolated enum WallpaperSource: Hashable, Sendable {
    case builtIn
    case file(WallpaperFile)

    /// What Settings calls it, safe to draw.
    public var name: String {
        switch self {
        case .builtIn: "FarCast"
        case .file(let file): Display.name(file.name)
        }
    }
}

/// A wallpaper ready to draw: capped, at the size the largest window draws
/// it or its own if that is smaller, with its frosted form and its palette.
public nonisolated struct PreparedWallpaper: Sendable {
    public let source: WallpaperSource
    /// The image as shown on open ground: every pixel under
    /// `WallpaperCap.luminance`, opaque, 8-bit Display P3.
    public let image: CGImage
    /// The same, reduced and blurred, for the inside of an instance's wall.
    public let frosted: CGImage
    public let palette: Palette
    /// The long side, in pixels, it was prepared for.
    let target: Int
    /// The image's own size in pixels, upright, when the file says it.
    let size: CGSize?

    /// Whether the windows get all they need of it: the image was prepared
    /// for at least the long side they draw it at, or is the whole of a
    /// smaller image already.
    func serves(_ need: WallpaperNeed) -> Bool {
        target >= need.longSide(for: size) || max(image.width, image.height) < target
    }
}

/// The windows that draw the map, each the width and height in pixels the
/// wallpaper must cover in it, and so the long side a wallpaper is prepared
/// at. A window asks for itself grown by the most the wallpaper is drawn
/// past its aspect fill (`WallpaperParallax.largest`): the reserve it moves
/// in and its growth at the closest zoom, so it is never drawn larger than
/// it was prepared.
///
/// A wallpaper is aspect-filled, so an image whose proportions differ from a
/// window's is drawn larger than the window's long side, a portrait photo in
/// a landscape window most of all; it is prepared at the size it is drawn,
/// so it is never enlarged on screen.
public nonisolated struct WallpaperNeed: Sendable, Equatable {
    public var windows: [CGSize]

    public init(windows: [CGSize] = []) {
        self.windows = windows
    }

    /// The long side, in pixels, to prepare an image of `size` (upright) at:
    /// the longest it is drawn in any window, aspect-filled
    /// (`WallpaperLayers.fill`). Before any window has said,
    /// `WallpaperDecoder.defaultSide`; with no size known, the windows'
    /// longest side. Never above `WallpaperDecoder.maximumSide`.
    public func longSide(for size: CGSize?) -> Int {
        guard !windows.isEmpty else { return WallpaperDecoder.defaultSide }
        var side = 0.0
        for window in windows where window.width >= 1 && window.height >= 1 {
            if let size, size.width >= 1, size.height >= 1 {
                let fill = WallpaperLayers.fill(size, in: window)
                side = max(side, fill.width, fill.height)
            } else {
                side = max(side, window.width, window.height)
            }
        }
        // A hair under a whole pixel is that pixel, not the next.
        let pixels = (side - 1e-6).rounded(.up)
        guard pixels.isFinite, pixels >= 1 else { return WallpaperDecoder.defaultSide }
        return Int(min(pixels, Double(WallpaperDecoder.maximumSide)))
    }
}

/// One registered wallpaper, for Settings' grid.
public nonisolated struct RegisteredWallpaper: Sendable, Identifiable {
    public let source: WallpaperSource
    /// At most `WallpaperDecoder.gridSide` on its long side, capped as the
    /// map shows it.
    public let thumbnail: CGImage
    /// Its clusters, roles and seed, measured from a thumbnail of at most
    /// `WallpaperAnalysis.maximumSide`.
    public let analysis: WallpaperAnalysis
    /// The map's colours while it is shown.
    public let palette: Palette

    public var id: WallpaperSource { source }
}

/// Reading an image, only ever through ImageIO's thumbnail API, and making
/// what the map draws of it. Nothing here runs on the main actor or on
/// Swift's shared pool: the library calls it on its lanes
/// (`WallpaperLanes`), serial dispatch queues, because a decoder can block
/// its thread until its own work is done. Each call is given a
/// `WallpaperCancellation`, read where it can stop.
///
/// A file from the operator's folder is decoded only while it is still what
/// the scan took (`WallpaperFolder.isUnchanged`, asked before it is opened
/// and again after it is decoded), and only when ImageIO finds it is one of
/// `WallpaperFolder.formats`.
nonisolated enum WallpaperDecoder {
    /// The longest a thumbnail in Settings' grid is.
    static let gridSide = 192
    /// The longest side a wallpaper is prepared at, whatever the window.
    static let maximumSide = 4096
    /// The long side a wallpaper is prepared at before any window has said
    /// what it needs.
    static let defaultSide = 2048
    /// How far the frosted form is blurred, as a share of its long side.
    static let frost = 0.012

    static let displayP3 = CGColorSpace(name: CGColorSpace.displayP3)

    /// The image at `url` measured and thumbnailed for the grid. Nil when
    /// ImageIO cannot read it, it is not one of the formats, or a file of the
    /// folder is no longer what the scan took. `palette` is the palette to
    /// use rather than the measured one, as FarCast's own wallpaper uses
    /// `Palette.standard`. Nil, as soon as it notices, once `cancellation`
    /// is set; set before it starts, the file is not opened.
    static func register(
        _ url: URL, as source: WallpaperSource, palette fixed: Palette? = nil, cancellation: WallpaperCancellation
    ) -> RegisteredWallpaper? {
        guard !cancellation.isCancelled, isUnchanged(source),
              let file = imageSource(url),
              let small = thumbnail(file, maxPixel: WallpaperAnalysis.maximumSide),
              let space = displayP3, !cancellation.isCancelled else { return nil }
        let context = CIContext(options: [.cacheIntermediates: false])
        // Transparent pixels keep their alpha here: the analysis reads only
        // the opaque ones.
        let input = CIImage(cgImage: small)
        guard let rgba = bytes(input, context: context, space: space),
              let analysis = WallpaperAnalysis(rgba: rgba.bytes, width: rgba.width, height: rgba.height, bytesPerRow: rgba.bytesPerRow),
              !cancellation.isCancelled
        else { return nil }
        let palette = fixed ?? Palette(analysis)
        guard let grid = thumbnail(file, maxPixel: gridSide),
              !cancellation.isCancelled,
              let shown = capped(grid, over: palette.environment.ground, context: context, space: space),
              !cancellation.isCancelled, isUnchanged(source) else { return nil }
        return RegisteredWallpaper(source: source, thumbnail: shown, analysis: analysis, palette: palette)
    }

    /// The image at `url` made ready to show in windows of `need`: decoded
    /// at the long side they draw it at (`WallpaperNeed.longSide`, never
    /// above `maximumSide`, never above its own), drawn opaque over its
    /// palette's ground, brought under the cap by `WallpaperCap`, and with
    /// its frosted form made from the capped image. Nil, as soon as it
    /// notices, once `cancellation` is set; set before it starts, the file
    /// is not opened.
    static func prepare(
        _ url: URL, as source: WallpaperSource, palette: Palette, for need: WallpaperNeed, cancellation: WallpaperCancellation
    ) -> PreparedWallpaper? {
        prepare(url, as: source, palette: palette, cancellation: cancellation) { need.longSide(for: $0) }
    }

    /// The same, at `longSide` pixels on its long side whatever its
    /// proportions.
    static func prepare(
        _ url: URL, as source: WallpaperSource, palette: Palette, longSide: Int, cancellation: WallpaperCancellation
    ) -> PreparedWallpaper? {
        prepare(url, as: source, palette: palette, cancellation: cancellation) { _ in longSide }
    }

    private static func prepare(
        _ url: URL, as source: WallpaperSource, palette: Palette, cancellation: WallpaperCancellation, side: (CGSize?) -> Int
    ) -> PreparedWallpaper? {
        guard !cancellation.isCancelled, isUnchanged(source), let file = imageSource(url) else { return nil }
        let size = orientedSize(file)
        let target = min(max(side(size), 1), maximumSide)
        guard let decoded = thumbnail(file, maxPixel: target),
              let space = displayP3, !cancellation.isCancelled else { return nil }
        let context = CIContext(options: [.cacheIntermediates: false])
        guard let image = capped(decoded, over: palette.environment.ground, context: context, space: space),
              !cancellation.isCancelled,
              let frosted = frosted(image, context: context, space: space),
              !cancellation.isCancelled, isUnchanged(source) else { return nil }
        return PreparedWallpaper(source: source, image: image, frosted: frosted, palette: palette, target: target, size: size)
    }

    // MARK: - Steps

    /// A file of the folder still what the scan took; FarCast's own always.
    static func isUnchanged(_ source: WallpaperSource) -> Bool {
        guard case .file(let file) = source else { return true }
        return WallpaperFolder.isUnchanged(file)
    }

    /// The file, opened for ImageIO without caching its decoded pixels, when
    /// ImageIO finds from its bytes that it is one of
    /// `WallpaperFolder.formats`. Nil for any other format, so its decoder is
    /// never reached.
    static func imageSource(_ url: URL) -> CGImageSource? {
        guard let source = CGImageSourceCreateWithURL(url as CFURL, [kCGImageSourceShouldCache: false] as CFDictionary),
              let type = CGImageSourceGetType(source),
              WallpaperFolder.formats.contains(type as String) else { return nil }
        return source
    }

    /// The image's own size in pixels, upright (its orientation applied, as
    /// the thumbnail is), from the file's properties; nil when it does not
    /// say. Reads no pixels.
    static func orientedSize(_ file: CGImageSource) -> CGSize? {
        guard let properties = CGImageSourceCopyPropertiesAtIndex(file, 0, nil) as? [CFString: Any],
              let width = properties[kCGImagePropertyPixelWidth] as? Int,
              let height = properties[kCGImagePropertyPixelHeight] as? Int,
              width > 0, height > 0 else { return nil }
        // Orientations 5 to 8 turn the image a quarter.
        let orientation = properties[kCGImagePropertyOrientation] as? Int ?? 1
        return (5...8).contains(orientation)
            ? CGSize(width: height, height: width)
            : CGSize(width: width, height: height)
    }

    /// ImageIO's thumbnail, made from the image itself (never a smaller one
    /// the file carries), at most `maxPixel` on its long side, with the
    /// file's orientation applied. The image is never decoded at its own
    /// size when that is larger, so a huge one cannot take the memory, and
    /// a smaller one is not enlarged.
    static func thumbnail(_ file: CGImageSource, maxPixel: Int) -> CGImage? {
        let options: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: max(maxPixel, 1),
            kCGImageSourceShouldCacheImmediately: true,
        ]
        return CGImageSourceCreateThumbnailAtIndex(file, 0, options as CFDictionary)
    }

    /// 8-bit RGBA bytes of an image, Display P3, as `CIContext.createCGImage`
    /// draws it, read through the image's data provider.
    struct Bytes {
        var bytes: [UInt8]
        var width: Int
        var height: Int
        var bytesPerRow: Int
    }

    static func bytes(_ image: CIImage, context: CIContext, space: CGColorSpace) -> Bytes? {
        let extent = image.extent
        guard extent.width >= 1, extent.height >= 1, extent.width.isFinite, extent.height.isFinite,
              let drawn = context.createCGImage(image, from: extent, format: .RGBA8, colorSpace: space),
              drawn.bitsPerPixel == 32, drawn.bitsPerComponent == 8,
              let data = drawn.dataProvider?.data else { return nil }
        let bytes = [UInt8](data as Data)
        guard bytes.count >= (drawn.height - 1) * drawn.bytesPerRow + drawn.width * 4 else { return nil }
        return Bytes(bytes: bytes, width: drawn.width, height: drawn.height, bytesPerRow: drawn.bytesPerRow)
    }

    /// `image` drawn opaque over `ground` and brought under the cap: its
    /// bytes through `WallpaperCap.apply(rgba:)`, one curve on luminance
    /// with a 256-entry linear table, and back into an image from those
    /// bytes. Transparency is drawn over the ground first, because a
    /// translucent pixel capped would not be capped once composited.
    ///
    /// The image is made from the bytes by CoreImage, from `Data`: the
    /// CGImage initialiser that takes a data provider also takes a decode
    /// array as a pointer, which strict memory safety refuses.
    static func capped(_ image: CGImage, over ground: SRGBColor, context: CIContext, space: CGColorSpace) -> CGImage? {
        let input = CIImage(cgImage: image)
        guard let sRGB = CGColorSpace(name: CGColorSpace.sRGB),
              let color = CIColor(red: ground.red, green: ground.green, blue: ground.blue, alpha: 1, colorSpace: sRGB)
        else { return nil }
        let opaque = input.composited(over: CIImage(color: color).cropped(to: input.extent))
        guard let drawn = bytes(opaque, context: context, space: space) else { return nil }
        let capped = WallpaperCap.apply(rgba: drawn.bytes)
        let out = CIImage(
            bitmapData: Data(capped),
            bytesPerRow: drawn.bytesPerRow,
            size: CGSize(width: drawn.width, height: drawn.height),
            format: .RGBA8,
            colorSpace: space
        )
        return context.createCGImage(out, from: out.extent, format: .RGBA8, colorSpace: space)
    }

    /// The frosted form: the capped image at a quarter of its side, blurred.
    /// Reduced by plain interpolation and blurred by a gaussian, each pixel
    /// a weighted mean of capped ones, so it stays under the cap too.
    static func frosted(_ capped: CGImage, context: CIContext, space: CGColorSpace) -> CGImage? {
        let input = CIImage(cgImage: capped)
        let width = CGFloat(capped.width), height = CGFloat(capped.height)
        let small = CGRect(x: 0, y: 0, width: max((width / 4).rounded(), 1), height: max((height / 4).rounded(), 1))
        let reduced = input.transformed(by: CGAffineTransform(scaleX: small.width / width, y: small.height / height))
        let blurred = reduced
            .clampedToExtent()
            .applyingGaussianBlur(sigma: frost * max(small.width, small.height))
            .cropped(to: small)
        return context.createCGImage(blurred, from: small, format: .RGBA8, colorSpace: space)
    }
}
