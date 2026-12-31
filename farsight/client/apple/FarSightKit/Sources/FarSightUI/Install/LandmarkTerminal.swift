import SwiftUI
import FarSightCore

/// Cloud Shell's terminal, drawn: what it says at one moment, with what the
/// operator types or copies marked. Its lines are no text to select, and an
/// ID in one is a bar, so nobody copies from the drawing.
struct LandmarkTerminal: View {
    struct Line {
        /// What Cloud Shell prints.
        var says = ""
        /// What the operator types after it.
        var types = ""
        /// The line to look for, or to copy.
        var isMarked = false
        /// Drawn on as bars, as an ID would be.
        var bars = 0
    }

    let lines: [Line]
    /// What VoiceOver says of it, after "Drawing of Cloud Shell: ".
    let spoken: String
    /// Beside a step's text, at the width of the other landmarks.
    var isSmall = false
    @Environment(\.palette) private var palette

    private static var shape: RoundedRectangle { RoundedRectangle(cornerRadius: 8, style: .continuous) }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 6) {
                Image(systemName: "greaterthan.square")
                Text(verbatim: isSmall ? "Cloud Shell" : "Cloud Shell in your browser, drawn")
            }
            .font(.caption2)
            .foregroundStyle(LandmarkColors.terminalText.opacity(0.8))
            .padding(.horizontal, 10)
            .padding(.vertical, 5)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(LandmarkColors.terminalBar)
            VStack(alignment: .leading, spacing: 5) {
                ForEach(Array(lines.enumerated()), id: \.offset) { _, line in
                    draw(line)
                }
            }
            .font(.caption.monospaced())
            .foregroundStyle(LandmarkColors.terminalText)
            .padding(10)
        }
        .frame(width: isSmall ? 172 : nil)
        .background(LandmarkColors.terminal)
        .clipShape(Self.shape)
        .overlay(Self.shape.strokeBorder(palette.panelStroke))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: "Drawing of Cloud Shell: \(spoken)"))
        .accessibilityAddTraits(.isImage)
    }

    private func draw(_ line: Line) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            Text("\(Text(verbatim: line.says))\(Text(verbatim: line.types).bold().foregroundStyle(LandmarkColors.terminalMark))")
                .foregroundStyle(line.isMarked ? LandmarkColors.terminalMark : LandmarkColors.terminalText)
                .fixedSize(horizontal: line.bars > 0, vertical: true)
            ForEach(0..<line.bars, id: \.self) { _ in
                RoundedRectangle(cornerRadius: 2)
                    .fill(line.isMarked ? LandmarkColors.terminalMark.opacity(0.55) : LandmarkColors.terminalText.opacity(0.4))
                    .frame(maxWidth: 64)
                    .frame(height: 7)
            }
        }
        .padding(.horizontal, line.isMarked ? 6 : 0)
        .padding(.vertical, line.isMarked ? 4 : 0)
        .overlay {
            if line.isMarked { RoundedRectangle(cornerRadius: 5).strokeBorder(LandmarkColors.terminalMark, lineWidth: 1.5) }
        }
    }
}

extension LandmarkTerminal {
    /// Where the copied text goes.
    static let paste = LandmarkTerminal(
        lines: [Line(says: "Welcome to Cloud Shell!"), Line(says: "cloudshell:~$ ", types: InstallWords.isTouch ? "Paste" : "⌘V")],
        spoken: InstallWords.isTouch ? "its prompt, where you paste" : "its prompt, where you paste with Command V", isSmall: true
    )

    /// The setup's one question, its answer typed.
    static func question(_ setup: SetupDocument) -> LandmarkTerminal {
        let project = Display.name(setup.project)
        let asks = Line(says: "\(CloudShellWords.question(setup.origin)) (project \(project)) [y/N] ", types: "y")
        return switch setup.origin {
        case .setup:
            LandmarkTerminal(
                lines: [Line(says: "Billing account:", bars: 1), asks],
                spoken: "it names a billing account, then asks whether to make the new project and the setup, and y is typed"
            )
        case .given:
            LandmarkTerminal(lines: [asks], spoken: "it asks whether to create the setup in your project, and y is typed")
        }
    }

    /// The question that comes only when a count is not 0 or was not read,
    /// answered as the guide recommends.
    static func secondQuestion(_ setup: SetupDocument) -> LandmarkTerminal {
        LandmarkTerminal(
            lines: [Line(says: "\(CloudShellWords.secondQuestion) (project \(Display.name(setup.project))) [y/N] ", types: "n")],
            spoken: "it asks whether to go on past a Workload Identity count, and n is typed"
        )
    }

    /// How the setup ends, the line to bring back marked.
    static let lineBack = LandmarkTerminal(
        lines: [
            Line(says: CloudShellWords.setupComplete),
            Line(says: CloudShellWords.beforeTheLine),
            Line(says: "s1", isMarked: true, bars: 8),
        ],
        spoken: "it says Setup complete, asks for the next line to be pasted back, and prints that line, which begins with s1"
    )

    /// How a teardown ends, the two lines that decide marked.
    static let teardownEnd = LandmarkTerminal(
        lines: [Line(says: CloudShellWords.poolDeleted, isMarked: true), Line(says: CloudShellWords.teardownComplete, isMarked: true)],
        spoken: "it says pool: deleted, and at the end Teardown complete"
    )

    static func teardownQuestion(_ command: PlanCommand, project: String?) -> LandmarkTerminal {
        let named = project.map(Display.name) ?? "…"
        return LandmarkTerminal(
            lines: [Line(says: "\(CloudShellWords.teardownQuestion(command)) (project \(named)) [y/N] ", types: "y")],
            spoken: "it asks whether to remove the setup, and y is typed"
        )
    }
}
