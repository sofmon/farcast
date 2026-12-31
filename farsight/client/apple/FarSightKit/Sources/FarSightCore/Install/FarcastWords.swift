/// What the wizard says of a copy of farcast: what is wrong with the file,
/// and, once it has said what it can do, why it cannot install and how one
/// that can is built.
public enum FarcastWords {
    /// What the finder's list says under a copy's path.
    public static func verdict(_ verdict: FarcastCandidate.Verdict) -> String {
        switch verdict {
        case .usable: "Can be used"
        // Settings' words follow a file's name; here they are a sentence.
        case .refused(let reason): "Cannot be used: \(reason.words.hasPrefix("is ") ? "it " : "")\(reason.words)."
        }
    }

    public static let cannotInstall = "This farcast cannot install"

    /// Why it cannot; nil for one that can.
    public static func why(_ ability: InstallOffer.Ability) -> String? {
        switch ability {
        case .carried: nil
        case .notRelease:
            "It carries FarCast's own parts, and it is not a release, so it does not put them into your project."
        case .fromCheckout:
            "It carries none of FarCast's own parts. It would first have to compile them on this Mac, from source code and with Go. This app installs only with a farcast that carries them."
        case .noSource:
            "It carries none of FarCast's own parts, and an install needs them."
        case .unknown:
            "It does not say whether it can install, in words this app knows. This app and it may not be from the same release."
        }
    }

    /// What is as good as before.
    public static let stillReads = "Nothing was made. It still reads what this Mac holds as well as any."

    /// The same, of an install begun before that this one cannot finish.
    public static let staysAsItIs = "Your install stays as it is. This farcast can still remove it: go back, and press Remove it there."

    /// How to come to one that can, in order. The Go toolchain it needs is
    /// pinned, so the whole line is the README's to give.
    public static let howToBuild = [
        "In a checkout of FarCast with nothing uncommitted, go to the commit that this app was built from.",
        "Run its release tool there: go run ./farsight/cli/cmd/farcast-release build. The README in farsight/client/apple has the whole line.",
        "Put the farcast it writes in the place of this one, and press Try again. Settings (⌘,) takes one kept anywhere else.",
    ]
}
