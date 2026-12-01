import Foundation

/// A folder of wallpapers, as the operator chose it in Settings, and which of
/// its files are taken.
///
/// Only the folder's top level is read, and only its listing: names, kinds,
/// sizes and dates. Nothing here opens a file, decodes an image or writes
/// anything, into the folder or anywhere. Images are decoded later, one at a
/// time, only through ImageIO's thumbnail API with a maximum size, so a huge
/// image cannot take the memory; a file ImageIO cannot read is skipped and
/// counted as `unreadable` beside the ones refused here.
///
/// A file is taken when it is a regular file, not a link (a link could lead
/// out of the folder the operator chose), not hidden, named with one of
/// `extensions` (any case), and at most `maximumFileSize`. Of those, the
/// first `maximumCount` by name are taken. Hidden entries and entries named
/// without an image extension are passed over without a word: on a disk or a
/// share that is not APFS or HFS+, macOS keeps a hidden "._" twin beside many
/// files, and a folder of photographs may hold anything else. Every other
/// refusal is counted, with its reason, for Settings to say.
///
/// The name is not trusted for what the file holds: ImageIO tells a format
/// from the file's bytes, so a file is decoded only when it is one of
/// `formats`, whatever it is called, and one of any other format is counted
/// unreadable. And the listing is not trusted for later: just before a file
/// is decoded, and again after, it must still be what the scan took
/// (`isUnchanged`).
public enum WallpaperFolder {
    /// jpg, jpeg, png, heic, heif, webp, tif, tiff, compared in lower case.
    public static let extensions: Set<String> = ["jpg", "jpeg", "png", "heic", "heif", "webp", "tif", "tiff"]
    /// The formats a file is decoded as, by the type identifier ImageIO
    /// gives it from its bytes: JPEG, PNG, HEIC, HEIF, WebP and TIFF. A
    /// file of any other format ImageIO can read (Photoshop, camera raw,
    /// OpenEXR, GIF and dozens more) is not decoded, whatever its name, so
    /// their decoders are never reached from the folder.
    public static let formats: Set<String> = [
        "public.jpeg", "public.png", "public.heic", "public.heif", "org.webmproject.webp", "public.tiff",
    ]
    /// 64 MiB.
    public static let maximumFileSize = 64 << 20
    public static let maximumCount = 500

    /// One entry of the folder's listing, as the file system describes it,
    /// without opening it.
    public struct Entry: Sendable, Equatable {
        public enum Kind: Sendable, Equatable {
            /// A regular file.
            case file
            case directory
            /// A directory shown as one file, an app or a library.
            case package
            case symbolicLink
            /// A socket, a pipe or a device.
            case other
        }

        public var name: String
        public var kind: Kind
        /// Named with a leading "." or flagged hidden.
        public var isHidden: Bool
        /// Bytes; nil when the file system did not say.
        public var size: Int?
        public var modified: Date?

        public init(name: String, kind: Kind, isHidden: Bool = false, size: Int? = nil, modified: Date? = nil) {
            self.name = name
            self.kind = kind
            self.isHidden = isHidden
            self.size = size
            self.modified = modified
        }
    }

    /// Why a file named as an image was not taken.
    public enum Reason: Sendable, Hashable, CaseIterable {
        case link
        /// A directory, a package or something else that is not a regular file.
        case notAFile
        case tooLarge
        /// Past the first `maximumCount` by name.
        case overLimit
        /// Its size could not be read, or ImageIO could not decode it.
        case unreadable
    }

    public struct Skipped: Sendable, Hashable {
        public var name: String
        public var reason: Reason

        public init(name: String, reason: Reason) {
            self.name = name
            self.reason = reason
        }
    }

    /// What a folder holds for the map.
    public struct Listing: Sendable, Equatable {
        /// The files taken, by name, at most `maximumCount`.
        public var files: [WallpaperFile]
        /// The files named as images and refused, by name.
        public var skipped: [Skipped]

        public init(files: [WallpaperFile], skipped: [Skipped]) {
            self.files = files
            self.skipped = skipped
        }
    }

    /// Why a folder gives no wallpaper, and FarCast's own is shown instead.
    public enum Failure: Error, Sendable, Equatable {
        /// The path is not an absolute one with no "~", ".", "..", empty part
        /// or trailing "/".
        case notAbsolute
        case missing
        case notAFolder
        /// macOS refused to list it: its permissions, or Files & Folders in
        /// Privacy & Security.
        case notPermitted
        /// Listing it failed some other way.
        case unreadable
        /// Listed, and no file in it could be shown; what was refused, why.
        case noImage(skipped: [Skipped])
    }

    /// The rules, applied to a listing: what is taken and what is refused.
    /// Pure, so it is tested against crafted entries. `folder` is the
    /// directory's path, which each file's path starts with.
    public static func listing(of entries: [Entry], in folder: String) -> Listing {
        var candidates: [Entry] = []
        var skipped: [Skipped] = []
        for entry in entries where !entry.isHidden && !entry.name.hasPrefix(".") && isImageName(entry.name) {
            switch entry.kind {
            case .symbolicLink:
                skipped.append(Skipped(name: entry.name, reason: .link))
            case .directory, .package, .other:
                skipped.append(Skipped(name: entry.name, reason: .notAFile))
            case .file:
                if let size = entry.size, size >= 0 {
                    if size > maximumFileSize {
                        skipped.append(Skipped(name: entry.name, reason: .tooLarge))
                    } else {
                        candidates.append(entry)
                    }
                } else {
                    skipped.append(Skipped(name: entry.name, reason: .unreadable))
                }
            }
        }
        candidates.sort { precedes($0.name, $1.name) }
        let base = folder.hasSuffix("/") ? folder : folder + "/"
        let files = candidates.prefix(maximumCount).map { entry in
            WallpaperFile(path: base + entry.name, name: entry.name, size: entry.size ?? 0, modified: entry.modified)
        }
        skipped += candidates.dropFirst(maximumCount).map { Skipped(name: $0.name, reason: .overLimit) }
        skipped.sort { precedes($0.name, $1.name) }
        return Listing(files: Array(files), skipped: skipped)
    }

    /// Whether `name` ends in "." and one of `extensions`, in any case.
    public static func isImageName(_ name: String) -> Bool {
        guard let dot = name.lastIndex(of: "."), dot != name.startIndex else { return false }
        return extensions.contains(name[name.index(after: dot)...].lowercased())
    }

    /// Finder's order, the same on every Mac: digits compared as numbers and
    /// letters without their case ("img2" before "img10", "a" before "B"),
    /// then, for names equal so, code point by code point.
    public static func precedes(_ a: String, _ b: String) -> Bool {
        switch a.compare(b, options: [.numeric, .caseInsensitive], range: nil, locale: nil) {
        case .orderedAscending: true
        case .orderedDescending: false
        case .orderedSame: a.unicodeScalars.lexicographicallyPrecedes(b.unicodeScalars)
        }
    }

    /// The folder's listing through FileManager, and the rules applied to it.
    /// The folder may be reached through a link, since the operator chose it;
    /// what is in it may not. The link is followed once, here: each file's
    /// path is in the directory actually listed, so a link retargeted later
    /// is not followed until the next scan. Never opens a file. It waits on
    /// the disk, so it is called off the main actor.
    public static func scan(_ folder: String) -> Result<Listing, Failure> {
        guard CLISettings.isCanonicalAbsolute(folder) else { return .failure(.notAbsolute) }
        let url = URL(fileURLWithPath: folder, isDirectory: true)
        let keys: [URLResourceKey] = [
            .isRegularFileKey, .isDirectoryKey, .isSymbolicLinkKey, .isPackageKey, .isHiddenKey,
            .fileSizeKey, .contentModificationDateKey,
        ]
        let contents: [URL]
        // Listed where its links lead: FileManager does not list through a
        // link. The files are named in that directory, the one listed.
        let resolved = url.resolvingSymlinksInPath()
        do {
            let directory = try resolved.resourceValues(forKeys: [.isDirectoryKey])
            guard directory.isDirectory == true else { return .failure(.notAFolder) }
            contents = try FileManager.default.contentsOfDirectory(at: resolved, includingPropertiesForKeys: keys, options: [])
        } catch let error as CocoaError {
            switch error.code {
            case .fileReadNoSuchFile, .fileNoSuchFile: return .failure(.missing)
            case .fileReadNoPermission: return .failure(.notPermitted)
            default: return .failure(.unreadable)
            }
        } catch {
            return .failure(.unreadable)
        }
        let entries = contents.map { item -> Entry in
            let name = item.lastPathComponent
            guard let values = try? item.resourceValues(forKeys: Set(keys)) else {
                // Gone since the listing, or not describable: a file that
                // cannot be read.
                return Entry(name: name, kind: .file, isHidden: name.hasPrefix("."), size: nil)
            }
            let kind: Entry.Kind =
                if values.isSymbolicLink == true { .symbolicLink }
                else if values.isPackage == true { .package }
                else if values.isDirectory == true { .directory }
                else if values.isRegularFile == true { .file }
                else { .other }
            return Entry(
                name: name, kind: kind, isHidden: values.isHidden == true || name.hasPrefix("."),
                size: values.fileSize, modified: values.contentModificationDate
            )
        }
        return .success(listing(of: entries, in: resolved.path))
    }

    /// Whether `file` is still what the scan took: at its path a regular
    /// file, not a link, at most `maximumFileSize`, with the size and the
    /// modification date it was listed with. A file is decoded long after
    /// the scan, at every turn of the rotation, so this is asked just before
    /// it is opened and again once it is decoded: an entry swapped for a
    /// link, or grown, since the scan is refused, and counted unreadable.
    /// Reads the file system's description of the entry, never the file.
    public static func isUnchanged(_ file: WallpaperFile) -> Bool {
        let keys: Set<URLResourceKey> = [.isSymbolicLinkKey, .isRegularFileKey, .fileSizeKey, .contentModificationDateKey]
        // A URL of its own, so no value is cached from an earlier read.
        guard let values = try? URL(fileURLWithPath: file.path).resourceValues(forKeys: keys),
              values.isSymbolicLink == false, values.isRegularFile == true,
              let size = values.fileSize
        else { return false }
        return size == file.size && size <= maximumFileSize && values.contentModificationDate == file.modified
    }
}

/// One image file the map may show, and the key its analysis is kept by: a
/// file whose path, size and modification date are unchanged since the last
/// scan is not analysed again.
public struct WallpaperFile: Sendable, Hashable {
    public var path: String
    /// Its name in the folder, as listed. Drawn only through `Display.name`:
    /// a file name can hold a character that reorders what is drawn.
    public var name: String
    /// Bytes.
    public var size: Int
    public var modified: Date?

    public init(path: String, name: String, size: Int, modified: Date?) {
        self.path = path
        self.name = name
        self.size = size
        self.modified = modified
    }
}

/// What Settings says of where the wallpapers come from.
public enum WallpaperStatus: Sendable, Equatable {
    /// No folder chosen.
    case builtIn
    /// A folder, and what was taken from it and refused.
    case folder(images: Int, skipped: [WallpaperFolder.Skipped])
    /// A folder that gives no wallpaper, and why.
    case fallback(WallpaperFolder.Failure)

    /// What a folder's listing comes to once its files are decoded:
    /// `undecodable` names the files ImageIO could not read, which are
    /// counted as skipped, unreadable. A listing with no file left gives no
    /// wallpaper, and says what was refused.
    public init(listing: WallpaperFolder.Listing, undecodable: Set<String> = []) {
        let shown = listing.files.filter { !undecodable.contains($0.name) }
        var skipped = listing.skipped
        skipped += listing.files.filter { undecodable.contains($0.name) }.map { WallpaperFolder.Skipped(name: $0.name, reason: .unreadable) }
        skipped.sort { WallpaperFolder.precedes($0.name, $1.name) }
        self = shown.isEmpty ? .fallback(.noImage(skipped: skipped)) : .folder(images: shown.count, skipped: skipped)
    }

    /// One line: "FarCast's own wallpaper", "12 wallpapers · 3 skipped
    /// (1 link, 2 over 64 MiB)", "FarCast's own wallpaper: the folder is
    /// not there".
    public var text: String {
        switch self {
        case .builtIn:
            return "FarCast's own wallpaper"
        case .folder(let images, let skipped):
            let shown = Plural.count(images, "wallpaper", "wallpapers")
            return skipped.isEmpty ? shown : "\(shown) · \(Self.skipped(skipped))"
        case .fallback(let failure):
            return "FarCast's own wallpaper: \(Self.why(failure))"
        }
    }

    private static func why(_ failure: WallpaperFolder.Failure) -> String {
        switch failure {
        case .notAbsolute: "the folder's path is not an absolute one"
        case .missing: "the folder is not there"
        case .notAFolder: "the path is not a folder"
        case .notPermitted: "macOS did not let FarCast read the folder (Privacy & Security, Files & Folders)"
        case .unreadable: "the folder could not be read"
        case .noImage(let skipped):
            skipped.isEmpty ? "no image in the folder" : "no image in the folder could be shown · \(Self.skipped(skipped))"
        }
    }

    /// "3 skipped (1 link, 2 over 64 MiB)", the reasons in a fixed order.
    private static func skipped(_ skipped: [WallpaperFolder.Skipped]) -> String {
        let reasons = WallpaperFolder.Reason.allCases.compactMap { reason -> String? in
            let n = skipped.filter { $0.reason == reason }.count
            guard n > 0 else { return nil }
            return switch reason {
            case .link: Plural.count(n, "link", "links")
            case .notAFile: Plural.count(n, "not a file", "not files")
            case .tooLarge: "\(n) over 64 MiB"
            case .overLimit: "\(n) past the first \(WallpaperFolder.maximumCount)"
            case .unreadable: "\(n) unreadable"
            }
        }
        return "\(skipped.count) skipped (\(reasons.joined(separator: ", ")))"
    }
}
