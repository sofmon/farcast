import Foundation

/// The one thing the operator customises on the map: where its wallpapers
/// come from, and how often they change.
///
/// A folder on this Mac, or none, for FarCast's own wallpaper. The images in
/// it are read on this Mac only and never leave it; nothing is written into
/// the folder (`WallpaperFolder`).
public struct WallpaperSettings: Codable, Sendable, Equatable {
    /// An absolute directory path, or nil for FarCast's own wallpaper.
    public var folder: String?
    public var interval: Interval

    public init(folder: String? = nil, interval: Interval = .standard) {
        self.folder = folder
        self.interval = interval
    }

    /// How often the wallpaper changes, in minutes; `never` keeps the one
    /// shown until the operator picks another.
    public enum Interval: Int, Codable, Sendable, CaseIterable {
        case never = 0
        case oneMinute = 1
        case fiveMinutes = 5
        case fifteenMinutes = 15
        case thirtyMinutes = 30
        case oneHour = 60

        public static let standard = Interval.fiveMinutes

        /// Nil for `never`.
        public var duration: Duration? {
            self == .never ? nil : .seconds(rawValue * 60)
        }

        /// Settings' word for it: "Never", "1 minute", "5 minutes", "1 hour".
        public var title: String {
            switch self {
            case .never: "Never"
            case .oneHour: "1 hour"
            case .oneMinute, .fiveMinutes, .fifteenMinutes, .thirtyMinutes: Plural.count(rawValue, "minute", "minutes")
            }
        }
    }

    private enum CodingKeys: String, CodingKey {
        case folder, interval
    }

    /// An interval this build does not know loads as the standard one, so a
    /// newer build's record keeps its folder here.
    public init(from decoder: any Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        folder = try container.decodeIfPresent(String.self, forKey: .folder)
        let minutes = try container.decodeIfPresent(Int.self, forKey: .interval)
        interval = minutes.flatMap(Interval.init(rawValue:)) ?? .standard
    }

    /// Why `folder` cannot be read as a folder of wallpapers, without
    /// touching the disk; nil when it is none, or an absolute path with no
    /// "~", ".", "..", empty part or trailing "/".
    public var folderProblem: WallpaperFolder.Failure? {
        guard let folder else { return nil }
        return CLISettings.isCanonicalAbsolute(folder) ? nil : .notAbsolute
    }
}

/// Kept in UserDefaults directly, as `CLISettingsStore` keeps its settings:
/// SwiftUI's AppStorage wrapper is outside the source gate's attribute set.
public struct WallpaperSettingsStore {
    public static let key = "farsight.wallpaper.settings.v1"

    private let defaults: UserDefaults

    public init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
    }

    /// The defaults when absent or undecodable: FarCast's own wallpaper,
    /// changing every five minutes once there is more than one.
    public func load() -> WallpaperSettings {
        guard let data = defaults.data(forKey: Self.key),
              let settings = try? JSONDecoder().decode(WallpaperSettings.self, from: data) else { return WallpaperSettings() }
        return settings
    }

    public func save(_ settings: WallpaperSettings) {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        guard let data = try? encoder.encode(settings) else { return }
        defaults.set(data, forKey: Self.key)
    }

    public func clear() {
        defaults.removeObject(forKey: Self.key)
    }
}
