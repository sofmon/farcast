import SwiftUI
import FarSightCore

/// Which cloud it runs on: the three FarCast is made for, side by side and
/// drawn alike, so that whoever installs it sees from the start that it is
/// a part of none of them. One can be picked today; pressing another says
/// where it stands. None is picked beforehand.
struct CloudChoices: View {
    let journey: InstallJourney
    @Environment(\.installSize) private var size
    @Environment(\.isEnabled) private var isEnabled

    var body: some View {
        let layout = size == .wide ? AnyLayout(HStackLayout(spacing: size.gap)) : AnyLayout(VStackLayout(spacing: size.gap))
        layout {
            ForEach(CloudProvider.allCases) { cloud in
                InstallTile(
                    isChosen: journey.draft.cloud == cloud,
                    // Once the choice is made for good, no card takes a press.
                    isExplained: cloud.isReady || !isEnabled ? nil : journey.picked[.cloud] == cloud.id, fills: size == .wide
                ) { press(cloud) } content: { CloudCard(cloud: cloud, price: price(cloud)) }
            }
        }
    }

    /// Beside the choices a wide window's help says it.
    private func price(_ cloud: CloudProvider) -> String? {
        guard size != .wide, cloud.isReady else { return nil }
        return journey.offer.map { CostWords.about($0.floor.totalCents) }
    }

    private func press(_ cloud: CloudProvider) {
        guard cloud.isReady else { return journey.explain(cloud.id, on: .cloud, opens: size != .wide) }
        journey.picked[.cloud] = nil
        journey.model.edit { $0.draft.cloud = cloud }
    }
}

/// A cloud by its name, in the app's own type and under the same drawing for
/// every one. There are no logos, by the operator's decision of 2026-12-23:
/// their owners keep them for those they have licensed, and a cloud added
/// later needs no more than its name.
private struct CloudCard: View {
    let cloud: CloudProvider
    var price: String?
    @Environment(\.installSize) private var size
    @Environment(\.palette) private var palette

    var body: some View {
        if size == .wide {
            VStack(alignment: .leading, spacing: 0) {
                drawing(64)
                Spacer(minLength: 0)
                Text(verbatim: cloud.words.owner).font(.system(size: 36, weight: .semibold))
                Text(verbatim: cloud.words.service).font(.system(size: 26)).foregroundStyle(palette.text.opacity(0.86))
                standing.font(.title3).padding(.top, 18)
            }
            .lineLimit(1)
            .minimumScaleFactor(0.8)
        } else {
            HStack(spacing: 18) {
                drawing(size == .phone ? 32 : 42).frame(width: size == .phone ? 44 : 58)
                VStack(alignment: .leading, spacing: 4) {
                    Text(verbatim: cloud.name).font(size == .phone ? .title3.weight(.semibold) : .title.weight(.semibold))
                    standing.font(size == .phone ? .subheadline : .title3)
                }
                Spacer(minLength: 0)
            }
            .padding(.vertical, size == .phone ? 8 : 14)
        }
    }

    private func drawing(_ points: CGFloat) -> some View {
        Image(systemName: "cloud")
            .font(.system(size: points, weight: .thin))
            .foregroundStyle(palette.focus)
            .accessibilityHidden(true)
    }

    private var standing: some View {
        HStack(spacing: 7) {
            // No tick, which would say that it is picked; and as high as each
            // other, so that the names stand in one line.
            Group {
                if cloud.isReady { Circle().fill(palette.running).frame(width: 9, height: 9) } else { Image(systemName: "hammer").font(.callout) }
            }
            .frame(width: 20, height: 18)
            .accessibilityHidden(true)
            Text(verbatim: (cloud.isReady ? "Ready to use" : "In development") + (price.map { ", \($0)" } ?? ""))
        }
        .foregroundStyle(palette.text.opacity(0.86))
    }
}
