import SwiftUI
import FarSightCore

/// The colours of what is drawn as the provider's: a light page and a dark
/// terminal, whatever the wallpaper, so neither passes for a part of FarCast.
enum LandmarkColors {
    /// What the operator is to look for: 5.4:1 on the page.
    static let mark = Color(SRGBColor(hex: 0x1F5FBF))
    static let terminal = Color(SRGBColor(hex: 0x101418))
    static let terminalBar = Color(SRGBColor(hex: 0x2A3036))
    static let terminalText = Color(SRGBColor(hex: 0xD6DBE0))
    /// What the operator types, or copies.
    static let terminalMark = Color(SRGBColor(hex: 0xFFD479))
}

/// The top of a page at the provider, drawn, with one thing on it marked: a
/// landmark to find in the browser, and no picture of the real page.
struct LandmarkToolbar: View {
    enum Mark: CaseIterable {
        case projectPicker, cloudShellButton, accountPicture

        var spoken: String {
            switch self {
            case .projectPicker: "Drawing: the project picker, at the top left of the page"
            case .cloudShellButton: "Drawing: the Cloud Shell button, at the top right of the page, a small terminal prompt"
            case .accountPicture: "Drawing: the account picture, at the top right corner of the page"
            }
        }
    }

    let marking: Mark
    @Environment(\.palette) private var palette

    private static var shape: RoundedRectangle { RoundedRectangle(cornerRadius: 8, style: .continuous) }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 4) {
                ForEach(0..<3, id: \.self) { _ in Circle().fill(palette.pageInkStrong).frame(width: 5, height: 5) }
                Capsule().fill(palette.page).frame(height: 8).padding(.leading, 4)
            }
            .padding(.horizontal, 8)
            .frame(height: 16)
            .background(palette.pageInk)
            HStack(spacing: 9) {
                mark(.projectPicker) {
                    HStack(spacing: 3) {
                        RoundedRectangle(cornerRadius: 1.5).frame(width: 30, height: 4)
                        Image(systemName: "chevron.down").font(.system(size: 6, weight: .bold))
                    }
                    .padding(.horizontal, 5)
                    .frame(height: 16)
                    .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(lineWidth: 1))
                }
                Spacer(minLength: 0)
                mark(.cloudShellButton) {
                    Image(systemName: "greaterthan.square")
                        .font(.system(size: 14, weight: .medium))
                        .frame(width: 16, height: 16)
                }
                Image(systemName: "bell").font(.system(size: 11)).foregroundStyle(palette.pageInkStrong)
                mark(.accountPicture) {
                    Image(systemName: "person.crop.circle.fill")
                        .font(.system(size: 17))
                        .frame(width: 18, height: 18)
                }
            }
            .padding(.horizontal, 10)
            .frame(height: 34)
            VStack(alignment: .leading, spacing: 5) {
                ForEach([92, 118, 70], id: \.self) { width in
                    RoundedRectangle(cornerRadius: 1.5).fill(palette.pageInk).frame(width: width, height: 4)
                }
            }
            .padding(.horizontal, 10)
            .padding(.top, 2)
            .padding(.bottom, 12)
        }
        .frame(width: 172, alignment: .leading)
        .background(palette.page)
        .clipShape(Self.shape)
        .overlay(Self.shape.strokeBorder(palette.panelStroke))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: marking.spoken))
        .accessibilityAddTraits(.isImage)
    }

    /// `thing`, ringed and in colour when it is the one to find.
    private func mark(_ which: Mark, @ViewBuilder _ thing: () -> some View) -> some View {
        let isMarked = which == marking
        return thing()
            .foregroundStyle(isMarked ? LandmarkColors.mark : palette.pageInkStrong)
            .overlay {
                if isMarked {
                    RoundedRectangle(cornerRadius: 9, style: .continuous)
                        .strokeBorder(LandmarkColors.mark, lineWidth: 2)
                        .padding(-5)
                }
            }
    }
}

/// Cloud Shell asking to act as the signed-in account, drawn, its button to
/// press marked.
struct LandmarkAuthorize: View {
    @Environment(\.palette) private var palette

    private static var shape: RoundedRectangle { RoundedRectangle(cornerRadius: 8, style: .continuous) }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(verbatim: "Authorize Cloud Shell")
                .font(.system(size: 10, weight: .semibold))
                .foregroundStyle(Color.black.opacity(0.75))
            VStack(alignment: .leading, spacing: 4) {
                ForEach([128, 104], id: \.self) { width in
                    RoundedRectangle(cornerRadius: 1.5).fill(palette.pageInk).frame(width: width, height: 4)
                }
            }
            HStack(spacing: 10) {
                Spacer(minLength: 0)
                RoundedRectangle(cornerRadius: 1.5).fill(palette.pageInkStrong).frame(width: 26, height: 4)
                Text(verbatim: "Authorize")
                    .font(.system(size: 10, weight: .semibold))
                    .foregroundStyle(palette.page)
                    .padding(.horizontal, 8)
                    .padding(.vertical, 4)
                    .background(LandmarkColors.mark, in: Capsule())
            }
        }
        .padding(12)
        .frame(width: 172)
        .background(palette.page, in: Self.shape)
        .overlay(Self.shape.strokeBorder(palette.panelStroke))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Drawing: Cloud Shell asks to be authorized, with a button that says Authorize")
        .accessibilityAddTraits(.isImage)
    }
}
