import SwiftUI
import FarSightCore

/// The page that saves a copy of an instance's storage keys, over the step it
/// was opened from (ADR 0021 decision 9). It says what is lost without one and
/// what the copy gives away, takes a place and a passphrase typed twice, and
/// says what came of it. It can be left at any time but while the copy is
/// written, and nothing waits for it.
struct InstallKeyCopyPane: View {
    private enum Box { case first, second }

    let journey: InstallJourney
    let copy: KeyCopy
    @FocusState private var focus: Box?
    @Environment(\.palette) private var palette

    private var flow: InstallFlow { journey.flow }
    private var entry: PassphraseEntry { journey.passphrase }

    var body: some View {
        InstallOverPane(title: KeyCopyWords.title, canClose: !flow.isCopying, close: journey.leaveCopy) {
            if flow.isCopying { copying } else { page }
        }
        // The page is left, or the window closed over it: what was typed goes
        // with either.
        .onDisappear { journey.forgetPassphrase() }
    }

    @ViewBuilder private var copying: some View {
        InstallWorking(KeyCopyWords.saving)
        if let place = copy.place { path(place.path) }
        // farcast says nothing on the way of this one.
        if let since = journey.model.runningSince { NoWordNotice(since: since, lastWordAt: nil) }
    }

    @ViewBuilder private var page: some View {
        if let outcome = copy.outcome { said(outcome) } else { about }
        if case .saved? = copy.outcome {
            Button("Done") { journey.leaveCopy() }
                .hudButton(prominent: true)
                .controlSize(.large)
                .keyboardShortcut(.defaultAction)
        } else {
            place
            passphrase
            if !flow.mayCopyKeys(of: copy.name) { InstallNotice(.warning, InstallWords.here(KeyCopyWords.notNow)) }
            HStack(alignment: .firstTextBaseline, spacing: 14) {
                Button(KeyCopyWords.save) { journey.saveCopy() }
                    .hudButton(prominent: true)
                    .controlSize(.large)
                    .keyboardShortcut(.defaultAction)
                    .disabled(!journey.canSaveCopy)
                Text(verbatim: KeyCopyWords.optional).foregroundStyle(palette.secondaryText)
            }
        }
    }

    private func said(_ outcome: KeyCopy.Outcome) -> some View {
        let tone: InstallNotice.Tone = switch outcome {
        case .saved: .good
        case .notMade: .problem
        case .unknown: .warning
        }
        return VStack(alignment: .leading, spacing: 10) {
            InstallNotice(tone, KeyCopyWords.title(outcome)).font(.title3.weight(.semibold))
            ForEach(KeyCopyWords.text(outcome), id: \.self) { Text(verbatim: InstallWords.here($0)).textSelection(.enabled) }
        }
    }

    @ViewBuilder private var about: some View {
        VStack(alignment: .leading, spacing: 10) {
            ForEach(KeyCopyWords.why(copy.name), id: \.self) { Text(verbatim: InstallWords.here($0)) }
        }
        PlanBullets(lines: KeyCopyWords.about(copy.name).map(InstallWords.here))
    }

    private var place: some View {
        VStack(alignment: .leading, spacing: 8) {
            heading(KeyCopyWords.placeTitle)
            Text(verbatim: InstallWords.here(KeyCopyWords.placeAdvice)).foregroundStyle(palette.secondaryText)
            if let place = copy.place {
                path(place.path)
                if let refusal = KeyCopyWords.refusal(place.verdict) { InstallNotice(.problem, refusal) }
            }
            Button(copy.place == nil && copy.outcome == nil ? KeyCopyWords.choose : KeyCopyWords.chooseAnother) { journey.choosePlace() }
                .hudButton()
                .controlSize(.large)
                .disabled(journey.choosesPlace == nil || journey.isChoosingPlace)
        }
    }

    private var passphrase: some View {
        VStack(alignment: .leading, spacing: 8) {
            heading(KeyCopyWords.passphraseTitle)
            Text(verbatim: KeyCopyWords.passphraseAdvice).foregroundStyle(palette.secondaryText)
            box(KeyCopyWords.firstBox, .first, \.typed).onSubmit { focus = .second }
            box(KeyCopyWords.secondBox, .second, \.again)
            if let state = KeyCopyWords.state(entry.state) {
                InstallNotice(entry.state == .ready ? .good : entry.state == .different || entry.state == .tooLong ? .problem : .information, state)
            }
            ForEach(entry.cautions, id: \.self) { InstallNotice(.warning, KeyCopyWords.caution($0)) }
        }
    }

    private func box(_ name: String, _ which: Box, _ text: WritableKeyPath<PassphraseEntry, String>) -> some View {
        SecureField(name, text: Binding(get: { journey.passphrase[keyPath: text] }, set: { journey.passphrase[keyPath: text] = $0 }), prompt: Text(verbatim: name))
            .textFieldStyle(.roundedBorder)
            .focused($focus, equals: which)
            .accessibilityLabel(name)
            .frame(maxWidth: 460)
    }

    private func path(_ path: String) -> some View {
        Text(verbatim: Display.name(path)).monospaced().textSelection(.enabled)
    }

    private func heading(_ text: String) -> some View {
        Text(verbatim: text).font(.title3.weight(.semibold)).accessibilityAddTraits(.isHeader)
    }
}
