import SwiftUI
import FarSightCore

/// A sentence that is more than prose: something to know, to mind, or that
/// went wrong. Its symbol and its words say which, never its colour alone.
struct InstallNotice: View {
    enum Tone { case information, warning, problem, good }

    let tone: Tone
    let text: String
    @Environment(\.palette) private var palette

    init(_ tone: Tone, _ text: String) {
        self.tone = tone
        self.text = text
    }

    var body: some View {
        Label {
            Text(verbatim: text)
                .frame(maxWidth: .infinity, alignment: .leading)
        } icon: {
            Image(systemName: symbol).foregroundStyle(colour)
        }
        .accessibilityElement(children: .combine)
    }

    private var symbol: String {
        switch tone {
        case .information: "info.circle"
        case .warning: "exclamationmark.triangle.fill"
        case .problem: "xmark.octagon.fill"
        case .good: "checkmark.circle.fill"
        }
    }

    private var colour: Color {
        switch tone {
        case .information: palette.focus
        case .warning: palette.warning
        case .problem: palette.critical
        case .good: palette.running
        }
    }
}

/// What a run said when it failed: farcast's own words, escaped as every
/// string from outside the app is.
struct InstallFailureNotice: View {
    let failure: InstallFailure

    var body: some View {
        InstallNotice(.problem, Display.message(failure.message))
    }
}

/// Text to copy whole: shown monospaced and scrolled, with one button.
struct CopyBlock: View {
    let model: InstallModel
    /// The button's name for it: "Copy the setup".
    let name: String
    let text: String
    var sha256: String? = nil
    var height: CGFloat = 160
    @Environment(\.palette) private var palette

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            ScrollView([.vertical, .horizontal]) {
                Text(verbatim: text)
                    .font(.callout.monospaced())
                    .textSelection(.enabled)
                    .padding(10)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            .frame(height: height)
            .background(palette.ground, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
            HStack(alignment: .firstTextBaseline, spacing: 12) {
                CopyButton(model: model, name: name, text: text)
                if let sha256 {
                    Text(verbatim: "SHA-256 \(sha256)")
                        .font(.caption.monospaced())
                        .foregroundStyle(palette.secondaryText)
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .textSelection(.enabled)
                        .help(Text(verbatim: sha256))
                }
            }
        }
    }
}

/// Copies one text, and says so in its own place for a moment.
struct CopyButton: View {
    let model: InstallModel
    let name: String
    let text: String

    var body: some View {
        Button {
            model.copy(text)
        } label: {
            if model.justCopied == text {
                Label("Copied", systemImage: "checkmark")
            } else {
                Label { Text(verbatim: name) } icon: { Image(systemName: "doc.on.doc") }
            }
        }
    }
}

/// The steps of the run in progress, each ticked as it ends. It says how
/// long has passed and never how much is left: nobody knows.
struct PhaseList: View {
    let phases: [PhaseProgress]
    let since: Date?
    @Environment(\.palette) private var palette

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            ForEach(phases) { phase in
                HStack(alignment: .firstTextBaseline, spacing: 10) {
                    mark(phase.state).frame(width: 20)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(verbatim: InstallWords.phase(phase.phase))
                            .foregroundStyle(phase.state == .toDo ? palette.secondaryText : palette.text)
                        if case .waiting(_, let retryIn) = phase.state {
                            Text(verbatim: "Not ready yet. Checking again in \(Plural.count(retryIn, "second", "seconds")).")
                                .font(.callout)
                                .foregroundStyle(palette.secondaryText)
                        }
                    }
                }
                .accessibilityElement(children: .ignore)
                // In its label: a value given to such an element did not reach
                // the accessibility tree of a hosted window.
                .accessibilityLabel(Text(verbatim: "\(InstallWords.phase(phase.phase)), \(spoken(phase.state))"))
            }
            if let since {
                TimelineView(.periodic(from: since, by: 1)) { timeline in
                    let seconds = max(Int(timeline.date.timeIntervalSince(since)), 0)
                    Text(verbatim: "\(seconds / 60):\(seconds % 60 < 10 ? "0" : "")\(seconds % 60) so far")
                        .font(.callout.monospacedDigit())
                        .foregroundStyle(palette.secondaryText)
                }
            }
        }
    }

    @ViewBuilder private func mark(_ state: PhaseProgress.State) -> some View {
        switch state {
        case .toDo: Image(systemName: "circle").foregroundStyle(palette.tertiaryText)
        case .going, .waiting: ProgressView().controlSize(.small)
        case .done: Image(systemName: "checkmark.circle.fill").foregroundStyle(palette.running)
        }
    }

    private func spoken(_ state: PhaseProgress.State) -> String {
        switch state {
        case .toDo: "not started"
        case .going: "in progress"
        case .waiting: "not ready yet, and asked again by itself"
        case .done: "done"
        }
    }
}
