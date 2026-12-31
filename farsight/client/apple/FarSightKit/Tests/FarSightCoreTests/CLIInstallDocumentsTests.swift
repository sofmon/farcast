import Foundation
import Testing
@testable import FarSightCore
@testable import FarSightFixtures

/// `farcast install`'s five documents, and its refusals, against the
/// vectors Go writes of them; and what the wizard does with a word, a figure
/// or a shape the vectors do not have.
@Suite("The CLI's install documents")
struct CLIInstallDocumentsTests {
    /// What the vectors' check is asked: `check_refused`'s names and project
    /// are not ones the form would send, which changes nothing here.
    static let given = InstallInputs(cloud: .google, name: "atlas", project: .existing("proj-atlas"), region: "us-central1", costLimitCents: 10_000)
    /// The same form with the project left to the setup.
    static let givenNew = InstallInputs(cloud: .google, name: "atlas", project: .new, region: "us-central1", costLimitCents: 10_000)
    static let stamp = CLIStamp(version: "v0.0.0-vector", commit: "0e54eb1")

    static func vector(_ name: String) throws -> Data { try Vectors.data("install/\(name).json") }

    static func edited(_ name: String, _ from: String, _ to: String) throws -> Data {
        try Vectors.data("install/\(name).json", replacing: from, with: to)
    }

    /// Each document's decoder, for what is the same of all.
    static let decoders: [(vector: String, read: @Sendable (Data) throws -> CLIStamp)] = [
        ("check_offer", { try CLIDocuments.offer($0).stamp }),
        ("check_ok", { try CLIDocuments.check($0, of: given).stamp }),
        ("setup", { try CLIDocuments.setup($0, for: "atlas").stamp }),
        ("verified", { try CLIDocuments.verified($0, of: "atlas") }),
        ("result", { try CLIDocuments.result($0, of: "atlas").stamp }),
        ("abandon", { try CLIDocuments.abandon($0, of: "atlas").stamp }),
    ]

    // MARK: - The vectors

    @Test("every install vector is read by its decoder, or is a refusal by its kind")
    func everyVector() throws {
        let checks = ["check_cannot_install", "check_new_project", "check_offer", "check_ok", "check_refused", "check_warned"]
        let refusals: [String: (kind: InstallFailure.Kind, field: SetupLineField?)] = [
            "error_install_pending": (.installPending, nil), "error_install_state": (.installState, nil),
            "error_line_refused": (.lineRefused, .project), "error_name_taken": (.nameTaken, nil),
            "error_pending_unrecorded": (.pendingUnrecorded, nil), "error_setup_mismatch": (.setupMismatch, nil),
            "error_bucket_holds_data": (.bucketHoldsData, nil), // release's, whose results are CLIReleaseDocumentTests'
        ]
        let documents = checks + ["abandon", "abandon_google_made_key", "abandon_ids_gone", "abandon_never_shown", "result", "result_priced_elsewhere", "setup", "setup_new_project", "verified", "verified_before"]
        // A new one in Go fails here until it gains an expectation.
        #expect(try Vectors.names("install") == (documents + ["abandon_raced"] + CLIReleaseDocumentTests.vectors + refusals.keys).map { "\($0).json" }.sorted())

        for name in checks {
            #expect(try CLIDocuments.offer(Self.vector(name)).stamp == Self.stamp, "\(name)")
        }
        for name in documents {
            #expect(CLIDocuments.installFailure(try Self.vector(name)) == nil, "\(name)")
        }
        for (name, expected) in refusals {
            let data = try Self.vector(name)
            let failure = try #require(CLIDocuments.installFailure(data), "\(name)")
            #expect(failure.kind == expected.kind && failure.field == expected.field, "\(name)")
            #expect(!failure.message.isEmpty, "\(name)")
            // And any of the decoders gives it as the envelope it is.
            for decoder in Self.decoders {
                #expect(FarSightCoreTests.failure { _ = try decoder.read(data) } == CLIDocuments.failure(data), "\(name)")
            }
        }
    }

    @Test("each document comes with the farcast that wrote it")
    func stamps() throws {
        for decoder in Self.decoders {
            #expect(try decoder.read(Self.vector(decoder.vector)) == Self.stamp, "\(decoder.vector)")
        }
    }

    @Test("the prototype's catalogue is farcast's own, whole and in its order")
    func catalogue() throws {
        let offer = try CLIDocuments.offer(Self.vector("check_offer")).document
        #expect(offer.catalogue.asOf == InstallFixtures.catalogue.asOf)
        #expect(offer.catalogue.defaultID == InstallFixtures.catalogue.defaultID)
        #expect(offer.catalogue.regions.map(\.id) == InstallFixtures.catalogue.regions.map(\.id))
        for (farcast, fixture) in zip(offer.catalogue.regions, InstallFixtures.catalogue.regions) {
            #expect(farcast == fixture, "\(fixture.id)")
        }
        #expect(offer.catalogue == InstallFixtures.catalogue)
    }

    @Test("the offer: the floor in farcast's own figures, three limits to choose from, a name an instance can have")
    func offer() throws {
        let offer = try CLIDocuments.offer(Self.vector("check_offer")).document
        #expect(offer.costChoicesCents == [10_000, 20_000, 40_000])
        #expect(offer.suggestedName.map(InstanceName.isReadable) == true)
        #expect(offer.floor == InstallFixtures.floor)
        #expect(offer.floor.lines.filter { !$0.metered }.map(\.name) == ["cluster"])
        // Whoever adds up what the app shows comes to farcast's totals.
        #expect(offer.floor.lines.map(\.monthCents).reduce(0, +) == offer.floor.totalCents)
        #expect(offer.floor.lines.filter(\.metered).map(\.monthCents).reduce(0, +) == offer.floor.meteredCents)
        #expect(try CLIDocuments.offer(Self.edited("check_offer", #","suggested_name":"mellow-mitten""#, "")).document.suggestedName == nil)
    }

    @Test("whether this farcast can install: by its own word, and with none or one this build does not know the app does not")
    func ability() throws {
        for vector in ["check_new_project", "check_offer", "check_ok", "check_refused", "check_warned"] {
            #expect(try CLIDocuments.offer(Self.vector(vector)).document.ability == .carried, "\(vector)")
        }
        let cannot = try CLIDocuments.offer(Self.vector("check_cannot_install")).document
        #expect(cannot.ability == .noSource)
        // It is the same offer but for that, so a form can still show it.
        var able = cannot
        able.ability = .carried
        #expect(try able == CLIDocuments.offer(Self.vector("check_offer")).document)

        let said = #""own_parts":{"verdict":"carried"},"#
        for (own, ability) in [
            (said, InstallOffer.Ability.carried), (#""own_parts":{"verdict":"not_release"},"#, .notRelease),
            (#""own_parts":{"verdict":"from_checkout"},"#, .fromCheckout), (#""own_parts":{"verdict":"no_source"},"#, .noSource),
            (#""own_parts":{"verdict":"Carried"},"#, .unknown), (#""own_parts":{"verdict":""},"#, .unknown),
            (#""own_parts":null,"#, .unknown), ("", .unknown),
        ] {
            #expect(try CLIDocuments.offer(Self.edited("check_offer", said, own)).document.ability == ability, "\(own)")
        }
        #expect(InstallOffer.Ability.allCases.filter(\.canInstall) == [.carried])
    }

    @Test("the check: nothing against the form, warned of, and refused")
    func checks() throws {
        #expect(try CLIDocuments.check(Self.vector("check_ok"), of: Self.given).document == InstallCheck(project: .fine))
        let warned = try CLIDocuments.check(Self.vector("check_warned"), of: Self.given).document
        #expect(warned == InstallCheck(name: .taken, project: .fine, projectInUse: true, belowFloor: true, pricedElsewhere: true))
        #expect(warned.warns && !warned.isAccepted)
        let refused = try CLIDocuments.check(Self.vector("check_refused"), of: Self.given).document
        #expect(refused == InstallCheck(name: .reservedPrefix, project: .notAProject, limit: .notALimit, pricedElsewhere: true))
        #expect(!refused.isAccepted)
        #expect(!InstallCheck(limit: .notALimit).isAccepted)
    }

    @Test("a project the setup makes: farcast says it is new, and nothing is against it")
    func newProject() throws {
        let check = try CLIDocuments.check(Self.vector("check_new_project"), of: Self.givenNew).document
        #expect(check == InstallCheck(project: .new))
        #expect(check.isAccepted && !check.warns)
    }

    @Test("a project's verdict answers what was asked: one on the other question is refused, by its word")
    func projectAsked() throws {
        func refused(_ vector: String, _ inputs: InstallInputs) -> String? {
            failure { _ = try CLIDocuments.check(Self.vector(vector), of: inputs) }?.message
        }
        #expect(refused("check_new_project", Self.given) == "farcast's check of the project says 'new', which this FarCast does not know")
        for (vector, word) in [("check_ok", "ok"), ("check_refused", "shape")] {
            #expect(refused(vector, Self.givenNew) == "farcast's check of a new project says '\(word)', which this FarCast does not know")
        }
    }

    @Test("the setup, in a project given and in one it makes: its own digest, this Mac's two certificates, and the line it waits for", arguments: [
        ("setup", "proj-atlas", ProjectOrigin.given), ("setup_new_project", "t4k9w2m7q1x8b5n3", .setup),
    ])
    func setup(vector: String, project: String, origin: ProjectOrigin) throws {
        let setup = try CLIDocuments.setup(Self.vector(vector), for: "atlas").document
        #expect(setup.name == "atlas" && setup.project == project && setup.origin == origin)
        #expect(setup.region == "us-central1" && setup.costLimitCents == 10_000)
        #expect(InstallFixtures.sha256(setup.block) == setup.blockSHA256)
        #expect(setup.readerCertificate != setup.writerCertificate)
        for certificate in [setup.readerCertificate, setup.writerCertificate] {
            #expect(certificate.hasPrefix("-----BEGIN CERTIFICATE-----\n") && certificate.hasSuffix("-----END CERTIFICATE-----\n"))
            #expect(!certificate.contains("PRIVATE"))
        }
        // The line its block would print is this install's, and another
        // install's is not.
        let want = setup.expect
        func line(_ project: String, _ pool: String) -> String {
            ["s1", project, "123456789012", pool, want.readerProvider, want.writerProvider,
             want.readerAccount, want.writerAccount, want.nodeAccount].joined(separator: " ")
        }
        #expect(want.project == project && want.number.isEmpty)
        #expect(PastedLine.read(line(project, want.pool), want: want) == .whole(line(project, want.pool)))
        #expect(PastedLine.read(line(project, String(want.pool.reversed())), want: want).line == nil)
        #expect(PastedLine.read(line("proj-other", want.pool), want: want).line == nil)
    }

    @Test("the verification: by this run or an earlier one alike, and any other state is refused")
    func verified() throws {
        for name in ["verified", "verified_before"] {
            #expect(try CLIDocuments.verified(Self.vector(name), of: "atlas") == Self.stamp, "\(name)")
            let other = failure { _ = try CLIDocuments.verified(Self.edited(name, #""state":"verified""#, #""state":"coordinates_received""#), of: "atlas") }
            #expect(other == ReadFailure(kind: .internal, message: "farcast's verification says 'coordinates_received', which this FarCast does not know"), "\(name)")
        }
    }

    @Test("the result of a whole install: each part in farcast's order and how it stood, the address, and nothing missing")
    func wholeResult() throws {
        let result = try CLIDocuments.result(Self.vector("result"), of: "atlas").document
        #expect(result == ResultDocument(
            name: "atlas", region: "us-central1", status: .running,
            parts: [
                .init(name: "cluster", state: .up), .init(name: "carrier", state: .up), .init(name: "fatline", state: .up),
                .init(name: "reader", state: .up), .init(name: "technocore", state: .up), .init(name: "keyholder", state: .up),
            ],
            address: "203.0.113.10:8443", missing: []
        ))
        // Each name is the word of a part of the app's, or the reader's.
        #expect(Set(result.parts.map(\.name)) == Set(InstallPart.allCases.map(\.word) + ["reader"]))
        // As the listing's: a status this build does not know is unknown.
        #expect(try CLIDocuments.result(Self.edited("result", #""status":"running""#, #""status":"resting""#), of: "atlas").document.status == .unknown)
    }

    @Test("the result of an install of the cluster alone: the rest of it missing, no address, and the prices' region where it is another")
    func clusterResult() throws {
        let rest = ["carrier", "fatline", "reader", "technocore", "keyholder"]
        #expect(try CLIDocuments.result(Self.vector("result_priced_elsewhere"), of: "atlas").document == ResultDocument(
            name: "atlas", region: "europe-west4", status: .running, pricing: InstallFixtures.pricing,
            parts: [.init(name: "cluster", state: .up)] + rest.map { .init(name: $0, state: .missing) }, missing: rest
        ))
    }

    /// `result.json` with other words for its parts, its address and what is
    /// missing.
    static func saying(_ words: String) throws -> Data {
        let parts = [("cluster", "up"), ("carrier", "up"), ("fatline", "up"), ("reader", "up"), ("technocore", "up"), ("keyholder", "up")]
            .map { #"{"name":"\#($0.0)","state":"\#($0.1)"}"# }.joined(separator: ",")
        return try edited("result", #","parts":[\#(parts)],"address":"203.0.113.10:8443","missing":[]"#, words)
    }

    @Test("a result comes after the install was done, so a part or a state this build does not know fails nothing, and is never called up")
    func resultWords() throws {
        let words: [(String, ResultDocument.Part.State)] = [
            ("up", .up), ("starting", .starting), ("sealed", .sealed), ("missing", .missing), ("a_new_one", .unknown), ("Up", .unknown), ("", .unknown),
        ]
        for (word, state) in words { #expect(CLIDocuments.partState(word) == state, "\(word)") }
        let newer = try CLIDocuments.result(
            Self.saying(#","parts":[{"name":"concourse","state":"resting","why":"new"}],"missing":["concourse"]"#), of: "atlas"
        ).document
        #expect(newer.parts == [.init(name: "concourse", state: .unknown)] && newer.missing == ["concourse"])
        // Not said is not known, and null is not said.
        for unsaid in ["", #","parts":null,"address":null,"missing":null"#] {
            let older = try CLIDocuments.result(Self.saying(unsaid), of: "atlas").document
            #expect(older == ResultDocument(name: "atlas", region: "us-central1", status: .running), "\(unsaid)")
        }
    }

    @Test("the abandon: the teardown by its digest, or why there is none; one that may leave the pool, and one with a key to delete, said so")
    func abandon() throws {
        let abandoned = try CLIDocuments.abandon(Self.vector("abandon"), of: "atlas").document
        guard case .block(let text, let sha256) = abandoned.teardown else {
            Issue.record("the abandon has no teardown")
            return
        }
        #expect(InstallFixtures.sha256(text) == sha256)
        #expect(!abandoned.mayLeaveThePool && !abandoned.mayLeaveAKeyFile)

        let neverShown = try CLIDocuments.abandon(Self.vector("abandon_never_shown"), of: "atlas").document
        #expect(neverShown == AbandonDocument(name: "atlas", teardown: .neverShown(reason: "The setup was never shown, so nothing of it is in Google.")))
        let idsGone = try CLIDocuments.abandon(Self.vector("abandon_ids_gone"), of: "atlas").document
        #expect(idsGone == AbandonDocument(
            name: "atlas", teardown: .idsGone(reason: "The pending install's IDs are gone from this Mac, so no teardown can be written.")
        ))
        let googleMade = try CLIDocuments.abandon(Self.vector("abandon_google_made_key"), of: "atlas").document
        #expect(googleMade.mayLeaveAKeyFile && !googleMade.mayLeaveThePool && googleMade.teardown.reason == nil)

        let partial = try Self.edited("abandon", #""abandoned":true,"#, #""abandoned":true,"partial":true,"#)
        #expect(try CLIDocuments.abandon(partial, of: "atlas").document.mayLeaveThePool)
        #expect(failure { _ = try CLIDocuments.abandon(Self.edited("abandon", #""abandoned":true"#, #""abandoned":false"#), of: "atlas") }?.kind == .internal)
    }

    @Test("an abandon with no teardown that does not say why, in a word this build knows, is refused; so is one with both")
    func abandonTeardownUnsaid() throws {
        for (vector, from, to, message) in [
            ("abandon_never_shown", #","no_teardown":"never_shown""#, "", "farcast's abandon has no teardown and does not say why"),
            ("abandon_ids_gone", #""ids_gone""#, #""mislaid""#, "farcast's abandon has no teardown, for 'mislaid', which this FarCast does not know"),
            ("abandon", #""abandoned":true,"#, #""abandoned":true,"no_teardown":"never_shown","#,
             "farcast's abandon has a teardown and says that there is none"),
        ] {
            #expect(failure { _ = try CLIDocuments.abandon(Self.edited(vector, from, to), of: "atlas") }
                == ReadFailure(kind: .internal, message: message), "\(vector)")
        }
    }

    // MARK: - Schema, kind, name

    @Test("another schema is skew, whatever its shape; no schema, and another kind, are refused")
    func schemaAndKind() throws {
        #expect(CLIDocuments.installSchema == 2)
        for (vector, read) in Self.decoders {
            for number in ["1", "3"] {
                let refusal = failure { _ = try read(Self.edited(vector, #""schema":2"#, "\"schema\":\(number)")) }
                #expect(refusal?.kind == .versionSkew, "\(vector) \(number)")
                #expect(refusal?.message == "farcast wrote schema \(number) and this FarCast reads schema 2; build both from the same commit")
            }
            #expect(failure { _ = try read(Data(#"{"schema":3,"kind":7}"#.utf8)) }?.kind == .versionSkew, "\(vector)")
            // As farcast wrote them before 2026-12-23.
            #expect(failure { _ = try read(Self.edited(vector, #""schema":2,"#, "")) }?.kind == .internal, "\(vector)")
            #expect(failure { _ = try read(Self.edited(vector, #""kind":"install_"#, #""kind":"other_"#)) }?.kind == .internal, "\(vector)")
            #expect(failure { _ = try read(Data(#"{"schema":2}"#.utf8)) }?.kind == .internal, "\(vector)")
            #expect(failure { _ = try read(Data("not json".utf8)) }?.kind == .internal, "\(vector)")
        }
        // One of install's own documents in place of another's.
        for (vector, read) in Self.decoders {
            for other in ["check_ok", "setup", "verified", "result", "abandon"] where other.prefix(5) != vector.prefix(5) {
                #expect(failure { _ = try read(Self.vector(other)) }?.kind == .internal, "\(vector) \(other)")
            }
        }
        // And the map's two still read schema 3 alone.
        #expect(failure { _ = try CLIDocuments.instances(Self.vector("check_ok")) }?.kind == .versionSkew)
    }

    @Test("a document about another install is refused")
    func anotherName() throws {
        for read in [
            { _ = try CLIDocuments.setup(Self.vector("setup"), for: "beacon") },
            { _ = try CLIDocuments.verified(Self.vector("verified"), of: "beacon") },
            { _ = try CLIDocuments.result(Self.vector("result"), of: "beacon") },
            { _ = try CLIDocuments.abandon(Self.vector("abandon"), of: "beacon") },
        ] {
            #expect(failure(read) == ReadFailure(kind: .internal, message: "asked for beacon; farcast answered about atlas"))
        }
    }

    // MARK: - Words, figures and shapes the vectors do not have

    @Test("an offer the wizard could not go on from is refused", arguments: [
        (#""continent":"africa""#, #""continent":"antarctica""#),
        (#""access":"invoiced_billing_only""#, #""access":"by_invitation""#),
        (#""default":"us-central1""#, #""default":"us-central9""#),
        (#""default":"us-central1""#, #""default":"me-central2""#),
        (#""id":"asia-east2""#, #""id":"asia-east1""#),
        (#""lat":-26"#, #""lat":-260"#),
        (#""lon":-47"#, #""lon":-470"#),
        (#""currency":"USD""#, #""currency":"EUR""#),
        (#""total_cents":7742"#, #""total_cents":-1"#),
        (#""metered_cents":4042"#, #""metered_cents":-1"#),
        (#""month_cents":3700"#, #""month_cents":-3700"#),
        (#""cost_choices":[10000"#, #""cost_choices":[0"#),
    ])
    func offerRefused(from: String, to: String) throws {
        #expect(failure { _ = try CLIDocuments.offer(Self.edited("check_offer", from, to)) }?.kind == .internal)
    }

    @Test("what the wizard rests nothing on may be missing, null or new")
    func offerTolerated() throws {
        let services = try Self.edited("check_offer", #""services":["cluster","registry","storage"]"#, #""services":["cluster","a_new_one"]"#)
        #expect(try CLIDocuments.offer(services).document.catalogue == InstallFixtures.catalogue)
        let choices = try Self.edited("check_offer", #""cost_choices":[10000,20000,40000]"#, #""cost_choices":null"#)
        #expect(try CLIDocuments.offer(choices).document.costChoicesCents.isEmpty)
        let warning = try Self.edited("check_warned", #""warnings":["restricted"]"#, #""warnings":["a_new_one"]"#)
        #expect(try CLIDocuments.check(warning, of: Self.given).document.pricedElsewhere)
        let pending = try Self.edited("check_warned", #""pending":{"state":"setup_shown""#, #""pending":{"state":"a_new_one""#)
        #expect(try CLIDocuments.check(pending, of: Self.given).document.name == .taken)
    }

    @Test("a verdict this build does not know, or none on what was asked, is refused: the form goes on on them", arguments: [
        (#""name":{"verdict":"ok""#, #""name":{"verdict":"fine""#),
        (#""state":"free""#, #""state":"nearly_free""#),
        (#","state":"free""#, ""),
        (#""project":{"verdict":"ok""#, #""project":{"verdict":"fine""#),
        (#""cost_limit":{"verdict":"ok""#, #""cost_limit":{"verdict":"fine""#),
        (#""name":{"verdict":"ok","state":"free"},"#, ""),
        (#""project":{"verdict":"ok","in_use":false},"#, ""),
        (#""region":{"warnings":[],"priced_elsewhere":false},"#, ""),
        (#","cost_limit":{"verdict":"ok","below_floor":false}"#, ""),
    ])
    func verdictRefused(from: String, to: String) throws {
        #expect(failure { _ = try CLIDocuments.check(Self.edited("check_ok", from, to), of: Self.given) }?.kind == .internal)
        // An offer has none, and no check is made of it.
        #expect(failure { _ = try CLIDocuments.check(Self.vector("check_offer"), of: Self.given) }?.kind == .internal)
    }

    @Test("nor is a new project taken for one farcast said nothing of, or something new of", arguments: [
        (#""project":{"verdict":"new","in_use":false},"#, ""),
        (#""project":{"verdict":"new""#, #""project":{"verdict":"made""#),
    ])
    func newProjectRefused(from: String, to: String) throws {
        #expect(failure { _ = try CLIDocuments.check(Self.edited("check_new_project", from, to), of: Self.givenNew) }?.kind == .internal)
    }

    @Test("every word a name can be is the wizard's: free alone goes on, and a refusal quotes the word that is new")
    func nameStates() throws {
        for (from, to) in [(#""state":"free""#, #""state":"a_new_one""#), (#""name":{"verdict":"ok""#, #""name":{"verdict":"a_new_one""#)] {
            let refusal = failure { _ = try CLIDocuments.check(Self.edited("check_ok", from, to), of: Self.given) }
            #expect(refusal?.message == "farcast's check of the name says 'a_new_one', which this FarCast does not know")
        }
        #expect(CLIDocuments.nameState("ok", "free") == .free)
        for held in ["pending", "recorded", "hand_off_unfinished", "no_pending_yaml", "pending_unreadable", "device_add"] {
            #expect(CLIDocuments.nameState("ok", held) == .taken, "\(held)")
        }
        #expect(CLIDocuments.nameState("shape", nil) == .notAName)
        #expect(CLIDocuments.nameState("reserved_prefix", nil) == .reservedPrefix)
        #expect(CLIDocuments.nameState("ok", nil) == nil && CLIDocuments.nameState("ok", "x") == nil && CLIDocuments.nameState("x", "free") == nil)
        #expect(CLIDocuments.limitState("not_positive") == .notALimit && CLIDocuments.limitState("not_finite") == .notALimit)
    }

    @Test("a setup the wizard could not show or check is refused", arguments: [
        (#""route":"certificate""#, #""route":"google_made_key""#),
        (#""project_origin":"given""#, #""project_origin":"found""#),
        (#""role":"reader""#, #""role":"writer""#),
        (#""role":"writer""#, #""role":"keeper""#),
        (#""number":"""#, #""number":"123456789012""#),
        (#""line":{"project":"proj-atlas""#, #""line":{"project":"proj-other""#),
        (#""pool":""#, #""pool":"X"#),
        (#""cents":10000"#, #""cents":0"#),
        (#""currency":"USD""#, #""currency":"EUR""#),
        (#""expect":"#, #""expected":"#),
        (#""anchors":"#, #""anchored":"#),
    ])
    func setupRefused(from: String, to: String) throws {
        #expect(failure { _ = try CLIDocuments.setup(Self.edited("setup", from, to), for: "atlas") }?.kind == .internal)
    }

    // MARK: - The refusals

    @Test("an abandon overtaken after its print: the refusal is read from the line after the document, and the wizard offers its teardown no more")
    func abandonRaced() throws {
        let stdout = try Self.vector("abandon_raced")
        #expect(stdout.split(separator: UInt8(ascii: "\n")).count == 2)
        let failure = try #require(CLIDocuments.installFailure(stdout))
        #expect(failure.kind == .installState && failure.message.contains("do not paste the block"))
        // And its document is never read as an abandon that went well.
        #expect(FarSightCoreTests.failure { _ = try CLIDocuments.abandon(stdout, of: "atlas") } != nil)

        var flow = InstallFlow.abandon()
        _ = flow.handle(.confirm)
        flow.reply(.failed(failure))
        #expect(flow.failure == failure && flow.teardown == nil && flow.lastTeardown == nil)
    }

    @Test("a refused line's field, by Go's code; one this build does not know, or another kind of line's, is none")
    func lineField() throws {
        for field in SetupLineField.allCases {
            let data = try Self.edited("error_line_refused", #""field":"project""#, "\"field\":\"\(field.rawValue)\"")
            #expect(CLIDocuments.installFailure(data)?.field == field)
        }
        for (from, to) in [(#""field":"project""#, #""field":"colour""#), (#""line":"setup""#, #""line":"device""#)] {
            let refused = CLIDocuments.installFailure(try Self.edited("error_line_refused", from, to))
            #expect(refused?.kind == .lineRefused && refused?.field == nil)
        }
    }

    @Test("every kind farcast can send is one of the wizard's; those it has no rule for are internal")
    func failureKinds() throws {
        struct Kinds: Decodable { let kinds: [String] }
        let wire = try JSONDecoder().decode(Kinds.self, from: try Vectors.data("kinds/kinds.json")).kinds
        let ruled: [String: InstallFailure.Kind] = [
            "line_refused": .lineRefused, "setup_mismatch": .setupMismatch, "name_taken": .nameTaken,
            "install_pending": .installPending, "install_state": .installState, "pending_unrecorded": .pendingUnrecorded,
            "plan_changed": .planChanged, "create_unfinished": .createUnfinished, "cluster_failed": .clusterFailed,
            "cluster_foreign": .clusterForeign, "cluster_unreachable": .clusterUnreachable,
            "credential_refused": .credentialRefused, "unauthorized": .credentialRefused,
            "credential_missing": .credentialMissing, "forbidden": .forbidden, "timeout": .timeout,
            "credential_expired": .credentialExpired, "cluster_rejected": .clusterRejected, "bucket_holds_data": .bucketHoldsData,
            "run_in_progress": .runInProgress,
            "not_found": .notFound, "version_skew": .versionSkew, "record_unreadable": .recordUnreadable,
            "rollout_stalled": .rolloutStalled, "tunnel_unreachable": .tunnelUnreachable,
        ]
        #expect(Set(ruled.keys).isSubset(of: wire), "a kind that farcast does not send")
        // Those that farcast cannot say of itself are nobody's word for it.
        let ofTheRun: Set<InstallFailure.Kind> = [.usage, .notStarted, .answerUnread, .otherCommit, .internal]
        #expect(Set(ruled.values).union(ofTheRun) == Set(InstallFailure.Kind.allCases) && ofTheRun.isDisjoint(with: ruled.values))
        for kind in wire + ["a_new_one"] {
            let failure = CLIDocuments.installFailure(Data("{\"error\":{\"message\":\"m\",\"code\":1,\"kind\":\"\(kind)\"}}".utf8))
            #expect(failure == InstallFailure(kind: ruled[kind] ?? .internal, message: "m"), "\(kind)")
        }
        #expect(CLIDocuments.installFailure(Data(#"{"error":{"message":"m","code":2}}"#.utf8))?.kind == .internal)
        #expect(CLIDocuments.installFailure(Data("not json".utf8)) == nil)
    }
}
