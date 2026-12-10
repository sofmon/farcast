import Foundation

/// FarCast's four components in one instance, as its FarCast button says
/// them (the spec's §3.5 and §3.6): a dot for each, the signals ranked by
/// urgency, and the words the tooltip, VoiceOver, ⌘K, the context menu and
/// the sheet's title row use. It also holds what each card lifts on the
/// map while it is targeted (§4.7), computed once.
///
/// A value of the snapshot alone. It invents no alert: a component's alert
/// is the CLI's, and its state is the one the read gave, but for Shrike,
/// whose current observed watch on FatLine is itself the evidence that it
/// runs, as `SystemSummary` reads it.
public struct SystemGlance: Sendable, Equatable {
    /// The order of the dots, the cards, the context menu and every list:
    /// TechnoCore, DataSphere, FatLine, Shrike. Never `SystemRole.allCases`,
    /// whose order is kernel, monitor, boundary, storage.
    public static let order: [SystemRole] = [.kernel, .storage, .boundary, .monitor]

    /// TechnoCore, DataSphere, FatLine, Shrike.
    public static func name(_ role: SystemRole) -> String {
        SystemComponent.all.first { $0.role == role }?.name ?? role.rawValue
    }

    /// What the component is: "kernel · cost and resources", "storage and
    /// keys", "network boundary", "traffic monitor".
    public static func roleLine(_ role: SystemRole) -> String {
        SystemComponent.all.first { $0.role == role }?.summary ?? ""
    }

    /// The component's symbol, on its badge, its card, in ⌘K and in the
    /// context menu.
    public static func symbol(_ role: SystemRole) -> String {
        switch role {
        case .kernel: "cpu"
        case .storage: "cylinder.split.1x2"
        case .boundary: "shield.lefthalf.filled"
        case .monitor: "eye"
        }
    }

    /// The sections a component's own figures come from. The shared `read`
    /// and `apps` sections are the instance chip's to say.
    public static func ownSections(_ role: SystemRole) -> [SectionProblem.Section] {
        switch role {
        case .kernel: [.record, .spend, .figures]
        case .storage: [.seal]
        case .boundary: [.network, .policy]
        case .monitor: [.network]
        }
    }

    /// A meaning, never a colour: the UI maps each to its palette's.
    public enum Tone: Sendable, Equatable, Hashable {
        case running
        case warning
        case critical
        case stopped
        case secondary
    }

    public enum DotShape: Sendable, Equatable, Hashable {
        case filled
        /// A 1.5 pt ring.
        case hollow
        /// A dashed ring: the state was not read.
        case dashed
    }

    public struct Dot: Sendable, Equatable {
        public let role: SystemRole
        public let shape: DotShape
        public let tone: Tone
        /// A section of the component's own was not read: an extra warning
        /// ring round the dot.
        public let ownSectionNotRead: Bool
    }

    /// A fact the instance chip can say itself, so the button's phrase skips
    /// it rather than say it twice in one row.
    public enum ChipFact: Sendable, Equatable, Hashable {
        case atFloor
        case checkpointStale
    }

    /// One thing the button may say, ranked: 1 is the most urgent.
    public struct Signal: Sendable, Equatable {
        public let rank: Int
        /// The component it is about.
        public let role: SystemRole
        public let phrase: String
        public let tone: Tone
        /// The SF Symbol drawn before the phrase; nil for none.
        public let symbol: String?
        /// The button's outline while this is the top signal; nil leaves the
        /// resting one.
        public let outline: Tone?
        /// The chip fact that says the same, when the chip can say it.
        public let chipFact: ChipFact?
    }

    public struct Component: Sendable, Equatable {
        public let role: SystemRole
        /// Its app in the instance's system group; nil when the world has
        /// none in this role.
        public let appID: String?
        /// Its state as the button draws it: Shrike's by its evidence, so
        /// `running` while it watches whatever its state says; `unknown` when
        /// the world has no app in this role.
        public let state: AppState
        public let ready: Int?
        public let desired: Int?
        /// The alerts about it, critical first, then in the snapshot's order.
        public let alerts: [WorldAlert]
        /// Shrike only: a current observed watch on FatLine from it, in a
        /// network section read now.
        public let watching: Bool
        /// The phrase of its own top signal from an alert, else its state in
        /// words: "storage sealed", "running", "watching", "stopped". For ⌘K
        /// and the context menu, after its name.
        public let word: String
    }

    /// What the button says beside a chip that already says some facts.
    public struct Said: Sendable, Equatable {
        /// The first signal the chip does not already say.
        public let phrase: Signal?
        /// How many further signals stand behind it, the chip's not counted.
        public let plusN: Int
        /// The top signal's outline, a skipped one's included.
        public let outline: Tone?
        /// The component whose dot becomes the badge when the phrase is not
        /// drawn: the top signal's, for ranks 1 to 5.
        public let badge: SystemRole?
        /// The top signal's tone, for ranks 1 to 5.
        public let worst: Tone?
    }

    /// What a card lifts on the map while it is targeted or hovered.
    public struct Lifts: Sendable, Equatable {
        /// Connection ids.
        public let lines: Set<String>
        /// App ids, outlined in stopped grey.
        public let apps: Set<String>

        public static let empty = Lifts(lines: [], apps: [])

        public init(lines: Set<String>, apps: Set<String>) {
            self.lines = lines
            self.apps = apps
        }
    }

    public let instanceID: String
    /// The fixture, or an instance with a read time. An instance never read
    /// has four dashed dots and no signal.
    public let wasRead: Bool
    /// In `order`.
    public let components: [Component]
    /// In `order`.
    public let dots: [Dot]
    /// Sorted by rank, then by `order`.
    public let signals: [Signal]
    public let lifts: [SystemRole: Lifts]
    /// Each component's state in words, alerted ones first by their first
    /// alert's title: the tooltip's middle.
    public let states: String

    public init(instanceID: String, world: World, index: WorldIndex) {
        self.instanceID = instanceID
        let instance = index.instances[instanceID]
        let wasRead = instance.map { world.source == .fixture || $0.readAt != nil } ?? false
        self.wasRead = wasRead
        func failed(_ section: SectionProblem.Section) -> Bool {
            instance?.problem(in: section) != nil
        }
        // What says how things stand now is not read once the latest read
        // failed: the snapshot kept is older than that (`SystemSummary`).
        let readFailed = failed(.read)
        func readNow(_ section: SectionProblem.Section) -> Bool {
            wasRead && !failed(section) && !readFailed
        }
        let networkReadNow = readNow(.network)
        let lines = world.connections.filter { index.instanceID(of: $0) == instanceID }

        // The components, each with its alerts and its state.
        struct Read {
            let role: SystemRole
            let appID: String?
            let state: AppState
            let ready: Int?
            let desired: Int?
            let alerts: [WorldAlert]
            let watching: Bool
        }
        let reads: [Read] = Self.order.map { role in
            let app = index.systemApp(role, in: instanceID)
            let mine = app.map { app in world.alerts.filter { $0.subject == .app(app.id) } } ?? []
            let watching = role == .monitor && networkReadNow && app.map { app in
                lines.contains { $0.kind == .watch && $0.evidence == .observed && !$0.isStale && $0.from == .app(app.id) }
            } == true
            return Read(
                role: role,
                appID: app?.id,
                state: watching ? .running : app?.state ?? .unknown,
                ready: app?.ready,
                desired: app?.desired,
                alerts: mine.filter { $0.severity == .critical } + mine.filter { $0.severity != .critical },
                watching: watching
            )
        }

        // The dots (§3.5).
        dots = reads.map { read in
            guard wasRead else {
                return Dot(role: read.role, shape: .dashed, tone: .secondary, ownSectionNotRead: false)
            }
            let ring = Self.ownSections(read.role).contains(where: failed)
            let (shape, tone): (DotShape, Tone) = if let alert = read.alerts.first {
                (.filled, Self.tone(alert.severity))
            } else {
                switch read.state {
                case .running where read.role == .monitor && networkReadNow && !read.watching: (.hollow, .running)
                case .running: (.filled, .running)
                case .starting: (.filled, .warning)
                case .stopped: (.filled, .stopped)
                case .notDeployed: (.hollow, .stopped)
                case .unknown: (.dashed, .secondary)
                }
            }
            return Dot(role: read.role, shape: shape, tone: tone, ownSectionNotRead: ring)
        }

        // The signals (§3.6), none for an instance never read. Each
        // remembers whether an alert raised it: a component's word is the
        // phrase of its own top alert's signal, else its state word, so the
        // menu, which puts the name first, never says the name twice.
        var raised: [(signal: Signal, fromAlert: Bool)] = []
        func raise(
            _ rank: Int, _ role: SystemRole, _ phrase: String, _ tone: Tone, _ symbol: String?, _ outline: Tone?,
            _ chipFact: ChipFact? = nil, fromAlert: Bool = false
        ) {
            let signal = Signal(rank: rank, role: role, phrase: phrase, tone: tone, symbol: symbol, outline: outline, chipFact: chipFact)
            raised.append((signal, fromAlert))
        }
        if wasRead {
            for read in reads {
                let role = read.role, name = Self.name(role)
                var unmetered: [WorldAlert] = []
                for alert in read.alerts {
                    switch (alert.kind, role) {
                    case (.sealed, .storage):
                        let phrase = Self.sealScope(alert.title).map { "storage sealed on \($0.n) of \($0.of)" } ?? "storage sealed"
                        raise(1, role, phrase, .critical, "lock.fill", .critical, fromAlert: true)
                    case (.atFloor, .kernel):
                        raise(1, role, "at the floor", .critical, "arrow.down.to.line", .critical, .atFloor, fromAlert: true)
                    case (.checkpointStale, .kernel):
                        raise(1, role, "checkpoint stale", .critical, "clock.badge.exclamationmark", .critical, .checkpointStale, fromAlert: true)
                    case (.unattributedDenials, .boundary):
                        // No number: the CLI's count is "at least".
                        raise(3, role, "refusals not tied to an app", .warning, "xmark.shield.fill", .warning, fromAlert: true)
                    case (.hostsOmitted, .boundary):
                        let count = Self.firstInteger(alert.title)
                        raise(3, role, count.map { "\(Plural.count($0, "host", "hosts")) not drawn" } ?? "hosts not drawn", .warning, "ellipsis.circle.fill", .warning, fromAlert: true)
                    case (.unmeteredNamespace, .kernel):
                        unmetered.append(alert)
                    default:
                        let tone = Self.tone(alert.severity)
                        raise(3, role, Self.cut(Display.message(alert.title), to: 28), tone, "exclamationmark.triangle.fill", tone, fromAlert: true)
                    }
                }
                if let first = unmetered.first {
                    let word = first.title.split(separator: " ", maxSplits: 1).first.map { Display.name(String($0)) }
                    let phrase = unmetered.count > 1 ? "\(unmetered.count) namespaces not metered" : "\(word ?? "a namespace") not metered"
                    raise(3, role, phrase, .warning, "eye.slash.fill", .warning, fromAlert: true)
                }
                switch read.state {
                case .stopped where role == .monitor:
                    raise(4, role, "Shrike stopped", .warning, "pause.circle", .warning)
                case .stopped:
                    raise(2, role, "\(name) stopped", .critical, "pause.circle", .critical)
                case .starting:
                    let phrase = if let ready = read.ready, let desired = read.desired {
                        "\(name) starting · \(ready) of \(desired) ready"
                    } else {
                        "\(name) starting"
                    }
                    raise(5, role, phrase, .warning, "hourglass", .warning)
                case .running where role == .monitor && networkReadNow && !read.watching:
                    raise(7, role, "Shrike not watching", .secondary, nil, nil)
                case .notDeployed:
                    raise(8, role, "\(name) not deployed", .secondary, "circle.dashed", nil)
                case .unknown where reads.contains(where: { $0.state != .unknown }):
                    raise(9, role, "\(name) state not read", .secondary, nil, nil)
                case .running, .unknown:
                    break
                }
            }
            // Own sections not read, in a read that otherwise worked: one
            // signal, on the first component in order that owns one.
            if !readFailed {
                let unread = [SectionProblem.Section.network, .policy, .seal].filter(failed)
                if let owner = Self.order.first(where: { role in Self.ownSections(role).contains { unread.contains($0) } }) {
                    let phrase = unread.count > 1 ? "\(unread.count) sections not read" : "\(unread[0].rawValue) not read"
                    raise(6, owner, phrase, .secondary, nil, nil)
                }
            }
        }
        // By rank, then in dot order, then as raised: a component's alerts
        // keep their order.
        let sorted = raised.enumerated().sorted { a, b in
            let left = (a.element.signal.rank, Self.position(a.element.signal.role), a.offset)
            let right = (b.element.signal.rank, Self.position(b.element.signal.role), b.offset)
            return left < right
        }.map(\.element)
        signals = sorted.map(\.signal)

        // The words.
        func stateWord(_ read: Read) -> String {
            switch read.state {
            case .stopped: return "stopped"
            case .starting:
                if let ready = read.ready, let desired = read.desired { return "starting, \(ready) of \(desired) ready" }
                return "starting"
            case .notDeployed: return "not deployed"
            case .unknown: return "state not read"
            case .running:
                // "not read" stays "not read": an unread section is never a
                // "not".
                switch read.role {
                case .monitor: return read.watching ? "watching" : networkReadNow ? "not watching" : "running, watch not read"
                case .storage: return readNow(.seal) ? "running, not sealed" : "running, seal not read"
                case .boundary: return networkReadNow ? "running" : "running, network not read"
                case .kernel: return "running"
                }
            }
        }
        components = reads.map { read in
            Component(
                role: read.role,
                appID: read.appID,
                state: read.state,
                ready: read.ready,
                desired: read.desired,
                alerts: read.alerts,
                watching: read.watching,
                word: sorted.first { $0.fromAlert && $0.signal.role == read.role }?.signal.phrase ?? stateWord(read)
            )
        }
        let alerted = reads.compactMap { read in
            read.alerts.first.map { "\(Self.name(read.role)): \(Display.message($0.title))" }
        }
        let quiet = reads.filter(\.alerts.isEmpty).map { "\(Self.name($0.role)) \(stateWord($0))" }
        states = (alerted + quiet).joined(separator: " · ")

        // What each card lifts (§4.7).
        let applications = instance?.groups.filter { !$0.isSystem }.flatMap(\.apps) ?? []
        lifts = [
            .kernel: Lifts(lines: [], apps: Set(applications.filter { $0.state == .stopped }.map(\.id))),
            .storage: Lifts(lines: Set(lines.filter { $0.kind == .keeper }.map(\.id)), apps: []),
            .boundary: Lifts(lines: Set(lines.filter { [.tunnel, .keeper, .egress].contains($0.kind) }.map(\.id)), apps: []),
            .monitor: Lifts(lines: Set(lines.filter { $0.evidence == .denied && $0.crossesWall }.map(\.id)), apps: []),
        ]
    }

    /// How many components run, Shrike by its evidence.
    public var running: Int {
        components.count(where: { $0.state == .running })
    }

    /// The most urgent signal.
    public var top: Signal? {
        signals.first
    }

    /// The top signal's tone, for ranks 1 to 5: the HUD's chip, the
    /// minimap and the strip carry it.
    public var worst: Tone? {
        top.flatMap { $0.rank <= 5 ? $0.tone : nil }
    }

    /// The component whose dot becomes the badge, for ranks 1 to 5.
    public var badge: SystemRole? {
        top.flatMap { $0.rank <= 5 ? $0.role : nil }
    }

    public func dot(_ role: SystemRole) -> Dot? {
        dots.first { $0.role == role }
    }

    public func component(_ role: SystemRole) -> Component? {
        components.first { $0.role == role }
    }

    /// What the button says beside a chip that says `chipSays`: the same
    /// fact is never said twice in one row. The phrase skips what the chip
    /// says and "+N" does not count it; the outline and the badge still
    /// follow the top signal.
    public func say(chipSays: Set<ChipFact>) -> Said {
        let open = signals.filter { signal in signal.chipFact.map { !chipSays.contains($0) } ?? true }
        return Said(phrase: open.first, plusN: max(open.count - 1, 0), outline: top?.outline, badge: badge, worst: worst)
    }

    /// "N of 4 running", or "Not read yet." for an instance never read: the
    /// sheet's title row.
    public var summary: String {
        wasRead ? "\(running) of \(Self.order.count) running" : "Not read yet."
    }

    /// The button's tooltip.
    public var tooltip: String {
        "FarCast in \(Display.name(instanceID)): \(states). Lays their cards over the instance (F)."
    }

    /// The button's VoiceOver label: the tooltip without its key.
    public var spoken: String {
        "FarCast in \(Display.name(instanceID)): \(states). Lays their cards over the instance."
    }

    /// What the HUD's instance chip appends, for ranks 1 to 5.
    public var hudSuffix: String? {
        guard let top, top.rank <= 5 else { return nil }
        return "FarCast: \(top.phrase)"
    }

    /// What a card lifts while it is targeted or hovered.
    public func lifted(_ role: SystemRole) -> Lifts {
        lifts[role] ?? .empty
    }

    /// The scope of a sealed alert in the CLI's words, "Storage is sealed on
    /// N of M replicas" (`worldbuild.go:394`), an operator hold's tail
    /// included; nil for any other title.
    public static func sealScope(_ title: String) -> (n: Int, of: Int)? {
        guard let match = title.prefixMatch(of: /Storage is sealed on ([0-9]+) of ([0-9]+) replicas?/),
              let n = Int(match.output.1), let of = Int(match.output.2) else { return nil }
        return (n, of)
    }

    private static func position(_ role: SystemRole) -> Int {
        order.firstIndex(of: role) ?? order.count
    }

    private static func tone(_ severity: WorldAlert.Severity) -> Tone {
        switch severity {
        case .critical: .critical
        case .warning: .warning
        }
    }

    /// The first run of ASCII digits in `text`, as a number.
    private static func firstInteger(_ text: String) -> Int? {
        let digits = text.drop { !("0"..."9").contains($0) }.prefix { ("0"..."9").contains($0) }
        return Int(digits)
    }

    /// `text` in at most `limit` characters, the last an ellipsis when it
    /// is cut.
    static func cut(_ text: String, to limit: Int) -> String {
        guard text.count > limit else { return text }
        var kept = text.prefix(limit - 1)
        while kept.last?.isWhitespace == true { kept = kept.dropLast() }
        return String(kept) + "…"
    }
}
