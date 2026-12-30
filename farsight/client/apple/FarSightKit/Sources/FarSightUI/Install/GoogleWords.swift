import FarSightCore

/// The words of what happens at Google: what the operator reads beside the browser.
/// Those that name a thing Cloud Shell prints quote the setup's own text, so
/// the two windows say the same.
enum GoogleWords {
    static let copySetup = "Copy the setup"
    static let copyTeardown = "Copy the teardown"
    static let openCloudShell = "Open Cloud Shell in your browser"

    /// How a text goes into Cloud Shell.
    static let paste = InstallWords.isTouch
        ? "Press and hold in the black area, tap Paste, then Return."
        : "Click in the black area, press ⌘V, then Return. Allow a large paste if it asks."

    // MARK: - What Cloud Shell asks and prints

    /// The setup's one question, without the project it ends on.
    static func question(_ origin: ProjectOrigin) -> String {
        switch origin {
        case .setup:
            "Make this new project, link it to the billing account above, and create a workload identity pool, "
                + "its providers, three service accounts and their roles in it?"
        case .given:
            "Create a workload identity pool, its providers, three service accounts and their roles in this project?"
        }
    }

    static let secondQuestion = "A Workload Identity count is not 0, or was not read in full. Go on?"
    static let beforeTheLine = "Paste the next line back where the installer asks for it:"

    static func teardownQuestion(_ command: PlanCommand) -> String {
        command == .release
            ? "Remove the workload identity pool, its providers, the three service accounts and their roles?"
            : "Remove what the unfinished setup created?"
    }

    // MARK: - The line back

    /// What `line` is, said by its field and never by a value of it.
    static func verdict(_ line: PastedLine) -> (tone: InstallNotice.Tone, text: String) {
        switch line {
        case .empty:
            (.information, "Cloud Shell prints one line at the very end. Paste it here.")
        case .whole:
            (.good, "That is this install's line.")
        case .joined:
            (.good, "That is this install's line. It came in pieces, and FarCast has joined them.")
        case .bareNumber:
            (.problem, "That is the project's number alone. FarCast needs the whole line, which begins with s1.")
        case .refused(let error):
            (.problem, refusal(error))
        }
    }

    static let setupInTheBox = "That is the setup. It goes into Cloud Shell, in your browser."

    private static func refusal(_ error: SetupLineError) -> String {
        switch (error.field, error.reason) {
        case (.tag, .otherLine):
            "That is another kind of line. The one to copy begins with s1."
        case (.line, _), (.tag, _):
            "That is not the line. Copy the last one Cloud Shell printed: it begins with s1."
        case (.fields, _):
            "A part of the line is missing, or there is something beside it. Copy all of it, even if it wraps."
        case (let field, .mismatch):
            "\(name(field, capital: true)) in that line is not this install's. It is another install's line, or an older one. "
                + "Copy the last line Cloud Shell printed. If this install's setup has not run there yet, paste the setup into Cloud Shell first."
        case (let field, _):
            "\(name(field, capital: true)) in that line is not whole. Copy the line again, all of it."
        }
    }

    /// farcast's own refusal of a line, by the field it names. The box may be
    /// empty under it: farcast keeps the line of an install gone on with.
    static func refusedByFarcast(_ field: SetupLineField?) -> String {
        let at = switch field {
        case nil, .line, .tag, .fields: ""
        case let field?: ", at \(name(field))"
        }
        return "FarCast refused the line\(at). Copy it again from Cloud Shell, all of it."
    }

    static func name(_ field: SetupLineField, capital: Bool = false) -> String {
        let rest = switch field {
        case .line: "line"
        case .tag: "beginning"
        case .fields: "parts"
        case .project: "project"
        case .number: "project's number"
        case .pool: "pool"
        case .readerProvider: "reader's provider"
        case .writerProvider: "writer's provider"
        case .readerAccount: "reader's account"
        case .writerAccount: "writer's account"
        case .nodeAccount: "machines' account"
        case .region: "region"
        case .cluster: "cluster"
        }
        return (capital ? "The " : "the ") + rest
    }

    // MARK: - When the setup does not end complete

    /// What the operator sees in Cloud Shell: the setup's own words where it
    /// has fixed ones (`isPrinted`), and what happened where it has none.
    static func seen(_ trouble: BlockTrouble) -> (text: String, isPrinted: Bool) {
        switch trouble {
        case .notAuthorized: ("does not let Cloud Shell act for this account", true)
        case .policy: ("refused by policy: …", true)
        case .billing: ("the message names billing", true)
        case .projectRefused: ("The new project was refused", false)
        case .billingLinkRefused: ("The project was made, and linking the billing account was refused", false)
        case .noPolicy: ("refused; the message names no policy", true)
        case .usedID: ("the ID may be a deleted one", true)
        case .numberNotRead: ("project number: not read", true)
        case .other: ("It stopped half way, or says anything else", false)
        }
    }

    static func advice(_ trouble: BlockTrouble, _ origin: ProjectOrigin) -> String {
        switch trouble {
        case .notAuthorized:
            "Press Authorize when Google's page asks, and the setup goes on by itself. "
                + "If nothing asks within a minute, or it has stopped, press Control-C there and reload the page. Then paste the same setup again."
        case .policy:
            "An organization's policy does not allow this setup, so it cannot go on this way. Note the policy's name, then remove this install: "
                + "its teardown takes back whatever was made. FarCast never asks you to relax a policy."
        case .billing:
            origin == .setup
                ? "There is no open billing account to link, or Google refused over billing. Set up billing, then paste the same setup again."
                : "The project has no billing, or its billing is closed. Set up billing, then paste the same setup again."
        case .projectRefused:
            "A policy, a permission or a limit on how many projects you may have stopped it, and nothing was made. "
                + "Remove this install, then start again, and at Name pick “One I have” for the project."
        case .billingLinkRefused:
            "This account may not link that billing account, or the billing account holds as many projects as it may. "
                + "Paste the same setup again: it keeps the project and asks again, so you can take another billing account."
        case .noPolicy:
            "Check the account picture, and that this account is the project's Owner. Then paste the same setup again."
        case .usedID:
            "Google keeps a deleted ID for about 30 days, so this setup's cannot be used. Remove this install and start again, which draws new ones."
        case .numberNotRead:
            origin == .setup
                ? "Check the account picture: another account cannot see the project. If it is the wrong one, switch to the right one. "
                    + "Then paste the same setup again. If it ends the same way, remove this install and start again."
                : "Check the account picture and the project's ID. If the account is the wrong one, switch to the right one, and paste the same setup again. "
                    + "If the ID is wrong, remove this install and start again: the setup names its own project."
        case .other:
            "Paste the same setup again: it keeps what exists. If it ends the same way, remove this install."
        }
    }
}

extension InstallFlow {
    /// S5's box holds the setup itself, which goes to Cloud Shell.
    var isSetupInTheBox: Bool {
        guard let setup else { return false }
        return pasted.trimmingCharacters(in: .whitespacesAndNewlines) == setup.block.trimmingCharacters(in: .whitespacesAndNewlines)
    }
}
