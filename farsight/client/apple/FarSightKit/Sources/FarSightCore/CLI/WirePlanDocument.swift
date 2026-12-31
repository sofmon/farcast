import Foundation

// A plan as the wire carries it, schema 1: a mirror of the Go types in
// farsight/cli/internal/plan (plan.go, facts.go, releasefacts.go), by the
// rules of WireDocuments.swift. An array that is null is read as none.
//
// One yes covers all that a plan states, so whatever is left out here is
// something the operator is not told. It is this, and no more:
//
//   the document's `generated_at` and `seen`: neither is bound by the digest,
//   and none of these commands has anything to say in `seen`;
//   the target's provider, endpoint, creation time and namespace ID, and
//   `cluster_identity`, which say which instance it is, and are bound;
//   an image's `go`, `current` and `source`: what the component runs today is
//   said by the action and by `replaces_other_version`;
//   a mint's `subject`; a write's `api`, `force`, `resource_version` and
//   `sha256`; the setup's `line_hmac`; an erase's `state`;
//   the reader's `email`, `iam_role` and `namespaces`, which the setup and the
//   writes settle;
//   a cost line's `replicas`, `cpu_milli` and `mem_mib`: its price has them in
//   it.
//
// Every one of them is bound by the digest but the document's own two, and all
// of them must be there: `WirePlanOdd` holds a plan to the members it is known
// to have.

/// `plan.Document`.
struct WirePlan: Decodable {
    let digest: String
    let bound: WirePlanBound
    /// What `bound` itself has that this build does not know, or lacks.
    let odd: WirePlanOdd?

    private enum Key: String, CodingKey { case digest, bound }

    init(from decoder: any Decoder) throws {
        let container = try decoder.container(keyedBy: Key.self)
        digest = try container.decode(String.self, forKey: .digest)
        bound = try container.decode(WirePlanBound.self, forKey: .bound)
        odd = try WirePlanOdd(in: container.superDecoder(forKey: .bound), "bound")
    }
}

/// Where a plan is not of the shape this build knows. Go writes every member of
/// a fact, and an empty list as [] or null, so one that is not there was given
/// another name, and would read as "none". One that this build does not know
/// states something nobody would be told.
enum WirePlanOdd: Equatable {
    case unknown(String)
    case missing(String)

    /// Every member that Go writes, by the fact's type, and by its path where
    /// an object stands in one. A cost that is paid once has no place here: a
    /// plan that holds one is refused.
    static let members: [String: Set<String>] = [
        "bound": ["protocol", "farcast", "command", "instance", "target", "stage", "options", "cluster_identity", "facts", "blocked"],
        "bound.target": ["provider", "project", "region", "cluster", "endpoint", "created_at", "system_namespace_uid"],
        "bound.options": ["flag", "value"],
        "bound.blocked": ["kind", "message"],
        "cost": ["type", "currency", "period", "limit_cents", "standing", "one_off", "standing_month_cents", "standing_max_month_cents", "floor_month_cents", "below_floor", "pricing"],
        "cost.standing": ["name", "what", "replicas", "cpu_milli", "mem_mib", "month_cents", "max_month_cents"],
        "cost.pricing": ["region", "as_of"],
        "setup": ["type", "sha256", "line_hmac", "project_origin"],
        "cloud": ["type", "service", "action", "target"],
        "region": ["type", "region", "in_catalogue"],
        "identity_route": ["type", "writer"],
        "image": ["type", "component", "action", "target", "go", "current", "replaces_other_version", "source"],
        "image.current": ["image", "origin", "farcast", "go"],
        "image.source": ["dir", "go_path", "go_version"],
        "mint": ["type", "what", "subject"],
        "write": ["type", "api", "kind", "namespace", "name", "method", "force", "resource_version", "sha256"],
        "reader": ["type", "email", "iam_role", "scope", "namespaces", "resources", "configmaps", "service_accounts"],
        "reader_grant": ["type", "resource", "target", "member", "roles"],
        "grant": ["type", "name", "target", "service_account", "principal", "roles", "state", "shared_principal", "shared", "apply"],
        "kernel_settings": ["type", "adapt", "adapt_cooldown_s", "interval_s", "namespaces", "reader", "reader_bindings_created"],
        "cost_limit": [
            "type", "currency", "period", "kernel", "old_amount", "new_amount", "recorded_amount", "counted", "looked_at", "level", "apps_level",
            "closes_public", "public_stays_closed", "stops_applications",
        ],
        "pin": ["type", "require", "retired", "lowering", "repairing"],
        "restart": ["type", "component", "because"],
        "unseal": ["type", "component", "replicas", "applications"],
        "stored_data": ["type", "bucket", "state", "reason"],
        "keepers": ["type", "here", "elsewhere"],
        "keepers.elsewhere": ["device", "revoked"],
        "teardown": ["type", "sha256", "block", "partial", "none", "project_origin"],
        "erase": ["type", "state", "items"],
        "notice": ["type", "text"],
    ]

    /// Any member's name.
    private struct Name: CodingKey {
        let stringValue: String
        var intValue: Int? { nil }
        init(stringValue: String) { self.stringValue = stringValue }
        init?(intValue: Int) { nil }
    }

    /// The names of an object's members, and nothing of what they hold.
    private struct Names: Decodable {
        let names: Set<String>
        init(from decoder: any Decoder) throws {
            names = Set(try decoder.container(keyedBy: Name.self).allKeys.map(\.stringValue))
        }
    }

    /// nil where what `decoder` stands at has the members of `path`, and no
    /// other, and so has every object in it.
    init?(in decoder: any Decoder, _ path: String) throws {
        let container = try decoder.container(keyedBy: Name.self)
        var objects = [(path, Set(container.allKeys.map(\.stringValue)))]
        for inner in Self.members.keys.sorted() where inner.hasPrefix(path + ".") {
            let name = Name(stringValue: String(inner.dropFirst(path.count + 1)))
            guard container.contains(name), try !container.decodeNil(forKey: name) else { continue }
            // Each object of a list, or the one that stands there.
            let listed = try (try? container.decode([Names].self, forKey: name)) ?? [container.decode(Names.self, forKey: name)]
            objects += listed.map { (inner, $0.names) }
        }
        for (path, there) in objects {
            let known = Self.members[path] ?? []
            if let gone = known.subtracting(there).min() { self = .missing("\(path).\(gone)"); return }
            if let new = there.subtracting(known).min() { self = .unknown("\(path).\(new)"); return }
        }
        return nil
    }
}

/// `plan.Bound`.
struct WirePlanBound: Decodable {
    /// `plan.Target`: all of it "" for a pending install whose own file is
    /// gone.
    struct Target: Decodable {
        let project: String
        let region: String
        let cluster: String
    }

    /// `plan.Option`: a flag that changes what the command does.
    struct Option: Decodable, Equatable {
        let flag: String
        let value: String
    }

    /// `plan.Block`.
    struct Block: Decodable {
        let kind: String
        let message: String
    }

    let `protocol`: String
    let farcast: WireStamp
    let command: String
    let instance: String
    let target: Target
    let stage: String
    let options: [Option]?
    let facts: [WirePlanFact]?
    let blocked: [Block]?
}

/// `plan.Fact`, by its type's word. A type that no install, abandon or release
/// states is `odd`, whatever it holds, and so is one of theirs of another shape.
enum WirePlanFact: Decodable {
    case cost(Cost)
    case setup(Setup)
    case cloud(Cloud)
    case region(Region)
    case identityRoute(IdentityRoute)
    case image(Image)
    case mint(Mint)
    case write(Write)
    case reader(Reader)
    case readerGrant(ReaderGrant)
    case grant(Grant)
    case kernelSettings(KernelSettings)
    case costLimit(CostLimit)
    case pin(Pin)
    case restart(Restart)
    case unseal(Unseal)
    case storedData(StoredData)
    case keepers(Keepers)
    case teardown(Teardown)
    case erase(Erase)
    case notice(Notice)
    case odd(WirePlanOdd)

    private enum Key: String, CodingKey { case type }

    init(from decoder: any Decoder) throws {
        let type = try decoder.container(keyedBy: Key.self).decode(String.self, forKey: .type)
        if WirePlanOdd.members[type] != nil, let odd = try WirePlanOdd(in: decoder, type) {
            self = .odd(odd)
            return
        }
        self = switch type {
        case "cost": .cost(try Cost(from: decoder))
        case "setup": .setup(try Setup(from: decoder))
        case "cloud": .cloud(try Cloud(from: decoder))
        case "region": .region(try Region(from: decoder))
        case "identity_route": .identityRoute(try IdentityRoute(from: decoder))
        case "image": .image(try Image(from: decoder))
        case "mint": .mint(try Mint(from: decoder))
        case "write": .write(try Write(from: decoder))
        case "reader": .reader(try Reader(from: decoder))
        case "reader_grant": .readerGrant(try ReaderGrant(from: decoder))
        case "grant": .grant(try Grant(from: decoder))
        case "kernel_settings": .kernelSettings(try KernelSettings(from: decoder))
        case "cost_limit": .costLimit(try CostLimit(from: decoder))
        case "pin": .pin(try Pin(from: decoder))
        case "restart": .restart(try Restart(from: decoder))
        case "unseal": .unseal(try Unseal(from: decoder))
        case "stored_data": .storedData(try StoredData(from: decoder))
        case "keepers": .keepers(try Keepers(from: decoder))
        case "teardown": .teardown(try Teardown(from: decoder))
        case "erase": .erase(try Erase(from: decoder))
        case "notice": .notice(try Notice(from: decoder))
        default: .odd(.unknown(type))
        }
    }

    /// `plan.CostFact`. Of a one-off cost only that there is one is read:
    /// none of these commands has any, and the app has no words for one.
    struct Cost: Decodable {
        struct Standing: Decodable {
            let name: String
            let what: String
            let monthCents: Int
            let maxMonthCents: Int?

            enum CodingKeys: String, CodingKey {
                case name, what
                case monthCents = "month_cents"
                case maxMonthCents = "max_month_cents"
            }
        }

        struct OneOff: Decodable {}

        let currency: String
        let period: String
        let limitCents: Int
        let standing: [Standing]?
        let oneOff: [OneOff]?
        let standingMonthCents: Int
        let standingMaxMonthCents: Int?
        let floorMonthCents: Int
        let belowFloor: Bool
        let pricing: WirePricing

        enum CodingKeys: String, CodingKey {
            case currency, period
            case limitCents = "limit_cents"
            case standing
            case oneOff = "one_off"
            case standingMonthCents = "standing_month_cents"
            case standingMaxMonthCents = "standing_max_month_cents"
            case floorMonthCents = "floor_month_cents"
            case belowFloor = "below_floor"
            case pricing
        }
    }

    /// `plan.SetupFact`.
    struct Setup: Decodable {
        let sha256: String
        let projectOrigin: String

        enum CodingKeys: String, CodingKey {
            case sha256
            case projectOrigin = "project_origin"
        }
    }

    /// `plan.CloudFact`.
    struct Cloud: Decodable {
        let service: String
        let action: String
        let target: String
    }

    /// `plan.RegionFact`.
    struct Region: Decodable {
        let region: String
        let inCatalogue: Bool

        enum CodingKeys: String, CodingKey {
            case region
            case inCatalogue = "in_catalogue"
        }
    }

    /// `plan.IdentityRouteFact`.
    struct IdentityRoute: Decodable {
        let writer: String
    }

    /// `plan.ImageFact`.
    struct Image: Decodable {
        let component: String
        let action: String
        let target: String
        let replacesOtherVersion: Bool

        enum CodingKeys: String, CodingKey {
            case component, action, target
            case replacesOtherVersion = "replaces_other_version"
        }
    }

    /// `plan.MintFact`.
    struct Mint: Decodable {
        let what: String
    }

    /// `plan.WriteFact`.
    struct Write: Decodable {
        let kind: String
        let namespace: String
        let name: String
        let method: String
    }

    /// `plan.ReaderFact`. Its scope is read because the words for what it may
    /// see hold for one scope alone.
    struct Reader: Decodable {
        let scope: String
        let resources: [String]?
        let configMaps: [String]?
        let serviceAccounts: [String]?

        enum CodingKeys: String, CodingKey {
            case scope, resources
            case configMaps = "configmaps"
            case serviceAccounts = "service_accounts"
        }
    }

    /// `plan.ReaderGrantFact`.
    struct ReaderGrant: Decodable {
        let resource: String
        let target: String
        let member: String
        let roles: [String]?
    }

    /// `plan.GrantFact`.
    struct Grant: Decodable {
        let name: String
        let target: String
        let serviceAccount: String
        let principal: String
        let roles: [String]?
        let state: String
        let sharedPrincipal: String
        let shared: String
        let apply: Bool

        enum CodingKeys: String, CodingKey {
            case name, target
            case serviceAccount = "service_account"
            case principal, roles, state
            case sharedPrincipal = "shared_principal"
            case shared, apply
        }
    }

    /// `plan.KernelSettingsFact`.
    struct KernelSettings: Decodable {
        let adapt: Bool
        let adaptCooldownSeconds: Int
        let intervalSeconds: Int
        let namespaces: [String]?
        let reader: String
        let readerBindingsCreated: [String]?

        enum CodingKeys: String, CodingKey {
            case adapt
            case adaptCooldownSeconds = "adapt_cooldown_s"
            case intervalSeconds = "interval_s"
            case namespaces, reader
            case readerBindingsCreated = "reader_bindings_created"
        }
    }

    /// `plan.CostLimitFact`. Its amounts are farcast's own text.
    struct CostLimit: Decodable {
        let currency: String
        let period: String
        let kernel: String
        let oldAmount: String
        let newAmount: String
        let recordedAmount: String
        let counted: String
        let lookedAt: String
        let level: String
        let appsLevel: String
        let closesPublic: Bool
        let publicStaysClosed: Bool
        let stopsApplications: Bool

        enum CodingKeys: String, CodingKey {
            case currency, period, kernel
            case oldAmount = "old_amount"
            case newAmount = "new_amount"
            case recordedAmount = "recorded_amount"
            case counted
            case lookedAt = "looked_at"
            case level
            case appsLevel = "apps_level"
            case closesPublic = "closes_public"
            case publicStaysClosed = "public_stays_closed"
            case stopsApplications = "stops_applications"
        }
    }

    /// `plan.PinFact`.
    struct Pin: Decodable {
        let require: [String]?
        let retired: [String]?
        let lowering: [String]?
        let repairing: Bool
    }

    /// `plan.RestartFact`.
    struct Restart: Decodable {
        let component: String
        let because: String
    }

    /// `plan.UnsealFact`.
    struct Unseal: Decodable {
        let component: String
        let replicas: Int
        let applications: [String]?
    }

    /// `plan.StoredDataFact`.
    struct StoredData: Decodable {
        let bucket: String
        let state: String
        let reason: String
    }

    /// `plan.KeepersFact`.
    struct Keepers: Decodable {
        struct Device: Decodable {
            let device: String
            let revoked: Bool
        }

        let here: String
        let elsewhere: [Device]?
    }

    /// `plan.TeardownFact`.
    struct Teardown: Decodable {
        let sha256: String
        let block: String
        let partial: Bool
        let none: String
        let projectOrigin: String

        enum CodingKeys: String, CodingKey {
            case sha256, block, partial, none
            case projectOrigin = "project_origin"
        }
    }

    /// `plan.EraseFact`.
    struct Erase: Decodable {
        let items: [String]?
    }

    /// `plan.NoticeFact`.
    struct Notice: Decodable {
        let text: String
    }
}
