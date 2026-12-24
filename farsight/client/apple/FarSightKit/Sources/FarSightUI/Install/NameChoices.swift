import SwiftUI
import FarSightCore

/// Its name, a suggested one unless the operator types their own, and whose
/// project it lives in.
struct NameChoices: View {
    let journey: InstallJourney
    @State private var isTyping = false
    @FocusState private var isFocused: Bool
    @Environment(\.installSize) private var size
    @Environment(\.palette) private var palette

    private var model: InstallModel { journey.model }
    private var draft: InstallDraft { journey.draft }
    private var ownID: String? {
        if case .existing(let text) = draft.project { text } else { nil }
    }

    var body: some View {
        VStack(spacing: size.gap) {
            InstallPane(depth: 1.4, fills: size == .wide) {
                VStack(alignment: .leading, spacing: 14) {
                    if isTyping {
                        TextField("The instance's name", text: Binding(get: { draft.name }, set: { new in model.edit { $0.draft.name = new } }))
                            .textFieldStyle(.plain)
                            .font(.system(size: size == .phone ? 28 : 46, weight: .semibold))
                            .autocorrectionDisabled()
                            .focused($isFocused)
                            .onSubmit { isTyping = false }
                            .accessibilityLabel("The instance's name")
                    } else {
                        Text(verbatim: Display.name(draft.name))
                            .font(.system(size: size == .phone ? 28 : 46, weight: .semibold))
                            .lineLimit(1)
                            .minimumScaleFactor(0.6)
                    }
                    if let problem { InstallNotice(.problem, problem).font(.body) }
                    if size == .wide { Spacer(minLength: 0) }
                    HStack(spacing: 10) {
                        Button { journey.picked[.name] = nil; isTyping = false; model.send(.anotherName) } label: { Label("Another", systemImage: "shuffle") }
                        Button { journey.picked[.name] = nil; isTyping = true; isFocused = true } label: { Label("Type my own", systemImage: "pencil") }
                    }
                    .hudButton()
                    .controlSize(.large)
                    .opacity(journey.isFixed ? 0 : 1)
                }
            }
            HStack(alignment: .top, spacing: size.gap) {
                InstallTile(isChosen: ownID == nil, fills: size == .wide) {
                    journey.picked[.name] = "new"
                    model.edit { $0.draft.project = .new }
                } content: {
                    InstallGlance(symbol: "folder.badge.plus", title: "A new project", text: "Made for this alone")
                }
                InstallTile(isChosen: ownID != nil, fills: size == .wide) {
                    journey.picked[.name] = "own"
                    if ownID == nil { model.edit { $0.draft.project = .existing("") } }
                } content: {
                    InstallGlance(symbol: "folder", title: "One I have", text: "You paste its ID")
                }
            }
            if let ownID {
                InstallPane(depth: 1.4, padding: 14, fills: false) {
                    VStack(alignment: .leading, spacing: 8) {
                        HStack(spacing: 10) {
                            TextField("The project's ID", text: Binding(get: { ownID }, set: { new in model.edit { $0.draft.project = .existing(new) } }), prompt: Text("The project's ID"))
                                .textFieldStyle(.roundedBorder)
                                .autocorrectionDisabled()
                                .accessibilityLabel("The project's ID")
                            PasteButton(payloadType: String.self) { strings in
                                if let text = strings.first { model.edit { $0.draft.project = .existing(text) } }
                            }
                        }
                        if let projectProblem { InstallNotice(.problem, projectProblem) }
                    }
                }
            }
            // farcast's check runs on the way out of this step, so what it
            // says of the limit is said here too.
            if journey.flow.currentCheck?.limit == .notALimit { InstallNotice(.problem, ChoiceWords.notALimit) }
        }
    }

    private var projectProblem: String? {
        if let problem = draft.projectProblem { return ChoiceWords.problem(problem) }
        return journey.flow.currentCheck?.project == .notAProject ? ChoiceWords.notAnID : nil
    }

    private var problem: String? {
        if let problem = draft.nameProblem { return ChoiceWords.problem(problem) }
        if journey.flow.failure?.isOfTheName == true { return ChoiceWords.refusal(.taken) }
        return journey.flow.currentCheck.flatMap { ChoiceWords.refusal($0.name) }
    }
}
