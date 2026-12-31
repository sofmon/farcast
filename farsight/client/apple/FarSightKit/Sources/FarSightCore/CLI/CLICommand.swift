/// Every command the app runs, and the only argv it ever builds (ADR 0021
/// decision 9, amended 2026-12-25, and Verification 5). The words are exactly
/// `testdata/app/argv.json`'s, which the CLI's own tests run, with its
/// placeholders filled in:
/// - the root's flags go before the command name, where Go's root flag set
///   takes them: `--config <dir> -o json`, and `--events` where a run has
///   progress to tell;
/// - a value follows its own flag, which takes the next word whatever it
///   looks like, and `--` ends flag parsing before an instance's name. So no
///   value is ever read as a flag.
///
/// No other flag exists in code: not `--yes`, not `-v`, not `--help`, and no
/// other command. What a secret or the setup's line would be goes on stdin,
/// never here: a process's arguments can be read by the others on the Mac.
///
/// Its description is its `label`, so no digest and no path is ever printed.
enum CLICommand: Sendable, Equatable, CustomStringConvertible, CustomDebugStringConvertible, CustomReflectable {
    case version
    case instances
    case world(String)
    /// What an install can be given, and a name that is free.
    case offer(CLIProvider)
    /// What farcast says of the values the operator chose.
    case check(CLIInstallInputs)
    /// Makes this Mac's keys for a new instance and prints its setup.
    case setup(CLIInstallInputs)
    /// The setup of a pending install again. It makes nothing.
    case show(String)
    /// Verifies a pending install's setup: with the line on stdin, or again
    /// with what farcast kept of the line it took.
    case verify(String, lineOnInput: Bool)
    case plan(CLIPlanned)
    case confirm(CLIPlanned, digest: String)
    /// A copy of an instance's storage keys, its passphrase on stdin.
    case exportKeys(String, path: String)

    func arguments(configDirectory: String) -> [String] {
        ["--config", configDirectory, "-o", "json"] + (saysProgress ? ["--events"] : []) + words
    }

    private var words: [String] {
        switch self {
        case .version: ["version"]
        case .instances: ["instances"]
        case .world(let instance): ["world", "--", instance]
        case .offer(let provider): ["install", "--check", "--provider", provider.id]
        case .check(let inputs): ["install", "--check"] + inputs.words
        case .setup(let inputs): ["install", "--setup-only"] + inputs.words
        case .show(let name): ["install", "--setup-only", "--name", name]
        case .verify(let name, let lineOnInput):
            ["install", "--verify-only", "--name", name] + (lineOnInput ? ["--coordinates", "-"] : [])
        case .plan(let planned): planned.words(answer: ["--plan"])
        case .confirm(let planned, let digest): planned.words(answer: ["--confirm", digest])
        case .exportKeys(let instance, let path):
            ["storage", "key", "export", "--out", path, "--passphrase-file", "-", "--", instance]
        }
    }

    /// Its line's name in argv.json.
    var key: String {
        switch self {
        case .version: "version"
        case .instances: "instances"
        case .world: "world"
        case .offer: "install_check"
        case .check(let inputs): "install_check_" + inputs.projectKey
        case .setup(let inputs): "install_setup_" + inputs.projectKey
        case .show: "install_show"
        case .verify(_, let lineOnInput): lineOnInput ? "install_verify" : "install_verify_again"
        case .plan(let planned): planned.key(answer: "plan")
        case .confirm(let planned, _): planned.key(answer: "confirm")
        case .exportKeys: "storage_key_export"
        }
    }

    /// What it does, which decides how it may be stopped (`RunRules`).
    var kind: RunKind {
        switch self {
        case .version, .instances, .world, .offer, .check, .show: .read
        case .setup, .verify, .plan: .step
        case .exportKeys: .copy
        case .confirm: .confirm
        }
    }

    /// Whether it reads stdin, and so must be given an input. Every other
    /// line has `/dev/null` there, which farcast takes for a terminal where
    /// it is asked to read an answer.
    var readsInput: Bool {
        switch self {
        case .verify(_, let lineOnInput): lineOnInput
        case .exportKeys: true
        case .version, .instances, .world, .offer, .check, .setup, .show, .plan, .confirm: false
        }
    }

    /// Whether farcast tells its progress on stderr (`--events`). For a
    /// confirm that is also what keeps farcast going once the app is gone.
    private var saysProgress: Bool {
        switch self {
        case .verify, .confirm: true
        case .version, .instances, .world, .offer, .check, .setup, .show, .plan, .exportKeys: false
        }
    }

    /// For messages, with no value in it but the instance `world` is of:
    /// "version", "instances", "world <name>", "install --check".
    var label: String {
        switch self {
        case .version: "version"
        case .instances: "instances"
        case .world(let instance): "world \(instance)"
        case .offer, .check: "install --check"
        case .setup, .show: "install --setup-only"
        case .verify: "install --verify-only"
        case .plan(let planned): "\(planned.label) --plan"
        case .confirm(let planned, _): "\(planned.label) --confirm"
        case .exportKeys: "storage key export"
        }
    }

    var description: String { "farcast \(label)" }
    var debugDescription: String { description }
    var customMirror: Mirror { Mirror(self, children: []) }

    /// An amount as `--cost-limit` is given it, "110.50": digits, a point
    /// and two more. farcast's own reading of the flag takes `1e3` and `NaN`
    /// too, which this never makes.
    static func amount(cents: Int) -> String {
        let (whole, part) = cents.magnitude.quotientAndRemainder(dividingBy: 100)
        return "\(cents < 0 ? "-" : "")\(whole).\(part < 10 ? "0" : "")\(part)"
    }
}

/// A cloud by farcast's own word for it. A cloud farcast has no adapter for
/// has none, so no command can be made for it.
struct CLIProvider: Sendable, Equatable {
    let id: String

    init?(_ cloud: CloudProvider) {
        guard let id = cloud.farcastID else { return nil }
        self.id = id
    }
}

/// What a check and a new setup are given.
struct CLIInstallInputs: Sendable, Equatable {
    private let provider: CLIProvider
    let inputs: InstallInputs

    init?(_ inputs: InstallInputs) {
        guard let provider = CLIProvider(inputs.cloud) else { return nil }
        self.provider = provider
        self.inputs = inputs
    }

    fileprivate var words: [String] {
        let project = switch inputs.project {
        case .new: ["--new-project"]
        case .existing(let id): ["--project", id]
        }
        return ["--provider", provider.id, "--name", inputs.name] + project
            + ["--region", inputs.region, "--cost-limit", CLICommand.amount(cents: inputs.costLimitCents)]
    }

    fileprivate var projectKey: String {
        switch inputs.project {
        case .new: "new_project"
        case .existing: "project"
        }
    }
}

/// What is planned and then confirmed, by the instance's or the pending
/// install's name. A plan and its confirm are made from the same value, so
/// they cannot differ in anything but the answer.
enum CLIPlanned: Sendable, Equatable {
    case install(String)
    case abandon(String)
    case release(String, deletesData: Bool)

    fileprivate func words(answer: [String]) -> [String] {
        switch self {
        case .install(let name): ["install", "--name", name] + answer
        case .abandon(let name): ["install", "--abandon", "--name", name] + answer
        case .release(let instance, let deletesData):
            ["release"] + answer + (deletesData ? ["--delete-data"] : []) + ["--", instance]
        }
    }

    fileprivate func key(answer: String) -> String {
        switch self {
        case .install: "install_\(answer)"
        case .abandon: "abandon_\(answer)"
        case .release(_, let deletesData): "release_\(answer)" + (deletesData ? "_delete_data" : "")
        }
    }

    fileprivate var label: String {
        switch self {
        case .install: "install"
        case .abandon: "install --abandon"
        case .release: "release"
        }
    }
}
