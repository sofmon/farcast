import Foundation

/// What `farcast install`, `install --abandon` and `release` print under
/// `--plan`, into the wizard's model.
///
/// The operator agrees to a plan by its digest, which stands for every fact
/// in it. So this is the strictest of the app's readers: a plan that states
/// something this build has no place for is refused whole, and so is a word
/// that what the operator is told rests on. What is left to farcast's own
/// words, a notice or an object's name, is passed on as it is.
extension CLIDocuments {
    /// The schema of a plan (Go: `plan.Schema`).
    static let planSchema = 1
    /// How a plan is written and what its digest is taken over (Go:
    /// `plan.Protocol`).
    static let planProtocol = "farcast-plan-1"

    /// `farcast install --plan`, `install --abandon --plan` and `release
    /// --plan`, all with `-o json`. Refuses a plan of any other command or
    /// instance, and of the same command with other options: a release that
    /// deletes data is another plan than one that does not.
    ///
    /// A blocked plan is read as one. It says why it cannot be confirmed, and
    /// states no fact.
    public static func plan(
        _ stdout: Data, of command: PlanCommand, for instance: String
    ) throws(ReadFailure) -> CLIStamped<PlanDocument> {
        let wire = try document(WirePlan.self, stdout, "plan", schema: planSchema, kind: "plan"), bound = wire.bound
        guard bound.protocol == planProtocol else {
            throw refusal("farcast's plan is of the protocol '\(bound.protocol)', and this FarCast knows \(planProtocol)")
        }
        if let odd = wire.odd { throw refusal(of: odd) }
        let asked = words(command)
        guard bound.command == asked.command, bound.stage.isEmpty, bound.options ?? [] == asked.options else {
            throw refusal("farcast's plan is of another command, or of this one with other options, so it does not answer what was asked")
        }
        try hold(bound.instance, to: instance)
        guard isDigest(wire.digest) else { throw refusal("farcast's plan has no digest it could be confirmed by") }

        var facts: [PlanFact] = []
        for wire in bound.facts ?? [] {
            let fact = try fact(wire, of: command)
            try hold(fact, to: command)
            facts.append(fact)
        }
        let blocks = (bound.blocked ?? []).map { InstallFailure(kind: installFailureKind(kind($0.kind)), message: $0.message) }
        guard facts.isEmpty || blocks.isEmpty else { throw refusal("farcast's plan is blocked, and says what it would do all the same") }
        guard !facts.isEmpty || !blocks.isEmpty else { throw refusal("farcast's plan says neither what it would do nor why it cannot") }
        if blocks.isEmpty { try whole(facts, of: command) }

        return CLIStamped(stamp: CLIStamp(bound.farcast), document: PlanDocument(
            command: command, instance: bound.instance, digest: wire.digest,
            project: bound.target.project, region: bound.target.region, cluster: bound.target.cluster,
            facts: facts, blocks: blocks
        ))
    }

    /// The command and its options, as a plan of it names them.
    private static func words(_ command: PlanCommand) -> (command: String, options: [WirePlanBound.Option]) {
        switch command {
        case .install: ("install", [.init(flag: "abandon", value: "false")])
        case .abandon: ("install", [.init(flag: "abandon", value: "true")])
        case .release(let deletesData): ("release", [.init(flag: "delete-data", value: deletesData ? "true" : "false")])
        }
    }

    /// "sha256:" and 64 lowercase hex digits, which `--confirm` takes and
    /// nothing else.
    private static func isDigest(_ text: String) -> Bool {
        guard text.hasPrefix("sha256:") else { return false }
        let hex = text.utf8.dropFirst(7)
        return hex.count == 64 && hex.allSatisfy { (UInt8(ascii: "0")...UInt8(ascii: "9")).contains($0) || (UInt8(ascii: "a")...UInt8(ascii: "f")).contains($0) }
    }

    /// What a plan of `command` must state, and must state once: the screen
    /// that asks for the yes shows the first of each, so with none it would
    /// ask without a price or without what is erased, and a second one would
    /// be agreed to unseen.
    private static func whole(_ facts: [PlanFact], of command: PlanCommand) throws(ReadFailure) {
        var costs = 0, teardowns = 0, erases = 0, stored = 0
        for fact in facts {
            switch fact {
            case .cost: costs += 1
            case .teardown: teardowns += 1
            case .erases: erases += 1
            case .storedData: stored += 1
            default: break
            }
        }
        func hold(_ count: Int, _ least: Int, _ what: String) throws(ReadFailure) {
            guard count >= least else { throw refusal("farcast's plan does not say \(what)") }
            guard count <= 1 else { throw refusal("farcast's plan says twice \(what)") }
        }
        try hold(costs, command == .install ? 1 : 0, "what it costs")
        try hold(teardowns, command == .install ? 0 : 1, "what removes the setup")
        try hold(erases, command == .install ? 0 : 1, "what it erases from this Mac")
        // A release that has nothing left in the cloud does not say it.
        try hold(stored, 0, "what the storage holds")
        // farcast blocks a release that finds data, but the one that deletes it.
        guard command == .release(deletesData: true) || !facts.contains(where: { if case .storedData(_, .holdsData) = $0 { true } else { false } }) else {
            throw refusal("farcast's plan is of a release that keeps the data, and its storage holds some")
        }
    }

    /// One yes covers all that a plan states, so one that states what its
    /// command never does is refused: an install that deletes a cluster, or a
    /// removal that makes one. This is every fact's command, by farcast's word
    /// for the fact, or for the call at the provider.
    private static func hold(_ fact: PlanFact, to command: PlanCommand) throws(ReadFailure) {
        let installs = command == .install, releases = command.isRelease
        let (word, isOwn): (String, Bool) = switch fact {
        case .cost: ("cost", installs)
        case .setup: ("setup", installs)
        case .cloud(_, let action, _): (action, action.hasPrefix("delete_") ? releases : installs)
        case .region: ("region", installs)
        // An abandon opens no writer.
        case .identityRoute: ("identity_route", installs || releases)
        case .image: ("image", installs)
        case .mint: ("mint", installs)
        case .write: ("write", installs)
        case .readerMayRead: ("reader", installs)
        case .readerGrant: ("reader_grant", installs)
        case .grant: ("grant", installs)
        case .kernelSettings: ("kernel_settings", installs)
        case .costLimit: ("cost_limit", installs)
        case .pin: ("pin", installs)
        case .restart: ("restart", installs)
        case .unseal: ("unseal", installs)
        case .storedData: ("stored_data", releases)
        case .keepers: ("keepers", releases)
        case .teardown: ("teardown", !installs)
        case .erases: ("erase", !installs)
        case .notice: ("notice", true)
        }
        guard isOwn else { throw refusal("farcast's plan states '\(word)', which is no part of what was asked. Nobody can agree to it here") }
    }

    // MARK: - One fact

    private static func fact(_ wire: WirePlanFact, of command: PlanCommand) throws(ReadFailure) -> PlanFact {
        switch wire {
        case .cost(let cost): .cost(try costFact(cost))
        case .setup(let setup):
            .setup(blockSHA256: setup.sha256, origin: try known(projectOrigin(setup.projectOrigin), setup.projectOrigin, "a project of the origin"))
        case .cloud(let cloud): try cloudFact(cloud)
        case .region(let region): .region(id: region.region, inCatalogue: region.inCatalogue)
        case .identityRoute(let route): .identityRoute(try writerRoute(route.writer))
        case .image(let image):
            .image(ImageFact(
                component: image.component, action: try known(ImageFact.Action(rawValue: image.action), image.action, "an image to"),
                target: image.target, replacesOtherVersion: image.replacesOtherVersion
            ))
        case .mint(let mint): .mint(mint.what)
        case .write(let write): try writeFact(write)
        case .reader(let reader): try readerFact(reader)
        case .readerGrant(let grant):
            .readerGrant(ReaderGrantFact(resource: grant.resource, target: grant.target, member: grant.member, roles: grant.roles ?? []))
        case .grant(let grant):
            .grant(GrantFact(
                name: grant.name, target: grant.target, serviceAccount: grant.serviceAccount, principal: grant.principal,
                roles: grant.roles ?? [], state: try known(GrantFact.State(rawValue: grant.state), grant.state, "a grant that is"),
                sharedPrincipal: grant.sharedPrincipal,
                shared: try known(GrantFact.State(rawValue: grant.shared), grant.shared, "a shared grant that is"), applies: grant.apply
            ))
        case .kernelSettings(let settings):
            .kernelSettings(KernelSettingsFact(
                adapts: settings.adapt, adaptCooldownSeconds: settings.adaptCooldownSeconds, intervalSeconds: settings.intervalSeconds,
                namespaces: settings.namespaces ?? [], reader: settings.reader, readerBindingsCreated: settings.readerBindingsCreated ?? []
            ))
        case .costLimit(let limit): .costLimit(try costLimitFact(limit))
        case .pin(let pin):
            .pin(PinFact(require: pin.require ?? [], retired: pin.retired ?? [], lowering: pin.lowering ?? [], repairing: pin.repairing))
        case .restart(let restart): .restart(component: restart.component, because: restart.because)
        case .unseal(let unseal):
            .unseal(component: unseal.component, replicas: unseal.replicas, applications: unseal.applications ?? [])
        case .storedData(let stored): .storedData(bucket: stored.bucket, try storedData(stored))
        case .keepers(let keepers):
            .keepers(
                here: try known(KeeperHere(rawValue: keepers.here), keepers.here, "a keeper on this Mac to"),
                elsewhere: (keepers.elsewhere ?? []).map { KeeperDevice(device: $0.device, isRevoked: $0.revoked) }
            )
        case .teardown(let teardown): try teardownFact(teardown, of: command)
        case .erase(let erase): .erases(try erased(erase.items ?? []))
        case .notice(let notice): .notice(notice.text)
        case .odd(let odd): throw refusal(of: odd)
        }
    }

    /// Why a plan of another shape than this build knows is not agreed to here.
    private static func refusal(of odd: WirePlanOdd) -> ReadFailure {
        switch odd {
        case .unknown(let name): refusal("farcast's plan states something of the type '\(name)', which this FarCast does not know. Nobody can agree to it here")
        case .missing(let name): refusal("farcast's plan leaves out '\(name)', which this FarCast reads. Nobody can agree to it here")
        }
    }

    /// `value`, or a refusal that quotes the word it was to be read from.
    /// The raw values of the plan's enums are Go's constants
    /// (CLIPlanDocumentTests holds them to it).
    private static func known<Value>(_ value: Value?, _ word: String, _ what: String) throws(ReadFailure) -> Value {
        guard let value else { throw refusal("farcast's plan has \(what) '\(word)', which this FarCast does not know") }
        return value
    }

    /// farcast's lines add up to both of its sums. The operator reads the
    /// lines and agrees to the sum, so a plan whose lines come to something
    /// else is refused. That is a check, and no figure shown is the app's.
    private static func costFact(_ wire: WirePlanFact.Cost) throws(ReadFailure) -> CostFact {
        try holdMonthlyDollars(wire.currency, wire.period)
        guard (wire.oneOff ?? []).isEmpty else {
            throw refusal("farcast's plan has a cost that is paid once, which this FarCast could not show")
        }
        var standing: [CostFact.Standing] = []
        for line in wire.standing ?? [] {
            let month = try cents(line.monthCents, "a line of the plan's cost")
            // The words are "at most", so the most is never less.
            let most: Int? = if let most = line.maxMonthCents { try cents(most, "the most a line of the plan's cost can be", from: month) } else { nil }
            standing.append(CostFact.Standing(what: line.what, monthCents: month, maxMonthCents: most, name: line.name.isEmpty ? nil : line.name))
        }
        let sum = try cents(wire.standingMonthCents, "the plan's cost")
        let most: Int? = if let most = wire.standingMaxMonthCents { try cents(most, "the most the plan can cost") } else { nil }
        guard standing.reduce(0, { $0 + $1.monthCents }) == sum else {
            throw refusal("the lines of the plan's cost do not add up to its sum")
        }
        let lines = standing.contains { $0.maxMonthCents != nil } ? standing.reduce(0) { $0 + ($1.maxMonthCents ?? $1.monthCents) } : nil
        guard lines == most else {
            throw refusal("the lines of the most that the plan can cost do not add up to its sum")
        }
        return CostFact(
            limitCents: try cents(wire.limitCents, "the cost limit", from: 1), standing: standing, standingCents: sum, standingMaxCents: most,
            floorCents: try cents(wire.floorMonthCents, "the floor"), belowFloor: wire.belowFloor, pricing: pricing(wire.pricing)
        )
    }

    private static func costLimitFact(_ wire: WirePlanFact.CostLimit) throws(ReadFailure) -> CostLimitFact {
        try holdMonthlyDollars(wire.currency, wire.period)
        return CostLimitFact(
            kernel: try known(CostLimitFact.Kernel(rawValue: wire.kernel), wire.kernel, "a limit in the cluster that is"),
            oldAmount: wire.oldAmount, newAmount: wire.newAmount, recordedAmount: wire.recordedAmount,
            counted: try known(CostLimitFact.Counted(rawValue: wire.counted), wire.counted, "spending that is"),
            lookedAt: wire.lookedAt, level: wire.level, appsLevel: wire.appsLevel, closesPublic: wire.closesPublic,
            publicStaysClosed: wire.publicStaysClosed, stopsApplications: wire.stopsApplications
        )
    }

    /// Every amount the app shows is so many dollars a month.
    private static func holdMonthlyDollars(_ said: String, _ period: String) throws(ReadFailure) {
        guard said == currency else { throw notInDollars(said) }
        guard period == "monthly" else { throw refusal("farcast's figures are '\(period)', and this FarCast writes them by the month") }
    }

    /// Strict: the app works out from these calls what nobody can read again
    /// (`PlanDocument.losses`), so one it does not know could take something
    /// away unsaid.
    private static func cloudFact(_ wire: WirePlanFact.Cloud) throws(ReadFailure) -> PlanFact {
        switch (wire.service, wire.action) {
        case ("container", "create_cluster"), ("container", "adopt_cluster"), ("container", "delete_cluster"),
             ("artifactregistry", "create_repository"), ("artifactregistry", "set_pull_grant"), ("artifactregistry", "push_image"),
             ("artifactregistry", "set_reader_repository_grant"), ("artifactregistry", "delete_repository"),
             ("storage", "create_bucket"), ("storage", "set_bucket_grant"), ("storage", "set_reader_bucket_grant"),
             ("storage", "delete_bucket"):
            return .cloud(service: wire.service, action: wire.action, target: wire.target)
        default:
            throw refusal("farcast's plan has a call '\(wire.action)' to '\(wire.service)', which this FarCast does not know")
        }
    }

    /// What lets this Mac write in the cloud. A route this build does not
    /// know is one the operator could not be told of.
    private static func writerRoute(_ wire: String) throws(ReadFailure) -> IdentityRoute {
        let route = identityRoute(wire)
        return try known(route == .unknown ? nil : route, wire, "the route")
    }

    /// Strict: each of these leaves an object there. farcast's one other
    /// method takes one away, and none of these commands uses it.
    private static func writeFact(_ wire: WirePlanFact.Write) throws(ReadFailure) -> PlanFact {
        .write(
            kind: wire.kind, namespace: wire.namespace, name: wire.name,
            method: try known(WriteMethod(rawValue: wire.method), wire.method, "a write of the kind")
        )
    }

    /// What the reader may see in what FarCast runs and meters, which is the
    /// one scope farcast gives it. What it may get by name alone says what it
    /// is, before the name.
    private static func readerFact(_ wire: WirePlanFact.Reader) throws(ReadFailure) -> PlanFact {
        guard wire.scope == "metered" else {
            throw refusal("farcast's plan has a reader of the scope '\(wire.scope)', which this FarCast does not know")
        }
        return .readerMayRead(
            (wire.resources ?? []) + (wire.configMaps ?? []).map { "configmap/\($0)" } + (wire.serviceAccounts ?? []).map { "serviceaccount/\($0)" }
        )
    }

    /// Strict on the state and on the reason: a storage that nobody counted
    /// must never read as an empty one.
    private static func storedData(_ wire: WirePlanFact.StoredData) throws(ReadFailure) -> StoredData {
        switch wire.state {
        case "none": return .noBucket
        case "empty": return .empty
        case "holds_data": return .holdsData
        case "gone": return .gone
        case "not_counted": return .notCounted(try known(StoredData.Uncounted(rawValue: wire.reason), wire.reason, "storage that was not counted, for"))
        default: throw refusal("farcast's plan has storage that is '\(wire.state)', which this FarCast does not know")
        }
    }

    /// Strict: an item left out would be erased unsaid. A removal always
    /// erases something, the entry or the record at the least.
    private static func erased(_ items: [String]) throws(ReadFailure) -> [EraseItem] {
        guard !items.isEmpty else { throw refusal("farcast's plan does not say what it erases from this Mac") }
        var erased: [EraseItem] = []
        for item in items { erased.append(try known(EraseItem(rawValue: item), item, "to erase")) }
        return erased
    }

    /// An abandon's plan holds the block whole. A release's holds its hash
    /// alone: pasted before the deletes, the block removes the account that
    /// makes them, so a release's plan that shows it is refused. Each says why,
    /// where there is none, in words of its own.
    private static func teardownFact(_ wire: WirePlanFact.Teardown, of command: PlanCommand) throws(ReadFailure) -> PlanFact {
        let teardown: Teardown
        switch (wire.none, hash: !wire.sha256.isEmpty, block: !wire.block.isEmpty) {
        case ("", hash: true, block: true) where command == .abandon: teardown = .block(text: wire.block, sha256: wire.sha256)
        case ("", hash: true, block: false) where command.isRelease: teardown = .hashOnly(sha256: wire.sha256)
        case ("never_shown", hash: false, block: false) where !command.isRelease: teardown = .neverShown(reason: neverShownReason)
        case ("ids_gone", hash: false, block: false) where !command.isRelease: teardown = .idsGone(reason: idsGoneReason)
        case ("not_recorded", hash: false, block: false) where command.isRelease: teardown = .notRecorded
        case (let word, hash: false, block: false) where !["", "never_shown", "ids_gone", "not_recorded"].contains(word):
            throw refusal("farcast's plan has no teardown, for '\(word)', which this FarCast does not know")
        default: throw refusal("farcast's plan has a teardown this FarCast could not show")
        }
        // "" where farcast knows nothing of the setup any more.
        let origin: ProjectOrigin? = if wire.projectOrigin.isEmpty { nil } else {
            try known(projectOrigin(wire.projectOrigin), wire.projectOrigin, "a project of the origin")
        }
        return .teardown(teardown, isPartial: wire.partial, origin: origin)
    }

    // MARK: - The copy of the storage keys

    /// `farcast storage key export -o json`, of a run that exited 0: where
    /// the copy of the storage keys is. farcast says so only once the disk
    /// has it whole. Refuses one about any other instance, or that says
    /// anything else of it.
    public static func keyCopy(_ stdout: Data, of instance: String) throws(ReadFailure) -> CLIStamped<String> {
        let wire = try document(WireKeyCopy.self, stdout, "key copy", schema: 1, kind: "storage_key_export")
        try hold(wire.instance, to: instance)
        guard wire.status == "exported", !wire.path.isEmpty else { throw refusal("farcast's key copy does not say that it is one") }
        return CLIStamped(stamp: CLIStamp(wire.farcast), document: wire.path)
    }
}

/// `keyExportResult` in farsight/cli/internal/cli/storagekey.go, by the rules
/// of WireDocuments.swift.
struct WireKeyCopy: Decodable {
    let farcast: WireStamp
    let instance: String
    let path: String
    let status: String
}
