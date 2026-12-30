import FarSightCore

/// A removal: an install not finished, taken out of Google by the operator's
/// paste and then off this device; or a FarCast that was made, deleted at
/// Google first and its setup taken out by the same paste after. In those
/// orders, since each paste takes away what the other half still needs.
extension InstallJourney {
    var isErasing: Bool {
        if case .confirm = flow.running { isRemoving } else { false }
    }

    /// What is to be pasted into Cloud Shell on the screen it is on: a
    /// release's comes once the release is done.
    var teardownBlock: (text: String, sha256: String)? {
        switch flow.screen {
        case .abandon, .removed:
            if case .block(let text, let sha256) = flow.teardown { (text, sha256) } else { nil }
        default: nil
        }
    }

    /// farcast knows no such install any more: nothing here can remove it.
    var isGone: Bool {
        guard flow.screen == .abandon, flow.running == nil, flow.plan == nil, teardownBlock == nil else { return false }
        return flow.failure?.kind == .installState || flow.failure?.kind == .nameTaken
    }

    private var hasTeardown: Bool { if case .block = flow.teardown { true } else { false } }

    /// The setup may be in Google, and nothing here can name what it made.
    var isSetupLost: Bool { if case .idsGone = flow.teardown { true } else { false } }

    /// An erasing began and did not end well: farcast may have lost the
    /// teardown with the rest, and this screen may hold the only copy.
    var isLastCopy: Bool {
        guard flow.screen == .abandon, !isErasing, !flow.canConfirm, case .block = flow.lastTeardown else { return false }
        return true
    }

    /// Nothing is left to do at Google first, as far as anyone can say.
    private var isTornDown: Bool { teardownBlock == nil || flow.teardownSeen || removesAnyway }
    /// The setup is known to have run, and not only to have been shown.
    var didSetupRun: Bool { flow.didSetupRun || flow.screen == .release || flow.screen == .removed(.release) }

    var removalTitle: String {
        switch flow.screen {
        case .explain(.unreadable): "FarCast cannot read \(name)"
        case .explain(.deviceAdd): "\(name) is not an install"
        case .explain(.unknown): "FarCast does not know where \(name) stands"
        case .removed: "\(name) is removed"
        default: isErasing ? "Removing \(name)" : isGone ? "Nothing to remove" : "Remove \(name)?"
        }
    }

    var removalAbout: String {
        switch flow.screen {
        case .explain: return "Here is why, and what you can do."
        case .removed:
            if isSetupLost { return Self.lostSetup }
            return teardownBlock == nil || flow.teardownSeen ? "Nothing is left for you to do." : "One paste is left, and only you can do it."
        case .release:
            return isErasing ? "It cannot be stopped once it has begun." : "It deletes this FarCast at Google, which ends its billing. It cannot be undone."
        default:
            if isErasing { return "Its keys go, and then the rest of it." }
            if isGone { return "This \(InstallWords.device) holds no such install any more." }
            guard flow.plan != nil || teardownBlock != nil else { return flow.failure == nil ? "One moment." : "\(couldNotLook)." }
            if isSetupLost { return Self.lostSetup }
            guard teardownBlock != nil else { return "What is left of it is on this \(InstallWords.device)." }
            if isLastCopy { return "\(flow.didSetupRun ? "Take" : "If you pasted the setup, take") it out of Google now, while the teardown is still here." }
            return flow.didSetupRun ? "First take its setup out of Google. Then this \(InstallWords.device) forgets it."
                : "If you pasted the setup, take it out of Google first. Then this \(InstallWords.device) forgets it."
        }
    }

    private static let lostSetup = "If you pasted its setup, what it made is still in Google. Only you can remove it."

    /// What stands where farcast could not say what there is to remove:
    /// nothing was changed only where nothing was begun.
    var couldNotLook: String {
        if flow.screen == .release { return "It may still be there, and bill" }
        return flow.lastTeardown == nil ? "Nothing was changed" : "Some of it may be gone already"
    }

    // MARK: - The bar

    /// The way out that changes nothing. A release may have begun before, so
    /// leaving it is not to say that the FarCast is kept.
    var leaveName: String? {
        switch flow.screen {
        case .abandon:
            if isErasing { nil } else if isLastCopy { flow.teardownSeen ? "Back to the start" : "Leave anyway" } else { isGone ? "Back to the start" : "Keep it" }
        case .release: isErasing ? nil : "Not now"
        case .removed: teardownBlock != nil && !flow.teardownSeen ? "Leave anyway" : nil
        default: nil
        }
    }

    func leave() {
        if case .removed = flow.screen { model.send(.home) } else { model.send(.back) }
    }

    /// The removal's one act; nil where there is none to press.
    var actName: String? {
        switch flow.screen {
        case .abandon, .release:
            if isErasing || isGone { return nil }
            guard flow.running == nil else { return "Remove it" }
            // farcast's reason may stand over a plan that is good.
            if flow.screen == .abandon { return flow.canConfirm ? "Remove it" : "Try again" }
            if flow.plan == nil || flow.failure != nil || flow.plan?.isConfirmable == false { return "Try again" }
            return "Remove it"
        case .removed: return "Done"
        case .explain: return "Back to the start"
        default: return nil
        }
    }

    /// Whether that act deletes or erases something.
    var isActDestructive: Bool { actName == "Remove it" }

    var canAct: Bool {
        switch flow.screen {
        case .abandon, .release: actName == "Try again" ? flow.running == nil : flow.canConfirm && isTornDown
        case .removed: teardownBlock == nil || flow.teardownSeen
        default: true
        }
    }

    func act() {
        guard canAct, let actName else { return }
        switch flow.screen {
        case .abandon, .release:
            if let project = flow.plan?.project, !project.isEmpty { leftProject = project }
            model.send(actName == "Try again" ? .tryAgain : .confirm)
            // What was said over this plan does not answer the next one.
            picked[.removal] = nil
            beginPaste()
        default: model.send(.home)
        }
    }

    /// What the act waits for, or what is under way.
    var removalHint: (text: String, isWorking: Bool)? {
        if isErasing { return (flow.screen == .release ? "Google is deleting it…" : "Erasing it from this \(InstallWords.device)…", true) }
        if flow.running != nil { return ("Reading what there is to remove…", true) }
        if isLastCopy, !flow.teardownSeen { return ("\(didSetupRun ? "Google still keeps the setup." : "If you pasted the setup, Google still keeps it.") This text may be gone once you leave", false) }
        guard !canAct else { return nil }
        switch flow.screen {
        case .abandon: return ("Take it out of Google first, or say that there is nothing to take out", false)
        case .release: return flow.canGoAhead || flow.plan == nil ? nil : ("Type its name to remove it", false)
        case .removed: return ("\(didSetupRun ? "Google still keeps the setup." : "If you pasted the setup, Google still keeps it.") This text is gone once you leave", false)
        default: return nil
        }
    }

    // MARK: - The help

    /// Where the operator is in the teardown's four rows.
    private var isTearingDown: Bool {
        teardownBlock != nil && !flow.teardownSeen && !removesAnyway && !isErasing
    }

    func removalHelp(_ pick: String?) -> InstallHelp {
        var help = removalWords(pick)
        if let failure = flow.failure {
            let part = flow.screen == .release ? " It may still be there, and bill: Try again looks at what is left." : ""
            help.notice = (.problem, Display.message(failure.message) + part)
        } else if let block = flow.plan?.blocks.first {
            help.notice = (.problem, Display.message(block.message))
        } else if flow.note == .planChanged, flow.plan != nil {
            help.notice = (.warning, InstallWords.planChanged)
        }
        if help.acts.isEmpty, flow.plan != nil, !isErasing, pick == nil, !isTearingDown {
            help.acts = [.init(title: "Every detail…") { [weak self] in self?.reading = .plan }]
        }
        return help
    }

    private func removalWords(_ pick: String?) -> InstallHelp {
        if case .explain(let reason) = flow.screen { return explained(reason) }
        switch pick {
        case "anyway":
            return InstallHelp(
                symbol: "arrow.right.to.line", title: flow.didSetupRun ? "The teardown cannot run" : "You never pasted it",
                text: [
                    flow.didSetupRun ? "The project is gone, or nobody can reach it any more." : "Then there is nothing in Google to take out.",
                    "The next page shows the teardown for the last time.",
                ],
                // Said unasked, in a narrow window too.
                notice: (.warning, flow.didSetupRun ? "What the setup made is left in Google." : "If the setup did make something, that is left in Google.")
            )
        case "policy":
            return InstallHelp(
                symbol: "building.columns", title: "Another way in",
                text: [
                    "Where an organization's policy refuses certificates, farcast can install from a terminal with a key that Google makes: farcast install --google-made-key <file>",
                    "Such a key can be copied and does not expire, so farcast asks about it by itself.",
                ]
            )
        case "project": return projectStays
        default: break
        }
        if isTearingDown { return teardownHelp }
        switch flow.screen {
        case .removed: return removedHelp
        case .release:
            return InstallHelp(
                symbol: "trash", title: "What goes", text: [
                    "The cluster, everything on it and what it stored. Nobody can get any of it back.",
                ] + (hasTeardown ? ["After it, one more paste at Google takes the setup out. FarCast shows you that when this is done."] : [])
            )
        default:
            if isSetupLost { return lookYourself }
            if isGone { return InstallHelp(symbol: "questionmark.folder", title: "It is not here", text: ["The start shows what this \(InstallWords.device) holds now, and what you can do with it."]) }
            guard flow.plan != nil || teardownBlock != nil else { return InstallHelp(symbol: "trash", title: "One moment", text: ["FarCast reads what there is to remove. Nothing is removed before you say so."]) }
            let reason: [String] = if case .neverShown(let reason) = flow.teardown { [Display.message(reason)] } else { [] }
            return InstallHelp(symbol: "trash", title: "Then it is forgotten", text: reason + ["This \(InstallWords.device) erases its keys and its notes of the install. Nobody can get them back."] + (teardownBlock == nil ? [] : ["After that, nothing here can show the teardown again."]))
        }
    }

    private var removedHelp: InstallHelp {
        if teardownBlock != nil { return projectStays }
        switch flow.lastTeardown {
        case .idsGone: return lookYourself
        case .neverShown(let reason): return InstallHelp(symbol: "checkmark.seal", title: "That was all", text: [Display.message(reason)])
        case .block, nil: return InstallHelp(symbol: "checkmark.seal", title: "That was all", text: ["Its keys are erased from this \(InstallWords.device)."])
        }
    }

    /// What an install whose own IDs are gone leaves, before it is removed and
    /// after. It carries a notice, which a narrow window shows unasked.
    private var lookYourself: InstallHelp {
        let reason: String = if case .idsGone(let reason) = flow.teardown { Display.message(reason) } else { "" }
        return InstallHelp(
            symbol: "exclamationmark.triangle", title: "Look in Google yourself", text: [reason],
            notice: (.warning, "If you pasted its setup, what that made is still there. \(Self.byHand)"),
            address: .projects
        )
    }

    /// What a setup made, where nothing here can name it: its project first,
    /// which is linked to the operator's billing and takes the rest along.
    private static let byHand = "If it made a project for this, that has a random name and is linked to your billing: shut it down, and the rest goes with it. "
        + "In a project of your own, remove a workload identity pool, its two providers and three service accounts."

    /// The teardown leaves the project, which only its owner shuts down. A
    /// removal does not know whose project it was before.
    private var projectStays: InstallHelp {
        InstallHelp(
            symbol: "folder", title: "The project stays",
            text: [
                "If the setup made a project for this, the teardown leaves it, empty and still linked to your billing. By itself it bills nothing, and you can shut it down in Google Cloud.",
                "If you gave it a project of your own, leave that one: shutting it down deletes everything in it.",
            ],
            address: .projects
        )
    }

    private var teardownHelp: InstallHelp {
        let read = InstallHelp.Act(title: "Read it first…") { [weak self] in self?.reading = .teardown }
        let command: PlanCommand = if case .removed(let command) = flow.screen { command } else { .abandon }
        return switch at {
        case 1: InstallHelp(
            symbol: "1.circle", title: "The same page as before", text: ["Check the picture at the top right: it must be the account that ran the setup."],
            drawing: .toolbar(.accountPicture)
        )
        case 2: InstallHelp(
            symbol: "2.circle", title: "Paste the teardown", text: ["\(GoogleWords.paste) It takes out what the setup made, and nothing else."],
            drawing: .terminal(.paste), acts: [read]
        )
        case 3: InstallHelp(
            symbol: "3.circle", title: "It asks once", text: ["It names the project. Type y and press Return.", "If Google then asks whether Cloud Shell can act for you, press Authorize."],
            drawing: .terminal(.teardownQuestion(command, project: flow.plan.flatMap { $0.project.isEmpty ? nil : $0.project } ?? leftProject))
        )
        default: InstallHelp(
            symbol: "4.circle", title: "Read how it ends",
            text: ["Two lines decide: the pool's must say “pool: deleted” or “pool: absent”, and the last one “Teardown complete.”",
                   "If it says the pool is kept, or ends “Teardown not complete” and names no policy, paste the same teardown again. If it stopped before it removed anything because the setup made nothing, there is nothing to take out."],
            drawing: .terminal(.teardownEnd)
        )
        }
    }

    // MARK: - What cannot be gone on with

    /// The install's entry, where it is that which cannot be read, and not a
    /// FarCast's record.
    private var tornEntry: PendingInstall? { flow.listing?.pending.first { $0.name == flow.name && $0.problem != nil } }

    /// farcast's own words for what is wrong with it.
    private var said: String? {
        tornEntry?.problem?.message ?? flow.listing?.instances.first { $0.name == flow.name }?.problem?.message
    }

    private func explained(_ reason: InstallResume.Reason) -> InstallHelp {
        let about = switch reason {
        case .unreadable where tornEntry != nil:
            "Its file here, pending.yaml, cannot be read. It holds the only list of what the setup made in Google, so FarCast can neither go on with it nor remove it."
        case .unreadable: "Its record here cannot be read, so FarCast cannot say whether it runs. It may, and bill, in your Google project."
        case .deviceAdd: "It is a device being added to a FarCast you have. This FarCast cannot finish or remove it: that comes with adding a device."
        case .unknown: "The farcast here recorded something this app has no word for, so the app does not guess. A newer farcast may have made it."
        }
        return InstallHelp(
            symbol: "questionmark.folder", title: "Why", text: [about],
            notice: said.map { (.problem, "The reason: \(Display.message($0))") }, address: reason == .unreadable ? .projects : nil
        )
    }

    /// What the operator can do about it, in order.
    func ways(out reason: InstallResume.Reason) -> [String] {
        switch reason {
        case .unreadable where tornEntry != nil: [
            "If you have a backup of this \(InstallWords.device), put pending.yaml back from it. Then come back to the start and go on.",
            "Without one, remove what its setup made in Google's console. \(Self.byHand) "
                + "Then remove the folder pending/\(name) from FarCast's configuration folder yourself.",
        ]
        case .unreadable: [
            "If you have a backup of this \(InstallWords.device), put the record back from it. Then come back to the start.",
            "Without one, look through your projects in Google's console, under Kubernetes Engine, for a cluster named farcast-\(name). While it is there, it bills.",
            "To end the billing: if that project was made for this alone, shut the project down. If not, delete the cluster, and its load balancer, "
                + "image registry and storage where you find them. Either way, what it held is lost.",
        ]
        case .deviceAdd: ["Leave it as it is. It does not stand in the way of an install."]
        case .unknown: ["Use this app and a farcast from the same release, then come back to the start."]
        }
    }
}
