import Foundation
import Testing
@testable import FarSightCore

/// What a failed part of a read says on the map: one plain sentence a
/// section, from the CLI's kinds, never its prose; and the chip's summary.
@Suite("Problem sentences")
struct ProblemTextTests {
    @Test("the operator's three sentences, word for word")
    func examples() {
        #expect(SectionProblem(section: .spend, kind: .clusterUnreachable, message: "x").sentence
            == "spending not read · cluster unreachable — check the network")
        #expect(SectionProblem(section: .read, kind: .versionSkew, message: "x").sentence
            == "the read was refused · version skew — build farcast and FarCast from one commit")
        #expect(SectionProblem(section: .network, kind: .tunnelUnreachable, message: "x").sentence
            == "network not read · tunnel unreachable")
    }

    /// Every kind, in a section of the world document.
    static let sectionSentences: [SectionProblem.Kind: String] = [
        .recordUnreadable: "network not read · record unreadable",
        .notFound: "network not read · not found",
        .notConnected: "network not read · no tunnel — farcast connect opens one",
        .tunnelUnreachable: "network not read · tunnel unreachable",
        .kernelAbsent: "network not read · no kernel — farcast kernel deploy starts one",
        .notCheckpointed: "network not read · not checkpointed yet — the kernel writes one within minutes of starting",
        .versionSkew: "network not read · version skew",
        .credentialMissing: "network not read · credential missing — set up the instance's reader in a terminal: "
            + "farcast reader init <instance>, the printed Cloud Shell script, reader record and reader grant; "
            + "farcast instances shows the reader's state",
        .credentialRefused: "network not read · credential refused — check this machine's clock; then the key id "
            + "(farcast reader record); a reader key expires with its certificate: farcast reader init <instance> --rotate",
        .credentialExpired: "network not read · credential expired — a certificate of the private tunnel has ended; "
            + "farcast redeploy <instance> makes both new",
        .unsafeEnvironment: "network not read · environment refused",
        .endpointRefused: "network not read · endpoint refused",
        .clusterUnreachable: "network not read · cluster unreachable — check the network",
        .unauthorized: "network not read · unauthorized — the cluster refused the reader's token: check that the "
            + "Cloud Shell step granted roles/container.clusterViewer; farcast instances shows the reader's state",
        .forbidden: "network not read · forbidden — the reader may not read this: farcast reader grant <instance>; "
            + "if the reader was just set up, IAM changes can take 7 minutes or longer",
        .clusterRejected: "network not read · cluster rejected",
        .createUnfinished: "network not read · create unfinished",
        .clusterFailed: "network not read · cluster failed",
        .clusterForeign: "network not read · another install's cluster",
        .documentUnreadable: "network not read · document unreadable",
        .rolloutStalled: "network not read · rollout stalled",
        .planChanged: "network not read · plan changed",
        .lineRefused: "network not read · line refused",
        .setupMismatch: "network not read · setup mismatch",
        .nameTaken: "network not read · name taken",
        .installPending: "network not read · install pending",
        .installState: "network not read · install at another step",
        .pendingUnrecorded: "network not read · no record of the install — farcast install --name <instance> --abandon removes it, or --coordinates finishes it where the instance is listed too",
        .bucketHoldsData: "network not read · bucket holds data",
        .runInProgress: "network not read · run in progress",
        .timeout: "network not read · timed out",
        .internal: "network not read · internal error",
        .unknown: "network not read · no reason given",
    ]

    @Test("every kind, in a section, says what was not read, why, and the remedy where there is one")
    func everyKindInASection() {
        #expect(Set(Self.sectionSentences.keys) == Set(SectionProblem.Kind.allCases))
        #expect(SectionProblem.Kind.allCases.count == 33)
        for kind in SectionProblem.Kind.allCases {
            #expect(ProblemText.sentence(.network, kind) == Self.sectionSentences[kind], "\(kind)")
        }
    }

    @Test("each remedy has one ' — ' and no quoted command, as the app's remedies are written")
    func remediesHaveOneSeparator() {
        for kind in SectionProblem.Kind.allCases {
            let sentence = ProblemText.sentence(.spend, kind)
            #expect(sentence.components(separatedBy: " — ").count <= 2, "\(kind)")
            #expect(!sentence.contains("'farcast"), "\(kind)")
        }
    }

    @Test("every kind, for the read as a whole: only version skew is refused; timed out, or failed")
    func everyKindForTheRead() {
        for kind in SectionProblem.Kind.allCases {
            let sentence = ProblemText.sentence(.read, kind)
            switch kind {
            case .versionSkew:
                #expect(sentence.hasPrefix("the read was refused · \(kind.label) — "), "\(kind)")
            case .timeout:
                #expect(sentence == "the read timed out")
            default:
                #expect(sentence.hasPrefix("the read failed · "), "\(kind)")
            }
            #expect(!sentence.contains("read not read"))
        }
        #expect(ProblemText.sentence(.read, .versionSkew)
            == "the read was refused · version skew — build farcast and FarCast from one commit")
        #expect(ProblemText.sentence(.read, .tunnelUnreachable) == "the read failed · tunnel unreachable")
        #expect(ProblemText.sentence(.read, .credentialMissing).hasPrefix("the read failed · credential missing — "))
    }

    @Test("the record says what is wrong with it, and nothing it cannot know")
    func theRecord() {
        #expect(ProblemText.sentence(.record, .recordUnreadable) == "the record on this Mac is unreadable")
        #expect(ProblemText.sentence(.record, .notFound) == "no record of it on this Mac")
        #expect(ProblemText.sentence(.record, .internal) == "the record on this Mac could not be drawn whole")
        #expect(ProblemText.sentence(.record, .pendingUnrecorded)
            == "an install on this Mac left no record of itself — farcast install --name <instance> --abandon removes it, or --coordinates finishes it where the instance is listed too")
    }

    @Test("every section by its name, and each sentence is one line of plain words")
    func everySection() {
        let names: [SectionProblem.Section: String] = [
            .spend: "spending not read", .apps: "apps not read", .policy: "egress policy not read",
            .network: "network not read", .seal: "seal not read", .identity: "identity not read",
            .unknown: "part of the read failed",
        ]
        for (section, what) in names {
            #expect(ProblemText.what(section, .clusterRejected) == what)
        }
        for section in SectionProblem.Section.allCases {
            for kind in SectionProblem.Kind.allCases {
                let sentence = ProblemText.sentence(section, kind)
                #expect(!sentence.isEmpty && !sentence.contains("\n") && !sentence.contains("_"), "\(section) \(kind)")
                #expect(sentence == SectionProblem(section: section, kind: kind, message: "anything").sentence)
            }
        }
    }

    @Test("a spending figure the map cannot draw has its own sentence, never its section not read, and is counted apart on the chip")
    func figures() {
        let figure = SectionProblem(section: .figures, kind: .internal, message: "expected spending is not one: -5 cents")
        #expect(figure.sentence == "spending figure not drawn · out of range")
        for kind in SectionProblem.Kind.allCases {
            #expect(ProblemText.sentence(.figures, kind) == "spending figure not drawn · out of range", "\(kind)")
        }
        #expect(ProblemText.summary([figure]) == ["1 spending figure not drawn"])
        #expect(ProblemText.summary([figure, figure, SectionProblem(section: .network, kind: .tunnelUnreachable, message: "x")])
            == ["network not read · tunnel unreachable", "2 spending figures not drawn"])
    }

    @Test("the chip counts the sections not read and says why, never listing them")
    func summary() {
        func problem(_ section: SectionProblem.Section, _ kind: SectionProblem.Kind) -> SectionProblem {
            SectionProblem(section: section, kind: kind, message: "a long message from the API server")
        }
        #expect(ProblemText.summary([]).isEmpty)
        #expect(ProblemText.summary([problem(.spend, .credentialMissing), problem(.apps, .credentialMissing), problem(.policy, .credentialMissing)])
            == ["3 sections not read · credential missing"])
        #expect(ProblemText.summary([problem(.read, .versionSkew)]) == ["read refused · version skew"])
        #expect(ProblemText.summary([problem(.read, .credentialRefused)]) == ["read failed · credential refused"])
        #expect(ProblemText.summary([problem(.network, .tunnelUnreachable)]) == ["network not read · tunnel unreachable"])
        #expect(ProblemText.summary([problem(.network, .tunnelUnreachable), problem(.seal, .tunnelUnreachable)])
            == ["2 sections not read · tunnel unreachable"])
        // A section is counted once, however many problems name it.
        #expect(ProblemText.summary([problem(.spend, .forbidden), problem(.spend, .internal)])
            == ["spending not read · forbidden, internal error"])
        #expect(ProblemText.summary([problem(.spend, .forbidden), problem(.apps, .unauthorized), problem(.network, .tunnelUnreachable)])
            == ["3 sections not read · forbidden, unauthorized and more"])
        // The read, then the record, then the sections.
        #expect(ProblemText.summary([problem(.network, .tunnelUnreachable), problem(.record, .internal), problem(.read, .timeout)])
            == ["read timed out", "record incomplete", "network not read · tunnel unreachable"])
        #expect(ProblemText.summary([problem(.read, .internal)]) == ["read failed · internal error"])
        #expect(ProblemText.summary([problem(.record, .recordUnreadable)]) == ["record unreadable"])
    }

    @Test("the chip's summary of the vectors that failed in part")
    func summaryOfVectors() throws {
        func summary(_ name: String) throws -> [String] {
            let world = try CLIDocuments.world(try Vectors.data("world/\(name).json"), asReadOf: "atlas").world
            return ProblemText.summary(try #require(world.instances.first).problems)
        }
        #expect(try summary("account_in_message") == ["3 sections not read · cluster rejected, forbidden and more"])
        #expect(try summary("nothing_read") == ["5 sections not read · credential refused, tunnel unreachable"])
        #expect(try summary("reader_missing") == ["3 sections not read · credential missing"])
        #expect(try summary("release_incomplete") == ["5 sections not read · cluster unreachable, timed out"])
        #expect(try summary("tunnel_down") == ["2 sections not read · tunnel unreachable"])
        #expect(try summary("healthy").isEmpty)
        // A group the reader may not read is no section not read: the chip says nothing of it.
        #expect(try summary("namespace_unread").isEmpty)
        // The read refused as a whole: version skew, the only kind that refuses it.
        let refused = ReadFailure(kind: .versionSkew, message: "farcast wrote schema 4 and this FarCast reads schema 3; build both from the same commit")
        #expect(ProblemText.summary([SectionProblem(section: .read, kind: refused.kind, message: refused.message)])
            == ["read refused · version skew"])
    }

    // MARK: - ADR 0024 M3b.12: remedies by the reader's route

    /// The words of the records `install` and `reader init` write, which a
    /// nil route keeps.
    static let missing = "set up the instance's reader in a terminal: farcast reader init <instance>, the printed Cloud Shell script, "
        + "reader record and reader grant; farcast instances shows the reader's state"
    static let refused = "check this machine's clock; then the key id (farcast reader record); "
        + "a reader key expires with its certificate: farcast reader init <instance> --rotate"
    static let expired = "this Mac's enrolment has ended; a human paste renews it, with farcast device renew from a later FarCast"
    static let tunnelEnded = "a certificate of the private tunnel has ended; farcast redeploy <instance> makes both new"
    static let clusterForbidden = "the reader may not read this: farcast reader grant <instance>; "
        + "if the reader was just set up, IAM changes can take 7 minutes or longer"
    static let clusterUnauthorized = "the cluster refused the reader's token: check that the Cloud Shell step granted "
        + "roles/container.clusterViewer; farcast instances shows the reader's state"

    /// The routes a remedy is asked for: none given, the three that keep
    /// the words of the key routes, a refused record and the certificate.
    static let routes: [IdentityRoute?] = [nil, .uploadedKey, .noRoute, .publicKey, .googleMadeKey, .unknown, .certificate]

    @Test("the remedies of the reader's kinds, by section and route, as the spec's table has them", arguments: SectionProblem.Section.allCases)
    func remediesByRoute(section: SectionProblem.Section) {
        for route in Self.routes {
            func remedy(_ kind: SectionProblem.Kind) -> String? {
                ProblemText.remedy(section, kind, readerRoute: route)
            }
            let keyRoute = route == nil || route == .uploadedKey || route == .noRoute || route == .publicKey || route == .googleMadeKey
            let at = "\(section) \(route.map { "\($0)" } ?? "nil")"
            if section == .figures {
                for kind in SectionProblem.Kind.allCases {
                    #expect(remedy(kind) == nil, "\(at) \(kind)")
                }
                continue
            }
            // credential_missing: never on the record; on the others the key
            // routes' words, the certificate's own, or none for a refused
            // record.
            let missing: String? = switch section {
            case .record: nil
            default: keyRoute ? Self.missing : route == .certificate
                ? "the reader on the certificate route is not usable on this Mac; Check in Settings says what is left" : nil
            }
            #expect(remedy(.credentialMissing) == missing, "\(at)")
            let refused: String? = keyRoute ? Self.refused : route == .certificate
                ? "check this Mac's clock; then that the reader's provider is still enabled in the instance's pool" : nil
            #expect(remedy(.credentialRefused) == refused, "\(at)")
            #expect(remedy(.credentialExpired) == (section == .network || section == .seal ? Self.tunnelEnded : Self.expired), "\(at)")
            #expect(remedy(.forbidden) == (section == .identity
                ? "the reader may not list the pool's providers; check the setup's pool viewer grant; IAM changes can take 7 minutes or longer"
                : Self.clusterForbidden), "\(at)")
            #expect(remedy(.unauthorized) == (section == .identity
                ? "IAM refused the reader's token; check this Mac's clock" : Self.clusterUnauthorized), "\(at)")
            // Every other kind's remedy is the route's to leave alone.
            for kind in SectionProblem.Kind.allCases where ![.credentialMissing, .credentialRefused, .credentialExpired, .forbidden, .unauthorized].contains(kind) {
                #expect(remedy(kind) == ProblemText.remedy(section, kind), "\(at) \(kind)")
            }
        }
    }

    @Test("every remedy on every route keeps one ' — ', quotes no command and is one line of plain words")
    func routedRemediesAreWritten() {
        for route in Self.routes {
            for section in SectionProblem.Section.allCases {
                for kind in SectionProblem.Kind.allCases {
                    let sentence = ProblemText.sentence(section, kind, readerRoute: route)
                    #expect(sentence.components(separatedBy: " — ").count <= 2, "\(section) \(kind)")
                    #expect(!sentence.contains("'farcast") && !sentence.contains("\n") && !sentence.contains("_"), "\(section) \(kind)")
                    #expect(sentence == SectionProblem(section: section, kind: kind, message: "m", readerRoute: route).sentence)
                }
            }
        }
    }

    @Test("the identity section: its name, what was not read, IAM's words for the cluster's, and its remedies")
    func identitySection() {
        #expect(ProblemText.name(.identity) == "identity")
        #expect(ProblemText.what(.identity, .forbidden) == "identity not read")
        #expect(ProblemText.why(.identity, .clusterUnreachable) == "IAM unreachable")
        #expect(ProblemText.why(.identity, .clusterRejected) == "IAM rejected")
        #expect(ProblemText.why(.spend, .clusterUnreachable) == "cluster unreachable")
        #expect(ProblemText.why(.identity, .forbidden) == "forbidden")
        #expect(ProblemText.sentence(.identity, .clusterRejected, readerRoute: .certificate) == "identity not read · IAM rejected")
        #expect(ProblemText.sentence(.identity, .unauthorized, readerRoute: .certificate)
            == "identity not read · unauthorized — IAM refused the reader's token; check this Mac's clock")
        #expect(ProblemText.sentence(.identity, .documentUnreadable, readerRoute: .certificate) == "identity not read · document unreadable")
        #expect(ProblemText.summary([SectionProblem(section: .identity, kind: .clusterUnreachable, message: "m", readerRoute: .certificate)])
            == ["identity not read · IAM unreachable"])
        #expect(ProblemText.summary([
            SectionProblem(section: .spend, kind: .credentialRefused, message: "m", readerRoute: .certificate),
            SectionProblem(section: .identity, kind: .credentialRefused, message: "m", readerRoute: .certificate),
        ]) == ["2 sections not read · credential refused"])
    }

    @Test("a group whose applications were not read says so with the kind's label, and no remedy")
    func groupNotRead() {
        #expect(ProblemText.groupNotRead(SectionProblem(section: .apps, kind: .forbidden, message: "x")) == "applications not read · forbidden")
        #expect(ProblemText.groupNotRead(SectionProblem(section: .apps, kind: .unknown, message: "x")) == "applications not read · no reason given")
        for kind in SectionProblem.Kind.allCases {
            let text = ProblemText.groupNotRead(SectionProblem(section: .apps, kind: kind, message: "x"))
            #expect(text.hasPrefix("applications not read · ") && !text.contains(" — "), "\(kind)")
        }
    }
}

@Suite("Counts in words")
struct PluralTests {
    @Test("one is singular; none, many and anything else are plural")
    func plural() {
        #expect(Plural.of(1, "app stopped", "apps stopped") == "app stopped")
        #expect(Plural.of(0, "app stopped", "apps stopped") == "apps stopped")
        #expect(Plural.of(2, "app stopped", "apps stopped") == "apps stopped")
        #expect(Plural.of(-1, "app", "apps") == "apps")
        #expect(Plural.count(1, "section", "sections") == "1 section")
        #expect(Plural.count(3, "section", "sections") == "3 sections")
        #expect(Plural.count(0, "line", "lines") == "0 lines")
    }
}
