import SwiftUI
import FarSightCore

/// The monthly limit: farcast's three amounts, none of them picked for the
/// operator, and another by whoever wants one.
struct LimitChoices: View {
    let journey: InstallJourney
    @FocusState private var isTyping: Bool
    @Environment(\.installSize) private var size
    @Environment(\.palette) private var palette

    private var typed: String? {
        if case .other(let text) = journey.draft.cost { text } else { nil }
    }

    var body: some View {
        if let offer = journey.offer {
            VStack(spacing: size.gap) {
                let layout = size == .wide ? AnyLayout(HStackLayout(spacing: size.gap)) : AnyLayout(VStackLayout(spacing: size.gap))
                layout {
                    ForEach(offer.costChoicesCents, id: \.self) { cents in amount(cents, offer) }
                }
                other
            }
        }
    }

    private func amount(_ cents: Int, _ offer: InstallOffer) -> some View {
        InstallTile(isChosen: journey.draft.cost == .amount(cents), fills: size == .wide) {
            isTyping = false
            journey.model.edit { $0.draft.cost = .amount(cents) }
        } content: {
            VStack(alignment: .leading, spacing: 8) {
                // The figure is never broken: what gives way is where the
                // words beside it stand.
                ViewThatFits(in: .horizontal) {
                    HStack(alignment: .firstTextBaseline, spacing: 6) { figure(cents, size == .wide ? 50 : 32) }
                    VStack(alignment: .leading, spacing: 0) { figure(cents, 42) }
                }
                let share = Double(offer.floor.meteredCents) / Double(max(cents, 1))
                if size == .wide {
                    Text(verbatim: words(cents, offer.costChoicesCents)).font(.title3).foregroundStyle(palette.secondaryText)
                    LimitTank(share: share)
                } else {
                    Text(verbatim: words(cents, offer.costChoicesCents)).font(.title3)
                    LimitShare(share: share)
                    HStack(spacing: 6) {
                        Circle().fill(palette.money).frame(width: 7, height: 7)
                        Text(verbatim: "FarCast itself").font(.callout)
                    }
                    .accessibilityHidden(true)
                    .foregroundStyle(palette.secondaryText)
                }
            }
        }
    }

    @ViewBuilder private func figure(_ cents: Int, _ points: CGFloat) -> some View {
        Text(verbatim: InstallWords.dollars(cents)).font(.system(size: points, weight: .semibold)).monospacedDigit().lineLimit(1).fixedSize()
        Text(verbatim: "a month").font(.title3).foregroundStyle(palette.secondaryText).lineLimit(1).fixedSize()
    }

    private func words(_ cents: Int, _ all: [Int]) -> String {
        cents == all.min() ? "Room for a few" : cents == all.max() ? "Room for many" : "Room for several"
    }

    private var other: some View {
        InstallPane(depth: 1.6, padding: 14, isChosen: typed != nil, alignment: .leading, fills: false) {
            HStack(spacing: 10) {
                Text(verbatim: "Another amount")
                    .foregroundStyle(palette.text.opacity(journey.isFixed && typed == nil ? 0.5 : 1)).font(size == .phone ? .callout : .title3).lineLimit(1)
                Spacer(minLength: 0)
                Text(verbatim: "$").font(.title3)
                TextField("Dollars a month", text: Binding(get: { typed ?? "" }, set: { new in journey.model.edit { $0.draft.cost = .other(new) } }), prompt: Text(verbatim: "Dollars"))
                    .textFieldStyle(.roundedBorder)
                    .frame(width: 90)
                    .focused($isTyping)
                    .accessibilityLabel("Dollars a month")
                Text(verbatim: "a month").font(size == .phone ? .callout : .title3).foregroundStyle(palette.secondaryText).lineLimit(1)
            }
        }
    }
}

/// How much of an amount FarCast's own parts count for, drawn with no figure
/// beside it: it is no figure of farcast's.
struct LimitShare: View {
    let share: Double
    @Environment(\.palette) private var palette

    var body: some View {
        GeometryReader { bar in
            ZStack(alignment: .leading) {
                Capsule().fill(palette.panelStroke)
                Capsule().fill(palette.money).frame(width: bar.size.width * min(max(share, 0), 1))
            }
        }
        .frame(height: 5)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: LimitTank.said(share)))
    }
}

/// How much of a limit FarCast's own parts take, filled from the bottom.
struct LimitTank: View {
    let share: Double
    @Environment(\.palette) private var palette

    var body: some View {
        GeometryReader { proxy in
            let own = max(proxy.size.height * min(share, 1), 26)
            VStack(spacing: 3) {
                RoundedRectangle(cornerRadius: 8, style: .continuous)
                    .fill(palette.focus.opacity(0.16))
                    .overlay(alignment: .topLeading) { Text(verbatim: "Your applications").padding(9).foregroundStyle(palette.text.opacity(0.86)) }
                RoundedRectangle(cornerRadius: 8, style: .continuous)
                    .fill(palette.money.opacity(0.85))
                    .frame(height: own)
                    .overlay(alignment: .leading) { Text(verbatim: "FarCast itself").padding(.horizontal, 9).foregroundStyle(palette.ground) }
            }
        }
        .font(.callout.weight(.medium))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: Self.said(share)))
    }

    static func said(_ share: Double) -> String { "FarCast itself takes about \(Int((share * 100).rounded())) percent" }
}
