import Foundation
import Testing
@testable import FarSightCore

/// Where the wallpapers come from: the setting, how it is kept, and which
/// files of a folder are taken.
@Suite("Wallpaper settings and folders")
struct WallpaperSettingsTests {
    // MARK: - The setting

    @Test("by default FarCast's own wallpaper, changing every five minutes once there are others")
    func defaults() {
        let settings = WallpaperSettings()
        #expect(settings.folder == nil)
        #expect(settings.interval == .fiveMinutes)
        #expect(WallpaperSettings.Interval.standard == .fiveMinutes)
        #expect(settings.folderProblem == nil)
    }

    @Test("the intervals: never, 1, 5, 15, 30 and 60 minutes, by their titles")
    func intervals() {
        let all = WallpaperSettings.Interval.allCases
        #expect(all.map(\.rawValue) == [0, 1, 5, 15, 30, 60])
        #expect(all.map(\.title) == ["Never", "1 minute", "5 minutes", "15 minutes", "30 minutes", "1 hour"])
        #expect(all.map(\.duration) == [nil, .seconds(60), .seconds(300), .seconds(900), .seconds(1_800), .seconds(3_600)])
    }

    @Test("a folder is an absolute path with nothing to resolve", arguments: [
        ("/Users/op/Pictures/Wallpapers", true), ("/", true), ("/Volumes/Photo Disk/2026 · Summer", true),
        ("~/Pictures", false), ("Pictures", false), ("/Users/op/Pictures/", false), ("/Users//op", false),
        ("/Users/op/./Pictures", false), ("/Users/op/../op/Pictures", false), ("", false),
    ])
    func folderPath(path: String, valid: Bool) {
        let settings = WallpaperSettings(folder: path)
        #expect((settings.folderProblem == nil) == valid)
        if !valid {
            #expect(settings.folderProblem == .notAbsolute)
            #expect(WallpaperFolder.scan(path) == .failure(.notAbsolute))
        }
    }

    @Test("the store keeps the setting, forgets it, and reads the defaults from garbage")
    func store() throws {
        let suite = "farsight.tests.\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let store = WallpaperSettingsStore(defaults: defaults)
        #expect(WallpaperSettingsStore.key == "farsight.wallpaper.settings.v1")
        #expect(store.load() == WallpaperSettings())

        let settings = WallpaperSettings(folder: "/Users/op/Pictures/Wallpapers", interval: .fifteenMinutes)
        store.save(settings)
        #expect(store.load() == settings)
        #expect(WallpaperSettingsStore(defaults: defaults).load() == settings)
        let written = try #require(defaults.data(forKey: WallpaperSettingsStore.key))
        #expect(String(decoding: written, as: UTF8.self) == #"{"folder":"\/Users\/op\/Pictures\/Wallpapers","interval":15}"#)

        store.save(WallpaperSettings(folder: nil, interval: .never))
        #expect(store.load() == WallpaperSettings(folder: nil, interval: .never))

        store.clear()
        #expect(store.load() == WallpaperSettings())
        defaults.set(Data("not settings".utf8), forKey: WallpaperSettingsStore.key)
        #expect(store.load() == WallpaperSettings())
        defaults.set("a string", forKey: WallpaperSettingsStore.key)
        #expect(store.load() == WallpaperSettings())
    }

    @Test("an interval this build does not know loads as five minutes, and keeps the folder")
    func unknownInterval() throws {
        let suite = "farsight.tests.\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let store = WallpaperSettingsStore(defaults: defaults)
        defaults.set(Data(#"{"folder":"/Users/op/Walls","interval":7}"#.utf8), forKey: WallpaperSettingsStore.key)
        #expect(store.load() == WallpaperSettings(folder: "/Users/op/Walls", interval: .fiveMinutes))
        defaults.set(Data(#"{"folder":"/Users/op/Walls"}"#.utf8), forKey: WallpaperSettingsStore.key)
        #expect(store.load() == WallpaperSettings(folder: "/Users/op/Walls", interval: .fiveMinutes))
        defaults.set(Data(#"{"interval":60,"later":true}"#.utf8), forKey: WallpaperSettingsStore.key)
        #expect(store.load() == WallpaperSettings(folder: nil, interval: .oneHour))
    }

    // MARK: - The rules, on crafted listings

    static let folder = "/Users/op/Walls"
    static let date = Date(timeIntervalSince1970: 1_794_477_600)

    static func file(_ name: String, size: Int = 1_000) -> WallpaperFolder.Entry {
        WallpaperFolder.Entry(name: name, kind: .file, size: size, modified: date)
    }

    @Test("the extensions: jpg, jpeg, png, heic, heif, webp, tif and tiff, in any case")
    func extensions() {
        #expect(WallpaperFolder.extensions == ["jpg", "jpeg", "png", "heic", "heif", "webp", "tif", "tiff"])
        for name in ["a.jpg", "a.JPG", "a.Jpeg", "b.PNG", "c.heic", "c.HEIF", "d.webp", "e.TIF", "f.tiff", "two.dots.jpg", "spaced name.png"] {
            #expect(WallpaperFolder.isImageName(name), "\(name)")
        }
        for name in ["a.gif", "a.jpg.txt", "jpg", "a.", "a", "a.svg", "a.pdf", "a.bmp", "a.jp g", "a.jpg ", ".jpg", "a.mov", "heic"] {
            #expect(!WallpaperFolder.isImageName(name), "\(name)")
        }
    }

    @Test("regular image files are taken, with their size and date, by name")
    func taken() {
        let listing = WallpaperFolder.listing(of: [
            Self.file("b.png", size: 20), Self.file("a.JPG", size: 10), Self.file("c.heic", size: 30),
        ], in: Self.folder)
        #expect(listing.skipped.isEmpty)
        #expect(listing.files == [
            WallpaperFile(path: "/Users/op/Walls/a.JPG", name: "a.JPG", size: 10, modified: Self.date),
            WallpaperFile(path: "/Users/op/Walls/b.png", name: "b.png", size: 20, modified: Self.date),
            WallpaperFile(path: "/Users/op/Walls/c.heic", name: "c.heic", size: 30, modified: Self.date),
        ])
        // At the root, the path has one slash.
        #expect(WallpaperFolder.listing(of: [Self.file("x.png")], in: "/").files.map(\.path) == ["/x.png"])
    }

    @Test("a link, a directory, a package and anything else named as an image are refused, and counted")
    func hostileKinds() {
        let listing = WallpaperFolder.listing(of: [
            WallpaperFolder.Entry(name: "link.jpg", kind: .symbolicLink, size: 40),
            WallpaperFolder.Entry(name: "folder.png", kind: .directory),
            WallpaperFolder.Entry(name: "Bundle.heic", kind: .package),
            WallpaperFolder.Entry(name: "pipe.jpg", kind: .other),
            Self.file("real.jpg"),
        ], in: Self.folder)
        #expect(listing.files.map(\.name) == ["real.jpg"])
        #expect(listing.skipped == [
            WallpaperFolder.Skipped(name: "Bundle.heic", reason: .notAFile),
            WallpaperFolder.Skipped(name: "folder.png", reason: .notAFile),
            WallpaperFolder.Skipped(name: "link.jpg", reason: .link),
            WallpaperFolder.Skipped(name: "pipe.jpg", reason: .notAFile),
        ])
    }

    @Test("hidden entries and entries not named as images are passed over, not counted")
    func passedOver() {
        let listing = WallpaperFolder.listing(of: [
            Self.file(".hidden.jpg"), Self.file("._photo.jpg"), Self.file(".DS_Store"),
            WallpaperFolder.Entry(name: "flagged.png", kind: .file, isHidden: true, size: 10),
            Self.file("notes.txt"), Self.file("photo.gif"), Self.file("Icon\r"),
            WallpaperFolder.Entry(name: "Archive", kind: .directory),
            WallpaperFolder.Entry(name: "elsewhere", kind: .symbolicLink),
            WallpaperFolder.Entry(name: ".link.jpg", kind: .symbolicLink),
            Self.file("photo.jpg"),
        ], in: Self.folder)
        #expect(listing.files.map(\.name) == ["photo.jpg"])
        #expect(listing.skipped.isEmpty)
    }

    @Test("a file over 64 MiB is refused; one of exactly 64 MiB is taken; one whose size is unknown is not")
    func sizes() {
        #expect(WallpaperFolder.maximumFileSize == 67_108_864)
        let listing = WallpaperFolder.listing(of: [
            Self.file("exact.png", size: 67_108_864), Self.file("over.png", size: 67_108_865),
            Self.file("huge.tif", size: Int.max), Self.file("empty.jpg", size: 0),
            WallpaperFolder.Entry(name: "unknown.jpg", kind: .file, size: nil),
            WallpaperFolder.Entry(name: "negative.jpg", kind: .file, size: -1),
        ], in: Self.folder)
        #expect(listing.files.map(\.name) == ["empty.jpg", "exact.png"])
        #expect(listing.skipped == [
            WallpaperFolder.Skipped(name: "huge.tif", reason: .tooLarge),
            WallpaperFolder.Skipped(name: "negative.jpg", reason: .unreadable),
            WallpaperFolder.Skipped(name: "over.png", reason: .tooLarge),
            WallpaperFolder.Skipped(name: "unknown.jpg", reason: .unreadable),
        ])
    }

    @Test("at most 500 are taken, the first by name; the rest are counted")
    func limit() {
        #expect(WallpaperFolder.maximumCount == 500)
        let entries = (0..<620).reversed().map { Self.file("img\($0).jpg") }
        let listing = WallpaperFolder.listing(of: entries, in: Self.folder)
        #expect(listing.files.count == 500)
        #expect(listing.files.first?.name == "img0.jpg" && listing.files.last?.name == "img499.jpg")
        #expect(listing.skipped.count == 120)
        #expect(listing.skipped.allSatisfy { $0.reason == .overLimit })
        #expect(listing.skipped.first?.name == "img500.jpg" && listing.skipped.last?.name == "img619.jpg")

        // Refused files take no place among the 500.
        let crowded = entries + (0..<30).map { WallpaperFolder.Entry(name: "a\($0).jpg", kind: .symbolicLink) }
        let refused = WallpaperFolder.listing(of: crowded, in: Self.folder)
        #expect(refused.files.count == 500 && refused.files.first?.name == "img0.jpg")
        #expect(refused.skipped.filter { $0.reason == .link }.count == 30)
    }

    @Test("names in Finder's order: numbers as numbers, case aside, then code point by code point")
    func order() {
        let names = ["img10.jpg", "IMG2.jpg", "img1.jpg", "b.png", "A.png", "a.png", "zebra.png"]
        let sorted = names.sorted(by: WallpaperFolder.precedes)
        #expect(sorted == ["A.png", "a.png", "b.png", "img1.jpg", "IMG2.jpg", "img10.jpg", "zebra.png"])
        // A strict order, whatever the names: never both ways, and equal only
        // to itself.
        for a in names + ["img02.jpg", "Über.png", "über.png", "ü.png", "e\u{301}.png", "\u{e9}.png"] {
            #expect(!WallpaperFolder.precedes(a, a))
            for b in names + ["img02.jpg", "Über.png", "über.png", "ü.png", "e\u{301}.png", "\u{e9}.png"] where a != b {
                #expect(WallpaperFolder.precedes(a, b) != WallpaperFolder.precedes(b, a), "\(a), \(b)")
            }
        }
    }

    // MARK: - What Settings says

    @Test("Settings' line: the built-in, a folder's count and what it refused, or why the built-in is shown")
    func status() {
        #expect(WallpaperStatus.builtIn.text == "FarCast's own wallpaper")
        #expect(WallpaperStatus.folder(images: 1, skipped: []).text == "1 wallpaper")
        #expect(WallpaperStatus.folder(images: 12, skipped: []).text == "12 wallpapers")
        let skipped = [
            WallpaperFolder.Skipped(name: "a", reason: .tooLarge), WallpaperFolder.Skipped(name: "b", reason: .link),
            WallpaperFolder.Skipped(name: "c", reason: .tooLarge), WallpaperFolder.Skipped(name: "d", reason: .unreadable),
            WallpaperFolder.Skipped(name: "e", reason: .notAFile), WallpaperFolder.Skipped(name: "f", reason: .overLimit),
            WallpaperFolder.Skipped(name: "g", reason: .link),
        ]
        #expect(WallpaperStatus.folder(images: 500, skipped: skipped).text
            == "500 wallpapers · 7 skipped (2 links, 1 not a file, 2 over 64 MiB, 1 past the first 500, 1 unreadable)")
        #expect(WallpaperStatus.folder(images: 3, skipped: [skipped[1]]).text == "3 wallpapers · 1 skipped (1 link)")
        let reasons: [(WallpaperFolder.Failure, String)] = [
            (.notAbsolute, "the folder's path is not an absolute one"),
            (.missing, "the folder is not there"),
            (.notAFolder, "the path is not a folder"),
            (.notPermitted, "macOS did not let FarCast read the folder (Privacy & Security, Files & Folders)"),
            (.unreadable, "the folder could not be read"),
            (.noImage(skipped: []), "no image in the folder"),
            (.noImage(skipped: [skipped[3]]), "no image in the folder could be shown · 1 skipped (1 unreadable)"),
        ]
        for (failure, why) in reasons {
            #expect(WallpaperStatus.fallback(failure).text == "FarCast's own wallpaper: \(why)")
        }
    }

    @Test("a listing whose files ImageIO cannot read counts them as unreadable, and with none left gives the built-in")
    func statusAfterDecoding() {
        let listing = WallpaperFolder.listing(of: [
            Self.file("a.jpg"), Self.file("b.png"), WallpaperFolder.Entry(name: "c.jpg", kind: .symbolicLink),
        ], in: Self.folder)
        #expect(WallpaperStatus(listing: listing) == .folder(images: 2, skipped: [WallpaperFolder.Skipped(name: "c.jpg", reason: .link)]))
        #expect(WallpaperStatus(listing: listing, undecodable: ["b.png"]) == .folder(images: 1, skipped: [
            WallpaperFolder.Skipped(name: "b.png", reason: .unreadable), WallpaperFolder.Skipped(name: "c.jpg", reason: .link),
        ]))
        #expect(WallpaperStatus(listing: listing, undecodable: ["a.jpg", "b.png"]) == .fallback(.noImage(skipped: [
            WallpaperFolder.Skipped(name: "a.jpg", reason: .unreadable), WallpaperFolder.Skipped(name: "b.png", reason: .unreadable),
            WallpaperFolder.Skipped(name: "c.jpg", reason: .link),
        ])))
        #expect(WallpaperStatus(listing: WallpaperFolder.Listing(files: [], skipped: [])) == .fallback(.noImage(skipped: [])))
    }

    // MARK: - The scan, on real files

    /// A new directory of its own, removed after `body`, its permissions
    /// given back first so it can be.
    static func inTemporaryDirectory(_ body: (String) throws -> Void) throws {
        let url = FileManager.default.temporaryDirectory.appending(path: "farsight-wallpapers-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: url, withIntermediateDirectories: false)
        // As a folder chosen in Settings gives it: links resolved, so the
        // listing's paths start with it.
        let directory = url.resolvingSymlinksInPath().path
        defer {
            if let enumerator = FileManager.default.enumerator(atPath: directory) {
                for case let path as String in enumerator {
                    try? FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: "\(directory)/\(path)")
                }
            }
            try? FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: directory)
            try? FileManager.default.removeItem(atPath: directory)
        }
        try body(directory)
    }

    static func write(_ path: String, bytes: Int = 16) {
        #expect(FileManager.default.createFile(atPath: path, contents: Data(repeating: 0xAB, count: bytes)))
    }

    @Test("the scan lists the top level only, takes regular image files, and refuses links and directories")
    func scan() throws {
        try Self.inTemporaryDirectory { root in
            Self.write("\(root)/b.PNG", bytes: 2_048)
            Self.write("\(root)/a.jpg", bytes: 100)
            Self.write("\(root)/notes.txt")
            Self.write("\(root)/.hidden.jpg")
            Self.write("\(root)/._a.jpg")
            try FileManager.default.createDirectory(atPath: "\(root)/nested", withIntermediateDirectories: false)
            Self.write("\(root)/nested/deep.jpg")
            try FileManager.default.createDirectory(atPath: "\(root)/folder.heic", withIntermediateDirectories: false)
            try FileManager.default.createDirectory(atPath: "\(root)/Album.rtfd", withIntermediateDirectories: false)
            try FileManager.default.createSymbolicLink(atPath: "\(root)/link.jpg", withDestinationPath: "\(root)/a.jpg")
            try FileManager.default.createSymbolicLink(atPath: "\(root)/dangling.png", withDestinationPath: "\(root)/gone.png")
            try FileManager.default.createSymbolicLink(atPath: "\(root)/outside.jpg", withDestinationPath: "/etc/hosts")

            let listing = try WallpaperFolder.scan(root).get()
            #expect(listing.files.map(\.name) == ["a.jpg", "b.PNG"])
            #expect(listing.files.map(\.path) == ["\(root)/a.jpg", "\(root)/b.PNG"])
            #expect(listing.files.map(\.size) == [100, 2_048])
            #expect(listing.files.allSatisfy { $0.modified != nil })
            #expect(listing.skipped == [
                WallpaperFolder.Skipped(name: "dangling.png", reason: .link),
                WallpaperFolder.Skipped(name: "folder.heic", reason: .notAFile),
                WallpaperFolder.Skipped(name: "link.jpg", reason: .link),
                WallpaperFolder.Skipped(name: "outside.jpg", reason: .link),
            ])
        }
    }

    @Test("a file flagged hidden is passed over, as a dot file is")
    func hiddenFlag() throws {
        try Self.inTemporaryDirectory { root in
            Self.write("\(root)/flagged.jpg")
            Self.write("\(root)/shown.jpg")
            var url = URL(fileURLWithPath: "\(root)/flagged.jpg")
            var values = URLResourceValues()
            values.isHidden = true
            try url.setResourceValues(values)
            let listing = try WallpaperFolder.scan(root).get()
            #expect(listing.files.map(\.name) == ["shown.jpg"])
            #expect(listing.skipped.isEmpty)
        }
    }

    @Test("the scan sees a file's size and date, so a changed file is a new key")
    func changed() throws {
        try Self.inTemporaryDirectory { root in
            Self.write("\(root)/a.jpg", bytes: 10)
            try FileManager.default.setAttributes([.modificationDate: Date(timeIntervalSince1970: 1_700_000_000)], ofItemAtPath: "\(root)/a.jpg")
            let before = try #require(try WallpaperFolder.scan(root).get().files.first)
            #expect(before.modified == Date(timeIntervalSince1970: 1_700_000_000))
            #expect(try WallpaperFolder.scan(root).get().files.first == before)

            Self.write("\(root)/a.jpg", bytes: 11)
            try FileManager.default.setAttributes([.modificationDate: Date(timeIntervalSince1970: 1_700_000_000)], ofItemAtPath: "\(root)/a.jpg")
            let resized = try #require(try WallpaperFolder.scan(root).get().files.first)
            #expect(resized != before && resized.size == 11)

            try FileManager.default.setAttributes([.modificationDate: Date(timeIntervalSince1970: 1_700_000_100)], ofItemAtPath: "\(root)/a.jpg")
            let touched = try #require(try WallpaperFolder.scan(root).get().files.first)
            #expect(touched != resized && touched.path == resized.path)
        }
    }

    @Test("a file over 64 MiB on disk is refused without being read")
    func oversize() throws {
        try Self.inTemporaryDirectory { root in
            // Sparse: its size is set, not written.
            Self.write("\(root)/big.tiff", bytes: 0)
            let handle = try FileHandle(forWritingTo: URL(fileURLWithPath: "\(root)/big.tiff"))
            try handle.truncate(atOffset: UInt64(WallpaperFolder.maximumFileSize + 1))
            try handle.close()
            Self.write("\(root)/small.tiff")
            let listing = try WallpaperFolder.scan(root).get()
            #expect(listing.files.map(\.name) == ["small.tiff"])
            #expect(listing.skipped == [WallpaperFolder.Skipped(name: "big.tiff", reason: .tooLarge)])
        }
    }

    @Test("more than 500 images on disk: the first 500 by name")
    func manyOnDisk() throws {
        try Self.inTemporaryDirectory { root in
            for i in 0..<503 { Self.write("\(root)/\(i).png", bytes: 1) }
            let listing = try WallpaperFolder.scan(root).get()
            #expect(listing.files.count == 500)
            #expect(listing.files.last?.name == "499.png")
            #expect(listing.skipped.map(\.name) == ["500.png", "501.png", "502.png"])
            #expect(WallpaperStatus(listing: listing).text == "500 wallpapers · 3 skipped (3 past the first 500)")
        }
    }

    @Test("a folder with nothing to show lists as empty, and the status falls back")
    func emptyFolder() throws {
        try Self.inTemporaryDirectory { root in
            Self.write("\(root)/readme.txt")
            let listing = try WallpaperFolder.scan(root).get()
            #expect(listing == WallpaperFolder.Listing(files: [], skipped: []))
            #expect(WallpaperStatus(listing: listing).text == "FarCast's own wallpaper: no image in the folder")
        }
    }

    @Test("a folder that is not there, a file, and one that cannot be listed each say why")
    func failures() throws {
        try Self.inTemporaryDirectory { root in
            #expect(WallpaperFolder.scan("\(root)/nothing") == .failure(.missing))
            Self.write("\(root)/file.jpg")
            #expect(WallpaperFolder.scan("\(root)/file.jpg") == .failure(.notAFolder))

            try FileManager.default.createDirectory(atPath: "\(root)/locked", withIntermediateDirectories: false)
            Self.write("\(root)/locked/a.jpg")
            try FileManager.default.setAttributes([.posixPermissions: 0o000], ofItemAtPath: "\(root)/locked")
            #expect(WallpaperFolder.scan("\(root)/locked") == .failure(.notPermitted))
        }
    }

    @Test("the folder itself may be reached through a link, followed once at the scan; what is in it may not")
    func linkedFolder() throws {
        try Self.inTemporaryDirectory { root in
            try FileManager.default.createDirectory(atPath: "\(root)/real", withIntermediateDirectories: false)
            Self.write("\(root)/real/a.jpg")
            try FileManager.default.createSymbolicLink(atPath: "\(root)/alias", withDestinationPath: "\(root)/real")
            let listing = try WallpaperFolder.scan("\(root)/alias").get()
            // Named in the directory listed, so a link retargeted later is
            // not followed until the next scan.
            #expect(listing.files.map(\.path) == ["\(root)/real/a.jpg"])
            let file = try #require(listing.files.first)
            try FileManager.default.createDirectory(atPath: "\(root)/other", withIntermediateDirectories: false)
            Self.write("\(root)/other/a.jpg")
            try FileManager.default.removeItem(atPath: "\(root)/alias")
            try FileManager.default.createSymbolicLink(atPath: "\(root)/alias", withDestinationPath: "\(root)/other")
            #expect(WallpaperFolder.isUnchanged(file), "still the file listed, in the directory listed")
            #expect(try WallpaperFolder.scan("\(root)/alias").get().files.map(\.path) == ["\(root)/other/a.jpg"])
            try FileManager.default.createSymbolicLink(atPath: "\(root)/file-alias", withDestinationPath: "\(root)/real/a.jpg")
            #expect(WallpaperFolder.scan("\(root)/file-alias") == .failure(.notAFolder))
        }
    }

    @Test("a file is still what the scan took only while it is the same regular file, not a link, under 64 MiB")
    func unchanged() throws {
        try Self.inTemporaryDirectory { root in
            Self.write("\(root)/a.jpg", bytes: 100)
            Self.write("\(root)/b.jpg", bytes: 100)
            Self.write("\(root)/c.jpg", bytes: 100)
            Self.write("\(root)/d.jpg", bytes: 100)
            Self.write("\(root)/outside.jpg", bytes: 100)
            let date = Date(timeIntervalSince1970: 1_700_000_000)
            for name in ["a", "b", "c", "d", "outside"] {
                try FileManager.default.setAttributes([.modificationDate: date], ofItemAtPath: "\(root)/\(name).jpg")
            }
            let files = try WallpaperFolder.scan(root).get().files
            #expect(files.map(\.name) == ["a.jpg", "b.jpg", "c.jpg", "d.jpg", "outside.jpg"])
            #expect(files.allSatisfy(WallpaperFolder.isUnchanged))

            // a: swapped for a link to a file of the same size and date.
            try FileManager.default.removeItem(atPath: "\(root)/a.jpg")
            try FileManager.default.createSymbolicLink(atPath: "\(root)/a.jpg", withDestinationPath: "\(root)/outside.jpg")
            #expect(!WallpaperFolder.isUnchanged(files[0]))
            // b: grown, its date put back.
            Self.write("\(root)/b.jpg", bytes: 101)
            try FileManager.default.setAttributes([.modificationDate: date], ofItemAtPath: "\(root)/b.jpg")
            #expect(!WallpaperFolder.isUnchanged(files[1]))
            // c: the same size, written again later.
            try FileManager.default.setAttributes([.modificationDate: date.addingTimeInterval(1)], ofItemAtPath: "\(root)/c.jpg")
            #expect(!WallpaperFolder.isUnchanged(files[2]))
            // d: gone.
            try FileManager.default.removeItem(atPath: "\(root)/d.jpg")
            #expect(!WallpaperFolder.isUnchanged(files[3]))
            #expect(WallpaperFolder.isUnchanged(files[4]))

            // Over 64 MiB, even as listed: sparse, its size set, not written.
            Self.write("\(root)/big.jpg", bytes: 0)
            let handle = try FileHandle(forWritingTo: URL(fileURLWithPath: "\(root)/big.jpg"))
            try handle.truncate(atOffset: UInt64(WallpaperFolder.maximumFileSize + 1))
            try handle.close()
            let values = try URL(fileURLWithPath: "\(root)/big.jpg").resourceValues(forKeys: [.contentModificationDateKey])
            let big = WallpaperFile(path: "\(root)/big.jpg", name: "big.jpg", size: WallpaperFolder.maximumFileSize + 1, modified: values.contentModificationDate)
            #expect(!WallpaperFolder.isUnchanged(big))
            // A directory where the file was.
            try FileManager.default.createDirectory(atPath: "\(root)/d.jpg", withIntermediateDirectories: false)
            #expect(!WallpaperFolder.isUnchanged(files[3]))
        }
    }

    @Test("the formats a file is decoded as, whatever its name: JPEG, PNG, HEIC, HEIF, WebP and TIFF")
    func formats() {
        #expect(WallpaperFolder.formats == [
            "public.jpeg", "public.png", "public.heic", "public.heif", "org.webmproject.webp", "public.tiff",
        ])
    }

    @Test("the scan writes nothing into the folder")
    func readOnly() throws {
        try Self.inTemporaryDirectory { root in
            Self.write("\(root)/a.jpg")
            let date = Date(timeIntervalSince1970: 1_700_000_000)
            try FileManager.default.setAttributes([.modificationDate: date], ofItemAtPath: root)
            let before = try FileManager.default.contentsOfDirectory(atPath: root).sorted()
            _ = WallpaperFolder.scan(root)
            #expect(try FileManager.default.contentsOfDirectory(atPath: root).sorted() == before)
            let after = try FileManager.default.attributesOfItem(atPath: root)[.modificationDate] as? Date
            #expect(after == date)
        }
    }
}
