import FarSightCore

/// The words of what happens at Google: what the operator reads beside the
/// browser. What Cloud Shell itself asks and prints is quoted from
/// CloudShellWords and BlockTrouble, so the two windows say the same.
enum GoogleWords {
    static let copySetup = "Copy the setup"
    static let copyTeardown = "Copy the teardown"
    static let openCloudShell = "Open Cloud Shell in your browser"

    /// How a text goes into Cloud Shell.
    static let paste = InstallWords.isTouch
        ? "Press and hold in the black area, tap Paste, then Return."
        : "Click in the black area, press ⌘V, then Return. Allow a large paste if it asks."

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

    /// The box is empty, and farcast kept what the check needs of the line.
    static let keptLine = "This install's line is on this \(InstallWords.device) already. Check it, or paste it again."
    static let setupInTheBox = "That is the setup. It goes into Cloud Shell, in your browser."

    private static func refusal(_ error: SetupLineError) -> String {
        switch (error.field, error.reason) {
        case (.tag, .otherLine):
            "That is another kind of line. The one to copy begins with s1."
        case (.line, _), (.tag, _):
            "That is not the line. Copy the last one Cloud Shell printed: it begins with s1."
        case (.fields, _):
            // Another install's line comes here too, once a terminal broke it:
            // in pieces, no field of it can be named.
            "That is not this install's line in one piece: a part is missing, something is beside it, or it is another install's line. "
                + "Copy all of the last line Cloud Shell printed, even if it wraps."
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
        guard let quote = trouble.quote else { return ("It stopped half way, or says anything else", false) }
        // What follows is a policy's name, which is Google's to say.
        return (quote.hasSuffix(": ") ? quote + "…" : quote, true)
    }

    /// Where the setup was, over the ends it can come to there.
    static func stage(_ stage: BlockTrouble.Stage) -> String? {
        switch stage {
        case .start: nil
        case .project: "At the new project"
        case .billing: "At its billing"
        case .setup: "On any other line"
        }
    }

    private static let withYourOwn = "remove this install and start again, and at Name pick “One I have” for the project."

    /// What to do about it: what the setup's own line says to do, for this
    /// window.
    static func advice(_ trouble: BlockTrouble, _ origin: ProjectOrigin) -> String {
        switch trouble {
        case .notAuthorized:
            "Press Authorize when Google's page asks, and the setup goes on by itself. "
                + "If nothing asks within a minute, or it has stopped, press Control-C there and reload the page. Then paste the same setup again."
        case .projectShutDown:
            "The project this setup made was shut down. For about 30 days its owner can restore it in Google's console, and then you paste the same setup again. "
                + "Otherwise remove this install and start again, which draws a new one."
        case .projectPolicy:
            "An organization's policy does not allow this new project. Ask an administrator about that policy, then paste the same setup again. Or \(withYourOwn)"
        case .projectIDTaken:
            "It is most likely this very project: still being made, or made while Cloud Shell was signed in with another account of yours. "
                + "Check the account picture, wait a few minutes, and paste the same setup again. "
                + "If it stops here again, remove this install and start again, which draws another ID."
        case .projectLimit:
            "This account has as many projects as Google allows it, and one that is shut down still counts for about 30 days. "
                + "Ask Google for more, then paste the same setup again. Or \(withYourOwn)"
        case .termsNotAccepted:
            "This account has not accepted the terms of Google Cloud yet. Open Google's console once with this account and read them there. "
                + "If you accept them, paste the same setup again."
        case .projectIDRefused:
            "Google does not take this project's ID. Remove this install and start again, which draws another one."
        case .projectNotAllowed:
            "This account may not make a project where Google puts a new one, or a policy stops it. "
                + "Ask an administrator to allow it, then paste the same setup again. Or \(withYourOwn)"
        case .projectNotSeen:
            "Google gave no reason that the setup knows, and may still be making the project. Wait a few minutes, then paste the same setup again."
        case .billingNotRead:
            "Google did not say how the project is billed, and nothing was changed. Paste the same setup again."
        case .billingAccountsNotRead:
            "Google did not list your billing accounts, and nothing was changed. Check the account picture, then paste the same setup again."
        case .billingAccountsNotUnderstood:
            "The setup could not read Google's list of your billing accounts, and nothing was changed. Trying again does not change it: \(withYourOwn)"
        case .noBillingAccount:
            "This account sees no open billing account, and nothing was changed. Check the account picture. "
                + "If it is the right one, set up billing, or in a company ask whoever runs its billing. Then paste the same setup again."
        case .billingLinkPolicy:
            "An organization's policy does not allow this link. The project stays, with nothing of the setup in it. "
                + "Ask an administrator about that policy, then paste the same setup again, or paste it to pick another billing account. "
                + "If none may be linked, remove this install."
        case .billingLinkLimit:
            "That billing account holds as many projects as Google allows it. Disable billing there for a project you no longer use, or ask Google for more. "
                + "Then paste the same setup again: it keeps the project and asks again, so you can pick another billing account too."
        case .billingLinkNotAllowed:
            "Most likely this account may not use that billing account. Whoever runs it can give this account the role Billing Account User. "
                + "Then paste the same setup again, or paste it to pick another billing account. If there is none you may use, remove this install."
        case .billingLinkNotSeen:
            "Google did not confirm the link, and gave no reason that the setup knows. It may pass: wait a few minutes, then paste the same setup again. It keeps the project."
        case .billingNotEnabled:
            "The link is made, and Google does not show billing as enabled yet. It may need longer, or that billing account is closed or suspended: look at it on Google's billing page. "
                + "Then paste the same setup again."
        case .policy:
            "An organization's policy does not allow this setup, so it cannot go on this way. Note the policy's name, then remove this install: "
                + "its teardown takes back whatever was made. FarCast never asks you to relax a policy."
        case .billing:
            "The project has no billing, or its billing is closed. Set up billing, then paste the same setup again."
        case .noPolicy:
            "Check the account picture, and that this account is the project's Owner. Then paste the same setup again."
        case .usedID:
            "Google keeps a deleted ID for about 30 days, so this setup's cannot be used. Remove this install and start again, which draws new ones."
        case .deletedPool:
            "The setup's pool, or a provider in it, was deleted before, and Google keeps it for about 30 days. Remove this install and start again, which draws new ones."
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
