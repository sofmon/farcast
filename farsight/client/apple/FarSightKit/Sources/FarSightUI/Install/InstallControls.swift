import SwiftUI
import FarSightCore

/// What to do, in order; one thing alone has no number.
struct InstallSteps: View {
    let steps: [String]
    @Environment(\.palette) private var palette

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            ForEach(Array(steps.enumerated()), id: \.offset) { index, step in
                HStack(alignment: .firstTextBaseline, spacing: 10) {
                    if steps.count > 1 {
                        Text(verbatim: "\(index + 1)")
                            .font(.body.monospacedDigit().weight(.semibold))
                            .foregroundStyle(palette.secondaryText)
                            .frame(minWidth: 14, alignment: .trailing)
                    }
                    Text(verbatim: step)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .accessibilityElement(children: .combine)
            }
        }
    }
}

/// That farcast is at something, and what.
struct InstallWorking: View {
    let text: String
    @Environment(\.palette) private var palette

    init(_ text: String) { self.text = text }

    var body: some View {
        HStack(spacing: 10) {
            ProgressView().controlSize(.small)
            Text(verbatim: text).foregroundStyle(palette.secondaryText)
        }
        .accessibilityElement(children: .combine)
    }
}

/// Opens one of the wizard's fixed addresses in the operator's browser, and
/// then says which it was, for a browser that did not come up with it.
struct InstallOpenButton: View {
    let model: InstallModel
    let address: ConsoleAddress
    @Environment(\.palette) private var palette

    init(_ address: ConsoleAddress, model: InstallModel) {
        self.address = address
        self.model = model
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Button(InstallWords.open(address), systemImage: "arrow.up.forward.app") { model.open(address) }
                .hudButton()
                .controlSize(.large)
            if model.opened.contains(address) {
                VStack(alignment: .leading, spacing: 4) {
                    Text(verbatim: "It opens this address, with no project and no account in it. If your browser does not show it, open it yourself.")
                        .foregroundStyle(palette.secondaryText)
                    Text(verbatim: address.rawValue)
                        .monospaced()
                        .textSelection(.enabled)
                }
                .font(.callout)
            }
        }
    }
}
