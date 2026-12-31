/// The three lines a human carries by hand between Cloud Shell or one
/// machine and the installer on another (ADR 0024 M3b.6): the setup line, the
/// device-coordinates line and the device line. Each is a versioned tag, then
/// its fields, one space between each, `-` for a value the line does not
/// have where it may lack one.
///
/// This is Go's parser and checks (farsight/cli/internal/setupblock,
/// lines.go), ported, and nothing else: no renderer, and no words. A
/// refusal is its three codes, the kind of line, the field and the reason,
/// each equal to Go's, so the install wizard's key drop can say which field
/// is wrong without running farcast. The CLI's vectors
/// (`coordinates/lines.json`) hold the two to one another, every case. It
/// works on the line's bytes, never its characters: CR LF is one Swift
/// `Character`, and Go reads bytes.
///
/// `answer` is what farcast's own reader of its stdin does with a paste
/// (cli/installsetup.go): a setup line that a terminal broke is put together
/// again. `coordinates/joined.json` holds the two to one another.
public enum SetupLines {
    /// What stands for a value the line does not have.
    public static let absentField = "-"

    /// The setup line's values, "" for a field the line gives as absent.
    /// Exactly three patterns of the pool and the providers are a setup
    /// line's: all three present; the pool and the reader's provider present
    /// and the writer's absent; and all three absent.
    public struct SetupLine: Sendable, Equatable, Hashable {
        public var project: String
        public var number: String
        public var pool: String
        public var readerProvider: String
        public var writerProvider: String
        public var readerAccount: String
        public var writerAccount: String
        public var nodeAccount: String

        public init(
            project: String = "", number: String = "", pool: String = "",
            readerProvider: String = "", writerProvider: String = "",
            readerAccount: String = "", writerAccount: String = "", nodeAccount: String = ""
        ) {
            self.project = project
            self.number = number
            self.pool = pool
            self.readerProvider = readerProvider
            self.writerProvider = writerProvider
            self.readerAccount = readerAccount
            self.writerAccount = writerAccount
            self.nodeAccount = nodeAccount
        }
    }

    /// The device-coordinates line's values: every field present.
    public struct DeviceCoordinates: Sendable, Equatable, Hashable {
        public var project: String
        public var number: String
        public var pool: String
        public var readerAccount: String
        public var writerAccount: String
        public var nodeAccount: String
        public var region: String
        public var cluster: String

        public init(
            project: String = "", number: String = "", pool: String = "",
            readerAccount: String = "", writerAccount: String = "", nodeAccount: String = "",
            region: String = "", cluster: String = ""
        ) {
            self.project = project
            self.number = number
            self.pool = pool
            self.readerAccount = readerAccount
            self.writerAccount = writerAccount
            self.nodeAccount = nodeAccount
            self.region = region
            self.cluster = cluster
        }
    }

    /// The device line's values: `writerProvider` "" on a reader-only
    /// device, every other field present.
    public struct DeviceLine: Sendable, Equatable, Hashable {
        public var pool: String
        public var readerProvider: String
        public var writerProvider: String

        public init(pool: String = "", readerProvider: String = "", writerProvider: String = "") {
            self.pool = pool
            self.readerProvider = readerProvider
            self.writerProvider = writerProvider
        }
    }

    /// Reads a setup line: its tag and nine fields, each in its shape, the
    /// pool and the providers in one of `SetupLine`'s three patterns, the
    /// providers two IDs and the accounts three.
    public static func parseSetupLine(_ line: String) throws(SetupLineFailure) -> SetupLine {
        let v = try split(line, .setup)
        let s = SetupLine(
            project: v[0], number: v[1], pool: v[2], readerProvider: v[3], writerProvider: v[4],
            readerAccount: v[5], writerAccount: v[6], nodeAccount: v[7]
        )
        if let fault = check(s, number: .needed) { throw refuse(.setup, fault) }
        return s
    }

    /// Reads a device-coordinates line: its tag and nine fields, each in its
    /// shape and none absent, the accounts three IDs.
    public static func parseDeviceCoordinates(_ line: String) throws(SetupLineFailure) -> DeviceCoordinates {
        let v = try split(line, .deviceCoordinates)
        let c = DeviceCoordinates(
            project: v[0], number: v[1], pool: v[2], readerAccount: v[3], writerAccount: v[4],
            nodeAccount: v[5], region: v[6], cluster: v[7]
        )
        let sl = slots(c)
        if let fault = firstFault(sl) ?? repeated(sl[3], sl[4], sl[5]) { throw refuse(.deviceCoordinates, fault) }
        return c
    }

    /// Reads a device line: its tag and four fields, each in its shape, the
    /// writer's provider alone may be absent, and the providers two IDs.
    public static func parseDeviceLine(_ line: String) throws(SetupLineFailure) -> DeviceLine {
        let v = try split(line, .device)
        let d = DeviceLine(pool: v[0], readerProvider: v[1], writerProvider: v[2])
        let sl = slots(d)
        if let fault = firstFault(sl) ?? repeated(sl[1], sl[2]) { throw refuse(.device, fault) }
        return d
    }

    /// Reads a setup line as `parseSetupLine` does, then requires each of
    /// its fields but the number to equal `want`'s, "" in `want` meaning
    /// that field must be absent; a field that differs is refused as a
    /// mismatch, the first in the line's order. `want`'s number must be "",
    /// and its other fields as a setup line's: otherwise the failure is
    /// `.input`, a caller's bug, and the line is not read.
    public static func checkSetupLine(_ line: String, want: SetupLine) throws(SetupLineFailure) -> SetupLine {
        guard want.number.isEmpty, check(want, number: .optional) == nil else { throw .input }
        let got = try parseSetupLine(line)
        let pairs: [(SetupLineField, String, String)] = [
            (.project, got.project, want.project),
            (.pool, got.pool, want.pool),
            (.readerProvider, got.readerProvider, want.readerProvider),
            (.writerProvider, got.writerProvider, want.writerProvider),
            (.readerAccount, got.readerAccount, want.readerAccount),
            (.writerAccount, got.writerAccount, want.writerAccount),
            (.nodeAccount, got.nodeAccount, want.nodeAccount),
        ]
        for (field, value, expected) in pairs where !same(value, expected) {
            throw .line(SetupLineError(line: .setup, field: field, reason: .mismatch))
        }
        return got
    }

    /// Reads a device line as `parseDeviceLine` does, then requires its pool
    /// to be `pool`, the instance's. `pool` must be a pool's ID: otherwise
    /// the failure is `.input`, a caller's bug, and the line is not read.
    public static func checkDeviceLine(_ line: String, pool: String) throws(SetupLineFailure) -> DeviceLine {
        guard matches(.longID, pool) else { throw .input }
        let got = try parseDeviceLine(line)
        guard same(got.pool, pool) else {
            throw .line(SetupLineError(line: .device, field: .pool, reason: .mismatch))
        }
        return got
    }

    // MARK: - A line that a human pastes back

    /// The most bytes of an answer that are read, farcast's own bound on its
    /// stdin. A setup line is under 300 bytes, and a copy of one that is
    /// broken into pieces and indented is far under this.
    public static let maxAnswerBytes = 4 << 10

    /// What a human pasted back for a setup, held to `want` as farcast holds
    /// its stdin: the line that farcast is to be given, and the project's
    /// number that it names. White space around the answer is dropped, and a
    /// setup line that a terminal broke, into any number of pieces, is put
    /// together again. Where `verified` is not "", the number must be that
    /// one. The project's number alone is an answer only where
    /// `takesBareNumber` says so, and is then the line too.
    ///
    /// A refusal is Go's. `.input` is `want`'s own fault, as it is for
    /// `checkSetupLine`.
    public static func answer(
        _ text: String, want: SetupLine, verified: String = "", takesBareNumber: Bool = false
    ) throws(SetupLineFailure) -> (line: String, number: String) {
        if text.utf8.count > maxAnswerBytes { throw refuse(.setup, .line, .shape) }
        do throws(SetupLineFailure) {
            return try check(answer: text, want: want, verified: verified, takesBareNumber: takesBareNumber)
        } catch {
            guard let broken = BrokenLine(want), broken.starts(text) else { throw error }
            return try check(answer: broken.whole(text), want: want, verified: verified, takesBareNumber: takesBareNumber)
        }
    }

    /// Go's `checkAnswer`: the answer as it stands, with nothing joined.
    private static func check(
        answer: String, want: SetupLine, verified: String, takesBareNumber: Bool
    ) throws(SetupLineFailure) -> (line: String, number: String) {
        let line = trimmed(answer)
        let number: String
        if matches(.number, line) {
            // Without the line's other fields it proves no setup.
            guard takesBareNumber else { throw refuse(.setup, .fields, .count) }
            number = line
        } else {
            number = try checkSetupLine(line, want: want).number
        }
        if !verified.isEmpty, !same(number, verified) { throw refuse(.setup, .number, .mismatch) }
        return (line, number)
    }

    /// The one setup line that `want` takes, as Go's `brokenLine` joins it.
    /// The line is rebuilt from the values that this install has drawn:
    /// nothing but the number is taken from the paste.
    private struct BrokenLine {
        /// The line's nine fields. The first is the tag, and the third is the
        /// number's place, the one that is not known before the line comes.
        let fields: [String]

        /// Nil where `want` is no setup line's: every line is refused against
        /// it anyway.
        init?(_ want: SetupLine) {
            guard SetupLines.check(want, number: .optional) == nil else { return nil }
            fields = [SetupLineKind.setup.tag] + [
                want.project, "", want.pool, want.readerProvider, want.writerProvider,
                want.readerAccount, want.writerAccount, want.nodeAccount,
            ].map { $0.isEmpty ? absentField : $0 }
        }

        /// Whether the answer begins with the line's tag as a word of its
        /// own. Anything else is not joined.
        func starts(_ answer: String) -> Bool {
            SetupLines.words(answer).first.map { same($0, fields[0]) } ?? false
        }

        /// The number in `text`, a line after its tag with no white space
        /// left; nil unless the text is the whole line and nothing else. The
        /// field after the number begins with a letter or is absent, never
        /// with a digit, so where the number ends is never in doubt.
        func match(_ text: String) -> String? {
            let bytes = Array(text.utf8), project = fields[1].utf8
            guard bytes.starts(with: project) else { return nil }
            let rest = bytes.dropFirst(project.count)
            let number = String(decoding: rest.prefix { (UInt8(ascii: "0")...UInt8(ascii: "9")).contains($0) }, as: UTF8.self)
            guard matches(.number, number), rest.dropFirst(number.utf8.count).elementsEqual(fields[3...].joined().utf8) else { return nil }
            return number
        }

        /// The line with `number` in its place, its fields one space apart.
        func line(number: String) -> String {
            var line = fields
            line[2] = number
            return line.joined(separator: " ")
        }

        /// What `answer` comes to: the line put together again, or its words
        /// one space apart, for the check to refuse. A break only adds white
        /// space, so a broken line of this install's has more words than a
        /// line has fields, or is whole as it stands. One of as many words or
        /// fewer is not joined: that could move a digit from one field to the
        /// next, and make another project's line this one's.
        func whole(_ answer: String) -> String {
            let words = SetupLines.words(answer)
            if words.count > fields.count, let number = match(words.dropFirst().joined()) { return line(number: number) }
            return words.joined(separator: " ")
        }
    }

    /// Go's `strings.TrimSpace`.
    static func trimmed(_ text: String) -> String {
        let scalars = text.unicodeScalars
        guard let first = scalars.firstIndex(where: { !isSpace($0) }), let last = scalars.lastIndex(where: { !isSpace($0) }) else { return "" }
        return String(scalars[first...last])
    }

    /// Go's `strings.Fields`.
    static func words(_ text: String) -> [String] {
        text.unicodeScalars.split(whereSeparator: isSpace).map { String($0) }
    }

    /// Go's `unicode.IsSpace`: Unicode's White_Space, of one scalar and never
    /// of a character, since CR LF is one Swift `Character`.
    static func isSpace(_ scalar: Unicode.Scalar) -> Bool { scalar.properties.isWhitespace }

    // MARK: - Splitting

    /// The line's values after its tag, "" for an absent one, read as Go
    /// reads it: one trailing LF removed; then any byte outside 0x20 to
    /// 0x7e refused; the fields split on single spaces, so an empty field is
    /// refused; the tag the kind's; the count exact.
    static func split(_ line: String, _ kind: SetupLineKind) throws(SetupLineFailure) -> [String] {
        var bytes = Array(line.utf8)
        if bytes.last == 0x0A { bytes.removeLast() }
        if bytes.isEmpty { throw refuse(kind, .line, .absent) }
        if bytes.contains(where: { $0 < 0x20 || $0 > 0x7E }) { throw refuse(kind, .line, .shape) }
        let fields = bytes.split(separator: 0x20, omittingEmptySubsequences: false)
        if fields.contains(where: \.isEmpty) { throw refuse(kind, .fields, .shape) }
        let tag = fields[0]
        if !tag.elementsEqual(kind.tag.utf8) {
            if SetupLineKind.allCases.contains(where: { tag.elementsEqual($0.tag.utf8) }) {
                throw refuse(kind, .tag, .otherLine)
            }
            throw refuse(kind, .tag, .shape)
        }
        if fields.count != kind.fieldCount { throw refuse(kind, .fields, .count) }
        return fields.dropFirst().map { field in
            let value = String(decoding: field, as: UTF8.self)
            return same(value, absentField) ? "" : value
        }
    }

    // MARK: - Fields

    /// Whether a slot holds a value.
    enum Presence {
        /// A value, never absent.
        case needed
        /// A value, or absent.
        case optional
        /// Absent.
        case never
    }

    /// The shapes a value must have, Go's regular expressions as byte
    /// predicates.
    enum Shape {
        /// `^[a-z][a-z0-9-]{4,28}[a-z0-9]$`
        case project
        /// `^[a-z][a-z0-9]{31}$`
        case longID
        /// `^[a-z][a-z0-9]{29}$`
        case shortID
        /// `^[0-9]{1,20}$`
        case number
        /// `^[a-z]+-[a-z]+[0-9]{1,2}$`, at most 40 bytes (`maxRegion`).
        case region
        /// `^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$`
        case cluster
    }

    /// The longest region a line takes, in bytes.
    static let maxRegion = 40

    /// One field of a line's values, and what it may hold.
    struct Slot {
        var field: SetupLineField
        var value: String
        var shape: Shape
        /// The longest value in bytes; 0: the shape bounds it.
        var max = 0
        var presence: Presence
    }

    /// A field refused, and why.
    struct Fault: Equatable {
        var field: SetupLineField
        var reason: SetupLineReason
    }

    static func matches(_ shape: Shape, _ value: String) -> Bool {
        let b = Array(value.utf8)
        func lower(_ c: UInt8) -> Bool { c >= UInt8(ascii: "a") && c <= UInt8(ascii: "z") }
        func digit(_ c: UInt8) -> Bool { c >= UInt8(ascii: "0") && c <= UInt8(ascii: "9") }
        func dash(_ c: UInt8) -> Bool { c == UInt8(ascii: "-") }
        switch shape {
        case .project:
            guard (6...30).contains(b.count), let first = b.first, let last = b.last else { return false }
            return lower(first) && (lower(last) || digit(last)) && b.dropFirst().dropLast().allSatisfy { lower($0) || digit($0) || dash($0) }
        case .longID, .shortID:
            guard b.count == (shape == .longID ? 32 : 30), let first = b.first else { return false }
            return lower(first) && b.dropFirst().allSatisfy { lower($0) || digit($0) }
        case .number:
            return (1...20).contains(b.count) && b.allSatisfy(digit)
        case .region:
            // Letters, a -, letters, then one or two digits and nothing
            // more: each run's class is not the next one's, so reading each
            // run whole is the expression's only match.
            var i = 0
            func run(_ test: (UInt8) -> Bool) -> Int {
                let start = i
                while i < b.count, test(b[i]) { i += 1 }
                return i - start
            }
            guard run(lower) >= 1, i < b.count, dash(b[i]) else { return false }
            i += 1
            guard run(lower) >= 1 else { return false }
            let digits = run(digit)
            return (1...2).contains(digits) && i == b.count
        case .cluster:
            guard (1...40).contains(b.count), let first = b.first, let last = b.last, lower(first) else { return false }
            guard b.count > 1 else { return true }
            return (lower(last) || digit(last)) && b.dropFirst().dropLast().allSatisfy { lower($0) || digit($0) || dash($0) }
        }
    }

    /// The first slot that is absent where it is needed, present where it
    /// is never, or out of its shape; nil when there is none.
    static func firstFault(_ slots: [Slot]) -> Fault? {
        for s in slots {
            if s.value.isEmpty {
                if s.presence == .needed { return Fault(field: s.field, reason: .absent) }
                continue
            }
            if s.presence == .never { return Fault(field: s.field, reason: .present) }
            if !matches(s.shape, s.value) || (s.max > 0 && s.value.utf8.count > s.max) {
                return Fault(field: s.field, reason: .shape)
            }
        }
        return nil
    }

    /// The first slot whose value an earlier one holds too; nil when there
    /// is none. Absent values are not compared.
    static func repeated(_ slots: Slot...) -> Fault? {
        for j in slots.indices {
            for i in slots.indices where i < j {
                if !slots[j].value.isEmpty, same(slots[j].value, slots[i].value) {
                    return Fault(field: slots[j].field, reason: .duplicate)
                }
            }
        }
        return nil
    }

    /// Byte for byte, as Go compares strings: never Swift's canonical
    /// equivalence.
    static func same(_ a: String, _ b: String) -> Bool {
        a.utf8.elementsEqual(b.utf8)
    }

    /// A setup line's fields in the line's order; `number` is the number's
    /// presence (a check's `want` has none).
    static func slots(_ s: SetupLine, number: Presence) -> [Slot] {
        let providers: Presence = s.pool.isEmpty ? .never : .needed
        let writer: Presence = s.pool.isEmpty ? .never : .optional
        return [
            Slot(field: .project, value: s.project, shape: .project, presence: .needed),
            Slot(field: .number, value: s.number, shape: .number, presence: number),
            Slot(field: .pool, value: s.pool, shape: .longID, presence: .optional),
            Slot(field: .readerProvider, value: s.readerProvider, shape: .longID, presence: providers),
            Slot(field: .writerProvider, value: s.writerProvider, shape: .longID, presence: writer),
            Slot(field: .readerAccount, value: s.readerAccount, shape: .shortID, presence: .needed),
            Slot(field: .writerAccount, value: s.writerAccount, shape: .shortID, presence: .needed),
            Slot(field: .nodeAccount, value: s.nodeAccount, shape: .shortID, presence: .needed),
        ]
    }

    /// The first fault of a setup line: a field's, then the two providers
    /// one ID, then two accounts one ID.
    static func check(_ s: SetupLine, number: Presence) -> Fault? {
        let sl = slots(s, number: number)
        return firstFault(sl) ?? repeated(sl[3], sl[4]) ?? repeated(sl[5], sl[6], sl[7])
    }

    static func slots(_ c: DeviceCoordinates) -> [Slot] {
        [
            Slot(field: .project, value: c.project, shape: .project, presence: .needed),
            Slot(field: .number, value: c.number, shape: .number, presence: .needed),
            Slot(field: .pool, value: c.pool, shape: .longID, presence: .needed),
            Slot(field: .readerAccount, value: c.readerAccount, shape: .shortID, presence: .needed),
            Slot(field: .writerAccount, value: c.writerAccount, shape: .shortID, presence: .needed),
            Slot(field: .nodeAccount, value: c.nodeAccount, shape: .shortID, presence: .needed),
            Slot(field: .region, value: c.region, shape: .region, max: maxRegion, presence: .needed),
            Slot(field: .cluster, value: c.cluster, shape: .cluster, presence: .needed),
        ]
    }

    static func slots(_ d: DeviceLine) -> [Slot] {
        [
            Slot(field: .pool, value: d.pool, shape: .longID, presence: .needed),
            Slot(field: .readerProvider, value: d.readerProvider, shape: .longID, presence: .needed),
            Slot(field: .writerProvider, value: d.writerProvider, shape: .longID, presence: .optional),
        ]
    }

    static func refuse(_ kind: SetupLineKind, _ field: SetupLineField, _ reason: SetupLineReason) -> SetupLineFailure {
        .line(SetupLineError(line: kind, field: field, reason: reason))
    }

    static func refuse(_ kind: SetupLineKind, _ fault: Fault) -> SetupLineFailure {
        refuse(kind, fault.field, fault.reason)
    }
}

/// A kind of line, its raw value Go's name for it in a refusal.
public enum SetupLineKind: String, Sendable, Equatable, Hashable, CaseIterable {
    case setup = "setup"
    case deviceCoordinates = "device-coordinates"
    case device = "device"

    /// The tag the line opens with.
    public var tag: String {
        switch self {
        case .setup: "s1"
        case .deviceCoordinates: "c1"
        case .device: "d1"
        }
    }

    /// How many fields the line holds, its tag first.
    public var fieldCount: Int {
        switch self {
        case .setup, .deviceCoordinates: 9
        case .device: 4
        }
    }
}

/// A field a refusal names: the line as a whole, its tag, its fields as a
/// whole, or a value by its key, each raw value Go's code.
public enum SetupLineField: String, Sendable, Equatable, Hashable, CaseIterable {
    case line = "line"
    case tag = "tag"
    case fields = "fields"
    case project = "project"
    case number = "number"
    case pool = "pool"
    case readerProvider = "reader_provider"
    case writerProvider = "writer_provider"
    case readerAccount = "reader_account"
    case writerAccount = "writer_account"
    case nodeAccount = "node_account"
    case region = "region"
    case cluster = "cluster"
}

/// Why a field is refused, each raw value Go's code: not its shape; not the
/// kind's number of fields; absent where the line needs it, or the line
/// empty; present where the line needs it absent; the same ID as an earlier
/// field; not the value a check expects; another kind of line's tag.
public enum SetupLineReason: String, Sendable, Equatable, Hashable, CaseIterable {
    case shape = "shape"
    case count = "count"
    case absent = "absent"
    case present = "present"
    case duplicate = "duplicate"
    case mismatch = "mismatch"
    case otherLine = "other_line"
}

/// A pasted line's refusal: the kind of line asked for, the field and why,
/// never the line or a value.
public struct SetupLineError: Error, Sendable, Equatable, Hashable {
    public var line: SetupLineKind
    public var field: SetupLineField
    public var reason: SetupLineReason

    public init(line: SetupLineKind, field: SetupLineField, reason: SetupLineReason) {
        self.line = line
        self.field = field
        self.reason = reason
    }
}

/// Why a parse or a check failed: the line refused, or a check's own input
/// not one it takes, a caller's bug, which no vector carries.
public enum SetupLineFailure: Error, Sendable, Equatable, Hashable {
    case line(SetupLineError)
    case input
}
