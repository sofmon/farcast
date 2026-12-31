/// What the app says where it offers a copy of the storage keys, and on the
/// page that saves one: what is lost without it, what the copy gives away,
/// and what makes a passphrase somebody can still type years later (ADR 0021
/// decision 9). It never presses: the page can be left, and nothing waits.
public enum KeyCopyWords {
    public static let title = "Keep a copy of the storage keys"
    /// Under it, where the copy is offered.
    public static let short = "Without them, what you store cannot be read again."
    public static let open = "Save a copy…"
    /// The same, where nothing around it says whose or of what.
    public static let openFromStart = "Save a copy of its storage keys…"

    // MARK: - Why, and what it is

    /// What is lost without one, for good.
    public static func why(_ instance: String) -> [String] {
        let name = Display.name(instance)
        return [
            "What \(name) stores is locked with keys, and they are in a file on this Mac. FarCast keeps no other copy of that file anywhere.",
            "If the file is lost, with this Mac or without it, and there is no copy, everything \(name) has stored is lost for good. Nobody can get it back, and neither can FarCast.",
        ]
    }

    /// What the copy is, and what it is not.
    public static func about(_ instance: String) -> [String] {
        let name = Display.name(instance)
        return [
            "The copy is one new file, locked with a passphrase that you choose.",
            "Whoever has both the file and the passphrase can read everything \(name) has stored.",
            "Nobody can recover the passphrase. Without it the file opens nothing.",
            "It holds the storage keys alone, so it does not replace the other keys this Mac has for \(name).",
            // farcast draws every application's keys as it first runs it, and
            // a copy made before that has none of them.
            "It holds the keys there are today. An application you run for the first time later gets keys of its own: save another copy after that.",
        ]
    }

    public static let optional = "You can leave this for another day. FarCast works without a copy."

    // MARK: - The place

    public static let placeTitle = "Where it goes"
    public static let placeAdvice = "Not on this Mac alone, or it is lost together with the keys. A memory stick you keep somewhere else will do."
    public static let choose = "Choose a place…"
    public static let chooseAnother = "Choose another place…"

    /// Why nothing can be saved at a place; nil where it can.
    public static func refusal(_ verdict: KeyCopyPlace.Verdict) -> String? {
        switch verdict {
        case .free: nil
        case .taken: "Something is there already. FarCast writes over nothing and deletes nothing, so choose another place."
        case .noFolder: "The folder is not there. Choose another place."
        case .notAPath: "That is no place for a file. Choose another."
        }
    }

    // MARK: - The passphrase

    public static let passphraseTitle = "The passphrase"
    public static let passphraseAdvice = "At least \(Passphrase.leastCharacters) characters. Four or five plain words are easy to type again, and every space and capital counts. "
        + "Use one you use nowhere else, and write it down or put it in a password manager, away from the file."
    public static let firstBox = "The passphrase"
    public static let secondBox = "The same once more"

    /// What the boxes still need; nil before anything is typed.
    public static func state(_ state: PassphraseEntry.State) -> String? {
        switch state {
        case .empty: nil
        case .tooShort(let missing): "It needs \(missing == 1 ? "one more character" : "\(missing) more characters")."
        case .tooLong: "It is longer than farcast takes."
        case .notRepeated: "Type the same once more, so that a slip does not lock you out."
        case .different: "The two are not the same."
        case .ready: "Both are the same."
        }
    }

    public static func caution(_ caution: PassphraseEntry.Caution) -> String {
        switch caution {
        case .edgeSpace: "It begins or ends with a space. Nobody sees one there, and it counts."
        case .unusual: "It has a character that not every keyboard has. On another one you may not be able to type it."
        }
    }

    // MARK: - The run, and what came of it

    public static let save = "Save the copy"
    public static let saving = "Saving the copy…"
    /// Where the page is open and its instance is not one to copy from now.
    public static let notNow = "FarCast cannot copy its keys now: farcast does not list it as finished, or another farcast on this Mac is at work on it."

    public static func title(_ outcome: KeyCopy.Outcome) -> String {
        switch outcome {
        case .saved: "The copy is saved"
        case .notMade: "No copy was made"
        case .unknown: "FarCast cannot tell whether a copy was made"
        }
    }

    /// farcast's own words among them, as `Display` lets them through.
    public static func text(_ outcome: KeyCopy.Outcome) -> [String] {
        switch outcome {
        case .saved(let path): [
            "It is at \(Display.name(path)).",
            "FarCast does not keep the passphrase. Write it down now if you have not, and not beside the file.",
            "To put the keys back from it one day, use farcast storage key import in Terminal.",
        ]
        case .notMade(let failure): [Display.message(failure.message), again]
        case .unknown(let failure, let path): [
            Display.message(failure.message),
            "Do not count on a file at \(Display.name(path)): it may be no copy, or half of one. FarCast deletes nothing there.",
            again,
        ]
        }
    }

    private static let again = "Choose another place to try again. The passphrase is typed again too: FarCast has forgotten it."
}
