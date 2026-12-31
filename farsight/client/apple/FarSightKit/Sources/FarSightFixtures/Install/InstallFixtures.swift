import CryptoKit
import Foundation
import FarSightCore

/// What the install wizard's prototype is played against, in place of
/// farcast (docs/design/install-wizard-design.md §11, W1): the documents §5
/// proposes, every value in them made up and looking it. Nothing here comes
/// from farcast, a provider or this Mac, and nothing here can change one:
/// the setup it shows is comments alone.
public enum InstallFixtures {
    // MARK: - The offer

    /// The prices farcast's figures are for.
    public static let pricing = PricingBasis(region: "us-central1", asOf: "2026-06")

    /// farcast's own five lines (cli/floor.go). The cluster is modelled, and
    /// TechnoCore cannot meter it.
    public static let floor: InstallFloor = {
        let total = clusterCents + tunnelAddressCents + tunnelCents + keyHolderCents + kernelCents
        return InstallFloor(
            lines: [
                InstallFloor.Line(name: "cluster", monthCents: clusterCents, metered: false),
                InstallFloor.Line(name: "carrier", monthCents: tunnelAddressCents, metered: true),
                InstallFloor.Line(name: "fatline", monthCents: tunnelCents, metered: true),
                InstallFloor.Line(name: "keyholder", monthCents: keyHolderCents, metered: true),
                InstallFloor.Line(name: "technocore", monthCents: kernelCents, metered: true),
            ],
            totalCents: total,
            meteredCents: total - clusterCents,
            pricing: pricing
        )
    }()

    /// The cluster; the load balancer; FatLine and its Shrike monitor;
    /// TechnoCore; DataSphere's key holder.
    static let clusterCents = 3700
    static let tunnelAddressCents = 1825
    static let tunnelCents = 1109
    static let kernelCents = 369
    static let keyHolderCents = 739

    public static func offer(name: String = suggestedNames[0]) -> InstallOffer {
        InstallOffer(catalogue: catalogue, floor: floor, costChoicesCents: [10_000, 20_000, 40_000], suggestedName: name, ability: .carried)
    }

    /// Two plain words each, as farcast is to draw them (§5.2), here in a
    /// fixed order.
    public static let suggestedNames = [
        "quiet-harbor", "amber-meadow", "early-lantern", "silver-birch", "mossy-bridge", "bright-heron",
        "calm-orchard", "paper-kite", "maple-ferry", "gentle-comet", "cedar-cove", "sunny-ladder",
    ]

    // MARK: - The setup

    /// A form filled in, for a screen shown on its own.
    public static let inputs = InstallInputs(cloud: .google, name: suggestedNames[0], project: .new, region: "europe-west4", costLimitCents: 20_000)

    /// The setup for one install. `number` sets its IDs apart from another
    /// install's, which farcast does by drawing them at random.
    public static func setup(for inputs: InstallInputs = inputs, number: Int = 1) -> SetupDocument {
        let project: String, origin: ProjectOrigin
        switch inputs.project {
        case .new: (project, origin) = (madeUp("exampleproject", number, length: 24), .setup)
        case .existing(let id): (project, origin) = (id, .given)
        }
        let expect = SetupLines.SetupLine(
            project: project,
            pool: madeUp("examplepool", number, length: 32),
            readerProvider: madeUp("examplereaderprovider", number, length: 32),
            writerProvider: madeUp("examplewriterprovider", number, length: 32),
            readerAccount: madeUp("examplereaderaccount", number, length: 30),
            writerAccount: madeUp("examplewriteraccount", number, length: 30),
            nodeAccount: madeUp("examplenodeaccount", number, length: 30)
        )
        let block = setupBlock(expect, origin)
        return SetupDocument(
            name: inputs.name, project: project, origin: origin, region: inputs.region, costLimitCents: inputs.costLimitCents,
            block: block, blockSHA256: sha256(block),
            readerCertificate: certificate("reader", number), writerCertificate: certificate("writer", number),
            expect: expect
        )
    }

    /// An ID of the shape farcast draws, a lowercase letter and then
    /// lowercase letters and digits, that nobody could take for a drawn one.
    static func madeUp(_ stem: String, _ number: Int, length: Int) -> String {
        let digits = String(number)
        return stem + String(repeating: "0", count: length - stem.count - digits.count) + digits
    }

    /// The setup a project Owner would paste. farcast's own is a script;
    /// this one is comments, so pasted into any shell it does nothing.
    private static func setupBlock(_ ids: SetupLines.SetupLine, _ origin: ProjectOrigin) -> String {
        let made = origin == .setup
        let steps = (made ? ["The new project, made and linked to the billing account you pick."] : []) + [
            "The Google services an instance needs, turned on.",
            "The project's number, read.",
            "The workload identity counts, read.",
            "The pool: \(ids.pool)",
            "The reader's provider: \(ids.readerProvider)",
            "The writer's provider: \(ids.writerProvider)",
            "The writer's account: \(ids.writerAccount)",
            "The reader's account: \(ids.readerAccount)",
            "The nodes' account: \(ids.nodeAccount)",
            "Each account's roles, and who may act as it.",
        ]
        return comments([
            illustration("setup"),
            "",
            "Project: \(ids.project)",
            "It would ask once: \(CloudShellWords.question(origin))",
            "",
        ] + steps.enumerated().map { "\($0.offset + 1). \($0.element)" } + [
            "",
            "Then it would say \"\(CloudShellWords.setupComplete)\" and print the one line to paste back.",
        ])
    }

    /// What removes the setup again, as harmless.
    static func teardown(_ setup: SetupDocument) -> Teardown {
        let block = teardownBlock(setup)
        return .block(text: block.text, sha256: block.sha256)
    }

    static func teardownBlock(_ setup: SetupDocument) -> ReleaseDocument.Block {
        let ids = setup.expect
        let text = comments([
            illustration("teardown"),
            "",
            "Project: \(ids.project)",
            "",
            "1. The roles of the three accounts, taken back.",
            "2. The providers, deleted: \(ids.readerProvider), \(ids.writerProvider)",
            "3. The pool, deleted: \(ids.pool)",
            "4. The accounts, deleted: \(ids.readerAccount), \(ids.writerAccount), \(ids.nodeAccount)",
            "",
            setup.origin == .setup ? "It leaves the project the setup made, with nothing of this setup in it." : "It leaves the project itself as it was.",
            "Then it would say \"\(CloudShellWords.teardownComplete)\"",
        ])
        return ReleaseDocument.Block(text: text, sha256: sha256(text))
    }

    /// What an install that is done says of the instance: every part up, but
    /// the storage as `storage` says.
    public static func result(_ setup: SetupDocument, storage: ResultDocument.Part.State = .up) -> ResultDocument {
        ResultDocument(
            name: setup.name, region: setup.region, status: .running, pricing: setup.region == pricing.region ? nil : pricing,
            parts: ["cluster", "carrier", "fatline", "reader", "technocore", "keyholder"].map { .init(name: $0, state: $0 == "keyholder" ? storage : .up) },
            // One of those set aside for documents: nothing is there.
            address: "203.0.113.10:8443", missing: []
        )
    }

    /// What a release leaves: the setup, which its teardown removes, and
    /// what the provider keeps of its logs, by its own days. One that never
    /// had a cluster has no logs either.
    public static func released(_ setup: SetupDocument, hadCluster: Bool = true, deletedObjects: Int = 0, now: Date) -> ReleaseDocument {
        func day(after days: Double) -> String { now.addingTimeInterval(86_400 * days).formatted(.iso8601.year().month().day()) }
        return ReleaseDocument(
            name: setup.name, project: setup.project, origin: setup.origin, clusterWasNeverAsked: !hadCluster, deletedObjects: deletedObjects,
            logs: hadCluster ? .init(auditUntil: day(after: 400), systemUntil: day(after: 30), metricsUntil: day(after: 730), mayHoldAppOutput: false) : nil,
            teardown: teardownBlock(setup)
        )
    }

    private static func illustration(_ what: String) -> String {
        "An illustration of a \(what), from a prototype. It is comments alone and does nothing."
    }

    private static func comments(_ lines: [String]) -> String {
        lines.map { $0.isEmpty ? "#\n" : "# \($0)\n" }.joined()
    }

    /// A certificate's outline around a sentence: no key, no signature.
    private static func certificate(_ role: String, _ number: Int) -> String {
        let sentence = "An illustration of the \(role)'s certificate, number \(number), from a prototype. It holds no key and no signature, and nothing would take it. "
        var body = Substring(Data((sentence + sentence).utf8).base64EncodedString())
        var lines = ["-----BEGIN CERTIFICATE-----"]
        while !body.isEmpty {
            lines.append(String(body.prefix(64)))
            body = body.dropFirst(64)
        }
        return (lines + ["-----END CERTIFICATE-----", ""]).joined(separator: "\n")
    }

    static func sha256(_ text: String) -> String {
        SHA256.hash(data: Data(text.utf8)).map { byte in
            let hex = String(byte, radix: 16)
            return hex.count == 1 ? "0" + hex : hex
        }.joined()
    }

    // MARK: - What Cloud Shell would print

    /// What a paste may hold when the setup has run, by name: this install's
    /// line, and what goes wrong with it.
    public static func cloudShellLines(_ setup: SetupDocument) -> [(title: String, text: String)] {
        let line = printed(setup.expect)
        let fields = line.split(separator: " ")
        let another = InstallInputs(cloud: .google, name: setup.name, project: .new, region: setup.region, costLimitCents: setup.costLimitCents)
        return [
            ("This install's line", line),
            ("The line, broken by the terminal", wrapped(line, into: 3)),
            ("Another install's line", printed(Self.setup(for: another, number: 9_000_001).expect)),
            ("The line with a field missing", (fields[..<4] + fields[5...]).joined(separator: " ")),
            ("The project's number alone", projectNumber),
        ]
    }

    /// No project has it: a provider's numbers never begin with a zero.
    static let projectNumber = "000000000001"

    /// The line the setup prints, its number filled in.
    static func printed(_ line: SetupLines.SetupLine) -> String {
        [
            SetupLineKind.setup.tag, line.project, projectNumber, line.pool, line.readerProvider, line.writerProvider,
            line.readerAccount, line.writerAccount, line.nodeAccount,
        ].joined(separator: " ")
    }

    /// `line` cut where a window's edge falls, in the middle of an ID.
    private static func wrapped(_ line: String, into pieces: Int) -> String {
        let width = (line.count + pieces - 1) / pieces
        var rest = Substring(line), cut: [Substring] = []
        while !rest.isEmpty {
            cut.append(rest.prefix(width))
            rest = rest.dropFirst(width)
        }
        return cut.joined(separator: "\n")
    }

    // MARK: - The wizard

    /// The wizard at its first screen: with a farcast confirmed in Settings,
    /// or with the finder's list to pick one from.
    public static func flow(farcastConfirmed: Bool, timeZone: String = TimeZone.current.identifier) -> InstallFlow {
        farcastConfirmed
            ? InstallFlow(timeZone: timeZone, farcast: InstallFixtureProbe.farcast)
            : InstallFlow(timeZone: timeZone, farcast: nil, candidates: candidates)
    }

    /// What the finder says of the made-up Mac below.
    public static let candidates = FarcastFinder.candidates(
        home: InstallFixtureProbe.home, probe: InstallFixtureProbe(), bundlePath: "/Applications/FarCast.app"
    )
}

/// A made-up Mac's disk, as the finder asks it: three copies of farcast, one
/// of which Settings' rules take. This Mac's own is never looked at.
public struct InstallFixtureProbe: FileProbe {
    public static let home = "/Users/example"
    /// The copy that may be run.
    public static let farcast = "/usr/local/bin/farcast"

    /// Files that a course puts there, beside what the finder finds.
    private let files: Set<String>

    /// A release put in place and never made executable.
    private static let notExecutable = "\(home)/bin/farcast-darwin-arm64"
    /// A link to a file in a folder anyone on the Mac can write.
    private static let link = "\(home)/.local/bin/farcast"
    private static let linked = "/Users/Shared/farcast/farcast"

    public init(files: Set<String> = []) { self.files = files }

    public func entry(at path: String) -> FileEntry {
        if files.contains(path) { return .file(executable: false, worldWritable: false) }
        return switch path {
        case Self.farcast, Self.link, Self.linked: .file(executable: true, worldWritable: false)
        case Self.notExecutable: .file(executable: false, worldWritable: false)
        case "/usr/local/bin", "\(Self.home)/bin", "\(Self.home)/.local/bin": .directory(worldWritable: false)
        case "\(Self.home)/Documents", "\(Self.home)/Desktop": .directory(worldWritable: false)
        case "/Users/Shared/farcast": .directory(worldWritable: true)
        default: .missing
        }
    }

    public func resolved(_ path: String) -> String? {
        if path == Self.link { return Self.linked }
        return entry(at: path) == .missing ? nil : path
    }
}
