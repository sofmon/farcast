import Foundation

/// A document with the CLI that wrote it, which whoever ran it holds to this
/// app's own commit, as the reader does a world's.
public struct CLIStamped<Document: Sendable & Equatable>: Sendable, Equatable {
    public var stamp: CLIStamp
    public var document: Document
}

/// `farcast install`'s five documents, into the wizard's model. They share
/// one schema and are told apart by their kind. `CLIOperator` runs the
/// commands that print them (docs/design/install-wizard-design.md §11, W10).
///
/// A word is refused, not read as unknown, where what the operator is shown
/// or let do rests on it, and each table says what rests there. The words
/// nothing here rests on are not decoded at all (WireInstallDocuments.swift).
extension CLIDocuments {
    /// The schema of `install`'s documents (Go: `installSchema`). Until
    /// 2026-12-23 farcast wrote them with none.
    static let installSchema = 2

    /// `farcast install --check -o json`, alone: what the form opens on.
    public static func offer(_ stdout: Data) throws(ReadFailure) -> CLIStamped<InstallOffer> {
        let wire = try installCheck(stdout)
        var choices: [Int] = []
        for choice in wire.costChoices ?? [] {
            choices.append(try cents(choice, "a limit to choose", from: 1))
        }
        return CLIStamped(stamp: CLIStamp(wire.farcast), document: InstallOffer(
            catalogue: try catalogue(wire.catalogue), floor: try floor(wire.floor),
            costChoicesCents: choices, suggestedName: wire.suggestedName,
            ability: ability(wire.ownParts?.verdict ?? "")
        ))
    }

    /// The same with `inputs`: farcast's verdict on each. One that was asked
    /// about and has no verdict fails the read, since a form with nothing
    /// against it goes on.
    public static func check(_ stdout: Data, of inputs: InstallInputs) throws(ReadFailure) -> CLIStamped<InstallCheck> {
        let wire = try installCheck(stdout)
        guard let check = wire.check, let name = check.name, let project = check.project,
              let region = check.region, let limit = check.costLimit
        else {
            throw refusal("farcast's check says nothing of something it was asked about")
        }
        guard let nameState = nameState(name.verdict, name.state) else {
            let word = name.verdict == "ok" ? name.state ?? "" : name.verdict
            throw refusal("farcast's check of the name says '\(word)', which this FarCast does not know")
        }
        guard let limitState = limitState(limit.verdict) else {
            throw refusal("farcast's check of the cost limit says '\(limit.verdict)', which this FarCast does not know")
        }
        return CLIStamped(stamp: CLIStamp(wire.farcast), document: InstallCheck(
            name: nameState, project: try projectState(project.verdict, for: inputs.project), limit: limitState,
            projectInUse: project.inUse, belowFloor: limit.belowFloor, pricedElsewhere: region.pricedElsewhere
        ))
    }

    /// `farcast install --setup-only -o json`, and its re-show. Refuses a
    /// setup of any other install, one on another route, which has no
    /// certificates of this Mac's, and one whose line back could never be
    /// told from another install's.
    public static func setup(_ stdout: Data, for name: String) throws(ReadFailure) -> CLIStamped<SetupDocument> {
        let wire = try installDocument(WireInstallSetup.self, stdout, "setup", kind: "install_setup")
        try hold(wire.name, to: name)
        guard identityRoute(wire.route) == .certificate else {
            throw refusal("farcast's setup is on the route '\(wire.route)', which this FarCast does not install on")
        }
        guard let origin = projectOrigin(wire.projectOrigin) else {
            throw refusal("farcast's setup has a project of the origin '\(wire.projectOrigin)', which this FarCast does not know")
        }
        let line = setupLine(wire.expect.line)
        guard line.project == wire.project, !line.writerProvider.isEmpty, SetupLines.check(line, number: .never) == nil else {
            throw refusal("farcast's setup names no line this FarCast could check")
        }
        guard wire.costLimit.currency == currency else { throw notInDollars(wire.costLimit.currency) }
        let certificates = try certificates(wire.anchors ?? [])
        return CLIStamped(stamp: CLIStamp(wire.farcast), document: SetupDocument(
            name: wire.name, project: wire.project, origin: origin, region: wire.region,
            costLimitCents: try cents(wire.costLimit.cents, "the cost limit", from: 1),
            block: wire.block, blockSHA256: wire.sha256,
            readerCertificate: certificates.reader, writerCertificate: certificates.writer, expect: line
        ))
    }

    /// `farcast install --verify-only -o json`, of a run that exited 0: that
    /// the setup is verified, whether by this run or an earlier one, and by
    /// which farcast. Refuses one about any other install, or that says
    /// anything else of it: the wizard goes on to what it costs on this.
    public static func verified(_ stdout: Data, of name: String) throws(ReadFailure) -> CLIStamp {
        let wire = try installDocument(WireInstallVerified.self, stdout, "verification", kind: "install_verified")
        try hold(wire.name, to: name)
        guard wire.state == "verified" else {
            throw refusal("farcast's verification says '\(wire.state)', which this FarCast does not know")
        }
        return CLIStamp(wire.farcast)
    }

    /// `farcast install -o json`, once the run is over. Refuses one about any
    /// other instance. It comes after everything was done, so a part or a
    /// state this build does not know is passed on and fails nothing.
    public static func result(_ stdout: Data, of name: String) throws(ReadFailure) -> CLIStamped<ResultDocument> {
        let wire = try installDocument(WireInstallResult.self, stdout, "install", kind: "install_result")
        try hold(wire.name, to: name)
        return CLIStamped(stamp: CLIStamp(wire.farcast), document: ResultDocument(
            name: wire.name, region: wire.region, status: status(wire.status), pricing: wire.pricing.map(pricing),
            parts: (wire.parts ?? []).map { ResultDocument.Part(name: $0.name, state: partState($0.state)) },
            address: wire.address, missing: wire.missing
        ))
    }

    /// `farcast install --abandon -o json`, of a run that exited 0. Refuses
    /// one about any other install. farcast prints it before it removes
    /// anything, so it does not say that all is gone: the listing does.
    public static func abandon(_ stdout: Data, of name: String) throws(ReadFailure) -> CLIStamped<AbandonDocument> {
        let wire = try installDocument(WireInstallAbandon.self, stdout, "abandon", kind: "install_abandon")
        try hold(wire.name, to: name)
        guard wire.abandoned else { throw refusal("farcast's abandon does not say it is one") }
        return CLIStamped(stamp: CLIStamp(wire.farcast), document: AbandonDocument(
            name: wire.name, teardown: try teardown(wire.teardown, none: wire.noTeardown),
            mayLeaveThePool: wire.partial ?? false, mayLeaveAKeyFile: wire.googleMadeKey ?? false
        ))
    }

    /// The CLI's JSON error envelope as the wizard takes it, with the field
    /// of the pasted line it refuses, when stdout is one; else nil. A field
    /// this build does not know is none: the line is refused all the same.
    ///
    /// The envelope may follow a document, on a line of its own: an abandon
    /// that another farcast overtook has printed its teardown by then, and
    /// the envelope says not to paste it. So a run's stdout is read here
    /// before it is read as a document.
    public static func installFailure(_ stdout: Data) -> InstallFailure? {
        guard let error = (envelope(stdout) ?? stdout.split(separator: UInt8(ascii: "\n")).last.flatMap { envelope(Data($0)) })?.error
        else { return nil }
        // An install is given a setup line and no other. The raw values of
        // both enums are Go's codes, which the coordinates vectors hold.
        let line = error.line.flatMap { $0.line == SetupLineKind.setup.rawValue ? $0 : nil }
        return InstallFailure(
            kind: installFailureKind(kind(error.kind ?? "")), message: error.message,
            field: line.flatMap { SetupLineField(rawValue: $0.field) }
        )
    }

    /// Whether a refusal is all there is on stdout, and nothing came before it.
    static func isRefusalAlone(_ stdout: Data) -> Bool { envelope(stdout) != nil }

    private static func envelope(_ data: Data) -> WireEnvelope? {
        try? World.decoder().decode(WireEnvelope.self, from: data)
    }

    // MARK: - Reading an install's document

    private static func installCheck(_ stdout: Data) throws(ReadFailure) -> WireInstallCheck {
        try installDocument(WireInstallCheck.self, stdout, "install check", kind: "install_check")
    }

    private static func installDocument<T: Decodable>(
        _ type: T.Type, _ data: Data, _ what: String, kind: String
    ) throws(ReadFailure) -> T {
        try document(type, data, what, schema: installSchema, kind: kind)
    }

    static func hold(_ answered: String, to asked: String) throws(ReadFailure) {
        guard answered == asked else { throw refusal("asked for \(asked); farcast answered about \(answered)") }
    }

    /// Strict on what the wizard could not go on from, or would go wrong on:
    /// a region given twice, whose dot on the map would be two; a default
    /// that is no open region, which the form may open on.
    private static func catalogue(_ wire: WireCatalogue) throws(ReadFailure) -> RegionCatalogue {
        var regions: [Region] = []
        for entry in wire.regions ?? [] { regions.append(try region(entry)) }
        let catalogue = RegionCatalogue(asOf: wire.asOf, defaultID: wire.defaultID, regions: regions)
        guard Set(regions.map(\.id)).count == regions.count else {
            throw refusal("farcast's catalogue lists a region twice")
        }
        guard catalogue.region(wire.defaultID)?.access == .open else {
            throw refusal("farcast's catalogue has a default region it does not list as open")
        }
        return catalogue
    }

    private static func region(_ wire: WireRegion) throws(ReadFailure) -> Region {
        guard let continent = continent(wire.continent) else {
            throw refusal("farcast lists a region in the continent '\(wire.continent)', which this FarCast does not know")
        }
        guard let access = access(wire.access) else {
            throw refusal("farcast lists a region with the access '\(wire.access)', which this FarCast does not know")
        }
        guard (-90...90).contains(wire.lat), (-180...180).contains(wire.lon) else {
            throw refusal("farcast lists a region at no place on the map")
        }
        return Region(
            id: wire.id, place: wire.place, country: wire.country, continent: continent,
            latitude: wire.lat, longitude: wire.lon, access: access, timeZones: wire.timeZones ?? []
        )
    }

    /// farcast makes its lines add up to its total, and the metered ones to
    /// the metered total, so both are taken as they come and never summed
    /// here.
    private static func floor(_ wire: WireInstallFloor) throws(ReadFailure) -> InstallFloor {
        guard wire.currency == currency else { throw notInDollars(wire.currency) }
        var lines: [InstallFloor.Line] = []
        for line in wire.lines ?? [] {
            lines.append(InstallFloor.Line(name: line.name, monthCents: try cents(line.monthCents, "a line of the floor"), metered: line.metered))
        }
        return InstallFloor(
            lines: lines, totalCents: try cents(wire.totalCents, "the floor"),
            meteredCents: try cents(wire.meteredCents, "the metered floor"), pricing: pricing(wire.pricing)
        )
    }

    static func pricing(_ wire: WirePricing) -> PricingBasis {
        PricingBasis(region: wire.region, asOf: wire.asOf)
    }

    /// The one currency farcast writes, and the one the wizard's words give
    /// every figure in.
    static let currency = "USD"

    static func notInDollars(_ currency: String) -> ReadFailure {
        refusal("farcast's figures are in '\(currency)', and this FarCast writes dollars")
    }

    /// A sum of money the wizard can state. What an install costs is agreed
    /// to on these, so one out of range fails the read, where the map leaves
    /// out one figure.
    static func cents(_ value: Int, _ what: String, from least: Int = 0) throws(ReadFailure) -> Int {
        guard (least...World.maxCents).contains(value) else { throw refusal("\(what) is not one: \(value) cents") }
        return value
    }

    private static func setupLine(_ wire: WireSetupLine) -> SetupLines.SetupLine {
        SetupLines.SetupLine(
            project: wire.project, number: wire.number, pool: wire.pool,
            readerProvider: wire.readerProvider, writerProvider: wire.writerProvider,
            readerAccount: wire.readerAccount, writerAccount: wire.writerAccount, nodeAccount: wire.nodeAccount
        )
    }

    /// Exactly the reader's and the writer's: the operator is told that this
    /// Mac's two are in the setup.
    private static func certificates(
        _ anchors: [WireInstallSetup.Anchor]
    ) throws(ReadFailure) -> (reader: String, writer: String) {
        let readers = anchors.filter { identityRole($0.role) == .reader }
        let writers = anchors.filter { identityRole($0.role) == .writer }
        guard anchors.count == 2, let reader = readers.first, let writer = writers.first else {
            throw refusal("farcast's setup does not hold this Mac's two certificates, the reader's and the writer's")
        }
        return (reader.pem, writer.pem)
    }

    /// The project's verdict, for what was asked: `new` is farcast's one word
    /// on a project the setup makes, and never one on a project the operator
    /// has. A word for the other question fails the read as an unknown one
    /// does: the form would go on with an answer to what it did not ask.
    private static func projectState(
        _ verdict: String, for asked: InstallProject
    ) throws(ReadFailure) -> InstallCheck.ProjectState {
        switch (asked, verdict) {
        case (.new, "new"): return .new
        case (.existing, "ok"): return .fine
        case (.existing, "shape"): return .notAProject
        case (.new, _): throw refusal("farcast's check of a new project says '\(verdict)', which this FarCast does not know")
        case (.existing, _): throw refusal("farcast's check of the project says '\(verdict)', which this FarCast does not know")
        }
    }

    /// The block, or why there is none: `never_shown` tells the operator that
    /// nothing is left at the provider, and `ids_gone` to look there. So a
    /// word this build does not know, one beside a block, and neither, fail
    /// the read.
    private static func teardown(_ block: WireInstallAbandon.Block?, none: String?) throws(ReadFailure) -> Teardown {
        switch (block, none) {
        case (let block?, nil): return .block(text: block.block, sha256: block.sha256)
        case (nil, "never_shown"): return .neverShown(reason: neverShownReason)
        case (nil, "ids_gone"): return .idsGone(reason: idsGoneReason)
        case (nil, nil): throw refusal("farcast's abandon has no teardown and does not say why")
        case (nil, let word?): throw refusal("farcast's abandon has no teardown, for '\(word)', which this FarCast does not know")
        case (_?, _?): throw refusal("farcast's abandon has a teardown and says that there is none")
        }
    }

    /// Why an abandon has no teardown: farcast's own reason for each, in short
    /// (Go: `msgAbandonNoBlock`, `msgAbandonNoYaml`). Its plan and its result
    /// say the same.
    static let neverShownReason = "The setup was never shown, so nothing of it is in Google."
    static let idsGoneReason = "The pending install's IDs are gone from this Mac, so no teardown can be written."

    // MARK: - Tables

    /// Whether a farcast can install, by its own word (Go: `partsVerdict`). A
    /// word this build does not know is unknown, on which nothing is
    /// installed. The rest of the offer is still read.
    static func ability(_ wire: String) -> InstallOffer.Ability {
        switch wire {
        case "carried": .carried
        case "not_release": .notRelease
        case "from_checkout": .fromCheckout
        case "no_source": .noSource
        default: .unknown
        }
    }

    /// Strict: nil fails the read. The list beside the map is made of these
    /// six, so a region in a seventh would be on the map and in no list.
    static func continent(_ wire: String) -> Continent? {
        switch wire {
        case "africa": .africa
        case "asia_pacific": .asiaPacific
        case "europe": .europe
        case "middle_east": .middleEast
        case "north_america": .northAmerica
        case "south_america": .southAmerica
        default: nil
        }
    }

    /// Strict: nil fails the read. A restriction this build cannot name is
    /// one it could not have the operator acknowledge, and a region under it
    /// must not pass for an open one.
    static func access(_ wire: String) -> Region.Access? {
        switch wire {
        case "open": .open
        case "invoiced_billing_only": .invoicedBillingOnly
        default: nil
        }
    }

    /// Strict: nil fails the read. The form goes on, and keys are made, on
    /// `free` alone. Every other state holds the name.
    static func nameState(_ verdict: String, _ state: String?) -> InstallCheck.NameState? {
        switch verdict {
        case "reserved_prefix": .reservedPrefix
        case "shape": .notAName
        case "ok":
            switch state {
            case "free": .free
            case "pending", "recorded", "hand_off_unfinished", "no_pending_yaml", "pending_unreadable", "device_add": .taken
            default: nil
            }
        default: nil
        }
    }

    /// Strict: nil fails the read. Nothing is made without a limit.
    static func limitState(_ verdict: String) -> InstallCheck.LimitState? {
        switch verdict {
        case "ok": .fine
        case "not_positive", "not_finite": .notALimit
        default: nil
        }
    }

    /// Strict: nil fails the read. What the operator is told the setup does,
    /// and what a teardown leaves behind, rests on it. farcast writes both
    /// since 2026-12-24: `given` is a project the operator named, `setup` one
    /// the setup itself makes (§5.13).
    static func projectOrigin(_ wire: String) -> ProjectOrigin? {
        switch wire {
        case "given": .given
        case "setup": .setup
        default: nil
        }
    }

    /// How a part stood when the run ended. A word this build does not know
    /// is unknown, never up.
    static func partState(_ wire: String) -> ResultDocument.Part.State {
        switch wire {
        case "up": .up
        case "starting": .starting
        case "sealed": .sealed
        case "missing": .missing
        default: .unknown
        }
    }

    /// farcast's kinds as the wizard tells them apart. A kind it has no
    /// other rule for is `internal`, and farcast's message says what it was.
    static func installFailureKind(_ kind: SectionProblem.Kind) -> InstallFailure.Kind {
        switch kind {
        case .lineRefused: .lineRefused
        case .setupMismatch: .setupMismatch
        case .nameTaken: .nameTaken
        case .installPending: .installPending
        case .installState: .installState
        case .pendingUnrecorded: .pendingUnrecorded
        case .planChanged: .planChanged
        case .createUnfinished: .createUnfinished
        case .clusterFailed: .clusterFailed
        case .clusterForeign: .clusterForeign
        case .clusterUnreachable: .clusterUnreachable
        // The provider refused the credential, or a token made from it.
        case .credentialRefused, .unauthorized: .credentialRefused
        case .credentialMissing: .credentialMissing
        case .credentialExpired: .credentialExpired
        case .forbidden: .forbidden
        case .clusterRejected: .clusterRejected
        case .bucketHoldsData: .bucketHoldsData
        case .runInProgress: .runInProgress
        case .notFound: .notFound
        case .versionSkew: .versionSkew
        case .recordUnreadable: .recordUnreadable
        case .timeout: .timeout
        case .rolloutStalled: .rolloutStalled
        case .tunnelUnreachable: .tunnelUnreachable
        case .notConnected, .kernelAbsent, .notCheckpointed, .unsafeEnvironment, .endpointRefused, .documentUnreadable, .internal, .unknown: .internal
        }
    }
}
