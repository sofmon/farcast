import SwiftUI
import FarSightCore

/// What is fixed once the keys are made, and what the keys are.
struct KeysChoices: View {
    let journey: InstallJourney
    @Environment(\.installSize) private var size
    @Environment(\.palette) private var palette

    var body: some View {
        VStack(spacing: size.gap) {
            InstallPane(depth: 1.4, fills: false) {
                VStack(alignment: .leading, spacing: 14) {
                    Text(verbatim: journey.isFixed ? "Made for these five, which stay as they are." : "After this, these five cannot be changed.")
                        .font(size == .phone ? .headline : .title2.weight(.semibold))
                        .fixedSize(horizontal: false, vertical: true)
                    let facts = facts
                    if size == .phone {
                        Grid(alignment: .leading, horizontalSpacing: 16, verticalSpacing: 10) {
                            GridRow { fact(facts[0]).gridCellColumns(2) }
                            GridRow { fact(facts[1]); fact(facts[2]) }
                            GridRow { fact(facts[3]); fact(facts[4]) }
                        }
                    } else {
                        HStack(alignment: .top, spacing: 16) { ForEach(facts, id: \.name) { fact($0) } }
                    }
                }
            }
            InstallPane(depth: 1.8, fills: size == .wide) {
                HStack(alignment: .top, spacing: size == .phone ? 14 : 28) {
                    pair("eye", "One to look", "Shows you what runs and what it costs")
                    Rectangle().fill(palette.text.opacity(0.14)).frame(width: 1)
                    pair("hammer", "One to change things", "Only what you say yes to")
                }
                .fixedSize(horizontal: false, vertical: size != .wide)
            }
        }
    }

    /// One of the two pairs: the two are made together, and there is nothing
    /// to choose between them.
    private func pair(_ symbol: String, _ title: String, _ text: String) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: size == .wide ? 18 : 8) {
                Image(systemName: symbol).font(.system(size: size == .wide ? 60 : 30, weight: .thin)).foregroundStyle(palette.focus)
                HStack(spacing: size == .wide ? 8 : 4) {
                    Image(systemName: "key.fill")
                    Image(systemName: "key.fill")
                }
                .font(.system(size: size == .wide ? 36 : 22, weight: .light))
                .foregroundStyle(palette.money)
            }
            .frame(height: size == .wide ? 76 : 40)
            .accessibilityHidden(true)
            if size == .wide { Spacer(minLength: 0) }
            Text(verbatim: title).font(size == .phone ? .headline : .title2.weight(.semibold)).lineLimit(1).minimumScaleFactor(0.8)
            Text(verbatim: text).font(size == .phone ? .subheadline : .title3).foregroundStyle(palette.secondaryText).lineLimit(3, reservesSpace: size == .phone)
        }
        .multilineTextAlignment(.leading)
        .frame(maxWidth: .infinity, maxHeight: size == .wide ? .infinity : nil, alignment: .topLeading)
        .accessibilityElement(children: .combine)
    }

    private typealias Fact = (name: String, value: String, step: InstallStep)

    private var facts: [Fact] {
        let draft = journey.draft
        let region = journey.offer?.catalogue.region(draft.regionID)
        let project = switch draft.project {
        case .new: "a new one"
        case .existing(let id): Display.name(id)
        }
        return [
            ("Cloud", draft.cloud?.name ?? "", .cloud),
            ("Place", region.map(RegionWords.short) ?? "", .place),
            ("Limit", draft.costLimitCents.map { "\(InstallWords.dollars($0)) a month" } ?? "", .limit),
            ("Name", Display.name(draft.name), .name),
            ("Project", project, .name),
        ]
    }

    private func fact(_ fact: Fact) -> some View {
        Button { journey.go(to: fact.step) } label: {
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: fact.name).foregroundStyle(palette.secondaryText)
                Text(verbatim: fact.value).font(size == .phone ? .headline : .title3.weight(.semibold)).lineLimit(1).minimumScaleFactor(0.7)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .help("Go back to \(fact.step.label)")
    }
}
