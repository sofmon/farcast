/// What farcast's blocks ask and print in Cloud Shell, word for word, where
/// the wizard shows it beside the browser so that the two windows say the
/// same. Each is held to the blocks farcast writes (CloudShellWordsTests).
/// How a setup ends other than well is BlockTrouble's to quote.
public enum CloudShellWords {
    /// The setup's one question, without the project it ends on: in a project
    /// it makes, the one it asks where there is one billing account.
    public static func question(_ origin: ProjectOrigin) -> String {
        switch origin {
        case .setup:
            "Make this new project, link it to the billing account above, and create a workload identity pool, "
                + "its providers, three service accounts and their roles in it?"
        case .given:
            "Create a workload identity pool, its providers, three service accounts and their roles in this project?"
        }
    }

    /// The question that comes only when a count is not 0 or was not read.
    public static let secondQuestion = "A Workload Identity count is not 0, or was not read in full. Go on?"

    public static let setupComplete = "Setup complete."
    /// Above the one line to bring back.
    public static let beforeTheLine = "Paste the next line back where the installer asks for it:"

    /// A teardown's one question, without the project it ends on.
    public static func teardownQuestion(_ command: PlanCommand) -> String {
        command.isRelease
            ? "Remove the workload identity pool, its providers, the three service accounts and their roles?"
            : "Remove what the unfinished setup created?"
    }

    /// The pool's line, where the teardown did its work or had none to do.
    public static let poolDeleted = "pool: deleted"
    public static let poolAbsent = "pool: absent"
    /// A teardown's last line, and how the last line of one that did not get
    /// through begins.
    public static let teardownComplete = "Teardown complete."
    public static let teardownNotComplete = "Teardown not complete"
}
