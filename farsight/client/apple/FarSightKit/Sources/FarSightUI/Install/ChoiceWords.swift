import FarSightCore

/// The words for what is wrong with a choice.
enum ChoiceWords {
    static func problem(_ problem: InstallDraft.NameProblem) -> String {
        switch problem {
        case .empty: "It needs a name. Type one, or take another suggestion."
        case .reservedPrefix: "A name cannot begin with “farcast-”: FarCast puts that before it on what it makes in Google."
        case .shape: "A name is lowercase letters, digits and hyphens. It begins with a letter, does not end with a hyphen, and has 32 characters at most."
        }
    }

    /// farcast's refusal of a name; nil for one it takes.
    static func refusal(_ state: InstallCheck.NameState) -> String? {
        switch state {
        case .free: nil
        case .taken: "This \(InstallWords.device) already holds a FarCast or an install of that name."
        case .reservedPrefix: problem(.reservedPrefix)
        case .notAName: problem(.shape)
        }
    }

    /// farcast's refusal of a limit, which the form had taken for an amount.
    static let notALimit = "FarCast does not take that monthly limit. Go back and choose another."

    /// Nil while nothing is pasted: that is no mistake yet.
    static func problem(_ problem: InstallDraft.ProjectProblem) -> String? {
        switch problem {
        case .empty: nil
        case .number: "That is the project number. Its ID is beside it in Google's list."
        case .displayName: "That is the project's name. Its ID has no spaces and no capitals."
        case .shape: notAnID
        }
    }

    static let notAnID = "That is not a project's ID: one is 6 to 30 lowercase letters, digits and hyphens, and begins with a letter."
}
