import FarSightCore

/// A removal: an install not finished, taken out of Google by the operator's
/// paste and then off this device; or a FarCast that was made, deleted at
/// Google first and its setup taken out by the same paste after. In those
/// orders, since each paste takes away what the other half still needs.
extension InstallJourney {
    var isErasing: Bool {
        if case .confirm = flow.running { isRemoving } else { false }
    }

    /// What the operator may do while farcast erases. It finishes without the
    /// app, but the text that it says once, as it ends, only the app hears;
    /// and one that it says no more only the app may have.
    var whileErasing: String {
        switch flow.onlyCopy {
        case nil: InstallWords.whileInstalling
        case .some(let only) where only.isComing: "Keep FarCast itself open: as it ends, farcast says once what takes the setup out of Google."
        case .some: "Keep FarCast itself open: it may have the only copy left of what takes the setup out of Google."
        }
    }

    /// What is to be pasted into Cloud Shell on the screen it is on: a
    /// release's comes with its result, once the release is done.
    var teardownBlock: (text: String, sha256: String)? {
        switch flow.screen {
        // Pasted now, it could take away what another farcast is using.
        case .abandon where flow.isAnotherAtWork: nil
        case .abandon, .removed:
            if case .block(let text, let sha256) = flow.teardown { (text, sha256) } else { nil }
        default: nil
        }
    }

    /// farcast knows no such install any more, or no such FarCast: nothing
    /// here can remove it. What this device holds says so, and no refusal
    /// (`isNotFound`); and it is not said while the page holds what may be the
    /// only text that takes its setup out.
    var isGone: Bool {
        guard flow.failure != nil, flow.running == nil, flow.plan == nil, teardownBlock == nil, unreadAnswer == nil, !flow.isAnotherAtWork else { return false }
        return switch flow.screen {
        case .abandon: flow.isGone || isInstance
        case .release: flow.isGone
        default: false
        }
    }

    /// The install to be abandoned was gone on with meanwhile, and is an
    /// instance: it is removed as one, which deletes it at the provider. This
    /// device's listing says so, and where nobody could look, farcast's word
    /// that it abandons no such thing.
    var isInstance: Bool {
        guard flow.screen == .abandon else { return false }
        guard let held = flow.standing else { return flow.failure?.kind == .installState || flow.failure?.kind == .nameTaken }
        return held.record != nil
    }

    /// A removal ended with an answer that nobody could read, and nobody has
    /// seen since whether it is done.
    private var mayBeRemoved: Bool {
        if case .removed = flow.screen { return false }
        return unreadAnswer != nil && flow.standing == nil && !isErasing
    }

    /// There is a block, here already or in what the release will answer.
    private var hasTeardown: Bool { flow.teardown.map { $0.reason == nil } ?? false }

    /// The setup may be in Google, and nothing here can name what it made.
    var isSetupLost: Bool {
        if case .idsGone = flow.teardown { true } else { isTeardownUnheard }
    }

    /// The release is done, and its answer did not arrive, which held the
    /// only text that takes its setup out.
    var isTeardownUnheard: Bool {
        if case .removed = flow.screen, case .hashOnly = flow.lastTeardown { true } else { false }
    }

    /// What farcast printed as the removal ended, where there is no text to
    /// paste and it may be in there: on every page of a removal that has it.
    var unreadAnswer: UnreadAnswer? { flow.offeredAnswer }

    /// An erasing began and did not end well: farcast may have lost the
    /// teardown with the rest, and this screen may hold the only copy.
    var isLastCopy: Bool { flow.isTeardownLastCopy }
    /// Whether what is on screen may still be agreed to beside it.
    var isLastCopySpent: Bool { isLastCopy && !flow.isPlanOpen }
    /// The same while farcast erases once more, and will print no other.
    var isLastCopyErasing: Bool { isErasing && flow.onlyCopy.map { !$0.isComing && !$0.isUnread } == true }

    /// What is said of such a text while another farcast is at work, and the
    /// page shows none (`teardownBlock`).
    var keptBack: String? {
        guard flow.onlyCopy?.isKeptBack == true else { return nil }
        return "Until you leave, FarCast keeps the text that takes the setup out of Google, and shows it again once the other farcast is done. It may be the only copy."
    }

    /// What is said over a teardown that farcast has no newer text for, since
    /// something changed.
    static let olderTeardown = "This text is from before something changed, and it may not name all that is in Google now. Once it has run, look there yourself."

    /// Nothing is left to do at Google first, as far as anyone can say.
    private var isTornDown: Bool { teardownBlock == nil || flow.teardownSeen || removesAnyway }
    /// The setup is known to have run, and not only to have been shown.
    var didSetupRun: Bool {
        if case .removed(let command) = flow.screen, command.isRelease { return true }
        return flow.didSetupRun || flow.screen == .release
    }

    /// There is only this Mac left to do: an earlier release deleted all of
    /// it at Google and stopped, or its install never asked for a cluster.
    var isOnlyHere: Bool {
        flow.screen == .release && flow.plan.map { $0.isConfirmable && !$0.deletesAtTheProvider } == true
    }

    /// The release on screen goes by the name, and the cluster it deletes at
    /// Google is another install's, as far as farcast last said. So no word
    /// here calls that one this FarCast, nor says that a bill ends.
    var deletesAnothers: Bool { flow.screen == .release && flow.wouldDeleteAnothers && !isOnlyHere }
    /// What stands over the box for the name then.
    var warnsOfAnothers: String? { !deletesAnothers ? nil : mayHaveDeleted ? InstallWords.mayHaveDeletedAnothers : InstallWords.deletesAnothers }
    /// Whose the cluster is, on a page that offers no removal.
    var saysAnothers: String { hasBegun ? InstallWords.removingAnothers : InstallWords.meaning(.clusterForeign) }

    /// What nobody can read again after `plan`.
    func lost(by plan: PlanDocument) -> [String] {
        plan.losses.map { $0 == .applicationsFiles && deletesAnothers ? "what the other install's applications keep in the cluster" : PlanWords.lost($0) }
    }

    var removalTitle: String {
        switch flow.screen {
        case .explain(.unreadable): "FarCast cannot read \(name)"
        case .explain(.deviceAdd): "\(name) is not an install"
        case .explain(.unknown): "FarCast does not know where \(name) stands"
        case .explain(.anotherRoute), .explain(.keysElsewhere): "FarCast cannot finish \(name) here"
        case .removed: flow.leftover == nil ? "\(name) is removed" : "Not all of \(name) is removed"
        default: isErasing ? "Removing \(name)" : flow.isAnotherAtWork ? Self.atWork : mayBeRemoved ? "\(name) may be removed" : !isGone ? "Remove \(name)?"
            : isInstance ? "\(name) is a FarCast now" : "Nothing to remove"
        }
    }

    var removalAbout: String {
        switch flow.screen {
        case .explain: return "Here is why, and what you can do."
        case .removed:
            if isTeardownUnheard { return "What its setup made is still in Google. Only you can remove it." }
            if isSetupLost { return Self.lostSetup }
            guard teardownBlock == nil || flow.teardownSeen else { return "One paste is left, and only you can do it." }
            return flow.leftover == nil ? "Nothing is left for you to do." : "Some of it is still on this \(InstallWords.device)."
        case .release:
            // Google takes its time over a cluster; what is only here goes at
            // once.
            if isErasing { return "\(deletesAtGoogle ? "It can take a few minutes, and" : "It") cannot be stopped once it has begun." }
            if flow.isAnotherAtWork { return Self.finishesItself }
            if mayBeRemoved { return Self.unreadEnd }
            if isGone { return "This \(InstallWords.device) holds no such FarCast any more." }
            if flow.foundData != nil {
                let found = hasBegun ? "Its removal began, and its storage still holds data." : flow.standing == nil ? "Its storage holds data." : "Its storage holds data. Nothing is deleted yet."
                return !deletesAnothers ? found
                    : "The cluster at Google \(mayHaveDeleted ? "was another FarCast install's, and may be gone already." : "is another FarCast install's, and so is its bill.") \(found)"
            }
            // What it deletes is the plan's to say, and there is none to go by.
            if flow.failure != nil, !flow.isPlanOpen { return "\(couldNotLook)." }
            guard flow.plan != nil else { return "One moment." }
            return isOnlyHere ? "There is no cluster to delete at Google. What there is of it is on this \(InstallWords.device)."
                : deletesAnothers ? (mayHaveDeleted ? "The cluster at Google with its name was another FarCast install's, and so was its bill. If it is still there, this deletes it."
                    : "The cluster it deletes at Google is another FarCast install's, and so is its bill.") + "\(deletesData ? " What this one stored goes too." : "") It cannot be undone."
                : deletesData ? "It deletes this FarCast at Google, and everything it stored, which ends its billing. It cannot be undone."
                : "It deletes this FarCast at Google, which ends its billing. It cannot be undone."
        default:
            if isErasing { return "Its keys go, and then the rest of it." }
            if flow.isAnotherAtWork { return Self.finishesItself }
            if mayBeRemoved { return Self.unreadEnd }
            if isGone { return isInstance ? "Its install was gone on with, so this app removed nothing." : "This \(InstallWords.device) holds no such install any more." }
            guard flow.plan != nil || teardownBlock != nil else { return flow.failure == nil ? "One moment." : "\(couldNotLook)." }
            if isSetupLost { return Self.lostSetup }
            guard teardownBlock != nil else { return "What is left of it is on this \(InstallWords.device)." }
            // Another farcast may have made a FarCast of it, which needs what
            // this text takes away.
            if isNotFound { return "\(couldNotLook). Try again before you paste the teardown: if it is a FarCast by now, it needs what the setup made." }
            if isLastCopy { return "\(flow.didSetupRun ? "Take" : "If you pasted the setup, take") it out of Google now, while the teardown is still here." }
            return flow.didSetupRun ? "First take its setup out of Google. Then this \(InstallWords.device) forgets it."
                : "If you pasted the setup, take it out of Google first. Then this \(InstallWords.device) forgets it."
        }
    }

    private static let lostSetup = "If you pasted its setup, what it made is still in Google. Only you can remove it."
    private static let unreadEnd = "farcast ended, and this app could not read what it said. Copy that before you leave."

    /// What stands where farcast could not say what there is to remove:
    /// this app changed nothing only where it began nothing.
    var couldNotLook: String {
        if deletesAnothers {
            return "\(isNotFound ? "farcast found no such FarCast here. " : "")The cluster at Google with its name "
                + (mayHaveDeleted ? "was another install's. It may be gone already, or still there and bill" : "is another install's, and bills")
        }
        if isNotFound { return "farcast found no such \(flow.screen == .release ? "FarCast" : "install") here. What there is of \(name) may still bill" }
        if flow.screen == .release { return flow.nothingBills ? "It is still on this \(InstallWords.device), and nothing bills" : "It may still be there, and bill" }
        return flow.lastTeardown == nil ? "FarCast changed nothing" : "Some of it may be gone already"
    }

    /// farcast found nothing to remove, and nobody could look why. It looks
    /// for the one thing it was asked to remove: an install that became a
    /// FarCast meanwhile it does not find, nor one that never became any.
    private var isNotFound: Bool { flow.failure?.kind == .notFound && flow.standing == nil }

    // MARK: - A release that finds data

    /// The plan on screen, or the release under way, deletes what the
    /// instance stored.
    var deletesData: Bool { flow.plan?.command == .release(deletesData: true) }

    /// farcast marks the record before it deletes anything. What it came to
    /// by then no file here says.
    var hasBegun: Bool { flow.standing?.isBeingReleased == true }
    /// So nobody can say then that the cluster still stands, nor where nobody
    /// has looked since a run failed.
    private var mayHaveDeleted: Bool { hasBegun || flow.standing == nil }

    /// What the operator is told before they may ask for a release that
    /// deletes the data: that there is some, that nobody gets it back, and,
    /// where farcast met it only as it ran, what was deleted by then. Empty
    /// where none was found.
    var foundData: [String] {
        guard let found = flow.foundData else { return [] }
        var words = ["The data is what your applications stored. FarCast deletes it only if you say so, and that cannot be undone: nobody can read it again."]
        let mayBeGone = "\(deletesAnothers ? "The other install's cluster and this one's" : "Its cluster and its") image registry may be gone already. Its storage is not."
        if flow.wasRefusedForData {
            let then = flow.standing == nil ? "What was deleted by then is not known." : hasBegun ? mayBeGone : "Nothing was deleted before that."
            words.append("FarCast found it only after you said yes. \(then)")
        } else if hasBegun {
            words.append("A removal of it began before. \(mayBeGone)")
        } else if flow.standing == nil, !flow.isLooking {
            words.append("FarCast could not see whether a removal of it began before. Try again looks.")
        }
        if found == .byTheRun { words.append("FarCast could not look into its storage again since, so it cannot say here whether the data is still there.") }
        // Such a plan has no box for the name to say it over.
        return [flow.isPlanOpen ? nil : warnsOfAnothers].compactMap(\.self) + words
    }

    /// Asks what a removal that deletes the data too would do. It deletes
    /// nothing.
    func deleteData() {
        picked[.removal] = nil
        model.send(.deleteData)
    }

    // MARK: - The bar

    /// The way out that changes nothing. A release may have begun before, so
    /// leaving it is not to say that the FarCast is kept.
    var leaveName: String? {
        switch flow.screen {
        case .abandon:
            if isErasing { nil } else if isLastCopy { flow.teardownSeen ? "Back to the start" : "Leave anyway" } else if unreadAnswer != nil { "Leave anyway" } else { isGone || flow.isAnotherAtWork ? "Back to the start" : "Keep it" }
        case .release: isErasing ? nil : unreadAnswer != nil ? "Leave anyway" : isGone || flow.isAnotherAtWork ? "Back to the start" : "Not now"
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
            if flow.isAnotherAtWork { return againName }
            guard flow.running == nil else { return flow.isLooking ? "Try again" : "Remove it" }
            // farcast's reason may stand over a plan that is good.
            return flow.isPlanOpen ? "Remove it" : "Try again"
        case .removed: return "Done"
        case .explain: return "Back to the start"
        default: return nil
        }
    }

    /// The plan on screen deletes a storage, if that holds nothing.
    private var mayStopAtData: Bool {
        guard flow.screen == .release, !deletesData, let stored = flow.plan?.storedData else { return false }
        return stored != .noBucket && stored != .gone
    }

    /// Whether that act deletes or erases something.
    var isActDestructive: Bool { actName == "Remove it" }

    var canAct: Bool {
        switch flow.screen {
        case .abandon, .release: isActDestructive ? flow.canConfirm && isTornDown : flow.running == nil
        case .removed: teardownBlock == nil || flow.teardownSeen
        default: true
        }
    }

    func act() {
        guard canAct, let actName else { return }
        switch flow.screen {
        case .abandon, .release:
            if let project = flow.plan?.project, !project.isEmpty { leftProject = project }
            model.send(actName == "Remove it" ? .confirm : .tryAgain)
            // What was said over this plan does not answer the next one.
            picked[.removal] = nil
            beginPaste()
        default: model.send(.home)
        }
    }

    /// What the act waits for, or what is under way.
    var removalHint: (text: String, isWorking: Bool)? {
        if isErasing { return (erasing, true) }
        if flow.isLooking { return ("Looking what is left of it…", true) }
        if flow.running != nil { return ("Reading what there is to remove…", true) }
        if isLastCopy, !flow.teardownSeen, !flow.isAnotherAtWork { return ("\(didSetupRun ? "Google still keeps the setup." : "If you pasted the setup, Google still keeps it.") This text may be gone once you leave", false) }
        if unreadAnswer != nil { return ("What farcast said is gone once you leave", false) }
        guard !canAct, !isGone else { return nil }
        switch flow.screen {
        case .abandon: return ("Take it out of Google first, or say that there is nothing to take out", false)
        case .release: return flow.canGoAhead || flow.plan == nil ? nil : (deletesData ? "Type its name to remove it and what it stored" : "Type its name to remove it", false)
        case .removed: return ("\(didSetupRun ? "Google still keeps the setup." : "If you pasted the setup, Google still keeps it.") This text is gone once you leave", false)
        default: return nil
        }
    }

    /// Unless farcast's plan says that there is nothing left there.
    private var deletesAtGoogle: Bool { flow.screen == .release && flow.plan?.deletesAtTheProvider != false }

    /// What is under way, before farcast has named a step of it.
    var erasing: String {
        deletesAtGoogle ? "Google is deleting it…" : "Erasing it from this \(InstallWords.device)…"
    }

    // MARK: - The help

    /// Where the operator is in the teardown's four rows.
    private var isTearingDown: Bool {
        teardownBlock != nil && !flow.teardownSeen && !removesAnyway && !isErasing
    }

    func removalHelp(_ pick: String?) -> InstallHelp {
        if flow.isAnotherAtWork, !isErasing {
            var help = atWorkHelp
            // The panes have no place for farcast's own words here.
            help.notice = flow.failure.map { (.problem, Display.message($0.message)) }
            return help
        }
        var help = removalWords(pick)
        if let failure = flow.failure {
            let isByAnother = isRemovedByAnother
            let why = isByAnother ? byAnother : Display.message(failure.message) + stillThere
            // There is one notice, which a narrow window shows unasked. While
            // it can be tried again, what went wrong goes first; once it is
            // done, what is left to do. The help says the other.
            if case .removed = flow.screen, help.notice != nil {
                help.text.append(why)
            } else {
                if let own = help.notice { help.text.append(own.text) }
                help.notice = (isByAnother ? .information : .problem, why)
            }
        } else if let block = flow.plan?.blocks.first {
            help.notice = (.problem, Display.message(block.message))
        } else if flow.note == .planChanged, flow.plan != nil {
            help.notice = (.warning, InstallWords.planChanged)
        } else if help.notice == nil, flow.screen == .abandon, flow.plan?.mayLeaveThePool == true {
            help.notice = (.warning, Self.partial)
        } else if help.notice == nil, let leftover = flow.leftover {
            help.notice = (.warning, InstallWords.left(leftover))
        }
        if help.acts.isEmpty, flow.plan != nil, !isErasing, pick == nil, !isTearingDown {
            help.acts = [.init(title: "Every detail…") { [weak self] in self?.reading = .plan }]
        }
        return help
    }

    /// The run that was to remove it was refused, and the farcast it was
    /// refused beside did. What it was told then is over.
    private var isRemovedByAnother: Bool {
        if case .removed = flow.screen { flow.failure?.kind == .runInProgress } else { false }
    }

    private var byAnother: String {
        "Another run of farcast removed it."
            + (isTeardownUnheard ? " If that one ran in Terminal, the text that takes its setup out was printed there." : "")
    }

    /// What a release that keeps the data does with it. farcast counts once
    /// more before its first delete, whatever its plan says of the storage.
    static let stopsAtData = "FarCast looks into its storage again before it deletes anything, and stops if that holds data."

    /// What a release that failed leaves, and whether that bills, as far as
    /// this Mac's record says: farcast marks it before it deletes anything.
    private var stillThere: String {
        // Where it is data that stopped it, the page says all of this.
        guard flow.screen == .release, !isGone, flow.foundData == nil else { return "" }
        if deletesAnothers {
            // The page says whose the cluster is.
            guard let held = flow.standing else { return isNotFound ? " Try again looks at what there is." : " Nobody can say what was deleted by then: Try again looks at what is left." }
            return held.isBeingReleased ? " Its removal began, and the other install's cluster may be gone by now." : " Nothing was deleted: the other install's cluster is still there."
        }
        guard let held = flow.standing, let record = held.record else {
            return isNotFound ? " Try again looks at what there is." : " It may still be there, and bill: Try again looks at what is left."
        }
        if held.isHandOff { return " Its install never asked for a cluster, so nothing bills." }
        if held.isBeingReleased { return " Its removal began. What is left may still bill\(flow.plan == nil && flow.running == nil ? ": Try again looks at what that is." : ".")" }
        return switch record.status {
        case .running, .unreachable: " Nothing was deleted: it is still there, and bills."
        case .provisioning, .error, .deleting, .unknown: " Nothing was deleted: its cluster may still be there, and bill."
        }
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
        case "stays":
            let commands = flow.released?.readerCommands ?? []
            return InstallHelp(
                symbol: "archivebox", title: "What else stays", text: stays,
                acts: commands.isEmpty ? [] : [.init(title: "Copy the commands") { [model] in model.copy(commands.joined(separator: "\n")) }]
            )
        default: break
        }
        if isTearingDown { return teardownHelp }
        switch flow.screen {
        case .removed: return removedHelp
        case .release:
            if isGone {
                return InstallHelp(symbol: "questionmark.folder", title: "It is not here", text: [
                    "The start shows what this \(InstallWords.device) holds now, and what you can do with it.",
                    "If it was released from a terminal, the text that takes its setup out of Google was printed there.",
                ])
            }
            if mayBeRemoved { return unreadHelp }
            guard flow.plan != nil else { return reads }
            if flow.foundData != nil {
                return InstallHelp(symbol: "externaldrive", title: "Keep it, or delete it", text: [
                    "To keep any of it, copy it out first, in Terminal on this \(InstallWords.device), with “farcast storage cp”. Whatever is still there bills until it is deleted.",
                    "To delete it with the rest, go on. FarCast shows you once more what goes, and asks for the name again.",
                ])
            }
            return InstallHelp(
                symbol: "trash", title: "What goes", text: [
                    isOnlyHere ? "Its keys and its record on this \(InstallWords.device)."
                        + (flow.standing?.isHandOff == true ? " Its install stopped before it asked for a cluster, so nothing bills." : " An earlier try deleted the rest at Google, or there was none.")
                        : deletesAnothers ? "The other install's cluster,\(mayHaveDeleted ? " if it is still there," : "") with everything on it\(deletesData ? ", and everything this one stored" : ""). Nobody can get any of it back."
                        : "The cluster\(deletesData ? ", everything on it and everything it stored" : " and everything on it"). Nobody can get any of it back.",
                ] + (mayStopAtData ? [Self.stopsAtData] : []) + (hasTeardown ? ["After it, one more paste at Google takes the setup out. FarCast shows you that when this is done."] : [])
            )
        default:
            if isSetupLost { return lookYourself }
            if isGone, isInstance {
                // farcast's yes makes it one before it asks for the cluster.
                return InstallHelp(symbol: "questionmark.folder", title: "It is removed another way", text: flow.standing?.isHandOff == true ? [
                    "It was agreed to, and this \(InstallWords.device) holds it as a FarCast now. It stopped before it asked for a cluster, so nothing bills.",
                    "The start shows it. Go on with it there, or remove it.",
                ] : flow.wouldDeleteAnothers ? [
                    "It was agreed to, and this \(InstallWords.device) holds it as a FarCast now. The cluster at Google with its name \(hasBegun ? "may still bill" : "bills").", saysAnothers,
                ] : [
                    "It was agreed to, and this \(InstallWords.device) holds it as a FarCast now. Its cluster may be there, and bill.",
                    "The start shows it. Remove it from there: that deletes it at Google first.",
                ])
            }
            if isGone { return InstallHelp(symbol: "questionmark.folder", title: "It is not here", text: ["The start shows what this \(InstallWords.device) holds now, and what you can do with it."]) }
            if mayBeRemoved { return unreadHelp }
            guard flow.plan != nil || teardownBlock != nil else { return reads }
            let reason: [String] = if case .neverShown(let reason) = flow.teardown { [Display.message(reason)] } else { [] }
            return InstallHelp(symbol: "trash", title: "Then it is forgotten", text: reason + ["This \(InstallWords.device) erases its keys and its notes of the install. Nobody can get them back."] + (teardownBlock == nil ? [] : ["After that, nothing here can show the teardown again."]))
        }
    }

    /// While farcast says what there is to remove, and where it could not.
    private var reads: InstallHelp {
        let isOver = flow.failure != nil && flow.running == nil
        return InstallHelp(
            symbol: "trash", title: isOver ? "FarCast could not look" : "One moment",
            text: [isOver ? "Try again reads what there is to remove. Nothing more is removed before you say so." : "FarCast reads what there is to remove. Nothing more is removed before you say so."]
        )
    }

    /// The removal ended, its answer is here, and nobody could read it.
    private var unreadHelp: InstallHelp {
        InstallHelp(symbol: "exclamationmark.triangle", title: "What farcast said is here", text: [Self.unreadTeardown, "Try again looks whether \(name) is still there."])
    }

    /// What a removal leaves beside its setup and its project, or that went
    /// for good. farcast's result is the one place that says it, and is gone
    /// with the screen.
    var stays: [String] {
        guard case .removed = flow.screen else { return [] }
        var lines: [String] = []
        if flow.abandoned?.mayLeaveThePool == true { lines.append(Self.partial) }
        if flow.abandoned?.mayLeaveAKeyFile == true {
            lines.append("Google made a key for this install. If you saved its file somewhere, delete that too: FarCast cannot see it.")
        }
        guard let released = flow.released else { return lines.map(InstallWords.here) }
        if released.deletedObjects > 0 { lines.append("\(Plural.count(released.deletedObjects, "stored object was", "stored objects were")) deleted with it, for good.") }
        if !released.keepersElsewhere.isEmpty {
            let names = PlanWords.list(released.keepersElsewhere.map(Display.name))
            lines.append("\(names) still \(released.keepersElsewhere.count == 1 ? "holds" : "hold") its keys: a release cannot reach another device.")
        }
        if let keeper = released.keeper, !keeper.isWiped {
            lines.append("This Mac's keeper still holds its keys.\(keeper.reason.map { " \(Display.message($0))" } ?? "")")
        }
        if let logs = released.logs {
            let until = [("the changes to its cluster", logs.auditUntil), ("its system logs", logs.systemUntil), ("its measurements", logs.metricsUntil)]
                .compactMap { what, day in day.map { "\(what) until \(Display.name($0))" } }
            lines.append("Google keeps what it logged and measured, and nothing here can remove that\(until.isEmpty ? "" : ": \(PlanWords.list(until))").")
            if logs.mayHoldAppOutput { lines.append("What your applications printed may be in those logs.") }
        }
        if let first = released.readerCommands.first {
            lines.append("An account of its reader was made outside the setup, so the teardown leaves it. These commands delete it, in Cloud Shell: \(Display.message(([first] + released.readerCommands.dropFirst()).joined(separator: "; ")))")
        } else if let why = released.readerUnprintable {
            lines.append("An account of its reader was made outside the setup, and stays. FarCast cannot say how to delete it: \(Display.message(why))")
        }
        return lines.map(InstallWords.here)
    }

    private var removedHelp: InstallHelp {
        if teardownBlock != nil { return projectStays }
        switch flow.lastTeardown {
        case .idsGone: return lookYourself
        case .neverShown, .notRecorded: return ended([Display.message(flow.lastTeardown?.reason ?? "")])
        // Where there is a text, the result has it, and this one never came.
        case .hashOnly: return lookYourself
        case .block, nil: return ended(["There is nothing to paste at Google."])
        }
    }

    /// The end of a removal with no paste left. What farcast could not take
    /// off this device stands beside it, as its notice.
    private func ended(_ text: [String]) -> InstallHelp {
        guard flow.leftover == nil else { return InstallHelp(symbol: "exclamationmark.triangle", title: "Once more, from the start", text: text) }
        return InstallHelp(symbol: "checkmark.seal", title: "That was all", text: text + ["Its keys are erased from this \(InstallWords.device)."])
    }

    /// What an install whose own IDs are gone leaves, before it is removed and
    /// after. It carries a notice, which a narrow window shows unasked.
    private var lookYourself: InstallHelp {
        let reason: String = if case .idsGone(let reason) = flow.teardown { Display.message(reason) } else { unheard }
        return InstallHelp(
            symbol: "exclamationmark.triangle", title: "Look in Google yourself", text: [reason],
            notice: (.warning, "\(isTeardownUnheard ? "What its setup made is still there." : "If you pasted its setup, what that made is still there.") \(Self.byHand)"),
            address: .projects
        )
    }

    static let unheardTeardown = "farcast prints the text that takes the setup out once, as a release ends. It did not reach this app, and nothing can print it again."
    /// The same where something did come.
    static let unreadTeardown = "farcast prints the text that takes the setup out once, as a removal ends, and nothing can print it again. "
        + "This app could not read what came. It is kept here as it came: copy it before you leave."

    /// Why there is no text to paste after a release that is done.
    var unheard: String { unreadAnswer == nil ? Self.unheardTeardown : Self.unreadTeardown }

    /// What a setup made, where nothing here can name it: its project first,
    /// which is linked to the operator's billing and takes the rest along.
    private static let byHand = "If it made a project for this, that has a random name and is linked to your billing: shut it down, and the rest goes with it. "
        + "In a project of your own, remove \(setupParts)."
    private static let setupParts = "a workload identity pool, its two providers and three service accounts"

    /// farcast writes such a teardown where not every key of this Mac's is
    /// there to name its provider by.
    private static let partial = "Not all of this Mac's keys are left, so the teardown may leave a workload identity pool and some of its providers in Google. "
        + "Look for them in Google's console when it has ended."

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
            text: ["Two lines decide: the pool's must say “\(CloudShellWords.poolDeleted)” or “\(CloudShellWords.poolAbsent)”, and the last one “\(CloudShellWords.teardownComplete)”",
                   "If it says the pool is kept, or ends “\(CloudShellWords.teardownNotComplete)” and names no policy, paste the same teardown again. If it stopped before it removed anything because the setup made nothing, there is nothing to take out."],
            drawing: .terminal(.teardownEnd)
        )
        }
    }

    // MARK: - What cannot be gone on with

    /// The install's entry, where it is that which cannot be read, and not a
    /// FarCast's record. Beside a record that is past its install, an entry
    /// is not what this is about.
    private var tornEntry: PendingInstall? {
        guard let held = flow.standing, let entry = held.entry, entry.problem != nil, held.record == nil || held.record?.status == .provisioning else { return nil }
        return entry
    }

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
        case .anotherRoute: "It does not sign in to Google with this \(InstallWords.device)'s own certificates alone, and this app finishes only an install that does."
        case .keysElsewhere: "This \(InstallWords.device) does not hold both pairs of keys that it was made with, so it can finish nothing of it. Another one may."
        }
        let isUnfinished = reason == .anotherRoute || reason == .keysElsewhere
        // The other reasons are of a file, or of a word in one, and say
        // nothing of a cluster that the record beside it may have.
        let isSaid = reason == .deviceAdd || (reason == .unreadable && tornEntry == nil)
        return InstallHelp(
            symbol: "questionmark.folder", title: "Why", text: [about] + (isUnfinished || mustStay || (!isSaid && flow.standing?.clusterMayExist == true) ? [mayBill] : []),
            notice: said.map { (.problem, "The reason: \(Display.message($0))") },
            address: !mustStay && (reason == .unreadable || (isUnfinished && !canRemove)) ? .projects : nil,
            acts: isUnfinished && canRemove ? [.init(title: "Remove it…", run: remove)] : []
        )
    }

    /// It is to stay as it is, since a removal would delete another install's
    /// cluster. One of an entry alone deletes none: such an install never asked
    /// for a cluster, and what its setup made is its own.
    private var mustStay: Bool { flow.wouldDeleteAnothers && !(tornEntry != nil && flow.standing?.record == nil) }

    /// What a removal of it does to the bill, where there may be one.
    private var endsBilling: String { flow.nothingBills ? "." : ": that ends its billing." }

    /// farcast takes a release of it from here, and that deletes no other
    /// install's cluster.
    private var canRemove: Bool { flow.standing?.canBeReleased == true && !flow.wouldDeleteAnothers }

    /// What there is of an install that cannot be finished here, and whether
    /// that bills.
    private var mayBill: String {
        if mustStay { return saysAnothers }
        guard let held = flow.standing, let record = held.record else { return "Its cluster may be there, and bill." }
        if held.isHandOff { return "It stopped before it asked for a cluster, so nothing bills." }
        return record.status == .running || record.status == .unreachable ? "What is there of it bills." : "Its cluster may be there, and bill."
    }

    /// What the operator can do about it, in order. Where a cluster of its name
    /// is another install's, nobody is sent to delete that or its project.
    func ways(out reason: InstallResume.Reason) -> [String] {
        let isAnothers = mustStay, isAlone = flow.wouldDeleteAnothers && !isAnothers
        let leaves = "Leave the cluster named farcast-\(name) in Google's console as it is, and the project it is in: it belongs to another FarCast install."
        return switch reason {
        case .unreadable where tornEntry != nil: [
            "If you have a backup of this \(InstallWords.device), put pending.yaml back from it. Then come back to the start and go on.",
            isAnothers ? leaves : "Without one, remove what its setup made in Google's console\(isAlone ? ": \(Self.setupParts)." : ". \(Self.byHand)") "
                + "Then remove the folder pending/\(name) from FarCast's configuration folder yourself.",
        ] + (isAlone ? [leaves] : [])
        case .unreadable: [
            "If you have a backup of this \(InstallWords.device), put the record back from it. Then come back to the start.",
        ] + (isAnothers ? [leaves] : [
            "Without one, look through your projects in Google's console, under Kubernetes Engine, for a cluster named farcast-\(name). While it is there, it bills.",
            "To end the billing: if that project was made for this alone, shut the project down. If not, delete the cluster, and its load balancer, "
                + "image registry and storage where you find them. Either way, what it held is lost.",
        ])
        case .deviceAdd: ["Leave it as it is. It does not stand in the way of an install."]
        case .unknown: ["Use this app and a farcast from the same release, then come back to the start."]
        case .anotherRoute: inTerminal + (isAnothers ? [leaves] : canRemove ? ["Or remove it\(endsBilling)"] : [])
        case .keysElsewhere: [
            "Open FarCast where it was installed, and go on with it there.",
            isAnothers ? leaves : canRemove ? "Or remove it from here\(endsBilling)"
                : "If that is gone, look through your projects in Google's console, under Kubernetes Engine, for a cluster named farcast-\(name). "
                + "While it is there, it bills. Deleting it, its load balancer, its image registry and its storage ends that, and what it held is lost.",
        ]
        }
    }

    /// farcast's own commands for the rest of an install that this app
    /// cannot finish: those of the parts that are missing, in their order.
    private var inTerminal: [String] {
        let record = flow.standing?.record
        guard record?.status == .running || record?.status == .unreachable else {
            return ["In Terminal on this \(InstallWords.device), run “farcast install --name \(name) --coordinates” and, after it, the line that the setup printed."]
        }
        let missing = record?.missing.map(Set.init) ?? ["carrier", "fatline", "reader", "technocore", "keyholder"]
        let steps = [
            (["carrier", "fatline"], "farcast connect \(name)", ""), (["reader"], "farcast reader init \(name)", ", and follow the steps it prints"),
            (["technocore"], "farcast kernel deploy \(name)", ""), (["keyholder"], "farcast storage deploy \(name)", ""),
        ].filter { !missing.isDisjoint(with: $0.0) }.map { "In Terminal on this \(InstallWords.device), run “\($0.1)”\($0.2)." }
        return steps + ["Then come back to the start."]
    }
}
