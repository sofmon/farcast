import SwiftUI
import FarSightCore

/// What marks the wizard as a prototype and steers it: the course of events
/// it plays, and what Cloud Shell would have printed, since none is asked.
public struct InstallPrototype {
    public struct Choice: Identifiable, Equatable, Sendable {
        public var id: String
        public var title: String

        public init(id: String, title: String) {
            self.id = id
            self.title = title
        }
    }

    public var courses: [Choice]
    public var course: String
    public var play: (String) -> Void
    /// What the setup would print, by name: the line itself, and lines that
    /// are wrong in the ways a paste goes wrong.
    public var lines: (SetupDocument) -> [(title: String, text: String)]

    public init(
        courses: [Choice], course: String, play: @escaping (String) -> Void,
        lines: @escaping (SetupDocument) -> [(title: String, text: String)]
    ) {
        self.courses = courses
        self.course = course
        self.play = play
        self.lines = lines
    }
}

/// The prototype's own, at the top right and out of the way: that nothing in
/// the window is real, the lines Cloud Shell would have printed, and the
/// courses of events it can play.
struct InstallPrototypeTools: View {
    let journey: InstallJourney
    let prototype: InstallPrototype
    @Environment(\.palette) private var palette
    @Environment(\.installSize) private var size

    static let words = "Illustrative: nothing here runs farcast, opens a browser, saves a file or reaches a cloud"

    /// The setup whose line Cloud Shell would print, on the screen that
    /// waits for it.
    private var printing: SetupDocument? { journey.flow.screen == .google ? journey.flow.setup : nil }

    var body: some View {
        HStack(spacing: 8) {
            if size == .phone {
                Menu {
                    if let printing { lines(printing) }
                    courses
                } label: {
                    Text(verbatim: "Illustrative").font(.caption2.weight(.semibold)).foregroundStyle(palette.illustrative)
                }
                .accessibilityHint(Self.words)
            } else {
                Text(verbatim: size == .wide ? Self.words : "Illustrative")
                    .foregroundStyle(palette.illustrative)
                    .help(Self.words)
                if let printing {
                    Menu("Cloud Shell prints…") { lines(printing) }
                        .help("Copies what Cloud Shell would print, for you to paste below")
                }
                Menu("Play…") { courses }
                    .help("Starts the prototype again, with another course of events, once no run is at work")
            }
        }
        .fixedSize()
        .font(.callout)
        .controlSize(.small)
        .frame(maxWidth: .infinity, alignment: .trailing)
        .padding(.top, size == .phone ? 10 : 12)
        .padding(.trailing, size == .phone ? 24 : 16)
    }

    private func lines(_ setup: SetupDocument) -> some View {
        ForEach(prototype.lines(setup), id: \.title) { line in
            Button(line.title) { journey.model.copy(line.text) }
        }
    }

    private var courses: some View {
        ForEach(prototype.courses) { course in
            Button {
                prototype.play(course.id)
            } label: {
                if course.id == prototype.course {
                    Label(course.title, systemImage: "checkmark")
                } else {
                    Text(verbatim: course.title)
                }
            }
            // `InstallModel.restart` refuses it then.
            .disabled(journey.flow.isBusy)
        }
    }
}
