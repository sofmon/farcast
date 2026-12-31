import SwiftUI
import FarSightCore

/// The right of a step: the panes the operator chooses on.
struct InstallChoices: View {
    let journey: InstallJourney
    let step: InstallStep

    var body: some View {
        switch step {
        case .welcome: WelcomeChoices(journey: journey)
        case .cloud: CloudChoices(journey: journey)
        case .place: PlaceChoices(journey: journey)
        case .limit: LimitChoices(journey: journey)
        case .name: NameChoices(journey: journey)
        case .keys: KeysChoices(journey: journey)
        case .google: GoogleChoices(journey: journey)
        case .install: AgreeChoices(journey: journey)
        case .removal: RemovalChoices(journey: journey)
        }
    }
}

extension InstallSize {
    /// Between one pane and the next, where the wallpaper shows.
    var gap: CGFloat { self == .wide ? 18 : self == .narrow ? 14 : 10 }
}

/// A symbol and a few words, large, for a tile.
struct InstallGlance: View {
    let symbol: String
    let title: String
    let text: String
    var symbolSize: CGFloat = 34
    @Environment(\.palette) private var palette
    @Environment(\.installSize) private var size

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Image(systemName: symbol)
                .font(.system(size: size == .phone ? 26 : symbolSize, weight: .light))
                .foregroundStyle(palette.focus)
                .frame(height: size == .phone ? 30 : symbolSize * 1.18)
            Spacer(minLength: 4)
            Text(verbatim: title).font(size == .phone ? .headline : .title2.weight(.semibold))
            Text(verbatim: text).font(size == .phone ? .subheadline : .title3).foregroundStyle(palette.secondaryText)
        }
        .multilineTextAlignment(.leading)
    }
}

/// A step whose choices farcast has not given yet, or could not: the way on
/// is the bar's "Try again".
struct InstallWaiting: View {
    let journey: InstallJourney
    let text: String

    var body: some View {
        InstallPane {
            if journey.trouble == nil {
                InstallWorking(text)
            } else {
                InstallGlance(symbol: "exclamationmark.triangle", title: "That did not work", text: "FarCast changed nothing", symbolSize: 48)
            }
        }
        .frame(maxHeight: 260)
    }
}
