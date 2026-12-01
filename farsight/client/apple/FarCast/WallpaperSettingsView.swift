#if os(macOS)
import SwiftUI
import UniformTypeIdentifiers
import FarSightCore
import FarSightUI

/// Settings' Wallpapers tab: the one thing the operator customises on the
/// map. A folder of their own images, or FarCast's own wallpaper; how often
/// the wallpaper changes; and every registered wallpaper with the colours it
/// gives the map, any of which shows at a click.
///
/// Everything goes through the process's one `WallpaperLibrary`, which every
/// window draws, so a change shows in every window at once. The library
/// reads the folder on this Mac only, its top level only, and writes nothing
/// into it; no image leaves the Mac.
struct WallpaperSettingsView: View {
    let library: WallpaperLibrary

    @State private var choosing = false

    var body: some View {
        Form {
            Section {
                Text("The images are read on this Mac only and never leave it. A wallpaper's colours set the map's ground, walls and text; the colours that mean something, a state, a spending level or a kind of connection, never change.")
            }
            .foregroundStyle(.secondary)

            Section {
                folder
                status
            } header: {
                Text("Folder")
            } footer: {
                Text("Only the folder's top level is read: JPEG, PNG, HEIC, HEIF, WebP and TIFF files, each at most 64 MiB, the first 500 by name. Links, hidden files and folders inside it are passed over, and nothing is written into it.")
            }

            Section {
                Picker("Change every", selection: interval) {
                    ForEach(WallpaperSettings.Interval.allCases, id: \.self) { interval in
                        Text(verbatim: interval.title).tag(interval)
                    }
                }
                HStack {
                    Button("Show next") { library.showNext() }
                        .disabled(library.wallpapers.count < 2)
                    Spacer()
                }
            } header: {
                Text("Rotation")
            } footer: {
                Text("Each wallpaper is shown once, in a shuffled order, before any is shown again. The rotation reads only the chosen images.")
            }

            Section {
                grid
            } header: {
                Text("Wallpapers")
            } footer: {
                Text("Beneath each: the ground, the walls, the text and the secondary text it gives the map. Click one to show it now.")
            }
        }
        .formStyle(.grouped)
        .frame(minWidth: 680, idealWidth: 720, minHeight: 560, idealHeight: 760)
        .fileImporter(isPresented: $choosing, allowedContentTypes: [.folder]) { result in
            if case .success(let url) = result {
                library.setFolder(Self.path(of: url))
            }
        }
        .fileDialogDefaultDirectory(library.settings.folder.map { URL(filePath: $0, directoryHint: .isDirectory) })
        // Settings can open before any window has drawn the map, which is
        // what starts the library otherwise. Starting it twice does nothing.
        .onAppear { library.start() }
    }

    // MARK: - The folder

    private var folder: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .firstTextBaseline) {
                if let path = library.settings.folder {
                    Text(verbatim: Display.name(path))
                        .font(.body.monospaced())
                        .textSelection(.enabled)
                } else {
                    Text("None: the map shows FarCast's own wallpaper.")
                        .foregroundStyle(.secondary)
                }
                Spacer()
                Button("Choose…") { choosing = true }
            }
            HStack {
                Button("Use FarCast's own wallpaper") { library.useBuiltIn() }
                Button("Rescan") { library.rescan() }
                Spacer()
            }
            .disabled(library.settings.folder == nil)
        }
        .padding(.vertical, 2)
    }

    @ViewBuilder
    private var status: some View {
        Label {
            Text(verbatim: library.status.text)
        } icon: {
            if case .fallback = library.status {
                Image(systemName: "exclamationmark.triangle.fill")
                    .foregroundStyle(.orange)
            } else {
                Image(systemName: "photo.on.rectangle")
                    .foregroundStyle(.secondary)
            }
        }
        if let registering = library.registering {
            ProgressView(value: Double(registering.done), total: Double(max(registering.total, 1))) {
                Text(verbatim: "Measuring the images: \(registering.done) of \(registering.total)")
                    .font(.callout)
                    .foregroundStyle(.secondary)
            }
        }
    }

    /// The folder's path as Settings keeps it: a folder's URL ends in "/",
    /// which the setting's own check refuses.
    static func path(of url: URL) -> String {
        var path = url.standardizedFileURL.path(percentEncoded: false)
        while path.count > 1, path.hasSuffix("/") {
            path.removeLast()
        }
        return path
    }

    // MARK: - The interval

    private var interval: Binding<WallpaperSettings.Interval> {
        Binding(get: { library.settings.interval }, set: { library.setInterval($0) })
    }

    // MARK: - The grid

    @ViewBuilder
    private var grid: some View {
        if library.wallpapers.isEmpty {
            Text("No wallpaper is registered yet.")
                .foregroundStyle(.secondary)
        } else {
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 150, maximum: 220), spacing: 16)], alignment: .leading, spacing: 18) {
                ForEach(library.wallpapers) { wallpaper in
                    WallpaperTile(wallpaper: wallpaper, current: wallpaper.source == library.current) {
                        library.show(wallpaper.source)
                    }
                }
            }
            .padding(.vertical, 6)
        }
    }
}

/// One registered wallpaper: its thumbnail, as the map shows it, the colours
/// it gives the map, and its name. The one shown now is marked.
private struct WallpaperTile: View {
    let wallpaper: RegisteredWallpaper
    let current: Bool
    let show: () -> Void

    private static let corner = RoundedRectangle(cornerRadius: 8, style: .continuous)

    var body: some View {
        Button(action: show) {
            VStack(alignment: .leading, spacing: 6) {
                Color.clear
                    .frame(height: 96)
                    .frame(maxWidth: .infinity)
                    .overlay {
                        Image(decorative: wallpaper.thumbnail, scale: 1)
                            .resizable()
                            .interpolation(.high)
                            .scaledToFill()
                    }
                    .clipShape(Self.corner)
                    .overlay {
                        Self.corner
                            .strokeBorder(current ? AnyShapeStyle(.tint) : AnyShapeStyle(.separator), lineWidth: current ? 3 : 1)
                    }
                    .overlay(alignment: .topTrailing) {
                        if current {
                            Image(systemName: "checkmark.circle.fill")
                                .font(.title3)
                                .symbolRenderingMode(.palette)
                                .foregroundStyle(.white, .tint)
                                .padding(6)
                        }
                    }
                Swatches(palette: wallpaper.palette)
                Text(verbatim: wallpaper.source.name)
                    .font(.callout)
                    .lineLimit(1)
                    .truncationMode(.middle)
                Text(current ? "Shown now" : " ")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(Text(verbatim: wallpaper.source.name))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: wallpaper.source.name))
        .accessibilityValue(current ? Text("shown now") : Text(verbatim: ""))
        .accessibilityHint(Text("Shows this wallpaper now"))
        .accessibilityAddTraits(current ? [.isButton, .isSelected] : [.isButton])
    }
}

/// The colours a wallpaper gives the map: its ground, its walls, its text and
/// its secondary text. The colours that mean something are the same for
/// every wallpaper, so they are not shown.
private struct Swatches: View {
    let palette: Palette

    var body: some View {
        HStack(spacing: 4) {
            swatch(palette.ground, "ground")
            swatch(palette.wall, "walls")
            swatch(palette.text, "text")
            swatch(palette.secondaryText, "secondary text")
        }
    }

    private func swatch(_ color: Color, _ name: String) -> some View {
        RoundedRectangle(cornerRadius: 3, style: .continuous)
            .fill(color)
            .frame(width: 24, height: 14)
            .overlay {
                RoundedRectangle(cornerRadius: 3, style: .continuous)
                    .strokeBorder(.separator, lineWidth: 0.5)
            }
            .help(Text(verbatim: name))
    }
}
#endif
