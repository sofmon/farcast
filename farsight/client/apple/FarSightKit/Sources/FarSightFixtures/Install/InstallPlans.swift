import FarSightCore

extension InstallFixtures {
    /// What a plan depends on beside the setup itself: how far the instance
    /// has come.
    public struct Extent: Sendable, Equatable {
        public enum Cluster: Sendable, Equatable {
            case absent
            /// One an unfinished create left, as it was asked for.
            case asAsked
            /// One in an error state, which only ever blocks a plan.
            case failed
            /// The instance's own, up and billing.
            case running
            /// None, for good: the install stopped before it asked for one.
            /// Only a release's plan says it.
            case neverAsked
        }

        /// What the provider holds under the instance's cluster's name.
        public var cluster: Cluster = .absent
        /// The instance's image registry is recorded.
        public var hasRegistry = false
        /// The tunnel and its keys.
        public var isConnected = false
        /// What this Mac may read is granted. farcast grants it before it
        /// starts the kernel or the storage, and where one of those was tried
        /// without it, blocks the plan.
        public var mayRead = false
        public var hasKernel = false
        /// Encrypted storage, its bucket and its keys.
        public var hasStorage = false
        /// What a release finds in that bucket.
        public var stored: StoredData = .empty
        /// The setup was shown, so an Owner may have pasted it.
        public var wasShown = true

        public init(
            cluster: Cluster = .absent, hasRegistry: Bool = false, isConnected: Bool = false, mayRead: Bool = false,
            hasKernel: Bool = false, hasStorage: Bool = false, stored: StoredData = .empty, wasShown: Bool = true
        ) {
            self.cluster = cluster
            self.hasRegistry = hasRegistry
            self.isConnected = isConnected
            self.mayRead = mayRead
            self.hasKernel = hasKernel
            self.hasStorage = hasStorage
            self.stored = stored
            self.wasShown = wasShown
        }
    }

    /// The plan `command` prints for the instance `setup` is for, its digest
    /// over everything in it. It has the facts of farcast's own vectors
    /// (farsight/cli/internal/cli/testdata/plan), in their order. One that is
    /// blocked holds no fact, as none of farcast's does.
    public static func plan(
        _ command: PlanCommand, for setup: SetupDocument, extent: Extent = Extent(), blocks: [InstallFailure] = []
    ) -> PlanDocument {
        let cluster = "farcast-\(setup.name)"
        let registry = "\(setup.region)-docker.pkg.dev/\(setup.project)/\(cluster)"
        var blocks = blocks
        // As farcast refuses it: nobody agreed to lose what is stored.
        if command == .release(deletesData: false), extent.hasStorage, extent.stored == .holdsData {
            blocks.append(InstallFailure(kind: .bucketHoldsData, message: "The storage of \(setup.name) holds data, and a release would delete it for good."))
        }
        let facts: [PlanFact] = switch command {
        case _ where !blocks.isEmpty: []
        case .install: install(setup, extent, cluster, registry)
        case .abandon: abandon(setup, extent)
        case .release(let deletesData): release(setup, extent, cluster, registry, deletesData: deletesData)
        }
        var plan = PlanDocument(
            command: command, instance: setup.name, digest: "", project: setup.project, region: setup.region, cluster: cluster,
            facts: facts, blocks: blocks
        )
        plan.digest = digest(plan)
        return plan
    }

    /// The one plan an install is agreed to by: the cluster, and every part
    /// of FarCast it does not have yet, in the run's order and each fact
    /// once, as farcast's vectors of it have them. A notice of farcast's
    /// that names a flag or a command to type is said here in words for a
    /// window.
    private static func install(_ setup: SetupDocument, _ extent: Extent, _ cluster: String, _ recorded: String) -> [PlanFact] {
        let isMade = extent.cluster == .running
        let up = Set((isMade ? ["cluster"] : []) + (extent.isConnected ? ["carrier", "fatline"] : [])
            + (extent.hasKernel ? ["technocore"] : []) + (extent.hasStorage ? ["keyholder"] : []))
        // Until the registry and the bucket are there, farcast names the
        // first by its region and the instance, and the second by a stand-in.
        let registry = extent.hasRegistry ? recorded : "\(setup.region)/\(setup.name)"
        let bucket = "farcast-placeholder:bucket:\(setup.name)"

        var facts: [PlanFact] = [cost(setup, floor.lines.filter { !up.contains($0.name) }.map { line in
            CostFact.Standing(
                what: standing[line.name] ?? line.name, monthCents: line.monthCents, maxMonthCents: mostCents[line.name], name: line.name
            )
        })]
        func add(_ more: [PlanFact]) {
            for fact in more where !facts.contains(fact) { facts.append(fact) }
        }
        if !isMade {
            add([
                .setup(blockSHA256: setup.blockSHA256, origin: setup.origin),
                .cloud(service: "container", action: extent.cluster == .asAsked ? "adopt_cluster" : "create_cluster", target: cluster),
            ] + ensured(registry) + [.region(id: setup.region, inCatalogue: catalogue.region(setup.region) != nil)])
        }
        if !extent.isConnected { add(tunnel(registry)) }
        if !extent.mayRead { add(reading(setup, registry)) }
        if !extent.hasKernel { add(kernel(setup, registry)) }
        if !extent.hasStorage {
            // The reader's read of the bucket comes once it is there, and the
            // opening last of all. The keyring is new, so it holds no
            // application's keys.
            add(storage(setup, registry, bucket) + [
                readerGrant(setup, "bucket", "gs://\(bucket)", ["roles/storage.objectViewer", "roles/storage.legacyBucketReader"]),
                .cloud(service: "storage", action: "set_reader_bucket_grant", target: "gs://\(bucket)"),
                .unseal(component: "datasphered", replicas: 2, applications: []),
            ])
        }
        add([.identityRoute(.certificate)])
        add(notices(setup, extent, cluster).map(PlanFact.notice))
        return facts
    }

    /// farcast's words for each line of its floor.
    private static let standing = [
        "cluster": "the cluster itself (modelled, not measured)", "carrier": "the public mTLS load balancer",
        "fatline": "FatLine and its Shrike monitor", "keyholder": "the keyholder", "technocore": "the kernel",
    ]

    /// farcast's figure for the most that a line can cost, for the three that
    /// run in the cluster: what they are billed where it gives no burst.
    private static let mostCents = ["fatline": 1982, "keyholder": 1982, "technocore": 991]

    /// What the plan says beside what it does, the bill last.
    private static func notices(_ setup: SetupDocument, _ extent: Extent, _ cluster: String) -> [String] {
        let isMade = extent.cluster == .running
        var said: [String] = []
        if extent.cluster == .asAsked {
            said.append("This instance's create did not finish: it is recorded as provisioning, so Google may still be making its cluster. The cluster may be there already, and bill. If another farcast on this machine is still waiting for it, let that one finish.")
        }
        if !isMade {
            said.append("The cluster's nodes run as this instance's own node account, and the cluster is asked to send the provider its system logs only.")
        }
        if extent.cluster == .asAsked {
            said.append("A cluster named \(cluster) runs in region \(setup.region) as this install asks for one, most likely the one an earlier run of it asked for: it is taken, and none is made.")
        }
        if !extent.isConnected || !extent.hasKernel || !extent.hasStorage {
            if !extent.hasRegistry {
                said.append("The instance has no image registry yet. Until one is made, this plan names its images by the registry's region and the instance's name.")
            } else if !extent.mayRead {
                said.append("The instance's reader may not read its image registry yet, so this plan looked nothing up there. The run looks before it sends anything, and stops if an image it keeps is gone.")
            }
        }
        if !extent.hasStorage {
            said.append("The bucket keeps no deleted objects, by design: a delete there is immediate and final.")
            said.append("The master storage keys are made on this Mac, and stay there. Without them, or a copy of them, nobody can read again what is stored.")
            said.append("Opening the storage: the working keys go from this Mac, over the instance's own tunnel, into the memory of DataSphere's key holder in the cluster, and are written nowhere there. The provider runs the machines that memory is in. The master keys, which the working keys are made from, stay on this Mac.")
            said.append(isMade
                ? "No application has working keys yet, so none is sent now: the key holder is opened empty, and an application's keys go to it when you run that application. One that runs already must be run once more before it can use the storage."
                : "A new FarCast has no application yet, so no working key is sent now: the key holder is opened empty, and an application's keys go to it when you first run that application.")
            said.append("A copy of the key holder that restarts is locked again, until you open it from this Mac.")
        }
        let late = (isMade ? [] : ["the cluster's endpoint"]) + (extent.isConnected ? [] : ["the load balancer's address"])
            + (extent.hasStorage ? [] : ["the bucket's name", "the ID of the keyholder's ServiceAccount"])
        if !late.isEmpty {
            said.append("Not known yet: \(late.joined(separator: ", ")). The provider gives them, or farcast draws them, while the run is under way. farcast uses only what this run has made or this plan names, and stops otherwise.")
        }
        if !extent.hasStorage {
            // The one grant whose member would show it is DataSphere's.
            said.append("The project's number is left out of this plan. The run uses the one that this Mac keeps for the instance.")
        }
        let bill = switch extent.cluster {
        // A plan that a failed cluster blocks holds no facts.
        case .absent, .failed, .neverAsked: "Billing starts when the cluster is created and runs until the instance is released."
        case .asAsked: "The cluster that is there bills already, or does as soon as it runs, until the instance is released."
        case .running: "This instance bills already, and does until it is released."
        }
        return said + ["No figure here counts what depends on use: the images in the registry, what the bucket stores, and traffic.", bill]
    }

    private static func tunnel(_ registry: String) -> [PlanFact] {
        [image("fatline", registry), image("shrike", registry), .mint("instance_ca"), .mint("fatline_leaf"), .mint("operator_leaf")]
            + ensured(registry)
            + [
                pushed("fatline", registry), pushed("shrike", registry), namespace,
                system("Secret", "fatline-mtls"), system("Deployment", "fatline"), system("PodDisruptionBudget", "fatline"),
                system("Service", "fatline-egress"), system("Service", "fatline"),
            ]
    }

    private static func reading(_ setup: SetupDocument, _ registry: String) -> [PlanFact] {
        [
            .readerMayRead([
                "deployments", "statefulsets", "pods", "pods/log", "jobs",
                "configmap/technocore-namespaces", "configmap/technocore-ledger", "configmap/technocore-profiles",
                "configmap/fatline-egress-policy", "configmap/datasphered-pin",
                "configmap/farcast-routes", "configmap/farcast-certificates",
                "serviceaccount/datasphered", "serviceaccount/farcast-builder",
            ]),
            .write(kind: "ClusterRole", namespace: "", name: "farcast-reader-namespaces"),
            .write(kind: "ClusterRoleBinding", namespace: "", name: "farcast-reader-namespaces"),
            .write(kind: "ClusterRole", namespace: "", name: "farcast-reader"),
            system("Role", "farcast-reader-serviceaccounts"),
            system("RoleBinding", "farcast-reader-serviceaccounts"),
            readerBinding,
            readerGrant(setup, "repository", registry, ["roles/artifactregistry.reader"]),
            .cloud(service: "artifactregistry", action: "set_reader_repository_grant", target: registry),
        ]
    }

    private static func kernel(_ setup: SetupDocument, _ registry: String) -> [PlanFact] {
        [
            image("technocore", registry),
            .kernelSettings(KernelSettingsFact(
                namespaces: [Instance.systemNamespace], reader: reader(setup), readerBindingsCreated: [Instance.systemNamespace]
            )),
        ] + ensured(registry) + [
            pushed("technocore", registry),
            // Made empty where they are missing, before anything is applied.
            system("ConfigMap", "farcast-routes", .createIfMissing),
            system("ConfigMap", "technocore-confirmed", .createIfMissing),
            namespace,
            system("ServiceAccount", "farcast-builder"),
            system("ServiceAccount", "technocore"),
            .write(kind: "ClusterRole", namespace: "", name: "technocore"),
            system("RoleBinding", "technocore"),
            system("Role", "technocore-ledger"),
            system("RoleBinding", "technocore-ledger"),
            system("Deployment", "technocore"),
            readerBinding,
            system("ConfigMap", "technocore-namespaces"),
        ]
    }

    private static func storage(_ setup: SetupDocument, _ registry: String, _ bucket: String) -> [PlanFact] {
        [image("datasphered", registry)] + ensured(registry) + [
            pushed("datasphered", registry),
            .cloud(service: "storage", action: "create_bucket", target: bucket),
            .mint("keyholder_leaf"),
            .mint("keyring"),
            namespace,
            system("ServiceAccount", "datasphered"),
            keyHolderGrant(setup, "gs://\(bucket)"),
            .cloud(service: "storage", action: "set_bucket_grant", target: "gs://\(bucket)"),
            // A new keyring asks for nothing older than itself.
            .pin(PinFact()),
            system("ConfigMap", "datasphered-pin", .create),
            system("Secret", "datasphered-mtls"),
            system("NetworkPolicy", "datasphered"),
            system("StatefulSet", "datasphered"),
            system("PodDisruptionBudget", "datasphered"),
            system("Service", "datasphered"),
            system("Service", "datasphered-status"),
            system("Service", "datasphered-unseal"),
        ]
    }

    /// The abandon of a pending install whose `pending.yaml` is gone, and
    /// with it every ID a teardown needs, and all that the plan would be
    /// about but its name.
    static func abandonWithoutIDs(_ name: String) -> PlanDocument {
        var plan = PlanDocument(
            command: .abandon, instance: name, digest: "", project: "", region: "", cluster: "",
            facts: [
                .teardown(.idsGone(reason: "The pending install's IDs are gone from this Mac, so no teardown can be written.")),
                .erases([.readerKeys, .writerKeys, .pendingInstall]),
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
            .teardown(
                extent.wasShown ? teardown(setup) : .neverShown(reason: "The setup was never shown, so nothing of it is in Google."),
                origin: setup.origin
            ),
            .erases([.readerKeys, .writerKeys, .pendingInstall]),
        ]
    }

    /// What a release deletes, finds and erases, in farcast's order. It names
    /// the image registry whether one is recorded or not, as farcast does,
    /// which tries it all the same.
    private static func release(
        _ setup: SetupDocument, _ extent: Extent, _ cluster: String, _ registry: String, deletesData: Bool
    ) -> [PlanFact] {
        if extent.cluster == .neverAsked {
            // Nothing is deleted, and nothing of Google's is asked.
            return [
                .erases([.readerKeys, .writerKeys, .instanceRecord]),
                .teardown(.hashOnly(sha256: teardownBlock(setup).sha256), origin: setup.origin),
                .notice("This instance's install stopped before it asked for a cluster, so nothing is deleted at Google. A cluster named \(cluster), if one is there, is not this instance's and stays."),
                .notice("What the setup made stays in Google, and still lets this Mac in, until you paste the teardown and it ends complete."),
            ]
        }
        let stored: StoredData = extent.hasStorage ? extent.stored : .noBucket
        let isThere = stored != .noBucket && stored != .gone
        let bucket = extent.hasStorage ? "\(cluster)-example" : ""
        return [
            .cloud(service: "container", action: "delete_cluster", target: cluster),
            .cloud(service: "artifactregistry", action: "delete_repository", target: registry),
        ] + (isThere ? [.cloud(service: "storage", action: "delete_bucket", target: "gs://\(bucket)")] : []) + [
            .storedData(bucket: bucket, stored),
            .keepers(here: .none, elsewhere: []),
            .erases(
                [.readerKeys, .writerKeys] + (extent.hasStorage ? [.storageKeys] : []) + (extent.isConnected ? [.tunnelKeys] : []) + [.instanceRecord]
            ),
            // Its text comes with the release's result: pasted before the
            // deletes, it takes away the account that makes them.
            .teardown(.hashOnly(sha256: teardownBlock(setup).sha256), origin: setup.origin),
            .identityRoute(.certificate),
            .notice("The cluster bills until Google says that it is gone. FarCast waits for that, up to 15 minutes, and Google goes on deleting it if FarCast stops waiting."),
            .notice("What the setup made stays in Google, and still lets this Mac in, until you paste the teardown and it ends complete."
                + (setup.origin == .setup ? " The project the setup made stays even then." : "")),
            .notice("Google keeps what it logged and measured about this instance, and nothing here can remove it: changes to the cluster for 400 days, its system logs for 30 days by default, and its measurements for 24 months."),
        ]
    }

    private static func cost(_ setup: SetupDocument, _ standing: [CostFact.Standing]) -> PlanFact {
        .cost(CostFact(
            limitCents: setup.costLimitCents, standing: standing, standingCents: standing.reduce(0) { $0 + $1.monthCents },
            standingMaxCents: standing.contains { $0.maxMonthCents != nil } ? standing.reduce(0) { $0 + ($1.maxMonthCents ?? $1.monthCents) } : nil,
            floorCents: floor.totalCents, belowFloor: setup.costLimitCents < floor.totalCents, pricing: pricing
        ))
    }

    // MARK: - Who is given what

    /// The instance's reader, as Google names it.
    private static func reader(_ setup: SetupDocument) -> String {
        "\(setup.expect.readerAccount)\u{40}\(setup.project).iam.gserviceaccount.com"
    }

    private static func readerGrant(_ setup: SetupDocument, _ resource: String, _ target: String, _ roles: [String]) -> PlanFact {
        .readerGrant(ReaderGrantFact(resource: resource, target: target, member: "serviceAccount:\(reader(setup))", roles: roles))
    }

    /// The key holder's right to the bucket, on the ID the cluster will give
    /// its account. Until there is one a stand-in holds its place, and the
    /// project's number is never shown.
    private static func keyHolderGrant(_ setup: SetupDocument, _ bucket: String) -> PlanFact {
        let account = "\(Instance.systemNamespace)/datasphered"
        let pool = "principal://iam.googleapis.com/projects/farcast-placeholder:project_number/locations/global/workloadIdentityPools/\(setup.project).svc.id.goog"
        return .grant(GrantFact(
            name: "bucket", target: bucket, serviceAccount: account,
            principal: "\(pool)/kubernetes.serviceaccount.uid/farcast-placeholder:sa-uid:\(account)",
            roles: ["roles/storage.objectAdmin", "roles/storage.legacyBucketReader"], state: .missing,
            sharedPrincipal: "\(pool)/subject/ns/\(Instance.systemNamespace)/sa/datasphered", shared: .missing, applies: true
        ))
    }

    /// Every part that sends an image makes sure of the registry first, one
    /// that is there already included.
    private static func ensured(_ registry: String) -> [PlanFact] {
        [
            .cloud(service: "artifactregistry", action: "create_repository", target: registry),
            .cloud(service: "artifactregistry", action: "set_pull_grant", target: registry),
        ]
    }

    /// Named by its digest, which is made up here.
    private static func imageName(_ component: String, _ registry: String) -> String {
        "\(registry)/system/\(component)\u{40}sha256:\(sha256("An illustration of the image of \(component), from a prototype."))"
    }

    private static func image(_ component: String, _ registry: String) -> PlanFact {
        .image(ImageFact(component: component, action: .push, target: imageName(component, registry)))
    }

    private static func pushed(_ component: String, _ registry: String) -> PlanFact {
        .cloud(service: "artifactregistry", action: "push_image", target: imageName(component, registry))
    }

    private static let namespace = PlanFact.write(kind: "Namespace", namespace: "", name: Instance.systemNamespace)

    /// What lets the reader see FarCast's own namespace. TechnoCore's part
    /// writes it again.
    private static let readerBinding = system("RoleBinding", "farcast-reader")

    private static func system(_ kind: String, _ name: String, _ method: WriteMethod = .apply) -> PlanFact {
        .write(kind: kind, namespace: Instance.systemNamespace, name: name, method: method)
    }
}
