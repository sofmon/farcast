import SwiftUI
import FarSightCore

/// The first step: what an install takes, or, on a device that holds some
/// already, which of them to go on with. Until the app carries its own
/// farcast (7.1), first of all which copy of it to use.
struct WelcomeChoices: View {
    let journey: InstallJourney
    @Environment(\.installSize) private var size
    @Environment(\.palette) private var palette

    private var model: InstallModel { journey.model }

    var body: some View {
        Group {
            if !journey.flow.isFarcastConfirmed {
                finder
            } else if let ability = journey.flow.cannotInstall {
                refusal(ability)
            } else if journey.held.count > 1 {
                list
            } else if let entry = journey.held.first {
                one(entry)
            } else {
                needs
            }
        }
        .frame(maxHeight: size == .wide ? .infinity : nil, alignment: .top)
    }

    // MARK: - What it takes

    private var needs: some View {
        Grid(horizontalSpacing: size.gap, verticalSpacing: size.gap) {
            GridRow {
                tile("account", "person.crop.circle", "A cloud account", "The one that pays")
                tile("billing", "creditcard", "Billing", "Straight from the provider")
            }
            GridRow {
                tile("browser", "safari", "Your browser", "For one paste")
                tile("time", "clock", "20 minutes", "Not all at once, if you like")
            }
        }
        .frame(maxHeight: size == .wide ? .infinity : 380)
    }

    private func tile(_ id: String, _ symbol: String, _ title: String, _ text: String) -> some View {
        InstallTile(isExplained: journey.picked[.welcome] == id) {
            journey.explain(id, on: .welcome, opens: size != .wide)
        } content: {
            InstallGlance(symbol: symbol, title: title, text: text, symbolSize: 48)
        }
    }

    // MARK: - What is here already

    private func one(_ entry: StartEntry) -> some View {
        let layout = size == .phone ? AnyLayout(VStackLayout(spacing: size.gap)) : AnyLayout(HStackLayout(spacing: size.gap))
        return layout {
            InstallTile(isChosen: journey.entry != nil) { journey.pick = .held(entry.id) } content: {
                InstallGlance(symbol: entry.symbol, title: entry.invitation, text: entry.short, symbolSize: 48)
            }
            InstallTile(isChosen: journey.entry == nil) { journey.pick = .new } content: {
                InstallGlance(symbol: "plus.circle", title: "Start a new one", text: "Beside it", symbolSize: 48)
            }
        }
        .frame(maxHeight: size == .wide ? .infinity : 380)
    }

    /// Scrolls only where there are more of them than the window is high.
    private var list: some View {
        ViewThatFits(in: .vertical) {
            rows
            ScrollView { rows }.scrollIndicators(.automatic)
        }
    }

    private var rows: some View {
        VStack(spacing: 10) {
            ForEach(journey.held) { entry in
                row(entry.symbol, Display.name(entry.name), entry.short, isStale: entry.isStale, isChosen: journey.entry?.id == entry.id) {
                    journey.pick = .held(entry.id)
                }
            }
            row("plus.circle", "Start a new one", "What is here stays as it is", isStale: false, isChosen: journey.entry == nil) { journey.pick = .new }
        }
    }

    private func row(_ symbol: String, _ title: String, _ text: String, isStale: Bool, isChosen: Bool, _ press: @escaping () -> Void) -> some View {
        InstallTile(padding: 14, isChosen: isChosen, alignment: .leading, fills: false, press: press) {
            HStack(spacing: 14) {
                Image(systemName: symbol).font(.system(size: 26, weight: .light)).foregroundStyle(palette.focus).frame(width: 36)
                VStack(alignment: .leading, spacing: 2) {
                    Text(verbatim: title).font(size == .phone ? .headline : .title3.weight(.semibold))
                    Text(verbatim: text).font(size == .phone ? .subheadline : .body).foregroundStyle(palette.secondaryText)
                }
                .multilineTextAlignment(.leading)
                Spacer(minLength: 0)
                if isStale {
                    Label("A week old or more", systemImage: "clock")
                        .font(.callout)
                        .foregroundStyle(palette.warning)
                        .labelStyle(StaleStyle(isShort: size == .phone))
                }
            }
        }
    }

    private struct StaleStyle: LabelStyle {
        let isShort: Bool

        @ViewBuilder func makeBody(configuration: Configuration) -> some View {
            if isShort {
                configuration.icon.accessibilityLabel("A week old or more")
            } else {
                HStack(spacing: 5) { configuration.icon; configuration.title }
            }
        }
    }

    // MARK: - Which farcast

    private var finder: some View {
        VStack(spacing: 10) {
            ForEach(model.flow.candidates) { candidate in
                InstallTile(padding: 14, isChosen: model.flow.farcast == candidate.path, alignment: .leading, fills: false) {
                    model.send(.pickFarcast(candidate.path))
                } content: {
                    VStack(alignment: .leading, spacing: 3) {
                        Text(verbatim: Display.name(candidate.path)).font(.title3.monospaced())
                        Text(verbatim: FarcastWords.verdict(candidate.verdict)).foregroundStyle(palette.secondaryText)
                    }
                    .multilineTextAlignment(.leading)
                }
                .disabled(!candidate.isUsable)
            }
            if model.flow.candidates.isEmpty {
                InstallPane { InstallGlance(symbol: "magnifyingglass", title: "No farcast here", text: "Pick one in Settings (⌘,)", symbolSize: 48) }
            }
        }
    }

    /// What the copy that answered cannot do. What can be done about it is
    /// the help's.
    private func refusal(_ ability: InstallOffer.Ability) -> some View {
        InstallPane(fills: false) {
            VStack(alignment: .leading, spacing: 14) {
                if let farcast = model.flow.farcast { Text(verbatim: Display.name(farcast)).font(.title3.monospaced()) }
                if let why = FarcastWords.why(ability) { InstallNotice(.problem, why) }
                Text(verbatim: model.flow.askedFor == nil ? FarcastWords.stillReads : FarcastWords.staysAsItIs).foregroundStyle(palette.secondaryText)
            }
            .font(size == .phone ? .callout : .title3)
            .fixedSize(horizontal: false, vertical: true)
        }
    }
}
