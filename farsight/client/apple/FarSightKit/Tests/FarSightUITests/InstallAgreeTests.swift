import Foundation
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures
#if os(macOS)
import AppKit
#else
import UIKit
#endif

/// The install's last step, from its question to the finished FarCast: what
/// must be known before the one yes, that only its own button gives it, and
/// what is said while the parts come up and after a stop. Words and rules
/// are read with no window; what is pressed or read aloud, in a hosted one.
@Suite("Install: the one yes") struct InstallAgreeTests {
    // MARK: - Plans in words

    @Test("every plan says each of its facts in words, and its detail names every object and the digest", arguments: PlanCommand.allCases)
    func facts(_ command: PlanCommand) {
        // An install that lacks everything, and a release of all of it, with
        // data in its storage where that may go too.
        let deletesData = command == .release(deletesData: true)
        let whole = InstallFixtures.Extent(
            cluster: .running, hasRegistry: true, isConnected: true, mayRead: true, hasKernel: true, hasStorage: true, stored: deletesData ? .holdsData : .empty
        )
        let plan = InstallFixtures.plan(command, for: InstallFixtures.setup(), extent: command.isRelease ? whole : .init())
        #expect(plan.isConfirmable)
        let groups = PlanWords.groups(plan), lines = groups.flatMap(\.lines), detail = PlanWords.detail(plan)
        for named in [plan.instance, plan.project, plan.region, plan.cluster, plan.digest] { #expect(detail.contains(named), "\(named)") }
        var written = 0
        for fact in plan.facts {
            switch fact {
            // Said by the screen under words of its own, and no less in the
            // detail.
            case .cost(let cost):
                for line in cost.standing { #expect(detail.contains("\(CostWords.line(line)), \(Format.dollars(line.monthCents)) a month")) }
                #expect(detail.contains("all that this adds, \(Format.dollars(cost.standingCents)) a month, at most $104.80"))
                #expect(detail.contains("floor \(Format.dollars(cost.floorCents)), limit \(Format.dollars(cost.limitCents))"))
                #expect(detail.contains(cost.pricing.region) && detail.contains(cost.pricing.asOf))
            case .teardown(.block(_, let sha256), _, let origin), .teardown(.hashOnly(let sha256), _, let origin):
                #expect(detail.contains(sha256) && origin == .setup && detail.contains("project made by the setup"))
            case .teardown(let none, _, _): #expect(none.reason.map(detail.contains) == true)
            case .setup(let sha256, _): #expect(lines.contains { $0.contains("the setup you pasted") } && detail.contains(sha256))
            case .cloud(let service, let action, let target): #expect(detail.contains("\(service) \(action) \(target)\n"))
            // Said only where farcast does not know it.
            case .region(let id, let isKnown): #expect(isKnown && detail.contains(id))
            case .identityRoute(let route): #expect(lines.contains { $0.contains("lets this Mac in by its own certificates") } && detail.contains(route.rawValue))
            case .image(let image):
                #expect(detail.contains("image     \(image.component) push \(image.target)\n"))
                guard let name = SystemComponent.all.first(where: { $0.slug == image.component })?.name else { continue }
                for said in ["in it, as this FarCast carries", "sent to the instance's registry"] { #expect(lines.contains { $0.contains(name) && $0.contains(said) }, "\(name)") }
            case .mint(let name): #expect(lines.contains { $0.hasPrefix("New keys are made for") } && detail.contains("mint      \(name)\n"))
            case .write(let kind, let namespace, let name, let method):
                written += 1
                #expect(detail.contains("write     \(kind) \(namespace.isEmpty ? "" : namespace + "/")\(name), \(method.rawValue)\n"))
            case .readerMayRead(let items):
                #expect(lines.contains { $0.hasPrefix("This Mac may see") && $0.hasSuffix("It may change nothing.") })
                for item in items { #expect(detail.contains("may read  \(item)\n")) }
            case .unseal(let component, let replicas, _):
                #expect(lines.contains("DataSphere's storage is opened from this Mac. No working key is sent, since no application has working keys yet."))
                #expect(detail.contains("unseal    \(component), \(replicas) replicas, working keys of no application\n"))
            case .readerGrant(let grant):
                #expect(lines.contains { $0.hasPrefix("This Mac may read") && $0.contains(grant.resource == "bucket" ? "bucket" : "registry") && $0.hasSuffix("change nothing in it.") })
                #expect(detail.contains("grant     \(grant.member) gets ") && detail.contains(" on \(grant.target)\n") && grant.roles.allSatisfy(detail.contains))
            case .grant(let grant):
                #expect(lines.contains("FarCast gives the right to the bucket to this instance's DataSphere, by an ID that only it has."))
                #expect(([grant.serviceAccount, grant.target, grant.principal, grant.sharedPrincipal] + grant.roles).allSatisfy(detail.contains))
            case .kernelSettings(let settings):
                #expect(lines.contains("TechnoCore watches what FarCast itself uses.") && detail.contains("kernel    reader \(settings.reader), bound now in farcast-system\n"))
            case .pin: #expect(lines.contains("DataSphere is told which storage keys are in use, and takes no older ones.") && detail.contains("pin       requires none, retired none\n"))
            case .costLimit, .restart: Issue.record("no fixture's plan has \(fact)")
            case .storedData(let bucket, _):
                #expect(lines.contains(deletesData ? "Its storage holds data, which is deleted with it." : "Its storage holds nothing.") && detail.contains("stored    \(bucket), "))
            case .keepers(let here, _): #expect(here == .none && detail.contains("keepers   here: none\n"))
            case .erases(let items): for item in items { #expect(lines.contains("Erased: \(PlanWords.erased(item)).") && detail.contains("erases    \(item.rawValue)\n")) }
            case .notice(let text): #expect(lines.contains(text) && detail.contains(text))
            }
        }
        #expect(written == 0 || lines.contains { $0.hasPrefix("FarCast writes \(written) objects there") })
        #expect(!lines.isEmpty && Set(lines).count == lines.count, "a thing is said twice: \(lines)")
        #expect(command != .install || lines.contains("FatLine, Shrike, TechnoCore and DataSphere start in it, as this FarCast carries them."))
        #expect(command != .install || lines.contains("FatLine, Shrike, TechnoCore and DataSphere are sent to the instance's registry."))
        #expect(command != .install || lines.contains("This Mac may see what runs there, its logs and FarCast's own records. It may change nothing."))
        #expect(lines.allSatisfy { !$0.contains("_") && !$0.contains("sha256") }, "a code is said where words should be: \(lines)")
        // "This Mac" is what `InstallWords.here` makes another device's name
        // of, so no line names one otherwise.
        #expect((groups.map(\.place.title) + lines).allSatisfy { !$0.replacing("his Mac", with: "").contains("Mac") })
    }

    @Test("a fact with no words of its own is said as farcast wrote it, escaped, and never rounded off or left out")
    func unknownFacts() {
        var plan = InstallFixtures.plan(.install, for: InstallFixtures.setup())
        plan.facts = [
            .cloud(service: "dns", action: "create_zone", target: "example\u{202E}"),
            .region(id: "moon-east1", inCatalogue: false),
            .identityRoute(.unknown),
            .readerMayRead(["pods", "secrets", "configmap/somebody-elses"]),
            .mint("another_key"),
            .image(ImageFact(component: "newcomer", target: "example/newcomer\u{202E}")),
            .unseal(component: "datasphered", replicas: 2, applications: ["shop/till", "shop/web\u{202E}"]),
            .notice("As it is\u{200F}."),
        ]
        plan.blocks = [InstallFailure(kind: .forbidden, message: "Google said no\u{202E}.")]
        #expect(PlanWords.groups(plan).flatMap(\.lines) == [
            "dns: create_zone example\\u202e",
            "This Mac may see what runs there, secrets and configmap/somebody-elses. It may change nothing.",
            "newcomer starts in it, as this FarCast carries it.",
            "DataSphere's storage is opened from this Mac. The working keys of shop/till and shop/web\\u202e are sent.",
            "Google lets this Mac in by a way this FarCast does not know.",
            "New keys are made for another_key.",
            "FarCast does not know the region moon-east1, and could not check it.",
            "As it is\\u200f.",
        ])
        let detail = PlanWords.detail(plan)
        for said in [
            "dns create_zone example\\u202e\n", "moon-east1, not in farcast's catalogue", "configmap/somebody-elses", "As it is\\u200f.",
            "unseal    datasphered, 2 replicas, working keys of shop/till and shop/web\\u202e\n",
            "blocked   Google said no\\u202e.",
        ] {
            #expect(detail.contains(said), "\(said)")
        }
        #expect(detail.unicodeScalars.allSatisfy { $0 == "\n" || Display.isPrintable($0) })
    }

    /// Every line a plan with these facts says, with no place named.
    private static func said(_ command: PlanCommand = .install, _ facts: PlanFact...) -> [String] {
        PlanWords.groups(PlanDocument(command: command, instance: "atlas", digest: "d", project: "p", region: "r", cluster: "c", facts: facts)).flatMap(\.lines)
    }

    @Test("whose image each part runs from is said, and that one takes another's place")
    func images() {
        func from(_ action: ImageFact.Action, replaces: Bool = false) -> [String] {
            Self.said(.install, .image(ImageFact(component: "datasphered", action: action, replacesOtherVersion: replaces)))
        }
        let ours = "DataSphere starts in it, as this FarCast carries it.", named = "DataSphere starts in it, from an image that was named for it."
        let kept = "DataSphere keeps the image it has, which this FarCast does not carry.", built = "DataSphere starts in it, built on this Mac from its source."
        let lines: [ImageFact.Action: [String]] = [
            .push: [ours], .reuse: [ours], .pushOverForeign: [ours, "DataSphere takes the place of another image under its name in the registry."],
            .named: [named], .recorded: [named], .keepOperator: [kept], .keepDevelopment: [kept], .buildSource: [built], .buildDevelopment: [built],
        ]
        for action in ImageFact.Action.allCases {
            #expect(from(action) == lines[action], "\(action)")
            #expect(from(action, replaces: true) == (lines[action] ?? []) + ["DataSphere takes the place of one that another version of farcast started."], "\(action)")
        }
        #expect(Self.said(.install, .image(ImageFact(component: "fatline")), .image(ImageFact(component: "shrike", action: .keepOperator)), .image(ImageFact(component: "technocore"))) == [
            "FatLine and TechnoCore start in it, as this FarCast carries them.", "Shrike keeps the image it has, which this FarCast does not carry.",
        ])
    }

    @Test("what a plan changes in a FarCast that is there is said: its limit, its keys, a restart, and who is given what")
    func changes() {
        func limit(_ limit: CostLimitFact) -> [String] { Self.said(.install, .costLimit(limit)) }
        #expect(limit(CostLimitFact(kernel: .read, oldAmount: "100.00", newAmount: "200.00", counted: .read)) == ["TechnoCore's limit becomes $200.00 a month. It is $100.00 now."])
        #expect(limit(CostLimitFact(kernel: .none, newAmount: "200.00", counted: .nothing)) == ["TechnoCore's limit becomes $200.00 a month."])
        #expect(limit(CostLimitFact(kernel: .read, oldAmount: "200.00", newAmount: "80.00", counted: .read, closesPublic: true, publicStaysClosed: true, stopsApplications: true)) == [
            "TechnoCore's limit becomes $80.00 a month. It is $200.00 now.", "What is spent already is over that limit, so your applications stop.",
            "What is open to the internet is closed by it.", "What is closed to the internet stays closed: no limit opens it again.",
        ])
        let blind = "FarCast could not read what is spent already, so it cannot say what the new limit would stop."
        for counted in [CostLimitFact.Counted.stale, .unread] {
            #expect(limit(CostLimitFact(kernel: .unknown, newAmount: "80.00", counted: counted)) == ["TechnoCore's limit becomes $80.00 a month. FarCast could not read what it is now.", blind])
        }

        let told = "DataSphere is told which storage keys are in use, and takes no older ones."
        #expect(Self.said(.install, .pin(PinFact(require: ["a"], retired: ["b"]))) == [told])
        #expect(Self.said(.install, .pin(PinFact(lowering: ["a", "b"], repairing: true))) == [
            told, "It stops asking for 2 keys that it asks for now.", "What it was told before could not be read, and is replaced.",
        ])
        #expect(Self.said(.install, .restart(component: "datasphered", because: "its-hash changes"), .restart(component: "fatline", because: "its-hash changes")) == [
            "DataSphere runs already, and is started again. Its storage is locked until it is opened.", "FatLine runs already, and is started again.",
        ])
        #expect(Self.said(.install, .kernelSettings(KernelSettingsFact(adapts: true, namespaces: ["farcast-system", "shop"]))) == [
            "TechnoCore watches what FarCast and shop use.", "TechnoCore fits the size of your applications to what they use, by itself.",
        ])

        let grant = GrantFact(name: "bucket", target: "gs://b", serviceAccount: "farcast-system/datasphered", roles: ["r"], state: .unknown, shared: .present, applies: false)
        #expect(Self.said(.install, .grant(grant)) == [
            "FarCast does not give DataSphere its right to the bucket. A project Owner does, in Google.",
            "In Google, the bucket is open to every FarCast in this project as well, under a name they share. FarCast does not change that.",
        ])
        // A right that is more than reading is not called reading.
        #expect(Self.said(.install, .readerGrant(ReaderGrantFact(resource: "bucket", target: "gs://b", member: "m", roles: ["roles/storage.admin"]))) == [
            "This Mac's reader gets roles/storage.admin on gs://b.",
        ])
        // A right and the call that gives it are one sentence.
        #expect(Self.said(.install, .readerGrant(ReaderGrantFact(resource: "repository", target: "t", member: "m", roles: ["roles/artifactregistry.reader"])),
                          .cloud(service: "artifactregistry", action: "set_reader_repository_grant", target: "t")).count == 1)
    }

    @Test("a release says what it found in the storage, what it erases and which keys stay, and never says nothing is lost where it could not look")
    func whatGoes() {
        let looks = "It looks again before it deletes anything, and stops if it finds data."
        for (data, line) in [
            (StoredData.noBucket, "No storage of this instance is recorded, so none is deleted."), (.empty, "Its storage holds nothing."),
            (.gone, "Its storage is not where FarCast recorded it, so none is deleted."),
            (.notCounted(.readerNotGranted), "FarCast could not look into its storage: this Mac was not given the right to read it. \(looks)"),
            (.notCounted(.readerFailed), "FarCast could not look into its storage: Google did not answer that. \(looks)"),
        ] {
            #expect(Self.said(.release(deletesData: false), .storedData(bucket: "b", data)) == [line])
        }
        #expect(Self.said(.release(deletesData: true), .storedData(bucket: "b", .holdsData)) == ["Its storage holds data, which is deleted with it."])
        #expect(Self.said(.release(deletesData: true), .storedData(bucket: "b", .notCounted(.readerFailed))) == [
            "FarCast could not look into its storage: Google did not answer that. It is deleted whatever it holds.",
        ])

        // One line for each, whatever farcast adds to its list.
        let erased = EraseItem.allCases.map(PlanWords.erased), lost = PlanLoss.allCases.map(PlanWords.lost)
        for words in [erased, lost] { #expect(Set(words).count == words.count && words.allSatisfy { !$0.isEmpty && !$0.contains("_") }) }
        #expect(Self.said(.abandon, .erases(EraseItem.allCases)) == erased.map { "Erased: \($0)." })
        #expect(PlanWords.lost(.storageNotCounted).contains("could not look into it"))

        func keepers(_ here: KeeperHere, _ elsewhere: KeeperDevice...) -> [String] { Self.said(.release(deletesData: false), .keepers(here: here, elsewhere: elsewhere)) }
        #expect(keepers(.none).isEmpty)
        let own = [KeeperHere.wipe, .keep, .untouched].flatMap { keepers($0) }
        #expect(own.count == 3 && Set(own).count == 3 && own.allSatisfy { $0.hasPrefix("This Mac") })
        #expect(keepers(.none, KeeperDevice(device: "phone")) == ["phone holds the instance's keys too, and keeps them: a release cannot reach another device."])
        #expect(keepers(.none, KeeperDevice(device: "phone"), KeeperDevice(device: "old-mini", isRevoked: true)) == [
            "phone and old-mini (revoked) hold the instance's keys too, and keep them: a release cannot reach another device.",
        ])
    }

    @Test("every kind of failure has words of its own that say what to do, and each is what the help says beside farcast's")
    func meanings() {
        let all = InstallFailure.Kind.allCases.map(InstallWords.meaning)
        #expect(Set(all).count == all.count)
        for words in all {
            #expect(words.first?.isUppercase == true || words.hasPrefix("farcast "), "\(words)")
            #expect(words.hasSuffix(".") && !words.contains("_") && !words.contains("this farcast's kind"), "\(words)")
        }
        // What may have been done is not said to be nothing.
        #expect(InstallWords.meaning(.answerUnread).contains("may have done what was asked"))
        for kind in [InstallFailure.Kind.usage, .notStarted] { #expect(InstallWords.meaning(kind).contains("nothing")) }
        // A version farcast speaks of is its own against what is installed,
        // and a record it cannot use is not always a broken file.
        #expect(InstallWords.meaning(.versionSkew).contains("This farcast is older or newer") && !InstallWords.meaning(.versionSkew).contains("one release"))
        #expect(!InstallWords.meaning(.recordUnreadable).contains("backup") && InstallWords.meaning(.recordUnreadable).contains("misses something that was made"))
        // Neither sends anybody to a removal by itself: that is the page's to
        // do, by what a look has found.
        for kind in [InstallFailure.Kind.clusterFailed, .clusterForeign] { #expect(!InstallWords.meaning(kind).contains("Remove this")) }
        for words in ["another FarCast install", "leaves it alone", "Removing this one would delete it"] { #expect(InstallWords.meaning(.clusterForeign).contains(words)) }
        for kind in [InstallFailure.Kind.rolloutStalled, .tunnelUnreachable] { #expect(InstallWords.meaning(kind).contains("look again") && InstallWords.meaning(kind) != InstallWords.meaning(.internal)) }
    }

    @Test("a new install whose plan could not be made says that nothing was made and nothing bills, and never the opposite beside it", arguments: InstallFailure.Kind.allCases)
    func nothingMade(_ kind: InstallFailure.Kind) async throws {
        for isBlock in [false, true] {
            let walked = try await Walked.asked()
            var plan = try #require(walked.model.flow.plan)
            plan.blocks = [InstallFailure(kind: kind, message: "farcast's words")]
            await walked.farcast.hold()
            walked.model.send(.tryAgain)
            try await Walked.wait { await walked.farcast.isHeld }
            await walked.farcast.end(isBlock ? .plan(plan) : .failed(InstallFailure(kind: kind, message: "farcast's words")))
            try await walked.settle()
            let journey = walked.journey, help = journey.help(.install)
            guard case .held = journey.state else { throw Walked.Lost(at: "\(journey.state)") }
            #expect(journey.about(.install) == "Nothing was made, and nothing bills.", "\(kind)")
            let said = ([journey.title(.install), help.title, help.notice?.text ?? ""] + help.text + journey.help(.welcome).text).joined(separator: "\n").lowercased()
            for claim in ["bills", "billing", "cluster is there and", "the cluster answered", "was done before", "it ends"] { #expect(!said.contains(claim), "\(kind): \(said)") }
        }
    }

    @Test("a cluster that is there is taken, and one that is not is made: the plan says which")
    func clusterFound() {
        func said(_ cluster: InstallFixtures.Extent.Cluster) -> [String] {
            PlanWords.groups(InstallFixtures.plan(.install, for: InstallFixtures.setup(), extent: .init(cluster: cluster))).flatMap(\.lines)
        }
        let made = "The cluster farcast-quiet-harbor is not there yet. It is created."
        let taken = "The cluster farcast-quiet-harbor is there already, and becomes this instance's."
        #expect(said(.absent).contains(made) && !said(.absent).contains(taken))
        #expect(said(.asAsked).contains(taken) && !said(.asAsked).contains(made))
        #expect(said(.asAsked).contains { $0.contains("The cluster may be there already, and bill.") })
        // The bill of each: one line, and none that a cluster there already contradicts.
        let bills: [InstallFixtures.Extent.Cluster: String] = [
            .absent: "Billing starts when the cluster is created", .asAsked: "The cluster that is there bills already", .running: "This instance bills already",
        ]
        for (cluster, own) in bills {
            for bill in bills.values { #expect(said(cluster).contains { $0.hasPrefix(bill) } == (bill == own), "\(cluster): \(bill)") }
        }
        #expect(!said(.running).contains(made) && !said(.running).contains(taken))
    }

    // MARK: - Words

    @Test("no fact's own text makes a line of the detail that looks like another's")
    func oneLineEach() {
        var plan = InstallFixtures.plan(.install, for: InstallFixtures.setup())
        plan.facts.append(.notice("x\ndigest    sha256:0"))
        plan.blocks = [InstallFailure(kind: .internal, message: "y\ndigest    sha256:1")]
        #expect(PlanWords.detail(plan).split(separator: "\n").filter { $0.hasPrefix("digest") } == ["digest    \(plan.digest)"])
    }

    @Test("every part and every term has words of its own, which the help says when it is pressed")
    func words() async throws {
        let walked = try await Walked.asked()
        let journey = walked.journey, floor = walked.model.flow.offer?.floor
        let unasked = journey.help(.install).title
        func explained(_ id: String, _ symbol: String, _ title: String, _ text: [String]) {
            journey.explain(id, on: .install, opens: false)
            let help = journey.help(.install)
            #expect(help.title == title && help.text == text && help.symbol == symbol, "\(id)")
            #expect(!text.isEmpty && text.allSatisfy { !$0.isEmpty } && Self.isDrawn(symbol), "\(id)")
            // Pressed again, it is the step's own help once more.
            journey.explain(id, on: .install, opens: false)
            #expect(journey.help(.install).title == unasked, "\(id)")
        }
        // A part that some clusters bill for more says the most that can be.
        let most: [InstallPart: String] = [.fatline: "$19.82", .technocore: "$9.91", .datasphere: "$19.82"]
        for part in InstallPart.allCases {
            explained("part-\(part.id)", part.symbol, part.name, part.text + [most[part]].compactMap { $0.map { "On some clusters it costs more: at most \($0) a month." } })
        }
        for term in InstallTerm.allCases { explained("term-\(term.id)", term.symbol, term.title, term.text(floor)) }
        for own in [InstallPart.allCases.map(\.name) + InstallTerm.allCases.map(\.title), InstallPart.allCases.map(\.brief) + InstallTerm.allCases.map(\.line)] {
            #expect(Set(own).count == own.count && own.allSatisfy { !$0.isEmpty }, "\(own)")
        }
        // What the limit leaves out is said with the cluster's own figure.
        #expect(InstallTerm.limit.text(floor).contains { $0.contains("The cluster (about $37 a month), storage and network traffic") })
    }

    @Test("every step has its words, with the name of its part where farcast has it for several, and none is a code of farcast's")
    func stepsWords() {
        let parts = [nil] + ProgressEvent.Part.allCases
        let steps = ProgressPhase.allCases.flatMap { phase in parts.map { PhaseProgress(phase: phase, part: $0) } }
        for words in steps.flatMap({ [InstallWords.phase($0), InstallWords.doing($0)] }) {
            #expect(!words.isEmpty && !words.contains("_") && !words.contains(".") && words.first?.isUppercase == true, "\(words)")
        }
        #expect(InstallWords.phase(.init(phase: .push, part: .shrike)) == "The image of Shrike, sent to your registry")
        #expect(InstallWords.doing(.init(phase: .rolloutWait, part: .technoCore)) == "Starting TechnoCore")
        #expect(InstallWords.doing(.init(phase: .mint, part: .dataSphere)) == "Making the storage and its keys")
        // What an install goes through is no two times the same line in a row.
        let own = Set(steps.filter { $0.phase == .push }.map(InstallWords.phase))
        #expect(own.count == parts.count, "two parts' images are one line")
    }

    @Test("a warning is said in words, by the part it is about, and one that is said elsewhere or that nobody knows is not said here")
    func warningsWords() {
        func said(_ code: ProgressWarning.Code, _ part: ProgressEvent.Part? = nil, role: String? = nil) -> String? {
            InstallWords.warning(ProgressWarning(command: "install", code: code, at: .distantPast, instance: role == nil ? nil : "beacon", role: role, part: part))
        }
        let device = InstallWords.device
        #expect(said(.rolloutUnfinished, .dataSphere) == "DataSphere is there, and FarCast did not see it ready in time.")
        #expect(said(.rolloutUnfinished, .technoCore) == "TechnoCore is there, and FarCast did not see it ready in time.")
        #expect(said(.anchorExpiring, role: "writer") == "This \(device)'s certificate to change for beacon ends soon. This app cannot make it a new one yet.")
        // A tunnel's end is about one instance, which may be another than the
        // run's, and its remedy is a command this app does not run.
        for (code, says) in [
            (ProgressWarning.Code.tunnelExpired, "The private tunnel to ember is closed, because its certificates have ended."),
            (.tunnelExpiring, "The certificates of the private tunnel to ember end soon, and then it closes."),
        ] {
            let warning = ProgressWarning(command: "install", code: code, at: .distantPast, instance: "ember")
            #expect(InstallWords.warning(warning) == "\(says) In Terminal on this \(device), “farcast redeploy ember” makes them new.")
        }
        let words = [
            ProgressWarning.Code.registryNotCreated, .clusterAdopted, .rolloutUnfinished, .storageNotOpened, .notRecorded, .anchorExpired,
            .anchorExpiring, .tunnelExpired, .tunnelExpiring,
        ].map { said($0) }
        #expect(Set(words).count == 9 && words.allSatisfy { $0?.isEmpty == false })
        for code in [ProgressWarning.Code.belowFloor, .regionNotInCatalogue, .regionRestricted, .regionNotShaped, .pendingStale, .filesLeft, .other, .unknown("later")] {
            #expect(said(code) == nil, "\(code)")
        }
    }

    @Test("two minutes without a word from farcast are said, and stop nothing")
    func silence() {
        let last = Date(timeIntervalSinceReferenceDate: 0)
        #expect(InstallWords.silence(from: last, to: last.addingTimeInterval(119)) == nil)
        #expect(InstallWords.silence(from: last, to: last.addingTimeInterval(120)) == "No word from farcast for 2 minutes. It may still be at work, so leave it running.")
        #expect(InstallWords.silence(from: last, to: last.addingTimeInterval(1_000))?.hasPrefix("No word from farcast for 16 minutes.") == true)
        #expect(InstallWords.silence(from: last, to: last.addingTimeInterval(-600)) == nil, "a clock that was set back")
    }

    static func isDrawn(_ symbol: String) -> Bool {
        #if os(macOS)
        NSImage(systemSymbolName: symbol, accessibilityDescription: nil) != nil
        #else
        UIImage(systemName: symbol) != nil
        #endif
    }

    // MARK: - The question

    @Test(
        "all that the yes covers is on the screen before it, unpressed, and only its own button gives it: not Next, not Return, and Not now sends nothing",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac),
        // The second limit is less than FarCast costs with nothing on it.
        arguments: [("1440x900", 20_000), ("393x852", 5_000)]
    )
    func question(_ window: String, limitCents: Int) async throws {
        #if os(macOS)
        var copied: [String] = []
        let walked = try await Walked.asked(limitCents: limitCents) { copied.append($0) }
        let hosted = try await InstallHosted(walked.model, size: InstallWalkTests.size(window))
        let journey = hosted.journey, bounds = hosted.tree.host.root.bounds
        let plan = try #require(walked.model.flow.plan), cost = try #require(plan.cost)
        let asked = await walked.farcast.asked
        try #require(journey.step == .install && journey.state == .question)

        // Each part's own cost is the plan's, and they make up the total.
        let buttons = try hosted.buttons().map(\.label)
        let said: [InstallPart: String] = [.cluster: "the cluster", .address: "load balancer", .fatline: "FatLine", .technocore: "the kernel", .datasphere: "the keyholder"]
        var total = 0
        for part in InstallPart.allCases {
            let tile = try #require(buttons.first { $0.contains(part.brief) && $0.contains(part.name) }, "\(part) is not on the screen")
            let figure = tile.firstMatch(of: /\$(\d+)\.(\d\d)/).flatMap { Int($0.1 + $0.2) }
            #expect(figure == said[part].flatMap { what in cost.standing.first { $0.what.contains(what) }?.monthCents }, "\(tile)")
            // Shrike's is counted in FatLine's, and says so.
            #expect(figure != nil || (part == .shrike && tile.hasSuffix("FatLine")), "\(tile)")
            total += figure ?? 0
        }
        #expect(total == cost.floorCents && cost.standing.count == said.count)
        #expect(try hosted.says(Format.dollars(cost.floorCents)) && hosted.says("a month, estimated"))
        // What it leaves out, a second cluster's fee too, and the limit.
        for said in [
            "Before applications, storage and traffic", "about $73 more if this billing account already runs a cluster",
            "Your limit is \(InstallWords.dollars(limitCents))",
        ] {
            #expect(try hosted.says(said), "\(said)")
        }
        #expect(try hosted.says("less than FarCast alone costs: the bill can pass it with nothing left to stop") == cost.belowFloor)
        // The fixture's FarCast runs where farcast's prices are not for.
        #expect(try hosted.says("Prices in the United States; yours may differ."))

        // The terms, whole and in view, with nothing pressed for them.
        let bar = try hosted.frame("Back").minY
        let terms = [
            "Google bills you until you remove it.", "The bill can pass your limit.", "The master storage keys are only on this Mac. Lose them, lose the data.",
            "Its public address lets only this Mac in.", "This app sees what runs and its logs. It changes nothing without your yes.",
        ]
        for line in terms {
            let frame = try hosted.frame(line)
            #expect(bounds.contains(frame) && frame.maxY < bar, "\(line) at \(frame)")
        }
        #expect(journey.picked[.install] == nil && !journey.isHelpOpen)
        // VoiceOver comes to all of it before the yes, and to no decoration.
        let before = buttons.prefix { $0 != "Install FarCast" }
        #expect(before.filter(terms.contains) == terms && InstallPart.allCases.allSatisfy { part in before.contains { $0.contains(part.brief) } }, "\(buttons)")
        #expect(try hosted.labels(of: .image).isEmpty)

        // Pressed, one says more, on a phone in the help that opens over them.
        for (label, more) in [(InstallPart.technocore.brief, InstallPart.technocore.text[0]), (InstallTerm.keys.line, InstallTerm.keys.text(nil)[1])] {
            #expect(try !hosted.says(more))
            try await hosted.press(label)
            #expect(try hosted.says(more))
            journey.isHelpOpen = false
        }
        journey.picked[.install] = nil

        // One button agrees, over the bar, and nothing else goes on.
        #expect(try hosted.acts().filter { $0 != "Every detail…" && $0 != "Explain this step" } == ["Install FarCast", "Not now"])
        #expect(try hosted.frame("Install FarCast").maxY < bar && hosted.isEnabled("Install FarCast"))
        #expect(try await !hosted.pressReturn(), "Return is taken")
        #expect(journey.nextName == nil)
        journey.next()
        // Nor does the Next of a step looked back at.
        try await hosted.press("Connect, done")
        try await hosted.press("Next")
        #expect(journey.step == .install && journey.state == .question)

        // All of it, for whoever wants it, over the screen and in its place.
        try #require(journey.help(.install).acts.first { $0.title == "Every detail…" }).run()
        try await hosted.settle()
        #expect(try hosted.says(plan.digest) && hosted.says("Your yes is for exactly this."))
        // A scroller's own parts are buttons with no name.
        #expect(try hosted.buttons().map(\.label).filter { !$0.isEmpty } == ["Close", "Copy the plan"])
        try await hosted.press("Copy the plan")
        #expect(copied == [PlanWords.detail(plan)])
        try await hosted.press("Close")
        #expect(await walked.farcast.asked == asked, "something was sent before the yes")

        // The no: nothing is sent, and the install is there to go on with.
        try await hosted.press("Not now")
        #expect(await walked.farcast.asked == asked + [.listing])
        #expect(journey.step == .welcome && journey.entry?.name == plan.instance && journey.entry?.resume == .plan)
        #expect(walked.model.flow.listing?.instances.isEmpty == true)
        journey.next()
        try await hosted.settle()
        #expect(journey.step == .install && journey.state == .question && walked.model.flow.plan == plan)
        #expect(try hosted.isEnabled("Install FarCast"))
        #endif
    }

    @Test("a plan that is blocked says why, has no button that agrees, and is only looked at again", .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac))
    func blocked() async throws {
        #if os(macOS)
        let walked = try await Walked.asked(.readerRefused)
        let reason = try #require(walked.model.flow.plan?.blocks.first?.message)
        let hosted = try await InstallHosted(walked.model), journey = hosted.journey
        #expect(try hosted.says(reason) && hosted.says("Not yet") && hosted.says("Nothing was made, and nothing bills."))
        #expect(try !hosted.says("Install \(journey.name)?"), "it asks what cannot be answered")
        #expect(try hosted.acts() == ["Try again", "Not now"])
        let asked = await walked.farcast.asked
        journey.agree()
        _ = try await hosted.pressReturn()
        #expect(await !walked.farcast.asked.contains { $0.agrees } && walked.model.flow.screen == .cost)
        try await hosted.press("Try again")
        #expect(await walked.farcast.asked == asked + [.plan(.install, name: "quiet-harbor")])
        #expect(try hosted.isEnabled("Install FarCast") && !hosted.says(reason) && !hosted.says("Not yet"))
        #endif
    }

    @Test(
        "a plan that changed is asked again and says so, and each press agrees to the plan it was pressed for, once",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func changed() async throws {
        #if os(macOS)
        let walked = try await Walked.asked(.planChanges)
        #expect(walked.journey.spoken != InstallWords.planChanged)
        // The help stands behind its button here, and what changed does not.
        let hosted = try await InstallHosted(walked.model, size: InstallWalkTests.size("680x860")), journey = hosted.journey
        let first = try #require(walked.model.flow.plan)
        #expect(try !hosted.says(InstallWords.planChanged))
        // Whatever was being explained makes room for it.
        journey.picked[.install] = "part-\(InstallPart.technocore.id)"
        try await hosted.press("Install FarCast")
        let second = try #require(walked.model.flow.plan)
        #expect(second.digest != first.digest && journey.state == .question && !journey.isHelpOpen)
        // The same button stands there again: VoiceOver is told why.
        #expect(journey.spoken == InstallWords.planChanged)
        #expect(try hosted.says(InstallWords.planChanged) && hosted.says("Install \(journey.name)?") && hosted.isEnabled("Install FarCast"))
        #expect(await walked.farcast.asked.filter(\.agrees) == [.confirm(.install, name: first.instance, digest: first.digest)])
        try await hosted.press("Install FarCast")
        #expect(journey.state == .ready)
        #expect(await walked.farcast.asked.filter(\.agrees).last == .confirm(.install, name: first.instance, digest: second.digest))
        #expect(await walked.farcast.asked.filter(\.agrees).count == 2)
        #endif
    }

    // MARK: - Under way, and stopped

    @Test(
        "while it installs VoiceOver reads how far each part is and nothing asks again, and a stop keeps what is up and takes no yes before a new plan",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func underWay() async throws {
        #if os(macOS)
        let walked = try await Walked.asked()
        let (model, farcast) = (walked.model, walked.farcast)
        let hosted = try await InstallHosted(model), journey = hosted.journey
        let plan = try #require(model.flow.plan)
        await farcast.hold([.began(.handOff), .ended(.handOff), .ended(.health), .ended(.rolloutWait, .fatLine), .began(.loadBalancerWait, .fatLine)])
        try hosted.tap("Install FarCast")
        // A second press before the first has done anything.
        journey.agree()
        try await Walked.wait { model.flow.current?.phase == .loadBalancerWait }
        #expect(try hosted.states() == [.cluster: "Up", .address: "Coming up", .fatline: "Up", .shrike: "Up", .technocore: "To come", .datasphere: "To come"])
        #expect(try hosted.says("Installing quiet-harbor") && hosted.says("3 of 6 parts are up") && hosted.says("Google gives it an address"))
        #expect(try hosted.acts().isEmpty, "something is asked while it installs")
        journey.agree()
        #expect(await farcast.asked.filter(\.agrees) == [.confirm(.install, name: plan.instance, digest: plan.digest)])

        let failure = InstallFailure(kind: .timeout, message: "The tunnel did not answer after 10 minutes.")
        // As farcast records it: the address is the tunnel's end, which did
        // not answer.
        await farcast.lists(InstallListing(instances: [InstanceListing(name: plan.instance, status: .running, missing: ["carrier", "reader", "technocore", "keyholder"])]))
        await farcast.end(.failed(failure))
        try await hosted.settle()
        #expect(journey.state == .stopped(failure))
        #expect(try hosted.says("It stopped") && hosted.says("What is up stays up, and bills.") && hosted.says(failure.message))
        let states = try hosted.states()
        #expect(states.filter { $0.value == "Up" }.keys.sorted { $0.id < $1.id } == [.cluster, .fatline, .shrike] && Set(states.values) == ["Up", "Not up"])
        #expect(try hosted.acts() == ["Look again", "Remove it…"])
        journey.agree()
        journey.next()
        _ = try await hosted.pressReturn()
        #expect(await farcast.asked.filter(\.agrees).count == 1, "the plan that stopped was agreed to again")

        // Looking again asks farcast, and until it has said what is there
        // the yes takes no press.
        await farcast.hold()
        try hosted.tap("Look again")
        try await Walked.wait { await farcast.isHeld }
        #expect(try journey.state == .asking && !hosted.isEnabled("Finish installing") && !hosted.isEnabled("Not now"))
        #expect(try hosted.says("Asking Google what is there already…"))
        journey.agree()
        await farcast.end()
        try await hosted.settle()
        #expect(await farcast.asked.suffix(2) == [.listing, .plan(.install, name: plan.instance)])
        #expect(try hosted.says("Finish quiet-harbor?") && hosted.says("What is up bills already. One yes installs the rest."))
        #expect(try hosted.isEnabled("Finish installing") && hosted.states()[.fatline] == "Up" && !hosted.says("Install FarCast"))
        #endif
    }

    @Test("a stop says what may bill, by what this Mac holds of it, and is gone on with only by a new plan", arguments: [
        (InstallCourse.createUnfinished, [InstallPart]()), (.clusterUnreachable, [.cluster]), (.kernelStalls, [.cluster, .address, .fatline, .shrike]),
    ])
    func stopped(_ course: InstallCourse, _ up: [InstallPart]) async throws {
        let walked = try await Walked.asked(course)
        let (model, journey) = (walked.model, walked.journey)
        let first = try #require(model.flow.plan)
        journey.agree()
        try await walked.settle()
        guard case .stopped(let failure) = journey.state else { throw Walked.Lost(at: "\(journey.state)") }
        #expect(failure.message.contains("bills") || course == .kernelStalls)
        // Only what is recorded as up is called up, and what may be there is
        // not.
        #expect(model.flow.up == Set(up) && journey.title(.install) == "It stopped")
        #expect(journey.about(.install) == (up.isEmpty ? "Its cluster may be there already, and bill." : "What is up stays up, and bills."))
        #expect(journey.help(.install).text.contains("Removing it ends the billing."))
        #expect(journey.help(.install).text.first == InstallWords.meaning(failure.kind) && failure.kind != .internal)
        model.send(.tryAgain)
        try await walked.settle()
        let second = try #require(model.flow.plan)
        #expect(journey.state == .question && journey.isGoingOn && second.digest != first.digest)
        // Nobody is told that nothing was made.
        #expect(journey.title(.install) == "Finish quiet-harbor?")
        #expect(journey.about(.install) == (up.isEmpty ? "Its cluster may be there already, and bill." : "What is up bills already. One yes installs the rest."))
        // The no leaves it to be finished, or removed.
        journey.notNow()
        try await walked.settle()
        #expect(journey.entry?.name == first.instance && journey.entry?.exit == .release)
        #expect(journey.help(.welcome).acts.map(\.title) == ["Remove it…"])
        #expect(await walked.farcast.asked.filter(\.agrees).count == 1)
    }

    @Test("a yes refused before anything was asked for says that nothing was made and nothing bills, and the install is gone on with as a new one")
    func refusedAtOnce() async throws {
        let walked = try await Walked.asked(.refusedAtOnce)
        let (model, journey) = (walked.model, walked.journey)
        journey.agree()
        try await walked.settle()
        guard case .stopped(let failure) = journey.state else { throw Walked.Lost(at: "\(journey.state)") }
        let help = journey.help(.install)
        #expect(failure.kind == .clusterUnreachable && journey.about(.install) == "Nothing was made, and nothing bills.")
        #expect(help.text.contains("No cluster was asked for yet, so nothing bills meanwhile.") && !help.text.contains { $0.contains("ends the billing") })
        #expect(journey.help(.welcome).text == ["This \(InstallWords.device) keeps it as far as it got. Go on now, or another day."])
        model.send(.tryAgain)
        try await walked.settle()
        #expect(journey.state == .question && !journey.isGoingOn && journey.title(.install) == "Install quiet-harbor?")
        // It is taken out as an install is, and not as a FarCast.
        journey.remove()
        try await walked.settle()
        #expect(model.flow.screen == .abandon)
    }

    @Test("an install that is not there any more says so, and leads back to the start and nowhere else", .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac), arguments: [false, true])
    func gone(isConfirmed: Bool) async throws {
        #if os(macOS)
        let walked = try await Walked.asked(), failure = InstallFailure(kind: .notFound, message: "No install named quiet-harbor is on this Mac.")
        let hosted = try await InstallHosted(walked.model), journey = hosted.journey
        if !isConfirmed { try await hosted.press("Not now") }
        await walked.farcast.hold()
        if isConfirmed { try hosted.tap("Install FarCast") } else { walked.model.send(.goOn("quiet-harbor")) }
        try await Walked.wait { await walked.farcast.isHeld }
        await walked.farcast.lists(InstallListing())
        await walked.farcast.end(.failed(failure))
        try await hosted.settle()
        #expect(journey.isLost && journey.title(.install) == "It is not here any more")
        #expect(try hosted.says(failure.message) && hosted.says("This Mac holds nothing of quiet-harbor any more."))
        #expect((journey.overflow[.install] ?? 0) <= 0, "its words are cut off")
        // Its name begins as the bar's Back does, which `acts` leaves out.
        let acts = try hosted.acts()
        #expect(try hosted.isEnabled("Back to the start") && acts == (isConfirmed ? [InstallWords.open(.projects)] : []), "\(acts)")
        #expect(try !hosted.says("a month, estimated"), "it says what nothing costs")
        // After a yes nobody here can say what became of the cluster.
        #expect(try hosted.says("Look for one named farcast-quiet-harbor in Google's console") == isConfirmed)
        try await hosted.press("Back to the start")
        #expect(walked.model.flow.name == nil && journey.step == .welcome)
        #endif
    }

    @Test("an install whose removal began can only be removed, and says whether anything of it may bill", arguments: [false, true])
    func removalBegun(isHandOff: Bool) async throws {
        let walked = try await Walked.asked(), (model, journey) = (walked.model, walked.journey)
        await walked.farcast.hold()
        model.send(.tryAgain)
        try await Walked.wait { await walked.farcast.isHeld }
        await walked.farcast.lists(InstallListing(
            instances: [InstanceListing(name: "quiet-harbor", status: .deleting, clusterAsked: !isHandOff)], pending: isHandOff ? [PendingInstall(name: "quiet-harbor", kind: .install, state: .verified)] : []
        ))
        await walked.farcast.end(.failed(InstallFailure(kind: .nameTaken, message: "quiet-harbor exists already, and is being removed.")))
        try await walked.settle()
        guard case .held(let failure) = journey.state else { throw Walked.Lost(at: "\(journey.state)") }
        #expect(journey.isOnlyRemovable(failure) && journey.isGoingOn == !isHandOff)
        let help = journey.help(.install)
        #expect(help.title == "Its removal began" && help.text.joined().contains("what is left of it may still bill") == !isHandOff)
        journey.remove()
        // Not as the last thing asked: the fixtures hold no such FarCast, and
        // what they answer is looked into at once.
        try await Walked.wait { await walked.farcast.asked.contains(.plan(.release(deletesData: false), name: "quiet-harbor")) }
    }

    @Test("a cluster that failed is only removed, once a plan has found it so", .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac))
    func failedCluster() async throws {
        #if os(macOS)
        let walked = try await Walked.asked(.createFails)
        let hosted = try await InstallHosted(walked.model), journey = hosted.journey
        try await hosted.press("Install FarCast")
        let failure = try #require(walked.model.flow.failure)
        // farcast has no kind for what Google could not make, and says what
        // it knows in its own words.
        #expect(failure.kind == .internal && journey.state == .stopped(failure))
        #expect(try hosted.says(failure.message) && hosted.says("What it said itself is shown here.") && hosted.says("Its cluster may be there already, and bill."))
        #expect(try hosted.acts() == ["Look again", "Remove it…"])
        walked.model.send(.tryAgain)
        try await hosted.settle()
        #expect(walked.model.flow.screen == .cost)
        #expect(try hosted.says("Its cluster may be there, and bill.") && hosted.says("This cluster cannot be saved") && !hosted.says("Nothing was made"))
        #expect(try hosted.acts() == ["Remove it…", "Not now"])
        try await hosted.press("Remove it…")
        #expect(walked.model.flow.screen == .release && journey.isRemoving && walked.model.flow.plan?.command == .release(deletesData: false))
        #expect(await walked.farcast.asked.filter(\.agrees).count == 1, "nothing is removed before it is asked")
        #endif
    }

    @Test(
        "met by the create, another install's cluster is left to it: the page looks again or goes to the start, and neither offers a removal",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac), arguments: InstallWalkTests.sizes
    )
    func anothersCluster(_ size: CGSize) async throws {
        #if os(macOS)
        let walked = try await Walked.asked(), hosted = try await InstallHosted(walked.model, size: size), failure = InstallFailure(kind: .clusterForeign, message: "This install did not make that cluster.")
        await walked.farcast.hold()
        try hosted.tap("Install FarCast")
        try await Walked.wait { await walked.farcast.isHeld }
        let identity = InstanceIdentity(readerRoute: .certificate, writerRoute: .certificate, roles: [.reader, .writer], anchor: .ok)
        await walked.farcast.lists(InstallListing(instances: [InstanceListing(name: "quiet-harbor", status: .provisioning, missing: ["cluster"], reader: .granted, identity: identity)]))
        await walked.farcast.end(.failed(failure))
        try await hosted.settle()
        #expect(walked.model.flow.screen == .creating && walked.model.flow.failure == failure)
        // A narrow window has the help behind its (?).
        let isWide = size.width > 1000
        #expect(try hosted.says(failure.message) && hosted.says("The cluster there is another install's, and bills.") && (!isWide || hosted.says("This cluster is another install's")))
        #expect(try Set(hosted.acts()).subtracting(["Explain this step"]) == ["Look again", "Not now"] && !hosted.says("ends the billing"))
        try await hosted.press("Not now")
        let help = hosted.journey.help(.welcome)
        #expect(walked.model.flow.screen == .start && hosted.journey.entry?.short == "The cluster there is another install's")
        #expect(try hosted.says("The cluster there is another install's") && (!isWide || hosted.says("belongs to another FarCast install")))
        #expect(help.text.joined().contains("Removing this one would delete it. Keep this one") && help.acts.isEmpty)
        #expect(try !hosted.acts().contains { $0.contains("Remove") } && (hosted.journey.overflow[.welcome] ?? 0) <= 0, "its words are cut off")
        // The way on: farcast asks Google again.
        try hosted.tap("Go on")
        try await hosted.settle()
        #expect(await walked.farcast.asked.last == .plan(.install, name: "quiet-harbor"))
        #endif
    }

    // MARK: - Gone on with

    @Test("an install gone on with says what may be there and bill, and its plan's costs leave out what is up", arguments: [
        ("patient-otter", [InstallPart](), "Its cluster may be there already, and bill."),
        ("half-moon", [.cluster, .address, .fatline, .shrike], "What is up bills already. One yes installs the rest."),
    ])
    func goneOn(_ name: String, up: [InstallPart], says: String) async throws {
        let walked = Walked(.unfinishedInstalls)
        let (model, journey) = (walked.model, walked.journey)
        model.send(.look)
        try await walked.settle()
        model.send(.goOn(name))
        try await walked.settle()
        let plan = try #require(model.flow.plan), cost = try #require(plan.cost)
        try #require(journey.step == .install && journey.state == .question)
        #expect(journey.title(.install) == "Finish \(name)?" && journey.about(.install) == says)
        #expect(model.flow.up == Set(up))
        // The rest of it, by farcast's own lines.
        let rest = InstallFixtures.floor.lines.filter { line in !up.contains { $0.floorLine == line.name } }
        #expect(cost.standing.map(\.monthCents).sorted() == rest.map(\.monthCents).sorted())
        let detail = PlanWords.detail(plan)
        // Each by the name the wizard gives that part, and not farcast's.
        #expect(detail.contains("cost      The cluster, $37.00 a month\n") == !up.contains(.cluster) && detail.contains("cost      DataSphere, $7.39 a month, at most $19.82\n"))
        #expect(detail.contains("cost      FatLine, with Shrike in it, ") == !up.contains(.fatline) && !detail.contains("keyholder,"))
        // One whose create did not finish may bill, and one that runs does.
        #expect(detail.contains("The cluster may be there already, and bill.") == !up.contains(.cluster))
        #expect(detail.contains("This instance bills already") == up.contains(.cluster))
        // With no offer to take the cluster's figure from, what the limit
        // leaves out is said all the same.
        #expect(journey.offer == nil)
        journey.explain("term-\(InstallTerm.limit.id)", on: .install, opens: false)
        #expect(journey.help(.install).text.contains(CostWords.notCounted(nil)))
        #expect(CostWords.notCounted(nil).contains("The cluster, storage and network traffic are not counted against it"))

        journey.agree()
        try await walked.settle()
        #expect(journey.state == .ready && journey.title(.install) == "\(name) is ready")
        #expect(await walked.farcast.asked.filter(\.agrees) == [.confirm(.install, name: name, digest: plan.digest)])
        journey.enter()
        #expect(journey.world?.world.instances.first?.spending.limitCents == cost.limitCents, "the map does not know its limit")
    }

    @Test("gone on with later, the parts with a cost are those this yes adds", .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac))
    func added() async throws {
        #if os(macOS)
        let walked = Walked(.unfinishedInstalls)
        walked.model.send(.look)
        try await walked.settle()
        walked.model.send(.goOn("half-moon"))
        try await walked.settle()
        let hosted = try await InstallHosted(walked.model)
        let up: Set<InstallPart> = [.cluster, .address, .fatline, .shrike]
        #expect(try hosted.states() == Dictionary(uniqueKeysWithValues: InstallPart.allCases.map { ($0, up.contains($0) ? "Up" : "") }))
        let costs = try hosted.buttons().map(\.label).filter { $0.contains("$") }
        #expect(costs == ["Watches the spending, TechnoCore · $3.69 a month", "Encrypted storage, DataSphere · $7.39 a month"])
        #expect(try hosted.acts() == ["Every detail…", "Finish installing", "Not now"])
        #endif
    }

    // MARK: - Done

    @Test(
        "an install that ends without all of its parts is not called ready or up, names what is missing, and offers to make it after another yes",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac),
        arguments: [
            (["technocore"], "TechnoCore is not there. What is there bills already.", [InstallPart.technocore]),
            (["reader"], "This Mac's right to look is not there. What is there bills already.", []),
            (["fatline", "shrike", "keyholder", "moonbeam"], "FatLine, DataSphere and a part this app has no name for are not there. What is there bills already.", [.fatline, .shrike, .datasphere]),
        ]
    )
    func lacking(_ missing: [String], _ about: String, _ parts: [InstallPart]) async throws {
        #if os(macOS)
        let walked = try await Walked.asked()
        await walked.farcast.hold()
        let hosted = try await InstallHosted(walked.model), journey = hosted.journey
        try hosted.tap("Install FarCast")
        try await Walked.wait { await walked.farcast.isHeld }
        await walked.farcast.end(.installed(ResultDocument(name: "quiet-harbor", region: "europe-west4", status: .running, parts: [
            "cluster", "carrier", "fatline", "reader", "technocore", "keyholder",
        ].map { .init(name: $0, state: missing.contains($0) ? .missing : .up) }, missing: missing)))
        try await hosted.settle()
        #expect(walked.model.flow.screen == .ready && journey.title(.install) == "quiet-harbor is not finished" && journey.about(.install) == about)
        #expect(journey.help(.install).title == "Not all of it was made" && journey.late.isEmpty && !journey.isStorageShut && !journey.isDone(.install))
        #expect(try !hosted.says("All of it is") && !hosted.says("is ready") && !hosted.says("Keep a copy of the storage keys"))
        let states = try hosted.states()
        #expect(states.filter { $0.value == "Missing" }.keys.sorted { $0.id < $1.id } == parts.sorted { $0.id < $1.id } && Set(states.values).isSubset(of: ["Up", "Missing"]), "\(states)")
        #expect(try hosted.acts() == ["Finish it"])
        #expect((journey.overflow[.install] ?? 0) <= 0, "its words are cut off")
        try await hosted.press("Finish it")
        #expect(await walked.farcast.asked.last == .plan(.install, name: "quiet-harbor"))
        #expect(walked.model.flow.screen == .cost && journey.world == nil)
        #endif
    }

    @Test("a part that does not answer yet as the install ends is said by name, a storage that only starts is not said to be locked, and nothing is called up that is not")
    func late() async throws {
        func ended(_ word: String) async throws -> InstallJourney {
            let walked = try await Walked.asked()
            await walked.farcast.hold()
            await walked.farcast.stands(.starting)
            walked.journey.agree()
            try await Walked.wait { await walked.farcast.isHeld }
            await walked.farcast.end(.installed(ResultDocument(name: "quiet-harbor", region: "europe-west4", status: .running, parts: [
                "cluster", "carrier", "fatline", "reader", "technocore", "keyholder",
            ].map { .init(name: $0, state: $0 == word ? .starting : .up) })))
            try await walked.settle()
            return walked.journey
        }
        let storage = try await ended("keyholder")
        #expect(storage.isStorageShut && storage.storage == .starting && storage.late.isEmpty)
        #expect(storage.about(.install) == "All of it is made. Its storage is not open yet." && storage.help(.install).title == "Its storage is not open yet")
        storage.enter()
        #expect(storage.world?.world.alerts.isEmpty == true, "it is called sealed, and nobody knows that")

        let journey = try await ended("technocore")
        #expect(journey.state == .ready && journey.late == [.technocore] && !journey.isStorageShut)
        #expect(journey.about(.install) == "All of it is made. TechnoCore does not answer yet.")
        let help = journey.help(.install)
        #expect(help.title == "Not all of it answers yet" && help.text.first?.hasPrefix("TechnoCore did not answer when FarCast last looked.") == true)
        #expect(journey.help(.welcome).text == ["All of it is made, and bills until you remove it."])
    }

    @Test(
        "the finished FarCast says that all is up and what it met on the way, offers a copy of the storage keys, and opens on FarSight's map",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func ready() async throws {
        #if os(macOS)
        let walked = try await Walked.asked(.createUnfinished)
        let model = walked.model
        walked.journey.agree()
        try await walked.settle()
        model.send(.tryAgain)
        try await walked.settle()
        #expect(model.flow.warnings.isEmpty)
        await walked.farcast.hold([.warned(.registryNotCreated)])
        walked.journey.agree()
        try await Walked.wait { await walked.farcast.isHeld }
        await walked.farcast.end()
        try await walked.settle()
        #expect(model.flow.warnings.map(\.code) == [.registryNotCreated])
        let hosted = try await InstallHosted(model), journey = hosted.journey
        #expect(try hosted.says("quiet-harbor is ready") && hosted.says("All of it is up."))
        #expect(try hosted.states().values.filter { $0 == "Up" }.count == InstallPart.allCases.count)
        #expect(try hosted.says("Google did not make the image registry at first."), "what the run went on past is not said")

        #expect(try hosted.says("Keep a copy of the storage keys") && hosted.says("Without them, what you store cannot be read again."))
        #expect(try Set(hosted.acts()) == ["Save a copy…", "Open your FarCast"])
        let asked = await walked.farcast.asked
        try await hosted.press("Save a copy…")
        // It opens its own page, which InstallKeyCopyTests goes through, and
        // is never needed to go in.
        #expect(try journey.flow.keyCopy?.name == "quiet-harbor" && hosted.says(KeyCopyWords.optional) && journey.state == .ready)
        try await hosted.press("Close")
        #expect(journey.flow.keyCopy == nil)

        // Here there is nothing left to agree to, and Return goes in.
        #expect(try await hosted.pressReturn(), "nothing takes Return")
        let world = try #require(journey.world?.world), farcast = try #require(world.instances.first)
        #expect(world.instances.count == 1 && farcast.id == "quiet-harbor" && farcast.status == .running)
        #expect(farcast.spending.limitCents == 20_000)
        let apps = farcast.groups.flatMap(\.apps)
        #expect(Set(apps.compactMap(\.system)) == Set(SystemRole.allCases) && apps.allSatisfy { $0.state == .running })
        #expect(try hosted.says("quiet-harbor") && !hosted.says("Open your FarCast"))
        #expect(await walked.farcast.asked == asked, "the end sends nothing")
        #endif
    }

    @Test(
        "a finished FarCast whose storage was not opened says so and what opens it, and its map shows it locked",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac), arguments: [ProgressWarning.Code.rolloutUnfinished, .storageNotOpened]
    )
    func locked(_ warning: ProgressWarning.Code) async throws {
        #if os(macOS)
        // One that farcast did not see answer it does not open, and does not
        // call locked either.
        let isStarting = warning == .rolloutUnfinished
        var copied: [String] = []
        let walked = try await Walked.asked(isStarting ? .storageLate : .storageLocked) { copied.append($0) }
        walked.journey.agree()
        try await walked.settle()
        #expect(walked.model.flow.warnings.map(\.code) == [warning])
        // It was looked at once, right after the install.
        #expect(await walked.farcast.asked.suffix(2).last == .storage("quiet-harbor"))
        let hosted = try await InstallHosted(walked.model), journey = hosted.journey
        #expect(try journey.state == .ready && hosted.says("quiet-harbor is installed") && hosted.says(isStarting ? "All of it is made. Its storage is not open yet." : "All of it is made. Its storage is still locked."))
        #expect(try !hosted.says("All of it is up.") && !hosted.says("is ready"))
        #expect(journey.help(.welcome).text == ["All of it is made, and bills until you remove it."])
        #expect(try hosted.says(isStarting ? "DataSphere is there, and FarCast did not see it ready in time." : "DataSphere answers, and its storage was not opened.") && hosted.says("farcast storage unseal quiet-harbor"))
        #expect(journey.help(.install).notice?.tone == .warning)
        let states = try hosted.states()
        #expect(states[.datasphere] == (isStarting ? "Starting" : "Locked") && states.values.filter { $0 == "Up" }.count == InstallPart.allCases.count - 1)
        #expect(try Set(hosted.acts()) == ["Save a copy…", "Open your FarCast", "Look again", "Copy the command"])
        try await hosted.press("Copy the command")
        #expect(copied == ["farcast storage unseal quiet-harbor"])

        journey.enter()
        let world = try #require(journey.world?.world), farcast = try #require(world.instances.first)
        let glance = SystemGlance(instanceID: farcast.id, world: world, index: WorldIndex(world)).components.first { $0.role == .storage }
        #expect((glance?.word == "storage sealed") == !isStarting && world.alerts.map(\.kind) == (isStarting ? [] : [.sealed]))
        #expect(farcast.groups.flatMap(\.apps).filter { $0.state != .running }.map(\.system) == [.storage])

        // Looked at again, it is what the cluster has: one that was late is
        // locked, since no run opened it, and one opened since is ready.
        let later = try await InstallHosted(walked.model)
        if isStarting {
            try await later.press("Look again")
            #expect(try later.says("All of it is made. Its storage is still locked.") && later.states()[.datasphere] == "Locked")
        }
        try await later.press("Look again")
        #expect(try later.says("quiet-harbor is ready") && later.says("All of it is up.") && later.states()[.datasphere] == "Up")
        #expect(try Set(later.acts()) == ["Save a copy…", "Open your FarCast"])
        #endif
    }
}

// MARK: - Support

private extension InstallCommand {
    /// Whether it is a yes, to whatever plan.
    var agrees: Bool { if case .confirm = self { true } else { false } }
}

/// farcast's lines as the tests write them. Their time is one that no test
/// looks at.
extension InstallProgress {
    static func began(_ phase: ProgressPhase, _ part: ProgressEvent.Part? = nil) -> InstallProgress { event(.began, phase, part) }
    static func ended(_ phase: ProgressPhase, _ part: ProgressEvent.Part? = nil) -> InstallProgress { event(.ended, phase, part) }
    static func waiting(_ phase: ProgressPhase, _ part: ProgressEvent.Part? = nil, attempt: Int?, retryIn: Int?) -> InstallProgress {
        event(.waiting(attempt: attempt, retryIn: retryIn, until: nil), phase, part)
    }
    static func warned(_ code: ProgressWarning.Code, _ part: ProgressEvent.Part? = nil, left: String? = nil) -> InstallProgress {
        .warning(ProgressWarning(command: "install", code: code, at: .distantPast, left: left, part: part))
    }
    private static func event(_ state: ProgressEvent.State, _ phase: ProgressPhase, _ part: ProgressEvent.Part?) -> InstallProgress {
        .event(ProgressEvent(command: "install", phase: phase, state: state, at: .distantPast, part: part))
    }
}

/// farcast over the fixtures, which keeps what it was asked for, and holds
/// one run where a test wants to look at it. What it lists is the fixtures'
/// until a test, which answers a run itself, says what that run left.
private actor Farcast: InstallRunner {
    private(set) var asked: [InstallCommand] = []
    private let fixtures: InstallFixtureRunner
    private var events: [InstallProgress]?
    private var waiting: CheckedContinuation<InstallReply?, Never>?
    private var listing: InstallListing?
    private var storage: StorageState?

    var isHeld: Bool { waiting != nil }

    init(_ course: InstallCourse) { fixtures = InstallFixtureRunner(course: course, pace: 0) }

    /// The next run says `events` and then waits for `end`.
    func hold(_ events: [InstallProgress] = []) { self.events = events }

    func lists(_ listing: InstallListing?) { self.listing = listing }

    /// How it finds the storage from now on, of an install that a test
    /// answered itself.
    func stands(_ storage: StorageState?) { self.storage = storage }

    /// Lets the held run go: with `reply`, or as the fixtures answer it.
    func end(_ reply: InstallReply? = nil) {
        waiting?.resume(returning: reply)
        waiting = nil
    }

    func run(_ command: InstallCommand, secret: Passphrase?, progress: @escaping @Sendable (InstallProgress) -> Void) async -> InstallReply {
        asked.append(command)
        if let events {
            self.events = nil
            events.forEach(progress)
            if let reply = await withCheckedContinuation({ waiting = $0 }) { return reply }
        }
        if command == .listing, let listing { return .listing(listing) }
        if case .storage = command, let storage { return .storage(storage) }
        return await fixtures.run(command, progress: progress)
    }
}

/// The wizard with no window, walked by its own buttons' acts.
private struct Walked {
    struct Lost: Error { var at: String }

    let farcast: Farcast
    let model: InstallModel
    let journey: InstallJourney

    init(_ course: InstallCourse = .smooth, copy: @escaping (String) -> Void = { _ in }) {
        farcast = Farcast(course)
        model = InstallModel(flow: InstallFixtures.flow(farcastConfirmed: true, timeZone: "Europe/Amsterdam"), runner: farcast, open: { _ in }, copy: copy)
        journey = InstallJourney(model: model)
        journey.reduceMotion = true
    }

    /// A new install as far as its question, or what stands in its place.
    static func asked(_ course: InstallCourse = .smooth, limitCents: Int = 20_000, copy: @escaping (String) -> Void = { _ in }) async throws -> Walked {
        let walked = Walked(course, copy: copy), (model, journey) = (walked.model, walked.journey)
        model.send(.look)
        try await walked.settle()
        for step in [InstallStep.welcome, .cloud, .place, .limit, .name, .keys, .google] {
            guard journey.step == step else { throw Lost(at: "\(journey.step), not \(step)") }
            if step == .cloud { model.edit { $0.draft.cloud = .google } }
            if step == .limit { model.edit { $0.draft.cost = .amount(limitCents) } }
            if step == .google { model.edit { flow in flow.pasted = flow.setup.map { InstallFixtures.cloudShellLines($0)[0].text } ?? "" } }
            journey.next()
            try await walked.settle()
        }
        try #require(journey.step == .install && model.flow.screen == .cost)
        return walked
    }

    static func wait(until done: () async -> Bool) async throws {
        for _ in 0..<4_000 {
            if await done() { return }
            try await Task.sleep(for: .milliseconds(5))
        }
        throw Lost(at: "a run that never came to it")
    }

    /// As `InstallHosted.settle`: until the run has answered and the steps
    /// have followed, which may start another in a turn of their own.
    func settle() async throws {
        var still = 0
        try await Self.wait {
            still = model.flow.running == nil ? still + 1 : 0
            return still > 4
        }
    }
}

#if os(macOS)
private extension InstallHosted {
    private func read<T>(_ body: ([AnyObject]) throws -> T) throws -> T {
        var read: T?
        try HitTestTests.asAssistiveClient {
            tree.host.settle()
            read = try body(tree.elements.filter { HitTestTests.Tree.role($0) == NSAccessibility.Role.button.rawValue })
        }
        return try #require(read)
    }

    /// The screen's buttons in the order they are read, and what each says
    /// of its state.
    func buttons() throws -> [(label: String, value: String)] {
        try read { $0.map { (HitTestTests.Tree.label($0), $0.value(forKey: "accessibilityValue") as? String ?? "") } }
    }

    /// Those that do something: no part or term, which are only explained,
    /// and nothing of the bar's but a way forward.
    func acts() throws -> [String] {
        let bar = ["Back"] + InstallStep.path.map { "\($0.label), " }
        return try buttons().map(\.label).filter { label in
            !bar.contains { label.hasPrefix($0) } && !InstallPart.allCases.contains { label.contains($0.brief) } && !InstallTerm.allCases.contains { $0.line == label }
        }
    }

    /// How far each part is, as VoiceOver reads it on the part's own tile.
    func states() throws -> [InstallPart: String] {
        let buttons = try buttons()
        return Dictionary(uniqueKeysWithValues: InstallPart.allCases.compactMap { part in buttons.first { $0.label.contains(part.brief) }.map { (part, $0.value) } })
    }

    /// Presses, and does not wait for the run that starts: one that is held
    /// does not end.
    func tap(_ label: String) throws {
        try read { buttons in
            let button: AnyObject = try #require(buttons.first { HitTestTests.Tree.label($0) == label }, "no button \(label)")
            _ = button.accessibilityPerformPress?()
        }
    }

    /// Return, as the window hands it to its default button: whether one
    /// took it.
    func pressReturn() async throws -> Bool {
        tree.host.settle()
        let event = try #require(NSEvent.keyEvent(
            with: .keyDown, location: .zero, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
            windowNumber: tree.host.window.windowNumber, context: nil, characters: "\r", charactersIgnoringModifiers: "\r", isARepeat: false, keyCode: 36
        ))
        let isTaken = tree.host.window.performKeyEquivalent(with: event)
        try await settle()
        return isTaken
    }
}
#endif
