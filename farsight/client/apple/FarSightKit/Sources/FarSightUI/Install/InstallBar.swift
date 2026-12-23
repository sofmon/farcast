import SwiftUI
import FarSightCore

/// Along the foot: Back, the steps, Next, and over them a word when the way
/// on is closed. On a removal, the way out and its one act instead.
struct InstallBar: View {
    let journey: InstallJourney
    var bottom: CGFloat = 26
    @Namespace private var glass
    @Environment(\.palette) private var palette
    @Environment(\.installSize) private var size

    var body: some View {
        VStack(spacing: 10) {
            Spacer(minLength: 0)
            if let hint = journey.isRemoving ? journey.removalHint : journey.hint {
                HStack(spacing: 8) {
                    if hint.isWorking { ProgressView().controlSize(.small) }
                    Text(verbatim: hint.text).multilineTextAlignment(.center)
                }
                .font(.callout)
                .padding(.horizontal, 12)
                .padding(.vertical, 5)
                .background(palette.chip, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                .padding(.horizontal, 14)
                .accessibilityElement(children: .combine)
            }
            HUDGlassGroup(spacing: 6) {
                Group {
                    if journey.isRemoving { removal } else { steps }
                }
                .controlSize(size == .phone ? .large : .extraLarge)
            }
        }
        .padding(.bottom, bottom)
        .frame(maxWidth: .infinity)
    }

    private var steps: some View {
        HStack(spacing: size == .phone ? 6 : 12) {
            Button { journey.back() } label: {
                if size == .phone { Image(systemName: "chevron.left") } else { Label("Back", systemImage: "chevron.left") }
            }
            .hudButton()
            .keyboardShortcut("[", modifiers: .command)
            .disabled(!journey.canGoBack)
            .frame(width: size == .phone ? nil : 130, alignment: .trailing)
            .accessibilityLabel("Back")
            if size == .phone {
                HStack(spacing: 0) { ForEach(InstallStep.path) { dot($0) } }
                    .padding(.horizontal, 8)
                    .hudGlass()
            } else {
                HStack(spacing: size == .wide ? 6 : 4) { ForEach(InstallStep.path) { chip($0) } }
            }
            Group {
                if let name = journey.nextName {
                    Button { journey.next() } label: { Text(verbatim: size == .phone ? name.replacing(" the ", with: " ") : name).fixedSize() }
                        .hudButton(prominent: journey.canGoOn)
                        .keyboardShortcut(.defaultAction)
                        .disabled(!journey.canGoOn)
                } else if size != .phone {
                    Color.clear.frame(height: 1)
                }
            }
            .frame(width: size == .phone ? nil : 130, alignment: .leading)
        }
    }

    /// What changes nothing is what Return does, until a name is being typed.
    private var removal: some View {
        HStack(spacing: 14) {
            if let name = journey.leaveName {
                Button { journey.leave() } label: { Text(verbatim: name) }
                    .hudButton()
                    .keyboardShortcut(journey.isActDestructive && journey.flow.retypedName.isEmpty ? .defaultAction : nil)
                    .disabled(journey.flow.isBusy)
            }
            if let name = journey.actName {
                Button(role: journey.isActDestructive ? .destructive : nil) { journey.act() } label: { Text(verbatim: name) }
                    .hudButton(prominent: journey.canAct && !journey.isActDestructive)
                    .keyboardShortcut(journey.isActDestructive ? nil : .defaultAction)
                    .disabled(!journey.canAct)
            }
        }
    }

    /// A step on a phone, whose title names it already.
    private func dot(_ step: InstallStep) -> some View {
        let isHere = journey.step == step, isDone = journey.isDone(step)
        return Button { journey.go(to: step) } label: {
            Group {
                if isHere {
                    Capsule().fill(palette.focus).frame(width: 18, height: 8)
                } else if isDone {
                    Image(systemName: "checkmark").font(.caption2.weight(.bold)).foregroundStyle(palette.running)
                } else {
                    Circle().fill(palette.text.opacity(0.55)).frame(width: 6, height: 6)
                }
            }
            .frame(width: isHere ? 28 : 22, height: 42)
            .contentShape(Rectangle())
        }
        .modifier(InstallStepButton(journey: journey, step: step))
    }

    private func chip(_ step: InstallStep) -> some View {
        let isHere = journey.step == step, isDone = journey.isDone(step), can = journey.canShow(step)
        return Button { journey.go(to: step) } label: {
            HStack(spacing: 6) {
                if isDone {
                    Image(systemName: "checkmark").font(.caption.weight(.bold)).foregroundStyle(palette.running)
                } else {
                    Circle().fill(isHere ? palette.text : palette.tertiaryText).frame(width: 6, height: 6)
                }
                if size == .wide || isHere { Text(verbatim: step.label).fixedSize() }
            }
            .font(.callout.weight(isHere ? .semibold : .regular))
            .foregroundStyle(palette.text.opacity(can ? 1 : 0.66))
            .frame(minWidth: 18, minHeight: 18)
            .padding(.horizontal, size == .wide ? 11 : 7)
            .padding(.vertical, 7)
            .hudGlassTarget()
        }
        .modifier(InstallStepButton(journey: journey, step: step))
        .hudGlass(tint: isHere ? palette.focus.opacity(0.55) : nil, interactive: can)
        .hudGlassID(step, in: glass)
        .help(step.label)
    }
}

/// A step's button, which says by its own colour, and to VoiceOver in words,
/// whether it can be gone to.
private struct InstallStepButton: ViewModifier {
    let journey: InstallJourney
    let step: InstallStep

    func body(content: Content) -> some View {
        let isHere = journey.step == step, can = journey.canShow(step)
        content
            .buttonStyle(InstallStepStyle())
            .disabled(!can)
            .accessibilityLabel(Text(verbatim: "\(step.label), \(isHere ? "this step" : journey.isDone(step) ? "done" : can ? "seen" : "to come")"))
            .accessibilityAddTraits(isHere ? [.isButton, .isSelected] : .isButton)
            // A checkmark brings the trait with it.
            .accessibilityRemoveTraits(isHere ? [] : .isSelected)
    }
}

private struct InstallStepStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View { configuration.label }
}
