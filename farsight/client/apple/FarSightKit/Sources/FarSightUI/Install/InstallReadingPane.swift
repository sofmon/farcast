import SwiftUI
import FarSightCore

/// All of something, for whoever wants to read it first: the setup and its
/// certificates, a teardown, or a plan as farcast states it with its digest;
/// what farcast printed that the app could not read; and what to do when Cloud
/// Shell says something else.
struct InstallReadingPane: View {
    let journey: InstallJourney
    let reading: InstallReading
    @Environment(\.palette) private var palette

    private var model: InstallModel { journey.model }
    private var flow: InstallFlow { journey.flow }

    var body: some View {
        InstallOverPane(title: title) { journey.reading = nil } content: { content }
    }

    private var title: String {
        switch reading {
        case .setup: "What you paste"
        case .troubles: "It said something else"
        case .plan: "Every detail"
        case .teardown: "The teardown"
        case .answer: "What farcast said"
        }
    }

    @ViewBuilder private var content: some View {
        switch reading {
        case .setup: if let setup = flow.setup { self.setup(setup) }
        case .troubles: if let setup = flow.setup { InstallTroubles(journey: journey, setup: setup) }
        case .plan: if let plan = flow.plan { self.plan(plan) }
        case .teardown:
            if let block = journey.teardownBlock {
                CopyBlock(model: model, name: GoogleWords.copyTeardown, text: block.text, sha256: block.sha256, height: 360)
            }
        case .answer: if let answer = journey.unreadAnswer { self.answer(answer) }
        }
    }

    // MARK: - What nobody could read

    /// The most of it that is drawn, in characters. All of it is copied.
    private static let mostDrawn = 20_000

    @ViewBuilder private func answer(_ answer: UnreadAnswer) -> some View {
        Text(verbatim: Self.aboutAnswer)
        CopyBlock(model: model, name: Self.copyAnswer, text: answer.text, shown: Display.message(String(answer.text.prefix(Self.mostDrawn))), height: 300)
    }

    static let aboutAnswer = "This app could not read it, so it stands here as it came. The text that takes the setup out of Google may be in it, after the word “block”, "
        + "with \\n where a line of it ends. It cannot be pasted into Cloud Shell as it stands."
    static let copyAnswer = "Copy what farcast said"

    // MARK: - The setup

    @ViewBuilder private func setup(_ setup: SetupDocument) -> some View {
        Text(verbatim: "Paste only what your own FarCast shows you. Nothing in it is secret: it holds public certificates and the names of what it makes.")
        CopyBlock(model: model, name: GoogleWords.copySetup, text: setup.block, sha256: setup.blockSHA256, height: 220)
        heading("The certificate that only looks")
        CopyBlock(model: model, name: "Copy the reader's certificate", text: setup.readerCertificate, height: 110)
        heading("The certificate that changes things")
        CopyBlock(model: model, name: "Copy the writer's certificate", text: setup.writerCertificate, height: 110)
        heading("What Google learns")
        PlanBullets(lines: Self.whatGoogleLearns(setup))
    }

    static func whatGoogleLearns(_ setup: SetupDocument) -> [String] {
        (setup.origin == .setup
            ? ["Your account made a project, under a name that is random, and linked your billing to it. FarCast never learns which billing account that is."] : []) + [
            "Your account made the setup in it. The setup names neither FarCast nor this instance, except for a storage rule that says “farcast-”.",
            "The text you paste may stay in your Cloud Shell's history. Nothing in it is secret.",
            "At the check, and each time this \(InstallWords.device) signs in later: its certificate, its address, the time, and that farcast is asking.",
            "When you install: a cluster, an image store and a storage bucket, each named after farcast-\(Display.name(setup.name)), a public address, and the region they are in.",
        ]
    }

    private func heading(_ text: String) -> some View {
        Text(verbatim: text).font(.title3.weight(.semibold)).accessibilityAddTraits(.isHeader)
    }

    // MARK: - A plan

    @ViewBuilder private func plan(_ plan: PlanDocument) -> some View {
        ForEach(PlanWords.groups(plan)) { group in
            VStack(alignment: .leading, spacing: 8) {
                Label { Text(verbatim: InstallWords.here(group.place.title)) } icon: { Image(systemName: group.place.symbol).foregroundStyle(palette.focus) }
                    .font(.title3.weight(.semibold))
                    .accessibilityAddTraits(.isHeader)
                PlanBullets(lines: group.lines.map(InstallWords.here))
            }
        }
        heading("As farcast states it")
        Text(verbatim: "Your yes is for exactly this. If anything in it changes first, nothing is done and FarCast asks again.").foregroundStyle(palette.secondaryText)
        CopyBlock(model: model, name: "Copy the plan", text: PlanWords.detail(plan), height: 260)
    }
}

/// A pane over the step, with a title and one way out, which takes every press
/// while it is there.
struct InstallOverPane<Content: View>: View {
    let title: String
    /// False while what it shows is under way: it stands until that is over.
    var canClose = true
    let close: () -> Void
    @ViewBuilder let content: Content
    @Environment(\.installSize) private var size

    var body: some View {
        InstallPane {
            VStack(alignment: .leading, spacing: 16) {
                HStack(alignment: .firstTextBaseline) {
                    Text(verbatim: title)
                        .font(size == .phone ? .title2.weight(.semibold) : .title.weight(.semibold))
                        .accessibilityAddTraits(.isHeader)
                    Spacer(minLength: 12)
                    Button(action: close) { Label("Close", systemImage: "xmark") }
                        .hudButton()
                        .keyboardShortcut(.cancelAction)
                        .disabled(!canClose)
                }
                .controlSize(.large)
                ScrollView {
                    VStack(alignment: .leading, spacing: 18) { content }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.bottom, 8)
                }
            }
        }
        .frame(maxWidth: 860)
        .padding(.horizontal, size == .phone ? 14 : 24)
        .frame(maxWidth: .infinity)
        .background { Color.black.opacity(0.35).ignoresSafeArea().padding(-200) }
        .accessibilityAddTraits(.isModal)
    }
}

/// Short sentences, one under another.
struct PlanBullets: View {
    let lines: [String]
    @Environment(\.palette) private var palette

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            ForEach(lines.indices, id: \.self) { i in
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text(verbatim: "•")
                        .foregroundStyle(palette.tertiaryText)
                        .frame(width: 20)
                        .accessibilityHidden(true)
                    Text(verbatim: lines[i])
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
        }
    }
}

/// How the setup can go in Cloud Shell other than well: the operator picks
/// what they see there, and is told what to do about it, with the button
/// that does it.
struct InstallTroubles: View {
    /// What the operator may see: no terminal, the question that is rarely
    /// asked, or one of the block's own ends.
    enum Seen: Hashable {
        case noTerminal, secondQuestion
        case end(BlockTrouble)
    }

    let journey: InstallJourney
    let setup: SetupDocument
    @State private var picked: Seen?
    @Environment(\.palette) private var palette

    private var model: InstallModel { journey.model }

    var body: some View {
        Text(verbatim: "Pick what you see in the browser. Where the setup stopped, the reason stands above its last lines.").foregroundStyle(palette.secondaryText)
        VStack(alignment: .leading, spacing: 4) {
            row(.noTerminal)
            row(.secondQuestion)
            // A setup that makes no project has too few ends to need sorting.
            ForEach(BlockTrouble.Stage.allCases, id: \.self) { stage in
                let troubles = BlockTrouble.possible(setup.origin).filter { $0.stage == stage }
                if setup.origin == .setup, !troubles.isEmpty, let title = GoogleWords.stage(stage) {
                    Text(verbatim: title)
                        .font(.title3.weight(.semibold))
                        .accessibilityAddTraits(.isHeader)
                        .padding(.top, 12)
                }
                ForEach(troubles) { row(.end($0)) }
            }
        }
    }

    private func words(_ seen: Seen) -> (text: String, isPrinted: Bool) {
        switch seen {
        case .noTerminal: ("There is no terminal", false)
        case .secondQuestion: ("It asks a second question, about a “Workload Identity count”", false)
        case .end(let trouble): GoogleWords.seen(trouble)
        }
    }

    private func row(_ seen: Seen) -> some View {
        let words = words(seen), isPicked = picked == seen
        let shape = RoundedRectangle(cornerRadius: 12, style: .continuous)
        return VStack(alignment: .leading, spacing: 12) {
            Button { picked = isPicked ? nil : seen } label: {
                HStack(alignment: .firstTextBaseline, spacing: 10) {
                    Image(systemName: isPicked ? "circle.inset.filled" : "circle").foregroundStyle(isPicked ? palette.focus : palette.tertiaryText)
                    Text(verbatim: words.text)
                        .fontDesign(words.isPrinted ? .monospaced : .default)
                        .multilineTextAlignment(.leading)
                    Spacer(minLength: 0)
                }
                .font(.title3)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(Text(verbatim: words.isPrinted ? "Cloud Shell says: \(words.text)" : words.text))
            .accessibilityAddTraits(isPicked ? .isSelected : [])
            if isPicked {
                VStack(alignment: .leading, spacing: 12) { answer(seen) }
                    .padding(.leading, 28)
                    .controlSize(.large)
            }
        }
        .padding(10)
        .background { if isPicked { shape.fill(.white.opacity(0.07)) } }
    }

    @ViewBuilder private func answer(_ seen: Seen) -> some View {
        switch seen {
        case .noTerminal:
            Text(verbatim: "Press the button marked here, at the top right of Google's page. Or open Cloud Shell again.")
            LandmarkToolbar(marking: .cloudShellButton)
            InstallOpenButton(.cloudShell, model: model)
        case .secondQuestion:
            LandmarkTerminal.secondQuestion(setup)
            Text(verbatim: "It means that something already running in this project's Kubernetes could change who the project trusts, "
                + "or that the setup could not read all of it.")
            switch setup.origin {
            case .setup:
                Text(verbatim: "Type n and press Return, which stops the setup there. In a new project it is most likely a read that failed: "
                    + "paste the same setup again, and it reads once more.")
                copy
            case .given:
                Text(verbatim: "Type n and press Return, which stops the setup before it creates anything, unless you know why the project grants those rights. "
                    + "A new project for this instance avoids it: remove this install, and start again with one.")
                remove
            }
        case .end(let trouble):
            Text(verbatim: GoogleWords.advice(trouble, setup.origin))
            switch trouble {
            case .notAuthorized: LandmarkAuthorize()
            case .noPolicy, .projectIDTaken, .billingAccountsNotRead, .noBillingAccount: LandmarkToolbar(marking: .accountPicture)
            case .numberNotRead: LandmarkToolbar(marking: setup.origin == .setup ? .accountPicture : .projectPicker)
            default: EmptyView()
            }
            if trouble.remedy == .seeConsole { InstallOpenButton(.projects, model: model) }
            HStack(alignment: .top, spacing: 10) {
                switch trouble.remedy {
                case .pasteAgain, .seeConsole:
                    copy
                    remove
                case .fixBilling:
                    InstallOpenButton(.billing, model: model)
                    copy
                // The next thing to do is neither of the two.
                case .askFirst:
                    CopyButton(model: model, name: GoogleWords.copySetup, text: setup.block).hudButton()
                    remove
                case .startOver: remove
                }
            }
        }
    }

    private var copy: some View { CopyButton(model: model, name: GoogleWords.copySetup, text: setup.block).hudButton(prominent: true) }

    private var remove: some View { Button("Remove this install…") { journey.remove() }.hudButton() }
}
