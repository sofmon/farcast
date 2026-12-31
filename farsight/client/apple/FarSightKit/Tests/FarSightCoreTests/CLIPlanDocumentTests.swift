import Foundation
import Testing
@testable import FarSightCore

/// The plans of `farcast install`, `install --abandon` and `release`, against
/// the vectors Go writes of them; what is refused of one, since a yes covers
/// all that it states; and the answer to a key copy.
@Suite("The CLI's plans")
struct CLIPlanDocumentTests {
    static let keep = PlanCommand.release(deletesData: false), destroy = PlanCommand.release(deletesData: true)

    /// How many facts each vector of a plan the wizard asks for states.
    static let stated: [String: (command: PlanCommand, facts: Int)] = [
        "install": (.install, 74), "install_new_project": (.install, 74), "install_handoff_stopped": (.install, 74),
        "install_cluster_running": (.install, 75), "install_create_error": (.install, 75), "install_create_provisioning": (.install, 76),
        "install_whole_no_address": (.install, 69), "install_whole_no_fatline": (.install, 67), "install_whole_no_reader": (.install, 58),
        "install_whole_reader_repository": (.install, 52), "install_whole_no_kernel": (.install, 50), "install_whole_no_bucket": (.install, 35),
        "install_whole_no_keyholder": (.install, 30), "install_whole_reader_bucket": (.install, 6),
        "install_abandon": (.abandon, 2), "install_abandon_google_made_key": (.abandon, 2), "install_abandon_ids_gone": (.abandon, 2),
        "install_abandon_never_shown": (.abandon, 2), "install_abandon_new_project": (.abandon, 3),
        "release": (keep, 11), "release_not_counted": (keep, 11), "release_no_bucket": (keep, 12),
        "release_finish": (keep, 3), "release_handoff_stopped": (keep, 6), "release_delete_data": (destroy, 11),
    ]

    /// The blocked ones, and why each is.
    static let blocked: [String: (command: PlanCommand, kind: InstallFailure.Kind)] = [
        "install_whole_blocked_form": (.install, .versionSkew), "install_whole_blocked_no_reader_keys": (.install, .credentialMissing),
        "install_whole_blocked_no_writer_keys": (.install, .credentialMissing), "install_whole_blocked_reader_first": (.install, .installState),
        "install_whole_blocked_routes": (.install, .installState), "release_blocked": (keep, .bucketHoldsData),
    ]

    /// The plans of commands the app does not run.
    static let others = [
        "build", "connect_first", "connect_first_unread", "connect_first_unregistered", "git_credential_rm", "git_credential_set",
        "kernel_confirm", "kernel_confirm_public", "kernel_deploy", "kernel_deploy_limit", "kernel_deploy_limit_differs", "kernel_meter",
        "reader_grant", "redeploy", "run_deploy", "run_deploy_public", "run_fetch", "storage_deploy", "storage_deploy_grant",
        "storage_key_pin", "storage_key_rotate",
    ]

    static func plan(_ name: String, of command: PlanCommand, for instance: String = "atlas") throws -> PlanDocument {
        try CLIDocuments.plan(Vectors.data("plan/\(name).json"), of: command, for: instance).document
    }

    /// The vector `name` with `from` replaced, read as the plan it was.
    static func edited(_ name: String, _ from: String, _ to: String) throws -> PlanDocument {
        let command = try #require(stated[name]?.command ?? blocked[name]?.command, "\(name) is no plan of the wizard's")
        return try CLIDocuments.plan(Vectors.data("plan/\(name).json", replacing: from, with: to), of: command, for: "atlas").document
    }

    /// The same with one more fact before the others.
    static func stating(_ fact: String, in name: String = "install") throws -> PlanDocument {
        try edited(name, #""facts":["#, #""facts":[\#(fact),"#)
    }

    /// Why an edited vector is refused; nil where it is read.
    static func refusal(_ name: String, _ from: String, _ to: String) -> ReadFailure? {
        failure { _ = try edited(name, from, to) }
    }

    // MARK: - The vectors

    @Test("every vector of a plan is one the wizard asks for, another command's, or the one refusal")
    func everyVector() throws {
        // A new one in Go fails here until it gains an expectation.
        let known = Array(Self.stated.keys) + Array(Self.blocked.keys) + Self.others + ["error_plan_changed"]
        #expect(try Vectors.names("plan") == known.map { "\($0).json" }.sorted())
    }

    @Test("each plan is read as its command's, with every fact it states, its digest and the farcast that wrote it")
    func stated() throws {
        for (name, expected) in Self.stated {
            let data = try Vectors.data("plan/\(name).json")
            let read = try CLIDocuments.plan(data, of: expected.command, for: "atlas"), plan = read.document
            #expect(read.stamp == CLIStamp(version: "v0.0.0-vector", commit: "0e54eb1"), "\(name)")
            #expect(plan.command == expected.command && plan.instance == "atlas" && plan.isConfirmable, "\(name)")
            #expect(plan.facts.count == expected.facts, "\(name) states \(plan.facts.count)")
            #expect(String(decoding: data, as: UTF8.self).contains("\"digest\":\"\(plan.digest)\""), "\(name)")
            // Of a pending install whose own file is gone, nobody knows where it is.
            let where_ = [plan.project, plan.region, plan.cluster]
            #expect(where_.allSatisfy(\.isEmpty) == (name == "install_abandon_ids_gone") && Set(where_.map(\.isEmpty)).count == 1, "\(name)")
        }
        #expect(try Self.plan("install_new_project", of: .install).project == "t4k9w2m7q1x8b5n3")
        let release = try Self.plan("release", of: Self.keep)
        #expect(release.project == "proj-atlas" && release.region == "europe-west4" && release.cluster == "farcast-atlas")
    }

    @Test("a blocked plan is read as one: why, by its kind and in farcast's words, and nothing it would do")
    func blocked() throws {
        for (name, expected) in Self.blocked {
            let plan = try Self.plan(name, of: expected.command)
            #expect(plan.blocks.map(\.kind) == [expected.kind] && plan.facts.isEmpty && !plan.isConfirmable, "\(name)")
            #expect(plan.blocks.allSatisfy { !$0.message.isEmpty } && plan.project == "proj-atlas", "\(name)")
        }
        // Every reason is kept, and one this build has no rule for blocks as well.
        let two = try Self.edited("release_blocked", #""blocked":["#, #""blocked":[{"kind":"a_new_one","message":"why"},"#)
        #expect(two.blocks.map(\.kind) == [.internal, .bucketHoldsData] && two.blocks.first?.message == "why" && !two.isConfirmable)
    }

    @Test("a plan answers only the command, the options and the instance it was asked of")
    func asked() throws {
        let mine = Self.stated.mapValues(\.command).merging(Self.blocked.mapValues(\.command)) { command, _ in command }
        for (name, command) in mine {
            for other in PlanCommand.allCases where other != command {
                #expect(failure { _ = try Self.plan(name, of: other) }?.kind == .internal, "\(name) as \(other)")
            }
            #expect(failure { _ = try Self.plan(name, of: command, for: "beacon") }
                == ReadFailure(kind: .internal, message: "asked for beacon; farcast answered about atlas"), "\(name)")
        }
        let another = "farcast's plan is of another command, or of this one with other options, so it does not answer what was asked"
        for name in Self.others {
            for command in PlanCommand.allCases {
                #expect(failure { _ = try Self.plan(name, of: command) } == ReadFailure(kind: .internal, message: another), "\(name) as \(command)")
            }
        }
        for (name, from, to) in [
            ("release", #""options":[{"flag":"delete-data","value":"false"}]"#, #""options":[]"#),
            ("release", #""options":[{"flag":"delete-data","value":"false"}]"#, #""options":null"#),
            ("release", #""options":[{"#, #""options":[{"flag":"a-new-one","value":""},{"#),
            ("release", #""stage":"""#, #""stage":"deploy""#),
            ("release", #""command":"release""#, #""command":"kernel deploy""#),
        ] {
            #expect(Self.refusal(name, from, to) == ReadFailure(kind: .internal, message: another), "\(to)")
        }
    }

    @Test("a plan that is no longer the one confirmed comes as its refusal, and never as a plan")
    func planChanged() throws {
        let data = try Vectors.data("plan/error_plan_changed.json")
        for command in PlanCommand.allCases {
            let refused = failure { _ = try CLIDocuments.plan(data, of: command, for: "atlas") }
            #expect(refused == CLIDocuments.failure(data) && refused?.kind == .planChanged)
        }
        #expect(CLIDocuments.installFailure(data)?.kind == .planChanged)
    }

    // MARK: - What they state

    @Test("an install: what it costs, by its lines and in all, and at most")
    func cost() throws {
        let plan = try Self.plan("install", of: .install)
        #expect(plan.cost == CostFact(
            limitCents: 10_000,
            standing: [
                .init(what: "the cluster itself (modelled, not measured)", monthCents: 3700, name: "cluster"),
                .init(what: "the public mTLS load balancer", monthCents: 1825, name: "carrier"),
                .init(what: "FatLine and its Shrike monitor", monthCents: 1109, maxMonthCents: 1982, name: "fatline"),
                .init(what: "the keyholder", monthCents: 739, maxMonthCents: 1982, name: "keyholder"),
                .init(what: "the kernel", monthCents: 369, maxMonthCents: 991, name: "technocore"),
            ],
            standingCents: 7742, standingMaxCents: 10_480, floorCents: 7742, belowFloor: false, pricing: PricingBasis(region: "us-central1", asOf: "2026-06")
        ))
        // The rest of one that is up already, and one that adds nothing.
        let rest = try #require(try Self.plan("install_whole_no_kernel", of: .install).cost)
        #expect(rest.standing.map(\.name) == ["keyholder", "technocore"] && rest.standingCents == 1109 && rest.standingMaxCents == 2973)
        let nothing = try #require(try Self.plan("install_whole_reader_bucket", of: .install).cost)
        #expect(nothing.standing.isEmpty && nothing.standingCents == 0 && nothing.standingMaxCents == nil && nothing.floorCents == 7742)
        // No vector is under the floor.
        #expect(try Self.edited("install", #""below_floor":false"#, #""below_floor":true"#).cost?.belowFloor == true)
        // A line that farcast's floor has no name for has none.
        #expect(try Self.edited("install", #""name":"carrier""#, #""name":"""#).cost?.standing.map(\.name) == ["cluster", nil, "fatline", "keyholder", "technocore"])
    }

    @Test("an install: the setup, the region, the images, what it makes and writes, and who gets what")
    func install() throws {
        let plan = try Self.plan("install", of: .install), registry = "us-central1/atlas", bucket = "gs://farcast-placeholder:bucket:atlas"
        #expect(plan.facts[1] == .setup(blockSHA256: "5d21fde0167901ea1ed08fcd5d90181219b3788d5262d3b2e2f05dc9ce8daa1c", origin: .given))
        #expect(plan.facts[2] == .cloud(service: "container", action: "create_cluster", target: "farcast-atlas"))
        for fact in [
            PlanFact.region(id: "us-central1", inCatalogue: true), .mint("instance_ca"), .mint("keyring"),
            .write(kind: "Namespace", namespace: "", name: "farcast-system"), .write(kind: "Deployment", namespace: "farcast-system", name: "fatline"),
            .write(kind: "ConfigMap", namespace: "farcast-system", name: "farcast-routes", method: .createIfMissing),
            .write(kind: "ConfigMap", namespace: "farcast-system", name: "datasphered-pin", method: .create),
            .readerMayRead([
                "deployments", "statefulsets", "pods", "pods/log", "jobs",
                "configmap/technocore-namespaces", "configmap/technocore-ledger", "configmap/technocore-profiles",
                "configmap/fatline-egress-policy", "configmap/datasphered-pin", "configmap/farcast-routes", "configmap/farcast-certificates",
                "serviceaccount/datasphered", "serviceaccount/farcast-builder",
            ]),
            .pin(PinFact()), .unseal(component: "datasphered", replicas: 2, applications: []), .identityRoute(.certificate),
        ] {
            #expect(plan.facts.contains(fact), "\(fact)")
        }
        let images = plan.facts.compactMap { if case .image(let image) = $0 { image } else { nil } }
        #expect(images.map(\.component) == ["fatline", "shrike", "technocore", "datasphered"])
        #expect(images.allSatisfy { $0.action == .push && !$0.replacesOtherVersion && $0.target.hasPrefix("\(registry)/system/\($0.component)\u{40}sha256:") })

        let reader = "serviceAccount:avi42umwhgqo0npmarniq25y0ggx68\u{40}proj-atlas.iam.gserviceaccount.com"
        #expect(plan.facts.compactMap { if case .readerGrant(let grant) = $0 { grant } else { nil } } == [
            ReaderGrantFact(resource: "repository", target: registry, member: reader, roles: ["roles/artifactregistry.reader"]),
            ReaderGrantFact(resource: "bucket", target: bucket, member: reader, roles: ["roles/storage.objectViewer", "roles/storage.legacyBucketReader"]),
        ])
        let pool = "principal://iam.googleapis.com/projects/farcast-placeholder:project_number/locations/global/workloadIdentityPools/proj-atlas.svc.id.goog"
        #expect(plan.facts.contains(.grant(GrantFact(
            name: "bucket", target: bucket, serviceAccount: "farcast-system/datasphered",
            principal: "\(pool)/kubernetes.serviceaccount.uid/farcast-placeholder:sa-uid:farcast-system/datasphered",
            roles: ["roles/storage.objectAdmin", "roles/storage.legacyBucketReader"], state: .missing,
            sharedPrincipal: "\(pool)/subject/ns/farcast-system/sa/datasphered", shared: .missing, applies: true
        ))))
        #expect(plan.facts.contains(.kernelSettings(KernelSettingsFact(
            namespaces: ["farcast-system"], reader: String(reader.dropFirst("serviceAccount:".count)), readerBindingsCreated: ["farcast-system"]
        ))))
        guard case .notice(let last)? = plan.facts.last else { return #expect(Bool(false), "the last fact is no notice") }
        #expect(last.hasPrefix("Billing starts when the cluster is created"))
    }

    @Test("an install that goes on: a cluster it takes, a keyholder that is started again, and whose keys go to it")
    func goingOn() throws {
        let running = try Self.plan("install_cluster_running", of: .install)
        #expect(running.facts.contains(.cloud(service: "container", action: "adopt_cluster", target: "farcast-atlas")))
        #expect(try Self.plan("install_new_project", of: .install).facts.contains { if case .setup(_, .setup) = $0 { true } else { false } })
        let stopped = try Self.plan("install_whole_no_keyholder", of: .install)
        #expect(stopped.facts.contains(.restart(
            component: "datasphered", because: "new mTLS material: the pod template's farcast.sofmon.com/mtls-hash changes"
        )))
        #expect(stopped.facts.contains(.unseal(component: "datasphered", replicas: 2, applications: ["shop/web"])))
        #expect(stopped.facts.contains(.pin(PinFact(require: ["a7a7000000000004"]))))
        #expect(stopped.facts.contains { if case .grant(let grant) = $0 { grant.state == .unknown && grant.shared == .unknown } else { false } })
    }

    @Test("a release: what it deletes, finds and erases, and what nobody can read again after it")
    func release() throws {
        let kept = try Self.plan("release", of: Self.keep)
        #expect(kept.storedData == .empty && kept.losses == [.applicationsFiles, .images] && kept.deletesAtTheProvider)
        #expect(kept.facts.contains(.cloud(service: "storage", action: "delete_bucket", target: "gs://farcast-atlas-5f3a9c21")))
        #expect(kept.facts.contains(.storedData(bucket: "farcast-atlas-5f3a9c21", .empty)))
        #expect(kept.facts.contains(.keepers(here: .none, elsewhere: [KeeperDevice(device: "phone")])))
        #expect(kept.erased == [.readerKeys, .writerKeys, .instanceRecord])
        // By its hash alone, and by whom the project was made.
        #expect(kept.facts.contains(.teardown(.hashOnly(sha256: "70c373f132ff8fa29472c06cc4dd86af105bfaa618f5bf6870cf356594884fdc"), origin: .setup)))

        // The two that would lose what is stored say so, and neither says "nothing".
        let destroyed = try Self.plan("release_delete_data", of: Self.destroy)
        #expect(destroyed.storedData == .holdsData && destroyed.losses == [.applicationsFiles, .images, .storage])
        #expect(destroyed.erased == [.readerKeys, .writerKeys, .storageKeys, .instanceRecord])
        // One that keeps the data stops where it finds some: what nobody
        // counted is lost only to the release that deletes it.
        let uncounted = try Self.plan("release_not_counted", of: Self.keep)
        #expect(uncounted.storedData == .notCounted(.readerFailed) && uncounted.losses == [.applicationsFiles, .images])
        let either = try Self.edited("release_delete_data", #""state":"holds_data","reason":"""#, #""state":"not_counted","reason":"reader_failed""#)
        #expect(either.losses == [.applicationsFiles, .images, .storageNotCounted])

        let bare = try Self.plan("release_no_bucket", of: Self.keep)
        #expect(bare.storedData == .noBucket && bare.losses == [.applicationsFiles, .images, .storageNotFound])
        #expect(bare.erased == [.googleMadeKey, .uploadedReaderKey, .storageKeys, .instanceRecord])
        #expect(bare.facts.contains(.teardown(.notRecorded, origin: .given)) && bare.facts.contains(.identityRoute(.googleMadeKey)))
    }

    @Test("a release with nothing left in the cloud is a plan like any other, and loses nothing")
    func releaseOfNothingThere() throws {
        for name in ["release_finish", "release_handoff_stopped"] {
            let plan = try Self.plan(name, of: Self.keep)
            #expect(!plan.deletesAtTheProvider && plan.losses.isEmpty && plan.storedData == nil && plan.isConfirmable, "\(name)")
            #expect(plan.erased.last == .instanceRecord, "\(name)")
            guard case .hashOnly? = plan.teardown else { Issue.record("\(name) names no teardown"); continue }
        }
    }

    @Test("an abandon: the teardown whole, or why there is none, and what is erased")
    func abandon() throws {
        let whole = try Self.plan("install_abandon", of: .abandon)
        guard case .teardown(.block(let text, let sha256), false, .given)? = whole.facts.first else { return #expect(Bool(false), "no teardown") }
        #expect(text.hasPrefix("sh -s <<'END_OF_STEP'\n") && text.hasSuffix("\nEND_OF_STEP\n"))
        #expect(sha256 == "c12da8ffe90421f48f91197d6d81f8463e12d35c70d5c0cc2ed2168d98196a5c")
        #expect(whole.erased == [.readerKeys, .writerKeys, .pendingInstall] && !whole.mayLeaveThePool)
        #expect(try Self.plan("install_abandon_google_made_key", of: .abandon).erased == [.googleMadeKey, .pendingInstall])
        #expect(try Self.plan("install_abandon_new_project", of: .abandon).facts.contains { if case .teardown(.block, false, .setup) = $0 { true } else { false } })
        // The plan and the result say the same of an abandon with no block.
        #expect(try Self.plan("install_abandon_never_shown", of: .abandon).facts
            == [.teardown(.neverShown(reason: CLIDocuments.neverShownReason), origin: .given), .erases([.pendingInstall])])
        #expect(try Self.plan("install_abandon_ids_gone", of: .abandon).facts
            == [.teardown(.idsGone(reason: CLIDocuments.idsGoneReason)), .erases([.readerKeys, .writerKeys, .pendingInstall])])
        #expect(try Self.edited("install_abandon", #""partial":false"#, #""partial":true"#).mayLeaveThePool)
    }

    // MARK: - States no vector has

    /// From Go's constants in farsight/cli/internal/plan (facts.go,
    /// releasefacts.go).
    @Test("each closed set is Go's, word for word")
    func words() throws {
        #expect(Set(ImageFact.Action.allCases.map(\.rawValue)) == [
            "named", "recorded", "build_source", "keep_operator", "keep_development", "reuse", "push", "push_over_foreign", "build_development",
        ])
        #expect(Set(EraseItem.allCases.map(\.rawValue)) == [
            "reader_keys", "writer_keys", "google_made_key", "pending_install", "uploaded_reader_key", "storage_keys", "tunnel_keys",
            "account_keys", "keeper_bundle", "instance_record",
        ])
        #expect(Set(GrantFact.State.allCases.map(\.rawValue)) == ["present", "missing", "unknown"])
        #expect(Set(KeeperHere.allCases.map(\.rawValue)) == ["wipe", "keep", "untouched", "none"])
        #expect(Set(StoredData.Uncounted.allCases.map(\.rawValue)) == ["reader_not_granted", "reader_failed"])
        #expect(Set(CostLimitFact.Kernel.allCases.map(\.rawValue)) == ["read", "none", "unknown"])
        #expect(Set(CostLimitFact.Counted.allCases.map(\.rawValue)) == ["read", "nothing", "stale", "unread"])

        for action in ImageFact.Action.allCases {
            let plan = try Self.edited("install", #""component":"shrike","action":"push""#, #""component":"shrike","action":"\#(action.rawValue)""#)
            #expect(plan.facts.contains { if case .image(let image) = $0 { image.component == "shrike" && image.action == action } else { false } })
        }
        for item in EraseItem.allCases {
            #expect(try Self.edited("release", #""items":["reader_keys""#, #""items":["\#(item.rawValue)""#).erased.first == item)
        }
        for here in KeeperHere.allCases {
            let plan = try Self.edited("release", #""here":"none","elsewhere":[{"device":"phone","revoked":false}]"#, #""here":"\#(here.rawValue)","elsewhere":[{"device":"old","revoked":true}]"#)
            #expect(plan.facts.contains(.keepers(here: here, elsewhere: [KeeperDevice(device: "old", isRevoked: true)])))
        }
        for (state, reason, data) in [
            ("none", "", StoredData.noBucket), ("empty", "", .empty), ("holds_data", "", .holdsData), ("gone", "", .gone),
            ("not_counted", "reader_not_granted", .notCounted(.readerNotGranted)), ("not_counted", "reader_failed", .notCounted(.readerFailed)),
        ] {
            // Of the release that deletes the data, which alone may find some.
            #expect(try Self.edited("release_delete_data", #""state":"holds_data","reason":"""#, #""state":"\#(state)","reason":"\#(reason)""#).storedData == data)
        }
    }

    @Test("a limit that changes, an image in the place of another version's, a region farcast does not know, a pin that drops a key")
    func editedStates() throws {
        let limit = Self.limit
        #expect(try Self.stating(limit).facts.first == .costLimit(CostLimitFact(
            kernel: .read, oldAmount: "200.00", newAmount: "100.00", recordedAmount: "100.00", counted: .read, lookedAt: "t",
            level: "limit reached", appsLevel: "90%", closesPublic: true, publicStaysClosed: false, stopsApplications: true
        )))
        let closed = limit.replacing(#""closes_public":true,"public_stays_closed":false,"stops_applications":true"#, with: #""closes_public":false,"public_stays_closed":true,"stops_applications":false"#)
            .replacing(#""old_amount":"200.00""#, with: #""old_amount":"50.00""#).replacing(#""recorded_amount":"100.00""#, with: #""recorded_amount":"75.00""#)
        guard case .costLimit(let stays)? = try Self.stating(closed).facts.first else { return #expect(Bool(false), "no limit") }
        #expect(!stays.closesPublic && stays.publicStaysClosed && !stays.stopsApplications && stays.oldAmount == "50.00" && stays.recordedAmount == "75.00")
        for (from, to) in [
            (#""kernel":"read""#, #""kernel":"written""#), (#""counted":"read""#, #""counted":"guessed""#),
            (#""currency":"USD""#, #""currency":"EUR""#), (#""period":"monthly""#, #""period":"yearly""#),
        ] {
            #expect(failure { _ = try Self.stating(limit.replacing(from, with: to)) }?.kind == .internal, "\(to)")
        }

        #expect(try Self.edited("install", #""in_catalogue":true"#, #""in_catalogue":false"#).facts.contains(.region(id: "us-central1", inCatalogue: false)))
        let replaced = try Self.edited("install", #""replaces_other_version":false"#, #""replaces_other_version":true"#)
        #expect(replaced.facts.allSatisfy { if case .image(let image) = $0 { image.replacesOtherVersion } else { true } })
        let pin = try Self.edited("install", #""require":[],"retired":[],"lowering":[],"repairing":false"#, #""require":["a"],"retired":["b"],"lowering":["c"],"repairing":true"#)
        #expect(pin.facts.contains(.pin(PinFact(require: ["a"], retired: ["b"], lowering: ["c"], repairing: true))))
        let kernel = try Self.edited("install", #""adapt":false,"adapt_cooldown_s":0,"interval_s":0"#, #""adapt":true,"adapt_cooldown_s":60,"interval_s":30"#)
        #expect(kernel.facts.contains { if case .kernelSettings(let settings) = $0 { settings.adapts && settings.adaptCooldownSeconds == 60 && settings.intervalSeconds == 30 } else { false } })
        let given = try Self.edited("install", #""state":"missing""#, #""state":"present""#)
        #expect(given.facts.contains { if case .grant(let grant) = $0 { grant.state == .present && grant.shared == .missing } else { false } })
        #expect(try Self.edited("install", #""apply":true"#, #""apply":false"#).facts.contains { if case .grant(let grant) = $0 { !grant.applies } else { false } })
        // Go writes an empty list as null in places.
        let null = try Self.edited("install", #""applications":[]"#, #""applications":null"#)
        #expect(null.facts.contains(.unseal(component: "datasphered", replicas: 2, applications: [])))
    }

    // MARK: - What is refused

    @Test("a fact of a type this build does not know refuses the whole plan, and so does one that only another command states")
    func unknownFact() throws {
        for type in ["a_new_one", "", "Cost", "meter", "confirmation", "fetch", "run", "git_credential", "rotation"] {
            for name in ["install", "install_abandon", "release"] {
                #expect(failure { _ = try Self.stating(#"{"type":"\#(type)","what":"it"}"#, in: name) } == ReadFailure(
                    kind: .internal, message: "farcast's plan states something of the type '\(type)', which this FarCast does not know. Nobody can agree to it here"
                ), "\(name) \(type)")
            }
        }
        // One with no type, or without what its type has, is no fact at all.
        for fact in [#"{"what":"it"}"#, #"{"type":"mint"}"#, #""a notice""#, "null"] {
            #expect(failure { _ = try Self.stating(fact) }?.kind == .internal, "\(fact)")
        }
    }

    @Test("a word that what the operator agrees to rests on is refused where this build does not know it, and quoted", arguments: [
        ("install", #""action":"push","#, #""action":"NEW","#),
        ("install", #""action":"create_cluster""#, #""action":"NEW""#),
        ("install", #""service":"container""#, #""service":"NEW""#),
        ("install", #""project_origin":"given""#, #""project_origin":"NEW""#),
        ("install", #""writer":"certificate""#, #""writer":"NEW""#),
        ("install", #""state":"missing""#, #""state":"NEW""#),
        ("install", #""shared":"missing""#, #""shared":"NEW""#),
        ("install", #""method":"create_if_missing""#, #""method":"NEW""#),
        ("install", #""scope":"metered""#, #""scope":"NEW""#),
        ("release", #""action":"delete_bucket""#, #""action":"NEW""#),
        ("release", #""items":["reader_keys""#, #""items":["NEW""#),
        ("release", #""here":"none""#, #""here":"NEW""#),
        ("release", #""state":"empty""#, #""state":"NEW""#),
        ("release", #""project_origin":"setup""#, #""project_origin":"NEW""#),
        ("release_not_counted", #""reason":"reader_failed""#, #""reason":"NEW""#),
        ("release_no_bucket", #""none":"not_recorded""#, #""none":"NEW""#),
    ])
    func unknownWord(name: String, from: String, to: String) throws {
        let refused = try #require(Self.refusal(name, from, to))
        #expect(refused.kind == .internal && refused.message.contains("'NEW'") && refused.message.hasSuffix("which this FarCast does not know"), "\(refused.message)")
    }

    @Test("a write says how it writes, and one that takes an object away is never said as one that writes it")
    func writeMethods() throws {
        #expect(Set(WriteMethod.allCases.map(\.rawValue)) == ["apply", "create", "create_if_missing", "replace"])
        for method in WriteMethod.allCases {
            let plan = try Self.edited("install", #""method":"create_if_missing""#, #""method":"\#(method.rawValue)""#)
            #expect(plan.facts.contains(.write(kind: "ConfigMap", namespace: "farcast-system", name: "farcast-routes", method: method)), "\(method)")
        }
        #expect(Self.refusal("install", #""method":"create_if_missing""#, #""method":"delete""#)?.kind == .internal)
    }

    // MARK: - What is not the command's

    static let limit = #"{"type":"cost_limit","currency":"USD","period":"monthly","kernel":"read","old_amount":"200.00","new_amount":"100.00","recorded_amount":"100.00","counted":"read","looked_at":"t","level":"limit reached","apps_level":"90%","closes_public":true,"public_stays_closed":false,"stops_applications":true}"#

    /// One of each fact, as farcast writes it.
    static let anyFact: [(type: String, fact: String)] = [
        ("cost", #"{"type":"cost","currency":"USD","period":"monthly","limit_cents":1,"standing":[],"one_off":[],"standing_month_cents":0,"standing_max_month_cents":null,"floor_month_cents":0,"below_floor":false,"pricing":{"region":"r","as_of":"2026-06"}}"#),
        ("setup", #"{"type":"setup","sha256":"s","line_hmac":"h","project_origin":"given"}"#),
        ("region", #"{"type":"region","region":"r","in_catalogue":true}"#),
        ("identity_route", #"{"type":"identity_route","writer":"certificate"}"#),
        ("image", #"{"type":"image","component":"c","action":"push","target":"t","go":"g","current":null,"replaces_other_version":false,"source":null}"#),
        ("mint", #"{"type":"mint","what":"keyring","subject":"s"}"#),
        ("write", #"{"type":"write","api":"v1","kind":"Secret","namespace":"a","name":"b","method":"replace","force":true,"resource_version":"","sha256":""}"#),
        ("reader", #"{"type":"reader","email":"e","iam_role":"r","scope":"metered","namespaces":[],"resources":[],"configmaps":[],"service_accounts":[]}"#),
        ("reader_grant", #"{"type":"reader_grant","resource":"bucket","target":"t","member":"m","roles":[]}"#),
        ("grant", #"{"type":"grant","name":"bucket","target":"t","service_account":"s","principal":"p","roles":[],"state":"missing","shared_principal":"q","shared":"missing","apply":true}"#),
        ("kernel_settings", #"{"type":"kernel_settings","adapt":false,"adapt_cooldown_s":0,"interval_s":0,"namespaces":[],"reader":"","reader_bindings_created":[]}"#),
        ("cost_limit", limit),
        ("pin", #"{"type":"pin","require":[],"retired":[],"lowering":[],"repairing":false}"#),
        ("restart", #"{"type":"restart","component":"c","because":"b"}"#),
        ("unseal", #"{"type":"unseal","component":"c","replicas":2,"applications":[]}"#),
        ("stored_data", #"{"type":"stored_data","bucket":"b","state":"empty","reason":""}"#),
        ("keepers", #"{"type":"keepers","here":"none","elsewhere":[]}"#),
        ("teardown", #"{"type":"teardown","sha256":"","block":"","partial":false,"none":"ids_gone","project_origin":""}"#),
        ("erase", #"{"type":"erase","state":"","items":["storage_keys","instance_record"]}"#),
        ("notice", #"{"type":"notice","text":"it"}"#),
    ]
    /// Each call at the provider that the app knows.
    static let anyCall = [
        "container create_cluster", "container adopt_cluster", "container delete_cluster",
        "artifactregistry create_repository", "artifactregistry set_pull_grant", "artifactregistry push_image",
        "artifactregistry set_reader_repository_grant", "artifactregistry delete_repository",
        "storage create_bucket", "storage set_bucket_grant", "storage set_reader_bucket_grant", "storage delete_bucket",
    ]

    /// What each command's plan may state, from the Go that makes it: every
    /// type its vectors hold, and the change of TechnoCore's limit, which an
    /// install takes over from 'kernel deploy'.
    static let own: [(name: String, facts: Set<String>, calls: Set<String>)] = [
        ("install", ["cost", "setup", "region", "identity_route", "image", "mint", "write", "reader", "reader_grant", "grant",
                     "kernel_settings", "cost_limit", "pin", "restart", "unseal", "notice"],
         Set(anyCall.filter { !$0.contains(" delete_") })),
        ("install_abandon", ["teardown", "erase", "notice"], []),
        ("release", ["identity_route", "stored_data", "keepers", "teardown", "erase", "notice"], Set(anyCall.filter { $0.contains(" delete_") })),
        ("release_delete_data", ["identity_route", "stored_data", "keepers", "teardown", "erase", "notice"], Set(anyCall.filter { $0.contains(" delete_") })),
    ]

    @Test("a fact or a call that is another command's refuses the whole plan: one yes covers all that a plan states")
    func foreign() throws {
        func taken(_ word: String, _ fact: String, in name: String, _ mayHold: Bool) {
            let why = failure { _ = try Self.stating(fact, in: name) }?.message
            let foreign = "farcast's plan states '\(word)', which is no part of what was asked. Nobody can agree to it here"
            // One of the command's own that a plan holds once is refused for
            // that, and never as another's.
            #expect((why == foreign) == !mayHold && (why == nil || !mayHold || why?.contains("says twice") == true), "\(name) \(word): \(why ?? "taken")")
        }
        for (name, facts, calls) in Self.own {
            for (type, fact) in Self.anyFact {
                // A release has a reason of its own for no teardown.
                taken(type, name.hasPrefix("release") ? fact.replacing("ids_gone", with: "not_recorded") : fact, in: name, facts.contains(type))
            }
            for call in Self.anyCall {
                let parts = call.split(separator: " ")
                taken(String(parts[1]), #"{"type":"cloud","service":"\#(parts[0])","action":"\#(parts[1])","target":"farcast-other"}"#, in: name, calls.contains(call))
            }
        }
        // The table has every type and every call that a vector of the
        // wizard's holds.
        for (name, expected) in Self.stated {
            let facts = try Self.facts(name), own = try #require(Self.own.first { Self.stated[$0.name]?.command == expected.command })
            #expect(Set(facts.compactMap { $0["type"] as? String }).subtracting(["cloud"]).isSubset(of: own.facts), "\(name)")
            #expect(Set(facts.compactMap { fact in (fact["action"] as? String).flatMap { action in (fact["service"] as? String).map { "\($0) \(action)" } } }).isSubset(of: own.calls), "\(name)")
        }
    }

    /// The facts of a vector as they stand in it.
    static func facts(_ name: String) throws -> [[String: Any]] {
        let document = try #require(try JSONSerialization.jsonObject(with: Vectors.data("plan/\(name).json")) as? [String: Any])
        return try #require((document["bound"] as? [String: Any])?["facts"] as? [[String: Any]])
    }

    @Test("a removal that contradicts itself is refused: one that erases nothing, that finds data and does not say it deletes it, or that has another command's reason for no teardown", arguments: [
        ("release", #""items":["reader_keys","writer_keys","instance_record"]"#, #""items":[]"#, "farcast's plan does not say what it erases from this Mac"),
        ("release", #""items":["reader_keys","writer_keys","instance_record"]"#, #""items":null"#, "farcast's plan does not say what it erases from this Mac"),
        ("install_abandon_never_shown", #""items":["pending_install"]"#, #""items":[]"#, "farcast's plan does not say what it erases from this Mac"),
        ("release", #""state":"empty""#, #""state":"holds_data""#, "farcast's plan is of a release that keeps the data, and its storage holds some"),
        ("release_no_bucket", #""none":"not_recorded""#, #""none":"never_shown""#, "farcast's plan has a teardown this FarCast could not show"),
        ("release_no_bucket", #""none":"not_recorded""#, #""none":"ids_gone""#, "farcast's plan has a teardown this FarCast could not show"),
        ("install_abandon_never_shown", #""none":"never_shown""#, #""none":"not_recorded""#, "farcast's plan has a teardown this FarCast could not show"),
    ])
    func contradicts(name: String, from: String, to: String, message: String) throws {
        #expect(Self.refusal(name, from, to) == ReadFailure(kind: .internal, message: message))
    }

    // MARK: - What a fact leaves out, or has more of

    /// Every fact, nested object and list of the vectors: each member of it
    /// taken away, and one more put in.
    @Test("a member that a fact lacks, and one this build does not know, refuse the plan: neither may go unsaid")
    func members() throws {
        func bytes(_ facts: [[String: Any]], _ name: String) throws -> Data {
            var document = try #require(try JSONSerialization.jsonObject(with: Vectors.data("plan/\(name).json")) as? [String: Any])
            var bound = try #require(document["bound"] as? [String: Any])
            bound["facts"] = facts
            document["bound"] = bound
            return try JSONSerialization.data(withJSONObject: document)
        }
        var tried: Set<String> = []
        for (name, expected) in Self.stated {
            let facts = try Self.facts(name)
            func refused(_ fact: [String: Any], at: Int, as path: String, _ message: String) throws {
                guard tried.insert(path).inserted else { return }
                var edited = facts
                edited[at] = fact
                let why = failure { _ = try CLIDocuments.plan(bytes(edited, name), of: expected.command, for: "atlas") }
                #expect(why == ReadFailure(kind: .internal, message: message), "\(name) \(path): \(why?.message ?? "taken")")
            }
            func lacks(_ path: String) -> String { "farcast's plan leaves out '\(path)', which this FarCast reads. Nobody can agree to it here" }
            func states(_ path: String) -> String { "farcast's plan states something of the type '\(path)', which this FarCast does not know. Nobody can agree to it here" }
            for (at, fact) in facts.enumerated() {
                let type = try #require(fact["type"] as? String)
                for key in fact.keys where key != "type" {
                    var gone = fact
                    gone[key] = nil
                    try refused(gone, at: at, as: "\(type).\(key) gone", lacks("\(type).\(key)"))
                }
                var more = fact
                more["a_new_one"] = "takes something away"
                try refused(more, at: at, as: "\(type) more", states("\(type).a_new_one"))
                // Its lists of objects, and its objects.
                for (key, value) in fact {
                    let list = value as? [[String: Any]]
                    guard let object = list?.last ?? value as? [String: Any] else { continue }
                    func put(_ inner: [String: Any]) -> [String: Any] {
                        var edited = fact
                        if let list { edited[key] = Array(list.dropLast()) + [inner] } else { edited[key] = inner }
                        return edited
                    }
                    for member in object.keys {
                        var gone = object
                        gone[member] = nil
                        try refused(put(gone), at: at, as: "\(type).\(key).\(member) gone", lacks("\(type).\(key).\(member)"))
                    }
                    var more = object
                    more["a_new_one"] = 1
                    try refused(put(more), at: at, as: "\(type).\(key) more", states("\(type).\(key).a_new_one"))
                }
            }
        }
        for one in ["cost.one_off gone", "erase.items gone", "pin.lowering gone", "keepers.elsewhere.device gone", "cost.standing.replicas gone", "cost.pricing more", "write more"] {
            #expect(tried.contains(one), "\(one) was not tried")
        }
        // What no vector of the wizard's has.
        for (path, fact) in [
            ("cost_limit", Self.limit.replacing(#""counted":"read","#, with: "")),
            ("image.current", #"{"type":"image","component":"c","action":"push","target":"t","go":"g","current":{"image":"i","origin":"o","go":"g"},"replaces_other_version":false,"source":null}"#),
            ("image.source", #"{"type":"image","component":"c","action":"push","target":"t","go":"g","current":null,"replaces_other_version":false,"source":{"dir":"d","go_version":"v"}}"#),
        ] {
            let why = failure { _ = try Self.stating(fact) }?.message ?? "taken"
            #expect(why.hasPrefix("farcast's plan leaves out '\(path)."), "\(path): \(why)")
        }
    }

    @Test("a plan that lacks its options, its facts or what blocks it is refused, and says which; null is none, as Go writes it", arguments: ["options", "facts", "blocked"])
    func lists(_ key: String) throws {
        for (name, command) in [("install", PlanCommand.install), ("release_blocked", Self.keep)] {
            let data = try Vectors.data("plan/\(name).json", replacing: "\"\(key)\":", with: "\"\(key)_of\":")
            #expect(failure { _ = try CLIDocuments.plan(data, of: command, for: "atlas") }?.message
                == "farcast's plan leaves out 'bound.\(key)', which this FarCast reads. Nobody can agree to it here", "\(name)")
        }
        // And one that has more to say than this build knows.
        #expect(Self.refusal("install", #""stage":"""#, #""stage":"","a_new_one":true"#)?.message
            == "farcast's plan states something of the type 'bound.a_new_one', which this FarCast does not know. Nobody can agree to it here")
        #expect(try Self.edited("release", #""blocked":[]"#, #""blocked":null"#).isConfirmable)
        #expect(!(try Self.edited("release_blocked", #""facts":[]"#, #""facts":null"#).isConfirmable))
    }

    @Test("the lines of the cost add up to both of its sums, or the plan is refused", arguments: [
        (#""month_cents":1825"#, #""month_cents":1826"#, "the lines of the plan's cost do not add up to its sum"),
        (#""standing_month_cents":7742"#, #""standing_month_cents":7741"#, "the lines of the plan's cost do not add up to its sum"),
        (#""standing_max_month_cents":10480"#, #""standing_max_month_cents":10481"#, "the lines of the most that the plan can cost do not add up to its sum"),
        (#""standing_max_month_cents":10480"#, #""standing_max_month_cents":null"#, "the lines of the most that the plan can cost do not add up to its sum"),
        (#""max_month_cents":991}"#, #""max_month_cents":990}"#, "the lines of the most that the plan can cost do not add up to its sum"),
        // Where a line has no most, its price is what counts.
        (#""max_month_cents":991}"#, #""max_month_cents":null}"#, "the lines of the most that the plan can cost do not add up to its sum"),
    ])
    func sums(from: String, to: String, message: String) throws {
        #expect(Self.refusal("install", from, to) == ReadFailure(kind: .internal, message: message))
    }

    @Test("a most beside lines that have none is refused, and so is one under the price; one that counts a line's price is not")
    func mosts() throws {
        #expect(Self.refusal("install_whole_reader_bucket", #""standing_max_month_cents":null"#, #""standing_max_month_cents":0"#)?.kind == .internal)
        /// The kernel's line with another most, and the sum that it makes.
        func plan(_ most: String, _ sum: Int) throws -> PlanDocument {
            let text = String(decoding: try Vectors.data("plan/install.json", replacing: #""max_month_cents":991}"#, with: #""max_month_cents":\#(most)}"#), as: UTF8.self)
            return try CLIDocuments.plan(
                Data(text.replacing(#""standing_max_month_cents":10480"#, with: #""standing_max_month_cents":\#(sum)"#).utf8), of: .install, for: "atlas"
            ).document
        }
        #expect(try plan("null", 9858).cost?.standingMaxCents == 9858)
        #expect(try plan("369", 9858).cost?.standing.last?.maxMonthCents == 369)
        #expect(failure { _ = try plan("368", 9857) }?.message == "the most a line of the plan's cost can be is not one: 368 cents")
    }

    @Test("figures that are not whole dollars and cents a month, and in range, are refused", arguments: [
        (#""currency":"USD""#, #""currency":"EUR""#), (#""period":"monthly""#, #""period":"yearly""#),
        (#""one_off":[]"#, #""one_off":[{"what":"a Job","jobs":1,"cpu_milli":1,"mem_mib":1,"deadline_s":1}]"#),
        (#""limit_cents":10000"#, #""limit_cents":0"#), (#""limit_cents":10000"#, #""limit_cents":100000000001"#),
        (#""floor_month_cents":7742"#, #""floor_month_cents":-1"#), (#""month_cents":3700"#, #""month_cents":-3700"#),
        (#""limit_cents":10000"#, #""limit_cents":100.5"#),
        (#""max_month_cents":991}"#, #""max_month_cents":-1}"#),
    ])
    func figures(from: String, to: String) throws {
        #expect(Self.refusal("install", from, to)?.kind == .internal)
    }

    @Test("a plan with no digest a confirm could take is refused")
    func digest() throws {
        let good = try Self.plan("release", of: Self.keep).digest
        let hex = String(good.dropFirst(7))
        for bad in ["", hex, "sha256:", "sha256:\(hex.dropLast())", "sha256:\(hex)0", "SHA256:\(hex)", "sha256:\(hex.uppercased())",
                    "sha256:\(hex.dropLast())g", "sha256:\(hex.dropLast()) ", " \(good)", "--yes"] {
            #expect(Self.refusal("release", good, bad) == ReadFailure(kind: .internal, message: "farcast's plan has no digest it could be confirmed by"), "\(bad)")
        }
    }

    @Test("facts beside a block, and neither of the two, are refused")
    func factsAndBlocks() throws {
        #expect(Self.refusal("release_blocked", #""facts":[]"#, #""facts":[{"type":"notice","text":"it"}]"#)?.message == "farcast's plan is blocked, and says what it would do all the same")
        #expect(Self.refusal("release", #""blocked":[]"#, #""blocked":[{"kind":"internal","message":"m"}]"#)?.message == "farcast's plan is blocked, and says what it would do all the same")
        for name in ["release_blocked", "install_whole_blocked_form"] {
            let data = String(decoding: try Vectors.data("plan/\(name).json"), as: UTF8.self)
            let start = try #require(data.range(of: #""blocked":"#)).upperBound
            for none in ["[]}}", "null}}"] {
                let command = try #require(Self.blocked[name]).command
                #expect(failure { _ = try CLIDocuments.plan(Data((data[..<start] + none).utf8), of: command, for: "atlas") }?.message
                    == "farcast's plan says neither what it would do nor why it cannot", "\(name)")
            }
        }
    }

    /// `name` without its first fact of `type`, or with that one twice.
    static func counting(_ type: String, in name: String, twice: Bool) throws -> PlanDocument {
        let text = String(decoding: try Vectors.data("plan/\(name).json"), as: UTF8.self)
        let start = try #require(text.range(of: #"{"type":"\#(type)","#)).lowerBound
        let end = try #require(text.range(of: #",{"type":""#, range: start..<text.endIndex) ?? text.range(of: #"],"blocked""#, range: start..<text.endIndex)).lowerBound
        let fact = text[start..<end], rest = text[end...]
        // The comma after a fact that is not the last, or before the last one.
        let edited = if twice { text[..<end] + "," + fact + rest } else if rest.hasPrefix(",") { text[..<start] + rest.dropFirst() } else { text[..<start].dropLast() + rest }
        let command = try #require(stated[name]).command
        return try CLIDocuments.plan(Data(edited.utf8), of: command, for: "atlas").document
    }

    @Test("a plan that leaves out what the yes is asked on, or says it twice, is refused", arguments: [
        ("install", "cost", "what it costs"), ("install_abandon", "teardown", "what removes the setup"),
        ("install_abandon", "erase", "what it erases from this Mac"), ("release", "teardown", "what removes the setup"),
        ("release", "erase", "what it erases from this Mac"),
    ])
    func whole(name: String, type: String, what: String) throws {
        #expect(failure { _ = try Self.counting(type, in: name, twice: false) } == ReadFailure(kind: .internal, message: "farcast's plan does not say \(what)"))
        #expect(failure { _ = try Self.counting(type, in: name, twice: true) } == ReadFailure(kind: .internal, message: "farcast's plan says twice \(what)"))
    }

    @Test("what the storage holds may be left out, and is never said twice")
    func storedOnce() throws {
        #expect(try Self.counting("stored_data", in: "release", twice: false).storedData == nil)
        #expect(failure { _ = try Self.counting("stored_data", in: "release", twice: true) }?.message == "farcast's plan says twice what the storage holds")
        // What a plan may hold many of, it may.
        #expect(try Self.counting("notice", in: "release", twice: true).facts.count == 12)
    }

    @Test("a release's plan that shows the block, an abandon's that shows its hash alone, and a reason beside a block are refused", arguments: [
        ("release", #""block":"""#, #""block":"sh -s""#),
        ("install_abandon_never_shown", #""none":"never_shown""#, #""none":"""#),
        ("install_abandon_never_shown", #""sha256":"","block":"","partial":false,"none":"never_shown""#, #""sha256":"70c3","block":"","partial":false,"none":"""#),
        ("install_abandon_never_shown", #""sha256":"","block":"""#, #""sha256":"70c3","block":"sh -s""#),
        ("install_abandon_never_shown", #""sha256":"","block":"","partial":false,"none":"never_shown""#, #""sha256":"","block":"sh -s","partial":false,"none":"""#),
        ("release", #""none":"""#, #""none":"not_recorded""#),
    ])
    func teardownShape(name: String, from: String, to: String) throws {
        #expect(Self.refusal(name, from, to)?.message == "farcast's plan has a teardown this FarCast could not show")
    }

    @Test("another schema is skew, whatever its shape; no schema, another kind and another protocol are refused")
    func schemaKindAndProtocol() throws {
        #expect(CLIDocuments.planSchema == 1)
        for (name, command) in [("install", PlanCommand.install), ("install_abandon", .abandon), ("release", Self.keep)] {
            #expect(Self.refusal(name, #"{"schema":1,"#, #"{"schema":2,"#) == ReadFailure(
                kind: .versionSkew, message: "farcast wrote schema 2 and this FarCast reads schema 1; build both from the same commit"
            ))
            #expect(Self.refusal(name, #"{"schema":1,"#, "{")?.kind == .internal)
            #expect(Self.refusal(name, #""kind":"plan""#, #""kind":"install_result""#)?.kind == .internal)
            #expect(Self.refusal(name, "farcast-plan-1", "farcast-plan-2")?.message == "farcast's plan is of the protocol 'farcast-plan-2', and this FarCast knows farcast-plan-1")
            for data in ["", "not json", #"{"schema":1,"kind":"plan"}"#, #"{"schema":1,"kind":"plan","digest":"","bound":null}"#] {
                #expect(failure { _ = try CLIDocuments.plan(Data(data.utf8), of: command, for: "atlas") }?.kind == .internal, "\(data)")
            }
            // install's own results are of another schema, and no plan.
            #expect(failure { _ = try CLIDocuments.plan(Vectors.data("install/result.json"), of: command, for: "atlas") }?.kind == .versionSkew)
        }
    }

    // MARK: - The key copy

    @Test("a key copy says where it is, and by which farcast; one of another instance, or that is not done, is refused")
    func keyCopy() throws {
        let copy = try CLIDocuments.keyCopy(Vectors.data("storage/key_export.json"), of: "atlas")
        #expect(copy.document == "/Users/you/Documents/atlas-storage-keys.yaml" && copy.stamp == CLIStamp(version: "v0.0.0-vector", commit: "0e54eb1"))
        #expect(try Vectors.names("storage") == ["key_export.json"])
        #expect(failure { _ = try CLIDocuments.keyCopy(Vectors.data("storage/key_export.json"), of: "beacon") }?.message == "asked for beacon; farcast answered about atlas")
        for (from, to, kind) in [
            (#""schema":1"#, #""schema":2"#, SectionProblem.Kind.versionSkew), (#""kind":"storage_key_export""#, #""kind":"plan""#, .internal),
            (#""status":"exported""#, #""status":"imported""#, .internal), (#""path":"/Users/you/Documents/atlas-storage-keys.yaml""#, #""path":"""#, .internal),
            (#","status":"exported""#, "", .internal),
        ] {
            #expect(failure { _ = try CLIDocuments.keyCopy(Vectors.data("storage/key_export.json", replacing: from, with: to), of: "atlas") }?.kind == kind, "\(to)")
        }
        #expect(failure { _ = try CLIDocuments.keyCopy(Vectors.data("plan/error_plan_changed.json"), of: "atlas") }?.kind == .planChanged)
    }
}
