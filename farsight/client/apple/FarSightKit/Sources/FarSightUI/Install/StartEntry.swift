import FarSightCore

/// One line of the first screen: an install or an instance this Mac holds,
/// where it stands in words, and the one thing to do next.
struct StartEntry: Identifiable, Equatable {
    enum Group: CaseIterable {
        /// The wizard goes on with it.
        case unfinished
        case ready
        /// Only an explanation is left.
        case stuck

        var title: String {
            switch self {
            case .unfinished: "Not finished"
            case .ready: "Ready"
            case .stuck: "FarCast cannot go on with these"
            }
        }
    }

    /// The way to be rid of it, kept quieter than the way on.
    enum Exit { case remove, release }

    let name: String
    let id: String
    let resume: InstallResume
    let standing: String
    var age: String? = nil
    /// Seven days old or more, by farcast's word.
    var isStale = false
    var exit: Exit? = nil

    init(_ pending: PendingInstall) {
        name = pending.name
        id = "pending/\(pending.name)"
        resume = InstallResume(pending)
        standing = switch (resume, pending.state) {
        case (.showSetup, .keysMade): "This \(InstallWords.device)'s keys are made. Next, you introduce it to Google."
        case (.removeOnly, _): "What this \(InstallWords.device) kept of this install is gone. Only removing it is left."
        case (.explain(.unreadable), _): "Its file on this \(InstallWords.device) cannot be read."
        default: Self.words(resume)
        }
        age = pending.ageDays.map(Self.age)
        isStale = pending.stale
        switch resume {
        case .showSetup, .verifyAgain, .plan: exit = .remove
        case .finishCreate, .finishParts, .finishRelease, .done, .removeOnly, .explain: break
        }
    }

    init(_ instance: InstanceListing) {
        name = instance.name
        id = "instance/\(instance.name)"
        resume = InstallResume(instance)
        standing = switch (resume, instance.status) {
        case (.finishParts, .unreachable): "Its cluster runs and bills, and was not reachable. The rest of FarCast is not on it yet."
        case (.explain(.unreadable), _): "Its record on this \(InstallWords.device) cannot be read."
        default: Self.words(resume)
        }
        switch resume {
        case .finishCreate, .finishParts, .done: exit = .release
        case .showSetup, .verifyAgain, .plan, .finishRelease, .removeOnly, .explain: break
        }
    }

    private static func words(_ resume: InstallResume) -> String {
        switch resume {
        case .showSetup: "Waiting for the paste in Google, and the line it prints."
        case .verifyAgain: "The line is back. Next, FarCast checks it with Google."
        case .plan: "Google accepted the setup. Next, you see the cost and decide."
        case .finishCreate: "Creating it did not finish. The cluster may still be created, and billing."
        case .finishParts: "Its cluster runs and bills, and not every part of FarCast is on it yet."
        case .finishRelease: "Its removal began and did not finish. What is left may still bill."
        case .done: "All of it is up, and its spending is watched."
        case .removeOnly: "Only removing it is left."
        case .explain(.unreadable): "What this \(InstallWords.device) holds of it cannot be read."
        case .explain(.deviceAdd): "A device being added to an instance, not an install."
        case .explain(.unknown): "This FarCast does not know the state it is in."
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
        case .explain: "What to do"
        }
    }

    /// The same, with its name, over the tile of the only one there is.
    var invitation: String {
        switch resume {
        case .done: "Open \(Display.name(name))"
        case .removeOnly: "Remove \(Display.name(name))"
        case .explain: "What to do about \(Display.name(name))"
        case .finishRelease: "Finish removing \(Display.name(name))"
        default: "Go on with \(Display.name(name))"
        }
    }

    /// Where it stands, in the fewest words.
    var short: String {
        switch resume {
        case .showSetup: "Before the paste in Google"
        case .verifyAgain: "Google has not said yes yet"
        case .plan: "Ready to install"
        case .finishCreate: "Stopped half way, and may bill"
        case .finishParts: "Not all of it is up, and it bills"
        case .finishRelease: "Its removal stopped half way, and it may bill"
        case .done: "All of it is up"
        case .removeOnly: "Only removing it is left"
        case .explain(.deviceAdd): "A device being added, not an install"
        case .explain: "FarCast cannot go on with it"
        }
    }

    var symbol: String {
        switch resume {
        case .done: "checkmark.seal"
        case .explain: "questionmark.folder"
        case .removeOnly, .finishRelease: "trash"
        default: "arrow.uturn.forward"
        }
    }

    /// An instance's record beside an install's entry of the same name: one
    /// line, going on where the flow does. farcast neither removes the one
    /// nor releases the other while both are there, so no way out is shown.
    private init(both name: String, resume: InstallResume) {
        self.name = name
        id = "instance/\(name)"
        self.resume = resume
        standing = Self.words(resume)
    }

    /// What this Mac holds, a name once: the instances first, since they may
    /// bill.
    static func all(_ listing: InstallListing) -> [StartEntry] {
        let recorded = Set(listing.instances.map(\.name)), begun = Set(listing.pending.map(\.name))
        return listing.instances.map { instance in
            guard begun.contains(instance.name), let resume = InstallResume(instance.name, in: listing) else { return StartEntry(instance) }
            return StartEntry(both: instance.name, resume: resume)
        } + listing.pending.filter { !recorded.contains($0.name) }.map(StartEntry.init)
    }
}
