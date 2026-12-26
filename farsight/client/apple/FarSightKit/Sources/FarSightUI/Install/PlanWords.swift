import FarSightCore

/// A plan's facts in plain words, by where each thing happens. What a
/// screen says under a heading of its own is left to it: what the plan
/// costs, what nobody can read again, and the teardown. A fact with no
/// words here is said as farcast wrote it, never left out.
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
        // Said once for all of their kind, where the first of them stands.
        var pushed: [String] = [], images: [String] = [], keys: [String] = [], written = 0
        for fact in plan.facts {
            switch fact {
            case .cloud("artifactregistry", "push_image", let target):
                // The image's last word, before its digest.
                pushed.append(component(String(target.prefix { $0 != "\u{40}" }.split(separator: "/").last ?? "")))
            case .image(let name): images.append(component(name))
            case .mint(let name): keys.append(key(name))
            case .write: written += 1
            default: break
            }
        }
        for fact in plan.facts {
            switch fact {
            case .cost, .unreadable, .teardown: break
            case .setup: said.append((.google, "It uses the setup you pasted, and no other."))
            case .cloud("artifactregistry", "push_image", _):
                if !pushed.isEmpty { said.append((.google, "\(list(pushed)) \(pushed.count == 1 ? "is" : "are") sent to the instance's registry.")) }
                pushed = []
            case .cloud(let service, let action, let target): said.append((.google, cloud(service, action, target)))
            case .region(let id, let inCatalogue):
                if !inCatalogue { said.append((.note, "FarCast does not know the region \(Display.name(id)), and could not check it.")) }
            case .identityRoute(let route): said.append((.mac, signIn(route)))
            case .image:
                if !images.isEmpty { said.append((.cluster, "\(list(images)) \(images.count == 1 ? "starts" : "start") in it, as this FarCast carries \(images.count == 1 ? "it" : "them").")) }
                images = []
            case .mint:
                if !keys.isEmpty { said.append((.mac, "New keys are made for \(list(keys)).")) }
                keys = []
            case .write:
                if written > 0 { said.append((.cluster, "FarCast writes \(Plural.count(written, "object", "objects")) there, each named below.")) }
                written = 0
            case .readerMayRead(let items): said += reads(items).map { (.cluster, $0) }
            case .unseal(let name, _, let applications):
                let sent = applications.isEmpty ? "No working key is sent, since there is no application yet." : "The working keys of \(list(applications.map(Display.name))) are sent."
                said.append((.cluster, "\(component(name))'s storage is opened from this Mac. \(sent)"))
            case .erases(let items): said += items.map { (.mac, "Erased: \(Display.message($0)).") }
            case .notice(let text): said.append((.note, Display.message(text)))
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
        case ("artifactregistry", "set_reader_repository_grant"): "This Mac may read the instance's registry, and change nothing in it."
        case ("artifactregistry", "delete_repository"): "The instance's image registry is deleted."
        case ("storage", "create_bucket"): "A storage bucket is created for the instance. What DataSphere puts in it is encrypted first."
        case ("storage", "set_bucket_grant"): "DataSphere may use that bucket."
        case ("storage", "set_reader_bucket_grant"): "This Mac may read that bucket, whose contents are encrypted, and change nothing in it."
        case ("storage", "delete_bucket"): "The instance's encrypted storage is deleted."
        default: Display.name("\(service): \(action) \(target)")
        }
    }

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
            cost.standing.map { "cost      \($0.what), \(Format.dollars($0.monthCents)) a month" } + [
                "cost      floor \(Format.dollars(cost.floorCents)), limit \(Format.dollars(cost.limitCents))",
                "cost      prices of \(cost.pricing.region), \(cost.pricing.asOf)",
            ]
        case .setup(let sha256, let origin): ["setup     \(sha256), project \(origin == .setup ? "made by it" : "given")"]
        case .cloud(let service, let action, let target): ["cloud     \(service) \(action) \(target)"]
        case .region(let id, let inCatalogue): ["region    \(id), \(inCatalogue ? "" : "not ")in farcast's catalogue"]
        case .identityRoute(let route): ["identity  \(route.rawValue)"]
        case .image(let component): ["image     \(component)"]
        case .mint(let name): ["mint      \(name)"]
        case .write(let kind, let namespace, let name): ["write     \(kind) \(namespace.isEmpty ? "" : namespace + "/")\(name)"]
        case .readerMayRead(let items): items.map { "may read  \($0)" }
        case .unseal(let component, let replicas, let applications):
            ["unseal    \(component), \(replicas) replicas, working keys of \(applications.isEmpty ? "no application" : list(applications))"]
        case .teardown(.block(_, let sha256)): ["teardown  \(sha256)"]
        case .teardown(.neverShown(let reason)), .teardown(.idsGone(let reason)): ["teardown  none: \(reason)"]
        case .erases(let items): items.map { "erases    \($0)" }
        case .unreadable(let items): items.map { "lost      \($0)" }
        case .notice(let text): ["notice    \(text)"]
        }
    }
}
