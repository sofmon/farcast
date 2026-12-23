import SwiftUI
import FarSightCore

/// What a pane's glass is made of: the wallpaper's frosted form, and where
/// it is drawn in the window now.
struct InstallGlass {
    struct Picture: Identifiable {
        var id: String
        var frosted: CGImage
        var rect: CGRect
    }

    static let space = "farsight.install"
    /// How much of a pane is its own colour: the darkening, the same on
    /// every pane and at every moment.
    static let darkening = 0.72

    var pictures: [Picture] = []
}

nonisolated private struct InstallGlassKey: EnvironmentKey {
    static let defaultValue: InstallGlass? = nil
}
nonisolated private struct InstallShiftKey: EnvironmentKey {
    static let defaultValue: CGFloat = 0
}
nonisolated private struct InstallSizeKey: EnvironmentKey {
    static let defaultValue = InstallSize.wide
}

/// How much room the window has: help beside the choices, or behind a (?);
/// and on a phone, everything smaller.
enum InstallSize: Equatable {
    case wide, narrow, phone

    init(_ window: CGSize) {
        self = window.width >= 1060 && window.height >= 690 ? .wide : window.width >= 660 ? .narrow : .phone
    }
}

extension EnvironmentValues {
    nonisolated var installGlass: InstallGlass? {
        get { self[InstallGlassKey.self] }
        set { self[InstallGlassKey.self] = newValue }
    }
    /// How far across the window its step is from where it comes to rest.
    nonisolated var installShift: CGFloat {
        get { self[InstallShiftKey.self] }
        set { self[InstallShiftKey.self] = newValue }
    }
    nonisolated var installSize: InstallSize {
        get { self[InstallSizeKey.self] }
        set { self[InstallSizeKey.self] = newValue }
    }
}

/// One pane: a sheet of frosted, darkened glass over the wallpaper, lined up
/// with it, so it reads as laid over it and what is on it always reads.
struct InstallPane<Content: View>: View {
    /// How near it lies: nearer panes cross faster.
    var depth: CGFloat = 1
    var padding: CGFloat = 20
    var isChosen = false
    /// Under the pointer, or being explained.
    var isLit = false
    var alignment: Alignment = .topLeading
    var fills = true
    @ViewBuilder var content: Content
    @Environment(\.installShift) private var shift
    @Environment(\.installSize) private var size

    var body: some View {
        content
            .padding(size == .phone ? padding * 0.75 : padding)
            .frame(maxWidth: .infinity, maxHeight: fills ? .infinity : nil, alignment: alignment)
            .background { InstallPaneGlass(isChosen: isChosen, isLit: isLit) }
            .contentShape(InstallPaneGlass.shape)
            // Panes only ever part on the way, whichever way they go: the ones
            // in front of the others are the faster.
            .offset(x: shift * (1 + 0.07 * (shift < 0 ? 2.2 - depth : depth)))
    }
}

private struct InstallPaneGlass: View {
    let isChosen: Bool
    let isLit: Bool
    @Environment(\.installGlass) private var glass
    @Environment(\.palette) private var palette

    static var shape: RoundedRectangle { RoundedRectangle(cornerRadius: 22, style: .continuous) }

    var body: some View {
        GeometryReader { proxy in
            let at = proxy.frame(in: .named(InstallGlass.space))
            ZStack(alignment: .topLeading) {
                ForEach(glass?.pictures ?? []) { picture in
                    Image(decorative: picture.frosted, scale: 1)
                        .resizable()
                        .frame(width: picture.rect.width, height: picture.rect.height)
                        .offset(x: picture.rect.minX - at.minX, y: picture.rect.minY - at.minY)
                }
                palette.ground.opacity(InstallGlass.darkening)
                LinearGradient(colors: [.white.opacity(0.055), .white.opacity(0.0)], startPoint: .top, endPoint: .center)
                if isChosen { palette.focus.opacity(0.13) }
                if isLit { Color.white.opacity(0.07) }
            }
            .frame(width: at.width, height: at.height, alignment: .topLeading)
        }
        .clipShape(Self.shape)
        .overlay {
            Self.shape.strokeBorder(
                isChosen ? AnyShapeStyle(palette.focus) : AnyShapeStyle(LinearGradient(colors: [.white.opacity(isLit ? 0.55 : 0.34), .white.opacity(isLit ? 0.25 : 0.08)], startPoint: .top, endPoint: .bottom)),
                lineWidth: isChosen ? 2 : 1
            )
        }
        .shadow(color: .black.opacity(0.24), radius: 12, y: 5)
        .accessibilityHidden(true)
    }
}

/// A pane that takes a press: a choice, ringed once made; or a thing that is
/// only explained, which carries the same (?) as the step's own help.
struct InstallTile<Content: View>: View {
    var depth: CGFloat = 1.6
    var padding: CGFloat = 18
    var isChosen = false
    /// Nil for a choice; whether it is being explained, for the other kind.
    var isExplained: Bool? = nil
    var showsSign = true
    var alignment: Alignment = .topLeading
    var fills = true
    let press: () -> Void
    @ViewBuilder var content: Content
    @State private var isUnder = false
    @Environment(\.isEnabled) private var isEnabled
    @Environment(\.installSize) private var size

    var body: some View {
        Button(action: press) {
            InstallPane(depth: depth, padding: padding, isChosen: isChosen, isLit: isEnabled && (isUnder || isExplained == true), alignment: alignment, fills: fills) {
                content.frame(maxWidth: .infinity, maxHeight: fills ? .infinity : nil, alignment: alignment).overlay(alignment: .topTrailing) {
                    if let isExplained, showsSign { InstallSign(isOn: isExplained) }
                }
            }
            // A choice that cannot be changed stands back.
            .opacity(isEnabled || isChosen || isExplained != nil ? 1 : 0.55)
        }
        .buttonStyle(InstallTileStyle())
        .onHover { isUnder = $0 }
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(isChosen ? [.isButton, .isSelected] : .isButton)
        // A checkmark brings the trait with it.
        .accessibilityRemoveTraits(isChosen ? [] : .isSelected)
        .accessibilityHint(isExplained == nil ? "" : "Explains it")
    }
}

/// "This can be explained", on everything that can.
struct InstallSign: View {
    var isOn = false
    @Environment(\.palette) private var palette

    var body: some View {
        Image(systemName: isOn ? "questionmark.circle.fill" : "questionmark.circle")
            .font(.system(size: 17, weight: .light))
            .foregroundStyle(isOn ? palette.focus : palette.secondaryText)
            .accessibilityHidden(true)
    }
}

private struct InstallTileStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label.scaleEffect(configuration.isPressed ? 0.985 : 1).animation(.snappy(duration: 0.15), value: configuration.isPressed)
    }
}

/// The step's name and its one sentence; in a narrow window also the (?)
/// that opens the help.
struct InstallTitlePane: View {
    let journey: InstallJourney
    let step: InstallStep
    @Environment(\.palette) private var palette
    @Environment(\.installSize) private var size

    var body: some View {
        InstallPane(depth: 0.6, fills: false) {
            HStack(alignment: .center, spacing: 12) {
                VStack(alignment: .leading, spacing: 5) {
                    Text(verbatim: journey.title(step))
                        .font(.system(size: size == .wide ? (step == .welcome ? 38 : 30) : size == .narrow ? 26 : 22, weight: .semibold))
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityAddTraits(.isHeader)
                    Text(verbatim: journey.about(step))
                        .font(size == .phone ? .body : .title3)
                        .foregroundStyle(palette.secondaryText)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                if size != .wide {
                    Button { journey.explainStep() } label: {
                        Image(systemName: journey.isHelpOpen ? "xmark.circle.fill" : "questionmark.circle")
                            .font(.system(size: 26, weight: .light))
                            .foregroundStyle(palette.focus)
                            .contentShape(Circle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(journey.isHelpOpen ? "Close the explanation" : "Explain this step")
                }
            }
        }
    }
}

/// What the thing pressed is. It is as high as what it says, so the sky
/// stays open under it.
struct InstallHelpPane: View {
    let journey: InstallJourney
    let step: InstallStep
    @Environment(\.installSize) private var size
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    @Environment(\.palette) private var palette

    var body: some View {
        InstallPane(depth: 0.6, fills: false) {
            InstallHelpText(journey: journey, step: step)
                .frame(minHeight: size == .wide ? 180 : nil, alignment: .top)
                .overlay(alignment: .topTrailing) {
                    if size != .wide {
                        Button { journey.isHelpOpen = false } label: {
                            Image(systemName: "xmark.circle.fill").font(.system(size: 26)).foregroundStyle(palette.secondaryText).contentShape(Circle())
                        }
                        .buttonStyle(.plain)
                        .keyboardShortcut(.cancelAction)
                        .accessibilityLabel("Close the explanation")
                    }
                }
        }
        .animation(reduceMotion ? nil : .easeOut(duration: 0.22), value: journey.picked[step])
    }
}

private struct InstallHelpText: View {
    let journey: InstallJourney
    let step: InstallStep
    @Environment(\.palette) private var palette
    @Environment(\.installSize) private var size
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        let help = journey.help(step)
        VStack(alignment: .leading, spacing: size == .phone ? 10 : 14) {
            Image(systemName: help.symbol)
                .font(.system(size: size == .phone ? 26 : 34, weight: .light))
                .foregroundStyle(palette.focus)
                .frame(height: size == .phone ? 30 : 38)
                .accessibilityHidden(true)
            Text(verbatim: help.title)
                .font(.title2.weight(.semibold))
                .fixedSize(horizontal: false, vertical: true)
                .accessibilityAddTraits(.isHeader)
            ForEach(help.text, id: \.self) { text in
                Text(verbatim: text)
                    .font(size == .phone ? .body : .title3)
                    .foregroundStyle(palette.text.opacity(0.86))
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let notice = help.notice {
                InstallNotice(notice.tone, notice.text).font(.body).fixedSize(horizontal: false, vertical: true)
            }
            switch help.drawing {
            case .toolbar(let mark): LandmarkToolbar(marking: mark)
            case .authorize: LandmarkAuthorize()
            case .terminal(let terminal): terminal
            case nil: EmptyView()
            }
            if let address = help.address { InstallOpenButton(address, model: journey.model) }
            if !help.acts.isEmpty {
                HStack(spacing: 10) { ForEach(help.acts) { act in Button(act.title, action: act.run).hudButton() } }.controlSize(.large)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .id(help.title)
        .transition(.opacity)
        .animation(reduceMotion ? nil : .easeOut(duration: 0.22), value: help.title)
    }
}
