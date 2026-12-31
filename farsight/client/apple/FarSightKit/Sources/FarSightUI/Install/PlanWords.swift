import FarSightCore

/// A plan's facts in plain words, by where each thing happens. What a
/// screen says under a heading of its own is left to it: what the plan
/// costs, and the teardown. A fact with no words here is said as farcast
/// wrote it, never left out.
enum PlanWords {
    enum Place: CaseIterable {
        case google, cluster, mac, note

        var title: String {
            switch self {
            case .google: "At Google"
            case .cluster: "In the cluster"
            case .mac: "On this Mac"
            case .note: "Good to know"
            }
        }

        var symbol: String {
            switch self {
            case .google: "cloud"
            case .cluster: "shippingbox"
            case .mac: "laptopcomputer"
            case .note: "info.circle"
            }
        }
    }

    struct Group: Equatable, Identifiable {
        var place: Place
        var lines: [String]
        var id: Place { place }
    }

    static func groups(_ plan: PlanDocument) -> [Group] {
        var said: [(place: Place, line: String)] = []
        /// Two facts of one thing, as a right and the call that gives it,
        /// have one sentence, which is said once.
        func say(_ place: Place, _ line: String) {
            if !said.contains(where: { $0.place == place && $0.line == line }) { said.append((place, line)) }
        }
        // Said once for all of their kind, where the first of them stands.
        var pushed: [String] = [], images: [ImageFact] = [], keys: [String] = [], written = 0
        for fact in plan.facts {
            switch fact {
            case .cloud("artifactregistry", "push_image", let target):
                // The image's last word, before its digest.
                pushed.append(component(String(target.prefix { $0 != "\u{40}" }.split(separator: "/").last ?? "")))
            case .image(let image): images.append(image)
            case .mint(let name): keys.append(key(name))
            case .write: written += 1
            default: break
            }
        }
        for fact in plan.facts {
            switch fact {
            case .cost, .teardown: break
            case .setup: say(.google, "It uses the setup you pasted, and no other.")
            case .cloud("artifactregistry", "push_image", _):
                if !pushed.isEmpty { say(.google, "\(list(pushed)) \(pushed.count == 1 ? "is" : "are") sent to the instance's registry.") }
                pushed = []
            case .cloud(let service, let action, let target): say(.google, cloud(service, action, target))
            case .region(let id, let inCatalogue):
                if !inCatalogue { say(.note, "FarCast does not know the region \(Display.name(id)), and could not check it.") }
            case .identityRoute(let route): say(.mac, signIn(route))
            case .image:
                for line in started(images) { say(.cluster, line) }
                images = []
            case .mint:
                if !keys.isEmpty { say(.mac, "New keys are made for \(list(keys)).") }
                keys = []
            case .write:
                if written > 0 { say(.cluster, "FarCast writes \(Plural.count(written, "object", "objects")) there, each named below.") }
                written = 0
            case .readerMayRead(let items): for line in reads(items) { say(.cluster, line) }
            case .readerGrant(let grant): say(.google, readerGrant(grant))
            case .grant(let grant): for line in self.grant(grant) { say(.google, line) }
            case .kernelSettings(let settings): for line in kernel(settings) { say(.cluster, line) }
            case .costLimit(let limit): for line in self.limit(limit) { say(.cluster, line) }
            case .pin(let pin): for line in self.pin(pin) { say(.cluster, line) }
            case .restart(let name, _): say(.cluster, restart(name))
            case .unseal(let name, _, let applications):
                let sent = applications.isEmpty ? "No working key is sent, since no application has working keys yet." : "The working keys of \(list(applications.map(Display.name))) are sent."
                say(.cluster, "\(component(name))'s storage is opened from this Mac. \(sent)")
            case .storedData(_, let data): say(.google, stored(data, deletesAnyway: plan.command == .release(deletesData: true)))
            case .keepers(let here, let elsewhere): for (place, line) in keepers(here, elsewhere) { say(place, line) }
            case .erases(let items): for item in items { say(.mac, "Erased: \(erased(item)).") }
            case .notice(let text): say(.note, Display.message(text))
            }
        }
        return Place.allCases.compactMap { place in
            let lines = said.filter { $0.place == place }.map(\.line)
            return lines.isEmpty ? nil : Group(place: place, lines: lines)
        }
    }

    // MARK: - One fact

    private static func cloud(_ service: String, _ action: String, _ target: String) -> String {
        switch (service, action) {
        // farcast looked, and says which of the two it is.
        case ("container", "create_cluster"): "The cluster \(Display.name(target)) is not there yet. It is created."
        case ("container", "adopt_cluster"): "The cluster \(Display.name(target)) is there already, and becomes this instance's."
        case ("container", "delete_cluster"): "The cluster \(Display.name(target)) is deleted, with everything that runs in it."
        case ("artifactregistry", "create_repository"): "A private image registry is created for the instance, unless it is there already."
        case ("artifactregistry", "set_pull_grant"): "The instance's machines may take images from its registry."
        case ("artifactregistry", "set_reader_repository_grant"): readsRegistry
        case ("artifactregistry", "delete_repository"): "The instance's image registry is deleted."
        case ("storage", "create_bucket"): "A storage bucket is created for the instance. What DataSphere puts in it is encrypted first."
        case ("storage", "set_bucket_grant"): "DataSphere may use that bucket."
        case ("storage", "set_reader_bucket_grant"): readsBucket
        case ("storage", "delete_bucket"): "The instance's encrypted storage is deleted."
        default: Display.name("\(service): \(action) \(target)")
        }
    }

    private static let readsRegistry = "This Mac may read the instance's registry, and change nothing in it."
    private static let readsBucket = "This Mac may read that bucket, whose contents are encrypted, and change nothing in it."

    /// The right, by the roles that it is: one that holds more than reading
    /// is not called reading.
    private static func readerGrant(_ grant: ReaderGrantFact) -> String {
        switch (grant.resource, Set(grant.roles)) {
        case ("repository", ["roles/artifactregistry.reader"]): readsRegistry
        case ("bucket", ["roles/storage.objectViewer", "roles/storage.legacyBucketReader"]): readsBucket
        default: Display.name("This Mac's reader gets \(list(grant.roles)) on \(grant.target).")
        }
    }

    /// DataSphere's right to its bucket: to whom it goes, where that is not
    /// this instance alone, and who gives it. The right itself is said with
    /// the call that gives it.
    private static func grant(_ grant: GrantFact) -> [String] {
        let who = component(String(grant.serviceAccount.split(separator: "/").last ?? "")), what = grant.name == "bucket" ? "the bucket" : Display.name(grant.target)
        var lines = [
            grant.applies
                ? "FarCast gives the right to \(what) to this instance's \(who), by an ID that only it has."
                : "FarCast does not give \(who) its right to \(what). A project Owner does, in Google.",
        ]
        if grant.shared == .present {
            lines.append("In Google, \(what) is open to every FarCast in this project as well, under a name they share. FarCast does not change that.")
        }
        return lines
    }

    // MARK: - The parts

    /// Which components start, and whose image each runs from: one line for
    /// all that this FarCast carries, and one for each other way.
    private static func started(_ images: [ImageFact]) -> [String] {
        func names(_ actions: Set<ImageFact.Action>) -> [String] { images.filter { actions.contains($0.action) }.map { component($0.component) } }
        func line(_ names: [String], _ one: String, _ several: String) -> [String] {
            names.isEmpty ? [] : ["\(list(names)) \(names.count == 1 ? one : several)"]
        }
        return line(names([.push, .reuse, .pushOverForeign]), "starts in it, as this FarCast carries it.", "start in it, as this FarCast carries them.")
            + line(names([.keepOperator, .keepDevelopment]), "keeps the image it has, which this FarCast does not carry.", "keep the images they have, which this FarCast does not carry.")
            + line(names([.named, .recorded]), "starts in it, from an image that was named for it.", "start in it, from images that were named for them.")
            + line(names([.buildSource, .buildDevelopment]), "starts in it, built on this Mac from its source.", "start in it, built on this Mac from their source.")
            + line(names([.pushOverForeign]), "takes the place of another image under its name in the registry.", "take the place of other images under their names in the registry.")
            + line(images.filter(\.replacesOtherVersion).map { component($0.component) },
                   "takes the place of one that another version of farcast started.", "take the place of those that another version of farcast started.")
    }

    private static func kernel(_ settings: KernelSettingsFact) -> [String] {
        let others = settings.namespaces.filter { $0 != Instance.systemNamespace }
        var lines = ["TechnoCore watches what FarCast\(others.isEmpty ? " itself uses" : " and \(list(others.map(Display.name))) use")."]
        if settings.adapts { lines.append("TechnoCore fits the size of your applications to what they use, by itself.") }
        return lines
    }

    /// What changes and what it does, as far as farcast could tell.
    private static func limit(_ limit: CostLimitFact) -> [String] {
        let old = limit.kernel == .read && !limit.oldAmount.isEmpty ? " It is $\(Display.name(limit.oldAmount)) now." : limit.kernel == .unknown ? " FarCast could not read what it is now." : ""
        var lines = ["TechnoCore's limit becomes $\(Display.name(limit.newAmount)) a month.\(old)"]
        if limit.stopsApplications { lines.append("What is spent already is over that limit, so your applications stop.") }
        if limit.closesPublic { lines.append("What is open to the internet is closed by it.") }
        if limit.publicStaysClosed { lines.append("What is closed to the internet stays closed: no limit opens it again.") }
        if limit.kernel != .none, limit.counted == .stale || limit.counted == .unread {
            lines.append("FarCast could not read what is spent already, so it cannot say what the new limit would stop.")
        }
        return lines
    }

    /// The IDs themselves stand in the detail. What it gives up is said.
    private static func pin(_ pin: PinFact) -> [String] {
        var lines = ["DataSphere is told which storage keys are in use, and takes no older ones."]
        if !pin.lowering.isEmpty { lines.append("It stops asking for \(Plural.count(pin.lowering.count, "key", "keys")) that it asks for now.") }
        if pin.repairing { lines.append("What it was told before could not be read, and is replaced.") }
        return lines
    }

    /// farcast's own reason is a technical one, and stands in the detail.
    private static func restart(_ name: String) -> String {
        "\(component(name)) runs already, and is started again." + (component(name) == "DataSphere" ? " Its storage is locked until it is opened." : "")
    }

    // MARK: - What a removal takes

    /// What a release found in the storage, and what that means for it.
    private static func stored(_ data: StoredData, deletesAnyway: Bool) -> String {
        switch data {
        case .noBucket: "No storage of this instance is recorded, so none is deleted."
        case .empty: "Its storage holds nothing."
        case .holdsData: "Its storage holds data, which is deleted with it."
        case .gone: "Its storage is not where FarCast recorded it, so none is deleted."
        case .notCounted(let why):
            "FarCast could not look into its storage: \(uncounted(why)). "
                + (deletesAnyway ? "It is deleted whatever it holds." : "It looks again before it deletes anything, and stops if it finds data.")
        }
    }

    private static func uncounted(_ why: StoredData.Uncounted) -> String {
        switch why {
        case .readerNotGranted: "this Mac was not given the right to read it"
        case .readerFailed: "Google did not answer that"
        }
    }

    private static func keepers(_ here: KeeperHere, _ elsewhere: [KeeperDevice]) -> [(Place, String)] {
        var lines: [(Place, String)] = switch here {
        case .none: []
        case .wipe: [(.mac, "This Mac's keeper wipes the instance's keys, and keeps its log.")]
        case .keep: [(.mac, "This Mac's keeper keeps the instance's keys: storage that FarCast cannot find may hold data that only they open.")]
        case .untouched: [(.mac, "This Mac has a keeper that nothing ties to this instance, so it is left as it is.")]
        }
        if !elsewhere.isEmpty {
            let names = list(elsewhere.map { Display.name($0.device) + ($0.isRevoked ? " (revoked)" : "") })
            lines.append((.note, "\(names) \(elsewhere.count == 1 ? "holds" : "hold") the instance's keys too, and \(elsewhere.count == 1 ? "keeps" : "keep") them: a release cannot reach another device."))
        }
        return lines
    }

    /// What nobody can read again, for a list of its own.
    static func lost(_ loss: PlanLoss) -> String {
        switch loss {
        case .applicationsFiles: "what its applications keep in the cluster"
        case .images: "its image registry, builds included"
        case .storage: "everything in its encrypted storage"
        case .storageNotCounted: "whatever its encrypted storage holds: FarCast could not look into it"
        case .storageNotFound: "whatever storage of it is left in Google: FarCast cannot find any, and erases the keys that would open it"
        }
    }

    /// What to look for before a release erases the instance's keys, and who
    /// keeps them all the same: this Mac's keeper, where the plan does not
    /// say that it is wiped, and other devices. It stands on the page before
    /// the name is typed, and not only in the plan's every detail.
    static func first(_ plan: PlanDocument) -> [String] {
        var lines: [String] = []
        // farcast says it in a notice, which has no code to know it by. The
        // two facts here are what it goes by.
        if plan.storedData == .noBucket, plan.erased.contains(.storageKeys) {
            lines.append("Look in Google's console, under Cloud Storage, for a bucket named farcast-\(Display.name(plan.instance))-*. If there is one, the storage keys that this Mac erases are what opens it.")
        }
        for case .keepers(let here, let elsewhere) in plan.facts {
            lines += keepers(here == .wipe && plan.erased.contains(.keeperBundle) ? .none : here, elsewhere).map(\.1)
        }
        return lines
    }

    static func erased(_ item: EraseItem) -> String {
        switch item {
        case .readerKeys: "this Mac's two reader keys and their certificates"
        case .writerKeys: "this Mac's two writer keys and their certificates"
        case .googleMadeKey: "this Mac's copy of the key that Google made"
        case .pendingInstall: "this Mac's notes of the install"
        case .uploadedReaderKey: "the reader's key that was uploaded to Google"
        case .storageKeys: "the storage keys on this Mac, which alone open what it stored"
        case .tunnelKeys: "the tunnel's keys, and the instance's own certificate authority"
        case .accountKeys: "the keys of its account at the certificate authority"
        case .keeperBundle: "the instance's keys in this Mac's keeper"
        case .instanceRecord: "the instance's record"
        }
    }

    // MARK: - Who

    private static func signIn(_ route: IdentityRoute) -> String {
        switch route {
        case .certificate: "Google lets this Mac in by its own certificates. No key made by Google is used."
        case .publicKey, .uploadedKey: "Google lets this Mac in by a key made here and uploaded."
        case .googleMadeKey: "Google lets this Mac in by a key Google made, kept on this Mac."
        case .noRoute: "No way for Google to let this Mac in is recorded."
        case .unknown: "Google lets this Mac in by a way this FarCast does not know."
        }
    }

    private static func component(_ slug: String) -> String {
        // DataSphere's image is named after its server.
        SystemComponent.all.first { $0.slug == slug || "\($0.slug)d" == slug }?.name ?? Display.name(slug)
    }

    private static func key(_ name: String) -> String {
        switch name {
        case "instance_ca": "the instance's own certificate authority"
        case "fatline_leaf": "its tunnel"
        case "operator_leaf": "this Mac"
        case "keyholder_leaf": "DataSphere"
        case "keyring": "what you store"
        default: Display.name(name)
        }
    }

    /// What the reader may see. A thing with no words here is named as it
    /// is: a consent never rounds it off.
    private static func reads(_ items: [String]) -> [String] {
        var phrases: [String] = [], others: [String] = []
        for item in items {
            let phrase: String? = switch item {
            case "deployments", "statefulsets", "pods", "jobs": "what runs there"
            case "pods/log": "its logs"
            case let item where records.contains { item.hasPrefix($0) }: "FarCast's own records"
            default: nil
            }
            if let phrase {
                if !phrases.contains(phrase) { phrases.append(phrase) }
            } else {
                others.append(Display.name(item))
            }
        }
        guard !(phrases + others).isEmpty else { return [] }
        return ["This Mac may see \(list(phrases + others)). It may change nothing."]
    }

    private static let records = [
        "configmap/technocore-", "configmap/fatline-", "configmap/datasphered-", "configmap/farcast-",
        "serviceaccount/datasphered", "serviceaccount/farcast-",
    ]

    /// "a", "a and b", "a, b and c".
    static func list(_ items: [String]) -> String {
        guard let last = items.last else { return "" }
        return items.count == 1 ? last : items.dropLast().joined(separator: ", ") + " and " + last
    }

    // MARK: - The whole of it

    /// Every fact as farcast states it, and the digest a confirm is bound
    /// to: the technical detail.
    static func detail(_ plan: PlanDocument) -> String {
        var lines = [
            "instance  \(plan.instance)", "project   \(plan.project)", "region    \(plan.region)", "cluster   \(plan.cluster)", "",
        ]
        // A line a fact: what one says never makes a line that looks like
        // another's.
        for fact in plan.facts { lines += detail(fact).map(Display.name) }
        lines += plan.blocks.map { Display.name("blocked   \($0.message)") }
        lines += ["", "digest    \(plan.digest)"]
        return Display.message(lines.joined(separator: "\n"))
    }

    private static func detail(_ fact: PlanFact) -> [String] {
        switch fact {
        case .cost(let cost):
            cost.standing.map { "cost      \(CostWords.line($0)), \(monthly($0.monthCents, most: $0.maxMonthCents))" } + [
                "cost      all that this adds, \(monthly(cost.standingCents, most: cost.standingMaxCents))",
                "cost      floor \(Format.dollars(cost.floorCents)), limit \(Format.dollars(cost.limitCents))",
                "cost      prices of \(cost.pricing.region), \(cost.pricing.asOf)",
            ]
        case .setup(let sha256, let origin): ["setup     \(sha256), project \(origin == .setup ? "made by it" : "given")"]
        case .cloud(let service, let action, let target): ["cloud     \(service) \(action) \(target)"]
        case .region(let id, let inCatalogue): ["region    \(id), \(inCatalogue ? "" : "not ")in farcast's catalogue"]
        case .identityRoute(let route): ["identity  \(route.rawValue)"]
        case .image(let image):
            ["image     \(image.component) \(image.action.rawValue) \(image.target)\(image.replacesOtherVersion ? ", in place of another version's" : "")"]
        case .mint(let name): ["mint      \(name)"]
        case .write(let kind, let namespace, let name, let method): ["write     \(kind) \(namespace.isEmpty ? "" : namespace + "/")\(name), \(method.rawValue)"]
        case .readerMayRead(let items): items.map { "may read  \($0)" }
        case .unseal(let component, let replicas, let applications):
            ["unseal    \(component), \(replicas) replicas, working keys of \(applications.isEmpty ? "no application" : list(applications))"]
        case .readerGrant(let grant): ["grant     \(grant.member) gets \(list(grant.roles)) on \(grant.target)"]
        case .grant(let grant):
            [
                "grant     \(grant.serviceAccount) gets \(list(grant.roles)) on \(grant.target), \(grant.applies ? "given by farcast" : "not given by farcast")",
                "grant     to \(grant.principal.isEmpty ? "an ID not known yet" : grant.principal), \(grant.state.rawValue)",
                "grant     shared name \(grant.sharedPrincipal.isEmpty ? "not known yet" : grant.sharedPrincipal), \(grant.shared.rawValue)",
            ]
        case .kernelSettings(let settings):
            [
                "kernel    looks every \(seconds(settings.intervalSeconds)), adapting \(settings.adapts ? "on" : "off"), cooldown \(seconds(settings.adaptCooldownSeconds))",
                "kernel    meters \(settings.namespaces.isEmpty ? "nothing" : list(settings.namespaces))",
                settings.reader.isEmpty ? "kernel    no reader follows it"
                    : "kernel    reader \(settings.reader), bound now in \(settings.readerBindingsCreated.isEmpty ? "nothing" : list(settings.readerBindingsCreated))",
            ]
        case .costLimit(let limit):
            [
                "limit     \(limit.kernel == .read ? limit.oldAmount : "\(limit.kernel.rawValue) in the cluster") to \(limit.newAmount), recorded \(limit.recordedAmount.isEmpty ? "none" : limit.recordedAmount)",
                "limit     spending \(limit.counted.rawValue)\(limit.lookedAt.isEmpty ? "" : ", looked at \(limit.lookedAt)")\(limit.level.isEmpty ? "" : ", all of it \(limit.level)")\(limit.appsLevel.isEmpty ? "" : ", applications \(limit.appsLevel)")",
                "limit     stops applications: \(limit.stopsApplications ? "yes" : "no"), closes the public side: \(limit.closesPublic ? "yes" : "no"), keeps it closed: \(limit.publicStaysClosed ? "yes" : "no")",
            ]
        case .pin(let pin):
            [
                "pin       requires \(pin.require.isEmpty ? "none" : list(pin.require)), retired \(pin.retired.isEmpty ? "none" : list(pin.retired))",
                "pin       drops \(pin.lowering.isEmpty ? "none" : list(pin.lowering))\(pin.repairing ? ", replaces one that could not be read" : "")",
            ]
        case .restart(let component, let because): ["restart   \(component): \(because)"]
        case .storedData(let bucket, let data): ["stored    \(bucket.isEmpty ? "no bucket" : bucket), \(word(data))"]
        case .keepers(let here, let elsewhere):
            ["keepers   here: \(here.rawValue)"] + elsewhere.map { "keepers   elsewhere: \($0.device)\($0.isRevoked ? ", revoked" : "")" }
        case .teardown(let teardown, let isPartial, let origin): ["teardown  \(word(teardown))\(isPartial ? ", partial" : "")\(origin.map { ", project \($0 == .setup ? "made by the setup" : "given")" } ?? "")"]
        case .erases(let items): items.map { "erases    \($0.rawValue)" }
        case .notice(let text): ["notice    \(text)"]
        }
    }

    private static func monthly(_ cents: Int, most: Int?) -> String {
        "\(Format.dollars(cents)) a month" + (most.map { ", at most \(Format.dollars($0))" } ?? "")
    }

    private static func seconds(_ count: Int) -> String {
        count == 0 ? "its own default" : Plural.count(count, "second", "seconds")
    }

    private static func word(_ data: StoredData) -> String {
        switch data {
        case .noBucket: "none"
        case .empty: "empty"
        case .holdsData: "holds_data"
        case .notCounted(let why): "not_counted, \(why.rawValue)"
        case .gone: "gone"
        }
    }

    private static func word(_ teardown: Teardown) -> String {
        switch teardown {
        case .block(_, let sha256): sha256
        case .hashOnly(let sha256): "\(sha256), shown once Google has deleted the rest"
        case .neverShown, .idsGone, .notRecorded: "none: \(teardown.reason ?? "")"
        }
    }
}
