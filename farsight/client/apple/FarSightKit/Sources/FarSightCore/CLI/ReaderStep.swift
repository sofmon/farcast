/// What Settings' Check says of an instance's reader identity, which every
/// `world` reads its cluster as: where it stands and, for a terminal, the
/// next command, by the reader's state, the reader's route, whether this
/// Mac holds the writer and the anchor's grade (ADR 0024 M3b.12). Worked
/// out here, where every row is tested, and drawn by the app's view.
///
/// It names no command a FarCast of this build cannot run: a step a later
/// FarCast takes is said in words, never as a command. No ID, account or
/// email is in any of it: the listing carries none.
public struct ReaderStep: Sendable, Equatable {
    /// How the view draws the note.
    public enum Tone: Sendable, Equatable, CaseIterable {
        /// Nothing to do.
        case settled
        /// Something to do, said in the note and, where there is one, the
        /// command.
        case action
        /// farcast said something this build does not know, or nothing.
        case unsure
    }

    public var note: String
    /// The next command, for a terminal; nil where there is none to run.
    public var command: String?
    public var tone: Tone

    public init(note: String, command: String? = nil, tone: Tone) {
        self.note = note
        self.command = command
        self.tone = tone
    }

    /// The step for `listing`; nil where the listing has a problem, which
    /// the view says instead.
    public static func next(for listing: InstanceListing) -> ReaderStep? {
        guard listing.problem == nil else { return nil }
        let name = Display.name(listing.name)
        guard let state = listing.reader else {
            return ReaderStep(note: "farcast did not say whether the instance has a reader", tone: .unsure)
        }
        guard let identity = listing.identity else {
            return keyRoute(state, name)
        }
        switch identity.readerRoute {
        case .uploadedKey, .noRoute:
            return keyRoute(state, name)
        case .certificate:
            return certificateRoute(state, name, identity)
        case .publicKey, .googleMadeKey, .unknown:
            // No reader is on either of these, and a FarCast of this build
            // has no step for one.
            return unknownStep
        }
    }

    /// The writer's route, in words that name the provider-made secret
    /// where it is one, and no ID; nil where the listing has a problem or
    /// farcast did not say.
    public static func writer(for listing: InstanceListing) -> String? {
        guard listing.problem == nil, let route = listing.identity?.writerRoute else { return nil }
        return switch route {
        case .googleMadeKey: "writer: Google-made key (fallback 3)"
        case .uploadedKey: "writer: uploaded key (fallback 2)"
        case .publicKey: "writer: public key (fallback 1)"
        case .certificate: "writer: certificate"
        case .noRoute: "writer: none on this Mac"
        case .unknown: "writer: a route this FarCast does not know"
        }
    }

    private static let unknownStep = ReaderStep(note: "farcast names a reader step this FarCast does not know", tone: .unsure)

    /// The steps on the routes `install` and `reader init` write: a reader
    /// on an uploaded key, or none.
    private static func keyRoute(_ state: ReaderState, _ name: String) -> ReaderStep {
        switch state {
        case .granted:
            ReaderStep(note: "reader granted", tone: .settled)
        case .notGranted:
            ReaderStep(note: "reader recorded, not yet granted — in a terminal:", command: "farcast reader grant \(name)", tone: .action)
        case .notUploaded:
            ReaderStep(
                note: "its key id is not recorded — after the Cloud Shell script farcast reader init printed, in a terminal:",
                command: "farcast reader record \(name) --key-id <id>",
                tone: .action
            )
        case .keyMissing:
            // farcast reports a missing key before it looks at the key
            // id, and reader init refuses a recorded key id without
            // --rotate, which itself refuses when none is recorded.
            ReaderStep(
                note: "reader key missing, not on this Mac — copy reader.key from the Mac that made it, or in a terminal (without --rotate if its key id was never recorded):",
                command: "farcast reader init \(name) --rotate",
                tone: .action
            )
        case .none:
            ReaderStep(
                note: "no reader — in a terminal, then the Cloud Shell script it prints, reader record and reader grant:",
                command: "farcast reader init \(name)",
                tone: .action
            )
        case .unknown:
            ReaderStep(note: "farcast names a reader state this FarCast does not know", tone: .unsure)
        }
    }

    /// The steps for a reader on this Mac's certificate: `reader init` and
    /// `reader record` refuse it, and its keys are made when this Mac is
    /// enrolled. `reader grant` runs only where this Mac holds the writer.
    private static func certificateRoute(_ state: ReaderState, _ name: String, _ identity: InstanceIdentity) -> ReaderStep {
        switch state {
        case .keyMissing:
            return ReaderStep(
                note: "this Mac holds no reader keys for it; they are made when this Mac is enrolled, by a later FarCast",
                tone: .action
            )
        case .notGranted where identity.roles.contains(.writer):
            return ReaderStep(note: "reader enrolled, not yet granted — in a terminal:", command: "farcast reader grant \(name)", tone: .action)
        case .notGranted:
            return ReaderStep(note: "reader enrolled, not yet granted; reader grant runs on a Mac that holds the writer", tone: .action)
        case .granted:
            return switch identity.anchor {
            case .expiring:
                ReaderStep(note: "reader granted · this Mac's anchor ends within 45 days; a human paste renews it", tone: .action)
            case .expired:
                ReaderStep(note: "reader granted · this Mac's anchor has ended; a human paste renews it", tone: .action)
            case .ok, .noAnchor, .unknown:
                ReaderStep(note: "reader granted", tone: .settled)
            }
        case .none, .notUploaded, .unknown:
            return unknownStep
        }
    }
}
