/// A place for a copy of an instance's storage keys, and what was there as it
/// was looked at. Whoever holds the flow looks, and hands in what was found:
/// the flow has no file system.
///
/// It says what is so a moment before the copy, and is no promise: farcast
/// writes only a file that is not there yet, and refuses any other by itself.
public struct KeyCopyPlace: Sendable, Equatable {
    public enum Verdict: Sendable, Equatable, Hashable, CaseIterable {
        /// Nothing is there, and its folder is.
        case free
        /// Something is there. It is not opened, written over or deleted.
        case taken
        /// The folder it would be in is not there, or is no folder.
        case noFolder
        /// No path of a file: farcast would read it against a folder of its
        /// own, or nobody could read it back from a screen.
        case notAPath
    }

    public var path: String
    public var verdict: Verdict

    public init(path: String, verdict: Verdict) {
        self.path = path
        self.verdict = verdict
    }

    /// Looks at `path` and changes nothing there.
    public init(lookingAt path: String, probe: any FileProbe) {
        self.init(path: path, verdict: Self.verdict(path, probe))
    }

    private static func verdict(_ path: String, _ probe: any FileProbe) -> Verdict {
        guard let folder = ChildEnvironment.directory(of: path),
              !path.unicodeScalars.contains(where: { $0.properties.generalCategory == .control })
        else { return .notAPath }
        guard probe.entry(at: path) == .missing else { return .taken }
        guard case .directory = probe.entry(at: folder) else { return .noFolder }
        return .free
    }

    /// What the file is called unless the operator calls it something else:
    /// whose it is and what is in it, for whoever finds it years later.
    public static func suggestedName(for instance: String) -> String { "\(instance)-storage-keys.yaml" }
}

/// The page that saves a copy of one instance's storage keys: where it goes,
/// and what became of it. The passphrase is none of its values: it is typed
/// beside the flow and handed over beside the command.
public struct KeyCopy: Sendable, Equatable {
    public enum Outcome: Sendable, Equatable {
        /// farcast says that the whole of it is at the place it was asked for.
        case saved(at: String)
        /// No copy was made, and this is why.
        case notMade(InstallFailure)
        /// farcast was begun, and what it did cannot be told: a file at that
        /// place may be no copy.
        case unknown(InstallFailure, at: String)
    }

    /// Whose keys.
    public let name: String
    /// Where the next copy goes; nil until one is chosen, and again after
    /// every run: after one that failed, only another choice goes on.
    public private(set) var place: KeyCopyPlace?
    /// What became of the last run, until another place is chosen.
    public private(set) var outcome: Outcome?

    public init(of name: String) { self.name = name }

    mutating func choose(_ place: KeyCopyPlace) {
        self.place = place
        outcome = nil
    }

    /// Takes the end of the run that was to write `path`.
    mutating func end(_ reply: InstallReply, at path: String) {
        place = nil
        outcome = switch reply {
        case .copied(let at) where at == path: .saved(at: path)
        case .copied(let at): .unknown(Self.elsewhere(at, than: path), at: path)
        case .failed(let failure) where failure.kind != .answerUnread: .notMade(failure)
        case .failed(let failure): .unknown(failure, at: path)
        default: .unknown(InstallFailure(kind: .answerUnread, message: "farcast answered another question"), at: path)
        }
    }

    /// A copy that farcast says is somewhere else than it was asked to put it.
    /// Two spellings of one path that Unicode holds to be the same are the
    /// same file on a Mac's own disk, and Swift compares them so.
    static func elsewhere(_ answered: String, than asked: String) -> InstallFailure {
        InstallFailure(kind: .answerUnread, message: "farcast was asked to save the copy at \(asked), and says that it is at \(answered)")
    }

    /// Whether the keys of `name` may be copied, by what farcast last listed:
    /// an instance that has DataSphere, whose record can be read and has no
    /// pending entry beside it, and that no farcast is taking down or at work
    /// on. farcast would refuse most others, and one that is being removed is
    /// about to lose the keys.
    static func isOffered(_ name: String, in listing: InstallListing) -> Bool {
        let held = InstallStanding(name, in: listing)
        guard let record = held.record, held.entry == nil, InstanceName.isReadable(name) else { return false }
        return record.problem == nil && record.components[.storage] == true && record.status != .deleting && !record.busy
    }
}

/// The two boxes the passphrase of a copy is typed in, until both hold the
/// same one and it is handed over. They are the screen's and never the flow's,
/// and no description or mirror shows what is in them.
public struct PassphraseEntry: Sendable {
    /// What is still wrong with it, in the order it is put right.
    public enum State: Sendable, Equatable {
        case empty
        /// How many characters are missing.
        case tooShort(by: Int)
        case tooLong
        /// The second box holds the beginning of the first, or nothing.
        case notRepeated
        case different
        case ready
    }

    /// Something that may keep the operator from typing it again one day. It
    /// stops nothing.
    public enum Caution: Sendable, Equatable, Hashable, CaseIterable {
        /// A space nobody sees, at its beginning or its end.
        case edgeSpace
        /// A character beyond a plain keyboard's, which another keyboard may
        /// not have, or may write in other bytes.
        case unusual
    }

    public var typed = ""
    public var again = ""

    public init() {}

    public var state: State {
        guard !typed.isEmpty else { return .empty }
        do throws(Passphrase.Refusal) { _ = try Passphrase(typed) } catch {
            return error == .tooLong ? .tooLong : .tooShort(by: max(Passphrase.leastCharacters - typed.unicodeScalars.count, 1))
        }
        // By their scalars: Swift holds two spellings of an accent to be the
        // same, and farcast locks with the one it is given.
        let first = Array(typed.unicodeScalars), second = Array(again.unicodeScalars)
        guard first != second else { return .ready }
        return first.starts(with: second) ? .notRepeated : .different
    }

    /// The passphrase, once both boxes hold the same one that farcast takes.
    public var passphrase: Passphrase? { state == .ready ? try? Passphrase(typed) : nil }

    public var cautions: [Caution] {
        Caution.allCases.filter { caution in
            switch caution {
            case .edgeSpace: typed.first?.isWhitespace == true || typed.last?.isWhitespace == true
            case .unusual: typed.unicodeScalars.contains { !(" "..."~").contains($0) }
            }
        }
    }
}

extension PassphraseEntry: CustomStringConvertible, CustomDebugStringConvertible, CustomReflectable {
    public var description: String { "the boxes of a passphrase (not shown)" }
    public var debugDescription: String { description }
    public var customMirror: Mirror { Mirror(self, children: []) }
}
