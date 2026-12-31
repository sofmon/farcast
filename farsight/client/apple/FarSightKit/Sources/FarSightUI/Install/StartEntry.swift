import FarSightCore

/// One line of the first screen: an install or an instance this Mac holds,
/// where it stands in words, and the one thing to do next.
struct StartEntry: Identifiable, Equatable {
    enum Group: CaseIterable {
        /// The wizard goes on with it.
        case unfinished
        /// Another farcast does.
        case atWork
        case ready
        /// Only an explanation is left.
        case stuck

        var title: String {
            switch self {
            case .unfinished: "Not finished"
            case .atWork: "farcast is still working on these"
            case .ready: "Ready"
            case .stuck: "FarCast cannot go on with these"
            }
        }
    }

    /// The way to be rid of it, kept quieter than the way on.
    enum Exit { case remove, release }

    /// One line a name: it stays the same line when the install becomes an
    /// instance while another farcast works on it.
    var id: String { name }
    let name: String
    let resume: InstallResume
    let standing: String
    var age: String? = nil
    /// Seven days old or more, by farcast's word.
    var isStale = false
    var exit: Exit? = nil
    /// Its cluster may be there: farcast lists it as one that asked for one.
    private var mayHaveACluster = false
    /// A removal of it would delete another install's cluster, as far as
    /// farcast last said (`InstallFlow.mayBeAnothers`). So none is offered.
    private var isAnothers = false

    init(_ pending: PendingInstall) {
        name = pending.name
        resume = InstallResume(pending)
        standing = switch (resume, pending.state) {
        case (.showSetup, .keysMade): "This \(InstallWords.device)'s keys are made. Next, you introduce it to Google."
        case (.removeOnly, _): "What this \(InstallWords.device) kept of this install is gone. Only removing it is left."
        case (.explain(.unreadable), _): "Its file on this \(InstallWords.device) cannot be read."
        default: Self.words(resume)
        }
        age = pending.ageDays.map(Self.age)
        isStale = pending.stale && resume != .atWork
        switch resume {
        case .showSetup, .verifyAgain, .plan: exit = .remove
        case .finishCreate, .finishParts, .finishRelease, .done, .removeOnly, .atWork, .explain: break
        }
    }

    /// An instance's record, with the pending entry of the same name beside
    /// it where there is one: one line, that says how the instance stands and
    /// goes on where the flow does. farcast abandons no install that has a
    /// record, and the way out is offered only where it takes a release, and
    /// where that would not delete another install's cluster (`isAnothers`).
    init(_ instance: InstanceListing, beside entry: PendingInstall? = nil, resume: InstallResume, isAnothers: Bool = false) {
        name = instance.name
        self.resume = resume
        self.isAnothers = isAnothers && resume != .atWork
        let held = InstallStanding(entry: entry, record: instance)
        mayHaveACluster = held.clusterMayExist
        let isMade = instance.status == .running || instance.status == .unreachable
        standing = switch resume {
        // Whoever goes on with it is asked again before anything is made.
        case .finishCreate where self.isAnothers, .finishParts where self.isAnothers:
            "\(InstallWords.meaning(.clusterForeign)) If the other one is gone, go on: FarCast asks Google again."
        case .finishRelease where self.isAnothers: InstallWords.removingAnothers
        case .explain(let reason) where self.isAnothers: "\(Self.words(.explain(reason))) \(InstallWords.meaning(.clusterForeign))"
        case .finishParts where instance.status == .unreachable: "Its cluster runs and bills, and was not reachable. The rest of FarCast is not on it yet."
        case .explain(.unreadable) where instance.problem != nil: "Its record on this \(InstallWords.device) cannot be read, so nobody here can say whether it runs and bills."
        case .finishRelease where held.isHandOff: "Its removal began and did not finish. No cluster was ever asked for, so nothing bills."
        // What stands beside it, or in it, says nothing of what was made.
        case .explain(.unreadable), .explain(.unknown): "\(Self.words(resume))\(held.clusterMayExist ? " Its cluster may be there, and bill." : "")"
        case .explain(.anotherRoute), .explain(.keysElsewhere):
            (isMade ? "Its cluster runs and bills, and not every part of FarCast is on it yet. "
                : held.isHandOff ? "It was agreed to, and stopped before it asked for a cluster. "
                : "Creating it did not finish. The cluster may still be created, and billing. ") + Self.words(resume)
        default: Self.words(resume)
        }
        // One already being released goes on with that.
        if resume != .finishRelease, held.canBeReleased, !self.isAnothers { exit = .release }
    }

    private static func words(_ resume: InstallResume) -> String {
        switch resume {
        case .showSetup: "Waiting for the paste in Google, and the line it prints."
        case .verifyAgain: "The line is back. Next, FarCast checks it with Google."
        case .plan: "Google accepted the setup. Next, you see the cost and decide."
        case .finishCreate: "Creating it did not finish. The cluster may still be created, and billing."
        case .finishParts: "Its cluster runs and bills, and not every part of FarCast is on it yet."
        case .finishRelease: "Its removal began and did not finish. What is left may still bill."
        // Whether its storage is open too, no file of this Mac's says.
        case .done: "Every part of it is installed, and its spending is watched."
        case .removeOnly: "Only removing it is left."
        // It may install it, or remove it: the listing does not say which.
        case .atWork: "\(InstallWords.anotherAtWork) What there is of it may bill."
        case .explain(.unreadable): "What this \(InstallWords.device) holds of it cannot be read."
        case .explain(.deviceAdd): "A device being added to an instance, not an install."
        case .explain(.unknown): "This FarCast does not know the state it is in."
        case .explain(.anotherRoute): "Only Terminal can finish it."
        case .explain(.keysElsewhere): "This \(InstallWords.device) does not hold all of its keys, so it cannot finish it."
        }
    }

    static func age(_ days: Int) -> String {
        switch days {
        case ...0: "Begun today"
        case 1: "Begun yesterday"
        default: "Begun \(days) days ago"
        }
    }

    var group: Group {
        switch resume {
        case .done: .ready
        case .atWork: .atWork
        case .explain: .stuck
        case .showSetup, .verifyAgain, .plan, .finishCreate, .finishParts, .finishRelease, .removeOnly: .unfinished
        }
    }

    /// The one button that goes on.
    var action: String {
        switch resume {
        case .showSetup, .verifyAgain, .plan, .finishCreate, .finishParts, .finishRelease: "Go on"
        case .removeOnly: "Remove it"
        case .done: "Open it"
        case .atWork: "Look again"
        case .explain: "What to do"
        }
    }

    /// The same, with its name, over the tile of the only one there is.
    var invitation: String {
        switch resume {
        case .done: "Open \(Display.name(name))"
        case .removeOnly: "Remove \(Display.name(name))"
        case .explain: "What to do about \(Display.name(name))"
        case .finishRelease where isAnothers: "What to do about \(Display.name(name))"
        case .finishRelease: "Finish removing \(Display.name(name))"
        case .atWork: "Look again at \(Display.name(name))"
        default: "Go on with \(Display.name(name))"
        }
    }

    /// Where it stands, in the fewest words.
    var short: String {
        if isAnothers { return "The cluster there \(resume == .finishRelease ? "was" : "is") another install's" }
        return switch resume {
        case .showSetup: "Before the paste in Google"
        case .verifyAgain: "Google has not said yes yet"
        case .plan: "Ready to install"
        case .finishCreate: "Stopped half way, and may bill"
        case .finishParts: "Not all of it is up, and it bills"
        case .finishRelease: "Its removal stopped half way\(mayHaveACluster ? ", and it may bill" : "")"
        case .done: "All of it is installed"
        case .atWork: "farcast is still working on it"
        case .removeOnly: "Only removing it is left"
        case .explain(.deviceAdd): "A device being added, not an install"
        case .explain(.anotherRoute), .explain(.keysElsewhere): "Not finished, and not from here"
        case .explain: "FarCast cannot go on with it"
        }
    }

    var symbol: String {
        switch resume {
        case .done: "checkmark.seal"
        case .atWork: "hourglass"
        case .explain: "questionmark.folder"
        case .removeOnly, .finishRelease: "trash"
        default: "arrow.uturn.forward"
        }
    }

    /// What this Mac holds, a name once: the instances first, since they may
    /// bill. Of which of them the cluster is another install's no listing
    /// says, so that is asked of `isAnothers`.
    static func all(_ listing: InstallListing, isAnothers: (String) -> Bool = { _ in false }) -> [StartEntry] {
        let recorded = Set(listing.instances.map(\.name))
        return listing.instances.map { instance in
            let entry = listing.pending.first { $0.name == instance.name }
            return StartEntry(
                instance, beside: entry, resume: InstallResume(instance.name, in: listing) ?? InstallResume(instance),
                isAnothers: isAnothers(instance.name)
            )
        } + listing.pending.filter { !recorded.contains($0.name) }.map { StartEntry($0) }
    }
}
