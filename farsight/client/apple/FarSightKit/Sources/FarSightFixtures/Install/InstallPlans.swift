import FarSightCore

extension InstallFixtures {
    /// What a plan depends on beside the setup itself: how far the instance
    /// has come.
    public struct Extent: Sendable, Equatable {
        public enum Cluster: Sendable, Equatable {
            case absent
            /// One an unfinished create left, as it was asked for.
            case asAsked
            case failed
            /// The instance's own, up and billing.
            case running
        }

        /// What the provider holds under the instance's cluster's name.
        public var cluster: Cluster = .absent
        /// The instance's image registry is there already.
        public var hasRegistry = false
        /// The tunnel and its keys.
        public var isConnected = false
        /// What this Mac may read is granted.
        public var mayRead = false
        public var hasKernel = false
        /// Encrypted storage, its bucket and its keys.
        public var hasStorage = false
        /// The setup was shown, so an Owner may have pasted it.
        public var wasShown = true

        public init(
            cluster: Cluster = .absent, hasRegistry: Bool = false, isConnected: Bool = false, mayRead: Bool = false,
            hasKernel: Bool = false, hasStorage: Bool = false, wasShown: Bool = true
        ) {
            self.cluster = cluster
            self.hasRegistry = hasRegistry
            self.isConnected = isConnected
            self.mayRead = mayRead
            self.hasKernel = hasKernel
            self.hasStorage = hasStorage
            self.wasShown = wasShown
        }
    }

    /// The plan `command` prints for the instance `setup` is for, its digest
    /// over everything in it. The facts are farcast's own where a command
    /// has a plan today, in its words, and §5.6's, §5.7's and §5.11's where
    /// it has none yet.
    public static func plan(
        _ command: PlanCommand, for setup: SetupDocument, extent: Extent = Extent(), blocks: [InstallFailure] = []
    ) -> PlanDocument {
        let cluster = "farcast-\(setup.name)"
        let registry = "\(setup.region)-docker.pkg.dev/\(setup.project)/\(cluster)"
        let facts: [PlanFact] = switch command {
        case .install: install(setup, extent, cluster, registry)
        case .abandon: abandon(setup, extent)
        case .release: release(setup, extent, cluster, registry)
        }
        var plan = PlanDocument(
            command: command, instance: setup.name, digest: "", project: setup.project, region: setup.region, cluster: cluster,
            facts: facts, blocks: blocks
        )
        plan.digest = digest(plan)
        return plan
    }

    /// The one plan an install is agreed to by: the cluster, and every part
    /// of FarCast it does not have yet.
    private static func install(_ setup: SetupDocument, _ extent: Extent, _ cluster: String, _ registry: String) -> [PlanFact] {
        let isMade = extent.cluster == .running
        let found: String? = switch extent.cluster {
        case .absent: "No cluster named \(cluster) is in \(setup.region) yet."
        case .asAsked: "A cluster named \(cluster) is already in \(setup.region), set up as asked. It becomes this instance's."
        case .failed: "A cluster named \(cluster) is in \(setup.region), in an error state."
        case .running: nil
        }
        var facts: [PlanFact] = [
            cost(setup, (isMade ? [] : [CostFact.Standing(what: "the cluster", monthCents: clusterCents, name: "cluster")]) + (extent.isConnected ? [] : [
                CostFact.Standing(what: "the public mTLS load balancer", monthCents: tunnelAddressCents, name: "carrier"),
                CostFact.Standing(what: "FatLine and its Shrike monitor", monthCents: tunnelCents, name: "fatline"),
            ]) + (extent.hasKernel ? [] : [CostFact.Standing(what: "the kernel", monthCents: kernelCents, name: "technocore")])
                + (extent.hasStorage ? [] : [CostFact.Standing(what: "the keyholder", monthCents: keyHolderCents, name: "keyholder")])),
            .setup(blockSHA256: setup.blockSHA256, origin: setup.origin),
        ]
        if !isMade { facts.append(.cloud(service: "container", action: "create_cluster", target: cluster)) }
        facts += ensureRegistry(extent, registry)
        if !extent.isConnected {
            facts += [.image(component: "fatline"), .image(component: "shrike"), .mint("instance_ca"), .mint("fatline_leaf"), .mint("operator_leaf")]
            facts += [pushed("fatline", registry), pushed("shrike", registry), namespace]
            facts += [
                system("Secret", "fatline-mtls"), system("Deployment", "fatline"), system("PodDisruptionBudget", "fatline"),
                system("Service", "fatline-egress"), system("Service", "fatline"),
            ]
        }
        if !extent.mayRead {
            facts += reading(registry)
            // With the storage it is granted as that is made.
            if extent.hasStorage { facts.append(readerBucket(cluster)) }
        }
        if !extent.hasKernel { facts += kernel(registry) }
        if !extent.hasStorage { facts += storage(cluster, registry) }
        facts += [.region(id: setup.region, inCatalogue: catalogue.region(setup.region) != nil), .identityRoute(.certificate)]
        if let found { facts.append(.notice(found)) }
        return facts + [
            .notice("The cluster's machines run as the instance's own account, and Google keeps system logs only."),
            .notice(extent.cluster != .absent
                ? "The cluster bills already, and does until the instance is released."
                : "Billing starts when the cluster is created and runs until the instance is released."),
        ]
    }

    private static func reading(_ registry: String) -> [PlanFact] {
        [
            .readerMayRead([
                "deployments", "statefulsets", "pods", "pods/log", "jobs",
                "configmap/technocore-namespaces", "configmap/technocore-ledger", "configmap/technocore-profiles",
                "configmap/fatline-egress-policy", "configmap/datasphered-pin",
                "serviceaccount/datasphered", "serviceaccount/farcast-builder",
            ]),
            .write(kind: "ClusterRole", namespace: "", name: "farcast-reader-namespaces"),
            .write(kind: "ClusterRoleBinding", namespace: "", name: "farcast-reader-namespaces"),
            .write(kind: "ClusterRole", namespace: "", name: "farcast-reader"),
            system("Role", "farcast-reader-serviceaccounts"),
            system("RoleBinding", "farcast-reader-serviceaccounts"),
            system("RoleBinding", "farcast-reader"),
            .cloud(service: "artifactregistry", action: "set_reader_repository_grant", target: registry),
        ]
    }

    private static func kernel(_ registry: String) -> [PlanFact] {
        [
            .image(component: "technocore"),
            pushed("technocore", registry),
            system("ServiceAccount", "farcast-builder"),
            system("ServiceAccount", "technocore"),
            .write(kind: "ClusterRole", namespace: "", name: "technocore"),
            system("RoleBinding", "technocore"),
            system("Role", "technocore-ledger"),
            system("RoleBinding", "technocore-ledger"),
            system("Deployment", "technocore"),
            system("ConfigMap", "technocore-namespaces"),
        ]
    }

    private static func readerBucket(_ cluster: String) -> PlanFact {
        .cloud(service: "storage", action: "set_reader_bucket_grant", target: bucket(cluster))
    }

    private static func storage(_ cluster: String, _ registry: String) -> [PlanFact] {
        [
            .image(component: "datasphered"),
            pushed("datasphered", registry),
            .cloud(service: "storage", action: "create_bucket", target: bucket(cluster)),
            .cloud(service: "storage", action: "set_bucket_grant", target: bucket(cluster)),
            readerBucket(cluster),
            .mint("keyholder_leaf"),
            .mint("keyring"),
            system("ServiceAccount", "datasphered"),
            system("ConfigMap", "datasphered-pin"),
            system("Secret", "datasphered-mtls"),
            system("StatefulSet", "datasphered"),
            system("Service", "datasphered"),
            .notice("The master storage keys are made on this Mac, and stay there. Without them, or a copy of them, nobody can read again what is stored."),
        ]
    }

    /// The abandon of a pending install whose `pending.yaml` is gone, and
    /// with it every ID a teardown needs.
    static func abandonWithoutIDs(_ name: String) -> PlanDocument {
        var plan = PlanDocument(
            command: .abandon, instance: name, digest: "", project: "", region: "", cluster: "farcast-\(name)",
            facts: [
                .teardown(.idsGone(reason: "The pending install's IDs are gone from this Mac, so no teardown can be written.")),
                .erases(["what is left of the pending install, its keys included"]),
            ]
        )
        plan.digest = digest(plan)
        return plan
    }

    /// Over everything in it, so any change of a fact changes it.
    private static func digest(_ plan: PlanDocument) -> String {
        "sha256:" + sha256(String(describing: plan))
    }

    private static func abandon(_ setup: SetupDocument, _ extent: Extent) -> [PlanFact] {
        [
            .teardown(extent.wasShown
                ? teardown(setup)
                : .neverShown(reason: "The setup was never shown, so nothing of it is in Google.")),
            .erases([
                "this Mac's two reader keys and their certificates",
                "this Mac's two writer keys and their certificates",
                "the pending install, and the IDs in it",
            ]),
        ]
    }

    private static func release(_ setup: SetupDocument, _ extent: Extent, _ cluster: String, _ registry: String) -> [PlanFact] {
        var facts: [PlanFact] = [.cloud(service: "container", action: "delete_cluster", target: cluster)]
        var unreadable = ["what its applications keep in the cluster"]
        if extent.hasRegistry {
            facts.append(.cloud(service: "artifactregistry", action: "delete_repository", target: registry))
            unreadable.append("its image registry, builds included")
        }
        if extent.hasStorage {
            facts.append(.cloud(service: "storage", action: "delete_bucket", target: bucket(cluster)))
            unreadable.append("everything in its encrypted storage")
        }
        facts.append(.unreadable(unreadable))
        facts.append(.erases(
            ["this Mac's two reader keys and their certificates", "this Mac's two writer keys and their certificates"]
                + (extent.isConnected ? ["the tunnel's keys"] : [])
                + (extent.hasStorage ? ["the storage keys on this Mac"] : [])
                + ["the instance's record"]
        ))
        facts.append(.teardown(teardown(setup)))
        facts.append(.identityRoute(.certificate))
        if extent.hasStorage {
            facts.append(.notice("If another device keeps its storage keys too, it goes on keeping them: a release cannot reach it."))
        }
        facts.append(.notice("Billing for the instance ends once Google has deleted the cluster and the load balancer."))
        return facts
    }

    private static func cost(_ setup: SetupDocument, _ standing: [CostFact.Standing]) -> PlanFact {
        .cost(CostFact(
            limitCents: setup.costLimitCents, standing: standing,
            floorCents: floor.totalCents, belowFloor: setup.costLimitCents < floor.totalCents, pricing: pricing
        ))
    }

    private static func ensureRegistry(_ extent: Extent, _ registry: String) -> [PlanFact] {
        (extent.hasRegistry ? [] : [.cloud(service: "artifactregistry", action: "create_repository", target: registry)])
            + [.cloud(service: "artifactregistry", action: "set_pull_grant", target: registry)]
    }

    private static func bucket(_ cluster: String) -> String { "gs://\(cluster)-example" }

    private static func pushed(_ component: String, _ registry: String) -> PlanFact {
        .cloud(service: "artifactregistry", action: "push_image", target: "\(registry)/system/\(component)")
    }

    private static let namespace = PlanFact.write(kind: "Namespace", namespace: "", name: Instance.systemNamespace)

    private static func system(_ kind: String, _ name: String) -> PlanFact {
        .write(kind: kind, namespace: Instance.systemNamespace, name: name)
    }
}
