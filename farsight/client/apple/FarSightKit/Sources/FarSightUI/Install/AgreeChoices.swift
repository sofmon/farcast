import SwiftUI
import FarSightCore

/// The one yes: what each part does and costs, what the yes covers, and the
/// button that says it; then the same panes, coming up.
struct AgreeChoices: View {
    let journey: InstallJourney
    @Environment(\.installSize) private var size
    @Environment(\.palette) private var palette

    private var floor: InstallFloor? { journey.offer?.floor }
    private var cost: CostFact? { journey.flow.plan?.cost }
    private var isWide: Bool { size == .wide }
    /// The yes was said, and the parts come up.
    private var isUnderWay: Bool { journey.flow.screen == .creating }

    var body: some View {
        let isReady = journey.state == .ready
        VStack(spacing: size.gap) {
            VStack(spacing: size.gap) {
                HStack(spacing: size.gap) { ForEach([InstallPart.cluster, .address, .fatline]) { part($0) } }
                HStack(spacing: size.gap) { ForEach([InstallPart.shrike, .technocore, .datasphere]) { part($0) } }
            }
            .frame(maxHeight: isWide ? .infinity : size == .narrow ? 250 : nil)
            let layout = size != .phone ? AnyLayout(HStackLayout(spacing: size.gap)) : AnyLayout(VStackLayout(spacing: size.gap))
            layout {
                switch journey.state {
                case .ready:
                    InstallPane(depth: 1.2, alignment: .leading, fills: size != .phone) { if journey.isFinished { copy } else { unfinished } }
                case .working, .stopped:
                    InstallPane(depth: 1.2, alignment: .leading, fills: size != .phone) { progress }
                case .asking, .question, .held:
                    InstallPane(depth: 1.2, padding: 12, alignment: .leading, fills: size != .phone) { terms }
                }
                // What it would cost is no matter of one that is not there.
                if !isUnderWay || !journey.isLost {
                    InstallPane(depth: 1.8, alignment: isReady ? .center : .leading, fills: size != .phone) {
                        if isReady { open } else { yes }
                    }
                    .frame(maxWidth: isWide ? 330 : size == .narrow ? 280 : .infinity)
                }
            }
            .fixedSize(horizontal: false, vertical: true)
        }
    }

    // MARK: - The parts

    private func part(_ part: InstallPart) -> some View {
        let id = "part-\(part.id)", isUp = journey.flow.up.contains(part), isNow = journey.building == part
        let isComing = isUnderWay && !isUp && !isNow
        return InstallTile(
            padding: 15, isChosen: isNow, isExplained: journey.picked[.install] == id,
            showsSign: size != .phone && !isUp && !isNow, fills: size != .phone
        ) {
            journey.explain(id, on: .install, opens: !isWide)
        } content: {
            VStack(alignment: .leading, spacing: 3) {
                if size == .phone {
                    if isUnderWay || !journey.flow.up.isEmpty { HStack { Spacer(minLength: 0); if isUp || isNow { mark(isUp) } }.frame(height: 14) }
                } else {
                    HStack {
                        Image(systemName: part.symbol)
                            .font(.system(size: 26, weight: .light))
                            .foregroundStyle(isUp ? palette.running : palette.focus)
                            .frame(height: 30)
                        Spacer(minLength: 0)
                        if isUp || isNow { mark(isUp) }
                    }
                    Spacer(minLength: 2)
                }
                Text(verbatim: part.brief)
                    .font(size == .phone ? .subheadline.weight(.semibold) : .title3.weight(.semibold))
                    .lineLimit(size == .phone ? 2 : 1, reservesSpace: size == .phone)
                    .minimumScaleFactor(0.75)
                if size == .phone {
                    Text(verbatim: part.name).font(.footnote).foregroundStyle(palette.secondaryText).lineLimit(1).minimumScaleFactor(0.8)
                    if journey.state != .ready {
                        Text(verbatim: price(part, isShort: true) ?? " ").font(.footnote).monospacedDigit().foregroundStyle(palette.secondaryText).lineLimit(1).minimumScaleFactor(0.8)
                    }
                } else {
                    Text(verbatim: ([part.name] + (journey.state == .ready ? [] : [price(part, isShort: false)].compactMap(\.self))).joined(separator: " · "))
                        .font(.body).monospacedDigit()
                        .foregroundStyle(palette.secondaryText)
                        .lineLimit(1)
                        .minimumScaleFactor(0.75)
                }
            }
        }
        .opacity(isComing ? 0.72 : 1)
        .accessibilityValue(isUp ? "Up" : isNow ? "Coming up" : isComing ? journey.state == .working ? "To come" : "Not up" : ending(part))
    }

    /// How a part stands that is not up as the install is done.
    private func ending(_ part: InstallPart) -> String {
        guard journey.isReady else { return "" }
        if journey.lacks(part) { return "Missing" }
        guard part == .datasphere else { return "Starting" }
        return switch journey.storage {
        case .locked: "Locked"
        case .unknown: journey.isLookingAtStorage ? "Being looked at" : "Not known"
        case .starting, .open, nil: "Starting"
        }
    }

    @ViewBuilder private func mark(_ isUp: Bool) -> some View {
        if isUp {
            Image(systemName: "checkmark.circle.fill").font(size == .phone ? .body : .title2).foregroundStyle(palette.running)
        } else {
            ProgressView().controlSize(.small).tint(palette.focus).accessibilityHidden(true)
        }
    }

    /// farcast's figure for the part: what the plan on screen adds for it,
    /// or else what farcast said it costs. An install gone on with later has
    /// the plan's alone, so there the parts with a figure are the new ones.
    func price(_ part: InstallPart, isShort: Bool) -> String? {
        guard let line = part.floorLine else {
            return InstallPart.fatline.floorLine.flatMap(cents) == nil ? nil : isShort ? "in FatLine" : "part of FatLine"
        }
        return cents(line).map { isShort ? Format.dollars($0) : "\(Format.dollars($0)) a month" }
    }

    private func cents(_ line: String) -> Int? {
        cost?.standing.first { $0.name == line }?.monthCents ?? floor?.lines.first { $0.name == line }?.monthCents
    }

    // MARK: - What the yes covers

    private var terms: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(InstallTerm.allCases) { term in
                let id = "term-\(term.id)"
                AgreeTermRow(term: term, isOn: journey.picked[.install] == id) { journey.explain(id, on: .install, opens: !isWide) }
            }
        }
    }

    // MARK: - The yes

    private var yes: some View {
        VStack(alignment: .leading, spacing: 10) {
            if !journey.isLost, let total = cost?.floorCents ?? floor?.totalCents {
                let layout = size == .phone ? AnyLayout(HStackLayout(alignment: .firstTextBaseline, spacing: 8)) : AnyLayout(VStackLayout(alignment: .leading, spacing: 2))
                layout {
                    Text(verbatim: Format.dollars(total)).font(.system(size: size == .phone ? 30 : 38, weight: .semibold)).monospacedDigit()
                    Text(verbatim: "a month, estimated").font(.title3).foregroundStyle(palette.secondaryText)
                }
            }
            switch journey.state {
            case .question, .asking:
                if let small {
                    Text(verbatim: small).font(size == .phone ? .footnote : .body).foregroundStyle(palette.secondaryText).fixedSize(horizontal: false, vertical: true)
                }
                if isWide { Spacer(minLength: 0) }
                buttons {
                    Button { journey.agree() } label: { wide(journey.isGoingOn ? "Finish installing" : "Install FarCast") }
                        .hudButton(prominent: true)
                        .disabled(journey.state != .question)
                }
            case .held(let failure):
                InstallFailureNotice(failure: failure).font(size == .phone ? .footnote : .body).fixedSize(horizontal: false, vertical: true)
                if isWide { Spacer(minLength: 0) }
                if journey.isLost {
                    Button { journey.notNow() } label: { wide("Back to the start") }.hudButton(prominent: true)
                } else {
                    buttons {
                        if journey.isOnlyRemovable(failure) {
                            Button { journey.remove() } label: { wide("Remove it…") }.hudButton(prominent: true)
                        } else {
                            Button { journey.model.send(.tryAgain) } label: { wide(journey.againName) }.hudButton(prominent: true)
                                .disabled(journey.flow.running != nil)
                        }
                    }
                }
            case .working, .stopped, .ready:
                EmptyView()
            }
        }
        .controlSize(size == .phone ? .large : .extraLarge)
    }

    /// The act first, and beside it or under it the way out.
    private func buttons(@ViewBuilder _ act: () -> some View) -> some View {
        let layout = size == .phone ? AnyLayout(HStackLayout(spacing: 10)) : AnyLayout(VStackLayout(spacing: 10))
        return layout {
            act()
            Button { journey.notNow() } label: { wide("Not now") }.hudButton().disabled(journey.flow.isBusy)
        }
    }

    /// What the figure leaves out, what the limit does about it, and whose
    /// prices these are.
    var small: String? {
        guard let limit = cost?.limitCents ?? journey.draft.costLimitCents else { return nil }
        let isBelow = cost?.belowFloor ?? (limit < floor?.totalCents ?? 0)
        let room = isBelow ? "Your limit is \(InstallWords.dollars(limit)), less than FarCast alone costs: the bill can pass it with nothing left to stop." : "Your limit is \(InstallWords.dollars(limit))."
        // Google waives its fee for the first cluster of a billing account
        // alone (ADR 0003). An install gone on with may have none yet.
        let makesOne = !journey.isGoingOn || cost?.standing.contains { $0.name == InstallPart.cluster.floorLine } == true
        let second = !makesOne ? "" : ", and about $73 more if this billing account already runs a cluster"
        return "Before applications, storage and traffic\(second). \(adds)\(room)\(elsewhere)"
    }

    /// What this yes adds to what is there, by farcast's own sum: the figure
    /// above it is the whole FarCast's.
    private var adds: String {
        guard journey.isGoingOn, let cost, cost.standingCents != cost.floorCents else { return "" }
        return cost.standingCents == 0 ? "This adds nothing to it. " : "This adds \(Format.dollars(cost.standingCents)) of it. "
    }

    private var elsewhere: String {
        guard let pricing = cost?.pricing ?? floor?.pricing else { return "" }
        return journey.elsewhere(pricing, than: journey.flow.plan?.region ?? "")
    }

    private func wide(_ text: String) -> some View { Text(verbatim: text).lineLimit(1).frame(maxWidth: .infinity) }

    // MARK: - Under way

    @ViewBuilder private var progress: some View {
        if case .stopped(let failure) = journey.state {
            VStack(alignment: .leading, spacing: 12) {
                InstallFailureNotice(failure: failure).font(size == .phone ? .callout : .title3)
                HStack(spacing: 10) {
                    if journey.isLost {
                        Button("Back to the start") { journey.notNow() }.hudButton(prominent: true)
                    } else {
                        let isOver = journey.isOnlyRemovable(failure)
                        if !isOver { Button("Look again") { journey.model.send(.tryAgain) }.hudButton(prominent: true) }
                        if journey.mayRemove {
                            Button("Remove it…") { journey.remove() }.hudButton(prominent: isOver)
                        } else if !journey.flow.isAnotherAtWork {
                            Button("Not now") { journey.notNow() }.hudButton()
                        }
                    }
                }
                .controlSize(.large)
                // Until farcast has said what is there, neither way is known
                // to be the right one.
                .disabled(journey.flow.isLooking)
            }
        } else {
            let count = InstallPart.allCases.count, up = journey.flow.up.count
            VStack(alignment: .leading, spacing: 14) {
                Text(verbatim: journey.flow.current.map(InstallWords.doing) ?? journey.building.map { "Preparing \($0.name)" } ?? "Preparing the next part").font(.title2.weight(.semibold))
                    .fixedSize(horizontal: false, vertical: true)
                HStack(spacing: 4) {
                    // How many, and not which: farcast makes them in an order
                    // of its own.
                    ForEach(0..<count, id: \.self) { place in
                        Capsule()
                            .fill(place < up ? palette.running : place == up ? palette.focus : .white.opacity(0.14))
                            .frame(height: 6)
                    }
                }
                .accessibilityHidden(true)
                Text(verbatim: "\(up) of \(count) parts are up").font(.title3).foregroundStyle(palette.secondaryText)
                if let since = journey.model.runningSince { NoWordNotice(since: since, lastWordAt: journey.flow.lastWordAt) }
            }
        }
    }

    // MARK: - Done

    private var open: some View {
        Group {
            if journey.isFinished {
                Button { withAnimation(.easeInOut(duration: 0.9)) { journey.enter() } } label: { wide("Open your FarCast") }
            } else {
                Button { journey.model.send(.tryAgain) } label: { wide("Finish it") }
            }
        }
        .hudButton(prominent: true)
        .keyboardShortcut(.defaultAction)
        .controlSize(.extraLarge)
    }

    /// What farcast says was not made, in the place of what is only worth
    /// keeping of an install that is whole.
    private var unfinished: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(verbatim: "Not there yet").font(size == .phone ? .headline : .title3.weight(.semibold))
            ForEach(InstallWords.missing(journey.flow.lacking), id: \.self) { name in
                InstallNotice(.warning, CostWords.capitalised(name)).font(size == .phone ? .subheadline : .title3)
            }
        }
    }

    private var copy: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(verbatim: KeyCopyWords.title).font(size == .phone ? .headline : .title3.weight(.semibold))
            Text(verbatim: journey.flow.isAnotherAtWork ? InstallWords.anotherAtWork : KeyCopyWords.short)
                .font(size == .phone ? .subheadline : .title3).foregroundStyle(palette.secondaryText).fixedSize(horizontal: false, vertical: true)
            Button(KeyCopyWords.open) { journey.openCopy() }
                .hudButton()
                .controlSize(.large)
                .disabled(journey.flow.name.map(journey.flow.mayCopyKeys) != true)
        }
    }
}

/// One line of what the yes covers, which says more when pressed.
private struct AgreeTermRow: View {
    let term: InstallTerm
    let isOn: Bool
    let press: () -> Void
    @State private var isUnder = false
    @Environment(\.installSize) private var size
    @Environment(\.palette) private var palette

    var body: some View {
        Button(action: press) {
            HStack(alignment: .firstTextBaseline, spacing: 10) {
                Image(systemName: term.symbol).foregroundStyle(palette.focus).frame(width: 22)
                Text(verbatim: term.line).multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 0)
                InstallSign(isOn: isOn)
            }
            .font(size == .phone ? .subheadline : .title3)
            .padding(.horizontal, size == .phone ? 4 : 10)
            .padding(.vertical, size == .wide ? 7 : size == .phone ? 4 : 5)
            .background { if isOn || isUnder { RoundedRectangle(cornerRadius: 10, style: .continuous).fill(.white.opacity(0.09)) } }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { isUnder = $0 }
        .accessibilityHint("Explains it")
    }
}
