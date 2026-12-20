import SwiftUI
import FarSightCore

/// Stands in for an app's own web UI until tiles exist (ADR 0021 decision 5):
/// the outline of a page, different per app but the same every launch. Like
/// a responsive web page it is laid out at the size it is given, in layout
/// points, inside the insets it is told (`plan(seed:size:insets:)`), so a
/// new size reflows it; it is drawn scaled from that plan, so a zoom only
/// scales it.
struct PageSketch: View {
    /// The page as laid out, in layout points.
    let plan: Plan
    let illustrative: Bool
    /// How large the page is drawn: a layout point is this many points.
    let scale: CGFloat
    @Environment(\.palette) private var palette

    /// A filled block of the page's content, its rect in layout points;
    /// `strong` is drawn in the darker ink.
    struct Block: Equatable {
        var rect: CGRect
        var strong: Bool
    }

    /// Everything the sketch draws, in layout points: its header band, its
    /// title pill, its content's blocks, and a chart's line, empty where it
    /// has none.
    struct Plan: Equatable {
        var header: CGRect
        var title: CGRect
        var blocks: [Block]
        var chart: [CGPoint]
    }

    /// The three kinds of page, one per app by its id
    /// (`kind(seed:)`).
    enum Kind: Equatable, CaseIterable {
        /// A grid of tiles, as many across as are at least 150 wide, up
        /// to six.
        case tiles
        /// A list, with a sidebar where the content is at least 600 wide.
        case list
        /// Cards across, three, two or one by the width, and a chart under
        /// them where at least 80 is left.
        case dashboard
    }

    /// Which kind of page `seed` gets: the same on every launch.
    static func kind(seed: String) -> Kind {
        switch stableHash(seed) % 3 {
        case 0: .tiles
        case 1: .list
        default: .dashboard
        }
    }

    /// Where a page `size` points large, told `insets`, lays out its
    /// content: 20 points inside the insets at the sides, 72 under the top
    /// inset and 20 over the bottom one. Where the insets leave less than
    /// that, it has no width or no height.
    static func content(size: CGSize, insets: EdgeInsets) -> CGRect {
        CGRect(
            x: insets.leading + 20,
            y: insets.top + 72,
            width: max(size.width - insets.leading - insets.trailing - 40, 0),
            height: max(size.height - insets.top - insets.bottom - 92, 0)
        )
    }

    /// The page `seed` lays out at `size`, told `insets`, in layout points.
    /// It fills `size`. Its header band runs from the page's top edge, under
    /// the top inset, so its ground reaches the panel's edge, to 52 points
    /// under the top inset; its title pill, 160 × 22, stands 20 points in
    /// from the leading inset and 15 under the top one. Its content lies in
    /// `content(size:insets:)`, 16 points between blocks, every block inside
    /// it whatever its height, as a short window leaves it:
    /// - tiles: as many columns as are at least 150 wide, one to six, each
    ///   tile three quarters as tall as wide but no taller than the content,
    ///   and as many rows of them as fit;
    /// - a list: rows 52 tall, or the content's height where it is less,
    ///   and 14 apart, as far down as fit, beside a sidebar 220 wide where
    ///   the content is at least 600 wide;
    /// - a dashboard: cards 120 tall, or the content's height where it is
    ///   less, across, three where the content is at least 700 wide, two
    ///   where it is at least 420, else one; under them a chart filling the
    ///   rest, where that is at least 80 tall.
    /// Where the content has no width or no height, nothing is in it.
    static func plan(seed: String, size: CGSize, insets: EdgeInsets) -> Plan {
        let header = CGRect(x: 0, y: 0, width: size.width, height: insets.top + 52)
        let title = CGRect(x: insets.leading + 20, y: insets.top + 15, width: 160, height: 22)
        let content = Self.content(size: size, insets: insets)
        var plan = Plan(header: header, title: title, blocks: [], chart: [])
        guard content.width > 0, content.height > 0 else { return plan }
        let gap: CGFloat = 16
        switch Self.kind(seed: seed) {
        case .tiles:
            let columns = min(max(Int(((content.width + gap) / (150 + gap)).rounded(.down)), 1), 6)
            let width = (content.width - CGFloat(columns - 1) * gap) / CGFloat(columns)
            let height = min(width * 0.75, content.height)
            let rows = Int(((content.height + gap) / (height + gap)).rounded(.down))
            for row in 0..<rows {
                for column in 0..<columns {
                    let rect = CGRect(
                        x: content.minX + CGFloat(column) * (width + gap), y: content.minY + CGFloat(row) * (height + gap),
                        width: width, height: height
                    )
                    plan.blocks.append(Block(rect: rect, strong: !(row + column).isMultiple(of: 2)))
                }
            }
        case .list:
            var left = content.minX
            if content.width >= 600 {
                plan.blocks.append(Block(rect: CGRect(x: content.minX, y: content.minY, width: 220, height: content.height), strong: false))
                left += 220 + gap
            }
            let width = content.maxX - left
            let height = min(52, content.height)
            var y = content.minY
            var i = 0
            while y + height <= content.maxY {
                let rect = CGRect(x: left, y: y, width: width * (i.isMultiple(of: 3) ? 0.8 : 1), height: height)
                plan.blocks.append(Block(rect: rect, strong: !i.isMultiple(of: 2)))
                y += height + 14
                i += 1
            }
        case .dashboard:
            let across = content.width >= 700 ? 3 : content.width >= 420 ? 2 : 1
            let width = (content.width - CGFloat(across - 1) * gap) / CGFloat(across)
            let height = min(120, content.height)
            for column in 0..<across {
                let rect = CGRect(x: content.minX + CGFloat(column) * (width + gap), y: content.minY, width: width, height: height)
                plan.blocks.append(Block(rect: rect, strong: false))
            }
            // What is left under the cards, never a rect of negative height,
            // which a rect would turn the other way up.
            let left = content.height - 120 - gap
            let chart = CGRect(x: content.minX, y: content.minY + 120 + gap, width: content.width, height: max(left, 0))
            if left >= 80 {
                plan.blocks.append(Block(rect: chart, strong: false))
                let phase = Double(stableHash(seed) % 7)
                plan.chart = (0...12).map { i in
                    CGPoint(
                        x: chart.minX + chart.width * CGFloat(i) / 12,
                        y: chart.midY - chart.height * 0.3 * CGFloat(sin(Double(i) * 0.9 + phase))
                    )
                }
            }
        }
        return plan
    }

    var body: some View {
        let palette = self.palette
        let plan = self.plan
        let scale = self.scale
        Canvas { context, size in
            func drawn(_ rect: CGRect) -> CGRect {
                CGRect(x: rect.minX * scale, y: rect.minY * scale, width: rect.width * scale, height: rect.height * scale)
            }
            context.fill(Path(CGRect(origin: .zero, size: size)), with: .color(palette.page))
            let ink = GraphicsContext.Shading.color(illustrative ? palette.illustrative.opacity(0.25) : palette.pageInk)
            let strong = GraphicsContext.Shading.color(illustrative ? palette.illustrative.opacity(0.4) : palette.pageInkStrong)
            context.fill(Path(drawn(plan.header)), with: ink)
            context.fill(Path(roundedRect: drawn(plan.title), cornerRadius: 6 * scale), with: strong)
            for block in plan.blocks {
                context.fill(Path(roundedRect: drawn(block.rect), cornerRadius: 10 * scale), with: block.strong ? strong : ink)
            }
            let chart = Self.chartLine(plan.chart, scale: scale)
            if let first = chart.points.first {
                var line = Path()
                line.move(to: first)
                for point in chart.points.dropFirst() { line.addLine(to: point) }
                context.stroke(line, with: strong, lineWidth: chart.width)
            }
        }
    }

    /// The chart's line as it is drawn at `scale`, in drawn points, and how
    /// wide it is stroked: 6 points at one to one, never under 2. Its
    /// points (`Plan.chart`) run from the chart's block's left side to its
    /// right; drawn, the first and the last are moved in by half the line's
    /// width, and those between in proportion, so no part of the stroke
    /// reaches past the block's sides: its ends are cut square, so a steep
    /// end reaches a side and a flatter one stops short of it, by up to
    /// half the width.
    static func chartLine(_ chart: [CGPoint], scale: CGFloat) -> (points: [CGPoint], width: CGFloat) {
        let width = max(2, 6 * scale)
        let drawn = chart.map { CGPoint(x: $0.x * scale, y: $0.y * scale) }
        guard let first = drawn.first, let last = drawn.last, last.x > first.x else { return (drawn, width) }
        let inset = min(width / 2, (last.x - first.x) / 2)
        let share = (last.x - first.x - 2 * inset) / (last.x - first.x)
        return (drawn.map { CGPoint(x: first.x + inset + ($0.x - first.x) * share, y: $0.y) }, width)
    }

    /// FNV-1a: the same layout for the same app on every launch, which
    /// `hashValue` does not promise.
    static func stableHash(_ text: String) -> Int {
        var hash: UInt64 = 0xcbf2_9ce4_8422_2325
        for byte in text.utf8 {
            hash ^= UInt64(byte)
            hash = hash &* 0x0000_0100_0000_01b3
        }
        return Int(hash % 1_000_003)
    }
}

/// What each FarCast component's card says, from the snapshot alone: its
/// headline, its figures, what the read could not say, its notes, the
/// names in them links, and its state and version line; and its dot and
/// alerts as the FarCast button has them (`SystemGlance`).
struct SystemSummary {
    struct Fact {
        let value: String
        let label: String
        let tone: Color
    }

    /// One part of a card's headline, built only from the card's own
    /// figures: its words and how they read. `lead` stands before `text` in
    /// the plain text tone, never bold, as "level " stands before the
    /// kernel's level word.
    struct HeadlinePart: Equatable {
        /// A meaning, never a colour: `Palette.color(_:)` maps it where it
        /// is drawn.
        enum Tone: Equatable {
            case text
            case secondary
            case running
            case observed
            case denied
            case declared
            case storage
            case warning
            case critical
            case level(Spending.Level)
        }

        let text: String
        let tone: Tone
        let bold: Bool
        var lead = ""

        /// Its words whole, `lead` and `text`.
        var words: String { lead + text }

        /// How urgent it is, for a glance that ranks its parts: 2 critical
        /// (critical, denied, a level reached), 1 a warning (warning, a
        /// level of 75% or 90%), 0 otherwise.
        var severity: Int {
            switch tone {
            case .critical, .denied, .level(.reached): 2
            case .warning, .level(.warn75), .level(.warn90): 1
            default: 0
            }
        }
    }

    /// One run of a note: words, or the name of an app or a device that
    /// links to it (`link(_:_:)`, `target(of:)`).
    enum NotePart: Equatable {
        case text(String)
        case link(String, URL)

        /// What it says.
        var text: String {
            switch self {
            case .text(let text), .link(let text, _): text
            }
        }
    }

    var facts: [Fact] = []
    /// What the read could not say about this component's part: one plain
    /// sentence per section that failed (`ProblemText`), never the CLI's
    /// message, which the instance's chip discloses once.
    var problems: [String] = []
    /// The component's own notes, under the problems: `noteParts`' lines,
    /// each said whole, one under the other.
    var note: String?
    /// The component's own notes, a line each, the names in them links.
    var noteParts: [[NotePart]] = []
    /// For the kernel: spending, drawn as its two-part bar.
    var spending: Spending?
    /// The card's headline, its parts joined " · ".
    var headline: [HeadlinePart] = []
    /// Its state, and live, how many replicas are ready and the image the
    /// cluster runs: "running · 1 of 1 ready · image sha256:… · go1.27.5".
    var stateLine = ""
    /// The component's dot on the FarCast button (`SystemGlance`).
    var dotTone: SystemGlance.Tone = .secondary
    /// The alerts about the component, critical first (`SystemGlance`).
    var alerts: [WorldAlert] = []

    /// The headline as one line of text.
    var headlineText: String {
        headline.map(\.words).joined(separator: " · ")
    }

    /// Everything under the figures: the problems, then the notes, a line
    /// each.
    var text: String {
        lines.joined(separator: "\n")
    }

    /// The problems, then the notes, a line each.
    var lines: [String] {
        problems + (note.map { [$0] } ?? [])
    }

    /// Every figure, then everything under them, as VoiceOver says a card:
    /// every word of it.
    var spoken: String {
        (facts.map { "\($0.value) \($0.label)" } + lines).joined(separator: "\n")
    }

    /// `palette` colours the figures; what they say does not depend on it.
    init(app: Application, model: WorldModel, palette: Palette = .standard) {
        let index = model.index
        guard let instanceID = index.instanceID(ofApp: app.id), let instance = index.instances[instanceID] else { return }
        // The button's view of the component: its dot, its alerts, and its
        // state as the button draws it, Shrike's by its evidence.
        let glance = app.system.map { _ in SystemGlance(instanceID: instanceID, world: model.world, index: index) }
        let component = app.system.flatMap { glance?.component($0) }
        dotTone = app.system.flatMap { glance?.dot($0)?.tone } ?? .secondary
        alerts = component?.alerts ?? []
        // The image is read with the workloads: not where the apps section
        // failed, or the latest read did (`notReadNow(.apps)` below).
        let imageRead = model.world.source == .fixture
            || (instance.readAt != nil && instance.problem(in: .apps) == nil && instance.problem(in: .read) == nil)
        stateLine = Self.stateLine(app, state: component?.state ?? app.state, live: model.world.source == .live, imageRead: imageRead)
        let lines = model.world.connections.filter { index.instanceID(of: $0) == instanceID }
        // The applications, without FarCast's own components: TechnoCore
        // stops applications only, and a component's state says nothing of
        // whether the apps section was read — Shrike's is what the tunnel
        // read says.
        let applications = instance.groups.filter { !$0.isSystem }.flatMap(\.apps)

        // Every figure counts what the snapshot holds and no more: observed
        // lines only where a figure says "counted", distinct devices and apps
        // rather than lines, refusals only where a wall refuses.
        let observed = lines.filter { $0.evidence == .observed }
        let current = observed.filter { !$0.isStale }
        let refused = lines.filter { $0.evidence == .denied && $0.crossesWall }
        func distinctDevices(_ kinds: Set<Connection.Kind>) -> [Device] {
            let ids = Set(current.filter { kinds.contains($0.kind) }.compactMap { line -> String? in
                if case .device(let id) = line.from { return id }
                return nil
            })
            return ids.sorted().compactMap { index.devices[$0] }
        }
        // What was read. The fixture is illustrative and drawn whole; a live
        // instance was read when it has a read time — one listed and never
        // read has none — and each section of it only where that section
        // did not fail. A figure whose section was not read says "not read",
        // never 0 or a state, because 0 is a claim (ADR 0021 decision 9: a
        // section that could not be read says so).
        let wasRead = model.world.source == .fixture || instance.readAt != nil
        func notRead(_ section: SectionProblem.Section) -> Bool {
            !wasRead || instance.problem(in: section) != nil
        }
        // What says how things stand now — a device coming in, Shrike
        // watching, the seal — is not read either once the latest read
        // failed: the snapshot kept is older than that.
        func notReadNow(_ section: SectionProblem.Section) -> Bool {
            notRead(section) || instance.problem(in: .read) != nil
        }
        func unreadFact(_ label: String) -> Fact {
            Fact(value: "not read", label: label, tone: palette.secondaryText)
        }
        // What the read could not say about this component's part, said
        // instead of left out: one sentence a section, in the order the
        // sections are listed, each said once however many problems name it.
        func unread(_ sections: [SectionProblem.Section]) -> [String] {
            var said: [String] = wasRead ? [] : ["Not read yet."]
            for problem in instance.problems where sections.contains(problem.section) {
                let sentence = problem.sentence
                if !said.contains(sentence) { said.append(sentence) }
            }
            return said
        }
        // Every count on the boundary and the monitor is one FatLine
        // replica's, since it started, and a floor (ADR 0022 decision 9): it
        // says so first, so no count is read as the instance's total. A live
        // instance whose network reading is missing with no problem saying
        // why says that too, rather than nothing.
        let countedBy: [String] = if let network = instance.network {
            [Format.countedBy(network)]
        } else if model.world.source == .live, instance.problem(in: .network) == nil {
            ["network not read"]
        } else {
            []
        }
        switch app.system {
        case .kernel:
            // Two figures, never one total (ADR 0009 decision 4): confirmed
            // with its date, expected for the open window, against the
            // kernel's own limit, at the kernel's level; then what the meter
            // does not see.
            let spending = instance.spending
            self.spending = spending
            let limit: Fact = if let cents = spending.limitCents {
                Fact(value: Format.dollars(cents), label: "the kernel's cost limit", tone: palette.text)
            } else if let cents = spending.recordedLimitCents {
                Fact(value: Format.dollars(cents), label: "recorded limit; the kernel's not read", tone: palette.secondaryText)
            } else {
                unreadFact("cost limit")
            }
            let confirmed: Fact = if spending.hasConfirmation, let cents = spending.confirmedCents {
                Fact(
                    value: Format.dollars(cents),
                    label: "confirmed\(spending.confirmedThrough.map { " through \(Format.day($0))" } ?? "")",
                    tone: palette.text
                )
            } else if spending.isRead {
                Fact(value: "none yet", label: "no confirmation yet", tone: palette.secondaryText)
            } else {
                unreadFact("confirmed")
            }
            // A stopped app is counted only where every application's state
            // was read: one unknown could be stopped.
            let stoppedApps = applications.filter { $0.state == .stopped }
            let stoppedCount = stoppedApps.count
            let appsUnread = notRead(.apps) || applications.contains(where: { $0.state == .unknown })
            let stopped: Fact = appsUnread
                ? unreadFact("apps stopped")
                : Fact(value: "\(stoppedCount)", label: Plural.of(stoppedCount, "app stopped", "apps stopped"), tone: palette.text)
            facts = [
                confirmed,
                Fact(
                    value: spending.expectedCents.map(Format.dollars) ?? "not read",
                    label: "expected, the open window",
                    tone: palette.level(spending.level)
                ),
                limit,
                // The total's share is what enforcement compares; the
                // spending line and VoiceOver say so in full.
                Fact(
                    value: spending.level.label,
                    label: spending.fraction.map { "level · total \(Format.percent($0)) of the limit" } ?? "level",
                    tone: palette.level(spending.level)
                ),
                stopped,
            ]
            // The floor, as the kernel records it (ADR 0009 decision 8):
            // said only where the kernel says it, and "not recorded" where
            // the kernel keeps no such record — never "no" for a silence.
            if let floor = spending.floor {
                facts.append(Fact(
                    value: floor.stillBurningMonthCents.map { "\(Format.dollars($0))/mo" } ?? "at the floor",
                    label: "still burning, every app stopped",
                    tone: palette.critical
                ))
            } else if spending.isRead {
                facts.append(spending.atFloor == false
                    ? Fact(value: "no", label: "at the instance floor", tone: palette.text)
                    : Fact(value: "not recorded", label: "at the instance floor", tone: palette.secondaryText))
            }
            // That a kernel not running stops nothing first; then what the
            // kernel says now; the applications it stopped, and why; then
            // what the meter does not see (ADR 0009), then what TechnoCore
            // does at the limit.
            var notes: [[NotePart]] = []
            if app.state == .stopped || app.state == .notDeployed {
                notes.append([.text("TechnoCore is what stops applications at the limit. While it is not running, it stops none.")])
            }
            if let floor = spending.floor {
                let since = floor.since.map { " since \(Format.day($0)) \(Format.time($0))" } ?? ""
                let levers = floor.levers.map(Display.message).joined(separator: ", or ")
                notes.append([.text("At the instance floor\(since): every application is stopped and spending is still over the limit."
                    + (levers.isEmpty ? "" : " What is left is to \(levers).")
                    + " TechnoCore names it and leaves it to you.")])
            }
            if spending.isCheckpointStale {
                notes.append([.text("The kernel's checkpoint is stale: these figures are older than they look.")])
            }
            if !appsUnread, !stoppedApps.isEmpty {
                notes.append(Self.stoppedNote(stoppedApps))
            }
            notes += spending.caveats.map { [.text(Display.message($0))] }
            if !spending.notMetered.isEmpty {
                notes.append([.text("Not metered: \(spending.notMetered.map(Display.message).joined(separator: "; ")).")])
            }
            notes.append([.text("At the limit, TechnoCore stops your applications, highest cost first. It stops applications only, never FarCast's own components.")])
            problems = unread([.record, .read, .spend, .figures, .apps])
            noteParts = notes
            // A stale checkpoint first; then the floor, or the level, or
            // that spending was not read; then the applications stopped.
            if spending.isCheckpointStale {
                headline.append(HeadlinePart(text: "checkpoint stale", tone: .critical, bold: true))
            }
            if let floor = spending.floor {
                headline.append(HeadlinePart(text: "at the floor", tone: .critical, bold: true))
                if let cents = floor.stillBurningMonthCents {
                    headline.append(HeadlinePart(text: "\(Format.dollars(cents))/mo still burning", tone: .critical, bold: false))
                }
            } else if spending.isRead {
                headline.append(HeadlinePart(text: spending.level.label, tone: .level(spending.level), bold: true, lead: "level "))
            } else {
                headline.append(HeadlinePart(text: "spending not read", tone: .secondary, bold: false))
            }
            headline.append(appsUnread
                ? HeadlinePart(text: "apps stopped not read", tone: .secondary, bold: false)
                : HeadlinePart(text: "\(stoppedCount) \(Plural.of(stoppedCount, "app stopped", "apps stopped"))", tone: .text, bold: false))
        case .boundary:
            // Counted lines and refusals come from the network section, a
            // declaration from the policy; devices coming in are the ones
            // whose line the latest read saw. A declared line is "never
            // used" only where the network was read and counted nothing on
            // it, whether or not the policy was read.
            let counted = observed.filter { $0.kind == .egress }.count
            let declared = lines.filter { $0.kind == .egress && $0.evidence == .declared }.count
            let declaredLabel = notRead(.network) ? "declared, use not read" : "declared, never used"
            let coming = distinctDevices([.tunnel, .keeper]).count
            facts = [
                notRead(.network)
                    ? unreadFact("lines out, counted")
                    : Fact(value: "\(counted)", label: Plural.of(counted, "line out, counted", "lines out, counted"), tone: palette.observed),
                notRead(.network)
                    ? unreadFact("refused at the wall")
                    : Fact(value: "\(refused.count)", label: "refused at the wall", tone: refused.isEmpty ? palette.text : palette.denied),
                notRead(.policy)
                    ? unreadFact(declaredLabel)
                    : Fact(value: "\(declared)", label: declaredLabel, tone: palette.declared),
                notReadNow(.network)
                    ? unreadFact("devices coming in")
                    : Fact(value: "\(coming)", label: Plural.of(coming, "device coming in", "devices coming in"), tone: palette.text),
            ]
            // What the read saw and could not draw, after the reading it
            // belongs to.
            let caveats = instance.caveats.isEmpty
                ? []
                : ["What this read could not draw: " + instance.caveats.map(Display.message).joined(separator: "; ")]
            problems = unread([.network, .policy, .read])
            // Who is coming in, by the lines the latest read saw and those
            // refused at the wall, after the reading they belong to.
            let comingIn = notReadNow(.network) ? [] : Self.comingIn(current + refused, index: index)
            noteParts = countedBy.map { [.text($0)] } + (comingIn.isEmpty ? [] : [comingIn]) + caveats.map { [.text($0)] }
                + [[.text("Application egress and your tunnel pass here. Image pulls and calls to the provider's API do not.")]]
            if notRead(.network) {
                headline = [HeadlinePart(text: "network not read", tone: .secondary, bold: false)]
            } else {
                headline = [
                    HeadlinePart(text: "\(counted) \(Plural.of(counted, "line out", "lines out"))", tone: .text, bold: false),
                    HeadlinePart(text: "\(refused.count) refused", tone: refused.isEmpty ? .text : .denied, bold: !refused.isEmpty),
                    notReadNow(.network)
                        ? HeadlinePart(text: "devices in not read", tone: .secondary, bold: false)
                        : HeadlinePart(text: "\(coming) \(Plural.of(coming, "device in", "devices in"))", tone: .text, bold: false),
                ]
            }
        case .monitor:
            // Shrike's figures are what it saw. Where the network was not
            // read, whether it watches was not read either. Where it was, a
            // current watch on FatLine that the read observed is itself the
            // evidence that Shrike runs and watches, whatever the apps
            // section could say of its state; without one, Shrike is "not
            // watching" only where its state was read, and "not read" where
            // it was not — never a claim from a silence.
            noteParts = countedBy.map { [.text($0)] }
            guard !notReadNow(.network) else {
                facts = [unreadFact("Shrike's watch on FatLine")]
                problems = unread([.network, .read])
                headline = [HeadlinePart(text: "watch not read", tone: .secondary, bold: false)]
                break
            }
            let watching = current.contains { $0.kind == .watch && $0.from == .app(app.id) }
            guard watching else {
                if app.state == .unknown {
                    facts = [unreadFact("Shrike's watch on FatLine")]
                    problems = unread([.apps])
                    headline = [HeadlinePart(text: "watch not read", tone: .secondary, bold: false)]
                } else {
                    facts = [Fact(value: "not watching", label: "no current watch on FatLine in the snapshot", tone: palette.secondaryText)]
                    headline = [HeadlinePart(text: "not watching", tone: .secondary, bold: false)]
                }
                break
            }
            let watched = observed.filter { $0.kind == .egress }.count
            facts = [
                Fact(value: "\(watched)", label: Plural.of(watched, "line watched", "lines watched"), tone: palette.observed),
                Fact(value: "\(refused.count)", label: Plural.of(refused.count, "refusal seen", "refusals seen"), tone: refused.isEmpty ? palette.text : palette.denied),
            ]
            // Each refusal, the app or device it came from a link; a host
            // is not one.
            let name = { (end: Endpoint) -> String in
                switch end {
                case .app(let id): index.apps[id]?.name ?? id
                case .device(let id): index.devices[id]?.name ?? id
                case .host(let id): index.hosts[id]?.name ?? id
                }
            }
            noteParts += refused.isEmpty ? [[.text("Nothing refused.")]] : refused.map { line in
                let from: NotePart = switch line.from {
                case .app(let id): Self.part(Display.name(name(line.from)), linking: "app", id)
                case .device(let id): Self.part(Display.name(name(line.from)), linking: "device", id)
                case .host: .text(Display.name(name(line.from)))
                }
                return [from, .text(" → \(Display.name(name(line.to))): \(Display.name(line.label))")]
            }
            headline = [
                HeadlinePart(text: "watching", tone: .text, bold: false),
                HeadlinePart(text: "\(watched) \(Plural.of(watched, "line watched", "lines watched"))", tone: .text, bold: false),
                HeadlinePart(
                    text: "\(refused.count) \(Plural.of(refused.count, "refusal seen", "refusals seen"))",
                    tone: refused.isEmpty ? .text : .denied,
                    bold: !refused.isEmpty
                ),
            ]
        case .storage:
            // The instance's keepers: every keeper device that is its own —
            // a live world names each `<instance>/<keeper>`, with a line or
            // without one, since an unseen keeper, or one whose health was
            // not read, has none — and every keeper with a line here, a
            // stale or refused one included, which is how the fixture's
            // unprefixed keepers are found.
            let lineKeepers = lines.filter { $0.kind == .keeper && $0.evidence != .planned }.compactMap { line -> String? in
                if case .device(let id) = line.from { return id }
                return nil
            }
            let ownKeepers = model.world.devices.filter { $0.role == .keeper && $0.id.hasPrefix("\(instanceID)/") }.map(\.id)
            let keepers = Set(lineKeepers + ownKeepers).sorted().compactMap { index.devices[$0] }
            // Health alone says whether a keeper needs attention: the CLI
            // grades it from the tunnel's rows, a day at a time. A line that
            // faded, or a read that failed since, does not make a healthy
            // keeper need attention; one whose health was not read is
            // counted as not read, never as needing attention — nor as not
            // needing it. With none read, how many need attention was not
            // read; with some, the count is of those read.
            let needing = keepers.filter { [.expired, .revoked, .unseen].contains($0.health) }.count
            let unreadKeepers = keepers.filter { $0.health == .unknown }.count
            let needingFact: Fact = if !wasRead || (!keepers.isEmpty && unreadKeepers == keepers.count) {
                unreadFact("keepers needing attention")
            } else {
                Fact(
                    value: "\(needing)",
                    label: Plural.of(needing, "keeper needing attention", "keepers needing attention")
                        + (unreadKeepers > 0 ? ", of those read" : ""),
                    tone: needing > 0 ? palette.warning : palette.text
                )
            }
            // A storage line is counted only where the keyholder counted it;
            // otherwise it says an app is wired to storage, not that it
            // stores anything.
            let storageLines = lines.filter { $0.kind == .storage && $0.evidence != .planned }
            let wired = Set(storageLines.compactMap(\.from.appID))
            let storing = Set(storageLines.filter { $0.evidence == .observed }.compactMap(\.from.appID))
            // A sealed replica raises an alert. Without one, storage is "not
            // sealed" only where the seal was read, by the latest read. Where
            // the alert's title gives the seal's scope in the CLI's words,
            // the figure says it: "sealed on 1 of 2".
            let sealedAlert = model.world.alerts.first { $0.subject == .app(app.id) && $0.kind == .sealed }
            let sealWord = sealedAlert.map { alert in
                SystemGlance.sealScope(alert.title).map { "sealed on \($0.n) of \($0.of)" } ?? "sealed"
            }
            facts = [
                notRead(.apps)
                    ? unreadFact("apps storing here")
                    : wired == storing
                        ? Fact(value: "\(storing.count)", label: Plural.of(storing.count, "app storing here", "apps storing here"), tone: palette.storage)
                        : Fact(
                            value: "\(wired.count)",
                            label: Plural.of(wired.count, "app wired to storage, not counted", "apps wired to storage, not counted"),
                            tone: palette.storage
                        ),
                wasRead
                    ? Fact(value: "\(keepers.count)", label: Plural.of(keepers.count, "keeper", "keepers"), tone: palette.text)
                    : unreadFact("keepers"),
                needingFact,
                sealWord.map { Fact(value: $0, label: "storage", tone: palette.critical) }
                    ?? (notReadNow(.seal)
                        ? Fact(value: "unknown", label: "seal not read", tone: palette.secondaryText)
                        : Fact(value: "not sealed", label: "storage", tone: palette.text)),
            ]
            if unreadKeepers > 0 {
                facts.append(Fact(value: "\(unreadKeepers)", label: Plural.of(unreadKeepers, "keeper not read", "keepers not read"), tone: palette.secondaryText))
            }
            problems = unread([.seal, .apps, .read])
            // The apps storing here, and those wired but not counted, in the
            // applications' order, where the apps were read; the keepers,
            // with their health, where the instance was read.
            let order = applications.map(\.id)
            let ordered = { (ids: Set<String>) in order.filter(ids.contains) + ids.subtracting(order).sorted() }
            let appLinks = { (lead: String, ids: [String]) -> [NotePart] in
                var parts: [NotePart] = [.text(lead)]
                for (k, id) in ids.enumerated() {
                    if k > 0 { parts.append(.text(", ")) }
                    parts.append(Self.part(Display.name(index.apps[id]?.name ?? id), linking: "app", id))
                }
                parts.append(.text("."))
                return Self.merged(parts)
            }
            var notes: [[NotePart]] = []
            if !notRead(.apps), !storing.isEmpty {
                notes.append(appLinks("Storing here: ", ordered(storing)))
            }
            if !notRead(.apps), wired != storing, !wired.subtracting(storing).isEmpty {
                notes.append(appLinks("Wired to storage, not counted: ", ordered(wired.subtracting(storing))))
            }
            if wasRead, !keepers.isEmpty {
                var parts: [NotePart] = [.text("Keepers: ")]
                for (k, keeper) in keepers.enumerated() {
                    if k > 0 { parts.append(.text("; ")) }
                    parts.append(Self.part(Display.name(keeper.name), linking: "device", keeper.id))
                    if let word = Self.healthWord(keeper.health) { parts.append(.text(", " + word)) }
                }
                parts.append(.text("."))
                notes.append(Self.merged(parts))
            }
            notes.append([.text("The provider holds encrypted blobs under opaque names. It still sees how many there are, how large each one is, the shape of the tree, and when each is read and written. DataSphere's README lists the rest.")])
            noteParts = notes
            // The seal, the apps storing, then the keepers: those needing
            // attention in place of the count when there are any.
            headline = [
                sealWord.map { HeadlinePart(text: $0, tone: .critical, bold: true) }
                    ?? (notReadNow(.seal)
                        ? HeadlinePart(text: "seal not read", tone: .secondary, bold: false)
                        : HeadlinePart(text: "not sealed", tone: .text, bold: false)),
                notRead(.apps)
                    ? HeadlinePart(text: "apps storing not read", tone: .secondary, bold: false)
                    : wired == storing
                        ? HeadlinePart(text: "\(storing.count) \(Plural.of(storing.count, "app storing", "apps storing"))", tone: .text, bold: false)
                        : HeadlinePart(text: "\(wired.count) wired, not counted", tone: .text, bold: false),
                !wasRead
                    ? HeadlinePart(text: "keepers not read", tone: .secondary, bold: false)
                    : needing > 0
                        ? HeadlinePart(text: "\(needing) \(Plural.of(needing, "keeper needing attention", "keepers needing attention"))", tone: .warning, bold: true)
                        : HeadlinePart(text: "\(keepers.count) \(Plural.of(keepers.count, "keeper", "keepers"))", tone: .text, bold: false),
            ]
        case nil:
            break
        }
        noteParts = noteParts.map(Self.merged)
        note = noteParts.isEmpty ? nil : noteParts.map { $0.map(\.text).joined() }.joined(separator: "\n")
    }

    // MARK: - Words and links

    /// A component's state, and live, where it is running, starting or
    /// stopped, how many of its replicas are ready (where any is desired)
    /// and the image the cluster runs, with its Go release: "running · 1 of
    /// 1 ready · image sha256:… · go1.27.5". The CLI sends no version where
    /// the workloads were not read; where they were not, or the latest read
    /// failed (`imageRead` false), the line says the image was not read.
    /// For TechnoCore, FatLine and DataSphere it sends none either where the
    /// cluster runs another image than this machine recorded, and the line
    /// says the image is not on this machine's record. Shrike's version is
    /// the digest of FatLine's second container, never checked against a
    /// record: without one, the line says its digest was not read. The
    /// fixture says the state alone.
    static func stateLine(_ app: Application, state: AppState, live: Bool, imageRead: Bool) -> String {
        let word = switch state {
        case .running: "running"
        case .starting: "starting"
        case .stopped: "stopped"
        case .notDeployed: "not deployed"
        case .unknown: "state not read"
        }
        guard live, state != .unknown, state != .notDeployed else { return word }
        var line = word
        if let ready = app.ready, let desired = app.desired, desired > 0 {
            line += " · \(ready) of \(desired) ready"
        }
        if let version = app.version {
            line += " · image \(Display.name(version))" + (app.go.map { " · \(Display.name($0))" } ?? " · Go release not recorded")
        } else if !imageRead {
            line += " · image not read"
        } else if app.system == .monitor {
            line += " · image digest not read"
        } else {
            line += " · image not on this machine's record"
        }
        return line
    }

    /// What a keeper's health adds after its name, where it needs saying.
    static func healthWord(_ health: Device.Health) -> String? {
        switch health {
        case .healthy: nil
        case .expired: "leaf expired"
        case .revoked: "revoked"
        case .unseen: "not seen through the tunnel for a day"
        case .unknown: "health not read"
        }
    }

    /// The link for an app's or a device's name in a note:
    /// `farsight://app/<id>` or `farsight://device/<id>`, the id
    /// percent-encoded where it must be.
    static func link(_ kind: String, _ id: String) -> URL? {
        var components = URLComponents()
        components.scheme = "farsight"
        components.host = kind
        components.path = "/" + id
        return components.url
    }

    /// What a note's link names: its kind, "app" or "device", and its id.
    /// Nil for any other URL.
    static func target(of url: URL) -> (kind: String, id: String)? {
        guard url.scheme == "farsight",
              let components = URLComponents(url: url, resolvingAgainstBaseURL: false),
              let kind = components.host, kind == "app" || kind == "device",
              components.path.hasPrefix("/") else { return nil }
        let id = String(components.path.dropFirst())
        return id.isEmpty ? nil : (kind, id)
    }

    /// `text` linking to an app or a device; words alone where no link can
    /// be made.
    static func part(_ text: String, linking kind: String, _ id: String) -> NotePart {
        link(kind, id).map { .link(text, $0) } ?? .text(text)
    }

    /// `parts` with each run of words in one part.
    static func merged(_ parts: [NotePart]) -> [NotePart] {
        var out: [NotePart] = []
        for part in parts {
            if case .text(let next) = part, case .text(let last)? = out.last {
                out[out.count - 1] = .text(last + next)
            } else {
                out.append(part)
            }
        }
        return out
    }

    /// "Stopped: " and the stopped applications, each a link, in the
    /// applications' order, grouped by why each was stopped: "Stopped:
    /// renderer, stopped by the cost guard." or "a, b and c, each <reason>";
    /// with no reason, "Stopped: x."
    static func stoppedNote(_ apps: [Application]) -> [NotePart] {
        var groups: [(reason: String, apps: [Application])] = []
        for app in apps {
            let reason = Display.name(app.stopReason ?? "")
            if let i = groups.firstIndex(where: { $0.reason == reason }) {
                groups[i].apps.append(app)
            } else {
                groups.append((reason, [app]))
            }
        }
        var parts: [NotePart] = [.text("Stopped: ")]
        for (g, group) in groups.enumerated() {
            if g > 0 { parts.append(.text("; ")) }
            for (k, app) in group.apps.enumerated() {
                if k > 0 { parts.append(.text(k == group.apps.count - 1 ? " and " : ", ")) }
                parts.append(part(Display.name(app.name), linking: "app", app.id))
            }
            if !group.reason.isEmpty {
                parts.append(.text((group.apps.count > 1 ? ", each " : ", ") + group.reason))
            }
        }
        parts.append(.text("."))
        return merged(parts)
    }

    /// "Coming in: " and each device whose tunnel or keeper line is among
    /// `lines`, a link, with what comes in: "your tunnel" for the
    /// operator's, "tunnel" for another's, "keeper" with its health where
    /// it needs saying, and ", refused at the wall" for a refused line. One
    /// entry for each device and kind, the first line of it in `lines`
    /// deciding; the operator's first, then by name. Empty with none.
    static func comingIn(_ lines: [Connection], index: WorldIndex) -> [NotePart] {
        var entries: [(device: Device, what: String)] = []
        var seen: [(String, Connection.Kind)] = []
        for line in lines where line.kind == .tunnel || line.kind == .keeper {
            guard case .device(let id) = line.from, let device = index.devices[id],
                  !seen.contains(where: { $0.0 == id && $0.1 == line.kind }) else { continue }
            seen.append((id, line.kind))
            var what = line.kind == .tunnel ? (device.role == .operator ? "your tunnel" : "tunnel") : "keeper"
            if line.kind == .keeper, let word = healthWord(device.health) { what += ", " + word }
            if line.evidence == .denied { what += ", refused at the wall" }
            entries.append((device, what))
        }
        guard !entries.isEmpty else { return [] }
        let sorted = entries.enumerated().sorted { a, b in
            let (x, y) = (a.element.device, b.element.device)
            if (x.role == .operator) != (y.role == .operator) { return x.role == .operator }
            if x.name != y.name { return x.name < y.name }
            return a.offset < b.offset
        }.map(\.element)
        var parts: [NotePart] = [.text("Coming in: ")]
        for (k, entry) in sorted.enumerated() {
            if k > 0 { parts.append(.text("; ")) }
            parts.append(part(Display.name(entry.device.name), linking: "device", entry.device.id))
            parts.append(.text(", " + entry.what))
        }
        parts.append(.text("."))
        return merged(parts)
    }
}

extension Palette {
    /// A headline part's tone, drawn.
    func color(_ tone: SystemSummary.HeadlinePart.Tone) -> Color {
        switch tone {
        case .text: text
        case .secondary: secondaryText
        case .running: running
        case .observed: observed
        case .denied: denied
        case .declared: declared
        case .storage: storage
        case .warning: warning
        case .critical: critical
        case .level(let level): self.level(level)
        }
    }
}
