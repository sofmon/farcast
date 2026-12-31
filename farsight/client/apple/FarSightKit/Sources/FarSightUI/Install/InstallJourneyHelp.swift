import CoreGraphics
import FarSightCore

/// What each step is called, its one sentence, and what the help says of it
/// or of the thing last pressed on it.
extension InstallJourney {
    /// How high a step's panes stand in a wide window, where there is room.
    func height(_ step: InstallStep) -> CGFloat {
        switch step {
        case .welcome: held.count > 1 ? InstallStep.tallest : held.isEmpty ? 400 : 300
        case .cloud: 400
        case .google: 500
        case .install: isReady ? 420 : InstallStep.tallest
        case .keys: 400
        case .removal: InstallStep.tallest
        case .place, .limit, .name: 460
        }
    }

    var name: String { Display.name(flow.name ?? draft.name) }

    func title(_ step: InstallStep) -> String {
        switch step {
        case .welcome: !flow.isFarcastConfirmed ? "Where is farcast?" : flow.cannotInstall != nil ? FarcastWords.cannotInstall : held.isEmpty ? "Your own FarCast" : "Welcome back"
        case .cloud: "Choose your cloud"
        case .place: "Where should it run?"
        case .limit: "Set a limit"
        case .name: "Give it a name"
        case .keys: "Keys for this \(InstallWords.device)"
        case .google:
            if flow.screen == .checking { flow.failure == nil ? "Asking Google" : flow.isAnotherAtWork ? Self.atWork : isLost ? Self.lost : wasAccepted ? "Google accepted it" : "Not yet" } else { "Introduce this \(InstallWords.device)" }
        case .install:
            switch state {
            case .asking, .question: isGoingOn ? "Finish \(name)?" : "Install \(name)?"
            case .held where flow.isAnotherAtWork, .stopped where flow.isAnotherAtWork: Self.atWork
            case .held: isLost ? Self.lost : "Not yet"
            case .working: "Installing \(name)"
            case .stopped: isLost ? Self.lost : "It stopped"
            // It is not said to be ready before its storage is known to be.
            case .ready: !isFinished ? "\(name) is not finished" : isStorageShut ? "\(name) is installed" : "\(name) is ready"
            }
        case .removal: removalTitle
        }
    }

    func about(_ step: InstallStep) -> String {
        switch step {
        case .welcome:
            if !flow.isFarcastConfirmed { return "FarCast works through it. Pick the copy on this \(InstallWords.device)." }
            if flow.cannotInstall != nil { return flow.askedFor.map { "\(Display.name($0)) needs another one to go on." } ?? "Your install needs another one." }
            if held.count > 1 { return "This \(InstallWords.device) holds these already." }
            guard let held = held.first else { return "A private cloud, on the provider you choose." }
            if held.group == .atWork { return "farcast is still working on \(Display.name(held.name))." }
            return "\(Display.name(held.name)) is \(held.group == .ready ? "ready" : held.group == .stuck ? "here, and needs a look" : "not finished")."
        case .cloud: return "FarCast belongs to none of them."
        case .place: return "Near you is quickest."
        case .limit:
            let cluster = offer?.floor.lines.first { !$0.metered }
            return "Your applications stop at it. \(cluster.map { "The cluster, about \(InstallWords.dollars($0.monthCents)), storage" } ?? "The cluster, storage") and traffic are extra."
        case .name: return "Take this one, or draw another."
        case .keys: return "Two pairs. FarCast sends the secret halves nowhere."
        case .google:
            if isDone(.google) { return "Google knows this \(InstallWords.device)." }
            guard flow.screen == .checking else { return "Five small steps in your browser." }
            if flow.failure == nil { return "Usually a few seconds." }
            if flow.isAnotherAtWork { return Self.finishesItself }
            return isLost ? holdsNothing : !flow.nothingBills ? mayBill : wasAccepted ? "FarCast stopped before it could say so." : "Nothing costs anything yet."
        case .install:
            return switch state {
            case .asking, .question: !isGoingOn ? "One yes installs all of it." : flow.up.isEmpty ? "Its cluster may be there already, and bill." : "What is up bills already. One yes installs the rest."
            case .held where flow.isAnotherAtWork, .stopped where flow.isAnotherAtWork: Self.finishesItself
            case .held where isLost, .stopped where isLost: holdsNothing
            case .held where flow.wouldDeleteAnothers, .stopped where flow.wouldDeleteAnothers:
                hasBegun ? "The cluster there was another install's. It may be gone already, or still there and bill." : Self.anothers
            case .held: flow.nothingBills ? Self.nothingMade : mayBill
            case .working: "About 12 minutes. \(InstallWords.whileInstalling)"
            // What this device holds says whether a cluster was asked for.
            case .stopped where flow.nothingBills: Self.nothingMade
            case .stopped: flow.up.isEmpty ? "Its cluster may be there already, and bill." : "What is up stays up, and bills."
            case .ready where !isFinished: "\(missing) not there. What is there bills already."
            case .ready where !late.isEmpty: "All of it is made. \(lateParts) not answer yet."
            case .ready:
                switch storage {
                case .open, nil: "All of it is up."
                case .starting: "All of it is made. Its storage is not open yet."
                case .locked: "All of it is made. Its storage is still locked."
                case .unknown: isLookingAtStorage ? "All of it is made. FarCast looks whether its storage is open." : "All of it is made. Nobody could say whether its storage is open."
                }
            }
        case .removal: return removalAbout
        }
    }

    /// The one sentence that says so. It stands only where `flow.nothingBills`
    /// does: farcast lists the install as one that never asked for a cluster.
    private static let nothingMade = "Nothing was made, and nothing bills."
    /// What stands in its place: that a cluster may be there, or that nobody
    /// knows, with what to do about that.
    private var mayBill: String {
        guard flow.isUnseen, !isGoingOn else { return "Its cluster may be there, and bill." }
        return flow.isLooking ? "FarCast looks what is there." : "FarCast could not see what is there, and it may bill. Try again."
    }
    /// A cluster of its name is there, and is not what this install made.
    static let anothers = "The cluster there is another install's, and bills."
    static let atWork = "farcast is still at work"
    static let finishesItself = "It finishes by itself. Until then you can only look."
    static let lost = "It is not here any more"
    private var holdsNothing: String { "This \(InstallWords.device) holds nothing of \(name) any more." }

    /// What farcast says was not made, as a sentence begins.
    private var missing: String {
        let names = InstallWords.missing(flow.lacking)
        return "\(CostWords.capitalised(PlanWords.list(names))) \(names.count == 1 ? "is" : "are")"
    }

    // MARK: - The help

    func help(_ step: InstallStep) -> InstallHelp {
        let pick = picked[step]
        var help = switch step {
        case .welcome: welcomeHelp(pick)
        case .cloud: cloudHelp(pick)
        case .place: placeHelp
        case .limit: limitHelp
        case .name: nameHelp(pick)
        case .keys: keysHelp
        case .google: googleHelp
        case .install: installHelp(pick)
        case .removal: removalHelp(pick)
        }
        if step < .keys, step > .welcome, isFixed {
            help.notice = (.information, "The keys were made for this choice, so it stays.")
            if flow.screen != .creating, !flow.isBusy, mayRemove { help.acts = [.init(title: "Remove this install…", run: remove)] }
        }
        if step == self.step, let trouble { help.notice = (.problem, Display.message(trouble.message)) }
        return help
    }

    private func welcomeHelp(_ pick: String?) -> InstallHelp {
        if !flow.isFarcastConfirmed { return finderHelp }
        if flow.cannotInstall != nil {
            return InstallHelp(symbol: "hammer", title: "How to build one that can", text: FarcastWords.howToBuild)
        }
        if isFixed {
            return InstallHelp(
                symbol: "arrow.uturn.forward", title: name,
                text: [
                    // The rest speaks of what this device holds.
                    isLost ? "\(holdsNothing) The start shows what it holds now."
                        : isReady && !isFinished ? "Not all of it was made. What is there bills until you remove it."
                        : isReady ? "All of it is \(isStorageShut || !late.isEmpty ? "made" : "up"), and bills until you remove it."
                        : flow.wouldDeleteAnothers ? "This \(InstallWords.device) keeps it as far as it got. A cluster of its name at Google \(hasBegun ? "was" : "is") another install's."
                        // While it installs, the cluster comes at any moment.
                        : state == .working || isGoingOn
                        ? "This \(InstallWords.device) keeps it as far as it got. Its cluster may be there, and bills until you remove it."
                        : "This \(InstallWords.device) keeps it as far as it got. Go on now, or another day.",
                ],
                acts: flow.isBusy ? [] : [.init(title: "Leave it for now") { [model] in model.send(.home) }]
            )
        }
        if let entry { return entryHelp(entry) }
        if !held.isEmpty {
            return InstallHelp(symbol: "plus.circle", title: "A new one", text: ["What is here stays as it is, and you can come back to it."])
        }
        switch pick {
        case "account":
            return InstallHelp(symbol: "person.crop.circle", title: "A cloud account", text: ["Your own, at a cloud provider. It owns your FarCast and pays for it.", "The next step shows which providers you can use."])
        case "billing":
            return InstallHelp(
                symbol: "creditcard", title: "Billing",
                text: ["Your provider bills you directly, and you pay FarCast nothing.", "The next step says about how much."]
            )
        case "browser":
            return InstallHelp(symbol: "safari", title: "Your browser", text: ["You paste one text into a page of your provider's, and bring one line back. FarCast never signs in as you."])
        case "time":
            return InstallHelp(symbol: "clock", title: "About 20 minutes", text: ["Once its keys are made you can stop, and go on another day.", InstallWords.beforeInstalling])
        default:
            return InstallHelp(
                symbol: "signpost.right", title: "How it goes",
                text: ["Choose a cloud and a place, and set a limit.", "Paste one text into your provider's page.", "Say yes, once, and FarCast installs itself."]
            )
        }
    }

    private func entryHelp(_ entry: StartEntry) -> InstallHelp {
        InstallHelp(
            symbol: entry.symbol, title: Display.name(entry.name), text: [entry.standing, entry.age].compactMap(\.self),
            notice: entry.isStale ? (.warning, "It was begun a week ago or more. Go on with it, or remove it.") : nil,
            acts: (flow.mayCopyKeys(of: entry.name) ? [.init(title: KeyCopyWords.openFromStart) { [weak self] in self?.openCopy(of: entry.name) }] : [])
                + (entry.exit == nil ? [] : [.init(title: "Remove it…", run: remove)])
        )
    }

    private var finderHelp: InstallHelp {
        InstallHelp(
            symbol: "magnifyingglass", title: flow.candidates.isEmpty ? "None was found" : "Not here?",
            text: [
                "FarCast looks in /opt/homebrew/bin, in /usr/local/bin, and in bin, .local/bin and go/bin in your home folder. Settings (⌘,) takes one kept anywhere else.",
                "It does not look in Downloads: a farcast a browser saved cannot run until it is installed from Terminal.",
            ],
            notice: flow.candidates.isEmpty ? (.warning, "FarCast found no farcast in the places it looks.") : nil
        )
    }

    private func cloudHelp(_ pick: String?) -> InstallHelp {
        switch pick.flatMap(CloudProvider.init) ?? draft.cloud {
        case .google:
            let price = offer.map { "FarCast costs \(CostWords.about($0.floor.totalCents)) there. " } ?? ""
            return InstallHelp(
                symbol: "checkmark.seal", title: CloudProvider.google.name,
                text: [
                    "\(price)Google bills you directly, and you pay FarCast nothing.",
                    "You need a Google account with billing set up. Most personal accounts will do.",
                ],
                address: .billing
            )
        case .some(let cloud):
            return InstallHelp(
                symbol: "hammer", title: cloud.name,
                text: ["FarCast is being made to run here too, but you cannot install it here yet.", "Today it runs on \(CloudProvider.google.name)."]
            )
        case nil:
            return InstallHelp(
                symbol: "cloud", title: "Any cloud, still yours",
                text: [
                    "FarCast is a system of its own, and not a part of any cloud. It runs in your own account at the provider you choose.",
                    "It keeps what you store encrypted, so whichever you choose cannot read it.",
                ]
            )
        }
    }

    private var placeHelp: InstallHelp {
        if listsPlaces, draft.regionID.isEmpty || picked[.place] == "list" {
            return InstallHelp(symbol: "list.bullet", title: "Every place", text: [
                "Those Google had on \(Display.name(offer?.catalogue.asOf ?? "")). One it added since can be used from a terminal, with “farcast install --region”.",
            ])
        }
        guard let region = offer?.catalogue.region(draft.regionID) else {
            return InstallHelp(symbol: "mappin.and.ellipse", title: "Pick a place", text: ["Near you is quickest."])
        }
        let why = switch draft.regionReason {
        case .suggested(.timeZone): "The one nearest this \(InstallWords.device)'s time zone. "
        case .suggested(.catalogueDefault): "FarCast's own suggestion. "
        case .picked: ""
        }
        return InstallHelp(
            symbol: "mappin.and.ellipse", title: RegionWords.named(region),
            text: [
                "\(why)What you run and store lives in Google's data centre there.",
                "Google calls it \(Display.name(region.id)). It stays there: to move, you install anew.",
            ],
            notice: region.access == .open ? nil : (.warning, RegionWords.warning(region))
        )
    }

    private var limitHelp: InstallHelp {
        guard let offer else { return InstallHelp(symbol: "gauge.with.dots.needle.33percent", title: "One moment", text: []) }
        let floor = offer.floor
        let alone = "FarCast alone costs \(CostWords.about(floor.totalCents)). \(Format.dollars(floor.meteredCents)) of it counts toward the limit.\(elsewhere(floor.pricing, than: draft.regionID))"
        guard let cents = draft.costLimitCents else {
            return InstallHelp(
                symbol: "gauge.with.dots.needle.33percent", title: "What the limit does",
                text: [alone, "FarCast stops your applications when spending reaches the limit. \(Self.noMessage)"]
            )
        }
        return InstallHelp(
            symbol: "gauge.with.dots.needle.67percent", title: "\(InstallWords.dollars(cents)) a month",
            text: [
                alone,
                cents <= floor.meteredCents
                    ? "Nothing would be left for an application to run on."
                    : "The rest is for your applications. \(Self.atLimit) \(Self.noMessage)",
            ],
            notice: cents < floor.totalCents ? (.warning, CostWords.belowFloor) : nil
        )
    }

    private static let atLimit = "FarCast stops them when spending reaches the limit."
    /// Nothing calls the operator: the level is on the map, for whoever looks.
    private static let noMessage = "It sends you no message: the map shows how near you are, each time you refresh it."

    /// farcast's caveat for a region its prices are not for; "" for theirs.
    func elsewhere(_ pricing: PricingBasis, than region: String) -> String {
        guard !region.isEmpty, pricing.region != region else { return "" }
        let named = offer?.catalogue.region(pricing.region).map { "in the \(Display.name($0.country))" } ?? "of \(Display.name(pricing.region))"
        return " Prices \(named); yours may differ."
    }

    private func nameHelp(_ pick: String?) -> InstallHelp {
        let inUse = flow.currentCheck?.projectInUse == true
        switch pick {
        case "new":
            return InstallHelp(
                symbol: "folder.badge.plus", title: "A new project",
                text: ["A project is Google's box for one thing you run. A box of its own keeps this FarCast apart from everything else you have there."]
            )
        case "own":
            return InstallHelp(
                symbol: "folder", title: "A project you have", text: ["Paste its ID, not its name and not its number. It is in Google's list of your projects."],
                notice: inUse ? (.warning, "This project already holds a FarCast of yours. One project each keeps them fully apart; you can still go on.") : nil,
                address: .projects
            )
        default: return InstallHelp(symbol: "tag", title: "Its name", text: ["Google sees it, and so can anyone who finds your FarCast's public address.", "A suggested one is two plain words, and says nothing about you."])
        }
    }

    private var keysHelp: InstallHelp {
        InstallHelp(
            symbol: "key", title: "How it lets you in",
            text: [
                "Google gets only the public halves, which you paste in the next step.",
                "The secret halves are files in your account on this \(InstallWords.device). An administrator or a program you run could still open them, and a backup may hold a copy.",
            ]
        )
    }

    // MARK: - Google

    /// The line in the box is this install's own, and whole.
    var isLineGood: Bool {
        flow.screen == .google && flow.failure?.kind != .lineRefused && flow.pastedLine.line != nil
    }

    private var googleHelp: InstallHelp {
        if flow.screen == .checking { return checkingHelp }
        if isDone(.google) {
            return InstallHelp(symbol: "checkmark.seal", title: "Google knows this \(InstallWords.device)", text: ["It lets this \(InstallWords.device) in by its certificates. FarCast sent nothing secret."])
        }
        guard let setup = flow.setup else {
            guard let failure = flow.failure, flow.running == nil else { return InstallHelp(symbol: "cloud", title: "One moment", text: ["Reading this install's setup."]) }
            return flow.isAnotherAtWork ? atWorkHelp : isLost ? lostHelp : InstallHelp(
                symbol: "exclamationmark.triangle", title: "FarCast could not show the setup",
                text: [meaning(failure), "Try again only reads it: that makes nothing."]
            )
        }
        if isLineGood {
            return InstallHelp(symbol: "checkmark.seal", title: "That is all of it", text: ["Now let FarCast check it with Google. The check makes nothing, and costs nothing."])
        }
        let other = InstallHelp.Act(title: "Something else happened…") { [weak self] in self?.reading = .troubles }
        return switch at {
        case 1: InstallHelp(
            symbol: "1.circle", title: "A Google page you paste into",
            text: ["Cloud Shell runs in your browser, signed in as you.", "Check the picture at the top right: it must be the account that should pay for this."],
            drawing: .toolbar(.accountPicture)
        )
        case 2: InstallHelp(
            symbol: "2.circle", title: "Paste the setup", text: [
                "\(GoogleWords.paste) Nothing in the text is secret.",
                "If no page opened, go to\n\(ConsoleAddress.cloudShell.rawValue)",
            ],
            drawing: .terminal(.paste), acts: [.init(title: "Read it first…") { [weak self] in self?.reading = .setup }, other]
        )
        // Google asks when the setup first needs the account: before the
        // question where it makes the project, and after it where it does not.
        case 3: InstallHelp(
            symbol: "3.circle", title: "Let it act for you", text: [
                "Google may now ask whether Cloud Shell can act for you. Press Authorize: it is asking for itself, not for FarCast, and the setup waits for it.",
                setup.origin == .setup ? "If it does not ask, go on." : "It may ask only after the setup's own question. If it does not ask, go on.",
            ],
            drawing: .authorize, acts: [other]
        )
        case 4: InstallHelp(
            symbol: "4.circle", title: "It asks once",
            text: setup.origin == .setup
                ? ["Type y and press Return. If it lists several billing accounts, type the number of yours."]
                : ["Check that it names your project. Type y and press Return.", "If Google then asks whether Cloud Shell can act for you, press Authorize."],
            drawing: .terminal(.question(setup)), acts: [other]
        )
        default: InstallHelp(
            symbol: "5.circle", title: "Bring one line back",
            text: ["It can take a few minutes: leave its page open. After “\(CloudShellWords.setupComplete)” it prints one line that begins with s1. Copy all of it, and paste it here."],
            drawing: .terminal(.lineBack), acts: [other]
        )
        }
    }

    private var checkingHelp: InstallHelp {
        guard let failure = flow.failure else {
            return InstallHelp(
                symbol: "clock", title: "Google may need a moment",
                text: ["It can take a few minutes to let new certificates in. FarCast asks again by itself, and you may close this window."]
            )
        }
        if flow.isAnotherAtWork { return atWorkHelp }
        if failure.kind == .setupMismatch {
            return InstallHelp(
                symbol: "exclamationmark.triangle", title: "Another setup is there",
                text: ["Trying again does not change it. Remove this install and start again.", "Or, if you pasted another \(InstallWords.device)'s setup, paste this one's."]
            )
        }
        if isLost { return lostHelp }
        if wasAccepted {
            return InstallHelp(
                symbol: "checkmark.seal", title: flow.nothingBills ? "On to the cost" : "It went on without this app",
                text: [meaning(failure)] + (flow.nothingBills
                    ? ["Since then this \(InstallWords.device) has noted that Google accepted the setup. Go on: FarCast shows you the cost, and asks before it makes anything."]
                    // Its record is there, so a yes was given to it.
                    : ["Since then another farcast went on with it. Go on: FarCast looks how far it is, and asks before it makes anything."])
            )
        }
        // Google's own delays need only another try. What else went wrong
        // says itself what to do.
        let isSlow = [.timeout, .credentialRefused, .forbidden].contains(failure.kind)
        return InstallHelp(
            symbol: "exclamationmark.triangle", title: "It has not worked yet",
            text: [
                isSlow ? "It may only need longer: try again." : meaning(failure),
                "If it ends the same way, look in Cloud Shell. Did the setup end with “\(CloudShellWords.setupComplete)”?",
            ],
            acts: flow.setup == nil ? [] : [.init(title: "It said something else…") { [weak self] in self?.reading = .troubles }]
        )
    }

    /// Another farcast is at work on the install on screen: whatever failed
    /// here, there is only to wait for that one.
    var atWorkHelp: InstallHelp {
        InstallHelp(symbol: "hourglass", title: "Another farcast is at work", text: [
            flow.failure?.kind == .runInProgress ? InstallWords.meaning(.runInProgress) : InstallWords.anotherAtWork,
            "It is one in Terminal, or one that went on after FarCast was quit. What there is of \(name) may bill meanwhile.",
        ])
    }

    /// Whatever failed, farcast lists nothing of it now.
    private var lostHelp: InstallHelp {
        // What is held here no more is not in `flow.anothers` either. What
        // failed still stands, and says so.
        let isAnothers = flow.failure?.kind == .clusterForeign
        return InstallHelp(
            symbol: "questionmark.folder", title: "What happened",
            text: ["It was removed since, most likely from a terminal. The start shows what this \(InstallWords.device) holds now."]
                // Another install's cluster is nobody's here to look for.
                + (isAnothers ? ["The cluster at Google with its name belongs to another FarCast install. Leave that one as it is."]
                    : isGoingOn ? ["FarCast cannot say whether its cluster is gone too. Look for one named farcast-\(name) in Google's console: while it is there, it bills."] : []),
            address: isGoingOn && !isAnothers ? .projects : nil
        )
    }

    // MARK: - Install

    /// A cluster of its name stands in the way for good, whoever's it is.
    private func isOfACluster(_ failure: InstallFailure) -> Bool { failure.kind == .clusterFailed || failure.kind == .clusterForeign }

    private func installHelp(_ pick: String?) -> InstallHelp {
        if let pick, let part = InstallPart.allCases.first(where: { "part-\($0.id)" == pick }) {
            let most = flow.plan?.cost?.standing.first { $0.name != nil && $0.name == part.floorLine }?.maxMonthCents
            return InstallHelp(symbol: part.symbol, title: part.name, text: part.text + [most.map(CostWords.most)].compactMap(\.self))
        }
        if let pick, let term = InstallTerm.allCases.first(where: { "term-\($0.id)" == pick }) {
            return InstallHelp(symbol: term.symbol, title: term.title, text: term.text(offer?.floor))
        }
        switch state {
        case .ready where !isFinished:
            return InstallHelp(symbol: "exclamationmark.triangle", title: "Not all of it was made", text: [
                "\(missing) not there, by farcast's own word. The rest is, and bills.",
                "Finish it: FarCast looks what is missing, shows you what that costs, and asks you before it makes it.",
            ], notice: met)
        case .ready where !late.isEmpty:
            return InstallHelp(symbol: "hourglass", title: "Not all of it answers yet", text: [
                "\(PlanWords.list(late.map(\.name))) did not answer when FarCast last looked. It can need a few minutes more.",
                "Nothing more is made or asked for. It bills already.",
            ] + (storage == .locked || storage == .starting ? ["Its storage is not open either, so your applications can store nothing yet."] : []), notice: met, acts: looks)
        case .ready where isStorageShut: return storageHelp
        case .ready:
            return InstallHelp(symbol: "checkmark.seal", title: "It is yours", text: [
                "Its address lets only this \(InstallWords.device) in.",
                "Whoever signs in to that Google account can still change or delete it, so keep the account safe.",
            ], notice: met)
        case .working:
            if let building { return InstallHelp(symbol: building.symbol, title: "Now: \(building.name)", text: building.text, notice: met) }
        case .held where flow.isAnotherAtWork, .stopped where flow.isAnotherAtWork: return atWorkHelp
        case .held where isLost, .stopped where isLost: return lostHelp
        case .held(let failure) where flow.wouldDeleteAnothers, .stopped(let failure) where flow.wouldDeleteAnothers:
            // What another try met since does not say that it is gone. Two of
            // its meanings end in a removal, and nothing here may.
            let since = [.clusterForeign, .setupMismatch, .pendingUnrecorded].contains(failure.kind) ? [] : [meaning(failure)]
            return InstallHelp(
                symbol: "exclamationmark.triangle", title: "This cluster \(hasBegun ? "was" : "is") another install's",
                text: [saysAnothers] + since + ["Look again if the other one is gone: FarCast asks Google, and asks you before it goes on."],
                notice: met
            )
        case .held(let failure) where isOnlyRemovable(failure) && isOfACluster(failure), .stopped(let failure) where isOnlyRemovable(failure) && isOfACluster(failure):
            // One that is there under the name of an install that made
            // nothing is not its own, and stays.
            return !flow.nothingBills ? InstallHelp(
                symbol: "exclamationmark.triangle", title: "This cluster cannot be saved",
                text: ["Trying again does not mend it. Remove it, which ends its billing, and start again."]
            ) : InstallHelp(
                symbol: "exclamationmark.triangle", title: "Its name is in use at Google",
                text: ["This install cannot use the cluster that is there, and made none itself. Remove this install, and start again under another name. That leaves the cluster as it is."]
            )
        case .held(let failure) where isOnlyRemovable(failure), .stopped(let failure) where isOnlyRemovable(failure):
            return InstallHelp(
                symbol: "trash", title: "Its removal began",
                text: ["It cannot be gone on with any more. Remove it\(flow.nothingBills ? ". No cluster was asked for, so nothing bills meanwhile." : ": what is left of it may still bill.")"], notice: met
            )
        case .stopped(let failure):
            return InstallHelp(
                symbol: "exclamationmark.triangle", title: "Look again, or remove it",
                text: [
                    meaning(failure), "FarCast looks where it stands, and asks you before it goes on.",
                    flow.nothingBills ? "No cluster was asked for yet, so nothing bills meanwhile." : "Removing it ends the billing.",
                ],
                notice: met
            )
        case .held(let failure):
            return InstallHelp(
                symbol: "exclamationmark.triangle", title: "FarCast could not look",
                text: ["It asks Google what is there before it makes anything.", meaning(failure)]
                    + (flow.isUnseen && !flow.isLooking ? ["It could not read what this \(InstallWords.device) holds of it either. Try again looks at both."] : [])
            )
        case .asking, .question: break
        }
        return InstallHelp(
            symbol: "square.grid.2x2", title: "Where the money goes",
            text: ["Six parts make a FarCast. Press one to see what it does.", "Google bills you for them directly.\(prices)"],
            notice: flow.note == .planChanged ? (.warning, InstallWords.planChanged) : nil,
            acts: flow.plan == nil ? [] : [.init(title: "Every detail…") { [weak self] in self?.reading = .plan }]
        )
    }

    /// An install that is done, and whose storage is not known to be open.
    /// The app has no line that opens it (ADR 0021 decision 9), so it names
    /// farcast's own.
    private var storageHelp: InstallHelp {
        let open = "open it in Terminal on this \(InstallWords.device), with “\(Self.unseal(name))”."
        if isLookingAtStorage, storage == .unknown {
            return InstallHelp(symbol: "lock.open.rotation", title: "Is its storage open?", text: [
                "FarCast looks into the cluster for it. That can take a minute, and changes nothing.",
                "Until it is open, your applications can store nothing.",
            ])
        }
        let (title, text): (String, [String]) = switch storage {
        case .starting: ("Its storage is not open yet", [
            "Until all of it is open, your applications can store nothing, or only at times.", "It can need a few minutes more. If it stays so, \(open)",
        ])
        case .locked: ("Its storage is locked", ["Until it is opened, your applications can store nothing.", "Once DataSphere runs, \(open)"])
        case .unknown, .open, nil: ("Is its storage open?", [
            "FarCast looked, and could not tell. While it is locked, your applications can store nothing.", "Look again. If it is locked, \(open)",
        ])
        }
        // Why a look failed is said before what the install met on its way.
        let notice: InstallHelp.Notice? = if let failure = flow.failure { (.problem, Display.message(failure.message)) } else {
            flow.note == .storageNotSeen ? (.warning, "FarCast looked again, and could not tell. This is what it knew before.") : met
        }
        return InstallHelp(symbol: "lock", title: title, text: text, notice: notice, acts: looks + [
            .init(title: "Copy the command") { [model, name] in model.copy(Self.unseal(name)) },
        ])
    }

    /// What opens a storage that is locked, in a terminal.
    private static func unseal(_ name: String) -> String { "farcast storage unseal \(name)" }

    /// Another look at the storage; none while one is under way, or needed.
    private var looks: [InstallHelp.Act] {
        isStorageShut && flow.running == nil ? [.init(title: "Look again") { [model] in model.send(.tryAgain) }] : []
    }

    /// Those of its parts that do not answer yet, as a sentence begins.
    private var lateParts: String {
        let names = PlanWords.list(late.map(\.name))
        return "\(names) \(late.count == 1 ? "does" : "do")"
    }

    /// What the run met on its way and went on from.
    private var met: InstallHelp.Notice? {
        let words = flow.warnings.compactMap(InstallWords.warning)
        return words.isEmpty ? nil : (isStorageShut || !late.isEmpty ? .warning : .information, words.joined(separator: " "))
    }

    /// Whose figures they are.
    private var prices: String {
        guard let pricing = flow.plan?.cost?.pricing ?? offer?.floor.pricing else { return "" }
        let most = flow.plan?.cost?.standingMaxCents.map { " \(CostWords.most($0))" } ?? ""
        return " The figures are FarCast's own, from its prices of \(Display.name(pricing.asOf)).\(most)"
    }
}
