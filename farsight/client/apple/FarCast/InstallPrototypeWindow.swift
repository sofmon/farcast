#if os(macOS)
import Observation
import SwiftUI
import FarSightCore
import FarSightFixtures
import FarSightUI

/// The install wizard's prototype (docs/design/install-wizard-design.md §11,
/// W1), for the whole app: the wizard and its fixture runs are held here and
/// never by the window, so closing the window stops no run and opening it
/// again finds the wizard where it was. Nothing in it runs `farcast`, opens
/// an address or reaches Google.
@Observable
@MainActor
final class InstallPrototypeApp {
    private(set) var course = InstallCourse.smooth
    let model: InstallModel
    /// Which step the window is on, kept with the wizard for the same reason.
    let journey: InstallJourney
    /// It also stands in for the panel that asks where a file goes.
    private var runner: InstallFixtureRunner

    init() {
        let runner = InstallFixtureRunner(course: .smooth)
        self.runner = runner
        let model = InstallModel(
            flow: InstallFixtures.flow(farcastConfirmed: true),
            runner: runner,
            // The wizard says which address it would open, and the words at
            // the top of the window that none is.
            open: { _ in },
            pasteboard: SystemPasteboard()
        )
        self.model = model
        journey = InstallJourney(model: model)
        journey.choosesPlace = { [weak self] suggested in await self?.runner.choosePlace(suggested) }
    }

    /// Starts the wizard again, on another course of events; not while a run
    /// makes or sends something.
    func play(_ course: InstallCourse) {
        let next = InstallFixtureRunner(course: course)
        guard model.restart(flow: InstallFixtures.flow(farcastConfirmed: course != .noFarcast), runner: next) else { return }
        runner = next
        self.course = course
    }
}

/// The prototype's window. The words at its top say that nothing in it is
/// real, and so do its title and the menu command and the button that open it.
struct InstallPrototypeWindow: View {
    static let id = "install"
    /// What opens it, by a name nobody takes for the installer.
    static let command = "Try the install wizard (illustrative)…"

    let app: InstallPrototypeApp
    var body: some View {
        InstallWindow(
            journey: app.journey,
            prototype: InstallPrototype(
                courses: InstallCourse.allCases.map { InstallPrototype.Choice(id: $0.id, title: $0.title) },
                course: app.course.id,
                play: { id in InstallCourse(rawValue: id).map(app.play) },
                lines: InstallFixtures.cloudShellLines
            )
        )
        .frame(minWidth: InstallWindow.minimumWindow.width, minHeight: InstallWindow.minimumWindow.height)
    }
}

/// The prototype's menu command, after New Window.
struct InstallPrototypeCommands: Commands {
    @Environment(\.openWindow) private var openWindow

    var body: some Commands {
        CommandGroup(after: .newItem) {
            Button(InstallPrototypeWindow.command) { openWindow(id: InstallPrototypeWindow.id) }
        }
    }
}
#endif
