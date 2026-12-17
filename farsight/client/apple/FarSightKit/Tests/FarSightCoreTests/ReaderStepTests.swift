import Foundation
import Testing
@testable import FarSightCore

/// Settings' reader steps (ADR 0024 M3b.12): every row of the reader's
/// state, its route, whether this Mac holds the writer and the anchor.
@Suite("Settings' reader steps")
struct ReaderStepTests {
    static func listing(
        _ reader: ReaderState?,
        route: IdentityRoute? = nil,
        writer: IdentityRoute = .googleMadeKey,
        roles: Set<IdentityRole> = [.reader],
        anchor: AnchorState = .noAnchor,
        name: String = "atlas"
    ) -> InstanceListing {
        InstanceListing(
            name: name, status: .running, reader: reader,
            identity: route.map { InstanceIdentity(readerRoute: $0, writerRoute: writer, roles: roles, anchor: anchor) }
        )
    }

    /// The five rows of the routes `install` and `reader init` write, word
    /// for word as Settings said them before ADR 0024 M3b.12, then an
    /// unknown state.
    static let keyRows: [(ReaderState, ReaderStep)] = [
        (.granted, ReaderStep(note: "reader granted", tone: .settled)),
        (.notGranted, ReaderStep(note: "reader recorded, not yet granted — in a terminal:", command: "farcast reader grant atlas", tone: .action)),
        (.notUploaded, ReaderStep(
            note: "its key id is not recorded — after the Cloud Shell script farcast reader init printed, in a terminal:",
            command: "farcast reader record atlas --key-id <id>", tone: .action
        )),
        (.keyMissing, ReaderStep(
            note: "reader key missing, not on this Mac — copy reader.key from the Mac that made it, or in a terminal (without --rotate if its key id was never recorded):",
            command: "farcast reader init atlas --rotate", tone: .action
        )),
        (.none, ReaderStep(
            note: "no reader — in a terminal, then the Cloud Shell script it prints, reader record and reader grant:",
            command: "farcast reader init atlas", tone: .action
        )),
        (.unknown, ReaderStep(note: "farcast names a reader state this FarCast does not know", tone: .unsure)),
    ]

    @Test("no route given, an uploaded key or none: today's steps, word for word")
    func keyRoutes() {
        #expect(Set(Self.keyRows.map(\.0)) == Set(ReaderState.allCases))
        for route in [nil, IdentityRoute.uploadedKey, .noRoute] {
            for (state, step) in Self.keyRows {
                for roles in [Set<IdentityRole>(), [.reader, .writer]] {
                    for anchor in AnchorState.allCases {
                        #expect(
                            ReaderStep.next(for: Self.listing(state, route: route, roles: roles, anchor: anchor)) == step,
                            "\(String(describing: route)) \(state) \(roles) \(anchor)"
                        )
                    }
                }
            }
        }
    }

    @Test("the certificate route: no reader init or record; grant only where this Mac holds the writer; the anchor beside granted")
    func certificateRoute() {
        func step(_ state: ReaderState, roles: Set<IdentityRole> = [.reader], anchor: AnchorState = .ok) -> ReaderStep? {
            ReaderStep.next(for: Self.listing(state, route: .certificate, writer: .certificate, roles: roles, anchor: anchor))
        }
        let noKeys = ReaderStep(
            note: "this Mac holds no reader keys for it; they are made when this Mac is enrolled, by a later FarCast", tone: .action
        )
        #expect(step(.keyMissing) == noKeys)
        #expect(step(.keyMissing, roles: [.reader, .writer]) == noKeys)
        #expect(step(.notGranted, roles: [.reader, .writer])
            == ReaderStep(note: "reader enrolled, not yet granted — in a terminal:", command: "farcast reader grant atlas", tone: .action))
        #expect(step(.notGranted, roles: [.writer])?.command == "farcast reader grant atlas")
        for roles in [Set<IdentityRole>(), [.reader], [.reader, .unknown]] {
            #expect(step(.notGranted, roles: roles)
                == ReaderStep(note: "reader enrolled, not yet granted; reader grant runs on a Mac that holds the writer", tone: .action), "\(roles)")
        }
        #expect(step(.granted, anchor: .ok) == ReaderStep(note: "reader granted", tone: .settled))
        #expect(step(.granted, anchor: .noAnchor) == ReaderStep(note: "reader granted", tone: .settled))
        #expect(step(.granted, anchor: .unknown) == ReaderStep(note: "reader granted", tone: .settled))
        #expect(step(.granted, anchor: .expiring)
            == ReaderStep(note: "reader granted · this Mac's anchor ends within 45 days; a human paste renews it", tone: .action))
        #expect(step(.granted, anchor: .expired)
            == ReaderStep(note: "reader granted · this Mac's anchor has ended; a human paste renews it", tone: .action))
        let unknown = ReaderStep(note: "farcast names a reader step this FarCast does not know", tone: .unsure)
        for state in [ReaderState.none, .notUploaded, .unknown] {
            #expect(step(state) == unknown, "\(state)")
            #expect(step(state, roles: [.reader, .writer], anchor: .expired) == unknown, "\(state)")
        }
        // No step on the certificate route names reader init or reader record.
        for state in ReaderState.allCases {
            for roles in [Set<IdentityRole>(), [.reader, .writer]] {
                for anchor in AnchorState.allCases {
                    let said = step(state, roles: roles, anchor: anchor)
                    #expect(said?.command?.contains("reader init") != true && said?.command?.contains("reader record") != true)
                    #expect(said?.note.contains("reader init") != true)
                }
            }
        }
    }

    @Test("a route this build has no step for, a public key or a Google-made key reader, or an unknown word")
    func unknownRoutes() {
        let unknown = ReaderStep(note: "farcast names a reader step this FarCast does not know", tone: .unsure)
        for route in [IdentityRoute.publicKey, .googleMadeKey, .unknown] {
            for state in ReaderState.allCases {
                #expect(ReaderStep.next(for: Self.listing(state, route: route)) == unknown, "\(route) \(state)")
            }
        }
    }

    @Test("a listing with a problem has no step, and one whose reader farcast did not say says so on every route")
    func problemsAndSilence() {
        var listing = Self.listing(.granted, route: .certificate)
        listing.problem = SectionProblem(section: .record, kind: .recordUnreadable, message: "m")
        #expect(ReaderStep.next(for: listing) == nil)
        #expect(ReaderStep.writer(for: listing) == nil)
        for route in [nil] + IdentityRoute.allCases.map(Optional.some) {
            #expect(ReaderStep.next(for: Self.listing(nil, route: route))
                == ReaderStep(note: "farcast did not say whether the instance has a reader", tone: .unsure))
        }
    }

    @Test("the writer's route in words, naming the provider-made secret and no ID")
    func writerLine() {
        let words: [IdentityRoute: String] = [
            .googleMadeKey: "writer: Google-made key (fallback 3)",
            .uploadedKey: "writer: uploaded key (fallback 2)",
            .publicKey: "writer: public key (fallback 1)",
            .certificate: "writer: certificate",
            .noRoute: "writer: none on this Mac",
            .unknown: "writer: a route this FarCast does not know",
        ]
        #expect(Set(words.keys) == Set(IdentityRoute.allCases))
        for (route, line) in words {
            #expect(ReaderStep.writer(for: Self.listing(.granted, route: .uploadedKey, writer: route)) == line)
        }
        #expect(ReaderStep.writer(for: Self.listing(.granted)) == nil)
    }

    @Test("a hostile name is drawn escaped in the command, as everything an instance names is")
    func escapedName() {
        let name = "at\u{202E}las\n"
        let step = ReaderStep.next(for: Self.listing(.notGranted, route: .uploadedKey, name: name))
        #expect(step?.command == "farcast reader grant \(Display.name(name))")
        #expect(step?.command?.unicodeScalars.contains("\u{202E}") == false)
        #expect(step?.command?.contains("\n") == false)
    }
}
