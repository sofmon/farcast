#if os(macOS)
import SwiftUI
import UniformTypeIdentifiers
import FarSightCore
import FarSightUI

/// Settings' Command line tab: the paths the Connected view runs `farcast`
/// with, confirmed once (ADR 0021 decision 9, amended 2026-11-12). The
/// Wallpapers tab is `WallpaperSettingsView`.
///
/// The form starts from the confirmed paths, or from a blank farcast path and
/// the configuration directory at its standard place: farcast's path is
/// never guessed.
/// Check runs `farcast version` and `farcast instances` on exactly this form,
/// with a reader of it; Confirm keeps the form only once that Check has
/// succeeded, and any edit after it takes Confirm away again.
struct CLISettingsView: View {
    let app: ConnectedApp

    @State private var draft: CLISettings
    @State private var checked: Checked?
    @State private var checking = false
    @State private var picking: CLISettings.Field?
    @State private var forgetting = false
    @State private var copyName = ""
    @State private var copyNote: String?

    /// The last Check: the form it ran on, and what came back. On success
    /// it keeps the reader it used, whose listing allowed the names the
    /// terminal command may be copied for.
    private struct Checked {
        var draft: CLISettings
        var outcome: Outcome

        enum Outcome {
            case listed(CLIReader, CLIListing)
            case failed(ReadFailure)
        }
    }

    init(app: ConnectedApp) {
        self.app = app
        _draft = State(initialValue: app.confirmed?.settings ?? CLISettings.suggested(home: NSHomeDirectory()))
    }

    var body: some View {
        let problems = draft.problems(probe: LocalFileProbe(), bundlePath: app.bundlePath)
        Form {
            Section {
                Text("FarCast runs only `farcast version`, `farcast instances` and `farcast world <instance>`, with flags fixed in code.")
                Text("The first two read only files on this Mac and run at launch and on Check. `world` runs only when you press Refresh.")
                Text("Each `world` reads your instance's cluster from its API server as that instance's own read-only service account, and its FatLine tunnel, which the provider sees as traffic and none of its content. With an uploaded reader key, `farcast` first mints a token in memory at Google's token endpoint. With this Mac's reader certificate, it exchanges the reader's leaf at Google's STS, impersonates the reader at IAM Credentials, and lists the instance's pool's providers at IAM's API, so Google learns the account, this Mac's address and the time of each read; a Refresh may also renew the reader's leaf on this Mac.")
                Text("Nothing runs on a timer.")
            }
            .foregroundStyle(.secondary)

            Section {
                ForEach(CLISettings.Field.allCases, id: \.self) { field in
                    row(field, problem: problems.first { $0.field == field })
                }
            } header: {
                Text("Paths")
            } footer: {
                Text("Absolute paths only. The file chooser hides dotfiles: ⌘⇧. shows hidden folders, or type the path.")
            }

            Section("This build") {
                BuildCommitStatus(appCommit: app.appCommit)
            }

            Section("Check") {
                HStack {
                    Button("Check") { check() }
                        .disabled(!problems.isEmpty || checking)
                    Button("Confirm") { app.confirm(draft) }
                        .buttonStyle(.borderedProminent)
                        .disabled(!canConfirm || !app.mayChangePaths)
                    if checking { ProgressView().controlSize(.small) }
                    Spacer()
                    Button("Forget…", role: .destructive) { forgetting = true }
                        .disabled(app.confirmed == nil || !app.mayChangePaths)
                }
                if !app.mayChangePaths {
                    Text("farcast is at work with these paths. They stay as they are until it is done.")
                        .foregroundStyle(.secondary)
                }
                if !problems.isEmpty {
                    Text("Check runs once every path above is fine.")
                        .foregroundStyle(.secondary)
                }
                if let checked {
                    result(checked)
                }
                if app.confirmed != nil, app.confirmed?.settings == draft {
                    Label("These are the confirmed paths.", systemImage: "checkmark.circle")
                        .foregroundStyle(.secondary)
                }
            }
        }
        .formStyle(.grouped)
        .frame(minWidth: 680, idealWidth: 720, minHeight: 560, idealHeight: 760)
        .fileImporter(
            isPresented: Binding(get: { picking != nil }, set: { if !$0 { picking = nil } }),
            allowedContentTypes: picking.map(Self.isDirectory) == true ? [.folder] : [.item]
        ) { result in
            if let field = picking, case .success(let url) = result {
                draft[keyPath: Self.path(field)] = url.path(percentEncoded: false)
            }
            picking = nil
        }
        .confirmationDialog("Forget the confirmed paths?", isPresented: $forgetting) {
            Button("Forget", role: .destructive) {
                // A run may have begun while the question was open.
                guard app.mayChangePaths else { return }
                app.forget()
                draft = CLISettings.suggested(home: NSHomeDirectory())
                checked = nil
                copyNote = nil
            }
        } message: {
            Text("FarCast will read nothing until you confirm paths again.")
        }
    }

    // MARK: - Rows

    private func row(_ field: CLISettings.Field, problem: SettingsProblem?) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text(verbatim: field.title)
                    .fontWeight(.medium)
                Spacer()
                Button("Choose…") { picking = field }
            }
            TextField(field.title, text: $draft[dynamicMember: Self.path(field)], prompt: Text(verbatim: Self.isDirectory(field) ? "/absolute/path/to/directory" : "/absolute/path/to/\(field.title)"))
                .labelsHidden()
                .font(.body.monospaced())
                .textFieldStyle(.roundedBorder)
                .autocorrectionDisabled()
            if let problem {
                Label {
                    Text(verbatim: Display.message(problem.message))
                } icon: {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .foregroundStyle(.orange)
                }
                .font(.callout)
            } else {
                Label("Fine", systemImage: "checkmark.circle")
                    .font(.callout)
                    .foregroundStyle(.secondary)
            }
        }
        .padding(.vertical, 2)
    }

    private static func path(_ field: CLISettings.Field) -> WritableKeyPath<CLISettings, String> {
        switch field {
        case .farcast: \.farcast
        case .configDirectory: \.configDirectory
        }
    }

    private static func isDirectory(_ field: CLISettings.Field) -> Bool {
        switch field {
        case .configDirectory: true
        case .farcast: false
        }
    }

    // MARK: - Check

    /// Confirm needs a Check that succeeded on exactly this form.
    private var canConfirm: Bool {
        guard let checked, checked.draft == draft, case .listed = checked.outcome else { return false }
        return true
    }

    private func check() {
        let form = draft
        let reader = app.reader(for: form)
        checking = true
        copyNote = nil
        Task {
            let outcome: Checked.Outcome
            do throws(ReadFailure) {
                let listing = try await reader.listing()
                outcome = .listed(reader, listing)
                copyName = listing.readableNames.sorted().first ?? ""
            } catch {
                outcome = .failed(error)
            }
            checked = Checked(draft: form, outcome: outcome)
            checking = false
        }
    }

    @ViewBuilder
    private func result(_ checked: Checked) -> some View {
        switch checked.outcome {
        case .failed(let failure):
            Label {
                Text(verbatim: "\(failure.kind.label): \(Display.message(failure.message))")
            } icon: {
                Image(systemName: "xmark.octagon.fill")
                    .foregroundStyle(.red)
            }
        case .listed(let reader, let listing):
            VStack(alignment: .leading, spacing: 10) {
                Label {
                    Text(verbatim: "farcast \(Display.name(listing.stamp.version)) · commit \(Display.name(listing.stamp.commit)) — matches this build")
                } icon: {
                    Image(systemName: "checkmark.seal.fill")
                        .foregroundStyle(.green)
                }
                if checked.draft != draft {
                    Text("The paths have changed since this Check; check again to confirm them.")
                        .foregroundStyle(.secondary)
                }
                if listing.instances.isEmpty, listing.pending.isEmpty {
                    Text("This Mac holds no FarCast instance's record.")
                        .foregroundStyle(.secondary)
                } else {
                    ForEach(listing.instances) { instance in
                        HStack(alignment: .firstTextBaseline) {
                            Text(verbatim: Display.name(instance.name))
                                .font(.body.monospaced())
                            Text(verbatim: "—").foregroundStyle(.secondary)
                            readerState(instance)
                        }
                    }
                    // Not yet instances: never read, and no command, since
                    // a later FarCast resumes or removes them.
                    ForEach(listing.pending) { pending in
                        HStack(alignment: .firstTextBaseline) {
                            Text(verbatim: Display.name(pending.name))
                                .font(.body.monospaced())
                            Text(verbatim: "—").foregroundStyle(.secondary)
                            if let problem = pending.problem {
                                Text(verbatim: "pending · \(problem.kind.label): \(Display.message(problem.message))")
                                    .foregroundStyle(.orange)
                            } else if let note = pending.note {
                                Text(verbatim: note)
                                    .foregroundStyle(pending.stale ? .orange : .secondary)
                            }
                        }
                    }
                }
                copyCommand(reader, listing)
            }
        }
    }

    /// Where the instance's reader identity stands (ADR 0023 M2.4), which
    /// every `world` reads its cluster as, by its route (ADR 0024 M3b.12):
    /// the step `ReaderStep` works out, with the next command for a
    /// terminal where there is one, and the writer's route. The reader's
    /// email is not in the listing, and is never shown here.
    @ViewBuilder
    private func readerState(_ instance: InstanceListing) -> some View {
        if let problem = instance.problem {
            Text(verbatim: "\(problem.kind.label): \(Display.message(problem.message))")
                .foregroundStyle(.orange)
        } else if let step = ReaderStep.next(for: instance) {
            VStack(alignment: .leading, spacing: 2) {
                nextStep(step)
                if let writer = ReaderStep.writer(for: instance) {
                    Text(verbatim: writer)
                        .font(.callout)
                        .foregroundStyle(.secondary)
                }
            }
        }
    }

    @ViewBuilder
    private func nextStep(_ step: ReaderStep) -> some View {
        switch step.tone {
        case .settled:
            Text(verbatim: step.note)
        case .unsure:
            Text(verbatim: step.note)
                .foregroundStyle(.secondary)
        case .action:
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: step.note)
                    .foregroundStyle(.orange)
                if let command = step.command {
                    Text(verbatim: command)
                        .font(.callout.monospaced())
                        .textSelection(.enabled)
                }
            }
        }
    }

    /// The exact command a Refresh runs for one instance, for this Mac's
    /// terminal, from the reader this Check used: its listing allowed the
    /// name, where a new reader would refuse it.
    @ViewBuilder
    private func copyCommand(_ reader: CLIReader, _ listing: CLIListing) -> some View {
        let names = listing.readableNames.sorted()
        if !names.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                HStack {
                    Picker("Instance", selection: $copyName) {
                        ForEach(names, id: \.self) { name in
                            Text(verbatim: Display.name(name)).tag(name)
                        }
                    }
                    .fixedSize()
                    Button("Copy terminal command") { copy(reader, copyName) }
                        .disabled(!names.contains(copyName))
                }
                Text("For this Mac's terminal only: it holds home-directory paths, so never paste it anywhere shared.")
                    .font(.callout)
                    .foregroundStyle(.secondary)
                if let copyNote {
                    Text(verbatim: copyNote)
                        .font(.callout)
                        .foregroundStyle(.secondary)
                }
            }
        }
    }

    private func copy(_ reader: CLIReader, _ name: String) {
        Task {
            do throws(ReadFailure) {
                let command = try await reader.terminalCommand(for: name)
                SystemPasteboard().write(command)
                copyNote = "Copied the command that reads \(Display.name(name))."
            } catch {
                copyNote = "\(error.kind.label): \(Display.message(error.message))"
            }
        }
    }
}
#endif
