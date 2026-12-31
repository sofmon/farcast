import SwiftUI
import FarSightCore

/// What to do at Google, a pane each, the one to do now lit; and under them
/// the box for the one line that comes back.
struct GoogleChoices: View {
    let journey: InstallJourney
    @Environment(\.installSize) private var size
    @Environment(\.palette) private var palette

    private var model: InstallModel { journey.model }
    /// Everything at Google is done: the line that came back says so.
    private var isPast: Bool { journey.flow.screen == .checking || journey.isDone(.google) || journey.isLineGood }

    var body: some View {
        VStack(spacing: size == .wide ? 12 : 8) {
            if let setup = journey.flow.setup {
                row(1, "Open Cloud Shell") {
                    Button { journey.openCloudShell() } label: { Label("Open", systemImage: "arrow.up.forward.app") }
                }
                row(2, "Copy the setup, paste it there") {
                    if journey.isCopied, journey.at == 2 {
                        done(2)
                    } else {
                        Button { journey.copy(setup.block, at: 2) } label: { Label("Copy", systemImage: "doc.on.doc") }
                            .accessibilityLabel(Text(verbatim: GoogleWords.copySetup))
                    }
                }
                row(3, "Authorize it, if it asks") { done(3) }
                row(4, "Answer y when it asks") { done(4) }
                row(5, "Copy the last line it prints") { EmptyView() }
                InstallPane(depth: 1.2, padding: 12, isChosen: !isPast && journey.at == 5, alignment: .leading, fills: false) { foot }
            } else if isPast {
                ForEach(Array(["Open Cloud Shell", "Copy the setup, paste it there", "Authorize it", "Answer y", "Copy the last line it prints"].enumerated()), id: \.offset) { at, title in
                    row(at + 1, title) { EmptyView() }
                }
                InstallPane(depth: 1.2, padding: 12, alignment: .leading, fills: false) { foot }
            } else {
                InstallWaiting(journey: journey, text: "Reading this install's setup…")
            }
        }
    }

    /// The operator says when a step in the browser is done, and the next
    /// one lights.
    @ViewBuilder private func done(_ number: Int) -> some View {
        if journey.at == number {
            Button("Done") {
                journey.at = number + 1
                // The last one is pasted here, under the explanation.
                if number == 4 { journey.isHelpOpen = false }
            }
        }
    }

    private func row(_ number: Int, _ title: String, @ViewBuilder _ act: () -> some View) -> some View {
        let isNow = !isPast && journey.at == number
        return InstallRow(
            number: number, title: title, isNow: isNow, isBehind: isPast || number < journey.at, isOpen: !isPast,
            isExplained: isNow && journey.isHelpOpen, press: { journey.look(at: number, copiesAt: 2, opens: size != .wide) }, act: act
        )
    }

    /// Back to the five steps, from the first. With the line still in its box
    /// all of them would look done, with nothing to copy.
    func showAgain() {
        model.edit { $0.pasted = "" }
        journey.beginPaste()
        model.send(.back)
    }

    @ViewBuilder private var foot: some View {
        if journey.flow.screen == .checking {
            if let failure = journey.flow.failure {
                let isOther = failure.kind == .setupMismatch
                VStack(alignment: .leading, spacing: 10) {
                    InstallFailureNotice(failure: failure).font(size == .phone ? .callout : .title3)
                    HStack(spacing: 10) {
                        // Beside another farcast there is only to look again.
                        if !journey.flow.isAnotherAtWork {
                            if isOther { Button("Remove this install…") { journey.remove() }.hudButton(prominent: true) }
                            Button("Show the setup again") { showAgain() }.hudButton()
                        }
                    }
                    .controlSize(.large)
                }
            } else {
                PhaseList(phases: journey.flow.phases, since: model.runningSince, lastWordAt: journey.flow.lastWordAt).font(size == .phone ? .callout : .title3)
            }
        } else if journey.isDone(.google) {
            InstallNotice(.good, "Google lets this \(InstallWords.device) in.").font(size == .phone ? .callout : .title3)
        } else {
            GoogleLine(model: model, isRefused: journey.flow.failure?.kind == .lineRefused, isNow: journey.at == 5)
        }
    }
}

/// The one line that comes back: pasted with a press, never typed, and said
/// at once to be right or not.
struct GoogleLine: View {
    let model: InstallModel
    let isRefused: Bool
    let isNow: Bool
    @FocusState private var isFocused: Bool
    @Environment(\.palette) private var palette
    @Environment(\.installSize) private var size

    /// There is nothing to paste: farcast kept the line.
    private var isKept: Bool { model.flow.isLineKept }

    private var verdict: (tone: InstallNotice.Tone, text: String)? {
        if isRefused { return (.problem, GoogleWords.refusedByFarcast(model.flow.failure?.field)) }
        if model.flow.isSetupInTheBox { return (.problem, GoogleWords.setupInTheBox) }
        return model.flow.pastedLine == .empty ? nil : GoogleWords.verdict(model.flow.pastedLine)
    }

    var body: some View {
        HStack(spacing: size == .phone ? 10 : 14) {
            Group {
                if verdict?.tone == .good {
                    HStack(spacing: size == .phone ? 10 : 14) {
                        Image(systemName: "checkmark.circle.fill").font(.system(size: 24)).foregroundStyle(palette.running).frame(width: 28).accessibilityHidden(true)
                        Text(verbatim: "That is the right line.")
                    }
                } else if let verdict {
                    InstallNotice(verdict.tone, verdict.text)
                } else {
                    HStack(spacing: size == .phone ? 10 : 14) {
                        Image(systemName: isKept ? "checkmark.circle" : "arrow.turn.down.right")
                            .foregroundStyle(palette.focus).frame(width: 28).accessibilityHidden(true)
                        Text(verbatim: isKept ? GoogleWords.keptLine : "Then paste it here").fontWeight(isNow ? .semibold : .regular)
                    }
                }
            }
            .font(size == .phone ? .callout : verdict?.tone == .good || (verdict == nil && !isKept) ? .title2 : .title3)
            .fixedSize(horizontal: false, vertical: true)
            .frame(maxWidth: .infinity, alignment: .leading)
            if verdict?.tone == .good {
                Button("Clear") { model.edit { $0.pasted = "" } }.hudButton()
            } else {
                PasteButton(payloadType: String.self) { strings in
                    if let text = strings.first { model.paste(text) }
                }
                .buttonStyle(.borderedProminent)
                .buttonBorderShape(.capsule)
                .tint(isNow ? .accentColor : .gray)
            }
        }
        .controlSize(size == .phone ? .regular : .large)
        .frame(minHeight: size == .phone ? 40 : 44)
        #if os(macOS)
        // ⌘V anywhere on this step, too.
        .focusable()
        .focusEffectDisabled()
        .focused($isFocused)
        .pasteDestination(for: String.self) { strings in if let text = strings.first { model.paste(text) } }
        .onAppear { isFocused = true }
        #endif
        .onChange(of: verdict?.text) { _, text in
            if let text { AccessibilityNotification.Announcement(text).post() }
        }
    }
}
