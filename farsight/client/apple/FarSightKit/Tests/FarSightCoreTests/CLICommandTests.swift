import Testing
@testable import FarSightCore

/// The app's fixed lines (ADR 0021 decision 9, Verification 5): what it can
/// run is `testdata/app/argv.json`, no more and no less, and each line's kind
/// is what decides how it may be stopped.
struct CLICommandTests {
    static let digest = "sha256:" + String(repeating: "0a", count: 32)

    static func inputs(_ project: InstallProject) throws -> CLIInstallInputs {
        try #require(CLIInstallInputs(InstallInputs(
            cloud: .google, name: "atlas", project: project, region: "europe-west1", costLimitCents: 11050
        )))
    }

    /// Every line, with the kind the design gives it (§6). Two read stdin.
    static func lines() throws -> [(command: CLICommand, key: String, kind: RunKind)] {
        let google = try #require(CLIProvider(.google))
        let new = try inputs(.new)
        let existing = try inputs(.existing("proj-atlas"))
        return [
            (.version, "version", .read),
            (.instances, "instances", .read),
            (.world("atlas"), "world", .read),
            (.offer(google), "install_check", .read),
            (.check(existing), "install_check_project", .read),
            (.check(new), "install_check_new_project", .read),
            (.setup(existing), "install_setup_project", .step),
            (.setup(new), "install_setup_new_project", .step),
            (.show("atlas"), "install_show", .read),
            (.verify("atlas", lineOnInput: true), "install_verify", .step),
            (.verify("atlas", lineOnInput: false), "install_verify_again", .step),
            (.plan(.install("atlas")), "install_plan", .step),
            (.confirm(.install("atlas"), digest: digest), "install_confirm", .confirm),
            (.plan(.abandon("atlas")), "abandon_plan", .step),
            (.confirm(.abandon("atlas"), digest: digest), "abandon_confirm", .confirm),
            (.plan(.release("atlas", deletesData: false)), "release_plan", .step),
            (.confirm(.release("atlas", deletesData: false), digest: digest), "release_confirm", .confirm),
            (.plan(.release("atlas", deletesData: true)), "release_plan_delete_data", .step),
            (.confirm(.release("atlas", deletesData: true), digest: digest), "release_confirm_delete_data", .confirm),
            (.exportKeys("atlas", path: "/Users/o/keys of atlas"), "storage_key_export", .copy),
        ]
    }

    @Test("each command is exactly its line, and every line has its command")
    func argv() throws {
        let values = [
            "name": "atlas", "project": "proj-atlas", "region": "europe-west1", "cost_limit": "110.50",
            "digest": Self.digest, "path": "/Users/o/keys of atlas",
        ]
        let lines = try Self.lines()
        for line in lines {
            #expect(line.command.key == line.key)
            let argv = try Vectors.argv(line.key, config: "/c d", instance: "atlas", values)
            #expect(line.command.arguments(configDirectory: "/c d") == argv, "\(line.key)")
        }
        #expect(lines.map(\.key).sorted() == (try Vectors.argv()).keys.sorted())
    }

    @Test("what a line does decides how it may be stopped")
    func kinds() throws {
        for line in try Self.lines() {
            #expect(line.command.kind == line.kind, "\(line.key)")
        }
    }

    @Test("the lines that read stdin are those with a - for a value")
    func input() throws {
        let argv = try Vectors.argv()
        for line in try Self.lines() {
            #expect(line.command.readsInput == argv[line.key]?.contains("-"), "\(line.key)")
        }
        #expect(try Self.lines().filter(\.command.readsInput).map(\.key) == ["install_verify", "storage_key_export"])
    }

    @Test("a value that looks like a flag stays a value")
    func values() throws {
        #expect(CLICommand.world("--yes").arguments(configDirectory: "/c").suffix(2) == ["--", "--yes"])
        for deletesData in [false, true] {
            let release = CLICommand.confirm(.release("--yes", deletesData: deletesData), digest: Self.digest)
            #expect(release.arguments(configDirectory: "/c").suffix(2) == ["--", "--yes"])
        }
        #expect(CLICommand.show("--yes").arguments(configDirectory: "/c").suffix(2) == ["--name", "--yes"])
    }

    @Test("no command is made for a cloud farcast has no adapter for")
    func clouds() {
        for cloud in CloudProvider.allCases {
            let inputs = InstallInputs(cloud: cloud, name: "atlas", project: .new, region: "r", costLimitCents: 1)
            #expect((CLIProvider(cloud) != nil) == cloud.isReady, "\(cloud)")
            #expect((CLIInstallInputs(inputs) != nil) == cloud.isReady, "\(cloud)")
        }
    }

    @Test("an amount is digits, a point and two more", arguments: [
        (0, "0.00"), (5, "0.05"), (50, "0.50"), (99, "0.99"), (100, "1.00"), (7738, "77.38"), (11050, "110.50"),
        (100_000_000, "1000000.00"), (-5, "-0.05"), (-11050, "-110.50"),
        (Int.max, "92233720368547758.07"), (Int.min, "-92233720368547758.08"),
    ])
    func amounts(cents: Int, words: String) {
        #expect(CLICommand.amount(cents: cents) == words)
    }

    @Test("a command's label holds no value but the name world is of")
    func labels() throws {
        for line in try Self.lines() where line.key != "world" {
            for value in ["atlas", "europe", "110", "sha256", "/Users"] {
                #expect(!line.command.label.contains(value), "\(line.command.label)")
            }
        }
        #expect(CLICommand.world("atlas").label == "world atlas")
    }
}
