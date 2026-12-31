import SwiftUI
import FarSightCore
import FarSightFixtures
import FarSightUI

/// The "farcast" app. On macOS one window draws the Connected view: what the
/// operator's own `farcast` reads from their instances when they press
/// Refresh (ADR 0021 decision 9, amended 2026-11-12). Settings records and
/// confirms the tools it runs and where the map's wallpapers come from, a
/// second window shows the illustrative world, and a third plays the install
/// wizard's prototype against fixtures. On iPhone, iPad and Vision
/// Pro it draws the illustrative fixture over FarCast's own wallpaper, until
/// those devices have a device leaf and the read route.
@main
struct FarCastApp: App {
    #if os(macOS)
    @State private var connected = ConnectedApp()
    @State private var install = InstallPrototypeApp()
    #endif

    // Both map windows are principal windows whose full-screen behaviour is
    // enabled, so the green button enters full screen, and Option-click on
    // it still zooms, as macOS does. A single Window scene is not a
    // principal window by default, and its green button would only zoom.
    var body: some Scene {
        WindowGroup("FarCast") {
            #if os(macOS)
            ConnectedRoot(app: connected)
                .frame(minWidth: WorldScreen.minimumWindow.width, minHeight: WorldScreen.minimumWindow.height)
                .windowFullScreenBehavior(.enabled)
            #else
            FixtureRoot()
            #endif
        }
        #if os(macOS)
        .windowStyle(.hiddenTitleBar)
        .defaultSize(width: 1440, height: 900)
        .windowResizability(.contentMinSize)
        .windowManagerRole(.principal)
        .commands {
            InstallPrototypeCommands()
            QuitCommands(app: connected)
        }
        #endif
        #if os(macOS)
        // No smaller than a focused app can be drawn whole in.
        Window("Illustrative world", id: "illustrative") {
            FixtureRoot(marked: true)
                .frame(minWidth: WorldScreen.minimumWindow.width, minHeight: WorldScreen.minimumWindow.height)
                .windowFullScreenBehavior(.enabled)
        }
        .windowStyle(.hiddenTitleBar)
        .defaultSize(width: 1440, height: 900)
        .windowResizability(.contentMinSize)
        .windowManagerRole(.principal)
        // The prototype's own menu command opens it, so the scene's Window
        // menu item is left out. Nor does the window come back by itself at
        // launch.
        Window("Install wizard (illustrative)", id: InstallPrototypeWindow.id) {
            InstallPrototypeWindow(app: install)
        }
        .windowStyle(.hiddenTitleBar)
        .defaultSize(InstallWindow.bestWindow)
        .windowResizability(.contentMinSize)
        .restorationBehavior(.disabled)
        .commandsRemoved()
        // Two tabs: the paths farcast runs with, and the wallpapers, the one
        // thing the operator customises on the map.
        Settings {
            TabView {
                Tab("Command line", systemImage: "terminal") {
                    CLISettingsView(app: connected)
                }
                Tab("Wallpapers", systemImage: "photo.on.rectangle") {
                    WallpaperSettingsView(library: .shared)
                }
            }
        }
        #endif
    }
}

/// The illustrative fixture's world, kept under the fixture's own
/// arrangement key, apart from any live instance's. When `marked`, the map
/// says so (`WorldScreen`'s `marked`): on macOS it shares the app with the
/// Connected view.
private struct FixtureRoot: View {
    var marked = false
    @State private var loaded = Result { try Fixtures.world() }

    var body: some View {
        switch loaded {
        case .success(let world):
            WorldScreen(world: world, store: ArrangementStore(), marked: marked)
        case .failure(let error):
            ContentUnavailableView(
                "The world could not be drawn",
                systemImage: "exclamationmark.triangle",
                description: Text(String(describing: error))
            )
        }
    }
}
