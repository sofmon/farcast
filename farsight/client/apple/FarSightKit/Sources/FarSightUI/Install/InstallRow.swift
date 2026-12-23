import SwiftUI
import FarSightCore

/// One thing to do at the provider, a pane of its own with its one button:
/// the one to do now is lit, and those behind it are ticked. FarCast cannot
/// see the browser, so the operator says when a step there is done.
struct InstallRow<Act: View>: View {
    let number: Int
    let title: String
    let isNow: Bool
    let isBehind: Bool
    /// Whether it can still be gone back to; no more, once all of it is done.
    var isOpen = true
    var isExplained = false
    let press: () -> Void
    @ViewBuilder var act: Act
    @Environment(\.installSize) private var size
    @Environment(\.palette) private var palette

    var body: some View {
        InstallPane(depth: 1.5, padding: 12, isChosen: isNow, alignment: .leading, fills: size == .wide) {
            HStack(spacing: gap) {
                Button { if isOpen { press() } } label: {
                    HStack(spacing: gap) {
                        mark.frame(width: 28)
                        Text(verbatim: title)
                            .font(size == .phone ? .callout.weight(isNow ? .semibold : .regular) : .title2.weight(isNow ? .semibold : .regular))
                            .multilineTextAlignment(.leading)
                            .fixedSize(horizontal: false, vertical: true)
                        Spacer(minLength: 0)
                        if isOpen, size != .wide { InstallSign(isOn: isExplained) }
                    }
                    .frame(minHeight: size == .phone ? 40 : 30)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(Text(verbatim: "Step \(number): \(title)\(isBehind ? ", done" : isNow ? ", now" : "")"))
                .accessibilityRemoveTraits(isOpen ? [] : .isButton)
                if isOpen {
                    act
                        .hudButton(prominent: isNow)
                        .controlSize(size == .phone ? .regular : .large)
                }
            }
        }
    }

    private var gap: CGFloat { size == .phone ? 10 : 14 }

    @ViewBuilder private var mark: some View {
        if isBehind {
            Image(systemName: "checkmark.circle.fill").font(.system(size: 24)).foregroundStyle(palette.running)
        } else {
            Text(verbatim: "\(number)")
                .font(.headline.monospacedDigit())
                .foregroundStyle(isNow ? palette.ground : palette.text)
                .frame(width: 26, height: 26)
                .background { if isNow { Circle().fill(palette.focus) } else { Circle().strokeBorder(palette.tertiaryText) } }
        }
    }
}

extension InstallJourney {
    /// Back to a row of a guide, and in a narrow window its help over it.
    func look(at number: Int, copiesAt: Int, opens: Bool) {
        if number <= copiesAt { isCopied = false }
        if opens { isHelpOpen = !(at == number && isHelpOpen) }
        at = number
    }

    /// The text for Cloud Shell, on its way there.
    func copy(_ text: String, at number: Int) {
        model.copy(text)
        isCopied = true
        at = number
    }

    func openCloudShell() {
        model.open(.cloudShell)
        at = max(at, 2)
    }
}
