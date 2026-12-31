import SwiftUI
import FarSightCore

/// The right of a removal: the teardown to paste at Google and the word that
/// it ended well, or what a FarCast takes with it when it is deleted, and in
/// both what this device erases.
struct RemovalChoices: View {
    let journey: InstallJourney
    @FocusState private var isNaming: Bool
    @Environment(\.installSize) private var size
    @Environment(\.palette) private var palette

    private var model: InstallModel { journey.model }
    private var flow: InstallFlow { journey.flow }

    var body: some View {
        Group {
            switch flow.screen {
            // With what was found in its storage, or what there is to know
            // first, it is more than a small window has.
            case .release where size == .wide:
                ViewThatFits(in: .vertical) {
                    release
                    ScrollView { release }.scrollIndicators(.never)
                }
            case .release: release
            case .removed: removed
            case .explain(let reason): explain(reason)
            default: abandon
            }
        }
        .frame(maxHeight: size == .wide ? .infinity : nil, alignment: .top)
        .onChange(of: flow.screen, initial: true) { isNaming = flow.screen == .release }
    }

    // MARK: - An install not finished

    @ViewBuilder private var abandon: some View {
        if journey.isErasing {
            VStack(spacing: gap) {
                if journey.isLastCopyErasing { lastCopy(Self.onlyCopy) }
                running
            }
        } else if flow.isAnotherAtWork || (flow.plan == nil && journey.teardownBlock == nil) {
            VStack(spacing: gap) {
                unread
                if let kept = journey.keptBack {
                    InstallPane(padding: 14, fills: false) { InstallNotice(.warning, kept).font(size == .phone ? .callout : .title3) }
                }
                waiting
            }
        } else {
            VStack(spacing: gap) {
                unread
                if let block = journey.teardownBlock {
                    if journey.isLastCopy { lastCopy(Self.onlyCopy) } else if flow.isTeardownOlder { lastCopy(nil) }
                    teardown(block)
                    if flow.plan != nil, !flow.teardownSeen, !journey.isLastCopySpent { anyway }
                }
                // What a plan already agreed to erases is no offer any more.
                if let plan = flow.plan, !journey.isLastCopySpent { erased(plan) }
            }
        }
    }

    static let onlyCopy = "This may be the only copy left of this text."

    /// farcast is reading what there is, or could not, or finds nothing.
    private var waiting: some View {
        InstallPane {
            if journey.isGone {
                InstallGlance(
                    symbol: "questionmark.folder", title: journey.isInstance ? "It is no pending install any more" : "It is not here any more",
                    text: journey.isInstance ? "The start shows what it is" : "The start shows what is", symbolSize: 48
                )
            } else if flow.isAnotherAtWork, flow.running == nil {
                InstallGlance(symbol: "hourglass", title: "Another farcast is at work on it", text: flow.failure?.kind == .runInProgress ? "Nothing was done now" : "It finishes by itself", symbolSize: 48)
            } else if flow.running == nil {
                InstallGlance(symbol: "exclamationmark.triangle", title: "FarCast could not look", text: journey.couldNotLook, symbolSize: 48)
            } else {
                InstallWorking("Reading what there is to remove…")
            }
        }
        .frame(maxHeight: 260)
    }

    private var gap: CGFloat { size == .wide ? 12 : 8 }

    /// The four things to do at Google, and the word that they are done.
    @ViewBuilder private func teardown(_ block: (text: String, sha256: String)) -> some View {
        let isPast = flow.teardownSeen || journey.removesAnyway
        row(1, "Open Cloud Shell", isPast) {
            Button { journey.openCloudShell() } label: { Label("Open", systemImage: "arrow.up.forward.app") }
        }
        row(2, "Copy the teardown, paste it there", isPast) {
            if journey.isCopied, journey.at == 2 {
                Button("Pasted") { journey.at = 3 }
            } else {
                Button { journey.copy(block.text, at: 2) } label: { Label("Copy", systemImage: "doc.on.doc") }
                    .accessibilityLabel(Text(verbatim: GoogleWords.copyTeardown))
            }
        }
        row(3, "Answer y when it asks", isPast) {
            if journey.at == 3 { Button("Answered") { journey.at = 4 } }
        }
        row(4, "Read how it ends", isPast) { EmptyView() }
        if !journey.removesAnyway {
            InstallPane(depth: 1.2, padding: 14, isChosen: !isPast && journey.at == 4, alignment: .leading, fills: false) {
                Toggle(isOn: Binding(get: { flow.teardownSeen }, set: { seen in model.edit { $0.teardownSeen = seen } })) {
                    Text(verbatim: Self.tick)
                        .font(size == .phone ? .callout : .title3)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
    }

    /// The operator's word on what Cloud Shell said, the only one there is:
    /// FarCast cannot read it.
    static let tick = "I saw “\(CloudShellWords.teardownComplete)”, and the pool's line says deleted or absent"

    private func row(_ number: Int, _ title: String, _ isPast: Bool, @ViewBuilder _ act: () -> some View) -> some View {
        let isNow = !isPast && journey.at == number
        return InstallRow(
            number: number, title: title, isNow: isNow, isBehind: flow.teardownSeen || (!isPast && number < journey.at), isOpen: !isPast,
            isExplained: isNow && journey.isHelpOpen,
            press: {
                journey.picked[.removal] = nil
                journey.look(at: number, copiesAt: 2, opens: size != .wide)
            }, act: act
        )
    }

    /// The way past a teardown there is no use for, or no way to run.
    private var anyway: some View {
        InstallTile(padding: 14, isChosen: journey.removesAnyway, alignment: .leading, fills: false) {
            journey.removesAnyway.toggle()
            journey.picked[.removal] = journey.removesAnyway ? "anyway" : nil
        } content: {
            Text(verbatim: flow.didSetupRun ? "The teardown cannot run any more. Erase it here anyway" : "I never pasted the setup, or it made nothing")
                .font(size == .phone ? .callout : .title3)
                .multilineTextAlignment(.leading)
        }
    }

    private func erased(_ plan: PlanDocument) -> some View {
        list("This \(InstallWords.device) erases", "trash", plan.erased.map(PlanWords.erased).map(InstallWords.here))
    }

    // MARK: - A FarCast that was made

    @ViewBuilder private var release: some View {
        if journey.isErasing {
            running
        } else if let plan = flow.plan, !flow.isAnotherAtWork {
            VStack(spacing: size.gap) {
                unread
                if !journey.foundData.isEmpty { found }
                let layout = size == .wide ? AnyLayout(HStackLayout(alignment: .top, spacing: size.gap)) : AnyLayout(VStackLayout(spacing: size.gap))
                if plan.deletesAtTheProvider {
                    layout {
                        list("Nobody can read again", "eye.slash", journey.lost(by: plan))
                        list("Deleted at Google", "cloud", Self.deleted(plan))
                    }
                }
                erased(plan)
                list("Before you remove it", "exclamationmark.circle", PlanWords.first(plan).map(InstallWords.here), isWhole: true)
                if let teardown = flow.teardown, teardown.reason != nil {
                    InstallPane(padding: 14, fills: false) { InstallNotice(.information, Self.reason(teardown)) }
                }
                if flow.isPlanOpen { retype(plan) }
            }
        } else {
            VStack(spacing: size.gap) {
                unread
                waiting
            }
        }
    }

    /// What farcast said as a removal ended, where nobody could read it and
    /// nobody knows yet that the removal is done.
    @ViewBuilder private var unread: some View {
        if let answer = journey.unreadAnswer {
            InstallPane(depth: 1.8, padding: 14, alignment: .leading, fills: false) {
                VStack(alignment: .leading, spacing: 10) {
                    InstallNotice(.warning, Self.unreadSaid)
                    answerButtons(answer)
                }
                .font(size == .phone ? .callout : .title3)
            }
        }
    }

    static let unreadSaid = "This app could not read what farcast said as it ended. The text that takes the setup out of Google may be in it, and is gone once you leave."

    private func answerButtons(_ answer: UnreadAnswer) -> some View {
        HStack(spacing: 12) {
            CopyButton(model: model, name: InstallReadingPane.copyAnswer, text: answer.text).hudButton(prominent: true)
            Button("Read it…") { journey.reading = .answer }.hudButton()
        }
    }

    /// Its storage holds data: what that means, and the one way to a removal
    /// that deletes it too.
    private var found: some View {
        InstallPane(depth: 1.8, padding: 16, fills: false) {
            VStack(alignment: .leading, spacing: 10) {
                Label { Text(verbatim: "Its storage holds data") } icon: { Image(systemName: "externaldrive").foregroundStyle(palette.warning) }
                    .font(size == .phone ? .headline : .title3.weight(.semibold))
                    .accessibilityAddTraits(.isHeader)
                ForEach(journey.foundData, id: \.self) { line in
                    Text(verbatim: line).font(size == .phone ? .callout : .title3).fixedSize(horizontal: false, vertical: true)
                }
                Button("Delete its data too…") { journey.deleteData() }.hudButton()
            }
        }
    }

    private static func deleted(_ plan: PlanDocument) -> [String] {
        PlanWords.groups(plan).first { $0.place == .google }?.lines ?? []
    }

    /// Why there is nothing to paste; "" where there is.
    static func reason(_ teardown: Teardown) -> String {
        teardown.reason.map { "There is no teardown to paste. \(Display.message($0))" } ?? ""
    }

    /// The one thing the app has and still asks for.
    private func retype(_ plan: PlanDocument) -> some View {
        InstallPane(depth: 1.8, padding: 16, fills: false) {
            VStack(alignment: .leading, spacing: 10) {
                if let warns = journey.warnsOfAnothers { InstallNotice(.warning, warns).font(size == .phone ? .callout : .title3) }
                Text(verbatim: "Type \(Display.name(plan.instance)) to remove it\(journey.deletesData ? " and everything it stored" : "")")
                    .font(size == .phone ? .headline : .title3.weight(.semibold))
                    .fixedSize(horizontal: false, vertical: true)
                HStack(spacing: 14) {
                    TextField("Its name", text: Binding(get: { flow.retypedName }, set: { typed in model.edit { $0.retypedName = typed } }))
                        .textFieldStyle(.roundedBorder)
                        .accessibilityLabel("Its name")
                        .autocorrectionDisabled()
                        .focused($isNaming)
                        .frame(maxWidth: 280)
                    if flow.retypedName == plan.instance {
                        InstallNotice(.good, "That is its name.")
                    } else if !plan.instance.hasPrefix(flow.retypedName) {
                        InstallNotice(.problem, "That is not its name.")
                    }
                }
                .font(size == .phone ? .callout : .title3)
            }
        }
    }

    // MARK: - Under way, and done

    private var running: some View {
        InstallPane {
            VStack(alignment: .leading, spacing: 16) {
                if flow.phases.isEmpty { InstallWorking(journey.erasing) }
                PhaseList(phases: flow.phases, since: model.runningSince, lastWordAt: flow.lastWordAt)
                if !InstallWords.isTouch {
                    Text(verbatim: "You may close this window. \(journey.whileErasing)").foregroundStyle(palette.secondaryText)
                }
            }
            .font(size == .phone ? .callout : .title3)
        }
        .frame(maxHeight: 280)
    }

    @ViewBuilder private var removed: some View {
        if let block = journey.teardownBlock, !journey.wasTornDown {
            VStack(spacing: gap) {
                lastCopy("This text is shown for the last time. FarCast has no other copy.")
                teardown(block)
                HStack(spacing: gap) {
                    more("project", "folder", "The project stays")
                    if !journey.didSetupRun { more("policy", "building.columns", "Did a policy refuse it?") }
                    if !journey.stays.isEmpty { more("stays", "archivebox", "What else stays") }
                }
            }
        } else {
            VStack(spacing: gap) {
                gone
                if !journey.stays.isEmpty { more("stays", "archivebox", "What else stays") }
                if journey.teardownBlock != nil, !journey.didSetupRun { more("policy", "building.columns", "Did a policy refuse it?") }
            }
        }
    }

    /// What there is to know of the text itself: `text`, and that it is from
    /// before something changed where it is.
    private func lastCopy(_ text: String?) -> some View {
        InstallPane(padding: 14, fills: false) {
            HStack(spacing: 12) {
                VStack(alignment: .leading, spacing: 6) {
                    if let text { InstallNotice(.warning, text) }
                    if flow.isTeardownOlder { InstallNotice(.warning, InstallJourney.olderTeardown) }
                }
                Button("Read it…") { journey.reading = .teardown }.hudButton()
            }
            .font(size == .phone ? .callout : .title3)
        }
    }

    /// Nothing is asked of the operator any more.
    private var gone: some View {
        InstallPane {
            VStack(alignment: .leading, spacing: 18) {
                let isAllDone = !journey.isSetupLost && flow.leftover == nil
                Image(systemName: isAllDone ? "checkmark.circle" : "exclamationmark.triangle")
                    .font(.system(size: 64, weight: .thin))
                    .foregroundStyle(isAllDone ? palette.running : palette.warning)
                    .accessibilityHidden(true)
                if let teardown = flow.lastTeardown, journey.teardownBlock == nil {
                    Text(verbatim: journey.isTeardownUnheard ? journey.unheard : Self.reason(teardown)).font(.title3)
                }
                if let answer = journey.unreadAnswer {
                    answerButtons(answer).controlSize(.large)
                }
                if journey.teardownBlock != nil {
                    Text(verbatim: "You saw the teardown end complete. You should not need its text again; FarCast has no other copy.").font(.title3)
                    if flow.isTeardownOlder { InstallNotice(.warning, InstallJourney.olderTeardown).font(.title3) }
                    Button("Read it once more…") { journey.reading = .teardown }.hudButton().controlSize(.large)
                }
            }
            .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxHeight: 320)
    }

    private func more(_ id: String, _ symbol: String, _ title: String) -> some View {
        InstallTile(padding: 14, isExplained: journey.picked[.removal] == id, alignment: .leading, fills: false) {
            journey.explain(id, on: .removal, opens: size != .wide)
        } content: {
            Label { Text(verbatim: title) } icon: { Image(systemName: symbol).foregroundStyle(palette.focus) }
                .font(size == .phone ? .callout : .title3)
                .padding(.trailing, 24)
        }
    }

    private func explain(_ reason: InstallResume.Reason) -> some View {
        InstallPane(fills: false) {
            VStack(alignment: .leading, spacing: 14) {
                Text(verbatim: "What you can do").font(.title2.weight(.semibold)).accessibilityAddTraits(.isHeader)
                InstallSteps(steps: journey.ways(out: reason)).font(size == .phone ? .callout : .title3)
            }
        }
    }

    // MARK: - Lists

    /// Nothing at all where there is nothing to list. Whole sentences stand as
    /// they are, since one may begin with a device's name.
    @ViewBuilder private func list(_ title: String, _ symbol: String, _ lines: [String], isWhole: Bool = false) -> some View {
        if !lines.isEmpty {
            InstallPane(depth: 1.4, padding: 16, fills: false) {
                VStack(alignment: .leading, spacing: 8) {
                    Label { Text(verbatim: title) } icon: { Image(systemName: symbol).foregroundStyle(palette.focus) }
                        .font(size == .phone ? .headline : .title3.weight(.semibold))
                        .accessibilityAddTraits(.isHeader)
                    ForEach(lines.indices, id: \.self) { i in
                        Text(verbatim: isWhole ? Display.message(lines[i]) : CostWords.capitalised(Display.message(lines[i])))
                            .font(size == .phone ? .subheadline : .body)
                            .foregroundStyle(palette.text.opacity(0.86))
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
        }
    }
}
